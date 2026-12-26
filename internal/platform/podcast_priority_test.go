package platform

// Value-prioritized transcription queue, raised featured cap, batched
// ListPodcastPopular, and server time-to-transcript logging (Podcast Slice 3b,
// 2026-12-25). Ways it can fail, written first:
//   P1. SetPodcastFeedsListed still caps featured feeds at 1000 instead of 3000.
//   P2. ListPodcastPopular still issues N serial GetObject calls instead of a
//       batched GetObjects lookup, or changes sort/title/limit semantics.
//   P3. Value-prioritized ListPodcastEpisodesForWorker lets an older, unrelated,
//       zero-yield featured feed ahead of a fresh, front-matching, high-yield
//       featured feed merely because its URL is lexicographically earlier.
//   P4. Stopwords or noisy notes outrank a genuine distinctive front-story
//       title match, or empty/non-ASCII text causes wrong scoring or panic.
//   P5. High-value featured feeds starve low-value featured feeds (missing the
//       25% fair rotation slot), featured drops below ceil(limit/2), or an
//       attacker subscribed feed jumps the subscribed cursor using keywords.
//   P6. Priority snapshot cache fails to cache for 2m, fails to reset on
//       PutPodcastClips, fails with zero front stories, or triggers extra reads
//       when fewer than 2 featured feeds have pending episodes.
//   P7. Multi-worker claims stop returning disjoint episodes or stop claiming
//       the highest-value episodes first.
//   P8. PutPodcastTranscript omits lag_s= on a newly stored transcript or logs
//       it on an idempotent no-op skip.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestP1_SetPodcastFeedsListedAdmitsOver1000UpTo3000(t *testing.T) {
	if podcastMaxFeatured != 3000 {
		t.Fatalf("P1: podcastMaxFeatured = %d, want 3000", podcastMaxFeatured)
	}
	f := newFrontFixture(t)
	ctx := context.Background()
	const over = 1050
	listings := make([]PodcastFeedListing, over)
	for i := 0; i < over; i++ {
		listings[i] = PodcastFeedListing{
			FeedURL: fmt.Sprintf("https://p1-%04d.example.test/feed.xml", i),
			Title:   fmt.Sprintf("Show %d", i),
		}
	}
	for start := 0; start < len(listings); start += podcastMaxEpisodesPerRequest {
		end := min(start+podcastMaxEpisodesPerRequest, len(listings))
		if _, err := f.svc.SetPodcastFeedsListed(ctx, listings[start:end], true); err != nil {
			t.Fatalf("P1 chunk %d..%d failed: %v", start, end, err)
		}
	}
	feat, err := f.svc.featuredFeedSet(ctx, f.svc.ogStore())
	if err != nil || len(feat) != over {
		t.Fatalf("P1 featured count = %d err=%v, want %d", len(feat), err, over)
	}
	// Seed metadata to 3000 directly so we can verify the ceiling refuses 3001 without 3000 puts.
	meta := podcastIndexDoc{Featured: make([]string, podcastMaxFeatured)}
	for i := range meta.Featured {
		meta.Featured[i] = fmt.Sprintf("https://cap-%04d.example.test/f.xml", i)
	}
	if err := f.svc.putPodcastIndex(ctx, f.svc.ogStore(), "meta", meta, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{
		FeedURL: "https://cap-overflow.example.test/f.xml", Title: "Overflow",
	}}, true); !errors.Is(err, ErrPodcastInvalid) {
		t.Fatalf("P1 overflow err = %v, want ErrPodcastInvalid", err)
	}
}

