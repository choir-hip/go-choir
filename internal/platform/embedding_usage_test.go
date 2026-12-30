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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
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
			PromptTokens:         toks,
			PromptTokensReported: true,
			TotalTokens:          toks,
			TotalTokensReported:  true,
			Reported:             true,
			ServedModel:          u.servedModel,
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
	if !ok || qRec.EmbedderUnit != EmbedderUnitQuery || qRec.Caller != "vector_search" || qRec.BatchID == "" || qRec.TokenCountStatus != TokenCountMissing || qRec.PromptTokens != nil {
		t.Fatalf("query record wrong (including non-empty batch_id): %+v (found=%v)", qRec, ok)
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
	if _, err := f.store.corpus().ExecContext(ctx, `DROP TABLE embedding_usage_records CASCADE`); err != nil {
		t.Fatalf("drop embedding_usage_records: %v", err)
	}
	f.store.retrievalState.embeddingUsageReady.Store(true) // force write failure without re-creating
	vecs, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "resilience", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
	}, []string{"still returns vectors"})
	if err != nil || len(vecs) != 1 {
		t.Fatalf("ledger DB failure broke embedding: vecs=%d err=%v", len(vecs), err)
	}
	if err := f.store.FlushEmbeddingUsage(ctx); err != nil {
		t.Fatalf("FlushEmbeddingUsage after write error: %v", err)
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

	// Account purge anonymizes owner-scoped rows (zero owner_id match, preserves host cost accounting).
	if _, err := f.svc.PurgeAccountData(ctx, readyOwner, []string{readyComputer}, t0.Add(-96*time.Hour), t0.Add(2*time.Minute)); err != nil {
		t.Fatalf("PurgeAccountData: %v", err)
	}
	ownerAfterPurge, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: readyOwner, Limit: 10})
	if err != nil {
		t.Fatalf("ListEmbeddingUsage owner after purge: %v", err)
	}
	if len(ownerAfterPurge.Records) != 0 {
		t.Fatalf("purged owner still matched embedding_usage_records: %+v", ownerAfterPurge.Records)
	}
	afterPurge, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Limit: 10})
	if err != nil {
		t.Fatalf("ListEmbeddingUsage after purge: %v", err)
	}
	if len(afterPurge.Records) != 2 {
		t.Fatalf("after purge total records = %d, want 2 (cost accounting preserved, anonymized)", len(afterPurge.Records))
	}
	for _, r := range afterPurge.Records {
		if r.OwnerID != "" || r.ComputerID != "" {
			t.Fatalf("purged owner/computer not scrubbed on %+v", r)
		}
	}
}

type customUsageEmbedder struct {
	fn func(ctx context.Context, inputs []string) ([][]float32, embedder.CallUsage, error)
}

func (c *customUsageEmbedder) Health(context.Context) error { return nil }
func (c *customUsageEmbedder) Embed(ctx context.Context, inputs []string) ([][]float32, error) {
	v, _, err := c.fn(ctx, inputs)
	return v, err
}
func (c *customUsageEmbedder) EmbedWithUsage(ctx context.Context, inputs []string) ([][]float32, embedder.CallUsage, error) {
	return c.fn(ctx, inputs)
}

func TestEmbeddingUsagePartialTokensAndHTTP200ValidationFailurePreserved(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 17, 0, 0, 0, time.UTC)
	setTestClock(f.store, t0)

	// 1. Partial token reporting: prompt_tokens only -> token_count_status="partial", total_tokens=nil.
	partialEmb := &customUsageEmbedder{fn: func(_ context.Context, inputs []string) ([][]float32, embedder.CallUsage, error) {
		return [][]float32{embedder.FakeVector(inputs[0])}, embedder.CallUsage{
			PromptTokens: 64, PromptTokensReported: true, Reported: true, ServedModel: "embeddinggemma-2",
		}, nil
	}}
	if _, err := f.store.embedWithUsage(ctx, partialEmb, embedCallOpts{
		Shape: "partial_tok", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
	}, []string{"hello"}); err != nil {
		t.Fatalf("partial embed: %v", err)
	}

	// 2. HTTP 200 response that fails client validation (e.g. bad vector count) MUST preserve server-reported tokens/model.
	valFailEmb := &customUsageEmbedder{fn: func(_ context.Context, inputs []string) ([][]float32, embedder.CallUsage, error) {
		return nil, embedder.CallUsage{
			PromptTokens: 99, PromptTokensReported: true,
			TotalTokens: 99, TotalTokensReported: true,
			Reported: true, ServedModel: "embeddinggemma-2-Q8_0.gguf",
		}, errors.New("embedder: 0 vectors for 1 inputs")
	}}
	if _, err := f.store.embedWithUsage(ctx, valFailEmb, embedCallOpts{
		Shape: "val_fail", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
	}, []string{"hello"}); err == nil {
		t.Fatalf("expected validation error")
	}

	page, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Limit: 10})
	if err != nil {
		t.Fatalf("ListEmbeddingUsage: %v", err)
	}
	byShape := map[string]EmbeddingUsageRecord{}
	for _, r := range page.Records {
		byShape[r.Shape] = r
	}
	pr := byShape["partial_tok"]
	if pr.TokenCountStatus != TokenCountPartial || pr.PromptTokens == nil || *pr.PromptTokens != 64 || pr.TotalTokens != nil {
		t.Fatalf("partial token record wrong: %+v", pr)
	}
	if page.PartialTokenRecords != 1 || page.MissingTokenRecords != 0 {
		t.Fatalf("page token counters = (partial=%d, missing=%d), want (1, 0)", page.PartialTokenRecords, page.MissingTokenRecords)
	}
	vf := byShape["val_fail"]
	if vf.Status != EmbedStatusFailed || vf.ErrorClass != "invalid_response" || vf.TokenCountStatus != TokenCountReported ||
		vf.PromptTokens == nil || *vf.PromptTokens != 99 || vf.TotalTokens == nil || *vf.TotalTokens != 99 || vf.ServedModel != "embeddinggemma-2-Q8_0.gguf" {
		t.Fatalf("validation-failure record dropped usage: %+v", vf)
	}
}

func TestEmbeddingUsageMixedOwnerSingleCallNoDisclosureAndPurge(t *testing.T) { // E6
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 17, 15, 0, 0, time.UTC)
	setTestClock(f.store, t0)

	// Mixed-owner capture batch MUST be dispatched in ONE upstream model call
	// (accounting cannot multiply model calls), recording shared cost ONCE with
	// detachable private per-scope attribution and zero cross-owner disclosure.
	f.capture(t, "owner-a", "comp-a", "mix-ok-a", "Title A", "short alpha body", t0, false)
	f.capture(t, "owner-b", "comp-b", "mix-ok-b", "Title B", "much longer beta body with extra words for distinct byte count", t0, false)
	countingEmb := &usageReportingFake{
		inner:       f.emb,
		tokensPerIn: 50,
		servedModel: "embeddinggemma-2-Q8_0.gguf",
	}
	f.store.SetEmbedder(countingEmb)
	f.pass(t)

	if countingEmb.calls != 1 {
		t.Fatalf("mixed-owner capture batch made %d upstream embedder calls, want exactly 1", countingEmb.calls)
	}

	// Host unscoped view: exactly 1 shared cost record with full batch totals and empty owner/computer.
	hostPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "capture", Limit: 20})
	if err != nil {
		t.Fatalf("host ListEmbeddingUsage: %v", err)
	}
	if len(hostPage.Records) != 1 {
		t.Fatalf("host records = %d, want 1 (shared cost recorded once): %+v", len(hostPage.Records), hostPage.Records)
	}
	hr := hostPage.Records[0]
	if !hr.SharedBatch || hr.OwnerID != "" || hr.ComputerID != "" || hr.ItemCount != 2 ||
		hr.TokenCountStatus != TokenCountReported || hr.PromptTokens == nil || *hr.PromptTokens != 100 ||
		hr.TotalTokens == nil || *hr.TotalTokens != 100 {
		t.Fatalf("host shared batch record wrong: %+v", hr)
	}

	// Owner-scoped views: project ONLY that owner's slice and NEVER disclose co-batched owner IDs,
	// counts, bytes, or combined batch tokens.
	ownerAInput := embedder.DocumentInput("Title A", "short alpha body")
	ownerBInput := embedder.DocumentInput("Title B", "much longer beta body with extra words for distinct byte count")

	aPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-a", Limit: 20})
	if err != nil {
		t.Fatalf("owner-a ListEmbeddingUsage: %v", err)
	}
	if len(aPage.Records) != 1 {
		t.Fatalf("owner-a records = %d, want 1: %+v", len(aPage.Records), aPage.Records)
	}
	ar := aPage.Records[0]
	if !ar.SharedBatch || ar.OwnerID != "owner-a" || ar.ComputerID != "comp-a" ||
		ar.ItemCount != 1 || ar.InputBytes != int64(len(ownerAInput)) ||
		ar.PromptTokens != nil || ar.TotalTokens != nil || ar.TokenCountStatus != TokenCountSharedBatch {
		t.Fatalf("owner-a projected shared record wrong: %+v", ar)
	}
	// A computer-only export must not lose its share of a mixed call.
	byComputer, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{ComputerID: "comp-a", Since: t0})
	if err != nil || !byComputer.CoverageComplete || len(byComputer.Records) != 1 {
		t.Fatalf("computer slice got %d complete=%t err=%v", len(byComputer.Records), byComputer.CoverageComplete, err)
	}
	slice := byComputer.Records[0]
	if slice.RecordID != ar.RecordID || slice.ComputerID != "comp-a" || slice.ItemCount != 1 || slice.InputBytes != ar.InputBytes || slice.PromptTokens != nil || slice.TotalTokens != nil || slice.TokenCountStatus != TokenCountSharedBatch {
		t.Error("computer slice exposed combined usage")
	}
	aJSON, _ := json.Marshal(aPage)
	for _, secret := range []string{"owner-b", "comp-b"} {
		if strings.Contains(string(aJSON), secret) {
			t.Fatalf("owner-a response disclosed %q: %s", secret, string(aJSON))
		}
	}

	bPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-b", Limit: 20})
	if err != nil {
		t.Fatalf("owner-b ListEmbeddingUsage: %v", err)
	}
	if len(bPage.Records) != 1 {
		t.Fatalf("owner-b records = %d, want 1: %+v", len(bPage.Records), bPage.Records)
	}
	br := bPage.Records[0]
	if !br.SharedBatch || br.OwnerID != "owner-b" || br.ComputerID != "comp-b" ||
		br.ItemCount != 1 || br.InputBytes != int64(len(ownerBInput)) ||
		br.PromptTokens != nil || br.TotalTokens != nil || br.TokenCountStatus != TokenCountSharedBatch {
		t.Fatalf("owner-b projected shared record wrong: %+v", br)
	}
	bJSON, _ := json.Marshal(bPage)
	for _, secret := range []string{"owner-a", "comp-a"} {
		if strings.Contains(string(bJSON), secret) {
			t.Fatalf("owner-b response disclosed %q: %s", secret, string(bJSON))
		}
	}

	// Account purge for owner-a detaches owner-a's scope row without disturbing
	// owner-b or dropping the shared host cost record.
	if _, err := f.svc.PurgeAccountData(ctx, "owner-a", []string{"comp-a"}, t0.Add(-96*time.Hour), t0.Add(time.Hour)); err != nil {
		t.Fatalf("PurgeAccountData(owner-a): %v", err)
	}
	aAfter, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-a", Limit: 20})
	if err != nil || len(aAfter.Records) != 0 {
		t.Fatalf("owner-a still matched after purge: page=%+v err=%v", aAfter, err)
	}
	var scopeRemain, recRemain int
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM embedding_usage_scopes WHERE owner_id = 'owner-a'`).Scan(&scopeRemain); err != nil || scopeRemain != 0 {
		t.Fatalf("embedding_usage_scopes still has owner-a: count=%d err=%v", scopeRemain, err)
	}
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM embedding_usage_records WHERE owner_id = 'owner-a'`).Scan(&recRemain); err != nil || recRemain != 0 {
		t.Fatalf("embedding_usage_records still has owner-a: count=%d err=%v", recRemain, err)
	}
	bAfter, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-b", Limit: 20})
	if err != nil || len(bAfter.Records) != 1 || bAfter.Records[0].InputBytes != int64(len(ownerBInput)) {
		t.Fatalf("owner-b disturbed by owner-a purge: page=%+v err=%v", bAfter, err)
	}
	hostAfter, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "capture", Limit: 20})
	if err != nil || len(hostAfter.Records) != 1 || hostAfter.Records[0].PromptTokens == nil || *hostAfter.Records[0].PromptTokens != 100 {
		t.Fatalf("host shared cost disturbed by owner-a purge: page=%+v err=%v", hostAfter, err)
	}
}

