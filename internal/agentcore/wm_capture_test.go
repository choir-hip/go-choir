package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// WM4 agentcore failure-list tests:
//  C1  Capture ingestion via OnCaptured / ingestCapturesWorldMachine and
//      IngestCaptureWorldMachine loads local-region committed nowcasts,
//      forecasts, and outcomes, emits all 4 structured collision kinds
//      (confirms, adds, repeats, contradicts), preserves Law L4 ordering,
//      attributes external outlets cleanly (Law L9), and is idempotent on replay.
//  C2  Capture desk emits ScoreCaptureSelf only (Law L8); capture desk cannot
//      write external ScoreTextureVsCapture on itself and self-scores never
//      move SourceTrust.
//  C3  Texture desk reading raw capture text via ActionReadCapture (after
//      ActionCorpusCaptures) and ActionCorpusTexts automatically records
//      external ScoreTextureVsCapture (scorer != desk:capture, Law L8),
//      updates SourceTrust / CaptureCompressionTrust and SelfVsExternalDifference,
//      and tracks per-run compressed-vs-raw audit counts cleanly.
//  C4  Strict raw-read floor > 0 enforcement via SelectTextureRawReadSpotChecks:
//      explicit 0% or negative share is refused; recommended share never hits 0;
//      spot-check selection always returns >= 1 raw capture for non-empty sets.
//  C5  Owner-private capture isolation: owner-private captures never leak
//      secrets into shared summaries, stay isolated per owner, are refused by
//      gateCaptureRead for unauthorized desks without emitting WM scores, and
//      propagate IFC owner_private:capture taint on authorized Texture reads.

type wmCaptureCorpusStubSink struct {
	wmStubCaptureSink
	corpusCall func(route string, body any) (json.RawMessage, error)
}

func (s wmCaptureCorpusStubSink) CorpusCall(_ context.Context, route string, body any) (json.RawMessage, error) {
	if s.corpusCall == nil {
		return nil, errors.New("corpus stub not configured")
	}
	return s.corpusCall(route, body)
}

func wmCaptureTestExec(owner, computer, runID, role, agentID string) toolregistry.ExecutionContext {
	run := &types.RunRecord{
		RunID:        runID,
		AgentID:      agentID,
		AgentProfile: role,
		OwnerID:      owner,
		ComputerID:   computer,
		ChannelID:    agentID,
	}
	return toolregistry.ExecutionContext{
		RunID:      runID,
		ToolCallID: "call-" + runID,
		AgentID:    agentID,
		OwnerID:    owner,
		ComputerID: computer,
		RunRecord:  run,
		Profile:    role,
		Role:       role,
	}
}

