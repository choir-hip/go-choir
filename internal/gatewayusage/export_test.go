package gatewayusage

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/gateway"
)

const writer = "10000000-0000-4000-8000-000000000001"
const other = "20000000-0000-4000-8000-000000000002"

func fixture() (Window, []gateway.AttemptReceipt) {
	at := time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC)
	w := Window{Computer: "fixture-computer", Start: at, End: at.Add(time.Hour), Writers: []Bounds{{writer, 1, 3, true}}}
	a := gateway.AttemptReceipt{
		Schema:         "choir.gateway_attempt.v1",
		WriterID:       writer,
		Sequence:       1,
		CallID:         other,
		OccurredAt:     at,
		ComputerID:     w.Computer,
		Desk:           fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("fixture-desk"))),
		RunHash:        fmt.Sprintf("%x", sha256.Sum256([]byte("fixture-run"))),
		Provider:       "fixture-provider",
		RequestedModel: "fixture-model",
		Stage:          "inference",
		Status:         "admitted",
		UsageSource:    "unknown",
	}
	b := a
	b.Sequence, b.Attempt, b.Dispatched, b.Status, b.ErrorClass, b.HTTPStatus, b.UpstreamMS = 2, 1, true, "failed", "http", 503, new(int64)
	c := b
	c.Sequence, c.Attempt, c.Final, c.Status, c.ErrorClass, c.HTTPStatus = 3, 2, true, "succeeded", "", 200
	c.UsageSource, c.InputTokens, c.CachedInputTokens, c.UnsplitWriteTokens = "provider_normalized", new(10), new(int), new(2)
	return w, []gateway.AttemptReceipt{a, b, c}
}

func lines(rows []gateway.AttemptReceipt) string {
	var buf bytes.Buffer
	for _, r := range rows {
		if err := json.NewEncoder(&buf).Encode(r); err != nil {
			panic(err)
		}
	}
	return buf.String()
}

func TestRetry(t *testing.T) {
	w, r := fixture()
	w.Guests = []Guest{{w.Start, gateway.GuestAttribution{ComputerID: w.Computer, Run: "fixture-run", Desk: "fixture-desk", Incident: "fixture-incident"}}}
	got, err := Export(strings.NewReader(lines(r)), w)
	if err != nil || len(got) != 2 {
		t.Fatal(err)
	}
	a, b := got[0], got[1]
	if a.RecordID == b.RecordID || a.InputTokens != nil || !a.RunMatched || b.Attempt != 2 || *b.InputTokens != 10 || *b.CachedInputTokens != 0 || *b.UnsplitWriteTokens != 2 || b.OutputTokens != nil || b.CostUSD != "" {
		t.Fatal("lost identity, match or presence")
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"fixture-", writer, other, r[0].RunHash} {
		if bytes.Contains(data, []byte(s)) {
			t.Fatal("private field exported")
		}
	}
}

func TestJevAndRefusal(t *testing.T) {
	w, r := fixture()
	w.Writers[0].Last = 2
	a := r[0]
	a.Stage, a.Provider = "jev", "openrouter"
	b := a
	b.Sequence, b.Final, b.Status, b.ErrorClass = 2, true, "refused", "held"
	got, err := Export(strings.NewReader(lines([]gateway.AttemptReceipt{a, b})), w)
	if err != nil || len(got) != 1 || got[0].Attempt != 0 || got[0].Dispatched || got[0].InputTokens != nil {
		t.Fatal("refusal", err)
	}
	b.Status, b.ErrorClass, b.Attempt, b.Dispatched, b.HTTPStatus, b.UpstreamMS = "succeeded", "", 1, true, 200, new(int64)
	b.UsageSource, b.InputTokens, b.CostUSD = "openrouter_decisions", new(int), "0.000000000000000001"
	got, err = Export(strings.NewReader(lines([]gateway.AttemptReceipt{a, b})), w)
	if err != nil || len(got) != 1 || *got[0].InputTokens != 0 || got[0].CostUSD != b.CostUSD {
		t.Fatal("Jev", err)
	}
}

func reject(t *testing.T, w Window, s string) {
	t.Helper()
	got, err := Export(strings.NewReader(s), w)
	if err == nil || got != nil || strings.Contains(err.Error(), "fixture-") {
		t.Fatal("expected atomic sanitized rejection")
	}
}

