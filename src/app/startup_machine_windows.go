//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const (
	singleMSIMachineStartupValue = `go-mapi`
	machineStartupValue          = `go-mapi-user-machine-v4`
)

// The single MSI owns HKLM startup. The interactive process can only observe
// its registration; per-user opt-out is enforced before queue startup.
type windowsMachineStartupRegistrationStore struct{}

func (windowsMachineStartupRegistrationStore) Read() (string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, standaloneStartupKey, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	if value, _, err := key.GetStringValue(singleMSIMachineStartupValue); err == nil {
		return value, nil
	}
	value, _, err := key.GetStringValue(machineStartupValue)
	return value, err
}

func (windowsMachineStartupRegistrationStore) Write(string) error {
	return errors.New("machine startup is owned by the suite MSI")
}

func (windowsMachineStartupRegistrationStore) Delete() error {
	return errors.New("machine startup is owned by the suite MSI")
}
