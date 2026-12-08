package vmctl

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Home's service supervisor (build plan I0.7 rules 3 to 5 and 10, I0.14, S5a2; S7a).
//
// One Tick runs the placer first (it only writes rows: it tombstones what left the
// catalog and sends nothing), lists EVERY service row once (tombstones included,
// each with the operator's stop, read together with its epoch), and then runs two
// passes:
//
//   - the DOWN pass, first: every row that is wanted down (removed, or operator
//     stopped) is kept down whatever the catalog says and whatever the reading is
//     (stopDown): the site's status is read; a service shown not live with a floor at
//     or above the row's epoch is proven down and costs no further call until the
//     proof is re-verified (10 minutes); anything else, or a status that cannot be
//     read, gets one service_stop at the row's epoch, backed off after a failure. The
//     site decides: a stop is total there. A tombstone is never deleted (the row
//     carries the epoch counter);
//   - the UP pass: for every PLACED row that is not stopped and that an
//     authoritative catalog names at the row's site, read service_status at the
//     row's site and act only on what it can prove:
//
//   - an error from the site, an unreachable or silent site, or `Unknown` is
//     "unknown": it never counts as "not running", it breaks the run of looks,
//     and after one failed call a site is silent for the rest of the pass so
//     one hung site cannot stall the others; status has a deadline of its own;
//   - a floor at or above the row's epoch is "down by instruction": left alone;
//   - `CeilingImage` that is not the catalog's image is a WAIT: nothing is
//     sent, nothing is counted, one SERVICE-IMAGE-WAIT line per change of the
//     pair. A start answered image_not_current, release_missing or `starting`
//     is the same wait, and the supervisor then remembers it: no further
//     service_restart is sent while the site's status is unchanged, and the
//     start half is only probed again on a status change or after
//     serviceWaitRetry (a release that lands changes nothing in status);
//   - a service with no record is started once at boot 1; a refusal of that
//     start that is not a wait is counted against the same bound as a restart;
//   - a running service is healthy only if its image and launch digest are the
//     catalog's AND it was booted at the row's placement epoch;
//   - a copy the site has not yet brought to the row's epoch (its obeyed epoch is
//     BELOW the row's: the operator's start raised it, or a re-add did) is
//     replaced at once, without waiting for a second look and WITHOUT a charge
//     against the crash bound: it is not a crash. Everything at the row's own
//     epoch is charged as before;
//   - an untracked process beside a record that is not running is unknown: nothing
//     is sent for one with no record (only a stop reaps it, and a stop floors the
//     epoch); beside a stopped record the restart's stop half reaps it with no floor,
//     uncharged, and the ordinary start follows;
//   - a record not running is restarted on the SECOND consecutive look:
//     service_restart of the boot the site names (no floor), the restart is
//     RECORDED in service_state (so a home death in the start cannot lose the
//     count), then service_start{Restart, ReplacesBootEpoch} at the next boot
//     epoch. Never service_stop in the up pass;
//   - at most ServiceMaxRestarts per ServiceRestartWindow, in the store, so the
//     hold survives a restart of vmctl and lifts by itself.
//
// Memory (looks, waits, a proof of down, a backoff, the log line last written)
// can only delay a call or repeat a log line; whether a row is wanted down
// depends on nothing but the row. Immediately before every mutating call of the
// up pass the row is read again by key (stillWanted). A service placed on the home site is not supervised until S5b.

// The actions a Tick reports for one service.
const (
	SupHealthy         = "healthy"
	SupUnknown         = "unknown"           // the site could not say: nothing counted, nothing sent
	SupWaitImage       = "wait_image"        // CeilingImage or a refusal says the site is not on the catalog's image yet
	SupDownByStop      = "down_by_stop"      // the site holds a floor at or above the row's epoch
	SupStopSent        = "stop_sent"         // the down pass: service_stop at the row's epoch was accepted
	SupStopFailed      = "stop_failed"       // the down pass: the stop was refused or failed; sent again after a backoff
	SupProvenDown      = "proven_down"       // the down pass: the site's status shows it down with a floor at or above the row's epoch (or a stop of ours succeeded): nothing is sent
	SupBackoff         = "backoff"           // the down pass: not due yet after a failure (memory only delays)
	SupReaped          = "reaped"            // the up pass: an untracked process beside a stopped record was stopped with no floor, uncharged; the ordinary start follows
	SupCannotProve     = "cannot_prove_down" // the down pass: the row's site is not in the endpoint table; the tombstone is kept
	SupSuperseded      = "row_changed"       // the up pass: the row was stopped, removed or re-epoched between the list and the call: nothing is sent
	SupStarted         = "started"           // first boot
	SupFirstLook       = "first_look"        // not running, one look: nothing yet
	SupRestarted       = "restarted"         // service_restart then service_start{Restart}
	SupHeld            = "held"              // the crash-loop bound
	SupWaitBoot        = "wait_boot"         // a boot is in flight at the site (`starting`)
	SupWaitSecret      = "wait_secret"       // the site's ceiling names a secret it does not hold (secret_missing): nothing counted, one probe per serviceWaitRetry
	SupFailed          = "failed"            // a typed refusal or a transport failure on a mutating call
	SupNotInCatalog    = "not_in_catalog"    // a placed row the reading does not name: not supervised
	SupHomePlaced      = "home_placed"       // placed on the home site: refused until S5b
	SupSiteMismatch    = "site_mismatch"     // the catalog names another site than the row's
	SupStoreUnreadable = "store_unreadable"  // the restart state could not be read
)

