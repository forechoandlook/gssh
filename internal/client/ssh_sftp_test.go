package client

import (
	"testing"
)

func TestSFTPClientMethods_NoConnection(t *testing.T) {
	c := &SSHClient{}

	defer func() {
		if r := recover(); r == nil {
			t.Errorf("The code did not panic")
		}
	}()

	c.NewSFTPClient()
}

func TestWrite(t *testing.T) {
	pw := &progressWriter{
		total: 100,
	}

	defer func() {
		if r := recover(); r == nil {
			t.Errorf("The code did not panic, but it should since stream is nil")
		}
	}()

	pw.Write([]byte("test"))
}
