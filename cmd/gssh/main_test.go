package main

import (
	"encoding/json"
	"flag"
	"gssh/internal/config"
	"gssh/internal/protocol"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsIPAddress(t *testing.T) {
	tests := []struct {
		in       string
		expected bool
	}{
		{"192.168.1.1", true},
		{"10.0.0.1", true},
		{"localhost", false},
		{"example.com", false},
		{"2001:db8::1", true},
		{"invalid_ip", false},
	}

	for _, tc := range tests {
		result := isIPAddress(tc.in)
		if result != tc.expected {
			t.Errorf("isIPAddress(%q) expected %v, got %v", tc.in, tc.expected, result)
		}
	}
}

func TestParseJumpHost(t *testing.T) {
	tests := []struct {
		in           string
		expectedUser string
		expectedHost string
		expectedPort int
	}{
		{"user@host:2222", "user", "host", 2222},
		{"host:2222", "defaultUser", "host", 2222},
		{"user@host", "user", "host", 22},
		{"host", "defaultUser", "host", 22},
	}

	for _, tc := range tests {
		jh, err := parseJumpHost(tc.in, "defaultUser", "pass", "key")
		if err != nil {
			t.Fatalf("unexpected error parsing jump host %q: %v", tc.in, err)
		}

		if jh.User != tc.expectedUser || jh.Host != tc.expectedHost || jh.Port != tc.expectedPort {
			t.Errorf("parseJumpHost(%q) expected (%q, %q, %d), got (%q, %q, %d)",
				tc.in, tc.expectedUser, tc.expectedHost, tc.expectedPort, jh.User, jh.Host, jh.Port)
		}
		if jh.Password != "pass" || jh.KeyPath != "key" {
			t.Errorf("expected pass and key to be passed through")
		}
	}

	// Test empty jump string
	jh, err := parseJumpHost("", "user", "pass", "key")
	if err != nil {
		t.Fatalf("unexpected error for empty string")
	}
	if jh != nil {
		t.Errorf("expected nil result for empty string")
	}
}

func TestGenerateFeedbackID(t *testing.T) {
	id := generateFeedbackID()
	if id == "" {
		t.Errorf("expected non-empty ID")
	}
}

func TestBuildFeedbackEntry(t *testing.T) {
	entry := buildFeedbackEntry("my text", "test issue", "gssh cmd", "v1.0.0")

	if entry.Type != "test issue" {
		t.Errorf("expected test issue, got %s", entry.Type)
	}
	if entry.Description != "my text" {
		t.Errorf("expected my text, got %s", entry.Description)
	}
	if entry.ID == "" {
		t.Errorf("expected non-empty ID")
	}
}

func TestSendRequest(t *testing.T) {
	// Create a dummy tcp server to mock the daemon
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	defer ln.Close()

	daemonAddr := ln.Addr().String()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		// Read request
		buf := make([]byte, 1024)
		_, err = conn.Read(buf)
		if err != nil {
			return
		}

		// Write mock response
		resp := protocol.Response{
			JSONRPC: "2.0",
			Result:  map[string]string{"status": "ok"},
			ID:      1,
		}
		respData, _ := json.Marshal(resp)
		conn.Write(respData)
		conn.Write([]byte("\n"))
	}()

	// Send request
	respData, err := sendRequest(daemonAddr, "test_method", nil)
	if err != nil {
		t.Fatalf("sendRequest failed: %v", err)
	}

	if len(respData) == 0 {
		t.Errorf("expected valid response bytes, got empty")
	}
}

func TestAppendFeedback(t *testing.T) {
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	gsshDir := filepath.Join(tempDir, ".gssh")
	os.MkdirAll(gsshDir, 0700)

	entry := buildFeedbackEntry("test", "bug", "cmd", "v1.0")
	err := appendFeedback(entry)
	if err != nil {
		t.Fatalf("appendFeedback failed: %v", err)
	}

	fileContent, err := os.ReadFile(filepath.Join(gsshDir, "feedback.jsonl"))
	if err != nil {
		t.Fatalf("failed to read feedback file: %v", err)
	}

	if !strings.Contains(string(fileContent), "bug") {
		t.Errorf("feedback file does not contain expected entry")
	}
}

