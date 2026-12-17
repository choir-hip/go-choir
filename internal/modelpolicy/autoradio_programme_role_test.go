package modelpolicy

// The autoradio_programme role (station L1, failure list item F39,
// docs/design/autoradio-l1-failure-list-2026-11-15.md). It is the role of the
// programme call: the same pool as the fast turn (River, then Bedrock Haiku
// 5.5), with reasoning off by default (2026-12-17: hidden reasoning on River
// delayed the first content token 30-48s), on its own prompt prefix. An
// explicit reasoning line in its section is still the owner's.

import (
	"context"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/provideriface"
)

func TestF39_ProgrammeRoleNormalizesAsABareRole(t *testing.T) {
	for _, in := range []string{"autoradio_programme", " Autoradio_Programme "} {
		if got := NormalizeRole(in); got != AutoradioProgrammeRole {
			t.Fatalf("NormalizeRole(%q) = %q", in, got)
		}
	}
	if AutoradioProgrammeRole != "autoradio_programme" {
		t.Fatalf("role name %q", AutoradioProgrammeRole)
	}
	if got := NormalizeRole("autoradio"); got != AutoradioRole {
		t.Fatalf("the fast turn role changed: %q", got)
	}
}

func TestF39_ProgrammeRoleResolvesToTheAutoradioPoolWithReasoningOff(t *testing.T) {
	for name, text := range map[string]string{
		"a current file with no section": defaultPolicyText(provideriface.Config{}),
		// A file that predates the role (an owner-edited one names no section):
		// the programme must not fall to the default pool, whose first members
		// are slow.
		"an owner-edited file with no section": "# owner-edited\n[defaults]\nmodel = \"pool:default\"\nreasoning = \"high\"\nmax_tokens = 4096\n",
	} {
		m := autoradioManager(t, text)
		got := chainOf(m, AutoradioProgrammeRole)
		want := []string{memRiver, "bedrock/us.anthropic.claude-haiku-5-5"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("%s: chain %v, want %v", name, got, want)
		}
		for _, s := range m.PoolChain(context.Background(), "owner", AutoradioProgrammeRole) {
			if s.ReasoningEffort != ReasoningOff || s.MaxTokens != 0 {
				t.Fatalf("%s: %s/%s effort %q max_tokens %d, want off and no budget", name, s.Provider, s.Model, s.ReasoningEffort, s.MaxTokens)
			}
		}
	}
	fallback := fallbackPolicy(provideriface.Config{}).Resolve(AutoradioProgrammeRole)
	if fallback.Model != "pool:autoradio" || fallback.ReasoningEffort != ReasoningOff {
		t.Fatalf("fallback programme selection %+v", fallback)
	}
}

func TestF39_ProgrammeRoleSectionOverridesOnlyWhatItNames(t *testing.T) {
	head := "# owner-edited\n[defaults]\nmodel = \"pool:default\"\nreasoning = \"high\"\nmax_tokens = 4096\n\n[roles.autoradio_programme]\n"
	for name, c := range map[string]struct {
		section string
		effort  string
		max     int
	}{
		"no reasoning line":         {"model = \"pool:synthetic-luna\"\n", ReasoningOff, 0},
		"none means off":            {"model = \"pool:synthetic-luna\"\nreasoning = \"none\"\n", ReasoningOff, 0},
		"explicit off":              {"model = \"pool:synthetic-luna\"\nreasoning = \"off\"\n", ReasoningOff, 0},
		"explicit medium is theirs": {"model = \"pool:autoradio\"\nreasoning = \"medium\"\n", "medium", 0},
		"explicit budget is theirs": {"model = \"pool:autoradio\"\nmax_tokens = 300\n", ReasoningOff, 300},
	} {
		m := autoradioManager(t, head+c.section)
		pol, _ := m.Load(context.Background(), "owner")
		if len(pol.Diagnostics) != 0 {
			t.Fatalf("%s: the section drew diagnostics: %v", name, pol.Diagnostics)
		}
		got := pol.Resolve(AutoradioProgrammeRole)
		if got.ReasoningEffort != c.effort || got.MaxTokens != c.max {
			t.Errorf("%s: resolve effort %q max_tokens %d, want %q %d", name, got.ReasoningEffort, got.MaxTokens, c.effort, c.max)
		}
		for _, s := range m.PoolChain(context.Background(), "owner", AutoradioProgrammeRole) {
			if s.ReasoningEffort != c.effort || s.MaxTokens != c.max {
				t.Errorf("%s: %s/%s effort %q max_tokens %d, want %q %d", name, s.Provider, s.Model, s.ReasoningEffort, s.MaxTokens, c.effort, c.max)
			}
		}
	}
}

func TestF39_ProgrammeRoleMayHoldOffAndOtherRolesStillRejectIt(t *testing.T) {
	m := autoradioManager(t, "# owner-edited\n[defaults]\nmodel = \"pool:default\"\nreasoning = \"off\"\n\n[roles.texture]\nmodel = \"pool:default\"\nreasoning = \"off\"\n\n[roles.autoradio_programme]\nmodel = \"pool:autoradio\"\nreasoning = \"off\"\n\n[roles.autoradio]\nmodel = \"pool:autoradio\"\nreasoning = \"off\"\n")
	pol, _ := m.Load(context.Background(), "owner")
	if got := pol.Resolve(AutoradioProgrammeRole).ReasoningEffort; got != ReasoningOff {
		t.Fatalf("the programme role holds %q, want %q", got, ReasoningOff)
	}
	if got := pol.Resolve(AutoradioRole).ReasoningEffort; got != ReasoningOff {
		t.Fatalf("the fast turn role holds %q, want %q", got, ReasoningOff)
	}
	if got := pol.Resolve("texture").ReasoningEffort; got == ReasoningOff {
		t.Fatalf("texture holds %q; off is the autoradio roles' alone", got)
	}
	if got := pol.Defaults.ReasoningEffort; got == ReasoningOff {
		t.Fatalf("the defaults hold %q; off is the autoradio roles' alone", got)
	}
	if len(pol.Diagnostics) < 2 {
		t.Fatalf("dropped non-autoradio off values left no diagnostic: %v", pol.Diagnostics)
	}
	for _, d := range pol.Diagnostics {
		if strings.Contains(d, AutoradioProgrammeRole) {
			t.Fatalf("the programme role's explicit off drew a diagnostic: %q", d)
		}
	}
	for _, s := range pol.Selections() {
		if s.ReasoningEffort == ReasoningOff {
			t.Fatalf("Selections carries off: %+v", s)
		}
	}
	for _, s := range m.ContinuationChain(context.Background(), "owner") {
		if s.ReasoningEffort == ReasoningOff {
			t.Fatalf("the continuation chain carries off: %+v", s)
		}
	}
}

func TestF39_TheFastRoleKeepsItsPoolAndOff(t *testing.T) {
	m := autoradioManager(t, defaultPolicyText(provideriface.Config{}))
	for _, s := range m.PoolChain(context.Background(), "owner", AutoradioRole) {
		if s.ReasoningEffort != ReasoningOff {
			t.Fatalf("%s/%s effort %q", s.Provider, s.Model, s.ReasoningEffort)
		}
	}
}
