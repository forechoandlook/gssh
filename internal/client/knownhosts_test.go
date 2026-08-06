package client

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func generateECDSAHostKey(t *testing.T) ssh.Signer {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ECDSA key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatalf("create ECDSA signer: %v", err)
	}
	return signer
}

func writeKnownHost(t *testing.T, knownHostsPath, hostname string, key ssh.PublicKey) {
	t.Helper()
	line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
	if err := os.WriteFile(knownHostsPath, []byte(line+"\n"), 0600); err != nil {
		t.Fatalf("write known_hosts: %v", err)
	}
}

func TestKnownHostsCallbackAddsNewHostKeyAlgorithm(t *testing.T) {
	knownHostsPath := filepath.Join(t.TempDir(), "known_hosts")
	hostname := "example.test:2222"
	remote := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2222}

	rsaSigner, err := generatePrivateKey()
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	ecdsaSigner := generateECDSAHostKey(t)
	writeKnownHost(t, knownHostsPath, hostname, rsaSigner.PublicKey())

	callback, err := knownhosts.New(knownHostsPath)
	if err != nil {
		t.Fatalf("create known_hosts callback: %v", err)
	}
	if err := knownHostsCallback(knownHostsPath, callback)(hostname, remote, ecdsaSigner.PublicKey()); err != nil {
		t.Fatalf("new ECDSA key for an RSA-known host was rejected: %v", err)
	}

	callback, err = knownhosts.New(knownHostsPath)
	if err != nil {
		t.Fatalf("reload known_hosts callback: %v", err)
	}
	if err := callback(hostname, remote, ecdsaSigner.PublicKey()); err != nil {
		t.Fatalf("added ECDSA key was not persisted: %v", err)
	}
}

func TestKnownHostsCallbackRejectsChangedKeyForSameAlgorithm(t *testing.T) {
	knownHostsPath := filepath.Join(t.TempDir(), "known_hosts")
	hostname := "example.test:2222"
	remote := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2222}

	knownSigner := generateECDSAHostKey(t)
	changedSigner := generateECDSAHostKey(t)
	writeKnownHost(t, knownHostsPath, hostname, knownSigner.PublicKey())

	callback, err := knownhosts.New(knownHostsPath)
	if err != nil {
		t.Fatalf("create known_hosts callback: %v", err)
	}
	err = knownHostsCallback(knownHostsPath, callback)(hostname, remote, changedSigner.PublicKey())
	if err == nil {
		t.Fatal("changed ECDSA key was accepted")
	}
	if _, ok := err.(*knownhosts.KeyError); !ok {
		t.Fatalf("changed ECDSA key returned %T, want *knownhosts.KeyError", err)
	}
}
