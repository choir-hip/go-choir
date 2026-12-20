package gateway

// K20 station C1, gateway hook: the shadow meter observes a served model call
// and nothing else. Failure list (written before the hook):
//
//  1. a stalled or failing shadow store changes a call's status, body or latency;
//  2. a panicking sink fails the call;
//  3. the hook emits no event, or the wrong tokens, for a streamed call;
//  4. an event carries any of the prompt or the answer;
//  5. a call that failed upstream is metered as served.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/shadowmeter"
)

type captureSink struct {
	mu     sync.Mutex
	events []shadowmeter.Event
}

func (c *captureSink) Emit(e shadowmeter.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func (c *captureSink) all() []shadowmeter.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]shadowmeter.Event(nil), c.events...)
}

type panicSink struct{}

func (panicSink) Emit(shadowmeter.Event) { panic("shadow sink exploded") }

// stalledStore never answers a write until released.
type stalledStore struct{ release chan struct{} }

func (s stalledStore) WriteBatch(ctx context.Context, _ []shadowmeter.Event) error {
	select {
	case <-s.release:
	case <-ctx.Done():
	}
	return errors.New("store unavailable")
}

func meteredHandler(t *testing.T, sink shadowmeter.Sink) (*Handler, string) {
	t.Helper()
	h, reg, mp := setupHandler(t)
	mp.response.Usage = provider.Usage{InputTokens: 910, OutputTokens: 9, CachedInputTokens: 600}
	mp.response.Text = "the answer text"
	if sink != nil {
		h.SetShadowMeter(sink)
	}
	cred, err := reg.IssueCredential("computer-meter")
	if err != nil {
		t.Fatal(err)
	}
	return h, cred.RawToken
}

func callInference(h *Handler, token string, stream bool) *httptest.ResponseRecorder {
	body := `{"messages":[{"role":"user","content":[{"type":"text","text":"a private prompt about my health"}]}],"stream":false}`
	if stream {
		body = strings.Replace(body, `"stream":false`, `"stream":true`, 1)
	}
	req := httptest.NewRequest(http.MethodPost, "/provider/v1/inference", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.HandleInference(w, req)
	return w
}

func TestShadowMeterEmitsOneEventForAServedCall(t *testing.T) {
	sink := &captureSink{}
	h, token := meteredHandler(t, sink)
	if w := callInference(h, token, false); w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	evs := sink.all()
	if len(evs) != 1 {
		t.Fatalf("events = %+v", evs)
	}
	e := evs[0]
	if e.Kind != shadowmeter.KindGatewayTokens || e.Subject != "computer-meter" || e.Provider != "bedrock" ||
		e.Model != "claude-sonnet" || e.InputTokens != 910 || e.OutputTokens != 9 || e.CachedTokens != 600 {
		t.Fatalf("event = %+v", e)
	}
	// Failure 4: nothing of the prompt or the answer is in the event.
	raw, _ := json.Marshal(e)
	for _, private := range []string{"private prompt", "health", "the answer text"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("event carries %q: %s", private, raw)
		}
	}
}

func TestShadowMeterEmitsForAStreamedCall(t *testing.T) {
	sink := &captureSink{}
	h, token := meteredHandler(t, sink)
	if w := callInference(h, token, true); w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	evs := sink.all()
	if len(evs) != 1 || evs[0].InputTokens != 910 || evs[0].OutputTokens != 9 {
		t.Fatalf("events = %+v", evs)
	}
}

func TestShadowMeterIgnoresAFailedCall(t *testing.T) {
	sink := &captureSink{}
	h, token := meteredHandler(t, sink)
	h.provider.(*mockProvider).err = errors.New("upstream down")
	if w := callInference(h, token, false); w.Code == http.StatusOK {
		t.Fatalf("expected a failure, got %d", w.Code)
	}
	if evs := sink.all(); len(evs) != 0 {
		t.Fatalf("a failed call was metered: %+v", evs)
	}
}

// Failures 1 and 2: the answer is the same, with or without a working meter.
func TestShadowMeterFailureChangesNothingForTheCaller(t *testing.T) {
	bare, bareToken := meteredHandler(t, nil)
	want := callInference(bare, bareToken, false)

	release := make(chan struct{})
	defer close(release)
	opts := shadowmeter.SpoolOptions{Buffer: 8, MaxPending: 8, FlushInterval: time.Millisecond, WriteTimeout: time.Hour, Logf: func(string, ...any) {}}
	stalled := shadowmeter.NewSpool(opts)
	stalled.SetStore(stalledStore{release: release})
	closeCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	defer stalled.Close(closeCtx)

	for name, sink := range map[string]shadowmeter.Sink{
		"stalled store (spool full)": stalled,
		"panicking sink":             panicSink{},
		"nil spool":                  (*shadowmeter.Spool)(nil),
	} {
		t.Run(name, func(t *testing.T) {
			h, token := meteredHandler(t, sink)
			start := time.Now()
			for i := 0; i < 300; i++ { // far past the spool's capacity
				got := callInference(h, token, i%2 == 0)
				if got.Code != want.Code {
					t.Fatalf("call %d: status %d, want %d", i, got.Code, want.Code)
				}
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Fatalf("300 calls took %s with a failing meter", d)
			}
			got := callInference(h, token, false)
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("response changed:\n got %d %s\nwant %d %s", got.Code, got.Body.String(), want.Code, want.Body.String())
			}
		})
	}
}
