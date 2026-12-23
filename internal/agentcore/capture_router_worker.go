package agentcore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Decoupled corroboration search worker (Converged 1a Slice #2).
//
// The Capture Router never runs the 7-20s host corroboration search while
// holding the per-owner routerGuard. Under the guard it checks eligibility, reserves
// one of corroborationSearchWorkers fixed worker slots, records the durable
// pre-dispatch CorroborationAttempt claim, marks the (owner, computer, attemptID)
// in-flight, and starts the search on the worker; then releases the guard so
// other events (including 2-outlet ready stories) keep routing at full speed.
//
// A slot is always acquired before the durable claim is written. When every
// worker slot is busy the router skips the event on this pass without claiming
// it and queues it for the next pass; a finishing worker wakes routing as its
// slot frees, so no claimed job sits queued behind workers and burns its
// deadline, and Stop never abandons a claimed-but-unstarted job.
//
// A worker re-runs the same fail-closed visibility/owner-private gate,
// performs the bounded search with a deadline that starts when the worker
// actually begins, and is tied only to the worker pool/runtime lifetime
// context (never a scheduling pass context). It then acquires the guard FIRST,
// takes a fresh bounded write context from that pool context to record the
// receipt, revalidate the event generation/state, ingest any found captures,
// and record the outcome, releases the guard, and triggers event routing under
// a fresh runtime-scoped context.
//
// No boot-time resumer is added: a crash leaves only the durable claim, and
// the normal routing/recovery paths never re-dispatch it (Law L6).

const (
	captureRouteWaitSearch = "wait_search"

	// corroborationSearchWorkers bounds worker parallelism, not a call quota:
	// every search gets a slot before its claim and runs; the semaphore is the
	// worker count.
	corroborationSearchWorkers = 4
)

var (
	// corroborationCompletionWriteTimeout bounds the receipt/captures/outcome
	// write a worker performs after acquiring routerGuard. A test may shorten
	// it to prove a live flush holding the guard cannot spend the write budget.
	corroborationCompletionWriteTimeout = 10 * time.Second

	// errCorroborationSearchDeferred means all worker slots were busy; no
	// claim was written and the event is retried by a later routing pass.
	errCorroborationSearchDeferred = errors.New("corroboration search workers busy; deferred")
)

type corroborationSearchJob struct {
	ownerID, computerID string
	eventID             string
	attemptID           string
	lineage             string
	searchLineageID     string
	query               string
	decisionID          string
	claim               CorroborationAttempt
	view                eventShadowView
	decision            captureRouteDecision
}

type routerSearchPool struct {
	mu         sync.Mutex
	stopped    bool
	ctx        context.Context
	cancel     context.CancelFunc
	slots      chan struct{}
	active     int
	idle       chan struct{}
	idleClosed bool
}

func cloneEventShadowView(view eventShadowView) eventShadowView {
	out := view
	out.Origins = make(map[string]bool, len(view.Origins))
	for k, v := range view.Origins {
		out.Origins[k] = v
	}
	out.Publishers = make(map[string]bool, len(view.Publishers))
	for k, v := range view.Publishers {
		out.Publishers[k] = v
	}
	out.Members = append([]store.EventMembership(nil), view.Members...)
	out.SearchLineages = append([]string(nil), view.SearchLineages...)
	return out
}

func cloneCaptureRouteDecision(d captureRouteDecision) captureRouteDecision {
	out := d
	out.Origins = make(map[string]bool, len(d.Origins))
	for k, v := range d.Origins {
		out.Origins[k] = v
	}
	out.Members = append([]store.EventMembership(nil), d.Members...)
	out.DeltaCaptureIDs = append([]string(nil), d.DeltaCaptureIDs...)
	return out
}

func corroborationSearchMapKey(ownerID, computerID, attemptID string) string {
	return strings.TrimSpace(ownerID) + "\x00" + strings.TrimSpace(computerID) + "\x00" + strings.TrimSpace(attemptID)
}

func (rt *Runtime) registerCorroborationSearch(job *corroborationSearchJob) bool {
	if rt == nil || job == nil {
		return false
	}
	rt.routerSearchMu.Lock()
	defer rt.routerSearchMu.Unlock()
	if rt.routerSearches == nil {
		rt.routerSearches = map[string]*corroborationSearchJob{}
	}
	key := corroborationSearchMapKey(job.ownerID, job.computerID, job.attemptID)
	if _, exists := rt.routerSearches[key]; exists {
		return false
	}
	rt.routerSearches[key] = job
	return true
}

func (rt *Runtime) unregisterCorroborationSearch(job *corroborationSearchJob) {
	if rt == nil || job == nil {
		return
	}
	rt.routerSearchMu.Lock()
	defer rt.routerSearchMu.Unlock()
	key := corroborationSearchMapKey(job.ownerID, job.computerID, job.attemptID)
	if rt.routerSearches[key] == job {
		delete(rt.routerSearches, key)
	}
}

func (rt *Runtime) corroborationSearchActive(ownerID, computerID, attemptID string) bool {
	if rt == nil {
		return false
	}
	rt.routerSearchMu.Lock()
	defer rt.routerSearchMu.Unlock()
	_, ok := rt.routerSearches[corroborationSearchMapKey(ownerID, computerID, attemptID)]
	return ok
}

// tryAcquireCorroborationSearchSlot reserves one of the bounded worker slots
// without blocking. It is called before the durable claim is written, so a job
// is never claimed unless a worker can start it immediately. The returned
// context is the worker pool/runtime lifetime context, never a scheduling
// pass context. On success the caller owns the slot and one rt.wg entry; it
// must either hand both to runCorroborationSearchWorker or release them with
// releaseCorroborationSearchSlot and rt.wg.Done.
func (rt *Runtime) tryAcquireCorroborationSearchSlot() (context.Context, bool) {
	if rt == nil {
		return nil, false
	}
	p := &rt.routerSearchPool
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return nil, false
	}
	if p.ctx == nil {
		p.ctx, p.cancel = context.WithCancel(context.Background())
	}
	if p.slots == nil {
		p.slots = make(chan struct{}, corroborationSearchWorkers)
	}
	select {
	case p.slots <- struct{}{}:
	default:
		return nil, false
	}
	if p.active <= 0 {
		p.idle = make(chan struct{})
		p.idleClosed = false
		p.active = 0
	}
	p.active++
	rt.wg.Add(1)
	return p.ctx, true
}

