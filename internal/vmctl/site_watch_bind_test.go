package vmctl

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station A4 (mission K6): a refresh in place cut by a site restart leaves a
// computer running on its site with no address bound, and nothing retried the
// bind (docs/problems/a-refresh-cut-by-a-site-restart-leaves-the-computer-unbound-2026-12-08.md).
// The failure list, written first:
//
//  a. a computer that runs under its placement epoch with no site_guests row
//     is bound by the watch on its next look, with nothing started;
//  b. a row bound to another VM id (a stale binding) is replaced by the
//     registry's VM id on the next look;
//  c. a computer already bound (this computer, this epoch, this VM id) causes
//     no act: the watch does not write the table every minute;
//  d. nothing is bound while another act holds the computer (a move, a
//     refresh), and nothing is spent: the next look binds;
//  e. a refused bind (the address is held by a live computer) is tried again
//     on each next look, once per look, and binds when the holder is gone;
//  f. nothing is bound for a VM the site reports under another placement
//     epoch, or one it cannot say is running, or one that is down;
//  g. a bind that fails after a refresh in place started the computer is
//     finished by the next look (the drill's case), with no second boot;
//  h. THE REAL PATH: RefreshInPlace with the site's status cut after the
//     start leaves a placed row with no mark, and the next look binds it;
//  i. every deliberate unbind is skipped: a move's hold (the row marked
//     holding or failed, the address released before the stop), a moving or
//     recovering row, a computer at home; a cold move cut at its final bind
//     leaves a moving row that Resume heals, and the watch does not touch it;
//  j. an unreadable binding table is no act and no bind, said once;
//     a refused-as-waiting bind is said once for each reason;
//  k. a row for this computer at an older epoch is rewritten; an epoch bump
//     between the look and the act binds nothing.
//
// The deliberate-unbind paths (all in cold_move.go) and what marks each:
//   holdOnce (a move's hold): the row is marked holding@hold (placed) before
//     the release, the computer's lock is held; a bind failure after a busy
//     refusal is r.stop at hold: failed@hold. The watch skips Stuck != "".
//   RefreshInPlace: the address is released only after the planned stop, so
//     the computer is down (not running: restart's, not the bind's); the lock
//     is held throughout.
//   abandon of a moving row: the row is recovering/moving (state != placed).
//   a stop instruction: the site is down at its stop floor, never running.
//   an epoch bump (any placement write) forgets the older bindings: the site
//     reports an older StartedAtMove, so the watch binds nothing.
//   a cold move's final bind: the row is moving until CompleteMove, which is
//     after the bind; every failure marks it (stopKind) or, on a crash, leaves
//     it moving with no mark (a stuck row for the operator).

// statusFor wraps an endpoint and edits the status it reports.
type statusFor struct {
	MoveEndpoint
	edit func(*EndpointStatus)
}

func (s statusFor) Status(ctx context.Context, c MoveComputer, epoch int64) (EndpointStatus, error) {
	st, err := s.MoveEndpoint.Status(ctx, c, epoch)
	if err == nil && s.edit != nil {
		s.edit(&st)
	}
	return st, err
}

// unbound is a world whose computer runs on node-a with its address unbound.
func unboundWorld(t *testing.T) (*moveWorld, *SiteWatcher) {
	w, sw := watchWorld(t)
	if err := w.store.ReleaseSiteGuests(context.Background(), testComputer); err != nil {
		t.Fatal(err)
	}
	if w.resolves() {
		t.Fatal("setup: the address is still bound")
	}
	return w, sw
}

func TestTheWatchBindsARunningUnboundComputerOnItsNextLook(t *testing.T) { // a
	w, sw := unboundWorld(t)
	boots := w.siteH.bootCount()
	acts := sw.Tick(context.Background())
	if got := actsOf(acts); got != "bound;" {
		t.Fatalf("tick = %q, want bound", got)
	}
	if !w.resolves() {
		t.Fatal("the address is not bound after the look")
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("the bind started the computer")
	}
	if got := actsOf(sw.Tick(context.Background())); got != "" {
		t.Fatalf("a second look = %q, want nothing", got)
	}
}

