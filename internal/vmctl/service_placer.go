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

// Home's placer (build plan I0.7 rules 2 and 3, I0.9, S5a1).
//
// Apply turns one catalog reading into placement rows and nothing else. It
// sends a site only `service_status` and `service_stop`, and only for a
// removal; it never starts or restarts anything (the supervisor, S5a2, does,
// and only for placed rows). Its rules:
//
//   - only an authoritative reading acts (a missing, unreadable or corrupt file
//     says nothing about what is wanted);
//   - EnsureService for each entry, at the site it names, never bumping an
//     existing placed row; a site change is the store's typed
//     site_change_refused, reported and left alone;
//   - an entry that left the catalog is tombstoned (never deleted) and stopped
//     once, at the row's epoch; a stop that did not land is retried by the
//     sweep of every later Apply (each start of vmctl) for each tombstone
//     whose site does not yet hold the floor;
//   - a row that failed to load protects its name from removal; a failed row
//     whose name cannot be read protects every service for this pass.

// ServicePlacer places a catalog's entries.
type ServicePlacer struct {
	mu sync.Mutex // serializes Apply

	Store ServiceStore
	// Endpoints returns the site as the placer reaches it (NewServiceSiteEndpoints).
	Endpoints func(siteID string) (ServiceEndpoint, error)
	// Logf logs a line; nil discards.
	Logf func(format string, args ...any)
	// HomeID is home's own site id: an entry naming it is refused (a home
	// serves no service until S5b), not placed to sit inert.
	HomeID string

	// Under mu: the last line logged per key (a pass that finds nothing new logs
	// nothing) and the tombstones whose floor was seen held at their epoch (the
	// floor is durable at the site, so they are not read again by this process).
	logged map[string]string
	held   map[string]bool
}

// SiteSilence is the set of sites that failed or timed out earlier in one
// pass. The placer's sweep and the supervisor share one per tick, so a site that
// hangs costs one deadline in all, not one per call.
type SiteSilence struct {
	mu sync.Mutex
	m  map[string]bool
}

func NewSiteSilence() *SiteSilence { return &SiteSilence{m: map[string]bool{}} }

func (s *SiteSilence) Mark(site string) {
	s.mu.Lock()
	s.m[site] = true
	s.mu.Unlock()
}

func (s *SiteSilence) Silent(site string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[site]
}

// MarkIfTransport marks the site after a call that failed without a typed
// answer (a timeout, a refused connection, a cancelled context).
func (s *SiteSilence) MarkIfTransport(site string, err error) {
	if err != nil && sc.CodeOf(err) == "" {
		s.Mark(site)
	}
}

// Deadlines of the calls home makes to a site. A status read is cheap. A start
// is bounded by serviceCallTimeout, the client's own bound: a boot that outlives
// it goes on at the site and the retry answers `starting` (a refusal, not a second
// boot), so cutting the wait loses nothing. A stop or a restart's stop half
// kills a process and proves it down: seconds in the controller, and 60 seconds
// is far beyond that, so a call that takes longer is a site that is not answering.
// They are variables so a test can shorten them.
var (
	serviceStatusTimeout = 20 * time.Second
	serviceStartTimeout  = serviceCallTimeout
	serviceStopTimeout   = 60 * time.Second
)

// PlacedService is one entry that has a placed row.
type PlacedService struct {
	Entry     sc.CatalogEntry
	Placement placement.Placement
	Created   bool
}

// PlacerRefusal is an entry that could not be placed, and the typed reason.
type PlacerRefusal struct {
	Name string
	Err  error
}

// RemovedService is a service the catalog no longer names (Removed) or a
// tombstone found with its site not holding the floor (Swept).
type RemovedService struct {
	Name       string
	SiteID     string
	Epoch      int64
	Tombstoned bool
	Stopped    bool
	StopErr    error
}

// PlacerReport is what one Apply did.
type PlacerReport struct {
	Placed  []PlacedService
	Refused []PlacerRefusal
	Removed []RemovedService
	Swept   []RemovedService
	// Note says why a whole class of action was not taken.
	Note string
}

func (p *ServicePlacer) logf(format string, args ...any) {
	if p.Logf != nil {
		p.Logf(format, args...)
	}
}

