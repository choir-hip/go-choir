package agentcore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Capture Router crash-durability recovery (Slice 3 cutover, K22 TE1).
//
// Every routed capture arrival commits a durable pending-route record in
// capture-router:<owner> in the same atomic inbox batch as the arrival itself
// (capture_arrival.go). Live routing still runs on the event-layer flush; this
// periodic background sweep drains pending-route records that a crash left
// before the flush or the router wrote a terminal disposition (open/feed/
// attach_quiet/park/search_1source). It is strictly asynchronous: started by
// Runtime.Start with a first tick one interval later, gated off while
// bootInProgress is true, bounded per tick, and it never resumes an LLM turn
// or re-dispatches a corroboration search claim (Law L6). Events that no
// post-cutover arrival registered are never touched, so pre-cutover history
// is never retroactively routed.
//
// Recovery reads one bounded page from the persisted cursor (never a
// full-inbox scan), hydrates every pending capture's authoritative metadata
// and verifies its labels fail-closed BEFORE any Jev judgment, batches all
// verified captures of the tick into ONE event-resolution call, routes those
// events once, and advances the cursor only over the contiguous settled prefix.
// A poison record (permanently unreadable/malformed or repeatedly unsettled)
// is retried boundedly and then parked fail-closed durably, so it can never
// wedge the cursor or starve later good captures. The per-owner router guard
// skips a tick while live routing is in flight. Its own routing has the same
// per-search deadline and search slice. Stop cancels the in-flight pass immediately.

const (
	captureRouterInboxPrefix = "capture-router:"
	// captureRouterRecoveryInterval is the wait before the first and between
	// background recovery ticks. Vars so tests can shorten them.
	captureRouterRecoveryInterval = 60 * time.Second
	// captureRouterSweepRecordBatch bounds the inbox page read per owner per
	// tick; captureRouterSweepCaptureBatch bounds captures hydrated and sent
	// to the single event-resolution call per owner per tick. Both are bounds
	// on one background pass, never a call quota or a feature switch.
	captureRouterSweepRecordBatch  = 8
	captureRouterSweepCaptureBatch = 8
	// captureRouterPoisonRetryLimit bounds retries for a pending capture whose
	// authoritative metadata cannot currently be read or that stays unsettled
	// after routing; past this bound the capture is parked fail-closed durably
	// so a poison record can never block later records from recovering.
	captureRouterPoisonRetryLimit = 3
)

// captureRouterRecoveryTickTimeout bounds one background recovery tick so a
// slow store read or judge call can never hold the owner's router guard (and
// starve live event-layer flushes) indefinitely. Var so tests can shorten it.
var captureRouterRecoveryTickTimeout = 3 * time.Minute

type captureRouterSweepState struct {
	mu       sync.Mutex
	stop     chan struct{}
	cancel   context.CancelFunc
	interval time.Duration
}

func captureRouterInbox(ownerID string) string {
	return captureRouterInboxPrefix + strings.TrimSpace(ownerID)
}

func captureRoutePendingRecordID(arrivalRecordID string) string {
	return "capture-route-pending:" + strings.TrimSpace(arrivalRecordID)
}

// knownCaptureRouterOwners lists the owners on this computer whose pending
// capture-router inbox may need draining: the same owners the world-machine
// sweeps know, plus the configured owner when no schedule names it yet.
func (rt *Runtime) knownCaptureRouterOwners(ctx context.Context) []string {
	if rt == nil || rt.store == nil {
		return nil
	}
	set := map[string]struct{}{}
	add := func(id string) {
		if id = strings.TrimSpace(id); id != "" {
			set[id] = struct{}{}
		}
	}
	for _, id := range rt.knownWorldMachineOwners(ctx) {
		add(id)
	}
	add(os.Getenv("CHOIR_OWNER_ID"))
	if len(set) == 0 {
		return nil
	}
	owners := make([]string, 0, len(set))
	for id := range set {
		owners = append(owners, id)
	}
	sort.Strings(owners)
	return owners
}

