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

// SaveAlias saves a session alias. Each `gssh` invocation is a separate
// process, so this locks sessions.json, reloads it to pick up any change
// written by a concurrent process since this SessionManager last read it,
// applies this one mutation, and saves — instead of blindly overwriting the
// whole file with a possibly-stale in-memory snapshot.
func (sm *SessionManager) SaveAlias(alias, sessionID, host, user string) error {
	unlock, err := lockFile(sm.lockPath())
	if err != nil {
		return fmt.Errorf("failed to lock sessions file: %w", err)
	}
	defer unlock()

	if err := sm.reload(); err != nil {
		return fmt.Errorf("failed to reload sessions: %w", err)
	}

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

// DeleteAlias removes a session alias. See SaveAlias for why this
// locks+reloads instead of just mutating the in-memory snapshot.
func (sm *SessionManager) DeleteAlias(alias string) error {
	unlock, err := lockFile(sm.lockPath())
	if err != nil {
		return fmt.Errorf("failed to lock sessions file: %w", err)
	}
	defer unlock()

	if err := sm.reload(); err != nil {
		return fmt.Errorf("failed to reload sessions: %w", err)
	}

	if _, ok := sm.aliases[alias]; !ok {
		return fmt.Errorf("session alias %q not found", alias)
	}

	delete(sm.aliases, alias)
	return sm.save()
}

// lockPath returns the path of the lock file guarding sessions.json.
func (sm *SessionManager) lockPath() string {
	return sm.filePath + ".lock"
}

// reload re-reads sessions.json from disk if it exists, replacing the
// in-memory alias set. A missing file just means nothing has been saved yet
// — not an error, matching NewSessionManager's own handling.
func (sm *SessionManager) reload() error {
	if _, err := os.Stat(sm.filePath); err != nil {
		return nil
	}
	return sm.load()
}

// load reads aliases from disk, replacing whatever was previously in memory
// (so an alias deleted by a concurrent process doesn't linger).
func (sm *SessionManager) load() error {
	data, err := os.ReadFile(sm.filePath)
	if err != nil {
		return err
	}

	var aliases []*SessionAlias
	if err := json.Unmarshal(data, &aliases); err != nil {
		return err
	}

	sm.aliases = make(map[string]*SessionAlias, len(aliases))
	for _, sa := range aliases {
		sm.aliases[sa.Alias] = sa
	}

	return nil
}

// save writes aliases to disk atomically (temp file + rename) so a crash or
// concurrent read never observes a partially-written file.
func (sm *SessionManager) save() error {
	aliases := make([]*SessionAlias, 0, len(sm.aliases))
	for _, sa := range sm.aliases {
		aliases = append(aliases, sa)
	}

	data, err := json.MarshalIndent(aliases, "", "  ")
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(sm.filePath), ".sessions-*.json")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()

	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil || closeErr != nil {
		os.Remove(tmpPath)
		if writeErr != nil {
			return writeErr
		}
		return closeErr
	}
	if err := os.Chmod(tmpPath, 0600); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, sm.filePath); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}
