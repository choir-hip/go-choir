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
	// Scaled to 24 for the 500–1,000+ feed catalog; every fetch still goes
	// through SafeClient(60 s), so one slow feed has its own deadline and a
	// failed feed is isolated from the rest.
	feedPollConcurrency = 24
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

// feedFetcherCond is FetchFeedConditional in production; a test seam for
// tiered polling and conditional GET tests.
var feedFetcherCond = FetchFeedConditional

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
// subscribed-only Phase 2 slice across cycles. When Tiered is true it polls
// only feeds due under their observed cadence tier using conditional GET and
// persists schedule state to StatePath. Its zero value is ready (untiered).
type IntakeRunner struct {
	Tiered    bool
	StatePath string
	Now       func() time.Time

	mu             sync.Mutex
	cursors        map[string]int
	schedule       map[string]feedScheduleEntry
	loaded         bool
	lastListedHash string
	lastListedAt   time.Time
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
	var seed, blockedSeed []FeedSpec
	for _, f := range list.Feeds {
		spec := FeedSpec{Show: f.Show, URL: f.URL}
		if hit, reason := isBlockedAIFeedURL(f.URL); hit {
			log.Printf("skipping ai-generated podcast feed %q reason=%s", redactURLForLog(f.URL), reason)
			blockedSeed = append(blockedSeed, spec)
			continue
		}
		seed = append(seed, spec)
	}
	// Immediately unfeature any explicitly blocked AI feed present in the local
	// seed (never unlisting feeds merely absent from local seed to avoid
	// deploy-skew races between node-a and node-b).
	if len(blockedSeed) > 0 {
		unlistCtx, unlistCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		if err := c.UnlistFeeds(unlistCtx, blockedSeed); err != nil {
			log.Printf("could not unlist %d blocked ai-generated seed feeds: %v", len(blockedSeed), err)
		}
		unlistCancel()
	}
	// The operator's list is the public list: say so first, so its clips may be shown.
	// In tiered mode, skip redundant PUT /feeds/listed when the same seed hash
	// succeeded within tierListFeedsEvery.
	now := r.nowTime()
	// Keep polling metadata-only hits for corrections, but do not re-list
	// them during the hourly seed refresh or after a schedule reload.
	r.ensureScheduleLoaded()
	var publish []FeedSpec
	r.mu.Lock()
	for _, f := range seed {
		norm, _ := normalizeFeedURL(f.URL)
		if !r.schedule[norm].SyntheticAI {
			publish = append(publish, f)
		}
	}
	r.mu.Unlock()
	seedHash := ""
	needList := true
	if r.Tiered {
		seedHash = seedListHash(publish)
		r.mu.Lock()
		if r.lastListedHash == seedHash && !r.lastListedAt.IsZero() && now.Sub(r.lastListedAt) < tierListFeedsEvery {
			needList = false
		}
		r.mu.Unlock()
	}
	if needList {
		if err := c.ListFeeds(ctx, publish); err != nil {
			log.Printf("the operator's feed list could not be published (it is still polled): %v", err)
		} else if r.Tiered {
			r.mu.Lock()
			r.lastListedHash = seedHash
			r.lastListedAt = now
			r.mu.Unlock()
		}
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
	var blockedRoster []FeedSpec
	for _, f := range roster {
		if hit, reason := isBlockedAIFeedURL(f.FeedURL); hit {
			log.Printf("skipping ai-generated podcast feed %q reason=%s", redactURLForLog(f.FeedURL), reason)
			blockedRoster = append(blockedRoster, FeedSpec{Show: f.Title, URL: f.FeedURL})
			continue
		}
		if strings.EqualFold(strings.TrimSpace(f.Class), "featured") {
			featuredRoster = append(featuredRoster, f)
		} else {
			subscribedRoster = append(subscribedRoster, f)
		}
	}
	if len(blockedRoster) > 0 {
		unlistCtx, unlistCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		if err := c.UnlistFeeds(unlistCtx, blockedRoster); err != nil {
			log.Printf("could not unlist %d blocked ai-generated roster feeds: %v", len(blockedRoster), err)
		}
		unlistCancel()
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
	var errs []error
	usable, droppedTotal := 0, 0
	if !r.Tiered {
		var aiMu sync.Mutex
		var aiDetected []FeedSpec
		fetch := func(ctx context.Context, feedURL, show string) ([]Episode, error) {
			eps, ferr := feedFetcher(ctx, httpc, feedURL, show)
			if norm, err := normalizeFeedURL(feedURL); err == nil && (ferr == nil || IsSyntheticAIPodcastError(ferr)) {
				r.mu.Lock()
				if e, ok := r.schedule[norm]; ok || ferr != nil {
					e.SyntheticAI = ferr != nil
					r.schedule[norm] = e
				}
				r.mu.Unlock()
			}
			if ferr != nil {
				var aiErr *SyntheticAIPodcastError
				if errors.As(ferr, &aiErr) {
					log.Printf("skipping ai-generated podcast feed %q reason=%s", redactURLForLog(feedURL), aiErr.Reason)
					aiMu.Lock()
					aiDetected = append(aiDetected, FeedSpec{Show: show, URL: feedURL})
					aiMu.Unlock()
				}
				return nil, ferr
			}
			return eps, nil
		}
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
			aiMu.Lock()
			toUnlist := aiDetected
			aiDetected = nil
			aiMu.Unlock()
			if len(toUnlist) > 0 {
				unlistCtx, unlistCancel := context.WithTimeout(context.WithoutCancel(phaseCtx), 30*time.Second)
				if uerr := c.UnlistFeeds(unlistCtx, toUnlist); uerr != nil {
					log.Printf("could not unlist %d detected ai-generated feeds: %v", len(toUnlist), uerr)
				}
				unlistCancel()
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

	dueTotal, notModifiedTotal := 0, 0
	runTieredPhase := func(phaseCtx context.Context, feeds []FeedSpec, concurrency int, budget time.Duration, label string) {
		if len(feeds) == 0 {
			return
		}
		type dueFeed struct {
			spec FeedSpec
			norm string
			cond FeedFetchCond
		}
		due := make([]dueFeed, 0, len(feeds))
		r.mu.Lock()
		for _, f := range feeds {
			norm, nerr := normalizeFeedURL(f.URL)
			if nerr != nil {
				continue
			}
			entry := r.schedule[norm]
			entry.LastSeen = now
			r.schedule[norm] = entry
			if !entry.NextDue.IsZero() && now.Before(entry.NextDue) {
				continue
			}
			var cond FeedFetchCond
			if !entry.LastFullFetch.IsZero() && now.Sub(entry.LastFullFetch) < tierForceRefreshAge {
				cond.ETag = entry.ETag
				cond.LastModified = entry.LastModified
			}
			due = append(due, dueFeed{spec: f, norm: norm, cond: cond})
		}
		r.mu.Unlock()
		dueTotal += len(due)
		if len(due) == 0 {
			log.Printf("intake %s: 0/%d feeds due", label, len(feeds))
			return
		}
		pctx, cancel := context.WithTimeout(phaseCtx, budget)
		defer cancel()
		type outcome struct {
			attempted   bool
			ok          bool
			notModified bool
			syntheticAI bool
			aiReason    string
			failed      bool
			eps         []Episode
			rawEps      []Episode
			bad         int
			etag        string
			lastMod     string
		}
		outcomes := make([]outcome, len(due))
		workers := min(concurrency, len(due))
		jobs := make(chan int)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					if pctx.Err() != nil {
						return
					}
					d := due[i]
					outcomes[i].attempted = true
					res, ferr := feedFetcherCond(pctx, httpc, d.spec.URL, d.spec.Show, d.cond)
					if ferr != nil {
						var aiErr *SyntheticAIPodcastError
						if errors.As(ferr, &aiErr) {
							outcomes[i].syntheticAI = true
							outcomes[i].aiReason = aiErr.Reason
							log.Printf("skipping ai-generated podcast feed %q reason=%s", redactURLForLog(d.spec.URL), aiErr.Reason)
							continue
						}
						if pctx.Err() == nil {
							outcomes[i].failed = true
							log.Printf("feed %q skipped: %s", redactURLForLog(d.spec.URL), redactFeedError(ferr, d.spec.URL))
						}
						continue
					}
					if res.SyntheticAI {
						outcomes[i].syntheticAI = true
						outcomes[i].aiReason = res.AIReason
						log.Printf("skipping ai-generated podcast feed %q reason=%s", redactURLForLog(d.spec.URL), res.AIReason)
						continue
					}
					if res.NotModified {
						outcomes[i].notModified = true
						outcomes[i].etag = res.ETag
						outcomes[i].lastMod = res.LastModified
						continue
					}
					outcomes[i].ok = true
					outcomes[i].rawEps = res.Episodes
					outcomes[i].etag = res.ETag
					outcomes[i].lastMod = res.LastModified
					eps := res.Episodes
					if perFeed > 0 && len(eps) > perFeed {
						eps = eps[:perFeed]
					}
					good, bad := ValidEpisodes(eps, now)
					outcomes[i].eps = good
					outcomes[i].bad = bad
				}
			}()
		}
		go func() {
			defer close(jobs)
			for i := range due {
				select {
				case jobs <- i:
				case <-pctx.Done():
					return
				}
			}
		}()
		wg.Wait()
		ferr := pctx.Err()

		var all []Episode
		unlistFailed := false
		var toUnlist []FeedSpec
		dropped, fetched, notMod, aiSkipped := 0, 0, 0, 0
		for i := range outcomes {
			o := outcomes[i]
			all = append(all, o.eps...)
			dropped += o.bad
			if o.ok {
				fetched++
			}
			if o.notModified {
				notMod++
			}
			if o.syntheticAI {
				aiSkipped++
				toUnlist = append(toUnlist, due[i].spec)
			}
		}
		droppedTotal += dropped
		usable += len(all)
		notModifiedTotal += notMod

		if len(toUnlist) > 0 {
			unlistCtx, unlistCancel := context.WithTimeout(context.WithoutCancel(phaseCtx), 30*time.Second)
			if uerr := c.UnlistFeeds(unlistCtx, toUnlist); uerr != nil {
				unlistFailed = true
				log.Printf("could not unlist %d detected ai-generated feeds: %v", len(toUnlist), uerr)
			}
			unlistCancel()
		}

		recorded, fresh, skipped := 0, 0, 0
		var postErr error
		if len(all) > 0 {
			postCtx, postCancel := context.WithTimeout(context.WithoutCancel(phaseCtx), 2*time.Minute)
			recorded, fresh, skipped, postErr = c.PostEpisodes(postCtx, all)
			postCancel()
		}
		postClean := postErr == nil && skipped == 0

		r.mu.Lock()
		for i, d := range due {
			o := outcomes[i]
			if !o.attempted {
				continue
			}
			entry := r.schedule[d.norm]
			entry.LastSeen = now
			switch {
			case o.syntheticAI:
				entry.SyntheticAI = true
				entry.ConsecutiveErrors = 0
				entry.LastPolled = now
				entry.ETag = ""
				entry.LastModified = ""
				entry.Tier = tierSlow
				entry.NextDue = now.Add(tierForceRefreshAge)
				if unlistFailed {
					entry.NextDue = now
				}
			case o.ok:
				entry.SyntheticAI = false
				entry.Tier = classifyFeedTier(o.rawEps, now)
				entry.ConsecutiveErrors = 0
				entry.LastPolled = now
				if newest := newestEpisodeTime(o.rawEps); !newest.IsZero() {
					entry.LastEpisodeAt = newest
				}
				if postClean {
					entry.ETag = o.etag
					entry.LastModified = o.lastMod
					entry.LastFullFetch = now
					entry.NextDue = now.Add(tierInterval(entry.Tier))
				} else {
					entry.ETag = ""
					entry.LastModified = ""
					if postErr != nil {
						entry.NextDue = now.Add(min(tierInterval(entry.Tier), tierFastInterval))
					} else {
						entry.NextDue = now.Add(tierInterval(entry.Tier))
					}
				}
			case o.notModified:
				entry.ConsecutiveErrors = 0
				entry.LastPolled = now
				if entry.Tier == "" {
					entry.Tier = tierRegular
				}
				if !entry.LastEpisodeAt.IsZero() && now.Sub(entry.LastEpisodeAt) > 7*24*time.Hour {
					entry.Tier = tierSlow
				}
				entry.NextDue = now.Add(tierInterval(entry.Tier))
				entry.ETag = o.etag
				entry.LastModified = o.lastMod
			case o.failed:
				entry.ConsecutiveErrors++
				if entry.Tier == "" {
					entry.Tier = tierRegular
				}
				entry.NextDue = now.Add(nextErrorBackoff(entry.ConsecutiveErrors))
			}
			r.schedule[d.norm] = entry
		}
		fastN, regN, slowN := 0, 0, 0
		for _, f := range feeds {
			norm, nerr := normalizeFeedURL(f.URL)
			if nerr != nil {
				continue
			}
			switch r.schedule[norm].Tier {
			case tierFast:
				fastN++
			case tierSlow:
				slowN++
			default:
				regN++
			}
		}
		r.mu.Unlock()

		log.Printf("intake %s: %d/%d due (%d fetched, %d not_modified, %d ai_skipped, tiers fast=%d regular=%d slow=%d), episodes recorded: %d (new %d), %d dropped here, %d skipped by the server",
			label, len(due), len(feeds), fetched, notMod, aiSkipped, fastN, regN, slowN, recorded, fresh, dropped, skipped)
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

	runTieredPhase(ctx, featured, feedPollConcurrency, featuredIntakeBudget, "featured")
	if len(subscribed) > 0 && ctx.Err() == nil {
		slice := r.takeSubscribedSlice(path, subscribed)
		runTieredPhase(ctx, slice, subscribedFeedPollConcurrency, subscribedIntakeBudget, "subscribed")
	}
	// Prune unseen entries (>7d) and persist atomically.
	r.mu.Lock()
	for norm, entry := range r.schedule {
		if !entry.LastSeen.IsZero() && now.Sub(entry.LastSeen) > tierPruneAfter {
			delete(r.schedule, norm)
		}
	}
	snapshot := make(map[string]feedScheduleEntry, len(r.schedule))
	for k, v := range r.schedule {
		snapshot[k] = v
	}
	r.mu.Unlock()
	if r.StatePath != "" {
		if serr := saveIntakeSchedule(r.StatePath, snapshot); serr != nil {
			log.Printf("intake schedule not saved to %s: %v", r.StatePath, serr)
		}
	}
	if dueTotal > 0 && usable == 0 && notModifiedTotal == 0 {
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
