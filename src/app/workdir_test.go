package main

import (
	"errors"
	"strings"
	"testing"
)

func TestDetachWorkingDirWithSuccess(t *testing.T) {
	var got string
	err := detachWorkingDirWith(
		func() (string, error) { return `C:\Windows\System32`, nil },
		func(dir string) error {
			got = dir
			return nil
		},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != `C:\Windows\System32` {
		t.Fatalf("chdir called with %q, want %q", got, `C:\Windows\System32`)
	}
}

func TestDetachWorkingDirWithTargetError(t *testing.T) {
	chdirCalled := false
	err := detachWorkingDirWith(
		func() (string, error) { return "", errors.New("boom") },
		func(string) error {
			chdirCalled = true
			return nil
		},
	)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected target error, got %v", err)
	}
	if chdirCalled {
		t.Fatal("chdir should not be called when targetDir fails")
	}
}

func TestDetachWorkingDirWithEmptyTarget(t *testing.T) {
	chdirCalled := false
	err := detachWorkingDirWith(
		func() (string, error) { return "", nil },
		func(string) error {
			chdirCalled = true
			return nil
		},
	)
	if err == nil {
		t.Fatal("expected error for empty target directory")
	}
	if chdirCalled {
		t.Fatal("chdir should not be called for empty target directory")
	}
}

func TestDetachWorkingDirWithChdirError(t *testing.T) {
	err := detachWorkingDirWith(
		func() (string, error) { return `C:\Windows\System32`, nil },
		func(string) error { return errors.New("access denied") },
	)
	if err == nil || !strings.Contains(err.Error(), "access denied") {
		t.Fatalf("expected chdir error, got %v", err)
	}
}
