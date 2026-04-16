package client

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpandPath(t *testing.T) {
	tempDir := overrideHomeDir(t)

	tests := []struct {
		input    string
		expected string
	}{
		{"~/.ssh/id_rsa", filepath.Join(tempDir, ".ssh/id_rsa")},
		{"/var/log/syslog", "/var/log/syslog"},
		{"relative/path", "relative/path"},
	}

	for _, tc := range tests {
		actual := expandPath(tc.input)
		if actual != tc.expected {
			t.Errorf("expandPath(%q) = %q, want %q", tc.input, actual, tc.expected)
		}
	}
}

func TestFindDefaultSSHKey(t *testing.T) {
	tempDir := overrideHomeDir(t)

	// Test when no key exists
	key := FindDefaultSSHKey()
	if key != "" {
		t.Errorf("FindDefaultSSHKey() = %q, want empty string when no keys exist", key)
	}

	// Create a dummy key
	sshDir := filepath.Join(tempDir, ".ssh")
	err := os.MkdirAll(sshDir, 0700)
	if err != nil {
		t.Fatalf("Failed to create .ssh dir: %v", err)
	}

	dummyKeyPath := filepath.Join(sshDir, "id_rsa")
	err = os.WriteFile(dummyKeyPath, []byte("dummy key"), 0600)
	if err != nil {
		t.Fatalf("Failed to create dummy key: %v", err)
	}

	// Test when key exists
	key = FindDefaultSSHKey()
	if key != dummyKeyPath {
		t.Errorf("FindDefaultSSHKey() = %q, want %q", key, dummyKeyPath)
	}
}

func TestNewAuthMethodsFromKeyPath(t *testing.T) {
	tempDir := overrideHomeDir(t)

	nonExistentPath := filepath.Join(tempDir, "non_existent_key")
	_, err := NewAuthMethodsFromKeyPath(nonExistentPath)
	if err == nil {
		t.Errorf("NewAuthMethodsFromKeyPath() expected error for non-existent path, got nil")
	}

	// Also try an existing file but invalid key
	invalidKeyPath := filepath.Join(tempDir, "invalid_key")
	err = os.WriteFile(invalidKeyPath, []byte("invalid key content"), 0600)
	if err != nil {
		t.Fatalf("Failed to create invalid key: %v", err)
	}

	_, err = NewAuthMethodsFromKeyPath(invalidKeyPath)
	if err == nil {
		t.Errorf("NewAuthMethodsFromKeyPath() expected error for invalid key, got nil")
	}
}

func TestConnectViaJump(t *testing.T) {
	tempDir := overrideHomeDir(t)
	_ = tempDir // to avoid unused variable

	// We start a dummy server. It supports direct-tcpip.
	// Since startDummySSHServer handles direct-tcpip by dialing the target,
	// we will start two dummy servers: one as the jump host, one as the target.
	jumpHost, jumpPort, cleanupJump := startDummySSHServer(t)
	defer cleanupJump()

	targetHost, targetPort, cleanupTarget := startDummySSHServer(t)
	defer cleanupTarget()

	// Use ConnectViaJump
	c, err := ConnectViaJump(
		"testuser", jumpHost, jumpPort, "testpass", "",
		"testuser", targetHost, targetPort, "testpass", "",
	)
	if err != nil {
		t.Fatalf("ConnectViaJump failed: %v", err)
	}
	defer c.Close()

	// Verify we can execute a command on the target host through the jump host
	out, _, code, err := c.Exec("echo hello")
	if err != nil {
		t.Fatalf("Exec on target host via jump host failed: %v", err)
	}

	if out != "mock output" {
		t.Errorf("expected 'mock output', got %q", out)
	}
	if code != 0 {
		t.Errorf("expected code 0, got %d", code)
	}
}
