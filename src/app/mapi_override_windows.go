//go:build windows

package main

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// checkHKCUMailClientOverride detects if the current user has a per-user
// HKCU\SOFTWARE\Clients\Mail default that shadows the machine-wide HKLM
// go-mapi Simple MAPI registration (a common cause of "Send to" still opening
// another client). Query-only.
func checkHKCUMailClientOverride() (string, bool) {
	return checkMailClientOverrideInKey(registry.CURRENT_USER, `SOFTWARE\Clients\Mail`)
}

func checkMailClientOverrideInKey(root registry.Key, subkey string) (string, bool) {
	key, err := registry.OpenKey(root, subkey, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer key.Close()
	val, _, err := key.GetStringValue("")
	if err != nil {
		return "", false
	}
	val = strings.TrimSpace(val)
	if val == "" || strings.EqualFold(val, "go-mapi") {
		return "", false
	}
	return val, true
}
