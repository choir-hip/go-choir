package store

// Independent WAL reset-starvation relief (wal_maintenance.go).
//
// Under concurrent readers and continuous writers, SQLite WAL mode can starve
// WAL reset indefinitely even when journal_size_limit = 64 MiB is configured:
// any reader that opens while nBackfill < mxFrame acquires a non-zero WAL read
// mark (aReadMark[1..4] > 0), preventing subsequent commits from resetting the
// WAL to frame 1 and truncating it. Running PRAGMA wal_checkpoint(PASSIVE) on
// the single production write-pool connection (s.db, MaxOpenConns=1) would
// serialize all writers behind a multi-minute backfill on a multi-GB WAL.
//
// This worker runs automatically with Store (Open/Reopen -> Close; no new
// switches, no lease or authority changes, no manual WAL file edits or
// truncation):
//   1. When state.db-wal stays at or below walMaintenanceTriggerBytes (128 MiB,
//      2x SQLiteJournalSizeLimit), it opens zero extra connections.
//   2. When state.db-wal exceeds the trigger, it opens one on-demand
//      independent maintenance connection off s.db with PRAGMA busy_timeout=0
//      and PRAGMA wal_autocheckpoint=0, closed via defer at cycle end.
//   3. Stage 1 runs bounded PASSIVE backfill rounds off the write pool while
//      monitoring writer frame progression, stopping cleanly if an active
//      reader pins an older read mark without forward progress.
//   4. Stage 2 attempts non-waiting (busy_timeout=0) PRAGMA wal_checkpoint(TRUNCATE)
//      ONLY once Stage 1 is caught up (uncheckpointed frames <=
//      walMaintenanceCaughtUpFrames), retrying briefly across commit gaps and
//      backing off cleanly on busy or error.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx"
)

var (
	// walMaintenanceTriggerBytes is the WAL file size above which the
	// independent maintenance worker runs a relief cycle (2x the 64 MiB
	// journal_size_limit so ordinary steady-state WAL opens no extra conn).
	walMaintenanceTriggerBytes int64 = 2 * dbx.SQLiteJournalSizeLimit
	// walMaintenanceInterval is the steady-state check interval.
	walMaintenanceInterval = 30 * time.Second
	// walMaintenanceMaxBackoff caps exponential backoff after consecutive errors.
	walMaintenanceMaxBackoff = 10 * time.Minute
	// walMaintenanceCycleTimeout bounds one relief cycle end-to-end.
	walMaintenanceCycleTimeout = 2 * time.Minute
	// walMaintenanceMaxPassiveRounds bounds Stage 1 PASSIVE catch-up rounds
	// per cycle so heavy write rates cannot spin forever.
	walMaintenanceMaxPassiveRounds = 8
	// walMaintenanceCaughtUpFrames is the maximum remaining uncheckpointed
	// frames after Stage 1 PASSIVE before Stage 2 non-waiting TRUNCATE is
	// attempted (~1 MiB at 4 KiB pages).
	walMaintenanceCaughtUpFrames int64 = 256
	// walMaintenanceRoundPause yields briefly between Stage 1 PASSIVE rounds.
	walMaintenanceRoundPause = 50 * time.Millisecond
	// walMaintenanceMaxResetAttempts bounds non-waiting (busy_timeout=0)
	// TRUNCATE attempts once caught up.
	walMaintenanceMaxResetAttempts = 3
	// walMaintenanceResetRetryPause yields briefly between non-waiting reset
	// attempts so concurrent commits and short readers clear naturally.
	walMaintenanceResetRetryPause = 25 * time.Millisecond

	// Test seams (nil in production; accessed via helpers so tests toggling
	// hooks while a background worker runs remain race-free).
	walMaintenanceHooksMu           sync.RWMutex
	walMaintenanceOpenHook          func(statePath string) (*sql.DB, error)
	walMaintenanceBeforePassiveHook func(round int)
	walMaintenanceBeforeResetHook   func(attempt int)
)

