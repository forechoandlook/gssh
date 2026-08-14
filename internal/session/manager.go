package session

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"gssh/internal/client"
	"gssh/internal/portforward"
	"gssh/internal/protocol"

	"github.com/fsnotify/fsnotify"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

const idleTimeout = 10 * time.Minute

type SyncWatch struct {
	Name           string
	Source         string
	Dest           string
	IgnorePatterns []string
	SessionID      string
	Status         string
	LastSync       time.Time
	LastBytes      int64
	LastErr        error
	done           chan struct{}
	idleCh         chan struct{}
	mu             sync.Mutex
}

type Manager struct {
	sessions     map[string]*ManagedSession
	defaultID    string
	mu           sync.RWMutex
	forwards     map[string]*portforward.Forwarder
	forwardMu    sync.RWMutex
	syncWatches  map[string]*SyncWatch
	syncMu       sync.RWMutex
	syncWatchSeq int
}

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
	monitoring   bool
	mu           sync.RWMutex
}

func NewManager() *Manager {
	return &Manager{
		sessions:    make(map[string]*ManagedSession),
		forwards:    make(map[string]*portforward.Forwarder),
		syncWatches: make(map[string]*SyncWatch),
	}
}

func needsShell(cmd string) bool {
	if strings.Contains(cmd, "<<") ||
		strings.Contains(cmd, "\n") ||
		strings.Contains(cmd, " | ") ||
		strings.ContainsAny(cmd, "><") ||
		strings.Contains(cmd, " && ") ||
		strings.Contains(cmd, " || ") ||
		strings.Contains(cmd, "$(") ||
		strings.Contains(cmd, "`") ||
		strings.Contains(cmd, "${") ||
		(strings.Contains(cmd, "$") && !strings.Contains(cmd, "$$")) ||
		strings.HasSuffix(strings.TrimSpace(cmd), "&") {
		return true
	}
	return false
}

// posixShellQuote quotes s for POSIX sh single-quoted strings.
// Newlines and every metacharacter except ' are preserved literally,
// unlike Go's %q which emits `\n` and other escapes that /bin/sh -c
// does not interpret inside double quotes.
func posixShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// killRemoteProcess sends a best-effort `kill -9 pid` over a fresh session
// on the same SSH connection. This is what actually terminates the remote
// process on exec timeout — the SSH "signal" channel request session.Signal
// relies on is unimplemented by most real sshd. Failures are logged, not
// returned: this runs after the caller has already decided to report a
// timeout, and a cleanup failure shouldn't change that result.
func killRemoteProcess(sshConn *ssh.Client, pid int) {
	if sshConn == nil || pid <= 0 {
		return
	}
	killSession, err := sshConn.NewSession()
	if err != nil {
		log.Printf("[exec] failed to open cleanup session to kill pid %d: %v", pid, err)
		return
	}
	defer killSession.Close()

	doneCh := make(chan error, 1)
	go func() { doneCh <- killSession.Run(fmt.Sprintf("kill -9 %d", pid)) }()
	select {
	case err := <-doneCh:
		if err != nil {
			log.Printf("[exec] kill -9 %d failed: %v", pid, err)
		}
	case <-time.After(5 * time.Second):
		log.Printf("[exec] kill -9 %d timed out", pid)
	}
}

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

func (m *Manager) Connect(user, host string, port int, password, keyPath string) (*protocol.Session, error) {
	return m.ConnectWithJump(user, host, port, password, keyPath, nil, "")
}

func (m *Manager) ConnectWithJump(user, host string, port int, password, keyPath string, jumpHost *protocol.JumpHostConfig, alias string) (*protocol.Session, error) {
	m.mu.Lock()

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

			s.mu.Lock()
			s.Status = "connecting"
			s.JumpHost = jumpHost
			s.mu.Unlock()

			m.defaultID = s.ID
			m.mu.Unlock()

			sshClient, err := connectSession(s)
			if err != nil {
				s.mu.Lock()
				s.Status = "offline"
				s.mu.Unlock()
				return nil, err
			}

			s.mu.Lock()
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
	m.defaultID = id
	m.mu.Unlock()

	sshClient, err := connectSession(ms)
	if err != nil {
		m.mu.Lock()
		delete(m.sessions, id)
		if m.defaultID == id {
			m.defaultID = ""
		}
		m.mu.Unlock()
		return nil, err
	}

	ms.mu.Lock()
	if ms.Status != "connecting" {
		ms.mu.Unlock()
		sshClient.Close()
		return nil, fmt.Errorf("session was disconnected while connecting")
	}
	ms.SSHClient = sshClient
	ms.Status = "connected"
	ms.lastActivity = time.Now()
	ms.mu.Unlock()

	m.ensureMonitor(ms)

	return toProtocolSession(ms), nil
}

