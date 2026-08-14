// Package update checks GitHub Releases and installs a matching gssh binary pair.
package update

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const sha256sumsAssetName = "SHA256SUMS"

const DefaultAPIURL = "https://api.github.com/repos/forechoandlook/gssh/releases/latest"

type Client struct {
	APIURL     string
	HTTPClient *http.Client
}

type release struct {
	TagName string  `json:"tag_name"`
	Assets  []asset `json:"assets"`
}

type asset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// CheckAndUpdate installs the latest release when it differs from currentVersion.
// executablePath must be the running gssh-daemon path; gssh is expected beside it.
// It returns updated=false when the release is already installed.
func (c Client) CheckAndUpdate(currentVersion, executablePath string) (updated bool, latestVersion string, err error) {
	if currentVersion == "" || currentVersion == "dev" {
		return false, "", errors.New("automatic updates require a release build with version information")
	}
	if c.APIURL == "" {
		c.APIURL = DefaultAPIURL
	}
	if c.HTTPClient == nil {
		c.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}

	req, err := http.NewRequest(http.MethodGet, c.APIURL, nil)
	if err != nil {
		return false, "", fmt.Errorf("create release request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "gssh-updater")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return false, "", fmt.Errorf("check latest release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, "", fmt.Errorf("check latest release: HTTP %d", resp.StatusCode)
	}

	var latest release
	if err := json.NewDecoder(resp.Body).Decode(&latest); err != nil {
		return false, "", fmt.Errorf("decode latest release: %w", err)
	}
	latestVersion = strings.TrimPrefix(strings.TrimSpace(latest.TagName), "v")
	if latestVersion == "" {
		return false, "", errors.New("latest release has no version tag")
	}
	if latestVersion == strings.TrimPrefix(currentVersion, "v") {
		return false, latestVersion, nil
	}

	archiveName := fmt.Sprintf("gssh-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	archiveURL := ""
	sumsURL := ""
	for _, candidate := range latest.Assets {
		if candidate.Name == archiveName {
			archiveURL = candidate.BrowserDownloadURL
		}
		if candidate.Name == sha256sumsAssetName {
			sumsURL = candidate.BrowserDownloadURL
		}
	}
	if archiveURL == "" {
		return false, latestVersion, fmt.Errorf("latest release has no %s asset", archiveName)
	}
	if sumsURL == "" {
		return false, latestVersion, fmt.Errorf("latest release has no %s asset; refusing to install unverified binaries", sha256sumsAssetName)
	}
	expectedSHA256, err := c.fetchExpectedChecksum(sumsURL, archiveName)
	if err != nil {
		return false, latestVersion, err
	}
	if err := c.installArchive(archiveURL, expectedSHA256, executablePath); err != nil {
		return false, latestVersion, err
	}
	return true, latestVersion, nil
}

// fetchExpectedChecksum downloads the SHA256SUMS asset and returns the hex
// digest recorded for archiveName. The file format is the standard
// `sha256sum` output: "<hex>  <filename>" per line.
func (c Client) fetchExpectedChecksum(sumsURL, archiveName string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, sumsURL, nil)
	if err != nil {
		return "", fmt.Errorf("create checksum request: %w", err)
	}
	req.Header.Set("User-Agent", "gssh-updater")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download checksums: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download checksums: HTTP %d", resp.StatusCode)
	}

	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 {
			continue
		}
		// sha256sum prefixes the filename with "*" for binary mode.
		name := strings.TrimPrefix(fields[1], "*")
		if name == archiveName {
			return strings.ToLower(fields[0]), nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read checksums: %w", err)
	}
	return "", fmt.Errorf("%s has no entry for %s", sha256sumsAssetName, archiveName)
}

func (c Client) installArchive(archiveURL, expectedSHA256, executablePath string) error {
	req, err := http.NewRequest(http.MethodGet, archiveURL, nil)
	if err != nil {
		return fmt.Errorf("create binary download request: %w", err)
	}
	req.Header.Set("User-Agent", "gssh-updater")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("download binaries: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download binaries: HTTP %d", resp.StatusCode)
	}

	var archive bytes.Buffer
	if _, err := io.Copy(&archive, resp.Body); err != nil {
		return fmt.Errorf("download binaries: %w", err)
	}

	sum := sha256.Sum256(archive.Bytes())
	got := hex.EncodeToString(sum[:])
	if got != expectedSHA256 {
		return fmt.Errorf("checksum mismatch for update archive: expected %s, got %s", expectedSHA256, got)
	}

	dir := filepath.Dir(executablePath)
	tmpDir, err := os.MkdirTemp(dir, ".gssh-update-")
	if err != nil {
		return fmt.Errorf("create update directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	if err := extractPair(bytes.NewReader(archive.Bytes()), tmpDir); err != nil {
		return err
	}

	for _, name := range []string{"gssh", "gssh-daemon"} {
		source := filepath.Join(tmpDir, name)
		target := filepath.Join(dir, name)
		if err := os.Chmod(source, 0755); err != nil {
			return fmt.Errorf("make %s executable: %w", name, err)
		}
		if err := os.Rename(source, target); err != nil {
			return fmt.Errorf("install %s: %w", name, err)
		}
	}
	return nil
}

func extractPair(source io.Reader, destination string) error {
	gzr, err := gzip.NewReader(source)
	if err != nil {
		return fmt.Errorf("decompress update: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	found := map[string]bool{}
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read update archive: %w", err)
		}
		name := filepath.Base(header.Name)
		if (name != "gssh" && name != "gssh-daemon") || header.Typeflag != tar.TypeReg {
			return fmt.Errorf("unexpected file in update archive: %q", header.Name)
		}
		if found[name] {
			return fmt.Errorf("duplicate file in update archive: %q", name)
		}
		file, err := os.OpenFile(filepath.Join(destination, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
		if err != nil {
			return fmt.Errorf("create extracted %s: %w", name, err)
		}
		_, copyErr := io.Copy(file, tr)
		closeErr := file.Close()
		if copyErr != nil {
			return fmt.Errorf("extract %s: %w", name, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close extracted %s: %w", name, closeErr)
		}
		found[name] = true
	}
	if !found["gssh"] || !found["gssh-daemon"] {
		return errors.New("update archive must contain gssh and gssh-daemon")
	}
	return nil
}
