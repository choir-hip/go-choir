package podcastworker

// Tiered adaptive feed polling, conditional GET safety, schedule persistence,
// and time-to-transcript lag reporting (Podcast Slice 3b, 2026-12-25). Ways it
// can fail, written first:
//   T1. FetchFeedConditional fails to send If-None-Match / If-Modified-Since,
//       misreports 304 as an error, drops ETag / Last-Modified on 200 or 304,
//       or drops prior validators when a 304 omits them.
//   T2. classifyFeedTier puts hourly/daily shows (including M-F dailies over a
//       weekend) outside fast, puts weekly/stale shows inside fast/regular, or
//       puts 0/1-episode active shows outside regular.
//   T3. Consecutive error backoff does not double 30m -> 1h -> 2h -> 4h (cap
//       4h) or fails to reset to 0 on 200 or 304.
//   T4. IntakeRunner{Tiered: true} polls non-due feeds, or returns "no feed
//       gave a usable item" when 0 feeds are due or all due feeds answer 304.
//   T5. Updated ETag / Last-Modified is persisted when PostEpisodes fails, so
//       a later 304 silently drops episodes that were never recorded.
//   T6. Schedule persistence is not atomic/0600, does not reload across a fresh
//       IntakeRunner, fails on corrupt JSON, or fails to prune feeds unseen >7d.
//   T7. Tiered mode calls ListFeeds on every 10m tick instead of skipping an
//       unchanged seed within 1h (or skips it on boot, change, or after 1h).
//   T8. Zero-value IntakeRunner{} (Tiered: false) stops polling every feed or
//       stops calling ListFeeds every run.
//   T9. Tiered schedule logs leak a query token from a feed URL.
//   T10. Serve omits lag_s per stored episode or avg_lag_s/max_lag_s from the
//        hourly volume line, or breaks on missing/invalid/future Published.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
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

func epPublishedAt(feedURL, show, guid string, pub time.Time) Episode {
	return Episode{
		FeedURL:         feedURL,
		GUID:            guid,
		Show:            show,
		Title:           "Episode " + guid,
		Published:       pub.UTC().Format(time.RFC3339),
		DurationSeconds: 600,
		EnclosureURL:    "https://cdn.example.test/" + guid + ".mp3",
	}
}

func TestT1_FetchFeedConditionalSendsValidatorsAndHandles304(t *testing.T) {
	rss := `<?xml version="1.0"?><rss version="2.0"><channel><title>Cond Show</title>` +
		`<item><title>Ep 1</title><guid>g1</guid><pubDate>Fri, 25 Dec 2026 20:00:00 +0000</pubDate>` +
		`<enclosure url="https://cdn.example.test/1.mp3" type="audio/mpeg"/></item></channel></rss>`

	var gotINM, gotIMS string
	var status atomic.Int32
	status.Store(http.StatusOK)
	respETag := `"v1"`
	respLM := "Fri, 25 Dec 2026 20:05:00 GMT"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotINM = r.Header.Get("If-None-Match")
		gotIMS = r.Header.Get("If-Modified-Since")
		if respETag != "" {
			w.Header().Set("ETag", respETag)
		}
		if respLM != "" {
			w.Header().Set("Last-Modified", respLM)
		}
		if status.Load() == http.StatusNotModified {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(rss))
	}))
	defer srv.Close()

	res, err := FetchFeedConditional(context.Background(), srv.Client(), srv.URL, "Cond Show", FeedFetchCond{
		ETag:         `"v0"`,
		LastModified: "Fri, 25 Dec 2026 19:00:00 GMT",
	})
	if err != nil {
		t.Fatalf("T1 200: %v", err)
	}
	if gotINM != `"v0"` || gotIMS != "Fri, 25 Dec 2026 19:00:00 GMT" {
		t.Fatalf("T1 200 headers: INM=%q IMS=%q", gotINM, gotIMS)
	}
	if res.NotModified || len(res.Episodes) != 1 || res.ETag != `"v1"` || res.LastModified != respLM {
		t.Fatalf("T1 200 result: %+v", res)
	}

	// 304 echoing new ETag and omitting Last-Modified keeps the previous Last-Modified.
	status.Store(http.StatusNotModified)
	respETag = `"v2"`
	respLM = ""
	res304, err := FetchFeedConditional(context.Background(), srv.Client(), srv.URL, "Cond Show", FeedFetchCond{
		ETag:         `"v1"`,
		LastModified: "Fri, 25 Dec 2026 20:05:00 GMT",
	})
	if err != nil {
		t.Fatalf("T1 304: %v", err)
	}
	if !res304.NotModified || len(res304.Episodes) != 0 {
		t.Fatalf("T1 304 flags: %+v", res304)
	}
	if res304.ETag != `"v2"` || res304.LastModified != "Fri, 25 Dec 2026 20:05:00 GMT" {
		t.Fatalf("T1 304 validators: ETag=%q LM=%q", res304.ETag, res304.LastModified)
	}
}

