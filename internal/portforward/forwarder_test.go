package portforward

import (
	"net"
	"strconv"
	"testing"
	"time"
)

func TestForwarder_StartFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	f, err := NewForwarder(nil, "local", port, 80)
	if err != nil {
		t.Fatalf("Failed to create forwarder: %v", err)
	}

	f.Start()
	f.Close()
}

func TestForwarder_RemoteStart(t *testing.T) {
	f, err := NewForwarder(nil, "remote", 8080, 80)
	if err != nil {
		t.Fatalf("Failed to create remote forwarder: %v", err)
	}

	if err := f.Start(); err == nil {
		t.Fatal("expected remote forward without an SSH client to fail")
	}
	f.Close()
}

func TestForwarderRejectsUnknownType(t *testing.T) {
	if _, err := NewForwarder(nil, "invalid", 8080, 80); err == nil {
		t.Fatal("expected an unsupported forward type to fail")
	}
}

func TestForwarder_RestartFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	f, err := NewForwarder(nil, "local", port, 80)
	if err != nil {
		t.Fatalf("Failed to create forwarder: %v", err)
	}

	f.Restart(nil)
	f.Close()
}

func TestForwarder_RestartBindFailureIsSurfaced(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	f, err := NewForwarder(nil, "local", port, 80)
	if err != nil {
		t.Fatalf("Failed to create forwarder: %v", err)
	}
	f.Start()
	f.Close() // release the port so we can occupy it out from under Restart

	// Occupy the port for the whole Restart call so every rebind attempt
	// fails, simulating e.g. the port still being in TIME_WAIT.
	blocker, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatalf("failed to occupy port for the test: %v", err)
	}

	f.Restart(nil)
	blocker.Close()

	failed, lastErr := f.Status()
	if !failed {
		t.Fatal("expected Restart to mark the forwarder failed when it can't rebind its listener")
	}
	if lastErr == nil {
		t.Fatal("expected Restart to record the bind error")
	}

	// Close must return promptly — a nil listener with the old bug's
	// accept loop still running would spin on a 1s sleep forever, but
	// wg.Wait() inside Close would still return quickly since no such
	// goroutine should have been started at all.
	done := make(chan struct{})
	go func() {
		f.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not return promptly; a runaway accept-loop goroutine may still be running")
	}
}

func TestForwarder_StartLocalOccupied(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	defer ln.Close()

	port := ln.Addr().(*net.TCPAddr).Port

	_, err = NewForwarder(nil, "local", port, 80)
	if err == nil {
		t.Errorf("expected error creating forwarder on occupied port")
	}
}
