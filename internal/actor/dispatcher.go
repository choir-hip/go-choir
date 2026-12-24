package actor

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// deferralBackoff bounds how far a deferred (ErrDeferUnprocessed) wake is
// re-armed into the future. The handler asked to wait for an out-of-band
// event; the not_before backoff stops the dispatcher hot-looping on it while
// still retrying if the expected wake never arrives. Grows modestly with the
// attempt count and caps at 30s.
func deferralBackoff(attempts int) time.Duration {
	d := 500 * time.Millisecond
	for i := 1; i < attempts && d < 30*time.Second; i++ {
		d *= 2
	}
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

// handlerRetryBackoff is how long a mailbox waits before the dispatcher
// redelivers an update whose handler failed on its attempts-th delivery:
// 250ms doubling to a 10s cap, scaled by jitter in [0.5, 1) so actors that
// failed together do not retry together. Under the kernel's 8 attempts the
// seven waits before the last delivery total 12.9s to 25.75s, so a conflict
// that clears in a moment is not a dead letter
// (docs/problems/fp4-actor-retry-no-backoff-wake-latency-spawn-mailbox-2026-10-22.md F1).
func handlerRetryBackoff(attempts int, jitter float64) time.Duration {
	d := 250 * time.Millisecond
	for i := 1; i < attempts && d < 10*time.Second; i++ {
		d *= 2
	}
	d = min(d, 10*time.Second)
	return time.Duration(float64(d) * (0.5 + 0.5*min(max(jitter, 0), 1)))
}

// Dispatcher is the sole consumer of the tape-derived pending projection
// (ontology Move 1 + 2). It replaces the Go-channel mailbox and the boot
// Sweep as the delivery authority: pending work is a projection (tape events
// addressed to actors minus incorporated events), and the dispatcher fires
// one serial activation per actor until each pending event is incorporated.
//
// Invariants:
//   - delivered = in state head. An event is delivered exactly when the
//     addressed actor's fenced Commit marks it incorporated.
//   - serial-per-actor: the dispatcher never runs two activations of the same
//     actor; events arriving during an activation are folded by the next.
//   - fenced commit: each activation commits {emitted events + new state
//     head} in one conditional append at the epoch it started from. A stale
//     or preempted activation's commit fails its epoch check.
//   - scheduled work: an unaddressed event carrying NotBefore is minted into
//     an addressed wake by the dispatcher's due-index when it comes due.
//   - retry = the lease: the dispatcher re-fires until incorporation; retry
//     accounting is itself tape events, so poison detection survives restart.
//
// The dispatcher is a thin process loop, not an actor on the tape — the
// residual-hard-point note in the ontology leaves multi-dispatcher failover
// unresolved, and a single dispatcher per computer is assumed.

// emissionBuffer accumulates the updates one activation emits. The
// dispatcher places it in the activation's context; the dispatch hook
// (actorruntime.Adapter.dispatch) routes emissions into it instead of
// sending immediately. Commit flushes the buffer atomically with the state
// head — so a stale or preempted activation's emissions die with it and are
// never durable (ontology fenced-commit clause).
type emissionBuffer struct {
	mu      sync.Mutex
	updates []Update
}

type emissionCtxKey struct{}

// withEmissions returns a context carrying a fresh emission buffer.
func withEmissions(ctx context.Context) (context.Context, *emissionBuffer) {
	buf := &emissionBuffer{}
	return context.WithValue(ctx, emissionCtxKey{}, buf), buf
}

// EmissionsFromCtx returns the activation's emission buffer, or nil when the
// caller is not inside a dispatcher activation (e.g. a boot or API-initiated
// send, which must emit immediately).
func EmissionsFromCtx(ctx context.Context) *emissionBuffer {
	buf, _ := ctx.Value(emissionCtxKey{}).(*emissionBuffer)
	return buf
}

// Add appends an emitted update to the activation's buffer.
func (b *emissionBuffer) Add(u Update) {
	b.mu.Lock()
	b.updates = append(b.updates, u)
	b.mu.Unlock()
}

// Discard removes a buffered update that is no longer owed, such as a timer
// disarmed within the activation that armed it. It reports whether one was
// there.
func (b *emissionBuffer) Discard(updateID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.updates)
	b.updates = slices.DeleteFunc(b.updates, func(u Update) bool { return u.UpdateID == updateID })
	return len(b.updates) < n
}

// drain returns the buffered updates in emission order and clears the buffer,
// so each call yields exactly the updates emitted since the previous drain.
func (b *emissionBuffer) drain() []Update {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.updates
	b.updates = nil
	return out
}

