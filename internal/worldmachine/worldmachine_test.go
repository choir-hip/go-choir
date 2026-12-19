package worldmachine_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Failure list for K9 Station WM1 (written BEFORE implementation, per the testing rule):
//
// F1  (Strict per-source L4, TLC Finding 1): A pre-call source mentioning E attached to an
//     outcome event plus a post-call source mentioning Other attached to the SAME event MUST NOT
//     witness a forecast joining {E}. Only a strictly post-call source that ITSELF mentions a
//     joined entity within [max(called, span.start), horizon] witnesses the forecast.
// F2  (Grace-buffered horizon settlement L3, TLC Finding 2): SettleAtHorizon MUST refuse before
//     now > horizon + grace (ErrBeforeGrace), stamp once idempotently after grace, and NEVER flip
//     when late sources attach, split, or merge afterward.
// F3  (Lossless Split/Merge & unique backing L2): Attach refuses double-attach; Split refuses
//     empty subset, full subset, unknown source, or occupied target and preserves the exact
//     backing set atomically; Merge refuses empty/same and moves all backings without loss or
//     duplication.
// F4  (R92 forecast supersession): Call with SupersedesEventID validates same author, live
//     forecast, unsuperseded, and unsettled; superseded forecast receives zero new MatchSource
//     deliveries yet still settles silently after horizon + grace (ShouldWake == false).
// F5  (Law L1 replay order-invariance & Law L5 pure scoring): Replaying the same valid operations
//     in different valid orders produces identical derived views; computing views and scores
//     never mutates stored rows.
// F6  (R35-R38 self + multi-directional external scoring & difference signal): Self-score and
//     external scores (supervisory, inverse, cross_desk, world, host_rule, texture_vs_capture)
//     are enforced (self must match author, external must differ from author); SelfVsExternalDifference
//     computes exact signed deltas keyed by desk entity ID; self-scores alone NEVER move SourceTrust
//     or CorpusReputation.
// F7  (Lessons = world modeling vs. Trust = sources/channels): WorldModelLessons returns active
//     unretracted lessons + ancestor desk hand-downs with each lesson's own forecast status;
//     SourceTrust computes multiplicative relational trust (>0, N, interval, NTooSmall);
//     CorpusReputation(e) equals SourceTrust("corpus:choir", e).
// F8  (Law L9 underlying-outlet corroboration): UnderlyingOutlets walks backs and cites
//     recursively with cycle protection to distinct external OriginPublishers; citing a Choir
//     story counts strictly as its underlying external outlets and never double-counts a wire.
// F9  (R93/R97 options carry-vs-exercise): CarryExerciseScore over a superseding chain orders
//     held-to-the-end > late-high-only > held-then-abandoned-late > low-all-along and exposes
//     carryWeight cleanly.
// F10 (R51/R65/R69 unified neighborhood + virtual vector edges + Law L8): Neighborhood combines
//     shared entities, topic tags, and cosine similarity over attached vectors; MatchSource never
//     emits a self-delivery (sender == receiver).
// F11 (Seams + real objectgraph SQLStore persistence & custody): Separable Envelope + Payload
//     allows a Sealed forecast (nil Payload, non-empty PayloadDigest) to match subscriptions and
//     settle at horizon; InterventionMode is preserved; every mutation passes objectgraph.CheckWriteAs
//     and round-trips through BOTH MemoryStore and real SQLite objectgraph.SQLStore.

func newMemoryWM(t *testing.T) *worldmachine.Store {
	t.Helper()
	return worldmachine.NewStore(objectgraph.NewMemoryStore(), worldmachine.Scope{
		OwnerID:    "owner-test",
		ComputerID: "comp-test",
	})
}

func newSQLWM(t *testing.T) (*worldmachine.Store, *objectgraph.SQLStore) {
	t.Helper()
	db := dbxtest.SQLite(t).Write
	og := objectgraph.NewSQLStore(db)
	if err := og.EnsureSchema(context.Background()); err != nil {
		t.Fatalf("ensure sqlstore schema: %v", err)
	}
	wm := worldmachine.NewStore(og, worldmachine.Scope{
		OwnerID:    "owner-sql",
		ComputerID: "comp-sql",
	})
	return wm, og
}

func baseTime() time.Time {
	return time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
}

func mustPutEntity(t *testing.T, s *worldmachine.Store, e worldmachine.Entity) {
	t.Helper()
	if err := s.PutEntity(context.Background(), e); err != nil {
		t.Fatalf("PutEntity(%s): %v", e.ID, err)
	}
}

func TestF1StrictPerSourceL4RejectsPhantomEventUnion(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()

	mustPutEntity(t, s, worldmachine.Entity{ID: "desk:ci", Kind: worldmachine.EntityDesk, Label: "CI Beat", CreatedAt: t0})
	mustPutEntity(t, s, worldmachine.Entity{ID: "gate:entries", Kind: worldmachine.EntitySoftwareHandle, Label: "check-entries", CreatedAt: t0})
	mustPutEntity(t, s, worldmachine.Entity{ID: "gate:other", Kind: worldmachine.EntitySoftwareHandle, Label: "other-gate", CreatedAt: t0})

	// Outcome event opened at t0.
	if err := s.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "ev:out1",
			AuthorEntityID: "desk:capture",
			Stroke:         worldmachine.StrokeOutcome,
			Tense:          worldmachine.TenseNowcast,
			BackingKind:    worldmachine.BackingSources,
			CreatedAt:      t0,
		},
	}); err != nil {
		t.Fatalf("OpenOutcomeEvent: %v", err)
	}

	// sPre arrives at t0 mentioning gate:entries (BEFORE the forecast is called at t0+10m).
	if err := s.Arrive(ctx, worldmachine.Source{
		ID:              "src:pre",
		ArrivedAt:       t0,
		BodyRef:         "cap://pre",
		OriginPublisher: "github-actions",
		Mentions:        []string{"gate:entries"},
	}); err != nil {
		t.Fatalf("Arrive pre: %v", err)
	}
	if err := s.Attach(ctx, "src:pre", "ev:out1", "desk:capture", t0.Add(time.Minute)); err != nil {
		t.Fatalf("Attach pre: %v", err)
	}

	// Forecast called at t0+10m joining gate:entries, horizon t0+1h, grace 5m.
	callAt := t0.Add(10 * time.Minute)
	horizon := t0.Add(time.Hour)
	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "fc:1",
			AuthorEntityID: "desk:ci",
			Stroke:         worldmachine.StrokeForecast,
			Tense:          worldmachine.TenseForecast,
			BackingKind:    worldmachine.BackingClaim,
			CreatedAt:      callAt,
			Horizon:        horizon,
			GraceBuffer:    5 * time.Minute,
			JoinedEntities: []string{"gate:entries"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: 0.75,
				Horizon:     horizon,
				GraceBuffer: 5 * time.Minute,
				Summary:     "check-entries will fail on next lane push",
			},
		},
	}); err != nil {
		t.Fatalf("Call fc:1: %v", err)
	}

	// sPostOther arrives AFTER callAt (t0+20m), attached to the SAME ev:out1, mentioning ONLY gate:other.
	if err := s.Arrive(ctx, worldmachine.Source{
		ID:              "src:post-other",
		ArrivedAt:       t0.Add(20 * time.Minute),
		BodyRef:         "cap://post-other",
		OriginPublisher: "github-actions",
		Mentions:        []string{"gate:other"},
	}); err != nil {
		t.Fatalf("Arrive post-other: %v", err)
	}
	if err := s.Attach(ctx, "src:post-other", "ev:out1", "desk:capture", t0.Add(21*time.Minute)); err != nil {
		t.Fatalf("Attach post-other: %v", err)
	}

	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	// Under legacy union semantics, ev:out1 has union {gate:entries, gate:other} and max time t0+20m.
	// Under strict per-source L4, fc:1 MUST NOT be met!
	chk, err := worldmachine.CheckForecast(snap, "fc:1")
	if err != nil {
		t.Fatalf("CheckForecast: %v", err)
	}
	if chk.LiveMet {
		t.Fatalf("F1 violated: phantom union matched fc:1 via witness=%q", chk.WitnessSourceID)
	}

	// A source arriving AT callAt (not strictly after) mentioning gate:entries also MUST NOT witness fc:1.
	if err := s.Arrive(ctx, worldmachine.Source{
		ID:              "src:at-call",
		ArrivedAt:       callAt,
		BodyRef:         "cap://at-call",
		OriginPublisher: "github-actions",
		Mentions:        []string{"gate:entries"},
	}); err != nil {
		t.Fatalf("Arrive at-call: %v", err)
	}
	if err := s.Attach(ctx, "src:at-call", "ev:out1", "desk:capture", callAt); err != nil {
		t.Fatalf("Attach at-call: %v", err)
	}
	snap, err = s.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot 2: %v", err)
	}
	chk, err = worldmachine.CheckForecast(snap, "fc:1")
	if err != nil {
		t.Fatalf("CheckForecast 2: %v", err)
	}
	if chk.LiveMet {
		t.Fatalf("F1 violated: source arriving at exact call time witnessed fc:1")
	}

	// Now a strictly post-call source mentioning gate:entries within horizon DOES witness fc:1.
	if err := s.Arrive(ctx, worldmachine.Source{
		ID:              "src:post-match",
		ArrivedAt:       t0.Add(30 * time.Minute),
		BodyRef:         "cap://post-match",
		OriginPublisher: "github-actions",
		Mentions:        []string{"gate:entries"},
	}); err != nil {
		t.Fatalf("Arrive post-match: %v", err)
	}
	if err := s.Attach(ctx, "src:post-match", "ev:out1", "desk:capture", t0.Add(31*time.Minute)); err != nil {
		t.Fatalf("Attach post-match: %v", err)
	}
	snap, err = s.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot 3: %v", err)
	}
	chk, err = worldmachine.CheckForecast(snap, "fc:1")
	if err != nil {
		t.Fatalf("CheckForecast 3: %v", err)
	}
	if !chk.LiveMet || chk.WitnessSourceID != "src:post-match" {
		t.Fatalf("expected strict post-call witness src:post-match, got met=%v witness=%q", chk.LiveMet, chk.WitnessSourceID)
	}
}

