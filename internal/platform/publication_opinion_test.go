package platform

// Ways Opinion publishing can fail (docs/problems/oped-not-connected-2026-10-20.md):
//
//  F1. An op-ed is counted as an Autopaper story: listed on the news front,
//      or taken by the related-stories walk.
//  F3. One user floods Opinion.
//  F4. Opinion is listed or publishable with the kill switch off.
//  F5. Research's search returns an opinion piece with the switch off.
//  F9. An opinion piece has no author label, or one that is an email.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newOpinionService(t *testing.T) (*Service, *Store) {
	t.Helper()
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	return svc, store
}

func publishOpinion(svc *Service, owner, label, doc string, n int, title, content string) (*PublishTextureResponse, error) {
	return svc.PublishTexture(context.Background(), PublishTextureRequest{
		OwnerID:          owner,
		SourceDocID:      doc,
		SourceRevisionID: fmt.Sprintf("%s-rev-%d", doc, n),
		RevisionNumber:   n,
		Title:            title,
		Content:          content,
		RequestedBy:      owner,
		PublishMode:      PublishModeOpinion,
		AuthorLabel:      label,
		AccessPolicy:     []byte(`{"visibility":"public","route":"public"}`),
	})
}

func opinionRows(t *testing.T, svc *Service) []FrontStory {
	t.Helper()
	page, err := svc.ListFrontStoriesInSection(context.Background(), 0, "", FrontSectionOpinion)
	if err != nil {
		t.Fatalf("opinion bucket: %v", err)
	}
	return page.Stories
}

func TestOpinionPublishesAndIsListedWithNoSwitch(t *testing.T) {
	svc, _ := newOpinionService(t)
	if _, err := publishOpinion(svc, "writer-1", "writer-aa11bb", "doc-op", 1, "My view", "A view on harbors."); err != nil {
		t.Fatalf("opinion publish: %v", err)
	}
	if rows := opinionRows(t, svc); len(rows) != 1 {
		t.Fatalf("opinion bucket = %d rows, want 1", len(rows))
	}
	res, err := svc.SearchPublishedPieces(context.Background(), "harbors", 10)
	if err != nil || len(res.Pieces) != 1 || res.Pieces[0].Kind != "opinion" {
		t.Fatalf("research search: %v %+v", err, res)
	}
}

func TestOpinionPublicationIsNotAnAutopaperStory(t *testing.T) {
	f := newFrontFixture(t)
	// An allowlist that does not name the writer: the Opinion bucket does not
	// depend on CORPUSD_AUTOPAPER_OWNERS.
	f.svc.SetAutopaperOwners([]string{"paper-owner"})
	if _, err := publishOpinion(f.svc, "writer-1", "writer-aa11bb", "doc-op", 1, "My view on the harbor", "I think the harbor matters."); err != nil {
		t.Fatal(err)
	}
	if f.svc.isAutopaperStory(frontPublicationMeta{PublishMode: PublishModeOpinion, OwnerID: "paper-owner"}) {
		t.Fatalf("an opinion publication of the paper's own owner is an Autopaper story")
	}
	// The news front (default and every section) never lists it.
	if titles := frontTitles(t, f.svc); hasTitle(titles, "My view on the harbor") {
		t.Fatalf("opinion piece on the news front: %v", titles)
	}
	rows := opinionRows(t, f.svc)
	if len(rows) != 1 || rows[0].Title != "My view on the harbor" || rows[0].Kind != "opinion" || rows[0].Author != "writer-aa11bb" {
		t.Fatalf("opinion bucket = %+v", rows)
	}
	if rows[0].SourceCount != nil && *rows[0].SourceCount < 0 {
		t.Fatalf("bad source count")
	}
	// Stories in the news front are marked as stories.
	page, err := f.svc.ListFrontStories(context.Background(), 0, "")
	if err != nil || len(page.Stories) == 0 || page.Stories[0].Kind != "" {
		t.Fatalf("a news story must carry no opinion kind: %v %+v", err, page)
	}
	// Research tells the two kinds apart.
	res, err := f.svc.SearchPublishedPieces(context.Background(), "harbor", 10)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, p := range res.Pieces {
		kinds[p.Title] = p.Kind
	}
	if kinds["My view on the harbor"] != "opinion" || kinds["Harbor reopens"] != "story" {
		t.Fatalf("kinds = %v", kinds)
	}
	// A later version in another mode does not turn the piece into a story.
	publishAs(t, f.svc, "writer-1", PublishModeAuto, "doc-op", 2, "My view on the harbor", "Revised.", nil)
	if titles := frontTitles(t, f.svc); hasTitle(titles, "My view on the harbor") {
		t.Fatalf("opinion piece became a story through an auto-mode version: %v", titles)
	}
}

