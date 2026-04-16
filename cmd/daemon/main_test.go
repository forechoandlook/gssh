package main

import (
	"testing"
)

func TestDaemonBuilds(t *testing.T) {
	// daemon/main.go wires together the session manager and RPC handler,
	// which are tested in their own packages.
	// This test verifies the package compiles correctly.
	if testing.Short() {
		t.Skip("skipping build sanity check in short mode")
	}
}
