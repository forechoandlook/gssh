package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSyncWatchRecursesIntoSubdirectories verifies watchLoop notices changes
// in a subdirectory created after the watch started. It doesn't need a real
// SSH session: runSync will fail fast (no session configured) via doSFTP,
// but that failure itself — reflected in LastSync/LastErr — is proof the
// watcher fired in response to the subdirectory event. Before the fix,
// fsnotify only watched the top-level dir, so a subdirectory-only change
// never triggered anything and LastSync stayed zero forever.
func TestSyncWatchRecursesIntoSubdirectories(t *testing.T) {
	m := NewManager()
	source := t.TempDir()

	result, err := m.SyncWatch("", source, "/remote/dest", "", nil)
	if err != nil {
		t.Fatalf("SyncWatch failed: %v", err)
	}
	defer m.SyncStop(result.Name)

	// Give watchLoop time to finish its recursive walk before we touch the
	// filesystem, and briefly settle before creating the subdirectory.
	time.Sleep(100 * time.Millisecond)

	// Create the subdirectory and let it settle (and get picked up by the
	// dynamic watcher.Add-on-Create path) BEFORE writing into it — writing a
	// file inside an already-existing subdirectory produces no event on the
	// top-level dir itself, only on the subdirectory. If only the top level
	// were watched (the pre-fix bug), this second step would go unnoticed.
	subDir := filepath.Join(source, "sub")
	if err := os.Mkdir(subDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Wait comfortably past the 500ms debounce so any sync triggered by the
	// Mkdir event itself (a change on the already-watched top-level dir,
	// true both before and after this fix) has fully settled before we
	// reset and start watching for a sync triggered by the deeper write.
	time.Sleep(1200 * time.Millisecond)

	m.syncMu.Lock()
	w0 := m.syncWatches[result.Name]
	m.syncMu.Unlock()
	w0.mu.Lock()
	w0.LastErr = nil
	w0.LastSync = time.Time{}
	w0.mu.Unlock()

	if err := os.WriteFile(filepath.Join(subDir, "new.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.syncMu.Lock()
		w := m.syncWatches[result.Name]
		m.syncMu.Unlock()
		if w == nil {
			t.Fatal("sync watch disappeared")
		}
		w.mu.Lock()
		// doSFTP fails fast (no real session configured in this test), so
		// runSync returns via its error path, which sets LastErr but not
		// LastSync. Either becoming non-zero/non-nil is proof the watcher
		// fired and attempted a sync.
		fired := !w.LastSync.IsZero() || w.LastErr != nil
		w.mu.Unlock()
		if fired {
			return // watcher noticed the subdirectory change and attempted a sync
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("watchLoop never attempted a sync after a subdirectory change; recursive watch is not working")
}

// TestSyncWatchAutoNameNoCollisionAfterStop reproduces the exact scenario
// the old len(m.syncWatches)-based auto-naming got wrong: SyncStop deletes
// from the map immediately, so after watch #1 and #2 exist and #1 is
// stopped, the map length is back to 1 and a new unnamed watch would be
// named "sync_2" again — colliding with the still-active watch #2 and
// spuriously failing with "already active". A monotonic counter never
// reuses a number regardless of map churn.
func TestSyncWatchAutoNameNoCollisionAfterStop(t *testing.T) {
	m := NewManager()

	w1, err := m.SyncWatch("", t.TempDir(), "/remote/1", "", nil)
	if err != nil {
		t.Fatalf("first SyncWatch failed: %v", err)
	}
	w2, err := m.SyncWatch("", t.TempDir(), "/remote/2", "", nil)
	if err != nil {
		t.Fatalf("second SyncWatch failed: %v", err)
	}
	defer m.SyncStop(w2.Name)

	if err := m.SyncStop(w1.Name); err != nil {
		t.Fatalf("SyncStop(%s) failed: %v", w1.Name, err)
	}

	w3, err := m.SyncWatch("", t.TempDir(), "/remote/3", "", nil)
	if err != nil {
		t.Fatalf("third SyncWatch failed after stopping the first: %v", err)
	}
	defer m.SyncStop(w3.Name)

	if w3.Name == w2.Name {
		t.Fatalf("auto-generated name %q collided with still-active watch %q", w3.Name, w2.Name)
	}
}
