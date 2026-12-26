//go:build windows && !bindings

package main

import "golang.org/x/sys/windows"

func detachWorkingDirPlatform(chdir func(string) error) error {
	return detachWorkingDirWith(windows.GetSystemDirectory, chdir)
}