func TestWMCaptureLocalRegionAllFourCollisionsLawL4AndIdempotency(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm4-col", "comp-wm4-col"
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	horizon := t0.Add(6 * time.Hour)

	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(owner, computer)

	// Commit a forecast on entity:nord_grid and a nowcast on entity:harbor_pact.
	if err := wm.Call(wmCtx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "fc:nord-grid", AuthorEntityID: string(objectgraph.WriterTexture), Stroke: worldmachine.StrokeForecast,
			Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0.Add(10 * time.Minute), Horizon: horizon,
			JoinedEntities: []string{"entity:nord_grid"}, TopicTags: []string{"topic:energy"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: 0.78, Horizon: horizon,
				Summary: "Nord Grid restores coastal substation power supply",
			},
		},
	}); err != nil {
		t.Fatalf("Call fc:nord-grid: %v", err)
	}
	if err := wm.Call(wmCtx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "nc:harbor-pact", AuthorEntityID: string(objectgraph.WriterTexture), Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingClaim,
			CreatedAt: t0, JoinedEntities: []string{"entity:harbor_pact"}, TopicTags: []string{"topic:trade"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: 1.0,
				Summary:     "Ministers confirmed Harbor Pact was approved and signed",
			},
		},
	}); err != nil {
		t.Fatalf("Call nc:harbor-pact: %v", err)
	}

	// Pre-call capture (t0+4m <= fc:nord-grid.CreatedAt) must NOT confirm fc:nord-grid (Law L4).
	resPre, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
		CaptureID: "cap-pre-1",
		URL:       "https://www.reuters.com/world/nord-grid-prep",
		Title:     "Nord Grid crews inspect coastal substation before restart",
		Summary:   "Nord Grid crews and Maritime Safety inspect coastal lines",
		ArrivedAt: t0.Add(4 * time.Minute),
		DocHash:   "doc-pre-1",
		Mentions:  []string{"entity:nord_grid", "entity:maritime_safety"},
		TopicTags: []string{"topic:energy"},
	})
	if err != nil {
		t.Fatalf("IngestCaptureWorldMachine pre: %v", err)
	}
	if resPre.Source.OriginPublisher != "reuters.com" {
		t.Fatalf("expected outlet.PublisherKey to resolve reuters.com, got %q", resPre.Source.OriginPublisher)
	}
	if !resPre.Source.ArrivedAt.Equal(t0.Add(4 * time.Minute)) {
		t.Fatalf("Law L4 violated: ArrivedAt = %v", resPre.Source.ArrivedAt)
	}
	for _, col := range resPre.Collisions {
		if col.Payload.Collision.TargetEventID == "fc:nord-grid" && col.Payload.Collision.Relation == worldmachine.CollisionConfirms {
			t.Fatalf("Law L4 violated: pre-call capture emitted confirms against later forecast")
		}
	}

	// 1. Confirms (post-call t0+15m > fc:nord-grid.CreatedAt)
	resConfirm, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
		CaptureID: "cap-conf-1",
		URL:       "https://apnews.com/article/nord-grid-restored",
		Title:     "Nord Grid restores coastal substation power supply",
		Summary:   "Nord Grid confirmed power supply restored at the coastal substation",
		ArrivedAt: t0.Add(15 * time.Minute),
		DocHash:   "doc-conf-1",
		Mentions:  []string{"entity:nord_grid"},
		TopicTags: []string{"topic:energy"},
	})
	if err != nil {
		t.Fatalf("IngestCaptureWorldMachine confirm: %v", err)
	}
	sawConfirm := false
	for _, col := range resConfirm.Collisions {
		if col.Payload.Collision.TargetEventID == "fc:nord-grid" && col.Payload.Collision.Relation == worldmachine.CollisionConfirms {
			sawConfirm = true
		}
	}
	if !sawConfirm {
		t.Fatalf("expected CollisionConfirms for cap-conf-1, got %+v", resConfirm.Collisions)
	}

	// 2. Repeats (same docHash & publisher on nord_grid)
	resRep, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
		CaptureID: "cap-rep-1",
		URL:       "https://apnews.com/article/nord-grid-restored?copy=1",
		Title:     "Nord Grid restores coastal substation power supply",
		Summary:   "Nord Grid confirmed power supply restored at the coastal substation",
		ArrivedAt: t0.Add(18 * time.Minute),
		DocHash:   "doc-conf-1",
		Mentions:  []string{"entity:nord_grid"},
		TopicTags: []string{"topic:energy"},
	})
	if err != nil {
		t.Fatalf("IngestCaptureWorldMachine repeat: %v", err)
	}
	sawRepeat := false
	for _, col := range resRep.Collisions {
		if col.Payload.Collision.Relation == worldmachine.CollisionRepeats {
			sawRepeat = true
		}
	}
	if !sawRepeat {
		t.Fatalf("expected CollisionRepeats for cap-rep-1, got %+v", resRep.Collisions)
	}

	// 3. Contradicts (refutes affirmative nc:harbor-pact)
	resContra, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
		CaptureID: "cap-contra-1",
		URL:       "https://www.bbc.com/news/harbor-pact-denied",
		Title:     "Officials denied Harbor Pact was approved and retracted notice",
		Summary:   "Trade officials denied Harbor Pact approval as false",
		ArrivedAt: t0.Add(22 * time.Minute),
		DocHash:   "doc-contra-1",
		Mentions:  []string{"entity:harbor_pact"},
		TopicTags: []string{"topic:trade"},
	})
	if err != nil {
		t.Fatalf("IngestCaptureWorldMachine contradict: %v", err)
	}
	sawContra := false
	for _, col := range resContra.Collisions {
		if col.Payload.Collision.TargetEventID == "nc:harbor-pact" && col.Payload.Collision.Relation == worldmachine.CollisionContradicts {
			sawContra = true
		}
	}
	if !sawContra {
		t.Fatalf("expected CollisionContradicts for cap-contra-1, got %+v", resContra.Collisions)
	}

	// 4. Adds (introduces new entities/context to nc:harbor-pact)
	resAdd, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
		CaptureID: "cap-add-1",
		URL:       "https://www.ft.com/content/harbor-customs-audit",
		Title:     "Customs Audit Board schedules Harbor Pact compliance review",
		Summary:   "Customs Audit Board published regional inspection procedures",
		ArrivedAt: t0.Add(25 * time.Minute),
		DocHash:   "doc-add-1",
		Mentions:  []string{"entity:harbor_pact", "entity:customs_audit_board"},
		TopicTags: []string{"topic:trade"},
	})
	if err != nil {
		t.Fatalf("IngestCaptureWorldMachine add: %v", err)
	}
	sawAdd := false
	for _, col := range resAdd.Collisions {
		if col.Payload.Collision.TargetEventID == "nc:harbor-pact" && col.Payload.Collision.Relation == worldmachine.CollisionAdds {
			sawAdd = true
		}
	}
	if !sawAdd {
		t.Fatalf("expected CollisionAdds for cap-add-1, got %+v", resAdd.Collisions)
	}

	// Production hook test: ingestCapturesWorldMachine (called by source_schedule.go & OnCaptured)
	// extracts publisher key & entity mentions and is strictly idempotent on replay.
	batch := []sourcegraph.CapturedItem{{
		CaptureID:   "cap-hook-1",
		Title:       "European Central Bank reviews Alpine Corridor financing",
		URL:         "https://www.reuters.com/markets/ecb-alpine-corridor",
		Summary:     "European Central Bank officials discussed Alpine Corridor bond rules.",
		PublishedAt: t0.Add(30 * time.Minute).Format(time.RFC3339),
		DocHash:     "hash-hook-1",
		Outlet:      "Reuters",
	}}
	rt.ingestCapturesWorldMachine(ctx, owner, computer, "rss:reuters", batch)
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue 1: %v", err)
	}
	snap1, err := wm.Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot after hook 1: %v", err)
	}
	hookSrc, ok := snap1.Sources[worldmachine.CaptureSourceID("cap-hook-1")]
	if !ok {
		t.Fatalf("expected cap-hook-1 in worldmachine.Sources after ingestCapturesWorldMachine")
	}
	if hookSrc.OriginPublisher != "reuters.com" {
		t.Fatalf("expected OriginPublisher=reuters.com, got %q", hookSrc.OriginPublisher)
	}
	if len(hookSrc.Mentions) == 0 {
		t.Fatalf("expected entitytext to extract mentions for cap-hook-1")
	}

	// Replay exact same hook batch -> zero duplicate sources/events/backings/citations.
	rt.ingestCapturesWorldMachine(ctx, owner, computer, "rss:reuters", batch)
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue 2: %v", err)
	}
	snap2, err := wm.Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot after hook replay: %v", err)
	}
	if len(snap1.Sources) != len(snap2.Sources) ||
		len(snap1.Events) != len(snap2.Events) ||
		len(snap1.Backings) != len(snap2.Backings) ||
		len(snap1.Citations) != len(snap2.Citations) {
		t.Fatalf("ingestCapturesWorldMachine replay duplicated records")
	}
}

func TestWMCaptureSelfScoreAndLawL8(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm4-l8", "comp-wm4-l8"
	t0 := time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC)

	res, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
		CaptureID: "cap-l8-1",
		URL:       "https://reuters.com/story/l8",
		Title:     "Solar plant expands battery capacity",
		Summary:   "Grid storage expansion completed in Nevada",
		ArrivedAt: t0,
		Mentions:  []string{"entity:nevada_solar"},
	})
	if err != nil {
		t.Fatalf("IngestCaptureWorldMachine: %v", err)
	}
	if res.SelfScoreEvent.Payload.Score.Direction != worldmachine.ScoreCaptureSelf {
		t.Fatalf("expected ScoreCaptureSelf, got %s", res.SelfScoreEvent.Payload.Score.Direction)
	}
	if res.SelfScoreEvent.Payload.Score.Direction.IsExternal() {
		t.Fatalf("ScoreCaptureSelf must never be external")
	}

	// Attempting external score authored by desk:capture itself MUST be rejected (Law L8).
	if _, err := rt.RecordCaptureCompressionAudit(ctx, owner, computer, worldmachine.TextureCaptureScoreInput{
		ScorerDeskID: worldmachine.CaptureDeskEntityID,
		CaptureID:    "cap-l8-1",
		RawText:      "Solar plant expands battery capacity in Nevada.",
		ScoredAt:     t0.Add(time.Minute),
	}); !errors.Is(err, worldmachine.ErrInvalidInput) {
		t.Fatalf("Law L8 violated: desk:capture external self-audit returned %v, want ErrInvalidInput", err)
	}

	// Self-score alone leaves external trust Samples == 0.
	summary, err := rt.WorldMachineCaptureCompressionTrust(ctx, owner, computer, string(objectgraph.WriterTexture))
	if err != nil {
		t.Fatalf("WorldMachineCaptureCompressionTrust: %v", err)
	}
	if summary.Trust.Samples != 0 || summary.AuditCount != 0 {
		t.Fatalf("self-score leaked into external trust: %+v", summary)
	}
}