func TestT2_ClassifyFeedTier(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC) // Monday
	u := "https://show.example.test/feed.xml"
	cases := []struct {
		name string
		eps  []Episode
		want feedPollTier
	}{
		{
			name: "hourly bulletin",
			eps: []Episode{
				epPublishedAt(u, "S", "1", now.Add(-30*time.Minute)),
				epPublishedAt(u, "S", "2", now.Add(-90*time.Minute)),
			},
			want: tierFast,
		},
		{
			name: "weekday daily over weekend",
			eps: []Episode{
				epPublishedAt(u, "S", "1", now.Add(-60*time.Hour)),
				epPublishedAt(u, "S", "2", now.Add(-84*time.Hour)),
			},
			want: tierFast,
		},
		{
			name: "semi-weekly regular",
			eps: []Episode{
				epPublishedAt(u, "S", "1", now.Add(-24*time.Hour)),
				epPublishedAt(u, "S", "2", now.Add(-72*time.Hour)),
			},
			want: tierRegular,
		},
		{
			name: "weekly slow",
			eps: []Episode{
				epPublishedAt(u, "S", "1", now.Add(-48*time.Hour)),
				epPublishedAt(u, "S", "2", now.Add(-216*time.Hour)),
			},
			want: tierSlow,
		},
		{
			name: "stale over 7 days",
			eps: []Episode{
				epPublishedAt(u, "S", "1", now.Add(-8*24*time.Hour)),
				epPublishedAt(u, "S", "2", now.Add(-8*24*time.Hour-time.Hour)),
			},
			want: tierSlow,
		},
		{
			name: "zero episodes defaults regular",
			eps:  nil,
			want: tierRegular,
		},
		{
			name: "one fresh episode defaults regular",
			eps:  []Episode{epPublishedAt(u, "S", "1", now.Add(-2*time.Hour))},
			want: tierRegular,
		},
	}
	for _, tc := range cases {
		if got := classifyFeedTier(tc.eps, now); got != tc.want {
			t.Errorf("T2 %s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestT3_ErrorBackoffDoublesAndResets(t *testing.T) {
	want := []time.Duration{
		30 * time.Minute,
		1 * time.Hour,
		2 * time.Hour,
		4 * time.Hour,
		4 * time.Hour,
	}
	for i, w := range want {
		if got := nextErrorBackoff(i + 1); got != w {
			t.Errorf("T3 consecutive=%d: got %v, want %v", i+1, got, w)
		}
	}

	// Verify reset on 200 and 304 inside IntakeRunner{Tiered: true}.
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	feed := FeedSpec{Show: "Flaky", URL: "https://flaky.example.test/f.xml"}
	path := writeSeedFile(t, []FeedSpec{feed})
	is := &intakeServer{rosterStatus: http.StatusOK}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()

	mode := "err"
	oldCond := feedFetcherCond
	feedFetcherCond = func(ctx context.Context, _ *http.Client, feedURL, show string, cond FeedFetchCond) (FeedFetchResult, error) {
		switch mode {
		case "err":
			return FeedFetchResult{}, errors.New("boom")
		case "304":
			return FeedFetchResult{NotModified: true, ETag: cond.ETag}, nil
		default:
			return FeedFetchResult{
				Episodes: []Episode{
					epPublishedAt(feedURL, show, "g1", now.Add(-time.Hour)),
					epPublishedAt(feedURL, show, "g2", now.Add(-2*time.Hour)),
				},
				ETag: `"e1"`,
			}, nil
		}
	}
	defer func() { feedFetcherCond = oldCond }()

	runner := &IntakeRunner{Tiered: true, Now: func() time.Time { return now }}
	_ = runner.Run(context.Background(), c, path, 3)
	norm, _ := normalizeFeedURL(feed.URL)
	if runner.schedule[norm].ConsecutiveErrors != 1 {
		t.Fatalf("T3 err1: consecutive=%d", runner.schedule[norm].ConsecutiveErrors)
	}
	if got := runner.schedule[norm].NextDue.Sub(now); got != 30*time.Minute {
		t.Fatalf("T3 err1 backoff=%v, want 30m", got)
	}

	now = now.Add(30 * time.Minute)
	_ = runner.Run(context.Background(), c, path, 3)
	if runner.schedule[norm].ConsecutiveErrors != 2 || runner.schedule[norm].NextDue.Sub(now) != time.Hour {
		t.Fatalf("T3 err2: %+v", runner.schedule[norm])
	}

	// Recover with 200 -> consecutive resets to 0, tier becomes fast (10m).
	now = now.Add(time.Hour)
	mode = "200"
	if err := runner.Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("T3 recovery 200: %v", err)
	}
	if runner.schedule[norm].ConsecutiveErrors != 0 || runner.schedule[norm].Tier != tierFast || runner.schedule[norm].NextDue.Sub(now) != 10*time.Minute {
		t.Fatalf("T3 after 200: %+v", runner.schedule[norm])
	}

	// Another error then 304 resets ConsecutiveErrors to 0 too.
	now = now.Add(10 * time.Minute)
	mode = "err"
	_ = runner.Run(context.Background(), c, path, 3)
	now = now.Add(30 * time.Minute)
	mode = "304"
	if err := runner.Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("T3 recovery 304: %v", err)
	}
	if runner.schedule[norm].ConsecutiveErrors != 0 {
		t.Fatalf("T3 after 304: %+v", runner.schedule[norm])
	}
}

