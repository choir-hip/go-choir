package modelpolicy

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
)

// Two review rounds each found one more place where a stored selection that
// names a retired model reached the gateway under its old name: first a
// stamped run and the autoradio role, then the autoradio programme role.
// Naming roles one at a time does not converge, so this test names none. For
// every role the policy can resolve (the desk manifest's names, its cell
// roles, the special roles, and a role nobody defined), and for a policy that
// pins that role or its defaults to a retired model, no entry point may hand
// back that model, and none may hand back nothing.
//
// Ways this could fail:
//  1. a role has its own resolver that copies the stored model (the two
//     autoradio roles did);
//  2. PoolChain returns a concrete retired selection as a one-member chain;
//  3. EnrichMetadata stamps it on a new run;
//  4. the continuation chain or Selections lists it;
//  5. a fix empties a chain, which is silence for a spoken role.
func TestNoRolePinnedToARetiredModelEverResolvesToIt(t *testing.T) {
	roles := map[string]bool{
		VerifierRole: true, MultimodalVerifierRole: true, AutoradioRole: true, AutoradioProgrammeRole: true,
		ManagementTaskRole: true, "a-role-nobody-defined": true,
	}
	for _, n := range deskmanifest.Names() {
		roles[n] = true
	}
	for _, n := range deskmanifest.CellRoleNames() {
		roles[n] = true
	}
	retired := [][2]string{{"devin", "swe-2-flash"}, {"devin", "swe-2"}, {"openrouter", "stealth/crouton-alpha"},
		{"opencode-go", "beam-free"}, {"openrouter", "recursive/flint-v1.0:free"}, {"openrouter", "meta/muse-ember-1.1:free"},
		{"opencode-go", "subq-savant-1.4-free"}}
	for role := range roles {
		for _, r := range retired {
			for _, where := range []string{"role", "defaults"} {
				name := fmt.Sprintf("%s/%s/%s/%s", role, r[0], r[1], where)
				t.Run(name, func(t *testing.T) {
					text := "# owner-edited\n[defaults]\nmodel = \"pool:default\"\nreasoning = \"low\"\n\n[roles." + NormalizeRole(role) + "]\nprovider = \"" + r[0] + "\"\nmodel = \"" + r[1] + "\"\n"
					if where == "defaults" {
						text = "# owner-edited\n[defaults]\nprovider = \"" + r[0] + "\"\nmodel = \"" + r[1] + "\"\nreasoning = \"low\"\n"
					}
					m := autoradioManager(t, text)
					bad := r[0] + "/" + r[1]
					chain := chainOf(m, role)
					if len(chain) == 0 {
						t.Fatalf("PoolChain is empty")
					}
					for _, c := range chain {
						if c == bad || strings.HasPrefix(c, "devin/") {
							t.Fatalf("PoolChain = %v", chain)
						}
					}
					md := m.EnrichMetadata(context.Background(), "owner", role, map[string]any{"trajectory_id": "t"})
					got := fmt.Sprintf("%v/%v", md[MetadataProvider], md[MetadataModel])
					fallbacks, _ := md[MetadataFallbacks].(string)
					if got == bad || md[MetadataProvider] == "devin" || strings.Contains(","+fallbacks+",", ","+bad+",") || md[MetadataModel] == "" {
						t.Fatalf("EnrichMetadata = %s, fallbacks %q", got, fallbacks)
					}
					for _, s := range m.ContinuationChain(context.Background(), "owner") {
						if s.Provider+"/"+s.Model == bad {
							t.Fatalf("ContinuationChain holds %s", bad)
						}
					}
				})
			}
		}
	}
}
