package agentcore

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// K9 Station WM7 agentcore integration tests:
//  1. Texture frame CaptureTrustBudget injection + closed-loop raw-read dialing
//     (strictly > 0 floor, >= 1 spot check, owner-private captures excluded from
//     public stories, and live spot-check coverage/adherence via
//     observeCaptureEgressWorldMachine -> CaptureSpotCheckCoverage).
//  2. Law L6 crash-safe bootstrapCorpusEntitiesAtBoot registers corpus:choir
//     idempotently with zero work resumption.
//  3. WorldView surfaces compact CaptureDialing, CorpusAggregate, and
//     CarryExercise summaries within worldViewMaxResponseBytes (64 KiB).

func TestWM7TextureFrameCaptureTrustBudgetDialingAndAdherence(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm7-dial", rt.TextureComputerID()
	t0 := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)

	// Ingest 6 public captures + 1 owner-private capture into WM.
	var pubCapIDs []string
	for i := 0; i < 6; i++ {
		capID := "cap-dial-" + strconv.Itoa(i)
		pubCapIDs = append(pubCapIDs, capID)
		if _, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
			CaptureID:        capID,
			URL:              "https://reuters.com/world/item-" + strconv.Itoa(i),
			Title:            "Grid stability report " + strconv.Itoa(i),
			Summary:          "Grid stability report " + strconv.Itoa(i) + " details substation upgrades",
			ArrivedAt:        t0.Add(time.Duration(i) * time.Minute),
			ProvenanceLabels: []string{types.LabelWorldUntrusted},
		}); err != nil {
			t.Fatalf("IngestCaptureWorldMachine(%s): %v", capID, err)
		}
	}
	if _, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
		CaptureID:        "cap-dial-private",
		URL:              "https://private.internal/secret-memo",
		Title:            "Private memo",
		Summary:          "Confidential owner memo",
		ArrivedAt:        t0.Add(10 * time.Minute),
		OwnerPrivate:     true,
		ProvenanceLabels: []string{types.OwnerPrivateLabel("capture")},
	}); err != nil {
		t.Fatalf("IngestCaptureWorldMachine(private): %v", err)
	}

	// Open a public Texture story carrying all 6 public captures + the private capture in its Cast.
	management := agentprofile.Management + ":" + owner
	castCaptures := append(append([]string(nil), pubCapIDs...), "cap-dial-private")
	cast := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: "cell-wm7-dial:cast:c1", Kind: types.CommitmentKindDirective,
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: "Grid stability roundup"},
		Cast:      &types.CommitmentCast{Captures: castCaptures, Publish: types.CastPublishAuto},
		Inbox:     types.StoryOpenInbox(), SenderInbox: management, Addressee: types.StoryOpenInbox(),
		EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{AgentID: management},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "cell-wm7-dial:open", Records: []types.CommitmentRecord{cast}}
	req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
	receipt, err := s.CommitInboxRecords(ctx, req)
	if err != nil || len(receipt.Records) != 1 {
		t.Fatalf("CommitInboxRecords: %+v, %v", receipt, err)
	}
	textureInbox := receipt.Records[0].Inbox
	docID := strings.TrimPrefix(textureInbox, agentprofile.Texture+":")

	rec := &types.RunRecord{
		RunID:        "run-wm7-dial-1",
		AgentID:      textureInbox,
		OwnerID:      owner,
		ComputerID:   computer,
		ChannelID:    docID,
		AgentProfile: agentprofile.Texture,
		AgentRole:    agentprofile.Texture,
		Metadata:     map[string]any{"doc_id": docID},
	}

	// 1. Initial frame before audits: uses default share (0.25), excludes owner-private capture, requires >= 1 spot check.
	frame1, err := rt.currentTextureFrame(ctx, rec)
	if err != nil {
		t.Fatalf("currentTextureFrame initial: %v", err)
	}
	if frame1.CaptureTrustBudget == nil {
		t.Fatalf("expected non-nil CaptureTrustBudget on Texture frame")
	}
	b1 := frame1.CaptureTrustBudget
	if b1.RawReadShare != worldmachine.DefaultCaptureRawReadShare || b1.RawReadFloor != worldmachine.CaptureRawReadFloor {
		t.Fatalf("unexpected initial share/floor: %+v", b1)
	}
	if b1.CandidateCount != 6 {
		t.Fatalf("CandidateCount = %d, want 6 (owner-private capture must be excluded from public story)", b1.CandidateCount)
	}
	if b1.MinRawReads < 1 || len(b1.SpotCheckCaptureIDs) != b1.MinRawReads {
		t.Fatalf("expected >= 1 spot check, got %+v", b1)
	}
	for _, id := range b1.SpotCheckCaptureIDs {
		if id == "cap-dial-private" {
			t.Fatalf("owner-private capture leaked into public story spot checks: %+v", b1.SpotCheckCaptureIDs)
		}
	}
	if rendered := frame1.Render(); !strings.Contains(rendered, "Capture-trust raw-read budget") {
		t.Fatalf("rendered frame missing CaptureTrustBudget section:\n%s", rendered)
	}

	// Coverage starts non-adherent (0.0) before reading required spot checks.
	covBefore := rt.CaptureSpotCheckCoverage(rec.RunID)
	if covBefore.Adherent || covBefore.SpotCheckCoverage != 0 || len(covBefore.MissingSpotIDs) != len(b1.SpotCheckCaptureIDs) {
		t.Fatalf("expected non-adherent coverage before raw reads, got %+v", covBefore)
	}

	// 2. Simulate Texture reading its required spot-check captures raw via ActionReadCapture.
	execCtx := wmCaptureTestExec(owner, computer, rec.RunID, agentprofile.Texture, textureInbox)
	for _, spotID := range b1.SpotCheckCaptureIDs {
		payload, _ := json.Marshal(yaegikernel.ReadCapturePayload{CaptureID: spotID, FromBlock: 0})
		out, _ := json.Marshal(map[string]any{
			"capture_id": spotID,
			"owner_id":   owner,
			"body":       "Grid stability report details substation upgrades across coastal corridors with full operational telemetry.",
			"labels":     []string{types.LabelWorldUntrusted},
		})
		rt.observeCaptureEgressWorldMachine(ctx, agentprofile.Texture, execCtx, yaegikernel.ActionReadCapture, payload, out)
	}
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}

	covAfter := rt.CaptureSpotCheckCoverage(rec.RunID)
	if !covAfter.Adherent || covAfter.SpotCheckCoverage != 1.0 || len(covAfter.MissingSpotIDs) != 0 || covAfter.ScoredCount < len(b1.SpotCheckCaptureIDs) {
		t.Fatalf("expected full spot-check adherence & audit scoring after raw reads, got %+v", covAfter)
	}

	// 3. Closed-loop calibration: record high-accuracy external audits -> next frame's
	// RecommendedRawShare dials down toward CaptureRawReadFloor (strictly >= 0.05).
	highScore := 0.96
	for i := 0; i < 6; i++ {
		if _, err := rt.RecordCaptureCompressionAudit(ctx, owner, computer, worldmachine.TextureCaptureScoreInput{
			ScorerDeskID: "desk:texture:auditor-" + strconv.Itoa(i),
			CaptureID:    pubCapIDs[i],
			RawText:      "Full raw text confirming accurate capture summary",
			Score:        &highScore,
			AuditKey:     "wm7-high-" + strconv.Itoa(i),
			ScoredAt:     t0.Add(time.Duration(20+i) * time.Minute),
		}); err != nil {
			t.Fatalf("RecordCaptureCompressionAudit high %d: %v", i, err)
		}
	}
	rec2 := *rec
	rec2.RunID = "run-wm7-dial-2"
	frameHigh, err := rt.currentTextureFrame(ctx, &rec2)
	if err != nil {
		t.Fatalf("currentTextureFrame after high audits: %v", err)
	}
	bHigh := frameHigh.CaptureTrustBudget
	if bHigh == nil || bHigh.NTooSmall || bHigh.RawReadShare < worldmachine.CaptureRawReadFloor || bHigh.RawReadShare >= b1.RawReadShare {
		t.Fatalf("expected high capture trust to dial share down (strictly >= floor %.2f and < initial %.2f), got %+v",
			worldmachine.CaptureRawReadFloor, b1.RawReadShare, bHigh)
	}
	if bHigh.MinRawReads < 1 {
		t.Fatalf("raw-read floor violated: MinRawReads=%d < 1", bHigh.MinRawReads)
	}
}

