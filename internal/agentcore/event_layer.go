package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/eventid"
	"github.com/yusefmosiah/go-choir/internal/jevbudget"
	"github.com/yusefmosiah/go-choir/internal/jevrecord"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
)

// The event layer's V1 (docs/reports/event-layer-at-ingestion-design-
// 2026-10-16.md; owner §24-§25). New captures from every source poll are
// queued and resolved together by Jev onto world events: no desk runs and
// no generative model. An event accumulates captures across outlets, so
// corroboration exists before any story does. V1 is a shadow: nothing
// reads the events except the event view; production still wakes per
// arrival until V3.
//
// Restarts: the queue and the index are memory only. A crash loses the
// queued captures, which stay visibly unresolved (no membership); nothing
// resolves them at boot. The index is rebuilt from the store on first use,
// which is a read, not a resumed obligation.

// Bounds. Vars so a test can shorten them.
var (
	eventFlushInterval = 60 * time.Second
	eventCallTimeout   = 30 * time.Second
	// eventNeighboursTimeout bounds the one neighbours request of a flush; its
	// answer is a shortlist, never a reason to hold the flush.
	eventNeighboursTimeout = 40 * time.Second
	// eventPeerMetaTimeout bounds the metadata read for unmapped neighbours.
	eventPeerMetaTimeout = 20 * time.Second
	// eventRetryBackoff is the wait before a transient Jev failure's captures
	// are asked again in the live process (Law L6: memory only, never a crash
	// resumer).
	eventRetryBackoff = 5 * time.Second
	// Per-phase bounds of a flush, so a slow store or corpusd ends the phase
	// with a log line instead of holding the router guard and the queue
	// (docs/problems/paper-capture-router-flush-stall-and-unbounded-load-2026-12-22.md).
	// eventIndexLoadTimeout covers both index reads; a load that fails leaves
	// the index unloaded and the flush's captures are retried.
	eventIndexLoadTimeout = 45 * time.Second
	// eventReadyListTimeout bounds Store B's ready list, and
	// eventUnmappedPeersTimeout all of one flush's unmapped-peer reads. Both
	// answers are optional to the flush.
	eventReadyListTimeout     = 15 * time.Second
	eventUnmappedPeersTimeout = 15 * time.Second
	// eventRouteContinueDelay is the wait before the pass that routes the
	// searches a flush left when its search slice ran out.
	eventRouteContinueDelay = 5 * time.Second
)

const (
	// eventMaxRetries bounds how many times a capture whose Jev call failed on
	// a transient dial/transport/5xx/refusal error is re-queued in this live
	// process. The counter lives only in memory.
	eventMaxRetries = 3
	// eventPeerChoices bounds the unmapped nearest-capture neighbours offered
	// as joinable peer captures to one capture's question.
	eventPeerChoices = 3
	// eventPeerMetaBatch is how many capture ids one metadata request names;
	// eventPeerMetaMax bounds the metadata reads of one flush.
	eventPeerMetaBatch = 200
	eventPeerMetaMax   = 200
	// eventPeerLeadMax bounds the bounded ReadCapture lead reads of one flush.
	// Every offered peer has its lead in Item.Summary before wireOrigin, and a
	// peer whose lead cannot be read is never offered or joined (fail closed).
	eventPeerLeadMax = 24
	// eventPeerLeadReadChars requests enough leading blocks (2000 chars) so a
	// short byline or caption block 0 never hides a wire dateline in block 1;
	// eventPeerInputFromRead still clips the extracted summary to eventSummaryRunes.
	eventPeerLeadReadChars = 2000
)

const (
	eventShortlistRecent = 30
	// eventShortlistVector is how many events a capture's own question offers
	// beyond the recent ones: the events whose member captures are nearest to it
	// by vector (station V5; it replaced the title-overlap slots, which a
	// reworded report of a known event could not reach, and the corroborated
	// overlap slot, which a later report of a developed story needed once about
	// 30 newer events had passed: the vector neighbours reach both).
	eventShortlistVector = 3
	// eventNeighbourLimit is how many nearest captures corpusd is asked for
	// each queued capture; they are mapped to events and the first
	// eventShortlistVector distinct events are offered.
	eventNeighbourLimit = 12
	// eventNeighbourBatch is the most captures one neighbours request names
	// (corpusd's bound, platform.captureNeighboursMaxIDs); a flush of more is
	// sent in the next request.
	eventNeighbourBatch = 5000
	// eventLinkChoices bounds the after_ choices one capture's question
	// offers: the known events sharing the most words with the capture.
	eventLinkChoices = 3
	// eventRecentHorizon bounds the recency slot; eventVectorHorizon bounds how
	// far back a capture's vector neighbours are searched, which reaches the
	// uncorroborated events a slow second report would otherwise miss (panel B2).
	eventRecentHorizon = 72 * time.Hour
	eventVectorHorizon = 14 * 24 * time.Hour
	// eventJoinP joins an event as a counted member; eventTentativeP up to
	// it attaches the capture as a tentative member, which never counts
	// toward the event's outlets and never mints a rival event (panel B1).
	// eventJoinP was 0.85; on staging every join from 0.85 to 0.92 was a
	// topic merge that faked a corroboration (docs/problems/
	// event-layer-false-merges-at-marginal-p-2026-10-16.md).
	eventJoinP      = 0.92
	eventTentativeP = 0.5
	// A call is bounded by the vendor's token limits (jevbudget), not by the
	// 24 KiB guard it had, which came from OpenRouter's "about 32,000 bytes"
	// long-context line (a design choice of 2026-11-12, see the Delivery rules in CLAUDE.md).
	eventSummaryRunes = 400
	eventRecentTitles = 2
	// eventIndexLoad bounds the rebuild read: the newest events and
	// memberships, by last write. A load costs about its row count, and
	// 10000/20000 rows of a large state.db held the router guard with no
	// bound (docs/problems/paper-capture-router-flush-stall-and-unbounded-load-2026-12-22.md).
	// An event past the window is not in memory: a late second report can
	// mint a second event.
	eventIndexLoadEvents      = 1500
	eventIndexLoadMemberships = 3000
)

// eventInput is one capture to resolve.
type eventInput struct {
	Item     sourcegraph.CapturedItem
	SourceID string
	At       time.Time
	// Research is true for a page a research desk read (choir.Read) or polled,
	// not one a source schedule captured.
	Research bool
	// ArrivalRecordID is the capture arrival record a source poll committed.
	ArrivalRecordID string
	// SourceDocID is the story a research read served, when known.
	SourceDocID string
	// Retries is the in-memory transient-failure retry count (never persisted).
	Retries int
	// SearchProvenanceKnown records whether a reconstructed capture's source
	// stated its discovery provenance (natural or search), used by neighbor
	// recovery to fail closed against p0 contamination. Not persisted.
	SearchProvenanceKnown bool
	// matchedStoryDoc is the held story Jev matched this capture to, set only
	// between the answer and the membership write.
	matchedStoryDoc    string
	noStoryProbability *float64
	// AskedBy is the event a corroboration search read this page for.
	AskedBy string
}

// eventResolveReport is what one resolution did.
type eventResolveReport struct {
	Calls        int
	Joined       int
	Tentative    int
	Minted       int
	Unresolved   int
	Corroborated []string
	CostUSD      float64
	// Created is each event's members this resolution wrote, by event id.
	Created map[string][]string
	// vec is the flush's vector neighbours (nil: none were asked for).
	vec *eventVectors
	// stories are the held stories the flush's calls offer.
	stories []storyCandidate
	// Queued is the questions the flush asked (each waiting capture once:
	// not a duplicate, not one that already had a membership); ResearchReads
	// the ones a research desk read or polled.
	Queued, ResearchReads int
	// ShortRecent is the recent slot's size. vectorEvents are the distinct
	// events the captures' vector neighbours led to across the flush's calls,
	// vectorOnlyEvts those the recent slot did not already offer.
	ShortRecent    int
	vectorEvents   map[string]bool
	vectorOnlyEvts map[string]bool
	// Retryable are the captures whose chunk failed transiently and may be
	// re-queued once inside the live process by drainEventQueue.
	Retryable []eventInput
	// Deferred is the routing actions left for a later pass.
	Deferred int
	// The flush's wall time by phase: load is the ready list and the index
	// load, vec the neighbours and their peers, jev the calls and their
	// membership writes, route the Capture Router.
	LoadDur, VecDur, JevDur, RouteDur time.Duration
}

// eventSummary is an event as the index holds it.
type eventSummary struct {
	EventID      string    `json:"event_id"`
	Headline     string    `json:"headline"`
	Outlets      []string  `json:"outlets"`
	Origins      int       `json:"origins"`
	Members      int       `json:"members"`
	Tentative    int       `json:"tentative"`
	Corroborated bool      `json:"corroborated"`
	FirstSeen    time.Time `json:"first_seen"`
	LastSeen     time.Time `json:"last_seen"`
	Titles       []string  `json:"titles"`
	CaptureIDs   []string  `json:"capture_ids"`
	// SearchLineages are the corroboration-search lineages any counted member
	// carries; SearchDiscoveredOrigins counts origins contributed by
	// search-discovered captures (separated from natural corroboration).
	SearchLineages          []string `json:"search_lineages,omitempty"`
	SearchDiscoveredOrigins int      `json:"search_discovered_origins,omitempty"`
	// Follows is the earlier event this one is a later development of.
	Follows string `json:"follows,omitempty"`
}

type eventView struct {
	ev       store.WorldEvent
	titles   []string
	captures []string
	outlets  map[string]bool
	origins  map[string]bool
	// searchLineages maps each search lineage a counted member carries.
	searchLineages map[string]bool
	// searchDiscoveredOrigins maps origins contributed only by search-discovered
	// captures, so outcomes can separate them from natural corroboration.
	searchDiscoveredOrigins map[string]bool
	members                 int
	tentative               int
	last                    time.Time
	// memberships are the event's members, counted and tentative, in
	// resolution order (the events API lists them).
	memberships []store.EventMembership
	// corroboratedAt is when the membership that made it corroborated
	// was resolved.
	corroboratedAt time.Time
	// matchedStory is the first counted member's held-story match.
	matchedStory string
}

func (v *eventView) corroborated() bool { return lawL9Corroborated(v.outlets, v.origins) }

// eventMembershipPublisher is the strict Law L9 publisher key of a membership:
// a choir-owned host, aggregator, shortener, proxy/platform or bare wire tag
// names no independent publisher. It reads the capture URL first and only
// falls back to a stored outlet string when the URL is empty, so already
// stored outlet.Of keys (choir.news, ycombinator.com, t.me/...) are recounted
// strictly too.
func eventMembershipPublisher(m store.EventMembership) string {
	if m.Tentative {
		return ""
	}
	return strictPublisherKey(m.URL, m.Outlet)
}

// eventMembershipCountedOrigin is what one membership contributes to its
// event's corroboration after strict recounting: its wire origin (one origin
// however many outlets carry it), else its strict publisher key.
func eventMembershipCountedOrigin(m store.EventMembership) (publisher, origin string) {
	publisher = eventMembershipPublisher(m)
	if publisher == "" {
		return "", ""
	}
	origin = strings.TrimSpace(m.Origin)
	if origin == "" {
		origin = publisher
	}
	return publisher, origin
}

func (v *eventView) apply(m store.EventMembership) {
	if m.CapturedAt.After(v.last) {
		v.last = m.CapturedAt
	}
	v.memberships = append(v.memberships, m)
	if m.Tentative {
		v.tentative++
		return
	}
	v.members++
	if v.matchedStory == "" {
		v.matchedStory = strings.TrimSpace(m.MatchedStoryDoc)
	}
	v.titles = append(v.titles, m.Title)
	v.captures = append(v.captures, m.CaptureID)
	if publisher, origin := eventMembershipCountedOrigin(m); origin != "" {
		was := v.corroborated()
		v.outlets[publisher] = true
		v.origins[origin] = true
		if m.SearchLineageID != "" {
			if v.searchLineages == nil {
				v.searchLineages = map[string]bool{}
			}
			v.searchLineages[m.SearchLineageID] = true
		}
		if m.SearchDiscovered || m.SearchLineageID != "" {
			if v.searchDiscoveredOrigins == nil {
				v.searchDiscoveredOrigins = map[string]bool{}
			}
			v.searchDiscoveredOrigins[origin] = true
		}
		if !was && v.corroborated() {
			v.corroboratedAt = m.ResolvedAt
			if v.corroboratedAt.IsZero() {
				v.corroboratedAt = m.CapturedAt
			}
		}
	}
}

