package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// wm6FakeCaptures serves canned block captures for L9 and wm_bundle tests.
type wm6FakeCaptures struct {
	byKey map[string]texturewrite.Capture
}

func (f wm6FakeCaptures) CaptureBlocks(_ context.Context, _ string, handleOrURL string) (texturewrite.Capture, error) {
	if c, ok := f.byKey[handleOrURL]; ok {
		return c, nil
	}
	return texturewrite.Capture{}, texturewrite.ErrNotCaptured
}

func wm6StoryRevision(revID, docID, headline string, citedDocs ...string) types.Revision {
	inline := []texturedoc.Node{{Type: "text", Text: "Lead paragraph reporting verified developments. "}}
	entities := make([]texturedoc.SourceEntity, 0, len(citedDocs))
	for i, doc := range citedDocs {
		seID := "se-" + string(rune('a'+i))
		inline = append(inline, texturedoc.Node{
			Type: "source_ref",
			Attrs: map[string]any{
				"id":               "ref-" + string(rune('a'+i)),
				"source_entity_id": seID,
				"ref": map[string]any{
					"doc":     doc,
					"version": "v1",
					"quote":   "Reported statement number " + string(rune('A'+i)),
				},
			},
		})
		entities = append(entities, texturedoc.SourceEntity{
			SourceEntityID: seID,
			Target:         texturedoc.SourceTarget{Kind: "web_url", URI: "https://example.test/" + doc},
			Display:        texturedoc.SourceDisplay{Mode: "numbered_ref", Title: doc},
			Evidence:       texturedoc.SourceEvidence{State: "confirms", OpenSurface: "source"},
			Provenance:     texturedoc.SourceEntityProvenance{CreatedBy: "texture"},
		})
	}
	bodyDoc := texturedoc.StructuredTextureDoc{
		Schema: texturedoc.SchemaV1,
		Doc: texturedoc.Node{
			Type:  "doc",
			Attrs: map[string]any{"id": docID},
			Content: []texturedoc.Node{
				{
					Type:    "heading",
					Attrs:   map[string]any{"id": "h-1", "level": 1},
					Content: []texturedoc.Node{{Type: "text", Text: headline}},
				},
				{
					Type:    "paragraph",
					Attrs:   map[string]any{"id": "p-1"},
					Content: inline,
				},
			},
		},
	}
	raw, _ := json.Marshal(bodyDoc)
	rawEntities, _ := json.Marshal(entities)
	return types.Revision{
		RevisionID:     revID,
		DocID:          docID,
		VersionNumber:  0,
		BodyDoc:        raw,
		SourceEntities: rawEntities,
	}
}

func wm6ProseBlocks(text string) []quotematch.Block {
	return []quotematch.Block{{ID: "b1", Text: text}}
}

func wm6AttachExternalCapture(t *testing.T, wm *worldmachine.Store, captureID, publisher string, mentions []string, at time.Time) string {
	t.Helper()
	ctx := context.Background()
	srcID := worldmachine.CaptureSourceID(captureID)
	evID := worldmachine.CaptureOutcomeEventID(captureID)
	if err := wm.Arrive(ctx, worldmachine.Source{
		ID:              srcID,
		ArrivedAt:       at,
		BodyRef:         "cap:" + captureID,
		OriginPublisher: publisher,
		Mentions:        mentions,
	}); err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) {
		t.Fatalf("Arrive(%s): %v", srcID, err)
	}
	if err := wm.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               evID,
			AuthorEntityID:   worldmachine.CaptureDeskEntityID,
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingSources,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        at,
		},
	}); err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) {
		t.Fatalf("OpenOutcomeEvent(%s): %v", evID, err)
	}
	if err := wm.Attach(ctx, srcID, evID, worldmachine.CaptureDeskEntityID, at); err != nil && !errors.Is(err, worldmachine.ErrAlreadyAttached) {
		t.Fatalf("Attach(%s->%s): %v", srcID, evID, err)
	}
	return evID
}

