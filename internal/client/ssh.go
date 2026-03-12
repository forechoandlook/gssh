package client

import (
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"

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

// Exec executes a command on the remote host
func (c *SSHClient) Exec(cmd string) (string, string, int, error) {
	session, err := c.Client.NewSession()
	if err != nil {
		return "", "", 0, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	output, err := session.CombinedOutput(cmd)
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
