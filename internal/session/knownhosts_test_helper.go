package session

import (
	"os"
	"path/filepath"
	"testing"
)

// clearKnownHosts ensures the known_hosts file is clean before/after tests
// to prevent key mismatch errors when spinning up test servers on the same local ports
func clearKnownHosts(t *testing.T) {
	homeDir, err := os.UserHomeDir()
	if err == nil {
		knownHostsPath := filepath.Join(homeDir, ".ssh", "known_hosts")
		os.Remove(knownHostsPath)
	}
}

// overrideHomeDir overrides the HOME environment variable for tests
func overrideHomeDir(t *testing.T) string {
	tempDir := t.TempDir()

	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)

	t.Cleanup(func() {
		os.Setenv("HOME", originalHome)
	})

	return tempDir
}
