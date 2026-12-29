package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

func readAttempts(t *testing.T, j *attemptJournal) []AttemptReceipt {
	t.Helper()
	if err := j.close(t.Context()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(j.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "PRIVATE") || strings.Contains(string(data), "Insufficient credits") {
		t.Fatal("content in journal")
	}
	var rows []AttemptReceipt
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var r AttemptReceipt
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		if r.CallID == "" || r.Sequence != uint64(len(rows)+1) || r.WriterID == "" {
			t.Fatalf("identity %+v", r)
		}
		rows = append(rows, r)
	}
	return rows
}

func TestAttemptJev(t *testing.T) {
	now := time.Now()
	stub := &payStub{status: 200, body: `{"model":"jev-build","answer":"PRIVATE","usage":{"input_tokens":12,"output_tokens":0,"input_tokens_details":{"cached_tokens":3},"cost":0.000019992}}`}
	tr, req := payTransport(t, stub, &now)
	tr.attempts = newAttemptJournal(tr.receipts.path)
	ctx := withHostDesk(withJevSite(context.Background(), httptest.NewRequest("POST", "/", nil)))
	b, err := tr.Decide(ctx, "host:front-importance", req)
	if err != nil || string(b) != stub.body {
		t.Fatal(err)
	}
	stub.status, stub.body = 402, outOfCredit
	for range 2 {
		if _, err := tr.Decide(ctx, "host:front-importance", req); err == nil {
			t.Fatal("expected failure")
		}
	}
	rows := readAttempts(t, tr.attempts)
	if len(rows) != 6 || stub.calls != 2 {
		t.Fatalf("rows=%d hits=%d", len(rows), stub.calls)
	}
	for i := 0; i < 6; i += 2 {
		if rows[i].Status != "admitted" || rows[i].CallID != rows[i+1].CallID {
			t.Fatal(rows)
		}
	}
	a, bad, held := rows[1], rows[3], rows[5]
	if !a.Dispatched || a.Desk != "host" || a.ServedModel != "sha256:"+sha256Digest([]byte("jev-build")) || a.SelectedModel != jevModel || *a.InputTokens != 12 || *a.OutputTokens != 0 || *a.CachedInputTokens != 3 || a.CostUSD.String() != "0.000019992" {
		t.Fatal(a)
	}
	if !bad.Dispatched || bad.HTTPStatus != 402 || bad.InputTokens != nil || bad.CostUSD != "" || held.Dispatched || held.ErrorClass != "held" {
		t.Fatal(bad, held)
	}
	t.Logf("hits=%d dispatched=2 local=1", stub.calls)
}

func TestAttemptStreamAndAttribution(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + `{"model":"served","choices":[{"index":0,"delta":{"content":"PRIVATE"},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":3,"prompt_tokens_details":{"cached_tokens":0}}}` + "\n\ndata: [DONE]\n\n"))
	}))
	defer up.Close()
	p, err := provider.NewRiverProvider(provider.RiverConfig{APIKey: "PRIVATE", ModelID: riverStreamModel, BaseURL: up.URL})
	if err != nil {
		t.Fatal(err)
	}
	mp := provider.NewMultiProvider()
	mp.Register("river", p)
	reg := NewIdentityRegistry(time.Hour)
	h := NewMultiHandlerWithRateLimit(reg, mp, nil)
	h.SetInferenceJournal(&JevTransport{receipts: newJevReceiptWriter(filepath.Join(t.TempDir(), "legacy"))})
	cred, _ := reg.IssueCredential("computer")
	req := httptest.NewRequest("POST", "/provider/v1/inference", strings.NewReader(`{"provider":"river","model":"`+riverStreamModel+`","stream":true,"messages":[{"role":"user","content":[{"type":"text","text":"PRIVATE"}]}]}`))
	req.Header.Set("Authorization", "Bearer "+cred.RawToken)
	req.Header.Set("X-Choir-Run", "run-9")
	req.Header.Set("X-Choir-Desk", "texture")
	w := httptest.NewRecorder()
	h.HandleInference(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "[DONE]") {
		t.Fatal(w)
	}
	rows := readAttempts(t, h.attempts)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	a := rows[1]
	if a.ServedModel != "sha256:"+sha256Digest([]byte("served")) || a.SelectedModel != riverStreamModel || a.HTTPStatus != 200 || *a.InputTokens != 8 || *a.CachedInputTokens != 0 || a.CacheWrite1hTokens != nil {
		t.Fatal(a)
	}
	refs := []GuestAttribution{{ComputerID: "other", Run: "run-9", Desk: "texture", Incident: "wrong"}, {ComputerID: "computer", Run: "run-9", Desk: "texture", Incident: "i"}}
	if got, ok := IndexGuestRuns(refs).MatchRun(a); !ok || got.Incident != "i" {
		t.Fatal(got)
	}
	refs = append(refs, GuestAttribution{ComputerID: "computer", Run: "run-9", Desk: "texture", Incident: "conflict"})
	if _, ok := IndexGuestRuns(refs).MatchRun(a); ok {
		t.Fatal("ambiguous attribution")
	}
}

