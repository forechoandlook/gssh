package client

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseSSHConfig(t *testing.T) {
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	sshDir := filepath.Join(tempDir, ".ssh")
	os.MkdirAll(sshDir, 0700)
	configPath := filepath.Join(sshDir, "config")

	content := []byte(`
Host server1
	HostName 192.168.1.10
	User testuser
	Port 22
	IdentityFile ~/.ssh/test_key
	StrictHostKeyChecking no

Host server2
	HostName 10.0.0.5
	# No port, no user
`)
	if err := os.WriteFile(configPath, content, 0644); err != nil {
		t.Fatalf("failed to write test config file: %v", err)
	}

	// Test exact match
	conf, err := ParseSSHConfig("server1")
	if err != nil {
		t.Fatalf("ParseSSHConfig failed: %v", err)
	}
	if conf.Hostname != "192.168.1.10" {
		t.Errorf("expected 192.168.1.10, got %s", conf.Hostname)
	}
	if conf.User != "testuser" {
		t.Errorf("expected testuser, got %s", conf.User)
	}
	if conf.Port != 22 {
		t.Errorf("expected 22, got %d", conf.Port)
	}
	expectedKey := filepath.Join(tempDir, ".ssh", "test_key")
	if conf.IdentityFile != expectedKey {
		t.Errorf("expected %s, got %s", expectedKey, conf.IdentityFile)
	}
	if conf.StrictHostKeyChecking != "no" {
		t.Errorf("expected no, got %s", conf.StrictHostKeyChecking)
	}

	// Test another match
	conf, err = ParseSSHConfig("server2")
	if err != nil {
		t.Fatalf("ParseSSHConfig failed: %v", err)
	}
	if conf.Hostname != "10.0.0.5" {
		t.Errorf("expected 10.0.0.5, got %s", conf.Hostname)
	}

	// Test unknown host falling back to error
	conf, err = ParseSSHConfig("unknown")
	if err == nil {
		t.Fatalf("ParseSSHConfig should have failed for unknown host")
	}

	// Test missing file
	os.Remove(configPath)
	conf, err = ParseSSHConfig("server1")
	if err == nil {
		t.Fatalf("ParseSSHConfig should have failed for missing file")
	}
}

func TestParsePort(t *testing.T) {
	port, _ := parsePort("2222")
	if port != 2222 {
		t.Errorf("expected 2222, got %d", port)
	}
	_, err := parsePort("invalid")
	if err == nil {
		t.Errorf("expected error")
	}
}

func TestMatchesHostPattern(t *testing.T) {
	tests := []struct {
		pattern  string
		host     string
		expected bool
	}{
		{"example.com", "example.com", true},
		{"EXAMPLE.COM", "example.com", true},
		{"*.example.com", "dev.example.com", true},
		{"*.example.com", "example.com", false},
		{"prod*", "production", true},
		{"prod*", "staging", false},
		{"server1", "server1", true},
		{"server*", "server1", true},
		{"192.168.*", "192.168.1.1", true},
		{"server2", "server1", false},
	}
	for _, tc := range tests {
		result := matchesHostPattern(tc.pattern, tc.host)
		if result != tc.expected {
			t.Errorf("matchesHostPattern(%q, %q) = %v, expected %v", tc.pattern, tc.host, result, tc.expected)
		}
	}
}
