package agentcore

// Track 2, slice 2 (K14): K9 hypergraph mirror for desk:autoradio on the
// listener's own computer. Failure list, written before the code:
//
//	M1  a programmed content segment does not write the desk:autoradio entity
//	    and owner-private wm:autoradio:fc:<claim_id> forecast (horizon at the
//	    12h lapse deadline; tags kind, clip_band, show, section when present)
//	    to the listener's own computer world-machine store, or writes it to
//	    another owner's scope;
//	M2  re-mirroring the same forecast, outcome or horizon lapse duplicates
//	    events/settlements or returns an error;
//	M3  a listener end-op settlement does not mirror wm:autoradio:out:<claim_id>
//	    plus its external ScoreHostRule score; or a desk-caused end, a
//	    no_verdict ending, or POST /api/autoradio/feedback mirrors an outcome,
//	    score or settlement;
//	M4  an unclosed forecast does not lapse during the horizon sweep after its
//	    12h deadline (or lapses before it);
//	M5  the owner-private invariant fails: a mirrored desk:autoradio event is
//	    not owner-private or leaks into WM8 anonymous aggregates
//	    (sanitizeSnapshotForAnonAggregate via AnonAggregate);
//	M6  the L8/L9 isolation fails: teaching Autopaper front with the mirrored
//	    desk:autoradio author/tags is not refused with
//	    ErrFrontReaderAttentionRefused, or mirrored events contribute outlets
//	    to UnderlyingOutlets / shared-graph corroboration;
//	M7  crash-restart (L6) safety fails: a fresh runtime over the same store
//	    and a repeated sweep duplicate events/settlements, or resume crashed
//	    work;
//	M8  cross-entry settlement fails: a heard witness for one entry settles a
//	    sibling entry (skipped or unclosed) programmed in the same 12h window
//	    through a shared desk:autoradio entity, or a mirrored entity/source/
//	    event leaks into sanitizeSnapshotForAnonAggregate.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/calibration"
	"github.com/yusefmosiah/go-choir/internal/runsheet"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func wmAUTAutoradioSnapshot(t *testing.T, rt *Runtime, owner, computer string) *worldmachine.Snapshot {
	t.Helper()
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(wmKernelContext(context.Background()))
	if err != nil {
		t.Fatalf("snapshot %s/%s: %v", owner, computer, err)
	}
	return snap
}

func wmAUTAutoradioEventIDs(snap *worldmachine.Snapshot, prefix string) []string {
	var out []string
	for id := range snap.Events {
		if strings.HasPrefix(id, prefix) {
			out = append(out, id)
		}
	}
	return out
}

func dueClaimIDs(claims []string) []string {
	var out []string
	for _, c := range claims {
		if c != "" {
			out = append(out, c)
		}
	}
	return out
}

func wmAUTDeadline(t *testing.T, claim types.CommitmentRecord) time.Time {
	t.Helper()
	raw := strings.TrimSpace(claim.Calibration.Claim.Deadline)
	d, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t.Fatalf("claim deadline %q: %v", raw, err)
	}
	return d.UTC()
}

