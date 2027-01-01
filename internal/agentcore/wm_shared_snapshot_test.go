package agentcore

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/laneci"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// The world-view, replay and lane-CI reads that take a shared snapshot run
// concurrently over one value without changing it, nested slices included.
func TestWorldMachineReadOnlyViewsLeaveSharedSnapshotUnchanged(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	ev := func(id string, stroke worldmachine.Stroke) worldmachine.Event {
		return worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id, AuthorEntityID: laneci.DeskChoirSoftwareID, Stroke: stroke, CreatedAt: now,
				Horizon: now.Add(time.Hour), JoinedEntities: []string{"z", "a"}, TopicTags: []string{"z", "a"},
				ProvenanceLabels: []string{"z", "a"},
			},
			Payload: &worldmachine.EventPayload{
				Claim:  &worldmachine.ClaimSpec{Probability: 0.5},
				Lesson: &worldmachine.LessonSpec{Text: "t", ScopeDeskID: laneci.DeskChoirSoftwareID, TargetEntities: []string{"z", "a"}, ProvenanceLabels: []string{"z", "a"}},
			},
		}
	}
	snap := &worldmachine.Snapshot{
		Entities: map[string]worldmachine.Entity{"desk:d": {ID: "desk:d", Kind: worldmachine.EntityDesk}},
		Sources:  map[string]worldmachine.Source{"s": {ID: "s", ArrivedAt: now.Add(time.Minute), Mentions: []string{"z", "a"}}},
		Events: map[string]worldmachine.Event{
			"f": ev("f", worldmachine.StrokeForecast),
			"l": ev("l", worldmachine.StrokeLesson),
		},
		Backings:      map[string]worldmachine.Backing{"s": {SourceID: "s", EventID: "l"}},
		Citations:     map[string]worldmachine.Citation{},
		Supersessions: map[string]string{},
		Settlements:   map[string]worldmachine.HorizonSettlement{},
	}
	fingerprint := func() string {
		raw, err := json.Marshal(snap)
		if err != nil {
			t.Error(err)
		}
		return string(raw)
	}
	before := fingerprint()
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buildWorldViewSummary(snap, "c", yaegikernel.WorldViewPayload{IncludeTrust: true}, now.Add(2*time.Hour))
			if _, _, err := encodeWorldMachineReplayBounded(snap, 1<<20); err != nil {
				t.Error(err)
			}
			laneci.PredictRunFailureProb(snap, laneci.DeskChoirSoftwareID, laneci.WorkflowRun{HeadBranch: "lane/x"}, nil)
			wmCIRunHasOutcome(snap, 1)
			wmScoreDirection(snap, "a", "desk:d", false)
			wmProminenceTopicalEntities(context.Background(), nil, snap.Sources["s"].Mentions, nil)
		}()
	}
	wg.Wait()
	if fingerprint() != before {
		t.Fatal("a read-only view changed the shared snapshot")
	}
}
