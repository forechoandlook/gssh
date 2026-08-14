package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// newReleaseServer serves a fake GitHub "latest release" API response plus
// the archive/checksums assets it references, all from one httptest server.
func newReleaseServer(t *testing.T, archive []byte, sumsBody string, includeSums bool) *httptest.Server {
	t.Helper()
	archiveName := fmt.Sprintf("gssh-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)

	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/release", func(w http.ResponseWriter, r *http.Request) {
		type assetJSON struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		}
		assets := []assetJSON{
			{Name: archiveName, BrowserDownloadURL: srv.URL + "/archive"},
		}
		if includeSums {
			assets = append(assets, assetJSON{Name: sha256sumsAssetName, BrowserDownloadURL: srv.URL + "/sums"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v9.9.9",
			"assets":   assets,
		})
	})
	mux.HandleFunc("/archive", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	})
	mux.HandleFunc("/sums", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, sumsBody)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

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

func TestCheckAndUpdateInstallsOnMatchingChecksum(t *testing.T) {
	archive := makeArchive(t, map[string]string{"gssh": "client-v2", "gssh-daemon": "daemon-v2"})
	archiveName := fmt.Sprintf("gssh-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	sums := fmt.Sprintf("%s  %s\n", sha256Hex(archive), archiveName)
	srv := newReleaseServer(t, archive, sums, true)

	dir := t.TempDir()
	exePath := filepath.Join(dir, "gssh-daemon")
	for _, name := range []string{"gssh", "gssh-daemon"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old"), 0755); err != nil {
			t.Fatal(err)
		}
	}

	c := Client{APIURL: srv.URL + "/release"}
	updated, latest, err := c.CheckAndUpdate("1.0.0", exePath)
	if err != nil {
		t.Fatalf("CheckAndUpdate returned error: %v", err)
	}
	if !updated || latest != "9.9.9" {
		t.Fatalf("updated=%v latest=%q; want true, 9.9.9", updated, latest)
	}
	got, err := os.ReadFile(filepath.Join(dir, "gssh"))
	if err != nil || string(got) != "client-v2" {
		t.Fatalf("gssh = %q, %v; want client-v2", got, err)
	}
}

func TestCheckAndUpdateRejectsChecksumMismatch(t *testing.T) {
	archive := makeArchive(t, map[string]string{"gssh": "client-v2", "gssh-daemon": "daemon-v2"})
	archiveName := fmt.Sprintf("gssh-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	// Deliberately wrong digest.
	sums := fmt.Sprintf("%s  %s\n", sha256Hex([]byte("not the archive")), archiveName)
	srv := newReleaseServer(t, archive, sums, true)

	dir := t.TempDir()
	exePath := filepath.Join(dir, "gssh-daemon")
	for _, name := range []string{"gssh", "gssh-daemon"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old"), 0755); err != nil {
			t.Fatal(err)
		}
	}

	c := Client{APIURL: srv.URL + "/release"}
	updated, _, err := c.CheckAndUpdate("1.0.0", exePath)
	if err == nil {
		t.Fatal("CheckAndUpdate accepted an archive with a mismatched checksum")
	}
	if updated {
		t.Fatal("CheckAndUpdate reported updated=true despite a checksum mismatch")
	}
	got, err := os.ReadFile(filepath.Join(dir, "gssh"))
	if err != nil || string(got) != "old" {
		t.Fatalf("gssh binary was modified despite checksum mismatch: %q, %v", got, err)
	}
}

func TestCheckAndUpdateRequiresChecksumAsset(t *testing.T) {
	archive := makeArchive(t, map[string]string{"gssh": "client-v2", "gssh-daemon": "daemon-v2"})
	srv := newReleaseServer(t, archive, "", false)

	dir := t.TempDir()
	exePath := filepath.Join(dir, "gssh-daemon")
	if err := os.WriteFile(exePath, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}

	c := Client{APIURL: srv.URL + "/release"}
	updated, _, err := c.CheckAndUpdate("1.0.0", exePath)
	if err == nil {
		t.Fatal("CheckAndUpdate proceeded without a SHA256SUMS asset")
	}
	if updated {
		t.Fatal("CheckAndUpdate reported updated=true without verifying a checksum")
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
