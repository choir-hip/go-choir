package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/entitytext"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// WM4: Capture desk local-region compression & Texture compression scoring
// (docs/design/world-machine-spec-2026-12-10.md §3.2, Laws L2/L4/L8/L9).
//
// Every newly ingested capture (from scheduled source polls or research reads)
// populates the computer's world-machine local-region collision graph
// idempotently keyed by capture_id on a bounded non-blocking background worker
// (Law L6: in-memory best-effort queue, never resumes across crashes, drops
// cleanly when full with a log line so poll/egress paths never stall). When a
// story Texture or story research desk reads raw capture text via
// ActionReadCapture (from_block == 0, non-empty body/blocks, full or
// >= 400-byte lead window) or ActionCorpusTexts, the host scores the capture
// desk's compression against raw ground-truth text via external
// ScoreTextureVsCapture while preserving the strictly positive raw-read floor.
// Management, management_task and non-story corpus reads never enqueue score
// jobs; repeated reads of one capture by one run dedupe on (run_id,
// capture_id); and ingest jobs keep their own queue drained ahead of scores so
// a score burst can never starve or drop capture ingestion.

const (
	wmMaxCaptureMentions        = 12
	wmMaxRawAuditChars          = 8000
	wmCaptureQueueCapacity      = 64 // ingest queue capacity, drained ahead of score work
	wmCaptureScoreQueueCapacity = 64 // score queue capacity, separate from ingest
	wmCaptureMaxScorePerCall    = 32
	wmCaptureWorkerJobTimeout   = 60 * time.Second
	// A transient failure retries the same job in place, in memory only
	// (Law L6: nothing is persisted or resumed at boot).
	wmCaptureMaxAttempts  = 3
	wmCaptureRetryBackoff = time.Second
)

type wmCaptureJobKind uint8

const (
	wmCaptureJobIngest wmCaptureJobKind = iota + 1
	wmCaptureJobScore
	wmCaptureJobBarrier
)

type wmCaptureJob struct {
	kind       wmCaptureJobKind
	ownerID    string
	computerID string
	sourceID   string
	captured   []sourcegraph.CapturedItem
	// arrivedAt is when the captures were handed over; every attempt stamps it.
	arrivedAt  time.Time
	runID      string
	scorerID   string
	scoreItems []worldmachine.TextureCaptureScoreInput
	done       chan struct{}
}

// wmCaptureQueueCounters are lightweight atomic counters for the capture
// worker's queue depth and drops, exposed for future live telemetry.
type wmCaptureQueueCounters struct {
	ingestQueued   atomic.Int64
	ingestEnqueued atomic.Int64
	ingestDropped  atomic.Int64
	scoreQueued    atomic.Int64
	scoreEnqueued  atomic.Int64
	scoreDropped   atomic.Int64
}

// WMCaptureQueueStats is a snapshot of the capture worker's atomic queue
// counters. Ingest and score are separate queues: score drops never displace
// ingest jobs.
type WMCaptureQueueStats struct {
	IngestQueued   int64 `json:"ingest_queued"`
	IngestEnqueued int64 `json:"ingest_enqueued"`
	IngestDropped  int64 `json:"ingest_dropped"`
	ScoreQueued    int64 `json:"score_queued"`
	ScoreEnqueued  int64 `json:"score_enqueued"`
	ScoreDropped   int64 `json:"score_dropped"`
}

// WMCaptureQueueStats returns a snapshot of the world-machine capture worker's
// queue and drop counters.
func (rt *Runtime) WMCaptureQueueStats() WMCaptureQueueStats {
	if rt == nil {
		return WMCaptureQueueStats{}
	}
	c := &rt.wmCaptureWork.counters
	return WMCaptureQueueStats{
		IngestQueued:   c.ingestQueued.Load(),
		IngestEnqueued: c.ingestEnqueued.Load(),
		IngestDropped:  c.ingestDropped.Load(),
		ScoreQueued:    c.scoreQueued.Load(),
		ScoreEnqueued:  c.scoreEnqueued.Load(),
		ScoreDropped:   c.scoreDropped.Load(),
	}
}

// wmCaptureWorker is a bounded, in-memory, exit-when-empty background worker
// for WM4 capture ingestion and egress compression scoring. It never persists
// queued jobs across crashes (Law L6) and never blocks poll or egress callers.
// Ingest and score jobs sit in separate bounded queues; the single worker
// always drains ingest jobs ahead of score jobs, so a score burst can never
// starve or drop capture ingestion.
type wmCaptureWorker struct {
	mu          sync.Mutex
	stopped     bool
	running     bool
	ctx         context.Context
	cancel      context.CancelFunc
	ingestQueue []wmCaptureJob
	scoreQueue  []wmCaptureJob
	counters    wmCaptureQueueCounters
	done        chan struct{}

	// Zero values take the defaults above; tests set them before the first
	// enqueue.
	jobTimeout   time.Duration
	retryBackoff time.Duration
	runJob       func(context.Context, wmCaptureJob) error
}

func (w *wmCaptureWorker) queuedLocked() int {
	return len(w.ingestQueue) + len(w.scoreQueue)
}

// mergeScoreJobLocked appends a score job's items to the newest queued score
// job of the same owner, computer, run and scorer when the combined batch
// stays within wmCaptureMaxScorePerCall. It never crosses a Flush barrier.
// The caller holds w.mu.
func (w *wmCaptureWorker) mergeScoreJobLocked(job wmCaptureJob) bool {
	if len(job.scoreItems) == 0 {
		return false
	}
	for i := len(w.scoreQueue) - 1; i >= 0; i-- {
		existing := &w.scoreQueue[i]
		if existing.kind == wmCaptureJobBarrier {
			return false
		}
		if existing.kind != wmCaptureJobScore {
			continue
		}
		if existing.ownerID != job.ownerID || existing.computerID != job.computerID ||
			existing.runID != job.runID || existing.scorerID != job.scorerID {
			continue
		}
		if len(existing.scoreItems)+len(job.scoreItems) > wmCaptureMaxScorePerCall {
			continue
		}
		existing.scoreItems = append(existing.scoreItems, job.scoreItems...)
		return true
	}
	return false
}

