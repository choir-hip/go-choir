package worldmachine_test

import (
	"context"
	"math"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// K9 Station WM7 failure-list & property tests (written before implementation):
//
//  P1  Capture-trust raw-read floor > 0 property:
//      RecommendedRawReadShare ALWAYS returns a finite value in [0.05, 1.0] for
//      any CaptureCompressionTrustSummary (including extreme/NaN/Inf inputs);
//      ClampRawReadShare(+Inf) == 1.0 and ClampRawReadShare(-Inf/NaN/<=0) == 0.05;
//      SelectRawReadSpotChecks ALWAYS returns >= 1 capture ID for any non-empty
//      candidate slice and any share.
//  P2  Corpus entity bootstrap & SourceTrust head-of-chain deduplication:
//      EnsureCorpusEntity registers corpus:choir (EntityCorpus) idempotently
//      across repeated calls with different timestamps; SourceTrust deduplicates
//      superseded intermediate forecasts to head-of-chain so supersession cannot
//      inflate Samples or bypass MinTrustSamples, and excludes sealed &
//      owner-private forecasts from CorpusReputation.
//  P3  Trust-weighted corpus aggregate forecasts & R94 implicit staking:
//      CorpusAggregateForecast / CorpusAggregateSeries group by target key
//      (entities + target_kind + horizon or explicit forecast_group), take ONLY
//      each author's head-of-chain forecast, exclude sealed/owner-private/capture-
//      compression events, hold NTooSmall authors at neutral weight 1.0 so proven
//      veterans outweigh newcomers, compute StakeAtIssue strictly prior to
//      fc.Envelope.CreatedAt via CorpusReputationAt (zero lookahead, zero storage
//      mutation — Law L5), and yield positive SkillOverUnweighted and SkillOverBase.
//  P4  Options-space CarryExerciseScore ordering invariants across carryWeight in [0, 1]:
//      For both positive (y=1) and negative (y=0) settled outcomes, across all
//      carryWeight in (0, 1], held-to-the-end > held-then-abandoned > wrong-all-along
//      and held-to-the-end > late-entry strictly (and weak >= with held > abandoned
//      at boundary carryWeight == 0.0), continuous and finite in [0, 1].
//  P5  Pure L1/L5 LearnCarryWeight chronological held-out fitting:
//      Falls back to 0.5 (Learned=false) below MinCarryLearnSamples; learns
//      exercise-leaning weight (< 0.5) when late revisions improve accuracy; learns
//      carry-leaning weight (> 0.5) when early conviction beats noisy late flips;
//      breaks flat ties deterministically toward 0.5; skips sealed, owner-private,
//      capture-compression, and self-score-only forecasts cleanly without errors.

func TestWM7CaptureRawReadFloorProperty(t *testing.T) {
	floats := []float64{
		math.NaN(),
		math.Inf(-1),
		math.Inf(1),
		-1e9,
		-1.0,
		-0.001,
		0.0,
		0.01,
		0.049999,
		worldmachine.CaptureRawReadFloor,
		0.25,
		0.5,
		0.85,
		0.99,
		1.0,
		1.0001,
		10.0,
		1e9,
	}

	if got := worldmachine.ClampRawReadShare(math.Inf(1)); got != 1.0 {
		t.Fatalf("ClampRawReadShare(+Inf) = %v, want 1.0", got)
	}
	for _, bad := range []float64{math.NaN(), math.Inf(-1), -10, 0, 0.049} {
		if got := worldmachine.ClampRawReadShare(bad); got != worldmachine.CaptureRawReadFloor {
			t.Fatalf("ClampRawReadShare(%v) = %v, want %v", bad, got, worldmachine.CaptureRawReadFloor)
		}
	}

	auditCounts := []int{-5, 0, 1, 2, 3, 10, 10000}
	for _, audits := range auditCounts {
		for _, nTooSmall := range []bool{true, false} {
			for _, acc := range floats {
				for _, ext := range []float64{math.NaN(), math.Inf(-1), math.Inf(1), -1, 0.0, 0.49, 0.5, 1.0, 2.0} {
					for _, diff := range []float64{math.NaN(), math.Inf(-1), math.Inf(1), -2.0, 0.0, 0.25, 1.0, 5.0} {
						sum := worldmachine.CaptureCompressionTrustSummary{
							AuditCount:        audits,
							MeanExternalScore: ext,
							MeanSelfExtDiff:   diff,
							Trust: worldmachine.TrustEstimate{
								MeanAccuracy: acc,
								NTooSmall:    nTooSmall,
								Samples:      audits,
							},
						}
						share := worldmachine.RecommendedRawReadShare(sum)
						if math.IsNaN(share) || math.IsInf(share, 0) {
							t.Fatalf("RecommendedRawReadShare returned non-finite %v for %+v", share, sum)
						}
						if share < worldmachine.CaptureRawReadFloor || share > 1.0 {
							t.Fatalf("RecommendedRawReadShare = %v out of [%v, 1.0] for %+v",
								share, worldmachine.CaptureRawReadFloor, sum)
						}
					}
				}
			}
		}
	}

	// Infinite overconfidence must clamp UP to 1.0 (not down to floor).
	infOver := worldmachine.RecommendedRawReadShare(worldmachine.CaptureCompressionTrustSummary{
		AuditCount:      10,
		MeanSelfExtDiff: math.Inf(1),
		Trust:           worldmachine.TrustEstimate{MeanAccuracy: 0.9, Samples: 10, NTooSmall: false},
	})
	if infOver != 1.0 {
		t.Fatalf("RecommendedRawReadShare(+Inf overconfidence) = %v, want 1.0", infOver)
	}

	// SelectRawReadSpotChecks ALWAYS returns >= 1 capture for any non-empty candidate slice.
	for _, n := range []int{1, 2, 3, 5, 19, 20, 21, 50} {
		ids := make([]string, 0, n+2)
		for i := 0; i < n; i++ {
			ids = append(ids, "cap-"+strconv.Itoa(i))
		}
		// Include duplicate and blank entries to ensure normalization stays robust.
		ids = append(ids, "cap-0", "  ")
		for _, sh := range floats {
			sel := worldmachine.SelectRawReadSpotChecks(ids, sh, "seed-prop")
			if len(sel) < 1 || len(sel) > n {
				t.Fatalf("SelectRawReadSpotChecks(n=%d, share=%v) returned %d items, want in [1,%d]", n, sh, len(sel), n)
			}
			// Deterministic across repeated calls.
			sel2 := worldmachine.SelectRawReadSpotChecks(ids, sh, "seed-prop")
			if !reflect.DeepEqual(sel, sel2) {
				t.Fatalf("SelectRawReadSpotChecks not deterministic: %v vs %v", sel, sel2)
			}
		}
	}
	if sel := worldmachine.SelectRawReadSpotChecks(nil, 0.25, "seed"); len(sel) != 0 {
		t.Fatalf("expected empty selection for empty candidates, got %v", sel)
	}
}

func TestWM7EnsureCorpusEntityAndSourceTrustHeadOfChainDedup(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()

	ent1, err := worldmachine.EnsureCorpusEntity(ctx, s, t0)
	if err != nil {
		t.Fatalf("EnsureCorpusEntity first: %v", err)
	}
	if ent1.ID != worldmachine.CorpusEntityID || ent1.Kind != worldmachine.EntityCorpus {
		t.Fatalf("unexpected corpus entity: %+v", ent1)
	}
	// Idempotent across later timestamps and creates zero events/work.
	ent2, err := worldmachine.EnsureCorpusEntity(ctx, s, t0.Add(time.Hour))
	if err != nil {
		t.Fatalf("EnsureCorpusEntity second: %v", err)
	}
	if ent2.ID != worldmachine.CorpusEntityID || ent2.Kind != worldmachine.EntityCorpus {
		t.Fatalf("unexpected second corpus entity: %+v", ent2)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Events) != 0 {
		t.Fatalf("Law L6: EnsureCorpusEntity wrote %d events, want 0", len(snap.Events))
	}

	// Supersession inflation guard in SourceTrust:
	// Author supersedes ONE forecast 5 times; all 6 settle met.
	// SourceTrust MUST count only the single head-of-chain forecast (Samples == 1, NTooSmall == true).
	horizon := t0.Add(time.Hour)
	grace := time.Minute
	_ = s.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "ev:sup-hit", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0,
		},
	})
	_ = s.Arrive(ctx, worldmachine.Source{
		ID: "src:sup-hit", ArrivedAt: t0.Add(40 * time.Minute), BodyRef: "cap://sup-hit",
		OriginPublisher: "reuters", Mentions: []string{"ent:sup"},
	})
	_ = s.Attach(ctx, "src:sup-hit", "ev:sup-hit", "desk:capture", t0.Add(41*time.Minute))

	prevID := ""
	var fcIDs []string
	for i := 0; i < 6; i++ {
		id := "fc:sup-chain-" + strconv.Itoa(i)
		fcIDs = append(fcIDs, id)
		if err := s.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id, AuthorEntityID: "desk:inflater", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: t0.Add(time.Duration(i) * time.Minute), Horizon: horizon, GraceBuffer: grace,
				JoinedEntities: []string{"ent:sup"}, SupersedesEventID: prevID,
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: 0.95, Horizon: horizon, GraceBuffer: grace,
			}},
		}); err != nil {
			t.Fatalf("Call(%s): %v", id, err)
		}
		prevID = id
	}
	for _, id := range fcIDs {
		if _, err := s.SettleAtHorizon(ctx, id, horizon.Add(grace+time.Second)); err != nil {
			t.Fatalf("Settle(%s): %v", id, err)
		}
	}

	// Also add an owner-private forecast by the same author; CorpusReputation must exclude it.
	if err := s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:priv-1", AuthorEntityID: "desk:inflater", Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, Horizon: horizon, GraceBuffer: grace,
			JoinedEntities: []string{"ent:sup"}, ProvenanceLabels: []string{"owner_private:doc"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
			Probability: 0.95, Horizon: horizon, GraceBuffer: grace,
		}},
	}); err != nil {
		t.Fatalf("Call priv: %v", err)
	}
	if _, err := s.SettleAtHorizon(ctx, "fc:priv-1", horizon.Add(grace+time.Second)); err != nil {
		t.Fatalf("Settle priv: %v", err)
	}

	snap, _ = s.Snapshot(ctx)
	rep := worldmachine.CorpusReputation(snap, "desk:inflater")
	if rep.Samples != 1 || !rep.NTooSmall {
		t.Fatalf("SourceTrust failed head-of-chain dedup or private exclusion: got Samples=%d NTooSmall=%v (want 1, true)",
			rep.Samples, rep.NTooSmall)
	}
}