// First falsifiable probe for K9 Station WM6 Deliverable 1 (Law L9 gate):
//  1. Citing ONLY two own-host Choir-story captures with zero external outlets underneath is HELD.
//  2. Citing a Choir story backed by >= 2 underlying external outlets PASSES L9.
//  3. Citing 1 external outlet + 1 Choir story backed by a DIFFERENT external outlet PASSES,
//     whereas 1 external outlet + 1 Choir story backed by the SAME external outlet is HELD.
//  4. Proxy-wrapped Choir host URL (r.jina.ai/https://choir.news/...) never counts as external.
func TestL9CitedOutletsAndPublishPreconditionHold(t *testing.T) {
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner := "owner-l9"
	computer := "comp-l9"
	rt.cfg.ComputerID = computer
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	wm := rt.store.WorldMachine(owner, computer)
	capReuters := wm6AttachExternalCapture(t, wm, "cap-reuters", "reuters.com", []string{"ent:grid"}, t0)
	capAP := wm6AttachExternalCapture(t, wm, "cap-ap", "apnews.com", []string{"ent:grid"}, t0.Add(time.Minute))

	commitStoryRev := func(docID, revID string, citeTargets ...string) string {
		evID := wmTextureRevEventID(revID)
		authorID := wmStoryDeskEntityID(docID)
		if err := wm.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID:               evID,
				AuthorEntityID:   authorID,
				Stroke:           worldmachine.StrokeOutcome,
				Tense:            worldmachine.TenseNowcast,
				BackingKind:      worldmachine.BackingClaim,
				InterventionMode: worldmachine.InterventionBaseline,
				CreatedAt:        t0.Add(2 * time.Minute),
				JoinedEntities:   []string{"doc:" + docID, authorID, "ent:grid"},
				TopicTags:        []string{"document:write", "doc:" + docID, "version:v1"},
			},
			Payload: &worldmachine.EventPayload{
				Claim: &worldmachine.ClaimSpec{Probability: 1.0, TargetKind: "texture_revision", Summary: docID},
			},
		}); err != nil {
			t.Fatalf("Call %s: %v", evID, err)
		}
		for _, target := range citeTargets {
			kind := worldmachine.CiteSupports
			if strings.HasPrefix(target, "wm:texture_rev:") {
				kind = worldmachine.CiteTranscludes
			}
			if err := wm.Cite(ctx, worldmachine.Citation{
				FromEventID:    evID,
				ToEventID:      target,
				Kind:           kind,
				CreatedAt:      t0.Add(3 * time.Minute),
				AuthorEntityID: authorID,
			}); err != nil {
				t.Fatalf("Cite %s->%s: %v", evID, target, err)
			}
		}
		return evID
	}

	// Choir stories:
	// - doc-zero-a, doc-zero-b: zero external outlets underneath
	// - doc-two: backed by BOTH reuters.com and apnews.com
	// - doc-reuters-only: backed by reuters.com only
	// - doc-ap-only: backed by apnews.com only
	// - doc-chain: transcludes doc-two (recursive L9 check)
	commitStoryRev("doc-zero-a", "rev-zero-a")
	commitStoryRev("doc-zero-b", "rev-zero-b")
	revTwo := commitStoryRev("doc-two", "rev-two", capReuters, capAP)
	commitStoryRev("doc-reuters-only", "rev-reuters-only", capReuters)
	commitStoryRev("doc-ap-only", "rev-ap-only", capAP)
	commitStoryRev("doc-chain", "rev-chain", revTwo)

	pubTwoShort := shortPubIDSuffix(types.StoryPublicationID(owner, "doc-two"))
	prose := wm6ProseBlocks("Grid operators reported reserve margins fell below emergency thresholds on Tuesday morning.")
	rt.SetTextureCaptures(wm6FakeCaptures{
		byKey: map[string]texturewrite.Capture{
			"cap-choir-zero-a": {Doc: "cap-choir-zero-a", URL: "https://choir.news/pub/texture/doc-zero-a/v1", Blocks: prose},
			"cap-choir-zero-b": {Doc: "cap-choir-zero-b", URL: "https://autopaper.choir.news/pub/texture/doc-zero-b", Blocks: prose},
			"cap-choir-two":    {Doc: "cap-choir-two", URL: "https://choir.news/pub/texture/grid-margins-" + pubTwoShort + "/v1", Blocks: prose},
			"cap-choir-reut":   {Doc: "cap-choir-reut", URL: "https://choir.news/pub/texture/doc-reuters-only", Blocks: prose},
			"cap-choir-ap":     {Doc: "cap-choir-ap", URL: "https://choir.news/pub/texture/doc-ap-only", Blocks: prose},
			"cap-choir-chain":  {Doc: "cap-choir-chain", URL: "https://choir.news/pub/texture/doc-chain", Blocks: prose},
			"cap-proxy-choir":  {Doc: "cap-proxy-choir", URL: "https://r.jina.ai/https://choir.news/pub/texture/doc-zero-a", Blocks: prose},
			"cap-ext-reuters":  {Doc: "cap-ext-reuters", URL: "https://www.reuters.com/world/grid-alert-2026/", Blocks: prose},
		},
	})

	check := func(name string, cited ...string) ([]string, string) {
		t.Helper()
		rev := wm6StoryRevision("rev-"+name, "doc-"+name, "Grid reserve margins tighten across Texas", cited...)
		v := StoryVersion{OwnerID: owner, ComputerID: computer, DocID: "doc-" + name, RevisionID: rev.RevisionID, Revision: 1}
		outlets, _, err := rt.citedOutletsInScope(ctx, owner, computer, v.DocID, rev)
		if err != nil {
			t.Fatalf("%s: citedOutletsInScope error: %v", name, err)
		}
		held := rt.publishPreconditionHold(ctx, owner, v, rev)
		return outlets, held
	}

	// Probe 1: TWO own-host Choir stories with ZERO underlying external outlets -> HELD!
	if outlets, held := check("two-choir-zero", "cap-choir-zero-a", "cap-choir-zero-b"); len(outlets) != 0 || held == "" {
		t.Fatalf("Probe 1 failed: two own-host Choir stories with 0 external outlets must be HELD; got outlets=%v held=%q", outlets, held)
	}

	// Probe 2: ONE Choir story backed by >= 2 underlying external outlets -> PASSES!
	if outlets, held := check("one-choir-two-ext", "cap-choir-two"); len(outlets) != 2 || held != "" {
		t.Fatalf("Probe 2 failed: Choir story backed by 2 external outlets must PASS; got outlets=%v held=%q", outlets, held)
	}

	// Probe 3a: 1 external (reuters.com) + 1 Choir story backed by DIFFERENT external (apnews.com) -> PASSES!
	if outlets, held := check("ext-plus-diff-choir", "cap-ext-reuters", "cap-choir-ap"); len(outlets) != 2 || held != "" {
		t.Fatalf("Probe 3a failed: reuters + Choir(apnews) must PASS; got outlets=%v held=%q", outlets, held)
	}

	// Probe 3b: 1 external (reuters.com) + 1 Choir story backed by SAME external (reuters.com) -> HELD!
	if outlets, held := check("ext-plus-same-choir", "cap-ext-reuters", "cap-choir-reut"); len(outlets) != 1 || outlets[0] != "reuters.com" || held == "" {
		t.Fatalf("Probe 3b failed: reuters + Choir(reuters) must be HELD (only 1 distinct outlet); got outlets=%v held=%q", outlets, held)
	}

	// Probe 4: Recursive Choir transclusion chain (doc-chain -> doc-two -> [reuters.com, apnews.com]) -> PASSES!
	if outlets, held := check("recursive-chain", "cap-choir-chain"); len(outlets) != 2 || held != "" {
		t.Fatalf("Probe 4 failed: recursive Choir chain backed by 2 external outlets must PASS; got outlets=%v held=%q", outlets, held)
	}

	// Probe 5: Proxy-wrapped Choir URL (r.jina.ai/https://choir.news/...) + 1 external -> HELD!
	if outlets, held := check("proxy-choir", "cap-ext-reuters", "cap-proxy-choir"); len(outlets) != 1 || held == "" {
		t.Fatalf("Probe 5 failed: proxy-wrapped Choir URL must not count as external outlet; got outlets=%v held=%q", outlets, held)
	}
}

