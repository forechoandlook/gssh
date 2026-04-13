package client

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	}

	for _, test := range tests {
		result := matchesHostPattern(test.pattern, test.host)
		if result != test.expected {
			t.Errorf("matchesHostPattern(%q, %q) = %v, expected %v",
				test.pattern, test.host, result, test.expected)
		}
	}
}

func TestParseSSHConfig(t *testing.T) {
	// Create a temporary SSH config file
	homeDir, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("failed to get home dir: %v", err)
	}

	testSSHDir := filepath.Join(homeDir, ".ssh_test_gssh")
	testConfigPath := filepath.Join(testSSHDir, "config")

	// Clean up before test
	os.RemoveAll(testSSHDir)
	os.MkdirAll(testSSHDir, 0700)
	defer os.RemoveAll(testSSHDir)

	// Create a test SSH config (note: SSH config uses space indentation for compatibility)
	configContent := `# Default settings
Host *
    ServerAliveInterval 60

Host myserver
    HostName example.com
    User admin
    Port 2222
    IdentityFile ~/.ssh/id_rsa

Host local
    HostName localhost
    User localuser
    Port 22
`

	err = os.WriteFile(testConfigPath, []byte(configContent), 0600)
	if err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	t.Run("parse_basic_host", func(t *testing.T) {
		config, err := parseSSHConfigFile(testConfigPath, "myserver", homeDir)
		if err != nil {
			t.Fatalf("failed to parse config: %v", err)
		}

		if config.Hostname != "example.com" {
			t.Errorf("expected hostname example.com, got %s", config.Hostname)
		}
		if config.User != "admin" {
			t.Errorf("expected user admin, got %s", config.User)
		}
		if config.Port != 2222 {
			t.Errorf("expected port 2222, got %d", config.Port)
		}
	})

	t.Run("parse_localhost", func(t *testing.T) {
		config, err := parseSSHConfigFile(testConfigPath, "local", homeDir)
		if err != nil {
			t.Fatalf("failed to parse config: %v", err)
		}

		if config.Hostname != "localhost" {
			t.Errorf("expected hostname localhost, got %s", config.Hostname)
		}
		if config.User != "localuser" {
			t.Errorf("expected user localuser, got %s", config.User)
		}
	})

	t.Run("nonexistent_host", func(t *testing.T) {
		_, err := parseSSHConfigFile(testConfigPath, "nonexistent", homeDir)
		if err == nil {
			t.Errorf("expected error for nonexistent host")
		}
	})
}

// parseSSHConfigFile is a test helper that parses a specific SSH config file
func parseSSHConfigFile(configPath, hostAlias, homeDir string) (*SSHConfig, error) {
	file, err := os.Open(configPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	config := &SSHConfig{
		Host:     hostAlias,
		Hostname: hostAlias,
		User:     "root",
		Port:     22,
	}

	scanner := bufio.NewScanner(file)
	inTargetHost := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}

		key := strings.ToLower(parts[0])
		value := strings.Join(parts[1:], " ")

		if key == "host" {
			// Check if this is exactly our target host (not wildcards like *)
			if !inTargetHost && matchesHostPattern(value, hostAlias) && value != "*" {
				inTargetHost = true
			} else if inTargetHost && value != "*" {
				// We were in target host and found another specific host, so we're done
				break
			}
			continue
		}

		if !inTargetHost {
			continue
		}

		switch key {
		case "hostname":
			config.Hostname = value
		case "user":
			config.User = value
		case "port":
			if p, err := parsePort(value); err == nil {
				config.Port = p
			}
		case "identityfile":
			if strings.HasPrefix(value, "~") {
				value = filepath.Join(homeDir, value[1:])
			}
			config.IdentityFile = value
		}
	}

	if !inTargetHost {
		return nil, os.ErrNotExist
	}

	return config, nil
}
