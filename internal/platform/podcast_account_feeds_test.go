package platform

// Podcast feeds reported by accounts (docs/design/podcast-feeds-intake-2026-12-17.md,
// Part 2 of docs/design/podcast-clips-2026-11-15.md). Ways it can fail, written
// first (the 2026-11-16 blockers and the design questions they left):
//   AF1. a report is taken without a signed-in account, more than 50 feeds, an
//        invalid feed URL, or a duplicate spelling is stored twice; a refused
//        report (over the cap, malformed, bad now_playing) writes any row at all;
//        an account's valid reports are not a full snapshot (unsubscribe leaves
//        dead subscriptions or rows with zero followers);
//   AF2. strangers' account feeds consume the operator's 1,000-feed featured cap
//        or block the operator's own seed writes;
//   AF3. now_playing creates a feed row, is recorded for a feed the account does
//        not follow and that is not featured, or is not pruned by its bound;
//   AF4. two accounts can promote a feed to featured/public: popular, clips, or
//        the operator's roster treat an account-only feed as public, or popular
//        leaks a subscriber count;
//   AF5. a private/tokenised feed's transcript is readable by another account or
//        anonymously, or becomes unreadable to its subscriber, or an unfeatured
//        feed's transcript is shown to a non-subscriber;
//   AF6. the episode queue is not fair: one noisy account feed or a flood of
//        now_playing episodes starves the operator's featured feeds, or episodes
//        of inactive feeds remain in the queue, or now_playing is not first;
//   AF7. the operator feeds roster exposes a user id, subscriber identity, or
//        raw account document, or its wire shape/headers drift;
//   AF8. the HTTP routes accept an untrusted caller, unknown/trailing JSON, a
//        body over 64 KiB, or omit the X-Authenticated-User header handoff.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func accountFeedsReq(urls ...string) PodcastFeedsRequest {
	req := PodcastFeedsRequest{}
	for _, u := range urls {
		req.Feeds = append(req.Feeds, PodcastFeedReport{FeedURL: u, Title: "Account Show"})
	}
	return req
}

func reportAccount(t *testing.T, f frontFixture, userID string, req PodcastFeedsRequest) *PodcastFeedsResponse {
	t.Helper()
	resp, err := f.svc.ReportPodcastFeeds(context.Background(), userID, req)
	if err != nil {
		t.Fatalf("report for %q: %v", userID, err)
	}
	return resp
}

func podcastFeedRowCount(t *testing.T, f frontFixture) int {
	t.Helper()
	var n int
	if err := f.store.corpus().QueryRow(`SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.podcast_feed'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func podcastRowCount(t *testing.T, f frontFixture) int {
	t.Helper()
	var n int
	if err := f.store.corpus().QueryRow(`SELECT COUNT(*) FROM og_objects WHERE object_kind LIKE 'choir.podcast_%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func operatorFeeds(t *testing.T, f frontFixture) []PodcastOperatorFeed {
	t.Helper()
	list, err := f.svc.ListPodcastOperatorFeeds(context.Background())
	if err != nil {
		t.Fatalf("operator feeds: %v", err)
	}
	return list
}

func internalPodcastRequest(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-Internal-Caller", "true")
	req.Header.Set("Content-Type", "application/json")
	return req
}

// AF1. Validation, snapshot replace, caps before any write, and refusal leaves
// zero rows and exact counts.
func TestAF1_ReportValidationSnapshotAndCapsBeforeWrites(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	oldCap := podcastMaxAccountFeeds
	podcastMaxAccountFeeds = 2
	defer func() { podcastMaxAccountFeeds = oldCap }()

	// No signed-in account: refused, nothing written.
	if _, err := f.svc.ReportPodcastFeeds(ctx, "", accountFeedsReq("https://a.example.test/f.xml")); !errors.Is(err, ErrPodcastSignInRequired) {
		t.Fatalf("AF1: signed-out report: %v", err)
	}
	if n := podcastRowCount(t, f); n != 0 {
		t.Fatalf("AF1: signed-out report wrote %d rows", n)
	}

	// Over 50 feeds is refused whole, leaving existing subscriptions untouched.
	var many []PodcastFeedReport
	for i := 0; i <= podcastMaxFeedsPerReport; i++ {
		many = append(many, PodcastFeedReport{FeedURL: fmt.Sprintf("https://m%d.example.test/f.xml", i), Title: "M"})
	}
	if _, err := f.svc.ReportPodcastFeeds(ctx, "acct-a", PodcastFeedsRequest{Feeds: many}); !errors.Is(err, ErrPodcastInvalid) {
		t.Fatalf("AF1: 51 feeds: %v", err)
	}
	if n := podcastRowCount(t, f); n != 0 {
		t.Fatalf("AF1: an oversized report wrote %d rows", n)
	}

	// Global account-feed cap refusal writes nothing: zero feed rows, zero index
	// entries, zero account docs.
	over := accountFeedsReq("https://one.example.test/f.xml", "https://two.example.test/f.xml", "https://three.example.test/f.xml")
	if _, err := f.svc.ReportPodcastFeeds(ctx, "acct-a", over); !errors.Is(err, ErrPodcastAccountFeedLimit) {
		t.Fatalf("AF1: cap refusal err = %v, want ErrPodcastAccountFeedLimit", err)
	}
	if n := podcastRowCount(t, f); n != 0 {
		t.Fatalf("AF1: cap refusal left %d rows, want 0", n)
	}
	if feeds := operatorFeeds(t, f); len(feeds) != 0 {
		t.Fatalf("AF1: cap refusal left roster entries: %+v", feeds)
	}
	if idx, _ := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), "account_feeds"); len(idx.AccountFeeds) != 0 {
		t.Fatalf("AF1: cap refusal left index counts: %+v", idx.AccountFeeds)
	}

	// Invalid items are skipped and never stored; duplicate normalized spellings
	// collapse; title is bounded to 200 bytes single-line.
	req := PodcastFeedsRequest{Feeds: []PodcastFeedReport{
		{FeedURL: "https://good.example.test/f.xml", Title: strings.Repeat("t", 300) + "\nsecond"},
		{FeedURL: "http://127.0.0.1/private.xml", Title: "Bad host"},
		{FeedURL: "ftp://good.example.test/f.xml", Title: "Bad scheme"},
		{FeedURL: "https://u:p@good.example.test/f.xml", Title: "Credentials"},
		{FeedURL: "HTTPS://GOOD.example.test.:443/f.xml/#frag", Title: "Same feed"},
		{FeedURL: "https://two.example.test/f.xml", Title: "  Two   Show \n newline  "},
	}}
	resp := reportAccount(t, f, "acct-a", req)
	if resp.OK != true || resp.Feeds != 2 || resp.Skipped != 4 {
		t.Fatalf("AF1: response = %+v, want ok true feeds 2 skipped 4", resp)
	}
	if n := podcastFeedRowCount(t, f); n != 2 {
		t.Fatalf("AF1: %d feed rows after 2 accepted feeds, want 2", n)
	}
	roster := operatorFeeds(t, f)
	if len(roster) != 2 {
		t.Fatalf("AF1: roster = %+v, want 2 subscribed feeds", roster)
	}
	for _, r := range roster {
		if r.Class != "subscribed" {
			t.Fatalf("AF1: class = %q, want subscribed", r.Class)
		}
		if len(r.Title) > podcastMaxTitleBytes || strings.ContainsAny(r.Title, "\r\n") {
			t.Fatalf("AF1: title not bounded to %d bytes single-line: %q", podcastMaxTitleBytes, r.Title)
		}
	}
	// The account's stored feed set is the accepted snapshot; a duplicate
	// spelling cannot become two rows or double a follower count.
	idx, _ := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), "account_feeds")
	if len(idx.AccountFeeds) != 2 || idx.AccountFeeds["https://good.example.test/f.xml"] != 1 || idx.AccountFeeds["https://two.example.test/f.xml"] != 1 {
		t.Fatalf("AF1: index counts = %+v, want one each for two feeds", idx.AccountFeeds)
	}

	// 0 feeds clears the account's subscriptions; rows nobody follows are
	// collected and the reverse index has no 0-follower entries.
	resp = reportAccount(t, f, "acct-a", PodcastFeedsRequest{})
	if resp.OK != true || resp.Feeds != 0 || resp.Skipped != 0 {
		t.Fatalf("AF1: clearing report = %+v", resp)
	}
	if n := podcastFeedRowCount(t, f); n != 0 {
		t.Fatalf("AF1: clearing left %d feed rows, want 0", n)
	}
	if idx, _ := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), "account_feeds"); len(idx.AccountFeeds) != 0 {
		t.Fatalf("AF1: clearing left index counts: %+v", idx.AccountFeeds)
	}
	if feeds := operatorFeeds(t, f); len(feeds) != 0 {
		t.Fatalf("AF1: clearing left roster entries: %+v", feeds)
	}
}

