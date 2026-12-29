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

func TestEmbeddingUsageMixedOwnerPartitionPurgeRetryScopeAndUnconfiguredConsistency(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 17, 15, 0, 0, time.UTC)
	setTestClock(f.store, t0)

	// 1. Worker pass with captures from two distinct owners MUST partition batches
	// by (owner_id, computer_id) so every capture usage record is attributable and
	// purged cleanly on account deletion without cross-owner leakage.
	f.capture(t, "owner-a", "comp-a", "mix-a", "Title A", "normal body alpha", t0, false)
	f.capture(t, "owner-b", "comp-b", "mix-b", "Title B", "MIXED_REFUSE_MARKER oversized beta", t0, false)
	f.store.SetEmbedder(&refuseOnceEmbedder{
		inner: f.emb, match: "MIXED_REFUSE_MARKER", errCode: 500, errMsg: "input (3000 tokens) is too large to process",
	})
	f.pass(t)

	page, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "capture", Limit: 20})
	if err != nil {
		t.Fatalf("ListEmbeddingUsage: %v", err)
	}
	if len(page.Records) < 2 {
		t.Fatalf("records = %d, want >= 2: %+v", len(page.Records), page.Records)
	}
	ownerCounts := map[string]int{}
	for _, r := range page.Records {
		if r.OwnerID == "" || r.ComputerID == "" {
			t.Fatalf("capture worker emitted unattributed mixed-owner row: %+v", r)
		}
		ownerCounts[r.OwnerID+":"+r.ComputerID]++
	}
	if ownerCounts["owner-a:comp-a"] != 1 || ownerCounts["owner-b:comp-b"] < 1 {
		t.Fatalf("partitioned owner counts = %v, want owner-a:comp-a=1 and owner-b:comp-b>=1", ownerCounts)
	}
	totalBeforePurge := len(page.Records)

	// Purge owner-a: every owner-a capture usage row is scrubbed (0 owner-a rows left),
	// host total count is preserved, and owner-b rows remain intact.
	if _, err := f.svc.PurgeAccountData(ctx, "owner-a", []string{"comp-a"}, t0.Add(-96*time.Hour), t0.Add(time.Hour)); err != nil {
		t.Fatalf("PurgeAccountData(owner-a): %v", err)
	}
	ownerAPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-a", Limit: 20})
	if err != nil || len(ownerAPage.Records) != 0 {
		t.Fatalf("owner-a rows remained after purge: page=%+v err=%v", ownerAPage, err)
	}
	ownerBPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{OwnerID: "owner-b", Limit: 20})
	if err != nil || len(ownerBPage.Records) != ownerCounts["owner-b:comp-b"] {
		t.Fatalf("owner-b rows disturbed by owner-a purge: got=%d want=%d err=%v", len(ownerBPage.Records), ownerCounts["owner-b:comp-b"], err)
	}
	allAfterPurge, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "capture", Limit: 20})
	if err != nil || len(allAfterPurge.Records) != totalBeforePurge {
		t.Fatalf("host total capture usage rows changed on purge: got=%d want=%d err=%v", len(allAfterPurge.Records), totalBeforePurge, err)
	}

	// 2. Direct embedInputsBetweenWith call with mixed ItemScopes MUST keep
	// attempt=1 unscoped and preserve per-item (OwnerID, ComputerID) on attempt=2 retries.
	f.store.SetEmbedder(&refuseOnceEmbedder{
		inner: f.emb, match: "DIRECT_MIX_REFUSE", errCode: 500, errMsg: "input (3000 tokens) is too large to process",
	})
	if _, _, _, err := f.svc.embedInputsBetweenWith(ctx, embedCallOpts{
		Shape: "direct_mix", Caller: "test", Unit: EmbedderUnitBulk,
		ItemScopes: []embedItemScope{
			{OwnerID: "dir-a", ComputerID: "dc-a"},
			{OwnerID: "dir-b", ComputerID: "dc-b"},
		},
	}, []string{"ok text", "DIRECT_MIX_REFUSE"}, nil); err != nil {
		t.Fatalf("direct mixed embedInputsBetweenWith: %v", err)
	}
	mixPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "direct_mix", Limit: 20})
	if err != nil || len(mixPage.Records) != 3 {
		t.Fatalf("direct_mix records = %d, want 3: %+v err=%v", len(mixPage.Records), mixPage.Records, err)
	}
	retryOwners := map[string]string{}
	for _, r := range mixPage.Records {
		if r.Attempt == 1 {
			if r.OwnerID != "" || r.ComputerID != "" {
				t.Fatalf("mixed-owner batch attempt=1 should have empty scope, got (%q, %q)", r.OwnerID, r.ComputerID)
			}
		} else if r.Attempt == 2 {
			if r.OwnerID == "" || r.ComputerID == "" {
				t.Fatalf("single-item retry attempt=2 lost scope: %+v", r)
			}
			retryOwners[r.OwnerID] = r.ComputerID
		}
	}
	if retryOwners["dir-a"] != "dc-a" || retryOwners["dir-b"] != "dc-b" {
		t.Fatalf("retry scopes = %v, want dir-a->dc-a and dir-b->dc-b", retryOwners)
	}

	// 3. Unconfigured embedder through embedInputsBetweenWith MUST record a durable failed/unconfigured row.
	f.store.SetEmbedder(nil)
	if _, _, _, err := f.svc.embedInputsBetweenWith(ctx, embedCallOpts{Shape: "unconf_worker", Caller: "worker_backfill"}, []string{"x"}, nil); !errors.Is(err, errEmbedderDown) {
		t.Fatalf("expected errEmbedderDown for nil embedder, got %v", err)
	}
	unconfPage, err := f.store.ListEmbeddingUsage(ctx, EmbeddingUsageQuery{Shape: "unconf_worker", Limit: 10})
	if err != nil || len(unconfPage.Records) != 1 || unconfPage.Records[0].Status != EmbedStatusFailed || unconfPage.Records[0].ErrorClass != "unconfigured" {
		t.Fatalf("unconfigured worker call not durably recorded: page=%+v err=%v", unconfPage, err)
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
		})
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
		u := EmbeddingUsagePath + "?format=ndjson&limit=1"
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

	fullReq := httptest.NewRequest(http.MethodGet, EmbeddingUsagePath+"?format=ndjson", nil)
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
	if _, err := f.store.corpus().ExecContext(ctx, `DROP TABLE embedding_usage_records`); err != nil {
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
}
