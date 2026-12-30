package store

// Failure list for the independent WAL maintenance relief candidate (written
// before the code; claim 20261230T0008Z-k23-wal-maintenance-relief):
//   - WM1 (Real concurrent traffic relief): Under continuous writers on s.db
//     and repeated short readers on s.ReadDB() after a long reader pins the
//     WAL past triggerBytes (>64 MiB), the independent maintenance worker fails
//     to backfill via PASSIVE off the write pool, reset via non-waiting
//     TRUNCATE once caught up, and shrink state.db-wal without data loss or
//     manual WAL file manipulation;
//   - WM2 (Writer latency & progress during PASSIVE backfill): Running PASSIVE
//     monopolizes s.db (the single write-pool connection) or stalls concurrent
//     writers during backfill instead of allowing continuous commits off-pool;
//   - WM3 (Pinned reader -> non-waiting backoff): When a long active reader
//     pins an old read mark, maintenance attempts TRUNCATE before catching up,
//     spins, or blocks writers instead of stopping after bounded PASSIVE and
//     recovering cleanly once the reader releases;
//   - WM4 (Bounded checkpoint failure & backoff): Repeated maintenance errors
//     panic, leak connections, or fail to apply capped exponential backoff and
//     reset ConsecutiveFailures on recovery;
//   - WM5 (Interruption during active relief): Cancelling the context mid-cycle
//     hangs, leaks connections, or damages SQLite integrity;
//   - WM6 (Teardown / Close / Reopen parity): Close leaks the worker or fails
//     to fold the WAL, Reopen fails to restart a single maintenance worker on
//     the adopted store, or repeated Close is not idempotent;
//   - WM7 (No overlapping workers or cycles & no new switches): Concurrent
//     startWALMaintenance or relieveWALOnce calls spawn duplicate workers or
//     overlapping checkpoints, or maintenance requires an opt-in switch.

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx"
)

