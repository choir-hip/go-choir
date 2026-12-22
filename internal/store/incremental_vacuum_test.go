package store

// Continuous incremental vacuum (compact.go, telemetry_retire.go,
// run_memory_retire.go). Failure list, written before the code:
//
//   - V1: a wake that runs RetireTelemetry and gets an error after committing
//     ops skips reclaimFreePages, so the pages those ops freed stay in
//     state.db until the next wake;
//   - V2: pages freed by a previous interrupted wake are not returned at the
//     start of the next wake, but wait for a long run-memory backlog;
//   - V3: RetireRunMemory never reclaims until its whole pass/wake ends, so a
//     deploy interrupting it pins the freed pages;
//   - V4: cancellation during retirement hangs in interim vacuum pacing;
//   - V5: a non-incremental (auto_vacuum=0) file is changed or returns an
//     error instead of being a clean no-op;
//   - V6: a concurrent reader/snapshot is corrupted or sees different rows
//     while incremental_vacuum runs under WAL;
//   - V7: backlog passes do not reclaim between passes, or an already
//     cancelled context enters vacuum pacing on shutdown.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// newIncrementalTapeHarness is newTapeHarness on a state.db created with
// auto_vacuum=INCREMENTAL from the start (a compacted/split file), so deletes
// leave reclaimable freelist pages.
func newIncrementalTapeHarness(t *testing.T) *tapeHarness {
	t.Helper()
	path := testStorePath(t)
	cleanupTestStorePath(path)
	t.Cleanup(func() { cleanupTestStorePath(path) })
	statePath := StateDBPath(path)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", statePath)
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	if _, err := raw.Exec(`PRAGMA auto_vacuum=INCREMENTAL`); err != nil {
		t.Fatal(err)
	}
	// The header keeps auto_vacuum across connections once a schema page has
	// been written. The seed table stays through Open (an empty file loses
	// it) and is dropped from the live store right after.
	if _, err := raw.Exec(`CREATE TABLE _vac_seed (id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	h := &tapeHarness{t: t, path: path, computerID: "computer-telemetry", tape: newRecordingTape(t)}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	h.store = s
	var av int
	if err := s.db.QueryRow(`PRAGMA auto_vacuum`).Scan(&av); err != nil || av != 2 {
		t.Fatalf("test premise: auto_vacuum = %d (%v), want 2 (INCREMENTAL)", av, err)
	}
	if _, err := s.db.Exec(`DROP TABLE _vac_seed`); err != nil {
		t.Fatal(err)
	}
	prepareGenesis(t, s, h.computerID, "genesis-telemetry")
	h.bind()
	t.Cleanup(func() { _ = h.store.Close() })
	return h
}

func createVacuumProbeRows(t *testing.T, s *Store, rows int) {
	t.Helper()
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS vacuum_probe (id INTEGER PRIMARY KEY, payload TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE c(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM c WHERE i < ?)
INSERT INTO vacuum_probe (id, payload) SELECT i, hex(zeroblob(2000)) FROM c`, rows-1); err != nil {
		t.Fatal(err)
	}
}

func deleteVacuumProbeRows(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`DELETE FROM vacuum_probe`); err != nil {
		t.Fatal(err)
	}
}

func checkpointVacuumTestTruncate(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
}

