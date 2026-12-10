package modelpolicy

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/modelcatalog"
)

// Devin left the catalogue on 2026-12-10, but a run's persisted metadata can
// still hold {llm_provider: devin, llm_model: swe-2-flash}. EnrichMetadata
// returned early when both were present, so such a run reached the gateway
// as "unsupported provider: devin". And a stored [roles.autoradio] override
// naming devin became a one-member chain the gateway refuses.
//
// Ways this could fail, written down before the code changed:
//   A1. stored {devin, swe-2-flash}, no fallbacks: left as is (the bug), not
//       remapped to the default pool with its fallbacks and "retired_remapped";
//   A2. the same with stored fallbacks that name devin: the stale list stays;
//   A3. a stored live catalogued model is rewritten (it must be byte for byte);
//   A4. a stored uncatalogued provider is rewritten (custom must stay as is);
//   A5. a retired model on a live provider (openrouter stealth/crouton-alpha)
//       is left as is;
//   B1. a stored [roles.autoradio] devin override yields a one-member devin
//       chain instead of the compiled autoradio pool (River, then Haiku);
//   B2. an override naming a live model stops winning;
//   B3. when only the model is ignored, the section's reasoning or
//       max_tokens lines stop applying.

// noDevin checks the fields the gateway reads; the retired-model note in
// llm_policy_error legitimately names the old model.
func noDevin(t *testing.T, metadata map[string]any) {
	t.Helper()
	for _, k := range []string{MetadataProvider, MetadataModel, MetadataFallbacks} {
		if v, _ := metadata[k].(string); strings.Contains(v, "devin") {
			t.Fatalf("devin left in %s: %q", k, v)
		}
	}
}

func defaultPoolFallbacksAfter(first string) string {
	var rest []string
	pool := modelcatalog.Pools()[modelcatalog.DefaultPool]
	for _, m := range pool {
		if id := m.Provider + "/" + m.Model; id != first {
			rest = append(rest, id)
		}
	}
	return strings.Join(rest, ",")
}

func checkRemapped(t *testing.T, got map[string]any) {
	t.Helper()
	if got[MetadataProvider] != "opencode-go" || got[MetadataModel] != "iceman-contributor-free" {
		t.Fatalf("not on the default pool lead: %#v", got)
	}
	if got[MetadataAssignment] != "retired_remapped" {
		t.Fatalf("assignment = %v: %#v", got[MetadataAssignment], got)
	}
	if f, _ := got[MetadataFallbacks].(string); f != defaultPoolFallbacksAfter("opencode-go/iceman-contributor-free") || strings.Contains(f, "devin") {
		t.Fatalf("fallbacks = %q", f)
	}
	noDevin(t, got)
	if note, _ := got[MetadataPolicyError].(string); !strings.Contains(note, "default pool") {
		t.Fatalf("no retired note: %q", note)
	}
}

func TestEnrichMetadataRemapsAStoredDevinSelection(t *testing.T) {
	m := NewManager(ManagerConfig{})
	got := m.EnrichMetadata(context.Background(), "owner", agentprofile.Management, map[string]any{
		"trajectory_id": "t", MetadataProvider: "devin", MetadataModel: "swe-2-flash"})
	checkRemapped(t, got)
}

func TestEnrichMetadataDropsStaleFallbacksOfAStoredDevinSelection(t *testing.T) {
	m := NewManager(ManagerConfig{})
	got := m.EnrichMetadata(context.Background(), "owner", agentprofile.Management, map[string]any{
		"trajectory_id": "t", MetadataProvider: "devin", MetadataModel: "swe-2-flash",
		MetadataFallbacks: "devin/swe-2,opencode-go/deepseek-v4.1-flash"})
	checkRemapped(t, got)
}

func TestEnrichMetadataLeavesAStoredLiveModelAlone(t *testing.T) {
	m := NewManager(ManagerConfig{})
	in := map[string]any{MetadataProvider: "chatgpt", MetadataModel: "gpt-6-luna", MetadataFallbacks: "opencode-go/deepseek-v4.1-flash", MetadataReasoningEffort: "low"}
	want := map[string]any{}
	for k, v := range in {
		want[k] = v
	}
	got := m.EnrichMetadata(context.Background(), "owner", agentprofile.Management, in)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("live stored selection changed: %#v want %#v", got, want)
	}
}

