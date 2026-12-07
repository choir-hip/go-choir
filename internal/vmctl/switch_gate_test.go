package vmctl

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// FAILURE LIST of the hold as a gate (review 1 of B5; each is a test below):
//
//  G1 a start already in flight when the stop writes the hold is waited for, and its computer is
//     then stopped: the stop is not "all down" while a boot is running, a release is refused
//     while the stop runs, and a start that begins after the hold is refused
//  G2 a first boot in flight (and the placement it wrote) is found by the stop's second reading
//  G3 a mover act in flight is waited for and its computer stopped
//  G4 a hold lifted in the middle of a stop makes it incomplete and unheld
//  G5 a computer or placement that appears while the stop runs starts the round over
//  G6 a held start spends no epoch, marks no computer failed, spawns nothing, places nothing
//  G7 every call of a manager's boot, resume, recover or refresh in this package is inside a function
//     that passes the gate, or is on the list of site-side calls the mover's gate stands before
//  G8 the deploy retry sweep touches no entry while held
//  G9 the drain: an admitted act that reaches its start while the hold is armed fails closed
//     at the gate and does not deadlock the drain; a drain that times out leaves the hold set,
//     stops nothing and releases nothing

func TestG1AStartInFlightIsWaitedForAndItsComputerStopped(t *testing.T) {
	w := newHomeSwitchWorld(t)
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w.f.mgr.bootHook = func(VMManagerConfig) { once.Do(func() { close(entered) }); <-release }
	resumed := make(chan error, 1)
	go func() { _, err := w.f.reg.ResumeVM(w.user); resumed <- err }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the start never reached the boot")
	}
	stopDone := make(chan SwitchStopReport, 1)
	go func() { rep, _ := w.m.StopAllForSwitch(ctx, SwitchStopRequest{AllowBusy: true}); stopDone <- rep }()
	deadline := time.Now().Add(5 * time.Second)
	for w.hold.Check() == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if w.hold.Check() == nil {
		t.Fatal("the hold was not written")
	}
	select {
	case rep := <-stopDone:
		t.Fatalf("the stop returned while a boot was in flight: %+v", rep)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := w.hold.Release(); !errors.Is(err, ErrStopInProgress) {
		t.Fatalf("a release during the stop = %v", err)
	}
	if _, err := w.m.ReleaseSwitch(ctx); !errors.Is(err, ErrStopInProgress) {
		t.Fatalf("the switch's release during the stop = %v", err)
	}
	if _, err := w.hold.BeginStart(); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("a start after the hold = %v", err)
	}
	if _, err := w.m.StopAllForSwitch(ctx, SwitchStopRequest{}); !errors.Is(err, ErrStopInProgress) {
		t.Fatalf("a second stop = %v", err)
	}
	close(release)
	select {
	case err := <-resumed:
		if err != nil {
			t.Fatalf("the start that began before the hold failed: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the start did not finish")
	}
	var rep SwitchStopReport
	select {
	case rep = <-stopDone:
	case <-time.After(30 * time.Second):
		t.Fatal("the stop did not finish")
	}
	if !rep.Complete || len(rep.Entries) != 1 || rep.Entries[0].Outcome != SwitchStopStopped {
		t.Fatalf("the computer that started in flight was not stopped: %+v", rep)
	}
	if own := w.f.reg.GetOwnership(w.user); own.State == VMStateActive {
		t.Fatalf("the computer runs after the stop: %s", own.State)
	}
}

func TestG2AFirstBootInFlightAndItsPlacementAreFoundByTheSecondReading(t *testing.T) {
	w := newHomeSwitchWorld(t)
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w.f.mgr.bootHook = func(VMManagerConfig) { once.Do(func() { close(entered) }); <-release }
	booted := make(chan error, 1)
	go func() { _, err := w.f.reg.ResolveOrAssign("late-user"); booted <- err }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the first boot never reached the boot")
	}
	stopDone := make(chan SwitchStopReport, 1)
	go func() { rep, _ := w.m.StopAllForSwitch(ctx, SwitchStopRequest{AllowBusy: true}); stopDone <- rep }()
	select {
	case rep := <-stopDone:
		t.Fatalf("the stop returned while a first boot was in flight: %+v", rep)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-boundErr(t, booted); err != nil {
		t.Fatalf("the first boot failed: %v", err)
	}
	var rep SwitchStopReport
	select {
	case rep = <-stopDone:
	case <-time.After(30 * time.Second):
		t.Fatal("the stop did not finish")
	}
	late := w.f.computerID("late-user")
	found := false
	for _, e := range rep.Entries {
		if e.ComputerID == late {
			found = e.Outcome == SwitchStopStopped
		}
	}
	if !rep.Complete || !found {
		t.Fatalf("the computer first-booted in flight is not stopped in the report: %+v", rep)
	}
	if own := w.f.reg.GetOwnership("late-user"); own.State == VMStateActive {
		t.Fatalf("the late computer runs: %s", own.State)
	}
}

