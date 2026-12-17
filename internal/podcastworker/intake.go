package podcastworker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// feedList is the operator's feed file (config/podcast-feeds.json).
type feedList struct {
	Feeds []struct {
		Show string `json:"show"`
		URL  string `json:"url"`
	} `json:"feeds"`
}

const (
	// feedPollConcurrency is how many featured/seed feeds are fetched at once.
	// Scaled to 16 for the 500-feed catalog; every fetch still goes through
	// SafeClient(60 s), so one slow feed has its own deadline and a failed feed
	// is isolated from the rest.
	feedPollConcurrency = 16
	// subscribedFeedPollConcurrency is the Phase 2 bound for subscribed-only
	// feeds, and subscribedFeedsPerCycle is how many of them one intake cycle
	// takes before advancing its rotating cursor.
	subscribedFeedPollConcurrency = 8
	subscribedFeedsPerCycle       = 120
	feedMaxURLBytes               = 2048
	feedMaxShowBytes              = 200
)

// Budgets are variables so tests can shorten them without waiting minutes.
var (
	// featuredIntakeBudget bounds Phase 1 (seed + featured feeds) overall.
	featuredIntakeBudget = 6 * time.Minute
	// subscribedIntakeBudget bounds Phase 2 (subscribed-only rotating slice).
	subscribedIntakeBudget = 3 * time.Minute
)

// feedFetcher is FetchFeed in production; a test seam so RunIntake's roster
// merge and concurrent polling can be tested without dialing loopback through
// the guarded client.
var feedFetcher = FetchFeed

// checkFeedURL mirrors the platform's checkPodcastURL before the worker ever
// dials a URL the platform supplied: http/https, no credentials, a named
// public-looking host (no IP literal, no localhost/.local/.internal/.localhost),
// no port but 80 and 443, and a bounded length.
func checkFeedURL(raw string) error {
	if raw == "" || len(raw) > feedMaxURLBytes {
		return fmt.Errorf("URL is empty or over %d bytes", feedMaxURLBytes)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return fmt.Errorf("not an http or https URL without credentials")
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	if port := u.Port(); port != "" && port != "80" && port != "443" {
		return fmt.Errorf("only ports 80 and 443 are admitted")
	}
	if net.ParseIP(host) != nil {
		return fmt.Errorf("a host named by an address is not admitted")
	}
	if !strings.Contains(host, ".") || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".localdomain") || strings.HasSuffix(host, ".home.arpa") {
		return fmt.Errorf("that host name is not admitted")
	}
	return nil
}

// normalizeFeedURL makes two spellings of one feed one key, as the platform's
// NormalizeFeedURL does: lower-case scheme and host, trailing dot on the host,
// a default port, the fragment and a trailing slash dropped.
func normalizeFeedURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if err := checkFeedURL(raw); err != nil {
		return "", err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("not a URL")
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	port := u.Port()
	u.Scheme, u.Fragment = strings.ToLower(u.Scheme), ""
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	u.Host = host
	if port != "" {
		u.Host = host + ":" + port
	}
	if u.Path == "/" || len(u.Path) > 1 {
		u.Path = strings.TrimRight(u.Path, "/")
	}
	return u.String(), nil
}

