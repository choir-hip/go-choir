package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/shadowmeter"
)

type testImageProvider struct{ calls int }

func (*testImageProvider) Name() string { return "openrouter" }
func (*testImageProvider) IsReal() bool { return true }
func (p *testImageProvider) Generate(context.Context, provider.ImageGenRequest) (*provider.ImageGenResult, error) {
	p.calls++
	return &provider.ImageGenResult{Data: []byte{0xff, 0xd8, 0xff}, MediaType: "image/jpeg", Provider: p.Name(), Model: "editorial-test"}, nil
}

func TestHostImageGenerationAdmissionAndSpend(t *testing.T) {
	token := strings.Repeat("a", 32)
	t.Cleanup(hostauth.SetForTesting(hostauth.ModeEnforce, token))
	h := &Handler{}
	call := func(credential, caller string) int {
		r := httptest.NewRequest(http.MethodPost, provider.HostImageGenerationPath, strings.NewReader(`{"prompt":"An abstract illustration","width":1024,"height":1024}`))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set(hostauth.MarkerHeader, "true")
		r.Header.Set(hostauth.Header, credential)
		r.Header.Set(hostCallerHeader, caller)
		w := httptest.NewRecorder()
		hostauth.Middleware(http.HandlerFunc(h.HandleHostImageGeneration)).ServeHTTP(w, r)
		return w.Code
	}
	p := &testImageProvider{}
	h.paidSpend = newPaidSpendFromGetenv(func(key string) string {
		if key == "GATEWAY_PAID_BUDGET_OPENROUTER_USD" {
			return "0.10"
		}
		return ""
	})
	for _, tc := range []struct {
		token, caller string
		status        int
	}{
		{"wrong", provider.ImageCorpusCaller, 403}, {token, "other", 403},
		{token, provider.ImageCorpusCaller, 503},
	} {
		if got := call(tc.token, tc.caller); got != tc.status {
			t.Fatalf("status %d, want %d", got, tc.status)
		}
	}
	h.SetImageProvider(p, "editorial-test")
	if got := call(token, provider.ImageCorpusCaller); got != 200 {
		t.Fatalf("generation returned %d", got)
	}
	if got := call(token, provider.ImageCorpusCaller); got != 429 || p.calls != 1 {
		t.Fatalf("budget refusal returned %d after %d provider calls", got, p.calls)
	}
}

func TestHostImageGenerationDefaultDailyBudget(t *testing.T) {
	spend := newPaidSpendFromGetenv(func(string) string { return "" })
	cost := 5.0
	spend.recordImage("openrouter", "host:"+provider.ImageCorpusCaller, "editorial-test", provider.Usage{}, &cost)
	if err := spend.Refusal("openrouter", "editorial-test"); err == nil {
		t.Fatal("default OpenRouter daily budget did not refuse after $5")
	}
	inner, err := provider.NewOpenRouterProvider(provider.OpenRouterConfig{APIKey: "test-key", ModelID: "test-model"})
	if err != nil {
		t.Fatal(err)
	}
	chat := &paidSpendProvider{inner: inner, spend: spend}
	if err := chat.refusal("thinkingmachines/inkling-2-small:free"); err != nil {
		t.Fatalf("free OpenRouter chat was refused after image spend: %v", err)
	}
}

type stubNamedImageProvider struct {
	name  string
	model string
	err   error
	calls int
	usage provider.Usage
}

func (p *stubNamedImageProvider) Name() string { return p.name }
func (*stubNamedImageProvider) IsReal() bool   { return true }
func (p *stubNamedImageProvider) Generate(_ context.Context, req provider.ImageGenRequest) (*provider.ImageGenResult, error) {
	p.calls++
	if p.err != nil {
		return nil, p.err
	}
	model := p.model
	if req.Model != "" {
		model = req.Model
	}
	return &provider.ImageGenResult{
		Data:      []byte{0xff, 0xd8, 0xff},
		MediaType: "image/jpeg",
		Provider:  p.name,
		Model:     model,
		Usage:     p.usage,
	}, nil
}

