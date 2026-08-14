package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSessionJSON(t *testing.T) {
	session := Session{
		ID:     "test-id",
		Host:   "192.168.1.1",
		User:   "admin",
		Port:   22,
		Status: "connected",
	}

	data, err := json.Marshal(session)
	if err != nil {
		t.Fatalf("failed to marshal: %v", err)
	}

	var parsed Session
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}

	if parsed.ID != session.ID {
		t.Errorf("expected ID %s, got %s", session.ID, parsed.ID)
	}
	if parsed.Host != session.Host {
		t.Errorf("expected Host %s, got %s", session.Host, parsed.Host)
	}
	if parsed.User != session.User {
		t.Errorf("expected User %s, got %s", session.User, parsed.User)
	}
}

func TestExecParamsStdinJSON(t *testing.T) {
	params := ExecParams{
		Command: "cat > /tmp/f",
		Stdin:   []byte("hello\nworld\n"),
	}
	data, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var parsed ExecParams
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if parsed.Command != params.Command {
		t.Errorf("command = %q", parsed.Command)
	}
	if string(parsed.Stdin) != string(params.Stdin) {
		t.Errorf("stdin = %q, want %q", parsed.Stdin, params.Stdin)
	}
}

func TestExecParamsStdinJSONExtreme(t *testing.T) {
	binary := make([]byte, 256)
	for i := range binary {
		binary[i] = byte(i)
	}
	tests := []struct {
		name string
		in   ExecParams
	}{
		{name: "nil stdin omitted", in: ExecParams{Command: "ls"}},
		{name: "empty stdin omitted", in: ExecParams{Command: "ls", Stdin: []byte{}}},
		{name: "binary stdin", in: ExecParams{Command: "cat", Stdin: binary}},
		{name: "unicode command and stdin", in: ExecParams{Command: "cat > /tmp/🎉", Stdin: []byte("中文\n")}},
		{name: "heredoc command", in: ExecParams{Command: "cat << 'EOF'\na\nEOF\n"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if len(tc.in.Stdin) == 0 && strings.Contains(string(data), `"stdin"`) {
				t.Fatalf("empty stdin should be omitted: %s", data)
			}
			var parsed ExecParams
			if err := json.Unmarshal(data, &parsed); err != nil {
				t.Fatal(err)
			}
			if parsed.Command != tc.in.Command {
				t.Fatalf("command = %q", parsed.Command)
			}
			if string(parsed.Stdin) != string(tc.in.Stdin) {
				t.Fatalf("stdin = %q want %q", parsed.Stdin, tc.in.Stdin)
			}
		})
	}
}

func TestExecResultJSON(t *testing.T) {
	result := ExecResult{
		Stdout:   "hello\n",
		Stderr:   "error\n",
		ExitCode: 0,
	}

	data, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("failed to marshal: %v", err)
	}

	var parsed ExecResult
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}

	if parsed.Stdout != result.Stdout {
		t.Errorf("expected stdout %s, got %s", result.Stdout, parsed.Stdout)
	}
	if parsed.ExitCode != result.ExitCode {
		t.Errorf("expected exit code %d, got %d", result.ExitCode, parsed.ExitCode)
	}
}

func TestForwardJSON(t *testing.T) {
	forward := Forward{
		ID:     "fwd-1",
		Type:   "local",
		Local:  8080,
		Remote: 80,
	}

	data, err := json.Marshal(forward)
	if err != nil {
		t.Fatalf("failed to marshal: %v", err)
	}

	var parsed Forward
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}

	if parsed.Type != forward.Type {
		t.Errorf("expected type %s, got %s", forward.Type, parsed.Type)
	}
	if parsed.Local != forward.Local {
		t.Errorf("expected local port %d, got %d", forward.Local, parsed.Local)
	}
}