func (rt *Runtime) enqueueWMCaptureJob(job wmCaptureJob) bool {
	if rt == nil {
		return false
	}
	w := &rt.wmCaptureWork
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		switch job.kind {
		case wmCaptureJobScore:
			w.counters.scoreDropped.Add(1)
		case wmCaptureJobIngest:
			w.counters.ingestDropped.Add(1)
		}
		return false
	}
	if job.arrivedAt.IsZero() {
		job.arrivedAt = time.Now().UTC()
	}
	switch job.kind {
	case wmCaptureJobBarrier:
		// A Flush barrier waits behind every score job already queued; the
		// worker drains all queued ingest jobs ahead of it.
		w.scoreQueue = append(w.scoreQueue, job)
	case wmCaptureJobScore:
		// A burst of read_capture calls from one run arrives as many one-item
		// jobs; coalesce them into the tail queued job for that run (up to the
		// per-call item cap) so queued score work scales with active runs, not
		// with read call count, and cannot flood the 64-slot queue.
		if w.mergeScoreJobLocked(job) {
			return true
		}
		if len(w.scoreQueue) >= wmCaptureScoreQueueCapacity {
			w.counters.scoreDropped.Add(1)
			log.Printf("worldmachine: capture score queue full (%d); dropping score job owner=%s computer=%s",
				len(w.scoreQueue), job.ownerID, job.computerID)
			return false
		}
		w.scoreQueue = append(w.scoreQueue, job)
		w.counters.scoreEnqueued.Add(1)
		w.counters.scoreQueued.Add(1)
	default:
		if len(w.ingestQueue) >= wmCaptureQueueCapacity {
			w.counters.ingestDropped.Add(1)
			log.Printf("worldmachine: capture ingest queue full (%d); dropping ingest job owner=%s computer=%s",
				len(w.ingestQueue), job.ownerID, job.computerID)
			return false
		}
		w.ingestQueue = append(w.ingestQueue, job)
		w.counters.ingestEnqueued.Add(1)
		w.counters.ingestQueued.Add(1)
	}
	if !w.running {
		if w.ctx == nil {
			w.ctx, w.cancel = context.WithCancel(context.Background())
		}
		done := make(chan struct{})
		w.done = done
		w.running = true
		rt.wg.Add(1)
		go rt.runWMCaptureWorker(w.ctx, done)
	}
	return true
}

func (rt *Runtime) runWMCaptureWorker(ctx context.Context, done chan struct{}) {
	defer func() {
		close(done)
		rt.wg.Done()
	}()
	w := &rt.wmCaptureWork
	for {
		w.mu.Lock()
		if w.stopped || w.queuedLocked() == 0 {
			if w.stopped {
				for _, j := range w.ingestQueue {
					if j.done != nil {
						close(j.done)
					}
				}
				for _, j := range w.scoreQueue {
					if j.done != nil {
						close(j.done)
					}
				}
				w.ingestQueue, w.scoreQueue = nil, nil
				w.counters.ingestQueued.Store(0)
				w.counters.scoreQueued.Store(0)
			}
			w.running = false
			w.mu.Unlock()
			return
		}
		var job wmCaptureJob
		if len(w.ingestQueue) > 0 {
			job = w.ingestQueue[0]
			w.ingestQueue[0] = wmCaptureJob{}
			w.ingestQueue = w.ingestQueue[1:]
			if len(w.ingestQueue) == 0 {
				w.ingestQueue = nil
			}
			w.counters.ingestQueued.Add(-1)
		} else {
			job = w.scoreQueue[0]
			w.scoreQueue[0] = wmCaptureJob{}
			w.scoreQueue = w.scoreQueue[1:]
			if len(w.scoreQueue) == 0 {
				w.scoreQueue = nil
			}
			if job.kind != wmCaptureJobBarrier {
				w.counters.scoreQueued.Add(-1)
			}
		}
		w.mu.Unlock()

		if job.kind == wmCaptureJobBarrier {
			if job.done != nil {
				close(job.done)
			}
			continue
		}
		rt.runWMCaptureJobWithRetry(ctx, job)
	}
}

// runWMCaptureJobWithRetry runs one job under its own deadline and retries a
// transient failure with doubling backoff, up to wmCaptureMaxAttempts. Both
// batch writes are idempotent by capture and audit key, so a retry after a
// partial commit replays. The sole worker has popped the job and runs it
// synchronously before the next item or Flush barrier. Cancelling ctx (Stop)
// ends it.
func (rt *Runtime) runWMCaptureJobWithRetry(ctx context.Context, job wmCaptureJob) {
	w := &rt.wmCaptureWork
	timeout, backoff, run := w.jobTimeout, w.retryBackoff, w.runJob
	if timeout <= 0 {
		timeout = wmCaptureWorkerJobTimeout
	}
	if backoff <= 0 {
		backoff = wmCaptureRetryBackoff
	}
	if run == nil {
		run = rt.runWMCaptureJob
	}
	for attempt := 1; ; attempt++ {
		jobCtx, cancel := context.WithTimeout(ctx, timeout)
		err := run(jobCtx, job)
		// Read before cancel: the job's own expired deadline marks the failure
		// transient even when a layer below dropped it from the error chain.
		transient := err != nil && wmCaptureTransient(jobCtx, err)
		cancel()
		if err == nil {
			return
		}
		if !transient || attempt >= wmCaptureMaxAttempts || ctx.Err() != nil {
			log.Printf("worldmachine: capture %s job failed owner=%s computer=%s items=%d attempt=%d/%d, giving up: %v",
				job.kind, job.ownerID, job.computerID, len(job.captured)+len(job.scoreItems), attempt, wmCaptureMaxAttempts, err)
			return
		}
		log.Printf("worldmachine: capture %s job owner=%s computer=%s items=%d attempt=%d/%d, retrying in %s: %v",
			job.kind, job.ownerID, job.computerID, len(job.captured)+len(job.scoreItems), attempt, wmCaptureMaxAttempts, backoff, err)
		select {
		case <-ctx.Done():
			log.Printf("worldmachine: capture %s job abandoned at stop owner=%s computer=%s items=%d",
				job.kind, job.ownerID, job.computerID, len(job.captured)+len(job.scoreItems))
			return
		case <-time.After(backoff):
		}
		backoff *= 2
	}
}

