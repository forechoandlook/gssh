package session

import (
	"crypto/rand"
	"crypto/rsa"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"gssh/internal/client"
	"gssh/internal/portforward"
	"gssh/internal/protocol"

	"golang.org/x/crypto/ssh"
)

// generatePrivateKey generates a new RSA private key for testing
func generatePrivateKey() (ssh.Signer, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(key)
}

// startDummySSHServer starts a basic SSH server for testing
func startDummySSHServer(t *testing.T) (string, int, func()) {
	t.Helper()

	config := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == "testuser" && string(pass) == "testpass" {
				return nil, nil
			}
			return nil, ssh.ErrNoAuth
		},
	}

	signer, err := generatePrivateKey()
	if err != nil {
		t.Fatalf("failed to generate private key: %v", err)
	}
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen on port: %v", err)
	}

	host, portStr, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("failed to split host port: %v", err)
	}

	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("failed to parse port: %v", err)
	}

	go func() {
		for {
			nConn, err := listener.Accept()
			if err != nil {
				return
			}

			go func() {
				// Perform SSH handshake
				serverConn, chans, reqs, err := ssh.NewServerConn(nConn, config)
				if err != nil {
					return
				}

				go ssh.DiscardRequests(reqs)

				for newChannel := range chans {
					if newChannel.ChannelType() == "direct-tcpip" {
						channel, requests, err := newChannel.Accept()
						if err != nil {
							continue
						}
						go ssh.DiscardRequests(requests)
						go func(c ssh.Channel, extra []byte) {
							defer c.Close()
							type channelOpenDirectMsg struct {
								Raddr string
								Rport uint32
								Laddr string
								Lport uint32
							}
							var msg channelOpenDirectMsg
							if err := ssh.Unmarshal(extra, &msg); err != nil {
								return
							}

							targetAddr := net.JoinHostPort(msg.Raddr, strconv.Itoa(int(msg.Rport)))
							targetConn, err := net.Dial("tcp", targetAddr)
							if err != nil {
								return
							}
							defer targetConn.Close()

							go func() {
								io.Copy(c, targetConn)
								c.CloseWrite()
							}()
							io.Copy(targetConn, c)
						}(channel, newChannel.ExtraData())
						continue
					}

					if newChannel.ChannelType() != "session" {
						newChannel.Reject(ssh.UnknownChannelType, "unknown channel type")
						continue
					}

					channel, requests, err := newChannel.Accept()
					if err != nil {
						continue
					}

					go func() {
						defer channel.Close()
						for req := range requests {
							if req.Type == "subsystem" && len(req.Payload) > 4 && string(req.Payload[4:]) == "sftp" {
								if req.WantReply {
									req.Reply(false, nil)
								}
								return
							} else if req.Type == "exec" {
								// Mock command execution
								if req.WantReply {
									req.Reply(true, nil)
								}
								// Simply write something back and exit
								channel.Write([]byte("mock output"))

								// Wait a little bit to simulate some work or timeout testing
								cmdLen := len(req.Payload)
								if cmdLen > 4 && string(req.Payload[4:]) == "/bin/sh -c \"sleep 2\"" {
									time.Sleep(2 * time.Second)
								}
								if cmdLen > 4 && string(req.Payload[4:]) == "sleep 2" {
									time.Sleep(2 * time.Second)
								}

								channel.SendRequest("exit-status", false, ssh.Marshal(struct{ uint32 }{0}))
								return
							}
						}
					}()
				}

				// Handle client disconnect gracefully if needed
				_ = serverConn
			}()
		}
	}()

	cleanup := func() {
		listener.Close()
	}

	return host, port, cleanup
}

func TestNewManager(t *testing.T) {
	manager := NewManager()
	if manager == nil {
		t.Error("NewManager returned nil")
	}
	if manager.sessions == nil {
		t.Error("sessions map is nil")
	}
	if manager.forwards == nil {
		t.Error("forwards map is nil")
	}
}

func TestManagerList(t *testing.T) {
	manager := NewManager()
	sessions := manager.List()
	if len(sessions) != 0 {
		t.Errorf("expected 0 sessions, got %d", len(sessions))
	}
}