func TestWM7CorpusAggregateTrustWeightingAndImplicitStaking(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()

	// Seed track records BEFORE t0+2h so veteran A is highly accurate, veteran B
	// is poorly calibrated, and newcomer C has only 1 sample (NTooSmall -> neutral 1.0).
	for i := 0; i < 4; i++ {
		at := t0.Add(time.Duration(i*10) * time.Minute)
		h := at.Add(5 * time.Minute)
		g := time.Minute
		entID := "ent:hist-" + strconv.Itoa(i)
		// Outcome arrives for even i (met), absent for odd i (lapsed).
		if i%2 == 0 {
			evID := "ev:hist-" + strconv.Itoa(i)
			_ = s.OpenOutcomeEvent(ctx, worldmachine.Event{
				Envelope: worldmachine.EventEnvelope{
					ID: evID, AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
					Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: at,
				},
			})
			_ = s.Arrive(ctx, worldmachine.Source{
				ID: "src:hist-" + strconv.Itoa(i), ArrivedAt: at.Add(2 * time.Minute),
				BodyRef: "cap://hist-" + strconv.Itoa(i), OriginPublisher: "reuters", Mentions: []string{entID},
			})
			_ = s.Attach(ctx, "src:hist-"+strconv.Itoa(i), evID, "desk:capture", at.Add(3*time.Minute))
		}
		pVet := 0.90
		pPoor := 0.10
		if i%2 == 1 {
			pVet = 0.10
			pPoor = 0.90
		}
		for _, spec := range []struct {
			id, author string
			p          float64
		}{
			{"fc:hist:vet:" + strconv.Itoa(i), "desk:veteran", pVet},
			{"fc:hist:poor:" + strconv.Itoa(i), "desk:poor", pPoor},
		} {
			if err := s.Call(ctx, worldmachine.Event{
				Envelope: worldmachine.EventEnvelope{
					ID: spec.id, AuthorEntityID: spec.author, Stroke: worldmachine.StrokeForecast,
					Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
					CreatedAt: at, Horizon: h, GraceBuffer: g, JoinedEntities: []string{entID},
				},
				Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
					Probability: spec.p, Horizon: h, GraceBuffer: g, TargetKind: "news",
				}},
			}); err != nil {
				t.Fatalf("Call %s: %v", spec.id, err)
			}
			if _, err := s.SettleAtHorizon(ctx, spec.id, h.Add(g+time.Second)); err != nil {
				t.Fatalf("Settle %s: %v", spec.id, err)
			}
		}
	}
	// Newcomer C has only 1 settled forecast (Samples=1 < MinTrustSamples=3 -> NTooSmall).
	{
		at := t0
		h := at.Add(5 * time.Minute)
		g := time.Minute
		_ = s.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "fc:hist:new:0", AuthorEntityID: "desk:newcomer", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: at, Horizon: h, GraceBuffer: g, JoinedEntities: []string{"ent:hist-0"},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: 0.99, Horizon: h, GraceBuffer: g, TargetKind: "news",
			}},
		})
		_, _ = s.SettleAtHorizon(ctx, "fc:hist:new:0", h.Add(g+time.Second))
	}

	// Now at tTarget = t0+2h, all three forecast on target ent:live (which resolves met).
	// Veteran A issues 0.40 then supersedes to 0.90 (only head 0.90 must enter!).
	// Poor B predicts 0.15; Newcomer C predicts 0.20.
	// Also add a sealed forecast, an owner-private forecast, and a capture-compression forecast
	// on the same entity to verify all three are excluded cleanly.
	tTarget := t0.Add(2 * time.Hour)
	hTarget := tTarget.Add(time.Hour)
	gTarget := time.Minute

	_ = s.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "ev:live", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: tTarget,
		},
	})
	_ = s.Arrive(ctx, worldmachine.Source{
		ID: "src:live", ArrivedAt: tTarget.Add(30 * time.Minute), BodyRef: "cap://live",
		OriginPublisher: "ap", Mentions: []string{"ent:live"},
	})
	_ = s.Attach(ctx, "src:live", "ev:live", "desk:capture", tTarget.Add(31*time.Minute))

	callTarget := func(id, author, sup string, at time.Time, p float64, tags, prov []string, sealed bool) {
		ev := worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id, AuthorEntityID: author, Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: at, Horizon: hTarget, GraceBuffer: gTarget,
				JoinedEntities: []string{"ent:live"}, SupersedesEventID: sup,
				TopicTags: tags, ProvenanceLabels: prov, Sealed: sealed,
			},
		}
		if sealed {
			ev.Envelope.PayloadDigest = "sha256:sealed-test"
		} else {
			ev.Payload = &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: p, Horizon: hTarget, GraceBuffer: gTarget, TargetKind: "news",
			}}
		}
		if err := s.Call(ctx, ev); err != nil {
			t.Fatalf("Call %s: %v", id, err)
		}
	}

	callTarget("fc:live:vet-1", "desk:veteran", "", tTarget, 0.40, []string{"forecast_group:rate-cut"}, nil, false)
	callTarget("fc:live:vet-2", "desk:veteran", "fc:live:vet-1", tTarget.Add(5*time.Minute), 0.90, []string{"forecast_group:rate-cut"}, nil, false)
	callTarget("fc:live:poor", "desk:poor", "", tTarget.Add(1*time.Minute), 0.15, []string{"forecast_group:rate-cut"}, nil, false)
	callTarget("fc:live:new", "desk:newcomer", "", tTarget.Add(2*time.Minute), 0.20, []string{"forecast_group:rate-cut"}, nil, false)
	callTarget("fc:live:sealed", "desk:sealed", "", tTarget.Add(3*time.Minute), 0.0, []string{"forecast_group:rate-cut"}, nil, true)
	callTarget("fc:live:priv", "desk:priv", "", tTarget.Add(3*time.Minute), 0.0, []string{"forecast_group:rate-cut"}, []string{"owner_private:doc"}, false)
	// Capture compression event must be excluded.
	_ = s.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "wm:capture:read:cap-excl", AuthorEntityID: worldmachine.CaptureDeskEntityID,
			Stroke: worldmachine.StrokeForecast, Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: tTarget, Horizon: hTarget, GraceBuffer: gTarget,
			JoinedEntities: []string{"ent:live"}, TopicTags: []string{worldmachine.CaptureCompressionTag, "forecast_group:rate-cut"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
			Probability: 0.0, Horizon: hTarget, GraceBuffer: gTarget, TargetKind: worldmachine.CaptureCompressionTargetKind,
		}},
	})

	snapBeforeSettle, _ := s.Snapshot(ctx)
	aggOpen := worldmachine.CorpusAggregateForecast(snapBeforeSettle, worldmachine.CorpusAggregateQuery{
		ForecastGroup: "rate-cut",
	}, tTarget.Add(10*time.Minute))

	if aggOpen.ContributorCount != 3 {
		t.Fatalf("ContributorCount = %d, want 3 (veteran head, poor, newcomer); got %+v", aggOpen.ContributorCount, aggOpen.Contributors)
	}
	byAuthor := map[string]worldmachine.CorpusForecastContributor{}
	for _, c := range aggOpen.Contributors {
		byAuthor[c.AuthorEntityID] = c
	}
	if byAuthor["desk:veteran"].ForecastID != "fc:live:vet-2" || byAuthor["desk:veteran"].ChainLength != 2 {
		t.Fatalf("veteran did not resolve to head-of-chain: %+v", byAuthor["desk:veteran"])
	}
	if byAuthor["desk:newcomer"].Weight != 1.0 || !byAuthor["desk:newcomer"].NTooSmall {
		t.Fatalf("newcomer NTooSmall must be held at neutral weight 1.0, got %+v", byAuthor["desk:newcomer"])
	}
	if !(byAuthor["desk:veteran"].Weight > byAuthor["desk:newcomer"].Weight && byAuthor["desk:newcomer"].Weight > byAuthor["desk:poor"].Weight) {
		t.Fatalf("expected weight ordering veteran > newcomer(1.0) > poor, got vet=%.4f new=%.4f poor=%.4f",
			byAuthor["desk:veteran"].Weight, byAuthor["desk:newcomer"].Weight, byAuthor["desk:poor"].Weight)
	}
	if !(aggOpen.WeightedProbability > aggOpen.UnweightedProbability) {
		t.Fatalf("expected trust-weighted prob (%.4f) > unweighted prob (%.4f)",
			aggOpen.WeightedProbability, aggOpen.UnweightedProbability)
	}

	// Capture StakeAtIssue BEFORE settling fc:live:* and BEFORE any post-issue scores arrive.
	vetStakeBefore := byAuthor["desk:veteran"].StakeAtIssue
	if vetStakeBefore <= 1.0 {
		t.Fatalf("expected veteran StakeAtIssue > 1.0 from prior track record, got %.4f", vetStakeBefore)
	}
	newStakeBefore := byAuthor["desk:newcomer"].StakeAtIssue
	if newStakeBefore != 1.0 {
		t.Fatalf("expected newcomer StakeAtIssue == 1.0 (NTooSmall), got %.4f", newStakeBefore)
	}

	// Now settle all live forecasts AND add extra post-issue external scores on desk:veteran.
	// R94 causal check: StakeAtIssue for fc:live:vet-2 MUST NOT change retroactively!
	settleAt := hTarget.Add(gTarget + time.Second)
	for _, id := range []string{"fc:live:vet-1", "fc:live:vet-2", "fc:live:poor", "fc:live:new"} {
		if _, err := s.SettleAtHorizon(ctx, id, settleAt); err != nil {
			t.Fatalf("Settle(%s): %v", id, err)
		}
	}
	for i := 0; i < 5; i++ {
		_ = s.RecordScore(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "sc:post:" + strconv.Itoa(i), AuthorEntityID: "desk:peer-" + strconv.Itoa(i),
				Stroke: worldmachine.StrokeTrust, Tense: worldmachine.TensePast,
				BackingKind: worldmachine.BackingEvents, CreatedAt: settleAt.Add(time.Duration(i+1) * time.Minute),
			},
			Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
				ForecastEventID: "fc:live:vet-2", Direction: worldmachine.ScoreCrossDesk,
				ScorerEntityID: "desk:peer-" + strconv.Itoa(i), SubjectEntityID: "desk:veteran", Value: 0.05,
			}},
		})
	}

	snapAfter, _ := s.Snapshot(ctx)
	aggSettled := worldmachine.CorpusAggregateForecast(snapAfter, worldmachine.CorpusAggregateQuery{
		ForecastGroup: "rate-cut",
	}, settleAt.Add(time.Hour))
	if !aggSettled.Settled || aggSettled.Outcome == nil || *aggSettled.Outcome != 1.0 {
		t.Fatalf("expected settled met group, got %+v", aggSettled)
	}
	for _, c := range aggSettled.Contributors {
		if c.AuthorEntityID == "desk:veteran" {
			if math.Abs(c.StakeAtIssue-vetStakeBefore) > 1e-12 {
				t.Fatalf("R94 lookahead violation: veteran StakeAtIssue changed retroactively from %.6f to %.6f after post-issue scores",
					vetStakeBefore, c.StakeAtIssue)
			}
		}
	}

	// Verify CorpusAggregateSeries computes top-level Brier skill cleanly and deterministically.
	series1 := worldmachine.CorpusAggregateSeries(snapAfter, settleAt.Add(time.Hour))
	series2 := worldmachine.CorpusAggregateSeries(snapAfter, settleAt.Add(time.Hour))
	if !reflect.DeepEqual(series1, series2) {
		t.Fatalf("CorpusAggregateSeries not deterministic")
	}
	if series1.SettledGroups != 5 || series1.TotalGroups != 5 {
		t.Fatalf("unexpected group counts: %+v", series1)
	}
	if series1.SkillOverUnweighted <= 0 {
		t.Fatalf("expected positive SkillOverUnweighted, got %.6f (corpus=%.6f unweighted=%.6f)",
			series1.SkillOverUnweighted, series1.CorpusBrier, series1.UnweightedBrier)
	}
	if series1.SkillOverBase <= 0 {
		t.Fatalf("expected positive SkillOverBase, got %.6f (corpus=%.6f base=%.6f)",
			series1.SkillOverBase, series1.CorpusBrier, series1.BaseRateBrier)
	}
}

