package store

// Failure list for the independent WAL maintenance relief candidate (written
// before the code; claims 20261230T0008Z-k23-wal-maintenance-relief and
// 20261230T0040Z-k23-wal-maintenance-close-reopen-hardening):
//   - WM1a (Observed WAL shrink under continuous concurrent traffic): Under
//     continuous writers on s.db and repeated short readers on s.ReadDB() after
//     a long reader pins the WAL past triggerBytes (>64 MiB), the automatic
//     background worker fails to relieve state.db-wal <= 64 MiB with bounded
//     writer latency and exact row parity (distinguishing worker Stage 2
//     TRUNCATE vs Stage 1 PASSIVE unblocking SQLite journal_size_limit);
//   - WM1b (Proven explicit Stage 2 TRUNCATE reset by the automatic background
//     worker): With writes stopped after a pinned reader releases (so no
//     external commit can steal the reset), the automatic background worker
//     itself fails to execute Stage 2 TRUNCATE (Resets==1, ResetAttempted,
//     ResetSucceeded, WALAfter==0, WALBytes==0);
//   - WM1c: Eight overlapping short readers starve non-waiting resets.
//     Escalation fires too early, never shrinks the WAL, loses traffic,
//     stalls a commit beyond two seconds, or leaves quick_check failing.
//   - WM3b: Repeated incomplete cycles escalate despite a distant pinned
//     read mark or prevent a writer from committing.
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
//   - WM5 (Partial progress + mid-cycle cancellation followed by convergence):
//     Cancelling mid-cycle after real partial PASSIVE progress (via a mid-WAL
//     read mark) leaves the DB damaged, prematurely attempts reset, or fails to
//     converge cleanly to 0 B WAL with ConsecutiveFailures==0 after release;
//   - WM6 (Teardown / Close / Reopen parity & stale stats): Close leaks the
//     worker or fails to fold the WAL; Reopen retains stale WALMaintenanceStats
//     from the previous database or fails to restart a single worker on the
//     adopted store; repeated Close is not idempotent;
//   - WM7 (No overlapping workers or cycles, no new switches, no package-global
//     hook races): Concurrent startWALMaintenance or relieveWALOnce calls spawn
//     duplicate workers or overlapping checkpoints, or test hooks/config mutate
//     package globals and race across stores;
//   - WM8 (Failed Close timeout): When Close times out waiting for a draining
//     maintenance worker and leaves Store serving, the canceled worker fails to
//     restart automatically once drained (leaving maintenance dead forever), OR
//     a subsequent Close arriving while the canceled worker is still draining
//     allows a spurious restart instead of exiting cleanly with 0 active workers;
//   - WM9 (Nil guards): Calling WAL maintenance / walFileBytes on a nil *Store
//     or passing a nil context panics instead of returning safely.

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
	"testing/synctest"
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

func TestWALMaintenanceNilGuards(t *testing.T) {
	var nilStore *Store
	if got := nilStore.walFileBytes(); got != 0 {
		t.Fatalf("nil Store.walFileBytes = %d, want 0", got)
	}
	if st := nilStore.WALStats(); st.WALBytes != 0 || st.Maintenance != nil {
		t.Fatalf("nil Store.WALStats = %+v, want zero", st)
	}
	nilStore.startWALMaintenance()
	nilStore.resetWALMaintenanceStats()
	if err := nilStore.stopWALMaintenance(time.Now().Add(time.Second)); err != nil {
		t.Fatalf("nil Store.stopWALMaintenance = %v, want nil", err)
	}
	if got := nilStore.walMaintenanceWorkersActive(); got != 0 {
		t.Fatalf("nil Store.walMaintenanceWorkersActive = %d, want 0", got)
	}
	if cyc := nilStore.relieveWALOnce(context.Background()); cyc.Error != "" || cyc.WALBefore != 0 {
		t.Fatalf("nil Store.relieveWALOnce = %+v, want empty", cyc)
	}
	if err := nilStore.closeWithDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatalf("nil Store.closeWithDeadline = %v, want nil", err)
	}

	// Open store with nil context passed to relieveWALOnce must not panic.
	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	// Below trigger bytes, nil context returns cleanly without panicking.
	if cyc := s.relieveWALOnce(nil); cyc.Error != "" {
		t.Fatalf("relieveWALOnce(nil) below trigger returned error: %+v", cyc)
	}
}

