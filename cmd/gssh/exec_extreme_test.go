package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gssh/internal/protocol"
)

type failReader struct{ err error }

func (r failReader) Read([]byte) (int, error) { return 0, r.err }

func parsedFlags(t *testing.T, args []string) *flag.FlagSet {
	t.Helper()
	fs := flag.NewFlagSet("exec", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return fs
}

func TestResolveExecInputExtremeCases(t *testing.T) {
	tmp := t.TempDir()
	script := "cat > /tmp/f << 'EOF'\nhello\n'quoted'\nEOF\n"
	scriptPath := filepath.Join(tmp, "deploy.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	emptyPath := filepath.Join(tmp, "empty.sh")
	if err := os.WriteFile(emptyPath, nil, 0600); err != nil {
		t.Fatal(err)
	}

	binary := make([]byte, 256)
	for i := range binary {
		binary[i] = byte(i)
	}

	tests := []struct {
		name      string
		args      []string
		fromStdin bool
		filePath  string
		stdin     io.Reader
		tty       bool
		wantCmd   string
		wantStdin []byte
		wantErr   string
		stdinNil  bool
	}{
		{
			name:      "stdin and file conflict",
			fromStdin: true,
			filePath:  scriptPath,
			stdin:     strings.NewReader("x"),
			wantErr:   "use only one of --stdin or --file",
		},
		{
			name:      "explicit --stdin rejects empty",
			fromStdin: true,
			stdin:     strings.NewReader(""),
			wantErr:   "empty command from stdin",
		},
		{
			name:      "explicit --stdin read error",
			fromStdin: true,
			stdin:     failReader{errors.New("boom")},
			wantErr:   "failed to read command from stdin",
		},
		{
			name:     "empty command file",
			filePath: emptyPath,
			wantErr:  "empty command file",
		},
		{
			name:     "missing command file",
			filePath: filepath.Join(tmp, "missing.sh"),
			wantErr:  "failed to read command file",
		},
		{
			name:     "file with heredoc is the command",
			filePath: scriptPath,
			stdin:    strings.NewReader("should-not-forward"),
			wantCmd:  script,
			stdinNil: true,
		},
		{
			name:    "tty and no args",
			tty:     true,
			wantErr: "command required",
		},
		{
			name:    "non-tty empty stdin and no args",
			stdin:   strings.NewReader(""),
			wantErr: "command required",
		},
		{
			name:    "non-tty implicit script read error",
			stdin:   failReader{errors.New("boom")},
			wantErr: "failed to read command from stdin",
		},
		{
			name:    "args plus stdin read error",
			args:    []string{"cat", ">", "/tmp/f"},
			stdin:   failReader{errors.New("boom")},
			wantErr: "failed to read stdin",
		},
		{
			name:      "args joined with spaces including redirect",
			args:      []string{"cat", ">", "/tmp/claude-edge"},
			stdin:     strings.NewReader("body\n"),
			wantCmd:   "cat > /tmp/claude-edge",
			wantStdin: []byte("body\n"),
		},
		{
			name:      "single argv already contains newlines",
			args:      []string{"echo one\necho two\n"},
			stdin:     strings.NewReader(""),
			wantCmd:   "echo one\necho two\n",
			wantStdin: []byte{},
		},
		{
			name:      "binary stdin forwarded byte-for-byte",
			args:      []string{"cat > /tmp/bin"},
			stdin:     bytes.NewReader(binary),
			wantCmd:   "cat > /tmp/bin",
			wantStdin: binary,
		},
		{
			name:      "CRLF stdin not normalized",
			args:      []string{"cat"},
			stdin:     strings.NewReader("a\r\nb\n"),
			wantCmd:   "cat",
			wantStdin: []byte("a\r\nb\n"),
		},
		{
			name:     "unicode implicit script",
			stdin:    strings.NewReader("echo 中文 🎉\n"),
			wantCmd:  "echo 中文 🎉\n",
			stdinNil: true,
		},
		{
			name:     "only whitespace implicit script is kept",
			stdin:    strings.NewReader(" \n\t\n"),
			wantCmd:  " \n\t\n",
			stdinNil: true,
		},
		{
			name:     "tty with args ignores pending reader",
			args:     []string{"ls"},
			stdin:    failReader{errors.New("must not read")},
			tty:      true,
			wantCmd:  "ls",
			stdinNil: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fs := parsedFlags(t, tc.args)
			var stdin io.Reader = strings.NewReader("")
			if tc.stdin != nil {
				stdin = tc.stdin
			}
			cmd, data, err := resolveExecInput(fs, tc.fromStdin, tc.filePath, stdin, tc.tty)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cmd != tc.wantCmd {
				t.Fatalf("cmd = %q, want %q", cmd, tc.wantCmd)
			}
			if tc.stdinNil {
				if data != nil {
					t.Fatalf("stdin = %q, want nil", data)
				}
				return
			}
			if !bytes.Equal(data, tc.wantStdin) {
				t.Fatalf("stdin = %q, want %q", data, tc.wantStdin)
			}
		})
	}
}

func TestHandleExecForwardsPipedStdin(t *testing.T) {
	params, err := runHandleExecWithStdin(t, []string{"-s", "sess1", "--", "cat > /tmp/claude-edge"}, []byte("#!/bin/sh\necho hi\n"))
	if err != nil {
		t.Fatal(err)
	}
	if params.Command != "cat > /tmp/claude-edge" {
		t.Fatalf("command = %q", params.Command)
	}
	if string(params.Stdin) != "#!/bin/sh\necho hi\n" {
		t.Fatalf("stdin = %q", params.Stdin)
	}
}

func TestHandleExecImplicitMultilineScript(t *testing.T) {
	script := "cd /srv/app\ncat > ./x << 'EOF'\nit's\nEOF\n"
	params, err := runHandleExecWithStdin(t, nil, []byte(script))
	if err != nil {
		t.Fatal(err)
	}
	if params.Command != script {
		t.Fatalf("command = %q", params.Command)
	}
	if len(params.Stdin) != 0 {
		t.Fatalf("implicit script must not also set Stdin, got %q", params.Stdin)
	}
}

func TestHandleExecStdinFlagDoesNotForward(t *testing.T) {
	script := "echo one\necho two\n"
	params, err := runHandleExecWithStdin(t, []string{"--stdin"}, []byte(script))
	if err != nil {
		t.Fatal(err)
	}
	if params.Command != script {
		t.Fatalf("command = %q", params.Command)
	}
	if len(params.Stdin) != 0 {
		t.Fatalf("--stdin must not populate ExecParams.Stdin, got %q", params.Stdin)
	}
}

func TestParseInterspersedStopsAtDashDash(t *testing.T) {
	fs := flag.NewFlagSet("exec", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sudo := fs.Bool("sudo", false, "")
	timeout := fs.Int("t", 0, "")
	parseInterspersed(fs, []string{"--", "--sudo", "-t", "echo hi"})
	if *sudo {
		t.Fatal("--sudo after -- must stay positional")
	}
	if *timeout != 0 {
		t.Fatal("-t after -- must stay positional")
	}
	if fs.NArg() != 3 || fs.Arg(0) != "--sudo" || fs.Arg(1) != "-t" || fs.Arg(2) != "echo hi" {
		t.Fatalf("args = %q", fs.Args())
	}
}

func TestHandleExecDashDashKeepsFlagLikeCommand(t *testing.T) {
	params, err := runHandleExecWithStdin(t, []string{"--", "--sudo", "-t"}, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if params.Command != "--sudo -t" {
		t.Fatalf("command = %q, -- should stop flag parsing", params.Command)
	}
	if string(params.Stdin) != "x" {
		t.Fatalf("stdin = %q", params.Stdin)
	}
}

func TestHandleExecBinaryStdinJSONRoundTrip(t *testing.T) {
	body := make([]byte, 512)
	for i := range body {
		body[i] = byte(i)
	}
	params, err := runHandleExecWithStdin(t, []string{"cat", ">", "/tmp/bin"}, body)
	if err != nil {
		t.Fatal(err)
	}
	if params.Command != "cat > /tmp/bin" {
		t.Fatalf("command = %q", params.Command)
	}
	if !bytes.Equal(params.Stdin, body) {
		t.Fatalf("binary stdin corrupted through CLI RPC params")
	}
}

func TestSendRequestRejectsOversizedPayload(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, accErr := ln.Accept()
		if accErr != nil {
			return
		}
		io.Copy(io.Discard, conn)
		conn.Close()
	}()

	huge := strings.Repeat("x", protocol.MaxRPCMessageSize)
	_, err = sendRequest(ln.Addr().String(), "exec", huge)
	if err == nil || !strings.Contains(err.Error(), "request too large") {
		t.Fatalf("err = %v, want request too large", err)
	}
}

func runHandleExecWithStdin(t *testing.T, args []string, stdin []byte) (protocol.ExecParams, error) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	paramsCh := make(chan protocol.ExecParams, 1)
	errCh := make(chan error, 1)
	go func() {
		conn, accErr := ln.Accept()
		if accErr != nil {
			errCh <- accErr
			return
		}
		defer conn.Close()
		var req protocol.Request
		if decErr := json.NewDecoder(conn).Decode(&req); decErr != nil {
			errCh <- decErr
			return
		}
		var params protocol.ExecParams
		if decErr := json.Unmarshal(req.Params, &params); decErr != nil {
			errCh <- decErr
			return
		}
		paramsCh <- params
		resp, _ := json.Marshal(protocol.Response{JSONRPC: "2.0", Result: protocol.ExecResult{}, ID: req.ID})
		conn.Write(append(resp, '\n'))
	}()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = r
	defer func() {
		os.Stdin = old
		r.Close()
	}()
	if _, err := w.Write(stdin); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	if err := handleExec(args, ln.Addr().String()); err != nil {
		return protocol.ExecParams{}, err
	}
	select {
	case params := <-paramsCh:
		return params, nil
	case err := <-errCh:
		return protocol.ExecParams{}, err
	}
}