func (rt *Runtime) releaseCorroborationSearchSlot() {
	if rt == nil {
		return
	}
	p := &rt.routerSearchPool
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.slots != nil {
		select {
		case <-p.slots:
		default:
		}
	}
	p.active--
	if p.active <= 0 {
		p.active = 0
		if p.idle != nil && !p.idleClosed {
			close(p.idle)
			p.idleClosed = true
		}
	}
}

// stopCorroborationSearchWorkers refuses new slots and cancels the pool
// lifetime context. Every claimed job already owns a slot and a running worker
// (none is queued), so each one observes the cancellation and writes its
// completion receipt instead of being abandoned.
func (rt *Runtime) stopCorroborationSearchWorkers() {
	if rt == nil {
		return
	}
	p := &rt.routerSearchPool
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return
	}
	p.stopped = true
	cancel := p.cancel
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// watchCorroborationRuntimeContext cancels in-flight corroboration workers
// when the runtime's Start context is cancelled, in addition to Stop.
func (rt *Runtime) watchCorroborationRuntimeContext(ctx context.Context) {
	if rt == nil || ctx == nil || ctx.Done() == nil {
		return
	}
	stop := rt.backgroundStop()
	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		select {
		case <-ctx.Done():
			rt.stopCorroborationSearchWorkers()
		case <-stop:
		}
	}()
}

