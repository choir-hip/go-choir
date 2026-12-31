package platform

// Failure list: a desk becomes a story, a stale writer moves its head,
// a junk slug escapes, a missing or private pin publishes, aliases diverge,
// a cursor switches versions, or guest prose enters the public document.
import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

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
		if err != nil || !strings.HasSuffix(first.EditionID, "-v1") {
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
		if err != nil || old.EditionID != first.EditionID || old.Stories[0].Rank != 2 {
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
		if slug == "technology" && len(d.Children) != 2 {
			t.Fatal("children", d.Children)
		}
		if _, err := s.GetPublicationBundleByRoute(ctx, d.RoutePath+"/v1"); err != nil {
			t.Fatal(err)
		}
		for _, section := range []string{e.Section, strings.Replace(e.Section, "technology", "tech_ai", 1)} {
			var page FrontPage
			want := 2
			if section == "" {
				want = 3
			}
			raw = query("publications/front?section=" + section)
			if err := json.Unmarshal([]byte(raw), &page); err != nil || page.EditionID != d.VersionID || len(page.Stories) != want || page.Stories[0].PublicationID != e.Entries[0].PublicationID || len(page.Sections) < 10 {
				t.Fatal(err, raw)
			}
			for _, sec := range page.Sections {
				if types.CanonicalBeat(sec.ID) == "" {
					t.Fatal(sec)
				}
			}
		}
	}
	raw, err := s.listFrontStoriesInSection(ctx, 100, "", "", false)
	if err != nil || len(raw.Stories) != 3 {
		t.Fatal("desk leaked into raw feed", raw, err)
	}
}

// Failure list: the tail repeats pins, restores omissions, follows a new
// version, loses promoted stories, or spills into a nested desk.
func TestDeskBackfill(t *testing.T) {
	f, e := editionFixture(t)
	s, ctx := f.svc, t.Context()
	scores := map[string]any{}
	for i, doc := range []string{"high", "low", "omit", "other"} {
		publishStoryRevision(t, s, doc, 1, doc, doc+" happened.", nil)
		id := types.StoryPublicationID("paper-owner", doc)
		section := "world"
		if doc == "high" {
			section = "tech_ai"
		}
		scores[id] = map[string]any{"revision": 1, "section": section, "prominence": []float64{.95, .2, 1, .4}[i]}
	}
	raw, _ := json.Marshal(map[string]any{"version": 1, "scores": scores})
	path := filepath.Join(t.TempDir(), "scores.json")
	writeScores(t, path, string(raw))
	s.SetFrontImportancePath(path)
	for _, section := range []string{"technology/ai", "technology", ""} {
		e.Section = section
		if section == "" {
			e.Omissions = []types.FrontEditionOmission{{PublicationID: types.StoryPublicationID("paper-owner", "omit"), Reason: "private-editorial-reason"}}
		}
		if err := s.publishDesk(ctx, "paper-owner", "paper", e); err != nil {
			t.Fatal(err)
		}
	}
	desk, _, _, err := s.readDesk(ctx, "front", nil)
	if err != nil || desk == nil {
		t.Fatal(err)
	}
	bundle, err := s.GetPublicationBundleByRoute(ctx, desk.RoutePath+"/v1")
	if err != nil {
		t.Fatal(err)
	}
	public, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), "private-editorial-reason") || strings.Contains(string(public), e.Omissions[0].PublicationID) {
		t.Fatal("editorial omission leaked in public bundle")
	}
	for _, section := range []string{"technology", "tech_ai", ""} {
		page := sectionPage(t, s, 3, "", section)
		if len(page.Stories) != 3 || page.Stories[0].Rank != 1 || !page.Stories[0].IsLead || page.Stories[1].Rank != 2 || page.Stories[2].Rank != 0 || page.Stories[2].Title != "high" {
			t.Fatal(section, storyIDs(page))
		}
	}
	if page := sectionPage(t, s, 10, "", "technology/ai"); len(page.Stories) != 2 || page.NextCursor != "" {
		t.Fatal(page)
	}
	page := sectionPage(t, s, 2, "", "")
	if page.NextCursor == "" {
		t.Fatal("missing tail boundary")
	}
	id := page.EditionID
	e.PredecessorEditionID, e.EditionID, e.FrontRevisionID, e.Omissions = "a", "b", "rev2", nil
	if err := s.publishDesk(ctx, "paper-owner", "paper", e); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for {
		if page.EditionID != id {
			t.Fatal("version changed")
		}
		for _, r := range page.Stories {
			if seen[r.PublicationID] || r.Title == "omit" {
				t.Fatal(r.Title)
			}
			seen[r.PublicationID] = true
		}
		if page.NextCursor == "" {
			break
		}
		cur, err := decodeFrontCursor(page.NextCursor)
		if err != nil {
			t.Fatal(err)
		}
		cur.EditionID = "wrong-v1"
		if _, err := s.ListFrontStories(ctx, 1, encodeFrontCursor(*cur)); !errors.Is(err, ErrInvalidFrontCursor) {
			t.Fatal(err)
		}
		page = sectionPage(t, s, 1, page.NextCursor, "")
	}
	if len(seen) != 6 {
		t.Fatal(seen)
	}
}

// Revoking Harbor v1 must not let the unranked tail substitute its live v3.
func TestDeskDroppedPinExcludedFromTail(t *testing.T) {
	f, e := editionFixture(t)
	if err := f.svc.publishDesk(t.Context(), "paper-owner", "paper", e); err != nil {
		t.Fatal(err)
	}
	pub := e.Entries[1].PublicationID
	id, err := publicationVersionCanonicalID("paper-owner", publicationVersionID(pub, 1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec("UPDATE og_objects SET tombstone=TRUE WHERE canonical_id=?", id); err != nil {
		t.Fatal(err)
	}
	page := sectionPage(t, f.svc, 20, "", "")
	if len(page.Stories) != 2 || page.Stories[0].Rank != 1 || page.Stories[1].Title != "Canal dredged" {
		t.Fatal(storyIDs(page))
	}
}
