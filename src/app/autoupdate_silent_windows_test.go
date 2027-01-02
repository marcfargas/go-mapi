//go:build windows

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/marcfargas/go-mapi/internal/mapi/policy"
	"github.com/marcfargas/go-mapi/internal/mapi/update"
)

type autoUpdateTestEnv struct {
	server        *httptest.Server
	stageDir      string
	msiPayload    []byte
	msiSHA256     string
	manifestVer   string
	manifestMode  string // "ok" | "404" | "500"
	requestedURLs []string
}

func setupAutoUpdateTestEnv(t *testing.T, currentVersion, manifestVersion string) *autoUpdateTestEnv {
	t.Helper()
	payload := []byte("fake-signed-msi-payload-v4")
	sum := sha256.Sum256(payload)
	env := &autoUpdateTestEnv{
		stageDir:     filepath.Join(t.TempDir(), "go-mapi", "update-stage"),
		msiPayload:   payload,
		msiSHA256:    hex.EncodeToString(sum[:]),
		manifestVer:  manifestVersion,
		manifestMode: "ok",
	}
	if err := os.MkdirAll(env.stageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	env.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.requestedURLs = append(env.requestedURLs, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, ".msi") {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(env.msiPayload)
			return
		}
		switch env.manifestMode {
		case "404":
			http.NotFound(w, r)
		case "500":
			http.Error(w, "upstream error", http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "text/yaml")
			_, _ = fmt.Fprintf(w,
				"schema: %s\nversion: %s\nmsiUrl: %s/marcfargas/go-mapi/desktop/go-mapi-%s-x64.msi\nsha256: %s\nsizeBytes: %d\n",
				update.LachispaManifestSchema, env.manifestVer, env.server.URL, env.manifestVer, env.msiSHA256, len(env.msiPayload),
			)
		}
	}))
	t.Cleanup(env.server.Close)

	originalMachine := readMachinePolicy
	origUserChannel := autoUpdateUserChannel
	origOrigin := autoUpdateOrigin
	origVersion := autoUpdateVersion
	origHTTPClient := autoUpdateHTTPClient
	origPrepareStageDir := autoUpdatePrepareStageDir
	origVerifyMSI := autoUpdateVerifyMSI
	origMSIExecPath := autoUpdateMSIExecPath
	origStartMSIExec := autoUpdateStartMSIExec
	origRunAsMSIExec := autoUpdateRunAsMSIExec

	t.Cleanup(func() {
		readMachinePolicy = originalMachine
		autoUpdateUserChannel = origUserChannel
		autoUpdateOrigin = origOrigin
		autoUpdateVersion = origVersion
		autoUpdateHTTPClient = origHTTPClient
		autoUpdatePrepareStageDir = origPrepareStageDir
		autoUpdateVerifyMSI = origVerifyMSI
		autoUpdateMSIExecPath = origMSIExecPath
		autoUpdateStartMSIExec = origStartMSIExec
		autoUpdateRunAsMSIExec = origRunAsMSIExec
	})

	readMachinePolicy = func() (policy.Sources, error) { return policy.Sources{}, nil }
	autoUpdateUserChannel = func() string { return "" }
	autoUpdateOrigin = env.server.URL
	autoUpdateVersion = func() string { return currentVersion }
	autoUpdateHTTPClient = func(time.Duration) *http.Client { return env.server.Client() }
	autoUpdatePrepareStageDir = func() (string, error) { return env.stageDir, nil }
	autoUpdateVerifyMSI = func(string) error { return nil }
	autoUpdateMSIExecPath = func() (string, error) { return `C:\Windows\System32\msiexec.exe`, nil }
	autoUpdateStartMSIExec = func(string, ...string) (int, error) { return 4242, nil }
	autoUpdateRunAsMSIExec = func(string, string) (uint32, error) { return msiExitSuccess, nil }

	return env
}

func TestRunSilentAutoUpdateRespectsPolicies(t *testing.T) {
	for _, policyName := range []string{"disable_auto_update", "disable_update_checks"} {
		t.Run(policyName, func(t *testing.T) {
			env := setupAutoUpdateTestEnv(t, "4.0.0", "4.0.1")
			readMachinePolicy = func() (policy.Sources, error) {
				return policy.Sources{MachineRegistry: policy.Values{policyName: true}}, nil
			}
			launched := false
			autoUpdateStartMSIExec = func(string, ...string) (int, error) {
				launched = true
				return 1, nil
			}
			if err := runSilentAutoUpdate(context.Background()); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if launched || len(env.requestedURLs) != 0 {
				t.Fatalf("expected policy %s to skip network and msiexec (launched=%v, urls=%v)", policyName, launched, env.requestedURLs)
			}
		})
	}
}

