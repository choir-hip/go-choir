package worldmachine_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// WM4 worldmachine failure-list tests:
//  W1  IngestCapture loads local-region committed nowcasts, forecasts, outcome
//      events, and entities, and emits all four structured collision relations
//      (confirms, adds, repeats, contradicts) while preserving Law L4 ordering
//      (ArrivedAt preserved honestly; pre-call captures never falsely confirm a
//      forecast) and strict idempotency on replay.
//  W2  Capture desk writes ScoreCaptureSelf (Law L8: self-score ONLY, never
//      moves SourceTrust); capture desk cannot write external scores on itself.
//  W3  Texture RecordTextureCaptureScore writes external ScoreTextureVsCapture
//      against raw text (refuses empty raw text; Law L8 scorer != desk:capture),
//      distinguishes faithful vs drifted compression, updates SourceTrust and
//      CaptureCompressionTrust (including SelfVsExternalDifference & audit ratio).
//  W4  Raw-read floor > 0 is strictly enforced: ValidateRawReadShare refuses
//      <= 0 or < floor, ClampRawReadShare and RecommendedRawReadShare never hit
//      zero, and SelectRawReadSpotChecks always selects >= 1 capture for non-empty sets.
//  W5  Owner-private capture isolation: owner-private captures carry IFC labels,
//      never attach to shared outcome events, redact summaries, and stay hidden
//      from non-private neighborhood/collision views.
//  W6  Law L9 corroboration stays intact: external captures keep SourceDeskID
//      empty so UnderlyingOutlets counts distinct OriginPublishers; internal
//      Choir captures with SourceDeskID != "" do not count as external outlets.

