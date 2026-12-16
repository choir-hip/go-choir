package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// K9 Station WM8: Owner-act opt-in consent on the tape, product_api block,
// opted-out personal computer silence, and opted-in zero-leakage submission.
func TestWMAnonAggregateConsentAndOptInSubmission(t *testing.T) {
	f := newSubCallFixture(t, nil)
	rt := f.rt
	h := NewAPIHandler(rt)
	owner := "owner-alice-personal"
	comp := rt.TextureComputerID()
	now := time.Date(2026, 12, 16, 15, 45, 12, 0, time.UTC)

	// Seed 6 settled non-private forecasts + canary strings in the computer's WM store.
	wm := rt.store.WorldMachine(owner, comp)
	ctx := wmKernelContext(context.Background())
	if err := wm.PutEntity(ctx, worldmachine.Entity{
		ID: "desk:lane-ci", Kind: worldmachine.EntityDesk, Label: "CI Beat", CreatedAt: now.Add(-24 * time.Hour),
	}); err != nil {
		t.Fatalf("PutEntity desk: %v", err)
	}
	if err := wm.PutEntity(ctx, worldmachine.Entity{
		ID: "entity:secret-person-alice", Kind: worldmachine.EntityPerson, Label: "Alice Secret Name", CreatedAt: now.Add(-24 * time.Hour),
	}); err != nil {
		t.Fatalf("PutEntity person: %v", err)
	}
	for i := 0; i < 6; i++ {
		fcID := "fc-ci-" + string(rune('a'+i))
		hTime := now.Add(-time.Duration(3+i) * time.Hour)
		if err := wm.Call(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID:             fcID,
				AuthorEntityID: "desk:lane-ci",
				Stroke:         worldmachine.StrokeForecast,
				Tense:          worldmachine.TenseForecast,
				BackingKind:    worldmachine.BackingClaim,
				CreatedAt:      hTime.Add(-2 * time.Hour),
				Horizon:        hTime,
				GraceBuffer:    time.Minute,
				JoinedEntities: []string{"entity:secret-person-alice"},
			},
			Payload: &worldmachine.EventPayload{
				Claim: &worldmachine.ClaimSpec{
					Probability: 0.8,
					Summary:     "PRIVATE-CANARY-ALICE-EMAIL alice@private.example",
					Horizon:     hTime,
					GraceBuffer: time.Minute,
				},
			},
		}); err != nil {
			t.Fatalf("Call %s: %v", fcID, err)
		}
		if _, err := wm.SettleAtHorizon(ctx, fcID, now); err != nil {
			t.Fatalf("SettleAtHorizon %s: %v", fcID, err)
		}
	}

	// 1. Unauthenticated request -> 401.
	unauthRec := httptest.NewRecorder()
	h.HandleWorldMachineAnonAggregateConsent(unauthRec, httptest.NewRequest(http.MethodGet, "/api/worldmachine/anon-aggregate-consent", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET = %d, want 401", unauthRec.Code)
	}

	// 2. Default state is opted_in: false, Cache-Control: no-store.
	getConsent := func() WMAnonAggregateConsent {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/worldmachine/anon-aggregate-consent", nil)
		req.Header.Set("X-Authenticated-User", owner)
		rec := httptest.NewRecorder()
		h.HandleWorldMachineAnonAggregateConsent(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET consent = %d %s", rec.Code, rec.Body)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
		}
		var out WMAnonAggregateConsent
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	initial := getConsent()
	if initial.OptedIn || initial.MinK != worldmachine.DefaultAnonAggregateMinK || initial.ComputerID != comp {
		t.Fatalf("initial consent = %+v, want opted_in=false min_k=5", initial)
	}

	// 3. Opted-out personal computer NEVER builds or transmits an aggregate report!
	var hits atomic.Int32
	var receivedBody []byte
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		receivedBody = buf.Bytes()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"accepted":true}`))
	}))
	defer target.Close()

	if rep, ok, err := rt.BuildOptInAnonAggregateReport(context.Background(), owner, comp, now); err != nil || ok || rep != nil {
		t.Fatalf("opted-out computer built report: rep=%+v ok=%v err=%v", rep, ok, err)
	}
	if rep, sent, err := rt.SubmitOptInAnonAggregate(context.Background(), owner, comp, target.URL, target.Client(), now); err != nil || sent || rep != nil {
		t.Fatalf("opted-out computer submitted report: rep=%+v sent=%v err=%v", rep, sent, err)
	}
	if hits.Load() != 0 {
		t.Fatalf("opted-out computer made %d network requests, want 0", hits.Load())
	}

	// 4. POST with min_k < 5 or unknown field MUST return 400.
	for name, body := range map[string]string{
		"min_k<5":       `{"min_k":4}`,
		"unknown_field": `{"min_k":5,"extra":"bad"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/worldmachine/anon-aggregate-consent", strings.NewReader(body))
		req.Header.Set("X-Authenticated-User", owner)
		rec := httptest.NewRecorder()
		h.HandleWorldMachineAnonAggregateConsent(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST %s = %d %s, want 400", name, rec.Code, rec.Body)
		}
	}

	// 5. Explicit owner POST opts in on the tape!
	postReq := httptest.NewRequest(http.MethodPost, "/api/worldmachine/anon-aggregate-consent", strings.NewReader(`{"min_k":5,"reason":"help calibrate Choir"}`))
	postReq.Header.Set("X-Authenticated-User", owner)
	postRec := httptest.NewRecorder()
	h.HandleWorldMachineAnonAggregateConsent(postRec, postReq)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST opt-in = %d %s", postRec.Code, postRec.Body)
	}
	optedIn := getConsent()
	if !optedIn.OptedIn || optedIn.MinK != 5 || optedIn.RecordID == "" {
		t.Fatalf("after opt-in = %+v", optedIn)
	}

	// 6. Opted-in computer builds and transmits a clean k-anonymous report with ZERO canaries!
	rep, sent, err := rt.SubmitOptInAnonAggregate(context.Background(), owner, comp, target.URL, target.Client(), now)
	if err != nil || !sent || rep == nil {
		t.Fatalf("opted-in submit = rep=%+v sent=%v err=%v", rep, sent, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 submission, got %d", hits.Load())
	}
	wire := string(receivedBody)
	for _, secret := range []string{owner, comp, "Alice", "alice@private.example", "PRIVATE-CANARY", "entity:secret-person-alice", "15:45"} {
		if strings.Contains(wire, secret) {
			t.Fatalf("LEAK DETECTED in submitted payload (%q): %s", secret, wire)
		}
	}

	// 7. Explicit owner DELETE opts back out on the tape -> stops emitting immediately!
	delReq := httptest.NewRequest(http.MethodDelete, "/api/worldmachine/anon-aggregate-consent?reason=no+longer+sharing", nil)
	delReq.Header.Set("X-Authenticated-User", owner)
	delRec := httptest.NewRecorder()
	h.HandleWorldMachineAnonAggregateConsent(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE opt-out = %d %s", delRec.Code, delRec.Body)
	}
	afterOptOut := getConsent()
	if afterOptOut.OptedIn {
		t.Fatalf("after DELETE opt-out still opted_in=true: %+v", afterOptOut)
	}
	if _, sentAgain, err := rt.SubmitOptInAnonAggregate(context.Background(), owner, comp, target.URL, target.Client(), now); err != nil || sentAgain {
		t.Fatalf("opted-out computer still submitted after DELETE: sent=%v err=%v", sentAgain, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected still 1 submission after opt-out, got %d", hits.Load())
	}

	// 8. Verify /api/worldmachine/anon-aggregate-consent is blocked from desk product_api.
	rtProd := &Runtime{}
	rtProd.SetProductAPIHandler(server.NewServer("wm-consent-product-api-test", "0"), "")
	if _, err := rtProd.productAPIRequest(context.Background(), owner, "", http.MethodGet, "/api/worldmachine/anon-aggregate-consent", nil); err == nil || !strings.Contains(err.Error(), "refuses non-product route") {
		t.Fatalf("product_api /api/worldmachine/anon-aggregate-consent error = %v, want refuses non-product route", err)
	}
	if _, err := rtProd.productAPIRequest(context.Background(), owner, "", http.MethodPost, "/api/worldmachine/anon-aggregate-consent", nil); err == nil || !strings.Contains(err.Error(), "refuses non-product route") {
		t.Fatalf("product_api POST /api/worldmachine/anon-aggregate-consent error = %v, want refuses non-product route", err)
	}
}
