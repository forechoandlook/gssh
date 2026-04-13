package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// WorkflowStep represents a single step in a workflow
type WorkflowStep struct {
	Name    string `yaml:"name"`
	Exec    string `yaml:"exec"`    // Command to execute
	Env     string `yaml:"env"`     // Optional env file
	Timeout int    `yaml:"timeout"` // Timeout in seconds
}

// Workflow represents a complete workflow
type Workflow struct {
	Name  string          `yaml:"name"`
	Steps []WorkflowStep  `yaml:"steps"`
	Env   string          `yaml:"env"` // Default env file for all steps
}

// WorkflowManager manages workflow files
type WorkflowManager struct {
	workflowDir string
}

// NewWorkflowManager creates a new workflow manager
func NewWorkflowManager() (*WorkflowManager, error) {
	gsshDir, err := GetGsshConfigDir()
	if err != nil {
		return nil, err
	}

	workflowDir := filepath.Join(gsshDir, "workflows")
	if err := os.MkdirAll(workflowDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create workflows directory: %w", err)
	}

	return &WorkflowManager{workflowDir: workflowDir}, nil
}

// SaveWorkflow saves a workflow to disk
func (wm *WorkflowManager) SaveWorkflow(name string, workflow *Workflow) error {
	workflow.Name = name

	data, err := yaml.Marshal(workflow)
	if err != nil {
		return fmt.Errorf("failed to marshal workflow: %w", err)
	}

	filePath := filepath.Join(wm.workflowDir, name+".yaml")
	if err := os.WriteFile(filePath, data, 0600); err != nil {
		return fmt.Errorf("failed to save workflow: %w", err)
	}

	return nil
}

// LoadWorkflow loads a workflow from disk
func (wm *WorkflowManager) LoadWorkflow(name string) (*Workflow, error) {
	filePath := filepath.Join(wm.workflowDir, name+".yaml")

	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read workflow: %w", err)
	}

	var workflow Workflow
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		return nil, fmt.Errorf("failed to parse workflow: %w", err)
	}

	workflow.Name = name
	return &workflow, nil
}

// ListWorkflows returns all available workflows
func (wm *WorkflowManager) ListWorkflows() ([]string, error) {
	entries, err := os.ReadDir(wm.workflowDir)
	if err != nil {
		return nil, err
	}

	var workflows []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".yaml") {
			name := strings.TrimSuffix(entry.Name(), ".yaml")
			workflows = append(workflows, name)
		}
	}

	return workflows, nil
}

// DeleteWorkflow removes a workflow
func (wm *WorkflowManager) DeleteWorkflow(name string) error {
	filePath := filepath.Join(wm.workflowDir, name+".yaml")
	if err := os.Remove(filePath); err != nil {
		return fmt.Errorf("failed to delete workflow: %w", err)
	}
	return nil
}

// GetWorkflowPath returns the path to a workflow file
func (wm *WorkflowManager) GetWorkflowPath(name string) string {
	return filepath.Join(wm.workflowDir, name+".yaml")
}
