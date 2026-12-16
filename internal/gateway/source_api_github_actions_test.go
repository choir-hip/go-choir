package gateway

// Failure modes the host-side github_actions source-api provider must hold
// against (written before the code):
//
//  1. Unauthenticated caller (missing or invalid gateway token): 401, zero
//     upstream calls.
//  2. Unknown endpoint or parameter (including repo, owner, workflow, url,
//     token overrides): 400, zero upstream calls; guest can never escape
//     choir-hip/go-choir ci.yml.
//  3. lane_runs rejects non-lane/* branches, lane/land-*, path traversal,
//     query injection, out-of-range pagination, bad status, or malformed
//     created filter: 400, zero upstream calls.
//  4. lane_runs injects Authorization: Bearer <token>, GitHub API headers, and
//     fixed event=push, filters workflow_runs strictly to lane/* excluding
//     lane/land-*, projects clean compact JSON fields, and never leaks the
//     token into responses or logs.
//  5. run_jobs rejects non-numeric, zero, negative, float, traversal, or
//     injection run_id (400, zero upstream calls); before fetching jobs it
//     verifies GET /actions/runs/{run_id} has path==".github/workflows/ci.yml",
//     event=="push", and isValidGitHubLaneBranch(head_branch), failing closed
//     with 403 on main, non-ci.yml workflows, PR runs, or verification errors;
//     projects clean JSON jobs + steps.
//  6. job_log_tail rejects non-numeric/traversal job_id, verifies
//     GET /actions/jobs/{job_id} -> positive run_id -> /actions/runs/{run_id}
//     with the exact same ci.yml/push/lane/* confinement (403 on mismatch),
//     follows a single GitHub 302 redirect to an allowed log host WITHOUT
//     sending Authorization, never leaks the redirect URL or GitHub token,
//     refuses redirects to disallowed hosts (SSRF), and streams logs through a
//     bounded ring buffer (up to 64 KiB tail, 16 MiB stream cap) returning the
//     true EOF tail even for > 2 MiB logs.
//  7. Oversized non-log upstream response body is capped at sourceAPIMaxBody
//     and marked truncated instead of exhausting memory.
//  8. Real GitHub API 429 or 403 rate-limit refusal (Retry-After /
//     X-RateLimit-Reset / 60s fallback) passes only sanitized status +
//     retry_after_seconds (never upstream body or token) and enforces provider
//     backoff; Azure blob redirect 403s do NOT trigger GitHub API backoff.
//  9. Missing key returns 503 with zero upstream calls; env loading requires
//     dedicated GITHUB_ACTIONS_TOKEN with NO fallback to broad GITHUB_TOKEN;
//     Status() names github_actions without leaking the token.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testGitHubToken = "ghp_0123456789abcdef0123456789abcdef0123"

func githubActionsTestHandler(t *testing.T, base string, token string) (*Handler, string) {
	t.Helper()
	registry := NewIdentityRegistry(time.Hour)
	h := NewHandlerWithRateLimit(registry, nil, nil)
	keys := map[string]string{}
	if token != "" {
		keys["github_actions"] = token
	}
	h.sourceAPI = newSourceAPIClientForTest(base, keys, nil)
	cred, err := registry.IssueCredential("computer-wm3-laneci")
	if err != nil {
		t.Fatalf("issue credential: %v", err)
	}
	return h, cred.RawToken
}

func TestGitHubActionsRequiresGatewayToken(t *testing.T) {
	srv, seen := newSourceUpstream(t, 200, `{"total_count":0,"workflow_runs":[]}`)
	h, _ := githubActionsTestHandler(t, srv.URL, testGitHubToken)
	for _, tok := range []string{"", "bogus-token"} {
		w := callSourceAPI(h, tok, `{"provider":"github_actions","endpoint":"lane_runs","params":{}}`)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("token %q: status %d, want 401", tok, w.Code)
		}
	}
	if seen.calls.Load() != 0 {
		t.Fatalf("upstream called %d times without auth", seen.calls.Load())
	}
}

