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

// Home's service supervisor (build plan I0.7 rules 3 to 5 and 10, I0.14, S5a2).
//
// One Tick first runs the placer (idempotent: it never bumps an epoch, it
// tombstones what left the catalog and retries the stop of every tombstone
// the site does not yet hold), then looks at every PLACED service row that the
// catalog names, reads service_status at the row's site and acts only on what
// it can prove:
//
//   - an error from the site, an unreachable or silent site, or `Unknown` is
//     "unknown": it never counts as "not running", it breaks the run of looks,
//     and after one failed call a site is silent for the rest of the pass so
//     one hung site cannot stall the others; status has a deadline of its own;
//   - a catalog entry whose site is not the row's site is not supervised (the
//     placer refused the move; the row stays where the disk is);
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
//     catalog's AND it was booted at the row's placement epoch (an old copy that
//     outlived a failed removal stop and a re-add is replaced by the F8 moves);
//   - a record not running is restarted on the SECOND consecutive look:
//     service_restart of the boot the site names (no floor), the restart is
//     RECORDED in service_state (so a home death in the start cannot lose the
//     count), then service_start{Restart, ReplacesBootEpoch} at the next boot
//     epoch. Never service_stop. A non-wait refusal of service_restart is
//     counted too;
//   - at most ServiceMaxRestarts per ServiceRestartWindow, in the store, so the
//     hold survives a restart of vmctl and lifts by itself. When the hold
//     engages the store's held_at and held_reason are written and SERVICE-HELD
//     is logged on every tick that finds the service needing a restart.
//
// It lists placed rows only (a tombstone is never started), and never touches a
// computer row. A service placed on the home site is not supervised until S5b.

// The actions a Tick reports for one service.
const (
	SupHealthy         = "healthy"
	SupUnknown         = "unknown"          // the site could not say: nothing counted, nothing sent
	SupWaitImage       = "wait_image"       // CeilingImage or a refusal says the site is not on the catalog's image yet
	SupDownByStop      = "down_by_stop"     // the site holds a floor at or above the row's epoch
	SupStarted         = "started"          // first boot
	SupFirstLook       = "first_look"       // not running, one look: nothing yet
	SupRestarted       = "restarted"        // service_restart then service_start{Restart}
	SupHeld            = "held"             // the crash-loop bound
	SupWaitBoot        = "wait_boot"        // a boot is in flight at the site (`starting`)
	SupFailed          = "failed"           // a typed refusal or a transport failure on a mutating call
	SupNotInCatalog    = "not_in_catalog"   // a placed row the reading does not name: not supervised
	SupHomePlaced      = "home_placed"      // placed on the home site: refused until S5b
	SupSiteMismatch    = "site_mismatch"    // the catalog names another site than the row's
	SupStoreUnreadable = "store_unreadable" // the restart state could not be read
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
}

// supState is what the supervisor remembers of one service, valid only for the
// (site, epoch) it was made at: a change of either resets it.
type supState struct {
	site  string
	epoch int64
	looks int
	log   string
	wait  *supWait
}