func TestAttemptRetry(t *testing.T) {
	j := newAttemptJournal(filepath.Join(t.TempDir(), "legacy"))
	c := j.start("inference", "c", "d", "r", "", "p", "alias")
	c.dispatch("selected")(401)
	c.dispatch("selected")(200)
	c.finish(&provider.LLMResponse{Model: "selected", Usage: provider.Usage{InputTokens: 12, CacheWrite1hTokens: 4}}, nil)
	rows := readAttempts(t, j)
	if len(rows) != 3 || rows[1].Status != "failed" || rows[1].Final || rows[1].Attempt != 1 || rows[1].HTTPStatus != 401 || rows[2].Attempt != 2 || !rows[2].Final || rows[1].CallID != rows[2].CallID || rows[2].ServedModel != "" || *rows[2].CacheWrite1hTokens != 4 || rows[2].OutputTokens != nil {
		t.Fatal(rows)
	}
}

func TestAttemptJevFailures(t *testing.T) {
	for _, status := range []int{429, 500, 200} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			now := time.Now()
			stub := &payStub{status: status, body: "PRIVATE"}
			tr, req := payTransport(t, stub, &now)
			tr.attempts = newAttemptJournal(tr.receipts.path)
			if _, err := tr.Decide(context.Background(), "c", req); err == nil {
				t.Fatal("expected failure")
			}
			r := readAttempts(t, tr.attempts)[1]
			if r.Status != "failed" || r.HTTPStatus != status || r.UsageSource != "unknown" || r.UpstreamMS == nil || r.QueuedMS == nil || r.ErrorClass == "" {
				t.Fatal(r)
			}
		})
	}
}

func TestAttemptJournalFailureDoesNotReplay(t *testing.T) {
	now := time.Now()
	stub := &payStub{status: 200, body: `{"ok":true}`}
	tr, req := payTransport(t, stub, &now)
	tr.attempts = startJournal(tr.receipts.path, 8, func(path string, data []byte, limit int64) error {
		if strings.HasSuffix(path, ".writers") {
			return appendBounded(path, data, limit)
		}
		return os.ErrPermission
	})
	for range 2 {
		if _, err := tr.Decide(context.Background(), "c", req); err != nil {
			t.Fatal(err)
		}
	}
	if tr.attempts.close(t.Context()) == nil || stub.calls != 2 || tr.attempts.snapshot().Lost != 4 {
		t.Fatal(stub.calls, tr.attempts.snapshot())
	}
}

func TestAttemptLimiter(t *testing.T) {
	now := time.Now()
	stub := &payStub{}
	tr, req := payTransport(t, stub, &now)
	tr.attempts = newAttemptJournal(tr.receipts.path)
	tr.limiter = testLimiter(4, 2, 1)
	if _, err := tr.Decide(context.Background(), "c", req); err == nil {
		t.Fatal("expected refusal")
	}
	r := readAttempts(t, tr.attempts)[1]
	if r.Dispatched || r.ErrorClass != "limited" || r.QueuedMS == nil || stub.calls != 0 {
		t.Fatal(r)
	}
}

