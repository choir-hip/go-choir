package platform

// Failure list: two first writers win, a stale retry moves the head, an ID
// changes meaning, a missing or revoked pin commits or leaks into the tail,
// explicit omissions leak into the tail, a later version or score replaces a
// pin, a cursor follows the new head or duplicates ranked entries, or a
// non-Paper guest writes the global edition.
import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func editionFixture(t *testing.T) (frontFixture, types.FrontEdition) {
	f := newFrontFixture(t)
	f.svc.SetAutopaperOwners([]string{"paper-owner"})
	page, _ := frontPageJSON(t, f.svc)
	if len(page.Stories) != 3 || page.Stories[0].Title != "Harbor reopens" {
		t.Fatal(storyIDs(page))
	}
	a := types.FrontEdition{SchemaVersion: types.FrontEditionSchemaVersion, EditionID: "a", PublishedAt: time.Now().UTC(), DecisionDigest: "decision", FrontDocID: "front", FrontRevisionID: "rev"}
	for i, j := range []int{2, 0} {
		row := page.Stories[j]
		a.Entries = append(a.Entries, types.FrontEditionEntry{PublicationID: row.PublicationID, VersionNumber: 1, RevisionID: []string{"doc-bridge-rev-1", "doc-harbor-rev-1"}[i], RoutePath: row.Route.Bare, Rank: i + 1, IsLead: i == 0, Prominence: 0.6})
	}
	return f, a
}

func TestFrontEditionTraversal(t *testing.T) {
	f, a := editionFixture(t)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "scores.json")
	f.svc.SetFrontImportancePath(path)
	writeScores(t, path, fmt.Sprintf(`{"version":1,"scores":{%q:{"revision":1,"prominence":0.2,"section":"world"}}}`, a.Entries[0].PublicationID))
	if _, err := f.svc.PutFrontEdition(ctx, a); err != nil {
		t.Fatal(err)
	}
	first, err := f.svc.ListFrontStories(ctx, 1, "")
	if err != nil || len(first.Stories) != 1 || first.NextCursor == "" {
		t.Fatal(first, err)
	}
	if r := first.Stories[0]; r.Title != "Bridge closes" || r.Prominence == nil || *r.Prominence != 0.6 || r.Section != "world" {
		t.Fatalf("%+v", r)
	}
	b := a
	b.EditionID = "b"
	if _, err := f.svc.PutFrontEdition(ctx, b); !errors.Is(err, ErrFrontEditionConflict) {
		t.Fatal(err)
	}
	b.PredecessorEditionID = "a"
	b.Entries = b.Entries[:1]
	if _, err := f.svc.PutFrontEdition(ctx, b); err != nil {
		t.Fatal(err)
	}
	if got, err := f.svc.PutFrontEdition(ctx, a); err != nil || got.EditionID != "a" {
		t.Fatal(got, err)
	}
	if got, err := f.svc.GetCurrentFrontEdition(ctx); err != nil || got.EditionID != "b" {
		t.Fatal(got, err)
	}
	stale := a
	stale.EditionID = "stale"
	stale.PredecessorEditionID = "a"
	if _, err := f.svc.PutFrontEdition(ctx, stale); !errors.Is(err, ErrFrontEditionConflict) {
		t.Fatal(err)
	}
	a.Entries[0].Prominence = 0.25
	if _, err := f.svc.PutFrontEdition(ctx, a); !errors.Is(err, ErrFrontEditionConflict) {
		t.Fatal(err)
	}
	a.DecisionDigest = "changed"
	if _, err := f.svc.PutFrontEdition(ctx, a); !errors.Is(err, ErrFrontEditionConflict) {
		t.Fatal(err)
	}
	page, err := f.svc.ListFrontStories(ctx, 10, first.NextCursor)
	if err != nil || len(page.Stories) != 2 || page.Stories[0].LatestRevision != 1 || page.Stories[0].Dek != "The harbor may reopen." || page.Stories[0].Rank != 2 || page.Stories[1].Rank != 0 || page.Stories[1].IsLead || page.NextCursor != "" {
		t.Fatal(page, err)
	}
	if first.EditionPublishedAt == nil || !first.EditionPublishedAt.Equal(a.PublishedAt.UTC()) {
		t.Fatalf("expected EditionPublishedAt %v on front page, got %v", a.PublishedAt.UTC(), first.EditionPublishedAt)
	}
	if page.EditionPublishedAt == nil || !page.EditionPublishedAt.Equal(a.PublishedAt.UTC()) {
		t.Fatalf("expected EditionPublishedAt %v on cursor page, got %v", a.PublishedAt.UTC(), page.EditionPublishedAt)
	}
	// Section/beat edition parity: EditionPublishedAt is also returned for section feeds.
	sec := a
	sec.Section = "world"
	sec.EditionID = "pub-world-v1"
	sec.PredecessorEditionID = ""
	sec.PublishedAt = a.PublishedAt.Add(-15 * time.Minute).UTC()
	if _, err := f.svc.PutFrontEdition(ctx, sec); err != nil {
		t.Fatal(err)
	}
	secPage, err := f.svc.ListFrontStoriesInSection(ctx, 10, "", "world")
	if err != nil {
		t.Fatal(err)
	}
	if secPage.EditionPublishedAt == nil || !secPage.EditionPublishedAt.Equal(sec.PublishedAt.UTC()) {
		t.Fatalf("expected EditionPublishedAt %v on section page, got %v", sec.PublishedAt.UTC(), secPage.EditionPublishedAt)
	}
}

