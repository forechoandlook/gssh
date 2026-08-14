package rpc

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"gssh/internal/protocol"
	"gssh/internal/session"
)

func TestHandlerExecAcceptsBinaryStdinWithoutSession(t *testing.T) {
	body := make([]byte, 4096)
	for i := range body {
		body[i] = byte(i)
	}
	params, err := json.Marshal(protocol.ExecParams{
		SessionID: "missing",
		Command:   "cat > /tmp/bin",
		Stdin:     body,
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := json.Marshal(protocol.Request{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "exec",
		Params:  params,
	})
	if err != nil {
		t.Fatal(err)
	}

	respData, err := NewHandler(session.NewManager()).Handle(req)
	if err != nil {
		t.Fatal(err)
	}
	var resp protocol.Response
	if err := json.Unmarshal(respData, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error == nil {
		t.Fatal("expected a session error")
	}
	if resp.Error.Code == -32602 {
		t.Fatalf("binary stdin should unmarshal; got invalid params: %+v", resp.Error)
	}
	if !strings.Contains(strings.ToLower(resp.Error.Message), "session") {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
}

func TestHandlerExecMultilineCommandWithoutStdin(t *testing.T) {
	params, err := json.Marshal(protocol.ExecParams{
		Command: "cat > /tmp/f << 'EOF'\nhello\nEOF\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := json.Marshal(protocol.Request{
		JSONRPC: "2.0",
		ID:      2,
		Method:  "exec",
		Params:  params,
	})
	if err != nil {
		t.Fatal(err)
	}
	respData, err := NewHandler(session.NewManager()).Handle(req)
	if err != nil {
		t.Fatal(err)
	}
	var resp protocol.Response
	if err := json.Unmarshal(respData, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error == nil || resp.Error.Code == -32602 || resp.Error.Code == -32700 {
		t.Fatalf("multiline command should parse, got %+v", resp.Error)
	}
}

func TestHandleConnectionAcceptsPayloadOverOldOneMegLimit(t *testing.T) {
	h := NewHandler(session.NewManager())
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go handleConnection(server, h)

	// Old scanner max was 1MiB. A 1.2MiB command must now be accepted
	// (the exec itself fails because there is no session).
	cmd := strings.Repeat("a", 1200*1024)
	params, err := json.Marshal(protocol.ExecParams{Command: cmd})
	if err != nil {
		t.Fatal(err)
	}
	req, err := json.Marshal(protocol.Request{
		JSONRPC: "2.0",
		ID:      7,
		Method:  "exec",
		Params:  params,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write(append(req, '\n')); err != nil {
		t.Fatal(err)
	}

	if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var resp protocol.Response
	if err := json.NewDecoder(client).Decode(&resp); err != nil {
		t.Fatalf("daemon dropped the >1MiB request: %v", err)
	}
	if resp.Error == nil {
		t.Fatal("expected a session error, not success")
	}
	if !strings.Contains(strings.ToLower(resp.Error.Message), "session") {
		t.Fatalf("unexpected error after large request: %+v", resp.Error)
	}
}
