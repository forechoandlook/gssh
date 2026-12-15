package protocol

import (
	"encoding/json"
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