const (
	// serviceWaitRetry is how long a start that was refused as a wait is left
	// alone when the site's status has not changed.
	serviceWaitRetry = 5 * time.Minute
)

// SupervisedService is what one Tick did for one service.
type SupervisedService struct {
	Name   string
	Action string
	Err    error
}

// ServiceSupervisor acts on a tick. Zero fields other than Store and Endpoints
// are usable.
type ServiceSupervisor struct {
	Store     ServiceStore
	Endpoints func(siteID string) (ServiceEndpoint, error)
	// Placer, when set, runs at the start of every tick with Reading.
	Placer *ServicePlacer
	// HomeID is home's own site id: a row placed there is refused (S5b lifts it).
	HomeID string
	// Reading is the catalog as read at start (no hot reload). A reading that is
	// not authoritative has no entries, so nothing is supervised.
	Reading ServiceCatalogReading
	// Now is the clock; nil is time.Now.
	Now  func() time.Time
	Logf func(format string, args ...any)

	mu     sync.Mutex // serializes Tick: one tick at a time
	states map[string]*supState
	// lastDowns is only the last count logged, so a change is seen.
	lastDowns, lastUnproven int
	wakeOnce                sync.Once
	wake                    chan struct{} // capacity one; see Wake
}

// supState is what the supervisor remembers of one service, valid only for the
// (site, epoch) it was made at: a change of either resets it.
type supState struct {
	site  string
	epoch int64
	looks int
	log   string
	wait  *supWait
	// refused counts the typed, non-wait refusals of anything the supervisor sent
	// to bring this (site, epoch) up (a start or the stop half of a restart). It is
	// the one accounting rule of every path that sends a start: after
	// serviceStartRefusalBound of them nothing more is sent for this epoch, whatever
	// the relation of the site's obeyed epoch to the row's, except one probe per
	// ServiceRestartWindow after the last refusal (the backoff). The epoch is the
	// budget: a new epoch (an operator's start, a re-add) starts a new count, and a
	// restart of vmctl does too. It can only delay a start.
	refused     int
	refusedCode string
	// The down pass (S7a): when the site was last PROVEN to hold the service down
	// at this (site, epoch) (a status that shows it, or a stop that succeeded), and
	// the backoff after a failure to prove or stop. Both can only delay a call; a
	// proof is re-verified every serviceDownReverify.
	provenAt  time.Time
	downFails int
	downRetry time.Time
	refusedAt time.Time // the last refusal: after the bound, one probe per ServiceRestartWindow
}

// serviceDownReverify is how long a proof that a service is down is trusted
// before the site is asked again (a site that lost its floor, or a process that
// reappeared, is stopped by the first look after it). serviceDownBackoffMax caps
// the backoff after a failed stop or an unreadable status.
var (
	serviceDownReverify   = 10 * time.Minute
	serviceDownBackoffMax = 5 * time.Minute
)

// serviceStartRefusalBound is how many typed refusals one (site, epoch) is sent.
const serviceStartRefusalBound = sc.ServiceMaxRestarts

// refusalHeld reports, and logs once, that this (site, epoch) has been refused
// the bound; the report is a hold that names the site's last code.
func (s *ServiceSupervisor) refusalHeld(ctx context.Context, state *supState, name string, row placement.Placement) (string, error, bool) {
	if state.refused < serviceStartRefusalBound || !s.now().Before(state.refusedAt.Add(sc.ServiceRestartWindow)) {
		return "", nil, false // under the bound, or the window since the last refusal has passed: one probe
	}
	_, _ = s.held(ctx, name, row.SiteID) // when the store's own bound is engaged too, its held_at and held_reason are written as before
	err := fmt.Errorf("%d sends refused (last: %s): nothing more is sent at epoch %d until the epoch changes (an operator start or a re-add), vmctl restarts, or one probe after %s", state.refused, state.refusedCode, row.Epoch, sc.ServiceRestartWindow)
	state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: SERVICE-REFUSED-HELD %s at %s: %v", name, row.SiteID, err))
	return SupHeld, err, true
}

// supWait is a start that was refused as a wait.
type supWait struct {
	snap    waitSnap
	snapped bool
	inBoot  bool // the wait is for a boot in flight
	secret  bool // the wait is for a secret file the site lacks (secret_missing)
	at      time.Time
	resume  *sc.ServiceStartSpec // the start half of a restart that already ran its stop half; nil for a first start or a refused restart
}

// waitSnap is the part of a status that a wait is conditional on.
type waitSnap struct {
	ceiling, phase string
	boot           int64
	running        bool
}