func TestGitHubActionsRefusesUnsafeOrInvalidParams(t *testing.T) {
	srv, seen := newSourceUpstream(t, 200, `{}`)
	h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)

	cases := map[string]string{
		"unknown endpoint":           `{"provider":"github_actions","endpoint":"delete_run","params":{}}`,
		"arbitrary repo override":    `{"provider":"github_actions","endpoint":"lane_runs","params":{"repo":"evil/repo"}}`,
		"arbitrary owner override":   `{"provider":"github_actions","endpoint":"lane_runs","params":{"owner":"evil"}}`,
		"arbitrary url override":     `{"provider":"github_actions","endpoint":"lane_runs","params":{"url":"https://evil.example"}}`,
		"arbitrary workflow":         `{"provider":"github_actions","endpoint":"lane_runs","params":{"workflow":"deploy.yml"}}`,
		"event override rejected":    `{"provider":"github_actions","endpoint":"lane_runs","params":{"event":"pull_request"}}`,
		"main branch rejected":       `{"provider":"github_actions","endpoint":"lane_runs","params":{"branch":"main"}}`,
		"land-verify branch":         `{"provider":"github_actions","endpoint":"lane_runs","params":{"branch":"land-verify/abc"}}`,
		"lane land-* branch":         `{"provider":"github_actions","endpoint":"lane_runs","params":{"branch":"lane/land-123"}}`,
		"lane traversal":             `{"provider":"github_actions","endpoint":"lane_runs","params":{"branch":"lane/../../etc"}}`,
		"lane query injection":       `{"provider":"github_actions","endpoint":"lane_runs","params":{"branch":"lane/foo?event=all"}}`,
		"lane double slash":          `{"provider":"github_actions","endpoint":"lane_runs","params":{"branch":"lane/a//b"}}`,
		"per_page zero":              `{"provider":"github_actions","endpoint":"lane_runs","params":{"per_page":0}}`,
		"per_page over 100":          `{"provider":"github_actions","endpoint":"lane_runs","params":{"per_page":101}}`,
		"page over 10":               `{"provider":"github_actions","endpoint":"lane_runs","params":{"page":11}}`,
		"bad status enum":            `{"provider":"github_actions","endpoint":"lane_runs","params":{"status":"all"}}`,
		"bad created range":          `{"provider":"github_actions","endpoint":"lane_runs","params":{"created":"2026-12-16&foo=bar"}}`,
		"invalid created date":       `{"provider":"github_actions","endpoint":"lane_runs","params":{"created":"2026-99-99"}}`,
		"run_jobs missing run_id":    `{"provider":"github_actions","endpoint":"run_jobs","params":{}}`,
		"run_jobs traversal string":  `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":"../secrets"}}`,
		"run_jobs slash in id":       `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":"12345/rerun"}}`,
		"run_jobs query in id":       `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":"12345?foo=bar"}}`,
		"run_jobs non-digits":        `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":"abc123"}}`,
		"run_jobs zero":              `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":0}}`,
		"run_jobs negative":          `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":-42}}`,
		"run_jobs float":             `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":123.45}}`,
		"run_jobs leading zero str":  `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":"0123"}}`,
		"run_jobs bad attempt":       `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":123,"attempt":0}}`,
		"job_log_tail bad job_id":    `{"provider":"github_actions","endpoint":"job_log_tail","params":{"job_id":"123/../../x"}}`,
		"job_log_tail max_bytes low": `{"provider":"github_actions","endpoint":"job_log_tail","params":{"job_id":999,"max_bytes":10}}`,
		"job_log_tail max_bytes hi":  `{"provider":"github_actions","endpoint":"job_log_tail","params":{"job_id":999,"max_bytes":9999999}}`,
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			w := callSourceAPI(h, gwTok, body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body=%s)", w.Code, w.Body.String())
			}
		})
	}
	if n := seen.calls.Load(); n != 0 {
		t.Fatalf("upstream called %d times for refused requests", n)
	}
}