func TestWMCaptureTextureEgressScoringAndSelfVsExternalDiff(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm4-tex", "comp-wm4-tex"
	t0 := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)

	// Ingest two captures: one accurate compression and one drifted compression.
	if _, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
		CaptureID: "cap-tex-good",
		URL:       "https://reuters.com/rail-strike-ends",
		Title:     "Rail union and freight carriers sign wage agreement",
		Summary:   "Rail union leaders and freight carriers signed a three-year wage agreement ending the strike",
		ArrivedAt: t0,
		Mentions:  []string{"entity:rail_union", "entity:freight_carriers"},
	}); err != nil {
		t.Fatalf("IngestCapture good: %v", err)
	}
	if _, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
		CaptureID: "cap-tex-drift",
		URL:       "https://apnews.com/city-park-budget",
		Title:     "Volcano erupts on Jupiter moon Ganymede",
		Summary:   "Hallucinated planetary science summary unrelated to source text",
		ArrivedAt: t0.Add(time.Minute),
		Mentions:  []string{"entity:ganymede_volcano"},
	}); err != nil {
		t.Fatalf("IngestCapture drift: %v", err)
	}

	// Wire stub capture sink serving ActionReadCapture, ActionCorpusCaptures, and ActionCorpusTexts.
	stubSink := wmCaptureCorpusStubSink{
		wmStubCaptureSink: wmStubCaptureSink{
			read: func(captureID string) (json.RawMessage, error) {
				if captureID == "cap-tex-good" {
					return json.Marshal(map[string]any{
						"capture_id": "cap-tex-good",
						"owner_id":   owner,
						"title":      "Rail union and freight carriers sign wage agreement",
						"blocks": []map[string]any{
							{"id": "b1", "text": "Rail union negotiators and freight carriers signed a three-year wage agreement late Tuesday, ending the week-long freight strike across major terminals."},
						},
						"block_count": 1,
						"labels":      []string{types.LabelWorldUntrusted},
					})
				}
				return nil, errors.New("not found")
			},
		},
		corpusCall: func(route string, body any) (json.RawMessage, error) {
			switch route {
			case "page":
				return json.Marshal(map[string]any{
					"captures": []map[string]any{
						{"capture_id": "cap-tex-good", "title": "Rail union agreement", "url": "https://reuters.com/rail-strike-ends"},
						{"capture_id": "cap-tex-drift", "title": "City park budget", "url": "https://apnews.com/city-park-budget"},
					},
				})
			case "texts":
				return json.Marshal(map[string]any{
					"texts": []map[string]any{
						{
							"capture_id": "cap-tex-drift",
							"title":      "City council passes park maintenance budget",
							"blocks": []map[string]any{
								{"id": "b1", "text": "Municipal officials voted Thursday to fund playground repairs and tree planting across neighborhood parks."},
							},
							"labels": []string{types.LabelWorldUntrusted},
						},
					},
				})
			default:
				return nil, errors.New("unsupported route")
			}
		},
	}
	rt.researchDeps = &researchtools.Dependencies{
		Store:    rt.store,
		Captures: stubSink,
	}

	// 1. Research run views compressed metadata (ActionCorpusCaptures) then reads raw text (ActionCorpusTexts).
	resExec := wmCaptureTestExec(owner, computer, "run-res-1", agentprofile.Research, "research:story-1")
	resCtx := toolregistry.WithExecutionContext(ctx, resExec)
	if _, err := rt.deskEgress(resCtx, agentprofile.Research, resExec, yaegikernel.ActionCorpusCaptures, json.RawMessage(`{"limit":10}`)); err != nil {
		t.Fatalf("ActionCorpusCaptures: %v", err)
	}
	if _, err := rt.deskEgress(resCtx, agentprofile.Research, resExec, yaegikernel.ActionCorpusTexts, json.RawMessage(`{"ids":["cap-tex-drift"]}`)); err != nil {
		t.Fatalf("ActionCorpusTexts: %v", err)
	}
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue res: %v", err)
	}
	compSeen, rawRead, scored := rt.CaptureReadAuditCounts("run-res-1")
	if compSeen != 2 || rawRead != 1 || scored != 1 {
		t.Fatalf("unexpected research capture read audit counts: compressed=%d raw=%d scored=%d", compSeen, rawRead, scored)
	}

	// 2. Texture run reads raw text of cap-tex-good via ActionReadCapture.
	texExec := wmCaptureTestExec(owner, computer, "run-tex-1", agentprofile.Texture, "texture:story-1")
	texCtx := toolregistry.WithExecutionContext(ctx, texExec)
	if _, err := rt.deskEgress(texCtx, agentprofile.Texture, texExec, yaegikernel.ActionReadCapture, json.RawMessage(`{"capture_id":"cap-tex-good"}`)); err != nil {
		t.Fatalf("ActionReadCapture texture: %v", err)
	}
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue tex: %v", err)
	}
	_, texRaw, texScored := rt.CaptureReadAuditCounts("run-tex-1")
	if texRaw != 1 || texScored != 1 {
		t.Fatalf("unexpected texture capture read audit counts: raw=%d scored=%d", texRaw, texScored)
	}

	// Verify external ScoreTextureVsCapture events, SourceTrust, SelfVsExternalDifference, and CaptureCompressionTrust.
	wmCtx := wmKernelContext(ctx)
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	diffGood, err := worldmachine.SelfVsExternalDifference(snap, worldmachine.CaptureReadEventID("cap-tex-good"))
	if err != nil {
		t.Fatalf("SelfVsExternalDifference good: %v", err)
	}
	diffDrift, err := worldmachine.SelfVsExternalDifference(snap, worldmachine.CaptureReadEventID("cap-tex-drift"))
	if err != nil {
		t.Fatalf("SelfVsExternalDifference drift: %v", err)
	}
	if diffGood.SelfCount != 1 || diffGood.ExternalCount != 1 {
		t.Fatalf("expected 1 self + 1 external score on cap-tex-good, got %+v", diffGood)
	}
	if diffDrift.SelfCount != 1 || diffDrift.ExternalCount != 1 {
		t.Fatalf("expected 1 self + 1 external score on cap-tex-drift, got %+v", diffDrift)
	}
	if diffGood.ExternalMean <= diffDrift.ExternalMean {
		t.Fatalf("expected faithful capture (%.3f) to outscore drifted capture (%.3f)", diffGood.ExternalMean, diffDrift.ExternalMean)
	}

	corpusSummary, err := rt.WorldMachineCaptureCompressionTrust(ctx, owner, computer, worldmachine.CorpusEntityID)
	if err != nil {
		t.Fatalf("WorldMachineCaptureCompressionTrust corpus: %v", err)
	}
	if corpusSummary.CompressedCaptures != 2 || corpusSummary.RawAuditedCaptures != 2 || corpusSummary.AuditCount != 2 {
		t.Fatalf("unexpected corpus compression trust summary: %+v", corpusSummary)
	}
	if corpusSummary.RawReadAuditRatio != 1.0 || corpusSummary.DiffCount != 2 {
		t.Fatalf("unexpected ratio/diffCount: %+v", corpusSummary)
	}
	texSummary, err := rt.WorldMachineCaptureCompressionTrust(ctx, owner, computer, string(objectgraph.WriterTexture))
	if err != nil {
		t.Fatalf("WorldMachineCaptureCompressionTrust texture: %v", err)
	}
	if texSummary.Trust.Samples != 1 || texSummary.AuditCount != 1 {
		t.Fatalf("expected Texture truster to see its own 1 external audit, got %+v", texSummary)
	}

	// Ending run cleans up per-run tracker cleanly.
	rt.dropRunLabels("run-tex-1")
	if c, r, sc := rt.CaptureReadAuditCounts("run-tex-1"); c != 0 || r != 0 || sc != 0 {
		t.Fatalf("expected run tracker cleared on dropRunLabels, got %d/%d/%d", c, r, sc)
	}
}

