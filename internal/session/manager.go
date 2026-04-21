package session

import (
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"gssh/internal/client"
	"gssh/internal/portforward"
	"gssh/internal/protocol"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

const idleTimeout = 10 * time.Minute

// Manager manages SSH sessions
type Manager struct {
	sessions  map[string]*ManagedSession
	defaultID string
	mu        sync.RWMutex
	forwards  map[string]*portforward.Forwarder
	forwardMu sync.RWMutex
}

// ManagedSession wraps a session with additional state
type ManagedSession struct {
	ID           string
	Host         string
	User         string
	Port         int
	Status       string
	Password     string
	KeyPath      string
	JumpHost     *protocol.JumpHostConfig
	SSHClient    *client.SSHClient
	LastCmd      string
	Alias        string
	lastActivity time.Time
	Forwards     map[string]*portforward.Forwarder
	mu           sync.RWMutex
}

// NewManager creates a new session manager
func NewManager() *Manager {
	return &Manager{
		sessions: make(map[string]*ManagedSession),
		forwards: make(map[string]*portforward.Forwarder),
	}
}

// needsShell returns true if the command needs to be executed through a shell
func needsShell(cmd string) bool {
	// Check for heredoc
	if strings.Contains(cmd, "<<") {
		return true
	}

	// Check for newlines (multi-line commands)
	if strings.Contains(cmd, "\n") {
		return true
	}

	// Check for pipe
	if strings.Contains(cmd, " | ") {
		return true
	}

	// Check for redirection
	if strings.ContainsAny(cmd, "><") {
		if strings.Contains(cmd, ">") || strings.Contains(cmd, "<") {
			return true
		}
	}

	// Check for logical operators
	if strings.Contains(cmd, " && ") || strings.Contains(cmd, " || ") {
		return true
	}

	// Check for background execution
	if strings.HasSuffix(strings.TrimSpace(cmd), "&") {
		return true
	}

	// Check for command substitution
	if strings.Contains(cmd, "$(") || strings.Contains(cmd, "`") {
		return true
	}

	// Check for environment variables (but not $$ which is PID)
	if strings.Contains(cmd, "${") || (strings.Contains(cmd, "$") && !strings.Contains(cmd, "$$")) {
		return true
	}

	return false
}

// connectSession dials SSH for a managed session, respecting optional jump host config.
// Reads session fields under the read lock to avoid races with concurrent ConnectWithJump calls.
func connectSession(ms *ManagedSession) (*client.SSHClient, error) {
	ms.mu.RLock()
	user, host, port, password, keyPath := ms.User, ms.Host, ms.Port, ms.Password, ms.KeyPath
	jh := ms.JumpHost
	ms.mu.RUnlock()

	if jh != nil {
		return client.ConnectViaJump(
			jh.User, jh.Host, jh.Port, jh.Password, jh.KeyPath,
			user, host, port, password, keyPath,
		)
	}
	return client.Connect(user, host, port, password, keyPath)
}

// Connect creates a new SSH session
func (m *Manager) Connect(user, host string, port int, password, keyPath string) (*protocol.Session, error) {
	return m.ConnectWithJump(user, host, port, password, keyPath, nil, "")
}

// ConnectWithJump creates a new SSH session, optionally routing through a jump host.
func (m *Manager) ConnectWithJump(user, host string, port int, password, keyPath string, jumpHost *protocol.JumpHostConfig, alias string) (*protocol.Session, error) {
	m.mu.Lock()

	// Check if session already exists
	for _, s := range m.sessions {
		if s.Host == host && s.User == user && s.Port == port {
			s.mu.RLock()
			status := s.Status
			s.mu.RUnlock()

			if status == "connected" || status == "connecting" || status == "reconnecting" {
				m.defaultID = s.ID
				m.mu.Unlock()
				return toProtocolSession(s), nil
			}

			// Mark as connecting to prevent concurrent connect attempts
			s.mu.Lock()
			s.Status = "connecting"
			s.JumpHost = jumpHost
			s.mu.Unlock()

			// Switch default session
			m.defaultID = s.ID

			m.mu.Unlock()

			// Perform network connect outside of Manager lock
			sshClient, err := connectSession(s)
			if err != nil {
				s.mu.Lock()
				s.Status = "offline"
				s.mu.Unlock()
				return nil, err
			}

			s.mu.Lock()
			// Check if a disconnect was requested while we were connecting
			if s.Status != "connecting" {
				s.mu.Unlock()
				sshClient.Close()
				return nil, fmt.Errorf("session was disconnected while connecting")
			}
			s.SSHClient = sshClient
			s.Status = "connected"
			s.lastActivity = time.Now()
			s.mu.Unlock()

			return toProtocolSession(s), nil
		}
	}

	// Create new session placeholder
	id := uuid.New().String()[:8]
	ms := &ManagedSession{
		ID:       id,
		Host:     host,
		User:     user,
		Port:     port,
		Status:   "connecting",
		Password: password,
		KeyPath:  keyPath,
		JumpHost: jumpHost,
		Alias:    alias,
		Forwards: make(map[string]*portforward.Forwarder),
	}

	m.sessions[id] = ms

	// Set as default if first session
	if m.defaultID == "" {
		m.defaultID = id
	}
	m.mu.Unlock()

	// Perform network connect outside of Manager lock
	sshClient, err := connectSession(ms)
	if err != nil {
		// Clean up the placeholder since initialization failed completely
		m.mu.Lock()
		delete(m.sessions, id)
		if m.defaultID == id {
			m.defaultID = ""
		}
		m.mu.Unlock()
		return nil, err
	}

	ms.mu.Lock()
	// Check if a disconnect was requested while we were connecting
	if ms.Status != "connecting" {
		ms.mu.Unlock()
		sshClient.Close()
		return nil, fmt.Errorf("session was disconnected while connecting")
	}
	ms.SSHClient = sshClient
	ms.Status = "connected"
	ms.lastActivity = time.Now()
	ms.mu.Unlock()

	// Start reconnect monitor
	go m.monitorReconnect(ms)

	return toProtocolSession(ms), nil
}

// Disconnect closes a session
func (m *Manager) Disconnect(sessionID string) error {
	m.mu.Lock()

	// Use default session if not specified
	if sessionID == "" {
		sessionID = m.defaultID
	}

	ms, ok := m.sessions[sessionID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("session not found")
	}

	// Clear default ID when disconnecting
	if m.defaultID == sessionID {
		m.defaultID = ""
	}
	m.mu.Unlock()

	ms.mu.Lock()
	sshClient := ms.SSHClient
	ms.Status = "disconnected"
	ms.mu.Unlock()

	if sshClient != nil {
		sshClient.Close()
	}

	return nil
}

// Reconnect reconnects a session
func (m *Manager) Reconnect(sessionID string) (*protocol.Session, error) {
	m.mu.Lock()
	// Use default session if not specified
	if sessionID == "" {
		sessionID = m.defaultID
	}

	ms, ok := m.sessions[sessionID]
	m.mu.Unlock()

	if !ok {
		return nil, fmt.Errorf("session not found")
	}

	ms.mu.Lock()
	if ms.Status == "connecting" || ms.Status == "reconnecting" {
		ms.mu.Unlock()
		return nil, fmt.Errorf("session is currently connecting")
	}
	existingClient := ms.SSHClient
	ms.Status = "reconnecting"
	ms.mu.Unlock()

	// Close existing connection
	if existingClient != nil {
		existingClient.Close()
	}

	// Create new connection
	sshClient, err := connectSession(ms)
	if err != nil {
		ms.mu.Lock()
		ms.Status = "offline"
		ms.mu.Unlock()
		return nil, err
	}

	ms.mu.Lock()
	// Check if a disconnect was requested while we were reconnecting
	if ms.Status != "reconnecting" {
		ms.mu.Unlock()
		sshClient.Close()
		return nil, fmt.Errorf("session was disconnected while reconnecting")
	}
	ms.SSHClient = sshClient
	ms.Status = "connected"
	ms.lastActivity = time.Now()
	ms.mu.Unlock()

	// Restore default ID if it was cleared
	m.mu.Lock()
	if m.defaultID == "" {
		m.defaultID = sessionID
	}
	m.mu.Unlock()

	// Restore forwards
	m.restoreForwards(ms)

	return toProtocolSession(ms), nil
}

// Exec executes a command on a session
func (m *Manager) Exec(sessionID, command string, timeout int, sudo bool, sudoPassword string, sudoUser string, sudoLogin bool, su bool, suPassword string, suUser string, suLogin bool) (*protocol.ExecResult, error) {
	m.mu.RLock()
	var ms *ManagedSession
	if sessionID != "" {
		ms = m.sessions[sessionID]
	} else if m.defaultID != "" {
		ms = m.sessions[m.defaultID]
	}
	m.mu.RUnlock()

	if ms == nil {
		return nil, fmt.Errorf("session not found")
	}

	ms.mu.Lock()
	ms.lastActivity = time.Now()
	sshClient := ms.SSHClient
	ms.mu.Unlock()

	if sshClient == nil {
		return nil, fmt.Errorf("session not connected")
	}

	session, err := sshClient.Client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	fullCmd := command
	if needsShell(command) {
		fullCmd = fmt.Sprintf("/bin/sh -c %q", command)
	}

	if sudo {
		return m.execSudo(session, fullCmd, sudoPassword, sudoUser, sudoLogin, timeout)
	}

	if su {
		return m.execSu(session, fullCmd, suPassword, suUser, suLogin, timeout)
	}

	return m.execNormal(session, fullCmd, timeout, command, ms)
}

// execSudo runs a command with sudo, using temp file for password
// getSudoCmd returns the sudo base command with options
func getSudoCmd(sudoUser string, sudoLogin bool) string {
	if sudoLogin {
		return "sudo -i"
	}
	if sudoUser != "" {
		return fmt.Sprintf("sudo -u %s", sudoUser)
	}
	return "sudo"
}

// execSudo runs a command with sudo
func (m *Manager) execSudo(session *ssh.Session, command, password, sudoUser string, sudoLogin bool, timeout int) (*protocol.ExecResult, error) {
	// command is already shell-wrapped by Exec() if needed; don't wrap again.
	sudoBase := getSudoCmd(sudoUser, sudoLogin)

	type result struct {
		stdoutBuf []byte
		stderrBuf []byte
		exitErr   error
	}
	done := make(chan result, 1)

	go func() {
		// Set up pipes BEFORE Start
		stdout, err := session.StdoutPipe()
		if err != nil {
			done <- result{nil, nil, err}
			return
		}
		stderr, err := session.StderrPipe()
		if err != nil {
			done <- result{nil, nil, err}
			return
		}

		// Build final command: shell pipe for password or direct sudo
		var cmdToRun string
		if password != "" {
			// Use shell pipe: echo password | sudo -S cmd
			cmdToRun = fmt.Sprintf("/bin/sh -c %q", fmt.Sprintf("echo '%s' | %s -S %s", password, sudoBase, command))
		} else {
			cmdToRun = fmt.Sprintf("%s %s", sudoBase, command)
		}

		if err := session.Start(cmdToRun); err != nil {
			done <- result{nil, nil, err}
			return
		}

		stdoutBuf, _ := io.ReadAll(stdout)
		stderrBuf, _ := io.ReadAll(stderr)
		err = session.Wait()
		done <- result{stdoutBuf, stderrBuf, err}
	}()

	var res result
	if timeout > 0 {
		timer := time.NewTimer(time.Duration(timeout) * time.Second)
		select {
		case res = <-done:
			timer.Stop()
		case <-timer.C:
			// Signal the remote process then close the channel so io.ReadAll unblocks.
			session.Signal(ssh.SIGKILL)
			session.Close()
			<-done // wait for goroutine to finish
			return &protocol.ExecResult{Stdout: "", Stderr: "", ExitCode: -1}, fmt.Errorf("command timed out")
		}
	} else {
		res = <-done
	}

	if res.exitErr != nil {
		if exitErr, ok := res.exitErr.(*ssh.ExitError); ok {
			return &protocol.ExecResult{
				Stdout:   string(res.stdoutBuf),
				Stderr:   string(res.stderrBuf),
				ExitCode: exitErr.ExitStatus(),
			}, nil
		}
		return &protocol.ExecResult{
			Stdout:   string(res.stdoutBuf),
			Stderr:   string(res.stderrBuf),
			ExitCode: 0,
		}, nil
	}

	return &protocol.ExecResult{
		Stdout:   string(res.stdoutBuf),
		Stderr:   string(res.stderrBuf),
		ExitCode: 0,
	}, nil
}

// execSu runs a command with su
func (m *Manager) execSu(session *ssh.Session, command, password, suUser string, suLogin bool, timeout int) (*protocol.ExecResult, error) {
	user := suUser
	if user == "" {
		user = "root"
	}

	var suBase string
	if suLogin {
		suBase = fmt.Sprintf("su - %s", user)
	} else {
		suBase = fmt.Sprintf("su %s", user)
	}

	type result struct {
		stdoutBuf []byte
		stderrBuf []byte
		exitErr   error
	}
	done := make(chan result, 1)

	go func() {
		stdout, err := session.StdoutPipe()
		if err != nil {
			done <- result{nil, nil, err}
			return
		}
		stderr, err := session.StderrPipe()
		if err != nil {
			done <- result{nil, nil, err}
			return
		}

		var cmdToRun string
		if password != "" {
			// su reads password from stdin when not on a tty
			inner := fmt.Sprintf("echo '%s' | %s -c %q", password, suBase, command)
			cmdToRun = fmt.Sprintf("/bin/sh -c %q", inner)
		} else {
			cmdToRun = fmt.Sprintf("%s -c %q", suBase, command)
		}

		if err := session.Start(cmdToRun); err != nil {
			done <- result{nil, nil, err}
			return
		}

		stdoutBuf, _ := io.ReadAll(stdout)
		stderrBuf, _ := io.ReadAll(stderr)
		err = session.Wait()
		done <- result{stdoutBuf, stderrBuf, err}
	}()

	var res result
	if timeout > 0 {
		timer := time.NewTimer(time.Duration(timeout) * time.Second)
		select {
		case res = <-done:
			timer.Stop()
		case <-timer.C:
			session.Signal(ssh.SIGKILL)
			session.Close()
			<-done
			return &protocol.ExecResult{Stdout: "", Stderr: "", ExitCode: -1}, fmt.Errorf("command timed out")
		}
	} else {
		res = <-done
	}

	if res.exitErr != nil {
		if exitErr, ok := res.exitErr.(*ssh.ExitError); ok {
			return &protocol.ExecResult{
				Stdout:   string(res.stdoutBuf),
				Stderr:   string(res.stderrBuf),
				ExitCode: exitErr.ExitStatus(),
			}, nil
		}
		return &protocol.ExecResult{
			Stdout:   string(res.stdoutBuf),
			Stderr:   string(res.stderrBuf),
			ExitCode: 0,
		}, nil
	}

	return &protocol.ExecResult{
		Stdout:   string(res.stdoutBuf),
		Stderr:   string(res.stderrBuf),
		ExitCode: 0,
	}, nil
}

// execNormal runs a command without sudo
func (m *Manager) execNormal(session *ssh.Session, fullCmd string, timeout int, originalCommand string, ms *ManagedSession) (*protocol.ExecResult, error) {
	type result struct {
		stdoutBuf []byte
		stderrBuf []byte
		exitErr   error
	}
	done := make(chan result, 1)

	go func() {
		// Set up pipes BEFORE Start
		stdout, err := session.StdoutPipe()
		if err != nil {
			done <- result{nil, nil, err}
			return
		}
		stderr, err := session.StderrPipe()
		if err != nil {
			done <- result{nil, nil, err}
			return
		}

		err = session.Start(fullCmd)
		if err != nil {
			done <- result{nil, nil, err}
			return
		}

		stdoutBuf, _ := io.ReadAll(stdout)
		stderrBuf, _ := io.ReadAll(stderr)
		err = session.Wait()
		done <- result{stdoutBuf, stderrBuf, err}
	}()

	var res result
	if timeout > 0 {
		timer := time.NewTimer(time.Duration(timeout) * time.Second)
		select {
		case res = <-done:
			timer.Stop()
		case <-timer.C:
			// Signal the remote process then close the channel so io.ReadAll unblocks.
			session.Signal(ssh.SIGKILL)
			session.Close()
			<-done // wait for goroutine to finish
			ms.mu.Lock()
			ms.LastCmd = originalCommand
			ms.mu.Unlock()
			return &protocol.ExecResult{Stdout: "", Stderr: "", ExitCode: -1}, fmt.Errorf("command timed out")
		}
	} else {
		res = <-done
	}

	ms.mu.Lock()
	ms.LastCmd = originalCommand
	ms.mu.Unlock()

	if res.exitErr != nil {
		if exitErr, ok := res.exitErr.(*ssh.ExitError); ok {
			return &protocol.ExecResult{
				Stdout:   string(res.stdoutBuf),
				Stderr:   string(res.stderrBuf),
				ExitCode: exitErr.ExitStatus(),
			}, nil
		}
		return &protocol.ExecResult{
			Stdout:   string(res.stdoutBuf),
			Stderr:   string(res.stderrBuf),
			ExitCode: 0,
		}, nil
	}

	return &protocol.ExecResult{
		Stdout:   string(res.stdoutBuf),
		Stderr:   string(res.stderrBuf),
		ExitCode: 0,
	}, nil
}

// List returns all sessions
func (m *Manager) List() []*protocol.Session {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]*protocol.Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		result = append(result, toProtocolSession(s))
	}
	return result
}

