package client

import (
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// SSHClient encapsulates SSH connection logic
type SSHClient struct {
	Client     *ssh.Client
	jumpClient *SSHClient // non-nil when connected via a jump host
}

// KeyboardInteractiveHandler handles keyboard-interactive authentication
type KeyboardInteractiveHandler struct {
	Password string
}

// Challenge implements ssh.KeyboardInteractiveChallenge
func (k *KeyboardInteractiveHandler) Challenge(name, instruction string, questions []string, echoes []bool) ([]string, error) {
	answers := make([]string, len(questions))
	for i := range questions {
		answers[i] = k.Password
	}
	return answers, nil
}

// knownHostsCallback is a host key callback that implements Trust-On-First-Use (TOFU).
// It verifies keys against known_hosts and automatically adds unknown keys.
func knownHostsCallback(knownHostsPath string, cb ssh.HostKeyCallback) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := cb(hostname, remote, key)
		if err == nil {
			return nil
		}

		keyErr, ok := err.(*knownhosts.KeyError)
		if !ok {
			return err
		}

		if len(keyErr.Want) == 0 {
			// Unknown key — add it (TOFU)
			f, fErr := os.OpenFile(knownHostsPath, os.O_APPEND|os.O_WRONLY, 0600)
			if fErr != nil {
				return fmt.Errorf("failed to open known_hosts for appending: %w", fErr)
			}
			defer f.Close()

			addresses := []string{knownhosts.Normalize(hostname)}
			if remoteString := remote.String(); remoteString != hostname {
				addresses = append(addresses, knownhosts.Normalize(remoteString))
			}

			line := knownhosts.Line(addresses, key)
			if _, wErr := f.WriteString(line + "\n"); wErr != nil {
				return fmt.Errorf("failed to append key to known_hosts: %w", wErr)
			}
			return nil
		}

		// Key mismatch — security risk, reject
		return err
	}
}

// getHostKeyCallback returns a TOFU-aware host key callback backed by ~/.ssh/known_hosts.
func getHostKeyCallback() (ssh.HostKeyCallback, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("could not get user home dir: %w", err)
	}

	knownHostsPath := filepath.Join(homeDir, ".ssh", "known_hosts")

	if err := os.MkdirAll(filepath.Dir(knownHostsPath), 0700); err != nil {
		return nil, fmt.Errorf("failed to create .ssh directory: %w", err)
	}

	if _, err := os.Stat(knownHostsPath); os.IsNotExist(err) {
		f, err := os.OpenFile(knownHostsPath, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, fmt.Errorf("failed to create known_hosts file: %w", err)
		}
		f.Close()
	}

	cb, err := knownhosts.New(knownHostsPath)
	if err != nil {
		return nil, fmt.Errorf("failed to create knownhosts callback: %w", err)
	}

	return knownHostsCallback(knownHostsPath, cb), nil
}

// NewSSHClient creates a new SSH client
func NewSSHClient(user, host string, port int, authMethods ...ssh.AuthMethod) (*SSHClient, error) {
	hostKeyCallback, err := getHostKeyCallback()
	if err != nil {
		return nil, fmt.Errorf("failed to get host key callback: %w", err)
	}

	config := &ssh.ClientConfig{
		User:            user,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
		Timeout:         10 * time.Second,
	}

	addr := fmt.Sprintf("%s:%d", host, port)
	client, err := ssh.Dial("tcp", addr, config)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to %s: %w", addr, err)
	}

	return &SSHClient{Client: client}, nil
}

// NewAuthMethodsFromKeyPath creates SSH auth methods from a key file
func NewAuthMethodsFromKeyPath(keyPath string) ([]ssh.AuthMethod, error) {
	keyPath = expandPath(keyPath)

	key, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("unable to read private key: %w", err)
	}

	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("unable to parse private key: %w", err)
	}

	return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
}

// NewAuthMethodFromPassword creates SSH auth method from password
func NewAuthMethodFromPassword(password string) ssh.AuthMethod {
	return ssh.Password(password)
}

// NewAuthMethodFromKeyboardInteractive creates keyboard-interactive auth
func NewAuthMethodFromKeyboardInteractive(password string) ssh.AuthMethod {
	handler := &KeyboardInteractiveHandler{Password: password}
	return ssh.KeyboardInteractive(handler.Challenge)
}

// DefaultSSHKeyPaths lists the standard SSH private key locations checked for default key auth.
var DefaultSSHKeyPaths = []string{
	"~/.ssh/id_ed25519",
	"~/.ssh/id_rsa",
	"~/.ssh/id_ecdsa",
	"~/.ssh/id_ecdsa_sk",
	"~/.ssh/id_ed25519_sk",
	"~/.ssh/id_dsa",
}