func (m *Manager) Disconnect(sessionID string) error {
	m.mu.Lock()
	if sessionID == "" {
		sessionID = m.defaultID
	}
	ms, ok := m.sessions[sessionID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("session not found")
	}
	m.mu.Unlock()

	ms.mu.Lock()
	sshClient := ms.SSHClient
	ms.Status = "disconnected"
	ms.mu.Unlock()

	m.suspendForwards(ms)
	if sshClient != nil {
		sshClient.Close()
	}
	return nil
}

// Remove disconnects and forgets a session. Unlike Disconnect, this is an
// explicit destructive action and invalidates saved aliases that point to the
// session until they are reconnected or updated.
func (m *Manager) Remove(sessionID string) error {
	m.mu.Lock()
	if sessionID == "" {
		sessionID = m.defaultID
	}
	ms, ok := m.sessions[sessionID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("session not found")
	}
	delete(m.sessions, sessionID)
	if m.defaultID == sessionID {
		m.defaultID = ""
	}
	m.mu.Unlock()

	ms.mu.Lock()
	sshClient := ms.SSHClient
	ms.SSHClient = nil
	ms.Status = "removed"
	ms.mu.Unlock()
	if sshClient != nil {
		return sshClient.Close()
	}
	return nil
}

func (m *Manager) Reconnect(sessionID string) (*protocol.Session, error) {
	m.mu.Lock()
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

	if existingClient != nil {
		m.suspendForwards(ms)
		existingClient.Close()
	}

	sshClient, err := connectSession(ms)
	if err != nil {
		ms.mu.Lock()
		ms.Status = "offline"
		ms.mu.Unlock()
		return nil, err
	}

	ms.mu.Lock()
	if ms.Status != "reconnecting" {
		ms.mu.Unlock()
		sshClient.Close()
		return nil, fmt.Errorf("session was disconnected while reconnecting")
	}
	ms.SSHClient = sshClient
	ms.Status = "connected"
	ms.lastActivity = time.Now()
	ms.mu.Unlock()

	m.mu.Lock()
	if m.defaultID == "" {
		m.defaultID = sessionID
	}
	m.mu.Unlock()

	m.restoreForwards(ms)
	m.ensureMonitor(ms)
	return toProtocolSession(ms), nil
}

// getSessionClient returns the SSH client for a session.
func (m *Manager) getSessionClient(sessionID string) (*ManagedSession, *ssh.Client, error) {
	m.mu.RLock()
	var ms *ManagedSession
	if sessionID != "" {
		ms = m.sessions[sessionID]
	} else if m.defaultID != "" {
		ms = m.sessions[m.defaultID]
	}
	m.mu.RUnlock()

	if ms == nil {
		return nil, nil, fmt.Errorf("session not found")
	}

	ms.mu.RLock()
	sshClient := ms.SSHClient
	ms.mu.RUnlock()

	if sshClient == nil {
		return nil, nil, fmt.Errorf("session not connected")
	}
	return ms, sshClient.Client, nil
}

func (m *Manager) Exec(sessionID, command string, timeout int, sudo bool, sudoPassword string, sudoUser string, sudoLogin bool, su bool, suPassword string, suUser string, suLogin bool) (*protocol.ExecResult, error) {
	return m.ExecWithStdin(sessionID, command, timeout, sudo, sudoPassword, sudoUser, sudoLogin, su, suPassword, suUser, suLogin, nil)
}

