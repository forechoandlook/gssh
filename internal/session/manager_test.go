package session

import (
	"testing"
)

func TestNewManager(t *testing.T) {
	manager := NewManager()
	if manager == nil {
		t.Error("NewManager returned nil")
	}
	if manager.sessions == nil {
		t.Error("sessions map is nil")
	}
	if manager.forwards == nil {
		t.Error("forwards map is nil")
	}
}

func TestManagerList(t *testing.T) {
	manager := NewManager()
	sessions := manager.List()
	if len(sessions) != 0 {
		t.Errorf("expected 0 sessions, got %d", len(sessions))
	}
}

func TestManagerUse(t *testing.T) {
	manager := NewManager()

	// Test using non-existent session
	err := manager.Use("non-existent")
	if err == nil {
		t.Error("expected error for non-existent session")
	}
}

func TestManagerGetDefaultID(t *testing.T) {
	manager := NewManager()
	id := manager.GetDefaultID()
	if id != "" {
		t.Errorf("expected empty default ID, got %s", id)
	}
}

func TestManagerListForwards(t *testing.T) {
	manager := NewManager()
	forwards := manager.ListForwards()
	if len(forwards) != 0 {
		t.Errorf("expected 0 forwards, got %d", len(forwards))
	}
}
