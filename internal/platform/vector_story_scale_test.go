package platform

// Failure list for the story half of the vector search and the worker's story
// gap and sweep, written before the code (2026-12-25, from the paper's store):
//
//	V1  The eligibility predicate is a filter of the ordered read, the planner
//	    expects one eligible passage, reads the table whole, and every story
//	    search passes its deadline with no story. The ordered read must be of
//	    vectors alone, under its LIMIT, with the predicate probed per row.
//	V2  The nearest passages are of withdrawn stories: the search must widen
//	    until it has its limit, never return a closed one, never come back
//	    short while an eligible passage exists.
//	V3  The gap read differs from the full walk: a story, a new version, a
//	    minor version that leaves updated_at alone, or a restored story is
//	    missed, or a withdrawn one is named.
//	V4  A malformed publication that holds no vectors stops the sweep or a
//	    search.
//	V5  A pass with no capture gap still scans every capture for one.
//	V6  The count that chooses exact or index reads every row of a large table.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
)

// eligibleStoryVersions is the full walk: every version of every published
// story, newest publication first. The worker does not run it; the tests hold
// storyVersionGap to it.
func (s *Service) eligibleStoryVersions(ctx context.Context) ([]storyVersionRef, error) {
	return s.eligibleStoryVersionsBy(ctx, 200)
}

func (s *Service) eligibleStoryVersionsBy(ctx context.Context, batch int) ([]storyVersionRef, error) {
	var pubs []frontPublicationRow
	seen := map[string]bool{}
	var after *frontCursor
	for {
		rows, err := s.frontPublicationBatch(ctx, after, batch)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if !seen[row.CanonicalID] {
				seen[row.CanonicalID] = true
				pubs = append(pubs, row)
			}
		}
		if len(rows) < batch {
			return s.storyVersionsOf(ctx, pubs)
		}
		after = frontCursorAt(rows[len(rows)-1])
	}
}