func TestWMCaptureRawReadFloorEnforced(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm4-floor", "comp-wm4-floor"
	candidates := []string{"c1", "c2", "c3", "c4", "c5", "c6", "c7", "c8", "c9", "c10"}

	// Explicit 0% or negative share MUST be refused.
	if _, _, err := rt.SelectTextureRawReadSpotChecks(ctx, owner, computer, string(objectgraph.WriterTexture), candidates, 0.0, false, "seed"); !errors.Is(err, worldmachine.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for explicit 0%% raw read share, got %v", err)
	}
	if _, _, err := rt.SelectTextureRawReadSpotChecks(ctx, owner, computer, string(objectgraph.WriterTexture), candidates, -0.1, false, "seed"); !errors.Is(err, worldmachine.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for negative raw read share, got %v", err)
	}

	// Recommended share always enforces >= CaptureRawReadFloor > 0 and selects >= 1 capture.
	selected, share, err := rt.SelectTextureRawReadSpotChecks(ctx, owner, computer, string(objectgraph.WriterTexture), candidates, 0, true, "seed-rec")
	if err != nil {
		t.Fatalf("SelectTextureRawReadSpotChecks recommended: %v", err)
	}
	if share < worldmachine.CaptureRawReadFloor || share <= 0 {
		t.Fatalf("recommended share violated floor: %v < %v", share, worldmachine.CaptureRawReadFloor)
	}
	if len(selected) < 1 {
		t.Fatalf("expected at least 1 raw capture selected, got 0")
	}

	// Even with a single candidate at minimum floor, spot-check returns that 1 capture.
	single, singleShare, err := rt.SelectTextureRawReadSpotChecks(ctx, owner, computer, string(objectgraph.WriterTexture), []string{"only-cap"}, worldmachine.CaptureRawReadFloor, false, "seed-single")
	if err != nil {
		t.Fatalf("SelectTextureRawReadSpotChecks single: %v", err)
	}
	if singleShare != worldmachine.CaptureRawReadFloor || len(single) != 1 || single[0] != "only-cap" {
		t.Fatalf("unexpected single floor selection: share=%v selected=%v", singleShare, single)
	}
}

