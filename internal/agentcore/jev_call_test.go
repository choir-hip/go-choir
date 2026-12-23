package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/gatewayruntime"
	"github.com/yusefmosiah/go-choir/internal/jevbudget"
	"github.com/yusefmosiah/go-choir/internal/jevrecord"
)

type siteJudge struct{ sites []string }

func (j *siteJudge) Judge(ctx context.Context, _ json.RawMessage, _ map[string]json.RawMessage) (json.RawMessage, error) {
	j.sites = append(j.sites, gatewayruntime.JevSiteFrom(ctx))
	return json.RawMessage(`{"answers":{}}`), nil
}

// O4: every call site rides the request as the site the gateway logs.
func TestJudgeCallCarriesTheSiteToTheJudge(t *testing.T) {
	rt, _ := testRuntime(t)
	judge := &siteJudge{}
	rt.SetCandidateJudge(judge)
	for _, site := range []string{"intake_labels", "support_judge", "event_layer", "oped_gate"} {
		if _, err := rt.judgeCall(context.Background(), jevrecord.Meta{Site: site}, time.Second, []byte(`{}`), nil); err != nil {
			t.Fatal(err)
		}
	}
	got := judge.sites
	if strings.Join(got, ",") != "intake_labels,support_judge,event_layer,oped_gate" {
		t.Fatalf("O4: sites seen by the judge = %v", got)
	}
}

// O5: the support judge splits by the vendor's token budget, from the text:
// a thousand tokens a pair is about twenty pairs a call, and the same pair in
// a dense script is fewer.
func TestSupportBatchesSplitByEstimatedTokens(t *testing.T) {
	ordered := make([]string, 100)
	sizes := map[string]int{}
	for i := range ordered {
		ordered[i] = fmt.Sprintf("p%d", i+1)
		sizes[ordered[i]] = 1000
	}
	batches := splitSupportBatches(ordered, sizes)
	total := 0
	for _, b := range batches {
		sum := supportEnvelopeTokens
		for _, name := range b {
			sum += sizes[name]
		}
		if sum > jevbudget.QuestionBudgetTokens {
			t.Fatalf("O5: a batch of %d pairs is %d tokens, over the budget %d", len(b), sum, jevbudget.QuestionBudgetTokens)
		}
		total += len(b)
	}
	if total != 100 {
		t.Fatalf("O5: %d pairs batched of 100", total)
	}
	if len(batches) > 6 {
		t.Fatalf("O5: %d batches of a thousand tokens; the budget holds about 23 a batch", len(batches))
	}
	// A lone pair over the budget is its own batch.
	if got := splitSupportBatches([]string{"a", "b"}, map[string]int{"a": 99999, "b": 10}); len(got) != 2 {
		t.Fatalf("O5: a lone over-size pair must stand alone: %v", got)
	}
}
