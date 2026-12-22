package agentcore

// Slice 2: one egress read with expect commits its world-machine four-stroke
// bundle (entities, forecast, outcome, source, backing attach, score and
// score_of citation) in ONE conditional batch instead of ~6 commits, while
// preserving Law L4 (outcome after forecast), Law L8 (host_rule scorer !=
// subject) and B4 (source mentions only the host-minted egress check entity).

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func TestWMBundleEgressReadCommitsInOneBatch(t *testing.T) {
	rt, _ := testRuntime(t)
	owner, computer := "owner-wm-egress-batch", "comp-wm-egress-batch"
	rt.researchDeps = &researchtools.Dependencies{
		Store: rt.store,
		Captures: wmStubCaptureSink{
			read: func(captureID string) (json.RawMessage, error) {
				return json.RawMessage(`{"capture_id":"cap-hit","block_count":2,"blocks":[{"id":"b1","text":"hello"}]}`), nil
			},
		},
	}
	var mu sync.Mutex
	type commit struct{ conditions, objects, edges int }
	var commits []commit
	prev := worldmachine.SetCommitObserverForTests(func(scope worldmachine.Scope, conditions, objects, edges int) {
		if scope.OwnerID != owner || scope.ComputerID != computer {
			return
		}
		mu.Lock()
		commits = append(commits, commit{conditions, objects, edges})
		mu.Unlock()
	})
	t.Cleanup(func() { worldmachine.SetCommitObserverForTests(prev) })

	exec := toolregistry.ExecutionContext{
		RunID: "run-egress-batch", ToolCallID: "call-batch-1",
		OwnerID: owner, ComputerID: computer,
		AgentID: "research:story-batch", Profile: agentprofile.Research, Role: agentprofile.Research,
		RunRecord: &types.RunRecord{
			RunID: "run-egress-batch", OwnerID: owner, ComputerID: computer,
			AgentID: "research:story-batch", AgentProfile: agentprofile.Research,
		},
	}
	payload, _ := json.Marshal(yaegikernel.ReadCapturePayload{
		CaptureID: "cap-hit",
		Expect: &types.ReadExpect{
			ExpectFound: wmTestBool(true), MinResults: wmTestInt(1),
			Probability: wmTestFloat(0.8), Entities: []string{"ent:batch"},
		},
	})
	if _, err := rt.deskEgress(context.Background(), agentprofile.Research, exec, yaegikernel.ActionReadCapture, payload); err != nil {
		t.Fatalf("deskEgress ReadCapture: %v", err)
	}

	mu.Lock()
	got := append([]commit(nil), commits...)
	mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("world-machine commits = %d (%+v), want 1 atomic batch", len(got), got)
	}
	if got[0].conditions < 7 || got[0].objects < 7 {
		t.Fatalf("batch too small (%+v); want all entities/forecast/outcome/source/backing/score/citation", got[0])
	}
	if got[0].edges < 3 {
		t.Fatalf("batch edges = %d (%+v), want joins/mentions/backs/cites in the same batch", got[0].edges, got[0])
	}

	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var forecastID string
	for id, ev := range snap.Events {
		if ev.Envelope.Stroke == worldmachine.StrokeForecast && ev.Envelope.AuthorEntityID == "desk:research" {
			forecastID = id
		}
		if ev.Payload != nil && ev.Payload.Score != nil && ev.Payload.Score.Direction == worldmachine.ScoreHostRule {
			if ev.Envelope.AuthorEntityID != wmHostRuleScorerEntityID {
				t.Fatalf("score author = %q, want %q", ev.Envelope.AuthorEntityID, wmHostRuleScorerEntityID)
			}
			if ev.Envelope.AuthorEntityID == ev.Payload.Score.SubjectEntityID {
				t.Fatalf("Law L8 violated: scorer == subject (%s)", ev.Envelope.AuthorEntityID)
			}
			if math.Abs(ev.Payload.Score.Value-0.96) > 1e-6 {
				t.Fatalf("host_rule score = %v, want 0.96", ev.Payload.Score.Value)
			}
		}
	}
	if forecastID == "" {
		t.Fatal("no egress forecast committed")
	}
	chk, err := worldmachine.CheckForecast(snap, forecastID)
	if err != nil {
		t.Fatalf("CheckForecast: %v", err)
	}
	if !chk.LiveMet || chk.WitnessSourceID == "" {
		t.Fatalf("met egress forecast not witnessed by its source: %+v", chk)
	}
}
