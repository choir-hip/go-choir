package vmctl

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// SiteWatcher is home's watch over the computers placed on other sites. A site
// acts only on home's instructions, so a computer that dies there (its guest
// crashed, the site rebooted) stays down until home says start. The watcher
// says it: a computer simply placed on a site, which the site proves down on
// two ticks in a row at the same placement epoch, is restarted in place
// (Mover.RestartInPlace, the operator's act, with all its refusals).
//
// What it leaves alone: a row a move marked or is moving (that move's to
// finish), a site that cannot be reached or cannot say, a computer that runs.
// It never moves a computer and never writes a placement.
//
// It also delivers a release: a computer that runs on a site an older guest
// release than home's, once the site boots home's release, is given a planned
// restart in place (Mover.RefreshInPlace), as a deploy does for a computer at
// home. Only an idle computer: a busy one is asked again each tick (the ask
// touches nothing when it is refused). One try for each computer and release
// in the life of this process, so a refresh that does not take is not
// repeated; a restart of home's vmctl allows one more, which a deploy also
// costs a computer at home.
//
// It also binds a running computer whose address home holds none for (a refresh
// in place or a restart whose bind was cut by the site's controller restarting):
// Mover.BindInPlace, which starts nothing, at the next look and every look after
// until it takes.
//
// A computer that runs but whose guest says, on two looks, that its persistent
// disk refuses writes is stopped for a restart (unwritable_disk.go), under the
// same hold and the same bound; the restart is then the ordinary one above.
//
// A computer under a maintenance hold (Held; an operator's or the crash-loop
// bound's) is not refreshed and not restarted, and is not counted toward the
// bound or the alarm. A bind is still done (see Tick). The operator's own acts
// (Mover.RefreshInPlace, RestartInPlace) never read the hold.
//
// A computer the site was told to stop is not revived and is not an alarm:
// every instructed stop leaves a stop floor on the site, the site's status
// reports it, and a computer down at or below its floor is left alone (the
// site would refuse the start in any case). A move writes its mark on the row
// before it stops anything.
//
// A computer that keeps dying is not restarted for ever: after MaxRestarts in
// Window the watcher stops for that computer and says so each time it is seen
// down twice again, until the window passes or the computer leaves the watch
// (it is moved, or a move marks its row). That is a bound on a crash loop.
type SiteWatcher struct {
	Mover       *Mover
	Interval    time.Duration                // between ticks (default one minute)
	CallTimeout time.Duration                // one status call (default 20 s)
	ActTimeout  time.Duration                // one restart in place, start to bound address (default 15 minutes)
	MaxRestarts int                          // restarts of one computer inside Window (default 3)
	Window      time.Duration                // default one hour
	Held        func(computerID string) bool // home's maintenance hold; nil: nothing is held

	mu       sync.Mutex
	seenDown map[string]int64       // computer -> placement epoch it was proven down at on the last tick
	restarts map[string][]time.Time // computer -> when the watcher restarted it
	stopped  map[string]int64       // computer -> placement epoch it was last reported stopped by instruction at
	tried    map[string]string      // computer -> the release a refresh in place was last tried for (done, or failed past a retry)
	homeErr  string                 // the last error reading home, logged once
	bindErr  map[string]string      // computer -> the last refused bind, logged once for each message
	waiting  map[string]string      // computer -> the release its refresh was last logged as waiting for (busy)
	heldSaid map[string]bool        // computer -> a hold was logged for it and has not lifted
	gaveUp   map[string]*SiteUnsure // computer -> proven down, and the watcher has stopped restarting it (the cap)
	unsure   map[string]*SiteUnsure // computer -> consecutive looks at which the site neither said up nor proved down

	unwritable map[string]int64 // computer -> boot epoch whose disk refused writes at the last tick

	pubMu     sync.Mutex
	published []SiteUnsure // the computers at SiteUnsureLooks or more, as of the last tick
}

// SiteUnsureLooks is how many looks in a row (a minute apart) a computer placed
// on a site may be neither up nor proven down before it is counted in vmctl's
// /health (site_computers_unsure) and the alert unit fails. The watcher acts on
// two looks; a site's controller restart for a deploy takes about one; five is
// more than twice the first and past the second. 2026-12-08: a computer was in
// that state for two and a half hours and nothing said so.
const SiteUnsureLooks = 5

