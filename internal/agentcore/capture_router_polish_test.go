package agentcore

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Slice 3 pre-review polish: learning telemetry, incremental router fold,
// and safe newsroom ground forecast renewal.

func TestCaptureRouterLearningFoldIncrementalAndColdLoadsOnRestart(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, s := testRuntime(t)
	rt.SetCandidateJudge(judge)
	ctx := context.Background()
	owner, computer := "owner-router-fold", rt.TextureComputerID()

	var listed []string
	rt.routerLearningListHook = func(kind string) { listed = append(listed, kind) }

	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("c1", "First independent harbor report", "https://www.bbc.co.uk/news/1", ""),
	}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(listed, ","); got != "learning,corroboration" {
		t.Fatalf("first flush inbox lists = %q; want one cold load of learning and corroboration", got)
	}
	cold, records, attempts := rt.routerLearningCacheStatsForTest()
	if cold != 1 || records != 2 || attempts != 0 {
		t.Fatalf("cache after first flush cold=%d records=%d attempts=%d; want 1,2,0", cold, records, attempts)
	}

	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("c2", "Second distinct inland storm report", "https://www.dw.com/en/2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 {
		t.Fatalf("second flush re-listed inboxes %v; want no full store list", listed)
	}
	cold, records, attempts = rt.routerLearningCacheStatsForTest()
	if cold != 1 || records != 4 || attempts != 0 {
		t.Fatalf("cache after second flush cold=%d records=%d attempts=%d; want 1,4,0", cold, records, attempts)
	}

	if err := rt.appendCorroborationAttempt(ctx, owner, computer, CorroborationAttempt{
		AttemptID: "cache-attempt-1", EventID: "ev-cache", Lineage: "event:ev-cache", Purpose: "corroborate",
		State: types.CorroborationStateClaimed, SearchLineageID: "search:cache-attempt-1",
	}, "claim"); err != nil {
		t.Fatal(err)
	}
	if err := rt.appendCorroborationAttempt(ctx, owner, computer, CorroborationAttempt{
		AttemptID: "cache-attempt-1", EventID: "ev-cache", Lineage: "event:ev-cache", Purpose: "corroborate",
		State: types.CorroborationStateCompleted, SearchLineageID: "search:cache-attempt-1",
	}, "receipt"); err != nil {
		t.Fatal(err)
	}
	_, records, attempts = rt.routerLearningCacheStatsForTest()
	if records != 4 || attempts != 2 {
		t.Fatalf("incremental attempt append records=%d attempts=%d; want 4,2", records, attempts)
	}
	rt.routerLearningListHook = nil
	if got, err := rt.LearningRecords(ctx, owner, computer); err != nil || len(got) != 4 {
		t.Fatalf("store learning records = %d, %v; want 4", len(got), err)
	}

	// A fresh Runtime (restart) cold-loads persisted records and attempts.
	peer := testPeerRuntime(t, rt, s)
	peerRecords, peerAttempts, err := peer.routerLearningFold(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	if len(peerRecords) != 4 || len(peerAttempts) != 2 {
		t.Fatalf("fresh runtime fold records=%d attempts=%d; want 4,2", len(peerRecords), len(peerAttempts))
	}
	if peerAttempts[0].AttemptID != "cache-attempt-1" || peerAttempts[1].State != types.CorroborationStateCompleted {
		t.Fatalf("fresh runtime attempts = %+v; want persisted claim + receipt", peerAttempts)
	}
	cold, _, _ = peer.routerLearningCacheStatsForTest()
	if cold != 1 {
		t.Fatalf("fresh runtime cold loads = %d; want 1", cold)
	}
}