func TestWM4IngestCaptureAllFourCollisionsLawL4AndIdempotency(t *testing.T) {
	ctx := context.Background()
	wm := newMemoryWM(t)
	t0 := baseTime()
	horizon := t0.Add(6 * time.Hour)

	// Seed already-committed local-region world state:
	// 1. Forecast on ent:port_reopen called at t0+10m (p=0.80)
	fcEv := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:port-open", AuthorEntityID: "desk:beat:shipping", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0.Add(10 * time.Minute), Horizon: horizon,
			JoinedEntities: []string{"ent:port_reopen"}, TopicTags: []string{"topic:shipping"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: 0.80, Horizon: horizon,
				Summary: "Port terminal reopens and cargo traffic resumes",
			},
		},
	}
	if err := wm.Call(ctx, fcEv); err != nil {
		t.Fatalf("Call fc:port-open: %v", err)
	}
	// 2. Committed nowcast claim on ent:tariff_deal at t0
	ncEv := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "nc:tariff-deal", AuthorEntityID: "desk:texture:tariff", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, JoinedEntities: []string{"ent:tariff_deal"}, TopicTags: []string{"topic:trade"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: 1.0,
				Summary:     "Ministers confirmed tariff deal approved by parliament",
			},
		},
	}
	if err := wm.Call(ctx, ncEv); err != nil {
		t.Fatalf("Call nc:tariff-deal: %v", err)
	}

	// Pre-call capture (t0+5m <= fc:port-open.CreatedAt t0+10m) MUST NOT produce
	// CollisionConfirms on fc:port-open (strict Law L4) and MUST preserve ArrivedAt.
	preRes, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	_ = preRes
	resPre, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-pre-port",
		URL:             "https://reuters.com/port-prep",
		Title:           "Port officials prepare terminal reopening schedule",
		Summary:         "Port officials prepare terminal reopening schedule with dock crews",
		OriginPublisher: "reuters.com",
		ArrivedAt:       t0.Add(5 * time.Minute),
		DocHash:         "hash-pre-port",
		Mentions:        []string{"ent:port_reopen", "ent:dock_union"},
		TopicTags:       []string{"topic:shipping"},
	})
	if err != nil {
		t.Fatalf("IngestCapture pre-call: %v", err)
	}
	if !resPre.Source.ArrivedAt.Equal(t0.Add(5 * time.Minute)) {
		t.Fatalf("Law L4 violated: ArrivedAt altered to %v", resPre.Source.ArrivedAt)
	}
	foundPreAdd := false
	for _, col := range resPre.Collisions {
		if col.Payload.Collision.TargetEventID == "fc:port-open" {
			if col.Payload.Collision.Relation == worldmachine.CollisionConfirms {
				t.Fatalf("Law L4 violated: pre-call capture must not emit CollisionConfirms on later forecast")
			}
			if col.Payload.Collision.Relation == worldmachine.CollisionAdds {
				foundPreAdd = true
			}
		}
	}
	if !foundPreAdd {
		t.Fatalf("expected pre-call capture with new entity to emit CollisionAdds on fc:port-open; collisions=%+v", resPre.Collisions)
	}

	// 1. CONFIRMS: post-call capture (t0+20m > fc:port-open.CreatedAt) confirms fc:port-open.
	resConfirm, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-confirm-port",
		URL:             "https://apnews.com/port-reopens",
		Title:           "Port terminal reopened and cargo vessels resumed loading",
		Summary:         "Port terminal reopened today as cargo traffic resumed",
		OriginPublisher: "apnews.com",
		ArrivedAt:       t0.Add(20 * time.Minute),
		DocHash:         "hash-confirm-port",
		Mentions:        []string{"ent:port_reopen"},
		TopicTags:       []string{"topic:shipping"},
	})
	if err != nil {
		t.Fatalf("IngestCapture confirms: %v", err)
	}
	hasConfirm := false
	for _, col := range resConfirm.Collisions {
		if col.Payload.Collision.TargetEventID == "fc:port-open" && col.Payload.Collision.Relation == worldmachine.CollisionConfirms {
			hasConfirm = true
		}
	}
	if !hasConfirm {
		t.Fatalf("expected CollisionConfirms against fc:port-open, got %+v", resConfirm.Collisions)
	}

	// 2. REPEATS: duplicate doc_hash / same publisher with no new entities against outcome event.
	resRepeat, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-repeat-port",
		URL:             "https://apnews.com/port-reopens?utm=synd",
		Title:           "Port terminal reopened and cargo vessels resumed loading",
		Summary:         "Port terminal reopened today as cargo traffic resumed",
		OriginPublisher: "apnews.com",
		ArrivedAt:       t0.Add(25 * time.Minute),
		DocHash:         "hash-confirm-port", // exact same doc hash as cap-confirm-port!
		Mentions:        []string{"ent:port_reopen"},
		TopicTags:       []string{"topic:shipping"},
	})
	if err != nil {
		t.Fatalf("IngestCapture repeats: %v", err)
	}
	hasRepeat := false
	for _, col := range resRepeat.Collisions {
		if col.Payload.Collision.Relation == worldmachine.CollisionRepeats {
			hasRepeat = true
		}
	}
	if !hasRepeat {
		t.Fatalf("expected CollisionRepeats for duplicate doc_hash capture, got %+v", resRepeat.Collisions)
	}

	// 3. CONTRADICTS: capture explicitly refutes/contradicts committed affirmative nowcast nc:tariff-deal.
	resContra, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-contra-tariff",
		URL:             "https://bbc.com/tariff-denied",
		Title:           "Parliament rejected and denied tariff deal report as false",
		Summary:         "Lawmakers denied the tariff deal was approved and retracted the earlier notice",
		OriginPublisher: "bbc.com",
		ArrivedAt:       t0.Add(30 * time.Minute),
		DocHash:         "hash-contra-tariff",
		Mentions:        []string{"ent:tariff_deal"},
		TopicTags:       []string{"topic:trade"},
	})
	if err != nil {
		t.Fatalf("IngestCapture contradicts: %v", err)
	}
	hasContra := false
	for _, col := range resContra.Collisions {
		if col.Payload.Collision.TargetEventID == "nc:tariff-deal" && col.Payload.Collision.Relation == worldmachine.CollisionContradicts {
			hasContra = true
		}
	}
	if !hasContra {
		t.Fatalf("expected CollisionContradicts against nc:tariff-deal, got %+v", resContra.Collisions)
	}

	// 4. ADDS: capture adds new angle/entities to tariff_deal without contradicting or repeating.
	resAdd, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-add-tariff",
		URL:             "https://ft.com/tariff-customs-timeline",
		Title:           "Customs agencies publish implementation schedule for regional ports",
		Summary:         "Customs officials outlined phased compliance deadlines for exporters",
		OriginPublisher: "ft.com",
		ArrivedAt:       t0.Add(35 * time.Minute),
		DocHash:         "hash-add-tariff",
		Mentions:        []string{"ent:tariff_deal", "ent:customs_board", "ent:export_council"},
		TopicTags:       []string{"topic:trade"},
	})
	if err != nil {
		t.Fatalf("IngestCapture adds: %v", err)
	}
	hasAdd := false
	for _, col := range resAdd.Collisions {
		if col.Payload.Collision.TargetEventID == "nc:tariff-deal" && col.Payload.Collision.Relation == worldmachine.CollisionAdds {
			hasAdd = true
		}
	}
	if !hasAdd {
		t.Fatalf("expected CollisionAdds against nc:tariff-deal, got %+v", resAdd.Collisions)
	}

	// Strict idempotency on replay: snapshot counts must remain identical.
	beforeSnap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot before replay: %v", err)
	}
	replayRes, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-confirm-port",
		URL:             "https://apnews.com/port-reopens",
		Title:           "Port terminal reopened and cargo vessels resumed loading",
		Summary:         "Port terminal reopened today as cargo traffic resumed",
		OriginPublisher: "apnews.com",
		ArrivedAt:       t0.Add(99 * time.Minute), // different wall clock must NOT overwrite original ArrivedAt
		DocHash:         "hash-confirm-port",
		Mentions:        []string{"ent:port_reopen"},
		TopicTags:       []string{"topic:shipping"},
	})
	if err != nil {
		t.Fatalf("IngestCapture replay: %v", err)
	}
	if !replayRes.Replayed {
		t.Fatalf("expected Replayed=true on duplicate captureID")
	}
	if !replayRes.Source.ArrivedAt.Equal(t0.Add(20 * time.Minute)) {
		t.Fatalf("replay altered ArrivedAt: got %v, want %v", replayRes.Source.ArrivedAt, t0.Add(20*time.Minute))
	}
	afterSnap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot after replay: %v", err)
	}
	if len(beforeSnap.Sources) != len(afterSnap.Sources) ||
		len(beforeSnap.Events) != len(afterSnap.Events) ||
		len(beforeSnap.Backings) != len(afterSnap.Backings) ||
		len(beforeSnap.Citations) != len(afterSnap.Citations) {
		t.Fatalf("replay duplicated records: before=(src=%d ev=%d back=%d cite=%d) after=(src=%d ev=%d back=%d cite=%d)",
			len(beforeSnap.Sources), len(beforeSnap.Events), len(beforeSnap.Backings), len(beforeSnap.Citations),
			len(afterSnap.Sources), len(afterSnap.Events), len(afterSnap.Backings), len(afterSnap.Citations))
	}

	// Verify all 4 collision relations appear in CaptureCompressionTrust.CollisionCounts.
	trustSummary := worldmachine.CaptureCompressionTrust(afterSnap, worldmachine.CorpusEntityID)
	for _, rel := range []worldmachine.CollisionRelation{
		worldmachine.CollisionConfirms,
		worldmachine.CollisionAdds,
		worldmachine.CollisionRepeats,
		worldmachine.CollisionContradicts,
	} {
		if trustSummary.CollisionCounts[rel] == 0 {
			t.Fatalf("expected non-zero collision count for %s, got %+v", rel, trustSummary.CollisionCounts)
		}
	}
}