func TestTheWatchReplacesABindingForAnotherVM(t *testing.T) { // b
	w, sw := unboundWorld(t)
	ctx := context.Background()
	if err := w.store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: "node-a", Address: guestAddr, ComputerID: testComputer, Epoch: w.row().Epoch, VMID: "vm-stale"}); err != nil {
		t.Fatal(err)
	}
	if got := actsOf(sw.Tick(ctx)); got != "bound;" {
		t.Fatalf("tick = %q, want bound", got)
	}
	g, err := w.store.SiteGuestAt(ctx, "node-a", guestAddr)
	if err != nil || g.VMID != testVM || g.ComputerID != testComputer {
		t.Fatalf("binding = %+v, %v: want the registry's VM %s", g, err, testVM)
	}
}

func TestTheWatchLeavesABoundComputerAlone(t *testing.T) { // c
	w, sw := watchWorld(t)
	if !w.resolves() {
		t.Fatal("setup: a moved computer should be bound")
	}
	before, err := w.store.SiteGuestAt(context.Background(), "node-a", guestAddr)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if acts := sw.Tick(context.Background()); len(acts) != 0 {
			t.Fatalf("look %d acted on a bound computer: %s", i, actsOf(acts))
		}
	}
	if after, _ := w.store.SiteGuestAt(context.Background(), "node-a", guestAddr); after != before {
		t.Fatalf("the binding was rewritten: %+v -> %+v", before, after)
	}
}

func TestTheWatchDoesNotBindWhileAnotherActHoldsTheComputer(t *testing.T) { // d
	w, sw := unboundWorld(t)
	ctx := context.Background()
	if !w.mover.begin(testComputer) {
		t.Fatal("could not hold the computer")
	}
	for i := 0; i < 3; i++ {
		acts := sw.Tick(ctx)
		if len(acts) != 1 || acts[0].Act != "bind waits" || !errors.Is(acts[0].Err, ErrMoveBusy) {
			t.Fatalf("look %d = %q %v, want bind waits (busy)", i, actsOf(acts), acts)
		}
		if w.resolves() {
			t.Fatal("bound while another act held the computer")
		}
	}
	w.mover.end(testComputer)
	if got := actsOf(sw.Tick(ctx)); got != "bound;" || !w.resolves() {
		t.Fatalf("once free = %q, bound %v", got, w.resolves())
	}
}

func TestARefusedBindIsTriedOnEachNextLookAndNotInALoop(t *testing.T) { // e
	w, sw := unboundWorld(t)
	ctx := context.Background()
	if _, _, err := w.store.Ensure(ctx, "computer-squat", "node-a"); err != nil {
		t.Fatal(err)
	}
	if err := w.store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: "node-a", Address: guestAddr, ComputerID: "computer-squat", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	w.wrapped["node-a"] = statusFor{MoveEndpoint: w.client, edit: func(*EndpointStatus) { calls++ }}
	for i := 0; i < 3; i++ {
		before := calls
		acts := sw.Tick(ctx)
		if len(acts) != 1 || acts[0].Act != "bind failed" || !errors.Is(acts[0].Err, placement.ErrAddressHeld) {
			t.Fatalf("look %d = %q %v, want bind failed (held)", i, actsOf(acts), acts)
		}
		// One look: the watch's status call, the act's, and the bind's read
		// of the address (already known: no polling).
		if n := calls - before; n != 3 {
			t.Fatalf("look %d made %d status calls: want exactly 3 (look, act, bind read): a bind retried inside one look", i, n)
		}
	}
	if err := w.store.ReleaseSiteGuests(ctx, "computer-squat"); err != nil {
		t.Fatal(err)
	}
	if got := actsOf(sw.Tick(ctx)); got != "bound;" || !w.resolves() {
		t.Fatalf("after the holder left = %q, bound %v", got, w.resolves())
	}
}

func TestTheWatchBindsNothingForAnotherEpochOrAnUnsureOrDownSite(t *testing.T) { // f
	for name, edit := range map[string]func(*EndpointStatus){
		"another placement epoch": func(s *EndpointStatus) { s.StartedAtMove-- },
		"unknown":                 func(s *EndpointStatus) { s.Unknown = true },
		"no guest address yet":    func(s *EndpointStatus) { s.GuestAddress = "" },
	} {
		t.Run(name, func(t *testing.T) {
			w, sw := unboundWorld(t)
			w.wrapped["node-a"] = statusFor{MoveEndpoint: w.client, edit: edit}
			for i := 0; i < 2; i++ {
				for _, a := range sw.Tick(context.Background()) {
					if a.Act == "bound" || a.Act == "bind failed" || a.Act == "bind waits" {
						t.Fatalf("look %d: %s", i, a.Act)
					}
				}
			}
			if w.resolves() {
				t.Fatal("bound on a status that does not say this VM runs under this placement")
			}
		})
	}
	// A VM that is down is the restart's, not the bind's.
	w, sw := unboundWorld(t)
	w.siteH.die(testVM)
	if got := actsOf(sw.Tick(context.Background())); got != "seen down;" || w.resolves() {
		t.Fatalf("a dead computer: %q, bound %v", got, w.resolves())
	}
}

