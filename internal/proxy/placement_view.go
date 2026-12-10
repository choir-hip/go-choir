package proxy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// The placement view is the proxy's in-memory copy of the home's `sites` and
// `placements` (station P3, docs/design/multi-host-2026-12-02.md, section 4.1).
//
// How a request learns the site: the computer's id is remembered from the last
// vmctl answer that named it (idMemo), and the view says where that computer is
// placed. Both are memory reads; no request waits on the control database. The
// view is read from the home's vmctl by one background reader that runs while
// requests arrive, and it is advisory in one direction only: a view that is
// missing, unreadable or older than viewMaxAge is ignored, and the request goes
// the way it went before this station (vmctl's resolve, which answers with the
// placement itself when the computer is not served here). So a home-placed
// computer's request cannot fail because the placement could not be read.
//
// The view also fences. A request holds a pin on (computer, site, epoch) for as
// long as it is in flight; when a read shows another epoch, state or site, the
// pin is cut and the request ends with a typed cause. A pin that is taken
// against a view that already moved is refused, which closes the gap between
// resolve and dial.

const (
	placementViewInterval = time.Second
	placementViewMaxAge   = 5 * time.Second
	placementViewIdleExit = 30 * time.Second
	placementViewReadTime = 3 * time.Second
)

// Typed route refusals (the `kind` of the 503).
const (
	routeKindMoving         = "computer_moving"
	routeKindRecovering     = "computer_recovering"
	routeKindSiteDown       = "site_unavailable"
	routeKindSiteUnset      = "site_not_configured"
	routeKindHoldFull       = "placement_hold_full"
	routeKindRemoved        = "computer_removed"
	routeKindOtherSite      = "computer_on_another_site"
	routeKindStale          = "route_stale"
	routeKindPlacementError = "placement_disagreement"
)

// routeRefusal is a request the router will not send anywhere: a typed,
// retryable 503. It is also the cause on a context that a cut ended, so a
// stream's close can say why.
type routeRefusal struct {
	Kind              string
	Message           string
	RetryAfterSeconds int
}

func (e *routeRefusal) Error() string { return "proxy route: " + e.Kind + ": " + e.Message }

func movingRefusal(retry int) *routeRefusal {
	return &routeRefusal{Kind: routeKindMoving, Message: "This computer is moving to another host. Please try again in a moment.", RetryAfterSeconds: retry}
}

// writeRouteRefusal answers a refusal as the typed 503 with Retry-After.
func writeRouteRefusal(w http.ResponseWriter, ref *routeRefusal) {
	retry := ref.RetryAfterSeconds
	if retry <= 0 {
		retry = 5
	}
	w.Header().Set("Retry-After", fmt.Sprint(retry))
	writeJSON(w, http.StatusServiceUnavailable, errorResponse{
		Error: ref.Message, Kind: ref.Kind, RetryAfterSeconds: retry,
	})
}

// routeWant is what a request was routed on; a pin refuses to exist, or is cut,
// when the view says otherwise.
type routeWant struct {
	ComputerID string
	SiteID     string
	Epoch      int64
}

type routePin struct {
	want routeWant
	cut  func(*routeRefusal)
}

// placementView is the copy. Zero value is not usable; use newPlacementView.
type placementView struct {
	fetch    func(context.Context) (*vmctl.PlacementSnapshot, error)
	now      func() time.Time
	interval time.Duration
	maxAge   time.Duration
	idleExit time.Duration

	mu        sync.Mutex
	home      string // the site_id of the last snapshot: home's vmctl's own id
	rows      map[string]placement.Placement
	sites     map[string]placement.Site
	fetchedAt time.Time
	changed   chan struct{}
	pins      map[*routePin]struct{}
	waiters   int

	// after is the reader's clock between reads (time.After in production);
	// a test hands it a channel it controls.
	after       func(time.Duration) <-chan time.Time
	readTimeout time.Duration

	seq       atomic.Uint64 // the number the next read starts with
	applied   uint64        // the highest read number applied; v.mu
	forcing   atomic.Bool
	lastForce atomic.Int64
	// enabled is set by Start: the reader runs only in a process that began
	// serving (cmd/proxy), and a handler built by a test is not one.
	enabled atomic.Bool

	lastTouch atomic.Int64
	running   atomic.Bool
	lastLog   atomic.Int64
}

func newPlacementView(fetch func(context.Context) (*vmctl.PlacementSnapshot, error)) *placementView {
	return &placementView{
		fetch: fetch, now: time.Now, after: time.After, readTimeout: placementViewReadTime,
		interval: placementViewInterval, maxAge: placementViewMaxAge, idleExit: placementViewIdleExit,
		changed: make(chan struct{}), pins: map[*routePin]struct{}{},
	}
}

