package platform

// Failure-list tests for GAP-N0-4 (durable per-call embedding usage, retry, and failure ledger):
//   E2 full call-site coverage (worker captures/stories, query search, published ask, image corpus)
//   E3 failed batch (attempt=1) + per-item fallback retries (attempt=2, shared batch_id), 429/503/timeout/cancelled/transport classification
//   E4 zero raw input/query/error text stored; ledger write failure never breaks embedding and increments write-error counter
//   E5 host-internal HTTP route authorization, filtering, pagination, NDJSON export, and account purge cleanup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/server"
)

type usageReportingFake struct {
	inner       *embedder.Fake
	tokensPerIn int64
	servedModel string
	failMatch   string
	failErr     error
	calls       int
}

func (u *usageReportingFake) Health(ctx context.Context) error { return u.inner.Health(ctx) }

func (u *usageReportingFake) Embed(ctx context.Context, inputs []string) ([][]float32, error) {
	vecs, _, err := u.EmbedWithUsage(ctx, inputs)
	return vecs, err
}

func (u *usageReportingFake) EmbedWithUsage(ctx context.Context, inputs []string) ([][]float32, embedder.CallUsage, error) {
	u.calls++
	if u.failErr != nil {
		for _, in := range inputs {
			if u.failMatch == "" || strings.Contains(in, u.failMatch) {
				return nil, embedder.CallUsage{}, u.failErr
			}
		}
	}
	vecs, err := u.inner.Embed(ctx, inputs)
	if err != nil {
		return nil, embedder.CallUsage{}, err
	}
	if u.tokensPerIn > 0 {
		toks := int64(len(inputs)) * u.tokensPerIn
		return vecs, embedder.CallUsage{
			PromptTokens: toks,
			TotalTokens:  toks,
			Reported:     true,
			ServedModel:  u.servedModel,
		}, nil
	}
	return vecs, embedder.CallUsage{}, nil
}

