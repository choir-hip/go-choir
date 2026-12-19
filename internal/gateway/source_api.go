package gateway

// POST /provider/v1/source-api is the source analogue of /provider/v1/search:
// a guest asks for one named endpoint of one keyed source API, and the
// gateway builds the upstream request and adds the key on the host, so no
// source key ever reaches a guest
// (docs/problems/keyed-source-apis-2026-10-20.md).
//
// The guest names a provider, an endpoint and typed parameters, never a URL,
// host, header or path, so the route cannot carry a key to a host the guest
// picked. Each provider has a daily budget, shared by every computer.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// sourceAPIMaxBody is the most of an upstream body the gateway returns.
	sourceAPIMaxBody = 2 << 20
	// sourceAPIMaxRequest bounds the guest's request body.
	sourceAPIMaxRequest = 64 << 10
	sourceAPITimeout    = 30 * time.Second
	sourceAPIUserAgent  = "ChoirSourceAPI/0.1 (+https://choir.news)"
	// EnvSourceAPIDaily overrides the per-provider daily budgets, as
	// "fred=2000,newsapi_ai=50".
	EnvSourceAPIDaily = "CHOIR_SOURCE_API_DAILY"
	// EnvGitHubActionsToken is the dedicated least-privilege host token for
	// github_actions read-only endpoints (no fallback to broad GITHUB_TOKEN).
	EnvGitHubActionsToken = "GITHUB_ACTIONS_TOKEN"
	// EnvGitHubRepoToken is the dedicated least-privilege host token for
	// github_repo read-only metadata endpoints (no fallback to broad
	// GITHUB_TOKEN or to GITHUB_ACTIONS_TOKEN).
	EnvGitHubRepoToken = "GITHUB_REPO_TOKEN"
	// EnvGitHubRepoAllowlist adds owner-configured owner/repo entries to the
	// github_repo provider allowlist, comma-separated. The default
	// choir-hip/go-choir repository is always allowed.
	EnvGitHubRepoAllowlist = "CHOIR_GITHUB_REPO_ALLOWLIST"

	gitHubActionsBasePath       = "/repos/choir-hip/go-choir/actions"
	gitHubRepoDefaultAllowed    = "choir-hip/go-choir"
	gitHubJobLogDefaultMaxBytes = 32 << 10
	gitHubJobLogMaxBytes        = 64 << 10
	// gitHubJobLogStreamMaxBytes caps total bytes streamed for one job log so a
	// rogue or unbounded stream cannot exhaust gateway memory or request time.
	gitHubJobLogStreamMaxBytes int64 = 16 << 20
	sourceAPIMaxBackoff              = time.Hour
	// GitHub REST API secondary rate-limit guidance ("wait at least one minute"
	// when Retry-After and X-RateLimit-Reset are absent on 429/403).
	sourceAPIDefault429Backoff = 60 * time.Second
)

// SourceAPIRequest is the guest's request.
type SourceAPIRequest struct {
	Provider string                     `json:"provider"`
	Endpoint string                     `json:"endpoint"`
	Params   map[string]json.RawMessage `json:"params"`
}

// SourceAPIResponse is the gateway's answer once the upstream was reached.
// Body holds a whole JSON answer; Text holds anything else, or a cut one.
type SourceAPIResponse struct {
	Provider          string          `json:"provider"`
	Endpoint          string          `json:"endpoint"`
	UpstreamStatus    int             `json:"upstream_status"`
	Body              json.RawMessage `json:"body,omitempty"`
	Text              string          `json:"text,omitempty"`
	Truncated         bool            `json:"truncated,omitempty"`
	RetryAfterSeconds int             `json:"retry_after_seconds,omitempty"`
	Error             string          `json:"error,omitempty"`
}

type sourceParamKind int

const (
	paramInt sourceParamKind = iota
	paramText
	paramID
	paramIDList
	paramEnum
	paramDate
	paramDateTime
	paramNumericID
	paramGitHubLaneBranch
	paramGitHubCreated
	paramGitHubRepo
	paramGitHubRef
	paramGitHubDateOrTime
)

type sourceParamPlace int

const (
	inQuery sourceParamPlace = iota
	inPath
	inBody
	inLocal
)

type sourceParam struct {
	name     string // the guest's name
	upstream string // the upstream name; empty means name
	kind     sourceParamKind
	place    sourceParamPlace
	required bool
	min, max int            // paramInt range; paramText and paramIDList max length/count
	pattern  *regexp.Regexp // paramID and paramIDList items
	enum     []string
}

type keyPlace int

const (
	keyHeader keyPlace = iota
	keyQuery
	keyBody
)

type sourceEndpoint struct {
	method string
	// path is the upstream path; {name} is a required path parameter and
	// {name?} an optional one (dropped with its leading slash when absent).
	path     string
	pathFn   func(pathVals map[string]string, localVals map[string]any) (string, error)
	params   []sourceParam
	fixed    map[string]any // fixed query values (GET) or body fields (POST)
	keyPlace *keyPlace      // overrides the provider's key place
	keyName  string
	// free endpoints cost the provider nothing and are not counted.
	free bool
	// followLogRedirect follows at most one 302 redirect to an allowlisted
	// GitHub Actions log storage host without forwarding any auth header.
	followLogRedirect bool
	// streamTail streams the response through a bounded ring buffer of size
	// max_bytes (up to gitHubJobLogMaxBytes) rather than truncating at the
	// front 2 MiB.
	streamTail bool
	// project transforms a successful upstream payload into a clean JSON body.
	project func(data []byte, truncated bool, localVals map[string]any) ([]byte, error)
}

type sourceProvider struct {
	name         string
	envKey       string
	base         string
	keyPlace     keyPlace
	keyName      string
	keyPrefix    string
	extraHeaders map[string]string
	daily        int
	endpoints    map[string]sourceEndpoint
	// allowedRepos is the strict owner/repo allowlist for providers that
	// accept a repo parameter (github_repo); nil means the provider takes no
	// repo parameter.
	allowedRepos map[string]bool
}

