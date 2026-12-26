package platform

// Failure list for podcast front window pagination and batched clip reads,
// written before the implementation:
//
//   FW1. With >100 published auto stories (spanning >=2 front pages),
//        PutPodcastClips rejects a clip for a story on page 2, or unfiltered
//        ListPodcastClips omits that clip while returning page-1 clips.
//   FW2. ListPodcastClips keeps paginating past stories older than
//        PodcastClipsDefaultWindow (168h) or returns clips for stories outside
//        the 168h window.
//   FW3. Batched loadClipsForRoutes disagrees with storyClips on route order,
//        stable-first / Support-desc order, podcastClipsPerStory cap (6),
//        featured-feed filtering, or tombstoned clips / missing episodes.
//   FW4. PutPodcastClips accepts a clip for an opinion piece or a route not on
//        the front list.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setFrontStoryTime(t *testing.T, store *Store, ownerID, doc string, at time.Time) {
	t.Helper()
	ident, err := publicationIdentityFor(ownerID, doc)
	if err != nil {
		t.Fatalf("identity: %v", err)
	}
	var rawMeta string
	if err := store.corpus().QueryRow(`SELECT metadata FROM og_objects WHERE canonical_id = ?`, ident.CanonicalID).Scan(&rawMeta); err != nil {
		t.Fatalf("select metadata: %v", err)
	}
	meta := map[string]any{}
	if err := json.Unmarshal([]byte(rawMeta), &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	meta["front_updated_at"] = at.UTC().Format(time.RFC3339Nano)
	updatedMeta, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	if _, err := store.corpus().Exec(`UPDATE og_objects SET updated_at = ?, metadata = ? WHERE canonical_id = ?`, at.UTC(), string(updatedMeta), ident.CanonicalID); err != nil {
		t.Fatalf("set updated_at/front_updated_at: %v", err)
	}
}

func seedManyFrontStories(t *testing.T, f frontFixture, count int, baseTime time.Time, step time.Duration) []string {
	t.Helper()
	routes := make([]string, count)
	for i := 0; i < count; i++ {
		doc := fmt.Sprintf("doc-fw-%03d", i)
		resp := publishStoryRevision(t, f.svc, doc, 1, fmt.Sprintf("Story %03d", i), "Body paragraph.", nil)
		// i=0 is newest, i=count-1 is oldest.
		setFrontStoryTime(t, f.store, "paper-owner", doc, baseTime.Add(-time.Duration(i)*step))
		routes[i] = resp.RoutePath
	}
	return routes
}

