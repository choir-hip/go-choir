package podcastworker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastfp"
	"github.com/yusefmosiah/go-choir/internal/podcastmatch"
	"github.com/yusefmosiah/go-choir/internal/shadowmeter"
)

// Client talks to the platform's operator podcast routes with an operator's
// API key. The key is held in memory and never logged or printed.
type Client struct {
	Base string
	key  string
	HTTP *http.Client
	// WorkerID, when non-empty, identifies this worker instance to the platform's
	// multi-worker episode lease table so concurrent workers (e.g. node-a and
	// node-b) divide transcription without duplicating downloads or work.
	WorkerID string

	// Meter receives the K20 shadow-meter event of each transcript stored
	// (shadow_meter.go). Nil means the journal: one autocapital-shadow line per
	// transcript, because a worker has no control database. Observation only:
	// it never refuses, delays or fails a store.
	Meter shadowmeter.Sink

	requests atomic.Int64
}

// Requests is how many HTTP requests this client has sent.
func (c *Client) Requests() int { return int(c.requests.Load()) }

// NewClient builds a client. base is the site, such as https://choir.news.
func NewClient(base, apiKey string) (*Client, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("server %q is not an http(s) URL", base)
	}
	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return nil, fmt.Errorf("server %q: the operator key is never sent over cleartext to a host that is not this machine", base)
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return nil, fmt.Errorf("the API key file is empty")
	}
	return &Client{Base: base, key: apiKey, HTTP: &http.Client{Timeout: 5 * time.Minute}}, nil
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	// The operator episode listing without need=transcript (need=transcribed) is
	// the public clip matcher's read (Client.Episodes): it asks for featured feeds only
	// (scope=featured) so an account's private/subscribed feed's episodes are
	// never offered to the public clip matcher. PendingEpisodes sets
	// need=transcript and is the transcription queue, which includes active
	// subscribed feeds, so it is left unscoped.
	if method == http.MethodGet {
		episodesPath := opBase + "episodes"
		if path == episodesPath || strings.HasPrefix(path, episodesPath+"?") {
			rawQuery := ""
			if len(path) > len(episodesPath)+1 {
				rawQuery = path[len(episodesPath)+1:]
			}
			if q, err := url.ParseQuery(rawQuery); err == nil && q.Get("need") != "transcript" && q.Get("scope") == "" {
				q.Set("scope", "featured")
				path = episodesPath + "?" + q.Encode()
			}
		}
	}
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.requests.Add(1)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return &HTTPError{Method: method, Path: path, Status: resp.StatusCode, Body: msg}
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%s %s: decode answer: %w", method, path, err)
		}
	}
	return nil
}

// HTTPError is the platform's refusal of a request.
type HTTPError struct {
	Method, Path string
	Status       int
	Body         string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("%s %s: %d %s", e.Method, e.Path, e.Status, e.Body)
}

// Permanent reports whether repeating the same request cannot succeed: the
// platform refused its content (a 4xx other than a timeout or a rate limit).
func (e *HTTPError) Permanent() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != 401 && e.Status != 403 && e.Status != 408 && e.Status != 429
}

const opBase = "/api/platform/operator/podcasts/"

// PostEpisodes records feed items, in requests of at most 200. A chunk that
// fails does not stop the ones after it; the errors are returned together.
func (c *Client) PostEpisodes(ctx context.Context, eps []Episode) (recorded, fresh, skipped int, err error) {
	var errs []error
	for start := 0; start < len(eps); start += 200 {
		end := min(start+200, len(eps))
		var ans struct {
			Recorded int `json:"recorded"`
			New      int `json:"new"`
			Skipped  int `json:"skipped"`
		}
		if err := c.do(ctx, http.MethodPost, opBase+"episodes", map[string]any{"episodes": eps[start:end]}, &ans); err != nil {
			errs = append(errs, err)
			continue
		}
		recorded += ans.Recorded
		fresh += ans.New
		skipped += ans.Skipped
	}
	return recorded, fresh, skipped, errors.Join(errs...)
}

// PendingEpisode is an episode that needs a transcript.
type PendingEpisode struct {
	EpisodeID       string  `json:"episode_id"`
	FeedURL         string  `json:"feed_url"`
	GUID            string  `json:"guid"`
	Show            string  `json:"show"`
	Title           string  `json:"title"`
	Published       string  `json:"published"`
	DurationSeconds float64 `json:"duration_seconds"`
	EnclosureURL    string  `json:"enclosure_url"`
}

// PendingEpisodes lists episodes with no transcript, newest first.
func (c *Client) PendingEpisodes(ctx context.Context, since time.Time, limit int) ([]PendingEpisode, error) {
	return c.PendingEpisodesClaim(ctx, since, limit, 0)
}

