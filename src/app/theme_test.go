package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

func TestNormalizeTheme(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
		ok   bool
	}{
		{"", "", true},
		{"system", "system", true},
		{"light", "light", true},
		{" Dark ", "dark", true},
		{"sepia", "", false},
	} {
		got, ok := normalizeTheme(tc.raw)
		if got != tc.want || ok != tc.ok {
			t.Errorf("normalizeTheme(%q) = %q, %v; want %q, %v", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestWindowAppearance(t *testing.T) {
	for _, tc := range []struct {
		theme      string
		systemDark bool
		titlebar   windows.Theme
		darkBg     bool
	}{
		{"", false, windows.SystemDefault, false},
		{"", true, windows.SystemDefault, true},
		{"system", true, windows.SystemDefault, true},
		{"light", true, windows.Light, false},
		{"dark", false, windows.Dark, true},
	} {
		titlebar, bg := windowAppearance(tc.theme, tc.systemDark)
		if titlebar != tc.titlebar {
			t.Errorf("windowAppearance(%q, %v) titlebar = %v, want %v", tc.theme, tc.systemDark, titlebar, tc.titlebar)
		}
		want := [3]uint8{0xFA, 0xF9, 0xF7}
		if tc.darkBg {
			want = [3]uint8{0x0E, 0x15, 0x24}
		}
		if bg == nil || [3]uint8{bg.R, bg.G, bg.B} != want || bg.A != 255 {
			t.Errorf("windowAppearance(%q, %v) background = %+v, want opaque %#x", tc.theme, tc.systemDark, bg, want)
		}
	}
}

func TestLoadSettingsTheme(t *testing.T) {
	t.Setenv("GOMAPI_APPDATA_DIR", t.TempDir())
	write := func(body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(settingsPath()), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settingsPath(), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}

	write(`{"mode":"manual"}`)
	if got := loadSettings(); got.Issue != nil || got.Settings.Theme != "" {
		t.Fatalf("absent theme: got %+v, issue %+v; want empty theme and no issue", got.Settings, got.Issue)
	}

	want := defaultAppSettings()
	want.Theme = "dark"
	if err := saveSettings(want); err != nil {
		t.Fatalf("saveSettings: %v", err)
	}
	if got := loadSettings(); got.Issue != nil || got.Settings != want {
		t.Fatalf("round trip: got %+v, issue %+v; want %+v", got.Settings, got.Issue, want)
	}

	write(`{"mode":"manual","theme":"sepia"}`)
	got := loadSettings()
	if got.Issue == nil || got.Issue.Kind != "invalid-theme" {
		t.Fatalf("unsupported theme: issue = %+v, want invalid-theme", got.Issue)
	}
}

// newThemeTestApp returns an App whose settings live in a temp directory.
func newThemeTestApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("GOMAPI_APPDATA_DIR", t.TempDir())
	return NewApp()
}

func TestSetThemePersists(t *testing.T) {
	app := newThemeTestApp(t)

	if err := app.SetTheme("dark"); err != nil {
		t.Fatalf("SetTheme: %v", err)
	}
	if got := app.GetSettings().Theme; got != "dark" {
		t.Errorf("in-memory theme = %q, want dark", got)
	}
	if got := loadSettings(); got.Issue != nil || got.Settings.Theme != "dark" {
		t.Errorf("persisted theme = %q (issue %+v), want dark", got.Settings.Theme, got.Issue)
	}

	for _, invalid := range []string{"", "sepia"} {
		if err := app.SetTheme(invalid); err == nil {
			t.Errorf("SetTheme(%q) = nil, want error", invalid)
		}
	}
	if got := app.GetSettings().Theme; got != "dark" {
		t.Errorf("theme after rejected values = %q, want dark", got)
	}
}

func TestSetThemeKeepsUnusableSettingsFile(t *testing.T) {
	app := newThemeTestApp(t)
	app.settingsMu.Lock()
	app.settingsIssue = &SettingsIssue{Kind: "malformed"}
	app.settingsMu.Unlock()

	if err := app.SetTheme("dark"); err == nil {
		t.Fatal("SetTheme with a settings issue = nil, want error")
	}
	if _, err := os.Stat(settingsPath()); !os.IsNotExist(err) {
		t.Errorf("settings file was written despite the issue (stat err = %v)", err)
	}
}

func TestSaveSettingsValidatesTheme(t *testing.T) {
	app := newThemeTestApp(t)

	if err := app.SaveSettings(AppSettings{Mode: "manual", Theme: "sepia"}); err == nil {
		t.Error("SaveSettings with an unsupported theme = nil, want error")
	}
	if err := app.SaveSettings(AppSettings{Mode: "manual", Theme: "light"}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if got := app.GetSettings().Theme; got != "light" {
		t.Errorf("theme = %q, want light", got)
	}
}