// AF1 continued: snapshot replace unsubscribes removed feeds and a second
// follower keeps a row alive until the last one leaves.
func TestAF1_SnapshotReplaceAndLastFollowerCollectsFeedRow(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	first, second := "https://first.example.test/f.xml", "https://second.example.test/f.xml"

	reportAccount(t, f, "acct-a", accountFeedsReq(first))
	reportAccount(t, f, "acct-b", accountFeedsReq(first, second))
	if n := podcastFeedRowCount(t, f); n != 2 {
		t.Fatalf("AF1: %d rows, want 2", n)
	}

	// acct-a replaces its snapshot: first loses one of two followers, both stay.
	reportAccount(t, f, "acct-a", accountFeedsReq(second))
	idx, _ := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), "account_feeds")
	if idx.AccountFeeds[first] != 1 || idx.AccountFeeds[second] != 2 {
		t.Fatalf("AF1: counts after replace = %+v, want first 1 second 2", idx.AccountFeeds)
	}
	if n := podcastFeedRowCount(t, f); n != 2 {
		t.Fatalf("AF1: %d rows while both feeds still have followers", n)
	}

	// acct-b replaces: first hits zero followers and is collected with its
	// index entry; second still has acct-a.
	reportAccount(t, f, "acct-b", accountFeedsReq(second))
	idx, _ = f.svc.getPodcastIndex(ctx, f.svc.ogStore(), "account_feeds")
	if _, ok := idx.AccountFeeds[first]; ok {
		t.Fatalf("AF1: zero-follower entry %s still in index: %+v", first, idx.AccountFeeds)
	}
	if idx.AccountFeeds[second] != 2 {
		t.Fatalf("AF1: second count = %d, want 2", idx.AccountFeeds[second])
	}
	if row, _ := f.svc.getPodcastFeed(ctx, f.svc.ogStore(), first); row != nil {
		t.Fatalf("AF1: zero-follower feed row still exists: %+v", row)
	}
	if n := podcastFeedRowCount(t, f); n != 1 {
		t.Fatalf("AF1: %d rows after collecting the dead feed, want 1", n)
	}
	roster := operatorFeeds(t, f)
	if len(roster) != 1 || roster[0].FeedURL == "" || roster[0].Class != "subscribed" {
		t.Fatalf("AF1: roster after replace = %+v", roster)
	}
}

// AF2. The operator's featured cap and seed/feature writes are never consumed
// or blocked by account feeds: the global account cap counts only distinct
// non-featured account feeds.
func TestAF2_OperatorSeedAndFeaturedCapUnaffectedByAccountCap(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	oldCap := podcastMaxAccountFeeds
	podcastMaxAccountFeeds = 1
	defer func() { podcastMaxAccountFeeds = oldCap }()

	seed := "https://seed.example.test/s.xml"
	listFeeds(t, f, seed)
	// An account may subscribe to a featured feed without consuming the
	// non-featured account-feed cap.
	reportAccount(t, f, "acct-a", accountFeedsReq(seed))
	// It may also add exactly one non-featured account feed.
	niche := "https://niche.example.test/n.xml"
	reportAccount(t, f, "acct-a", accountFeedsReq(seed, niche))
	// Another account joining the existing niche feed does not add a distinct
	// feed.
	reportAccount(t, f, "acct-b", accountFeedsReq(niche, seed))

	// A second distinct non-featured feed is refused, and writes nothing.
	extra := "https://extra.example.test/e.xml"
	if _, err := f.svc.ReportPodcastFeeds(ctx, "acct-c", accountFeedsReq(seed, extra)); !errors.Is(err, ErrPodcastAccountFeedLimit) {
		t.Fatalf("AF2: distinct account feed over cap: %v", err)
	}
	if row, _ := f.svc.getPodcastFeed(ctx, f.svc.ogStore(), extra); row != nil {
		t.Fatalf("AF2: refused report created feed row: %+v", row)
	}
	if _, err := f.svc.getPodcastAccountFeeds(ctx, f.svc.ogStore(), "acct-c"); err != nil {
		t.Fatalf("AF2: account doc read: %v", err)
	} else if doc := mustPodcastAccountDoc(t, f, "acct-c"); len(doc.Feeds) != 0 {
		t.Fatalf("AF2: refused report wrote account doc: %+v", doc)
	}

	// The operator's seed/feature writes still succeed at the account cap and
	// are not counted against the account cap.
	second := "https://second-seed.example.test/s2.xml"
	if _, err := f.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: second, Title: "Second Seed"}}, true); err != nil {
		t.Fatalf("AF2: operator listing at the account cap: %v", err)
	}
	featured, err := f.svc.featuredFeedSet(ctx, f.svc.ogStore())
	if err != nil {
		t.Fatal(err)
	}
	if !featured["https://seed.example.test/s.xml"] || !featured["https://second-seed.example.test/s2.xml"] || featured[niche] {
		t.Fatalf("AF2: featured set = %+v; operator feeds must be featured and account feeds must not", featured)
	}
	roster := operatorFeeds(t, f)
	classes := map[string]string{}
	for _, r := range roster {
		classes[r.FeedURL] = r.Class
	}
	if classes[seed] != "featured" || classes[second] != "featured" || classes[niche] != "subscribed" {
		t.Fatalf("AF2: roster classes = %+v", classes)
	}
}

