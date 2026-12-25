package worldmachine

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func snapshotFingerprint(t testing.TB, s *Snapshot) string {
	raw, err := json.Marshal([]any{s, s.backingHashes})
	if err != nil {
		t.Error(err)
	}
	return string(raw)
}

func mapPointer(m any) uintptr { return reflect.ValueOf(m).Pointer() }

func kindObjects(t *testing.T, wm *Store, tag string) map[string]objectgraph.Object {
	t.Helper()
	at := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	obj := func(kind objectgraph.ObjectKind, id string, v any) objectgraph.Object {
		o, err := wm.marshalObject(kind, id, v, nil, at)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	return map[string]objectgraph.Object{
		"entity":       obj(KindEntity, "ent-"+tag, Entity{ID: "ent-" + tag}),
		"source":       obj(KindSource, "src-"+tag, Source{ID: "src-" + tag}),
		"event":        obj(KindEvent, "ev-"+tag, Event{Envelope: EventEnvelope{ID: "ev-" + tag}}),
		"backing":      obj(KindBacking, "src-"+tag, Backing{SourceID: "src-" + tag, EventID: "ev-" + tag}),
		"citation":     obj(KindCitation, "cite-"+tag, Citation{FromEventID: "a-" + tag, ToEventID: "b-" + tag, Kind: CiteSupports}),
		"supersession": obj(KindCitation, "sup-"+tag, Citation{FromEventID: "new-" + tag, ToEventID: "old-" + tag, Kind: CiteSupersedes}),
		"settlement":   obj(KindSettlement, "st-"+tag, HorizonSettlement{ForecastEventID: "st-" + tag}),
	}
}

func snapshotMapPointers(s *Snapshot) map[string]uintptr {
	return map[string]uintptr{
		"entity": mapPointer(s.Entities), "source": mapPointer(s.Sources), "event": mapPointer(s.Events),
		"backing": mapPointer(s.Backings), "hashes": mapPointer(s.backingHashes), "citation": mapPointer(s.Citations),
		"supersession": mapPointer(s.Supersessions), "settlement": mapPointer(s.Settlements),
	}
}

// Each write kind copies exactly its own maps, and a later write of another
// kind with no read between still copies the maps the held snapshot shares.
func TestApplyObjectsCopiesOnlyTouchedMapsAndNeverChangesAHeldSnapshot(t *testing.T) {
	scope := Scope{OwnerID: "o", ComputerID: "c"}
	wm := NewStore(nil, scope)
	ctx := context.Background()
	load := func(context.Context) (*Snapshot, error) { return perfSnapshot(40, 6, 4), nil }
	kinds := []string{"entity", "source", "event", "backing", "citation", "supersession", "settlement"}
	for _, kind := range kinds {
		c := NewSnapshotCache()
		held, err := c.GetShared(ctx, scope, load)
		if err != nil {
			t.Fatal(err)
		}
		before := snapshotFingerprint(t, held)
		c.ApplyObjects(scope, []objectgraph.Object{kindObjects(t, wm, "one")[kind]})
		next, err := c.GetShared(ctx, scope, load)
		if err != nil {
			t.Fatal(err)
		}
		was, is := snapshotMapPointers(held), snapshotMapPointers(next)
		for name := range was {
			touched := name == kind || (kind == "backing" && name == "hashes")
			if touched == (was[name] == is[name]) {
				t.Errorf("write of %s: map %s copied=%v", kind, name, was[name] != is[name])
			}
		}
		if snapshotFingerprint(t, held) != before || snapshotFingerprint(t, next) == before {
			t.Errorf("write of %s: held snapshot changed, or the write is missing", kind)
		}
	}

	c := NewSnapshotCache()
	held, err := c.GetShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshotFingerprint(t, held)
	for i, kind := range append(kinds, kinds...) {
		c.ApplyObjects(scope, []objectgraph.Object{kindObjects(t, wm, fmt.Sprint(i))[kind]})
	}
	if snapshotFingerprint(t, held) != before {
		t.Fatal("writes with no read between them changed a held snapshot")
	}
}

func TestSharedReadersAndApplyWritersAreRaceFree(t *testing.T) {
	scope := Scope{OwnerID: "o", ComputerID: "c"}
	wm := NewStore(nil, scope)
	ctx := context.Background()
	c := NewSnapshotCache()
	load := func(context.Context) (*Snapshot, error) { return perfSnapshot(60, 12, 5), nil }
	var objs []objectgraph.Object
	for i := range 40 {
		for _, o := range kindObjects(t, wm, fmt.Sprint(i)) {
			objs = append(objs, o)
		}
	}
	if _, err := c.GetShared(ctx, scope, load); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 15 {
				snap, err := c.GetShared(ctx, scope, load)
				if err != nil {
					t.Error(err)
					return
				}
				first := snapshotFingerprint(t, snap)
				StoryRelatedAndPredictions(snap, "story-a", nil, 5, 5)
				if snapshotFingerprint(t, snap) != first {
					t.Error("a held snapshot changed")
					return
				}
			}
		}()
	}
	for w := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := w; i < len(objs); i += 2 {
				c.ApplyObjects(scope, []objectgraph.Object{objs[i]})
			}
		}()
	}
	wg.Wait()
}

