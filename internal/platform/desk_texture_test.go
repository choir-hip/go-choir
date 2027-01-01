package platform

// Failure list: a desk becomes a story, a stale writer moves its head,
// a junk slug escapes, a missing or private pin publishes, aliases diverge,
// a cursor switches versions, or guest prose enters the public document.
import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestLivingDeskTexture(t *testing.T) {
	f, a := editionFixture(t)
	s, ctx := f.svc, t.Context()
	a.ThreeCast = &types.DeskCastSummary{Pastcast: "Yesterday", Nowcast: "Today", Forecast: "Tomorrow"}
	if _, err := s.PublishTexture(ctx, PublishTextureRequest{OwnerID: "paper-owner", PublishMode: PublishModeDesk, SourceDocID: deskDocPrefix + "front", SourceRevisionID: "forged", RevisionNumber: 1, Content: "private"}); err == nil {
		t.Fatal("generic desk write")
	}

	if s.isAutopaperStory(frontPublicationMeta{OwnerID: "paper-owner", PublishMode: PublishModeDesk}) {
		t.Fatal("desk in story feed")
	}
	for _, junk := range []string{"bet365", "wztv", "aest-date-time-share"} {
		e := a
		e.Section = junk
		e.EditionID = junk
		if _, err := s.PutFrontEdition(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	legacy, err := s.ListFrontStories(ctx, 100, "")
	if err != nil || len(legacy.Sections) != 0 {
		t.Fatal("junk legacy section", legacy, err)
	}
	for _, slug := range []string{"technology/ai", "technology/cybersecurity", "technology", "front"} {
		e := a
		if slug != "front" {
			e.Section = slug
		}
		publish := func() error { return s.publishDesk(ctx, "paper-owner", "paper", e) }
		e.Entries[0].VersionNumber = 0
		if publish() == nil {
			t.Fatal("unpinned")
		}
		e.Entries[0].VersionNumber = 99
		if publish() == nil {
			t.Fatal("missing")
		}
		e.Entries[0].VersionNumber = 1
		if err := publish(); err != nil {
			t.Fatal(slug, err)
		}
		first, err := s.ListFrontStoriesInSection(ctx, 1, "", e.Section)
		if err != nil || !strings.HasSuffix(first.EditionID, "-v1") || first.EditionPublishedAt == nil || first.EditionPublishedAt.IsZero() {
			t.Fatal(first, err)
		}
		e.PredecessorEditionID, e.EditionID, e.FrontRevisionID = "a", "b", "rev2"
		if err := publish(); err != nil {
			t.Fatal(err)
		}
		if err := publish(); err != nil {
			t.Fatal("replay", err)
		}
		old, err := s.ListFrontStoriesInSection(ctx, 1, first.NextCursor, e.Section)
		if err != nil || old.EditionID != first.EditionID || old.EditionPublishedAt == nil || !old.EditionPublishedAt.Equal(*first.EditionPublishedAt) || old.Stories[0].Rank != 2 {
			t.Fatal(old, err)
		}
		h := NewHandler(s)
		query := func(url string) string {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/internal/platform/"+url, nil)
			r.Header.Set("X-Internal-Caller", "true")
			if strings.HasPrefix(url, "desks") {
				h.HandleDeskTexture(w, r)
			} else {
				h.HandleInternalFrontStories(w, r)
			}
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			return w.Body.String()
		}
		var d DeskTexture
		raw := query("desks/texture?slug=" + slug)
		if err := json.Unmarshal([]byte(raw), &d); err != nil || d.Version != 2 || d.DeskSlug != slug || !strings.Contains(raw, "choir.texture_doc.v2") || strings.Count(string(d.BodyDoc), `"transclusion"`) != 2+len(d.Children) {
			t.Fatal(err, raw)
		}
		if d.ThreeCast == nil || d.ThreeCast.Forecast != "Tomorrow" {
			t.Fatal("lost summary")
		}
		if len(d.Entries) != 2 || d.Entries[1].VersionNumber != 3 || strings.Contains(string(d.SourceEntities), "revision_id") {
			t.Fatal("stale desk", slug, string(d.SourceEntities))
		}
		if slug == "technology" && len(d.Children) != 2 {
			t.Fatal("children", d.Children)
		}
		if _, err := s.GetPublicationBundleByRoute(ctx, d.RoutePath+"/v1"); err != nil {
			t.Fatal(err)
		}
		for _, section := range []string{e.Section, strings.Replace(e.Section, "technology", "tech_ai", 1)} {
			var page FrontPage
			raw = query("publications/front?section=" + section)
			if err := json.Unmarshal([]byte(raw), &page); err != nil || page.EditionID != d.VersionID || page.EditionPublishedAt == nil || d.PublishedAt == nil || !page.EditionPublishedAt.Equal(*d.PublishedAt) || len(page.Stories) != 2 || page.Stories[0].PublicationID != e.Entries[0].PublicationID || len(page.Sections) < 10 {
				t.Fatal(err, raw)
			}
			for _, sec := range page.Sections {
				if types.CanonicalBeat(sec.ID) == "" {
					t.Fatal(sec)
				}
			}
		}
	}
	// A child may advance without another category decision.
	child := a
	child.Section = "technology/ai"
	child.EditionID, child.PredecessorEditionID, child.FrontRevisionID = "c", "b", "rev3"
	if err := s.publishDesk(ctx, "paper-owner", "paper", child); err != nil {
		t.Fatal(err)
	}
	parent, _, _, err := s.readDesk(ctx, "technology", nil)
	if err != nil || parent == nil || len(parent.Children) != 2 {
		t.Fatal(err, parent)
	}
	for _, link := range parent.Children {
		if link.DeskSlug == child.Section && link.Version != 3 {
			t.Errorf("stale child %v", link)
		}
	}
	raw, err := s.listFrontStoriesInSection(ctx, 100, "", "", false)
	if err != nil || len(raw.Stories) != 3 {
		t.Fatal("desk leaked into raw feed", raw, err)
	}
}

// Failure list: legacy Front embeds sections, freezes quotes or links, changes
// signed history, follows a new selection on page two or skips a surviving rank.
func TestLiveFrontProjection(t *testing.T) {
	f, e := editionFixture(t)
	s, ctx := f.svc, t.Context()
	publish := func(a types.FrontEdition) {
		t.Helper()
		if err := s.publishDesk(ctx, "paper-owner", "paper", a); err != nil {
			t.Fatal(err)
		}
	}
	child := e
	child.Section = "technology"
	publish(child)
	// Materialize an old Front, including a child, even after new writes stop doing so.
	heads, err := s.deskHeads(ctx)
	if err != nil || len(heads) != 1 {
		t.Fatal(heads, err)
	}
	legacy := &DeskMetadata{DeskSlug: "front", Entries: e.Entries, DecisionID: e.EditionID, Children: []DeskLink{heads[0].DeskLink}, ChildDeskSlugs: []string{"technology"}}
	pins, _, err := s.deskPins(ctx, nil, "paper-owner", legacy)
	if err != nil {
		t.Fatal(err)
	}
	doc, entities, err := texturedoc.DeskDocument(deskDocPrefix+"front", pins)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.publishTextureLocked(ctx, PublishTextureRequest{OwnerID: "paper-owner", ComputerID: "paper", PublishMode: PublishModeDesk, SourceDocID: deskDocPrefix + "front", SourceRevisionID: e.FrontRevisionID, RevisionNumber: 1, Title: "Front", Slug: "desk-front", BodyDoc: mustJSONRaw(doc), SourceEntities: mustJSONRaw(entities)}, legacy)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.ListFrontStories(ctx, 1, "")
	if err != nil || first.NextCursor == "" {
		t.Fatal(first, err)
	}
	invalid := encodeFrontCursor(frontCursor{EditionID: first.EditionID, Offset: 3})
	if _, err := s.ListFrontStories(ctx, 1, invalid); err != ErrInvalidFrontCursor {
		t.Fatal("out-of-range cursor", err)
	}
	latest := publishStoryRevision(t, s, "doc-harbor", 5, "Harbor update", "Ships are moving.", nil)
	d, _, _, err := s.readDesk(ctx, "front", nil)
	if err != nil || d == nil {
		t.Fatal(err)
	}
	if len(d.Children) != 0 || len(d.Entries) != 2 || d.Entries[1].VersionNumber != 5 || d.Entries[1].RevisionID != "doc-harbor-rev-5" {
		t.Errorf("live metadata %+v", d.DeskMetadata)
	}
	b, err := s.GetPublicationBundleByRoute(ctx, d.RoutePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.Artifact.Content, "Harbor update") || strings.Contains(b.Artifact.Content, "Technology") || strings.Count(string(b.Artifact.BodyDoc), `"transclusion"`) != 2 || !strings.Contains(string(b.Artifact.SourceEntities), `"uri":"https://choir.news`+latest.RoutePath+`"`) || len(b.Payload.Manifest) != 0 {
		t.Errorf("live content %s, sources %s", b.Artifact.Content, b.Artifact.SourceEntities)
	}
	var sources []texturedoc.SourceEntity
	if err := json.Unmarshal(b.Artifact.SourceEntities, &sources); err != nil || len(sources) != 2 || sources[1].Target.ID != latest.PublicationID || len(sources[1].Target.Metadata) != 1 || sources[1].Target.Metadata["publication_id"] != latest.PublicationID {
		t.Fatal(sources, err)
	}
	if len(b.SourceEntities) != 2 || len(b.Transclusions) != 2 || len(b.References) != 2 || b.SourceEntities[1].TargetID != latest.PublicationID || b.SourceEntities[1].TargetRoute != latest.RoutePath || b.References[1].Route != latest.RoutePath || b.Transclusions[1].SourceEntityID != sources[1].SourceEntityID || b.Version.ManifestHash != "" || b.Payload.ManifestHash != "" {
		t.Errorf("inconsistent projected sources %v references %v transclusions %d", b.SourceEntities, b.References, len(b.Transclusions))
	}
	category, err := s.ListFrontStoriesInSection(ctx, 10, "", "technology")
	if err != nil || len(category.Stories) != 2 || category.Stories[1].LatestRevision != 5 {
		t.Fatal(category, err)
	}
	history, err := s.GetPublicationBundleByRoute(ctx, d.RoutePath+"/v1")
	if err != nil || !strings.Contains(string(history.Artifact.SourceEntities), latest.RoutePath+"/v1") || sha256Hex(history.Payload.Manifest) != history.Payload.ManifestHash || strings.Contains(history.Artifact.Content, "Harbor update") {
		t.Fatal("history changed", err)
	}
	checkHistory := func(b *PublicationBundle, index int) {
		t.Helper()
		route := latest.RoutePath + "/v1"
		if len(b.References) != index+1 || len(b.SourceEntities) <= index || b.References[index].Route != route || b.References[index].URL != "https://choir.news"+route || b.SourceEntities[index].TargetRoute != route || b.References[index].PublicationID != latest.PublicationID || !strings.Contains(string(b.Artifact.SourceEntities), route) {
			t.Errorf("inconsistent historical links at index %d", index)
		}
	}
	checkHistory(history, 1)
	e.EditionID, e.PredecessorEditionID, e.FrontRevisionID = "b", "a", "rev2"
	e.Entries = e.Entries[:1]
	publish(e)
	current, err := s.GetPublicationBundleByRoute(ctx, d.RoutePath+"/v2")
	if err != nil || strings.Contains(current.Artifact.Content, "Technology") || len(current.Payload.Manifest) == 0 {
		t.Fatal("new Front wrote category", err)
	}
	id, _ := publicationCanonicalFor("paper-owner", e.Entries[0].PublicationID)
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET metadata=jsonb_set(metadata::jsonb,'{state}','"archived"')::text WHERE canonical_id=?`, id); err != nil {
		t.Fatal(err)
	}
	filtered, err := s.GetPublicationBundleByRoute(ctx, d.RoutePath+"/v1")
	if err != nil || len(filtered.Payload.Manifest) != 0 {
		t.Fatal("filtered history", err)
	}
	checkHistory(filtered, 0)
	page, err := s.ListFrontStories(ctx, 1, first.NextCursor)
	if err != nil || page.EditionID != first.EditionID || len(page.Stories) != 1 || page.Stories[0].Rank != 2 || page.Stories[0].LatestRevision != 5 || page.Stories[0].Route.Bare != latest.RoutePath || page.Stories[0].Route.Permalink != latest.RoutePath+"/v5" || page.Stories[0].Title != "Harbor update" {
		t.Fatal(page, err)
	}
	empty, _ := frontPageJSON(t, s)
	if len(empty.Stories) != 0 || len(empty.Sections) == 0 {
		t.Fatal("unexpected refill or lost navigation", empty)
	}
}

func TestLiveFrontRejectsInvalidHead(t *testing.T) {
	f, e := editionFixture(t)
	if err := f.svc.publishDesk(t.Context(), "paper-owner", "paper", e); err != nil {
		t.Fatal(err)
	}
	id, _ := publicationVersionCanonicalID("paper-owner", publicationVersionID(e.Entries[1].PublicationID, 3))
	for _, edit := range []string{`metadata=jsonb_set(metadata::jsonb,'{source_doc_id}','"another"')::text`, `metadata=jsonb_set(metadata::jsonb,'{source_doc_id}','"doc-harbor"')::text,tombstone=true`} {
		if _, err := f.store.corpus().Exec("UPDATE og_objects SET "+edit+" WHERE canonical_id=?", id); err != nil {
			t.Fatal(err)
		}
		page, _ := frontPageJSON(t, f.svc)
		if len(page.Stories) != 1 || page.Stories[0].Rank != 1 {
			t.Errorf("invalid latest version served or stale fallback: %v", storyIDs(page))
		}
	}
}

// The saved v1 is still readable. A private v3 must suppress the slot on
// both live surfaces, including all stale fields in the public bundle.
func TestLiveFrontPrivateHead(t *testing.T) {
	f, e := editionFixture(t)
	ctx := t.Context()
	if err := f.svc.publishDesk(ctx, "paper-owner", "paper", e); err != nil {
		t.Fatal(err)
	}
	id, _ := publicationVersionCanonicalID("paper-owner", publicationVersionID(e.Entries[1].PublicationID, 3))
	policy := "choir.publication_policy:paper-owner:private-head"
	err := f.svc.ogStore().PutBatch(ctx, objectgraph.Batch{
		Objects: []objectgraph.Object{{CanonicalID: policy, ObjectKind: "choir.publication_policy", OwnerID: "paper-owner", Body: json.RawMessage(`{}`), Metadata: json.RawMessage(`{"access_policy_json":"{\"visibility\":\"private\"}"}`)}},
		Edges:   []objectgraph.Edge{{FromID: id, ToID: policy, Kind: "has_policy", Metadata: json.RawMessage(`{}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	d, stories, _, err := f.svc.readDesk(ctx, "front", nil)
	if err != nil || len(stories) != 1 || stories[0].vm.PublicationID != e.Entries[0].PublicationID {
		t.Fatal(err, stories)
	}
	b, err := f.svc.GetPublicationBundleByRoute(ctx, d.RoutePath)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(mustJSONRaw(b))
	if strings.Contains(raw, "Harbor reopens") || strings.Contains(raw, e.Entries[1].PublicationID) || !strings.Contains(raw, "Bridge closes") {
		t.Fatal("private story or stale reference in bundle")
	}
}