func TestGitHubActionsLaneRunsProjectionAndFiltering(t *testing.T) {
	logs := captureGatewayLog(t)
	upstreamJSON := `{
		"total_count": 4,
		"workflow_runs": [
			{
				"id": 20100000001,
				"name": "CI",
				"head_branch": "main",
				"head_sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				"event": "push",
				"status": "completed",
				"conclusion": "success",
				"run_attempt": 1,
				"created_at": "2026-12-16T01:00:00Z",
				"updated_at": "2026-12-16T01:05:00Z",
				"run_started_at": "2026-12-16T01:00:02Z",
				"html_url": "https://github.com/choir-hip/go-choir/actions/runs/20100000001",
				"display_title": "main commit"
			},
			{
				"id": 20100000002,
				"name": "CI",
				"head_branch": "lane/land-999",
				"head_sha": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				"event": "push",
				"status": "completed",
				"conclusion": "success",
				"run_attempt": 1,
				"created_at": "2026-12-16T01:01:00Z"
			},
			{
				"id": 20100000003,
				"name": "CI",
				"head_branch": "land-verify/abc",
				"head_sha": "cccccccccccccccccccccccccccccccccccccccc",
				"event": "push",
				"status": "completed",
				"conclusion": "failure",
				"run_attempt": 1,
				"created_at": "2026-12-16T01:02:00Z"
			},
			{
				"id": 20100000004,
				"name": "CI",
				"head_branch": "lane/k9-wm3",
				"head_sha": "dddddddddddddddddddddddddddddddddddddddd",
				"event": "push",
				"status": "completed",
				"conclusion": "failure",
				"run_attempt": 1,
				"created_at": "2026-12-16T01:03:00Z",
				"updated_at": "2026-12-16T01:12:00Z",
				"run_started_at": "2026-12-16T01:03:04Z",
				"html_url": "https://github.com/choir-hip/go-choir/actions/runs/20100000004",
				"display_title": "feat: echo ` + testGitHubToken + `",
				"repository": {"full_name": "choir-hip/go-choir", "private": true},
				"actor": {"login": "bot", "avatar_url": "https://example.invalid/avatar"}
			}
		]
	}`

	srv, seen := newSourceUpstream(t, 200, upstreamJSON)
	h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)

	w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"lane_runs","params":{"per_page":50,"status":"completed","created":"2026-12-16T00:00:00Z..2026-12-17T00:00:00Z"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if seen.calls.Load() != 1 {
		t.Fatalf("upstream calls = %d, want 1", seen.calls.Load())
	}
	if got := seen.path.Load().(string); got != "/repos/choir-hip/go-choir/actions/workflows/ci.yml/runs" {
		t.Fatalf("upstream path = %q", got)
	}
	hdr := seen.header.Load().(http.Header)
	if hdr.Get("Authorization") != "Bearer "+testGitHubToken {
		t.Fatalf("Authorization header missing or wrong")
	}
	if hdr.Get("X-GitHub-Api-Version") != "2022-11-28" {
		t.Fatalf("X-GitHub-Api-Version = %q, want 2022-11-28", hdr.Get("X-GitHub-Api-Version"))
	}
	if !strings.Contains(hdr.Get("Accept"), "application/vnd.github+json") {
		t.Fatalf("Accept = %q", hdr.Get("Accept"))
	}
	q := seen.query.Load().(string)
	for _, want := range []string{"event=push", "per_page=50", "status=completed"} {
		if !strings.Contains(q, want) {
			t.Fatalf("query %q lacks %q", q, want)
		}
	}
	if strings.Contains(w.Body.String(), testGitHubToken) || strings.Contains(logs.String(), testGitHubToken) {
		t.Fatalf("host token leaked into response or logs")
	}

	var env SourceAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if env.UpstreamStatus != 200 || env.Error != "" {
		t.Fatalf("unexpected envelope: %+v", env)
	}

	var projected struct {
		TotalCount   int `json:"total_count"`
		WorkflowRuns []struct {
			ID           int64  `json:"id"`
			HeadBranch   string `json:"head_branch"`
			HeadSHA      string `json:"head_sha"`
			Conclusion   string `json:"conclusion"`
			DisplayTitle string `json:"display_title"`
		} `json:"workflow_runs"`
	}
	if err := json.Unmarshal(env.Body, &projected); err != nil {
		t.Fatalf("unmarshal projected body: %v (body=%s)", err, string(env.Body))
	}
	if len(projected.WorkflowRuns) != 1 {
		t.Fatalf("filtered workflow_runs = %d, want 1 (only lane/k9-wm3)", len(projected.WorkflowRuns))
	}
	run := projected.WorkflowRuns[0]
	if run.ID != 20100000004 || run.HeadBranch != "lane/k9-wm3" || run.Conclusion != "failure" {
		t.Fatalf("unexpected run projection: %+v", run)
	}
	if strings.Contains(string(env.Body), `"avatar_url"`) || strings.Contains(string(env.Body), `"repository"`) {
		t.Fatalf("raw unprojected fields leaked into response: %s", string(env.Body))
	}
	if !strings.Contains(run.DisplayTitle, "[redacted]") {
		t.Fatalf("expected echoed token to be redacted in display_title, got %q", run.DisplayTitle)
	}
}

