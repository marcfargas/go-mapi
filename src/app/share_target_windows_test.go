//go:build windows

package main

import (
	"context"
	"os"
	"testing"
)

// Runs after tests/installed-share/Test-InstalledShare.ps1 installed the MSI on
// a disposable machine. It registers a real package for the current user.
func TestRegisterInstalledShellPackage(t *testing.T) {
	dir := os.Getenv("GOMAPI_TEST_INSTALLED_DIR")
	if dir == "" {
		t.Skip("GOMAPI_TEST_INSTALLED_DIR is not set")
	}
	for attempt, want := range []bool{true, false} {
		registered, err := registerShellPackage(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		if registered != want {
			t.Fatalf("attempt %d: registered = %v, want %v", attempt+1, registered, want)
		}
	}
}

func TestShellPackageNames(t *testing.T) {
	fullName, familyName, err := shellPackageIdentity{
		Name:      "Example.Shell",
		Publisher: "CN=Microsoft Corporation, O=Microsoft Corporation, L=Redmond, S=Washington, C=US",
		Version:   "4.1.2.65535",
	}.packageNames()
	if err != nil {
		t.Fatal(err)
	}
	if fullName != "Example.Shell_4.1.2.65535_neutral__8wekyb3d8bbwe" || familyName != "Example.Shell_8wekyb3d8bbwe" {
		t.Fatalf("names = %q, %q", fullName, familyName)
	}
}
