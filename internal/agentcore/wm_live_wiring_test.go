package agentcore

// Live wiring of K9/K15 newsroom surprise routing, emergent beat promotion, and
// multi-horizon prominence writes. Ways this can fail (failure list first):
//
//  W1 A real capture arrival commits a downward surprise cast through the
//     production ingestion path, or the same arrivals cast twice.
//  W2 Emergent offbeats clusters from real arrivals are only promoted when
//     DetectAndPromoteEmergentBeats is called by hand, never by the live
//     horizon sweep; or the sweep promotes some arbitrary capped number, or
//     re-promotes / appends on a rescan.
//  W3 A live Texture wake with no explicit ProminenceHorizons writes no
//     world-machine prominence forecasts (or one horizon instead of the
//     canonical ladder), or fails to derive topical entities from its cited
//     captures, so StoryProminenceScore has no prominence.
//  W4 The early RecordTextureWriteProminence + later turn bundle duplicate
//     events or drop the run's IFC provenance labels.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func TestWMLiveArrivalCastsSurprisesAndSweepPromotesEmergentBeats(t *testing.T) { // W1 W2
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm-live-w", rt.TextureComputerID()
	rt.selfdevRouteOwnerID = owner
	t0 := time.Now().UTC().Add(-10 * time.Minute)

	if _, err := rt.BootstrapNewsroomTree(ctx, owner, computer, []worldmachine.NewsroomBeatSpec{
		{Slug: "energy", Label: "Energy", TopicEntities: []string{"entity:ercot"}, TopicTags: []string{"energy"}},
	}); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}
	fcFront, err := rt.RecordNewsroomGroundForecast(ctx, owner, computer, worldmachine.ParentGroundForecastInput{
		ForecastID:     "wm:ground:front:live-wiring-ercot",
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

	// Real arrivals: one surprise cluster on the energy beat plus two
	// independent unowned 3-outlet clusters for emergent promotion.
	rt.ingestCapturesWorldMachine(ctx, owner, computer, "rss:reuters", []sourcegraph.CapturedItem{
		{
			CaptureID: "cap-live-ercot-1",
			URL:       "https://www.reuters.com/energy/ercot-live-1",
			Title:     "ERCOT declares sudden grid reserve emergency",
			Summary:   "ERCOT issued an emergency alert across Texas power grids.",
			Outlet:    "reuters.com",
		},
		{
			CaptureID: "cap-live-stell-1",
			URL:       "https://www.reuters.com/science/live-stell-1",
			Title:     "Aurelia Stellarator achieves record plasma confinement",
			Summary:   "Aurelia Stellarator researchers report sustained fusion milestone.",
			Outlet:    "reuters.com",
		},
		{
			CaptureID: "cap-live-stell-2",
			URL:       "https://apnews.com/science/live-stell-2",
			Title:     "Aurelia Stellarator test confirms net plasma gain",
			Summary:   "Aurelia Stellarator team publishes independent verification.",
			Outlet:    "apnews.com",
		},
		{
			CaptureID: "cap-live-stell-3",
			URL:       "https://www.bbc.co.uk/news/live-stell-3",
			Title:     "Aurelia Stellarator breakthrough draws global energy interest",
			Summary:   "Aurelia Stellarator scientists detail next reactor phase.",
			Outlet:    "bbc.co.uk",
		},
		{
			CaptureID: "cap-live-batt-1",
			URL:       "https://www.reuters.com/tech/live-batt-1",
			Title:     "Helios Grid Battery ships sodium storage cells",
			Summary:   "Helios Grid Battery began shipping sodium grid storage.",
			Outlet:    "reuters.com",
		},
		{
			CaptureID: "cap-live-batt-2",
			URL:       "https://apnews.com/tech/live-batt-2",
			Title:     "Helios Grid Battery factory opens second line",
			Summary:   "Helios Grid Battery expanded production capacity.",
			Outlet:    "apnews.com",
		},
		{
			CaptureID: "cap-live-batt-3",
			URL:       "https://www.bbc.co.uk/news/live-batt-3",
			Title:     "Helios Grid Battery wins grid storage contract",
			Summary:   "Helios Grid Battery won a new utility contract.",
			Outlet:    "bbc.co.uk",
		},
	})
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}

	// W1: production arrival path cast a downward surprise to the energy beat.
	tree, err := rt.WorldMachineNewsroomTree(ctx, owner, computer)
	if err != nil {
		t.Fatalf("WorldMachineNewsroomTree: %v", err)
	}
	sawCast := false
	for _, c := range tree.RecentSurpriseCasts {
		if c.ParentForecastID == fcFront.Envelope.ID && c.TargetChildDeskID == worldmachine.NewsroomBeatEntityID("energy") {
			sawCast = true
		}
	}
	if !sawCast {
		t.Fatalf("live arrival path recorded no surprise cast to energy: %+v", tree.RecentSurpriseCasts)
	}
	// Re-casting the same sources is idempotent.
	wm := rt.store.WorldMachine(owner, computer)
	beforeCastSnap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.CastNewsroomSurprises(ctx, owner, computer, []string{worldmachine.CaptureSourceID("cap-live-ercot-1")}, worldmachine.SurpriseCastOptions{}, time.Now().UTC()); err != nil {
		t.Fatalf("CastNewsroomSurprises repeat: %v", err)
	}
	afterCastSnap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterCastSnap.Events) != len(beforeCastSnap.Events) {
		t.Fatalf("repeat CastNewsroomSurprises appended events: %d -> %d", len(beforeCastSnap.Events), len(afterCastSnap.Events))
	}

	// W2: live horizon sweep (no manual DetectAndPromote call) promotes BOTH
	// emergent clusters without any arbitrary cap.
	now := time.Now().UTC()
	if _, err := rt.runWMHorizonSweepPass(ctx, now); err != nil {
		t.Fatalf("runWMHorizonSweepPass: %v", err)
	}
	snapAfter, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	promotedBeats := 0
	for id, ent := range snapAfter.Entities {
		if worldmachine.IsNewsroomBeat(id) && ent.Metadata[worldmachine.NewsroomEmergentKey] == "true" {
			promotedBeats++
		}
	}
	if promotedBeats < 2 {
		t.Fatalf("sweep promoted %d emergent beats, want both clusters (>=2); beats=%v", promotedBeats, snapAfter.Entities)
	}
	// Rescan / crash-restart style repeat appends nothing.
	if _, err := rt.runWMHorizonSweepPass(ctx, now.Add(time.Minute)); err != nil {
		t.Fatalf("second runWMHorizonSweepPass: %v", err)
	}
	snapAgain, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapAgain.Events) != len(snapAfter.Events) {
		t.Fatalf("horizon sweep rescan appended events: %d -> %d", len(snapAfter.Events), len(snapAgain.Events))
	}
	if len(snapAgain.Entities) != len(snapAfter.Entities) {
		t.Fatalf("horizon sweep rescan added entities: %d -> %d", len(snapAfter.Entities), len(snapAgain.Entities))
	}
}

