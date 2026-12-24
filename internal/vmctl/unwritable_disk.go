package vmctl

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/persistentdisk"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// A computer on a site whose persistent disk is read-only, on the release it
// should run, is never refreshed, so nothing restarts it and it stays wedged
// (2026-12-23: three guests, 12 hours). Its guest says so in /health. Two
// ticks in a row a minute apart that see the same boot say it, and the site
// watch stops it, if the guest's planned-restart answer says it too; the
// ordinary restart in place follows. A maintenance hold stops it, and so does
// the restart bound (three restarts in an hour, counted in memory, per vmctl
// process, while the computer stays watched). Home needs none of this: its
// operator's restart already proceeds for a guest that gives no usable answer.
// No other stop is changed: a refresh or a move of such a computer fails on its
// marker, and the watch restarts it first.

const (
	unwritableRestartMax    = 3
	unwritableRestartWindow = time.Hour
)

// restartsInWindow keeps the restarts inside the window ending now.
func restartsInWindow(at []time.Time, now time.Time, window time.Duration) []time.Time {
	recent := at[:0]
	for _, t := range at {
		if now.Sub(t) < window {
			recent = append(recent, t)
		}
	}
	return recent
}

// guestSaysDiskUnwritable reads the one answer that permits a stop with no
// marker: the typed reason with errno EROFS. No error text stands in for it.
func guestSaysDiskUnwritable(status int, detail string) bool {
	var answer struct {
		Reason string `json:"reason"`
		Errno  string `json:"errno"`
	}
	return status == http.StatusServiceUnavailable && json.Unmarshal([]byte(detail), &answer) == nil &&
		answer.Reason == persistentdisk.RefusalReason && answer.Errno == "EROFS"
}

// unwritableConfirmer is a marker that can ask a guest about its disk without
// asking it to write anything.
type unwritableConfirmer interface {
	confirmUnwritable(ctx context.Context, own VMOwnership) (guestMarkOutcome, string)
}

// confirmUnwritable is GET on the planned-restart route (a guest that does not
// know it answers 404 or 405). Only guestMarkDiskUnwritable permits a stop.
func (m httpGuestMarker) confirmUnwritable(ctx context.Context, own VMOwnership) (guestMarkOutcome, string) {
	base := strings.TrimRight(strings.TrimSpace(own.ComputerURL), "/")
	if base == "" {
		return guestMarkUnavailable, "computer has no URL"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+plannedRestartGuestPath, nil)
	if err != nil {
		return guestMarkUnavailable, err.Error()
	}
	hostauth.MarkInternal(req)
	resp, err := m.httpClient().Do(req)
	if err != nil {
		return guestMarkUnavailable, err.Error()
	}
	defer resp.Body.Close()
	detail := strings.TrimSpace(string(mustReadLimited(resp.Body, 4<<10)))
	switch {
	case resp.StatusCode == http.StatusConflict:
		return guestMarkBusy, detail
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusMethodNotAllowed:
		return guestMarkUnsupported, detail
	case guestSaysDiskUnwritable(resp.StatusCode, detail):
		return guestMarkDiskUnwritable, detail
	}
	return guestMarkUnavailable, fmt.Sprintf("guest answered %d: %s", resp.StatusCode, detail)
}

// StopIfUnwritable is the stop for a restart of the one boot named, of a guest
// that answers that its disk is read-only, and of no other. It asks for no
// marker.
func (h *HostController) StopIfUnwritable(ctx context.Context, vmID, computerID string, epoch, bootEpoch int64) error {
	return h.stopBoot(ctx, vmID, computerID, epoch, bootEpoch, func(marker guestPlannedRestartMarker, own VMOwnership) (bool, error) {
		confirmer, ok := marker.(unwritableConfirmer)
		if !ok {
			return false, hErr(http.StatusConflict, nil, "this host cannot ask the guest about its disk: not stopped")
		}
		outcome, detail := confirmer.confirmUnwritable(ctx, own)
		if outcome != guestMarkDiskUnwritable {
			return false, hErr(http.StatusConflict, nil, "the guest does not answer that its disk refuses writes (%s): not stopped: %s", outcome, detail)
		}
		log.Printf("vmctl: stop for a restart: vm=%s: the guest's persistent disk refuses writes; stopping with no planned-restart marker (a crash boot closes its open work): %s", vmID, detail)
		return false, nil
	})
}