func TestF2GraceBufferedSettlementNeverFlips(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()
	horizon := t0.Add(time.Hour)
	grace := 10 * time.Minute

	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "fc:grace",
			AuthorEntityID: "desk:ci",
			Stroke:         worldmachine.StrokeForecast,
			Tense:          worldmachine.TenseForecast,
			BackingKind:    worldmachine.BackingClaim,
			CreatedAt:      t0,
			Horizon:        horizon,
			GraceBuffer:    grace,
			JoinedEntities: []string{"job:build"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 0.6, Horizon: horizon, GraceBuffer: grace},
		},
	}); err != nil {
		t.Fatalf("Call: %v", err)
	}

	// Refuses at horizon and at exact horizon+grace (must be strictly after horizon+grace).
	for _, probe := range []time.Time{horizon, horizon.Add(grace)} {
		if _, err := s.SettleAtHorizon(ctx, "fc:grace", probe); !errors.Is(err, worldmachine.ErrBeforeGrace) {
			t.Fatalf("SettleAtHorizon(%v): got err=%v, want ErrBeforeGrace", probe, err)
		}
	}

	// After horizon+grace, stamps once as lapsed with ShouldWake=true.
	settleAt := horizon.Add(grace + time.Second)
	st, err := s.SettleAtHorizon(ctx, "fc:grace", settleAt)
	if err != nil {
		t.Fatalf("SettleAtHorizon after grace: %v", err)
	}
	if st.Verdict != worldmachine.VerdictLapsed || !st.ShouldWake {
		t.Fatalf("unexpected settlement: %+v", st)
	}

	// Late arrival of an in-horizon source attached AFTER settlement MUST NOT flip the stamped verdict.
	if err := s.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "ev:late",
			AuthorEntityID: "desk:capture",
			Stroke:         worldmachine.StrokeOutcome,
			Tense:          worldmachine.TensePast,
			BackingKind:    worldmachine.BackingSources,
			CreatedAt:      settleAt.Add(time.Minute),
		},
	}); err != nil {
		t.Fatalf("OpenOutcomeEvent: %v", err)
	}
	if err := s.Arrive(ctx, worldmachine.Source{
		ID:              "src:late",
		ArrivedAt:       t0.Add(30 * time.Minute),
		BodyRef:         "cap://late",
		OriginPublisher: "github-actions",
		Mentions:        []string{"job:build"},
	}); err != nil {
		t.Fatalf("Arrive late: %v", err)
	}
	if err := s.Attach(ctx, "src:late", "ev:late", "desk:capture", settleAt.Add(2*time.Minute)); err != nil {
		t.Fatalf("Attach late: %v", err)
	}

	// Re-calling SettleAtHorizon returns the exact original stamped verdict without flipping.
	st2, err := s.SettleAtHorizon(ctx, "fc:grace", settleAt.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("SettleAtHorizon idempotent: %v", err)
	}
	if st2.Verdict != worldmachine.VerdictLapsed || !st2.SettledAt.Equal(st.SettledAt) {
		t.Fatalf("F2 violated: settlement flipped from %+v to %+v", st, st2)
	}

	// Yet raw append-only source stays preserved so CheckForecast can still inspect LiveMet separately.
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	chk, err := worldmachine.CheckForecast(snap, "fc:grace")
	if err != nil {
		t.Fatalf("CheckForecast: %v", err)
	}
	if !chk.Settled || chk.EffectiveMet {
		t.Fatalf("expected EffectiveMet=false (locked to stamped lapsed), got %+v", chk)
	}
	if !chk.LiveMet || chk.WitnessSourceID != "src:late" {
		t.Fatalf("expected raw late source still visible in LiveMet for future retroactive scoring, got %+v", chk)
	}
}

func TestF3LosslessSplitMergeAndUniqueBacking(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()

	for _, id := range []string{"ev:a", "ev:b"} {
		if err := s.OpenOutcomeEvent(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID:             id,
				AuthorEntityID: "desk:capture",
				Stroke:         worldmachine.StrokeOutcome,
				Tense:          worldmachine.TenseNowcast,
				BackingKind:    worldmachine.BackingSources,
				CreatedAt:      t0,
			},
		}); err != nil {
			t.Fatalf("OpenOutcomeEvent(%s): %v", id, err)
		}
	}
	for i, id := range []string{"src:1", "src:2", "src:3"} {
		if err := s.Arrive(ctx, worldmachine.Source{
			ID:              id,
			ArrivedAt:       t0.Add(time.Duration(i+1) * time.Minute),
			BodyRef:         "cap://" + id,
			OriginPublisher: "wire-" + id,
			Mentions:        []string{"ent:" + id},
		}); err != nil {
			t.Fatalf("Arrive(%s): %v", id, err)
		}
	}

	if err := s.Attach(ctx, "src:1", "ev:a", "desk:capture", t0.Add(5*time.Minute)); err != nil {
		t.Fatalf("Attach src:1: %v", err)
	}
	if err := s.Attach(ctx, "src:2", "ev:a", "desk:capture", t0.Add(5*time.Minute)); err != nil {
		t.Fatalf("Attach src:2: %v", err)
	}
	// Double-attach MUST fail.
	if err := s.Attach(ctx, "src:1", "ev:b", "desk:capture", t0.Add(6*time.Minute)); !errors.Is(err, worldmachine.ErrAlreadyAttached) {
		t.Fatalf("double-attach: got %v, want ErrAlreadyAttached", err)
	}
	if err := s.Attach(ctx, "src:3", "ev:b", "desk:capture", t0.Add(6*time.Minute)); err != nil {
		t.Fatalf("Attach src:3: %v", err)
	}

	// Split refuses empty subset, full subset, unknown source, and already-existing target.
	newEv := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "ev:c",
			AuthorEntityID: "desk:capture",
			Stroke:         worldmachine.StrokeOutcome,
			Tense:          worldmachine.TenseNowcast,
			BackingKind:    worldmachine.BackingSources,
			CreatedAt:      t0.Add(7 * time.Minute),
		},
	}
	if err := s.Split(ctx, "ev:a", newEv, nil, "desk:capture", t0.Add(7*time.Minute)); err == nil {
		t.Fatal("Split empty subset succeeded, want error")
	}
	if err := s.Split(ctx, "ev:a", newEv, []string{"src:1", "src:2"}, "desk:capture", t0.Add(7*time.Minute)); err == nil {
		t.Fatal("Split full subset succeeded, want error")
	}
	if err := s.Split(ctx, "ev:a", newEv, []string{"src:3"}, "desk:capture", t0.Add(7*time.Minute)); err == nil {
		t.Fatal("Split source belonging to another event succeeded, want error")
	}
	occupiedTarget := newEv
	occupiedTarget.Envelope.ID = "ev:b"
	if err := s.Split(ctx, "ev:a", occupiedTarget, []string{"src:2"}, "desk:capture", t0.Add(7*time.Minute)); err == nil {
		t.Fatal("Split into existing event succeeded, want error")
	}

	// Valid Split moves src:2 from ev:a to fresh ev:c.
	if err := s.Split(ctx, "ev:a", newEv, []string{"src:2"}, "desk:capture", t0.Add(7*time.Minute)); err != nil {
		t.Fatalf("valid Split: %v", err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot after split: %v", err)
	}
	if got := worldmachine.OutcomeEventView(snap, "ev:a").SourceIDs; !reflect.DeepEqual(got, []string{"src:1"}) {
		t.Fatalf("ev:a sources after split = %v, want [src:1]", got)
	}
	if got := worldmachine.OutcomeEventView(snap, "ev:c").SourceIDs; !reflect.DeepEqual(got, []string{"src:2"}) {
		t.Fatalf("ev:c sources after split = %v, want [src:2]", got)
	}

	// Merge refuses self-merge and empty-source merge; valid Merge moves ev:c into ev:b.
	if err := s.Merge(ctx, "ev:a", "ev:a", "desk:capture", t0.Add(8*time.Minute)); err == nil {
		t.Fatal("Merge self succeeded, want error")
	}
	if err := s.Merge(ctx, "ev:c", "ev:b", "desk:capture", t0.Add(8*time.Minute)); err != nil {
		t.Fatalf("valid Merge: %v", err)
	}
	if err := s.Merge(ctx, "ev:c", "ev:a", "desk:capture", t0.Add(9*time.Minute)); err == nil {
		t.Fatal("Merge empty source event succeeded, want error")
	}

	snap, err = s.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot after merge: %v", err)
	}
	if got := worldmachine.OutcomeEventView(snap, "ev:b").SourceIDs; !reflect.DeepEqual(got, []string{"src:2", "src:3"}) {
		t.Fatalf("ev:b sources after merge = %v, want [src:2 src:3]", got)
	}
	if len(snap.Backings) != 3 {
		t.Fatalf("L2 violated: expected exactly 3 backings total, got %d", len(snap.Backings))
	}
}

