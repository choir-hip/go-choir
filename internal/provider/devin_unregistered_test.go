package provider

import "testing"

// The gateway never registers Devin (owner 2026-12-10: "yes, please do remove
// the devin lane from the paper catalogue"). The paper ran on one person's
// Devin session and the vendor blocked the account on 2026-12-08, so a
// credential still present in a host's environment must reach nothing.
// Ways this could fail: ResolveAll registers Devin when DEVIN_API_KEY is
// set, as it did; or the check passes only because no provider registers at
// all, which the Synthetic control below rules out.
func TestResolveAllNeverRegistersDevinEvenWithItsKey(t *testing.T) {
	t.Setenv("DEVIN_API_KEY", "session-token-for-test")
	t.Setenv("DEVIN_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("SYNTHETIC_API_KEY", "synthetic-key-for-test")
	mp := ResolveAll(ProviderConfig{SyntheticModels: []string{"hf:deepseek-ai/DeepSeek-V4.1-Flash-1017"}})
	if mp.Get("devin") != nil {
		t.Fatal("ResolveAll registered devin")
	}
	for _, name := range mp.Names() {
		if name == "devin" {
			t.Fatal("devin is among the registered provider names")
		}
	}
	if mp.Get("synthetic") == nil {
		t.Fatal("control: synthetic did not register, so the check above proves nothing")
	}
}