func TestWM7CrashSafeCorpusBootstrapAndWorldViewCalibration(t *testing.T) {
	registerFirstPartyWMDesks(t)
	f := newSubCallFixture(t, nil)
	rt := f.rt
	ctx := context.Background()
	owner := "owner-wm7-wv"
	comp := rt.TextureComputerID()
	rt.deskLogOwner = owner
	baseT := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	// 1. Law L6 crash-safe corpus entity bootstrap: creates corpus:choir idempotently, zero events.
	rt.bootstrapCorpusEntitiesAtBoot(ctx)
	rt.bootstrapCorpusEntitiesAtBoot(ctx)

	wm := rt.store.WorldMachine(owner, comp)
	snap0, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	corpusEnt, ok := snap0.Entities[worldmachine.CorpusEntityID]
	if !ok || corpusEnt.Kind != worldmachine.EntityCorpus {
		t.Fatalf("expected corpus:choir EntityCorpus after bootstrap, got ok=%v ent=%+v", ok, corpusEnt)
	}
	if len(snap0.Events) != 0 {
		t.Fatalf("Law L6 violated: bootstrapCorpusEntitiesAtBoot created %d events", len(snap0.Events))
	}

	// 2. Seed 6 settled superseding forecast chains so CorpusAggregate and CarryExercise populate in WorldView.
	for i := 0; i < 6; i++ {
		start := baseT.Add(time.Duration(i*3) * time.Hour)
		revAt := start.Add(80 * time.Minute)
		horizon := start.Add(100 * time.Minute)
		grace := time.Minute
		entID := "ent:wv-wm7-" + strconv.Itoa(i)
		isMet := i%2 == 0
		if isMet {
			evID := "ev:wv-wm7-" + strconv.Itoa(i)
			_ = wm.OpenOutcomeEvent(ctx, worldmachine.Event{
				Envelope: worldmachine.EventEnvelope{
					ID: evID, AuthorEntityID: worldmachine.CaptureDeskEntityID, Stroke: worldmachine.StrokeOutcome,
					Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources, CreatedAt: start,
				},
			})
			_ = wm.Arrive(ctx, worldmachine.Source{
				ID: "src:wv-wm7-" + strconv.Itoa(i), ArrivedAt: start.Add(90 * time.Minute),
				BodyRef: "cap://wv-wm7-" + strconv.Itoa(i), OriginPublisher: "reuters", Mentions: []string{entID},
			})
			_ = wm.Attach(ctx, "src:wv-wm7-"+strconv.Itoa(i), evID, worldmachine.CaptureDeskEntityID, start.Add(91*time.Minute))
		}
		p2 := 0.15
		if isMet {
			p2 = 0.85
		}
		id1 := "fc:wv-wm7:" + strconv.Itoa(i) + ":1"
		id2 := "fc:wv-wm7:" + strconv.Itoa(i) + ":2"
		if err := wm.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id1, AuthorEntityID: "desk:analyst", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: start, Horizon: horizon, GraceBuffer: grace, JoinedEntities: []string{entID},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: 0.50, Horizon: horizon, GraceBuffer: grace, TargetKind: "news",
			}},
		}); err != nil {
			t.Fatalf("Call %s: %v", id1, err)
		}
		if err := wm.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id2, AuthorEntityID: "desk:analyst", Stroke: worldmachine.StrokeForecast,
				Tense: worldmachine.TenseForecast, BackingKind: worldmachine.BackingClaim,
				CreatedAt: revAt, Horizon: horizon, GraceBuffer: grace,
				JoinedEntities: []string{entID}, SupersedesEventID: id1,
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
				Probability: p2, Horizon: horizon, GraceBuffer: grace, TargetKind: "news",
			}},
		}); err != nil {
			t.Fatalf("Call %s: %v", id2, err)
		}
		if _, err := wm.SettleAtHorizon(ctx, id1, horizon.Add(grace+time.Second)); err != nil {
			t.Fatalf("Settle %s: %v", id1, err)
		}
		if _, err := wm.SettleAtHorizon(ctx, id2, horizon.Add(grace+time.Second)); err != nil {
			t.Fatalf("Settle %s: %v", id2, err)
		}
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := baseT.Add(48 * time.Hour)
	resp := buildWorldViewSummary(snap, comp, yaegikernel.WorldViewPayload{}, now)
	raw, err := marshalBoundedWorldView(resp)
	if err != nil {
		t.Fatalf("marshalBoundedWorldView: %v", err)
	}
	if len(raw) > worldViewMaxResponseBytes {
		t.Fatalf("WorldView response %d bytes exceeds cap %d", len(raw), worldViewMaxResponseBytes)
	}
	if resp.CaptureDialing == nil || resp.CaptureDialing.RawReadFloor != worldmachine.CaptureRawReadFloor || resp.CaptureDialing.RecommendedRawShare < worldmachine.CaptureRawReadFloor {
		t.Fatalf("unexpected CaptureDialing in WorldView: %+v", resp.CaptureDialing)
	}
	if resp.CorpusAggregate == nil || resp.CorpusAggregate.CorpusEntityID != worldmachine.CorpusEntityID ||
		resp.CorpusAggregate.SettledGroups != 6 || resp.CorpusAggregate.TotalStake <= 0 || resp.CorpusAggregate.SkillOverBase <= 0 {
		t.Fatalf("unexpected CorpusAggregate in WorldView: %+v", resp.CorpusAggregate)
	}
	if resp.CarryExercise == nil || !resp.CarryExercise.Learned || resp.CarryExercise.SampleCount != 6 ||
		math.IsNaN(resp.CarryExercise.CarryWeight) || resp.CarryExercise.CarryWeight >= 0.5 {
		t.Fatalf("unexpected CarryExercise in WorldView: %+v", resp.CarryExercise)
	}
}