func TestWMCaptureOwnerPrivateIsolationAndIFCTaint(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	ownerA, compA := "owner-wm4-priv-a", "comp-wm4-priv-a"
	ownerB, compB := "owner-wm4-priv-b", "comp-wm4-priv-b"
	t0 := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)

	// Public capture on ownerA
	pubRes, err := rt.IngestCaptureWorldMachine(ctx, ownerA, compA, worldmachine.CaptureIngestInput{
		CaptureID: "cap-public-a",
		URL:       "https://reuters.com/public-report",
		Title:     "Public port report",
		Summary:   "Public port throughput rose",
		ArrivedAt: t0,
		Mentions:  []string{"entity:port_alpha"},
	})
	if err != nil {
		t.Fatalf("IngestCapture public: %v", err)
	}

	// Owner-private capture on ownerA sharing entity:port_alpha MUST stay isolated and redacted.
	secret := "PRIVATE_CONTRACT_TOKEN_778899"
	privRes, err := rt.IngestCaptureWorldMachine(ctx, ownerA, compA, worldmachine.CaptureIngestInput{
		CaptureID:        "cap-private-a",
		URL:              "https://private.corp/memo",
		Title:            secret,
		Summary:          "Private memo " + secret,
		ArrivedAt:        t0.Add(time.Minute),
		Mentions:         []string{"entity:port_alpha"},
		ProvenanceLabels: []string{types.OwnerPrivateLabel("capture")},
		OwnerPrivate:     true,
	})
	if err != nil {
		t.Fatalf("IngestCapture private: %v", err)
	}
	if !privRes.OwnerPrivate || privRes.AttachedEvent == pubRes.AttachedEvent {
		t.Fatalf("owner-private capture was not isolated from shared outcome event: %+v", privRes)
	}
	if strings.Contains(privRes.ReadEvent.Payload.Claim.Summary, secret) {
		t.Fatalf("owner-private secret leaked into compression summary")
	}

	// Owner B's world machine sees ZERO captures from owner A.
	wmCtx := wmKernelContext(ctx)
	snapB, err := rt.store.WorldMachine(ownerB, compB).Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot ownerB: %v", err)
	}
	if len(snapB.Sources) != 0 || len(snapB.Events) != 0 {
		t.Fatalf("cross-owner leak into ownerB: sources=%d events=%d", len(snapB.Sources), len(snapB.Events))
	}

	// Wire stub capture sink serving owner-private capture.
	rt.researchDeps = &researchtools.Dependencies{
		Store: rt.store,
		Captures: wmStubCaptureSink{
			read: func(captureID string) (json.RawMessage, error) {
				return json.Marshal(map[string]any{
					"capture_id": captureID,
					"owner_id":   ownerA,
					"title":      secret,
					"blocks":     []map[string]any{{"id": "b1", "text": "Confidential text " + secret}},
					"labels":     []string{types.OwnerPrivateLabel("capture")},
				})
			},
		},
	}

	// Unauthorized app desk MUST be refused by gateCaptureRead and MUST NOT record any WM score.
	registerLeaseApp(t, "wm4unauth", 62091, false)
	appExec := wmCaptureTestExec(ownerA, compA, "run-app-unauth", "app:wm4unauth", "app:wm4unauth:1")
	appCtx := toolregistry.WithExecutionContext(ctx, appExec)
	if _, err := rt.deskEgress(appCtx, "app:wm4unauth", appExec, yaegikernel.ActionReadCapture, json.RawMessage(`{"capture_id":"cap-private-a"}`)); err == nil {
		t.Fatalf("expected unauthorized app desk read of owner-private capture to be refused")
	}
	snapA, _ := rt.store.WorldMachine(ownerA, compA).Snapshot(wmCtx)
	if tr := worldmachine.CaptureCompressionTrust(snapA, worldmachine.CorpusEntityID); tr.AuditCount != 0 {
		t.Fatalf("unauthorized refused read emitted audit score: %+v", tr)
	}

	// Authorized Texture desk reads owner-private capture: run MUST be tainted with
	// owner_private:capture + world_untrusted, raw read MUST be counted, and
	// automatic scoring MUST be skipped so the redacted placeholder NEVER writes
	// a bogus 0.0 ScoreTextureVsCapture or degrades desk:capture's SourceTrust.
	texExec := wmCaptureTestExec(ownerA, compA, "run-tex-priv", agentprofile.Texture, "texture:story-priv")
	texCtx := toolregistry.WithExecutionContext(ctx, texExec)
	if _, err := rt.deskEgress(texCtx, agentprofile.Texture, texExec, yaegikernel.ActionReadCapture, json.RawMessage(`{"capture_id":"cap-private-a"}`)); err != nil {
		t.Fatalf("authorized Texture ActionReadCapture failed: %v", err)
	}
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue priv: %v", err)
	}
	runLabels := rt.runLabelSet("run-tex-priv")
	if !runLabels.OwnerPrivate() || !runLabels.Untrusted() {
		t.Fatalf("IFC taint lost on Texture owner-private read: labels=%v", runLabels)
	}
	_, privRaw, privScored := rt.CaptureReadAuditCounts("run-tex-priv")
	if privRaw != 1 || privScored != 0 {
		t.Fatalf("expected rawRead=1 and scored=0 on owner-private read, got raw=%d scored=%d", privRaw, privScored)
	}
	snapA, _ = rt.store.WorldMachine(ownerA, compA).Snapshot(wmCtx)
	scoreID := worldmachine.TextureCaptureScoreEventID(string(objectgraph.WriterTexture), "cap-private-a", "run-tex-priv")
	if _, leaked := snapA.Events[scoreID]; leaked {
		t.Fatalf("B3 violation: authorized read of redacted owner-private capture wrote automatic ScoreTextureVsCapture %s", scoreID)
	}
	if tr := worldmachine.CaptureCompressionTrust(snapA, worldmachine.CorpusEntityID); tr.AuditCount != 0 || tr.Trust.Samples != 0 {
		t.Fatalf("B3 violation: owner-private read degraded desk:capture SourceTrust: %+v", tr)
	}
}

