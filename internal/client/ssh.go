package client

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SSHClient encapsulates SSH connection logic
type SSHClient struct {
	Client *ssh.Client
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

// NewSSHClient creates a new SSH client
func NewSSHClient(user, host string, port int, authMethods ...ssh.AuthMethod) (*SSHClient, error) {
	config := &ssh.ClientConfig{
		User:            user,
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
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

// Connect establishes an SSH connection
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

	// If no auth methods, return error
	if len(authMethods) == 0 {
		return nil, fmt.Errorf("no authentication method provided")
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

// Close closes the SSH connection
func (c *SSHClient) Close() error {
	return c.Client.Close()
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

// Upload uploads a local file to remote
func (s *SFTPClient) Upload(localPath, remotePath string) (int64, error) {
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

// Download downloads a remote file to local
func (s *SFTPClient) Download(remotePath, localPath string) (int64, error) {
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

// expandPath expands ~ to home directory
func expandPath(path string) string {
	if len(path) > 0 && path[0] == '~' {
		usr, err := user.Current()
		if err != nil {
			return path
		}
		return filepath.Join(usr.HomeDir, path[1:])
	}
	return path
}
