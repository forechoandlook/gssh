package rpc

import (
	"encoding/json"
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
