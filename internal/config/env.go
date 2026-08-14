package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadEnv loads environment variables from a .env file
// Priority: custom env file > .env in current dir > ~/.gssh/.env > existing env vars
func LoadEnv(customEnvFile string) error {
	envFiles := []string{}

	// If custom env file is specified, use it first
	if customEnvFile != "" {
		envFiles = append(envFiles, customEnvFile)
	}

	// Check current directory .env
	if _, err := os.Stat(".env"); err == nil {
		envFiles = append(envFiles, ".env")
	}

	// Check ~/.gssh/.env
	homeDir, err := os.UserHomeDir()
	if err == nil {
		gsshEnv := filepath.Join(homeDir, ".gssh", ".env")
		if _, err := os.Stat(gsshEnv); err == nil {
			envFiles = append(envFiles, gsshEnv)
		}
	}

	// Load all env files in priority order (custom, cwd, home). seen tracks
	// which keys have already been set during this call so the first
	// (highest-priority) file to touch a key wins, matching the documented
	// priority above — loadEnvFile used to unconditionally overwrite, so the
	// LAST file processed (lowest priority) actually won.
	seen := map[string]bool{}
	for _, envFile := range envFiles {
		if err := loadEnvFile(envFile, seen); err != nil {
			return fmt.Errorf("failed to load env file %s: %w", envFile, err)
		}
	}

	return nil
}

// loadEnvFile loads variables from a specific .env file. seen tracks keys
// already set by a higher-priority file in this LoadEnv call; such keys are
// left untouched so priority order is respected across files.
func loadEnvFile(filePath string, seen map[string]bool) error {
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		// Skip empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Parse KEY=VALUE
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		// Remove quotes if present
		value = strings.Trim(value, "\"'")

		if seen[key] {
			continue
		}
		seen[key] = true
		os.Setenv(key, value)
	}

	return scanner.Err()
}

// GetEnvOrDefault returns environment variable value or default
func GetEnvOrDefault(key, defaultVal string) string {
	if val, exists := os.LookupEnv(key); exists {
		return val
	}
	return defaultVal
}

// GetGsshConfigDir returns the ~/.gssh directory, creating it if needed
func GetGsshConfigDir() (string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("could not get home directory: %w", err)
	}

	gsshDir := filepath.Join(homeDir, ".gssh")
	if err := os.MkdirAll(gsshDir, 0700); err != nil {
		return "", fmt.Errorf("failed to create .gssh directory: %w", err)
	}

	return gsshDir, nil
}