var (
	reSeriesID          = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	reVideoID           = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	reChannelID         = regexp.MustCompile(`^UC[A-Za-z0-9_-]{22}$`)
	reHandle            = regexp.MustCompile(`^@[A-Za-z0-9._-]{3,100}$`)
	rePlaylist          = regexp.MustCompile(`^[A-Za-z0-9_-]{2,64}$`)
	rePageToken         = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	reCourt             = regexp.MustCompile(`^[a-z0-9]{2,20}( [a-z0-9]{2,20}){0,19}$`)
	reLang3             = regexp.MustCompile(`^[a-z]{3}$`)
	reNumericID         = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	reGitHubLaneBranch  = regexp.MustCompile(`^lane/[A-Za-z0-9._/-]{1,120}$`)
	reGitHubCreatedPart = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(?:T\d{2}:\d{2}:\d{2}Z)?$`)
	reGitHubRepo        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,38}/[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	reGitHubRef         = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
)

func keyPlaceRef(p keyPlace) *keyPlace { return &p }

// sourceProviders is the whole surface: nothing outside this table can be
// asked for.
func sourceProviders() map[string]*sourceProvider {
	return map[string]*sourceProvider{
		"fred": {
			name: "fred", envKey: "FRED_API_KEY", base: "https://api.stlouisfed.org",
			keyPlace: keyQuery, keyName: "api_key", daily: 2000,
			endpoints: map[string]sourceEndpoint{
				"series": {method: http.MethodGet, path: "/fred/series", fixed: map[string]any{"file_type": "json"},
					params: []sourceParam{{name: "series_id", kind: paramID, pattern: reSeriesID, required: true}}},
				"series_observations": {method: http.MethodGet, path: "/fred/series/observations", fixed: map[string]any{"file_type": "json"},
					params: []sourceParam{
						{name: "series_id", kind: paramID, pattern: reSeriesID, required: true},
						{name: "observation_start", kind: paramDate},
						{name: "observation_end", kind: paramDate},
						{name: "limit", kind: paramInt, min: 1, max: 1000},
						{name: "sort_order", kind: paramEnum, enum: []string{"asc", "desc"}},
						{name: "units", kind: paramEnum, enum: []string{"lin", "chg", "ch1", "pch", "pc1", "pca", "cch", "cca", "log"}},
					}},
				"series_search": {method: http.MethodGet, path: "/fred/series/search", fixed: map[string]any{"file_type": "json"},
					params: []sourceParam{
						{name: "search_text", kind: paramText, max: 200, required: true},
						{name: "limit", kind: paramInt, min: 1, max: 100},
						{name: "order_by", kind: paramEnum, enum: []string{"search_rank", "popularity", "last_updated", "observation_end"}},
					}},
			},
		},
		"congress": {
			name: "congress", envKey: "API_DATA_GOV_KEY", base: "https://api.congress.gov",
			keyPlace: keyHeader, keyName: "X-Api-Key", daily: 2000,
			endpoints: map[string]sourceEndpoint{
				"bills": {method: http.MethodGet, path: "/v3/bill/{congress?}", fixed: map[string]any{"format": "json"},
					params: []sourceParam{
						{name: "congress", kind: paramInt, place: inPath, min: 1, max: 200},
						{name: "limit", kind: paramInt, min: 1, max: 250},
						{name: "offset", kind: paramInt, min: 0, max: 100000},
						{name: "from_date_time", upstream: "fromDateTime", kind: paramDateTime},
						{name: "to_date_time", upstream: "toDateTime", kind: paramDateTime},
					}},
				"bill": {method: http.MethodGet, path: "/v3/bill/{congress}/{type}/{number}", fixed: map[string]any{"format": "json"},
					params: congressBillParams()},
				"bill_actions": {method: http.MethodGet, path: "/v3/bill/{congress}/{type}/{number}/actions", fixed: map[string]any{"format": "json"},
					params: append(congressBillParams(),
						sourceParam{name: "limit", kind: paramInt, min: 1, max: 250},
						sourceParam{name: "offset", kind: paramInt, min: 0, max: 100000})},
			},
		},
		"courtlistener": {
			name: "courtlistener", envKey: "COURTLISTENER_API_KEY", base: "https://www.courtlistener.com",
			keyPlace: keyHeader, keyName: "Authorization", keyPrefix: "Token ", daily: 500,
			endpoints: map[string]sourceEndpoint{
				"search": {method: http.MethodGet, path: "/api/rest/v4/search/",
					params: []sourceParam{
						{name: "q", kind: paramText, max: 500, required: true},
						{name: "type", kind: paramEnum, enum: []string{"o", "r", "rd", "d", "oa", "p"}},
						{name: "order_by", kind: paramEnum, enum: []string{"score desc", "dateFiled desc", "dateFiled asc"}},
						{name: "filed_after", kind: paramDate},
						{name: "filed_before", kind: paramDate},
						{name: "court", kind: paramID, pattern: reCourt},
					}},
				"docket": {method: http.MethodGet, path: "/api/rest/v4/dockets/{id}/",
					params: []sourceParam{{name: "id", kind: paramInt, place: inPath, min: 1, max: math.MaxInt32, required: true}}},
			},
		},
		"youtube": {
			name: "youtube", envKey: "YOUTUBE_API_KEY", base: "https://www.googleapis.com",
			keyPlace: keyHeader, keyName: "X-Goog-Api-Key", daily: 2000,
			endpoints: map[string]sourceEndpoint{
				"videos": {method: http.MethodGet, path: "/youtube/v3/videos", fixed: map[string]any{"part": "snippet,contentDetails,statistics"},
					params: []sourceParam{{name: "id", kind: paramIDList, pattern: reVideoID, max: 50, required: true}}},
				"channels": {method: http.MethodGet, path: "/youtube/v3/channels", fixed: map[string]any{"part": "snippet,contentDetails"},
					params: []sourceParam{
						{name: "id", kind: paramIDList, pattern: reChannelID, max: 50},
						{name: "for_handle", upstream: "forHandle", kind: paramID, pattern: reHandle},
					}},
				"playlist_items": {method: http.MethodGet, path: "/youtube/v3/playlistItems", fixed: map[string]any{"part": "snippet,contentDetails"},
					params: []sourceParam{
						{name: "playlist_id", upstream: "playlistId", kind: paramID, pattern: rePlaylist, required: true},
						{name: "max_results", upstream: "maxResults", kind: paramInt, min: 1, max: 50},
						{name: "page_token", upstream: "pageToken", kind: paramID, pattern: rePageToken},
					}},
			},
		},
		"newsapi_ai": {
			name: "newsapi_ai", envKey: "NEWSAPI_AI_KEY", base: "https://eventregistry.org",
			keyPlace: keyBody, keyName: "apiKey", daily: 50,
			endpoints: map[string]sourceEndpoint{
				"articles": {method: http.MethodPost, path: "/api/v1/article/getArticles",
					fixed: map[string]any{"action": "getArticles", "resultType": "articles"},
					params: []sourceParam{
						{name: "keyword", kind: paramText, max: 200, place: inBody, required: true},
						{name: "lang", kind: paramID, pattern: reLang3, place: inBody},
						{name: "date_start", upstream: "dateStart", kind: paramDate, place: inBody},
						{name: "date_end", upstream: "dateEnd", kind: paramDate, place: inBody},
						{name: "count", upstream: "articlesCount", kind: paramInt, min: 1, max: 100, place: inBody},
						{name: "sort_by", upstream: "articlesSortBy", kind: paramEnum, enum: []string{"date", "rel", "sourceImportance", "socialScore"}, place: inBody},
						{name: "body_len", upstream: "articleBodyLen", kind: paramInt, min: -1, max: 10000, place: inBody},
					}},
				"usage": {method: http.MethodGet, path: "/api/v1/usage", keyPlace: keyPlaceRef(keyQuery), keyName: "apiKey", free: true},
			},
		},
		"github_actions": {
			name:      "github_actions",
			envKey:    EnvGitHubActionsToken,
			base:      "https://api.github.com",
			keyPlace:  keyHeader,
			keyName:   "Authorization",
			keyPrefix: "Bearer ",
			extraHeaders: map[string]string{
				"Accept":               "application/vnd.github+json",
				"X-GitHub-Api-Version": "2022-11-28",
			},
			// Gateway UTC-day budget for github_actions (GitHub's published
			// authenticated REST limit is 5,000/hr); real GitHub API 403/429
			// refusals also activate provider backoff.
			daily: 5000,
			endpoints: map[string]sourceEndpoint{
				"lane_runs": {
					method: http.MethodGet,
					path:   gitHubActionsBasePath + "/workflows/ci.yml/runs",
					fixed:  map[string]any{"event": "push"},
					params: []sourceParam{
						{name: "per_page", kind: paramInt, min: 1, max: 100},
						{name: "page", kind: paramInt, min: 1, max: 10},
						{name: "status", kind: paramEnum, enum: []string{"queued", "in_progress", "completed"}},
						{name: "branch", kind: paramGitHubLaneBranch},
						{name: "created", kind: paramGitHubCreated},
					},
					project: projectGitHubLaneRuns,
				},
				"run_jobs": {
					method: http.MethodGet,
					path:   gitHubActionsBasePath + "/runs/{run_id}/jobs",
					pathFn: func(pathVals map[string]string, localVals map[string]any) (string, error) {
						runID, ok := pathVals["run_id"]
						if !ok || runID == "" {
							return "", badSourceRequest("run_id is required")
						}
						if attempt, ok := localVals["attempt"].(int64); ok && attempt > 0 {
							return fmt.Sprintf("%s/runs/%s/attempts/%d/jobs", gitHubActionsBasePath, runID, attempt), nil
						}
						return fmt.Sprintf("%s/runs/%s/jobs", gitHubActionsBasePath, runID), nil
					},
					params: []sourceParam{
						{name: "run_id", kind: paramNumericID, place: inPath, required: true},
						{name: "attempt", kind: paramInt, place: inLocal, min: 1, max: 20},
						{name: "per_page", kind: paramInt, min: 1, max: 100},
						{name: "page", kind: paramInt, min: 1, max: 10},
					},
					project: projectGitHubRunJobs,
				},
				"job_log_tail": {
					method:            http.MethodGet,
					path:              gitHubActionsBasePath + "/jobs/{job_id}/logs",
					followLogRedirect: true,
					streamTail:        true,
					params: []sourceParam{
						{name: "job_id", kind: paramNumericID, place: inPath, required: true},
						{name: "max_bytes", kind: paramInt, place: inLocal, min: 1024, max: gitHubJobLogMaxBytes},
					},
				},
			},
		},
		"github_repo": {
			name:      "github_repo",
			envKey:    EnvGitHubRepoToken,
			base:      "https://api.github.com",
			keyPlace:  keyHeader,
			keyName:   "Authorization",
			keyPrefix: "Bearer ",
			extraHeaders: map[string]string{
				"Accept":               "application/vnd.github+json",
				"X-GitHub-Api-Version": "2022-11-28",
			},
			// Gateway UTC-day budget for github_repo, separate from
			// github_actions. Real GitHub API 403/429 refusals also activate
			// provider backoff keyed by provider name.
			daily:        5000,
			allowedRepos: gitHubRepoAllowlistFromEnv(),
			endpoints: map[string]sourceEndpoint{
				"releases": {
					method: http.MethodGet,
					pathFn: gitHubRepoResourcePath("releases"),
					params: []sourceParam{
						{name: "repo", kind: paramGitHubRepo, place: inLocal, required: true},
						{name: "per_page", kind: paramInt, min: 1, max: 100},
						{name: "page", kind: paramInt, min: 1, max: 10},
					},
				},
				"pulls": {
					method: http.MethodGet,
					pathFn: gitHubRepoResourcePath("pulls"),
					params: []sourceParam{
						{name: "repo", kind: paramGitHubRepo, place: inLocal, required: true},
						{name: "state", kind: paramEnum, enum: []string{"open", "closed", "all"}},
						{name: "sort", kind: paramEnum, enum: []string{"created", "updated", "popularity", "long-running"}},
						{name: "direction", kind: paramEnum, enum: []string{"asc", "desc"}},
						{name: "per_page", kind: paramInt, min: 1, max: 100},
						{name: "page", kind: paramInt, min: 1, max: 10},
					},
				},
				"commits": {
					method: http.MethodGet,
					pathFn: gitHubRepoResourcePath("commits"),
					params: []sourceParam{
						{name: "repo", kind: paramGitHubRepo, place: inLocal, required: true},
						{name: "sha", kind: paramGitHubRef},
						{name: "since", kind: paramGitHubDateOrTime},
						{name: "until", kind: paramGitHubDateOrTime},
						{name: "per_page", kind: paramInt, min: 1, max: 100},
						{name: "page", kind: paramInt, min: 1, max: 10},
					},
				},
			},
		},
	}
}

func gitHubRepoAllowlistFromEnv() map[string]bool {
	allowed := map[string]bool{gitHubRepoDefaultAllowed: true}
	for _, part := range strings.Split(os.Getenv(EnvGitHubRepoAllowlist), ",") {
		repo := strings.ToLower(strings.TrimSpace(part))
		if isValidGitHubRepoSlug(repo) {
			allowed[repo] = true
		}
	}
	return allowed
}

func isValidGitHubRepoSlug(s string) bool {
	if !reGitHubRepo.MatchString(s) || strings.Contains(s, "..") {
		return false
	}
	return true
}

func gitHubRepoResourcePath(resource string) func(map[string]string, map[string]any) (string, error) {
	return func(_ map[string]string, localVals map[string]any) (string, error) {
		repo, _ := localVals["repo"].(string)
		if !isValidGitHubRepoSlug(repo) {
			return "", badSourceRequest("repo: want owner/repo")
		}
		return "/repos/" + repo + "/" + resource, nil
	}
}

func congressBillParams() []sourceParam {
	return []sourceParam{
		{name: "congress", kind: paramInt, place: inPath, min: 1, max: 200, required: true},
		{name: "type", kind: paramEnum, place: inPath, required: true,
			enum: []string{"hr", "s", "hjres", "sjres", "hconres", "sconres", "hres", "sres"}},
		{name: "number", kind: paramInt, place: inPath, min: 1, max: 100000, required: true},
	}
}

// SourceAPIClient holds the provider table, the keys loaded on this host and
// the daily budgets.
type SourceAPIClient struct {
	providers map[string]*sourceProvider
	keys      map[string]string
	http      *http.Client
	now       func() time.Time

	mu           sync.Mutex
	day          string
	used         map[string]int
	backoffUntil map[string]time.Time
}

// NewSourceAPIClientFromEnv reads each provider's key and the budget
// override from the environment (the gateway's EnvironmentFile).
func NewSourceAPIClientFromEnv() *SourceAPIClient {
	providers := sourceProviders()
	keys := map[string]string{}
	for name, p := range providers {
		if v := strings.TrimSpace(os.Getenv(p.envKey)); v != "" {
			keys[name] = v
		}
	}
	for name, n := range parseSourceAPIDaily(os.Getenv(EnvSourceAPIDaily)) {
		if p, ok := providers[name]; ok {
			p.daily = n
		}
	}
	return newSourceAPIClient(providers, keys)
}

func newSourceAPIClientForTest(base string, keys map[string]string, daily map[string]int) *SourceAPIClient {
	providers := sourceProviders()
	for name, p := range providers {
		p.base = base
		if n, ok := daily[name]; ok {
			p.daily = n
		}
	}
	return newSourceAPIClient(providers, keys)
}

func newSourceAPIClient(providers map[string]*sourceProvider, keys map[string]string) *SourceAPIClient {
	return &SourceAPIClient{
		providers: providers,
		keys:      keys,
		http: &http.Client{
			Timeout: sourceAPITimeout,
			// A redirect is answered as it is, never followed: following
			// one would carry the key header to wherever it points.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now:          time.Now,
		used:         map[string]int{},
		backoffUntil: map[string]time.Time{},
	}
}

var (
	defaultSourceAPIOnce sync.Once
	defaultSourceAPI     *SourceAPIClient
)

func defaultSourceAPIClient() *SourceAPIClient {
	defaultSourceAPIOnce.Do(func() { defaultSourceAPI = NewSourceAPIClientFromEnv() })
	return defaultSourceAPI
}

// Status names each provider and whether its key is loaded,
// without the key.
func (c *SourceAPIClient) Status() string {
	var parts []string
	for _, name := range []string{"fred", "congress", "courtlistener", "youtube", "newsapi_ai", "github_actions", "github_repo"} {
		p := c.providers[name]
		state := "no key"
		if c.keys[name] != "" {
			state = fmt.Sprintf("key loaded, %d a day", p.daily)
		}
		parts = append(parts, name+": "+state)
	}
	return strings.Join(parts, "; ")
}

// parseSourceAPIDaily reads "name=n,name=n"; a malformed or negative entry
// is ignored.
func parseSourceAPIDaily(s string) map[string]int {
	out := map[string]int{}
	for _, part := range strings.Split(s, ",") {
		name, val, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(val))
		if err != nil || n < 0 {
			continue
		}
		out[strings.TrimSpace(name)] = n
	}
	return out
}

// take counts one call against the provider's budget for the UTC day. It
// returns false and the time to the next UTC day when the budget is spent.
func (c *SourceAPIClient) take(p *sourceProvider) (bool, time.Duration) {
	now := c.now().UTC()
	day := now.Format("2006-01-02")
	c.mu.Lock()
	defer c.mu.Unlock()
	if day != c.day {
		c.day = day
		c.used = map[string]int{}
	}
	if c.used[p.name] >= p.daily {
		next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
		return false, next.Sub(now)
	}
	c.used[p.name]++
	return true, 0
}

type sourceAPIError struct {
	status     int
	msg        string
	retryAfter time.Duration
}

func (e *sourceAPIError) Error() string { return e.msg }

func badSourceRequest(format string, args ...any) error {
	return &sourceAPIError{status: http.StatusBadRequest, msg: fmt.Sprintf(format, args...)}
}

// value decodes and checks one parameter. It returns the upstream form: an
// int64 or a string.
func (sp sourceParam) value(raw json.RawMessage) (any, error) {
	switch sp.kind {
	case paramInt:
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, badSourceRequest("%s: want an integer", sp.name)
		}
		n, ok := v.(json.Number)
		if !ok {
			return nil, badSourceRequest("%s: want an integer", sp.name)
		}
		i, err := n.Int64()
		if err != nil || i < int64(sp.min) || i > int64(sp.max) {
			return nil, badSourceRequest("%s: want an integer from %d to %d", sp.name, sp.min, sp.max)
		}
		return i, nil
	case paramNumericID:
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			return nil, badSourceRequest("%s: want a positive numeric id", sp.name)
		}
		var digits string
		if trimmed[0] == '"' {
			if err := json.Unmarshal(trimmed, &digits); err != nil {
				return nil, badSourceRequest("%s: want a positive numeric id", sp.name)
			}
		} else {
			dec := json.NewDecoder(bytes.NewReader(trimmed))
			dec.UseNumber()
			var v any
			if err := dec.Decode(&v); err != nil {
				return nil, badSourceRequest("%s: want a positive numeric id", sp.name)
			}
			n, ok := v.(json.Number)
			if !ok {
				return nil, badSourceRequest("%s: want a positive numeric id", sp.name)
			}
			digits = n.String()
		}
		if !reNumericID.MatchString(digits) {
			return nil, badSourceRequest("%s: want a positive digits-only identifier", sp.name)
		}
		id, err := strconv.ParseInt(digits, 10, 64)
		if err != nil || id <= 0 {
			return nil, badSourceRequest("%s: want a positive digits-only identifier", sp.name)
		}
		return strconv.FormatInt(id, 10), nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, badSourceRequest("%s: want a string", sp.name)
	}
	switch sp.kind {
	case paramText:
		s = strings.TrimSpace(s)
		if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > sp.max {
			return nil, badSourceRequest("%s: want text of 1 to %d characters", sp.name, sp.max)
		}
		for _, r := range s {
			if unicode.IsControl(r) {
				return nil, badSourceRequest("%s: control characters are not allowed", sp.name)
			}
		}
		return s, nil
	case paramID:
		if !sp.pattern.MatchString(s) {
			return nil, badSourceRequest("%s: not a valid identifier", sp.name)
		}
		return s, nil
	case paramIDList:
		items := strings.Split(s, ",")
		if len(items) > sp.max {
			return nil, badSourceRequest("%s: at most %d identifiers", sp.name, sp.max)
		}
		for _, item := range items {
			if !sp.pattern.MatchString(item) {
				return nil, badSourceRequest("%s: not a valid identifier list", sp.name)
			}
		}
		return s, nil
	case paramEnum:
		for _, e := range sp.enum {
			if s == e {
				return s, nil
			}
		}
		return nil, badSourceRequest("%s: want one of %s", sp.name, strings.Join(sp.enum, ", "))
	case paramDate:
		if _, err := time.Parse("2006-01-02", s); err != nil {
			return nil, badSourceRequest("%s: want a date as YYYY-MM-DD", sp.name)
		}
		return s, nil
	case paramDateTime:
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return nil, badSourceRequest("%s: want an RFC 3339 time", sp.name)
		}
		return t.UTC().Format("2006-01-02T15:04:05Z"), nil
	case paramGitHubRepo:
		if !isValidGitHubRepoSlug(s) {
			return nil, badSourceRequest("%s: want owner/repo", sp.name)
		}
		return s, nil
	case paramGitHubRef:
		if !isValidGitHubRef(s) {
			return nil, badSourceRequest("%s: want a branch, tag or commit sha", sp.name)
		}
		return s, nil
	case paramGitHubDateOrTime:
		if !isValidGitHubTimestampOrDate(s) {
			return nil, badSourceRequest("%s: want a date or UTC timestamp", sp.name)
		}
		return s, nil
	case paramGitHubLaneBranch:
		if !isValidGitHubLaneBranch(s) {
			return nil, badSourceRequest("%s: want a lane/* branch name (excluding lane/land-*)", sp.name)
		}
		return s, nil
	case paramGitHubCreated:
		if !isValidGitHubCreatedFilter(s) {
			return nil, badSourceRequest("%s: want a valid GitHub created date or range", sp.name)
		}
		return s, nil
	}
	return nil, badSourceRequest("%s: unsupported parameter", sp.name)
}

func formatSourceValue(v any) string {
	switch t := v.(type) {
	case int64:
		return strconv.FormatInt(t, 10)
	case string:
		return t
	}
	return fmt.Sprint(v)
}

// build checks a request against the table and returns the upstream request
// without the key.
func (c *SourceAPIClient) build(req SourceAPIRequest) (*sourceProvider, sourceEndpoint, *http.Request, map[string]any, map[string]string, map[string]any, error) {
	p, ok := c.providers[req.Provider]
	if !ok {
		return nil, sourceEndpoint{}, nil, nil, nil, nil, badSourceRequest("unknown provider %q", req.Provider)
	}
	ep, ok := p.endpoints[req.Endpoint]
	if !ok {
		return nil, sourceEndpoint{}, nil, nil, nil, nil, badSourceRequest("unknown endpoint %q for %s", req.Endpoint, p.name)
	}
	known := map[string]sourceParam{}
	for _, sp := range ep.params {
		known[sp.name] = sp
	}
	for name := range req.Params {
		if _, ok := known[name]; !ok {
			return nil, sourceEndpoint{}, nil, nil, nil, nil, badSourceRequest("unknown parameter %q for %s.%s", name, p.name, ep.path)
		}
	}
	pathVals := map[string]string{}
	localVals := map[string]any{}
	query := url.Values{}
	body := map[string]any{}
	for k, v := range ep.fixed {
		if ep.method == http.MethodPost {
			body[k] = v
		} else {
			query.Set(k, formatSourceValue(v))
		}
	}
	for _, sp := range ep.params {
		raw, present := req.Params[sp.name]
		if !present || string(raw) == "null" {
			if sp.required {
				return nil, sourceEndpoint{}, nil, nil, nil, nil, badSourceRequest("%s is required", sp.name)
			}
			continue
		}
		v, err := sp.value(raw)
		if err != nil {
			return nil, sourceEndpoint{}, nil, nil, nil, nil, err
		}
		upstream := sp.upstream
		if upstream == "" {
			upstream = sp.name
		}
		switch sp.place {
		case inPath:
			pathVals[sp.name] = url.PathEscape(formatSourceValue(v))
		case inBody:
			body[upstream] = v
		case inLocal:
			localVals[sp.name] = v
		default:
			query.Set(upstream, formatSourceValue(v))
		}
	}
	var (
		path string
		err  error
	)
	if ep.pathFn != nil {
		path, err = ep.pathFn(pathVals, localVals)
	} else {
		path, err = fillSourcePath(ep.path, pathVals)
	}
	if err != nil {
		return nil, sourceEndpoint{}, nil, nil, nil, nil, err
	}
	if p.allowedRepos != nil {
		repo, _ := localVals["repo"].(string)
		if !p.allowedRepos[strings.ToLower(strings.TrimSpace(repo))] {
			return nil, sourceEndpoint{}, nil, nil, nil, nil, badSourceRequest("repo %q is not allowed for %s", repo, p.name)
		}
	}
	u, err := url.Parse(p.base)
	if err != nil {
		return nil, sourceEndpoint{}, nil, nil, nil, nil, &sourceAPIError{status: http.StatusInternalServerError, msg: "provider base is not a URL"}
	}
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawPath = ""
	u.RawQuery = query.Encode()
	var httpReq *http.Request
	if ep.method == http.MethodPost {
		httpReq, err = http.NewRequest(http.MethodPost, u.String(), nil)
	} else {
		httpReq, err = http.NewRequest(http.MethodGet, u.String(), nil)
	}
	if err != nil {
		return nil, sourceEndpoint{}, nil, nil, nil, nil, &sourceAPIError{status: http.StatusInternalServerError, msg: "could not build the upstream request"}
	}
	httpReq.Header.Set("User-Agent", sourceAPIUserAgent)
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range p.extraHeaders {
		httpReq.Header.Set(k, v)
	}
	return p, ep, httpReq, body, pathVals, localVals, nil
}

// fillSourcePath substitutes checked, escaped path values.
func fillSourcePath(tmpl string, vals map[string]string) (string, error) {
	var b strings.Builder
	for _, seg := range strings.Split(strings.TrimPrefix(tmpl, "/"), "/") {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			name := strings.TrimSuffix(strings.TrimPrefix(seg, "{"), "}")
			optional := strings.HasSuffix(name, "?")
			name = strings.TrimSuffix(name, "?")
			v, ok := vals[name]
			if !ok {
				if optional {
					continue
				}
				return "", badSourceRequest("%s is required", name)
			}
			seg = v
		}
		b.WriteString("/")
		b.WriteString(seg)
	}
	return b.String(), nil
}

// attachKey adds the key where the provider takes it.
func (c *SourceAPIClient) attachKey(p *sourceProvider, ep sourceEndpoint, req *http.Request, body map[string]any, key string) error {
	place, name := p.keyPlace, p.keyName
	if ep.keyPlace != nil {
		place, name = *ep.keyPlace, ep.keyName
	}
	switch place {
	case keyHeader:
		req.Header.Set(name, p.keyPrefix+key)
	case keyQuery:
		q := req.URL.Query()
		q.Set(name, key)
		req.URL.RawQuery = q.Encode()
	case keyBody:
		body[name] = key
	}
	if req.Method == http.MethodPost {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		req.Body = io.NopCloser(bytes.NewReader(data))
		req.ContentLength = int64(len(data))
		req.Header.Set("Content-Type", "application/json")
	}
	return nil
}

func scrubKey(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "[redacted]")
}

// Do runs one checked request. A *sourceAPIError carries the gateway status
// for a request that did not reach the upstream.
func (c *SourceAPIClient) Do(req SourceAPIRequest) (*SourceAPIResponse, error) {
	p, ep, httpReq, body, pathVals, localVals, err := c.build(req)
	if err != nil {
		return nil, err
	}
	key := c.keys[p.name]
	if key == "" {
		return nil, &sourceAPIError{status: http.StatusServiceUnavailable, msg: "provider not configured: " + p.name}
	}
	if wait := c.activeBackoff(p.name); wait > 0 {
		return nil, &sourceAPIError{
			status:     http.StatusTooManyRequests,
			retryAfter: wait,
			msg:        fmt.Sprintf("upstream rate limit active for %s; retry in %s", p.name, wait.Round(time.Second)),
		}
	}
	if p.name == "github_actions" {
		switch req.Endpoint {
		case "run_jobs":
			if respOut, verifyErr := c.verifyGitHubActionsRun(p, key, req.Endpoint, pathVals["run_id"]); verifyErr != nil || respOut != nil {
				return respOut, verifyErr
			}
		case "job_log_tail":
			if respOut, verifyErr := c.verifyGitHubActionsJob(p, key, req.Endpoint, pathVals["job_id"]); verifyErr != nil || respOut != nil {
				return respOut, verifyErr
			}
		}
	}
	if !ep.free {
		if ok, resetIn := c.take(p); !ok {
			return nil, &sourceAPIError{status: http.StatusTooManyRequests, retryAfter: resetIn,
				msg: fmt.Sprintf("daily budget of %s spent; resets in %s", p.name, resetIn.Round(time.Minute))}
		}
	}
	if err := c.attachKey(p, ep, httpReq, body, key); err != nil {
		return nil, &sourceAPIError{status: http.StatusInternalServerError, msg: "could not build the upstream request"}
	}
	start := c.now()
	resp, err := c.http.Do(httpReq)
	if err != nil {
		log.Printf("gateway: source-api %s.%s upstream request failed after %s: %s", p.name, logField(req.Endpoint, 64), c.now().Sub(start).Round(time.Millisecond), logText(scrubKey(err.Error(), key)))
		return nil, &sourceAPIError{status: http.StatusBadGateway, msg: "upstream request failed"}
	}
	isRedirectedLogResp := false
	if ep.followLogRedirect && resp.StatusCode == http.StatusFound {
		locRaw := resp.Header.Get("Location")
		_ = resp.Body.Close()
		locURL, locErr := allowedGitHubLogRedirect(p.base, locRaw)
		if locErr != nil {
			log.Printf("gateway: source-api %s.%s refused log redirect: %s", p.name, logField(req.Endpoint, 64), logText(locErr.Error()))
			return &SourceAPIResponse{
				Provider:       p.name,
				Endpoint:       req.Endpoint,
				UpstreamStatus: http.StatusFound,
				Error:          "upstream log redirect refused",
			}, nil
		}
		// Never carry the GitHub token or any auth header onto the log storage redirect.
		redirReq, reqErr := http.NewRequest(http.MethodGet, locURL.String(), nil)
		if reqErr != nil {
			return &SourceAPIResponse{
				Provider:       p.name,
				Endpoint:       req.Endpoint,
				UpstreamStatus: http.StatusFound,
				Error:          "could not build log redirect request",
			}, nil
		}
		redirReq.Header.Set("User-Agent", sourceAPIUserAgent)
		resp, err = c.http.Do(redirReq)
		if err != nil {
			log.Printf("gateway: source-api %s.%s log redirect fetch failed after %s (host=%s)", p.name, logField(req.Endpoint, 64), c.now().Sub(start).Round(time.Millisecond), logField(locURL.Host, 128))
			return nil, &sourceAPIError{status: http.StatusBadGateway, msg: "upstream log redirect failed"}
		}
		isRedirectedLogResp = true
	}
	defer func() { _ = resp.Body.Close() }()
	out := &SourceAPIResponse{Provider: p.name, Endpoint: req.Endpoint, UpstreamStatus: resp.StatusCode}
	if resp.StatusCode >= 300 {
		errData, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		log.Printf("gateway: source-api %s.%s upstream=%d bytes=%d in %s", p.name, logField(req.Endpoint, 64), resp.StatusCode, len(errData), c.now().Sub(start).Round(time.Millisecond))
		// Scope rate-limit backoff strictly to the primary API host response,
		// never to redirected blob storage (e.g. Azure blob expired-SAS 403s).
		if !isRedirectedLogResp {
			if wait, limited := parseUpstreamRateLimit(resp, c.now()); limited {
				c.recordBackoff(p.name, wait)
				out.RetryAfterSeconds = int(math.Ceil(wait.Seconds()))
			}
		}
		// An error body may echo the request, key included; only the
		// status goes back.
		out.Error = fmt.Sprintf("upstream answered %d", resp.StatusCode)
		return out, nil
	}
	if ep.streamTail {
		maxBytes := resolveGitHubJobLogMaxBytes(localVals)
		tail, totalRead, capped, readErr := readStreamTail(resp.Body, maxBytes+len(key), gitHubJobLogStreamMaxBytes)
		log.Printf("gateway: source-api %s.%s upstream=%d bytes=%d in %s", p.name, logField(req.Endpoint, 64), resp.StatusCode, totalRead, c.now().Sub(start).Round(time.Millisecond))
		if readErr != nil {
			out.Error = "upstream body ended early"
		}
		scrubbed := []byte(scrubKey(string(tail), key))
		truncated := capped || totalRead > int64(maxBytes) || len(scrubbed) > maxBytes
		if len(scrubbed) > maxBytes {
			scrubbed = scrubbed[len(scrubbed)-maxBytes:]
			// Drop up to 3 leading UTF-8 continuation bytes left by slicing mid-rune.
			for i := 0; i < 3 && len(scrubbed) > 0 && (scrubbed[0]&0xC0) == 0x80; i++ {
				scrubbed = scrubbed[1:]
			}
		}
		projected, projErr := projectGitHubJobLogTail(scrubbed, truncated, totalRead)
		if projErr != nil {
			out.Error = "upstream payload projection failed"
			return out, nil
		}
		out.Body = json.RawMessage(projected)
		return out, nil
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, sourceAPIMaxBody+1))
	log.Printf("gateway: source-api %s.%s upstream=%d bytes=%d in %s", p.name, logField(req.Endpoint, 64), resp.StatusCode, len(data), c.now().Sub(start).Round(time.Millisecond))
	if readErr != nil {
		out.Error = "upstream body ended early"
	}
	data = []byte(scrubKey(string(data), key))
	truncated := false
	if len(data) > sourceAPIMaxBody {
		data = data[:sourceAPIMaxBody]
		for len(data) > 0 && !utf8.Valid(data) {
			data = data[:len(data)-1]
		}
		truncated = true
	}
	if ep.project != nil {
		if truncated && !ep.followLogRedirect {
			out.Truncated = true
			out.Text = string(data)
			return out, nil
		}
		projected, projErr := ep.project(data, truncated, localVals)
		if projErr != nil {
			out.Error = "upstream payload projection failed"
			return out, nil
		}
		out.Body = json.RawMessage(projected)
		return out, nil
	}
	if truncated {
		out.Truncated = true
		out.Text = string(data)
		return out, nil
	}
	if json.Valid(data) {
		out.Body = json.RawMessage(data)
	} else {
		out.Text = strings.ToValidUTF8(string(data), "")
	}
	return out, nil
}

func (c *SourceAPIClient) doGitHubAPIGET(p *sourceProvider, key, endpointName, path string) ([]byte, *SourceAPIResponse, error) {
	if wait := c.activeBackoff(p.name); wait > 0 {
		return nil, nil, &sourceAPIError{
			status:     http.StatusTooManyRequests,
			retryAfter: wait,
			msg:        fmt.Sprintf("upstream rate limit active for %s; retry in %s", p.name, wait.Round(time.Second)),
		}
	}
	if ok, resetIn := c.take(p); !ok {
		return nil, nil, &sourceAPIError{
			status:     http.StatusTooManyRequests,
			retryAfter: resetIn,
			msg:        fmt.Sprintf("daily budget of %s spent; resets in %s", p.name, resetIn.Round(time.Minute)),
		}
	}
	u, err := url.Parse(p.base)
	if err != nil {
		return nil, nil, &sourceAPIError{status: http.StatusInternalServerError, msg: "provider base is not a URL"}
	}
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawPath = ""
	u.RawQuery = ""
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, &sourceAPIError{status: http.StatusInternalServerError, msg: "could not build the upstream request"}
	}
	req.Header.Set("User-Agent", sourceAPIUserAgent)
	req.Header.Set("Accept", "application/json")
	for k, v := range p.extraHeaders {
		req.Header.Set(k, v)
	}
	if err := c.attachKey(p, sourceEndpoint{}, req, nil, key); err != nil {
		return nil, nil, &sourceAPIError{status: http.StatusInternalServerError, msg: "could not build the upstream request"}
	}
	start := c.now()
	resp, err := c.http.Do(req)
	if err != nil {
		log.Printf("gateway: source-api %s.%s verification failed after %s: %s", p.name, logField(endpointName, 64), c.now().Sub(start).Round(time.Millisecond), logText(scrubKey(err.Error(), key)))
		return nil, nil, &sourceAPIError{status: http.StatusBadGateway, msg: "upstream request failed"}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		if wait, limited := parseUpstreamRateLimit(resp, c.now()); limited {
			c.recordBackoff(p.name, wait)
			return nil, &SourceAPIResponse{
				Provider:          p.name,
				Endpoint:          endpointName,
				UpstreamStatus:    resp.StatusCode,
				RetryAfterSeconds: int(math.Ceil(wait.Seconds())),
				Error:             fmt.Sprintf("upstream answered %d", resp.StatusCode),
			}, nil
		}
		return nil, nil, &sourceAPIError{status: http.StatusForbidden, msg: "github_actions run verification refused"}
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, sourceAPIMaxBody+1))
	if readErr != nil || len(data) > sourceAPIMaxBody {
		return nil, nil, &sourceAPIError{status: http.StatusForbidden, msg: "github_actions run verification refused"}
	}
	return data, nil, nil
}

func (c *SourceAPIClient) verifyGitHubActionsRun(p *sourceProvider, key, endpointName, runID string) (*SourceAPIResponse, error) {
	data, respOut, err := c.doGitHubAPIGET(p, key, endpointName, fmt.Sprintf("%s/runs/%s", gitHubActionsBasePath, runID))
	if err != nil || respOut != nil {
		return respOut, err
	}
	var run struct {
		ID         int64  `json:"id"`
		Path       string `json:"path"`
		Event      string `json:"event"`
		HeadBranch string `json:"head_branch"`
	}
	if err := json.Unmarshal(data, &run); err != nil {
		return nil, &sourceAPIError{status: http.StatusForbidden, msg: "github_actions run verification refused"}
	}
	if run.ID != 0 && strconv.FormatInt(run.ID, 10) != runID {
		return nil, &sourceAPIError{status: http.StatusForbidden, msg: "github_actions run id mismatch"}
	}
	if run.Path != ".github/workflows/ci.yml" || run.Event != "push" || !isValidGitHubLaneBranch(run.HeadBranch) {
		return nil, &sourceAPIError{status: http.StatusForbidden, msg: "github_actions run outside choir-hip/go-choir ci.yml push on lane/*"}
	}
	return nil, nil
}

func (c *SourceAPIClient) verifyGitHubActionsJob(p *sourceProvider, key, endpointName, jobID string) (*SourceAPIResponse, error) {
	data, respOut, err := c.doGitHubAPIGET(p, key, endpointName, fmt.Sprintf("%s/jobs/%s", gitHubActionsBasePath, jobID))
	if err != nil || respOut != nil {
		return respOut, err
	}
	var job struct {
		ID    int64 `json:"id"`
		RunID int64 `json:"run_id"`
	}
	if err := json.Unmarshal(data, &job); err != nil || job.RunID <= 0 {
		return nil, &sourceAPIError{status: http.StatusForbidden, msg: "github_actions job verification refused"}
	}
	if job.ID != 0 && strconv.FormatInt(job.ID, 10) != jobID {
		return nil, &sourceAPIError{status: http.StatusForbidden, msg: "github_actions job id mismatch"}
	}
	return c.verifyGitHubActionsRun(p, key, endpointName, strconv.FormatInt(job.RunID, 10))
}

func (c *SourceAPIClient) activeBackoff(provider string) time.Duration {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	until, ok := c.backoffUntil[provider]
	if !ok || !until.After(now) {
		return 0
	}
	return until.Sub(now)
}

func (c *SourceAPIClient) recordBackoff(provider string, d time.Duration) {
	if d <= 0 {
		return
	}
	if d > sourceAPIMaxBackoff {
		d = sourceAPIMaxBackoff
	}
	until := c.now().Add(d)
	c.mu.Lock()
	defer c.mu.Unlock()
	if prev, ok := c.backoffUntil[provider]; !ok || until.After(prev) {
		c.backoffUntil[provider] = until
	}
}

func parseUpstreamRateLimit(resp *http.Response, now time.Time) (time.Duration, bool) {
	if resp == nil {
		return 0, false
	}
	is429 := resp.StatusCode == http.StatusTooManyRequests
	is403Rate := resp.StatusCode == http.StatusForbidden &&
		(strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")) == "0" ||
			strings.TrimSpace(resp.Header.Get("Retry-After")) != "")
	if !is429 && !is403Rate {
		return 0, false
	}
	if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
		if secs, err := strconv.Atoi(ra); err == nil && secs > 0 {
			d := time.Duration(secs) * time.Second
			if d > sourceAPIMaxBackoff {
				d = sourceAPIMaxBackoff
			}
			return d, true
		}
		if t, err := http.ParseTime(ra); err == nil && t.After(now) {
			d := t.Sub(now)
			if d > sourceAPIMaxBackoff {
				d = sourceAPIMaxBackoff
			}
			return d, true
		}
	}
	if reset := strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset")); reset != "" {
		if epoch, err := strconv.ParseInt(reset, 10, 64); err == nil {
			t := time.Unix(epoch, 0)
			if t.After(now) {
				d := t.Sub(now)
				if d > sourceAPIMaxBackoff {
					d = sourceAPIMaxBackoff
				}
				return d, true
			}
		}
	}
	// GitHub REST API secondary rate-limit guidance: "wait at least one minute"
	// when Retry-After and X-RateLimit-Reset headers are absent on 429/403.
	return sourceAPIDefault429Backoff, true
}

func isValidGitHubLaneBranch(s string) bool {
	if !reGitHubLaneBranch.MatchString(s) {
		return false
	}
	if strings.HasPrefix(s, "lane/land-") {
		return false
	}
	if strings.Contains(s, "..") || strings.Contains(s, "//") {
		return false
	}
	if strings.HasSuffix(s, "/") || strings.HasSuffix(s, ".") {
		return false
	}
	return true
}

func isValidGitHubRef(s string) bool {
	if len(s) == 0 || len(s) > 200 || !reGitHubRef.MatchString(s) {
		return false
	}
	if strings.Contains(s, "..") || strings.Contains(s, "//") || strings.Contains(s, "?") || strings.Contains(s, "#") {
		return false
	}
	if strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/") || strings.HasSuffix(s, ".") {
		return false
	}
	return true
}

func isValidGitHubCreatedFilter(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	if left, right, isRange := strings.Cut(s, ".."); isRange {
		if strings.Contains(right, "..") {
			return false
		}
		return isValidGitHubTimestampOrDate(left) && isValidGitHubTimestampOrDate(right)
	}
	for _, prefix := range []string{">=", "<=", ">", "<"} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimPrefix(s, prefix)
			break
		}
	}
	return isValidGitHubTimestampOrDate(s)
}

func isValidGitHubTimestampOrDate(s string) bool {
	if !reGitHubCreatedPart.MatchString(s) {
		return false
	}
	if strings.Contains(s, "T") {
		_, err := time.Parse("2006-01-02T15:04:05Z", s)
		return err == nil
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func allowedGitHubLogRedirect(baseRaw, locRaw string) (*url.URL, error) {
	locRaw = strings.TrimSpace(locRaw)
	if locRaw == "" {
		return nil, fmt.Errorf("empty redirect location")
	}
	loc, err := url.Parse(locRaw)
	if err != nil || !loc.IsAbs() || loc.Host == "" {
		return nil, fmt.Errorf("malformed redirect location")
	}
	if loc.User != nil {
		return nil, fmt.Errorf("redirect location must not carry userinfo")
	}
	base, err := url.Parse(baseRaw)
	if err != nil {
		return nil, fmt.Errorf("invalid base URL")
	}
	baseHost := strings.ToLower(base.Hostname())
	if baseHost == "127.0.0.1" || baseHost == "localhost" || baseHost == "::1" {
		if (loc.Scheme == "http" || loc.Scheme == "https") && loc.Host == base.Host {
			return loc, nil
		}
		return nil, fmt.Errorf("disallowed test redirect host %q", loc.Host)
	}
	if loc.Scheme != "https" {
		return nil, fmt.Errorf("redirect scheme must be https")
	}
	if port := loc.Port(); port != "" && port != "443" {
		return nil, fmt.Errorf("disallowed redirect port %q", port)
	}
	host := strings.ToLower(loc.Hostname())
	if net.ParseIP(host) != nil {
		return nil, fmt.Errorf("redirect host must not be a literal IP")
	}
	if host == "objects.githubusercontent.com" ||
		strings.HasSuffix(host, ".actions.githubusercontent.com") ||
		strings.HasSuffix(host, ".blob.core.windows.net") {
		return loc, nil
	}
	return nil, fmt.Errorf("disallowed redirect host %q", host)
}

type projectedGitHubRun struct {
	ID           int64  `json:"id"`
	Name         string `json:"name,omitempty"`
	HeadBranch   string `json:"head_branch"`
	HeadSHA      string `json:"head_sha"`
	Event        string `json:"event,omitempty"`
	Status       string `json:"status,omitempty"`
	Conclusion   string `json:"conclusion,omitempty"`
	RunAttempt   int    `json:"run_attempt,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	RunStartedAt string `json:"run_started_at,omitempty"`
	HTMLURL      string `json:"html_url,omitempty"`
	DisplayTitle string `json:"display_title,omitempty"`
}