// touch notes that a request needs the view and starts the reader if it is not
// running. It is two atomic operations on the request path.
func (v *placementView) touch() {
	if v == nil || v.fetch == nil || !v.enabled.Load() {
		return
	}
	v.lastTouch.Store(v.now().UnixNano())
	if v.running.CompareAndSwap(false, true) {
		go v.run()
	}
}

func (v *placementView) run() {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), v.readTimeout)
		err := v.refresh(ctx)
		cancel()
		if err != nil {
			v.logRefreshFailure(err)
		}
		<-v.after(v.interval)
		if !v.needed() {
			v.running.Store(false)
			// A request that touched between the check and the store would
			// have found running true and not started a reader.
			if v.needed() && v.running.CompareAndSwap(false, true) {
				continue
			}
			return
		}
	}
}

func (v *placementView) needed() bool {
	if time.Duration(v.now().UnixNano()-v.lastTouch.Load()) <= v.idleExit {
		return true
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.pins) > 0 || v.waiters > 0
}

func (v *placementView) logRefreshFailure(err error) {
	now := v.now().UnixNano()
	last := v.lastLog.Load()
	if now-last < int64(30*time.Second) || !v.lastLog.CompareAndSwap(last, now) {
		return
	}
	log.Printf("proxy: placement view not refreshed (routing continues as vmctl answers): %v", err)
}

// refresh reads the home once and applies the answer. A failed read changes
// nothing; the view simply ages.
func (v *placementView) refresh(ctx context.Context) error {
	// A read is numbered when it starts: a slow read that finishes after a
	// later one was applied must not put older rows back.
	seq := v.seq.Add(1)
	snap, err := v.fetch(ctx)
	if err != nil {
		return err
	}
	if snap == nil {
		return errors.New("empty placements answer")
	}
	v.apply(seq, snap)
	return nil
}

func (v *placementView) apply(seq uint64, snap *vmctl.PlacementSnapshot) {
	rows := make(map[string]placement.Placement, len(snap.Placements))
	for _, p := range snap.Placements {
		rows[p.ComputerID] = p
	}
	sites := make(map[string]placement.Site, len(snap.Sites))
	for _, s := range snap.Sites {
		sites[s.ID] = s
	}
	type cutting struct {
		pin *routePin
		ref *routeRefusal
	}
	var cuts []cutting
	v.mu.Lock()
	if seq <= v.applied {
		v.mu.Unlock()
		return
	}
	v.applied = seq
	v.rows, v.sites, v.fetchedAt = rows, sites, v.now()
	// site_id is the serving vmctl's own id, and only home's vmctl serves this
	// route. A body without one leaves what was known: unknown stays unknown.
	if snap.SiteID != "" && placement.ValidSiteID(snap.SiteID) {
		v.home = snap.SiteID
	}
	for pin := range v.pins {
		if ref := violation(pin.want, rows); ref != nil {
			cuts = append(cuts, cutting{pin, ref})
		}
	}
	for _, c := range cuts {
		delete(v.pins, c.pin)
	}
	close(v.changed)
	v.changed = make(chan struct{})
	v.mu.Unlock()
	for _, c := range cuts {
		c.pin.cut(c.ref)
	}
}

// violation is why a pin can no longer stand, or nil. A computer that is absent
// from the read is not a violation: the view has no basis to cut on.
func violation(w routeWant, rows map[string]placement.Placement) *routeRefusal {
	p, ok := rows[w.ComputerID]
	if !ok {
		return nil
	}
	if p.Epoch == w.Epoch && p.State == placement.StatePlaced && p.SiteID == w.SiteID {
		return nil
	}
	switch p.State {
	case placement.StateMoving:
		return movingRefusal(5)
	case placement.StateRecovering:
		return &routeRefusal{Kind: routeKindRecovering, Message: "This computer is being recovered. Please try again in a minute.", RetryAfterSeconds: 10}
	case placement.StateRemoved:
		return &routeRefusal{Kind: routeKindRemoved, Message: "This computer was removed.", RetryAfterSeconds: 30}
	}
	return &routeRefusal{Kind: routeKindStale, Message: "This computer moved to another host. Please retry.", RetryAfterSeconds: 1}
}

// freshLocked reports whether the view may be trusted now. v.mu must be held.
func (v *placementView) freshLocked() bool {
	return !v.fetchedAt.IsZero() && v.now().Sub(v.fetchedAt) <= v.maxAge
}

// fresh reports whether the view holds a non-expired snapshot.
func (v *placementView) fresh() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.freshLocked()
}

