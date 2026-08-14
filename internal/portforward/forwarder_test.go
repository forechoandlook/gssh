package portforward

import (
	"net"
	"testing"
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
