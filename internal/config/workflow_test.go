package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkflowManager(t *testing.T) {
	tempDir := t.TempDir()
	originalHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", originalHome)

	wm, err := NewWorkflowManager()
	if err != nil {
		t.Fatalf("NewWorkflowManager failed: %v", err)
	}

	wf := &Workflow{
		Steps: []WorkflowStep{{Name: "step1", Exec: "echo 1"}},
	}

	// Test SaveWorkflow
	err = wm.SaveWorkflow("test_wf", wf)
	if err != nil {
		t.Fatalf("SaveWorkflow failed: %v", err)
	}

	// Test LoadWorkflow
	loadedWf, err := wm.LoadWorkflow("test_wf")
	if err != nil {
		t.Fatalf("LoadWorkflow failed: %v", err)
	}
	if loadedWf.Name != "test_wf" {
		t.Errorf("expected 'test_wf', got %s", loadedWf.Name)
	}
	if len(loadedWf.Steps) != 1 || loadedWf.Steps[0].Name != "step1" {
		t.Errorf("expected step1, got %v", loadedWf.Steps)
	}

	// Test GetWorkflowPath
	expectedPath := filepath.Join(tempDir, ".gssh", "workflows", "test_wf.yaml")
	path := wm.GetWorkflowPath("test_wf")
	if path != expectedPath {
		t.Errorf("expected %s, got %s", expectedPath, path)
	}

	// Test ListWorkflows
	workflows, err := wm.ListWorkflows()
	if err != nil {
		t.Fatalf("ListWorkflows failed: %v", err)
	}
	if len(workflows) != 1 || workflows[0] != "test_wf" {
		t.Errorf("expected ['test_wf'], got %v", workflows)
	}

	// Test DeleteWorkflow
	err = wm.DeleteWorkflow("test_wf")
	if err != nil {
		t.Fatalf("DeleteWorkflow failed: %v", err)
	}

	_, err = wm.LoadWorkflow("test_wf")
	if err == nil {
		t.Errorf("expected error getting deleted workflow")
	}
}