func (v *eventView) summary() eventSummary {
	s := eventSummary{EventID: v.ev.EventID, Headline: v.ev.Headline, Origins: len(v.origins), Members: v.members,
		Tentative: v.tentative, Corroborated: v.corroborated(), FirstSeen: v.ev.FirstSeen, LastSeen: v.last,
		Titles: append([]string(nil), v.titles...), CaptureIDs: append([]string(nil), v.captures...), Follows: v.ev.Follows}
	for o := range v.outlets {
		s.Outlets = append(s.Outlets, o)
	}
	for l := range v.searchLineages {
		s.SearchLineages = append(s.SearchLineages, l)
	}
	sort.Strings(s.SearchLineages)
	s.SearchDiscoveredOrigins = len(v.searchDiscoveredOrigins)
	sort.Strings(s.Outlets)
	return s
}

type eventIndex struct {
	mu        sync.Mutex // held for a whole resolution: chunks and flushes run in order
	loaded    bool
	events    map[string]*eventView
	byCapture map[string]string
}

type eventQueue struct {
	items    []eventInput
	timer    *time.Timer
	inFlight bool // one flush at a time drains the queue, in order
	// retry holds captures whose Jev call failed transiently, waiting for the
	// bounded in-process retry timer (memory only; never resumed at boot).
	retry      []eventInput
	retryTimer *time.Timer
	// continueTimer arms the pass for searches a flush left behind; routeDue
	// says that pass is due, with or without new captures.
	continueTimer *time.Timer
	routeDue      bool
}

// eventLayer is the runtime's event-layer state.
type eventLayer struct {
	mu      sync.Mutex
	indexes map[string]*eventIndex
	queues  map[string]*eventQueue
	stopped bool
	ctx     context.Context
	cancel  context.CancelFunc
	// lastFlushAt is when the last completed event-layer flush finished
	// (UnixNano, 0 before the first flush this boot). Read by the compact
	// telemetry route; in memory only, a restart resets it.
	lastFlushAt atomic.Int64
}

// recordEventFlushCompleted stamps a completed event-layer flush for the
// compact telemetry route.
func (rt *Runtime) recordEventFlushCompleted(at time.Time) {
	if rt == nil {
		return
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	rt.events.lastFlushAt.Store(at.UTC().UnixNano())
}

// lastEventFlushCompleted is the last completed event-layer flush this boot,
// or the zero time before the first flush.
func (rt *Runtime) lastEventFlushCompleted() time.Time {
	if rt == nil {
		return time.Time{}
	}
	ns := rt.events.lastFlushAt.Load()
	if ns <= 0 {
		return time.Time{}
	}
	return time.Unix(0, ns).UTC()
}

func eventKey(ownerID, computerID string) string { return ownerID + "\x00" + computerID }

func (rt *Runtime) eventIndexFor(ownerID, computerID string) *eventIndex {
	rt.events.mu.Lock()
	defer rt.events.mu.Unlock()
	if rt.events.indexes == nil {
		rt.events.indexes = map[string]*eventIndex{}
	}
	key := eventKey(ownerID, computerID)
	idx := rt.events.indexes[key]
	if idx == nil {
		idx = &eventIndex{events: map[string]*eventView{}, byCapture: map[string]string{}}
		rt.events.indexes[key] = idx
	}
	return idx
}

// loadLocked rebuilds the index from the store once. The caller holds
// idx.mu.
func (idx *eventIndex) loadLocked(ctx context.Context, s *store.Store, ownerID, computerID string) error {
	if idx.loaded {
		return nil
	}
	ctx, cancel := context.WithTimeout(withKindReader(ctx, "choir.world_event"), eventIndexLoadTimeout)
	defer cancel()
	started := time.Now()
	log.Print("event layer: index_load begin")
	failed := func(what string, err error) error {
		log.Printf("event layer: index_load end error=%q dur=%s", what+": "+err.Error(), time.Since(started).Round(time.Millisecond))
		return fmt.Errorf("event layer: load %s: %w", what, err)
	}
	events, err := s.RecentWorldEvents(ctx, ownerID, computerID, eventIndexLoadEvents)
	if err != nil {
		return failed("events", err)
	}
	memberships, err := s.RecentEventMemberships(ctx, ownerID, computerID, eventIndexLoadMemberships)
	if err != nil {
		return failed("memberships", err)
	}
	for _, ev := range events {
		idx.events[ev.EventID] = &eventView{ev: ev, outlets: map[string]bool{}, origins: map[string]bool{}, last: ev.FirstSeen}
	}
	for _, m := range memberships {
		idx.byCapture[m.CaptureID] = m.EventID
		if v := idx.events[m.EventID]; v != nil {
			v.apply(m)
		}
	}
	// An event whose memberships fell past the load cap still counts its
	// opener's outlet, so a slow second report corroborates it (code
	// review, Gemini). The opener's wire origin is not on the event; the
	// outlet stands in for it.
	for _, v := range idx.events {
		if v.members == 0 && v.ev.OpenedOutlet != "" {
			if pub := wmCapturePublisherKey("", v.ev.OpenedOutlet); pub != "" {
				v.members = 1
				v.outlets[pub] = true
				v.origins[pub] = true
			}
		}
	}
	idx.loaded = true
	log.Printf("event layer: index_load end events=%d memberships=%d dur=%s", len(events), len(memberships), time.Since(started).Round(time.Millisecond))
	return nil
}

// eventSummary returns one event as the index holds it.
func (rt *Runtime) eventSummary(ctx context.Context, ownerID, computerID, eventID string) (eventSummary, bool) {
	if rt == nil || rt.store == nil {
		return eventSummary{}, false
	}
	idx := rt.eventIndexFor(ownerID, computerID)
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if err := idx.loadLocked(ctx, rt.store, ownerID, computerID); err != nil {
		log.Printf("%v", err)
		return eventSummary{}, false
	}
	v := idx.events[eventID]
	if v == nil {
		return eventSummary{}, false
	}
	return v.summary(), true
}

// eventID is a minted event's identity: its opening capture, so a retried
// mint is the same event.
func eventID(computerID, openingCaptureID string) string {
	return eventid.ID(computerID, openingCaptureID)
}

type eventResolveOptions struct {
	// IncludeReady appends Store B's ready captures; recovery sweeps disable it
	// so the sweep stays inside its bounded page and capture budget.
	IncludeReady bool
	// Route runs the live Capture Router over the events this resolution
	// touched. Recovery sweeps disable it and route one combined view list
	// themselves while holding the shared router guard.
	Route bool
	// guard is the owner's router guard as this resolution takes and frees it
	// around its store commits and routing. Nil: the caller holds the guard
	// for the whole resolution, and it is never taken or freed here.
	guard *eventGuard
}

// eventGuard is the router guard of one live resolution: held only while it
// commits memberships and routes, free across every network call, so finished
// corroboration searches are applied while Jev or corpusd answers. A nil
// eventGuard does nothing.
//
// Lock order, the same everywhere:
//
//	eventResolveMu -> routerGuard -> eventIndex.mu -> leaf locks
//	(events.mu, routerRetryMu, routerSearchMu, routerSearchPool.mu)
//
// eventResolveMu is never taken while routerGuard or idx.mu is held, and
// routerGuard is never taken while idx.mu is held. Only a holder of
// eventResolveMu (a live flush, a recovery tick) mutates the event index, so a
// request built against it still matches it when the answer is committed,
// whatever held routerGuard in between.
type eventGuard struct {
	mu   *sync.Mutex
	held bool
	// committed is set by a membership commit; exposed once the guard was
	// freed after one, so another pass may have routed those generations.
	committed, exposed bool
}

func (g *eventGuard) lock() {
	if g != nil && !g.held {
		g.mu.Lock()
		g.held = true
	}
}

func (g *eventGuard) unlock() {
	if g != nil && g.held {
		g.exposed = g.exposed || g.committed
		g.held = false
		g.mu.Unlock()
	}
}

// resolveEvents is the live event-layer entry point. It holds the owner's
// eventResolveMu for the whole resolution and routing pass: live flushes run
// one at a time, and the background recovery sweep skips this owner, so it
// never reconciles a claim the live router minted. The router guard is taken
// only to commit and to route (eventGuard).
func (rt *Runtime) resolveEvents(ctx context.Context, ownerID, computerID string, inputs []eventInput) (eventResolveReport, error) {
	if rt == nil || rt.store == nil {
		return eventResolveReport{}, fmt.Errorf("event layer: no store")
	}
	resolving := rt.eventResolveMuFor(ownerID, computerID)
	resolving.Lock()
	defer resolving.Unlock()
	guard := &eventGuard{mu: rt.routerGuardFor(ownerID, computerID)}
	defer guard.unlock()
	return rt.resolveEventsWithOptions(ctx, ownerID, computerID, inputs, eventResolveOptions{IncludeReady: true, Route: true, guard: guard})
}

// resolveEventsForRecoveryLocked is the recovery sweep's resolution path. The
// caller holds the owner's eventResolveMu and router guard, keeps both across
// this call, and routes touched views itself.
func (rt *Runtime) resolveEventsForRecoveryLocked(ctx context.Context, ownerID, computerID string, inputs []eventInput) (eventResolveReport, error) {
	return rt.resolveEventsWithOptions(ctx, ownerID, computerID, inputs, eventResolveOptions{})
}

// resolveEventsWithOptions resolves inputs onto events, in chunks, in order. A capture
// that already has a membership is skipped, so a retry makes no call. A
// failed call leaves its chunk's captures unresolved.
func (rt *Runtime) resolveEventsWithOptions(ctx context.Context, ownerID, computerID string, inputs []eventInput, opts eventResolveOptions) (eventResolveReport, error) {
	var report eventResolveReport
	if rt == nil || rt.store == nil {
		return report, fmt.Errorf("event layer: no store")
	}
	judge := rt.candidateJudge
	if judge == nil {
		return report, fmt.Errorf("event layer: no Jev judge")
	}
	phase := time.Now()
	// Store B's ready captures (when the configured sink answers the ready
	// list) join this flush's inputs; eventPendingLocked dedupes captures
	// already held or queued and prefers the richer capture metadata.
	if opts.IncludeReady {
		if ready := rt.readyCaptureInputs(ctx, ownerID, computerID); len(ready) > 0 {
			inputs = append(append([]eventInput(nil), inputs...), ready...)
		}
	}
	idx := rt.eventIndexFor(ownerID, computerID)
	// The vector shortlist is fetched before the index is held: the request
	// can take its whole timeout, and the management Stories read waits on
	// idx.mu (eventSummary). It is one request for every waiting capture
	// (never the embedder, never a reason to stop: an answer that is not there
	// is named in the journal line and the flush goes on with the recent events).
	idx.mu.Lock()
	err := idx.loadLocked(ctx, rt.store, ownerID, computerID)
	waiting := eventPendingLocked(idx, inputs)
	idx.mu.Unlock()
	report.LoadDur = time.Since(phase)
	if err != nil {
		return report, err
	}
	phase = time.Now()
	report.vec = rt.eventNeighbours(ctx, ownerID, computerID, waiting)
	rt.eventFetchUnmappedPeers(ctx, ownerID, computerID, idx, waiting, report.vec)
	if len(waiting) > 0 {
		report.stories = rt.eventStoryCandidatesFor(ctx, ownerID, computerID, waiting)
	}
	report.VecDur = time.Since(phase)
	phase = time.Now()
	idx.mu.Lock()
	pending := eventPendingLocked(idx, inputs)
	if len(pending) > 0 {
		rt.paperFunnel.captures.Add(int64(len(pending)))
	}
	report.Queued = len(pending)
	for _, in := range pending {
		if in.Research {
			report.ResearchReads++
		}
	}
	// The fewest calls: the longest run of waiting captures whose one request
	// fits the vendor's limits (jevbudget: 255 choices a question, 64k tokens a
	// request, 32k state plus a question); a split names its limit in the log.
	var chunks [][]eventInput
	if len(pending) > 0 {
		now := time.Now().UTC()
		bounds := [][2]int{}
		for lo := 0; lo < len(pending); {
			hi := len(pending)
			sub, err := planJevCalls("event_layer", hi-lo, func(a, b int) (json.RawMessage, map[string]json.RawMessage, error) {
				state, questions, _ := eventBuildChunk(idx, report.vec, pending[lo+a:lo+b], now)
				return state, questions, nil
			})
			if err != nil || len(sub.Ranges) == 0 {
				bounds = append(bounds, [2]int{lo, hi})
				lo = hi
				continue
			}
			// Only the first range is taken: the next is planned after this
			// one, against the events it will have minted.
			first := sub.Ranges[0]
			bounds = append(bounds, [2]int{lo + first[0], lo + first[1]})
			lo += first[1]
		}
		for _, b := range bounds {
			chunks = append(chunks, pending[b[0]:b[1]])
		}
	}
	// One call for every waiting capture; a split (past the choices or the
	// token limits) is rare and asks the next chunk after the previous one
	// committed, so it sees the events that chunk minted.
	// Each call has its own deadline, so a long flush never starves the chunks
	// behind it. A chunk whose call fails is asked again and halved
	// (resolveEventChunkAt, jev_failure.go); what still fails leaves its
	// captures unresolved (counted in report.Unresolved, and transient
	// failures are also named in report.Retryable for a bounded live retry).
	// idx.mu and the router guard are released across each Jev network call and
	// retry backoff so eventSummary readers and corroboration completions never
	// wait behind model latency; index mutations still happen under both.
	for _, chunk := range chunks {
		// Each call has its own deadline (scaled to its size); a flush has none, so
		// retries and halves never starve the chunks behind it.
		chunkCtx, cancel := context.WithCancel(ctx)
		rt.resolveEventChunk(chunkCtx, idx, opts.guard, ownerID, computerID, chunk, &report)
		cancel()
	}
	touched := eventTouchedForShadow(idx, report)
	idx.mu.Unlock()
	report.JevDur = time.Since(phase)
	// Route only the events this live flush touched; plus any in-memory
	// retry queue from failed flushes in this process inside routeTouchedEvents.
	// Never retroactively route pre-cutover historical events.
	if opts.Route {
		phase = time.Now()
		opts.guard.lock()
		// Fresh lets the router skip its terminal-outcome read, which holds
		// only while the guard has not been free since the commit.
		if opts.guard != nil && opts.guard.exposed {
			for i := range touched {
				touched[i].Fresh = false
			}
		}
		report.Deferred = len(rt.routeTouchedEventsLocked(ctx, ownerID, computerID, touched))
		report.RouteDur = time.Since(phase)
	}
	return report, nil
}

// eventFetchUnmappedPeers reads bounded capture metadata for the nearest
// neighbour captures that map to no event yet, so their questions can offer
// them as joinable peer captures in the same single Jev call. The read is
// best-effort and never fails the flush.
func (rt *Runtime) eventFetchUnmappedPeers(ctx context.Context, ownerID, computerID string, idx *eventIndex, waiting []eventInput, vec *eventVectors) {
	if vec == nil || vec.Unavailable != "" || len(waiting) == 0 {
		return
	}
	pending := map[string]bool{}
	for _, in := range waiting {
		if id := strings.TrimSpace(in.Item.CaptureID); id != "" {
			pending[id] = true
		}
	}
	idx.mu.Lock()
	seen := map[string]bool{}
	var need []string
	for _, in := range waiting {
		id := strings.TrimSpace(in.Item.CaptureID)
		// Bound one capture's unmapped neighbour metadata candidates to the
		// peer slots its question can offer, so one stale neighbour list cannot
		// spend the flush's metadata request or crowd the story questions.
		taken := 0
		for _, nid := range vec.nearOf(id) {
			nid = strings.TrimSpace(nid)
			if nid == "" || nid == id || pending[nid] || seen[nid] {
				continue
			}
			if idx.byCapture[nid] != "" {
				continue
			}
			seen[nid] = true
			need = append(need, nid)
			taken++
			if taken >= eventPeerChoices || len(need) >= eventPeerMetaMax {
				break
			}
		}
		if len(need) >= eventPeerMetaMax {
			break
		}
	}
	idx.mu.Unlock()
	if len(need) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, eventUnmappedPeersTimeout)
	defer cancel()
	vec.peers = rt.fetchEventPeerMeta(ctx, ownerID, computerID, need)
}