func TestWM4CaptureSelfScoreAndLawL8Enforcement(t *testing.T) {
	ctx := context.Background()
	wm := newMemoryWM(t)
	t0 := baseTime()

	res, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-self-1",
		URL:             "https://reuters.com/grid",
		Title:           "Grid operators report steady power output",
		Summary:         "Regional grid operators reported steady output across stations",
		OriginPublisher: "reuters.com",
		ArrivedAt:       t0,
		Mentions:        []string{"ent:grid_operator"},
	})
	if err != nil {
		t.Fatalf("IngestCapture: %v", err)
	}
	if res.SelfScoreEvent.Payload == nil || res.SelfScoreEvent.Payload.Score == nil {
		t.Fatalf("expected self-score payload")
	}
	sc := res.SelfScoreEvent.Payload.Score
	if sc.Direction != worldmachine.ScoreCaptureSelf || sc.Direction.IsExternal() {
		t.Fatalf("Law L8 violated: capture self-score must be ScoreCaptureSelf (non-external), got %s", sc.Direction)
	}
	if sc.ScorerEntityID != worldmachine.CaptureDeskEntityID || sc.SubjectEntityID != worldmachine.CaptureDeskEntityID {
		t.Fatalf("unexpected self-score parties: %+v", sc)
	}

	// Self-score alone MUST NOT move SourceTrust (Samples == 0).
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	tr := worldmachine.SourceTrust(snap, "desk:texture", worldmachine.CaptureDeskEntityID)
	if tr.Samples != 0 {
		t.Fatalf("Law L8 violated: self-score moved SourceTrust samples to %d", tr.Samples)
	}

	// Capture desk MUST be refused if it attempts to write an external ScoreTextureVsCapture on itself.
	if _, err := worldmachine.RecordTextureCaptureScore(ctx, wm, worldmachine.TextureCaptureScoreInput{
		ScorerDeskID: worldmachine.CaptureDeskEntityID,
		CaptureID:    "cap-self-1",
		RawText:      "Grid operators report steady power output across stations.",
		ScoredAt:     t0.Add(time.Minute),
	}); !errors.Is(err, worldmachine.ErrInvalidInput) {
		t.Fatalf("Law L8 violated: expected ErrInvalidInput when desk:capture attempts external score, got %v", err)
	}
}