func TestWM7CarryExerciseOrderingPropertyAcrossEntireRange(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()
	horizon := t0.Add(100 * time.Minute)
	grace := time.Minute

	// Positive outcome (y = 1) on ent:pos; negative outcome (y = 0) on ent:neg (no witness).
	_ = s.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "ev:pos", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: t0,
		},
	})
	_ = s.Arrive(ctx, worldmachine.Source{
		ID: "src:pos", ArrivedAt: t0.Add(90 * time.Minute), BodyRef: "cap://pos",
		OriginPublisher: "reuters", Mentions: []string{"ent:pos"},
	})
	_ = s.Attach(ctx, "src:pos", "ev:pos", "desk:capture", t0.Add(91*time.Minute))

	call := func(id, author, ent, sup string, at time.Time, p float64) {
		if err := s.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id, AuthorEntityID: author, Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: at, Horizon: horizon, GraceBuffer: grace,
				JoinedEntities: []string{ent}, SupersedesEventID: sup,
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: p, Horizon: horizon, GraceBuffer: grace,
			}},
		}); err != nil {
			t.Fatalf("Call(%s): %v", id, err)
		}
	}

	// Positive outcome (y=1): good=0.90, bad=0.20.
	call("fc:p:held", "desk:pa", "ent:pos", "", t0, 0.90)
	call("fc:p:late", "desk:pb", "ent:pos", "", t0.Add(80*time.Minute), 0.90)
	call("fc:p:ab1", "desk:pc", "ent:pos", "", t0, 0.90)
	call("fc:p:ab2", "desk:pc", "ent:pos", "fc:p:ab1", t0.Add(80*time.Minute), 0.20)
	call("fc:p:low", "desk:pd", "ent:pos", "", t0, 0.20)

	// Negative outcome (y=0): symmetric good=0.10, bad=0.80.
	call("fc:n:held", "desk:na", "ent:neg", "", t0, 0.10)
	call("fc:n:late", "desk:nb", "ent:neg", "", t0.Add(80*time.Minute), 0.10)
	call("fc:n:ab1", "desk:nc", "ent:neg", "", t0, 0.10)
	call("fc:n:ab2", "desk:nc", "ent:neg", "fc:n:ab1", t0.Add(80*time.Minute), 0.80)
	call("fc:n:high", "desk:nd", "ent:neg", "", t0, 0.80)

	for _, id := range []string{
		"fc:p:held", "fc:p:late", "fc:p:ab1", "fc:p:ab2", "fc:p:low",
		"fc:n:held", "fc:n:late", "fc:n:ab1", "fc:n:ab2", "fc:n:high",
	} {
		if _, err := s.SettleAtHorizon(ctx, id, horizon.Add(grace+time.Second)); err != nil {
			t.Fatalf("Settle(%s): %v", id, err)
		}
	}

	snap, _ := s.Snapshot(ctx)

	// Sweep ALL 101 grid points carryWeight in [0.00, 1.00].
	for step := 0; step <= 100; step++ {
		w := float64(step) / 100.0

		pHeld, err := worldmachine.CarryExerciseScore(snap, "fc:p:held", t0, w)
		if err != nil {
			t.Fatalf("w=%.2f pHeld: %v", w, err)
		}
		pLate, _ := worldmachine.CarryExerciseScore(snap, "fc:p:late", t0, w)
		pAband, _ := worldmachine.CarryExerciseScore(snap, "fc:p:ab2", t0, w)
		pLow, _ := worldmachine.CarryExerciseScore(snap, "fc:p:low", t0, w)

		nHeld, err := worldmachine.CarryExerciseScore(snap, "fc:n:held", t0, w)
		if err != nil {
			t.Fatalf("w=%.2f nHeld: %v", w, err)
		}
		nLate, _ := worldmachine.CarryExerciseScore(snap, "fc:n:late", t0, w)
		nAband, _ := worldmachine.CarryExerciseScore(snap, "fc:n:ab2", t0, w)
		nHigh, _ := worldmachine.CarryExerciseScore(snap, "fc:n:high", t0, w)

		for _, r := range []worldmachine.CarryExerciseResult{pHeld, pLate, pAband, pLow, nHeld, nLate, nAband, nHigh} {
			if math.IsNaN(r.Combined) || math.IsInf(r.Combined, 0) || r.Combined < 0 || r.Combined > 1 {
				t.Fatalf("w=%.2f invalid score %+v", w, r)
			}
		}

		// Symmetry between positive and negative outcomes.
		if math.Abs(pHeld.Combined-nHeld.Combined) > 1e-12 ||
			math.Abs(pLate.Combined-nLate.Combined) > 1e-12 ||
			math.Abs(pAband.Combined-nAband.Combined) > 1e-12 ||
			math.Abs(pLow.Combined-nHigh.Combined) > 1e-12 {
			t.Fatalf("w=%.2f broken y=1/y=0 symmetry", w)
		}

		if step == 0 {
			// Boundary carryWeight == 0.0 (pure exercise): held == late > abandoned == wrong.
			if !(pHeld.Combined == pLate.Combined && pHeld.Combined > pAband.Combined && pAband.Combined == pLow.Combined) {
				t.Fatalf("w=0.00 boundary ordering failed: held=%.6f late=%.6f aband=%.6f low=%.6f",
					pHeld.Combined, pLate.Combined, pAband.Combined, pLow.Combined)
			}
		} else {
			// For ALL carryWeight in (0, 1]: strict held > abandoned > wrong AND strict held > late!
			if !(pHeld.Combined > pAband.Combined && pAband.Combined > pLow.Combined) {
				t.Fatalf("w=%.2f strict held>abandoned>low violated: held=%.6f aband=%.6f low=%.6f",
					w, pHeld.Combined, pAband.Combined, pLow.Combined)
			}
			if !(pHeld.Combined > pLate.Combined) {
				t.Fatalf("w=%.2f strict held>late violated: held=%.6f late=%.6f",
					w, pHeld.Combined, pLate.Combined)
			}
			if !(nHeld.Combined > nAband.Combined && nAband.Combined > nHigh.Combined && nHeld.Combined > nLate.Combined) {
				t.Fatalf("w=%.2f negative outcome strict ordering violated: held=%.6f late=%.6f aband=%.6f high=%.6f",
					w, nHeld.Combined, nLate.Combined, nAband.Combined, nHigh.Combined)
			}
		}
	}
}

