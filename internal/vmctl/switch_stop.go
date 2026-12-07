package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The operator's stop for a planned switch (station B5, W1 of
// docs/design/planned-home-switch-2026-12-06.md).
//
//	POST /internal/vmctl/switch/stop     {allow_busy}   hold home, stop every computer for a planned restart
//	POST /internal/vmctl/switch/release                 lift the hold ("home says so")
//	GET  /internal/vmctl/switch                         the hold, as it stands
//
// The same callers as the move routes: an operator on home's host with the
// host-internal credential, never a relayed request, only home's vmctl.

const (
	// switchStopTarget is the target the guest's planned-restart marker names.
	switchStopTarget = "switch"
	// switchStopCallTimeout bounds one status read of a computer's site.
	switchStopCallTimeout = 30 * time.Second
	// switchStopActTimeout bounds one computer's planned stop.
	switchStopActTimeout = 3 * time.Minute

	switchHoldReasonStop = "planned switch: every computer was stopped for a planned restart"
)

// Outcomes of the switch's stop for one computer.
const (
	SwitchStopStopped     = "stopped"      // it ran, the guest wrote its marker, the site proved it down
	SwitchStopAlreadyDown = "already down" // the site proved it down before the act; nothing was written
	SwitchStopBusy        = "busy"         // the guest refused its marker (it is working); it still runs
	SwitchStopUnknown     = "unknown"      // the site cannot say whether it runs; nothing was done
	SwitchStopFailed      = "failed"       // something failed; the detail says what, and whether it may still run
	SwitchStopRefused     = "refused"      // its placement is not a plain placed row (a move's mark, a move in flight)
	SwitchStopRemoved     = "removed"      // its placement is removed: nothing to stop, nothing read
)

// SwitchStopRequest is the operator's act.
type SwitchStopRequest struct {
	// AllowBusy takes a busy guest's marker over its running work, for every
	// computer. Without it only the computers the deploy interrupts while busy are
	// (Mover.BusyAllowed), exactly as a deploy refreshes them.
	AllowBusy bool `json:"allow_busy,omitempty"`
}

// SwitchStopEntry is what the act did for one computer.
type SwitchStopEntry struct {
	ComputerID string `json:"computer_id"`
	Site       string `json:"site,omitempty"`
	Epoch      int64  `json:"placement_epoch,omitempty"`
	Outcome    string `json:"outcome"`
	Detail     string `json:"detail,omitempty"`
}

// SwitchStopReport is every computer's entry, in computer-id order.
type SwitchStopReport struct {
	// Held: the hold is on disk and in force.
	Held bool `json:"held"`
	// Complete means: every computer is proven down by its site under a fence the
	// SITE enforces (its stop floor, at an epoch above every instruction issued
	// before the hold), no site shows any VM live, the hold is still there, and a
	// second reading of the placements after the stops found the same computers as
	// the first. It is read from that second reading, never from the stops.
	Complete bool              `json:"complete"`
	Entries  []SwitchStopEntry `json:"computers"`
	// Unnamed lists every VM a site or home's own process table shows live that no
	// computer's row accounts for ("site: vm id"); any makes the stop incomplete.
	Unnamed []string `json:"unnamed_live,omitempty"`
	// Note says why Complete is false when no computer's entry does.
	Note string `json:"note,omitempty"`
	// Error is the act's own error, when it ended in one.
	Error string `json:"error,omitempty"`
}

// switchStopRounds bounds how many times the stop starts over because a
// computer or a placement appeared or changed while it ran.
const switchStopRounds = 3

// placementShape is what must be the same in two readings of the placements: the
// epoch is not (the stop raises it).
type placementShape struct{ site, state, stuck string }

func placementShapes(rows []placement.Placement) map[string]placementShape {
	out := make(map[string]placementShape, len(rows))
	for _, r := range rows {
		out[r.ComputerID] = placementShape{site: r.SiteID, state: string(r.State), stuck: r.Stuck}
	}
	return out
}

