package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Failure list for K15 slice 3b at the runtime seam, written before the
// implementation (the worldmachine package carries the detector tests):
//
//   H1. POST /api/worldmachine/beats must append, for every seeded beat, one
//       seed lifecycle event and one value forecast; a repeated POST must add
//       nothing, and must never demote a beat that has already become active.
//   H2. /api/worldmachine/tree must carry lifecycle, beat_origin,
//       wake_eligible (false when dormant) and folded_story_count as additive
//       JSON, with wake_eligible absent on non-beat nodes.
//   H3. Runtime.RunNewsroomBeatLifecycleSweep folds quiet seeded beats and
//       promotes split-grade clusters from stored state alone; a second run
//       appends nothing (Law L6: a scan, never a resume).
//   H4. Provider backoff reported by the runtime's backoff reader defers the
//       split (nothing written); the next sweep without backoff promotes it.
//       The default reader is a learned refusal (an unexpired WM CI schedule
//       BackoffUntil), never a count or a cap.
//   H5. The periodic horizon-sweep pass runs the lifecycle sweep after
//       settling due forecasts, for every known owner with a newsroom tree,
//       and starts nothing at boot.

func findAgentcoreBeatNode(nodes []worldmachine.NewsroomNodeView, entityID string) *worldmachine.NewsroomNodeView {
	for i := range nodes {
		if nodes[i].EntityID == entityID {
			return &nodes[i]
		}
		if found := findAgentcoreBeatNode(nodes[i].SubBeats, entityID); found != nil {
			return found
		}
	}
	return nil
}