type Dispatcher struct {
	log     KernelLog
	handler Handler
	opts    DispatcherOptions

	mu      sync.Mutex
	running map[string]time.Time // agentID -> activation start (in flight; serial fence)
	wg      sync.WaitGroup       // in-flight activations; Stop waits for them
	wake    chan struct{}        // pending-projection change signal
	stop    chan struct{}
	done    chan struct{}
	started bool // Run was launched; Stop waits on done only then
	stopped bool
	// dueAgents is the pending projection's size at the last pass, for the
	// activation wait log.
	dueAgents int
	// heldUntil is when each mailbox whose handler or store write failed may
	// run again (handlerRetryBackoff). Process memory only: a restart forgets
	// it and the boot's restart rules decide what is delivered; the attempt
	// count that bounds the handler retries is durable.
	heldUntil map[string]time.Time
	// storeFailures counts each mailbox's activations in a row that ended on
	// a store error, to lengthen its hold. It never feeds a decision to give
	// up on an update. An activation whose store calls succeed removes the
	// entry; so does a dispatch pass that finds the mailbox owes nothing.
	storeFailures map[string]int
	// skips is why each due agent was last passed over, and since when, for
	// the activation wait line (skipNote). Process memory only; observation,
	// never read by a scheduling decision.
	skips  map[string]skipNote
	jitter func() float64
	// slots is the shared cap: opts.MaxConcurrent, or defaultSharedSlots.
	slots int
}

// defaultSharedSlots is the shared cap when the options set none: twelve
// (the paper's owner, 2026-10-27: "I have the tokens for it"; the cap was
// eight, and a computer's setting raised it). Every computer runs twelve.
const defaultSharedSlots = 12

// activationWaitLogAfter is how long an activation's oldest due update may
// have waited before the activation logs the wait
// (docs/problems/research-more-slow-and-hidden-2026-10-21.md E6).
const activationWaitLogAfter = 30 * time.Second

// KernelLog is the durable surface the dispatcher needs: the pending
// projection, the fenced commit, and the due-index. *SQLiteLog implements it.
type KernelLog interface {
	// PendingAgents is the tape-derived pending projection: agents with a due
	// unprocessed event.
	PendingAgents(ctx context.Context, now time.Time) ([]string, error)
	// Unprocessed returns one agent's due backlog in append order.
	Unprocessed(ctx context.Context, agentID string) ([]Update, error)
	// Commit is the fenced atomic commit of emitted events + incorporated head
	// + folded memory snapshot (all in one transaction).
	Commit(ctx context.Context, agentID string, expectEpoch int64, emitted []Update, incorporated []string, memory []byte) (int64, error)
	// Epoch returns the actor's current durable epoch.
	Epoch(ctx context.Context, agentID string) (int64, error)
	// NextDue is the due-index: earliest future not_before among unprocessed
	// scheduled events.
	NextDue(ctx context.Context, now time.Time) (time.Time, bool, error)
	// RecordAttempt durably increments the dispatch-attempt counter for an
	// unprocessed update (retry accounting as tape state).
	RecordAttempt(ctx context.Context, agentID, updateID string) (int, error)
	// DeferUpdate re-arms an unprocessed update to a future not_before, rolls
	// back the just-recorded attempt, and bumps defer_count. Handler deferrals
	// back off; they are waits for an out-of-band wake, not delivery failures.
	// The returned defer_count bounds the wait (MaxDeferrals poisons it).
	// notBeforeFor computes the next fire time from the post-increment
	// defer_count, so escalation uses the monotonic defer counter — not the
	// rolled-back delivery-attempt count that never grows across deferrals.
	DeferUpdate(ctx context.Context, agentID, updateID string, notBeforeFor func(deferCount int) time.Time) (int, error)
	// LoadSnapshot / SaveSnapshot persist the actor's compacted memory.
	LoadSnapshot(ctx context.Context, agentID string) ([]byte, error)
	SaveSnapshot(ctx context.Context, agentID string, memory []byte) error
}

