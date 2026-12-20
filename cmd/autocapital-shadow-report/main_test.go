package main

// K20 station C1: the read-only shadow report. Failure list (before the code):
//
//  1. the command writes anywhere (a database row, a file) or needs a secret on argv;
//  2. it reports a window it did not read (wrong epoch edges);
//  3. a disagreement between the shadow table and the gateway log is not said;
//  4. the top-20 list, Gini, top-1/5/20 shares or the mirror diagnosis is missing;
//  5. it prints a currency, a balance or a payout.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/shadowmeter"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func fixtureSnapshot(t *testing.T, dir string) string {
	t.Helper()
	t0 := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	snap := &worldmachine.Snapshot{
		Entities: map[string]worldmachine.Entity{}, Sources: map[string]worldmachine.Source{},
		Events: map[string]worldmachine.Event{}, Backings: map[string]worldmachine.Backing{},
		Citations: map[string]worldmachine.Citation{}, Supersessions: map[string]string{},
		Settlements: map[string]worldmachine.HorizonSettlement{},
	}
	addCapture := func(id, pub string, at time.Duration, docHash string) string {
		sid, ev := "capture:"+id, "wm:capture:outcome:"+id
		snap.Sources[sid] = worldmachine.Source{ID: sid, ArrivedAt: t0.Add(at), OriginPublisher: pub, Metadata: map[string]string{"doc_hash": docHash}}
		snap.Events[ev] = worldmachine.Event{Envelope: worldmachine.EventEnvelope{ID: ev, AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome, CreatedAt: t0.Add(at)}}
		snap.Backings[sid] = worldmachine.Backing{SourceID: sid, EventID: ev}
		return ev
	}
	r := addCapture("r", "reuters.com", time.Hour, "h1")
	m := addCapture("m", "mirror-news.net", 3*time.Hour, "h1")
	a := addCapture("a", "apnews.com", time.Hour, "")
	story := "wm:texture_rev:s1"
	snap.Events[story] = worldmachine.Event{Envelope: worldmachine.EventEnvelope{ID: story, AuthorEntityID: "desk:texture", Stroke: worldmachine.StrokeOutcome, CreatedAt: t0.Add(24 * time.Hour)}}
	for i, to := range []string{r, m, a} {
		k := worldmachine.CiteSupports
		if i == 0 {
			k = worldmachine.CiteTranscludes
		}
		snap.Citations[string(rune('a'+i))] = worldmachine.Citation{FromEventID: story, ToEventID: to, Kind: k, AuthorEntityID: "desk:texture"}
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "replay.json")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func gatewayLog(t *testing.T, dir string, calls int) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < calls; i++ {
		b.WriteString("2026/12/18 10:00:00 gateway: inference succeeded for autoputer vm-1 (provider=bedrock tokens=100+10 cached=50 text_len=3 cache_write=0 cache_write_1h=0 model=m)\n")
	}
	b.WriteString("2026/12/18 10:00:01 gateway: inference request from autoputer vm-1 (provider=bedrock model=m)\n") // not a success line
	p := filepath.Join(dir, "gateway.log")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func journal(t *testing.T, dir string, n int, event func(i int) shadowmeter.Event) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString("2026/12/18 10:00:00 " + shadowmeter.FormatLine(event(i)) + "\n")
	}
	p := filepath.Join(dir, "journal.log")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func gatewayEvent(i int) shadowmeter.Event {
	return shadowmeter.Event{EventID: "g" + string(rune('a'+i)), Kind: shadowmeter.KindGatewayTokens, At: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC),
		Subject: "vm-1", Provider: "bedrock", Model: "m", InputTokens: 100, OutputTokens: 10, CachedTokens: 50}
}

func runReport(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, &out, &errb, func(string) string { return "" })
	return out.String(), errb.String(), code
}