// startCaptureRouterRecoverySweep starts the periodic background drain. It
// never runs synchronously in Start: the first tick is one interval later, and
// the pass is skipped while bootInProgress is true. Stop cancels the in-flight
// pass context immediately (not only the timer wait) so a recovery Jev or
// search deadline never holds shutdown open.
func (rt *Runtime) startCaptureRouterRecoverySweep(ctx context.Context) {
	if rt == nil || rt.store == nil {
		return
	}
	rt.captureRouterSweep.mu.Lock()
	if rt.captureRouterSweep.stop != nil {
		rt.captureRouterSweep.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	runCtx, cancel := context.WithCancel(ctx)
	rt.captureRouterSweep.stop = stop
	rt.captureRouterSweep.cancel = cancel
	interval := rt.captureRouterSweep.interval
	if interval <= 0 {
		interval = captureRouterRecoveryInterval
	}
	rt.captureRouterSweep.mu.Unlock()

	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		defer cancel()
		for {
			timer := time.NewTimer(interval)
			select {
			case <-stop:
				timer.Stop()
				return
			case <-runCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if rt.bootInProgress.Load() {
				continue
			}
			err := func() error {
				tickCtx, cancel := context.WithTimeout(runCtx, captureRouterRecoveryTickTimeout)
				defer cancel()
				_, err := rt.sweepCaptureRouterPending(tickCtx)
				return err
			}()
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("capture router recovery: sweep error: %v", err)
			}
		}
	}()
}

func (rt *Runtime) stopCaptureRouterRecoverySweep() {
	if rt == nil {
		return
	}
	rt.captureRouterSweep.mu.Lock()
	stop := rt.captureRouterSweep.stop
	cancel := rt.captureRouterSweep.cancel
	rt.captureRouterSweep.stop = nil
	rt.captureRouterSweep.cancel = nil
	rt.captureRouterSweep.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if stop != nil {
		close(stop)
	}
}

// sweepCaptureRouterPending drains pending-route records for every known owner
// on this computer, bounded per owner per tick.
func (rt *Runtime) sweepCaptureRouterPending(ctx context.Context) (int, error) {
	if rt == nil || rt.store == nil {
		return 0, nil
	}
	computerID := strings.TrimSpace(rt.TextureComputerID())
	if computerID == "" {
		return 0, nil
	}
	total := 0
	var firstErr error
	for _, ownerID := range rt.knownCaptureRouterOwners(ctx) {
		if err := ctx.Err(); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		n, err := rt.sweepCaptureRouterPendingOwner(ctx, ownerID, computerID)
		total += n
		if err != nil {
			if firstErr == nil && !errors.Is(err, context.Canceled) {
				firstErr = err
			}
			continue
		}
	}
	return total, firstErr
}

func captureRouteCaptureParkDecisionID(captureID string) string {
	return "capture-route-park:" + captureRouterHash("capture-park", strings.TrimSpace(captureID))
}

// captureRouteCaptureParked reports whether a capture has a durable
// fail-closed park outcome (written by the recovery sweep for an unreadable,
// malformed, unverified/private, or persistently unsettled pending capture).
func (rt *Runtime) captureRouteCaptureParked(ctx context.Context, ownerID, computerID, captureID string) (bool, error) {
	captureID = strings.TrimSpace(captureID)
	if captureID == "" {
		return true, nil
	}
	recordID := learningRecordID(captureRouteCaptureParkDecisionID(captureID), types.LearningStrokeOutcome)
	rec, err := rt.store.GetCommitmentRecord(ctx, ownerID, computerID, recordID)
	if err != nil {
		return false, err
	}
	if rec == nil || rec.Learning == nil {
		return false, nil
	}
	lr := rec.Learning
	if lr.Action != captureRoutePark || strings.TrimSpace(lr.SubjectRef) != "capture:"+captureID {
		return false, nil
	}
	return routerOutcomeTerminal(lr), nil
}