func TestCaptureRouterRecordsSourceOriginLeadTelemetry(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{
		"Second report of the quake": {target: "First report of the quake"},
	}}
	rt, owner, computer := eventRuntime(t, judge)
	ctx := context.Background()
	t0 := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Second)
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		{Item: sourcegraph.CapturedItem{CaptureID: "tel1", Title: "First report of the quake", URL: "https://www.bbc.co.uk/news/1"}, SourceID: "src-bbc", At: t0},
		{Item: sourcegraph.CapturedItem{CaptureID: "tel2", Title: "Second report of the quake", URL: "https://www.dw.com/en/2"}, SourceID: "src-dw", At: t0.Add(30 * time.Second)},
	}); err != nil {
		t.Fatal(err)
	}
	recs := routerLearningRecords(t, rt, owner, computer)
	var forecast, outcome *LearningRecord
	for i := range recs {
		if recs[i].Action != captureRouteOpen {
			continue
		}
		if recs[i].Stroke == types.LearningStrokeForecast {
			forecast = &recs[i]
		}
		if recs[i].Stroke == types.LearningStrokeOutcome {
			outcome = &recs[i]
		}
	}
	if forecast == nil || outcome == nil {
		t.Fatalf("missing open forecast/outcome: %+v", recs)
	}
	for _, rec := range []*LearningRecord{forecast, outcome} {
		if rec.SourceID != "src-bbc" || rec.OriginRank != 2 || math.Abs(rec.LeadSeconds-30) > 0.001 {
			t.Fatalf("telemetry = source=%q rank=%d lead=%v; want src-bbc,2,30", rec.SourceID, rec.OriginRank, rec.LeadSeconds)
		}
	}
}

