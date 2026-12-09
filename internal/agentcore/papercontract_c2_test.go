//go:build papercontract

package agentcore

import (
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Paper contract C2: the reducer's side of the forecast and score records.
func TestPaperContractC2ReducerSeams(t *testing.T) {
	// A forecast with no Resolver is refused by the reducer, not the store.
	_, err := typedCommitmentPrecommit(`{"question":"q","distribution":{"a":1},"forecast_kind":"collision"}`)
	if err == nil || !strings.Contains(err.Error(), "missing resolver") {
		t.Fatalf("no resolver: %v", err)
	}
	got, err := typedCommitmentPrecommit(`{"question":"q","distribution":{"a":1},"resolver":"host:settle","forecast_kind":"prominence"}`)
	if err != nil || got.Resolver != "host:settle" {
		t.Fatalf("host:settle resolver: %v", err)
	}
	// A score with only outcome and basis is refused: validation precedes any Verdict = Outcome fill.
	_, err = typedCommitmentResolve(`{"outcome":"no","basis":"raw:cap1"}`)
	if err == nil || err.Error() != "missing verdict" {
		t.Fatalf("outcome-only resolve: %v", err)
	}
	// The outcome vocabulary: yes/no/expired are all "unresolved" to the reducer.
	for in, want := range map[string]types.DiscrepancyClass{"yes": types.DiscrepancyUnresolved, "no": types.DiscrepancyUnresolved,
		"expired": types.DiscrepancyUnresolved, "succeeded": types.DiscrepancyConfirmed, "answered": types.DiscrepancyAnswered} {
		if g := resolveOutcomeDiscrepancy(in); g != want {
			t.Fatalf("resolveOutcomeDiscrepancy(%q) = %s, want %s", in, g, want)
		}
	}
	// Precommit and Resolve are not recordsIntents: they leave the records route as rest.
	for _, k := range []string{yaegikernel.IntentPrecommit, yaegikernel.IntentResolve} {
		if recordsIntent(yaegikernel.StagedIntent{Kind: k}) {
			t.Fatalf("%s is a records intent today", k)
		}
	}
}
