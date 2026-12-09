package store

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// K7 W1: a turn's run-memory entries reach the tape as one op. These tests
// name the kinds by their wire strings, so a build that does not write the
// batched form fails them by count, not by compile error.
const (
	wireOneEntry     = "run_memory_entry_recorded"
	wireManyEntries  = "run_memory_entries_recorded"
	rmOpsFamilyKey   = "run_memory"
	rmTurnEntryCount = 3
)

func rmTurn(run string, n int, tag string) []types.RunMemoryEntry {
	out := make([]types.RunMemoryEntry, 0, n)
	for i := 0; i < n; i++ {
		role := "user"
		if i%2 == 0 {
			role = "assistant"
		}
		out = append(out, types.RunMemoryEntry{
			EntryID: fmt.Sprintf("%s-%s-%d", run, tag, i), RunID: run, OwnerID: "owner-1", AgentID: "agent-1",
			Kind: types.RunMemoryEntryMessage, Role: role,
			Message: json.RawMessage(fmt.Sprintf(`{"role":%q,"content":"%s %d"}`, role, tag, i)),
		})
	}
	return out
}

// projections numbers entries of one run from seq start (parent prev) the way
// the store's writer does, as the rows a tape op carries.
func projections(t *testing.T, entries []types.RunMemoryEntry, start int64, prev string) []computerevent.RunMemoryEntryProjection {
	t.Helper()
	out := make([]computerevent.RunMemoryEntryProjection, 0, len(entries))
	for i, e := range entries {
		item, err := normalizeRunMemoryEntry(e)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, computerevent.RunMemoryEntryProjection{
			EntryID: item.entry.EntryID, RunID: item.entry.RunID, OwnerID: item.entry.OwnerID, AgentID: item.entry.AgentID,
			ParentEntryID: prev, Seq: start + int64(i), Kind: string(item.entry.Kind), Role: item.entry.Role,
			MessageJSON: item.messageJSON, DetailsJSON: item.detailsJSON, CreatedAt: item.entry.CreatedAt.UTC().Format(time.RFC3339Nano),
		})
		prev = item.entry.EntryID
	}
	return out
}

// appendAs writes entries as the tape op kind a binary of that form would:
// one single-entry op each, or one batched op. The writer of this build
// still emits the single-entry kind; these tests write the batched kind
// directly, as a later build's writer will.
func appendAs(t *testing.T, s *Store, batched bool, entries []types.RunMemoryEntry, start int64, prev string) {
	t.Helper()
	ps := projections(t, entries, start, prev)
	var ops []computerevent.ProjectionOp
	if batched {
		body, _ := json.Marshal(computerevent.RunMemoryEntriesProjection{Entries: ps})
		ops = append(ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpRunMemoryEntries, CanonicalID: ps[0].EntryID, Body: body})
	} else {
		for _, p := range ps {
			body, _ := json.Marshal(p)
			ops = append(ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpRunMemoryEntry, CanonicalID: p.EntryID, Body: body})
		}
	}
	if err := s.AppendProjectionOps(context.Background(), ops); err != nil {
		t.Fatal(err)
	}
}

// runMemoryTapeOps is the run-memory ops the tape has taken, by wire kind.
func runMemoryTapeOps(s *Store) (single, many, total int64) {
	st := s.TelemetryStats()
	return st.TapeOpsByKind[wireOneEntry], st.TapeOpsByKind[wireManyEntries], st.TapeOpsByFamily[rmOpsFamilyKey]
}

// Group commit: two runs' turns written together share one event and each is
// still one op.
func TestBatchedRunMemoryOpsGroupLikeSingleOnes(t *testing.T) {
	yes := []computerevent.ProjectionOp{{Kind: wireManyEntries}}
	if !groupableOps(yes) {
		t.Fatal("the batched run-memory op does not group, want it to like the single-entry op")
	}
	if got := opFamily(yes[0]); got != "run_memory" {
		t.Fatalf("family of the batched op = %q, want run_memory", got)
	}
}