func samePlacements(a, b map[string]placementShape) bool {
	if len(a) != len(b) {
		return false
	}
	for id, k := range a {
		if bk, ok := b[id]; !ok || bk != k {
			return false
		}
	}
	return true
}

// liveReader is an endpoint that can say every VM its host's process table shows.
type liveReader interface {
	Live(ctx context.Context, c MoveComputer, epoch int64) ([]string, error)
}

// floorReader is an endpoint whose floor is read locally rather than from Status.
type floorReader interface{ StopFloor(computerID string) int64 }

// StopAllForSwitch holds home, then stops every computer for a planned restart
// and leaves it down, behind a fence the sites themselves enforce.
//
// The hold is home's bookkeeping; it is enforced where instructions are issued.
// A start that a site can still perform, from an instruction signed before the
// hold (valid for its lifetime and skew), or from a call that timed out at home
// but still runs on the site, is stopped by the SITE's own rules:
//
//  1. under the computer's lock, the computer's placement epoch is raised
//     (placement.Store.Move bumps it): every instruction issued so far is at an
//     epoch below it;
//  2. if it runs, the site stops it for a planned restart at the new epoch (the
//     guest's marker first), which makes the site obey the new epoch
//     (HostController.op raises its high-water mark), so an instruction below it
//     is refused as stale (SiteController.handle: hc.behind);
//  3. the site then stops it WITH A FLOOR at the new epoch, always, even if it
//     read down: Stop takes the VM's gate exclusively, so a start that is still
//     inside the site (BootVM running after home's call gave up) finishes first
//     and is then stopped, and every later start at or below the floor is refused
//     (HostController.checkStartable);
//  4. the site's status is read: down, and its floor at or above the new epoch.
//
// The lifting of the floor is the release, which raises every epoch past it
// (ReleaseSwitch). Beyond the computers it names, the stop asks every site (and
// home) for every VM its process table shows, and any live VM that is not a
// service and that no row accounts for is listed and makes it incomplete. A
// removed placement is never "down": its VM, if live, is found there.
//
// Besides: only one stop runs at a time and a release is refused while it runs;
// the hold is written and its drain waited for first (SwitchHold.Set), and if the
// drain times out the hold stays, the stop returns that error having stopped
// nothing, and nothing is released; the placements are read again after the
// stops and the round starts over (at most switchStopRounds) if they changed.
func (m *Mover) StopAllForSwitch(ctx context.Context, req SwitchStopRequest) (SwitchStopReport, error) {
	rep, err := m.stopAllForSwitch(ctx, req)
	if err != nil {
		rep.Error = err.Error()
	}
	return rep, err
}