func TestRunSilentAutoUpdateNoReleaseAndUpToDateAreNoOps(t *testing.T) {
	t.Run("404 no release", func(t *testing.T) {
		env := setupAutoUpdateTestEnv(t, "4.0.0", "4.0.1")
		env.manifestMode = "404"
		launched := false
		autoUpdateStartMSIExec = func(string, ...string) (int, error) {
			launched = true
			return 1, nil
		}
		if err := runSilentAutoUpdate(context.Background()); err != nil {
			t.Fatalf("expected nil on 404, got %v", err)
		}
		if launched {
			t.Fatal("msiexec should not launch on 404")
		}
	})

	t.Run("already up to date", func(t *testing.T) {
		setupAutoUpdateTestEnv(t, "4.0.1", "4.0.1")
		launched := false
		autoUpdateStartMSIExec = func(string, ...string) (int, error) {
			launched = true
			return 1, nil
		}
		if err := runSilentAutoUpdate(context.Background()); err != nil {
			t.Fatalf("expected nil when already up to date, got %v", err)
		}
		if launched {
			t.Fatal("msiexec should not launch when up to date")
		}
	})
}

func TestRunSilentAutoUpdatePurgesOldMSIsAndLaunchesDetached(t *testing.T) {
	env := setupAutoUpdateTestEnv(t, "4.0.0", "4.0.1")
	staleMSI := filepath.Join(env.stageDir, "go-mapi-4.0.0-edge.8-x64.msi")
	if err := os.WriteFile(staleMSI, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	keepNote := filepath.Join(env.stageDir, "keep.txt")
	if err := os.WriteFile(keepNote, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	var gotExec string
	var gotArgs []string
	autoUpdateStartMSIExec = func(msiexecPath string, args ...string) (int, error) {
		gotExec = msiexecPath
		gotArgs = append([]string(nil), args...)
		return 9876, nil
	}

	if err := runSilentAutoUpdate(context.Background()); err != nil {
		t.Fatalf("runSilentAutoUpdate: %v", err)
	}
	if _, err := os.Stat(staleMSI); !os.IsNotExist(err) {
		t.Fatalf("expected stale MSI to be purged, stat err=%v", err)
	}
	if _, err := os.Stat(keepNote); err != nil {
		t.Fatalf("non-MSI file should not be removed: %v", err)
	}
	expectedMSI := filepath.Join(env.stageDir, "go-mapi-4.0.1-x64.msi")
	expectedLog := filepath.Join(filepath.Dir(env.stageDir), "update.log")
	wantArgs := []string{"/i", expectedMSI, "/qn", "/norestart", "REBOOT=ReallySuppress", "/l*v", expectedLog}
	if gotExec != `C:\Windows\System32\msiexec.exe` || !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("msiexec call = (%q, %v), want (%q, %v)", gotExec, gotArgs, `C:\Windows\System32\msiexec.exe`, wantArgs)
	}
}

func TestRunSilentAutoUpdateVerifyFailureAndStartFailureCleanup(t *testing.T) {
	t.Run("authenticode failure never launches msiexec", func(t *testing.T) {
		env := setupAutoUpdateTestEnv(t, "4.0.0", "4.0.1")
		autoUpdateVerifyMSI = func(string) error { return errors.New("bad signature") }
		launched := false
		autoUpdateStartMSIExec = func(string, ...string) (int, error) {
			launched = true
			return 1, nil
		}
		err := runSilentAutoUpdate(context.Background())
		if err == nil || !strings.Contains(err.Error(), "bad signature") {
			t.Fatalf("expected signature error, got %v", err)
		}
		if launched {
			t.Fatal("msiexec must not launch when Authenticode verification fails")
		}
		entries, _ := os.ReadDir(env.stageDir)
		if len(entries) != 0 {
			t.Fatalf("expected empty stage dir after verification failure, got %v", entries)
		}
	})

	t.Run("msiexec start failure removes staged msi", func(t *testing.T) {
		env := setupAutoUpdateTestEnv(t, "4.0.0", "4.0.1")
		autoUpdateStartMSIExec = func(string, ...string) (int, error) {
			return 0, errors.New("create process failed")
		}
		err := runSilentAutoUpdate(context.Background())
		if err == nil || !strings.Contains(err.Error(), "create process failed") {
			t.Fatalf("expected start error, got %v", err)
		}
		entries, _ := os.ReadDir(env.stageDir)
		if len(entries) != 0 {
			t.Fatalf("expected staged msi removed after start failure, got %v", entries)
		}
	})
}

func TestRunInteractiveUACUpdatePoliciesExitCodesAndCleanup(t *testing.T) {
	t.Run("disabled by policy", func(t *testing.T) {
		setupAutoUpdateTestEnv(t, "4.0.0", "4.0.1")
		setUpdateChecksPolicy(t, true)
		err := runInteractiveUACUpdate(context.Background())
		if err == nil || !strings.Contains(err.Error(), "organization policy") {
			t.Fatalf("expected policy error, got %v", err)
		}
	})

	for _, tc := range []struct {
		name     string
		exitCode uint32
		runErr   error
		wantErr  bool
	}{
		{"success 0", msiExitSuccess, nil, false},
		{"reboot required 3010", msiExitRebootRequired, nil, false},
		{"installer failed 1603", 1603, nil, true},
		{"uac cancelled", 0, errors.New("cancelled by user"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupAutoUpdateTestEnv(t, "4.0.0", "4.0.1")
			var capturedStageDir string
			var capturedArgs string
			autoUpdateRunAsMSIExec = func(msiexecPath, args string) (uint32, error) {
				capturedArgs = args
				// Extract quoted MSI path from `/i "<path>" /passive /norestart`.
				parts := strings.Split(args, `"`)
				if len(parts) >= 2 {
					capturedStageDir = filepath.Dir(parts[1])
				}
				return tc.exitCode, tc.runErr
			}
			err := runInteractiveUACUpdate(context.Background())
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.name, err)
			}
			if !strings.Contains(capturedArgs, "/passive /norestart") {
				t.Fatalf("expected /passive /norestart args, got %q", capturedArgs)
			}
			if capturedStageDir != "" {
				if _, statErr := os.Stat(capturedStageDir); !os.IsNotExist(statErr) {
					t.Fatalf("expected temp staging dir %q to be cleaned up, stat err=%v", capturedStageDir, statErr)
				}
			}
		})
	}
}