func TestWM4TextureCompressionScoringAndTrustSummary(t *testing.T) {
	ctx := context.Background()
	wm := newMemoryWM(t)
	t0 := baseTime()

	// Ingest 4 captures: 3 faithful compressions and 1 drifted compression.
	captures := []struct {
		id      string
		title   string
		summary string
		ents    []string
		rawText string
	}{
		{
			id:      "cap-faith-1",
			title:   "Central bank holds benchmark interest rate steady",
			summary: "Central bank officials voted to keep the benchmark interest rate unchanged",
			ents:    []string{"ent:central_bank"},
			rawText: "Central bank officials voted unanimously on Tuesday to hold the benchmark interest rate steady at 4.5 percent while monitoring inflation.",
		},
		{
			id:      "cap-faith-2",
			title:   "Rail operator completes bridge inspection ahead of schedule",
			summary: "Rail engineers finished inspecting the river bridge and cleared passenger trains",
			ents:    []string{"ent:rail_operator"},
			rawText: "Rail operator engineers completed the river bridge inspection ahead of schedule and cleared passenger trains to resume morning service.",
		},
		{
			id:      "cap-faith-3",
			title:   "Maritime agency issues storm advisory for northern coast",
			summary: "Maritime officials warned vessels of high winds along the northern coast",
			ents:    []string{"ent:maritime_agency"},
			rawText: "The maritime agency issued a storm advisory warning vessels of high winds and heavy swells along the northern coast through Thursday.",
		},
		{
			id:      "cap-drift-4",
			title:   "Mars colony signs lunar treaty with penguin syndicate",
			summary: "Unrelated hallucinated summary that never appears in raw article",
			ents:    []string{"ent:mars_colony", "ent:penguin_syndicate"},
			rawText: "Local city council approved funding for three public libraries and two community parks during its annual budget hearing.",
		},
	}

	for i, c := range captures {
		if _, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
			CaptureID:       c.id,
			URL:             "https://reuters.com/" + c.id,
			Title:           c.title,
			Summary:         c.summary,
			OriginPublisher: "reuters.com",
			ArrivedAt:       t0.Add(time.Duration(i) * time.Minute),
			Mentions:        c.ents,
		}); err != nil {
			t.Fatalf("IngestCapture %s: %v", c.id, err)
		}
	}

	// Refuses scoring without raw text (raw reads > 0 anchor).
	if _, err := worldmachine.RecordTextureCaptureScore(ctx, wm, worldmachine.TextureCaptureScoreInput{
		ScorerDeskID: "desk:texture",
		CaptureID:    "cap-faith-1",
		RawText:      "   ",
		ScoredAt:     t0.Add(10 * time.Minute),
	}); !errors.Is(err, worldmachine.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput when raw text is empty, got %v", err)
	}

	// Score faithful vs drifted capture against raw text.
	evFaith1, err := worldmachine.RecordTextureCaptureScore(ctx, wm, worldmachine.TextureCaptureScoreInput{
		ScorerDeskID: "desk:texture",
		CaptureID:    "cap-faith-1",
		RawText:      captures[0].rawText,
		AuditKey:     "run-1",
		ScoredAt:     t0.Add(10 * time.Minute),
	})
	if err != nil {
		t.Fatalf("RecordTextureCaptureScore faith-1: %v", err)
	}
	evDrift4, err := worldmachine.RecordTextureCaptureScore(ctx, wm, worldmachine.TextureCaptureScoreInput{
		ScorerDeskID: "desk:texture",
		CaptureID:    "cap-drift-4",
		RawText:      captures[3].rawText,
		AuditKey:     "run-1",
		ScoredAt:     t0.Add(11 * time.Minute),
	})
	if err != nil {
		t.Fatalf("RecordTextureCaptureScore drift-4: %v", err)
	}
	if evFaith1.Payload.Score.Value <= evDrift4.Payload.Score.Value {
		t.Fatalf("faithful compression (%.3f) should outscore drifted compression (%.3f)",
			evFaith1.Payload.Score.Value, evDrift4.Payload.Score.Value)
	}
	if evDrift4.Payload.Score.Value > 0.25 {
		t.Fatalf("expected drifted hallucinated compression to score low (<=0.25), got %.3f (%s)",
			evDrift4.Payload.Score.Value, evDrift4.Payload.Score.Notes)
	}

	// Score the other two faithful captures as well so N >= MinTrustSamples.
	for i := 1; i <= 2; i++ {
		if _, err := worldmachine.RecordTextureCaptureScore(ctx, wm, worldmachine.TextureCaptureScoreInput{
			ScorerDeskID: "desk:texture",
			CaptureID:    captures[i].id,
			RawText:      captures[i].rawText,
			AuditKey:     "run-1",
			ScoredAt:     t0.Add(time.Duration(12+i) * time.Minute),
		}); err != nil {
			t.Fatalf("RecordTextureCaptureScore %s: %v", captures[i].id, err)
		}
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	summary := worldmachine.CaptureCompressionTrust(snap, "desk:texture")
	if summary.CompressedCaptures != 4 || summary.RawAuditedCaptures != 4 || summary.AuditCount != 4 {
		t.Fatalf("unexpected audit counts: %+v", summary)
	}
	if summary.RawReadAuditRatio != 1.0 {
		t.Fatalf("expected RawReadAuditRatio=1.0, got %.3f", summary.RawReadAuditRatio)
	}
	if summary.Trust.Samples != 4 || summary.Trust.NTooSmall {
		t.Fatalf("expected Trust.Samples=4 and NTooSmall=false, got %+v", summary.Trust)
	}
	if summary.DiffCount != 4 {
		t.Fatalf("expected DiffCount=4 (self + external on all 4), got %d", summary.DiffCount)
	}
	if summary.RawReadFloor != worldmachine.CaptureRawReadFloor || summary.RecommendedRawShare < worldmachine.CaptureRawReadFloor {
		t.Fatalf("raw-read floor invariant broken: floor=%.3f recommended=%.3f", summary.RawReadFloor, summary.RecommendedRawShare)
	}

	// Verify SelfVsExternalDifference on drifted capture shows positive overconfidence (self > external).
	diffDrift, err := worldmachine.SelfVsExternalDifference(snap, worldmachine.CaptureReadEventID("cap-drift-4"))
	if err != nil {
		t.Fatalf("SelfVsExternalDifference: %v", err)
	}
	if diffDrift.SelfCount != 1 || diffDrift.ExternalCount != 1 || diffDrift.SignedDifference <= 0 {
		t.Fatalf("expected positive self-vs-external gap on drifted capture, got %+v", diffDrift)
	}
}