// DispatcherOptions bound the dispatcher loop.
type DispatcherOptions struct {
	// PollInterval is how often the dispatcher re-reads the pending
	// projection when idle (default 250ms). The projection is the authority;
	// the poll is only a fallback for missed wake signals.
	PollInterval time.Duration
	// MaxAttempts is how many times the dispatcher retries an event before
	// emitting delivery_failed to the error sink (0 = retry forever).
	MaxAttempts int
	// ErrorSink is the agent ID that receives delivery_failed events. Empty
	// disables poison routing.
	ErrorSink string
	// MaxDeferrals bounds how many times an event may defer (ErrDeferUnprocessed)
	// before the dispatcher poisons it to the error sink. A deferral waits for
	// an out-of-band wake, but an unbounded wait is a live-lock: if the wake
	// never arrives, the event starves the dispatcher. 0 = default 64.
	MaxDeferrals int
	// MaxConcurrent bounds how many actor activations may run at once across
	// all agents outside a lane (0 = default 8). Prevents unbounded goroutine
	// fan-out.
	MaxConcurrent int
	// Lanes give the agents whose id starts with a prefix their own cap,
	// outside MaxConcurrent, so I/O-bound actors (source polls) do not hold
	// the slots desks wait for. An agent belongs to the first lane its id
	// (the last NUL-separated segment) matches.
	Lanes []Lane
	// OnActorFailure is called when an activation's handler panics. The
	// callback receives the agent ID and the recovered error. It must not
	// block. When nil, panics are logged only.
	OnActorFailure FailureFunc
}

// Lane is a dispatcher lane: agents whose id starts with Prefix run at most
// MaxConcurrent (at least 1) activations at once, outside the shared slots.
type Lane struct {
	Prefix        string
	MaxConcurrent int
}

// NewDispatcher constructs a dispatcher over the kernel log. Call Run to
// start the loop; it consumes the pending projection until Stop.
func NewDispatcher(log KernelLog, handler Handler, opts DispatcherOptions) *Dispatcher {
	if opts.PollInterval <= 0 {
		opts.PollInterval = 250 * time.Millisecond
	}
	if opts.MaxConcurrent <= 0 {
		opts.MaxConcurrent = defaultSharedSlots
	}
	if opts.MaxDeferrals <= 0 {
		opts.MaxDeferrals = 64
	}
	return &Dispatcher{
		log:       log,
		handler:   handler,
		opts:      opts,
		slots:     opts.MaxConcurrent,
		running:   make(map[string]time.Time),
		heldUntil: make(map[string]time.Time),
		skips:     make(map[string]skipNote),
		jitter:    rand.Float64,
		wake:      make(chan struct{}, 1),
		stop:      make(chan struct{}),
		done:      make(chan struct{}),

		storeFailures: make(map[string]int),
	}
}

// Notify signals that the pending projection may have changed (an event was
// appended). It is a hint, not the authority — the dispatcher re-reads the
// projection regardless, so a missed Notify only delays delivery by one
// PollInterval.
func (d *Dispatcher) Notify() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// InFlight reports each actor with an activation in flight and when it
// started, for the "what is owed" surface.
func (d *Dispatcher) InFlight() map[string]time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]time.Time, len(d.running))
	for id, at := range d.running {
		out[id] = at
	}
	return out
}

// Run is the dispatcher loop: read the pending projection, fire a serial
// activation per due agent, self-wake at the next due-index time. It blocks
// until Stop.
func (d *Dispatcher) Run(ctx context.Context) {
	d.mu.Lock()
	d.started = true
	d.mu.Unlock()
	defer close(d.done)
	var dueTimer *time.Timer
	var dueC <-chan time.Time
	defer func() {
		if dueTimer != nil {
			dueTimer.Stop()
		}
	}()

	for {
		// Re-arm the due-index self-wake at the earliest scheduled event, or
		// the earliest end of a retry backoff.
		next, ok, err := d.log.NextDue(ctx, time.Now())
		ok = ok && err == nil
		if held, isHeld := d.nextHeld(); isHeld && (!ok || held.Before(next)) {
			next, ok = held, true
		}
		if ok {
			delay := time.Until(next)
			if delay < 0 {
				delay = 0
			}
			if dueTimer == nil {
				dueTimer = time.NewTimer(delay)
			} else {
				resetTimer(dueTimer, delay)
			}
			dueC = dueTimer.C
		} else {
			dueC = nil
		}

		// Consume the pending projection: one serial activation per due agent.
		d.dispatchPending(ctx)

		select {
		case <-ctx.Done():
			return
		case <-d.stop:
			return
		case <-d.wake:
		case <-dueC:
		case <-time.After(d.opts.PollInterval):
		}
	}
}