// The op's own rules: it holds entries, no more than the cap, and a changed
// row on a second projection is a mismatch, as for the single-entry op.
func TestBatchedRunMemoryOpValidationAndMismatch(t *testing.T) {
	for name, body := range map[string]string{
		"empty list":    `{"entries":[]}`,
		"no list":       `{}`,
		"not an object": `[1]`,
		"over the cap":  overCapBody(),
	} {
		if _, err := computerevent.DecodeRunMemoryEntries(json.RawMessage(body)); err == nil {
			t.Errorf("%s: decoded, want refused", name)
		}
	}
	ctx := context.Background()
	s := openProjectStore(t)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	entry := func(msg string) computerevent.RunMemoryEntryProjection {
		return computerevent.RunMemoryEntryProjection{EntryID: "m-1", RunID: "r", OwnerID: "o", Seq: 1, Kind: "message", Role: "user", MessageJSON: msg, DetailsJSON: "{}", CreatedAt: "2026-12-08T00:00:00Z"}
	}
	body := func(es ...computerevent.RunMemoryEntryProjection) json.RawMessage {
		b, _ := json.Marshal(computerevent.RunMemoryEntriesProjection{Entries: es})
		return b
	}
	if err := projectRunMemoryEntries(ctx, tx, body(entry("a"))); err != nil {
		t.Fatal(err)
	}
	if err := projectRunMemoryEntries(ctx, tx, body(entry("a"))); err != nil {
		t.Fatalf("the same row again: %v, want a no-op", err)
	}
	if err := projectRunMemoryEntries(ctx, tx, body(entry("b"))); !errors.Is(err, computerevent.ErrProjectionMismatch) {
		t.Fatalf("a changed row: %v, want ErrProjectionMismatch", err)
	}
}

func overCapBody() string {
	es := make([]computerevent.RunMemoryEntryProjection, computerevent.RunMemoryEntriesMax+1)
	b, _ := json.Marshal(computerevent.RunMemoryEntriesProjection{Entries: es})
	return string(b)
}

// replayHarness is a live store whose tape a second store can be rebuilt from.
type replayHarness struct {
	live     *Store
	appender *computerevent.ComputerEventAppender
}

func newReplayHarness(t *testing.T, computerID string) *replayHarness {
	t.Helper()
	live := openProjectStore(t)
	genesis := prepareGenesisRequest(t, live, computerID, "genesis-"+computerID)
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer := computerevent.SigningKey{SignerRef: computerevent.SignerRef{SignerDomain: "platform-control", KeyID: "test"}, PrivateKey: privateKey}
	cas := &tapeRecorder{liveTapeCAS: liveTapeCAS{signer: signer, projection: live}}
	cas.events = append(cas.events, genesis)
	reader := computerevent.NewMemoryArtifactReader()
	appender, err := computerevent.NewComputerEventAppender(computerID, payloadKeepingPinner{liveTapePinner{signer: signer}, reader}, live, cas, liveTapeVerifier{})
	if err != nil {
		t.Fatal(err)
	}
	appender.SetPayloadResolver(reader, nil)
	if err := live.BindProjectionTape(computerID, appender); err != nil {
		t.Fatal(err)
	}
	return &replayHarness{live: live, appender: appender}
}

func fingerprints(t *testing.T, s *Store) []RunMemoryEntryFingerprint {
	t.Helper()
	fp, err := s.ListRunMemoryEntryFingerprints(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return fp
}

// A rebuilt store equals the live one (must_preserve), across a tape that holds
// both forms: single-entry ops (today's tapes) and batched ops (new ones), a
// and a compaction. (A retirement is replayed by its own test, in
// run_memory_one_op_writer_test.go, over rows the real writer wrote.)
func TestARebuiltStoreEqualsTheLiveOneAcrossBothRunMemoryForms(t *testing.T) {
	ctx := context.Background()
	h := newReplayHarness(t, "computer-rm-replay")
	// Old form, as every tape written so far holds it: one op per entry.
	appendAs(t, h.live, false, rmTurn("run-old", 3, "old"), 1, "")
	// New form, on the same run after the old entries and on another run.
	appendAs(t, h.live, true, rmTurn("run-old", 2, "new"), 4, "run-old-old-2")
	appendAs(t, h.live, true, rmTurn("run-new", 4, "n"), 1, "")
	appendAs(t, h.live, false, []types.RunMemoryEntry{{EntryID: "run-new-c", RunID: "run-new", OwnerID: "owner-1", AgentID: "agent-1", Kind: types.RunMemoryEntryCompaction, Summary: "s", FirstKeptEntryID: "run-new-n-2", Reason: "threshold"}}, 5, "run-new-n-3")
	if _, many, _ := runMemoryTapeOps(h.live); many != 2 {
		t.Fatalf("the tape holds %d batched ops, want 2: the test would not cover the new form", many)
	}
	replayed := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, replayed); err != nil {
		t.Fatalf("replay from zero: %v", err)
	}
	if live, got := fingerprints(t, h.live), fingerprints(t, replayed); len(live) != 10 || !reflect.DeepEqual(live, got) {
		t.Fatalf("rebuilt run memory differs from the live one:\n live %d rows %+v\n got  %d rows %+v", len(live), live, len(got), got)
	}
	for _, run := range []string{"run-old", "run-new"} {
		a, _ := h.live.ListRunMemoryEntries(ctx, "owner-1", run)
		b, err := replayed.ListRunMemoryEntries(ctx, "owner-1", run)
		if err != nil || !reflect.DeepEqual(a, b) {
			t.Fatalf("run %s read back differs after replay: %v", run, err)
		}
	}
}