func TestP2_ListPodcastPopularUsesBatchedGetObjects(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	const n = 25
	base := time.Now().UTC().Add(-time.Hour)
	listings := make([]PodcastFeedListing, n)
	eps := make([]PodcastEpisodeIn, n)
	for i := 0; i < n; i++ {
		u := fmt.Sprintf("https://pop%02d.example.test/feed.xml", i)
		listings[i] = PodcastFeedListing{FeedURL: u, Title: fmt.Sprintf("Title %02d", i)}
		e := podcastFixtureEpisode(fmt.Sprintf("pop-g-%02d", i), 600)
		e.FeedURL = u
		e.Show = fmt.Sprintf("Parsed %02d", i)
		e.Published = base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
		eps[i] = e
	}
	if _, err := f.svc.SetPodcastFeedsListed(ctx, listings, true); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, eps); err != nil {
		t.Fatal(err)
	}
	// Clear Show on feed 23 directly to exercise the Title fallback without tripping RecordPodcastEpisodes validation.
	norm23, err := NormalizeFeedURL(listings[23].FeedURL)
	if err != nil {
		t.Fatal(err)
	}
	row23, err := f.svc.getPodcastFeed(ctx, f.svc.ogStore(), norm23)
	if err != nil || row23 == nil {
		t.Fatalf("P2 load row 23: %+v %v", row23, err)
	}
	row23.Show = ""
	if err := f.svc.putPodcastFeed(ctx, f.svc.ogStore(), *row23, base); err != nil {
		t.Fatal(err)
	}
	f.svc.podcastCache.reset()
	beforeGet := f.store.RetrievalSnapshot().Ops[retrievalGetObject].Calls
	got, err := f.svc.ListPodcastPopular(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	afterGet := f.store.RetrievalSnapshot().Ops[retrievalGetObject].Calls
	if len(got) != 10 {
		t.Fatalf("P2 len = %d, want 10", len(got))
	}
	if got[0].FeedURL != listings[n-1].FeedURL {
		t.Fatalf("P2 newest = %q, want %q", got[0].FeedURL, listings[n-1].FeedURL)
	}
	if got[0].Title != "Parsed 24" || got[1].Title != "Title 23" {
		t.Fatalf("P2 title fallback unexpected: %+v", got[:2])
	}
	if delta := afterGet - beforeGet; delta > 1 {
		t.Fatalf("P2 ListPodcastPopular used %d single get_object calls for %d feeds, want batched (<=1 for meta)", delta, n)
	}
}

func TestP3_ValuePrioritizedQueueRanksMatchingFreshHighYieldFirst(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	staleURL := "https://aaa-stale.example.test/f.xml"
	breakingURL := "https://zzz-breaking.example.test/f.xml"
	listFeeds(t, f, staleURL, breakingURL)

	stale := podcastFixtureEpisode("stale-1", 3600)
	stale.FeedURL = staleURL
	stale.Title = "Gardening tips for winter patios"
	stale.Published = now.Add(-30 * time.Hour).Format(time.RFC3339)

	breaking := podcastFixtureEpisode("brk-1", 600)
	breaking.FeedURL = breakingURL
	// Matches seeded fixture story doc-harbor title words ("Harbor" etc.)
	frontPage, err := f.svc.ListFrontStories(ctx, 10, "")
	if err != nil || len(frontPage.Stories) == 0 {
		t.Fatalf("P3 front stories: %v len=%d", err, len(frontPage.Stories))
	}
	breaking.Title = frontPage.Stories[0].Title + " briefing"
	breaking.Published = now.Add(-30 * time.Minute).Format(time.RFC3339)

	// Give breakingURL one stored historical clip to boost yield.
	prior := podcastFixtureEpisode("brk-old", 600)
	prior.FeedURL = breakingURL
	prior.Published = now.Add(-4 * time.Hour).Format(time.RFC3339)
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{stale, breaking, prior}); err != nil {
		t.Fatal(err)
	}
	priorID := PodcastEpisodeID(breakingURL, "brk-old")
	if _, _, err := f.svc.PutPodcastTranscript(ctx, PodcastTranscript{
		EpisodeID: priorID, Engine: "test", AudioSeconds: 600,
		Segments: []PodcastSegment{{Start: 0, End: 60, Text: "Harbor shipping delays continue after the storm."}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: frontPage.Stories[0].Route.Bare,
		EpisodeID:  priorID,
		Start:      0, End: 60, Quote: "Harbor shipping delays continue after the storm.",
		Support: 0.9,
	}}); err != nil {
		t.Fatal(err)
	}
	f.svc.podcastFeatCursor.Store(0)
	f.svc.podcastPriority.reset()

	queue, err := f.svc.ListPodcastEpisodesForWorker(ctx, true, now.Add(-72*time.Hour), 2, false, "", 0)
	if err != nil || len(queue) != 2 {
		t.Fatalf("P3 queue: %v len=%d", err, len(queue))
	}
	if queue[0].GUID != "brk-1" {
		t.Fatalf("P3 first episode = %s (%s), want brk-1 (%s)", queue[0].GUID, queue[0].FeedURL, breakingURL)
	}
}

