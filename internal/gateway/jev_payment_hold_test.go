package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The provider refused payment on 2026-11-28 from 14:23Z and the gateway sent
// about 3,800 more calls in five hours, each refused in 20 ms
// (docs/problems/model-credits-ran-out-and-the-callers-do-not-back-off-2026-11-28.md).
//
//	P1  a 402 that says the account has insufficient credits opens the hold,
//	    for exactly the transient base (not the hard one)
//	P2  while it is held no computer's call reaches the provider
//	P3  repeated refusals never hold longer than the transient cap
//	P4  after the hold, a call goes out; a success clears the hold and its strikes
//	P5  a 402 that names the request (too large for what is left) holds nothing:
//	    one caller's request must not close the provider for every computer
//	P6  the provider's wait-and-retry 402 (Retry-After) is the shared backoff, not the hold
type payStub struct {
	status     int
	body       string
	retryAfter string
	calls      int
}

func (c *payStub) RoundTrip(r *http.Request) (*http.Response, error) {
	c.calls++
	h := http.Header{}
	if c.retryAfter != "" {
		h.Set("Retry-After", c.retryAfter)
	}
	return &http.Response{StatusCode: c.status, Header: h, Body: io.NopCloser(strings.NewReader(c.body)), Request: r}, nil
}

const outOfCredit = `{"error":{"message":"Insufficient credits. Add more using https://openrouter.ai/settings/credits","code":402}}`

func payTransport(t *testing.T, stub *payStub, now *time.Time) (*JevTransport, JudgmentRequest) {
	t.Helper()
	tr := &JevTransport{enabled: true, apiKey: "k", httpClient: &http.Client{Transport: stub},
		receipts: newJevReceiptWriter(filepath.Join(t.TempDir(), "r.jsonl")), now: func() time.Time { return *now }}
	return tr, JudgmentRequest{State: json.RawMessage(`{"a":1}`), Questions: map[string]json.RawMessage{"q": json.RawMessage(`{"type":"choice","choices":["a","b"]}`)}}
}

func TestJevTransportOutOfCreditOpensTheShortHold(t *testing.T) {
	now := time.Date(2026, 11, 28, 14, 23, 52, 0, time.UTC)
	stub := &payStub{status: http.StatusPaymentRequired, body: outOfCredit}
	tr, req := payTransport(t, stub, &now)

	if _, err := tr.Decide(context.Background(), "c", req); err == nil {
		t.Fatal("a 402 should fail the call")
	}
	if got := tr.hold.heldUntil(now).Sub(now); got != upstreamTransientBase {
		t.Fatalf("P1: the first refusal holds for %s, want the transient base %s", got, upstreamTransientBase)
	}
	for _, computer := range []string{"c", "another"} {
		_, err := tr.Decide(context.Background(), computer, req)
		var held *upstreamHeldError
		if !errors.As(err, &held) {
			t.Fatalf("P2: %s's call while held = %v, want the hold's answer", computer, err)
		}
	}
	if stub.calls != 1 {
		t.Fatalf("P2: %d calls reached the provider, want 1", stub.calls)
	}

	for i := 0; i < 12; i++ { // each time the hold ends, one more refusal
		now = tr.hold.heldUntil(now).Add(time.Second)
		before := stub.calls
		_, _ = tr.Decide(context.Background(), "c", req)
		if stub.calls != before+1 {
			t.Fatalf("P4: after the hold ended the call did not go out (round %d)", i)
		}
		if got := tr.hold.heldUntil(now).Sub(now); got > upstreamTransientCap {
			t.Fatalf("P3: refusal %d holds for %s, over the transient cap %s", i+2, got, upstreamTransientCap)
		}
	}
	if got := tr.hold.heldUntil(now).Sub(now); got != upstreamTransientCap {
		t.Fatalf("P3: after many refusals the hold is %s, want the cap %s", got, upstreamTransientCap)
	}

	now = tr.hold.heldUntil(now).Add(time.Second)
	tr.hold.succeed() // what call does on a 2xx (jev.go: t.hold.succeed())
	stub.body = outOfCredit
	if _, err := tr.Decide(context.Background(), "c", req); err == nil {
		t.Fatal("a 402 should fail the call")
	}
	if got := tr.hold.heldUntil(now).Sub(now); got != upstreamTransientBase {
		t.Fatalf("P4: after a success the next refusal holds for %s, want the base %s again", got, upstreamTransientBase)
	}
}

// The provider's own page words the account-wide refusal differently from the
// message seen in production; both are held.
func TestJevTransportTheDocumentedOutOfCreditWordingIsHeld(t *testing.T) {
	now := time.Date(2026, 11, 28, 14, 23, 52, 0, time.UTC)
	stub := &payStub{status: http.StatusPaymentRequired, body: `{"error":{"message":"Your account or API key has insufficient credits. Add more credits and retry the request."}}`}
	tr, req := payTransport(t, stub, &now)
	_, _ = tr.Decide(context.Background(), "c", req)
	if got := tr.hold.heldUntil(now).Sub(now); got != upstreamTransientBase {
		t.Fatalf("the documented wording holds for %s, want %s", got, upstreamTransientBase)
	}
}

func TestJevTransport402ThatNamesTheRequestHoldsNothing(t *testing.T) {
	now := time.Date(2026, 11, 28, 14, 23, 52, 0, time.UTC)
	for _, body := range []string{
		`{"error":{"message":"This request requires more credits, or fewer max_tokens. You requested up to 8000 tokens, but can only afford 512."}}`,
		`{"error":{"message":"Payment required"}}`,
		`not json`,
	} {
		stub := &payStub{status: http.StatusPaymentRequired, body: body}
		tr, req := payTransport(t, stub, &now)
		if _, err := tr.Decide(context.Background(), "big", req); err == nil {
			t.Fatal("a 402 should fail the call")
		}
		if !tr.hold.heldUntil(now).IsZero() {
			t.Fatalf("P5: a 402 saying %q opened the shared hold", body)
		}
		if _, _ = tr.Decide(context.Background(), "small", req); stub.calls != 2 {
			t.Fatalf("P5: another computer's call did not go out after %q (%d calls)", body, stub.calls)
		}
	}
}

func TestJevTransport402WithRetryAfterIsTheSharedBackoff(t *testing.T) {
	now := time.Now()
	stub := &payStub{status: http.StatusPaymentRequired, body: outOfCredit, retryAfter: "7"}
	tr, req := payTransport(t, stub, &now)
	if _, err := tr.Decide(context.Background(), "c", req); err == nil {
		t.Fatal("a 402 should fail the call")
	}
	if !tr.hold.heldUntil(now).IsZero() {
		t.Fatal("P6: a wait-and-retry 402 opened the hold")
	}
	l := tr.limit()
	l.mu.Lock()
	remaining := l.backoffUntil.Sub(now)
	l.mu.Unlock()
	if remaining < 5*time.Second || remaining > 8*time.Second {
		t.Fatalf("P6: the shared backoff is %s, want about the provider's 7 s", remaining)
	}
}