func parseEventCaptureTime(vals ...string) time.Time {
	for _, v := range vals {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
			if t, err := time.Parse(layout, v); err == nil {
				return t.UTC()
			}
		}
	}
	return time.Time{}
}

// captureSearchMetadata builds the Item.Metadata carrying a recovered peer's
// discovery provenance. An explicit search lineage/discovery is preserved; a
// capture whose provenance was not verified fails closed as non-spontaneous
// so it can never contaminate the p0 natural-corroboration posterior.
func captureSearchMetadata(lineage string, discovered, known bool) (map[string]string, bool) {
	lineage = strings.TrimSpace(lineage)
	if lineage != "" || discovered {
		meta := map[string]string{"search_discovered": "true"}
		if lineage != "" {
			meta["search_lineage_id"] = lineage
		}
		return meta, true
	}
	if known {
		return nil, true
	}
	return map[string]string{"search_discovered": "true", "search_provenance_unknown": "true"}, false
}

func copyEventInputMetadata(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func eventInputFromWebCaptureMetadata(id string, meta objectgraph.WebCaptureMetadata) eventInput {
	id = strings.TrimSpace(id)
	url := firstNonEmpty(strings.TrimSpace(meta.URL), strings.TrimSpace(meta.CanonicalURL))
	sourceID := strings.TrimSpace(meta.SourceID)
	at := parseEventCaptureTime(meta.PublishedAt, meta.FetchedAt)
	if at.IsZero() {
		at = time.Now().UTC()
	}
	lineage := strings.TrimSpace(meta.SearchLineageID)
	discovered := meta.SearchDiscovered || lineage != ""
	known := discovered || meta.SearchProvenanceKnown
	metadata, provenanceKnown := captureSearchMetadata(lineage, discovered, known)
	return eventInput{
		Item: sourcegraph.CapturedItem{
			CaptureID: id, Title: strings.TrimSpace(meta.Title), URL: url,
			Language: strings.TrimSpace(meta.Language), PublishedAt: strings.TrimSpace(meta.PublishedAt),
			Metadata: metadata,
		},
		SourceID: sourceID,
		At:       at,
		Research: sourceID == sourcegraph.ReadSourceID,
		// Neighbor recovery must never count a capture with unverified
		// discovery provenance as spontaneous natural corroboration.
		SearchProvenanceKnown: provenanceKnown,
	}
}

// eventPeerInputFromRead parses one bounded ReadCapture payload into a peer
// eventInput with its lead in Item.Summary (body text, else the joined
// non-heading blocks, clipped to eventSummaryRunes). ok is false when the
// payload has no readable lead, so an unread peer is never offered or joined.
func eventPeerInputFromRead(id string, raw json.RawMessage) (eventInput, bool) {
	id = strings.TrimSpace(id)
	var got struct {
		URL                   string `json:"url"`
		Title                 string `json:"title"`
		SourceID              string `json:"source_id"`
		PublishedAt           string `json:"published_at"`
		FetchedAt             string `json:"fetched_at"`
		SearchLineageID       string `json:"search_lineage_id"`
		SearchDiscovered      bool   `json:"search_discovered"`
		SearchProvenanceKnown bool   `json:"search_provenance_known"`
		Body                  string `json:"body"`
		Blocks                []struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		return eventInput{}, false
	}
	// Same fail-closed visibility check as live routing and recovery
	// hydration: a neighbour returned by vector search is never offered to
	// the judge or added to candidates unless its labels are present, valid,
	// and not owner-private.
	rec, ok := parseRouterCaptureRecord(raw)
	if !ok {
		return eventInput{}, false
	}
	labels, verified := verifiedRouterCaptureLabels(rec)
	if !verified || labels.OwnerPrivate() {
		return eventInput{}, false
	}
	summary := strings.TrimSpace(got.Body)
	if summary == "" {
		var parts []string
		for _, b := range got.Blocks {
			if strings.EqualFold(strings.TrimSpace(b.Kind), "heading") {
				continue
			}
			t := strings.Join(strings.Fields(b.Text), " ")
			if t == "" {
				continue
			}
			parts = append(parts, t)
			if len([]rune(strings.Join(parts, " "))) >= eventSummaryRunes {
				break
			}
		}
		summary = strings.Join(parts, " ")
	}
	summary = intakeClip(summary, eventSummaryRunes)
	if strings.TrimSpace(summary) == "" {
		return eventInput{}, false
	}
	sourceID := strings.TrimSpace(got.SourceID)
	lineage := strings.TrimSpace(got.SearchLineageID)
	discovered := got.SearchDiscovered || lineage != ""
	known := discovered || got.SearchProvenanceKnown
	metadata, provenanceKnown := captureSearchMetadata(lineage, discovered, known)
	return eventInput{
		Item: sourcegraph.CapturedItem{
			CaptureID: id, Title: strings.TrimSpace(got.Title),
			URL: strings.TrimSpace(got.URL), Summary: summary, Metadata: metadata,
		},
		SourceID:              sourceID,
		At:                    parseEventCaptureTime(got.PublishedAt, got.FetchedAt),
		Research:              sourceID == sourcegraph.ReadSourceID,
		SearchProvenanceKnown: provenanceKnown,
	}, true
}

// fetchEventPeerMeta reads metadata and a bounded lead for unmapped neighbour
// captures: one corpusd capture-search request per batch when the sink offers
// it, else one bounded ReadCapture per capture. Every offered peer's bounded
// lead (at most eventPeerLeadMax reads a flush) is in Item.Summary before
// wireOrigin so a wire lead on a peer is never missed, and a peer whose lead
// cannot be read is not returned (fail closed: it is never offered, joined or
// counted as an independent origin). Every failure is silent (no peers offered).
func (rt *Runtime) fetchEventPeerMeta(ctx context.Context, ownerID, computerID string, ids []string) map[string]eventInput {
	out := map[string]eventInput{}
	if rt == nil || rt.researchDeps == nil || len(ids) == 0 {
		return out
	}
	captures := rt.researchDeps.Captures
	if captures == nil {
		return out
	}
	sink, ok := captures.(researchtools.CaptureSink)
	if !ok {
		return out
	}
	readLead := func(id string, base eventInput) (eventInput, bool) {
		callCtx, cancel := context.WithTimeout(ctx, eventPeerMetaTimeout)
		raw, err := sink.ReadCapture(callCtx, id, 0, eventPeerLeadReadChars)
		cancel()
		if err != nil || len(raw) == 0 {
			return eventInput{}, false
		}
		in, ok := eventPeerInputFromRead(id, raw)
		if !ok {
			return eventInput{}, false
		}
		// Preserve the base capture's search/discovery provenance when the
		// bounded read answer does not carry it; an explicit base provenance
		// (search lineage or verified-natural marker) wins over a missing one.
		readSearch := in.SearchProvenanceKnown && len(in.Item.Metadata) > 0 &&
			!strings.EqualFold(strings.TrimSpace(in.Item.Metadata["search_provenance_unknown"]), "true")
		baseSearch := base.SearchProvenanceKnown && len(base.Item.Metadata) > 0 &&
			!strings.EqualFold(strings.TrimSpace(base.Item.Metadata["search_provenance_unknown"]), "true")
		if baseSearch && !readSearch {
			in.Item.Metadata = copyEventInputMetadata(base.Item.Metadata)
			in.SearchProvenanceKnown = true
		} else if !in.SearchProvenanceKnown && base.SearchProvenanceKnown {
			in.Item.Metadata = copyEventInputMetadata(base.Item.Metadata)
			in.SearchProvenanceKnown = true
		}
		// Merge search_lineage_id independently: a read answer marked
		// search_discovered with an empty lineage must not drop the base
		// capture's lineage.
		if strings.TrimSpace(in.Item.Metadata["search_lineage_id"]) == "" &&
			strings.TrimSpace(base.Item.Metadata["search_lineage_id"]) != "" {
			if in.Item.Metadata == nil {
				in.Item.Metadata = map[string]string{}
			}
			in.Item.Metadata["search_lineage_id"] = strings.TrimSpace(base.Item.Metadata["search_lineage_id"])
			in.Item.Metadata["search_discovered"] = "true"
			in.SearchProvenanceKnown = true
		}
		if in.Item.Title == "" {
			in.Item.Title = base.Item.Title
		}
		if in.Item.URL == "" {
			in.Item.URL = base.Item.URL
		}
		if in.SourceID == "" {
			in.SourceID = base.SourceID
			in.Research = base.Research
		}
		if in.At.IsZero() {
			in.At = base.At
		}
		if in.At.IsZero() {
			in.At = time.Now().UTC()
		}
		return in, true
	}
	if searcher, ok := captures.(researchtools.CaptureSearcher); ok {
		baseByID := map[string]eventInput{}
		for lo := 0; lo < len(ids); lo += eventPeerMetaBatch {
			end := min(lo+eventPeerMetaBatch, len(ids))
			callCtx, cancel := context.WithTimeout(ctx, eventPeerMetaTimeout)
			ans, err := searcher.SearchCaptures(callCtx, researchtools.CaptureSearchQuery{
				OwnerID: ownerID, ComputerID: computerID, Need: 1, Candidates: 1, IDs: ids[lo:end],
			})
			cancel()
			if err != nil {
				log.Printf("event layer: neighbour metadata unavailable: %v", err)
				continue
			}
			for _, obj := range ans.Objects {
				meta, err := objectgraph.WebCaptureMetadataFromObject(obj)
				if err != nil {
					var loose struct {
						URL                   string `json:"url"`
						CanonicalURL          string `json:"canonical_url"`
						Title                 string `json:"title"`
						SourceID              string `json:"source_id"`
						PublishedAt           string `json:"published_at"`
						FetchedAt             string `json:"fetched_at"`
						Language              string `json:"language"`
						SearchLineageID       string `json:"search_lineage_id"`
						SearchDiscovered      bool   `json:"search_discovered"`
						SearchProvenanceKnown bool   `json:"search_provenance_known"`
					}
					if json.Unmarshal(obj.Metadata, &loose) != nil || (strings.TrimSpace(loose.URL) == "" && strings.TrimSpace(loose.CanonicalURL) == "") {
						continue
					}
					meta = objectgraph.WebCaptureMetadata{
						URL: loose.URL, CanonicalURL: loose.CanonicalURL, Title: loose.Title,
						SourceID: loose.SourceID, PublishedAt: loose.PublishedAt, FetchedAt: loose.FetchedAt, Language: loose.Language,
						SearchLineageID: loose.SearchLineageID, SearchDiscovered: loose.SearchDiscovered,
						SearchProvenanceKnown: loose.SearchProvenanceKnown,
					}
				}
				in := eventInputFromWebCaptureMetadata(obj.CanonicalID, meta)
				if in.Item.CaptureID != "" {
					baseByID[in.Item.CaptureID] = in
				}
			}
		}
		attempts := 0
		for _, rawID := range ids {
			if attempts >= eventPeerLeadMax {
				break
			}
			id := strings.TrimSpace(rawID)
			if id == "" {
				continue
			}
			base, ok := baseByID[id]
			if !ok {
				continue
			}
			attempts++
			in, ok := readLead(id, base)
			if !ok {
				continue
			}
			out[id] = in
		}
		return out
	}
	if len(ids) > eventPeerLeadMax {
		ids = ids[:eventPeerLeadMax]
	}
	for _, rawID := range ids {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if in, ok := readLead(id, eventInput{}); ok {
			out[id] = in
		}
	}
	return out
}

// eventShadowView is the read-only snapshot of one touched event used by the
// shadow-router log after a flush.
type eventShadowView struct {
	EventID        string
	Headline       string
	OpenedBy       string
	Follows        string
	Origins        map[string]bool
	Publishers     map[string]bool
	Members        []store.EventMembership
	CountedMembers int
	SearchLineages []string
	LastSeen       time.Time
	// SearchTries is how often this view's search could not be made; the
	// untried go first.
	SearchTries int
	// MatchedStoryDoc is the held story Jev judged this incident to be
	// already; the router re-verifies it.
	MatchedStoryDoc string
	// Fresh is true for an event generation whose membership was written by
	// this live resolution. No outcome record can exist for that generation
	// yet, so the router may skip its terminal-outcome store read.
	Fresh bool
}

func eventViewShadow(id string, v *eventView) eventShadowView {
	origins := make(map[string]bool, len(v.origins))
	for o := range v.origins {
		origins[o] = true
	}
	publishers := make(map[string]bool, len(v.outlets))
	for o := range v.outlets {
		publishers[o] = true
	}
	lineages := make([]string, 0, len(v.searchLineages))
	for l := range v.searchLineages {
		lineages = append(lineages, l)
	}
	sort.Strings(lineages)
	return eventShadowView{
		EventID: id, Headline: v.ev.Headline, OpenedBy: strings.TrimSpace(v.ev.OpenedBy), Follows: v.ev.Follows, Origins: origins, Publishers: publishers,
		Members:        append([]store.EventMembership(nil), v.memberships...),
		CountedMembers: v.members,
		SearchLineages: lineages,
		LastSeen:       v.last,

		MatchedStoryDoc: firstNonEmpty(strings.TrimSpace(v.ev.MatchedStoryDoc), v.matchedStory),
	}
}

func eventTouchedForShadow(idx *eventIndex, report eventResolveReport) []eventShadowView {
	if len(report.Created) == 0 {
		return nil
	}
	ids := make([]string, 0, len(report.Created))
	for id := range report.Created {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]eventShadowView, 0, len(ids))
	for _, id := range ids {
		if v := idx.events[id]; v != nil {
			view := eventViewShadow(id, v)
			created := make(map[string]bool, len(report.Created[id]))
			for _, cid := range report.Created[id] {
				if cid = strings.TrimSpace(cid); cid != "" {
					created[cid] = true
				}
			}
			// Fresh holds only when this flush added a non-tentative member
			// (which changes eventMembershipFingerprint and routerDecisionID).
			// A tentative-only join leaves the fingerprint unchanged, so the
			// router must check routerEventDispositionTerminal before acting.
			for _, m := range view.Members {
				if !m.Tentative && created[strings.TrimSpace(m.CaptureID)] {
					view.Fresh = true
					break
				}
			}
			out = append(out, view)
		}
	}
	return out
}