// dispatchPending reads the projection and fires an activation for every due
// agent not already running (the serial-per-actor fence).
func (d *Dispatcher) dispatchPending(ctx context.Context) {
	agents, err := d.log.PendingAgents(ctx, time.Now())
	if err != nil {
		log.Printf("dispatcher: pending projection: %v", err)
		return
	}
	d.mu.Lock()
	d.dueAgents = len(agents)
	d.forgetStoreFailuresLocked(agents)
	d.mu.Unlock()
	for _, agentID := range agents {
		d.mu.Lock()
		if cause, holderStarted := d.skipCauseLocked(agentID); cause != "" {
			// The first cause stands: it is the fence the agent met first.
			if _, noted := d.skips[agentID]; !noted {
				d.skips[agentID] = skipNote{cause: cause, since: time.Now(), holderStarted: holderStarted}
			}
			d.mu.Unlock()
			continue
		}
		d.running[agentID] = time.Now().UTC()
		d.mu.Unlock()
		d.wg.Add(1)
		go func(id string) {
			defer d.wg.Done()
			defer func() {
				if rv := recover(); rv != nil {
					err := fmt.Errorf("actor %s panic: %v", id, rv)
					log.Printf("dispatcher: %v\n%s", err, debug.Stack())
					if d.opts.OnActorFailure != nil {
						d.opts.OnActorFailure(id, err)
					}
				}
				d.mu.Lock()
				delete(d.running, id)
				d.mu.Unlock()
				// A completed activation may have left new pending events
				// (its own emissions, or arrivals during the run). Signal the
				// loop to re-read the projection.
				d.Notify()
			}()
			d.activate(ctx, id)
		}(agentID)
	}
}

// skipNote is why a due agent was passed over by a dispatch pass.
type skipNote struct {
	cause         string    // skipCauseBusy, skipCauseHeld or skipCauseNoRoom
	since         time.Time // the first pass that skipped it
	holderStarted time.Time // busy only: when its in-flight activation began
}

// The fences that skip a due agent: its own in-flight activation (the serial
// fence), a retry backoff after a failed delivery, and no free slot in its
// lane or the shared slots.
const (
	skipCauseBusy   = "busy"
	skipCauseHeld   = "held"
	skipCauseNoRoom = "noroom"
)

// skipCauseLocked names the fence that keeps agentID from activating now, or
// "". For busy it also returns when the holder started. Callers hold d.mu.
func (d *Dispatcher) skipCauseLocked(agentID string) (string, time.Time) {
	if started, busy := d.running[agentID]; busy {
		return skipCauseBusy, started
	}
	if d.heldLocked(agentID) {
		return skipCauseHeld, time.Time{}
	}
	if !d.hasRoomLocked(agentID) {
		return skipCauseNoRoom, time.Time{}
	}
	return "", time.Time{}
}

// holdAfterFailure keeps agentID's mailbox out of dispatch for the backoff
// after its attempts-th failed delivery. No lock is held while it waits:
// the activation returns, and Run wakes at the hold's end.
func (d *Dispatcher) holdAfterFailure(agentID, updateID string, attempts int) {
	delay := handlerRetryBackoff(attempts, d.jitter())
	d.mu.Lock()
	d.holdLocked(agentID, delay)
	d.mu.Unlock()
	log.Printf("dispatcher: retry %s/%s after attempt %d in %s", agentID, updateID, attempts, delay.Round(time.Millisecond))
}

// holdLocked holds agentID's mailbox for delay, and never shortens a hold:
// one activation can fail a handler and then the commit of the updates before
// it. Callers hold d.mu.
func (d *Dispatcher) holdLocked(agentID string, delay time.Duration) {
	if until := time.Now().Add(delay); until.After(d.heldUntil[agentID]) {
		d.heldUntil[agentID] = until
	}
}

// storeFailure is the last store call an activation saw fail.
type storeFailure struct {
	call     string
	updateID string // empty for a call about the whole mailbox
	err      error
}

// settleStore ends an activation's store accounting. A failed store call holds
// the mailbox, or the activation's own Notify would dispatch it again at once
// and spin for as long as the store refuses
// (docs/problems/actor-dispatcher-spins-on-a-failed-store-write-2026-12-24.md).
// The wait grows on the handler retry's steps and cap. Nothing is written:
// the updates stay owed. A call that failed because the dispatcher's context
// ended is not held. An epoch conflict (stale) is not a store failure and
// leaves the count as it is.
func (d *Dispatcher) settleStore(ctx context.Context, agentID string, failed storeFailure, stale bool) {
	if failed.err == nil {
		if !stale {
			d.mu.Lock()
			delete(d.storeFailures, agentID)
			d.mu.Unlock()
		}
		return
	}
	what := failed.call + " " + agentID
	if failed.updateID != "" {
		what += "/" + failed.updateID
	}
	if ctx.Err() != nil {
		log.Printf("dispatcher: %s: %v", what, failed.err)
		return
	}
	d.mu.Lock()
	d.storeFailures[agentID]++
	n := d.storeFailures[agentID]
	delay := handlerRetryBackoff(n, d.jitter())
	d.holdLocked(agentID, delay)
	d.mu.Unlock()
	log.Printf("dispatcher: %s: %v (store failure %d in a row, retry in %s)", what, failed.err, n, delay.Round(time.Millisecond))
}

