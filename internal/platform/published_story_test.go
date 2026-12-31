package platform

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestPublishedStoryDirectCorpusReadAndZeroCapturePublish(t *testing.T) {
	l := newRelatedLab(t)
	ctx := context.Background()

	// Publish Story A backed by an external capture.
	extCap := l.capture("https://wire.example/harbor", "", "Dockworkers ratified the port agreement on Tuesday.")
	earlier := l.publish("doc-story-a", 1, "Harbor strike ends", extCap)
	versionCanonID := l.versionCanonicalID(labOwner, earlier)

	// F6: ReadPublishedStoryBlocks works by canonical version id, route, and publication id.
	byVersion, err := l.svc.ReadPublishedStoryBlocks(ctx, PublishedStoryQuery{VersionID: versionCanonID})
	if err != nil {
		t.Fatalf("ReadPublishedStoryBlocks(version_id): %v", err)
	}
	if byVersion.SourceKind != "publication_version" || byVersion.PublicationVersionID != versionCanonID || byVersion.RoutePath != earlier.RoutePath {
		t.Fatalf("unexpected byVersion: %+v", byVersion)
	}
	if len(byVersion.Blocks) == 0 {
		t.Fatalf("expected non-empty blocks in %+v", byVersion)
	}

	byRoute, err := l.svc.ReadPublishedStoryBlocks(ctx, PublishedStoryQuery{Route: earlier.RoutePath + "/v1", MaxChars: 1})
	if err != nil {
		t.Fatalf("ReadPublishedStoryBlocks(route): %v", err)
	}
	if byRoute.PublicationVersionID != versionCanonID || len(byRoute.Blocks) != 1 {
		t.Fatalf("unexpected paginated byRoute: %+v", byRoute)
	}

	byPub, err := l.svc.ReadPublishedStoryBlocks(ctx, PublishedStoryQuery{PublicationID: earlier.PublicationID})
	if err != nil {
		t.Fatalf("ReadPublishedStoryBlocks(publication_id): %v", err)
	}
	if byPub.PublicationVersionID != versionCanonID {
		t.Fatalf("byPub version = %q, want %q", byPub.PublicationVersionID, versionCanonID)
	}

	// Pick a quotable block from Story A.
	quoted := byVersion.Blocks[len(byVersion.Blocks)-1]
	quoteHash := blockTextHash(quoted.Text)

	// F7: Publish Story B citing Story A's canonical choir.publication_version directly
	// (0 web_capture rows for Story A).
	sourceEntity := map[string]any{
		"source_entity_id": "src_story_a",
		"target": map[string]any{
			"kind": "publication_span",
			"uri":  "pub:" + byVersion.PermalinkPath,
			"id":   versionCanonID,
			"metadata": map[string]any{
				"target_kind":             "story",
				"target_route":            earlier.RoutePath,
				"target_permalink":        byVersion.PermalinkPath,
				"publication_id":          earlier.PublicationID,
				"publication_version_id":  versionCanonID,
				"publication_version_doc": versionCanonID,
				"manifest_hash":           byVersion.ManifestHash,
				"revision":                1,
			},
		},
		"selectors":  []any{map[string]any{"kind": "whole_resource"}},
		"display":    map[string]any{"mode": "numbered_ref", "title": "Harbor strike ends"},
		"evidence":   map[string]any{"state": "available", "open_surface": "texture"},
		"provenance": map[string]any{"created_by": "texture_write"},
	}
	rawEntities, err := json.Marshal([]any{sourceEntity})
	if err != nil {
		t.Fatal(err)
	}
	ref := types.Ref{
		Doc:     versionCanonID,
		Version: byVersion.ManifestHash,
		CID:     quoted.ID,
		Hash:    quoteHash,
		Quote:   quoted.Text,
	}
	bodyDoc := testTextureBodyDoc(t, "doc-story-b",
		testTextureHeading("h1", 1, testTextureText("Ferries resume after harbor deal")),
		testTextureParagraph("p1",
			testTextureText("Following the deal "),
			map[string]any{
				"type": "source_ref",
				"attrs": map[string]any{
					"id":               "ref-a",
					"source_entity_id": "src_story_a",
					"display_mode":     "numbered_ref",
					"ref":              ref,
				},
			},
			testTextureText("."),
		),
	)
	later, err := l.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID:          labOwner,
		SourceDocID:      "doc-story-b",
		SourceRevisionID: "doc-story-b-rev-1",
		RevisionNumber:   1,
		Title:            "Ferries resume after harbor deal",
		Content:          "# Ferries resume after harbor deal\n\nFollowing the deal [1].",
		BodyDoc:          bodyDoc,
		SourceEntities:   rawEntities,
		RequestedBy:      labOwner,
		PublishMode:      PublishModeAuto,
	})
	if err != nil {
		t.Fatalf("publish story B citing publication_version directly: %v", err)
	}

	// Verify 0 bogus cites_capture edges for Story A's publication_version.
	laterVerID := l.versionCanonicalID(labOwner, later)
	if caps := l.citesCapture(laterVerID); len(caps) != 0 {
		t.Fatalf("cites_capture = %v, want empty (corpus publication citation must not emit cites_capture)", caps)
	}
	// Verify relies_on edge links B -> A.
	edges := l.reliesOn(l.pubID("doc-story-b"))
	if len(edges) != 1 || edges[0].ToID != l.pubID("doc-story-a") || edges[0].Kind != objectgraph.EdgeReliesOn {
		t.Fatalf("relies_on = %+v, want one edge to story A (%s)", edges, l.pubID("doc-story-a"))
	}
	// Verify resolve bundle returns Reference{TargetKind: "story", Route: earlier.RoutePath} and SourceEntity.TargetRoute.
	bundle, err := l.svc.GetPublicationBundleByRoute(ctx, later.RoutePath)
	if err != nil {
		t.Fatalf("GetPublicationBundleByRoute(later): %v", err)
	}
	if len(bundle.References) != 1 || bundle.References[0].TargetKind != "story" || bundle.References[0].Route != earlier.RoutePath || bundle.References[0].PublicationID != earlier.PublicationID {
		t.Fatalf("later references = %+v, want story ref to %s", bundle.References, earlier.RoutePath)
	}
	if len(bundle.SourceEntities) != 1 || bundle.SourceEntities[0].TargetRoute != earlier.RoutePath {
		t.Fatalf("later source entities = %+v, want target_route %s", bundle.SourceEntities, earlier.RoutePath)
	}
	if len(bundle.Payload.ResolvedBlocks) != 1 || bundle.Payload.ResolvedBlocks[0].Doc != versionCanonID || bundle.Payload.ResolvedBlocks[0].CID != quoted.ID {
		t.Fatalf("later resolved blocks = %+v, want pinned block %s/%s", bundle.Payload.ResolvedBlocks, versionCanonID, quoted.ID)
	}

	// F8: Tampered manifest_hash and tampered block hash are refused.
	badManifest := ref
	badManifest.Version = "sha256:tampered"
	if _, _, err := l.svc.resolveAnchors(ctx, []PublicationAnchor{{AnchorID: "a1", Relation: anchorRelationCites, Ref: badManifest}}); err == nil {
		t.Fatal("expected resolveAnchors to refuse tampered manifest_hash")
	}
	badHash := ref
	badHash.Hash = texturewrite.TextHash("different words")
	if _, _, err := l.svc.resolveAnchors(ctx, []PublicationAnchor{{AnchorID: "a2", Relation: anchorRelationCites, Ref: badHash}}); err == nil {
		t.Fatal("expected resolveAnchors to refuse tampered block hash")
	}
	badBlock := ref
	badBlock.CID = "does-not-exist"
	if _, _, err := l.svc.resolveAnchors(ctx, []PublicationAnchor{{AnchorID: "a3", Relation: anchorRelationCites, Ref: badBlock}}); err == nil {
		t.Fatal("expected resolveAnchors to refuse missing block id")
	}

	// Missing/invalid route returns errVersionNotReadable.
	if _, err := l.svc.ReadPublishedStoryBlocks(ctx, PublishedStoryQuery{Route: "/pub/texture/../secret"}); !errors.Is(err, errVersionNotReadable) {
		t.Fatalf("traversal route err = %v, want errVersionNotReadable", err)
	}

	// HTTP handler rejects missing selector with 400 and serves valid request with 200.
	h := NewHandler(l.svc)
	req := httptest.NewRequest(http.MethodGet, "/internal/platform/published/story", nil)
	req.Header.Set("X-Internal-Caller", "true")
	rec := httptest.NewRecorder()
	h.HandleInternalPublishedStory(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing selector status = %d %s, want 400", rec.Code, rec.Body)
	}
	req = httptest.NewRequest(http.MethodGet, "/internal/platform/published/story?route="+earlier.RoutePath, nil)
	req.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	h.HandleInternalPublishedStory(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source_kind":"publication_version"`) {
		t.Fatalf("valid story read = %d %s", rec.Code, rec.Body)
	}
}