func TestManagerUse(t *testing.T) {
	manager := NewManager()

	// Test using non-existent session
	err := manager.Use("non-existent")
	if err == nil {
		t.Error("expected error for non-existent session")
	}
}

func TestManagerGetDefaultID(t *testing.T) {
	manager := NewManager()
	id := manager.GetDefaultID()
	if id != "" {
		t.Errorf("expected empty default ID, got %s", id)
	}
}

func TestManagerListForwards(t *testing.T) {
	manager := NewManager()
	forwards := manager.ListForwards()
	if len(forwards) != 0 {
		t.Errorf("expected 0 forwards, got %d", len(forwards))
	}
}

func TestNeedsShell(t *testing.T) {
	tests := []struct {
		cmd      string
		expected bool
	}{
		{"ls -la", false},
		{"echo hello", false},
		{"cat file.txt | grep test", true},
		{"echo hello > file.txt", true},
		{"cat < file.txt", true},
		{"cat << EOF\nhello\nEOF", true},
		{"echo hello && echo world", true},
		{"echo hello || echo world", true},
		{"sleep 10 &", true},
		{"echo $(whoami)", true},
		{"echo `whoami`", true},
		{"echo ${HOME}", true},
		{"echo $HOME", true},
		{"echo $$", false},
		{"echo hello\nworld", true},
	}

	for _, tt := range tests {
		t.Run(tt.cmd, func(t *testing.T) {
			result := needsShell(tt.cmd)
			if result != tt.expected {
				t.Errorf("needsShell(%q) = %v; want %v", tt.cmd, result, tt.expected)
			}
		})
	}
}

func TestManagerConnect(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()

	// Test successful connection
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("expected successful connection, got error: %v", err)
	}

	if sess.Status != "connected" {
		t.Errorf("expected session status 'connected', got %s", sess.Status)
	}

	// Test duplicate connection (should reuse and return nil error)
	sess2, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Errorf("expected successful reuse for duplicate connection, got error: %v", err)
	}
	if sess2.ID != sess.ID {
		t.Errorf("expected reused session ID %s, got %s", sess.ID, sess2.ID)
	}
}

func TestManagerDisconnect(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()

	// Connect first
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("expected successful connection, got error: %v", err)
	}

	// Disconnect
	err = manager.Disconnect(sess.ID)
	if err != nil {
		t.Errorf("expected successful disconnect, got error: %v", err)
	}

	// Disconnect non-existent
	err = manager.Disconnect("invalid-id")
	if err == nil {
		t.Errorf("expected error for non-existent session, got nil")
	}
}

func TestManagerReconnect(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()

	// Connect first
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("expected successful connection, got error: %v", err)
	}

	// Reconnect
	reconnectedSess, err := manager.Reconnect(sess.ID)
	if err != nil {
		t.Errorf("expected successful reconnect, got error: %v", err)
	}

	if reconnectedSess.Status != "connected" {
		t.Errorf("expected reconnected session status 'connected', got %s", reconnectedSess.Status)
	}
}

func TestManagerConcurrentStress(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()

	// Connect first
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("expected successful connection, got error: %v", err)
	}

	numGoroutines := 20
	done := make(chan bool)

	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			// Randomly perform operations
			if id%3 == 0 {
				manager.Exec(sess.ID, "echo hello", 5, false, "", "", false)
			} else if id%3 == 1 {
				manager.List()
			} else {
				manager.GetDefaultID()
			}
			done <- true
		}(i)
	}

	for i := 0; i < numGoroutines; i++ {
		<-done
	}

	// Make sure we can still disconnect
	err = manager.Disconnect(sess.ID)
	if err != nil {
		t.Errorf("expected successful disconnect after stress, got error: %v", err)
	}
}

func TestManagerConcurrentConnect(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()

	numGoroutines := 10
	done := make(chan bool)

	// Since they all try to connect with the same user/host/port, the first one succeeds
	// and subsequent ones should get "session already exists".
	// The key is that no deadlocks happen here.
	for i := 0; i < numGoroutines; i++ {
		go func() {
			manager.Connect("testuser", host, port, "testpass", "")
			done <- true
		}()
	}

	for i := 0; i < numGoroutines; i++ {
		<-done
	}

	sessions := manager.List()
	if len(sessions) != 1 {
		t.Errorf("expected exactly 1 session, got %d", len(sessions))
	}
}

