package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The single deterministic Capture Router (Slice 3). It consumes the events
// an event-layer flush touched and picks one action per event from pooled
// empirical Beta posteriors (p0, ps, pm, pd, pp):
//
//   - attach_quiet: already covered by a story with no material delta (no
//     wake; the forecast is still recorded so quiet events settle too);
//   - feed: an existing story plus material new evidence (one consolidated
//     Texture wake carrying the EvidencePacket delta);
//   - open: a new event with >= 2 independent Law L9 origins and material
//     scheduled evidence (opens Texture directly corpus-first, zero
//     management_task LLM call);
//   - search_1source: a promising event with one origin, or none and a post
//     that leads to it, with positive expected
//     uplift runs at most one host web search (zero LLM session), with a
//     durable pre-dispatch CorroborationAttempt (Law L6 at-most-once) and
//     search-discovered captures stamped search_lineage_id/search_discovered
//     so they flow back through Store B + event_layer and never trigger a
//     recursive search on that lineage;
//   - park: weak or repetitive single-origin events retained on the graph for
//     natural arrivals.

const (
	captureRouteOpen          = "open"
	captureRouteFeed          = "feed"
	captureRouteResearch      = "investigate"
	captureRouteAttachQuiet   = "attach_quiet"
	captureRouteSearch1Source = "search_1source"
	captureRoutePark          = "park"
)

// corroborationSearchCost is the host search cost term in the expected-uplift
// decision (not a call rate limit).
const corroborationSearchCost = 0.02

// Bounds sanctioned by AGENTS.md: the ready list is bounded to recent
// captures so a deploy never opens a historical backlog, and the one host
// search plus its page reads share a bounded deadline while stopping early
// once an independent new origin is captured.
const captureRouterReadyWindow = 24 * time.Hour

// corroborationSearchDeadline bounds the one host search plus page reads; a
// test may shorten it to prove the deadline is enforced.
var corroborationSearchDeadline = 20 * time.Second

var (
	// corroborationActionDeadline bounds all the outside I/O of one
	// search_1source action: the capture reads that build the query, then the
	// search and its page reads. The claim and the receipt are not under it.
	corroborationActionDeadline = 25 * time.Second
	// captureRouterSearchSlice is how long one routing pass goes on starting
	// searches. It is a yield, not a quota: what is left is queued for the next
	// pass, so the router guard frees and new arrivals are resolved.
	captureRouterSearchSlice = 45 * time.Second
)

// Host-authored constant objectives for router-minted Casts (A6: no
// model-written text reaches an OriginSystem Cast's Objective/MainPoint; any
// headline stays inside the capture-tainted EvidencePacket).
const (
	captureRouterOpenObjective = "Open a story from these corroborated captures."
	captureRouterFeedObjective = "Add these new corroborated captures to the story."
	captureRouterMainPoint     = "Corroborated captures from independent origins."
)

type routerPosteriors struct {
	P0 float64 `json:"p0"`
	Ps float64 `json:"ps"`
	Pm float64 `json:"pm"`
	Pd float64 `json:"pd"`
	Pp float64 `json:"pp"`
}

type captureRouteDecision struct {
	EventID         string
	Headline        string
	Action          string
	StoryDoc        string
	Origins         map[string]bool
	Members         []store.EventMembership
	CountedMembers  int
	DeltaCaptureIDs []string
	DeltaOrigins    int
	SearchLineageID string
	Posteriors      routerPosteriors
	ExpectedUplift  float64
	DecisionID      string
	Reason          string
	SourceID        string
	OriginRank      int
	LeadSeconds     float64
}

func captureRouterHash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// computeRouterPosteriors pools empirical Beta posteriors from the event and
// source evidence and the rolling learning summary. p0 is only spontaneous
// natural corroboration of 1-origin events (parked single-origin trials count
// negative until a second natural origin appears without search); search
// outcomes feed ps/pd and never contaminate p0.
func computeRouterPosteriors(view eventShadowView, counts routerPosteriorCounts) routerPosteriors {
	beta := func(a, b float64) float64 {
		if a <= 0 {
			a = 1
		}
		if b <= 0 {
			b = 1
		}
		return clamp01(a / (a + b))
	}
	p0Neg := counts.P0Trials - counts.P0OK
	if p0Neg < 0 {
		p0Neg = 0
	}
	searchMiss := counts.SearchN - counts.SearchOK
	if searchMiss < 0 {
		searchMiss = 0
	}
	p := routerPosteriors{
		P0: beta(1+float64(counts.P0OK), 2+float64(p0Neg)),
		Ps: beta(2+float64(counts.SearchOK), 2+float64(searchMiss)),
		Pm: beta(2+float64(counts.Material), 2+float64(counts.Quiet)),
		Pd: beta(2+float64(counts.Dup), 2+float64(counts.SearchOK)),
		Pp: beta(2+float64(counts.Material), 2+float64(counts.Quiet+counts.Dup)),
	}
	// Event & source evidence: a single origin carried by several duplicate
	// members is weak/repetitive; an event with real material gains is more
	// likely to publish. This adjusts the event's own pm/pp/pd, never the
	// spontaneous p0 rate.
	counted := 0
	searchDiscovered := 0
	for _, m := range view.Members {
		if m.Tentative {
			continue
		}
		if _, origin := eventMembershipCountedOrigin(m); origin != "" {
			counted++
			if m.SearchDiscovered || m.SearchLineageID != "" {
				searchDiscovered++
			}
		}
	}
	if counted > 1 && len(view.Origins) == 1 {
		p.Pd = clamp01(p.Pd + 0.35)
		p.Ps = clamp01(p.Ps - 0.30)
	}
	if lawL9Corroborated(view.Publishers, view.Origins) {
		p.Pm = clamp01(p.Pm + 0.20)
		p.Pp = clamp01(p.Pp + 0.15)
	}
	if searchDiscovered > 0 {
		p.Pd = clamp01(p.Pd + 0.15)
	}
	if strings.TrimSpace(view.Headline) == "" {
		p.Pm = clamp01(p.Pm - 0.25)
		p.Pp = clamp01(p.Pp - 0.25)
	}
	return p
}

// leadSearchPosterior is the learned chance that a lead's search finds the
// outlets a story needs.
func leadSearchPosterior(counts routerPosteriorCounts) float64 {
	return clamp01(float64(2+counts.LeadSearchOK) / float64(4+counts.LeadSearchN))
}

// corroborationSearchSatisfied reports whether the outlets a search found,
// with those view already has, are the number a story needs.
func corroborationSearchSatisfied(view eventShadowView, found map[string]bool) bool {
	return len(found) > 0 && len(view.Origins)+len(found) >= store.EventMinOrigins
}

func (p routerPosteriors) expectedSearchUplift() float64 {
	return (p.Ps-p.P0)*p.Pm*p.Pp - corroborationSearchCost
}

func eventLineageKey(view eventShadowView) string {
	if len(view.SearchLineages) > 0 {
		ls := append([]string(nil), view.SearchLineages...)
		sort.Strings(ls)
		return "search:" + strings.Join(ls, ",")
	}
	key := "event:" + strings.TrimSpace(view.EventID)
	if f := strings.TrimSpace(view.Follows); f != "" {
		key += "|follows:" + f
	}
	return key
}

const (
	corroborationPurposeCorroborate = "corroborate"
	// corroborationPurposeLead is the search of an event no counted outlet
	// has reported: a post led to it. It is its own attempt, so an outlet
	// that reports the event later still gets the event its search.
	corroborationPurposeLead = "lead"
)

// corroborationPurpose is why view would be searched.
func corroborationPurpose(view eventShadowView) string {
	if len(view.Origins) == 0 {
		return corroborationPurposeLead
	}
	return corroborationPurposeCorroborate
}

func corroborationAttemptID(purpose, lineage string) string {
	return "attempt:" + captureRouterHash(purpose, lineage)
}

func matchingAttempt(attempts []CorroborationAttempt, purpose, lineage, eventID string, searchLineages []string) (CorroborationAttempt, bool) {
	lineageSet := map[string]bool{}
	for _, l := range searchLineages {
		lineageSet[strings.TrimSpace(l)] = true
	}
	var found CorroborationAttempt
	ok := false
	for _, a := range attempts {
		if firstNonEmpty(a.Purpose, corroborationPurposeCorroborate) != purpose {
			continue
		}
		match := a.Lineage == lineage || (strings.TrimSpace(eventID) != "" && a.EventID == strings.TrimSpace(eventID)) ||
			(a.SearchLineageID != "" && lineageSet[a.SearchLineageID])
		if !match {
			continue
		}
		if !ok || a.State == types.CorroborationStateCompleted {
			found, ok = a, true
		}
	}
	return found, ok
}

type routerDispositionLookup struct {
	disp  types.CaptureDisposition
	found bool
	err   error
}

