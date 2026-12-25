package worldmachine

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

var perfBase = time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)

// perfSnapshot is a Paper-shaped scope: many backed sources, a tenth of them
// owner-private or desk-authored, and prominence forecasts over a shared pool
// of topical entities, two thirds of them settled.
func perfSnapshot(sources, forecasts, entities int) *Snapshot {
	snap := &Snapshot{
		Entities: map[string]Entity{}, Sources: map[string]Source{}, Events: map[string]Event{},
		Backings: map[string]Backing{}, Citations: map[string]Citation{},
		Supersessions: map[string]string{}, Settlements: map[string]HorizonSettlement{},
		backingHashes: map[string]string{},
	}
	ent := func(i int) string { return fmt.Sprintf("ent:%03d", i%entities) }
	for i := 0; i < sources; i++ {
		src := Source{
			ID:        fmt.Sprintf("src-%06d", i),
			ArrivedAt: perfBase.Add(time.Duration(i%2000) * time.Minute),
			Mentions:  []string{ent(i), ent(i * 7), ent(i)},
			Metadata:  map[string]string{"provenance_labels": "world_untrusted,capture"},
		}
		switch i % 20 {
		case 0:
			src.Metadata["owner_private"] = "true"
		case 1:
			src.SourceDeskID = "desk:x"
		}
		snap.Sources[src.ID] = src
		evID := fmt.Sprintf("wm:capture_outcome:%06d", i)
		snap.Backings[src.ID] = Backing{SourceID: src.ID, EventID: evID}
		snap.backingHashes[src.ID] = "h"
	}
	for i := 0; i < forecasts; i++ {
		id := fmt.Sprintf("wm:prominence:doc-%03d:r:24h", i)
		at := perfBase.Add(time.Duration(i%500) * time.Minute)
		lo := float64(2)
		claim := &ClaimSpec{Probability: 0.6, Horizon: at.Add(24 * time.Hour), TargetKind: ProminenceTargetKind, Summary: "p"}
		if i%3 == 0 {
			claim.RangeMin = &lo
		}
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID: id, AuthorEntityID: fmt.Sprintf("desk:a%d", i%9), Stroke: StrokeForecast, Tense: TenseForecast,
				BackingKind: BackingClaim, CreatedAt: at, Horizon: at.Add(24 * time.Hour),
				JoinedEntities: []string{ent(i), ent(i + 1)}, TopicTags: []string{ProminenceTopicTag, fmt.Sprintf("doc:doc-%03d", i), "horizon:24h"},
			},
			Payload: &EventPayload{Claim: claim},
		}
		if i%3 != 1 {
			v := VerdictMet
			if i%2 == 0 {
				v = VerdictLapsed
			}
			snap.Settlements[id] = HorizonSettlement{ForecastEventID: id, Verdict: v}
		}
	}
	story := NewsroomStoryEntityID("story-a")
	id := textureRevEventPrefix + "story-a:1"
	snap.Events[id] = Event{Envelope: EventEnvelope{
		ID: id, AuthorEntityID: story, Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: perfBase,
		JoinedEntities: []string{ent(1), ent(2), ent(3), ent(4), ent(5), ent(6)},
	}}
	return snap
}

func BenchmarkStoryRelatedAndPredictions(b *testing.B) {
	snap := perfSnapshot(8000, 300, 40)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		StoryRelatedAndPredictions(snap, "story-a", nil, 10, 10)
	}
}

// BenchmarkSnapshotCacheApplyAfterSharedRead is one committed source write
// while a reader holds the shared snapshot.
func BenchmarkSnapshotCacheApplyAfterSharedRead(b *testing.B) {
	scope := Scope{OwnerID: "o", ComputerID: "c"}
	base := perfSnapshot(8000, 300, 40)
	c := NewSnapshotCache()
	wm := NewStore(nil, scope)
	obj, err := wm.marshalObject(KindSource, "src-new", Source{ID: "src-new"}, nil, perfBase)
	if err != nil {
		b.Fatal(err)
	}
	load := func(context.Context) (*Snapshot, error) { return base, nil }
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.GetShared(ctx, scope, load); err != nil {
			b.Fatal(err)
		}
		c.ApplyObjects(scope, []objectgraph.Object{obj})
	}
}