func TestF4SupersessionStopsDeliveriesButSettlesSilently(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()
	horizon := t0.Add(time.Hour)
	grace := 5 * time.Minute

	// Original forecast fc:old by desk:front.
	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "fc:old",
			AuthorEntityID: "desk:front",
			Stroke:         worldmachine.StrokeForecast,
			Tense:          worldmachine.TenseForecast,
			BackingKind:    worldmachine.BackingClaim,
			CreatedAt:      t0,
			Horizon:        horizon,
			GraceBuffer:    grace,
			JoinedEntities: []string{"ent:fed"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 0.8, Horizon: horizon, GraceBuffer: grace},
		},
	}); err != nil {
		t.Fatalf("Call fc:old: %v", err)
	}

	// Wrong author cannot supersede fc:old.
	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:                "fc:bad-author",
			AuthorEntityID:    "desk:other",
			Stroke:            worldmachine.StrokeForecast,
			Tense:             worldmachine.TenseForecast,
			BackingKind:       worldmachine.BackingClaim,
			CreatedAt:         t0.Add(5 * time.Minute),
			Horizon:           horizon,
			GraceBuffer:       grace,
			JoinedEntities:    []string{"ent:fed"},
			SupersedesEventID: "fc:old",
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 0.3, Horizon: horizon, GraceBuffer: grace},
		},
	}); err == nil {
		t.Fatal("different author superseded fc:old, want error")
	}

	// Same author supersedes fc:old with fc:new.
	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:                "fc:new",
			AuthorEntityID:    "desk:front",
			Stroke:            worldmachine.StrokeForecast,
			Tense:             worldmachine.TenseForecast,
			BackingKind:       worldmachine.BackingClaim,
			CreatedAt:         t0.Add(10 * time.Minute),
			Horizon:           horizon,
			GraceBuffer:       grace,
			JoinedEntities:    []string{"ent:fed"},
			SupersedesEventID: "fc:old",
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 0.25, Horizon: horizon, GraceBuffer: grace},
		},
	}); err != nil {
		t.Fatalf("Call fc:new: %v", err)
	}

	// Second supersession of fc:old (forking the chain) MUST fail.
	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:                "fc:fork",
			AuthorEntityID:    "desk:front",
			Stroke:            worldmachine.StrokeForecast,
			Tense:             worldmachine.TenseForecast,
			BackingKind:       worldmachine.BackingClaim,
			CreatedAt:         t0.Add(12 * time.Minute),
			Horizon:           horizon,
			GraceBuffer:       grace,
			JoinedEntities:    []string{"ent:fed"},
			SupersedesEventID: "fc:old",
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 0.5, Horizon: horizon, GraceBuffer: grace},
		},
	}); err == nil {
		t.Fatal("double supersession of fc:old succeeded, want error")
	}

	// New source matches ONLY fc:new (fc:old is superseded).
	if err := s.Arrive(ctx, worldmachine.Source{
		ID:              "src:fed",
		ArrivedAt:       t0.Add(20 * time.Minute),
		BodyRef:         "cap://fed",
		OriginPublisher: "reuters",
		Mentions:        []string{"ent:fed"},
	}); err != nil {
		t.Fatalf("Arrive: %v", err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	matches := worldmachine.MatchSource(snap, "src:fed", "desk:capture")
	if len(matches) != 1 || matches[0].ForecastEventID != "fc:new" {
		t.Fatalf("expected only fc:new matched, got %+v", matches)
	}

	// Yet fc:old STILL settles cleanly after horizon+grace with Superseded=true and ShouldWake=false.
	stOld, err := s.SettleAtHorizon(ctx, "fc:old", horizon.Add(grace+time.Second))
	if err != nil {
		t.Fatalf("SettleAtHorizon(fc:old): %v", err)
	}
	if !stOld.Superseded || stOld.ShouldWake {
		t.Fatalf("expected superseded silent settlement for fc:old, got %+v", stOld)
	}
}

func TestF5ReplayOrderInvarianceAndPureScoring(t *testing.T) {
	ctx := context.Background()
	t0 := baseTime()
	horizon := t0.Add(time.Hour)
	grace := 5 * time.Minute

	build := func(reverseIndependent bool) *worldmachine.Snapshot {
		s := newMemoryWM(t)
		fc1 := worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "fc:1", AuthorEntityID: "desk:ci", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: t0, Horizon: horizon, GraceBuffer: grace, JoinedEntities: []string{"gate:a"},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.8, Horizon: horizon, GraceBuffer: grace}},
		}
		fc2 := worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "fc:2", AuthorEntityID: "desk:ci", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: t0.Add(time.Minute), Horizon: horizon, GraceBuffer: grace, JoinedEntities: []string{"gate:b"},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.2, Horizon: horizon, GraceBuffer: grace}},
		}
		evOut := worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "ev:out", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
				Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0,
			},
		}
		src1 := worldmachine.Source{ID: "src:1", ArrivedAt: t0.Add(15 * time.Minute), BodyRef: "cap://1", OriginPublisher: "gh", Mentions: []string{"gate:a"}}
		src2 := worldmachine.Source{ID: "src:2", ArrivedAt: t0.Add(20 * time.Minute), BodyRef: "cap://2", OriginPublisher: "gh", Mentions: []string{"gate:other"}}

		if !reverseIndependent {
			_ = s.OpenOutcomeEvent(ctx, evOut)
			_ = s.Call(ctx, fc1)
			_ = s.Call(ctx, fc2)
			_ = s.Arrive(ctx, src1)
			_ = s.Arrive(ctx, src2)
			_ = s.Attach(ctx, "src:1", "ev:out", "desk:capture", t0.Add(16*time.Minute))
			_ = s.Attach(ctx, "src:2", "ev:out", "desk:capture", t0.Add(21*time.Minute))
		} else {
			_ = s.Arrive(ctx, src2)
			_ = s.Call(ctx, fc2)
			_ = s.OpenOutcomeEvent(ctx, evOut)
			_ = s.Arrive(ctx, src1)
			_ = s.Attach(ctx, "src:2", "ev:out", "desk:capture", t0.Add(21*time.Minute))
			_ = s.Call(ctx, fc1)
			_ = s.Attach(ctx, "src:1", "ev:out", "desk:capture", t0.Add(16*time.Minute))
		}
		if _, err := s.SettleAtHorizon(ctx, "fc:1", horizon.Add(grace+time.Second)); err != nil {
			t.Fatalf("settle fc:1: %v", err)
		}
		if _, err := s.SettleAtHorizon(ctx, "fc:2", horizon.Add(grace+time.Second)); err != nil {
			t.Fatalf("settle fc:2: %v", err)
		}
		snap, err := s.Snapshot(ctx)
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		return snap
	}

	snapA := build(false)
	snapB := build(true)

	for _, id := range []string{"fc:1", "fc:2"} {
		cA, _ := worldmachine.CheckForecast(snapA, id)
		cB, _ := worldmachine.CheckForecast(snapB, id)
		if !reflect.DeepEqual(cA, cB) {
			t.Fatalf("L1 replay mismatch on %s: %+v != %+v", id, cA, cB)
		}
	}
	if !reflect.DeepEqual(worldmachine.OutcomeEventView(snapA, "ev:out"), worldmachine.OutcomeEventView(snapB, "ev:out")) {
		t.Fatal("L1 replay mismatch on OutcomeEventView")
	}
	repA := worldmachine.CorpusReputation(snapA, "desk:ci")
	repB := worldmachine.CorpusReputation(snapB, "desk:ci")
	if !reflect.DeepEqual(repA, repB) {
		t.Fatalf("L1 replay mismatch on CorpusReputation: %+v != %+v", repA, repB)
	}
}

