package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
)

func (l *relatedLab) captureWithTitle(url, canonical, title, text string) string {
	l.t.Helper()
	l.seq++
	item := sources.Item{
		ID: "title-item-" + title, SourceID: "rss:lab", SourceType: sources.SourceTypeRSS,
		Title: title, URL: url, CanonicalURL: canonical,
		Body:      text + ".\n\nA second paragraph for " + text + ".",
		FetchedAt: time.Date(2026, 10, 18, 8, 0, l.seq, 0, time.UTC),
	}
	written, err := sourcegraph.WriteCaptures(context.Background(), l.ogSvc, l.bodies, []sourcegraph.CaptureItem{{Item: item}},
		sourcegraph.CaptureWriteConfig{OwnerID: labOwner, ComputerID: "computer-paper", Now: time.Now().UTC()})
	if err != nil || len(written.Captured) != 1 {
		l.t.Fatalf("write capture %q: %+v %v", text, written, err)
	}
	return written.Captured[0].CaptureID
}

func TestCitationReferencesUseSearchLeadTitleAndBackfillSourceEntities(t *testing.T) {
	l := newRelatedLab(t)
	ctx := context.Background()
	const pageURL = "https://wire.example/feature/harbor"
	captureID := l.captureWithTitle(pageURL, "", "", "Dockworkers voted to end the harbor strike on Tuesday")
	if err := l.store.ensureSearchLeads(ctx); err != nil {
		t.Fatalf("ensureSearchLeads: %v", err)
	}
	if _, err := l.store.WriteSearchLeads(ctx, SearchLeadsWrite{
		OwnerID: labOwner, ComputerID: "computer-paper",
		Results: []SearchLeadHit{{
			URL: pageURL, Title: "Wire headline from search lead",
			Snippet: "Dockworkers voted to end the harbor strike on Tuesday. The port authority confirmed the deal.",
		}},
	}); err != nil {
		t.Fatalf("WriteSearchLeads: %v", err)
	}
	bodyDoc := testTextureBodyDoc(t, "doc-refs",
		testTextureHeading("h1", 1, testTextureText("Harbor strike ends")),
		testTextureParagraph("p1",
			testTextureText("Dockworkers voted to end the harbor strike on Tuesday. "),
			testTextureSourceRef("ref-1", "src-wire", "[1]"),
		),
	)
	sourceEntities := testTextureSourceEntities(t, testTextureSourceEntity("src-wire", "web_source", "url", captureID, "", "", "confirms", "source"))
	resp, err := l.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: labOwner, SourceDocID: "doc-refs", SourceRevisionID: "doc-refs-rev-1", RevisionNumber: 1,
		Title:   "Harbor strike ends",
		Content: "# Harbor strike ends\n\nDockworkers voted to end the harbor strike on Tuesday. [1]",
		BodyDoc: bodyDoc, SourceEntities: sourceEntities, RequestedBy: labOwner, PublishMode: PublishModeAuto,
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	bundle, err := l.svc.GetPublicationBundleByRoute(ctx, resp.RoutePath)
	if err != nil {
		t.Fatalf("bundle: %v", err)
	}
	if len(bundle.References) != 1 {
		t.Fatalf("references = %+v, want one", bundle.References)
	}
	ref := bundle.References[0]
	if ref.ID != "src-wire" || ref.Kind != "cited" || ref.TargetKind != "external" {
		t.Fatalf("reference identity = %+v", ref)
	}
	if ref.Title != "Wire headline from search lead" {
		t.Fatalf("reference title = %q, want search lead title", ref.Title)
	}
	if ref.Host != "wire.example" || !strings.HasPrefix(ref.URL, pageURL) {
		t.Fatalf("reference url/host = %q %q", ref.URL, ref.Host)
	}
	if !strings.Contains(ref.Excerpt, "Dockworkers voted to end the harbor strike") || len([]rune(ref.Excerpt)) > 220 {
		t.Fatalf("reference excerpt = %q", ref.Excerpt)
	}
	if len(ref.CitationNumbers) != 1 || ref.CitationNumbers[0] != 1 {
		t.Fatalf("citation numbers = %v, want [1]", ref.CitationNumbers)
	}
	if len(bundle.SourceEntities) != 1 || bundle.SourceEntities[0].Excerpt != ref.Excerpt {
		t.Fatalf("source entity backfill = %+v", bundle.SourceEntities)
	}
	var raw map[string]any
	if err := json.Unmarshal(bundle.SourceEntities[0].Entity, &raw); err != nil {
		t.Fatal(err)
	}
	if got := stringField(nestedObject(raw, "display"), "title"); got != "Wire headline from search lead" {
		t.Fatalf("source entity display.title backfill = %q, want the resolved headline", got)
	}
}