func boundFeedShow(raw string) string {
	s := strings.Join(strings.Fields(raw), " ")
	if len(s) <= feedMaxShowBytes {
		return s
	}
	cut := feedMaxShowBytes
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

// redactURLForLog removes userinfo, query and fragment from a feed URL so a
// private/tokenized feed address never reaches the logs: only
// scheme://host/path is logged.
func redactURLForLog(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		if i := strings.IndexAny(raw, "?#"); i >= 0 {
			raw = raw[:i]
		}
		if i := strings.Index(raw, "://"); i >= 0 {
			rest := raw[i+3:]
			if at := strings.Index(rest, "@"); at >= 0 {
				raw = raw[:i+3] + rest[at+1:]
			}
		}
		return truncateFeedLog(raw)
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

// redactFeedError strips the raw feed URL (and its query token) from an error
// string before logging.
func redactFeedError(err error, rawURL string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	rawURL = strings.TrimSpace(rawURL)
	if rawURL != "" {
		msg = strings.ReplaceAll(msg, rawURL, redactURLForLog(rawURL))
		if norm, nerr := normalizeFeedURL(rawURL); nerr == nil && norm != rawURL {
			msg = strings.ReplaceAll(msg, norm, redactURLForLog(norm))
		}
	}
	return msg
}

// mergeFeedSpecs merges the local seed list with the platform's operator feed
// roster (featured and active account-subscribed feeds), deduplicated by
// normalized URL with the local seed's show name winning, and validates every
// URL before it can be fetched. A malformed entry is skipped, never fetched.
func mergeFeedSpecs(seed []FeedSpec, roster []OperatorFeed) []FeedSpec {
	out := make([]FeedSpec, 0, len(seed)+len(roster))
	seen := make(map[string]bool, len(seed)+len(roster))
	add := func(show, raw string) {
		raw = strings.TrimSpace(raw)
		norm, err := normalizeFeedURL(raw)
		if err != nil {
			log.Printf("feed %q skipped before fetch: %v", redactURLForLog(raw), err)
			return
		}
		if seen[norm] {
			return
		}
		seen[norm] = true
		out = append(out, FeedSpec{Show: boundFeedShow(show), URL: raw})
	}
	for _, f := range seed {
		add(f.Show, f.URL)
	}
	for _, f := range roster {
		add(f.Title, f.FeedURL)
	}
	return out
}

func truncateFeedLog(s string) string {
	const max = 80
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// fetchFeedItems fetches feeds with bounded concurrency (at most
// feedPollConcurrency at once). It delegates to fetchFeedItemsConcurrency.
func fetchFeedItems(ctx context.Context, feeds []FeedSpec, perFeed int, fetch func(context.Context, string, string) ([]Episode, error)) ([]Episode, int, int, error) {
	return fetchFeedItemsConcurrency(ctx, feeds, perFeed, feedPollConcurrency, fetch)
}

// fetchFeedItemsConcurrency fetches feeds with bounded concurrency. Every
// fetch has its own deadline inside FetchFeed/SafeClient; a failed feed is
// logged (with the URL redacted) and skipped so it cannot hold the others; the
// caller's context cancels pending work promptly. Completed feeds' results are
// always returned, even when the context expired, so a phase deadline never
// discards work already done (the error is returned alongside the partial
// results). One bad episode item is dropped before posting.
func fetchFeedItemsConcurrency(ctx context.Context, feeds []FeedSpec, perFeed int, concurrency int, fetch func(context.Context, string, string) ([]Episode, error)) ([]Episode, int, int, error) {
	results := make([][]Episode, len(feeds))
	badCounts := make([]int, len(feeds))
	okFlags := make([]bool, len(feeds))
	workers := concurrency
	if workers > len(feeds) {
		workers = len(feeds)
	}
	if workers == 0 {
		return nil, 0, 0, nil
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				f := feeds[i]
				eps, err := fetch(ctx, f.URL, f.Show)
				if err != nil {
					if ctx.Err() == nil {
						log.Printf("feed %q skipped: %s", redactURLForLog(f.URL), redactFeedError(err, f.URL))
					}
					continue
				}
				if perFeed > 0 && len(eps) > perFeed {
					eps = eps[:perFeed]
				}
				good, bad := ValidEpisodes(eps, time.Now())
				results[i] = good
				badCounts[i] = bad
				okFlags[i] = true
			}
		}()
	}
	go func() {
		defer close(jobs)
		for i := range feeds {
			select {
			case jobs <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
	wg.Wait()
	ctxErr := ctx.Err()
	var all []Episode
	dropped, fetched := 0, 0
	for i := range feeds {
		all = append(all, results[i]...)
		dropped += badCounts[i]
		if okFlags[i] {
			fetched++
		}
	}
	return all, dropped, fetched, ctxErr
}

// IntakeRunner runs intake cycles and carries the rotating cursor for the
// subscribed-only Phase 2 slice across cycles. Its zero value is ready.
type IntakeRunner struct {
	mu      sync.Mutex
	cursors map[string]int
}

// takeSubscribedSlice selects the next bounded slice of at most
// subscribedFeedsPerCycle subscribed-only feeds and advances the cursor for
// path so successive cycles cover every subscribed feed.
func (r *IntakeRunner) takeSubscribedSlice(path string, feeds []FeedSpec) []FeedSpec {
	if len(feeds) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cursors == nil {
		r.cursors = map[string]int{}
	}
	start := r.cursors[path] % len(feeds)
	if start < 0 {
		start += len(feeds)
	}
	n := min(len(feeds), subscribedFeedsPerCycle)
	out := make([]FeedSpec, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, feeds[(start+i)%len(feeds)])
	}
	r.cursors[path] = (start + n) % len(feeds)
	return out
}

// defaultIntakeRunner keeps the rotating cursor for RunIntake (used by Serve
// through its Intake callback) per feed-list path.
var defaultIntakeRunner = &IntakeRunner{}

// RunIntake performs one intake cycle with the package-level rotating cursor.
func RunIntake(ctx context.Context, c *Client, path string, perFeed int) error {
	return defaultIntakeRunner.Run(ctx, c, path, perFeed)
}

// Run performs one two-phase intake cycle:
//
//	Phase 1 (seed + featured): fetched first with concurrency 16 and a bounded
//	overall deadline (featuredIntakeBudget). Whatever completed is posted even
//	if the deadline fires.
//	Phase 2 (subscribed-only): the next rotating slice of at most
//	subscribedFeedsPerCycle subscribed feeds, fetched with concurrency 8 and a
//	bounded deadline (subscribedIntakeBudget), posting whatever completed.
func (r *IntakeRunner) Run(ctx context.Context, c *Client, path string, perFeed int) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var list feedList
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("feed list %s: %w", path, err)
	}
	var seed []FeedSpec
	for _, f := range list.Feeds {
		seed = append(seed, FeedSpec{Show: f.Show, URL: f.URL})
	}
	// The operator's list is the public list: say so first, so its clips may be shown.
	if err := c.ListFeeds(ctx, seed); err != nil {
		log.Printf("the operator's feed list could not be published (it is still polled): %v", err)
	}
	// Merge the platform's operator roster (featured feeds plus active
	// account-subscribed feeds) after publishing the seed. An older platform
	// that answers 404 returns an empty roster silently and the seed alone is
	// polled; another error is logged and the local list is still polled.
	var roster []OperatorFeed
	if got, err := c.OperatorFeeds(ctx); err != nil {
		if len(got) > 0 {
			log.Printf("the operator feed roster returned partial results (%d feeds, polling them with local list): %v", len(got), err)
			roster = got
		} else {
			log.Printf("the operator feed roster could not be read (polling the local list): %v", err)
		}
	} else {
		roster = got
	}
	var featuredRoster, subscribedRoster []OperatorFeed
	for _, f := range roster {
		if strings.EqualFold(strings.TrimSpace(f.Class), "featured") {
			featuredRoster = append(featuredRoster, f)
		} else {
			subscribedRoster = append(subscribedRoster, f)
		}
	}
	featured := mergeFeedSpecs(seed, featuredRoster)
	featuredNorm := make(map[string]bool, len(featured))
	for _, f := range featured {
		if norm, err := normalizeFeedURL(f.URL); err == nil {
			featuredNorm[norm] = true
		}
	}
	var subscribedInput []OperatorFeed
	for _, f := range subscribedRoster {
		rawURL := strings.TrimSpace(f.FeedURL)
		if norm, err := normalizeFeedURL(rawURL); err == nil && featuredNorm[norm] {
			continue // seed/featured feeds are Phase 1 only
		}
		subscribedInput = append(subscribedInput, f)
	}
	subscribed := mergeFeedSpecs(nil, subscribedInput)

	httpc := SafeClient(60 * time.Second)
	fetch := func(ctx context.Context, feedURL, show string) ([]Episode, error) {
		return feedFetcher(ctx, httpc, feedURL, show)
	}
	var errs []error
	usable, droppedTotal := 0, 0
	runPhase := func(phaseCtx context.Context, feeds []FeedSpec, concurrency int, budget time.Duration, label string) {
		if len(feeds) == 0 {
			return
		}
		pctx, cancel := context.WithTimeout(phaseCtx, budget)
		defer cancel()
		eps, dropped, fetched, ferr := fetchFeedItemsConcurrency(pctx, feeds, perFeed, concurrency, fetch)
		droppedTotal += dropped
		usable += len(eps)
		recorded, fresh, skipped := 0, 0, 0
		var postErr error
		if len(eps) > 0 {
			// Post detached from the phase deadline (and any parent ctx.Err())
			// so already-completed feed work is never discarded when a deadline
			// or cancellation fires; the post itself is still time-bounded.
			postCtx, postCancel := context.WithTimeout(context.WithoutCancel(phaseCtx), 30*time.Second)
			recorded, fresh, skipped, postErr = c.PostEpisodes(postCtx, eps)
			postCancel()
		}
		log.Printf("intake %s: %d feeds (%d fetched), episodes recorded: %d (new %d), %d dropped here, %d skipped by the server", label, len(feeds), fetched, recorded, fresh, dropped, skipped)
		if ferr != nil && phaseCtx.Err() == nil {
			log.Printf("intake %s: %s time budget reached; posted completed feeds", label, budget)
		}
		if postErr != nil {
			errs = append(errs, postErr)
		}
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
		}
	}
	// Phase 1: seed + featured feeds first, bounded overall budget.
	runPhase(ctx, featured, feedPollConcurrency, featuredIntakeBudget, "featured")
	// Phase 2: a bounded rotating slice of subscribed-only feeds.
	if len(subscribed) > 0 && ctx.Err() == nil {
		slice := r.takeSubscribedSlice(path, subscribed)
		runPhase(ctx, slice, subscribedFeedPollConcurrency, subscribedIntakeBudget, "subscribed")
	}
	if usable == 0 {
		if err := errors.Join(errs...); err != nil {
			return err
		}
		return fmt.Errorf("no feed gave a usable item (%d dropped)", droppedTotal)
	}
	return errors.Join(errs...)
}

// KeepTrack stores an episode's fingerprint track for the matcher, and drops
// tracks older than the clips' story window by a margin.
func KeepTrack(tracks *TrackStore, episodeID string, res Result) {
	if err := tracks.Save(episodeID, res); err != nil {
		log.Printf("episode %s: fingerprint track not kept (its clips will be written without a fingerprint): %v", episodeID, err)
	}
	tracks.Prune(10 * 24 * time.Hour)
}