// FindDefaultSSHKey returns the path of the first existing default SSH key.
// Returns empty string if no default key is found.
func FindDefaultSSHKey() string {
	for _, path := range DefaultSSHKeyPaths {
		expanded := expandPath(path)
		if _, err := os.Stat(expanded); err == nil {
			return expanded
		}
	}
	return ""
}

// Connect establishes an SSH connection.
// When neither password nor keyPath is provided, it automatically searches
// standard SSH key locations (~/.ssh/id_ed25519, id_rsa, etc.) for key auth.
func Connect(user, host string, port int, password, keyPath string) (*SSHClient, error) {
	var authMethods []ssh.AuthMethod

	if keyPath != "" {
		methods, err := NewAuthMethodsFromKeyPath(keyPath)
		if err != nil {
			return nil, err
		}
		authMethods = append(authMethods, methods...)
	}

	if password != "" {
		// Try both password and keyboard-interactive
		authMethods = append(authMethods, NewAuthMethodFromPassword(password))
		authMethods = append(authMethods, NewAuthMethodFromKeyboardInteractive(password))
	}

	// If no auth method provided, try SSH agent first, then fall back to default SSH keys
	if len(authMethods) == 0 {
		if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
			if agentClient, err := net.Dial("unix", sock); err == nil {
				ag := agent.NewClient(agentClient)
				signers, err := ag.Signers()
				if err == nil && len(signers) > 0 {
					authMethods = append(authMethods, ssh.PublicKeys(signers...))
				}
			}
		}
	}

	if len(authMethods) == 0 {
		defaultKey := FindDefaultSSHKey()
		if defaultKey == "" {
			return nil, fmt.Errorf("no authentication method provided (no password, no key, and no default SSH key found at %v)", DefaultSSHKeyPaths)
		}
		methods, err := NewAuthMethodsFromKeyPath(defaultKey)
		if err != nil {
			return nil, fmt.Errorf("failed to load default SSH key %s: %w", defaultKey, err)
		}
		authMethods = append(authMethods, methods...)
	}

	return NewSSHClient(user, host, port, authMethods...)
}

// Exec executes a command on the remote host using an interactive login shell
func (c *SSHClient) Exec(cmd string) (string, string, int, error) {
	session, err := c.Client.NewSession()
	if err != nil {
		return "", "", 0, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	// Get terminal info for PTY
	// Use default term if not available
	termEnv := os.Getenv("TERM")
	if termEnv == "" {
		termEnv = "xterm-256color"
	}

	// Request PTY for interactive shell
	termWidth := 80
	termHeight := 24
	if err := session.RequestPty(termEnv, termWidth, termHeight, ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}); err != nil {
		return "", "", 0, fmt.Errorf("failed to request PTY: %w", err)
	}

	// Execute command using login shell to load user config files (.zprofile, .bash_profile, etc.)
	// Using -l for login shell, -c to execute command
	fullCmd := fmt.Sprintf("/bin/zsh -l -c %q", cmd)

	output, err := session.CombinedOutput(fullCmd)
	if err != nil {
		exitErr, ok := err.(*ssh.ExitError)
		if ok {
			return string(output), "", exitErr.ExitStatus(), nil
		}
		return string(output), "", 0, err
	}

	return string(output), "", 0, nil
}

// Close closes the SSH connection and any underlying jump-host connection
func (c *SSHClient) Close() error {
	err := c.Client.Close()
	if c.jumpClient != nil {
		c.jumpClient.Close()
	}
	return err
}