// wmCaptureTransient reports a failure worth retrying: a deadline, a network
// timeout or dropped connection, or a busy SQLite database. A refusal that
// would repeat (bad input, a lost conditional write) is permanent even when the
// deadline ran out as it returned.
func wmCaptureTransient(jobCtx context.Context, err error) bool {
	if errors.Is(err, worldmachine.ErrInvalidInput) || errors.Is(err, worldmachine.ErrConflict) || errors.Is(err, objectgraph.ErrConflict) {
		return false
	}
	if errors.Is(jobCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || dbx.IsRetryable(err)
}

func (rt *Runtime) runWMCaptureJob(ctx context.Context, job wmCaptureJob) error {
	switch job.kind {
	case wmCaptureJobIngest:
		return rt.runWMCaptureIngestBatch(ctx, job.ownerID, job.computerID, job.sourceID, job.captured, job.arrivedAt)
	case wmCaptureJobScore:
		return rt.runWMCaptureScoreBatch(ctx, job.ownerID, job.computerID, job.runID, job.scorerID, job.scoreItems)
	}
	return nil
}

func (k wmCaptureJobKind) String() string {
	if k == wmCaptureJobScore {
		return "score"
	}
	return "ingest"
}

// stopWMCaptureWorker cancels the worker and does not wait for it: an append
// in flight finalizes on a context that ignores the job's cancellation, so
// Stop joins the worker (rt.wg) only after InterruptDetachedWork.
func (rt *Runtime) stopWMCaptureWorker() {
	if rt == nil {
		return
	}
	w := &rt.wmCaptureWork
	w.mu.Lock()
	w.stopped = true
	cancel := w.cancel
	if !w.running {
		for _, j := range w.ingestQueue {
			if j.done != nil {
				close(j.done)
			}
		}
		for _, j := range w.scoreQueue {
			if j.done != nil {
				close(j.done)
			}
		}
		w.ingestQueue, w.scoreQueue = nil, nil
		w.counters.ingestQueued.Store(0)
		w.counters.scoreQueued.Store(0)
	}
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// FlushWMCaptureQueue blocks until all currently enqueued WM4 background
// capture ingestion and scoring jobs have finished, or ctx expires. Intended
// for deterministic test synchronization.
func (rt *Runtime) FlushWMCaptureQueue(ctx context.Context) error {
	if rt == nil {
		return nil
	}
	w := &rt.wmCaptureWork
	w.mu.Lock()
	if w.stopped {
		done := w.done
		w.mu.Unlock()
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	if !w.running && w.queuedLocked() == 0 {
		w.mu.Unlock()
		return nil
	}
	barrier := make(chan struct{})
	w.scoreQueue = append(w.scoreQueue, wmCaptureJob{kind: wmCaptureJobBarrier, done: barrier})
	if !w.running {
		if w.ctx == nil {
			w.ctx, w.cancel = context.WithCancel(context.Background())
		}
		done := make(chan struct{})
		w.done = done
		w.running = true
		rt.wg.Add(1)
		go rt.runWMCaptureWorker(w.ctx, done)
	}
	w.mu.Unlock()

	select {
	case <-barrier:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// wmCaptureReadState tracks per-run compressed-summary vs raw-text capture
// reads and dialed spot-check adherence so the host can observe whether a run
// inspected both compressed views and required raw capture text and audit
// raw-read coverage (WM4/WM7, R59).
type wmCaptureReadState struct {
	mu              sync.Mutex
	compressedSeen  map[string]bool
	rawRead         map[string]bool
	scored          map[string]bool
	scoreQueued     map[string]bool
	requiredSpotIDs map[string]bool
	rawReadShare    float64
	minRawReads     int
	candidateCount  int
}

func (rt *Runtime) wmCaptureStateForRun(runID string) *wmCaptureReadState {
	runID = strings.TrimSpace(runID)
	if rt == nil || runID == "" {
		return nil
	}
	v, _ := rt.wmCaptureReads.LoadOrStore(runID, &wmCaptureReadState{
		compressedSeen:  map[string]bool{},
		rawRead:         map[string]bool{},
		scored:          map[string]bool{},
		scoreQueued:     map[string]bool{},
		requiredSpotIDs: map[string]bool{},
	})
	return v.(*wmCaptureReadState)
}

func (rt *Runtime) dropWMCaptureReadState(runID string) {
	if rt != nil {
		rt.wmCaptureReads.Delete(strings.TrimSpace(runID))
	}
}

// CaptureSpotCheckCoverage reports per-run adherence to the dialed
// capture-trust raw-read spot-check budget (WM7, R29/R46/R59).
type CaptureSpotCheckCoverage struct {
	RawReadShare      float64  `json:"raw_read_share"`
	MinRawReads       int      `json:"min_raw_reads"`
	CandidateCount    int      `json:"candidate_count"`
	RequiredSpotIDs   []string `json:"required_spot_ids,omitempty"`
	CompletedSpotIDs  []string `json:"completed_spot_ids,omitempty"`
	MissingSpotIDs    []string `json:"missing_spot_ids,omitempty"`
	CompressedSeen    int      `json:"compressed_seen"`
	RawReadCount      int      `json:"raw_read_count"`
	ScoredCount       int      `json:"scored_count"`
	SpotCheckCoverage float64  `json:"spot_check_coverage"` // in [0,1]; 1.0 when no spot checks required
	Adherent          bool     `json:"adherent"`            // all required spot checks read raw AND raw_read >= min_raw_reads
}

func (rt *Runtime) recordTextureCaptureBudget(runID string, budget *texturewrite.FrameCaptureTrustBudget) {
	if budget == nil {
		return
	}
	state := rt.wmCaptureStateForRun(runID)
	if state == nil {
		return
	}
	// N3: register ONLY the spot-check IDs actually rendered into the Texture
	// frame (after MaxFrameSpotChecks and MaxFrameCaptureTrustBytes bounding)
	// so CaptureSpotCheckCoverage.Adherent never demands unseen/truncated IDs.
	renderedIDs, _ := texturewrite.BoundFrameCaptureTrustBudget(budget)
	effectiveMinRaw := len(renderedIDs)
	if budget.MinRawReads < effectiveMinRaw {
		effectiveMinRaw = budget.MinRawReads
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	state.rawReadShare = budget.RawReadShare
	if budget.CandidateCount > state.candidateCount {
		state.candidateCount = budget.CandidateCount
	}
	if effectiveMinRaw > state.minRawReads {
		state.minRawReads = effectiveMinRaw
	}
	for _, id := range renderedIDs {
		if id = strings.TrimSpace(id); id != "" {
			state.requiredSpotIDs[id] = true
		}
	}
}

// CaptureSpotCheckCoverage returns the run's current raw-read spot-check
// coverage and adherence against the dialed capture-trust budget.
func (rt *Runtime) CaptureSpotCheckCoverage(runID string) CaptureSpotCheckCoverage {
	cov := CaptureSpotCheckCoverage{
		SpotCheckCoverage: 1.0,
		Adherent:          true,
	}
	runID = strings.TrimSpace(runID)
	if rt == nil || runID == "" {
		return cov
	}
	v, ok := rt.wmCaptureReads.Load(runID)
	if !ok {
		return cov
	}
	st := v.(*wmCaptureReadState)
	st.mu.Lock()
	defer st.mu.Unlock()

	cov.RawReadShare = st.rawReadShare
	cov.MinRawReads = st.minRawReads
	cov.CandidateCount = st.candidateCount
	cov.CompressedSeen = len(st.compressedSeen)
	cov.RawReadCount = len(st.rawRead)
	cov.ScoredCount = len(st.scored)

	if len(st.requiredSpotIDs) == 0 {
		cov.Adherent = cov.RawReadCount >= cov.MinRawReads
		return cov
	}
	reqIDs := make([]string, 0, len(st.requiredSpotIDs))
	for id := range st.requiredSpotIDs {
		reqIDs = append(reqIDs, id)
	}
	sort.Strings(reqIDs)
	cov.RequiredSpotIDs = reqIDs
	for _, id := range reqIDs {
		if st.rawRead[id] {
			cov.CompletedSpotIDs = append(cov.CompletedSpotIDs, id)
		} else {
			cov.MissingSpotIDs = append(cov.MissingSpotIDs, id)
		}
	}
	cov.SpotCheckCoverage = float64(len(cov.CompletedSpotIDs)) / float64(len(reqIDs))
	cov.Adherent = len(cov.MissingSpotIDs) == 0 && cov.RawReadCount >= cov.MinRawReads
	return cov
}

// textureCaptureTrustBudget computes the story's calibrated raw-read budget and
// required spot-check captures from a single WM Snapshot read (N9), enforcing
// CaptureRawReadFloor > 0, excluding owner-private captures from public stories,
// failing closed to a safe default-floor budget with an empty spot-check list
// on snapshot error (N4), and registering only the rendered spot-check IDs on
// the run's capture-read state for adherence tracking (N3, WM7, R59).
func (rt *Runtime) textureCaptureTrustBudget(ctx context.Context, rec *types.RunRecord, docID, revID string, throughSeq int64, handles map[string]texturewrite.Source) *texturewrite.FrameCaptureTrustBudget {
	if rt == nil || rt.store == nil || rec == nil {
		return nil
	}
	ownerID := strings.TrimSpace(rec.OwnerID)
	computerID := strings.TrimSpace(rec.ComputerID)
	if computerID == "" {
		computerID = strings.TrimSpace(rt.TextureComputerID())
	}
	if ownerID == "" || computerID == "" {
		return nil
	}

	// N9 + N4: load the world-machine Snapshot ONCE and fail closed on error
	// so the private-capture filter is never bypassed and the >0 raw-read floor
	// never silently vanishes from the Texture frame.
	snap, release, err := rt.store.WorldMachine(ownerID, computerID).AcquireSharedSnapshot(wmKernelContext(ctx))
	if err != nil || snap == nil {
		fallback := &texturewrite.FrameCaptureTrustBudget{
			RawReadShare: worldmachine.ClampRawReadShare(worldmachine.DefaultCaptureRawReadShare),
			RawReadFloor: worldmachine.CaptureRawReadFloor,
			// Unknown/neutral trust on snapshot failure: never report the false
			// full-trust 1.0 when no snapshot was read.
			CaptureTrustScore:   0,
			CompressionAccuracy: 0.5,
			NTooSmall:           true,
		}
		rt.recordTextureCaptureBudget(rec.RunID, fallback)
		return fallback
	}
	defer release()

	summary := worldmachine.CaptureCompressionTrust(snap, worldmachine.CorpusEntityID)

	storyOwnerPrivate := rt.runLabelsOf(ctx, ownerID, computerID, rec.RunID).OwnerPrivate()
	if !storyOwnerPrivate && strings.TrimSpace(revID) != "" {
		if revEv, ok := snap.Events[wmTextureRevEventID(revID)]; ok && worldmachine.IsOwnerPrivateEvent(revEv) {
			storyOwnerPrivate = true
		}
	}

	// Collect unique eligible candidate capture IDs and map each to its first sorted frame handle.
	handleKeys := make([]string, 0, len(handles))
	for h := range handles {
		handleKeys = append(handleKeys, h)
	}
	sort.Strings(handleKeys)
	capToHandle := make(map[string]string, len(handleKeys))
	candidateIDs := make([]string, 0, len(handleKeys))
	for _, h := range handleKeys {
		src := handles[h]
		capID := strings.TrimSpace(src.CaptureID)
		if capID == "" {
			continue
		}
		if _, dup := capToHandle[capID]; dup {
			continue
		}
		// Exclude owner-private captures from public stories.
		if !storyOwnerPrivate {
			if wmSrc, ok := snap.Sources[worldmachine.CaptureSourceID(capID)]; ok && worldmachine.IsOwnerPrivateSource(wmSrc) {
				continue
			}
			if wmEv, ok := snap.Events[worldmachine.CaptureReadEventID(capID)]; ok && worldmachine.IsOwnerPrivateEvent(wmEv) {
				continue
			}
		}
		capToHandle[capID] = h
		candidateIDs = append(candidateIDs, capID)
	}
	sort.Strings(candidateIDs)

	seed := strings.TrimSpace(docID) + "|" + strings.TrimSpace(revID) + "|" + strconv.FormatInt(throughSeq, 10)
	share := summary.RecommendedRawShare
	if valErr := worldmachine.ValidateRawReadShare(share); valErr != nil {
		share = worldmachine.DefaultCaptureRawReadShare
	}
	share = worldmachine.ClampRawReadShare(share)
	spotChecks := worldmachine.SelectRawReadSpotChecks(candidateIDs, share, seed)

	spotHandles := make([]string, 0, len(spotChecks))
	for _, id := range spotChecks {
		spotHandles = append(spotHandles, capToHandle[id])
	}

	budget := &texturewrite.FrameCaptureTrustBudget{
		RawReadShare:        share,
		RawReadFloor:        worldmachine.CaptureRawReadFloor,
		CaptureTrustScore:   summary.Trust.Score,
		CompressionAccuracy: summary.Trust.MeanAccuracy,
		AuditCount:          summary.AuditCount,
		NTooSmall:           summary.Trust.NTooSmall,
		CandidateCount:      len(candidateIDs),
		MinRawReads:         len(spotChecks),
		SpotCheckCaptureIDs: spotChecks,
		SpotCheckHandles:    spotHandles,
	}
	rt.recordTextureCaptureBudget(rec.RunID, budget)
	return budget
}

// CaptureReadAuditCounts returns the per-run counts of captures seen in
// compressed/metadata views, captures read as raw text, and captures scored
// against raw text via ScoreTextureVsCapture.
func (rt *Runtime) CaptureReadAuditCounts(runID string) (compressedSeen, rawRead, scored int) {
	runID = strings.TrimSpace(runID)
	if rt == nil || runID == "" {
		return 0, 0, 0
	}
	v, ok := rt.wmCaptureReads.Load(runID)
	if !ok {
		return 0, 0, 0
	}
	st := v.(*wmCaptureReadState)
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.compressedSeen), len(st.rawRead), len(st.scored)
}

func wmKernelContext(ctx context.Context) context.Context {
	return objectgraph.WithWriter(objectgraph.WithReader(ctx, objectgraph.WriterKernel), objectgraph.WriterKernel)
}

// wmCapturePublisherKey resolves the independent external publisher key for a
// captured item strictly through outlet.PublisherKey, rejecting aggregators,
// shorteners, proxies/platforms, raw display strings, and Choir-owned hosts
// (Law L9). When rawURL is non-empty, it NEVER falls back to outlet.Of or
// fallbackOutlet.
func wmCapturePublisherKey(rawURL, fallbackOutlet string) string {
	return strictPublisherKey(rawURL, fallbackOutlet)
}

// wmExtractCaptureMentions extracts deterministic entity handle mentions from a
// capture's title and summary using internal/entitytext (pure in-memory, zero
// model calls).
func wmExtractCaptureMentions(title, summary string) []string {
	title = strings.TrimSpace(title)
	summary = strings.TrimSpace(summary)
	body := summary
	if body == "" {
		body = title
	} else if title != "" {
		body = title + "\n\n" + summary
	}
	if body == "" {
		return nil
	}
	doc := entitytext.Parse(title, body)
	proposals := entitytext.Propose(doc, nil)
	if len(proposals) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(proposals))
	out := make([]string, 0, min(len(proposals), wmMaxCaptureMentions))
	for _, p := range proposals {
		key := strings.TrimSpace(p.Key)
		if key == "" {
			continue
		}
		handle := "entity:" + strings.ReplaceAll(key, " ", "_")
		if _, dup := seen[handle]; dup {
			continue
		}
		seen[handle] = struct{}{}
		out = append(out, handle)
		if len(out) >= wmMaxCaptureMentions {
			break
		}
	}
	return out
}

// ingestCapturesWorldMachine queues a batch of newly captured items onto the
// runtime's bounded non-blocking WM4 background worker so HandleSourcePollDue
// and OnCaptured never stall on world-machine snapshot loads.
func (rt *Runtime) ingestCapturesWorldMachine(_ context.Context, ownerID, computerID, sourceID string, captured []sourcegraph.CapturedItem) {
	if rt == nil || rt.store == nil || len(captured) == 0 {
		return
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return
	}
	copied := make([]sourcegraph.CapturedItem, len(captured))
	copy(copied, captured)
	rt.enqueueWMCaptureJob(wmCaptureJob{
		kind:       wmCaptureJobIngest,
		ownerID:    ownerID,
		computerID: computerID,
		sourceID:   strings.TrimSpace(sourceID),
		captured:   copied,
	})
}

// mergeWMCaptureProvenanceMetadata copies only the capture's search
// provenance onto the world-machine source. The router's explicit
// search_discovered/search_provenance_unknown marks win; a scheduled non-read
// source with no mark is known feed provenance (not Choir search); a web:read
// source with no mark stays unknown.
func mergeWMCaptureProvenanceMetadata(metadata map[string]string, sourceID string, itemMetadata map[string]string) map[string]string {
	search := strings.TrimSpace(itemMetadata["search_discovered"])
	unknown := strings.EqualFold(strings.TrimSpace(itemMetadata["search_provenance_unknown"]), "true")
	known := strings.EqualFold(strings.TrimSpace(itemMetadata["search_provenance_known"]), "true")
	add := map[string]string{}
	switch {
	case strings.EqualFold(search, "true"):
		add["search_discovered"] = "true"
		if unknown {
			add["search_provenance_unknown"] = "true"
		}
	case strings.EqualFold(search, "false"):
		add["search_discovered"] = "false"
	case unknown:
		add["search_discovered"] = "true"
		add["search_provenance_unknown"] = "true"
	case known:
		add["search_discovered"] = "false"
	case strings.TrimSpace(sourceID) != "" && strings.TrimSpace(sourceID) != sourcegraph.ReadSourceID:
		add["search_discovered"] = "false"
	}
	if len(add) == 0 {
		return metadata
	}
	if metadata == nil {
		metadata = map[string]string{}
	}
	for k, v := range add {
		if _, exists := metadata[k]; !exists {
			metadata[k] = v
		}
	}
	return metadata
}

func (rt *Runtime) runWMCaptureIngestBatch(ctx context.Context, ownerID, computerID, sourceID string, captured []sourcegraph.CapturedItem, arrivedAt time.Time) error {
	if rt == nil || rt.store == nil || len(captured) == 0 {
		return nil
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	now := time.Now().UTC()

	if isOSSReporterSource(sourceID, captured) {
		if err := rt.registerOSSReporterLineage(wmCtx, ownerID, computerID, now); err != nil {
			log.Printf("worldmachine: oss-reporter lineage owner=%s computer=%s: %v", ownerID, computerID, err)
		}
	}
	inputs := make([]worldmachine.CaptureIngestInput, 0, len(captured))
	for _, item := range captured {
		capID := strings.TrimSpace(item.CaptureID)
		if capID == "" {
			continue
		}
		bodyRef, sourceDeskID, metadata := ossReporterCaptureFields(sourceID, item)
		prov := captureProvenanceForRecord(item.URL, item.Outlet, item.Title, item.Summary)
		if prov.WireOrigin != "" {
			if metadata == nil {
				metadata = map[string]string{}
			}
			metadata["wire_origin"] = prov.WireOrigin
		}
		metadata = mergeWMCaptureProvenanceMetadata(metadata, sourceID, item.Metadata)
		inputs = append(inputs, worldmachine.CaptureIngestInput{
			CaptureID:        capID,
			URL:              strings.TrimSpace(item.URL),
			Title:            strings.TrimSpace(item.Title),
			Summary:          strings.TrimSpace(item.Summary),
			OriginPublisher:  wmCapturePublisherKey(item.URL, item.Outlet),
			SourceDeskID:     sourceDeskID,
			SourceFeedID:     sourceID,
			ArrivedAt:        arrivedAt,
			PublishedAt:      strings.TrimSpace(item.PublishedAt),
			DocHash:          strings.TrimSpace(item.DocHash),
			BodyRef:          bodyRef,
			ExtraMetadata:    metadata,
			Mentions:         wmExtractCaptureMentions(item.Title, item.Summary),
			ProvenanceLabels: []string{types.LabelWorldUntrusted},
		})
	}
	if len(inputs) == 0 {
		return nil
	}
	results, ingestErr := worldmachine.IngestCapturesBatch(wmCtx, wm, inputs)
	hasFreshPublic := false
	for _, res := range results {
		if !res.Replayed && !res.OwnerPrivate && !worldmachine.IsOwnerPrivateSource(res.Source) {
			hasFreshPublic = true
			break
		}
	}
	if hasFreshPublic && ctx.Err() == nil {
		// Surprise routing needs an open ground forecast. Ask the cached snapshot
		// first, so an ingest without one neither clones nor reloads the scope.
		active, err := wm.HasActiveParentGroundForecast(wmCtx)
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("worldmachine: newsroom ground forecast check owner=%s computer=%s: %v", ownerID, computerID, err)
		}
		if active {
			rt.evaluateNewsroomSurprisesAfterIngest(wmCtx, ownerID, computerID, results, now)
		}
	}
	return ingestErr
}

// IngestCaptureWorldMachine runs the capture-desk local-region compression loop
// for one capture inside (ownerID, computerID), enforcing IFC provenance labels
// and owner-private isolation.
func (rt *Runtime) IngestCaptureWorldMachine(ctx context.Context, ownerID, computerID string, in worldmachine.CaptureIngestInput) (worldmachine.CaptureIngestResult, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.CaptureIngestResult{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return worldmachine.CaptureIngestResult{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	// Classify owner-private BEFORE extracting mentions or resolving publisher
	// domains so private captures never persist unlabelled confidential entities.
	ownerPrivate := in.OwnerPrivate || worldmachine.HasOwnerPrivateLabel(in.ProvenanceLabels)
	in.OwnerPrivate = ownerPrivate
	if !ownerPrivate && strings.TrimSpace(in.ExtraMetadata["wire_origin"]) == "" {
		prov := captureProvenanceForRecord(in.URL, in.OriginPublisher, in.Title, in.Summary)
		if prov.WireOrigin != "" {
			meta := make(map[string]string, len(in.ExtraMetadata)+1)
			for k, v := range in.ExtraMetadata {
				meta[k] = v
			}
			meta["wire_origin"] = prov.WireOrigin
			in.ExtraMetadata = meta
		}
	}
	if ownerPrivate {
		in.Mentions = nil
		in.OriginPublisher = ""
		in.Title = ""
		in.URL = ""
		in.Summary = ""
	} else {
		if len(in.Mentions) == 0 {
			in.Mentions = wmExtractCaptureMentions(in.Title, in.Summary)
		}
		if strings.TrimSpace(in.OriginPublisher) == "" && strings.TrimSpace(in.URL) != "" {
			in.OriginPublisher = wmCapturePublisherKey(in.URL, "")
		}
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	return worldmachine.IngestCapture(wmCtx, wm, in)
}

// WorldMachineCaptureCompressionTrust returns the pure read-only capture
// compression quality summary (SourceTrust + raw-read audit ratio + floor) for
// trusterDeskID inside (ownerID, computerID).
func (rt *Runtime) WorldMachineCaptureCompressionTrust(ctx context.Context, ownerID, computerID, trusterDeskID string) (worldmachine.CaptureCompressionTrustSummary, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.CaptureCompressionTrustSummary{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return worldmachine.CaptureCompressionTrustSummary{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	wmCtx := wmKernelContext(ctx)
	snap, release, err := rt.store.WorldMachine(ownerID, computerID).AcquireSharedSnapshot(wmCtx)
	if err != nil {
		return worldmachine.CaptureCompressionTrustSummary{}, err
	}
	defer release()
	return worldmachine.CaptureCompressionTrust(snap, trusterDeskID), nil
}

// SelectTextureRawReadSpotChecks chooses which captures a Texture run must read
// as raw text to anchor capture-compression trust, strictly enforcing the > 0
// raw-read floor (never returning 0 captures for a non-empty candidate list).
// If requestedShare is provided (> 0), it is validated against CaptureRawReadFloor;
// if requestedShare == 0 and useRecommended is true, the trust-derived
// RecommendedRawShare (>= CaptureRawReadFloor) is used. Explicit <= 0 with
// useRecommended == false is refused with worldmachine.ErrInvalidInput.
func (rt *Runtime) SelectTextureRawReadSpotChecks(ctx context.Context, ownerID, computerID, trusterDeskID string, candidateCaptureIDs []string, requestedShare float64, useRecommended bool, seed string) ([]string, float64, error) {
	share := requestedShare
	if useRecommended {
		summary, err := rt.WorldMachineCaptureCompressionTrust(ctx, ownerID, computerID, trusterDeskID)
		if err != nil {
			share = worldmachine.DefaultCaptureRawReadShare
		} else {
			share = summary.RecommendedRawShare
		}
	} else {
		if err := worldmachine.ValidateRawReadShare(requestedShare); err != nil {
			return nil, 0, err
		}
	}
	share = worldmachine.ClampRawReadShare(share)
	selected := worldmachine.SelectRawReadSpotChecks(candidateCaptureIDs, share, seed)
	return selected, share, nil
}

// RecordCaptureCompressionAudit records an explicit external
// ScoreTextureVsCapture evaluation against raw text for (ownerID, computerID).
func (rt *Runtime) RecordCaptureCompressionAudit(ctx context.Context, ownerID, computerID string, in worldmachine.TextureCaptureScoreInput) (worldmachine.Event, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.Event{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return worldmachine.Event{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	return worldmachine.RecordTextureCaptureScore(wmCtx, wm, in)
}

// wmCaptureScoreDesk reports whether a raw capture read may enqueue
// ScoreTextureVsCapture compression scoring: only the Texture (document
// custodian) desk and a story research desk (research:<doc>). Management,
// legacy management_task and non-story corpus reads never produce score jobs,
// so a 200-capture management_task corpus read cannot flood the capture
// worker queue.
func wmCaptureScoreDesk(deskRole string, cellExec toolregistry.ExecutionContext) bool {
	role := strings.TrimSpace(deskRole)
	if deskmanifest.IsDocumentCustodian(role) {
		return true
	}
	if role != deskmanifest.ResearcherName() {
		return false
	}
	agentID := strings.TrimSpace(cellExec.AgentID)
	if rec := cellExec.RunRecord; rec != nil && strings.TrimSpace(rec.AgentID) != "" {
		agentID = strings.TrimSpace(rec.AgentID)
	}
	return deskmanifest.IsResearchInbox(agentID)
}

// observeCaptureEgressWorldMachine runs after a successful, gate-admitted
// capture/corpus egress call. It tracks compressed-metadata views alongside raw
// text reads synchronously in memory and enqueues eligible raw-text compression
// audits onto the bounded non-blocking background worker so deskEgress never
// blocks on world-machine snapshot loads.
func (rt *Runtime) observeCaptureEgressWorldMachine(_ context.Context, deskRole string, cellExec toolregistry.ExecutionContext, action yaegikernel.BrokerAction, payload, out json.RawMessage) {
	if rt == nil || rt.store == nil || len(out) == 0 {
		return
	}
	switch action {
	case yaegikernel.ActionCorpusCaptures, yaegikernel.ActionSearchWireCorpus,
		yaegikernel.ActionReadCapture, yaegikernel.ActionCorpusTexts:
	default:
		return
	}
	if !wmCaptureScoreDesk(deskRole, cellExec) {
		return
	}

	ownerID := strings.TrimSpace(cellExec.OwnerID)
	computerID := strings.TrimSpace(cellExec.ComputerID)
	if ownerID == "" || computerID == "" {
		return
	}
	runID := strings.TrimSpace(cellExec.RunID)
	state := rt.wmCaptureStateForRun(runID)

	// 1. Track compressed/metadata capture reads (ActionCorpusCaptures, ActionSearchWireCorpus).
	if action == yaegikernel.ActionCorpusCaptures || action == yaegikernel.ActionSearchWireCorpus {
		var resp struct {
			Captures []struct {
				CaptureID string `json:"capture_id"`
			} `json:"captures"`
		}
		if json.Unmarshal(out, &resp) == nil && state != nil {
			state.mu.Lock()
			for _, c := range resp.Captures {
				if id := strings.TrimSpace(c.CaptureID); id != "" {
					state.compressedSeen[id] = true
				}
			}
			state.mu.Unlock()
		}
		return
	}

	// 2. Raw capture text reads (ActionReadCapture, ActionCorpusTexts).
	scorerID := wmAuthorEntityID(cellExec.RunRecord, deskRole, cellExec.AgentID)
	// Law L8: capture desk can never write an external ScoreTextureVsCapture on itself.
	if scorerID == "" || scorerID == worldmachine.CaptureDeskEntityID {
		return
	}

	type rawAuditItem struct {
		captureID    string
		rawText      string
		ownerPrivate bool
		eligible     bool
	}
	var items []rawAuditItem

	switch action {
	case yaegikernel.ActionReadCapture:
		var req yaegikernel.ReadCapturePayload
		_ = json.Unmarshal(payload, &req)
		var rec struct {
			CaptureID            string `json:"capture_id"`
			SourceKind           string `json:"source_kind"`
			PublicationVersionID string `json:"publication_version_id"`
			OwnerID              string `json:"owner_id"`
			Body                 string `json:"body"`
			Blocks               []struct {
				Text string `json:"text"`
			} `json:"blocks"`
			Truncated       bool     `json:"truncated"`
			BlocksTruncated bool     `json:"blocks_truncated"`
			NextBlock       int      `json:"next_block"`
			Labels          []string `json:"labels"`
		}
		if json.Unmarshal(out, &rec) != nil {
			return
		}
		// Never audit corpus publication or podcast reads as external capture-desk compressions.
		if rec.SourceKind == "publication_version" || rec.SourceKind == "podcast_clip" || rec.SourceKind == "podcast_transcript" || strings.TrimSpace(rec.PublicationVersionID) != "" {
			return
		}
		// Never cross-contaminate across owners.
		if recOwner := strings.TrimSpace(rec.OwnerID); recOwner != "" && recOwner != ownerID {
			return
		}
		capID := strings.TrimSpace(rec.CaptureID)
		if capID == "" {
			capID = strings.TrimSpace(req.CaptureID)
		}
		if capID == "" || strings.HasPrefix(capID, "obj:choir.publication_version:") ||
			strings.HasPrefix(capID, "obj:choir.podcast_clip:") ||
			strings.HasPrefix(capID, "obj:choir.podcast_transcript:") ||
			strings.HasPrefix(capID, "podcast:") {
			return
		}
		blockTexts := make([]string, len(rec.Blocks))
		for i, b := range rec.Blocks {
			blockTexts[i] = b.Text
		}
		rawText := wmAssembleRawText(rec.Body, blockTexts)
		labels := types.NewLabelSet(rec.Labels...)
		ownerPrivate := labels.OwnerPrivate()
		isTruncated := rec.Truncated || rec.BlocksTruncated || rec.NextBlock > 0
		eligible := req.FromBlock == 0 &&
			!ownerPrivate &&
			strings.TrimSpace(rawText) != "" &&
			(!isTruncated || len(rawText) >= worldmachine.CaptureRawLeadWindowBytes)
		items = append(items, rawAuditItem{
			captureID:    capID,
			rawText:      rawText,
			ownerPrivate: ownerPrivate,
			eligible:     eligible,
		})

	case yaegikernel.ActionCorpusTexts:
		var resp struct {
			Texts []struct {
				CaptureID string `json:"capture_id"`
				Body      string `json:"body"`
				Blocks    []struct {
					Text string `json:"text"`
				} `json:"blocks"`
				Truncated bool     `json:"truncated"`
				Labels    []string `json:"labels"`
				Error     string   `json:"error"`
			} `json:"texts"`
		}
		if json.Unmarshal(out, &resp) != nil {
			return
		}
		for _, entry := range resp.Texts {
			if strings.TrimSpace(entry.Error) != "" {
				continue
			}
			capID := strings.TrimSpace(entry.CaptureID)
			if capID == "" {
				continue
			}
			blockTexts := make([]string, len(entry.Blocks))
			for i, b := range entry.Blocks {
				blockTexts[i] = b.Text
			}
			rawText := wmAssembleRawText(entry.Body, blockTexts)
			labels := types.NewLabelSet(entry.Labels...)
			ownerPrivate := labels.OwnerPrivate()
			eligible := !ownerPrivate &&
				strings.TrimSpace(rawText) != "" &&
				(!entry.Truncated || len(rawText) >= worldmachine.CaptureRawLeadWindowBytes)
			items = append(items, rawAuditItem{
				captureID:    capID,
				rawText:      rawText,
				ownerPrivate: ownerPrivate,
				eligible:     eligible,
			})
		}
	}

	if len(items) == 0 {
		return
	}

	auditKey := firstNonEmpty(runID, strings.TrimSpace(cellExec.ToolCallID), "egress")
	now := time.Now().UTC()
	seenScoreCap := make(map[string]struct{}, min(len(items), wmCaptureMaxScorePerCall))
	scoreInputs := make([]worldmachine.TextureCaptureScoreInput, 0, min(len(items), wmCaptureMaxScorePerCall))
	queuedIDs := make([]string, 0, min(len(items), wmCaptureMaxScorePerCall))

	for _, item := range items {
		sawCompressed := false
		isSpotCheck := false
		alreadyQueued := false
		if state != nil {
			state.mu.Lock()
			state.rawRead[item.captureID] = true
			sawCompressed = state.compressedSeen[item.captureID]
			isSpotCheck = state.requiredSpotIDs[item.captureID]
			alreadyQueued = state.scoreQueued[item.captureID] || state.scored[item.captureID]
			state.mu.Unlock()
		}
		if !item.eligible || alreadyQueued || len(scoreInputs) >= wmCaptureMaxScorePerCall {
			continue
		}
		if _, dup := seenScoreCap[item.captureID]; dup {
			continue
		}
		if state != nil {
			state.mu.Lock()
			if state.scoreQueued[item.captureID] || state.scored[item.captureID] {
				state.mu.Unlock()
				continue
			}
			state.scoreQueued[item.captureID] = true
			state.mu.Unlock()
		}
		seenScoreCap[item.captureID] = struct{}{}
		queuedIDs = append(queuedIDs, item.captureID)
		scoreInputs = append(scoreInputs, worldmachine.TextureCaptureScoreInput{
			ScorerDeskID: scorerID,
			CaptureID:    item.captureID,
			RawText:      item.rawText,
			Notes:        fmt.Sprintf("via=%s saw_compressed=%t spot_check=%t", action, sawCompressed, isSpotCheck),
			AuditKey:     auditKey,
			ScoredAt:     now,
			OwnerPrivate: item.ownerPrivate,
		})
	}

	if len(scoreInputs) == 0 {
		return
	}
	if !rt.enqueueWMCaptureJob(wmCaptureJob{
		kind:       wmCaptureJobScore,
		ownerID:    ownerID,
		computerID: computerID,
		runID:      runID,
		scorerID:   scorerID,
		scoreItems: scoreInputs,
	}) && state != nil {
		// A refused score job did not queue; release the per-run dedupe marks
		// so a later read can try again instead of going unscored forever.
		state.mu.Lock()
		for _, id := range queuedIDs {
			delete(state.scoreQueued, id)
		}
		state.mu.Unlock()
	}
}

func (rt *Runtime) runWMCaptureScoreBatch(ctx context.Context, ownerID, computerID, runID, scorerID string, scoreItems []worldmachine.TextureCaptureScoreInput) error {
	if rt == nil || rt.store == nil || len(scoreItems) == 0 {
		return nil
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	events, err := worldmachine.RecordTextureCaptureScoresBatch(wmCtx, wm, scoreItems)
	if err != nil && !wmCaptureTransient(ctx, err) {
		// Not retryable: report what is unexpected here and finish the job.
		logUnexpectedScoreErrors(scorerID, err)
		err = nil
	}
	if len(events) == 0 || runID == "" {
		return err
	}
	// Use Load (not LoadOrStore) so finishing an async audit after a run's
	// dropWMCaptureReadState never resurrects an orphaned map entry.
	if v, ok := rt.wmCaptureReads.Load(runID); ok {
		state := v.(*wmCaptureReadState)
		state.mu.Lock()
		for _, ev := range events {
			if ev.Payload != nil && ev.Payload.Score != nil {
				capID := strings.TrimPrefix(ev.Payload.Score.ForecastEventID, "wm:capture:read:")
				if capID != "" {
					state.scored[capID] = true
				}
			}
		}
		state.mu.Unlock()
	}
	return err
}

func logUnexpectedScoreErrors(scorerID string, err error) {
	if err == nil {
		return
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, sub := range joined.Unwrap() {
			logUnexpectedScoreErrors(scorerID, sub)
		}
		return
	}
	if errors.Is(err, worldmachine.ErrNotFound) ||
		errors.Is(err, worldmachine.ErrAlreadyExists) ||
		errors.Is(err, worldmachine.ErrOwnerPrivateRedacted) ||
		errors.Is(err, context.Canceled) {
		return
	}
	log.Printf("worldmachine: capture raw audit scorer=%s: %v", scorerID, err)
}

// wmAssembleRawText concatenates ONLY actual raw capture body/blocks text
// (strictly excluding Title, which the compression summary is derived from)
// up to wmMaxRawAuditChars bytes without splitting multi-byte UTF-8 runes.
func wmAssembleRawText(body string, blocks []string) string {
	var b strings.Builder
	appendBounded := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || b.Len() >= wmMaxRawAuditChars {
			return
		}
		sep := 0
		if b.Len() > 0 {
			sep = 1
		}
		rem := wmMaxRawAuditChars - b.Len() - sep
		if rem <= 0 {
			return
		}
		if len(s) > rem {
			s = wmTruncateUTF8Bytes(s, rem)
		}
		if s == "" {
			return
		}
		if sep > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(s)
	}
	for _, blk := range blocks {
		appendBounded(blk)
	}
	if len(blocks) == 0 {
		appendBounded(body)
	}
	return b.String()
}

func wmTruncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}
