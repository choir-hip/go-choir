package main

import (
	"strings"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestInstructionKeyPathPrefersTheEnvironmentThenTheCredential(t *testing.T) {
	dir := t.TempDir()
	cred := filepath.Join(dir, "choir-instruction-key")
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if got := instructionKeyPath(get(map[string]string{"VMCTL_INSTRUCTION_KEY_FILE": "/x/key", "CREDENTIALS_DIRECTORY": dir})); got != "/x/key" {
		t.Fatalf("env set = %q", got)
	}
	if got := instructionKeyPath(get(map[string]string{"CREDENTIALS_DIRECTORY": dir})); got != "" {
		t.Fatalf("credential directory without the file = %q, want none", got)
	}
	if err := os.WriteFile(cred, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := instructionKeyPath(get(map[string]string{"CREDENTIALS_DIRECTORY": dir})); got != cred {
		t.Fatalf("credential = %q, want %q", got, cred)
	}
	if got := instructionKeyPath(get(nil)); got != "" {
		t.Fatalf("nothing set = %q", got)
	}
}

func TestTheTunnelLineNamesTheNetworkOrSaysThereIsNone(t *testing.T) {
	tn := placement.Tunnel{Net: netip.MustParsePrefix("10.66.0.0/30"), Home: netip.MustParseAddr("10.66.0.1")}
	if got := tunnelLine(tn); !strings.Contains(got, "10.66.0.0/30") || !strings.Contains(got, "10.66.0.1") {
		t.Fatalf("line = %q", got)
	}
	if got := tunnelLine(placement.Tunnel{}); !strings.Contains(got, "no tunnel configured") {
		t.Fatalf("line = %q", got)
	}
}
