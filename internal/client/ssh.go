package client

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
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

type SSHClient struct {
	Client     *ssh.Client
	jumpClient *SSHClient // non-nil when connected via a jump host
}

type KeyboardInteractiveHandler struct {
	Password string
}

func (k *KeyboardInteractiveHandler) Challenge(name, instruction string, questions []string, echoes []bool) ([]string, error) {
	answers := make([]string, len(questions))
	for i := range questions {
		answers[i] = k.Password
	}
	return answers, nil
}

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

		// knownhosts returns KeyError both for an unknown host and when the
		// server presents a host-key algorithm not yet recorded for a known
		// host.  The latter is safe to learn: keep accepting the existing key
		// for its algorithm, while recording the additional algorithm.  A
		// different key for an already-recorded algorithm remains a mismatch.
		if len(keyErr.Want) == 0 || hostKeyAlgorithmIsUnknown(keyErr.Want, key) {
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

		return err
	}
}

func hostKeyAlgorithmIsUnknown(knownKeys []knownhosts.KnownKey, key ssh.PublicKey) bool {
	for _, knownKey := range knownKeys {
		if knownKey.Key.Type() == key.Type() {
			return false
		}
	}
	return true
}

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

	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	// Explicit TCP keepalives prevent NAT/firewall state from expiring while an
	// otherwise-idle SSH session is retained by the daemon.
	conn, err := (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).Dial("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to %s: %w", addr, err)
	}
	ncc, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("failed to establish SSH connection to %s: %w", addr, err)
	}
	client := ssh.NewClient(ncc, chans, reqs)

	return &SSHClient{Client: client}, nil
}

func buildAuthMethods(keyPath, password string) ([]ssh.AuthMethod, error) {
	var authMethods []ssh.AuthMethod

	if keyPath != "" {
		methods, err := NewAuthMethodsFromKeyPath(keyPath)
		if err != nil {
			return nil, err
		}
		authMethods = append(authMethods, methods...)
	}

	if password != "" {
		authMethods = append(authMethods, NewAuthMethodFromPassword(password))
		authMethods = append(authMethods, NewAuthMethodFromKeyboardInteractive(password))
	}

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

	return authMethods, nil
}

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

func NewAuthMethodFromPassword(password string) ssh.AuthMethod {
	return ssh.Password(password)
}

func NewAuthMethodFromKeyboardInteractive(password string) ssh.AuthMethod {
	handler := &KeyboardInteractiveHandler{Password: password}
	return ssh.KeyboardInteractive(handler.Challenge)
}

var DefaultSSHKeyPaths = []string{
	"~/.ssh/id_ed25519",
	"~/.ssh/id_rsa",
	"~/.ssh/id_ecdsa",
	"~/.ssh/id_ecdsa_sk",
	"~/.ssh/id_ed25519_sk",
	"~/.ssh/id_dsa",
}

func FindDefaultSSHKey() string {
	for _, path := range DefaultSSHKeyPaths {
		expanded := expandPath(path)
		if _, err := os.Stat(expanded); err == nil {
			return expanded
		}
	}
	return ""
}

func Connect(user, host string, port int, password, keyPath string) (*SSHClient, error) {
	authMethods, err := buildAuthMethods(keyPath, password)
	if err != nil {
		return nil, err
	}
	return NewSSHClient(user, host, port, authMethods...)
}