func TestWMLiveTextureWakeWritesDefaultMultiHorizonProminence(t *testing.T) { // W3 W4
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner, computer := "owner-wm-prom-live", "comp-wm-prom-live"
	rt.cfg.ComputerID = computer
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	wm := rt.store.WorldMachine(owner, computer)
	_ = wm6AttachExternalCapture(t, wm, "cap-prom-1", "reuters.com", []string{"ent:tsmc"}, t0)
	rt.SetTextureCaptures(wm6FakeCaptures{
		byKey: map[string]texturewrite.Capture{
			"cap-prom-1": {Doc: "cap-prom-1", URL: "https://www.reuters.com/tech/prom-1/", Blocks: wm6ProseBlocks("TSMC announced expansion plans in Japan.")},
		},
	})

	wctx := objectgraph.WithWriter(ctx, objectgraph.WriterTexture)
	for _, def := range []struct {
		docID    string
		revID    string
		headline string
	}{
		{"doc-default-prom", "rev-default-prom-1", "TSMC expands capacity"},
		{"doc-early-prom", "rev-early-prom-1", "TSMC expands again"},
	} {
		if err := rt.store.CreateDocument(wctx, types.Document{
			DocID: def.docID, OwnerID: owner, ComputerID: computer, Title: def.headline, CreatedAt: t0, UpdatedAt: t0,
		}); err != nil {
			t.Fatalf("CreateDocument(%s): %v", def.docID, err)
		}
		rev := wm6StoryRevision(def.revID, def.docID, def.headline, "cap-prom-1")
		rev.OwnerID = owner
		rev.AuthorKind = types.AuthorUser
		rev.CreatedAt = t0
		if err := rt.store.CreateRevision(wctx, rev); err != nil {
			t.Fatalf("CreateRevision(%s): %v", def.revID, err)
		}
	}

	// W3: live write with NO ProminenceHorizons must emit ZERO synthetic 0.5
	// default prominence events (no fabricated prominence).
	turn := yaegikernel.TextureTurn{
		Write: &yaegikernel.TextureWrite{
			Edits: "@insert end\n# TSMC expands capacity\n",
			Why:   "live wake without explicit prominence horizons",
			Tense: "nowcast",
		},
		Handles: map[string]texturewrite.Source{
			"r1.c1": {Handle: "r1.c1", CaptureID: "cap-prom-1", URL: "https://www.reuters.com/tech/prom-1/"},
		},
	}
	body, _ := json.Marshal(turn)
	r, _ := wmTestReduction(rt, deskmanifest.DocumentCustodianName(), deskmanifest.DocumentCustodianName()+":doc-default-prom", owner, computer, "cell-wm-prom-default")
	r.scope.ChannelID = "doc-default-prom"
	if err := r.bundleWorldMachineForTextureTurn(ctx, yaegikernel.StagedIntent{Body: string(body)}, "rev-default-prom-1", "id-default-prom"); err != nil {
		t.Fatalf("bundleWorldMachineForTextureTurn: %v", err)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range worldmachine.ProminenceHorizonsHours {
		id := worldmachine.ProminenceForecastEventID("doc-default-prom", "rev-default-prom-1", h)
		if _, ok := snap.Events[id]; ok {
			t.Fatalf("omitted prominence_horizons fabricated synthetic event %s for horizon %dh", id, h)
		}
	}
	sum, err := rt.StoryProminenceScore(ctx, owner, computer, "doc-default-prom", t0.Add(time.Hour))
	if err != nil || sum.HasProminence {
		t.Fatalf("StoryProminenceScore without declarations = %+v err=%v, want HasProminence=false", sum, err)
	}

	// W4: the early live-write record with explicit multi-horizon declarations
	// (run before auto-publish) and the later turn bundle are idempotent,
	// join the cited capture's topical entity, and preserve IFC labels.
	rec := &types.RunRecord{
		RunID:        "run-early-prom",
		OwnerID:      owner,
		ComputerID:   computer,
		AgentID:      deskmanifest.DocumentCustodianName() + ":doc-early-prom",
		AgentProfile: deskmanifest.DocumentCustodianName(),
		ChannelID:    "doc-early-prom",
	}
	rt.taintRun(rec.RunID, types.NewLabelSet(types.PublisherLabel("partner_wire"), types.LabelWorldUntrusted))
	earlyWrite := &yaegikernel.TextureWrite{
		Edits: "@insert end\n# TSMC expands again\n",
		Why:   "early prominence record",
		Tense: "nowcast",
		ProminenceHorizons: []types.ProminenceForecastSpec{
			{HorizonHours: 1, Probability: 0.80, Summary: "Immediate supplier reactions"},
			{HorizonHours: 24, Probability: 0.85, Summary: "Market and trade coverage"},
			{HorizonHours: 168, Probability: 0.55, Summary: "Weekly semiconductor follow-up"},
			{HorizonHours: 720, Probability: 0.30, Summary: "Monthly fab roadmap impact"},
		},
	}
	if err := rt.RecordTextureWriteProminence(ctx, rec, "doc-early-prom", "rev-early-prom-1", earlyWrite); err != nil {
		t.Fatalf("RecordTextureWriteProminence: %v", err)
	}
	if err := rt.RecordTextureWriteProminence(ctx, rec, "doc-early-prom", "rev-early-prom-1", earlyWrite); err != nil {
		t.Fatalf("RecordTextureWriteProminence repeat: %v", err)
	}
	earlySnap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	beforeBundleEvents := len(earlySnap.Events)
	rEarly, _ := wmTestReduction(rt, deskmanifest.DocumentCustodianName(), deskmanifest.DocumentCustodianName()+":doc-early-prom", owner, computer, "cell-wm-prom-early")
	rEarly.scope.ChannelID = "doc-early-prom"
	earlyTurn := yaegikernel.TextureTurn{Write: earlyWrite}
	earlyBody, _ := json.Marshal(earlyTurn)
	if err := rEarly.bundleWorldMachineForTextureTurn(ctx, yaegikernel.StagedIntent{Body: string(earlyBody)}, "rev-early-prom-1", "id-early-prom"); err != nil {
		t.Fatalf("bundle after early: %v", err)
	}
	earlyAfter, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range worldmachine.ProminenceHorizonsHours {
		id := worldmachine.ProminenceForecastEventID("doc-early-prom", "rev-early-prom-1", h)
		ev, ok := earlyAfter.Events[id]
		if !ok {
			t.Fatalf("missing early prominence event %s", id)
		}
		if got := worldmachine.ProminenceValueProvenance(ev); got != worldmachine.ProminenceValueDeclared {
			t.Fatalf("%s provenance = %q, want %q", id, got, worldmachine.ProminenceValueDeclared)
		}
		if !types.NewLabelSet(ev.Envelope.ProvenanceLabels...).Has(types.PublisherLabel("partner_wire")) {
			t.Fatalf("%s lost partner_wire provenance label: %v", id, ev.Envelope.ProvenanceLabels)
		}
	}
	revSum, err := rt.StoryRevisionProminenceScore(ctx, owner, computer, "doc-early-prom", "rev-early-prom-1", t0.Add(time.Hour))
	if err != nil || !revSum.HasProminence || len(revSum.Horizons) != len(worldmachine.ProminenceHorizonsHours) || revSum.Score <= 0.5 {
		t.Fatalf("StoryRevisionProminenceScore = %+v (err=%v), want declared 4-horizon score > 0.5", revSum, err)
	}
	// Each horizon is one event; the later bundle adds only its revision event
	// (not duplicate prominence events).
	promCount := 0
	for id := range earlyAfter.Events {
		if _, ok := earlySnap.Events[id]; !ok {
			if len(id) >= len("wm:prominence:") && id[:len("wm:prominence:")] == "wm:prominence:" {
				promCount++
			}
		}
	}
	if promCount != 0 {
		t.Fatalf("later bundle appended %d duplicate prominence events (events %d -> %d)", promCount, beforeBundleEvents, len(earlyAfter.Events))
	}
}
