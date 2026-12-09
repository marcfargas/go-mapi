package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The per-user executable may query the WebView2 runtime registry, but must
// never regain machine registration, elevation, or installer behavior.
func TestUserComponentHasNoMachineScopeOperations(t *testing.T) {
	forbidden := []string{
		"--update-check-silent", "updatesStagingDir", "ProgramData", "RunAs", "MAPIRegister", "src/interceptor/", "src/installer/",
		// The user app may use HKLM only for WebView2 detection, and that
		// probe must stay query-only. Any registry mutation or generic write
		// capability belongs to the elevated interceptor installer.
		"registry.CreateKey", "registry.SetStringValue", "registry.SetExpandStringValue", "registry.SetDWordValue", "registry.SetQWordValue", "registry.DeleteKey", ".DeleteValue",
		"registry.SET_VALUE", "registry.WRITE", "registry.ALL_ACCESS", "registry.KEY_WRITE", "syscall.KEY_WRITE", "windows.KEY_WRITE",
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	webViewCheck, err := os.ReadFile("webview2_check.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(webViewCheck), "registry.OpenKey(p.root, p.path, registry.QUERY_VALUE)") {
		t.Error("WebView2 registry probing must remain query-only")
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, token := range forbidden {
			// The single-MSI v4 app owns --update-check-silent and 1-click UAC
			// updates confined to main.go and autoupdate_silent_windows.go.
			if (file == "main.go" || file == "autoupdate_silent_windows.go") && (token == "--update-check-silent" || token == "ProgramData" || token == "RunAs") {
				continue
			}
			// The user app deliberately owns the narrowly scoped, verified
			// elevation handoff to the separately installed administrator MSI.
			// Its protected ProgramData staging and ShellExecute "runas" use must
			// remain confined to this one implementation file.
			if file == "admin_elevation_windows.go" && (token == "ProgramData" || token == "RunAs") {
				continue
			}
			// The v4 app may inspect the resident service's public status
			// under ProgramData. The focused test below confines this to
			// read-only, no-follow opening of the fixed status file.
			if file == "public_status_windows.go" && token == "ProgramData" {
				continue
			}
			// The standalone app owns exactly one current-user Startup Apps
			// registration. Keep the generic registry-write ban for every other
			// app file; the focused assertion below constrains this exception.
			if file == "startup_windows.go" && (token == "registry.CreateKey" || token == "registry.SET_VALUE" || token == ".DeleteValue") {
				continue
			}
			if strings.Contains(string(data), token) {
				t.Errorf("%s contains forbidden component-boundary token %q", file, token)
			}
		}
	}
	commands, err := os.ReadFile(filepath.Join("..", "..", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(commands), "\n") {
		if !strings.Contains(line, ":app") {
			continue
		}
		// The scoped standalone installer is part of this component. Reject
		// only coupling to the admin/interceptor graph or the legacy combined
		// installer entrypoint.
		for _, token := range []string{"interceptor", "build:installer", "src/installer", "build:admin", "elevation"} {
			if strings.Contains(strings.ToLower(line), token) {
				t.Errorf("app command couples to admin component: %s", line)
			}
		}
	}
}

func TestPublicStatusConsumerStaysReadOnly(t *testing.T) {
	data, err := os.ReadFile("public_status_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{
		"folderIDProgramData", "status-v2.json", "windows.OPEN_EXISTING", "windows.FILE_SHARE_READ",
		"windows.FILE_FLAG_OPEN_REPARSE_POINT", "windows.GetSecurityInfo", "mapi.DecodePublicStatusV2",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("read-only public status consumer missing %q", want)
		}
	}
	for _, forbidden := range []string{
		"os.Mkdir", "os.OpenFile", "windows.CreateDirectory", "windows.SetSecurityInfo", "windows.WriteFile",
		"windows.CREATE_ALWAYS", "windows.OPEN_ALWAYS", "windows.TRUNCATE_EXISTING", "windows.FILE_OPEN_IF",
		"registry.CreateKey", "registry.SetStringValue", "registry.DeleteKey",
	} {
		if strings.Contains(content, forbidden) {
			t.Errorf("read-only public status consumer contains mutation surface %q", forbidden)
		}
	}
}

func TestAdminElevationHandoffStaysNarrowlyScoped(t *testing.T) {
	data, err := os.ReadFile("admin_elevation_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{"secureAdminStageTree", "shellExecuteRunAs", "--install-admin-component", "msiexec.exe"} {
		if !strings.Contains(content, want) {
			t.Errorf("admin elevation handoff missing %q", want)
		}
	}
}

func TestStandaloneStartupRegistrationStaysPerUserAndLimited(t *testing.T) {
	data, err := os.ReadFile("startup_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{
		"standaloneStartupKey", `Software\Microsoft\Windows\CurrentVersion\Run`,
		"registry.CURRENT_USER", "registry.SET_VALUE", "userStartupTaskID",
		`fmt.Sprintf(` + "`" + `"%s" --startup` + "`" + `, filepath.Clean(s.exePath))`,
	} {
		if !strings.Contains(content, want) {
			t.Errorf("startup registration missing %q", want)
		}
	}
	for _, forbidden := range []string{"schtasks.exe", "TASK_RUNLEVEL_HIGHEST", "registry.LOCAL_MACHINE", "HKEY_LOCAL_MACHINE"} {
		if strings.Contains(content, forbidden) {
			t.Errorf("startup registration contains machine/elevated token %q", forbidden)
		}
	}
}

func TestMachineStartupRegistrationIsReadOnly(t *testing.T) {
	data, err := os.ReadFile("startup_machine_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{"registry.LOCAL_MACHINE", "registry.QUERY_VALUE", "machineStartupValue"} {
		if !strings.Contains(content, want) {
			t.Errorf("machine startup registration missing %q", want)
		}
	}
	for _, forbidden := range []string{"registry.CreateKey", "registry.SET_VALUE", "registry.CURRENT_USER", "DeleteValue", "SetStringValue"} {
		if strings.Contains(content, forbidden) {
			t.Errorf("machine startup registration contains mutating token %q", forbidden)
		}
	}
}