func TestEmbeddingUsageMixedOwnerFallbackRetriesAndUnconfiguredConsistency(t *testing.T) { // E6
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 17, 25, 0, 0, time.UTC)
	setTestClock(f.store, t0)

	// Mixed-owner capture batch with one oversized capture:
	// MUST run 1 mixed batch call (attempt=1) + 2 scoped single-item fallback retries (attempt=2) = 3 calls total.
	f.capture(t, "owner-a", "comp-a", "mix-fb-a", "Title A", "normal body alpha", t0, false)
	f.capture(t, "owner-b", "comp-b", "mix-fb-b", "Title B", "MIXED_REFUSE_MARKER oversized beta", t0, false)
	var upstreamCalls atomic.Int64
	f.store.SetEmbedder(&customUsageEmbedder{fn: func(ctx context.Context, inputs []string) ([][]float32, embedder.CallUsage, error) {
		upstreamCalls.Add(1)
		for _, in := range inputs {
			if strings.Contains(in, "MIXED_REFUSE_MARKER") {
				return nil, embedder.CallUsage{}, &embedder.InputRefusedError{Code: 500, Reason: "input (3000 tokens) is too large to process"}
			}
		}
		vecs, err := f.emb.Embed(ctx, inputs)
		toks := int64(len(inputs)) * 30
		return vecs, embedder.CallUsage{
			PromptTokens: toks, PromptTokensReported: true,
			TotalTokens: toks, TotalTokensReported: true,
			Reported: true, ServedModel: "embeddinggemma-2",
		}, err
	}})
	f.pass(t)

	if got := upstreamCalls.Load(); got != 3 {
		t.Fatalf("mixed fallback upstream calls = %d, want 3 (1 mixed batch + 2 single-item retries)", got)
	}
	hostPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "capture", Limit: 20})
	if err != nil || len(hostPage.Records) != 3 {
		t.Fatalf("host records = %d, want 3: %+v err=%v", len(hostPage.Records), hostPage.Records, err)
	}
	var batchID string
	retryOwners := map[string]string{}
	for _, r := range hostPage.Records {
		if batchID == "" {
			batchID = r.BatchID
		} else if r.BatchID != batchID {
			t.Fatalf("batch_id mismatch: %q vs %q", r.BatchID, batchID)
		}
		if r.Attempt == 1 {
			if !r.SharedBatch || r.OwnerID != "" || r.ComputerID != "" || r.ItemCount != 2 || r.Status != EmbedStatusRefused {
				t.Fatalf("mixed batch attempt=1 wrong: %+v", r)
			}
		} else if r.Attempt == 2 {
			if r.SharedBatch || r.OwnerID == "" || r.ComputerID == "" || r.ItemCount != 1 {
				t.Fatalf("single-item retry attempt=2 wrong: %+v", r)
			}
			retryOwners[r.OwnerID] = r.ComputerID
		}
	}
	if retryOwners["owner-a"] != "comp-a" || retryOwners["owner-b"] != "comp-b" {
		t.Fatalf("retry scopes = %v, want owner-a->comp-a and owner-b->comp-b", retryOwners)
	}

	// Owner-scoped query for owner-a sees its shared attempt=1 slice + its own attempt=2 retry only.
	aPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-a", Limit: 20})
	if err != nil || len(aPage.Records) != 2 {
		t.Fatalf("owner-a fallback records = %d, want 2 (shared attempt=1 + retry attempt=2): %+v err=%v", len(aPage.Records), aPage.Records, err)
	}
	aJSON, _ := json.Marshal(aPage)
	if strings.Contains(string(aJSON), "owner-b") || strings.Contains(string(aJSON), "comp-b") {
		t.Fatalf("owner-a fallback view leaked owner-b: %s", string(aJSON))
	}

	// Purge owner-a: removes both mixed scope row and single-item retry ownership while preserving owner-b & host totals.
	if _, err := f.svc.PurgeAccountData(ctx, "owner-a", []string{"comp-a"}, t0.Add(-96*time.Hour), t0.Add(time.Hour)); err != nil {
		t.Fatalf("PurgeAccountData(owner-a): %v", err)
	}
	aAfter, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-a", Limit: 20})
	if err != nil || len(aAfter.Records) != 0 {
		t.Fatalf("owner-a still matched after fallback purge: %+v err=%v", aAfter, err)
	}
	bAfter, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-b", Limit: 20})
	if err != nil || len(bAfter.Records) != 2 {
		t.Fatalf("owner-b disturbed after owner-a purge: got=%d want=2 err=%v", len(bAfter.Records), err)
	}
	hostAfter, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "capture", Limit: 20})
	if err != nil || len(hostAfter.Records) != 3 {
		t.Fatalf("host total fallback records changed on purge: got=%d want=3 err=%v", len(hostAfter.Records), err)
	}

	// Unconfigured embedder through embedInputsBetweenWith MUST record a durable failed/unconfigured row.
	f.store.SetEmbedder(nil)
	if _, _, _, err := f.svc.embedInputsBetweenWith(ctx, embedCallOpts{Shape: "unconf_worker", Caller: "worker_backfill"}, []string{"x"}, nil); !errors.Is(err, errEmbedderDown) {
		t.Fatalf("expected errEmbedderDown for nil embedder, got %v", err)
	}
	unconfPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "unconf_worker", Limit: 10})
	if err != nil || len(unconfPage.Records) != 1 || unconfPage.Records[0].Status != EmbedStatusFailed || unconfPage.Records[0].ErrorClass != "unconfigured" {
		t.Fatalf("unconfigured worker call not durably recorded: page=%+v err=%v", unconfPage, err)
	}
}