func mustPodcastAccountDoc(t *testing.T, f frontFixture, userID string) podcastAccountFeedsDoc {
	t.Helper()
	doc, err := f.svc.getPodcastAccountFeeds(context.Background(), f.svc.ogStore(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// AF3. now_playing never creates a feed row, is recorded only for an accepted
// or featured feed, prunes by its TTL, and prioritizes the queue (bounded).
func TestAF3_NowPlayingCannotCreateRowsAndPrioritizesBounded(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()

	// A report with no feeds and now_playing of an unknown feed creates nothing.
	resp := reportAccount(t, f, "acct-a", PodcastFeedsRequest{NowPlaying: &PodcastNowPlaying{
		FeedURL: "https://nowhere.example.test/n.xml", EpisodeGUID: "g-1", AudioURL: "https://cdn.example.test/a.mp3",
	}})
	if resp.OK != true || resp.Feeds != 0 {
		t.Fatalf("AF3: empty report with now_playing = %+v", resp)
	}
	if n := podcastRowCount(t, f); n != 0 {
		t.Fatalf("AF3: now_playing created %d rows", n)
	}

	// A report with one accepted feed and now_playing of a different unknown
	// feed creates only the accepted feed; the unknown now_playing is ignored.
	feedA, other := "https://a.example.test/a.xml", "https://other.example.test/o.xml"
	reportAccount(t, f, "acct-a", PodcastFeedsRequest{
		Feeds:      []PodcastFeedReport{{FeedURL: feedA, Title: "A"}},
		NowPlaying: &PodcastNowPlaying{FeedURL: other, EpisodeGUID: "o-1", AudioURL: "https://cdn.example.test/o.mp3"},
	})
	if row, _ := f.svc.getPodcastFeed(ctx, f.svc.ogStore(), other); row != nil {
		t.Fatalf("AF3: now_playing created a row for %s: %+v", other, row)
	}
	if n := podcastFeedRowCount(t, f); n != 1 {
		t.Fatalf("AF3: %d feed rows, want only the accepted feed", n)
	}

	// Malformed now_playing is an optional hint and is dropped: the valid
	// feed snapshot still succeeds and persists, and no hint is recorded.
	for name, np := range map[string]*PodcastNowPlaying{
		"bad feed":    {FeedURL: "http://127.0.0.1/f.xml", EpisodeGUID: "g", AudioURL: "https://cdn.example.test/a.mp3"},
		"no guid":     {FeedURL: feedA, EpisodeGUID: "", AudioURL: "https://cdn.example.test/a.mp3"},
		"long guid":   {FeedURL: feedA, EpisodeGUID: strings.Repeat("g", 2049), AudioURL: "https://cdn.example.test/a.mp3"},
		"bad audio":   {FeedURL: feedA, EpisodeGUID: "g", AudioURL: "file:///etc/passwd"},
		"bad port":    {FeedURL: "https://a.example.test:8443/a.xml", EpisodeGUID: "g", AudioURL: "https://cdn.example.test/a.mp3"},
		"credentials": {FeedURL: "https://u:p@a.example.test/a.xml", EpisodeGUID: "g", AudioURL: "https://cdn.example.test/a.mp3"},
		"dot local":   {FeedURL: "https://printer.local/a.xml", EpisodeGUID: "g", AudioURL: "https://cdn.example.test/a.mp3"},
	} {
		resp, err := f.svc.ReportPodcastFeeds(ctx, "acct-a", PodcastFeedsRequest{
			Feeds:      []PodcastFeedReport{{FeedURL: feedA, Title: "A"}},
			NowPlaying: np,
		})
		if err != nil || resp.OK != true || resp.Feeds != 1 {
			t.Fatalf("AF3 %s: malformed optional now_playing failed the report: %+v %v", name, resp, err)
		}
	}
	if n := podcastFeedRowCount(t, f); n != 1 {
		t.Fatalf("AF3: malformed now_playing left %d feed rows, want 1", n)
	}
	if npDoc, _ := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), podcastNowPlayingIndexKey); len(npDoc.NowPlaying) != 0 {
		t.Fatalf("AF3: malformed now_playing left hints: %+v", npDoc.NowPlaying)
	}

	// now_playing priority: an older episode on the accepted feed is shown first
	// while the featured feed still gets its fair share of the batch.
	featuredFeed := "https://featured.example.test/f.xml"
	listFeeds(t, f, featuredFeed)
	mk := func(feed, guid string, ago time.Duration) PodcastEpisodeIn {
		e := podcastFixtureEpisode(guid, 600)
		e.FeedURL = feed
		e.Published = time.Now().UTC().Add(-ago).Format(time.RFC3339)
		return e
	}
	reportAccount(t, f, "acct-a", PodcastFeedsRequest{
		Feeds:      []PodcastFeedReport{{FeedURL: feedA, Title: "A"}},
		NowPlaying: &PodcastNowPlaying{FeedURL: feedA, EpisodeGUID: "a-old", AudioURL: "https://cdn.example.test/a.mp3"},
	})
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{
		mk(feedA, "a-old", 10*time.Hour),
		mk(featuredFeed, "f-new", time.Hour),
		mk(featuredFeed, "f-older", 5*time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	queue, err := f.svc.ListPodcastEpisodes(ctx, true, time.Time{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(queue) == 0 || queue[0].GUID != "a-old" {
		t.Fatalf("AF3: queue = %+v, want the now_playing episode first", queue)
	}
	if queue[0].GUID == "a-old" && len(queue) < 2 {
		t.Fatalf("AF3: queue = %+v, want featured episodes kept in the batch", queue)
	}
}

// AF4. Account feeds never become public: no count of accounts promotes, clips
// cannot be written for them, popular stays featured-only with subscribers 0,
// and the roster carries no identity.
func TestAF4_AccountsCannotPromoteAndPublicReadsStayFeaturedOnly(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	acctFeed := "https://acct.example.test/a.xml"
	for i := 0; i < 10; i++ {
		reportAccount(t, f, fmt.Sprintf("acct-%d", i), accountFeedsReq(acctFeed))
	}
	e := podcastFixtureEpisode("g1", 600)
	e.FeedURL = acctFeed
	if rec, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{e}); err != nil || rec != 1 {
		t.Fatalf("AF4: subscribed feed episode record: %d %v", rec, err)
	}
	// The subscriber can read its transcript; public reads never show the feed.
	id := PodcastEpisodeID(acctFeed, "g1")
	seedTranscript(t, f, id, 600, "private words", nil)
	if tr, err := f.svc.GetPodcastTranscriptFor(ctx, acctFeed, "g1", "acct-0"); err != nil || tr == nil {
		t.Fatalf("AF4: subscriber transcript: %+v %v", tr, err)
	}
	if tr, err := f.svc.GetPodcastTranscriptFor(ctx, acctFeed, "g1", "stranger"); err != nil || tr != nil {
		t.Fatalf("AF4: stranger transcript: %+v %v", tr, err)
	}
	if tr, _ := f.svc.GetPodcastTranscriptFor(ctx, acctFeed, "g1"); tr != nil {
		t.Fatalf("AF4: anonymous transcript: %+v", tr)
	}
	// No account count promotes: featured set, popular, clips, and operator
	// roster class stay non-featured.
	featured, _ := f.svc.featuredFeedSet(ctx, f.svc.ogStore())
	if featured[acctFeed] {
		t.Fatal("AF4: 10 accounts promoted a feed to featured")
	}
	if popular, _ := f.svc.ListPodcastPopular(ctx, 0); len(popular) != 0 {
		t.Fatalf("AF4: account-only feed in popular: %+v", popular)
	}
	if clips, _ := f.svc.ListPodcastClips(ctx, nil, nil, 0); len(clips.Clips) != 0 {
		t.Fatalf("AF4: account-only feed in clips: %+v", clips.Clips)
	}
	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: f.routes["doc-harbor"], EpisodeID: id, Start: 10, End: 50, Quote: "private words", Support: 0.9,
	}}); !errors.Is(err, ErrPodcastInvalid) {
		t.Fatalf("AF4: clip written for an account-only feed: %v", err)
	}
	roster := operatorFeeds(t, f)
	raw, _ := json.Marshal(roster)
	for _, banned := range []string{"acct-", "user_id", "user", "subscriber"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("AF4: roster leaks identity %q: %s", banned, raw)
		}
	}
	if len(roster) != 1 || roster[0].Class != "subscribed" {
		t.Fatalf("AF4: roster = %+v", roster)
	}

	// A featured feed's popular entry keeps subscribers at 0 even with account
	// subscribers.
	featuredFeed := "https://featured.example.test/f.xml"
	listFeeds(t, f, featuredFeed)
	reportAccount(t, f, "acct-x", accountFeedsReq(featuredFeed))
	fe := podcastFixtureEpisode("fe1", 600)
	fe.FeedURL, fe.Show = featuredFeed, "Featured Show"
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{fe}); err != nil {
		t.Fatal(err)
	}
	popular, err := f.svc.ListPodcastPopular(ctx, 0)
	if err != nil || len(popular) != 1 || popular[0].Subscribers != 0 || popular[0].FeedURL != featuredFeed || popular[0].Title != "Featured Show" {
		t.Fatalf("AF4: popular = %+v err=%v, want featured only with subscribers 0", popular, err)
	}
}

// AF5. A private/tokenized feed's transcript is readable only by an account
// whose own doc contains that normalized feed URL; an unrelated account gets
// 404 (nil); unsubscribing removes access; a featured feed stays readable.
func TestAF5_PrivateFeedTranscriptIsSubscriberOnly(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	private := "https://feeds.example.test/private/token-abc/feed.xml"
	reportAccount(t, f, "subscriber", PodcastFeedsRequest{Feeds: []PodcastFeedReport{{FeedURL: private, Title: "Private Show"}}})
	reportAccount(t, f, "other", accountFeedsReq("https://other.example.test/o.xml"))
	e := PodcastFixtureEpisodeForKey("g-private", private)
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{e}); err != nil {
		t.Fatal(err)
	}
	id := PodcastEpisodeID(private, "g-private")
	seedTranscript(t, f, id, 600, "subscriber-only words", nil)

	// Any spelling of the same normalized feed matches the subscriber's doc.
	for _, spelling := range []string{private, "HTTPS://FEEDS.EXAMPLE.TEST.:443/private/token-abc/feed.xml/"} {
		tr, err := f.svc.GetPodcastTranscriptFor(ctx, spelling, "g-private", "subscriber")
		if err != nil || tr == nil {
			t.Fatalf("AF5: subscriber %q: %+v %v", spelling, tr, err)
		}
	}
	for _, user := range []string{"other", "", "nobody"} {
		tr, err := f.svc.GetPodcastTranscriptFor(ctx, private, "g-private", user)
		if err != nil || tr != nil {
			t.Fatalf("AF5: user %q read private transcript: %+v %v", user, tr, err)
		}
	}
	if tr, err := f.svc.GetPodcastTranscriptFor(ctx, private, "g-private"); err != nil || tr != nil {
		t.Fatalf("AF5: anonymous 3-arg read private transcript: %+v %v", tr, err)
	}

	// Unsubscribe: the former subscriber loses access (404/nil).
	reportAccount(t, f, "subscriber", PodcastFeedsRequest{})
	if tr, err := f.svc.GetPodcastTranscriptFor(ctx, private, "g-private", "subscriber"); err != nil || tr != nil {
		t.Fatalf("AF5: unsubscribed reader kept access: %+v %v", tr, err)
	}

	// A featured feed's transcript is readable by any signed-in account and
	// anonymously through the 3-arg featured read.
	featuredFeed := "https://featured.example.test/f.xml"
	listFeeds(t, f, featuredFeed)
	fe := PodcastFixtureEpisodeForKey("g-fed", featuredFeed)
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{fe}); err != nil {
		t.Fatal(err)
	}
	fid := PodcastEpisodeID(featuredFeed, "g-fed")
	seedTranscript(t, f, fid, 600, "public words", nil)
	if tr, err := f.svc.GetPodcastTranscriptFor(ctx, featuredFeed, "g-fed", "stranger"); err != nil || tr == nil {
		t.Fatalf("AF5: featured transcript for stranger: %+v %v", tr, err)
	}
	if tr, err := f.svc.GetPodcastTranscriptFor(ctx, featuredFeed, "g-fed"); err != nil || tr == nil {
		t.Fatalf("AF5: featured transcript anonymous: %+v %v", tr, err)
	}
}

