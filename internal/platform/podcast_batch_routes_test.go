package platform

// Failure list for batched recentPodcastStoryRoutes access checks and
// podcastReadCache stale-while-revalidate, written before the code:
//
//   BR1. recentPodcastStoryRoutes issues per-story GetObject or
//        ListEdgesByKind calls (O(N) DB round trips for N stories) instead of
//        batched version and manifest queries.
//   BR2. Batched access checks admit a story whose latest version is private,
//        unlisted, missing, tombstoned, has no version, has no has_manifest
//        edge, has a corrupt or tombstoned manifest, OR fail the whole batch on
//        one broken story or on a version with multiple live has_manifest
//        edges; OR disagree with frontManifest on which has_manifest edge
//        (oldest live) decides; OR drop a public story whose earlier version
//        was private.
//   BR3. Batched recentPodcastStoryRoutes alters route order, violates the
//        window cutoff / podcastRecentFrontScanMax cap, or lets a non-public
//        row suppress a later public row with the same route.
//   BR4. podcastReadCache blocks callers on TTL expiry instead of serving a
//        recently-expired entry while singleflight-refreshing in background;
//        OR serves stale data after reset(); OR lets a pre-reset background
//        refresh overwrite post-reset state; OR serves data past the stale
//        window instead of synchronously reloading.

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setLatestManifestAccessPolicy(t *testing.T, f frontFixture, doc string, policy map[string]any) {
	t.Helper()
	ctx := context.Background()
	og := f.svc.ogStore()
	ident, err := publicationIdentityFor("paper-owner", doc)
	if err != nil {
		t.Fatalf("identity %s: %v", doc, err)
	}
	versions, err := publishedVersions(ctx, og, ident.CanonicalID)
	if err != nil || len(versions) == 0 {
		t.Fatalf("versions %s: %v %v", doc, versions, err)
	}
	edges, err := og.ListEdgesByKind(ctx, versions[len(versions)-1].CanonicalID, "has_manifest")
	if err != nil || len(edges) == 0 {
		t.Fatalf("manifest edges %s: %v %v", doc, edges, err)
	}
	manifest, err := og.GetObject(ctx, edges[0].ToID)
	if err != nil {
		t.Fatalf("get manifest %s: %v", doc, err)
	}
	var body map[string]any
	if err := json.Unmarshal(manifest.Body, &body); err != nil {
		t.Fatalf("unmarshal manifest %s: %v", doc, err)
	}
	body["access_policy"] = policy
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal manifest %s: %v", doc, err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET body = ?, body_ref = '' WHERE canonical_id = ?`, raw, edges[0].ToID); err != nil {
		t.Fatalf("update manifest %s: %v", doc, err)
	}
}

func TestBR1_RecentPodcastStoryRoutesUsesBatchedQueries(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	const n = 35
	seedManyFrontStories(t, f, n, now.Add(-time.Minute), 10*time.Minute)

	before := f.store.RetrievalSnapshot().Ops
	got, err := f.svc.recentPodcastStoryRoutes(ctx, PodcastClipsDefaultWindow)
	if err != nil {
		t.Fatalf("recentPodcastStoryRoutes: %v", err)
	}
	after := f.store.RetrievalSnapshot().Ops

	// 35 seeded + 3 from newFrontFixture = 38 stories inside 72h.
	if len(got) != n+3 {
		t.Fatalf("BR1 routes len = %d, want %d", len(got), n+3)
	}
	getObjDelta := after[retrievalGetObject].Calls - before[retrievalGetObject].Calls
	edgeByKindDelta := after[retrievalListEdgesByKind].Calls - before[retrievalListEdgesByKind].Calls
	pubVersDelta := after[retrievalPublishedVersionsOf].Calls - before[retrievalPublishedVersionsOf].Calls
	listEdgesDelta := after[retrievalListEdges].Calls - before[retrievalListEdges].Calls

	if getObjDelta != 0 {
		t.Fatalf("BR1 recentPodcastStoryRoutes made %d per-story get_object calls for %d stories, want 0 (batched GetObjects)", getObjDelta, len(got))
	}
	if edgeByKindDelta != 0 {
		t.Fatalf("BR1 recentPodcastStoryRoutes made %d per-story list_edges_by_kind calls for %d stories, want 0 (batched)", edgeByKindDelta, len(got))
	}
	if pubVersDelta == 0 || pubVersDelta > 2 {
		t.Fatalf("BR1 published_versions_of calls = %d, want 1..2 batched calls", pubVersDelta)
	}
	if listEdgesDelta == 0 || listEdgesDelta > 2 {
		t.Fatalf("BR1 list_edges calls = %d, want 1..2 batched calls", listEdgesDelta)
	}
}