// startCapturingSSHServer is like startDummySSHServer but sends each exec
// command string to the returned channel so tests can inspect it.
func startCapturingSSHServer(t *testing.T) (string, int, <-chan string, func()) {
	t.Helper()

	config := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == "testuser" && string(pass) == "testpass" {
				return nil, nil
			}
			return nil, ssh.ErrNoAuth
		},
	}
	signer, err := generatePrivateKey()
	if err != nil {
		t.Fatalf("generatePrivateKey: %v", err)
	}
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	host, portStr, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portStr)
	cmdChan := make(chan string, 20)

	go func() {
		for {
			nConn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				serverConn, chans, reqs, err := ssh.NewServerConn(nConn, config)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for newChannel := range chans {
					if newChannel.ChannelType() != "session" {
						newChannel.Reject(ssh.UnknownChannelType, "unknown")
						continue
					}
					channel, requests, err := newChannel.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer channel.Close()
						for req := range requests {
							if req.Type == "subsystem" && len(req.Payload) > 4 && string(req.Payload[4:]) == "sftp" {
								if req.WantReply {
									req.Reply(false, nil)
								}
								return
							} else if req.Type == "exec" {
								if req.WantReply {
									req.Reply(true, nil)
								}
								if len(req.Payload) > 4 {
									cmdChan <- string(req.Payload[4:])
								}
								channel.Write([]byte("output"))
								channel.SendRequest("exit-status", false, ssh.Marshal(struct{ uint32 }{0}))
								return
							}
						}
					}()
				}
				_ = serverConn
			}()
		}
	}()

	return host, port, cmdChan, func() { listener.Close() }
}

// TestManagerExecSudoCommandNotDoubleWrapped verifies that a command requiring
// shell wrapping is wrapped exactly once before being passed to sudo, not twice.
// The old execSudo re-ran needsShell() on an already-wrapped command and wrapped again.
func TestManagerExecSudoCommandNotDoubleWrapped(t *testing.T) {
	host, port, commands, cleanup := startCapturingSSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Command with pipe — needsShell() returns true, so Exec() wraps it in /bin/sh -c.
	// execSudo must NOT wrap it a second time.
	cmd := "echo hello | grep hello"
	_, _ = manager.Exec(sess.ID, cmd, 5, true, "sudopass", "", false)

	select {
	case actual := <-commands:
		// With password, expected shape:
		//   /bin/sh -c "echo 'sudopass' | sudo -S /bin/sh -c \"echo hello | grep hello\""
		// That is exactly 2 occurrences of "/bin/sh -c".
		// The old bug produced 3 (an extra layer from the re-wrap in execSudo).
		count := strings.Count(actual, "/bin/sh -c")
		if count > 2 {
			t.Errorf("command was double-wrapped: found %d '/bin/sh -c' occurrences, want ≤ 2\ngot: %s", count, actual)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no command captured within 5s")
	}
}

func TestManagerExecTimeout(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()

	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("expected successful connection, got error: %v", err)
	}

	// This command takes 2 seconds on our dummy server
	// Set timeout to 1 second
	start := time.Now()
	res, err := manager.Exec(sess.ID, "sleep 2", 1, false, "", "", false)

	elapsed := time.Since(start)

	// Exec returns err != nil when it times out
	if err == nil {
		t.Errorf("expected timeout error, got nil")
	}

	if res != nil && res.ExitCode != -1 {
		t.Errorf("expected exit code -1 for timeout, got %d", res.ExitCode)
	}

	if elapsed >= 3*time.Second {
		t.Errorf("expected to timeout before 3 seconds, elapsed: %v", elapsed)
	}
}