func vacuumTestFreelist(t *testing.T, s *Store) int64 {
	t.Helper()
	var n int64
	if err := s.db.QueryRow(`PRAGMA freelist_count`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// seedRunMemoryNoRecordRows inserts old runs with big message bodies directly:
// retirement deletes them by loop id, so the test does not need a tape entry
// for every seeded row.
func seedRunMemoryNoRecordRows(t *testing.T, s *Store, runs, entries, msgBytes int, at time.Time) {
	t.Helper()
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	msg := fmt.Sprintf(`{"text":%q}`, strings.Repeat("m", msgBytes))
	for r := 0; r < runs; r++ {
		runID := fmt.Sprintf("vac-run-%03d", r)
		for e := 1; e <= entries; e++ {
			if _, err := tx.Exec(`INSERT INTO run_memory_entries
				(entry_id, loop_id, owner_id, agent_id, seq, kind, role, message_json, created_at)
				VALUES (?, ?, 'owner-1', 'worker-vac', ?, 'message', 'user', ?, ?)`,
				fmt.Sprintf("%s-e%d", runID, e), runID, e, msg, at.UTC()); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func failProjectionCASFrom(h *tapeHarness, n int, err error) {
	calls := 0
	h.tape.casErr = func(req computerevent.CASRequest) error {
		if req.Event.EventKind != computerevent.EventProjectionBatchRecorded {
			return nil
		}
		calls++
		if calls >= n {
			return err
		}
		return nil
	}
}

// V1: RetireTelemetry commits one op that frees pages and then fails on the
// next; the wake still reclaims the freed pages before continuing.
func TestRetireTelemetryErrorReclaimsCommittedFreePages(t *testing.T) {
	withRetireKnobs(t)
	clearRetireWatermarks()
	t.Cleanup(clearRetireWatermarks)
	h := newIncrementalTapeHarness(t)
	retireSeed(t, h, []retireEvent{
		{id: "inv-old-vac", kind: types.EventToolInvoked, at: retireBase},
		{id: "cell-old-vac", kind: types.EventDeskCell, at: retireBase},
	})
	createVacuumProbeRows(t, h.store, 1500)
	checkpointVacuumTestTruncate(t, h.store)
	before := fileSize(t, h.store.statePath)
	if free := vacuumTestFreelist(t, h.store); free != 0 {
		t.Fatalf("test premise: freelist %d before wake, want 0", free)
	}
	// Free the probe pages inside RetireTelemetry, after the wake-start
	// reclaim has already found nothing to do.
	hookDone := make(chan error, 1)
	var once sync.Once
	retireProbeHook = func(computerevent.ObjectRetireProjection, bool) {
		once.Do(func() {
			_, err := h.store.db.Exec(`DELETE FROM vacuum_probe`)
			hookDone <- err
		})
	}
	t.Cleanup(func() { retireProbeHook = nil })
	// The first retire op's projection batch commits; the second is refused.
	failProjectionCASFrom(h, 2, &computerevent.CASError{Status: 409, Definite: true, Err: errors.New("test host: refused")})
	delay := telemetryRetireFirstDelay
	t.Cleanup(func() { telemetryRetireFirstDelay = delay })
	telemetryRetireFirstDelay = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.store.StartTelemetryRetirement(ctx, nil, nil)
	select {
	case err := <-hookDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("telemetry retirement probe hook did not run")
	}
	waitFor(t, "reclaim after a telemetry retirement error", 30*time.Second, func() bool {
		return h.store.IncrementalVacuumStats().PagesReturned > 0
	})
	st := h.store.IncrementalVacuumStats()
	if st.Runs < 2 {
		t.Fatalf("incremental vacuum runs = %d, want the wake-start and error-path runs", st.Runs)
	}
	if st.LastAt == nil {
		t.Fatal("last_incremental_vacuum_at not recorded")
	}
	if after := fileSize(t, h.store.statePath); after >= before {
		t.Fatalf("state.db %d -> %d bytes; the error-path reclaim did not shrink it", before, after)
	}
	if got := h.store.TelemetryStats().IncrementalVacuum.PagesReturned; got != st.PagesReturned {
		t.Fatalf("TelemetryStats incremental pages = %d, want %d", got, st.PagesReturned)
	}
}

// V2: pages already on the freelist when a wake starts are reclaimed at the
// wake start, before a slow/blocked run-memory backlog finishes.
func TestWakeReclaimsFreelistBeforeBlockedRunMemoryBacklog(t *testing.T) {
	h := newIncrementalTapeHarness(t)
	createVacuumProbeRows(t, h.store, 1500)
	deleteVacuumProbeRows(t, h.store)
	checkpointVacuumTestTruncate(t, h.store)
	if free := vacuumTestFreelist(t, h.store); free < 1000 {
		t.Fatalf("test premise: freelist %d pages, want >= 1000", free)
	}
	before := fileSize(t, h.store.statePath)

	delay, backlog, done := telemetryRetireFirstDelay, retireRunMemoryBacklogFn, retirementWakeDone
	t.Cleanup(func() { telemetryRetireFirstDelay, retireRunMemoryBacklogFn, retirementWakeDone = delay, backlog, done })
	telemetryRetireFirstDelay = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	retireRunMemoryBacklogFn = func(_ *Store, wakeCtx context.Context, _ func() bool) (int, int, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return 0, 1, nil
		case <-wakeCtx.Done():
			return 0, 1, wakeCtx.Err()
		}
	}
	finished := make(chan struct{}, 1)
	retirementWakeDone = func() {
		select {
		case finished <- struct{}{}:
		default:
		}
	}
	h.store.StartTelemetryRetirement(ctx, nil, nil)
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("the backlog did not start")
	}
	// The backlog is blocked now; the wake-start reclaim must already have
	// returned the pre-existing freelist pages.
	st := h.store.IncrementalVacuumStats()
	if st.Runs == 0 || st.PagesReturned == 0 {
		t.Fatalf("wake-start reclaim stats = %+v; want pages returned before the backlog ran", st)
	}
	if after := fileSize(t, h.store.statePath); after >= before {
		t.Fatalf("state.db %d -> %d bytes while backlog blocked; pages not returned to the filesystem", before, after)
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(30 * time.Second):
		t.Fatal("the wake did not finish after the backlog was released")
	}
}

// V3: interim reclamation inside RetireRunMemory triggers every
// runMemoryReclaimEveryOps committed ops and physically shrinks state.db.
func TestRetireRunMemoryInterimReclaimsAndShrinks(t *testing.T) {
	withRetireKnobs(t)
	oldEvery, oldMax := runMemoryReclaimEveryOps, runMemoryInterimVacuumMaxPages
	oldChunk, oldPause := incrementalVacuumChunk, incrementalVacuumPause
	t.Cleanup(func() {
		runMemoryReclaimEveryOps, runMemoryInterimVacuumMaxPages = oldEvery, oldMax
		incrementalVacuumChunk, incrementalVacuumPause = oldChunk, oldPause
	})
	runMemoryReclaimEveryOps = 2
	incrementalVacuumPause = 0
	h := newIncrementalTapeHarness(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	// 30 runs = 3 ops of 10; the first two ops free ~6.4 MB.
	seedRunMemoryNoRecordRows(t, h.store, 30, 4, 80<<10, now.Add(-40*24*time.Hour))
	checkpointVacuumTestTruncate(t, h.store)
	before := fileSize(t, h.store.statePath)
	ops, err := h.store.RetireRunMemory(context.Background(), now)
	if err != nil || ops != 3 {
		t.Fatalf("RetireRunMemory = %d, %v; want 3 ops", ops, err)
	}
	st := h.store.IncrementalVacuumStats()
	if st.Runs == 0 || st.PagesReturned == 0 {
		t.Fatalf("interim reclaim stats = %+v; want pages returned", st)
	}
	if after := fileSize(t, h.store.statePath); after >= before {
		t.Fatalf("state.db %d -> %d bytes; interim reclaim did not physically shrink it", before, after)
	}
}

// V4: cancelling during an interim vacuum returns promptly, never waiting out
// the vacuum pause.
func TestRetireRunMemoryCancellationExitsPromptlyDuringInterimVacuum(t *testing.T) {
	withRetireKnobs(t)
	oldEvery, oldChunk, oldPause := runMemoryReclaimEveryOps, incrementalVacuumChunk, incrementalVacuumPause
	t.Cleanup(func() {
		runMemoryReclaimEveryOps, incrementalVacuumChunk, incrementalVacuumPause = oldEvery, oldChunk, oldPause
	})
	runMemoryReclaimEveryOps = 1
	incrementalVacuumChunk = 1
	incrementalVacuumPause = 30 * time.Second
	h := newIncrementalTapeHarness(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	seedRunMemoryNoRecordRows(t, h.store, 10, 1, 1024, now.Add(-40*24*time.Hour))
	createVacuumProbeRows(t, h.store, 200)
	deleteVacuumProbeRows(t, h.store)
	checkpointVacuumTestTruncate(t, h.store)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		ops int
		err error
	}
	done := make(chan result, 1)
	go func() {
		ops, err := h.store.RetireRunMemory(ctx, now)
		done <- result{ops: ops, err: err}
	}()
	waitFor(t, "interim reclaim to start", 15*time.Second, func() bool {
		return h.store.IncrementalVacuumStats().Runs > 0
	})
	start := time.Now()
	cancel()
	select {
	case r := <-done:
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("RetireRunMemory took %s after cancellation during interim vacuum", elapsed)
		}
		if r.ops != 1 {
			t.Fatalf("ops = %d, want 1 committed before the cancelled reclaim", r.ops)
		}
		if !errors.Is(r.err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RetireRunMemory hung after cancellation during interim vacuum")
	}
}

// V5: a non-incremental file is a clean no-op, and the accessors are safe on
// a nil store.
func TestReclaimFreePagesNoOpOnNonIncrementalStore(t *testing.T) {
	h := newTapeHarness(t)
	createVacuumProbeRows(t, h.store, 100)
	deleteVacuumProbeRows(t, h.store)
	checkpointVacuumTestTruncate(t, h.store)
	var av int
	if err := h.store.db.QueryRow(`PRAGMA auto_vacuum`).Scan(&av); err != nil || av != 0 {
		t.Fatalf("test premise: auto_vacuum = %d (%v), want 0", av, err)
	}
	before := fileSize(t, h.store.statePath)
	if freed, err := h.store.reclaimFreePagesBounded(context.Background(), 1000); err != nil || freed != 0 {
		t.Fatalf("reclaimFreePagesBounded on auto_vacuum=0 = %d, %v; want 0, nil", freed, err)
	}
	if freed, err := h.store.reclaimFreePages(context.Background()); err != nil || freed != 0 {
		t.Fatalf("reclaimFreePages on auto_vacuum=0 = %d, %v; want 0, nil", freed, err)
	}
	st := h.store.IncrementalVacuumStats()
	if st.Runs != 0 || st.PagesReturned != 0 || st.LastAt != nil {
		t.Fatalf("non-incremental store recorded vacuum stats: %+v", st)
	}
	if after := fileSize(t, h.store.statePath); after != before {
		t.Fatalf("non-incremental state.db %d -> %d bytes; want unchanged", before, after)
	}
	var nilStore *Store
	if freed, err := nilStore.reclaimFreePagesBounded(context.Background(), 10); freed != 0 || err != nil {
		t.Fatalf("nil store reclaim = %d, %v; want 0, nil", freed, err)
	}
	if nst := nilStore.IncrementalVacuumStats(); nst.Runs != 0 || nst.PagesReturned != 0 || nst.LastAt != nil {
		t.Fatalf("nil store stats = %+v", nst)
	}
}

// V6: an open reader transaction keeps its snapshot while
// incremental_vacuum runs on the write connection (the WAL snapshot
// capture's shape).
func TestReclaimFreePagesWithAReaderSnapshotIsSafe(t *testing.T) {
	ctx := context.Background()
	h := newIncrementalTapeHarness(t)
	createVacuumProbeRows(t, h.store, 600)
	checkpointVacuumTestTruncate(t, h.store)
	tx, err := h.store.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var before int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM vacuum_probe`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	deleteVacuumProbeRows(t, h.store)
	freed, err := h.store.reclaimFreePagesBounded(ctx, 100000)
	if err != nil || freed == 0 {
		t.Fatalf("concurrent reclaim = %d pages, %v; want > 0, nil", freed, err)
	}
	var during int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM vacuum_probe`).Scan(&during); err != nil {
		t.Fatalf("reader during incremental_vacuum: %v", err)
	}
	if during != before {
		t.Fatalf("reader snapshot saw %d rows, want %d", during, before)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var after int
	if err := h.store.readDB.QueryRow(`SELECT COUNT(*) FROM vacuum_probe`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != 0 {
		t.Fatalf("new reader saw %d rows, want 0", after)
	}
}

// V7: a backlog pass reclaims between passes, and an already cancelled
// context never enters vacuum pacing or changes the counters.
func TestBacklogReclaimsBetweenPassesAndSkipsOnCancelledShutdown(t *testing.T) {
	withRetireKnobs(t)
	oldEvery, oldMaxOps, oldGap, oldPause := runMemoryReclaimEveryOps, runMemoryRetireMaxOps, runMemoryCatchUpGap, incrementalVacuumPause
	t.Cleanup(func() {
		runMemoryReclaimEveryOps, runMemoryRetireMaxOps, runMemoryCatchUpGap, incrementalVacuumPause = oldEvery, oldMaxOps, oldGap, oldPause
	})
	runMemoryReclaimEveryOps = 100000 // no interim inside a pass
	runMemoryRetireMaxOps = 1         // 100 runs a pass
	runMemoryCatchUpGap = time.Hour
	incrementalVacuumPause = 0
	h := newIncrementalTapeHarness(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	seedRunMemoryNoRecordRows(t, h.store, 110, 1, 512, now.Add(-40*24*time.Hour))
	createVacuumProbeRows(t, h.store, 1500)
	deleteVacuumProbeRows(t, h.store)
	checkpointVacuumTestTruncate(t, h.store)
	before := fileSize(t, h.store.statePath)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		ops, passes int
		err         error
	}
	done := make(chan result, 1)
	go func() {
		ops, passes, err := h.store.RetireRunMemoryBacklog(ctx, now, runMemoryCatchUpGap, nil)
		done <- result{ops: ops, passes: passes, err: err}
	}()
	waitFor(t, "between-pass reclaim", 15*time.Second, func() bool {
		return h.store.IncrementalVacuumStats().PagesReturned > 0
	})
	if after := fileSize(t, h.store.statePath); after >= before {
		t.Fatalf("state.db %d -> %d bytes after the first pass; between-pass reclaim did not shrink it", before, after)
	}
	cancel()
	select {
	case r := <-done:
		if r.passes != 1 || r.ops != 10 {
			t.Fatalf("backlog = %d ops in %d passes, %v; want 10 ops in 1 pass", r.ops, r.passes, r.err)
		}
		if !errors.Is(r.err, context.Canceled) {
			t.Fatalf("backlog err = %v, want context.Canceled", r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("backlog did not exit after cancellation")
	}
	// Already-cancelled context: prompt return, no interim reclaim call.
	runsBefore := h.store.IncrementalVacuumStats().Runs
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	start := time.Now()
	_, _, err := h.store.RetireRunMemoryBacklog(cancelled, now, time.Hour, nil)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("cancelled backlog took %s", elapsed)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled backlog err = %v, want context.Canceled", err)
	}
	if runs := h.store.IncrementalVacuumStats().Runs; runs != runsBefore {
		t.Fatalf("cancelled backlog ran incremental vacuum: runs %d -> %d", runsBefore, runs)
	}
}

// A partial backlog error still reclaims pages the committed ops freed, as
// long as the context is alive.
func TestBacklogReclaimsAfterPartialError(t *testing.T) {
	withRetireKnobs(t)
	oldEvery, oldPause := runMemoryReclaimEveryOps, incrementalVacuumPause
	t.Cleanup(func() { runMemoryReclaimEveryOps, incrementalVacuumPause = oldEvery, oldPause })
	runMemoryReclaimEveryOps = 100000
	incrementalVacuumPause = 0
	h := newIncrementalTapeHarness(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	seedRunMemoryNoRecordRows(t, h.store, 20, 1, 512, now.Add(-40*24*time.Hour))
	createVacuumProbeRows(t, h.store, 1500)
	deleteVacuumProbeRows(t, h.store)
	checkpointVacuumTestTruncate(t, h.store)
	before := fileSize(t, h.store.statePath)
	failProjectionCASFrom(h, 2, errors.New("test host: refused"))
	ctx := context.Background()
	ops, passes, err := h.store.RetireRunMemoryBacklog(ctx, now, time.Millisecond, nil)
	if err == nil {
		t.Fatal("the backlog did not report the refused second op")
	}
	if ops != 1 || passes != 1 {
		t.Fatalf("backlog = %d ops in %d passes, %v; want 1 op in 1 pass", ops, passes, err)
	}
	st := h.store.IncrementalVacuumStats()
	if st.PagesReturned == 0 {
		t.Fatal("no pages reclaimed after the partial backlog error")
	}
	if after := fileSize(t, h.store.statePath); after >= before {
		t.Fatalf("state.db %d -> %d bytes after partial error; reclaim did not shrink it", before, after)
	}
}