func TestEmbeddingUsagePurgeCoversAsyncQueueAndInFlightWrites(t *testing.T) { // E6
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 17, 40, 0, 0, time.UTC)
	setTestClock(f.store, t0)

	// 1. Async queue purge: block the async writer on a blocker record, enqueue
	// both a single-owner and a mixed-owner record for owner-q1 into the async
	// queue, start PurgeAccountData(owner-q1) concurrently, then unblock the writer.
	blockFirst := make(chan struct{})
	firstEntered := make(chan struct{}, 1)
	var hooked atomic.Bool
	f.store.vec.usageWriteHook = func(wctx context.Context, rec EmbeddingUsageRecord) error {
		if rec.Shape == "blocker" && hooked.CompareAndSwap(false, true) {
			firstEntered <- struct{}{}
			select {
			case <-blockFirst:
				return nil
			case <-wctx.Done():
				return wctx.Err()
			}
		}
		return nil
	}
	defer func() { f.store.vec.usageWriteHook = nil }()

	if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "blocker", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
	}, []string{"block"}); err != nil {
		t.Fatalf("blocker embed: %v", err)
	}
	select {
	case <-firstEntered:
	case <-time.After(2 * time.Second):
		t.Fatalf("async writer did not start blocker record")
	}

	// Enqueue single-owner + mixed-owner records while writer is blocked (guaranteed queued in channel).
	if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "queued_single", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
		OwnerID: "owner-q1", ComputerID: "comp-q1",
	}, []string{"q1 single"}); err != nil {
		t.Fatalf("queued single embed: %v", err)
	}
	if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "queued_mixed", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
		ItemScopes: []embedItemScope{
			{OwnerID: "owner-q1", ComputerID: "comp-q1"},
			{OwnerID: "owner-q2", ComputerID: "comp-q2"},
		},
	}, []string{"q1 mixed", "q2 mixed"}); err != nil {
		t.Fatalf("queued mixed embed: %v", err)
	}

	purgeDone := make(chan error, 1)
	go func() {
		_, err := f.svc.PurgeAccountData(ctx, "owner-q1", []string{"comp-q1"}, t0.Add(-96*time.Hour), t0.Add(time.Hour))
		purgeDone <- err
	}()
	// Give PurgeAccountData a moment to enter FlushEmbeddingUsage, then release the writer.
	time.Sleep(50 * time.Millisecond)
	close(blockFirst)
	if err := <-purgeDone; err != nil {
		t.Fatalf("PurgeAccountData(owner-q1) during async queue: %v", err)
	}

	q1After, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-q1", Limit: 20})
	if err != nil || len(q1After.Records) != 0 {
		t.Fatalf("owner-q1 remained after async-queue purge: %+v err=%v", q1After, err)
	}
	q2After, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-q2", Limit: 20})
	if err != nil || len(q2After.Records) != 1 || q2After.Records[0].Shape != "queued_mixed" {
		t.Fatalf("owner-q2 disturbed by owner-q1 async-queue purge: %+v err=%v", q2After, err)
	}
	qHostSingle, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "queued_single", Limit: 10})
	if err != nil || len(qHostSingle.Records) != 1 || qHostSingle.Records[0].OwnerID != "" {
		t.Fatalf("queued_single host cost not preserved anonymously: %+v err=%v", qHostSingle, err)
	}
	qHostMixed, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "queued_mixed", Limit: 10})
	if err != nil || len(qHostMixed.Records) != 1 || qHostMixed.Records[0].ItemCount != 2 {
		t.Fatalf("queued_mixed host cost not preserved: %+v err=%v", qHostMixed, err)
	}

	// 2. In-flight embedder call purge: block INSIDE the upstream embedder call for
	// a mixed batch that ALSO refuses attempt=1 and triggers attempt=2 fallback retries.
	// Run PurgeAccountData(owner-f1) to COMPLETE return BEFORE releasing the embedder.
	// Neither attempt=1 scope nor attempt=2 retry may resurrect owner-f1 after purge!
	inFlightEntered := make(chan struct{}, 1)
	releaseInFlight := make(chan struct{})
	var firstBatchCall atomic.Bool
	f.store.SetEmbedder(&customUsageEmbedder{fn: func(ctx context.Context, inputs []string) ([][]float32, embedder.CallUsage, error) {
		if firstBatchCall.CompareAndSwap(false, true) {
			inFlightEntered <- struct{}{}
			<-releaseInFlight
			return nil, embedder.CallUsage{}, &embedder.InputRefusedError{Code: 500, Reason: "input (3000 tokens) is too large to process"}
		}
		vecs, err := f.emb.Embed(ctx, inputs)
		toks := int64(len(inputs)) * 40
		return vecs, embedder.CallUsage{
			PromptTokens: toks, PromptTokensReported: true,
			TotalTokens: toks, TotalTokensReported: true,
			Reported: true, ServedModel: "embeddinggemma-2",
		}, err
	}})

	embedDone := make(chan error, 1)
	go func() {
		_, _, _, err := f.svc.embedInputsBetweenWith(ctx, embedCallOpts{
			Shape: "inflight_mixed", Caller: "worker_backfill", Unit: EmbedderUnitBulk,
			ItemScopes: []embedItemScope{
				{OwnerID: "owner-f1", ComputerID: "comp-f1"},
				{OwnerID: "owner-f2", ComputerID: "comp-f2"},
			},
		}, []string{"f1 text", "f2 text"}, nil)
		embedDone <- err
	}()

	select {
	case <-inFlightEntered:
	case <-time.After(2 * time.Second):
		t.Fatalf("in-flight embedder call never started")
	}

	// Purge owner-f1 completely while attempt=1 is STILL in flight inside the embedder.
	if _, err := f.svc.PurgeAccountData(ctx, "owner-f1", []string{"comp-f1"}, t0.Add(-96*time.Hour), t0.Add(time.Hour)); err != nil {
		t.Fatalf("PurgeAccountData(owner-f1) during in-flight embed: %v", err)
	}

	// Now release the in-flight embedder call (which fails attempt=1 and executes attempt=2 retries).
	close(releaseInFlight)
	if err := <-embedDone; err != nil {
		t.Fatalf("in-flight embedInputsBetweenWith: %v", err)
	}

	f1After, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-f1", Limit: 20})
	if err != nil || len(f1After.Records) != 0 {
		t.Fatalf("owner-f1 resurrected by in-flight call or its fallback retry after purge: %+v err=%v", f1After, err)
	}
	var f1Scopes, f1Recs int
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM embedding_usage_scopes WHERE owner_id = 'owner-f1'`).Scan(&f1Scopes); err != nil || f1Scopes != 0 {
		t.Fatalf("embedding_usage_scopes leaked owner-f1 after in-flight purge: count=%d err=%v", f1Scopes, err)
	}
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM embedding_usage_records WHERE owner_id = 'owner-f1'`).Scan(&f1Recs); err != nil || f1Recs != 0 {
		t.Fatalf("embedding_usage_records leaked owner-f1 after in-flight purge: count=%d err=%v", f1Recs, err)
	}
	f2After, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-f2", Limit: 20})
	if err != nil || len(f2After.Records) != 2 {
		t.Fatalf("owner-f2 missing expected attempt=1 scope + attempt=2 retry after owner-f1 purge: got=%d (%+v) err=%v", len(f2After.Records), f2After.Records, err)
	}
	hostInFlight, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "inflight_mixed", Limit: 20})
	if err != nil || len(hostInFlight.Records) != 3 {
		t.Fatalf("host in-flight cost records = %d, want 3 (all calls recorded anonymously): %+v err=%v", len(hostInFlight.Records), hostInFlight.Records, err)
	}
}

func TestEmbeddingUsageLiveQueryDoesNotBlockOnStalledLedgerDB(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatalf("ensureVectorTables: %v", err)
	}
	f.store.SetQueryEmbedder(&embedder.Fake{})

	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{}, 1)
	f.store.vec.usageWriteHook = func(wctx context.Context, _ EmbeddingUsageRecord) error {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return nil
		case <-wctx.Done():
			return wctx.Err()
		}
	}

	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := f.store.SearchVectors(qCtx, VectorSearchRequest{
		Query: "non blocking live search", Owner: readyOwner, Computer: readyComputer, StoryLimit: 5, CaptureLimit: 5,
	}); err != nil {
		t.Fatalf("SearchVectors failed under stalled ledger DB: %v", err)
	}
	// usageWriteHook is still blocked on release; SearchVectors returning cleanly
	// before release is closed proves live queries never wait on ledger DB writes.
	select {
	case <-release:
		t.Fatalf("release unexpectedly closed")
	default:
	}
	// Wait briefly to confirm async writer actually received the item.
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatalf("async embedding usage writer did not pick up queued record")
	}

	// Overflow the bounded queue while the writer is blocked: enqueue must remain
	// non-blocking and increment EmbeddingUsageDropped.
	for i := 0; i < embeddingUsageQueueSize+8; i++ {
		f.store.enqueueEmbeddingUsageRecord(EmbeddingUsageRecord{
			RecordID:         fmt.Sprintf("overflow-%d", i),
			OccurredAt:       time.Now().UTC(),
			Stage:            EmbeddingStage,
			Shape:            "overflow",
			EmbedderUnit:     EmbedderUnitQuery,
			Provider:         EmbeddingProviderLocal,
			ModelHash:        embedder.ModelHash,
			Attempt:          1,
			Status:           EmbedStatusSucceeded,
			ItemCount:        1,
			TokenCountStatus: TokenCountMissing,
		}, nil)
	}
	if got := f.store.EmbeddingUsageDropped(); got < 1 {
		t.Fatalf("EmbeddingUsageDropped = %d, want >= 1 when queue overflows", got)
	}
}