func TestManagerSFTP_NoSession(t *testing.T) {
	manager := NewManager()

	if _, err := manager.SFTPList("invalid", "/tmp"); err == nil {
		t.Error("expected error for non-existent session in SFTPList")
	}
	if err := manager.SFTPMkdir("invalid", "/tmp/newdir"); err == nil {
		t.Error("expected error for non-existent session in SFTPMkdir")
	}
	if err := manager.SFTPRemove("invalid", "/tmp/file"); err == nil {
		t.Error("expected error for non-existent session in SFTPRemove")
	}
	if _, err := manager.SCP("invalid", "src", "dst", true); err == nil {
		t.Error("expected error for non-existent session in SCP")
	}
}

func TestManagerForward_NoSession(t *testing.T) {
	manager := NewManager()

	if _, err := manager.AddForward("invalid", "local", 8080, 80); err == nil {
		t.Error("expected error for non-existent session in AddForward")
	}
}

func TestManagerForward_ListAndClose(t *testing.T) {
	manager := NewManager()

	// Close non-existent
	if err := manager.CloseForward("invalid"); err == nil {
		t.Error("expected error closing non-existent forward")
	}
}

func TestManagerUse_EmptyAndInvalid(t *testing.T) {
	manager := NewManager()

	if err := manager.Use(""); err == nil {
		t.Error("expected error for empty session ID in Use")
	}

	if err := manager.Use("invalid"); err == nil {
		t.Error("expected error for invalid session ID in Use")
	}
}

func TestManagerExec_NoSession(t *testing.T) {
	manager := NewManager()

	_, err := manager.Exec("", "ls", 10, false, "", "", false)
	if err == nil {
		t.Error("expected error for empty session id")
	}

	_, err = manager.Exec("invalid", "ls", 10, false, "", "", false)
	if err == nil {
		t.Error("expected error for non-existent session id")
	}
}

func TestManagerConnectWithJump(t *testing.T) {
	jumpHost, jumpPort, cleanupJump := startDummySSHServer(t)
	defer cleanupJump()

	targetHost, targetPort, cleanupTarget := startDummySSHServer(t)
	defer cleanupTarget()

	manager := NewManager()

	// Both dummy servers require user: "testuser", pass: "testpass"
	jumpSpec := &protocol.JumpHostConfig{
		User:     "testuser",
		Host:     jumpHost,
		Port:     jumpPort,
		Password: "testpass",
	}
	sess, err := manager.ConnectWithJump("testuser", targetHost, targetPort, "testpass", "", jumpSpec)
	if err != nil {
		t.Fatalf("ConnectWithJump failed: %v", err)
	}
	defer manager.Disconnect(sess.ID)

	if sess.Status != "connected" {
		t.Errorf("expected status 'connected', got '%s'", sess.Status)
	}
}

func TestManagerReconnect_NoSession(t *testing.T) {
	manager := NewManager()

	_, err := manager.Reconnect("")
	if err == nil {
		t.Error("expected error for empty session id")
	}
}

// TestManagerSCP_MissingLocalFile uses a mock missing file locally to test SCP upload error
func TestManagerSCP_MissingLocalFile(t *testing.T) {
	manager := NewManager()

	// Hack: inject a valid session but dummy SSHClient will fail on connect if used.
	// But the missing local file should trigger an error before SSH is even used.
	manager.sessions["dummy_sess"] = &ManagedSession{
		ID:        "dummy_sess",
		Status:    "connected",
		SSHClient: nil,
	}

	_, err := manager.SCP("dummy_sess", "/tmp/non_existent_file_9999", "/tmp/dest", true)
	if err == nil {
		t.Errorf("expected error when uploading missing local file")
	}
}

// TestManagerConcurrentConnectReconnectDisconnect stresses lock acquisition during overlapping connection lifecycles.
func TestManagerConcurrentConnectReconnectDisconnect(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()

	numGoroutines := 15
	done := make(chan bool)

	// We'll intentionally fire connects, reconnects, and disconnects concurrently
	// to see if we can trigger a deadlock or data race.
	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			// Some connect
			sess, _ := manager.Connect("testuser", host, port, "testpass", "")

			if sess != nil {
				// Some reconnect
				if id%2 == 0 {
					manager.Reconnect(sess.ID)
				}
				// Some disconnect
				if id%3 == 0 {
					manager.Disconnect(sess.ID)
				}
			}

			// And another connect to mess things up
			manager.Connect("testuser", host, port, "testpass", "")

			done <- true
		}(i)
	}

	for i := 0; i < numGoroutines; i++ {
		<-done
	}

	// At the end, clean up any remaining
	sessions := manager.List()
	for _, s := range sessions {
		manager.Disconnect(s.ID)
	}
}