// N3 + N4 regression tests:
//   - N3: recordTextureCaptureBudget registers ONLY the spot-check IDs actually
//     rendered into the bounded Texture frame, so reading every rendered ID
//     makes CaptureSpotCheckCoverage.Adherent == true even when truncated.
//   - N4: textureCaptureTrustBudget fails closed on Snapshot error (canceled ctx),
//     preserving the default >0 raw-read share & floor while emitting zero
//     spot-check IDs so owner-private captures can never leak unfiltered.
func TestWM7AdherenceMatchesRenderedIDsAndFailClosedOnSnapshotError(t *testing.T) {
	rt, _ := testRuntime(t)
	owner, computer := "owner-wm7-n34", rt.TextureComputerID()

	// N3: 30 spot-check IDs exceed MaxFrameSpotChecks (16).
	allSpots := make([]string, 30)
	for i := range allSpots {
		allSpots[i] = "cap-n3-" + strconv.Itoa(i)
	}
	budget := &texturewrite.FrameCaptureTrustBudget{
		RawReadShare:        0.50,
		RawReadFloor:        worldmachine.CaptureRawReadFloor,
		CaptureTrustScore:   1.0,
		CompressionAccuracy: 0.5,
		CandidateCount:      60,
		MinRawReads:         30,
		SpotCheckCaptureIDs: allSpots,
	}
	renderedIDs, _ := texturewrite.BoundFrameCaptureTrustBudget(budget)
	if len(renderedIDs) == 0 || len(renderedIDs) >= len(allSpots) {
		t.Fatalf("expected truncated rendered IDs, got %d of %d", len(renderedIDs), len(allSpots))
	}

	runID := "run-wm7-n3"
	rt.recordTextureCaptureBudget(runID, budget)
	covBefore := rt.CaptureSpotCheckCoverage(runID)
	if len(covBefore.RequiredSpotIDs) != len(renderedIDs) {
		t.Fatalf("N3 violation: RequiredSpotIDs=%d, want %d (exact rendered count)", len(covBefore.RequiredSpotIDs), len(renderedIDs))
	}
	// Mark ONLY the rendered IDs as raw-read via observeCaptureEgressWorldMachine.
	execCtx := wmCaptureTestExec(owner, computer, runID, agentprofile.Texture, "texture:doc-n3")
	for _, id := range renderedIDs {
		payload, _ := json.Marshal(yaegikernel.ReadCapturePayload{CaptureID: id, FromBlock: 0})
		out, _ := json.Marshal(map[string]any{
			"capture_id": id,
			"owner_id":   owner,
			"body":       "Full raw capture body for rendered spot check adherence verification.",
			"labels":     []string{types.LabelWorldUntrusted},
		})
		rt.observeCaptureEgressWorldMachine(context.Background(), agentprofile.Texture, execCtx, yaegikernel.ActionReadCapture, payload, out)
	}
	if err := rt.FlushWMCaptureQueue(context.Background()); err != nil {
		t.Fatal(err)
	}
	covAfter := rt.CaptureSpotCheckCoverage(runID)
	if !covAfter.Adherent || covAfter.SpotCheckCoverage != 1.0 || len(covAfter.MissingSpotIDs) != 0 {
		t.Fatalf("N3 violation: reading all rendered spot-check IDs did not satisfy Adherent: %+v", covAfter)
	}

	// N4: Canceled context causes Snapshot to fail -> fail closed with default
	// share + floor and EMPTY spot-check list (never leaking unfiltered candidates).
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := &types.RunRecord{
		RunID:      "run-wm7-n4",
		OwnerID:    owner,
		ComputerID: computer,
	}
	handles := map[string]texturewrite.Source{
		"r1.c1": {Handle: "r1.c1", CaptureID: "cap-maybe-private"},
	}
	fallback := rt.textureCaptureTrustBudget(canceledCtx, rec, "doc-n4", "rev-n4", 1, handles)
	if fallback == nil {
		t.Fatalf("N4 violation: expected non-nil fail-closed fallback budget on Snapshot error")
	}
	if fallback.RawReadFloor != worldmachine.CaptureRawReadFloor || fallback.RawReadShare != worldmachine.DefaultCaptureRawReadShare {
		t.Fatalf("N4 violation: unexpected fallback share/floor: %+v", fallback)
	}
	if len(fallback.SpotCheckCaptureIDs) != 0 || fallback.CandidateCount != 0 {
		t.Fatalf("N4 violation: Snapshot error leaked unfiltered spot-check candidates: %+v", fallback)
	}
}
