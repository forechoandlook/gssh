package rpc

import (
	"encoding/json"
	"gssh/internal/protocol"
	"gssh/internal/session"
	"testing"
)

func TestHandler_HandleAllMethods(t *testing.T) {
	manager := session.NewManager()
	h := NewHandler(manager)

	methods := []string{
		"connect", "disconnect", "remove", "reconnect", "exec",
		"use", "forward", "forwards", "forward_close",
		"scp", "sync", "sync_watch", "sync_list", "sync_stop",
	}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			// First, test with valid JSON but incorrect types to hit Unmarshal error block
			// e.g. a string where an object is expected
			req := protocol.Request{
				JSONRPC: "2.0",
				ID:      1,
				Method:  method,
				Params:  json.RawMessage(`"not_an_object"`),
			}
			reqData, _ := json.Marshal(req)
			respData, _ := h.Handle(reqData)

			var resp protocol.Response
			json.Unmarshal(respData, &resp)

			noParams := method == "forwards" || method == "sync_list"

			if !noParams {
				if resp.Error == nil || resp.Error.Code != -32602 {
					t.Errorf("expected Invalid params error for %s, got %v", method, resp.Error)
				}
			}

			// Second, test with valid empty struct which should fail naturally in the manager
			req.Params = json.RawMessage(`{}`)
			reqData, _ = json.Marshal(req)
			respData, _ = h.Handle(reqData)

			if !noParams {
				json.Unmarshal(respData, &resp)
				// We expect an error from the manager because the params are empty/invalid for actual use
				if resp.Error == nil {
					t.Errorf("expected manager error for %s with empty params", method)
				}
			}
		})
	}
}
