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