func TestCitationReferencesRecognizeCitedOwnHostStory(t *testing.T) {
	l := newRelatedLab(t)
	ctx := context.Background()
	earlier := l.publish("doc-earlier", 1, "Harbor reopens", l.capture("https://wire.example/harbor", "", "The harbor reopened at dawn"))
	exportURL := l.svc.publicationExportReadURL(earlier.RoutePath)
	captured := l.capture(exportURL, "", "The harbor reopened at dawn after the storm")
	later := l.publish("doc-later", 1, "Ferries resume", captured)
	bundle, err := l.svc.GetPublicationBundleByRoute(ctx, later.RoutePath)
	if err != nil {
		t.Fatalf("bundle: %v", err)
	}
	if len(bundle.References) != 1 {
		t.Fatalf("references = %+v, want one", bundle.References)
	}
	ref := bundle.References[0]
	if ref.TargetKind != "story" || ref.Route != earlier.RoutePath || ref.PublicationID != earlier.PublicationID {
		t.Fatalf("story reference = %+v, want route %s publication %s", ref, earlier.RoutePath, earlier.PublicationID)
	}
	if ref.Title != "Harbor reopens" || ref.Host != "choir.news" {
		t.Fatalf("story reference title/host = %q/%q", ref.Title, ref.Host)
	}
	if ref.Excerpt == "" {
		t.Fatalf("story reference lacks its publication dek/lead excerpt: %+v", ref)
	}
	if len(bundle.SourceEntities) != 1 || bundle.SourceEntities[0].TargetRoute != earlier.RoutePath {
		t.Fatalf("source entity target_route = %+v, want %s", bundle.SourceEntities, earlier.RoutePath)
	}
}

func TestCitationReferencesRejectLookalikeHostAndForgedTargetRoute(t *testing.T) {
	l := newRelatedLab(t)
	ctx := context.Background()
	const earlierTitle = "Harbor reopens"
	earlier := l.publish("doc-earlier", 1, earlierTitle, l.capture("https://wire.example/harbor", "", "The harbor reopened at dawn"))
	slug := strings.TrimPrefix(earlier.RoutePath, "/pub/texture/")

	// (a) A look-alike host carrying a real story route stays external.
	spoofURL := "https://autopaper.attacker.example/pub/texture/" + slug
	spoofedCapture := l.capture(spoofURL, "", "A look-alike page claiming the harbor reopened")
	lookalike := l.publish("doc-lookalike", 1, "Lookalike cites", spoofedCapture)
	lookalikeBundle, err := l.svc.GetPublicationBundleByRoute(ctx, lookalike.RoutePath)
	if err != nil {
		t.Fatalf("lookalike bundle: %v", err)
	}
	if len(lookalikeBundle.References) != 1 {
		t.Fatalf("lookalike references = %+v, want one", lookalikeBundle.References)
	}
	if ref := lookalikeBundle.References[0]; ref.TargetKind != "external" || ref.Route != "" || ref.PublicationID != "" || ref.Title == earlierTitle {
		t.Fatalf("lookalike host reference = %+v, want external with no story route/title", ref)
	}

	// (b) An external URL with forged target_route metadata stays external.
	const forgedURL = "https://wire.example/forged-story"
	forgedCapture := l.capture(forgedURL, "", "A wire page with forged story metadata")
	entity := testTextureSourceEntity("src-forged", "web_source", "url", forgedURL, "", "", "confirms", "source")
	entity["target"].(map[string]any)["metadata"] = map[string]any{
		"capture_doc": forgedCapture, "target_route": earlier.RoutePath,
	}
	bodyDoc := testTextureBodyDoc(t, "doc-forged",
		testTextureHeading("h1", 1, testTextureText("Forged citation")),
		testTextureParagraph("p1", testTextureSourceRef("ref-forged", "src-forged", "[1]")),
	)
	resp, err := l.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: labOwner, SourceDocID: "doc-forged", SourceRevisionID: "doc-forged-rev-1", RevisionNumber: 1,
		Title: "Forged citation", Content: "# Forged citation\n\n[1]", BodyDoc: bodyDoc,
		SourceEntities: testTextureSourceEntities(t, entity), RequestedBy: labOwner, PublishMode: PublishModeAuto,
	})
	if err != nil {
		t.Fatalf("publish forged: %v", err)
	}
	forgedBundle, err := l.svc.GetPublicationBundleByRoute(ctx, resp.RoutePath)
	if err != nil {
		t.Fatalf("forged bundle: %v", err)
	}
	if len(forgedBundle.References) != 1 {
		t.Fatalf("forged references = %+v, want one", forgedBundle.References)
	}
	if ref := forgedBundle.References[0]; ref.TargetKind != "external" || ref.Route != "" || ref.PublicationID != "" || ref.Title == earlierTitle {
		t.Fatalf("forged target_route reference = %+v, want external with no story route/title", ref)
	}
	if len(forgedBundle.SourceEntities) != 1 || forgedBundle.SourceEntities[0].TargetRoute != "" {
		t.Fatalf("forged source entity target_route = %+v, want empty", forgedBundle.SourceEntities)
	}
}