func (m *Mover) stopAllForSwitch(ctx context.Context, req SwitchStopRequest) (SwitchStopReport, error) {
	rep := SwitchStopReport{Entries: []SwitchStopEntry{}}
	if m == nil || m.Store == nil {
		return rep, errors.New("home has no mover: nothing can be stopped")
	}
	if m.Ready != nil {
		if err := m.Ready(); err != nil {
			return rep, fmt.Errorf("%w: %v", ErrHomeDegraded, err)
		}
	}
	endStop, err := m.Hold.BeginStop()
	if err != nil {
		return rep, err
	}
	defer endStop()
	if _, err := m.Hold.Set(ctx, switchHoldReasonStop, m.now()); err != nil {
		rep.Held = m.Hold.Check() != nil
		return rep, fmt.Errorf("home is held but its starts in flight were not seen to end, so nothing was stopped and nothing is released: %w", err)
	}
	rep.Held = true
	home, err := m.home(ctx)
	if err != nil {
		return rep, fmt.Errorf("home's site is not known (home is held; nothing was stopped): %w", err)
	}
	for round := 0; round < switchStopRounds; round++ {
		before, err := m.Store.List(ctx)
		if err != nil {
			return rep, fmt.Errorf("the placements cannot be read (home is held; nothing was stopped): %w", err)
		}
		sort.Slice(before, func(i, j int) bool { return before[i].ComputerID < before[j].ComputerID })
		entries := make([]SwitchStopEntry, 0, len(before))
		for _, row := range before {
			if row.State == placement.StateRemoved {
				entries = append(entries, SwitchStopEntry{ComputerID: row.ComputerID, Site: row.SiteID, Epoch: row.Epoch, Outcome: SwitchStopRemoved, Detail: "its placement is removed; its VM, if one runs, is looked for in the site's process table"})
				continue
			}
			e := m.stopOneForSwitch(ctx, row.ComputerID, home, req)
			m.logf("switch stop: %s on %s: %s %s", e.ComputerID, e.Site, e.Outcome, e.Detail)
			entries = append(entries, e)
		}
		after, err := m.Store.List(ctx)
		rep.Entries = entries
		if err != nil {
			return rep, fmt.Errorf("the placements cannot be read again after the stops (home is held): %w", err)
		}
		sort.Slice(after, func(i, j int) bool { return after[i].ComputerID < after[j].ComputerID })
		if !samePlacements(placementShapes(before), placementShapes(after)) {
			rep.Note = "a computer or a placement appeared or changed while the stop ran"
			continue
		}
		rep.Note, rep.Complete = "", true
		for _, e := range entries {
			if e.Outcome != SwitchStopStopped && e.Outcome != SwitchStopAlreadyDown && e.Outcome != SwitchStopRemoved {
				rep.Complete = false
			}
		}
		if rep.Complete {
			// The last thing: every computer read once more, and every site's process
			// table, under the hold.
			for i, row := range after {
				if row.State == placement.StateRemoved {
					continue
				}
				if v := m.verifyDownForSwitch(ctx, row, home); v != "" {
					entries[i].Outcome, entries[i].Detail = SwitchStopFailed, v
					rep.Complete = false
				}
			}
			if unnamed, note := m.liveScan(ctx, after, home); note != "" || len(unnamed) > 0 {
				rep.Unnamed, rep.Complete = unnamed, false
				if note != "" {
					rep.Note = note
				} else {
					rep.Note = "a VM is live that no computer's row accounts for"
				}
			}
		}
		if m.Hold.Check() == nil {
			rep.Held, rep.Complete = false, false
			rep.Note = "the hold was released while the stop ran"
		}
		return rep, nil
	}
	rep.Complete = false
	return rep, nil
}

// liveScan asks every site that has a row (and home) for the VM ids its process
// table shows. It returns the live VMs (services excluded: the catalog stops
// those) as "site: vm id", and a note when a site could not be asked. After the
// stops nothing should run, so every live computer VM is listed: those that a
// row names are also failed in its entry by verifyDownForSwitch.
func (m *Mover) liveScan(ctx context.Context, rows []placement.Placement, home string) (live []string, note string) {
	best := map[string]placement.Placement{} // the row with the highest epoch on each site
	for _, r := range rows {
		if cur, ok := best[r.SiteID]; !ok || r.Epoch > cur.Epoch {
			best[r.SiteID] = r
		}
	}
	if _, ok := best[home]; !ok && len(rows) > 0 {
		best[home] = rows[0] // home's own process table is read through any computer's identity
	}
	sites := make([]string, 0, len(best))
	for id := range best {
		sites = append(sites, id)
	}
	sort.Strings(sites)
	for _, siteID := range sites {
		row := best[siteID]
		ep, err := m.Endpoints(siteID)
		if err != nil {
			return live, fmt.Sprintf("no endpoint for %s: its VMs cannot be listed: %v", siteID, err)
		}
		lr, ok := ep.(liveReader)
		if !ok {
			return live, fmt.Sprintf("the site %s cannot list its VMs", siteID)
		}
		c, err := m.Computer(ctx, row.ComputerID)
		if err != nil {
			c = MoveComputer{ComputerID: row.ComputerID} // a removed computer: signed by id alone
		}
		sctx, cancel := context.WithTimeout(ctx, switchStopCallTimeout)
		ids, err := lr.Live(sctx, c, row.Epoch)
		cancel()
		if err != nil {
			return live, fmt.Sprintf("the VMs of %s cannot be listed: %v", siteID, err)
		}
		for _, id := range ids {
			if HasServiceVMPrefix(id) {
				continue
			}
			live = append(live, siteID+": "+id)
		}
	}
	return live, ""
}

