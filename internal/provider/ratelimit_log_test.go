package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Slice 1 of the learned pacer (docs/definitions/choir-learned-pacer-2026-12-09.md):
// a logger of the rate-limit headers each provider sends. These tests were
// written before the logger: with the hook stubbed to log nothing each
// asserts the missing line.

type rlCapture struct {
	mu    sync.Mutex
	lines []string
}

func (c *rlCapture) add(format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lines = append(c.lines, fmt.Sprintf(format, args...))
}

func (c *rlCapture) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.lines...)
}

// rlSetup resets the dedupe state, injects a clock and captures the lines.
func rlSetup(t *testing.T) (*rlCapture, *time.Time) {
	t.Helper()
	oldNow, oldLogf, oldState := rateLimitNow, rateLimitLogf, rateLimitState
	cap := &rlCapture{}
	clock := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	rateLimitNow = func() time.Time { return clock }
	rateLimitLogf = cap.add
	rateLimitState = newRateLimitDedupe()
	t.Cleanup(func() { rateLimitNow, rateLimitLogf, rateLimitState = oldNow, oldLogf, oldState })
	return cap, &clock
}

func rlHeader(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

func rlHas(t *testing.T, lines []string, want ...string) string {
	t.Helper()
	for _, l := range lines {
		ok := strings.HasPrefix(l, "provider: ratelimit ")
		for _, w := range want {
			if !strings.Contains(" "+l+" ", " "+w+" ") {
				ok = false
			}
		}
		if ok {
			return l
		}
	}
	t.Fatalf("no ratelimit line with %v in %q", want, lines)
	return ""
}

const rlModel = "nvidia/nemotron-3.5-super-vl:free"

func rlOne(t *testing.T, h http.Header) string {
	t.Helper()
	cap, _ := rlSetup(t)
	logRateLimitHeaders("openrouter", rlModel, 429, h)
	lines := cap.all()
	if len(lines) != 1 {
		t.Fatalf("lines = %q", lines)
	}
	return lines[0]
}

// --- one test per call site ---

func rlSiteHeaders(w http.ResponseWriter) {
	w.Header().Set("X-RateLimit-Reset", "30")
	w.Header().Set("X-RateLimit-Limit", "100")
}

func rlWant(t *testing.T, cap *rlCapture, provider, model string, status int) {
	t.Helper()
	rlHas(t, cap.all(), "provider="+provider, "model="+model, fmt.Sprintf("status=%d", status), "x_ratelimit_reset=30", "x_ratelimit_limit=100")
}

func rlReq() LLMRequest {
	return LLMRequest{Messages: []Message{{Role: "user", Content: []Block{{Type: "text", Text: "hi"}}}}}
}

func TestRateLimitSiteOpenRouter(t *testing.T) {
	cap, _ := rlSetup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rlSiteHeaders(w)
		w.WriteHeader(429)
		_, _ = io.WriteString(w, `{"error":{"message":"Rate limit exceeded: too many requests"}}`)
	}))
	defer srv.Close()
	_, _ = newTestOpenRouter(t, srv).call(context.Background(), rlReq(), nil)
	rlWant(t, cap, "openrouter", openRouterTestModel, 429)
}

func TestRateLimitSiteRiver(t *testing.T) {
	cap, _ := rlSetup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rlSiteHeaders(w)
		w.WriteHeader(429)
		_, _ = io.WriteString(w, `{"error":{"message":"too many requests"}}`)
	}))
	defer srv.Close()
	_, _ = newTestRiver(t, srv).call(context.Background(), rlReq(), nil)
	rlWant(t, cap, "river", riverTestModel, 429)
}

