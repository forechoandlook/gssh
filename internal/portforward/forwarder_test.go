package portforward

import (
	"testing"
	"time"
)

// TestForwarderRestartNoDuplicateGoroutine verifies that calling Restart()
// cleanly stops the previous goroutine before starting a new one.
//
// The old bug: Restart reset closed=false and called Start() without
// wg.Wait(), leaving the old goroutine running. Both goroutines would then
// compete on the same listener — a data race detectable with -race.
//
// The fix: Restart sets closed=true, closes the listener, calls wg.Wait(),
// then resets and starts fresh. After N restarts there is always exactly one
// accepting goroutine.
func TestForwarderRestartNoDuplicateGoroutine(t *testing.T) {
	// Port 0 → OS picks a free port; sshClient nil is fine because
	// handleLocalConnection checks for nil and returns early.
	f, err := NewForwarder(nil, "local", 0, 9999)
	if err != nil {
		t.Fatalf("NewForwarder: %v", err)
	}

	f.Start()

	// Restart several times in succession.
	// Each Restart must wait for the previous goroutine to exit before
	// launching the next, so wg is always 0→1→0→1→...
	for i := 0; i < 4; i++ {
		f.Restart(nil)
	}

	// Close must complete promptly.  If goroutines leaked (old bug with
	// -race would also fire), the WaitGroup count would be wrong and
	// Close/wg.Wait() might block or the race detector would complain.
	done := make(chan struct{})
	go func() {
		f.Close()
		close(done)
	}()

	select {
	case <-done:
		// ok — no goroutine leak
	case <-time.After(10 * time.Second):
		t.Fatal("Close hung after multiple Restarts — goroutine leak detected")
	}
}

// TestForwarderCloseIdempotent ensures that calling Close twice does not panic.
func TestForwarderCloseIdempotent(t *testing.T) {
	f, err := NewForwarder(nil, "local", 0, 9999)
	if err != nil {
		t.Fatalf("NewForwarder: %v", err)
	}
	f.Start()
	f.Close()
	f.Close() // must not panic or deadlock
}
