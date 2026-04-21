package rpc

import (
	"encoding/json"
	"testing"
	"gssh/internal/protocol"
	"gssh/internal/session"
)

func TestHandler_HandleAllMethodsValid(t *testing.T) {
	manager := session.NewManager()
	h := NewHandler(manager)

	// A connect must be valid enough to parse, but the manager will fail since we have no real server
	req := protocol.Request{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "connect",
		Params:  json.RawMessage(`{"host":"localhost", "port":22, "user":"test"}`),
	}
	reqData, _ := json.Marshal(req)
	respData, _ := h.Handle(reqData)

	var resp protocol.Response
	json.Unmarshal(respData, &resp)
	if resp.Error == nil {
		t.Errorf("expected manager connect error")
	}

	// disconnect
	req = protocol.Request{
		JSONRPC: "2.0",
		Method:  "disconnect",
		Params:  json.RawMessage(`{"session_id":"test"}`),
	}
	reqData, _ = json.Marshal(req)
	respData, _ = h.Handle(reqData)
	json.Unmarshal(respData, &resp)
	if resp.Error == nil {
		t.Errorf("expected manager error")
	}

	// reconnect
	req = protocol.Request{
		JSONRPC: "2.0",
		Method:  "reconnect",
		Params:  json.RawMessage(`{"session_id":"test"}`),
	}
	reqData, _ = json.Marshal(req)
	respData, _ = h.Handle(reqData)
	json.Unmarshal(respData, &resp)
	if resp.Error == nil {
		t.Errorf("expected manager error")
	}

	// exec
	req = protocol.Request{
		JSONRPC: "2.0",
		Method:  "exec",
		Params:  json.RawMessage(`{"session_id":"test", "command":"ls"}`),
	}
	reqData, _ = json.Marshal(req)
	respData, _ = h.Handle(reqData)
	json.Unmarshal(respData, &resp)
	if resp.Error == nil {
		t.Errorf("expected manager error")
	}

	// use
	req = protocol.Request{
		JSONRPC: "2.0",
		Method:  "use",
		Params:  json.RawMessage(`{"session_id":"test"}`),
	}
	reqData, _ = json.Marshal(req)
	respData, _ = h.Handle(reqData)
	json.Unmarshal(respData, &resp)
	if resp.Error == nil {
		t.Errorf("expected manager error")
	}

	// forward
	req = protocol.Request{
		JSONRPC: "2.0",
		Method:  "forward",
		Params:  json.RawMessage(`{"session_id":"test", "local":"8080", "remote":"80"}`),
	}
	reqData, _ = json.Marshal(req)
	respData, _ = h.Handle(reqData)
	json.Unmarshal(respData, &resp)
	if resp.Error == nil {
		t.Errorf("expected manager error")
	}

	// forwards
	req = protocol.Request{
		JSONRPC: "2.0",
		Method:  "forwards",
		Params:  json.RawMessage(`{}`),
	}
	reqData, _ = json.Marshal(req)
	respData, _ = h.Handle(reqData)
	json.Unmarshal(respData, &resp)

	// forward_close
	req = protocol.Request{
		JSONRPC: "2.0",
		Method:  "forward_close",
		Params:  json.RawMessage(`{"forward_id":"test"}`),
	}
	reqData, _ = json.Marshal(req)
	respData, _ = h.Handle(reqData)
	json.Unmarshal(respData, &resp)
	if resp.Error == nil {
		t.Errorf("expected error for forward_close")
	}

	// scp
	req = protocol.Request{
		JSONRPC: "2.0",
		Method:  "scp",
		Params:  json.RawMessage(`{"session_id":"test", "source":"a", "dest":"b"}`),
	}
	reqData, _ = json.Marshal(req)
	respData, _ = h.Handle(reqData)
	json.Unmarshal(respData, &resp)
	if resp.Error == nil {
		t.Errorf("expected error for scp")
	}

	// sync
	req = protocol.Request{
		JSONRPC: "2.0",
		Method:  "sync",
		Params:  json.RawMessage(`{"session_id":"test", "source":"/tmp/src", "dest":"/tmp/dst"}`),
	}
	reqData, _ = json.Marshal(req)
	respData, _ = h.Handle(reqData)
	json.Unmarshal(respData, &resp)
	if resp.Error == nil {
		t.Errorf("expected error for sync")
	}
}
