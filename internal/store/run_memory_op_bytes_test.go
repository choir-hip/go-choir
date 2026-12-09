package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// K7 W1 fix-forward: a batch is bounded by bytes as well as by count. The host
// refuses a pinned event over its cap (64 MiB tape record, internal/tapestore);
// the tests give the recording tape a small cap of their own so no test
// allocates hundreds of MiB.
const rmTestPinCap = 64 << 10

func capPins(h *tapeHarness) {
	h.tape.pinErr = func(payload []byte) error {
		if len(payload) > rmTestPinCap {
			return fmt.Errorf("test host: pinned payload of %d bytes exceeds the %d byte cap", len(payload), rmTestPinCap)
		}
		return nil
	}
}

// fat is n entries of one run whose messages are each size bytes.
func fat(run string, n, size int) []types.RunMemoryEntry {
	es := rmTurn(run, n, "fat")
	for i := range es {
		es[i].Message = json.RawMessage(fmt.Sprintf(`{"role":"user","content":%q}`, strings.Repeat(string(rune('a'+i%26)), size)))
	}
	return es
}

func runMemoryEventCount(h *tapeHarness) int { return len(h.tape.records) }

// Six entries of 20 KiB: each fits the cap, together they do not.
func TestABatchOverTheEventCapIsSplitByBytes(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	capPins(h)
	lowerRunMemoryEventBytes(t, rmTestPinCap/2)
	es := fat("run-bytes", 6, 20<<10)
	got, err := h.store.AppendRunMemoryEntries(ctx, es)
	if err != nil {
		t.Fatalf("a batch of entries that each fit was refused as a whole: %v", err)
	}
	rows, err := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-bytes")
	if err != nil || len(rows) != 6 {
		t.Fatalf("rows = %d, %v; want 6", len(rows), err)
	}
	for i, r := range rows {
		if r.Seq != int64(i+1) || r.EntryID != es[i].EntryID || r.EntryID != got[i].EntryID {
			t.Fatalf("row %d = %s seq %d; want %s seq %d", i, r.EntryID, r.Seq, es[i].EntryID, i+1)
		}
		if i > 0 && r.ParentEntryID != rows[i-1].EntryID {
			t.Fatalf("row %d parent %s, want %s", i, r.ParentEntryID, rows[i-1].EntryID)
		}
	}
	if n := runMemoryEventCount(h); n < 2 {
		t.Fatalf("tape events = %d, want the batch spread over several", n)
	}
}

// An entry that alone is over the cap behaves as the single-entry op always
// did: it is its own op, in its own event, and the host refuses it. Entries
// before it in the list are durable (the old form wrote one event per entry);
// nothing after it is written.
func TestAnEntryOverTheCapAloneIsALoneSingleEntryOp(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	capPins(h)
	lowerRunMemoryEventBytes(t, rmTestPinCap/2)
	es := fat("run-huge", 3, 1<<10)
	es[1] = fat("run-huge", 3, rmTestPinCap+1)[1]
	got, err := h.store.AppendRunMemoryEntries(ctx, es)
	if err == nil {
		t.Fatal("an entry over the host cap was accepted")
	}
	var partial *RunMemoryPartialError
	if !errors.As(err, &partial) || len(partial.Durable) != 1 || partial.Durable[0].EntryID != es[0].EntryID || len(got) != 1 || got[0].EntryID != es[0].EntryID {
		t.Fatalf("partial = %+v, returned %d entries; want the first entry durable and returned", partial, len(got))
	}
	if len(partial.Unknown) != 1 || partial.Unknown[0].EntryID != es[1].EntryID {
		t.Fatalf("unknown = %+v; want the huge entry alone (a pin failure is not proven unwritten)", partial.Unknown)
	}
	rows, _ := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-huge")
	if len(rows) != 1 || rows[0].EntryID != es[0].EntryID {
		t.Fatalf("rows after the refusal = %d; want only the entry before the huge one", len(rows))
	}
	single, many, _ := runMemoryTapeOps(h.store)
	if single != 1 || many != 0 {
		t.Fatalf("ops: %d single, %d batched; want the first entry as a lone single-entry op", single, many)
	}
}

// A batch whose first (here only) event is refused pins no tape event, leaves
// no row, and reports nothing durable.
func TestAFirstEventRefusalPinsNoTapeEventAndLeavesNoRow(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	before := runMemoryEventCount(h)
	h.tape.pinErr = func([]byte) error { return fmt.Errorf("test host: refused") }
	got, err := h.store.AppendRunMemoryEntries(ctx, rmTurn("run-fail", 4, "f"))
	if err == nil {
		t.Fatal("a refused pin was reported as success")
	}
	var partial *RunMemoryPartialError
	if !errors.As(err, &partial) || len(partial.Durable) != 0 || len(got) != 0 {
		t.Fatalf("partial = %+v, returned %d; want nothing durable", partial, len(got))
	}
	if got := runMemoryEventCount(h); got != before {
		t.Fatalf("tape events %d -> %d after a refused batch", before, got)
	}
	if rows, _ := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-fail"); len(rows) != 0 {
		t.Fatalf("%d rows after a refused batch", len(rows))
	}
}