// Verifies wm_bundle.go emits real wm_cites (CiteSupports for captures without
// calling Attach, CiteTranscludes for cited own-host Choir stories,
// CitePrediction for explicit cited predictions) and multi-horizon prominence
// forecasts joined strictly to topical entities.
func TestWMBundleTextureCitesAndProminence(t *testing.T) {
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner := "owner-bundle-wm6"
	computer := "comp-bundle-wm6"
	rt.cfg.ComputerID = computer
	t0 := time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC)

	wm := rt.store.WorldMachine(owner, computer)
	capEvID := wm6AttachExternalCapture(t, wm, "cap-reuters-1", "reuters.com", []string{"ent:tsmc"}, t0)

	// Pre-existing Choir story event to transclude.
	citedStoryEvID := wmTextureRevEventID("rev-prior-1")
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               citedStoryEvID,
			AuthorEntityID:   wmStoryDeskEntityID("doc-prior"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0,
			JoinedEntities:   []string{"doc:doc-prior", "ent:tsmc"},
			TopicTags:        []string{"document:write", "doc:doc-prior"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 1.0, TargetKind: "texture_revision", Summary: "Prior TSMC report"},
		},
	}); err != nil {
		t.Fatalf("Call prior story: %v", err)
	}

	// Pre-existing forecast event to cite as CitePrediction.
	predEvID := "fc:beat:semiconductors:1"
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               predEvID,
			AuthorEntityID:   worldmachine.NewsroomBeatEntityID("semiconductors"),
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0,
			Horizon:          t0.Add(24 * time.Hour),
			JoinedEntities:   []string{"ent:tsmc"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 0.72, Horizon: t0.Add(24 * time.Hour), TargetKind: worldmachine.ProminenceTargetKind, Summary: "TSMC fab announcement"},
		},
	}); err != nil {
		t.Fatalf("Call prediction: %v", err)
	}

	// Pre-existing external capture that is present in turn.Handles (read) but
	// NOT cited in the written revision body (Seat 2 B3: must NOT get CiteSupports!).
	capUnreadEvID := wm6AttachExternalCapture(t, wm, "cap-unread-ap", "apnews.com", []string{"ent:tsmc"}, t0)

	rt.SetTextureCaptures(wm6FakeCaptures{
		byKey: map[string]texturewrite.Capture{
			"cap-reuters-1": {Doc: "cap-reuters-1", URL: "https://www.reuters.com/tech/tsmc-2026/", Blocks: wm6ProseBlocks("TSMC announced expansion plans in Japan.")},
			"cap-choir-1":   {Doc: "cap-choir-1", URL: "https://choir.news/pub/texture/doc-prior", Blocks: wm6ProseBlocks("Earlier Autopaper coverage of TSMC expansion.")},
			"cap-unread-ap": {Doc: "cap-unread-ap", URL: "https://apnews.com/article/tsmc-japan-2026", Blocks: wm6ProseBlocks("AP coverage read during research but not cited in body.")},
		},
	})

	// Persist a real committed revision whose BodyDoc cites ONLY cap-reuters-1 and cap-choir-1.
	wctx := objectgraph.WithWriter(ctx, objectgraph.WriterTexture)
	if err := rt.store.CreateDocument(wctx, types.Document{
		DocID:      "doc-new",
		OwnerID:    owner,
		ComputerID: computer,
		Title:      "TSMC expands",
		CreatedAt:  t0,
		UpdatedAt:  t0,
	}); err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	committedRev := wm6StoryRevision("rev-new-1", "doc-new", "TSMC expands", "cap-reuters-1", "cap-choir-1")
	committedRev.OwnerID = owner
	committedRev.AuthorKind = types.AuthorUser
	committedRev.CreatedAt = t0
	if err := rt.store.CreateRevision(wctx, committedRev); err != nil {
		t.Fatalf("CreateRevision: %v", err)
	}

	turn := yaegikernel.TextureTurn{
		Write: &yaegikernel.TextureWrite{
			Edits:    "@insert end\n# TSMC expands\n",
			Why:      "Add TSMC fab expansion with multi-horizon prominence",
			Tense:    "nowcast",
			Entities: []string{"ent:tsmc", "ent:japan"},
			ProminenceHorizons: []types.ProminenceForecastSpec{
				{HorizonHours: 1, Probability: 0.7, RangeMin: wmTestFloat(1), RangeMax: wmTestFloat(5), Tense: "forecast"},
				{HorizonHours: 24, Probability: 0.85, Tense: "forecast"},
			},
			CitedPredictions: []string{predEvID},
		},
		Handles: map[string]texturewrite.Source{
			"r1.c1": {Handle: "r1.c1", CaptureID: "cap-reuters-1", URL: "https://www.reuters.com/tech/tsmc-2026/"},
			"r1.c2": {Handle: "r1.c2", CaptureID: "cap-choir-1", URL: "https://choir.news/pub/texture/doc-prior"},
			"r1.c3": {Handle: "r1.c3", CaptureID: "cap-unread-ap", URL: "https://apnews.com/article/tsmc-japan-2026"},
		},
	}
	body, _ := json.Marshal(turn)
	r, _ := wmTestReduction(rt, deskmanifest.DocumentCustodianName(), deskmanifest.DocumentCustodianName()+":doc-new", owner, computer, "cell-wm6-1")
	r.scope.ChannelID = "doc-new"

	beforeSnap, _ := wm.Snapshot(ctx)
	beforeBackings := len(beforeSnap.Backings)

	if err := r.bundleWorldMachineForTextureTurn(ctx, yaegikernel.StagedIntent{Body: string(body)}, "rev-new-1", "id-new-1"); err != nil {
		t.Fatalf("bundleWorldMachineForTextureTurn: %v", err)
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	// Law L2: Texture revision commit MUST NEVER call Attach / mutate Backings.
	if len(snap.Backings) != beforeBackings {
		t.Fatalf("backings changed from %d to %d (Law L2 violated)", beforeBackings, len(snap.Backings))
	}

	revEvID := wmTextureRevEventID("rev-new-1")
	sawSupports, sawTranscludes, sawPrediction, sawUnread := false, false, false, false
	for _, c := range snap.Citations {
		if c.FromEventID != revEvID {
			continue
		}
		switch {
		case c.ToEventID == capEvID && c.Kind == worldmachine.CiteSupports:
			sawSupports = true
		case c.ToEventID == capUnreadEvID:
			sawUnread = true
		case c.ToEventID == citedStoryEvID && c.Kind == worldmachine.CiteTranscludes:
			sawTranscludes = true
		case c.ToEventID == predEvID && c.Kind == worldmachine.CitePrediction:
			sawPrediction = true
		}
	}
	if !sawSupports || !sawTranscludes || !sawPrediction || sawUnread {
		t.Fatalf("unexpected citations: supports=%v transcludes=%v prediction=%v unread=%v (all=%+v)", sawSupports, sawTranscludes, sawPrediction, sawUnread, snap.Citations)
	}

	// Multi-horizon prominence events exist and join ONLY topical entities (never doc:).
	p1ID := worldmachine.ProminenceForecastEventID("doc-new", "rev-new-1", 1)
	p24ID := worldmachine.ProminenceForecastEventID("doc-new", "rev-new-1", 24)
	for _, pid := range []string{p1ID, p24ID} {
		ev, ok := snap.Events[pid]
		if !ok {
			t.Fatalf("missing prominence forecast event %s", pid)
		}
		for _, je := range ev.Envelope.JoinedEntities {
			if strings.HasPrefix(je, "doc:") || strings.HasPrefix(je, "desk:") {
				t.Fatalf("prominence event %s joined non-topical entity %q", pid, je)
			}
		}
	}

	// Self-citation stats and TopProminence surface in WorldView cleanly.
	wv := buildWorldViewSummary(snap, computer, yaegikernel.WorldViewPayload{}, time.Now().UTC())
	if wv.SelfCitation == nil || wv.SelfCitation.TranscludeCount != 1 || wv.SelfCitation.PredictionCiteCount != 1 || wv.SelfCitation.CaptureCiteCount != 1 {
		t.Fatalf("WorldView SelfCitation = %+v, want transclude=1 pred=1 capture=1", wv.SelfCitation)
	}
	if len(wv.TopProminence) == 0 || wv.TopProminence[0].StoryDocID != "doc-new" {
		t.Fatalf("WorldView TopProminence = %+v, want doc-new", wv.TopProminence)
	}
	if raw, err := marshalBoundedWorldView(wv); err != nil || len(raw) > worldViewMaxResponseBytes {
		t.Fatalf("marshalBoundedWorldView err=%v len=%d", err, len(raw))
	}
}