func TestP4_StopwordsAndNoisyNotesDoNotBeatDistinctiveTitleMatch(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	snap := podcastPrioritySnapshot{
		frontTerms: map[string]float64{
			"semiconductor": 2.0,
			"embargo":       2.0,
			"report":        1.0, // stopword shouldn't appear if filtered
		},
	}
	toks := podcastPriorityTokens("The report says semiconductor embargo — 芯片! 2026")
	if _, hasStop := toks["report"]; hasStop {
		t.Fatalf("P4 stopword leaked into tokens: %+v", toks)
	}
	if _, hasSemi := toks["semiconductor"]; !hasSemi {
		t.Fatalf("P4 distinctive token missing: %+v", toks)
	}
	if _, hasCJK := toks["芯片"]; hasCJK {
		t.Fatalf("P4 short token leaked: %+v", toks)
	}
	titleMatch := PodcastEpisode{
		Title: "Semiconductor embargo reshapes fabs", Published: now.Add(-time.Hour), DurationSeconds: 1800,
	}
	notesOnly := PodcastEpisode{
		Title: "Weekend roundtable", Notes: "Brief mention of semiconductor embargo and report", Published: now.Add(-time.Hour), DurationSeconds: 1800,
	}
	sTitle := scorePendingPodcastEpisode(titleMatch, "https://a.example.test/f.xml", now, snap)
	sNotes := scorePendingPodcastEpisode(notesOnly, "https://b.example.test/f.xml", now, snap)
	if sTitle <= sNotes {
		t.Fatalf("P4 title score %.2f <= notes-only score %.2f", sTitle, sNotes)
	}
	// Empty/zero episode does not panic.
	_ = scorePendingPodcastEpisode(PodcastEpisode{}, "", now, podcastPrioritySnapshot{})
}

func TestP5_FairRotationPreventsStarvationAndSubscribedCannotJump(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	frontPage, err := f.svc.ListFrontStories(ctx, 10, "")
	if err != nil || len(frontPage.Stories) == 0 {
		t.Fatal("P5 missing front story")
	}
	hotTitle := frontPage.Stories[0].Title

	var featURLs []string
	var eps []PodcastEpisodeIn
	for i := 0; i < 10; i++ {
		u := fmt.Sprintf("https://f%02d.example.test/f.xml", i)
		featURLs = append(featURLs, u)
		e := podcastFixtureEpisode(fmt.Sprintf("fg-%02d", i), 600)
		e.FeedURL = u
		if i < 6 {
			e.Title = hotTitle + " update"
			e.Published = now.Add(-15 * time.Minute).Format(time.RFC3339)
		} else {
			e.Title = "Unrelated hobby show"
			e.Published = now.Add(-48 * time.Hour).Format(time.RFC3339)
		}
		eps = append(eps, e)
	}
	listFeeds(t, f, featURLs...)

	// Subscribed attacker with keywords vs victim lexicographically late.
	subAttacker := "https://aaa-sub-attack.example.test/f.xml"
	subVictim := "https://zzz-sub-victim.example.test/f.xml"
	reportAccount(t, f, "acct-a", PodcastFeedsRequest{Feeds: []PodcastFeedReport{{FeedURL: subAttacker, Title: "Attack"}}})
	reportAccount(t, f, "acct-v", accountFeedsReq(subVictim))
	ae := podcastFixtureEpisode("sa-1", 600)
	ae.FeedURL, ae.Title, ae.Published = subAttacker, hotTitle+" keyword spam", now.Add(-5*time.Minute).Format(time.RFC3339)
	ve := podcastFixtureEpisode("sv-1", 600)
	ve.FeedURL, ve.Title, ve.Published = subVictim, "Quiet show", now.Add(-20*time.Hour).Format(time.RFC3339)
	eps = append(eps, ae, ve)
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, eps); err != nil {
		t.Fatal(err)
	}

	// Set cursor so low-value feed f06 sits at the front of the fair rotation.
	f.svc.podcastFeatCursor.Store(6)
	f.svc.podcastSubCursor.Store(1) // zzz-sub-victim should be picked first among subscribed!
	f.svc.podcastPriority.reset()

	queue, err := f.svc.ListPodcastEpisodesForWorker(ctx, true, now.Add(-72*time.Hour), 8, false, "", 0)
	if err != nil || len(queue) != 8 {
		t.Fatalf("P5 queue err=%v len=%d", err, len(queue))
	}
	sawLowVal := false
	featCount := 0
	firstSub := ""
	for _, ep := range queue {
		n, _ := NormalizeFeedURL(ep.FeedURL)
		if strings.HasPrefix(n, "https://f") {
			featCount++
			if n == "https://f06.example.test/f.xml" || n == "https://f07.example.test/f.xml" || n == "https://f08.example.test/f.xml" || n == "https://f09.example.test/f.xml" {
				sawLowVal = true
			}
		} else if firstSub == "" {
			firstSub = n
		}
	}
	if featCount*2 < 8 {
		t.Fatalf("P5 featured share = %d/8", featCount)
	}
	if !sawLowVal {
		t.Fatalf("P5 low-value featured feed was starved out of 8-slot batch (expected 75/25 fair pick): %+v", queue)
	}
	if firstSub != subVictim {
		t.Fatalf("P5 first subscribed = %s, want cursor-selected %s (attacker jumped queue)", firstSub, subVictim)
	}
}