// forgetStoreFailuresLocked drops the counts of mailboxes that are neither due
// nor in flight: what they failed to write is no longer owed. It keeps the
// map within the due mailboxes. Callers hold d.mu.
func (d *Dispatcher) forgetStoreFailuresLocked(due []string) {
	if len(d.storeFailures) == 0 {
		return
	}
	owed := make(map[string]bool, len(due))
	for _, id := range due {
		owed[id] = true
	}
	for id := range d.storeFailures {
		if _, busy := d.running[id]; !busy && !owed[id] {
			delete(d.storeFailures, id)
		}
	}
}

// heldLocked reports whether agentID is waiting out a retry backoff, and
// forgets a hold that has ended. Callers hold d.mu.
func (d *Dispatcher) heldLocked(agentID string) bool {
	until, ok := d.heldUntil[agentID]
	if !ok {
		return false
	}
	if time.Now().Before(until) {
		return true
	}
	delete(d.heldUntil, agentID)
	return false
}

// nextHeld is the earliest end of a retry backoff still to come. It drops
// holds that have ended: an ended hold whose mailbox has no slot would
// otherwise arm a zero-delay timer on every pass and spin Run until a slot
// frees (review round 2, R2-1). The mailbox then runs when the activation
// holding the slot ends and calls Notify.
func (d *Dispatcher) nextHeld() (time.Time, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	var next time.Time
	for id, until := range d.heldUntil {
		if !until.After(now) {
			delete(d.heldUntil, id)
			continue
		}
		if next.IsZero() || until.Before(next) {
			next = until
		}
	}
	return next, !next.IsZero()
}

// laneOf is the index of the lane agentID belongs to, or -1 for the shared
// slots.
func (d *Dispatcher) laneOf(agentID string) int {
	name := actorLogName(agentID)
	for i, lane := range d.opts.Lanes {
		if lane.Prefix != "" && strings.HasPrefix(name, lane.Prefix) {
			return i
		}
	}
	return -1
}

// runningInLocked counts in-flight activations in lane (-1: the shared
// slots). Callers hold d.mu.
func (d *Dispatcher) runningInLocked(lane int) int {
	n := 0
	for id := range d.running {
		if d.laneOf(id) == lane {
			n++
		}
	}
	return n
}

// hasRoomLocked reports whether agentID's lane, or the shared slots, has a
// free slot. Callers hold d.mu.
func (d *Dispatcher) hasRoomLocked(agentID string) bool {
	lane := d.laneOf(agentID)
	limit := d.slots
	if lane >= 0 {
		limit = max(d.opts.Lanes[lane].MaxConcurrent, 1)
	}
	return d.runningInLocked(lane) < limit
}

