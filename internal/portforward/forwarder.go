package portforward

import (
	"fmt"
	"io"
	"net"
	"sync"

	"golang.org/x/crypto/ssh"
)

// Forwarder handles SSH port forwarding
type Forwarder struct {
	ID         string
	Type       string // "local" or "remote"
	LocalPort  int
	RemotePort int

	sshClient  *ssh.Client
	listener   net.Listener
	conns      map[net.Conn]bool
	mu         sync.RWMutex
	closed     bool
	wg         sync.WaitGroup
}

// NewForwarder creates a new port forwarder
func NewForwarder(sshClient *ssh.Client, forwardType string, localPort, remotePort int) (*Forwarder, error) {
	f := &Forwarder{
		Type:       forwardType,
		LocalPort:  localPort,
		RemotePort: remotePort,
		sshClient:  sshClient,
		conns:      make(map[net.Conn]bool),
	}

	if forwardType == "local" {
		// Local port forward: localhost:localPort -> remote:remotePort
		addr := fmt.Sprintf("localhost:%d", localPort)
		listener, err := net.Listen("tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("failed to listen on %s: %w", addr, err)
		}
		f.listener = listener
	}

	return f, nil
}

// Start starts the port forwarder
func (f *Forwarder) Start() {
	if f.Type == "local" {
		f.startLocalForward()
	} else {
		f.startRemoteForward()
	}
}

// startLocalForward handles local port forwarding
func (f *Forwarder) startLocalForward() {
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		for {
			f.mu.RLock()
			if f.closed {
				f.mu.RUnlock()
				return
			}
			f.mu.RUnlock()

			conn, err := f.listener.Accept()
			if err != nil {
				f.mu.RLock()
				closed := f.closed
				f.mu.RUnlock()
				if closed {
					return
				}
				continue
			}

			f.mu.Lock()
			f.conns[conn] = true
			f.mu.Unlock()

			go f.handleLocalConnection(conn)
		}
	}()
}

// handleLocalConnection handles a local connection
func (f *Forwarder) handleLocalConnection(localConn net.Conn) {
	defer func() {
		localConn.Close()
		f.mu.Lock()
		delete(f.conns, localConn)
		f.mu.Unlock()
	}()

	remoteAddr := fmt.Sprintf("localhost:%d", f.RemotePort)
	remoteConn, err := f.sshClient.Dial("tcp", remoteAddr)
	if err != nil {
		return
	}
	defer remoteConn.Close()

	// Bidirectional copy
	done := make(chan struct{})
	go func() {
		io.Copy(remoteConn, localConn)
		remoteConn.Close()
		localConn.Close()
		close(done)
	}()

	io.Copy(localConn, remoteConn)
	<-done
}

// startRemoteForward handles remote port forwarding
func (f *Forwarder) startRemoteForward() {
	// Remote port forwarding: remote:remotePort -> localhost:localPort
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()

		// Request the server to forward remote port
		// This is a simplified implementation
		for {
			f.mu.RLock()
			if f.closed {
				f.mu.RUnlock()
				return
			}
			f.mu.RUnlock()

			// Wait for connections on remote side
			// In practice, SSH server handles this
			// This would need SSH channel forwarding
		}
	}()
}

// Close closes the port forwarder
func (f *Forwarder) Close() {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true
	f.mu.Unlock()

	if f.listener != nil {
		f.listener.Close()
	}

	for conn := range f.conns {
		conn.Close()
	}

	f.wg.Wait()
}

// Restart restarts the forwarder with a new SSH client
func (f *Forwarder) Restart(sshClient *ssh.Client) {
	f.mu.Lock()
	f.sshClient = sshClient
	f.closed = false
	f.conns = make(map[net.Conn]bool)
	f.mu.Unlock()

	if f.listener != nil {
		f.listener.Close()
	}

	// Create new listener
	addr := fmt.Sprintf("localhost:%d", f.LocalPort)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return
	}
	f.listener = listener

	f.Start()
}