// The byte split replays to the live store.
func TestAByteSplitBatchReplaysToTheLiveStore(t *testing.T) {
	ctx := context.Background()
	lowerRunMemoryEventBytes(t, 48<<10)
	h := newReplayHarness(t, "computer-rm-bytes-replay")
	if _, err := h.live.AppendRunMemoryEntries(ctx, fat("run-r", 7, 20<<10)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.live.AppendRunMemoryEntries(ctx, rmTurn("run-r2", 3, "s")); err != nil {
		t.Fatal(err)
	}
	// 70 small entries: one event of three ops (32, 32, 6).
	if _, err := h.live.AppendRunMemoryEntries(ctx, rmTurn("run-r3", 70, "w")); err != nil {
		t.Fatal(err)
	}
	rebuilt := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, rebuilt); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if live, got := fingerprints(t, h.live), fingerprints(t, rebuilt); len(live) != 80 || !reflect.DeepEqual(live, got) {
		t.Fatalf("rebuilt %d rows, live %d, or they differ", len(got), len(live))
	}
}

// Two runs' batched turns that queue behind a held commit share one tape
// event, each still one batched op, and both are readable once acknowledged.
func TestTwoBatchedRunMemoryTurnsShareOneGroupEvent(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	h.warm()
	gate := h.holdNextCAS()
	leadDone := make(chan error, 1)
	go func() {
		leadDone <- h.store.AppendEvent(ctx, h.event("lead", "run-lead", "owner-1", types.EventRunCompleted, telemetryBase))
	}()
	<-gate.entered
	runs := distinctRunMemoryRuns(h.store, 2)
	done := make(chan error, 2)
	for i, run := range runs {
		i, run := i, run
		go func() {
			_, err := h.store.AppendRunMemoryEntries(ctx, rmTurn(run, 3, "g"))
			done <- err
		}()
		waitFor(t, fmt.Sprintf("turn %d pending", i), 5*time.Second, func() bool { return h.pendingMembers() >= i+1 })
	}
	close(gate.release)
	if err := <-leadDone; err != nil {
		t.Fatal(err)
	}
	for range runs {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	shared := 0
	for _, rec := range h.tape.snapshot() {
		batched := 0
		for _, op := range h.tape.batchOps(t, rec) {
			if string(op.Kind) == wireManyEntries {
				batched++
			}
		}
		if batched == 2 {
			shared++
		}
	}
	if shared != 1 {
		t.Fatalf("%d events hold both batched ops, want 1", shared)
	}
	for _, run := range runs {
		if rows, err := h.store.ListRunMemoryEntries(ctx, "owner-1", run); err != nil || len(rows) != 3 {
			t.Fatalf("run %s rows = %d, %v; want 3", run, len(rows), err)
		}
	}
}

// failCASFrom fails every head CAS from the nth on (1-based) with err.
func failCASFrom(h *tapeHarness, n int, err error) {
	calls := 0
	h.tape.casErr = func(computerevent.CASRequest) error {
		calls++
		if calls >= n {
			return err
		}
		return nil
	}
}

// Six entries of 20 KiB over a 48 KiB budget are three events of two. The
// host refuses the second event for certain: the first two entries are durable
// and returned, the error is typed and says so, nothing is unknown, the third
// event is never sent, and the cause is still reachable.
func TestARefusalAtTheSecondEventReportsTheDurablePrefix(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	lowerRunMemoryEventBytes(t, 48<<10)
	es := fat("run-part", 6, 20<<10)
	cause := &computerevent.CASError{Status: 409, Definite: true, Err: errors.New("test host: refused")}
	failCASFrom(h, 2, cause)
	got, err := h.store.AppendRunMemoryEntries(ctx, es)
	var partial *RunMemoryPartialError
	if !errors.As(err, &partial) {
		t.Fatalf("err = %v; want a *RunMemoryPartialError", err)
	}
	var casErr *computerevent.CASError
	if !errors.As(err, &casErr) || !computerevent.CASRefusedDefinitely(err) {
		t.Fatalf("the cause is not reachable through the partial error: %v", err)
	}
	if len(partial.Durable) != 2 || len(got) != 2 || partial.Total != 6 || len(partial.Unknown) != 0 {
		t.Fatalf("durable %d, returned %d, total %d, unknown %d; want 2, 2, 6, 0", len(partial.Durable), len(got), partial.Total, len(partial.Unknown))
	}
	for i := range got {
		if got[i].EntryID != es[i].EntryID || partial.Durable[i].EntryID != es[i].EntryID {
			t.Fatalf("entry %d = %s, want %s", i, got[i].EntryID, es[i].EntryID)
		}
	}
	rows, _ := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-part")
	if len(rows) != 2 {
		t.Fatalf("rows = %d; want exactly the durable prefix", len(rows))
	}
}

// The same refusal, but the host's answer is lost: the second event's outcome
// is unknown. The first two entries are durable; the next two are reported as
// unknown (they may be durable), not as written or as unwritten, and the last
// two are known unwritten.
func TestAnUnknownOutcomeAtTheSecondEventIsReportedAsUnknown(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	lowerRunMemoryEventBytes(t, 48<<10)
	es := fat("run-unk", 6, 20<<10)
	failCASFrom(h, 2, errors.New("reply lost"))
	got, err := h.store.AppendRunMemoryEntries(ctx, es)
	var partial *RunMemoryPartialError
	if !errors.As(err, &partial) {
		t.Fatalf("err = %v; want a *RunMemoryPartialError", err)
	}
	if len(partial.Durable) != 2 || len(got) != 2 {
		t.Fatalf("durable %d, returned %d; want 2, 2", len(partial.Durable), len(got))
	}
	if len(partial.Unknown) != 2 || partial.Unknown[0].EntryID != es[2].EntryID || partial.Unknown[1].EntryID != es[3].EntryID {
		t.Fatalf("unknown = %+v; want the second event's two entries", partial.Unknown)
	}
	if !partial.OutcomeUnknown() {
		t.Fatal("OutcomeUnknown() = false")
	}
}

// The unbound store writes one entry at a time; a refusal at the second leaves
// the first, and says so in the same typed error.
func TestTheUnboundPathReportsItsDurablePrefixToo(t *testing.T) {
	ctx := context.Background()
	s := openProjectStore(t)
	es := rmTurn("run-unbound", 3, "u")
	es[1].Kind = "" // refused by the single-entry append: kind is required
	got, err := s.AppendRunMemoryEntries(ctx, es)
	var partial *RunMemoryPartialError
	if err == nil || !errors.As(err, &partial) {
		t.Fatalf("err = %v; want a *RunMemoryPartialError", err)
	}
	if len(partial.Durable) != 1 || len(got) != 1 || len(partial.Unknown) != 0 {
		t.Fatalf("durable %d, returned %d, unknown %d; want 1, 1, 0", len(partial.Durable), len(got), len(partial.Unknown))
	}
}

func projsOfSizes(run string, sizes ...int) []computerevent.RunMemoryEntryProjection {
	out := make([]computerevent.RunMemoryEntryProjection, len(sizes))
	for i, n := range sizes {
		out[i] = computerevent.RunMemoryEntryProjection{
			EntryID: fmt.Sprintf("%s-%d", run, i), RunID: run, Seq: int64(i + 1), Kind: "message",
			MessageJSON: strings.Repeat("a", n),
		}
	}
	return out
}

func marshaledSize(p computerevent.RunMemoryEntryProjection) int {
	b, _ := json.Marshal(p)
	return len(b)
}

func eventSizes(evs []runMemoryEvent) []int {
	out := make([]int, len(evs))
	for i, e := range evs {
		out[i] = e.entries
	}
	return out
}

// The budget is inclusive: entries that marshal to exactly the budget are one
// event; one byte less of budget and the last goes to the next.
func TestTheEventBudgetIsInclusive(t *testing.T) {
	ps := projsOfSizes("run-budget", 100, 100, 100)
	total := marshaledSize(ps[0]) + marshaledSize(ps[1]) + marshaledSize(ps[2])
	lowerRunMemoryEventBytes(t, total)
	evs, err := runMemoryEvents(ps)
	if err != nil || !reflect.DeepEqual(eventSizes(evs), []int{3}) {
		t.Fatalf("at the budget: %v, %v; want one event of 3", eventSizes(evs), err)
	}
	lowerRunMemoryEventBytes(t, total-1)
	evs, err = runMemoryEvents(ps)
	if err != nil || !reflect.DeepEqual(eventSizes(evs), []int{2, 1}) {
		t.Fatalf("one under the budget: %v, %v; want events of 2 and 1", eventSizes(evs), err)
	}
	// A single entry exactly at the budget is its own event, not over it.
	lowerRunMemoryEventBytes(t, marshaledSize(ps[0]))
	evs, _ = runMemoryEvents(ps[:1])
	if !reflect.DeepEqual(eventSizes(evs), []int{1}) {
		t.Fatalf("one entry at the budget: %v", eventSizes(evs))
	}
}

// An entry over the budget is alone, and the entries around it are never
// merged into its event: small, huge, small is three events, the huge one a
// single-entry op; huge then small is two.
func TestAnOverBudgetEntryIsNeverMergedWithItsNeighbours(t *testing.T) {
	lowerRunMemoryEventBytes(t, 1000)
	ps := projsOfSizes("run-over", 10, 5000, 10)
	evs, err := runMemoryEvents(ps)
	if err != nil || !reflect.DeepEqual(eventSizes(evs), []int{1, 1, 1}) {
		t.Fatalf("small, huge, small: %v, %v", eventSizes(evs), err)
	}
	if len(evs[1].ops) != 1 || evs[1].ops[0].Kind != computerevent.ProjectionOpRunMemoryEntry {
		t.Fatalf("the huge entry's op = %+v; want one single-entry op", evs[1].ops)
	}
	evs, _ = runMemoryEvents(projsOfSizes("run-over2", 5000, 10))
	if !reflect.DeepEqual(eventSizes(evs), []int{1, 1}) {
		t.Fatalf("huge, small: %v", eventSizes(evs))
	}
	evs, _ = runMemoryEvents(projsOfSizes("run-over3", 10, 10, 5000, 10, 10))
	if !reflect.DeepEqual(eventSizes(evs), []int{2, 1, 2}) {
		t.Fatalf("small, small, huge, small, small: %v", eventSizes(evs))
	}
}

// The 16 MiB budget measured against the real caps. Each case fills one event
// to the real budget, wraps it as the projection batch the tape pins, seals it
// with the real cipher, and takes the size the strictest cap sees: the
// replay's FetchPayload response carries the envelope as base64 in JSON. Cases:
// random bytes as base64 text (the least compressible entry text the store
// holds; image bytes in a message are this), and text of characters JSON
// escapes (quotes and angle brackets: the most expanded). About 100 MiB of
// transient memory; the real size is the point, so it is not lowered.
func TestAnEventAtTheBudgetStaysUnderTheRealCaps(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates about 100 MiB")
	}
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-budget", bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	const piece = 1 << 20
	cases := []struct {
		name string
		text func(n int) string
	}{
		{"incompressible", func(n int) string {
			raw := make([]byte, n*3/4)
			if _, err := rand.Read(raw); err != nil {
				t.Fatal(err)
			}
			return base64.StdEncoding.EncodeToString(raw)
		}},
		{"escaped", func(n int) string {
			raw := make([]byte, n)
			if _, err := rand.Read(raw); err != nil {
				t.Fatal(err)
			}
			const set = `"<>&\`
			for i, b := range raw {
				raw[i] = set[int(b)%len(set)]
			}
			return string(raw)
		}},
	}
	for _, c := range cases {
		var ps []computerevent.RunMemoryEntryProjection
		for i := 0; ; i++ {
			msg, _ := json.Marshal(map[string]string{"role": "user", "content": c.text(piece)})
			p := computerevent.RunMemoryEntryProjection{EntryID: fmt.Sprintf("%s-%d", c.name, i), RunID: "run-" + c.name, Seq: int64(i + 1), Kind: "message", MessageJSON: string(msg)}
			if marshaledSize(p)*(len(ps)+1) > runMemoryEventMaxBytes+piece {
				break
			}
			ps = append(ps, p)
		}
		evs, err := runMemoryEvents(ps)
		if err != nil || len(evs) < 1 {
			t.Fatalf("%s: %v", c.name, err)
		}
		ev := evs[0]
		plain, err := json.Marshal(computerevent.ProjectionBatch{Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2, ComputerID: "computer-budget", EventID: "ev", Ops: ev.ops})
		if err != nil {
			t.Fatal(err)
		}
		envelope, _, err := cipher.Encrypt(context.Background(), "computer-budget", "ev", computerevent.ProjectionBatchMediaType, "private", plain)
		if err != nil {
			t.Fatal(err)
		}
		response := (len(envelope) + 2) / 3 * 4 // payload_base64 of the envelope
		t.Logf("%s: %d entries, plaintext %d, envelope %d, FetchPayload response ~%d bytes (cap %d)", c.name, ev.entries, len(plain), len(envelope), response, tapestore.MaxRecordBytes)
		if len(plain) > computerevent.MaxPrivatePlaintextBytes || len(envelope) >= tapestore.MaxRecordBytes || response >= computerevent.EventPayloadMaxResponseBytes {
			t.Fatalf("%s: an event at the budget exceeds a real cap", c.name)
		}
		if growth := len(plain) - runMemoryEventMaxBytes; growth > 1<<10 {
			t.Fatalf("%s: framing added %d bytes over the budget", c.name, growth)
		}
	}
}
