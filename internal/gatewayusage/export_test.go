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
	w := Window{Computer: "fixture-computer", Start: at, End: at.Add(time.Hour), Writers: []Bounds{{writer, 7, 9, true}}}
	a := gateway.AttemptReceipt{
		Schema:         "choir.gateway_attempt.v2",
		WriterID:       writer,
		Sequence:       7,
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
	b.Sequence, b.Attempt, b.Dispatched, b.Status, b.ErrorClass, b.HTTPStatus, b.UpstreamMS = 8, 1, true, "failed", "http", 503, new(int64)
	c := b
	c.Sequence, c.Attempt, c.Final, c.Status, c.ErrorClass, c.HTTPStatus = 9, 2, true, "succeeded", "", 200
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
	w.Writers[0].Last = 8
	a := r[0]
	a.Stage, a.Provider = "jev", "openrouter"
	b := a
	b.Sequence, b.Final, b.Status, b.ErrorClass = 8, true, "refused", "held"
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
	for _, bounds := range [][]Bounds{nil, {{writer, 7, 9, false}}, {{writer, 7, 11, true}}, {{writer, 7, 9, true}, {other, 1, 2, true}}, {{writer, 7, 9, true}, {writer, 7, 9, true}}} {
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
	w.Writers[0].Last = 8
	for _, reason := range []string{"circuit_open", "quota"} {
		a, b := rows[0], rows[0]
		b.Sequence, b.Final, b.Status, b.ErrorClass = 8, true, "refused", reason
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
	b.Sequence, b.Attempt, b.UsageSource, b.CachedInputTokens = 8, 1, "anthropic_relay", nil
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
	if _, err := tr.Decide(t.Context(), "fixture", gateway.JudgmentRequest{}); err == nil {
		t.Fatal("expected local refusal")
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
	if err != nil || b.Last != 2 {
		t.Fatal("expected two acknowledged offers", err)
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

func closedFixture(id string, start, end time.Time, last uint64) ClosedWriter {
	open := gateway.JournalBounds{WriterID: id, Opened: start, First: 1}
	proposal := open
	proposal.Sealed = &end
	proposal.Closed = true
	proposal.Provisional = true
	proposal.Last = last
	proposal.Synced = last
	ack := proposal
	ack.Provisional = false
	ack.WritesOK = true
	return ClosedWriter{Open: open, Proposal: proposal, Ack: ack}
}

func TestClosedHostWindow(t *testing.T) {
	w, own := fixture()
	w.Writers = nil
	foreign := append([]gateway.AttemptReceipt(nil), own...)
	var rows []gateway.AttemptReceipt
	for i := range own {
		foreign[i].ComputerID = "excluded"
		foreign[i].CallID = "30000000-0000-4000-8000-000000000003"
		foreign[i].RequestedModel = "unrelated-model"
		own[i].Sequence = uint64(2*i + 1)
		foreign[i].Sequence = own[i].Sequence + 1
		rows = append(rows, own[i], foreign[i])
	}
	seal := closedFixture(writer, w.Start.Add(-time.Hour), w.End, 6)
	read := func(rs []gateway.AttemptReceipt, ss ...ClosedWriter) ([]Outcome, error) {
		return ExportClosedHost(strings.NewReader(lines(rs)), w, ss)
	}
	got, err := read(rows, seal)
	if err != nil || len(got) != 2 || got[0].RecordID != project(own[1], false).RecordID || got[1].RecordID != project(own[2], false).RecordID {
		t.Fatalf("wrong selected attempts: count=%d err=%v", len(got), err)
	}
	strict := w
	strict.Writers = []Bounds{{writer, 1, 6, true}}
	reject(t, strict, lines(rows))
	if partial, err := ExportClosedHost(strings.NewReader(lines(rows)), strict, []ClosedWriter{seal}); err == nil || partial != nil {
		t.Fatal("accepted preselected bounds")
	}
	data, err := json.Marshal(got)
	if err != nil || strings.Contains(string(data), "excluded") || strings.Contains(string(data), foreign[0].CallID) || strings.Contains(string(data), digest("unrelated-model")) {
		t.Fatal("foreign attribution in export")
	}

	refuse := func(rs []gateway.AttemptReceipt, ss ...ClosedWriter) {
		t.Helper()
		if out, err := read(rs, ss...); err == nil || out != nil {
			t.Fatal("bad journal returned evidence")
		}
	}
	refuse(rows[:5], seal)
	refuse(rows, seal, seal)
	refuse(rows)
	missingAck := seal
	missingAck.Ack = gateway.JournalBounds{}
	refuse(rows, missingAck)
	for name, edit := range map[string]func([]gateway.AttemptReceipt){
		"scope":          func(r []gateway.AttemptReceipt) { r[3].ComputerID = w.Computer },
		"cut":            func(r []gateway.AttemptReceipt) { r[0].OccurredAt = w.Start.Add(-time.Nanosecond) },
		"foreign_damage": func(r []gateway.AttemptReceipt) { r[5].Final = false },
		"prior_to_open":  func(r []gateway.AttemptReceipt) { r[1].OccurredAt = seal.Open.Opened.Add(-time.Second) },
		"after_close":    func(r []gateway.AttemptReceipt) { r[5].OccurredAt = w.End.Add(time.Second) },
	} {
		t.Run(name, func(t *testing.T) { rs := append([]gateway.AttemptReceipt(nil), rows...); edit(rs); refuse(rs, seal) })
	}
	old := append([]gateway.AttemptReceipt(nil), rows...)
	for i := range old {
		old[i].Schema = "choir.gateway_attempt.v1"
	}
	refuse(old, seal)
	refuse(append(append([]gateway.AttemptReceipt{}, rows[:3]...), rows[4:]...), seal)
	refuse(rows, closedFixture(writer, w.Start, w.End, 0))
	cross := append([]gateway.AttemptReceipt(nil), rows...)
	cross[4].OccurredAt = w.End
	refuse(cross, closedFixture(writer, w.Start, w.End.Add(time.Minute), 6))
	cross[4].OccurredAt = rows[4].OccurredAt
	cross[5].OccurredAt = w.End
	if got, err := read(cross, seal); err != nil || len(got) != 2 {
		t.Fatal("excluded call on seal boundary", err)
	}
	mid := w.Start.Add(time.Minute)
	left := closedFixture(writer, w.Start, mid, 6)
	right := closedFixture(other, mid, w.End, 0)
	if got, err := read(rows, right, left); err != nil || len(got) != 2 {
		t.Fatalf("adjacent idle coverage %v", err)
	}
	refuse(rows, left, closedFixture(other, mid.Add(time.Nanosecond), w.End, 0))
	if got, err := read(nil, closedFixture(writer, w.Start, w.End, 0)); err != nil || len(got) != 0 {
		t.Fatal("confirmed idle interval refused")
	}
	for i := range rows {
		rows[i].OccurredAt = w.Start.Add(-time.Minute)
	}
	if got, err := read(rows, seal); err != nil || len(got) != 0 {
		t.Fatal("outside activity counted")
	}
}

func TestClosedHostOverlap(t *testing.T) {
	w, own := fixture()
	scratch := []Bounds{{WriterID: "unchanged"}}
	w.Writers = scratch[:0]
	a := closedFixture(writer, w.Start, w.End, 3)
	b := closedFixture(other, w.Start, w.End, 3)
	var mixed []gateway.AttemptReceipt
	for i, r := range own {
		r.Sequence = uint64(i + 1)
		foreign := r
		foreign.WriterID = other
		foreign.CallID = "40000000-0000-4000-8000-000000000004"
		foreign.ComputerID = "another-computer"
		mixed = append(mixed, foreign, r)
	}
	raw := lines(mixed)
	got, err := ExportClosedHost(strings.NewReader(raw), w, []ClosedWriter{b, a})
	if err != nil || len(got) != 2 || got[0].RecordID != project(own[1], false).RecordID || got[1].RecordID != project(own[2], false).RecordID {
		t.Fatal("interleaved writer selection failed", err)
	}
	if scratch[0].WriterID != "unchanged" {
		t.Error("mutated caller bounds")
	}
	for _, ss := range [][]ClosedWriter{{a}, {b}} {
		if out, err := ExportClosedHost(strings.NewReader(raw), w, ss); err == nil || out != nil {
			t.Fatal("accepted uninventoried writer")
		}
	}
}

func TestCatalogFingerprint(t *testing.T) {
	w, r := fixture()
	want := fmt.Sprintf("%x", sha256.Sum256([]byte("unlisted-build")))
	for i := range r {
		r[i].RequestedModel = "sha256:" + want
	}
	r[2].ServedModel = "sha256:" + want
	got, err := Export(strings.NewReader(lines(r)), w)
	if err != nil || len(got) != 2 || got[1].Requested != want || got[1].Served != want || got[1].Provider != digest("fixture-provider") {
		t.Fatal("catalog fingerprint mismatch", err)
	}
	r[2].ServedModel = "sha256:truncated"
	reject(t, w, lines(r))
}

func TestRejectImpossibleDispatch(t *testing.T) {
	for _, class := range []string{"held", "limited", "receipt"} {
		w, r := fixture()
		r[1].ErrorClass = class
		reject(t, w, lines(r))
	}
	w, r := fixture()
	r[2].QueuedMS = new(int64)
	reject(t, w, lines(r))
}
