package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/provider"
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