// SiteUnsure is a computer the site cannot say anything about.
type SiteUnsure struct {
	ComputerID string `json:"computer_id"`
	Site       string `json:"site"`
	Epoch      int64  `json:"epoch"`
	Looks      int    `json:"looks"`
	Why        string `json:"why"`
}

// Unsure is the computers placed on a site that have been neither up nor proven
// down for SiteUnsureLooks looks in a row, as of the last tick, sorted by id. It
// does not wait for a tick in progress.
func (w *SiteWatcher) Unsure() []SiteUnsure {
	w.pubMu.Lock()
	defer w.pubMu.Unlock()
	return append([]SiteUnsure(nil), w.published...)
}

// publishUnsure makes the count of this tick the one Unsure answers.
func (w *SiteWatcher) publishUnsure() {
	var out []SiteUnsure
	for _, u := range w.unsure {
		if u.Looks >= SiteUnsureLooks {
			out = append(out, *u)
		}
	}
	for _, u := range w.gaveUp {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ComputerID < out[j].ComputerID })
	w.pubMu.Lock()
	w.published = out
	w.pubMu.Unlock()
}

// lookUnsure counts this look at the computer as one the site could not settle
// (why), or clears the count (why == "").
func (w *SiteWatcher) lookUnsure(p placement.Placement, why string) {
	if why == "" {
		delete(w.unsure, p.ComputerID)
		return
	}
	u := w.unsure[p.ComputerID]
	if u == nil || u.Epoch != p.Epoch || u.Site != p.SiteID {
		u = &SiteUnsure{ComputerID: p.ComputerID, Site: p.SiteID, Epoch: p.Epoch}
		w.unsure[p.ComputerID] = u
	}
	u.Looks++
	u.Why = why
	if u.Looks == SiteUnsureLooks {
		w.Mover.logf("<3>SITE-COMPUTER-UNSURE computer=%s site=%s epoch=%d: neither up nor proven down on %d looks in a row (%s): the site cannot say whether it runs; look at the site (docs/reference/COLD-MOVE.md)", p.ComputerID, p.SiteID, p.Epoch, u.Looks, why)
	}
}

// SiteWatchAct is what one tick did about one computer.
type SiteWatchAct struct {
	ComputerID string
	Site       string
	Epoch      int64
	Act        string // "seen down", "stopped by instruction", "restarted", "already running", "not restarted", "restart failed", "gave up", "seen unwritable", "stopped unwritable", "stop failed", "refreshed", "already current", "refresh waits", "refresh failed", "bound", "bind waits", "bind failed"
	Err        error
}

func (w *SiteWatcher) defaults() (interval, call, act, window time.Duration, max int) {
	interval, call, act, window, max = w.Interval, w.CallTimeout, w.ActTimeout, w.Window, w.MaxRestarts
	if act <= 0 {
		act = 15 * time.Minute
	}
	if interval <= 0 {
		interval = time.Minute
	}
	if call <= 0 {
		call = 20 * time.Second
	}
	if window <= 0 {
		window = time.Hour
	}
	if max <= 0 {
		max = 3
	}
	return
}

// Run ticks until ctx ends. The interval is the gap between the end of one
// tick and the start of the next, so two looks at a computer are never closer
// than that, however long a tick took.
func (w *SiteWatcher) Run(ctx context.Context) {
	interval, _, _, _, _ := w.defaults()
	for {
		t := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
			w.Tick(ctx)
		}
	}
}

