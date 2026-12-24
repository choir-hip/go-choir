package agentcore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func TestStoryTransclusionCorpusE2EAndLawL9(t *testing.T) {
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner := "owner-tx"
	computer := rt.cfg.ComputerID
	now := time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)

	pubA := types.StoryPublicationID(owner, "doc-a")
	verA := "obj:choir.publication_version:" + owner + ":ver-a1"
	const routeA = "/pub/texture/harbor-deal-original-slug"
	const permalinkA = routeA + "/v1"
	const quoteA = "Dockworkers ratified the port agreement on Tuesday."

	var captureWrites int
	var lookups int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/platform/captures" && r.Method == http.MethodPost {
			captureWrites++
			t.Errorf("unexpected web_capture write for own story")
			http.Error(w, "no", http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/internal/platform/published/story" {
			http.NotFound(w, r)
			return
		}
		lookups++
		_ = json.NewEncoder(w).Encode(researchtools.PublishedStoryResult{
			SourceKind:           "publication_version",
			PublicationID:        pubA,
			PublicationVersionID: verA,
			ManifestHash:         "sha256:manifest-a1",
			Revision:             1,
			RoutePath:            routeA,
			PermalinkPath:        permalinkA,
			URL:                  "pub:" + permalinkA,
			Title:                "Harbor strike ends (retitled)",
			BlockCount:           1,
			FromBlock:            0,
			Blocks:               []researchtools.PublishedStoryBlock{{ID: "p1", Kind: "paragraph", Text: quoteA}},
		})
	}))
	defer srv.Close()

	sink := researchtools.NewCorpusdCaptureSink(srv.URL)
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	rt.SetTextureCaptures(researchtools.NewTextureCaptures(sink, computer))

	// F13: relatedStoryInfo fetches the active canonical route from corpusd even
	// when PublishedRoute has no in-memory entry (e.g. post-restart or retitled).
	gotRoute, gotTitle := rt.relatedStoryInfo(ctx, owner, computer, "doc-a")
	if gotRoute != routeA || gotTitle != "Harbor strike ends (retitled)" {
		t.Fatalf("relatedStoryInfo = (%q, %q), want (%q, %q)", gotRoute, gotTitle, routeA, "Harbor strike ends (retitled)")
	}
	beforeCache := lookups
	if gotRoute2, _ := rt.relatedStoryInfo(ctx, owner, computer, "doc-a"); gotRoute2 != routeA || lookups != beforeCache {
		t.Fatalf("expected cached route hit without second RPC: route=%q lookups=%d->%d", gotRoute2, beforeCache, lookups)
	}

	// Register Story A revision event in WM backed by one external outlet (reuters.com).
	wm := rt.store.WorldMachine(owner, computer)
	capReuters := wm6AttachExternalCapture(t, wm, "cap-reuters-tx", "reuters.com", []string{"ent:harbor"}, now.Add(-2*time.Hour))
	revEvA := wmTextureRevEventID("rev-a1")
	authorA := wmStoryDeskEntityID("doc-a")
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               revEvA,
			AuthorEntityID:   authorA,
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        now.Add(-time.Hour),
			JoinedEntities:   []string{"doc:doc-a", authorA, "ent:harbor"},
			TopicTags:        []string{"document:write", "doc:doc-a", "pub:" + strings.ToLower(pubA), "slug:harbor-deal-original-slug", "version:v1"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 1.0, TargetKind: "texture_revision", Summary: "doc-a"},
		},
	}); err != nil {
		t.Fatalf("wm.Call(revEvA): %v", err)
	}
	wmCiteIdempotent(ctx, wm, worldmachine.Citation{
		FromEventID:    revEvA,
		ToEventID:      capReuters,
		Kind:           worldmachine.CiteSupports,
		CreatedAt:      now.Add(-time.Hour),
		AuthorEntityID: authorA,
	})

	revEvB := wmTextureRevEventID("rev-b1")
	authorB := wmStoryDeskEntityID("doc-b")
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               revEvB,
			AuthorEntityID:   authorB,
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        now,
			JoinedEntities:   []string{"doc:doc-b", authorB, "ent:harbor"},
			TopicTags:        []string{"document:write", "doc:doc-b", "version:v1"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 1.0, TargetKind: "texture_revision", Summary: "doc-b"},
		},
	}); err != nil {
		t.Fatalf("wm.Call(revEvB): %v", err)
	}

	// Author Story B citing Story A via its bare corpus route.
	base := texturedoc.StructuredTextureDoc{
		Schema: texturedoc.SchemaV1,
		Doc: texturedoc.Node{
			Type:  "doc",
			Attrs: map[string]any{"id": "doc-b"},
			Content: []texturedoc.Node{
				{Type: "paragraph", Attrs: map[string]any{"id": "p1"}, Content: []texturedoc.Node{{Type: "text", Text: "Opening."}}},
			},
		},
	}
	applied, err := texturewrite.Apply(ctx, texturewrite.Input{
		OwnerID:  owner,
		DocID:    "doc-b",
		Seed:     "rev-b1",
		Base:     base,
		Script:   "@replace b1\nFollowing the deal {{cite " + routeA + ` "` + quoteA + `"}}.`,
		Resolver: rt.TextureCaptures(),
	})
	if err != nil {
		t.Fatalf("texturewrite.Apply: %v", err)
	}
	if len(applied.Entities) != 1 || applied.Entities[0].Target.Kind != "publication_span" || applied.Entities[0].Target.URI != "pub:"+permalinkA {
		t.Fatalf("unexpected entities: %+v", applied.Entities)
	}
	bodyDocJSON, err := json.Marshal(applied.Doc)
	if err != nil {
		t.Fatal(err)
	}
	entitiesJSON, err := json.Marshal(applied.Entities)
	if err != nil {
		t.Fatal(err)
	}
	revB := types.Revision{
		DocID:          "doc-b",
		RevisionID:     "rev-b1",
		BodyDoc:        bodyDocJSON,
		SourceEntities: entitiesJSON,
	}

	// F14a: Law L9 — citing Story A NEVER counts choir.news as an external outlet,
	// propagates Story A's underlying external outlet (reuters.com), and excludes
	// self-citations (excludeDocID = "doc-a").
	pubs, _, _, err := rt.citedProvenanceInScope(ctx, owner, computer, "doc-b", revB)
	if err != nil {
		t.Fatalf("citedProvenanceInScope: %v", err)
	}
	sawReuters := false
	for _, p := range pubs {
		if worldmachine.IsChoirOwnedHost(p) {
			t.Fatalf("Law L9 violation: Choir host %q counted as external outlet", p)
		}
		if p == "reuters.com" {
			sawReuters = true
		}
	}
	if !sawReuters {
		t.Fatalf("expected underlying outlet reuters.com to propagate through cited Story A, got %v", pubs)
	}
	selfPubs, _, _, err := rt.citedProvenanceInScope(ctx, owner, computer, "doc-a", revB)
	if err != nil {
		t.Fatalf("citedProvenanceInScope(self): %v", err)
	}
	if len(selfPubs) != 0 {
		t.Fatalf("Law L9 violation: self-citation propagated outlets %v", selfPubs)
	}

	// F14b: emitTextureRevisionCitations emits CiteTranscludes B -> A and zero CiteSupports.
	rt.emitTextureRevisionCitations(ctx, wm, owner, computer, "doc-b", revEvB, authorB, &revB, nil, nil, nil, now)
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundTransclude := false
	for _, c := range snap.Citations {
		if c.FromEventID == revEvB && c.ToEventID == revEvA && c.Kind == worldmachine.CiteTranscludes {
			foundTransclude = true
		}
		if c.FromEventID == revEvB && c.Kind == worldmachine.CiteSupports && strings.HasPrefix(c.ToEventID, "wm:capture:") {
			t.Fatalf("unexpected CiteSupports edge to capture outcome for corpus publication: %+v", c)
		}
	}
	if !foundTransclude {
		t.Fatalf("expected CiteTranscludes %s -> %s, got citations: %+v", revEvB, revEvA, snap.Citations)
	}

	// F14c: observeCaptureEgressWorldMachine ignores corpus publication reads.
	rawRead, _ := json.Marshal(researchtools.PublishedStoryResult{
		SourceKind:           "publication_version",
		PublicationVersionID: verA,
		RoutePath:            routeA,
		Blocks:               []researchtools.PublishedStoryBlock{{ID: "p1", Text: quoteA}},
	})
	rawReq, _ := json.Marshal(yaegikernel.ReadCapturePayload{CaptureID: routeA})
	rt.observeCaptureEgressWorldMachine(ctx, "texture", toolregistry.ExecutionContext{
		OwnerID: owner, ComputerID: computer, RunID: "run-tx", AgentID: "texture:doc-b",
	}, yaegikernel.ActionReadCapture, rawReq, rawRead)
	if state := rt.wmCaptureStateForRun("run-tx"); state != nil {
		state.mu.Lock()
		nRaw, nScored := len(state.rawRead), len(state.scored)
		state.mu.Unlock()
		if nRaw != 0 || nScored != 0 {
			t.Fatalf("corpus publication read entered capture-desk raw audit: raw=%d scored=%d", nRaw, nScored)
		}
	}
	if captureWrites != 0 {
		t.Fatalf("captureWrites = %d, want 0", captureWrites)
	}
}