// ExecWithStdin is Exec plus optional stdin forwarded to the remote command.
// sshd already runs the exec payload with `$SHELL -c`, so the default path
// sends the command unchanged — wrapping with Go's %q would turn heredoc
// newlines into literal `\n` and break `cat > file << EOF`.
func (m *Manager) ExecWithStdin(sessionID, command string, timeout int, sudo bool, sudoPassword string, sudoUser string, sudoLogin bool, su bool, suPassword string, suUser string, suLogin bool, stdin []byte) (*protocol.ExecResult, error) {
	ms, sshConn, err := m.getSessionClient(sessionID)
	if err != nil {
		return nil, err
	}

	ms.mu.Lock()
	ms.lastActivity = time.Now()
	ms.mu.Unlock()

	session, err := sshConn.NewSession()
	if err != nil {
		return nil, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	var cmdToRun string
	switch {
	case sudo:
		// sudo does not invoke a shell, so redirections/pipes in the user
		// command must run under `sh -c`. Quote with POSIX singles so
		// multiline scripts and heredocs stay intact.
		sudoBase := "sudo"
		if sudoLogin {
			sudoBase = "sudo -i"
		} else if sudoUser != "" {
			sudoBase = fmt.Sprintf("sudo -u %s", sudoUser)
		}
		userCmd := "/bin/sh -c " + posixShellQuote(command)
		if sudoPassword != "" {
			cmdToRun = "echo " + posixShellQuote(sudoPassword) + " | " + sudoBase + " -S " + userCmd
		} else {
			cmdToRun = sudoBase + " " + userCmd
		}
	case su:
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
		quoted := posixShellQuote(command)
		if suPassword != "" {
			cmdToRun = "echo " + posixShellQuote(suPassword) + " | " + suBase + " -c " + quoted
		} else {
			cmdToRun = suBase + " -c " + quoted
		}
	default:
		cmdToRun = command
	}

	if timeout > 0 {
		// A bare SSH "signal" channel request is a no-op against most real
		// sshd implementations, so Signal(SIGKILL) below often does not
		// actually kill the remote process. Wrap the command so the
		// wrapping shell prints its PID (which `exec` preserves onto the
		// real command) before replacing itself — giving the timeout path
		// a real PID it can `kill -9` via a fresh session. execSessionTimeout
		// unwraps this marker before returning output to the caller.
		cmdToRun = "/bin/sh -c " + posixShellQuote(fmt.Sprintf("echo %s$$; exec %s", execPIDMarker, cmdToRun))
	}

	return m.execSession(session, cmdToRun, timeout, command, ms, sshConn, stdin)
}

// execPIDMarker prefixes the PID line printed by the timeout-bounded
// wrapper in Exec so execSession can find and strip it from stdout.
const execPIDMarker = "GSSH_EXEC_PID:"

func (m *Manager) execSession(session *ssh.Session, cmdToRun string, timeout int, originalCommand string, ms *ManagedSession, sshConn *ssh.Client, stdin []byte) (*protocol.ExecResult, error) {
	type result struct {
		stdoutBuf []byte
		stderrBuf []byte
		exitErr   error
	}
	done := make(chan result, 1)
	// Buffered so the goroutine below never blocks sending the PID even if
	// the timeout branch doesn't end up reading it (command finished first).
	pidCh := make(chan int, 1)

	if len(stdin) > 0 {
		session.Stdin = bytes.NewReader(stdin)
	}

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

		if err := session.Start(cmdToRun); err != nil {
			done <- result{nil, nil, err}
			return
		}

		var stdoutBuf []byte
		if timeout > 0 {
			// The marker line is printed by `echo` before the wrapping
			// shell execs into the real command, so it arrives almost
			// immediately regardless of how long the command itself runs.
			reader := bufio.NewReader(stdout)
			if line, readErr := reader.ReadString('\n'); readErr == nil {
				if pid, parseErr := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, execPIDMarker))); parseErr == nil {
					select {
					case pidCh <- pid:
					default:
					}
				}
			}
			rest, _ := io.ReadAll(reader)
			stdoutBuf = rest
		} else {
			stdoutBuf, _ = io.ReadAll(stdout)
		}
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
			// The PID line is printed before the wrapping shell execs into
			// the real command, so it's normally already buffered by the
			// time we get here; this bound just guards against an unlucky
			// interleaving rather than expecting a real wait.
			select {
			case pid := <-pidCh:
				killRemoteProcess(sshConn, pid)
			case <-time.After(2 * time.Second):
			}
			<-done
			if ms != nil {
				ms.mu.Lock()
				ms.LastCmd = originalCommand
				ms.mu.Unlock()
			}
			return &protocol.ExecResult{Stdout: "", Stderr: "", ExitCode: -1}, fmt.Errorf("command timed out")
		}
	} else {
		res = <-done
	}

	if ms != nil {
		ms.mu.Lock()
		ms.LastCmd = originalCommand
		ms.mu.Unlock()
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

func (m *Manager) List() []*protocol.Session {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]*protocol.Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		result = append(result, toProtocolSession(s))
	}
	return result
}