func TestT4_TieredSkipsNonDueAndHandles304OrZeroDueCleanly(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	fast := FeedSpec{Show: "Fast", URL: "https://fast.example.test/f.xml"}
	slow := FeedSpec{Show: "Slow", URL: "https://slow.example.test/f.xml"}
	path := writeSeedFile(t, []FeedSpec{fast, slow})
	is := &intakeServer{rosterStatus: http.StatusOK}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()

	var mu sync.Mutex
	var fetched []string
	return304 := false
	oldCond := feedFetcherCond
	feedFetcherCond = func(ctx context.Context, _ *http.Client, feedURL, show string, cond FeedFetchCond) (FeedFetchResult, error) {
		mu.Lock()
		fetched = append(fetched, feedURL)
		mu.Unlock()
		if return304 {
			return FeedFetchResult{NotModified: true, ETag: cond.ETag}, nil
		}
		if feedURL == fast.URL {
			return FeedFetchResult{
				Episodes: []Episode{
					epPublishedAt(feedURL, show, "f1", now.Add(-time.Hour)),
					epPublishedAt(feedURL, show, "f2", now.Add(-3*time.Hour)),
				},
				ETag: `"fast-1"`,
			}, nil
		}
		return FeedFetchResult{
			Episodes: []Episode{
				epPublishedAt(feedURL, show, "s1", now.Add(-24*time.Hour)),
				epPublishedAt(feedURL, show, "s2", now.Add(-10*24*time.Hour)),
			},
			ETag: `"slow-1"`,
		}, nil
	}
	defer func() { feedFetcherCond = oldCond }()

	runner := &IntakeRunner{Tiered: true, Now: func() time.Time { return now }}
	if err := runner.Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("T4 initial: %v", err)
	}

	// +5m: zero feeds due -> returns nil, fetches nothing.
	fetched = nil
	now = now.Add(5 * time.Minute)
	if err := runner.Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("T4 zero due: %v", err)
	}
	if len(fetched) != 0 {
		t.Fatalf("T4 zero due fetched %v, want none", fetched)
	}

	// +10m: only fast feed is due and returns 304 -> returns nil, slow skipped.
	now = now.Add(5 * time.Minute)
	return304 = true
	if err := runner.Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("T4 304 only: %v", err)
	}
	if len(fetched) != 1 || fetched[0] != fast.URL {
		t.Fatalf("T4 +10m fetched %v, want only fast", fetched)
	}
}

