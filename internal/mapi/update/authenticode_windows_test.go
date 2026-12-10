//go:build windows

package update

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyAuthenticodeRejectsUnsignedAndMissingFiles(t *testing.T) {
	dir := t.TempDir()
	unsigned := filepath.Join(dir, "unsigned.msi")
	if err := os.WriteFile(unsigned, []byte("not-a-signed-msi"), 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	if err := VerifyAuthenticode(unsigned); err == nil {
		t.Fatal("expected VerifyAuthenticode to reject unsigned file")
	}
	missing := filepath.Join(dir, "does-not-exist.msi")
	if err := VerifyAuthenticode(missing); err == nil {
		t.Fatal("expected VerifyAuthenticode to fail on nonexistent file")
	}
}