func TestFrontEditionRefusedPins(t *testing.T) {
	f, a := editionFixture(t)
	ctx := t.Context()
	a.Entries[0].VersionNumber = 99
	if _, err := f.svc.PutFrontEdition(ctx, a); err == nil {
		t.Fatal("missing version")
	}
	a.Entries[0].VersionNumber = 1
	if _, err := f.svc.PutFrontEdition(ctx, a); err != nil {
		t.Fatal(err)
	}
	id, err := publicationVersionCanonicalID("paper-owner", publicationVersionID(a.Entries[0].PublicationID, 1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.corpus().Exec("UPDATE og_objects SET tombstone=TRUE WHERE canonical_id=?", id); err != nil {
		t.Fatal(err)
	}
	a.EditionID = "b"
	a.PredecessorEditionID = "a"
	if _, err = f.svc.PutFrontEdition(ctx, a); err == nil {
		t.Fatal("revoked version")
	}
	page, _ := frontPageJSON(t, f.svc)
	if len(page.Stories) != 2 || page.Stories[0].Title != "Harbor reopens" || page.Stories[0].Rank != 2 || page.Stories[1].Rank != 0 || page.Stories[1].Title == "Bridge closes" {
		t.Fatal(page)
	}
}

func TestFrontEditionRace(t *testing.T) {
	f, a := editionFixture(t)
	result := make(chan error, 2)
	for _, id := range []string{"first", "other"} {
		b := a
		b.EditionID = id
		go func() { _, err := f.svc.PutFrontEdition(t.Context(), b); result <- err }()
	}
	x, y := <-result, <-result
	if !(x == nil && errors.Is(y, ErrFrontEditionConflict) || y == nil && errors.Is(x, ErrFrontEditionConflict)) {
		t.Fatal(x, y)
	}
}
func TestFrontEditionRoute(t *testing.T) {
	f, a := editionFixture(t)
	f.svc.relationTier = func(id string) (bool, error) { return id == "paper", nil }
	h := NewHandler(f.svc)
	send := func(owner, computer string, internal bool, want int) {
		raw, _ := json.Marshal(types.FrontEditionRequest{OwnerID: owner, ComputerID: computer, Edition: a})
		r := httptest.NewRequest("POST", types.FrontEditionPath, bytes.NewReader(raw))
		if internal {
			r.Header.Set("X-Internal-Caller", "true")
		}
		w := httptest.NewRecorder()
		h.HandleFrontEdition(w, r)
		if w.Code != want {
			t.Fatalf("want %d got %d %s", want, w.Code, w.Body)
		}
	}
	send("paper-owner", "paper", false, 403)
	send("other", "paper", true, 403)
	send("paper-owner", "private", true, 403)
	bad := a
	bad.EditionID = "head"
	rawBad, _ := json.Marshal(types.FrontEditionRequest{OwnerID: "other", ComputerID: "private", Edition: bad})
	reqBad := httptest.NewRequest("POST", types.FrontEditionPath, bytes.NewReader(rawBad))
	reqBad.Header.Set("X-Internal-Caller", "true")
	wBad := httptest.NewRecorder()
	h.HandleFrontEdition(wBad, reqBad)
	if wBad.Code != 403 {
		t.Fatalf("unauthorized invalid payload want 403 got %d %s", wBad.Code, wBad.Body)
	}
	send("paper-owner", "paper", true, 200)
	a.EditionID = "b"
	send("paper-owner", "paper", true, 409)
	a.EditionID = "head"
	send("paper-owner", "paper", true, 400)
}

// A restricted or tombstoned has_policy object must close both admission and
// read-time serving of an already-committed Front edition pin.
func TestFrontEditionPolicyRevocationFailClosed(t *testing.T) {
	f, a := editionFixture(t)
	ctx := t.Context()
	if _, err := f.svc.PutFrontEdition(ctx, a); err != nil {
		t.Fatal(err)
	}
	desk := a
	desk.Section = "technology"
	if err := f.svc.publishDesk(ctx, "paper-owner", "paper", desk); err != nil {
		t.Fatal(err)
	}
	d, _, _, err := f.svc.readDesk(ctx, "technology", nil)
	if err != nil || d == nil {
		t.Fatal(err)
	}
	versionID, err := publicationVersionCanonicalID("paper-owner", publicationVersionID(a.Entries[0].PublicationID, a.Entries[0].VersionNumber))
	if err != nil {
		t.Fatal(err)
	}
	policyID := "choir.publication_policy:paper-owner:restrict-1"
	og := f.svc.ogStore()
	if err := og.PutBatch(ctx, objectgraph.Batch{
		Objects: []objectgraph.Object{{
			CanonicalID: policyID,
			ObjectKind:  "choir.publication_policy",
			OwnerID:     "paper-owner",
			Body:        json.RawMessage(`{}`),
			Metadata:    json.RawMessage(`{"access_policy_json":"{\"visibility\":\"private\",\"route\":\"private\"}"}`),
		}},
		Edges: []objectgraph.Edge{{
			FromID:   versionID,
			ToID:     policyID,
			Kind:     "has_policy",
			Metadata: json.RawMessage(`{}`),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	// Read-time revocation: restricted story disappears from committed edition
	// and never leaks back through the chronological tail.
	page, _ := frontPageJSON(t, f.svc)
	if len(page.Stories) != 2 || page.Stories[0].Title != "Harbor reopens" || page.Stories[0].Rank != 2 || page.Stories[1].Rank != 0 || page.Stories[1].Title == "Bridge closes" {
		t.Fatalf("restricted policy leaked story: %+v", storyIDs(page))
	}
	// Read-time revocation on a living Desk Texture: the revoked story
	// disappears cleanly from the desk route, desk API, and section projection
	// (no 500 outage) while write admission stays fail-closed.
	bundle, err := f.svc.GetPublicationBundleByRoute(ctx, d.RoutePath)
	if err != nil {
		t.Fatalf("desk route 500/404 after single-pin revocation: %v", err)
	}
	rawBundle, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawBundle), "Bridge closes") || !strings.Contains(string(bundle.Artifact.BodyDoc), "Harbor reopens") {
		t.Fatalf("desk route leaked revoked story anywhere in bundle or dropped surviving story: bundle=%s", string(rawBundle))
	}
	techPage, err := f.svc.ListFrontStoriesInSection(ctx, 10, "", "technology")
	if err != nil {
		t.Fatalf("desk section returned error after single-pin revocation: %v", err)
	}
	if len(techPage.Stories) != 1 || techPage.Stories[0].Title != "Harbor reopens" || techPage.Stories[0].Rank != 2 {
		t.Fatalf("desk section after revocation = %+v, want only surviving Harbor reopens", storyIDs(techPage))
	}
	desk.PredecessorEditionID, desk.EditionID = "a", "after-revoke"
	if err := f.svc.publishDesk(ctx, "paper-owner", "paper", desk); !errors.Is(err, errInvalidFrontEdition) {
		t.Fatal("private desk pin", err)
	}
	// Admission refusal: a new edition referencing the restricted version fails.
	next := a
	next.EditionID = "after-restrict"
	next.PredecessorEditionID = "a"
	if _, err := f.svc.PutFrontEdition(ctx, next); !errors.Is(err, errInvalidFrontEdition) {
		t.Fatalf("expected errInvalidFrontEdition for restricted policy, got %v", err)
	}
}

// A withdrawn route must close both admission and serving, and the generic
// object writer must never be able to rewrite a committed edition.
func TestFrontEditionRouteWithdrawalAndImmutability(t *testing.T) {
	f, a := editionFixture(t)
	ctx := t.Context()
	if _, err := f.svc.PutFrontEdition(ctx, a); err != nil {
		t.Fatal(err)
	}
	og := f.svc.ogStore()
	for _, id := range []string{"head", "a"} {
		obj, err := og.GetObject(ctx, frontEditionPrefix+id)
		if err != nil {
			t.Fatal(err)
		}
		if og.PutObject(ctx, obj) == nil || og.PutBatch(ctx, objectgraph.Batch{Objects: []objectgraph.Object{obj}}) == nil || og.DeleteObject(ctx, obj.CanonicalID) == nil {
			t.Fatal("unprotected edition object", id)
		}
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET metadata=jsonb_set(metadata::jsonb,'{state}','"withdrawn"')::text WHERE object_kind='choir.public_route' AND metadata::jsonb->>'route_path'=?`, a.Entries[0].RoutePath); err != nil {
		t.Fatal(err)
	}
	a.EditionID = "next"
	a.PredecessorEditionID = "a"
	if _, err := f.svc.PutFrontEdition(ctx, a); !errors.Is(err, errInvalidFrontEdition) {
		t.Fatal(err)
	}
	page, _ := frontPageJSON(t, f.svc)
	if len(page.Stories) != 2 || page.Stories[0].Title != "Harbor reopens" || page.Stories[0].Rank != 2 || page.Stories[1].Rank != 0 || page.Stories[1].Title == "Bridge closes" {
		t.Fatal(storyIDs(page))
	}
	raw, err := f.svc.listFrontStoriesInSection(ctx, 10, "", "", false)
	if err != nil || len(raw.Stories) != 3 {
		t.Fatal(raw, err)
	}
}

func TestFrontEditionSection(t *testing.T) {
	f, a := editionFixture(t)
	ctx := t.Context()
	put := f.svc.PutFrontEdition
	if _, err := put(ctx, a); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"head", "front", "opinion", "bad/path", "Tech", " world"} {
		bad := a
		bad.Section = slug
		bad.EditionID = "bad"
		if _, err := put(ctx, bad); !errors.Is(err, errInvalidFrontEdition) {
			t.Fatal(slug, err)
		}
	}
	b := a
	b.EditionID = "head:world"
	if _, err := put(ctx, b); !errors.Is(err, errInvalidFrontEdition) {
		t.Fatal(err)
	}
	b.Section = "world"
	b.EditionID = "world-1"
	b.PredecessorEditionID = "a"
	if _, err := put(ctx, b); !errors.Is(err, ErrFrontEditionConflict) {
		t.Fatal(err)
	}
	b.PredecessorEditionID = ""
	b.Entries[0].BeatSlug = "world"
	b.Entries[1].FoldedUnder = b.Entries[0].PublicationID
	if _, err := put(ctx, b); err != nil {
		t.Fatal(err)
	}
	list := f.svc.ListFrontStoriesInSection
	page, err := list(ctx, 1, "", "world")
	if err != nil || page.EditionID != "world-1" || len(page.Stories) != 1 || !page.Stories[0].IsLead || page.Stories[0].Rank != 1 || page.Stories[0].BeatSlug != "world" || page.NextCursor == "" {
		t.Fatal(page, err)
	}
	b.PredecessorEditionID = b.EditionID
	b.EditionID = "world-2"
	if _, err := put(ctx, b); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"", "business", "opinion"} {
		if _, err := list(ctx, 1, page.NextCursor, slug); !errors.Is(err, ErrInvalidFrontCursor) {
			t.Fatal(slug, err)
		}
	}
	next, err := list(ctx, 1, page.NextCursor, "world")
	if err != nil || next.EditionID != "world-1" || len(next.Stories) != 1 || next.Stories[0].FoldedUnder != b.Entries[0].PublicationID {
		t.Fatal(next, err)
	}
	for slug, id := range map[string]string{"": "a", "world": "world-2"} {
		p, err := list(ctx, 1, "", slug)
		if err != nil || p.EditionID != id {
			t.Fatal(slug, p, err)
		}
	}
}

// A committed beat must remain pageable before the next scores file arrives.
func TestFrontEditionBeforeSectionScores(t *testing.T) {
	f, e := editionFixture(t)
	e.Section = "science"
	ctx := t.Context()
	if _, err := f.svc.PutFrontEdition(ctx, e); err != nil {
		t.Fatal(err)
	}
	page, err := f.svc.ListFrontStoriesInSection(ctx, 1, "", e.Section)
	if err != nil || page.EditionID != e.EditionID || page.NextCursor == "" {
		t.Fatal(page, err)
	}
	next, err := f.svc.ListFrontStoriesInSection(ctx, 1, page.NextCursor, e.Section)
	if err != nil || len(next.Stories) != 1 || next.Stories[0].Rank != 2 {
		t.Fatal(next, err)
	}
}

func TestFrontEditionDiscoveryAndRender(t *testing.T) {
	f, e := editionFixture(t)
	ctx := t.Context()
	e.Section = "technology"
	if _, err := f.svc.PutFrontEdition(ctx, e); err != nil {
		t.Fatal(err)
	}
	page, err := f.svc.ListFrontStories(ctx, 60, "")
	if err != nil || len(page.Sections) != 1 || page.Sections[0].ID != e.Section {
		t.Fatal(page, err)
	}
	page.EditionID = "first"
	if ok, err := f.svc.RecordFrontRender(ctx, 60, "", "", page); !ok || err != nil {
		t.Fatal(ok, err)
	}
	rows := renderRows(t, f.svc)
	if len(rows) != 1 || rows[0].Decider != "front_edition" || rows[0].Shown[0].PublicationID != page.Stories[0].PublicationID || rows[0].Shown[0].Score != nil {
		t.Fatal(rows)
	}
	page.EditionID = "second"
	if ok, err := f.svc.RecordFrontRender(ctx, 60, "", "", page); !ok || err != nil {
		t.Fatal(ok, err)
	}
	f.svc.FlushFrontRenders()
}

// A small committed edition must still serve a full front page by backfilling
// recent unranked stories below the ranked prefix, while strictly excluding
// duplicates, revoked pins, and explicit omissions across cursor pages.
func TestFrontEditionBackfillPaginationAndOmissions(t *testing.T) {
	f, a := editionFixture(t)
	ctx := t.Context()
	// Fixture has 3 stories; edition a ranks 2 ([Bridge, Harbor]) and leaves
	// the 3rd story unranked.
	base, _ := frontPageJSON(t, f.svc)
	third := base.Stories[1]
	if third.PublicationID == a.Entries[0].PublicationID || third.PublicationID == a.Entries[1].PublicationID {
		t.Fatalf("expected 3rd unranked story, got %+v", storyIDs(base))
	}

	if _, err := f.svc.PutFrontEdition(ctx, a); err != nil {
		t.Fatal(err)
	}

	// Single page (limit=10) returns ranked 1..2 first, then unranked 3rd story.
	full, err := f.svc.ListFrontStories(ctx, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if full.EditionID != a.EditionID || len(full.Stories) != 3 || full.NextCursor != "" {
		t.Fatalf("unexpected full page: edition=%q len=%d next=%q", full.EditionID, len(full.Stories), full.NextCursor)
	}
	if full.Stories[0].Rank != 1 || !full.Stories[0].IsLead || full.Stories[1].Rank != 2 || full.Stories[1].IsLead || full.Stories[2].Rank != 0 || full.Stories[2].IsLead || full.Stories[2].PublicationID != third.PublicationID {
		t.Fatalf("unexpected order/ranks: %+v", full.Stories)
	}

	// Exact edition boundary (limit=2) returns ranked 1..2 + cursor pointing to
	// the chronological tail; page 2 returns only the unranked 3rd story, even
	// after a newer edition commits mid-scroll.
	p1, err := f.svc.ListFrontStories(ctx, 2, "")
	if err != nil || len(p1.Stories) != 2 || p1.NextCursor == "" {
		t.Fatalf("boundary page 1: %+v err=%v", p1, err)
	}
	b := a
	b.EditionID = "b-omit"
	b.PredecessorEditionID = a.EditionID
	b.Omissions = []types.FrontEditionOmission{{PublicationID: third.PublicationID, Reason: "duplicate coverage"}}
	if _, err := f.svc.PutFrontEdition(ctx, b); err != nil {
		t.Fatal(err)
	}
	// Cursor from edition a keeps edition a's view (3rd story still appears).
	p2, err := f.svc.ListFrontStories(ctx, 2, p1.NextCursor)
	if err != nil || p2.EditionID != a.EditionID || len(p2.Stories) != 1 || p2.Stories[0].PublicationID != third.PublicationID || p2.Stories[0].Rank != 0 || p2.NextCursor != "" {
		t.Fatalf("boundary page 2: %+v err=%v", p2, err)
	}
	// Fresh read against edition b omits the explicitly omitted 3rd story.
	omitted, err := f.svc.ListFrontStories(ctx, 10, "")
	if err != nil || omitted.EditionID != b.EditionID || len(omitted.Stories) != 2 || omitted.NextCursor != "" {
		t.Fatalf("omitted story leaked into tail: %+v err=%v", omitted, err)
	}

	// Section edition backfills scored stories in the same section only.
	path := filepath.Join(t.TempDir(), "scores.json")
	f.svc.SetFrontImportancePath(path)
	writeScores(t, path, fmt.Sprintf(`{"version":1,"scores":{%q:{"revision":1,"prominence":0.5,"section":"world","sections":["world"]}}}`, third.PublicationID))
	sec := a
	sec.Section = "world"
	sec.EditionID = "world-1"
	sec.PredecessorEditionID = ""
	sec.Entries[0].BeatSlug = "world"
	sec.Entries[1].BeatSlug = "world"
	if _, err := f.svc.PutFrontEdition(ctx, sec); err != nil {
		t.Fatal(err)
	}
	worldPage, err := f.svc.ListFrontStoriesInSection(ctx, 10, "", "world")
	if err != nil || worldPage.EditionID != "world-1" || len(worldPage.Stories) != 3 || worldPage.Stories[0].Rank != 1 || worldPage.Stories[1].Rank != 2 || worldPage.Stories[2].Rank != 0 || worldPage.Stories[2].PublicationID != third.PublicationID || worldPage.NextCursor != "" {
		t.Fatalf("section backfill failed: %+v err=%v", worldPage, err)
	}

	// Real mixed edition page records front_edition_backfill (not front_edition)
	// and explicitly distinguishes ranked count vs chronological tail count.
	mixed, err := f.svc.ListFrontStories(ctx, 60, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.PutFrontEdition(ctx, types.FrontEdition{
		SchemaVersion:        types.FrontEditionSchemaVersion,
		EditionID:            "c-mixed",
		PredecessorEditionID: b.EditionID,
		PublishedAt:          time.Now().UTC(),
		DecisionDigest:       "decision-c",
		FrontDocID:           "front",
		FrontRevisionID:      "rev-c",
		Entries:              a.Entries,
	}); err != nil {
		t.Fatal(err)
	}
	mixed, err = f.svc.ListFrontStories(ctx, 60, "")
	if err != nil || len(mixed.Stories) != 3 {
		t.Fatalf("expected 3 stories in mixed page, got %+v err=%v", mixed, err)
	}
	if ok, err := f.svc.RecordFrontRender(ctx, 60, "", "", mixed); !ok || err != nil {
		t.Fatalf("RecordFrontRender mixed: ok=%v err=%v", ok, err)
	}
	f.svc.FlushFrontRenders()
	rrows := renderRows(t, f.svc)
	if len(rrows) != 1 || rrows[0].Decider != "front_edition_backfill" || !bytes.Contains([]byte(rrows[0].Rule), []byte("2 ranked")) || !bytes.Contains([]byte(rrows[0].Rule), []byte("1 unranked")) {
		t.Fatalf("unexpected mixed render record: %+v", rrows)
	}
	// Pure edition (omitting 3rd story so tail is empty) still records front_edition.
	if _, err := f.svc.PutFrontEdition(ctx, types.FrontEdition{
		SchemaVersion:        types.FrontEditionSchemaVersion,
		EditionID:            "d-pure",
		PredecessorEditionID: "c-mixed",
		PublishedAt:          time.Now().UTC(),
		DecisionDigest:       "decision-d",
		FrontDocID:           "front",
		FrontRevisionID:      "rev-d",
		Entries:              a.Entries,
		Omissions:            []types.FrontEditionOmission{{PublicationID: third.PublicationID, Reason: "omitted"}},
	}); err != nil {
		t.Fatal(err)
	}
	pure, err := f.svc.ListFrontStories(ctx, 60, "")
	if err != nil || len(pure.Stories) != 2 {
		t.Fatalf("expected 2 stories in pure page, got %+v err=%v", pure, err)
	}
	if ok, err := f.svc.RecordFrontRender(ctx, 60, "", "", pure); !ok || err != nil {
		t.Fatalf("RecordFrontRender pure: ok=%v err=%v", ok, err)
	}
	f.svc.FlushFrontRenders()
	rrows = renderRows(t, f.svc)
	if len(rrows) != 2 || rrows[0].Decider != "front_edition" || rrows[1].Decider != "front_edition_backfill" {
		t.Fatalf("unexpected pure render record: %+v", rrows)
	}
}

func TestFrontEditionMalformedCursorsAndMultiPageTail(t *testing.T) {
	f := newFrontFixture(t)
	f.svc.SetAutopaperOwners([]string{"paper-owner"})
	ctx := t.Context()
	// Publish two extra stories so we have 5 total: 2 ranked + 3 unranked tail
	// (testing multi-page tail pagination and revoked-pin exclusion on page 2).
	t0 := time.Now().UTC().Truncate(time.Second)
	publishStoryRevision(t, f.svc, "doc-four", 1, "Fourth story", "Fourth dek.", nil)
	setPublicationUpdatedAt(t, f.store, "paper-owner", "doc-four", t0.Add(-10*time.Minute))
	publishStoryRevision(t, f.svc, "doc-five", 1, "Fifth story", "Fifth dek.", nil)
	setPublicationUpdatedAt(t, f.store, "paper-owner", "doc-five", t0.Add(-5*time.Minute))

	all, err := f.svc.ListFrontStories(ctx, 10, "")
	if err != nil || len(all.Stories) != 5 {
		t.Fatalf("want 5 stories, got %+v err=%v", all, err)
	}
	// Rank the oldest story (index 4) and 2nd-oldest (index 3) so 3 newer
	// stories form a multi-page chronological tail.
	ed := types.FrontEdition{
		SchemaVersion:   types.FrontEditionSchemaVersion,
		EditionID:       "ed-multi",
		PublishedAt:     time.Now().UTC(),
		DecisionDigest:  "digest-multi",
		FrontDocID:      "front",
		FrontRevisionID: "rev-multi",
		Entries: []types.FrontEditionEntry{
			{PublicationID: all.Stories[4].PublicationID, VersionNumber: 1, RevisionID: "doc-bridge-rev-1", RoutePath: all.Stories[4].Route.Bare, Rank: 1, IsLead: true, Prominence: 0.9},
			{PublicationID: all.Stories[3].PublicationID, VersionNumber: 1, RevisionID: "doc-canal-rev-1", RoutePath: all.Stories[3].Route.Bare, Rank: 2, Prominence: 0.7},
		},
	}
	if _, err := f.svc.PutFrontEdition(ctx, ed); err != nil {
		t.Fatal(err)
	}

	// Revoke entry 1 at read time; it must not appear on page 1 or page 2.
	revID, err := publicationVersionCanonicalID("paper-owner", publicationVersionID(ed.Entries[1].PublicationID, 1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec("UPDATE og_objects SET tombstone=TRUE WHERE canonical_id=?", revID); err != nil {
		t.Fatal(err)
	}

	// Walk with limit=2 across edition + multi-page tail: expect 4 unique stories
	// (entry 0 ranked, then 3 unranked tail stories across 2 pages), zero dupes,
	// and revoked entry 1 never appears.
	var seen []string
	seenMap := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		pages++
		p, err := f.svc.ListFrontStories(ctx, 2, cursor)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		for _, st := range p.Stories {
			if st.PublicationID == ed.Entries[1].PublicationID {
				t.Fatalf("revoked pin %s leaked on page %d", st.PublicationID, pages)
			}
			if seenMap[st.PublicationID] {
				t.Fatalf("duplicate story %s on page %d", st.PublicationID, pages)
			}
			seenMap[st.PublicationID] = true
			seen = append(seen, st.PublicationID)
		}
		if p.NextCursor == "" {
			break
		}
		// Cross-section tail cursor must be refused.
		if pages == 1 {
			if _, err := f.svc.ListFrontStoriesInSection(ctx, 2, p.NextCursor, "world"); !errors.Is(err, ErrInvalidFrontCursor) {
				t.Fatalf("expected ErrInvalidFrontCursor for cross-section tail cursor, got %v", err)
			}
		}
		cursor = p.NextCursor
		if pages > 5 {
			t.Fatal("pagination did not terminate")
		}
	}
	if len(seen) != 4 || seen[0] != ed.Entries[0].PublicationID || pages != 2 {
		t.Fatalf("unexpected traversal: pages=%d seen=%v", pages, seen)
	}

	// Malformed edition-interior and edition-tail cursors must all be refused.
	badCursors := []string{
		encodeFrontCursor(frontCursor{EditionID: "ed-multi", Offset: 0}),
		encodeFrontCursor(frontCursor{EditionID: "ed-multi", Offset: types.MaxFrontEditionEntries + 1}),
		encodeFrontCursor(frontCursor{EditionID: "ed-multi", Offset: len(ed.Entries) + 1}),
		encodeFrontCursor(frontCursor{EditionID: "ed-multi", Offset: 1, UpdatedAt: t0.Unix(), CanonicalID: "obj:x", Nanos: 1}),
		encodeFrontCursor(frontCursor{EditionID: "ed-multi", UpdatedAt: -1, CanonicalID: "obj:x", Nanos: 0}),
		encodeFrontCursor(frontCursor{EditionID: "ed-multi", UpdatedAt: t0.Unix(), CanonicalID: "obj:x", Nanos: 1e9}),
		encodeFrontCursor(frontCursor{EditionID: "ed-multi", UpdatedAt: t0.Unix(), CanonicalID: "", Nanos: 0}),
	}
	for i, c := range badCursors {
		if _, err := f.svc.ListFrontStories(ctx, 2, c); !errors.Is(err, ErrInvalidFrontCursor) {
			t.Fatalf("bad cursor %d accepted: err=%v", i, err)
		}
	}
}

// A committed section edition whose tail hits frontSectionScanMax must retain
// its continuation cursor so clients can reach older stories in that section.
func TestFrontEditionSectionTailScanCapContinues(t *testing.T) {
	f := newFrontFixture(t)
	f.svc.SetAutopaperOwners([]string{"paper-owner"})
	ctx := t.Context()
	t0 := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 4; i++ {
		docID := fmt.Sprintf("doc-extra-%d", i)
		publishStoryRevision(t, f.svc, docID, 1, fmt.Sprintf("Extra %d", i), "Dek.", nil)
		setPublicationUpdatedAt(t, f.store, "paper-owner", docID, t0.Add(-time.Duration(20-i)*time.Minute))
	}
	all, err := f.svc.ListFrontStories(ctx, 10, "")
	if err != nil || len(all.Stories) != 7 {
		t.Fatalf("want 7 stories, got %d err=%v", len(all.Stories), err)
	}
	// Newest story is ranked in section "world"; oldest story is also scored
	// into "world" beyond frontSectionScanMax=2.
	ranked := all.Stories[0]
	oldest := all.Stories[len(all.Stories)-1]
	path := filepath.Join(t.TempDir(), "scores.json")
	f.svc.SetFrontImportancePath(path)
	writeScores(t, path, fmt.Sprintf(`{"version":1,"scores":{%q:{"revision":1,"prominence":0.5,"section":"world","sections":["world"]}}}`, oldest.PublicationID))

	ed := types.FrontEdition{
		SchemaVersion:   types.FrontEditionSchemaVersion,
		EditionID:       "world-cap",
		Section:         "world",
		PublishedAt:     time.Now().UTC(),
		DecisionDigest:  "digest-cap",
		FrontDocID:      "beat-index:world",
		FrontRevisionID: "rev-cap",
		Entries: []types.FrontEditionEntry{
			{PublicationID: ranked.PublicationID, VersionNumber: 1, RevisionID: "doc-extra-3-rev-1", RoutePath: ranked.Route.Bare, Rank: 1, IsLead: true, Prominence: 0.9, BeatSlug: "world"},
		},
	}
	if _, err := f.svc.PutFrontEdition(ctx, ed); err != nil {
		t.Fatal(err)
	}

	oldBatch, oldMax := frontSectionBatchSize, frontSectionScanMax
	frontSectionBatchSize, frontSectionScanMax = 1, 2
	t.Cleanup(func() {
		frontSectionBatchSize, frontSectionScanMax = oldBatch, oldMax
	})

	// Test both limit=1 (exact edition boundary lookahead) and limit=5 (partial page).
	for _, lim := range []int{1, 5} {
		foundOldest := false
		cursor := ""
		for hops := 0; hops < 10; hops++ {
			p, err := f.svc.ListFrontStoriesInSection(ctx, lim, cursor, "world")
			if err != nil {
				t.Fatalf("lim=%d hop=%d: %v", lim, hops, err)
			}
			for _, st := range p.Stories {
				if st.PublicationID == oldest.PublicationID {
					foundOldest = true
				}
			}
			if p.NextCursor == "" {
				break
			}
			cursor = p.NextCursor
		}
		if !foundOldest {
			t.Fatalf("lim=%d: section edition tail stopped at frontSectionScanMax without reaching oldest section story", lim)
		}
	}
}

// Legacy fixtures only. Production has no edition object writer.
func (s *Service) PutFrontEdition(ctx context.Context, e types.FrontEdition) (*types.FrontEdition, error) {
	return s.putFrontEdition(ctx, "", e)
}

func (s *Service) putFrontEdition(ctx context.Context, owner string, e types.FrontEdition) (*types.FrontEdition, error) {
	e = types.NormalizeFrontEdition(e)
	if err := types.ValidateFrontEdition(e); err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalidFrontEdition, err)
	}
	body, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	tx, err := s.store.corpus().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// A row lock alone cannot serialize two attempts to create the first head.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?,0))`, frontEditionPrefix+frontHeadID(e.Section)); err != nil {
		return nil, err
	}
	var existing []byte
	var priorOwner string
	err = tx.QueryRowContext(ctx, `SELECT owner_id,body FROM og_objects WHERE canonical_id=? AND object_kind='choir.front_edition' AND NOT tombstone`, frontEditionPrefix+e.EditionID).Scan(&priorOwner, &existing)
	if err == nil {
		if (owner != "" && owner != priorOwner) || !bytes.Equal(existing, body) {
			return nil, ErrFrontEditionConflict
		}
		return &e, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	head, err := readFrontHeadForSection(ctx, tx, e.Section)
	if err != nil {
		return nil, err
	}
	if head != e.PredecessorEditionID {
		return nil, ErrFrontEditionConflict
	}
	if head != "" {
		var prior []byte
		err = tx.QueryRowContext(ctx, `SELECT body FROM og_objects WHERE canonical_id=? AND object_kind='choir.front_edition' AND NOT tombstone FOR SHARE`, frontEditionPrefix+head).Scan(&prior)
		if err != nil {
			return nil, err
		}
		var predecessor types.FrontEdition
		if json.Unmarshal(prior, &predecessor) != nil || predecessor.EditionID != head || predecessor.Section != e.Section || types.ValidateFrontEdition(predecessor) != nil {
			return nil, ErrFrontEditionConflict
		}
	}
	if owner == "" {
		// Direct service callers have no guest envelope. Resolve the publisher
		// once, then require all pins to belong to that same Paper.
		rows, err := tx.QueryContext(ctx, `SELECT owner_id, metadata FROM og_objects WHERE object_kind='choir.publication' AND NOT tombstone AND position(? in metadata) > 0`, e.Entries[0].PublicationID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var rowOwner, rawMeta string
			if err := rows.Scan(&rowOwner, &rawMeta); err != nil {
				rows.Close()
				return nil, err
			}
			var pm struct {
				PublicationID string `json:"publication_id"`
			}
			if json.Unmarshal([]byte(rawMeta), &pm) == nil && pm.PublicationID == e.Entries[0].PublicationID {
				owner = rowOwner
				break
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
		if owner == "" {
			return nil, errInvalidFrontEdition
		}
	}
	for _, r := range e.Entries {
		pin, err := s.frontPin(ctx, tx, owner, r)
		if err != nil {
			return nil, err
		}
		if pin == nil {
			return nil, fmt.Errorf("%w: rank %d is not a public story version", errInvalidFrontEdition, r.Rank)
		}
	}
	og := s.ogStore()
	if err = og.insertFrontObject(ctx, tx, owner, e.EditionID, body); err != nil {
		return nil, err
	}
	if err = og.insertFrontObject(ctx, tx, owner, frontHeadID(e.Section), mustJSONRaw(frontHead{e.EditionID})); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &e, nil
}

// insertFrontObject keeps the bounded edition and its pointer inline so their
// visibility and lifetime are entirely transactional. Only the pointer can move.
func (o *ObjectGraphStore) insertFrontObject(ctx context.Context, tx *sql.Tx, owner, id string, body []byte) error {
	obj := objectgraph.Object{CanonicalID: frontEditionPrefix + id, ObjectKind: "choir.front_edition", OwnerID: owner, Body: body, Metadata: json.RawMessage("{}")}
	if err := objectgraph.CheckWriteAs(corpusdWriter(ctx), []objectgraph.Object{obj}, nil); err != nil {
		return err
	}
	query := `INSERT INTO og_objects (canonical_id,object_kind,owner_id,content_hash,body,body_size,metadata,created_at,updated_at)
 VALUES (?,?,?,?,?,?,'{}',now(),now())`
	if id == "head" || strings.HasPrefix(id, "head:") {
		query += ` ON CONFLICT (canonical_id) DO UPDATE SET owner_id=excluded.owner_id,content_hash=excluded.content_hash,body=excluded.body,body_size=excluded.body_size,tombstone=FALSE,updated_at=excluded.updated_at`
	}
	_, err := tx.ExecContext(ctx, query, obj.CanonicalID, string(obj.ObjectKind), owner, objectgraph.ContentHash(obj.ObjectKind, body, obj.Metadata), body, len(body))
	return err
}

// Failure list: fresh niche updates bury major stories, promos lead, or
// promoting an older row skips newer stories or repeats it on the next page.
func TestFrontEditionProminenceTail(t *testing.T) {
	f, e := editionFixture(t)
	e.Entries = e.Entries[:1]
	now := time.Now().UTC()
	publishStoryRevision(t, f.svc, "promo", 1, "Promo", "Offer.", nil)
	publishStoryRevision(t, f.svc, "unscored", 1, "Unscored", "Update.", nil)
	for doc, age := range map[string]time.Duration{"promo": time.Second, "unscored": 30 * time.Second, "doc-harbor": time.Minute, "doc-canal": 2 * time.Hour} {
		setPublicationUpdatedAt(t, f.store, "paper-owner", doc, now.Add(-age))
	}
	if _, err := f.svc.PutFrontEdition(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "scores.json")
	f.svc.SetFrontImportancePath(path)
	id := func(doc string) string { return types.StoryPublicationID("paper-owner", doc) }
	writeScores(t, path, fmt.Sprintf(`{"version":1,"scores":{%q:{"revision":1,"prominence":0.75},%q:{"revision":3,"prominence":0.15},%q:{"revision":1,"prominence":1,"promo":true}}}`, id("doc-canal"), id("doc-harbor"), id("promo")))
	full, err := f.svc.ListFrontStories(t.Context(), 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(storyIDs(full)); got != "[Bridge closes Canal dredged Harbor reopens Unscored Promo]" || full.NextCursor != "" {
		t.Errorf("full page %s cursor %q", got, full.NextCursor)
	}
	first, err := f.svc.ListFrontStories(t.Context(), 2, "")
	if err != nil || len(first.Stories) != 2 || first.Stories[0].Rank != 1 || first.Stories[1].PublicationID != id("doc-canal") || first.NextCursor == "" {
		t.Fatal(first, err)
	}
	f.svc.SetFrontImportancePath("")
	seen := map[string]bool{}
	for page := first; ; {
		for _, row := range page.Stories {
			if seen[row.PublicationID] {
				t.Fatal("repeated", row.Title)
			}
			seen[row.PublicationID] = true
		}
		if page.NextCursor == "" {
			break
		}
		page, err = f.svc.ListFrontStories(t.Context(), 2, page.NextCursor)
		if err != nil || len(page.Stories) == 0 {
			t.Fatal(page, err)
		}
	}
	if len(seen) != 5 {
		t.Fatal(seen)
	}
}