// AF6. Fair queue: featured feeds keep at least half the batch, episodes are
// round-robin interleaved per feed so one noisy account feed cannot starve the
// others, episodes of inactive feeds leave the queue, and each feed's own
// episodes stay newest first.
func TestAF6_QueueIsFairBetweenFeaturedAndSubscribedFeeds(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	featured1, featured2 := "https://f1.example.test/f.xml", "https://f2.example.test/f.xml"
	noisy, quiet := "https://noisy.example.test/f.xml", "https://quiet.example.test/f.xml"
	listFeeds(t, f, featured1, featured2)
	reportAccount(t, f, "acct-noisy", accountFeedsReq(noisy))
	reportAccount(t, f, "acct-quiet", accountFeedsReq(quiet))

	base := time.Now().UTC().Add(-30 * time.Hour)
	var eps []PodcastEpisodeIn
	add := func(feed, prefix string, n int) {
		for i := 0; i < n; i++ {
			e := podcastFixtureEpisode(fmt.Sprintf("%s-%02d", prefix, i), 600)
			e.FeedURL = feed
			e.Published = base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
			eps = append(eps, e)
		}
	}
	add(featured1, "f1", 12)
	add(featured2, "f2", 12)
	add(noisy, "n", 40) // one account's noisy feed with many episodes
	add(quiet, "q", 6)

	// Record in chunks of at most 200 (all here); every feed is active.
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, eps); err != nil {
		t.Fatal(err)
	}

	for _, limit := range []int{10, 24, 48} {
		queue, err := f.svc.ListPodcastEpisodes(ctx, true, time.Time{}, limit)
		if err != nil {
			t.Fatal(err)
		}
		if len(queue) != limit {
			t.Fatalf("AF6 limit %d: queue len %d", limit, len(queue))
		}
		perFeed := map[string]int{}
		lastPublished := map[string]time.Time{}
		for _, e := range queue {
			n, _ := NormalizeFeedURL(e.FeedURL)
			perFeed[n]++
			if prev, ok := lastPublished[n]; ok && e.Published.After(prev) {
				t.Fatalf("AF6 limit %d: feed %s is not newest-first (%v after %v)", limit, n, e.Published, prev)
			}
			lastPublished[n] = e.Published
		}
		featuredCount := perFeed["https://f1.example.test/f.xml"] + perFeed["https://f2.example.test/f.xml"]
		if featuredCount*2 < limit {
			t.Fatalf("AF6 limit %d: featured feeds got %d of %d, want at least half: %v", limit, featuredCount, limit, perFeed)
		}
		// Both featured feeds are represented and the quiet account feed is not
		// starved by 40 episodes on the noisy feed.
		if perFeed["https://f1.example.test/f.xml"] == 0 || perFeed["https://f2.example.test/f.xml"] == 0 || perFeed["https://quiet.example.test/f.xml"] == 0 {
			t.Fatalf("AF6 limit %d: a feed was starved: %v", limit, perFeed)
		}
		if limit >= 24 && perFeed["https://quiet.example.test/f.xml"] == 0 {
			t.Fatalf("AF6 limit %d: quiet feed missing: %v", limit, perFeed)
		}
		// No feed should dominate the early part of the batch by more than a
		// bounded round-robin spread; with 4 feeds and limit 10, the most any one
		// feed can take is 4 (featured quota + one round-robin pass) in this
		// schedule. Check a generous bound that still fails a serial queue (10).
		maxPerFeed := 0
		for _, c := range perFeed {
			if c > maxPerFeed {
				maxPerFeed = c
			}
		}
		if limit == 10 && maxPerFeed > 6 {
			t.Fatalf("AF6 limit 10: one feed took %d of 10, queue is not interleaved: %v", maxPerFeed, perFeed)
		}
	}

	// Episodes of a feed with no followers left leave the queue.
	reportAccount(t, f, "acct-quiet", PodcastFeedsRequest{})
	queue, err := f.svc.ListPodcastEpisodes(ctx, false, time.Time{}, 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range queue {
		if n, _ := NormalizeFeedURL(e.FeedURL); n == quiet {
			t.Fatalf("AF6: inactive feed's episode still in queue: %+v", e)
		}
	}
}