func TestGitHubActionsRunJobsNumericIDAndAttemptProjection(t *testing.T) {
	upstreamJSON := `{
		"total_count": 2,
		"jobs": [
			{
				"id": 900000001,
				"run_id": 20100000004,
				"run_attempt": 1,
				"name": "Landing Gates",
				"status": "completed",
				"conclusion": "failure",
				"started_at": "2026-12-16T01:03:10Z",
				"completed_at": "2026-12-16T01:04:00Z",
				"labels": ["ubuntu-24.04"],
				"runner_name": "GitHub Actions 11",
				"check_run_url": "https://api.github.com/unused",
				"steps": [
					{"name": "Checkout", "status": "completed", "conclusion": "success", "number": 1},
					{"name": "Run landing gates", "status": "completed", "conclusion": "failure", "number": 2}
				]
			}
		]
	}`

	t.Run("integer run_id without attempt", func(t *testing.T) {
		var seenPath atomic.Value
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/repos/choir-hip/go-choir/actions/runs/20100000004":
				_, _ = io.WriteString(w, `{"id":20100000004,"path":".github/workflows/ci.yml","event":"push","head_branch":"lane/k9-wm3"}`)
			case "/repos/choir-hip/go-choir/actions/runs/20100000004/jobs":
				seenPath.Store(r.URL.EscapedPath())
				_, _ = io.WriteString(w, upstreamJSON)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)
		h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
		w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":20100000004,"per_page":100}}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		if got, _ := seenPath.Load().(string); got != "/repos/choir-hip/go-choir/actions/runs/20100000004/jobs" {
			t.Fatalf("path = %q", got)
		}
		var env SourceAPIResponse
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if strings.Contains(string(env.Body), `"check_run_url"`) {
			t.Fatalf("unprojected field leaked: %s", string(env.Body))
		}
		if !strings.Contains(string(env.Body), `"Run landing gates"`) {
			t.Fatalf("expected step name in projected jobs: %s", string(env.Body))
		}
	})

	t.Run("digits-only string run_id with attempt", func(t *testing.T) {
		var seenPath, seenQuery atomic.Value
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/repos/choir-hip/go-choir/actions/runs/20100000004":
				_, _ = io.WriteString(w, `{"id":20100000004,"path":".github/workflows/ci.yml","event":"push","head_branch":"lane/k9-wm3"}`)
			case "/repos/choir-hip/go-choir/actions/runs/20100000004/attempts/1/jobs":
				seenPath.Store(r.URL.EscapedPath())
				seenQuery.Store(r.URL.RawQuery)
				_, _ = io.WriteString(w, upstreamJSON)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)
		h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
		w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":"20100000004","attempt":1,"per_page":100}}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		if got, _ := seenPath.Load().(string); got != "/repos/choir-hip/go-choir/actions/runs/20100000004/attempts/1/jobs" {
			t.Fatalf("path = %q", got)
		}
		if q, _ := seenQuery.Load().(string); strings.Contains(q, "attempt=") {
			t.Fatalf("attempt leaked into query string: %q", q)
		}
	})
}

func TestGitHubActionsJobLogTailRedirectStripsAuthAndBoundsSize(t *testing.T) {
	logs := captureGatewayLog(t)
	var apiCalls, blobCalls atomic.Int32
	var blobSawAuth atomic.Bool

	const sasSecret = "sig=TOPSECRETSAS123456"
	bigLog := strings.Repeat("2026-12-16T01:03:11Z ok line\n", 400) +
		"2026-12-16T01:03:59Z FAIL: scripts/check-guest-security-epoch\n" +
		"2026-12-16T01:04:00Z echo " + testGitHubToken + "\n"

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/choir-hip/go-choir/actions/jobs/900000001":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":900000001,"run_id":20100000004}`)
			return
		case "/repos/choir-hip/go-choir/actions/runs/20100000004":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":20100000004,"path":".github/workflows/ci.yml","event":"push","head_branch":"lane/k9-wm3"}`)
			return
		case "/repos/choir-hip/go-choir/actions/jobs/900000001/logs":
			apiCalls.Add(1)
			if r.Header.Get("Authorization") != "Bearer "+testGitHubToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Location", srv.URL+"/blob/log-900000001?"+sasSecret)
			w.WriteHeader(http.StatusFound)
			return
		case "/blob/log-900000001":
			blobCalls.Add(1)
			if r.Header.Get("Authorization") != "" {
				blobSawAuth.Store(true)
			}
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, bigLog)
			return
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
	w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"job_log_tail","params":{"job_id":900000001,"max_bytes":2048}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if apiCalls.Load() != 1 || blobCalls.Load() != 1 {
		t.Fatalf("calls api=%d blob=%d, want 1 and 1", apiCalls.Load(), blobCalls.Load())
	}
	if blobSawAuth.Load() {
		t.Fatalf("Authorization header was forwarded on redirect to log storage!")
	}
	if strings.Contains(w.Body.String(), testGitHubToken) || strings.Contains(logs.String(), testGitHubToken) {
		t.Fatalf("GitHub token leaked in response or logs")
	}
	if strings.Contains(w.Body.String(), sasSecret) || strings.Contains(logs.String(), sasSecret) {
		t.Fatalf("signed redirect SAS query leaked in response or logs")
	}

	var env SourceAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	var tail struct {
		Tail      string `json:"tail"`
		Truncated bool   `json:"truncated"`
		BytesRead int    `json:"bytes_read"`
	}
	if err := json.Unmarshal(env.Body, &tail); err != nil {
		t.Fatalf("unmarshal tail: %v (body=%s)", err, string(env.Body))
	}
	if !tail.Truncated || len(tail.Tail) > 2048 {
		t.Fatalf("expected truncated tail <= 2048 bytes, got truncated=%v len=%d", tail.Truncated, len(tail.Tail))
	}
	if !strings.Contains(tail.Tail, "FAIL: scripts/check-guest-security-epoch") {
		t.Fatalf("tail missing expected failure line: %q", tail.Tail)
	}
}

