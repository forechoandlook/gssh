package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// SessionAlias stores information about a saved session
type SessionAlias struct {
	Alias     string    `json:"alias"`
	SessionID string    `json:"session_id"`
	Host      string    `json:"host"`
	User      string    `json:"user"`
	SavedAt   time.Time `json:"saved_at"`
}

// SessionManager manages saved session aliases
type SessionManager struct {
	filePath string
	aliases  map[string]*SessionAlias
}

// NewSessionManager creates a new session manager
func NewSessionManager() (*SessionManager, error) {
	gsshDir, err := GetGsshConfigDir()
	if err != nil {
		return nil, err
	}

	filePath := filepath.Join(gsshDir, "sessions.json")

	sm := &SessionManager{
		filePath: filePath,
		aliases:  make(map[string]*SessionAlias),
	}

	// Load existing aliases
	if _, err := os.Stat(filePath); err == nil {
		if err := sm.load(); err != nil {
			return nil, fmt.Errorf("failed to load sessions: %w", err)
		}
	}

	return sm, nil
}

// SaveAlias saves a session alias
func (sm *SessionManager) SaveAlias(alias, sessionID, host, user string) error {
	sm.aliases[alias] = &SessionAlias{
		Alias:     alias,
		SessionID: sessionID,
		Host:      host,
		User:      user,
		SavedAt:   time.Now(),
	}

	return sm.save()
}

// GetAlias retrieves a session alias
func (sm *SessionManager) GetAlias(alias string) (*SessionAlias, error) {
	sa, ok := sm.aliases[alias]
	if !ok {
		return nil, fmt.Errorf("session alias %q not found", alias)
	}
	return sa, nil
}

// GetSessionID returns session ID for an alias (or returns input if not an alias)
func (sm *SessionManager) GetSessionID(idOrAlias string) string {
	if sa, ok := sm.aliases[idOrAlias]; ok {
		return sa.SessionID
	}
	return idOrAlias
}

// ListAliases returns all saved aliases
func (sm *SessionManager) ListAliases() []*SessionAlias {
	result := make([]*SessionAlias, 0, len(sm.aliases))
	for _, sa := range sm.aliases {
		result = append(result, sa)
	}
	return result
}

// DeleteAlias removes a session alias
func (sm *SessionManager) DeleteAlias(alias string) error {
	if _, ok := sm.aliases[alias]; !ok {
		return fmt.Errorf("session alias %q not found", alias)
	}

	delete(sm.aliases, alias)
	return sm.save()
}

// load reads aliases from disk
func (sm *SessionManager) load() error {
	data, err := os.ReadFile(sm.filePath)
	if err != nil {
		return err
	}

	var aliases []*SessionAlias
	if err := json.Unmarshal(data, &aliases); err != nil {
		return err
	}

	for _, sa := range aliases {
		sm.aliases[sa.Alias] = sa
	}

	return nil
}

// save writes aliases to disk
func (sm *SessionManager) save() error {
	aliases := make([]*SessionAlias, 0, len(sm.aliases))
	for _, sa := range sm.aliases {
		aliases = append(aliases, sa)
	}

	data, err := json.MarshalIndent(aliases, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(sm.filePath, data, 0600)
}
