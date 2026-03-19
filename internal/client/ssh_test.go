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

func TestNewAuthMethodFromPassword(t *testing.T) {
	method := NewAuthMethodFromPassword("testpass")
	if method == nil {
		t.Error("expected non-nil method")
	}
}

func TestKeyboardInteractiveHandler(t *testing.T) {
	handler := &KeyboardInteractiveHandler{Password: "testpass"}

	answers, err := handler.Challenge("user", "instruction", []string{"Password: "}, []bool{false})
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	if len(answers) != 1 || answers[0] != "testpass" {
		t.Errorf("expected [\"testpass\"], got %v", answers)
	}
}

func TestNewAuthMethodFromKeyboardInteractive(t *testing.T) {
	method := NewAuthMethodFromKeyboardInteractive("testpass")
	if method == nil {
		t.Error("expected non-nil method")
	}
}

func TestConnect_NoAuthMethods(t *testing.T) {
	_, err := Connect("user", "localhost", 22, "", "")
	if err == nil {
		t.Error("expected error when no auth methods provided")
	}
}

func TestConnect_InvalidHost(t *testing.T) {
	// Provide password to bypass no auth methods error
	// It will try to dial an invalid host and port, testing Dial failure
	_, err := Connect("user", "256.256.256.256", -1, "pass", "")
	if err == nil {
		t.Error("expected error when connecting to invalid host")
	}
}


func TestSFTPClient_UploadMissingLocalFile(t *testing.T) {
	sftpClient := &SFTPClient{
		Client: nil, // shouldn't be reached
	}

	_, err := sftpClient.Upload("/tmp/nonexistent_file_123456789", "/tmp/remote_dest")
	if err == nil {
		t.Error("expected error when uploading missing local file")
	}
}

func TestSFTPClient_DownloadMissingRemoteFile(t *testing.T) {
	// Handled at the session manager layer as it requires a functioning SFTP client mock.
	// See internal/session/manager_test.go TestManagerSCP_MissingLocalFile for similar local test.
}
