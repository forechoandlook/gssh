package portforward

import (
	"net"
	"testing"
	"time"
)

func TestForwarder_StartFailure(t *testing.T) {
	// Need a free port for valid creation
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
	// startLocalForward is a goroutine. It handles nil SSH clients inside handleLocalConnection.
	// We'll let it run for a bit.
	time.Sleep(50 * time.Millisecond)

	// Create another local forwarder and test Close behavior
	f.Close()
}

func TestForwarder_RemoteStart(t *testing.T) {
	f, err := NewForwarder(nil, "remote", 8080, 80)
	if err != nil {
		t.Fatalf("Failed to create remote forwarder: %v", err)
	}

	f.Start()
	time.Sleep(50 * time.Millisecond)
	f.Close()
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
	time.Sleep(50 * time.Millisecond)
	f.Close()
}

func TestForwarder_StartLocalOccupied(t *testing.T) {
	// Occupy a port
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	defer ln.Close()

	port := ln.Addr().(*net.TCPAddr).Port

	// Create forwarder trying to bind to same port
	_, err = NewForwarder(nil, "local", port, 80)
	if err == nil {
		t.Errorf("expected error creating forwarder on occupied port")
	}
}

func TestForwarder_handleLocalConnection(t *testing.T) {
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

	client, server := net.Pipe()
	defer client.Close()

	go f.handleLocalConnection(server)

	time.Sleep(50 * time.Millisecond)
	f.Close()
}