func TestF6SelfVsExternalDifferenceAndSelfScoresNeverMoveTrust(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()
	horizon := t0.Add(time.Hour)

	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:story1", AuthorEntityID: "desk:story:alpha", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, Horizon: horizon, GraceBuffer: time.Minute, JoinedEntities: []string{"ent:x"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.7, Horizon: horizon, GraceBuffer: time.Minute}},
	}); err != nil {
		t.Fatalf("Call: %v", err)
	}

	// Self-score by wrong actor MUST fail.
	if err := s.RecordScore(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "sc:bad-self", AuthorEntityID: "desk:beat:tech", Stroke: worldmachine.StrokeTrust,
			Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingEvents, CreatedAt: t0.Add(5 * time.Minute),
		},
		Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
			ForecastEventID: "fc:story1", Direction: worldmachine.ScoreSelf,
			ScorerEntityID: "desk:beat:tech", SubjectEntityID: "desk:story:alpha", Value: 0.9,
		}},
	}); err == nil {
		t.Fatal("wrong actor wrote ScoreSelf, want error")
	}

	// External score by forecast's own author MUST fail — including ScoreTextureVsCapture (no carve-out!).
	for _, dir := range []worldmachine.ScoreDirection{worldmachine.ScoreCrossDesk, worldmachine.ScoreTextureVsCapture} {
		if err := s.RecordScore(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "sc:bad-ext-" + string(dir), AuthorEntityID: "desk:story:alpha", Stroke: worldmachine.StrokeTrust,
				Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingEvents, CreatedAt: t0.Add(5 * time.Minute),
			},
			Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
				ForecastEventID: "fc:story1", Direction: dir,
				ScorerEntityID: "desk:story:alpha", SubjectEntityID: "desk:story:alpha", Value: 0.9,
			}},
		}); err == nil {
			t.Fatalf("author wrote external %s on own forecast, want error", dir)
		}
	}
	// External score where scorer == subject (even on someone else's forecast) MUST fail.
	if err := s.RecordScore(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "sc:bad-self-subj", AuthorEntityID: "desk:beat:tech", Stroke: worldmachine.StrokeTrust,
			Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingEvents, CreatedAt: t0.Add(5 * time.Minute),
		},
		Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
			ForecastEventID: "fc:story1", Direction: worldmachine.ScoreSupervisory,
			ScorerEntityID: "desk:beat:tech", SubjectEntityID: "desk:beat:tech", Value: 0.95,
		}},
	}); err == nil {
		t.Fatal("external score targeting scorer itself succeeded, want error")
	}

	// Author writes optimistic self-score (0.95).
	if err := s.RecordScore(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "sc:self", AuthorEntityID: "desk:story:alpha", Stroke: worldmachine.StrokeTrust,
			Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingEvents, CreatedAt: t0.Add(6 * time.Minute),
		},
		Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
			ForecastEventID: "fc:story1", Direction: worldmachine.ScoreSelf,
			ScorerEntityID: "desk:story:alpha", SubjectEntityID: "desk:story:alpha", Value: 0.95,
		}},
	}); err != nil {
		t.Fatalf("RecordScore self: %v", err)
	}

	// Self-score alone MUST NOT move SourceTrust or CorpusReputation (N must remain 0).
	snap, _ := s.Snapshot(ctx)
	if rep := worldmachine.CorpusReputation(snap, "desk:story:alpha"); rep.Samples != 0 {
		t.Fatalf("F6 violated: self-score moved CorpusReputation (samples=%d)", rep.Samples)
	}
	if tr := worldmachine.SourceTrust(snap, "desk:beat:tech", "desk:story:alpha"); tr.Samples != 0 {
		t.Fatalf("F6 violated: self-score moved SourceTrust (samples=%d)", tr.Samples)
	}

	// Supervisory beat scores 0.45; cross-desk neighbour scores 0.55.
	for _, sc := range []struct {
		id, scorer string
		dir        worldmachine.ScoreDirection
		val        float64
	}{
		{"sc:sup", "desk:beat:tech", worldmachine.ScoreSupervisory, 0.45},
		{"sc:cross", "desk:story:beta", worldmachine.ScoreCrossDesk, 0.55},
	} {
		if err := s.RecordScore(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: sc.id, AuthorEntityID: sc.scorer, Stroke: worldmachine.StrokeTrust,
				Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingEvents, CreatedAt: t0.Add(8 * time.Minute),
			},
			Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
				ForecastEventID: "fc:story1", Direction: sc.dir,
				ScorerEntityID: sc.scorer, SubjectEntityID: "desk:story:alpha", Value: sc.val,
			}},
		}); err != nil {
			t.Fatalf("RecordScore(%s): %v", sc.id, err)
		}
	}

	snap, _ = s.Snapshot(ctx)
	diff, err := worldmachine.SelfVsExternalDifference(snap, "fc:story1")
	if err != nil {
		t.Fatalf("SelfVsExternalDifference: %v", err)
	}
	if diff.DeskEntityID != "desk:story:alpha" {
		t.Fatalf("expected desk key desk:story:alpha, got %q", diff.DeskEntityID)
	}
	if math.Abs(diff.SelfMean-0.95) > 1e-9 || math.Abs(diff.ExternalMean-0.50) > 1e-9 || math.Abs(diff.SignedDifference-0.45) > 1e-9 {
		t.Fatalf("unexpected SelfVsExternalDifference: %+v", diff)
	}
}

func TestF7WorldModelLessonsAndSourceTrustSeparation(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()
	horizon := t0.Add(time.Hour)

	mustPutEntity(t, s, worldmachine.Entity{ID: "desk:front", Kind: worldmachine.EntityDesk, Label: "Front", CreatedAt: t0})
	mustPutEntity(t, s, worldmachine.Entity{ID: "desk:beat:policy", Kind: worldmachine.EntityDesk, Label: "Policy Beat", ParentEntityID: "desk:front", CreatedAt: t0})
	mustPutEntity(t, s, worldmachine.Entity{ID: "desk:story:bill", Kind: worldmachine.EntityDesk, Label: "Bill Story", ParentEntityID: "desk:beat:policy", CreatedAt: t0})

	// Seed a cited forecast event.
	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:base", AuthorEntityID: "desk:beat:policy", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, Horizon: horizon, GraceBuffer: time.Minute, JoinedEntities: []string{"ent:bill"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.5, Horizon: horizon, GraceBuffer: time.Minute}},
	}); err != nil {
		t.Fatalf("Call fc:base: %v", err)
	}

	// Lesson without its own forecast claim MUST fail (R55).
	if err := s.Learn(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "les:bad", AuthorEntityID: "desk:front", Stroke: worldmachine.StrokeLesson,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingEvents, CreatedAt: t0.Add(time.Minute),
			JoinedEntities: []string{"ent:bill"},
		},
		Payload: &worldmachine.EventPayload{Lesson: &worldmachine.LessonSpec{Text: "committee votes slip on Fridays", ScopeDeskID: "desk:front"}},
	}, []string{"fc:base"}); err == nil {
		t.Fatal("Learn without own forecast Claim succeeded, want error")
	}

	// Parent lesson on desk:front (handed down to desk:beat:policy and desk:story:bill).
	if err := s.Learn(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "les:parent", AuthorEntityID: "desk:front", Stroke: worldmachine.StrokeLesson,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingEvents,
			CreatedAt: t0.Add(2 * time.Minute), Horizon: horizon, GraceBuffer: time.Minute,
			JoinedEntities: []string{"ent:bill"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{Text: "committee votes slip past Friday recess", ScopeDeskID: "desk:front"},
			Claim:  &worldmachine.ClaimSpec{Probability: 0.7, Horizon: horizon, GraceBuffer: time.Minute, Summary: "improves vote timing Brier"},
		},
	}, []string{"fc:base"}); err != nil {
		t.Fatalf("Learn parent: %v", err)
	}

	// Local lesson on desk:story:bill, then retracted by a second lesson.
	if err := s.Learn(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "les:old-local", AuthorEntityID: "desk:story:bill", Stroke: worldmachine.StrokeLesson,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingEvents,
			CreatedAt: t0.Add(3 * time.Minute), Horizon: horizon, GraceBuffer: time.Minute,
			JoinedEntities: []string{"ent:bill"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{Text: "old wrong world model", ScopeDeskID: "desk:story:bill"},
			Claim:  &worldmachine.ClaimSpec{Probability: 0.6, Horizon: horizon, GraceBuffer: time.Minute},
		},
	}, []string{"fc:base"}); err != nil {
		t.Fatalf("Learn old-local: %v", err)
	}
	if err := s.Learn(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "les:new-local", AuthorEntityID: "desk:story:bill", Stroke: worldmachine.StrokeLesson,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingEvents,
			CreatedAt: t0.Add(4 * time.Minute), Horizon: horizon, GraceBuffer: time.Minute,
			JoinedEntities: []string{"ent:bill"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{Text: "updated world model", ScopeDeskID: "desk:story:bill", RetractsLessonID: "les:old-local"},
			Claim:  &worldmachine.ClaimSpec{Probability: 0.8, Horizon: horizon, GraceBuffer: time.Minute},
		},
	}, []string{"les:old-local"}); err != nil {
		t.Fatalf("Learn new-local: %v", err)
	}

	snap, _ := s.Snapshot(ctx)
	lessons := worldmachine.WorldModelLessons(snap, "desk:story:bill")
	var ids []string
	for _, l := range lessons {
		ids = append(ids, l.Event.Envelope.ID)
	}
	if !reflect.DeepEqual(ids, []string{"les:new-local", "les:parent"}) {
		t.Fatalf("WorldModelLessons(desk:story:bill) = %v, want [les:new-local les:parent] (retracted excluded, ancestor inherited)", ids)
	}

	// Seed four distinct capture-desk forecasts scored externally once each by desk:beat:policy (ScoreTextureVsCapture).
	for i := 0; i < 4; i++ {
		fcID := "fc:cap-" + string(rune('a'+i))
		if err := s.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: fcID, AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: t0.Add(time.Duration(i) * time.Minute), Horizon: horizon, GraceBuffer: time.Minute, JoinedEntities: []string{"ent:bill"},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.6, Horizon: horizon, GraceBuffer: time.Minute}},
		}); err != nil {
			t.Fatalf("Call %s: %v", fcID, err)
		}
		if err := s.RecordScore(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "sc:ext-" + string(rune('a'+i)), AuthorEntityID: "desk:beat:policy", Stroke: worldmachine.StrokeTrust,
				Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingEvents, CreatedAt: t0.Add(time.Duration(10+i) * time.Minute),
			},
			Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
				ForecastEventID: fcID, Direction: worldmachine.ScoreTextureVsCapture,
				ScorerEntityID: "desk:beat:policy", SubjectEntityID: "desk:capture", Value: 0.85,
			}},
		}); err != nil {
			t.Fatalf("RecordScore ext %d: %v", i, err)
		}
	}
	snap, _ = s.Snapshot(ctx)
	tr := worldmachine.SourceTrust(snap, "desk:beat:policy", "desk:capture")
	if tr.Score <= 0 || tr.Samples != 4 || tr.NTooSmall || tr.Low >= tr.High {
		t.Fatalf("unexpected SourceTrust(n=4): %+v", tr)
	}
	repA := worldmachine.CorpusReputation(snap, "desk:capture")
	repB := worldmachine.SourceTrust(snap, worldmachine.CorpusEntityID, "desk:capture")
	if !reflect.DeepEqual(repA, repB) {
		t.Fatalf("CorpusReputation != SourceTrust(corpus:choir): %+v vs %+v", repA, repB)
	}
}