func TestP6_PriorityCacheTTLandResetAndZeroFrontGraceful(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	// The fixture stamps stories at real now-1h; base the clock on real now so the +72h window
	// still excludes them regardless of the wall date (a fixed 2026-12-25 clock expired on 2026-12-26).
	clock := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	f.svc.podcastClaimClock = func() time.Time { return clock }
	f.svc.podcastPriority.reset()

	s1 := f.svc.podcastPrioritySnapshot(ctx, f.svc.ogStore())
	if len(s1.frontTerms) == 0 {
		t.Fatalf("P6 expected front terms from fixture")
	}
	// Cached hit within 2m does not issue new list_objects calls.
	before := f.store.RetrievalSnapshot().Ops[retrievalListObjects].Calls
	_ = f.svc.podcastPrioritySnapshot(ctx, f.svc.ogStore())
	if after := f.store.RetrievalSnapshot().Ops[retrievalListObjects].Calls; after != before {
		t.Fatalf("P6 cache miss inside 2m TTL: %d list_objects calls", after-before)
	}
	// After reset (as PutPodcastClips does), cache is invalidated.
	f.svc.podcastPriority.reset()
	if _, ok := f.svc.podcastPriority.get(clock); ok {
		t.Fatalf("P6 cache still valid after reset")
	}
	// Expire by advancing clock > 2m.
	f.svc.podcastPriority.put(clock, s1)
	if _, ok := f.svc.podcastPriority.get(clock.Add(3 * time.Minute)); ok {
		t.Fatalf("P6 cache still valid after 3m")
	}
	// Advancing past the 48h window produces an empty snapshot cleanly.
	f.svc.podcastClaimClock = func() time.Time { return clock.Add(72 * time.Hour) }
	f.svc.podcastPriority.reset()
	sEmpty := f.svc.podcastPrioritySnapshot(ctx, f.svc.ogStore())
	if len(sEmpty.frontTerms) != 0 || len(sEmpty.feedClips) != 0 {
		t.Fatalf("P6 stale front snapshot = %+v, want empty", sEmpty)
	}
}