func boundErr(t *testing.T, ch chan error) chan error {
	t.Helper()
	out := make(chan error, 1)
	go func() {
		select {
		case e := <-ch:
			out <- e
		case <-time.After(10 * time.Second):
			out <- errors.New("timed out")
		}
	}()
	return out
}

func TestG3AMoverActInFlightIsWaitedForAndItsComputerStopped(t *testing.T) {
	w, _, _, hold := switchWorld(t)
	ctx := context.Background()
	w.siteH.die(testVM)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w.siteH.afterReserve = func() { once.Do(func() { close(entered) }); <-release }
	acted := make(chan error, 1)
	go func() { _, err := w.mover.RestartInPlace(ctx, testComputer, w.row().Epoch); acted <- err }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the act never reached the site's start")
	}
	stopDone := make(chan SwitchStopReport, 1)
	go func() { rep, _ := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{}); stopDone <- rep }()
	select {
	case rep := <-stopDone:
		t.Fatalf("the stop returned while the act was in flight: %+v", rep)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-boundErr(t, acted); err != nil {
		t.Fatalf("the act failed: %v", err)
	}
	var rep SwitchStopReport
	select {
	case rep = <-stopDone:
	case <-time.After(30 * time.Second):
		t.Fatal("the stop did not finish")
	}
	if !rep.Complete || rep.Entries[0].Outcome != SwitchStopStopped {
		t.Fatalf("the computer the act started was not stopped: %+v", rep)
	}
	if st := w.siteStatus(); st.Running {
		t.Fatal("the computer runs on its site after the stop")
	}
	// and an act after the hold is refused with the lock held, never started
	if _, err := w.mover.RestartInPlace(ctx, testComputer, w.row().Epoch); !errors.Is(err, ErrSwitchHold) {
		t.Fatalf("an act after the stop = %v", err)
	}
	_ = hold
}

