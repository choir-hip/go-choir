package worldmachine

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestStoryRevisionProminenceScoreCold(t *testing.T) {
	wm, db, cache := newCacheTestStore(t)
	ctx := t.Context()
	now := time.Now().UTC()
	in := StoryProminenceInput{StoryDocID: "story", RevisionKey: "rev", AuthorEntityID: NewsroomStoryEntityID("story"), CreatedAt: now, TopicalEntities: []string{"ent:grid"}, ValueProvenance: ProminenceValueDeclared}
	for _, h := range []int{1, 24, 168, 720, 6, 48} {
		in.Items = append(in.Items, ProminenceForecastItem{HorizonHours: h, Probability: .5})
	}
	events, err := RecordStoryProminenceForecasts(ctx, wm, in)
	if err != nil {
		t.Fatal(err)
	}
	sealed := events[0]
	sealed.Envelope.ID = ProminenceForecastEventID("story", "sealed", 1)
	sealed.Envelope.Sealed = true
	sealed.Envelope.PayloadDigest = "sha256:deadbeef"
	sealed.Payload = nil
	if err := wm.Call(ctx, sealed); err != nil {
		t.Fatal(err)
	}
	in.Items = in.Items[:1]
	in.RevisionKey = "default"
	in.ValueProvenance = ProminenceValueDefault
	if _, err := RecordStoryProminenceForecasts(ctx, wm, in); err != nil {
		t.Fatal(err)
	}
	in.RevisionKey = "private"
	in.ValueProvenance = ProminenceValueDeclared
	in.ProvenanceLabels = []string{OwnerPrivateCaptureLabel}
	if _, err := RecordStoryProminenceForecasts(ctx, wm, in); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	if _, err := SettleDueForecasts(ctx, wm, now); err != nil {
		t.Fatal(err)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cache.Reset()
	before := db.loads.Load()
	for _, key := range []string{"rev", "private", "default", "sealed", "later"} {
		want := StoryRevisionProminenceScore(snap, "story", key, now)
		got, err := wm.StoryRevisionProminenceScoreCold(ctx, " story ", " "+key+" ", []int{48, 6, 1, 6, -1, 0, 87601}, now)
		if err != nil || !reflect.DeepEqual(got, want) || got.HasProminence != (key == "rev") {
			t.Fatalf("%s got %+v, %v want %+v", key, got, err, want)
		}
		if key == "rev" && (len(got.Horizons) != 6 || !got.Horizons[0].Settled || got.Horizons[1].Settled) {
			t.Fatalf("missing settlement or horizons: %+v", got)
		}
	}
	if n := db.loads.Load() - before; n != 0 {
		t.Fatalf("cold read loaded %d snapshots", n)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := wm.StoryRevisionProminenceScoreCold(cancelled, "story", "rev", nil, now); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