// Tick looks once at every computer placed on another site.
func (w *SiteWatcher) Tick(ctx context.Context) []SiteWatchAct {
	m := w.Mover
	if m == nil || m.Store == nil {
		return nil
	}
	_, call, actTimeout, window, max := w.defaults()
	// One tick at a time (Run is its only caller outside tests); every call a
	// tick makes has its own deadline, so the lock is never held without bound.
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.seenDown == nil {
		w.seenDown, w.restarts, w.stopped = map[string]int64{}, map[string][]time.Time{}, map[string]int64{}
		w.tried, w.waiting = map[string]string{}, map[string]string{}
	}
	if w.bindErr == nil {
		w.bindErr = map[string]string{}
	}
	if w.unsure == nil {
		w.unsure = map[string]*SiteUnsure{}
	}
	if w.gaveUp == nil {
		w.gaveUp = map[string]*SiteUnsure{}
	}
	if w.heldSaid == nil {
		w.heldSaid = map[string]bool{}
	}
	defer w.publishUnsure()
	// Only the last tick's looks count: a tick that learns nothing about a
	// computer (no answer, unknown, held, home not ready) forgets its look.
	seenUnwritable := w.unwritable
	w.unwritable = map[string]int64{}
	if m.Ready != nil && m.Ready() != nil {
		// Home cannot act on a placement now; what was seen before is stale.
		// The counts are kept across a tick that learns nothing: wiping them would
		// send a false "recovered" and a re-fire.
		w.seenDown = map[string]int64{}
		return nil
	}
	lctx, lcancel := context.WithTimeout(ctx, call)
	rows, err := m.Store.List(lctx)
	lcancel()
	if err != nil {
		w.seenDown = map[string]int64{}
		m.logf("site watch: the placements cannot be read: %v", err)
		return nil
	}
	home, err := m.home(ctx)
	if err != nil {
		// Skip the tick and keep what the watcher has seen: it learned nothing
		// about the computers, so it forgets nothing. Say it once per state of
		// error, not once a minute.
		if msg := err.Error(); w.homeErr != msg {
			w.homeErr = msg
			m.logf("site watch: home's site is not known, skipping ticks until it is: %v", err)
		}
		return nil
	}
	w.homeErr = ""
	var acts []SiteWatchAct
	silent := map[string]bool{} // sites that did not answer this tick
	watched := map[string]bool{}
	for _, p := range rows {
		if p.State != placement.StatePlaced || p.Stuck != "" || p.SiteID == home || p.SiteID == "" {
			continue
		}
		watched[p.ComputerID] = true
		if silent[p.SiteID] {
			delete(w.seenDown, p.ComputerID)
			w.lookUnsure(p, "the site did not answer")
			continue
		}
		sctx, cancel := context.WithTimeout(ctx, call)
		c, err := m.Computer(sctx, p.ComputerID)
		if err != nil {
			cancel()
			delete(w.seenDown, p.ComputerID)
			m.logf("site watch: %s cannot be read from the registry: %v", p.ComputerID, err)
			continue
		}
		ep, err := m.Endpoints(ctx, p.SiteID)
		if err != nil {
			cancel()
			silent[p.SiteID] = true
			delete(w.seenDown, p.ComputerID)
			w.lookUnsure(p, "home has no endpoint for the site")
			m.logf("site watch: no endpoint for %s: %v", p.SiteID, err)
			continue
		}
		status := ep.Status
		if asker, ok := ep.(guestHealthStatuser); ok {
			status = asker.StatusWithGuestHealth
		}
		st, err := status(sctx, c, p.Epoch)
		cancel()
		if err != nil {
			// The site did not answer: nothing is known about any computer on it.
			silent[p.SiteID] = true
			delete(w.seenDown, p.ComputerID)
			w.lookUnsure(p, "the site did not answer")
			m.logf("site watch: %s did not answer for %s: %v", p.SiteID, p.ComputerID, err)
			continue
		}
		if st.Unknown {
			why := "the site says it cannot tell whether the computer runs"
			if st.UnknownWhy != "" {
				why += ": " + st.UnknownWhy
			}
			w.lookUnsure(p, why)
		} else {
			w.lookUnsure(p, "") // up, or proven down: the site can say
		}
		if st.Unknown || st.Running {
			refusing := st.Running && st.GuestHealth != nil && st.GuestHealth.DiskRefusal == "EROFS"
			if st.Running && !refusing {
				delete(w.gaveUp, p.ComputerID) // it runs again; a silent site or an unreadable table keeps the count
			}
			delete(w.seenDown, p.ComputerID)
			if a, ok := w.bind(ctx, p, c, st, actTimeout); ok {
				acts = append(acts, a)
			}
			// A maintenance hold stops what home does on its own: a refresh
			// stops a computer and boots it again. The bind above is not that:
			// it starts nothing, and a running computer with no address bound
			// is unreachable, so the hold does not block it.
			if w.held(p) {
				acts = append(acts, SiteWatchAct{ComputerID: p.ComputerID, Site: p.SiteID, Epoch: p.Epoch, Act: "held"})
				continue
			}
			// Ahead of the refresh: a refresh would stop it on one look.
			if refusing {
				acts = append(acts, w.stopUnwritable(ctx, p, st, seenUnwritable, actTimeout))
				continue
			}
			if a, ok := w.refresh(ctx, p, st, actTimeout); ok {
				acts = append(acts, a)
			}
			continue
		}
		act := SiteWatchAct{ComputerID: p.ComputerID, Site: p.SiteID, Epoch: p.Epoch}
		if st.StoppedAt > 0 && st.StoppedAt >= p.Epoch {
			// Down by instruction: not dead, not ours to start, not an alarm.
			// Said once for each epoch it is seen at.
			delete(w.seenDown, p.ComputerID)
			delete(w.gaveUp, p.ComputerID) // an operator's stop ends the give-up
			if w.stopped[p.ComputerID] != p.Epoch {
				w.stopped[p.ComputerID] = p.Epoch
				act.Act = "stopped by instruction"
				acts = append(acts, act)
				m.logf("site watch: %s is down on %s by instruction (stopped at placement epoch %d, placed at %d): left alone", p.ComputerID, p.SiteID, st.StoppedAt, p.Epoch)
			}
			continue
		}
		if w.held(p) {
			// Not restarted, and nothing is counted: a hold is not a crash loop
			// and not an alarm. Two fresh looks are needed once it lifts.
			delete(w.seenDown, p.ComputerID)
			delete(w.gaveUp, p.ComputerID)
			act.Act = "held"
			acts = append(acts, act)
			continue
		}
		if at, ok := w.seenDown[p.ComputerID]; !ok || at != p.Epoch {
			// First sighting at this epoch: a move or a restart may be between
			// its steps. Act only if it is still down on the next tick.
			w.seenDown[p.ComputerID] = p.Epoch
			act.Act = "seen down"
			acts = append(acts, act)
			continue
		}
		recent := restartsInWindow(w.restarts[p.ComputerID], m.now(), window)
		w.restarts[p.ComputerID] = recent
		if len(recent) >= max {
			// Two fresh looks are needed again once the window has passed.
			delete(w.seenDown, p.ComputerID)
			act.Act = "gave up"
			w.gaveUp[p.ComputerID] = &SiteUnsure{ComputerID: p.ComputerID, Site: p.SiteID, Epoch: p.Epoch, Looks: len(recent),
				Why: fmt.Sprintf("proven down on the site after %d restarts in %s: the watcher has stopped restarting it (SITE-COMPUTER-DOWN); restart it in place by hand", len(recent), window)}
			m.logf("<3>SITE-COMPUTER-DOWN computer=%s site=%s epoch=%d: down again after %d restarts in %s; the watcher has stopped for it: look at the site, then restart it in place (docs/reference/COLD-MOVE.md)", p.ComputerID, p.SiteID, p.Epoch, len(recent), window)
			acts = append(acts, act)
			continue
		}
		delete(w.gaveUp, p.ComputerID)
		m.logf("site watch: %s is down on %s at placement epoch %d: restarting it in place", p.ComputerID, p.SiteID, p.Epoch)
		actx, acancel := context.WithTimeout(ctx, actTimeout)
		rc, err := m.RestartInPlace(actx, p.ComputerID, p.Epoch)
		acancel()
		// Whatever happened, the next act needs two fresh looks.
		delete(w.seenDown, p.ComputerID)
		switch {
		case err == nil:
			if rc.Outcome == "restarted" {
				w.restarts[p.ComputerID] = append(w.restarts[p.ComputerID], m.now())
			}
			act.Act = rc.Outcome
			m.logf("site watch: %s on %s: %s", p.ComputerID, p.SiteID, rc.Outcome)
		case errors.Is(err, ErrRowChanged) || errors.Is(err, ErrNothingToDo) || errors.Is(err, ErrSiteNotDown) || errors.Is(err, ErrMoveBusy) || errors.Is(err, ErrHomeDegraded):
			// Refused before anything was started (something else acted, or
			// holds the computer, between the look and the act): no boot was
			// spent, so it does not count against the bound.
			act.Act, act.Err = "not restarted", err
			m.logf("site watch: %s on %s was not restarted: %v", p.ComputerID, p.SiteID, err)
		default:
			// Any other failure counts against the bound: a start may have been
			// tried.
			w.restarts[p.ComputerID] = append(w.restarts[p.ComputerID], m.now())
			act.Act, act.Err = "restart failed", err
			m.logf("<3>site watch: the restart in place of %s on %s failed: %v", p.ComputerID, p.SiteID, err)
		}
		acts = append(acts, act)
	}
	for id := range w.seenDown {
		if !watched[id] {
			delete(w.seenDown, id)
		}
	}
	for id := range w.heldSaid {
		if !watched[id] {
			delete(w.heldSaid, id)
		}
	}
	for id := range w.tried {
		if !watched[id] {
			delete(w.tried, id)
		}
	}
	for id := range w.bindErr {
		if !watched[id] {
			delete(w.bindErr, id)
		}
	}
	for id := range w.waiting {
		if !watched[id] {
			delete(w.waiting, id)
		}
	}
	for id := range w.gaveUp {
		if !watched[id] {
			delete(w.gaveUp, id)
		}
	}
	for id := range w.unsure {
		if !watched[id] {
			delete(w.unsure, id)
		}
	}
	for id := range w.stopped {
		if !watched[id] {
			delete(w.stopped, id)
		}
	}
	for id := range w.restarts {
		if !watched[id] {
			delete(w.restarts, id) // moved home, or marked by a move: an operator acted
		}
	}
	return acts
}