func TestG4AHoldLiftedInTheMiddleOfAStopMakesItIncomplete(t *testing.T) {
	w, _, rm, hold := switchWorld(t)
	rm.onMark = func() { hold.mu.Lock(); hold.rec = nil; hold.mu.Unlock() } // as if it were lifted under the stop
	rep, err := w.mover.StopAllForSwitch(context.Background(), SwitchStopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Complete || rep.Held || !strings.Contains(rep.Note, "released") {
		t.Fatalf("a stop whose hold was lifted: %+v", rep)
	}
}

func TestG5AComputerThatAppearsWhileTheStopRunsStartsTheRoundOver(t *testing.T) {
	w, _, rm, _ := switchWorld(t)
	ctx := context.Background()
	var once sync.Once
	rm.onMark = func() {
		once.Do(func() {
			if _, _, err := w.store.Ensure(ctx, "computer-late0001", "node-a"); err != nil {
				t.Error(err)
			}
		})
	}
	comp := w.mover.Computer
	w.mover.Computer = func(ctx context.Context, id string) (MoveComputer, error) {
		if id == "computer-late0001" {
			return MoveComputer{ComputerID: id, VMID: "vm-late0001", OwnerID: "o", DesktopID: "primary"}, nil
		}
		return comp(ctx, id)
	}
	rep, err := w.mover.StopAllForSwitch(ctx, SwitchStopRequest{})
	if err != nil || !rep.Complete {
		t.Fatalf("%+v %v", rep, err)
	}
	ids := []string{}
	for _, e := range rep.Entries {
		ids = append(ids, e.ComputerID)
	}
	if len(ids) != 2 || ids[0] != "computer-late0001" {
		t.Fatalf("the computer that appeared is not in the report: %v", ids)
	}
}

func TestG6AHeldStartSpendsNothing(t *testing.T) {
	w := newHomeSwitchWorld(t)
	ctx := context.Background()
	stored := func() int64 { n, _ := w.mgr.StoredBootEpoch(w.c.VMID); return n }
	spawns := func() int {
		w.pc.mu.Lock()
		defer w.pc.mu.Unlock()
		return len(w.pc.boots) + len(w.pc.resumes) + len(w.pc.recovers) + len(w.pc.refreshes)
	}
	before, spawned, state := stored(), spawns(), w.f.reg.GetOwnership(w.user).State
	if _, err := w.hold.Set(ctx, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	calls := map[string]func() error{
		"resume":   func() error { _, err := w.f.reg.ResumeVM(w.user); return err },
		"refresh":  func() error { _, err := w.f.reg.RefreshVMForDesktop(w.user, PrimaryDesktopID); return err },
		"recover":  func() error { _, err := w.f.reg.RecoverVM(w.user); return err },
		"new user": func() error { _, err := w.f.reg.ResolveOrAssign("brand-new"); return err },
		"platform": func() error { return w.f.reg.EnsureUniversalWirePlatformComputer(ctx) },
	}
	names := make([]string, 0, len(calls))
	for n := range calls {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if err := calls[n](); !errors.Is(err, ErrSwitchHold) {
			t.Errorf("%s while held = %v, want the hold's refusal", n, err)
		}
	}
	w.f.reg.WarmAlwaysOnDesktops(ctx, allowAllRoutes)
	if got := stored(); got != before {
		t.Errorf("a held start reserved a boot epoch: %d -> %d", before, got)
	}
	if got := spawns(); got != spawned {
		t.Errorf("a held start spawned: %d -> %d", spawned, got)
	}
	if got := w.f.reg.GetOwnership(w.user).State; got != state {
		t.Errorf("a held start changed the computer's state: %s -> %s", state, got)
	}
	if o := w.f.reg.GetOwnership("brand-new"); o != nil {
		t.Errorf("a held first boot created an ownership: %+v", o)
	}
	if o := w.f.reg.GetOwnership(UniversalWirePlatformOwnerID); o != nil {
		t.Errorf("a held platform first boot created an ownership: %+v", o)
	}
	if _, err := w.f.store.GetComputer(ctx, "brand-new"); err == nil {
		t.Error("a held first boot wrote a placement")
	}
	// released, the same calls work: the refusal was the hold's and nothing else's
	if _, err := w.hold.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.f.reg.ResumeVM(w.user); err != nil {
		t.Fatalf("resume after release: %v", err)
	}
}

// The mechanical list, by the syntax tree: every call in this package's non-test code
// of a VM manager's BootVM, ResumeVM, RecoverVM, RefreshVM or ResumeVMFromSnapshot is
// inside a function in which a call of spawnClaimed or BeginStart comes BEFORE it in
// the source (a boot closure passed to spawnClaimed comes after the call's name), or
// is on the site-side list, whose starts happen only on home's signed instruction and
// are fenced by the site's own epoch and floor (TestH1 to TestH3). The helper
// bootTracked is called only inside the argument of a spawnClaimed call.
func TestG7EveryStartCallPassesTheGate(t *testing.T) {
	siteSide := map[string]bool{
		"host_ops.go:Start":           true, // the site's instructed start
		"service_host.go:bootService": true, // a service, not a computer
		"site_mode.go:start":          true, // the site's route for the instructed start
		"ownership.go:bootTracked":    true, // a helper: its callers are checked below
	}
	boots := map[string]bool{"BootVM": true, "ResumeVM": true, "RecoverVM": true, "RefreshVM": true, "ResumeVMFromSnapshot": true}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var bad, seen []string
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			var gates, helperCalls []token.Pos
			var spawnRanges [][2]token.Pos
			type bootCall struct {
				name string
				pos  token.Pos
			}
			var calls []bootCall
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name := ""
				switch fun := c.Fun.(type) {
				case *ast.SelectorExpr:
					name = fun.Sel.Name
				case *ast.Ident:
					name = fun.Name
				}
				switch {
				case name == "spawnClaimed":
					gates = append(gates, c.Pos())
					spawnRanges = append(spawnRanges, [2]token.Pos{c.Pos(), c.End()})
				case name == "BeginStart":
					gates = append(gates, c.Pos())
				case name == "bootTracked":
					helperCalls = append(helperCalls, c.Pos())
				case boots[name]:
					if _, isSel := c.Fun.(*ast.SelectorExpr); isSel {
						calls = append(calls, bootCall{name, c.Pos()})
					}
				}
				return true
			})
			key := f + ":" + fd.Name.Name
			for _, h := range helperCalls {
				in := false
				for _, r := range spawnRanges {
					in = in || (h > r[0] && h < r[1])
				}
				if !in {
					bad = append(bad, key+" calls bootTracked outside a spawnClaimed call")
				}
			}
			if len(calls) == 0 {
				continue
			}
			seen = append(seen, key)
			for _, c := range calls {
				gated := false
				for _, g := range gates {
					gated = gated || g < c.pos
				}
				if !gated && !siteSide[key] {
					bad = append(bad, fmt.Sprintf("%s calls %s at %s before any gate", key, c.name, fset.Position(c.pos)))
				}
			}
		}
	}
	if len(seen) < 8 {
		t.Fatalf("the scan found only %v: it is not reading the package", seen)
	}
	if len(bad) > 0 {
		t.Fatalf("calls that start a VM outside the hold's gate (put them behind spawnClaimed or BeginStart, or, if they are a site's instructed start, on the list with the reason):\n%s", strings.Join(bad, "\n"))
	}
}