func TestWALMaintenanceRelievesStarvationUnderConcurrentTraffic(t *testing.T) {
	t.Run("ObservedShrinkUnderContinuousTraffic", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()

		s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer s.Close()
		s.configureWALMaintenance(func(c *walMaintenanceConfig) {
			c.triggerBytes = dbx.SQLiteJournalSizeLimit // 64 MiB
			c.interval = 150 * time.Millisecond
		})

		pinnedBytes, releasePin := seedAndPinWAL(t, ctx, s, 70)
		releasePin()

		// Continuous writers on s.db and two short reader goroutines on s.ReadDB().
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

		// Under unpaused concurrent traffic, relief can complete either via
		// Stage 2 TRUNCATE (Resets > 0 -> 0 B) or via Stage 1 off-pool PASSIVE
		// unblocking a live writer's journal_size_limit reset (Runs > 0 -> <= 64 MiB).
		// Explicit Stage 2 worker reset is proven deterministically in WM1b below.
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
				t.Fatalf("WM1a: automatic WAL maintenance did not relieve %d B WAL under concurrent traffic: stats=%+v", pinnedBytes, st)
			case <-time.After(50 * time.Millisecond):
			}
		}

		stopTraffic()
		wg.Wait()

		if writeErrs.Load() != 0 {
			t.Fatalf("WM1a: concurrent writers hit %d errors during WAL relief", writeErrs.Load())
		}
		if writesOK.Load() == 0 || readsOK.Load() == 0 {
			t.Fatalf("WM1a: expected active concurrent traffic (writes=%d reads=%d)", writesOK.Load(), readsOK.Load())
		}

		st := s.WALStats()
		if st.WALBytes > dbx.SQLiteJournalSizeLimit {
			t.Fatalf("WM1a: WAL remained above 64 MiB after relief: %d B", st.WALBytes)
		}
		var totalRows int64
		if err := s.ReadDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM wal_maint_probe`).Scan(&totalRows); err != nil {
			t.Fatal(err)
		}
		wantRows := int64(70) + writesOK.Load()
		if totalRows != wantRows {
			t.Fatalf("WM1a: row count parity mismatch: got %d, want %d", totalRows, wantRows)
		}
		assertQuickCheckOK(t, ctx, s)

		latMu.Lock()
		sort.Slice(commitLats, func(i, j int) bool { return commitLats[i] < commitLats[j] })
		p50 := commitLats[len(commitLats)/2]
		p95 := commitLats[(len(commitLats)*95)/100]
		maxLat := commitLats[len(commitLats)-1]
		latMu.Unlock()
		if maxLat > 2*time.Second {
			t.Fatalf("WM1a: max writer commit latency %s exceeded 2s bound during WAL relief", maxLat)
		}

		mechanism := "passive_backfill_unblocked_journal_size_limit"
		if st.Maintenance.Resets > 0 {
			mechanism = "worker_truncate_reset"
		}
		t.Logf("WM1a OBSERVED CONCURRENT TRAFFIC RELIEF (%s): pinned=%d B -> after=%d B, resets=%d runs=%d, writes=%d reads=%d, writer latency p50=%s p95=%s max=%s",
			mechanism, pinnedBytes, st.WALBytes, st.Maintenance.Resets, st.Maintenance.Runs, writesOK.Load(), readsOK.Load(),
			p50.Round(time.Millisecond), p95.Round(time.Millisecond), maxLat.Round(time.Millisecond))
	})

	t.Run("ProvenWorkerTruncateResetViaBackgroundLoop", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()

		s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer s.Close()

		// Pin 70 MiB in WAL and write additional rows while pinned so no
		// writer commit can reset the WAL.
		pinnedBytes, releasePin := seedAndPinWAL(t, ctx, s, 70)
		for i := 0; i < 10; i++ {
			if _, err := s.db.ExecContext(ctx, `INSERT INTO wal_maint_probe (tag, payload) VALUES ('starved', ?)`, bytes.Repeat([]byte("s"), 4096)); err != nil {
				releasePin()
				t.Fatalf("starved write %d: %v", i, err)
			}
		}
		if s.walFileBytes() < pinnedBytes {
			releasePin()
			t.Fatalf("WM1b: WAL shrank while pinned: %d < %d", s.walFileBytes(), pinnedBytes)
		}

		// Release the pinning reader with zero further writer commits so ONLY
		// the automatic background maintenance loop can backfill and reset the
		// WAL via Stage 2 PRAGMA wal_checkpoint(TRUNCATE).
		releasePin()
		s.configureWALMaintenance(func(c *walMaintenanceConfig) {
			c.triggerBytes = dbx.SQLiteJournalSizeLimit
			c.interval = 25 * time.Millisecond
		})

		deadline := time.After(20 * time.Second)
		for {
			st := s.WALStats()
			if st.Maintenance != nil && st.Maintenance.Resets >= 1 && st.WALBytes == 0 {
				last := st.Maintenance.LastMaintenance
				if last == nil || !last.ResetAttempted || !last.ResetSucceeded || last.WALAfter != 0 {
					t.Fatalf("WM1b: expected LastMaintenance to record explicit TRUNCATE reset to 0 B, got %+v", last)
				}
				t.Logf("WM1b PROVEN WORKER TRUNCATE RESET: pinned=%d B -> after=%d B, resets=%d runs=%d passive_rounds=%d",
					pinnedBytes, st.WALBytes, st.Maintenance.Resets, st.Maintenance.Runs, last.PassiveRounds)
				break
			}
			select {
			case <-deadline:
				t.Fatalf("WM1b: automatic background worker did not execute explicit TRUNCATE reset: stats=%+v", st)
			case <-time.After(25 * time.Millisecond):
			}
		}

		var totalRows int64
		if err := s.ReadDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM wal_maint_probe`).Scan(&totalRows); err != nil {
			t.Fatal(err)
		}
		if totalRows != 80 {
			t.Fatalf("WM1b: row count parity = %d, want 80", totalRows)
		}
		assertQuickCheckOK(t, ctx, s)
	})
}