func (f *vecFixture) setState(t *testing.T, doc, state string) {
	t.Helper()
	ident, _ := publicationIdentityFor("paper-owner", doc)
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET metadata = jsonb_set(metadata::jsonb, '{state}', to_jsonb(?::text))::text WHERE canonical_id = ?`, state, ident.CanonicalID); err != nil {
		t.Fatal(err)
	}
}

func TestStorySearchReadsTheNearestByDistanceAloneThenAsksThePredicate(t *testing.T) { // V1
	f := newVecFixture(t)
	if err := f.store.ensureVectorTables(context.Background()); err != nil {
		t.Fatal(err)
	}
	none := func(a []any) (string, []any) { return "", a }
	q, args := vectorStoryQuery(vecLiteral(make([]float32, 256)), none, 60)
	plan := explainPlan(t, f.store.corpus(), q, args...)
	limit, probe := strings.Index(plan, "Limit"), strings.Index(plan, "SubPlan")
	if limit < 0 || probe < limit || strings.Contains(plan[:probe], "og_") {
		t.Fatalf("the predicate is not a probe of the rows the LIMIT gave:\n%s", plan)
	}
}

func TestStorySearchWidensPastWithdrawnStories(t *testing.T) { // V2
	f := newVecFixture(t)
	for i := 0; i < 12; i++ {
		f.story(t, fmt.Sprintf("near-%d", i), 1, "Harbor", storyText("harbor"), time.Time{})
	}
	f.story(t, "far-a", 1, "Zeta", storyText("zeta"), time.Time{})
	f.pass(t)
	for i := 0; i < 12; i++ {
		f.setState(t, fmt.Sprintf("near-%d", i), "withdrawn")
	}
	far, _ := publicationIdentityFor("paper-owner", "far-a")
	for _, exact := range []int{0, 100000} {
		old := vectorExactMaxRows
		vectorExactMaxRows = exact
		res, err := f.store.SearchVectors(context.Background(), VectorSearchRequest{Query: "Harbor harbor0 reports the harbor ledger entry", StoryLimit: 3})
		vectorExactMaxRows = old
		if err != nil || res.Partial != "" || len(res.Stories) != 3 {
			t.Fatalf("exact=%d: %+v %v, want the 3 nearest open passages past 48 withdrawn ones", exact, res, err)
		}
		for i, h := range res.Stories {
			if h.PublicationID != far.CanonicalID {
				t.Fatalf("a withdrawn story was returned: %+v", h)
			}
			if i > 0 && h.Score > res.Stories[i-1].Score {
				t.Fatalf("out of order: %+v", res.Stories)
			}
		}
	}
}

func TestStoryGapNamesWhatTheFullWalkWould(t *testing.T) { // V3
	f := newVecFixture(t)
	ctx := context.Background()
	for i := 0; i < 6; i++ {
		f.story(t, fmt.Sprintf("doc-%d", i), 1, fmt.Sprintf("Story %d", i), storyText(fmt.Sprintf("t%d", i)), time.Now().UTC().Add(-time.Duration(i+1)*time.Hour))
	}
	f.vecPublish(t, "private", "Private", json.RawMessage(`{"visibility":"private"}`))
	check := func(step string, wantN int) {
		t.Helper()
		all, err := f.svc.eligibleStoryVersions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ok, err := f.store.sqlEligibleStoryVersions(ctx, all)
		if err != nil {
			t.Fatal(err)
		}
		var want []storyVersionRef
		for _, ref := range all {
			var n int
			if err := f.store.corpus().QueryRow(`SELECT COUNT(*) FROM vec_story_passages WHERE version_id = ?`, ref.VersionID).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n == 0 && ok[ref.VersionID] {
				want = append(want, ref)
			}
		}
		got, err := f.svc.storyVersionGap(ctx, embedder.ModelHash)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != wantN || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("%s: gap %v, full walk %v, want %d", step, got, want, wantN)
		}
	}
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatal(err)
	}
	check("nothing embedded", 6)
	f.pass(t)
	check("all embedded", 0)
	// A version that leaves updated_at alone, as a minor update does.
	old := time.Now().UTC().Add(-90 * 24 * time.Hour)
	f.story(t, "doc-3", 2, "Story 3", storyText("t3 again"), old)
	check("a version under an old updated_at", 1)
	// A story withdrawn before it was embedded is not named; restored, it is.
	f.setState(t, "doc-3", "withdrawn")
	check("withdrawn", 0)
	f.setState(t, "doc-3", "published")
	check("restored", 1)
	if res := f.pass(t); res.StoryVersions != 1 {
		t.Fatalf("the pass embedded %+v, want the one version", res)
	}
	check("after the pass", 0)
	// Edges: a second edge of a revision, a tombstoned one, and a merged story.
	db := f.store.corpus()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	id := func(doc string) string {
		ident, _ := publicationIdentityFor("paper-owner", doc)
		return ident.CanonicalID
	}
	f.story(t, "doc-1", 2, "Story 1", storyText("t1 again"), time.Time{})
	f.story(t, "doc-2", 2, "Story 2", storyText("t2 again"), time.Time{})
	check("two new versions", 2)
	exec(`INSERT INTO og_edges (edge_id, from_id, to_id, kind, metadata, created_at, tombstone)
		SELECT 'dup-'||edge_id, from_id, 'obj:choir.publication_version:other', kind, metadata, created_at + interval '1 hour', FALSE FROM og_edges WHERE kind = 'has_version' AND from_id = ?`, id("doc-1"))
	check("a second edge of each revision", 2)
	exec(`UPDATE og_edges SET tombstone = TRUE WHERE kind = 'has_version' AND from_id = ? AND to_id IN (SELECT canonical_id FROM og_objects WHERE object_kind = 'choir.publication_version')`, id("doc-2"))
	check("tombstoned edges", 1)
	f.setState(t, "doc-1", "merged")
	check("a merged story", 0)
	exec(`UPDATE vec_story_passages SET model = 'an older model' WHERE story_id = ?`, id("doc-4"))
	got, err := f.svc.storyVersionGap(ctx, embedder.ModelHash)
	if err != nil || len(got) != 1 || got[0].StoryID != id("doc-4") {
		t.Fatalf("another model's vectors: gap %v (%v), want doc-4's one version", got, err)
	}
}

func TestRelatedStoriesAreFoundPastACrowdOfWithdrawnOnes(t *testing.T) { // V2
	f := newVecFixture(t)
	f.story(t, "self", 1, "Harbor", storyText("harbor"), time.Time{})
	for i := 0; i < 12; i++ {
		f.story(t, fmt.Sprintf("near-%d", i), 1, "Harbor", storyText("harbor"), time.Time{})
	}
	f.story(t, "open", 1, "Zeta", storyText("zeta"), time.Time{})
	f.pass(t)
	for i := 0; i < 12; i++ {
		f.setState(t, fmt.Sprintf("near-%d", i), "withdrawn")
	}
	self, _ := publicationIdentityFor("paper-owner", "self")
	open, _ := publicationIdentityFor("paper-owner", "open")
	vs, err := publishedVersions(context.Background(), f.og, self.CanonicalID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.store.storiesNearVersion(context.Background(), vs[0].CanonicalID, 2)
	if err != nil || len(got) != 1 || got[0].PublicationID != open.CanonicalID {
		t.Fatalf("near stories %+v (%v), want the one open story", got, err)
	}
}

func TestStorySweepIsNotStoppedByAMalformedPublicationWithoutVectors(t *testing.T) { // V4
	f := newVecFixture(t)
	f.story(t, "doc-a", 1, "Harbor", storyText("harbor"), time.Time{})
	f.story(t, "doc-b", 1, "Bridge", storyText("bridge"), time.Time{})
	f.pass(t)
	if _, err := f.store.corpus().Exec(`INSERT INTO og_objects (canonical_id, object_kind, owner_id, content_hash, metadata, created_at, updated_at)
		VALUES ('obj:choir.publication:x:broken', 'choir.publication', 'x', 'h', '{not json', now(), now())`); err != nil {
		t.Fatal(err)
	}
	f.setState(t, "doc-a", "withdrawn")
	if res, err := f.store.SearchVectors(context.Background(), VectorSearchRequest{Query: "Bridge bridge0", StoryLimit: 4}); err != nil || res.Partial != "" || len(res.Stories) != 4 {
		t.Fatalf("search beside a malformed publication: %+v %v", res, err)
	}
	n, err := f.store.sweepVectors(context.Background(), true)
	if err != nil || n != 4 || f.count(t, "vec_story_passages") != 4 {
		t.Fatalf("sweep removed %d (%v), %d rows left; want the withdrawn story's 4 gone and the other's 4 kept", n, err, f.count(t, "vec_story_passages"))
	}
}

func TestAPassWithNoCaptureGapReadsNoGapPage(t *testing.T) { // V5
	f := newVecFixture(t)
	f.capture(t, "o1", "c1", "k", "Page", "text", time.Now().UTC().Add(-time.Hour), false)
	f.pass(t)
	stmts := 0
	old := captureGapBatchHook
	captureGapBatchHook = func() { stmts++ }
	f.pass(t)
	captureGapBatchHook = old
	if stmts != 0 {
		t.Fatalf("%d gap pages read with no gap", stmts)
	}
}

func TestTheCountThatChoosesTheReadStopsAtItsThreshold(t *testing.T) { // V6
	f := newVecFixture(t)
	f.captures(t, "o1", "c1", "x", 30, time.Now().UTC().Add(-100*time.Hour), func(i int) string { return fmt.Sprintf("alpha text number%d", i) }, time.Minute)
	f.pass(t)
	old := vectorExactMaxRows
	vectorExactMaxRows = 5
	t.Cleanup(func() { vectorExactMaxRows = old })
	var n int
	if err := f.store.corpus().QueryRow(boundedCountSQL(`vec_captures v WHERE v.embedding IS NOT NULL`)).Scan(&n); err != nil || n != 6 {
		t.Fatalf("counted %d (%v), want 6: one past the threshold", n, err)
	}
}

// A vector read that ran out of its own time makes the related walk partial, so
// the answer is not cached without what it missed.
func TestARelatedWalkWhoseVectorsRanOutOfTimeIsPartial(t *testing.T) { // V7
	f := newVecFixture(t)
	f.story(t, "self", 1, "Harbor", storyText("harbor"), time.Time{})
	f.story(t, "near", 1, "Harbor", storyText("harbor"), time.Time{})
	f.pass(t)
	self, _ := publicationIdentityFor("paper-owner", "self")
	vs, err := publishedVersions(context.Background(), f.og, self.CanonicalID)
	if err != nil {
		t.Fatal(err)
	}
	tune := defaultRelatedTuning()
	walk := func() (int, bool) {
		cands, partial, err := f.svc.relatedCandidates(context.Background(), f.og, FrontStory{PublicationID: self.CanonicalID}, self.CanonicalID, vs[0].CanonicalID, nil, tune, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return len(cands), partial
	}
	if n, partial := walk(); n != 1 || partial {
		t.Fatalf("in time: %d candidates, partial %v", n, partial)
	}
	old := vectorSearchTimeout
	vectorSearchTimeout = time.Nanosecond
	defer func() { vectorSearchTimeout = old }()
	if n, partial := walk(); n != 0 || !partial {
		t.Fatalf("out of time: %d candidates, partial %v; want none and partial", n, partial)
	}
}