// activate runs one fenced activation: snapshot the actor's epoch, fold each
// due event through the handler, then Commit {emitted + incorporated} at the
// starting epoch. On epoch conflict the activation is stale — it discards
// its work and the dispatcher re-fires from the new head. A failed store call
// holds the mailbox before the next activation (settleStore).
func (d *Dispatcher) activate(ctx context.Context, agentID string) {
	var failed storeFailure
	var stale bool
	defer func() { d.settleStore(ctx, agentID, failed, stale) }()

	epoch, err := d.log.Epoch(ctx, agentID)
	if err != nil {
		failed = storeFailure{call: "epoch", err: err}
		return
	}
	memory, err := d.log.LoadSnapshot(ctx, agentID)
	if err != nil {
		failed = storeFailure{call: "snapshot", err: err}
		return
	}
	pending, err := d.log.Unprocessed(ctx, agentID)
	if err != nil {
		failed = storeFailure{call: "backlog", err: err}
		return
	}
	if len(pending) == 0 {
		d.mu.Lock()
		delete(d.skips, agentID)
		d.mu.Unlock()
		return
	}
	d.logActivationWait(agentID, pending)
	// The activation's context carries the emission buffer: the dispatch hook
	// routes this activation's emitted updates into it, and Commit flushes
	// them atomically with the state head.
	actx, buf := withEmissions(ctx)

	var incorporated []string
	var emitted []Update
	for _, u := range pending {
		// Skip scheduled events not yet due — the due-index fires them later.
		if !u.NotBefore.IsZero() && time.Now().Before(u.NotBefore) {
			continue
		}
		// Record the delivery attempt BEFORE running the handler so a
		// process-fatal crash mid-handler still increments the durable counter.
		// Recording only on a returned error left a crash→restart→re-fire→crash
		// loop: the wake stays unprocessed and the attempt is never counted.
		attempts, aerr := d.log.RecordAttempt(ctx, agentID, u.UpdateID)
		if aerr != nil {
			// Without a durable attempt count this delivery is unbounded; skip
			// rather than risk an unrecorded crash loop. Retried after the
			// store hold.
			failed = storeFailure{call: "record attempt", updateID: u.UpdateID, err: aerr}
			break
		}
		// Poison check BEFORE the handler: an event that already exhausted its
		// budget (e.g. it crashed the process on a prior delivery) is routed to
		// the error sink without re-running the handler. attempts counts this
		// delivery, so the bound is strict-greater.
		if d.opts.MaxAttempts > 0 && attempts > d.opts.MaxAttempts && d.opts.ErrorSink != "" && u.Kind != "delivery_failed" {
			emitted = append(emitted, Update{
				UpdateID:    u.UpdateID + ":delivery_failed",
				ToAgentID:   d.opts.ErrorSink,
				FromAgentID: agentID,
				Kind:        "delivery_failed",
				Content:     u.UpdateID,
				CreatedAt:   time.Now().UTC(),
			})
			incorporated = append(incorporated, u.UpdateID)
			log.Printf("dispatcher: poison %s/%s after %d attempts -> %s cause=earlier deliveries did not complete (crash, kill or a failed commit)", agentID, u.UpdateID, attempts, d.opts.ErrorSink)
			continue
		}
		newMemory, herr := d.safeHandleUpdate(actx, agentID, u, memory)
		// Drain this event's emissions now so a failed handler's partial
		evEmitted := buf.drain()
		// A durable-invalid occurrence (ErrDurableInvalid) is an adjudicated
		// drop: the handler proved from durable state the event can never
		// activate. Consume it (mark incorporated, keep its emissions) and
		// record a delivery_invalid fate to the sink — never defer or retry.
		if errors.Is(herr, ErrDurableInvalid) {
			emitted = append(emitted, evEmitted...)
			if d.opts.ErrorSink != "" && u.Kind != "delivery_invalid" {
				emitted = append(emitted, Update{
					UpdateID:    u.UpdateID + ":delivery_invalid",
					ToAgentID:   d.opts.ErrorSink,
					FromAgentID: agentID,
					Kind:        "delivery_invalid",
					Content:     u.UpdateID,
					CreatedAt:   time.Now().UTC(),
				})
			}
			incorporated = append(incorporated, u.UpdateID)
			log.Printf("dispatcher: durable-invalid %s/%s cause=%v", agentID, u.UpdateID, herr)
			continue
		}
		// A handler deferral (ErrDeferUnprocessed) waits for an out-of-band
		// wake: back it off by not_before and roll back the attempt so it
		// neither hot-loops nor consumes the poison budget. defer_count bounds
		// the wait; a deferral that outlives MaxDeferrals is a live-lock and
		// is poisoned rather than waited on forever.
		if errors.Is(herr, ErrDeferUnprocessed) {
			// Escalate on the monotonic defer_count, not the delivery attempt:
			// DeferUpdate rolls the attempt back, so `attempts` stays ~1 and
			// would pin every deferral at the 500ms floor (the live-lock churn
			// seen in `deferrals=N` that never backs off). Pass the backoff
			// func so the log applies it to the post-increment defer_count.
			n, derr := d.log.DeferUpdate(ctx, agentID, u.UpdateID, func(deferCount int) time.Time {
				return time.Now().UTC().Add(deferralBackoff(deferCount))
			})
			if derr != nil {
				failed = storeFailure{call: "defer", updateID: u.UpdateID, err: derr}
				break
			}
			if d.opts.MaxDeferrals > 0 && n > d.opts.MaxDeferrals && d.opts.ErrorSink != "" && u.Kind != "delivery_failed" {
				emitted = append(emitted, Update{
					UpdateID:    u.UpdateID + ":delivery_failed",
					ToAgentID:   d.opts.ErrorSink,
					FromAgentID: agentID,
					Kind:        "delivery_failed",
					Content:     u.UpdateID,
					CreatedAt:   time.Now().UTC(),
				})
				incorporated = append(incorporated, u.UpdateID)
				log.Printf("dispatcher: poison %s/%s after %d deferrals -> %s cause=%v", agentID, u.UpdateID, n, d.opts.ErrorSink, herr)
				continue
			}
			if len(evEmitted) > 0 {
				// The deferred event's emissions die with this activation —
				// the event re-fires and the handler re-emits them (dedup on
				// update_id). Log the discard so a stranded downstream
				// obligation is attributable from the console instead of
				// being indistinguishable from a silent loss.
				ids := make([]string, 0, len(evEmitted))
				for _, e := range evEmitted {
					ids = append(ids, e.UpdateID)
				}
				log.Printf("dispatcher: deferred %s/%s discards %d emitted update(s) ids=%v", agentID, u.UpdateID, len(evEmitted), ids)
			}
			log.Printf("dispatcher: deferred %s/%s deferrals=%d cause=%v", agentID, u.UpdateID, n, herr)
			break
		}
		if herr != nil {
			// At-least-once: leave unprocessed; the dispatcher retries.
			// attempts already counts this delivery; >= poisons on the last
			// allowed attempt.
			if d.opts.MaxAttempts > 0 && attempts >= d.opts.MaxAttempts && d.opts.ErrorSink != "" && u.Kind != "delivery_failed" {
				// Poison event: emit delivery_failed to the error sink and
				// incorporate the poisoned event so it stops re-firing. Do NOT
				// fold the failed handler's memory — it is unreliable.
				emitted = append(emitted, Update{
					UpdateID:    u.UpdateID + ":delivery_failed",
					ToAgentID:   d.opts.ErrorSink,
					FromAgentID: agentID,
					Kind:        "delivery_failed",
					Content:     u.UpdateID,
					CreatedAt:   time.Now().UTC(),
				})
				incorporated = append(incorporated, u.UpdateID)
				log.Printf("dispatcher: poison %s/%s after %d attempts -> %s cause=%v", agentID, u.UpdateID, attempts, d.opts.ErrorSink, herr)
				continue
			}
			log.Printf("dispatcher: handle %s/%s: %v", agentID, u.UpdateID, herr)
			// Tape order among eligible events: stop at the first failure so
			// a later event is not incorporated past an unprocessed earlier
			// one. The failed event's emissions were already discarded.
			// The whole mailbox waits out the backoff, so order holds.
			d.holdAfterFailure(agentID, u.UpdateID, attempts)
			break
		}
		emitted = append(emitted, evEmitted...)
		memory = newMemory
		incorporated = append(incorporated, u.UpdateID)
	}
	if len(incorporated) == 0 && len(emitted) == 0 {
		return
	}

	if _, err := d.log.Commit(ctx, agentID, epoch, emitted, incorporated, memory); err != nil {
		if err == ErrEpochConflict {
			// Stale activation: discard; the dispatcher re-fires from the new
			// head on the next projection read. The buffered emissions die
			// with it — log the drop so a lost wake is attributable; this
			// path is otherwise silent and indistinguishable from a missing
			// send.
			ids := make([]string, 0, len(emitted))
			for _, e := range emitted {
				ids = append(ids, e.UpdateID)
			}
			log.Printf("dispatcher: commit %s epoch conflict: discards %d emitted + %d incorporated update(s) emitted_ids=%v", agentID, len(emitted), len(incorporated), ids)
			stale = true
			return
		}
		failed = storeFailure{call: "commit", err: err}
	}
}

