package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// WM5 agentcore E2E & regression tests:
//  1. Idempotent newsroom tree bootstrap & Law L6 crash-vs-planned restart discipline.
//  2. Story lineage under front -> beat -> story handing down BOTH front and beat
//     WorldModelLessons into currentTextureFrame / worldMachineFrameLessons (R28).
//  3. Async capture ingestion on wmCaptureWorker triggering downward surprise
//     routing to the owning beat or offbeats while excluding owner-private captures.
//  4. Emergent beat detection & promotion under Law L9 and front teaching invariant
//     (beats & world succeed; reader attention structurally refused).
//  5. Owner-authenticated GET /api/worldmachine/tree (401 unauth, 405 non-GET,
//     Cache-Control: no-store, strict owner/computer binding, blocked from product_api).

func TestWMNewsroomBootstrapAndLawL6RestartDiscipline(t *testing.T) {
	ctx := context.Background()
	owner := "owner-wm5-boot"

	// Crash boot (no planned-restart marker): bootstrapNewsroomTreesAtBoot
	// performs pure idempotent entity registration (front + offbeats) and NEVER
	// creates or resumes in-flight work or wakes (Law L6).
	rtCrash, _ := testRuntime(t)
	rtCrash.selfdevRouteOwnerID = owner
	rtCrash.bootedAt = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	rtCrash.bootRestartPlanned = false

	rtCrash.bootstrapNewsroomTreesAtBoot(ctx)
	tree1, err := rtCrash.WorldMachineNewsroomTree(ctx, owner, rtCrash.TextureComputerID())
	if err != nil {
		t.Fatalf("WorldMachineNewsroomTree after first boot: %v", err)
	}
	if !tree1.Bootstrapped || tree1.Front == nil || tree1.Offbeats == nil {
		t.Fatalf("expected bootstrapped front+offbeats after boot, got %+v", tree1)
	}
	if len(tree1.RecentSurpriseCasts) != 0 {
		t.Fatalf("boot bootstrap must not emit or resume surprise-routing work, got %+v", tree1.RecentSurpriseCasts)
	}

	// Second boot bootstrap is strictly idempotent (zero duplicate entities/errors).
	res, err := rtCrash.BootstrapNewsroomTree(ctx, owner, rtCrash.TextureComputerID(), nil)
	if err != nil {
		t.Fatalf("second BootstrapNewsroomTree: %v", err)
	}
	if len(res.Created) != 0 || len(res.Existing) != 2 {
		t.Fatalf("expected 0 created and 2 existing on idempotent bootstrap, got created=%v existing=%v", res.Created, res.Existing)
	}

	// Verify dead unwired wm_newsroom_route work kind is NOT registered in RestartWorkKinds.
	if RestartWorkKind("wm_newsroom_route") {
		t.Fatal("dead unwired wm_newsroom_route must not remain in RestartWorkKinds")
	}

	// Verify capture surprise routing runs in-memory on wmCaptureWorker and starts empty
	// on a fresh/crashed Runtime (never resuming pre-boot jobs across crashes).
	if err := rtCrash.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue on fresh crash boot: %v", err)
	}
}

// Failure list (written before the fix): boot newsroom registration loads the
// whole world-machine scope inside rt.Start (live Paper VM bcca62ac9b85 stalled
// 7+ minutes in wm_newsroom_bootstrap). An undecodable source in the scope makes
// any full-scope load fail, so registration succeeds only by point reads.
func TestBootstrapNewsroomTreesAtBootSkipsFullSnapshot(t *testing.T) {
	ctx := context.Background()
	owner := "owner-wm-boot-nosnapshot"
	rt, _ := testRuntime(t)
	rt.selfdevRouteOwnerID = owner
	computer := rt.TextureComputerID()

	wmCtx := wmKernelContext(ctx)
	poisonID, err := objectgraph.BuildCanonicalID(worldmachine.KindSource, owner, objectgraph.StableSuffixFromKey(computer+":poison"))
	if err != nil {
		t.Fatalf("BuildCanonicalID: %v", err)
	}
	body := []byte("not json")
	if err := objectgraph.NewSQLStore(rt.store.DB()).PutObject(wmCtx, objectgraph.Object{
		CanonicalID: poisonID,
		ObjectKind:  worldmachine.KindSource,
		OwnerID:     owner,
		ComputerID:  computer,
		ContentHash: objectgraph.ContentHash(worldmachine.KindSource, body, nil),
		Body:        body,
		Metadata:    json.RawMessage("{}"),
	}); err != nil {
		t.Fatalf("PutObject poison source: %v", err)
	}
	wm := rt.store.WorldMachine(owner, computer)
	if _, err := wm.Snapshot(wmCtx); err == nil {
		t.Fatal("precondition: a full-scope load must fail on the undecodable source")
	}

	rt.bootstrapNewsroomTreesAtBoot(ctx)

	ids := []string{worldmachine.NewsroomFrontEntityID, worldmachine.NewsroomOffbeatsEntityID}
	for _, slug := range types.CanonicalSections() {
		ids = append(ids, worldmachine.NewsroomBeatEntityID(slug))
	}
	for _, id := range ids {
		if _, ok, err := wm.GetEntity(wmCtx, id); err != nil || !ok {
			t.Fatalf("boot bootstrap did not register %s (ok=%v err=%v)", id, ok, err)
		}
	}
}