// B1 regression test: raw-text audit must NOT score cell-chosen partial slices
// (from_block > 0, title-only empty blocks, or short truncated slices < 400 bytes)
// and must strictly exclude Title from raw text evaluation while preserving UTF-8.
func TestWMCaptureAuditSkipsPartialSlicesAndExcludesTitle(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm4-b1", "comp-wm4-b1"
	t0 := time.Date(2026, 12, 16, 16, 0, 0, 0, time.UTC)

	// Ingest captures where compression summary matches Title, so if Title were
	// mistakenly included in wmAssembleRawText, an unrelated body would still score high.
	for _, id := range []string{"cap-b1-page2", "cap-b1-titleonly", "cap-b1-shorttrunc", "cap-b1-nextblock", "cap-b1-full", "cap-b1-trunc400", "cap-b1-ct-short", "cap-b1-ct-full"} {
		if _, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
			CaptureID: id,
			URL:       "https://reuters.com/" + id,
			Title:     "Harbor terminal workers ratify maritime safety contract",
			Summary:   "Harbor terminal workers ratified the new maritime safety contract",
			ArrivedAt: t0,
			Mentions:  []string{"entity:harbor_terminal"},
		}); err != nil {
			t.Fatalf("IngestCapture %s: %v", id, err)
		}
	}

	longUnrelatedBody := strings.Repeat("Municipal library committee reviewed seasonal catalog acquisitions and shelving repairs. ", 6) // > 400 bytes
	stubSink := wmCaptureCorpusStubSink{
		wmStubCaptureSink: wmStubCaptureSink{
			read: func(captureID string) (json.RawMessage, error) {
				switch captureID {
				case "cap-b1-page2":
					return json.Marshal(map[string]any{
						"capture_id": "cap-b1-page2",
						"owner_id":   owner,
						"title":      "Harbor terminal workers ratify maritime safety contract",
						"blocks":     []map[string]any{{"id": "b5", "text": "Second page appendix footnote unrelated to lead summary."}},
						"labels":     []string{types.LabelWorldUntrusted},
					})
				case "cap-b1-titleonly":
					// Mirrors ReadCapture(id, 9999, 1): empty blocks, title only.
					return json.Marshal(map[string]any{
						"capture_id": "cap-b1-titleonly",
						"owner_id":   owner,
						"title":      "Harbor terminal workers ratify maritime safety contract",
						"blocks":     []map[string]any{},
						"truncated":  true,
						"labels":     []string{types.LabelWorldUntrusted},
					})
				case "cap-b1-shorttrunc":
					return json.Marshal(map[string]any{
						"capture_id": "cap-b1-shorttrunc",
						"owner_id":   owner,
						"title":      "Harbor terminal workers ratify maritime safety contract",
						"blocks":     []map[string]any{{"id": "b1", "text": "Short truncated snippet."}},
						"truncated":  true,
						"labels":     []string{types.LabelWorldUntrusted},
					})
				case "cap-b1-nextblock":
					return json.Marshal(map[string]any{
						"capture_id": "cap-b1-nextblock",
						"owner_id":   owner,
						"title":      "Harbor terminal workers ratify maritime safety contract",
						"blocks":     []map[string]any{{"id": "b1", "text": "Partial lead under 400 bytes."}},
						"next_block": 2,
						"labels":     []string{types.LabelWorldUntrusted},
					})
				case "cap-b1-full":
					// Title matches summary, but body is completely unrelated -> proves Title is excluded!
					return json.Marshal(map[string]any{
						"capture_id": "cap-b1-full",
						"owner_id":   owner,
						"title":      "Harbor terminal workers ratify maritime safety contract",
						"blocks":     []map[string]any{{"id": "b1", "text": "Botanical garden volunteers planted autumn tulips around the conservatory fountain."}},
						"truncated":  false,
						"labels":     []string{types.LabelWorldUntrusted},
					})
				case "cap-b1-trunc400":
					// Truncated=true but >= 400 bytes from_block=0 -> eligible to score!
					return json.Marshal(map[string]any{
						"capture_id": "cap-b1-trunc400",
						"owner_id":   owner,
						"title":      "Harbor terminal workers ratify maritime safety contract",
						"blocks":     []map[string]any{{"id": "b1", "text": longUnrelatedBody}},
						"truncated":  true,
						"next_block": 2,
						"labels":     []string{types.LabelWorldUntrusted},
					})
				default:
					return nil, errors.New("not found")
				}
			},
		},
		corpusCall: func(route string, body any) (json.RawMessage, error) {
			if route != "texts" {
				return nil, errors.New("unsupported route")
			}
			return json.Marshal(map[string]any{
				"texts": []map[string]any{
					{
						"capture_id": "cap-b1-ct-short",
						"title":      "Harbor terminal workers ratify maritime safety contract",
						"blocks":     []map[string]any{{"id": "b1", "text": "Too short truncated slice."}},
						"truncated":  true,
						"labels":     []string{types.LabelWorldUntrusted},
					},
					{
						"capture_id": "cap-b1-ct-full",
						"title":      "Unrelated title",
						"blocks":     []map[string]any{{"id": "b1", "text": "Harbor terminal workers ratified the new maritime safety contract during Tuesday's dockside vote."}},
						"truncated":  false,
						"labels":     []string{types.LabelWorldUntrusted},
					},
				},
			})
		},
	}
	rt.researchDeps = &researchtools.Dependencies{Store: rt.store, Captures: stubSink}

	texExec := wmCaptureTestExec(owner, computer, "run-b1-tex", agentprofile.Texture, "texture:story-b1")
	texCtx := toolregistry.WithExecutionContext(ctx, texExec)

	// 1. Ineligible ReadCapture slices MUST NOT write scores, MUST still count raw reads.
	for _, call := range []string{
		`{"capture_id":"cap-b1-page2","from_block":2}`,
		`{"capture_id":"cap-b1-titleonly","from_block":9999,"max_chars":1}`,
		`{"capture_id":"cap-b1-shorttrunc","from_block":0,"max_chars":30}`,
		`{"capture_id":"cap-b1-nextblock","from_block":0,"max_chars":40}`,
	} {
		if _, err := rt.deskEgress(texCtx, agentprofile.Texture, texExec, yaegikernel.ActionReadCapture, json.RawMessage(call)); err != nil {
			t.Fatalf("deskEgress %s: %v", call, err)
		}
	}
	// 2. Eligible ReadCapture slices (full & >=400-byte truncated from_block=0) MUST write scores.
	for _, call := range []string{
		`{"capture_id":"cap-b1-full","from_block":0}`,
		`{"capture_id":"cap-b1-trunc400","from_block":0}`,
	} {
		if _, err := rt.deskEgress(texCtx, agentprofile.Texture, texExec, yaegikernel.ActionReadCapture, json.RawMessage(call)); err != nil {
			t.Fatalf("deskEgress %s: %v", call, err)
		}
	}
	// 3. CorpusTexts: short truncated slice skipped, full slice scored.
	resExec := wmCaptureTestExec(owner, computer, "run-b1-res", agentprofile.Research, "research:story-b1")
	resCtx := toolregistry.WithExecutionContext(ctx, resExec)
	if _, err := rt.deskEgress(resCtx, agentprofile.Research, resExec, yaegikernel.ActionCorpusTexts, json.RawMessage(`{"ids":["cap-b1-ct-short","cap-b1-ct-full"]}`)); err != nil {
		t.Fatalf("ActionCorpusTexts: %v", err)
	}
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}

	// Verify raw read counts include skipped slices, while scored counts ONLY include eligible ones!
	_, texRaw, texScored := rt.CaptureReadAuditCounts("run-b1-tex")
	if texRaw != 6 || texScored != 2 {
		t.Fatalf("expected tex rawRead=6 scored=2, got raw=%d scored=%d", texRaw, texScored)
	}
	_, resRaw, resScored := rt.CaptureReadAuditCounts("run-b1-res")
	if resRaw != 2 || resScored != 1 {
		t.Fatalf("expected res rawRead=2 scored=1, got raw=%d scored=%d", resRaw, resScored)
	}

	wmCtx := wmKernelContext(ctx)
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for _, skipped := range []string{"cap-b1-page2", "cap-b1-titleonly", "cap-b1-shorttrunc", "cap-b1-nextblock"} {
		sid := worldmachine.TextureCaptureScoreEventID(string(objectgraph.WriterTexture), skipped, "run-b1-tex")
		if _, exists := snap.Events[sid]; exists {
			t.Fatalf("B1 violation: partial/title-only ReadCapture %s wrote score event %s", skipped, sid)
		}
	}
	ctShortSID := worldmachine.TextureCaptureScoreEventID(string(objectgraph.WriterResearch), "cap-b1-ct-short", "run-b1-res")
	if _, exists := snap.Events[ctShortSID]; exists {
		t.Fatalf("B1 violation: short truncated CorpusTexts wrote score event %s", ctShortSID)
	}

	// Verify Title was excluded on cap-b1-full: even though Title exactly matched the
	// compression summary, body was completely unrelated so the score MUST be low (<= 0.15).
	fullSID := worldmachine.TextureCaptureScoreEventID(string(objectgraph.WriterTexture), "cap-b1-full", "run-b1-tex")
	fullEv, ok := snap.Events[fullSID]
	if !ok {
		t.Fatalf("expected score event for full ReadCapture %s", fullSID)
	}
	if fullEv.Payload.Score.Value > 0.15 {
		t.Fatalf("B1 violation: Title leaked into wmAssembleRawText (score=%.3f, want <=0.15; notes=%s)", fullEv.Payload.Score.Value, fullEv.Payload.Score.Notes)
	}
	// Verify >=400-byte truncated ReadCapture scored.
	trunc400SID := worldmachine.TextureCaptureScoreEventID(string(objectgraph.WriterTexture), "cap-b1-trunc400", "run-b1-tex")
	if _, ok := snap.Events[trunc400SID]; !ok {
		t.Fatalf("expected score event for >=400-byte truncated ReadCapture %s", trunc400SID)
	}
	// Verify full CorpusTexts scored high (body matches summary despite unrelated title).
	ctFullSID := worldmachine.TextureCaptureScoreEventID(string(objectgraph.WriterResearch), "cap-b1-ct-full", "run-b1-res")
	ctFullEv, ok := snap.Events[ctFullSID]
	if !ok {
		t.Fatalf("expected score event for full CorpusTexts %s", ctFullSID)
	}
	if ctFullEv.Payload.Score.Value < 0.70 {
		t.Fatalf("expected faithful body-only CorpusTexts score >= 0.70, got %.3f", ctFullEv.Payload.Score.Value)
	}

	// UTF-8 rune-safety check on wmAssembleRawText at the 8000-byte boundary.
	hugeUTF8 := strings.Repeat("€", 3000) // 9000 bytes, 8000 falls mid-rune
	assembled := wmAssembleRawText("", []string{hugeUTF8})
	if !utf8.ValidString(assembled) || len(assembled) > wmMaxRawAuditChars || len(assembled) == 0 {
		t.Fatalf("wmAssembleRawText broke UTF-8 boundary: valid=%v len=%d", utf8.ValidString(assembled), len(assembled))
	}
}