// M1: programming writes desk:autoradio and owner-private wm:autoradio:fc:<id>
// forecasts with horizon at the 12h deadline and the expected tags to the
// listener's own computer store, and nowhere else.
func TestAutoradioMirrorM1_ForecastMirrorsToListenersOwnComputerStore(t *testing.T) {
	rt, fake := radioRuntime(t, linesScript(
		titled("Harbour story", nil),
		clipLine(map[string]any{"clip": clipA, "title": "Clip on harbour", "p_heard": 0.62, "caused_by": "importance"}),
	))
	mutate := func(m map[string]any) {
		c := progCandidates()
		c[0]["section"] = "world_news"
		c[0]["clips"] = []any{clipFixture(clipA)}
		m["candidates"] = c
	}
	_, evs := progRun(t, rt, progBody(mutate, withRequestID("m1-1")))
	_ = fake
	var storyClaimID, clipClaimID string
	for _, seg := range segmentEvents(evs) {
		id, _ := seg["claim_id"].(string)
		if id == "" {
			continue
		}
		switch seg["kind"] {
		case "story":
			storyClaimID = id
		case "podcast_clip":
			clipClaimID = id
		}
	}
	if storyClaimID == "" || clipClaimID == "" {
		t.Fatalf("M1: missing claims story=%q clip=%q", storyClaimID, clipClaimID)
	}
	comp := rt.cfg.ComputerID
	snap := wmAUTAutoradioSnapshot(t, rt, progOwner, comp)
	ent, ok := snap.Entities["desk:autoradio"]
	if !ok || ent.Kind != worldmachine.EntityDesk {
		t.Fatalf("M1: desk:autoradio entity missing or wrong kind: %+v ok=%v", ent, ok)
	}
	storyClaim := *getRecord(t, rt, storyClaimID)
	storyFCID := "wm:autoradio:fc:" + storyClaimID
	fc, ok := snap.Events[storyFCID]
	if !ok {
		t.Fatalf("M1: forecast %s not mirrored; events=%v", storyFCID, wmAUTAutoradioEventIDs(snap, "wm:autoradio:"))
	}
	if fc.Envelope.AuthorEntityID != "desk:autoradio" || fc.Envelope.Stroke != worldmachine.StrokeForecast {
		t.Fatalf("M1: forecast envelope = %+v", fc.Envelope)
	}
	if !worldmachine.IsOwnerPrivateEvent(fc) {
		t.Fatalf("M1: mirrored forecast lacks owner-private label/tag: labels=%v tags=%v", fc.Envelope.ProvenanceLabels, fc.Envelope.TopicTags)
	}
	deadline := wmAUTDeadline(t, storyClaim)
	if !fc.Envelope.Horizon.Equal(deadline) || !fc.Payload.Claim.Horizon.Equal(deadline) {
		t.Fatalf("M1: horizon=%v claim.Horizon=%v want 12h deadline %v", fc.Envelope.Horizon, fc.Payload.Claim.Horizon, deadline)
	}
	if got := fc.Envelope.CreatedAt; got.IsZero() || deadline.Sub(got) > calibration.AutoradioLapse+5*time.Second {
		// The deadline derives from StretchStart (slightly before claim
		// CommittedAt), so it is at most 12h minus the call's short duration.
		t.Fatalf("M1: forecast CreatedAt=%v not tied to 12h lapse deadline=%v", got, deadline)
	}
	tags := strings.Join(fc.Envelope.TopicTags, " ")
	if !strings.Contains(tags, "kind:story") || !strings.Contains(tags, "section:world_news") {
		t.Fatalf("M1: story forecast tags = %v, want kind:story and section:world_news", fc.Envelope.TopicTags)
	}
	if math.Abs(fc.Payload.Claim.Probability-0.7) > 1e-9 {
		t.Fatalf("M1: forecast probability = %v, want 0.7", fc.Payload.Claim.Probability)
	}

	clipClaim := *getRecord(t, rt, clipClaimID)
	clipFC, ok := snap.Events["wm:autoradio:fc:"+clipClaimID]
	if !ok || !worldmachine.IsOwnerPrivateEvent(clipFC) {
		t.Fatalf("M1: clip forecast missing/not private: ok=%v ev=%+v", ok, clipFC)
	}
	clipTags := strings.Join(clipFC.Envelope.TopicTags, " ")
	for _, want := range []string{"kind:podcast_clip", "clip_band:", "show:"} {
		if !strings.Contains(clipTags, want) {
			t.Errorf("M1: clip forecast tags = %v, want %q", clipFC.Envelope.TopicTags, want)
		}
	}
	if !clipFC.Envelope.Horizon.Equal(wmAUTDeadline(t, clipClaim)) {
		t.Errorf("M1: clip horizon = %v, want deadline %v", clipFC.Envelope.Horizon, wmAUTDeadline(t, clipClaim))
	}

	// Nothing leaks to another owner's scope.
	other := wmAUTAutoradioSnapshot(t, rt, "owner-other", comp)
	if _, ok := other.Entities["desk:autoradio"]; ok {
		t.Fatalf("M1: desk:autoradio entity leaked to another owner")
	}
	if ids := wmAUTAutoradioEventIDs(other, "wm:autoradio:"); len(ids) != 0 {
		t.Fatalf("M1: mirrored events leaked to another owner: %v", ids)
	}
}

