package client

import (
	"os"
	"testing"
)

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