func TestWALMaintenanceWriterProgressDuringPassiveBackfill(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	passiveEntered := make(chan struct{})
	var enteredOnce sync.Once
	s.configureWALMaintenance(func(c *walMaintenanceConfig) {
		c.triggerBytes = dbx.SQLiteJournalSizeLimit
		c.interval = time.Hour // drive deterministically via relieveWALOnce
		c.beforePassive = func(round int) {
			if round == 1 {
				enteredOnce.Do(func() { close(passiveEntered) })
			}
		}
	})

	pinnedBytes, releasePin := seedAndPinWAL(t, ctx, s, 80)
	releasePin()

	// Start relief in a goroutine so we can commit concurrently on s.db
	// WHILE maintDB is actively running PASSIVE backfill off the write pool.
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
			if cyc.WALAfter > dbx.SQLiteJournalSizeLimit {
				t.Fatalf("WM2: expected WAL <= %d B after off-pool PASSIVE backfill, got %+v", dbx.SQLiteJournalSizeLimit, cyc)
			}
			if writesDuring == 0 {
				t.Fatalf("WM2: writer made 0 commits during 80 MiB PASSIVE backfill (write pool may be monopolized)")
			}
			if maxLat > 2*time.Second {
				t.Fatalf("WM2: max writer commit latency %s > 2s during off-pool PASSIVE backfill", maxLat)
			}
			t.Logf("WM2 OFF-POOL PASSIVE BACKFILL: pinned=%d B -> after=%d B, reset_succeeded=%v, passive_rounds=%d, writes_during=%d, max_write_lat=%s, writer_frames_observed=%d",
				pinnedBytes, cyc.WALAfter, cyc.ResetSucceeded, cyc.PassiveRounds, writesDuring, maxLat.Round(time.Millisecond), cyc.WriterFramesDelta)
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

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	s.configureWALMaintenance(func(c *walMaintenanceConfig) {
		c.triggerBytes = dbx.SQLiteJournalSizeLimit
		c.interval = time.Hour
	})

	pinnedBytes, releasePin := seedAndPinWAL(t, ctx, s, 70)
	defer releasePin()

	// While the reader holds an old read mark, PASSIVE cannot catch up:
	// relieveWALOnce MUST NOT attempt TRUNCATE and MUST NOT block writers.
	cycPinned := s.relieveWALOnce(ctx)
	if cycPinned.Error != "" {
		t.Fatalf("WM3: pinned reader cycle should not error, got %+v", cycPinned)
	}
	if cycPinned.ResetAttempted || cycPinned.ResetSucceeded {
		t.Fatalf("WM3: pinned reader cycle must NOT attempt reset before caught up: %+v", cycPinned)
	}
	if !cycPinned.BackfillIncomplete {
		t.Fatalf("WM3: expected BackfillIncomplete=true while long reader holds read mark: %+v", cycPinned)
	}
	if s.walFileBytes() < pinnedBytes {
		t.Fatalf("WM3: WAL must not be manually truncated while pinned: %d < %d", s.walFileBytes(), pinnedBytes)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO wal_maint_probe (tag, payload) VALUES ('while-pinned', ?)`, []byte("ok")); err != nil {
		t.Fatalf("WM3: writer blocked while pinned: %v", err)
	}

	// Release the pinning reader -> next relief cycle catches up & resets cleanly.
	releasePin()
	cycRecovered := s.relieveWALOnce(ctx)
	if cycRecovered.Error != "" || !cycRecovered.ResetAttempted || !cycRecovered.ResetSucceeded {
		t.Fatalf("WM3: expected clean reset after reader release, got %+v", cycRecovered)
	}
	if cycRecovered.WALAfter != 0 {
		t.Fatalf("WM3: expected 0 B WAL after clean TRUNCATE reset, got %d B", cycRecovered.WALAfter)
	}
	st := s.WALStats()
	if st.Maintenance == nil || st.Maintenance.IncompleteBackfills == 0 || st.Maintenance.Resets != 1 {
		t.Fatalf("WM3: unexpected WALStats.Maintenance: %+v", st.Maintenance)
	}
	assertQuickCheckOK(t, ctx, s)
}

func TestWALMaintenanceBoundedFailureBackoffAndInterruption(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	injectedErr := errors.New("injected maintenance open error")
	var failOpen atomic.Bool
	failOpen.Store(true)
	s.configureWALMaintenance(func(c *walMaintenanceConfig) {
		c.triggerBytes = dbx.SQLiteJournalSizeLimit
		c.interval = time.Hour
		c.maxBackoff = 200 * time.Millisecond
		c.openHook = func(path string) (*sql.DB, error) {
			if failOpen.Load() {
				return nil, injectedErr
			}
			return defaultOpenWALMaintenanceDB(path)
		}
	})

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
	if b1 := walMaintenanceBackoffWith(50*time.Millisecond, 200*time.Millisecond, 1); b1 != 100*time.Millisecond {
		t.Fatalf("WM4: backoff(1) = %s, want 100ms", b1)
	}
	if b3 := walMaintenanceBackoffWith(50*time.Millisecond, 200*time.Millisecond, 3); b3 != 200*time.Millisecond {
		t.Fatalf("WM4: backoff(3) = %s, want capped 200ms", b3)
	}

	// Pre-cancelled context returns cleanly without damaging DB.
	failOpen.Store(false)
	cctx, ccancel := context.WithCancel(ctx)
	ccancel()
	cycCancel := s.relieveWALOnce(cctx)
	if cycCancel.Error == "" {
		t.Fatalf("WM4/WM5: cancelled context should report cancellation: %+v", cycCancel)
	}

	// Recovery: once healthy, ConsecutiveFailures resets to 0 and WAL shrinks.
	cycOK := s.relieveWALOnce(ctx)
	if cycOK.Error != "" || !cycOK.ResetSucceeded || cycOK.WALAfter != 0 {
		t.Fatalf("WM4: recovery cycle failed: %+v", cycOK)
	}
	stOK := s.WALStats()
	if stOK.Maintenance.ConsecutiveFailures != 0 {
		t.Fatalf("WM4: ConsecutiveFailures not reset after recovery: %+v", stOK.Maintenance)
	}
	assertQuickCheckOK(t, ctx, s)
}

func TestWALMaintenancePartialProgressCancellationAndConvergence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	// Write 70 MiB while rEarly holds frame 0 (nBackfill == 0), open rMid at
	// the ~70 MiB mark (F_mid), write 16 MiB more while rEarly STILL holds
	// frame 0 (so nBackfill remains 0), then release rEarly. Now Round 1
	// PASSIVE performs real partial backfill (0 -> F_mid) while frames
	// F_mid+1..mxFrame remain pinned by rMid!
	_, releaseEarly := seedAndPinWAL(t, ctx, s, 70)
	defer releaseEarly()
	rMid, err := s.ReadDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("begin mid reader: %v", err)
	}
	var cnt int64
	if err := rMid.QueryRowContext(ctx, `SELECT COUNT(*) FROM wal_maint_probe`).Scan(&cnt); err != nil {
		_ = rMid.Rollback()
		t.Fatalf("mid reader query: %v", err)
	}
	defer func() { _ = rMid.Rollback() }()

	blob := bytes.Repeat([]byte("z"), 1<<20)
	for i := 0; i < 16; i++ {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO wal_maint_probe (tag, payload) VALUES ('post-mid', ?)`, blob); err != nil {
			t.Fatalf("write post-mid %d: %v", i, err)
		}
	}
	releaseEarly()
	if s.walFileBytes() <= dbx.SQLiteJournalSizeLimit {
		t.Fatalf("expected WAL > 64 MiB, got %d B", s.walFileBytes())
	}

	// Inject deterministic mid-cycle cancellation right after Round 1's partial
	// PASSIVE progress (when Round 2 begins).
	cctx, ccancel := context.WithCancel(ctx)
	defer ccancel()
	var cancelOnRound2 atomic.Bool
	cancelOnRound2.Store(true)
	s.configureWALMaintenance(func(c *walMaintenanceConfig) {
		c.triggerBytes = dbx.SQLiteJournalSizeLimit
		c.interval = time.Hour
		c.beforePassive = func(round int) {
			if round == 2 && cancelOnRound2.Load() {
				ccancel()
			}
		}
	})

	cycPartial := s.relieveWALOnce(cctx)
	if cycPartial.PassiveRounds != 1 {
		t.Fatalf("WM5: expected cancellation after 1 partial PASSIVE round, got %+v", cycPartial)
	}
	if cycPartial.Checkpointed <= 0 || cycPartial.Checkpointed >= cycPartial.LogFrames {
		t.Fatalf("WM5: expected genuine partial PASSIVE progress (0 < ckpt < log), got log=%d ckpt=%d",
			cycPartial.LogFrames, cycPartial.Checkpointed)
	}
	if cycPartial.Error == "" {
		t.Fatalf("WM5: expected context cancellation error after partial progress, got %+v", cycPartial)
	}
	if cycPartial.ResetAttempted || cycPartial.ResetSucceeded {
		t.Fatalf("WM5: partial/cancelled cycle must NOT attempt reset: %+v", cycPartial)
	}
	stPartial := s.WALStats()
	if stPartial.Maintenance == nil || stPartial.Maintenance.Errors != 1 || stPartial.Maintenance.ConsecutiveFailures != 1 {
		t.Fatalf("WM5: unexpected stats after partial cancellation: %+v", stPartial.Maintenance)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO wal_maint_probe (tag, payload) VALUES ('post-cancel', ?)`, []byte("ok")); err != nil {
		t.Fatalf("WM5: writer failed after partial cancellation: %v", err)
	}
	assertQuickCheckOK(t, ctx, s)

	// Release rMid and clear cancellation hook -> next cycle converges cleanly
	// to 0 B WAL with ConsecutiveFailures == 0 and exact row parity!
	if err := rMid.Rollback(); err != nil {
		t.Fatalf("rollback rMid: %v", err)
	}
	cancelOnRound2.Store(false)
	cycConverged := s.relieveWALOnce(ctx)
	if cycConverged.Error != "" || !cycConverged.ResetAttempted || !cycConverged.ResetSucceeded || cycConverged.WALAfter != 0 {
		t.Fatalf("WM5: convergence after partial progress + cancellation failed: %+v", cycConverged)
	}
	stFinal := s.WALStats()
	if stFinal.Maintenance == nil || stFinal.Maintenance.ConsecutiveFailures != 0 || stFinal.Maintenance.Resets != 1 {
		t.Fatalf("WM5: unexpected stats after convergence: %+v", stFinal.Maintenance)
	}
	var totalRows int64
	if err := s.ReadDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM wal_maint_probe`).Scan(&totalRows); err != nil || totalRows != 87 {
		t.Fatalf("WM5: row count parity after convergence = %d (%v), want 87", totalRows, err)
	}
	assertQuickCheckOK(t, ctx, s)
	t.Logf("WM5 PARTIAL PROGRESS + CANCEL -> CONVERGENCE: partial(round=%d ckpt=%d/%d err=%q) -> converged(wal=%d B resets=%d)",
		cycPartial.PassiveRounds, cycPartial.Checkpointed, cycPartial.LogFrames, cycPartial.Error, cycConverged.WALAfter, stFinal.Maintenance.Resets)
}

