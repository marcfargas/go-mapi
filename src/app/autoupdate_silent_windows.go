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

// Injectable seams for unit testing without mutating HKLM or launching real msiexec.
var (
	autoUpdateIsPolicyDisabled = isPolicyDisabled
	autoUpdatePolicyChannel    = policyUpdateChannel
	autoUpdateUserChannel      = func() string { return loadSettings().Settings.UpdateChannel }
	autoUpdateOrigin           = update.DefaultLachispaOrigin
	autoUpdateVersion          = func() string { return Version }
	autoUpdateHTTPClient       = func(timeout time.Duration) *http.Client { return &http.Client{Timeout: timeout} }
	autoUpdatePrepareStageDir  = prepareSilentAutoUpdateStageDir
	autoUpdateVerifyMSI        = update.VerifyAuthenticode
	autoUpdateMSIExecPath      = trustedMSIExecPath
	autoUpdateStartMSIExec     = startDetachedMSIExec
	autoUpdateRunAsMSIExec     = shellExecuteRunAs
)

func prepareSilentAutoUpdateStageDir() (string, error) {
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil || programData == "" {
		programData = os.Getenv("ProgramData")
	}
	if programData == "" {
		return "", errors.New("autoupdate: ProgramData path is unavailable")
	}
	return secureAdminStageTree(programData, "go-mapi", "update-stage")
}

func startDetachedMSIExec(msiexecPath string, args ...string) (int, error) {
	cmd := exec.Command(msiexecPath, args...)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	return cmd.Process.Pid, nil
}

// runSilentAutoUpdate implements `go-mapi.exe --update-check-silent`, invoked
// by the `go-mapi Auto Update` SYSTEM Scheduled Task.
//
// Security model:
//   - Respects HKLM\SOFTWARE\Policies\go-mapi\DisableAutoUpdate=1 and DisableUpdateChecks=1.
//   - Fetches latest.yml / edge.yml from updates.lachispa.dev as an untrusted hint.
//   - Downloads the MSI into a SYSTEM-only %ProgramData%\go-mapi\update-stage directory.
//   - Verifies exact byte length, SHA-256, and Windows Authenticode signature.
//   - Launches System32\msiexec.exe /i <msi> /qn /norestart REBOOT=ReallySuppress detached
//     so Windows Installer can replace this running binary cleanly.
func runSilentAutoUpdate(ctx context.Context) error {
	if autoUpdateIsPolicyDisabled("DisableAutoUpdate") || autoUpdateIsPolicyDisabled("DisableUpdateChecks") {
		logInfo("autoupdate: disabled by HKLM policy; skipping")
		return nil
	}

	currentVersion := autoUpdateVersion()
	client := autoUpdateHTTPClient(30 * time.Second)
	manifest, err := update.FetchLachispaManifestForChannel(ctx, client, autoUpdateOrigin, autoUpdatePolicyChannel(), currentVersion)
	if errors.Is(err, update.ErrNoReleaseAvailable) {
		logInfo("autoupdate: no published release available yet")
		return nil
	}
	if err != nil {
		return fmt.Errorf("autoupdate: fetch manifest: %w", err)
	}

	newer, err := update.IsNewerVersion(currentVersion, manifest.Version)
	if err != nil {
		return fmt.Errorf("autoupdate: compare version %s vs %s: %w", currentVersion, manifest.Version, err)
	}
	if !newer {
		logInfo("autoupdate: already up to date (%s >= %s)", currentVersion, manifest.Version)
		return nil
	}

	stageDir, err := autoUpdatePrepareStageDir()
	if err != nil {
		return fmt.Errorf("autoupdate: prepare staging dir: %w", err)
	}
	// Clean up any previously staged MSIs from earlier auto-update runs.
	if entries, err := os.ReadDir(stageDir); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(strings.ToLower(entry.Name()), ".msi") {
				_ = os.Remove(filepath.Join(stageDir, entry.Name()))
			}
		}
	}
	downloadClient := autoUpdateHTTPClient(5 * time.Minute)
	msiPath, err := update.DownloadVerifiedMSI(ctx, downloadClient, manifest, stageDir, autoUpdateVerifyMSI)
	if err != nil {
		return fmt.Errorf("autoupdate: download/verify msi: %w", err)
	}

	msiexecPath, err := autoUpdateMSIExecPath()
	if err != nil {
		_ = os.Remove(msiPath)
		return fmt.Errorf("autoupdate: resolve msiexec: %w", err)
	}
	logPath := filepath.Join(filepath.Dir(stageDir), "update.log")
	pid, err := autoUpdateStartMSIExec(msiexecPath,
		"/i", msiPath,
		"/qn",
		"/norestart",
		"REBOOT=ReallySuppress",
		"/l*v", logPath,
	)
	if err != nil {
		_ = os.Remove(msiPath)
		return fmt.Errorf("autoupdate: start msiexec: %w", err)
	}
	logInfo("autoupdate: launched silent MSI upgrade to %s (pid=%d)", manifest.Version, pid)
	return nil
}

// runInteractiveUACUpdate implements the in-app 1-click "Update now" button:
// fetches latest.yml / edge.yml from updates.lachispa.dev, downloads and verifies
// SHA-256 + Windows Authenticode into a temp staging dir, and launches elevated
// msiexec.exe /i <msi> /passive /norestart via UAC ("runas").
func runInteractiveUACUpdate(ctx context.Context) error {
	if autoUpdateIsPolicyDisabled("DisableUpdateChecks") {
		return errors.New("updates are disabled by organization policy")
	}

	currentVersion := autoUpdateVersion()
	client := autoUpdateHTTPClient(30 * time.Second)
	channel := autoUpdateUserChannel()
	manifest, err := update.FetchLachispaManifestForChannel(ctx, client, autoUpdateOrigin, channel, currentVersion)
	if err != nil {
		return fmt.Errorf("update: fetch manifest: %w", err)
	}
	newer, err := update.IsNewerVersion(currentVersion, manifest.Version)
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
	defer os.RemoveAll(stageDir)

	downloadClient := autoUpdateHTTPClient(5 * time.Minute)
	msiPath, err := update.DownloadVerifiedMSI(ctx, downloadClient, manifest, stageDir, autoUpdateVerifyMSI)
	if err != nil {
		return fmt.Errorf("update: download/verify msi: %w", err)
	}

	msiexecPath, err := autoUpdateMSIExecPath()
	if err != nil {
		return fmt.Errorf("update: resolve msiexec: %w", err)
	}
	exitCode, err := autoUpdateRunAsMSIExec(msiexecPath, fmt.Sprintf(`/i "%s" /passive /norestart`, msiPath))
	if err != nil {
		return fmt.Errorf("update: launch elevated installer: %w", err)
	}
	if exitCode != msiExitSuccess && exitCode != msiExitRebootRequired {
		return fmt.Errorf("update: installer exited with code %d", exitCode)
	}
	return nil
}