// Stop halts the dispatcher loop and waits for it to exit, then waits for
// every in-flight activation to finish or fail its fenced commit. No
// activation is orphaned: a restart cannot overlap a still-running handler.
func (d *Dispatcher) Stop() {
	d.mu.Lock()
	if !d.stopped {
		d.stopped = true
		close(d.stop)
	}
	started := d.started
	d.mu.Unlock()
	// done closes only when Run returns; if Run was never launched (an adapter
	// constructed but never StartKernel'd), waiting on it would deadlock.
	if started {
		<-d.done
	}
	d.wg.Wait()
}

// safeHandleUpdate converts a handler panic into an ordinary handler error so
// the activation's retry/poison accounting still runs (a panic is not a free
// pass around RecordAttempt). It reports the panic to OnActorFailure, then
// returns an error so the event stays unprocessed and is retried — and a
// chronically panicking handler is eventually routed to the error sink rather
// than re-firing in a tight loop.
func (d *Dispatcher) safeHandleUpdate(ctx context.Context, agentID string, u Update, memory []byte) (next []byte, err error) {
	defer func() {
		if rv := recover(); rv != nil {
			err = fmt.Errorf("actor %s panic: %v", agentID, rv)
			log.Printf("dispatcher: %v\n%s", err, debug.Stack())
			if d.opts.OnActorFailure != nil {
				d.opts.OnActorFailure(agentID, err)
			}
		}
	}()
	return d.handler.HandleUpdate(ctx, agentID, u, memory)
}

// logActivationWait logs an activation whose oldest due update waited
// activationWaitLogAfter or more since it was due, with the slots in use and
// the due-agent count, so a slow wake shows whether slots or order held it.
// It also names why the agent was skipped before this activation (cause,
// how long, who held it) and which kinds were queued, so a serial-fence wait
// is told from a full slot table or a retry backoff.
func (d *Dispatcher) logActivationWait(agentID string, pending []Update) {
	if line, ok := d.activationWaitLine(agentID, pending, time.Now()); ok {
		log.Print(line)
	}
}