func TestEmbeddingUsageNDJSONPaginationIsCompleteAndFailClosed(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC)
	clock := setTestClock(f.store, t0)

	for i := 0; i < 3; i++ {
		*clock = t0.Add(time.Duration(i) * time.Minute)
		if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
			Shape: "capture", Caller: "worker_fast", Unit: EmbedderUnitBulk, Attempt: 1,
		}, []string{"item"}); err != nil {
			t.Fatalf("embed %d: %v", i, err)
		}
	}
	if err := f.store.FlushEmbeddingUsage(ctx); err != nil {
		t.Fatalf("FlushEmbeddingUsage: %v", err)
	}

	h := NewHandler(f.svc)

	// 1. Bounded limit=1 returns 1 line PLUS X-Next-Cursor and X-Stream-Status=partial; following cursor returns the rest.
	var collected []EmbeddingUsageRecord
	cursor := ""
	for round := 0; round < 5; round++ {
		u := EmbeddingUsagePath + "?format=ndjson&limit=1&since=" + t0.Format(time.RFC3339Nano)
		if cursor != "" {
			u += "&after=" + cursor
		}
		req := httptest.NewRequest(http.MethodGet, u, nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("X-Internal-Caller", "true")
		rec := httptest.NewRecorder()
		h.HandleEmbeddingUsage(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("round %d status=%d body=%s", round, rec.Code, rec.Body.String())
		}
		lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
		if len(lines) != 1 {
			t.Fatalf("round %d lines=%d, want 1", round, len(lines))
		}
		var item EmbeddingUsageRecord
		if err := json.Unmarshal([]byte(lines[0]), &item); err != nil {
			t.Fatalf("round %d unmarshal: %v", round, err)
		}
		collected = append(collected, item)
		next := rec.Header().Get("X-Next-Cursor")
		status := rec.Header().Get("X-Stream-Status")
		if round < 2 {
			if next == "" || status != "partial" {
				t.Fatalf("round %d expected partial + X-Next-Cursor, got status=%q next=%q", round, status, next)
			}
			cursor = next
		} else {
			if next != "" || status != "complete" {
				t.Fatalf("final round expected complete + empty cursor, got status=%q next=%q", status, next)
			}
			break
		}
	}
	if len(collected) != 3 {
		t.Fatalf("paginated NDJSON collected %d records, want 3", len(collected))
	}

	// 2. Unbounded NDJSON with page size 1 streams all 3 records across pages and reports X-Stream-Status=complete.
	origPage := embeddingUsageNDJSONPageSize
	embeddingUsageNDJSONPageSize = 1
	defer func() { embeddingUsageNDJSONPageSize = origPage }()

	fullReq := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson&since="+t0.Format(time.RFC3339Nano), nil)
	fullReq.RemoteAddr = "127.0.0.1:40000"
	fullReq.Header.Set("X-Internal-Caller", "true")
	fullRec := httptest.NewRecorder()
	h.HandleEmbeddingUsage(fullRec, fullReq)
	if fullRec.Code != http.StatusOK {
		t.Fatalf("full ndjson status=%d", fullRec.Code)
	}
	if got := len(strings.Split(strings.TrimSpace(fullRec.Body.String()), "\n")); got != 3 {
		t.Fatalf("full ndjson lines = %d, want 3", got)
	}
	if st := fullRec.Result().Trailer.Get("X-Stream-Status"); st != "complete" {
		t.Fatalf("full ndjson trailer X-Stream-Status = %q, want complete", st)
	}

	// 3. Initial query failure returns HTTP 500 (never 200 OK).
	if _, err := f.store.corpus().ExecContext(ctx, `DROP TABLE embedding_usage_records CASCADE`); err != nil {
		t.Fatalf("drop embedding_usage_records: %v", err)
	}
	f.store.retrievalState.embeddingUsageReady.Store(true)
	errReq := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson", nil)
	errReq.RemoteAddr = "127.0.0.1:40000"
	errReq.Header.Set("X-Internal-Caller", "true")
	errRec := httptest.NewRecorder()
	h.HandleEmbeddingUsage(errRec, errReq)
	if errRec.Code != http.StatusInternalServerError {
		t.Fatalf("ndjson initial DB failure returned %d, want 500", errRec.Code)
	}

	// 4. Mid-stream query failure sets fail-closed trailer X-Stream-Status=error.
	f.store.retrievalState.embeddingUsageReady.Store(false)
	if err := f.store.ensureEmbeddingUsageTable(ctx); err != nil {
		t.Fatalf("recreate table: %v", err)
	}
	for i := 0; i < 2; i++ {
		*clock = t0.Add(time.Duration(i) * time.Minute)
		if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{Shape: "mid", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1}, []string{"x"}); err != nil {
			t.Fatalf("embed %d: %v", i, err)
		}
	}
	if err := f.store.FlushEmbeddingUsage(ctx); err != nil {
		t.Fatalf("FlushEmbeddingUsage: %v", err)
	}
	pageNum := 0
	f.store.vec.usageListHook = func() error {
		pageNum++
		if pageNum == 2 {
			return errors.New("simulated mid-stream DB failure")
		}
		return nil
	}
	defer func() { f.store.vec.usageListHook = nil }()
	midReq := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson&shape=mid", nil)
	midReq.RemoteAddr = "127.0.0.1:40000"
	midReq.Header.Set("X-Internal-Caller", "true")
	midRec := httptest.NewRecorder()
	h.HandleEmbeddingUsage(midRec, midReq)
	if st := midRec.Result().Trailer.Get("X-Stream-Status"); st != "error" {
		t.Fatalf("mid-stream failure trailer X-Stream-Status = %q, want error", st)
	}

	// 5. Loss accounting in BOTH bounded and unbounded NDJSON: when write_errors
	// or dropped_records > 0, headers/trailers MUST expose the counts and NEVER
	// signal X-Stream-Status=complete!
	f.store.vec.usageListHook = nil
	f.store.vec.usageDropped.Add(2)
	f.store.vec.usageWriteErrors.Add(1)

	bLossReq := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson&shape=mid&limit=10", nil)
	bLossReq.RemoteAddr = "127.0.0.1:40000"
	bLossReq.Header.Set("X-Internal-Caller", "true")
	bLossRec := httptest.NewRecorder()
	h.HandleEmbeddingUsage(bLossRec, bLossReq)
	if bLossRec.Code != http.StatusOK {
		t.Fatalf("bounded loss ndjson status=%d", bLossRec.Code)
	}
	if st := bLossRec.Header().Get("X-Stream-Status"); st != "incomplete" {
		t.Fatalf("bounded loss ndjson X-Stream-Status = %q, want incomplete (never complete on losses)", st)
	}
	if bLossRec.Header().Get("X-Usage-Write-Errors") != "1" || bLossRec.Header().Get("X-Usage-Dropped-Records") != "2" {
		t.Fatalf("bounded loss headers wrong: write_errors=%q dropped=%q",
			bLossRec.Header().Get("X-Usage-Write-Errors"), bLossRec.Header().Get("X-Usage-Dropped-Records"))
	}

	uLossReq := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson&shape=mid", nil)
	uLossReq.RemoteAddr = "127.0.0.1:40000"
	uLossReq.Header.Set("X-Internal-Caller", "true")
	uLossRec := httptest.NewRecorder()
	h.HandleEmbeddingUsage(uLossRec, uLossReq)
	if uLossRec.Code != http.StatusOK {
		t.Fatalf("unbounded loss ndjson status=%d", uLossRec.Code)
	}
	uTr := uLossRec.Result().Trailer
	if st := uTr.Get("X-Stream-Status"); st != "incomplete" {
		t.Fatalf("unbounded loss ndjson trailer X-Stream-Status = %q, want incomplete (never complete on losses)", st)
	}
	if uTr.Get("X-Usage-Write-Errors") != "1" || uTr.Get("X-Usage-Dropped-Records") != "2" {
		t.Fatalf("unbounded loss trailers wrong: write_errors=%q dropped=%q",
			uTr.Get("X-Usage-Write-Errors"), uTr.Get("X-Usage-Dropped-Records"))
	}
}