func TestF8LawL9UnderlyingOutletsRecursiveAndCycleSafe(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()

	for _, id := range []string{"ev:story1", "ev:story2", "ev:story3"} {
		if err := s.OpenOutcomeEvent(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id, AuthorEntityID: "desk:story", Stroke: worldmachine.StrokeOutcome,
				Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0,
			},
		}); err != nil {
			t.Fatalf("OpenOutcomeEvent(%s): %v", id, err)
		}
	}
	// story1 backed by reuters; story2 backed by reuters + cites story1 (MUST still be only 1 outlet: reuters!).
	_ = s.Arrive(ctx, worldmachine.Source{ID: "src:r1", ArrivedAt: t0, BodyRef: "cap://r1", OriginPublisher: "reuters.com", Mentions: []string{"ent:a"}})
	_ = s.Arrive(ctx, worldmachine.Source{ID: "src:r2", ArrivedAt: t0.Add(time.Minute), BodyRef: "cap://r2", OriginPublisher: "reuters.com", Mentions: []string{"ent:a"}})
	_ = s.Arrive(ctx, worldmachine.Source{ID: "src:choir-self", ArrivedAt: t0.Add(2 * time.Minute), BodyRef: "cap://choir", OriginPublisher: "choir.news", SourceDeskID: "desk:story", Mentions: []string{"ent:a"}})
	_ = s.Arrive(ctx, worldmachine.Source{ID: "src:ap", ArrivedAt: t0.Add(3 * time.Minute), BodyRef: "cap://ap", OriginPublisher: "apnews.com", Mentions: []string{"ent:a"}})

	_ = s.Attach(ctx, "src:r1", "ev:story1", "desk:capture", t0)
	_ = s.Attach(ctx, "src:r2", "ev:story2", "desk:capture", t0)
	_ = s.Attach(ctx, "src:choir-self", "ev:story2", "desk:capture", t0)
	_ = s.Attach(ctx, "src:ap", "ev:story3", "desk:capture", t0)

	// Create a mutual citation cycle between story1 and story2.
	if err := s.Cite(ctx, worldmachine.Citation{FromEventID: "ev:story2", ToEventID: "ev:story1", Kind: "transcludes", CreatedAt: t0, AuthorEntityID: "desk:story"}); err != nil {
		t.Fatalf("Cite 2->1: %v", err)
	}
	if err := s.Cite(ctx, worldmachine.Citation{FromEventID: "ev:story1", ToEventID: "ev:story2", Kind: "transcludes", CreatedAt: t0, AuthorEntityID: "desk:story"}); err != nil {
		t.Fatalf("Cite 1->2: %v", err)
	}

	snap, _ := s.Snapshot(ctx)
	res2 := worldmachine.UnderlyingOutlets(snap, "ev:story2")
	if !reflect.DeepEqual(res2.Outlets, []string{"reuters.com"}) || res2.Corroborated(worldmachine.CorroborationMinOutlets) {
		t.Fatalf("L9 violated: story2 citing story1 (both reuters + internal choir source) got %+v, want only [reuters] and uncorroborated", res2)
	}

	// Non-corroborating structural citations (collision_contradicts / lesson_evidence) pointing to story3 (ap)
	// MUST NOT propagate ap's outlet to story2!
	if err := s.RecordCollision(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "col:contradict", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingEvents, CreatedAt: t0.Add(4 * time.Minute),
		},
		Payload: &worldmachine.EventPayload{Collision: &worldmachine.CollisionSpec{
			CaptureSourceID: "src:r2", TargetEventID: "ev:story3",
			Relation: worldmachine.CollisionContradicts, Uncertainty: 0.2,
		}},
	}); err != nil {
		t.Fatalf("RecordCollision: %v", err)
	}
	if err := s.Cite(ctx, worldmachine.Citation{FromEventID: "ev:story2", ToEventID: "col:contradict", Kind: worldmachine.CiteTranscludes, CreatedAt: t0, AuthorEntityID: "desk:story"}); err != nil {
		t.Fatalf("Cite story2->col: %v", err)
	}
	snap, _ = s.Snapshot(ctx)
	res2 = worldmachine.UnderlyingOutlets(snap, "ev:story2")
	if !reflect.DeepEqual(res2.Outlets, []string{"reuters.com"}) || res2.Corroborated(worldmachine.CorroborationMinOutlets) {
		t.Fatalf("L9 violated: structural collision_contradicts link leaked ap into story2: %+v", res2)
	}

	// Now story2 explicitly transcludes story3 (backed by ap) -> 2 distinct external outlets [ap, reuters].
	if err := s.Cite(ctx, worldmachine.Citation{FromEventID: "ev:story2", ToEventID: "ev:story3", Kind: worldmachine.CiteTranscludes, CreatedAt: t0, AuthorEntityID: "desk:story"}); err != nil {
		t.Fatalf("Cite 2->3: %v", err)
	}
	snap, _ = s.Snapshot(ctx)
	res2 = worldmachine.UnderlyingOutlets(snap, "ev:story2")
	if !reflect.DeepEqual(res2.Outlets, []string{"apnews.com", "reuters.com"}) || !res2.Corroborated(worldmachine.CorroborationMinOutlets) {
		t.Fatalf("expected corroborated [ap reuters], got %+v", res2)
	}
}

func TestF9CarryExerciseOptionsOrdering(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()
	horizon := t0.Add(100 * time.Minute)
	grace := time.Minute

	// Outcome witness arrives at t0+90m so all four chains resolve met (y=1).
	_ = s.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{ID: "ev:hit", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome, Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0},
	})
	_ = s.Arrive(ctx, worldmachine.Source{ID: "src:hit", ArrivedAt: t0.Add(90 * time.Minute), BodyRef: "cap://hit", OriginPublisher: "reuters", Mentions: []string{"ent:rate"}})
	_ = s.Attach(ctx, "src:hit", "ev:hit", "desk:capture", t0.Add(91*time.Minute))

	call := func(id, author, supersedes string, at time.Time, p float64) {
		if err := s.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id, AuthorEntityID: author, Stroke: worldmachine.StrokeForecast, Tense: worldmachine.TenseForecast,
				BackingKind: worldmachine.BackingClaim, CreatedAt: at, Horizon: horizon, GraceBuffer: grace,
				JoinedEntities: []string{"ent:rate"}, SupersedesEventID: supersedes,
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: p, Horizon: horizon, GraceBuffer: grace}},
		}); err != nil {
			t.Fatalf("Call(%s): %v", id, err)
		}
	}

	// 1. Held high (0.9) from t0 to horizon.
	call("fc:held", "desk:a", "", t0, 0.9)
	// 2. Late high only (0.9 starting at t0+80m; uncalled window defaults to neutral 0.5).
	call("fc:late-high", "desk:b", "", t0.Add(80*time.Minute), 0.9)
	// 3. Held high (0.9) from t0 to t0+80m, then abandoned to 0.2 at t0+80m.
	call("fc:aband-1", "desk:c", "", t0, 0.9)
	call("fc:aband-2", "desk:c", "fc:aband-1", t0.Add(80*time.Minute), 0.2)
	// 4. Low (0.2) all along.
	call("fc:low", "desk:d", "", t0, 0.2)

	for _, id := range []string{"fc:held", "fc:late-high", "fc:aband-1", "fc:aband-2", "fc:low"} {
		if _, err := s.SettleAtHorizon(ctx, id, horizon.Add(grace+time.Second)); err != nil {
			t.Fatalf("Settle(%s): %v", id, err)
		}
	}

	snap, _ := s.Snapshot(ctx)
	held, err := worldmachine.CarryExerciseScore(snap, "fc:held", t0, 0.35)
	if err != nil {
		t.Fatalf("CarryExerciseScore held: %v", err)
	}
	lateHigh, _ := worldmachine.CarryExerciseScore(snap, "fc:late-high", t0, 0.35)
	abandoned, _ := worldmachine.CarryExerciseScore(snap, "fc:aband-2", t0, 0.35)
	low, _ := worldmachine.CarryExerciseScore(snap, "fc:low", t0, 0.35)

	if !(held.Combined > lateHigh.Combined && lateHigh.Combined > abandoned.Combined && abandoned.Combined > low.Combined) {
		t.Fatalf("F9 ordering violated: held=%.4f lateHigh=%.4f abandoned=%.4f low=%.4f",
			held.Combined, lateHigh.Combined, abandoned.Combined, low.Combined)
	}
}