// TestOpinionDailyLimitIsAConstant: the limit is a code constant, not a setting.
func TestOpinionDailyLimitIsAConstant(t *testing.T) {
	if OpinionDailyLimit != 5 {
		t.Fatalf("OpinionDailyLimit = %d, want 5", OpinionDailyLimit)
	}
}

func TestOpinionDailyLimit(t *testing.T) {
	svc, store := newOpinionService(t)
	for i := 1; i <= OpinionDailyLimit; i++ {
		if _, err := publishOpinion(svc, "writer-1", "writer-aa11bb", fmt.Sprintf("doc-%d", i), 1, fmt.Sprintf("Piece %d", i), "Words."); err != nil {
			t.Fatalf("piece %d: %v", i, err)
		}
	}
	if _, err := publishOpinion(svc, "writer-1", "writer-aa11bb", "doc-over", 1, "Piece over", "Words."); !errors.Is(err, ErrOpinionDailyLimit) {
		t.Fatalf("piece past the limit in a day = %v, want ErrOpinionDailyLimit", err)
	}
	// A new version of an existing piece is not a new listing row.
	if _, err := publishOpinion(svc, "writer-1", "writer-aa11bb", "doc-1", 2, "Piece 1", "Words revised."); err != nil {
		t.Fatalf("new version of an existing piece: %v", err)
	}
	// Another writer has their own count.
	if _, err := publishOpinion(svc, "writer-2", "writer-cc22dd", "doc-1", 1, "Other piece", "Words."); err != nil {
		t.Fatalf("another writer: %v", err)
	}
	// Auto and owner publications do not count against the limit.
	publishAs(t, svc, "writer-1", PublishModeOwner, "doc-hand", 1, "By hand", "Words.", nil)
	// A day later the count has reset: age the pieces past 24 hours.
	old := time.Now().UTC().Add(-25 * time.Hour)
	if _, err := store.corpus().Exec(`UPDATE og_objects SET created_at = ? WHERE object_kind = 'choir.publication' AND owner_id = ?`, old, "writer-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := publishOpinion(svc, "writer-1", "writer-aa11bb", "doc-5", 1, "Piece 5", "Words."); err != nil {
		t.Fatalf("a day later: %v", err)
	}
}

func TestOpinionAuthorLabel(t *testing.T) {
	svc, _ := newOpinionService(t)
	for _, label := range []string{"", "  ", "me@example.com", "writer@", "<script>", "a-label-that-is-far-too-long-to-be-a-short-handle-at-all"} {
		if _, err := publishOpinion(svc, "writer-1", label, "doc-x", 1, "Piece", "Words."); !errors.Is(err, ErrInvalidAuthorLabel) {
			t.Fatalf("label %q = %v, want ErrInvalidAuthorLabel", label, err)
		}
	}
	if _, err := publishOpinion(svc, "writer-1", "writer-aa11bb", "doc-x", 1, "Piece", "Words."); err != nil {
		t.Fatal(err)
	}
	// The label is fixed by the first version.
	if _, err := publishOpinion(svc, "writer-1", "writer-zz99zz", "doc-x", 2, "Piece", "Words, revised."); err != nil {
		t.Fatal(err)
	}
	rows := opinionRows(t, svc)
	if len(rows) != 1 || rows[0].Author != "writer-aa11bb" || rows[0].VersionCount != 2 {
		t.Fatalf("opinion rows = %+v, want one piece by writer-aa11bb with 2 versions", rows)
	}
	// A story or hand-published Texture carries no author label.
	publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-story", 1, "A story", "Words.", nil)
	for _, row := range func() []FrontStory { p, _ := svc.ListFrontStories(context.Background(), 0, ""); return p.Stories }() {
		if row.Author != "" {
			t.Fatalf("a news story carries an author: %+v", row)
		}
	}
}