func TestWALMaintenanceCloseReopenParityAndNoOverlappingWorkers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	dbPath := filepath.Join(t.TempDir(), "runtime.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	entered := make(chan struct{})
	gate := make(chan struct{})
	var enteredOnce sync.Once
	var gateEnabled atomic.Bool
	s.configureWALMaintenance(func(c *walMaintenanceConfig) {
		c.triggerBytes = dbx.SQLiteJournalSizeLimit
		c.interval = time.Hour
		c.openHook = func(path string) (*sql.DB, error) {
			if gateEnabled.Load() {
				enteredOnce.Do(func() { close(entered) })
				select {
				case <-gate:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return defaultOpenWALMaintenanceDB(path)
		}
	})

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
	if stBeforeClose := s.WALStats(); stBeforeClose.Maintenance == nil || stBeforeClose.Maintenance.Runs == 0 || stBeforeClose.Maintenance.OverlapSkips != 3 {
		t.Fatalf("WM6: expected non-zero maintenance stats before Close, got %+v", stBeforeClose.Maintenance)
	}

	// WM6: Close stops worker cleanly (0 active), repeated Close is idempotent,
	// Reopen clears stale stats from the prior DB, restarts exactly 1 worker on
	// the adopted store, and relief works identically with exact row parity.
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
	if stAfterReopen := s.WALStats(); stAfterReopen.Maintenance != nil {
		t.Fatalf("WM6: Reopen retained stale WALMaintenanceStats from previous store: %+v", stAfterReopen.Maintenance)
	}

	_, releasePin2 := seedAndPinWAL(t, ctx, s, 70)
	releasePin2()
	cycAfterReopen := s.relieveWALOnce(ctx)
	if cycAfterReopen.Error != "" || !cycAfterReopen.ResetSucceeded || cycAfterReopen.WALAfter != 0 {
		t.Fatalf("WM6: relief after Reopen failed: %+v", cycAfterReopen)
	}
	if stPostReopen := s.WALStats(); stPostReopen.Maintenance == nil || stPostReopen.Maintenance.Runs != 1 || stPostReopen.Maintenance.OverlapSkips != 0 {
		t.Fatalf("WM6: post-Reopen stats should reflect only adopted store (Runs=1, OverlapSkips=0), got %+v", stPostReopen.Maintenance)
	}
	var rows int64
	if err := s.ReadDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM wal_maint_probe`).Scan(&rows); err != nil || rows != 140 {
		t.Fatalf("WM6: row parity across Close/Reopen = %d (%v), want 140", rows, err)
	}
	assertQuickCheckOK(t, ctx, s)
}

func TestWALMaintenanceFailedCloseTimeoutRestartsAfterDrainAndHandlesSubsequentClose(t *testing.T) {
	t.Run("RestartsAfterDrainWhileServing", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()

		s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer s.Close()

		_, releasePin := seedAndPinWAL(t, ctx, s, 70)
		releasePin()

		inCycle := make(chan struct{})
		unblockOld := make(chan struct{})
		var openCalls atomic.Int64
		s.configureWALMaintenance(func(c *walMaintenanceConfig) {
			c.triggerBytes = dbx.SQLiteJournalSizeLimit
			c.interval = 25 * time.Millisecond
			c.openHook = func(statePath string) (*sql.DB, error) {
				if openCalls.Add(1) == 1 {
					close(inCycle)
					// Simulate an in-flight driver call that outlives Close's
					// deadline before returning cancellation.
					select {
					case <-unblockOld:
					case <-ctx.Done():
					}
					return nil, context.Canceled
				}
				return defaultOpenWALMaintenanceDB(statePath)
			}
		})

		select {
		case <-inCycle:
		case <-time.After(5 * time.Second):
			t.Fatal("WM8a: background worker did not enter cycle")
		}
		oldDone := s.walMaintenanceDoneChan()
		if oldDone == nil {
			t.Fatal("WM8a: expected non-nil worker done channel")
		}

		// Close times out while the old worker is stuck in openHook and MUST
		// fail closed with ErrCloseLeftOpen while
		// leaving the store serving.
		closeErr := s.closeWithDeadline(time.Now().Add(60 * time.Millisecond))
		if !errors.Is(closeErr, ErrCloseLeftOpen) || errors.Is(closeErr, ErrPoolStatementLive) {
			close(unblockOld)
			t.Fatalf("WM8a: expected worker-specific ErrCloseLeftOpen on timeout, got %v", closeErr)
		}
		if _, err := s.db.ExecContext(ctx, `SELECT 1`); err != nil {
			close(unblockOld)
			t.Fatalf("WM8a: store not serving after failed Close timeout: %v", err)
		}

		// Unblock the old canceled worker so it drains. Because the failed
		// Close left the store serving, defer MUST automatically launch a
		// replacement worker before closing oldDone!
		close(unblockOld)
		select {
		case <-oldDone:
		case <-time.After(5 * time.Second):
			t.Fatal("WM8a: old canceled worker did not drain")
		}
		if got := s.walMaintenanceWorkersActive(); got != 1 {
			t.Fatalf("WM8a: replacement worker not active immediately after old worker drained: got %d, want 1", got)
		}

		// Prove the restarted worker genuinely runs and relieves the WAL.
		deadline := time.After(20 * time.Second)
		for {
			st := s.WALStats()
			if st.Maintenance != nil && st.Maintenance.Resets >= 1 && st.WALBytes == 0 {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("WM8a: restarted worker did not relieve WAL after drain: stats=%+v openCalls=%d", st, openCalls.Load())
			case <-time.After(25 * time.Millisecond):
			}
		}

		// Subsequent real Close() must cleanly stop the restarted worker and
		// close the store with 0 active workers.
		if err := s.Close(); err != nil {
			t.Fatalf("WM8a: subsequent Close failed: %v", err)
		}
		if got := s.walMaintenanceWorkersActive(); got != 0 {
			t.Fatalf("WM8a: active workers after subsequent Close = %d, want 0", got)
		}
		if got := s.walFileBytes(); got != 0 {
			t.Fatalf("WM8a: WAL bytes after subsequent Close = %d, want 0", got)
		}
	})

	t.Run("SubsequentCloseCancelsPendingRestart", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()

		s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer s.Close()

		_, releasePin := seedAndPinWAL(t, ctx, s, 70)
		releasePin()

		inCycle := make(chan struct{})
		unblockOld := make(chan struct{})
		var openCalls atomic.Int64
		s.configureWALMaintenance(func(c *walMaintenanceConfig) {
			c.triggerBytes = dbx.SQLiteJournalSizeLimit
			c.interval = 25 * time.Millisecond
			c.openHook = func(statePath string) (*sql.DB, error) {
				if openCalls.Add(1) == 1 {
					close(inCycle)
					select {
					case <-unblockOld:
					case <-ctx.Done():
					}
					return nil, context.Canceled
				}
				return defaultOpenWALMaintenanceDB(statePath)
			}
		})

		select {
		case <-inCycle:
		case <-time.After(5 * time.Second):
			t.Fatal("WM8b: background worker did not enter cycle")
		}

		// First Close times out and schedules restart-on-drain while leaving
		// the store serving.
		closeErr := s.closeWithDeadline(time.Now().Add(60 * time.Millisecond))
		if !errors.Is(closeErr, ErrCloseLeftOpen) {
			close(unblockOld)
			t.Fatalf("WM8b: expected ErrCloseLeftOpen on first Close, got %v", closeErr)
		}

		// Start a second Close BEFORE the old canceled worker drains!
		secondCloseDone := make(chan error, 1)
		go func() {
			secondCloseDone <- s.Close()
		}()
		// Wait until the second Close has entered stopWALMaintenance (stopping==true).
		waitStopping := time.After(5 * time.Second)
		for !s.walMaintenanceIsStopping() {
			select {
			case <-waitStopping:
				close(unblockOld)
				t.Fatal("WM8b: second Close did not enter stopWALMaintenance")
			case <-time.After(5 * time.Millisecond):
			}
		}

		// Unblock the draining old worker -> it MUST exit without launching a
		// replacement, and the second Close MUST complete cleanly.
		close(unblockOld)
		select {
		case err2 := <-secondCloseDone:
			if err2 != nil {
				t.Fatalf("WM8b: subsequent Close failed: %v", err2)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("WM8b: subsequent Close timed out")
		}
		if got := s.walMaintenanceWorkersActive(); got != 0 {
			t.Fatalf("WM8b: active workers after subsequent Close = %d, want 0", got)
		}
		if calls := openCalls.Load(); calls != 1 {
			t.Fatalf("WM8b: draining worker restarted despite subsequent Close (openCalls=%d, want 1)", calls)
		}
		if got := s.walFileBytes(); got != 0 {
			t.Fatalf("WM8b: WAL bytes after subsequent Close = %d, want 0", got)
		}
	})
}

func TestWALMaintenanceBusyResetRecordsBusySkipWithoutBlocking(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	var (
		wtxMu      sync.Mutex
		wtx        *sql.Tx
		holdActive atomic.Bool
	)
	s.configureWALMaintenance(func(c *walMaintenanceConfig) {
		c.triggerBytes = dbx.SQLiteJournalSizeLimit
		c.interval = time.Hour
		c.beforeReset = func(attempt int) {
			if attempt != 1 || !holdActive.Load() {
				return
			}
			wtxMu.Lock()
			defer wtxMu.Unlock()
			tx, err := s.db.BeginTx(ctx, nil)
			if err != nil {
				return
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO wal_maint_probe (tag, payload) VALUES ('hold-write-lock', ?)`, []byte("lock")); err != nil {
				_ = tx.Rollback()
				return
			}
			wtx = tx
		}
	})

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
	if elapsed >= 15*time.Second {
		t.Fatalf("busy reset took %s", elapsed)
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

	// Once s.db is idle, next cycle resets cleanly to 0 B.
	cycOK := s.relieveWALOnce(ctx)
	if cycOK.Error != "" || !cycOK.ResetSucceeded || cycOK.WALAfter != 0 {
		t.Fatalf("post-busy recovery cycle failed: %+v", cycOK)
	}
	assertQuickCheckOK(t, ctx, s)
}