func seedAndPinWAL(t *testing.T, ctx context.Context, s *Store, mib int) (walBytes int64, releaseReader func()) {
	t.Helper()
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS wal_maint_probe (id INTEGER PRIMARY KEY AUTOINCREMENT, tag TEXT NOT NULL, payload BLOB NOT NULL)`); err != nil {
		t.Fatalf("create wal_maint_probe: %v", err)
	}
	rtx, err := s.ReadDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("begin pinning reader: %v", err)
	}
	var cnt int64
	if err := rtx.QueryRowContext(ctx, `SELECT COUNT(*) FROM wal_maint_probe`).Scan(&cnt); err != nil {
		_ = rtx.Rollback()
		t.Fatalf("acquire pinning read mark: %v", err)
	}
	blob := bytes.Repeat([]byte("m"), 1<<20)
	for i := 0; i < mib; i++ {
		wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := s.db.ExecContext(wctx, `INSERT INTO wal_maint_probe (tag, payload) VALUES ('pin', ?)`, blob)
		cancel()
		if err != nil {
			_ = rtx.Rollback()
			t.Fatalf("pin write %d/%d: %v", i+1, mib, err)
		}
	}
	pinned := s.walFileBytes()
	if pinned <= dbx.SQLiteJournalSizeLimit {
		_ = rtx.Rollback()
		t.Fatalf("expected pinned WAL > %d B, got %d B", dbx.SQLiteJournalSizeLimit, pinned)
	}
	var once sync.Once
	return pinned, func() {
		once.Do(func() { _ = rtx.Rollback() })
	}
}

func assertQuickCheckOK(t *testing.T, ctx context.Context, s *Store) {
	t.Helper()
	var verdict string
	if err := s.ReadDB().QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&verdict); err != nil || verdict != "ok" {
		t.Fatalf("PRAGMA quick_check = %q (%v), want ok", verdict, err)
	}
}

func TestWALMaintenanceRelievesStarvationUnderConcurrentTraffic(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	origTrigger := walMaintenanceTriggerBytes
	origInterval := walMaintenanceInterval
	t.Cleanup(func() {
		walMaintenanceTriggerBytes = origTrigger
		walMaintenanceInterval = origInterval
	})
	walMaintenanceTriggerBytes = dbx.SQLiteJournalSizeLimit // 64 MiB
	walMaintenanceInterval = 150 * time.Millisecond

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	pinnedBytes, releasePin := seedAndPinWAL(t, ctx, s, 70)
	releasePin()

	// Start continuous concurrent writers on s.db AND short overlapping/adjacent
	// readers on s.ReadDB() (the exact traffic shape that starved PASSIVE!).
	stopCh := make(chan struct{})
	var stopOnce sync.Once
	stopTraffic := func() { stopOnce.Do(func() { close(stopCh) }) }
	var (
		wg           sync.WaitGroup
		writesOK     atomic.Int64
		writeErrs    atomic.Int64
		readsOK      atomic.Int64
		latMu        sync.Mutex
		commitLats   []time.Duration
		smallPayload = bytes.Repeat([]byte("c"), 4096)
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stopCh:
				return
			case <-ctx.Done():
				return
			default:
			}
			wStart := time.Now()
			wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
			_, err := s.db.ExecContext(wctx, `INSERT INTO wal_maint_probe (tag, payload) VALUES ('concurrent', ?)`, smallPayload)
			wcancel()
			elapsed := time.Since(wStart)
			if err != nil {
				writeErrs.Add(1)
				continue
			}
			writesOK.Add(1)
			latMu.Lock()
			commitLats = append(commitLats, elapsed)
			latMu.Unlock()
			select {
			case <-stopCh:
				return
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()

	// Two short reader goroutines continually querying s.ReadDB().
	for r := 0; r < 2; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopCh:
					return
				case <-ctx.Done():
					return
				default:
				}
				rtx, err := s.ReadDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
				if err != nil {
					continue
				}
				var n int64
				if err := rtx.QueryRowContext(ctx, `SELECT COUNT(*) FROM wal_maint_probe`).Scan(&n); err == nil {
					readsOK.Add(1)
				}
				_ = rtx.Rollback()
				select {
				case <-stopCh:
					return
				case <-ctx.Done():
					return
				case <-time.After(15 * time.Millisecond):
				}
			}
		}()
	}

	// Wait for the automatic background maintenance worker (no opt-in switch!)
	// to relieve the >64 MiB WAL under live traffic — either via Stage 2
	// non-waiting TRUNCATE (0 B) or via Stage 1 off-pool PASSIVE unblocking
	// SQLite's journal_size_limit reset (<= 64 MiB).
	deadline := time.After(20 * time.Second)
	relieved := false
	for !relieved {
		st := s.WALStats()
		if st.Maintenance != nil && st.Maintenance.Runs > 0 && st.WALBytes <= dbx.SQLiteJournalSizeLimit {
			relieved = true
			break
		}
		select {
		case <-deadline:
			stopTraffic()
			wg.Wait()
			t.Fatalf("WM1: automatic WAL maintenance did not relieve %d B WAL under concurrent traffic: stats=%+v", pinnedBytes, st)
		case <-time.After(50 * time.Millisecond):
		}
	}

	stopTraffic()
	wg.Wait()

	if writeErrs.Load() != 0 {
		t.Fatalf("WM1: concurrent writers hit %d errors during WAL relief", writeErrs.Load())
	}
	if writesOK.Load() == 0 || readsOK.Load() == 0 {
		t.Fatalf("WM1: expected active concurrent traffic (writes=%d reads=%d)", writesOK.Load(), readsOK.Load())
	}

	st := s.WALStats()
	if st.WALBytes > dbx.SQLiteJournalSizeLimit {
		t.Fatalf("WM1: WAL remained above 64 MiB after relief: %d B", st.WALBytes)
	}
	var totalRows int64
	if err := s.ReadDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM wal_maint_probe`).Scan(&totalRows); err != nil {
		t.Fatal(err)
	}
	wantRows := int64(70) + writesOK.Load()
	if totalRows != wantRows {
		t.Fatalf("WM1: row count parity mismatch: got %d, want %d", totalRows, wantRows)
	}
	assertQuickCheckOK(t, ctx, s)

	latMu.Lock()
	sort.Slice(commitLats, func(i, j int) bool { return commitLats[i] < commitLats[j] })
	p50 := commitLats[len(commitLats)/2]
	p95 := commitLats[(len(commitLats)*95)/100]
	maxLat := commitLats[len(commitLats)-1]
	latMu.Unlock()
	if maxLat > 2*time.Second {
		t.Fatalf("WM1/WM2: max writer commit latency %s exceeded 2s bound during WAL relief", maxLat)
	}

	t.Logf("WM1 CONCURRENT TRAFFIC WAL RELIEF: pinned=%d B -> after=%d B, resets=%d runs=%d, writes=%d reads=%d, writer latency p50=%s p95=%s max=%s",
		pinnedBytes, st.WALBytes, st.Maintenance.Resets, st.Maintenance.Runs, writesOK.Load(), readsOK.Load(),
		p50.Round(time.Millisecond), p95.Round(time.Millisecond), maxLat.Round(time.Millisecond))
}

