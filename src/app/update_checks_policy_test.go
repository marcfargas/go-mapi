//go:build windows

package main

import "testing"

func TestUpdateChecksPolicyStopsFetchesAndOffers(t *testing.T) {
	for _, tc := range []struct {
		name     string
		disabled bool
		fetches  int
	}{
		{"policy set", true, 0},
		{"policy unset", false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tempSettingsEnv(t)
			writeInitialSettings(t, appDataDir(), AppSettings{Mode: "manual", UpdateChecksEnabled: true})
			setUpdateChecksPolicy(t, tc.disabled)
			fetcher := &countingFetcher{
				release: &latestRelease{Version: "3.0.0", ReleaseURL: appUpdateDownloadURL("3.0.0")},
			}
			app := newAppForUpdateTests(t, fetcher, "2.0.0")

			app.runStartupUpdateCheck(app.shutdownCtx)
			if err := app.CheckForUpdatesNow(); err != nil {
				t.Fatalf("CheckForUpdatesNow: %v", err)
			}

			if got := fetcher.callCount(); got != tc.fetches {
				t.Errorf("fetches = %d, want %d", got, tc.fetches)
			}
			state := app.GetUpdateState()
			if state.DisabledByPolicy != tc.disabled || state.Enabled == tc.disabled {
				t.Errorf("state = %+v", state)
			}
			if !app.isUpdateChecksEnabled() {
				t.Error("policy must not overwrite the user preference")
			}
		})
	}
}