func TestWM7LearnCarryWeightRegimesAndExclusions(t *testing.T) {
	ctx := context.Background()
	t0 := baseTime()

	// Helper to build a scenario of N settled two-step superseding chains.
	buildRegime := func(t *testing.T, n int, pStartMet, pEndMet, pStartLapse, pEndLapse float64) *worldmachine.Snapshot {
		t.Helper()
		s := newMemoryWM(t)
		for i := 0; i < n; i++ {
			start := t0.Add(time.Duration(i*3) * time.Hour)
			revAt := start.Add(80 * time.Minute)
			horizon := start.Add(100 * time.Minute)
			grace := time.Minute
			entID := "ent:learn-" + strconv.Itoa(i)
			isMet := i%2 == 0
			if isMet {
				evID := "ev:learn-" + strconv.Itoa(i)
				_ = s.OpenOutcomeEvent(ctx, worldmachine.Event{
					Envelope: worldmachine.EventEnvelope{
						ID: evID, AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
						Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: start,
					},
				})
				_ = s.Arrive(ctx, worldmachine.Source{
					ID: "src:learn-" + strconv.Itoa(i), ArrivedAt: start.Add(90 * time.Minute),
					BodyRef: "cap://learn-" + strconv.Itoa(i), OriginPublisher: "reuters", Mentions: []string{entID},
				})
				_ = s.Attach(ctx, "src:learn-"+strconv.Itoa(i), evID, "desk:capture", start.Add(91*time.Minute))
			}
			p1, p2 := pStartLapse, pEndLapse
			if isMet {
				p1, p2 = pStartMet, pEndMet
			}
			id1 := "fc:l:" + strconv.Itoa(i) + ":1"
			id2 := "fc:l:" + strconv.Itoa(i) + ":2"
			_ = s.Call(ctx, worldmachine.Event{
				Envelope: worldmachine.EventEnvelope{
					ID: id1, AuthorEntityID: "desk:analyst", Stroke: worldmachine.StrokeForecast,
					Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
					CreatedAt: start, Horizon: horizon, GraceBuffer: grace, JoinedEntities: []string{entID},
				},
				Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
					Probability: p1, Horizon: horizon, GraceBuffer: grace, TargetKind: "news",
				}},
			})
			_ = s.Call(ctx, worldmachine.Event{
				Envelope: worldmachine.EventEnvelope{
					ID: id2, AuthorEntityID: "desk:analyst", Stroke: worldmachine.StrokeForecast,
					Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
					CreatedAt: revAt, Horizon: horizon, GraceBuffer: grace,
					JoinedEntities: []string{entID}, SupersedesEventID: id1,
				},
				Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
					Probability: p2, Horizon: horizon, GraceBuffer: grace, TargetKind: "news",
				}},
			})
			_, _ = s.SettleAtHorizon(ctx, id1, horizon.Add(grace+time.Second))
			_, _ = s.SettleAtHorizon(ctx, id2, horizon.Add(grace+time.Second))
		}
		// Inject sealed, owner-private, and capture-compression events to prove
		// LearnCarryWeight skips them cleanly without errors.
		hEx := t0.Add(time.Hour)
		_ = s.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "fc:sealed", AuthorEntityID: "desk:analyst", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: t0, Horizon: hEx, GraceBuffer: time.Minute,
				JoinedEntities: []string{"ent:sealed"}, Sealed: true, PayloadDigest: "sha256:x",
			},
		})
		_, _ = s.SettleAtHorizon(ctx, "fc:sealed", hEx.Add(2*time.Minute))
		_ = s.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "fc:private", AuthorEntityID: "desk:analyst", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: t0, Horizon: hEx, GraceBuffer: time.Minute,
				JoinedEntities: []string{"ent:private"}, ProvenanceLabels: []string{"owner_private:doc"},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: 0.99, Horizon: hEx, GraceBuffer: time.Minute,
			}},
		})
		_, _ = s.SettleAtHorizon(ctx, "fc:private", hEx.Add(2*time.Minute))
		_ = s.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: "wm:capture:read:c1", AuthorEntityID: worldmachine.CaptureDeskEntityID,
				Stroke: worldmachine.StrokeForecast, Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: t0, Horizon: hEx, GraceBuffer: time.Minute,
				JoinedEntities: []string{"ent:cap"}, TopicTags: []string{worldmachine.CaptureCompressionTag},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: 0.8, Horizon: hEx, GraceBuffer: time.Minute, TargetKind: worldmachine.CaptureCompressionTargetKind,
			}},
		})
		_, _ = s.SettleAtHorizon(ctx, "wm:capture:read:c1", hEx.Add(2*time.Minute))

		snap, err := s.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}

	farFuture := t0.Add(100 * time.Hour)

	// 1. Fewer than MinCarryLearnSamples -> default 0.5, Learned == false.
	snapFew := buildRegime(t, worldmachine.MinCarryLearnSamples-1, 0.5, 0.9, 0.5, 0.1)
	resFew := worldmachine.LearnCarryWeight(snapFew, farFuture)
	if resFew.Learned || resFew.CarryWeight != worldmachine.DefaultCarryWeight || resFew.SampleCount != worldmachine.MinCarryLearnSamples-1 {
		t.Fatalf("expected fallback default 0.5 (Learned=false, samples=%d), got %+v", worldmachine.MinCarryLearnSamples-1, resFew)
	}

	// 2. Informative late revisions (starts uncertain 0.5, revises accurately to 0.90/0.10) -> exercise-heavy (< 0.5).
	snapExercise := buildRegime(t, 8, 0.50, 0.90, 0.50, 0.10)
	resEx := worldmachine.LearnCarryWeight(snapExercise, farFuture)
	if !resEx.Learned || resEx.CarryWeight >= 0.5 || resEx.HeldOutLoss > resEx.DefaultLoss {
		t.Fatalf("expected exercise-leaning learned weight < 0.5, got %+v", resEx)
	}

	// 3. Noisy late overreactions (starts accurate 0.90/0.10, abandons late to 0.25/0.75) -> carry-heavy (> 0.5).
	snapCarry := buildRegime(t, 8, 0.90, 0.25, 0.10, 0.75)
	resCarry := worldmachine.LearnCarryWeight(snapCarry, farFuture)
	if !resCarry.Learned || resCarry.CarryWeight <= 0.5 || resCarry.HeldOutLoss > resCarry.DefaultLoss {
		t.Fatalf("expected carry-leaning learned weight > 0.5, got %+v", resCarry)
	}

	// 4. Flat / unrevised chains (start == end) -> deterministic tie-break toward 0.5.
	snapFlat := buildRegime(t, 8, 0.80, 0.80, 0.20, 0.20)
	resFlat := worldmachine.LearnCarryWeight(snapFlat, farFuture)
	if !resFlat.Learned || resFlat.CarryWeight != 0.5 {
		t.Fatalf("expected deterministic tie-break to 0.5 on flat chains, got %+v", resFlat)
	}

	// 5. Reproducibility (pure L1/L5 offline replay equivalence).
	resCarry2 := worldmachine.LearnCarryWeight(snapCarry, farFuture)
	if !reflect.DeepEqual(resCarry, resCarry2) {
		t.Fatalf("LearnCarryWeight not deterministic: %+v vs %+v", resCarry, resCarry2)
	}
}