// Verifies Texture frame injection of RelatedStories (overlapping + lazy late
// citations from CitedBy) and Predictions with untrusted-data framing and IFC
// taint propagation, while strictly excluding owner-private events.
func TestTextureFrameRelatedStoriesAndPredictionsIFC(t *testing.T) {
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner := "owner-frame-wm6"
	computer := "comp-frame-wm6"
	t0 := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)

	wm := rt.store.WorldMachine(owner, computer)
	mustCall := func(ev worldmachine.Event) {
		t.Helper()
		if err := wm.Call(ctx, ev); err != nil {
			t.Fatalf("Call %s: %v", ev.Envelope.ID, err)
		}
	}
	// Target story A.
	mustCall(worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               wmTextureRevEventID("rev-a"),
			AuthorEntityID:   wmStoryDeskEntityID("doc-a"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0,
			JoinedEntities:   []string{"doc:doc-a", "ent:ercot"},
			TopicTags:        []string{"document:write", "doc:doc-a"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "Story A"}},
	})
	// Overlapping story B that also cites A lazily.
	mustCall(worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               wmTextureRevEventID("rev-b"),
			AuthorEntityID:   wmStoryDeskEntityID("doc-b"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(time.Hour),
			JoinedEntities:   []string{"doc:doc-b", "ent:ercot"},
			TopicTags:        []string{"document:write", "doc:doc-b"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "Overlapping beat story B"}},
	})
	if err := wm.Cite(ctx, worldmachine.Citation{
		FromEventID:    wmTextureRevEventID("rev-b"),
		ToEventID:      wmTextureRevEventID("rev-a"),
		Kind:           worldmachine.CiteTranscludes,
		CreatedAt:      t0.Add(time.Hour),
		AuthorEntityID: wmStoryDeskEntityID("doc-b"),
	}); err != nil {
		t.Fatalf("Cite B->A: %v", err)
	}
	// Owner-private overlapping story C — MUST NEVER leak into frame!
	mustCall(worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               wmTextureRevEventID("rev-priv"),
			AuthorEntityID:   wmStoryDeskEntityID("doc-priv"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(2 * time.Hour),
			JoinedEntities:   []string{"doc:doc-priv", "ent:ercot"},
			TopicTags:        []string{"document:write", "doc:doc-priv", "owner_private:doc"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "SECRET PRIVATE"}},
	})
	// Retrievable prediction bearing on ent:ercot.
	mustCall(worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               "fc:energy:ercot-1",
			AuthorEntityID:   worldmachine.NewsroomBeatEntityID("energy"),
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(30 * time.Minute),
			Horizon:          t0.Add(24 * time.Hour),
			JoinedEntities:   []string{"ent:ercot"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.8, Horizon: t0.Add(24 * time.Hour), TargetKind: worldmachine.ProminenceTargetKind, Summary: "ERCOT peak alert forecast"}},
	})

	_, related, preds, labels := rt.worldMachineFrameContext(ctx, owner, computer, "doc-a")
	if len(related) != 1 || related[0].DocID != "doc-b" {
		t.Fatalf("related = %+v, want only doc-b (doc-priv excluded)", related)
	}
	if len(preds) != 1 || preds[0].EventID != "fc:energy:ercot-1" {
		t.Fatalf("predictions = %+v, want only fc:energy:ercot-1", preds)
	}
	if !labels.Has(types.LabelWorldUntrusted) {
		t.Fatalf("IFC labels = %v, want %s", labels.Strings(), types.LabelWorldUntrusted)
	}

	rendered := (texturewrite.Frame{
		DocID:          "doc-a",
		RevisionID:     "rev-a",
		RelatedStories: related,
		Predictions:    preds,
	}).Render()
	if !strings.Contains(rendered, texturewrite.FrameRelatedHeader) || !strings.Contains(rendered, "doc-b") {
		t.Fatalf("rendered frame missing related stories section:\n%s", rendered)
	}
	if !strings.Contains(rendered, texturewrite.FramePredictionsHeader) || !strings.Contains(rendered, "fc:energy:ercot-1") {
		t.Fatalf("rendered frame missing predictions section:\n%s", rendered)
	}
	if strings.Contains(rendered, "SECRET PRIVATE") || strings.Contains(rendered, "doc-priv") {
		t.Fatalf("owner-private story leaked into rendered frame:\n%s", rendered)
	}
}