func TestRateLimitSiteSynthetic(t *testing.T) {
	cap, _ := rlSetup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rlSiteHeaders(w)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	p, err := NewSyntheticProvider(SyntheticConfig{APIKey: "syn-test-key", ModelID: syntheticTestModel, BaseURL: srv.URL + "/openai/v1"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = p.Call(context.Background(), rlReq())
	rlWant(t, cap, "synthetic", syntheticTestModel, 503)
}

// A transport error has no response: the hook sits after the error check.
func TestRateLimitSiteSyntheticTransportErrorLogsNothing(t *testing.T) {
	cap, _ := rlSetup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	p, err := NewSyntheticProvider(SyntheticConfig{APIKey: "syn-test-key", ModelID: syntheticTestModel, BaseURL: url + "/openai/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Call(context.Background(), rlReq()); err == nil {
		t.Fatal("expected a transport error")
	}
	if l := cap.all(); len(l) != 0 {
		t.Fatalf("lines = %q", l)
	}
}

func TestRateLimitSiteOpenCodeLogsParkedAndServedAttempts(t *testing.T) {
	cap, _ := rlSetup(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rlSiteHeaders(w)
		if r.Header.Get("Authorization") == "Bearer key-limited" {
			calls.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"limit"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"x","model":"deepseek-v4.1-flash","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer srv.Close()
	pool := newOpenCodeKeyPool([]openCodeKey{{name: "K1", value: "key-limited"}, {name: "K2", value: "key-ok"}})
	p := &OpenCodeProvider{keys: pool, modelID: "deepseek-v4.1-flash", baseURL: srv.URL, providerName: "opencode-go", httpClient: srv.Client()}
	for _, s := range []string{"s1", "s2", "s3", "s4", "s5", "s6"} {
		if _, err := p.Call(context.Background(), LLMRequest{ConversationID: s, Messages: rlReq().Messages}); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("limited key called %d times, want 1 then parked", calls.Load())
	}
	lines := cap.all()
	rlHas(t, lines, "provider=opencode-go", "model=deepseek-v4.1-flash", "status=429", "x_ratelimit_reset=30")
	rlHas(t, lines, "provider=opencode-go", "model=deepseek-v4.1-flash", "status=200", "x_ratelimit_reset=30")
	for _, l := range lines {
		if strings.Contains(l, "key-") || strings.Contains(l, "K1") {
			t.Fatalf("key name or value in %q", l)
		}
	}
}

func TestRateLimitSiteOpenCodeParkedAttemptStillParksAndErrs(t *testing.T) {
	cap, _ := rlSetup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rlSiteHeaders(w)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"message":"limit"}}`)
	}))
	defer srv.Close()
	pool := newOpenCodeKeyPool([]openCodeKey{{name: "K1", value: "key-limited"}})
	p := &OpenCodeProvider{keys: pool, modelID: "deepseek-v4.1-flash", baseURL: srv.URL, providerName: "opencode-go", httpClient: srv.Client()}
	_, err := p.Call(context.Background(), LLMRequest{ConversationID: "s", Messages: rlReq().Messages})
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("err = %v", err)
	}
	if _, ok := pool.pick("s", nil); ok {
		t.Fatal("the 429 key is not parked")
	}
	rlHas(t, cap.all(), "provider=opencode-go", "status=429")
}

func TestRateLimitSiteChatGPTLogsThe401AndTheRetry(t *testing.T) {
	cap, _ := rlSetup(t)
	authPath := writeTestCodexAuth(t, "old-access", "refresh-123", time.Now().UTC())
	refreshServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"access_token":"new-access","refresh_token":"new-refresh"}`)
	}))
	defer refreshServer.Close()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rlSiteHeaders(w)
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"model\":\"gpt-5.5\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n")
	}))
	defer srv.Close()
	p, err := NewChatGPTProvider(ChatGPTConfig{ModelID: "gpt-6-luna", BaseURL: srv.URL + "/responses", AuthPath: authPath})
	if err != nil {
		t.Fatal(err)
	}
	p.httpClient = srv.Client()
	p.auth.refreshURL = refreshServer.URL
	p.auth.httpClient = refreshServer.Client()
	if _, err := p.Call(context.Background(), LLMRequest{Messages: rlReq().Messages, MaxTokens: 64}); err != nil {
		t.Fatal(err)
	}
	rlWant(t, cap, "chatgpt", "gpt-6-luna", 401)
	rlWant(t, cap, "chatgpt", "gpt-6-luna", 200)
}