// Seat 2 blocking regression: settled forecast groups MUST weight strictly by
// issue-time causal reputation (zero outcome lookahead). Two authors X and Y
// with identical prior settled history (3 forecasts at p=0.5) forecast opposite
// outcomes (0.9 vs 0.1) in group G. After G settles as met:
//   - WeightedProbability == 0.5
//   - WeightedBrier == UnweightedBrier
//   - CorpusAggregateSeries.SkillOverUnweighted == 0.0 (within 1e-9)
// Meanwhile, on a subsequent active (unsettled) group G2, X outweighs Y.
func TestWM7SettledCorpusAggregateZeroOutcomeLookahead(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()

	// 3 identical prior settled forecasts at p=0.5 for both X and Y.
	for i := 0; i < 3; i++ {
		at := t0.Add(time.Duration(i*15) * time.Minute)
		h := at.Add(5 * time.Minute)
		g := time.Minute
		entID := "ent:prior-" + strconv.Itoa(i)
		if i%2 == 0 {
			evID := "ev:prior-" + strconv.Itoa(i)
			_ = s.OpenOutcomeEvent(ctx, worldmachine.Event{
				Envelope: worldmachine.EventEnvelope{
					ID: evID, AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
					Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: at,
				},
			})
			_ = s.Arrive(ctx, worldmachine.Source{
				ID: "src:prior-" + strconv.Itoa(i), ArrivedAt: at.Add(2 * time.Minute),
				BodyRef: "cap://prior-" + strconv.Itoa(i), OriginPublisher: "reuters", Mentions: []string{entID},
			})
			_ = s.Attach(ctx, "src:prior-"+strconv.Itoa(i), evID, "desk:capture", at.Add(3*time.Minute))
		}
		for _, author := range []string{"desk:x", "desk:y"} {
			id := "fc:prior:" + author + ":" + strconv.Itoa(i)
			if err := s.Call(ctx, worldmachine.Event{
				Envelope: worldmachine.EventEnvelope{
					ID: id, AuthorEntityID: author, Stroke: worldmachine.StrokeForecast,
					Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
					CreatedAt: at, Horizon: h, GraceBuffer: g, JoinedEntities: []string{entID},
				},
				Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
					Probability: 0.5, Horizon: h, GraceBuffer: g, TargetKind: "news",
				}},
			}); err != nil {
				t.Fatalf("Call %s: %v", id, err)
			}
			if _, err := s.SettleAtHorizon(ctx, id, h.Add(g+time.Second)); err != nil {
				t.Fatalf("Settle %s: %v", id, err)
			}
		}
	}

	// Group G: X predicts 0.9, Y predicts 0.1; G settles as met (y=1.0).
	tG := t0.Add(2 * time.Hour)
	hG := tG.Add(30 * time.Minute)
	gG := time.Minute
	_ = s.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "ev:group-g", AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: tG,
		},
	})
	_ = s.Arrive(ctx, worldmachine.Source{
		ID: "src:group-g", ArrivedAt: tG.Add(15 * time.Minute),
		BodyRef: "cap://group-g", OriginPublisher: "ap", Mentions: []string{"ent:group-g"},
	})
	_ = s.Attach(ctx, "src:group-g", "ev:group-g", "desk:capture", tG.Add(16*time.Minute))

	for _, spec := range []struct {
		id, author string
		p          float64
	}{
		{"fc:g:x", "desk:x", 0.9},
		{"fc:g:y", "desk:y", 0.1},
	} {
		if err := s.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: spec.id, AuthorEntityID: spec.author, Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: tG, Horizon: hG, GraceBuffer: gG,
				JoinedEntities: []string{"ent:group-g"}, TopicTags: []string{"forecast_group:G"},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: spec.p, Horizon: hG, GraceBuffer: gG, TargetKind: "news",
			}},
		}); err != nil {
			t.Fatalf("Call %s: %v", spec.id, err)
		}
	}
	settleG := hG.Add(gG + time.Second)
	if _, err := s.SettleAtHorizon(ctx, "fc:g:x", settleG); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleAtHorizon(ctx, "fc:g:y", settleG); err != nil {
		t.Fatal(err)
	}

	// Verify zero outcome lookahead on settled group G and across CorpusAggregateSeries.
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := settleG.Add(time.Hour)
	aggG := worldmachine.CorpusAggregateForecast(snap, worldmachine.CorpusAggregateQuery{ForecastGroup: "G"}, now)
	if !aggG.Settled || aggG.WeightedBrier == nil || aggG.UnweightedBrier == nil {
		t.Fatalf("expected settled group G with Brier scores, got %+v", aggG)
	}
	if math.Abs(aggG.WeightedProbability-0.5) > 1e-9 {
		t.Fatalf("outcome lookahead detected: WeightedProbability = %.12f, want 0.5", aggG.WeightedProbability)
	}
	if math.Abs(*aggG.WeightedBrier-*aggG.UnweightedBrier) > 1e-9 {
		t.Fatalf("outcome lookahead detected: WeightedBrier=%.12f != UnweightedBrier=%.12f",
			*aggG.WeightedBrier, *aggG.UnweightedBrier)
	}

	series := worldmachine.CorpusAggregateSeries(snap, now)
	if math.Abs(series.SkillOverUnweighted) > 1e-9 {
		t.Fatalf("outcome lookahead detected: SkillOverUnweighted = %.12f, want 0.0", series.SkillOverUnweighted)
	}

	// Active (unsettled) group G2 created after G settles uses live as-of-now
	// reputation, where X (right on G) now outweighs Y (wrong on G).
	tG2 := settleG.Add(10 * time.Minute)
	hG2 := tG2.Add(time.Hour)
	for _, spec := range []struct {
		id, author string
		p          float64
	}{
		{"fc:g2:x", "desk:x", 0.9},
		{"fc:g2:y", "desk:y", 0.1},
	} {
		if err := s.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: spec.id, AuthorEntityID: spec.author, Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: tG2, Horizon: hG2, GraceBuffer: gG,
				JoinedEntities: []string{"ent:group-g2"}, TopicTags: []string{"forecast_group:G2"},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: spec.p, Horizon: hG2, GraceBuffer: gG, TargetKind: "news",
			}},
		}); err != nil {
			t.Fatalf("Call %s: %v", spec.id, err)
		}
	}
	snap2, _ := s.Snapshot(ctx)
	aggG2 := worldmachine.CorpusAggregateForecast(snap2, worldmachine.CorpusAggregateQuery{ForecastGroup: "G2"}, tG2.Add(time.Minute))
	if aggG2.Settled || aggG2.WeightedProbability <= 0.5 {
		t.Fatalf("expected unsettled group G2 to weight proven winner X > Y (prob > 0.5), got %+v", aggG2)
	}
}

