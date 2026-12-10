//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/marcfargas/go-mapi/internal/mapi/update"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	goMapiPoliciesKeyPath = `SOFTWARE\Policies\go-mapi`
	msiExitSuccess        = 0
	msiExitRebootRequired = 3010
	msiExitBusy           = 1618
)

// isPolicyDisabled reads a DWORD enterprise policy under HKLM\SOFTWARE\Policies\go-mapi.
func isPolicyDisabled(valueName string) bool {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, goMapiPoliciesKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	val, _, err := key.GetIntegerValue(valueName)
	return err == nil && val == 1
}

// policyUpdateChannel reads an optional REG_SZ UpdateChannel ("stable" | "edge")
// override from HKLM\SOFTWARE\Policies\go-mapi. Empty means infer from Version.
func policyUpdateChannel() string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, goMapiPoliciesKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	val, _, err := key.GetStringValue("UpdateChannel")
	if err != nil {
		return ""
	}
	ch := strings.ToLower(strings.TrimSpace(val))
	if ch == update.LachispaChannelStable || ch == update.LachispaChannelEdge {
		return ch
	}
	return ""
}

// runSilentAutoUpdate implements `go-mapi.exe --update-check-silent`, invoked
// by the `go-mapi Auto Update` SYSTEM Scheduled Task.
//
// Security model:
//   - Respects HKLM\SOFTWARE\Policies\go-mapi\DisableAutoUpdate=1 and DisableUpdateChecks=1.
//   - Fetches latest.json from updates.lachispa.dev as an untrusted hint.
//   - Downloads the MSI into a SYSTEM-only %ProgramData%\go-mapi\update-stage directory.
//   - Verifies exact byte length, SHA-256, and Windows Authenticode signature.
//   - Runs System32\msiexec.exe /i <msi> /qn /norestart REBOOT=ReallySuppress.
//   - Treats exit codes 0 (ok), 3010 (reboot pending), and 1618 (MSI busy) as non-fatal.
func runSilentAutoUpdate(ctx context.Context) error {
	if isPolicyDisabled("DisableAutoUpdate") || isPolicyDisabled("DisableUpdateChecks") {
		logInfo("autoupdate: disabled by HKLM policy; skipping")
		return nil
	}

	client := &http.Client{Timeout: 30 * time.Second}
	manifest, err := update.FetchLachispaManifestForChannel(ctx, client, update.DefaultLachispaOrigin, policyUpdateChannel(), Version)
	if errors.Is(err, update.ErrNoReleaseAvailable) {
		logInfo("autoupdate: no published release available yet")
		return nil
	}
	if err != nil {
		return fmt.Errorf("autoupdate: fetch manifest: %w", err)
	}

	newer, err := update.IsNewerVersion(Version, manifest.Version)
	if err != nil {
		return fmt.Errorf("autoupdate: compare version %s vs %s: %w", Version, manifest.Version, err)
	}
	if !newer {
		logInfo("autoupdate: already up to date (%s >= %s)", Version, manifest.Version)
		return nil
	}

	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil || programData == "" {
		programData = os.Getenv("ProgramData")
	}
	if programData == "" {
		return errors.New("autoupdate: ProgramData path is unavailable")
	}
	stageDir, err := secureAdminStageTree(programData, "go-mapi", "update-stage")
	if err != nil {
		return fmt.Errorf("autoupdate: prepare staging dir: %w", err)
	}
	downloadClient := &http.Client{Timeout: 5 * time.Minute}
	msiPath, err := update.DownloadVerifiedMSI(ctx, downloadClient, manifest, stageDir, update.VerifyAuthenticode)
	if err != nil {
		return fmt.Errorf("autoupdate: download/verify msi: %w", err)
	}
	defer os.Remove(msiPath)

	msiexecPath, err := trustedMSIExecPath()
	if err != nil {
		return fmt.Errorf("autoupdate: resolve msiexec: %w", err)
	}
	logPath := filepath.Join(filepath.Dir(stageDir), "update.log")
	cmd := exec.CommandContext(ctx, msiexecPath,
		"/i", msiPath,
		"/qn",
		"/norestart",
		"REBOOT=ReallySuppress",
		"/l*v", logPath,
	)
	runErr := cmd.Run()
	if runErr == nil {
		logInfo("autoupdate: installed %s cleanly", manifest.Version)
		return nil
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		switch exitErr.ExitCode() {
		case msiExitSuccess, msiExitRebootRequired:
			logInfo("autoupdate: installed %s (exit=%d, reboot optional)", manifest.Version, exitErr.ExitCode())
			return nil
		case msiExitBusy:
			logInfo("autoupdate: Windows Installer busy (1618); will retry next run")
			return nil
		}
	}
	return fmt.Errorf("autoupdate: msiexec failed: %w", runErr)
}

// runInteractiveUACUpdate implements the in-app 1-click "Update now" button:
// fetches latest.json from updates.lachispa.dev, downloads and verifies SHA-256
// + Windows Authenticode into a temp staging dir, and launches elevated
// msiexec.exe /i <msi> /passive /norestart via UAC ("runas").
func runInteractiveUACUpdate(ctx context.Context) error {
	if isPolicyDisabled("DisableUpdateChecks") {
		return errors.New("updates are disabled by organization policy")
	}

	client := &http.Client{Timeout: 30 * time.Second}
	channel := loadSettings().Settings.UpdateChannel
	manifest, err := update.FetchLachispaManifestForChannel(ctx, client, update.DefaultLachispaOrigin, channel, Version)
	if err != nil {
		return fmt.Errorf("update: fetch manifest: %w", err)
	}
	newer, err := update.IsNewerVersion(Version, manifest.Version)
	if err != nil {
		return fmt.Errorf("update: compare version: %w", err)
	}
	if !newer {
		return nil
	}

	stageDir, err := os.MkdirTemp("", "go-mapi-update-*")
	if err != nil {
		return fmt.Errorf("update: create staging dir: %w", err)
	}
	downloadClient := &http.Client{Timeout: 5 * time.Minute}
	msiPath, err := update.DownloadVerifiedMSI(ctx, downloadClient, manifest, stageDir, update.VerifyAuthenticode)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		return fmt.Errorf("update: download/verify msi: %w", err)
	}

	msiexecPath, err := trustedMSIExecPath()
	if err != nil {
		_ = os.RemoveAll(stageDir)
		return fmt.Errorf("update: resolve msiexec: %w", err)
	}
	exitCode, err := shellExecuteRunAs(msiexecPath, fmt.Sprintf(`/i "%s" /passive /norestart`, msiPath))
	if err != nil {
		return fmt.Errorf("update: launch elevated installer: %w", err)
	}
	if exitCode != msiExitSuccess && exitCode != msiExitRebootRequired {
		return fmt.Errorf("update: installer exited with code %d", exitCode)
	}
	return nil
}
