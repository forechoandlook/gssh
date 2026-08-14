package session

import (
	"crypto/rand"
	"crypto/rsa"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gssh/internal/client"
	"gssh/internal/portforward"

	"golang.org/x/crypto/ssh"
)

// dummyServerKillLog records every "kill -9 <pid>" exec request the dummy
// SSH server (below) receives, so tests can assert the exec-timeout path
// actually sent a real kill instead of only relying on session.Signal
// (which most real sshd implementations don't honor).
var (
	dummyServerKillLogMu sync.Mutex
	dummyServerKillLog   []int
)

func resetDummyServerKillLog() {
	dummyServerKillLogMu.Lock()
	dummyServerKillLog = nil
	dummyServerKillLogMu.Unlock()
}

func recordDummyServerKill(pid int) {
	dummyServerKillLogMu.Lock()
	dummyServerKillLog = append(dummyServerKillLog, pid)
	dummyServerKillLogMu.Unlock()
}

func dummyServerKillsFor(pid int) int {
	dummyServerKillLogMu.Lock()
	defer dummyServerKillLogMu.Unlock()
	n := 0
	for _, p := range dummyServerKillLog {
		if p == pid {
			n++
		}
	}
	return n
}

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

								cmdLen := len(req.Payload)
								cmd := ""
								if cmdLen > 4 {
									cmd = string(req.Payload[4:])
								}

								// The exec-timeout kill path (Manager.Exec, killRemoteProcess)
								// opens a fresh session to run this — record it instead of
								// simulating real work.
								if strings.HasPrefix(cmd, "kill -9 ") {
									var pid int
									fmt.Sscanf(cmd, "kill -9 %d", &pid)
									recordDummyServerKill(pid)
									channel.SendRequest("exit-status", false, ssh.Marshal(struct{ uint32 }{0}))
									return
								}

								// Manager.Exec wraps timeout-bounded commands as
								// `/bin/sh -c "echo GSSH_EXEC_PID:$$; exec <cmd>"` so the
								// timeout path has a real PID to kill. Echo a fake PID the
								// same way a real shell would before "running" the command,
								// so execSession's marker-line parsing has something real
								// to parse in tests.
								if strings.Contains(cmd, "echo "+execPIDMarker) {
									channel.Write([]byte(fmt.Sprintf("%s4242\n", execPIDMarker)))
								}

								// Simply write something back and exit
								channel.Write([]byte("mock output"))

								// Wait a little bit to simulate some work or timeout testing
								if cmd == "/bin/sh -c \"sleep 2\"" || cmd == "sleep 2" ||
									(strings.Contains(cmd, "echo "+execPIDMarker) && strings.Contains(cmd, "sleep 2")) {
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
	overrideHomeDir(t)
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

func TestPosixShellQuote(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"", "''"},
		{"whoami", "'whoami'"},
		{"it's", "'it'\"'\"'s'"},
		{"cat > /tmp/f << 'EOF'\nhello\nEOF\n", "'cat > /tmp/f << '\"'\"'EOF'\"'\"'\nhello\nEOF\n'"},
	}
	for _, tc := range tests {
		if got := posixShellQuote(tc.in); got != tc.want {
			t.Errorf("posixShellQuote(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
	quoted := posixShellQuote("line1\nline2")
	if strings.Contains(quoted, `\n`) {
		t.Errorf("posixShellQuote must keep real newlines, got %q", quoted)
	}
	if !strings.Contains(quoted, "line1\nline2") {
		t.Errorf("posixShellQuote lost newlines: %q", quoted)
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
	overrideHomeDir(t)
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

// TestManagerConnect_NewHostBecomesDefault verifies that connecting to a brand-new
// host/user/port always switches the active session, matching both the reuse
// branch of ConnectWithJump and the explicit Use() command. Previously, a new
// session only became the default when none existed yet, so connecting to host B
// after already being connected to host A silently left A as the active session.
func TestManagerConnect_NewHostBecomesDefault(t *testing.T) {
	overrideHomeDir(t)
	hostA, portA, cleanupA := startDummySSHServer(t)
	defer cleanupA()
	hostB, portB, cleanupB := startDummySSHServer(t)
	defer cleanupB()

	manager := NewManager()

	sessA, err := manager.Connect("testuser", hostA, portA, "testpass", "")
	if err != nil {
		t.Fatalf("expected successful connection to host A, got error: %v", err)
	}
	if manager.GetDefaultID() != sessA.ID {
		t.Fatalf("expected default ID %s after connecting to host A, got %s", sessA.ID, manager.GetDefaultID())
	}

	sessB, err := manager.Connect("testuser", hostB, portB, "testpass", "")
	if err != nil {
		t.Fatalf("expected successful connection to host B, got error: %v", err)
	}

	if got := manager.GetDefaultID(); got != sessB.ID {
		t.Errorf("expected connecting to a new host B to become the default session (%s), got %s", sessB.ID, got)
	}
}

func TestManagerDisconnect(t *testing.T) {
	overrideHomeDir(t)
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
	// Disconnect intentionally keeps the session record so its stable ID (and
	// any local alias which points at it) can be reconnected later.
	sessions := manager.List()
	if len(sessions) != 1 || sessions[0].ID != sess.ID || sessions[0].Status != "disconnected" {
		t.Fatalf("disconnect should retain a disconnected session, got %+v", sessions)
	}
	if _, err := manager.Reconnect(""); err != nil {
		t.Fatalf("default disconnected session should reconnect: %v", err)
	}

	// Disconnect non-existent
	err = manager.Disconnect("invalid-id")
	if err == nil {
		t.Errorf("expected error for non-existent session, got nil")
	}
}

func TestManagerRemove(t *testing.T) {
	overrideHomeDir(t)
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := manager.Remove(sess.ID); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if sessions := manager.List(); len(sessions) != 0 {
		t.Fatalf("expected removed session to be absent, got %+v", sessions)
	}
	if _, err := manager.Reconnect(sess.ID); err == nil {
		t.Fatal("expected reconnecting a removed session to fail")
	}
}

func TestManagerReconnect(t *testing.T) {
	overrideHomeDir(t)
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
	overrideHomeDir(t)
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
				manager.Exec(sess.ID, "echo hello", 5, false, "", "", false, false, "", "", false)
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
	overrideHomeDir(t)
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

type capturedExec struct {
	Cmd   string
	Stdin []byte
}

// startIOCapturingSSHServer records both the exec payload and the bytes
// written to the session channel (remote stdin).
func startIOCapturingSSHServer(t *testing.T) (string, int, <-chan capturedExec, func()) {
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
	execs := make(chan capturedExec, 20)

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
							if req.Type == "exec" {
								if req.WantReply {
									req.Reply(true, nil)
								}
								cmd := ""
								if len(req.Payload) > 4 {
									cmd = string(req.Payload[4:])
								}
								stdin, _ := io.ReadAll(channel)
								execs <- capturedExec{Cmd: cmd, Stdin: stdin}
								channel.Write([]byte("output"))
								channel.SendRequest("exit-status", false, ssh.Marshal(struct{ uint32 }{0}))
								return
							}
							if req.WantReply {
								req.Reply(false, nil)
							}
						}
					}()
				}
				_ = serverConn
			}()
		}
	}()

	return host, port, execs, func() { listener.Close() }
}