func TestBindInPlaceRefusesAComputerTheSiteDoesNotRunUnderThisEpoch(t *testing.T) { // f at the act
	w, _ := unboundWorld(t)
	ctx := context.Background()
	if _, err := w.mover.BindInPlace(ctx, testComputer, w.row().Epoch+1); !errors.Is(err, ErrRowChanged) {
		t.Fatalf("a stale epoch = %v, want ErrRowChanged", err)
	}
	w.siteH.die(testVM)
	if _, err := w.mover.BindInPlace(ctx, testComputer, w.row().Epoch); !errors.Is(err, ErrSiteNotRunning) {
		t.Fatalf("a computer that is down = %v, want ErrSiteNotRunning", err)
	}
	if w.resolves() {
		t.Fatal("bound a computer that is down")
	}
}

func TestARefreshWhoseBindFailedIsBoundByTheNextLook(t *testing.T) { // g
	w, sw := watchWorld(t)
	ctx := context.Background()
	if err := w.store.ReleaseSiteGuests(ctx, testComputer); err != nil {
		t.Fatal(err)
	}
	// The site's controller restarted after the start: home's bind cannot read
	// the status. The start went through.
	cut := &statusCut{MoveEndpoint: w.client}
	w.wrapped["node-a"] = cut
	// A restart in place of a dead computer is the same shape as a refresh's
	// start followed by a bind: the start happens, then the bind fails.
	w.siteH.die(testVM)
	cut.after = true
	if _, err := w.mover.RestartInPlace(ctx, testComputer, w.row().Epoch); err == nil {
		t.Fatal("the bind should have failed")
	}
	if !w.siteRunning() || w.resolves() {
		t.Fatalf("setup: running %v, bound %v; want running and unbound", w.siteRunning(), w.resolves())
	}
	cut.fail = false
	boots := w.siteH.bootCount()
	if got := actsOf(sw.Tick(ctx)); got != "bound;" || !w.resolves() {
		t.Fatalf("next look = %q, bound %v", got, w.resolves())
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("the next look booted the computer again")
	}
}

// statusCut fails Status once Start has returned, as a site whose controller
// restarted between the start and the bind does.
type statusCut struct {
	MoveEndpoint
	after bool
	fail  bool
}

func (s *statusCut) Start(ctx context.Context, spec StartSpec) error {
	err := s.MoveEndpoint.Start(ctx, spec)
	if s.after {
		s.fail = true
	}
	return err
}

func (s *statusCut) Status(ctx context.Context, c MoveComputer, epoch int64) (EndpointStatus, error) {
	if s.fail {
		return EndpointStatus{}, errors.New("connection refused")
	}
	return s.MoveEndpoint.Status(ctx, c, epoch)
}

// ---- h: the real path -------------------------------------------------------

func TestARefreshInPlaceCutAfterItsStartLeavesAnUnmarkedRowTheWatchBinds(t *testing.T) {
	w := refreshWorld(t)
	ctx := context.Background()
	sw := &SiteWatcher{Mover: w.mover}
	cut := &statusCut{MoveEndpoint: w.client, after: true}
	w.wrapped["node-a"] = cut
	_, err := w.mover.RefreshInPlace(ctx, testComputer, w.row().Epoch, false)
	if err == nil || !cut.fail {
		t.Fatalf("the refresh should have been cut after its start: %v (cut %v)", err, cut.fail)
	}
	row := w.row()
	if row.State != placement.StatePlaced || row.Stuck != "" || row.SiteID != "node-a" {
		t.Fatalf("the cut refresh left %+v: want placed on node-a with no mark", row)
	}
	if !w.siteRunning() || w.resolves() {
		t.Fatalf("setup: running %v, bound %v", w.siteRunning(), w.resolves())
	}
	cut.fail, cut.after = false, false
	sw.tried = map[string]string{} // the refresh's own bookkeeping is not under test
	boots := w.siteH.bootCount()
	acts := actsOf(sw.Tick(ctx))
	if !strings.Contains(acts, "bound;") || !w.resolves() {
		t.Fatalf("next look = %q, bound %v", acts, w.resolves())
	}
	if w.siteH.bootCount() != boots {
		t.Fatal("the bind booted the computer")
	}
}