// M2: re-mirroring the same forecast, outcome and lapse writes no duplicate
// events and returns no error.
func TestAutoradioMirrorM2_MirrorIsIdempotent(t *testing.T) {
	rt, _ := radioRuntime(t, twoStoryScript())
	h := NewAPIHandler(rt)
	_, entries, claims, _ := runStretch(t, rt)
	comp := rt.cfg.ComputerID
	var claimID string
	for _, c := range claims {
		if c != "" {
			claimID = c
			break
		}
	}
	if claimID == "" {
		t.Fatal("M2: no claim id")
	}
	mustOps(t, h, phoneEnd(entries[1], "m2", "heard", "finished", 1)...)
	claim := *getRecord(t, rt, claimID)
	settlement := *getRecord(t, rt, calibration.SettlementRecordID(claimID, types.CalibrationScorerRule, calibration.AutoradioHeardRule))
	if settlement.RecordID == "" {
		t.Fatal("M2: no settlement record")
	}
	before := wmAUTAutoradioSnapshot(t, rt, progOwner, comp)
	beforeEvents := len(before.Events)
	beforeSettlements := len(before.Settlements)
	opAt, _ := time.Parse(time.RFC3339Nano, settlement.Provenance.ResolvedAt)

	// Re-assert the same forecast and settlement twice directly.
	for i := 0; i < 2; i++ {
		if err := mirrorAutoradioForecast(context.Background(), rt, progOwner, comp, claim, "world_news"); err != nil {
			t.Fatalf("M2: re-mirror forecast %d: %v", i, err)
		}
		if err := mirrorAutoradioSettlement(context.Background(), rt, progOwner, comp, claim, settlement, opAt); err != nil {
			t.Fatalf("M2: re-mirror settlement %d: %v", i, err)
		}
	}
	afterDirect := wmAUTAutoradioSnapshot(t, rt, progOwner, comp)
	if len(afterDirect.Events) != beforeEvents || len(afterDirect.Settlements) != beforeSettlements {
		t.Fatalf("M2: duplicate mirror events after re-mirror: events %d -> %d, settlements %d -> %d",
			beforeEvents, len(afterDirect.Events), beforeSettlements, len(afterDirect.Settlements))
	}
	if len(wmAUTAutoradioEventIDs(afterDirect, "wm:autoradio:fc:")) != len(dueClaimIDs(claims)) ||
		len(wmAUTAutoradioEventIDs(afterDirect, "wm:autoradio:out:")) != 1 ||
		len(wmAUTAutoradioEventIDs(afterDirect, "wm:autoradio:score:")) != 1 {
		t.Fatalf("M2: unexpected mirrored id counts: %v", wmAUTAutoradioEventIDs(afterDirect, "wm:autoradio:"))
	}
	// The first horizon sweep stamps the heard outcome met and the unclosed
	// sibling lapsed; repeating the mirror and the sweep changes nothing.
	now := wmAUTDeadline(t, claim).Add(time.Minute)
	if _, err := rt.SweepDueWorldMachineForecasts(context.Background(), progOwner, comp, now); err != nil {
		t.Fatalf("M2: first sweep: %v", err)
	}
	mid := wmAUTAutoradioSnapshot(t, rt, progOwner, comp)
	midEvents, midSettlements := len(mid.Events), len(mid.Settlements)
	for i := 0; i < 2; i++ {
		if err := mirrorAutoradioForecast(context.Background(), rt, progOwner, comp, claim, "world_news"); err != nil {
			t.Fatalf("M2: re-mirror forecast post-sweep %d: %v", i, err)
		}
		if err := mirrorAutoradioSettlement(context.Background(), rt, progOwner, comp, claim, settlement, opAt); err != nil {
			t.Fatalf("M2: re-mirror settlement post-sweep %d: %v", i, err)
		}
		if _, err := rt.SweepDueWorldMachineForecasts(context.Background(), progOwner, comp, now); err != nil {
			t.Fatalf("M2: repeat sweep %d: %v", i, err)
		}
	}
	after := wmAUTAutoradioSnapshot(t, rt, progOwner, comp)
	if len(after.Events) != midEvents || len(after.Settlements) != midSettlements {
		t.Fatalf("M2: duplicate events or settlements after repeat: events %d -> %d, settlements %d -> %d",
			midEvents, len(after.Events), midSettlements, len(after.Settlements))
	}
	if st, ok := after.Settlements["wm:autoradio:fc:"+claimID]; !ok || st.Verdict != worldmachine.VerdictMet {
		t.Fatalf("M2: heard settled forecast horizon settlement = %+v ok=%v, want met", st, ok)
	}
}