// Use sets the default session
func (m *Manager) Use(sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.sessions[sessionID]; !ok {
		return fmt.Errorf("session not found")
	}

	m.defaultID = sessionID
	return nil
}

// GetDefaultID returns the default session ID
func (m *Manager) GetDefaultID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.defaultID
}

// AddForward adds a port forward
func (m *Manager) AddForward(sessionID, forwardType string, localPort, remotePort int) (*protocol.Forward, error) {
	m.mu.RLock()
	var ms *ManagedSession
	if sessionID != "" {
		ms = m.sessions[sessionID]
	} else if m.defaultID != "" {
		ms = m.sessions[m.defaultID]
	}
	m.mu.RUnlock()

	if ms == nil {
		return nil, fmt.Errorf("session not found")
	}

	ms.mu.RLock()
	sshClient := ms.SSHClient
	ms.mu.RUnlock()

	if sshClient == nil {
		return nil, fmt.Errorf("session not connected")
	}

	forwarder, err := portforward.NewForwarder(sshClient.Client, forwardType, localPort, remotePort)
	if err != nil {
		return nil, err
	}

	id := uuid.New().String()[:8]
	forwarder.ID = id

	m.forwardMu.Lock()
	m.forwards[id] = forwarder

	ms.mu.Lock()
	ms.Forwards[id] = forwarder
	ms.mu.Unlock()
	m.forwardMu.Unlock()

	go forwarder.Start()

	return &protocol.Forward{
		ID:     id,
		Type:   forwardType,
		Local:  localPort,
		Remote: remotePort,
	}, nil
}