// ---- i: deliberate unbinds ---------------------------------------------------

func TestTheWatchNeverUndoesADeliberateUnbind(t *testing.T) {
	ctx := context.Background()
	for name, mark := range map[string]string{
		"a move's hold":        placement.StuckMark(placement.StuckHolding, StepHold),
		"a hold that failed":   placement.StuckMark(placement.StuckFailed, StepHold),
		"an address held":      placement.StuckMark(placement.StuckAddressHeld, StepBind),
		"an abandon under way": placement.StuckMark(placement.StuckAbandoning, "stop"),
	} {
		t.Run(name, func(t *testing.T) {
			w, sw := unboundWorld(t)
			row := w.row()
			if err := w.store.SetStuck(ctx, testComputer, row.Epoch, placement.StatePlaced, mark); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 3; i++ {
				if acts := sw.Tick(ctx); len(acts) != 0 {
					t.Fatalf("look %d acted on a marked row: %s", i, actsOf(acts))
				}
			}
			if w.resolves() {
				t.Fatal("the watch rebound a computer a move had deliberately released")
			}
			// The act's own refusal, were it asked directly.
			if _, err := w.mover.BindInPlace(ctx, testComputer, row.Epoch); !errors.Is(err, ErrNothingToDo) {
				t.Fatalf("BindInPlace on a marked row = %v, want ErrNothingToDo", err)
			}
		})
	}
	t.Run("a computer at home", func(t *testing.T) {
		w, sw := watchWorld(t)
		if _, err := w.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch}); err != nil {
			t.Fatal(err)
		}
		if acts := sw.Tick(ctx); len(acts) != 0 || w.resolves() {
			t.Fatalf("acted on a computer at home: %s", actsOf(acts))
		}
	})
}

// A cold move binds the target's address twice: right after the target's
// start (startTarget, before it is healthy) and again at StepBind. A bind
// that fails at either leaves a MOVING row with a mark (stopKind), which is
// not the watch's: the watch lists only placed rows. Resume (the operator's
// act) finishes the move. A crash leaves the moving row with no mark, which
// the stuck-row health count reports; also not the watch's.
func TestAColdMoveWhoseBindWasCutIsHealedByResumeNotByTheWatch(t *testing.T) {
	ctx := context.Background()
	for name, setup := range map[string]struct {
		step string
		cut  func(w *moveWorld, cut *statusCut)
	}{
		"the final bind": {StepBind, func(w *moveWorld, cut *statusCut) {
			w.mover.hook = func(s string) error {
				if s == StepVerify {
					cut.fail = true // the site's controller restarts between verify and bind
				}
				return nil
			}
		}},
		"the bind right after the start": {StepStart, func(w *moveWorld, cut *statusCut) { cut.after = true }},
	} {
		t.Run(name, func(t *testing.T) {
			w := newMoveWorld(t)
			w.tape.head = "h"
			sw := &SiteWatcher{Mover: w.mover}
			cut := &statusCut{MoveEndpoint: w.client}
			w.wrapped["node-a"] = cut
			setup.cut(w, cut)
			_, err := w.move()
			w.failedAt(setup.step, err)
			w.mover.hook = nil
			row := w.row()
			if row.State != placement.StateMoving || row.Stuck == "" {
				t.Fatalf("a cut bind left %+v: want moving with a mark", row)
			}
			cut.fail, cut.after = false, false
			if acts := sw.Tick(ctx); len(acts) != 0 {
				t.Fatalf("the watch acted on a moving row: %s", actsOf(acts))
			}
			if _, err := w.mover.Resume(ctx, testComputer, row.Epoch, MoveRequest{}); err != nil {
				t.Fatalf("resume: %v", err)
			}
			if q := w.row(); q.State != placement.StatePlaced || q.SiteID != "node-a" || q.Stuck != "" || !w.resolves() {
				t.Fatalf("after resume %+v, bound %v", q, w.resolves())
			}
		})
	}
}

