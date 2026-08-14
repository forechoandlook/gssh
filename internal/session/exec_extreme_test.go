package session

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestPosixShellQuoteRoundTripThroughSh(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}

	payloads := []string{
		"",
		" ",
		"\t",
		"simple",
		"it's",
		"''",
		"'''",
		`'foo'"bar"'baz'`,
		"line1\nline2\n",
		"\n\nleading and trailing\n",
		"crlf\r\nmix\n",
		"tabs\tand spaces  ",
		`$HOME $(whoami) ` + "`id`" + ` ${unset:-x}`,
		`*"?~;&|><!#()[]{}`,
		`backslash\and\\double`,
		"中文 テスト 🎉 café",
		"cat > /tmp/claude-edge << 'EOF'\n#!/bin/sh\necho hello\nEOF\n",
		strings.Repeat("a'b\n", 2000),
		strings.Repeat("x", 64*1024),
	}

	for i, payload := range payloads {
		t.Run(payloadName(i, payload), func(t *testing.T) {
			out, err := exec.Command("sh", "-c", "printf %s "+posixShellQuote(payload)).CombinedOutput()
			if err != nil {
				t.Fatalf("sh: %v\n%s", err, out)
			}
			if string(out) != payload {
				t.Fatalf("round-trip mismatch\n got %q (%d bytes)\nwant %q (%d bytes)",
					clip(out), len(out), clip([]byte(payload)), len(payload))
			}
		})
	}
}

func TestPosixShellQuoteDoubleWrapThroughSh(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}

	payloads := []string{
		"hello\nworld",
		"it's a 'quoted' heredoc\n",
		"cat > /tmp/f << 'EOF'\n$\n`id`\nEOF\n",
		"中文\n🎉\n",
	}
	for i, payload := range payloads {
		t.Run(payloadName(i, payload), func(t *testing.T) {
			inner := "printf %s " + posixShellQuote(payload)
			// Same shape sudo uses: /bin/sh -c 'user command'
			wrapped := "/bin/sh -c " + posixShellQuote(inner)
			out, err := exec.Command("sh", "-c", wrapped).CombinedOutput()
			if err != nil {
				t.Fatalf("sh: %v\n%s", err, out)
			}
			if string(out) != payload {
				t.Fatalf("double-wrap mismatch got %q want %q", clip(out), clip([]byte(payload)))
			}
		})
	}
}

func TestPosixShellQuotePreservesNULInGo(t *testing.T) {
	in := "before\x00after"
	got := posixShellQuote(in)
	if !strings.Contains(got, "\x00") {
		t.Fatalf("NUL stripped: %q", got)
	}
	if strings.Count(got, "\x00") != 1 {
		t.Fatalf("expected one NUL, got %q", got)
	}
}