func TestRateLimitSiteBedrock(t *testing.T) {
	cap, _ := rlSetup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rlSiteHeaders(w)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"message":"x"}`))
	}))
	defer srv.Close()
	const id = "us.anthropic.claude-haiku-4-5-20251001-v1:0"
	p := &BedrockProvider{
		region: "us-east-1", modelID: id, authToken: "test-token", anthropicV: "bedrock-2023-05-31",
		httpClient: &http.Client{Timeout: 10 * time.Second, Transport: &rewriteTransport{target: srv.URL, original: "https://bedrock-runtime.us-east-1.amazonaws.com"}},
	}
	_, _ = p.Call(context.Background(), LLMRequest{Messages: rlReq().Messages, MaxTokens: 64})
	rlWant(t, cap, "bedrock", id, 503)
}

func TestRateLimitSiteDevinHTTPRefusal(t *testing.T) {
	cap, _ := rlSetup(t)
	_, p := newDevinFixture(t, func(w http.ResponseWriter, _ int) {
		rlSiteHeaders(w)
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`{"code":"resource_exhausted","message":"slow"}`))
	})
	_, _ = p.Stream(context.Background(), devinTestReq(), nil)
	// the request model is swe-2-flash; its uid swe-2-flash-medium maps back.
	rlWant(t, cap, "devin", "swe-2-flash", 429)
}

func TestRateLimitSiteDevinCleanEndFrameWithMetadata(t *testing.T) {
	cap, _ := rlSetup(t)
	_, p := newDevinFixture(t, func(w http.ResponseWriter, _ int) {
		frames := okFrames("pong")
		frames[len(frames)-1] = devinConnectFrame([]byte(`{"metadata":{"X-RateLimit-Reset":["30"],"x-ratelimit-limit":["100"]}}`), devinConnectFlagTrailer)
		writeFrames(w, frames...)
	})
	if _, err := p.Stream(context.Background(), devinTestReq(), nil); err != nil {
		t.Fatal(err)
	}
	rlHas(t, cap.all(), "provider=devin", "model=swe-2-flash", "status=200", "frame=end", "x_ratelimit_reset=30", "x_ratelimit_limit=100")
}

// The hook runs BEFORE devinTrailerError, which returns the refusal at once.
func TestRateLimitSiteDevinRefusalFrameIsLoggedAndStillClassified(t *testing.T) {
	cap, _ := rlSetup(t)
	_, p := newDevinFixture(t, func(w http.ResponseWriter, _ int) {
		writeFrames(w, devinConnectFrame([]byte(`{"error":{"code":"resource_exhausted","message":"You have run out of credits"},"metadata":{"retry-after":["90"],"Authorization":["Bearer secret-x"]}}`), devinConnectFlagTrailer))
	})
	_, err := p.Stream(context.Background(), devinTestReq(), nil)
	if !IsQuotaExhausted(err) {
		t.Fatalf("refusal is not quota: %v", err)
	}
	l := rlHas(t, cap.all(), "provider=devin", "status=200", "frame=end", "retry_after=90")
	if strings.Contains(strings.ToLower(l), "secret") || strings.Contains(strings.ToLower(l), "authorization") {
		t.Fatalf("leak in %q", l)
	}
}

// The caller reads the same bytes with the hook in place: the frame is parsed
// from the payload the stream already holds and nothing else is consumed.
func TestRateLimitDevinStreamIsIdenticalWithAndWithoutTheHook(t *testing.T) {
	run := func() (string, int) {
		_, p := newDevinFixture(t, func(w http.ResponseWriter, _ int) {
			frames := okFrames("hello there")
			frames[len(frames)-1] = devinConnectFrame([]byte(`{"metadata":{"x-ratelimit-reset":["30"]}}`), devinConnectFlagTrailer)
			writeFrames(w, frames...)
		})
		var texts []string
		resp, err := p.Stream(context.Background(), devinTestReq(), func(c StreamChunk) { texts = append(texts, c.Type+":"+c.Delta) })
		if err != nil {
			t.Fatal(err)
		}
		return resp.Text + "|" + strings.Join(texts, ","), resp.Usage.InputTokens
	}
	rlSetup(t)
	with, wi := run()
	rateLimitLogf = func(string, ...any) {}
	without, wo := run()
	if with != without || wi != wo {
		t.Fatalf("with %q/%d without %q/%d", with, wi, without, wo)
	}
	// and the hook alone, fed a payload, returns nothing and leaves it alone.
	md := map[string][]string{"x-ratelimit-reset": {"30"}}
	logRateLimitFrame("devin", "swe-2-flash", 200, md)
	if len(md) != 1 || md["x-ratelimit-reset"][0] != "30" {
		t.Fatalf("hook changed its input: %v", md)
	}
}

// --- values ---

func TestRateLimitValues(t *testing.T) {
	for _, tc := range []struct{ name, h, v, want string }{
		{"reset seconds", "X-RateLimit-Reset", "60", "x_ratelimit_reset=60"},
		{"reset millis", "X-RateLimit-Reset", "1765281600000", "x_ratelimit_reset=1765281600000"},
		{"reset rfc3339", "X-RateLimit-Reset", "2026-12-10T00:00:00Z", "x_ratelimit_reset=2026-12-10T00:00:00Z"},
		{"reset http date", "X-RateLimit-Reset", "Thu, 10 Dec 2026 00:00:00 GMT", "x_ratelimit_reset=2026-12-10T00:00:00Z"},
		{"retry after", "Retry-After", "30", "retry_after=30"},
		{"retry after date", "Retry-After", "Thu, 10 Dec 2026 00:00:00 GMT", "retry_after=2026-12-10T00:00:00Z"},
		{"duration", "X-RateLimit-Reset-Requests", "1s", "x_ratelimit_reset_requests=1s"},
		{"decimal", "X-RateLimit-Limit", "12.5", "x_ratelimit_limit=12.5"},
	} {
		l := rlOne(t, rlHeader(tc.h, tc.v))
		if !strings.Contains(" "+l+" ", " "+tc.want+" ") {
			t.Errorf("%s: %q lacks %q", tc.name, l, tc.want)
		}
		if strings.Contains(l, "  ") {
			t.Errorf("%s: double space in %q", tc.name, l)
		}
	}
}

func TestRateLimitValuesDropped(t *testing.T) {
	for _, v := range []string{"abc", strings.Repeat("9", 300), "12345678901234567", "Inf", "NaN", "0x1p3", "-5", "1e9", "+5", "1,5", "1s\nx=y", "Bearer sk-abcdefgh"} {
		l := rlOne(t, rlHeader("X-RateLimit-Reset", v))
		if strings.Contains(l, "x_ratelimit_reset") || strings.Contains(l, "sk-") || len(l) > 200 {
			t.Errorf("value %q not dropped: %q", v, l)
		}
	}
}

func TestRateLimit429CarriesRemaining(t *testing.T) {
	l := rlOne(t, rlHeader("X-RateLimit-Remaining", "0", "X-RateLimit-Limit", "50"))
	if !strings.Contains(l, "x_ratelimit_remaining=0") || !strings.Contains(l, "status=429") {
		t.Fatalf("line %q", l)
	}
}

func TestRateLimitRequestAndTokenScopesAreTwoFields(t *testing.T) {
	l := rlOne(t, rlHeader("x-ratelimit-reset-requests", "1s", "x-ratelimit-reset-tokens", "30s", "x-ratelimit-limit-tokens", "9000"))
	for _, w := range []string{"x_ratelimit_reset_requests=1s", "x_ratelimit_reset_tokens=30s", "x_ratelimit_limit_tokens=9000"} {
		if !strings.Contains(l, w) {
			t.Fatalf("%q lacks %q", l, w)
		}
	}
}

func TestRateLimitOnlyAllowListedHeadersAreRead(t *testing.T) {
	l := rlOne(t, rlHeader("Authorization", "Bearer sk-secret-abcdefgh", "Set-Cookie", "a=b", "X-RateLimit-Limit-Foo", "5", "X-Account-Id", "acct-1", "X-RateLimit-Limit", "7"))
	for _, bad := range []string{"secret", "Bearer", "a=b", "foo", "acct", "authorization"} {
		if strings.Contains(strings.ToLower(l), bad) {
			t.Fatalf("%q in %q", bad, l)
		}
	}
	if !strings.Contains(l, "x_ratelimit_limit=7") {
		t.Fatalf("allow-listed header missing: %q", l)
	}
}

func TestRateLimitFirstValueOfAMultiValuedHeaderOnly(t *testing.T) {
	h := http.Header{}
	h.Add("Retry-After", "5")
	h.Add("Retry-After", "99")
	l := rlOne(t, h)
	if !strings.Contains(l, "retry_after=5") || strings.Contains(l, "99") {
		t.Fatalf("line %q", l)
	}
}

func TestRateLimitTrailerDuplicateSpellingsLogOneDeterministicValue(t *testing.T) {
	for i := 0; i < 20; i++ {
		cap, _ := rlSetup(t)
		logRateLimitFrame("devin", "swe-2-flash", 200, map[string][]string{
			"retry-after": {"20"}, "Retry-After": {"10"}, "authorization": {"x"}, "x-account-id": {"a"},
		})
		l := cap.all()
		if len(l) != 1 || !strings.Contains(l[0], "retry_after=10") || strings.Contains(l[0], "retry_after=20") || strings.Contains(l[0], "account") {
			t.Fatalf("lines %q", l)
		}
	}
}

func TestRateLimitSyntheticQuotasLogOnlyNumbers(t *testing.T) {
	cap, _ := rlSetup(t)
	h := rlHeader("x-synthetic-quotas", `{"subscription":{"limit":500,"requests":3,"account":"acct-secret"},"planWeeklyLimit":{"nextRegenAt":"2026-10-23T05:56:13.000Z","percentRemaining":98.5,"owner":"me@example.test"}}`)
	logRateLimitHeaders("synthetic", syntheticTestModel, 200, h)
	l := rlHas(t, cap.all(), "provider=synthetic", "status=200")
	for _, bad := range []string{"secret", "example", "owner", "account"} {
		if strings.Contains(l, bad) {
			t.Fatalf("%q in %q", bad, l)
		}
	}
	for _, w := range []string{"98.5", "500", "2026-10-23T05:56:13.000Z"} {
		if !strings.Contains(l, w) {
			t.Fatalf("%q lacks %q", l, w)
		}
	}
	cap2, _ := rlSetup(t)
	h.Set("x-synthetic-quotas", `{"subscription":{"limit":5,"requests":3},"planWeeklyLimit":{"nextRegenAt":"sk-token-abcdefgh","percentRemaining":1}}`)
	logRateLimitHeaders("synthetic", syntheticTestModel, 200, h)
	if l := cap2.all(); len(l) != 1 || strings.Contains(l[0], "sk-token") {
		t.Fatalf("token-shaped regen logged: %q", l)
	}
}

func TestSyntheticQuotaSummaryDropsAnInvalidRegenAndKeepsAValidOneVerbatim(t *testing.T) {
	h := rlHeader("x-synthetic-quotas", `{"subscription":{"limit":5,"requests":3},"planWeeklyLimit":{"nextRegenAt":"sk-token-abcdefgh","percentRemaining":1}}`)
	if got := syntheticQuotaSummary(h); got == "" || strings.Contains(got, "sk-token") {
		t.Fatalf("summary %q", got)
	}
	h.Set("x-synthetic-quotas", `{"subscription":{"limit":5,"requests":3},"planWeeklyLimit":{"nextRegenAt":"2026-10-23T05:56:13.000Z","percentRemaining":1}}`)
	if got := syntheticQuotaSummary(h); !strings.Contains(got, "weekly_next_regen=2026-10-23T05:56:13.000Z") {
		t.Fatalf("summary %q", got)
	}
}

// --- change key and volume ---

func TestRateLimitTransitionAndSteadyFloors(t *testing.T) {
	cap, clock := rlSetup(t)
	call := func(status int, h http.Header) {
		logRateLimitHeaders("openrouter", rlModel, status, h)
	}
	n := func() int { return len(cap.all()) }
	call(200, nil)
	if n() != 1 {
		t.Fatalf("2xx new key: %d", n())
	}
	*clock = clock.Add(10 * time.Second)
	call(429, nil)
	if n() != 2 {
		t.Fatalf("429 new key: %d", n())
	}
	*clock = clock.Add(10 * time.Second)
	call(200, nil)
	if n() != 3 {
		t.Fatalf("transition 429->2xx: %d", n())
	}
	*clock = clock.Add(10 * time.Second)
	call(429, nil)
	if n() != 3 {
		t.Fatalf("a fourth transition in the same minute wrote: %d", n())
	}
	*clock = clock.Add(61 * time.Second)
	call(200, nil)
	if n() != 4 {
		t.Fatalf("a transition after the minute did not write: %d", n())
	}
}

func TestRateLimitSameTupleTwiceInAMinuteWritesOnce(t *testing.T) {
	cap, clock := rlSetup(t)
	logRateLimitHeaders("openrouter", rlModel, 429, rlHeader("X-RateLimit-Reset", "30"))
	*clock = clock.Add(5 * time.Second)
	logRateLimitHeaders("openrouter", rlModel, 429, rlHeader("X-RateLimit-Reset", "30"))
	if len(cap.all()) != 1 {
		t.Fatalf("lines %q", cap.all())
	}
	// a changed tuple inside the steady floor waits; after it, it writes.
	*clock = clock.Add(5 * time.Second)
	logRateLimitHeaders("openrouter", rlModel, 429, rlHeader("X-RateLimit-Reset", "25"))
	if len(cap.all()) != 1 {
		t.Fatalf("changed tuple wrote inside the floor: %q", cap.all())
	}
	*clock = clock.Add(61 * time.Second)
	logRateLimitHeaders("openrouter", rlModel, 429, rlHeader("X-RateLimit-Reset", "20"))
	if len(cap.all()) != 2 {
		t.Fatalf("changed tuple after the floor: %q", cap.all())
	}
}

func TestRateLimit402Then429WithTheSameEmptyTupleWritesBoth(t *testing.T) {
	cap, clock := rlSetup(t)
	logRateLimitHeaders("openrouter", rlModel, 402, nil)
	*clock = clock.Add(time.Second)
	logRateLimitHeaders("openrouter", rlModel, 429, nil)
	if len(cap.all()) != 2 {
		t.Fatalf("lines %q", cap.all())
	}
}

func TestRateLimit5xxThen2xxWrites(t *testing.T) {
	cap, clock := rlSetup(t)
	logRateLimitHeaders("openrouter", rlModel, 503, nil)
	*clock = clock.Add(time.Second)
	logRateLimitHeaders("openrouter", rlModel, 200, nil)
	if len(cap.all()) != 2 {
		t.Fatalf("lines %q", cap.all())
	}
}

func TestRateLimitAlternatingForTenMinutesWritesAtMostTwoLinesPerKeyPerMinute(t *testing.T) {
	cap, clock := rlSetup(t)
	for i := 0; i < 600; i++ {
		status := 200
		if i%2 == 1 {
			status = 429
		}
		logRateLimitHeaders("openrouter", rlModel, status, nil)
		*clock = clock.Add(time.Second)
	}
	// two new keys, then at most one transition line a minute.
	if got := len(cap.all()); got > 2+10+1 {
		t.Fatalf("%d lines in ten minutes", got)
	}
}

func TestRateLimitTwoModelsWithTheSameTupleWriteSeparately(t *testing.T) {
	cap, _ := rlSetup(t)
	logRateLimitHeaders("openrouter", rlModel, 429, rlHeader("X-RateLimit-Reset", "30"))
	logRateLimitHeaders("river", riverTestModel, 429, rlHeader("X-RateLimit-Reset", "30"))
	if len(cap.all()) != 2 {
		t.Fatalf("lines %q", cap.all())
	}
}

func TestRateLimitEndFrameRefusalThenPlain200WritesThe200(t *testing.T) {
	cap, _ := rlSetup(t)
	logRateLimitFrame("devin", "swe-2-flash-medium", 200, map[string][]string{"retry-after": {"30"}})
	logRateLimitHeaders("devin", "swe-2-flash-medium", 200, nil)
	l := cap.all()
	if len(l) != 2 || !strings.Contains(l[0], "frame=end") || strings.Contains(l[1], "frame=end") {
		t.Fatalf("lines %q", l)
	}
}

// --- the model is a catalogued id, keyed by provider ---

func TestRateLimitUncataloguedAndPaddedModelsWriteNothingAndAddNoKey(t *testing.T) {
	cap, _ := rlSetup(t)
	logRateLimitHeaders("openrouter", rlModel, 429, nil)
	base := rateLimitState.size()
	for _, m := range []string{"made-up-model", " " + rlModel, rlModel + " ", rlModel + "\nforged=1", ""} {
		logRateLimitHeaders("openrouter", m, 429, rlHeader("X-RateLimit-Reset", "30"))
	}
	// a catalogued id under the wrong provider is also not in the set.
	logRateLimitHeaders("river", rlModel, 429, nil)
	logRateLimitHeaders("not-a-provider", rlModel, 429, nil)
	if len(cap.all()) != 1 || rateLimitState.size() != base {
		t.Fatalf("lines %q size %d want %d", cap.all(), rateLimitState.size(), base)
	}
	for i := 0; i < 10000; i++ {
		logRateLimitHeaders("openrouter", fmt.Sprintf("guest-%d", i), 429, nil)
	}
	if rateLimitState.size() != base || len(cap.all()) != 1 {
		t.Fatalf("map grew to %d (want %d) lines %d", rateLimitState.size(), base, len(cap.all()))
	}
}

func TestRateLimitDevinEffortUIDMapsToTheLongestCataloguePrefix(t *testing.T) {
	for _, tc := range []struct{ uid, want string }{
		{"swe-2-flash-medium", "swe-2-flash"},
		{"swe-2-flash", "swe-2-flash"},
		{"swe-2-high", "swe-2"},
		{"swe-2", "swe-2"},
		{"swe-2x", ""},
	} {
		cap, _ := rlSetup(t)
		logRateLimitHeaders("devin", tc.uid, 429, nil)
		l := cap.all()
		if tc.want == "" {
			if len(l) != 0 {
				t.Errorf("%s logged %q", tc.uid, l)
			}
			continue
		}
		if len(l) != 1 || !strings.Contains(l[0], " model="+tc.want+" ") {
			t.Errorf("%s: lines %q want model %s", tc.uid, l, tc.want)
		}
	}
}

// --- the hook cannot fail, block or slow a call ---

func TestRateLimitHugeHeaderSetAndValuesReturnWithoutLoggingThem(t *testing.T) {
	cap, _ := rlSetup(t)
	h := http.Header{}
	for i := 0; i < 5000; i++ {
		h.Set(fmt.Sprintf("X-Junk-%d", i), strings.Repeat("z", 4096))
	}
	h.Set("X-RateLimit-Reset", strings.Repeat("9", 1<<20))
	h.Set("Retry-After", strings.Repeat("1", 1<<20)+"s")
	h.Set("X-RateLimit-Limit", "10")
	logRateLimitHeaders("openrouter", rlModel, 429, h)
	l := cap.all()
	if len(l) != 1 || len(l[0]) > 300 || strings.Contains(l[0], "zzz") || strings.Contains(l[0], "9999") {
		t.Fatalf("lines %q", l)
	}
	if !strings.Contains(l[0], "x_ratelimit_limit=10") {
		t.Fatalf("line %q", l[0])
	}
}

func TestRateLimitPanickingFormatterFailsNothingAndLeavesNoLockHeld(t *testing.T) {
	cap, _ := rlSetup(t)
	rateLimitLogf = func(string, ...any) { panic("formatter") }
	logRateLimitHeaders("openrouter", rlModel, 429, nil) // must not panic
	rateLimitLogf = cap.add
	done := make(chan struct{})
	go func() {
		logRateLimitHeaders("openrouter", rlModel, 503, nil)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the dedupe lock is still held after a panic")
	}
	if len(cap.all()) != 1 {
		t.Fatalf("lines %q", cap.all())
	}
}

// The line is written after the dedupe lock is released: a logger that blocks
// on the lock's owner cannot deadlock the hook.
func TestRateLimitLoggerRunsWithoutTheDedupeLock(t *testing.T) {
	cap, _ := rlSetup(t)
	rateLimitLogf = func(f string, a ...any) {
		// re-enter the hook from the logger: deadlocks if the lock is held.
		if !strings.Contains(f, "inner") {
			logRateLimitHeaders("river", riverTestModel, 200, nil)
		}
		cap.add(f, a...)
	}
	done := make(chan struct{})
	go func() { logRateLimitHeaders("openrouter", rlModel, 429, nil); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the logger ran under the dedupe lock")
	}
}

func TestRateLimitConcurrentCallsUnderRace(t *testing.T) {
	cap, _ := rlSetup(t)
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				logRateLimitHeaders("openrouter", rlModel, 200+(i%3)*100+g%2, rlHeader("X-RateLimit-Reset", fmt.Sprint(i)))
				logRateLimitFrame("devin", "swe-2-flash-medium", 200, map[string][]string{"retry-after": {"5"}})
			}
		}(g)
	}
	wg.Wait()
	if len(cap.all()) == 0 {
		t.Fatal("nothing logged")
	}
}