func TestRelatedReliesOnCitationsLinkBothDirections(t *testing.T) {
	l := newRelatedLab(t)
	earlier := l.publish("doc-earlier", 1, "Harbor reopens")
	captured := l.capture(l.svc.publicationExportReadURL(earlier.RoutePath), "", "The harbor reopened at dawn")
	later := l.publish("doc-later", 1, "Ferries resume", captured)

	onLater := l.related(later.RoutePath)
	if len(onLater.Links) != 1 || onLater.Links[0].Route.Bare != earlier.RoutePath || onLater.Links[0].Reason != relatedReasonCited {
		t.Fatalf("later related = %v (%v), want earlier as cited", titlesOf(onLater), relatedRoutes(onLater))
	}
	onEarlier := l.related(earlier.RoutePath)
	if len(onEarlier.Links) != 1 || onEarlier.Links[0].Route.Bare != later.RoutePath || onEarlier.Links[0].Reason != relatedReasonCitedBy {
		t.Fatalf("earlier related = %v (%v), want later as cited_by", titlesOf(onEarlier), relatedRoutes(onEarlier))
	}
}

func TestRelatedDampensHubSourceInsteadOfDroppingIt(t *testing.T) {
	l := newRelatedStoryLab(t)
	l.svc.related.tuning.Threshold = 0.4
	l.svc.related.tuning.MinLinks = 0
	hub := l.capture("https://wire.example/hub", "", "A page many stories cite")
	var first *PublishTextureResponse
	for i := 0; i < 7; i++ {
		resp := l.publish("doc-hubdamp-"+string(rune('a'+i)), 1, "Hub damped "+string(rune('a'+i)), hub)
		if first == nil {
			first = resp
		}
	}
	got := l.related(first.RoutePath)
	if len(got.Links) != 6 {
		t.Fatalf("dampened hub links = %d, want 6 other citers", len(got.Links))
	}
	for _, link := range got.Links {
		if link.Reason != relatedReasonCapture || link.Shared.Citers != 7 {
			t.Fatalf("hub link = %+v, want capture with 7 citers", link)
		}
	}
}