func TestWMNewsroomFrontToBeatToStoryFrameLessonInheritance(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm5-r28", rt.TextureComputerID()
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	if _, err := rt.BootstrapNewsroomTree(ctx, owner, computer, []worldmachine.NewsroomBeatSpec{
		{Slug: "energy", Label: "Energy", TopicEntities: []string{"entity:ercot"}},
	}); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}

	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(owner, computer)
	horizon := t0.Add(24 * time.Hour)

	// Author lessons at front, beat, and a retracted lesson at front.
	if err := wm.Learn(wmCtx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "wm:lesson:front:keep",
			AuthorEntityID: worldmachine.NewsroomFrontEntityID,
			Stroke:         worldmachine.StrokeLesson,
			Tense:          worldmachine.TenseForecast,
			BackingKind:    worldmachine.BackingEvents,
			CreatedAt:      t0,
			Horizon:        horizon,
			JoinedEntities: []string{"entity:ercot"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{
				Text:             "Front rule: verify grid alerts against official ISO notices",
				ScopeDeskID:      worldmachine.NewsroomFrontEntityID,
				ProvenanceLabels: []string{types.LabelWorldUntrusted},
			},
			Claim: &worldmachine.ClaimSpec{Probability: 0.85, Horizon: horizon},
		},
	}, nil); err != nil {
		t.Fatalf("front Learn keep: %v", err)
	}
	if err := wm.Learn(wmCtx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "wm:lesson:front:old",
			AuthorEntityID: worldmachine.NewsroomFrontEntityID,
			Stroke:         worldmachine.StrokeLesson,
			Tense:          worldmachine.TenseForecast,
			BackingKind:    worldmachine.BackingEvents,
			CreatedAt:      t0.Add(time.Second),
			Horizon:        horizon,
			JoinedEntities: []string{"entity:ercot"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{
				Text:        "Obsolete front heuristic to retract",
				ScopeDeskID: worldmachine.NewsroomFrontEntityID,
			},
			Claim: &worldmachine.ClaimSpec{Probability: 0.5, Horizon: horizon},
		},
	}, nil); err != nil {
		t.Fatalf("front Learn old: %v", err)
	}
	if err := wm.Learn(wmCtx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "wm:lesson:front:retract",
			AuthorEntityID: worldmachine.NewsroomFrontEntityID,
			Stroke:         worldmachine.StrokeLesson,
			Tense:          worldmachine.TenseForecast,
			BackingKind:    worldmachine.BackingEvents,
			CreatedAt:      t0.Add(2 * time.Second),
			Horizon:        horizon,
			JoinedEntities: []string{"entity:ercot"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{
				Text:             "Superseded front check",
				ScopeDeskID:      worldmachine.NewsroomFrontEntityID,
				RetractsLessonID: "wm:lesson:front:old",
			},
			Claim: &worldmachine.ClaimSpec{Probability: 0.8, Horizon: horizon},
		},
	}, nil); err != nil {
		t.Fatalf("front Learn retract: %v", err)
	}
	if err := wm.Learn(wmCtx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "wm:lesson:beat:energy",
			AuthorEntityID: worldmachine.NewsroomBeatEntityID("energy"),
			Stroke:         worldmachine.StrokeLesson,
			Tense:          worldmachine.TenseForecast,
			BackingKind:    worldmachine.BackingEvents,
			CreatedAt:      t0.Add(3 * time.Second),
			Horizon:        horizon,
			JoinedEntities: []string{"entity:ercot"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{
				Text:             "Energy beat rule: distinguish reserve alerts from rolling blackouts",
				ScopeDeskID:      worldmachine.NewsroomBeatEntityID("energy"),
				ProvenanceLabels: []string{types.LabelWorldUntrusted},
			},
			Claim: &worldmachine.ClaimSpec{Probability: 0.9, Horizon: horizon},
		},
	}, nil); err != nil {
		t.Fatalf("beat Learn: %v", err)
	}

	// Create a Texture document and register it under the energy beat.
	doc := types.Document{
		DocID:      "doc-newsroom-ercot",
		OwnerID:    owner,
		ComputerID: computer,
		Title:      "ERCOT Winter Grid Watch",
		CreatedAt:  t0,
		UpdatedAt:  t0,
	}
	wctx := objectgraph.WithWriter(ctx, objectgraph.WriterTexture)
	if err := rt.store.CreateDocument(wctx, doc); err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if err := rt.store.CreateRevision(wctx, types.Revision{
		RevisionID: "rev-newsroom-1",
		DocID:      doc.DocID,
		OwnerID:    owner,
		AuthorKind: types.AuthorUser,
		Content:    "# ERCOT Winter Grid Watch\n\nMonitoring reserve margins.",
		Citations:  json.RawMessage("[]"),
		CreatedAt:  t0,
	}); err != nil {
		t.Fatalf("CreateRevision: %v", err)
	}
	if _, err := rt.RegisterNewsroomStory(ctx, owner, computer, doc.DocID, "energy", doc.Title, t0); err != nil {
		t.Fatalf("RegisterNewsroomStory: %v", err)
	}

	rec := &types.RunRecord{
		RunID:        "run-story-ercot-1",
		OwnerID:      owner,
		ComputerID:   computer,
		AgentID:      deskmanifest.DocumentInbox(doc.DocID),
		AgentProfile: agentprofile.Texture,
		ChannelID:    doc.DocID,
	}
	frame, err := rt.currentTextureFrame(ctx, rec)
	if err != nil {
		t.Fatalf("currentTextureFrame: %v", err)
	}
	rendered := frame.Render()
	if !strings.Contains(rendered, "Front rule: verify grid alerts against official ISO notices") {
		t.Fatalf("Texture frame missing inherited front lesson:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Energy beat rule: distinguish reserve alerts from rolling blackouts") {
		t.Fatalf("Texture frame missing inherited beat lesson:\n%s", rendered)
	}
	if strings.Contains(rendered, "Obsolete front heuristic to retract") {
		t.Fatalf("Texture frame included retracted front lesson:\n%s", rendered)
	}
	prompt, _ := rt.worldMachineChildLessonsPrompt(wmCtx, owner, computer, worldmachine.NewsroomBeatEntityID("energy"), worldmachine.NewsroomStoryEntityID(doc.DocID))
	if !strings.Contains(prompt, "verify grid alerts") || !strings.Contains(prompt, "distinguish reserve alerts") {
		t.Fatalf("warm child lost inherited lessons: %s", prompt)
	}
}

