package gateway

// K20 station C1 acceptance, locally: the shadow table, filled by the real
// handler through the real spool into a real database, reconciles with the
// gateway's own inference log within tolerance, and the table holds counts and
// identifiers only.

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/shadowmeter"
)

func TestShadowTotalsReconcileWithTheGatewayInferenceLog(t *testing.T) {
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	store := shadowmeter.NewPGStore(db)
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	spool := shadowmeter.NewSpool(shadowmeter.SpoolOptions{FlushInterval: 5 * time.Millisecond, Logf: func(string, ...any) {}})
	spool.SetStore(store)

	var logBuf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(prev)

	h, token := meteredHandler(t, spool)
	mp := h.provider.(*mockProvider)
	started := time.Now().UTC().Add(-time.Minute)
	const calls = 40
	for i := 0; i < calls; i++ {
		// Vary the usage so a sum that matched by accident would not.
		mp.mu.Lock()
		mp.response = &provider.LLMResponse{ID: "r", Text: "x", Model: "claude-sonnet", ProviderName: "bedrock",
			Usage: provider.Usage{InputTokens: 100 + i, OutputTokens: 5 + i%7, CachedInputTokens: i * 3}}
		mp.mu.Unlock()
		if w := callInference(h, token, i%3 == 0); w.Code != 200 {
			t.Fatalf("call %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for spool.Stats().Written < calls {
		if time.Now().After(deadline) {
			t.Fatalf("spool wrote %+v", spool.Stats())
		}
		time.Sleep(5 * time.Millisecond)
	}
	closeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	spool.Close(closeCtx)
	if s := spool.Stats(); s.Dropped != 0 || s.Failed != 0 {
		t.Fatalf("stats = %+v", s)
	}

	var logged []shadowmeter.LogCall
	for _, line := range strings.Split(logBuf.String(), "\n") {
		if c, ok := shadowmeter.ParseInferenceLine(line); ok {
			logged = append(logged, c)
		}
	}
	if len(logged) != calls {
		t.Fatalf("the gateway log holds %d success lines, want %d", len(logged), calls)
	}
	shadow, err := store.Totals(ctx, started, time.Now().UTC().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	rec := shadowmeter.Reconcile(shadow, shadowmeter.SumLogCalls(logged), 0.0) // exact: nothing was dropped
	if !rec.OK || rec.Shadow.Calls != calls {
		t.Fatalf("shadow does not reconcile with the gateway log:\n%s", rec.Text())
	}

	// The table holds counts and identifiers: no prompt, no answer.
	events, err := store.Events(ctx, started, time.Now().UTC().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		blob := strings.ToLower(strings.Join([]string{e.Subject, e.Provider, e.Model, e.Engine, e.Worker}, " "))
		if strings.Contains(blob, "private prompt") || strings.Contains(blob, "health") {
			t.Fatalf("a shadow row carries private text: %+v", e)
		}
	}
}
