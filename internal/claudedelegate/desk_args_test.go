package claudedelegate

import (
	"slices"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskmcp"
)

func TestArgsWithDeskMCPConfiguresTheHostSocketServer(t *testing.T) {
	spec := Spec{Objective: "change one file", Paths: []string{"internal/x"}}
	if err := spec.Normalize(); err != nil {
		t.Fatal(err)
	}
	args := ArgsWithDeskMCP(spec, "/run/capsule/desk.sock", "/run/current-system/sw/bin/choir-desk-mcp")
	value := func(flag string) string {
		i := slices.Index(args, flag)
		if i < 0 || i+1 >= len(args) {
			t.Fatalf("missing %s in %v", flag, args)
		}
		return args[i+1]
	}
	want := deskmcp.McpConfigJSON("/run/current-system/sw/bin/choir-desk-mcp", "/run/capsule/desk.sock")
	if got := value("--mcp-config"); got != want {
		t.Fatalf("--mcp-config = %s, want %s", got, want)
	}
	if strings.Contains(value("--mcp-config"), "ANTHROPIC") || strings.Contains(value("--mcp-config"), "TOKEN") {
		t.Fatalf("mcp config carries environment: %s", value("--mcp-config"))
	}
	allowed := strings.Split(value("--allowedTools"), ",")
	for _, tool := range deskmcp.AllowedToolNames() {
		if !slices.Contains(allowed, tool) {
			t.Errorf("--allowedTools lacks %s", tool)
		}
	}
	for _, tool := range AllowedTools {
		if !slices.Contains(allowed, tool) {
			t.Errorf("--allowedTools lost %s", tool)
		}
	}
	// The ordinary delegate path keeps its empty MCP config and exact tool set.
	plain := Args(spec)
	i := slices.Index(plain, "--mcp-config")
	if i < 0 || plain[i+1] != `{"mcpServers":{}}` {
		t.Fatalf("plain --mcp-config = %v", plain)
	}
}

func TestEnvCarriesDeskPathsButNotAsSecrets(t *testing.T) {
	base := []string{
		"PATH=/run/current-system/sw/bin",
		DeskSocketEnv + "=/run/capsule/desk.sock",
		DeskMCPBinEnv + "=/run/current-system/sw/bin/choir-desk-mcp",
	}
	env, err := Env(base, "/tmp/choir-delegate/d1/home", fakeToken)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(env, "\n")
	for _, want := range []string{DeskSocketEnv + "=/run/capsule/desk.sock", DeskMCPBinEnv + "=/run/current-system/sw/bin/choir-desk-mcp"} {
		if !strings.Contains(joined, want) {
			t.Errorf("claude env lacks %q", want)
		}
	}
}
