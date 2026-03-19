package rpc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"

	"gssh/internal/protocol"
)

func TestHandle_InvalidJSON(t *testing.T) {
	handler := NewHandler(nil)

	invalidJSON := []byte(`{invalid json`)

	respBytes, err := handler.Handle(invalidJSON)
	if err != nil {
		t.Fatalf("Handle returned unexpected error: %v", err)
	}

	var resp protocol.Response
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		t.Fatalf("Failed to unmarshal response: %v", err)
	}

	if resp.Error == nil {
		t.Fatal("Expected error in response, got nil")
	}

	if resp.Error.Code != -32700 {
		t.Errorf("Expected error code -32700, got %d", resp.Error.Code)
	}

	if resp.Error.Message != "Parse error" {
		t.Errorf("Expected error message 'Parse error', got '%s'", resp.Error.Message)
	}
}

// TestHandleConnectionLargeRequest verifies that requests larger than the old
// fixed 4096-byte buffer are handled correctly after switching to bufio.Scanner.
// With the old code a 5 KB request was silently truncated to 4096 bytes,
// producing a JSON parse error. With the new code the full line is read and
// the response carries the correct error code (-32601 method-not-found).
func TestHandleConnectionLargeRequest(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()

	handler := NewHandler(nil)
	go handleConnection(serverConn, handler)

	// Build a JSON request whose total size is well above 4096 bytes.
	// Use an unknown method name so the handler returns -32601 without
	// touching the (nil) manager.
	longMethod := strings.Repeat("x", 5000)
	req := fmt.Sprintf(`{"jsonrpc":"2.0","method":%q,"params":{},"id":42}`, longMethod)
	if len(req) <= 4096 {
		t.Fatalf("test request too short (%d bytes); increase padding", len(req))
	}

	if _, err := fmt.Fprintf(clientConn, "%s\n", req); err != nil {
		t.Fatalf("write: %v", err)
	}

	scanner := bufio.NewScanner(clientConn)
	if !scanner.Scan() {
		t.Fatal("no response received")
	}

	var resp protocol.Response
	if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.Error == nil {
		t.Fatal("expected error response for unknown method, got nil")
	}
	// -32700 = parse error (old truncated code), -32601 = method not found (correct)
	if resp.Error.Code != -32601 {
		t.Errorf("expected -32601 (method not found), got %d — request may have been truncated", resp.Error.Code)
	}
	if resp.ID == nil {
		t.Error("response should echo back the request ID")
	}
}
