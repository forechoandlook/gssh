package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEnvFile(t *testing.T) {
	// Create a temporary directory
	tempDir := t.TempDir()
	envFilePath := filepath.Join(tempDir, ".env")

	// Create a mock .env file
	content := []byte("TEST_KEY=test_value\n# Comment\n\nTEST_KEY2=\"test_value2\"\n")
	if err := os.WriteFile(envFilePath, content, 0644); err != nil {
		t.Fatalf("failed to write test env file: %v", err)
	}

	if err := loadEnvFile(envFilePath, map[string]bool{}); err != nil {
		t.Fatalf("loadEnvFile failed: %v", err)
	}

	if val := os.Getenv("TEST_KEY"); val != "test_value" {
		t.Errorf("expected test_value, got %s", val)
	}

	if val := os.Getenv("TEST_KEY2"); val != "test_value2" {
		t.Errorf("expected test_value2, got %s", val)
	}
}

func TestGetEnvOrDefault(t *testing.T) {
	os.Setenv("GET_ENV_TEST", "exists")

	if val := GetEnvOrDefault("GET_ENV_TEST", "default"); val != "exists" {
		t.Errorf("expected 'exists', got %s", val)
	}

	if val := GetEnvOrDefault("GET_ENV_TEST_NOT_EXISTS", "default"); val != "default" {
		t.Errorf("expected 'default', got %s", val)
	}
}

func TestGetGsshConfigDir(t *testing.T) {
	// Temporarily overwrite HOME to a temp dir
	originalHome := os.Getenv("HOME")
	tempHome := t.TempDir()
	os.Setenv("HOME", tempHome)
	defer os.Setenv("HOME", originalHome)

	dir, err := GetGsshConfigDir()
	if err != nil {
		t.Fatalf("GetGsshConfigDir failed: %v", err)
	}

	expectedDir := filepath.Join(tempHome, ".gssh")
	if dir != expectedDir {
		t.Errorf("expected %s, got %s", expectedDir, dir)
	}

	// Verify directory exists
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Errorf("directory %s was not created", dir)
	}
}

func TestLoadEnv(t *testing.T) {
	// Temporarily overwrite HOME to a temp dir
	originalHome := os.Getenv("HOME")
	tempHome := t.TempDir()
	os.Setenv("HOME", tempHome)
	defer os.Setenv("HOME", originalHome)

	// Temporarily change working directory to temp dir for local .env testing
	originalWD, _ := os.Getwd()
	os.Chdir(tempHome)
	defer os.Chdir(originalWD)

	// Create local .env
	localEnvPath := filepath.Join(tempHome, ".env")
	os.WriteFile(localEnvPath, []byte("LOCAL_ENV=local\nOVERRIDE=local\n"), 0644)

	// Create custom .env
	customEnvPath := filepath.Join(tempHome, "custom.env")
	os.WriteFile(customEnvPath, []byte("CUSTOM_ENV=custom\nOVERRIDE=custom\n"), 0644)

	// Create ~/.gssh/.env
	gsshDir := filepath.Join(tempHome, ".gssh")
	os.MkdirAll(gsshDir, 0700)
	gsshEnvPath := filepath.Join(gsshDir, ".env")
	os.WriteFile(gsshEnvPath, []byte("GSSH_ENV=gssh\nOVERRIDE=gssh\n"), 0644)

	if err := LoadEnv(customEnvPath); err != nil {
		t.Fatalf("LoadEnv failed: %v", err)
	}

	if val := os.Getenv("LOCAL_ENV"); val != "local" {
		t.Errorf("expected 'local', got '%s'", val)
	}

	if val := os.Getenv("CUSTOM_ENV"); val != "custom" {
		t.Errorf("expected 'custom', got '%s'", val)
	}

	if val := os.Getenv("GSSH_ENV"); val != "gssh" {
		t.Errorf("expected 'gssh', got '%s'", val)
	}

	// Documented precedence (LoadEnv's doc comment and the skill docs):
	// custom env file > cwd .env > ~/.gssh/.env. First file to set a key
	// wins; custom.env is processed first, so it should win here.
	if val := os.Getenv("OVERRIDE"); val != "custom" {
		t.Errorf("expected 'custom' for overridden value (custom env file has highest priority), got '%s'", val)
	}
}