// verifyDownForSwitch reads the computer's site again and says, as a refusal
// text, why it is not proven down behind the site's fence; "" when it is.
func (m *Mover) verifyDownForSwitch(ctx context.Context, row placement.Placement, home string) string {
	ep, err := m.Endpoints(row.SiteID)
	if err != nil {
		return fmt.Sprintf("no endpoint for %s on the second reading: %v", row.SiteID, err)
	}
	c, err := m.Computer(ctx, row.ComputerID)
	if err != nil {
		return fmt.Sprintf("the computer cannot be found on the second reading: %v", err)
	}
	sctx, cancel := context.WithTimeout(ctx, switchStopCallTimeout)
	defer cancel()
	st, err := ep.Status(sctx, c, row.Epoch)
	switch {
	case err != nil:
		return fmt.Sprintf("the site's status cannot be read on the second reading: %v", err)
	case st.Unknown:
		return "the site cannot say whether it runs on the second reading"
	case st.Running:
		return "it runs on the second reading, after the stop"
	}
	floor := st.StoppedAt
	if fr, ok := ep.(floorReader); ok {
		floor = fr.StopFloor(c.ComputerID)
	}
	if floor < row.Epoch {
		return fmt.Sprintf("the site's stop floor is %d, below the placement epoch %d: a start is not refused by the site", floor, row.Epoch)
	}
	return ""
}

func (m *Mover) stopOneForSwitch(ctx context.Context, computerID, home string, req SwitchStopRequest) SwitchStopEntry {
	e := SwitchStopEntry{ComputerID: computerID}
	fail := func(outcome, format string, args ...any) SwitchStopEntry {
		e.Outcome, e.Detail = outcome, fmt.Sprintf(format, args...)
		return e
	}
	// The hold is ours: this act is the one that may pass it. The row is read again
	// under the computer's lock; what the list said is not relied on.
	p, c, _, done, err := m.enterOpts(ctx, computerID, true)
	if err != nil {
		return fail(SwitchStopFailed, "not locked: %v (nothing was done to it)", err)
	}
	defer done()
	e.Site, e.Epoch = p.SiteID, p.Epoch
	if m.Hold.Check() == nil {
		return fail(SwitchStopFailed, "the hold was released: nothing was done to it")
	}
	if p.State != placement.StatePlaced || p.Stuck != "" {
		return fail(SwitchStopRefused, "its placement is %s (mark %q): a move's to finish or abandon, not the switch's", p.State, p.Stuck)
	}
	ep, err := m.Endpoints(p.SiteID)
	if err != nil {
		return fail(SwitchStopFailed, "no endpoint for %s: %v (it may still run)", p.SiteID, err)
	}
	stopper, ok := ep.(restartStopper)
	if !ok {
		return fail(SwitchStopFailed, "the site %s has no stop for a restart (it may still run)", p.SiteID)
	}
	// 1. Raise the placement epoch: every instruction issued so far is below it.
	np, err := m.Store.Move(ctx, p.ComputerID, p.Epoch, p.SiteID, placement.StatePlaced, "", "switch: raise the epoch past every instruction issued before the hold")
	if err != nil {
		return fail(SwitchStopFailed, "its placement epoch could not be raised: %v (nothing was stopped)", err)
	}
	e.Epoch = np.Epoch
	read := func() (EndpointStatus, error) {
		sctx, cancel := context.WithTimeout(ctx, switchStopCallTimeout)
		defer cancel()
		return ep.Status(sctx, c, np.Epoch)
	}
	st, err := read()
	if err != nil {
		return fail(SwitchStopUnknown, "the site's status cannot be read: %v (it may still run)", err)
	}
	if st.Unknown {
		return fail(SwitchStopUnknown, "the site %s cannot say whether the computer runs", p.SiteID)
	}
	outcome := SwitchStopAlreadyDown
	if st.Running {
		// 2. The planned stop at the new epoch, the guest's marker first.
		allow := req.AllowBusy || (m.BusyAllowed != nil && m.BusyAllowed(computerID))
		actx, cancel := context.WithTimeout(ctx, switchStopActTimeout)
		err := stopper.StopForRestart(actx, c, np.Epoch, st.BootEpoch, switchStopTarget, allow)
		cancel()
		switch {
		case errors.Is(err, ErrComputerBusy):
			return fail(SwitchStopBusy, "the guest is working and the deploy's policy does not interrupt it: %v (it still runs; run the stop again when it is idle, or allow busy)", err)
		case err != nil:
			return fail(SwitchStopFailed, "the planned stop on %s failed: %v (it may still run)", p.SiteID, err)
		}
		outcome = SwitchStopStopped
	}
	// 3. The stop with a floor at the new epoch, whatever the status said: it waits
	// for any start still inside the site, stops it, and refuses every later start at
	// or below the floor.
	stopper2, ok := ep.(interface {
		Stop(ctx context.Context, c MoveComputer, epoch int64) error
	})
	if !ok {
		return fail(SwitchStopFailed, "the site %s has no stop with a floor (it may still run)", p.SiteID)
	}
	fctx, fcancel := context.WithTimeout(ctx, switchStopActTimeout)
	err = stopper2.Stop(fctx, c, np.Epoch)
	fcancel()
	if err != nil {
		return fail(SwitchStopFailed, "the stop with a floor on %s failed: %v (it may still run)", p.SiteID, err)
	}
	// 4. The site's own reading: down, behind its floor.
	after, err := read()
	if err != nil || after.Unknown || after.Running {
		return fail(SwitchStopFailed, "the site did not prove the computer down after the stop (running %v, unknown %v, error %v)", after.Running, after.Unknown, err)
	}
	floor := after.StoppedAt
	if fr, ok := ep.(floorReader); ok {
		floor = fr.StopFloor(c.ComputerID)
	}
	if floor < np.Epoch {
		return fail(SwitchStopFailed, "the site's stop floor reads %d, below the epoch %d it was told", floor, np.Epoch)
	}
	// A stopped computer's guest address is of a boot that is over: forgotten
	// (idempotent).
	if err := m.Store.ReleaseSiteGuests(ctx, p.ComputerID); err != nil {
		return fail(SwitchStopFailed, "it is down but its guest address could not be released: %v", err)
	}
	e.Outcome = outcome
	if p.SiteID == home {
		e.Detail = "on home"
	}
	return e
}