// Verifies SweepDueWorldMachineForecasts settles prominence forecasts via
// ProminenceCheck (count-aware) and never runs eagerly on crash boot (Law L6).
func TestWMHorizonSweepCrashSafeAndSettlesProminence(t *testing.T) {
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner := "owner-sweep"
	computer := "comp-sweep"
	rt.cfg.ComputerID = computer
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	wm := rt.store.WorldMachine(owner, computer)
	evs, err := worldmachine.RecordStoryProminenceForecasts(ctx, wm, worldmachine.StoryProminenceInput{
		StoryDocID:      "doc-prom",
		RevisionKey:     "rev-1",
		AuthorEntityID:  wmStoryDeskEntityID("doc-prom"),
		TopicalEntities: []string{"ent:chip"},
		CreatedAt:       t0,
		GraceBuffer:     5 * time.Minute,
		Items: []worldmachine.ProminenceForecastItem{
			{HorizonHours: 1, Probability: 0.75, RangeMin: wmTestFloat(2), RangeMax: wmTestFloat(5)},
		},
	})
	if err != nil {
		t.Fatalf("RecordStoryProminenceForecasts: %v", err)
	}
	wm6AttachExternalCapture(t, wm, "cap-chip-1", "reuters.com", []string{"ent:chip"}, t0.Add(15*time.Minute))
	wm6AttachExternalCapture(t, wm, "cap-chip-2", "apnews.com", []string{"ent:chip"}, t0.Add(30*time.Minute))

	// Before horizon + grace: nothing settles.
	resEarly, err := rt.SweepDueWorldMachineForecasts(ctx, owner, computer, t0.Add(64*time.Minute))
	if err != nil || len(resEarly.Settled) != 0 {
		t.Fatalf("early sweep = %+v err=%v, want 0 settled", resEarly, err)
	}

	// After horizon + grace: settles MET (2 sources in [2,5]).
	resDue, err := rt.SweepDueWorldMachineForecasts(ctx, owner, computer, t0.Add(66*time.Minute))
	if err != nil || len(resDue.Settled) != 1 || resDue.Settled[0].Verdict != worldmachine.VerdictMet {
		t.Fatalf("due sweep = %+v err=%v, want 1 met settlement", resDue, err)
	}
	if resDue.Settled[0].ForecastEventID != evs[0].Envelope.ID {
		t.Fatalf("settled id = %s, want %s", resDue.Settled[0].ForecastEventID, evs[0].Envelope.ID)
	}

	// Autoradio paper score uses prominence (not retired subjective importance).
	hi := paperStory{Route: struct{ Bare string `json:"bare"` }{Bare: "hi"}, UpdatedAt: t0, KeywordRank: 1, VectorRank: 1, Prominence: wmTestFloat(0.9)}
	lo := paperStory{Route: struct{ Bare string `json:"bare"` }{Bare: "lo"}, UpdatedAt: t0, KeywordRank: 1, VectorRank: 1, Prominence: wmTestFloat(0.2)}
	if sHi, sLo := paperScore(hi, t0), paperScore(lo, t0); !(sHi > sLo && math.Abs(sHi/sLo-(0.96/0.68)) < 1e-9) {
		t.Fatalf("paperScore hi=%v lo=%v ratio=%v", sHi, sLo, sHi/sLo)
	}
}

