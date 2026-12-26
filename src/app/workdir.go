package main

import (
	"errors"
	"fmt"
	"os"
)

// detachWorkingDirWith switches the process working directory to the path
// returned by targetDir so go-mapi.exe does not hold an open directory handle
// on its install folder during MSI uninstall.
func detachWorkingDirWith(targetDir func() (string, error), chdir func(string) error) error {
	dir, err := targetDir()
	if err != nil {
		return fmt.Errorf("resolve working directory: %w", err)
	}
	if dir == "" {
		return errors.New("resolve working directory: empty path")
	}
	if err := chdir(dir); err != nil {
		return fmt.Errorf("chdir %q: %w", dir, err)
	}
	return nil
}

// detachWorkingDir is called early in main() (not init(), so go test retains
// its package working directory).
func detachWorkingDir() {
	if err := detachWorkingDirPlatform(os.Chdir); err != nil {
		logError("detach working directory: %v", err)
	}
}