// AF7. Wire contracts of the two internal routes and the transcript header
// handoff: trusted caller only, strict JSON (unknown field, trailing JSON,
// 64 KiB cap), signed-in header required, exact response shapes, no identity
// leaks in the roster.
func TestAF7_HTTPContractsForAccountFeedsOperatorRosterAndTranscript(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	h := NewHandler(f.svc)

	// Non-internal callers are refused on both new routes.
	for _, tc := range []struct {
		method, path string
		fn           http.HandlerFunc
	}{
		{http.MethodPost, PodcastAccountFeedsPath, h.HandlePodcastAccountFeeds},
		{http.MethodGet, PodcastOperatorFeedsPath, h.HandlePodcastOperatorFeeds},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"feeds":[]}`))
		req.RemoteAddr = "10.200.0.9:4444"
		rec := httptest.NewRecorder()
		tc.fn(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("AF7: %s %s from guest = %d, want 403", tc.method, tc.path, rec.Code)
		}
		req = httptest.NewRequest(http.MethodDelete, tc.path, nil)
		rec = httptest.NewRecorder()
		tc.fn(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("AF7: DELETE %s = %d, want 405", tc.path, rec.Code)
		}
	}

	// Missing X-Authenticated-User is refused (401), writes nothing.
	req := internalPodcastRequest(http.MethodPost, PodcastAccountFeedsPath, `{"feeds":[{"feed_url":"https://a.example.test/f.xml","title":"A"}]}`)
	rec := httptest.NewRecorder()
	h.HandlePodcastAccountFeeds(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("AF7: missing user header = %d %s, want 401", rec.Code, rec.Body)
	}
	if n := podcastRowCount(t, f); n != 0 {
		t.Fatalf("AF7: unsigned internal report wrote %d rows", n)
	}

	// Strict JSON: unknown field, trailing document, and over-256KiB bodies are
	// refused without writes.
	badBodies := []string{
		`{"feeds":[],"evil":1}`,
		`{"feeds":[]} {"feeds":[]}`,
		`{"feeds":[{"feed_url":"https://a.example.test/f.xml","title":"` + strings.Repeat("x", (podcastAccountFeedsMaxBody+1024)) + `"}]}`,
	}
	for i, body := range badBodies {
		req = internalPodcastRequest(http.MethodPost, PodcastAccountFeedsPath, body)
		req.Header.Set("X-Authenticated-User", "acct-a")
		rec = httptest.NewRecorder()
		h.HandlePodcastAccountFeeds(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("AF7 bad body %d: = %d %s, want 400", i, rec.Code, rec.Body)
		}
	}
	if n := podcastRowCount(t, f); n != 0 {
		t.Fatalf("AF7: malformed reports wrote %d rows", n)
	}

	// Exact request/answer contract matching the phone's reportBody.
	body := `{"feeds":[{"feed_url":"https://a.example.test/f.xml","title":"Show A"},{"feed_url":"https://b.example.test/b.xml","title":"Show B"}],"now_playing":{"feed_url":"https://a.example.test/f.xml","episode_guid":"g-1","audio_url":"https://cdn.example.test/a.mp3"}}`
	req = internalPodcastRequest(http.MethodPost, PodcastAccountFeedsPath, body)
	req.Header.Set("X-Authenticated-User", "acct-a")
	rec = httptest.NewRecorder()
	h.HandlePodcastAccountFeeds(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("AF7: valid report = %d %s", rec.Code, rec.Body)
	}
	var got struct {
		OK      bool `json:"ok"`
		Feeds   int  `json:"feeds"`
		Skipped int  `json:"skipped"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !got.OK || got.Feeds != 2 || got.Skipped != 0 {
		t.Fatalf("AF7: answer = %s (err %v), want {ok:true,feeds:2,skipped:0}", rec.Body, err)
	}

	// Operator roster: exact shape {feeds:[{feed_url,title,class}]}, no user id.
	req = internalPodcastRequest(http.MethodGet, PodcastOperatorFeedsPath, "")
	rec = httptest.NewRecorder()
	h.HandlePodcastOperatorFeeds(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("AF7: operator roster = %d %s", rec.Code, rec.Body)
	}
	var rosterBody map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rosterBody); err != nil {
		t.Fatal(err)
	}
	list, ok := rosterBody["feeds"].([]any)
	if !ok || len(list) != 2 {
		t.Fatalf("AF7: roster body = %s", rec.Body)
	}
	for _, item := range list {
		m, _ := item.(map[string]any)
		if len(m) != 3 || m["feed_url"] == nil || m["title"] == nil || m["class"] == nil {
			t.Fatalf("AF7: roster item keys = %v, want exactly feed_url,title,class", m)
		}
	}
	raw := rec.Body.String()
	for _, banned := range []string{"acct-a", "user", "subscriber", "phone"} {
		if strings.Contains(raw, banned) {
			t.Fatalf("AF7: roster leaks %q: %s", banned, raw)
		}
	}

	// Transcript route forwards the trusted X-Authenticated-User header: the
	// subscriber sees its private feed's transcript, another signed-in account
	// and an anonymous caller get 404 (not 200, not 403).
	private := "https://private.example.test/token/feed.xml"
	req = internalPodcastRequest(http.MethodPost, PodcastAccountFeedsPath, `{"feeds":[{"feed_url":"`+private+`","title":"Private"}]}`)
	req.Header.Set("X-Authenticated-User", "acct-private")
	rec = httptest.NewRecorder()
	h.HandlePodcastAccountFeeds(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("AF7: private report = %d %s", rec.Code, rec.Body)
	}
	ep := PodcastFixtureEpisodeForKey("gp", private)
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{ep}); err != nil {
		t.Fatal(err)
	}
	seedTranscript(t, f, PodcastEpisodeID(private, "gp"), 600, "secret words", nil)
	target := PodcastTranscriptPath + "?feed=" + private + "&guid=gp"
	for _, tc := range []struct {
		user string
		want int
	}{{"acct-private", http.StatusOK}, {"stranger", http.StatusNotFound}, {"", http.StatusNotFound}} {
		req = internalPodcastRequest(http.MethodGet, target, "")
		if tc.user != "" {
			req.Header.Set("X-Authenticated-User", tc.user)
		}
		rec = httptest.NewRecorder()
		h.HandlePodcastTranscript(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("AF7: transcript as %q = %d %s, want %d", tc.user, rec.Code, rec.Body, tc.want)
		}
	}

	// A second account's report is isolated.
	req = internalPodcastRequest(http.MethodPost, PodcastAccountFeedsPath, `{"feeds":[{"feed_url":"https://other.example.test/o.xml","title":"Other"}]}`)
	req.Header.Set("X-Authenticated-User", "acct-b")
	rec = httptest.NewRecorder()
	h.HandlePodcastAccountFeeds(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"feeds":1`)) {
		t.Fatalf("AF7: second account report = %d %s", rec.Code, rec.Body)
	}
}

// AF9. Account purge removes the podcast snapshot document (raw/tokenised
// feed URLs gone), decrements follower counts, drops 0-follower non-featured
// feeds with their feed_eps indexes, removes now_playing hints owned by the
// account, and preserves featured feeds and other accounts' feeds. Idempotent.
func TestAF9_PurgeRemovesPodcastAccountFeedsAndHints(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	featured := "https://featured.example.test/f.xml"
	shared := "https://shared.example.test/s.xml"
	aonly := "https://only-a.example.test/a.xml"
	listFeeds(t, f, featured)
	reportAccount(t, f, "acct-a", accountFeedsReq(shared, aonly, featured))
	reportAccount(t, f, "acct-b", accountFeedsReq(shared))

	mk := func(feed, guid string) PodcastEpisodeIn {
		e := podcastFixtureEpisode(guid, 600)
		e.FeedURL = feed
		return e
	}
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{
		mk(shared, "gs"), mk(aonly, "ga"), mk(featured, "gf"),
	}); err != nil {
		t.Fatal(err)
	}
	// Account A's hint on aonly; account B's hint on shared.
	reportAccount(t, f, "acct-a", PodcastFeedsRequest{
		Feeds:      []PodcastFeedReport{{FeedURL: shared, Title: "S"}, {FeedURL: aonly, Title: "A"}, {FeedURL: featured, Title: "F"}},
		NowPlaying: &PodcastNowPlaying{FeedURL: aonly, EpisodeGUID: "ga", AudioURL: "https://cdn.example.test/ga.mp3"},
	})
	reportAccount(t, f, "acct-b", PodcastFeedsRequest{
		Feeds:      []PodcastFeedReport{{FeedURL: shared, Title: "S"}},
		NowPlaying: &PodcastNowPlaying{FeedURL: shared, EpisodeGUID: "gs", AudioURL: "https://cdn.example.test/gs.mp3"},
	})
	og := f.svc.ogStore()
	if idx, _ := f.svc.getPodcastIndex(ctx, og, "account_feeds"); idx.AccountFeeds[shared] != 2 || idx.AccountFeeds[aonly] != 1 || idx.AccountFeeds[featured] != 1 {
		t.Fatalf("AF9 setup counts = %+v", idx.AccountFeeds)
	}
	for _, norm := range []string{shared, aonly, featured} {
		if idx, _ := f.svc.getPodcastIndex(ctx, og, podcastFeedEpisodeIndexKey(norm)); len(idx.EpisodeIDs) == 0 {
			t.Fatalf("AF9 setup: no feed_eps index for %s", norm)
		}
	}

	if _, err := f.svc.PurgeAccountData(ctx, "acct-a", nil, acctOld, acctNow); err != nil {
		t.Fatalf("AF9 purge: %v", err)
	}
	// The account document row (with tokenised/raw feed URLs) is gone from og.
	var accountRows int
	if err := f.store.corpus().QueryRow(`SELECT COUNT(*) FROM og_objects WHERE canonical_id = ?`, mustIndexCanonical(t, podcastAccountDocKey("acct-a"))).Scan(&accountRows); err != nil {
		t.Fatal(err)
	}
	if accountRows != 0 {
		t.Fatalf("AF9: account snapshot row remains after purge (%d)", accountRows)
	}
	if doc := mustPodcastAccountDoc(t, f, "acct-a"); len(doc.Feeds) != 0 {
		t.Fatalf("AF9: purged account still reads feeds: %+v", doc)
	}
	idx, _ := f.svc.getPodcastIndex(ctx, og, "account_feeds")
	if idx.AccountFeeds[shared] != 1 {
		t.Fatalf("AF9: shared follower count = %d, want 1 (account b)", idx.AccountFeeds[shared])
	}
	if _, ok := idx.AccountFeeds[aonly]; ok {
		t.Fatalf("AF9: aonly 0-follower entry remains: %+v", idx.AccountFeeds)
	}
	if _, ok := idx.AccountFeeds[featured]; ok {
		t.Fatalf("AF9: featured count should drop to 0 and leave index: %+v", idx.AccountFeeds)
	}
	if row, _ := f.svc.getPodcastFeed(ctx, og, shared); row == nil {
		t.Fatal("AF9: shared feed row removed while account b still follows it")
	}
	if row, _ := f.svc.getPodcastFeed(ctx, og, aonly); row != nil {
		t.Fatalf("AF9: 0-follower aonly feed row survived purge: %+v", row)
	}
	if row, _ := f.svc.getPodcastFeed(ctx, og, featured); row == nil {
		t.Fatal("AF9: featured feed row removed by account purge")
	}
	if entry, _ := f.svc.getPodcastIndex(ctx, og, podcastFeedEpisodeIndexKey(shared)); len(entry.EpisodeIDs) != 1 {
		t.Fatalf("AF9: shared feed_eps index damaged: %+v", entry)
	}
	if entry, _ := f.svc.getPodcastIndex(ctx, og, podcastFeedEpisodeIndexKey(aonly)); len(entry.EpisodeIDs) != 0 {
		t.Fatalf("AF9: aonly feed_eps index survived purge: %+v", entry)
	}
	if entry, _ := f.svc.getPodcastIndex(ctx, og, podcastFeedEpisodeIndexKey(featured)); len(entry.EpisodeIDs) != 1 {
		t.Fatalf("AF9: featured feed_eps index damaged: %+v", entry)
	}
	np, _ := f.svc.getPodcastIndex(ctx, og, podcastNowPlayingIndexKey)
	if len(np.NowPlaying) != 1 || np.NowPlaying[0].Feed != shared || np.NowPlaying[0].UserID != "acct-b" {
		t.Fatalf("AF9: now_playing after purge = %+v, want only account b's shared hint", np.NowPlaying)
	}
	featuredSet, _ := f.svc.featuredFeedSet(ctx, og)
	if !featuredSet[featured] {
		t.Fatal("AF9: featured set lost the featured feed")
	}
	// Idempotent: a second purge changes nothing.
	if _, err := f.svc.PurgeAccountData(ctx, "acct-a", nil, acctOld, acctNow); err != nil {
		t.Fatalf("AF9 second purge: %v", err)
	}
	idx2, _ := f.svc.getPodcastIndex(ctx, og, "account_feeds")
	if idx2.AccountFeeds[shared] != 1 {
		t.Fatalf("AF9: second purge changed shared count: %+v", idx2.AccountFeeds)
	}
	if row, _ := f.svc.getPodcastFeed(ctx, og, shared); row == nil {
		t.Fatal("AF9: second purge removed shared feed row")
	}
}

// AF10. Adversarial per-feed episode index: one account recording >10,000
// episodes cannot push featured feeds or another account's feed out of
// ListPodcastEpisodes; each feed's index holds at most 50 newest episodes and
// the featured-only scope hides non-featured feeds.
func TestAF10_PerFeedEpisodeIndexResistsFloodAndFeaturedOnlyScope(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	featured := "https://featured.example.test/f.xml"
	attacker := "https://attacker.example.test/a.xml"
	victim := "https://victim.example.test/v.xml"
	listFeeds(t, f, featured)
	reportAccount(t, f, "acct-attacker", accountFeedsReq(attacker))
	reportAccount(t, f, "acct-victim", accountFeedsReq(victim))

	base := time.Now().UTC().Add(-60 * time.Hour)
	mk := func(feed, guid string, offset time.Duration) PodcastEpisodeIn {
		e := podcastFixtureEpisode(guid, 600)
		e.FeedURL = feed
		e.Published = base.Add(offset).Format(time.RFC3339)
		return e
	}
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{
		mk(featured, "featured-ep", 0),
		mk(victim, "victim-ep", time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	// Record more than the old global newest-10,000 scan bound on one feed, all
	// newer than the featured and victim episodes.
	const totalAttacker = 10050
	attackerStart := time.Now().UTC().Add(-5 * time.Hour)
	for i := 0; i < totalAttacker; i += podcastMaxEpisodesPerRequest {
		n := min(podcastMaxEpisodesPerRequest, totalAttacker-i)
		batch := make([]PodcastEpisodeIn, 0, n)
		for j := 0; j < n; j++ {
			idx := i + j
			e := podcastFixtureEpisode(fmt.Sprintf("atk-%05d", idx), 600)
			e.FeedURL = attacker
			e.Published = attackerStart.Add(time.Duration(idx) * time.Second).Format(time.RFC3339)
			batch = append(batch, e)
		}
		if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, batch); err != nil {
			t.Fatalf("record attacker batch at %d: %v", i, err)
		}
	}
	idx, _ := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), podcastFeedEpisodeIndexKey(attacker))
	if len(idx.EpisodeIDs) != podcastMaxEpisodesPerFeed {
		t.Fatalf("AF10: attacker feed_eps len = %d, want %d", len(idx.EpisodeIDs), podcastMaxEpisodesPerFeed)
	}
	newestID := PodcastEpisodeID(attacker, fmt.Sprintf("atk-%05d", totalAttacker-1))
	if idx.EpisodeIDs[0] != newestID {
		t.Fatalf("AF10: attacker feed_eps newest = %q, want %q", idx.EpisodeIDs[0], newestID)
	}

	queue, err := f.svc.ListPodcastEpisodes(ctx, false, time.Time{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range queue {
		seen[e.GUID] = true
	}
	if !seen["featured-ep"] {
		t.Fatalf("AF10: featured episode crowded out of flood queue (%d items)", len(queue))
	}
	if !seen["victim-ep"] {
		t.Fatalf("AF10: second account's episode crowded out of flood queue (%d items)", len(queue))
	}
	// featuredOnly scope (used by the public clip matcher) returns only
	// featured episodes.
	featQueue, err := f.svc.ListPodcastEpisodes(ctx, false, time.Time{}, 100, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(featQueue) != 1 || featQueue[0].GUID != "featured-ep" {
		t.Fatalf("AF10: featuredOnly queue = %+v, want only featured-ep", featQueue)
	}
	// Handler wires ?scope=featured.
	h := NewHandler(f.svc)
	req := internalPodcastRequest(http.MethodGet, PodcastEpisodesPath+"?scope=featured&limit=100", "")
	rec := httptest.NewRecorder()
	h.HandlePodcastEpisodes(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("AF10: scope=featured handler = %d %s", rec.Code, rec.Body)
	}
	var body struct {
		Episodes []PodcastEpisode `json:"episodes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Episodes) != 1 || body.Episodes[0].GUID != "featured-ep" {
		t.Fatalf("AF10: handler scope=featured = %+v", body.Episodes)
	}
}