// M3: a listener end-op settlement mirrors outcome + ScoreHostRule score;
// desk-caused ends, no_verdict endings and listener feedback never settle or
// mirror an outcome/score.
func TestAutoradioMirrorM3_OnlyListenerEndOpSettlementMirrorsOutcomeAndHostRuleScore(t *testing.T) {
	rt, _ := radioRuntime(t, sixStories())
	h := NewAPIHandler(rt)
	_, entries, claims, _ := runStretch(t, rt)
	comp := rt.cfg.ComputerID

	// Listener end-op on entry 0 -> finished, heard=true.
	mustOps(t, h, phoneEnd(entries[0], "m3-heard", "heard", "finished", 1)...)
	claim0 := *getRecord(t, rt, claims[0])
	snap := wmAUTAutoradioSnapshot(t, rt, progOwner, comp)
	fcID := "wm:autoradio:fc:" + claims[0]
	outID := "wm:autoradio:out:" + claims[0]
	scoreID := "wm:autoradio:score:" + claims[0]
	if _, ok := snap.Events[fcID]; !ok {
		t.Fatalf("M3: forecast %s missing", fcID)
	}
	outEv, ok := snap.Events[outID]
	if !ok {
		t.Fatalf("M3: outcome %s missing", outID)
	}
	if outEv.Envelope.Stroke != worldmachine.StrokeOutcome || outEv.Envelope.AuthorEntityID != "desk:autoradio" || !worldmachine.IsOwnerPrivateEvent(outEv) {
		t.Fatalf("M3: outcome event = %+v private=%v", outEv.Envelope, worldmachine.IsOwnerPrivateEvent(outEv))
	}
	scEv, ok := snap.Events[scoreID]
	if !ok || scEv.Payload == nil || scEv.Payload.Score == nil {
		t.Fatalf("M3: host-rule score %s missing: ok=%v", scoreID, ok)
	}
	sc := scEv.Payload.Score
	if sc.Direction != worldmachine.ScoreHostRule || sc.ForecastEventID != fcID ||
		sc.ScorerEntityID != worldmachine.HostRuleScorerEntityID || sc.SubjectEntityID != "desk:autoradio" {
		t.Fatalf("M3: score spec = %+v", sc)
	}
	if !worldmachine.IsOwnerPrivateEvent(scEv) {
		t.Fatalf("M3: score event not owner-private: %+v", scEv.Envelope)
	}
	p := claim0.Calibration.Claim.Probability
	wantVal := 1 - (p-1)*(p-1)
	if math.Abs(sc.Value-wantVal) > 1e-9 || sc.ObservedOutcome == nil || *sc.ObservedOutcome != 1 {
		t.Fatalf("M3: score value=%v observed=%v want %v/1", sc.Value, sc.ObservedOutcome, wantVal)
	}

	// Desk-caused end on entry 1: put on air, then the desk cuts it via the
	// trusted door. No outcome/score and no WM settlement for that claim.
	mustOps(t, h, phoneEnd(entries[1], "m3-desk-on", "heard", "finished", 1)[0])
	if _, err := h.applySheetOps(context.Background(), progOwner, sheetOwnerID, []runsheet.Op{{
		OpID: "m3-desk-cut", By: runsheet.ByDesk, Op: runsheet.OpPlace, At: runsheet.AtNow, Reason: "test",
		Entry: entryOf(t, storyEntry("d-cutter", "desk")),
	}}, true); err != nil {
		t.Fatalf("M3: desk cut: %v", err)
	}
	// no_verdict ending (left) on entry 2.
	mustOps(t, h, phoneEnd(entries[2], "m3-left", "heard", "left", 0)...)
	// Listener feedback on entry 3 never settles.
	if rec := fbPost(h, progOwner, fbBatch(fbEv(entries[3], "fb-m3", "skip", map[string]any{
		"playback": map[string]any{"seconds_heard": 2.0},
	}))); rec.Code != 200 {
		t.Fatalf("M3: feedback route = %d %s", rec.Code, rec.Body.String())
	}

	snap = wmAUTAutoradioSnapshot(t, rt, progOwner, comp)
	for _, idx := range []int{1, 2, 3} {
		cid := claims[idx]
		if cid == "" {
			t.Fatalf("M3: entry %d has no claim", idx)
		}
		for _, prefix := range []string{"wm:autoradio:out:", "wm:autoradio:score:"} {
			if ev, exists := snap.Events[prefix+cid]; exists {
				t.Fatalf("M3: %s%s mirrored for non-settling entry %d: %+v", prefix, cid, idx, ev.Envelope)
			}
		}
		if st, settled := snap.Settlements["wm:autoradio:fc:"+cid]; settled {
			t.Fatalf("M3: WM settlement %+v mirrored for non-settling entry %d", st, idx)
		}
	}
	// The settled entry must not have an extra WM horizon settlement stamped
	// at settle time either; its outcome+score is the settlement until horizon.
	if _, settled := snap.Settlements[fcID]; settled {
		t.Fatalf("M3: settled entry unexpectedly has a horizon settlement before deadline")
	}
}