// PendingEpisodesClaim lists episodes with no transcript, requesting short-TTL
// leases for up to claim episodes when WorkerID is set and claim > 0.
func (c *Client) PendingEpisodesClaim(ctx context.Context, since time.Time, limit, claim int) ([]PendingEpisode, error) {
	q := url.Values{"need": {"transcript"}, "limit": {fmt.Sprint(limit)}}
	if !since.IsZero() {
		q.Set("since", since.UTC().Format(time.RFC3339))
	}
	if w := strings.TrimSpace(c.WorkerID); w != "" {
		q.Set("worker", w)
		if claim > 0 {
			q.Set("claim", fmt.Sprint(claim))
		}
	}
	var ans struct {
		Episodes []PendingEpisode `json:"episodes"`
	}
	if err := c.do(ctx, http.MethodGet, opBase+"episodes?"+q.Encode(), nil, &ans); err != nil {
		return nil, err
	}
	return ans.Episodes, nil
}

// RenewEpisodeClaims extends this worker's in-flight episode leases on the
// platform so long-running transcriptions (>20 min) stay leased for their full
// duration and recover cleanly after a corpusd restart. No-op when WorkerID or
// episodeIDs is empty.
func (c *Client) RenewEpisodeClaims(ctx context.Context, episodeIDs []string) error {
	w := strings.TrimSpace(c.WorkerID)
	if w == "" || len(episodeIDs) == 0 {
		return nil
	}
	q := url.Values{
		"need":   {"transcript"},
		"limit":  {"0"},
		"claim":  {"0"},
		"worker": {w},
		"renew":  {strings.Join(episodeIDs, ",")},
	}
	return c.do(ctx, http.MethodGet, opBase+"episodes?"+q.Encode(), nil, nil)
}

// PutTranscript stores one episode's transcript.
func (c *Client) PutTranscript(ctx context.Context, episodeID, engine string, r Result) error {
	err := c.do(ctx, http.MethodPut, opBase+"transcripts", map[string]any{
		"episode_id": episodeID, "engine": engine, "audio_seconds": r.Seconds, "file_seconds": r.FileSeconds,
		"stable_file": r.StableFile, "segments": r.Segments,
	}, nil)
	if err == nil {
		c.meterTranscript(episodeID, engine, r)
	}
	return err
}

// OperatorFeed is one entry of the platform's operator feed roster: an
// operator-featured or actively account-subscribed feed, with no account
// identity.
type OperatorFeed struct {
	FeedURL string `json:"feed_url"`
	Title   string `json:"title"`
	Class   string `json:"class"`
}

// OperatorFeeds lists the feeds the platform admits for polling: the operator's
// featured feeds plus active account-subscribed feeds. It pages through the
// operator roster route (limit 200, safety cap 200 pages) and stops cleanly
// when has_more is false or a page is empty. A platform that does not yet
// answer this route (rolling deploy) answers 404 on the first page, treated as
// an empty roster rather than a failure so the local seed alone is polled. A
// failure on a later page keeps the pages already collected so a partial
// roster is still polled while the warning is logged.
func (c *Client) OperatorFeeds(ctx context.Context) ([]OperatorFeed, error) {
	const (
		pageLimit = 200
		maxPages  = 200
	)
	var out []OperatorFeed
	offset := 0
	for page := 0; page < maxPages; page++ {
		q := url.Values{"limit": {fmt.Sprint(pageLimit)}, "offset": {fmt.Sprint(offset)}}
		var ans struct {
			Feeds      []OperatorFeed `json:"feeds"`
			NextOffset int            `json:"next_offset"`
			HasMore    bool           `json:"has_more"`
		}
		if err := c.do(ctx, http.MethodGet, opBase+"feeds?"+q.Encode(), nil, &ans); err != nil {
			var he *HTTPError
			if errors.As(err, &he) && he.Status == http.StatusNotFound {
				if offset == 0 {
					return nil, nil
				}
				log.Printf("podcast worker: operator feed roster page at offset %d returned 404 after %d feeds; continuing with the partial roster", offset, len(out))
				return out, nil
			}
			if offset > 0 {
				log.Printf("podcast worker: operator feed roster page at offset %d failed after %d feeds (%v); continuing with the partial roster", offset, len(out), err)
				return out, nil
			}
			return nil, err
		}
		out = append(out, ans.Feeds...)
		if !ans.HasMore || len(ans.Feeds) == 0 {
			break
		}
		next := ans.NextOffset
		if next <= offset {
			next = offset + len(ans.Feeds)
		}
		offset = next
	}
	return out, nil
}