func TestPodcastFrontWindowPaginationAcrossPages(t *testing.T) { // FW1, FW2, FW4
	if PodcastClipsDefaultWindow != 168*time.Hour {
		t.Fatal("expected seven days of clips")
	}
	f := newFrontFixture(t)
	ctx := context.Background()
	feedURL := "https://feeds.example.test/fw.xml"
	listFeeds(t, f, feedURL)
	if _, _, _, err := recordFeatured(f, ctx, []PodcastEpisodeIn{{
		FeedURL: feedURL, GUID: "fw-ep1", Show: "FW Show", Title: "Episode 1",
		Published: time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339), DurationSeconds: 900,
		EnclosureURL: "https://cdn.example.test/fw-ep1.mp3",
	}}); err != nil {
		t.Fatal(err)
	}
	epID := PodcastEpisodeID(feedURL, "fw-ep1")
	seedTranscript(t, f, epID, 900, "the bridge reopened today", nil)

	// 125 recent stories across 2 front pages (i=0 newest .. i=124 oldest),
	// spaced 10 minutes apart so all 125 sit inside the 168h window.
	now := time.Now().UTC().Truncate(time.Second)
	routes := seedManyFrontStories(t, f, 125, now.Add(-time.Minute), 10*time.Minute)
	page1Route := routes[2]
	page2Route := routes[115]

	// Add 10 older stories well past the 168h clip window.
	oldBase := now.Add(-192 * time.Hour)
	oldRoutes := make([]string, 10)
	for i := 0; i < 10; i++ {
		doc := fmt.Sprintf("doc-fw-old-%02d", i)
		resp := publishStoryRevision(t, f.svc, doc, 1, fmt.Sprintf("Old %02d", i), "Old body.", nil)
		setFrontStoryTime(t, f.store, "paper-owner", doc, oldBase.Add(-time.Duration(i)*time.Minute))
		oldRoutes[i] = resp.RoutePath
	}

	// FW1: PutPodcastClips accepts clips on page 1, page 2, and a 192h story (within 30d).
	if n, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{
		{StoryRoute: page1Route, EpisodeID: epID, Start: 10, End: 40, Quote: "the bridge reopened", Support: 0.8},
		{StoryRoute: page2Route, EpisodeID: epID, Start: 50, End: 80, Quote: "the bridge reopened", Support: 0.9},
		{StoryRoute: oldRoutes[0], EpisodeID: epID, Start: 90, End: 120, Quote: "the bridge reopened", Support: 0.7},
	}); err != nil || n != 3 {
		t.Fatalf("PutPodcastClips across pages: n=%d err=%v, want 3, nil", n, err)
	}

	// FW1 + FW2: unfiltered ListPodcastClips returns page-1 and page-2 clips, omits the 192h clip.
	f.svc.podcastCache.reset()
	got, err := f.svc.ListPodcastClips(ctx, nil, nil, 0)
	if err != nil {
		t.Fatalf("ListPodcastClips: %v", err)
	}
	found := map[string]bool{}
	for _, c := range got.Clips {
		found[c.Story.Route] = true
	}
	if !found[page1Route] || !found[page2Route] {
		t.Fatalf("ListPodcastClips missing recent clips: page1=%v page2=%v (got %d clips)", found[page1Route], found[page2Route], len(got.Clips))
	}
	if found[oldRoutes[0]] {
		t.Fatalf("ListPodcastClips leaked out-of-window (192h) clip %s", oldRoutes[0])
	}

	// FW2: recentPodcastStories stops at the 168h boundary (125 seeded + 3 from newFrontFixture, excluding the 10 at 192h).
	inWindow, err := f.svc.recentPodcastStories(ctx, PodcastClipsDefaultWindow)
	if err != nil {
		t.Fatalf("recentPodcastStories: %v", err)
	}
	if len(inWindow) != 128 {
		t.Fatalf("recentPodcastStories(168h) len=%d, want 128", len(inWindow))
	}

	// FW4: opinion pieces and unknown routes are still rejected.
	oped, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID:          "reader-1",
		SourceDocID:      "doc-fw-oped",
		SourceRevisionID: "doc-fw-oped-rev-1",
		RevisionNumber:   1,
		Title:            "Opinion piece",
		Content:          "Essay.",
		RequestedBy:      "reader-1",
		PublishMode:      PublishModeOpinion,
		AuthorLabel:      "Editorial Desk",
	})
	if err != nil {
		t.Fatalf("publish opinion: %v", err)
	}
	for name, badRoute := range map[string]string{
		"blank":   "  ",
		"opinion": oped.RoutePath,
		"missing": "/pub/texture/does-not-exist",
	} {
		if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{
			{StoryRoute: badRoute, EpisodeID: epID, Start: 10, End: 40, Quote: "the bridge reopened", Support: 0.8},
		}); !errors.Is(err, ErrPodcastInvalid) {
			t.Fatalf("PutPodcastClips(%s): err=%v, want ErrPodcastInvalid", name, err)
		}
	}
	if empty, err := f.svc.recentPodcastStoriesFor(ctx, 30*24*time.Hour, map[string]bool{}); err != nil || len(empty) != 0 {
		t.Fatalf("recentPodcastStoriesFor(non-nil empty) = (%+v, %v), want empty, nil", empty, err)
	}
}