func TestOpinionModeIsOneOfTheKnownModes(t *testing.T) {
	svc, _ := newOpinionService(t)
	if _, err := svc.PublishTexture(context.Background(), PublishTextureRequest{OwnerID: "w", SourceDocID: "d", SourceRevisionID: "d-1",
		RevisionNumber: 1, Title: "T", Content: "x", PublishMode: "editorial"}); err == nil {
		t.Fatalf("an unknown publish mode was accepted")
	}
}

// A Texture first published as a plain link keeps that mode for good, so an
// opinion publish of it is refused rather than silently left unlisted.
func TestOpinionPublishOfAPlainPublicationIsRefused(t *testing.T) {
	svc, _ := newOpinionService(t)
	publishAs(t, svc, "writer-1", PublishModeOwner, "doc-plain", 1, "Plain", "Words.", nil)
	if _, err := publishOpinion(svc, "writer-1", "writer-aa11bb", "doc-plain", 2, "Plain", "Words, again."); !errors.Is(err, ErrOpinionModeConflict) {
		t.Fatalf("opinion publish of a plain publication = %v, want ErrOpinionModeConflict", err)
	}
	if rows := opinionRows(t, svc); len(rows) != 0 {
		t.Fatalf("a plain publication was listed as opinion: %+v", rows)
	}
}

// The story page labels a piece from the server's record, never from the
// link: an opinion piece resolves as kind "opinion" with its byline, an
// Autopaper story as kind "story" (so the reader shows the AI disclosure at
// /pub/texture/<slug> as it did at the retired /autopaper/<slug>, and a
// crafted link cannot hide it), and a hand-published Texture as neither.
func TestResolvedPublicationNamesOpinionKindAndAuthor(t *testing.T) {
	f := newFrontFixture(t)
	op, err := publishOpinion(f.svc, "writer-1", "writer-aa11bb", "doc-op", 1, "My view", "I think so.")
	if err != nil {
		t.Fatal(err)
	}
	for _, nav := range []bool{false, true} {
		var bundle *PublicationBundle
		if nav {
			bundle, err = f.svc.GetPublicationNavByRoute(context.Background(), op.RoutePath)
		} else {
			bundle, err = f.svc.GetPublicationBundleByRoute(context.Background(), op.RoutePath)
		}
		if err != nil || bundle.Publication.Kind != "opinion" || bundle.Publication.AuthorLabel != "writer-aa11bb" {
			t.Fatalf("opinion bundle (nav=%v) = %+v, %v", nav, bundle.Publication, err)
		}
	}
	story, err := f.svc.GetPublicationBundleByRoute(context.Background(), f.routes["doc-harbor"])
	if err != nil || story.Publication.Kind != "story" || story.Publication.AuthorLabel != "" {
		t.Fatalf("story bundle publication = %+v, %v", story.Publication, err)
	}
	plain := publishAs(t, f.svc, "writer-2", PublishModeOwner, "doc-hand", 1, "By hand", "My own words.", nil)
	hand, err := f.svc.GetPublicationBundleByRoute(context.Background(), plain.RoutePath)
	if err != nil || hand.Publication.Kind != "" || hand.Publication.AuthorLabel != "" {
		t.Fatalf("hand-published bundle publication = %+v, %v (a person's own Texture is not AI-written)", hand.Publication, err)
	}
}