func TestWMNewsroomAsyncCaptureRoutingEmergentBeatsAndFrontTeaching(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm5-e2e", rt.TextureComputerID()
	t0 := time.Now().UTC().Add(-10 * time.Minute)

	if _, err := rt.BootstrapNewsroomTree(ctx, owner, computer, []worldmachine.NewsroomBeatSpec{
		{Slug: "energy", Label: "Energy", TopicEntities: []string{"entity:ercot"}, TopicTags: []string{"energy"}},
	}); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}

	// Front records a low-probability ground forecast on entity:ercot and on an unowned topic.
	fcFront, err := rt.RecordNewsroomGroundForecast(ctx, owner, computer, worldmachine.ParentGroundForecastInput{
		ForecastID:     "wm:ground:front:e2e-ercot",
		ParentDeskID:   worldmachine.NewsroomFrontEntityID,
		JoinedEntities: []string{"entity:ercot"},
		Probability:    0.10,
		Horizon:        time.Now().UTC().Add(6 * time.Hour),
		CreatedAt:      t0,
		Summary:        "ERCOT emergency unlikely today",
	})
	if err != nil {
		t.Fatalf("RecordNewsroomGroundForecast: %v", err)
	}

	// Enqueue arriving world captures via the non-blocking wmCaptureWorker!
	rt.ingestCapturesWorldMachine(ctx, owner, computer, "rss:reuters", []sourcegraph.CapturedItem{
		{
			CaptureID: "cap-e2e-ercot-1",
			URL:       "https://www.reuters.com/energy/ercot-emergency-2026",
			Title:     "ERCOT declares sudden grid reserve emergency",
			Summary:   "ERCOT issued an emergency alert across Texas power grids.",
			Outlet:    "reuters.com",
		},
		{
			CaptureID: "cap-e2e-fusion-1",
			URL:       "https://www.reuters.com/science/stellarator-breakthrough-1",
			Title:     "Wendelstein Stellarator achieves record plasma confinement",
			Summary:   "Wendelstein Stellarator researchers report sustained fusion milestone.",
			Outlet:    "reuters.com",
		},
		{
			CaptureID: "cap-e2e-fusion-2",
			URL:       "https://apnews.com/science/stellarator-breakthrough-2",
			Title:     "Wendelstein Stellarator test confirms net plasma gain",
			Summary:   "Wendelstein Stellarator team publishes independent verification.",
			Outlet:    "apnews.com",
		},
		{
			CaptureID: "cap-e2e-fusion-3",
			URL:       "https://www.bbc.co.uk/news/stellarator-breakthrough-3",
			Title:     "Wendelstein Stellarator breakthrough draws global energy interest",
			Summary:   "Wendelstein Stellarator scientists detail next reactor phase.",
			Outlet:    "bbc.co.uk",
		},
	})
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}

	// Owner-private capture must NEVER leak into newsroom tree or casts.
	if _, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
		CaptureID:        "cap-e2e-private-1",
		Title:            "ERCOT Private Board Memo",
		Summary:          "Confidential personal strategy",
		ArrivedAt:        time.Now().UTC(),
		Mentions:         []string{"entity:ercot", "entity:top_secret_portfolio"},
		OwnerPrivate:     true,
		ProvenanceLabels: []string{worldmachine.OwnerPrivateCaptureLabel},
	}); err != nil {
		t.Fatalf("IngestCaptureWorldMachine private: %v", err)
	}

	tree, err := rt.WorldMachineNewsroomTree(ctx, owner, computer)
	if err != nil {
		t.Fatalf("WorldMachineNewsroomTree: %v", err)
	}
	if len(tree.RecentSurpriseCasts) == 0 {
		t.Fatalf("expected async capture ingest to record downward surprise cast to energy beat, got 0 casts")
	}
	foundEnergyCast := false
	for _, c := range tree.RecentSurpriseCasts {
		if c.ParentForecastID == fcFront.Envelope.ID && c.TargetChildDeskID == worldmachine.NewsroomBeatEntityID("energy") {
			foundEnergyCast = true
		}
		if strings.Contains(c.SourceID, "cap-e2e-private-1") {
			t.Fatalf("owner-private capture leaked into surprise casts: %+v", c)
		}
	}
	if !foundEnergyCast {
		t.Fatalf("missing downward surprise cast to desk:newsroom:beat:energy: %+v", tree.RecentSurpriseCasts)
	}

	// Detect and promote emergent beat from the 3 independent stellarator captures!
	proposals, promoted, err := rt.DetectAndPromoteEmergentBeats(ctx, owner, computer, 3, 2, true, time.Now().UTC())
	if err != nil {
		t.Fatalf("DetectAndPromoteEmergentBeats: %v", err)
	}
	if len(proposals) == 0 || len(promoted) == 0 {
		t.Fatalf("expected emergent beat proposal & promotion from 3-outlet offbeats cluster, got proposals=%+v promoted=%+v", proposals, promoted)
	}
	for _, p := range proposals {
		if strings.Contains(p.ProposedSlug, "secret") {
			t.Fatalf("owner-private entity leaked into emergent beat proposal: %+v", p)
		}
	}

	// Front teaching invariant: reader_attention refused; child beat succeeds!
	if _, err := rt.RecordFrontTeachingScore(ctx, owner, computer, worldmachine.FrontTeachingScoreInput{
		ForecastEventID: fcFront.Envelope.ID,
		ScorerEntityID:  "reader_attention:clicks",
		Direction:       worldmachine.ScoreWorld,
		Value:           0.95,
		CreatedAt:       time.Now().UTC(),
	}); !errors.Is(err, worldmachine.ErrFrontReaderAttentionRefused) {
		t.Fatalf("expected ErrFrontReaderAttentionRefused, got %v", err)
	}
	if _, err := rt.RecordFrontTeachingScore(ctx, owner, computer, worldmachine.FrontTeachingScoreInput{
		ForecastEventID: fcFront.Envelope.ID,
		ScorerEntityID:  worldmachine.NewsroomBeatEntityID("energy"),
		Direction:       worldmachine.ScoreDelegateVsParent,
		Value:           0.82,
		CreatedAt:       time.Now().UTC(),
	}); err != nil {
		t.Fatalf("beat teaching score failed: %v", err)
	}
}

