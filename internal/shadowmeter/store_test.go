package shadowmeter

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
)

func TestMain(m *testing.M) { os.Exit(dbxtest.Main(m)) }

func newPGStore(t *testing.T) *PGStore {
	t.Helper()
	st := NewPGStore(dbxtest.Postgres(t))
	if err := st.EnsureSchema(context.Background()); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	return st
}

// Failure 6: the shadow table is a meter, not a ledger. No column names an
// amount of money, a balance, an account or a credit.
func TestShadowTableHasNoLedgerOrCurrencyColumn(t *testing.T) {
	st := newPGStore(t)
	rows, err := st.db.Query(`SELECT column_name FROM information_schema.columns WHERE table_name = $1`, TableName)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		n++
		for _, bad := range []string{"usd", "dollar", "price", "cost", "balance", "amount", "currency", "credit", "account", "payout", "allowance", "ledger", "entry"} {
			if strings.Contains(c, bad) {
				t.Errorf("shadow column %q names %q: the shadow table must not look like a ledger", c, bad)
			}
		}
	}
	if n == 0 {
		t.Fatal("the shadow table has no columns")
	}
}

func TestEnsureSchemaIsIdempotent(t *testing.T) {
	st := newPGStore(t)
	for i := 0; i < 3; i++ {
		if err := st.EnsureSchema(context.Background()); err != nil {
			t.Fatalf("EnsureSchema #%d: %v", i, err)
		}
	}
}

// Failure 7: a retried batch does not double-count.
func TestWriteBatchIsIdempotentOnEventID(t *testing.T) {
	st := newPGStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	evs := []Event{
		{EventID: "e1", Kind: KindGatewayTokens, At: at, Subject: "c1", Provider: "bedrock", Model: "m", InputTokens: 100, OutputTokens: 10, CachedTokens: 40},
		{EventID: "e2", Kind: KindPodcastTranscript, At: at, Subject: "ep1", Engine: "tstt", Worker: "node-a", AudioSeconds: 600, FileSeconds: 601},
	}
	for i := 0; i < 2; i++ {
		if err := st.WriteBatch(ctx, evs); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.Events(ctx, at.Add(-time.Hour), at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("a replayed batch stored %d events, want 2", len(got))
	}
	if got[0] != evs[0].Sanitized() && got[1] != evs[0].Sanitized() {
		t.Fatalf("stored event differs: %+v", got)
	}
}

func TestTotalsGroupByKindProviderAndModel(t *testing.T) {
	st := newPGStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	mk := func(id, prov, model string, in, out, cached int64) Event {
		return Event{EventID: id, Kind: KindGatewayTokens, At: at, Subject: "c", Provider: prov, Model: model, InputTokens: in, OutputTokens: out, CachedTokens: cached}
	}
	if err := st.WriteBatch(ctx, []Event{
		mk("a", "bedrock", "m1", 100, 10, 50), mk("b", "bedrock", "m1", 200, 20, 0), mk("c", "river", "m2", 7, 1, 0),
		{EventID: "d", Kind: KindPodcastTranscript, At: at, Subject: "ep", Engine: "tstt", AudioSeconds: 60, FileSeconds: 61},
		mk("old", "bedrock", "m1", 999, 9, 9),
	}); err != nil {
		t.Fatal(err)
	}
	// "old" is outside the window.
	if _, err := st.db.Exec(`UPDATE `+TableName+` SET observed_at = $1 WHERE event_id = 'old'`, at.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	tot, err := st.Totals(ctx, at.Add(-time.Hour), at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Total{
		"gateway_tokens|bedrock|m1":        {Kind: KindGatewayTokens, Provider: "bedrock", Model: "m1", Calls: 2, InputTokens: 300, OutputTokens: 30, CachedTokens: 50},
		"gateway_tokens|river|m2":          {Kind: KindGatewayTokens, Provider: "river", Model: "m2", Calls: 1, InputTokens: 7, OutputTokens: 1},
		"podcast_transcript_seconds|tstt|": {Kind: KindPodcastTranscript, Engine: "tstt", Calls: 1, AudioSeconds: 60, FileSeconds: 61},
	}
	if len(tot) != len(want) {
		t.Fatalf("totals = %+v", tot)
	}
	for _, g := range tot {
		key := string(g.Kind) + "|" + g.Provider + g.Engine + "|" + g.Model
		if w, ok := want[key]; !ok || w != g {
			t.Errorf("total %s = %+v, want %+v", key, g, w)
		}
	}
}
