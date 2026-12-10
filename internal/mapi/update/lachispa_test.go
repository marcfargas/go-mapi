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
