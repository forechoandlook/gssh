package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSessionManager(t *testing.T) {
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	sm, err := NewSessionManager()
	if err != nil {
		t.Fatalf("NewSessionManager failed: %v", err)
	}

	// Test SaveAlias and GetAlias
	err = sm.SaveAlias("test_alias", "test_id", "localhost", "testuser")
	if err != nil {
		t.Fatalf("SaveAlias failed: %v", err)
	}

	sa, err := sm.GetAlias("test_alias")
	if err != nil {
		t.Fatalf("GetAlias failed: %v", err)
	}
	if sa.SessionID != "test_id" {
		t.Errorf("expected test_id, got %s", sa.SessionID)
	}

	// Test GetSessionID (alias to id, and id to id)
	id := sm.GetSessionID("test_alias")
	if id != "test_id" {
		t.Errorf("expected test_id, got %s", id)
	}

	id = sm.GetSessionID("some_id")
	if id != "some_id" {
		t.Errorf("expected some_id, got %s", id)
	}

	// Test ListAliases
	aliases := sm.ListAliases()
	if len(aliases) != 1 {
		t.Fatalf("expected 1 alias, got %d", len(aliases))
	}
	if aliases[0].Alias != "test_alias" {
		t.Errorf("expected test_alias, got %s", aliases[0].Alias)
	}

	// Test DeleteAlias
	err = sm.DeleteAlias("test_alias")
	if err != nil {
		t.Fatalf("DeleteAlias failed: %v", err)
	}

	_, err = sm.GetAlias("test_alias")
	if err == nil {
		t.Errorf("expected error getting deleted alias")
	}
}

func TestSessionManagerLoadCorrupt(t *testing.T) {
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	gsshDir := filepath.Join(tempDir, ".gssh")
	os.MkdirAll(gsshDir, 0700)
	filePath := filepath.Join(gsshDir, "sessions.json")

	// Corrupt file
	os.WriteFile(filePath, []byte("{invalid json"), 0644)

	_, err := NewSessionManager()
	if err == nil {
		t.Errorf("expected error loading corrupt file")
	}
}