func TestPodcastLoadClipsForRoutesOrderingCapAndFiltering(t *testing.T) { // FW3
	f := newFrontFixture(t)
	ctx := context.Background()
	stableFeed := "https://feeds.example.test/stable.xml"
	unstableFeed := "https://feeds.example.test/unstable.xml"
	unfeaturedFeed := "https://feeds.example.test/unfeatured.xml"
	listFeeds(t, f, stableFeed, unstableFeed, unfeaturedFeed)

	pub := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	if _, _, _, err := recordFeatured(f, ctx, []PodcastEpisodeIn{
		{FeedURL: stableFeed, GUID: "s1", Show: "Stable", Title: "Stable Ep", Published: pub, DurationSeconds: 900, EnclosureURL: "https://cdn.example.test/s1.mp3"},
		{FeedURL: unstableFeed, GUID: "u1", Show: "Unstable", Title: "Unstable Ep", Published: pub, DurationSeconds: 900, EnclosureURL: "https://cdn.example.test/u1.mp3"},
		{FeedURL: unfeaturedFeed, GUID: "x1", Show: "Unfeatured", Title: "Unfeatured Ep", Published: pub, DurationSeconds: 900, EnclosureURL: "https://cdn.example.test/x1.mp3"},
	}); err != nil {
		t.Fatal(err)
	}
	stableID := PodcastEpisodeID(stableFeed, "s1")
	unstableID := PodcastEpisodeID(unstableFeed, "u1")
	unfeaturedID := PodcastEpisodeID(unfeaturedFeed, "x1")
	stableTrue := true
	stableFalse := false
	for _, ep := range []struct {
		id     string
		stable *bool
	}{{stableID, &stableTrue}, {unstableID, &stableFalse}, {unfeaturedID, &stableTrue}} {
		if _, _, err := f.svc.PutPodcastTranscript(ctx, PodcastTranscript{
			EpisodeID: ep.id, Engine: "test", AudioSeconds: 900, StableFile: ep.stable,
			Segments: []PodcastSegment{
				{Start: 0, End: 890, Text: "the harbor reopened after winter repairs"},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}

	harbor, bridge := f.routes["doc-harbor"], f.routes["doc-bridge"]
	// Put 7 clips on harbor (6 unstable with high support, 1 stable with lower support),
	// 1 unfeatured clip, and 1 clip on bridge.
	batch := []PodcastClipIn{
		{StoryRoute: harbor, EpisodeID: stableID, Start: 10, End: 40, Quote: "the harbor reopened", Support: 0.4},
		{StoryRoute: harbor, EpisodeID: unstableID, Start: 10, End: 40, Quote: "the harbor reopened", Support: 0.99},
		{StoryRoute: harbor, EpisodeID: unstableID, Start: 60, End: 90, Quote: "the harbor reopened", Support: 0.95},
		{StoryRoute: harbor, EpisodeID: unstableID, Start: 110, End: 140, Quote: "the harbor reopened", Support: 0.90},
		{StoryRoute: harbor, EpisodeID: unstableID, Start: 160, End: 190, Quote: "the harbor reopened", Support: 0.85},
		{StoryRoute: harbor, EpisodeID: unstableID, Start: 210, End: 240, Quote: "the harbor reopened", Support: 0.80},
		{StoryRoute: harbor, EpisodeID: unstableID, Start: 260, End: 290, Quote: "the harbor reopened", Support: 0.75},
		{StoryRoute: harbor, EpisodeID: unfeaturedID, Start: 10, End: 40, Quote: "the harbor reopened", Support: 1.0},
		{StoryRoute: bridge, EpisodeID: stableID, Start: 100, End: 130, Quote: "the harbor reopened", Support: 0.6},
	}
	if n, err := f.svc.PutPodcastClips(ctx, batch); err != nil || n != len(batch) {
		t.Fatalf("PutPodcastClips: n=%d err=%v, want %d, nil", n, err, len(batch))
	}
	// Delist unfeaturedFeed so its clip must be filtered out on read.
	if _, err := f.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: unfeaturedFeed, Title: "Unfeatured"}}, false); err != nil {
		t.Fatal(err)
	}
	// Prune the highest-support unstable clip to verify tombstoned clips are skipped.
	deadID := podcastClipID(harbor, unstableID, 10)
	if n, err := f.svc.PrunePodcastClips(ctx, []PodcastClipPruneIn{{ClipID: deadID, StatusCode: 404}}); err != nil || n != 1 {
		t.Fatalf("PrunePodcastClips: n=%d err=%v", n, err)
	}
	f.svc.podcastCache.reset()

	// Ask in explicit order [bridge, harbor].
	resp, err := f.svc.ListPodcastClips(ctx, []string{bridge, harbor}, nil, 0)
	if err != nil {
		t.Fatalf("ListPodcastClips: %v", err)
	}
	if len(resp.Clips) != 7 {
		t.Fatalf("got %d clips, want 7 (1 bridge + 6 harbor)", len(resp.Clips))
	}
	if resp.Clips[0].Story.Route != bridge {
		t.Fatalf("first clip route = %s, want bridge %s", resp.Clips[0].Story.Route, bridge)
	}
	// On harbor: stable clip (support 0.4) must sort before unstable clips (0.95..0.75),
	// unfeatured clip and pruned clip must be excluded, and total capped at 6.
	if resp.Clips[1].Story.Route != harbor || resp.Clips[1].Show != "Stable" {
		t.Fatalf("first harbor clip = (%s, %s), want (harbor, Stable)", resp.Clips[1].Story.Route, resp.Clips[1].Show)
	}
	wantSupports := []float64{0.95, 0.90, 0.85, 0.80, 0.75}
	for i, want := range wantSupports {
		got := resp.Clips[2+i]
		if got.Story.Route != harbor || got.Show != "Unstable" || got.Support != want {
			t.Fatalf("harbor clip %d = (%s, %s, %.2f), want (harbor, Unstable, %.2f)", i+1, got.Story.Route, got.Show, got.Support, want)
		}
		if got.ClipID == deadID {
			t.Fatalf("tombstoned clip %s leaked into public read", deadID)
		}
	}

	// Missing/tombstoned episode object must be skipped cleanly without error.
	stableEpCanonical, err := podcastCanonical(ogKindPodcastEpisode, stableID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, stableEpCanonical); err != nil {
		t.Fatal(err)
	}
	f.svc.podcastCache.reset()
	afterMissing, err := f.svc.ListPodcastClips(ctx, []string{bridge, harbor}, nil, 0)
	if err != nil {
		t.Fatalf("ListPodcastClips with missing episode: %v", err)
	}
	if len(afterMissing.Clips) != 5 {
		t.Fatalf("after tombstoning Stable episode: got %d clips, want 5", len(afterMissing.Clips))
	}
	for _, c := range afterMissing.Clips {
		if c.Show == "Stable" {
			t.Fatalf("clip from tombstoned episode leaked: %+v", c)
		}
	}
}

