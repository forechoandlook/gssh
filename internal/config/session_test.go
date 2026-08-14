package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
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

// TestSessionManagerConcurrentSaveDoesNotDropAliases simulates two separate
// `gssh` CLI invocations (each its own process, hence its own SessionManager
// with no shared in-memory state) saving different aliases at the same
// time. Before the locking/reload fix, each SaveAlias did a full read-mutate
// write-whole-file cycle with no synchronization, so whichever process
// finished last would silently clobber the other's alias.
func TestSessionManagerConcurrentSaveDoesNotDropAliases(t *testing.T) {
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	const n = 10
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// Each goroutine gets its own SessionManager, matching how two
			// separate CLI processes would each load their own snapshot.
			sm, err := NewSessionManager()
			if err != nil {
				t.Errorf("NewSessionManager failed: %v", err)
				return
			}
			alias := fmt.Sprintf("alias_%d", i)
			if err := sm.SaveAlias(alias, fmt.Sprintf("id_%d", i), "host", "user"); err != nil {
				t.Errorf("SaveAlias(%s) failed: %v", alias, err)
			}
		}(i)
	}
	wg.Wait()

	// A fresh SessionManager reading the final file should see every alias.
	final, err := NewSessionManager()
	if err != nil {
		t.Fatalf("NewSessionManager failed: %v", err)
	}
	aliases := final.ListAliases()
	if len(aliases) != n {
		names := make([]string, 0, len(aliases))
		for _, a := range aliases {
			names = append(names, a.Alias)
		}
		t.Fatalf("expected %d aliases, got %d: %v", n, len(aliases), names)
	}
	for i := 0; i < n; i++ {
		alias := fmt.Sprintf("alias_%d", i)
		if _, err := final.GetAlias(alias); err != nil {
			t.Errorf("alias %q missing after concurrent saves: %v", alias, err)
		}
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