func snapOf(st ServiceStatus) waitSnap {
	return waitSnap{ceiling: st.CeilingImage, phase: st.Phase, boot: st.BootEpoch, running: st.Running}
}

func (s *ServiceSupervisor) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

func (s *ServiceSupervisor) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// stateFor returns the remembered state for name at (site, epoch), fresh if
// either changed.
func (s *ServiceSupervisor) stateFor(name, site string, epoch int64) *supState {
	st := s.states[name]
	if st == nil || st.site != site || st.epoch != epoch {
		st = &supState{site: site, epoch: epoch}
		s.states[name] = st
	}
	return st
}

// logOnce logs line when it is not the last state logged for the service.
func (st *supState) logOnce(s *ServiceSupervisor, line string) {
	if st.log == line {
		return
	}
	st.log = line
	s.logf("%s", line)
}

// pass is the state of one Tick: the sites found silent.
type pass struct {
	silent *SiteSilence
}

// Wanted is what a row is wanted to be.
const (
	wantLeave = "leave"
	wantDown  = "down"
	wantUp    = "up"
)

// want is the one total function of what a service row is wanted to be (S7a):
// leave if it is on home; else down if it is removed or operator-stopped (a stop
// beats the catalog); else up if an authoritative catalog names it at the row's
// site; else leave. It reads nothing but the row and the catalog.
func (s *ServiceSupervisor) want(row placement.ServiceRow, entries map[string]sc.CatalogEntry, name string) string {
	return serviceWant(s.HomeID, row, entries, name)
}

// serviceWant is want without a supervisor: the routes' list uses the same function.
func serviceWant(homeID string, row placement.ServiceRow, entries map[string]sc.CatalogEntry, name string) string {
	if homeID != "" && row.SiteID == homeID {
		return wantLeave
	}
	if row.State == placement.StateRemoved || row.OperatorStopped {
		return wantDown
	}
	if e, ok := entries[name]; ok && e.Site == row.SiteID {
		return wantUp
	}
	return wantLeave
}

func (s *ServiceSupervisor) wakeCh() chan struct{} {
	s.wakeOnce.Do(func() { s.wake = make(chan struct{}, 1) })
	return s.wake
}

// Wake asks the loop for a tick now (the operator routes call it after a
// change). It never blocks and never queues more than one: correctness never
// depends on it, a tick comes every interval anyway.
func (s *ServiceSupervisor) Wake() {
	select {
	case s.wakeCh() <- struct{}{}:
	default:
	}
}

