package client

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SSHConfig represents parsed SSH configuration for a host
type SSHConfig struct {
	Host         string
	Hostname     string
	User         string
	Port         int
	IdentityFile string
	StrictHostKeyChecking string
}

// ParseSSHConfig reads and parses ~/.ssh/config for a given host alias
func ParseSSHConfig(hostAlias string) (*SSHConfig, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("could not get home directory: %w", err)
	}

	configPath := filepath.Join(homeDir, ".ssh", "config")
	file, err := os.Open(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("SSH config not found at %s", configPath)
		}
		return nil, fmt.Errorf("failed to open SSH config: %w", err)
	}
	defer file.Close()

	config := &SSHConfig{
		Host: hostAlias,
		Hostname: hostAlias,
		User: "root",
		Port: 22,
	}

	scanner := bufio.NewScanner(file)
	inTargetHost := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		// Skip empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}

		key := strings.ToLower(parts[0])
		value := strings.Join(parts[1:], " ")

		// Handle Host directive
		if key == "host" {
			// Check if this is exactly our target host (not wildcards like *)
			if !inTargetHost && matchesHostPattern(value, hostAlias) && value != "*" {
				inTargetHost = true
			} else if inTargetHost && value != "*" {
				// We were in target host and found another specific host, so we're done
				break
			}
			continue
		}

		// Only parse config values if we're in the target host section
		if !inTargetHost {
			continue
		}

		switch key {
		case "hostname":
			config.Hostname = value
		case "user":
			config.User = value
		case "port":
			if p, err := parsePort(value); err == nil {
				config.Port = p
			}
		case "identityfile":
			// Expand ~ to home directory
			if strings.HasPrefix(value, "~") {
				value = filepath.Join(homeDir, value[1:])
			}
			config.IdentityFile = value
		case "stricthostkeychecking":
			config.StrictHostKeyChecking = value
		}
	}

	if !inTargetHost {
		return nil, fmt.Errorf("host %q not found in SSH config", hostAlias)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("error reading SSH config: %w", err)
	}

	return config, nil
}

// matchesHostPattern checks if a pattern from SSH config matches the given host
// Supports wildcards * (matches any characters) and ? (matches single character)
func matchesHostPattern(pattern, host string) bool {
	pattern = strings.ToLower(pattern)
	host = strings.ToLower(host)

	if pattern == host {
		return true
	}

	// Simple wildcard matching
	if strings.HasPrefix(pattern, "*.") {
		// Pattern like "*.example.com" should match "dev.example.com"
		suffix := pattern[1:] // Remove the *
		return strings.HasSuffix(host, suffix)
	}

	if strings.HasSuffix(pattern, "*") {
		// Pattern like "prod*" should match "production"
		prefix := pattern[:len(pattern)-1]
		return strings.HasPrefix(host, prefix)
	}

	return false
}

// parsePort parses a port number from string
func parsePort(portStr string) (int, error) {
	var port int
	_, err := fmt.Sscanf(portStr, "%d", &port)
	return port, err
}