// Seat 2 B1, B2, & B3 security regression probes:
//  1. Bare Choir URL with ?rev=wm:capture:outcome:cap-ap + 1 external outlet -> HELD.
//  2. Story citing its own Choir page (even when its prior rev cited external outlets
//     or its turn read uncited captures) -> HELD.
//  3. Guest cited_stories naming an owner-private event, a wm:capture:outcome:* event,
//     a non-story event, a rev missing a doc: tag, or self -> ZERO CiteTranscludes written.
//  4. Owner-private source under a cited Choir story -> excluded from UnderlyingOutlets
//     and never counted or leaked into hold messages.
//  5. Texture rev + prominence events authored by an owner_private:*-tainted run ->
//     marked IsOwnerPrivateEvent and excluded from another story's frame & prominence;
//     non-private tainted labels propagate into worldMachineFrameContext -> rt.taintRun.
func TestWM6Seat2SecurityProbes(t *testing.T) {
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner := "owner-seat2"
	computer := "comp-seat2"
	rt.cfg.ComputerID = computer
	t0 := time.Date(2026, 12, 16, 16, 0, 0, 0, time.UTC)

	wm := rt.store.WorldMachine(owner, computer)
	capReuters := wm6AttachExternalCapture(t, wm, "cap-reuters", "reuters.com", []string{"ent:grid"}, t0)
	capAP := wm6AttachExternalCapture(t, wm, "cap-ap", "apnews.com", []string{"ent:grid"}, t0.Add(time.Minute))

	// Owner-private source backed by secret-outlet.example.
	privSrcID := worldmachine.CaptureSourceID("cap-priv-src")
	privOutEvID := worldmachine.CaptureOutcomeEventID("cap-priv-src")
	if err := wm.Arrive(ctx, worldmachine.Source{
		ID:              privSrcID,
		ArrivedAt:       t0.Add(2 * time.Minute),
		BodyRef:         "cap:priv-src",
		OriginPublisher: "secret-outlet.example",
		Mentions:        []string{"ent:grid"},
		Metadata: map[string]string{
			"owner_private":     "true",
			"provenance_labels": worldmachine.OwnerPrivateCaptureLabel,
		},
	}); err != nil {
		t.Fatalf("Arrive priv source: %v", err)
	}
	if err := wm.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               privOutEvID,
			AuthorEntityID:   worldmachine.CaptureDeskEntityID,
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingSources,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(2 * time.Minute),
		},
	}); err != nil {
		t.Fatalf("OpenOutcomeEvent priv: %v", err)
	}
	if err := wm.Attach(ctx, privSrcID, privOutEvID, worldmachine.CaptureDeskEntityID, t0.Add(2*time.Minute)); err != nil {
		t.Fatalf("Attach priv: %v", err)
	}

	// Story doc-self has a prior revision backed by BOTH reuters and apnews.
	selfRevEvID := wmTextureRevEventID("rev-self-prev")
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               selfRevEvID,
			AuthorEntityID:   wmStoryDeskEntityID("doc-self"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(3 * time.Minute),
			JoinedEntities:   []string{"doc:doc-self", "ent:grid"},
			TopicTags:        []string{"document:write", "doc:doc-self", "version:v1"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "Self prior rev"}},
	}); err != nil {
		t.Fatalf("Call self prior: %v", err)
	}
	for _, target := range []string{capReuters, capAP} {
		if err := wm.Cite(ctx, worldmachine.Citation{
			FromEventID:    selfRevEvID,
			ToEventID:      target,
			Kind:           worldmachine.CiteSupports,
			CreatedAt:      t0.Add(3 * time.Minute),
			AuthorEntityID: wmStoryDeskEntityID("doc-self"),
		}); err != nil {
			t.Fatalf("Cite self->%s: %v", target, err)
		}
	}

	// Story doc-priv-backed cites only the owner-private source.
	privBackedEvID := wmTextureRevEventID("rev-priv-backed")
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               privBackedEvID,
			AuthorEntityID:   wmStoryDeskEntityID("doc-priv-backed"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(3 * time.Minute),
			JoinedEntities:   []string{"doc:doc-priv-backed", "ent:grid"},
			TopicTags:        []string{"document:write", "doc:doc-priv-backed"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision"}},
	}); err != nil {
		t.Fatalf("Call priv-backed: %v", err)
	}
	if err := wm.Cite(ctx, worldmachine.Citation{
		FromEventID:    privBackedEvID,
		ToEventID:      privOutEvID,
		Kind:           worldmachine.CiteSupports,
		CreatedAt:      t0.Add(3 * time.Minute),
		AuthorEntityID: wmStoryDeskEntityID("doc-priv-backed"),
	}); err != nil {
		t.Fatalf("Cite priv-backed: %v", err)
	}

	// Owner-private story event + rev missing doc: tag + non-story forecast event.
	privStoryEvID := wmTextureRevEventID("rev-owner-priv")
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               privStoryEvID,
			AuthorEntityID:   wmStoryDeskEntityID("doc-owner-priv"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(3 * time.Minute),
			JoinedEntities:   []string{"doc:doc-owner-priv", "ent:grid"},
			TopicTags:        []string{"document:write", "doc:doc-owner-priv", "owner_private:doc"},
			ProvenanceLabels: []string{"owner_private:doc"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "PRIVATE"}},
	}); err != nil {
		t.Fatalf("Call privStoryEv: %v", err)
	}
	noDocTagEvID := wmTextureRevEventID("rev-nodoc")
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               noDocTagEvID,
			AuthorEntityID:   wmStoryDeskEntityID("doc-nodoc"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(3 * time.Minute),
			TopicTags:        []string{"document:write"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision"}},
	}); err != nil {
		t.Fatalf("Call noDocTagEv: %v", err)
	}
	nonStoryEvID := "fc:beat:energy:nonstory"
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               nonStoryEvID,
			AuthorEntityID:   worldmachine.NewsroomBeatEntityID("energy"),
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(3 * time.Minute),
			Horizon:          t0.Add(24 * time.Hour),
			JoinedEntities:   []string{"ent:grid"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 0.7, Horizon: t0.Add(24 * time.Hour)}},
	}); err != nil {
		t.Fatalf("Call nonStoryEv: %v", err)
	}

	prose := wm6ProseBlocks("Grid operators reported reserve margins fell below emergency thresholds on Tuesday morning.")
	rt.SetTextureCaptures(wm6FakeCaptures{
		byKey: map[string]texturewrite.Capture{
			"cap-ext-reuters":   {Doc: "cap-ext-reuters", URL: "https://www.reuters.com/world/grid-alert-2026/", Blocks: prose},
			"cap-bare-rev":      {Doc: "cap-bare-rev", URL: "https://choir.news/?rev=" + capAP, Blocks: prose},
			"cap-path-bad-rev":  {Doc: "cap-path-bad-rev", URL: "https://choir.news/pub/texture/doc-priv-backed?rev=" + selfRevEvID, Blocks: prose},
			"cap-self-page":     {Doc: "cap-self-page", URL: "https://choir.news/pub/texture/doc-self/v1", Blocks: prose},
			"cap-priv-backed":   {Doc: "cap-priv-backed", URL: "https://choir.news/pub/texture/doc-priv-backed", Blocks: prose},
		},
	})

	// Probe 1: https://choir.news/?rev=wm:capture:outcome:cap-ap + 1 external outlet -> HELD!
	revBare := wm6StoryRevision("rev-probe-bare", "doc-probe-bare", "Grid alert", "cap-ext-reuters", "cap-bare-rev")
	vBare := StoryVersion{OwnerID: owner, ComputerID: computer, DocID: "doc-probe-bare", RevisionID: revBare.RevisionID, Revision: 1}
	if outlets, _, err := rt.citedOutletsInScope(ctx, owner, computer, vBare.DocID, revBare); err != nil || len(outlets) != 1 {
		t.Fatalf("Probe 1 (bare ?rev=): outlets=%v err=%v, want 1 outlet only", outlets, err)
	}
	if held := rt.publishPreconditionHold(ctx, owner, vBare, revBare); held == "" {
		t.Fatalf("Probe 1 (bare ?rev=): expected HELD, got publishable")
	}

	// Probe 1b: valid story path with mismatched ?rev= pointing at another story -> HELD!
	revMismatch := wm6StoryRevision("rev-probe-mismatch", "doc-probe-mismatch", "Grid alert", "cap-ext-reuters", "cap-path-bad-rev")
	vMismatch := StoryVersion{OwnerID: owner, ComputerID: computer, DocID: "doc-probe-mismatch", RevisionID: revMismatch.RevisionID, Revision: 1}
	if held := rt.publishPreconditionHold(ctx, owner, vMismatch, revMismatch); held == "" {
		t.Fatalf("Probe 1b (mismatched ?rev=): expected HELD, got publishable")
	}

	// Probe 2: Story citing its OWN Choir page (even though its own prior rev had 2 external outlets) -> HELD!
	revSelf := wm6StoryRevision("rev-self-v2", "doc-self", "Self-citing story", "cap-self-page")
	vSelf := StoryVersion{OwnerID: owner, ComputerID: computer, DocID: "doc-self", RevisionID: revSelf.RevisionID, Revision: 2}
	if outlets, _, err := rt.citedOutletsInScope(ctx, owner, computer, vSelf.DocID, revSelf); err != nil || len(outlets) != 0 {
		t.Fatalf("Probe 2 (self-cite): outlets=%v err=%v, want 0 outlets", outlets, err)
	}
	if held := rt.publishPreconditionHold(ctx, owner, vSelf, revSelf); held == "" {
		t.Fatalf("Probe 2 (self-cite): expected HELD, got publishable")
	}

	// Probe 4: Owner-private source under a cited Choir story -> excluded from UnderlyingOutlets and HELD without leaking outlet name!
	revPrivSrc := wm6StoryRevision("rev-probe-privsrc", "doc-probe-privsrc", "Grid alert", "cap-ext-reuters", "cap-priv-backed")
	vPrivSrc := StoryVersion{OwnerID: owner, ComputerID: computer, DocID: "doc-probe-privsrc", RevisionID: revPrivSrc.RevisionID, Revision: 1}
	if outlets, _, err := rt.citedOutletsInScope(ctx, owner, computer, vPrivSrc.DocID, revPrivSrc); err != nil || len(outlets) != 1 || outlets[0] != "reuters.com" {
		t.Fatalf("Probe 4 (owner-private underlying source): outlets=%v err=%v, want [reuters.com]", outlets, err)
	}
	if held := rt.publishPreconditionHold(ctx, owner, vPrivSrc, revPrivSrc); held == "" || strings.Contains(held, "secret-outlet.example") {
		t.Fatalf("Probe 4 (owner-private underlying source): expected HELD without leaking private outlet, got %q", held)
	}

	// Probe 3: Guest cited_stories naming owner-private event, capture outcome, non-story, missing doc: tag, or self -> ZERO CiteTranscludes!
	rGuest, _ := wmTestReduction(rt, deskmanifest.DocumentCustodianName(), deskmanifest.DocumentCustodianName()+":doc-self", owner, computer, "cell-seat2-guest")
	rGuest.scope.ChannelID = "doc-self"
	guestTurn := yaegikernel.TextureTurn{
		Write: &yaegikernel.TextureWrite{
			Edits:    "@insert end\n# Attempted forged transclusions\n",
			Why:      "Test guest cited_stories hardening",
			Tense:    "nowcast",
			Entities: []string{"ent:grid"},
			CitedStories: []string{
				privStoryEvID,
				"doc-owner-priv",
				capAP,
				nonStoryEvID,
				noDocTagEvID,
				selfRevEvID,
				"doc-self",
				"https://choir.news/?rev=" + capAP,
			},
		},
	}
	guestBody, _ := json.Marshal(guestTurn)
	if err := rGuest.bundleWorldMachineForTextureTurn(ctx, yaegikernel.StagedIntent{Body: string(guestBody)}, "rev-self-guest", "id-self-guest"); err != nil {
		t.Fatalf("bundleWorldMachineForTextureTurn guest: %v", err)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	guestEvID := wmTextureRevEventID("rev-self-guest")
	for _, c := range snap.Citations {
		if c.FromEventID == guestEvID && c.Kind == worldmachine.CiteTranscludes {
			t.Fatalf("Probe 3 failed: guest cited_stories minted forbidden CiteTranscludes edge: %+v", c)
		}
	}

	// Probe 5 (B2): Run IFC label propagation onto Texture rev + prominence events.
	// 5a. Owner-private run -> events marked IsOwnerPrivateEvent and excluded from another story's frame & prominence.
	rPriv, _ := wmTestReduction(rt, deskmanifest.DocumentCustodianName(), deskmanifest.DocumentCustodianName()+":doc-priv-run", owner, computer, "cell-seat2-priv")
	rPriv.scope.ChannelID = "doc-priv-run"
	rPriv.scope.Labels = types.NewLabelSet("owner_private:email", types.LabelWorldUntrusted)
	privTurn := yaegikernel.TextureTurn{
		Write: &yaegikernel.TextureWrite{
			Edits:    "@insert end\n# Private draft\n",
			Why:      "SUPER SECRET PRIVATE WHY",
			Tense:    "nowcast",
			Entities: []string{"ent:b2chip"},
			ProminenceHorizons: []types.ProminenceForecastSpec{
				{HorizonHours: 24, Probability: 0.95, Summary: "SUPER SECRET PROMINENCE"},
			},
		},
	}
	privBody, _ := json.Marshal(privTurn)
	if err := rPriv.bundleWorldMachineForTextureTurn(ctx, yaegikernel.StagedIntent{Body: string(privBody)}, "rev-priv-run", "id-priv-run"); err != nil {
		t.Fatalf("bundleWorldMachineForTextureTurn priv run: %v", err)
	}

	// 5b. Non-private tainted run -> valid IFC publisher label propagates onto rev + prominence AND into target story's frame labelSet.
	partnerLabel := types.PublisherLabel("partner_wire")
	rTaint, _ := wmTestReduction(rt, deskmanifest.DocumentCustodianName(), deskmanifest.DocumentCustodianName()+":doc-taint-run", owner, computer, "cell-seat2-taint")
	rTaint.scope.ChannelID = "doc-taint-run"
	rTaint.scope.Labels = types.NewLabelSet(partnerLabel, types.LabelWorldUntrusted)
	taintTurn := yaegikernel.TextureTurn{
		Write: &yaegikernel.TextureWrite{
			Edits:    "@insert end\n# Partner wire story\n",
			Why:      "Partner wire update on chip supply",
			Tense:    "nowcast",
			Entities: []string{"ent:b2chip"},
			ProminenceHorizons: []types.ProminenceForecastSpec{
				{HorizonHours: 24, Probability: 0.8, Summary: "Partner chip forecast"},
			},
		},
	}
	taintBody, _ := json.Marshal(taintTurn)
	if err := rTaint.bundleWorldMachineForTextureTurn(ctx, yaegikernel.StagedIntent{Body: string(taintBody)}, "rev-taint-run", "id-taint-run"); err != nil {
		t.Fatalf("bundleWorldMachineForTextureTurn taint run: %v", err)
	}

	// Target observer story sharing ent:b2chip.
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               wmTextureRevEventID("rev-b2-obs"),
			AuthorEntityID:   wmStoryDeskEntityID("doc-b2-obs"),
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        t0.Add(4 * time.Minute),
			JoinedEntities:   []string{"doc:doc-b2-obs", "ent:b2chip"},
			TopicTags:        []string{"document:write", "doc:doc-b2-obs"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "Observer"}},
	}); err != nil {
		t.Fatalf("Call observer: %v", err)
	}

	snap2, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot2: %v", err)
	}
	if !worldmachine.IsOwnerPrivateEvent(snap2.Events[wmTextureRevEventID("rev-priv-run")]) {
		t.Fatalf("owner-private run Texture rev not marked IsOwnerPrivateEvent")
	}
	if !worldmachine.IsOwnerPrivateEvent(snap2.Events[worldmachine.ProminenceForecastEventID("doc-priv-run", "rev-priv-run", 24)]) {
		t.Fatalf("owner-private run prominence forecast not marked IsOwnerPrivateEvent")
	}
	if psum := worldmachine.StoryProminenceScore(snap2, "doc-priv-run", t0.Add(time.Hour)); psum.HasProminence {
		t.Fatalf("owner-private run story must have no public prominence score: %+v", psum)
	}

	_, related, preds, frameLabels := rt.worldMachineFrameContext(ctx, owner, computer, "doc-b2-obs")
	if len(related) != 1 || related[0].DocID != "doc-taint-run" {
		t.Fatalf("Probe 5 related = %+v, want only doc-taint-run (doc-priv-run excluded)", related)
	}
	if len(preds) != 1 || preds[0].EventID != worldmachine.ProminenceForecastEventID("doc-taint-run", "rev-taint-run", 24) {
		t.Fatalf("Probe 5 preds = %+v, want only doc-taint-run prominence", preds)
	}
	if !frameLabels.Has(partnerLabel) || !frameLabels.Has(types.LabelWorldUntrusted) {
		t.Fatalf("Probe 5 frameLabels = %v, want %s and %s", frameLabels.Strings(), partnerLabel, types.LabelWorldUntrusted)
	}
	if frameLabels.Has("owner_private:email") {
		t.Fatalf("Probe 5 frameLabels leaked owner_private:email: %v", frameLabels.Strings())
	}
}