// M4: an unclosed forecast lapses cleanly during the horizon sweep past 12h.
func TestAutoradioMirrorM4_UnclosedForecastLapsesAtHorizonSweep(t *testing.T) {
	rt, _ := radioRuntime(t, twoStoryScript())
	_, _, claims, _ := runStretch(t, rt)
	comp := rt.cfg.ComputerID
	var claimID string
	for _, c := range claims {
		if c != "" {
			claimID = c
			break
		}
	}
	if claimID == "" {
		t.Fatal("M4: no claim")
	}
	claim := *getRecord(t, rt, claimID)
	deadline := wmAUTDeadline(t, claim)
	fcID := "wm:autoradio:fc:" + claimID
	// Before the deadline: nothing lapses.
	early, err := rt.SweepDueWorldMachineForecasts(context.Background(), progOwner, comp, deadline.Add(-time.Minute))
	if err != nil {
		t.Fatalf("M4: early sweep: %v", err)
	}
	for _, st := range early.Settled {
		if st.ForecastEventID == fcID {
			t.Fatalf("M4: forecast lapsed early at %v (deadline %v)", st.SettledAt, deadline)
		}
	}
	// Past the deadline: lapses with no phone end op and no outcome event.
	due, err := rt.SweepDueWorldMachineForecasts(context.Background(), progOwner, comp, deadline.Add(time.Second))
	if err != nil {
		t.Fatalf("M4: due sweep: %v", err)
	}
	found := false
	for _, st := range due.Settled {
		if st.ForecastEventID == fcID {
			found = true
			if st.Verdict != worldmachine.VerdictLapsed {
				t.Fatalf("M4: verdict = %q, want lapsed", st.Verdict)
			}
		}
	}
	if !found {
		t.Fatalf("M4: unclosed forecast %s did not settle in sweep: %+v", fcID, due)
	}
	snap := wmAUTAutoradioSnapshot(t, rt, progOwner, comp)
	if st, ok := snap.Settlements[fcID]; !ok || st.Verdict != worldmachine.VerdictLapsed {
		t.Fatalf("M4: stored settlement = %+v ok=%v, want lapsed", st, ok)
	}
	if _, hasOut := snap.Events["wm:autoradio:out:"+claimID]; hasOut {
		t.Fatalf("M4: lapse wrote an outcome event; only settle success mirrors wm:autoradio:out")
	}
}

// M5: every mirrored event is owner-private and sanitizeSnapshotForAnonAggregate
// strips 100% of them; a public canary set counts, mirrored events do not.
func TestAutoradioMirrorM5_MirroredAutoradioEventsAreOwnerPrivateAndExcludedFromAnonAggregate(t *testing.T) {
	rt, _ := radioRuntime(t, sixStories())
	h := NewAPIHandler(rt)
	_, entries, claims, _ := runStretch(t, rt)
	comp := rt.cfg.ComputerID
	var ops []map[string]any
	for i := range entries {
		ops = append(ops, phoneEnd(entries[i], fmt.Sprintf("m5-%d", i), "heard", "finished", 1)...)
	}
	mustOps(t, h, ops...)
	claim0 := *getRecord(t, rt, claims[0])
	aggNow := wmAUTDeadline(t, claim0).Add(time.Minute)
	// Settle the six heard forecasts at horizon too (met via witness source).
	if _, err := rt.SweepDueWorldMachineForecasts(context.Background(), progOwner, comp, aggNow); err != nil {
		t.Fatalf("M5: sweep: %v", err)
	}
	snap := wmAUTAutoradioSnapshot(t, rt, progOwner, comp)
	mirrored := wmAUTAutoradioEventIDs(snap, "wm:autoradio:")
	if len(mirrored) < 6*3 {
		t.Fatalf("M5: mirrored events = %d, want at least %d", len(mirrored), 6*3)
	}
	for _, id := range mirrored {
		if !worldmachine.IsOwnerPrivateEvent(snap.Events[id]) {
			t.Fatalf("M5: mirrored event %s is not owner-private: %+v", id, snap.Events[id].Envelope)
		}
	}
	for srcID, src := range snap.Sources {
		if strings.Contains(srcID, "wm:autoradio:") && !worldmachine.IsOwnerPrivateSource(src) {
			t.Fatalf("M5: mirrored source %s is not owner-private: %+v", srcID, src.Metadata)
		}
	}

	// Add five PUBLIC settled forecasts so the aggregate has a countable canary.
	now := time.Now().UTC()
	wm := rt.store.WorldMachine(progOwner, comp)
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("fc-m5-public-%d", i)
		hTime := now.Add(-2 * time.Hour)
		if err := wm.Call(wmKernelContext(context.Background()), worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID: id, AuthorEntityID: "desk:methods", Stroke: worldmachine.StrokeForecast, Tense: worldmachine.TenseForecast,
				BackingKind: worldmachine.BackingClaim, InterventionMode: worldmachine.InterventionBaseline,
				CreatedAt: hTime.Add(-time.Hour), Horizon: hTime, JoinedEntities: []string{"entity:canary"},
			},
			Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.6, Horizon: hTime}},
		}); err != nil {
			t.Fatalf("M5: public canary Call: %v", err)
		}
		if _, err := wm.SettleAtHorizon(wmKernelContext(context.Background()), id, now); err != nil {
			t.Fatalf("M5: public canary settle: %v", err)
		}
	}
	snap = wmAUTAutoradioSnapshot(t, rt, progOwner, comp)
	rep, err := worldmachine.AnonAggregate(snap, worldmachine.AnonAggregateParams{Now: aggNow.Add(time.Minute), MinK: 5})
	if err != nil {
		t.Fatalf("M5: AnonAggregate: %v", err)
	}
	if rep.TotalSettledCount != 5 {
		t.Fatalf("M5: AnonAggregate TotalSettledCount = %d, want 5 (6 mirrored private forecasts leaked, or public canary dropped)", rep.TotalSettledCount)
	}
	for _, bucket := range rep.DeskClasses {
		if bucket.SettledCount > 5 {
			t.Fatalf("M5: AnonAggregate bucket leaked private counts: %+v", bucket)
		}
	}
}