func TestReject(t *testing.T) {
	w, r := fixture()
	s := lines(r)
	for _, bad := range []string{"", lines(r[:2]), s + s, s[:len(s)-1], s + "{", strings.Replace(s, "{", `{"schema":"fixture-extra",`, 1), strings.Replace(s, `"attempt":0,`, "", 1), strings.Replace(s, `"latency_ms":0`, `"latency_ms":null`, 1)} {
		reject(t, w, bad)
	}
	for _, bounds := range [][]Bounds{nil, {{writer, 1, 3, false}}, {{writer, 1, 5, true}}, {{writer, 1, 3, true}, {other, 1, 2, true}}, {{writer, 1, 3, true}, {writer, 1, 3, true}}} {
		w.Writers = bounds
		reject(t, w, s)
	}
	for name, mutate := range map[string]func(*gateway.AttemptReceipt){
		"sequence": func(a *gateway.AttemptReceipt) { a.Sequence-- },
		"attempt":  func(a *gateway.AttemptReceipt) { a.Attempt-- },
		"final":    func(a *gateway.AttemptReceipt) { a.Final = false; a.Status = "failed"; a.ErrorClass = "response" },
		"computer": func(a *gateway.AttemptReceipt) { a.ComputerID = "elsewhere" },
		"time":     func(a *gateway.AttemptReceipt) { a.OccurredAt = w.End },
		"run":      func(a *gateway.AttemptReceipt) { a.RunHash = "" },
		"negative": func(a *gateway.AttemptReceipt) { a.OutputTokens = new(-1) },
		"cache":    func(a *gateway.AttemptReceipt) { a.CachedInputTokens = new(9) },
		"source":   func(a *gateway.AttemptReceipt) { a.UsageSource = "unknown" },
		"status":   func(a *gateway.AttemptReceipt) { a.Status = "fixture-extra" },
	} {
		t.Run(name, func(t *testing.T) {
			w, r := fixture()
			mutate(&r[2])
			reject(t, w, lines(r))
		})
	}
	w, r = fixture()
	g := Guest{w.Start, gateway.GuestAttribution{ComputerID: w.Computer, Run: "fixture-run", Desk: "fixture-desk"}}
	bad := g
	bad.Ref.Decision = "fixture-decision"
	w.Guests = []Guest{g, bad, g}
	reject(t, w, s)
	bad = g
	bad.Ref.ComputerID = "elsewhere"
	w.Guests = []Guest{bad}
	reject(t, w, s)
	bad = g
	bad.At = w.End
	w.Guests = []Guest{bad}
	reject(t, w, s)
	bad = g
	bad.Ref.Desk = "elsewhere"
	w.Guests = []Guest{bad}
	reject(t, w, s)
}

func TestInterleavedWriters(t *testing.T) {
	w, r := fixture()
	w.Writers = append(w.Writers, Bounds{other, 1, 2, true})
	a, b := r[0], r[2]
	a.WriterID, b.WriterID = other, other
	a.CallID, b.CallID = "30000000-0000-4000-8000-000000000003", "30000000-0000-4000-8000-000000000003"
	a.Sequence, b.Sequence, b.Attempt = 1, 2, 1
	a.Stage, b.Stage = "openai_chat", "openai_chat"
	rows := []gateway.AttemptReceipt{r[0], a, r[1], b, r[2]}
	got, err := Export(strings.NewReader(lines(rows)), w)
	if err != nil || len(got) != 3 || got[1].Route != "openai_chat" || got[1].RunMatched {
		t.Fatal("interleaved", err)
	}
	w.Writers[1].Last = 3
	b.Sequence, b.Attempt = 3, 2
	reject(t, w, lines(append(rows, b)))
}

func TestNormalizedWritePresence(t *testing.T) {
	w, r := fixture()
	r[2].CacheWrite5mTokens = new(int)
	reject(t, w, lines(r))
}