func TestWM4RawReadFloorStrictlyPositive(t *testing.T) {
	if worldmachine.CaptureRawReadFloor <= 0 {
		t.Fatalf("CaptureRawReadFloor must be strictly > 0, got %v", worldmachine.CaptureRawReadFloor)
	}
	for _, bad := range []float64{-0.5, 0.0, 0.01, 1.2} {
		if err := worldmachine.ValidateRawReadShare(bad); !errors.Is(err, worldmachine.ErrInvalidInput) {
			t.Fatalf("ValidateRawReadShare(%v) = %v, want ErrInvalidInput", bad, err)
		}
	}
	if err := worldmachine.ValidateRawReadShare(worldmachine.CaptureRawReadFloor); err != nil {
		t.Fatalf("ValidateRawReadShare(floor) failed: %v", err)
	}
	if got := worldmachine.ClampRawReadShare(0); got != worldmachine.CaptureRawReadFloor {
		t.Fatalf("ClampRawReadShare(0) = %v, want %v", got, worldmachine.CaptureRawReadFloor)
	}
	if got := worldmachine.ClampRawReadShare(-10); got != worldmachine.CaptureRawReadFloor {
		t.Fatalf("ClampRawReadShare(-10) = %v, want %v", got, worldmachine.CaptureRawReadFloor)
	}

	// Spot check selection MUST always return >= 1 even when requested share is 0.
	spot1 := worldmachine.SelectRawReadSpotChecks([]string{"c1"}, 0.0, "seed-1")
	if len(spot1) != 1 || spot1[0] != "c1" {
		t.Fatalf("SelectRawReadSpotChecks([c1], 0) = %v, want [c1]", spot1)
	}
	spot20 := worldmachine.SelectRawReadSpotChecks([]string{
		"c01", "c02", "c03", "c04", "c05", "c06", "c07", "c08", "c09", "c10",
		"c11", "c12", "c13", "c14", "c15", "c16", "c17", "c18", "c19", "c20",
	}, 0.0, "seed-2")
	if len(spot20) < 1 {
		t.Fatalf("SelectRawReadSpotChecks(20, 0) returned 0 captures; floor violated")
	}

	// Even at perfect external accuracy=1.0 and 0 overconfidence, RecommendedRawReadShare >= floor > 0.
	rec := worldmachine.RecommendedRawReadShare(worldmachine.CaptureCompressionTrustSummary{
		AuditCount: 100,
		Trust: worldmachine.TrustEstimate{
			Score:        2.5,
			Samples:      100,
			NTooSmall:    false,
			MeanAccuracy: 1.0,
		},
		MeanExternalScore: 1.0,
		MeanSelfExtDiff:   0.0,
	})
	if rec < worldmachine.CaptureRawReadFloor || rec <= 0 {
		t.Fatalf("RecommendedRawReadShare dipped below floor: %v < %v", rec, worldmachine.CaptureRawReadFloor)
	}
}