// M6: L8/L9 isolation: Autopaper front refuses the desk:autoradio author/tags
// with ErrFrontReaderAttentionRefused, and mirrored events contribute 0
// outlets to Law L9 UnderlyingOutlets.
func TestAutoradioMirrorM6_L8FrontRefusalAndL9ZeroOutlets(t *testing.T) {
	rt, _ := radioRuntime(t, twoStoryScript())
	h := NewAPIHandler(rt)
	_, entries, claims, _ := runStretch(t, rt)
	comp := rt.cfg.ComputerID
	var claimID string
	for _, c := range claims {
		if c != "" {
			claimID = c
			break
		}
	}
	mustOps(t, h, phoneEnd(entries[1], "m6", "heard", "finished", 1)...)
	snap := wmAUTAutoradioSnapshot(t, rt, progOwner, comp)
	fcID := "wm:autoradio:fc:" + claimID
	fc, ok := snap.Events[fcID]
	if !ok {
		t.Fatalf("M6: forecast %s missing", fcID)
	}
	if !worldmachine.IsReaderAttentionScorer(fc.Envelope.AuthorEntityID, "", fc.Envelope.TopicTags) {
		t.Fatalf("M6: mirrored desk:autoradio author/tags not recognized as reader-attention: author=%q tags=%v", fc.Envelope.AuthorEntityID, fc.Envelope.TopicTags)
	}
	for _, id := range []string{
		fcID,
		"wm:autoradio:out:" + claimID,
		"wm:autoradio:score:" + claimID,
	} {
		if _, exists := snap.Events[id]; !exists {
			t.Fatalf("M6: mirrored event %s missing", id)
		}
		if uo := worldmachine.UnderlyingOutlets(snap, id); len(uo.Outlets) != 0 {
			t.Fatalf("M6: mirrored %s contributes L9 outlets: %v", id, uo.Outlets)
		}
	}

	// Build a real front forecast and prove both front-teaching paths refuse
	// the mirrored desk:autoradio author and tags with ErrFrontReaderAttentionRefused.
	wm := rt.store.WorldMachine(progOwner, comp)
	t0 := time.Now().UTC()
	if _, err := worldmachine.BootstrapNewsroomTree(wmKernelContext(context.Background()), wm, nil, t0); err != nil {
		t.Fatalf("M6: bootstrap newsroom: %v", err)
	}
	frontFc, err := worldmachine.RecordParentGroundForecast(wmKernelContext(context.Background()), wm, worldmachine.ParentGroundForecastInput{
		ForecastID: "wm:ground:front:m6-probe", ParentDeskID: worldmachine.NewsroomFrontEntityID,
		JoinedEntities: []string{"entity:m6_probe"}, Probability: 0.6, Horizon: t0.Add(time.Hour),
		CreatedAt: t0.Add(time.Second), Summary: "L8 isolation probe",
	})
	if err != nil {
		t.Fatalf("M6: RecordParentGroundForecast: %v", err)
	}
	if _, err := worldmachine.RecordFrontTeachingScore(wmKernelContext(context.Background()), wm, worldmachine.FrontTeachingScoreInput{
		ForecastEventID: frontFc.Envelope.ID, ScorerEntityID: fc.Envelope.AuthorEntityID,
		Direction: worldmachine.ScoreHostRule, Value: 0.9, TopicTags: fc.Envelope.TopicTags,
		CreatedAt: t0.Add(2 * time.Second),
	}); !errors.Is(err, worldmachine.ErrFrontReaderAttentionRefused) {
		t.Fatalf("M6: RecordFrontTeachingScore(desk:autoradio) = %v, want ErrFrontReaderAttentionRefused", err)
	}
	if err := wm.RecordScore(wmKernelContext(context.Background()), worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID: "wm:test:front-leak:m6", AuthorEntityID: fc.Envelope.AuthorEntityID,
			Stroke: worldmachine.StrokeTrust, Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingEvents,
			CreatedAt: t0.Add(2 * time.Second), TopicTags: fc.Envelope.TopicTags,
		},
		Payload: &worldmachine.EventPayload{Score: &worldmachine.ScoreSpec{
			ForecastEventID: frontFc.Envelope.ID, Direction: worldmachine.ScoreHostRule,
			ScorerEntityID: fc.Envelope.AuthorEntityID, SubjectEntityID: worldmachine.NewsroomFrontEntityID,
			Value: 0.9,
		}},
	}); !errors.Is(err, worldmachine.ErrFrontReaderAttentionRefused) {
		t.Fatalf("M6: direct RecordScore(desk:autoradio -> front) = %v, want ErrFrontReaderAttentionRefused", err)
	}
	// Story prominence never reads owner-private mirrored events: a mirrored
	// event tagged for a doc contributes no prominence.
	if sum := worldmachine.StoryProminenceScore(snap, "doc-private", t0); sum.HasProminence {
		t.Fatalf("M6: unexpected prominence for doc-private: %+v", sum)
	}
}

