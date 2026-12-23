package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestSupportsShareTargetOnlyOnWindows11Desktop(t *testing.T) {
	const ntServer = 3
	for _, tc := range []struct {
		name        string
		productType byte
		build       uint32
		want        bool
	}{
		{"Windows 10 22H2", ntWorkstation, 19045, false},
		{"Windows 11 21H2", ntWorkstation, 22000, true},
		{"Windows 11 24H2", ntWorkstation, 26100, true},
		{"Windows Server 2022", ntServer, 20348, false},
		{"Windows Server 2025", ntServer, 26100, false},
	} {
		if got := supportsShareTarget(tc.productType, tc.build); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestReadShellPackageIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), shellPackageFile)
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	entry, err := writer.Create(shellPackageManifest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte(`<Package xmlns="http://schemas.microsoft.com/appx/manifest/foundation/windows10">
  <Identity Name="Example.Shell" Publisher="CN=Example &amp; Co, C=ES" Version="4.1.2.65535" ProcessorArchitecture="neutral" />
</Package>`)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := readShellPackageIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	want := shellPackageIdentity{Name: "Example.Shell", Publisher: "CN=Example & Co, C=ES", Version: "4.1.2.65535"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	version, err := got.packageVersion()
	if err != nil || version != 0x000400010002FFFF {
		t.Fatalf("packageVersion = %#x, %v", version, err)
	}
	if _, err := (shellPackageIdentity{Version: "4.1"}).packageVersion(); err == nil {
		t.Error("an incomplete version was accepted")
	}
	if _, err := readShellPackageIdentity(filepath.Join(t.TempDir(), "missing.msix")); err == nil {
		t.Error("a missing package was accepted")
	}
}