func TestResolveSSHConfig(t *testing.T) {
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	// Create a dummy ssh config
	sshDir := filepath.Join(tempDir, ".ssh")
	os.MkdirAll(sshDir, 0700)
	configPath := filepath.Join(sshDir, "config")
	configContent := `
Host myalias
	HostName 10.0.0.5
	User aliasuser
	Port 2222
`
	os.WriteFile(configPath, []byte(configContent), 0600)

	// Test case 1: should skip if it's an IP
	host := "192.168.1.1"
	user := ""
	port := 22
	keyPath := ""
	alias := resolveSSHConfig(&host, &user, &port, &keyPath)
	if alias != "" {
		t.Errorf("expected empty alias for IP, got %s", alias)
	}

	// Test case 2: should skip if user provided
	host = "myalias"
	user = "customuser"
	port = 22
	keyPath = ""
	alias = resolveSSHConfig(&host, &user, &port, &keyPath)
	if alias != "" {
		t.Errorf("expected empty alias when user provided, got %s", alias)
	}

	// Test case 3: should match config
	host = "myalias"
	user = ""
	port = 22
	keyPath = ""
	alias = resolveSSHConfig(&host, &user, &port, &keyPath)
	if alias != "myalias" {
		t.Errorf("expected myalias, got %s", alias)
	}
	if host != "10.0.0.5" {
		t.Errorf("expected host 10.0.0.5, got %s", host)
	}
	if user != "aliasuser" {
		t.Errorf("expected user aliasuser, got %s", user)
	}
	if port != 2222 {
		t.Errorf("expected port 2222, got %d", port)
	}

	// Test case 4: missing config
	host = "unknownhost"
	user = ""
	port = 22
	keyPath = ""
	alias = resolveSSHConfig(&host, &user, &port, &keyPath)
	if alias != "" {
		t.Errorf("expected empty alias for unknown host, got %s", alias)
	}
}

func TestHandleConnect(t *testing.T) {
	// Create a mock daemon
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	defer ln.Close()

	daemonAddr := ln.Addr().String()
	var receivedMethod string
	var receivedParams protocol.ConnectParams

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var req protocol.Request
		json.NewDecoder(conn).Decode(&req)
		receivedMethod = req.Method
		if req.Method == "connect" {
			paramsBytes, _ := json.Marshal(req.Params)
			json.Unmarshal(paramsBytes, &receivedParams)
		}

		resp := protocol.Response{
			JSONRPC: "2.0",
			Result:  map[string]string{"status": "connected"},
			ID:      req.ID,
		}
		respData, _ := json.Marshal(resp)
		conn.Write(respData)
		conn.Write([]byte("\n"))
	}()

	// Setup Home to have an ssh config to test alias
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	sshDir := filepath.Join(tempDir, ".ssh")
	os.MkdirAll(sshDir, 0700)
	configPath := filepath.Join(sshDir, "config")
	configContent := `
Host testalias
	HostName 10.0.0.5
	User aliasuser
	Port 2222
`
	os.WriteFile(configPath, []byte(configContent), 0600)

	args := []string{"-h", "testalias"}
	err = handleConnect(args, daemonAddr)
	if err != nil {
		t.Fatalf("handleConnect failed: %v", err)
	}

	if receivedMethod != "connect" {
		t.Errorf("expected connect method, got %s", receivedMethod)
	}
	if receivedParams.Host != "10.0.0.5" {
		t.Errorf("expected host 10.0.0.5, got %s", receivedParams.Host)
	}
	if receivedParams.User != "aliasuser" {
		t.Errorf("expected user aliasuser, got %s", receivedParams.User)
	}
	if receivedParams.Port != 2222 {
		t.Errorf("expected port 2222, got %d", receivedParams.Port)
	}
	if receivedParams.Alias != "testalias" {
		t.Errorf("expected alias testalias, got %s", receivedParams.Alias)
	}
}