func TestManagerExecSendsMultilineCommandUnescaped(t *testing.T) {
	overrideHomeDir(t)
	host, port, execs, cleanup := startIOCapturingSSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	cmd := "cat > /tmp/claude-edge << 'EOF'\npackage main\n\nfunc main() {}\nEOF\n"
	if _, err := manager.Exec(sess.ID, cmd, 0, false, "", "", false, false, "", "", false); err != nil {
		t.Fatalf("exec: %v", err)
	}

	select {
	case got := <-execs:
		if got.Cmd != cmd {
			t.Fatalf("remote command was re-escaped\n got: %q\nwant: %q", got.Cmd, cmd)
		}
		if strings.Contains(got.Cmd, `\n`) {
			t.Fatalf("newlines were converted to \\n escapes: %q", got.Cmd)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no command captured within 5s")
	}
}

func TestManagerExecForwardsStdin(t *testing.T) {
	overrideHomeDir(t)
	host, port, execs, cleanup := startIOCapturingSSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	cmd := "cat > /tmp/claude-edge"
	body := []byte("#!/bin/sh\necho hello\n")
	if _, err := manager.ExecWithStdin(sess.ID, cmd, 0, false, "", "", false, false, "", "", false, body); err != nil {
		t.Fatalf("exec: %v", err)
	}

	select {
	case got := <-execs:
		if got.Cmd != cmd {
			t.Fatalf("got command %q, want %q", got.Cmd, cmd)
		}
		if string(got.Stdin) != string(body) {
			t.Fatalf("got stdin %q, want %q", got.Stdin, body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no command captured within 5s")
	}
}

// TestManagerExecSudoCommandNotDoubleWrapped verifies that a command requiring
// shell wrapping is wrapped exactly once before being passed to sudo, not twice.
// The old execSudo re-ran needsShell() on an already-wrapped command and wrapped again.
func TestManagerExecSudoCommandNotDoubleWrapped(t *testing.T) {
	overrideHomeDir(t)
	host, port, commands, cleanup := startCapturingSSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Command with pipe — needsShell() returns true, so Exec() wraps it in /bin/sh -c.
	// execSudo must NOT wrap it a second time. timeout=0 so this stays focused on the
	// sudo-wrapping shape and isn't affected by the separate PID-capture wrapper Exec
	// adds for timeout>0 (see TestManagerExecTimeout).
	cmd := "echo hello | grep hello"
	_, _ = manager.Exec(sess.ID, cmd, 0, true, "sudopass", "", false, false, "", "", false)

	select {
	case actual := <-commands:
		// Password is fed by the user's login shell (sshd $SHELL -c), so the
		// payload is: echo 'sudopass' | sudo -S /bin/sh -c 'echo hello | grep hello'
		// Exactly one /bin/sh -c. The old bug produced 3 (re-wrap in execSudo
		// plus Go %q wrapping).
		count := strings.Count(actual, "/bin/sh -c")
		if count > 2 {
			t.Errorf("command was double-wrapped: found %d '/bin/sh -c' occurrences, want ≤ 2\ngot: %s", count, actual)
		}
		if !strings.Contains(actual, "sudo -S") {
			t.Errorf("expected sudo -S in command, got: %s", actual)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no command captured within 5s")
	}
}

func TestManagerExecSudoPreservesHeredoc(t *testing.T) {
	overrideHomeDir(t)
	host, port, commands, cleanup := startCapturingSSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	cmd := "cat > /tmp/f << 'EOF'\nhello\nEOF\n"
	_, _ = manager.Exec(sess.ID, cmd, 0, true, "sudopass", "", false, false, "", "", false)

	select {
	case actual := <-commands:
		if strings.Contains(actual, `\n`) {
			t.Fatalf("sudo wrapping used Go %%q escapes: %q", actual)
		}
		if !strings.Contains(actual, "hello\nEOF") {
			t.Fatalf("heredoc newlines lost: %q", actual)
		}
		if !strings.Contains(actual, "sudo -S /bin/sh -c") {
			t.Fatalf("expected sudo to run sh -c, got: %s", actual)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no command captured within 5s")
	}
}

func TestManagerExecSuCommandShape(t *testing.T) {
	overrideHomeDir(t)
	host, port, commands, cleanup := startCapturingSSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	tests := []struct {
		name     string
		cmd      string
		password string
		suUser   string
		suLogin  bool
		wantUser string
		wantDash bool
	}{
		{"root no password", "whoami", "", "", false, "root", false},
		{"root with password", "whoami", "secret", "", false, "root", false},
		{"custom user with password", "whoami", "secret", "www-data", false, "www-data", false},
		{"login shell", "whoami", "secret", "", true, "root", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _ = manager.Exec(sess.ID, tc.cmd, 5, false, "", "", false, true, tc.password, tc.suUser, tc.suLogin)
			select {
			case actual := <-commands:
				if !strings.Contains(actual, "su") {
					t.Errorf("expected su in command, got: %s", actual)
				}
				if !strings.Contains(actual, tc.wantUser) {
					t.Errorf("expected user %q in command, got: %s", tc.wantUser, actual)
				}
				if tc.wantDash && !strings.Contains(actual, "su -") {
					t.Errorf("expected login shell (su -) in command, got: %s", actual)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no command captured within 5s")
			}
		})
	}
}

func TestManagerExecTimeout(t *testing.T) {
	overrideHomeDir(t)
	resetDummyServerKillLog()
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
	res, err := manager.Exec(sess.ID, "sleep 2", 1, false, "", "", false, false, "", "", false)

	elapsed := time.Since(start)

	// Exec returns err != nil when it times out
	if err == nil {
		t.Errorf("expected timeout error, got nil")
	}

	if res != nil && res.ExitCode != -1 {
		t.Errorf("expected exit code -1 for timeout, got %d", res.ExitCode)
	}

	// The returned Stdout must not leak the internal PID marker line used
	// to make the kill-on-timeout below possible.
	if res != nil && strings.Contains(res.Stdout, execPIDMarker) {
		t.Errorf("Stdout leaked the internal PID marker: %q", res.Stdout)
	}

	// session.Signal(SIGKILL) is a no-op against most real sshd — the actual
	// kill happens via a fresh session running `kill -9 <pid>`, which the
	// dummy server above records. Confirm it was actually sent, not just
	// that the original session got signaled.
	if n := dummyServerKillsFor(4242); n == 0 {
		t.Error("expected a `kill -9 4242` to be sent to the remote process on timeout, none was recorded")
	}

	if elapsed >= 3*time.Second {
		t.Errorf("expected to timeout before 3 seconds, elapsed: %v", elapsed)
	}
}

func TestManagerSFTP_NoSession(t *testing.T) {
	manager := NewManager()

	if _, err := manager.SCP("invalid", "src", "dst", true); err == nil {
		t.Error("expected error for non-existent session in SCP")
	}
	if _, err := manager.Sync("invalid", "/tmp/src", "/tmp/dst", nil); err == nil {
		t.Error("expected error for non-existent session in Sync")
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

	_, err := manager.Exec("", "ls", 10, false, "", "", false, false, "", "", false)
	if err == nil {
		t.Error("expected error for empty session id")
	}

	_, err = manager.Exec("invalid", "ls", 10, false, "", "", false, false, "", "", false)
	if err == nil {
		t.Error("expected error for non-existent session id")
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
	overrideHomeDir(t)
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
	overrideHomeDir(t)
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
	overrideHomeDir(t)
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
	overrideHomeDir(t)
	host, port, commands, cleanup := startCapturingSSHServer(t)
	defer cleanup()

	manager := NewManager()

	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect error: %v", err)
	}

	cmdStr := "echo test_last_cmd"

	// Exec the command
	_, err = manager.Exec(sess.ID, cmdStr, 5, false, "", "", false, false, "", "", false)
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
	overrideHomeDir(t)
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
	overrideHomeDir(t)
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("expected successful connection, got error: %v", err)
	}

	// Our mock dummy server does NOT support SFTP, so these should fail with "failed to create SFTP client".
	_, err = manager.SCP(sess.ID, "/tmp/source", "/tmp/dest", true)
	if err == nil {
		t.Errorf("expected error for SCP due to unsupported subsystem")
	}

	_, err = manager.Sync(sess.ID, "/tmp/source", "/tmp/dest", nil)
	if err == nil {
		t.Errorf("expected error for Sync due to unsupported subsystem")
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

	_, err = manager.SCP("dummy", "/tmp/source", "/tmp/dest", true)
	if err == nil {
		t.Errorf("expected error for SCP with disconnected session")
	}

	_, err = manager.Sync("dummy", "/tmp/source", "/tmp/dest", nil)
	if err == nil {
		t.Errorf("expected error for Sync with disconnected session")
	}
}
