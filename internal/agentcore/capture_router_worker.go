package agentcore

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Decoupled corroboration search worker (Converged 1a Slice #2; completion
// queue added by Paper Pass #2 Wave P1).
//
// The Capture Router never runs the 7-20s host corroboration search while
// holding the per-owner routerGuard. Under the guard it reserves one of
// corroborationSearchWorkers fixed worker slots BEFORE the visibility check
// and the durable forecast, then records the durable pre-dispatch
// CorroborationAttempt claim, marks the (owner, computer, attemptID)
// in-flight, and starts the search on the worker. When every slot is busy the
// router writes nothing for any search candidate, queues them all for a later
// pass and goes on with the other actions.
//
// A worker re-runs the same fail-closed visibility/owner-private gate and
// performs the bounded search with a deadline that starts when the worker
// actually begins, tied only to the worker pool/runtime lifetime context
// (never a scheduling pass context). When its network I/O ends it frees the
// slot and puts the result on the owner's pending-completion queue; a slot
// never waits for routerGuard. The queue is applied under routerGuard by
// whichever gets there first: the next router pass, before it looks at any
// candidate, or the worker's own goroutine. Each application takes a fresh
// bounded write context to record the receipt, revalidate the event
// generation/state, ingest any found captures and record the outcome. A job
// stays counted in the pool and in rt.wg until its completion is applied, so
// Stop drains it.
//
// No boot-time resumer is added: a crash leaves only the durable claim, and
// the normal routing/recovery paths never re-dispatch it (Law L6).

const (
	captureRouteWaitSearch = "wait_search"

	// corroborationSearchWorkers bounds worker parallelism, not a call quota:
	// every search gets a slot before its claim and runs; the semaphore is the
	// worker count.
	corroborationSearchWorkers = 12

	// corroborationCompletionAttempts is how often a completion holding
	// fetched captures tries to read the event view before it gives up.
	corroborationCompletionAttempts = 3
)

var (
	// corroborationCompletionMax bounds one owner's unfinished searches:
	// those still searching plus those waiting for routerGuard. A reservation
	// takes a unit of it with its worker slot and gives it back only when the
	// job's completion is applied (retries included) or the reservation is
	// released unused, so the completion queue never holds more. At the bound
	// no slot is reserved. Nothing is ever dropped. A test may shorten it.
	corroborationCompletionMax = 48

	// corroborationCompletionWriteTimeout bounds the receipt/captures/outcome
	// write a worker performs after acquiring routerGuard. A test may shorten
	// it to prove a live flush holding the guard cannot spend the write budget.
	corroborationCompletionWriteTimeout = 10 * time.Second

	// corroborationCompletionRetryDelay is the wait before the second view
	// read of a completion; the third waits twice as long.
	corroborationCompletionRetryDelay = 500 * time.Millisecond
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
	// pending holds finished searches waiting to be applied under
	// routerGuard, by owner/computer. mu is never held across I/O or
	// routerGuard.
	pending map[string][]*corroborationCompletion
	// reserved counts, by owner/computer, the jobs that hold a unit of
	// corroborationCompletionMax: reserved, searching, queued or applying.
	reserved map[string]int
}

// corroborationPoolKey is the one key of the pool's per-owner maps.
func corroborationPoolKey(ownerID, computerID string) string {
	return eventKey(strings.TrimSpace(ownerID), strings.TrimSpace(computerID))
}

// corroborationCompletion is one finished search waiting for routerGuard.
type corroborationCompletion struct {
	poolCtx        context.Context
	job            *corroborationSearchJob
	outcome        LearningOutcome
	receipt        CorroborationAttempt
	captured       []sourcegraph.CapturedItem
	callMs         int64
	queuedAt       time.Time
	notBefore      time.Time
	viewReads      int
	receiptWritten bool
}

// corroborationReservation is one worker slot held before anything durable is
// written for a search. release is safe to defer: it does nothing once the
// slot has been handed to a worker.
type corroborationReservation struct {
	rt   *Runtime
	key  string
	ctx  context.Context
	done bool
}

func (r *corroborationReservation) release() {
	if r == nil || r.done {
		return
	}
	r.done = true
	r.rt.freeCorroborationSlot()
	r.rt.finishCorroborationJob(r.key)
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

// reserveCorroborationSlot reserves one of the bounded worker slots without
// blocking. The reservation's context is the worker pool/runtime lifetime
// context, never a scheduling pass context. It holds the slot, one active job
// and one rt.wg entry until release, or until the worker frees the slot and
// the completion is applied.
func (rt *Runtime) reserveCorroborationSlot(ownerID, computerID string) (*corroborationReservation, bool) {
	if rt == nil {
		return nil, false
	}
	key := corroborationPoolKey(ownerID, computerID)
	p := &rt.routerSearchPool
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped || p.reserved[key] >= corroborationCompletionMax {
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
	if p.reserved == nil {
		p.reserved = map[string]int{}
	}
	p.reserved[key]++
	rt.wg.Add(1)
	return &corroborationReservation{rt: rt, key: key, ctx: p.ctx}, true
}

// freeCorroborationSlot returns a worker slot: the network work is over.
func (rt *Runtime) freeCorroborationSlot() {
	p := &rt.routerSearchPool
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.slots:
	default:
	}
}

// finishCorroborationJob ends one job's tracking: its completion is applied,
// or it never started.
func (rt *Runtime) finishCorroborationJob(key string) {
	p := &rt.routerSearchPool
	p.mu.Lock()
	if p.reserved[key]--; p.reserved[key] <= 0 {
		delete(p.reserved, key)
	}
	p.active--
	if p.active <= 0 {
		p.active = 0
		if p.idle != nil && !p.idleClosed {
			close(p.idle)
			p.idleClosed = true
		}
	}
	p.mu.Unlock()
	rt.wg.Done()
}

func (rt *Runtime) queueCorroborationCompletion(c *corroborationCompletion) {
	key := corroborationPoolKey(c.job.ownerID, c.job.computerID)
	p := &rt.routerSearchPool
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending == nil {
		p.pending = map[string][]*corroborationCompletion{}
	}
	p.pending[key] = append(p.pending[key], c)
	rt.paperFunnel.corroborationPending.Add(1)
}

// takeCorroborationCompletions removes one owner's completions that are due
// (all of them once the pool is stopping). With take false it only reports
// whether any is due.
func (rt *Runtime) takeCorroborationCompletions(ownerID, computerID string, take bool) (due []*corroborationCompletion, any bool) {
	key := corroborationPoolKey(ownerID, computerID)
	p := &rt.routerSearchPool
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	var later []*corroborationCompletion
	for _, c := range p.pending[key] {
		if !p.stopped && c.notBefore.After(now) {
			later = append(later, c)
			continue
		}
		due = append(due, c)
	}
	if !take || len(due) == 0 {
		return nil, len(due) > 0
	}
	if len(later) == 0 {
		delete(p.pending, key)
	} else {
		p.pending[key] = later
	}
	rt.paperFunnel.corroborationPending.Add(-int64(len(due)))
	return due, true
}

// stopCorroborationSearchWorkers refuses new slots and cancels the pool
// lifetime context. A claimed job is searching on its worker, or its
// completion is queued for routerGuard: a search observes the cancellation and
// queues its completion, and every queued one is due at once and is applied
// with its receipt written, not abandoned.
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
	// Social posts have text and no title; the same public check covers it.
	for _, m := range view.Members {
		if m.Tentative {
			continue
		}
		if meta := rt.readRouterCaptureMeta(ctx, m.CaptureID, metaCache); meta.Verified && meta.Public {
			if q := corroborationLeadQuery(meta.Lead); q != "" {
				return q
			}
		}
	}
	return ""
}

// corroborationQueryRunes bounds a query made from a post's text to about a
// long headline, so the search is about the post's first statement.
const corroborationQueryRunes = 160

// corroborationLeadQuery is a post's opening words: without hashtags, and up
// to its first link. The stored text can hold a link with spaces inside it, so
// when the link comes first the pieces that follow it are left out too. It is
// empty when no letter is left.
func corroborationLeadQuery(lead string) string {
	var words []string
	runes, letters, afterLink := 0, false, false
	for _, w := range strings.Fields(lead) {
		if strings.HasPrefix(w, "https://") || strings.HasPrefix(w, "http://") {
			if letters {
				break
			}
			afterLink = true
			continue
		}
		linkPiece := afterLink && (strings.Contains(w, "/") || strings.Contains(strings.TrimRight(w, "."), "."))
		if linkPiece || strings.HasPrefix(w, "#") {
			continue
		}
		wr := []rune(w)
		if runes+len(wr) > corroborationQueryRunes {
			// Text in a script without spaces is one long word.
			if len(words) == 0 {
				words = append(words, string(wr[:corroborationQueryRunes]))
				letters = letters || strings.IndexFunc(words[0], unicode.IsLetter) >= 0
			}
			break
		}
		runes += len(wr) + 1
		letters = letters || strings.IndexFunc(w, unicode.IsLetter) >= 0
		words = append(words, w)
	}
	if !letters {
		return ""
	}
	return strings.Join(words, " ")
}

// scheduleCorroborationSearchLocked performs the eligibility/claim/register
// phase under routerGuard and hands the network work to the worker slot the
// caller reserved (before its visibility check and forecast). The caller
// releases the reservation; a started job takes it over. scheduled is true
// when a job started;
// terminalOutcome is set when the claim already exists and a terminal
// "already_attempted" outcome should be recorded under the guard. A non-nil
// error means no claim was created and the event generation stays unsettled
// for a later live flush.
func (rt *Runtime) scheduleCorroborationSearchLocked(ctx context.Context, ownerID, computerID string, view eventShadowView, decision captureRouteDecision, metaCache map[string]routerCaptureMeta, slot *corroborationReservation) (terminalOutcome LearningOutcome, scheduled bool, terminal bool, err error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if corroborationActionDeadline <= 0 {
		return LearningOutcome{}, false, false, fmt.Errorf("search deadline before claim: %w", context.DeadlineExceeded)
	}
	if slot == nil || slot.done {
		return LearningOutcome{}, false, false, fmt.Errorf("corroboration search without a reserved worker slot")
	}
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
		attemptID = corroborationAttemptID(corroborationPurpose(view), lineage)
	}
	searchLineageID := "search:" + attemptID
	claim := CorroborationAttempt{
		AttemptID: attemptID, EventID: view.EventID, Lineage: lineage, Purpose: corroborationPurpose(view),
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
	slot.done = true
	rt.wg.Add(1) // the goroutine; the job's entry ends when it is applied
	go rt.runCorroborationSearchWorker(slot.ctx, job)
	return LearningOutcome{}, true, false, nil
}

func (rt *Runtime) runCorroborationSearchWorker(poolCtx context.Context, job *corroborationSearchJob) {
	defer rt.wg.Done()
	completion := rt.runCorroborationSearchJob(poolCtx, job)
	// Free the slot before queueing: a pass that takes the completion must
	// also find the slot free, or its deferred searches would not be woken.
	rt.freeCorroborationSlot()
	completion.queuedAt = time.Now()
	rt.paperFunnel.corroborationCompletionQueued.Add(1)
	rt.queueCorroborationCompletion(completion)
	rt.drainCorroborationCompletions(poolCtx, job.ownerID, job.computerID)
}

// runCorroborationSearchJob does one job's network I/O and builds its
// completion. It writes nothing durable and never takes routerGuard.
func (rt *Runtime) runCorroborationSearchJob(poolCtx context.Context, job *corroborationSearchJob) *corroborationCompletion {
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
		captureIDs, fetchedOrigins, queryUsed, captured, derr = rt.dispatchCorroborationSearch(ioCtx, job.ownerID, job.computerID, job.searchLineageID, q, rt.corroborationSubjectOf(ioCtx, job.view, q, freshMeta), existingOrigins, existingPublishers)
	}
	cancel()
	callMs := time.Since(started).Milliseconds()
	rt.paperFunnel.corroborationNetMs.Add(callMs)

	outcome := LearningOutcome{
		Verdict:          captureRouteSearch1Source,
		Success:          derr == nil && corroborationSearchSatisfied(job.view, fetchedOrigins),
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
	return &corroborationCompletion{poolCtx: poolCtx, job: job, outcome: outcome, receipt: receipt, captured: captured, callMs: callMs}
}

// drainCorroborationCompletions is the goroutine side of the queue: it takes
// routerGuard (holding no worker slot), applies what is due, and runs the
// follow-up routing under the pool context after releasing the guard.
func (rt *Runtime) drainCorroborationCompletions(poolCtx context.Context, ownerID, computerID string) {
	if _, any := rt.takeCorroborationCompletions(ownerID, computerID, false); !any {
		return
	}
	guard := rt.routerGuardFor(ownerID, computerID)
	guard.Lock()
	applied, ingested := rt.applyCorroborationCompletionsLocked(ownerID, computerID)
	guard.Unlock()
	if applied == 0 || poolCtx.Err() != nil {
		return
	}
	if ingested {
		// Resolve + route the newly ingested corroborating capture
		// immediately so a 2-origin event opens/feeds Texture without
		// waiting a full eventFlushInterval.
		rt.flushEventQueue(ownerID, computerID)
	}
	// A flush holds the pages searches found, and a story opens only when it
	// commits. A pass started here would take the guard before it and dispatch
	// more searches, so the flush routes the waiting events itself.
	if rt.hasCaptureRouteRetries(ownerID, computerID) && !rt.leaveRoutingToFlush(ownerID, computerID) {
		rt.routeTouchedEvents(poolCtx, ownerID, computerID, nil)
	}
}

// applyCorroborationCompletionsLocked applies every due completion of one
// owner. The caller holds the owner's router guard. ingested reports that
// found captures were queued for the event layer.
func (rt *Runtime) applyCorroborationCompletionsLocked(ownerID, computerID string) (applied int, ingested bool) {
	due, _ := rt.takeCorroborationCompletions(ownerID, computerID, true)
	for _, c := range due {
		done, queued := rt.finishCorroborationSearch(c)
		ingested = ingested || queued
		if done {
			applied++
			rt.finishCorroborationJob(corroborationPoolKey(c.job.ownerID, c.job.computerID))
		}
	}
	return applied, ingested
}

// requeueCorroborationCompletion puts back a completion whose event view
// could not be read, and wakes a drain when it is due (at once on shutdown).
// The job's rt.wg entry is still held, so adding the waker is safe.
func (rt *Runtime) requeueCorroborationCompletion(c *corroborationCompletion) {
	delay := time.Duration(c.viewReads) * corroborationCompletionRetryDelay
	c.notBefore = time.Now().Add(delay)
	rt.paperFunnel.corroborationRequeuedOnReadErr.Add(1)
	rt.queueCorroborationCompletion(c)
	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-c.poolCtx.Done():
		}
		rt.drainCorroborationCompletions(c.poolCtx, c.job.ownerID, c.job.computerID)
	}()
}