// lookup returns the placement row of a computer and the state of the site it
// names, only from a fresh view.
func (v *placementView) lookup(computerID string) (placement.Placement, placement.Site, bool) {
	if v == nil || computerID == "" {
		return placement.Placement{}, placement.Site{}, false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.freshLocked() {
		return placement.Placement{}, placement.Site{}, false
	}
	p, ok := v.rows[computerID]
	if !ok {
		return placement.Placement{}, placement.Site{}, false
	}
	return p, v.sites[p.SiteID], true
}

// site returns a site's row from a fresh view (the zero Site when unknown).
func (v *placementView) site(id string) placement.Site {
	if v == nil {
		return placement.Site{}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.freshLocked() {
		return placement.Site{}
	}
	return v.sites[id]
}

// register pins a request to want. It refuses, with the cause, when a fresh
// view already says the computer is elsewhere or moving: the epoch moved
// between resolve and dial. The returned func releases the pin.
func (v *placementView) register(want routeWant, cut func(*routeRefusal)) (func(), *routeRefusal) {
	if v == nil {
		return func() {}, nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.freshLocked() {
		if ref := violation(want, v.rows); ref != nil {
			return nil, ref
		}
	}
	pin := &routePin{want: want, cut: cut}
	v.pins[pin] = struct{}{}
	return func() {
		v.mu.Lock()
		delete(v.pins, pin)
		v.mu.Unlock()
	}, nil
}

// wait registers a waiter (so the reader keeps running) and returns the channel
// that closes at the next read, and a release func.
func (v *placementView) wait() (<-chan struct{}, func()) {
	if v == nil {
		return nil, func() {}
	}
	v.mu.Lock()
	v.waiters++
	ch := v.changed
	v.mu.Unlock()
	v.touch()
	return ch, func() {
		v.mu.Lock()
		v.waiters--
		v.mu.Unlock()
	}
}

// nextChange returns the channel that closes at the next applied read.
func (v *placementView) nextChange() <-chan struct{} {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.changed
}

// forceRefresh reads again soon, off the request path (a far site said the
// route was stale). One read at a time and at most one a second, so a run of
// stale answers cannot become a run of reads of the home.
func (v *placementView) forceRefresh() {
	if v == nil || v.fetch == nil {
		return
	}
	now := v.now().UnixNano()
	if last := v.lastForce.Load(); now-last < int64(time.Second) || !v.lastForce.CompareAndSwap(last, now) {
		return
	}
	if !v.forcing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer v.forcing.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), v.readTimeout)
		defer cancel()
		_ = v.refresh(ctx)
	}()
}

// homeSite is the site_id the snapshots named: false until one did.
func (v *placementView) homeSite() (string, bool) {
	if v == nil {
		return "", false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.home, v.home != ""
}

// hasSite reports whether a fresh view knows the site.
func (v *placementView) hasSite(id string) bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.freshLocked() {
		return false
	}
	_, ok := v.sites[id]
	return ok
}

// idMemo remembers which computer a (user, desktop) is, learned from vmctl's
// own answers. The id is stable, so there is no expiry; the table is bounded
// and starts over when full (the next request asks vmctl, as before).
type idMemo struct {
	mu sync.RWMutex
	m  map[string]string
}

const idMemoCap = 4096

func idMemoKey(userID, desktopID string) string {
	return strings.TrimSpace(userID) + "\x00" + strings.TrimSpace(desktopID)
}

func (m *idMemo) get(userID, desktopID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.m[idMemoKey(userID, desktopID)]
}

func (m *idMemo) put(userID, desktopID, computerID string) {
	if strings.TrimSpace(computerID) == "" {
		return
	}
	key := idMemoKey(userID, desktopID)
	m.mu.RLock()
	same := m.m[key] == computerID
	m.mu.RUnlock()
	if same {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil || len(m.m) >= idMemoCap {
		m.m = make(map[string]string)
	}
	m.m[key] = computerID
}

// holdGate bounds the requests held for a moving computer: in total and per
// computer. A request over either bound is answered at once with a typed 503;
// it is never queued.
type holdGate struct {
	mu          sync.Mutex
	total       int
	per         map[string]int
	maxTotal    int
	maxPerCompu int
	acquired    uint64 // slots ever taken (a test reads it)
}

const (
	defaultHoldMaxTotal = 256
	defaultHoldMaxPer   = 32
)

func (g *holdGate) acquire(computerID string) (func(), bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.per == nil {
		g.per = make(map[string]int)
	}
	if g.total >= g.maxTotal || g.per[computerID] >= g.maxPerCompu {
		return nil, false
	}
	g.total++
	g.acquired++
	g.per[computerID]++
	return func() {
		g.mu.Lock()
		g.total--
		if g.per[computerID]--; g.per[computerID] <= 0 {
			delete(g.per, computerID)
		}
		g.mu.Unlock()
	}, true
}