func TestEnrichMetadataLeavesAnUncataloguedProviderAlone(t *testing.T) {
	m := NewManager(ManagerConfig{})
	got := m.EnrichMetadata(context.Background(), "owner", agentprofile.Management, map[string]any{MetadataProvider: "custom", MetadataModel: "custom-model"})
	if len(got) != 2 || got[MetadataProvider] != "custom" || got[MetadataModel] != "custom-model" {
		t.Fatalf("changed: %#v", got)
	}
}

func TestEnrichMetadataRemapsAStoredRetiredModelOnALiveProvider(t *testing.T) {
	m := NewManager(ManagerConfig{})
	got := m.EnrichMetadata(context.Background(), "owner", agentprofile.Management, map[string]any{
		"trajectory_id": "t", MetadataProvider: "openrouter", MetadataModel: "stealth/crouton-alpha", MetadataFallbacks: "openrouter/stealth/crouton-alpha"})
	if got[MetadataAssignment] != "retired_remapped" || got[MetadataModel] != "iceman-contributor-free" {
		t.Fatalf("not remapped: %#v", got)
	}
	if f, _ := got[MetadataFallbacks].(string); strings.Contains(f, "crouton") || f == "" {
		t.Fatalf("fallbacks = %q", f)
	}
}

func TestAutoradioStoredDevinOverrideIsIgnored(t *testing.T) {
	m := autoradioManager(t, "# owner-edited\n[defaults]\nmodel = \"pool:default\"\nreasoning = \"low\"\n\n[roles.autoradio]\nprovider = \"devin\"\nmodel = \"swe-2-flash\"\n")
	got := chainOf(m, AutoradioRole)
	want := []string{memRiver, "bedrock/us.anthropic.claude-haiku-5-5"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("B1 chain = %v, want %v", got, want)
	}
	for _, s := range m.PoolChain(context.Background(), "owner", AutoradioRole) {
		if s.ReasoningEffort != ReasoningOff {
			t.Fatalf("B1 reasoning = %q", s.ReasoningEffort)
		}
	}
}

func TestAutoradioLiveOverrideStillWinsAndSectionLinesStillApplyWhenModelIgnored(t *testing.T) {
	m := autoradioManager(t, "# owner-edited\n[defaults]\nmodel = \"pool:default\"\nreasoning = \"low\"\n\n[roles.autoradio]\nprovider = \"synthetic\"\nmodel = \"hf:deepseek-ai/DeepSeek-V4.1-Flash-1017\"\n")
	if got := chainOf(m, AutoradioRole); strings.Join(got, ",") != memSynthetic {
		t.Fatalf("B2 chain = %v", got)
	}
	m = autoradioManager(t, "# owner-edited\n[defaults]\nmodel = \"pool:default\"\nreasoning = \"low\"\n\n[roles.autoradio]\nprovider = \"devin\"\nmodel = \"swe-2-flash\"\nreasoning = \"low\"\nmax_tokens = 300\n")
	sels := m.PoolChain(context.Background(), "owner", AutoradioRole)
	if len(sels) != 2 || sels[0].Provider+"/"+sels[0].Model != memRiver {
		t.Fatalf("B3 chain = %+v", sels)
	}
	for _, s := range sels {
		if s.ReasoningEffort != "low" || s.MaxTokens != 300 {
			t.Fatalf("B3 section lines lost: %+v", s)
		}
	}
}

// The programme role has its own resolver; review 2 found it still copied a
// retired override. Ways this could fail: the chain is the one retired model;
// or the section's reasoning and max_tokens lines are lost with the model.
func TestAutoradioProgrammeStoredDevinOverrideIsIgnoredAndItsLinesStillApply(t *testing.T) {
	m := autoradioManager(t, "# owner-edited\n[defaults]\nmodel = \"pool:default\"\nreasoning = \"low\"\n\n[roles.autoradio_programme]\nprovider = \"devin\"\nmodel = \"swe-2-flash\"\nreasoning = \"medium\"\nmax_tokens = 300\n")
	sels := m.PoolChain(context.Background(), "owner", AutoradioProgrammeRole)
	if len(sels) != 2 || sels[0].Provider+"/"+sels[0].Model != memRiver || sels[1].Provider != "bedrock" {
		t.Fatalf("programme chain = %+v", sels)
	}
	for _, s := range sels {
		if s.ReasoningEffort != "medium" || s.MaxTokens != 300 {
			t.Fatalf("section lines lost: %+v", s)
		}
	}
}
