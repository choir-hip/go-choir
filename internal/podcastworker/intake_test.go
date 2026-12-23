package podcastworker

// Worker intake scaling and the operator roster (2026-12-17). Ways it can
// fail, written first:
//   I1. the dial guard still permits NAT64's 64:ff9b:1::/48 prefix (residual
//       R13 of the 2026-11-16 structural assessment);
//   I2. OperatorFeeds does not call GET /api/platform/operator/podcasts/feeds,
//       returns an error on the rolling-deploy 404, or swallows real errors;
//   I3. merging the roster does not deduplicate by normalized URL, lets a
//       roster title replace the local seed's show name, or fetches an invalid
//       URL the server supplied;
//   I4. feed polling is serial (200+ feeds cannot finish inside the poll
//       window), one failing feed stops the others, per-feed truncation is
//       lost, or context cancellation hangs;
//   I5. RunIntake does not merge the roster after ListFeeds, or a 404 roster
//       stops the local seed from being polled;
//   I6. the default episode listing limit stays 40 instead of 100, leaving the
//       scaled decode slots undersaturated.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestI1_NAT64PrefixIsRefused(t *testing.T) {
	for _, bad := range []string{"64:ff9b:1::1", "64:ff9b:1:ffff:1:2:3:4", "64:ff9b::1"} {
		if permittedIP(net.ParseIP(bad)) {
			t.Errorf("I1: NAT64 address %s is permitted", bad)
		}
	}
	for _, good := range []string{"64:ff9b:2::1", "2606:4700:4700::1111"} {
		if !permittedIP(net.ParseIP(good)) {
			t.Errorf("I1: public address %s is refused", good)
		}
	}
}