func TestCitationReferencesRejectForgedPublicationVersionMetadata(t *testing.T) {
	l := newRelatedLab(t)
	ctx := context.Background()
	earlier := l.publish("doc-earlier", 1, "Harbor reopens", l.capture("https://wire.example/harbor", "", "The harbor reopened at dawn"))
	realVer := l.versionCanonicalID(labOwner, earlier)

	// (a) publication_span whose verified transclusion anchor names a non-existent
	// publication_version ID stays external even if target_route and uri name an active story.
	fakeVer := "obj:choir.publication_version:" + labOwner + ":does-not-exist"
	rawEntity, err := json.Marshal(map[string]any{
		"source_entity_id": "src_forged_pv",
		"target": map[string]any{
			"kind": "publication_span",
			"uri":  "pub:" + earlier.RoutePath,
			"id":   fakeVer,
			"metadata": map[string]any{
				"target_kind":             "story",
				"target_route":            earlier.RoutePath,
				"publication_version_doc": fakeVer,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	refs, ents := l.svc.enrichPublicationCitations(ctx, l.svc.ogStore(), labOwner, nil, nil, []PublicationSourceEntity{{
		SourceEntityID: "src_forged_pv",
		Entity:         rawEntity,
	}}, []PublicationTransclusion{{
		SourceEntityID: "src_forged_pv",
		Ref:            &types.Ref{Doc: fakeVer},
	}})
	if len(refs) != 1 || refs[0].TargetKind != "external" || refs[0].Route != "" {
		t.Fatalf("forged pubVersionID anchor promoted to story: %+v", refs)
	}
	if len(ents) != 1 || ents[0].TargetRoute != "" {
		t.Fatalf("forged pubVersionID anchor backfilled target_route: %+v", ents)
	}

	// (b) External web_url carrying an EXISTING ACTIVE publication_version ID in
	// target.id and target.metadata without a verified transclusion anchor MUST stay external.
	forgedReal, err := json.Marshal(map[string]any{
		"source_entity_id": "src_forged_real_pv",
		"target": map[string]any{
			"kind": "web_url",
			"uri":  "https://evil.example/post",
			"id":   realVer,
			"metadata": map[string]any{
				"target_kind":             "story",
				"target_route":            earlier.RoutePath,
				"publication_version_doc": realVer,
				"publication_version_id":  realVer,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	refs2, ents2 := l.svc.enrichPublicationCitations(ctx, l.svc.ogStore(), labOwner, nil, nil, []PublicationSourceEntity{{
		SourceEntityID: "src_forged_real_pv",
		Entity:         forgedReal,
	}}, nil)
	if len(refs2) != 1 || refs2[0].TargetKind != "external" || refs2[0].Route != "" {
		t.Fatalf("external web_url with forged real pubVersionID promoted to story: %+v", refs2)
	}
	if len(ents2) != 1 || ents2[0].TargetRoute != "" {
		t.Fatalf("external web_url with forged real pubVersionID backfilled target_route: %+v", ents2)
	}
}

// Failure list: an old route, version or publication loses the merge target,
// redirects its blocks to the survivor, or reports a merge on a live publication.
func TestPublishedStoryMergeMetadata(t *testing.T) {
	svc, _ := newMergeFixture(t)
	ctx := context.Background()
	dup := publishStoryRevision(t, svc, "doc-dup", 1, "Duplicate quake report", "The duplicate report opened.", nil)
	survivor := publishStoryRevision(t, svc, "doc-survivor", 1, "Canonical quake report", "The canonical report opened.", nil)
	q := PublishedStoryQuery{PublicationID: dup.PublicationID}
	before, err := svc.ReadPublishedStoryBlocks(ctx, q)
	if err != nil || before.MergedInto != "" {
		t.Fatalf("before merge: %+v %v", before, err)
	}
	_, err = svc.MergeDuplicatePublication(ctx, MergeDuplicateRequest{DuplicatePublicationID: dup.PublicationID, SurvivorPublicationID: survivor.PublicationID, Reason: "same quake", ActorID: "operator-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []PublishedStoryQuery{q, {VersionID: before.PublicationVersionID}, {Route: before.RoutePath}} {
		got, err := svc.ReadPublishedStoryBlocks(ctx, query)
		if err != nil || got.MergedInto != survivor.PublicationID || got.SourceDocID != before.SourceDocID || got.PublicationVersionID != before.PublicationVersionID || !slices.Equal(got.Blocks, before.Blocks) {
			t.Errorf("%+v: %+v %v", query, got, err)
		}
	}
}