// M7: crash-restart (L6) safety: a fresh runtime over the same store and a
// repeated sweep are a pure idempotent scan of stored state and resume nothing.
func TestAutoradioMirrorM7_CrashRestartSweepIsPureIdempotentScan(t *testing.T) {
	rt, _ := radioRuntime(t, twoStoryScript())
	rt.cfg.ComputerID = "comp-m7"
	_, _, claims, _ := runStretch(t, rt)
	comp := rt.cfg.ComputerID
	var dueClaims []string
	for _, c := range claims {
		if c != "" {
			dueClaims = append(dueClaims, c)
		}
	}
	if len(dueClaims) == 0 {
		t.Fatal("M7: no claims")
	}
	claim := *getRecord(t, rt, dueClaims[0])
	now := wmAUTDeadline(t, claim).Add(time.Minute)

	// Crash/restart: a fresh runtime over the same store (no in-memory work).
	rt2 := testPeerRuntime(t, rt, rt.store)
	if rt2.cfg.ComputerID != comp {
		t.Fatalf("M7: peer computer = %q, want %q", rt2.cfg.ComputerID, comp)
	}
	before := wmAUTAutoradioSnapshot(t, rt2, progOwner, comp)

	first, err := rt2.SweepDueWorldMachineForecasts(context.Background(), progOwner, comp, now)
	if err != nil {
		t.Fatalf("M7: first sweep after restart: %v", err)
	}
	if len(first.Settled) != len(dueClaims) {
		t.Fatalf("M7: first sweep settled %d, want %d: %+v", len(first.Settled), len(dueClaims), first)
	}
	mid := wmAUTAutoradioSnapshot(t, rt2, progOwner, comp)
	// Pure scan: no new events and no outcome events created by the sweep.
	if len(mid.Events) != len(before.Events) {
		t.Fatalf("M7: sweep created events: %d -> %d", len(before.Events), len(mid.Events))
	}
	if outs := wmAUTAutoradioEventIDs(mid, "wm:autoradio:out:"); len(outs) != 0 {
		t.Fatalf("M7: sweep mirrored outcome events for unclosed entries: %v", outs)
	}
	for _, cid := range dueClaims {
		st, ok := mid.Settlements["wm:autoradio:fc:"+cid]
		if !ok || st.Verdict != worldmachine.VerdictLapsed {
			t.Fatalf("M7: %s settlement = %+v ok=%v, want lapsed", cid, st, ok)
		}
	}

	// A second restart + sweep finds nothing to settle and changes nothing.
	rt3 := testPeerRuntime(t, rt, rt.store)
	second, err := rt3.SweepDueWorldMachineForecasts(context.Background(), progOwner, comp, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("M7: second sweep: %v", err)
	}
	if len(second.Settled) != 0 {
		t.Fatalf("M7: repeated sweep re-settled %d forecasts: %+v", len(second.Settled), second)
	}
	after := wmAUTAutoradioSnapshot(t, rt3, progOwner, comp)
	if len(after.Events) != len(mid.Events) || len(after.Settlements) != len(mid.Settlements) {
		t.Fatalf("M7: repeated sweep changed store: events %d -> %d, settlements %d -> %d",
			len(mid.Events), len(after.Events), len(mid.Settlements), len(after.Settlements))
	}
}