// Tick is one pass: the placer, one list, the DOWN pass, then the UP pass. It
// never returns an error: each service's outcome is in the report and the log,
// and one failing service or site does not stop the others.
func (s *ServiceSupervisor) Tick(ctx context.Context) []SupervisedService {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.states == nil {
		s.states = map[string]*supState{}
	}
	p := &pass{silent: NewSiteSilence()}
	if s.Placer != nil {
		s.Placer.Apply(ctx, s.Reading)
	}
	rows, err := s.Store.ListServiceRows(ctx, true)
	if err != nil {
		s.logf("vmctl: service supervisor: the store could not list services: %v", err)
		return nil
	}
	entries := map[string]sc.CatalogEntry{}
	if s.Reading.Authoritative() {
		for _, e := range s.Reading.Entries {
			entries[e.Name] = e
		}
	}
	listed := map[string]bool{}
	var out []SupervisedService
	type item struct {
		name string
		row  placement.ServiceRow
		want string
	}
	var items []item
	for _, row := range rows {
		name, err := sc.ServiceName(row.ComputerID)
		if err != nil {
			continue
		}
		listed[name] = true
		items = append(items, item{name, row, s.want(row, entries, name)})
	}
	// The down pass: every row wanted down (see stopDown), before the up pass reads
	// any status for a service that is wanted up.
	downs, unproven := 0, 0
	for _, it := range items {
		if it.want != wantDown {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		downs++
		r := SupervisedService{Name: it.name}
		r.Action, r.Err = s.stopDown(ctx, p, s.stateFor(it.name, it.row.SiteID, it.row.Epoch), it.name, it.row.Placement)
		if r.Action != SupProvenDown && r.Action != SupStopSent {
			unproven++
		}
		out = append(out, r)
	}
	if downs != s.lastDowns || unproven != s.lastUnproven {
		s.lastDowns, s.lastUnproven = downs, unproven
		s.logf("vmctl: service supervisor: %d service(s) are wanted down (removed or operator-stopped); %d of them cannot be proven down now (site unreachable, gone from the endpoint table, or not yet stopped)", downs, unproven)
	}
	// The up pass.
	for _, it := range items {
		if it.want == wantDown {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		row, name := it.row.Placement, it.name
		st := s.stateFor(name, row.SiteID, row.Epoch)
		r := SupervisedService{Name: name}
		entry, ok := entries[name]
		switch {
		case s.HomeID != "" && row.SiteID == s.HomeID:
			r.Action = SupHomePlaced
			st.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s is placed on the home site %s: not supervised until S5b", name, row.SiteID))
		case !ok:
			r.Action = SupNotInCatalog
			st.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s is placed but the catalog does not name it: not supervised", name))
		case entry.Site != row.SiteID:
			r.Action = SupSiteMismatch
			st.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s is placed at %s but the catalog names %s: not supervised (the catalog does not move a service)", name, row.SiteID, entry.Site))
		default:
			r.Action, r.Err = s.supervise(ctx, p, st, name, row, entry)
		}
		out = append(out, r)
	}
	for name := range s.states { // a vanished row keeps no looks
		if !listed[name] {
			delete(s.states, name)
		}
	}
	return out
}

// stopDown keeps one service that is wanted down down (S7a). Its rule (a status
// that cannot be read never suppresses the stop):
//
//   - a proof younger than serviceDownReverify: nothing is called;
//   - otherwise read the site's status (bounded, shared silence): a service shown
//     NOT LIVE (live down, not starting) with a floor at or above the row's epoch is
//     PROVEN down, nothing is sent and the proof is remembered for
//     serviceDownReverify (status is the memory; this only delays a re-read);
//   - anything else (live, untracked, unknown, starting, no floor, or a status that
//     cannot be read or is malformed) gets one service_stop at the row's epoch; a success is the
//     site's own proof; a failure backs off (30 s doubling to 5 minutes), so a
//     site that stays down costs a bounded number of calls, not one per tick.
//
// The tombstone is not deleted on proof: the row carries the epoch counter, and a
// re-add after a delete would start at epoch 1 under a site floor that is higher.
func (s *ServiceSupervisor) stopDown(ctx context.Context, p *pass, state *supState, name string, row placement.Placement) (string, error) {
	now := s.now()
	if !state.provenAt.IsZero() && now.Before(state.provenAt.Add(serviceDownReverify)) {
		return SupProvenDown, nil
	}
	if now.Before(state.downRetry) {
		return SupBackoff, nil
	}
	fail := func(err error) (string, error) {
		state.downFails++
		d := DefaultServiceSupervisorInterval << uint(min(state.downFails-1, 8))
		if d > serviceDownBackoffMax {
			d = serviceDownBackoffMax
		}
		state.downRetry = now.Add(d)
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s cannot be proven down at %s (epoch %d): %v; tried again in %s", name, row.SiteID, row.Epoch, err, d))
		return SupStopFailed, err
	}
	// A site that is not in the endpoint table cannot be asked at all: the row is
	// kept, one notice, and it is counted as cannot-be-proven-down (a local lookup,
	// retried every tick at no cost, so a re-enrolled site is picked up).
	var ep ServiceEndpoint
	if p.silent.Silent(row.SiteID) {
		return fail(fmt.Errorf("site %s did not answer earlier in this pass", row.SiteID))
	}
	ep, err := s.Endpoints(row.SiteID)
	if err != nil {
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s cannot be proven down: its site %s is not in the endpoint table (%v); the tombstone is kept", name, row.SiteID, err))
		return SupCannotProve, err
	}
	sctx, cancel := context.WithTimeout(ctx, serviceStatusTimeout)
	st, serr := ep.Status(sctx, row.ComputerID, row.Epoch)
	cancel()
	if serr == nil && !st.Unknown && ServiceLive(st) == sc.LiveDown && st.Phase != sc.PhaseStarting && st.StoppedAt >= row.Epoch {
		state.provenAt, state.downFails, state.downRetry = now, 0, time.Time{}
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s is down at %s (epoch %d, floor %d): proven by the site's status", name, row.SiteID, row.Epoch, st.StoppedAt))
		return SupProvenDown, nil
	}
	// Whatever the status said or failed to say (an error, a malformed answer, live,
	// untracked, unknown, starting, no floor), the stop is sent: it is total and
	// idempotent at the site, and a status that cannot be read must never suppress it.
	if serr != nil {
		p.transport(row.SiteID, serr) // later rows of a silent site are skipped this pass; this row still tries its stop
	}
	cctx, cancel := context.WithTimeout(ctx, serviceStopTimeout)
	err = ep.Stop(cctx, row.ComputerID, row.Epoch)
	cancel()
	p.transport(row.SiteID, err)
	if err != nil {
		return fail(err)
	}
	state.provenAt, state.downFails, state.downRetry = now, 0, time.Time{}
	state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s is down at %s (epoch %d, stop accepted)", name, row.SiteID, row.Epoch))
	return SupStopSent, nil
}

// stillWanted is the one keyed read made immediately before ANY mutating call of
// the up pass: a row that was operator-stopped, removed or re-epoched since the
// tick's list is not touched (the next tick's down pass or up pass decides). An
// unreadable store sends nothing. What remains is a call already in flight: a start
// at the old epoch that reaches the site after the stop is refused below its floor
// (a stop at E floors E), one that reaches it before is killed by the stop.
func (s *ServiceSupervisor) stillWanted(ctx context.Context, state *supState, name string, row placement.Placement) (string, error, bool) {
	cur, found, err := s.Store.GetServiceRow(ctx, name)
	if err != nil {
		return SupStoreUnreadable, err, false
	}
	if !found || cur.State != placement.StatePlaced || cur.OperatorStopped || cur.Epoch != row.Epoch || cur.SiteID != row.SiteID {
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s changed between the list and the call (stopped, removed or re-epoched): nothing is sent", name))
		return SupSuperseded, nil, false
	}
	return "", nil, true
}

// reapUntracked reaps an untracked process beside a STOPPED record (what a
// controller crash leaves): one service_restart of the record's boot, whose stop
// half leaves NO floor, uncharged. A start or a restart of a running record is
// refused as not proven down while the orphan lives, and a service_stop would floor
// the row's epoch; the restart's stop half does neither. The ordinary start then
// brings the service up at the row's epoch on a later tick (at once when the site
// is behind the row, after two looks otherwise, as for any record that is not
// running): no operator act. A floor is set only by an operator stop or a tombstone.
func (s *ServiceSupervisor) reapUntracked(ctx context.Context, p *pass, ep ServiceEndpoint, state *supState, name string, row placement.Placement, st ServiceStatus) (string, error) {
	if act, err, held := s.refusalHeld(ctx, state, name, row); held {
		return act, err
	}
	if act, err, ok := s.stillWanted(ctx, state, name, row); !ok {
		return act, err
	}
	if st.BootEpoch < 1 {
		return s.unknown(state, name, row, errors.New("the site's status names no boot epoch"))
	}
	if err := s.restartCall(ctx, ep, row.ComputerID, row.Epoch, st.BootEpoch); err != nil {
		p.transport(row.SiteID, err)
		return s.failed(state, name, row, "reap an untracked process", err)
	}
	state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s: an untracked process beside a stopped record was reaped at %s (no floor, epoch %d): the start follows", name, row.SiteID, row.Epoch))
	return SupReaped, nil
}

// endpoint reaches the row's site, or says it is silent for this pass.
func (s *ServiceSupervisor) endpoint(p *pass, site string) (ServiceEndpoint, error) {
	if p.silent.Silent(site) {
		return nil, fmt.Errorf("site %s was silent earlier in this pass", site)
	}
	ep, err := s.Endpoints(site)
	if err != nil {
		p.silent.Mark(site)
		return nil, err
	}
	return ep, nil
}

// transport marks a site silent after a call that failed without a typed answer.
func (p *pass) transport(site string, err error) { p.silent.MarkIfTransport(site, err) }

func (s *ServiceSupervisor) supervise(ctx context.Context, p *pass, state *supState, name string, row placement.Placement, entry sc.CatalogEntry) (string, error) {
	ep, err := s.endpoint(p, row.SiteID)
	if err != nil {
		return s.unknown(state, name, row, err)
	}
	sctx, cancel := context.WithTimeout(ctx, serviceStatusTimeout)
	st, err := ep.Status(sctx, row.ComputerID, row.Epoch)
	cancel()
	if err != nil {
		p.transport(row.SiteID, err)
		return s.unknown(state, name, row, err)
	}
	live := ServiceLive(st)
	if st.Unknown || live == sc.LiveUnknown {
		return s.unknown(state, name, row, errors.New("the site cannot read its process table"))
	}
	if st.ObeyedEpoch == 0 && st.Phase != sc.PhaseNone && st.Phase != "" {
		// A record with nothing obeyed cannot exist (a boot raises the obeyed epoch): the
		// site contradicts itself, so nothing is acted on.
		return s.unknown(state, name, row, errors.New("the site names a record but has obeyed no epoch"))
	}
	switch st.Phase {
	case sc.PhaseNone, "", sc.PhaseStopped, sc.PhaseRunning, sc.PhaseStarting:
	default: // a phase this build does not know is unknown, never a state to act on
		return s.unknown(state, name, row, fmt.Errorf("the site named a phase %q this build does not know", st.Phase))
	}
	// Down by instruction: an operator stop or a removal's floor is final.
	if st.StoppedAt >= row.Epoch {
		state.looks, state.wait = 0, nil
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s is down by instruction at %s (floor %d, epoch %d): left alone", name, row.SiteID, st.StoppedAt, row.Epoch))
		return SupDownByStop, nil
	}
	// The site's own ceiling must name the catalog's image before anything is sent.
	if st.CeilingImage != entry.Image {
		return s.waitImage(state, name, row.SiteID, st.CeilingImage, entry.Image, ""), nil
	}
	// A record in phase `starting` is starting whatever Running says: the real
	// controller's liveness is true as soon as the VM process exists, before the
	// record is `running`, and I0.5 gives it no RunningImage.
	if st.Phase == sc.PhaseStarting {
		st.Running = false
	}
	launch := entry.Launch()
	if st.Running && st.StartedAtMove == row.Epoch && st.RunningImage == entry.Image && st.LaunchDigest == launch.Digest() {
		state.looks, state.wait, state.log, state.refused = 0, nil, "", 0
		return SupHealthy, nil
	}
	// A start that was refused as a wait: no mutating call while the status is
	// unchanged, and then only the start half that is still owed.
	if w := state.wait; w != nil {
		if w.snap == snapOf(st) && s.now().Sub(w.at) < serviceWaitRetry {
			if w.inBoot {
				return SupWaitBoot, nil
			}
			if w.secret {
				return SupWaitSecret, nil
			}
			return SupWaitImage, nil
		}
		state.wait = nil
		if w.resume != nil && !st.Running {
			return s.startOwed(ctx, p, ep, state, name, row, entry, st, *w.resume)
		}
	}
	// An untracked process beside a record that is not running: the site cannot say
	// it is down, and a start is refused as not proven down. Beside a STOPPED record
	// the restart's stop half reaps it with no floor (reapUntracked). With no record at
	// all no stop without a floor exists: nothing is sent, and it is reported unknown
	// (it needs an operator stop and start).
	notRunningPhase := st.Phase == sc.PhaseStopped || st.Phase == sc.PhaseNone || st.Phase == ""
	if live == sc.LiveUntracked && notRunningPhase {
		state.looks = 0
		if st.Phase == sc.PhaseStopped {
			return s.reapUntracked(ctx, p, ep, state, name, row, st)
		}
		return s.unknown(state, name, row, errors.New("an untracked process runs with no record: only a stop reaps it and a stop floors the epoch, so nothing is sent (an operator stop and start)"))
	}
	// behind: the site has obeyed nothing at the row's epoch yet, so the row was
	// raised by an operator's start or a re-add. Bringing the site up to it is not a
	// crash: no look is waited for and nothing is charged.
	// A site that has obeyed nothing at all (0) is a service never started, not one
	// behind: a refused first start is charged, so it stays bounded.
	behind := st.ObeyedEpoch > 0 && st.ObeyedEpoch < row.Epoch
	if st.Running {
		// An image, launch or epoch change on a running service: the same two moves.
		state.looks = 0
		return s.restart(ctx, p, ep, state, name, row, entry, st, !behind)
	}
	if st.Phase == sc.PhaseNone || st.Phase == "" {
		state.looks = 0
		if st.BootEpoch >= 1 {
			// No record, yet a boot epoch: the site contradicts itself. Not acted on.
			return s.unknown(state, name, row, fmt.Errorf("the site names boot epoch %d for a service with no record", st.BootEpoch))
		}
		return s.firstStart(ctx, p, ep, state, name, row, entry, st, behind)
	}
	if behind && st.BootEpoch >= 1 {
		state.looks = 0
		if live == sc.LiveUp || live == sc.LiveUntracked { // a copy that runs at an older epoch (or is starting)
			return s.restart(ctx, p, ep, state, name, row, entry, st, false)
		}
		return s.startAtNewEpoch(ctx, p, ep, state, name, row, entry, st)
	}
	// A record that is not running: two consecutive looks, then a restart.
	state.looks++
	if state.looks < 2 {
		return SupFirstLook, nil
	}
	return s.restart(ctx, p, ep, state, name, row, entry, st, true)
}

// startAtNewEpoch brings a record that is not running (its process proven down) to
// the row's higher epoch with one start that is not a restart: held is read first,
// nothing is charged.
func (s *ServiceSupervisor) startAtNewEpoch(ctx context.Context, p *pass, ep ServiceEndpoint, state *supState, name string, row placement.Placement, entry sc.CatalogEntry, st ServiceStatus) (string, error) {
	if act, err, held := s.refusalHeld(ctx, state, name, row); held {
		return act, err
	}
	if act, err, ok := s.stillWanted(ctx, state, name, row); !ok {
		return act, err
	}
	if h, err := s.held(ctx, name, row.SiteID); err != nil {
		return SupStoreUnreadable, err
	} else if h {
		return SupHeld, nil
	}
	spec := sc.ServiceStartSpec{Launch: entry.Launch(), BootEpoch: st.BootEpoch + 1}
	err := s.start(ctx, ep, row.Epoch, spec)
	switch code := sc.CodeOf(err); {
	case err == nil:
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s started at %s (epoch %d, boot %d)", name, row.SiteID, row.Epoch, spec.BootEpoch))
		return SupRestarted, nil
	case isWaitCode(code):
		return s.waited(state, name, row, entry, st, &spec, err)
	default:
		p.transport(row.SiteID, err)
		return s.failed(state, name, row, "start at the new epoch", err) // not charged: it is not a crash
	}
}

// unknown: the site could not say. Never one of the two looks, and it breaks
// the run: two looks must be two answers in a row.
func (s *ServiceSupervisor) unknown(state *supState, name string, row placement.Placement, err error) (string, error) {
	state.looks = 0
	state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s at %s is unknown: %v", name, row.SiteID, err))
	return SupUnknown, err
}

func (s *ServiceSupervisor) waitImage(state *supState, name, site, siteImage, homeImage, code string) string {
	state.looks = 0
	line := fmt.Sprintf("vmctl: service supervisor: SERVICE-IMAGE-WAIT site=%s site_image=%s home_image=%s", site, siteImage, homeImage)
	if code != "" {
		line += " refused=" + code
	}
	state.logOnce(s, line)
	return SupWaitImage
}

func isWaitCode(code string) bool {
	return code == sc.CodeImageNotCurrent || code == sc.CodeReleaseMissing || code == sc.CodeStarting || code == sc.CodeSecretMissing
}

// waited turns a wait-class answer into the remembered wait.
func (s *ServiceSupervisor) waited(state *supState, name string, row placement.Placement, entry sc.CatalogEntry, st ServiceStatus, resume *sc.ServiceStartSpec, err error) (string, error) {
	state.looks = 0
	// The snapshot is the status read BEFORE the refused call, so a change the
	// call itself caused (or one that came after) is seen at the next look.
	state.wait = &supWait{snap: snapOf(st), snapped: true, at: s.now(), resume: resume, inBoot: sc.CodeOf(err) == sc.CodeStarting, secret: sc.CodeOf(err) == sc.CodeSecretMissing}
	if sc.CodeOf(err) == sc.CodeSecretMissing {
		// The refusal's detail names the secret (never a content); it is a wait, not a crash.
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: SERVICE-SECRET-WAIT %s at %s: %v", name, row.SiteID, err))
		return SupWaitSecret, nil
	}
	if sc.CodeOf(err) == sc.CodeStarting {
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s at %s has a boot in flight: waiting", name, row.SiteID))
		return SupWaitBoot, nil
	}
	return s.waitImage(state, name, row.SiteID, st.CeilingImage, entry.Image, sc.CodeOf(err)), nil
}

func (s *ServiceSupervisor) failed(state *supState, name string, row placement.Placement, what string, err error) (string, error) {
	if code := sc.CodeOf(err); code != "" { // a typed refusal, not a failure to answer
		state.refused++
		state.refusedCode, state.refusedAt = code, s.now()
	}
	state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s: %s at %s failed: %v", name, what, row.SiteID, err))
	return SupFailed, err
}

// countFailure records a failed mutating call against the crash-loop bound, so
// a refusal that nothing can change is not retried without end.
func (s *ServiceSupervisor) countFailure(ctx context.Context, name string) {
	if _, err := s.Store.RecordServiceRestart(ctx, name, s.now(), sc.ServiceRestartWindow, sc.ServiceMaxRestarts); err != nil {
		s.logf("vmctl: service supervisor: %s: the failed attempt was not recorded: %v", name, err)
	}
}

// held reads the bound; when it is engaged it asks the store to write held_at
// and held_reason (a refused request appends nothing) and logs SERVICE-HELD.
func (s *ServiceSupervisor) held(ctx context.Context, name, site string) (bool, error) {
	state, err := s.Store.ServiceState(ctx, name)
	if err != nil {
		return false, err
	}
	if !sc.HeldNow(state.Restarts, s.now(), sc.ServiceRestartWindow, sc.ServiceMaxRestarts) {
		return false, nil
	}
	if _, err := s.Store.RecordServiceRestart(ctx, name, s.now(), sc.ServiceRestartWindow, sc.ServiceMaxRestarts); err != nil {
		s.logf("vmctl: service supervisor: %s: the hold was not written: %v", name, err)
	}
	s.logf("vmctl: service supervisor: SERVICE-HELD %s at %s: %d restarts inside %s; left as it is", name, site, sc.ServiceMaxRestarts, sc.ServiceRestartWindow)
	return true, nil
}

func (s *ServiceSupervisor) firstStart(ctx context.Context, p *pass, ep ServiceEndpoint, state *supState, name string, row placement.Placement, entry sc.CatalogEntry, st ServiceStatus, behind bool) (string, error) {
	if act, err, held := s.refusalHeld(ctx, state, name, row); held {
		return act, err
	}
	if act, err, ok := s.stillWanted(ctx, state, name, row); !ok {
		return act, err
	}
	spec := sc.ServiceStartSpec{Launch: entry.Launch(), BootEpoch: 1}
	if h, err := s.held(ctx, name, row.SiteID); err != nil {
		return SupStoreUnreadable, err
	} else if h {
		return SupHeld, nil
	}
	err := s.start(ctx, ep, row.Epoch, spec)
	switch code := sc.CodeOf(err); {
	case err == nil:
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s started at %s (epoch %d, boot 1)", name, row.SiteID, row.Epoch))
		return SupStarted, nil
	case isWaitCode(code):
		return s.waited(state, name, row, entry, st, nil, err)
	default:
		p.transport(row.SiteID, err)
		if !behind { // a refusal at an epoch the site has not reached is not a crash
			s.countFailure(ctx, name)
		}
		return s.failed(state, name, row, "start", err)
	}
}

// start and restartCall bound each mutating call by its own deadline (see the
// constants in service_placer.go).
func (s *ServiceSupervisor) start(ctx context.Context, ep ServiceEndpoint, epoch int64, spec sc.ServiceStartSpec) error {
	cctx, cancel := context.WithTimeout(ctx, serviceStartTimeout)
	defer cancel()
	return ep.Start(cctx, epoch, spec)
}

func (s *ServiceSupervisor) restartCall(ctx context.Context, ep ServiceEndpoint, id string, epoch, boot int64) error {
	cctx, cancel := context.WithTimeout(ctx, serviceStopTimeout)
	defer cancel()
	return ep.Restart(cctx, id, epoch, boot)
}

// startOwed sends the start half of a restart whose stop half already ran and
// was counted: it is not a new restart, is not counted again, and is not sent
// while the service is held.
func (s *ServiceSupervisor) startOwed(ctx context.Context, p *pass, ep ServiceEndpoint, state *supState, name string, row placement.Placement, entry sc.CatalogEntry, st ServiceStatus, spec sc.ServiceStartSpec) (string, error) {
	if act, err, held := s.refusalHeld(ctx, state, name, row); held {
		return act, err
	}
	if act, err, ok := s.stillWanted(ctx, state, name, row); !ok {
		return act, err
	}
	if h, err := s.held(ctx, name, row.SiteID); err != nil {
		return SupStoreUnreadable, err
	} else if h {
		return SupHeld, nil
	}
	err := s.start(ctx, ep, row.Epoch, spec)
	switch code := sc.CodeOf(err); {
	case err == nil:
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s restarted at %s (epoch %d, boot %d)", name, row.SiteID, row.Epoch, spec.BootEpoch))
		return SupRestarted, nil
	case isWaitCode(code):
		return s.waited(state, name, row, entry, st, &spec, err)
	default:
		p.transport(row.SiteID, err)
		return s.failed(state, name, row, "start after restart", err) // the restart was counted when its stop half ran
	}
}

// restart is the planned restart: the bound (read), the stop half (no floor),
// the record of the restart, then the start half. The record is made before the
// boot it counts, so a home that dies in the start cannot lose the count.
func (s *ServiceSupervisor) restart(ctx context.Context, p *pass, ep ServiceEndpoint, state *supState, name string, row placement.Placement, entry sc.CatalogEntry, st ServiceStatus, charge bool) (string, error) {
	if act, err, held := s.refusalHeld(ctx, state, name, row); held {
		return act, err
	}
	if act, err, ok := s.stillWanted(ctx, state, name, row); !ok {
		return act, err
	}
	bootEpoch := st.BootEpoch
	if bootEpoch < 1 {
		// A record always names a boot: a status that does not is not one to act on.
		return s.unknown(state, name, row, errors.New("the site's status names no boot epoch"))
	}
	h, err := s.held(ctx, name, row.SiteID)
	if err != nil {
		s.logf("vmctl: service supervisor: %s: restart state not readable: %v", name, err)
		return SupStoreUnreadable, err
	}
	if h {
		return SupHeld, nil
	}
	if err := s.restartCall(ctx, ep, row.ComputerID, row.Epoch, bootEpoch); err != nil {
		state.looks = 0
		p.transport(row.SiteID, err)
		if isWaitCode(sc.CodeOf(err)) {
			return s.waited(state, name, row, entry, st, nil, err)
		}
		if charge {
			s.countFailure(ctx, name)
		}
		return s.failed(state, name, row, "restart", err)
	}
	state.looks = 0
	if charge { // a restart that brings the site up to a raised epoch is not a crash and is not counted
		if held, err := s.Store.RecordServiceRestart(ctx, name, s.now(), sc.ServiceRestartWindow, sc.ServiceMaxRestarts); err != nil {
			s.logf("vmctl: service supervisor: %s: the restart was not recorded, not started: %v", name, err)
			return SupStoreUnreadable, err
		} else if held {
			s.logf("vmctl: service supervisor: SERVICE-HELD %s at %s: the restart bound was reached; the service is left stopped", name, row.SiteID)
			return SupHeld, nil
		}
	}
	if act, err, ok := s.stillWanted(ctx, state, name, row); !ok { // between the stop half and the start half
		return act, err
	}
	spec := sc.ServiceStartSpec{Launch: entry.Launch(), BootEpoch: bootEpoch + 1, Restart: true, ReplacesBootEpoch: bootEpoch}
	err = s.start(ctx, ep, row.Epoch, spec)
	switch code := sc.CodeOf(err); {
	case err == nil:
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s restarted at %s (epoch %d, boot %d)", name, row.SiteID, row.Epoch, bootEpoch+1))
		return SupRestarted, nil
	case isWaitCode(code):
		return s.waited(state, name, row, entry, st, &spec, err)
	default:
		p.transport(row.SiteID, err)
		return s.failed(state, name, row, "start after restart", err) // already counted above
	}
}

// DefaultServiceSupervisorInterval is the time between the end of one tick and
// the start of the next.
const DefaultServiceSupervisorInterval = 30 * time.Second

// Run ticks until ctx ends. A tick that overruns delays the next: ticks never
// overlap and none is queued, and ctx is checked after every tick so a
// cancelled loop runs no further one. The placer runs inside each tick.
func (s *ServiceSupervisor) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultServiceSupervisorInterval
	}
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wakeCh():
			if !t.Stop() { // the timer is stopped and drained: a wake costs one tick, not two
				select {
				case <-t.C:
				default:
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		s.Tick(ctx)
		if ctx.Err() != nil {
			return
		}
		t.Reset(interval)
	}
}