func TestT5_WithholdsETagWhenPostEpisodesFails(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	feed := FeedSpec{Show: "S", URL: "https://s.example.test/f.xml"}
	path := writeSeedFile(t, []FeedSpec{feed})

	var failPost atomic.Bool
	failPost.Store(true)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/platform/operator/podcasts/feeds/listed", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"feeds":1}`))
	})
	mux.HandleFunc("/api/platform/operator/podcasts/feeds", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"feeds":[]}`))
	})
	mux.HandleFunc("/api/platform/operator/podcasts/episodes", func(w http.ResponseWriter, r *http.Request) {
		if failPost.Load() {
			http.Error(w, "post down", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"recorded":2,"new":2,"skipped":0}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()

	var seenCond FeedFetchCond
	oldCond := feedFetcherCond
	feedFetcherCond = func(ctx context.Context, _ *http.Client, feedURL, show string, cond FeedFetchCond) (FeedFetchResult, error) {
		seenCond = cond
		return FeedFetchResult{
			Episodes: []Episode{
				epPublishedAt(feedURL, show, "g1", now.Add(-time.Hour)),
				epPublishedAt(feedURL, show, "g2", now.Add(-2*time.Hour)),
			},
			ETag:         `"new-etag"`,
			LastModified: "Fri, 25 Dec 2026 22:00:00 GMT",
		}, nil
	}
	defer func() { feedFetcherCond = oldCond }()

	runner := &IntakeRunner{Tiered: true, Now: func() time.Time { return now }}
	if err := runner.Run(context.Background(), c, path, 3); err == nil {
		t.Fatal("T5: expected PostEpisodes error")
	}
	norm, _ := normalizeFeedURL(feed.URL)
	if runner.schedule[norm].ETag != "" || runner.schedule[norm].LastModified != "" {
		t.Fatalf("T5: validators persisted despite failed PostEpisodes: %+v", runner.schedule[norm])
	}

	// Next cycle after interval succeeds and sends no stale validator.
	now = now.Add(15 * time.Minute)
	failPost.Store(false)
	if err := runner.Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("T5 retry: %v", err)
	}
	if seenCond.ETag != "" || seenCond.LastModified != "" {
		t.Fatalf("T5 retry sent stale validators: %+v", seenCond)
	}
	if runner.schedule[norm].ETag != `"new-etag"` || runner.schedule[norm].LastModified == "" {
		t.Fatalf("T5 after success validators missing: %+v", runner.schedule[norm])
	}
}

func TestT6_SchedulePersistsReloadsHandlesCorruptAndPrunes(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	statePath := filepath.Join(t.TempDir(), "intake-state.json")
	feed := FeedSpec{Show: "Keep", URL: "https://keep.example.test/f.xml"}
	path := writeSeedFile(t, []FeedSpec{feed})
	is := &intakeServer{rosterStatus: http.StatusOK}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, _ := NewClient(srv.URL, "key")
	c.HTTP = srv.Client()

	// Corrupt JSON is handled gracefully.
	if err := os.WriteFile(statePath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldCond := feedFetcherCond
	feedFetcherCond = func(ctx context.Context, _ *http.Client, feedURL, show string, cond FeedFetchCond) (FeedFetchResult, error) {
		return FeedFetchResult{
			Episodes: []Episode{
				epPublishedAt(feedURL, show, "g1", now.Add(-time.Hour)),
				epPublishedAt(feedURL, show, "g2", now.Add(-2*time.Hour)),
			},
			ETag: `"saved"`,
		}, nil
	}
	defer func() { feedFetcherCond = oldCond }()

	r1 := &IntakeRunner{Tiered: true, StatePath: statePath, Now: func() time.Time { return now }}
	if err := r1.Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("T6 r1: %v", err)
	}
	info, err := os.Stat(statePath)
	if err != nil {
		t.Fatalf("T6 stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("T6 mode=%o, want 0600", info.Mode().Perm())
	}

	// Inject a stale entry (>7d unseen) and reload in a fresh IntakeRunner.
	entries, err := loadIntakeSchedule(statePath)
	if err != nil {
		t.Fatal(err)
	}
	entries["https://gone.example.test/old.xml"] = feedScheduleEntry{
		Tier:     tierSlow,
		LastSeen: now.Add(-8 * 24 * time.Hour),
	}
	if err := saveIntakeSchedule(statePath, entries); err != nil {
		t.Fatal(err)
	}
	r2 := &IntakeRunner{Tiered: true, StatePath: statePath, Now: func() time.Time { return now }}
	if err := r2.Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("T6 r2: %v", err)
	}
	norm, _ := normalizeFeedURL(feed.URL)
	if r2.schedule[norm].ETag != `"saved"` {
		t.Fatalf("T6 reloaded entry missing ETag: %+v", r2.schedule[norm])
	}
	if _, still := r2.schedule["https://gone.example.test/old.xml"]; still {
		t.Fatalf("T6 stale entry was not pruned")
	}
}

func TestT7_ListFeedsDedupInTieredMode(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	feed1 := FeedSpec{Show: "A", URL: "https://a.example.test/f.xml"}
	feed2 := FeedSpec{Show: "B", URL: "https://b.example.test/f.xml"}
	path := writeSeedFile(t, []FeedSpec{feed1})
	is := &intakeServer{rosterStatus: http.StatusOK}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, _ := NewClient(srv.URL, "key")
	c.HTTP = srv.Client()

	oldCond := feedFetcherCond
	feedFetcherCond = func(ctx context.Context, _ *http.Client, feedURL, show string, cond FeedFetchCond) (FeedFetchResult, error) {
		return FeedFetchResult{NotModified: true}, nil
	}
	defer func() { feedFetcherCond = oldCond }()

	runner := &IntakeRunner{Tiered: true, Now: func() time.Time { return now }}
	_ = runner.Run(context.Background(), c, path, 3) // boot: 1
	now = now.Add(10 * time.Minute)
	_ = runner.Run(context.Background(), c, path, 3) // unchanged within 1h: still 1
	if is.listedCalls != 1 {
		t.Fatalf("T7 within 1h listedCalls=%d, want 1", is.listedCalls)
	}
	now = now.Add(55 * time.Minute)
	_ = runner.Run(context.Background(), c, path, 3) // >1h: 2
	if is.listedCalls != 2 {
		t.Fatalf("T7 after 1h listedCalls=%d, want 2", is.listedCalls)
	}
	raw, _ := json.Marshal(map[string]any{"feeds": []map[string]string{
		{"show": feed1.Show, "url": feed1.URL},
		{"show": feed2.Show, "url": feed2.URL},
	}})
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	now = now.Add(5 * time.Minute)
	_ = runner.Run(context.Background(), c, path, 3) // seed changed: 3
	if is.listedCalls != 3 {
		t.Fatalf("T7 after change listedCalls=%d, want 3", is.listedCalls)
	}
}

func TestT8_ZeroValueIntakeRunnerStaysUntiered(t *testing.T) {
	seed := FeedSpec{Show: "S", URL: "https://s.example.test/f.xml"}
	path := writeSeedFile(t, []FeedSpec{seed})
	is := &intakeServer{rosterStatus: http.StatusOK}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, _ := NewClient(srv.URL, "key")
	c.HTTP = srv.Client()

	var calls int
	oldFetch := feedFetcher
	feedFetcher = func(ctx context.Context, _ *http.Client, feedURL, show string) ([]Episode, error) {
		calls++
		return []Episode{intakeEpisode(feedURL, show, fmt.Sprintf("g-%d", calls))}, nil
	}
	defer func() { feedFetcher = oldFetch }()

	r := &IntakeRunner{}
	if err := r.Run(context.Background(), c, path, 3); err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), c, path, 3); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || is.listedCalls != 2 {
		t.Fatalf("T8 untiered calls=%d listed=%d, want 2 and 2", calls, is.listedCalls)
	}
}

func TestT9_TieredLogsRedactQueryTokens(t *testing.T) {
	var buf bytes.Buffer
	prevW, prevF := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() { log.SetOutput(prevW); log.SetFlags(prevF) }()

	seed := FeedSpec{Show: "Secret", URL: "https://tok.example.test/f.xml?token=LEAKED_TIER_TOKEN"}
	path := writeSeedFile(t, []FeedSpec{seed})
	is := &intakeServer{rosterStatus: http.StatusOK}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, _ := NewClient(srv.URL, "key")
	c.HTTP = srv.Client()

	oldCond := feedFetcherCond
	feedFetcherCond = func(ctx context.Context, _ *http.Client, feedURL, _ string, _ FeedFetchCond) (FeedFetchResult, error) {
		return FeedFetchResult{}, fmt.Errorf("fetch feed %s: status 503", feedURL)
	}
	defer func() { feedFetcherCond = oldCond }()

	r := &IntakeRunner{Tiered: true}
	_ = r.Run(context.Background(), c, path, 3)
	if s := buf.String(); strings.Contains(s, "LEAKED_TIER_TOKEN") || strings.Contains(s, "token=") {
		t.Fatalf("T9 tiered log leaked query token: %s", s)
	}
}

func TestT10_ServeLogsTranscriptLagPerEpisodeAndVolume(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	b := &fakeBackend{pending: []PendingEpisode{
		{EpisodeID: "e1", Show: "S1", Published: now.Add(-120 * time.Second).Format(time.RFC3339), EnclosureURL: "https://cdn.example.test/1.mp3"},
		{EpisodeID: "e2", Show: "S2", Published: now.Add(30 * time.Second).Format(time.RFC3339), EnclosureURL: "https://cdn.example.test/2.mp3"}, // future clock skew -> clamp 0
		{EpisodeID: "e3", Show: "S3", Published: "not-a-date", EnclosureURL: "https://cdn.example.test/3.mp3"},
	}}
	var mu sync.Mutex
	var logs []string
	var stored atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	b.onPut = func(Result) {
		if stored.Add(1) == 3 {
			cancel()
		}
	}
	err := Serve(ctx, b, &fakeEngine{}, ServeConfig{
		Concurrency: 1,
		MinIdle:     time.Millisecond,
		MaxIdle:     2 * time.Millisecond,
		ReportEvery: time.Hour,
		Now:         func() time.Time { return now },
		Sleep:       func(context.Context, time.Duration) {},
		Logf: func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("T10 Serve: %v", err)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "(lag 120s)") {
		t.Fatalf("T10 missing per-episode lag 120s in logs:\n%s", joined)
	}
	if !strings.Contains(joined, "(lag 0s)") {
		t.Fatalf("T10 missing clamped lag 0s in logs:\n%s", joined)
	}
	if !strings.Contains(joined, "avg_lag_s=60 max_lag_s=120") {
		t.Fatalf("T10 missing avg/max lag in volume log:\n%s", joined)
	}
}

func TestT11_UnconditionalRefreshFiresEvery24HoursDespite304s(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	feed := FeedSpec{Show: "Daily", URL: "https://daily.example.test/f.xml"}
	path := writeSeedFile(t, []FeedSpec{feed})
	is := &intakeServer{rosterStatus: http.StatusOK}
	srv := httptest.NewServer(is.handler())
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()

	var fullFetches, condFetches int
	oldCond := feedFetcherCond
	feedFetcherCond = func(ctx context.Context, _ *http.Client, feedURL, show string, cond FeedFetchCond) (FeedFetchResult, error) {
		if cond.ETag == "" && cond.LastModified == "" {
			fullFetches++
			return FeedFetchResult{
				Episodes: []Episode{
					epPublishedAt(feedURL, show, "g1", now.Add(-time.Hour)),
					epPublishedAt(feedURL, show, "g2", now.Add(-2*time.Hour)),
				},
				ETag: `"stuck-etag"`,
			}, nil
		}
		condFetches++
		return FeedFetchResult{NotModified: true, ETag: cond.ETag}, nil
	}
	defer func() { feedFetcherCond = oldCond }()

	runner := &IntakeRunner{Tiered: true, Now: func() time.Time { return now }}
	// 30 hours of 10-minute ticks.
	for i := 0; i <= 30*6; i++ {
		if err := runner.Run(context.Background(), c, path, 3); err != nil {
			t.Fatalf("T11 tick %d: %v", i, err)
		}
		now = now.Add(10 * time.Minute)
	}
	if fullFetches < 2 {
		t.Fatalf("T11 fullFetches=%d condFetches=%d, want >= 2 unconditional fetches across 30h", fullFetches, condFetches)
	}
	if condFetches == 0 {
		t.Fatalf("T11 expected conditional 304 polls between full refreshes")
	}
}

func TestT12_SkippedEpisodesWithholdValidatorsAndPostErrRetriesFast(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	feed := FeedSpec{Show: "Slow", URL: "https://slow-skip.example.test/f.xml"}
	path := writeSeedFile(t, []FeedSpec{feed})

	var postMode atomic.Value
	postMode.Store("skip")
	mux := http.NewServeMux()
	mux.HandleFunc("/api/platform/operator/podcasts/feeds/listed", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"feeds":1}`))
	})
	mux.HandleFunc("/api/platform/operator/podcasts/feeds", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"feeds":[]}`))
	})
	mux.HandleFunc("/api/platform/operator/podcasts/episodes", func(w http.ResponseWriter, r *http.Request) {
		if postMode.Load().(string) == "skip" {
			_, _ = w.Write([]byte(`{"recorded":1,"new":1,"skipped":1}`))
			return
		}
		http.Error(w, "post error", http.StatusInternalServerError)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()

	oldCond := feedFetcherCond
	feedFetcherCond = func(ctx context.Context, _ *http.Client, feedURL, show string, _ FeedFetchCond) (FeedFetchResult, error) {
		return FeedFetchResult{
			Episodes: []Episode{
				epPublishedAt(feedURL, show, "s1", now.Add(-24*time.Hour)),
				epPublishedAt(feedURL, show, "s2", now.Add(-10*24*time.Hour)),
			},
			ETag:         `"e-skip"`,
			LastModified: "Fri, 25 Dec 2026 22:00:00 GMT",
		}, nil
	}
	defer func() { feedFetcherCond = oldCond }()

	norm, _ := normalizeFeedURL(feed.URL)
	runner := &IntakeRunner{Tiered: true, Now: func() time.Time { return now }}
	if err := runner.Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("T12 skip run: %v", err)
	}
	entry := runner.schedule[norm]
	if entry.ETag != "" || entry.LastModified != "" || !entry.LastFullFetch.IsZero() {
		t.Fatalf("T12 skipped response persisted validators/LastFullFetch: %+v", entry)
	}

	// On post error for a slow feed, NextDue must be capped at 10m (tierFastInterval), not 2h.
	now = now.Add(3 * time.Hour)
	postMode.Store("err")
	if err := runner.Run(context.Background(), c, path, 3); err == nil {
		t.Fatal("T12 expected PostEpisodes error")
	}
	entry = runner.schedule[norm]
	if got := entry.NextDue.Sub(now); entry.Tier != tierSlow || got != tierFastInterval {
		t.Fatalf("T12 slow post error retry=%v tier=%s, want %v slow", got, entry.Tier, tierFastInterval)
	}
}

type blockingPendingBackend struct {
	fakeBackend
	onPending func()
}

func (b *blockingPendingBackend) PendingEpisodes(ctx context.Context, since time.Time, limit int) ([]PendingEpisode, error) {
	if b.onPending != nil {
		b.onPending()
	}
	return b.fakeBackend.PendingEpisodes(ctx, since, limit)
}

func TestT13_ServeCapsIdleSleepToNextIntake(t *testing.T) {
	var mu sync.Mutex
	start := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	now := start
	getNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	var sleeps []time.Duration
	var intakeTimes []time.Time
	intake1Done := make(chan struct{})
	var intake1Once sync.Once
	var intakeCount atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &blockingPendingBackend{
		onPending: func() {
			if getNow().Sub(start) >= 10*time.Minute {
				<-ctx.Done()
			}
		},
	}
	err := Serve(ctx, b, &fakeEngine{}, ServeConfig{
		IntakeEvery: 10 * time.Minute,
		MinIdle:     8 * time.Minute,
		MaxIdle:     10 * time.Minute,
		Now:         getNow,
		Logf:        func(string, ...any) {},
		Intake: func(context.Context) error {
			n := intakeCount.Add(1)
			mu.Lock()
			intakeTimes = append(intakeTimes, now)
			mu.Unlock()
			if n == 1 {
				intake1Once.Do(func() { close(intake1Done) })
			}
			if n >= 2 {
				cancel()
			}
			return nil
		},
		Sleep: func(ctx context.Context, d time.Duration) {
			if ctx.Err() != nil {
				return
			}
			mu.Lock()
			first := len(sleeps) == 0
			sleeps = append(sleeps, d)
			mu.Unlock()
			if first {
				<-intake1Done
				time.Sleep(5 * time.Millisecond)
			}
			mu.Lock()
			now = now.Add(d)
			mu.Unlock()
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("T13 Serve: %v", err)
	}
	var total time.Duration
	for _, d := range sleeps {
		total += d
	}
	if len(sleeps) != 2 || sleeps[0] != 8*time.Minute || sleeps[1] != 2*time.Minute || total != 10*time.Minute {
		t.Fatalf("T13 sleeps=%v total=%v, want [8m0s 2m0s] (exact 10m, no 18m oversleep)", sleeps, total)
	}
	if len(intakeTimes) != 2 || intakeTimes[1].Sub(intakeTimes[0]) != 10*time.Minute {
		t.Fatalf("T13 intakeTimes=%v, want 2 intakes exactly 10m apart", intakeTimes)
	}
}

func TestT14_ValidEpisodesMirrorsServerRefusals(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	base := epPublishedAt("https://feeds.example.test/show.xml", "Good Show", "g1", now.Add(-time.Hour))
	mut := func(fn func(*Episode)) Episode {
		e := base
		fn(&e)
		return e
	}
	in := []Episode{
		base,
		mut(func(e *Episode) { e.Title = strings.Repeat("t", 301) }),
		mut(func(e *Episode) { e.Show = strings.Repeat("s", 301) }),
		mut(func(e *Episode) { e.GUID = strings.Repeat("g", feedMaxURLBytes+1) }),
		mut(func(e *Episode) { e.DurationSeconds = 24*3600 + 1 }),
		mut(func(e *Episode) { e.DurationSeconds = -1 }),
		mut(func(e *Episode) { e.DurationSeconds = math.NaN() }),
		mut(func(e *Episode) { e.DurationSeconds = math.Inf(1) }),
		mut(func(e *Episode) { e.EnclosureURL = "https://127.0.0.1/a.mp3" }),
		mut(func(e *Episode) { e.EnclosureURL = "https://cdn.example.test:8443/a.mp3" }),
		mut(func(e *Episode) { e.Notes = string([]byte{0xff, 0xfe}) }),
	}
	good, dropped := ValidEpisodes(in, now)
	if len(good) != 1 || dropped != len(in)-1 {
		t.Fatalf("T14 good=%d dropped=%d, want 1 and %d", len(good), dropped, len(in)-1)
	}
}

type blockingEngine struct {
	started chan struct{}
	once    sync.Once
}

func (e *blockingEngine) Engine() string { return "blocking" }
func (e *blockingEngine) Transcribe(ctx context.Context, _ string) (Result, error) {
	e.once.Do(func() { close(e.started) })
	<-ctx.Done()
	return Result{}, ctx.Err()
}

func TestT15_ServeRunsIntakeWhileAllSlotsBusy(t *testing.T) {
	b := &fakeBackend{pending: []PendingEpisode{ep("busy-1")}}
	eng := &blockingEngine{started: make(chan struct{})}
	secondIntake := make(chan struct{})
	var intakeCount atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err := Serve(ctx, b, eng, ServeConfig{
		Concurrency: 1,
		IntakeEvery: 40 * time.Millisecond,
		Logf:        func(string, ...any) {},
		Intake: func(context.Context) error {
			if intakeCount.Add(1) == 2 {
				close(secondIntake)
				cancel()
			}
			return nil
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("T15 Serve: %v", err)
	}
	select {
	case <-eng.started:
	default:
		t.Fatal("T15 engine never started")
	}
	select {
	case <-secondIntake:
	default:
		t.Fatal("T15 second intake did not fire while all slots were busy")
	}
}
