package platform

// Podcast Slice 4a: the unfiltered clip read's access-policy check, the front
// scan's cap log, and the per-feed clip-yield posterior. Ways it can fail,
// written before the code:
//   AF1. The unfiltered clip read shows a clip of a story whose LATEST version's
//        access policy keeps it off public routes.
//   AF2. It shows a clip of a publication that has no version, or errors the
//        whole read because of it.
//   AF3. The check drops public stories.
//   AF4. The full-walk cap log says "found 0/0 requested routes" when no routes
//        were requested.
//   Y1. p_clip_yield is not (yielding + alpha) / (trials + alpha + beta), or
//        recent episodes do not weigh more than old ones.
//   Y2. A transcript too new to have been matched counts as a failure; a
//        clipped episode that new is not counted as a success.
//   Y3. A feed transcribed often with no clips ranks at or above an unseen feed,
//        or a yielding feed does not rank above an unseen one.
//   Y4. With no clip anywhere in the evidence, transcribed feeds are punished
//        for it (no evidence must leave every feed at the prior).
//   Y5. A subscribed (unfeatured) feed's URL reaches the yield table or the log.
//   Y6. Telemetry is logged on every ranking, or omits build ms and counts.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"strings"
	"testing"
	"time"
)

func TestAF1_AF2_AF3_UnfilteredClipsHonorLatestVersionAccessPolicy(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	feed := "https://feeds.example.test/af.xml"
	listFeeds(t, f, feed)
	ep := podcastFixtureEpisode("af-1", 900)
	ep.FeedURL = feed
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{ep}); err != nil {
		t.Fatal(err)
	}
	epID := PodcastEpisodeID(feed, "af-1")
	seedTranscript(t, f, epID, 900, "the bridge reopened today", nil)

	routes := map[string]string{}
	for i, doc := range []string{"doc-af-public", "doc-af-private", "doc-af-noversion"} {
		resp := publishStoryRevision(t, f.svc, doc, 1, "Story "+doc, "Body paragraph.", nil)
		routes[doc] = resp.RoutePath
		start := float64(10 + 40*i)
		if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{StoryRoute: resp.RoutePath, EpisodeID: epID, Start: start, End: start + 30, Quote: "the bridge reopened", Support: 0.8}}); err != nil {
			t.Fatal(err)
		}
	}
	og := f.svc.ogStore()
	// A later version of doc-af-private goes private: the latest one decides.
	v2 := publishStoryRevision(t, f.svc, "doc-af-private", 2, "Story v2", "Body two.", nil)
	_ = v2
	identPriv, err := publicationIdentityFor("paper-owner", "doc-af-private")
	if err != nil {
		t.Fatal(err)
	}
	versions, err := publishedVersions(ctx, og, identPriv.CanonicalID)
	if err != nil || len(versions) != 2 {
		t.Fatalf("versions = %v %v", versions, err)
	}
	edges, err := og.ListEdgesByKind(ctx, versions[len(versions)-1].CanonicalID, "has_manifest")
	if err != nil || len(edges) == 0 {
		t.Fatalf("manifest edges: %v %v", edges, err)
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
	// Bodies over 1 KiB live in the CAS: drop the ref so the edit is read.
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET body = ?, body_ref = '' WHERE canonical_id = ?`, raw, edges[0].ToID); err != nil {
		t.Fatal(err)
	}
	if m, err := f.svc.frontManifest(ctx, og, versions[len(versions)-1].CanonicalID); err != nil || publicationAccessPolicyAllowsPublicRoute(m.AccessPolicy) {
		t.Fatalf("setup: latest manifest still public: %s %v", m.AccessPolicy, err)
	}
	identNone, err := publicationIdentityFor("paper-owner", "doc-af-noversion")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`DELETE FROM og_edges WHERE from_id = ? AND kind = 'has_version'`, identNone.CanonicalID); err != nil {
		t.Fatal(err)
	}

	got, err := f.svc.recentPodcastStoryRoutes(ctx, PodcastClipsDefaultWindow)
	if err != nil {
		t.Fatalf("AF2 routes: %v", err)
	}
	seen := map[string]bool{}
	for _, r := range got {
		seen[r] = true
	}
	if !seen[routes["doc-af-public"]] || seen[routes["doc-af-private"]] || seen[routes["doc-af-noversion"]] {
		t.Fatalf("AF1-AF3 routes = %v (public %s private %s noversion %s)", got, routes["doc-af-public"], routes["doc-af-private"], routes["doc-af-noversion"])
	}
	f.svc.podcastCache.reset()
	resp, err := f.svc.ListPodcastClips(ctx, nil, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	clipRoutes := map[string]bool{}
	for _, c := range resp.Clips {
		clipRoutes[c.Story.Route] = true
	}
	if !clipRoutes[routes["doc-af-public"]] || clipRoutes[routes["doc-af-private"]] || clipRoutes[routes["doc-af-noversion"]] {
		t.Fatalf("AF1-AF3 clip routes = %v", clipRoutes)
	}
}

func podcastCaptureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	prevW, prevF := log.Writer(), log.Flags()
	log.SetOutput(buf)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(prevW); log.SetFlags(prevF) })
	return buf
}

func TestAF4_FullWalkCapLogNamesStoriesNotRequestedRoutes(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	seedManyFrontStories(t, f, 8, time.Now().UTC().Truncate(time.Second).Add(-time.Minute), time.Minute)
	origBatch, origMax := podcastFrontBatchSize, podcastRecentFrontScanMax
	defer func() { podcastFrontBatchSize, podcastRecentFrontScanMax = origBatch, origMax }()
	podcastFrontBatchSize, podcastRecentFrontScanMax = 2, 4
	buf := podcastCaptureLog(t)
	if _, err := f.svc.recentPodcastStories(ctx, 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); strings.Contains(got, "requested routes") || !strings.Contains(got, "stories kept") {
		t.Fatalf("AF4 log = %q", got)
	}
}

func TestY1_Y2_PosteriorWeighsRecencyAndSkipsUnmatched(t *testing.T) {
	now := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	trials := []podcastYieldTrial{
		{feed: "a", at: now.Add(-24 * time.Hour), clipped: true},   // weight 0.5
		{feed: "a", at: now.Add(-48 * time.Hour), clipped: false},  // weight 0.25
		{feed: "a", at: now.Add(-5 * time.Minute), clipped: false}, // too new to judge
		{feed: "b", at: now.Add(-5 * time.Minute), clipped: true},  // counts, weight ~1
	}
	got := podcastClipYield(trials, now)
	wantA := (0.5 + podcastYieldAlpha) / (0.75 + podcastYieldAlpha + podcastYieldBeta)
	if math.Abs(got["a"].p-wantA) > 1e-9 || math.Abs(got["a"].trials-0.75) > 1e-9 {
		t.Fatalf("Y1 a = %+v, want p=%.4f trials=0.75", got["a"], wantA)
	}
	if got["b"].p <= podcastYieldPrior() {
		t.Fatalf("Y2 b = %+v, want above the prior", got["b"])
	}
}

func TestY3_Y4_ScoreFollowsPosterior(t *testing.T) {
	now := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	mk := func(feed string, clipped bool, n int) []podcastYieldTrial {
		var out []podcastYieldTrial
		for i := 0; i < n; i++ {
			out = append(out, podcastYieldTrial{feed: feed, at: now.Add(-time.Duration(i+1) * time.Hour), clipped: clipped})
		}
		return out
	}
	snap := podcastPrioritySnapshot{feedYield: podcastClipYield(append(mk("yes", true, 5), mk("no", false, 10)...), now)}
	ep := PodcastEpisode{Title: "x", Published: now.Add(-time.Hour), DurationSeconds: 1800}
	yes := scorePendingPodcastEpisode(ep, "yes", now, snap)
	unseen := scorePendingPodcastEpisode(ep, "unseen", now, snap)
	no := scorePendingPodcastEpisode(ep, "no", now, snap)
	if !(yes > unseen && unseen > no) {
		t.Fatalf("Y3 yes=%.3f unseen=%.3f no=%.3f", yes, unseen, no)
	}
	if got := podcastClipYield(append(mk("a", false, 4), mk("b", false, 1)...), now); len(got) != 0 {
		t.Fatalf("Y4 no clips anywhere gave %+v, want none", got)
	}
}

func TestY5_Y6_SnapshotCountsFeaturedOnlyAndLogsPeriodically(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	frontPage, err := f.svc.ListFrontStories(ctx, 10, "")
	if err != nil || len(frontPage.Stories) == 0 {
		t.Fatal("missing front story")
	}
	feat := "https://y-feat.example.test/f.xml"
	quiet := "https://y-quiet.example.test/f.xml"
	sub := "https://y-private-follow.example.test/f.xml"
	listFeeds(t, f, feat, quiet)
	reportAccount(t, f, "acct-y", accountFeedsReq(sub))
	var eps []PodcastEpisodeIn
	for i, u := range []string{feat, quiet, sub} {
		e := podcastFixtureEpisode(fmt.Sprintf("y-%d", i), 600)
		e.FeedURL, e.Published = u, now.Add(-4*time.Hour).Format(time.RFC3339)
		eps = append(eps, e)
	}
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, eps); err != nil {
		t.Fatal(err)
	}
	for i, u := range []string{feat, quiet, sub} {
		seedTranscript(t, f, PodcastEpisodeID(u, fmt.Sprintf("y-%d", i)), 600, "harbor shipping delays continue", nil)
	}
	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: frontPage.Stories[0].Route.Bare, EpisodeID: PodcastEpisodeID(feat, "y-0"),
		Start: 0, End: 60, Quote: "harbor shipping delays continue", Support: 0.9,
	}}); err != nil {
		t.Fatal(err)
	}
	// Both unclipped transcripts are old enough to be judged.
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET updated_at = ? WHERE object_kind = 'choir.podcast_transcript'`, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	clock := now
	f.svc.podcastClaimClock = func() time.Time { return clock }
	f.svc.podcastPriority.reset()
	buf := podcastCaptureLog(t)
	snap := f.svc.podcastPrioritySnapshot(ctx, f.svc.ogStore())
	featN, _ := NormalizeFeedURL(feat)
	quietN, _ := NormalizeFeedURL(quiet)
	subN, _ := NormalizeFeedURL(sub)
	if _, ok := snap.feedYield[subN]; ok {
		t.Fatalf("Y5 subscribed feed in yield table: %+v", snap.feedYield)
	}
	if snap.feedYield[featN].p <= podcastYieldPrior() || snap.feedYield[quietN].p >= podcastYieldPrior() {
		t.Fatalf("Y3 feat=%+v quiet=%+v", snap.feedYield[featN], snap.feedYield[quietN])
	}
	got := buf.String()
	if strings.Contains(got, "y-private-follow") || !strings.Contains(got, "build_ms=") || !strings.Contains(got, "trials=") || !strings.Contains(got, "p_clip_yield") {
		t.Fatalf("Y5/Y6 telemetry = %q", got)
	}
	// A reset (a new clip put) rebuilds but does not log again inside the period.
	buf.Reset()
	f.svc.podcastPriority.reset()
	_ = f.svc.podcastPrioritySnapshot(ctx, f.svc.ogStore())
	if strings.Contains(buf.String(), "p_clip_yield") {
		t.Fatalf("Y6 logged twice inside the period: %q", buf.String())
	}
	clock = clock.Add(podcastPriorityLogEvery + time.Second)
	_ = f.svc.podcastPrioritySnapshot(ctx, f.svc.ogStore())
	if !strings.Contains(buf.String(), "p_clip_yield") {
		t.Fatalf("Y6 no log after the period: %q", buf.String())
	}
}