func TestP7_MultiWorkerClaimsDisjointAndHighestValueFirst(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	frontPage, err := f.svc.ListFrontStories(ctx, 10, "")
	if err != nil || len(frontPage.Stories) == 0 {
		t.Fatal("P7 missing front story")
	}
	uLow := "https://aaa-low.example.test/f.xml"
	uMid := "https://mmm-mid.example.test/f.xml"
	uHot := "https://zzz-hot.example.test/f.xml"
	listFeeds(t, f, uLow, uMid, uHot)
	eLow := podcastFixtureEpisode("low-1", 3600)
	eLow.FeedURL, eLow.Title, eLow.Published = uLow, "Old unrelated", now.Add(-48*time.Hour).Format(time.RFC3339)
	eMid := podcastFixtureEpisode("mid-1", 1800)
	eMid.FeedURL, eMid.Title, eMid.Published = uMid, "Moderate show", now.Add(-12*time.Hour).Format(time.RFC3339)
	eHot := podcastFixtureEpisode("hot-1", 600)
	eHot.FeedURL, eHot.Title, eHot.Published = uHot, frontPage.Stories[0].Title+" urgent", now.Add(-10*time.Minute).Format(time.RFC3339)
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{eLow, eMid, eHot}); err != nil {
		t.Fatal(err)
	}
	f.svc.podcastFeatCursor.Store(0)
	f.svc.podcastPriority.reset()

	cA, err := f.svc.ListPodcastEpisodesForWorker(ctx, true, now.Add(-72*time.Hour), 10, false, "worker-a", 1)
	if err != nil || len(cA) != 1 {
		t.Fatalf("P7 worker-a: %v %+v", err, cA)
	}
	cB, err := f.svc.ListPodcastEpisodesForWorker(ctx, true, now.Add(-72*time.Hour), 10, false, "worker-b", 1)
	if err != nil || len(cB) != 1 {
		t.Fatalf("P7 worker-b: %v %+v", err, cB)
	}
	if cA[0].GUID != "hot-1" {
		t.Fatalf("P7 worker-a claimed %s, want hot-1", cA[0].GUID)
	}
	if cA[0].EpisodeID == cB[0].EpisodeID {
		t.Fatalf("P7 duplicate claim: %s", cA[0].EpisodeID)
	}
}

func TestP8_PutPodcastTranscriptLogsLagOnlyWhenStored(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	u := "https://lag.example.test/f.xml"
	listFeeds(t, f, u)
	ep := podcastFixtureEpisode("lag-g1", 600)
	ep.FeedURL = u
	ep.Published = now.Add(-5 * time.Minute).Format(time.RFC3339)
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{ep}); err != nil {
		t.Fatal(err)
	}
	epID := PodcastEpisodeID(u, "lag-g1")

	var mu sync.Mutex
	var buf bytes.Buffer
	prevW, prevF := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() { log.SetOutput(prevW); log.SetFlags(prevF) }()

	tr := PodcastTranscript{
		EpisodeID: epID, Engine: "test", AudioSeconds: 600,
		Segments: []PodcastSegment{{Start: 0, End: 60, Text: "Hello world."}},
	}
	if _, kept, err := f.svc.PutPodcastTranscript(ctx, tr); err != nil || kept {
		t.Fatalf("P8 first store: kept=%v err=%v", kept, err)
	}
	mu.Lock()
	firstLog := buf.String()
	buf.Reset()
	mu.Unlock()
	if !strings.Contains(firstLog, "lag_s=") || !strings.Contains(firstLog, "replace=false") || !strings.Contains(firstLog, epID) {
		t.Fatalf("P8 missing lag_s=/replace=false log on store: %q", firstLog)
	}

	// Idempotent no-op skip must NOT log lag_s=.
	if _, kept, err := f.svc.PutPodcastTranscript(ctx, tr); err != nil || !kept {
		t.Fatalf("P8 second store: kept=%v err=%v", kept, err)
	}
	if secondLog := buf.String(); strings.Contains(secondLog, "lag_s=") {
		t.Fatalf("P8 logged lag_s= on idempotent skip: %q", secondLog)
	}

	// Explicit replacement logs replace=true.
	buf.Reset()
	tr.Replace = true
	if _, kept, err := f.svc.PutPodcastTranscript(ctx, tr); err != nil || kept {
		t.Fatalf("P8 replace store: kept=%v err=%v", kept, err)
	}
	if repLog := buf.String(); !strings.Contains(repLog, "lag_s=") || !strings.Contains(repLog, "replace=true") {
		t.Fatalf("P8 missing lag_s=/replace=true log on replacement: %q", repLog)
	}
}