func TestWorldMachineBeatsSeedRouteAuthValidationAndIdempotency(t *testing.T) {
	rt, _ := testRuntime(t)
	api := &APIHandler{rt: rt}
	ctx := context.Background()
	owner := "owner-wm-beats-seed"
	otherOwner := "owner-wm-beats-other"
	computer := rt.TextureComputerID()

	validBody := `{"beats":[{"slug":"ai","topic_entities":["entity:ai_general"],"topic_tags":["ai-general"]},{"slug":"ai/multi-agent-systems","topic_entities":["entity:mas_general"]},{"slug":"ai/multi-agent-systems/choir","topic_entities":["entity:choir_agents"],"topic_tags":["choir"]}],"origin":"owner_seed","seed_ref":"owner-act-seed-1"}`

	post := func(ownerID, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/worldmachine/beats", strings.NewReader(body))
		if ownerID != "" {
			req.Header.Set("X-Authenticated-User", ownerID)
		}
		rec := httptest.NewRecorder()
		api.HandleWorldMachineBeats(rec, req)
		return rec
	}
	getTree := func(ownerID string) worldmachine.NewsroomTreeView {
		req := httptest.NewRequest(http.MethodGet, "/api/worldmachine/tree", nil)
		req.Header.Set("X-Authenticated-User", ownerID)
		rec := httptest.NewRecorder()
		api.HandleWorldMachineTree(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET tree owner=%s code=%d body=%s", ownerID, rec.Code, rec.Body.String())
		}
		var out struct {
			Tree worldmachine.NewsroomTreeView `json:"tree"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode tree: %v", err)
		}
		return out.Tree
	}

	// Unauthenticated caller -> 401.
	if rec := post("", validBody); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated POST /api/worldmachine/beats = %d, want 401", rec.Code)
	}
	// Non-POST -> 405.
	reqGet := httptest.NewRequest(http.MethodGet, "/api/worldmachine/beats", nil)
	reqGet.Header.Set("X-Authenticated-User", owner)
	recGet := httptest.NewRecorder()
	api.HandleWorldMachineBeats(recGet, reqGet)
	if recGet.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/worldmachine/beats = %d, want 405", recGet.Code)
	}

	// Invalid requests refuse cleanly and register nothing.
	badCases := []struct {
		name string
		body string
		want int
	}{
		{"empty beats", `{"beats":[]}`, http.StatusBadRequest},
		{"path traversal", `{"beats":[{"slug":"../escape"}]}`, http.StatusBadRequest},
		{"depth five", `{"beats":[{"slug":"a/b/c/d/e"}]}`, http.StatusBadRequest},
		{"front reserved", `{"beats":[{"slug":"front"}]}`, http.StatusBadRequest},
		{"offbeats reserved", `{"beats":[{"slug":"offbeats"}]}`, http.StatusBadRequest},
		{"unknown field", `{"beats":[{"slug":"ai"}],"bogus":true}`, http.StatusBadRequest},
		{"invalid origin", `{"beats":[{"slug":"ai"}],"origin":"emergent"}`, http.StatusBadRequest},
		{"empty body", ``, http.StatusBadRequest},
		{"malformed JSON", `{"beats":[`, http.StatusBadRequest},
		{"oversize body", `{"beats":[{"slug":"ai"}],"pad":"` + strings.Repeat("x", 70<<10) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := post(owner, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("POST body %q = %d, want %d (body=%s)", tc.body, rec.Code, tc.want, rec.Body.String())
			}
		})
	}
	if tree := getTree(owner); tree.TotalBeats != 0 || len(tree.Beats) != 0 {
		t.Fatalf("invalid seed requests created beats: total=%d beats=%+v", tree.TotalBeats, tree.Beats)
	}

	// Valid seed route creates only the sparse spine (front + offbeats + 3 beats).
	rec := post(owner, validBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid POST /api/worldmachine/beats = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var resp struct {
		ComputerID        string   `json:"computer_id"`
		Origin            string   `json:"origin"`
		RegisteredBeatIDs []string `json:"registered_beat_ids"`
		Tree              struct {
			Bootstrapped bool     `json:"bootstrapped"`
			TotalBeats   int      `json:"total_beats"`
			TotalStories int      `json:"total_stories"`
			TotalNodes   int      `json:"total_nodes"`
			BeatIDs      []string `json:"beat_ids"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode seed response: %v (%s)", err, rec.Body.String())
	}
	wantBeats := []string{
		worldmachine.NewsroomBeatEntityID("ai"),
		worldmachine.NewsroomBeatEntityID("ai/multi-agent-systems"),
		worldmachine.NewsroomBeatEntityID("ai/multi-agent-systems/choir"),
	}
	if resp.ComputerID != computer || resp.Origin != string(worldmachine.BeatOriginOwnerSeed) {
		t.Fatalf("seed response header fields = computer=%q origin=%q, want %q / owner_seed", resp.ComputerID, resp.Origin, computer)
	}
	if len(resp.RegisteredBeatIDs) != 3 || len(resp.Tree.BeatIDs) != 3 || resp.Tree.TotalBeats != 3 || resp.Tree.TotalStories != 0 || !resp.Tree.Bootstrapped {
		t.Fatalf("unexpected seed response: %+v", resp)
	}
	for i, want := range wantBeats {
		if resp.RegisteredBeatIDs[i] != want || resp.Tree.BeatIDs[i] != want {
			t.Fatalf("registered/beat ids = %v / %v, want %v", resp.RegisteredBeatIDs, resp.Tree.BeatIDs, wantBeats)
		}
	}
	// Only front, offbeats and the 3 seeded beat entities exist: zero siblings.
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	beatCount := 0
	for id := range snap.Entities {
		if worldmachine.IsNewsroomBeat(id) {
			beatCount++
		}
		if strings.HasPrefix(id, "desk:newsroom:beat:ai/robotics") {
			t.Fatalf("seed route created a sibling beat %s", id)
		}
	}
	if beatCount != 3 {
		t.Fatalf("snapshot beat count = %d, want 3", beatCount)
	}
	leafEnt := snap.Entities[worldmachine.NewsroomBeatEntityID("ai/multi-agent-systems/choir")]
	if leafEnt.Metadata[worldmachine.NewsroomBeatOriginKey] != string(worldmachine.BeatOriginOwnerSeed) ||
		leafEnt.Metadata[worldmachine.NewsroomSeedRefKey] != "owner-act-seed-1" {
		t.Fatalf("seeded leaf metadata = %+v, want beat_origin=owner_seed seed_ref=owner-act-seed-1", leafEnt.Metadata)
	}

	// Tree view carries lifecycle + origin derived fields through the bounded encoder.
	tree := getTree(owner)
	if tree.TotalBeats != 3 {
		t.Fatalf("tree total_beats = %d, want 3", tree.TotalBeats)
	}
	leafNode := findAgentcoreBeatNode(tree.Beats, worldmachine.NewsroomBeatEntityID("ai/multi-agent-systems/choir"))
	if leafNode == nil {
		t.Fatalf("leaf beat missing from tree: %+v", tree.Beats)
	}
	if leafNode.Lifecycle != worldmachine.BeatLifecycleSeed || leafNode.BeatOrigin != worldmachine.BeatOriginOwnerSeed {
		t.Fatalf("leaf view lifecycle=%q origin=%q, want seed/owner_seed", leafNode.Lifecycle, leafNode.BeatOrigin)
	}

	// Repeat POST is strictly idempotent (same ids, still 3 beats).
	recAgain := post(owner, validBody)
	if recAgain.Code != http.StatusOK {
		t.Fatalf("second POST /api/worldmachine/beats = %d body=%s", recAgain.Code, recAgain.Body.String())
	}
	var respAgain struct {
		RegisteredBeatIDs []string `json:"registered_beat_ids"`
		Tree              struct {
			TotalBeats int `json:"total_beats"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(recAgain.Body.Bytes(), &respAgain); err != nil {
		t.Fatalf("decode repeat seed response: %v", err)
	}
	if len(respAgain.RegisteredBeatIDs) != 3 || respAgain.Tree.TotalBeats != 3 {
		t.Fatalf("repeat seed response not idempotent: %+v", respAgain)
	}
	snapAfter, err := rt.store.WorldMachine(owner, computer).Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot after repeat: %v", err)
	}
	beatCount = 0
	for id := range snapAfter.Entities {
		if worldmachine.IsNewsroomBeat(id) {
			beatCount++
		}
	}
	if beatCount != 3 {
		t.Fatalf("repeat seed changed beat count to %d, want 3", beatCount)
	}

	// Owner binding: another owner sees an empty unbootstrapped tree.
	if otherTree := getTree(otherOwner); otherTree.TotalBeats != 0 || otherTree.Bootstrapped {
		t.Fatalf("other owner tree leaked beats: %+v", otherTree)
	}
}

func TestWorldMachineStoryOpenResolvesSeededBeatWithoutSiblings(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner := "owner-wm-story-resolve"
	computer := rt.TextureComputerID()
	t0 := time.Date(2026, 12, 19, 13, 0, 0, 0, time.UTC)

	for _, spec := range []worldmachine.NewsroomBeatSpec{
		{Slug: "ai", Label: "AI", TopicEntities: []string{"entity:ai_general"}, TopicTags: []string{"ai-general"}, BeatOrigin: worldmachine.BeatOriginOwnerSeed},
		{Slug: "ai/multi-agent-systems", Label: "Multi-Agent Systems", TopicEntities: []string{"entity:mas_general"}, BeatOrigin: worldmachine.BeatOriginOwnerSeed},
		{Slug: "ai/multi-agent-systems/choir", Label: "Choir", TopicEntities: []string{"entity:choir_agents"}, TopicTags: []string{"choir"}, BeatOrigin: worldmachine.BeatOriginOwnerSeed},
	} {
		if _, err := rt.RegisterNewsroomBeat(ctx, owner, computer, spec, t0); err != nil {
			t.Fatalf("RegisterNewsroomBeat %s: %v", spec.Slug, err)
		}
	}
	wm := rt.store.WorldMachine(owner, computer)
	for _, src := range []struct {
		capID  string
		entity string
	}{
		{"cap-choir-resolve", "entity:choir_agents"},
		{"cap-ai-resolve", "entity:ai_general"},
		{"cap-none-resolve", "entity:unmatched_xyz"},
	} {
		if err := wm.Arrive(ctx, worldmachine.Source{
			ID:              worldmachine.CaptureSourceID(src.capID),
			ArrivedAt:       t0,
			BodyRef:         "capture:" + src.capID,
			OriginPublisher: "reuters.com",
			Mentions:        []string{src.entity},
		}); err != nil {
			t.Fatalf("Arrive capture %s: %v", src.capID, err)
		}
	}

	reqFields := &types.RequestFields{
		PSuccess:   wmTestFloat(0.8),
		Weight:     wmTestFloat(0.3),
		Settlement: types.SettlementRecipient,
	}
	openStory := func(cellID, statement string) string {
		t.Helper()
		r, cctx := wmTestReduction(rt, agentprofile.Management, deskmanifest.AdmitterInbox(owner), owner, computer, cellID)
		var receipt ReductionReceipt
		rest, err := r.commitRecordsRoute(r.declareWriter(cctx), []yaegikernel.StagedIntent{{
			LocalID:   "open-" + cellID,
			Kind:      yaegikernel.IntentCast,
			ToDesk:    types.StoryOpenInbox(),
			Objective: "Story " + cellID,
			Statement: statement,
			Req:       reqFields,
		}}, &receipt)
		if err != nil || len(rest) != 0 || len(receipt.Intents) != 1 {
			t.Fatalf("commitRecordsRoute %s: rest=%v receipt=%+v err=%v", cellID, rest, receipt, err)
		}
		docID := strings.TrimPrefix(receipt.Intents[0].Inbox, deskmanifest.DocumentCustodianName()+":")
		if docID == "" || docID == "new" {
			t.Fatalf("unexpected docID %q from receipt %+v", docID, receipt.Intents[0])
		}
		return docID
	}
	storyParent := func(docID string) string {
		t.Helper()
		snap, err := wm.Snapshot(ctx)
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		ent, ok := snap.Entities[worldmachine.NewsroomStoryEntityID(docID)]
		if !ok {
			t.Fatalf("story entity %s missing", docID)
		}
		return ent.ParentEntityID
	}

	choirParent := worldmachine.NewsroomBeatEntityID("ai/multi-agent-systems/choir")
	aiParent := worldmachine.NewsroomBeatEntityID("ai")

	// 1. Choir capture mention resolves deep into sparse seeded leaf.
	docChoir := openStory("cell-resolve-choir", `{"captures":["cap-choir-resolve"],"main_point":"Choir agents coordinate on a shared protocol","hypotheses":[{"statement":"s","probability":0.5}]}`)
	if got := storyParent(docChoir); got != choirParent {
		t.Fatalf("choir story parent = %q, want %q", got, choirParent)
	}
	// 2. Generic ai capture attaches to ai without creating a sibling beat.
	docAI := openStory("cell-resolve-ai", `{"captures":["cap-ai-resolve"],"main_point":"General AI capacity planning story","hypotheses":[{"statement":"s","probability":0.5}]}`)
	if got := storyParent(docAI); got != aiParent {
		t.Fatalf("generic ai story parent = %q, want %q", got, aiParent)
	}
	// 3. Unmatched capture routes to offbeats.
	docNone := openStory("cell-resolve-none", `{"captures":["cap-none-resolve"],"main_point":"Completely unrelated story topic","hypotheses":[{"statement":"s","probability":0.5}]}`)
	if got := storyParent(docNone); got != worldmachine.NewsroomOffbeatsEntityID {
		t.Fatalf("unmatched story parent = %q, want offbeats", got)
	}
	// 4. Explicit beat_slug on Cast still takes precedence over the capture resolver.
	docExplicit := openStory("cell-resolve-explicit", `{"beat_slug":"ai","captures":["cap-choir-resolve"],"main_point":"Explicit beat wins over resolver","hypotheses":[{"statement":"s","probability":0.5}]}`)
	if got := storyParent(docExplicit); got != aiParent {
		t.Fatalf("explicit beat_slug story parent = %q, want %q", got, aiParent)
	}
	// 5. Tag-only story metadata resolves through subtree tags.
	docTag := openStory("cell-resolve-tag", `{"topic_tags":["choir"],"main_point":"Story carrying only the choir tag","hypotheses":[{"statement":"s","probability":0.5}]}`)
	if got := storyParent(docTag); got != choirParent {
		t.Fatalf("tag-resolved story parent = %q, want %q", got, choirParent)
	}

	// No sibling beat was created: exactly the 3 seeded beats.
	tree, err := rt.WorldMachineNewsroomTree(ctx, owner, computer)
	if err != nil {
		t.Fatalf("WorldMachineNewsroomTree: %v", err)
	}
	if tree.TotalBeats != 3 {
		t.Fatalf("tree total_beats = %d, want 3 (no siblings)", tree.TotalBeats)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot final: %v", err)
	}
	for id := range snap.Entities {
		if strings.HasPrefix(id, "desk:newsroom:beat:ai/robotics") {
			t.Fatalf("story open minted sibling beat %s", id)
		}
	}
	if tree.TotalStories != 5 {
		t.Fatalf("tree total_stories = %d, want 5", tree.TotalStories)
	}
	leafNode := findAgentcoreBeatNode(tree.Beats, choirParent)
	if leafNode == nil || len(leafNode.Stories) != 2 {
		t.Fatalf("leaf beat stories = %+v, want 2 (choir capture + tag story)", leafNode)
	}
}

func wmCountEventsTagged(snap *worldmachine.Snapshot, tag string) int {
	n := 0
	for _, ev := range snap.Events {
		for _, tg := range ev.Envelope.TopicTags {
			if tg == tag {
				n++
				break
			}
		}
	}
	return n
}

func postWMBeatSeed(t *testing.T, api *APIHandler, owner, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/worldmachine/beats", strings.NewReader(body))
	req.Header.Set("X-Authenticated-User", owner)
	rec := httptest.NewRecorder()
	api.HandleWorldMachineBeats(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/worldmachine/beats = %d body=%s", rec.Code, rec.Body.String())
	}
	return rec
}

const wmSeedSpineBody = `{"beats":[{"slug":"ai","topic_entities":["entity:ai_general"]},{"slug":"ai/multi-agent-systems","topic_entities":["entity:mas_general"]},{"slug":"ai/multi-agent-systems/choir","topic_entities":["entity:choir_agents"],"topic_tags":["choir"]}],"origin":"owner_seed","seed_ref":"owner-act-seed-1"}`

func TestWorldMachineBeatsSeedRouteRecordsSeedLifecycleAndValueForecastIdempotently(t *testing.T) {
	rt, _ := testRuntime(t)
	api := &APIHandler{rt: rt}
	ctx := context.Background()
	owner := "owner-wm-beats-lifecycle"
	computer := rt.TextureComputerID()

	postWMBeatSeed(t, api, owner, wmSeedSpineBody)
	wm := rt.store.WorldMachine(owner, computer)
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if n := wmCountEventsTagged(snap, "lifecycle:seed"); n != 3 {
		t.Fatalf("seed lifecycle events = %d, want 3", n)
	}
	if n := wmCountEventsTagged(snap, worldmachine.NewsroomBeatValueTag); n != 3 {
		t.Fatalf("value forecasts = %d, want 3", n)
	}
	// Lifecycle events are authored by the parent desk and carry no citations.
	leaf := worldmachine.NewsroomBeatEntityID("ai/multi-agent-systems/choir")
	life := snap.Events[worldmachine.NewsroomBeatLifecycleEventID(leaf, worldmachine.BeatLifecycleSeed, "seed")]
	if life.Envelope.AuthorEntityID != worldmachine.NewsroomBeatEntityID("ai/multi-agent-systems") {
		t.Fatalf("seed lifecycle author = %q, want the parent beat", life.Envelope.AuthorEntityID)
	}
	if len(snap.Citations) != 0 {
		t.Fatalf("seeding wrote %d citations", len(snap.Citations))
	}

	// Repeat POST adds nothing.
	postWMBeatSeed(t, api, owner, wmSeedSpineBody)
	snap2, _ := wm.Snapshot(ctx)
	if len(snap2.Events) != len(snap.Events) {
		t.Fatalf("repeat seed appended events: %d -> %d", len(snap.Events), len(snap2.Events))
	}

	// A beat that already became active is never demoted by a re-seed.
	ai := worldmachine.NewsroomBeatEntityID("ai")
	if _, err := worldmachine.RecordBeatLifecycle(ctx, wm, worldmachine.BeatLifecycleInput{BeatID: ai, State: worldmachine.BeatLifecycleActive, WindowBucket: "w1", At: time.Now().UTC().Add(time.Second)}); err != nil {
		t.Fatalf("RecordBeatLifecycle active: %v", err)
	}
	postWMBeatSeed(t, api, owner, wmSeedSpineBody)
	snap3, _ := wm.Snapshot(ctx)
	if got := worldmachine.BeatLifecycle(snap3, ai); got != worldmachine.BeatLifecycleActive {
		t.Fatalf("re-seed demoted an active beat to %q", got)
	}

	// Tree JSON: additive lifecycle fields on beats only.
	req := httptest.NewRequest(http.MethodGet, "/api/worldmachine/tree", nil)
	req.Header.Set("X-Authenticated-User", owner)
	rec := httptest.NewRecorder()
	api.HandleWorldMachineTree(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("tree = %d", rec.Code)
	}
	var raw struct {
		Tree struct {
			Front map[string]any   `json:"front"`
			Beats []map[string]any `json:"beats"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, has := raw.Tree.Front["wake_eligible"]; has {
		t.Fatalf("front node carries wake_eligible: %v", raw.Tree.Front)
	}
	if len(raw.Tree.Beats) != 1 {
		t.Fatalf("top-level beats = %d, want 1", len(raw.Tree.Beats))
	}
	top := raw.Tree.Beats[0]
	if top["lifecycle"] != "active" || top["beat_origin"] != "owner_seed" || top["wake_eligible"] != true {
		t.Fatalf("top beat JSON = %v", top)
	}
}

func seedWMSpineForSweep(t *testing.T, api *APIHandler, owner string) {
	t.Helper()
	postWMBeatSeed(t, api, owner, wmSeedSpineBody)
}

func ingestWMSwarmCluster(t *testing.T, rt *Runtime, owner string, n int, start time.Time) {
	t.Helper()
	wm := rt.store.WorldMachine(owner, rt.TextureComputerID())
	for i := 0; i < n; i++ {
		if _, err := worldmachine.IngestCapture(context.Background(), wm, worldmachine.CaptureIngestInput{
			CaptureID: fmt.Sprintf("cap-swarm-%d", i), URL: fmt.Sprintf("https://%s/swarm-%d", []string{"reuters.com", "apnews.com"}[i%2], i),
			Title: "swarm", Summary: "swarm", OriginPublisher: []string{"reuters.com", "apnews.com"}[i%2],
			ArrivedAt: start.Add(time.Duration(i) * time.Hour), Mentions: []string{"entity:ai_general", "entity:swarm_robotics"},
		}); err != nil {
			t.Fatalf("IngestCapture: %v", err)
		}
	}
}

func TestRuntimeNewsroomBeatLifecycleSweepFoldsPromotesDefersAndIsIdempotent(t *testing.T) {
	rt, _ := testRuntime(t)
	api := &APIHandler{rt: rt}
	ctx := context.Background()
	owner := "owner-wm-beats-sweep"
	computer := rt.TextureComputerID()
	seedWMSpineForSweep(t, api, owner)
	wm := rt.store.WorldMachine(owner, computer)

	base := time.Now().UTC()
	ingestWMSwarmCluster(t, rt, owner, 6, base.Add(-48*time.Hour))
	now := base.Add(60 * 24 * time.Hour)
	// The cluster must sit inside the sweep window: re-ingest relative to now.
	wm2Owner := "owner-wm-beats-sweep-b"
	seedWMSpineForSweep(t, api, wm2Owner)
	ingestWMSwarmCluster(t, rt, wm2Owner, 6, now.Add(-48*time.Hour))

	// H4: a runtime backoff reader defers the split without writing.
	rt.wmHorizon.providerBackoff = func(context.Context, time.Time) bool { return true }
	res, err := rt.RunNewsroomBeatLifecycleSweep(ctx, wm2Owner, computer, now)
	if err != nil {
		t.Fatalf("sweep (backoff): %v", err)
	}
	if len(res.Deferred) != 1 || len(res.Promoted) != 0 {
		t.Fatalf("backoff sweep = %+v, want one deferral", res)
	}
	mid, _ := rt.store.WorldMachine(wm2Owner, computer).Snapshot(ctx)
	for id := range mid.Entities {
		if worldmachine.IsNewsroomBeat(id) && strings.Contains(id, "swarm") {
			t.Fatalf("deferred split created %s", id)
		}
	}
	rt.wmHorizon.providerBackoff = func(context.Context, time.Time) bool { return false }
	res, err = rt.RunNewsroomBeatLifecycleSweep(ctx, wm2Owner, computer, now.Add(time.Hour))
	if err != nil || len(res.Promoted) != 1 {
		t.Fatalf("post-backoff sweep = %+v err=%v", res, err)
	}

	// H3: quiet seeded beats fold (owner A has no in-window arrivals at `now`).
	res, err = rt.RunNewsroomBeatLifecycleSweep(ctx, owner, computer, now)
	if err != nil {
		t.Fatalf("sweep A: %v", err)
	}
	if len(res.Dormant) != 3 {
		t.Fatalf("owner A sweep = %+v, want all 3 quiet seeded beats folded", res)
	}
	tree, err := rt.WorldMachineNewsroomTree(ctx, owner, computer)
	if err != nil {
		t.Fatalf("tree: %v", err)
	}
	leafNode := findAgentcoreBeatNode(tree.Beats, worldmachine.NewsroomBeatEntityID("ai/multi-agent-systems/choir"))
	if leafNode == nil || leafNode.Lifecycle != worldmachine.BeatLifecycleDormant || leafNode.WakeEligible == nil || *leafNode.WakeEligible {
		t.Fatalf("folded leaf view = %+v", leafNode)
	}
	// Idempotent and restart-safe: nothing new appended on rescans.
	snap, _ := wm.Snapshot(ctx)
	res, err = rt.RunNewsroomBeatLifecycleSweep(ctx, owner, computer, now.Add(time.Hour))
	if err != nil || len(res.Dormant)+len(res.Promoted)+len(res.Rewarmed)+len(res.Activated) != 0 {
		t.Fatalf("rescan = %+v err=%v", res, err)
	}
	snapAfter, _ := wm.Snapshot(ctx)
	if len(snapAfter.Events) != len(snap.Events) {
		t.Fatalf("rescan appended events %d -> %d", len(snap.Events), len(snapAfter.Events))
	}
	// Unbootstrapped owner: the sweep is a no-op, not an error.
	if res, err := rt.RunNewsroomBeatLifecycleSweep(ctx, "owner-wm-no-tree", computer, now); err != nil || len(res.Dormant)+len(res.Promoted) != 0 {
		t.Fatalf("sweep without tree = %+v err=%v", res, err)
	}
}

func TestRuntimeWMProviderBackoffDefaultReaderIsALearnedRefusalOnly(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	if rt.wmProviderBackoffActive(ctx, now) {
		t.Fatal("backoff active with no schedule")
	}
	sched := store.WMCISchedule{OwnerID: "owner-backoff", ComputerID: rt.TextureComputerID(), ScheduleID: store.DefaultWMCIScheduleID, IntervalSeconds: 300, BackoffUntil: now.Add(10 * time.Minute), UpdatedAt: now}
	if err := rt.putWMCIScheduleAsCustodian(ctx, sched); err != nil {
		t.Fatalf("put schedule: %v", err)
	}
	if !rt.wmProviderBackoffActive(ctx, now) {
		t.Fatal("unexpired provider BackoffUntil not reported")
	}
	if rt.wmProviderBackoffActive(ctx, now.Add(11*time.Minute)) {
		t.Fatal("expired BackoffUntil still reported")
	}
}

func TestWMHorizonSweepPassRunsBeatLifecycleSweepForKnownOwners(t *testing.T) {
	rt, _ := testRuntime(t)
	api := &APIHandler{rt: rt}
	ctx := context.Background()
	owner := "owner-wm-beats-pass"
	computer := rt.TextureComputerID()
	rt.selfdevRouteOwnerID = owner
	seedWMSpineForSweep(t, api, owner)
	now := time.Now().UTC().Add(60 * 24 * time.Hour)
	if _, err := rt.runWMHorizonSweepPass(ctx, now); err != nil {
		t.Fatalf("pass: %v", err)
	}
	snap, _ := rt.store.WorldMachine(owner, computer).Snapshot(ctx)
	if n := wmCountEventsTagged(snap, "lifecycle:dormant"); n != 3 {
		t.Fatalf("dormant lifecycle events after pass = %d, want 3", n)
	}
}

func TestWorldMachineTreeJSONCarriesFoldedStoriesUnderLiveAncestor(t *testing.T) {
	rt, _ := testRuntime(t)
	api := &APIHandler{rt: rt}
	ctx := context.Background()
	owner := "owner-wm-beats-folded-json"
	computer := rt.TextureComputerID()
	postWMBeatSeed(t, api, owner, wmSeedSpineBody)
	wm := rt.store.WorldMachine(owner, computer)
	leaf := worldmachine.NewsroomBeatEntityID("ai/multi-agent-systems/choir")
	if _, err := rt.RegisterNewsroomStory(ctx, owner, computer, "doc-folded-json", "ai/multi-agent-systems/choir", "Folded", time.Now().UTC()); err != nil {
		t.Fatalf("RegisterNewsroomStory: %v", err)
	}
	if _, err := worldmachine.RecordBeatLifecycle(ctx, wm, worldmachine.BeatLifecycleInput{BeatID: leaf, State: worldmachine.BeatLifecycleDormant, WindowBucket: "w1", At: time.Now().UTC().Add(time.Second)}); err != nil {
		t.Fatalf("dormant: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/worldmachine/tree", nil)
	req.Header.Set("X-Authenticated-User", owner)
	rec := httptest.NewRecorder()
	api.HandleWorldMachineTree(rec, req)
	var out struct {
		Tree worldmachine.NewsroomTreeView `json:"tree"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	mas := findAgentcoreBeatNode(out.Tree.Beats, worldmachine.NewsroomBeatEntityID("ai/multi-agent-systems"))
	leafNode := findAgentcoreBeatNode(out.Tree.Beats, leaf)
	if mas == nil || leafNode == nil || len(mas.FoldedStories) != 1 || mas.FoldedStoryCount != 1 || len(leafNode.Stories) != 1 {
		t.Fatalf("folded view: mas=%+v leaf=%+v", mas, leafNode)
	}
	if leafNode.WakeEligible == nil || *leafNode.WakeEligible {
		t.Fatalf("dormant leaf wake_eligible = %v", leafNode.WakeEligible)
	}
}