// ConnectViaJump connects to targetHost:targetPort through a jump/bastion host.
// The jump host connection is owned by the returned SSHClient and closed with it.
func ConnectViaJump(
	jumpUser, jumpHost string, jumpPort int, jumpPassword, jumpKeyPath string,
	targetUser, targetHost string, targetPort int, targetPassword, targetKeyPath string,
) (*SSHClient, error) {
	jumpSSH, err := Connect(jumpUser, jumpHost, jumpPort, jumpPassword, jumpKeyPath)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to jump host %s@%s:%d: %w", jumpUser, jumpHost, jumpPort, err)
	}

	targetAddr := fmt.Sprintf("%s:%d", targetHost, targetPort)
	conn, err := jumpSSH.Client.Dial("tcp", targetAddr)
	if err != nil {
		jumpSSH.Close()
		return nil, fmt.Errorf("failed to dial %s via jump host: %w", targetAddr, err)
	}

	var authMethods []ssh.AuthMethod
	if targetKeyPath != "" {
		methods, err := NewAuthMethodsFromKeyPath(targetKeyPath)
		if err != nil {
			conn.Close()
			jumpSSH.Close()
			return nil, err
		}
		authMethods = append(authMethods, methods...)
	}
	if targetPassword != "" {
		authMethods = append(authMethods, NewAuthMethodFromPassword(targetPassword))
		authMethods = append(authMethods, NewAuthMethodFromKeyboardInteractive(targetPassword))
	}
	if len(authMethods) == 0 {
		defaultKey := FindDefaultSSHKey()
		if defaultKey == "" {
			conn.Close()
			jumpSSH.Close()
			return nil, fmt.Errorf("no authentication method provided for target host (no password, no key, and no default SSH key found at %v)", DefaultSSHKeyPaths)
		}
		methods, err := NewAuthMethodsFromKeyPath(defaultKey)
		if err != nil {
			conn.Close()
			jumpSSH.Close()
			return nil, fmt.Errorf("failed to load default SSH key %s for target host: %w", defaultKey, err)
		}
		authMethods = append(authMethods, methods...)
	}

	hostKeyCallback, err := getHostKeyCallback()
	if err != nil {
		conn.Close()
		jumpSSH.Close()
		return nil, err
	}

	config := &ssh.ClientConfig{
		User:            targetUser,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
		Timeout:         10 * time.Second,
	}

	ncc, chans, reqs, err := ssh.NewClientConn(conn, targetAddr, config)
	if err != nil {
		conn.Close()
		jumpSSH.Close()
		return nil, fmt.Errorf("failed to establish SSH connection to %s via jump host: %w", targetAddr, err)
	}

	return &SSHClient{
		Client:     ssh.NewClient(ncc, chans, reqs),
		jumpClient: jumpSSH,
	}, nil
}

// LocalForward creates a local port forward (localhost -> remote)
func (c *SSHClient) LocalForward(localPort, remotePort int) (net.Listener, error) {
	return c.Client.Listen("tcp", fmt.Sprintf("localhost:%d", localPort))
}

// SFTPClient wraps SFTP client for file transfers
type SFTPClient struct {
	Client *sftp.Client
}

// NewSFTPClient creates a new SFTP client from SSH client
func (c *SSHClient) NewSFTPClient() (*SFTPClient, error) {
	sftpClient, err := sftp.NewClient(c.Client)
	if err != nil {
		return nil, fmt.Errorf("failed to create SFTP client: %w", err)
	}
	return &SFTPClient{Client: sftpClient}, nil
}

// Upload uploads a local file or directory to remote
func (s *SFTPClient) Upload(localPath, remotePath string) (int64, error) {
	localInfo, err := os.Stat(localPath)
	if err != nil {
		return 0, fmt.Errorf("failed to stat local path: %w", err)
	}

	if !localInfo.IsDir() {
		// If remote path ends with '/', treat it as a directory and append the filename
		if strings.HasSuffix(remotePath, "/") {
			remotePath = remotePath + filepath.Base(localPath)
		}
		return s.uploadFile(localPath, remotePath)
	}

	var totalWritten int64
	err = filepath.Walk(localPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(localPath, path)
		if err != nil {
			return err
		}

		targetPath := filepath.ToSlash(filepath.Join(remotePath, relPath))

		if info.IsDir() {
			s.Client.MkdirAll(targetPath)
			return nil
		}

		// Sync logic
		remoteInfo, err := s.Client.Stat(targetPath)
		if err == nil && remoteInfo.Size() == info.Size() && remoteInfo.ModTime().Unix() == info.ModTime().Unix() {
			return nil
		}

		written, err := s.uploadFile(path, targetPath)
		if err != nil {
			return err
		}

		totalWritten += written
		s.Client.Chtimes(targetPath, info.ModTime(), info.ModTime())

		return nil
	})

	return totalWritten, err
}

func (s *SFTPClient) uploadFile(localPath, remotePath string) (int64, error) {
	localFile, err := os.Open(localPath)
	if err != nil {
		return 0, fmt.Errorf("failed to open local file: %w", err)
	}
	defer localFile.Close()

	localInfo, err := localFile.Stat()
	if err != nil {
		return 0, fmt.Errorf("failed to stat local file: %w", err)
	}

	remoteFile, err := s.Client.Create(remotePath)
	if err != nil {
		return 0, fmt.Errorf("failed to create remote file: %w", err)
	}
	defer remoteFile.Close()

	written, err := io.Copy(remoteFile, localFile)
	if err != nil {
		return 0, fmt.Errorf("failed to upload file: %w", err)
	}

	// Set file permissions
	s.Client.Chmod(remotePath, localInfo.Mode())

	return written, nil
}