func TestPodcastFrontBatchEarlyExitScanCapAndNeedRoutes(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	// 45 recent stories (plus 3 from newFrontFixture = 48 inside 168h) and 25 old stories at 192h.
	recentRoutes := seedManyFrontStories(t, f, 45, now.Add(-time.Minute), 10*time.Minute)
	oldBase := now.Add(-192 * time.Hour)
	for i := 0; i < 25; i++ {
		doc := fmt.Sprintf("doc-fw-cap-old-%02d", i)
		publishStoryRevision(t, f.svc, doc, 1, fmt.Sprintf("Cap Old %02d", i), "Old.", nil)
		setFrontStoryTime(t, f.store, "paper-owner", doc, oldBase.Add(-time.Duration(i)*time.Minute))
	}

	origBatch, origMax := podcastFrontBatchSize, podcastRecentFrontScanMax
	defer func() {
		podcastFrontBatchSize, podcastRecentFrontScanMax = origBatch, origMax
	}()

	// 1. Multi-batch early exit at 168h cutoff.
	podcastFrontBatchSize = 20
	podcastRecentFrontScanMax = 200
	gotRoutes, err := f.svc.recentPodcastStoryRoutes(ctx, PodcastClipsDefaultWindow)
	if err != nil {
		t.Fatalf("recentPodcastStoryRoutes: %v", err)
	}
	if len(gotRoutes) != 48 {
		t.Fatalf("recentPodcastStoryRoutes len=%d, want 48", len(gotRoutes))
	}

	// 2. Safety cap bounds scanned rows.
	podcastFrontBatchSize = 15
	podcastRecentFrontScanMax = 30
	cappedRoutes, err := f.svc.recentPodcastStoryRoutes(ctx, PodcastClipsDefaultWindow)
	if err != nil {
		t.Fatalf("capped recentPodcastStoryRoutes: %v", err)
	}
	if len(cappedRoutes) != 30 {
		t.Fatalf("capped recentPodcastStoryRoutes len=%d, want 30", len(cappedRoutes))
	}

	// 3. needRoutes early stop finds a page-1 route even under a tight scan cap,
	//    and finds a deeper route once scan cap allows it.
	podcastFrontBatchSize = 5
	podcastRecentFrontScanMax = 10
	found, err := f.svc.recentPodcastStoriesFor(ctx, 30*24*time.Hour, map[string]bool{recentRoutes[2]: true})
	if err != nil {
		t.Fatalf("needRoutes page-1: %v", err)
	}
	if len(found) != 1 || found[0].Route != recentRoutes[2] {
		t.Fatalf("needRoutes page-1 = %+v, want [%s]", found, recentRoutes[2])
	}
	notReached, err := f.svc.recentPodcastStoriesFor(ctx, 30*24*time.Hour, map[string]bool{recentRoutes[25]: true})
	if err != nil {
		t.Fatalf("needRoutes beyond cap: %v", err)
	}
	if len(notReached) != 0 {
		t.Fatalf("needRoutes beyond cap = %+v, want empty", notReached)
	}
	podcastRecentFrontScanMax = 50
	foundDeep, err := f.svc.recentPodcastStoriesFor(ctx, 30*24*time.Hour, map[string]bool{recentRoutes[25]: true})
	if err != nil {
		t.Fatalf("needRoutes deep: %v", err)
	}
	if len(foundDeep) != 1 || foundDeep[0].Route != recentRoutes[25] {
		t.Fatalf("needRoutes deep = %+v, want [%s]", foundDeep, recentRoutes[25])
	}
}

