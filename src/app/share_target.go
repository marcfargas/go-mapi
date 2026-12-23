package main

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
)

// The MSI installs this package beside go-mapi.exe. It gives go-mapi-share.exe
// and the Explorer command the identity that Windows 11 requires for the Share
// sheet and the Explorer menu.
const shellPackageFile = "go-mapi-shell.msix"

const (
	ntWorkstation         = 1 // VER_NT_WORKSTATION
	windows11FirstBuild   = 22000
	shellPackageManifest  = "AppxManifest.xml"
	architectureNeutralID = 11 // PROCESSOR_ARCHITECTURE_NEUTRAL
)

// supportsShareTarget is false on Windows 10 and on every Windows Server,
// including Remote Desktop session hosts.
func supportsShareTarget(productType byte, build uint32) bool {
	return productType == ntWorkstation && build >= windows11FirstBuild
}

type shellPackageIdentity struct {
	Name      string `xml:"Name,attr"`
	Publisher string `xml:"Publisher,attr"`
	Version   string `xml:"Version,attr"`
}

func readShellPackageIdentity(path string) (shellPackageIdentity, error) {
	var manifest struct {
		Identity shellPackageIdentity `xml:"Identity"`
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return manifest.Identity, fmt.Errorf("open %s: %w", path, err)
	}
	defer archive.Close()
	file, err := archive.Open(shellPackageManifest)
	if err != nil {
		return manifest.Identity, fmt.Errorf("open manifest in %s: %w", path, err)
	}
	defer file.Close()
	if err := xml.NewDecoder(file).Decode(&manifest); err != nil {
		return manifest.Identity, fmt.Errorf("read manifest in %s: %w", path, err)
	}
	return manifest.Identity, nil
}

// packageVersion packs "major.minor.build.revision" as PACKAGE_VERSION.
func (id shellPackageIdentity) packageVersion() (uint64, error) {
	var major, minor, build, revision uint16
	if _, err := fmt.Sscanf(id.Version, "%d.%d.%d.%d", &major, &minor, &build, &revision); err != nil {
		return 0, fmt.Errorf("package version %q: %w", id.Version, err)
	}
	return uint64(major)<<48 | uint64(minor)<<32 | uint64(build)<<16 | uint64(revision), nil
}
