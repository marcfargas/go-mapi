package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marcfargas/go-mapi/internal/mapi"
)

func TestFetchAndDownloadVerifiedMSI(t *testing.T) {
	payload := []byte("fake-msi-payload-for-unit-test")
	sum := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/marcfargas/go-mapi/desktop/latest.yml":
			w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
			_, _ = fmt.Fprintf(w, "schema: %s\nversion: 4.0.1\npath: go-mapi-4.0.1-x64.msi\nmsiUrl: %s/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi\nsha256: %s\nsizeBytes: %d\nreleaseNotesUrl: %s/marcfargas/go-mapi/desktop/releases/v4.0.1\npublishedAt: 2026-12-09T18:00:00Z\n",
				LachispaManifestSchema, srv.URL, sumHex, len(payload), srv.URL)
		case "/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	manifest, err := FetchLachispaManifest(context.Background(), srv.Client(), srv.URL+"/marcfargas/go-mapi/desktop/latest.yml")
	if err != nil {
		t.Fatalf("FetchLachispaManifest: %v", err)
	}
	newer, err := IsNewerVersion("4.0.0", manifest.Version)
	if err != nil || !newer {
		t.Fatalf("IsNewerVersion(4.0.0, %s) = %v, %v; want true, nil", manifest.Version, newer, err)
	}

	stage := t.TempDir()
	path, err := DownloadVerifiedMSI(context.Background(), srv.Client(), manifest, stage, func(string) error { return nil })
	if err != nil {
		t.Fatalf("DownloadVerifiedMSI: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("staged MSI missing: %v", err)
	}

	// Signature failure must remove the staged MSI.
	if _, err := DownloadVerifiedMSI(context.Background(), srv.Client(), manifest, stage, func(string) error {
		return errors.New("untrusted signer")
	}); err == nil {
		t.Fatal("expected signature error")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected failed MSI to be removed, stat err = %v", err)
	}
}

func TestIsNewerVersionSemverPrecedence(t *testing.T) {
	cases := []struct {
		current   string
		candidate string
		want      bool
	}{
		{"4.0.0-edge.2", "4.0.0-edge.10", true},
		{"4.0.0-edge.10", "4.0.0-edge.2", false},
		{"4.0.0-edge.10", "4.0.0", true},
		{"4.0.0", "4.0.0-edge.10", false},
		{"4.0.0", "4.0.1", true},
		{"4.0.0", "4.0.0", false},
	}
	for _, tc := range cases {
		got, err := IsNewerVersion(tc.current, tc.candidate)
		if err != nil {
			t.Fatalf("IsNewerVersion(%q, %q) err = %v", tc.current, tc.candidate, err)
		}
		if got != tc.want {
			t.Fatalf("IsNewerVersion(%q, %q) = %v, want %v", tc.current, tc.candidate, got, tc.want)
		}
	}
}

func TestFetchLachispaManifestForVersionChannels(t *testing.T) {
	sumHex := hex.EncodeToString(make([]byte, 32))
	var edgeVer, latestVer string
	var edgeHits int

	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeManifest := func(ver string) {
			w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
			_, _ = fmt.Fprintf(w, "schema: %s\nversion: %s\nmsiUrl: %s/marcfargas/go-mapi/desktop/go-mapi-%s-x64.msi\nsha256: %s\nsizeBytes: 1234\n",
				LachispaManifestSchema, ver, srv.URL, ver, sumHex)
		}
		switch r.URL.Path {
		case "/marcfargas/go-mapi/desktop/edge.yml":
			edgeHits++
			if edgeVer == "" {
				http.NotFound(w, r)
				return
			}
			writeManifest(edgeVer)
		case "/marcfargas/go-mapi/desktop/latest.yml":
			if latestVer == "" {
				http.NotFound(w, r)
				return
			}
			writeManifest(latestVer)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Edge-only published: prerelease install gets edge.yml; stable gets ErrNoReleaseAvailable.
	edgeVer = "4.0.0-edge.2"
	latestVer = ""
	m, err := FetchLachispaManifestForVersion(context.Background(), srv.Client(), srv.URL, "4.0.0-edge.1")
	if err != nil || m.Version != "4.0.0-edge.2" {
		t.Fatalf("prerelease edge-only = %+v, %v; want 4.0.0-edge.2", m, err)
	}
	beforeHits := edgeHits
	if _, err := FetchLachispaManifestForVersion(context.Background(), srv.Client(), srv.URL, "4.0.0"); !errors.Is(err, ErrNoReleaseAvailable) {
		t.Fatalf("stable edge-only err = %v; want ErrNoReleaseAvailable", err)
	}
	if edgeHits != beforeHits {
		t.Fatalf("stable install must not query edge.yml (got %d extra hits)", edgeHits-beforeHits)
	}

	// 2. Both published and stable is newer: prerelease graduates to stable 4.0.0.
	latestVer = "4.0.0"
	m, err = FetchLachispaManifestForVersion(context.Background(), srv.Client(), srv.URL, "4.0.0-edge.2")
	if err != nil || m.Version != "4.0.0" {
		t.Fatalf("prerelease graduation = %+v, %v; want 4.0.0", m, err)
	}

	// 3. Newer edge prerelease on next minor: prerelease gets 4.1.0-edge.1; stable stays on 4.0.0.
	edgeVer = "4.1.0-edge.1"
	m, err = FetchLachispaManifestForVersion(context.Background(), srv.Client(), srv.URL, "4.0.0-edge.2")
	if err != nil || m.Version != "4.1.0-edge.1" {
		t.Fatalf("prerelease next edge = %+v, %v; want 4.1.0-edge.1", m, err)
	}
	m, err = FetchLachispaManifestForVersion(context.Background(), srv.Client(), srv.URL, "4.0.0")
	if err != nil || m.Version != "4.0.0" {
		t.Fatalf("stable stays on latest = %+v, %v; want 4.0.0", m, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEngineCheckRunsOnEvenMajorPrereleaseForLachispa(t *testing.T) {
	sumHex := hex.EncodeToString(make([]byte, 32))
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/marcfargas/go-mapi/desktop/edge.yml" {
			w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
			_, _ = fmt.Fprintf(w, "schema: %s\nversion: 4.0.0-edge.4\nmsiUrl: https://updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.0-edge.4-x64.msi\nsha256: %s\nsizeBytes: 1234\n",
				LachispaManifestSchema, sumHex)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	// Route https://updates.lachispa.dev requests to our local test TLS server.
	client := srv.Client()
	origTransport := client.Transport
	client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		cloned := req.Clone(req.Context())
		cloned.URL.Scheme = "https"
		cloned.URL.Host = srv.Listener.Addr().String()
		return origTransport.RoundTrip(cloned)
	})

	now := time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)
	eng, err := NewEngine(Config{
		SKU:             App,
		MetadataOrigin:  DefaultLachispaOrigin,
		Client:          client,
		Now:             func() time.Time { return now },
		SuccessInterval: 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	res, err := eng.Check(context.Background(), CheckRequest{
		Enabled:          true,
		Force:            true,
		InstalledVersion: "4.0.0-edge.3",
		Channel:          "standalone",
		UpdateChannel:    LachispaChannelEdge,
		Track:            mapi.ReleaseTrack("4.0.0-edge.3"), // "" for even-major prerelease
	})
	if err != nil {
		t.Fatalf("Engine.Check: %v", err)
	}
	if !res.Checked {
		t.Fatal("expected res.Checked == true for 4.0.0-edge.3 against updates.lachispa.dev")
	}
	if res.State.LastAttemptAt.IsZero() {
		t.Fatal("expected LastAttemptAt to be populated")
	}
	if !res.Available || res.App.Version != "4.0.0-edge.4" {
		t.Fatalf("got offer %+v (Available=%v), want 4.0.0-edge.4", res.App, res.Available)
	}
}

func TestLachispaManifestValidateRejectsInvalidInputs(t *testing.T) {
	validHash := hex.EncodeToString(make([]byte, 32))
	base := LachispaManifest{
		Schema:          LachispaManifestSchema,
		Version:         "4.0.1",
		MSIURL:          "https://updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi",
		SHA256:          validHash,
		SizeBytes:       1024,
		ReleaseNotesURL: "https://updates.lachispa.dev/marcfargas/go-mapi/desktop/releases/v4.0.1",
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("base manifest should be valid: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*LachispaManifest)
	}{
		{"wrong schema", func(m *LachispaManifest) { m.Schema = "other-v1" }},
		{"non-strict version", func(m *LachispaManifest) { m.Version = "v4.0.1" }},
		{"http msiUrl", func(m *LachispaManifest) { m.MSIURL = "http://updates.lachispa.dev/a.msi" }},
		{"hostless msiUrl", func(m *LachispaManifest) { m.MSIURL = "https:///a.msi" }},
		{"http releaseNotesUrl", func(m *LachispaManifest) { m.ReleaseNotesURL = "http://example.com/notes" }},
		{"short sha256", func(m *LachispaManifest) { m.SHA256 = "abcd" }},
		{"non-hex sha256", func(m *LachispaManifest) { m.SHA256 = strings.Repeat("z", 64) }},
		{"zero sizeBytes", func(m *LachispaManifest) { m.SizeBytes = 0 }},
		{"oversized sizeBytes", func(m *LachispaManifest) { m.SizeBytes = maxMSIBytes + 1 }},
	}
	for _, tc := range cases {
		m := base
		tc.mutate(&m)
		if err := m.Validate(); err == nil {
			t.Errorf("%s: expected validation error, got nil", tc.name)
		}
	}
}

func TestFetchLachispaManifestErrorAndYAMLEdgeCases(t *testing.T) {
	validHash := hex.EncodeToString(make([]byte, 32))
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/500":
			http.Error(w, "boom", http.StatusInternalServerError)
		case "/huge":
			_, _ = w.Write([]byte(strings.Repeat("a", maxManifestBytes+10)))
		case "/badsize":
			_, _ = fmt.Fprintf(w, "schema: %s\nversion: 4.0.1\nmsiUrl: https://updates.lachispa.dev/a.msi\nsha256: %s\nsizeBytes: notanumber\n", LachispaManifestSchema, validHash)
		case "/crlf":
			_, _ = fmt.Fprintf(w, "# comment\r\nschema: '%s'\r\nversion: \"4.0.1\"\r\nmsiUrl: https://updates.lachispa.dev/a.msi\r\nsha256: %s\r\nsizeBytes: 2048\r\n", LachispaManifestSchema, validHash)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	if _, err := FetchLachispaManifest(context.Background(), srv.Client(), srv.URL+"/500"); err == nil {
		t.Error("expected error on HTTP 500")
	}
	if _, err := FetchLachispaManifest(context.Background(), srv.Client(), srv.URL+"/huge"); err == nil {
		t.Error("expected error on oversized manifest")
	}
	if _, err := FetchLachispaManifest(context.Background(), srv.Client(), srv.URL+"/badsize"); err == nil {
		t.Error("expected error on invalid sizeBytes")
	}
	m, err := FetchLachispaManifest(context.Background(), srv.Client(), srv.URL+"/crlf")
	if err != nil || m.Version != "4.0.1" || m.SizeBytes != 2048 {
		t.Fatalf("CRLF/quoted YAML parse = %+v, %v; want 4.0.1 / 2048", m, err)
	}
}

func TestFetchLachispaManifestForChannelOverridesAndPartialFailures(t *testing.T) {
	validHash := hex.EncodeToString(make([]byte, 32))
	var edgeStatus, latestStatus int
	var edgeHits int
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeYAML := func(ver string) {
			w.Header().Set("Content-Type", "text/yaml")
			_, _ = fmt.Fprintf(w, "schema: %s\nversion: %s\nmsiUrl: %s/a.msi\nsha256: %s\nsizeBytes: 512\n", LachispaManifestSchema, ver, srv.URL, validHash)
		}
		switch r.URL.Path {
		case "/marcfargas/go-mapi/desktop/edge.yml":
			edgeHits++
			if edgeStatus != http.StatusOK {
				w.WriteHeader(edgeStatus)
				return
			}
			writeYAML("4.0.1-edge.1")
		case "/marcfargas/go-mapi/desktop/latest.yml":
			if latestStatus != http.StatusOK {
				w.WriteHeader(latestStatus)
				return
			}
			writeYAML("4.0.1")
		}
	}))
	defer srv.Close()

	// Explicit "stable" on a prerelease install must NOT hit edge.yml.
	edgeStatus, latestStatus = http.StatusOK, http.StatusOK
	edgeHits = 0
	m, err := FetchLachispaManifestForChannel(context.Background(), srv.Client(), srv.URL, LachispaChannelStable, "4.0.0-edge.1")
	if err != nil || m.Version != "4.0.1" || edgeHits != 0 {
		t.Fatalf("explicit stable = %+v, err=%v, edgeHits=%d; want 4.0.1 with 0 edgeHits", m, err, edgeHits)
	}

	// Partial failure: edge.yml 500 + latest.yml 404 -> returns error (not ErrNoReleaseAvailable).
	edgeStatus, latestStatus = http.StatusInternalServerError, http.StatusNotFound
	if _, err := FetchLachispaManifestForChannel(context.Background(), srv.Client(), srv.URL, LachispaChannelEdge, "4.0.0"); err == nil || errors.Is(err, ErrNoReleaseAvailable) {
		t.Fatalf("edge 500 + latest 404 err = %v; want non-404 error", err)
	}

	// Partial failure: edge.yml 404 + latest.yml 200 -> returns latest.
	edgeStatus, latestStatus = http.StatusNotFound, http.StatusOK
	m, err = FetchLachispaManifestForChannel(context.Background(), srv.Client(), srv.URL, LachispaChannelEdge, "4.0.0")
	if err != nil || m.Version != "4.0.1" {
		t.Fatalf("edge 404 + latest 200 = %+v, %v; want 4.0.1", m, err)
	}
}

func TestDownloadVerifiedMSIFailuresCleanUpPartFiles(t *testing.T) {
	payload := []byte("0123456789abcdef")
	sum := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sum[:])

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/500":
			http.Error(w, "err", http.StatusInternalServerError)
		case "/short":
			_, _ = w.Write(payload[:4])
		case "/long":
			_, _ = w.Write(append(payload, []byte("extra")...))
		case "/corrupt":
			_, _ = w.Write([]byte("fedcba9876543210"))
		}
	}))
	defer srv.Close()

	for _, path := range []string{"/500", "/short", "/long", "/corrupt"} {
		stage := t.TempDir()
		m := LachispaManifest{
			Schema:    LachispaManifestSchema,
			Version:   "4.0.1",
			MSIURL:    srv.URL + path,
			SHA256:    sumHex,
			SizeBytes: int64(len(payload)),
		}
		if _, err := DownloadVerifiedMSI(context.Background(), srv.Client(), m, stage, nil); err == nil {
			t.Errorf("%s: expected download error, got nil", path)
		}
		entries, _ := os.ReadDir(stage)
		if len(entries) != 0 {
			t.Errorf("%s: expected stageDir to be clean after failure, found %d files (%s)", path, len(entries), filepath.Join(stage, entries[0].Name()))
		}
	}
}