func TestPodcastReadCacheSingleflightAndResetFence(t *testing.T) {
	var cache podcastReadCache
	ctx := context.Background()

	// 1. Concurrent misses coalesce into one loader call.
	var sfCalls atomic.Int32
	sfStarted := make(chan struct{})
	sfRelease := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]any, 5)
	errs := make([]error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = cache.do(ctx, "single", func(context.Context) (any, error) {
				if sfCalls.Add(1) == 1 {
					close(sfStarted)
					<-sfRelease
				}
				return "shared", nil
			})
		}(i)
	}
	<-sfStarted
	close(sfRelease)
	wg.Wait()
	if sfCalls.Load() != 1 {
		t.Fatalf("singleflight calls = %d, want 1", sfCalls.Load())
	}
	for i := range results {
		if errs[i] != nil || results[i] != "shared" {
			t.Fatalf("caller %d = (%v, %v), want ('shared', nil)", i, results[i], errs[i])
		}
	}

	// 2. Leader cancellation returns context.Canceled without failing a healthy follower.
	var lcCalls atomic.Int32
	lcStarted := make(chan struct{})
	lcRelease := make(chan struct{})
	leaderCtx, cancelLeader := context.WithCancel(ctx)
	var leaderErr, followerErr error
	var followerVal any
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, leaderErr = cache.do(leaderCtx, "leader-cancel", func(loadCtx context.Context) (any, error) {
			lcCalls.Add(1)
			close(lcStarted)
			<-lcRelease
			if err := loadCtx.Err(); err != nil {
				return nil, err
			}
			return "loaded", nil
		})
	}()
	<-lcStarted
	go func() {
		defer wg.Done()
		followerVal, followerErr = cache.do(ctx, "leader-cancel", func(context.Context) (any, error) {
			lcCalls.Add(1)
			return "unexpected-second-load", nil
		})
	}()
	// Give the follower a moment to attach to the in-flight call, then cancel leader.
	time.Sleep(15 * time.Millisecond)
	cancelLeader()
	time.Sleep(15 * time.Millisecond)
	close(lcRelease)
	wg.Wait()
	if !errors.Is(leaderErr, context.Canceled) {
		t.Fatalf("leader err = %v, want context.Canceled", leaderErr)
	}
	if followerErr != nil || followerVal != "loaded" || lcCalls.Load() != 1 {
		t.Fatalf("follower = (%v, %v) calls=%d, want ('loaded', nil, 1)", followerVal, followerErr, lcCalls.Load())
	}
	if cachedVal, hit := cache.get("leader-cancel"); !hit || cachedVal != "loaded" {
		t.Fatalf("cache after leader cancel = (%v, %v), want ('loaded', true)", cachedVal, hit)
	}

	// 3. Mid-flight reset fences the in-flight loader AND isolates post-reset callers
	//    arriving before the pre-reset loader finishes.
	var fenceCalls atomic.Int32
	fenceStarted := make(chan struct{})
	fenceRelease := make(chan struct{})
	var gotStale any
	var staleErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		gotStale, staleErr = cache.do(ctx, "fence", func(context.Context) (any, error) {
			fenceCalls.Add(1)
			close(fenceStarted)
			<-fenceRelease
			return "stale", nil
		})
	}()
	<-fenceStarted
	cache.reset()
	// Caller B arrives while caller A is still blocked on fenceRelease.
	fresh, err := cache.do(ctx, "fence", func(context.Context) (any, error) {
		fenceCalls.Add(1)
		return "fresh", nil
	})
	if err != nil || fresh != "fresh" || fenceCalls.Load() != 2 {
		t.Fatalf("post-reset caller B = (%v, %v) calls=%d, want ('fresh', nil, 2)", fresh, err, fenceCalls.Load())
	}
	close(fenceRelease)
	wg.Wait()
	if staleErr != nil || gotStale != "stale" {
		t.Fatalf("in-flight caller A = (%v, %v), want ('stale', nil)", gotStale, staleErr)
	}
	if cachedVal, hit := cache.get("fence"); !hit || cachedVal != "fresh" {
		t.Fatalf("cache after pre-reset loader finished = (%v, %v), want ('fresh', true)", cachedVal, hit)
	}
}