func TestEmbeddingUsageRecordsWorkerRetriesRefusalsAndReportedTokens(t *testing.T) { // E2 E3 E4
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	setTestClock(f.store, t0)

	// Two captures in one batch: one valid, one refused as too large.
	f.capture(t, readyOwner, readyComputer, "ok-cap", "Harbor opens", "harbor opens new terminal for grain exports", t0, false)
	f.capture(t, readyOwner, readyComputer, "ref-cap", "Huge cap", "REFUSE_SENTINEL_PRIVATE_PROMPT_LEAK_CHECK oversized body", t0, false)

	ue := &usageReportingFake{
		inner:       f.emb,
		tokensPerIn: 120,
		servedModel: "embeddinggemma-2-Q8_0.gguf",
		failMatch:   "REFUSE_SENTINEL_PRIVATE_PROMPT_LEAK_CHECK",
		failErr:     &embedder.InputRefusedError{Code: 500, Reason: "input (3000 tokens) is too large to process: REFUSE_SENTINEL_PRIVATE_PROMPT_LEAK_CHECK"},
	}
	f.store.SetEmbedder(ue)

	f.pass(t)

	// Expected calls: 1 failed batch (attempt=1, item_count=2, refused) + 2 single-item retries (attempt=2, item_count=1: one succeeded, one refused).
	page, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Limit: 50})
	if err != nil {
		t.Fatalf("ListEmbeddingUsage: %v", err)
	}
	if len(page.Records) != ue.calls || len(page.Records) != 3 {
		t.Fatalf("recorded calls = %d (actual embed calls = %d), want 3: %+v", len(page.Records), ue.calls, page.Records)
	}

	var batchAttempt1 *EmbeddingUsageRecord
	var retrySucceeded, retryRefused int
	batchIDs := map[string]bool{}
	for i := range page.Records {
		r := page.Records[i]
		if r.Stage != EmbeddingStage || r.ModelHash != embedder.ModelHash || r.Shape != "capture" {
			t.Fatalf("unexpected metadata on record %+v", r)
		}
		if r.InputBytes <= 0 || r.InputRunes <= 0 || r.LatencyMS < 0 {
			t.Fatalf("unexpected sizing/latency on record %+v", r)
		}
		batchIDs[r.BatchID] = true
		switch {
		case r.Attempt == 1:
			cp := r
			batchAttempt1 = &cp
		case r.Attempt == 2 && r.Status == EmbedStatusSucceeded:
			retrySucceeded++
			if r.TokenCountStatus != TokenCountReported || r.PromptTokens == nil || *r.PromptTokens != 120 || r.ServedModel != "embeddinggemma-2-Q8_0.gguf" {
				t.Fatalf("succeeded retry missing reported tokens: %+v", r)
			}
		case r.Attempt == 2 && r.Status == EmbedStatusRefused:
			retryRefused++
			if r.ErrorClass != "input_too_large" || r.HTTPStatus != 500 || r.TokenCountStatus != TokenCountMissing || r.PromptTokens != nil {
				t.Fatalf("refused retry wrong error/tokens: %+v", r)
			}
		default:
			t.Fatalf("unexpected record: %+v", r)
		}
	}
	if batchAttempt1 == nil || batchAttempt1.ItemCount != 2 || batchAttempt1.Status != EmbedStatusRefused || batchAttempt1.ErrorClass != "input_too_large" || batchAttempt1.TokenCountStatus != TokenCountMissing {
		t.Fatalf("batch attempt 1 wrong: %+v", batchAttempt1)
	}
	if retrySucceeded != 1 || retryRefused != 1 || len(batchIDs) != 1 {
		t.Fatalf("retry counts=(%d, %d) batchIDs=%v, want (1, 1) with 1 shared batch_id", retrySucceeded, retryRefused, batchIDs)
	}

	// E4: Zero raw input or error text persisted anywhere in embedding_usage_records.
	var dump string
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COALESCE(string_agg(
		record_id || '|' || batch_id || '|' || stage || '|' || shape || '|' || caller || '|' || embedder_unit || '|' || provider || '|' || model_hash || '|' || served_model || '|' || status || '|' || error_class || '|' || owner_id || '|' || computer_id, E'\n'), '')
		FROM embedding_usage_records`).Scan(&dump); err != nil {
		t.Fatalf("dump embedding_usage_records: %v", err)
	}
	for _, forbidden := range []string{"REFUSE_SENTINEL_PRIVATE_PROMPT_LEAK_CHECK", "harbor opens new terminal", "Harbor opens"} {
		if strings.Contains(dump, forbidden) {
			t.Fatalf("embedding_usage_records leaked raw text %q", forbidden)
		}
	}
}

func TestEmbeddingUsageCoversQueryErrorsTimeoutsCancellationsAndWriteFailureResilience(t *testing.T) { // E2 E3 E4
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	setTestClock(f.store, t0)
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatalf("ensureVectorTables: %v", err)
	}

	// Query embedder separate from bulk embedder -> embedder_unit = "query", token_count_status = "missing" (plain Fake does not report usage).
	qEmb := &embedder.Fake{}
	f.store.SetQueryEmbedder(qEmb)
	if _, err := f.store.SearchVectors(ctx, VectorSearchRequest{
		Query: "PRIVATE_QUERY_TEXT_NEVER_STORE", Owner: readyOwner, Computer: readyComputer, StoryLimit: 5, CaptureLimit: 5,
	}); err != nil {
		t.Fatalf("SearchVectors: %v", err)
	}

	// Classify HTTP 429, HTTP 503, timeout, cancelled, and transport failures via embedWithUsage.
	errCases := []struct {
		name       string
		ctxFn      func() (context.Context, context.CancelFunc)
		err        error
		wantStatus string
		wantClass  string
		wantHTTP   int
	}{
		{
			name:       "rate_limited_429",
			ctxFn:      func() (context.Context, context.CancelFunc) { return context.Background(), func() {} },
			err:        &embedder.StatusError{Code: 429, Body: "too many requests"},
			wantStatus: EmbedStatusRateLimited, wantClass: "http_429", wantHTTP: 429,
		},
		{
			name:       "server_503",
			ctxFn:      func() (context.Context, context.CancelFunc) { return context.Background(), func() {} },
			err:        &embedder.StatusError{Code: 503, Body: "loading model"},
			wantStatus: EmbedStatusFailed, wantClass: "http_503", wantHTTP: 503,
		},
		{
			name: "deadline_exceeded",
			ctxFn: func() (context.Context, context.CancelFunc) {
				c, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
				return c, cancel
			},
			err:        context.DeadlineExceeded,
			wantStatus: EmbedStatusTimedOut, wantClass: "timeout", wantHTTP: 0,
		},
		{
			name: "cancelled",
			ctxFn: func() (context.Context, context.CancelFunc) {
				c, cancel := context.WithCancel(context.Background())
				cancel()
				return c, cancel
			},
			err:        context.Canceled,
			wantStatus: EmbedStatusCancelled, wantClass: "cancelled", wantHTTP: 0,
		},
		{
			name:       "transport",
			ctxFn:      func() (context.Context, context.CancelFunc) { return context.Background(), func() {} },
			err:        errors.New("dial tcp 127.0.0.1:8090: connection refused"),
			wantStatus: EmbedStatusFailed, wantClass: "transport", wantHTTP: 0,
		},
	}
	for _, tc := range errCases {
		callCtx, cancel := tc.ctxFn()
		stub := &usageReportingFake{inner: f.emb, failErr: tc.err}
		_, gotErr := f.store.embedWithUsage(callCtx, stub, embedCallOpts{
			Shape: tc.name, Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
		}, []string{"sample input"})
		cancel()
		if gotErr == nil {
			t.Fatalf("%s: expected error", tc.name)
		}
	}

	page, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Limit: 50})
	if err != nil {
		t.Fatalf("ListEmbeddingUsage: %v", err)
	}
	byShape := map[string]EmbeddingUsageRecord{}
	for _, r := range page.Records {
		byShape[r.Shape] = r
	}
	qRec, ok := byShape["query"]
	if !ok || qRec.EmbedderUnit != EmbedderUnitQuery || qRec.Caller != "vector_search" || qRec.TokenCountStatus != TokenCountMissing || qRec.PromptTokens != nil {
		t.Fatalf("query record wrong: %+v (found=%v)", qRec, ok)
	}
	for _, tc := range errCases {
		r, ok := byShape[tc.name]
		if !ok {
			t.Fatalf("%s: missing durable usage record (even on cancelled/timed_out ctx!)", tc.name)
		}
		if r.Status != tc.wantStatus || r.ErrorClass != tc.wantClass || r.HTTPStatus != tc.wantHTTP || r.TokenCountStatus != TokenCountMissing {
			t.Fatalf("%s: got status=%q class=%q http=%d tok=%q, want (%q, %q, %d, missing)",
				tc.name, r.Status, r.ErrorClass, r.HTTPStatus, r.TokenCountStatus, tc.wantStatus, tc.wantClass, tc.wantHTTP)
		}
	}

	// E4: Ledger write failure must NOT break embedding, and MUST increment write-error counter.
	if _, err := f.store.corpus().ExecContext(ctx, `DROP TABLE embedding_usage_records`); err != nil {
		t.Fatalf("drop embedding_usage_records: %v", err)
	}
	f.store.retrievalState.embeddingUsageReady.Store(true) // force write failure without re-creating
	vecs, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "resilience", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
	}, []string{"still returns vectors"})
	if err != nil || len(vecs) != 1 {
		t.Fatalf("ledger DB failure broke embedding: vecs=%d err=%v", len(vecs), err)
	}
	if got := f.store.EmbeddingUsageWriteErrors(); got < 1 {
		t.Fatalf("EmbeddingUsageWriteErrors = %d, want >= 1", got)
	}
}

func TestEmbeddingUsageHTTPRouteAuthFiltersNDJSONAndPurge(t *testing.T) { // E5
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC)
	clock := setTestClock(f.store, t0)

	if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "capture", Caller: "worker_fast", Unit: EmbedderUnitBulk, Attempt: 1, OwnerID: readyOwner, ComputerID: readyComputer,
	}, []string{"one"}); err != nil {
		t.Fatalf("embed 1: %v", err)
	}
	*clock = t0.Add(time.Minute)
	if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "query", Caller: "published_ask", Unit: EmbedderUnitQuery, Attempt: 1,
	}, []string{"two"}); err != nil {
		t.Fatalf("embed 2: %v", err)
	}

	h := NewHandler(f.svc)
	srv := server.NewServer("corpusd-test", "0")
	RegisterVectorRoutes(srv, h)

	// Unauthenticated and non-loopback guest callers refused 403.
	unauth := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath, nil)
	unauth.RemoteAddr = "127.0.0.1:40000"
	rec := httptest.NewRecorder()
	h.HandleEmbeddingUsage(rec, unauth)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unauth status = %d, want 403", rec.Code)
	}
	guest := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath, nil)
	guest.RemoteAddr = "10.200.1.2:40000"
	guest.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	h.HandleEmbeddingUsage(rec, guest)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("guest status = %d, want 403", rec.Code)
	}

	// Bad status filter rejected 400.
	bad := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?status=bogus", nil)
	bad.RemoteAddr = "127.0.0.1:40000"
	bad.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	h.HandleEmbeddingUsage(rec, bad)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad status filter = %d, want 400", rec.Code)
	}

	// Valid JSON query filtered by shape=capture.
	req := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?shape=capture&since="+t0.Add(-time.Minute).Format(time.RFC3339), nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	h.HandleEmbeddingUsage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var page EmbeddingUsagePage
	if err := json.NewDecoder(bytes.NewReader(rec.Body.Bytes())).Decode(&page); err != nil {
		t.Fatalf("decode page: %v", err)
	}
	if len(page.Records) != 1 || page.Records[0].Shape != "capture" || page.MissingTokenRecords != 1 {
		t.Fatalf("unexpected page: %+v", page)
	}

	// NDJSON export streams valid JSON lines.
	ndReq := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson", nil)
	ndReq.RemoteAddr = "127.0.0.1:40000"
	ndReq.Header.Set("X-Internal-Caller", "true")
	ndRec := httptest.NewRecorder()
	h.HandleEmbeddingUsage(ndRec, ndReq)
	if ndRec.Code != http.StatusOK {
		t.Fatalf("ndjson status = %d", ndRec.Code)
	}
	lines := strings.Split(strings.TrimSpace(ndRec.Body.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("ndjson lines = %d, want 2: %q", len(lines), ndRec.Body.String())
	}

	// Account purge removes owner-scoped rows, leaving anonymous public rows intact.
	if _, err := f.svc.PurgeAccountData(ctx, readyOwner, []string{readyComputer}, t0.Add(-96*time.Hour), t0.Add(2*time.Minute)); err != nil {
		t.Fatalf("PurgeAccountData: %v", err)
	}
	afterPurge, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Limit: 10})
	if err != nil {
		t.Fatalf("ListEmbeddingUsage after purge: %v", err)
	}
	if len(afterPurge.Records) != 1 || afterPurge.Records[0].OwnerID != "" {
		t.Fatalf("after purge records = %+v, want only anonymous public row", afterPurge.Records)
	}
}