// finishCorroborationSearch commits a completed search. The caller holds the
// owner's router guard; the bounded write context is created here, from the
// runtime pool context, so a live flush holding the guard can never spend the
// write budget before found captures are committed. done is false when the
// completion went back on the queue to read the event view again.
func (rt *Runtime) finishCorroborationSearch(c *corroborationCompletion) (done, ingested bool) {
	poolCtx, job, outcome, captured, callMs := c.poolCtx, c.job, c.outcome, c.captured, c.callMs
	ownerID, computerID := job.ownerID, job.computerID
	guardWaitMs := int64(0)
	if c.viewReads == 0 {
		guardWaitMs = time.Since(c.queuedAt).Milliseconds()
		rt.paperFunnel.corroborationGuardWaitMs.Add(guardWaitMs)
		log.Printf("capture router: search done event=%s net_ms=%d guard_wait_ms=%d captures=%d new_origins=%d pending=%d",
			job.eventID, callMs, guardWaitMs, len(captured), outcome.NewOrigins, rt.paperFunnel.corroborationPending.Load())
	}
	writeCtx, writeCancel := context.WithTimeout(context.WithoutCancel(poolCtx), corroborationCompletionWriteTimeout)
	defer writeCancel()
	if !c.receiptWritten {
		if aerr := rt.appendCorroborationAttempt(writeCtx, ownerID, computerID, c.receipt, "receipt"); aerr != nil {
			log.Printf("capture router: search receipt %s: %v", job.attemptID, aerr)
		} else {
			c.receiptWritten = true
		}
	}
	stopping := poolCtx.Err() != nil

	// A search with no fetched captures is terminal for its event generation
	// (hit or miss/error/deadline); record its outcome cleanly, release the
	// in-flight marker, and queue routing for a changed generation.
	if len(captured) == 0 {
		var outcomeErr error
		if err := rt.recordRouterOutcome(writeCtx, ownerID, computerID, job.view, job.decision, outcome, callMs); err != nil {
			log.Printf("capture router: outcome %s not recorded: %v", job.decision.DecisionID, err)
			outcomeErr = err
		}
		rt.unregisterCorroborationSearch(job)
		if outcomeErr != nil {
			retryView := job.view
			retryView.Fresh = false
			rt.queueCaptureRouteRetry(ownerID, computerID, retryView)
		} else if currentView, ok, err := rt.captureRouterEventView(writeCtx, ownerID, computerID, job.eventID); err == nil && ok {
			if !rt.routerEventDispositionTerminal(writeCtx, ownerID, computerID, currentView) &&
				routerDecisionID(currentView, captureRouteDecision{}) != job.decisionID {
				retryView := currentView
				retryView.Fresh = false
				rt.queueCaptureRouteRetry(ownerID, computerID, retryView)
			}
		}
		return true, false
	}

	// Captures were fetched. Revalidate that the event still exists and its
	// generation/state still accepts corroboration, then ingest the captures
	// and record the outcome.
	var currentView eventShadowView
	var exists bool
	var viewErr error
	if rt.routerCompletionViewFail != nil {
		viewErr = rt.routerCompletionViewFail(job.eventID)
	}
	if viewErr == nil {
		currentView, exists, viewErr = rt.captureRouterEventView(writeCtx, ownerID, computerID, job.eventID)
	}
	if viewErr != nil && !stopping {
		c.viewReads++
		if c.viewReads < corroborationCompletionAttempts {
			log.Printf("capture router: search completion event=%s view read %d failed, keeping %d captures for another try: %v",
				job.eventID, c.viewReads, len(captured), viewErr)
			rt.requeueCorroborationCompletion(c)
			return false, false
		}
		log.Printf("capture router: search completion event=%s view read failed %d times, %d fetched captures not ingested: %v",
			job.eventID, c.viewReads, len(captured), viewErr)
		outcome.Summary += " (event view unreadable; fetched captures not ingested)"
	}
	sameGeneration := viewErr == nil && exists && routerDecisionID(currentView, captureRouteDecision{}) == job.decisionID
	terminal := viewErr == nil && exists && rt.routerEventDispositionTerminal(writeCtx, ownerID, computerID, currentView)
	acceptCaptures := viewErr == nil && exists && !terminal && (sameGeneration || len(currentView.Origins) <= 1)
	if acceptCaptures && !stopping {
		if rt.enqueueEventCapturesFor(writeCtx, ownerID, computerID, sourcegraph.ReadSourceID, job.eventID, captured, true) {
			ingested = true
		}
	}
	if err := rt.recordRouterOutcome(writeCtx, ownerID, computerID, job.view, job.decision, outcome, callMs); err != nil {
		log.Printf("capture router: outcome %s not recorded: %v", job.decision.DecisionID, err)
		retryView := job.view
		retryView.Fresh = false
		rt.queueCaptureRouteRetry(ownerID, computerID, retryView)
	}
	if viewErr == nil && exists && !terminal && !sameGeneration {
		if !rt.routerEventDispositionTerminal(writeCtx, ownerID, computerID, currentView) {
			retryView := currentView
			retryView.Fresh = false
			rt.queueCaptureRouteRetry(ownerID, computerID, retryView)
		}
	}
	rt.unregisterCorroborationSearch(job)
	return true, ingested
}

func (rt *Runtime) hasCaptureRouteRetries(ownerID, computerID string) bool {
	if rt == nil {
		return false
	}
	rt.routerRetryMu.Lock()
	defer rt.routerRetryMu.Unlock()
	return len(rt.routerRetry[eventKey(ownerID, computerID)]) > 0
}