func TestMachinePolicyChannelForInstall(t *testing.T) {
	for name, run := range map[string]func(context.Context) error{"silent": runSilentAutoUpdate, "interactive": runInteractiveUACUpdate} {
		t.Run(name, func(t *testing.T) {
			env := setupAutoUpdateTestEnv(t, "4.1.1", "4.1.1")
			readMachinePolicy = func() (policy.Sources, error) {
				return policy.Sources{MachineRegistry: policy.Values{"update_channel": "edge"}}, nil
			}
			autoUpdateUserChannel = func() string { t.Fatal("unexpected preference lookup"); return "stable" }
			if err := run(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(env.requestedURLs) != 2 || !strings.HasSuffix(env.requestedURLs[0], "/edge.yml") {
				t.Fatalf("feeds: %v", env.requestedURLs)
			}
		})
	}
}

func TestSilentUpdateSkipsUnreadablePolicy(t *testing.T) {
	env := setupAutoUpdateTestEnv(t, "4.1.1", "4.1.1")
	readMachinePolicy = func() (policy.Sources, error) { return policy.Sources{}, os.ErrPermission }
	if err := runSilentAutoUpdate(context.Background()); err != nil || len(env.requestedURLs) > 0 {
		t.Fatalf("feeds: %v, error: %v", env.requestedURLs, err)
	}
}

func TestSilentUpdateIgnoresUntrustedFileButKeepsRegistry(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("disabled=%t", disabled), func(t *testing.T) {
			env := setupAutoUpdateTestEnv(t, "4.1.1", "4.1.1")
			readMachinePolicy = func() (policy.Sources, error) {
				return policy.Sources{MachineRegistry: policy.Values{"disable_update_checks": disabled}}, fmt.Errorf("policy.json: %w", policy.ErrUntrusted)
			}
			if err := runSilentAutoUpdate(context.Background()); err != nil {
				t.Fatal(err)
			}
			if (len(env.requestedURLs) == 0) != disabled {
				t.Fatalf("feeds: %v", env.requestedURLs)
			}
		})
	}
}

func TestStageReadGrantOnlyOnSharedRoot(t *testing.T) {
	const protected = "O:SYG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	if got := stageDirectorySDDL([]string{"go-mapi"}); got != protected+"(A;;FR;;;BU)" {
		t.Fatalf("shared root: %s", got)
	}
	for _, path := range [][]string{{"go-mapi", "update-stage"}, {"go-mapi", "admin-installer"}, {"go-mapi", "admin-installer", "4.1.1"}, {"other"}} {
		if got := stageDirectorySDDL(path); got != protected {
			t.Errorf("%v: %s", path, got)
		}
	}
}
