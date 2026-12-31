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
//   5. After repeated starvation on a large, nearly backfilled WAL, allow
//      one TRUNCATE with a bounded SQLite busy wait on this connection.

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

const (
	// defaultWALMaintenanceTriggerBytes is the WAL file size above which the
	// independent maintenance worker runs a relief cycle (2x the 64 MiB
	// journal_size_limit so ordinary steady-state WAL opens no extra conn).
	defaultWALMaintenanceTriggerBytes int64 = 2 * dbx.SQLiteJournalSizeLimit
	// defaultWALMaintenanceInterval is the steady-state check interval.
	defaultWALMaintenanceInterval = 30 * time.Second
	// defaultWALMaintenanceMaxBackoff caps exponential backoff after consecutive errors.
	defaultWALMaintenanceMaxBackoff = 10 * time.Minute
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
)

// walMaintenanceConfig holds per-store tuning overrides and test hooks under
// walMaintenanceState.mu so tests never mutate package globals or race across
// stores. Zero fields fall back to the defaultWALMaintenance* constants.
type walMaintenanceConfig struct {
	escalateBytes              int64
	escalateAfterStarved       int64
	escalateMaxRemainingFrames int64
	escalateBusyTimeoutMS      int64
	triggerBytes               int64
	interval                   time.Duration
	maxBackoff                 time.Duration
	openHook                   func(statePath string) (*sql.DB, error)
	beforePassive              func(round int)
	beforeReset                func(attempt int)
}

func (s *Store) walMaintenanceSettings() walMaintenanceConfig {
	cfg := walMaintenanceConfig{
		escalateBytes:              8 * dbx.SQLiteJournalSizeLimit,
		escalateAfterStarved:       3,
		escalateMaxRemainingFrames: 16384,
		escalateBusyTimeoutMS:      1000,
		triggerBytes:               defaultWALMaintenanceTriggerBytes,
		interval:                   defaultWALMaintenanceInterval,
		maxBackoff:                 defaultWALMaintenanceMaxBackoff,
	}
	if s == nil {
		return cfg
	}
	s.walMaint.mu.Lock()
	defer s.walMaint.mu.Unlock()
	if s.walMaint.cfg.triggerBytes > 0 {
		cfg.triggerBytes = s.walMaint.cfg.triggerBytes
	}
	if s.walMaint.cfg.interval > 0 {
		cfg.interval = s.walMaint.cfg.interval
	}
	if s.walMaint.cfg.maxBackoff > 0 {
		cfg.maxBackoff = s.walMaint.cfg.maxBackoff
	}
	if v := s.walMaint.cfg.escalateBytes; v > 0 {
		cfg.escalateBytes = v
	}
	if v := s.walMaint.cfg.escalateAfterStarved; v > 0 {
		cfg.escalateAfterStarved = v
	}
	if v := s.walMaint.cfg.escalateMaxRemainingFrames; v > 0 {
		cfg.escalateMaxRemainingFrames = v
	}
	if v := s.walMaint.cfg.escalateBusyTimeoutMS; v > 0 {
		cfg.escalateBusyTimeoutMS = v
	}
	cfg.openHook = s.walMaint.cfg.openHook
	cfg.beforePassive = s.walMaint.cfg.beforePassive
	cfg.beforeReset = s.walMaint.cfg.beforeReset
	return cfg
}

