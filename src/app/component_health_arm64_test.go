package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marcfargas/go-mapi/internal/mapi"
)

func TestComponentHealthAcceptsAndClearsStaleARM64WarningOnSingleMSI(t *testing.T) {
	dir := t.TempDir()
	// Create co-located single-MSI interceptor DLLs for 4.0.0-edge.7.
	for _, arch := range []string{"AMD64", "x86", "ARM64"} {
		dllDir := filepath.Join(dir, "interceptor", "4.0.0-edge.7", arch)
		if err := os.MkdirAll(dllDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dllDir, "go-mapi.dll"), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Write a stale arm64 mismatch warning left behind by 4.0.0-edge.4.
	warnPath := filepath.Join(dir, "queue", "warnings", componentMismatchWarningName)
	if err := os.MkdirAll(filepath.Dir(warnPath), 0o755); err != nil {
		t.Fatal(err)
	}
	staleWarning := `{
  "schema": "component-version-mismatch-v1",
  "createdAt": "2026-12-10T15:39:18Z",
  "action": "update-app",
  "interceptor": {
    "version": "4.0.0-edge.4",
    "architecture": "arm64",
    "requires": { "component": "app", "minInclusive": "4.0.0", "maxExclusive": "7.0.0" }
  },
  "app": { "observedStatus": "below-minimum", "observedVersion": "4.0.0-edge.4" }
}`
	if err := os.WriteFile(warnPath, []byte(staleWarning), 0o644); err != nil {
		t.Fatal(err)
	}

	probe := componentHealthProbe{
		appVersion:             "4.0.0-edge.7",
		interceptorRequirement: mapi.CounterpartRequirement{Component: "interceptor", MinInclusive: "4.0.0-0"},
		warningPath:            warnPath,
		exeDir:                 dir,
		now:                    time.Now,
	}
	state := probe.probe()
	if !state.Healthy || len(state.Issues) != 0 {
		t.Fatalf("expected healthy state after clearing stale arm64 warning, got %+v", state)
	}
	if _, err := os.Stat(warnPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale warning file to be removed, stat err = %v", err)
	}
}
