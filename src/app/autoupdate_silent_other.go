//go:build !windows

package main

import (
	"context"
	"errors"
)

func isPolicyDisabled(string) bool { return false }

func runSilentAutoUpdate(context.Context) error {
	return errors.New("silent auto-update is only supported on Windows")
}

func runInteractiveUACUpdate(context.Context) error {
	return errors.New("interactive UAC update is only supported on Windows")
}