func TestGitHubActionsJobLogTailRejectsDisallowedRedirectHost(t *testing.T) {
	evilHit := atomic.Int32{}
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHit.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "stolen")
	}))
	t.Cleanup(evil.Close)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/choir-hip/go-choir/actions/jobs/900000001":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":900000001,"run_id":20100000004}`)
		case "/repos/choir-hip/go-choir/actions/runs/20100000004":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":20100000004,"path":".github/workflows/ci.yml","event":"push","head_branch":"lane/k9-wm3"}`)
		case "/repos/choir-hip/go-choir/actions/jobs/900000001/logs":
			w.Header().Set("Location", evil.URL+"/steal")
			w.WriteHeader(http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
	w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"job_log_tail","params":{"job_id":900000001}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if evilHit.Load() != 0 {
		t.Fatalf("disallowed redirect host was contacted!")
	}
	var env SourceAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env.Error == "" || len(env.Body) != 0 {
		t.Fatalf("expected sanitized error for disallowed redirect, got %+v", env)
	}
}

func TestGitHubActionsRateLimitBackoffAndSanitizedError(t *testing.T) {
	logs := captureGatewayLog(t)
	var calls atomic.Int32
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(now.Add(120*time.Second).Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"message":"API rate limit exceeded for token `+testGitHubToken+`"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"total_count":0,"workflow_runs":[]}`)
	}))
	t.Cleanup(srv.Close)

	h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
	h.sourceAPI.now = func() time.Time { return now }

	// First call hits upstream 403 rate limit: sanitized envelope, RetryAfterSeconds set.
	w1 := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"lane_runs","params":{}}`)
	if w1.Code != http.StatusOK {
		t.Fatalf("first call status %d: %s", w1.Code, w1.Body.String())
	}
	if strings.Contains(w1.Body.String(), testGitHubToken) || strings.Contains(w1.Body.String(), "API rate limit exceeded") {
		t.Fatalf("upstream error body or token leaked: %s", w1.Body.String())
	}
	if strings.Contains(logs.String(), testGitHubToken) {
		t.Fatalf("token leaked into log")
	}
	var env SourceAPIResponse
	if err := json.Unmarshal(w1.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env.UpstreamStatus != 403 || env.RetryAfterSeconds != 120 {
		t.Fatalf("unexpected rate-limit envelope: %+v", env)
	}

	// Second call during backoff returns 429 locally without touching upstream.
	w2 := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"lane_runs","params":{}}`)
	if w2.Code != http.StatusTooManyRequests {
		t.Fatalf("during backoff status = %d, want 429", w2.Code)
	}
	if w2.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header during backoff")
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream called %d times during active backoff, want 1", calls.Load())
	}

	// Once the provider reset window passes, requests resume cleanly.
	now = now.Add(121 * time.Second)
	w3 := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"lane_runs","params":{}}`)
	if w3.Code != http.StatusOK {
		t.Fatalf("after backoff status = %d, want 200 (%s)", w3.Code, w3.Body.String())
	}
	if calls.Load() != 2 {
		t.Fatalf("upstream calls after backoff = %d, want 2", calls.Load())
	}
}

