package platform

// Failure list: two first writers win, a stale retry moves the head, an ID
// changes meaning, a missing or revoked pin commits, chronological stories
// leak into the edition, a later version or score replaces a pin, a cursor
// follows the new head, or a non-Paper guest writes the global edition.
import (
	"bytes"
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
	if err != nil || len(page.Stories) != 1 || page.Stories[0].LatestRevision != 1 || page.Stories[0].Dek != "The harbor may reopen." || page.NextCursor != "" {
		t.Fatal(page, err)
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
	if len(page.Stories) != 1 || page.Stories[0].Title != "Harbor reopens" {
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
	// Read-time revocation: restricted story disappears from committed edition.
	page, _ := frontPageJSON(t, f.svc)
	if len(page.Stories) != 1 || page.Stories[0].Title != "Harbor reopens" {
		t.Fatalf("restricted policy leaked story: %+v", storyIDs(page))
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
	if len(page.Stories) != 1 || page.Stories[0].Title != "Harbor reopens" {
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
	e.Section = "space-flight"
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

// Failure list for frontPin index-plan regression:
//   FP1  Joining og_edges.from_id = og_objects.canonical_id crosses Postgres's
//        default vs COLLATE "C" boundary, causing three full Seq Scans on
//        og_edges per committed edition story (1.8s/story on Node B). Binding
//        pubID/versionID directly must plan zero Seq Scans on og_edges and use
//        idx_og_edges_from while returning the exact same pinned story.
func TestFrontPinUsesEdgeIndexWithoutCollationSeqScan(t *testing.T) {
	f, a := editionFixture(t)
	ctx := t.Context()
	entry := a.Entries[0]
	if _, err := f.svc.store.corpus().ExecContext(ctx, `INSERT INTO og_edges (edge_id, from_id, to_id, kind, metadata, created_at)
		SELECT 'front-pin-filler-' || g, 'filler-from-' || g, 'filler-to-' || g,
			CASE WHEN g % 2 = 0 THEN 'has_version' ELSE 'has_manifest' END, '{}', now()
		FROM generate_series(1, 20000) g`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.store.corpus().ExecContext(ctx, `ANALYZE og_edges; ANALYZE og_objects`); err != nil {
		t.Fatal(err)
	}
	pubID, err := publicationCanonicalFor("paper-owner", entry.PublicationID)
	if err != nil {
		t.Fatal(err)
	}
	versionID, err := publicationVersionCanonicalID("paper-owner", publicationVersionID(entry.PublicationID, entry.VersionNumber))
	if err != nil {
		t.Fatal(err)
	}
	routeID, err := objectgraph.BuildCanonicalID("choir.public_route", "paper-owner", objectgraph.StableSuffixFromKey(entry.RoutePath))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := f.svc.store.corpus().QueryContext(ctx, "EXPLAIN "+frontPinSQL,
		pubID, routeID, pubID, entry.RoutePath, pubID, versionID, versionID, versionID, pubID, fmt.Sprint(entry.VersionNumber))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line)
		plan.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	got := plan.String()
	if strings.Contains(got, "Seq Scan on og_edges") {
		t.Fatalf("frontPin planned Seq Scan on og_edges (collation mismatch):\n%s", got)
	}
	if !strings.Contains(got, "idx_og_edges_from") {
		t.Fatalf("frontPin did not use idx_og_edges_from:\n%s", got)
	}
	pin, err := f.svc.frontPin(ctx, nil, "paper-owner", entry)
	if err != nil || pin == nil || pin.count != 1 {
		t.Fatalf("frontPin returned pin=%v err=%v, want non-nil count=1", pin, err)
	}
}
