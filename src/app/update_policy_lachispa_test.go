package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/marcfargas/go-mapi/internal/mapi/policy"
	"github.com/marcfargas/go-mapi/internal/mapi/update"
)

func TestValidFixedAppRouteAcceptsLachispaMSIAndRejectsUnsafeURLs(t *testing.T) {
	valid := []string{
		"https://updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi",
		"https://updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.0-edge.8-x64.msi",
		"https://go-mapi.app/downloads/app/4.0.1/x64",
	}
	for _, u := range valid {
		if !validFixedAppRoute(u) {
			t.Errorf("validFixedAppRoute(%q) = false, want true", u)
		}
	}

	invalid := []string{
		"",
		"http://updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi",
		"https://updates.lachispa.dev/other/go-mapi/desktop/go-mapi-4.0.1-x64.msi",
		"https://updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.exe",
		"https://updates.lachispa.dev/marcfargas/go-mapi/desktop/evil-4.0.1-x64.msi",
		"https://updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi?foo=1",
		"https://updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi#frag",
		"https://user:pass@updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi",
		"https://evil.example/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi",
	}
	for _, u := range invalid {
		if validFixedAppRoute(u) {
			t.Errorf("validFixedAppRoute(%q) = true, want false", u)
		}
	}
}

func TestEffectiveUpdateStateUsesUpdateNowForDirectMSI(t *testing.T) {
	msiURL := "https://updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi"
	got := effectiveUpdateState(UpdateState{
		CurrentVersion:  "4.0.0",
		LatestVersion:   "4.0.1",
		InstallerURL:    msiURL,
		UpdateAvailable: true,
	}, "standalone", publicMachineStatus{})

	if got.UpdateActionLabel != "Update now" {
		t.Fatalf("UpdateActionLabel = %q, want %q", got.UpdateActionLabel, "Update now")
	}
	if got.UpdateActionURL != msiURL {
		t.Fatalf("UpdateActionURL = %q, want %q", got.UpdateActionURL, msiURL)
	}
	if !validUpdateActionURL(got) {
		t.Fatal("expected validUpdateActionURL == true for standalone lachispa MSI")
	}

	// Non-MSI go-mapi.app route keeps "Open download page" copy.
	pageURL := "https://go-mapi.app/downloads/app/4.0.1/x64"
	gotPage := effectiveUpdateState(UpdateState{
		CurrentVersion:  "4.0.0",
		LatestVersion:   "4.0.1",
		InstallerURL:    pageURL,
		UpdateAvailable: true,
	}, "standalone", publicMachineStatus{})
	if gotPage.UpdateActionLabel != "Open download page" {
		t.Fatalf("UpdateActionLabel for download page = %q, want %q", gotPage.UpdateActionLabel, "Open download page")
	}
}

func TestSettingsUpdateChannelRoundTripAndFailClosedValidation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GOMAPI_APPDATA_DIR", dir)

	for _, ch := range []string{"", update.LachispaChannelStable, update.LachispaChannelEdge} {
		s := defaultAppSettings()
		s.UpdateChannel = ch
		if err := saveSettings(s); err != nil {
			t.Fatalf("saveSettings(%q): %v", ch, err)
		}
		loaded := loadSettings()
		if loaded.Issue != nil {
			t.Fatalf("loadSettings(%q) unexpected issue: %+v", ch, loaded.Issue)
		}
		if loaded.Settings.UpdateChannel != ch {
			t.Fatalf("UpdateChannel = %q, want %q", loaded.Settings.UpdateChannel, ch)
		}
	}

	// Invalid update_channel in settings.json must fail closed (Mode == "" and Issue != nil).
	badJSON := `{"mode":"manual","autostart_enabled":true,"update_checks_enabled":true,"update_channel":"nightly"}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(badJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := loadSettings()
	if loaded.Issue == nil || loaded.Issue.Kind != "invalid-update-channel" {
		t.Fatalf("expected invalid-update-channel issue, got %+v", loaded.Issue)
	}
	if loaded.Settings.Mode != "" {
		t.Fatalf("expected fail-closed empty Mode on invalid update_channel, got %q", loaded.Settings.Mode)
	}
}

func TestAppSetUpdateChannelValidatesAndPersists(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GOMAPI_APPDATA_DIR", dir)

	app := NewApp()
	app.updates = nil // avoid network check in unit test

	if err := app.SetUpdateChannel("nightly"); err == nil {
		t.Fatal("expected error for invalid channel")
	}
	if err := app.SetUpdateChannel(""); err == nil {
		t.Fatal("expected error for empty channel")
	}
	if err := app.SetUpdateChannel("  EDGE "); err != nil {
		t.Fatalf("SetUpdateChannel(EDGE): %v", err)
	}
	if got := app.GetUpdateState().UpdateChannel; got != update.LachispaChannelEdge {
		t.Fatalf("UpdateState.UpdateChannel = %q, want edge", got)
	}
	loaded := loadSettings()
	if loaded.Issue != nil || loaded.Settings.UpdateChannel != update.LachispaChannelEdge {
		t.Fatalf("persisted UpdateChannel = %q (issue=%+v), want edge", loaded.Settings.UpdateChannel, loaded.Issue)
	}
}

func TestMachineChannelOverridesPreferenceForChecks(t *testing.T) {
	t.Setenv("GOMAPI_APPDATA_DIR", t.TempDir())
	original := currentUpdatePolicy
	t.Cleanup(func() { currentUpdatePolicy = original })
	machine := policy.Values{"update_channel": "edge", "disable_update_checks": false}
	currentUpdatePolicy = func() policy.Policy { return resolveUpdatePolicy(policy.Sources{MachineRegistry: machine}) }
	app := NewApp()
	app.settings = defaultAppSettings()
	app.settings.UpdateChecksEnabled = false
	app.updates = nil
	if err := app.SetUpdateChannel("stable"); err != nil {
		t.Fatal(err)
	}
	if got := app.GetUpdateState().UpdateChannel; got != "edge" {
		t.Fatalf("effective channel %q", got)
	}

	var feeds []string
	client := &http.Client{Transport: adminEngineTransport(func(r *http.Request) (*http.Response, error) {
		feeds = append(feeds, r.URL.String())
		return &http.Response{StatusCode: 404, Body: http.NoBody, Request: r}, nil
	})}
	engine, err := update.NewEngine(update.Config{SKU: update.App, MetadataOrigin: update.DefaultLachispaOrigin, Client: client, Now: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	app.updates = engine
	app.updateVersion = "4.1.1"
	app.updateObservation = func() (string, string) { return "standalone", "absent" }
	app.runStartupUpdateCheck(context.Background())
	if len(feeds) != 0 {
		t.Fatal("machine permission overrode user opt-out")
	}
	if err := app.CheckForUpdatesNow(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(feeds, []string{update.EdgeLachispaFeedURL, update.DefaultLachispaFeedURL}) {
		t.Fatalf("feeds: %v", feeds)
	}
	if got := loadSettings().Settings; got.UpdateChannel != "stable" || got.UpdateChecksEnabled {
		t.Fatalf("preferences overwritten: %+v", got)
	}
	delete(machine, "update_channel")
	if got := app.GetUpdateState().UpdateChannel; got != "stable" {
		t.Fatalf("after policy removal: %q", got)
	}
}