// StopUnwritable is the stop, for a restart, of a computer that runs on its
// site and whose disk is read-only: the refresh in place's stop without its
// release checks. bootEpoch names the one boot that was looked at, and held is
// read again once the computer's lock is taken. The site stops it only if the
// guest answers that its disk is read-only. It starts nothing: the
// computer is then down with no stop floor, which the site watch restarts in
// place.
func (m *Mover) StopUnwritable(ctx context.Context, computerID string, expectedEpoch, bootEpoch int64, held func(computerID string) bool) error {
	p, c, lk, done, err := m.enter(ctx, computerID)
	if err != nil {
		return err
	}
	defer done()
	home, err := m.home(ctx)
	if err != nil {
		return err
	}
	if p.Epoch != expectedEpoch || p.State != placement.StatePlaced || p.Stuck != "" || p.SiteID == home {
		return fmt.Errorf("%w (%s on %s at epoch %d, %q)", ErrRowChanged, p.State, p.SiteID, p.Epoch, p.Stuck)
	}
	if held != nil && held(c.ComputerID) {
		return fmt.Errorf("%w: %s is under a maintenance hold", ErrNothingToDo, c.ComputerID)
	}
	ep, err := m.Endpoints(ctx, p.SiteID)
	if err != nil {
		return err
	}
	stopper, ok := ep.(restartStopper)
	if !ok {
		return fmt.Errorf("%w: the site %s has no stop for a restart", ErrNothingToDo, p.SiteID)
	}
	run := &moveRun{m: m, c: c, row: p, lock: lk, src: ep}
	if err := run.stillPlaced(ctx, p); err != nil {
		return err
	}
	if err := stopper.StopIfUnwritable(ctx, c, p.Epoch, bootEpoch); err != nil {
		return err
	}
	// Down, it gives up its address like a refresh in place: the site may hand
	// it to another computer before this one starts. The restart binds again.
	if err := run.alive(); err != nil {
		return fmt.Errorf("the computer was stopped on %s and this act lost its lock: %w", p.SiteID, err)
	}
	if err := m.Store.ReleaseSiteGuests(ctx, p.ComputerID); err != nil {
		return fmt.Errorf("the computer was stopped on %s and its address could not be released: %w", p.SiteID, err)
	}
	return nil
}

// stopUnwritable is the site watch's act for a running guest that says its disk
// is read-only; seen is what the last tick saw. The restart that follows is
// counted by the watch's bound, so a computer at the bound is left running (it
// still answers reads) and alarmed.
func (w *SiteWatcher) stopUnwritable(ctx context.Context, p placement.Placement, st EndpointStatus, seen map[string]int64, actTimeout time.Duration) SiteWatchAct {
	m := w.Mover
	_, _, _, window, max := w.defaults()
	act := SiteWatchAct{ComputerID: p.ComputerID, Site: p.SiteID, Epoch: p.Epoch}
	if at, ok := seen[p.ComputerID]; !ok || at != st.BootEpoch {
		w.unwritable[p.ComputerID] = st.BootEpoch
		act.Act = "seen unwritable"
		return act
	}
	recent := restartsInWindow(w.restarts[p.ComputerID], m.now(), window)
	w.restarts[p.ComputerID] = recent
	if len(recent) >= max {
		w.unwritable[p.ComputerID] = st.BootEpoch
		act.Act = "gave up"
		w.gaveUp[p.ComputerID] = &SiteUnsure{ComputerID: p.ComputerID, Site: p.SiteID, Epoch: p.Epoch, Looks: len(recent),
			Why: fmt.Sprintf("its persistent disk refuses writes (%s) after %d restarts in %s: the watcher has stopped restarting it; look at the site's disk", st.GuestHealth.DiskRefusal, len(recent), window)}
		m.logf("<3>SITE-COMPUTER-DISK-UNWRITABLE computer=%s site=%s errno=%s: still refusing writes after %d restarts in %s; the watcher has stopped for it: look at the site's disk", p.ComputerID, p.SiteID, st.GuestHealth.DiskRefusal, len(recent), window)
		return act
	}
	m.logf("<3>site watch: the persistent disk of %s on %s refuses writes (%s): asking to stop it for a restart", p.ComputerID, p.SiteID, st.GuestHealth.DiskRefusal)
	actx, cancel := context.WithTimeout(ctx, actTimeout)
	defer cancel()
	if err := m.StopUnwritable(actx, p.ComputerID, p.Epoch, st.BootEpoch, w.Held); err != nil {
		act.Act, act.Err = "stop failed", err
		m.logf("<3>site watch: the stop of %s on %s failed: %v", p.ComputerID, p.SiteID, err)
		return act
	}
	act.Act = "stopped unwritable"
	return act
}