func getWALMaintenanceOpenHook() func(string) (*sql.DB, error) {
	walMaintenanceHooksMu.RLock()
	defer walMaintenanceHooksMu.RUnlock()
	return walMaintenanceOpenHook
}

func getWALMaintenanceBeforePassiveHook() func(int) {
	walMaintenanceHooksMu.RLock()
	defer walMaintenanceHooksMu.RUnlock()
	return walMaintenanceBeforePassiveHook
}

func getWALMaintenanceBeforeResetHook() func(int) {
	walMaintenanceHooksMu.RLock()
	defer walMaintenanceHooksMu.RUnlock()
	return walMaintenanceBeforeResetHook
}

// WALMaintenanceCycle records one independent maintenance relief cycle.
type WALMaintenanceCycle struct {
	At                time.Time `json:"at"`
	WALBefore         int64     `json:"wal_bytes_before"`
	WALAfter          int64     `json:"wal_bytes_after"`
	PassiveRounds     int       `json:"passive_rounds"`
	LogFrames         int64     `json:"log_frames"`
	Checkpointed      int64     `json:"checkpointed_frames"`
	WriterFramesDelta int64     `json:"writer_frames_delta"`
	PinnedByReader    bool      `json:"pinned_by_reader,omitempty"`
	ResetAttempted    bool      `json:"reset_attempted,omitempty"`
	ResetSucceeded    bool      `json:"reset_succeeded,omitempty"`
	ResetBusy         bool      `json:"reset_busy,omitempty"`
	SkippedOverlap    bool      `json:"skipped_overlap,omitempty"`
	Duration          string    `json:"duration"`
	Error             string    `json:"error,omitempty"`
}

// WALMaintenanceStats is the independent WAL relief summary reported under
// WALStats.Maintenance on /api/runtime/observability.
type WALMaintenanceStats struct {
	TriggerBytes        int64                `json:"trigger_bytes"`
	Runs                int64                `json:"runs"`
	Resets              int64                `json:"resets"`
	PinnedSkips         int64                `json:"pinned_skips"`
	BusySkips           int64                `json:"busy_skips"`
	OverlapSkips        int64                `json:"overlap_skips"`
	Errors              int64                `json:"errors"`
	ConsecutiveFailures int64                `json:"consecutive_failures"`
	LastMaintenance     *WALMaintenanceCycle `json:"last_maintenance,omitempty"`
}

type walMaintenanceState struct {
	mu            sync.Mutex
	cancel        context.CancelFunc
	done          chan struct{}
	activeWorkers int
	stats         WALMaintenanceStats
	cycleActive   atomic.Bool
}

func openWALMaintenanceDB(statePath string) (*sql.DB, error) {
	if fn := getWALMaintenanceOpenHook(); fn != nil {
		return fn(statePath)
	}
	return defaultOpenWALMaintenanceDB(statePath)
}

func defaultOpenWALMaintenanceDB(statePath string) (*sql.DB, error) {
	// Only the store opener may create the database or select WAL mode.
	path, err := filepath.Abs(statePath)
	if err != nil {
		return nil, err
	}
	opts := url.Values{"mode": {"rw"}, "_pragma": {"busy_timeout(0)", "synchronous(FULL)"}}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: opts.Encode()}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return db, nil
}

func walMaintenanceBackoff(consecutiveFailures int64) time.Duration {
	base := walMaintenanceInterval
	if base <= 0 {
		base = time.Second
	}
	maxD := walMaintenanceMaxBackoff
	if maxD < base {
		maxD = base
	}
	if consecutiveFailures <= 0 {
		return base
	}
	d := base
	for i := int64(0); i < consecutiveFailures; i++ {
		if d >= maxD/2 {
			return maxD
		}
		d *= 2
	}
	return d
}