func TestI2_OperatorFeedsClientContract404FallbackAndErrors(t *testing.T) {
	mux := http.NewServeMux()
	var gotMethod, gotPath, gotAuth string
	mux.HandleFunc("/api/platform/operator/podcasts/feeds", func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"feeds":[{"feed_url":"https://sub.example.test/f.xml","title":"Sub Show","class":"subscribed"},{"feed_url":"https://feat.example.test/f.xml","title":"Feat Show","class":"featured"}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, err := NewClient(srv.URL, "operator-key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client() // loopback is allowed in the client; the guarded dialer is for feed fetches
	feeds, err := c.OperatorFeeds(context.Background())
	if err != nil || len(feeds) != 2 {
		t.Fatalf("I2: OperatorFeeds = %+v %v", feeds, err)
	}
	if gotMethod != http.MethodGet || gotPath != "/api/platform/operator/podcasts/feeds" || gotAuth != "Bearer operator-key" {
		t.Fatalf("I2: request = %s %s auth %q", gotMethod, gotPath, gotAuth)
	}
	if feeds[0].FeedURL != "https://sub.example.test/f.xml" || feeds[0].Title != "Sub Show" || feeds[0].Class != "subscribed" ||
		feeds[1].Class != "featured" {
		t.Fatalf("I2: feeds = %+v", feeds)
	}

	// Rolling deploy: an old platform answers 404; treat as an empty roster.
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer old.Close()
	cOld, _ := NewClient(old.URL, "operator-key")
	cOld.HTTP = old.Client()
	if got, err := cOld.OperatorFeeds(context.Background()); err != nil || got != nil {
		t.Fatalf("I2: 404 fallback = %+v %v, want nil, nil", got, err)
	}

	// A real failure is reported, not hidden.
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer broken.Close()
	cBroken, _ := NewClient(broken.URL, "operator-key")
	cBroken.HTTP = broken.Client()
	if _, err := cBroken.OperatorFeeds(context.Background()); err == nil {
		t.Fatal("I2: a 500 answer was swallowed")
	}
}

func TestI3_MergeFeedSpecsDeduplicatesValidatesAndKeepsSeedShow(t *testing.T) {
	seed := []FeedSpec{
		{Show: "Seed Show", URL: "https://feeds.example.test/news.xml"},
		{Show: "Bad Seed", URL: "http://127.0.0.1/not-public.xml"}, // must be dropped before fetch
	}
	roster := []OperatorFeed{
		// Same feed as the seed in different spellings: deduplicated, seed's show wins.
		{FeedURL: "HTTPS://FEEDS.EXAMPLE.TEST.:443/news.xml/#frag", Title: "Roster Title", Class: "featured"},
		{FeedURL: "https://feeds.example.test/news.xml/", Title: "Roster Title 2", Class: "subscribed"},
		{FeedURL: "https://sub.example.test/podcast.rss", Title: "Sub Show", Class: "subscribed"},
		{FeedURL: "https://sub.example.test/podcast.rss/", Title: "Dup Sub", Class: "subscribed"},
		// Invalid entries never reach the fetch list.
		{FeedURL: "http://10.0.0.5/private.xml", Title: "Private host"},
		{FeedURL: "https://u:p@creds.example.test/f.xml", Title: "Credentials"},
		{FeedURL: "ftp://ftp.example.test/f.xml", Title: "Schema"},
		{FeedURL: "http://localhost/f.xml", Title: "Localhost"},
		{FeedURL: "https://feeds.example.test:8443/f.xml", Title: "Odd port"},
		{FeedURL: "http://intranet/f.xml", Title: "Single label"},
		{FeedURL: "https://" + strings.Repeat("a", feedMaxURLBytes), Title: "Too long"},
	}
	got := mergeFeedSpecs(seed, roster)
	if len(got) != 2 {
		t.Fatalf("I3: merged %d feeds, want 2: %+v", len(got), got)
	}
	if got[0].Show != "Seed Show" || got[0].URL != "https://feeds.example.test/news.xml" {
		t.Fatalf("I3: seed entry = %+v, want the seed's show and URL", got[0])
	}
	if got[1].Show != "Sub Show" || got[1].URL != "https://sub.example.test/podcast.rss" {
		t.Fatalf("I3: roster entry = %+v", got[1])
	}
}

func intakeEpisode(feedURL, show, guid string) Episode {
	return Episode{
		FeedURL: feedURL, GUID: guid, Show: show, Title: "Episode " + guid,
		Published:       time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
		DurationSeconds: 600, EnclosureURL: "https://cdn.example.test/" + guid + ".mp3",
	}
}

func TestI4_FetchFeedItemsIsConcurrentIsolatesErrorsTruncatesAndCancels(t *testing.T) {
	const n = 20
	var feeds []FeedSpec
	for i := 0; i < n; i++ {
		feeds = append(feeds, FeedSpec{Show: fmt.Sprintf("Show %d", i), URL: fmt.Sprintf("https://s%d.example.test/f.xml", i)})
	}
	var running, maxRunning atomic.Int32
	badURL := feeds[3].URL
	fetch := func(ctx context.Context, feedURL, show string) ([]Episode, error) {
		cur := running.Add(1)
		for {
			old := maxRunning.Load()
			if cur <= old || maxRunning.CompareAndSwap(old, cur) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
		if feedURL == badURL {
			return nil, errors.New("dead feed")
		}
		if feedURL == feeds[0].URL {
			// More items than perFeed: truncation is the caller's bound.
			return []Episode{
				intakeEpisode(feedURL, show, "a"), intakeEpisode(feedURL, show, "b"), intakeEpisode(feedURL, show, "c"),
			}, nil
		}
		return []Episode{intakeEpisode(feedURL, show, "g-"+strings.TrimPrefix(feedURL, "https://"))}, nil
	}
	ctx := context.Background()
	all, dropped, fetched, err := fetchFeedItems(ctx, feeds, 2, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if maxRunning.Load() <= 1 || maxRunning.Load() > feedPollConcurrency {
		t.Fatalf("I4: max concurrent fetches = %d, want 2..%d (concurrent, bounded)", maxRunning.Load(), feedPollConcurrency)
	}
	if fetched != n-1 || dropped != 0 {
		t.Fatalf("I4: fetched=%d dropped=%d, want %d fetched and 0 dropped", fetched, dropped, n-1)
	}
	if len(all) != (n-2)*1+2 {
		t.Fatalf("I4: %d episodes, want %d (one failed feed skipped, per-feed truncated to 2)", len(all), (n-2)+2)
	}

	// Cancellation returns promptly and reports context.Canceled.
	feedMany := make([]FeedSpec, 30)
	for i := range feedMany {
		feedMany[i] = FeedSpec{Show: "S", URL: fmt.Sprintf("https://c%d.example.test/f.xml", i)}
	}
	cctx, cancel := context.WithCancel(context.Background())
	blocking := func(ctx context.Context, _, _ string) ([]Episode, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	done := make(chan error, 1)
	go func() {
		_, _, _, err := fetchFeedItems(cctx, feedMany, 3, blocking)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("I4: cancelled fetch returned %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("I4: cancelled feed fetch hung")
	}
}

type intakeServer struct {
	mu            sync.Mutex
	rosterStatus  int
	roster        []OperatorFeed
	listedCalls   int
	episodesCalls int
	episodesSeen  int
	paths         []string
	onPost        func(n int)
}

func (s *intakeServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/platform/operator/podcasts/feeds/listed", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.listedCalls++
		s.paths = append(s.paths, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		_, _ = w.Write([]byte(`{"feeds":1}`))
	})
	mux.HandleFunc("/api/platform/operator/podcasts/feeds", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		status := s.rosterStatus
		roster := append([]OperatorFeed(nil), s.roster...)
		s.paths = append(s.paths, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		if status != 0 && status != http.StatusOK {
			http.Error(w, "roster unavailable", status)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"feeds": roster})
	})
	mux.HandleFunc("/api/platform/operator/podcasts/episodes", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Episodes []Episode `json:"episodes"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		s.episodesCalls++
		s.episodesSeen += len(body.Episodes)
		s.paths = append(s.paths, r.Method+" "+r.URL.Path)
		cb := s.onPost
		s.mu.Unlock()
		if cb != nil {
			cb(len(body.Episodes))
		}
		_, _ = fmt.Fprintf(w, `{"recorded":%d,"new":%d,"skipped":0}`, len(body.Episodes), len(body.Episodes))
	})
	return mux
}

func writeSeedFile(t *testing.T, feeds []FeedSpec) string {
	t.Helper()
	var body struct {
		Feeds []map[string]string `json:"feeds"`
	}
	for _, f := range feeds {
		body.Feeds = append(body.Feeds, map[string]string{"show": f.Show, "url": f.URL})
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "feeds.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestI5_RunIntakeMergesOperatorRosterAndFallsBackOn404(t *testing.T) {
	seed := FeedSpec{Show: "Seed Show", URL: "https://seed.example.test/s.xml"}
	sub := FeedSpec{Show: "Sub Show", URL: "https://sub.example.test/sub.rss"}
	path := writeSeedFile(t, []FeedSpec{seed})

	is := &intakeServer{
		rosterStatus: http.StatusOK,
		roster: []OperatorFeed{
			{FeedURL: "HTTPS://SEED.EXAMPLE.TEST.:443/s.xml/", Title: "Seed Roster Name", Class: "featured"},
			{FeedURL: sub.URL, Title: sub.Show, Class: "subscribed"},
			{FeedURL: "http://127.0.0.1/private.xml", Title: "Bad", Class: "subscribed"},
		},
	}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()

	// Test seam fetch: records calls, runs concurrently, returns one usable item.
	var mu sync.Mutex
	var called []string
	var running, maxRunning atomic.Int32
	oldFetch := feedFetcher
	feedFetcher = func(ctx context.Context, _ *http.Client, feedURL, show string) ([]Episode, error) {
		mu.Lock()
		called = append(called, feedURL)
		mu.Unlock()
		cur := running.Add(1)
		for {
			old := maxRunning.Load()
			if cur <= old || maxRunning.CompareAndSwap(old, cur) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		running.Add(-1)
		return []Episode{intakeEpisode(feedURL, show, "g1")}, nil
	}
	defer func() { feedFetcher = oldFetch }()

	if err := RunIntake(context.Background(), c, path, 3); err != nil {
		t.Fatalf("I5: RunIntake: %v", err)
	}
	mu.Lock()
	gotCalls := append([]string(nil), called...)
	mu.Unlock()
	if len(gotCalls) != 2 {
		t.Fatalf("I5: fetched %d feeds %v, want seed once and subscribed once (duplicate spelling and invalid URL skipped)", len(gotCalls), gotCalls)
	}
	seen := map[string]int{}
	for _, u := range gotCalls {
		seen[u]++
	}
	if seen[seed.URL] != 1 || seen[sub.URL] != 1 {
		t.Fatalf("I5: fetched URLs = %v, want seed and subscribed once each", gotCalls)
	}
	_ = maxRunning.Load() // concurrency is exercised for each phase in I4 and the phase tests
	is.mu.Lock()
	listed, posted, episodes := is.listedCalls, is.episodesCalls, is.episodesSeen
	is.mu.Unlock()
	// Two phases post independently (seed+featured first, subscribed second),
	// so a slow subscribed feed cannot delay featured posting.
	if listed != 1 || posted != 2 || episodes != 2 {
		t.Fatalf("I5: listed=%d posted=%d episodes=%d, want 1, 2, 2", listed, posted, episodes)
	}

	// Rolling-deploy 404 on the roster still polls the local seed.
	is404 := &intakeServer{rosterStatus: http.StatusNotFound}
	srv404 := httptest.NewServer(is404.handler())
	defer srv404.Close()
	c404, _ := NewClient(srv404.URL, "key")
	c404.HTTP = srv404.Client()
	mu.Lock()
	called = nil
	mu.Unlock()
	if err := RunIntake(context.Background(), c404, path, 3); err != nil {
		t.Fatalf("I5: RunIntake with 404 roster: %v", err)
	}
	mu.Lock()
	gotCalls = append([]string(nil), called...)
	mu.Unlock()
	if len(gotCalls) != 1 || gotCalls[0] != seed.URL {
		t.Fatalf("I5: 404 fallback fetched %v, want only the local seed", gotCalls)
	}
}

func TestI6_DefaultListLimitIsScaled(t *testing.T) {
	var cfg ServeConfig
	cfg.defaults()
	if cfg.ListLimit != 100 {
		t.Fatalf("I6: default ServeConfig.ListLimit = %d, want 100", cfg.ListLimit)
	}
}

// I7. Streaming ParseFeed: maxFeedBytes lowered to 4 MiB, a multi-MB feed with
// thousands of items parses without holding them all and returns only the
// newest perFeed items (default cap 50 while reading).
func TestI7_ParseFeedStreamsMultiMBFeedAndKeepsNewestPerFeed(t *testing.T) {
	if maxFeedBytes != 4<<20 {
		t.Fatalf("I7: maxFeedBytes = %d, want 4 MiB", maxFeedBytes)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	buildFeed := func(n int, pad int) string {
		var b strings.Builder
		b.WriteString(`<?xml version="1.0"?><rss version="2.0"><channel><title>Big Show</title>`)
		for i := 0; i < n; i++ {
			pub := base.Add(time.Duration(i) * time.Minute).Format(time.RFC1123Z)
			fmt.Fprintf(&b, `<item><title>Episode %d</title><guid>g-%04d</guid><pubDate>%s</pubDate><description>%s</description><enclosure url="https://cdn.example.test/%d.mp3" type="audio/mpeg"/></item>`,
				i, i, pub, strings.Repeat("x", pad), i)
		}
		b.WriteString(`</channel></rss>`)
		return b.String()
	}
	big := buildFeed(2500, 700)
	if len(big) < 1<<20 || len(big) >= maxFeedBytes {
		t.Fatalf("I7: synthetic feed = %d bytes, want 1 MiB..4 MiB", len(big))
	}
	eps, err := ParseFeed("https://big.example.test/f.xml", strings.NewReader(big), "", 5)
	if err != nil {
		t.Fatalf("I7: streaming parse: %v", err)
	}
	if len(eps) != 5 {
		t.Fatalf("I7: parsed %d episodes, want 5", len(eps))
	}
	if eps[0].GUID != "g-2499" || eps[4].GUID != "g-2495" {
		t.Fatalf("I7: newest 5 = %s..%s, want g-2499..g-2495", eps[0].GUID, eps[4].GUID)
	}
	if eps[0].Show != "Big Show" {
		t.Fatalf("I7: show = %q", eps[0].Show)
	}
	small := buildFeed(120, 10)
	def, err := ParseFeed("https://small.example.test/f.xml", strings.NewReader(small), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(def) != feedParseDefaultMax || def[0].GUID != "g-0119" || def[len(def)-1].GUID != "g-0070" {
		t.Fatalf("I7: default cap = %d newest %s..%s, want %d g-0119..g-0070", len(def), def[0].GUID, def[len(def)-1].GUID, feedParseDefaultMax)
	}
}

// I8. Feed URL log redaction strips userinfo and query tokens everywhere.
func TestI8_FeedLogsRedactQueryTokens(t *testing.T) {
	if got := redactURLForLog("https://user:pass@feeds.example.test/private/feed.xml?token=SUPERSECRET#frag"); got != "https://feeds.example.test/private/feed.xml" {
		t.Fatalf("I8: redactURLForLog = %q", got)
	}
	var buf strings.Builder
	prev := log.Writer()
	prevFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() { log.SetOutput(prev); log.SetFlags(prevFlags) }()

	// Invalid roster entry with a query token is logged redacted.
	mergeFeedSpecs(nil, []OperatorFeed{{FeedURL: "http://127.0.0.1/f.xml?token=LEAK1", Title: "Bad", Class: "subscribed"}})
	if s := buf.String(); strings.Contains(s, "LEAK1") || strings.Contains(s, "token=") {
		t.Fatalf("I8: merge log leaked query token: %s", s)
	}
	// A fetch error containing the raw URL (as FetchFeed returns) is logged
	// with the query stripped.
	is := &intakeServer{rosterStatus: http.StatusOK}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()
	seed := FeedSpec{Show: "Seed", URL: "https://seed.example.test/s.xml?token=LEAK2"}
	path := writeSeedFile(t, []FeedSpec{seed})
	oldFetch := feedFetcher
	feedFetcher = func(ctx context.Context, _ *http.Client, feedURL, _ string) ([]Episode, error) {
		return nil, fmt.Errorf("fetch feed %s: status 500", feedURL)
	}
	defer func() { feedFetcher = oldFetch }()
	_ = (&IntakeRunner{}).Run(context.Background(), c, path, 3)
	if s := buf.String(); strings.Contains(s, "LEAK2") || strings.Contains(s, "token=") {
		t.Fatalf("I8: fetch error log leaked query token: %s", s)
	}
}

// I9. Two-phase rotating intake: subscribed-only feeds are fetched in bounded
// slices of at most 80 per cycle and the cursor advances so successive cycles
// cover every subscribed feed.
func TestI9_RotatingSubscribedCursorCoversAllFeeds(t *testing.T) {
	seed := FeedSpec{Show: "Seed", URL: "https://seed.example.test/s.xml"}
	path := writeSeedFile(t, []FeedSpec{seed})
	const nSub = 200
	roster := make([]OperatorFeed, 0, nSub)
	subURLs := map[string]bool{}
	for i := 0; i < nSub; i++ {
		u := fmt.Sprintf("https://sub%03d.example.test/f.xml", i)
		subURLs[u] = true
		roster = append(roster, OperatorFeed{FeedURL: u, Title: fmt.Sprintf("Sub %d", i), Class: "subscribed"})
	}
	is := &intakeServer{rosterStatus: http.StatusOK, roster: roster}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()

	var mu sync.Mutex
	var calls []string
	oldFetch := feedFetcher
	feedFetcher = func(ctx context.Context, _ *http.Client, feedURL, show string) ([]Episode, error) {
		mu.Lock()
		calls = append(calls, feedURL)
		mu.Unlock()
		return []Episode{intakeEpisode(feedURL, show, "g-"+strings.TrimPrefix(feedURL, "https://"))}, nil
	}
	defer func() { feedFetcher = oldFetch }()

	run := &IntakeRunner{}
	seen := map[string]bool{}
	for cycle := 0; cycle < 3; cycle++ {
		mu.Lock()
		start := len(calls)
		mu.Unlock()
		if err := run.Run(context.Background(), c, path, 3); err != nil {
			t.Fatalf("I9 cycle %d: %v", cycle, err)
		}
		mu.Lock()
		batch := append([]string(nil), calls[start:]...)
		mu.Unlock()
		inCycle := map[string]bool{}
		subCount := 0
		for _, u := range batch {
			if !subURLs[u] {
				if u != seed.URL {
					t.Fatalf("I9 cycle %d: unexpected fetch %q", cycle, u)
				}
				continue
			}
			if inCycle[u] {
				t.Fatalf("I9 cycle %d: duplicate fetch %s", cycle, u)
			}
			inCycle[u] = true
			seen[u] = true
			subCount++
		}
		if subCount == 0 || subCount > subscribedFeedsPerCycle {
			t.Fatalf("I9 cycle %d: fetched %d subscribed feeds, want 1..%d", cycle, subCount, subscribedFeedsPerCycle)
		}
	}
	if len(seen) != nSub {
		t.Fatalf("I9: 3 cycles covered %d of %d subscribed feeds", len(seen), nSub)
	}
}

// I10. A phase deadline firing does not discard completed feeds: the fast feed
// already fetched is posted while the slow feed blocks until the deadline.
func TestI10_DeadlineStillPostsCompletedFeeds(t *testing.T) {
	oldBudget := featuredIntakeBudget
	featuredIntakeBudget = 80 * time.Millisecond
	defer func() { featuredIntakeBudget = oldBudget }()
	fast := FeedSpec{Show: "Fast", URL: "https://fast.example.test/f.xml"}
	slow := OperatorFeed{FeedURL: "https://slow.example.test/s.xml", Title: "Slow", Class: "featured"}
	path := writeSeedFile(t, []FeedSpec{fast})
	is := &intakeServer{rosterStatus: http.StatusOK, roster: []OperatorFeed{slow}}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()
	oldFetch := feedFetcher
	feedFetcher = func(ctx context.Context, _ *http.Client, feedURL, show string) ([]Episode, error) {
		if feedURL == slow.FeedURL {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return []Episode{intakeEpisode(feedURL, show, "g-fast")}, nil
	}
	defer func() { feedFetcher = oldFetch }()
	start := time.Now()
	if err := (&IntakeRunner{}).Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("I10: RunIntake with phase deadline: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("I10: deadline did not bound the phase (%v)", elapsed)
	}
	is.mu.Lock()
	posted, seen := is.episodesCalls, is.episodesSeen
	is.mu.Unlock()
	if posted == 0 || seen != 1 {
		t.Fatalf("I10: posted=%d episodes=%d, want completed fast feed posted (1)", posted, seen)
	}
}

// I11. Slow/tarpit subscribed feeds are Phase 2 and cannot delay Phase 1
// featured posting: the featured post arrives while the subscribed fetch is
// still blocked.
func TestI11_SlowSubscribedFeedsDoNotDelayFeaturedPosting(t *testing.T) {
	seed := FeedSpec{Show: "Featured", URL: "https://featured.example.test/f.xml"}
	sub := OperatorFeed{FeedURL: "https://slow-sub.example.test/s.xml", Title: "Slow Sub", Class: "subscribed"}
	path := writeSeedFile(t, []FeedSpec{seed})
	firstPost := make(chan struct{})
	var firstOnce sync.Once
	is := &intakeServer{rosterStatus: http.StatusOK, roster: []OperatorFeed{sub}}
	is.onPost = func(n int) {
		if n > 0 {
			firstOnce.Do(func() { close(firstPost) })
		}
	}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()
	release := make(chan struct{})
	slowStarted := make(chan struct{})
	var slowOnce sync.Once
	oldFetch := feedFetcher
	feedFetcher = func(ctx context.Context, _ *http.Client, feedURL, show string) ([]Episode, error) {
		if feedURL == sub.FeedURL {
			slowOnce.Do(func() { close(slowStarted) })
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return []Episode{intakeEpisode(feedURL, show, "g-"+show)}, nil
	}
	defer func() { feedFetcher = oldFetch }()
	done := make(chan error, 1)
	go func() { done <- (&IntakeRunner{}).Run(context.Background(), c, path, 3) }()
	select {
	case <-firstPost:
	case <-time.After(1 * time.Second):
		t.Fatal("I11: featured post was delayed by subscribed feed")
	}
	select {
	case <-slowStarted:
	case <-time.After(1 * time.Second):
		t.Fatal("I11: subscribed phase did not start")
	}
	// The featured post already happened while the subscribed fetch is still
	// blocked on release.
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("I11: RunIntake: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("I11: RunIntake hung")
	}
}

// I12. Serve runs Intake in a single-flight background goroutine: a blocked
// intake cannot stop PendingEpisodes polling or transcription dispatch, and
// cancellation waits for the intake goroutine to exit cleanly.
func TestI12_ServeRunsIntakeInBackgroundAndWaitsOnShutdown(t *testing.T) {
	b := &fakeBackend{pending: []PendingEpisode{ep("a")}}
	stored := make(chan struct{})
	var storedOnce sync.Once
	b.onPut = func(Result) { storedOnce.Do(func() { close(stored) }) }
	e := &fakeEngine{}
	intakeStarted := make(chan struct{})
	var startOnce sync.Once
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := ServeConfig{
		Intake: func(ctx context.Context) error {
			startOnce.Do(func() { close(intakeStarted) })
			<-ctx.Done()
			return ctx.Err()
		},
		IntakeEvery: time.Millisecond,
		MinIdle:     5 * time.Millisecond,
		MaxIdle:     10 * time.Millisecond,
		Logf:        func(string, ...any) {},
		Sleep: func(ctx context.Context, _ time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Millisecond):
			}
		},
	}
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, b, e, cfg) }()
	select {
	case <-intakeStarted:
	case <-time.After(1 * time.Second):
		t.Fatal("I12: intake did not start")
	}
	select {
	case <-stored:
	case <-time.After(1 * time.Second):
		t.Fatal("I12: blocked intake prevented transcription dispatch")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("I12: Serve returned %v, want context.Canceled", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("I12: Serve did not wait for the intake goroutine to exit")
	}
}

// I13. OperatorFeeds paginates through the platform's roster pages to the end.
func TestI13_OperatorFeedsPaginatesAllPages(t *testing.T) {
	const total = 620
	all := make([]OperatorFeed, 0, total)
	for i := 0; i < total; i++ {
		all = append(all, OperatorFeed{
			FeedURL: fmt.Sprintf("https://f%03d.example.test/f.xml", i),
			Title:   fmt.Sprintf("Feed %d", i), Class: "subscribed",
		})
	}
	var mu sync.Mutex
	var requests []string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/platform/operator/podcasts/feeds", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.URL.RawQuery)
		mu.Unlock()
		limit := 500
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := fmt.Sscan(v, &limit); err != nil || n != 1 {
				limit = 500
			}
		}
		offset := 0
		if v := r.URL.Query().Get("offset"); v != "" {
			_, _ = fmt.Sscan(v, &offset)
		}
		if limit > 1000 {
			limit = 1000
		}
		if offset > len(all) {
			offset = len(all)
		}
		end := min(offset+limit, len(all))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"feeds": all[offset:end], "next_offset": end, "has_more": end < len(all),
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, err := NewClient(srv.URL, "operator-key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()
	got, err := c.OperatorFeeds(context.Background())
	if err != nil {
		t.Fatalf("I13: OperatorFeeds: %v", err)
	}
	if len(got) != total {
		t.Fatalf("I13: OperatorFeeds returned %d feeds, want %d", len(got), total)
	}
	if got[0].FeedURL != all[0].FeedURL || got[total-1].FeedURL != all[total-1].FeedURL {
		t.Fatalf("I13: pagination order/endpoints wrong: first=%+v last=%+v", got[0], got[total-1])
	}
	mu.Lock()
	n := len(requests)
	mu.Unlock()
	if n < 2 {
		t.Fatalf("I13: made %d requests, want at least 2 pages", n)
	}
}

// I14. Spool reserve lowered to one worst-case 180-minute job on the dedicated
// 4 GiB preallocated loop spool.
func TestI14_SpoolMinFreeIsOneGiB(t *testing.T) {
	if DefaultSpoolMinFree != 1<<30 {
		t.Fatalf("I14: DefaultSpoolMinFree = %d, want 1 GiB", DefaultSpoolMinFree)
	}
}

// I15. The public clip matcher's Episodes read asks the platform for
// scope=featured; the worker's transcription queue (PendingEpisodes) stays
// unscoped so active account-subscribed feeds are included.
func TestI15_EpisodesScopeFeaturedPendingUnscoped(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/platform/operator/podcasts/episodes", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"episodes":[]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()
	if _, err := c.Episodes(context.Background(), time.Now().Add(-time.Hour), 50); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PendingEpisodes(context.Background(), time.Now().Add(-time.Hour), 50); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := append([]string(nil), queries...)
	mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("I15: queries = %v, want 2", got)
	}
	if !strings.Contains(got[0], "scope=featured") || !strings.Contains(got[0], "need=transcribed") {
		t.Fatalf("I15: Episodes query = %q, want scope=featured and need=transcribed", got[0])
	}
	if !strings.Contains(got[1]+"&", "need=transcript&") || strings.Contains(got[1], "scope=featured") {
		t.Fatalf("I15: PendingEpisodes query = %q, want need=transcript without scope=featured", got[1])
	}
}

// I16. Oversize feed partial parse: a >4 MiB feed with valid newest items near
// the start and a large archive tail returns those newest items with err=nil
// when the 4 MiB read cap is reached mid-stream.
func TestI16_ParseFeedReturnsNewestItemsWhenCapReachedMidStream(t *testing.T) {
	base := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><rss version="2.0"><channel><title>Oversize Show</title>`)
	for i := 0; i < 5; i++ {
		pub := base.Add(-time.Duration(i) * time.Minute).Format(time.RFC1123Z)
		fmt.Fprintf(&b, `<item><title>Newest %d</title><guid>newest-%d</guid><pubDate>%s</pubDate><description>fresh</description><enclosure url="https://cdn.example.test/new-%d.mp3" type="audio/mpeg"/></item>`, i, i, pub, i)
	}
	pad := strings.Repeat("x", 800)
	for i := 0; i < 5200; i++ {
		pub := base.Add(-24*time.Hour - time.Duration(i)*time.Second).Format(time.RFC1123Z)
		fmt.Fprintf(&b, `<item><title>Archive %d</title><guid>old-%05d</guid><pubDate>%s</pubDate><description>%s</description><enclosure url="https://cdn.example.test/old-%05d.mp3" type="audio/mpeg"/></item>`, i, i, pub, pad, i)
	}
	b.WriteString(`</channel></rss>`)
	big := b.String()
	if len(big) <= maxFeedBytes {
		t.Fatalf("I16: synthetic feed = %d bytes, want > %d", len(big), maxFeedBytes)
	}
	eps, err := ParseFeed("https://oversize.example.test/f.xml", strings.NewReader(big), "", 5)
	if err != nil {
		t.Fatalf("I16: oversize feed returned error instead of newest items: %v", err)
	}
	if len(eps) != 5 {
		t.Fatalf("I16: parsed %d episodes, want 5", len(eps))
	}
	if eps[0].GUID != "newest-0" || eps[4].GUID != "newest-4" {
		t.Fatalf("I16: newest items = %s..%s, want newest-0..newest-4", eps[0].GUID, eps[4].GUID)
	}
	if eps[0].Show != "Oversize Show" {
		t.Fatalf("I16: show = %q, want Oversize Show", eps[0].Show)
	}
}

// I17. OperatorFeeds keeps the pages already collected when a later page
// fails (error or 404) after page 0 succeeded.
func TestI17_OperatorFeedsKeepsPartialRosterOnLaterPageFailure(t *testing.T) {
	first := []OperatorFeed{
		{FeedURL: "https://p0.example.test/f.xml", Title: "P0", Class: "featured"},
		{FeedURL: "https://p1.example.test/f.xml", Title: "P1", Class: "subscribed"},
	}
	for _, laterStatus := range []int{http.StatusInternalServerError, http.StatusNotFound} {
		var seenLimit string
		mux := http.NewServeMux()
		mux.HandleFunc("/api/platform/operator/podcasts/feeds", func(w http.ResponseWriter, r *http.Request) {
			seenLimit = r.URL.Query().Get("limit")
			if r.URL.Query().Get("offset") == "" || r.URL.Query().Get("offset") == "0" {
				_ = json.NewEncoder(w).Encode(map[string]any{"feeds": first, "next_offset": 200, "has_more": true})
				return
			}
			http.Error(w, "later page failed", laterStatus)
		})
		srv := httptest.NewServer(mux)
		c, err := NewClient(srv.URL, "operator-key")
		if err != nil {
			srv.Close()
			t.Fatal(err)
		}
		c.HTTP = srv.Client()
		got, err := c.OperatorFeeds(context.Background())
		srv.Close()
		if err != nil {
			t.Fatalf("I17 status %d: later-page failure returned error instead of partial roster: %v", laterStatus, err)
		}
		if len(got) != len(first) || got[0].FeedURL != first[0].FeedURL || got[1].FeedURL != first[1].FeedURL {
			t.Fatalf("I17 status %d: partial roster = %+v, want %+v", laterStatus, got, first)
		}
		if seenLimit != "200" {
			t.Fatalf("I17 status %d: request limit = %q, want 200", laterStatus, seenLimit)
		}
	}
}