// SwitchReleaseReport is what the release did.
type SwitchReleaseReport struct {
	Released bool     `json:"released"`
	Raised   int      `json:"epochs_raised"`
	Skipped  []string `json:"skipped,omitempty"`
}

// ReleaseSwitch lifts the hold, "home says so". The sites' stop floors were set at
// the epochs the stop raised; a start needs an epoch above them, so every placed
// computer's epoch is raised again first (under its lock), and only if every raise
// succeeds is the hold removed. A row a move marked, or one that is moving, is
// skipped and named: it has no floor of ours. It refuses while the stop runs.
func (m *Mover) ReleaseSwitch(ctx context.Context) (SwitchReleaseReport, error) {
	var rep SwitchReleaseReport
	if m == nil || m.Store == nil {
		return rep, errors.New("home has no mover")
	}
	endStop, err := m.Hold.BeginStop()
	if err != nil {
		return rep, err
	}
	defer endStop()
	rows, err := m.Store.List(ctx)
	if err != nil {
		return rep, fmt.Errorf("the placements cannot be read: the hold stays: %w", err)
	}
	for _, row := range rows {
		if row.State != placement.StatePlaced || row.Stuck != "" {
			if row.State != placement.StateRemoved {
				rep.Skipped = append(rep.Skipped, row.ComputerID)
			}
			continue
		}
		p, _, _, done, err := m.enterOpts(ctx, row.ComputerID, true)
		if err != nil {
			return rep, fmt.Errorf("%s is not locked: the hold stays: %w", row.ComputerID, err)
		}
		if p.State == placement.StatePlaced && p.Stuck == "" {
			_, err = m.Store.Move(ctx, p.ComputerID, p.Epoch, p.SiteID, placement.StatePlaced, "", "switch release: raise the epoch past the switch floor")
			if err == nil {
				rep.Raised++
			}
		}
		done()
		if err != nil {
			return rep, fmt.Errorf("the epoch of %s could not be raised: the hold stays: %w", row.ComputerID, err)
		}
	}
	was, err := m.Hold.release(true)
	rep.Released = was
	return rep, err
}