// ListFeeds tells the platform which feeds the operator lists as public (the
// seed list). It is idempotent and writes nothing for a feed already listed.
func (c *Client) ListFeeds(ctx context.Context, feeds []FeedSpec) error {
	return c.setFeedsListed(ctx, feeds, true)
}

// UnlistFeeds tells the platform to unfeature the given feeds ("listed": false).
// Callers pass only explicitly detected feeds (e.g. AI-generated podcasts),
// never feeds merely absent from a local seed file, so rolling deploys cannot
// race across nodes.
func (c *Client) UnlistFeeds(ctx context.Context, feeds []FeedSpec) error {
	if len(feeds) == 0 {
		return nil
	}
	return c.setFeedsListed(ctx, feeds, false)
}

func (c *Client) setFeedsListed(ctx context.Context, feeds []FeedSpec, listed bool) error {
	type item struct {
		FeedURL string `json:"feed_url"`
		Title   string `json:"title"`
	}
	var errs []error
	for start := 0; start < len(feeds); start += 200 {
		end := min(start+200, len(feeds))
		var items []item
		for _, f := range feeds[start:end] {
			items = append(items, item{FeedURL: f.URL, Title: f.Show})
		}
		if err := c.do(ctx, http.MethodPut, opBase+"feeds/listed", map[string]any{"feeds": items, "listed": listed}, nil); err != nil {
			errs = append(errs, err) // a failed chunk does not stop the next
		}
	}
	return errors.Join(errs...)
}

// PutClipsEach sends clips like PutClips and returns one error per clip, nil
// for a clip stored: a request the server refuses is retried clip by clip.
func (c *Client) PutClipsEach(ctx context.Context, clips []ClipIn) []error {
	errs := make([]error, len(clips))
	put := func(batch []ClipIn) error {
		return c.do(ctx, http.MethodPut, opBase+"clips", map[string]any{"clips": batch}, nil)
	}
	for start := 0; start < len(clips); start += 200 {
		end := min(start+200, len(clips))
		err := put(clips[start:end])
		if err == nil {
			continue
		}
		// A refused sign-in is the same for every clip: do not send them one by one.
		var he *HTTPError
		if errors.As(err, &he) && (he.Status == http.StatusUnauthorized || he.Status == http.StatusForbidden) {
			for i := start; i < end; i++ {
				errs[i] = err
			}
			continue
		}
		for i := start; i < end; i++ {
			errs[i] = put(clips[i : i+1])
		}
	}
	return errs
}

// HeldClip is a clip the platform serves for a story.
type HeldClip struct {
	ClipID   string
	Route    string
	FeedURL  string
	GUID     string
	AudioURL string
	Start    float64
	End      float64
	Quote    string
	Support  float64
	Version  int
	// Fingerprint is nil for a clip stored without one.
	Fingerprint *podcastfp.ClipRecord
}