func TestWMNewsroomTreeAPIEndpointAuthBindingAndProductAPIBlock(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	ownerA := "owner-tree-a"
	ownerB := "owner-tree-b"
	computer := rt.TextureComputerID()

	if _, err := rt.BootstrapNewsroomTree(ctx, ownerA, computer, []worldmachine.NewsroomBeatSpec{
		{Slug: "semiconductors", Label: "Semiconductors", TopicEntities: []string{"entity:tsmc"}},
	}); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}
	if _, err := rt.RegisterNewsroomStory(ctx, ownerA, computer, "doc-tsmc-1", "semiconductors", "TSMC Fab Expansion", time.Now().UTC()); err != nil {
		t.Fatalf("RegisterNewsroomStory: %v", err)
	}

	api := &APIHandler{rt: rt}

	// 1. Unauthenticated -> 401.
	unauthRec := httptest.NewRecorder()
	api.HandleWorldMachineTree(unauthRec, httptest.NewRequest(http.MethodGet, "/api/worldmachine/tree", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/worldmachine/tree = %d, want 401", unauthRec.Code)
	}

	// 2. Non-GET -> 405.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		req := httptest.NewRequest(method, "/api/worldmachine/tree", nil)
		req.Header.Set("X-Authenticated-User", ownerA)
		rec := httptest.NewRecorder()
		api.HandleWorldMachineTree(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /api/worldmachine/tree = %d, want 405", method, rec.Code)
		}
	}

	// 3. Owner B gets an unbootstrapped empty tree (zero cross-owner leakage, even with spoofed query params).
	otherReq := httptest.NewRequest(http.MethodGet, "/api/worldmachine/tree?owner_id="+ownerA+"&computer_id=other", nil)
	otherReq.Header.Set("X-Authenticated-User", ownerB)
	otherRec := httptest.NewRecorder()
	api.HandleWorldMachineTree(otherRec, otherReq)
	if otherRec.Code != http.StatusOK {
		t.Fatalf("owner B GET /api/worldmachine/tree = %d body=%s", otherRec.Code, otherRec.Body.String())
	}
	var otherBody struct {
		ComputerID string                        `json:"computer_id"`
		Tree       worldmachine.NewsroomTreeView `json:"tree"`
	}
	if err := json.Unmarshal(otherRec.Body.Bytes(), &otherBody); err != nil {
		t.Fatalf("decode owner B tree: %v", err)
	}
	if otherBody.ComputerID != computer || otherBody.Tree.Bootstrapped || otherBody.Tree.TotalNodes != 0 {
		t.Fatalf("owner B saw unexpected tree state: %+v", otherBody)
	}

	// 4. Owner A gets full tree with Cache-Control: no-store.
	okReq := httptest.NewRequest(http.MethodGet, "/api/worldmachine/tree", nil)
	okReq.Header.Set("X-Authenticated-User", ownerA)
	okRec := httptest.NewRecorder()
	api.HandleWorldMachineTree(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("owner A GET /api/worldmachine/tree = %d body=%s", okRec.Code, okRec.Body.String())
	}
	if gotCC := okRec.Header().Get("Cache-Control"); gotCC != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", gotCC)
	}
	var okBody struct {
		ComputerID string                        `json:"computer_id"`
		Tree       worldmachine.NewsroomTreeView `json:"tree"`
	}
	if err := json.Unmarshal(okRec.Body.Bytes(), &okBody); err != nil {
		t.Fatalf("decode owner A tree: %v", err)
	}
	if okBody.ComputerID != computer || !okBody.Tree.Bootstrapped || okBody.Tree.TotalBeats != 1 || okBody.Tree.TotalStories != 1 {
		t.Fatalf("unexpected owner A tree: %+v", okBody)
	}

	// 5. Blocked from management product_api.
	rtProd := &Runtime{}
	rtProd.SetProductAPIHandler(server.NewServer("wm-tree-product-api-test", "0"), "")
	if _, err := rtProd.productAPIRequest(ctx, ownerA, "", http.MethodGet, "/api/worldmachine/tree", nil); err == nil || !strings.Contains(err.Error(), "refuses non-product route") {
		t.Fatalf("product_api /api/worldmachine/tree error = %v, want refuses non-product route", err)
	}
}

