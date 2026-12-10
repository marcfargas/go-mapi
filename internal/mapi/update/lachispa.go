package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/marcfargas/go-mapi/internal/mapi"
)

const (
	// DefaultLachispaFeedURL is the canonical Cloudflare Worker release-proxy
	// endpoint for go-mapi's single machine-wide MSI (served as text/yaml).
	DefaultLachispaFeedURL = "https://updates.lachispa.dev/marcfargas/go-mapi/desktop/latest.yml"
	LachispaManifestSchema = "go-mapi-update-v1"
	maxManifestBytes       = 64 * 1024
	maxMSIBytes            = 128 * 1024 * 1024
)

// ErrNoReleaseAvailable is returned when updates.lachispa.dev responds with
// HTTP 404 (no published non-prerelease carrying latest.yml yet).
var ErrNoReleaseAvailable = errors.New("no release available")

// LachispaManifest is the compact release metadata served by updates.lachispa.dev.
// The manifest is treated as an untrusted hint; the MSI's SHA-256 and Windows
// Authenticode signature are the root of trust.
type LachispaManifest struct {
	Schema          string `json:"schema"`
	Version         string `json:"version"`
	MSIURL          string `json:"msiUrl"`
	SHA256          string `json:"sha256"`
	SizeBytes       int64  `json:"sizeBytes"`
	ReleaseNotesURL string `json:"releaseNotesUrl"`
	PublishedAt     string `json:"publishedAt"`
}

// Validate checks structural and security invariants of a LachispaManifest.
func (m LachispaManifest) Validate() error {
	if m.Schema != LachispaManifestSchema {
		return fmt.Errorf("unexpected update manifest schema %q", m.Schema)
	}
	if !mapi.IsStrictReleaseVersion(m.Version) {
		return fmt.Errorf("invalid manifest version %q", m.Version)
	}
	if err := validateHTTPSURL(m.MSIURL); err != nil {
		return fmt.Errorf("invalid msiUrl: %w", err)
	}
	if len(m.SHA256) != 64 {
		return fmt.Errorf("invalid sha256 length %d", len(m.SHA256))
	}
	if _, err := hex.DecodeString(m.SHA256); err != nil {
		return fmt.Errorf("invalid sha256 hex: %w", err)
	}
	if m.SizeBytes <= 0 || m.SizeBytes > maxMSIBytes {
		return fmt.Errorf("invalid sizeBytes %d", m.SizeBytes)
	}
	if m.ReleaseNotesURL != "" {
		if err := validateHTTPSURL(m.ReleaseNotesURL); err != nil {
			return fmt.Errorf("invalid releaseNotesUrl: %w", err)
		}
	}
	return nil
}

func validateHTTPSURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return err
	}
	if u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("must be https with host: %q", raw)
	}
	return nil
}