// The read-only callers moved to SharedSnapshot: views and the writing
// operations that decide from a snapshot run concurrently over one scope and
// never change a snapshot another caller holds.
func TestReadOnlyCallersShareOneSnapshotWithoutChangingIt(t *testing.T) {
	ctx := context.Background()
	wm, _, _ := newCacheTestStore(t)
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	if _, err := wm.SharedSnapshot(ctx); err != nil {
		t.Fatal(err)
	}
	writeEveryKind(t, wm, now)
	if _, err := RecordStoryProminenceForecasts(ctx, wm, StoryProminenceInput{
		StoryDocID: "d1", RevisionKey: "r1", AuthorEntityID: "desk:a", TopicalEntities: []string{"ent-w"},
		CreatedAt: now, Items: []ProminenceForecastItem{{HorizonHours: 1, Probability: 0.5}},
	}); err != nil {
		t.Fatal(err)
	}
	held, err := wm.SharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := wm.SharedSnapshot(ctx); again != held {
		t.Fatal("two reads with no write between them copied the snapshot")
	}
	before := snapshotFingerprint(t, held)

	views := func() {
		StoryProminenceScore(held, "d1", now)
		TopStoryProminence(held, now, 10)
		StoryRelatedAndPredictions(held, "d1", []string{"ent-w"}, 10, 10)
		NewsroomTreeSnapshot(held)
		CaptureCompressionTrust(held, CorpusEntityID)
		ComputeSelfCitationStats(held)
		_, _ = AnonAggregate(held, AnonAggregateParams{Now: now, MinK: 5})
		buildNewsroomIndex(held)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 5 {
				views()
			}
		}()
	}
	for i := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			at := now.Add(time.Duration(i+5) * time.Hour)
			if _, err := RecordStoryProminenceForecasts(ctx, wm, StoryProminenceInput{
				StoryDocID: "d1", RevisionKey: fmt.Sprintf("r%d", i+2), AuthorEntityID: "desk:a", TopicalEntities: []string{"ent-w"},
				CreatedAt: at, Items: []ProminenceForecastItem{{HorizonHours: 1, Probability: 0.5}}, SupersedePrevious: true,
			}); err != nil {
				// Concurrent supersession of one head is a legal refusal.
				t.Log(err)
			}
			if _, err := SettleDueForecasts(ctx, wm, at.Add(48*time.Hour)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if snapshotFingerprint(t, held) != before {
		t.Fatal("a read-only caller or a later write changed a held shared snapshot")
	}
}
