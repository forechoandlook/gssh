package rpc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"

	"bytes"
	"gssh/internal/protocol"
	"gssh/internal/session"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"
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

func TestHandle_InvalidParams(t *testing.T) {
	handler := NewHandler(session.NewManager())

	methods := []string{
		"connect", "disconnect", "reconnect", "exec", "use",
		"forward", "forward_close", "scp", "sftp_list", "sftp_mkdir", "sftp_remove",
	}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			reqStr := fmt.Sprintf(`{"jsonrpc":"2.0","method":"%s","params":123,"id":1}`, method)
			respBytes, err := handler.Handle([]byte(reqStr))
			if err != nil {
				t.Fatalf("Handle error: %v", err)
			}
			var resp protocol.Response
			if err := json.Unmarshal(respBytes, &resp); err != nil {
				t.Fatalf("Unmarshal error: %v", err)
			}
			if resp.Error == nil || resp.Error.Code != -32602 {
				t.Errorf("expected Invalid params error (-32602), got %v", resp.Error)
			}
		})
	}
}

func TestHTTPHandler(t *testing.T) {
	handler := HTTPHandler(session.NewManager())

	t.Run("MethodNotAllowed", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("expected 405 Method Not Allowed, got %d", w.Code)
		}
	})

	t.Run("ValidRequest", func(t *testing.T) {
		reqBody := []byte(`{"jsonrpc":"2.0","method":"list","params":{},"id":1}`)
		req := httptest.NewRequest("POST", "/", bytes.NewBuffer(reqBody))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Errorf("expected 200 OK, got %d", w.Code)
		}
		var resp protocol.Response
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Errorf("unmarshal error: %v", err)
		}
		if resp.Error != nil {
			t.Errorf("expected no error, got %v", resp.Error)
		}
	})
}

func TestServeUnixSocket(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "gssh-test-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	socketPath := filepath.Join(tmpDir, "test.sock")

	manager := session.NewManager()

	go func() {
		// ServeUnixSocket blocks, so run in a goroutine
		err := ServeUnixSocket(manager, socketPath)
		if err != nil && !strings.Contains(err.Error(), "use of closed network connection") {
			// Expected to error out when we remove the directory or close the listener
			// Not checking directly as we don't have a clean way to close from the test
		}
	}()

	// Wait for socket to be created
	time.Sleep(100 * time.Millisecond)

	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatalf("Dial unix: %v", err)
	}
	defer conn.Close()

	reqBody := []byte(`{"jsonrpc":"2.0","method":"list","params":{},"id":1}` + "\n")
	_, err = conn.Write(reqBody)
	if err != nil {
		t.Fatalf("Write error: %v", err)
	}

	scanner := bufio.NewScanner(conn)
	if !scanner.Scan() {
		t.Fatalf("failed to read response")
	}

	var resp protocol.Response
	if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if resp.Error != nil {
		t.Errorf("expected no error, got %v", resp.Error)
	}
}

func TestHandle_ValidParams(t *testing.T) {
	manager := session.NewManager()
	handler := NewHandler(manager)

	// Since we mock nothing, let's test that proper params unmarshal correctly
	// and simply return a -32000 code with a sensible message rather than -32602 parse error

	tests := []struct {
		method      string
		params      string
		expectError bool
	}{
		{"disconnect", `{"session_id":"123"}`, true},
		{"reconnect", `{"session_id":"123"}`, true},
		{"exec", `{"session_id":"123", "command":"ls", "timeout":10}`, true},
		{"use", `{"session_id":"123"}`, true},
		{"forward", `{"session_id":"123", "type":"local", "local":8080, "remote":80}`, true},
		{"forward_close", `{"forward_id":"123"}`, true},
		{"scp", `{"session_id":"123", "source":"a", "dest":"b", "is_upload":true}`, true},
		{"sftp_list", `{"session_id":"123", "path":"/"}`, true},
		{"sftp_mkdir", `{"session_id":"123", "path":"/tmp/a"}`, true},
		{"sftp_remove", `{"session_id":"123", "path":"/tmp/a"}`, true},
		{"list", `{}`, false},
		{"forwards", `{}`, false},
	}

	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			reqStr := fmt.Sprintf(`{"jsonrpc":"2.0","method":"%s","params":%s,"id":1}`, tt.method, tt.params)
			respBytes, err := handler.Handle([]byte(reqStr))
			if err != nil {
				t.Fatalf("Handle error: %v", err)
			}
			var resp protocol.Response
			if err := json.Unmarshal(respBytes, &resp); err != nil {
				t.Fatalf("Unmarshal error: %v", err)
			}

			if tt.expectError {
				if resp.Error == nil {
					t.Errorf("expected error for valid params since not connected")
				} else if resp.Error.Code == -32602 {
					t.Errorf("got -32602 (parse error), expected -32000 (app error)")
				}
			} else {
				if resp.Error != nil {
					t.Errorf("expected no error, got %v", resp.Error)
				}
			}
		})
	}
}