// logEventShadowRoutes is retained as the read-only shadow log helper used by
// tests that want only the decision text; production routing runs through
// routeTouchedEvents (capture_router.go).
func (rt *Runtime) logEventShadowRoutes(ctx context.Context, ownerID, computerID string, views []eventShadowView) {
	rt.routeTouchedEvents(ctx, ownerID, computerID, views)
}

// eventCandidates are the known events a chunk's questions offer: the recent
// events every question offers, and each capture's own vector neighbours.
type eventCandidates struct {
	shared []*eventView
	own    [][]*eventView // by capture of the chunk
	// peers are the unmapped nearest-capture neighbours each capture's question
	// may offer as joinable captures (by capture of the chunk).
	peers [][]eventInput
	// reached is every event the vector neighbours led to, among them those the
	// recent slot already offered (which the own lists leave out).
	reached map[*eventView]bool
}

func (c *eventCandidates) peersOf(j int) []eventInput {
	if j < 0 || j >= len(c.peers) {
		return nil
	}
	return c.peers[j]
}

// of is the events capture j's question offers, shared ones first.
func (c *eventCandidates) of(j int) []*eventView {
	out := append([]*eventView(nil), c.shared...)
	if j < len(c.own) {
		out = append(out, c.own[j]...)
	}
	return out
}