// held reports whether home holds the computer under a maintenance hold, and
// says so once for each hold. A skip for a hold writes nothing the watcher
// remembers (not tried, not a restart, not a sighting), so the first look after
// the hold lifts acts as it would have.
func (w *SiteWatcher) held(p placement.Placement) bool {
	if w.Held == nil || !w.Held(p.ComputerID) {
		delete(w.heldSaid, p.ComputerID)
		return false
	}
	if !w.heldSaid[p.ComputerID] {
		w.heldSaid[p.ComputerID] = true
		w.Mover.logf("site watch: %s on %s is under a maintenance hold: not refreshed or restarted until it lifts", p.ComputerID, p.SiteID)
	}
	return true
}

// bind gives a running computer its address when home holds none for it: the
// refresh in place (or restart) that started it was cut before its bind (the
// site's controller restarted), and nothing else would bind it. It looks at
// what the site says now (running, known, started under this placement epoch,
// a guest address) and at the table: bound means a row for this computer, at
// this epoch, for the VM home's registry names. An unreadable table is not
// "unbound": nothing is done. The act is Mover.BindInPlace, which takes the
// computer's lock (a move or refresh in flight is waited for, not raced),
// reads the site again, and binds only at the epoch it read under the lock.
// Fencing residual: the site's status carries no VM id, so the bound VM id is
// the registry's, read under the computer's lock, and safety rests on that and
// on BindSiteGuest's keys (the placement epoch, read FOR SHARE, and the
// address's holder). The watch never writes a row for a computer whose row is
// marked, moving, recovering or at home, and never while another act holds it.
// A refused bind is asked again at the next look (a minute later), said once
// for each reason. ok is false when there was nothing to do.
func (w *SiteWatcher) bind(ctx context.Context, p placement.Placement, c MoveComputer, st EndpointStatus, actTimeout time.Duration) (SiteWatchAct, bool) {
	m := w.Mover
	act := SiteWatchAct{ComputerID: p.ComputerID, Site: p.SiteID, Epoch: p.Epoch}
	if st.Unknown || !st.Running || st.StartedAtMove != p.Epoch || st.GuestAddress == "" {
		delete(w.bindErr, p.ComputerID)
		return act, false
	}
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	g, err := m.Store.SiteGuestAt(rctx, p.SiteID, st.GuestAddress)
	cancel()
	switch {
	case err == nil:
		if g.ComputerID == p.ComputerID && g.Epoch == p.Epoch && g.VMID == c.VMID {
			delete(w.bindErr, p.ComputerID)
			return act, false
		}
		// A row for this computer at another epoch or VM id, or for a computer
		// that no longer holds the address: BindSiteGuest decides (it refuses
		// an address a live computer holds, and rewrites this computer's own).
	case errors.Is(err, placement.ErrNotFound):
	default:
		// Not read: not "unbound". Nothing is done; said once for each reason.
		w.sayBind(p.ComputerID, "<3>", fmt.Sprintf("site watch: the binding of %s on %s cannot be read, nothing done: %v", p.ComputerID, p.SiteID, err))
		return act, false
	}
	actx, acancel := context.WithTimeout(ctx, actTimeout)
	_, err = m.BindInPlace(actx, p.ComputerID, p.Epoch)
	acancel()
	switch {
	case err == nil:
		delete(w.bindErr, p.ComputerID)
		act.Act = "bound"
		m.logf("site watch: %s runs on %s at placement epoch %d with no address bound: bound it", p.ComputerID, p.SiteID, p.Epoch)
	case errors.Is(err, ErrMoveBusy) || errors.Is(err, ErrRowChanged) || errors.Is(err, ErrNothingToDo) || errors.Is(err, ErrHomeDegraded) || errors.Is(err, ErrSiteNotRunning):
		// Held by another act, a move's mark is on the row, or the row or the
		// site moved on since the look: nothing was written; the next look
		// decides. Said once for each reason, so a no-op that does not clear
		// is not silent.
		act.Act, act.Err = "bind waits", err
		w.sayBind(p.ComputerID, "", fmt.Sprintf("site watch: %s on %s runs with no address bound and the bind waits: %v", p.ComputerID, p.SiteID, err))
	default:
		act.Act, act.Err = "bind failed", err
		w.sayBind(p.ComputerID, "<3>", fmt.Sprintf("site watch: %s runs on %s with no address bound and the bind failed (tried again at the next look): %v", p.ComputerID, p.SiteID, err))
	}
	return act, true
}

