package worldmachine

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"time"
)

func emptySnapshot() *Snapshot {
	return &Snapshot{
		Entities: map[string]Entity{}, Sources: map[string]Source{}, Events: map[string]Event{},
		Backings: map[string]Backing{}, Citations: map[string]Citation{},
		Supersessions: map[string]string{}, Settlements: map[string]HorizonSettlement{},
		backingHashes: map[string]string{},
	}
}

func addBacked(snap *Snapshot, src Source) {
	snap.Sources[src.ID] = src
	snap.Backings[src.ID] = Backing{SourceID: src.ID, EventID: "ev:" + src.ID}
}

func promForecast(id string, created, horizon time.Time, span TimeSpan, lo, hi *float64, ents ...string) Event {
	return Event{
		Envelope: EventEnvelope{ID: id, AuthorEntityID: "desk:a", Stroke: StrokeForecast, Tense: TenseForecast,
			BackingKind: BackingClaim, CreatedAt: created, Horizon: horizon, Span: span, JoinedEntities: ents},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.7, TargetKind: ProminenceTargetKind, Horizon: horizon, RangeMin: lo, RangeMax: hi}},
	}
}

func assertIndexedMatchesScan(t *testing.T, snap *Snapshot, nows []time.Time) {
	t.Helper()
	idx := newProminenceSourceIndex(snap)
	for _, now := range nows {
		for id := range snap.Events {
			want, werr := ProminenceCheck(snap, id, now)
			got, gerr := prominenceCheckIndexed(snap, id, now, idx)
			if (werr == nil) != (gerr == nil) || !reflect.DeepEqual(got, want) {
				t.Fatalf("forecast %s now %v:\n indexed %+v %v\n    scan %+v %v", id, now, got, gerr, want, werr)
			}
		}
	}
}

// Failure list (written before the index):
//  1. A source exactly at CreatedAt is counted (L4 is strict).
//  2. Span.Start, horizon, Span.End or now is excluded (they are inclusive).
//  3. An owner-private (metadata or label) or desk-authored source counts.
//  4. A source mentioning two joined entities, or one entity twice, counts twice.
//  5. The witness is not the earliest (arrival, ID) across entities.
//  6. An unbacked source counts.
func TestProminenceIndexedBoundariesAndExclusions(t *testing.T) {
	c := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	start, horizon, end, now := c.Add(time.Minute), c.Add(10*time.Hour), c.Add(9*time.Hour), c.Add(8*time.Hour)
	snap := emptySnapshot()
	src := func(id string, at time.Time, mentions ...string) Source {
		return Source{ID: id, ArrivedAt: at, Mentions: mentions}
	}
	addBacked(snap, src("at-created", c, "e:1"))
	addBacked(snap, src("before-start", c.Add(30*time.Second), "e:1"))
	addBacked(snap, src("at-start-b", start, "e:2"))
	addBacked(snap, src("at-start-a", start, "e:1", "e:2", "e:1"))
	addBacked(snap, src("mid", c.Add(2*time.Hour), "e:1", "e:1"))
	addBacked(snap, src("at-now", now, "e:2"))
	addBacked(snap, src("after-now", now.Add(time.Nanosecond), "e:2"))
	addBacked(snap, src("at-end", end, "e:1", "e:2"))
	addBacked(snap, src("after-end", end.Add(time.Nanosecond), "e:1"))
	addBacked(snap, src("at-horizon", horizon, "e:2"))
	private := src("private-meta", c.Add(time.Hour), "e:1")
	private.Metadata = map[string]string{"owner_private": "TRUE"}
	addBacked(snap, private)
	labelled := src("private-label", c.Add(time.Hour), "e:1")
	labelled.Metadata = map[string]string{"provenance_labels": "world_untrusted," + OwnerPrivateCaptureLabel}
	addBacked(snap, labelled)
	desk := src("desk", c.Add(time.Hour), "e:1")
	desk.SourceDeskID = "desk:x"
	addBacked(snap, desk)
	snap.Sources["unbacked"] = src("unbacked", c.Add(time.Hour), "e:1")

	lo, hi := 2.0, 4.0
	span := TimeSpan{Start: start, End: end}
	snap.Events["multi"] = promForecast("multi", c, horizon, span, &lo, &hi, "e:1", "e:2", "doc:x")
	snap.Events["single"] = promForecast("single", c, horizon, span, nil, nil, "e:1")
	snap.Events["nospan"] = promForecast("nospan", c, horizon, TimeSpan{}, nil, &hi, "e:1", "e:2")
	snap.Events["nohorizon"] = promForecast("nohorizon", c, time.Time{}, TimeSpan{}, &lo, nil, "e:2")
	snap.Events["zerocreated"] = promForecast("zerocreated", time.Time{}, horizon, TimeSpan{}, nil, nil, "e:1")
	snap.Events["notopical"] = promForecast("notopical", c, horizon, span, nil, nil, "doc:x")
	snap.Events["settled"] = promForecast("settled", c, horizon, span, &lo, nil, "e:1", "e:2")
	snap.Settlements["settled"] = HorizonSettlement{ForecastEventID: "settled", Verdict: VerdictLapsed}

	got, err := prominenceCheckIndexed(snap, "multi", now, newProminenceSourceIndex(snap))
	if err != nil {
		t.Fatal(err)
	}
	// at-start-a, at-start-b, mid, at-now; at-end and later are after now.
	if got.ObservedCount != 4 || got.WitnessSourceID != "at-start-a" || got.WitnessEventID != "ev:at-start-a" {
		t.Fatalf("multi at now: %+v", got)
	}
	got, _ = prominenceCheckIndexed(snap, "multi", time.Time{}, newProminenceSourceIndex(snap))
	if got.ObservedCount != 6 { // plus after-now and at-end
		t.Fatalf("multi with no now: %+v", got)
	}
	assertIndexedMatchesScan(t, snap, []time.Time{{}, c, start, now, end, horizon, horizon.Add(time.Hour), now.In(time.FixedZone("x", 3600))})
}