func TestResearchGapLearningRecordsRunCallTelemetry(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-research-telemetry", rt.cfg.ComputerID
	doc := openStoryOf(t, rt.store, owner, computer, "cell-1:cast:c1", "Dock strike", "Whether the dock strike ends", "", []string{"c1"}, time.Now().UTC().Add(-time.Minute))
	run := provenanceRun(t, s, types.RunRecord{RunID: "run-research-tel", AgentID: "research:" + doc, ChannelID: doc, OwnerID: owner,
		AgentProfile: "research", AgentRole: "research"})
	appendServed(t, s, run, types.ModelServedRecord{SelectedProvider: "opencode-go", SelectedModel: "deepseek-v4.1-flash",
		Models: []types.ModelServedUsage{{Provider: "opencode-go", Model: "deepseek-v4.1-flash", Calls: 2, InputTokens: 1200, CachedInputTokens: 400}}})
	payload, _ := json.Marshal(map[string]any{"type": "loop.progress", "phase": "tool_loop", "provider_call_ms": 250})
	if err := s.AppendEvent(ctx, &types.EventRecord{EventID: "ev-tel-progress", RunID: run.RunID, AgentID: run.AgentID, OwnerID: owner,
		Timestamp: time.Now().UTC(), Kind: types.EventRunProgress, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	packet := `{"summary":"found","claims":[{"text":"The strike ended Tuesday","sources":["https://www.reuters.com/dock"]}],"sources":[{"source_id":"s1","target":{"kind":"web_url","uri":"https://www.reuters.com/dock","capture_id":"cap-r1"}}]}`
	rt.recordResearchOutcome(ctx, owner, computer, doc, run.RunID, "", packet, true, "research-report-tel")
	recs, err := rt.LearningRecords(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	var outcome *LearningRecord
	for i := range recs {
		if recs[i].Action == "cast_research" && recs[i].Stroke == types.LearningStrokeOutcome && strings.HasPrefix(recs[i].DecisionID, "research-outcome:") {
			outcome = &recs[i]
		}
	}
	if outcome == nil {
		t.Fatalf("no research outcome: %+v", recs)
	}
	if outcome.Provider != "opencode-go" || outcome.Model != "deepseek-v4.1-flash" || outcome.InputTokens != 1200 || outcome.CachedTokens != 400 || outcome.CallMs != 250 {
		t.Fatalf("research outcome telemetry = provider=%q model=%q input=%d cached=%d call_ms=%d", outcome.Provider, outcome.Model, outcome.InputTokens, outcome.CachedTokens, outcome.CallMs)
	}
}

func groundForecastsOf(snap *worldmachine.Snapshot) map[string]worldmachine.Event {
	out := map[string]worldmachine.Event{}
	for id, ev := range snap.Events {
		if ev.Payload != nil && ev.Payload.Claim != nil && ev.Payload.Claim.TargetKind == worldmachine.NewsroomGroundTargetKind {
			out[id] = ev
		}
	}
	return out
}

func TestNewsroomGroundForecastsCoverBeatTopicsWithSafePrior(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm-ground-topics", rt.TextureComputerID()
	if _, err := rt.BootstrapNewsroomTree(ctx, owner, computer, []worldmachine.NewsroomBeatSpec{
		{Slug: "energy", Label: "Energy", TopicEntities: []string{"entity:ercot"}},
		{Slug: "ai", Label: "AI", TopicEntities: []string{"entity:openai"}},
		{Slug: "seed-only", Label: "Seed Only", TopicEntities: []string{"entity:seedtopic"}},
	}); err != nil {
		t.Fatal(err)
	}
	wm := rt.store.WorldMachine(owner, computer)
	wmCtx := wmKernelContext(ctx)
	now := time.Now().UTC()
	if _, err := worldmachine.RegisterNewsroomStory(wmCtx, wm, "doc-energy-active", "energy", "ERCOT active story", now); err != nil {
		t.Fatal(err)
	}
	if _, err := worldmachine.RegisterNewsroomStory(wmCtx, wm, "doc-ai-active", "ai", "OpenAI active story", now); err != nil {
		t.Fatal(err)
	}
	rt.ensureNewsroomGroundForecasts(ctx, owner, computer, now)
	snap, err := wm.Snapshot(wmCtx)
	if err != nil {
		t.Fatal(err)
	}
	forecasts := groundForecastsOf(snap)
	if len(forecasts) != 3 {
		t.Fatalf("ground forecasts = %d; want front + 2 active beats (seed beat stays unpromoted)", len(forecasts))
	}
	sawBeatEnergy, sawBeatAI, sawFront := false, false, false
	for _, ev := range forecasts {
		joined := strings.Join(normalizeIDList(ev.Envelope.JoinedEntities), ",")
		if strings.Contains(joined, worldmachine.CorpusEntityID) || strings.Contains(joined, worldmachine.NewsroomFrontEntityID) {
			t.Fatalf("ground forecast %s joined non-topical fallback %q", ev.Envelope.ID, joined)
		}
		switch ev.Envelope.AuthorEntityID {
		case worldmachine.NewsroomBeatEntityID("energy"):
			sawBeatEnergy = joined == "entity:ercot"
		case worldmachine.NewsroomBeatEntityID("ai"):
			sawBeatAI = joined == "entity:openai"
		case worldmachine.NewsroomBeatEntityID("seed-only"):
			t.Fatalf("seed beat must not receive its own ground forecast: %+v", ev)
		case worldmachine.NewsroomFrontEntityID:
			sawFront = joined == "entity:ercot,entity:openai,entity:seedtopic"
		}
		if ev.Payload.Claim.Probability <= 0.62 {
			t.Fatalf("ground prior probability = %v; routine mention would storm (>0.35 surprise)", ev.Payload.Claim.Probability)
		}
		if surprise := worldmachine.ComputeSurpriseMagnitude(ev.Payload.Claim.Probability, worldmachine.CollisionAdds, 0.25); surprise >= worldmachine.DefaultSurpriseThreshold {
			t.Fatalf("default prior surprise = %v >= %v", surprise, worldmachine.DefaultSurpriseThreshold)
		}
	}
	if !sawBeatEnergy || !sawBeatAI || !sawFront {
		t.Fatalf("ground forecasts missing beat/front topical coverage: energy=%v ai=%v front=%v forecasts=%+v", sawBeatEnergy, sawBeatAI, sawFront, forecasts)
	}
}

func TestNewsroomGroundForecastSweepRenewsExpiredAndDoesNotStorm(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm-ground-sweep", rt.TextureComputerID()
	rt.selfdevRouteOwnerID = owner
	if _, err := rt.BootstrapNewsroomTree(ctx, owner, computer, []worldmachine.NewsroomBeatSpec{
		{Slug: "energy", Label: "Energy", TopicEntities: []string{"entity:ercot"}},
	}); err != nil {
		t.Fatal(err)
	}
	wm := rt.store.WorldMachine(owner, computer)
	wmCtx := wmKernelContext(ctx)
	if _, err := worldmachine.RegisterNewsroomStory(wmCtx, wm, "doc-energy-sweep", "energy", "ERCOT sweep story", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	rt.ensureNewsroomGroundForecasts(ctx, owner, computer, time.Now().UTC())
	snapBefore, err := wm.Snapshot(wmCtx)
	if err != nil {
		t.Fatal(err)
	}
	before := groundForecastsOf(snapBefore)
	if len(before) == 0 {
		t.Fatal("bootstrap recorded no ground forecasts")
	}
	var oldID string
	var oldHorizon time.Time
	for id, ev := range before {
		if ev.Envelope.AuthorEntityID == worldmachine.NewsroomBeatEntityID("energy") {
			oldID = id
			oldHorizon = ev.EffectiveHorizon()
		}
	}
	if oldID == "" || oldHorizon.IsZero() {
		t.Fatalf("no energy beat ground forecast in %+v", before)
	}

	// A routine single mention against the default prior must not cast.
	now := time.Now().UTC()
	rt.ingestCapturesWorldMachine(ctx, owner, computer, "rss:reuters", []sourcegraph.CapturedItem{{
		CaptureID: "cap-routine-ercot", URL: "https://www.reuters.com/energy/ercot-routine",
		Title: "ERCOT issues routine seasonal grid notice", Summary: "ERCOT published its routine seasonal grid outlook.", Outlet: "reuters.com",
	}})
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatal(err)
	}
	snapAfterMention, err := wm.Snapshot(wmCtx)
	if err != nil {
		t.Fatal(err)
	}
	src, ok := snapAfterMention.Sources[worldmachine.CaptureSourceID("cap-routine-ercot")]
	if !ok || !containsString(src.Mentions, "entity:ercot") {
		t.Fatalf("routine capture source mentions = %+v; want entity:ercot to exercise the mention path", src)
	}
	if casts := worldmachine.EvaluateSurpriseRouting(snapAfterMention, worldmachine.SurpriseCastOptions{}); len(casts) != 0 {
		t.Fatalf("routine mention against default prior produced surprise casts: %+v", casts)
	}

	// Expire the old forecast: the sweep settles due forecasts and renews an
	// active ground prior over the beat's topical entity.
	renewAt := oldHorizon.Add(time.Hour)
	if renewAt.Before(now.Add(time.Minute)) {
		renewAt = now.Add(72 * time.Hour)
	}
	if _, err := rt.runWMHorizonSweepPass(ctx, renewAt); err != nil {
		t.Fatalf("sweep renewal pass: %v", err)
	}
	snapRenewed, err := wm.Snapshot(wmCtx)
	if err != nil {
		t.Fatal(err)
	}
	if st, settled := snapRenewed.Settlements[oldID]; !settled || st.Verdict == "" {
		t.Fatalf("expired ground forecast %s not settled: %+v", oldID, st)
	}
	renewed := groundForecastsOf(snapRenewed)
	foundRenewal := false
	for id, ev := range renewed {
		if id == oldID {
			continue
		}
		if ev.Envelope.AuthorEntityID == worldmachine.NewsroomBeatEntityID("energy") &&
			strings.Join(normalizeIDList(ev.Envelope.JoinedEntities), ",") == "entity:ercot" &&
			ev.EffectiveHorizon().After(renewAt) {
			foundRenewal = true
		}
	}
	if !foundRenewal {
		t.Fatalf("sweep did not renew expired energy ground forecast at %v; forecasts=%+v", renewAt, renewed)
	}
	// A repeat sweep inside the renewed horizon appends nothing.
	if _, err := rt.runWMHorizonSweepPass(ctx, renewAt.Add(time.Minute)); err != nil {
		t.Fatalf("repeat sweep: %v", err)
	}
	snapAgain, err := wm.Snapshot(wmCtx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapAgain.Events) != len(snapRenewed.Events) {
		t.Fatalf("repeat sweep appended events: %d -> %d", len(snapRenewed.Events), len(snapAgain.Events))
	}
}