// prefetchRouterDispositions reads every member capture's disposition once
// across the pass, concurrently but bounded (the read pool serializes SQLite
// reads anyway; a handful of workers keeps one slow point read from gating
// every event in sequence). The routing decision itself stays sequential and
// still falls back to a direct read for any id not in the map.
func (rt *Runtime) prefetchRouterDispositions(ctx context.Context, ownerID, computerID string, views []eventShadowView) map[string]routerDispositionLookup {
	if rt == nil || rt.store == nil {
		return nil
	}
	seen := map[string]bool{}
	var ids []string
	for _, view := range views {
		for _, m := range view.Members {
			if m.Tentative {
				continue
			}
			id := strings.TrimSpace(m.CaptureID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	out := make(map[string]routerDispositionLookup, len(ids))
	var mu sync.Mutex
	jobs := make(chan string, len(ids))
	for _, id := range ids {
		jobs <- id
	}
	close(jobs)
	workers := min(8, len(ids))
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range jobs {
				if err := ctx.Err(); err != nil {
					mu.Lock()
					out[id] = routerDispositionLookup{err: err}
					mu.Unlock()
					continue
				}
				disp, found, err := rt.store.CaptureDispositionOf(objectgraph.WithCustodianReader(ctx, "choir.capture_disposition"), ownerID, computerID, id)
				mu.Lock()
				out[id] = routerDispositionLookup{disp: disp, found: found, err: err}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return out
}

func (rt *Runtime) evaluateCaptureRoute(ctx context.Context, ownerID, computerID string, view eventShadowView, counts routerPosteriorCounts, attempts []CorroborationAttempt, canSearch bool) (captureRouteDecision, error) {
	return rt.evaluateCaptureRouteWithDispositions(ctx, ownerID, computerID, view, counts, attempts, canSearch, nil)
}

func (rt *Runtime) evaluateCaptureRouteWithDispositions(ctx context.Context, ownerID, computerID string, view eventShadowView, counts routerPosteriorCounts, attempts []CorroborationAttempt, canSearch bool, dispoCache map[string]routerDispositionLookup) (captureRouteDecision, error) {
	d := captureRouteDecision{
		EventID: view.EventID, Headline: strings.TrimSpace(view.Headline),
		Origins: view.Origins, Members: view.Members, CountedMembers: view.CountedMembers,
		Posteriors: computeRouterPosteriors(view, counts),
	}
	d.ExpectedUplift = d.Posteriors.expectedSearchUplift()
	if len(view.SearchLineages) > 0 {
		d.SearchLineageID = view.SearchLineages[0]
	}
	dispo := map[string]string{}
	storySet := map[string]bool{}
	for _, m := range view.Members {
		id := strings.TrimSpace(m.CaptureID)
		if id == "" {
			continue
		}
		if _, done := dispo[id]; done {
			continue
		}
		var disp types.CaptureDisposition
		var found bool
		if lookup, ok := dispoCache[id]; ok {
			if lookup.err != nil {
				return d, lookup.err
			}
			disp, found = lookup.disp, lookup.found
		} else {
			var err error
			disp, found, err = rt.store.CaptureDispositionOf(objectgraph.WithCustodianReader(ctx, "choir.capture_disposition"), ownerID, computerID, id)
			if err != nil {
				return d, err
			}
		}
		if !found {
			continue
		}
		if (disp.Kind == types.DispositionOpen || disp.Kind == types.DispositionFeed) && deskmanifest.IsDocumentInbox(disp.Inbox) {
			doc := docOfStoryRef(disp.Inbox)
			dispo[id] = doc
			if doc != "" {
				storySet[doc] = true
			}
		}
	}
	story := ""
	if len(storySet) > 0 {
		stories := make([]string, 0, len(storySet))
		for doc := range storySet {
			stories = append(stories, doc)
		}
		sort.Strings(stories)
		story = stories[0]
	}
	// No member was disposed to a story: the event layer may have matched this
	// incident to one it already holds. Feed or attach there, never open anew.
	var held struct{ origins, publishers map[string]bool }
	if doc := strings.TrimSpace(view.MatchedStoryDoc); story == "" && doc != "" {
		ok, err := rt.storyMatchable(ctx, ownerID, computerID, doc)
		if err != nil {
			return d, err
		}
		if ok {
			held.origins, held.publishers, err = rt.storyKnownOrigins(ctx, ownerID, computerID, doc, map[string]routerCaptureMeta{})
			if err != nil {
				return d, err
			}
			story, d.Reason = doc, "story_match"
		}
	}
	if story != "" {
		storyOrigins := map[string]bool{}
		candidateOrigins := map[string]bool{}
		var delta []string
		seenDelta := map[string]bool{}
		for _, m := range view.Members {
			id := strings.TrimSpace(m.CaptureID)
			publisher, origin := eventMembershipCountedOrigin(m)
			if origin == "" {
				continue
			}
			if dispo[id] == story {
				storyOrigins[origin] = true
			}
			if m.Research && strings.TrimSpace(m.SourceDocID) == story {
				continue
			}
			// A matched story already holds this wire or this outlet: it adds
			// no independent origin.
			if held.origins[strings.ToLower(origin)] || held.publishers[strings.ToLower(publisher)] {
				continue
			}
			candidateOrigins[origin] = true
			if !storyOrigins[origin] && !seenDelta[id] {
				seenDelta[id] = true
				delta = append(delta, id)
			}
		}
		newOrigins := 0
		for o := range candidateOrigins {
			if !storyOrigins[o] {
				newOrigins++
			}
		}
		sort.Strings(delta)
		d.StoryDoc, d.DeltaOrigins = story, newOrigins
		if newOrigins > 0 && len(delta) > 0 {
			d.Action, d.DeltaCaptureIDs = captureRouteResearch, delta
		} else {
			d.Action = captureRouteAttachQuiet
		}
		return d, nil
	}
	// hasScheduled: a scheduled source's own counted report. hasLead: a
	// scheduled capture that counts as no outlet (a social post, a link page).
	hasScheduled, hasLead := false, false
	for _, m := range view.Members {
		if m.Tentative || m.Research {
			continue
		}
		if _, origin := eventMembershipCountedOrigin(m); origin == "" {
			hasLead = true
		} else {
			hasScheduled = true
		}
	}
	total := len(view.Origins)
	// A lead counts as no origin (Law L9). It opens a story only when its own
	// search found the independent outlets the law asks for.
	if total >= store.EventMinOrigins && lawL9Corroborated(view.Publishers, view.Origins) &&
		(hasScheduled || hasLead && len(view.SearchLineages) > 0) {
		d.Action = captureRouteResearch
		return d, nil
	}
	// One counted report, or a lead with none, may search once; the rest
	// (research only, or outlets that are not independent) parks.
	if !(total == 1 && hasScheduled || total == 0 && hasLead) {
		d.Action = captureRoutePark
		d.Reason = "not_promising"
		return d, nil
	}
	if len(view.SearchLineages) > 0 {
		d.Action = captureRoutePark
		d.Reason = "search_lineage_loop_proof"
		return d, nil
	}
	lineage, purpose := eventLineageKey(view), corroborationPurpose(view)
	// An async corroboration search already in flight for this event/lineage
	// must not be dispatched again or marked indeterminate while it runs; the
	// worker completion wakes this deferred view once it is settled.
	if rt.corroborationSearchActive(ownerID, computerID, corroborationAttemptID(purpose, lineage)) {
		d.Action = captureRouteWaitSearch
		d.Reason = "corroboration_search_in_flight"
		return d, nil
	}
	if attempt, exists := matchingAttempt(attempts, purpose, lineage, view.EventID, view.SearchLineages); exists {
		if attempt.State == types.CorroborationStateClaimed {
			// Law L6: a claim with no receipt is indeterminate; never blindly
			// re-dispatch it. Mark it once so the tape carries the verdict.
			mark := attempt
			mark.State = types.CorroborationStateIndeterminate
			mark.Error = "crash or interruption after pre-dispatch claim with no receipt"
			_ = rt.appendCorroborationAttempt(ctx, ownerID, computerID, mark, "indeterminate")
		}
		d.Action = captureRoutePark
		d.Reason = "already_attempted:" + attempt.State
		return d, nil
	}
	if !canSearch {
		d.Action = captureRoutePark
		d.Reason = "search_unavailable_fail_closed"
		return d, nil
	}
	if purpose == corroborationPurposeLead {
		// Leads miss far more often than outlets' reports, so their record is
		// kept apart: neither may close the other's search.
		d.Posteriors.Ps = leadSearchPosterior(counts)
		d.ExpectedUplift = d.Posteriors.Ps*d.Posteriors.Pm*d.Posteriors.Pp - corroborationSearchCost
	}
	if d.ExpectedUplift <= 0 {
		d.Action = captureRoutePark
		d.Reason = "expected_uplift_not_positive"
		return d, nil
	}
	// A promising single-source event with positive expected uplift searches.
	attemptID := corroborationAttemptID(purpose, lineage)
	d.SearchLineageID = "search:" + attemptID
	d.Action = captureRouteSearch1Source
	d.DecisionID = "route:" + captureRouterHash(view.EventID, captureRouteSearch1Source, strings.Join(view.SearchLineages, ","), strings.Join(sortedMemberIDs(view.Members), ","))
	return d, nil
}

func sortedMemberIDs(members []store.EventMembership) []string {
	var ids []string
	seen := map[string]bool{}
	for _, m := range members {
		if m.Tentative {
			continue
		}
		if id := strings.TrimSpace(m.CaptureID); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func eventMembershipFingerprint(view eventShadowView) string {
	parts := append([]string{strings.TrimSpace(view.EventID)}, sortedMemberIDs(view.Members)...)
	return captureRouterHash(parts...)
}

// routerDecisionID is deterministic per event membership generation, so its
// outcome LearningRecord is the durable terminal routing disposition for that
// generation (a crash between membership write and routing finds it absent,
// while a settled generation is never routed again).
func routerDecisionID(view eventShadowView, d captureRouteDecision) string {
	_ = d
	return "route:" + captureRouterHash("event-generation", strings.TrimSpace(view.EventID), eventMembershipFingerprint(view))
}

func routerOutcomeTerminal(rec *LearningRecord) bool {
	if rec == nil || rec.Stroke != types.LearningStrokeOutcome || rec.Outcome == nil {
		return false
	}
	if rec.Outcome.Verdict == "error" || strings.TrimSpace(rec.Outcome.Error) != "" && rec.Action != captureRouteSearch1Source {
		return false
	}
	switch rec.Action {
	case captureRouteResearch, captureRouteOpen, captureRouteFeed, captureRouteAttachQuiet, captureRoutePark:
		return rec.Outcome.Success
	case captureRouteSearch1Source:
		// Completed or indeterminate search (receipt recorded, or the claim
		// is already known) is terminal; a failed claim write is not.
		return rec.Outcome.Verdict == captureRouteSearch1Source || rec.Outcome.Verdict == "already_attempted"
	}
	return false
}

func (rt *Runtime) routerEventDispositionTerminal(ctx context.Context, ownerID, computerID string, view eventShadowView) bool {
	if rt == nil || rt.store == nil || strings.TrimSpace(view.EventID) == "" {
		return false
	}
	decisionID := routerDecisionID(view, captureRouteDecision{})
	recordID := learningRecordID(decisionID, types.LearningStrokeOutcome)
	rec, err := rt.store.GetCommitmentRecord(ctx, ownerID, computerID, recordID)
	if err != nil || rec == nil || rec.Learning == nil {
		return false
	}
	if rec.Learning.SubjectRef != "event:"+view.EventID {
		return false
	}
	return routerOutcomeTerminal(rec.Learning)
}

// eventResolveMuFor returns the per-owner/computer mutex that serializes event
// resolution: a live flush holds it end to end and the recovery sweep only
// tries it. It comes before routerGuard (lock order at eventGuard).
func (rt *Runtime) eventResolveMuFor(ownerID, computerID string) *sync.Mutex {
	key := eventKey(strings.TrimSpace(ownerID), strings.TrimSpace(computerID))
	rt.routerGuardMu.Lock()
	defer rt.routerGuardMu.Unlock()
	if rt.eventResolveMus == nil {
		rt.eventResolveMus = map[string]*sync.Mutex{}
	}
	mu := rt.eventResolveMus[key]
	if mu == nil {
		mu = &sync.Mutex{}
		rt.eventResolveMus[key] = mu
	}
	return mu
}

// routerGuardFor returns the per-owner/computer mutex shared by live event
// flushes (resolveEvents / routeTouchedEvents) and the recovery sweep.
func (rt *Runtime) routerGuardFor(ownerID, computerID string) *sync.Mutex {
	key := eventKey(strings.TrimSpace(ownerID), strings.TrimSpace(computerID))
	rt.routerGuardMu.Lock()
	defer rt.routerGuardMu.Unlock()
	if rt.routerGuards == nil {
		rt.routerGuards = map[string]*sync.Mutex{}
	}
	guard := rt.routerGuards[key]
	if guard == nil {
		guard = &sync.Mutex{}
		rt.routerGuards[key] = guard
	}
	return guard
}

// routeTouchedEvents is the live entry point: it takes the owner's router
// guard for the whole routing pass so a concurrent recovery sweep skips the
// owner instead of reconciling an in-flight claim.
func (rt *Runtime) routeTouchedEvents(ctx context.Context, ownerID, computerID string, views []eventShadowView) {
	if rt == nil || rt.store == nil {
		return
	}
	guard := rt.routerGuardFor(ownerID, computerID)
	guard.Lock()
	defer guard.Unlock()
	rt.routeTouchedEventsLocked(ctx, ownerID, computerID, views)
}

// refreshRetryView replaces a retry-queued event view with the live index's
// current one, so a generation a later commit has superseded is never routed:
// a flush releases the router guard between Jev chunks, after committing the
// earlier chunk, and a corroboration completion may drain the retry queue then.
// The caller holds the router guard (guard before eventIndex.mu). ok is false
// when the index cannot be read; the view must then wait. An event the index
// does not hold cannot have a newer generation there, so the queued view stands.
func (rt *Runtime) refreshRetryView(ctx context.Context, ownerID, computerID string, queued eventShadowView) (eventShadowView, bool) {
	current, found, err := rt.captureRouterEventView(ctx, ownerID, computerID, queued.EventID)
	if err != nil {
		log.Printf("capture router: read current view event=%s; leaving it for a later flush: %v", queued.EventID, err)
		return queued, false
	}
	if !found {
		return queued, true
	}
	current.SearchTries = queued.SearchTries
	return current, true
}

// routesAsFirstPublish reports whether routing would open a first story for
// view. It asks the router's own decision, so a stale matched story, a
// research-only event and an unreadable disposition are treated exactly as the
// pass will treat them (the last is not promoted: routing leaves it unsettled).
// The prechecks are the open conditions, and keep the call off the
// single-origin path, which may write a corroboration mark.
func (rt *Runtime) routesAsFirstPublish(ctx context.Context, ownerID, computerID string, view eventShadowView, dispos map[string]routerDispositionLookup) bool {
	if len(view.Origins) < store.EventMinOrigins || !lawL9Corroborated(view.Publishers, view.Origins) {
		return false
	}
	d, err := rt.evaluateCaptureRouteWithDispositions(ctx, ownerID, computerID, view, routerPosteriorCounts{}, nil, false, dispos)
	return err == nil && (d.Action == captureRouteOpen || (d.Action == captureRouteResearch && d.StoryDoc == ""))
}

// orderFirstPublishes moves the events that would open a first story ahead of
// everything else, so their wakes reach Texture's lane before this pass's
// updates: most origins first, then longest waiting, then event id. It only
// reorders; every view is still acted on in the same pass, so updates are not
// starved.
func (rt *Runtime) orderFirstPublishes(ctx context.Context, ownerID, computerID string, views []eventShadowView, dispos map[string]routerDispositionLookup) {
	first := make(map[string]bool, len(views))
	for _, view := range views {
		first[view.EventID] = rt.routesAsFirstPublish(ctx, ownerID, computerID, view, dispos)
	}
	sort.SliceStable(views, func(i, j int) bool {
		a, b := views[i], views[j]
		af, bf := first[a.EventID], first[b.EventID]
		if af != bf || !af {
			return af && !bf
		}
		if len(a.Origins) != len(b.Origins) {
			return len(a.Origins) > len(b.Origins)
		}
		if !a.LastSeen.Equal(b.LastSeen) {
			return a.LastSeen.Before(b.LastSeen)
		}
		return a.EventID < b.EventID
	})
}

// routeTouchedEventsLocked is the sole active capture router driven by live
// event-layer flushes (touched events plus this process's in-memory retry
// queue from failed flushes). The caller holds the owner's router guard. It
// never runs at boot or reconciles pre-cutover historical events. It skips any event generation whose durable outcome
// disposition is already terminal, records the pre-action forecast (failing
// closed before any action when that write fails), gates capture-content
// actions on verified public capture metadata, acts, records the outcome, and
// refreshes the learning fold incrementally so later events in the same flush
// see the new counts and attempts.
//
// The pass acts on every non-search decision first, then searches, oldest
// first, for at most captureRouterSearchSlice (one is always tried). What is
// left goes back on the retry queue and its event ids are returned: they are
// waiting, not failing.
func (rt *Runtime) routeTouchedEventsLocked(ctx context.Context, ownerID, computerID string, views []eventShadowView) (deferred map[string]bool) {
	if rt == nil || rt.store == nil {
		return nil
	}
	// Finished corroboration searches first, so their captures and retries are
	// in hand before any candidate is looked at.
	if _, ingested := rt.applyCorroborationCompletionsLocked(ownerID, computerID); ingested {
		rt.flushEventQueue(ownerID, computerID)
	}
	retries := rt.takeCaptureRouteRetries(ownerID, computerID)
	combined := make([]eventShadowView, 0, len(views)+len(retries))
	seen := map[string]int{}
	for _, view := range views {
		id := strings.TrimSpace(view.EventID)
		if id == "" {
			continue
		}
		if at, ok := seen[id]; ok {
			combined[at] = view
			continue
		}
		seen[id] = len(combined)
		combined = append(combined, view)
	}
	retryIDs := make([]string, 0, len(retries))
	for id := range retries {
		retryIDs = append(retryIDs, id)
	}
	sort.Strings(retryIDs)
	for _, id := range retryIDs {
		if at, ok := seen[id]; ok {
			combined[at].SearchTries = max(combined[at].SearchTries, retries[id].SearchTries)
			continue
		}
		view, ok := rt.refreshRetryView(ctx, ownerID, computerID, retries[id])
		if !ok {
			rt.queueCaptureRouteRetry(ownerID, computerID, view)
			continue
		}
		seen[id] = len(combined)
		combined = append(combined, view)
	}
	if len(combined) == 0 {
		return nil
	}
	started := time.Now()
	requeue := func(views []eventShadowView) {
		for _, v := range views {
			rt.queueCaptureRouteRetry(ownerID, computerID, v)
		}
	}
	snapshot, err := rt.routerLearningSnapshot(ctx, ownerID, computerID)
	if err != nil {
		log.Printf("capture router: read learning fold; failing closed and retrying on a later flush: %v", err)
		requeue(combined)
		return nil
	}
	acted := map[string]int{}
	noteActed := func(action string) {
		acted[action]++
		rt.paperFunnel.eventsRouted.Add(1)
	}
	defer func() {
		log.Printf("capture router: pass events=%d investigate=%d open=%d feed=%d search=%d park=%d deferred=%d dur=%s",
			len(combined), acted[captureRouteResearch], acted[captureRouteOpen], acted[captureRouteFeed], acted[captureRouteSearch1Source], acted[captureRoutePark],
			len(deferred), time.Since(started).Round(time.Millisecond))
	}()
	canSearch := rt.searchClient() != nil
	metaCache := map[string]routerCaptureMeta{}
	dispoCache := rt.prefetchRouterDispositions(ctx, ownerID, computerID, combined)
	rt.orderFirstPublishes(ctx, ownerID, computerID, combined, dispoCache)
	localFold := rt.cloneRouterLearningFoldForBatch(ownerID, computerID, snapshot)
	type pendingRouterLearning struct {
		view     eventShadowView
		forecast LearningRecord
		outcome  LearningRecord
	}
	var pending []pendingRouterLearning
	// flushPending commits the batched forecast+outcome pairs of the
	// no-side-effect actions (park, attach_quiet) in one inbox commit. Those
	// actions have no external effect, so writing their pair atomically keeps
	// forecast-before-action and cuts the live store/tape write count from two
	// per parked event to one per batch. A rejected record leaves its event
	// queued for a later flush, as one-at-a-time writes did.
	flushPending := func() {
		if len(pending) == 0 {
			return
		}
		items := pending
		pending = nil
		var recs []LearningRecord
		var accepted []eventShadowView
		for _, item := range items {
			if strings.TrimSpace(item.forecast.DecisionID) == "" || strings.TrimSpace(item.outcome.DecisionID) == "" {
				continue
			}
			failed := false
			if rt.routerLearningWriteFail != nil {
				if err := rt.routerLearningWriteFail(learningRecordID(item.forecast.DecisionID, item.forecast.Stroke)); err != nil {
					log.Printf("capture router: forecast %s failed; action not performed: %v", item.forecast.DecisionID, err)
					later := item.view
					later.Fresh = false
					rt.queueCaptureRouteRetry(ownerID, computerID, later)
					failed = true
				} else if err := rt.routerLearningWriteFail(learningRecordID(item.outcome.DecisionID, item.outcome.Stroke)); err != nil {
					log.Printf("capture router: outcome %s not recorded: %v", item.outcome.DecisionID, err)
					later := item.view
					later.Fresh = false
					rt.queueCaptureRouteRetry(ownerID, computerID, later)
					failed = true
				}
			}
			if failed {
				continue
			}
			recs = append(recs, item.forecast, item.outcome)
			accepted = append(accepted, item.view)
		}
		if len(recs) == 0 {
			return
		}
		if err := rt.appendLearningRecords(ctx, ownerID, computerID, recs); err != nil {
			log.Printf("capture router: commit %d batched learning records failed; leaving %d events for a later flush: %v", len(recs), len(accepted), err)
			for _, view := range accepted {
				later := view
				later.Fresh = false
				rt.queueCaptureRouteRetry(ownerID, computerID, later)
			}
		}
	}
	refreshFold := func() {
		refreshed, rerr := rt.routerLearningSnapshot(ctx, ownerID, computerID)
		if rerr != nil {
			log.Printf("capture router: refresh learning fold failed; continuing with the committed copy: %v", rerr)
			return
		}
		snapshot = refreshed
		localFold = rt.cloneRouterLearningFoldForBatch(ownerID, computerID, snapshot)
	}
	flushAndRefresh := func() {
		flushPending()
		refreshFold()
	}
	// evaluate is false for a generation that needs nothing now: already
	// settled, or unreadable and queued again.
	evaluate := func(view eventShadowView) (captureRouteDecision, bool) {
		if strings.TrimSpace(view.EventID) == "" {
			return captureRouteDecision{}, false
		}
		// A fresh generation's membership was just written under this guard;
		// no outcome record can exist for it, so skip the write-pool point
		// read that a retried or recovered view still needs.
		if !view.Fresh && rt.routerEventDispositionTerminal(ctx, ownerID, computerID, view) {
			return captureRouteDecision{}, false
		}
		decision, derr := rt.evaluateCaptureRouteWithDispositions(ctx, ownerID, computerID, view, snapshot.counts, snapshot.attempts, canSearch, dispoCache)
		if derr != nil {
			log.Printf("capture router: read capture disposition event=%s; leaving generation unsettled for a later flush: %v", view.EventID, derr)
			rt.queueCaptureRouteRetry(ownerID, computerID, view)
			return captureRouteDecision{}, false
		}
		return decision, true
	}
	resolveSubbeat := routerSubbeatResolver(wmKernelContext(ctx), rt.store.WorldMachine(ownerID, computerID).ResolveSubbeat)
	// act performs one decision. It is false when the learning fold could not be
	// refreshed and the pass must end.
	// A search's caller hands act the worker slot it reserved; act releases it
	// unless a worker took it.
	act := func(view eventShadowView, decision captureRouteDecision, slot *corroborationReservation) bool {
		defer slot.release()
		// A search that cannot be made is queued behind the untried ones.
		later := view
		if decision.Action == captureRouteSearch1Source {
			later.SearchTries++
		}
		needsSideEffect := decision.Action == captureRouteResearch || decision.Action == captureRouteOpen || decision.Action == captureRouteFeed || decision.Action == captureRouteSearch1Source
		if needsSideEffect {
			// Commit batched park/attach_quiet outcomes before a side-effecting
			// action, so this action's own forecast sees the same committed
			// fold every later pass would see.
			flushAndRefresh()
			visible, reason, retryable := rt.routerViewVisibility(ctx, view, metaCache)
			if !visible {
				if retryable {
					log.Printf("capture router: capture visibility unknown event=%s reason=%s; leaving generation unsettled for a later flush", view.EventID, reason)
					rt.queueCaptureRouteRetry(ownerID, computerID, later)
					return true
				}
				decision.Action = captureRoutePark
				decision.Reason = reason
				decision.DeltaCaptureIDs = nil
				decision.StoryDoc = ""
				needsSideEffect = false
			} else if decision.Action == captureRouteSearch1Source && routerHasSettledMember(view) &&
				rt.corroborationSearchQuery(ctx, view, metaCache) == "" {
				// The members were just read and are public, so a retry would
				// find no words either. Parking settles this membership only;
				// a new member makes a new generation, which is routed again.
				decision.Action = captureRoutePark
				decision.Reason = routerParkNoSearchText
				decision.DeltaCaptureIDs = nil
				decision.StoryDoc = ""
				needsSideEffect = false
			}
		}
		decision.DecisionID = routerDecisionID(view, decision)
		decision.SourceID, decision.OriginRank, decision.LeadSeconds = routerDecisionTelemetry(decision)
		rt.logCaptureRoute(view, decision)
		rt.enqueueProjection(ownerID, computerID, view, decision.StoryDoc, metaCache)
		if !needsSideEffect {
			outcome := rt.performCaptureRoute(ctx, ownerID, computerID, view, decision, metaCache, resolveSubbeat)
			natural, discovered := viewOriginBreakdown(view)
			if outcome.NaturalOrigins == 0 && outcome.SearchDiscoveredOrigins == 0 {
				outcome.NaturalOrigins, outcome.SearchDiscoveredOrigins = natural, discovered
			}
			if outcome.NewOrigins == 0 {
				outcome.NewOrigins = natural + discovered
			}
			if outcome.Verdict == "error" {
				log.Printf("capture router: action %s event=%s failed; will retry on a later flush: %s", decision.Action, view.EventID, outcome.Error)
				rt.queueCaptureRouteRetry(ownerID, computerID, later)
				return true
			}
			noteActed(decision.Action)
			outcomeRec := routerOutcomeRecord(view, decision, outcome, 0)
			pending = append(pending, pendingRouterLearning{
				view: view, forecast: routerForecastRecord(view, decision), outcome: outcomeRec,
			})
			localFold.applyOutcome(outcomeRec)
			snapshot.counts = localFold.counts
			return true
		}
		if err := rt.recordRouterForecast(ctx, ownerID, computerID, view, decision); err != nil {
			log.Printf("capture router: forecast %s failed; action not performed: %v", decision.DecisionID, err)
			rt.queueCaptureRouteRetry(ownerID, computerID, later)
			return true
		}
		if decision.Action == captureRouteSearch1Source {
			// Decoupled corroboration: the durable claim and in-flight marker
			// are recorded here under the guard, then the 7-20s web search runs
			// on the worker pool after the guard is released. No outcome is
			// written here; the worker records the receipt and outcome.
			outcome, scheduled, terminal, serr := rt.scheduleCorroborationSearchLocked(ctx, ownerID, computerID, view, decision, metaCache, slot)
			if serr != nil {
				log.Printf("capture router: search event=%s not dispatched: %v", view.EventID, serr)
				rt.queueCaptureRouteRetry(ownerID, computerID, later)
				return true
			}
			if terminal {
				noteActed(decision.Action)
				if rerr := rt.recordRouterOutcome(ctx, ownerID, computerID, view, decision, outcome, 0); rerr != nil {
					log.Printf("capture router: outcome %s not recorded: %v", decision.DecisionID, rerr)
					later.Fresh = false
					rt.queueCaptureRouteRetry(ownerID, computerID, later)
					return true
				}
				refreshFold()
				return true
			}
			if scheduled {
				noteActed(decision.Action)
				refreshFold()
				return true
			}
			return true
		}
		actionStarted := time.Now()
		outcome := rt.performCaptureRoute(ctx, ownerID, computerID, view, decision, metaCache, resolveSubbeat)
		var callMs int64
		if decision.Action == captureRouteSearch1Source {
			callMs = time.Since(actionStarted).Milliseconds()
		}
		natural, discovered := viewOriginBreakdown(view)
		if outcome.NaturalOrigins == 0 && outcome.SearchDiscoveredOrigins == 0 {
			outcome.NaturalOrigins, outcome.SearchDiscoveredOrigins = natural, discovered
		}
		if outcome.NewOrigins == 0 && decision.Action != captureRouteSearch1Source {
			outcome.NewOrigins = natural + discovered
		}
		if outcome.Verdict == "error" {
			// Leave the generation without a terminal disposition so a later
			// live flush retries it (no failed outcome record blocks the
			// deterministic terminal disposition).
			log.Printf("capture router: action %s event=%s failed; will retry on a later flush: %s", decision.Action, view.EventID, outcome.Error)
			rt.queueCaptureRouteRetry(ownerID, computerID, later)
			return true
		}
		noteActed(decision.Action)
		if decision.Action == captureRouteSearch1Source {
			log.Printf("capture router: search done event=%s dur=%dms new_origins=%d", view.EventID, callMs, outcome.NewOrigins)
		}
		if err := rt.recordRouterOutcome(ctx, ownerID, computerID, view, decision, outcome, callMs); err != nil {
			log.Printf("capture router: outcome %s not recorded: %v", decision.DecisionID, err)
			later.Fresh = false
			rt.queueCaptureRouteRetry(ownerID, computerID, later)
			return true
		}
		refreshed, rerr := rt.routerLearningSnapshot(ctx, ownerID, computerID)
		if rerr != nil {
			log.Printf("capture router: refresh learning fold after %s failed; leaving later events for a later flush: %v", decision.DecisionID, rerr)
			return false
		}
		snapshot = refreshed
		localFold = rt.cloneRouterLearningFoldForBatch(ownerID, computerID, snapshot)
		return true
	}

	var searches []eventShadowView
	for i, view := range combined {
		decision, todo := evaluate(view)
		if !todo {
			continue
		}
		if decision.Action == captureRouteWaitSearch {
			rt.queueCaptureRouteRetry(ownerID, computerID, view)
			if deferred == nil {
				deferred = map[string]bool{}
			}
			deferred[view.EventID] = true
			continue
		}
		if decision.Action == captureRouteSearch1Source {
			searches = append(searches, view)
			continue
		}
		if !act(view, decision, nil) {
			flushPending()
			requeue(combined[i+1:])
			requeue(searches)
			return nil
		}
	}
	flushAndRefresh()
	sort.SliceStable(searches, func(i, j int) bool {
		a, b := searches[i], searches[j]
		if a.SearchTries != b.SearchTries {
			return a.SearchTries < b.SearchTries
		}
		return a.LastSeen.Before(b.LastSeen)
	})
	// An attempt that fails counts too, so a slow capture store cannot hold the
	// pass; it sorts behind the untried ones next time.
	searchStarted, tried := time.Now(), 0
	for i, view := range searches {
		if tried > 0 && time.Since(searchStarted) >= captureRouterSearchSlice {
			requeue(searches[i:])
			if deferred == nil {
				deferred = map[string]bool{}
			}
			for _, v := range searches[i:] {
				deferred[v.EventID] = true
			}
			break
		}
		// Evaluated again: the searches before it moved the counts.
		decision, todo := evaluate(view)
		if !todo {
			continue
		}
		if decision.Action == captureRouteWaitSearch {
			rt.queueCaptureRouteRetry(ownerID, computerID, view)
			if deferred == nil {
				deferred = map[string]bool{}
			}
			deferred[view.EventID] = true
			continue
		}
		var slot *corroborationReservation
		if decision.Action == captureRouteSearch1Source {
			// The slot comes before the visibility check and the durable
			// forecast. With none free, nothing is written for this or any
			// later search; they wait, in order, and none counts as tried.
			var free bool
			if slot, free = rt.reserveCorroborationSlot(ownerID, computerID); !free {
				requeue(searches[i:])
				if deferred == nil {
					deferred = map[string]bool{}
				}
				for _, v := range searches[i:] {
					deferred[v.EventID] = true
					rt.paperFunnel.recordSearchDeferred(v.EventID)
				}
				log.Printf("capture router: search workers busy; requeued=%d pending_completions=%d",
					len(searches[i:]), rt.paperFunnel.corroborationPending.Load())
				break
			}
			tried++
		}
		if !act(view, decision, slot) {
			flushPending()
			requeue(searches[i+1:])
			break
		}
	}
	flushPending()
	return deferred
}

// queueCaptureRouteRetry keeps an event view in this process's in-memory
// retry queue for the next live flush after a transient fold, capture-read or
// action failure. A crash drops it (no boot resumer).
func (rt *Runtime) queueCaptureRouteRetry(ownerID, computerID string, view eventShadowView) {
	if rt == nil || strings.TrimSpace(view.EventID) == "" {
		return
	}
	rt.routerRetryMu.Lock()
	defer rt.routerRetryMu.Unlock()
	if rt.routerRetry == nil {
		rt.routerRetry = map[string]map[string]eventShadowView{}
	}
	key := eventKey(ownerID, computerID)
	byEvent := rt.routerRetry[key]
	if byEvent == nil {
		byEvent = map[string]eventShadowView{}
		rt.routerRetry[key] = byEvent
	}
	// A requeued view is no longer guaranteed to be a fresh event generation,
	// so the next pass must check routerEventDispositionTerminal before acting.
	view.Fresh = false
	byEvent[strings.TrimSpace(view.EventID)] = view
}

// takeCaptureRouteRetries removes and returns the in-memory retry views for
// one owner/computer.
func (rt *Runtime) takeCaptureRouteRetries(ownerID, computerID string) map[string]eventShadowView {
	if rt == nil {
		return nil
	}
	rt.routerRetryMu.Lock()
	defer rt.routerRetryMu.Unlock()
	key := eventKey(ownerID, computerID)
	byEvent := rt.routerRetry[key]
	delete(rt.routerRetry, key)
	return byEvent
}

// routerDecisionTelemetry derives the optional source_id, origin_rank and
// lead_seconds fields from the event's counted membership captures. origin_rank
// is the number of independent counted Law L9 origins at routing; lead_seconds
// is how far ahead the earliest counted origin arrived of the next counted
// origin when more than one exists.
func routerDecisionTelemetry(d captureRouteDecision) (sourceID string, originRank int, leadSeconds float64) {
	originRank = len(d.Origins)
	type captureTime struct {
		origin    string
		source    string
		at        time.Time
		captureID string
	}
	var captures []captureTime
	earliestByOrigin := map[string]captureTime{}
	seenOrigins := map[string]bool{}
	for _, m := range d.Members {
		if m.Tentative {
			continue
		}
		_, origin := eventMembershipCountedOrigin(m)
		if origin == "" {
			continue
		}
		seenOrigins[origin] = true
		ct := captureTime{origin: origin, source: strings.TrimSpace(m.SourceID), at: m.CapturedAt, captureID: strings.TrimSpace(m.CaptureID)}
		captures = append(captures, ct)
		prev, ok := earliestByOrigin[origin]
		if !ok || earlierRouterCapture(ct.at, ct.captureID, prev.at, prev.captureID) {
			if ct.source == "" {
				ct.source = prev.source
			}
			earliestByOrigin[origin] = ct
		} else if prev.source == "" && ct.source != "" {
			prev.source = ct.source
			earliestByOrigin[origin] = prev
		}
	}
	if originRank == 0 {
		originRank = len(seenOrigins)
	}
	earlier := func(a, b captureTime) bool {
		return earlierRouterCapture(a.at, a.captureID, b.at, b.captureID)
	}
	if len(captures) > 0 {
		sort.Slice(captures, func(i, j int) bool { return earlier(captures[i], captures[j]) })
		for _, ct := range captures {
			if ct.source != "" {
				sourceID = ct.source
				break
			}
		}
	}
	origins := make([]captureTime, 0, len(earliestByOrigin))
	for _, ct := range earliestByOrigin {
		origins = append(origins, ct)
	}
	sort.Slice(origins, func(i, j int) bool { return earlier(origins[i], origins[j]) })
	if len(origins) >= 2 && !origins[0].at.IsZero() && !origins[1].at.IsZero() {
		if lead := origins[1].at.Sub(origins[0].at).Seconds(); lead > 0 {
			leadSeconds = lead
		}
	}
	return sourceID, originRank, leadSeconds
}

func earlierRouterCapture(a time.Time, aid string, b time.Time, bid string) bool {
	if !a.Equal(b) {
		if a.IsZero() {
			return false
		}
		if b.IsZero() {
			return true
		}
		return a.Before(b)
	}
	return aid < bid
}

func deltaOriginBreakdown(view eventShadowView, captureIDs []string) (natural, discovered int) {
	want := map[string]bool{}
	for _, id := range captureIDs {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}
	nat, disc := map[string]bool{}, map[string]bool{}
	for _, m := range view.Members {
		if m.Tentative || !want[strings.TrimSpace(m.CaptureID)] {
			continue
		}
		_, origin := eventMembershipCountedOrigin(m)
		if origin == "" {
			continue
		}
		if m.SearchDiscovered || m.SearchLineageID != "" {
			disc[origin] = true
		} else {
			nat[origin] = true
		}
	}
	return len(nat), len(disc)
}

func viewOriginBreakdown(view eventShadowView) (natural, discovered int) {
	nat, disc := map[string]bool{}, map[string]bool{}
	for _, m := range view.Members {
		if m.Tentative {
			continue
		}
		_, origin := eventMembershipCountedOrigin(m)
		if origin == "" {
			continue
		}
		if m.SearchDiscovered || m.SearchLineageID != "" {
			disc[origin] = true
		} else {
			nat[origin] = true
		}
	}
	return len(nat), len(disc)
}

func (rt *Runtime) logCaptureRoute(view eventShadowView, d captureRouteDecision) {
	total := len(d.Origins)
	switch d.Action {
	case captureRouteResearch:
		log.Printf("event layer shadow route: event=%s action=would_research story=%s new_origins=%d total_origins=%d", d.EventID, d.StoryDoc, d.DeltaOrigins, total)
	case captureRouteFeed:
		log.Printf("event layer shadow route: event=%s action=would_feed story=%s new_origins=%d total_origins=%d", d.EventID, d.StoryDoc, d.DeltaOrigins, total)
	case captureRouteAttachQuiet:
		log.Printf("event layer shadow route: event=%s action=would_attach_quiet story=%s total_origins=%d", d.EventID, d.StoryDoc, total)
	case captureRouteOpen:
		log.Printf("event layer shadow route: event=%s action=would_open total_origins=%d members=%d", d.EventID, total, d.CountedMembers)
	default:
		log.Printf("event layer shadow route: event=%s action=would_park total_origins=%d members=%d", d.EventID, total, d.CountedMembers)
	}
	extra := ""
	if d.Reason != "" {
		extra = " reason=" + d.Reason
	}
	log.Printf("capture router: event=%s action=%s origins=%d posteriors=%.2f/%.2f/%.2f/%.2f/%.2f uplift=%.4f%s",
		d.EventID, d.Action, total, d.Posteriors.P0, d.Posteriors.Ps, d.Posteriors.Pm, d.Posteriors.Pd, d.Posteriors.Pp, d.ExpectedUplift, extra)
}

func routerForecastRecord(view eventShadowView, d captureRouteDecision) LearningRecord {
	prob := 0.5
	summary := fmt.Sprintf("capture router %s event=%s origins=%d", d.Action, d.EventID, len(d.Origins))
	switch d.Action {
	case captureRouteSearch1Source:
		prob = clamp01(d.Posteriors.Ps)
	case captureRouteResearch, captureRouteOpen, captureRouteFeed:
		prob = clamp01(d.Posteriors.Pm)
	case captureRouteAttachQuiet, captureRoutePark:
		prob = clamp01(d.Posteriors.P0)
	}
	return LearningRecord{
		Version:               types.LearningVersion,
		DecisionID:            d.DecisionID,
		Stroke:                types.LearningStrokeForecast,
		Desk:                  "capture_desk",
		SubjectRef:            "event:" + d.EventID,
		Action:                d.Action,
		PolicyRev:             captureRouterPolicyRev,
		EvidenceRefs:          append([]string(nil), sortedMemberIDs(d.Members)...),
		MembershipFingerprint: eventMembershipFingerprint(view),
		SourceID:              d.SourceID,
		OriginRank:            d.OriginRank,
		LeadSeconds:           d.LeadSeconds,
		Forecast: &LearningForecast{
			Action:          d.Action,
			Probability:     prob,
			ExpectedUplift:  d.ExpectedUplift,
			ExpectedQuality: clamp01(d.Posteriors.Pp),
			Summary:         summary,
			P0:              d.Posteriors.P0,
			Ps:              d.Posteriors.Ps,
			Pm:              d.Posteriors.Pm,
			Pd:              d.Posteriors.Pd,
			Pp:              d.Posteriors.Pp,
		},
	}
}

func (rt *Runtime) recordRouterForecast(ctx context.Context, ownerID, computerID string, view eventShadowView, d captureRouteDecision) error {
	if strings.TrimSpace(d.DecisionID) == "" {
		return nil
	}
	return rt.appendLearningRecord(ctx, ownerID, computerID, routerForecastRecord(view, d))
}

func routerOutcomeRecord(view eventShadowView, d captureRouteDecision, outcome LearningOutcome, callMs int64) LearningRecord {
	return LearningRecord{
		Version:               types.LearningVersion,
		DecisionID:            d.DecisionID,
		ParentID:              learningRecordID(d.DecisionID, types.LearningStrokeForecast),
		Stroke:                types.LearningStrokeOutcome,
		Desk:                  "capture_desk",
		SubjectRef:            "event:" + d.EventID,
		Action:                d.Action,
		PolicyRev:             captureRouterPolicyRev,
		EvidenceRefs:          append([]string(nil), sortedMemberIDs(d.Members)...),
		MembershipFingerprint: eventMembershipFingerprint(view),
		SourceID:              d.SourceID,
		OriginRank:            d.OriginRank,
		LeadSeconds:           d.LeadSeconds,
		CallMs:                callMs,
		Outcome:               &outcome,
	}
}

func (rt *Runtime) recordRouterOutcome(ctx context.Context, ownerID, computerID string, view eventShadowView, d captureRouteDecision, outcome LearningOutcome, callMs int64) error {
	if strings.TrimSpace(d.DecisionID) == "" {
		return nil
	}
	return rt.appendLearningRecord(ctx, ownerID, computerID, routerOutcomeRecord(view, d, outcome, callMs))
}

// cloneRouterLearningFoldForBatch starts a local folding copy of the committed
// posterior counts and pending set. Batched park/attach_quiet outcomes apply to
// this copy in decision order so later events in the same pass see the same
// counts they would have seen had each record been committed immediately;
// noteCachedLearningRecord applies the same outcomes to the shared cache when
// the batch commits.
func (rt *Runtime) cloneRouterLearningFoldForBatch(ownerID, computerID string, snapshot routerLearningSnapshot) *routerLearningFold {
	f := &routerLearningFold{
		counts:     snapshot.counts,
		pending:    map[string]bool{},
		recordIDs:  map[string]struct{}{},
		attemptIDs: map[string]struct{}{},
	}
	c := &rt.routerLearning
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry := c.entries[routerLearningKey(ownerID, computerID)]; entry != nil {
		for subject, pending := range entry.pending {
			f.pending[subject] = pending
		}
		f.pendingOrder = append([]string(nil), entry.pendingOrder...)
	}
	return f
}

// appendLearningRecords persists several LearningRecords in one inbox command
// (one SQLite transaction and one projection-tape append) instead of one
// command per record. Every record keeps its deterministic record id and is
// still individually replayable; if the batch meets an already committed
// record it falls back to committing each record on its own, which is
// idempotent for existing records.
func (rt *Runtime) appendLearningRecords(ctx context.Context, ownerID, computerID string, recs []LearningRecord) error {
	if len(recs) == 0 {
		return nil
	}
	if rt == nil || rt.store == nil {
		return fmt.Errorf("learning record: runtime store unavailable")
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return fmt.Errorf("learning record: owner_id and computer_id are required")
	}
	if len(recs) == 1 {
		return rt.commitLearningRecord(ctx, ownerID, computerID, recs[0])
	}
	records := make([]types.CommitmentRecord, 0, len(recs))
	bodies := make([]LearningRecord, 0, len(recs))
	ids := make([]string, 0, len(recs))
	for _, rec := range recs {
		body := rec
		if body.Version == 0 {
			body.Version = types.LearningVersion
		}
		if body.CreatedAt == "" {
			body.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		}
		if strings.TrimSpace(body.PolicyRev) == "" {
			body.PolicyRev = captureRouterPolicyRev
		}
		recordID := learningRecordID(body.DecisionID, body.Stroke)
		record := types.CommitmentRecord{
			RecordID: recordID, Kind: types.CommitmentKindReport,
			Discrepancy: types.DiscrepancyUnresolved,
			Provenance:  types.CommitmentProvenance{AgentID: learningSystemSender, Origin: types.OriginSystem},
			EmitterKind: types.CommitmentEmitterSystem, ComputerID: computerID,
			Inbox: learningInbox(ownerID), SenderInbox: learningSystemSender, Addressee: learningInbox(ownerID),
			SubjectRefs: map[string]string{"decision_id": body.DecisionID, "stroke": body.Stroke, "subject_ref": body.SubjectRef},
			Learning:    &body,
		}
		one, err := systemRecordRequest(ownerID, computerID, record)
		if err != nil {
			return err
		}
		records = append(records, one.Records[0])
		bodies = append(bodies, body)
		ids = append(ids, recordID)
	}
	req := types.CommitInboxRecordsRequest{
		OwnerID: ownerID, ComputerID: computerID,
		CommandID: "learning-batch:" + captureRouterHash(ids...),
		Records:   records,
	}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return err
	}
	req.CommandDigest = digest
	receipt, err := rt.store.CommitInboxRecords(withKernelWriter(ctx), req)
	if err != nil {
		if strings.Contains(err.Error(), "already committed") || errors.Is(err, store.ErrLifecycleCommandConflict) ||
			errors.Is(err, store.ErrConcurrentStateChange) {
			for _, rec := range bodies {
				if cerr := rt.commitLearningRecord(ctx, ownerID, computerID, rec); cerr != nil {
					return cerr
				}
			}
			return nil
		}
		return fmt.Errorf("learning records batch: %w", err)
	}
	if !receipt.Replay {
		for i, body := range bodies {
			rt.noteCachedLearningRecord(ownerID, computerID, ids[i], body)
		}
	}
	return nil
}

// commitLearningRecord is the one-record learning write used by the single
// learning-record path and as the idempotent fallback of a mixed batch. It
// does not consult routerLearningWriteFail; callers that surface that test
// hook (appendLearningRecord, the router's batched flush) do so before here.
func (rt *Runtime) commitLearningRecord(ctx context.Context, ownerID, computerID string, rec LearningRecord) error {
	if rt == nil || rt.store == nil {
		return fmt.Errorf("learning record: runtime store unavailable")
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return fmt.Errorf("learning record: owner_id and computer_id are required")
	}
	if rec.Version == 0 {
		rec.Version = types.LearningVersion
	}
	if rec.CreatedAt == "" {
		rec.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if strings.TrimSpace(rec.PolicyRev) == "" {
		rec.PolicyRev = captureRouterPolicyRev
	}
	recordID := learningRecordID(rec.DecisionID, rec.Stroke)
	body := rec
	record := types.CommitmentRecord{
		RecordID: recordID, Kind: types.CommitmentKindReport,
		Discrepancy: types.DiscrepancyUnresolved,
		Provenance:  types.CommitmentProvenance{AgentID: learningSystemSender, Origin: types.OriginSystem},
		EmitterKind: types.CommitmentEmitterSystem, ComputerID: computerID,
		Inbox: learningInbox(ownerID), SenderInbox: learningSystemSender, Addressee: learningInbox(ownerID),
		SubjectRefs: map[string]string{"decision_id": rec.DecisionID, "stroke": rec.Stroke, "subject_ref": rec.SubjectRef},
		Learning:    &body,
	}
	req, err := systemRecordRequest(ownerID, computerID, record)
	if err != nil {
		return err
	}
	receipt, err := rt.store.CommitInboxRecords(withKernelWriter(ctx), req)
	if err != nil {
		if strings.Contains(err.Error(), "already committed") || errors.Is(err, store.ErrLifecycleCommandConflict) {
			return nil
		}
		return fmt.Errorf("learning record %s: %w", recordID, err)
	}
	if !receipt.Replay {
		rt.noteCachedLearningRecord(ownerID, computerID, recordID, body)
	}
	return nil
}

// One short cold wait per guarded pass, shared by live flush and recovery.
// The detached load keeps warming after the waiter leaves. Return the error
// to the existing retry path, without assigning an unverified offbeats desk.
func routerSubbeatResolver(ctx context.Context, resolve func(context.Context, []string) (string, error)) func([]string) (string, error) {
	var loadErr error
	return func(topics []string) (string, error) {
		if loadErr != nil {
			return "", loadErr
		}
		wait, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		slug, err := resolve(wait, topics)
		loadErr = err
		return slug, err
	}
}

func (rt *Runtime) performCaptureRoute(ctx context.Context, ownerID, computerID string, view eventShadowView, d captureRouteDecision, metaCache map[string]routerCaptureMeta, resolveSubbeat func([]string) (string, error)) LearningOutcome {
	switch d.Action {
	case captureRouteResearch:
		// K27 Research-first: verified corroborated evidence routes to the
		// persistent subbeat Research desk before any story is opened or fed.
		rt.paperFunnel.twoOutletReady.Add(1)
		receipt, err := rt.assignCaptureToSubbeatResearch(ctx, ownerID, computerID, view, d, metaCache, resolveSubbeat)
		if err != nil {
			log.Printf("capture router: research assign event=%s: %v", d.EventID, err)
			return LearningOutcome{Verdict: "error", Error: err.Error()}
		}
		var natural, discovered int
		if strings.TrimSpace(d.StoryDoc) != "" && len(d.DeltaCaptureIDs) > 0 {
			natural, discovered = deltaOriginBreakdown(view, d.DeltaCaptureIDs)
		} else {
			natural, discovered = viewOriginBreakdown(view)
		}
		newOrigins := natural + discovered
		if newOrigins == 0 {
			newOrigins = len(d.Origins)
		}
		return LearningOutcome{Verdict: captureRouteResearch, Success: true, StoryDoc: d.StoryDoc,
			NewOrigins: newOrigins, NaturalOrigins: natural, SearchDiscoveredOrigins: discovered,
			Summary: fmt.Sprintf("assigned to subbeat research desk %s (%s)", receipt.Inbox, receipt.Assignment)}
	case captureRouteOpen:
		// The event reached >=2 distinct origins and is eligible for a Texture
		// open; count readiness separately from an actual Texture dispatch.
		rt.paperFunnel.twoOutletReady.Add(1)
		doc, dispatched, err := rt.openStoryFromRouter(ctx, ownerID, computerID, view, d, metaCache)
		if err != nil {
			log.Printf("capture router: open event=%s: %v", d.EventID, err)
			return LearningOutcome{Verdict: "error", Error: err.Error()}
		}
		if dispatched {
			rt.paperFunnel.textureStarted.Add(1)
		}
		return LearningOutcome{Verdict: captureRouteOpen, Success: true, StoryDoc: doc, NewOrigins: len(d.Origins), Summary: "opened Texture corpus-first with EvidencePacket"}
	case captureRouteFeed:
		// The event is eligible to feed Texture; count readiness separately
		// from the dispatch itself.
		rt.paperFunnel.twoOutletReady.Add(1)
		doc, dispatched, err := rt.feedStoryFromRouter(ctx, ownerID, computerID, view, d, metaCache)
		if err != nil {
			log.Printf("capture router: feed event=%s story=%s: %v", d.EventID, d.StoryDoc, err)
			return LearningOutcome{Verdict: "error", Error: err.Error()}
		}
		if dispatched {
			rt.paperFunnel.textureStarted.Add(1)
		}
		naturalDelta, discoveredDelta := deltaOriginBreakdown(view, d.DeltaCaptureIDs)
		return LearningOutcome{Verdict: captureRouteFeed, Success: true, StoryDoc: doc,
			NewOrigins: naturalDelta + discoveredDelta, NaturalOrigins: naturalDelta, SearchDiscoveredOrigins: discoveredDelta,
			Summary: "fed one consolidated update to Texture with EvidencePacket delta"}
	case captureRouteAttachQuiet:
		return LearningOutcome{Verdict: captureRouteAttachQuiet, Success: true, StoryDoc: d.StoryDoc, Summary: "covered by story with no material delta; no wake"}
	case captureRouteSearch1Source:
		return rt.performCorroborationSearch(ctx, ownerID, computerID, view, d, metaCache)
	case captureRoutePark:
		return LearningOutcome{Verdict: captureRoutePark, Success: true, Summary: "parked: " + d.Reason}
	default:
		return LearningOutcome{Verdict: d.Action}
	}
}

// routerCaptureMeta is one capture's verified metadata and privacy/provenance
// state for routing. Verified requires an explicit labels field from the
// capture store (an old/broken answer or read error fails closed).
type routerCaptureMeta struct {
	CaptureID string
	URL       string
	Title     string
	Lead      string
	Labels    types.LabelSet
	Verified  bool
	Public    bool
}

type routerCaptureBlock struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// routerCaptureRecord is the capture-store read shape shared by live router
// visibility checks and recovery metadata hydration.
type routerCaptureRecord struct {
	CaptureID             string               `json:"capture_id"`
	URL                   string               `json:"url"`
	CanonicalURL          string               `json:"canonical_url"`
	Title                 string               `json:"title"`
	Outlet                string               `json:"outlet"`
	Summary               string               `json:"summary"`
	Language              string               `json:"language"`
	SourceID              string               `json:"source_id"`
	PublishedAt           string               `json:"published_at"`
	FetchedAt             string               `json:"fetched_at"`
	Body                  string               `json:"body"`
	Blocks                []routerCaptureBlock `json:"blocks"`
	Truncated             bool                 `json:"truncated"`
	NextBlock             int                  `json:"next_block"`
	Labels                *[]string            `json:"labels"`
	SearchLineageID       string               `json:"search_lineage_id"`
	SearchDiscovered      bool                 `json:"search_discovered"`
	SearchProvenanceKnown bool                 `json:"search_provenance_known"`
	DiscoveryKind         string               `json:"discovery_kind"`
	SearchQuery           string               `json:"search_query"`
}

func parseRouterCaptureRecord(raw []byte) (routerCaptureRecord, bool) {
	if len(raw) == 0 {
		return routerCaptureRecord{}, false
	}
	var got routerCaptureRecord
	if err := json.Unmarshal(raw, &got); err != nil {
		return routerCaptureRecord{}, false
	}
	return got, true
}

// verifiedRouterCaptureLabels is the one strict label verification used by
// live routing and recovery hydration: labels must be present, every atom
// valid. Absent/null or malformed labels are unverified (fail closed).
func verifiedRouterCaptureLabels(rec routerCaptureRecord) (types.LabelSet, bool) {
	if rec.Labels == nil {
		return nil, false
	}
	for _, l := range *rec.Labels {
		if !types.ValidLabel(l) {
			return nil, false
		}
	}
	return types.NewLabelSet(*rec.Labels...), true
}

func routerCaptureLead(body string, blocks []routerCaptureBlock) string {
	if lead := strings.TrimSpace(body); lead != "" {
		return intakeClip(lead, captureLeadRunes)
	}
	return captureLead(blocks, func(b routerCaptureBlock) (string, string) { return b.Kind, b.Text })
}

// readCaptureLeadComplete extends an opening block page across subsequent
// ReadCapture pages whenever leading headings or truncation leave fewer than
// captureLeadRunes of non-heading text, so search (6000-char preview),
// EvidencePacket/recovery (2000-char preview) and the publish gate (every
// block) derive the exact same lead. It continues for as long as pagination
// advances and propagates read/parse errors so incomplete leads never stand in
// for a complete capture.
func readCaptureLeadComplete[B any](ctx context.Context, sink researchtools.CaptureSink, id string, firstBlocks []B, of func(B) (string, string), truncated bool, nextBlock int) (string, error) {
	var parts []string
	total := 0
	appendCaptureLead(&parts, &total, firstBlocks, of)
	if total >= captureLeadRunes || !truncated {
		return finalizeCaptureLead(parts), nil
	}
	if nextBlock <= 0 || sink == nil || strings.TrimSpace(id) == "" {
		return "", fmt.Errorf("incomplete capture lead for %s: truncated at block %d without continuation", id, nextBlock)
	}
	from := nextBlock
	for total < captureLeadRunes {
		raw, err := sink.ReadCapture(ctx, id, from, eventPeerLeadReadChars)
		if err != nil {
			return "", fmt.Errorf("read capture lead %s from block %d: %w", id, from, err)
		}
		if len(raw) == 0 {
			return "", fmt.Errorf("read capture lead %s from block %d: empty response", id, from)
		}
		rec, ok := parseRouterCaptureRecord(raw)
		if !ok {
			return "", fmt.Errorf("read capture lead %s from block %d: malformed record", id, from)
		}
		appendCaptureLead(&parts, &total, rec.Blocks, func(b routerCaptureBlock) (string, string) { return b.Kind, b.Text })
		if total >= captureLeadRunes || !rec.Truncated {
			break
		}
		if rec.NextBlock <= from {
			return "", fmt.Errorf("read capture lead %s: pagination stalled at block %d", id, from)
		}
		from = rec.NextBlock
	}
	return finalizeCaptureLead(parts), nil
}

func routerCaptureLeadComplete(ctx context.Context, sink researchtools.CaptureSink, id string, rec routerCaptureRecord) (string, error) {
	if lead := strings.TrimSpace(rec.Body); lead != "" {
		return intakeClip(lead, captureLeadRunes), nil
	}
	return readCaptureLeadComplete(ctx, sink, id, rec.Blocks, func(b routerCaptureBlock) (string, string) { return b.Kind, b.Text }, rec.Truncated, rec.NextBlock)
}

func (rt *Runtime) readRouterCaptureMeta(ctx context.Context, captureID string, cache map[string]routerCaptureMeta) routerCaptureMeta {
	id := strings.TrimSpace(captureID)
	if id == "" {
		return routerCaptureMeta{}
	}
	if cache != nil {
		if m, ok := cache[id]; ok {
			return m
		}
	}
	meta := routerCaptureMeta{CaptureID: id}
	cacheable := false
	defer func() {
		if cache != nil && cacheable {
			cache[id] = meta
		}
	}()
	if rt == nil || rt.researchDeps == nil || rt.researchDeps.Captures == nil {
		return meta
	}
	callCtx, cancel := context.WithTimeout(ctx, eventPeerMetaTimeout)
	defer cancel()
	raw, err := rt.researchDeps.Captures.ReadCapture(callCtx, id, 0, eventPeerLeadReadChars)
	if err != nil || len(raw) == 0 {
		return meta
	}
	rec, ok := parseRouterCaptureRecord(raw)
	if !ok {
		return meta
	}
	labels, verified := verifiedRouterCaptureLabels(rec)
	if !verified {
		return meta
	}
	meta.URL = firstNonEmpty(strings.TrimSpace(rec.URL), strings.TrimSpace(rec.CanonicalURL))
	meta.Title = strings.TrimSpace(rec.Title)
	meta.Labels = labels
	meta.Verified = true
	meta.Public = !labels.OwnerPrivate()
	cacheable = true
	if meta.Public {
		lead, lerr := routerCaptureLeadComplete(callCtx, rt.researchDeps.Captures, id, rec)
		if lerr != nil {
			cacheable = false
			return routerCaptureMeta{CaptureID: id}
		}
		meta.Lead = lead
	}
	return meta
}

// routerViewVisibility fails closed: every counted/non-tentative member must
// have verified public capture metadata before the event can enter an
// EvidencePacket or a 1-source search query. A verified owner-private capture
// is a terminal fail-closed park; an unreadable or malformed record is
// retryable and leaves the event generation unsettled.
func (rt *Runtime) routerViewVisibility(ctx context.Context, view eventShadowView, cache map[string]routerCaptureMeta) (ok bool, reason string, retryable bool) {
	for _, m := range view.Members {
		if m.Tentative {
			continue
		}
		id := strings.TrimSpace(m.CaptureID)
		if id == "" {
			continue
		}
		meta := rt.readRouterCaptureMeta(ctx, id, cache)
		if !meta.Verified {
			return false, "capture_visibility_unknown:" + id, true
		}
		if !meta.Public {
			return false, "capture_owner_private:" + id, false
		}
	}
	return true, "", false
}

// routerOpeningVerifiedPublic reports whether the event's opening capture is
// verified public. Headline text is only trusted after this check passes.
func (rt *Runtime) routerOpeningVerifiedPublic(ctx context.Context, view eventShadowView, metaCache map[string]routerCaptureMeta) bool {
	opening := strings.TrimSpace(view.OpenedBy)
	if opening == "" {
		return false
	}
	meta := rt.readRouterCaptureMeta(ctx, opening, metaCache)
	return meta.Verified && meta.Public
}

func (rt *Runtime) buildEvidencePacket(ctx context.Context, ownerID, computerID string, view eventShadowView, decisionID string, metaCache map[string]routerCaptureMeta) (*EvidencePacket, types.LabelSet) {
	headline := ""
	if rt.routerOpeningVerifiedPublic(ctx, view, metaCache) {
		headline = strings.TrimSpace(view.Headline)
	}
	packet := &EvidencePacket{
		Version: types.EvidencePacketVersion, EventID: view.EventID, DecisionID: decisionID,
		Headline: headline, GeneratedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	labels := captureReadLabels
	publishers := map[string]bool{}
	entities := map[string]bool{}
	fallbackHeadline := ""
	for _, m := range view.Members {
		if m.Tentative {
			continue
		}
		// Preserve every member capture's provenance labels on the Cast even
		// if this member contributes no counted Law L9 origin.
		meta := rt.readRouterCaptureMeta(ctx, m.CaptureID, metaCache)
		if meta.Verified && meta.Public {
			labels = labels.Union(meta.Labels)
			if fallbackHeadline == "" {
				if title := strings.TrimSpace(firstNonEmpty(strings.TrimSpace(m.Title), meta.Title)); title != "" {
					fallbackHeadline = title
				}
			}
		}
		pub, origin := eventMembershipCountedOrigin(m)
		if origin == "" {
			continue
		}
		if !meta.Verified || !meta.Public {
			// Defense in depth: an unverified/private capture never enters an
			// auto-publish EvidencePacket.
			continue
		}
		lead := meta.Lead
		url := firstNonEmpty(strings.TrimSpace(m.URL), meta.URL)
		title := firstNonEmpty(strings.TrimSpace(m.Title), meta.Title)
		prov := captureProvenanceForRecord(url, m.Outlet, title, lead)
		publisher := firstNonEmpty(prov.Publisher, pub)
		entry := EvidenceCapture{
			CaptureID: strings.TrimSpace(m.CaptureID), Title: title, URL: url,
			// A wire the stored text names wins; else the membership's counted
			// origin stands, so a wire copy collapsed there is never shown to
			// Texture as this publisher's own reporting.
			Publisher: publisher, Origin: firstNonEmpty(prov.WireOrigin, origin), Passage: lead, Lead: lead,
			SearchDiscovered: m.SearchDiscovered || m.SearchLineageID != "", SearchLineageID: m.SearchLineageID,
		}
		packet.Captures = append(packet.Captures, entry)
		if publisher != "" {
			publishers[publisher] = true
		}
		if entry.SearchLineageID != "" && packet.SearchLineageID == "" {
			packet.SearchLineageID = entry.SearchLineageID
		}
		if entry.SearchDiscovered {
			packet.SearchDiscovered = true
		}
		for _, e := range wmExtractCaptureMentions(title, lead) {
			entities[e] = true
		}
		summary := title
		if lead != "" {
			if summary != "" {
				summary += ": "
			}
			summary += intakeClip(lead, 300)
		}
		if summary != "" {
			packet.LeadSummaries = append(packet.LeadSummaries, summary)
		}
	}
	if packet.Headline == "" {
		packet.Headline = fallbackHeadline
	}
	for p := range publishers {
		packet.IndependentPublishers = append(packet.IndependentPublishers, p)
	}
	sort.Strings(packet.IndependentPublishers)
	for e := range entities {
		packet.Entities = append(packet.Entities, e)
	}
	sort.Strings(packet.Entities)
	return packet, labels
}

func (rt *Runtime) storyOpenRecordExists(ctx context.Context, ownerID, computerID, recordID string) bool {
	exists, err := rt.store.CommitmentRecordExists(ctx, ownerID, computerID, recordID)
	return err == nil && exists
}

// captureRouterOpenRecordPrefix starts the id of every opening Cast the router
// authors. A cell's records carry ids the host mints from the cell's own.
const captureRouterOpenRecordPrefix = "capture-router:open:"

// isRouterOpeningCast reports whether the host's Capture Router or verified
// subbeat Research host applier authored rec.
func isRouterOpeningCast(rec types.CommitmentRecord) bool {
	return (rec.Provenance.Origin == types.OriginSystem && strings.HasPrefix(rec.RecordID, captureRouterOpenRecordPrefix)) || isSubbeatResearchOpeningCast(rec)
}

func (rt *Runtime) openStoryFromRouter(ctx context.Context, ownerID, computerID string, view eventShadowView, d captureRouteDecision, metaCache map[string]routerCaptureMeta) (string, bool, error) {
	recordID := captureRouterOpenRecordPrefix + view.EventID
	if rt.storyOpenRecordExists(ctx, ownerID, computerID, recordID) {
		return "", false, nil
	}
	packet, labels := rt.buildEvidencePacket(ctx, ownerID, computerID, view, d.DecisionID, metaCache)
	if len(packet.Captures) == 0 {
		return "", false, fmt.Errorf("no verified public captures for open")
	}
	captures := sortedMemberIDs(view.Members)
	management := deskmanifest.AdmitterInbox(ownerID)
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: recordID,
		Kind: types.CommitmentKindDirective, Discrepancy: types.DiscrepancyUnresolved,
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: captureRouterOpenObjective},
		Cast: &types.CommitmentCast{
			Publish: types.CastPublishAuto, Captures: captures, MainPoint: captureRouterMainPoint,
			EvidencePacket: packet,
		},
		Provenance:  types.CommitmentProvenance{AgentID: management, Desk: management, Origin: types.OriginSystem, Labels: labels.Strings()},
		EmitterKind: types.CommitmentEmitterAgent, ComputerID: computerID,
		Inbox: types.StoryOpenInbox(), SenderInbox: management, Addressee: types.StoryOpenInbox(),
		SubjectRefs: map[string]string{"event_id": view.EventID, "decision_id": d.DecisionID, "search_lineage_id": d.SearchLineageID},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: ownerID, ComputerID: computerID, CommandID: "capture-router-open:" + view.EventID, Records: []types.CommitmentRecord{rec}}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return "", false, err
	}
	req.CommandDigest = digest
	receipt, err := rt.store.CommitInboxRecords(objectgraph.WithWriter(ctx, objectgraph.WriterManagement), req)
	if err != nil {
		if strings.Contains(err.Error(), "already committed") || errors.Is(err, store.ErrLifecycleCommandConflict) {
			return "", false, nil
		}
		return "", false, err
	}
	if len(receipt.Records) > 0 && receipt.Records[0].OpenedStory {
		return docOfStoryRef(receipt.Records[0].Inbox), true, nil
	}
	return "", true, nil
}

func (rt *Runtime) feedStoryFromRouter(ctx context.Context, ownerID, computerID string, view eventShadowView, d captureRouteDecision, metaCache map[string]routerCaptureMeta) (string, bool, error) {
	if strings.TrimSpace(d.StoryDoc) == "" {
		return "", false, fmt.Errorf("feed without story")
	}
	delta := append([]string(nil), d.DeltaCaptureIDs...)
	sort.Strings(delta)
	recordID := "capture-router:feed:" + view.EventID + ":" + captureRouterHash(delta...)
	if rt.storyOpenRecordExists(ctx, ownerID, computerID, recordID) {
		return d.StoryDoc, false, nil
	}
	packet, labels := rt.buildEvidencePacket(ctx, ownerID, computerID, view, d.DecisionID, metaCache)
	if len(packet.Captures) == 0 {
		return d.StoryDoc, false, fmt.Errorf("no verified public captures for feed")
	}
	management := deskmanifest.AdmitterInbox(ownerID)
	inbox := deskmanifest.DocumentInbox(d.StoryDoc)
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: recordID,
		Kind: types.CommitmentKindDirective, Discrepancy: types.DiscrepancyUnresolved,
		Directive:   &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: captureRouterFeedObjective},
		Cast:        &types.CommitmentCast{Captures: delta, MainPoint: captureRouterMainPoint, EvidencePacket: packet},
		Provenance:  types.CommitmentProvenance{AgentID: management, Desk: management, Origin: types.OriginSystem, Labels: labels.Strings()},
		EmitterKind: types.CommitmentEmitterAgent, ComputerID: computerID,
		Inbox: inbox, SenderInbox: management, Addressee: inbox,
		SubjectRefs: map[string]string{"event_id": view.EventID, "decision_id": d.DecisionID, "search_lineage_id": d.SearchLineageID},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: ownerID, ComputerID: computerID, CommandID: "capture-router-feed:" + captureRouterHash(view.EventID, strings.Join(delta, ",")), Records: []types.CommitmentRecord{rec}}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return d.StoryDoc, false, err
	}
	req.CommandDigest = digest
	if _, err := rt.store.CommitInboxRecords(objectgraph.WithWriter(ctx, objectgraph.WriterManagement), req); err != nil {
		if strings.Contains(err.Error(), "already committed") || errors.Is(err, store.ErrLifecycleCommandConflict) {
			return d.StoryDoc, false, nil
		}
		return d.StoryDoc, false, err
	}
	return d.StoryDoc, true, nil
}

func viewOriginSets(view eventShadowView) (origins, publishers map[string]bool) {
	origins, publishers = map[string]bool{}, map[string]bool{}
	for _, m := range view.Members {
		if m.Tentative {
			continue
		}
		pub, origin := eventMembershipCountedOrigin(m)
		if origin == "" {
			continue
		}
		origins[origin] = true
		if pub != "" {
			publishers[pub] = true
		}
	}
	return origins, publishers
}

// routerParkNoSearchText is why an event with nothing to search for is parked.
const routerParkNoSearchText = "no_public_text_to_search_for"

// routerHasSettledMember is true when the visibility check read a member: it
// passes a view of tentative members without reading any.
func routerHasSettledMember(view eventShadowView) bool {
	for _, m := range view.Members {
		if !m.Tentative && strings.TrimSpace(m.CaptureID) != "" {
			return true
		}
	}
	return false
}

func (rt *Runtime) performCorroborationSearch(ctx context.Context, ownerID, computerID string, view eventShadowView, d captureRouteDecision, metaCache map[string]routerCaptureMeta) LearningOutcome {
	// ioCtx bounds the outside I/O only. The claim and the receipt are written
	// on ctx, so an expired search never leaves a claim without its receipt.
	ioCtx, cancel := context.WithTimeout(ctx, corroborationActionDeadline)
	defer cancel()
	if ok, reason, retryable := rt.routerViewVisibility(ioCtx, view, metaCache); !ok {
		if retryable {
			return LearningOutcome{Verdict: "error", Error: reason}
		}
		return LearningOutcome{Verdict: captureRoutePark, Success: true, Summary: "parked: " + reason}
	}
	// Verify the opening capture's visibility before using the event headline
	// as a search query; otherwise use only verified public capture titles.
	query := rt.corroborationSearchQuery(ioCtx, view, metaCache)
	if query == "" {
		return LearningOutcome{Verdict: "error", Error: "no verified public capture title for corroboration search query"}
	}
	lineage := eventLineageKey(view)
	attemptID := strings.TrimPrefix(d.SearchLineageID, "search:")
	if attemptID == "" {
		attemptID = corroborationAttemptID(corroborationPurpose(view), lineage)
	}
	searchLineageID := "search:" + attemptID
	claim := CorroborationAttempt{
		AttemptID: attemptID, EventID: view.EventID, Lineage: lineage, Purpose: corroborationPurpose(view),
		State: types.CorroborationStateClaimed, SearchLineageID: searchLineageID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	// Out of time before the claim: claim nothing, so a later pass may search.
	if err := ioCtx.Err(); err != nil {
		return LearningOutcome{Verdict: "error", Error: "search deadline before the claim: " + err.Error()}
	}
	created, err := rt.claimCorroborationAttempt(ctx, ownerID, computerID, claim)
	if err != nil {
		return LearningOutcome{Verdict: "error", Error: err.Error()}
	}
	if !created {
		// Law L6: an existing claim (including one from a concurrent writer or
		// cache miss) is at-most-once; NEVER dispatch external HTTP search.
		return LearningOutcome{Verdict: captureRouteSearch1Source, Success: false, SearchDiscovered: true, Summary: "corroboration claim already exists; no dispatch"}
	}
	rt.paperFunnel.corroborationStarted.Add(1)
	existingOrigins, existingPublishers := viewOriginSets(view)
	captureIDs, fetchedOrigins, queryUsed, captured, derr := rt.dispatchCorroborationSearch(ioCtx, ownerID, computerID, searchLineageID, query, rt.corroborationSubjectOf(ioCtx, view, query, metaCache), existingOrigins, existingPublishers)
	if len(captured) > 0 {
		rt.enqueueEventCapturesFor(ctx, ownerID, computerID, sourcegraph.ReadSourceID, view.EventID, captured, true)
	}
	receipt := claim
	receipt.State = types.CorroborationStateCompleted
	receipt.Query = queryUsed
	receipt.ResultCaptureIDs = append([]string(nil), captureIDs...)
	receipt.CompletedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if derr != nil {
		receipt.Error = derr.Error()
	}
	if aerr := rt.appendCorroborationAttempt(ctx, ownerID, computerID, receipt, "receipt"); aerr != nil {
		log.Printf("capture router: search receipt %s: %v", attemptID, aerr)
	}
	out := LearningOutcome{
		Verdict: captureRouteSearch1Source, Success: derr == nil && corroborationSearchSatisfied(view, fetchedOrigins),
		SearchDiscovered: true, ResultCaptureIDs: append([]string(nil), captureIDs...),
		Summary: fmt.Sprintf("one host corroboration search query=%q new_origins=%d captures=%d", queryUsed, len(fetchedOrigins), len(captureIDs)),
	}
	if derr != nil {
		out.Error = derr.Error()
	}
	natural := map[string]bool{}
	for _, m := range view.Members {
		if m.SearchDiscovered || m.SearchLineageID != "" {
			continue
		}
		if _, o := eventMembershipCountedOrigin(m); o != "" {
			natural[o] = true
		}
	}
	out.NaturalOrigins = len(natural)
	out.SearchDiscoveredOrigins = len(fetchedOrigins)
	out.NewOrigins = len(fetchedOrigins)
	if out.NewOrigins > 0 {
		rt.paperFunnel.corroborationFound.Add(1)
	}
	return out
}

func readResultLeadText(blocks []researchtools.ReadBlock) string {
	return captureLead(blocks, func(b researchtools.ReadBlock) (string, string) { return b.Kind, b.Text })
}

func (rt *Runtime) dispatchCorroborationSearch(ctx context.Context, ownerID, computerID, searchLineageID, query string, subject corroborationSubject, existingOrigins, existingPublishers map[string]bool) (captureIDs []string, fetchedOrigins map[string]bool, queryUsed string, capturedItems []sourcegraph.CapturedItem, err error) {
	fetchedOrigins = map[string]bool{}
	queryUsed = strings.TrimSpace(query)
	client := rt.searchClient()
	if client == nil {
		return nil, fetchedOrigins, queryUsed, nil, fmt.Errorf("no search gateway on this computer")
	}
	if queryUsed == "" {
		return nil, fetchedOrigins, queryUsed, nil, fmt.Errorf("empty corroboration search query")
	}
	if rt.researchDeps == nil {
		return nil, fetchedOrigins, queryUsed, nil, fmt.Errorf("research dependencies unavailable")
	}
	searchCtx, cancel := context.WithTimeout(ctx, corroborationSearchDeadline)
	defer cancel()
	stream, err := client.Stream(searchCtx, queryUsed, deskSearchMaxResults)
	if err != nil {
		return nil, fetchedOrigins, queryUsed, nil, err
	}
	defer func() { _ = stream.Close() }()
	var results []researchtools.SearchLeadHit
	seenURL := map[string]bool{}
	for {
		arrival, rerr := stream.Next()
		if errors.Is(rerr, io.EOF) {
			break
		}
		if errors.Is(rerr, context.Canceled) || errors.Is(rerr, context.DeadlineExceeded) {
			if len(results) == 0 {
				return nil, fetchedOrigins, queryUsed, nil, rerr
			}
			break
		}
		if rerr != nil {
			return nil, fetchedOrigins, queryUsed, nil, rerr
		}
		for _, r := range arrival.Results {
			u := strings.TrimSpace(r.URL)
			if u == "" || seenURL[u] {
				continue
			}
			seenURL[u] = true
			results = append(results, researchtools.SearchLeadHit{URL: u, Title: strings.TrimSpace(r.Title), Snippet: strings.TrimSpace(r.Snippet), PublishedAt: strings.TrimSpace(r.PublishedAt)})
		}
	}
	// Record search leads in corpusd (leads are never evidence; only fetched
	// full captures passing Law L9 count).
	if len(results) > 0 {
		if writer, ok := rt.researchDeps.Captures.(researchtools.SearchLeadWriter); ok {
			hits := make([]researchtools.SearchLeadHit, 0, len(results))
			for _, r := range results {
				hits = append(hits, researchtools.SearchLeadHit{URL: r.URL, Title: r.Title, Snippet: r.Snippet, PublishedAt: r.PublishedAt})
			}
			if _, werr := writer.WriteSearchLeads(searchCtx, researchtools.SearchLeadsWrite{
				OwnerID: ownerID, ComputerID: computerID, Query: queryUsed, ConversationID: searchLineageID, Results: hits,
			}); werr != nil {
				log.Printf("capture router: write search leads: %v", werr)
			}
		}
	}
	meta := map[string]string{"search_lineage_id": searchLineageID, "search_discovered": "true"}
	readCtx := toolregistry.WithExecutionContext(researchtools.WithCaptureMetadata(searchCtx, meta), toolregistry.ExecutionContext{
		OwnerID: ownerID, ComputerID: computerID, AgentID: learningSystemSender,
	})
	// Choir-owned hosts, aggregators, shorteners and proxies never count as
	// independent evidence, and neither does an outlet the event already has:
	// neither is judged or read.
	var candidates []researchtools.SearchLeadHit
	for _, r := range results {
		if key := strictPublisherKey(r.URL, ""); key != "" && !existingPublishers[key] {
			candidates = append(candidates, r)
		}
	}
	candidates = rt.pickCorroborationResults(searchCtx, subject, searchLineageID, candidates)
	// A story needs EventMinOrigins outlets. When the results cannot supply
	// the missing ones, no page is read: a lone page could not open it.
	need := max(1, store.EventMinOrigins-len(existingOrigins))
	offered := map[string]bool{}
	for _, r := range candidates {
		offered[strictPublisherKey(r.URL, "")] = true
	}
	if len(offered) < need {
		candidates = nil
	}
	fetchedPublishers := map[string]bool{}
	for _, r := range candidates {
		// A second page from an outlet already read cannot count.
		if fetchedPublishers[strictPublisherKey(r.URL, "")] {
			continue
		}
		if searchCtx.Err() != nil {
			if len(fetchedOrigins) > 0 {
				break
			}
			return captureIDs, fetchedOrigins, queryUsed, capturedItems, searchCtx.Err()
		}
		payload, _ := json.Marshal(map[string]any{"url": r.URL})
		raw, rerr := rt.researchDeps.HostEgress(readCtx, "read", payload)
		if rerr != nil {
			if searchCtx.Err() != nil {
				if len(fetchedOrigins) > 0 {
					break
				}
				return captureIDs, fetchedOrigins, queryUsed, capturedItems, searchCtx.Err()
			}
			log.Printf("capture router: fetch corroboration page %s: %v", r.URL, rerr)
			continue
		}
		var got researchtools.ReadResult
		if json.Unmarshal(raw, &got) != nil {
			continue
		}
		id := strings.TrimSpace(got.CaptureID)
		if id == "" {
			continue
		}
		if !got.New {
			// A Repeat capture (the page was already held) never counts as a
			// new independent origin or a search success.
			continue
		}
		captureIDs = append(captureIDs, id)
		pageURL := firstNonEmpty(got.URL, r.URL)
		// The stored capture's text alone decides the wire origin, here, on
		// the event membership (Title and Summary), in the EvidencePacket and
		// at the publish gate. The search result's snippet, and a result title
		// naming a wire, are not the capture's text and decide nothing.
		summary, lerr := readCaptureLeadComplete(searchCtx, rt.researchDeps.Captures, id, got.Blocks, func(b researchtools.ReadBlock) (string, string) { return b.Kind, b.Text }, got.Truncated, got.NextBlock)
		if lerr != nil {
			if searchCtx.Err() != nil {
				return captureIDs, fetchedOrigins, queryUsed, capturedItems, searchCtx.Err()
			}
			log.Printf("capture router: read corroboration lead %s: %v", id, lerr)
			continue
		}
		title := strings.TrimSpace(got.Title)
		if title == "" && wireOrigin(r.Title) == "" {
			title = r.Title
		}
		prov := captureProvenanceForRecord(pageURL, "", title, summary)
		if prov.Publisher != "" && prov.Origin != "" &&
			!existingPublishers[prov.Publisher] && !fetchedPublishers[prov.Publisher] &&
			!existingOrigins[prov.Origin] && !fetchedOrigins[prov.Origin] {
			fetchedOrigins[prov.Origin] = true
			fetchedPublishers[prov.Publisher] = true
		}
		// The search-discovered capture is enqueued by the caller after any
		// generation revalidation, never while routerGuard is held and never
		// for a stale settled generation.
		capturedItems = append(capturedItems, sourcegraph.CapturedItem{
			CaptureID: id, Title: title, URL: pageURL,
			Summary: summary, Metadata: map[string]string{"search_lineage_id": searchLineageID, "search_discovered": "true"},
		})
		if len(fetchedOrigins) >= need {
			// Objective achieved: stop reading further search results/pages.
			break
		}
	}
	return captureIDs, fetchedOrigins, queryUsed, capturedItems, nil
}

// readyCaptureInputs reads Store B's ready captures when the configured sink
// supports the ready list, returning event inputs for any not already held.
// It is bounded to a recent age window (24h) so a deploy never opens a
// historical backlog, fails closed on captures whose visibility/labels cannot
// be verified, excludes owner-private captures, and preserves source identity
// plus search_lineage_id/search_discovered metadata.
func (rt *Runtime) readyCaptureInputs(ctx context.Context, ownerID, computerID string) []eventInput {
	if rt == nil || rt.researchDeps == nil || rt.researchDeps.Captures == nil {
		return nil
	}
	lister, ok := rt.researchDeps.Captures.(researchtools.CaptureReadyLister)
	if !ok {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, eventReadyListTimeout)
	defer cancel()
	cutoff := time.Now().UTC().Add(-captureRouterReadyWindow)
	ans, err := lister.CaptureReadyList(callCtx, ownerID, computerID, cutoff.Format(time.RFC3339), 100)
	if err != nil || ans.Ready == nil {
		return nil
	}
	out := make([]eventInput, 0, len(ans.Ready.Captures))
	for _, c := range ans.Ready.Captures {
		id := strings.TrimSpace(c.CaptureID)
		if id == "" {
			continue
		}
		if c.Labels == nil {
			// Visibility could not be verified (old corpusd or unreadable
			// capture): fail closed.
			continue
		}
		valid := true
		for _, l := range *c.Labels {
			if !types.ValidLabel(l) {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		labels := types.NewLabelSet(*c.Labels...)
		if labels.OwnerPrivate() {
			continue
		}
		at := parseEventCaptureTime(c.FetchedAt)
		if at.IsZero() || at.Before(cutoff) {
			continue
		}
		lineage := strings.TrimSpace(c.SearchLineageID)
		search := c.SearchDiscovered || lineage != ""
		known := search || c.SearchProvenanceKnown
		meta := map[string]string{}
		switch {
		case search:
			if lineage != "" {
				meta["search_lineage_id"] = lineage
			}
			meta["search_discovered"] = "true"
		case !known:
			// Discovery provenance was not verified on the recovered capture:
			// fail closed so it can never count as spontaneous p0 corroboration.
			meta["search_discovered"] = "true"
			meta["search_provenance_unknown"] = "true"
		}
		if len(meta) == 0 {
			meta = nil
		}
		out = append(out, eventInput{
			Item: sourcegraph.CapturedItem{
				CaptureID: id, Title: c.Title, Summary: c.Lead, Outlet: c.Outlet, Language: c.Language,
				URL: c.URL, Metadata: meta,
			},
			SourceID: strings.TrimSpace(c.SourceID),
			At:       at,
			Research: strings.TrimSpace(c.SourceID) == sourcegraph.ReadSourceID,
			// Recording whether discovery provenance was verified (natural or
			// search) lets duplicate-input merges prefer this richer ready
			// record over a stripped live stub.
			SearchProvenanceKnown: known,
		})
	}
	return out
}
