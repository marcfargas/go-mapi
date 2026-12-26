//go:build windows && !bindings

package main

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestDetachWorkingDirPlatformUsesSystemDirectory(t *testing.T) {
	want, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatalf("GetSystemDirectory: %v", err)
	}
	var got string
	if err := detachWorkingDirPlatform(func(dir string) error {
		got = dir
		return nil
	}); err != nil {
		t.Fatalf("detachWorkingDirPlatform: %v", err)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("chdir target %q is not absolute", got)
	}
	if !strings.EqualFold(got, want) {
		t.Fatalf("chdir target %q, want %q", got, want)
	}
}