// note logs a line unless it is the one last logged under key: a pass that
// finds the same thing as the last one says nothing. Called under p.mu.
func (p *ServicePlacer) note(key, format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	if p.logged == nil {
		p.logged = map[string]string{}
	}
	if p.logged[key] == line {
		return
	}
	p.logged[key] = line
	p.logf("%s", line)
}

// Apply is the placer's one pass. It never returns an error: every failure is
// in the report and the log, and none stops vmctl. Passes are serialized: two
// overlapping passes with an older and a newer catalog would otherwise let the
// older one remove what the newer one just placed.
func (p *ServicePlacer) Apply(ctx context.Context, r ServiceCatalogReading) PlacerReport {
	return p.ApplyPass(ctx, r, NewSiteSilence())
}

// ApplyPass is Apply with the pass's silent sites: a site in the set is not
// called, and a site that fails or times out here is added to it.
func (p *ServicePlacer) ApplyPass(ctx context.Context, r ServiceCatalogReading, silent *SiteSilence) PlacerReport {
	if silent == nil {
		silent = NewSiteSilence()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var rep PlacerReport
	if !r.Authoritative() {
		rep.Note = fmt.Sprintf("catalog reading is %s: no service action", r.Status)
		p.note("reading", "vmctl: service placer: %s", rep.Note)
		return rep
	}
	delete(p.logged, "reading")
	wanted := map[string]bool{}
	for _, e := range r.Entries {
		wanted[e.Name] = true
	}
	for _, e := range r.Entries {
		if p.HomeID != "" && e.Site == p.HomeID {
			err := sc.Refuse(sc.CodeInvalidLaunch, "service %s names the home site %s, which serves no service until S5b", e.Name, e.Site)
			rep.Refused = append(rep.Refused, PlacerRefusal{Name: e.Name, Err: err})
			p.note("refused:"+e.Name, "vmctl: service placer: %v", err)
			continue
		}
		row, created, err := p.Store.EnsureService(ctx, e.Name, e.Site)
		if err != nil {
			rep.Refused = append(rep.Refused, PlacerRefusal{Name: e.Name, Err: err})
			p.note("refused:"+e.Name, "vmctl: service placer: %s not placed at %s: %v", e.Name, e.Site, err)
			continue
		}
		if created && row.Epoch > 1 {
			// A re-add at a new epoch is an explicit start: it does not inherit the
			// crash count of the copy that was removed.
			if err := p.Store.ClearServiceRestarts(ctx, e.Name); err != nil {
				p.logf("vmctl: service placer: %s: its restart count was not cleared: %v", e.Name, err)
			}
		}
		rep.Placed = append(rep.Placed, PlacedService{Entry: e, Placement: row, Created: created})
	}

	stoppedNow := map[string]bool{}
	p.removeLeft(ctx, r, wanted, &rep, stoppedNow, silent)
	p.sweep(ctx, &rep, stoppedNow, silent)
	return rep
}

// removeLeft tombstones and stops the placed services the catalog no longer
// names. Only this loop is limited by what a bad row protects: the sweep that
// follows is not, because a bad row cannot revive a tombstone.
func (p *ServicePlacer) removeLeft(ctx context.Context, r ServiceCatalogReading, wanted map[string]bool, rep *PlacerReport, stoppedNow map[string]bool, silent *SiteSilence) {
	// Names that are not removed: wanted, or named by a row that failed to load.
	protected := map[string]bool{}
	for n := range wanted {
		protected[n] = true
	}
	for _, s := range r.Skipped {
		if _, err := sc.ServiceID(s.Name); err != nil {
			rep.Note = "a row that failed to load has no readable name: no service is removed in this pass"
			p.note("note", "vmctl: service placer: %s", rep.Note)
			return
		}
		protected[s.Name] = true
	}
	placed, err := p.Store.ListServices(ctx, false)
	if err != nil {
		rep.Note = "the store could not list services: nothing is removed"
		p.note("list", "vmctl: service placer: %s: %v", rep.Note, err)
		return
	}
	for _, row := range placed {
		name, err := sc.ServiceName(row.ComputerID)
		if err != nil || protected[name] {
			continue
		}
		// Conditional on the epoch this pass read: a row revived since is left alone.
		changed, err := p.Store.RemoveService(ctx, name, row.Epoch)
		if err != nil {
			p.note("remove:"+name, "vmctl: service placer: remove %s: %v", name, err)
			continue
		}
		if !changed {
			continue
		}
		rm := RemovedService{Name: name, SiteID: row.SiteID, Epoch: row.Epoch, Tombstoned: true}
		rm.StopErr = p.stop(ctx, row, silent)
		rm.Stopped = rm.StopErr == nil
		stoppedNow[name] = true
		rep.Removed = append(rep.Removed, rm)
		p.logf("vmctl: service placer: %s removed from the catalog: tombstoned at epoch %d, stop at %s: %v", name, row.Epoch, row.SiteID, rm.StopErr)
	}
}

// sweep reads, at the row's epoch, every tombstone not stopped in this pass and
// stops one that is running or whose floor is below the row's epoch; a refusal
// or transport failure is retried by the next pass. Every tombstone, whatever
// the catalog says about its name: a row that is still removed after the
// ensure loop was not revived (a bad row cannot revive it and a re-add at
// another site is refused), and its old copy must not run on.
func (p *ServicePlacer) sweep(ctx context.Context, rep *PlacerReport, stoppedNow map[string]bool, silent *SiteSilence) {
	all, err := p.Store.ListServices(ctx, true)
	if err != nil {
		p.note("sweeplist", "vmctl: service placer: the sweep could not list tombstones: %v", err)
		return
	}
	for _, row := range all {
		name, err := sc.ServiceName(row.ComputerID)
		if err != nil || row.State != placement.StateRemoved || stoppedNow[name] {
			continue
		}
		key := fmt.Sprintf("%s@%d", name, row.Epoch)
		if p.held[key] {
			continue // the floor is durable at the site: read once
		}
		rm := RemovedService{Name: name, SiteID: row.SiteID, Epoch: row.Epoch, Tombstoned: true}
		held, err := p.floorHeld(ctx, row, silent)
		if err != nil {
			rm.StopErr = err
			rep.Swept = append(rep.Swept, rm)
			p.note("sweep:"+name, "vmctl: service placer: tombstone %s: site %s not read: %v", name, row.SiteID, err)
			continue
		}
		if held {
			if p.held == nil {
				p.held = map[string]bool{}
			}
			p.held[key] = true
			delete(p.logged, "sweep:"+name)
			continue
		}
		rm.StopErr = p.stop(ctx, row, silent)
		rm.Stopped = rm.StopErr == nil
		rep.Swept = append(rep.Swept, rm)
		p.note("sweep:"+name, "vmctl: service placer: tombstone %s still not held at %s: stop: %v", name, row.SiteID, rm.StopErr)
	}
}

func (p *ServicePlacer) stop(ctx context.Context, row placement.Placement, silent *SiteSilence) error {
	if silent.Silent(row.SiteID) {
		return fmt.Errorf("site %s was silent earlier in this pass", row.SiteID)
	}
	ep, err := p.Endpoints(row.SiteID)
	if err != nil {
		silent.Mark(row.SiteID)
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, serviceStopTimeout)
	defer cancel()
	err = ep.Stop(cctx, row.ComputerID, row.Epoch)
	silent.MarkIfTransport(row.SiteID, err)
	return err
}

// floorHeld reports whether the site already holds the stop floor for the
// tombstone's epoch and nothing runs. An answer that cannot say (Unknown) is an
// error, never "held".
func (p *ServicePlacer) floorHeld(ctx context.Context, row placement.Placement, silent *SiteSilence) (bool, error) {
	if silent.Silent(row.SiteID) {
		return false, fmt.Errorf("site %s was silent earlier in this pass", row.SiteID)
	}
	ep, err := p.Endpoints(row.SiteID)
	if err != nil {
		silent.Mark(row.SiteID)
		return false, err
	}
	cctx, cancel := context.WithTimeout(ctx, serviceStatusTimeout)
	defer cancel()
	st, err := ep.Status(cctx, row.ComputerID, row.Epoch)
	if err != nil {
		silent.MarkIfTransport(row.SiteID, err)
		return false, err
	}
	if st.Unknown {
		return false, errors.New("the site cannot read its process table")
	}
	return !st.Running && st.StoppedAt >= row.Epoch, nil
}