func TestP9_ClaimOneFairRotationAndTieBreakPreventsStarvation(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	frontPage, err := f.svc.ListFrontStories(ctx, 10, "")
	if err != nil || len(frontPage.Stories) == 0 {
		t.Fatal("P9 missing front story")
	}
	hotTitle := frontPage.Stories[0].Title

	var featURLs []string
	var initial []PodcastEpisodeIn
	for i := 0; i < 10; i++ {
		u := fmt.Sprintf("https://p9-%02d.example.test/f.xml", i)
		featURLs = append(featURLs, u)
		e := podcastFixtureEpisode(fmt.Sprintf("p9-%02d-0", i), 600)
		e.FeedURL = u
		if i < 6 {
			e.Title = hotTitle + " briefing"
			e.Published = now.Add(-15 * time.Minute).Format(time.RFC3339)
		} else {
			e.Title = "Gardening hobby note"
			e.Published = now.Add(-48 * time.Hour).Format(time.RFC3339)
		}
		initial = append(initial, e)
	}
	listFeeds(t, f, featURLs...)
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, initial); err != nil {
		t.Fatal(err)
	}
	f.svc.podcastFeatCursor.Store(0)
	f.svc.podcastFeatPick.Store(0)
	f.svc.podcastPriority.reset()

	counts := map[string]int{}
	seq := 0
	for round := 0; round < 40; round++ {
		got, err := f.svc.ListPodcastEpisodesForWorker(ctx, true, now.Add(-72*time.Hour), 10, false, "worker-a", 1)
		if err != nil || len(got) != 1 {
			t.Fatalf("P9 round %d: err=%v len=%d", round, err, len(got))
		}
		ep := got[0]
		norm, _ := NormalizeFeedURL(ep.FeedURL)
		counts[norm]++
		// Transcribe and replace with a fresh episode on the same feed.
		if _, _, err := f.svc.PutPodcastTranscript(ctx, PodcastTranscript{
			EpisodeID: ep.EpisodeID, Engine: "test", AudioSeconds: 600,
			Segments: []PodcastSegment{{Start: 0, End: 60, Text: "Transcript text."}},
		}); err != nil {
			t.Fatal(err)
		}
		seq++
		repl := podcastFixtureEpisode(fmt.Sprintf("p9-r-%d", seq), 600)
		repl.FeedURL = ep.FeedURL
		repl.Title = ep.Title
		repl.Published = ep.Published.Format(time.RFC3339)
		if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{repl}); err != nil {
			t.Fatal(err)
		}
	}
	lowClaims := 0
	for i := 0; i < 6; i++ {
		u := featURLs[i]
		if counts[u] == 0 {
			t.Fatalf("P9 hot feed %s starved under claim=1: %v", u, counts)
		}
	}
	for i := 6; i < 10; i++ {
		u := featURLs[i]
		if counts[u] == 0 {
			t.Fatalf("P9 low-value feed %s starved under claim=1: %v", u, counts)
		}
		lowClaims += counts[u]
	}
	// With 10 feeds (6 hot, 4 low) and 10 fair picks in 40 rounds, exact fair rotation
	// serves each of the 4 low-value feeds once (4/40). Verify zero starvation and exact floor.
	if lowClaims < 4 {
		t.Fatalf("P9 lowClaims=%d, want >= 4: %v", lowClaims, counts)
	}
}

func TestP10_CancelledFrontReadDoesNotPoisonPriorityCache(t *testing.T) {
	f := newFrontFixture(t)
	clock := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	f.svc.podcastClaimClock = func() time.Time { return clock }
	f.svc.podcastPriority.reset()

	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	gotCancelled := f.svc.podcastPrioritySnapshot(cctx, f.svc.ogStore())
	if len(gotCancelled.frontTerms) != 0 {
		t.Fatalf("P10 cancelled read returned terms: %+v", gotCancelled)
	}
	if _, cached := f.svc.podcastPriority.get(clock); cached {
		t.Fatal("P10 cancelled front read poisoned priority cache")
	}
	gotOK := f.svc.podcastPrioritySnapshot(context.Background(), f.svc.ogStore())
	if len(gotOK.frontTerms) == 0 {
		t.Fatal("P10 healthy read after cancelled read returned empty terms")
	}
}