func (c *SSHClient) Exec(cmd string) (string, string, int, error) {
	session, err := c.Client.NewSession()
	if err != nil {
		return "", "", 0, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	termEnv := os.Getenv("TERM")
	if termEnv == "" {
		termEnv = "xterm-256color"
	}

	termWidth := 80
	termHeight := 24
	if err := session.RequestPty(termEnv, termWidth, termHeight, ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}); err != nil {
		return "", "", 0, fmt.Errorf("failed to request PTY: %w", err)
	}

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

func (c *SSHClient) Close() error {
	err := c.Client.Close()
	if c.jumpClient != nil {
		c.jumpClient.Close()
	}
	return err
}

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

	authMethods, err := buildAuthMethods(targetKeyPath, targetPassword)
	if err != nil {
		conn.Close()
		jumpSSH.Close()
		return nil, err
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

func (c *SSHClient) LocalForward(localPort, remotePort int) (net.Listener, error) {
	return c.Client.Listen("tcp", fmt.Sprintf("localhost:%d", localPort))
}

type SFTPClient struct {
	Client *sftp.Client
}

func (c *SSHClient) NewSFTPClient() (*SFTPClient, error) {
	sftpClient, err := sftp.NewClient(c.Client)
	if err != nil {
		return nil, fmt.Errorf("failed to create SFTP client: %w", err)
	}
	return &SFTPClient{Client: sftpClient}, nil
}

func (s *SFTPClient) Upload(localPath, remotePath string) (int64, error) {
	localInfo, err := os.Stat(localPath)
	if err != nil {
		return 0, fmt.Errorf("failed to stat local path: %w", err)
	}

	if !localInfo.IsDir() {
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

	// Write to a temp remote path and rename into place so a failed/aborted
	// transfer never leaves a truncated file at remotePath.
	tmpRemotePath := fmt.Sprintf("%s.gssh-tmp-%d", remotePath, time.Now().UnixNano())
	remoteFile, err := s.Client.Create(tmpRemotePath)
	if err != nil {
		return 0, fmt.Errorf("failed to create remote file: %w", err)
	}

	written, copyErr := io.Copy(remoteFile, localFile)
	closeErr := remoteFile.Close()
	if copyErr != nil || closeErr != nil {
		s.Client.Remove(tmpRemotePath)
		if copyErr != nil {
			return 0, fmt.Errorf("failed to upload file: %w", copyErr)
		}
		return 0, fmt.Errorf("failed to close remote file: %w", closeErr)
	}

	s.Client.Chmod(tmpRemotePath, localInfo.Mode())

	if err := s.Client.PosixRename(tmpRemotePath, remotePath); err != nil {
		s.Client.Remove(tmpRemotePath)
		return 0, fmt.Errorf("failed to finalize remote file: %w", err)
	}

	return written, nil
}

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

	// Write to a temp file in the same directory and rename into place so a
	// failed/aborted transfer never clobbers an existing localPath.
	destDir := filepath.Dir(localPath)
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return 0, fmt.Errorf("failed to create local directory: %w", err)
	}
	tmpFile, err := os.CreateTemp(destDir, ".gssh-tmp-*")
	if err != nil {
		return 0, fmt.Errorf("failed to create local file: %w", err)
	}
	tmpPath := tmpFile.Name()

	written, copyErr := io.Copy(tmpFile, remoteFile)
	closeErr := tmpFile.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(tmpPath)
		if copyErr != nil {
			return 0, fmt.Errorf("failed to download file: %w", copyErr)
		}
		return 0, fmt.Errorf("failed to close local file: %w", closeErr)
	}

	remoteInfo, err := s.Client.Stat(remotePath)
	if err == nil {
		os.Chmod(tmpPath, remoteInfo.Mode())
	}

	if err := os.Rename(tmpPath, localPath); err != nil {
		os.Remove(tmpPath)
		return 0, fmt.Errorf("failed to finalize local file: %w", err)
	}

	return written, nil
}

func (s *SFTPClient) Close() error {
	return s.Client.Close()
}

func checkPathTraversal(relPath string) error {
	if !filepath.IsLocal(relPath) {
		return fmt.Errorf("path traversal detected: %s escapes destination", relPath)
	}
	return nil
}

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

type fileCacheEntry struct {
	Size    int64  `json:"size"`
	Mtime   int64  `json:"mtime"`
	MD5Hash string `json:"md5"`
}

type syncManifest struct {
	Files map[string]fileCacheEntry `json:"files"`
}

const manifestName = ".gssh-sync-manifest.json"

func readManifest(localPath string) (*syncManifest, error) {
	manifestPath := filepath.Join(localPath, manifestName)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, nil
	}
	var m syncManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, nil
	}
	if m.Files == nil {
		m.Files = make(map[string]fileCacheEntry)
	}
	return &m, nil
}