func TestProducerCompatibility(t *testing.T) {
	w, rows := fixture()
	w.Writers[0].Last = 2
	for _, reason := range []string{"circuit_open", "quota"} {
		a, b := rows[0], rows[0]
		b.Sequence, b.Final, b.Status, b.ErrorClass = 2, true, "refused", reason
		got, err := Export(strings.NewReader(lines([]gateway.AttemptReceipt{a, b})), w)
		if err != nil || len(got) != 1 || got[0].Dispatched || got[0].ErrorClass != reason {
			t.Errorf("lost %s refusal: %v", reason, err)
		}
		b.SelectedModel = "not-dispatched"
		reject(t, w, lines([]gateway.AttemptReceipt{a, b}))
	}
	a, b := rows[0], rows[2]
	a.Stage, b.Stage = "anthropic_relay", "anthropic_relay"
	a.Provider, b.Provider = "anthropic", "anthropic"
	b.Sequence, b.Attempt, b.UsageSource, b.CachedInputTokens = 2, 1, "anthropic_relay", nil
	got, err := Export(strings.NewReader(lines([]gateway.AttemptReceipt{a, b})), w)
	if err != nil || len(got) != 1 || got[0].OutputTokens != nil || *got[0].UnsplitWriteTokens != 2 {
		t.Errorf("relay: %v", err)
	}
	b.UsageSource = "provider_normalized"
	reject(t, w, lines([]gateway.AttemptReceipt{a, b}))
	a.Stage, b.Stage = "jev", "jev"
	a.Provider, b.Provider = "openrouter", "openrouter"
	b.Status, b.ErrorClass, b.HTTPStatus, b.UsageSource, b.UnsplitWriteTokens = "failed", "http", 503, "openrouter_decisions", nil
	reject(t, w, lines([]gateway.AttemptReceipt{a, b}))
}

func TestLocalRefusalJournalRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("GATEWAY_JEV_RECEIPT_PATH", filepath.Join(dir, "legacy"))
	tr := gateway.NewJevTransportFromEnv(true)
	h := new(gateway.Handler)
	h.SetInferenceJournal(tr)
	start := time.Now().UTC()
	for _, computer := range []string{"other-computer", "fixture"} {
		if _, err := tr.Decide(t.Context(), computer, gateway.JudgmentRequest{}); err == nil {
			t.Fatal("expected local refusal")
		}
	}
	if err := h.CloseInferenceJournal(t.Context()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "inference-attempts.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := os.ReadFile(filepath.Join(dir, "inference-attempts.jsonl.writers"))
	if err != nil {
		t.Fatal(err)
	}
	var open, closed gateway.JournalBounds
	dec := json.NewDecoder(bytes.NewReader(inventory))
	if err := dec.Decode(&open); err != nil {
		t.Fatal(err)
	}
	if err := dec.Decode(&closed); err != nil {
		t.Fatal(err)
	}
	ack := h.InferenceJournalBounds()
	b, err := ClosedBounds(open, closed, ack)
	if err != nil || b.Last != 4 {
		t.Fatal("expected four acknowledged offers", err)
	}
	if _, err := ClosedBounds(open, closed, gateway.JournalBounds{}); err == nil {
		t.Fatal("accepted missing close acknowledgement")
	}
	for _, change := range []func(*gateway.JournalBounds){
		func(s *gateway.JournalBounds) { s.Lost++ },
		func(s *gateway.JournalBounds) { s.AfterClose++ },
		func(s *gateway.JournalBounds) { s.StorageErrors++ },
		func(s *gateway.JournalBounds) { s.Synced-- },
		func(s *gateway.JournalBounds) { s.Outstanding++ },
		func(s *gateway.JournalBounds) { s.WriterID = other },
		func(s *gateway.JournalBounds) { s.Sealed = nil },
	} {
		bad := closed
		change(&bad)
		if _, err := ClosedBounds(open, bad, ack); err == nil {
			t.Fatal("accepted incomplete interval")
		}
	}
	w := Window{Computer: "fixture", Start: start, End: time.Now().UTC().Add(time.Nanosecond), Writers: []Bounds{b}}
	got, err := Export(bytes.NewReader(raw), w)
	if err != nil || len(got) != 1 || got[0].Status != "refused" || got[0].Dispatched || got[0].Selected != "" || got[0].CostUSD != "" {
		t.Fatalf("local refusal round trip: %v", err)
	}
}

