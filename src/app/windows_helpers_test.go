//go:build windows

package main

import (
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestCheckMailClientOverrideInKey(t *testing.T) {
	subkey := fmt.Sprintf(`SOFTWARE\go-mapi-test-override-%d`, time.Now().UnixNano())

	// Missing key -> no override.
	if client, overridden := checkMailClientOverrideInKey(registry.CURRENT_USER, subkey); overridden || client != "" {
		t.Fatalf("missing key = (%q, %v), want (\"\", false)", client, overridden)
	}

	key, _, err := registry.CreateKey(registry.CURRENT_USER, subkey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	t.Cleanup(func() {
		_ = key.Close()
		_ = registry.DeleteKey(registry.CURRENT_USER, subkey)
	})

	// Empty default value -> no override.
	if err := key.SetStringValue("", "   "); err != nil {
		t.Fatal(err)
	}
	if client, overridden := checkMailClientOverrideInKey(registry.CURRENT_USER, subkey); overridden || client != "" {
		t.Fatalf("blank value = (%q, %v), want (\"\", false)", client, overridden)
	}

	// Case-insensitive "go-mapi" -> no override.
	if err := key.SetStringValue("", "Go-MAPI"); err != nil {
		t.Fatal(err)
	}
	if client, overridden := checkMailClientOverrideInKey(registry.CURRENT_USER, subkey); overridden || client != "" {
		t.Fatalf("go-mapi value = (%q, %v), want (\"\", false)", client, overridden)
	}

	// Another client -> override detected.
	if err := key.SetStringValue("", "Microsoft Outlook"); err != nil {
		t.Fatal(err)
	}
	if client, overridden := checkMailClientOverrideInKey(registry.CURRENT_USER, subkey); !overridden || client != "Microsoft Outlook" {
		t.Fatalf("outlook value = (%q, %v), want (\"Microsoft Outlook\", true)", client, overridden)
	}
}

func TestWindowsMachineStartupRegistrationStoreWriteAndDeleteFailClosed(t *testing.T) {
	var store windowsMachineStartupRegistrationStore
	if err := store.Write(`"C:\Program Files\go-mapi\go-mapi.exe" --startup`); err == nil {
		t.Fatal("expected Write to fail closed for machine-owned startup")
	}
	if err := store.Delete(); err == nil {
		t.Fatal("expected Delete to fail closed for machine-owned startup")
	}
}
