package vmctl

// The sweep of S7a (review of a0dda08a1, round 1): every cell of (want, live,
// phase, running, obeyed against the row's epoch, floor, status readable or not)
// has an action STATED HERE FROM THE DESIGN, in order, and the supervisor is run
// against a stub site that returns exactly that status and records what it is sent.
// A cell that no rule states fails the test; so does a cell whose calls differ.
// The stub never answers a refusal: what the supervisor does with a refusal is the
// accounting rule's tests (TestOpARefusedStartAtABehindEpoch...).

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// cellSite is a site whose status is the cell's and which accepts every call.
type cellSite struct {
	mu    sync.Mutex
	st    ServiceStatus
	err   error
	calls []string
}

func (c *cellSite) SiteID() string { return "node-a" }
func (c *cellSite) record(s string) {
	c.mu.Lock()
	c.calls = append(c.calls, s)
	c.mu.Unlock()
}
func (c *cellSite) Status(context.Context, string, int64) (ServiceStatus, error) {
	c.record("status")
	return c.st, c.err
}
func (c *cellSite) Start(context.Context, int64, sc.ServiceStartSpec) error {
	c.record("start")
	return nil
}
func (c *cellSite) Stop(context.Context, string, int64) error { c.record("stop"); return nil }
func (c *cellSite) Restart(context.Context, string, int64, int64) error {
	c.record("restart")
	return nil
}

const cellEpoch = 3

type cell struct {
	readable bool
	live     string // up, untracked, down, unknown
	phase    string
	obeyed   int64 // 0, cellEpoch-1 (behind) or cellEpoch (equal)
	floor    bool  // a floor at the row's epoch
}

func (c cell) String() string {
	return fmt.Sprintf("readable=%v live=%s phase=%q obeyed=%d floor=%v", c.readable, c.live, c.phase, c.obeyed, c.floor)
}

func (c cell) status(entry sc.CatalogEntry) ServiceStatus {
	var st ServiceStatus
	st.Site, st.Kind = "node-a", sc.KindService
	st.Phase, st.Live, st.ObeyedEpoch = c.phase, c.live, c.obeyed
	st.Unknown = c.live == sc.LiveUnknown
	st.Running = c.phase == sc.PhaseRunning && c.live == sc.LiveUp
	if c.phase != sc.PhaseNone {
		st.BootEpoch = 1
	}
	st.StartedAtMove = c.obeyed
	if c.floor {
		st.StoppedAt = cellEpoch
	}
	st.CeilingImage = entry.Image
	if st.Running {
		st.RunningImage, st.LaunchDigest = entry.Image, entry.Launch().Digest()
	}
	return st
}

func allCells() []cell {
	var out []cell
	for _, readable := range []bool{false, true} {
		for _, live := range []string{sc.LiveUp, sc.LiveUntracked, sc.LiveDown, sc.LiveUnknown} {
			for _, phase := range []string{sc.PhaseNone, sc.PhaseStarting, sc.PhaseRunning, sc.PhaseStopped} {
				for _, obeyed := range []int64{0, cellEpoch - 1, cellEpoch} {
					for _, floor := range []bool{false, true} {
						out = append(out, cell{readable, live, phase, obeyed, floor})
					}
				}
			}
		}
	}
	return out
}

// rule is one stated action. The first rule that matches a cell states it.
type rule struct {
	why   string
	match func(cell) bool
	calls []string // what the supervisor sends, status reads included
	act   string   // the report, when nothing is sent ("" = any sending action)
}

// upRules are the design's rules for a row wanted UP (Appendix A of the design and
// the amendments of the review), in order.
var upRules = []rule{
	{"a status that cannot be read: nothing is sent", func(c cell) bool { return !c.readable }, []string{"status"}, SupUnknown},
	{"live unknown: nothing is sent", func(c cell) bool { return c.live == sc.LiveUnknown }, []string{"status"}, SupUnknown},
	{"a record with nothing obeyed is a contradiction: nothing is sent", func(c cell) bool { return c.obeyed == 0 && c.phase != sc.PhaseNone }, []string{"status"}, SupUnknown},
	{"a floor at the row's epoch: down by instruction, left alone", func(c cell) bool { return c.floor }, []string{"status"}, SupDownByStop},
	{"running and up at the row's epoch: healthy", func(c cell) bool { return c.phase == sc.PhaseRunning && c.live == sc.LiveUp && c.obeyed == cellEpoch }, []string{"status"}, SupHealthy},
	{"an untracked process beside a stopped record: the restart's stop half reaps it, no floor", func(c cell) bool { return c.live == sc.LiveUntracked && c.phase == sc.PhaseStopped }, []string{"status", "restart"}, SupReaped},
	{"an untracked process with no record: no stop without a floor exists, nothing is sent", func(c cell) bool { return c.live == sc.LiveUntracked && c.phase == sc.PhaseNone }, []string{"status"}, SupUnknown},
	{"no record: the first start", func(c cell) bool { return c.phase == sc.PhaseNone }, []string{"status", "start"}, ""},
	{"the site is behind the row and a copy lives (up or untracked): replaced, restart then start", func(c cell) bool {
		return c.obeyed == cellEpoch-1 && (c.live == sc.LiveUp || c.live == sc.LiveUntracked)
	}, []string{"status", "restart", "start"}, ""},
	{"the site is behind the row and the copy is down: one start at the new epoch", func(c cell) bool { return c.obeyed == cellEpoch-1 && c.live == sc.LiveDown }, []string{"status", "start"}, ""},
	{"a record that is not running at the row's epoch: the first look sends nothing", func(c cell) bool { return c.obeyed == cellEpoch }, []string{"status"}, SupFirstLook},
}

