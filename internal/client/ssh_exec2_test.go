package client

import (
	"testing"
)

func TestExecCancel(t *testing.T) {
	overrideHomeDir(t)
	c := &SSHClient{}

	defer func() {
		if r := recover(); r == nil {
			t.Errorf("expected panic on unconnected client Exec")
		}
	}()

	c.Exec("ls")
}

func TestLocalForwardUnconnected(t *testing.T) {
	overrideHomeDir(t)
	c := &SSHClient{}

	defer func() {
		if r := recover(); r == nil {
			t.Errorf("expected panic on unconnected client LocalForward")
		}
	}()

	c.LocalForward(8080, 80)
}
