package vmctl

import (
	"context"
	"errors"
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
	Interval    time.Duration // between ticks (default one minute)
	CallTimeout time.Duration // one status call (default 20 s)
	ActTimeout  time.Duration // one restart in place, start to bound address (default 15 minutes)
	MaxRestarts int           // restarts of one computer inside Window (default 3)
	Window      time.Duration // default one hour

	mu       sync.Mutex
	seenDown map[string]int64       // computer -> placement epoch it was proven down at on the last tick
	restarts map[string][]time.Time // computer -> when the watcher restarted it
	stopped  map[string]int64       // computer -> placement epoch it was last reported stopped by instruction at
}

// SiteWatchAct is what one tick did about one computer.
type SiteWatchAct struct {
	ComputerID string
	Site       string
	Epoch      int64
	Act        string // "seen down", "stopped by instruction", "restarted", "already running", "not restarted", "restart failed", "gave up"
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
	}
	if m.Ready != nil && m.Ready() != nil {
		// Home cannot act on a placement now; what was seen before is stale.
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
	var acts []SiteWatchAct
	silent := map[string]bool{} // sites that did not answer this tick
	watched := map[string]bool{}
	for _, p := range rows {
		if p.State != placement.StatePlaced || p.Stuck != "" || p.SiteID == placement.HomeSiteID || p.SiteID == "" {
			continue
		}
		watched[p.ComputerID] = true
		if silent[p.SiteID] {
			delete(w.seenDown, p.ComputerID)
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
		ep, err := m.Endpoints(p.SiteID)
		if err != nil {
			cancel()
			silent[p.SiteID] = true
			delete(w.seenDown, p.ComputerID)
			m.logf("site watch: no endpoint for %s: %v", p.SiteID, err)
			continue
		}
		st, err := ep.Status(sctx, c, p.Epoch)
		cancel()
		if err != nil {
			// The site did not answer: nothing is known about any computer on it.
			silent[p.SiteID] = true
			delete(w.seenDown, p.ComputerID)
			m.logf("site watch: %s did not answer for %s: %v", p.SiteID, p.ComputerID, err)
			continue
		}
		if st.Unknown || st.Running {
			delete(w.seenDown, p.ComputerID)
			continue
		}
		act := SiteWatchAct{ComputerID: p.ComputerID, Site: p.SiteID, Epoch: p.Epoch}
		if st.StoppedAt > 0 && st.StoppedAt >= p.Epoch {
			// Down by instruction: not dead, not ours to start, not an alarm.
			// Said once for each epoch it is seen at.
			delete(w.seenDown, p.ComputerID)
			if w.stopped[p.ComputerID] != p.Epoch {
				w.stopped[p.ComputerID] = p.Epoch
				act.Act = "stopped by instruction"
				acts = append(acts, act)
				m.logf("site watch: %s is down on %s by instruction (stopped at placement epoch %d, placed at %d): left alone", p.ComputerID, p.SiteID, st.StoppedAt, p.Epoch)
			}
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
		now := m.now()
		recent := w.restarts[p.ComputerID][:0]
		for _, at := range w.restarts[p.ComputerID] {
			if now.Sub(at) < window {
				recent = append(recent, at)
			}
		}
		w.restarts[p.ComputerID] = recent
		if len(recent) >= max {
			// Two fresh looks are needed again once the window has passed.
			delete(w.seenDown, p.ComputerID)
			act.Act = "gave up"
			m.logf("<3>SITE-COMPUTER-DOWN computer=%s site=%s epoch=%d: down again after %d restarts in %s; the watcher has stopped for it: look at the site, then restart it in place (docs/reference/COLD-MOVE.md)", p.ComputerID, p.SiteID, p.Epoch, len(recent), window)
			acts = append(acts, act)
			continue
		}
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