// N2 equivalence & scale test: verifies the linear chronological causal
// reputation sweep matches direct CorpusReputationAt bit-for-bit (< 1e-12)
// AND handles 1,000 settled groups well under 1 second.
func TestWM7LinearCausalSweepEquivalenceAndScale(t *testing.T) {
	t0 := baseTime()

	// Part A: Exact numerical equivalence with direct CorpusReputationAt across
	// multiple authors, supersessions, duplicate external scores, and owner-private events.
	snapEq := &worldmachine.Snapshot{
		Entities:      map[string]worldmachine.Entity{},
		Sources:       map[string]worldmachine.Source{},
		Events:        map[string]worldmachine.Event{},
		Backings:      map[string]worldmachine.Backing{},
		Citations:     map[string]worldmachine.Citation{},
		Supersessions: map[string]string{},
		Settlements:   map[string]worldmachine.HorizonSettlement{},
	}
	authors := []string{"desk:alpha", "desk:beta", "desk:gamma"}
	for g := 0; g < 12; g++ {
		created := t0.Add(time.Duration(g*2) * time.Hour)
		horizon := created.Add(30 * time.Minute)
		settledAt := horizon.Add(2 * time.Minute)
		verdict := worldmachine.VerdictLapsed
		if g%2 == 0 {
			verdict = worldmachine.VerdictMet
		}
		for ai, author := range authors {
			id := "fc:eq:" + strconv.Itoa(g) + ":" + strconv.Itoa(ai)
			p := 0.2 + 0.3*float64(ai)
			if g%2 == 0 {
				p = 0.8 - 0.3*float64(ai)
			}
			snapEq.Events[id] = worldmachine.Event{
				Envelope: worldmachine.EventEnvelope{
					ID: id, AuthorEntityID: author, Stroke: worldmachine.StrokeForecast,
					Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
					CreatedAt: created.Add(time.Duration(ai) * time.Minute), Horizon: horizon,
					JoinedEntities: []string{"ent:eq-" + strconv.Itoa(g)},
				},
				Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
					Probability: p, Horizon: horizon, TargetKind: "news",
				}},
			}
			snapEq.Settlements[id] = worldmachine.HorizonSettlement{
				ForecastEventID: id, Horizon: horizon, SettledAt: settledAt, Verdict: verdict,
			}
			// Add an external cross-desk score (and a later superseding duplicate score on g%3==0).
			scorer := authors[(ai+1)%len(authors)]
			scID := "sc:eq:" + strconv.Itoa(g) + ":" + strconv.Itoa(ai)
			snapEq.Events[scID] = worldmachine.Event{
				Envelope: worldmachine.EventEnvelope{
					ID: scID, AuthorEntityID: scorer, Stroke: worldmachine.StrokeTrust,
					Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingEvents,
					CreatedAt: settledAt.Add(time.Minute),
				},
				Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
					ForecastEventID: id, Direction: worldmachine.ScoreCrossDesk,
					ScorerEntityID: scorer, SubjectEntityID: author, Value: 0.4 + 0.2*float64(ai),
				}},
			}
			if g%3 == 0 {
				scID2 := scID + ":v2"
				snapEq.Events[scID2] = worldmachine.Event{
					Envelope: worldmachine.EventEnvelope{
						ID: scID2, AuthorEntityID: scorer, Stroke: worldmachine.StrokeTrust,
						Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingEvents,
						CreatedAt: settledAt.Add(3 * time.Minute),
					},
					Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
						ForecastEventID: id, Direction: worldmachine.ScoreCrossDesk,
						ScorerEntityID: scorer, SubjectEntityID: author, Value: 0.9 - 0.2*float64(ai),
					}},
				}
			}
		}
	}

	nowEq := t0.Add(48 * time.Hour)
	seriesEq := worldmachine.CorpusAggregateSeries(snapEq, nowEq)
	if seriesEq.SettledGroups != 12 {
		t.Fatalf("SettledGroups = %d, want 12", seriesEq.SettledGroups)
	}
	for _, grp := range seriesEq.Groups {
		for _, c := range grp.Contributors {
			direct := worldmachine.CorpusReputationAt(snapEq, c.AuthorEntityID, c.CreatedAt)
			wantWeight := 1.0
			if !direct.NTooSmall && direct.Samples >= worldmachine.MinTrustSamples {
				wantWeight = direct.Score
			}
			if c.TrustSamples != direct.Samples || c.NTooSmall != direct.NTooSmall ||
				math.Abs(c.TrustScore-direct.Score) > 1e-12 ||
				math.Abs(c.StakeAtIssue-wantWeight) > 1e-12 ||
				math.Abs(c.Weight-wantWeight) > 1e-12 {
				t.Fatalf("linear sweep mismatch for %s at %v: got %+v vs direct %+v",
					c.AuthorEntityID, c.CreatedAt, c, direct)
			}
		}
	}

	// Part B: 1,000 settled groups scale test (must complete well under 1s).
	const numGroups = 1000
	snapBig := &worldmachine.Snapshot{
		Entities:      map[string]worldmachine.Entity{},
		Sources:       map[string]worldmachine.Source{},
		Events:        make(map[string]worldmachine.Event, numGroups*2),
		Backings:      map[string]worldmachine.Backing{},
		Citations:     map[string]worldmachine.Citation{},
		Supersessions: map[string]string{},
		Settlements:   make(map[string]worldmachine.HorizonSettlement, numGroups*2),
	}
	for g := 0; g < numGroups; g++ {
		created := t0.Add(time.Duration(g*2) * time.Hour)
		horizon := created.Add(30 * time.Minute)
		settledAt := horizon.Add(time.Minute)
		verdict := worldmachine.VerdictLapsed
		if g%2 == 0 {
			verdict = worldmachine.VerdictMet
		}
		for _, spec := range []struct {
			suffix, author string
			p              float64
		}{
			{"a", "desk:good", map[bool]float64{true: 0.85, false: 0.15}[g%2 == 0]},
			{"b", "desk:weak", map[bool]float64{true: 0.30, false: 0.70}[g%2 == 0]},
		} {
			id := "fc:big:" + strconv.Itoa(g) + ":" + spec.suffix
			snapBig.Events[id] = worldmachine.Event{
				Envelope: worldmachine.EventEnvelope{
					ID: id, AuthorEntityID: spec.author, Stroke: worldmachine.StrokeForecast,
					Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
					CreatedAt: created, Horizon: horizon,
					JoinedEntities: []string{"ent:big-" + strconv.Itoa(g)},
				},
				Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
					Probability: spec.p, Horizon: horizon, TargetKind: "news",
				}},
			}
			snapBig.Settlements[id] = worldmachine.HorizonSettlement{
				ForecastEventID: id, Horizon: horizon, SettledAt: settledAt, Verdict: verdict,
			}
		}
	}

	nowBig := t0.Add(time.Duration(numGroups*3) * time.Hour)
	startTime := time.Now()
	bigSeries := worldmachine.CorpusAggregateSeries(snapBig, nowBig)
	bigCarry := worldmachine.LearnCarryWeight(snapBig, nowBig)
	elapsed := time.Since(startTime)
	if bigSeries.SettledGroups != numGroups || !bigCarry.Learned || bigCarry.GroupCount != numGroups {
		t.Fatalf("unexpected 1000-group outputs: series=%d carry=%+v", bigSeries.SettledGroups, bigCarry)
	}
	if elapsed > time.Second {
		t.Fatalf("1000-group CorpusAggregateSeries + LearnCarryWeight took %v, want < 1s", elapsed)
	}
}