// activationWaitLine is the wait line for an activation starting now, or
// false when it did not wait long enough. It consumes the agent's skip note.
func (d *Dispatcher) activationWaitLine(agentID string, pending []Update, now time.Time) (string, bool) {
	d.mu.Lock()
	note, skipped := d.skips[agentID]
	delete(d.skips, agentID)
	d.mu.Unlock()
	var oldest time.Time
	for _, u := range pending {
		due := u.CreatedAt
		if u.NotBefore.After(due) {
			due = u.NotBefore
		}
		if due.After(now) {
			continue
		}
		if oldest.IsZero() || due.Before(oldest) {
			oldest = due
		}
	}
	if oldest.IsZero() || now.Sub(oldest) < activationWaitLogAfter {
		return "", false
	}
	lane := d.laneOf(agentID)
	d.mu.Lock()
	limit := d.slots
	if lane >= 0 {
		limit = max(d.opts.Lanes[lane].MaxConcurrent, 1)
	}
	slots, due := d.runningInLocked(lane), d.dueAgents
	var holders string
	if skipped && note.cause == skipCauseNoRoom {
		holders = d.laneHoldersLocked(lane, now)
	}
	d.mu.Unlock()
	cause := "none"
	if skipped {
		cause = fmt.Sprintf("%s skipped_for=%s", note.cause, now.Sub(note.since).Round(time.Second))
		if !note.holderStarted.IsZero() {
			cause += fmt.Sprintf(" holder_for=%s", now.Sub(note.holderStarted).Round(time.Second))
		}
		if holders != "" {
			cause += " holders=" + holders
		}
	}
	return fmt.Sprintf("dispatcher: activation wait agent=%s waited=%s updates=%d slots=%d/%d due_agents=%d cause=%s kinds=%s",
		actorLogName(agentID), now.Sub(oldest).Round(time.Second), len(pending), slots, limit, due, cause, queuedKinds(pending)), true
}

// laneHoldersLocked names the in-flight activations of a lane (-1: the shared
// slots), longest running first, at most laneHoldersShown of them, as
// "name(age),name(age),+N". A no-room wait line carries it so a full lane
// says who fills it (docs/problems/management-task-queue-backlog-2026-12-20.md:
// the task lane held 7.9 of 8 slots while about 3.8 tasks were open).
// Observation only. Callers hold d.mu.
func (d *Dispatcher) laneHoldersLocked(lane int, now time.Time) string {
	type holder struct {
		name    string
		started time.Time
	}
	var held []holder
	for id, started := range d.running {
		if d.laneOf(id) == lane {
			held = append(held, holder{actorLogName(id), started})
		}
	}
	sort.Slice(held, func(i, j int) bool {
		if !held[i].started.Equal(held[j].started) {
			return held[i].started.Before(held[j].started)
		}
		return held[i].name < held[j].name
	})
	var parts []string
	for i, h := range held {
		if i == laneHoldersShown {
			parts = append(parts, fmt.Sprintf("+%d", len(held)-laneHoldersShown))
			break
		}
		parts = append(parts, fmt.Sprintf("%s(%s)", h.name, now.Sub(h.started).Round(time.Second)))
	}
	return strings.Join(parts, ",")
}

// laneHoldersShown bounds the holders a wait line names.
const laneHoldersShown = 8

// queuedKinds counts the pending updates by kind, most first, at most four
// kinds: "inbox_record:3,coagent_result:1".
func queuedKinds(pending []Update) string {
	counts := map[string]int{}
	for _, u := range pending {
		counts[u.Kind]++
	}
	kinds := make([]string, 0, len(counts))
	for k := range counts {
		kinds = append(kinds, k)
	}
	sort.Slice(kinds, func(i, j int) bool {
		if counts[kinds[i]] != counts[kinds[j]] {
			return counts[kinds[i]] > counts[kinds[j]]
		}
		return kinds[i] < kinds[j]
	})
	more := 0
	if len(kinds) > 4 {
		more = len(kinds) - 4
		kinds = kinds[:4]
	}
	parts := make([]string, 0, len(kinds)+1)
	for _, k := range kinds {
		parts = append(parts, fmt.Sprintf("%s:%d", k, counts[k]))
	}
	if more > 0 {
		parts = append(parts, fmt.Sprintf("+%d", more))
	}
	return strings.Join(parts, ",")
}

// actorLogName is a scoped actor id's last segment (owner and computer are
// the computer's own).
func actorLogName(agentID string) string {
	for i := len(agentID) - 1; i >= 0; i-- {
		if agentID[i] == 0 {
			return agentID[i+1:]
		}
	}
	return agentID
}