func TestAttemptUnsplitWrite(t *testing.T) {
	j := newAttemptJournal(filepath.Join(t.TempDir(), "legacy"))
	c := j.start("inference", "c", "d", "r", "", "p", "alias")
	c.dispatch("selected")(200)
	c.finish(&provider.LLMResponse{CacheReadUnknown: true, UnsplitWriteTokens: 4, Usage: provider.Usage{InputTokens: 12, CacheReported: true, CacheWrite1hTokens: 4}}, nil)
	r := readAttempts(t, j)[1]
	if r.CacheWrite1hTokens != nil || r.CachedInputTokens != nil || *r.UnsplitWriteTokens != 4 {
		t.Fatal(r)
	}
}

func TestAttemptConcurrent(t *testing.T) {
	j := newAttemptJournal(filepath.Join(t.TempDir(), "legacy"))
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			c := j.start("inference", "c", "d", "r", "", "p", "alias")
			c.dispatch("selected")(0)
			c.finish(nil, context.DeadlineExceeded)
		})
	}
	wg.Wait()
	rows := readAttempts(t, j)
	seen := map[string]bool{}
	for _, r := range rows {
		if r.Final {
			if !seen[r.CallID] || r.ErrorClass != "timeout" || r.Status != "failed" || r.InputTokens != nil {
				t.Fatal(r)
			}
			delete(seen, r.CallID)
		} else {
			seen[r.CallID] = true
		}
	}
	if len(rows) != 32 || len(seen) != 0 {
		t.Fatal(rows)
	}
}

func TestAttemptRelay(t *testing.T) {
	rh := newRelayHarness(t)
	rh.h.attempts = newAttemptJournal(filepath.Join(t.TempDir(), "legacy"))
	send := func() int {
		return rh.do("POST", "/provider/anthropic/v1/messages", relayMessageBody(relayTestModel), peerA, nil).Code
	}
	if send() != 200 {
		t.Fatal("json")
	}
	rh.setUpstream(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + `{"type":"message_start","message":{"model":"claude-sonnet-5-6","usage":{"input_tokens":5,"cache_creation_input_tokens":2}}}` + "\n\ndata: " + `{"type":"message_delta","usage":{"output_tokens":8}}` + "\n\n"))
	})
	if send() != 200 {
		t.Fatal("stream")
	}
	rh.setUpstream(func(w http.ResponseWriter, _ *http.Request, _ []byte) { w.WriteHeader(429) })
	if send() != 429 {
		t.Fatal("refusal")
	}
	if got := rh.relay.spentToday(relayTestIdentity); got != 33 {
		t.Fatalf("billing changed: %d", got)
	}
	if u := rh.relay.usageSnapshot(); len(rh.requests()) != 3 || u.Requests != 2 || u.InputTokens != 16 || u.OutputTokens != 15 || u.CachedInputTokens != 3 || u.CacheCreationTokens != 2 {
		t.Fatal(u)
	}
	rows := readAttempts(t, rh.h.attempts)
	if len(rows) != 6 {
		t.Fatal(rows)
	}
	for _, i := range []int{1, 3, 5} {
		a := rows[i]
		if !a.Dispatched || !a.Final || a.Stage != "anthropic_relay" || a.ComputerID != relayTestIdentity || a.SelectedModel != relayTestModel {
			t.Fatal(a)
		}
	}
	a, b, c := rows[1], rows[3], rows[5]
	if a.ServedModel != relayTestModel || *a.InputTokens != 14 || *a.CachedInputTokens != 3 || *b.InputTokens != 7 || *b.UnsplitWriteTokens != 2 || *b.OutputTokens != 8 || c.HTTPStatus != 429 || c.Status != "failed" || c.InputTokens != nil {
		t.Fatal(rows)
	}
}