// M8: concurrent entries in one 12h window never cross-settle. A heard witness
// for Entry A must not satisfy Entry B (skipped) or Entry C (unclosed) through
// a shared desk:autoradio entity, and no mirrored entity, source or event
// survives sanitizeSnapshotForAnonAggregate.
func TestM8_ConcurrentHeardAndSkippedEntriesNeverCrossSettle(t *testing.T) {
	rt, _ := radioRuntime(t, sixStories())
	h := NewAPIHandler(rt)
	t0 := time.Now().UTC()
	_, entries, claims, _ := runStretch(t, rt)
	comp := rt.cfg.ComputerID
	if len(entries) < 3 || len(claims) < 3 || claims[0] == "" || claims[1] == "" || claims[2] == "" {
		t.Fatalf("M8: need three forecast-bearing entries, got entries=%v claims=%v", entries, claims)
	}
	claimA, claimB, claimC := claims[0], claims[1], claims[2]

	// Listener hears Entry A at t0+2m.
	settleNow = func() time.Time { return t0.Add(2 * time.Minute) }
	defer func() { settleNow = time.Now }()
	opsA := phoneEnd(entries[0], "m8-a", "heard", "finished", 1)
	opsA[1]["ended"].(map[string]any)["at"] = t0.Add(2 * time.Minute).UTC().Format(time.RFC3339Nano)
	mustOps(t, h, opsA...)

	// Listener skips Entry B at t0+3m. Entry C is left unclosed.
	settleNow = func() time.Time { return t0.Add(3 * time.Minute) }
	opsB := phoneEnd(entries[1], "m8-b", "skipped", "skipped", 0)
	opsB[1]["ended"].(map[string]any)["at"] = t0.Add(3 * time.Minute).UTC().Format(time.RFC3339Nano)
	mustOps(t, h, opsB...)

	// Sweep at t0+13h: past every entry's 12h horizon.
	if _, err := rt.SweepDueWorldMachineForecasts(context.Background(), progOwner, comp, t0.Add(13*time.Hour)); err != nil {
		t.Fatalf("M8: sweep: %v", err)
	}
	snap := wmAUTAutoradioSnapshot(t, rt, progOwner, comp)

	want := []struct {
		name    string
		claimID string
		verdict worldmachine.SettlementVerdict
		witness string
	}{
		{"A heard", claimA, worldmachine.VerdictMet, "wm:autoradio:src:" + claimA},
		{"B skipped", claimB, worldmachine.VerdictLapsed, ""},
		{"C unclosed", claimC, worldmachine.VerdictLapsed, ""},
	}
	for _, w := range want {
		fcID := "wm:autoradio:fc:" + w.claimID
		st, ok := snap.Settlements[fcID]
		if !ok {
			t.Fatalf("M8: %s forecast %s not settled", w.name, fcID)
		}
		if st.Verdict != w.verdict || st.WitnessSourceID != w.witness {
			t.Fatalf("M8: %s settlement = verdict %q witness %q, want %q / %q",
				w.name, st.Verdict, st.WitnessSourceID, w.verdict, w.witness)
		}
		fc, ok := snap.Events[fcID]
		if !ok {
			t.Fatalf("M8: %s forecast %s missing", w.name, fcID)
		}
		wantEnt := "wm:autoradio:entry:" + w.claimID
		if len(fc.Envelope.JoinedEntities) != 1 || fc.Envelope.JoinedEntities[0] != wantEnt {
			t.Fatalf("M8: %s forecast joined entities = %v, want [%s]", w.name, fc.Envelope.JoinedEntities, wantEnt)
		}
		ent, ok := snap.Entities[wantEnt]
		if !ok || ent.ParentEntityID != "desk:autoradio" || ent.Kind != worldmachine.EntityTopic {
			t.Fatalf("M8: %s entry entity = %+v ok=%v", w.name, ent, ok)
		}
		if !worldmachine.IsOwnerPrivateEntity(ent) {
			t.Fatalf("M8: %s entry entity is not owner-private: %+v", w.name, ent)
		}
	}
	if srcA, ok := snap.Sources["wm:autoradio:src:"+claimA]; !ok ||
		len(srcA.Mentions) != 1 || srcA.Mentions[0] != "wm:autoradio:entry:"+claimA {
		t.Fatalf("M8: heard witness source A = %+v ok=%v", srcA, ok)
	}
	if _, hasB := snap.Sources["wm:autoradio:src:"+claimB]; hasB {
		t.Fatalf("M8: skipped entry B mirrored a witness source")
	}

	// The sanitized snapshot for anonymous aggregates strips every mirrored
	// entity, source and event (zero leakage).
	san := worldmachine.SanitizeSnapshotForAnonAggregate(snap)
	for id, ev := range san.Events {
		if strings.HasPrefix(id, "wm:autoradio:") || worldmachine.IsOwnerPrivateEvent(ev) {
			t.Fatalf("M8: mirrored event %s leaked into sanitized snapshot", id)
		}
	}
	for id := range san.Sources {
		if strings.HasPrefix(id, "wm:autoradio:") {
			t.Fatalf("M8: mirrored source %s leaked into sanitized snapshot", id)
		}
	}
	for id := range san.Entities {
		if id == "desk:autoradio" || strings.HasPrefix(id, "wm:autoradio:") {
			t.Fatalf("M8: mirrored entity %s leaked into sanitized snapshot", id)
		}
	}
	rep, err := worldmachine.AnonAggregate(snap, worldmachine.AnonAggregateParams{Now: t0.Add(13 * time.Hour), MinK: 5})
	if err != nil {
		t.Fatalf("M8: AnonAggregate: %v", err)
	}
	if rep.TotalSettledCount != 0 || len(rep.DeskClasses) != 0 {
		t.Fatalf("M8: AnonAggregate leaked mirrored settlements: %+v", rep)
	}
}
