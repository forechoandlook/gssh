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

func TestCheckPathTraversal(t *testing.T) {
	tests := []struct {
		name    string
		relPath string
		wantErr bool
	}{
		{
			name:    "safe path within directory",
			relPath: "safe_file.txt",
			wantErr: false,
		},
		{
			name:    "safe path same as directory",
			relPath: ".",
			wantErr: false,
		},
		{
			name:    "path traversal attempt with ../",
			relPath: "../etc/passwd",
			wantErr: true,
		},
		{
			name:    "absolute path traversal",
			relPath: "/etc/passwd",
			wantErr: true,
		},
		{
			name:    "deep nested safe path",
			relPath: "a/b/c/d.txt",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkPathTraversal(tt.relPath)
			if (err != nil) != tt.wantErr {
				t.Errorf("checkPathTraversal() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