// startWALMaintenance launches the single independent WAL maintenance worker
// for an open store. Calling it repeatedly or concurrently is idempotent and
// never spawns overlapping workers.
func (s *Store) startWALMaintenance() {
	if s == nil || s.statePath == "" {
		return
	}
	m := &s.walMaint
	m.mu.Lock()
	if m.cancel != nil {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.cancel = cancel
	m.done = done
	m.activeWorkers = 1
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			if m.done == done {
				m.cancel = nil
				m.done = nil
				m.activeWorkers = 0
			}
			m.mu.Unlock()
			close(done)
		}()
		s.runWALMaintenanceLoop(ctx)
	}()
}

// stopWALMaintenance cancels the background WAL maintenance worker and waits
// up to deadline for it (and any in-flight maintenance connection) to exit.
// Never holds walMaint.mu across channel waits.
func (s *Store) stopWALMaintenance(deadline time.Time) error {
	if s == nil {
		return nil
	}
	m := &s.walMaint
	m.mu.Lock()
	cancel, done := m.cancel, m.done
	m.mu.Unlock()
	if cancel == nil || done == nil {
		return nil
	}
	cancel()
	wait := time.Until(deadline)
	if wait <= 0 {
		select {
		case <-done:
			return nil
		default:
			return errors.New("wal maintenance worker did not exit before close deadline")
		}
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		return errors.New("wal maintenance worker did not exit before close deadline")
	}
}

func (s *Store) walMaintenanceWorkersActive() int {
	if s == nil {
		return 0
	}
	s.walMaint.mu.Lock()
	defer s.walMaint.mu.Unlock()
	return s.walMaint.activeWorkers
}

func (s *Store) walMaintenanceStatsSnapshot() *WALMaintenanceStats {
	if s == nil {
		return nil
	}
	s.walMaint.mu.Lock()
	defer s.walMaint.mu.Unlock()
	st := s.walMaint.stats
	if st.Runs == 0 && st.OverlapSkips == 0 && st.Errors == 0 {
		return nil
	}
	st.TriggerBytes = walMaintenanceTriggerBytes
	if st.LastMaintenance != nil {
		cp := *st.LastMaintenance
		st.LastMaintenance = &cp
	}
	return &st
}

func (s *Store) runWALMaintenanceLoop(ctx context.Context) {
	var consecutiveFailures int64
	for {
		wait := walMaintenanceBackoff(consecutiveFailures)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if s.walFileBytes() <= walMaintenanceTriggerBytes {
			consecutiveFailures = 0
			continue
		}
		cyc := s.relieveWALOnce(ctx)
		if cyc.Error != "" && ctx.Err() == nil {
			consecutiveFailures++
		} else {
			consecutiveFailures = 0
		}
	}
}