func TestRelatedUsesStoredStoryVectorsAndSkipsWithoutThem(t *testing.T) {
	l := newRelatedLab(t)
	ctx := context.Background()
	a := l.publish("doc-vec-a", 1, "Harbor reopens")
	b := l.publish("doc-vec-b", 1, "Ferries resume")
	c := l.publish("doc-vec-c", 1, "Glacier retreat")
	if err := l.store.ensureVectorTables(ctx); err != nil {
		t.Skipf("pgvector unavailable: %v", err)
	}
	insert := func(resp *PublishTextureResponse, doc, words string) {
		t.Helper()
		vec := vecLiteral(embedder.FakeVector(words))
		_, err := l.store.corpus().Exec(`INSERT INTO vec_story_passages
			(story_id, version_id, ordinal, text_sha, day, model, embedding, refused, embedded_on)
			VALUES (?, ?, 0, ?, CURRENT_DATE, ?, ?::halfvec(256), '', CURRENT_DATE)`,
			l.pubID(doc), l.versionCanonicalID(labOwner, resp), embedder.TextSHA(words), embedder.ModelHash, vec)
		if err != nil {
			t.Fatalf("insert vector %s: %v", doc, err)
		}
	}
	insert(a, "doc-vec-a", "harbor reopening dockworkers ferries resume")
	insert(b, "doc-vec-b", "harbor reopening dockworkers ferries resume")
	insert(c, "doc-vec-c", "glacier ice sheet mountain retreat climate")

	got := l.related(a.RoutePath)
	if len(got.Links) != 1 || got.Links[0].Route.Bare != b.RoutePath || got.Links[0].Reason != relatedReasonSemantic {
		t.Fatalf("vector related = %v reasons=%v, want only b as semantic", titlesOf(got), func() []string {
			var out []string
			for _, link := range got.Links {
				out = append(out, link.Reason)
			}
			return out
		}())
	}
	// Without any stored story vector the walk still answers cleanly.
	if _, err := l.store.corpus().Exec(`DELETE FROM vec_story_passages`); err != nil {
		t.Fatal(err)
	}
	if got := l.related(a.RoutePath); len(got.Links) != 0 {
		t.Fatalf("without vectors related = %v, want none", titlesOf(got))
	}
}

func TestRelatedVectorCapsQueryPassagesNotJoinedRows(t *testing.T) {
	l := newRelatedLab(t)
	ctx := context.Background()
	if err := l.store.ensureVectorTables(ctx); err != nil {
		t.Skipf("pgvector unavailable: %v", err)
	}
	insertAt := func(resp *PublishTextureResponse, doc string, ordinal int, words string) {
		t.Helper()
		vec := vecLiteral(embedder.FakeVector(words))
		_, err := l.store.corpus().Exec(`INSERT INTO vec_story_passages
			(story_id, version_id, ordinal, text_sha, day, model, embedding, refused, embedded_on)
			VALUES (?, ?, ?, ?, CURRENT_DATE, ?, ?::halfvec(256), '', CURRENT_DATE)`,
			l.pubID(doc), l.versionCanonicalID(labOwner, resp), ordinal, embedder.TextSHA(words), embedder.ModelHash, vec)
		if err != nil {
			t.Fatalf("insert vector %s[%d]: %v", doc, ordinal, err)
		}
	}
	a := l.publish("doc-vec-cap-a", 1, "Multi passage anchor")
	insertAt(a, "doc-vec-cap-a", 0, "harbor port cranes cargo shipping dock")
	insertAt(a, "doc-vec-cap-a", 1, "harbor port cranes cargo shipping dockyard")
	insertAt(a, "doc-vec-cap-a", 2, "quantum superconductor qubit cryostat dilution")

	// Fill 10 neighbours matching ordinals 0 and 1 so those two passages alone produce 16+ joined rows.
	for i := 0; i < 10; i++ {
		doc := fmt.Sprintf("doc-vec-cap-fill-%d", i)
		resp := l.publish(doc, 1, fmt.Sprintf("Harbor filler %d", i))
		insertAt(resp, doc, 0, "harbor port cranes cargo shipping")
	}
	// Target story matches ONLY ordinal 2 at score ~1.0; if LIMIT 16 sits outside the LATERAL join, ordinal 2 is dropped.
	target := l.publish("doc-vec-cap-target", 1, "Quantum cryostat breakthrough")
	insertAt(target, "doc-vec-cap-target", 0, "quantum superconductor qubit cryostat dilution")

	got := l.related(a.RoutePath)
	found := false
	for _, link := range got.Links {
		if link.Route.Bare == target.RoutePath && link.Reason == relatedReasonSemantic {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("passage ordinal 2 match dropped; related links = %v", titlesOf(got))
	}
}