// AF11. Adversarial two-account now_playing: account A spamming hints across 50
// feeds is capped at 2 active hints (oldest evicted), at most 1 per feed,
// round-robin/fair scheduling keeps featured feeds and account B's feed in
// the batch, and Phase 1 is sorted by hint time newest first.
func TestAF11_TwoAccountNowPlayingCannotStarve(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	featured := "https://featured.example.test/f.xml"
	victim := "https://zzz-victim.example.test/v.xml"
	listFeeds(t, f, featured)
	reportAccount(t, f, "acct-b", accountFeedsReq(victim))

	var aFeeds []PodcastFeedReport
	aURLs := make([]string, 0, 50)
	for i := 0; i < 50; i++ {
		u := fmt.Sprintf("https://a%02d.example.test/f.xml", i)
		aURLs = append(aURLs, u)
		aFeeds = append(aFeeds, PodcastFeedReport{FeedURL: u, Title: fmt.Sprintf("A %d", i)})
	}
	// Account A subscribes to its 50 feeds first, so their episodes are active.
	reportAccount(t, f, "acct-a", PodcastFeedsRequest{Feeds: aFeeds})
	// Record 3 episodes on every A feed (150), 30 featured, 2 victim: total
	// far over the batch limit so only a fair queue includes all classes.
	base := time.Now().UTC().Add(-30 * time.Hour)
	var eps []PodcastEpisodeIn
	mk := func(feed, guid string, off time.Duration) PodcastEpisodeIn {
		e := podcastFixtureEpisode(guid, 600)
		e.FeedURL = feed
		e.Published = base.Add(off).Format(time.RFC3339)
		return e
	}
	for i, u := range aURLs {
		for j := 0; j < 3; j++ {
			eps = append(eps, mk(u, fmt.Sprintf("a-%02d-%d", i, j), time.Duration(i*3+j)*time.Minute))
		}
	}
	for i := 0; i < 30; i++ {
		eps = append(eps, mk(featured, fmt.Sprintf("f-%02d", i), time.Duration(i)*time.Second))
	}
	eps = append(eps, mk(victim, "v-1", time.Minute), mk(victim, "v-2", 2*time.Minute))
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, eps); err != nil {
		t.Fatal(err)
	}
	// Account A spams reports: full 50-feed snapshot each time, cycling a
	// now_playing hint across each of its 50 feeds.
	for i, u := range aURLs {
		reportAccount(t, f, "acct-a", PodcastFeedsRequest{
			Feeds: aFeeds,
			NowPlaying: &PodcastNowPlaying{
				FeedURL: u, EpisodeGUID: fmt.Sprintf("a-%02d-0", i), AudioURL: "https://cdn.example.test/a.mp3",
			},
		})
	}
	// At most 2 active hints per user, at most 1 per feed, and only A's newest
	// 2 feeds remain (its oldest were evicted).
	np, err := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), podcastNowPlayingIndexKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(np.NowPlaying) != 2 {
		t.Fatalf("AF11: active hints = %d, want 2 (per-user cap): %+v", len(np.NowPlaying), np.NowPlaying)
	}
	feedsSeen := map[string]bool{}
	for _, h := range np.NowPlaying {
		if h.UserID != "acct-a" {
			t.Fatalf("AF11: hint user = %q, want acct-a", h.UserID)
		}
		if feedsSeen[h.Feed] {
			t.Fatalf("AF11: duplicate hint for feed %s", h.Feed)
		}
		feedsSeen[h.Feed] = true
		if h.Feed == aURLs[0] {
			t.Fatalf("AF11: oldest A hint for %s was not evicted", h.Feed)
		}
	}
	// A flood report of an invalid/hint for B's feed cannot hijack it either.
	queue, err := f.svc.ListPodcastEpisodes(ctx, false, time.Time{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	var featuredCount, victimCount int
	for _, e := range queue {
		if strings.HasPrefix(e.GUID, "f-") {
			featuredCount++
		}
		if strings.HasPrefix(e.GUID, "v-") {
			victimCount++
		}
	}
	if featuredCount == 0 {
		t.Fatalf("AF11: featured episodes starved: %d of queue %d", featuredCount, len(queue))
	}
	if victimCount == 0 {
		t.Fatalf("AF11: account B's subscribed feed starved by A's hints: %d of queue %d", victimCount, len(queue))
	}
	// Featured guarantee: at least ceil(limit/2) featured episodes when enough
	// exist (30 featured episodes exist here, so all 30 are taken).
	wantFeatured := min(30, (len(queue)+1)/2)
	if featuredCount < wantFeatured {
		t.Fatalf("AF11: featured share = %d of %d, want at least %d", featuredCount, len(queue), wantFeatured)
	}
	// Phase 1 ordering: report a newer hint on A's second-latest feed and an
	// older one on B's feed; the newer hint's episode comes first.
	reportAccount(t, f, "acct-b", PodcastFeedsRequest{
		Feeds:      []PodcastFeedReport{{FeedURL: victim, Title: "V"}},
		NowPlaying: &PodcastNowPlaying{FeedURL: victim, EpisodeGUID: "v-1", AudioURL: "https://cdn.example.test/v.mp3"},
	})
	time.Sleep(1100 * time.Millisecond)
	reportAccount(t, f, "acct-a", PodcastFeedsRequest{
		Feeds:      aFeeds,
		NowPlaying: &PodcastNowPlaying{FeedURL: aURLs[0], EpisodeGUID: "a-00-0", AudioURL: "https://cdn.example.test/a.mp3"},
	})
	queue, err = f.svc.ListPodcastEpisodes(ctx, false, time.Time{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	// A only has 2 active hints; the newest hint is A's a-00-0, which must be
	// ahead of B's older v-1 hint.
	posA, posB := -1, -1
	for i, e := range queue {
		if e.GUID == "a-00-0" && posA == -1 {
			posA = i
		}
		if e.GUID == "v-1" && posB == -1 {
			posB = i
		}
	}
	if posA == -1 || posB == -1 || posA > posB {
		t.Fatalf("AF11: fresh hint positions A=%d B=%d (queue %d), want A first", posA, posB, len(queue))
	}
}

// AF12. The 256 KiB body cap admits the largest valid 50-feed report with
// maximum-length URLs (>100 KiB), and a malformed optional now_playing does
// not fail the report or drop it through the HTTP handler either.
func TestAF12_LargeValidReportAndLenientNowPlayingOverHTTP(t *testing.T) {
	f := newFrontFixture(t)
	h := NewHandler(f.svc)
	var reports []PodcastFeedReport
	for i := 0; i < podcastMaxFeedsPerReport; i++ {
		prefix := fmt.Sprintf("https://feed%02d.example.test/", i)
		url := prefix + strings.Repeat("a", podcastMaxURLBytes-len(prefix))
		reports = append(reports, PodcastFeedReport{FeedURL: url, Title: strings.Repeat("T", podcastMaxTitleBytes)})
	}
	reqBody, err := json.Marshal(map[string]any{
		"feeds": reports,
		"now_playing": map[string]any{
			"feed_url": "http://10.0.0.5/f.xml", "episode_guid": "", "audio_url": "https://cdn.example.test/a.mp3",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(reqBody) <= 100<<10 || len(reqBody) >= podcastAccountFeedsMaxBody {
		t.Fatalf("AF12: test body is %d bytes, want >100 KiB and <256 KiB", len(reqBody))
	}
	req := internalPodcastRequest(http.MethodPost, PodcastAccountFeedsPath, string(reqBody))
	req.Header.Set("X-Authenticated-User", "acct-big")
	rec := httptest.NewRecorder()
	h.HandlePodcastAccountFeeds(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("AF12: >100KiB valid 50-feed report = %d %s", rec.Code, rec.Body)
	}
	var got PodcastFeedsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !got.OK || got.Feeds != podcastMaxFeedsPerReport || got.Skipped != 0 {
		t.Fatalf("AF12: answer = %s (err %v)", rec.Body, err)
	}
	feeds := operatorFeeds(t, f)
	if len(feeds) != podcastMaxFeedsPerReport {
		t.Fatalf("AF12: roster has %d feeds, want %d", len(feeds), podcastMaxFeedsPerReport)
	}
	np, _ := f.svc.getPodcastIndex(context.Background(), f.svc.ogStore(), podcastNowPlayingIndexKey)
	if len(np.NowPlaying) != 0 {
		t.Fatalf("AF12: malformed now_playing was stored: %+v", np.NowPlaying)
	}
}

// AF13. Operator roster pagination: 650 long (~2 KiB) URL feeds are returned
// across pages, every page is well under the proxy's 4 MiB cap, and the
// response carries feeds/next_offset/has_more.
func TestAF13_OperatorRosterPaginationBoundsPageSizeAndReturnsAll(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	const total = 650
	var all []string
	var listings []PodcastFeedListing
	for i := 0; i < total; i++ {
		prefix := fmt.Sprintf("https://long%03d.example.test/", i)
		u := prefix + strings.Repeat("b", 1980-len(prefix))
		all = append(all, u)
		listings = append(listings, PodcastFeedListing{FeedURL: u, Title: fmt.Sprintf("Feed %03d", i)})
	}
	for start := 0; start < len(listings); start += podcastMaxEpisodesPerRequest {
		end := min(start+podcastMaxEpisodesPerRequest, len(listings))
		if _, err := f.svc.SetPodcastFeedsListed(ctx, listings[start:end], true); err != nil {
			t.Fatalf("AF13: list feeds %d-%d: %v", start, end, err)
		}
	}
	h := NewHandler(f.svc)
	seen := map[string]bool{}
	offset := 0
	pages := 0
	for {
		req := internalPodcastRequest(http.MethodGet, fmt.Sprintf("%s?limit=250&offset=%d", PodcastOperatorFeedsPath, offset), "")
		rec := httptest.NewRecorder()
		h.HandlePodcastOperatorFeeds(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("AF13: page offset %d = %d %s", offset, rec.Code, rec.Body)
		}
		if rec.Body.Len() >= 4<<20 {
			t.Fatalf("AF13: page offset %d body = %d bytes, want < 4 MiB", offset, rec.Body.Len())
		}
		var page struct {
			Feeds      []PodcastOperatorFeed `json:"feeds"`
			NextOffset int                   `json:"next_offset"`
			HasMore    bool                  `json:"has_more"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Feeds {
			if seen[item.FeedURL] {
				t.Fatalf("AF13: duplicate feed across pages: %s", item.FeedURL)
			}
			seen[item.FeedURL] = true
		}
		pages++
		if !page.HasMore {
			if len(page.Feeds) == 0 && total > 0 && offset < total {
				t.Fatalf("AF13: empty page at offset %d with has_more false", offset)
			}
			break
		}
		if page.NextOffset <= offset || len(page.Feeds) == 0 {
			t.Fatalf("AF13: bad next_offset %d (offset %d, len %d)", page.NextOffset, offset, len(page.Feeds))
		}
		offset = page.NextOffset
		if pages > 20 {
			t.Fatal("AF13: pagination did not terminate")
		}
	}
	if len(seen) != total {
		t.Fatalf("AF13: paginated roster returned %d distinct feeds, want %d", len(seen), total)
	}
	for _, u := range all {
		if !seen[u] {
			t.Fatalf("AF13: feed missing after pagination: %s", u)
		}
	}
	// Invalid pagination values are 400.
	for _, q := range []string{"limit=0", "limit=x", "offset=-1", "offset=x"} {
		req := internalPodcastRequest(http.MethodGet, PodcastOperatorFeedsPath+"?"+q, "")
		rec := httptest.NewRecorder()
		h.HandlePodcastOperatorFeeds(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("AF13: %s = %d, want 400", q, rec.Code)
		}
	}
	// The compatibility wrapper still returns the full roster.
	full, err := f.svc.ListPodcastOperatorFeeds(ctx)
	if err != nil || len(full) != total {
		t.Fatalf("AF13: ListPodcastOperatorFeeds = %d err=%v, want %d", len(full), err, total)
	}
}

// AF14. An empty featured feed's migrated index document serializes
// feed_indexed:true so a second listing triggers zero legacy fallback scans.
func TestAF14_EmptyFeaturedFeedWritesIndexedMarkerAndIsNotRescanned(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	feed := "https://empty-featured.example.test/f.xml"
	listFeeds(t, f, feed)
	if _, err := f.svc.ListPodcastEpisodes(ctx, true, time.Time{}, 50); err != nil {
		t.Fatalf("AF14 first listing: %v", err)
	}
	key := podcastFeedEpisodeIndexKey(feed)
	idx, err := f.svc.getPodcastIndex(ctx, f.svc.ogStore(), key)
	if err != nil || !idx.FeedIndexed || len(idx.EpisodeIDs) != 0 {
		t.Fatalf("AF14 migrated empty index = %+v err=%v, want feed_indexed true and zero IDs", idx, err)
	}
	canonical, err := podcastCanonical(ogKindPodcastIndex, key)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := f.svc.ogStore().GetObject(ctx, canonical)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(obj.Body, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["feed_indexed"] != true {
		t.Fatalf("AF14 empty index body = %s, want feed_indexed:true", obj.Body)
	}
	before := f.store.RetrievalSnapshot().Ops[retrievalListObjects].Calls
	if _, err := f.svc.ListPodcastEpisodes(ctx, true, time.Time{}, 50); err != nil {
		t.Fatalf("AF14 second listing: %v", err)
	}
	after := f.store.RetrievalSnapshot().Ops[retrievalListObjects].Calls
	if after != before {
		t.Fatalf("AF14 second listing made %d list_objects calls, want 0 fallback scans", after-before)
	}
}

// AF15. Rotating fair cursors reach a lexicographically late subscribed feed
// across successive listings even when 50 attacker feeds and 50 pending featured
// episodes fill the first 100-episode batch.
func TestAF15_ListEpisodesRotatesFairCursorAcrossCalls(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	featured := "https://featured.example.test/f.xml"
	victim := "https://zzz-victim.example.test/v.xml"
	listFeeds(t, f, featured)
	var attackerURLs []string
	var attackerFeeds []PodcastFeedReport
	for i := 0; i < 50; i++ {
		u := fmt.Sprintf("https://a%02d.example.test/f.xml", i)
		attackerURLs = append(attackerURLs, u)
		attackerFeeds = append(attackerFeeds, PodcastFeedReport{FeedURL: u, Title: fmt.Sprintf("Attacker %d", i)})
	}
	reportAccount(t, f, "acct-attacker", PodcastFeedsRequest{Feeds: attackerFeeds})
	reportAccount(t, f, "acct-victim", accountFeedsReq(victim))

	base := time.Now().UTC().Add(-30 * time.Hour)
	var eps []PodcastEpisodeIn
	mk := func(feed, guid string, off time.Duration) PodcastEpisodeIn {
		e := podcastFixtureEpisode(guid, 600)
		e.FeedURL = feed
		e.Published = base.Add(off).Format(time.RFC3339)
		return e
	}
	for i := 0; i < 50; i++ {
		eps = append(eps, mk(featured, fmt.Sprintf("f-%02d", i), time.Duration(i)*time.Minute))
	}
	for i, u := range attackerURLs {
		eps = append(eps, mk(u, fmt.Sprintf("a-%02d", i), time.Duration(i)*time.Minute))
	}
	eps = append(eps, mk(victim, "v-1", time.Hour))
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, eps); err != nil {
		t.Fatal(err)
	}
	sawVictim := false
	for call := 0; call < 2; call++ {
		queue, err := f.svc.ListPodcastEpisodes(ctx, true, time.Time{}, 100)
		if err != nil {
			t.Fatalf("AF15 call %d: %v", call, err)
		}
		for _, e := range queue {
			if n, nerr := NormalizeFeedURL(e.FeedURL); nerr == nil && n == victim {
				sawVictim = true
			}
		}
	}
	if !sawVictim {
		t.Fatal("AF15: victim feed was never returned across two ListPodcastEpisodes calls")
	}
}

// AF16. &-heavy 2 KiB URLs are escaped 6x by encoding/json; every roster page
// stays under 2 MiB and walking next_offset yields all 400 feeds exactly once.
func TestAF16_OperatorRosterByteBudgetWithAmpersandHeavyURLs(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	if podcastOperatorFeedsDefaultLimit != 200 || podcastOperatorFeedsMaxLimit != 500 {
		t.Fatalf("AF16 roster defaults = %d/%d, want 200/500", podcastOperatorFeedsDefaultLimit, podcastOperatorFeedsMaxLimit)
	}
	const total = 400
	all := map[string]bool{}
	var listings []PodcastFeedListing
	for i := 0; i < total; i++ {
		prefix := fmt.Sprintf("https://amp%03d.example.test/?", i)
		u := prefix + strings.Repeat("&", podcastMaxURLBytes-len(prefix))
		all[u] = true
		listings = append(listings, PodcastFeedListing{FeedURL: u, Title: fmt.Sprintf("Amp %03d", i)})
	}
	for start := 0; start < len(listings); start += podcastMaxEpisodesPerRequest {
		end := min(start+podcastMaxEpisodesPerRequest, len(listings))
		if _, err := f.svc.SetPodcastFeedsListed(ctx, listings[start:end], true); err != nil {
			t.Fatalf("AF16 list feeds %d-%d: %v", start, end, err)
		}
	}
	h := NewHandler(f.svc)
	seen := map[string]bool{}
	offset := 0
	pages := 0
	for {
		req := internalPodcastRequest(http.MethodGet, fmt.Sprintf("%s?offset=%d", PodcastOperatorFeedsPath, offset), "")
		rec := httptest.NewRecorder()
		h.HandlePodcastOperatorFeeds(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("AF16 page offset %d = %d %s", offset, rec.Code, rec.Body)
		}
		if rec.Body.Len() >= 2<<20 {
			t.Fatalf("AF16 page offset %d body = %d bytes, want < 2 MiB", offset, rec.Body.Len())
		}
		var page struct {
			Feeds      []PodcastOperatorFeed `json:"feeds"`
			NextOffset int                   `json:"next_offset"`
			HasMore    bool                  `json:"has_more"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		marshaled, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		if len(marshaled) >= 2<<20 {
			t.Fatalf("AF16 re-marshaled page offset %d = %d bytes, want < 2 MiB", offset, len(marshaled))
		}
		if len(page.Feeds) == 0 || len(page.Feeds) > podcastOperatorFeedsDefaultLimit {
			t.Fatalf("AF16 page offset %d has %d feeds, want 1..%d", offset, len(page.Feeds), podcastOperatorFeedsDefaultLimit)
		}
		for _, item := range page.Feeds {
			if !all[item.FeedURL] {
				t.Fatalf("AF16 unexpected feed URL %q", item.FeedURL)
			}
			if seen[item.FeedURL] {
				t.Fatalf("AF16 duplicate feed across pages: %s", item.FeedURL)
			}
			seen[item.FeedURL] = true
		}
		pages++
		if !page.HasMore {
			break
		}
		if page.NextOffset <= offset || len(page.Feeds) == 0 {
			t.Fatalf("AF16 bad next_offset %d (offset %d len %d)", page.NextOffset, offset, len(page.Feeds))
		}
		offset = page.NextOffset
		if pages > 20 {
			t.Fatal("AF16 pagination did not terminate")
		}
	}
	if pages < 2 {
		t.Fatalf("AF16 paginated %d pages, want at least 2 under the byte budget", pages)
	}
	if len(seen) != total {
		t.Fatalf("AF16 walked %d distinct feeds, want %d", len(seen), total)
	}
}

// AF17. Crash-retry idempotency for ReportPodcastFeeds unsubscribe: restore
// account A's snapshot (simulating a crash before the snapshot write) after
// A's unsubscribe wrote the follower set/counts, then retry A's unsubscribe;
// account B's count stays 1, feed row and feed_eps survive, and B still reads
// the transcript.
func TestAF17_CrashRetryUnsubscribeNeverDoubleDecrementsAnotherAccount(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	feed := "https://shared-unsub.example.test/x.xml"
	reportAccount(t, f, "acct-a", accountFeedsReq(feed))
	reportAccount(t, f, "acct-b", accountFeedsReq(feed))
	e := podcastFixtureEpisode("g-shared", 600)
	e.FeedURL = feed
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{e}); err != nil {
		t.Fatal(err)
	}
	seedTranscript(t, f, PodcastEpisodeID(feed, "g-shared"), 600, "shared words", nil)
	og := f.svc.ogStore()
	idx, err := f.svc.getPodcastIndex(ctx, og, podcastAccountFeedsIndexKey)
	if err != nil || idx.AccountFeeds[feed] != 2 {
		t.Fatalf("AF17 setup counts = %+v err=%v, want 2", idx.AccountFeeds, err)
	}
	fDoc, err := f.svc.getPodcastIndex(ctx, og, podcastFeedFollowersKey(feed))
	if err != nil || len(fDoc.FollowerHashes) != 2 || len(podcastFollowerSet(fDoc.FollowerHashes)) != 2 {
		t.Fatalf("AF17 setup follower set = %+v err=%v, want 2 hashes", fDoc.FollowerHashes, err)
	}
	fCanonical, _ := podcastCanonical(ogKindPodcastIndex, podcastFeedFollowersKey(feed))
	fObj, err := og.GetObject(ctx, fCanonical)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(fObj.Body), "acct-a") || strings.Contains(string(fObj.Body), "acct-b") {
		t.Fatalf("AF17 follower set leaked raw account id: %s", fObj.Body)
	}

	oldDoc := mustPodcastAccountDoc(t, f, "acct-a")
	reportAccount(t, f, "acct-a", PodcastFeedsRequest{})
	// Simulate crash after follower set/counts wrote but before snapshot write.
	if err := f.svc.putPodcastAccountFeeds(ctx, og, "acct-a", oldDoc, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	// Retry A's unsubscribe.
	reportAccount(t, f, "acct-a", PodcastFeedsRequest{})

	idx, err = f.svc.getPodcastIndex(ctx, og, podcastAccountFeedsIndexKey)
	if err != nil || idx.AccountFeeds[feed] != 1 {
		t.Fatalf("AF17 retry counts = %+v err=%v, want B's count still 1", idx.AccountFeeds, err)
	}
	fDoc, err = f.svc.getPodcastIndex(ctx, og, podcastFeedFollowersKey(feed))
	if err != nil || len(fDoc.FollowerHashes) != 1 {
		t.Fatalf("AF17 retry follower set = %+v err=%v, want 1 hash", fDoc.FollowerHashes, err)
	}
	if row, err := f.svc.getPodcastFeed(ctx, og, feed); err != nil || row == nil {
		t.Fatalf("AF17 shared feed row lost after retry: row=%+v err=%v", row, err)
	}
	if epIdx, err := f.svc.getPodcastIndex(ctx, og, podcastFeedEpisodeIndexKey(feed)); err != nil || len(epIdx.EpisodeIDs) != 1 {
		t.Fatalf("AF17 shared feed_eps lost after retry: %+v err=%v", epIdx, err)
	}
	if tr, err := f.svc.GetPodcastTranscriptFor(ctx, feed, "g-shared", "acct-b"); err != nil || tr == nil {
		t.Fatalf("AF17 B lost transcript access after retry: %+v err=%v", tr, err)
	}
}

// AF18. Crash-retry idempotency for purgePodcastAccountFeeds: restore account
// A's snapshot after A was purged (simulating crash before snapshot delete),
// then retry A's purge; B's count stays 1 and feed X, feed_eps and transcript
// access survive.
func TestAF18_CrashRetryPurgeNeverDoubleDecrementsAnotherAccount(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	feed := "https://shared-purge.example.test/x.xml"
	reportAccount(t, f, "acct-a", accountFeedsReq(feed))
	reportAccount(t, f, "acct-b", accountFeedsReq(feed))
	e := podcastFixtureEpisode("g-shared", 600)
	e.FeedURL = feed
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{e}); err != nil {
		t.Fatal(err)
	}
	seedTranscript(t, f, PodcastEpisodeID(feed, "g-shared"), 600, "shared words", nil)
	og := f.svc.ogStore()
	oldDoc := mustPodcastAccountDoc(t, f, "acct-a")
	if _, err := f.svc.PurgeAccountData(ctx, "acct-a", nil, acctOld, acctNow); err != nil {
		t.Fatalf("AF18 first purge: %v", err)
	}
	// Simulate crash before the account snapshot document was deleted.
	if err := f.svc.putPodcastAccountFeeds(ctx, og, "acct-a", oldDoc, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.PurgeAccountData(ctx, "acct-a", nil, acctOld, acctNow); err != nil {
		t.Fatalf("AF18 retry purge: %v", err)
	}
	idx, err := f.svc.getPodcastIndex(ctx, og, podcastAccountFeedsIndexKey)
	if err != nil || idx.AccountFeeds[feed] != 1 {
		t.Fatalf("AF18 retry counts = %+v err=%v, want B's count still 1", idx.AccountFeeds, err)
	}
	fDoc, err := f.svc.getPodcastIndex(ctx, og, podcastFeedFollowersKey(feed))
	if err != nil || len(fDoc.FollowerHashes) != 1 {
		t.Fatalf("AF18 retry follower set = %+v err=%v, want 1 hash", fDoc.FollowerHashes, err)
	}
	if row, err := f.svc.getPodcastFeed(ctx, og, feed); err != nil || row == nil {
		t.Fatalf("AF18 shared feed row lost after retry: row=%+v err=%v", row, err)
	}
	if epIdx, err := f.svc.getPodcastIndex(ctx, og, podcastFeedEpisodeIndexKey(feed)); err != nil || len(epIdx.EpisodeIDs) != 1 {
		t.Fatalf("AF18 shared feed_eps lost after retry: %+v err=%v", epIdx, err)
	}
	if tr, err := f.svc.GetPodcastTranscriptFor(ctx, feed, "g-shared", "acct-b"); err != nil || tr == nil {
		t.Fatalf("AF18 B lost transcript access after retry: %+v err=%v", tr, err)
	}
}

// Local test helper to avoid repeating the fixture feed setup.
func PodcastFixtureEpisodeForKey(guid, feed string) PodcastEpisodeIn {
	e := podcastFixtureEpisode(guid, 600)
	e.FeedURL, e.Show = feed, "Private Show"
	return e
}