func TestG8TheDeployRetrySweepTouchesNoEntryWhileHeld(t *testing.T) {
	h, _, fake := newDeployRefreshFixture(t, "heldsweep")
	h.guestServedCommit = func(context.Context, VMOwnership) string { return "0ld" }
	fake.outcome = guestMarkBusy
	if _, resp := postDeployRefresh(t, h, `{"user_id":"heldsweep","desktop_id":"primary","target":"761d94c5"}`); resp.Outcome != deployRefreshDeferred {
		t.Fatalf("setup: %+v", resp)
	}
	tr := h.deployRefreshState()
	age := func() {
		tr.mu.Lock()
		for k, e := range tr.pending {
			e.LastAttemptAt = e.LastAttemptAt.Add(-2 * deployRefreshRetryMaxGap)
			tr.pending[k] = e
		}
		tr.mu.Unlock()
	}
	attempts := func() int {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		n := 0
		for _, e := range tr.pending {
			n += e.Attempts
		}
		return n
	}
	hold := NewSwitchHold(filepath.Join(t.TempDir(), "hold.json"))
	h.registry.SetSwitchHold(hold)
	if _, err := hold.Set(context.Background(), "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	age()
	marks, att := len(fake.marks), attempts()
	for i := 0; i < 3; i++ {
		h.SweepDeployRefreshPending(context.Background())
	}
	if len(fake.marks) != marks || attempts() != att {
		t.Fatalf("the sweep touched an entry while held: marks %d->%d attempts %d->%d", marks, len(fake.marks), att, attempts())
	}
	if _, err := hold.Release(); err != nil {
		t.Fatal(err)
	}
	h.SweepDeployRefreshPending(context.Background())
	if len(fake.marks) != marks+1 {
		t.Fatalf("the sweep did not ask again after the release: %d -> %d", marks, len(fake.marks))
	}
}

var _ = placement.StatePlaced

func TestG9AnAdmittedActFailsClosedAtTheGateWithoutDeadlockingTheDrain(t *testing.T) {
	w := newHomeSwitchWorld(t)
	ctx := context.Background()
	end, err := w.hold.BeginStart() // an act admitted before the hold, as a move's is
	if err != nil {
		t.Fatal(err)
	}
	set := make(chan error, 1)
	go func() { _, err := w.hold.Set(ctx, "test", time.Now()); set <- err }()
	deadline := time.Now().Add(5 * time.Second)
	for w.hold.Check() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	// the hold is armed and the drain waits: the admitted act reaches its start
	got := make(chan error, 1)
	go func() { _, err := w.f.reg.ResumeVM(w.user); got <- err }()
	select {
	case err := <-got:
		if !errors.Is(err, ErrSwitchHold) {
			t.Fatalf("the admitted act's start = %v, want the hold's refusal", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the admitted act's start did not return: the gate waits on the drain")
	}
	select {
	case err := <-set:
		t.Fatalf("the drain ended while the act was still admitted: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	end() // the act ends, as it does when its start is refused
	select {
	case err := <-set:
		if err != nil {
			t.Fatalf("the drain after the act ended: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the drain never ended")
	}
}

func TestG9bADrainThatTimesOutLeavesTheHoldStopsNothingAndReleasesNothing(t *testing.T) {
	w, _, rm, hold := switchWorld(t)
	old := switchDrainBound
	switchDrainBound = 150 * time.Millisecond
	defer func() { switchDrainBound = old }()
	end, err := hold.BeginStart() // a start that never ends
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	rep, err := w.mover.StopAllForSwitch(context.Background(), SwitchStopRequest{})
	if err == nil || !strings.Contains(err.Error(), "did not end within") {
		t.Fatalf("a drain that timed out = %v", err)
	}
	if rep.Complete || !rep.Held || rep.Error == "" {
		t.Fatalf("report %+v", rep)
	}
	if hold.Check() == nil {
		t.Fatal("the hold was lifted by a stop that timed out")
	}
	if rm.count() != 0 || w.siteH.GetVM(testVM).State == "stopped" {
		t.Fatal("a computer was stopped by a stop whose drain timed out")
	}
	// the stop is over: a release is the operator's, and works
	if _, err := w.mover.ReleaseSwitch(context.Background()); err != nil {
		t.Fatalf("release after a timed-out stop: %v", err)
	}
}
