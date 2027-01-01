package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAppPresenceStartRefreshesAndCleansUp(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	presence := newAppPresence(root)
	presence.interval = time.Millisecond
	// Keep the initial write real. Signal the first heartbeat without
	// replacing the marker while the test reads it.
	heartbeat := make(chan struct{})
	productionRefresh := presence.refresh
	refreshes := 0
	presence.refresh = func(path string) error {
		refreshes++
		switch refreshes {
		case 1:
			return productionRefresh(path)
		case 2:
			close(heartbeat)
		}
		return nil
	}
	cleaned := make(chan error, 1)
	productionRemove := presence.remove
	presence.remove = func(path string) error {
		err := productionRemove(path)
		cleaned <- err
		return err
	}
	if err := presence.start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}

	path := filepath.Join(root, appPresenceFileName)
	if got, err := os.ReadFile(path); err != nil || string(got) != appPresenceToken {
		t.Fatalf("marker = %q, %v; want fixed token", got, err)
	}

	select {
	case <-heartbeat:
	case <-time.After(5 * time.Second):
		t.Fatal("no heartbeat after initial marker write")
	}

	cancel()
	select {
	case err := <-cleaned:
		if err != nil {
			t.Fatalf("remove marker after cancellation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("marker cleanup did not finish after cancellation")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat marker after cleanup: %v, want file not found", err)
	}
}

func TestWriteAppPresenceAtomicallyReplacesOnlyCompleteToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", appPresenceFileName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeAppPresenceAtomically(path); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != appPresenceToken {
		t.Errorf("marker = %q, want %q", got, appPresenceToken)
	}
	matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".app-presence-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Errorf("atomic write leaked temporary markers: %v", matches)
	}
}

func TestRemoveAppPresenceIsIdempotent(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, appPresenceFileName)
	if err := clearAppPresence(root); err != nil {
		t.Fatalf("remove absent marker: %v", err)
	}
	if err := writeAppPresenceAtomically(path); err != nil {
		t.Fatal(err)
	}
	if err := clearAppPresence(root); err != nil {
		t.Fatalf("remove marker: %v", err)
	}
}
