package mapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Windows integration script exercises MAPISendMail at runtime. This guard
// keeps the script from switching to a combined installer, MAPISendDocuments,
// or fixtures alone.
func TestComponentIntegrationGateContract(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	script, err := os.ReadFile(filepath.Join(repoRoot, "tests", "sandbox", "component-integration.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	content := string(script)
	for _, want := range []string{
		"[string]$X64Dll", "[string]$X86Dll", "[string]$X64Harness", "[string]$X86Harness",
		"[string]$InterceptorVersion", "[string]$AppVersion", "[string]$EvidenceDirectory",
		"Get-FileHash", "Get-PeMachine", "GO_MAPI_TEST_RETAIN_OUTPUT", "TestIntegrationQueueConsumerProbe",
		"component-integration.json", "component-integration.log", "no product registration",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("integration runner missing %q", want)
		}
	}
	for _, forbidden := range []string{"MAPISendDocuments", "makensis", "build-phase", "installer-release", "reg add", "New-AzVM"} {
		if strings.Contains(content, forbidden) {
			t.Errorf("integration runner crosses excluded boundary %q", forbidden)
		}
	}
}