// An empty Opinion section must not walk the rest of the paper: with many
// non-opinion publications and no opinion pieces it runs one SQL query and
// returns an empty page with no cursor.
func TestOpinionFrontSectionEmptyWithManyStoriesIsOneQuery(t *testing.T) {
	svc, store := newOpinionService(t)
	og := NewObjectGraphStore(store)
	base := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	for i := 0; i < 60; i++ {
		putTestObject(t, og, "choir.publication", "paper-owner", "", fmt.Sprintf("story-%02d", i), base.Add(time.Duration(i)*time.Second), map[string]any{
			"publication_id": fmt.Sprintf("pub-story-%02d", i),
			"title":          fmt.Sprintf("Story %d", i),
			"state":          "published",
			"route_path":     fmt.Sprintf("/pub/texture/story-%02d", i),
			"publish_mode":   PublishModeAuto,
			"owner_id":       "paper-owner",
		})
	}
	before := store.RetrievalSnapshot().Ops[retrievalFrontPublication].Calls
	start := time.Now()
	page, err := svc.ListFrontStoriesInSection(context.Background(), 3, "", FrontSectionOpinion)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("opinion section: %v", err)
	}
	if page.Stories == nil || len(page.Stories) != 0 || page.NextCursor != "" {
		t.Fatalf("empty opinion section = %+v, want [] with no cursor", page)
	}
	if got := store.RetrievalSnapshot().Ops[retrievalFrontPublication].Calls - before; got != 1 {
		t.Fatalf("empty opinion section ran %d publication queries, want 1", got)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("empty opinion section took %v, want a fast single query", elapsed)
	}
}

// Opinion pieces are listed only from the opinion bucket, in newest-first
// order with accurate cursors, among many normal publications; responds_to
// is attached to a piece that answers a story and omitted otherwise.
func TestOpinionFrontSectionPagesOnlyOpinionAndCarriesRespondsTo(t *testing.T) {
	f := newFrontFixture(t)
	store := f.store
	og := NewObjectGraphStore(store)
	story := publishStoryRevision(t, f.svc, "doc-target", 1, "Target story", "The story.", nil)
	respondRef := PublishParentRef{PublicationVersionID: story.PublicationVersionID, ManifestHash: story.ManifestHash}
	publishOp := func(owner, label, doc, title string, responds *PublishParentRef) {
		t.Helper()
		if _, err := f.svc.PublishTexture(context.Background(), PublishTextureRequest{
			OwnerID: owner, SourceDocID: doc, SourceRevisionID: doc + "-rev-1", RevisionNumber: 1,
			Title: title, Content: title + " words.", RequestedBy: owner,
			PublishMode: PublishModeOpinion, AuthorLabel: label,
			AccessPolicy: []byte(`{"visibility":"public","route":"public"}`),
			RespondsTo:   responds,
		}); err != nil {
			t.Fatalf("publish opinion %s: %v", doc, err)
		}
	}
	publishOp("writer-1", "writer-aa11bb", "doc-op-1", "Oldest view", nil)
	publishOp("writer-2", "writer-cc22dd", "doc-op-2", "Middle view", &respondRef)
	publishOp("writer-3", "writer-ee33ff", "doc-op-3", "Newest view", nil)

	base := time.Now().UTC().Truncate(time.Second).Add(-20 * time.Minute)
	for i := 0; i < 50; i++ {
		putTestObject(t, og, "choir.publication", "paper-owner", "", fmt.Sprintf("normal-%02d", i), base.Add(time.Duration(i)*4*time.Second), map[string]any{
			"publication_id": fmt.Sprintf("pub-normal-%02d", i),
			"title":          fmt.Sprintf("Normal %d", i),
			"state":          "published",
			"route_path":     fmt.Sprintf("/pub/texture/normal-%02d", i),
			"publish_mode":   PublishModeAuto,
			"owner_id":       "paper-owner",
		})
	}
	setPublicationUpdatedAt(t, store, "writer-1", "doc-op-1", base.Add(10*time.Second))
	setPublicationUpdatedAt(t, store, "writer-2", "doc-op-2", base.Add(90*time.Second))
	setPublicationUpdatedAt(t, store, "writer-3", "doc-op-3", base.Add(170*time.Second))

	var got []FrontStory
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatalf("opinion pagination did not end")
		}
		page, err := f.svc.ListFrontStoriesInSection(context.Background(), 1, cursor, FrontSectionOpinion)
		if err != nil {
			t.Fatalf("opinion page %d: %v", pages, err)
		}
		if len(page.Stories) > 1 {
			t.Fatalf("limit 1 page %d returned %d stories", pages, len(page.Stories))
		}
		got = append(got, page.Stories...)
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	if len(got) != 3 {
		t.Fatalf("opinion pagination = %d rows, want 3: %+v", len(got), got)
	}
	wantTitles := []string{"Newest view", "Middle view", "Oldest view"}
	for i, row := range got {
		if row.Title != wantTitles[i] || row.Kind != "opinion" {
			t.Fatalf("opinion row %d = %+v, want %q kind opinion", i, row, wantTitles[i])
		}
	}
	if got[1].Author != "writer-cc22dd" {
		t.Fatalf("middle view author = %q", got[1].Author)
	}
	if got[0].RespondsTo != nil || got[2].RespondsTo != nil {
		t.Fatalf("standalone opinion pieces carry responds_to: %+v %+v", got[0].RespondsTo, got[2].RespondsTo)
	}
	rt := got[1].RespondsTo
	if rt == nil || rt.PublicationVersionID != story.PublicationVersionID || rt.PublicationID != story.PublicationID || rt.RoutePath != story.PermalinkPath {
		t.Fatalf("middle view responds_to = %+v, want %s (%s)", rt, story.PublicationVersionID, story.PermalinkPath)
	}
	raw, _ := json.Marshal(got[0])
	if strings.Contains(string(raw), `"responds_to"`) {
		t.Fatalf("standalone opinion row serialized responds_to: %s", raw)
	}
	raw, _ = json.Marshal(got[1])
	if !strings.Contains(string(raw), `"responds_to"`) {
		t.Fatalf("responding opinion row omitted responds_to: %s", raw)
	}
	// Normal stories never carry responds_to.
	news, err := f.svc.ListFrontStories(context.Background(), 100, "")
	if err != nil {
		t.Fatalf("news front: %v", err)
	}
	for _, row := range news.Stories {
		if row.RespondsTo != nil {
			t.Fatalf("news story %q carries responds_to: %+v", row.Title, row.RespondsTo)
		}
	}
}

