package modelpolicy

// N15, the model catalogue knows the owner's models (owner 2026-12-09:
// "free models first, then luna, then synthentic"); meta/muse-ember-1.1:free
// was retired 2026-12-17 and is tested as retired in devin_retired_test.go.
// Ways this could fail, written before the entries: a policy that names one of
// the ids is refused by ValidateText (the paper's file cannot carry the owner's
// models); a misspelt id is accepted (a typo serves nothing and says nothing);
// a pool member naming one is dropped at load; the compiled default policy or
// a compiled pool changed (this lane catalogues; it orders nothing).

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/modelcatalog"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
)

var ownerModels = []string{
	"openrouter/~recursive/flint-latest:free",
	"openrouter/prime-intellect/intellect-4:free",
	"synthetic/hf:thinkingmachines/Inkling-2-Mini",
}

func TestPolicyCanNameTheOwnersModelsAsPoolMembersAndPins(t *testing.T) {
	for _, member := range ownerModels {
		provider, model, _ := strings.Cut(member, "/")
		text := "[pools.paper]\nmembers = [\"" + member + "\", \"" + memLuna + "\"]\n\n" + rolesAndDefaults()
		if err := ValidateText(text); err != nil {
			t.Fatalf("pool member %s refused: %v", member, err)
		}
		p := parseOK(t, text)
		if len(p.Diagnostics) != 0 {
			t.Fatalf("%s: diagnostics %v", member, p.Diagnostics)
		}
		pin := "[defaults]\nprovider = \"" + provider + "\"\nmodel = \"" + model + "\"\nreasoning = \"low\"\n"
		if err := ValidateText(pin); err != nil {
			t.Fatalf("pin %s refused: %v", member, err)
		}
	}
}

func TestPolicyRefusesAMisspeltOwnerModel(t *testing.T) {
	for _, member := range []string{
		"openrouter/recursive/flint-latest:free",
		"openrouter/~recursive/flint-latest",
		"openrouter/prime-intellect/intellect-4",
		"openrouter/prime-intellect/intellect-4-20261218:free",
		"synthetic/hf:thinkingmachines/inkling-2-mini",
		"synthetic/thinkingmachines/Inkling-2-Mini",
		"opencode-go/subq-savant-1.4-free",
		"opencode-go/subq-savant-1.4",
	} {
		provider, model, _ := strings.Cut(member, "/")
		if err := ValidateText("[pools.paper]\nmembers = [\"" + member + "\"]\n\n" + rolesAndDefaults()); err == nil {
			t.Fatalf("misspelt pool member %s accepted", member)
		}
		if err := ValidateText("[defaults]\nprovider = \"" + provider + "\"\nmodel = \"" + model + "\"\n"); err == nil {
			t.Fatalf("misspelt pin %s accepted", member)
		}
	}
}

// This lane catalogues and orders nothing: the release's own default policy
// text and every compiled pool equal the recorded pre-change values (hashes
// taken from origin/main before the entries, 2026-12-09). A pool or policy
// change by anyone fails this test and must update the recorded hashes.
// The pools hash was updated 2026-12-10 for the removal of Devin (owner): the
// old pools text with the devin member put back at the head of the default
// pool (and iceman fallback-only again) hashes to the old recorded value
// a0f759d5..., so the removal is the only difference.
// Updated again 2026-12-10 for the removal of opencode-go/beam-free and
// openrouter/recursive/flint-v1.0:free (owner): the pools text with those two
// fallback-only members put back after iceman hashes to the previous value
// 8a71c7c1... (seen to pass), so those two removals are the only difference.
func TestCompiledPoliciesAndPoolsAreUnchangedByTheCatalogueEntries(t *testing.T) {
	got := fmt.Sprintf("%x", sha256.Sum256([]byte(defaultPolicyText(provideriface.Config{}))))
	if want := "10c6791d1cc2a8abf48956193cb6061e594b63e9422b92623f4f66934b76c59c"; got != want {
		t.Fatalf("default policy text hash %s, want %s", got, want)
	}
	var names []string
	for n := range modelcatalog.Pools() {
		names = append(names, n)
	}
	sort.Strings(names)
	s := ""
	for _, n := range names {
		s += fmt.Sprintf("%s=%v\n", n, modelcatalog.Pools()[n])
	}
	if got, want := fmt.Sprintf("%x", sha256.Sum256([]byte(s))), "1b06e08a05532e1b697dbbc1bbb085a4dca4a667ce73e4b17f97ee03e9f78d74"; got != want {
		t.Fatalf("compiled pools hash %s, want %s", got, want)
	}
}
