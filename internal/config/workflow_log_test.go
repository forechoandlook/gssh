package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkflowLogManager(t *testing.T) {
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	lm, err := NewLogManager()
	if err != nil {
		t.Fatalf("NewLogManager failed: %v", err)
	}

	// Create and finalize a log
	wl, err := NewWorkflowLog("test_wf", "host1")
	if err != nil {
		t.Fatalf("NewWorkflowLog failed: %v", err)
	}

	step1 := wl.AddStepLog(1, "step1", "echo 1")
	wl.CompleteStep(step1, 0, "log output\n", "")

	wl.Finalize(true)

	// GetLogsForWorkflow
	logs, err := lm.GetLogsForWorkflow("test_wf")
	if err != nil {
		t.Fatalf("GetLogsForWorkflow failed: %v", err)
	}
	if len(logs) != 1 {
		t.Fatalf("expected 1 log, got %d", len(logs))
	}

	// GetLatestLog
	logPath, err := lm.GetLatestLog("test_wf")
	if err != nil {
		t.Fatalf("GetLatestLog failed: %v", err)
	}
	if logPath == "" {
		t.Errorf("expected non-empty logPath")
	}

	// ReadLog
	content, err := lm.ReadLog(filepath.Base(logPath))
	if err != nil {
		t.Fatalf("ReadLog failed: %v", err)
	}
	if content == "" {
		t.Errorf("expected non-empty log content")
	}

	// Test error for no logs
	_, err = lm.GetLatestLog("non_existent_wf")
	if err == nil {
		t.Errorf("expected error getting latest log for non-existent workflow")
	}
}

func TestWorkflowLog(t *testing.T) {
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	wl, err := NewWorkflowLog("test_wf2", "host2")
	if err != nil {
		t.Fatalf("NewWorkflowLog failed: %v", err)
	}

	step1 := wl.AddStepLog(1, "step1", "cmd1")

	if wl.Steps[0].Name != "step1" || wl.Steps[0].Command != "cmd1" {
		t.Errorf("step not added correctly: %v", wl.Steps)
	}

	wl.CompleteStep(step1, 1, "output", "err")
	if wl.Steps[0].ExitCode != 1 || wl.Steps[0].Stdout != "output" || wl.Steps[0].Stderr != "err" || wl.Steps[0].Status != "failed" {
		t.Errorf("step not completed correctly: %v", wl.Steps)
	}

	// Create another step
	step2 := wl.AddStepLog(2, "step2", "cmd2")

	if wl.Steps[1].Name != "step2" || wl.Steps[1].Command != "cmd2" {
		t.Errorf("step not added correctly: %v", wl.Steps)
	}

	wl.CompleteStep(step2, 0, "output2", "")
	if wl.Steps[1].ExitCode != 0 || wl.Steps[1].Status != "success" {
		t.Errorf("step not completed correctly: %v", wl.Steps)
	}

	wl.Finalize(false)

	if wl.Status != "failed" {
		t.Errorf("expected failed status, got %s", wl.Status)
	}

	// Check log path
	logPath := wl.GetLogPath()
	if logPath == "" {
		t.Errorf("expected non-empty log path")
	}
}
