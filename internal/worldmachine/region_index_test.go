package worldmachine

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"time"
)

// Every write the index takes must leave it answering as an index built fresh
// from the same snapshot would, and as the full scan does. Failure list items
// 1-7 of ingest_equivalence_test.go, one write at a time.
func TestRegionIndexMatchesFullScanAfterEveryWrite(t *testing.T) {
	ctx := context.Background()
	wm := ingestStore(t)
	g := ingestGen{rand.New(rand.NewSource(99))}
	seedIngestGraph(t, wm, g, 60)
	snap, err := wm.loadSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	index := newRegionIndex(snap, nil)

	outcomes := []string{}
	for i := range 60 {
		if i%4 != 0 {
			outcomes = append(outcomes, fmt.Sprintf("seed:out:%03d", i))
		}
	}
	orphan := 0
	check := func(step int, write string) {
		t.Helper()
		query := NeighborhoodQuery{Entities: g.entities(), Limit: 1 + g.r.Intn(30)}
		switch step % 4 {
		case 1:
			query.Entities, query.TopicTags = nil, []string{g.tag(), g.tag()}
		case 2:
			query.Vector, query.MinSimilarity = g.vector(), 0.3
		case 3:
			query.Window = &TimeSpan{Start: ingestBase, End: ingestBase.Add(40 * time.Minute)}
		}
		private := step%3 == 0
		got := index.localRegion(query, private)
		want := LoadCaptureLocalRegion(snap, query, private)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("step %d after %s: region differs from the full scan\n got %d neighbours\nwant %d", step, write, len(got.Neighbors), len(want.Neighbors))
		}
		fresh := newRegionIndex(snap, nil)
		for _, item := range want.Neighbors {
			a, b := index.target(item.Event), fresh.target(item.Event)
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("step %d after %s: cached values of %s are stale: %+v want %+v", step, write, item.Event.Envelope.ID, a, b)
			}
		}
	}

	check(0, "nothing")
	for step := 1; step <= 600; step++ {
		at := ingestBase.Add(time.Duration(g.r.Intn(200)) * time.Minute)
		source := func(id string) Source {
			return Source{ID: id, ArrivedAt: at, Mentions: g.entities(), OriginPublisher: fmt.Sprintf("o%d.example.org", g.r.Intn(5)),
				Metadata: map[string]string{"title": g.text(5)}}
		}
		event := outcomes[g.r.Intn(len(outcomes))]
		var write string
		switch g.r.Intn(5) {
		case 0:
			id := fmt.Sprintf("new:%d", step)
			index.putSource(source(id))
			index.putBacking(Backing{SourceID: id, EventID: event, AttachedAt: at})
			write = "source then backing"
		case 1:
			orphan++
			index.putBacking(Backing{SourceID: fmt.Sprintf("late:%d", orphan), EventID: event, AttachedAt: at})
			write = "backing without its source"
		case 2:
			if orphan == 0 {
				continue
			}
			index.putSource(source(fmt.Sprintf("late:%d", 1+g.r.Intn(orphan))))
			write = "a source for a committed backing, or its replacement"
		case 3:
			id := fmt.Sprintf("open:%d", step)
			index.putEvent(id, Event{Envelope: EventEnvelope{ID: id, Stroke: StrokeOutcome, BackingKind: BackingSources,
				CreatedAt: at, JoinedEntities: g.entities(), TopicTags: []string{g.tag()}}})
			outcomes = append(outcomes, id)
			write = "an opened event"
		case 4:
			if g.r.Intn(3) == 0 {
				index.putEvent(event, Event{})
				write = "an event overwritten empty"
			} else {
				index.putEvent(event, Event{Envelope: EventEnvelope{ID: event, Stroke: StrokeForecast, CreatedAt: at,
					JoinedEntities: g.entities(), TopicTags: []string{g.tag()}}})
				write = "an event overwritten"
			}
		}
		check(step, write)
	}
}