// Retention's run-memory retire rule is keyed on the run, not on the op kind
// that wrote the rows: a run written in the batched form retires, and the
// retirement replays.
func TestRetireRemovesRunsWrittenInTheBatchedForm(t *testing.T) {
	ctx := context.Background()
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	old := now.Add(-40 * 24 * time.Hour)
	es := rmTurn("run-retire", 3, "r")
	for i := range es {
		es[i].CreatedAt = old.Add(time.Duration(i) * time.Second)
	}
	appendAs(t, h.store, true, es, 1, "")
	if _, many, _ := runMemoryTapeOps(h.store); many != 1 {
		t.Fatalf("batched ops = %d, want 1", many)
	}
	// A finished run, old: the retire selection names it. (The run record is
	// what retention reads for a run's state.)
	finishedAt := old
	if err := h.store.CreateRun(ctx, types.RunRecord{RunID: "run-retire", OwnerID: "owner-1", AgentID: "agent-1", ComputerID: "computer-1", State: types.RunCompleted, CreatedAt: old, UpdatedAt: old, FinishedAt: &finishedAt}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.RetireRunMemory(ctx, now); err != nil {
		t.Fatal(err)
	}
	if rows, err := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-retire"); err != nil || len(rows) != 0 {
		t.Fatalf("after retirement %d rows remain, %v; want 0", len(rows), err)
	}
}

// A batched op is one transaction with its batch: when entry k mismatches a
// row already there, the entries before it in the same op are not left behind.
// Rows are ordered by seq within a run (reads) and by created_at then seq for
// the per-agent kind reads (ListRunMemoryEntriesForAgent); a batch carries both
// in write order, so neither order changes.
func TestABatchedOpWithAMismatchingEntryLeavesNoEarlierEntry(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	appendAs(t, h.store, false, rmTurn("run-m", 1, "exist"), 1, "")
	es := rmTurn("run-m", 3, "bad")
	ps := projections(t, es, 2, "run-m-exist-0")
	clash := projections(t, rmTurn("run-m", 1, "exist"), 1, "")[0]
	clash.MessageJSON = `{"role":"assistant","content":"changed"}` // same id, a different row
	ps[2] = clash
	body, _ := json.Marshal(computerevent.RunMemoryEntriesProjection{Entries: ps})
	err := h.store.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpRunMemoryEntries, CanonicalID: ps[0].EntryID, Body: body}})
	if err == nil {
		t.Fatal("a batch holding a changed row was accepted")
	}
	rows, lerr := h.store.ListRunMemoryEntries(ctx, "owner-1", "run-m")
	if lerr != nil || len(rows) != 1 || rows[0].EntryID != "run-m-exist-0" {
		t.Fatalf("rows after the refused batch = %+v, %v; want only the first entry", rows, lerr)
	}
}

// The counters count a batched op's entries by kind and the op once, so
// run_memory_ops_by_kind keeps meaning "entries" and the op family counts ops.
func TestBatchedRunMemoryOpCountsEntriesByKindAndOneOp(t *testing.T) {
	h := newTapeHarness(t)
	appendAs(t, h.store, true, rmTurn("run-c", 3, "c"), 1, "")
	if got := h.store.TelemetryStats().RunMemoryOpsByKind["message"]; got != 3 {
		t.Fatalf("run_memory_ops_by_kind[message] = %d, want 3 (one per entry)", got)
	}
	if _, many, total := runMemoryTapeOps(h.store); many != 1 || total != 1 {
		t.Fatalf("ops: %d batched, %d in the family; want 1 and 1", many, total)
	}
}