func TestF10NeighborhoodVirtualVectorEdgesAndL8NoSelfDelivery(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()
	horizon := t0.Add(time.Hour)

	// Event 1: shares entity + close vector.
	_ = s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:near", AuthorEntityID: "desk:beat:energy", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, Horizon: horizon, GraceBuffer: time.Minute,
			JoinedEntities: []string{"ent:grid"}, TopicTags: []string{"power", "texas"},
			Vector: []float64{1, 0, 0},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.7, Horizon: horizon, GraceBuffer: time.Minute}},
	})
	// Event 2: no shared entity, orthogonal vector.
	_ = s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:far", AuthorEntityID: "desk:beat:sports", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, Horizon: horizon, GraceBuffer: time.Minute,
			JoinedEntities: []string{"ent:cup"}, TopicTags: []string{"soccer"},
			Vector: []float64{0, 1, 0},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.5, Horizon: horizon, GraceBuffer: time.Minute}},
	})
	// Event 3: vector-only match (R69 virtual edge).
	_ = s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:vec", AuthorEntityID: "desk:beat:climate", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, Horizon: horizon, GraceBuffer: time.Minute,
			JoinedEntities: []string{"ent:ercot"}, Vector: []float64{0.98, 0.2, 0},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.65, Horizon: horizon, GraceBuffer: time.Minute}},
	})

	_ = s.Arrive(ctx, worldmachine.Source{
		ID: "src:grid", ArrivedAt: t0.Add(10 * time.Minute), BodyRef: "cap://grid",
		OriginPublisher: "reuters", Mentions: []string{"ent:grid"}, Vector: []float64{1, 0, 0},
	})

	snap, _ := s.Snapshot(ctx)

	// Unified neighborhood ranks fc:near first, fc:vec second (via virtual vector edge), omits fc:far.
	nb := worldmachine.Neighborhood(snap, worldmachine.NeighborhoodQuery{
		Entities:      []string{"ent:grid"},
		TopicTags:     []string{"texas"},
		Vector:        []float64{1, 0, 0},
		MinSimilarity: 0.8,
		Limit:         5,
	})
	if len(nb) != 2 || nb[0].Event.Envelope.ID != "fc:near" || nb[1].Event.Envelope.ID != "fc:vec" {
		t.Fatalf("unexpected Neighborhood results: %+v", nb)
	}

	// Law L8 (FourStroke.tla DoMatch): MatchSource with sender == forecast author suppresses the desk deliver record (SuppressDeliver=true) while keeping the host wake match.
	if m := worldmachine.MatchSource(snap, "src:grid", "desk:beat:energy"); len(m) != 1 || !m[0].SuppressDeliver {
		t.Fatalf("L8 violated: expected SuppressDeliver=true on self-sent source, got %+v", m)
	}
	if m := worldmachine.MatchSource(snap, "src:grid", "desk:capture"); len(m) != 1 || m[0].ForecastEventID != "fc:near" || m[0].SuppressDeliver {
		t.Fatalf("expected non-suppressed delivery to fc:near, got %+v", m)
	}
}

func TestF11SeamsAndRealSQLStoreRoundTripAndCustody(t *testing.T) {
	ctx := context.Background()
	wm, og := newSQLWM(t)
	t0 := baseTime()
	horizon := t0.Add(time.Hour)
	grace := 2 * time.Minute

	// Sealed forecast: Payload is nil, PayloadDigest commits to the sealed claim, InterventionMode is post_intervention.
	sealed := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "fc:sealed",
			AuthorEntityID:   "desk:methods",
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionPost,
			CreatedAt:        t0,
			Horizon:          horizon,
			GraceBuffer:      grace,
			JoinedEntities:   []string{"host:node-b"},
			Sealed:           true,
			PayloadDigest:    "sha256:deadbeef",
		},
		Payload: nil,
	}
	if err := wm.Call(ctx, sealed); err != nil {
		t.Fatalf("Call sealed on SQLStore: %v", err)
	}

	// Open outcome + arrive + attach + collision + settle on real SQLite SQLStore.
	if err := wm.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "ev:host1", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0,
		},
	}); err != nil {
		t.Fatalf("OpenOutcomeEvent SQL: %v", err)
	}
	if err := wm.Arrive(ctx, worldmachine.Source{
		ID: "src:host1", ArrivedAt: t0.Add(15 * time.Minute), BodyRef: "cap://host1",
		OriginPublisher: "node-b-monitor", Mentions: []string{"host:node-b"},
	}); err != nil {
		t.Fatalf("Arrive SQL: %v", err)
	}

	// Sealed forecast still matches incoming source subscription!
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot SQL: %v", err)
	}
	if matches := worldmachine.MatchSource(snap, "src:host1", "desk:capture"); len(matches) != 1 || matches[0].ForecastEventID != "fc:sealed" {
		t.Fatalf("sealed forecast did not match subscription on SQLStore: %+v", matches)
	}
	if ev := snap.Events["fc:sealed"]; ev.Envelope.InterventionMode != worldmachine.InterventionPost || !ev.Envelope.Sealed || ev.Payload != nil {
		t.Fatalf("seams lost on SQLStore round-trip: %+v", ev)
	}

	if err := wm.Attach(ctx, "src:host1", "ev:host1", "desk:capture", t0.Add(16*time.Minute)); err != nil {
		t.Fatalf("Attach SQL: %v", err)
	}
	if err := wm.RecordCollision(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "col:1", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingEvents, CreatedAt: t0.Add(17 * time.Minute),
		},
		Payload: &worldmachine.EventPayload{Collision: &worldmachine.CollisionSpec{
			CaptureSourceID: "src:host1", TargetEventID: "fc:sealed",
			Relation: worldmachine.CollisionConfirms, Uncertainty: 0.1, Summary: "confirmed host alert",
		}},
	}); err != nil {
		t.Fatalf("RecordCollision SQL: %v", err)
	}

	st, err := wm.SettleAtHorizon(ctx, "fc:sealed", horizon.Add(grace+time.Second))
	if err != nil {
		t.Fatalf("SettleAtHorizon sealed SQL: %v", err)
	}
	if st.Verdict != worldmachine.VerdictMet || st.WitnessSourceID != "src:host1" {
		t.Fatalf("expected sealed forecast met by src:host1, got %+v", st)
	}

	// Verify edges were materialized in og_edges on SQLStore.
	edges, err := og.ListEdges(ctx, objectgraph.EdgeFilter{Kind: worldmachine.EdgeBacks, Limit: 100})
	if err != nil {
		t.Fatalf("ListEdges wm_backs: %v", err)
	}
	if len(edges) != 1 {
		t.Fatalf("expected 1 wm_backs edge in og_edges, got %d", len(edges))
	}

	// Verify a fresh Store instance reading the exact same SQLStore reconstructs the identical snapshot.
	wmReload := worldmachine.NewStore(og, worldmachine.Scope{OwnerID: "owner-sql", ComputerID: "comp-sql"})
	snapReload, err := wmReload.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot reload: %v", err)
	}
	chk, err := worldmachine.CheckForecast(snapReload, "fc:sealed")
	if err != nil || !chk.Settled || !chk.EffectiveMet {
		t.Fatalf("reload check failed: %+v, err=%v", chk, err)
	}
}

func TestF12SQLStoreSplitMergeRevivalConcurrentSettleAndCalibration(t *testing.T) {
	ctx := context.Background()
	wm, og := newSQLWM(t)
	t0 := baseTime()
	horizon := t0.Add(time.Hour)
	grace := time.Minute

	// Open ev:1, attach src:1 & src:2, split src:2 to ev:2, then merge ev:2 BACK into ev:1.
	if err := wm.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "ev:1", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0,
		},
	}); err != nil {
		t.Fatalf("OpenOutcomeEvent: %v", err)
	}
	_ = wm.Arrive(ctx, worldmachine.Source{ID: "src:1", ArrivedAt: t0.Add(5 * time.Minute), BodyRef: "cap://1", OriginPublisher: "reuters", Mentions: []string{"ent:a"}, Vector: []float64{1, 0}})
	_ = wm.Arrive(ctx, worldmachine.Source{ID: "src:2", ArrivedAt: t0.Add(15 * time.Minute), BodyRef: "cap://2", OriginPublisher: "ap", Mentions: []string{"ent:a", "ent:b"}, Vector: []float64{0, 1}})
	_ = wm.Attach(ctx, "src:1", "ev:1", "desk:capture", t0.Add(6*time.Minute))
	_ = wm.Attach(ctx, "src:2", "ev:1", "desk:capture", t0.Add(16*time.Minute))

	if err := wm.Split(ctx, "ev:1", worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "ev:2", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0.Add(20 * time.Minute),
		},
	}, []string{"src:2"}, "desk:capture", t0.Add(20*time.Minute)); err != nil {
		t.Fatalf("Split on SQLStore: %v", err)
	}
	if err := wm.Merge(ctx, "ev:2", "ev:1", "desk:capture", t0.Add(25*time.Minute)); err != nil {
		t.Fatalf("Merge back into ev:1 on SQLStore: %v", err)
	}

	// Verify revived wm_backs edges on SQLStore: 2 live edges on ev:1, 0 live edges on ev:2.
	live := false
	liveEdges, err := og.ListEdges(ctx, objectgraph.EdgeFilter{Kind: worldmachine.EdgeBacks, Tombstone: &live, Limit: 100})
	if err != nil {
		t.Fatalf("ListEdges live: %v", err)
	}
	if len(liveEdges) != 2 {
		t.Fatalf("expected 2 live wm_backs edges after split+merge revival, got %d", len(liveEdges))
	}

	// Two forecasts for DeskCalibrationSummary: one hits (p=0.9, y=1), one lapses (p=0.1, y=0) -> strong positive skill over 0.5 base rate.
	_ = wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:hit", AuthorEntityID: "desk:ci", Stroke: worldmachine.StrokeForecast, Tense: worldmachine.TenseForecast,
			BackingKind: worldmachine.BackingClaim, CreatedAt: t0, Horizon: horizon, GraceBuffer: grace,
			Span: worldmachine.TimeSpan{Start: t0, End: horizon}, JoinedEntities: []string{"ent:a"}, Vector: []float64{1, 0},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.9, Horizon: horizon, GraceBuffer: grace}},
	})
	_ = wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:miss", AuthorEntityID: "desk:ci", Stroke: worldmachine.StrokeForecast, Tense: worldmachine.TenseForecast,
			BackingKind: worldmachine.BackingClaim, CreatedAt: t0, Horizon: horizon, GraceBuffer: grace,
			Span: worldmachine.TimeSpan{Start: t0, End: horizon}, JoinedEntities: []string{"ent:none"}, Vector: []float64{0, 1},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.1, Horizon: horizon, GraceBuffer: grace}},
	})

	// Concurrent SettleAtHorizon calls on SQLStore must all agree on the exact same single stamped settlement.
	settleAt := horizon.Add(grace + time.Second)
	errs := make(chan error, 4)
	results := make(chan worldmachine.HorizonSettlement, 4)
	for i := 0; i < 4; i++ {
		go func(offset int) {
			st, err := wm.SettleAtHorizon(ctx, "fc:hit", settleAt.Add(time.Duration(offset)*time.Second))
			if err != nil {
				errs <- err
				return
			}
			results <- st
		}(i)
	}
	var first worldmachine.HorizonSettlement
	for i := 0; i < 4; i++ {
		select {
		case err := <-errs:
			t.Fatalf("concurrent SettleAtHorizon failed: %v", err)
		case st := <-results:
			if i == 0 {
				first = st
			} else if st.Verdict != first.Verdict || !st.SettledAt.Equal(first.SettledAt) {
				t.Fatalf("concurrent SettleAtHorizon diverged: %+v vs %+v", first, st)
			}
		}
	}
	if _, err := wm.SettleAtHorizon(ctx, "fc:miss", settleAt); err != nil {
		t.Fatalf("SettleAtHorizon fc:miss: %v", err)
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	cal := worldmachine.DeskCalibrationSummary(snap, "desk:ci")
	if cal.SettledCount != 2 || cal.MetCount != 1 || cal.SkillOverBase <= 0.2 {
		t.Fatalf("unexpected DeskCalibrationSummary: %+v", cal)
	}
	co := worldmachine.CoOccurrences(snap, "fc:hit")
	if len(co) == 0 || co[0].EventID != "ev:1" || !co[0].ContainsOther {
		t.Fatalf("expected ev:1 co-occurring inside fc:hit span, got %+v", co)
	}
	ve := worldmachine.VirtualVectorEdges(snap, []float64{1, 0}, 0.9, 5)
	if len(ve) != 2 {
		t.Fatalf("expected 2 virtual vector edges >= 0.9 (fc:hit and src:1), got %+v", ve)
	}
}