// parkRecoveryCapture writes the durable fail-closed park forecast/outcome for
// a capture that cannot be routed safely. It is idempotent (appendLearningRecord
// replays by deterministic record id) and OriginRank 0 keeps it out of the
// spontaneous-corroboration p0 trial counts.
func (rt *Runtime) parkRecoveryCapture(ctx context.Context, ownerID, computerID, captureID, reason string) error {
	captureID = strings.TrimSpace(captureID)
	if captureID == "" {
		return nil
	}
	if parked, err := rt.captureRouteCaptureParked(ctx, ownerID, computerID, captureID); err != nil {
		return err
	} else if parked {
		rt.clearCaptureRecoveryAttempt(ownerID, computerID, captureID)
		return nil
	}
	decisionID := captureRouteCaptureParkDecisionID(captureID)
	forecast := LearningRecord{
		Version: types.LearningVersion, DecisionID: decisionID, Stroke: types.LearningStrokeForecast,
		Desk: "capture_desk", SubjectRef: "capture:" + captureID, Action: captureRoutePark,
		PolicyRev: captureRouterPolicyRev, EvidenceRefs: []string{captureID},
		Forecast: &LearningForecast{
			Action: captureRoutePark, Probability: 0,
			Summary: "capture recovery fail-closed park",
		},
	}
	if err := rt.appendLearningRecord(ctx, ownerID, computerID, forecast); err != nil {
		return fmt.Errorf("park capture %s forecast: %w", captureID, err)
	}
	outcome := LearningRecord{
		Version: types.LearningVersion, DecisionID: decisionID,
		ParentID: learningRecordID(decisionID, types.LearningStrokeForecast),
		Stroke:   types.LearningStrokeOutcome, Desk: "capture_desk",
		SubjectRef: "capture:" + captureID, Action: captureRoutePark,
		PolicyRev: captureRouterPolicyRev, EvidenceRefs: []string{captureID},
		Outcome: &LearningOutcome{
			Verdict: captureRoutePark, Success: true,
			Summary: "parked fail-closed: " + strings.TrimSpace(reason),
		},
	}
	if err := rt.appendLearningRecord(ctx, ownerID, computerID, outcome); err != nil {
		return fmt.Errorf("park capture %s outcome: %w", captureID, err)
	}
	rt.clearCaptureRecoveryAttempt(ownerID, computerID, captureID)
	return nil
}

func captureRecoveryAttemptKey(ownerID, computerID, captureID string) string {
	return strings.TrimSpace(ownerID) + "\x00" + strings.TrimSpace(computerID) + "\x00" + strings.TrimSpace(captureID)
}

func (rt *Runtime) noteCaptureRecoveryAttempt(ownerID, computerID, captureID string) int {
	key := captureRecoveryAttemptKey(ownerID, computerID, captureID)
	rt.captureRecoveryMu.Lock()
	defer rt.captureRecoveryMu.Unlock()
	if rt.captureRecoveryAttempts == nil {
		rt.captureRecoveryAttempts = map[string]int{}
	}
	rt.captureRecoveryAttempts[key]++
	return rt.captureRecoveryAttempts[key]
}

func (rt *Runtime) clearCaptureRecoveryAttempt(ownerID, computerID, captureID string) {
	key := captureRecoveryAttemptKey(ownerID, computerID, captureID)
	rt.captureRecoveryMu.Lock()
	defer rt.captureRecoveryMu.Unlock()
	delete(rt.captureRecoveryAttempts, key)
}

// captureRouteCaptureSettled reports whether a capture has reached a terminal
// disposition: a durable recovery fail-closed park, an open/feed/decline
// CaptureDisposition, or a terminal Capture Router LearningRecord outcome for
// its event generation (quiet, park, search_1source, open or feed).
func (rt *Runtime) captureRouteCaptureSettled(ctx context.Context, ownerID, computerID, captureID string) (bool, error) {
	settled, _, _, err := rt.captureRouteCaptureStatus(ctx, ownerID, computerID, captureID)
	return settled, err
}