// TestOpinionFrontSectionPlanAvoidsUpdatedAtFullTableWalk guards the planner
// trap found on live staging on 2026-12-21: with millions of non-publication
// rows in og_objects and no opinion pieces, frontOpinionPublicationSQL's
// ORDER BY updated_at DESC LIMIT walked idx_og_objects_updated across every
// object kind and timed out at the proxy's 30 s deadline (HTTP 502). The query
// must read choir.publication rows by object_kind and never mention
// idx_og_objects_updated.
func TestOpinionFrontSectionPlanAvoidsUpdatedAtFullTableWalk(t *testing.T) {
	svc, store := newOpinionService(t)
	ctx := context.Background()
	db := store.corpus()
	base := time.Now().UTC().Truncate(time.Second)
	// 12,000 captures and 300 non-opinion publications, no opinion pieces:
	// enough rows for the planner to prefer a backward walk of updated_at over
	// sorting the publications, as it does over live staging's millions.
	if _, err := db.ExecContext(ctx, `INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
		SELECT 'obj:choir.web_capture:owner-a:' || lpad(g::text, 6, '0'), 'choir.web_capture', 'owner-a', 'computer-a', '', 'h' || g, NULL, '', 0, '{}',
			?::timestamptz - (g || ' seconds')::interval, ?::timestamptz - (g || ' seconds')::interval, FALSE, ''
		FROM generate_series(1, 12000) g`, base, base); err != nil {
		t.Fatalf("seed captures: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
		SELECT 'obj:choir.publication:paper-owner:story-' || lpad(g::text, 3, '0'), 'choir.publication', 'paper-owner', '', '', 'h' || g, NULL, '', 0,
			json_build_object('publication_id', 'pub-story-' || lpad(g::text, 3, '0'), 'title', 'Story ' || g, 'state', 'published',
				'route_path', '/pub/texture/story-' || lpad(g::text, 3, '0'), 'publish_mode', 'auto', 'owner_id', 'paper-owner')::text,
			?::timestamptz - (g || ' seconds')::interval, ?::timestamptz - (g || ' seconds')::interval, FALSE, ''
		FROM generate_series(1, 300) g`, base, base); err != nil {
		t.Fatalf("seed non-opinion publications: %v", err)
	}
	if _, err := db.ExecContext(ctx, `ANALYZE og_objects`); err != nil {
		t.Fatalf("analyze: %v", err)
	}
	q, args := frontOpinionPublicationSQL(nil, 25)
	plan := explainPlan(t, db, q, args...)
	if strings.Contains(plan, "idx_og_objects_updated") {
		t.Fatalf("opinion query walks idx_og_objects_updated:\n%s", plan)
	}
	assertPlanIndex(t, "opinion query", plan, "idx_og_objects_kind_owner", idxObjectsKindOwnerComputerUpdated)
	// A cursor at the newest publication keeps the same plan.
	newest := &frontCursor{UpdatedAt: base.Unix(), CanonicalID: "obj:choir.publication:paper-owner:story-000"}
	q, args = frontOpinionPublicationSQL(newest, 25)
	plan = explainPlan(t, db, q, args...)
	if strings.Contains(plan, "idx_og_objects_updated") {
		t.Fatalf("opinion query after a cursor walks idx_og_objects_updated:\n%s", plan)
	}
	assertPlanIndex(t, "opinion query after a cursor", plan, "idx_og_objects_kind_owner", idxObjectsKindOwnerComputerUpdated)
	// The empty section answers cleanly and quickly.
	start := time.Now()
	page, err := svc.ListFrontStoriesInSection(ctx, 3, "", FrontSectionOpinion)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("opinion section: %v", err)
	}
	if page.Stories == nil || len(page.Stories) != 0 || page.NextCursor != "" {
		t.Fatalf("empty opinion section = %+v, want [] with no cursor", page)
	}
	t.Logf("empty opinion section over 12,000 captures and 300 publications took %v", elapsed)
	if elapsed > 2*time.Second {
		t.Fatalf("empty opinion section took %v, want a fast query", elapsed)
	}
}

// Malformed metadata rows must not fail the SQL publish_mode filter.
func TestOpinionFrontSectionSkipsMalformedMetadata(t *testing.T) {
	svc, store := newOpinionService(t)
	if _, err := publishOpinion(svc, "writer-1", "writer-aa11bb", "doc-op", 1, "A view", "Words."); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	for i, bad := range []string{"{broken-json", ""} {
		if _, err := store.corpus().Exec(
			`INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
			 VALUES (?, 'choir.publication', 'writer-1', '', '', 'sha256:0', NULL, '', 0, ?, ?, ?, FALSE, '')`,
			fmt.Sprintf("obj:choir.publication:writer-1:malformed-%d", i), bad, now, now); err != nil {
			t.Fatalf("insert malformed row %d: %v", i, err)
		}
	}
	page, err := svc.ListFrontStoriesInSection(context.Background(), 3, "", FrontSectionOpinion)
	if err != nil {
		t.Fatalf("opinion section with malformed metadata: %v", err)
	}
	if len(page.Stories) != 1 || page.Stories[0].Title != "A view" || page.NextCursor != "" {
		t.Fatalf("opinion section = %+v, want only the valid piece", page)
	}
}

func TestOpinionHTTPStatuses(t *testing.T) {
	svc, _ := newOpinionService(t)
	h := NewHandler(svc)
	post := func(doc, label string) int {
		raw, _ := json.Marshal(PublishTextureRequest{OwnerID: "writer-1", SourceDocID: doc, SourceRevisionID: doc + "-1", RevisionNumber: 1,
			Title: "T", Content: "Words.", PublishMode: PublishModeOpinion, AuthorLabel: label})
		req := httptest.NewRequest(http.MethodPost, "/internal/platform/publications/texture", bytes.NewReader(raw))
		req.Header.Set("X-Internal-Caller", "true")
		w := httptest.NewRecorder()
		h.HandleInternalPublishTexture(w, req)
		return w.Code
	}
	for i := 0; i < OpinionDailyLimit; i++ {
		if got := post(fmt.Sprintf("doc-%d", i), "writer-aa11bb"); got != http.StatusCreated {
			t.Fatalf("piece %d = %d", i, got)
		}
	}
	if got := post("doc-over", "writer-aa11bb"); got != http.StatusTooManyRequests {
		t.Fatalf("over the limit = %d, want 429", got)
	}
	if got := post("doc-c", "a@b.co"); got != http.StatusBadRequest {
		t.Fatalf("email label = %d, want 400", got)
	}
}