func TestWM4OwnerPrivateCaptureIsolationAndLawL9(t *testing.T) {
	ctx := context.Background()
	wm := newMemoryWM(t)
	t0 := baseTime()

	// Seed a shared outcome event on ent:budget with topic:budget.
	if _, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-pub-1",
		URL:             "https://reuters.com/budget",
		Title:           "Public budget overview released",
		Summary:         "Finance ministry published public budget overview",
		OriginPublisher: "reuters.com",
		ArrivedAt:       t0,
		Mentions:        []string{"ent:budget"},
		TopicTags:       []string{"topic:budget"},
	}); err != nil {
		t.Fatalf("IngestCapture pub-1: %v", err)
	}
	// Second independent publisher attaches to the same outcome event -> Law L9 corroborated!
	pub2, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-pub-2",
		URL:             "https://apnews.com/budget",
		Title:           "AP confirms public budget overview",
		Summary:         "Finance ministry budget figures confirmed by AP",
		OriginPublisher: "apnews.com",
		ArrivedAt:       t0.Add(2 * time.Minute),
		Mentions:        []string{"ent:budget"},
		TopicTags:       []string{"topic:budget"},
	})
	if err != nil {
		t.Fatalf("IngestCapture pub-2: %v", err)
	}
	snap, _ := wm.Snapshot(ctx)
	corrob := worldmachine.UnderlyingOutlets(snap, pub2.AttachedEvent)
	if !corrob.Corroborated(worldmachine.CorroborationMinOutlets) {
		t.Fatalf("Law L9 broken on external captures: expected >= 2 outlets, got %+v", corrob)
	}

	// Owner-private capture (detected via ProvenanceLabels even when OwnerPrivate=false) MUST:
	// - stay tagged owner_private:capture + world_untrusted
	// - clear OriginPublisher and Mentions BEFORE persisting Entity/Source rows
	//   (persisting ZERO secret entities and ZERO private outlet domain!)
	// - NOT attach to the shared outcome event
	// - redact secret title/summary text from Metadata, Claim.Summary, and Collision.Summary
	// - stay excluded from default (includeOwnerPrivate=false) collision & neighborhood views.
	secretPhrase := "TOP_SECRET_BANK_ACCOUNT_994411"
	privRes, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:        "cap-priv-1",
		URL:              "https://private.internal/memo",
		Title:            secretPhrase,
		Summary:          "Confidential memo " + secretPhrase,
		OriginPublisher:  "private.internal",
		ArrivedAt:        t0.Add(5 * time.Minute),
		Mentions:         []string{"ent:secret_bank_account"},
		TopicTags:        []string{"topic:budget"},
		ProvenanceLabels: []string{worldmachine.OwnerPrivateCaptureLabel},
		OwnerPrivate:     false,
	})
	if err != nil {
		t.Fatalf("IngestCapture priv-1: %v", err)
	}
	if !privRes.OwnerPrivate || !worldmachine.IsOwnerPrivateSource(privRes.Source) {
		t.Fatalf("expected owner-private taint on privRes")
	}
	if privRes.Source.OriginPublisher != "" || len(privRes.Source.Mentions) != 0 {
		t.Fatalf("owner-private capture leaked publisher/mentions: pub=%q mentions=%v", privRes.Source.OriginPublisher, privRes.Source.Mentions)
	}
	if privRes.AttachedEvent == pub2.AttachedEvent {
		t.Fatalf("owner-private capture leaked by attaching to shared outcome event %s", pub2.AttachedEvent)
	}
	if strings.Contains(privRes.ReadEvent.Payload.Claim.Summary, secretPhrase) {
		t.Fatalf("owner-private secret leaked into Claim.Summary: %q", privRes.ReadEvent.Payload.Claim.Summary)
	}
	if strings.Contains(privRes.Source.Metadata["title"], secretPhrase) || strings.Contains(privRes.Source.Metadata["url"], "private.internal") {
		t.Fatalf("owner-private metadata leaked title/url: %+v", privRes.Source.Metadata)
	}
	for _, col := range privRes.Collisions {
		if strings.Contains(col.Payload.Collision.Summary, secretPhrase) {
			t.Fatalf("owner-private secret leaked into Collision.Summary: %q", col.Payload.Collision.Summary)
		}
		if !worldmachine.IsOwnerPrivateEvent(col) {
			t.Fatalf("owner-private collision missing owner_private tag: %+v", col.Envelope.TopicTags)
		}
	}

	snap, _ = wm.Snapshot(ctx)
	if _, leaked := snap.Entities["ent:secret_bank_account"]; leaked {
		t.Fatalf("owner-private IFC leak: secret entity persisted into unlabelled Entities table")
	}
	if _, leaked := snap.Entities["outlet:private.internal"]; leaked {
		t.Fatalf("owner-private IFC leak: private domain persisted into unlabelled Entities table")
	}
	if cols := worldmachine.CaptureCollisionsForSource(snap, "cap-priv-1", false); len(cols) != 0 {
		t.Fatalf("expected owner-private collisions hidden when includeOwnerPrivate=false, got %d", len(cols))
	}
	if cols := worldmachine.CaptureCollisionsForSource(snap, "cap-priv-1", true); len(cols) == 0 {
		t.Fatalf("expected owner-private collisions visible when includeOwnerPrivate=true")
	}

	// Automatic scoring of an owner-private redacted capture MUST be refused (no bogus 0.0 score).
	if _, err := worldmachine.RecordTextureCaptureScore(ctx, wm, worldmachine.TextureCaptureScoreInput{
		ScorerDeskID: "desk:texture",
		CaptureID:    "cap-priv-1",
		RawText:      "Confidential memo " + secretPhrase,
		ScoredAt:     t0.Add(6 * time.Minute),
	}); !errors.Is(err, worldmachine.ErrOwnerPrivateRedacted) {
		t.Fatalf("expected ErrOwnerPrivateRedacted when auto-scoring private capture, got %v", err)
	}

	// Explicit caller-supplied score on owner-private capture still detects IsOwnerPrivateEvent
	// even when input OwnerPrivate=false, suppresses Notes, and tags owner_private:capture.
	explicitVal := 0.85
	explicitEv, err := worldmachine.RecordTextureCaptureScore(ctx, wm, worldmachine.TextureCaptureScoreInput{
		ScorerDeskID: "desk:texture",
		CaptureID:    "cap-priv-1",
		RawText:      "redacted",
		RawVerified:  true,
		Score:        &explicitVal,
		Notes:        "must_not_leak_" + secretPhrase,
		AuditKey:     "explicit-1",
		ScoredAt:     t0.Add(7 * time.Minute),
		OwnerPrivate: false,
	})
	if err != nil {
		t.Fatalf("explicit RecordTextureCaptureScore on private capture: %v", err)
	}
	if !worldmachine.IsOwnerPrivateEvent(explicitEv) {
		t.Fatalf("explicit private score missing owner_private tag: %+v", explicitEv.Envelope.TopicTags)
	}
	if strings.Contains(explicitEv.Payload.Score.Notes, secretPhrase) {
		t.Fatalf("explicit private score leaked secret into Notes: %q", explicitEv.Payload.Score.Notes)
	}

	// Internal Choir capture with empty SourceDeskID MUST still be recognized as Choir-owned,
	// clear OriginPublisher, stamp SourceDeskID, and NOT count as external outlet under Law L9.
	intRes, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-internal-1",
		URL:             "https://choir.news/pub/texture/story-1",
		Title:           "Choir internal story summary",
		Summary:         "Internal Choir story",
		OriginPublisher: "choir.news",
		SourceDeskID:    "",
		ArrivedAt:       t0.Add(10 * time.Minute),
		Mentions:        []string{"ent:internal_only"},
	})
	if err != nil {
		t.Fatalf("IngestCapture internal-1: %v", err)
	}
	if intRes.Source.OriginPublisher != "" || intRes.Source.SourceDeskID == "" {
		t.Fatalf("Choir-owned capture not isolated as internal: pub=%q desk=%q", intRes.Source.OriginPublisher, intRes.Source.SourceDeskID)
	}
	snap, _ = wm.Snapshot(ctx)
	intCorrob := worldmachine.UnderlyingOutlets(snap, intRes.AttachedEvent)
	if len(intCorrob.Outlets) != 0 || intCorrob.Corroborated(1) {
		t.Fatalf("Law L9 violated: internal Choir source counted as external outlet: %+v", intCorrob)
	}
}