// captureRouteCaptureStatus is captureRouteCaptureSettled plus the capture's
// membership when one exists, so callers that need both do one membership
// lookup instead of two.
func (rt *Runtime) captureRouteCaptureStatus(ctx context.Context, ownerID, computerID, captureID string) (settled bool, m store.EventMembership, hasMembership bool, err error) {
	captureID = strings.TrimSpace(captureID)
	if captureID == "" {
		return true, store.EventMembership{}, false, nil
	}
	parked, err := rt.captureRouteCaptureParked(ctx, ownerID, computerID, captureID)
	if err != nil {
		return false, store.EventMembership{}, false, err
	}
	if parked {
		return true, store.EventMembership{}, false, nil
	}
	disp, found, err := rt.store.CaptureDispositionOf(objectgraph.WithCustodianReader(ctx, "choir.capture_disposition"), ownerID, computerID, captureID)
	if err != nil {
		return false, store.EventMembership{}, false, err
	}
	if found && strings.TrimSpace(disp.Kind) != "" {
		return true, store.EventMembership{}, false, nil
	}
	m, ok, err := rt.store.EventMembershipOf(withKindReader(ctx, "choir.event_membership"), ownerID, computerID, captureID)
	if err != nil {
		return false, store.EventMembership{}, false, err
	}
	if !ok || strings.TrimSpace(m.EventID) == "" {
		return false, m, ok, nil
	}
	view, ok, err := rt.captureRouterEventView(ctx, ownerID, computerID, m.EventID)
	if err != nil || !ok {
		return false, m, true, err
	}
	return rt.routerEventDispositionTerminal(ctx, ownerID, computerID, view), m, true, nil
}

// captureRouterEventView returns the current event generation view from the
// event layer's store-backed index.
func (rt *Runtime) captureRouterEventView(ctx context.Context, ownerID, computerID, eventID string) (eventShadowView, bool, error) {
	idx := rt.eventIndexFor(ownerID, computerID)
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if err := idx.loadLocked(ctx, rt.store, ownerID, computerID); err != nil {
		return eventShadowView{}, false, err
	}
	v := idx.events[strings.TrimSpace(eventID)]
	if v == nil {
		return eventShadowView{}, false, nil
	}
	return eventViewShadow(v.ev.EventID, v), true, nil
}

// recoveryCaptureHydration is the outcome of reading a pending capture's
// authoritative metadata from the capture store and verifying its visibility.
// OK is false with Retryable=false for permanent fail-closed cases (malformed
// metadata, unverified or owner-private labels, unusable title); Retryable is
// true when the store read itself failed and a bounded retry may succeed.
type recoveryCaptureHydration struct {
	Input     eventInput
	OK        bool
	Reason    string
	Retryable bool
}