func TestWALMaintenanceCloseWhileCycleInFlight(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	entered := make(chan struct{})
	var enteredOnce sync.Once
	s.configureWALMaintenance(func(c *walMaintenanceConfig) {
		c.triggerBytes = dbx.SQLiteJournalSizeLimit
		c.interval = 50 * time.Millisecond
		c.openHook = func(statePath string) (*sql.DB, error) {
			enteredOnce.Do(func() { close(entered) })
			return defaultOpenWALMaintenanceDB(statePath)
		}
	})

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

func TestWALMaintenanceDefaultCloseBudget(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "budget.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.closeWithDeadline(time.Time{}); err != nil {
		t.Fatalf("default close budget: %v", err)
	}
}

// Force the public Close path to spend the entire nominal budget before
// joining the worker. Virtual time keeps this independent of scheduling.
func TestWALMaintenanceCloseBudgetAfterShutdownWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := new(Store)
		s.lease.cancel = func() { time.Sleep(closeDeadline) }
		done := make(chan struct{})
		s.walMaint.done = done
		s.walMaint.cancel = func() {
			time.AfterFunc(closeDeadline-time.Millisecond, func() {
				s.walMaint.mu.Lock()
				s.walMaint.done = nil
				s.walMaint.cancel = nil
				s.walMaint.mu.Unlock()
				close(done)
			})
		}
		if err := s.Close(); err != nil {
			t.Fatalf("public Close lost its worker budget: %v", err)
		}
	})
}