// FetchLachispaManifest fetches and validates latest.yml from feedURL.
func FetchLachispaManifest(ctx context.Context, client *http.Client, feedURL string) (LachispaManifest, error) {
	if feedURL == "" {
		feedURL = DefaultLachispaFeedURL
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return LachispaManifest{}, err
	}
	req.Header.Set("Accept", "text/yaml, text/plain")
	req.Header.Set("User-Agent", "go-mapi-updater/4")

	resp, err := client.Do(req)
	if err != nil {
		return LachispaManifest{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return LachispaManifest{}, ErrNoReleaseAvailable
	}
	if resp.StatusCode != http.StatusOK {
		return LachispaManifest{}, fmt.Errorf("update feed returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		return LachispaManifest{}, err
	}
	if len(body) > maxManifestBytes {
		return LachispaManifest{}, errors.New("update manifest exceeds size limit")
	}

	manifest, err := parseLachispaYAML(string(body))
	if err != nil {
		return LachispaManifest{}, fmt.Errorf("decode update manifest: %w", err)
	}
	if err := manifest.Validate(); err != nil {
		return LachispaManifest{}, err
	}
	return manifest, nil
}

// parseLachispaYAML parses the flat key: value YAML manifest served at
// /marcfargas/go-mapi/desktop/latest.yml without pulling in a YAML dependency.
func parseLachispaYAML(raw string) (LachispaManifest, error) {
	var m LachispaManifest
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		switch key {
		case "schema":
			m.Schema = val
		case "version":
			m.Version = val
		case "msiUrl":
			m.MSIURL = val
		case "sha256":
			m.SHA256 = val
		case "sizeBytes":
			n, err := strconv.ParseInt(val, 10, 64)
			if err != nil {
				return LachispaManifest{}, fmt.Errorf("invalid sizeBytes %q: %w", val, err)
			}
			m.SizeBytes = n
		case "releaseNotesUrl":
			m.ReleaseNotesURL = val
		case "publishedAt":
			m.PublishedAt = val
		}
	}
	return m, nil
}

// IsNewerVersion returns true iff candidate is strictly newer than current
// using numeric Major.Minor.Patch comparison (prereleases sort below their
// corresponding release).
func IsNewerVersion(current, candidate string) (bool, error) {
	cMaj, cMin, cPat, cPre, err := parseBasicSemVer(current)
	if err != nil {
		return false, err
	}
	nMaj, nMin, nPat, nPre, err := parseBasicSemVer(candidate)
	if err != nil {
		return false, err
	}
	if nMaj != cMaj {
		return nMaj > cMaj, nil
	}
	if nMin != cMin {
		return nMin > cMin, nil
	}
	if nPat != cPat {
		return nPat > cPat, nil
	}
	if cPre != "" && nPre == "" {
		return true, nil
	}
	if cPre == "" && nPre != "" {
		return false, nil
	}
	return nPre > cPre, nil
}

func parseBasicSemVer(raw string) (int, int, int, string, error) {
	v := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if v == "" {
		return 0, 0, 0, "", errors.New("empty version")
	}
	core, pre, _ := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return 0, 0, 0, "", fmt.Errorf("invalid semver %q", raw)
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, 0, "", fmt.Errorf("invalid major in %q: %w", raw, err)
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, 0, "", fmt.Errorf("invalid minor in %q: %w", raw, err)
	}
	pat, err := strconv.Atoi(parts[2])
	if err != nil {
		return 0, 0, 0, "", fmt.Errorf("invalid patch in %q: %w", raw, err)
	}
	return maj, min, pat, pre, nil
}

// DownloadVerifiedMSI downloads manifest.MSIURL into stageDir, verifies exact
// byte count and SHA-256, and calls verifySig (typically VerifyAuthenticode)
// before returning the final path. On any error, the staged file is removed.
func DownloadVerifiedMSI(
	ctx context.Context,
	client *http.Client,
	manifest LachispaManifest,
	stageDir string,
	verifySig func(path string) error,
) (string, error) {
	if err := manifest.Validate(); err != nil {
		return "", err
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifest.MSIURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "go-mapi-updater/4")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("msi download returned HTTP %d", resp.StatusCode)
	}

	destPath := filepath.Join(stageDir, fmt.Sprintf("go-mapi-%s-x64.msi", manifest.Version))
	tmpPath := destPath + ".part"
	_ = os.Remove(tmpPath)
	_ = os.Remove(destPath)

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(resp.Body, manifest.SizeBytes+1))
	syncErr := f.Sync()
	closeErr := f.Close()

	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if copyErr != nil {
			return "", copyErr
		}
		if syncErr != nil {
			return "", syncErr
		}
		return "", closeErr
	}
	if written != manifest.SizeBytes {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("msi size mismatch: got %d, want %d", written, manifest.SizeBytes)
	}
	gotHash := strings.ToLower(hex.EncodeToString(hasher.Sum(nil)))
	if gotHash != strings.ToLower(manifest.SHA256) {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("msi sha256 mismatch: got %s, want %s", gotHash, manifest.SHA256)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if verifySig != nil {
		if err := verifySig(destPath); err != nil {
			_ = os.Remove(destPath)
			return "", fmt.Errorf("msi signature verification failed: %w", err)
		}
	}
	return destPath, nil
}