func TestEmbeddingUsageWriterLifecycleRaceAndPostCloseDropAccounting(t *testing.T) {
	// 1. Closing BEFORE any enqueue must prevent post-close enqueue from starting
	// a leaked worker and MUST count the dropped record.
	f1 := newVecFixture(t)
	f1.store.closeEmbeddingUsageWriter()
	f1.store.enqueueEmbeddingUsageRecord(EmbeddingUsageRecord{
		RecordID: "post-close-virgin-1", OccurredAt: time.Now().UTC(),
		Stage: EmbeddingStage, Shape: "virgin", EmbedderUnit: EmbedderUnitBulk,
		Provider: EmbeddingProviderLocal, ModelHash: embedder.ModelHash,
		Attempt: 1, Status: EmbedStatusSucceeded, ItemCount: 1, TokenCountStatus: TokenCountMissing,
	}, nil)
	f1.store.vec.usageWriterMu.Lock()
	startedAfterClose := f1.store.vec.usageWriter != nil
	f1.store.vec.usageWriterMu.Unlock()
	if startedAfterClose {
		t.Fatalf("post-close enqueue started a leaked embeddingUsageWriter goroutine")
	}
	if got := f1.store.EmbeddingUsageDropped(); got != 1 {
		t.Fatalf("post-close drop count = %d, want 1", got)
	}

	// 2. Concurrent enqueue + flush + close MUST be race-free and account every
	// single record as persisted, write_error, or dropped (zero silent loss).
	f2 := newVecFixture(t)
	ctx := context.Background()
	if err := f2.store.ensureEmbeddingUsageTable(ctx); err != nil {
		t.Fatalf("ensureEmbeddingUsageTable: %v", err)
	}
	const workers = 6
	const perWorker = 40
	const total = workers * perWorker
	var wg sync.WaitGroup
	for g := 0; g < workers; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				f2.store.enqueueEmbeddingUsageRecord(EmbeddingUsageRecord{
					RecordID: fmt.Sprintf("race-%d-%d", gid, i), OccurredAt: time.Now().UTC(),
					Stage: EmbeddingStage, Shape: "race", EmbedderUnit: EmbedderUnitBulk,
					Provider: EmbeddingProviderLocal, ModelHash: embedder.ModelHash,
					Attempt: 1, Status: EmbedStatusSucceeded, ItemCount: 1, TokenCountStatus: TokenCountMissing,
				}, nil)
				if i%10 == 0 {
					_ = f2.store.FlushEmbeddingUsage(ctx)
				}
			}
		}(g)
	}
	// Close concurrently mid-storm.
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(5 * time.Millisecond)
		f2.store.closeEmbeddingUsageWriter()
	}()
	wg.Wait()

	var persisted int64
	if err := f2.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM embedding_usage_records WHERE shape = 'race'`).Scan(&persisted); err != nil {
		t.Fatalf("count persisted race rows: %v", err)
	}
	dropped := f2.store.EmbeddingUsageDropped()
	writeErrs := f2.store.EmbeddingUsageWriteErrors()
	if persisted+dropped+writeErrs != total {
		t.Fatalf("silent loss detected across concurrent close: persisted=%d + dropped=%d + writeErrs=%d = %d != total=%d",
			persisted, dropped, writeErrs, persisted+dropped+writeErrs, total)
	}

	// 3. Bounded shutdown even if a hung DB/hook ignores ctx cancellation:
	// closeEmbeddingUsageWriter MUST return boundedly and account remaining
	// queued records as dropped.
	f3 := newVecFixture(t)
	origClose := embeddingUsageCloseTimeout
	origGrace := embeddingUsageCancelGrace
	embeddingUsageCloseTimeout = 30 * time.Millisecond
	embeddingUsageCancelGrace = 30 * time.Millisecond
	defer func() {
		embeddingUsageCloseTimeout = origClose
		embeddingUsageCancelGrace = origGrace
	}()
	hungEntered := make(chan struct{}, 1)
	hungRelease := make(chan struct{})
	defer close(hungRelease)
	f3.store.vec.usageWriteHook = func(_ context.Context, _ EmbeddingUsageRecord) error {
		select {
		case hungEntered <- struct{}{}:
		default:
		}
		// Deliberately ignore ctx.Done() to simulate a stuck driver call.
		<-hungRelease
		return nil
	}
	for i := 0; i < 4; i++ {
		f3.store.enqueueEmbeddingUsageRecord(EmbeddingUsageRecord{
			RecordID: fmt.Sprintf("hung-%d", i), OccurredAt: time.Now().UTC(),
			Stage: EmbeddingStage, Shape: "hung", EmbedderUnit: EmbedderUnitBulk,
			Provider: EmbeddingProviderLocal, ModelHash: embedder.ModelHash,
			Attempt: 1, Status: EmbedStatusSucceeded, ItemCount: 1, TokenCountStatus: TokenCountMissing,
		}, nil)
	}
	select {
	case <-hungEntered:
	case <-time.After(time.Second):
		t.Fatalf("hung writer never entered hook")
	}
	closeStart := time.Now()
	f3.store.closeEmbeddingUsageWriter()
	if elapsed := time.Since(closeStart); elapsed > time.Second {
		t.Fatalf("closeEmbeddingUsageWriter waited unboundedly (%v) on hung driver", elapsed)
	}
	if dropped3 := f3.store.EmbeddingUsageDropped(); dropped3 < 3 {
		t.Fatalf("hung close dropped count = %d, want >= 3 queued records accounted", dropped3)
	}
}

func TestEmbeddingUsageExportSnapshotWatermarkWithholdsCompletenessOnInFlightAndFutureWindow(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 18, 30, 0, 0, time.UTC)
	clock := setTestClock(f.store, t0)

	for i := 0; i < 2; i++ {
		*clock = t0.Add(time.Duration(i) * time.Second)
		if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
			Shape: "snap", Caller: "worker_fast", Unit: EmbedderUnitBulk, Attempt: 1,
		}, []string{"snap item"}); err != nil {
			t.Fatalf("embed %d: %v", i, err)
		}
	}
	if err := f.store.FlushEmbeddingUsage(ctx); err != nil {
		t.Fatalf("FlushEmbeddingUsage: %v", err)
	}

	h := NewHandler(f.svc)
	origPage := embeddingUsageNDJSONPageSize
	embeddingUsageNDJSONPageSize = 1
	defer func() { embeddingUsageNDJSONPageSize = origPage }()

	// 1. Finite snapshot against later writes arriving mid-stream: insert a new
	// record at t0+5m while page 2 is fetched -> export MUST stream only the 2
	// pre-watermark rows and terminate with X-Stream-Status=complete.
	listCalls := 0
	f.store.vec.usageListHook = func() error {
		listCalls++
		if listCalls == 2 {
			*clock = t0.Add(5 * time.Minute)
			_, _ = f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
				Shape: "snap", Caller: "worker_fast", Unit: EmbedderUnitBulk, Attempt: 1,
			}, []string{"arrived after snapshot"})
			_ = f.store.FlushEmbeddingUsage(ctx)
		}
		return nil
	}
	snapReq := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson&shape=snap&since="+t0.Format(time.RFC3339Nano), nil)
	snapReq.RemoteAddr = "127.0.0.1:40000"
	snapReq.Header.Set("X-Internal-Caller", "true")
	snapRec := httptest.NewRecorder()
	h.HandleEmbeddingUsage(snapRec, snapReq)
	f.store.vec.usageListHook = nil
	if snapRec.Code != http.StatusOK {
		t.Fatalf("snapshot ndjson status=%d", snapRec.Code)
	}
	if snapRec.Header().Get("X-Snapshot-Until") == "" {
		t.Fatalf("missing X-Snapshot-Until header")
	}
	if lines := strings.Split(strings.TrimSpace(snapRec.Body.String()), "\n"); len(lines) != 2 {
		t.Fatalf("snapshot ndjson leaked post-watermark writes: got %d lines, want 2", len(lines))
	}
	if st := snapRec.Result().Trailer.Get("X-Stream-Status"); st != "complete" {
		t.Fatalf("clean snapshot X-Stream-Status = %q, want complete", st)
	}

	// 2. Future/unclosed until window MUST withhold completeness (window_not_closed).
	futureUntil := (*clock).Add(10 * time.Minute).Format(time.RFC3339)
	futReq := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson&shape=snap&until="+futureUntil, nil)
	futReq.RemoteAddr = "127.0.0.1:40000"
	futReq.Header.Set("X-Internal-Caller", "true")
	futRec := httptest.NewRecorder()
	h.HandleEmbeddingUsage(futRec, futReq)
	if tr := futRec.Result().Trailer; tr.Get("X-Stream-Status") != "incomplete" || tr.Get("X-Stream-Error") != "window_not_closed" {
		t.Fatalf("future until window trailers = (status=%q, err=%q), want (incomplete, window_not_closed)",
			tr.Get("X-Stream-Status"), tr.Get("X-Stream-Error"))
	}

	// 3. Earlier in-flight embedder call started before watermark MUST withhold
	// completeness on JSON, bounded NDJSON, and unbounded NDJSON!
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	blockEmb := &customUsageEmbedder{fn: func(ctx context.Context, inputs []string) ([][]float32, embedder.CallUsage, error) {
		entered <- struct{}{}
		<-release
		vecs, err := f.emb.Embed(ctx, inputs)
		return vecs, embedder.CallUsage{}, err
	}}
	inFlightDone := make(chan error, 1)
	go func() {
		_, err := f.store.embedWithUsage(ctx, blockEmb, embedCallOpts{
			Shape: "snap", Caller: "query", Unit: EmbedderUnitQuery, Attempt: 1,
		}, []string{"slow in-flight query"})
		inFlightDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatalf("in-flight embed never started")
	}

	// Advance clock slightly past the in-flight call's start time and export.
	*clock = (*clock).Add(time.Second)
	jsonPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "snap", Limit: 10})
	if err != nil {
		t.Fatalf("ListEmbeddingUsage while in-flight: %v", err)
	}
	if jsonPage.CoverageComplete || jsonPage.CoverageReason != "inflight_before_watermark" || jsonPage.InFlightRecords < 1 {
		t.Fatalf("JSON page claimed complete with in-flight call: %+v", jsonPage)
	}

	bReq := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson&shape=snap&limit=10", nil)
	bReq.RemoteAddr = "127.0.0.1:40000"
	bReq.Header.Set("X-Internal-Caller", "true")
	bRec := httptest.NewRecorder()
	h.HandleEmbeddingUsage(bRec, bReq)
	if bRec.Header().Get("X-Stream-Status") != "incomplete" || bRec.Header().Get("X-Stream-Error") != "inflight_before_watermark" || bRec.Header().Get("X-Usage-In-Flight") == "0" {
		t.Fatalf("bounded NDJSON claimed complete with in-flight call: status=%q err=%q inflight=%q",
			bRec.Header().Get("X-Stream-Status"), bRec.Header().Get("X-Stream-Error"), bRec.Header().Get("X-Usage-In-Flight"))
	}

	uReq := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson&shape=snap", nil)
	uReq.RemoteAddr = "127.0.0.1:40000"
	uReq.Header.Set("X-Internal-Caller", "true")
	uRec := httptest.NewRecorder()
	h.HandleEmbeddingUsage(uRec, uReq)
	if tr := uRec.Result().Trailer; tr.Get("X-Stream-Status") != "incomplete" || tr.Get("X-Stream-Error") != "inflight_before_watermark" || tr.Get("X-Usage-In-Flight") == "0" {
		t.Fatalf("unbounded NDJSON claimed complete with in-flight call: status=%q err=%q inflight=%q",
			tr.Get("X-Stream-Status"), tr.Get("X-Stream-Error"), tr.Get("X-Usage-In-Flight"))
	}

	close(release)
	if err := <-inFlightDone; err != nil {
		t.Fatalf("in-flight embed failed: %v", err)
	}
}

func TestEmbeddingUsageAtomicTimestampRegistrationVsWatermarkAndPurge(t *testing.T) { // E7
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 19, 0, 0, 0, time.UTC)
	setTestClock(f.store, t0)

	// 1. Frozen / same-microsecond clock test: an export returning CoverageComplete=true
	// with SnapshotUntil MUST advance the monotonic floor so a subsequent embedWithUsage
	// starting immediately after (even at identical clockNow()) NEVER persists behind SnapshotUntil.
	if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "wm_before", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
	}, []string{"before export"}); err != nil {
		t.Fatalf("embed before export: %v", err)
	}
	page1, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Since: t0, Limit: 50})
	if err != nil {
		t.Fatalf("ListEmbeddingUsage page1: %v", err)
	}
	if !page1.CoverageComplete || page1.SnapshotUntil == nil || len(page1.Records) != 1 {
		t.Fatalf("page1 unexpected: %+v", page1)
	}
	snap1 := *page1.SnapshotUntil

	// Clock is STILL frozen at t0; start a new embedWithUsage right after page1 completed.
	if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "wm_after", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
	}, []string{"after export at same clock"}); err != nil {
		t.Fatalf("embed after export: %v", err)
	}
	if err := f.store.FlushEmbeddingUsage(ctx); err != nil {
		t.Fatalf("FlushEmbeddingUsage: %v", err)
	}
	var afterAt time.Time
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT occurred_at FROM embedding_usage_records WHERE shape = 'wm_after'`).Scan(&afterAt); err != nil {
		t.Fatalf("query wm_after: %v", err)
	}
	if afterAt.Before(snap1) {
		t.Fatalf("post-export record landed behind complete watermark: occurred_at=%s < snapshot_until=%s",
			afterAt.UTC().Format(time.RFC3339Nano), snap1.UTC().Format(time.RFC3339Nano))
	}

	// 2. Concurrent storm under -race: direct embedWithUsage (real wall clock)
	// racing against ListEmbeddingUsage exports. Every export that claims
	// CoverageComplete=true MUST contain ALL records in the DB with occurred_at < SnapshotUntil.
	f.store.nowFn = nil
	type exportSnap struct {
		until time.Time
		seen  map[string]bool
	}
	var snapsMu sync.Mutex
	var completeSnaps []exportSnap
	var wg sync.WaitGroup
	errCh := make(chan error, 64)

	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
					Shape: "storm", Caller: "direct_query", Unit: EmbedderUnitQuery, Attempt: 1,
					OwnerID: fmt.Sprintf("storm-o%d", gid), ComputerID: "storm-c",
				}, []string{fmt.Sprintf("storm query payload %d-%d", gid, i)}); err != nil {
					errCh <- err
					return
				}
			}
		}(g)
	}
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				p, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Since: t0, Shape: "storm", Limit: 500})
				if err != nil {
					errCh <- err
					return
				}
				if p.CoverageComplete && p.SnapshotUntil != nil {
					seen := make(map[string]bool, len(p.Records))
					for _, r := range p.Records {
						seen[r.RecordID] = true
					}
					snapsMu.Lock()
					completeSnaps = append(completeSnaps, exportSnap{until: *p.SnapshotUntil, seen: seen})
					snapsMu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent embed/export storm error: %v", err)
	}
	if err := f.store.FlushEmbeddingUsage(ctx); err != nil {
		t.Fatalf("final FlushEmbeddingUsage: %v", err)
	}
	finalPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Since: t0, Shape: "storm", Limit: 500})
	if err != nil {
		t.Fatalf("final ListEmbeddingUsage: %v", err)
	}
	if len(finalPage.Records) != 60 {
		t.Fatalf("final storm records = %d, want 60", len(finalPage.Records))
	}
	for idx, sn := range completeSnaps {
		for _, r := range finalPage.Records {
			if r.OccurredAt.Before(sn.until) && !sn.seen[r.RecordID] {
				t.Fatalf("complete export #%d (snapshot_until=%s) missed record %s with occurred_at=%s",
					idx, sn.until.Format(time.RFC3339Nano), r.RecordID, r.OccurredAt.Format(time.RFC3339Nano))
			}
		}
	}
}

