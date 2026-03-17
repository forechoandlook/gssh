package portforward

import (
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// Forwarder handles SSH port forwarding
type Forwarder struct {
	ID         string
	Type       string // "local" or "remote"
	LocalPort  int
	RemotePort int

	sshClient *ssh.Client
	listener  net.Listener
	conns     map[net.Conn]bool
	mu        sync.RWMutex
	closed    bool
	wg        sync.WaitGroup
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
		log.Printf("[portforward] Local forward: localhost:%d -> remote:%d", localPort, remotePort)
	} else if forwardType == "remote" {
		// Remote port forward: remote:remotePort -> localhost:localPort
		log.Printf("[portforward] Remote forward: remote:%d -> localhost:%d", remotePort, localPort)
	}

	return f, nil
}

// Start starts the port forwarder
func (f *Forwarder) Start() {
	if f.Type == "local" {
		f.startLocalForward()
	} else if f.Type == "remote" {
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

			// Set deadline to prevent blocking forever
			f.listener.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))

			conn, err := f.listener.Accept()
			if err != nil {
				// Check if it's a timeout
				if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
					continue
				}
				f.mu.RLock()
				closed := f.closed
				f.mu.RUnlock()
				if closed {
					return
				}
				log.Printf("[portforward] Accept error: %v", err)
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

	log.Printf("[portforward] Connection accepted from %s", localConn.RemoteAddr())

	// Use 127.0.0.1 instead of localhost to avoid IPv6 issues
	remoteAddr := fmt.Sprintf("127.0.0.1:%d", f.RemotePort)

	remoteConn, err := net.DialTimeout("tcp", remoteAddr, 5*time.Second)
	if err != nil {
		log.Printf("[portforward] Failed to connect to remote %s: %v", remoteAddr, err)
		return
	}
	defer remoteConn.Close()

	log.Printf("[portforward] Tunnel established to remote %s", remoteAddr)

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
// Remote port forward: remote:remotePort -> localhost:localPort
func (f *Forwarder) startRemoteForward() {
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()

		// Request the SSH server to listen on remote:remotePort and forward connections to us
		addr := fmt.Sprintf(":%d", f.RemotePort)
		payload := ssh.Marshal(struct {
			Addr string
			Port uint32
		}{Addr: addr, Port: uint32(f.RemotePort)})

		// Use timeout for the request
		type result struct {
			ok  bool
			err error
		}
		resultCh := make(chan result, 1)
		go func() {
			ok, _, err := f.sshClient.SendRequest("tcpip-forward", true, payload)
			resultCh <- result{ok: ok, err: err}
		}()

		select {
		case r := <-resultCh:
			if r.err != nil {
				log.Printf("[portforward] Failed to send tcpip-forward request: %v", r.err)
				return
			}
			if !r.ok {
				log.Printf("[portforward] SSH server rejected tcpip-forward request for port %d", f.RemotePort)
				return
			}
		case <-time.After(5 * time.Second):
			log.Printf("[portforward] tcpip-forward request timed out")
			return
		}

		log.Printf("[portforward] Remote forward: SSH server listening on port %d", f.RemotePort)

		// Accept forwarded connections in a loop
		for {
			f.mu.RLock()
			if f.closed {
				f.mu.RUnlock()
				return
			}
			f.mu.RUnlock()

			// Wait for a forwarded connection with timeout
			ch, reqs, err := f.sshClient.OpenChannel("forwarded-tcpip", nil)
			if err != nil {
				f.mu.RLock()
				closed := f.closed
				f.mu.RUnlock()
				if closed {
					return
				}
				// Log and continue - don't block
				log.Printf("[portforward] Error accepting forwarded connection: %v", err)
				time.Sleep(1 * time.Second)
				continue
			}

			// Discard any requests
			go ssh.DiscardRequests(reqs)

			// Connect to local port
			localAddr := fmt.Sprintf("127.0.0.1:%d", f.LocalPort)
			localConn, err := net.DialTimeout("tcp", localAddr, 5*time.Second)
			if err != nil {
				log.Printf("[portforward] Failed to connect to local port %d: %v", f.LocalPort, err)
				ch.Close()
				continue
			}

			f.mu.Lock()
			f.conns[localConn] = true
			f.mu.Unlock()

			log.Printf("[portforward] Remote connection forwarded to localhost:%d", f.LocalPort)

			// Bidirectional copy
			go func() {
				io.Copy(ch, localConn)
				ch.Close()
				localConn.Close()
			}()
			go func() {
				io.Copy(localConn, ch)
			}()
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

	if f.Type == "local" {
		// Create new listener
		addr := fmt.Sprintf("localhost:%d", f.LocalPort)
		listener, err := net.Listen("tcp", addr)
		if err != nil {
			return
		}
		f.listener = listener
	}

	f.Start()
}