func writeManifest(localPath string, m *syncManifest) error {
	manifestPath := filepath.Join(localPath, manifestName)
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(manifestPath, data, 0644)
}

func (s *SFTPClient) readRemoteManifest(remoteDir string) (*syncManifest, error) {
	manifestPath := filepath.ToSlash(filepath.Join(remoteDir, manifestName))
	f, err := s.Client.Open(manifestPath)
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	var m syncManifest
	if err := json.NewDecoder(f).Decode(&m); err != nil {
		return nil, nil
	}
	if m.Files == nil {
		m.Files = make(map[string]fileCacheEntry)
	}
	return &m, nil
}

func (s *SFTPClient) writeRemoteManifest(remoteDir string, m *syncManifest) error {
	manifestPath := filepath.ToSlash(filepath.Join(remoteDir, manifestName))
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	f, err := s.Client.Create(manifestPath)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(data)
	return err
}

func fileMD5(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func getFileHash(fpath string, info os.FileInfo, cache *syncManifest, relPath string) (string, error) {
	if entry, ok := cache.Files[relPath]; ok && entry.Size == info.Size() && entry.Mtime == info.ModTime().Unix() {
		return entry.MD5Hash, nil
	}
	hash, err := fileMD5(fpath)
	if err != nil {
		return "", err
	}
	cache.Files[relPath] = fileCacheEntry{
		Size:    info.Size(),
		Mtime:   info.ModTime().Unix(),
		MD5Hash: hash,
	}
	return hash, nil
}

func (s *SFTPClient) SyncWithIgnore(localPath, remotePath string, ignorePatterns []string) (int64, error) {
	localCache, _ := readManifest(localPath)
	if localCache == nil {
		localCache = &syncManifest{Files: make(map[string]fileCacheEntry)}
	}

	remoteManifest, _ := s.readRemoteManifest(remotePath)
	if remoteManifest == nil {
		remoteManifest = &syncManifest{Files: make(map[string]fileCacheEntry)}
	}

	newManifest := &syncManifest{Files: make(map[string]fileCacheEntry)}

	s.Client.MkdirAll(remotePath)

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
			return nil
		}
		relSlash := filepath.ToSlash(relPath)

		if info.IsDir() {
			if len(ignorePatterns) > 0 && matchesIgnore(relSlash, true, ignorePatterns) {
				return filepath.SkipDir
			}
			return nil
		}
		if len(ignorePatterns) > 0 && matchesIgnore(relSlash, false, ignorePatterns) {
			return nil
		}
		if filepath.Base(fpath) == manifestName {
			return nil
		}

		hash, err := getFileHash(fpath, info, localCache, relSlash)
		if err != nil {
			return fmt.Errorf("hash %s: %w", relPath, err)
		}
		newManifest.Files[relSlash] = fileCacheEntry{
			Size:    info.Size(),
			Mtime:   info.ModTime().Unix(),
			MD5Hash: hash,
		}

		if remoteEntry, ok := remoteManifest.Files[relSlash]; ok && remoteEntry.MD5Hash == hash {
			return nil
		}

		targetPath := filepath.ToSlash(filepath.Join(remotePath, relPath))
		if dir := filepath.ToSlash(filepath.Dir(targetPath)); dir != "." {
			s.Client.MkdirAll(dir)
		}
		written, err := s.uploadFile(fpath, targetPath)
		if err != nil {
			return fmt.Errorf("upload %s: %w", relPath, err)
		}
		totalWritten += written
		return nil
	})
	if err != nil {
		return totalWritten, err
	}

	if err := writeManifest(localPath, newManifest); err != nil {
		return totalWritten, fmt.Errorf("write local manifest: %w", err)
	}
	if err := s.writeRemoteManifest(remotePath, newManifest); err != nil {
		return totalWritten, fmt.Errorf("write remote manifest: %w", err)
	}

	return totalWritten, nil
}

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