func TestPurgePropagatesToRegclassErrorsAndHonorsSearchPath(t *testing.T) { // E8
	f := newVecFixture(t)
	ctx := context.Background()

	// 1. Cancelled context MUST propagate to_regclass errors from BOTH
	// PurgeEmbeddingUsageOwner and PurgeCaptureReadinessOwner (never silently succeed).
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.store.PurgeEmbeddingUsageOwner(cancelledCtx, "owner-cancelled"); !errors.Is(err, context.Canceled) {
		t.Fatalf("PurgeEmbeddingUsageOwner with cancelled ctx = %v, want context.Canceled", err)
	}
	if _, err := f.store.PurgeCaptureReadinessOwner(cancelledCtx, "owner-cancelled"); !errors.Is(err, context.Canceled) {
		t.Fatalf("PurgeCaptureReadinessOwner with cancelled ctx = %v, want context.Canceled", err)
	}

	// 2. Non-public search_path namespace consistency: drop any public copies,
	// switch database search_path to a custom schema (with public fallback for
	// extensions), create tables there, and verify BOTH purges find and clean
	// them via consistent unqualified to_regclass resolution.
	if _, err := f.store.corpus().ExecContext(ctx, `DROP TABLE IF EXISTS capture_readiness, embedding_usage_scopes, embedding_usage_records`); err != nil {
		t.Fatalf("drop public tables: %v", err)
	}
	if _, err := f.store.corpus().ExecContext(ctx, `CREATE SCHEMA IF NOT EXISTS k27_alt_ns`); err != nil {
		t.Fatalf("create alt schema: %v", err)
	}
	var dbName string
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT current_database()`).Scan(&dbName); err != nil {
		t.Fatalf("current_database: %v", err)
	}
	if _, err := f.store.corpus().ExecContext(ctx, `ALTER DATABASE "`+dbName+`" SET search_path TO k27_alt_ns, public`); err != nil {
		t.Fatalf("alter database search_path: %v", err)
	}
	// Open a fresh connection pool against the same DB so sessions inherit the new search_path.
	conn, err := f.store.corpus().Conn(ctx)
	if err != nil {
		t.Fatalf("acquire conn: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `SET search_path TO k27_alt_ns, public`); err != nil {
		conn.Close()
		t.Fatalf("set search_path: %v", err)
	}
	// Ensure tables exist strictly in k27_alt_ns (NOT public).
	if _, err := conn.ExecContext(ctx, captureReadinessDDL); err != nil {
		conn.Close()
		t.Fatalf("create capture_readiness in alt schema: %v", err)
	}
	if _, err := conn.ExecContext(ctx, embeddingUsageDDL); err != nil {
		conn.Close()
		t.Fatalf("create embedding_usage in alt schema: %v", err)
	}
	t0 := time.Date(2026, 12, 29, 19, 30, 0, 0, time.UTC)
	if _, err := conn.ExecContext(ctx, `INSERT INTO k27_alt_ns.capture_readiness
		(capture_id, owner_id, computer_id, ingested_at, ingested_source, ready_at, ready_reason, ready_source, ready_model, ready_error_class, redelivery_count, last_seen_at, owner_private)
		VALUES ('cap:alt-1', 'owner-alt', 'comp-alt', ?, 'put', NULL, '', '', '', '', 0, ?, FALSE)`, t0, t0); err != nil {
		conn.Close()
		t.Fatalf("seed alt capture_readiness: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO k27_alt_ns.embedding_usage_records
		(record_id, batch_id, occurred_at, stage, shape, caller, embedder_unit, provider, model_hash, served_model, attempt, status, error_class, http_status, item_count, input_bytes, input_runes, token_count_status, latency_ms, owner_id, computer_id, mixed_scope)
		VALUES ('eu-alt-1', 'eb-alt-1', ?, 'embedding', 'capture', 'test', 'bulk', 'local_embedder', 'm', '', 1, 'succeeded', '', 0, 1, 10, 10, 'missing', 1, 'owner-alt', 'comp-alt', FALSE)`, t0); err != nil {
		conn.Close()
		t.Fatalf("seed alt embedding_usage_records: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO k27_alt_ns.embedding_usage_scopes
		(record_id, owner_id, computer_id, item_count, input_bytes, input_runes)
		VALUES ('eu-alt-1', 'owner-alt', 'comp-alt', 1, 10, 10)`); err != nil {
		conn.Close()
		t.Fatalf("seed alt embedding_usage_scopes: %v", err)
	}
	conn.Close()
	// Force pool idle connections to recycle so new connections pick up ALTER DATABASE search_path.
	f.store.corpus().SetMaxIdleConns(0)
	f.store.corpus().SetMaxIdleConns(4)

	nReady, err := f.store.PurgeCaptureReadinessOwner(ctx, "owner-alt")
	if err != nil || nReady != 1 {
		t.Fatalf("PurgeCaptureReadinessOwner on alt search_path = (%d, %v), want (1, nil)", nReady, err)
	}
	nUsage, err := f.store.PurgeEmbeddingUsageOwner(ctx, "owner-alt")
	if err != nil || nUsage != 2 {
		t.Fatalf("PurgeEmbeddingUsageOwner on alt search_path = (%d, %v), want (2, nil)", nUsage, err)
	}
}

func TestEmbeddingUsageFractionalMicrosecondBoundsAndWatermarkExactness(t *testing.T) { // E9
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 20, 0, 0, 0, time.UTC)
	clock := setTestClock(f.store, t0)

	// Persist rec0 at exact microsecond t0, and rec1 at t0 + 1us.
	if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "frac", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
	}, []string{"item at t0"}); err != nil {
		t.Fatalf("embed rec0: %v", err)
	}
	*clock = t0.Add(time.Microsecond)
	if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "frac", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
	}, []string{"item at t0+1us"}); err != nil {
		t.Fatalf("embed rec1: %v", err)
	}
	if err := f.store.FlushEmbeddingUsage(ctx); err != nil {
		t.Fatalf("FlushEmbeddingUsage: %v", err)
	}
	// Advance clock past both records so windows up to t0+2us are closed.
	*clock = t0.Add(2 * time.Microsecond)

	allPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "frac", Limit: 10})
	if err != nil || len(allPage.Records) != 2 {
		t.Fatalf("seed records = %d (err=%v), want 2", len(allPage.Records), err)
	}
	rec0ID, rec1ID := allPage.Records[0].RecordID, allPage.Records[1].RecordID
	if !allPage.Records[0].OccurredAt.Equal(t0) || !allPage.Records[1].OccurredAt.Equal(t0.Add(time.Microsecond)) {
		t.Fatalf("unexpected persisted times: %s, %s", allPage.Records[0].OccurredAt, allPage.Records[1].OccurredAt)
	}

	h := NewHandler(f.svc)
	for _, offsetNS := range []time.Duration{1 * time.Nanosecond, 500 * time.Nanosecond, 999 * time.Nanosecond} {
		mid := t0.Add(offsetNS)
		t.Run(fmt.Sprintf("split_%dns", offsetNS), func(t *testing.T) {
			// 1. Direct DB query: [t0, mid) MUST contain ONLY rec0, [mid, t0+2us) MUST contain ONLY rec1.
			left, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{
				Shape: "frac", Since: t0, Until: mid, Limit: 10,
			})
			if err != nil {
				t.Fatalf("left DB query: %v", err)
			}
			if len(left.Records) != 1 || left.Records[0].RecordID != rec0ID {
				t.Fatalf("left [t0, t0+%dns) got %+v, want only %s", offsetNS, left.Records, rec0ID)
			}
			if !left.CoverageComplete || left.SnapshotUntil == nil || !left.SnapshotUntil.Equal(t0.Add(time.Microsecond)) {
				t.Fatalf("left snapshot/completeness wrong: complete=%v until=%v", left.CoverageComplete, left.SnapshotUntil)
			}

			right, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{
				Shape: "frac", Since: mid, Until: t0.Add(2 * time.Microsecond), Limit: 10,
			})
			if err != nil {
				t.Fatalf("right DB query: %v", err)
			}
			if len(right.Records) != 1 || right.Records[0].RecordID != rec1ID {
				t.Fatalf("right [t0+%dns, t0+2us) got %+v, want only %s", offsetNS, right.Records, rec1ID)
			}

			// 2. HTTP JSON + bounded NDJSON + unbounded NDJSON MUST agree identically on half-open partition and X-Snapshot-Until.
			checkHTTP := func(urlStr, format string, wantID, wantSnap string) {
				req := httptest.NewRequest(http.MethodGet, urlStr, nil)
				req.RemoteAddr = "127.0.0.1:40000"
				req.Header.Set("X-Internal-Caller", "true")
				rec := httptest.NewRecorder()
				h.HandleEmbeddingUsage(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("%s status=%d body=%s", urlStr, rec.Code, rec.Body.String())
				}
				if format == "json" {
					var p EmbeddingUsagePage
					if err := json.NewDecoder(bytes.NewReader(rec.Body.Bytes())).Decode(&p); err != nil {
						t.Fatalf("decode json: %v", err)
					}
					if len(p.Records) != 1 || p.Records[0].RecordID != wantID {
						t.Fatalf("json %s got %+v, want only %s", urlStr, p.Records, wantID)
					}
					if p.SnapshotUntil == nil || p.SnapshotUntil.UTC().Format(time.RFC3339Nano) != wantSnap {
						t.Fatalf("json %s snapshot_until = %v, want %s", urlStr, p.SnapshotUntil, wantSnap)
					}
					return
				}
				if gotSnap := rec.Header().Get("X-Snapshot-Until"); gotSnap != wantSnap {
					t.Fatalf("ndjson %s X-Snapshot-Until = %q, want %q", urlStr, gotSnap, wantSnap)
				}
				lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
				if len(lines) != 1 {
					t.Fatalf("ndjson %s lines = %d (%q), want 1", urlStr, len(lines), rec.Body.String())
				}
				var item EmbeddingUsageRecord
				if err := json.Unmarshal([]byte(lines[0]), &item); err != nil {
					t.Fatalf("decode ndjson line: %v", err)
				}
				if item.RecordID != wantID {
					t.Fatalf("ndjson %s record_id = %q, want %q", urlStr, item.RecordID, wantID)
				}
			}

			midStr := mid.Format(time.RFC3339Nano)
			t0Str := t0.Format(time.RFC3339Nano)
			t2Str := t0.Add(2 * time.Microsecond).Format(time.RFC3339Nano)
			wantLeftSnap := t0.Add(time.Microsecond).Format(time.RFC3339Nano)
			wantRightSnap := t0.Add(2 * time.Microsecond).Format(time.RFC3339Nano)

			checkHTTP(EmbeddingUsagePath+"?shape=frac&since="+t0Str+"&until="+midStr, "json", rec0ID, wantLeftSnap)
			checkHTTP(EmbeddingUsagePath+"?shape=frac&since="+midStr+"&until="+t2Str, "json", rec1ID, wantRightSnap)
			checkHTTP(EmbeddingUsagePath+"?shape=frac&format=ndjson&limit=10&since="+t0Str+"&until="+midStr, "ndjson", rec0ID, wantLeftSnap)
			checkHTTP(EmbeddingUsagePath+"?shape=frac&format=ndjson&limit=10&since="+midStr+"&until="+t2Str, "ndjson", rec1ID, wantRightSnap)
			checkHTTP(EmbeddingUsagePath+"?shape=frac&format=ndjson&since="+t0Str+"&until="+midStr, "ndjson", rec0ID, wantLeftSnap)
			checkHTTP(EmbeddingUsagePath+"?shape=frac&format=ndjson&since="+midStr+"&until="+t2Str, "ndjson", rec1ID, wantRightSnap)

			// 3. Sub-microsecond after cursor (mid|aaa) MUST skip rec0 (t0 < mid) and return ONLY rec1.
			curPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{
				Shape: "frac", After: encodeUsageCursor(mid, "aaa"), Limit: 10,
			})
			if err != nil {
				t.Fatalf("sub-microsecond cursor query: %v", err)
			}
			if len(curPage.Records) != 1 || curPage.Records[0].RecordID != rec1ID {
				t.Fatalf("cursor after t0+%dns got %+v, want only %s", offsetNS, curPage.Records, rec1ID)
			}
		})
	}

	// 4. Fractional future boundary check: with clock at t0+2us, until=t0+2us+1500ns
	// (ceil=t0+4us > snapshotNow=t0+3us) MUST report window_not_closed!
	futFrac, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{
		Shape: "frac", Until: t0.Add(2*time.Microsecond + 1500*time.Nanosecond), Limit: 10,
	})
	if err != nil {
		t.Fatalf("future fractional query: %v", err)
	}
	if futFrac.CoverageComplete || futFrac.CoverageReason != "window_not_closed" {
		t.Fatalf("future fractional until = (complete=%v, reason=%q), want (false, window_not_closed)", futFrac.CoverageComplete, futFrac.CoverageReason)
	}
}

func TestEmbeddingUsagePausedPreparationPurgePreventsAttribution(t *testing.T) { // E10
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 20, 30, 0, 0, time.UTC)
	setTestClock(f.store, t0)

	// Mixed batch: owner-prep-u will be fully purged AFTER embedCaptureBatchWithSource
	// loads its capture and reads its body from disk, BEFORE embedInputsBetweenWith registers.
	f.capture(t, "owner-prep-u", "comp-prep-u", "prep-u", "Prep Purged", "body for purged owner during prep", t0, false)
	keptObj := f.capture(t, "owner-prep-keep", "comp-prep-keep", "prep-keep", "Prep Kept", "body for kept owner during prep", t0, false)

	countingEmb := &usageReportingFake{
		inner:       f.emb,
		tokensPerIn: 25,
		servedModel: "embeddinggemma-2",
	}
	f.store.SetEmbedder(countingEmb)

	prepPaused := make(chan struct{}, 1)
	prepRelease := make(chan struct{})
	var pausedOnce atomic.Bool
	f.store.vec.capturePrepHook = func() {
		if pausedOnce.CompareAndSwap(false, true) {
			prepPaused <- struct{}{}
			<-prepRelease
		}
	}
	defer func() { f.store.vec.capturePrepHook = nil }()

	passDone := make(chan error, 1)
	go func() {
		_, err := f.svc.RunVectorPass(ctx)
		passDone <- err
	}()

	select {
	case <-prepPaused:
	case <-time.After(5 * time.Second):
		t.Fatalf("embedCaptureBatchWithSource never reached preparation pause hook")
	}

	// Fully purge owner-prep-u while embedCaptureBatchWithSource is paused post-load, pre-embed.
	if _, err := f.svc.PurgeAccountData(ctx, "owner-prep-u", []string{"comp-prep-u"}, t0.Add(-96*time.Hour), t0.Add(time.Hour)); err != nil {
		t.Fatalf("PurgeAccountData(owner-prep-u) during paused prep: %v", err)
	}

	// Resume preparation.
	close(prepRelease)
	if err := <-passDone; err != nil {
		t.Fatalf("RunVectorPass after paused prep: %v", err)
	}

	// Only 1 upstream embedder call (for owner-prep-keep alone), ZERO rows for owner-prep-u!
	if countingEmb.calls != 1 {
		t.Fatalf("upstream embedder calls = %d, want 1", countingEmb.calls)
	}
	uPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-prep-u", Limit: 20})
	if err != nil || len(uPage.Records) != 0 {
		t.Fatalf("owner-prep-u attributed usage after paused-prep purge: %+v err=%v", uPage, err)
	}
	var uRecs, uScopes, uVecs, uReady int
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM embedding_usage_records WHERE owner_id = 'owner-prep-u'`).Scan(&uRecs); err != nil || uRecs != 0 {
		t.Fatalf("embedding_usage_records leaked owner-prep-u: count=%d err=%v", uRecs, err)
	}
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM embedding_usage_scopes WHERE owner_id = 'owner-prep-u'`).Scan(&uScopes); err != nil || uScopes != 0 {
		t.Fatalf("embedding_usage_scopes leaked owner-prep-u: count=%d err=%v", uScopes, err)
	}
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_captures WHERE owner_id = 'owner-prep-u'`).Scan(&uVecs); err != nil || uVecs != 0 {
		t.Fatalf("vec_captures leaked owner-prep-u: count=%d err=%v", uVecs, err)
	}
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM capture_readiness WHERE owner_id = 'owner-prep-u'`).Scan(&uReady); err != nil || uReady != 0 {
		t.Fatalf("capture_readiness leaked owner-prep-u: count=%d err=%v", uReady, err)
	}

	// Kept co-batched owner MUST still be embedded and attributed cleanly!
	kPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-prep-keep", Limit: 20})
	if err != nil || len(kPage.Records) != 1 || kPage.Records[0].ItemCount != 1 {
		t.Fatalf("owner-prep-keep usage missing or wrong: %+v err=%v", kPage, err)
	}
	var keptVec int
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_captures WHERE capture_id = ?`, keptObj.CanonicalID).Scan(&keptVec); err != nil || keptVec != 1 {
		t.Fatalf("owner-prep-keep missing vec_captures row: count=%d err=%v", keptVec, err)
	}
}