func setWALMaintHooks(t *testing.T, openFn func(string) (*sql.DB, error), passiveFn func(int), resetFn func(int)) {
	t.Helper()
	walMaintenanceHooksMu.Lock()
	origOpen, origPassive, origReset := walMaintenanceOpenHook, walMaintenanceBeforePassiveHook, walMaintenanceBeforeResetHook
	walMaintenanceOpenHook = openFn
	walMaintenanceBeforePassiveHook = passiveFn
	walMaintenanceBeforeResetHook = resetFn
	walMaintenanceHooksMu.Unlock()
	t.Cleanup(func() {
		walMaintenanceHooksMu.Lock()
		walMaintenanceOpenHook = origOpen
		walMaintenanceBeforePassiveHook = origPassive
		walMaintenanceBeforeResetHook = origReset
		walMaintenanceHooksMu.Unlock()
	})
}

func TestWALMaintenanceWriterProgressDuringPassiveBackfill(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	origTrigger := walMaintenanceTriggerBytes
	origInterval := walMaintenanceInterval
	t.Cleanup(func() {
		walMaintenanceTriggerBytes = origTrigger
		walMaintenanceInterval = origInterval
	})
	walMaintenanceTriggerBytes = dbx.SQLiteJournalSizeLimit
	walMaintenanceInterval = time.Hour // drive deterministically via relieveWALOnce

	passiveEntered := make(chan struct{})
	var enteredOnce sync.Once
	setWALMaintHooks(t, nil, func(round int) {
		if round == 1 {
			enteredOnce.Do(func() { close(passiveEntered) })
		}
	}, nil)

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	pinnedBytes, releasePin := seedAndPinWAL(t, ctx, s, 80)
	releasePin()

	// Start relief in a goroutine so we can commit concurrently on s.db
	// WHILE maintDB is actively running PASSIVE backfill off the write pool!
	reliefDone := make(chan WALMaintenanceCycle, 1)
	go func() {
		reliefDone <- s.relieveWALOnce(ctx)
	}()

	select {
	case <-passiveEntered:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for PASSIVE backfill start: %v", ctx.Err())
	}

	var (
		writesDuring int64
		maxLat       time.Duration
		blob         = bytes.Repeat([]byte("p"), 4096)
	)
loop:
	for {
		select {
		case cyc := <-reliefDone:
			if cyc.Error != "" {
				t.Fatalf("WM2: relieveWALOnce error: %+v", cyc)
			}
			if !cyc.ResetSucceeded {
				t.Fatalf("WM2: expected reset to succeed after off-pool PASSIVE backfill: %+v", cyc)
			}
			if writesDuring == 0 {
				t.Fatalf("WM2: writer made 0 commits during 80 MiB PASSIVE backfill (write pool may be monopolized!)")
			}
			if maxLat > 2*time.Second {
				t.Fatalf("WM2: max writer commit latency %s > 2s during off-pool PASSIVE backfill", maxLat)
			}
			t.Logf("WM2 OFF-POOL PASSIVE BACKFILL: pinned=%d B -> after=%d B, passive_rounds=%d, writes_during=%d, max_write_lat=%s, writer_frames_observed=%d",
				pinnedBytes, cyc.WALAfter, cyc.PassiveRounds, writesDuring, maxLat.Round(time.Millisecond), cyc.WriterFramesDelta)
			break loop
		default:
			wStart := time.Now()
			wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
			_, err := s.db.ExecContext(wctx, `INSERT INTO wal_maint_probe (tag, payload) VALUES ('during-passive', ?)`, blob)
			wcancel()
			if err != nil {
				t.Fatalf("WM2: concurrent write during PASSIVE failed: %v", err)
			}
			if d := time.Since(wStart); d > maxLat {
				maxLat = d
			}
			writesDuring++
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	assertQuickCheckOK(t, ctx, s)
}

func TestWALMaintenancePinnedReaderSkipsResetAndRecoversAfterRelease(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	origTrigger := walMaintenanceTriggerBytes
	origInterval := walMaintenanceInterval
	t.Cleanup(func() {
		walMaintenanceTriggerBytes = origTrigger
		walMaintenanceInterval = origInterval
	})
	walMaintenanceTriggerBytes = dbx.SQLiteJournalSizeLimit
	walMaintenanceInterval = time.Hour

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	pinnedBytes, releasePin := seedAndPinWAL(t, ctx, s, 70)
	defer releasePin()

	// While the reader holds an old read mark, PASSIVE cannot catch up:
	// relieveWALOnce MUST NOT attempt TRUNCATE and MUST NOT block writers!
	cycPinned := s.relieveWALOnce(ctx)
	if cycPinned.Error != "" {
		t.Fatalf("WM3: pinned reader cycle should not error, got %+v", cycPinned)
	}
	if cycPinned.ResetAttempted || cycPinned.ResetSucceeded {
		t.Fatalf("WM3: pinned reader cycle must NOT attempt reset before caught up: %+v", cycPinned)
	}
	if !cycPinned.PinnedByReader {
		t.Fatalf("WM3: expected PinnedByReader=true while long reader holds read mark: %+v", cycPinned)
	}
	if s.walFileBytes() < pinnedBytes {
		t.Fatalf("WM3: WAL must not be manually truncated while pinned: %d < %d", s.walFileBytes(), pinnedBytes)
	}
	// Writer remains completely unblocked while pinned.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO wal_maint_probe (tag, payload) VALUES ('while-pinned', ?)`, []byte("ok")); err != nil {
		t.Fatalf("WM3: writer blocked while pinned: %v", err)
	}

	// Now release the pinning reader -> next relief cycle catches up & resets cleanly!
	releasePin()
	cycRecovered := s.relieveWALOnce(ctx)
	if cycRecovered.Error != "" || !cycRecovered.ResetAttempted || !cycRecovered.ResetSucceeded {
		t.Fatalf("WM3: expected clean reset after reader release, got %+v", cycRecovered)
	}
	if cycRecovered.WALAfter != 0 {
		t.Fatalf("WM3: expected 0 B WAL after clean TRUNCATE reset, got %d B", cycRecovered.WALAfter)
	}
	st := s.WALStats()
	if st.Maintenance == nil || st.Maintenance.PinnedSkips == 0 || st.Maintenance.Resets != 1 {
		t.Fatalf("WM3: unexpected WALStats.Maintenance: %+v", st.Maintenance)
	}
	assertQuickCheckOK(t, ctx, s)
}

func TestWALMaintenanceBoundedFailureBackoffAndInterruption(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	origTrigger := walMaintenanceTriggerBytes
	origInterval := walMaintenanceInterval
	origMaxBackoff := walMaintenanceMaxBackoff
	t.Cleanup(func() {
		walMaintenanceTriggerBytes = origTrigger
		walMaintenanceInterval = origInterval
		walMaintenanceMaxBackoff = origMaxBackoff
	})
	walMaintenanceTriggerBytes = dbx.SQLiteJournalSizeLimit
	walMaintenanceInterval = 50 * time.Millisecond
	walMaintenanceMaxBackoff = 200 * time.Millisecond

	injectedErr := errors.New("injected maintenance open error")
	var failOpen atomic.Bool
	failOpen.Store(true)
	setWALMaintHooks(t, func(path string) (*sql.DB, error) {
		if failOpen.Load() {
			return nil, injectedErr
		}
		return defaultOpenWALMaintenanceDB(path)
	}, nil, nil)

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	_, releasePin := seedAndPinWAL(t, ctx, s, 70)
	releasePin()

	// WM4: Inject open failure -> bounded error recording and capped backoff.
	for i := 1; i <= 3; i++ {
		cyc := s.relieveWALOnce(ctx)
		if cyc.Error == "" {
			t.Fatalf("WM4: failure %d did not record error", i)
		}
	}
	stErr := s.WALStats()
	if stErr.Maintenance == nil || stErr.Maintenance.Errors < 3 || stErr.Maintenance.ConsecutiveFailures < 3 {
		t.Fatalf("WM4: expected >=3 errors & consecutive failures, got %+v", stErr.Maintenance)
	}
	// Backoff must scale exponentially and cap at walMaintenanceMaxBackoff.
	if b1 := walMaintenanceBackoff(1); b1 != 100*time.Millisecond {
		t.Fatalf("WM4: backoff(1) = %s, want 100ms", b1)
	}
	if b3 := walMaintenanceBackoff(3); b3 != 200*time.Millisecond {
		t.Fatalf("WM4: backoff(3) = %s, want capped 200ms", b3)
	}

	// WM5: Interruption via cancelled context returns cleanly without damaging DB.
	failOpen.Store(false)
	cctx, ccancel := context.WithCancel(ctx)
	ccancel()
	cycCancel := s.relieveWALOnce(cctx)
	if cycCancel.Error == "" {
		t.Fatalf("WM5: cancelled context should report cancellation: %+v", cycCancel)
	}

	// Recovery: once healthy, ConsecutiveFailures resets to 0 and WAL shrinks!
	cycOK := s.relieveWALOnce(ctx)
	if cycOK.Error != "" || !cycOK.ResetSucceeded || cycOK.WALAfter != 0 {
		t.Fatalf("WM4/WM5: recovery cycle failed: %+v", cycOK)
	}
	stOK := s.WALStats()
	if stOK.Maintenance.ConsecutiveFailures != 0 {
		t.Fatalf("WM4: ConsecutiveFailures not reset after recovery: %+v", stOK.Maintenance)
	}
	assertQuickCheckOK(t, ctx, s)
}

func TestWALMaintenanceCloseReopenParityAndNoOverlappingWorkers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	origTrigger := walMaintenanceTriggerBytes
	origInterval := walMaintenanceInterval
	t.Cleanup(func() {
		walMaintenanceTriggerBytes = origTrigger
		walMaintenanceInterval = origInterval
	})
	walMaintenanceTriggerBytes = dbx.SQLiteJournalSizeLimit
	walMaintenanceInterval = time.Hour

	entered := make(chan struct{})
	gate := make(chan struct{})
	var enteredOnce sync.Once
	var gateEnabled atomic.Bool
	setWALMaintHooks(t, func(path string) (*sql.DB, error) {
		if gateEnabled.Load() {
			enteredOnce.Do(func() { close(entered) })
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return defaultOpenWALMaintenanceDB(path)
	}, nil, nil)

	dbPath := filepath.Join(t.TempDir(), "runtime.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// WM7a: Concurrent startWALMaintenance calls never spawn overlapping workers.
	var startWG sync.WaitGroup
	for i := 0; i < 8; i++ {
		startWG.Add(1)
		go func() {
			defer startWG.Done()
			s.startWALMaintenance()
		}()
	}
	startWG.Wait()
	if got := s.walMaintenanceWorkersActive(); got != 1 {
		t.Fatalf("WM7: active workers after concurrent starts = %d, want 1", got)
	}

	// WM7b: Overlapping relieveWALOnce calls skip immediately without opening a
	// second maintenance connection.
	_, releasePin := seedAndPinWAL(t, ctx, s, 70)
	releasePin()
	gateEnabled.Store(true)
	firstDone := make(chan WALMaintenanceCycle, 1)
	go func() {
		firstDone <- s.relieveWALOnce(ctx)
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	overlapSkipped := 0
	for i := 0; i < 3; i++ {
		cyc := s.relieveWALOnce(ctx)
		if cyc.SkippedOverlap {
			overlapSkipped++
		}
	}
	close(gate)
	var firstCyc WALMaintenanceCycle
	select {
	case firstCyc = <-firstDone:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	gateEnabled.Store(false)
	if overlapSkipped != 3 || !firstCyc.ResetSucceeded {
		t.Fatalf("WM7: overlapSkipped=%d (want 3), firstCyc=%+v", overlapSkipped, firstCyc)
	}

	// WM6: Close stops worker cleanly (0 active), repeated Close is idempotent,
	// Reopen restarts exactly 1 worker on the reopened store, and relief works
	// identically with exact row parity!
	if err := s.Close(); err != nil {
		t.Fatalf("WM6: Close 1: %v", err)
	}
	if got := s.walMaintenanceWorkersActive(); got != 0 {
		t.Fatalf("WM6: active workers after Close = %d, want 0", got)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("WM6: idempotent Close 2: %v", err)
	}
	if err := s.Reopen(dbPath); err != nil {
		t.Fatalf("WM6: Reopen: %v", err)
	}
	defer s.Close()
	if got := s.walMaintenanceWorkersActive(); got != 1 {
		t.Fatalf("WM6: active workers after Reopen = %d, want 1", got)
	}

	_, releasePin2 := seedAndPinWAL(t, ctx, s, 70)
	releasePin2()
	cycAfterReopen := s.relieveWALOnce(ctx)
	if cycAfterReopen.Error != "" || !cycAfterReopen.ResetSucceeded || cycAfterReopen.WALAfter != 0 {
		t.Fatalf("WM6: relief after Reopen failed: %+v", cycAfterReopen)
	}
	var rows int64
	if err := s.ReadDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM wal_maint_probe`).Scan(&rows); err != nil || rows != 140 {
		t.Fatalf("WM6: row parity across Close/Reopen = %d (%v), want 140", rows, err)
	}
	assertQuickCheckOK(t, ctx, s)
}

func TestWALMaintenanceBusyResetRecordsBusySkipWithoutBlocking(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	origTrigger := walMaintenanceTriggerBytes
	origInterval := walMaintenanceInterval
	t.Cleanup(func() {
		walMaintenanceTriggerBytes = origTrigger
		walMaintenanceInterval = origInterval
	})
	walMaintenanceTriggerBytes = dbx.SQLiteJournalSizeLimit
	walMaintenanceInterval = time.Hour

	var (
		wtxMu      sync.Mutex
		wtx        *sql.Tx
		holdActive atomic.Bool
		sRef       *Store
	)
	setWALMaintHooks(t, nil, nil, func(attempt int) {
		if attempt != 1 || !holdActive.Load() {
			return
		}
		wtxMu.Lock()
		defer wtxMu.Unlock()
		tx, err := sRef.db.BeginTx(ctx, nil)
		if err != nil {
			return
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO wal_maint_probe (tag, payload) VALUES ('hold-write-lock', ?)`, []byte("lock")); err != nil {
			_ = tx.Rollback()
			return
		}
		wtx = tx
	})

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	sRef = s

	_, releasePin := seedAndPinWAL(t, ctx, s, 70)
	releasePin()

	holdActive.Store(true)
	start := time.Now()
	cycBusy := s.relieveWALOnce(ctx)
	elapsed := time.Since(start)
	holdActive.Store(false)

	wtxMu.Lock()
	held := wtx
	wtx = nil
	wtxMu.Unlock()
	if held == nil {
		t.Fatal("busy reset test did not acquire s.db write tx before reset")
	}
	if err := held.Rollback(); err != nil {
		t.Fatalf("held s.db write tx failed to rollback: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `SELECT 1`); err != nil {
		t.Fatalf("s.db unhealthy after busy reset: %v", err)
	}

	if cycBusy.Error != "" {
		t.Fatalf("busy reset should record ResetBusy, not Error: %+v", cycBusy)
	}
	if !cycBusy.ResetAttempted || !cycBusy.ResetBusy || cycBusy.ResetSucceeded {
		t.Fatalf("expected ResetAttempted=true ResetBusy=true ResetSucceeded=false, got %+v", cycBusy)
	}
	st := s.WALStats()
	if st.Maintenance == nil || st.Maintenance.BusySkips == 0 || st.Maintenance.Errors != 0 {
		t.Fatalf("expected BusySkips>0 and Errors==0, got %+v", st.Maintenance)
	}
	t.Logf("BUSY RESET NON-WAITING: elapsed=%s, reset_attempted=%v reset_busy=%v busy_skips=%d",
		elapsed.Round(time.Millisecond), cycBusy.ResetAttempted, cycBusy.ResetBusy, st.Maintenance.BusySkips)

	// Once s.db commits, next cycle resets cleanly to 0 B.
	cycOK := s.relieveWALOnce(ctx)
	if cycOK.Error != "" || !cycOK.ResetSucceeded || cycOK.WALAfter != 0 {
		t.Fatalf("post-busy recovery cycle failed: %+v", cycOK)
	}
	assertQuickCheckOK(t, ctx, s)
}

func TestWALMaintenanceCloseWhileCycleInFlight(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	origTrigger := walMaintenanceTriggerBytes
	origInterval := walMaintenanceInterval
	t.Cleanup(func() {
		walMaintenanceTriggerBytes = origTrigger
		walMaintenanceInterval = origInterval
	})
	walMaintenanceTriggerBytes = dbx.SQLiteJournalSizeLimit
	walMaintenanceInterval = 50 * time.Millisecond

	entered := make(chan struct{})
	var enteredOnce sync.Once
	setWALMaintHooks(t, func(statePath string) (*sql.DB, error) {
		enteredOnce.Do(func() { close(entered) })
		return defaultOpenWALMaintenanceDB(statePath)
	}, nil, nil)

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	_, releasePin := seedAndPinWAL(t, ctx, s, 70)
	releasePin()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		_ = s.Close()
		t.Fatal("background WAL maintenance worker did not enter cycle")
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close while maintenance cycle in flight: %v", err)
	}
	if got := s.walMaintenanceWorkersActive(); got != 0 {
		t.Fatalf("active workers after Close = %d, want 0", got)
	}
	if got := s.walFileBytes(); got != 0 {
		t.Fatalf("WAL after Close = %d B, want 0 B", got)
	}
}

func TestWALMaintenanceExistingOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "existing.db")
	probe := func() *sql.DB {
		db, err := defaultOpenWALMaintenanceDB(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	missing := probe()
	if err := missing.Ping(); err == nil {
		t.Error("opened missing database")
	}
	missing.Close()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("created database")
	}
	original, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := original.Exec("CREATE TABLE sample(x)"); err != nil {
		t.Fatal(err)
	}
	if err := original.Close(); err != nil {
		t.Fatal(err)
	}
	db := probe()
	var timeout int
	var mode string
	if err := db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 0 {
		t.Errorf("timeout %d err %v", timeout, err)
	}
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "delete" {
		t.Errorf("mode %s err %v", mode, err)
	}
}
