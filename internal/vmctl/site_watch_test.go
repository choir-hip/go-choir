package vmctl

import (
	"context"
	"errors"
	"testing"
	"time"
)

func watchWorld(t *testing.T) (*moveWorld, *SiteWatcher) {
	w := newMoveWorld(t)
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	return w, &SiteWatcher{Mover: w.mover}
}

func actsOf(acts []SiteWatchAct) string {
	s := ""
	for _, a := range acts {
		s += a.Act + ";"
	}
	return s
}

// A computer that runs on its site is left alone, tick after tick.
func TestTheWatcherLeavesARunningComputerAlone(t *testing.T) {
	w, sw := watchWorld(t)
	boots := w.siteH.bootCount()
	for i := 0; i < 3; i++ {
		if acts := sw.Tick(context.Background()); len(acts) != 0 {
			t.Fatalf("tick %d acted on a running computer: %s", i, actsOf(acts))
		}
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("a running computer was booted")
	}
}

// A computer the site proves down is restarted in place on the second tick,
// not the first, and the placement is not written.
func TestTheWatcherRestartsADeadComputerOnTheSecondTick(t *testing.T) {
	w, sw := watchWorld(t)
	ctx := context.Background()
	before := w.row()
	boots := w.siteH.bootCount()
	w.siteH.die(testVM)
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" || w.siteH.bootCount() != boots {
		t.Fatalf("first tick = %q with %d boots: want only a sighting", got, w.siteH.bootCount()-boots)
	}
	if got := actsOf(sw.Tick(ctx)); got != "restarted;" || w.siteH.bootCount() != boots+1 {
		t.Fatalf("second tick = %q with %d boots: want one restart", got, w.siteH.bootCount()-boots)
	}
	if after := w.row(); after.Epoch != before.Epoch || after.SiteID != before.SiteID || after.State != before.State || after.Stuck != "" {
		t.Fatalf("the placement changed: %+v -> %+v", before, after)
	}
	if got := actsOf(sw.Tick(ctx)); got != "" {
		t.Fatalf("a tick after the restart = %q", got)
	}
}

// A sighting is forgotten when the computer runs again by the next tick.
func TestASightingIsForgottenWhenTheComputerRunsAgain(t *testing.T) {
	w, sw := watchWorld(t)
	ctx := context.Background()
	w.siteH.vanish(testVM)
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" {
		t.Fatalf("first tick = %q", got)
	}
	w.siteH.mu.Lock()
	delete(w.siteH.gone, testVM)
	w.siteH.mu.Unlock()
	boots := w.siteH.bootCount()
	if got := actsOf(sw.Tick(ctx)); got != "" {
		t.Fatalf("tick with the computer running = %q", got)
	}
	w.siteH.vanish(testVM)
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" || w.siteH.bootCount() != boots {
		t.Fatalf("a new death was acted on at once: %q", got)
	}
}

// A site that cannot say (its process table is unreadable) is not acted on.
func TestTheWatcherDoesNothingWhenTheSiteCannotSay(t *testing.T) {
	w, sw := watchWorld(t)
	ctx := context.Background()
	w.siteH.die(testVM)
	w.siteH.mu.Lock()
	w.siteH.liveErr = context.DeadlineExceeded
	w.siteH.mu.Unlock()
	boots := w.siteH.bootCount()
	for i := 0; i < 3; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "" {
			t.Fatalf("tick %d = %q with a site that cannot say", i, got)
		}
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("booted on a site that cannot say")
	}
}

// A site that does not answer is not acted on.
func TestTheWatcherDoesNothingWhenTheSiteDoesNotAnswer(t *testing.T) {
	w, sw := watchWorld(t)
	w.siteH.die(testVM)
	w.srv.Close()
	for i := 0; i < 2; i++ {
		if got := actsOf(sw.Tick(context.Background())); got != "" {
			t.Fatalf("tick %d = %q with the site unreachable", i, got)
		}
	}
}

