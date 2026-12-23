package mapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSingleMSIContract(t *testing.T) {
	pkgBytes, err := os.ReadFile(filepath.Join("..", "..", "src", "installer", "msi", "Package.wxs"))
	if err != nil {
		t.Fatalf("read Package.wxs: %v", err)
	}
	pkg := string(pkgBytes)

	required := []string{
		`UpgradeCode="2E050A24-94A2-4FC9-B176-C5CCC1225FE6"`,
		`B3C97B33-3F10-47CA-9FA7-24EE3B75E325`,
		`Schedule="afterInstallInitialize"`,
		`LEGACY_NSIS_INSTALLED`,
		`MSIRMSHUTDOWN`,
		`util:CloseApplication`,
		`LaunchGoMapi`,
		`interceptor\$(var.ProductVersion)\%PROCESSOR_ARCHITECTURE%\go-mapi.dll`,
		`PreviousMailClient`,
		`RestorePreviousMailClient`,
		`System.AppUserModel.ID`,
		`--update-check-silent`,
		`AUTOUPDATE`,
		`AUTOSTART`,
		`go-mapi-share.exe`,
		`go-mapi-shell.msix`,
		`UnregisterShellPackage`,
	}
	for _, token := range required {
		if !strings.Contains(pkg, token) {
			t.Errorf("Package.wxs missing required v4 single-MSI contract element %q", token)
		}
	}

	forbidden := []string{
		"mailto",
		"UserChoice",
		"go-mapi-service",
		"AdminMigration",
		"SuiteAppStop",
		"DLLPathEx",
		"MSIInstallOnWTS",
	}
	for _, token := range forbidden {
		if strings.Contains(pkg, token) {
			t.Errorf("Package.wxs must not contain forbidden token %q", token)
		}
	}
}

func TestReleaseWorkflowProducesSingleMSIAndLachispaManifest(t *testing.T) {
	wfBytes, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatalf("read release.yml: %v", err)
	}
	wf := string(wfBytes)
	for _, token := range []string{
		"src/installer/msi/build.ps1",
		"go-mapi-update-v1",
		"updates.lachispa.dev/marcfargas/go-mapi/desktop/",
		"latest.yml",
		"edge.yml",
		"SHA256SUMS.txt",
		"wingetcreate",
	} {
		if !strings.Contains(wf, token) {
			t.Errorf("release.yml missing required token %q", token)
		}
	}
}