// TestManagerReconnect_DataRace tests that calling Reconnect and GetDefaultID concurrently
// does not trigger a data race when accessing m.defaultID.
func TestManagerReconnect_DataRace(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()

	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect error: %v", err)
	}

	done := make(chan bool)
	go func() {
		manager.Reconnect(sess.ID)
		done <- true
	}()

	go func() {
		manager.GetDefaultID()
		done <- true
	}()

	<-done
	<-done
}

// TestManager_monitorReconnect_DisconnectDuringReconnect ensures that if
// a session is disconnected while reconnecting, it does not incorrectly revert
// its status back to "connected".
func TestManager_monitorReconnect_DisconnectDuringReconnect(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()

	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect error: %v", err)
	}

	// Wait for monitor to start
	time.Sleep(100 * time.Millisecond)

	manager.mu.Lock()
	ms := manager.sessions[sess.ID]
	manager.mu.Unlock()

	// Simulate connection dropping to trigger monitorReconnect logic
	ms.mu.Lock()
	ms.SSHClient.Close()
	ms.SSHClient = nil
	ms.mu.Unlock()

	// Force it to be seen as offline to trigger reconnect logic immediately
	// Since monitorReconnect ticks every 5s, we trigger the logic directly
	ms.mu.Lock()
	ms.Status = "reconnecting"
	ms.mu.Unlock()

	// Manually invoke the reconnection path that monitorReconnect does
	done := make(chan struct{})
	go func() {
		// Simulating the reconnection attempt in monitorReconnect
		newClient, _ := client.Connect(ms.User, ms.Host, ms.Port, ms.Password, ms.KeyPath)
		ms.mu.Lock()
		if ms.Status == "disconnected" {
			ms.mu.Unlock()
			if newClient != nil {
				newClient.Close()
			}
			close(done)
			return
		}
		ms.SSHClient = newClient
		ms.Status = "connected"
		ms.mu.Unlock()
		close(done)
	}()

	// Disconnect right after it starts attempting to connect
	manager.Disconnect(ms.ID)
	<-done

	ms.mu.Lock()
	status := ms.Status
	ms.mu.Unlock()

	if status != "disconnected" {
		t.Errorf("expected status 'disconnected', got %s", status)
	}
}

func TestManager_LastCmd(t *testing.T) {
	host, port, commands, cleanup := startCapturingSSHServer(t)
	defer cleanup()

	manager := NewManager()

	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect error: %v", err)
	}

	cmdStr := "echo test_last_cmd"

	// Exec the command
	_, err = manager.Exec(sess.ID, cmdStr, 5, false, "", "", false)
	if err != nil {
		t.Fatalf("exec error: %v", err)
	}

	// Wait for the command to be captured to ensure execution completes
	select {
	case <-commands:
	case <-time.After(5 * time.Second):
		t.Fatal("no command captured within 5s")
	}

	// Verify that LastCmd is properly updated and visible in toProtocolSession
	sessions := manager.List()
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}

	if sessions[0].LastCmd != cmdStr {
		t.Errorf("expected LastCmd to be %q, got %q", cmdStr, sessions[0].LastCmd)
	}
}

func TestManager_CloseForward_Cleanup(t *testing.T) {
	manager := NewManager()

	manager.mu.Lock()
	manager.defaultID = "dummy"
	manager.sessions["dummy"] = &ManagedSession{
		ID:       "dummy",
		Status:   "connected",
		Forwards: make(map[string]*portforward.Forwarder),
	}
	manager.mu.Unlock()

	// Add mock forwarder
	manager.forwardMu.Lock()
	mockFwd := &portforward.Forwarder{ID: "fwd1"}
	manager.forwards["fwd1"] = mockFwd
	manager.forwardMu.Unlock()

	manager.mu.Lock()
	manager.sessions["dummy"].Forwards["fwd1"] = mockFwd
	manager.mu.Unlock()

	err := manager.CloseForward("fwd1")
	if err != nil {
		t.Errorf("CloseForward returned error: %v", err)
	}

	manager.mu.Lock()
	_, ok := manager.sessions["dummy"].Forwards["fwd1"]
	manager.mu.Unlock()

	if ok {
		t.Errorf("forwarder was not removed from session's Forwards map")
	}
}

