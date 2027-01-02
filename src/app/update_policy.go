package main

import (
	"net/url"
	"strings"
	"time"

	"github.com/marcfargas/go-mapi/internal/mapi"
	"github.com/marcfargas/go-mapi/internal/mapi/policy"
)

const storeUpdatesURI = "ms-windows-store://downloadsandupdates"

const updatesDisabledGuidance = "Update checks are turned off by your organization."

// Read policy for each operation. Leave the user's check preference out:
// a manual check can bypass an opt-out but never a machine prohibition.
var currentUpdatePolicy = readUpdatePolicy

func resolveUpdatePolicy(s policy.Sources) policy.Policy {
	effective, ignored := policy.Resolve(s)
	if len(ignored) > 0 {
		logInfo("updates: ignored policy fields %q", ignored)
	}
	return effective
}

// applyUpdateChecksPolicy withholds every update offer while the machine policy
// disables update checks. It leaves the user's saved preference untouched.
func applyUpdateChecksPolicy(state UpdateState) UpdateState {
	effective := currentUpdatePolicy()
	if effective.UpdateChannel != "" {
		state.UpdateChannel = effective.UpdateChannel
	}
	if !effective.DisableUpdateChecks {
		return state
	}
	state.DisabledByPolicy = true
	state.Enabled = false
	state.UpdateAvailable = false
	state.InterceptorUpdateAvailable = false
	state.InstallerURL = ""
	state.LatestReleaseURL = ""
	state.UpdateActionURL = ""
	state.UpdateActionLabel = ""
	state.UpdateGuidance = updatesDisabledGuidance
	return state
}

// publicMachineStatus is supplied by a platform-specific, read-only reader.
// A missing or untrusted publication is never evidence of managed updates.
type publicMachineStatus struct {
	Status         mapi.PublicStatusV2
	Identity       mapi.InstalledStatusIdentity
	ServiceRunning bool
	Trusted        bool
}

func effectiveUpdateState(raw UpdateState, channel string, machine publicMachineStatus) UpdateState {
	state := raw
	state.ManagedSystemUpdate = machine.Trusted && mapi.ManagedSystemUpdateEffective(machine.Status, machine.Identity, machine.ServiceRunning, time.Now().UTC())
	if state.ManagedSystemUpdate {
		state.InterceptorUpdateAvailable = false
	}
	state.DistributionChannel = channel
	state.UpdateActionURL = ""
	state.UpdateActionLabel = ""
	state.UpdateGuidance = ""
	switch channel {
	case "standalone":
		if state.UpdateAvailable && !validFixedAppRoute(state.InstallerURL) {
			state.InstallerURL = ""
			state.LatestReleaseURL = ""
		}
		if state.UpdateAvailable && state.InstallerURL != "" {
			state.UpdateActionURL = state.InstallerURL
			if strings.HasSuffix(strings.ToLower(state.InstallerURL), ".msi") {
				state.UpdateActionLabel = "Update now"
			} else {
				state.UpdateActionLabel = "Open download page"
			}
		}
	case "store":
		// Store users use their established Store channel; a standalone
		// installer route is never offered to them.
		state.InstallerURL = ""
		state.LatestReleaseURL = ""
		if state.UpdateAvailable {
			state.UpdateActionURL = storeUpdatesURI
			state.UpdateActionLabel = "Open Microsoft Store updates"
		}
	case "machine":
		state.InstallerURL = ""
		state.LatestReleaseURL = ""
		state.UpdateAvailable = false
		state.InterceptorUpdateAvailable = false
		s := machine.Status
		switch {
		case !machine.Trusted:
			state.UpdateGuidance = "Machine update status is unavailable. Contact your administrator."
		case s.Health == "repair-required" || s.Code == "repair-required":
			state.UpdateGuidance = "The machine installation needs repair. Contact your administrator."
		case s.Code == "reboot-pending":
			state.UpdateGuidance = "A restart is required to finish the machine update."
		case s.Code == "prepared" || s.Code == "handed-off" || s.Code == "still-running":
			state.UpdateGuidance = "The machine installation is updating. New work is temporarily unavailable."
		case s.Updates == "disabled":
			state.UpdateGuidance = "Automatic machine updates are disabled. Contact your administrator for updates."
		case state.ManagedSystemUpdate:
			state.UpdateGuidance = "This machine installation is maintained automatically."
		case s.Capability == "unavailable" || s.Checker == "unavailable" || s.Checker == "offline" || s.Checker == "rejected" || !machine.ServiceRunning:
			state.UpdateGuidance = "Automatic machine maintenance is unavailable. Contact your administrator."
		default:
			state.UpdateGuidance = "This machine installation is maintained by your administrator."
		}
	default:
		state.InstallerURL = ""
		state.LatestReleaseURL = ""
		state.UpdateAvailable = false
		state.InterceptorUpdateAvailable = false
		state.UpdateGuidance = "The installation channel could not be verified. Contact your administrator for update guidance."
	}
	return state
}

func validUpdateActionURL(state UpdateState) bool {
	switch state.DistributionChannel {
	case "standalone":
		return state.UpdateActionURL == state.InstallerURL && validFixedAppRoute(state.UpdateActionURL)
	case "store":
		return state.UpdateActionURL == storeUpdatesURI
	case "":
		// Legacy callers of the tray helper pass its pre-policy snapshot.
		// Production emissions always carry a channel.
		return state.UpdateActionURL == "" && validFixedAppRoute(state.InstallerURL)
	default:
		return false
	}
}

func updateAction(state UpdateState) (label, url string, valid bool) {
	if !validUpdateActionURL(state) {
		return "", "", false
	}
	if state.DistributionChannel == "" {
		return "Download", state.InstallerURL, true
	}
	return state.UpdateActionLabel, state.UpdateActionURL, true
}

// This is a portable mirror of the fixed route guard. The Windows action
// validates the route again immediately before opening the browser.
func validFixedAppRoute(value string) bool {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return false
	}
	parts := strings.Split(u.Path, "/")
	if u.Host == "updates.lachispa.dev" {
		return len(parts) == 5 && parts[1] == "marcfargas" && parts[2] == "go-mapi" && parts[3] == "desktop" && strings.HasPrefix(parts[4], "go-mapi-") && strings.HasSuffix(parts[4], "-x64.msi")
	}
	if u.Host != "go-mapi.app" {
		return false
	}
	return len(parts) == 5 && parts[1] == "downloads" && parts[2] == "app" && mapi.IsStrictReleaseVersion(parts[3]) && parts[4] == "x64"
}