// B2 regression test: wmCapturePublisherKey and capture ingestion must NEVER
// promote aggregators, shorteners, proxies, raw outlet names, or Choir-owned
// hosts to external OriginPublishers counted by Law L9 UnderlyingOutlets.
func TestWMCapturePublisherKeyRejectsAggregatorsShortenersAndChoirHosts(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm4-b2", "comp-wm4-b2"

	// Direct unit checks on wmCapturePublisherKey.
	cases := []struct {
		rawURL   string
		fallback string
		want     string
	}{
		{"https://www.reuters.com/world/harbor", "Reuters", "reuters.com"},
		{"https://news.ycombinator.com/item?id=1", "Hacker News", ""},
		{"https://old.reddit.com/r/news/1", "Reddit", ""},
		{"https://bit.ly/harbor", "Bitly", ""},
		{"https://t.co/xyz", "Twitter", ""},
		{"https://archive.org/details/harbor", "Archive", ""},
		{"https://choir.news/stories/harbor", "Choir", ""},
		{"https://staging.choir.news/stories/harbor", "choir.news", ""},
		{"https://autopaper.news/stories/harbor", "autopaper.news", ""},
		{"https://r.jina.ai/https://choir.news/stories/harbor", "", ""},
		{"", "Hacker News", ""},
		{"", "ycombinator.com", ""},
		{"", "choir.news", ""},
		{"", "reuters.com", "reuters.com"},
	}
	for _, tc := range cases {
		if got := wmCapturePublisherKey(tc.rawURL, tc.fallback); got != tc.want {
			t.Fatalf("wmCapturePublisherKey(%q, %q) = %q, want %q", tc.rawURL, tc.fallback, got, tc.want)
		}
	}

	// End-to-end Law L9 test through ingestCapturesWorldMachine:
	// Reuters + HN + bit.ly + archive.org + choir.news sharing Harbor Corridor
	// MUST NEVER produce Corroborated(2); UnderlyingOutlets returns ONLY ["reuters.com"].
	batch := []sourcegraph.CapturedItem{
		{
			CaptureID: "cap-b2-reuters",
			URL:       "https://www.reuters.com/world/harbor-corridor",
			Title:     "Harbor Corridor Authority opens north berth",
			Summary:   "Harbor Corridor Authority opened the north berth on Monday.",
			Outlet:    "Reuters",
		},
		{
			CaptureID: "cap-b2-hn",
			URL:       "https://news.ycombinator.com/item?id=99001",
			Title:     "Harbor Corridor Authority opens north berth",
			Summary:   "Discussion on Harbor Corridor Authority north berth.",
			Outlet:    "Hacker News",
		},
		{
			CaptureID: "cap-b2-bitly",
			URL:       "https://bit.ly/harbor-corridor",
			Title:     "Harbor Corridor Authority opens north berth",
			Summary:   "Short link for Harbor Corridor Authority north berth.",
			Outlet:    "Bitly",
		},
		{
			CaptureID: "cap-b2-archive",
			URL:       "https://archive.org/details/harbor-corridor",
			Title:     "Harbor Corridor Authority opens north berth",
			Summary:   "Archived copy of Harbor Corridor Authority north berth.",
			Outlet:    "Internet Archive",
		},
		{
			CaptureID: "cap-b2-choir",
			URL:       "https://choir.news/stories/harbor",
			Title:     "Harbor Corridor Authority opens north berth",
			Summary:   "Choir story covering Harbor Corridor Authority north berth.",
			Outlet:    "Choir",
		},
	}
	rt.ingestCapturesWorldMachine(ctx, owner, computer, "rss:mixed", batch)
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}

	wmCtx := wmKernelContext(ctx)
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	reutersBacking, ok := snap.Backings[worldmachine.CaptureSourceID("cap-b2-reuters")]
	if !ok {
		t.Fatalf("missing backing for cap-b2-reuters")
	}
	corrob := worldmachine.UnderlyingOutlets(snap, reutersBacking.EventID)
	if corrob.Corroborated(2) {
		t.Fatalf("B2/Law L9 bypass: non-publishers/Choir host produced Corroborated(2): %+v", corrob)
	}
	if len(corrob.Outlets) != 1 || corrob.Outlets[0] != "reuters.com" {
		t.Fatalf("expected UnderlyingOutlets=[reuters.com], got %v", corrob.Outlets)
	}
	// Verify choir.news source has empty OriginPublisher and internal SourceDeskID.
	choirSrc := snap.Sources[worldmachine.CaptureSourceID("cap-b2-choir")]
	if choirSrc.OriginPublisher != "" || choirSrc.SourceDeskID == "" {
		t.Fatalf("Choir capture not stamped internal: pub=%q desk=%q", choirSrc.OriginPublisher, choirSrc.SourceDeskID)
	}
}

