package rpc

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"gssh/internal/protocol"
	"gssh/internal/session"
)

func TestHandler_SetShutdownFunc(t *testing.T) {
	h := NewHandler(session.NewManager())
	called := false
	h.SetShutdownFunc(func() { called = true })
	h.shutdownFunc()
	if !called {
		t.Errorf("shutdownFunc not called")
	}
}

func TestHandler_SetRestartFunc(t *testing.T) {
	h := NewHandler(session.NewManager())
	called := false
	h.SetRestartFunc(func() { called = true })
	h.restartFunc()
	if !called {
		t.Errorf("restartFunc not called")
	}
}

func TestHTTPHandler(t *testing.T) {
	manager := session.NewManager()
	handler := HTTPHandler(manager)

	// Test basic GET request (should fail)
	req := httptest.NewRequest("GET", "/", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405 Method Not Allowed, got %v", rr.Code)
	}

	// Test bad POST request body
	req = httptest.NewRequest("POST", "/", strings.NewReader("{bad json"))
	req.Header.Set("Content-Type", "application/json")
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	// Because Handle itself intercepts bad JSON and returns a 200 OK JSONRPC error,
	// HTTP code will be 200. This tests the logic.
	if rr.Code != http.StatusOK {
		t.Errorf("expected 200 OK, got %v", rr.Code)
	}
}

func TestHandler_Handle(t *testing.T) {
	manager := session.NewManager()
	h := NewHandler(manager)

	// 1. Invalid JSON
	respData, err := h.Handle([]byte("{invalid json"))
	if err != nil {
		t.Errorf("unexpected error for invalid JSON")
	}
	var resp protocol.Response
	json.Unmarshal(respData, &resp)
	if resp.Error == nil || resp.Error.Code != -32700 {
		t.Errorf("expected Parse error, got %v", resp.Error)
	}

	// 2. Missing method
	req := protocol.Request{
		JSONRPC: "2.0",
		ID:      1,
	}
	reqData, _ := json.Marshal(req)
	respData, err = h.Handle(reqData)
	if err != nil {
		t.Fatalf("Handle failed: %v", err)
	}

	json.Unmarshal(respData, &resp)
	if resp.Error == nil || resp.Error.Code != -32601 { // Method not found since empty method won't match anything
		t.Errorf("expected Method not found error, got %v", resp.Error)
	}

	// 3. Valid method (List)
	req = protocol.Request{
		JSONRPC: "2.0",
		ID:      2,
		Method:  "list",
	}
	reqData, _ = json.Marshal(req)
	respData, err = h.Handle(reqData)
	if err != nil {
		t.Fatalf("Handle failed: %v", err)
	}
	json.Unmarshal(respData, &resp)

	// 4. Method not found
	req = protocol.Request{
		JSONRPC: "2.0",
		ID:      3,
		Method:  "invalid_method",
	}
	reqData, _ = json.Marshal(req)
	respData, err = h.Handle(reqData)
	if err != nil {
		t.Fatalf("Handle failed: %v", err)
	}
	json.Unmarshal(respData, &resp)
	if resp.Error == nil || resp.Error.Code != -32601 { // Method not found
		t.Errorf("expected Method not found error, got %v", resp.Error)
	}

	// 5. Test Shutdown and Restart hooks
	shutdownCalled := make(chan bool, 1)
	restartCalled := make(chan bool, 1)
	h.SetShutdownFunc(func() { shutdownCalled <- true })
	h.SetRestartFunc(func() { restartCalled <- true })

	req = protocol.Request{JSONRPC: "2.0", ID: 4, Method: "shutdown"}
	reqData, _ = json.Marshal(req)
	h.Handle(reqData)

	req = protocol.Request{JSONRPC: "2.0", ID: 5, Method: "restart"}
	reqData, _ = json.Marshal(req)
	h.Handle(reqData)

	select {
	case <-shutdownCalled:
	case <-time.After(time.Second):
		t.Errorf("shutdown hook not called")
	}

	select {
	case <-restartCalled:
	case <-time.After(time.Second):
		t.Errorf("restart hook not called")
	}
}

func TestHTTPHandler_ValidRequest(t *testing.T) {
	manager := session.NewManager()
	handler := HTTPHandler(manager)

	// Test valid request
	reqObj := protocol.Request{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "list",
	}
	reqData, _ := json.Marshal(reqObj)

	req := httptest.NewRequest("POST", "/", strings.NewReader(string(reqData)))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected 200 OK, got %v", rr.Code)
	}

	var resp protocol.Response
	json.Unmarshal(rr.Body.Bytes(), &resp)
	if resp.Error != nil {
		t.Errorf("expected no error, got %v", resp.Error)
	}
}

func TestServeTCP_InvalidAddress(t *testing.T) {
	manager := session.NewManager()
	err := ServeTCP(manager, "invalid-address")
	if err == nil {
		t.Errorf("expected error for invalid address")
	}

	err = ServeTCPHandler(NewHandler(manager), "invalid-address")
	if err == nil {
		t.Errorf("expected error for invalid address")
	}
}

func TestHandleConnection(t *testing.T) {
	manager := session.NewManager()
	h := NewHandler(manager)

	// Create pipe
	client, server := net.Pipe()

	go func() {
		defer client.Close()
		// Send some invalid data and then close
		client.Write([]byte("{invalid\n"))

		// Send a valid JSON request
		req := protocol.Request{
			JSONRPC: "2.0",
			ID:      1,
			Method:  "list",
		}
		reqData, _ := json.Marshal(req)
		client.Write(reqData)
		client.Write([]byte("\n"))

		// Wait a bit before closing
		time.Sleep(10 * time.Millisecond)
	}()

	go handleConnection(server, h)

	time.Sleep(100 * time.Millisecond)
	server.Close()
}

func TestServeUnixSocket(t *testing.T) {
	manager := session.NewManager()

	// Use an invalid path to trigger error and return immediately
	err := ServeUnixSocket(manager, "/root/invalid/path/that/cannot/exist.sock")
	if err == nil {
		t.Errorf("expected error for invalid socket path")
	}
}

func TestServeTCP_Listener(t *testing.T) {
	manager := session.NewManager()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}

	// Close it so Serve functions return immediately
	ln.Close()

	err = serveTCPListener(manager, ln)
	if err == nil {
		t.Errorf("expected error for closed listener")
	}
}

func TestServeTCPHandler_Listener(t *testing.T) {
	handler := NewHandler(session.NewManager())

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}

	// Close it so Serve functions return immediately
	ln.Close()

	err = serveHandler(handler, ln)
	if err == nil {
		t.Errorf("expected error for closed listener")
	}
}