func TestWALMaintenanceShutdownAccounting(t *testing.T) {
	s := new(Store)
	s.walMaint.canceled = true
	s.recordWALMaintenanceCycle(WALMaintenanceCycle{Error: context.Canceled.Error(), interrupted: true})
	if s.walMaint.stats.Runs != 0 || s.walMaint.stats.Errors != 0 {
		t.Fatal("counted shutdown cancellation")
	}
	s.recordWALMaintenanceCycle(WALMaintenanceCycle{Error: "disk failure"})
	if s.walMaint.stats.Errors != 1 {
		t.Fatal("shutdown hid independent error")
	}
	s.recordWALMaintenanceCycle(WALMaintenanceCycle{ResetBusy: true, BackfillIncomplete: true})
	st := s.walMaint.stats
	if st.IncompleteBackfills != 1 || st.BusySkips != 0 || st.LastMaintenance.ResetBusy {
		t.Fatal("ambiguous final status")
	}
}

func TestWALMaintenanceWM1cOverlappingReaders(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	s.configureWALMaintenance(func(c *walMaintenanceConfig) {
		c.triggerBytes = dbx.SQLiteJournalSizeLimit
		c.escalateBytes = dbx.SQLiteJournalSizeLimit
		c.escalateAfterStarved = 2
		c.interval = time.Hour
	})
	// Keep checkpoint work on the independent worker throughout the test.
	if _, err := s.db.ExecContext(ctx, "PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatal(err)
	}
	_, release := seedAndPinWAL(t, ctx, s, 70)
	defer release()
	s.ReadDB().SetMaxOpenConns(12)
	var wg sync.WaitGroup
	stop := make(chan struct{})
	finish := sync.OnceFunc(func() { close(stop); wg.Wait() })
	defer finish()
	ready := make(chan struct{}, 8)
	for i := range 8 {
		wg.Go(func() {
			first := true
			for {
				select {
				case <-stop:
					return
				default:
				}
				tx, err := s.ReadDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
				if err != nil {
					t.Error(err)
					return
				}
				var id int
				if err := tx.QueryRowContext(ctx, "SELECT max(id) FROM wal_maint_probe").Scan(&id); err != nil {
					_ = tx.Rollback()
					t.Error(err)
					return
				}
				if first {
					ready <- struct{}{}
					first = false
				}
				time.Sleep(time.Duration(25+2*i) * time.Millisecond)
				if err := tx.Rollback(); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	for range 8 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	release()
	var writes int
	var longest time.Duration
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			start := time.Now()
			if _, err := s.db.ExecContext(ctx, "INSERT INTO wal_maint_probe(tag,payload) VALUES ('traffic',zeroblob(4096))"); err != nil {
				t.Error(err)
				return
			}
			longest = max(longest, time.Since(start))
			writes++
		}
	})
	for range 2 {
		c := s.relieveWALOnce(ctx)
		if c.Error != "" || c.EscalatedReset || c.ResetSucceeded || !(c.BackfillIncomplete || c.ResetBusy) {
			t.Fatalf("before escalation: %+v", c)
		}
	}
	if st := s.walMaintenanceStatsSnapshot(); st.IncompleteBackfills+st.BusySkips != 2 {
		t.Fatalf("starvation: %+v", st)
	}
	s.configureWALMaintenance(func(c *walMaintenanceConfig) { c.interval = 30 * time.Millisecond })
	for {
		st := s.walMaintenanceStatsSnapshot()
		c := st.LastMaintenance
		if st.Errors != 0 {
			t.Fatalf("worker: %+v", c)
		}
		if st.EscalatedResets > 0 && c.EscalatedReset && c.ResetSucceeded {
			if !c.ResetAttempted || c.ResetBusy || c.BackfillIncomplete || c.WALAfter > dbx.SQLiteJournalSizeLimit {
				t.Fatalf("reset: %+v", c)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("no reset: %+v last %+v", st, c)
		case <-time.After(5 * time.Millisecond):
		}
	}
	finish()
	if writes == 0 || longest > 2*time.Second {
		t.Fatalf("%d writes, longest %s", writes, longest)
	}
	assertQuickCheckOK(t, ctx, s)
}

func TestWALMaintenanceWM3bDistantPin(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	s.configureWALMaintenance(func(c *walMaintenanceConfig) {
		c.interval = time.Hour
		c.triggerBytes = dbx.SQLiteJournalSizeLimit
		c.escalateBytes = dbx.SQLiteJournalSizeLimit
		c.escalateAfterStarved = 2
	})
	_, release := seedAndPinWAL(t, ctx, s, 70)
	defer release()
	for range 4 {
		c := s.relieveWALOnce(ctx)
		if c.Error != "" || !c.BackfillIncomplete || c.LogFrames-c.Checkpointed <= s.walMaintenanceSettings().escalateMaxRemainingFrames || c.ResetAttempted || c.EscalatedReset {
			t.Fatalf("distant pin: %+v", c)
		}
		start := time.Now()
		if _, err := s.db.ExecContext(ctx, "INSERT INTO wal_maint_probe(tag,payload) VALUES ('pinned',zeroblob(1))"); err != nil {
			t.Fatal(err)
		}
		if time.Since(start) > 2*time.Second {
			t.Fatal("blocked writer")
		}
	}
}

// A reader that remains pinned during escalation must produce a clean busy
// result and leave no busy timeout on the maintenance connection.
func TestWALMaintenanceEscalationRestoresTimeout(t *testing.T) {
	ctx := t.Context()
	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.ExecContext(ctx, "CREATE TABLE busy_probe(id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	tx, err := s.ReadDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM busy_probe").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO busy_probe VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	db, err := s.openWALMaintenanceDB(s.statePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var c WALMaintenanceCycle
	if err := c.escalateWALReset(ctx, conn, 25); err != nil || !c.EscalatedReset || !c.ResetBusy || c.ResetSucceeded {
		t.Fatalf("busy escalation: %+v (%v)", c, err)
	}
	if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&n); err != nil || n != 0 {
		t.Fatalf("busy_timeout = %d (%v)", n, err)
	}
}