// Download downloads a remote file or directory to local
func (s *SFTPClient) Download(remotePath, localPath string) (int64, error) {
	remoteInfo, err := s.Client.Stat(remotePath)
	if err != nil {
		return 0, fmt.Errorf("failed to stat remote path: %w", err)
	}

	if !remoteInfo.IsDir() {
		return s.downloadFile(remotePath, localPath)
	}

	var totalWritten int64
	walker := s.Client.Walk(remotePath)
	for walker.Step() {
		if walker.Err() != nil {
			return totalWritten, walker.Err()
		}

		path := walker.Path()
		info := walker.Stat()

		relPath, err := filepath.Rel(remotePath, path)
		if err != nil {
			return totalWritten, err
		}

		if err := checkPathTraversal(relPath); err != nil {
			return totalWritten, err
		}

		targetPath := filepath.Join(localPath, relPath)

		if info.IsDir() {
			os.MkdirAll(targetPath, info.Mode())
			continue
		}

		// Sync logic
		localInfo, err := os.Stat(targetPath)
		if err == nil && localInfo.Size() == info.Size() && localInfo.ModTime().Unix() == info.ModTime().Unix() {
			continue
		}

		written, err := s.downloadFile(path, targetPath)
		if err != nil {
			return totalWritten, err
		}

		totalWritten += written
		os.Chtimes(targetPath, info.ModTime(), info.ModTime())
	}

	return totalWritten, nil
}

func (s *SFTPClient) downloadFile(remotePath, localPath string) (int64, error) {
	remoteFile, err := s.Client.Open(remotePath)
	if err != nil {
		return 0, fmt.Errorf("failed to open remote file: %w", err)
	}
	defer remoteFile.Close()

	localFile, err := os.Create(localPath)
	if err != nil {
		return 0, fmt.Errorf("failed to create local file: %w", err)
	}
	defer localFile.Close()

	written, err := io.Copy(localFile, remoteFile)
	if err != nil {
		return 0, fmt.Errorf("failed to download file: %w", err)
	}

	// Get remote file info to set local permissions
	remoteInfo, err := s.Client.Stat(remotePath)
	if err == nil {
		os.Chmod(localPath, remoteInfo.Mode())
	}

	return written, nil
}

