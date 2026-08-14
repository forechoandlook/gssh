package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractPair(t *testing.T) {
	archive := makeArchive(t, map[string]string{"gssh": "client", "gssh-daemon": "daemon"})
	dir := t.TempDir()
	if err := extractPair(bytes.NewReader(archive), dir); err != nil {
		t.Fatalf("extractPair returned error: %v", err)
	}
	for name, want := range map[string]string{"gssh": "client", "gssh-daemon": "daemon"} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
}

func TestExtractPairRejectsUnexpectedFile(t *testing.T) {
	archive := makeArchive(t, map[string]string{"gssh": "client", "gssh-daemon": "daemon", "extra": "no"})
	if err := extractPair(bytes.NewReader(archive), t.TempDir()); err == nil {
		t.Fatal("extractPair accepted an unexpected archive member")
	}
}

func makeArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}
