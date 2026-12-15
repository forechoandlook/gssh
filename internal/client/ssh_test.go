package client

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpandPath(t *testing.T) {
	// Test normal path
	path := "/tmp/test"
	result := expandPath(path)
	if result != path {
		t.Errorf("expected %s, got %s", path, result)
	}

	// Test with tilde
	home := os.Getenv("HOME")
	path = "~/test"
	result = expandPath(path)
	expected := filepath.Join(home, "test")
	if result != expected {
		t.Errorf("expected %s, got %s", expected, result)
	}
}

func TestNewAuthMethodsFromKeyPath(t *testing.T) {
	// Test with non-existent key
	_, err := NewAuthMethodsFromKeyPath("/nonexistent/key")
	if err == nil {
		t.Error("expected error for non-existent key")
	}
}