func TestEmbeddingUsageExplicitEndAfterRepeatedSnapshots(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 29, 20, 0, 0, 0, time.UTC)
	clock := setTestClock(f.store, now)
	for i := range 2 {
		*clock = now.Add(time.Duration(i) * time.Microsecond)
		if _, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{}); err != nil {
			t.Fatal(err)
		}
	}
	// Establish a later logical floor, then simulate a backwards clock.
	*clock = now
	if _, err := f.store.embedWithUsage(ctx, f.emb, embedCallOpts{
		Shape: "bounded", Caller: "test", Unit: EmbedderUnitBulk, Attempt: 1,
	}, []string{"at the excluded endpoint"}); err != nil {
		t.Fatal(err)
	}
	end := now.Add(2 * time.Microsecond)
	page, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Until: end})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Records) != 0 || page.SnapshotUntil == nil || !page.SnapshotUntil.Equal(end) || page.CoverageComplete {
		t.Fatalf("rows=%d snapshot=%v complete=%v", len(page.Records), page.SnapshotUntil, page.CoverageComplete)
	}
}

// An export with no intervening event must not move time forward. Its own
// returned bound must be reusable without changing the completeness verdict.
func TestEmbeddingUsageSnapshotDoesNotAdvanceOnRead(t *testing.T) {
	s := &Store{}
	now := time.Date(2026, 12, 30, 4, 36, 0, 0, time.UTC)
	setTestClock(s, now)
	first, open, _ := s.snapshotUsageExport(time.Time{})
	if open {
		t.Fatal("initial export incomplete")
	}
	for range 5 {
		next, open, _ := s.snapshotUsageExport(time.Time{})
		if !first.Equal(next) || open {
			t.Errorf("read moved bound %v to %v open=%v", first, next, open)
		}
		repeated, open, _ := s.snapshotUsageExport(next)
		if !repeated.Equal(next) || open {
			t.Fatalf("cannot reuse returned bound %v open=%v", next, open)
		}
	}
}