// PublicClips reads the public clip list (the default 300-clip page when limit
// is zero), for the liveness pass.
func (c *Client) PublicClips(ctx context.Context, limit int) ([]HeldClip, error) {
	if limit <= 0 {
		limit = livenessDefaultLimit
	}
	q := url.Values{"limit": {fmt.Sprint(limit)}}
	var ans struct {
		Clips []struct {
			Story struct {
				Route   string `json:"route"`
				Version int    `json:"version"`
			} `json:"story"`
			ClipID      string                `json:"clip_id"`
			FeedURL     string                `json:"feed_url"`
			GUID        string                `json:"episode_guid"`
			AudioURL    string                `json:"audio_url"`
			Start       float64               `json:"start"`
			End         float64               `json:"end"`
			Quote       string                `json:"quote"`
			Support     float64               `json:"support"`
			Fingerprint *podcastfp.ClipRecord `json:"fingerprint"`
		} `json:"clips"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/platform/podcast-clips?"+q.Encode(), nil, &ans); err != nil {
		return nil, err
	}
	out := make([]HeldClip, 0, len(ans.Clips))
	for _, k := range ans.Clips {
		out = append(out, HeldClip{ClipID: k.ClipID, Route: k.Story.Route, FeedURL: k.FeedURL, GUID: k.GUID, AudioURL: k.AudioURL, Start: k.Start, End: k.End, Quote: k.Quote, Support: k.Support, Version: k.Story.Version, Fingerprint: k.Fingerprint})
	}
	return out, nil
}

// PruneClips sends permanent dead-clip prunes to the operator route, in
// requests of at most 200. A failed chunk does not stop the ones after it; the
// errors are returned together.
func (c *Client) PruneClips(ctx context.Context, clips []ClipPruneIn) (int, error) {
	if len(clips) == 0 {
		return 0, nil
	}
	pruned := 0
	var errs []error
	for start := 0; start < len(clips); start += 200 {
		end := min(start+200, len(clips))
		var ans struct {
			Pruned int `json:"pruned"`
		}
		if err := c.do(ctx, http.MethodPost, opBase+"clips/prune", map[string]any{"clips": clips[start:end]}, &ans); err != nil {
			errs = append(errs, err)
			continue
		}
		pruned += ans.Pruned
	}
	return pruned, errors.Join(errs...)
}

// Clips reads the clips the platform serves for the routes (the public read:
// at most six a story), in requests of at most 50 routes.
func (c *Client) Clips(ctx context.Context, routes []string) ([]HeldClip, error) {
	var out []HeldClip
	for start := 0; start < len(routes); start += 50 {
		q := url.Values{"limit": {"300"}}
		for _, r := range routes[start:min(start+50, len(routes))] {
			q.Add("route", r)
		}
		var ans struct {
			Clips []struct {
				Story struct {
					Route   string `json:"route"`
					Version int    `json:"version"`
				} `json:"story"`
				ClipID      string                `json:"clip_id"`
				FeedURL     string                `json:"feed_url"`
				GUID        string                `json:"episode_guid"`
				AudioURL    string                `json:"audio_url"`
				Start       float64               `json:"start"`
				End         float64               `json:"end"`
				Quote       string                `json:"quote"`
				Support     float64               `json:"support"`
				Fingerprint *podcastfp.ClipRecord `json:"fingerprint"`
			} `json:"clips"`
		}
		if err := c.do(ctx, http.MethodGet, "/api/platform/podcast-clips?"+q.Encode(), nil, &ans); err != nil {
			return nil, err
		}
		for _, k := range ans.Clips {
			out = append(out, HeldClip{ClipID: k.ClipID, Route: k.Story.Route, FeedURL: k.FeedURL, GUID: k.GUID, AudioURL: k.AudioURL, Start: k.Start, End: k.End, Quote: k.Quote, Support: k.Support, Version: k.Story.Version, Fingerprint: k.Fingerprint})
		}
	}
	return out, nil
}

const passageHintsBatchSize = 25

// PassageHints fetches semantic podcast passage hints for the given story bare
// routes in batches of at most 25 routes. Zero embedder calls occur on the
// server (it reuses stored story passage vectors). An unavailable response is
// returned as an error so callers can fall back to BM25 without caching an
// empty hint digest.
func (c *Client) PassageHints(ctx context.Context, routes []string, since, until time.Time, perStory int) (map[string][]podcastmatch.PassageHint, error) {
	out := make(map[string][]podcastmatch.PassageHint, len(routes))
	if len(routes) == 0 {
		return out, nil
	}
	for start := 0; start < len(routes); start += passageHintsBatchSize {
		batch := routes[start:min(start+passageHintsBatchSize, len(routes))]
		req := map[string]any{
			"stories": batch,
		}
		if !since.IsZero() {
			req["since"] = since.UTC().Format(time.RFC3339)
		}
		if !until.IsZero() {
			req["until"] = until.UTC().Format(time.RFC3339)
		}
		if perStory > 0 {
			req["per_story"] = perStory
		}
		var ans struct {
			Hints map[string][]struct {
				EpisodeID string  `json:"episode_id"`
				Ordinal   int     `json:"ordinal"`
				StartSec  float64 `json:"start_sec"`
				EndSec    float64 `json:"end_sec"`
				FirstSeg  int     `json:"first_seg"`
				LastSeg   int     `json:"last_seg"`
				Score     float64 `json:"score"`
			} `json:"hints"`
			Unavailable string `json:"unavailable"`
		}
		if err := c.do(ctx, http.MethodPost, opBase+"passage-hints", req, &ans); err != nil {
			return nil, err
		}
		if ans.Unavailable != "" {
			return nil, fmt.Errorf("passage hints unavailable: %s", ans.Unavailable)
		}
		for route, list := range ans.Hints {
			if len(list) == 0 {
				continue
			}
			mapped := make([]podcastmatch.PassageHint, 0, len(list))
			for _, h := range list {
				mapped = append(mapped, podcastmatch.PassageHint{
					EpisodeKey: h.EpisodeID,
					FirstSeg:   h.FirstSeg,
					LastSeg:    h.LastSeg,
					StartSec:   h.StartSec,
					EndSec:     h.EndSec,
					Score:      h.Score,
				})
			}
			out[route] = mapped
		}
	}
	return out, nil
}