// List lists files in a remote directory
func (s *SFTPClient) List(path string) ([]string, error) {
	entries, err := s.Client.ReadDir(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read directory: %w", err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names, nil
}

// Mkdir creates a remote directory
func (s *SFTPClient) Mkdir(path string) error {
	return s.Client.Mkdir(path)
}

// Remove removes a remote file
func (s *SFTPClient) Remove(path string) error {
	return s.Client.Remove(path)
}

// Stat gets remote file info
func (s *SFTPClient) Stat(path string) (os.FileInfo, error) {
	return s.Client.Stat(path)
}

// Close closes the SFTP client
func (s *SFTPClient) Close() error {
	return s.Client.Close()
}

// TransferResult represents the result of a file transfer
type TransferResult struct {
	Bytes    int64
	Duration time.Duration
}

// TransferWithProgress uploads or downloads a file with progress callback
func (s *SFTPClient) TransferWithProgress(isUpload bool, src, dst string, progress func(int64)) (*TransferResult, error) {
	start := time.Now()

	if isUpload {
		result, err := s.uploadWithProgress(src, dst, progress)
		if err != nil {
			return nil, err
		}
		return &TransferResult{
			Bytes:    result,
			Duration: time.Since(start),
		}, nil
	} else {
		result, err := s.downloadWithProgress(src, dst, progress)
		if err != nil {
			return nil, err
		}
		return &TransferResult{
			Bytes:    result,
			Duration: time.Since(start),
		}, nil
	}
}

func (s *SFTPClient) uploadWithProgress(localPath, remotePath string, progress func(int64)) (int64, error) {
	localFile, err := os.Open(localPath)
	if err != nil {
		return 0, fmt.Errorf("failed to open local file: %w", err)
	}
	defer localFile.Close()

	localInfo, err := localFile.Stat()
	if err != nil {
		return 0, fmt.Errorf("failed to stat local file: %w", err)
	}

	remoteFile, err := s.Client.Create(remotePath)
	if err != nil {
		return 0, fmt.Errorf("failed to create remote file: %w", err)
	}
	defer remoteFile.Close()

	// Create a writer with progress tracking
	writer := &progressWriter{
		w:        remoteFile,
		progress: progress,
		total:    localInfo.Size(),
	}

	written, err := io.Copy(writer, localFile)
	if err != nil {
		return 0, fmt.Errorf("failed to upload file: %w", err)
	}

	// Set file permissions
	s.Client.Chmod(remotePath, localInfo.Mode())

	return written, nil
}

func (s *SFTPClient) downloadWithProgress(remotePath, localPath string, progress func(int64)) (int64, error) {
	remoteFile, err := s.Client.Open(remotePath)
	if err != nil {
		return 0, fmt.Errorf("failed to open remote file: %w", err)
	}
	defer remoteFile.Close()

	remoteInfo, err := s.Client.Stat(remotePath)
	if err != nil {
		return 0, fmt.Errorf("failed to stat remote file: %w", err)
	}

	localFile, err := os.Create(localPath)
	if err != nil {
		return 0, fmt.Errorf("failed to create local file: %w", err)
	}
	defer localFile.Close()

	// Create a writer with progress tracking
	writer := &progressWriter{
		w:        localFile,
		progress: progress,
		total:    remoteInfo.Size(),
	}

	written, err := io.Copy(writer, remoteFile)
	if err != nil {
		return 0, fmt.Errorf("failed to download file: %w", err)
	}

	// Set local file permissions
	os.Chmod(localPath, remoteInfo.Mode())

	return written, nil
}

type progressWriter struct {
	w        io.Writer
	progress func(int64)
	total    int64
	written  int64
}

func (pw *progressWriter) Write(p []byte) (n int, err error) {
	n, err = pw.w.Write(p)
	pw.written += int64(n)
	if pw.progress != nil {
		pw.progress(pw.written)
	}
	return
}

// checkPathTraversal ensures that relPath does not escape the destination directory
func checkPathTraversal(relPath string) error {
	if !filepath.IsLocal(relPath) {
		return fmt.Errorf("path traversal detected: %s escapes destination", relPath)
	}
	return nil
}

// ParseIgnoreFile reads an ignore file and returns patterns (gitignore-style).
func ParseIgnoreFile(fpath string) ([]string, error) {
	data, err := os.ReadFile(fpath)
	if err != nil {
		return nil, err
	}
	var patterns []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		patterns = append(patterns, line)
	}
	return patterns, nil
}

// matchesIgnore reports whether relPath (forward-slash, relative to sync root) matches any ignore pattern.
func matchesIgnore(relPath string, isDir bool, patterns []string) bool {
	base := path.Base(relPath)
	for _, pat := range patterns {
		dirOnly := strings.HasSuffix(pat, "/")
		if dirOnly && !isDir {
			continue
		}
		p := strings.TrimSuffix(strings.TrimPrefix(pat, "/"), "/")
		if strings.Contains(p, "/") {
			if matched, _ := path.Match(p, relPath); matched {
				return true
			}
		} else {
			if matched, _ := path.Match(p, base); matched {
				return true
			}
		}
	}
	return false
}

// SyncWithIgnore syncs localPath directory to remotePath, skipping paths that match ignorePatterns.
func (s *SFTPClient) SyncWithIgnore(localPath, remotePath string, ignorePatterns []string) (int64, error) {
	var totalWritten int64
	err := filepath.Walk(localPath, func(fpath string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		relPath, err := filepath.Rel(localPath, fpath)
		if err != nil {
			return err
		}
		if relPath == "." {
			s.Client.MkdirAll(remotePath)
			return nil
		}
		relSlash := filepath.ToSlash(relPath)
		if len(ignorePatterns) > 0 && matchesIgnore(relSlash, info.IsDir(), ignorePatterns) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		targetPath := filepath.ToSlash(filepath.Join(remotePath, relPath))
		if info.IsDir() {
			s.Client.MkdirAll(targetPath)
			return nil
		}
		remoteInfo, statErr := s.Client.Stat(targetPath)
		if statErr == nil && remoteInfo.Size() == info.Size() && remoteInfo.ModTime().Unix() == info.ModTime().Unix() {
			return nil
		}
		written, err := s.uploadFile(fpath, targetPath)
		if err != nil {
			return err
		}
		totalWritten += written
		s.Client.Chtimes(targetPath, info.ModTime(), info.ModTime())
		return nil
	})
	return totalWritten, err
}

// expandPath expands ~ to home directory
func expandPath(path string) string {
	if len(path) > 0 && path[0] == '~' {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return path
		}
		return filepath.Join(homeDir, path[1:])
	}
	return path
}