func TestAttemptPrivateFields(t *testing.T) {
	j := newAttemptJournal(filepath.Join(t.TempDir(), "legacy"))
	c := j.start("inference", "c", "sk-PRIVATE", "PRIVATE", "sk-PRIVATE", "bedrock", "sk-PRIVATE")
	c.dispatch("arn:aws:bedrock:PRIVATE")(401)
	c.row.ErrorClass = "http"
	c.row.UpstreamMS = new(int64(99999))
	c.dispatch("sk-PRIVATE")
	c.finish(nil, errors.New("PRIVATE"))
	r := readAttempts(t, j)[2]
	if r.HTTPStatus != 0 || r.ErrorClass != "transport" || *r.UpstreamMS == 99999 {
		t.Fatal(r)
	}
}

func TestAttemptErrorMetadata(t *testing.T) {
	now := time.Now()
	stub := &payStub{status: 500, body: `{"model":"PRIVATE","usage":{"input_tokens":1,"cost":3}}`}
	tr, req := payTransport(t, stub, &now)
	tr.attempts = newAttemptJournal(tr.receipts.path)
	_, _ = tr.Decide(context.Background(), "c", req)
	tr.apiKey = ""
	_, _ = tr.Decide(context.Background(), "c", req)
	rows := readAttempts(t, tr.attempts)
	if rows[1].ServedModel != "" || rows[1].UsageSource != "unknown" || rows[1].CostUSD != "" || rows[3].SelectedModel != "" {
		t.Fatal(rows)
	}
}

func BenchmarkAttemptJournal(b *testing.B) {
	legacy := filepath.Join(b.TempDir(), "legacy")
	j := newAttemptJournal(legacy)
	pairs := 0
	defer func() {
		if err := j.close(context.Background()); err != nil {
			b.Fatal(err)
		}
	}()
	for b.Loop() {
		// Drain between bursts outside the timed section, so a long run
		// measures accepted offers rather than the overflow fast path.
		if pairs == journalQueueRows/4 {
			b.StopTimer()
			if err := j.close(context.Background()); err != nil {
				b.Fatal(err)
			}
			j = newAttemptJournal(legacy)
			pairs = 0
			b.StartTimer()
		}
		pairs++
		c := j.start("inference", "c", "texture", "r", "", "river", riverStreamModel)
		c.dispatch(riverStreamModel)(200)
		c.finish(nil, nil)
	}
}

func TestAttemptLocalClasses(t *testing.T) {
	j := newAttemptJournal(filepath.Join(t.TempDir(), "legacy"))
	for _, err := range []error{newBreakerOpenError("p", "m", false), &provider.QuotaExhaustedError{CircuitOpen: true}} {
		j.start("inference", "c", "texture", "r", "", "river", riverStreamModel).finish(nil, err)
	}
	rows := readAttempts(t, j)
	if rows[1].ErrorClass != "circuit_open" || rows[3].ErrorClass != "quota" {
		t.Fatal(rows)
	}
}

func TestAttemptRelayErrorEvent(t *testing.T) {
	rh := newRelayHarness(t)
	rh.h.attempts = newAttemptJournal(filepath.Join(t.TempDir(), "legacy"))
	rh.setUpstream(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + `{"type":"error","error":{"message":"PRIVATE"}}` + "\n\n"))
	})
	w := rh.do("POST", "/provider/anthropic/v1/messages", relayMessageBody(relayTestModel), peerA, nil)
	r := readAttempts(t, rh.h.attempts)[1]
	if w.Code != 200 || r.HTTPStatus != 200 || r.Status != "failed" || r.ErrorClass != "response" || r.InputTokens != nil {
		t.Fatal(r)
	}
}

func TestAttemptBuiltInVocabulary(t *testing.T) {
	for _, name := range deskmanifest.Names() {
		d, ok := deskmanifest.Lookup(name)
		if ok && (d.Kind == deskmanifest.KindSystem || d.Kind == deskmanifest.KindRole) && identifier(name) != name {
			t.Errorf("missing built-in desk %q", name)
		}
	}
	for _, name := range []string{"app:private", "untrusted-label"} {
		if identifier(name) != "sha256:"+sha256Digest([]byte(name)) {
			t.Fatal("private label appeared in clear")
		}
	}
}