// supWait is a start that was refused as a wait.
type supWait struct {
	snap    waitSnap
	snapped bool
	inBoot  bool // the wait is for a boot in flight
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

// pass is the state of one Tick: the sites found silent, shared with the
// placer's sweep.
type pass struct {
	silent *SiteSilence
}

// Tick is one pass: the placer, then every placed service. It never returns an
// error: each service's outcome is in the report and the log, and one failing
// service or site does not stop the others.
func (s *ServiceSupervisor) Tick(ctx context.Context) []SupervisedService {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.states == nil {
		s.states = map[string]*supState{}
	}
	p := &pass{silent: NewSiteSilence()}
	if s.Placer != nil {
		s.Placer.ApplyPass(ctx, s.Reading, p.silent)
	}
	rows, err := s.Store.ListServices(ctx, false)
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
	for _, row := range rows {
		if ctx.Err() != nil {
			break
		}
		name, err := sc.ServiceName(row.ComputerID)
		if err != nil {
			continue
		}
		listed[name] = true
		st := s.stateFor(name, row.SiteID, row.Epoch)
		r := SupervisedService{Name: name}
		entry, ok := entries[name]
		switch {
		case !ok:
			r.Action = SupNotInCatalog
			st.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s is placed but the catalog does not name it: not supervised", name))
		case s.HomeID != "" && row.SiteID == s.HomeID:
			r.Action = SupHomePlaced
			st.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s is placed on the home site %s: not supervised until S5b", name, row.SiteID))
		case entry.Site != row.SiteID:
			r.Action = SupSiteMismatch
			st.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s is placed at %s but the catalog names %s: not supervised (the catalog does not move a service)", name, row.SiteID, entry.Site))
		default:
			r.Action, r.Err = s.supervise(ctx, p, st, name, row, entry)
		}
		out = append(out, r)
	}
	for name := range s.states { // a tombstone or a vanished row keeps no looks
		if !listed[name] {
			delete(s.states, name)
		}
	}
	return out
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
	if st.Unknown {
		return s.unknown(state, name, row, errors.New("the site cannot read its process table"))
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
		state.looks, state.wait, state.log = 0, nil, ""
		return SupHealthy, nil
	}
	// A start that was refused as a wait: no mutating call while the status is
	// unchanged, and then only the start half that is still owed.
	if w := state.wait; w != nil {
		if w.snap == snapOf(st) && s.now().Sub(w.at) < serviceWaitRetry {
			if w.inBoot {
				return SupWaitBoot, nil
			}
			return SupWaitImage, nil
		}
		state.wait = nil
		if w.resume != nil && !st.Running {
			return s.startOwed(ctx, p, ep, state, name, row, entry, st, *w.resume)
		}
	}
	if st.Running {
		// An image, launch or epoch change on a running service: the same two moves.
		state.looks = 0
		return s.restart(ctx, p, ep, state, name, row, entry, st)
	}
	if st.Phase == sc.PhaseNone || st.Phase == "" {
		state.looks = 0
		if st.BootEpoch >= 1 {
			// No record, yet a boot epoch: the site contradicts itself. Not acted on.
			return s.unknown(state, name, row, fmt.Errorf("the site names boot epoch %d for a service with no record", st.BootEpoch))
		}
		return s.firstStart(ctx, p, ep, state, name, row, entry, st)
	}
	// A record that is not running: two consecutive looks, then a restart.
	state.looks++
	if state.looks < 2 {
		return SupFirstLook, nil
	}
	return s.restart(ctx, p, ep, state, name, row, entry, st)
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
	return code == sc.CodeImageNotCurrent || code == sc.CodeReleaseMissing || code == sc.CodeStarting
}

// waited turns a wait-class answer into the remembered wait.
func (s *ServiceSupervisor) waited(state *supState, name string, row placement.Placement, entry sc.CatalogEntry, st ServiceStatus, resume *sc.ServiceStartSpec, err error) (string, error) {
	state.looks = 0
	// The snapshot is the status read BEFORE the refused call, so a change the
	// call itself caused (or one that came after) is seen at the next look.
	state.wait = &supWait{snap: snapOf(st), snapped: true, at: s.now(), resume: resume, inBoot: sc.CodeOf(err) == sc.CodeStarting}
	if sc.CodeOf(err) == sc.CodeStarting {
		state.logOnce(s, fmt.Sprintf("vmctl: service supervisor: %s at %s has a boot in flight: waiting", name, row.SiteID))
		return SupWaitBoot, nil
	}
	return s.waitImage(state, name, row.SiteID, st.CeilingImage, entry.Image, sc.CodeOf(err)), nil
}

func (s *ServiceSupervisor) failed(state *supState, name string, row placement.Placement, what string, err error) (string, error) {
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

func (s *ServiceSupervisor) firstStart(ctx context.Context, p *pass, ep ServiceEndpoint, state *supState, name string, row placement.Placement, entry sc.CatalogEntry, st ServiceStatus) (string, error) {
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
		s.countFailure(ctx, name)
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
func (s *ServiceSupervisor) restart(ctx context.Context, p *pass, ep ServiceEndpoint, state *supState, name string, row placement.Placement, entry sc.CatalogEntry, st ServiceStatus) (string, error) {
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
		s.countFailure(ctx, name)
		return s.failed(state, name, row, "restart", err)
	}
	state.looks = 0
	if held, err := s.Store.RecordServiceRestart(ctx, name, s.now(), sc.ServiceRestartWindow, sc.ServiceMaxRestarts); err != nil {
		s.logf("vmctl: service supervisor: %s: the restart was not recorded, not started: %v", name, err)
		return SupStoreUnreadable, err
	} else if held {
		s.logf("vmctl: service supervisor: SERVICE-HELD %s at %s: the restart bound was reached; the service is left stopped", name, row.SiteID)
		return SupHeld, nil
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