func (m *Manager) Use(sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.sessions[sessionID]; !ok {
		return fmt.Errorf("session not found")
	}

	m.defaultID = sessionID
	return nil
}

func (m *Manager) GetDefaultID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.defaultID
}

func (m *Manager) AddForward(sessionID, forwardType string, localPort, remotePort int) (*protocol.Forward, error) {
	ms, sshClient, err := m.getSessionClient(sessionID)
	if err != nil {
		return nil, err
	}

	forwarder, err := portforward.NewForwarder(sshClient, forwardType, localPort, remotePort)
	if err != nil {
		return nil, err
	}
	if err := forwarder.Start(); err != nil {
		forwarder.Close()
		return nil, err
	}

	id := uuid.New().String()[:8]
	forwarder.ID = id

	m.forwardMu.Lock()
	m.forwards[id] = forwarder
	if ms != nil {
		ms.mu.Lock()
		ms.Forwards[id] = forwarder
		ms.mu.Unlock()
	}
	m.forwardMu.Unlock()

	return &protocol.Forward{
		ID:     id,
		Type:   forwardType,
		Local:  localPort,
		Remote: remotePort,
	}, nil
}

func (m *Manager) ListForwards() []*protocol.Forward {
	m.forwardMu.RLock()
	defer m.forwardMu.RUnlock()

	result := make([]*protocol.Forward, 0, len(m.forwards))
	for _, f := range m.forwards {
		failed, lastErr := f.Status()
		entry := &protocol.Forward{
			ID:     f.ID,
			Type:   f.Type,
			Local:  f.LocalPort,
			Remote: f.RemotePort,
			Failed: failed,
		}
		if lastErr != nil {
			entry.LastErr = lastErr.Error()
		}
		result = append(result, entry)
	}
	return result
}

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

func (m *Manager) doSFTP(sessionID string) (*ManagedSession, *client.SFTPClient, error) {
	ms, sshConn, err := m.getSessionClient(sessionID)
	if err != nil {
		return nil, nil, err
	}

	sshClient := &client.SSHClient{Client: sshConn}
	sftpClient, err := sshClient.NewSFTPClient()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create SFTP client: %w", err)
	}

	ms.mu.Lock()
	ms.lastActivity = time.Now()
	ms.mu.Unlock()

	return ms, sftpClient, nil
}

