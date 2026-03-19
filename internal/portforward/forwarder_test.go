package portforward

import (
	"net"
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

func TestNewForwarder_InvalidType(t *testing.T) {
	f, err := NewForwarder(nil, "invalid", 8080, 80)
	if err != nil {
		t.Errorf("did not expect error, got %v", err)
	}
	f.Start() // invalid type does nothing in Start()
}

func TestForwarderStart_MultipleStarts(t *testing.T) {
	f, err := NewForwarder(nil, "local", 0, 9999)
	if err != nil {
		t.Fatalf("NewForwarder: %v", err)
	}

	f.Start()
	f.Start() // should handle gracefully

	f.Close()
}

func TestForwarderRestart_NotStarted(t *testing.T) {
	f, err := NewForwarder(nil, "local", 0, 9999)
	if err != nil {
		t.Fatalf("NewForwarder: %v", err)
	}

	// Should handle restarting a forwarder that was never started
	f.Restart(nil)

	f.Close()
}

func TestForwarder_RemoteForwardStart(t *testing.T) {
	// Without real SSH client, startRemoteForward just logs and returns early
	f, err := NewForwarder(nil, "remote", 8080, 80)
	if err != nil {
		t.Fatalf("NewForwarder: %v", err)
	}

	f.Start()

	// Wait a moment for goroutine to exit due to nil sshClient
	time.Sleep(10 * time.Millisecond)

	f.Close()
}

// TestForwarderConcurrentRestartsAndCloses ensures no deadlocks or race conditions
// when concurrently starting, restarting, and closing forwarders.
func TestForwarderConcurrentRestartsAndCloses(t *testing.T) {
	f, err := NewForwarder(nil, "local", 0, 9999)
	if err != nil {
		t.Fatalf("NewForwarder: %v", err)
	}

	numGoroutines := 20
	done := make(chan bool)

	f.Start()

	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			if id%3 == 0 {
				f.Restart(nil)
			} else if id%3 == 1 {
				f.Start()
			} else {
				f.Close()
			}
			done <- true
		}(i)
	}

	for i := 0; i < numGoroutines; i++ {
		<-done
	}

	f.Close()
}

// Add simple mock tests to improve coverage for handleLocalConnection
func TestHandleLocalConnection_NilClient(t *testing.T) {
	f, err := NewForwarder(nil, "local", 0, 9999)
	if err != nil {
		t.Fatalf("NewForwarder: %v", err)
	}
	defer f.Close()

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()

	// This should log and return immediately because sshClient is nil
	f.handleLocalConnection(serverConn)
}

// Add simple mock tests to improve coverage for startRemoteForward
func TestStartRemoteForward_NilClient(t *testing.T) {
    // This is technically tested by TestForwarder_RemoteForwardStart
    // but we can add another explicit run.
    f, err := NewForwarder(nil, "remote", 0, 9999)
    if err != nil {
        t.Fatalf("NewForwarder: %v", err)
    }
    f.startRemoteForward()
    f.wg.Wait()
}
