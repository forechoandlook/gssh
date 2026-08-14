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

	sshClient   *ssh.Client
	listener    net.Listener
	conns       map[net.Conn]bool
	mu          sync.RWMutex
	closed      bool
	wg          sync.WaitGroup
	lifecycleMu sync.Mutex

	// failed/lastErr record a Restart that could not rebind its listener
	// (e.g. port still in TIME_WAIT). When failed is true, no accept-loop
	// goroutine is running for this forwarder — it's dead until closed and
	// re-created, not silently spinning forever.
	failed  bool
	lastErr error
}

// restartListenAttempts/Backoff bound how hard Restart retries binding a
// local listener before giving up and marking the forwarder failed.
const (
	restartListenAttempts = 3
	restartListenBackoff  = 500 * time.Millisecond
)

// Status reports whether the forwarder is currently able to accept
// connections. failed=true means a Restart could not rebind its listener and
// the forwarder is inert until closed and re-created.
func (f *Forwarder) Status() (failed bool, lastErr error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.failed, f.lastErr
}

// NewForwarder creates a new port forwarder
func NewForwarder(sshClient *ssh.Client, forwardType string, localPort, remotePort int) (*Forwarder, error) {
	if forwardType != "local" && forwardType != "remote" {
		return nil, fmt.Errorf("unsupported forward type %q", forwardType)
	}
	f := &Forwarder{
		Type:       forwardType,
		LocalPort:  localPort,
		RemotePort: remotePort,
		sshClient:  sshClient,
		conns:      make(map[net.Conn]bool),
	}

	if forwardType == "local" {
		// Local port forward: localhost:localPort -> remote:remotePort
		addr := fmt.Sprintf("127.0.0.1:%d", localPort)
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

// Start starts the port forwarder. For remote forwards it waits until the SSH
// server has accepted the listen request, so callers never report success for
// a forward that could not actually bind its remote port.
func (f *Forwarder) Start() error {
	f.lifecycleMu.Lock()
	defer f.lifecycleMu.Unlock()

	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return fmt.Errorf("forwarder is closed")
	}
	f.mu.Unlock()

	if f.Type == "local" {
		f.startLocalForward()
	} else if f.Type == "remote" {
		return f.startRemoteForward()
	}
	return nil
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
			listener := f.listener
			f.mu.RUnlock()

			if listener == nil {
				time.Sleep(1 * time.Second)
				continue
			}

			// Set deadline to prevent blocking forever
			if tcpListener, ok := listener.(*net.TCPListener); ok {
				tcpListener.SetDeadline(time.Now().Add(5 * time.Second))
			}

			conn, err := listener.Accept()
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

	// Dial the remote endpoint *through* the SSH tunnel
	f.mu.RLock()
	client := f.sshClient
	f.mu.RUnlock()

	if client == nil {
		log.Printf("[portforward] SSH client is nil, cannot connect to remote %s", remoteAddr)
		return
	}

	remoteConn, err := client.Dial("tcp", remoteAddr)
	if err != nil {
		log.Printf("[portforward] Failed to connect to remote %s via SSH: %v", remoteAddr, err)
		return
	}
	defer remoteConn.Close()

	log.Printf("[portforward] Tunnel established to remote %s via SSH", remoteAddr)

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
func (f *Forwarder) startRemoteForward() error {
	f.mu.RLock()
	client := f.sshClient
	f.mu.RUnlock()
	if client == nil {
		return fmt.Errorf("SSH client is nil, cannot start remote forward")
	}

	// Request the SSH server to listen on remote:remotePort and forward connections to us.
	remoteAddr := fmt.Sprintf("0.0.0.0:%d", f.RemotePort)

	// ssh.Client.Listen sends the tcpip-forward request. Do it before returning
	// so a denied or occupied remote port is visible to the CLI caller.
	listener, err := client.Listen("tcp", remoteAddr)
	if err != nil {
		return fmt.Errorf("listen on remote port %d: %w", f.RemotePort, err)
	}

	f.mu.Lock()
	f.listener = listener
	f.mu.Unlock()

	log.Printf("[portforward] Remote forward: SSH server listening on port %d", f.RemotePort)

	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		// Accept forwarded connections in a loop.
		for {
			f.mu.RLock()
			if f.closed {
				f.mu.RUnlock()
				return
			}
			currentListener := f.listener
			f.mu.RUnlock()

			if currentListener == nil {
				time.Sleep(1 * time.Second)
				continue
			}

			// Wait for a forwarded connection
			remoteConn, err := currentListener.Accept()
			if err != nil {
				f.mu.RLock()
				closed := f.closed
				f.mu.RUnlock()
				if closed {
					return
				}
				log.Printf("[portforward] Error accepting forwarded connection: %v", err)
				return // Listener is broken or closed
			}

			log.Printf("[portforward] Accepted remote connection from %v", remoteConn.RemoteAddr())

			// Connect to local port to forward the traffic
			localAddr := fmt.Sprintf("127.0.0.1:%d", f.LocalPort)
			localConn, err := net.DialTimeout("tcp", localAddr, 5*time.Second)
			if err != nil {
				log.Printf("[portforward] Failed to connect to local port %d: %v", f.LocalPort, err)
				remoteConn.Close()
				continue
			}

			f.mu.Lock()
			f.conns[localConn] = true
			f.mu.Unlock()

			log.Printf("[portforward] Remote connection forwarded to localhost:%d", f.LocalPort)

			// Bidirectional copy
			go func() {
				defer func() {
					remoteConn.Close()
					localConn.Close()
					f.mu.Lock()
					delete(f.conns, localConn)
					f.mu.Unlock()
				}()
				done := make(chan struct{})
				go func() {
					io.Copy(remoteConn, localConn)
					close(done)
				}()
				io.Copy(localConn, remoteConn)
				<-done
			}()
		}
	}()
	return nil
}

// Close closes the port forwarder
func (f *Forwarder) Close() {
	f.lifecycleMu.Lock()
	defer f.lifecycleMu.Unlock()

	f.closeLocked()
}

// closeLocked closes all connections and listeners. Caller must hold lifecycleMu.
func (f *Forwarder) closeLocked() {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true

	if f.listener != nil {
		f.listener.Close()
	}

	for conn := range f.conns {
		conn.Close()
	}
	f.mu.Unlock()

	f.wg.Wait()
}

// Restart restarts the forwarder with a new SSH client.
func (f *Forwarder) Restart(sshClient *ssh.Client) {
	f.lifecycleMu.Lock()
	defer f.lifecycleMu.Unlock()

	f.closeLocked()

	var listener net.Listener
	var listenErr error
	if f.Type == "local" {
		addr := fmt.Sprintf("127.0.0.1:%d", f.LocalPort)
		for attempt := 1; attempt <= restartListenAttempts; attempt++ {
			listener, listenErr = net.Listen("tcp", addr)
			if listenErr == nil {
				break
			}
			if attempt < restartListenAttempts {
				time.Sleep(restartListenBackoff)
			}
		}
		if listenErr != nil {
			log.Printf("[portforward] Failed to recreate listener on %s after %d attempts: %v", addr, restartListenAttempts, listenErr)
		}
	}

	f.mu.Lock()
	f.sshClient = sshClient
	f.closed = false
	f.conns = make(map[net.Conn]bool)
	f.listener = listener
	f.failed = f.Type == "local" && listener == nil
	f.lastErr = listenErr
	f.mu.Unlock()

	if f.Type == "local" {
		if listener == nil {
			// No listener to accept on and Restart won't be retried on its
			// own — starting the accept loop here would just spin forever
			// on a nil listener while looking alive. Stay closed/failed
			// until the caller closes and re-creates the forward.
			return
		}
		f.startLocalForward()
	} else if f.Type == "remote" {
		if err := f.startRemoteForward(); err != nil {
			f.mu.Lock()
			f.failed = true
			f.lastErr = err
			f.mu.Unlock()
			log.Printf("[portforward] Failed to restore remote forward %d: %v", f.RemotePort, err)
		}
	}
}