func TestBR2_BR3_BatchedRecentRoutesAccessPolicyEdgeCasesAndOrder(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	og := f.svc.ogStore()
	now := time.Now().UTC().Truncate(time.Second)

	docs := []string{
		"doc-br-pub-1",
		"doc-br-private",
		"doc-br-unlisted",
		"doc-br-noversion",
		"doc-br-tombstone-ver",
		"doc-br-missing-ver",
		"doc-br-tombstone-manifest",
		"doc-br-corrupt-manifest",
		"doc-br-missing-manifest-edge",
		"doc-br-dup-private",
		"doc-br-dup-public",
		"doc-br-priv-then-pub",
		"doc-br-pub-2",
	}
	routes := make(map[string]string, len(docs))
	for i, doc := range docs {
		resp := publishStoryRevision(t, f.svc, doc, 1, "Story "+doc, "Body paragraph.", nil)
		routes[doc] = resp.RoutePath
		// Strictly decreasing timestamps so expected order is deterministic.
		setFrontStoryTime(t, f.store, "paper-owner", doc, now.Add(-time.Duration(i+1)*time.Minute))
	}

	// Private latest version.
	setLatestManifestAccessPolicy(t, f, "doc-br-private", map[string]any{"visibility": "private"})

	// Unlisted latest version (visibility=public, route=unlisted is disallowed on public routes).
	setLatestManifestAccessPolicy(t, f, "doc-br-unlisted", map[string]any{"visibility": "public", "route": "unlisted"})

	// No has_version edge.
	identNoVer, err := publicationIdentityFor("paper-owner", "doc-br-noversion")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`DELETE FROM og_edges WHERE from_id = ? AND kind = 'has_version'`, identNoVer.CanonicalID); err != nil {
		t.Fatal(err)
	}

	// Tombstoned latest version object.
	identTombVer, err := publicationIdentityFor("paper-owner", "doc-br-tombstone-ver")
	if err != nil {
		t.Fatal(err)
	}
	tombVers, err := publishedVersions(ctx, og, identTombVer.CanonicalID)
	if err != nil || len(tombVers) == 0 {
		t.Fatalf("tombstone-ver versions: %v %v", tombVers, err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, tombVers[len(tombVers)-1].CanonicalID); err != nil {
		t.Fatal(err)
	}

	// Missing latest version object (dangling has_version edge).
	identMissingVer, err := publicationIdentityFor("paper-owner", "doc-br-missing-ver")
	if err != nil {
		t.Fatal(err)
	}
	missingVers, err := publishedVersions(ctx, og, identMissingVer.CanonicalID)
	if err != nil || len(missingVers) == 0 {
		t.Fatalf("missing-ver versions: %v %v", missingVers, err)
	}
	if _, err := f.store.corpus().Exec(`DELETE FROM og_objects WHERE canonical_id = ?`, missingVers[len(missingVers)-1].CanonicalID); err != nil {
		t.Fatal(err)
	}

	// Tombstoned manifest object.
	identTombMan, err := publicationIdentityFor("paper-owner", "doc-br-tombstone-manifest")
	if err != nil {
		t.Fatal(err)
	}
	tombManVers, err := publishedVersions(ctx, og, identTombMan.CanonicalID)
	if err != nil || len(tombManVers) == 0 {
		t.Fatalf("tombstone-manifest versions: %v %v", tombManVers, err)
	}
	manEdges, err := og.ListEdgesByKind(ctx, tombManVers[len(tombManVers)-1].CanonicalID, "has_manifest")
	if err != nil || len(manEdges) == 0 {
		t.Fatalf("tombstone-manifest edges: %v %v", manEdges, err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, manEdges[0].ToID); err != nil {
		t.Fatal(err)
	}

	// Corrupt manifest JSON: must fail closed without failing the batch.
	identCorruptMan, err := publicationIdentityFor("paper-owner", "doc-br-corrupt-manifest")
	if err != nil {
		t.Fatal(err)
	}
	corruptManVers, err := publishedVersions(ctx, og, identCorruptMan.CanonicalID)
	if err != nil || len(corruptManVers) == 0 {
		t.Fatalf("corrupt-manifest versions: %v %v", corruptManVers, err)
	}
	corruptEdges, err := og.ListEdgesByKind(ctx, corruptManVers[len(corruptManVers)-1].CanonicalID, "has_manifest")
	if err != nil || len(corruptEdges) == 0 {
		t.Fatalf("corrupt-manifest edges: %v %v", corruptEdges, err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET body = ?, body_ref = '' WHERE canonical_id = ?`, []byte("{not-json"), corruptEdges[0].ToID); err != nil {
		t.Fatal(err)
	}

	// Missing has_manifest edge: must fail closed without failing the batch.
	identNoManEdge, err := publicationIdentityFor("paper-owner", "doc-br-missing-manifest-edge")
	if err != nil {
		t.Fatal(err)
	}
	noManEdgeVers, err := publishedVersions(ctx, og, identNoManEdge.CanonicalID)
	if err != nil || len(noManEdgeVers) == 0 {
		t.Fatalf("missing-manifest-edge versions: %v %v", noManEdgeVers, err)
	}
	if _, err := f.store.corpus().Exec(`DELETE FROM og_edges WHERE from_id = ? AND kind = 'has_manifest'`, noManEdgeVers[len(noManEdgeVers)-1].CanonicalID); err != nil {
		t.Fatal(err)
	}

	// Duplicate-route suppression: doc-br-dup-private (newer) shares route_path with
	// doc-br-dup-public (older) in the same batch; the non-public row must NOT suppress
	// the public row.
	setLatestManifestAccessPolicy(t, f, "doc-br-dup-private", map[string]any{"visibility": "private"})
	identDupPriv, err := publicationIdentityFor("paper-owner", "doc-br-dup-private")
	if err != nil {
		t.Fatal(err)
	}
	var dupPrivRawMeta string
	if err := f.store.corpus().QueryRow(`SELECT metadata FROM og_objects WHERE canonical_id = ?`, identDupPriv.CanonicalID).Scan(&dupPrivRawMeta); err != nil {
		t.Fatal(err)
	}
	dupPrivMeta := map[string]any{}
	if err := json.Unmarshal([]byte(dupPrivRawMeta), &dupPrivMeta); err != nil {
		t.Fatal(err)
	}
	dupPrivMeta["route_path"] = routes["doc-br-dup-public"]
	updatedDupPrivMeta, err := json.Marshal(dupPrivMeta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(updatedDupPrivMeta), identDupPriv.CanonicalID); err != nil {
		t.Fatal(err)
	}

	// Version 1 private, Version 2 public: latest version decides, so must be INCLUDED.
	setLatestManifestAccessPolicy(t, f, "doc-br-priv-then-pub", map[string]any{"visibility": "private"})
	publishStoryRevision(t, f.svc, "doc-br-priv-then-pub", 2, "Story v2 public", "Body two.", nil)
	setFrontStoryTime(t, f.store, "paper-owner", "doc-br-priv-then-pub", now.Add(-12*time.Minute))

	got, err := f.svc.recentPodcastStoryRoutes(ctx, PodcastClipsDefaultWindow)
	if err != nil {
		t.Fatalf("BR2 recentPodcastStoryRoutes failed on mixed stories: %v", err)
	}
	gotCount := make(map[string]int, len(got))
	pos := make(map[string]int, len(got))
	for i, r := range got {
		gotCount[r]++
		if _, exists := pos[r]; !exists {
			pos[r] = i
		}
	}
	for _, wantIn := range []string{"doc-br-pub-1", "doc-br-dup-public", "doc-br-priv-then-pub", "doc-br-pub-2"} {
		if gotCount[routes[wantIn]] != 1 {
			t.Fatalf("BR2/BR3 public story %s (%s) count=%d in routes %v, want 1", wantIn, routes[wantIn], gotCount[routes[wantIn]], got)
		}
	}
	for _, wantOut := range []string{
		"doc-br-private",
		"doc-br-unlisted",
		"doc-br-noversion",
		"doc-br-tombstone-ver",
		"doc-br-missing-ver",
		"doc-br-tombstone-manifest",
		"doc-br-corrupt-manifest",
		"doc-br-missing-manifest-edge",
	} {
		if gotCount[routes[wantOut]] != 0 {
			t.Fatalf("BR2 non-public/broken story %s (%s) leaked into routes %v", wantOut, routes[wantOut], got)
		}
	}
	// BR3: exact newest-first ordering preserved among our seeded stories.
	if !(pos[routes["doc-br-pub-1"]] < pos[routes["doc-br-dup-public"]] &&
		pos[routes["doc-br-dup-public"]] < pos[routes["doc-br-priv-then-pub"]] &&
		pos[routes["doc-br-priv-then-pub"]] < pos[routes["doc-br-pub-2"]]) {
		t.Fatalf("BR3 route order broken: pub1=%d dupPub=%d privThenPub=%d pub2=%d",
			pos[routes["doc-br-pub-1"]], pos[routes["doc-br-dup-public"]], pos[routes["doc-br-priv-then-pub"]], pos[routes["doc-br-pub-2"]])
	}
}

func TestBR2_MultiHasManifestEdgesPickOldestLikeFrontManifest(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	og := f.svc.ogStore()
	now := time.Now().UTC().Truncate(time.Second)

	// Seed a full batch of stories where every story has a live has_manifest edge,
	// plus two versions that carry TWO live has_manifest edges each.
	// With ListEdgesFromAnyChecked (limit = len(chunk)+1), >1 edge on a full batch
	// errored the whole batch; oldestManifestsOf must select the oldest live edge
	// matching frontManifest.
	pubRoutes := seedManyFrontStories(t, f, 10, now.Add(-10*time.Minute), time.Minute)
	respOldPubNewPriv := publishStoryRevision(t, f.svc, "doc-br-mm-old-pub", 1, "Old Pub New Priv", "Body.", nil)
	setFrontStoryTime(t, f.store, "paper-owner", "doc-br-mm-old-pub", now.Add(-2*time.Minute))
	respOldPrivNewPub := publishStoryRevision(t, f.svc, "doc-br-mm-old-priv", 1, "Old Priv New Pub", "Body.", nil)
	setFrontStoryTime(t, f.store, "paper-owner", "doc-br-mm-old-priv", now.Add(-3*time.Minute))

	// Create a private manifest object by reusing doc-br-mm-priv-src's manifest, and
	// a public manifest object from pubRoutes[0].
	publishStoryRevision(t, f.svc, "doc-br-mm-priv-src", 1, "Priv Src", "Body.", nil)
	setFrontStoryTime(t, f.store, "paper-owner", "doc-br-mm-priv-src", now.Add(-25*time.Minute))
	setLatestManifestAccessPolicy(t, f, "doc-br-mm-priv-src", map[string]any{"visibility": "private"})

	latestManifestOf := func(doc string) (string, string, time.Time) {
		t.Helper()
		ident, err := publicationIdentityFor("paper-owner", doc)
		if err != nil {
			t.Fatal(err)
		}
		vs, err := publishedVersions(ctx, og, ident.CanonicalID)
		if err != nil || len(vs) == 0 {
			t.Fatalf("versions of %s: %v %v", doc, vs, err)
		}
		vid := vs[len(vs)-1].CanonicalID
		edges, err := og.ListEdgesByKind(ctx, vid, "has_manifest")
		if err != nil || len(edges) == 0 {
			t.Fatalf("manifest edge of %s: %v %v", doc, edges, err)
		}
		return vid, edges[0].ToID, edges[0].CreatedAt
	}

	_, privManifestID, _ := latestManifestOf("doc-br-mm-priv-src")
	_, pubManifestID, _ := latestManifestOf("doc-fw-000")

	// Case A: older public manifest + newer private manifest -> public (oldest wins).
	vidOldPub, _, oldPubAt := latestManifestOf("doc-br-mm-old-pub")
	if _, err := f.store.corpus().Exec(
		`INSERT INTO og_edges (edge_id, from_id, to_id, kind, metadata, created_at, tombstone)
		 VALUES (?, ?, ?, 'has_manifest', '{}', ?, FALSE)`,
		"edge-mm-newer-priv", vidOldPub, privManifestID, oldPubAt.Add(time.Hour),
	); err != nil {
		t.Fatalf("insert newer private has_manifest: %v", err)
	}

	// Case B: older private manifest + newer public manifest -> private (oldest wins).
	setLatestManifestAccessPolicy(t, f, "doc-br-mm-old-priv", map[string]any{"visibility": "private"})
	vidOldPriv, _, oldPrivAt := latestManifestOf("doc-br-mm-old-priv")
	if _, err := f.store.corpus().Exec(
		`INSERT INTO og_edges (edge_id, from_id, to_id, kind, metadata, created_at, tombstone)
		 VALUES (?, ?, ?, 'has_manifest', '{}', ?, FALSE)`,
		"edge-mm-newer-pub", vidOldPriv, pubManifestID, oldPrivAt.Add(time.Hour),
	); err != nil {
		t.Fatalf("insert newer public has_manifest: %v", err)
	}

	// Verify frontManifest ground truth matches our expectations.
	mA, err := f.svc.frontManifest(ctx, og, vidOldPub)
	if err != nil || !publicationAccessPolicyAllowsPublicRoute(mA.AccessPolicy) {
		t.Fatalf("frontManifest(old-pub) = (%s, %v), want public", mA.AccessPolicy, err)
	}
	mB, err := f.svc.frontManifest(ctx, og, vidOldPriv)
	if err != nil || publicationAccessPolicyAllowsPublicRoute(mB.AccessPolicy) {
		t.Fatalf("frontManifest(old-priv) = (%s, %v), want private", mB.AccessPolicy, err)
	}

	got, err := f.svc.recentPodcastStoryRoutes(ctx, PodcastClipsDefaultWindow)
	if err != nil {
		t.Fatalf("BR2 multi-has_manifest recentPodcastStoryRoutes failed: %v", err)
	}
	gotSet := make(map[string]bool, len(got))
	for _, r := range got {
		gotSet[r] = true
	}
	if !gotSet[respOldPubNewPriv.RoutePath] {
		t.Fatalf("BR2 older-public + newer-private story %s missing from routes", respOldPubNewPriv.RoutePath)
	}
	if gotSet[respOldPrivNewPub.RoutePath] {
		t.Fatalf("BR2 older-private + newer-public story %s leaked into routes", respOldPrivNewPub.RoutePath)
	}
	if !gotSet[pubRoutes[0]] {
		t.Fatalf("BR2 normal public story %s missing from routes", pubRoutes[0])
	}
}

func TestBR4_PodcastReadCacheStaleWhileRevalidateAndResetFence(t *testing.T) {
	origTTL, origStale := podcastReadCacheTTL, podcastReadCacheStaleTTL
	podcastReadCacheTTL = 25 * time.Millisecond
	podcastReadCacheStaleTTL = 250 * time.Millisecond
	defer func() {
		podcastReadCacheTTL, podcastReadCacheStaleTTL = origTTL, origStale
	}()

	var c podcastReadCache
	ctx := context.Background()

	// Seed v1 synchronously.
	v, err := c.do(ctx, "k", func(context.Context) (any, error) { return "v1", nil })
	if err != nil || v != "v1" {
		t.Fatalf("initial load = (%v, %v), want ('v1', nil)", v, err)
	}

	// Age past TTL but stay inside stale window.
	c.mu.Lock()
	e := c.entries["k"]
	e.at = time.Now().Add(-50 * time.Millisecond)
	c.entries["k"] = e
	c.mu.Unlock()

	// Trigger SWR: caller must get v1 immediately without waiting on bgRelease,
	// and concurrent callers must coalesce into a single background refresh.
	var bgCalls atomic.Int32
	bgStarted := make(chan struct{})
	bgRelease := make(chan struct{})
	bgDone := make(chan struct{})
	loader := func(context.Context) (any, error) {
		if bgCalls.Add(1) == 1 {
			close(bgStarted)
			<-bgRelease
			defer close(bgDone)
		}
		return "v2", nil
	}

	var wg sync.WaitGroup
	gotVals := make([]any, 4)
	gotErrs := make([]error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			gotVals[idx], gotErrs[idx] = c.do(ctx, "k", loader)
		}(i)
	}
	wg.Wait()
	<-bgStarted
	for i := range gotVals {
		if gotErrs[i] != nil || gotVals[i] != "v1" {
			t.Fatalf("BR4 SWR caller %d = (%v, %v), want ('v1', nil)", i, gotVals[i], gotErrs[i])
		}
	}
	if bgCalls.Load() != 1 {
		t.Fatalf("BR4 SWR launched %d background refreshes, want 1", bgCalls.Load())
	}

	// Release background refresh and wait for cache update.
	close(bgRelease)
	<-bgDone
	deadline := time.Now().Add(time.Second)
	for {
		if cur, ok := c.get("k"); ok && cur == "v2" {
			break
		}
		if time.Now().After(deadline) {
			cur, ok := c.get("k")
			t.Fatalf("BR4 cache never updated to v2: (%v, %v)", cur, ok)
		}
		time.Sleep(2 * time.Millisecond)
	}

	// Reset during an in-flight SWR must prevent stale answers AND fence the pre-reset loader.
	c.mu.Lock()
	e = c.entries["k"]
	e.at = time.Now().Add(-50 * time.Millisecond)
	c.entries["k"] = e
	c.mu.Unlock()

	staleStarted := make(chan struct{})
	staleRelease := make(chan struct{})
	staleFinished := make(chan struct{})
	v, err = c.do(ctx, "k", func(context.Context) (any, error) {
		close(staleStarted)
		<-staleRelease
		defer close(staleFinished)
		return "stale-after-reset", nil
	})
	if err != nil || v != "v2" {
		t.Fatalf("BR4 pre-reset SWR = (%v, %v), want ('v2', nil)", v, err)
	}
	<-staleStarted

	// Write/delisting calls reset(): next caller must block and load fresh v3.
	c.reset()
	v, err = c.do(ctx, "k", func(context.Context) (any, error) { return "v3-fresh", nil })
	if err != nil || v != "v3-fresh" {
		t.Fatalf("BR4 post-reset load = (%v, %v), want ('v3-fresh', nil)", v, err)
	}
	// Let the pre-reset background refresh finish; it must NOT clobber v3-fresh.
	close(staleRelease)
	<-staleFinished
	time.Sleep(10 * time.Millisecond)
	if cur, ok := c.get("k"); !ok || cur != "v3-fresh" {
		t.Fatalf("BR4 pre-reset SWR clobbered cache: (%v, %v), want ('v3-fresh', true)", cur, ok)
	}

	// Past stale window: must synchronously reload instead of serving expired data.
	c.mu.Lock()
	e = c.entries["k"]
	e.at = time.Now().Add(-time.Second)
	c.entries["k"] = e
	c.mu.Unlock()

	v, err = c.do(ctx, "k", func(context.Context) (any, error) { return "v4-sync", nil })
	if err != nil || v != "v4-sync" {
		t.Fatalf("BR4 past-stale load = (%v, %v), want ('v4-sync', nil)", v, err)
	}
	_ = fmt.Sprint
}