func TestGitHubActionsRequiresDedicatedTokenAndStatus(t *testing.T) {
	srv, seen := newSourceUpstream(t, 200, `{}`)
	h, gwTok := githubActionsTestHandler(t, srv.URL, "")
	w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"lane_runs","params":{}}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing key status = %d, want 503", w.Code)
	}
	if seen.calls.Load() != 0 {
		t.Fatalf("upstream called without key")
	}

	// Broad GITHUB_TOKEN MUST NOT be used as fallback for github_actions.
	t.Setenv(EnvGitHubActionsToken, "")
	t.Setenv("GITHUB_TOKEN", testGitHubToken)
	c1 := NewSourceAPIClientFromEnv()
	if c1.keys["github_actions"] != "" {
		t.Fatalf("github_actions must NOT fall back to broad GITHUB_TOKEN")
	}
	if s := c1.Status(); !strings.Contains(s, "github_actions: no key") {
		t.Fatalf("expected github_actions: no key in Status(), got %q", s)
	}

	const dedicated = "ghp_dedicated00000000000000000000000000"
	t.Setenv(EnvGitHubActionsToken, dedicated)
	c2 := NewSourceAPIClientFromEnv()
	if c2.keys["github_actions"] != dedicated {
		t.Fatalf("expected GITHUB_ACTIONS_TOKEN to be loaded")
	}
	if s := c2.Status(); strings.Contains(s, dedicated) || !strings.Contains(s, "github_actions: key loaded, 5000 a day") {
		t.Fatalf("unexpected Status(): %q", strings.ReplaceAll(s, dedicated, "[redacted]"))
	}
}

func TestGitHubActionsOversizedBodyBounded(t *testing.T) {
	big := `{"total_count":1,"workflow_runs":[{"id":1,"head_branch":"lane/a","display_title":"` +
		strings.Repeat("x", sourceAPIMaxBody+2048) + `"}]}`
	srv, _ := newSourceUpstream(t, 200, big)
	h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
	w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"lane_runs","params":{}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	var env SourceAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !env.Truncated || len(env.Text) > sourceAPIMaxBody || len(env.Body) != 0 {
		t.Fatalf("expected bounded truncation, got truncated=%v text=%d body=%d", env.Truncated, len(env.Text), len(env.Body))
	}
}

func TestAllowedGitHubLogRedirectProductionAllowlist(t *testing.T) {
	const prodBase = "https://api.github.com"
	allow := []string{
		"https://objects.githubusercontent.com/logs/123?sig=abc",
		"https://pipelinesghubeus13.actions.githubusercontent.com/abc/logs?sig=xyz",
		"https://productionresultssa1.blob.core.windows.net/actions-results/log.txt?sv=2022",
	}
	for _, raw := range allow {
		if _, err := allowedGitHubLogRedirect(prodBase, raw); err != nil {
			t.Fatalf("expected %q allowed, got error: %v", raw, err)
		}
	}
	deny := []string{
		"",
		"/relative/path",
		"http://objects.githubusercontent.com/logs/123",
		"https://evil.example.com/logs/123",
		"https://objects.githubusercontent.com.evil.com/logs/123",
		"https://169.254.169.254/latest/meta-data/",
		"https://127.0.0.1/internal",
		"https://user:pass@objects.githubusercontent.com/logs/123",
		"https://objects.githubusercontent.com:8443/logs/123",
	}
	for _, raw := range deny {
		if u, err := allowedGitHubLogRedirect(prodBase, raw); err == nil {
			t.Fatalf("expected %q denied, got allowed URL %v", raw, u)
		}
	}
}