func TestWM4LawL9RejectsAggregatorsShortenersProxiesAndChoirHosts(t *testing.T) {
	ctx := context.Background()
	wm := newMemoryWM(t)
	t0 := baseTime()

	// Seed one legitimate external publisher capture on ent:harbor_law9.
	first, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-l9-reuters",
		URL:             "https://www.reuters.com/world/harbor-reopens",
		Title:           "Harbor reopens after storm",
		Summary:         "Harbor reopens to cargo ships",
		OriginPublisher: "reuters.com",
		ArrivedAt:       t0,
		Mentions:        []string{"ent:harbor_law9"},
	})
	if err != nil {
		t.Fatalf("IngestCapture reuters: %v", err)
	}

	// Non-publishers & Choir-owned hosts attached to the SAME outcome event
	// must NEVER produce Corroborated(2) under Law L9.
	nonPublishers := []struct {
		id  string
		url string
		pub string
	}{
		{"cap-l9-hn", "https://news.ycombinator.com/item?id=420001", "ycombinator.com"},
		{"cap-l9-hn-name", "https://news.ycombinator.com/item?id=420002", "Hacker News"},
		{"cap-l9-bitly", "https://bit.ly/harbor-short", "bit.ly"},
		{"cap-l9-archive", "https://archive.org/details/harbor-copy", "archive.org"},
		{"cap-l9-choir", "https://choir.news/stories/harbor", "choir.news"},
		{"cap-l9-choir-sub", "https://staging.choir.news/stories/harbor", "staging.choir.news"},
		{"cap-l9-autopaper", "https://autopaper.news/stories/harbor", "autopaper.news"},
		{"cap-l9-jina-choir", "https://r.jina.ai/https://choir.news/stories/harbor", ""},
	}
	for i, np := range nonPublishers {
		res, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
			CaptureID:            np.id,
			URL:                  np.url,
			Title:                "Harbor reopens discussion " + np.id,
			Summary:              "Link to harbor reopening",
			OriginPublisher:      np.pub,
			ArrivedAt:            t0.Add(time.Duration(i+1) * time.Minute),
			Mentions:             []string{"ent:harbor_law9"},
			AttachOutcomeEventID: first.AttachedEvent,
		})
		if err != nil {
			t.Fatalf("IngestCapture %s: %v", np.id, err)
		}
		if res.Source.OriginPublisher != "" {
			t.Fatalf("B2 violation: %s promoted %q to OriginPublisher=%q", np.id, np.url, res.Source.OriginPublisher)
		}
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	corrob := worldmachine.UnderlyingOutlets(snap, first.AttachedEvent)
	if corrob.Corroborated(2) {
		t.Fatalf("Law L9 bypass: non-publishers/Choir host produced Corroborated(2): %+v", corrob)
	}
	if len(corrob.Outlets) != 1 || corrob.Outlets[0] != "reuters.com" {
		t.Fatalf("expected UnderlyingOutlets=[reuters.com], got %v", corrob.Outlets)
	}
}