func TestReportShowsTop20GiniSharesAndTheMirrorDiagnosis(t *testing.T) {
	dir := t.TempDir()
	snap := fixtureSnapshot(t, dir)
	out, errs, code := runReport(t, "--snapshot", snap, "--to", "2026-12-21T00:00:00Z", "--epoch-days", "7")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	t.Log("\n" + out)
	for _, want := range []string{
		"window 2026-12-14T00:00:00Z .. 2026-12-21T00:00:00Z", "top providers", "reuters.com", "apnews.com",
		"gini", "top 1", "top 5", "top 20", "near-duplicate", "mirror", "earliest capture", "sensitivity", "digest sha256:",
	} {
		if !strings.Contains(strings.ToLower(out), strings.ToLower(want)) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "mirror-news.net  ") {
		t.Errorf("a mirror is listed as a provider:\n%s", out)
	}
	// Failure 5: nothing money-shaped.
	for _, bad := range []string{"$", "usd", "balance", "payout", "credits earned"} {
		if strings.Contains(strings.ToLower(out), bad) {
			t.Errorf("report mentions %q", bad)
		}
	}
}

func TestReportWindowExcludesStoriesOutsideIt(t *testing.T) {
	dir := t.TempDir()
	snap := fixtureSnapshot(t, dir)
	out, _, code := runReport(t, "--snapshot", snap, "--to", "2026-12-10T00:00:00Z", "--epoch-days", "3")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, "stories considered 0") {
		t.Fatalf("a story outside the window was read:\n%s", out)
	}
}

func TestReportReconcilesJournalAgainstTheGatewayLog(t *testing.T) {
	dir := t.TempDir()
	snap := fixtureSnapshot(t, dir)
	good := journal(t, dir, 3, gatewayEvent)
	log3 := gatewayLog(t, dir, 3)
	out, errs, code := runReport(t, "--snapshot", snap, "--to", "2026-12-21T00:00:00Z", "--journal", good, "--gateway-log", log3)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if !strings.Contains(out, "shadow reconciles with the gateway log") {
		t.Fatalf("matching totals did not reconcile:\n%s", out)
	}

	log5 := gatewayLog(t, dir, 5)
	out, _, code = runReport(t, "--snapshot", snap, "--to", "2026-12-21T00:00:00Z", "--journal", good, "--gateway-log", log5)
	if code != 3 {
		t.Fatalf("a mismatch must exit 3, got %d:\n%s", code, out)
	}
	if !strings.Contains(out, "MISMATCH") {
		t.Fatalf("mismatch not said:\n%s", out)
	}
}

func TestReportSumsPodcastTranscriptSecondsFromTheJournal(t *testing.T) {
	dir := t.TempDir()
	snap := fixtureSnapshot(t, dir)
	pod := journal(t, dir, 2, func(i int) shadowmeter.Event {
		return shadowmeter.Event{EventID: "p" + string(rune('a'+i)), Kind: shadowmeter.KindPodcastTranscript, At: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC),
			Subject: "ep", Engine: "tstt", Worker: "node-a", AudioSeconds: 1800, FileSeconds: 1801}
	})
	out, _, code := runReport(t, "--snapshot", snap, "--to", "2026-12-21T00:00:00Z", "--journal", pod)
	if code != 0 {
		t.Fatal(code)
	}
	if !strings.Contains(out, "podcast transcripts") || !strings.Contains(out, "3600") {
		t.Fatalf("podcast seconds missing:\n%s", out)
	}
}

func TestReportRefusesWithoutASnapshotAndTakesNoSecretOnArgv(t *testing.T) {
	_, errs, code := runReport(t)
	if code != 2 || !strings.Contains(errs, "--snapshot") {
		t.Fatalf("exit %d: %s", code, errs)
	}
	_, errs, code = runReport(t, "--dsn", "postgres://user:secret@h/db")
	if code != 2 {
		t.Fatalf("a --dsn flag exists: exit %d", code)
	}
	_ = errs
}