func TestGitHubActionsRunJobsAndLogTailRefuseOutOfScopeRuns(t *testing.T) {
	cases := []struct {
		name      string
		runJSON   string
		runStatus int
		jobJSON   string
		jobStatus int
	}{
		{
			name:    "main branch run",
			runJSON: `{"id":101,"path":".github/workflows/ci.yml","event":"push","head_branch":"main"}`,
			jobJSON: `{"id":501,"run_id":101}`,
		},
		{
			name:    "lane land-* branch run",
			runJSON: `{"id":102,"path":".github/workflows/ci.yml","event":"push","head_branch":"lane/land-42"}`,
			jobJSON: `{"id":502,"run_id":102}`,
		},
		{
			name:    "non-ci.yml flake-bump workflow",
			runJSON: `{"id":103,"path":".github/workflows/flake-bump.yml","event":"push","head_branch":"lane/k9-wm3"}`,
			jobJSON: `{"id":503,"run_id":103}`,
		},
		{
			name:    "non-ci.yml deploy workflow",
			runJSON: `{"id":104,"path":".github/workflows/deploy.yml","event":"push","head_branch":"lane/k9-wm3"}`,
			jobJSON: `{"id":504,"run_id":104}`,
		},
		{
			name:    "pull_request event run",
			runJSON: `{"id":105,"path":".github/workflows/ci.yml","event":"pull_request","head_branch":"lane/k9-wm3"}`,
			jobJSON: `{"id":505,"run_id":105}`,
		},
		{
			name:      "upstream 404 on run verification",
			runStatus: http.StatusNotFound,
			runJSON:   `{"message":"Not Found"}`,
			jobJSON:   `{"id":506,"run_id":106}`,
		},
	}

	for _, tc := range cases {
		t.Run("run_jobs/"+tc.name, func(t *testing.T) {
			var jobsCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/jobs") {
					jobsCalls.Add(1)
				}
				status := tc.runStatus
				if status == 0 {
					status = http.StatusOK
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, tc.runJSON)
			}))
			t.Cleanup(srv.Close)

			h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
			w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"run_jobs","params":{"run_id":101}}`)
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body=%s)", w.Code, w.Body.String())
			}
			if jobsCalls.Load() != 0 {
				t.Fatalf("upstream /jobs called %d times on refused run", jobsCalls.Load())
			}
		})

		t.Run("job_log_tail/"+tc.name, func(t *testing.T) {
			var logCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/logs") {
					logCalls.Add(1)
				}
				w.Header().Set("Content-Type", "application/json")
				if strings.Contains(r.URL.Path, "/actions/jobs/") {
					status := tc.jobStatus
					if status == 0 {
						status = http.StatusOK
					}
					w.WriteHeader(status)
					_, _ = io.WriteString(w, tc.jobJSON)
					return
				}
				status := tc.runStatus
				if status == 0 {
					status = http.StatusOK
				}
				w.WriteHeader(status)
				_, _ = io.WriteString(w, tc.runJSON)
			}))
			t.Cleanup(srv.Close)

			h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
			w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"job_log_tail","params":{"job_id":501}}`)
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body=%s)", w.Code, w.Body.String())
			}
			if logCalls.Load() != 0 {
				t.Fatalf("upstream /logs called %d times on refused job", logCalls.Load())
			}
		})
	}

	t.Run("job_log_tail/non-positive run_id on job", func(t *testing.T) {
		var logCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/logs") {
				logCalls.Add(1)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":507,"run_id":0}`)
		}))
		t.Cleanup(srv.Close)

		h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
		w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"job_log_tail","params":{"job_id":507}}`)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if logCalls.Load() != 0 {
			t.Fatalf("upstream /logs called despite invalid run_id")
		}
	})
}

func TestGitHubActionsBlobRedirect403DoesNotTriggerBackoff(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/choir-hip/go-choir/actions/jobs/900000001":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":900000001,"run_id":20100000004}`)
		case "/repos/choir-hip/go-choir/actions/runs/20100000004":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":20100000004,"path":".github/workflows/ci.yml","event":"push","head_branch":"lane/k9-wm3"}`)
		case "/repos/choir-hip/go-choir/actions/jobs/900000001/logs":
			w.Header().Set("Location", srv.URL+"/blob/expired-sas")
			w.WriteHeader(http.StatusFound)
		case "/blob/expired-sas":
			// Simulate Azure Blob Storage 403 (e.g. expired SAS); must NOT trigger github_actions backoff.
			w.Header().Set("Retry-After", "300")
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "<Error><Code>AuthenticationFailed</Code></Error>")
		case "/repos/choir-hip/go-choir/actions/workflows/ci.yml/runs":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"total_count":0,"workflow_runs":[]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
	w1 := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"job_log_tail","params":{"job_id":900000001}}`)
	if w1.Code != http.StatusOK {
		t.Fatalf("first call status = %d, want 200", w1.Code)
	}
	var env SourceAPIResponse
	if err := json.Unmarshal(w1.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env.UpstreamStatus != http.StatusForbidden || env.RetryAfterSeconds != 0 {
		t.Fatalf("unexpected envelope for blob 403: %+v", env)
	}

	// Next GitHub API call must NOT be blocked by backoff.
	w2 := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"lane_runs","params":{}}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("subsequent lane_runs status = %d, want 200 (blob 403 wrongly triggered backoff: %s)", w2.Code, w2.Body.String())
	}
}

func TestGitHubActionsJobLogTailRingBufferOver2MiB(t *testing.T) {
	// Construct a > 2.5 MiB synthetic log where the failure marker is strictly past 2 MiB.
	const fillerLine = "2026-12-16T01:03:11Z normal build output filler line 0123456789abcdef\n"
	repeats := ((2*1024*1024 + 512*1024) / len(fillerLine)) + 1
	const eofMarker = "2026-12-16T01:09:59Z EOF_TAIL_MARKER: guest-security-epoch: FAIL abcdef123456 \"msg\" touches internal/gateway/source_api.go\n"
	bigLog := strings.Repeat(fillerLine, repeats) + eofMarker
	if len(bigLog) <= 2*1024*1024+500*1024 {
		t.Fatalf("synthetic log too small: %d", len(bigLog))
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/choir-hip/go-choir/actions/jobs/900000002":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":900000002,"run_id":20100000004}`)
		case "/repos/choir-hip/go-choir/actions/runs/20100000004":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":20100000004,"path":".github/workflows/ci.yml","event":"push","head_branch":"lane/k9-wm3"}`)
		case "/repos/choir-hip/go-choir/actions/jobs/900000002/logs":
			w.Header().Set("Location", srv.URL+"/blob/log-900000002")
			w.WriteHeader(http.StatusFound)
		case "/blob/log-900000002":
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, bigLog)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
	w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"job_log_tail","params":{"job_id":900000002,"max_bytes":4096}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var env SourceAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	var tail struct {
		Tail      string `json:"tail"`
		Truncated bool   `json:"truncated"`
		BytesRead int64  `json:"bytes_read"`
	}
	if err := json.Unmarshal(env.Body, &tail); err != nil {
		t.Fatalf("unmarshal tail: %v (body=%s)", err, string(env.Body))
	}
	if !tail.Truncated {
		t.Fatalf("expected truncated=true for >2.5 MiB log")
	}
	if tail.BytesRead != int64(len(bigLog)) {
		t.Fatalf("bytes_read = %d, want %d", tail.BytesRead, len(bigLog))
	}
	if len(tail.Tail) > 4096 {
		t.Fatalf("tail len = %d, want <= 4096", len(tail.Tail))
	}
	if !strings.HasSuffix(tail.Tail, eofMarker) {
		t.Fatalf("expected true EOF marker at tail end; got tail suffix %q", tail.Tail[max(0, len(tail.Tail)-200):])
	}
}