func TestAColdMoveCrashedBeforeItsFinalBindIsNotTheWatchs(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	w.tape.head = "h"
	sw := &SiteWatcher{Mover: w.mover}
	w.mover.hook = func(s string) error {
		if s == StepVerify {
			return errCrashed
		}
		return nil
	}
	_, _ = w.move()
	w.mover.hook = nil
	if r := w.row(); r.State != placement.StateMoving {
		t.Fatalf("row = %+v", r)
	}
	if acts := sw.Tick(ctx); len(acts) != 0 {
		t.Fatalf("the watch acted on a crashed move: %s", actsOf(acts))
	}
}

// ---- j: logs and unreadable tables --------------------------------------------

func TestAnUnreadableBindingTableIsNoActAndSaidOnce(t *testing.T) {
	w, sw := unboundWorld(t)
	ctx := context.Background()
	var lines []string
	w.mover.Logf = func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }
	if _, err := w.db.ExecContext(ctx, `ALTER TABLE site_guests RENAME TO site_guests_away`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if acts := sw.Tick(ctx); len(acts) != 0 {
			t.Fatalf("look %d acted on an unreadable table: %s", i, actsOf(acts))
		}
	}
	if _, err := w.db.ExecContext(ctx, `ALTER TABLE site_guests_away RENAME TO site_guests`); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, l := range lines {
		if strings.Contains(l, "cannot be read, nothing done") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("said %d times in 3 looks, want once: %q", n, lines)
	}
	if got := actsOf(sw.Tick(ctx)); got != "bound;" || !w.resolves() {
		t.Fatalf("once readable = %q, bound %v", got, w.resolves())
	}
}

func TestABindThatWaitsIsSaidOnceForEachReason(t *testing.T) {
	w, sw := unboundWorld(t)
	ctx := context.Background()
	var lines []string
	w.mover.Logf = func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }
	if !w.mover.begin(testComputer) {
		t.Fatal("could not hold the computer")
	}
	for i := 0; i < 3; i++ {
		sw.Tick(ctx)
	}
	w.mover.end(testComputer)
	n := 0
	for _, l := range lines {
		if strings.Contains(l, "the bind waits") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("said %d times in 3 looks, want once: %q", n, lines)
	}
}

// ---- k: epochs ----------------------------------------------------------------

func TestARowForThisComputerAtAnOlderEpochIsRewritten(t *testing.T) {
	w, sw := watchWorld(t)
	ctx := context.Background()
	if _, err := w.db.ExecContext(ctx, `UPDATE site_guests SET epoch = epoch - 1 WHERE computer_id = ?`, testComputer); err != nil {
		t.Fatal(err)
	}
	if got := actsOf(sw.Tick(ctx)); got != "bound;" {
		t.Fatalf("tick = %q, want bound", got)
	}
	g, err := w.store.SiteGuestAt(ctx, "node-a", guestAddr)
	if err != nil || g.Epoch != w.row().Epoch {
		t.Fatalf("binding = %+v, %v: want rewritten at epoch %d", g, err, w.row().Epoch)
	}
}

func TestAnEpochBumpBetweenTheLookAndTheActBindsNothing(t *testing.T) {
	w, sw := unboundWorld(t)
	ctx := context.Background()
	bumped := false
	w.wrapped["node-a"] = statusFor{MoveEndpoint: w.client, edit: func(*EndpointStatus) {
		if !bumped { // after the watch's own look, before the act's
			bumped = true
			if _, err := w.db.ExecContext(ctx, `UPDATE placements SET epoch = epoch + 1 WHERE computer_id = ?`, testComputer); err != nil {
				t.Error(err)
			}
		}
	}}
	acts := sw.Tick(ctx)
	if len(acts) != 1 || acts[0].Act != "bind waits" || !errors.Is(acts[0].Err, ErrRowChanged) {
		t.Fatalf("tick = %q %v, want bind waits (row changed)", actsOf(acts), acts)
	}
	if w.resolves() {
		t.Fatal("bound across an epoch bump")
	}
}

func (s *statusCut) StopIfUnwritable(ctx context.Context, c MoveComputer, placementEpoch, bootEpoch int64) error {
	return s.MoveEndpoint.(restartStopper).StopIfUnwritable(ctx, c, placementEpoch, bootEpoch)
}

func (s *statusCut) StopForRestart(ctx context.Context, c MoveComputer, placementEpoch, bootEpoch int64, target string, allowBusy bool) error {
	return s.MoveEndpoint.(restartStopper).StopForRestart(ctx, c, placementEpoch, bootEpoch, target, allowBusy)
}