func TestWM4UTF8SafeTruncationAndCompressionHorizonIsolation(t *testing.T) {
	ctx := context.Background()
	wm := newMemoryWM(t)
	t0 := baseTime()

	// 1. UTF-8 rune-safe truncation in EvaluateCaptureCompressionAgainstRaw & IngestCapture metadata/summary.
	// Construct a multi-byte UTF-8 string (~600 bytes of 3-byte € runes) so byte 400 and byte 280 fall mid-rune.
	euroText := strings.Repeat("€", 200) + " maritime shipping harbor"
	res, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-utf8-1",
		URL:             "https://reuters.com/utf8-test",
		Title:           strings.Repeat("é", 150) + " Harbor",
		Summary:         strings.Repeat("中", 150) + " maritime shipping",
		OriginPublisher: "reuters.com",
		ArrivedAt:       t0,
		Mentions:        []string{"ent:harbor_utf8"},
	})
	if err != nil {
		t.Fatalf("IngestCapture utf8: %v", err)
	}
	if !utf8.ValidString(res.Source.Metadata["title"]) {
		t.Fatalf("metadata title split a UTF-8 rune")
	}
	if !utf8.ValidString(res.ReadEvent.Payload.Claim.Summary) {
		t.Fatalf("compression summary split a UTF-8 rune")
	}
	score, notes := worldmachine.EvaluateCaptureCompressionAgainstRaw(res.ReadEvent.Payload.Claim.Summary, res.Source.Mentions, euroText)
	if !utf8.ValidString(notes) || score < 0 || score > 1 {
		t.Fatalf("EvaluateCaptureCompressionAgainstRaw invalid output: score=%v notes=%q", score, notes)
	}

	// 2. N4: CaptureReadEventID is NOT settled as a world forecast, NOT matched by MatchSource,
	// and NOT conflated in DeskCalibrationSummary.
	readEvID := worldmachine.CaptureReadEventID("cap-utf8-1")
	if _, err := wm.SettleAtHorizon(ctx, readEvID, t0.Add(48*time.Hour)); !errors.Is(err, worldmachine.ErrInvalidInput) {
		t.Fatalf("expected SettleAtHorizon to refuse capture compression event, got %v", err)
	}
	// A later capture mentioning the same entity must NOT match CaptureReadEventID via MatchSource.
	later, err := worldmachine.IngestCapture(ctx, wm, worldmachine.CaptureIngestInput{
		CaptureID:       "cap-utf8-2",
		URL:             "https://apnews.com/utf8-followup",
		Title:           "Harbor followup",
		Summary:         "Followup on harbor_utf8",
		OriginPublisher: "apnews.com",
		ArrivedAt:       t0.Add(time.Hour),
		Mentions:        []string{"ent:harbor_utf8"},
	})
	if err != nil {
		t.Fatalf("IngestCapture utf8-2: %v", err)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for _, m := range worldmachine.MatchSource(snap, later.Source.ID, "") {
		if m.ForecastEventID == readEvID {
			t.Fatalf("MatchSource matched capture compression commitment %s as a world forecast subscription", readEvID)
		}
	}
	cal := worldmachine.DeskCalibrationSummary(snap, worldmachine.CaptureDeskEntityID)
	if cal.SettledCount != 0 || cal.DiffCount != 0 {
		t.Fatalf("DeskCalibrationSummary conflated capture compression commitments: %+v", cal)
	}
	// Non-capture desks cannot exempt themselves from settlement by forging the compression tag or TargetKind.
	if worldmachine.IsCaptureCompressionEvent(worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			AuthorEntityID: "desk:other",
			TopicTags:      []string{worldmachine.CaptureCompressionTag},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{TargetKind: worldmachine.CaptureCompressionTargetKind},
		},
	}) {
		t.Fatalf("IsCaptureCompressionEvent must require AuthorEntityID == %s", worldmachine.CaptureDeskEntityID)
	}
}

func TestWM4BatchIngestAndScoreLinearPerformance(t *testing.T) {
	ctx := context.Background()
	wm := newMemoryWM(t)
	t0 := baseTime()

	const n = 100
	inputs := make([]worldmachine.CaptureIngestInput, n)
	for i := 0; i < n; i++ {
		inputs[i] = worldmachine.CaptureIngestInput{
			CaptureID:       fmt.Sprintf("cap-perf-%03d", i),
			URL:             fmt.Sprintf("https://reuters.com/perf/%03d", i),
			Title:           fmt.Sprintf("Port corridor report %d on maritime shipping", i),
			Summary:         fmt.Sprintf("Maritime shipping corridor update %d across terminal hubs", i),
			OriginPublisher: "reuters.com",
			ArrivedAt:       t0.Add(time.Duration(i) * time.Second),
			Mentions:        []string{fmt.Sprintf("ent:corridor_%d", i%5), "ent:maritime_hub"},
			TopicTags:       []string{"topic:shipping"},
		}
	}

	start := time.Now()
	results, err := worldmachine.IngestCapturesBatch(ctx, wm, inputs)
	if err != nil {
		t.Fatalf("IngestCapturesBatch: %v", err)
	}
	if len(results) != n {
		t.Fatalf("expected %d results, got %d", n, len(results))
	}

	scoreInputs := make([]worldmachine.TextureCaptureScoreInput, 50)
	for i := 0; i < 50; i++ {
		scoreInputs[i] = worldmachine.TextureCaptureScoreInput{
			ScorerDeskID: "desk:texture",
			CaptureID:    fmt.Sprintf("cap-perf-%03d", i),
			RawText:      fmt.Sprintf("Port corridor report %d on maritime shipping corridor update across terminal hubs and vessels.", i),
			AuditKey:     "perf-batch",
			ScoredAt:     t0.Add(time.Hour),
		}
	}
	scoreEvs, err := worldmachine.RecordTextureCaptureScoresBatch(ctx, wm, scoreInputs)
	if err != nil {
		t.Fatalf("RecordTextureCaptureScoresBatch: %v", err)
	}
	if len(scoreEvs) != 50 {
		t.Fatalf("expected 50 score events, got %d", len(scoreEvs))
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	trust := worldmachine.CaptureCompressionTrust(snap, "desk:texture")
	if trust.CompressedCaptures != n || trust.RawAuditedCaptures != 50 {
		t.Fatalf("unexpected batch trust summary: %+v", trust)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("batch ingest + score + trust took %v (want < 2s)", elapsed)
	}
}
