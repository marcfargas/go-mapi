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

	"github.com/Masterminds/semver/v3"
	"github.com/marcfargas/go-mapi/internal/mapi"
)

const (
	// DefaultLachispaOrigin is the canonical Cloudflare Worker release-proxy origin.
	DefaultLachispaOrigin = "https://updates.lachispa.dev"
	// DefaultLachispaFeedURL is the stable release manifest endpoint for go-mapi's
	// single machine-wide MSI (served as text/yaml).
	DefaultLachispaFeedURL = DefaultLachispaOrigin + "/marcfargas/go-mapi/desktop/latest.yml"
	// EdgeLachispaFeedURL is the prerelease (v*-edge.*) manifest endpoint matching
	// the lachispa-updater edge channel convention used across La Chispa apps.
	EdgeLachispaFeedURL    = DefaultLachispaOrigin + "/marcfargas/go-mapi/desktop/edge.yml"
	LachispaChannelStable  = "stable"
	LachispaChannelEdge    = "edge"
	LachispaManifestSchema = "go-mapi-update-v1"
	maxManifestBytes       = 64 * 1024
	maxMSIBytes            = 128 * 1024 * 1024
)

// ErrNoReleaseAvailable is returned when updates.lachispa.dev responds with
// HTTP 404 (no published release carrying the requested manifest yet).
var ErrNoReleaseAvailable = errors.New("no release available")

// IsPrereleaseVersion reports whether raw is a valid SemVer prerelease
// (e.g. "4.0.0-edge.1" or "4.0.0-rc.2").
func IsPrereleaseVersion(raw string) bool {
	v, err := semver.StrictNewVersion(strings.TrimPrefix(strings.TrimSpace(raw), "v"))
	return err == nil && v.Prerelease() != ""
}

// FetchLachispaManifestForVersion fetches the applicable update manifest using
// the default channel inferred from installedVersion.
func FetchLachispaManifestForVersion(ctx context.Context, client *http.Client, origin, installedVersion string) (LachispaManifest, error) {
	return FetchLachispaManifestForChannel(ctx, client, origin, "", installedVersion)
}

// FetchLachispaManifestForChannel fetches the applicable update manifest from
// updates.lachispa.dev for the requested channel ("stable", "edge", or "" to
// infer from installedVersion):
//   - "stable" checks /desktop/latest.yml only.
//   - "edge" checks /desktop/edge.yml and /desktop/latest.yml, returning
//     whichever published release is newer so edge builds receive new edge
//     releases and smoothly graduate to stable once released.
func FetchLachispaManifestForChannel(ctx context.Context, client *http.Client, origin, channel, installedVersion string) (LachispaManifest, error) {
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	if base == "" {
		base = DefaultLachispaOrigin
	}
	latestURL := base + "/marcfargas/go-mapi/desktop/latest.yml"
	ch := strings.ToLower(strings.TrimSpace(channel))
	useEdge := ch == LachispaChannelEdge || (ch == "" && IsPrereleaseVersion(installedVersion))
	if !useEdge {
		return FetchLachispaManifest(ctx, client, latestURL)
	}

	edgeURL := base + "/marcfargas/go-mapi/desktop/edge.yml"
	edgeManifest, edgeErr := FetchLachispaManifest(ctx, client, edgeURL)
	latestManifest, latestErr := FetchLachispaManifest(ctx, client, latestURL)

	switch {
	case edgeErr == nil && latestErr == nil:
		latestNewer, cmpErr := IsNewerVersion(edgeManifest.Version, latestManifest.Version)
		if cmpErr == nil && latestNewer {
			return latestManifest, nil
		}
		return edgeManifest, nil
	case edgeErr == nil:
		return edgeManifest, nil
	case latestErr == nil:
		return latestManifest, nil
	case errors.Is(edgeErr, ErrNoReleaseAvailable) && errors.Is(latestErr, ErrNoReleaseAvailable):
		return LachispaManifest{}, ErrNoReleaseAvailable
	case !errors.Is(edgeErr, ErrNoReleaseAvailable):
		return LachispaManifest{}, edgeErr
	default:
		return LachispaManifest{}, latestErr
	}
}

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
// using strict SemVer 2.0 precedence (numeric prerelease identifiers and
// prereleases sorting below their corresponding stable release).
func IsNewerVersion(current, candidate string) (bool, error) {
	curr, err := semver.StrictNewVersion(strings.TrimPrefix(strings.TrimSpace(current), "v"))
	if err != nil {
		return false, fmt.Errorf("invalid semver %q: %w", current, err)
	}
	cand, err := semver.StrictNewVersion(strings.TrimPrefix(strings.TrimSpace(candidate), "v"))
	if err != nil {
		return false, fmt.Errorf("invalid semver %q: %w", candidate, err)
	}
	return cand.GreaterThan(curr), nil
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