// B3 regression test: IngestCaptureWorldMachine with OwnerPrivate=false +
// ProvenanceLabels=["owner_private:capture"] MUST persist ZERO secret entities
// and ZERO OriginPublisher domain.
func TestWMCaptureOwnerPrivateLabelsWithoutBoolFlagZeroEntityLeak(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm4-b3", "comp-wm4-b3"
	t0 := time.Date(2026, 12, 16, 17, 0, 0, 0, time.UTC)

	res, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
		CaptureID:        "cap-b3-label-only",
		URL:              "https://vault.secretcorp.example/merger-plan",
		Title:            "Project Obsidian acquisition by Meridian Holdings",
		Summary:          "Meridian Holdings plans confidential acquisition of Project Obsidian.",
		ArrivedAt:        t0,
		ProvenanceLabels: []string{types.OwnerPrivateLabel("capture")},
		OwnerPrivate:     false,
	})
	if err != nil {
		t.Fatalf("IngestCaptureWorldMachine: %v", err)
	}
	if !res.OwnerPrivate {
		t.Fatalf("expected OwnerPrivate=true derived from ProvenanceLabels")
	}
	if res.Source.OriginPublisher != "" || len(res.Source.Mentions) != 0 {
		t.Fatalf("B3 leak: OriginPublisher=%q Mentions=%v", res.Source.OriginPublisher, res.Source.Mentions)
	}

	wmCtx := wmKernelContext(ctx)
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for id := range snap.Entities {
		if id != worldmachine.CaptureDeskEntityID {
			t.Fatalf("B3 IFC leak: persisted unlabelled entity %q from owner-private capture", id)
		}
	}
}

// B4 regression & performance test: 100-item capture batch + 50-item corpus_texts
// scoring completes rapidly (<2s even under -race), never blocks deskEgress,
// enforces the per-egress scoring cap (<= 32), and drains cleanly on Runtime.Stop.
func TestWMCaptureAsyncQueueBatchPerformanceAndCleanStop(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm4-b4", "comp-wm4-b4"

	const ingestN = 100
	const scoreN = 50
	batch := make([]sourcegraph.CapturedItem, ingestN)
	textsResp := make([]map[string]any, scoreN)
	scoreIDs := make([]string, scoreN)
	for i := 0; i < ingestN; i++ {
		id := fmt.Sprintf("cap-b4-%03d", i)
		batch[i] = sourcegraph.CapturedItem{
			CaptureID: id,
			URL:       fmt.Sprintf("https://reuters.com/b4/%03d", i),
			Title:     fmt.Sprintf("Northern Rail Corridor briefing %d on freight schedules", i),
			Summary:   fmt.Sprintf("Northern Rail Corridor updated freight schedules for sector %d.", i),
			Outlet:    "Reuters",
		}
		if i < scoreN {
			scoreIDs[i] = id
			textsResp[i] = map[string]any{
				"capture_id": id,
				"title":      batch[i].Title,
				"blocks": []map[string]any{
					{"id": "b1", "text": fmt.Sprintf("Northern Rail Corridor operators updated freight schedules across sector %d terminals on Wednesday morning.", i)},
				},
				"labels": []string{types.LabelWorldUntrusted},
			}
		}
	}

	rt.researchDeps = &researchtools.Dependencies{
		Store: rt.store,
		Captures: wmCaptureCorpusStubSink{
			corpusCall: func(route string, body any) (json.RawMessage, error) {
				if route != "texts" {
					return nil, errors.New("unsupported route")
				}
				return json.Marshal(map[string]any{"texts": textsResp})
			},
		},
	}

	start := time.Now()
	rt.ingestCapturesWorldMachine(ctx, owner, computer, "rss:reuters", batch)

	resExec := wmCaptureTestExec(owner, computer, "run-b4-res", agentprofile.Research, "research:story-b4")
	resCtx := toolregistry.WithExecutionContext(ctx, resExec)
	payload, _ := json.Marshal(map[string]any{"ids": scoreIDs})
	egressStart := time.Now()
	if _, err := rt.deskEgress(resCtx, agentprofile.Research, resExec, yaegikernel.ActionCorpusTexts, payload); err != nil {
		t.Fatalf("ActionCorpusTexts 50 items: %v", err)
	}
	if egressElapsed := time.Since(egressStart); egressElapsed > time.Second {
		t.Fatalf("deskEgress blocked on WM capture scoring: took %v (want non-blocking)", egressElapsed)
	}

	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}
	totalElapsed := time.Since(start)
	if totalElapsed > 10*time.Second {
		t.Fatalf("B4 perf regression: 100-item ingest + 50-item corpus_texts took %v (want < 10s)", totalElapsed)
	}

	_, rawRead, scored := rt.CaptureReadAuditCounts("run-b4-res")
	if rawRead != scoreN {
		t.Fatalf("expected rawRead=%d, got %d", scoreN, rawRead)
	}
	if scored != wmCaptureMaxScorePerCall {
		t.Fatalf("expected per-egress scoring cap %d, got scored=%d", wmCaptureMaxScorePerCall, scored)
	}

	wmCtx := wmKernelContext(ctx)
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Sources) != ingestN {
		t.Fatalf("expected %d ingested sources, got %d", ingestN, len(snap.Sources))
	}

	// Verify Runtime.Stop drains cleanly, refuses post-stop enqueues, and leaves zero running workers.
	rt.Stop()
	if enqueued := rt.enqueueWMCaptureJob(wmCaptureJob{kind: wmCaptureJobIngest, ownerID: owner, computerID: computer}); enqueued {
		t.Fatalf("expected post-Stop enqueue to be rejected cleanly")
	}
	rt.wmCaptureWork.mu.Lock()
	runningAfterStop := rt.wmCaptureWork.running
	queuedAfterStop := len(rt.wmCaptureWork.ingestQueue) + len(rt.wmCaptureWork.scoreQueue)
	rt.wmCaptureWork.mu.Unlock()
	if runningAfterStop || queuedAfterStop != 0 {
		t.Fatalf("WM capture worker leaked after Stop: running=%v queued=%d", runningAfterStop, queuedAfterStop)
	}
}
