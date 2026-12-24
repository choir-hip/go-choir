package modelpolicy

import (
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/provideriface"
)

// Devin left the catalogue on 2026-12-10 (owner: "remove the devin lane from
// the paper catalogue"; the vendor blocked the account on 2026-12-08). What
// the owner's stored settings still say about it must read as a retired model,
// never as a pin the gateway cannot serve.
//
// Ways this could fail, written down before the test ran:
//   - a stored selection naming devin/swe-2-flash is taken as an explicit pin
//     (assignment "explicit", no fallbacks) because the provider is no longer
//     known, instead of "retired_remapped" onto the default pool;
//   - the remap lands on something other than the default pool (iceman first,
//     the other five members as fallbacks, devin in none of them);
//   - a policy file whose pool names devin/swe-2-flash keeps that member, or
//     fails to say so on read (a diagnostic), or the file is refused on read
//     and the whole policy is lost;
//   - ValidateText accepts the same file on write.
func TestDevinSelectionIsRetiredAndRemappedToTheDefaultPool(t *testing.T) {
	chosen, fallbacks, assignment := Assign(provideriface.LLMSelection{Provider: "devin", Model: "swe-2-flash"}, "traj")
	if assignment != "retired_remapped" {
		t.Fatalf("assignment = %q, want retired_remapped (chosen %+v)", assignment, chosen)
	}
	if chosen.Provider != "opencode-go" || chosen.Model != "iceman-contributor-free" {
		t.Fatalf("chosen = %+v, want the default pool's lead, iceman", chosen)
	}
	want := []string{"openrouter/nvidia/nemotron-3.5-super-vl:free", "chatgpt/gpt-6-luna"}
	got := chain(chosen, fallbacks)
	if len(got) != 6 || strings.Join(got[1:3], ",") != strings.Join(want, ",") {
		t.Fatalf("chain = %v", got)
	}
	for _, id := range got {
		if strings.HasPrefix(id, "devin/") {
			t.Fatalf("devin in the remapped chain: %v", got)
		}
	}
}

func TestPolicyPoolNamingDevinDropsTheMemberOnReadAndRefusesOnWrite(t *testing.T) {
	text := "[pools.mine]\nmembers = [\"devin/swe-2-flash\", \"" + memIceman + "\"]\n\n" + rolesAndDefaults()
	policy, err := parsePolicy(text, "test")
	if err != nil {
		t.Fatalf("a file naming devin must still load: %v", err)
	}
	pool, ok := policy.pool("mine")
	if !ok || strings.Join(memberNames(pool.Members), ",") != memIceman {
		t.Fatalf("pool = %+v, want only iceman", pool)
	}
	if len(policy.Diagnostics) == 0 || !strings.Contains(strings.Join(policy.Diagnostics, "\n"), "devin") {
		t.Fatalf("no diagnostic naming devin: %q", policy.Diagnostics)
	}
	if err := ValidateText(text); err == nil {
		t.Fatal("ValidateText accepted a pool naming devin/swe-2-flash")
	}
}

// opencode-go/beam-free (410 ModelDeprecated) and
// openrouter/recursive/flint-v1.0:free (404) were removed from the catalogue
// on 2026-12-10 (owner: "Remove ... retired models"); openrouter/meta/muse-ember-1.1:free
// (404 "unavailable for free") was removed on 2026-12-17;
// opencode-go/subq-savant-1.4-free (410 ModelDeprecated) was removed on
// 2026-12-24 (owner: replace with prime-intellect/intellect-4:free). A stored
// selection or pool that still names one reads as a retired model, as Devin's does.
func TestRemovedDeadModelsAreRetiredLikeDevin(t *testing.T) {
	for _, dead := range [][2]string{
		{"opencode-go", "beam-free"},
		{"openrouter", "recursive/flint-v1.0:free"},
		{"openrouter", "meta/muse-ember-1.1:free"},
		{"opencode-go", "subq-savant-1.4-free"},
	} {
		name := dead[0] + "/" + dead[1]
		chosen, fallbacks, assignment := Assign(provideriface.LLMSelection{Provider: dead[0], Model: dead[1]}, "traj")
		if assignment != "retired_remapped" || chosen.Model != "iceman-contributor-free" {
			t.Fatalf("%s: assignment %q chosen %+v, want retired_remapped to the default pool's lead", name, assignment, chosen)
		}
		for _, id := range chain(chosen, fallbacks) {
			if id == name {
				t.Fatalf("%s in the remapped chain", name)
			}
		}
		text := "[pools.mine]\nmembers = [\"" + name + "\", \"" + memIceman + "\"]\n\n" + rolesAndDefaults()
		policy, err := parsePolicy(text, "test")
		if err != nil {
			t.Fatalf("%s: a file naming it must still load: %v", name, err)
		}
		pool, ok := policy.pool("mine")
		if !ok || strings.Join(memberNames(pool.Members), ",") != memIceman {
			t.Fatalf("%s: pool = %+v, want only iceman", name, pool)
		}
		if len(policy.Diagnostics) == 0 || !strings.Contains(strings.Join(policy.Diagnostics, "\n"), dead[1]) {
			t.Fatalf("%s: no diagnostic naming it: %q", name, policy.Diagnostics)
		}
		if err := ValidateText(text); err == nil {
			t.Fatalf("%s: ValidateText accepted a pool naming it", name)
		}
	}
}