type repeatingReader struct {
	remaining int64
	pattern   []byte
	offset    int
}

func (r *repeatingReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	for i := range p {
		p[i] = r.pattern[r.offset%len(r.pattern)]
		r.offset++
	}
	r.remaining -= int64(len(p))
	return len(p), nil
}

func TestReadStreamTailCapsRogueStream(t *testing.T) {
	const capBytes = 1 << 20 // 1 MiB for fast unit test
	r := &repeatingReader{
		remaining: capBytes + 64*1024,
		pattern:   []byte("0123456789abcdef"),
	}
	tail, totalRead, capped, err := readStreamTail(r, 1024, capBytes)
	if err != nil {
		t.Fatalf("readStreamTail err: %v", err)
	}
	if !capped {
		t.Fatalf("expected capped=true")
	}
	if totalRead != capBytes {
		t.Fatalf("totalRead = %d, want %d", totalRead, capBytes)
	}
	if len(tail) != 1024 {
		t.Fatalf("tail len = %d, want 1024", len(tail))
	}
}

func TestGitHubActionsRateLimitNoHeader60sFallback(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	srv, _ := newSourceUpstream(t, http.StatusTooManyRequests, `{"message":"secondary rate limit"}`)
	h, gwTok := githubActionsTestHandler(t, srv.URL, testGitHubToken)
	h.sourceAPI.now = func() time.Time { return now }

	w := callSourceAPI(h, gwTok, `{"provider":"github_actions","endpoint":"lane_runs","params":{}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var env SourceAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env.UpstreamStatus != http.StatusTooManyRequests || env.RetryAfterSeconds != 60 {
		t.Fatalf("unexpected fallback backoff: %+v", env)
	}
}