// waitCorroborationSearches waits until active corroboration searches finish
// (or ctx expires). Used by tests and shutdown checks.
func (rt *Runtime) waitCorroborationSearches(ctx context.Context) error {
	if rt == nil {
		return nil
	}
	p := &rt.routerSearchPool
	for {
		p.mu.Lock()
		if p.active <= 0 {
			p.mu.Unlock()
			return nil
		}
		if p.idle == nil || p.idleClosed {
			p.idle = make(chan struct{})
			p.idleClosed = false
		}
		idle := p.idle
		p.mu.Unlock()
		select {
		case <-idle:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// FlushCorroborationSearches waits for all in-flight corroboration searches
// and their completions, bounded by ctx. Useful as a deterministic test hook
// and a diagnostic surface; never called on the capture routing hot path.
func (rt *Runtime) FlushCorroborationSearches(ctx context.Context) error {
	return rt.waitCorroborationSearches(ctx)
}

func (rt *Runtime) corroborationSearchQuery(ctx context.Context, view eventShadowView, metaCache map[string]routerCaptureMeta) string {
	if rt.routerOpeningVerifiedPublic(ctx, view, metaCache) {
		if q := strings.TrimSpace(view.Headline); q != "" {
			return q
		}
	}
	for _, m := range view.Members {
		if m.Tentative {
			continue
		}
		if meta := rt.readRouterCaptureMeta(ctx, m.CaptureID, metaCache); meta.Verified && meta.Public {
			if title := strings.TrimSpace(meta.Title); title != "" {
				return title
			}
		}
	}
	return ""
}

// scheduleCorroborationSearchLocked performs the eligibility/claim/register
// phase under routerGuard and hands the network work to a worker slot. A slot
// is acquired BEFORE the durable claim: if all workers are busy the event is
// not claimed and gets errCorroborationSearchDeferred so the caller retries it
// when a worker finishes. scheduled is true when a job started;
// terminalOutcome is set when the claim already exists and a terminal
// "already_attempted" outcome should be recorded under the guard. A non-nil
// error means no claim was created and the event generation stays unsettled
// for a later live flush.
func (rt *Runtime) scheduleCorroborationSearchLocked(ctx context.Context, ownerID, computerID string, view eventShadowView, decision captureRouteDecision, metaCache map[string]routerCaptureMeta) (terminalOutcome LearningOutcome, scheduled bool, terminal bool, err error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if corroborationActionDeadline <= 0 {
		return LearningOutcome{}, false, false, fmt.Errorf("search deadline before claim: %w", context.DeadlineExceeded)
	}
	poolCtx, ok := rt.tryAcquireCorroborationSearchSlot()
	if !ok {
		return LearningOutcome{}, false, false, errCorroborationSearchDeferred
	}
	keepSlot := false
	defer func() {
		if !keepSlot {
			rt.releaseCorroborationSearchSlot()
			rt.wg.Done()
		}
	}()
	// Bound the pre-claim reads/checks only; the worker starts its own fresh
	// search deadline when it actually begins executing the search.
	deadline := time.Now().Add(corroborationActionDeadline)
	if !time.Now().Before(deadline) {
		return LearningOutcome{}, false, false, fmt.Errorf("search deadline before claim: %w", context.DeadlineExceeded)
	}
	ioCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	// Re-check the same fail-closed visibility/owner-private gate before any
	// durable claim and before any external dispatch.
	if ok, reason, _ := rt.routerViewVisibility(ioCtx, view, metaCache); !ok {
		return LearningOutcome{}, false, false, fmt.Errorf("corroboration visibility: %s", reason)
	}
	if err := ioCtx.Err(); err != nil {
		return LearningOutcome{}, false, false, fmt.Errorf("search deadline before claim: %w", err)
	}
	query := rt.corroborationSearchQuery(ioCtx, view, metaCache)
	if query == "" {
		return LearningOutcome{}, false, false, fmt.Errorf("no verified public capture title for corroboration search query")
	}
	if err := ioCtx.Err(); err != nil {
		return LearningOutcome{}, false, false, fmt.Errorf("search deadline before claim: %w", err)
	}
	if !time.Now().Before(deadline) {
		return LearningOutcome{}, false, false, fmt.Errorf("search deadline before claim: %w", context.DeadlineExceeded)
	}
	lineage := eventLineageKey(view)
	attemptID := strings.TrimPrefix(strings.TrimSpace(decision.SearchLineageID), "search:")
	if attemptID == "" {
		attemptID = corroborationAttemptID(lineage)
	}
	searchLineageID := "search:" + attemptID
	claim := CorroborationAttempt{
		AttemptID: attemptID, EventID: view.EventID, Lineage: lineage, Purpose: "corroborate",
		State: types.CorroborationStateClaimed, SearchLineageID: searchLineageID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	created, claimErr := rt.claimCorroborationAttempt(ctx, ownerID, computerID, claim)
	if claimErr != nil {
		return LearningOutcome{}, false, false, claimErr
	}
	if !created {
		// Law L6: an existing claim (crash/stale or concurrent writer) is
		// at-most-once; NEVER dispatch an external HTTP search.
		return LearningOutcome{Verdict: captureRouteSearch1Source, Success: false, SearchDiscovered: true,
			Summary: "corroboration claim already exists; no dispatch"}, false, true, nil
	}
	job := &corroborationSearchJob{
		ownerID: ownerID, computerID: computerID,
		eventID: view.EventID, attemptID: attemptID, lineage: lineage,
		searchLineageID: searchLineageID, query: query,
		decisionID: decision.DecisionID,
		claim:      claim, view: cloneEventShadowView(view), decision: cloneCaptureRouteDecision(decision),
	}
	if !rt.registerCorroborationSearch(job) {
		return LearningOutcome{}, false, false, fmt.Errorf("corroboration search already in flight for %s", attemptID)
	}
	rt.paperFunnel.corroborationStarted.Add(1)
	keepSlot = true
	go rt.runCorroborationSearchWorker(poolCtx, job)
	return LearningOutcome{}, true, false, nil
}

func (rt *Runtime) runCorroborationSearchWorker(poolCtx context.Context, job *corroborationSearchJob) {
	defer rt.wg.Done()
	rt.runCorroborationSearchJob(poolCtx, job)
}

func (rt *Runtime) runCorroborationSearchJob(poolCtx context.Context, job *corroborationSearchJob) {
	if rt == nil || job == nil {
		return
	}
	started := time.Now()
	// The search deadline starts when the worker actually begins executing,
	// never at claim time, and is derived only from the pool/runtime lifetime
	// context (never a scheduling pass context that returns or is cancelled).
	ioCtx, cancel := context.WithDeadline(poolCtx, started.Add(corroborationActionDeadline))
	var captureIDs []string
	fetchedOrigins := map[string]bool{}
	queryUsed := job.query
	var captured []sourcegraph.CapturedItem
	var derr error
	// Re-run the exact visibility/owner-private gate in the worker right
	// before external I/O, even though the claim phase checked it.
	freshMeta := map[string]routerCaptureMeta{}
	if ok, reason, _ := rt.routerViewVisibility(ioCtx, job.view, freshMeta); !ok {
		derr = fmt.Errorf("corroboration visibility revalidation failed: %s", reason)
	} else if err := ioCtx.Err(); err != nil {
		derr = err
	} else if q := rt.corroborationSearchQuery(ioCtx, job.view, freshMeta); q == "" {
		derr = fmt.Errorf("no verified public capture title for corroboration search query")
	} else {
		queryUsed = q
		existingOrigins, existingPublishers := viewOriginSets(job.view)
		captureIDs, fetchedOrigins, queryUsed, captured, derr = rt.dispatchCorroborationSearch(ioCtx, job.ownerID, job.computerID, job.searchLineageID, q, existingOrigins, existingPublishers)
	}
	cancel()
	callMs := time.Since(started).Milliseconds()

	outcome := LearningOutcome{
		Verdict:          captureRouteSearch1Source,
		Success:          derr == nil && len(fetchedOrigins) > 0,
		SearchDiscovered: true,
		ResultCaptureIDs: append([]string(nil), captureIDs...),
		Summary:          fmt.Sprintf("one host corroboration search query=%q new_origins=%d captures=%d", queryUsed, len(fetchedOrigins), len(captureIDs)),
	}
	if derr != nil {
		outcome.Error = derr.Error()
	}
	natural := map[string]bool{}
	for _, m := range job.view.Members {
		if m.SearchDiscovered || m.SearchLineageID != "" {
			continue
		}
		if _, o := eventMembershipCountedOrigin(m); o != "" {
			natural[o] = true
		}
	}
	outcome.NaturalOrigins = len(natural)
	outcome.SearchDiscoveredOrigins = len(fetchedOrigins)
	outcome.NewOrigins = len(fetchedOrigins)
	if len(fetchedOrigins) > 0 {
		rt.paperFunnel.corroborationFound.Add(1)
	}

	receipt := job.claim
	receipt.State = types.CorroborationStateCompleted
	receipt.Query = queryUsed
	receipt.ResultCaptureIDs = append([]string(nil), captureIDs...)
	receipt.CompletedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if derr != nil {
		receipt.Error = derr.Error()
	}
	followUp := rt.finishCorroborationSearch(poolCtx, job, outcome, receipt, captured, callMs)
	// Release the worker slot before any follow-up routing: the triggered pass
	// may schedule the next deferred search that is waiting for this slot.
	rt.releaseCorroborationSearchSlot()
	if followUp != nil {
		followUp()
	}
}

// finishCorroborationSearch commits a completed search under routerGuard.
// The guard is acquired FIRST; only then is the bounded write context created
// from the runtime pool context, so a live flush holding the guard can never
// spend the write budget before found captures are committed. It returns the
// follow-up routing/flush action (if any) that the worker runs after releasing
// its slot under a fresh runtime-scoped context.
func (rt *Runtime) finishCorroborationSearch(poolCtx context.Context, job *corroborationSearchJob, outcome LearningOutcome, receipt CorroborationAttempt, captured []sourcegraph.CapturedItem, callMs int64) func() {
	ownerID, computerID := job.ownerID, job.computerID
	guard := rt.routerGuardFor(ownerID, computerID)

	guard.Lock()
	writeCtx, writeCancel := context.WithTimeout(context.WithoutCancel(poolCtx), corroborationCompletionWriteTimeout)
	if aerr := rt.appendCorroborationAttempt(writeCtx, ownerID, computerID, receipt, "receipt"); aerr != nil {
		log.Printf("capture router: search receipt %s: %v", job.attemptID, aerr)
	}
	stopping := poolCtx.Err() != nil

	// A search with no fetched captures is terminal for its event generation
	// (hit or miss/error/deadline); record its outcome cleanly, release the
	// in-flight marker, and wake any deferred routing for a changed generation.
	if len(captured) == 0 {
		var outcomeErr error
		if err := rt.recordRouterOutcome(writeCtx, ownerID, computerID, job.view, job.decision, outcome, callMs); err != nil {
			log.Printf("capture router: outcome %s not recorded: %v", job.decision.DecisionID, err)
			outcomeErr = err
		}
		rt.unregisterCorroborationSearch(job)
		needRetry := false
		if outcomeErr != nil {
			retryView := job.view
			retryView.Fresh = false
			rt.queueCaptureRouteRetry(ownerID, computerID, retryView)
			needRetry = true
		} else if currentView, ok, err := rt.captureRouterEventView(writeCtx, ownerID, computerID, job.eventID); err == nil && ok {
			if !rt.routerEventDispositionTerminal(writeCtx, ownerID, computerID, currentView) &&
				routerDecisionID(currentView, captureRouteDecision{}) != job.decisionID {
				retryView := currentView
				retryView.Fresh = false
				rt.queueCaptureRouteRetry(ownerID, computerID, retryView)
				needRetry = true
			}
		}
		writeCancel()
		guard.Unlock()
		if stopping || poolCtx.Err() != nil {
			return nil
		}
		if needRetry || rt.hasCaptureRouteRetries(ownerID, computerID) {
			return func() {
				rt.routeTouchedEvents(poolCtx, ownerID, computerID, nil)
			}
		}
		return nil
	}

	// Captures were fetched. Revalidate that the event still exists and its
	// generation/state still accepts corroboration, then ingest the captures,
	// record the outcome, and re-trigger event routing.
	currentView, exists, viewErr := rt.captureRouterEventView(writeCtx, ownerID, computerID, job.eventID)
	sameGeneration := viewErr == nil && exists && routerDecisionID(currentView, captureRouteDecision{}) == job.decisionID
	terminal := viewErr == nil && exists && rt.routerEventDispositionTerminal(writeCtx, ownerID, computerID, currentView)
	acceptCaptures := viewErr == nil && exists && !terminal && (sameGeneration || len(currentView.Origins) <= 1)
	ingested := false
	if acceptCaptures && !stopping {
		if rt.enqueueEventCaptures(writeCtx, ownerID, computerID, sourcegraph.ReadSourceID, captured, true) {
			ingested = true
		}
	}
	if err := rt.recordRouterOutcome(writeCtx, ownerID, computerID, job.view, job.decision, outcome, callMs); err != nil {
		log.Printf("capture router: outcome %s not recorded: %v", job.decision.DecisionID, err)
		retryView := job.view
		retryView.Fresh = false
		rt.queueCaptureRouteRetry(ownerID, computerID, retryView)
	}
	needRetry := false
	if viewErr == nil && exists && !terminal && !sameGeneration {
		if !rt.routerEventDispositionTerminal(writeCtx, ownerID, computerID, currentView) {
			retryView := currentView
			retryView.Fresh = false
			rt.queueCaptureRouteRetry(ownerID, computerID, retryView)
			needRetry = !ingested
		}
	}
	rt.unregisterCorroborationSearch(job)
	writeCancel()
	guard.Unlock()

	if stopping || poolCtx.Err() != nil {
		return nil
	}
	if ingested {
		return func() {
			// Resolve + route the newly ingested corroborating capture
			// immediately so a 2-origin event opens/feeds Texture without
			// waiting a full eventFlushInterval.
			rt.flushEventQueue(ownerID, computerID)
			if rt.hasCaptureRouteRetries(ownerID, computerID) {
				rt.routeTouchedEvents(poolCtx, ownerID, computerID, nil)
			}
		}
	}
	if needRetry || rt.hasCaptureRouteRetries(ownerID, computerID) {
		return func() {
			rt.routeTouchedEvents(poolCtx, ownerID, computerID, nil)
		}
	}
	return nil
}

func (rt *Runtime) hasCaptureRouteRetries(ownerID, computerID string) bool {
	if rt == nil {
		return false
	}
	rt.routerRetryMu.Lock()
	defer rt.routerRetryMu.Unlock()
	return len(rt.routerRetry[eventKey(ownerID, computerID)]) > 0
}