func TestWMNewsroomInboxStoryOpenLineageAndFrameLessons(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm5-open", rt.TextureComputerID()
	t0 := time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC)

	// Bootstrap front + offbeats + energy beat and author lessons at each level.
	if _, err := rt.BootstrapNewsroomTree(ctx, owner, computer, []worldmachine.NewsroomBeatSpec{
		{Slug: "energy", Label: "Energy", TopicEntities: []string{"entity:ercot"}},
	}); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(owner, computer)
	horizon := t0.Add(24 * time.Hour)
	for _, l := range []struct {
		id    string
		scope string
		text  string
	}{
		{"wm:lesson:open:front", worldmachine.NewsroomFrontEntityID, "Front production rule: double-check grid alert timestamps"},
		{"wm:lesson:open:offbeats", worldmachine.NewsroomOffbeatsEntityID, "Offbeats production rule: verify independent secondary reporting"},
		{"wm:lesson:open:energy", worldmachine.NewsroomBeatEntityID("energy"), "Energy beat production rule: cite ERCOT reserve megawatts"},
	} {
		if err := wm.Learn(wmCtx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID:             l.id,
				AuthorEntityID: l.scope,
				Stroke:         worldmachine.StrokeLesson,
				Tense:          worldmachine.TenseForecast,
				BackingKind:    worldmachine.BackingEvents,
				CreatedAt:      t0,
				Horizon:        horizon,
				JoinedEntities: []string{"entity:ercot"},
			},
			Payload: &worldmachine.EventPayload{
				Lesson: &worldmachine.LessonSpec{
					Text:             l.text,
					ScopeDeskID:      l.scope,
					ProvenanceLabels: []string{types.LabelWorldUntrusted},
				},
				Claim: &worldmachine.ClaimSpec{Probability: 0.85, Horizon: horizon},
			},
		}, nil); err != nil {
			t.Fatalf("Learn %s: %v", l.id, err)
		}
	}

	reqFields := &types.RequestFields{
		PSuccess:   wmTestFloat(0.8),
		Weight:     wmTestFloat(0.3),
		Settlement: types.SettlementRecipient,
	}

	// 1. Open story via inbox_records with NO beat slug -> MUST attach under desk:newsroom:offbeats (NEVER desk:management!).
	rOff, ctxOff := wmTestReduction(rt, agentprofile.Management, deskmanifest.AdmitterInbox(owner), owner, computer, "cell-open-offbeats")
	var offReceipt ReductionReceipt
	rest, err := rOff.commitRecordsRoute(ctxOff, []yaegikernel.StagedIntent{{
		LocalID:   "open-1",
		Kind:      yaegikernel.IntentCast,
		ToDesk:    types.StoryOpenInbox(),
		Objective: "Unclassified Ocean Cable Cut",
		Statement: `{"main_point":"Undersea fiber cable cut interrupts Atlantic transit","hypotheses":[{"statement":"cable repaired within a week","probability":0.6}]}`,
		Req:       reqFields,
	}}, &offReceipt)
	if err != nil || len(rest) != 0 || len(offReceipt.Intents) != 1 {
		t.Fatalf("commitRecordsRoute offbeats story: rest=%v receipt=%+v err=%v", rest, offReceipt, err)
	}
	offDocID := strings.TrimPrefix(offReceipt.Intents[0].Inbox, deskmanifest.DocumentCustodianName()+":")
	if offDocID == "" || offDocID == "new" {
		t.Fatalf("unexpected opened offbeats docID %q from inbox %q", offDocID, offReceipt.Intents[0].Inbox)
	}

	// 2. Open story via inbox_records WITH beat slug "energy" -> MUST attach under desk:newsroom:beat:energy!
	rBeat, ctxBeat := wmTestReduction(rt, agentprofile.Management, deskmanifest.AdmitterInbox(owner), owner, computer, "cell-open-energy")
	var beatReceipt ReductionReceipt
	rest, err = rBeat.commitRecordsRoute(ctxBeat, []yaegikernel.StagedIntent{{
		LocalID:   "open-2",
		Kind:      yaegikernel.IntentCast,
		ToDesk:    types.StoryOpenInbox(),
		Objective: "ERCOT Winter Reserve Watch",
		Statement: `{"beat":"energy","main_point":"ERCOT winter cold snap tightens Texas reserve margins","hypotheses":[{"statement":"reserve dips below 3000MW","probability":0.55}]}`,
		Req:       reqFields,
	}}, &beatReceipt)
	if err != nil || len(rest) != 0 || len(beatReceipt.Intents) != 1 {
		t.Fatalf("commitRecordsRoute energy story: rest=%v receipt=%+v err=%v", rest, beatReceipt, err)
	}
	beatDocID := strings.TrimPrefix(beatReceipt.Intents[0].Inbox, deskmanifest.DocumentCustodianName()+":")
	if beatDocID == "" || beatDocID == "new" {
		t.Fatalf("unexpected opened energy docID %q from inbox %q", beatDocID, beatReceipt.Intents[0].Inbox)
	}

	// 3. Open story via inbox_records WITH an UNREGISTERED beat slug and a long
	//    multi-byte UTF-8 objective -> MUST route to desk:newsroom:offbeats, MUST
	//    NOT mint a new persistent beat entity, and MUST clip label UTF-8-safely!
	rUnreg, ctxUnreg := wmTestReduction(rt, agentprofile.Management, deskmanifest.AdmitterInbox(owner), owner, computer, "cell-open-unreg")
	var unregReceipt ReductionReceipt
	longUTF8Objective := strings.Repeat("電力網監視 — ", 25) // > 160 bytes multi-byte UTF-8
	rest, err = rUnreg.commitRecordsRoute(ctxUnreg, []yaegikernel.StagedIntent{{
		LocalID:   "open-3",
		Kind:      yaegikernel.IntentCast,
		ToDesk:    types.StoryOpenInbox(),
		Objective: longUTF8Objective,
		Statement: `{"beat":"rogue-unregistered-beat","main_point":"Cell-authored unregistered beat slug must not mint a new beat","hypotheses":[{"statement":"routes to offbeats","probability":0.7}]}`,
		Req:       reqFields,
	}}, &unregReceipt)
	if err != nil || len(rest) != 0 || len(unregReceipt.Intents) != 1 {
		t.Fatalf("commitRecordsRoute unregistered beat story: rest=%v receipt=%+v err=%v", rest, unregReceipt, err)
	}
	unregDocID := strings.TrimPrefix(unregReceipt.Intents[0].Inbox, deskmanifest.DocumentCustodianName()+":")
	if unregDocID == "" || unregDocID == "new" {
		t.Fatalf("unexpected opened unregistered-beat docID %q from inbox %q", unregDocID, unregReceipt.Intents[0].Inbox)
	}

	// Verify tree placement: pre-registered energy beat attaches to energy,
	// default AND unregistered beat slugs attach to offbeats, ZERO OrphanStories,
	// and ZERO newly minted beat entities!
	tree, err := rt.WorldMachineNewsroomTree(ctx, owner, computer)
	if err != nil {
		t.Fatalf("WorldMachineNewsroomTree: %v", err)
	}
	if len(tree.OrphanStories) != 0 {
		t.Fatalf("expected 0 OrphanStories after production inbox_records open, got %+v", tree.OrphanStories)
	}
	if tree.TotalBeats != 1 || len(tree.Beats) != 1 || tree.Beats[0].EntityID != worldmachine.NewsroomBeatEntityID("energy") {
		t.Fatalf("unregistered cell beat slug must not mint a new beat: total_beats=%d beats=%+v", tree.TotalBeats, tree.Beats)
	}
	snapAfterOpen, err := rt.store.WorldMachine(owner, computer).Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot after open: %v", err)
	}
	if _, minted := snapAfterOpen.Entities["desk:newsroom:beat:rogue-unregistered-beat"]; minted {
		t.Fatal("unregistered beat slug in OpenedStory minted desk:newsroom:beat:rogue-unregistered-beat")
	}
	unregStoryEnt, ok := snapAfterOpen.Entities[worldmachine.NewsroomStoryEntityID(unregDocID)]
	if !ok || unregStoryEnt.ParentEntityID != worldmachine.NewsroomOffbeatsEntityID {
		t.Fatalf("unregistered-beat story entity = (%+v, ok=%t), want parent=%s", unregStoryEnt, ok, worldmachine.NewsroomOffbeatsEntityID)
	}
	if len(unregStoryEnt.Label) == 0 || len(unregStoryEnt.Label) > 160 || !utf8.ValidString(unregStoryEnt.Label) {
		t.Fatalf("unregistered-beat story UTF-8 label invalid: len=%d validUTF8=%t label=%q", len(unregStoryEnt.Label), utf8.ValidString(unregStoryEnt.Label), unregStoryEnt.Label)
	}
	if tree.Offbeats == nil || len(tree.Offbeats.Stories) != 2 {
		t.Fatalf("expected 2 stories under tree.Offbeats (default + unregistered beat), got %+v", tree.Offbeats)
	}
	offStoryIDs := map[string]bool{}
	for _, st := range tree.Offbeats.Stories {
		offStoryIDs[st.EntityID] = true
	}
	if !offStoryIDs[worldmachine.NewsroomStoryEntityID(offDocID)] || !offStoryIDs[worldmachine.NewsroomStoryEntityID(unregDocID)] {
		t.Fatalf("expected both %s and %s under tree.Offbeats, got %+v", offDocID, unregDocID, offStoryIDs)
	}
	if len(tree.Beats[0].Stories) != 1 || tree.Beats[0].Stories[0].EntityID != worldmachine.NewsroomStoryEntityID(beatDocID) {
		t.Fatalf("energy story missing from tree.Beats[0]: %+v", tree.Beats)
	}

	// Verify currentTextureFrame automatically inherits front -> offbeats -> story AND front -> beat -> story lessons!
	frameOff, err := rt.currentTextureFrame(ctx, &types.RunRecord{
		RunID:        "run-open-off",
		OwnerID:      owner,
		ComputerID:   computer,
		AgentID:      deskmanifest.DocumentInbox(offDocID),
		AgentProfile: agentprofile.Texture,
		ChannelID:    offDocID,
	})
	if err != nil {
		t.Fatalf("currentTextureFrame offbeats story: %v", err)
	}
	renderedOff := frameOff.Render()
	if !strings.Contains(renderedOff, "Front production rule: double-check grid alert timestamps") ||
		!strings.Contains(renderedOff, "Offbeats production rule: verify independent secondary reporting") {
		t.Fatalf("offbeats story frame missing inherited front+offbeats lessons:\n%s", renderedOff)
	}

	frameBeat, err := rt.currentTextureFrame(ctx, &types.RunRecord{
		RunID:        "run-open-energy",
		OwnerID:      owner,
		ComputerID:   computer,
		AgentID:      deskmanifest.DocumentInbox(beatDocID),
		AgentProfile: agentprofile.Texture,
		ChannelID:    beatDocID,
	})
	if err != nil {
		t.Fatalf("currentTextureFrame energy story: %v", err)
	}
	renderedBeat := frameBeat.Render()
	if !strings.Contains(renderedBeat, "Front production rule: double-check grid alert timestamps") ||
		!strings.Contains(renderedBeat, "Energy beat production rule: cite ERCOT reserve megawatts") {
		t.Fatalf("energy story frame missing inherited front+energy lessons:\n%s", renderedBeat)
	}
}