func TestEmbeddingUsageMissingScopeTableRefusesCoverage(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	if err := f.store.ensureEmbeddingUsageTable(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().ExecContext(ctx, "ALTER TABLE embedding_usage_scopes RENAME TO unavailable_scopes"); err != nil {
		t.Fatal(err)
	}
	page, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner"})
	if err == nil || page.CoverageComplete {
		t.Fatalf("missing scope ledger returned complete=%t err=%v", page.CoverageComplete, err)
	}
}

func TestEmbeddingUsagePreBootWindow(t *testing.T) {
	before := time.Now().UTC().Add(-time.Hour)
	f := newVecFixture(t)
	for _, since := range []time.Time{{}, before} {
		p, err := f.store.ListEmbeddingUsage(context.Background(), EmbeddingUsageQuery{Since: since})
		if err != nil {
			t.Fatal(err)
		}
		if p.CoverageComplete || p.CoverageReason != "before_writer_start" {
			t.Errorf("unproved coverage complete=%v reason=%q", p.CoverageComplete, p.CoverageReason)
		}
	}
	h := NewHandler(f.svc)
	for _, suffix := range []string{"", "&limit=1"} {
		req := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson"+suffix, nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("X-Internal-Caller", "true")
		rr := httptest.NewRecorder()
		h.HandleEmbeddingUsage(rr, req)
		res := rr.Result()
		hdr := res.Header
		if suffix == "" {
			hdr = res.Trailer
		}
		if res.StatusCode != 200 || hdr.Get("X-Stream-Status") != "incomplete" || hdr.Get("X-Stream-Error") != "before_writer_start" {
			t.Errorf("unproved stream %q status %d %q", suffix, res.StatusCode, hdr.Get("X-Stream-Status"))
		}
	}
}

func TestEmbeddingUsageCoverageInterval(t *testing.T) {
	f := newVecFixture(t)
	start := f.store.usageStartedAt
	if start.IsZero() {
		t.Fatal("missing writer start")
	}
	now := start.Add(time.Minute)
	f.store.nowFn = func() time.Time { return now }
	h := NewHandler(f.svc)
	for _, tc := range []struct {
		name         string
		since, until time.Time
		code         int
		complete     bool
	}{
		{"from_start", start, now, 200, true},
		{"equal", start, start, 400, false},
		{"inverted", now, start, 400, false},
		{"future", now.Add(time.Hour), time.Time{}, 200, false},
		{"future_pair", now.Add(time.Hour), now.Add(2 * time.Hour), 200, false},
		{"at_watermark", now.Add(time.Microsecond), time.Time{}, 200, false},
		{"submicrosecond", start.Add(1), start.Add(2), 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := f.store.ListEmbeddingUsage(context.Background(), EmbeddingUsageQuery{Since: tc.since, Until: tc.until})
			if (err != nil) != (tc.code == 400) || p.CoverageComplete != tc.complete {
				t.Errorf("direct complete=%v err=%v", p.CoverageComplete, err)
			}
			reason := ""
			if tc.code == 200 {
				if !tc.complete {
					reason = "window_not_closed"
				}
				if p.CoverageReason != reason || p.CoverageScope != "writer_instance" || !p.CoverageSince.Equal(start) {
					t.Errorf("direct scope=%q since=%v reason=%q", p.CoverageScope, p.CoverageSince, p.CoverageReason)
				}
			}
			path := EmbeddingUsagePath + "?since=" + tc.since.Format(time.RFC3339Nano)
			if !tc.until.IsZero() {
				path += "&until=" + tc.until.Format(time.RFC3339Nano)
			}
			for _, suffix := range []string{"", "&format=ndjson", "&format=ndjson&limit=1"} {
				req := httptest.NewRequest(http.MethodGet, path+suffix, nil)
				req.RemoteAddr = "127.0.0.1:40000"
				req.Header.Set("X-Internal-Caller", "true")
				rr := httptest.NewRecorder()
				h.HandleEmbeddingUsage(rr, req)
				res := rr.Result()
				if res.StatusCode != tc.code {
					t.Errorf("%q status %d want %d", suffix, res.StatusCode, tc.code)
					continue
				}
				if tc.code == 400 {
					continue
				}
				if suffix == "" {
					var body struct {
						Reason           string    `json:"coverage_reason"`
						CoverageComplete bool      `json:"coverage_complete"`
						Scope            string    `json:"coverage_scope"`
						Since            time.Time `json:"coverage_since"`
					}
					if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil || body.Reason != reason || body.CoverageComplete != tc.complete || body.Scope != "writer_instance" || !body.Since.Equal(start) {
						t.Errorf("JSON coverage %+v err=%v", body, err)
					}
					continue
				}
				hdr := res.Header
				if suffix == "&format=ndjson" {
					hdr = res.Trailer
				}
				want := "incomplete"
				if tc.complete {
					want = "complete"
				}
				if hdr.Get("X-Stream-Error") != reason || hdr.Get("X-Stream-Status") != want || res.Header.Get("X-Coverage-Since") != start.Format(time.RFC3339Nano) || res.Header.Get("X-Coverage-Scope") != "writer_instance" {
					t.Errorf("%q coverage status %q scope %q", suffix, hdr.Get("X-Stream-Status"), res.Header.Get("X-Coverage-Scope"))
				}
			}
		})
	}
}

func TestEmbeddingUsageExplicitBounds(t *testing.T) {
	f := newVecFixture(t)
	h := NewHandler(f.svc)
	start := f.store.usageStartedAt.Format(time.RFC3339Nano)
	for _, bounds := range []string{"until=%zz", "since=" + start + "&until=0001-01-01T00:00:00Z", "since=0001-01-01T00:00:00Z", "until=", "since=", "until=" + start + "&until=" + start, "since=" + start + "&since=" + start} {
		for _, suffix := range []string{"", "&format=ndjson", "&format=ndjson&limit=1"} {
			r := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?"+bounds+suffix, nil)
			r.RemoteAddr = "127.0.0.1:40000"
			r.Header.Set("X-Internal-Caller", "true")
			w := httptest.NewRecorder()
			h.HandleEmbeddingUsage(w, r)
			if w.Code != 400 {
				t.Errorf("%s%s got %d, want 400", bounds, suffix, w.Code)
			}
		}
	}
}