// relieveWALOnce runs one bounded, non-overlapping WAL relief cycle on an
// independent maintenance SQLite connection off s.db.
func (s *Store) relieveWALOnce(ctx context.Context) WALMaintenanceCycle {
	started := time.Now()
	cyc := WALMaintenanceCycle{
		At:        started.UTC(),
		WALBefore: s.walFileBytes(),
	}
	if s == nil || s.statePath == "" {
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		return cyc
	}
	if !s.walMaint.cycleActive.CompareAndSwap(false, true) {
		cyc.SkippedOverlap = true
		cyc.WALAfter = cyc.WALBefore
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}
	defer s.walMaint.cycleActive.Store(false)

	if cyc.WALBefore <= walMaintenanceTriggerBytes {
		cyc.WALAfter = cyc.WALBefore
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		return cyc
	}
	if err := ctx.Err(); err != nil {
		cyc.Error = err.Error()
		cyc.WALAfter = s.walFileBytes()
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}

	cycleCtx, cancel := context.WithTimeout(ctx, walMaintenanceCycleTimeout)
	defer cancel()

	maintDB, err := openWALMaintenanceDB(s.statePath)
	if err != nil {
		cyc.Error = fmt.Sprintf("open maintenance db: %v", err)
		cyc.WALAfter = s.walFileBytes()
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}
	defer func() { _ = maintDB.Close() }()

	conn, err := maintDB.Conn(cycleCtx)
	if err != nil {
		cyc.Error = fmt.Sprintf("acquire maintenance conn: %v", err)
		cyc.WALAfter = s.walFileBytes()
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}
	defer func() { _ = conn.Close() }()

	// Pin busy_timeout = 0 and disable autocheckpoint on this single
	// maintenance connection so TRUNCATE never waits on writers or readers.
	if _, err := conn.ExecContext(cycleCtx, `PRAGMA busy_timeout = 0`); err != nil {
		cyc.Error = fmt.Sprintf("set busy_timeout=0: %v", err)
		cyc.WALAfter = s.walFileBytes()
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}
	var gotBusy int64
	if err := conn.QueryRowContext(cycleCtx, `PRAGMA busy_timeout`).Scan(&gotBusy); err != nil || gotBusy != 0 {
		cyc.Error = fmt.Sprintf("verify busy_timeout=0: got %d (%v)", gotBusy, err)
		cyc.WALAfter = s.walFileBytes()
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}
	if _, err := conn.ExecContext(cycleCtx, `PRAGMA wal_autocheckpoint = 0`); err != nil {
		cyc.Error = fmt.Sprintf("set wal_autocheckpoint=0: %v", err)
		cyc.WALAfter = s.walFileBytes()
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}

	// Stage 1: bounded PASSIVE backfill rounds off s.db while monitoring
	// writer frame progression.
	var (
		firstLogFrames   int64 = -1
		prevCheckpointed int64 = -1
		caughtUp         bool
	)
passiveLoop:
	for round := 1; round <= walMaintenanceMaxPassiveRounds; round++ {
		if err := cycleCtx.Err(); err != nil {
			cyc.Error = err.Error()
			break passiveLoop
		}
		if fn := getWALMaintenanceBeforePassiveHook(); fn != nil {
			fn(round)
		}
		var busy, logFrames, checkpointed int64
		if err := conn.QueryRowContext(cycleCtx, `PRAGMA wal_checkpoint(PASSIVE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
			cyc.Error = fmt.Sprintf("passive round %d: %v", round, err)
			break passiveLoop
		}
		cyc.PassiveRounds = round
		cyc.LogFrames = logFrames
		cyc.Checkpointed = checkpointed
		if busy != 0 {
			break passiveLoop
		}
		if checkpointed < 0 || logFrames < checkpointed {
			cyc.Error = "invalid passive WAL frame counts"
			break passiveLoop
		}
		if firstLogFrames < 0 {
			firstLogFrames = logFrames
		} else if logFrames > firstLogFrames {
			cyc.WriterFramesDelta = logFrames - firstLogFrames
		}
		if logFrames == 0 {
			caughtUp = true
			break passiveLoop
		}
		remaining := logFrames - checkpointed
		if busy == 0 && remaining <= walMaintenanceCaughtUpFrames {
			caughtUp = true
			break passiveLoop
		}
		// If an active reader pins an older read mark (SQLite PASSIVE
		// returns busy=0 with checkpointed stuck at the reader's mark) or
		// another checkpointer holds WAL_CKPT_LOCK (busy!=0) with zero
		// forward progress, stop immediately instead of spinning or trying
		// TRUNCATE.
		if checkpointed <= prevCheckpointed {
			cyc.PinnedByReader = true
			break passiveLoop
		}
		if round == walMaintenanceMaxPassiveRounds {
			if busy != 0 || remaining > walMaintenanceCaughtUpFrames {
				cyc.PinnedByReader = true
			}
			break passiveLoop
		}
		prevCheckpointed = checkpointed
		timer := time.NewTimer(walMaintenanceRoundPause)
		select {
		case <-cycleCtx.Done():
			timer.Stop()
			cyc.Error = cycleCtx.Err().Error()
			break passiveLoop
		case <-timer.C:
		}
	}

	// Stage 2: ONLY once Stage 1 is caught up AND WAL still exceeds the 64 MiB
	// journal_size_limit, attempt non-waiting (busy_timeout=0) SQLite TRUNCATE.
	if cyc.Error == "" && caughtUp && s.walFileBytes() > dbx.SQLiteJournalSizeLimit {
	resetLoop:
		for attempt := 1; attempt <= walMaintenanceMaxResetAttempts; attempt++ {
			if err := cycleCtx.Err(); err != nil {
				cyc.Error = err.Error()
				break resetLoop
			}
			if attempt > 1 {
				timer := time.NewTimer(walMaintenanceResetRetryPause)
				select {
				case <-cycleCtx.Done():
					timer.Stop()
					cyc.Error = cycleCtx.Err().Error()
					break resetLoop
				case <-timer.C:
				}
				// Re-check caught-up state via quick PASSIVE before retrying reset.
				var pBusy, pLog, pCkpt int64
				if err := conn.QueryRowContext(cycleCtx, `PRAGMA wal_checkpoint(PASSIVE)`).Scan(&pBusy, &pLog, &pCkpt); err != nil {
					cyc.Error = fmt.Sprintf("pre-reset passive %d: %v", attempt, err)
					break resetLoop
				}
				cyc.LogFrames, cyc.Checkpointed = pLog, pCkpt
				if pBusy == 0 && (pCkpt < 0 || pLog < pCkpt) {
					cyc.Error = "invalid pre-reset WAL frame counts"
					break resetLoop
				}
				if firstLogFrames >= 0 && pLog > firstLogFrames {
					cyc.WriterFramesDelta = pLog - firstLogFrames
				}
				if pBusy != 0 || pLog-pCkpt > walMaintenanceCaughtUpFrames {
					cyc.PinnedByReader = pBusy != 0
					break resetLoop
				}
			}
			if fn := getWALMaintenanceBeforeResetHook(); fn != nil {
				fn(attempt)
			}
			cyc.ResetAttempted = true
			var tBusy, tLog, tCkpt int64
			if err := conn.QueryRowContext(cycleCtx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&tBusy, &tLog, &tCkpt); err != nil {
				cyc.Error = fmt.Sprintf("truncate attempt %d: %v", attempt, err)
				break resetLoop
			}
			cyc.LogFrames, cyc.Checkpointed = tLog, tCkpt
			if tBusy == 0 {
				if tLog != 0 || tCkpt != 0 {
					cyc.Error = "truncate did not return zero WAL frame counts"
					break resetLoop
				}
				cyc.ResetSucceeded = true
				cyc.ResetBusy = false
				break resetLoop
			}
			cyc.ResetBusy = true
		}
	}

	cyc.WALAfter = s.walFileBytes()
	cyc.Duration = time.Since(started).Round(time.Millisecond).String()
	s.recordWALMaintenanceCycle(cyc)
	if cyc.Error != "" {
		log.Printf("store: wal maintenance: error after %d passive rounds (wal %d -> %d bytes in %s): %s",
			cyc.PassiveRounds, cyc.WALBefore, cyc.WALAfter, cyc.Duration, cyc.Error)
	} else if cyc.ResetSucceeded {
		log.Printf("store: wal maintenance: reset WAL %d -> %d bytes (%d passive rounds, writer_frames_delta=%d, %s)",
			cyc.WALBefore, cyc.WALAfter, cyc.PassiveRounds, cyc.WriterFramesDelta, cyc.Duration)
	}
	return cyc
}

func (s *Store) recordWALMaintenanceCycle(cyc WALMaintenanceCycle) {
	m := &s.walMaint
	m.mu.Lock()
	defer m.mu.Unlock()
	if cyc.SkippedOverlap {
		m.stats.OverlapSkips++
		return
	}
	m.stats.Runs++
	if cyc.Error != "" {
		m.stats.Errors++
		m.stats.ConsecutiveFailures++
	} else {
		m.stats.ConsecutiveFailures = 0
	}
	if cyc.ResetSucceeded {
		m.stats.Resets++
	}
	if cyc.PinnedByReader {
		m.stats.PinnedSkips++
	}
	if cyc.ResetBusy && !cyc.ResetSucceeded {
		m.stats.BusySkips++
	}
	cp := cyc
	m.stats.LastMaintenance = &cp
}
