package worldmachine

import (
	"testing"
	"time"
)

// The counting SQL wrapper routes both author and full scope scans through
// ReadObjectSnapshotFiltered. Neither is needed for revision-backed writes.
func TestColdProminenceRevisionTargets(t *testing.T) {
	for _, tc := range []string{"active", "settled", "private", "superseded elsewhere"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			wm, db, cache := newCacheTestStore(t)
			at := time.Now().UTC().Add(-48 * time.Hour)
			old := reviewPromForecast(t, wm, "doc", "ent:grid", at, tc == "private")
			id := old.Envelope.ID
			switch tc {
			case "settled":
				if _, err := wm.SettleAtHorizon(ctx, id, at.Add(24*time.Hour)); err != nil {
					t.Fatal(err)
				}
			case "superseded elsewhere":
				other := old
				other.Envelope.ID = "fc:other"
				other.Envelope.SupersedesEventID = id
				other.Envelope.TopicTags = nil
				other.Payload = &EventPayload{Claim: &ClaimSpec{Probability: .45, TargetKind: "other"}}
				other.Envelope.CreatedAt = at.Add(time.Minute)
				if err := wm.Call(ctx, other); err != nil {
					t.Fatal(err)
				}
			}
			cache.Reset()
			db.loads.Store(0)
			events, err := RecordStoryProminenceForecasts(ctx, wm, StoryProminenceInput{
				StoryDocID: "doc", RevisionKey: "rev-2", AuthorEntityID: old.Envelope.AuthorEntityID, CreatedAt: at.Add(25 * time.Hour),
				TopicalEntities: []string{"ent:grid"}, SupersedePrevious: true, CandidateRevisionKeys: []string{"rev-1", "rev-1", "rev-2", "missing"},
				Items: []ProminenceForecastItem{{HorizonHours: 1, Probability: .6}, {HorizonHours: 6, Probability: .7}},
			})
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if tc == "active" {
				want = id
			}
			if n := db.loads.Load(); n != 0 {
				t.Fatalf("cold write scanned %d times", n)
			}
			for i, ev := range events {
				stored, ok, err := wm.GetEvent(ctx, ev.Envelope.ID)
				if !ok || err != nil || stored.Envelope.SupersedesEventID != want {
					t.Fatalf("item %d want target %q, got %+v, %v", i, want, stored.Envelope, err)
				}
				want = ""
			}
			if len(events) != 2 {
				t.Fatalf("got %d events", len(events))
			}
		})
	}
}