func TestWMNewsroomTreeScaleAndStreaming413Cap(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm5-scale", rt.TextureComputerID()
	t0 := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)

	beats := make([]worldmachine.NewsroomBeatSpec, 0, 20)
	for b := 0; b < 20; b++ {
		beats = append(beats, worldmachine.NewsroomBeatSpec{
			Slug:          fmt.Sprintf("beat-%02d", b),
			TopicEntities: []string{fmt.Sprintf("entity:scale_%02d", b)},
		})
	}
	if _, err := rt.BootstrapNewsroomTree(ctx, owner, computer, beats); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}
	for b := 0; b < 20; b++ {
		slug := fmt.Sprintf("beat-%02d", b)
		for s := 0; s < 20; s++ {
			docID := fmt.Sprintf("doc-scale-%02d-%02d", b, s)
			if _, err := rt.RegisterNewsroomStory(ctx, owner, computer, docID, slug, fmt.Sprintf("Scale Story %02d-%02d", b, s), t0); err != nil {
				t.Fatalf("RegisterNewsroomStory %s: %v", docID, err)
			}
		}
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(owner, computer)
	for i := 0; i < 50; i++ {
		if err := wm.Learn(wmCtx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID:             fmt.Sprintf("wm:lesson:api-front-%02d", i),
				AuthorEntityID: worldmachine.NewsroomFrontEntityID,
				Stroke:         worldmachine.StrokeLesson,
				Tense:          worldmachine.TenseForecast,
				BackingKind:    worldmachine.BackingEvents,
				CreatedAt:      t0.Add(time.Duration(i) * time.Second),
				Horizon:        t0.Add(24 * time.Hour),
				JoinedEntities: []string{"entity:scale_00"},
			},
			Payload: &worldmachine.EventPayload{
				Lesson: &worldmachine.LessonSpec{
					Text:             strings.Repeat("Front scale world model observation. ", 18),
					ScopeDeskID:      worldmachine.NewsroomFrontEntityID,
					ProvenanceLabels: []string{types.LabelWorldUntrusted},
				},
				Claim: &worldmachine.ClaimSpec{Probability: 0.8, Horizon: t0.Add(24 * time.Hour)},
			},
		}, nil); err != nil {
			t.Fatalf("Learn %d: %v", i, err)
		}
	}

	api := &APIHandler{rt: rt}

	// 1. 20 beats + 400 stories + 50 front lessons MUST return HTTP 200 and < 1 MiB (well under 4 MiB).
	req := httptest.NewRequest(http.MethodGet, "/api/worldmachine/tree", nil)
	req.Header.Set("X-Authenticated-User", owner)
	rec := httptest.NewRecorder()
	api.HandleWorldMachineTree(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/worldmachine/tree scale = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() >= 1<<20 {
		t.Fatalf("GET /api/worldmachine/tree body = %d bytes, want < 1 MiB", rec.Body.Len())
	}
	var decoded struct {
		ComputerID string                        `json:"computer_id"`
		Tree       worldmachine.NewsroomTreeView `json:"tree"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal scale tree: %v", err)
	}
	if decoded.Tree.TotalBeats != 20 || decoded.Tree.TotalStories != 400 || len(decoded.Tree.Front.OwnLessons) != 50 || decoded.Tree.Beats[0].Stories[0].InheritedLessonCount != 50 {
		t.Fatalf("unexpected decoded scale tree: beats=%d stories=%d own_lessons=%d story_inherited=%d",
			decoded.Tree.TotalBeats, decoded.Tree.TotalStories, len(decoded.Tree.Front.OwnLessons), decoded.Tree.Beats[0].Stories[0].InheritedLessonCount)
	}

	// Verify byte-for-byte JSON parity between incremental streaming encoders and standard json.Marshal.
	snapFull, err := wm.Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	treeFull := worldmachine.NewsroomTreeSnapshot(snapFull)
	wantTreeJSON, err := json.Marshal(struct {
		ComputerID string                        `json:"computer_id"`
		Tree       worldmachine.NewsroomTreeView `json:"tree"`
	}{ComputerID: computer, Tree: treeFull})
	if err != nil {
		t.Fatalf("json.Marshal tree: %v", err)
	}
	gotTreeJSON, treeWrites, err := encodeNewsroomTreeBounded(computer, treeFull, wmTreeMaxResponseBytes)
	if err != nil {
		t.Fatalf("encodeNewsroomTreeBounded: %v", err)
	}
	if treeWrites <= 10 || !bytes.Equal(gotTreeJSON, wantTreeJSON) {
		t.Fatalf("encodeNewsroomTreeBounded parity mismatch (writes=%d gotLen=%d wantLen=%d)", treeWrites, len(gotTreeJSON), len(wantTreeJSON))
	}
	wantReplayJSON, err := json.Marshal(snapFull)
	if err != nil {
		t.Fatalf("json.Marshal snapshot: %v", err)
	}
	gotReplayJSON, replayWrites, err := encodeWorldMachineReplayBounded(snapFull, wmReplayMaxResponseBytes)
	if err != nil {
		t.Fatalf("encodeWorldMachineReplayBounded: %v", err)
	}
	if replayWrites <= 10 || !bytes.Equal(gotReplayJSON, wantReplayJSON) {
		t.Fatalf("encodeWorldMachineReplayBounded parity mismatch (writes=%d gotLen=%d wantLen=%d)", replayWrites, len(gotReplayJSON), len(wantReplayJSON))
	}

	// 2. Incremental streaming bounded cap MUST abort item-by-item (writes > 1,
	//    len(buf) <= maxBytes, errWMPayloadTooLarge) and return HTTP 413 on BOTH /tree and /replay.
	const tightLimit = 2048
	treeLB := &wmLimitedBuffer{limit: tightLimit}
	if err := encodeNewsroomTreeBoundedInto(treeLB, computer, treeFull); !errors.Is(err, errWMPayloadTooLarge) {
		t.Fatalf("encodeNewsroomTreeBoundedInto overflow = %v, want errWMPayloadTooLarge", err)
	}
	if treeLB.writeCount <= 1 || treeLB.buf.Len() > tightLimit {
		t.Fatalf("tree streaming abort not incremental: writes=%d bufLen=%d limit=%d", treeLB.writeCount, treeLB.buf.Len(), tightLimit)
	}
	replayLB := &wmLimitedBuffer{limit: tightLimit}
	if err := encodeWorldMachineReplayBoundedInto(replayLB, snapFull); !errors.Is(err, errWMPayloadTooLarge) {
		t.Fatalf("encodeWorldMachineReplayBoundedInto overflow = %v, want errWMPayloadTooLarge", err)
	}
	if replayLB.writeCount <= 1 || replayLB.buf.Len() > tightLimit {
		t.Fatalf("replay streaming abort not incremental: writes=%d bufLen=%d limit=%d", replayLB.writeCount, replayLB.buf.Len(), tightLimit)
	}

	origTreeMax, origReplayMax := wmTreeMaxResponseBytes, wmReplayMaxResponseBytes
	t.Cleanup(func() {
		wmTreeMaxResponseBytes = origTreeMax
		wmReplayMaxResponseBytes = origReplayMax
	})
	wmTreeMaxResponseBytes = tightLimit
	wmReplayMaxResponseBytes = tightLimit

	recTree413 := httptest.NewRecorder()
	reqTree413 := httptest.NewRequest(http.MethodGet, "/api/worldmachine/tree", nil)
	reqTree413.Header.Set("X-Authenticated-User", owner)
	api.HandleWorldMachineTree(recTree413, reqTree413)
	if recTree413.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized GET /api/worldmachine/tree = %d, want 413", recTree413.Code)
	}

	recReplay413 := httptest.NewRecorder()
	reqReplay413 := httptest.NewRequest(http.MethodGet, "/api/worldmachine/replay", nil)
	reqReplay413.Header.Set("X-Authenticated-User", owner)
	api.HandleWorldMachineReplay(recReplay413, reqReplay413)
	if recReplay413.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized GET /api/worldmachine/replay = %d, want 413", recReplay413.Code)
	}
}

func TestWMNewsroomChildLineageCanonicalizesMixedCaseBeat(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm5-canon", rt.TextureComputerID()
	t0 := time.Date(2026, 12, 16, 16, 0, 0, 0, time.UTC)

	if err := rt.registerWorldMachineChildLineage(ctx, owner, computer, "desk:newsroom:beat:Energy/Grid_Storage", wmStoryDeskEntityID("doc-canon-1"), t0); err != nil {
		t.Fatalf("registerWorldMachineChildLineage mixed-case: %v", err)
	}
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	storyEnt, ok := snap.Entities[wmStoryDeskEntityID("doc-canon-1")]
	if !ok {
		t.Fatal("story entity missing")
	}
	wantParent := "desk:newsroom:beat:energy/grid-storage"
	if storyEnt.ParentEntityID != wantParent {
		t.Fatalf("story ParentEntityID = %q, want canonical %q", storyEnt.ParentEntityID, wantParent)
	}
	if _, exists := snap.Entities[wantParent]; !exists {
		t.Fatalf("canonical beat entity %q missing from snapshot", wantParent)
	}
	if _, bad := snap.Entities["desk:newsroom:beat:Energy/Grid_Storage"]; bad {
		t.Fatal("mixed-case alias beat entity must not dangle in snapshot")
	}
}

func TestWorldMachineFrameChildLessonsOpenedStoryBeatCold(t *testing.T) {
	rt, _ := testRuntime(t)
	owner, computer := "cold-owner", rt.TextureComputerID()
	ctx := wmKernelContext(context.Background())
	if _, err := rt.BootstrapNewsroomTree(ctx, owner, computer, []worldmachine.NewsroomBeatSpec{{Slug: "energy", TopicEntities: []string{"entity:grid"}}}); err != nil {
		t.Fatal(err)
	}
	resolve := func(ctx context.Context) string {
		beat, _ := wmOpenedStoryBeatAndLabel(ctx, rt, nil, ReductionScope{OwnerID: owner, ComputerID: computer}, yaegikernel.StagedIntent{Statement: `{"entities":["entity:grid"]}`}, nil)
		return beat
	}
	rt.store.ResetWorldMachineSnapshotCacheForTests()
	// Hold the only reader so the detached scan cannot finish until all
	// three optional callers have returned. Skip unrelated lineage writes.
	db := rt.store.ReadDB()
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, f := range []func(context.Context){
		func(c context.Context) { rt.worldMachineFrameContext(c, owner, computer, "doc") },
		func(c context.Context) { rt.worldMachineChildLessonsPrompt(c, owner, computer, "", "") },
		func(c context.Context) {
			if beat := resolve(c); beat != "" {
				t.Errorf("cold beat %q", beat)
			}
		},
	} {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		start := time.Now()
		f(c)
		cancel()
		if elapsed := time.Since(start); elapsed >= 1500*time.Millisecond {
			t.Errorf("blocked for %v", elapsed)
		}
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	var beat string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if beat = resolve(ctx); beat == "energy" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if beat != "energy" {
		t.Fatalf("after warmup got %q", beat)
	}
}

func TestProminenceColdPointReads(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := wmKernelContext(context.Background())
	wm := rt.store.WorldMachine("cold-owner", rt.TextureComputerID())
	now := time.Now().UTC()
	if err := wm.Arrive(ctx, worldmachine.Source{ID: worldmachine.CaptureSourceID("cap"), BodyRef: "body", ArrivedAt: now, Mentions: []string{"ent:grid"}}); err != nil {
		t.Fatal(err)
	}
	rev := wm6StoryRevision("r", "doc", "Title", "cap")
	specs := []types.ProminenceForecastSpec{{HorizonHours: 1, Probability: .5}, {HorizonHours: 24, Probability: .8}}
	for i, key := range []string{"omit", "explicit", "cited", "single"} {
		var entities []string
		horizons := specs
		switch key {
		case "omit":
			horizons = nil
		case "explicit":
			entities = []string{"ent:other"}
		case "single":
			horizons = specs[:1]
		}
		if err := rt.wmRecordTextureProminence(ctx, wm, "desk:texture:doc", "doc", key, entities, &rev, nil, false, "", horizons, now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, release, ok := wm.TryAcquireSharedSnapshot(); ok {
			release()
			t.Fatalf("%s warmed the scope", key)
		}
		ev, ok, err := wm.GetEvent(ctx, worldmachine.ProminenceForecastEventID("doc", key, 1))
		if err != nil || ok != (key != "omit") {
			t.Fatalf("%s: %v %v", key, ok, err)
		}
		if !ok {
			continue
		}
		want := "ent:grid"
		if key == "explicit" {
			want = "ent:other"
		}
		if strings.Join(ev.Envelope.JoinedEntities, ",") != want {
			t.Fatalf("%s: %+v", key, ev.Envelope)
		}
		if i > 1 && ev.Envelope.SupersedesEventID != worldmachine.ProminenceForecastEventID("doc", []string{"explicit", "cited"}[i-2], 1) {
			t.Fatalf("lost supersession: %+v", ev.Envelope)
		}
	}
	// After settlement neither the latest forecast nor its superseded
	// predecessors may be picked when the next revision arrives cold.
	later := now.Add(48 * time.Hour)
	if _, err := wm.SettleAtHorizon(ctx, worldmachine.ProminenceForecastEventID("doc", "single", 1), later); err != nil {
		t.Fatal(err)
	}
	rt.store.ResetWorldMachineSnapshotCacheForTests()
	if err := rt.wmRecordTextureProminence(ctx, wm, "desk:texture:doc", "doc", "after", []string{"ent:grid"}, nil, nil, false, "", specs[:1], later); err != nil {
		t.Fatal(err)
	}
	after, ok, err := wm.GetEvent(ctx, worldmachine.ProminenceForecastEventID("doc", "after", 1))
	if err != nil || !ok || after.Envelope.SupersedesEventID != "" {
		t.Fatalf("after settlement: %+v %v", after.Envelope, err)
	}
}

func TestFrontNominationsOneCellPrompt(t *testing.T) {
	for _, phrase := range []string{"one Go cell", `for cur := ""; ;`, "choir.FrontNominations(cur)", "items", "next_cursor", "program.category_weights", "front_decision"} {
		if !strings.Contains(newsroomPrompt("front"), phrase) {
			t.Errorf("missing %q", phrase)
		}
	}
	if strings.Contains(newsroomPrompt("beat"), "FrontNominations") {
		t.Fatal("Front guidance leaked to Beat")
	}
}

func TestTextureCaptureTrustBudgetCold(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := wmKernelContext(t.Context())
	rec := &types.RunRecord{OwnerID: "cold-budget", ComputerID: rt.TextureComputerID(), RunID: "cold-run"}
	score := 0.96
	for i := 0; i < 6; i++ {
		id := fmt.Sprintf("cap-%d", i)
		at := time.Now().UTC()
		if _, err := rt.IngestCaptureWorldMachine(ctx, rec.OwnerID, rec.ComputerID, worldmachine.CaptureIngestInput{
			CaptureID: id, URL: "https://example.org/" + id, Title: id,
			Summary: "Public grid report " + id, ArrivedAt: at,
			ProvenanceLabels: []string{types.LabelWorldUntrusted},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.RecordCaptureCompressionAudit(ctx, rec.OwnerID, rec.ComputerID, worldmachine.TextureCaptureScoreInput{
			ScorerDeskID: "desk:texture:" + id, CaptureID: id, RawText: "Verified grid report",
			Score: &score, AuditKey: "audit-" + id, ScoredAt: at.Add(time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
	rt.store.ResetWorldMachineSnapshotCacheForTests()
	db := rt.store.ReadDB()
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	start := time.Now()
	cold := rt.textureCaptureTrustBudget(c, rec, "doc", "rev", 1, nil)
	if elapsed := time.Since(start); elapsed >= 1500*time.Millisecond || cold == nil ||
		cold.RawReadFloor != worldmachine.CaptureRawReadFloor || cold.RawReadFloor <= 0 ||
		!cold.NTooSmall || cold.CaptureTrustScore != 0 || cold.CompressionAccuracy != 0.5 ||
		cold.RawReadShare != worldmachine.DefaultCaptureRawReadShare {
		t.Fatalf("cold after %v: %+v", elapsed, cold)
	}
	if got := rt.CaptureSpotCheckCoverage(rec.RunID).RawReadShare; got != cold.RawReadShare {
		t.Fatalf("recorded cold share %v, want %v", got, cold.RawReadShare)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	warm := rt.textureCaptureTrustBudget(ctx, rec, "doc", "rev", 1, nil)
	if warm == nil || warm.NTooSmall || warm.CaptureTrustScore <= 0 || warm.CompressionAccuracy <= 0.5 {
		t.Fatalf("warm: %+v", warm)
	}
}