func projectGitHubLaneRuns(data []byte, _ bool, _ map[string]any) ([]byte, error) {
	var raw struct {
		TotalCount   int                  `json:"total_count"`
		WorkflowRuns []projectedGitHubRun `json:"workflow_runs"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	filtered := make([]projectedGitHubRun, 0, len(raw.WorkflowRuns))
	for _, r := range raw.WorkflowRuns {
		if strings.HasPrefix(r.HeadBranch, "lane/") && !strings.HasPrefix(r.HeadBranch, "lane/land-") {
			filtered = append(filtered, r)
		}
	}
	return json.Marshal(struct {
		TotalCount   int                  `json:"total_count"`
		WorkflowRuns []projectedGitHubRun `json:"workflow_runs"`
	}{
		TotalCount:   len(filtered),
		WorkflowRuns: filtered,
	})
}

type projectedGitHubStep struct {
	Name       string `json:"name"`
	Status     string `json:"status,omitempty"`
	Conclusion string `json:"conclusion,omitempty"`
	Number     int    `json:"number,omitempty"`
}

type projectedGitHubJob struct {
	ID          int64                 `json:"id"`
	RunID       int64                 `json:"run_id,omitempty"`
	RunAttempt  int                   `json:"run_attempt,omitempty"`
	Name        string                `json:"name"`
	Status      string                `json:"status,omitempty"`
	Conclusion  string                `json:"conclusion,omitempty"`
	StartedAt   string                `json:"started_at,omitempty"`
	CompletedAt string                `json:"completed_at,omitempty"`
	Labels      []string              `json:"labels,omitempty"`
	RunnerName  string                `json:"runner_name,omitempty"`
	Steps       []projectedGitHubStep `json:"steps,omitempty"`
}

func projectGitHubRunJobs(data []byte, _ bool, _ map[string]any) ([]byte, error) {
	var raw struct {
		TotalCount int                  `json:"total_count"`
		Jobs       []projectedGitHubJob `json:"jobs"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	if raw.Jobs == nil {
		raw.Jobs = []projectedGitHubJob{}
	}
	return json.Marshal(raw)
}

func resolveGitHubJobLogMaxBytes(localVals map[string]any) int {
	if v, ok := localVals["max_bytes"].(int64); ok && v >= 1024 && v <= gitHubJobLogMaxBytes {
		return int(v)
	}
	return gitHubJobLogDefaultMaxBytes
}

type tailRingBuffer struct {
	buf   []byte
	cap   int
	start int
	full  bool
}

func newTailRingBuffer(capacity int) *tailRingBuffer {
	if capacity <= 0 {
		capacity = 1
	}
	return &tailRingBuffer{
		buf: make([]byte, 0, capacity),
		cap: capacity,
	}
}

func (r *tailRingBuffer) Write(p []byte) {
	if len(p) == 0 {
		return
	}
	if len(p) >= r.cap {
		r.buf = r.buf[:r.cap]
		copy(r.buf, p[len(p)-r.cap:])
		r.start = 0
		r.full = true
		return
	}
	if !r.full {
		avail := r.cap - len(r.buf)
		if len(p) <= avail {
			r.buf = append(r.buf, p...)
			if len(r.buf) == r.cap {
				r.full = true
				r.start = 0
			}
			return
		}
		r.buf = append(r.buf, p[:avail]...)
		r.full = true
		r.start = 0
		p = p[avail:]
	}
	n := len(p)
	first := r.cap - r.start
	if n <= first {
		copy(r.buf[r.start:], p)
		r.start = (r.start + n) % r.cap
		return
	}
	copy(r.buf[r.start:], p[:first])
	copy(r.buf[0:], p[first:])
	r.start = n - first
}

func (r *tailRingBuffer) Bytes() []byte {
	if !r.full {
		out := make([]byte, len(r.buf))
		copy(out, r.buf)
		return out
	}
	out := make([]byte, r.cap)
	first := r.cap - r.start
	copy(out, r.buf[r.start:])
	copy(out[first:], r.buf[:r.start])
	return out
}

func readStreamTail(r io.Reader, keepBytes int, streamCap int64) ([]byte, int64, bool, error) {
	ring := newTailRingBuffer(keepBytes)
	chunk := make([]byte, 32<<10)
	var totalRead int64
	var capped bool
	for {
		if totalRead >= streamCap {
			var probe [1]byte
			n, perr := r.Read(probe[:])
			if n > 0 {
				capped = true
			}
			if perr != nil && perr != io.EOF {
				return ring.Bytes(), totalRead, capped, perr
			}
			break
		}
		toRead := len(chunk)
		if rem := streamCap - totalRead; int64(toRead) > rem {
			toRead = int(rem)
		}
		n, rerr := r.Read(chunk[:toRead])
		if n > 0 {
			ring.Write(chunk[:n])
			totalRead += int64(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return ring.Bytes(), totalRead, capped, rerr
		}
	}
	return ring.Bytes(), totalRead, capped, nil
}

func projectGitHubJobLogTail(tail []byte, truncated bool, bytesRead int64) ([]byte, error) {
	return json.Marshal(struct {
		Tail      string `json:"tail"`
		Truncated bool   `json:"truncated"`
		BytesRead int64  `json:"bytes_read"`
	}{
		Tail:      strings.ToValidUTF8(string(tail), ""),
		Truncated: truncated,
		BytesRead: bytesRead,
	})
}

// SourceAPIStatus names each source provider and whether its key is loaded.
func (h *Handler) SourceAPIStatus() string {
	c := h.sourceAPI
	if c == nil {
		c = defaultSourceAPIClient()
	}
	return c.Status()
}

// HandleSourceAPI serves POST /provider/v1/source-api.
func (h *Handler) HandleSourceAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeGatewayJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "method not allowed"})
		return
	}
	computerID, err := h.authenticateAutoputer(r)
	if err != nil {
		log.Printf("gateway: source-api authentication denied: %s", logText(err.Error()))
		writeAuthFailure(w, err)
		return
	}
	h.calls.Call(computerID, "source_api")
	var req SourceAPIRequest
	if err := h.decodeBody(w, r, bodyRouteSourceAPI, computerID, &req, true); err != nil {
		if status, ok := bodyRefusal(w, err); ok {
			writeGatewayJSON(w, status, ErrorResponse{Error: err.Error()})
			return
		}
		writeGatewayJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid request body"})
		return
	}
	c := h.sourceAPI
	if c == nil {
		c = defaultSourceAPIClient()
	}
	out, err := c.Do(req)
	if err != nil {
		status := http.StatusInternalServerError
		msg := "source-api failed"
		if se, ok := err.(*sourceAPIError); ok {
			status, msg = se.status, se.msg
			if se.retryAfter > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(max(1, int(se.retryAfter.Seconds()))))
			}
		}
		writeGatewayJSON(w, status, ErrorResponse{Error: msg})
		return
	}
	writeGatewayJSON(w, http.StatusOK, out)
}