func TestProminenceIndexedMatchesScanOnRandomScopes(t *testing.T) {
	base := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	at := func(r *rand.Rand) time.Time { return base.Add(time.Duration(r.Intn(40)) * time.Minute) }
	for seed := range 30 {
		r := rand.New(rand.NewSource(int64(seed)))
		ent := func() string { return fmt.Sprintf("e:%d", r.Intn(6)) }
		snap := emptySnapshot()
		for i := range 80 {
			s := Source{ID: fmt.Sprintf("s%02d", i), ArrivedAt: at(r)}
			for range r.Intn(4) {
				s.Mentions = append(s.Mentions, ent())
			}
			switch r.Intn(8) {
			case 0:
				s.Metadata = map[string]string{"owner_private": "true"}
			case 1:
				s.SourceDeskID = "desk:y"
			}
			addBacked(snap, s)
		}
		for i := range 25 {
			var span TimeSpan
			if r.Intn(2) == 0 {
				span = TimeSpan{Start: at(r), End: at(r)}
			}
			var lo, hi *float64
			if r.Intn(2) == 0 {
				v := float64(r.Intn(5))
				lo = &v
			}
			if r.Intn(3) == 0 {
				v := float64(r.Intn(20))
				hi = &v
			}
			var horizon time.Time
			if r.Intn(4) != 0 {
				horizon = at(r)
			}
			id := fmt.Sprintf("f%02d", i)
			snap.Events[id] = promForecast(id, at(r), horizon, span, lo, hi, ent(), ent(), ent())
			if r.Intn(3) == 0 {
				snap.Settlements[id] = HorizonSettlement{ForecastEventID: id, Verdict: VerdictMet}
			}
		}
		assertIndexedMatchesScan(t, snap, []time.Time{{}, at(r), at(r)})
	}
}

// Every prominence prediction StoryRelatedAndPredictions returns carries the
// verdict the full-scan ProminenceCheck gives, settled or not.
func TestStoryPredictionVerdictsMatchProminenceCheck(t *testing.T) {
	snap := perfSnapshot(600, 90, 12)
	_, preds := StoryRelatedAndPredictions(snap, "story-a", nil, 1000, 1000)
	settled, open := 0, 0
	for _, p := range preds {
		want, err := ProminenceCheck(snap, p.EventID, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		if p.Settled != want.Settled || p.EffectiveMet != want.EffectiveMet {
			t.Fatalf("%s: got settled=%v met=%v, want %v %v", p.EventID, p.Settled, p.EffectiveMet, want.Settled, want.EffectiveMet)
		}
		if p.Settled {
			settled++
		} else {
			open++
		}
	}
	if settled == 0 || open == 0 {
		t.Fatalf("fixture covers settled=%d open=%d", settled, open)
	}
}