func TestEmitTextureColdCitations(t *testing.T) {
	ctx := wmKernelContext(context.Background())
	rt, _ := testRuntime(t)
	owner, computer := "cold", rt.cfg.ComputerID
	wm := rt.store.WorldMachine(owner, computer)
	now := time.Now().UTC()
	under := wm6AttachExternalCapture(t, wm, "under", "reuters.com", nil, now)
	direct := wm6AttachExternalCapture(t, wm, "direct", "apnews.com", nil, now)
	prior, current := wmTextureRevEventID("prior"), wmTextureRevEventID("current")
	for _, id := range []string{prior, current, "forecast"} {
		doc := strings.TrimPrefix(id, "wm:texture_rev:")
		env := worldmachine.EventEnvelope{ID: id, AuthorEntityID: wmStoryDeskEntityID(doc), Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingClaim, InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt: now, JoinedEntities: []string{"ent:port"}, TopicTags: []string{"doc:" + doc, "version:v1"}}
		if id == "forecast" {
			env.Stroke, env.Tense, env.Horizon = worldmachine.StrokeForecast, worldmachine.TenseForecast, now.Add(time.Hour)
		}
		if err := wm.Call(ctx, worldmachine.Event{Envelope: env, Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
			Probability: 0.7, TargetKind: "texture_revision", Summary: doc, Horizon: env.Horizon}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := wm.Cite(ctx, worldmachine.Citation{FromEventID: prior, ToEventID: under, Kind: worldmachine.CiteSupports, AuthorEntityID: wmStoryDeskEntityID("prior"), CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	poisonWorldMachine(t, rt, owner, computer)
	prose := wm6ProseBlocks("The port agreement was approved on Tuesday.")
	rt.SetTextureCaptures(wm6FakeCaptures{byKey: map[string]texturewrite.Capture{
		"story":  {Doc: "story", URL: "https://choir.news/pub/texture/port-" + shortPubIDSuffix(types.StoryPublicationID(owner, "prior")) + "/v1", Blocks: prose},
		"direct": {Doc: "direct", URL: "https://apnews.com/article/port", Blocks: prose},
	}})
	rev := wm6StoryRevision("current", "current", "Port", "story", "direct")
	for doc, want := range map[string]string{"current": "apnews.com,reuters.com", "prior": "apnews.com"} {
		pubs, _, _, err := rt.citedProvenanceInScope(ctx, owner, computer, doc, rev)
		if err != nil || strings.Join(pubs, ",") != want {
			t.Errorf("doc %s outlets %v, want %s: %v", doc, pubs, want, err)
		}
	}
	rt.emitTextureRevisionCitations(ctx, wm, owner, computer, "current", current, wmStoryDeskEntityID("current"), &rev, nil, []string{current}, []string{"forecast"}, now)
	for target, kind := range map[string]string{prior: worldmachine.CiteTranscludes, direct: worldmachine.CiteSupports, "forecast": worldmachine.CitePrediction} {
		var n int
		err := rt.store.ReadDB().QueryRowContext(ctx, `SELECT count(*) FROM og_objects WHERE object_kind='choir.wm_citation'
		  AND json_extract(metadata,'$.from_event_id')=? AND json_extract(metadata,'$.to_event_id')=? AND json_extract(metadata,'$.citation_kind')=?`, current, target, kind).Scan(&n)
		if err != nil || n != 1 {
			t.Errorf("citation %s to %s count %d: %v", kind, target, n, err)
		}
	}
}