func TestIdleWriterRequiresConfirmation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GATEWAY_JEV_RECEIPT_PATH", filepath.Join(dir, "legacy"))
	h := new(gateway.Handler)
	h.SetInferenceJournal(gateway.NewJevTransportFromEnv(false))
	if err := h.CloseInferenceJournal(t.Context()); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(dir, "inference-attempts.jsonl.writers"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	var open, proposal gateway.JournalBounds
	if dec.Decode(&open) != nil || dec.Decode(&proposal) != nil {
		t.Fatal("missing inventory")
	}
	ack := h.InferenceJournalBounds()
	b, err := ClosedBounds(open, proposal, ack)
	if err != nil || b.First != 1 || b.Last != 0 || !b.WritesOK {
		t.Fatal(b, err)
	}
	wrongWriter, wrongSeal := ack, ack
	wrongWriter.WriterID = other
	wrongSeal.Sealed = new(ack.Sealed.Add(time.Second))
	for _, bad := range []gateway.JournalBounds{proposal, {}, wrongWriter, wrongSeal} {
		if _, err := ClosedBounds(open, proposal, bad); err == nil {
			t.Fatal("unbound acknowledgement")
		}
	}
	w, rows := fixture()
	w.Writers = []Bounds{b}
	if out, err := Export(strings.NewReader(""), w); err != nil || len(out) != 0 {
		t.Fatal(out, err)
	}
	rows[0].WriterID = b.WriterID
	rows[0].Sequence = 1
	reject(t, w, lines(rows[:1]))
	w.Writers = append(w.Writers, b)
	reject(t, w, "")
	w.Writers = []Bounds{{b.WriterID, 2, 0, true}}
	reject(t, w, "")
	w, rows = fixture()
	w.Writers = append(w.Writers, b)
	if out, err := Export(strings.NewReader(lines(rows)), w); err != nil || len(out) != 2 {
		t.Fatal(out, err)
	}
}

func TestSharedJournal(t *testing.T) {
	w, r := fixture()
	w.Writers[0] = Bounds{writer, 1, 6, true}
	w.Guests = []Guest{{w.Start, gateway.GuestAttribution{ComputerID: w.Computer, Run: "fixture-run", Desk: "fixture-desk"}}}
	var rows []gateway.AttemptReceipt
	for i, a := range r {
		a.Sequence = uint64(2*i + 1)
		foreign := a
		foreign.Sequence++
		foreign.ComputerID = "another"
		foreign.CallID = "30000000-0000-4000-8000-000000000003"
		foreign.Desk = "foreign"
		rows = append(rows, a, foreign)
	}
	got, err := Export(strings.NewReader(lines(rows)), w)
	if err != nil || len(got) != 2 || !got[0].RunMatched || !got[1].RunMatched {
		t.Fatalf("got %d outcomes err=%v", len(got), err)
	}
	reject(t, w, lines([]gateway.AttemptReceipt{rows[0], rows[2], rows[4]}))
	rows[5].ComputerID = w.Computer
	reject(t, w, lines(rows))
	rows[5].ComputerID = "another"
	rows[5].Final = false
	reject(t, w, lines(rows))
}

func TestOmittedWriterPrefix(t *testing.T) {
	w, r := fixture()
	w.Writers[0] = Bounds{writer, 7, 9, true}
	for i := range r {
		r[i].Sequence = uint64(i + 7)
	}
	reject(t, w, lines(r))
}

func TestWholeWriterOutsideWindow(t *testing.T) {
	w, r := fixture()
	w.Start = w.Start.Add(time.Minute)
	got, err := Export(strings.NewReader(lines(r)), w)
	if err != nil || len(got) != 0 {
		t.Fatalf("outside call got %d outcomes err=%v", len(got), err)
	}
}

func TestReceiptTimeAndClosedWriterScope(t *testing.T) {
	w, r := fixture()
	r[2].OccurredAt = w.End.Add(-time.Second)
	r[2].LatencyMS = 11000
	r[2].UpstreamMS = new(int64(11000))
	got, err := Export(strings.NewReader(lines(r)), w)
	if err != nil || len(got) != 2 || got[1].RecordID != project(r[2], false).RecordID {
		t.Fatal("in-window dispatch lost")
	}
	r[2].OccurredAt = w.End
	reject(t, w, lines(r))
	r[0].OccurredAt = w.Start.Add(-time.Second)
	r[2].OccurredAt = w.Start
	reject(t, w, lines(r))
	for i := range r {
		r[i].OccurredAt = w.End
	}
	if got, err := Export(strings.NewReader(lines(r)), w); err != nil || len(got) != 0 {
		t.Fatal("post-window call entered interval")
	}
	w, r = fixture()
	for i := range r {
		r[i].ComputerID = "elsewhere"
	}
	if got, err := Export(strings.NewReader(lines(r)), w); err != nil || len(got) != 0 {
		t.Fatal("other computer entered interval")
	}
	_, another := fixture()
	for i := range another {
		another[i].WriterID = other
		another[i].CallID = "30000000-0000-4000-8000-000000000003"
	}
	all := lines(append(r, another...))
	reject(t, w, all)
	w.Writers = append(w.Writers, Bounds{other, 1, 3, true})
	w.Writers[0].WritesOK = false
	reject(t, w, all)
}