// A computer at home, and a row a move marked, are not the watcher's.
func TestTheWatcherLeavesHomeAndMarkedRowsAlone(t *testing.T) {
	w := newMoveWorld(t) // the computer is at home
	sw := &SiteWatcher{Mover: w.mover}
	w.home.mu.Lock()
	w.home.running = false
	w.home.mu.Unlock()
	for i := 0; i < 2; i++ {
		if got := actsOf(sw.Tick(context.Background())); got != "" {
			t.Fatalf("a computer at home: %q", got)
		}
	}
	w2, sw2 := watchWorld(t)
	ctx := context.Background()
	if _, err := w2.db.ExecContext(ctx, `UPDATE placements SET stuck = 'failed@copy' WHERE computer_id = $1`, testComputer); err != nil {
		t.Fatal(err)
	}
	w2.siteH.die(testVM)
	boots := w2.siteH.bootCount()
	for i := 0; i < 2; i++ {
		if got := actsOf(sw2.Tick(ctx)); got != "" {
			t.Fatalf("a marked row: %q", got)
		}
	}
	if w2.siteH.bootCount() != boots {
		t.Fatal("a marked row's computer was booted")
	}
}

// A computer that keeps dying is restarted MaxRestarts times in the window,
// then left down and reported, until the window has passed.
func TestTheWatcherStopsAfterItsBoundAndStartsAgainWhenTheWindowPasses(t *testing.T) {
	w, sw := watchWorld(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	w.mover.Now = func() time.Time { return now }
	sw.MaxRestarts, sw.Window = 2, time.Hour
	boots := w.siteH.bootCount()
	for i := 0; i < 2; i++ {
		w.siteH.die(testVM)
		sw.Tick(ctx)
		if got := actsOf(sw.Tick(ctx)); got != "restarted;" {
			t.Fatalf("restart %d = %q", i+1, got)
		}
		now = now.Add(time.Minute)
	}
	w.siteH.die(testVM)
	for i := 0; i < 2; i++ {
		sw.Tick(ctx)
		if got := actsOf(sw.Tick(ctx)); got != "gave up;" {
			t.Fatalf("past the bound = %q", got)
		}
	}
	if w.siteH.bootCount() != boots+2 {
		t.Fatalf("%d boots, want 2", w.siteH.bootCount()-boots)
	}
	now = now.Add(2 * time.Hour)
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" {
		t.Fatalf("the first tick after the window = %q: want a fresh sighting", got)
	}
	if got := actsOf(sw.Tick(ctx)); got != "restarted;" {
		t.Fatalf("after the window = %q", got)
	}
}

// Home that cannot act on a placement does not watch.
func TestTheWatcherDoesNothingWhileHomeIsNotReady(t *testing.T) {
	w, sw := watchWorld(t)
	w.siteH.die(testVM)
	w.mover.Ready = func() error { return context.Canceled }
	for i := 0; i < 2; i++ {
		if got := actsOf(sw.Tick(context.Background())); got != "" {
			t.Fatalf("not ready: %q", got)
		}
	}
}

// A computer the site was told to stop (a stop floor at its epoch) is down by
// instruction: said once, never started, never counted, never an alarm, and
// still so after the window has passed.
func TestTheWatcherLeavesAComputerTheSiteWasToldToStop(t *testing.T) {
	w, sw := watchWorld(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	w.mover.Now = func() time.Time { return now }
	p := w.row()
	if err := w.client.Stop(ctx, w.comp, p.Epoch); err != nil {
		t.Fatal(err)
	}
	if st, err := w.client.Status(ctx, w.comp, p.Epoch); err != nil || st.Running || st.StoppedAt != p.Epoch {
		t.Fatalf("status = running %v stopped at %d, %v: want the stop floor %d", st.Running, st.StoppedAt, err, p.Epoch)
	}
	mints := len(w.minter.adms)
	boots := w.siteH.bootCount()
	var seen string
	for i := 0; i < 8; i++ {
		seen += actsOf(sw.Tick(ctx))
	}
	now = now.Add(3 * time.Hour)
	for i := 0; i < 4; i++ {
		seen += actsOf(sw.Tick(ctx))
	}
	if seen != "stopped by instruction;" {
		t.Fatalf("acts = %q: want it said once and nothing else", seen)
	}
	if w.siteH.bootCount() != boots || len(w.minter.adms) != mints {
		t.Fatalf("a computer stopped by instruction: %d boots, %d credentials minted", w.siteH.bootCount()-boots, len(w.minter.adms)-mints)
	}
	sw.mu.Lock()
	spent := len(sw.restarts[testComputer])
	sw.mu.Unlock()
	if spent != 0 {
		t.Fatalf("the bound was spent on a stopped computer: %d", spent)
	}
}

// A restart that fails counts against the bound, and the next act needs two
// fresh looks.
func TestAFailedRestartCountsAndNeedsTwoFreshLooks(t *testing.T) {
	w, sw := watchWorld(t)
	ctx := context.Background()
	w.siteH.die(testVM)
	w.siteH.mu.Lock()
	w.siteH.failBoot = errors.New("no memory")
	w.siteH.mu.Unlock()
	sw.Tick(ctx)
	acts := sw.Tick(ctx)
	if len(acts) != 1 || acts[0].Act != "restart failed" || acts[0].Err == nil {
		t.Fatalf("a failing boot = %q", actsOf(acts))
	}
	sw.mu.Lock()
	spent := len(sw.restarts[testComputer])
	sw.mu.Unlock()
	if spent != 1 {
		t.Fatalf("the failed restart counted %d times, want 1", spent)
	}
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" {
		t.Fatalf("the tick after a failed restart = %q: want a fresh sighting", got)
	}
	w.siteH.mu.Lock()
	w.siteH.failBoot = nil
	w.siteH.mu.Unlock()
	if got := actsOf(sw.Tick(ctx)); got != "restarted;" {
		t.Fatalf("once the site can boot = %q", got)
	}
}

