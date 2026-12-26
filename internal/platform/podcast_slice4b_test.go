package platform

// Podcast Slice 4b: batched cold unfiltered clip-read access checks, explicit
// ?route= access parity, and the concurrent PostgreSQL narrow partial index for
// recentPodcastTranscriptTimes. Ways it can fail, written before the code:
//   RB1. Cold unfiltered GET /podcast-clips still issues O(N) sequential DB
//        queries (publishedVersions / GetObject / frontManifest per story) or
//        fetches unused publication_version bodies when checking 72h front
//        stories.
//   RB2. Batching drops parity with frontRow / latestVersionIsPublic: leaks a
//        story whose latest version is non-public, whose latest version is
//        tombstoned, or whose latest version has no manifest; or fails the
//        whole read when one story has a missing manifest; or drops a public
//        story.
//   RB3. Explicit ?route= clip requests leak clips of a story whose latest
//        version is non-public, tombstoned, or missing its manifest, or fail
//        for an unknown route.
//   RB4. podcastCache.reset() fails to invalidate cached clips after a story's
//        latest version flips non-public.
//   RB5. corpusSchemaDDL synchronously creates the og_objects transcript index
//        during Bootstrap (blocking writes on the 5.8 GB live table), or
//        ensurePodcastTranscriptUpdatedIndex fails to create a valid narrow
//        partial index or repair an invalid one, or PostgreSQL 17 fails to use
//        it with zero Sort at both LIMIT 100 and LIMIT 1000 on a capture- and
//        transcript-heavy corpus.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func setLatestVersionManifestPrivate(t *testing.T, f frontFixture, doc string) string {
	t.Helper()
	ctx := context.Background()
	og := f.svc.ogStore()
	ident, err := publicationIdentityFor("paper-owner", doc)
	if err != nil {
		t.Fatal(err)
	}
	versions, err := publishedVersions(ctx, og, ident.CanonicalID)
	if err != nil || len(versions) == 0 {
		t.Fatalf("versions of %s: %v %v", doc, versions, err)
	}
	latest := versions[len(versions)-1]
	edges, err := og.ListEdgesByKind(ctx, latest.CanonicalID, "has_manifest")
	if err != nil || len(edges) == 0 {
		t.Fatalf("manifest edges of %s: %v %v", doc, edges, err)
	}
	manifest, err := og.GetObject(ctx, edges[0].ToID)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(manifest.Body, &body); err != nil {
		t.Fatal(err)
	}
	body["access_policy"] = map[string]any{"visibility": "private"}
	raw, _ := json.Marshal(body)
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET body = ?, body_ref = '' WHERE canonical_id = ?`, raw, edges[0].ToID); err != nil {
		t.Fatal(err)
	}
	return latest.CanonicalID
}

func TestRB1_RB2_BatchedColdUnfilteredClipsAndAccessParity(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	feed := "https://feeds.example.test/rb.xml"
	listFeeds(t, f, feed)
	ep := podcastFixtureEpisode("rb-1", 3600)
	ep.FeedURL = feed
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{ep}); err != nil {
		t.Fatal(err)
	}
	epID := PodcastEpisodeID(feed, "rb-1")
	seedTranscript(t, f, epID, 3600, "the harbor reopened today", nil)

	const totalStories = 20
	routes := make(map[string]string, totalStories)
	for i := 0; i < totalStories; i++ {
		doc := fmt.Sprintf("doc-rb-%02d", i)
		resp := publishStoryRevision(t, f.svc, doc, 1, fmt.Sprintf("Story RB %02d", i), "Body paragraph.", nil)
		routes[doc] = resp.RoutePath
		start := float64(10 + 40*i)
		if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
			StoryRoute: resp.RoutePath, EpisodeID: epID, Start: start, End: start + 30,
			Quote: "the harbor reopened", Support: 0.85,
		}}); err != nil {
			t.Fatal(err)
		}
	}

	// Make doc-rb-01's latest version non-public (v1 public, v2 private).
	publishStoryRevision(t, f.svc, "doc-rb-01", 2, "Story RB 01 v2", "Body two.", nil)
	setLatestVersionManifestPrivate(t, f, "doc-rb-01")

	// Tombstone doc-rb-02's latest version object directly.
	og := f.svc.ogStore()
	identTomb, err := publicationIdentityFor("paper-owner", "doc-rb-02")
	if err != nil {
		t.Fatal(err)
	}
	vsTomb, err := publishedVersions(ctx, og, identTomb.CanonicalID)
	if err != nil || len(vsTomb) == 0 {
		t.Fatalf("tomb versions: %v %v", vsTomb, err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, vsTomb[len(vsTomb)-1].CanonicalID); err != nil {
		t.Fatal(err)
	}

	// Delete doc-rb-03's latest version manifest edge (missing manifest must skip cleanly, not fail the read).
	identNoMan, err := publicationIdentityFor("paper-owner", "doc-rb-03")
	if err != nil {
		t.Fatal(err)
	}
	vsNoMan, err := publishedVersions(ctx, og, identNoMan.CanonicalID)
	if err != nil || len(vsNoMan) == 0 {
		t.Fatalf("noman versions: %v %v", vsNoMan, err)
	}
	if _, err := f.store.corpus().Exec(`DELETE FROM og_edges WHERE from_id = ? AND kind = 'has_manifest'`, vsNoMan[len(vsNoMan)-1].CanonicalID); err != nil {
		t.Fatal(err)
	}

	// Measure DB access pattern for recentPodcastStoryRoutes across 20+ recent front stories.
	before := f.store.RetrievalSnapshot()
	gotRoutes, err := f.svc.recentPodcastStoryRoutes(ctx, PodcastClipsDefaultWindow)
	after := f.store.RetrievalSnapshot()
	if err != nil {
		t.Fatalf("RB1/RB2 recentPodcastStoryRoutes: %v", err)
	}

	dGetObj := after.Ops[retrievalGetObject].Calls - before.Ops[retrievalGetObject].Calls
	dListEdges := after.Ops[retrievalListEdgesByKind].Calls - before.Ops[retrievalListEdgesByKind].Calls
	dPubVersOf := after.Ops[retrievalPublishedVersionsOf].Calls - before.Ops[retrievalPublishedVersionsOf].Calls
	if dGetObj != 0 {
		t.Fatalf("RB1 recentPodcastStoryRoutes called single GetObject %d times across %d stories, want 0", dGetObj, totalStories)
	}
	if dListEdges != 0 {
		t.Fatalf("RB1 recentPodcastStoryRoutes called single ListEdgesByKind %d times across %d stories, want 0", dListEdges, totalStories)
	}
	if dPubVersOf != 1 {
		t.Fatalf("RB1 recentPodcastStoryRoutes called publishedVersionsOf %d times for one batch of %d stories, want 1", dPubVersOf, totalStories)
	}

	seenRoutes := make(map[string]bool, len(gotRoutes))
	for _, r := range gotRoutes {
		seenRoutes[r] = true
	}
	if seenRoutes[routes["doc-rb-01"]] {
		t.Fatalf("RB2 non-public latest version leaked into routes")
	}
	if seenRoutes[routes["doc-rb-02"]] {
		t.Fatalf("RB2 tombstoned latest version leaked into routes")
	}
	if seenRoutes[routes["doc-rb-03"]] {
		t.Fatalf("RB2 missing-manifest latest version leaked into routes")
	}
	for i := 4; i < totalStories; i++ {
		doc := fmt.Sprintf("doc-rb-%02d", i)
		if !seenRoutes[routes[doc]] {
			t.Fatalf("RB2 public story %s (%s) dropped from routes", doc, routes[doc])
		}
	}

	// Verify cold unfiltered ListPodcastClips end-to-end with cache reset.
	f.svc.podcastCache.reset()
	beforeClips := f.store.RetrievalSnapshot()
	resp, err := f.svc.ListPodcastClips(ctx, nil, nil, 0)
	afterClips := f.store.RetrievalSnapshot()
	if err != nil {
		t.Fatalf("RB1/RB2 ListPodcastClips: %v", err)
	}
	if got := afterClips.Ops[retrievalListEdgesByKind].Calls - beforeClips.Ops[retrievalListEdgesByKind].Calls; got != 0 {
		t.Fatalf("RB1 cold unfiltered ListPodcastClips called ListEdgesByKind %d times, want 0", got)
	}
	clipRoutes := make(map[string]bool, len(resp.Clips))
	for _, c := range resp.Clips {
		clipRoutes[c.Story.Route] = true
	}
	if clipRoutes[routes["doc-rb-01"]] || clipRoutes[routes["doc-rb-02"]] || clipRoutes[routes["doc-rb-03"]] {
		t.Fatalf("RB2 leaked filtered story in clips: priv=%v tomb=%v noman=%v",
			clipRoutes[routes["doc-rb-01"]], clipRoutes[routes["doc-rb-02"]], clipRoutes[routes["doc-rb-03"]])
	}
	if !clipRoutes[routes["doc-rb-00"]] || !clipRoutes[routes["doc-rb-19"]] {
		t.Fatalf("RB2 dropped public clips: doc-rb-00=%v doc-rb-19=%v",
			clipRoutes[routes["doc-rb-00"]], clipRoutes[routes["doc-rb-19"]])
	}
}

func TestRB3_RB4_ExplicitRouteClipsAccessParityAndCacheReset(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	feed := "https://feeds.example.test/rb-explicit.xml"
	listFeeds(t, f, feed)
	ep := podcastFixtureEpisode("rb-exp-1", 900)
	ep.FeedURL = feed
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{ep}); err != nil {
		t.Fatal(err)
	}
	epID := PodcastEpisodeID(feed, "rb-exp-1")
	seedTranscript(t, f, epID, 900, "rail freight rose sharply", nil)

	pubResp := publishStoryRevision(t, f.svc, "doc-rb-exp-pub", 1, "Public Rail", "Body.", nil)
	privResp := publishStoryRevision(t, f.svc, "doc-rb-exp-priv", 1, "Soon Private Rail", "Body.", nil)
	tombResp := publishStoryRevision(t, f.svc, "doc-rb-exp-tomb", 1, "Tomb Rail", "Body.", nil)
	noManResp := publishStoryRevision(t, f.svc, "doc-rb-exp-noman", 1, "NoMan Rail", "Body.", nil)

	for i, route := range []string{pubResp.RoutePath, privResp.RoutePath, tombResp.RoutePath, noManResp.RoutePath} {
		start := float64(10 + 40*i)
		if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
			StoryRoute: route, EpisodeID: epID, Start: start, End: start + 30,
			Quote: "rail freight rose sharply", Support: 0.9,
		}}); err != nil {
			t.Fatal(err)
		}
	}

	// Warm the cache for privResp while it is still public.
	warm, err := f.svc.ListPodcastClips(ctx, []string{privResp.RoutePath}, nil, 0)
	if err != nil || len(warm.Clips) != 1 {
		t.Fatalf("warm explicit public route: %v %+v", err, warm)
	}

	// Flip privResp private, tombstone tombResp's latest version, drop noManResp's manifest edge.
	setLatestVersionManifestPrivate(t, f, "doc-rb-exp-priv")
	og := f.svc.ogStore()
	identTomb, err := publicationIdentityFor("paper-owner", "doc-rb-exp-tomb")
	if err != nil {
		t.Fatal(err)
	}
	vsTomb, err := publishedVersions(ctx, og, identTomb.CanonicalID)
	if err != nil || len(vsTomb) == 0 {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, vsTomb[len(vsTomb)-1].CanonicalID); err != nil {
		t.Fatal(err)
	}
	identNoMan, err := publicationIdentityFor("paper-owner", "doc-rb-exp-noman")
	if err != nil {
		t.Fatal(err)
	}
	vsNoMan, err := publishedVersions(ctx, og, identNoMan.CanonicalID)
	if err != nil || len(vsNoMan) == 0 {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`DELETE FROM og_edges WHERE from_id = ? AND kind = 'has_manifest'`, vsNoMan[len(vsNoMan)-1].CanonicalID); err != nil {
		t.Fatal(err)
	}

	// RB4: Reset drops cached entry so re-reading the exact warmed key no longer serves clips.
	f.svc.podcastCache.reset()
	afterReset, err := f.svc.ListPodcastClips(ctx, []string{privResp.RoutePath}, nil, 0)
	if err != nil {
		t.Fatalf("RB4 after reset read: %v", err)
	}
	if len(afterReset.Clips) != 0 {
		t.Fatalf("RB4 after reset got %+v, want 0 clips for newly-private route", afterReset.Clips)
	}
	got, err := f.svc.ListPodcastClips(ctx, []string{pubResp.RoutePath, privResp.RoutePath, tombResp.RoutePath, noManResp.RoutePath, "/pub/no-such-route"}, nil, 0)
	if err != nil {
		t.Fatalf("RB3 explicit routes read: %v", err)
	}
	if len(got.Clips) != 1 || got.Clips[0].Story.Route != pubResp.RoutePath {
		t.Fatalf("RB3 explicit routes got %+v, want only %s", got.Clips, pubResp.RoutePath)
	}
}

func TestRB5_PodcastTranscriptIndexIsConcurrentPartialAndPGUsesItWithoutSort(t *testing.T) {
	// Bootstrap DDL must not create the og_objects transcript index synchronously.
	for _, forbidden := range []string{
		idxPodcastTranscriptUpdatedLive,
		"idx_og_objects_kind_owner_updated_live",
	} {
		if strings.Contains(corpusSchemaDDL, forbidden) {
			t.Fatalf("RB5 corpusSchemaDDL must not contain %s", forbidden)
		}
	}

	_, store := newOpinionService(t)
	ctx := context.Background()
	db := store.corpus()
	base := time.Now().UTC().Truncate(time.Second)

	// Confirm neither index was created synchronously by Bootstrap or MigrateRetrieval.
	if err := store.MigrateRetrieval(ctx); err != nil {
		t.Fatalf("RB5 MigrateRetrieval: %v", err)
	}
	for _, name := range []string{idxPodcastTranscriptUpdatedLive, "idx_og_objects_kind_owner_updated_live"} {
		var count int
		if err := db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pg_indexes WHERE tablename = 'og_objects' AND indexname = ?`, name,
		).Scan(&count); err != nil {
			t.Fatalf("RB5 pg_indexes check %s: %v", name, err)
		}
		if count != 0 {
			t.Fatalf("RB5 index %s was created synchronously by Bootstrap/MigrateRetrieval", name)
		}
	}

	// Build the concurrent narrow partial index and confirm it is valid.
	if err := store.ensurePodcastTranscriptUpdatedIndex(ctx); err != nil {
		t.Fatalf("RB5 ensurePodcastTranscriptUpdatedIndex: %v", err)
	}
	indexValid := func() (exists, valid bool) {
		t.Helper()
		var v sql.NullBool
		err := db.QueryRowContext(ctx,
			`SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = ? AND i.indrelid = 'og_objects'::regclass`,
			idxPodcastTranscriptUpdatedLive,
		).Scan(&v)
		if err == sql.ErrNoRows {
			return false, false
		}
		if err != nil {
			t.Fatalf("RB5 pg_index lookup: %v", err)
		}
		return true, v.Bool
	}
	if exists, valid := indexValid(); !exists || !valid {
		t.Fatalf("RB5 after build: exists=%v valid=%v, want true/true", exists, valid)
	}

	// Verify the index definition is the narrow partial index.
	var indexDef string
	if err := db.QueryRowContext(ctx,
		`SELECT indexdef FROM pg_indexes WHERE tablename = 'og_objects' AND indexname = ?`,
		idxPodcastTranscriptUpdatedLive,
	).Scan(&indexDef); err != nil {
		t.Fatalf("RB5 pg_indexes lookup: %v", err)
	}
	lowDef := strings.ToLower(indexDef)
	for _, want := range []string{
		"(updated_at desc)",
		"object_kind = 'choir.podcast_transcript'",
		"owner_id = 'platform'",
		"not tombstone",
	} {
		if !strings.Contains(lowDef, want) {
			t.Fatalf("RB5 indexdef %q missing %q", indexDef, want)
		}
	}

	// Simulate an interrupted build leaving an invalid index and verify repair.
	if _, err := db.ExecContext(ctx, `UPDATE pg_index SET indisvalid = FALSE WHERE indexrelid = '`+idxPodcastTranscriptUpdatedLive+`'::regclass`); err != nil {
		t.Fatalf("RB5 mark invalid: %v", err)
	}
	if exists, valid := indexValid(); !exists || valid {
		t.Fatalf("RB5 setup invalid: exists=%v valid=%v, want true/false", exists, valid)
	}
	if err := store.ensurePodcastTranscriptUpdatedIndex(ctx); err != nil {
		t.Fatalf("RB5 repair invalid index: %v", err)
	}
	if exists, valid := indexValid(); !exists || !valid {
		t.Fatalf("RB5 after repair: exists=%v valid=%v, want true/true", exists, valid)
	}

	// Verify the kick is single-flight.
	if _, err := db.ExecContext(ctx, `DROP INDEX IF EXISTS `+idxPodcastTranscriptUpdatedLive); err != nil {
		t.Fatalf("RB5 drop for kick test: %v", err)
	}
	store.retrievalState.podcastTranscriptIndexBuilding.Store(true)
	store.kickPodcastTranscriptUpdatedIndex(ctx)
	time.Sleep(200 * time.Millisecond)
	if exists, _ := indexValid(); exists {
		t.Fatalf("RB5 second build started beside a running one")
	}
	store.retrievalState.podcastTranscriptIndexBuilding.Store(false)
	store.kickPodcastTranscriptUpdatedIndex(ctx)
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, valid := indexValid(); valid {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if exists, valid := indexValid(); !exists || !valid {
		t.Fatalf("RB5 kicked build did not produce a valid index: exists=%v valid=%v", exists, valid)
	}

	// Seed captures and transcripts (including tombstoned transcripts) on a
	// 40k-row synthetic corpus with captures dominating transcripts (38k vs 2k =
	// 5%, still 50x denser than node-b's 0.1%). On a 30k/10k (25%) mix with
	// PG's default random_page_cost=4 and table-wide updated_at correlation
	// -0.19, PG compares Bitmap Heap Scan + Sort (cost 969) against Index Scan
	// (cost 1264) at LIMIT 1000; at production-like density (or SSD
	// random_page_cost=1.1), PG picks the narrow partial Index Scan directly.
	for _, seed := range []string{
		`INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
		SELECT 'obj:choir.web_capture:o:' || lpad(g::text, 6, '0'), 'choir.web_capture', 'o', 'c', '', 'hc' || g, NULL, '', 0, '{}',
			?::timestamptz - (g || ' seconds')::interval, ?::timestamptz - (g || ' seconds')::interval, FALSE, '' FROM generate_series(1, 38000) g`,
		`INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
		SELECT 'obj:choir.podcast_transcript:platform:' || lpad(g::text, 6, '0'), 'choir.podcast_transcript', 'platform', '', '', 'ht' || g, NULL, '', 0,
			json_build_object('episode_id', 'ep-' || g)::text,
			?::timestamptz - (g || ' seconds')::interval, ?::timestamptz - (g || ' seconds')::interval, (g % 5 = 0), '' FROM generate_series(1, 2000) g`,
	} {
		if _, err := db.ExecContext(ctx, seed, base, base); err != nil {
			t.Fatalf("RB5 seed: %v", err)
		}
	}
	if _, err := db.ExecContext(ctx, `ANALYZE og_objects`); err != nil {
		t.Fatal(err)
	}

	// Verify PG 17 uses an Index Scan on the narrow partial index with zero Sort
	// at BOTH LIMIT 100 and LIMIT 1000 (podcastYieldTranscriptScan).
	wantScan := "Index Scan using " + idxPodcastTranscriptUpdatedLive
	checkPlan := func(label, plan string) {
		t.Helper()
		t.Logf("RB5 EXPLAIN (%s):\n%s", label, plan)
		if !strings.Contains(plan, wantScan) {
			t.Fatalf("RB5 planner did not use %q for %s:\n%s", wantScan, label, plan)
		}
		for _, bad := range []string{"Seq Scan on og_objects", "idx_og_objects_updated", "Sort"} {
			if strings.Contains(plan, bad) {
				t.Fatalf("RB5 %s plan contains %q:\n%s", label, bad, plan)
			}
		}
	}
	for _, limit := range []int{100, podcastYieldTranscriptScan} {
		checkPlan(fmt.Sprintf("limit=%d, defaults", limit), te1Plan(t, db, recentPodcastTranscriptTimesSQL, limit))
	}

	// Verify a generic cached plan (pgx auto plan_cache_mode after repeated
	// executions) also matches the partial index instead of falling back to
	// idx_og_objects_updated.
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SET plan_cache_mode = force_generic_plan`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), `RESET plan_cache_mode`) }()
	rebound := strings.Replace(recentPodcastTranscriptTimesSQL, "?", "$1", 1)
	if _, err := conn.ExecContext(ctx, `PREPARE rb5_generic(int) AS `+rebound); err != nil {
		t.Fatalf("RB5 prepare generic: %v", err)
	}
	defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), `DEALLOCATE rb5_generic`) }()
	for _, limit := range []int{100, podcastYieldTranscriptScan} {
		rows, err := conn.QueryContext(ctx, fmt.Sprintf(`EXPLAIN EXECUTE rb5_generic(%d)`, limit))
		if err != nil {
			t.Fatalf("RB5 explain generic limit=%d: %v", limit, err)
		}
		var lines []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			lines = append(lines, line)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		checkPlan(fmt.Sprintf("limit=%d, force_generic_plan", limit), strings.Join(lines, "\n"))
	}
}