// N1 + N8 test: verifies HeldOutLoss is genuinely out-of-sample (a mid-stream
// regime shift produces HeldOutLoss > DefaultLoss rather than cheating in-sample),
// and zero SettledAt is never treated as prior.
func TestWM7LearnCarryWeightOutOfSampleRegimeShiftAndZeroSettledAt(t *testing.T) {
	t0 := baseTime()
	snap := &worldmachine.Snapshot{
		Entities:      map[string]worldmachine.Entity{},
		Sources:       map[string]worldmachine.Source{},
		Events:        map[string]worldmachine.Event{},
		Backings:      map[string]worldmachine.Backing{},
		Citations:     map[string]worldmachine.Citation{},
		Supersessions: map[string]string{},
		Settlements:   map[string]worldmachine.HorizonSettlement{},
	}

	// First 4 groups: mild exercise-superior (0.50 -> 0.70 on met, 0.30 on lapse).
	// Final 2 groups: abruptly flip to strong carry-superior (0.95/0.05 -> 0.05/0.95).
	// An in-sample grid search could NEVER report HeldOutLoss > DefaultLoss
	// (since 0.5 is on the grid), whereas genuine out-of-sample prequential
	// HeldOutLoss pays for predicting the abrupt flip using prior-trained w_t.
	for i := 0; i < 6; i++ {
		start := t0.Add(time.Duration(i*3) * time.Hour)
		revAt := start.Add(80 * time.Minute)
		horizon := start.Add(100 * time.Minute)
		settledAt := horizon.Add(time.Minute)
		isMet := i%2 == 0
		verdict := worldmachine.VerdictLapsed
		if isMet {
			verdict = worldmachine.VerdictMet
		}
		var p1, p2 float64
		if i < 4 {
			p1 = 0.50
			if isMet {
				p2 = 0.70
			} else {
				p2 = 0.30
			}
		} else {
			if isMet {
				p1, p2 = 0.95, 0.05
			} else {
				p1, p2 = 0.05, 0.95
			}
		}
		id1 := "fc:flip:" + strconv.Itoa(i) + ":1"
		id2 := "fc:flip:" + strconv.Itoa(i) + ":2"
		snap.Events[id1] = worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id1, AuthorEntityID: "desk:flip", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: start, Horizon: horizon, JoinedEntities: []string{"ent:flip-" + strconv.Itoa(i)},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: p1, Horizon: horizon, TargetKind: "news",
			}},
		}
		snap.Events[id2] = worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id2, AuthorEntityID: "desk:flip", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: revAt, Horizon: horizon, JoinedEntities: []string{"ent:flip-" + strconv.Itoa(i)},
				SupersedesEventID: id1,
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: p2, Horizon: horizon, TargetKind: "news",
			}},
		}
		snap.Supersessions[id1] = id2
		snap.Settlements[id1] = worldmachine.HorizonSettlement{
			ForecastEventID: id1, Horizon: horizon, SettledAt: settledAt, Verdict: verdict, Superseded: true,
		}
		snap.Settlements[id2] = worldmachine.HorizonSettlement{
			ForecastEventID: id2, Horizon: horizon, SettledAt: settledAt, Verdict: verdict,
		}
	}

	res := worldmachine.LearnCarryWeight(snap, t0.Add(100*time.Hour))
	if !res.Learned {
		t.Fatalf("expected Learned=true, got %+v", res)
	}
	// On a regime flip, genuine out-of-sample prequential HeldOutLoss exceeds DefaultLoss (0.5).
	if !(res.HeldOutLoss > res.DefaultLoss) {
		t.Fatalf("expected out-of-sample prequential HeldOutLoss (%.6f) > DefaultLoss (%.6f) under abrupt regime flip",
			res.HeldOutLoss, res.DefaultLoss)
	}

	// N8: A settlement with zero SettledAt MUST NOT be treated as prior to later groups.
	snapZero := &worldmachine.Snapshot{
		Entities:      map[string]worldmachine.Entity{},
		Sources:       map[string]worldmachine.Source{},
		Events:        map[string]worldmachine.Event{},
		Backings:      map[string]worldmachine.Backing{},
		Citations:     map[string]worldmachine.Citation{},
		Supersessions: map[string]string{},
		Settlements:   map[string]worldmachine.HorizonSettlement{},
	}
	for i := 0; i < 6; i++ {
		start := t0.Add(time.Duration(i*3) * time.Hour)
		revAt := start.Add(80 * time.Minute)
		horizon := start.Add(100 * time.Minute)
		id1 := "fc:z:" + strconv.Itoa(i) + ":1"
		id2 := "fc:z:" + strconv.Itoa(i) + ":2"
		snapZero.Events[id1] = worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id1, AuthorEntityID: "desk:z", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: start, Horizon: horizon, JoinedEntities: []string{"ent:z-" + strconv.Itoa(i)},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: 0.50, Horizon: horizon, TargetKind: "news",
			}},
		}
		snapZero.Events[id2] = worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id2, AuthorEntityID: "desk:z", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: revAt, Horizon: horizon, JoinedEntities: []string{"ent:z-" + strconv.Itoa(i)},
				SupersedesEventID: id1,
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: 0.90, Horizon: horizon, TargetKind: "news",
			}},
		}
		snapZero.Supersessions[id1] = id2
		snapZero.Settlements[id2] = worldmachine.HorizonSettlement{
			ForecastEventID: id2, Horizon: horizon, SettledAt: time.Time{}, Verdict: worldmachine.VerdictMet,
		}
	}
	// With zero SettledAt and now.IsZero(), zero-timestamp settlements are never treated as prior,
	// so prequential held-out selection stays at default 0.5 (HeldOutLoss == DefaultLoss).
	resZero := worldmachine.LearnCarryWeight(snapZero, time.Time{})
	if math.Abs(resZero.HeldOutLoss-resZero.DefaultLoss) > 1e-12 {
		t.Fatalf("N8 violation: zero SettledAt was treated as prior (HeldOutLoss=%.6f != DefaultLoss=%.6f)",
			resZero.HeldOutLoss, resZero.DefaultLoss)
	}
}

