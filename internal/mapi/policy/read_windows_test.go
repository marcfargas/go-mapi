package policy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestMachinePolicyACL(t *testing.T) {
	for _, tc := range []struct {
		sddl   string
		accept bool
	}{
		{"O:SYG:SYD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FR;;;BU)", true},
		{"O:BAG:SYD:P(A;;GR;;;AU)(A;;GA;;;BA)", true},
		{"O:BUG:SYD:P(A;;FA;;;SY)", false},
		{"O:SYG:SYD:NO_ACCESS_CONTROL", false},
		{"O:SYG:SYD:(A;;GW;;;BU)", false},
		{"O:SYG:SYD:(A;;WD;;;BU)", false},
		{"O:SYG:SYD:(A;;0x40;;;AU)", false},
	} {
		sd, err := windows.SecurityDescriptorFromString(tc.sddl)
		if err != nil {
			t.Fatal(err)
		}
		if got := verifyACL(sd); (got == nil) != tc.accept {
			t.Errorf("%s: %v", tc.sddl, got)
		}
	}
}

func TestMachinePolicyRejectsLink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip(err)
	}
	if f, err := openProtected(link, true); !errors.Is(err, ErrUntrusted) {
		if f != nil {
			f.Close()
		}
		t.Fatalf("directory link: %v", err)
	}
}

func TestPolicyFile(t *testing.T) {
	v, err := readJSON(strings.NewReader("\xef\xbb\xbf" + `{"theme":"dark"}`))
	if err != nil || v["theme"] != "dark" {
		t.Fatalf("UTF-8: %v %v", v, err)
	}
	for _, input := range []string{"null", "[1]", `{"mode":`, "{}" + strings.Repeat(" ", 65535)} {
		if _, err := readJSON(strings.NewReader(input)); err == nil {
			t.Error("accepted invalid policy")
		}
	}
}

func TestRegistryMapping(t *testing.T) {
	path := fmt.Sprintf(`Software\go-mapi-policy-test-%d`, os.Getpid())
	k, existing, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil || existing {
		t.Fatal("creating isolated key", err)
	}
	defer registry.DeleteKey(registry.CURRENT_USER, path)
	defer k.Close()
	if err = k.SetStringValue("UpdateChannel", " EDGE "); err != nil {
		t.Fatal(err)
	}
	if err = k.SetDWordValue("DisableUpdateChecks", 1); err != nil {
		t.Fatal(err)
	}
	if err = k.SetDWordValue("DisableAutoUpdate", 0); err != nil {
		t.Fatal(err)
	}
	if err = k.SetStringValue("FutureSetting", "ignored"); err != nil {
		t.Fatal(err)
	}
	got, ignored := Resolve(Sources{MachineRegistry: registryValues(k)})
	if got.UpdateChannel != "edge" || !got.DisableUpdateChecks || got.DisableAutoUpdate || len(ignored) != 1 || ignored[0] != "machine_registry.unknown:FutureSetting" {
		t.Fatalf("got %+v, ignored %v", got, ignored)
	}

	for _, name := range []string{"DisableAutoUpdate", "DisableUpdateChecks"} {
		if err = k.SetQWordValue(name, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err = k.SetExpandStringValue("UpdateChannel", " STABLE "); err != nil {
		t.Fatal(err)
	}
	got, _ = Resolve(Sources{MachineRegistry: registryValues(k)})
	if got.UpdateChannel != "stable" || !got.DisableUpdateChecks || !got.DisableAutoUpdate {
		t.Fatalf("legacy registry values: %+v", got)
	}
}