// ---- the routes ------------------------------------------------------------------

// SetSwitchHold gives the handler the hold its routes read and lift (the one the
// registry and the mover hold).
func (h *Handler) SetSwitchHold(hold *SwitchHold) { h.switchHold = hold }

// switchAllowed is moveAllowed: an internal operator, never relayed, only the
// home with its control database and the home role in its own site row.
func (h *Handler) switchAllowed(w http.ResponseWriter, r *http.Request) bool {
	return h.moveAllowed(w, r)
}

// switchHoldAllowed is the check of the two routes that need no mover: an
// internal operator, never relayed. A hold must be readable and liftable on a
// home whose mover did not start, or a hold nobody can lift would keep it down.
func (h *Handler) switchHoldAllowed(w http.ResponseWriter, r *http.Request) bool {
	if !isInternalCaller(r) || placement.Relayed(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return false
	}
	if h.switchHold == nil {
		// A site (or a vmctl that was given no hold) answers "not a home", never a
		// plausible "not held".
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "this vmctl has no switch hold: it is not a home"})
		return false
	}
	return true
}

type switchHoldBody struct {
	Held   bool      `json:"held"`
	Reason string    `json:"reason,omitempty"`
	Since  time.Time `json:"since,omitempty"`
	Error  string    `json:"error,omitempty"`
}

func holdBody(hold *SwitchHold) switchHoldBody {
	rec, err := hold.Get()
	switch {
	case err != nil:
		return switchHoldBody{Held: true, Error: err.Error()}
	case rec != nil:
		return switchHoldBody{Held: true, Reason: rec.Reason, Since: rec.Since}
	}
	return switchHoldBody{}
}

// HandleSwitchStop is POST /internal/vmctl/switch/stop. 200 with the report when
// every computer is down; 409 with the report when any is not (the act is run
// again); the hold is set either way.
func (h *Handler) HandleSwitchStop(w http.ResponseWriter, r *http.Request) {
	if !h.switchAllowed(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	var body SwitchStopRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "the body is {\"allow_busy\": bool} or empty"})
		return
	}
	rep, err := h.mover.StopAllForSwitch(r.Context(), body)
	if err != nil || !rep.Complete {
		writeVMCTLJSON(w, http.StatusConflict, rep) // one shape; Error says why when there is one
		return
	}
	writeVMCTLJSON(w, http.StatusOK, rep)
}

// HandleSwitchRelease is POST /internal/vmctl/switch/release: home says so. It
// removes the hold and reads the place back.
func (h *Handler) HandleSwitchRelease(w http.ResponseWriter, r *http.Request) {
	if !h.switchHoldAllowed(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	var rep SwitchReleaseReport
	var err error
	if h.mover != nil {
		// The epochs are raised past the sites' floors, then the hold is lifted.
		rep, err = h.mover.ReleaseSwitch(r.Context())
	} else {
		// No mover: no placed computer has a floor of ours to raise past.
		rep.Released, err = h.switchHold.Release()
	}
	if errors.Is(err, ErrStopInProgress) {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
		return
	}
	if err != nil {
		writeVMCTLJSON(w, http.StatusInternalServerError, vmctlErrorResponse{Error: err.Error()})
		return
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]any{"released": rep.Released, "epochs_raised": rep.Raised, "skipped": rep.Skipped, "held": holdBody(h.switchHold).Held})
}

// HandleSwitchHold is GET /internal/vmctl/switch.
func (h *Handler) HandleSwitchHold(w http.ResponseWriter, r *http.Request) {
	if !h.switchHoldAllowed(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	writeVMCTLJSON(w, http.StatusOK, holdBody(h.switchHold))
}
