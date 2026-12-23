package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

const (
	themeSystem = "system"
	themeLight  = "light"
	themeDark   = "dark"
)

// normalizeTheme accepts the persisted theme preference. The empty string is
// valid and means "follow the system", so settings files written before the
// field existed keep loading.
func normalizeTheme(raw string) (string, bool) {
	theme := strings.ToLower(strings.TrimSpace(raw))
	switch theme {
	case "", themeSystem, themeLight, themeDark:
		return theme, true
	}
	return "", false
}

// windowAppearance maps the theme preference to the native titlebar theme and
// the window/WebView2 background used until the frontend paints. The colours
// are the light and dark --c-surface tokens of frontend/src/lib/styles.css.
func windowAppearance(theme string, systemDark bool) (windows.Theme, *options.RGBA) {
	titlebar := windows.SystemDefault
	dark := systemDark
	switch theme {
	case themeLight:
		titlebar, dark = windows.Light, false
	case themeDark:
		titlebar, dark = windows.Dark, true
	}
	if dark {
		return titlebar, options.NewRGB(0x1F, 0x1F, 0x1F)
	}
	return titlebar, options.NewRGB(0xFF, 0xFF, 0xFF)
}

// SetTheme persists the theme preference ("system", "light" or "dark"). The
// frontend applies it to the page and the native window; the saved value
// selects the startup appearance on the next launch. Wails binding (UI
// thread), so it keeps the single-writer invariant of saveSettings.
func (a *App) SetTheme(theme string) error {
	normalized, ok := normalizeTheme(theme)
	if !ok || normalized == "" {
		return fmt.Errorf("settings: invalid theme %q", theme)
	}
	finish, err := a.beginMachineOperation(context.Background())
	if err != nil {
		return err
	}
	defer finish()
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	if a.settingsIssue != nil {
		// The file on disk is unusable and has no valid mode to write back;
		// the user repairs it first so it is never replaced implicitly.
		return errors.New("settings: repair settings before changing the theme")
	}
	s := a.settings
	s.Theme = normalized
	if err := saveSettings(s); err != nil {
		return fmt.Errorf("settings: persist theme: %w", err)
	}
	a.settings = s
	return nil
}