func (m *Manager) SCP(sessionID, source, dest string, isUpload bool) (*protocol.SCPResult, error) {
	_, sftpClient, err := m.doSFTP(sessionID)
	if err != nil {
		return nil, err
	}
	defer sftpClient.Close()

	start := time.Now()
	var bytes int64
	var transferErr error

	if isUpload {
		bytes, transferErr = sftpClient.Upload(source, dest)
	} else {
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

func (m *Manager) Sync(sessionID, source, dest string, ignorePatterns []string) (*protocol.SCPResult, error) {
	_, sftpClient, err := m.doSFTP(sessionID)
	if err != nil {
		return nil, err
	}
	defer sftpClient.Close()

	start := time.Now()
	bytes, transferErr := sftpClient.SyncWithIgnore(source, dest, ignorePatterns)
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
		Message:  fmt.Sprintf("Synced %d bytes in %dms", bytes, duration),
		Bytes:    bytes,
		Duration: duration,
	}, nil
}

func (m *Manager) SyncWatch(sessionID, source, dest, name string, ignorePatterns []string) (*protocol.SyncWatchResult, error) {
	absSource, err := filepath.Abs(source)
	if err != nil {
		return nil, fmt.Errorf("invalid source path: %w", err)
	}

	if name == "" {
		m.syncMu.Lock()
		// A monotonic counter (not len(m.syncWatches)) so a name can never be
		// reused after an earlier watch with that name is stopped — the map
		// length shrinks/reuses slots but this only ever goes up.
		m.syncWatchSeq++
		name = fmt.Sprintf("sync_%d", m.syncWatchSeq)
		m.syncMu.Unlock()
	}

	m.syncMu.Lock()
	if existing, ok := m.syncWatches[name]; ok {
		existing.mu.Lock()
		status := existing.Status
		existing.mu.Unlock()
		if status != "stopped" {
			m.syncMu.Unlock()
			return &protocol.SyncWatchResult{Name: name, Source: absSource, Dest: dest, Status: status}, fmt.Errorf("sync watch %q already active", name)
		}
		delete(m.syncWatches, name)
	}

	w := &SyncWatch{
		Name:           name,
		Source:         absSource,
		Dest:           dest,
		IgnorePatterns: ignorePatterns,
		SessionID:      sessionID,
		Status:         "watching",
		done:           make(chan struct{}),
		idleCh:         make(chan struct{}, 1),
	}
	m.syncWatches[name] = w
	m.syncMu.Unlock()

	go m.watchLoop(w)
	return &protocol.SyncWatchResult{Name: name, Source: absSource, Dest: dest, Status: "watching"}, nil
}

func (m *Manager) watchLoop(w *SyncWatch) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		w.mu.Lock()
		w.Status = "stopped"
		w.LastErr = err
		w.mu.Unlock()
		return
	}
	defer watcher.Close()

	if err := watcher.Add(w.Source); err != nil {
		w.mu.Lock()
		w.Status = "stopped"
		w.LastErr = err
		w.mu.Unlock()
		return
	}
	// fsnotify does not watch recursively; add every existing subdirectory
	// so edits below the top level actually trigger a sync. Failing to add
	// an individual subdirectory (e.g. permission denied) is non-fatal —
	// keep watching everything else rather than aborting the whole watch.
	_ = filepath.WalkDir(w.Source, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == w.Source || !d.IsDir() {
			return nil
		}
		if addErr := watcher.Add(path); addErr != nil {
			log.Printf("[sync] failed to watch %s: %v", path, addErr)
		}
		return nil
	})

	var debounceTimer *time.Timer
	debounceCh := make(chan struct{}, 1)

	for {
		select {
		case <-w.done:
			return
		case event, ok := <-watcher.Events:
			if !ok {
				return
			}
			if event.Name == "" {
				continue
			}
			base := filepath.Base(event.Name)
			if base == ".gssh-sync-local-manifest.json" || base == ".gsshignore" {
				continue
			}
			if event.Op&fsnotify.Create != 0 {
				if info, statErr := os.Stat(event.Name); statErr == nil && info.IsDir() {
					if addErr := watcher.Add(event.Name); addErr != nil {
						log.Printf("[sync] failed to watch new directory %s: %v", event.Name, addErr)
					}
				}
			}
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			debounceTimer = time.AfterFunc(500*time.Millisecond, func() {
				select {
				case debounceCh <- struct{}{}:
				default:
				}
			})
		case <-debounceCh:
			m.runSync(w)
		case <-watcher.Errors:
		}
	}
}

func (m *Manager) runSync(w *SyncWatch) {
	w.mu.Lock()
	w.Status = "syncing"
	w.mu.Unlock()

	_, sftpClient, err := m.doSFTP(w.SessionID)
	if err != nil {
		w.mu.Lock()
		w.LastErr = err
		w.Status = "idle"
		w.mu.Unlock()
		w.signalIdle()
		return
	}

	bytes, transferErr := sftpClient.SyncWithIgnore(w.Source, w.Dest, w.IgnorePatterns)
	sftpClient.Close()

	w.mu.Lock()
	w.LastSync = time.Now()
	w.LastBytes = bytes
	w.LastErr = transferErr
	w.Status = "idle"
	w.mu.Unlock()

	w.signalIdle()
}

func (w *SyncWatch) signalIdle() {
	select {
	case w.idleCh <- struct{}{}:
	default:
	}
}

func (m *Manager) SyncStop(name string) error {
	m.syncMu.Lock()
	w, ok := m.syncWatches[name]
	if !ok {
		m.syncMu.Unlock()
		return fmt.Errorf("sync watch %q not found", name)
	}
	delete(m.syncWatches, name)
	m.syncMu.Unlock()

	w.mu.Lock()
	if w.Status == "stopped" {
		w.mu.Unlock()
		return nil
	}
	w.Status = "stopped"
	w.mu.Unlock()

	close(w.done)
	return nil
}

func (m *Manager) SyncList() []*protocol.SyncListResult {
	m.syncMu.RLock()
	watches := make([]*SyncWatch, 0, len(m.syncWatches))
	for _, w := range m.syncWatches {
		watches = append(watches, w)
	}
	m.syncMu.RUnlock()

	results := make([]*protocol.SyncListResult, 0, len(watches))
	for _, w := range watches {
		w.mu.Lock()
		r := &protocol.SyncListResult{
			Name:      w.Name,
			Source:    w.Source,
			Dest:      w.Dest,
			Status:    w.Status,
			LastBytes: w.LastBytes,
		}
		if !w.LastSync.IsZero() {
			r.LastSync = w.LastSync.Format("15:04:05")
		}
		w.mu.Unlock()
		results = append(results, r)
	}
	return results
}