func TestEngineCheckLachispa404And500AndSameVersion(t *testing.T) {
	validHash := hex.EncodeToString(make([]byte, 32))
	var mode string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "404":
			http.NotFound(w, r)
		case "500":
			http.Error(w, "boom", http.StatusInternalServerError)
		case "same":
			w.Header().Set("Content-Type", "text/yaml")
			_, _ = fmt.Fprintf(w, "schema: %s\nversion: 4.0.1\nmsiUrl: https://updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi\nsha256: %s\nsizeBytes: 1234\n", LachispaManifestSchema, validHash)
		}
	}))
	defer srv.Close()

	client := srv.Client()
	origTransport := client.Transport
	client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		cloned := req.Clone(req.Context())
		cloned.URL.Scheme = "https"
		cloned.URL.Host = srv.Listener.Addr().String()
		return origTransport.RoundTrip(cloned)
	})

	now := time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)
	eng, err := NewEngine(Config{
		SKU:             App,
		MetadataOrigin:  DefaultLachispaOrigin,
		Client:          client,
		Now:             func() time.Time { return now },
		SuccessInterval: 24 * time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}

	mode = "404"
	res, err := eng.Check(context.Background(), CheckRequest{Enabled: true, Force: true, InstalledVersion: "4.0.1", Channel: "standalone", UpdateChannel: LachispaChannelStable})
	if err != nil || !res.Checked || res.Available || res.State.Failures != 0 {
		t.Fatalf("404 check = %+v, err=%v; want Checked=true, Available=false, Failures=0", res, err)
	}

	mode = "500"
	res, err = eng.Check(context.Background(), CheckRequest{Enabled: true, Force: true, InstalledVersion: "4.0.1", Channel: "standalone", UpdateChannel: LachispaChannelStable})
	if err == nil || res.State.Failures != 1 {
		t.Fatalf("500 check = %+v, err=%v; want err!=nil and Failures=1", res, err)
	}

	mode = "same"
	res, err = eng.Check(context.Background(), CheckRequest{Enabled: true, Force: true, InstalledVersion: "4.0.1", Channel: "standalone", UpdateChannel: LachispaChannelStable})
	if err != nil || !res.Checked || res.Available {
		t.Fatalf("same version check = %+v, err=%v; want Checked=true, Available=false", res, err)
	}
}