// hydrateRecoveryCapture reads a pending capture's full metadata from the
// authoritative capture store and verifies its labels with the same strict
// checks as live routing BEFORE any event input is constructed or any Jev
// judgment can see its title. Unreadable metadata never fabricates an empty
// provenance input.
func (rt *Runtime) hydrateRecoveryCapture(ctx context.Context, pending *types.CaptureRoutePending, item types.CaptureArrival) recoveryCaptureHydration {
	id := strings.TrimSpace(item.CaptureID)
	if id == "" {
		return recoveryCaptureHydration{}
	}
	if rt == nil || rt.researchDeps == nil || rt.researchDeps.Captures == nil {
		return recoveryCaptureHydration{Reason: "capture_store_unavailable", Retryable: false}
	}
	callCtx, cancel := context.WithTimeout(ctx, eventPeerMetaTimeout)
	defer cancel()
	raw, err := rt.researchDeps.Captures.ReadCapture(callCtx, id, 0, eventPeerLeadReadChars)
	if err != nil || len(raw) == 0 {
		if ctx.Err() != nil {
			return recoveryCaptureHydration{Reason: "context_canceled", Retryable: false}
		}
		reason := "capture_unreadable"
		if err != nil {
			reason += ": " + err.Error()
		}
		return recoveryCaptureHydration{Reason: reason, Retryable: true}
	}
	rec, ok := parseRouterCaptureRecord(raw)
	if !ok {
		return recoveryCaptureHydration{Reason: "capture_metadata_malformed", Retryable: false}
	}
	labels, verified := verifiedRouterCaptureLabels(rec)
	if !verified {
		return recoveryCaptureHydration{Reason: "capture_visibility_unknown:" + id, Retryable: false}
	}
	if labels.OwnerPrivate() {
		return recoveryCaptureHydration{Reason: "capture_owner_private:" + id, Retryable: false}
	}
	title := strings.TrimSpace(rec.Title)
	if title == "" {
		title = strings.TrimSpace(item.Title)
	}
	if title == "" {
		return recoveryCaptureHydration{Reason: "capture_unusable_title:" + id, Retryable: false}
	}
	url := firstNonEmpty(strings.TrimSpace(rec.URL), strings.TrimSpace(rec.CanonicalURL), strings.TrimSpace(item.URL))
	outlet := strings.TrimSpace(rec.Outlet)
	if outlet == "" && url != "" {
		outlet = strictPublisherKey(url, "")
	}
	// Prefer the body lead so a wire dateline there is never masked by a
	// generic summary; fall back to the stored summary when no lead exists.
	summary, lerr := routerCaptureLeadComplete(callCtx, rt.researchDeps.Captures, id, rec)
	if lerr != nil {
		if ctx.Err() != nil {
			return recoveryCaptureHydration{Reason: "context_canceled", Retryable: false}
		}
		return recoveryCaptureHydration{Reason: "capture_unreadable: " + lerr.Error(), Retryable: true}
	}
	if summary == "" {
		summary = strings.TrimSpace(rec.Summary)
	}
	sourceID := strings.TrimSpace(pending.SourceID)
	if sourceID == "" {
		sourceID = strings.TrimSpace(rec.SourceID)
	}
	at := parseEventCaptureTime(rec.PublishedAt, item.PublishedAt, rec.FetchedAt)
	if at.IsZero() {
		at = time.Now().UTC()
	}
	language := firstNonEmpty(strings.TrimSpace(rec.Language), strings.TrimSpace(item.Language))
	publishedAt := firstNonEmpty(strings.TrimSpace(rec.PublishedAt), strings.TrimSpace(item.PublishedAt))

	lineage := strings.TrimSpace(rec.SearchLineageID)
	discoveryKind := strings.TrimSpace(rec.DiscoveryKind)
	discovered := rec.SearchDiscovered || lineage != ""
	known := discovered || rec.SearchProvenanceKnown
	switch strings.ToLower(discoveryKind) {
	case "search", "web_search", "corroboration_search":
		discovered = true
		known = true
	case "natural", "rss", "feed", "poll", "source", "schedule":
		known = true
	}
	metadata, _ := captureSearchMetadata(lineage, discovered, known)
	if discoveryKind != "" || strings.TrimSpace(rec.SearchQuery) != "" {
		if metadata == nil {
			metadata = map[string]string{}
		}
		if discoveryKind != "" {
			metadata["discovery_kind"] = discoveryKind
		}
		if q := strings.TrimSpace(rec.SearchQuery); q != "" {
			metadata["search_query"] = q
		}
	}
	return recoveryCaptureHydration{
		OK: true,
		Input: eventInput{
			Item: sourcegraph.CapturedItem{
				CaptureID: id, Title: title, Summary: summary, Outlet: outlet, URL: url,
				Language: language, PublishedAt: publishedAt, Metadata: metadata,
			},
			SourceID:              sourceID,
			At:                    at,
			ArrivalRecordID:       strings.TrimSpace(pending.ArrivalRecordID),
			Research:              sourceID == sourcegraph.ReadSourceID,
			SearchProvenanceKnown: known,
		},
	}
}