// sayBind logs msg unless it is the last thing said about this computer's bind.
func (w *SiteWatcher) sayBind(id, level, msg string) {
	if w.bindErr[id] == msg {
		return
	}
	w.bindErr[id] = msg
	w.Mover.logf("%s%s", level, msg)
}

// refresh gives a running computer home's release when that would deliver
// something (see the type's comment). ok is false when there was nothing to do.
func (w *SiteWatcher) refresh(ctx context.Context, p placement.Placement, st EndpointStatus, actTimeout time.Duration) (SiteWatchAct, bool) {
	m := w.Mover
	act := SiteWatchAct{ComputerID: p.ComputerID, Site: p.SiteID, Epoch: p.Epoch}
	if st.Unknown || !st.Running || st.StartedAtMove != p.Epoch || m.HomeRelease == nil {
		return act, false
	}
	target := strings.TrimSpace(m.HomeRelease())
	// A site that does not boot home's release yet has nothing to deliver; a
	// guest whose release the site cannot name is left to the operator.
	// Behind means: not on the release a boot of this computer would use now
	// (EndpointStatus.LaunchRelease), which for a layered-ring or held
	// computer is not the site's current release.
	if target == "" || st.GuestRelease != target || st.RunningRelease == "" || st.LaunchRelease == "" || st.runsLaunchRelease() {
		return act, false
	}
	// One try for each release this computer would boot, under each release
	// of home's.
	key := target + " -> " + st.LaunchRelease
	if w.tried[p.ComputerID] == key {
		return act, false
	}
	actx, cancel := context.WithTimeout(ctx, actTimeout)
	rc, err := m.RefreshInPlace(actx, p.ComputerID, p.Epoch, false)
	cancel()
	switch {
	case err == nil:
		w.tried[p.ComputerID] = key
		delete(w.waiting, p.ComputerID)
		act.Act = rc.Outcome
		m.logf("site watch: %s on %s: %s (release %s; home is on %s)", p.ComputerID, p.SiteID, rc.Outcome, st.LaunchRelease, target)
	case errors.Is(err, ErrComputerBusy) || errors.Is(err, ErrMoveBusy) || errors.Is(err, ErrRowChanged) || errors.Is(err, ErrNothingToDo) || errors.Is(err, ErrHomeDegraded) || errors.Is(err, ErrSiteNotRunning) || errors.Is(err, ErrSiteLacksRelease) || errors.Is(err, ErrHomeReleaseUnknown):
		// Refused before anything was stopped: asked again next tick, said once.
		act.Act, act.Err = "refresh waits", err
		if w.waiting[p.ComputerID] != key {
			w.waiting[p.ComputerID] = key
			m.logf("site watch: the refresh of %s on %s to release %s waits: %v", p.ComputerID, p.SiteID, target, err)
		}
	default:
		// Something was tried and failed: not tried again for this release. If
		// the computer was left down, the watch above restarts it.
		w.tried[p.ComputerID] = key
		act.Act, act.Err = "refresh failed", err
		m.logf("<3>site watch: the refresh in place of %s on %s to release %s failed: %v", p.ComputerID, p.SiteID, target, err)
	}
	return act, true
}

// RegistryHeld is the SiteWatcher's Held: whether home's registry holds the
// computer under a maintenance hold, an operator's or the crash-loop bound's
// (both are one durable HoldStatus). An unknown computer is not held.
func RegistryHeld(r *OwnershipRegistry) func(computerID string) bool {
	return func(computerID string) bool {
		r.mu.RLock()
		defer r.mu.RUnlock()
		return r.byComputerIDLocked(computerID).IsHeld()
	}
}
