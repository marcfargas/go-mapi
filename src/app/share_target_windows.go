//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const shellPackageRegistrationTimeout = 2 * time.Minute

// Add-AppxPackage registers for the current user and needs no elevation.
// -ForceUpdateFromAnyVersion covers an edge build replaced by an earlier one.
const registerShellPackageCommand = `$ErrorActionPreference = 'Stop'; ` +
	`Add-AppxPackage -Path $env:GOMAPI_SHELL_PACKAGE -ExternalLocation $env:GOMAPI_SHELL_LOCATION -ForceUpdateFromAnyVersion`

var (
	kernel32Packages               = windows.NewLazySystemDLL("kernel32.dll")
	procPackageFullNameFromId      = kernel32Packages.NewProc("PackageFullNameFromId")
	procPackageFamilyNameFromId    = kernel32Packages.NewProc("PackageFamilyNameFromId")
	procGetPackagesByPackageFamily = kernel32Packages.NewProc("GetPackagesByPackageFamily")
)

// registerShareTarget makes go-mapi available in the Windows 11 Share sheet and
// Explorer menu for the current user. Failure only costs that integration, so it
// is logged and tried again at the next start.
func registerShareTarget(ctx context.Context) {
	version := windows.RtlGetVersion()
	if !supportsShareTarget(version.ProductType, version.BuildNumber) {
		return
	}
	dir, ok := machineInstallDir()
	if !ok {
		return
	}
	registered, err := registerShellPackage(ctx, dir)
	if err != nil {
		logError("share target registration: %v", err)
	} else if registered {
		logInfo("share target registered")
	}
}

// machineInstallDir returns the folder of this executable when it is the one the
// MSI installed. The package is not registered from any other copy of the app.
func machineInstallDir() (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\go-mapi`, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer key.Close()
	installed, _, err := key.GetStringValue("InstallDir")
	if err != nil || installed == "" {
		return "", false
	}
	dir := filepath.Dir(exe)
	return dir, strings.EqualFold(dir, filepath.Clean(installed))
}

// registerShellPackage reports whether it had to register the package in dir.
func registerShellPackage(ctx context.Context, dir string) (bool, error) {
	packagePath := filepath.Join(dir, shellPackageFile)
	identity, err := readShellPackageIdentity(packagePath)
	if err != nil {
		return false, err
	}
	registered, err := identity.registeredForUser()
	if err != nil || registered {
		return false, err
	}
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, shellPackageRegistrationTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(systemDir, `WindowsPowerShell\v1.0\powershell.exe`),
		"-NoProfile", "-NonInteractive", "-Command", registerShellPackageCommand)
	// Windows PowerShell cannot load its Appx module through the module path of
	// a PowerShell 7 parent; without the variable it uses its own.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(strings.ToUpper(entry), "PSMODULEPATH=")
	})
	cmd.Env = append(cmd.Env, "GOMAPI_SHELL_PACKAGE="+packagePath, "GOMAPI_SHELL_LOCATION="+dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if output, err := cmd.CombinedOutput(); err != nil {
		return false, fmt.Errorf("Add-AppxPackage: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return true, nil
}

// packageID is PACKAGE_ID from appmodel.h.
type packageID struct {
	reserved     uint32
	architecture uint32
	version      uint64
	name         *uint16
	publisher    *uint16
	resourceID   *uint16
	publisherID  *uint16
}

// registeredForUser reports whether exactly this version is registered.
func (id shellPackageIdentity) registeredForUser() (bool, error) {
	fullName, familyName, err := id.packageNames()
	if err != nil {
		return false, err
	}
	names, err := packagesInFamily(familyName)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(name, fullName) }), nil
}

func (id shellPackageIdentity) packageNames() (fullName, familyName string, err error) {
	version, err := id.packageVersion()
	if err != nil {
		return "", "", err
	}
	name, err := windows.UTF16PtrFromString(id.Name)
	if err != nil {
		return "", "", err
	}
	publisher, err := windows.UTF16PtrFromString(id.Publisher)
	if err != nil {
		return "", "", err
	}
	pid := packageID{architecture: architectureNeutralID, version: version, name: name, publisher: publisher}
	if fullName, err = packageNameFromID(procPackageFullNameFromId, &pid); err != nil {
		return "", "", err
	}
	familyName, err = packageNameFromID(procPackageFamilyNameFromId, &pid)
	return fullName, familyName, err
}

func packageNameFromID(proc *windows.LazyProc, id *packageID) (string, error) {
	buffer := make([]uint16, 256)
	length := uint32(len(buffer))
	rc, _, _ := proc.Call(uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&length)), uintptr(unsafe.Pointer(&buffer[0])))
	if rc != 0 {
		return "", fmt.Errorf("%s: %w", proc.Name, syscall.Errno(rc))
	}
	return windows.UTF16ToString(buffer), nil
}

// packagesInFamily lists the full names registered for the current user.
func packagesInFamily(family string) ([]string, error) {
	familyName, err := windows.UTF16PtrFromString(family)
	if err != nil {
		return nil, err
	}
	var count, length uint32
	var names []*uint16
	var buffer []uint16
	for {
		var namesPtr **uint16
		var bufferPtr *uint16
		if count > 0 && length > 0 {
			names, buffer = make([]*uint16, count), make([]uint16, length)
			namesPtr, bufferPtr = &names[0], &buffer[0]
		}
		rc, _, _ := procGetPackagesByPackageFamily.Call(uintptr(unsafe.Pointer(familyName)),
			uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(namesPtr)),
			uintptr(unsafe.Pointer(&length)), uintptr(unsafe.Pointer(bufferPtr)))
		if errors.Is(syscall.Errno(rc), windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if rc != 0 {
			return nil, fmt.Errorf("GetPackagesByPackageFamily: %w", syscall.Errno(rc))
		}
		break
	}
	var result []string
	for _, name := range names[:min(int(count), len(names))] {
		result = append(result, windows.UTF16PtrToString(name))
	}
	return result, nil
}