func TestHandleList(t *testing.T) {
	// Create a mock daemon
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	defer ln.Close()

	daemonAddr := ln.Addr().String()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var req protocol.Request
		json.NewDecoder(conn).Decode(&req)

		sessions := []*protocol.Session{
			{ID: "sess1", User: "user1", Host: "host1", Port: 22, Status: "connected", Alias: "myalias"},
			{ID: "sess2", User: "user2", Host: "host2", Port: 2222, Status: "disconnected"},
		}

		resp := protocol.Response{
			JSONRPC: "2.0",
			Result:  sessions,
			ID:      req.ID,
		}
		respData, _ := json.Marshal(resp)
		conn.Write(respData)
		conn.Write([]byte("\n"))
	}()

	// Capture stdout
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	err = handleList(daemonAddr)
	w.Close()
	os.Stdout = oldStdout

	if err != nil {
		t.Fatalf("handleList failed: %v", err)
	}

	var buf strings.Builder
	io.Copy(&buf, r)
	output := buf.String()

	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines in output, got %d: %q", len(lines), output)
	}

	expectedHeader := "ID,HOST/ALIAS,USER,STATUS"
	if lines[0] != expectedHeader {
		t.Errorf("expected header %q, got %q", expectedHeader, lines[0])
	}

	expectedLine1 := "sess1,myalias (host1),user1,connected"
	if lines[1] != expectedLine1 {
		t.Errorf("expected row 1 %q, got %q", expectedLine1, lines[1])
	}

	expectedLine2 := "sess2,host2,user2,disconnected"
	if lines[2] != expectedLine2 {
		t.Errorf("expected row 2 %q, got %q", expectedLine2, lines[2])
	}
}

func TestHandleDisconnect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	defer ln.Close()

	daemonAddr := ln.Addr().String()
	var receivedMethod string

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var req protocol.Request
		json.NewDecoder(conn).Decode(&req)
		receivedMethod = req.Method

		resp := protocol.Response{
			JSONRPC: "2.0",
			Result:  map[string]string{"status": "ok"},
			ID:      req.ID,
		}
		respData, _ := json.Marshal(resp)
		conn.Write(respData)
		conn.Write([]byte("\n"))
	}()

	err = handleDisconnect([]string{"-s", "sess_disconnect"}, daemonAddr)
	if err != nil {
		t.Fatalf("handleDisconnect failed: %v", err)
	}

	if receivedMethod != "disconnect" {
		t.Errorf("expected disconnect method, got %s", receivedMethod)
	}
}

func TestHandleReconnect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	defer ln.Close()

	daemonAddr := ln.Addr().String()
	var receivedMethod string

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var req protocol.Request
		json.NewDecoder(conn).Decode(&req)
		receivedMethod = req.Method

		resp := protocol.Response{
			JSONRPC: "2.0",
			Result:  map[string]string{"status": "ok"},
			ID:      req.ID,
		}
		respData, _ := json.Marshal(resp)
		conn.Write(respData)
		conn.Write([]byte("\n"))
	}()

	err = handleReconnect([]string{"sess_reconnect"}, daemonAddr)
	if err != nil {
		t.Fatalf("handleReconnect failed: %v", err)
	}

	if receivedMethod != "reconnect" {
		t.Errorf("expected reconnect method, got %s", receivedMethod)
	}
}

func TestResolveExecInputSSHHeredoc(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	if err := fs.Parse([]string{"cat > /tmp/claude-edge"}); err != nil {
		t.Fatal(err)
	}
	body := "#!/bin/sh\necho hello\n"
	command, stdin, err := resolveExecInput(fs, false, "", strings.NewReader(body), false)
	if err != nil {
		t.Fatal(err)
	}
	if command != "cat > /tmp/claude-edge" {
		t.Fatalf("command = %q", command)
	}
	if string(stdin) != body {
		t.Fatalf("stdin = %q, want heredoc body", stdin)
	}
}

func TestResolveExecInputImplicitScript(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	script := "cat > /tmp/claude-edge << 'EOF'\nhello\nEOF\n"
	command, stdin, err := resolveExecInput(fs, false, "", strings.NewReader(script), false)
	if err != nil {
		t.Fatal(err)
	}
	if command != script {
		t.Fatalf("command = %q, want full script", command)
	}
	if stdin != nil {
		t.Fatalf("stdin should be unused when the script is the command, got %q", stdin)
	}
}

func TestResolveExecInputFlagStdinNotForwarded(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	script := "cd /srv/app\nmake deploy\n"
	command, stdin, err := resolveExecInput(fs, true, "", strings.NewReader(script), false)
	if err != nil {
		t.Fatal(err)
	}
	if command != script {
		t.Fatalf("command = %q", command)
	}
	if stdin != nil {
		t.Fatalf("explicit --stdin must not also forward stdin, got %q", stdin)
	}
}

func TestResolveExecInputTTYDoesNotReadStdin(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	if err := fs.Parse([]string{"ls", "-la"}); err != nil {
		t.Fatal(err)
	}
	command, stdin, err := resolveExecInput(fs, false, "", strings.NewReader("should not be read"), true)
	if err != nil {
		t.Fatal(err)
	}
	if command != "ls -la" {
		t.Fatalf("command = %q", command)
	}
	if stdin != nil {
		t.Fatalf("TTY stdin must not be forwarded, got %q", stdin)
	}
}