// union is every event any question offers, shared ones first, each once.
func (c *eventCandidates) union() []*eventView {
	out := append([]*eventView(nil), c.shared...)
	seen := map[*eventView]bool{}
	for _, v := range out {
		seen[v] = true
	}
	for _, own := range c.own {
		for _, v := range own {
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

// dropLast removes the weakest candidate of a one-capture chunk: its last
// vector neighbour, else the last recent event. It reports whether one was left.
func (c *eventCandidates) dropLast() bool {
	for j := len(c.own) - 1; j >= 0; j-- {
		if n := len(c.own[j]); n > 0 {
			c.own[j] = c.own[j][:n-1]
			return true
		}
	}
	for j := len(c.peers) - 1; j >= 0; j-- {
		if n := len(c.peers[j]); n > 0 {
			c.peers[j] = c.peers[j][:n-1]
			return true
		}
	}
	if n := len(c.shared); n > 0 {
		c.shared = c.shared[:n-1]
		return true
	}
	return false
}

// clearPeers drops every unmapped peer capture candidate. They are the least
// certain candidates (neighbour captures with no event yet), so story-budget
// reservation removes them before touching known events.
func (c *eventCandidates) clearPeers() bool {
	had := false
	for j := range c.peers {
		if len(c.peers[j]) > 0 {
			c.peers[j] = nil
			had = true
		}
	}
	return had
}

// eventPendingLocked is the inputs still waiting for a membership, each capture
// once. When the same capture arrives from more than one source (for example a
// stripped live-flush stub and Store B's richer ready-list record), the richer
// metadata is preferred and missing fields are filled from the other, so a
// stripped stub never wins dedup and drops search provenance or a wire lead.
// The caller holds idx.mu.
func eventPendingLocked(idx *eventIndex, inputs []eventInput) []eventInput {
	var pending []eventInput
	pos := map[string]int{}
	for _, in := range inputs {
		id := strings.TrimSpace(in.Item.CaptureID)
		if id == "" || idx.byCapture[id] != "" {
			continue
		}
		if in.At.IsZero() {
			in.At = time.Now().UTC()
		}
		if i, ok := pos[id]; ok {
			pending[i] = mergeEventInput(pending[i], in)
			continue
		}
		pos[id] = len(pending)
		pending = append(pending, in)
	}
	return pending
}

// eventInputRichness ranks reconstructed capture metadata by how much
// authoritative capture content it carries, with search provenance weighted
// highest because dropping it contaminates natural-corroboration learning.
func eventInputRichness(in eventInput) int {
	score := 0
	if strings.TrimSpace(in.Item.Title) != "" {
		score += 2
	}
	if strings.TrimSpace(in.Item.Summary) != "" {
		score += 4
	}
	if strings.TrimSpace(in.Item.Outlet) != "" {
		score += 2
	}
	if strings.TrimSpace(in.Item.URL) != "" {
		score++
	}
	if len(in.Item.Metadata) > 0 {
		score += 4
	}
	if in.SearchProvenanceKnown {
		score += 3
	}
	if strings.TrimSpace(in.Item.Metadata["search_lineage_id"]) != "" {
		score += 8
	}
	if strings.EqualFold(strings.TrimSpace(in.Item.Metadata["search_discovered"]), "true") &&
		!strings.EqualFold(strings.TrimSpace(in.Item.Metadata["search_provenance_unknown"]), "true") {
		score += 4
	}
	return score
}

// mergeEventInput keeps the richer input as the base and fills gaps from the
// other without letting an unknown-provenance stub overwrite verified
// discovery provenance.
func mergeEventInput(a, b eventInput) eventInput {
	if eventInputRichness(b) > eventInputRichness(a) {
		a, b = b, a
	}
	if strings.TrimSpace(a.Item.Title) == "" {
		a.Item.Title = b.Item.Title
	}
	if strings.TrimSpace(a.Item.Summary) == "" {
		a.Item.Summary = b.Item.Summary
	}
	if strings.TrimSpace(a.Item.Outlet) == "" {
		a.Item.Outlet = b.Item.Outlet
	}
	if strings.TrimSpace(a.Item.URL) == "" {
		a.Item.URL = b.Item.URL
	}
	if strings.TrimSpace(a.Item.Language) == "" {
		a.Item.Language = b.Item.Language
	}
	if strings.TrimSpace(a.Item.PublishedAt) == "" {
		a.Item.PublishedAt = b.Item.PublishedAt
	}
	if strings.TrimSpace(a.SourceID) == "" {
		a.SourceID = b.SourceID
		a.Research = b.Research
	}
	if strings.TrimSpace(a.ArrivalRecordID) == "" {
		a.ArrivalRecordID = b.ArrivalRecordID
	}
	if strings.TrimSpace(a.SourceDocID) == "" {
		a.SourceDocID = b.SourceDocID
	}
	if a.AskedBy == "" {
		a.AskedBy = b.AskedBy
	}
	if a.At.IsZero() {
		a.At = b.At
	}
	a.SearchProvenanceKnown = a.SearchProvenanceKnown || b.SearchProvenanceKnown
	a.Item.Metadata = mergeEventInputMetadata(a.Item.Metadata, b.Item.Metadata, a.SearchProvenanceKnown, b.SearchProvenanceKnown)
	return a
}

func mergeEventInputMetadata(a, b map[string]string, aKnown, bKnown bool) map[string]string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		if _, ok := out[k]; !ok {
			out[k] = v
		}
	}
	lineage := firstNonEmpty(strings.TrimSpace(a["search_lineage_id"]), strings.TrimSpace(b["search_lineage_id"]))
	searchDiscovered := func(m map[string]string) bool {
		return strings.EqualFold(strings.TrimSpace(m["search_discovered"]), "true") &&
			!strings.EqualFold(strings.TrimSpace(m["search_provenance_unknown"]), "true")
	}
	switch {
	case lineage != "" || searchDiscovered(a) || searchDiscovered(b):
		out["search_discovered"] = "true"
		if lineage != "" {
			out["search_lineage_id"] = lineage
		}
		delete(out, "search_provenance_unknown")
	case aKnown || bKnown:
		delete(out, "search_provenance_unknown")
		delete(out, "search_discovered")
		if lineage != "" {
			out["search_lineage_id"] = lineage
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// eventShortlistFor is the known events a chunk's questions offer.
func eventShortlistFor(idx *eventIndex, vec *eventVectors, chunk []eventInput, now time.Time) *eventCandidates {
	c := &eventCandidates{shared: eventShortlist(idx, now), own: make([][]*eventView, len(chunk)), peers: make([][]eventInput, len(chunk)), reached: map[*eventView]bool{}}
	offered := map[*eventView]bool{}
	for _, v := range c.shared {
		offered[v] = true
	}
	chunkIDs := map[string]bool{}
	for _, in := range chunk {
		if id := strings.TrimSpace(in.Item.CaptureID); id != "" {
			chunkIDs[id] = true
		}
	}
	for j, in := range chunk {
		id := strings.TrimSpace(in.Item.CaptureID)
		picked := map[*eventView]bool{}
		// The event a search read this page for comes first. The page has no
		// vector yet, and by the time its search ends newer events can fill the
		// recent slot, so nothing else offers the one event it most likely is.
		if v := idx.events[in.AskedBy]; v != nil && !offered[v] {
			picked[v] = true
			c.own[j] = append(c.own[j], v)
		}
		for _, nid := range vec.nearOf(id) {
			if len(c.own[j]) >= eventShortlistVector {
				break
			}
			v := idx.events[idx.byCapture[nid]]
			// A neighbour with no membership (a capture no flush has resolved,
			// a sibling of this flush) or whose event is past the index's load
			// caps offers no event, and is counted; an event already offered to
			// every question, or to this one, is not offered twice.
			if v == nil {
				if vec != nil {
					vec.unmapped[nid] = true
				}
				continue
			}
			c.reached[v] = true
			if offered[v] || picked[v] {
				continue
			}
			picked[v] = true
			c.own[j] = append(c.own[j], v)
		}
		// Unmapped nearest-capture neighbours are offered as joinable peer
		// captures: the metadata read bounded them and only a neighbour with no
		// membership at all joins, so an existing membership is never confused.
		if vec != nil && len(vec.peers) > 0 {
			seenPeer := map[string]bool{}
			for _, nid := range vec.nearOf(id) {
				if len(c.peers[j]) >= eventPeerChoices {
					break
				}
				nid = strings.TrimSpace(nid)
				if nid == "" || nid == id || chunkIDs[nid] || seenPeer[nid] || idx.byCapture[nid] != "" {
					continue
				}
				if idx.events[idx.byCapture[nid]] != nil {
					continue
				}
				peer, ok := vec.peers[nid]
				if !ok || strings.TrimSpace(peer.Item.CaptureID) == "" {
					continue
				}
				seenPeer[nid] = true
				vec.unmapped[nid] = true
				c.peers[j] = append(c.peers[j], peer)
			}
		}
	}
	return c
}

// eventBuildChunkState is eventBuildChunk's state and questions, for naming the limit.
func eventBuildChunkState(idx *eventIndex, vec *eventVectors, chunk []eventInput, now time.Time) (json.RawMessage, map[string]json.RawMessage) {
	state, questions, _ := eventBuildChunk(idx, vec, chunk, now)
	return state, questions
}

// eventBuildChunk is the request for chunk against the index as it stands,
// with no bound applied.
func eventBuildChunk(idx *eventIndex, vec *eventVectors, chunk []eventInput, now time.Time) (json.RawMessage, map[string]json.RawMessage, eventAliases) {
	return eventQuestion(chunk, eventShortlistFor(idx, vec, chunk, now), eventSummaryRunes)
}

// eventPrepareChunk builds the call for chunk against the index as it stands.
// split is true when the request is over the token budget and the chunk must be
// halved first (the halves are prepared one after the other, each seeing the
// previous half's events).
//
// Held stories ride in the same request only as far as they fit after that:
// the oldest are left out rather than the chunk split, so offering them never
// costs a call. Story room is reserved before the base request is accepted:
// when the base fills the budget and no story fits, unmapped peer noise,
// capture summaries, and then the weakest event candidates are dropped until at
// least one active story fits. Starving story matching (stories_offered=0)
// lets duplicate openings through.
func eventPrepareChunk(idx *eventIndex, vec *eventVectors, chunk []eventInput, now time.Time, stories []storyCandidate) (state json.RawMessage, questions map[string]json.RawMessage, alias eventAliases, cands *eventCandidates, split bool) {
	cands = eventShortlistFor(idx, vec, chunk, now)
	state, questions, alias = eventQuestion(chunk, cands, eventSummaryRunes)
	// The bound counts the questions too: each repeats every candidate's
	// criteria, so they grow with chunk x candidates (code review, Devin
	// B2). Split the chunk first; a single capture over the bound drops its
	// summary, then its weakest candidates.
	if !jevbudget.Fits(state, questions) && len(chunk) > 1 {
		return nil, nil, alias, cands, true
	}
	summary := eventSummaryRunes
	for !jevbudget.Fits(state, questions) {
		if summary > 0 {
			summary = 0
		} else if !cands.dropLast() {
			break
		}
		state, questions, alias = eventQuestion(chunk, cands, summary)
	}
	if len(stories) > 0 && jevbudget.Fits(state, questions) {
		offered := maxFittingStories(chunk, cands, summary, stories)
		if offered == 0 && len(chunk) > 1 {
			// Split multi-capture chunks before trimming event choices so
			// neither event deduplication nor active-story matching is starved
			// (SYSTEM1.md rule 6: split by captures on the vendor budget).
			return nil, nil, alias, cands, true
		}
		for offered == 0 {
			changed := false
			switch {
			case cands.clearPeers():
				changed = true
			case summary > 0:
				summary, changed = 0, true
			case cands.dropLast():
				changed = true
			}
			if !changed {
				break
			}
			state, questions, alias = eventQuestion(chunk, cands, summary)
			if !jevbudget.Fits(state, questions) {
				break
			}
			offered = maxFittingStories(chunk, cands, summary, stories)
		}
		if offered > 0 {
			state, questions, alias = eventQuestion(chunk, cands, summary, stories[:offered]...)
		}
		if offered < len(stories) {
			log.Printf("event layer: stories_offered=%d stories_left_out=%d (request budget)", offered, len(stories)-offered)
		}
	}
	return state, questions, alias, cands, false
}

// maxFittingStories is the longest prefix of stories whose questions fit the
// vendor request budget with the given candidates and capture summary length.
func maxFittingStories(chunk []eventInput, cands *eventCandidates, summary int, stories []storyCandidate) int {
	return sort.Search(len(stories), func(n int) bool {
		s, q, _ := eventQuestion(chunk, cands, summary, stories[:n+1]...)
		return !jevbudget.Fits(s, q)
	})
}

func (rt *Runtime) askEventChunk(ctx context.Context, chunk []eventInput, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	meta := jevrecord.Meta{Site: "event_layer", Scope: judgmentScopeIntakeLabels,
		Threshold: fmt.Sprintf("join=%.2f tentative=%.2f", eventJoinP, eventTentativeP)}
	if len(chunk) > 0 {
		meta.DecisionID = "event_chunk:" + strings.TrimSpace(chunk[0].Item.CaptureID)
	}
	// The deadline scales with the request: 30 s plus 1 s per thousand
	// estimated tokens (a deadline is not a call limit).
	timeout := eventCallTimeout + time.Duration(jevbudget.Measure(state, questions).Request/1000)*time.Second
	return rt.judgeCall(ctx, meta, timeout, state, questions)
}

// resolveEventChunk asks Jev once about chunk and writes the result. The
// caller holds idx.mu (released only across the Jev call and its backoff);
// guard is taken before idx.mu to commit and left held.
func (rt *Runtime) resolveEventChunk(ctx context.Context, idx *eventIndex, guard *eventGuard, ownerID, computerID string, chunk []eventInput, report *eventResolveReport) {
	rt.resolveEventChunkAt(ctx, idx, guard, ownerID, computerID, chunk, report, 0, 0)
}

// resolveEventChunkAt is resolveEventChunk for a chunk that sits depth halvings
// below the flush's call and has been tried retries more times: a failed call
// is handled as intake's is (jev_failure.go): a rate refusal backs off, other
// failures are asked once more and then halved to a bounded depth, except a
// dial failure, which fails at once.
func (rt *Runtime) resolveEventChunkAt(ctx context.Context, idx *eventIndex, guard *eventGuard, ownerID, computerID string, chunk []eventInput, report *eventResolveReport, depth, retries int) {
	now := time.Now().UTC()
	stateRaw, questions, alias, cands, split := eventPrepareChunk(idx, report.vec, chunk, now, report.stories)
	if split {
		half := len(chunk) / 2
		limit := jevbudget.Limit(eventBuildChunkState(idx, report.vec, chunk, now))
		if limit == "" && len(report.stories) > 0 {
			// The base request fits; the story question is what crosses the
			// vendor's request budget for this many captures.
			limit = jevbudget.LimitRequest
		}
		log.Printf("jev split: site=event_layer items=%d calls=2 forced_by=map[%s:1]", len(chunk), limit)
		rt.resolveEventChunkAt(ctx, idx, guard, ownerID, computerID, chunk[:half], report, depth, retries)
		rt.resolveEventChunkAt(ctx, idx, guard, ownerID, computerID, chunk[half:], report, depth, retries)
		return
	}
	report.noteShortlist(cands)
	// The index lock and the router guard are released across the Jev network
	// call and its retry backoff: eventSummary, the events API and finished
	// corroboration searches must not wait minutes for a slow model call. Only
	// an eventResolveMu holder mutates the index, so the prepared request and
	// its answer still belong to this generation.
	guard.unlock()
	idx.mu.Unlock()
	raw, err := rt.askEventChunk(ctx, chunk, stateRaw, questions)
	report.Calls++
	act, forcedBy := jevFail, ""
	if err != nil && ctx.Err() == nil {
		act, forcedBy = jevNextStep(err, retries, depth, len(chunk) > 1)
	}
	if act == jevRetry {
		log.Printf("event layer: call of %d captures failed (%v); asking again after a backoff", len(chunk), err)
		select {
		case <-time.After(intakeRetryBackoff * time.Duration(retries+1)):
		case <-ctx.Done():
		}
		idx.mu.Lock()
		if ctx.Err() == nil {
			rt.resolveEventChunkAt(ctx, idx, guard, ownerID, computerID, chunk, report, depth, retries+1)
			return
		}
	} else {
		idx.mu.Lock()
		if err != nil && ctx.Err() == nil && act == jevHalve {
			half := len(chunk) / 2
			log.Printf("jev split: site=event_layer items=%d calls=2 forced_by=map[%s:1] error=%q", len(chunk), forcedBy, err.Error())
			rt.resolveEventChunkAt(ctx, idx, guard, ownerID, computerID, chunk[:half], report, depth+1, 1)
			rt.resolveEventChunkAt(ctx, idx, guard, ownerID, computerID, chunk[half:], report, depth+1, 1)
			return
		}
	}
	if err != nil {
		report.Unresolved += len(chunk)
		if ctx.Err() == nil && eventTransientFailure(err) {
			report.Retryable = append(report.Retryable, chunk...)
		}
		log.Printf("event layer: %d captures unresolved: %v", len(chunk), err)
		return
	}
	var dist struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Choice        string             `json:"choice"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
		Usage jevUsage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &dist); err != nil {
		report.Unresolved += len(chunk)
		log.Printf("event layer: decode Jev's answer: %v", err)
		return
	}
	report.CostUSD += dist.Usage.Cost
	// Commit: the guard comes before the index in the lock order.
	if guard != nil {
		idx.mu.Unlock()
		guard.lock()
		idx.mu.Lock()
		guard.committed = true
	}
	model := firstNonEmpty(dist.Model, candidateJudgmentModel)
	share := dist.Usage.Cost / float64(len(chunk))

	// Each answered capture: a counted or tentative match to a known
	// event, or a sibling union. An unanswered capture stays unresolved;
	// it is never minted (code review, Gemini). Unmapped neighbour captures
	// offered as peers are extra units after the chunk; a peer joins a
	// component only when an answered capture chooses it at p >= eventJoinP,
	// and only receives a membership through that component.
	type decision struct {
		answered  bool
		event     *eventView
		tentative bool
		p         float64
		// follows is the known event this capture is a later development
		// of (an after_ answer); it only matters if the capture mints.
		follows  *eventView
		followsP float64
		// story is the held story the capture reports, when Jev is sure.
		story  string
		storyP float64
	}
	nChunk := len(chunk)
	universe := make([]eventInput, 0, nChunk+len(alias.peers))
	universe = append(universe, chunk...)
	universe = append(universe, alias.peers...)
	peerIdx := map[string]int{}
	for i, p := range alias.peers {
		if cid := strings.TrimSpace(p.Item.CaptureID); cid != "" {
			peerIdx[cid] = nChunk + i
		}
	}
	decisions := make([]decision, len(universe))
	parent := make([]int, len(universe))
	joinedPeer := make([]bool, len(universe))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			i = parent[i]
		}
		return i
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra == rb {
			return
		}
		if ra < rb {
			parent[rb] = ra
		} else {
			parent[ra] = rb
		}
	}
	for j := range chunk {
		a, ok := dist.Answers[fmt.Sprintf("k%d", j+1)]
		if !ok {
			continue
		}
		choice := strings.TrimSpace(a.Choice)
		p := a.Probabilities[choice]
		decisions[j] = decision{answered: true, p: p}
		switch {
		case alias.after[choice] != nil && p >= eventTentativeP:
			decisions[j].follows, decisions[j].followsP = alias.after[choice], p
		case alias.events[choice] != nil && p >= eventJoinP:
			decisions[j].event = alias.events[choice]
		case alias.events[choice] != nil && p >= eventTentativeP:
			decisions[j].event, decisions[j].tentative = alias.events[choice], true
		case alias.captures[choice] > 0 && alias.captures[choice]-1 != j && p >= eventJoinP:
			union(alias.captures[choice]-1, j)
		}
		// Only an offered handle at the join bar names a story.
		if m, ok := dist.Answers[fmt.Sprintf("k%d_story", j+1)]; ok {
			if p, ok := m.Probabilities["none"]; ok && p >= 0 && p <= 1 && len(alias.stories) > 0 {
				universe[j].noStoryProbability = &p
			}
			c := strings.TrimSpace(m.Choice)
			if doc := alias.stories[c]; doc != "" && m.Probabilities[c] >= eventJoinP {
				decisions[j].story, decisions[j].storyP = doc, m.Probabilities[c]
			}
		}
		if peer, ok := alias.peerCaptures[choice]; ok && p >= eventJoinP {
			if pi, exists := peerIdx[strings.TrimSpace(peer.Item.CaptureID)]; exists && pi != j {
				union(j, pi)
				joinedPeer[pi] = true
				if p > decisions[pi].p {
					decisions[pi].p = p
				}
			}
		}
	}
	// The formation fold, per sibling component of answered captures: the
	// best counted match takes the whole component; else the best
	// tentative match takes it tentatively (a sibling of a tentative member
	// never mints a rival event; code review, Devin B1); else one event is
	// minted, opened by the component's earliest capture.
	groups := map[int][]int{}
	for j := 0; j < nChunk; j++ {
		// A capture that already has a membership is never assigned again.
		if idx.byCapture[strings.TrimSpace(chunk[j].Item.CaptureID)] != "" {
			continue
		}
		if !decisions[j].answered {
			report.Unresolved++
			log.Printf("event layer: %s unresolved: Jev's answer omitted it", chunk[j].Item.CaptureID)
			continue
		}
		root := find(j)
		groups[root] = append(groups[root], j)
	}
	roots := make([]int, 0, len(groups))
	for r := range groups {
		roots = append(roots, r)
	}
	sort.Ints(roots)
	for _, root := range roots {
		members := groups[root]
		component := append([]int(nil), members...)
		for i := nChunk; i < len(universe); i++ {
			if joinedPeer[i] && find(i) == root {
				component = append(component, i)
			}
		}
		var counted, tentative *eventView
		bestCounted, bestTentative := -1.0, -1.0
		for _, j := range component {
			d := decisions[j]
			switch {
			case d.event != nil && !d.tentative && d.p > bestCounted:
				counted, bestCounted = d.event, d.p
			case d.event != nil && d.tentative && d.p > bestTentative:
				tentative, bestTentative = d.event, d.p
			}
		}
		if counted == nil && tentative != nil {
			for _, j := range members {
				// The story answer stands on its own bar: keep it on the
				// membership although the event join is only tentative.
				in := universe[j]
				in.matchedStoryDoc = decisions[j].story
				ok, created := rt.writeMembership(ctx, idx, tentative, ownerID, computerID, in, true, false, decisions[j].p, model, share)
				switch {
				case !ok:
					report.Unresolved++
				case created:
					report.Tentative++
					report.noteCreated(tentative.ev.EventID, chunk[j].Item.CaptureID)
				}
			}
			continue
		}
		target := counted
		openIdx := -1
		if target == nil {
			// A chunk-only component keeps its first capture as opener; a
			// component that also adopted an unmapped peer opens with its
			// earliest capture so the minted event is stable across retries.
			openIdx = component[0]
			if len(component) > len(members) {
				for _, i := range component[1:] {
					if universe[i].At.Before(universe[openIdx].At) {
						openIdx = i
					}
				}
			}
			first := universe[openIdx]
			ev := store.WorldEvent{OwnerID: ownerID, ComputerID: computerID, EventID: eventID(computerID, first.Item.CaptureID),
				Headline: eventHeadlineOf(first.Item), OpenedBy: first.Item.CaptureID, OpenedOutlet: wmCapturePublisherKey(first.Item.URL, ""), FirstSeen: first.At}
			// A later development links to the earlier event; the
			// strongest answer in the component names it.
			best := -1.0
			for _, j := range members {
				if f := decisions[j].follows; f != nil && decisions[j].followsP > best {
					ev.Follows, best = f.ev.EventID, decisions[j].followsP
				}
			}
			bestStory := -1.0
			for _, j := range members {
				if d := decisions[j]; d.story != "" && d.storyP > bestStory {
					ev.MatchedStoryDoc, bestStory = d.story, d.storyP
				}
			}
			stored, created, err := rt.store.PutWorldEvent(withKindCustodian(ctx, "choir.world_event"), ev)
			if err != nil {
				report.Unresolved += len(component)
				log.Printf("event layer: mint event for %s: %v", first.Item.CaptureID, err)
				continue
			}
			target = idx.events[stored.EventID]
			if target == nil {
				target = &eventView{ev: stored, outlets: map[string]bool{}, origins: map[string]bool{}, last: stored.FirstSeen}
				idx.events[stored.EventID] = target
			}
			if created {
				report.Minted++
			}
		}
		openCaptureID := ""
		if openIdx >= 0 {
			openCaptureID = universe[openIdx].Item.CaptureID
		}
		for _, j := range component {
			wasCorroborated := target.corroborated()
			in := universe[j]
			in.matchedStoryDoc = decisions[j].story
			isOpener := in.Item.CaptureID == openCaptureID
			ok, created := rt.writeMembership(ctx, idx, target, ownerID, computerID, in, false, isOpener, decisions[j].p, model, share)
			switch {
			case !ok:
				report.Unresolved++
			case created && !isOpener:
				report.Joined++
			}
			if ok && created {
				report.noteCreated(target.ev.EventID, in.Item.CaptureID)
			}
			if !wasCorroborated && target.corroborated() {
				report.Corroborated = append(report.Corroborated, target.ev.EventID)
				log.Printf("event layer: %s corroborated by %d origins (%s)", target.ev.EventID, len(target.origins), strings.Join(target.summary().Outlets, ", "))
			}
		}
	}
}

// eventHeadlineOf names an event by its opening capture's title. A post has
// none, and an event with a blank headline can be matched by nothing, so the
// post's opening words name it, as they do in its search.
func eventHeadlineOf(item sourcegraph.CapturedItem) string {
	return firstNonEmpty(strings.TrimSpace(item.Title), corroborationLeadQuery(item.Summary))
}

// writeMembership writes one capture's membership. ok is false when the
// write failed; created is false when the capture already had one (a
// retry), which is not a failure.
func (rt *Runtime) writeMembership(ctx context.Context, idx *eventIndex, target *eventView, ownerID, computerID string, in eventInput, tentative, opened bool, p float64, model string, cost float64) (ok, created bool) {
	prov := captureProvenanceForRecord(in.Item.URL, in.Item.Outlet, in.Item.Title, in.Item.Summary)
	lineage := strings.TrimSpace(in.Item.Metadata["search_lineage_id"])
	discovered := lineage != "" ||
		strings.EqualFold(strings.TrimSpace(in.Item.Metadata["search_discovered"]), "true") ||
		strings.EqualFold(strings.TrimSpace(in.Item.Metadata["search_provenance_unknown"]), "true")
	m := store.EventMembership{OwnerID: ownerID, ComputerID: computerID, CaptureID: in.Item.CaptureID, EventID: target.ev.EventID,
		Opened: opened, Tentative: tentative, P: p, Outlet: prov.Publisher, Origin: prov.WireOrigin,
		URL: in.Item.URL, Title: strings.TrimSpace(in.Item.Title), SourceID: in.SourceID, CapturedAt: in.At,
		ArrivalRecordID: strings.TrimSpace(in.ArrivalRecordID), Research: in.Research, SourceDocID: strings.TrimSpace(in.SourceDocID),
		SearchLineageID: lineage, SearchDiscovered: discovered,
		MatchedStoryDoc: in.matchedStoryDoc, NoStoryProbability: in.noStoryProbability,
		Model: model, CostUSD: cost}
	stored, created, err := rt.store.PutEventMembership(withKindCustodian(ctx, "choir.event_membership"), m)
	if err != nil {
		log.Printf("event layer: membership of %s: %v", in.Item.CaptureID, err)
		return false, false
	}
	idx.byCapture[stored.CaptureID] = stored.EventID
	if created {
		if v := idx.events[stored.EventID]; v != nil {
			v.apply(stored)
		}
	}
	return true, created
}

// noteCreated records a membership this resolution wrote.
func (r *eventResolveReport) noteCreated(eventID, captureID string) {
	if r.Created == nil {
		r.Created = map[string][]string{}
	}
	r.Created[eventID] = append(r.Created[eventID], captureID)
}

type eventAliases struct {
	events   map[string]*eventView
	after    map[string]*eventView // "after_eN" -> the event a capture would follow
	captures map[string]int        // k alias -> chunk index+1
	// peerCaptures maps a k alias of an unmapped neighbour capture to its
	// input; peers lists them in alias order (after the chunk's captures).
	peerCaptures map[string]eventInput
	peers        []eventInput
	// stories maps a held story's s alias to its document.
	stories map[string]string
}

// eventShortlist is the recent slot every question offers: the newest events
// within the recency horizon, at most eventShortlistRecent. The events a
// capture's vector neighbours reach are added per capture (eventShortlistFor).
func eventShortlist(idx *eventIndex, now time.Time) []*eventView {
	var live []*eventView
	for _, v := range idx.events {
		if now.Sub(v.last) <= eventRecentHorizon {
			live = append(live, v)
		}
	}
	sort.Slice(live, func(i, j int) bool {
		if !live[i].last.Equal(live[j].last) {
			return live[i].last.After(live[j].last)
		}
		return live[i].ev.EventID < live[j].ev.EventID
	})
	if len(live) > eventShortlistRecent {
		live = live[:eventShortlistRecent]
	}
	return live
}

// eventVectors is a flush's vector neighbours: for each queued capture the
// nearest other captures of the computer, best first, as corpusd gave them.
// They are mapped to events when a call is built, so a membership an earlier
// call of the flush wrote is seen by the next.
type eventVectors struct {
	near map[string][]string
	// Unavailable is why no neighbours came ("" when corpusd answered).
	Unavailable string
	// Rows is the neighbour rows returned. Unembedded are waiting captures
	// with no vector yet (the case a title-overlap slot used to cover);
	// Excluded those corpusd will never embed or may not return (private,
	// tombstoned, superseded, not found); Cut those a deadline did not reach.
	Rows, Unembedded, Excluded, Cut int
	// State is ok, approximate or partial; "unavailable" when Unavailable is set.
	State string
	// unmapped are the neighbour captures that mapped to no event in the
	// index (no membership yet, a sibling of the flush, or a membership or
	// event past the index's load caps), counted once each.
	unmapped map[string]bool
	// peers are the fetched metadata of unmapped neighbour captures, by
	// capture id, offered to their capture's question as joinable captures.
	peers map[string]eventInput
}

func (v *eventVectors) nearOf(captureID string) []string {
	if v == nil {
		return nil
	}
	return v.near[captureID]
}

// eventNeighbours asks corpusd, in one request, for the nearest held captures
// of every waiting capture. It never fails the flush: a corpusd without the
// route, a refusal, a timeout or vectors that are not ready is named in
// Unavailable and the flush goes on without the vector slot.
func (rt *Runtime) eventNeighbours(ctx context.Context, ownerID, computerID string, pending []eventInput) *eventVectors {
	vec := &eventVectors{near: map[string][]string{}, unmapped: map[string]bool{}}
	if len(pending) == 0 {
		return vec
	}
	var source researchtools.CaptureNeighbourer
	if rt.researchDeps != nil {
		source, _ = rt.researchDeps.Captures.(researchtools.CaptureNeighbourer)
	}
	if source == nil {
		vec.Unavailable = "no capture store answers neighbours"
		return vec
	}
	ids := make([]string, 0, len(pending))
	for _, in := range pending {
		ids = append(ids, strings.TrimSpace(in.Item.CaptureID))
	}
	since := time.Now().UTC().Add(-eventVectorHorizon).Format("2006-01-02")
	for lo := 0; lo < len(ids); lo += eventNeighbourBatch {
		callCtx, cancel := context.WithTimeout(ctx, eventNeighboursTimeout)
		ans, err := source.CaptureNeighbours(callCtx, researchtools.CaptureNeighboursQuery{OwnerID: ownerID, ComputerID: computerID,
			CaptureIDs: ids[lo:min(lo+eventNeighbourBatch, len(ids))], Since: since, Limit: eventNeighbourLimit})
		cancel()
		switch {
		case err != nil:
			vec.Unavailable = "the neighbours request failed: " + err.Error()
		case ans.Unavailable != "":
			vec.Unavailable = ans.Unavailable
		}
		if vec.Unavailable != "" {
			break
		}
		for id, list := range ans.Neighbours {
			for _, n := range list {
				vec.near[id] = append(vec.near[id], n.CaptureID)
				vec.Rows++
			}
		}
		vec.Unembedded += ans.Unembedded
		vec.Excluded += ans.Excluded
		vec.Cut += ans.Cut
		vec.State = worseVectorState(vec.State, ans.State)
	}
	if vec.Cut > 0 {
		vec.State = "partial"
	}
	if vec.Unavailable != "" {
		log.Printf("event layer: vector slot unavailable: %s", vec.Unavailable)
		vec.near, vec.Rows, vec.Unembedded, vec.Excluded, vec.Cut, vec.State = map[string][]string{}, 0, 0, 0, 0, "unavailable"
	}
	return vec
}

// worseVectorState folds corpusd's state (exact, approximate, partial) into
// the flush's (ok, approximate, partial), keeping the worst.
func worseVectorState(have, got string) string {
	rank := map[string]int{"": 0, "ok": 1, "approximate": 2, "partial": 3}
	if got == "exact" || got == "" {
		got = "ok"
	}
	if rank[got] > rank[have] {
		return got
	}
	return have
}

// noteShortlist adds one call's candidates to the flush's shortlist counts.
func (r *eventResolveReport) noteShortlist(c *eventCandidates) {
	if c == nil {
		return
	}
	if n := len(c.shared); n > r.ShortRecent {
		r.ShortRecent = n
	}
	if r.vectorEvents == nil {
		r.vectorEvents, r.vectorOnlyEvts = map[string]bool{}, map[string]bool{}
	}
	for v := range c.reached {
		r.vectorEvents[v.ev.EventID] = true
	}
	for _, own := range c.own {
		for _, v := range own {
			r.vectorOnlyEvts[v.ev.EventID] = true // an own list never repeats a recent event
		}
	}
}

func lastN(s []string, n int) []string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// eventDefinition is what an event is, for Jev's task and questions and for
// the blind judges (scripts/event-blind-sample.py carries it verbatim; a
// test holds them together). Owner ruling 2026-10-20: one event is one
// incident, one place, one time; later developments are new linked events.
// The earlier wording ("the same occurrence or its direct development")
// made a developing story one event, which no threshold could undo
// (docs/problems/event-layer-false-merges-at-marginal-p-2026-10-16.md).
const eventDefinition = "One event is one incident, in one place, at one time: the occurrence itself, however many outlets report it and however its details are updated. A later development of it (a reaction, a response, an investigation, an outcome), another incident of the same story, place or actors, a live blog or roundup spanning several incidents, and an opinion or analysis piece about a topic are each a different event."

// linkTokens are a title's words for choosing link candidates: titleTokens
// with a plural s trimmed, so houthi and houthis meet.
func linkTokens(text string) map[string]bool {
	out := map[string]bool{}
	for w := range titleTokens(text) {
		if len(w) > 4 && strings.HasSuffix(w, "s") {
			w = strings.TrimSuffix(w, "s")
		}
		out[w] = true
	}
	return out
}

// eventLinkCandidates are the known events one capture may be a later
// development of: up to eventLinkChoices sharing the most words with it,
// at least one, ties in candidate order.
func eventLinkCandidates(in eventInput, candidates []*eventView, aliasOf map[*eventView]string) []string {
	want := linkTokens(in.Item.Title + " " + in.Item.Summary)
	type scored struct {
		alias string
		score int
	}
	var hits []scored
	for _, v := range candidates {
		score := 0
		for w := range linkTokens(v.ev.Headline + " " + strings.Join(lastN(v.titles, eventRecentTitles), " ")) {
			if want[w] {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, scored{aliasOf[v], score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	var out []string
	for i := 0; i < len(hits) && i < eventLinkChoices; i++ {
		out = append(out, hits[i].alias)
	}
	return out
}

// eventQuestion builds one call: the candidate events, the chunk's captures,
// and one choice question per capture, which offers the recent events and its
// own vector neighbours' events. With held stories, each capture of the chunk
// gets a second choice question, k<n>_story: which of them already reports its
// incident.
func eventQuestion(chunk []eventInput, cands *eventCandidates, summaryRunes int, stories ...storyCandidate) (json.RawMessage, map[string]json.RawMessage, eventAliases) {
	candidates := cands.union()
	alias := eventAliases{events: map[string]*eventView{}, after: map[string]*eventView{}, captures: map[string]int{}, peerCaptures: map[string]eventInput{}}
	aliasOf := map[*eventView]string{}
	events := map[string]any{}
	for i, v := range candidates {
		a := fmt.Sprintf("e%d", i+1)
		alias.events[a] = v
		aliasOf[v] = a
		entry := map[string]any{"headline": intakeClip(v.ev.Headline, 200), "last_seen": v.last.UTC().Format(time.RFC3339)}
		var recent []string
		for _, t := range lastN(v.titles, eventRecentTitles) {
			if t != "" && t != v.ev.Headline {
				recent = append(recent, intakeClip(t, 160))
			}
		}
		if len(recent) > 0 {
			entry["recent_titles"] = recent
		}
		events[a] = entry
	}
	captures := map[string]any{}
	captureEntry := func(in eventInput) map[string]any {
		c := map[string]any{"title": intakeClip(in.Item.Title, 200)}
		if summaryRunes > 0 {
			if s := intakeClip(in.Item.Summary, summaryRunes); strings.TrimSpace(s) != "" {
				c["summary"] = s
			}
		}
		if o := wmCapturePublisherKey(in.Item.URL, ""); o != "" {
			c["outlet"] = o
		}
		if in.Item.Language != "" {
			c["language"] = in.Item.Language
		}
		return c
	}
	titles := make([]string, len(chunk))
	for j, in := range chunk {
		titles[j] = in.Item.Title
		a := fmt.Sprintf("k%d", j+1)
		alias.captures[a] = j + 1
		captures[a] = captureEntry(in)
	}
	// Unmapped nearest-capture neighbours are extra captures in state.captures
	// with their own k aliases; each question offers only the peers its own
	// vector neighbours led to, in the same single Jev call.
	peerAliases := map[string]string{}
	for j := range chunk {
		for _, p := range cands.peersOf(j) {
			cid := strings.TrimSpace(p.Item.CaptureID)
			if cid == "" {
				continue
			}
			if _, ok := peerAliases[cid]; ok {
				continue
			}
			a := fmt.Sprintf("k%d", len(chunk)+len(alias.peers)+1)
			peerAliases[cid] = a
			alias.peerCaptures[a] = p
			alias.peers = append(alias.peers, p)
			captures[a] = captureEntry(p)
		}
	}
	state := map[string]any{
		"task":     "Each capture in state.captures is a news item just fetched, in any language. For each, decide whether it reports the same real-world event as a known event in state.events or as another capture in state.captures, or a new event. " + eventDefinition + " A new event that is a later development of a known event can name it with that event's after_ choice, when one is offered.",
		"captures": captures,
	}
	if len(events) > 0 {
		state["events"] = events
	}
	storyChoices := map[string]any{"none": "No held story reports this incident."}
	if len(stories) > 0 {
		alias.stories = map[string]string{}
		held := map[string]any{}
		for i, s := range stories {
			a := fmt.Sprintf("s%d", i+1)
			alias.stories[a] = s.DocID
			entry := map[string]any{"headline": intakeClip(s.Headline, eventStoryHeadlineRunes), "updated": s.Updated.UTC().Format(time.RFC3339)}
			if s.MainPoint != "" {
				entry["main_point"] = intakeClip(s.MainPoint, eventStoryTextRunes)
			}
			if s.Lede != "" {
				entry["lede"] = intakeClip(s.Lede, eventStoryTextRunes)
			}
			held[a] = entry
			storyChoices[a] = nil
		}
		state["stories"] = held
		state["task"] = state["task"].(string) + " state.stories are stories already written and held; each capture's _story question asks which one, if any, already reports its incident."
	}
	questions := map[string]json.RawMessage{}
	for j := range chunk {
		a := fmt.Sprintf("k%d", j+1)
		// The options are handles, read by name alone (a null description, as
		// intake's are): a sentence under every option of every question put
		// quadratically many tokens in the request, so a flush of a few dozen
		// captures crossed the 64k limit and split.
		// The option set is the keys of criteria: the vendor schema reads the
		// choices from criteria keys and has no separate choices field, so
		// repeating a duplicate choices list doubled every question's option
		// tokens (and starved the story questions).
		criteria := map[string]any{"new": "No known event and no other capture reports this incident."}
		offered := cands.of(j)
		for _, v := range offered {
			criteria[aliasOf[v]] = nil
		}
		for _, e := range eventLinkCandidates(chunk[j], offered, aliasOf) {
			after := "after_" + e
			alias.after[after] = alias.events[e]
			criteria[after] = "A later development of state.events." + e + ", not that incident itself."
		}
		for i := range chunk {
			if i == j {
				continue
			}
			other := fmt.Sprintf("k%d", i+1)
			criteria[other] = nil
		}
		for _, p := range cands.peersOf(j) {
			if other, ok := peerAliases[strings.TrimSpace(p.Item.CaptureID)]; ok {
				if _, dup := criteria[other]; !dup {
					criteria[other] = nil
				}
			}
		}
		// The definition stays verbatim in every question; the handle legend is
		// short because it is repeated per capture and the 72-capture request
		// would otherwise spend most of its 64k budget on repeated boilerplate
		// (and starve the held-story questions).
		raw, _ := json.Marshal(map[string]any{
			"type":         "choice",
			"instructions": eventDefinition + " Same incident as state.captures." + a + "? Prefer an event when both match. e1..=events, k1..=captures, new=new event; after_e1.. only for a later development.",
			"criteria":     criteria,
		})
		questions[a] = raw
		if len(stories) > 0 {
			raw, _ := json.Marshal(map[string]any{
				"type":         "choice",
				"instructions": eventDefinition + " Which state.stories handle reports the same incident as state.captures." + a + "? A later development, another incident, a related topic or an opinion piece is not the same incident: answer none.",
				"criteria":     storyChoices,
			})
			questions[a+"_story"] = raw
		}
	}
	stateRaw, _ := json.Marshal(state)
	return stateRaw, questions, alias
}

// eventTransientFailure reports whether err is a transient Jev failure that a
// later flush inside this live process may resolve: a dial/transport failure,
// a 5xx, a rate refusal, or a call deadline. Malformed input (deterministic
// 4xx, an undecodable answer) and runtime cancellation are not retried.
func eventTransientFailure(err error) bool {
	if err == nil || jevDeterministic(err) {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if jevTransportDown(err) || jevRateRefused(err) {
		return true
	}
	if st := jevStatus(err); st >= 500 && st <= 599 {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// enqueueEventResolution queues a poll's new captures for the next flush;
// the event layer has no setting. A flush runs eventFlushInterval after the first
// capture, so captures from many sources share one call; no count of queued
// captures starts a flush early. One flush at a time drains a computer's
// queue, in order; captures queued meanwhile are drained by the same flush.
//
// It reports whether it queued the captures.
func (rt *Runtime) enqueueEventResolution(ctx context.Context, ownerID, computerID, sourceID string, captured []sourcegraph.CapturedItem) bool {
	return rt.enqueueEventCaptures(ctx, ownerID, computerID, sourceID, captured, false)
}

// enqueueEventCapturesAfterArrival is the scheduled poll's post-arrival
// enqueue: each capture named by the committed arrival record carries its
// arrival_record_id onto its membership.
func (rt *Runtime) enqueueEventCapturesAfterArrival(ctx context.Context, ownerID, computerID, sourceID string, captured []sourcegraph.CapturedItem, arrivalRecordID string, announced map[string]bool) bool {
	if rt == nil || len(captured) == 0 {
		return false
	}
	now := time.Now().UTC()
	var inputs []eventInput
	for _, c := range captured {
		id := strings.TrimSpace(c.CaptureID)
		if id == "" {
			continue
		}
		in := eventInput{Item: c, SourceID: sourceID, At: now}
		if arrivalRecordID != "" && (len(announced) == 0 || announced[id]) {
			in.ArrivalRecordID = strings.TrimSpace(arrivalRecordID)
		}
		inputs = append(inputs, in)
	}
	return rt.enqueueEventInputs(ownerID, computerID, inputs)
}

// researchSourceDocID derives the story a research run serves from its tool
// execution context (research:<doc>), when known.
func researchSourceDocID(ctx context.Context) string {
	exec := toolregistry.ExecutionContextFrom(ctx)
	candidates := []string{exec.AgentID}
	if exec.RunRecord != nil {
		candidates = append(candidates, exec.RunRecord.AgentID)
	}
	for _, id := range candidates {
		if doc, ok := strings.CutPrefix(strings.TrimSpace(id), deskmanifest.ResearcherName()+":"); ok && strings.TrimSpace(doc) != "" {
			return strings.TrimSpace(doc)
		}
	}
	return ""
}

// enqueueEventCaptures is enqueueEventResolution for captures a source
// schedule made (research false) or a research desk's read or poll made
// (research true: the flush's journal line counts them apart).
func (rt *Runtime) enqueueEventCaptures(ctx context.Context, ownerID, computerID, sourceID string, captured []sourcegraph.CapturedItem, research bool) bool {
	return rt.enqueueEventCapturesFor(ctx, ownerID, computerID, sourceID, "", captured, research)
}

// enqueueEventCapturesFor is enqueueEventCaptures for pages a search read for
// the event askedBy: its question always offers that event. Jev still decides.
func (rt *Runtime) enqueueEventCapturesFor(ctx context.Context, ownerID, computerID, sourceID, askedBy string, captured []sourcegraph.CapturedItem, research bool) bool {
	if rt == nil || len(captured) == 0 {
		return false
	}
	now := time.Now().UTC()
	sourceDocID := ""
	if research {
		sourceDocID = researchSourceDocID(ctx)
	}
	var inputs []eventInput
	for _, c := range captured {
		if strings.TrimSpace(c.CaptureID) == "" {
			continue
		}
		inputs = append(inputs, eventInput{Item: c, SourceID: sourceID, At: now, Research: research, SourceDocID: sourceDocID, AskedBy: strings.TrimSpace(askedBy)})
	}
	return rt.enqueueEventInputs(ownerID, computerID, inputs)
}

// enqueueEventInputs queues event inputs into the computer's live queue and
// starts the flush timer if one is not pending.
func (rt *Runtime) enqueueEventInputs(ownerID, computerID string, inputs []eventInput) bool {
	if rt == nil || len(inputs) == 0 {
		return false
	}
	key := eventKey(ownerID, computerID)
	rt.events.mu.Lock()
	defer rt.events.mu.Unlock()
	if rt.events.stopped {
		return false
	}
	if rt.events.queues == nil {
		rt.events.queues = map[string]*eventQueue{}
	}
	q := rt.events.queues[key]
	if q == nil {
		q = &eventQueue{}
		rt.events.queues[key] = q
	}
	for _, in := range inputs {
		if strings.TrimSpace(in.Item.CaptureID) != "" {
			q.items = append(q.items, in)
		}
	}
	if q.inFlight || len(q.items) == 0 {
		return true
	}
	rt.scheduleEventFlushLocked(ownerID, computerID, q, eventFlushInterval)
	return true
}

// scheduleEventFlushLocked arms the queue's single flush timer. A pending
// timer is left as it is: resetting it on each arrival postponed the flush for
// as long as captures kept coming
// (docs/problems/paper-capture-router-flush-stall-and-unbounded-load-2026-12-22.md).
// The caller holds rt.events.mu.
func (rt *Runtime) scheduleEventFlushLocked(ownerID, computerID string, q *eventQueue, delay time.Duration) {
	if q.timer != nil {
		return
	}
	q.timer = time.AfterFunc(delay, func() {
		rt.events.mu.Lock()
		defer rt.events.mu.Unlock()
		q.timer = nil
		if !rt.events.stopped && !q.inFlight && len(q.items) > 0 {
			rt.startEventFlushLocked(ownerID, computerID, q)
		}
	})
}

// startEventFlushLocked starts the computer's one flush. The caller holds
// rt.events.mu, and the runtime is not stopped, so the WaitGroup add never
// races Stop's wait.
func (rt *Runtime) startEventFlushLocked(ownerID, computerID string, q *eventQueue) {
	if rt.events.ctx == nil {
		rt.events.ctx, rt.events.cancel = context.WithCancel(context.Background())
	}
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
	q.inFlight = true
	layerCtx := rt.events.ctx
	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		rt.drainEventQueue(layerCtx, ownerID, computerID, q)
	}()
}

// armRouteContinuationLocked arms the pass that routes what a flush deferred,
// so it does not wait for a capture that may not come. The caller holds
// rt.events.mu.
func (rt *Runtime) armRouteContinuationLocked(ownerID, computerID string, q *eventQueue) {
	if q.continueTimer != nil {
		return
	}
	q.continueTimer = time.AfterFunc(eventRouteContinueDelay, func() {
		rt.events.mu.Lock()
		defer rt.events.mu.Unlock()
		q.continueTimer = nil
		if rt.events.stopped {
			return
		}
		q.routeDue = true
		if !q.inFlight {
			rt.startEventFlushLocked(ownerID, computerID, q)
		}
	})
}

// leaveRoutingToFlush asks the flush in flight, if there is one, for one more
// round with its routing pass, and reports whether it will make it. The drain
// reads routeDue under the same lock before it ends, so the ask is never lost.
func (rt *Runtime) leaveRoutingToFlush(ownerID, computerID string) bool {
	rt.events.mu.Lock()
	defer rt.events.mu.Unlock()
	q := rt.events.queues[eventKey(ownerID, computerID)]
	if rt.events.stopped || q == nil || !q.inFlight {
		return false
	}
	q.routeDue = true
	return true
}

// drainEventQueue resolves the queue until it is empty or the runtime
// stops.
func (rt *Runtime) drainEventQueue(layerCtx context.Context, ownerID, computerID string, q *eventQueue) {
	deferred := false
	for {
		rt.events.mu.Lock()
		if rt.events.stopped || (len(q.items) == 0 && !q.routeDue) {
			q.inFlight = false
			if !rt.events.stopped && deferred {
				rt.armRouteContinuationLocked(ownerID, computerID, q)
			}
			rt.events.mu.Unlock()
			return
		}
		items, routing := q.items, q.routeDue
		q.items = nil
		q.routeDue = false
		rt.events.mu.Unlock()
		log.Printf("event layer: flush begin queued=%d", len(items))
		// No deadline across the flush: each phase and each chunk has its own
		// (resolveEvents).
		report, err := rt.resolveEvents(layerCtx, ownerID, computerID, items)
		if err != nil {
			log.Printf("event layer: %d captures unresolved (whole flush failed, requeued with backoff): %v", len(items), err)
			rt.requeueEventRetries(ownerID, computerID, q, items)
			// The pass ended before it routed: a later one makes the round.
			deferred = deferred || routing
			continue
		}
		deferred = report.Deferred > 0
		log.Print(eventFlushLine(report))
		// A flush is "completed" only when it actually processed captures and
		// no chunk is still waiting on a retryable outage; a routing-only pass
		// or one with retryable chunks must not advance last_flush_at.
		if len(items) > 0 && len(report.Retryable) == 0 {
			rt.recordEventFlushCompleted(time.Now().UTC())
		}
		if len(report.Retryable) > 0 {
			rt.requeueEventRetries(ownerID, computerID, q, report.Retryable)
		}
	}
}

// requeueEventRetries puts captures whose Jev call failed transiently back on
// the live queue after a backoff, at most eventMaxRetries times. It is memory
// only: a crash or stop drops them (Law L6).
func (rt *Runtime) requeueEventRetries(ownerID, computerID string, q *eventQueue, failed []eventInput) {
	rt.events.mu.Lock()
	defer rt.events.mu.Unlock()
	if rt.events.stopped {
		return
	}
	seen := map[string]bool{}
	for _, in := range failed {
		id := strings.TrimSpace(in.Item.CaptureID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if in.Retries >= eventMaxRetries {
			log.Printf("event layer: %s unresolved after %d transient retries; not retrying again", id, in.Retries)
			continue
		}
		in.Retries++
		q.retry = append(q.retry, in)
	}
	if len(q.retry) == 0 || q.retryTimer != nil {
		return
	}
	round := 1
	for _, in := range q.retry {
		if in.Retries > round {
			round = in.Retries
		}
	}
	q.retryTimer = time.AfterFunc(eventRetryBackoff*time.Duration(round), func() {
		rt.events.mu.Lock()
		defer rt.events.mu.Unlock()
		q.retryTimer = nil
		if rt.events.stopped {
			return
		}
		if len(q.retry) > 0 {
			q.items = append(q.items, q.retry...)
			q.retry = nil
		}
		if !q.inFlight && len(q.items) > 0 {
			rt.startEventFlushLocked(ownerID, computerID, q)
		}
	})
}

// flushEventQueue starts a flush of one computer's queue now, unless one is
// running.
func (rt *Runtime) flushEventQueue(ownerID, computerID string) {
	rt.events.mu.Lock()
	defer rt.events.mu.Unlock()
	q := rt.events.queues[eventKey(ownerID, computerID)]
	if rt.events.stopped || q == nil || q.inFlight || len(q.items) == 0 {
		return
	}
	rt.startEventFlushLocked(ownerID, computerID, q)
}

// stopEventLayer stops the timers, cancels a running flush, and refuses new
// work. Queued captures are dropped and stay visibly unresolved; nothing
// resolves them at the next boot.
func (rt *Runtime) stopEventLayer() {
	rt.events.mu.Lock()
	defer rt.events.mu.Unlock()
	rt.events.stopped = true
	for _, q := range rt.events.queues {
		if q.timer != nil {
			q.timer.Stop()
			q.timer = nil
		}
		if q.retryTimer != nil {
			q.retryTimer.Stop()
			q.retryTimer = nil
		}
		if q.continueTimer != nil {
			q.continueTimer.Stop()
			q.continueTimer = nil
		}
		q.items = nil
		q.retry = nil
	}
	if rt.events.cancel != nil {
		rt.events.cancel()
	}
}

// eventFlushLine is the journal line of one flush, the same fields every time
// (the station V5 acceptance reads them; scripts/status-corpus-reuse): the
// questions the flush asked (queued: each waiting capture once) and how many
// were research's pages, the Jev calls, the shortlist by slot (recent: the
// slot's size; vector: the events the captures' neighbours led to; vector_new:
// those the recent slot did not already offer), vector=<neighbour rows>|
// unavailable with vector_state=ok|approximate|partial|unavailable, the
// captures with no neighbours by reason (missing_unembedded: no vector yet;
// missing_excluded: private, tombstoned, superseded or unknown; a deadline cut
// is partial, not missing; a capture whose vector the embedder refused is
// counted by corpusd as refused=, which this line does not carry, so it is in
// neither missing field), the neighbours that mapped to no event
// (vector_unmapped), what became of the questions, and the flush's wall time
// by phase (load_ms: ready list and index load; vec_ms; jev_ms; route_ms).
func eventFlushLine(r eventResolveReport) string {
	vector, state := "unavailable", "unavailable"
	var unembedded, excluded, unmapped int
	if r.vec != nil && r.vec.Unavailable == "" {
		vector, state = fmt.Sprintf("%d", r.vec.Rows), firstNonEmpty(r.vec.State, "ok")
		unembedded, excluded, unmapped = r.vec.Unembedded, r.vec.Excluded, len(r.vec.unmapped)
	}
	return fmt.Sprintf("event layer: resolved %d captures in %d calls: op=event_flush queued=%d research_reads=%d calls=%d shortlist_recent=%d shortlist_vector=%d shortlist_vector_new=%d vector=%s vector_state=%s missing_unembedded=%d missing_excluded=%d vector_unmapped=%d joined=%d minted=%d tentative=%d unresolved=%d corroborated=%d cost_usd=%.5f load_ms=%d vec_ms=%d jev_ms=%d route_ms=%d",
		r.Queued, r.Calls, r.Queued, r.ResearchReads, r.Calls, r.ShortRecent, len(r.vectorEvents), len(r.vectorOnlyEvts), vector, state, unembedded, excluded, unmapped,
		r.Joined, r.Minted, r.Tentative, r.Unresolved, len(r.Corroborated), r.CostUSD,
		r.LoadDur.Milliseconds(), r.VecDur.Milliseconds(), r.JevDur.Milliseconds(), r.RouteDur.Milliseconds())
}