type captureShadowSink struct {
	events []shadowmeter.Event
}

func (s *captureShadowSink) Emit(e shadowmeter.Event) { s.events = append(s.events, e) }

func TestHostImageGenerationPoolBudgetSkipFailoverAndShadowMeter(t *testing.T) {
	token := strings.Repeat("b", 32)
	t.Cleanup(hostauth.SetForTesting(hostauth.ModeEnforce, token))
	call := func(h *Handler) int {
		r := httptest.NewRequest(http.MethodPost, provider.HostImageGenerationPath, strings.NewReader(`{"prompt":"Editorial illustration","width":1024,"height":1024}`))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set(hostauth.MarkerHeader, "true")
		r.Header.Set(hostauth.Header, token)
		r.Header.Set(hostCallerHeader, provider.ImageCorpusCaller)
		w := httptest.NewRecorder()
		hostauth.Middleware(http.HandlerFunc(h.HandleHostImageGeneration)).ServeHTTP(w, r)
		return w.Code
	}

	// Primary chatgpt/gpt-6-luna succeeds and emits shadow meter event.
	primary := &stubNamedImageProvider{name: "chatgpt", model: "gpt-6-luna", usage: provider.Usage{InputTokens: 2000, OutputTokens: 100}}
	secondary := &stubNamedImageProvider{name: "openrouter", model: "editorial-fallback"}
	pool, err := provider.NewImageGenPool(
		provider.ImageGenPoolEntry{Provider: primary, Model: "gpt-6-luna"},
		provider.ImageGenPoolEntry{Provider: secondary, Model: "editorial-fallback"},
	)
	if err != nil {
		t.Fatal(err)
	}
	sink := &captureShadowSink{}
	h := &Handler{
		paidSpend: newPaidSpendFromGetenv(func(key string) string {
			if key == "GATEWAY_PAID_BUDGET_OPENROUTER_USD" {
				return "0.10"
			}
			return ""
		}),
	}
	h.SetShadowMeter(sink)
	h.SetImagePool(pool)

	if got := call(h); got != http.StatusOK {
		t.Fatalf("primary pool status = %d, want 200", got)
	}
	if primary.calls != 1 || secondary.calls != 0 {
		t.Fatalf("calls primary=%d secondary=%d, want 1/0", primary.calls, secondary.calls)
	}
	if len(sink.events) != 1 || sink.events[0].Provider != "chatgpt" || sink.events[0].Model != "gpt-6-luna" || sink.events[0].InputTokens != 2000 {
		t.Fatalf("shadow events = %+v", sink.events)
	}

	// Primary fails -> fails over to secondary (openrouter).
	primary.err = errors.New("upstream 503")
	if got := call(h); got != http.StatusOK {
		t.Fatalf("failover pool status = %d, want 200", got)
	}
	if primary.calls != 2 || secondary.calls != 1 {
		t.Fatalf("after failover calls primary=%d secondary=%d, want 2/1", primary.calls, secondary.calls)
	}

	// Now secondary is over its $0.10 budget and primary is still failing -> 502 (or 429 if all budget-refused).
	// Make primary also budget-refused via openrouter budget to verify all-budget-refused returns 429 without calling.
	h2 := &Handler{
		paidSpend: newPaidSpendFromGetenv(func(key string) string {
			if key == "GATEWAY_PAID_BUDGET_OPENROUTER_USD" {
				return "0.10"
			}
			return ""
		}),
	}
	cost := 0.20
	h2.paidSpend.recordImage("openrouter", "host:"+provider.ImageCorpusCaller, "m1", provider.Usage{}, &cost)
	onlyBudgeted := &stubNamedImageProvider{name: "openrouter", model: "m1"}
	pool2, _ := provider.NewImageGenPool(provider.ImageGenPoolEntry{Provider: onlyBudgeted, Model: "m1"})
	h2.SetImagePool(pool2)
	if got := call(h2); got != http.StatusTooManyRequests || onlyBudgeted.calls != 0 {
		t.Fatalf("all-budget-refused status=%d calls=%d, want 429/0", got, onlyBudgeted.calls)
	}
}