func TestF13CrossStoreAtomicityOnSQLStore(t *testing.T) {
	ctx := context.Background()
	wmA, og := newSQLWM(t)
	// Second independent *worldmachine.Store handle sharing the exact same SQLStore (no shared s.mu).
	wmB := worldmachine.NewStore(og, worldmachine.Scope{OwnerID: "owner-sql", ComputerID: "comp-sql"})
	t0 := baseTime()
	horizon := t0.Add(time.Hour)
	grace := time.Minute

	// 1. Cross-Store R92 supersession race: exactly one superseder must win, zero forks.
	if err := wmA.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:root", AuthorEntityID: "desk:ci", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, Horizon: horizon, GraceBuffer: grace, JoinedEntities: []string{"gate:a"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.5, Horizon: horizon, GraceBuffer: grace}},
	}); err != nil {
		t.Fatalf("Call fc:root: %v", err)
	}

	supErrs := make(chan error, 2)
	for i, handle := range []*worldmachine.Store{wmA, wmB} {
		go func(idx int, st *worldmachine.Store) {
			supErrs <- st.Call(ctx, worldmachine.Event{
				Envelope: worldmachine.EventEnvelope{
					ID: "fc:sup-" + string(rune('a'+idx)), AuthorEntityID: "desk:ci", Stroke: worldmachine.StrokeForecast,
					Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
					CreatedAt: t0.Add(5 * time.Minute), Horizon: horizon, GraceBuffer: grace,
					JoinedEntities: []string{"gate:a"}, SupersedesEventID: "fc:root",
				},
				Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.7, Horizon: horizon, GraceBuffer: grace}},
			})
		}(i, handle)
	}
	supOK := 0
	for i := 0; i < 2; i++ {
		if err := <-supErrs; err == nil {
			supOK++
		}
	}
	if supOK != 1 {
		t.Fatalf("cross-Store R92 supersession race: %d succeeded, want exactly 1", supOK)
	}

	// 2. Cross-Store disjoint Split race on a 2-source event: at most 1 must commit so ev:pair is never emptied.
	_ = wmA.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "ev:pair", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0,
		},
	})
	_ = wmA.Arrive(ctx, worldmachine.Source{ID: "src:p1", ArrivedAt: t0.Add(time.Minute), BodyRef: "cap://p1", OriginPublisher: "reuters", Mentions: []string{"ent:p"}})
	_ = wmA.Arrive(ctx, worldmachine.Source{ID: "src:p2", ArrivedAt: t0.Add(2 * time.Minute), BodyRef: "cap://p2", OriginPublisher: "ap", Mentions: []string{"ent:p"}})
	_ = wmA.Attach(ctx, "src:p1", "ev:pair", "desk:capture", t0.Add(3*time.Minute))
	_ = wmA.Attach(ctx, "src:p2", "ev:pair", "desk:capture", t0.Add(3*time.Minute))

	splitErrs := make(chan error, 2)
	go func() {
		splitErrs <- wmA.Split(ctx, "ev:pair", worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{ID: "ev:split-a", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome, Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0.Add(4 * time.Minute)},
		}, []string{"src:p1"}, "desk:capture", t0.Add(4*time.Minute))
	}()
	go func() {
		splitErrs <- wmB.Split(ctx, "ev:pair", worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{ID: "ev:split-b", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome, Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0.Add(4 * time.Minute)},
		}, []string{"src:p2"}, "desk:capture", t0.Add(4*time.Minute))
	}()
	splitOK := 0
	for i := 0; i < 2; i++ {
		if err := <-splitErrs; err == nil {
			splitOK++
		}
	}
	if splitOK != 1 {
		t.Fatalf("cross-Store disjoint Split race: %d succeeded, want exactly 1", splitOK)
	}
	snap, err := wmA.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(worldmachine.OutcomeEventView(snap, "ev:pair").SourceIDs) != 1 {
		t.Fatalf("ev:pair emptied by disjoint Split race: %+v", worldmachine.OutcomeEventView(snap, "ev:pair"))
	}

	// 3. Cross-Store Call(Supersedes) vs SettleAtHorizon race: never both active-settled and superseded.
	_ = wmA.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:race", AuthorEntityID: "desk:ci", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, Horizon: horizon, GraceBuffer: grace, JoinedEntities: []string{"gate:b"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.4, Horizon: horizon, GraceBuffer: grace}},
	})
	raceDone := make(chan error, 2)
	var settledResult worldmachine.HorizonSettlement
	go func() {
		raceDone <- wmA.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "fc:race-sup", AuthorEntityID: "desk:ci", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: t0.Add(10 * time.Minute), Horizon: horizon, GraceBuffer: grace,
				JoinedEntities: []string{"gate:b"}, SupersedesEventID: "fc:race",
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.8, Horizon: horizon, GraceBuffer: grace}},
		})
	}()
	go func() {
		st, err := wmB.SettleAtHorizon(ctx, "fc:race", horizon.Add(grace+time.Second))
		settledResult = st
		raceDone <- err
	}()
	err1 := <-raceDone
	err2 := <-raceDone
	_ = err1
	_ = err2
	snap, err = wmA.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot after race: %v", err)
	}
	_, supExists := snap.Events["fc:race-sup"]
	st, settled := snap.Settlements["fc:race"]
	if supExists && settled && !st.Superseded {
		t.Fatalf("race produced both live superseder and active (non-superseded) settlement: %+v (returned %+v)", st, settledResult)
	}
}