func (rt *Runtime) sweepCaptureRouterPendingOwner(ctx context.Context, ownerID, computerID string) (progressed int, err error) {
	started := time.Now()
	recordsCount, handledCount, batchCount := 0, 0, 0
	defer func() {
		if recordsCount > 0 || err != nil {
			log.Printf("capture router recovery: owner=%s records=%d handled=%d batch=%d progressed=%d elapsed=%s err=%v",
				strings.TrimSpace(ownerID), recordsCount, handledCount, batchCount, progressed,
				time.Since(started).Round(time.Millisecond), err)
		}
	}()
	// Every recovery tick is bounded even when called directly without a
	// deadline, so it can never hold the router guard indefinitely.
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, captureRouterRecoveryTickTimeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	// Shared with live resolveEvents/routeTouchedEvents: if the live flush is
	// resolving (eventResolveMu, held even while its router guard is free) or a
	// routing pass or completion is running (routerGuard), skip the whole owner
	// this tick instead of reconciling an in-flight claim.
	resolving := rt.eventResolveMuFor(ownerID, computerID)
	if !resolving.TryLock() {
		return 0, nil
	}
	defer resolving.Unlock()
	guard := rt.routerGuardFor(ownerID, computerID)
	if !guard.TryLock() {
		return 0, nil
	}
	defer guard.Unlock()

	inbox := captureRouterInbox(ownerID)
	readCtx := withKernelReader(ctx)
	cursor, err := rt.store.ReaderCursor(readCtx, ownerID, computerID, learningSystemSender, inbox)
	if err != nil {
		return 0, err
	}
	head, err := rt.store.InboxHead(readCtx, ownerID, computerID, inbox)
	if err != nil {
		return 0, err
	}
	if head <= cursor {
		return 0, nil
	}
	// Bounded page: the next small run of inbox sequence numbers from the
	// cursor, never a full-inbox read.
	pageEnd := cursor + captureRouterSweepRecordBatch
	if pageEnd > head {
		pageEnd = head
	}
	records, err := rt.store.ListInboxRecords(readCtx, ownerID, computerID, inbox, cursor, pageEnd)
	if err != nil {
		return 0, err
	}
	if len(records) == 0 {
		return 0, nil
	}
	recordsCount = len(records)

	var batch []eventInput
	seenCapture := map[string]bool{}
	handledCaptureIDs := make([]string, 0, captureRouterSweepCaptureBatch)
	failureReason := map[string]string{}
	existingEventIDs := map[string]bool{}
	remaining := captureRouterSweepCaptureBatch

	for _, rec := range records {
		pending := rec.CaptureRoute
		if pending == nil || len(pending.Items) == 0 {
			continue
		}
		for _, item := range pending.Items {
			id := strings.TrimSpace(item.CaptureID)
			if id == "" {
				continue
			}
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			settled, m, has, err := rt.captureRouteCaptureStatus(ctx, ownerID, computerID, id)
			if err != nil {
				return 0, err
			}
			if settled || seenCapture[id] || remaining <= 0 {
				continue
			}
			seenCapture[id] = true
			// A capture that already has a membership but an unsettled event
			// generation (crash between membership write and routing) only
			// needs its event routed; don't re-judge it.
			handledCaptureIDs = append(handledCaptureIDs, id)
			handledCount = len(handledCaptureIDs)
			remaining--
			if has {
				if eid := strings.TrimSpace(m.EventID); eid != "" {
					existingEventIDs[eid] = true
				}
				continue
			}
			hydration := rt.hydrateRecoveryCapture(ctx, pending, item)
			if !hydration.OK {
				if err := ctx.Err(); err != nil {
					return 0, err
				}
				if hydration.Retryable {
					// Bounded retry: the post-routing retry accounting below
					// increments this capture's count exactly once per tick and
					// parks it fail-closed durably past the limit.
					failureReason[id] = hydration.Reason
					log.Printf("capture router recovery: capture %s unreadable: %s", id, hydration.Reason)
					continue
				}
				if err := rt.parkRecoveryCapture(ctx, ownerID, computerID, id, hydration.Reason); err != nil {
					log.Printf("capture router recovery: park capture %s: %v", id, err)
				}
				continue
			}
			batch = append(batch, hydration.Input)
			batchCount = len(batch)
		}
	}

	// ONE event-resolution call per sweep tick for all verified pending captures
	// in the bounded page; no ready-list pull outside the sweep budget, no
	// routing yet (we route all touched/pre-existing views once below).
	transientBatch := map[string]bool{}
	batchOutage := false
	if len(batch) > 0 {
		report, err := rt.resolveEventsForRecoveryLocked(ctx, ownerID, computerID, batch)
		if err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			batchOutage = true
			log.Printf("capture router recovery: resolve %d captures: %v", len(batch), err)
		}
		for _, in := range report.Retryable {
			if id := strings.TrimSpace(in.Item.CaptureID); id != "" {
				transientBatch[id] = true
			}
		}
		for eid := range report.Created {
			if eid = strings.TrimSpace(eid); eid != "" {
				existingEventIDs[eid] = true
			}
		}
	}

	// Route once for every event this tick's captures touch or still need
	// routing. routeTouchedEventsLocked skips already-terminal generations and
	// returns the ones it left for a later pass.
	var deferred map[string]bool
	if len(existingEventIDs) > 0 {
		ids := make([]string, 0, len(existingEventIDs))
		for id := range existingEventIDs {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		views := make([]eventShadowView, 0, len(ids))
		for _, eid := range ids {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			view, ok, err := rt.captureRouterEventView(ctx, ownerID, computerID, eid)
			if err != nil {
				return 0, err
			}
			if ok {
				views = append(views, view)
			}
		}
		if len(views) > 0 {
			deferred = rt.routeTouchedEventsLocked(ctx, ownerID, computerID, views)
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	// Bound retries for captures still unsettled after resolution/routing:
	// park fail-closed durably so a persistent poison cannot wedge the cursor.
	for _, id := range handledCaptureIDs {
		settled, m, has, err := rt.captureRouteCaptureStatus(ctx, ownerID, computerID, id)
		if err != nil {
			return 0, err
		}
		if settled {
			rt.clearCaptureRecoveryAttempt(ownerID, computerID, id)
			continue
		}
		// A whole-batch resolution outage (for example a transient Jev
		// failure) says nothing about this capture's health: do not spend its
		// per-capture poison-pill budget while the batch call is down.
		// Unreadable/malformed captures already have failureReason set and
		// still park after bounded retries.
		if failureReason[id] == "" && (batchOutage || transientBatch[id]) {
			continue
		}
		// An event whose search waits for a later pass is not a poison record.
		if failureReason[id] == "" && len(deferred) > 0 {
			if has && deferred[m.EventID] {
				continue
			}
		}
		attempts := rt.noteCaptureRecoveryAttempt(ownerID, computerID, id)
		if attempts >= captureRouterPoisonRetryLimit {
			reason := firstNonEmpty(failureReason[id], "persistent_unsettled")
			if err := rt.parkRecoveryCapture(ctx, ownerID, computerID, id, reason); err != nil {
				log.Printf("capture router recovery: park unsettled capture %s: %v", id, err)
			}
		}
	}

	// Advance the persisted cursor ONLY over the contiguous settled prefix.
	newCursor := cursor
	for _, rec := range records {
		if err := ctx.Err(); err != nil {
			return progressed, err
		}
		pending := rec.CaptureRoute
		if pending == nil || len(pending.Items) == 0 {
			newCursor = rec.InboxSeq
			progressed++
			continue
		}
		allSettled := true
		for _, item := range pending.Items {
			id := strings.TrimSpace(item.CaptureID)
			if id == "" {
				continue
			}
			settled, err := rt.captureRouteCaptureSettled(ctx, ownerID, computerID, id)
			if err != nil {
				return progressed, err
			}
			if !settled {
				allSettled = false
				break
			}
		}
		if !allSettled {
			break
		}
		newCursor = rec.InboxSeq
		progressed++
	}
	if newCursor > cursor {
		if err := rt.advanceCaptureRouterCursor(ctx, ownerID, computerID, inbox, cursor, newCursor); err != nil {
			return progressed, err
		}
	}
	return progressed, nil
}

// advanceCaptureRouterCursor moves the sweep's durable inbox cursor through
// the contiguous settled records. A crash between settling and advancing
// replays harmlessly because the terminal disposition is already durable.
func (rt *Runtime) advanceCaptureRouterCursor(ctx context.Context, ownerID, computerID, inbox string, from, to int64) error {
	if to <= from {
		return nil
	}
	req := types.CommitInboxRecordsRequest{
		OwnerID: ownerID, ComputerID: computerID,
		CommandID: fmt.Sprintf("capture-router-cursor:%s:%d:%d", inbox, from, to),
		Cursor: &types.InboxCursorAdvance{
			ReaderAgentID: learningSystemSender, Inbox: inbox,
			ExpectedSeq: from, Seq: to,
		},
	}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return err
	}
	req.CommandDigest = digest
	_, err = rt.store.CommitInboxRecords(withKernelWriter(ctx), req)
	if err != nil && !strings.Contains(err.Error(), "already committed") && !errors.Is(err, store.ErrLifecycleCommandConflict) {
		return fmt.Errorf("capture router recovery: advance cursor %d -> %d: %w", from, to, err)
	}
	return nil
}
