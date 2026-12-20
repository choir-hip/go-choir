package shadowmeter

import (
	"strings"
	"testing"
)

// Failure 8: shadow totals are checked against the gateway's own inference
// log, and a disagreement is named, not hidden.

func TestParseInferenceLine(t *testing.T) {
	line := "2026/12/20 10:00:00 gateway: inference succeeded for autoputer vm-1 (provider=bedrock tokens=910+9 cached=600 text_len=2 cache_write=300 cache_write_1h=200 model=us.anthropic.claude-haiku-5-5)"
	c, ok := ParseInferenceLine(line)
	if !ok || c.Subject != "vm-1" || c.Provider != "bedrock" || c.InputTokens != 910 || c.OutputTokens != 9 || c.CachedTokens != 600 || c.Model != "us.anthropic.claude-haiku-5-5" {
		t.Fatalf("parsed %+v ok=%v", c, ok)
	}
	line = "gateway: streaming inference succeeded for autoputer vm-2 (provider=river tokens=5+1 cached=0 text_len=0 cache_write=0 cache_write_1h=0 model=m)"
	if c, ok = ParseInferenceLine(line); !ok || c.Provider != "river" || c.InputTokens != 5 {
		t.Fatalf("streaming line parsed %+v ok=%v", c, ok)
	}
	for _, bad := range []string{"", "gateway: inference request from autoputer vm-1 (provider=x)", "gateway: inference succeeded for autoputer vm-1 (provider=x tokens=a+b cached=c)"} {
		if _, ok := ParseInferenceLine(bad); ok {
			t.Errorf("parsed %q", bad)
		}
	}
}

func gw(provider, model string, calls, in, out, cached int64) Total {
	return Total{Kind: KindGatewayTokens, Provider: provider, Model: model, Calls: calls, InputTokens: in, OutputTokens: out, CachedTokens: cached}
}

func TestReconcileAgreesWithinTolerance(t *testing.T) {
	shadow := []Total{gw("bedrock", "m1", 1000, 500000, 50000, 200000), gw("river", "m2", 10, 1000, 100, 0)}
	log := []Total{gw("bedrock", "m1", 1002, 501000, 50100, 200400), gw("river", "m2", 10, 1000, 100, 0)}
	rec := Reconcile(shadow, log, 0.01)
	if !rec.OK {
		t.Fatalf("within 1%% but not OK:\n%s", rec.Text())
	}
	if rec.Shadow.Calls != 1010 || rec.Log.Calls != 1012 {
		t.Fatalf("totals = %+v / %+v", rec.Shadow, rec.Log)
	}
}

func TestReconcileNamesTheDisagreement(t *testing.T) {
	shadow := []Total{gw("bedrock", "m1", 800, 400000, 40000, 0)}
	log := []Total{gw("bedrock", "m1", 1000, 500000, 50000, 0), gw("river", "m2", 5, 50, 5, 0)}
	rec := Reconcile(shadow, log, 0.01)
	if rec.OK {
		t.Fatal("a 20% gap reconciled")
	}
	text := rec.Text()
	for _, want := range []string{"bedrock", "river", "MISMATCH"} {
		if !strings.Contains(text, want) {
			t.Errorf("report does not say %q:\n%s", want, text)
		}
	}
	// A provider only the log knows is a mismatch with shadow zero.
	var found bool
	for _, row := range rec.Rows {
		if row.Provider == "river" && row.Shadow.Calls == 0 && row.Log.Calls == 5 && !row.OK {
			found = true
		}
	}
	if !found {
		t.Fatalf("rows = %+v", rec.Rows)
	}
}

func TestReconcileEmptyBothSidesIsNotASilentPass(t *testing.T) {
	rec := Reconcile(nil, nil, 0.01)
	if rec.OK {
		t.Fatal("two empty sides reconciled: an unobserved window proves nothing")
	}
	if !strings.Contains(rec.Text(), "no gateway calls") {
		t.Fatalf("text = %s", rec.Text())
	}
}

func TestSumLogCalls(t *testing.T) {
	calls := []LogCall{
		{Provider: "bedrock", Model: "m1", InputTokens: 10, OutputTokens: 1, CachedTokens: 2},
		{Provider: "bedrock", Model: "m1", InputTokens: 20, OutputTokens: 2},
		{Provider: "river", Model: "m2", InputTokens: 5},
	}
	tot := SumLogCalls(calls)
	if len(tot) != 2 || tot[0].Provider != "bedrock" || tot[0].Calls != 2 || tot[0].InputTokens != 30 || tot[0].CachedTokens != 2 {
		t.Fatalf("totals = %+v", tot)
	}
}
