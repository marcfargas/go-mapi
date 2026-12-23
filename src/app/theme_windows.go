//go:build windows

package main

import "golang.org/x/sys/windows/registry"

// systemUsesDarkTheme reports whether Windows is set to the dark app theme.
// It only chooses the startup background for the "system" preference; live
// changes are followed by the frontend and the Wails system-default titlebar.
func systemUsesDarkTheme() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	light, _, err := key.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}
