package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"gssh/internal/protocol"
)

func TestIsIPAddress(t *testing.T) {
	tests := []struct {
		in       string
		expected bool
	}{
		{"192.168.1.1", true},
		{"10.0.0.1", true},
		{"localhost", false},
		{"example.com", false},
		{"2001:db8::1", true},
		{"invalid_ip", false},
	}

	for _, tc := range tests {
		result := isIPAddress(tc.in)
		if result != tc.expected {
			t.Errorf("isIPAddress(%q) expected %v, got %v", tc.in, tc.expected, result)
		}
	}
}

func TestParseJumpHost(t *testing.T) {
	tests := []struct {
		in           string
		expectedUser string
		expectedHost string
		expectedPort int
	}{
		{"user@host:2222", "user", "host", 2222},
		{"host:2222", "defaultUser", "host", 2222},
		{"user@host", "user", "host", 22},
		{"host", "defaultUser", "host", 22},
	}

	for _, tc := range tests {
		jh, err := parseJumpHost(tc.in, "defaultUser", "pass", "key")
		if err != nil {
			t.Fatalf("unexpected error parsing jump host %q: %v", tc.in, err)
		}

		if jh.User != tc.expectedUser || jh.Host != tc.expectedHost || jh.Port != tc.expectedPort {
			t.Errorf("parseJumpHost(%q) expected (%q, %q, %d), got (%q, %q, %d)",
				tc.in, tc.expectedUser, tc.expectedHost, tc.expectedPort, jh.User, jh.Host, jh.Port)
		}
		if jh.Password != "pass" || jh.KeyPath != "key" {
			t.Errorf("expected pass and key to be passed through")
		}
	}

	// Test empty jump string
	jh, err := parseJumpHost("", "user", "pass", "key")
	if err != nil {
		t.Fatalf("unexpected error for empty string")
	}
	if jh != nil {
		t.Errorf("expected nil result for empty string")
	}
}

func TestGenerateFeedbackID(t *testing.T) {
	id := generateFeedbackID()
	if id == "" {
		t.Errorf("expected non-empty ID")
	}
}

func TestBuildFeedbackEntry(t *testing.T) {
	entry := buildFeedbackEntry("my text", "test issue", "gssh cmd", "v1.0.0")

	if entry.Type != "test issue" {
		t.Errorf("expected test issue, got %s", entry.Type)
	}
	if entry.Description != "my text" {
		t.Errorf("expected my text, got %s", entry.Description)
	}
	if entry.ID == "" {
		t.Errorf("expected non-empty ID")
	}
}

func TestSendRequest(t *testing.T) {
	// Create a dummy tcp server to mock the daemon
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}
	defer ln.Close()

	daemonAddr := ln.Addr().String()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		// Read request
		buf := make([]byte, 1024)
		_, err = conn.Read(buf)
		if err != nil {
			return
		}

		// Write mock response
		resp := protocol.Response{
			JSONRPC: "2.0",
			Result:  map[string]string{"status": "ok"},
			ID:      1,
		}
		respData, _ := json.Marshal(resp)
		conn.Write(respData)
		conn.Write([]byte("\n"))
	}()

	// Send request
	respData, err := sendRequest(daemonAddr, "test_method", nil)
	if err != nil {
		t.Fatalf("sendRequest failed: %v", err)
	}

	if len(respData) == 0 {
		t.Errorf("expected valid response bytes, got empty")
	}
}

func TestAppendFeedback(t *testing.T) {
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	gsshDir := filepath.Join(tempDir, ".gssh")
	os.MkdirAll(gsshDir, 0700)

	entry := buildFeedbackEntry("test", "bug", "cmd", "v1.0")
	err := appendFeedback(entry)
	if err != nil {
		t.Fatalf("appendFeedback failed: %v", err)
	}

	fileContent, err := os.ReadFile(filepath.Join(gsshDir, "feedback.jsonl"))
	if err != nil {
		t.Fatalf("failed to read feedback file: %v", err)
	}

	if !strings.Contains(string(fileContent), "bug") {
		t.Errorf("feedback file does not contain expected entry")
	}
}