func TestF14SecurityExploitRegressions(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()
	horizon := t0.Add(time.Hour)

	mustPutEntity(t, s, worldmachine.Entity{ID: "desk:victim", Kind: worldmachine.EntityDesk, CreatedAt: t0})
	mustPutEntity(t, s, worldmachine.Entity{ID: "desk:attacker", Kind: worldmachine.EntityDesk, CreatedAt: t0})

	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:victim", AuthorEntityID: "desk:victim", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, Horizon: horizon, GraceBuffer: time.Minute, JoinedEntities: []string{"ent:v"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.7, Horizon: horizon, GraceBuffer: time.Minute}},
	}); err != nil {
		t.Fatalf("Call fc:victim: %v", err)
	}

	// B2: OpenOutcomeEvent or non-forecast Call MUST NOT forge R92 supersession.
	if err := s.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "ev:forged-sup", AuthorEntityID: "desk:attacker", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources,
			CreatedAt: t0.Add(time.Minute), SupersedesEventID: "fc:victim",
		},
	}); err == nil {
		t.Fatal("B2 regression: OpenOutcomeEvent forged SupersedesEventID")
	}
	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "ev:nonfc-sup", AuthorEntityID: "desk:victim", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0.Add(time.Minute), SupersedesEventID: "fc:victim",
		},
	}); err == nil {
		t.Fatal("B2 regression: non-forecast Call forged SupersedesEventID")
	}

	// B3: Call MUST NOT smuggle a Score payload to forge third-party external scores.
	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:smuggle", AuthorEntityID: "desk:attacker", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0.Add(time.Minute), Horizon: horizon, GraceBuffer: time.Minute, JoinedEntities: []string{"ent:v"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 0.5, Horizon: horizon, GraceBuffer: time.Minute},
			Score: &worldmachine.ScoreSpec{
				ForecastEventID: "fc:victim", Direction: worldmachine.ScoreWorld,
				ScorerEntityID: "desk:victim", SubjectEntityID: "desk:attacker", Value: 1.0,
			},
		},
	}); err == nil {
		t.Fatal("B3 regression: Call smuggled Score payload")
	}

	// N2: Duplicate external scores by the same scorer on the same forecast dedupe to 1 sample (latest value).
	for i, val := range []float64{0.1, 0.2, 0.3, 0.9} {
		if err := s.RecordScore(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "sc:dup-" + string(rune('a'+i)), AuthorEntityID: "desk:attacker", Stroke: worldmachine.StrokeTrust,
				Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingEvents, CreatedAt: t0.Add(time.Duration(2+i) * time.Minute),
			},
			Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
				ForecastEventID: "fc:victim", Direction: worldmachine.ScoreCrossDesk,
				ScorerEntityID: "desk:attacker", SubjectEntityID: "desk:victim", Value: val,
			}},
		}); err != nil {
			t.Fatalf("RecordScore dup %d: %v", i, err)
		}
	}
	snap, _ := s.Snapshot(ctx)
	tr := worldmachine.SourceTrust(snap, "desk:attacker", "desk:victim")
	if tr.Samples != 1 || math.Abs(tr.MeanAccuracy-0.9) > 1e-9 {
		t.Fatalf("N2 regression: duplicate scores not deduped to latest: %+v", tr)
	}

	// N3: Foreign desk cannot inject a lesson into desk:victim or retract desk:victim's lesson.
	if err := s.Learn(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "les:victim", AuthorEntityID: "desk:victim", Stroke: worldmachine.StrokeLesson,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingEvents,
			CreatedAt: t0.Add(5 * time.Minute), Horizon: horizon, GraceBuffer: time.Minute, JoinedEntities: []string{"ent:v"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{Text: "victim lesson", ScopeDeskID: "desk:victim"},
			Claim:  &worldmachine.ClaimSpec{Probability: 0.7, Horizon: horizon, GraceBuffer: time.Minute},
		},
	}, []string{"fc:victim"}); err != nil {
		t.Fatalf("Learn victim: %v", err)
	}
	if err := s.Learn(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "les:inject", AuthorEntityID: "desk:attacker", Stroke: worldmachine.StrokeLesson,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingEvents,
			CreatedAt: t0.Add(6 * time.Minute), Horizon: horizon, GraceBuffer: time.Minute, JoinedEntities: []string{"ent:v"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{Text: "injected", ScopeDeskID: "desk:victim"},
			Claim:  &worldmachine.ClaimSpec{Probability: 0.7, Horizon: horizon, GraceBuffer: time.Minute},
		},
	}, []string{"fc:victim"}); err == nil {
		t.Fatal("N3 regression: foreign desk injected lesson into desk:victim")
	}
	if err := s.Learn(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "les:retract-victim", AuthorEntityID: "desk:attacker", Stroke: worldmachine.StrokeLesson,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingEvents,
			CreatedAt: t0.Add(7 * time.Minute), Horizon: horizon, GraceBuffer: time.Minute, JoinedEntities: []string{"ent:v"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{Text: "evil retract", ScopeDeskID: "desk:attacker", RetractsLessonID: "les:victim"},
			Claim:  &worldmachine.ClaimSpec{Probability: 0.7, Horizon: horizon, GraceBuffer: time.Minute},
		},
	}, nil); err == nil {
		t.Fatal("N3 regression: foreign desk retracted desk:victim's lesson")
	}

	// N6: Sealed event with cleartext payload MUST be rejected.
	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:sealed-bad", AuthorEntityID: "desk:victim", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0.Add(8 * time.Minute), Horizon: horizon, GraceBuffer: time.Minute,
			JoinedEntities: []string{"ent:v"}, Sealed: true, PayloadDigest: "sha256:abc",
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.9, Horizon: horizon, GraceBuffer: time.Minute}},
	}); err == nil {
		t.Fatal("N6 regression: sealed event accepted cleartext payload")
	}
}

func TestF15Rev3BlockerRegressions(t *testing.T) {
	ctx := context.Background()
	wm, _ := newSQLWM(t)
	t0 := baseTime()
	horizon := t0.Add(time.Hour)
	grace := time.Minute

	// 1. Cite MUST NOT clobber supersession slot or wedge SettleAtHorizon, and MUST reject structural kinds.
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:r", AuthorEntityID: "desk:ci", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, Horizon: horizon, GraceBuffer: grace, JoinedEntities: []string{"ent:x"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.5, Horizon: horizon, GraceBuffer: grace}},
	}); err != nil {
		t.Fatalf("Call fc:r: %v", err)
	}
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:s", AuthorEntityID: "desk:ci", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0.Add(time.Minute), Horizon: horizon, GraceBuffer: grace,
			JoinedEntities: []string{"ent:x"}, SupersedesEventID: "fc:r",
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.8, Horizon: horizon, GraceBuffer: grace}},
	}); err != nil {
		t.Fatalf("Call fc:s: %v", err)
	}
	for _, reserved := range []string{worldmachine.CiteSupersedes, worldmachine.CiteScoreOf, worldmachine.CiteLessonEvidence, worldmachine.CiteRetractsLesson, "collision_confirms"} {
		if err := wm.Cite(ctx, worldmachine.Citation{FromEventID: "fc:s", ToEventID: "fc:r", Kind: reserved, CreatedAt: t0.Add(2 * time.Minute), AuthorEntityID: "desk:ci"}); err == nil {
			t.Fatalf("Cite accepted reserved structural kind %q", reserved)
		}
	}
	// Even after an explicit content citation from fc:s to fc:r, supersession MUST stay intact and SettleAtHorizon MUST succeed silently.
	if err := wm.Cite(ctx, worldmachine.Citation{FromEventID: "fc:s", ToEventID: "fc:r", Kind: worldmachine.CiteDefault, CreatedAt: t0.Add(2 * time.Minute), AuthorEntityID: "desk:ci"}); err != nil {
		t.Fatalf("Cite explicit cites: %v", err)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	chk, err := worldmachine.CheckForecast(snap, "fc:r")
	if err != nil || !chk.Superseded || chk.SupersededBy != "fc:s" {
		t.Fatalf("Cite clobbered supersession: %+v err=%v", chk, err)
	}
	st, err := wm.SettleAtHorizon(ctx, "fc:r", horizon.Add(grace+time.Second))
	if err != nil || !st.Superseded || st.ShouldWake {
		t.Fatalf("SettleAtHorizon wedged or mis-settled after Cite: %+v err=%v", st, err)
	}

	// 2. Cite MUST require AuthorEntityID == from event's author (no L9 corroboration forgery).
	_ = wm.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{ID: "ev:empty", AuthorEntityID: "desk:story", Stroke: worldmachine.StrokeOutcome, Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0},
	})
	_ = wm.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{ID: "ev:backed", AuthorEntityID: "desk:story", Stroke: worldmachine.StrokeOutcome, Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0},
	})
	_ = wm.Arrive(ctx, worldmachine.Source{ID: "src:w1", ArrivedAt: t0, BodyRef: "cap://w1", OriginPublisher: "reuters", Mentions: []string{"ent:x"}})
	_ = wm.Arrive(ctx, worldmachine.Source{ID: "src:w2", ArrivedAt: t0, BodyRef: "cap://w2", OriginPublisher: "ap", Mentions: []string{"ent:x"}})
	_ = wm.Attach(ctx, "src:w1", "ev:backed", "desk:capture", t0)
	_ = wm.Attach(ctx, "src:w2", "ev:backed", "desk:capture", t0)
	if err := wm.Cite(ctx, worldmachine.Citation{FromEventID: "ev:empty", ToEventID: "ev:backed", Kind: worldmachine.CiteTranscludes, CreatedAt: t0, AuthorEntityID: "desk:evil"}); err == nil {
		t.Fatal("Cite allowed non-author to attach transclusion citation (L9 forgery)")
	}
	if err := wm.Cite(ctx, worldmachine.Citation{FromEventID: "ev:empty", ToEventID: "ev:backed", Kind: worldmachine.CiteTranscludes, CreatedAt: t0, AuthorEntityID: ""}); err == nil {
		t.Fatal("Cite allowed empty author")
	}

	// 3. Non-Call writers MUST NOT mint StrokeForecast events (envelope-class smuggling).
	if err := wm.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "ev:fake-fc", AuthorEntityID: "desk:evil", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingSources,
			CreatedAt: t0, Horizon: horizon, JoinedEntities: []string{"ent:x"},
		},
	}); err == nil {
		t.Fatal("OpenOutcomeEvent allowed StrokeForecast")
	}
	if err := wm.RecordScore(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "sc:fake-fc", AuthorEntityID: "desk:evil", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingEvents, CreatedAt: t0,
		},
		Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
			ForecastEventID: "fc:s", Direction: worldmachine.ScoreCrossDesk,
			ScorerEntityID: "desk:evil", SubjectEntityID: "desk:ci", Value: 0.5,
		}},
	}); err == nil {
		t.Fatal("RecordScore allowed StrokeForecast")
	}
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "call:fake-lesson", AuthorEntityID: "desk:evil", Stroke: worldmachine.StrokeLesson,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingClaim, CreatedAt: t0,
		},
	}); err == nil {
		t.Fatal("Call allowed StrokeLesson")
	}
}