// ListForwards lists all forwards
func (m *Manager) ListForwards() []*protocol.Forward {
	m.forwardMu.RLock()
	defer m.forwardMu.RUnlock()

	result := make([]*protocol.Forward, 0, len(m.forwards))
	for _, f := range m.forwards {
		result = append(result, &protocol.Forward{
			ID:     f.ID,
			Type:   f.Type,
			Local:  f.LocalPort,
			Remote: f.RemotePort,
		})
	}
	return result
}

// CloseForward closes a forward
func (m *Manager) CloseForward(forwardID string) error {
	m.forwardMu.Lock()

	forwarder, ok := m.forwards[forwardID]
	if !ok {
		m.forwardMu.Unlock()
		return fmt.Errorf("forward not found")
	}

	forwarder.Close()
	delete(m.forwards, forwardID)
	m.forwardMu.Unlock()

	m.mu.RLock()
	sessions := make([]*ManagedSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.RUnlock()

	for _, s := range sessions {
		s.mu.Lock()
		delete(s.Forwards, forwardID)
		s.mu.Unlock()
	}

	return nil
}

// SCP uploads or downloads files via SFTP
func (m *Manager) SCP(sessionID, source, dest string, isUpload bool) (*protocol.SCPResult, error) {
	m.mu.RLock()
	var ms *ManagedSession
	if sessionID != "" {
		ms = m.sessions[sessionID]
	} else if m.defaultID != "" {
		ms = m.sessions[m.defaultID]
	}
	m.mu.RUnlock()

	if ms == nil {
		return nil, fmt.Errorf("session not found")
	}

	ms.mu.Lock()
	ms.lastActivity = time.Now()
	sshClient := ms.SSHClient
	ms.mu.Unlock()

	if sshClient == nil {
		return nil, fmt.Errorf("session not connected")
	}

	// Create SFTP client
	sftpClient, err := sshClient.NewSFTPClient()
	if err != nil {
		return nil, fmt.Errorf("failed to create SFTP client: %w", err)
	}
	defer sftpClient.Close()

	start := time.Now()

	var bytes int64
	var transferErr error

	if isUpload {
		// Upload: source is local, dest is remote
		bytes, transferErr = sftpClient.Upload(source, dest)
	} else {
		// Download: source is remote, dest is local
		bytes, transferErr = sftpClient.Download(source, dest)
	}

	duration := time.Since(start).Milliseconds()

	if transferErr != nil {
		return &protocol.SCPResult{
			Success:  false,
			Message:  transferErr.Error(),
			Bytes:    bytes,
			Duration: duration,
		}, nil
	}

	return &protocol.SCPResult{
		Success:  true,
		Message:  fmt.Sprintf("Transferred %d bytes in %dms", bytes, duration),
		Bytes:    bytes,
		Duration: duration,
	}, nil
}

// SFTPList lists files in a remote directory
func (m *Manager) SFTPList(sessionID, path string) ([]string, error) {
	m.mu.RLock()
	var ms *ManagedSession
	if sessionID != "" {
		ms = m.sessions[sessionID]
	} else if m.defaultID != "" {
		ms = m.sessions[m.defaultID]
	}
	m.mu.RUnlock()

	if ms == nil {
		return nil, fmt.Errorf("session not found")
	}

	ms.mu.Lock()
	ms.lastActivity = time.Now()
	sshClient := ms.SSHClient
	ms.mu.Unlock()

	if sshClient == nil {
		return nil, fmt.Errorf("session not connected")
	}

	sftpClient, err := sshClient.NewSFTPClient()
	if err != nil {
		return nil, fmt.Errorf("failed to create SFTP client: %w", err)
	}
	defer sftpClient.Close()

	return sftpClient.List(path)
}

// SFTPMkdir creates a remote directory
func (m *Manager) SFTPMkdir(sessionID, path string) error {
	m.mu.RLock()
	var ms *ManagedSession
	if sessionID != "" {
		ms = m.sessions[sessionID]
	} else if m.defaultID != "" {
		ms = m.sessions[m.defaultID]
	}
	m.mu.RUnlock()

	if ms == nil {
		return fmt.Errorf("session not found")
	}

	ms.mu.Lock()
	ms.lastActivity = time.Now()
	sshClient := ms.SSHClient
	ms.mu.Unlock()

	if sshClient == nil {
		return fmt.Errorf("session not connected")
	}

	sftpClient, err := sshClient.NewSFTPClient()
	if err != nil {
		return fmt.Errorf("failed to create SFTP client: %w", err)
	}
	defer sftpClient.Close()

	return sftpClient.Mkdir(path)
}

// SFTPRemove removes a remote file
func (m *Manager) SFTPRemove(sessionID, path string) error {
	m.mu.RLock()
	var ms *ManagedSession
	if sessionID != "" {
		ms = m.sessions[sessionID]
	} else if m.defaultID != "" {
		ms = m.sessions[m.defaultID]
	}
	m.mu.RUnlock()

	if ms == nil {
		return fmt.Errorf("session not found")
	}

	ms.mu.Lock()
	ms.lastActivity = time.Now()
	sshClient := ms.SSHClient
	ms.mu.Unlock()

	if sshClient == nil {
		return fmt.Errorf("session not connected")
	}

	sftpClient, err := sshClient.NewSFTPClient()
	if err != nil {
		return fmt.Errorf("failed to create SFTP client: %w", err)
	}
	defer sftpClient.Close()

	return sftpClient.Remove(path)
}

// monitorReconnect monitors connection, auto-reconnects, and releases idle sessions
func (m *Manager) monitorReconnect(ms *ManagedSession) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		ms.mu.RLock()
		status := ms.Status
		sshClient := ms.SSHClient
		ms.mu.RUnlock()

		if status == "disconnected" {
			return
		}

		if status == "connecting" || status == "reconnecting" {
			continue
		}

		// Idle timeout: release sessions with no activity and no active forwards
		if status == "connected" {
			ms.mu.RLock()
			idle := time.Since(ms.lastActivity)
			fwdCount := len(ms.Forwards)
			ms.mu.RUnlock()

			if idle > idleTimeout && fwdCount == 0 {
				log.Printf("session %s (%s@%s) idle for %v, releasing resources", ms.ID, ms.User, ms.Host, idle.Round(time.Second))
				ms.mu.Lock()
				c := ms.SSHClient
				ms.SSHClient = nil
				ms.Status = "disconnected"
				ms.mu.Unlock()
				if c != nil {
					c.Close()
				}
				m.mu.Lock()
				delete(m.sessions, ms.ID)
				if m.defaultID == ms.ID {
					m.defaultID = ""
				}
				m.mu.Unlock()
				return
			}
		}

		isAlive := false
		if sshClient != nil && sshClient.Client != nil {
			// SendRequest with wantReply=true can block indefinitely on a dead
			// TCP connection (no RST received). Run it in a goroutine and treat
			// no-response-within-5s the same as an error.
			aliveCh := make(chan bool, 1)
			go func() {
				_, _, err := sshClient.Client.SendRequest("keepalive@gssh", true, nil)
				aliveCh <- (err == nil)
			}()
			select {
			case isAlive = <-aliveCh:
			case <-time.After(5 * time.Second):
				// No reply — treat connection as dead.
			}
		}

		if !isAlive {
			ms.mu.Lock()
			ms.Status = "reconnecting"
			if sshClient != nil {
				ms.SSHClient = nil
			}
			ms.mu.Unlock()

			if sshClient != nil {
				sshClient.Close()
			}

			// Try to reconnect (respects jump host config)
			newClient, err := connectSession(ms)
			if err != nil {
				ms.mu.Lock()
				if ms.Status != "disconnected" {
					ms.Status = "offline"
				}
				ms.mu.Unlock()
				continue
			}

			ms.mu.Lock()
			if ms.Status == "disconnected" {
				ms.mu.Unlock()
				newClient.Close()
				return
			}
			ms.SSHClient = newClient
			ms.Status = "connected"
			ms.lastActivity = time.Now()
			ms.mu.Unlock()

			// Restore forwards
			m.restoreForwards(ms)
		}
	}
}

// restoreForwards restores all forwards after reconnection
func (m *Manager) restoreForwards(ms *ManagedSession) {
	ms.mu.RLock()
	forwards := make(map[string]*portforward.Forwarder)
	for k, v := range ms.Forwards {
		forwards[k] = v
	}
	sshClient := ms.SSHClient
	ms.mu.RUnlock()

	if sshClient == nil {
		return
	}

	for _, f := range forwards {
		f.Restart(sshClient.Client)
	}
}

func toProtocolSession(ms *ManagedSession) *protocol.Session {
	ms.mu.RLock()
	defer ms.mu.RUnlock()

	return &protocol.Session{
		ID:      ms.ID,
		Host:    ms.Host,
		User:    ms.User,
		Port:    ms.Port,
		Status:  ms.Status,
		KeyPath: ms.KeyPath,
		LastCmd: ms.LastCmd,
		Alias:   ms.Alias,
	}
}