func TestHTTPHandler_Errors(t *testing.T) {
	handler := HTTPHandler(session.NewManager())

	t.Run("BadRequestBody", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/", &errReader{})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("expected 400 Bad Request, got %d", w.Code)
		}
	})
}

type errReader struct{}

func (e *errReader) Read(p []byte) (n int, err error) {
	return 0, fmt.Errorf("read error")
}

func TestShutdownRestartRPC(t *testing.T) {
	manager := session.NewManager()
	handler := NewHandler(manager)

	shutdownCalled := false
	restartCalled := false

	handler.SetShutdownFunc(func() {
		shutdownCalled = true
	})
	handler.SetRestartFunc(func() {
		restartCalled = true
	})

	// Test shutdown
	reqShutdown := []byte(`{"jsonrpc":"2.0","method":"shutdown","params":{},"id":1}`)
	respBytes, err := handler.Handle(reqShutdown)
	if err != nil {
		t.Fatalf("Handle shutdown error: %v", err)
	}

	var resp protocol.Response
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		t.Fatalf("Unmarshal error: %v", err)
	}

	// It's called in a goroutine, so wait a bit
	time.Sleep(10 * time.Millisecond)
	if !shutdownCalled {
		t.Errorf("expected shutdownFunc to be called")
	}

	// Test restart
	reqRestart := []byte(`{"jsonrpc":"2.0","method":"restart","params":{},"id":2}`)
	respBytes, err = handler.Handle(reqRestart)
	if err != nil {
		t.Fatalf("Handle restart error: %v", err)
	}

	if err := json.Unmarshal(respBytes, &resp); err != nil {
		t.Fatalf("Unmarshal error: %v", err)
	}

	time.Sleep(10 * time.Millisecond)
	if !restartCalled {
		t.Errorf("expected restartFunc to be called")
	}
}

func TestServeTCPHandler(t *testing.T) {
	manager := session.NewManager()
	handler := NewHandler(manager)

	// Find an available port
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen on port: %v", err)
	}
	addr := listener.Addr().String()

	go func() {
		err := serveHandler(handler, listener)
		if err != nil && !strings.Contains(err.Error(), "use of closed network connection") {
			// Expected to error out when listener is closed
		}
	}()
	defer listener.Close()

	// Wait for server to start accepting connections
	time.Sleep(100 * time.Millisecond)

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("Dial tcp: %v", err)
	}
	defer conn.Close()

	reqBody := []byte(`{"jsonrpc":"2.0","method":"list","params":{},"id":1}` + "\n")
	_, err = conn.Write(reqBody)
	if err != nil {
		t.Fatalf("Write error: %v", err)
	}

	scanner := bufio.NewScanner(conn)
	if !scanner.Scan() {
		t.Fatalf("failed to read response")
	}

	var resp protocol.Response
	if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if resp.Error != nil {
		t.Errorf("expected no error, got %v", resp.Error)
	}
}

func TestServeTCP(t *testing.T) {
	manager := session.NewManager()

	// Find an available port
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen on port: %v", err)
	}
	addr := listener.Addr().String()

	go func() {
		// serveTCPListener blocks, so run in a goroutine
		err := serveTCPListener(manager, listener)
		if err != nil && !strings.Contains(err.Error(), "use of closed network connection") {
			// Expected to error out when listener is closed
		}
	}()
	defer listener.Close()

	// Wait for server to start accepting connections
	time.Sleep(100 * time.Millisecond)

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("Dial tcp: %v", err)
	}
	defer conn.Close()

	reqBody := []byte(`{"jsonrpc":"2.0","method":"list","params":{},"id":1}` + "\n")
	_, err = conn.Write(reqBody)
	if err != nil {
		t.Fatalf("Write error: %v", err)
	}

	scanner := bufio.NewScanner(conn)
	if !scanner.Scan() {
		t.Fatalf("failed to read response")
	}

	var resp protocol.Response
	if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if resp.Error != nil {
		t.Errorf("expected no error, got %v", resp.Error)
	}
}
