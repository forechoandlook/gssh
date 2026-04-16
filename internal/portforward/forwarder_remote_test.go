package portforward

import (
	"testing"
	"time"
)

func TestForwarder_RemoteForwardWait(t *testing.T) {
	// A bit more test for remote forward paths when SSH client is nil
	f, err := NewForwarder(nil, "remote", 8080, 80)
	if err != nil {
		t.Fatalf("Failed to create remote forwarder: %v", err)
	}
	f.startRemoteForward()

	// startRemoteForward will exit immediately because sshClient is nil
	f.wg.Wait()
}

func TestForwarder_RestartSuccess(t *testing.T) {
	// Create a forwarder
	f, err := NewForwarder(nil, "local", 0, 80) // 0 gives us a random port
	if err != nil {
		t.Fatalf("Failed to create local forwarder: %v", err)
	}

	f.Start()

	// Restart
	f.Restart(nil)
	time.Sleep(50 * time.Millisecond)

	f.Close()
	f.Close() // double close
}

func TestForwarder_RestartRemote(t *testing.T) {
	// Create a remote forwarder
	f, err := NewForwarder(nil, "remote", 8080, 80)
	if err != nil {
		t.Fatalf("Failed to create remote forwarder: %v", err)
	}

	f.Start()

	// Restart
	f.Restart(nil)
	time.Sleep(50 * time.Millisecond)

	f.Close()
}