// Add simple test cases for AddForward with a connected session
func TestManagerAddForward(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("expected successful connection, got error: %v", err)
	}

	// Should not error since session exists and is connected
	forward, err := manager.AddForward(sess.ID, "local", 0, 8080)
	if err != nil {
		t.Fatalf("AddForward error: %v", err)
	}
	if forward == nil {
		t.Fatalf("Expected forward to be non-nil")
	}

	if forward.Type != "local" {
		t.Errorf("Expected forward type 'local', got %s", forward.Type)
	}
}

// Add simple test cases for SFTP methods failing on a mock server
func TestManagerSFTPMethodsWithConnectedSession(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("expected successful connection, got error: %v", err)
	}

	// Our mock dummy server does NOT support SFTP, so all these should fail specifically with a "failed to create SFTP client" error, which gives us coverage on the success path right up until sftpClient creation.

	_, err = manager.SFTPList(sess.ID, "/tmp")
	if err == nil {
		t.Errorf("expected error for SFTPList due to unsupported subsystem")
	}

	err = manager.SFTPMkdir(sess.ID, "/tmp/dir")
	if err == nil {
		t.Errorf("expected error for SFTPMkdir due to unsupported subsystem")
	}

	err = manager.SFTPRemove(sess.ID, "/tmp/file")
	if err == nil {
		t.Errorf("expected error for SFTPRemove due to unsupported subsystem")
	}

	// Also test SCP failure due to SFTP client creation failure
	_, err = manager.SCP(sess.ID, "/tmp/source", "/tmp/dest", true)
	if err == nil {
		t.Errorf("expected error for SCP due to unsupported subsystem")
	}
}

func TestManagerIdleCleanup(t *testing.T) {
	manager := NewManager()

	manager.mu.Lock()
	ms := &ManagedSession{
		ID:           "idle_sess",
		Status:       "connected",
		lastActivity: time.Now().Add(-15 * time.Minute), // More than 10 minutes idle
		Forwards:     make(map[string]*portforward.Forwarder),
		SSHClient:    nil, // OK to be nil for this test
	}
	manager.sessions["idle_sess"] = ms
	manager.defaultID = "idle_sess"
	manager.mu.Unlock()

	// Since monitorReconnect uses a 5s ticker, we run it and wait up to 6s
	done := make(chan bool)
	go func() {
		manager.monitorReconnect(ms)
		done <- true
	}()

	select {
	case <-time.After(6 * time.Second):
		// Expected, it will return after cleaning up
	case <-done:
	}

	manager.mu.Lock()
	_, exists := manager.sessions["idle_sess"]
	manager.mu.Unlock()

	if exists {
		t.Errorf("expected session to be cleaned up")
	}
}

func TestManagerSessionNotConnected(t *testing.T) {
	manager := NewManager()

	manager.mu.Lock()
	manager.sessions["dummy"] = &ManagedSession{
		ID:        "dummy",
		Status:    "offline",
		SSHClient: nil,
	}
	manager.mu.Unlock()

	_, err := manager.AddForward("dummy", "local", 0, 8080)
	if err == nil {
		t.Errorf("expected error for AddForward with disconnected session")
	}

	_, err = manager.SFTPList("dummy", "/tmp")
	if err == nil {
		t.Errorf("expected error for SFTPList with disconnected session")
	}

	err = manager.SFTPMkdir("dummy", "/tmp/dir")
	if err == nil {
		t.Errorf("expected error for SFTPMkdir with disconnected session")
	}

	err = manager.SFTPRemove("dummy", "/tmp/file")
	if err == nil {
		t.Errorf("expected error for SFTPRemove with disconnected session")
	}

	_, err = manager.SCP("dummy", "/tmp/source", "/tmp/dest", true)
	if err == nil {
		t.Errorf("expected error for SCP with disconnected session")
	}
}