func (m *Manager) WaitSync(name string) error {
	m.syncMu.RLock()
	w, ok := m.syncWatches[name]
	m.syncMu.RUnlock()
	if !ok {
		return nil
	}

	w.mu.Lock()
	status := w.Status
	w.mu.Unlock()

	if status == "idle" || status == "stopped" {
		return nil
	}

	<-w.idleCh
	return nil
}

func (m *Manager) ensureMonitor(ms *ManagedSession) {
	ms.mu.Lock()
	if ms.monitoring {
		ms.mu.Unlock()
		return
	}
	ms.monitoring = true
	ms.mu.Unlock()
	go m.monitorReconnect(ms)
}

func (m *Manager) suspendForwards(ms *ManagedSession) {
	ms.mu.RLock()
	forwards := make([]*portforward.Forwarder, 0, len(ms.Forwards))
	for _, f := range ms.Forwards {
		forwards = append(forwards, f)
	}
	ms.mu.RUnlock()
	for _, f := range forwards {
		f.Close()
	}
}

func (m *Manager) monitorReconnect(ms *ManagedSession) {
	defer func() {
		ms.mu.Lock()
		ms.monitoring = false
		ms.mu.Unlock()
	}()

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	retryDelay := 5 * time.Second
	var nextAttempt time.Time

	for range ticker.C {
		ms.mu.RLock()
		status := ms.Status
		sshClient := ms.SSHClient
		ms.mu.RUnlock()

		if status == "disconnected" || status == "removed" {
			return
		}

		if status == "connecting" || status == "reconnecting" {
			continue
		}

		if status == "connected" {
			ms.mu.RLock()
			idle := time.Since(ms.lastActivity)
			fwdCount := len(ms.Forwards)
			ms.mu.RUnlock()

			if idle > idleTimeout && fwdCount == 0 {
				// Keep the ManagedSession and its ID. Saved aliases resolve to this ID,
				// so deleting it made aliases impossible to reconnect after an idle
				// cleanup. We only release the SSH transport; Reconnect can restore it.
				log.Printf("session %s (%s@%s) idle for %v, releasing transport", ms.ID, ms.User, ms.Host, idle.Round(time.Second))
				ms.mu.Lock()
				c := ms.SSHClient
				ms.SSHClient = nil
				ms.Status = "disconnected"
				ms.mu.Unlock()
				if c != nil {
					c.Close()
				}
				continue
			}
		}

		isAlive := false
		if sshClient != nil && sshClient.Client != nil {
			aliveCh := make(chan bool, 1)
			go func() {
				_, _, err := sshClient.Client.SendRequest("keepalive@gssh", true, nil)
				aliveCh <- (err == nil)
			}()
			select {
			case isAlive = <-aliveCh:
			case <-time.After(5 * time.Second):
			}
		}

		if !isAlive {
			if time.Now().Before(nextAttempt) {
				continue
			}
			ms.mu.Lock()
			ms.Status = "reconnecting"
			if sshClient != nil {
				ms.SSHClient = nil
			}
			ms.mu.Unlock()

			if sshClient != nil {
				m.suspendForwards(ms)
				sshClient.Close()
			}

			newClient, err := connectSession(ms)
			if err != nil {
				ms.mu.Lock()
				if ms.Status != "disconnected" {
					ms.Status = "offline"
				}
				ms.mu.Unlock()
				nextAttempt = time.Now().Add(retryDelay)
				if retryDelay < time.Minute {
					retryDelay *= 2
					if retryDelay > time.Minute {
						retryDelay = time.Minute
					}
				}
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

			m.restoreForwards(ms)
			retryDelay = 5 * time.Second
			nextAttempt = time.Time{}
		}
	}
}

func (m *Manager) restoreForwards(ms *ManagedSession) {
	ms.mu.RLock()
	sshClient := ms.SSHClient
	ms.mu.RUnlock()

	if sshClient == nil {
		return
	}

	ms.mu.RLock()
	forwards := make([]*portforward.Forwarder, 0, len(ms.Forwards))
	for _, f := range ms.Forwards {
		forwards = append(forwards, f)
	}
	ms.mu.RUnlock()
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
