package vmctl

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Home's placer (build plan I0.7 rules 2 and 3, I0.9, S5a1; S7a).
//
// Apply turns one catalog reading into placement rows and NOTHING ELSE: it makes
// no call to any site. The supervisor's tick keeps the sites matching the rows
// (its down pass stops every removed or operator-stopped service every tick, with
// no memory), so a stop no longer depends on what a reading says. Its rules:
//
//   - only an authoritative reading acts (a missing, unreadable or corrupt file
//     says nothing about what is wanted);
//   - EnsureService for each entry, at the site it names, never bumping an
//     existing placed row; a site change is the store's typed
//     site_change_refused, reported and left alone;
//   - an entry that left the catalog is tombstoned (never deleted);
//   - a row that failed to load protects its name from removal; a failed row
//     whose name cannot be read protects every service for this pass.

// ServicePlacer places a catalog's entries.
type ServicePlacer struct {
	mu sync.Mutex // serializes Apply

	Store ServiceStore
	// Logf logs a line; nil discards.
	Logf func(format string, args ...any)
	// HomeID is home's own site id: an entry naming it is refused (a home
	// serves no service until S5b), not placed to sit inert.
	HomeID string

	// Under mu: the last line logged per key (a pass that finds nothing new logs
	// nothing). It only suppresses repeats of a log line.
	logged map[string]string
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

// RemovedService is a service the catalog no longer names and the placer tombstoned.
type RemovedService struct {
	Name       string
	SiteID     string
	Epoch      int64
	Tombstoned bool
}

// PlacerReport is what one Apply did.
type PlacerReport struct {
	Placed  []PlacedService
	Refused []PlacerRefusal
	Removed []RemovedService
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

	p.removeLeft(ctx, r, wanted, &rep)
	return rep
}

// removeLeft tombstones the placed services the catalog no longer names. The
// stop is not sent here: the supervisor's down pass stops every tombstone.
func (p *ServicePlacer) removeLeft(ctx context.Context, r ServiceCatalogReading, wanted map[string]bool, rep *PlacerReport) {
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
		rep.Removed = append(rep.Removed, RemovedService{Name: name, SiteID: row.SiteID, Epoch: row.Epoch, Tombstoned: true})
		p.logf("vmctl: service placer: %s removed from the catalog: tombstoned at epoch %d (the supervisor stops it at %s)", name, row.Epoch, row.SiteID)
	}
}
