package worldmachine

// Wave P5a benchmarks. BenchmarkWaveP5aSweepUnbatched uses only API that
// exists before P5a, so it can be run against origin/main for the baseline.

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	p5aBenchBeats  = 24
	p5aBenchPieces = 40
	p5aBenchEvents = 4000
)

func newP5aBenchStore(b *testing.B) (*Store, []string) {
	b.Helper()
	ctx := context.Background()
	og := objectgraph.NewMemoryStore()
	wm := NewStoreReadWrite(og, og, Scope{OwnerID: "o-p5a-bench", ComputerID: "c"}, NewSnapshotCache())
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var specs []NewsroomBeatSpec
	var ids []string
	for i := 0; i < p5aBenchBeats; i++ {
		slug := fmt.Sprintf("beat-%02d", i)
		specs = append(specs, NewsroomBeatSpec{Slug: slug, TopicEntities: []string{fmt.Sprintf("entity:t%d", i)}})
		ids = append(ids, NewsroomBeatPrefix+slug)
	}
	if _, err := BootstrapNewsroomTree(ctx, wm, specs, t0); err != nil {
		b.Fatal(err)
	}
	for i := 0; i < p5aBenchEvents; i++ {
		ev := Event{
			Envelope: EventEnvelope{
				ID: fmt.Sprintf("ev:bench:%05d", i), AuthorEntityID: ids[i%len(ids)], Stroke: StrokeForecast,
				Tense: TenseForecast, BackingKind: BackingClaim, CreatedAt: t0, Horizon: t0.Add(48 * time.Hour),
				JoinedEntities: []string{fmt.Sprintf("entity:t%d", i%p5aBenchBeats)},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.5, Horizon: t0.Add(48 * time.Hour)}},
		}
		if err := wm.Call(ctx, ev); err != nil {
			b.Fatal(err)
		}
	}
	return wm, ids
}

func p5aBenchInputs(ids []string, iter int) []ParentGroundForecastInput {
	t0 := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	out := make([]ParentGroundForecastInput, 0, p5aBenchPieces)
	for i := 0; i < p5aBenchPieces; i++ {
		out = append(out, ParentGroundForecastInput{
			ParentDeskID: ids[i%len(ids)], JoinedEntities: []string{fmt.Sprintf("entity:p%d", i)},
			Probability: 0.6, CreatedAt: t0, Horizon: t0.Add(time.Duration(iter+1) * time.Hour),
		})
	}
	return out
}

// p5aReader is a concurrent reader: it pins the current version and reads the
// lifecycle and the scores, as the Paper's readers do during the sweep.
func p5aReader(b *testing.B, wm *Store, beatID string) {
	snap, err := wm.SharedSnapshot(context.Background())
	if err != nil {
		b.Fatal(err)
	}
	_ = latestValidatedScores(snap)
	_ = BeatLifecycle(snap, beatID)
}

func BenchmarkWaveP5aSweepUnbatched(b *testing.B) {
	wm, ids := newP5aBenchStore(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		for _, in := range p5aBenchInputs(ids, n) {
			p5aReader(b, wm, in.ParentDeskID)
			if _, err := RecordParentGroundForecast(ctx, wm, in); err != nil {
				b.Fatal(err)
			}
		}
	}
}
