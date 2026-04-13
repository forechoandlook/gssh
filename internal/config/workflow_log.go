package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// WorkflowLog represents a workflow execution log
type WorkflowLog struct {
	WorkflowName string
	SessionID    string
	StartTime    time.Time
	EndTime      time.Time
	Status       string // "running", "success", "failed"
	Steps        []*StepLog
	filePath     string
}

// StepLog represents a single step execution log
type StepLog struct {
	Number   int
	Name     string
	Command  string
	StartTime time.Time
	EndTime   time.Time
	ExitCode int
	Stdout   string
	Stderr   string
	Status   string // "pending", "running", "success", "failed"
}

// NewWorkflowLog creates a new workflow log
func NewWorkflowLog(workflowName, sessionID string) (*WorkflowLog, error) {
	gsshDir, err := GetGsshConfigDir()
	if err != nil {
		return nil, err
	}

	logsDir := filepath.Join(gsshDir, "logs")
	if err := os.MkdirAll(logsDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create logs directory: %w", err)
	}

	// Create log file with timestamp
	timestamp := time.Now().Format("2006-01-02_15-04-05")
	fileName := fmt.Sprintf("%s_%s.log", workflowName, timestamp)
	filePath := filepath.Join(logsDir, fileName)

	wl := &WorkflowLog{
		WorkflowName: workflowName,
		SessionID:    sessionID,
		StartTime:    time.Now(),
		Status:       "running",
		filePath:     filePath,
		Steps:        make([]*StepLog, 0),
	}

	// Write header
	wl.writeToFile(fmt.Sprintf("=== Workflow: %s ===\n", workflowName))
	wl.writeToFile(fmt.Sprintf("Session: %s\n", sessionID))
	wl.writeToFile(fmt.Sprintf("Started: %s\n\n", wl.StartTime.Format(time.RFC3339)))

	return wl, nil
}

// AddStepLog adds a step to the log
func (wl *WorkflowLog) AddStepLog(number int, name, command string) *StepLog {
	stepLog := &StepLog{
		Number:    number,
		Name:      name,
		Command:   command,
		StartTime: time.Now(),
		Status:    "pending",
	}
	wl.Steps = append(wl.Steps, stepLog)
	return stepLog
}

// CompleteStep marks a step as complete
func (wl *WorkflowLog) CompleteStep(stepLog *StepLog, exitCode int, stdout, stderr string) {
	stepLog.EndTime = time.Now()
	stepLog.ExitCode = exitCode
	stepLog.Stdout = stdout
	stepLog.Stderr = stderr

	if exitCode == 0 {
		stepLog.Status = "success"
	} else {
		stepLog.Status = "failed"
	}

	// Write to log file
	duration := stepLog.EndTime.Sub(stepLog.StartTime).Seconds()
	wl.writeToFile(fmt.Sprintf("\n[Step %d/%d] %s (%0.2fs)\n", stepLog.Number, len(wl.Steps), stepLog.Name, duration))
	wl.writeToFile(fmt.Sprintf("Status: %s\n", stepLog.Status))
	if exitCode != 0 {
		wl.writeToFile(fmt.Sprintf("Exit Code: %d\n", exitCode))
	}

	if stdout != "" {
		wl.writeToFile(fmt.Sprintf("\n--- STDOUT ---\n%s\n", stdout))
	}
	if stderr != "" {
		wl.writeToFile(fmt.Sprintf("\n--- STDERR ---\n%s\n", stderr))
	}
}

// Finalize marks the workflow as complete
func (wl *WorkflowLog) Finalize(success bool) {
	wl.EndTime = time.Now()

	if success {
		wl.Status = "success"
	} else {
		wl.Status = "failed"
	}

	// Write summary
	duration := wl.EndTime.Sub(wl.StartTime).Seconds()
	wl.writeToFile(fmt.Sprintf("\n=== Summary ===\n"))
	wl.writeToFile(fmt.Sprintf("Status: %s\n", strings.ToUpper(wl.Status)))
	wl.writeToFile(fmt.Sprintf("Duration: %0.2fs\n", duration))

	successCount := 0
	failCount := 0
	for _, s := range wl.Steps {
		if s.Status == "success" {
			successCount++
		} else if s.Status == "failed" {
			failCount++
		}
	}

	wl.writeToFile(fmt.Sprintf("Steps: %d successful, %d failed\n", successCount, failCount))
	wl.writeToFile(fmt.Sprintf("Ended: %s\n", wl.EndTime.Format(time.RFC3339)))
}

// writeToFile appends content to the log file
func (wl *WorkflowLog) writeToFile(content string) error {
	f, err := os.OpenFile(wl.filePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()

	_, err = f.WriteString(content)
	return err
}

// GetLogPath returns the path to the log file
func (wl *WorkflowLog) GetLogPath() string {
	return wl.filePath
}

// LogManager manages workflow logs
type LogManager struct {
	logsDir string
}

// NewLogManager creates a new log manager
func NewLogManager() (*LogManager, error) {
	gsshDir, err := GetGsshConfigDir()
	if err != nil {
		return nil, err
	}

	logsDir := filepath.Join(gsshDir, "logs")
	if err := os.MkdirAll(logsDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create logs directory: %w", err)
	}

	return &LogManager{logsDir: logsDir}, nil
}

// GetLogsForWorkflow returns all log files for a workflow
func (lm *LogManager) GetLogsForWorkflow(workflowName string) ([]string, error) {
	entries, err := os.ReadDir(lm.logsDir)
	if err != nil {
		return nil, err
	}

	var logs []string
	prefix := workflowName + "_"

	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), prefix) && strings.HasSuffix(entry.Name(), ".log") {
			logs = append(logs, entry.Name())
		}
	}

	return logs, nil
}

// ReadLog reads a log file
func (lm *LogManager) ReadLog(logFile string) (string, error) {
	logPath := filepath.Join(lm.logsDir, logFile)
	data, err := os.ReadFile(logPath)
	if err != nil {
		return "", fmt.Errorf("failed to read log: %w", err)
	}
	return string(data), nil
}

// GetLatestLog returns the latest log file for a workflow
func (lm *LogManager) GetLatestLog(workflowName string) (string, error) {
	logs, err := lm.GetLogsForWorkflow(workflowName)
	if err != nil {
		return "", err
	}

	if len(logs) == 0 {
		return "", fmt.Errorf("no logs found for workflow %q", workflowName)
	}

	// Logs are sorted by filename (timestamp), so the last one is the latest
	return logs[len(logs)-1], nil
}
