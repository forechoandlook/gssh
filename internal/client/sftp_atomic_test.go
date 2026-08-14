package client

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/pkg/sftp"
)

// pipeRWC adapts a pair of io.Pipe halves into a single io.ReadWriteCloser
// suitable for sftp.NewServer/sftp.NewClientPipe, which is how pkg/sftp's
// own test suite exercises the protocol without a real SSH connection.
type pipeRWC struct {
	io.Reader
	io.WriteCloser
}

func (p pipeRWC) Close() error { return p.WriteCloser.Close() }

// newSFTPClientPair starts a real sftp.Server (serving the actual local
// filesystem) wired to an sftp.Client over in-process pipes — no SSH/network
// involved. This is the same technique pkg/sftp's own tests use.
func newSFTPClientPair(t *testing.T) *sftp.Client {
	t.Helper()

	clientReader, serverWriter := io.Pipe()
	serverReader, clientWriter := io.Pipe()

	server, err := sftp.NewServer(pipeRWC{Reader: serverReader, WriteCloser: serverWriter})
	if err != nil {
		t.Fatalf("sftp.NewServer failed: %v", err)
	}
	go server.Serve()

	client, err := sftp.NewClientPipe(clientReader, clientWriter)
	if err != nil {
		t.Fatalf("sftp.NewClientPipe failed: %v", err)
	}
	// t.Cleanup runs LIFO: the server must close (and thus close its pipe
	// write-side) before client.Close() waits on its receive goroutine,
	// otherwise that goroutine blocks forever reading a pipe nobody closes.
	t.Cleanup(func() { client.Close() })
	t.Cleanup(func() { server.Close() })
	return client
}

func TestDownloadFileAtomicSuccess(t *testing.T) {
	sftpClient := newSFTPClientPair(t)
	s := &SFTPClient{Client: sftpClient}

	srcDir := t.TempDir()
	dstDir := t.TempDir()
	remotePath := filepath.Join(srcDir, "source.txt")
	if err := os.WriteFile(remotePath, []byte("new content"), 0644); err != nil {
		t.Fatal(err)
	}
	localPath := filepath.Join(dstDir, "dest.txt")

	written, err := s.downloadFile(remotePath, localPath)
	if err != nil {
		t.Fatalf("downloadFile failed: %v", err)
	}
	if written != int64(len("new content")) {
		t.Fatalf("written = %d, want %d", written, len("new content"))
	}
	got, err := os.ReadFile(localPath)
	if err != nil || string(got) != "new content" {
		t.Fatalf("dest content = %q, %v; want %q", got, err, "new content")
	}

	// No leftover temp files in the destination directory.
	entries, _ := os.ReadDir(dstDir)
	if len(entries) != 1 {
		t.Fatalf("dest dir has %d entries, want 1 (leftover temp file?): %v", len(entries), entries)
	}
}

func TestDownloadFileFailureDoesNotClobberExisting(t *testing.T) {
	sftpClient := newSFTPClientPair(t)
	s := &SFTPClient{Client: sftpClient}

	srcDir := t.TempDir()
	dstDir := t.TempDir()
	// A directory opened as a "file" makes the SFTP server return a read
	// error once we try to read its contents, deterministically failing the
	// copy without needing to tamper with the wire protocol mid-transfer.
	remotePath := filepath.Join(srcDir, "not-a-file")
	if err := os.Mkdir(remotePath, 0755); err != nil {
		t.Fatal(err)
	}

	localPath := filepath.Join(dstDir, "dest.txt")
	if err := os.WriteFile(localPath, []byte("original content"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := s.downloadFile(remotePath, localPath)
	if err == nil {
		t.Fatal("expected downloadFile to fail when the remote path is a directory")
	}

	got, readErr := os.ReadFile(localPath)
	if readErr != nil || string(got) != "original content" {
		t.Fatalf("existing destination was clobbered: content=%q err=%v", got, readErr)
	}

	entries, _ := os.ReadDir(dstDir)
	if len(entries) != 1 {
		t.Fatalf("dest dir has %d entries, want 1 (leftover temp file?): %v", len(entries), entries)
	}
}

func TestUploadFileAtomicSuccess(t *testing.T) {
	sftpClient := newSFTPClientPair(t)
	s := &SFTPClient{Client: sftpClient}

	localDir := t.TempDir()
	remoteDir := t.TempDir()
	localPath := filepath.Join(localDir, "source.txt")
	if err := os.WriteFile(localPath, []byte("upload me"), 0644); err != nil {
		t.Fatal(err)
	}
	remotePath := filepath.Join(remoteDir, "dest.txt")

	written, err := s.uploadFile(localPath, remotePath)
	if err != nil {
		t.Fatalf("uploadFile failed: %v", err)
	}
	if written != int64(len("upload me")) {
		t.Fatalf("written = %d, want %d", written, len("upload me"))
	}
	got, err := os.ReadFile(remotePath)
	if err != nil || string(got) != "upload me" {
		t.Fatalf("remote content = %q, %v; want %q", got, err, "upload me")
	}

	entries, _ := os.ReadDir(remoteDir)
	if len(entries) != 1 {
		t.Fatalf("remote dir has %d entries, want 1 (leftover temp file?): %v", len(entries), entries)
	}
}