// N5 test: CaptureCompressionTrust for CorpusEntityID MUST exclude owner-private
// capture events and owner-private audits from AuditCount, CompressedCaptures,
// RawAuditedCaptures, MeanExternalScore, and RawReadAuditRatio.
func TestWM7CaptureCompressionTrustExcludesOwnerPrivateAudits(t *testing.T) {
	ctx := context.Background()
	s := newMemoryWM(t)
	t0 := baseTime()

	if _, err := worldmachine.IngestCapture(ctx, s, worldmachine.CaptureIngestInput{
		CaptureID:        "cap-pub-n5",
		URL:              "https://reuters.com/world/pub-n5",
		Title:            "Public grid update",
		Summary:          "Public grid update confirms regional substation maintenance",
		OriginPublisher:  "reuters.com",
		ArrivedAt:        t0,
		ProvenanceLabels: []string{worldmachine.WorldUntrustedLabel},
	}); err != nil {
		t.Fatalf("IngestCapture public: %v", err)
	}
	if _, err := worldmachine.IngestCapture(ctx, s, worldmachine.CaptureIngestInput{
		CaptureID:        "cap-priv-n5",
		URL:              "https://private.internal/doc",
		Title:            "Secret memo",
		Summary:          "Private memo",
		ArrivedAt:        t0.Add(time.Minute),
		OwnerPrivate:     true,
		ProvenanceLabels: []string{worldmachine.OwnerPrivateCaptureLabel},
	}); err != nil {
		t.Fatalf("IngestCapture private: %v", err)
	}

	pubScore := 0.90
	if _, err := worldmachine.RecordTextureCaptureScore(ctx, s, worldmachine.TextureCaptureScoreInput{
		ScorerDeskID: "desk:texture:story-pub",
		CaptureID:    "cap-pub-n5",
		RawText:      "Public grid update confirms regional substation maintenance across the coast.",
		Score:        &pubScore,
		AuditKey:     "pub-n5",
		ScoredAt:     t0.Add(2 * time.Minute),
	}); err != nil {
		t.Fatalf("RecordTextureCaptureScore public: %v", err)
	}
	privScore := 0.10
	if _, err := worldmachine.RecordTextureCaptureScore(ctx, s, worldmachine.TextureCaptureScoreInput{
		ScorerDeskID: "desk:texture:story-priv",
		CaptureID:    "cap-priv-n5",
		RawText:      "Private text",
		Score:        &privScore,
		AuditKey:     "priv-n5",
		ScoredAt:     t0.Add(3 * time.Minute),
		OwnerPrivate: true,
	}); err != nil {
		t.Fatalf("RecordTextureCaptureScore private: %v", err)
	}

	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sum := worldmachine.CaptureCompressionTrust(snap, worldmachine.CorpusEntityID)
	if sum.CompressedCaptures != 1 || sum.RawAuditedCaptures != 1 || sum.AuditCount != 1 {
		t.Fatalf("N5 violation: owner-private capture/audit leaked into Corpus CaptureCompressionTrust: %+v", sum)
	}
	if math.Abs(sum.MeanExternalScore-0.90) > 1e-9 || math.Abs(sum.RawReadAuditRatio-1.0) > 1e-9 {
		t.Fatalf("N5 violation: private score polluted MeanExternalScore/RawReadAuditRatio: %+v", sum)
	}
}