func (s *Store) configureWALMaintenance(fn func(*walMaintenanceConfig)) {
	if s == nil || fn == nil {
		return
	}
	m := &s.walMaint
	m.mu.Lock()
	fn(&m.cfg)
	wake := m.wake
	m.mu.Unlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// WALMaintenanceCycle records one independent maintenance relief cycle.
type WALMaintenanceCycle struct {
	SnapshotGap        bool `json:"snapshot_gap,omitempty"`
	interrupted        bool
	At                 time.Time `json:"at"`
	WALBefore          int64     `json:"wal_bytes_before"`
	WALAfter           int64     `json:"wal_bytes_after"`
	PassiveRounds      int       `json:"passive_rounds"`
	LogFrames          int64     `json:"log_frames"`
	Checkpointed       int64     `json:"checkpointed_frames"`
	WriterFramesDelta  int64     `json:"writer_frames_delta"`
	BackfillIncomplete bool      `json:"backfill_incomplete,omitempty"`
	ResetAttempted     bool      `json:"reset_attempted,omitempty"`
	EscalatedReset     bool      `json:"escalated_reset,omitempty"`
	ResetSucceeded     bool      `json:"reset_succeeded,omitempty"`
	ResetBusy          bool      `json:"reset_busy,omitempty"`
	SkippedOverlap     bool      `json:"skipped_overlap,omitempty"`
	Duration           string    `json:"duration"`
	Error              string    `json:"error,omitempty"`
}

// WALMaintenanceStats is the independent WAL relief summary reported under
// WALStats.Maintenance on /api/runtime/observability.
type WALMaintenanceStats struct {
	GapOffers           int64                `json:"gap_offers,omitempty"`
	GapRuns             int64                `json:"gap_runs,omitempty"`
	GapResets           int64                `json:"gap_resets,omitempty"`
	GapWaitMillis       int64                `json:"gap_wait_ms,omitempty"`
	GapWaitTimeouts     int64                `json:"gap_wait_timeouts,omitempty"`
	TriggerBytes        int64                `json:"trigger_bytes"`
	Runs                int64                `json:"runs"`
	EscalatedResets     int64                `json:"escalated_resets,omitempty"` // Attempts, including busy outcomes.
	Resets              int64                `json:"resets"`
	IncompleteBackfills int64                `json:"incomplete_backfills"`
	BusySkips           int64                `json:"busy_skips"`
	OverlapSkips        int64                `json:"overlap_skips"`
	Errors              int64                `json:"errors"`
	ConsecutiveFailures int64                `json:"consecutive_failures"`
	LastMaintenance     *WALMaintenanceCycle `json:"last_maintenance,omitempty"`
}

type walMaintenanceState struct {
	mu                 sync.Mutex
	cancel             context.CancelFunc
	done               chan struct{}
	wake               chan struct{}
	gaps               chan snapshotGap
	gapEligible        bool
	window             snapshotGap
	activeWorkers      int
	stopping           bool
	canceled           bool
	restartOnDrain     bool
	cfg                walMaintenanceConfig
	stats              WALMaintenanceStats
	consecutiveStarved int64
	cycleActive        atomic.Bool
}

func (s *Store) openWALMaintenanceDB(statePath string) (*sql.DB, error) {
	if fn := s.walMaintenanceSettings().openHook; fn != nil {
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
	return walMaintenanceBackoffWith(defaultWALMaintenanceInterval, defaultWALMaintenanceMaxBackoff, consecutiveFailures)
}

func walMaintenanceBackoffWith(base, maxD time.Duration, consecutiveFailures int64) time.Duration {
	if base <= 0 {
		base = time.Second
	}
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

// launchWALMaintenanceLocked starts a single worker goroutine. Caller MUST
// hold s.walMaint.mu and ensure s.walMaint.done == nil.
func (s *Store) launchWALMaintenanceLocked() {
	m := &s.walMaint
	if m.wake == nil {
		m.wake = make(chan struct{}, 1)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	wake := m.wake
	gaps := make(chan snapshotGap, 1)
	m.gaps = gaps
	m.window = snapshotGap{}
	m.gapEligible = false
	m.cancel = cancel
	m.done = done
	m.canceled = false
	m.activeWorkers = 1

	go func() {
		defer func() {
			m.mu.Lock()
			if m.done == done {
				m.cancel = nil
				m.done = nil
				m.canceled = false
				m.activeWorkers = 0
				if m.restartOnDrain && !m.stopping {
					m.restartOnDrain = false
					s.launchWALMaintenanceLocked()
				}
			}
			m.mu.Unlock()
			close(done)
		}()
		s.runWALMaintenanceLoop(ctx, wake, gaps)
	}()
}

// startWALMaintenance launches the single independent WAL maintenance worker
// for an open store. Calling it repeatedly or concurrently is idempotent and
// never spawns overlapping workers. If a prior Close timed out leaving a
// canceled worker still draining, startWALMaintenance schedules an automatic
// restart upon drain unless a subsequent Close cancels it.
func (s *Store) startWALMaintenance() {
	if s == nil || s.statePath == "" {
		return
	}
	m := &s.walMaint
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopping = false
	if m.done != nil {
		if m.canceled {
			m.restartOnDrain = true
		}
		return
	}
	m.restartOnDrain = false
	s.launchWALMaintenanceLocked()
}

// stopWALMaintenance cancels the background WAL maintenance worker and waits
// up to deadline for it (and any in-flight maintenance connection) to exit.
// Any pending restart-on-drain from a prior timed-out Close is cleared so a
// subsequent Close never races with a restarting worker. Never holds
// walMaint.mu across channel waits.
func (s *Store) stopWALMaintenance(deadline time.Time) error {
	if s == nil {
		return nil
	}
	m := &s.walMaint
	for {
		m.mu.Lock()
		m.stopping = true
		m.restartOnDrain = false
		cancel, done := m.cancel, m.done
		if done != nil {
			m.canceled = true
		}
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done == nil {
			return nil
		}
		wait := time.Until(deadline)
		if wait <= 0 {
			select {
			case <-done:
				continue
			default:
				return errors.New("wal maintenance worker did not exit before close deadline")
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-done:
			timer.Stop()
		case <-timer.C:
			return errors.New("wal maintenance worker did not exit before close deadline")
		}
	}
}

func (s *Store) resetWALMaintenanceStats() {
	if s == nil {
		return
	}
	s.walMaint.mu.Lock()
	s.walMaint.stats = WALMaintenanceStats{}
	s.walMaint.consecutiveStarved = 0
	s.walMaint.gapEligible = false
	s.walMaint.mu.Unlock()
}

func (s *Store) walMaintenanceDoneChan() <-chan struct{} {
	if s == nil {
		return nil
	}
	s.walMaint.mu.Lock()
	defer s.walMaint.mu.Unlock()
	return s.walMaint.done
}

func (s *Store) walMaintenanceIsStopping() bool {
	if s == nil {
		return false
	}
	s.walMaint.mu.Lock()
	defer s.walMaint.mu.Unlock()
	return s.walMaint.stopping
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
	if s.walMaint.cfg.triggerBytes > 0 {
		st.TriggerBytes = s.walMaint.cfg.triggerBytes
	} else {
		st.TriggerBytes = defaultWALMaintenanceTriggerBytes
	}
	if st.LastMaintenance != nil {
		cp := *st.LastMaintenance
		st.LastMaintenance = &cp
	}
	return &st
}

type snapshotGap struct {
	until time.Time
	runs  int64
	done  chan struct{}
}

// Under 2% of the 15s intake budget. The worker has a separate lifecycle
// and can finish later even if the graph reader has already moved on.
const snapshotGapWait = 250 * time.Millisecond

// The slot is held, but there is no open graph transaction or borrowed
// connection. Only the worker may checkpoint. The worker generation owns
// its queue, so a failed Close or Reopen cannot transfer a pending request.
func (s *Store) offerSnapshotGap(ctx context.Context) {
	start := time.Now()
	if deadline, ok := ctx.Deadline(); ok && deadline.Sub(start) <= snapshotGapWait {
		return
	}
	if ctx.Err() != nil {
		return
	}
	m := &s.walMaint
	m.mu.Lock()
	if m.done == nil || m.canceled || m.stopping {
		m.mu.Unlock()
		return
	}
	stopped := m.done
	req := m.window
	if m.gapEligible {
		// Consume even if the WAL has shrunk below threshold.
		m.gapEligible = false
		req = snapshotGap{runs: m.stats.Runs, done: make(chan struct{}), until: start.Add(snapshotGapWait)}
		select {
		case m.gaps <- req:
			m.window = req
			m.stats.GapOffers++
		default:
			m.mu.Unlock()
			return
		}
	} else if !start.Before(req.until) {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	// A replacement for a canceled caller may share only the remaining
	// interval. A completed cycle releases all such readers immediately.
	select {
	case <-req.done:
		return
	default:
	}
	timer := time.NewTimer(time.Until(req.until))
	defer timer.Stop()
	expired := false
	select {
	case <-req.done:
	case <-stopped:
	case <-ctx.Done():
	case <-timer.C:
		expired = true
	}
	elapsed := time.Since(start)
	m.mu.Lock()
	if m.done == stopped {
		m.stats.GapWaitMillis += elapsed.Milliseconds()
		if expired {
			m.stats.GapWaitTimeouts++
		}
	}
	m.mu.Unlock()
}

func (s *Store) runWALMaintenanceLoop(ctx context.Context, wake <-chan struct{}, gaps <-chan snapshotGap) {
	var consecutiveFailures int64
	for {
		cfg := s.walMaintenanceSettings()
		wait := walMaintenanceBackoffWith(cfg.interval, cfg.maxBackoff, consecutiveFailures)
		timer := time.NewTimer(wait)
		var gap snapshotGap
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			timer.Stop()
			continue
		case gap = <-gaps:
			timer.Stop()
			// A timed pass may have completed while the request was queued.
			// Never retry across a newer outcome, including an error backoff.
			if st := s.walMaintenanceStatsSnapshot(); st == nil || st.Runs != gap.runs {
				close(gap.done)
				continue
			}
		case <-timer.C:
		}
		cyc := s.runWALCycle(ctx, gap.done != nil)
		if gap.done != nil {
			close(gap.done)
		}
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
	return s.runWALCycle(ctx, false)
}

func (s *Store) runWALCycle(ctx context.Context, gap bool) WALMaintenanceCycle {
	started := time.Now()
	cyc := WALMaintenanceCycle{
		At:          started.UTC(),
		SnapshotGap: gap,
	}
	if s == nil || s.statePath == "" {
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		return cyc
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cyc.WALBefore = s.walFileBytes()
	if !s.walMaint.cycleActive.CompareAndSwap(false, true) {
		cyc.SkippedOverlap = true
		cyc.WALAfter = cyc.WALBefore
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}
	defer s.walMaint.cycleActive.Store(false)

	cfg := s.walMaintenanceSettings()
	if cyc.WALBefore <= cfg.triggerBytes {
		s.walMaint.mu.Lock()
		s.walMaint.consecutiveStarved = 0
		s.walMaint.mu.Unlock()
		cyc.WALAfter = cyc.WALBefore
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		return cyc
	}
	if err := ctx.Err(); err != nil {
		cyc.interrupted = errors.Is(err, context.Canceled)
		cyc.Error = err.Error()
		cyc.WALAfter = s.walFileBytes()
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}

	cycleCtx, cancel := context.WithTimeout(ctx, walMaintenanceCycleTimeout)
	defer cancel()

	maintDB, err := s.openWALMaintenanceDB(s.statePath)
	if err != nil {
		cyc.interrupted = errors.Is(err, context.Canceled)
		cyc.Error = fmt.Sprintf("open maintenance db: %v", err)
		cyc.WALAfter = s.walFileBytes()
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}
	defer func() { _ = maintDB.Close() }()

	conn, err := maintDB.Conn(cycleCtx)
	if err != nil {
		cyc.interrupted = errors.Is(err, context.Canceled)
		cyc.Error = fmt.Sprintf("acquire maintenance conn: %v", err)
		cyc.WALAfter = s.walFileBytes()
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}
	defer func() { _ = conn.Close() }()

	// Pin busy_timeout = 0 and disable autocheckpoint on this single
	// maintenance connection so ordinary TRUNCATE never waits on writers or readers.
	if _, err := conn.ExecContext(cycleCtx, `PRAGMA busy_timeout = 0`); err != nil {
		cyc.interrupted = errors.Is(err, context.Canceled)
		cyc.Error = fmt.Sprintf("set busy_timeout=0: %v", err)
		cyc.WALAfter = s.walFileBytes()
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}
	var gotBusy int64
	if err := conn.QueryRowContext(cycleCtx, `PRAGMA busy_timeout`).Scan(&gotBusy); err != nil || gotBusy != 0 {
		cyc.interrupted = errors.Is(err, context.Canceled)
		cyc.Error = fmt.Sprintf("verify busy_timeout=0: got %d (%v)", gotBusy, err)
		cyc.WALAfter = s.walFileBytes()
		cyc.Duration = time.Since(started).Round(time.Millisecond).String()
		s.recordWALMaintenanceCycle(cyc)
		return cyc
	}
	if _, err := conn.ExecContext(cycleCtx, `PRAGMA wal_autocheckpoint = 0`); err != nil {
		cyc.interrupted = errors.Is(err, context.Canceled)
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
		nearHead         bool // Last PASSIVE result, independent of TRUNCATE output.
	)
	nearEnough := func(busy, logFrames, checkpointed int64) bool {
		return busy == 0 && logFrames > 0 && checkpointed >= 0 && checkpointed <= logFrames &&
			logFrames-checkpointed <= cfg.escalateMaxRemainingFrames
	}
passiveLoop:
	for round := 1; round <= walMaintenanceMaxPassiveRounds; round++ {
		if err := cycleCtx.Err(); err != nil {
			cyc.interrupted = errors.Is(err, context.Canceled)
			cyc.Error = err.Error()
			break passiveLoop
		}
		if fn := s.walMaintenanceSettings().beforePassive; fn != nil {
			fn(round)
		}
		var busy, logFrames, checkpointed int64
		if err := conn.QueryRowContext(cycleCtx, `PRAGMA wal_checkpoint(PASSIVE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
			cyc.interrupted = errors.Is(err, context.Canceled)
			cyc.Error = fmt.Sprintf("passive round %d: %v", round, err)
			break passiveLoop
		}
		nearHead = nearEnough(busy, logFrames, checkpointed)
		cyc.PassiveRounds = round
		cyc.LogFrames = logFrames
		cyc.Checkpointed = checkpointed
		if busy != 0 {
			// A competing checkpoint can occupy the first instant of the gap.
			// Yield once using the existing round pause. Never interpret busy
			// frame counts (which can be -1) as backfill progress.
			if gap && round == 1 {
				select {
				case <-cycleCtx.Done():
					cyc.interrupted = errors.Is(cycleCtx.Err(), context.Canceled)
					cyc.Error = cycleCtx.Err().Error()
					break passiveLoop
				case <-time.After(walMaintenanceRoundPause):
					continue
				}
			}
			cyc.BackfillIncomplete = true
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
			cyc.BackfillIncomplete = true
			break passiveLoop
		}
		if round == walMaintenanceMaxPassiveRounds {
			if busy != 0 || remaining > walMaintenanceCaughtUpFrames {
				cyc.BackfillIncomplete = true
			}
			break passiveLoop
		}
		prevCheckpointed = checkpointed
		timer := time.NewTimer(walMaintenanceRoundPause)
		select {
		case <-cycleCtx.Done():
			timer.Stop()
			cyc.interrupted = errors.Is(cycleCtx.Err(), context.Canceled)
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
				cyc.interrupted = errors.Is(err, context.Canceled)
				cyc.Error = err.Error()
				break resetLoop
			}
			if attempt > 1 {
				timer := time.NewTimer(walMaintenanceResetRetryPause)
				select {
				case <-cycleCtx.Done():
					timer.Stop()
					cyc.interrupted = errors.Is(cycleCtx.Err(), context.Canceled)
					cyc.Error = cycleCtx.Err().Error()
					break resetLoop
				case <-timer.C:
				}
				// Re-check caught-up state via quick PASSIVE before retrying reset.
				var pBusy, pLog, pCkpt int64
				if err := conn.QueryRowContext(cycleCtx, `PRAGMA wal_checkpoint(PASSIVE)`).Scan(&pBusy, &pLog, &pCkpt); err != nil {
					cyc.interrupted = errors.Is(err, context.Canceled)
					cyc.Error = fmt.Sprintf("pre-reset passive %d: %v", attempt, err)
					break resetLoop
				}
				nearHead = nearEnough(pBusy, pLog, pCkpt)
				cyc.LogFrames, cyc.Checkpointed = pLog, pCkpt
				if pBusy == 0 && (pCkpt < 0 || pLog < pCkpt) {
					cyc.Error = "invalid pre-reset WAL frame counts"
					break resetLoop
				}
				if firstLogFrames >= 0 && pLog > firstLogFrames {
					cyc.WriterFramesDelta = pLog - firstLogFrames
				}
				if pBusy != 0 || pLog-pCkpt > walMaintenanceCaughtUpFrames {
					cyc.BackfillIncomplete = true
					break resetLoop
				}
			}
			if fn := s.walMaintenanceSettings().beforeReset; fn != nil {
				fn(attempt)
			}
			if err := cyc.truncateWAL(cycleCtx, conn); err != nil {
				cyc.interrupted = errors.Is(err, context.Canceled)
				cyc.Error = fmt.Sprintf("truncate attempt %d: %v", attempt, err)
				break resetLoop
			}
			if cyc.ResetSucceeded {
				break resetLoop
			}
		}
	}

	// Count only previously completed cycles. A small tail limits the work
	// observed at PASSIVE time, but even a recent mark can still be pinned.
	if cyc.Error == "" && !cyc.ResetSucceeded && (!caughtUp || cyc.ResetBusy) && nearHead &&
		s.walFileBytes() >= cfg.escalateBytes {
		s.walMaint.mu.Lock()
		starved := s.walMaint.consecutiveStarved
		s.walMaint.mu.Unlock()
		if starved >= cfg.escalateAfterStarved {
			if err := cyc.escalateWALReset(cycleCtx, conn, cfg.escalateBusyTimeoutMS); err != nil {
				cyc.interrupted = errors.Is(err, context.Canceled)
				cyc.Error = fmt.Sprintf("escalated truncate: %v", err)
			}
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

func (cyc *WALMaintenanceCycle) truncateWAL(ctx context.Context, conn *sql.Conn) error {
	cyc.ResetAttempted = true
	var busy int64
	if err := conn.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &cyc.LogFrames, &cyc.Checkpointed); err != nil {
		return err
	}
	cyc.ResetBusy = busy != 0
	if cyc.ResetBusy {
		return nil
	}
	if cyc.LogFrames != 0 || cyc.Checkpointed != 0 {
		return errors.New("truncate did not return zero WAL frame counts")
	}
	cyc.ResetSucceeded = true
	cyc.BackfillIncomplete = false
	return nil
}

func (cyc *WALMaintenanceCycle) escalateWALReset(ctx context.Context, conn *sql.Conn, timeoutMS int64) (err error) {
	defer func() {
		// Restore even when the worker was canceled during the checkpoint.
		if _, restoreErr := conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA busy_timeout = 0`); restoreErr != nil {
			err = errors.Join(err, fmt.Errorf("restore busy_timeout: %w", restoreErr))
		}
	}()
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout = %d", timeoutMS)); err != nil {
		return fmt.Errorf("set busy_timeout: %w", err)
	}
	cyc.EscalatedReset = true
	return cyc.truncateWAL(ctx, conn)
}

func (s *Store) recordWALMaintenanceCycle(cyc WALMaintenanceCycle) {
	m := &s.walMaint
	m.mu.Lock()
	defer m.mu.Unlock()
	if cyc.SkippedOverlap {
		m.stats.OverlapSkips++
		return
	}
	trigger := m.cfg.triggerBytes
	if trigger <= 0 {
		trigger = defaultWALMaintenanceTriggerBytes
	}
	if cyc.Error != "" || cyc.ResetSucceeded || cyc.WALAfter <= trigger {
		m.consecutiveStarved = 0
	} else if cyc.BackfillIncomplete || cyc.ResetBusy {
		m.consecutiveStarved++
	}
	// A shutdown intentionally interrupts the running cycle.
	if m.canceled && cyc.interrupted {
		return
	}
	// Report only the final disposition when a reset retry cannot proceed.
	if cyc.Error != "" || (cyc.BackfillIncomplete && !cyc.EscalatedReset) {
		cyc.ResetBusy = false
	}
	m.stats.Runs++
	if cyc.EscalatedReset {
		m.stats.EscalatedResets++
	}
	if cyc.SnapshotGap {
		m.stats.GapRuns++
		if cyc.ResetSucceeded {
			m.stats.GapResets++
		}
	}
	m.gapEligible = (cyc.BackfillIncomplete || (cyc.ResetBusy && !cyc.ResetSucceeded)) && !cyc.SnapshotGap && cyc.Error == ""
	if cyc.Error != "" {
		m.stats.Errors++
		m.stats.ConsecutiveFailures++
	} else {
		m.stats.ConsecutiveFailures = 0
	}
	if cyc.ResetSucceeded {
		m.stats.Resets++
	}
	if cyc.Error == "" && cyc.BackfillIncomplete {
		m.stats.IncompleteBackfills++
	}
	if cyc.Error == "" && !cyc.BackfillIncomplete && cyc.ResetBusy && !cyc.ResetSucceeded {
		m.stats.BusySkips++
	}
	cp := cyc
	m.stats.LastMaintenance = &cp
}