// downRules are the rules for a row wanted DOWN.
var downRules = []rule{
	{"proven down (live down, not starting, floor at the row's epoch): nothing is sent", func(c cell) bool {
		return c.readable && c.live == sc.LiveDown && c.phase != sc.PhaseStarting && c.floor
	}, []string{"status"}, SupProvenDown},
	{"anything else (live, untracked, unknown, starting, no floor): one stop", func(c cell) bool { return true }, []string{"status", "stop"}, SupStopSent},
}

func firstRule(rules []rule, c cell) (rule, bool) {
	for _, r := range rules {
		if r.match(c) {
			return r, true
		}
	}
	return rule{}, false
}

func cellRig(t *testing.T, c cell, down bool, removed bool) (*ServiceSupervisor, *cellSite) {
	t.Helper()
	ctx := context.Background()
	entry := entry("probe", "node-a")
	site := &cellSite{st: c.status(entry)}
	if !c.readable {
		site.err = errors.New("tunnel down")
	}
	store := NewFakeServiceStore()
	store.EnsureService(ctx, "probe", "node-a")
	for i := 1; i < cellEpoch; i++ { // the row's epoch is cellEpoch
		store.RemoveService(ctx, "probe", int64(i))
		store.EnsureService(ctx, "probe", "node-a")
	}
	if down && !removed {
		store.SetOperatorStop(ctx, "probe")
	}
	if removed {
		store.RemoveService(ctx, "probe", cellEpoch)
	}
	sup := &ServiceSupervisor{Store: store, HomeID: "node-b", Reading: okReading(entry), Now: func() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) },
		Endpoints: func(string) (ServiceEndpoint, error) { return site, nil }}
	return sup, site
}

func TestOpEveryCellOfTheStateTableHasAStatedAction(t *testing.T) { // the sweep; fails if a cell has no rule, or the supervisor's calls differ from the rule
	cells := allCells()
	for _, c := range cells {
		for _, mode := range []string{"up", "stopped", "removed"} {
			rules := upRules
			if mode != "up" {
				rules = downRules
			}
			r, ok := firstRule(rules, c)
			if !ok {
				t.Errorf("%s: no rule states an action for %v", mode, c)
				continue
			}
			sup, site := cellRig(t, c, mode != "up", mode == "removed")
			got := sup.Tick(context.Background())
			if len(got) != 1 {
				t.Errorf("%s %v: %+v", mode, c, got)
				continue
			}
			if !reflect.DeepEqual(site.calls, r.calls) {
				t.Errorf("%s %v: %q wants %v, the supervisor sent %v (%s)", mode, c, r.why, r.calls, site.calls, got[0].Action)
			}
			if r.act != "" && got[0].Action != r.act {
				t.Errorf("%s %v: %q wants the report %s, got %s", mode, c, r.why, r.act, got[0].Action)
			}
			if r.act == "" && (got[0].Action == SupUnknown || got[0].Action == SupHealthy || got[0].Action == SupFirstLook || got[0].Action == SupDownByStop) {
				t.Errorf("%s %v: %q sends, but the report is %s", mode, c, r.why, got[0].Action)
			}
		}
	}
	if want := 2 * 4 * 4 * 3 * 2; len(cells) != want {
		t.Fatalf("%d cells, want %d", len(cells), want)
	}
}

func TestOpLeaveCellsSendNothing(t *testing.T) { // leave-alone cases: a name the catalog lacks, another site, or unusable reading (S5b supervises home-placed rows)
	ctx := context.Background()
	e := entry("probe", "node-a")
	other := e
	other.Site = "node-c"
	for name, setup := range map[string]struct {
		site    string
		reading ServiceCatalogReading
	}{
		"not in the catalog":        {"node-a", okReading()},
		"the catalog names another": {"node-a", okReading(other)},
		"the reading is not usable": {"node-a", ServiceCatalogReading{Status: CatalogCorrupt, Err: errors.New("x")}},
	} {
		t.Run(name, func(t *testing.T) {
			store := NewFakeServiceStore()
			store.EnsureService(ctx, "probe", setup.site)
			site := &cellSite{st: allCells()[0].status(e)}
			sup := &ServiceSupervisor{Store: store, HomeID: "node-b", Reading: setup.reading, Endpoints: func(string) (ServiceEndpoint, error) { return site, nil }}
			got := sup.Tick(ctx)
			if len(site.calls) != 0 || len(got) != 1 || !strings.Contains("not_in_catalog site_mismatch", got[0].Action) {
				t.Fatalf("%+v %v", got, site.calls)
			}
		})
	}
	t.Run("on the home site supervises cleanly (S5b)", func(t *testing.T) {
		store := NewFakeServiceStore()
		store.EnsureService(ctx, "probe", "node-b")
		homeEntry := e
		homeEntry.Site = "node-b"
		site := &cellSite{st: allCells()[0].status(homeEntry)}
		sup := &ServiceSupervisor{Store: store, HomeID: "node-b", Reading: okReading(homeEntry), Endpoints: func(string) (ServiceEndpoint, error) { return site, nil }}
		got := sup.Tick(ctx)
		if len(got) != 1 || got[0].Action != SupStarted {
			t.Fatalf("%+v %v", got, site.calls)
		}
	})
	_ = placement.StatePlaced
}