// A site whose controller has a process it does not track (it restarted and
// has not adopted its guests) answers unknown: nothing is started.
func TestTheWatcherDoesNothingForAProcessTheSiteDoesNotTrack(t *testing.T) {
	w, sw := watchWorld(t)
	w.siteH.mu.Lock()
	delete(w.siteH.vms, testVM)
	w.siteH.orphans[testVM] = true
	w.siteH.mu.Unlock()
	boots := w.siteH.bootCount()
	for i := 0; i < 3; i++ {
		if got := actsOf(sw.Tick(context.Background())); got != "" {
			t.Fatalf("tick %d = %q for an untracked running process", i, got)
		}
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("booted beside an untracked process")
	}
}

// An act that holds the computer (a move, an operator's call) is not raced:
// the watcher's restart is refused as busy, nothing boots, and the refusal
// does not count against the bound.
func TestABusyComputerIsNotRestartedAndDoesNotSpendTheBound(t *testing.T) {
	w, sw := watchWorld(t)
	ctx := context.Background()
	sw.MaxRestarts = 1
	w.siteH.die(testVM)
	boots := w.siteH.bootCount()
	if !w.mover.begin(testComputer) {
		t.Fatal("could not hold the computer")
	}
	for i := 0; i < 3; i++ {
		sw.Tick(ctx)
		acts := sw.Tick(ctx)
		if len(acts) != 1 || acts[0].Act != "not restarted" || !errors.Is(acts[0].Err, ErrMoveBusy) {
			t.Fatalf("round %d = %q %v", i, actsOf(acts), acts)
		}
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("booted while another act held the computer")
	}
	w.mover.end(testComputer)
	sw.Tick(ctx)
	if got := actsOf(sw.Tick(ctx)); got != "restarted;" {
		t.Fatalf("once free = %q: the busy refusals spent the bound", got)
	}
}

// A sighting at one placement epoch does not carry to another.
func TestASightingDoesNotCarryAcrossAPlacementEpoch(t *testing.T) {
	w, sw := watchWorld(t)
	ctx := context.Background()
	w.siteH.die(testVM)
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" {
		t.Fatalf("first tick = %q", got)
	}
	sw.mu.Lock()
	sw.seenDown[testComputer] = w.row().Epoch - 1 // as if seen under the placement before
	sw.mu.Unlock()
	boots := w.siteH.bootCount()
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" || w.siteH.bootCount() != boots {
		t.Fatalf("a sighting from another epoch was acted on: %q", got)
	}
}

// Run stops when its context ends, and ticks while it lives.
func TestRunTicksUntilItsContextEnds(t *testing.T) {
	w, sw := watchWorld(t)
	sw.Interval = 20 * time.Millisecond
	w.siteH.die(testVM)
	boots := w.siteH.bootCount()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { sw.Run(ctx); close(done) }()
	deadline := time.Now().Add(20 * time.Second)
	for w.siteH.bootCount() == boots && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Run did not stop")
	}
	if w.siteH.bootCount() != boots+1 {
		t.Fatalf("%d boots from the running watcher, want 1", w.siteH.bootCount()-boots)
	}
}