func TestManagerExecExtremePayloads(t *testing.T) {
	overrideHomeDir(t)
	host, port, execs, cleanup := startIOCapturingSSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	binaryStdin := make([]byte, 256)
	for i := range binaryStdin {
		binaryStdin[i] = byte(i)
	}
	largeStdin := bytes.Repeat([]byte("0123456789abcdef"), 16*1024) // 256KiB

	tests := []struct {
		name    string
		cmd     string
		stdin   []byte
		sudo    bool
		sudoPw  string
		su      bool
		suPw    string
		timeout int
		check   func(t *testing.T, got capturedExec)
	}{
		{
			name: "empty stdin is not attached",
			cmd:  "cat > /tmp/f",
			check: func(t *testing.T, got capturedExec) {
				if got.Cmd != "cat > /tmp/f" {
					t.Fatalf("cmd = %q", got.Cmd)
				}
				if len(got.Stdin) != 0 {
					t.Fatalf("stdin = %q", got.Stdin)
				}
			},
		},
		{
			name:  "binary stdin including NUL and 0xff",
			cmd:   "cat > /tmp/bin",
			stdin: binaryStdin,
			check: func(t *testing.T, got capturedExec) {
				if !bytes.Equal(got.Stdin, binaryStdin) {
					t.Fatalf("binary stdin corrupted: len=%d first16=%x", len(got.Stdin), prefix(got.Stdin, 16))
				}
			},
		},
		{
			name:  "256KiB stdin",
			cmd:   "cat > /tmp/big",
			stdin: largeStdin,
			check: func(t *testing.T, got capturedExec) {
				if !bytes.Equal(got.Stdin, largeStdin) {
					t.Fatalf("large stdin mismatch: got %d want %d", len(got.Stdin), len(largeStdin))
				}
			},
		},
		{
			name:  "CRLF and lone CR preserved on stdin",
			cmd:   "cat",
			stdin: []byte("a\r\nb\rc\n"),
			check: func(t *testing.T, got capturedExec) {
				if string(got.Stdin) != "a\r\nb\rc\n" {
					t.Fatalf("line endings rewritten: %q", got.Stdin)
				}
			},
		},
		{
			name:  "unicode command plus unicode stdin",
			cmd:   "cat > /tmp/中文-🎉",
			stdin: []byte("café\n日本語\n"),
			check: func(t *testing.T, got capturedExec) {
				if got.Cmd != "cat > /tmp/中文-🎉" {
					t.Fatalf("cmd = %q", got.Cmd)
				}
				if string(got.Stdin) != "café\n日本語\n" {
					t.Fatalf("stdin = %q", got.Stdin)
				}
			},
		},
		{
			name: "nested heredoc in the command itself",
			cmd:  "cat > /tmp/x << 'OUTER'\nouter\ncat << 'INNER'\ninner\nINNER\nOUTER\n",
			check: func(t *testing.T, got capturedExec) {
				if strings.Contains(got.Cmd, `\n`) {
					t.Fatalf("escaped: %q", got.Cmd)
				}
				if got.Cmd != "cat > /tmp/x << 'OUTER'\nouter\ncat << 'INNER'\ninner\nINNER\nOUTER\n" {
					t.Fatalf("cmd rewritten: %q", got.Cmd)
				}
			},
		},
		{
			name:   "sudo plus quoted password plus heredoc plus stdin",
			cmd:    "cat > /tmp/f << 'EOF'\nit's\nEOF\n",
			stdin:  []byte("ignored-by-heredoc-but-must-arrive\n"),
			sudo:   true,
			sudoPw: "p@ss'word",
			check: func(t *testing.T, got capturedExec) {
				if strings.Contains(got.Cmd, `\n`) {
					t.Fatalf("sudo used %%q: %q", got.Cmd)
				}
				if !strings.Contains(got.Cmd, "it'\"'\"'s") {
					t.Fatalf("quoted heredoc lost: %q", got.Cmd)
				}
				if !strings.Contains(got.Cmd, posixShellQuote("p@ss'word")) {
					t.Fatalf("sudo password not POSIX-quoted: %q", got.Cmd)
				}
				if !strings.Contains(got.Cmd, "it'\"'\"'s\nEOF") {
					t.Fatalf("heredoc body/newlines lost: %q", got.Cmd)
				}
				if string(got.Stdin) != "ignored-by-heredoc-but-must-arrive\n" {
					t.Fatalf("stdin = %q", got.Stdin)
				}
			},
		},
		{
			name: "su plus password with quotes plus multiline",
			cmd:  "echo one\necho two",
			su:   true,
			suPw: "sec'ret",
			check: func(t *testing.T, got capturedExec) {
				if !strings.Contains(got.Cmd, "su root -c") {
					t.Fatalf("expected su root -c, got %q", got.Cmd)
				}
				if strings.Contains(got.Cmd, `\n`) {
					t.Fatalf("su used %%q: %q", got.Cmd)
				}
				if !strings.Contains(got.Cmd, "echo one\necho two") {
					t.Fatalf("newlines lost: %q", got.Cmd)
				}
				if !strings.Contains(got.Cmd, posixShellQuote("sec'ret")) {
					t.Fatalf("su password not POSIX-quoted: %q", got.Cmd)
				}
			},
		},
		{
			name:    "timeout wrapper keeps multiline and stdin",
			cmd:     "cat > /tmp/f << 'EOF'\nhello\nEOF\n",
			stdin:   []byte("body\n"),
			timeout: 5,
			check: func(t *testing.T, got capturedExec) {
				if !strings.Contains(got.Cmd, execPIDMarker) {
					t.Fatalf("missing timeout marker: %q", got.Cmd)
				}
				if strings.Contains(got.Cmd, `\n`) {
					t.Fatalf("timeout wrap used %%q: %q", got.Cmd)
				}
				if !strings.Contains(got.Cmd, "hello\nEOF") {
					t.Fatalf("heredoc lost under timeout wrap: %q", got.Cmd)
				}
				if string(got.Stdin) != "body\n" {
					t.Fatalf("stdin = %q", got.Stdin)
				}
			},
		},
		{
			name: "metacharacters stay literal in default exec payload",
			cmd:  `echo $HOME && echo $(whoami) || true; cat <<EOF`,
			check: func(t *testing.T, got capturedExec) {
				if got.Cmd != `echo $HOME && echo $(whoami) || true; cat <<EOF` {
					t.Fatalf("cmd rewritten: %q", got.Cmd)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := manager.ExecWithStdin(sess.ID, tc.cmd, tc.timeout, tc.sudo, tc.sudoPw, "", false, tc.su, tc.suPw, "", false, tc.stdin)
			if err != nil {
				t.Fatalf("exec: %v", err)
			}
			select {
			case got := <-execs:
				tc.check(t, got)
			case <-time.After(10 * time.Second):
				t.Fatal("no exec captured")
			}
		})
	}
}

func TestManagerExecLastCmdIsOriginal(t *testing.T) {
	overrideHomeDir(t)
	host, port, execs, cleanup := startIOCapturingSSHServer(t)
	defer cleanup()

	manager := NewManager()
	sess, err := manager.Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	original := "cat > /tmp/f << 'EOF'\nhello\nEOF\n"
	if _, err := manager.ExecWithStdin(sess.ID, original, 0, true, "pw", "", false, false, "", "", false, []byte("x")); err != nil {
		t.Fatalf("exec: %v", err)
	}
	select {
	case got := <-execs:
		if got.Cmd == original {
			t.Fatal("sudo path should wrap the command")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no exec captured")
	}

	sessions := manager.List()
	if len(sessions) != 1 || sessions[0].LastCmd != original {
		t.Fatalf("LastCmd should stay the unwrapped original, got %#v", sessions)
	}
}

func payloadName(i int, payload string) string {
	if payload == "" {
		return "empty"
	}
	if !utf8.ValidString(payload) {
		return "invalid-utf8"
	}
	r := []rune(payload)
	if len(r) > 24 {
		return strings.ReplaceAll(string(r[:24]), "\n", "\\n")
	}
	if len(payload) > 32*1024 {
		return "64kib"
	}
	_ = i
	return strings.ReplaceAll(payload, "\n", "\\n")
}

func clip(b []byte) string {
	if len(b) > 120 {
		return string(b[:120]) + "..."
	}
	return string(b)
}

func prefix(b []byte, n int) []byte {
	if len(b) < n {
		return b
	}
	return b[:n]
}