func TestCommandInputAndTmuxPasteCommand(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.String("unused", "", "")
	if err := fs.Parse([]string{"echo one\necho 'two'"}); err != nil {
		t.Fatal(err)
	}
	text, err := commandInput(fs, false, "")
	if err != nil {
		t.Fatalf("commandInput: %v", err)
	}
	if text != "echo one\necho 'two'" {
		t.Fatalf("newlines changed: %q", text)
	}

	forwarded := tmuxPasteCommand("deploy:0.1", text, true)
	if strings.Contains(forwarded, text) {
		t.Fatalf("raw text must not be embedded in transport command: %s", forwarded)
	}
	if !strings.Contains(forwarded, "tmux paste-buffer -d -t 'deploy:0.1'") ||
		!strings.Contains(forwarded, "tmux send-keys -t 'deploy:0.1' Enter") {
		t.Fatalf("unexpected tmux command: %s", forwarded)
	}
}

func TestHandleExecResolvesSavedAlias(t *testing.T) {
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	sm, err := config.NewSessionManager()
	if err != nil {
		t.Fatal(err)
	}
	if err := sm.SaveAlias("prod", "session-prod", "example.test", "deploy"); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	paramsCh := make(chan protocol.ExecParams, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var req protocol.Request
		if err := json.NewDecoder(conn).Decode(&req); err != nil {
			return
		}
		var params protocol.ExecParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return
		}
		paramsCh <- params
		response, _ := json.Marshal(protocol.Response{JSONRPC: "2.0", Result: protocol.ExecResult{}, ID: req.ID})
		conn.Write(append(response, '\n'))
	}()

	if err := handleExec([]string{"-s", "prod", "echo", "hello"}, ln.Addr().String()); err != nil {
		t.Fatalf("handleExec: %v", err)
	}
	params := <-paramsCh
	if params.SessionID != "session-prod" {
		t.Fatalf("got session ID %q, want saved alias target", params.SessionID)
	}
	if params.Command != "echo hello" {
		t.Fatalf("got command %q", params.Command)
	}
}

func TestHandleUse(t *testing.T) {
	// Need to mock the daemon and session configuration
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	defer ln.Close()
	daemonAddr := ln.Addr().String()

	// Mock daemon handling connections
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}

			go func(c net.Conn) {
				defer c.Close()
				var req protocol.Request
				json.NewDecoder(c).Decode(&req)

				if req.Method == "use" {
					resp := protocol.Response{
						JSONRPC: "2.0",
						Result:  map[string]string{"status": "ok"},
						ID:      req.ID,
					}
					respData, _ := json.Marshal(resp)
					c.Write(respData)
					c.Write([]byte("\n"))
				} else if req.Method == "list" {
					sessions := []*protocol.Session{
						{ID: "session1", Host: "example.com", User: "usr"},
					}
					resp := protocol.Response{
						JSONRPC: "2.0",
						Result:  sessions,
						ID:      req.ID,
					}
					respData, _ := json.Marshal(resp)
					c.Write(respData)
					c.Write([]byte("\n"))
				}
			}(conn)
		}
	}()

	// 1. Save an alias
	// We handle Use by calling SaveAlias. Note that handleUse does `sessionIDOrAlias := fs.Arg(0)`
	// so the first arg should be the session ID, which we map to an alias.
	err = handleUse([]string{"-save", "testalias", "session1"}, daemonAddr)
	if err != nil {
		t.Fatalf("handleUse save failed: %v", err)
	}

	// 2. List aliases (capture output)
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	err = handleUse([]string{"-list"}, daemonAddr)
	w.Close()
	os.Stdout = oldStdout

	var buf strings.Builder
	io.Copy(&buf, r)
	output := buf.String()
	if !strings.Contains(output, "testalias") {
		t.Errorf("expected testalias in output, got: %s", output)
	}

	// 3. Connect using an alias. This will connect to the mock daemon.
	err = handleUse([]string{"testalias"}, daemonAddr)
	if err != nil {
		t.Fatalf("handleUse connect failed: %v", err)
	}

	// 4. Forget an alias
	err = handleUse([]string{"-forget", "testalias"}, daemonAddr)
	if err != nil {
		t.Fatalf("handleUse forget failed: %v", err)
	}
}
