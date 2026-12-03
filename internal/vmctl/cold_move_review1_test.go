package vmctl

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// Station M5, review round 1. Both seats sent the change back. The principle
// behind most of what follows: "not known to be running" is never "stopped",
// and the credential fence does not stop a VM from writing its local image.
// The failure list, by the numbers of the review:
//
//	1  a rollback restarts the source only after the target site CONFIRMS it is
//	   down and the gateway acknowledges the epoch; else the move is stuck;
//	   boot recovery never rolls back on an unreachable or booting target
//	2  a site vmctl restart orphans nothing: a VM it cannot prove down is a 409,
//	   a recorded survivor is re-adopted or killed, a start is idempotent
//	3  the rollback's write is guarded like the completion's, in both orders
//	4  the role fails closed (site_mode_test.go: TestTheRoleFailsClosed)
//	5  nothing is adopted or booted at start without an instruction
//	6  home as target boots only the verified image of this epoch, only by the
//	   mover; the image install is crash safe
//	7  completing forward re-verifies the target's image; the target is read
//	   before the source
//	8  the quiesce settles on two equal samples of image and tape head
//	9  an instruction issued before the site started is refused; a state write
//	   that fails fails the operation
//	10 no redirects
//	11 start and stop on a VM are serialized
//	12 a VM id is bound to its computer; a move id is a base name
//	13 a move to where it is, or to an unknown site, changes nothing
//	14 a start is recorded only when it happened; a chunk is durable before it counts
//	15 a legacy moving row is surfaced; a supersede failure is in the receipt
//	16 a start needs both credentials

// wrapEndpoint injects faults into one endpoint.
type wrapEndpoint struct {
	MoveEndpoint
	// onStop runs before a Stop is passed on; afterStart runs after a Start
	// succeeded and may turn it into an error; stops counts the Stops.
	onStop                                                  func()
	afterStart                                              func() error
	stops                                                   int
	statusErr, stopErr, supersedeErr, writeErr, checksumErr error
	statusFn                                                func(EndpointStatus) EndpointStatus
}

func (w *wrapEndpoint) Status(ctx context.Context, c MoveComputer, e int64) (EndpointStatus, error) {
	if w.statusErr != nil {
		return EndpointStatus{}, w.statusErr
	}
	st, err := w.MoveEndpoint.Status(ctx, c, e)
	if w.statusFn != nil {
		st = w.statusFn(st)
	}
	return st, err
}
func (w *wrapEndpoint) Start(ctx context.Context, spec StartSpec) error {
	if err := w.MoveEndpoint.Start(ctx, spec); err != nil {
		return err
	}
	if w.afterStart != nil {
		return w.afterStart()
	}
	return nil
}
func (w *wrapEndpoint) Stop(ctx context.Context, c MoveComputer, e int64) error {
	w.stops++
	if w.onStop != nil {
		w.onStop()
	}
	if w.stopErr != nil {
		return w.stopErr
	}
	return w.MoveEndpoint.Stop(ctx, c, e)
}
func (w *wrapEndpoint) Supersede(ctx context.Context, c MoveComputer, e int64) error {
	if w.supersedeErr != nil {
		return w.supersedeErr
	}
	return w.MoveEndpoint.Supersede(ctx, c, e)
}
func (w *wrapEndpoint) WriteChunk(ctx context.Context, c MoveComputer, e, size, off int64, d []byte, hole bool, n int64) error {
	if w.writeErr != nil {
		return w.writeErr
	}
	return w.MoveEndpoint.WriteChunk(ctx, c, e, size, off, d, hole, n)
}
func (w *wrapEndpoint) Checksum(ctx context.Context, c MoveComputer, e int64) (string, error) {
	if w.checksumErr != nil {
		return "", w.checksumErr
	}
	return w.MoveEndpoint.Checksum(ctx, c, e)
}

func (w *moveWorld) wrap(site string, base MoveEndpoint) *wrapEndpoint {
	we := &wrapEndpoint{MoveEndpoint: base}
	w.wrapped[site] = we
	return we
}

func (w *moveWorld) homeStarts() int {
	w.home.mu.Lock()
	defer w.home.mu.Unlock()
	return w.home.starts
}

func crashAt(step string) func(string) error {
	return func(s string) error {
		if s == step {
			return errCrashed
		}
		return nil
	}
}

// ---- 1: the rollback barrier ---------------------------------------------------

func TestRollbackNeverRestartsTheSourceWhileTheTargetIsNotConfirmedDown(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	w.wrap("node-a", w.client).stopErr = errors.New("the site does not answer")
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) || !f.Stuck || f.RolledBack {
		t.Fatalf("err = %v, want stuck", err)
	}
	if p := w.row(); p.State != placement.StateMoving || p.Epoch != 2 || p.TargetSiteID != "node-a" {
		t.Fatalf("row = %+v, want still moving at epoch 2 (the proxy keeps holding)", p)
	}
	if w.homeStarts() != 0 || w.homeRunning() {
		t.Fatal("the source was restarted although the target was not confirmed down")
	}
	rc, _, _ := w.mover.Receipts.Load(testComputer)
	if rc.Outcome != "stuck" || !strings.Contains(rc.Error, "not confirmed down") {
		t.Fatalf("receipt = %+v", rc)
	}
	// The site answers again: the move is finished from the row.
	delete(w.wrapped, "node-a")
	if err := w.newMover().RecoverOnBoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != placement.HomeSiteID || p.Epoch != 3 || w.homeStarts() != 1 {
		t.Fatalf("after recovery row = %+v, starts %d", p, w.homeStarts())
	}
}

func TestRollbackWaitsForTheGatewayToAcknowledgeBeforeTheSourceRuns(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	w.mover.hook = func(step string) error {
		if step == StepRouteLag {
			w.fh.pushStatus = http.StatusServiceUnavailable
		}
		return nil
	}
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) || !f.Stuck || !strings.Contains(err.Error(), "NOT restarted") {
		t.Fatalf("err = %v, want stuck with the source not restarted", err)
	}
	if w.homeStarts() != 0 {
		t.Fatal("the source was restarted without the gateway's acknowledgement")
	}
	rc, _, _ := w.mover.Receipts.Load(testComputer)
	if rc.Outcome != "stuck" || rc.EpochFinal != 3 {
		t.Fatalf("receipt = %+v", rc)
	}
}

func TestBootRecoveryNeverRollsBackOnATargetItCannotReadOrThatIsStillBooting(t *testing.T) {
	for name, fault := range map[string]func(*wrapEndpoint){
		"unreachable": func(we *wrapEndpoint) { we.statusErr = errors.New("connection refused") },
		"booting": func(we *wrapEndpoint) {
			we.statusFn = func(st EndpointStatus) EndpointStatus {
				st.Running, st.Healthy, st.StartedAtMove = true, false, 2
				return st
			}
		},
		"cannot say": func(we *wrapEndpoint) {
			we.statusFn = func(st EndpointStatus) EndpointStatus { st.Unknown = true; return st }
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newMoveWorld(t)
			w.mover.hook = crashAt(StepMarkMoving)
			if _, err := w.move(); !errors.Is(err, errCrashed) {
				t.Fatal(err)
			}
			fault(w.wrap("node-a", w.client))
			m := w.newMover()
			m.RecoverDeadline = 50 * time.Millisecond
			if err := m.RecoverOnBoot(context.Background()); err == nil {
				t.Fatal("boot recovery gave an answer about a target it could not read")
			}
			if p := w.row(); p.State != placement.StateMoving || p.Epoch != 2 {
				t.Fatalf("row = %+v, want still moving", p)
			}
			if w.homeStarts() != 0 || w.homeRunning() {
				t.Fatal("the source was restarted on a guess")
			}
			if rc, _, _ := m.Receipts.Load(testComputer); rc.Outcome != "stuck" {
				t.Fatalf("receipt outcome = %q, want stuck", rc.Outcome)
			}
		})
	}
}

// ---- 3: the rollback's write is guarded, in both orders --------------------------

func TestRollbackAndCompletionRacingOnOneRowOnlyOneCommits(t *testing.T) {
	ctx := context.Background()
	moving := func(t *testing.T) *moveWorld {
		w := newMoveWorld(t)
		if _, err := w.store.Move(ctx, testComputer, 1, placement.HomeSiteID, placement.StateMoving, "node-a", "move:x"); err != nil {
			t.Fatal(err)
		}
		return w
	}
	t.Run("completion first, then rollback", func(t *testing.T) {
		w := moving(t)
		if _, err := w.store.CompleteMove(ctx, testComputer, 2, "node-a", "done"); err != nil {
			t.Fatal(err)
		}
		if _, err := w.store.Rollback(ctx, testComputer, 2, placement.HomeSiteID, "node-a", "move:x rolled back", ""); !errors.Is(err, placement.ErrStale) {
			t.Fatalf("a rollback after a committed completion = %v, want ErrStale", err)
		}
		if p := w.row(); p.SiteID != "node-a" || p.State != placement.StatePlaced || p.Epoch != 2 {
			t.Fatalf("the completion was overwritten: %+v", p)
		}
		// The same through the fenced entry the mover uses.
		if _, err := RollbackEpochFenced(ctx, w.store, w.fence, testComputer, 2, placement.HomeSiteID, "node-a", "move:x rolled back", ""); !errors.Is(err, placement.ErrStale) {
			t.Fatalf("fenced rollback after completion = %v", err)
		}
	})
	t.Run("rollback first, then completion", func(t *testing.T) {
		w := moving(t)
		if _, err := w.store.Rollback(ctx, testComputer, 2, placement.HomeSiteID, "node-a", "move:x rolled back", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := w.store.CompleteMove(ctx, testComputer, 2, "node-a", "done"); !errors.Is(err, placement.ErrStale) {
			t.Fatalf("a completion after a rollback = %v, want ErrStale", err)
		}
		if p := w.row(); p.SiteID != placement.HomeSiteID || p.State != placement.StatePlaced || p.Epoch != 3 {
			t.Fatalf("row = %+v", p)
		}
		// Repeating the rollback is the same answer, not a second bump.
		if p, err := w.store.Rollback(ctx, testComputer, 2, placement.HomeSiteID, "node-a", "move:x rolled back", ""); err != nil || p.Epoch != 3 {
			t.Fatalf("repeated rollback = %+v %v", p, err)
		}
	})
	t.Run("a rollback of another target or epoch writes nothing", func(t *testing.T) {
		w := moving(t)
		for _, tc := range []struct {
			epoch  int64
			target string
		}{{1, "node-a"}, {3, "node-a"}, {2, "node-c"}} {
			if _, err := w.store.Rollback(ctx, testComputer, tc.epoch, placement.HomeSiteID, tc.target, "r", ""); !errors.Is(err, placement.ErrStale) {
				t.Errorf("rollback at %d to %s = %v, want ErrStale", tc.epoch, tc.target, err)
			}
		}
		if p := w.row(); p.State != placement.StateMoving || p.Epoch != 2 {
			t.Fatalf("row = %+v", p)
		}
	})
}

func TestARollbackAfterACompletionWonTheRaceRestartsNothing(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	w.mover.hook = func(step string) error {
		if step == StepCopy { // another writer completes the move under this one
			if _, err := w.store.CompleteMove(context.Background(), testComputer, 2, "node-a", "move:other done"); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) || !f.Stuck {
		t.Fatalf("err = %v", err)
	}
	if p := w.row(); p.SiteID != "node-a" || p.State != placement.StatePlaced || p.Epoch != 2 {
		t.Fatalf("the completed row was overwritten: %+v", p)
	}
	if w.homeStarts() != 0 {
		t.Fatal("the source was restarted under a completed move")
	}
}

// ---- 7: forward completion re-verifies; the target is read before the source -----

func TestCompletingForwardChecksTheTargetsImageNotJustThatItRuns(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = crashAt(StepStart)
	if _, err := w.move(); !errors.Is(err, errCrashed) {
		t.Fatal(err)
	}
	// The site's image is not the one the source sent (a stale or partial one
	// verified for this epoch under another content).
	if err := writeJSONAtomic(filepath.Join(w.dir, "site", testVM, verifiedMeta), verifiedState{Epoch: 2, Size: 9<<20 + 123, SHA256: strings.Repeat("ab", 32)}); err != nil {
		t.Fatal(err)
	}
	var failure *MoveFailure
	if err := w.newMover().RecoverOnBoot(context.Background()); !errors.As(err, &failure) || !failure.RolledBack {
		t.Fatalf("boot recovery = %v, want a rolled-back failure", err)
	}
	p := w.row()
	if p.SiteID != placement.HomeSiteID || p.State != placement.StatePlaced || p.Epoch != 3 {
		t.Fatalf("row = %+v, want rolled back: the target ran the wrong image", p)
	}
	if w.siteRunning() || !w.homeRunning() {
		t.Fatal("not one owner after the rollback")
	}
}

func TestAHealthyTargetIsNotUndoneBecauseTheSourceOrTheJournalIsLost(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = crashAt(StepStart)
	if _, err := w.move(); !errors.Is(err, errCrashed) {
		t.Fatal(err)
	}
	_ = os.RemoveAll(filepath.Join(w.dir, "receipts")) // the journal is lost
	we := w.wrap(placement.HomeSiteID, w.home)
	we.checksumErr, we.statusErr = errors.New("source unreachable"), errors.New("source unreachable")
	rc, err := w.newMover().Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a"})
	if err != nil {
		t.Fatalf("resume with the source unreadable = %v", err)
	}
	if p := w.row(); p.SiteID != "node-a" || p.State != placement.StatePlaced || !w.siteRunning() {
		t.Fatalf("row = %+v", p)
	}
	if len(rc.Warnings) == 0 || !strings.Contains(strings.Join(rc.Warnings, " "), "could not be read") {
		t.Fatalf("the unread source is not in the receipt: %+v", rc.Warnings)
	}
}

// ---- 8: settle -----------------------------------------------------------------

func TestTheQuiesceSettlesOnTwoEqualSamplesOfTheTapeHead(t *testing.T) {
	w := newMoveWorld(t)
	heads := []string{"h1", "h2", "h2", "h2", "h2", "h2", "h2"}
	w.tape.next = func(n int) string {
		if n > len(heads) {
			n = len(heads)
		}
		return heads[n-1]
	}
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	if rc.HeadBefore != "h2" {
		t.Fatalf("head before = %q, want the settled h2", rc.HeadBefore)
	}
}

func TestAHeadThatNeverSettlesRefusesTheMoveAndRestartsTheSource(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.next = func(n int) string { return fmt.Sprintf("h%d", n) }
	_, err := w.move()
	if err == nil || !strings.Contains(err.Error(), "did not settle") {
		t.Fatalf("err = %v", err)
	}
	if p := w.row(); p.State != placement.StatePlaced || p.Epoch != 1 || p.SiteID != placement.HomeSiteID {
		t.Fatalf("row = %+v, want untouched", p)
	}
	if w.homeStarts() != 1 {
		t.Fatalf("the quiesced source was not restarted (starts %d)", w.homeStarts())
	}
}

// ---- 13, 15 ---------------------------------------------------------------------

func TestAMoveToWhereItIsOrToAnUnknownSiteChangesNothing(t *testing.T) {
	w := newMoveWorld(t)
	if _, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.HomeSiteID}); !errors.Is(err, ErrAlreadyPlaced) {
		t.Fatalf("a self-move = %v, want ErrAlreadyPlaced", err)
	}
	_, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-nowhere"})
	if !errors.Is(err, ErrPreflight) {
		t.Fatalf("a move to an unknown site = %v, want ErrPreflight", err)
	}
	if p := w.row(); p.Epoch != 1 || p.State != placement.StatePlaced || !w.homeRunning() {
		t.Fatalf("a refused move changed something: %+v running %v", p, w.homeRunning())
	}
}

func TestALegacyMovingRowWithNoTargetIsSurfacedNotSkipped(t *testing.T) {
	w := newMoveWorld(t)
	if _, err := w.store.Move(context.Background(), testComputer, 1, placement.HomeSiteID, placement.StateMoving, "", "old"); err != nil {
		t.Fatal(err)
	}
	var logged []string
	m := w.newMover()
	m.Logf = func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }
	if err := m.RecoverOnBoot(context.Background()); err == nil {
		t.Fatal("boot recovery passed over a moving row with no target")
	}
	if len(logged) == 0 || !strings.Contains(logged[0], "no target") {
		t.Fatalf("log = %v", logged)
	}
	if rc, ok, _ := m.Receipts.Load(testComputer); !ok || rc.Outcome != "stuck" {
		t.Fatalf("receipt = %+v", rc)
	}
	if _, err := w.move(); err == nil || errors.Is(err, ErrMoveInFlight) {
		t.Fatalf("a move over a legacy row = %v, want a typed refusal that says why", err)
	}
}

func TestASupersedeThatFailsIsInTheReceiptAndTheMoveStaysDone(t *testing.T) {
	w := newMoveWorld(t)
	w.wrap(placement.HomeSiteID, w.home).supersedeErr = errors.New("read-only filesystem")
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	if rc.Outcome != "moved" || len(rc.Warnings) != 1 || !strings.Contains(rc.Warnings[0], "not marked superseded") {
		t.Fatalf("receipt = %+v", rc)
	}
}

func TestSupersedeStampsTheEpochOfTheMoveThatLeftTheImageBehind(t *testing.T) {
	w := newMoveWorld(t)
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.HomeSiteID}); err != nil {
		t.Fatal(err)
	}
	// The site's copy, left by the move back at epoch 3, is superseded at 3;
	// home's first copy (superseded at 2) is kept beside it.
	if info, _ := w.site.images.Info(testVM); !info.Superseded || info.SupersededAtEpoch != 3 {
		t.Fatalf("site image = %+v", info)
	}
	if _, err := os.Stat(filepath.Join(w.dir, "home", testVM, "data.img.superseded-2")); err != nil {
		t.Fatal(err)
	}
}

// ---- failure of a write mid-copy (disk full) rolls back --------------------------

func TestADiskFullMidCopyRollsBackToTheSource(t *testing.T) {
	w := newMoveWorld(t)
	w.wrap("node-a", w.client).writeErr = errors.New("site answered 409: no space left on device")
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) || !f.RolledBack || f.Step != StepCopy {
		t.Fatalf("err = %v", err)
	}
	if p := w.row(); p.SiteID != placement.HomeSiteID || p.State != placement.StatePlaced || p.Epoch != 3 || !w.homeRunning() || w.siteRunning() {
		t.Fatalf("row = %+v", p)
	}
}

// ---- 2: the site's restart orphans nothing -------------------------------------

func (f *siteFixture) imageFor(vmID string, epoch int64) {
	f.t.Helper()
	const sum = "88d4266fd4e6338d13b845fcf289579d209c897823b9217da3e161936f031589" // sha256("abcd")
	if err := f.ctl.images.WriteChunk(vmID, epoch, 4, 0, []byte("abcd"), false, 0); err != nil {
		f.t.Fatal(err)
	}
	if err := f.ctl.images.Finish(vmID, epoch, 4, sum); err != nil {
		f.t.Fatal(err)
	}
}

func (f *siteFixture) do(op, method, path, body string, epoch int64) (int, string) {
	return f.call(method, path, body, f.signed(op, "c1", epoch, "node-a", body))
}

func TestASiteNeverTakesAVMItCannotSeeForStopped(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.host.orphans["vm1"] = true // a survivor of a restart: in the process table, not in the manager's
	const vm = `{"vm_id":"vm1"}`
	for name, call := range map[string]func() (int, string){
		"quiesce":  func() (int, string) { return f.do("quiesce", "POST", "/internal/site/quiesce", vm, 2) },
		"checksum": func() (int, string) { return f.do("checksum", "POST", "/internal/site/checksum", vm, 2) },
		"read": func() (int, string) {
			return f.do("image_read", "GET", "/internal/site/image/read?vm_id=vm1&offset=0&length=4", "", 2)
		},
		"write": func() (int, string) {
			return f.do("image_write", "PUT", "/internal/site/image/write?vm_id=vm1&offset=0&size=4", "abcd", 2)
		},
		"supersede": func() (int, string) { return f.do("supersede", "POST", "/internal/site/supersede", vm, 2) },
		"start":     func() (int, string) { return f.do("start", "POST", "/internal/site/start", startBody, 2) },
	} {
		if status, body := call(); status != http.StatusConflict {
			t.Errorf("%s with a survivor running = %d %s, want 409", name, status, body)
		}
	}
	if f.host.bootCount() != 0 {
		t.Fatal("a second VM was booted over a survivor")
	}
	// Status says it runs; and says so when the process table cannot be read.
	_, body := f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2)
	if !strings.Contains(body, `"running":true`) {
		t.Fatalf("status = %s", body)
	}
	f.host.orphans = map[string]bool{}
	f.host.liveErr = errors.New("/proc unreadable")
	if status, _ := f.do("checksum", "POST", "/internal/site/checksum", vm, 2); status != http.StatusConflict {
		t.Fatalf("checksum with an unreadable process table = %d, want 409", status)
	}
	_, body = f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2)
	if !strings.Contains(body, `"unknown":true`) {
		t.Fatalf("status with an unreadable process table = %s", body)
	}
	if status, _ := f.do("stop", "POST", "/internal/site/stop", vm, 2); status != http.StatusConflict {
		t.Fatalf("stop that cannot prove the VM down = %d, want 409", status)
	}
}

func TestStopKillsASurvivorConfirmsItAndForbidsAnyStartAtThatEpoch(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.host.orphans["vm1"] = true
	const vm = `{"vm_id":"vm1"}`
	if status, body := f.do("stop", "POST", "/internal/site/stop", vm, 2); status != http.StatusOK {
		t.Fatalf("stop = %d %s", status, body)
	}
	if len(f.host.orphans) != 0 {
		t.Fatal("the survivor was not killed")
	}
	if status, _ := f.do("start", "POST", "/internal/site/start", startBody, 2); status != http.StatusConflict {
		t.Fatalf("a start at the stopped epoch = %d, want 409", status)
	}
	// A later move (a higher epoch) is not blocked by it.
	f.imageFor("vm1", 3)
	body3 := strings.Replace(startBody, `"placement_epoch":2`, `"placement_epoch":3`, 1)
	if status, b := f.do("start", "POST", "/internal/site/start", body3, 3); status != http.StatusOK {
		t.Fatalf("start at a higher epoch = %d %s", status, b)
	}
	if f.host.bootCount() != 1 {
		t.Fatalf("boots = %d", f.host.bootCount())
	}
	// Idempotent by (computer, epoch): again at 3 boots nothing.
	if status, _ := f.do("start", "POST", "/internal/site/start", body3, 3); status != http.StatusOK || f.host.bootCount() != 1 {
		t.Fatalf("a second start at the same epoch = %d, boots %d", status, f.host.bootCount())
	}
}

func TestSiteReconcileReadoptsWhatItStartedAndNeverKillsWhatItCannotAdopt(t *testing.T) {
	f := newSiteFixture(t)
	f.ctl.st.VMs["vm-ours"] = &siteVMRecord{ComputerID: "c1", VMID: "vm-ours", PlacementEpoch: 2, BootEpoch: 5, HostURL: "http://x", Phase: "running"}
	f.host.orphans["vm-ours"], f.host.orphans["vm-stranger"] = true, true
	lines := strings.Join(f.ctl.Reconcile(), "\n")
	if len(f.host.reattach) != 1 || f.host.reattach[0] != "vm-ours" || f.host.GetVM("vm-ours") == nil {
		t.Fatalf("reattached %v:\n%s", f.host.reattach, lines)
	}
	if !f.host.orphans["vm-stranger"] || !strings.Contains(lines, "vm-stranger") || !strings.Contains(lines, "unproven") {
		t.Fatalf("a stranger was touched or not reported:\n%s", lines)
	}
	if len(f.host.reaped) != 0 || f.host.bootCount() != 0 {
		t.Fatalf("reconcile killed %v or booted %d", f.host.reaped, f.host.bootCount())
	}
}

func TestAStateWriteThatFailsFailsTheOperation(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.ctl.cfg.StateFile = filepath.Join(t.TempDir(), "no-such-dir", "state.json")
	if status, body := f.do("start", "POST", "/internal/site/start", startBody, 2); status == http.StatusOK {
		t.Fatalf("a start went ahead although the site could not save its state: %s", body)
	}
	if f.host.bootCount() != 0 {
		t.Fatal("booted without a saved record")
	}
}

func TestAnInstructionIssuedBeforeTheSiteStartedIsRefused(t *testing.T) {
	f := newSiteFixture(t)
	f.ctl.cfg.Verifier.NotBefore = time.Now().Add(-time.Minute)
	old := NewInstructionSigner(f.signer.key)
	old.now = func() time.Time { return time.Now().Add(-50 * time.Second) }
	if status, _ := f.call("GET", "/internal/site/status?vm_id=vm1", "", func(r *http.Request) {
		_ = old.Sign(r, "status", "c1", 2, "node-a", nil)
	}); status != http.StatusUnauthorized {
		t.Fatalf("an instruction from before the start = %d, want 401", status)
	}
	if status, _ := f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2); status != http.StatusOK {
		t.Fatalf("a fresh instruction = %d", status)
	}
}

func TestAVMIdIsBoundToTheFirstComputerThatUsesIt(t *testing.T) {
	f := newSiteFixture(t)
	if status, _ := f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2); status != http.StatusOK {
		t.Fatalf("first use = %d", status)
	}
	if status, _ := f.call("GET", "/internal/site/status?vm_id=vm1", "", f.signed("status", "c2", 2, "node-a", "")); status != http.StatusForbidden {
		t.Fatalf("another computer naming the VM id = %d, want 403", status)
	}
}

func TestAStartNeedsBothCredentials(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	for name, body := range map[string]string{
		"no gateway token": strings.Replace(startBody, `"gateway_token":"g",`, "", 1),
		"no envelope":      strings.Replace(startBody, `,"computer_credential_envelope":"e"`, "", 1),
	} {
		if status, _ := f.do("start", "POST", "/internal/site/start", body, 2); status != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, status)
		}
	}
	if f.host.bootCount() != 0 {
		t.Fatal("booted with one credential")
	}
}

type gateHost struct {
	*fakeSiteHost
	gate chan struct{}
}

func (g *gateHost) BootVM(cfg VMManagerConfig) (*VMInstanceInfo, error) {
	<-g.gate
	return g.fakeSiteHost.BootVM(cfg)
}

func TestAStopWaitsForAStartInFlightAndThenStopsIt(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	host := &gateHost{fakeSiteHost: newFakeSiteHost(), gate: make(chan struct{})}
	ctl, err := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: t.TempDir(), Verifier: NewInstructionVerifier(pub, "node-a"), Host: host,
		FreeDisk: func(string) (uint64, error) { return 1 << 40, nil }, FreeMemMiB: func() (int, error) { return 1 << 20, nil }})
	if err != nil {
		t.Fatal(err)
	}
	s := server.NewServer("site-test", "0")
	ctl.RegisterSiteRoutes(s)
	srv := httptest.NewServer(s)
	defer srv.Close()
	f := &siteFixture{t: t, host: host.fakeSiteHost, ctl: ctl, srv: srv, signer: NewInstructionSigner(priv), pub: pub}
	f.imageFor("vm1", 2)

	started := make(chan int, 1)
	go func() { st, _ := f.do("start", "POST", "/internal/site/start", startBody, 2); started <- st }()
	for i := 0; i < 200; i++ { // the record "starting" is written before BootVM
		f.ctl.mu.Lock()
		have := f.ctl.st.VMs["vm1"] != nil
		f.ctl.mu.Unlock()
		if have {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	stopped := make(chan int, 1)
	go func() { st, _ := f.do("stop", "POST", "/internal/site/stop", `{"vm_id":"vm1"}`, 2); stopped <- st }()
	select {
	case <-stopped:
		t.Fatal("the stop ran while the start was still in BootVM")
	case <-time.After(150 * time.Millisecond):
	}
	close(host.gate)
	if st := <-started; st != http.StatusOK {
		t.Fatalf("start = %d", st)
	}
	if st := <-stopped; st != http.StatusOK {
		t.Fatalf("stop = %d", st)
	}
	if f.host.GetVM("vm1") != nil {
		t.Fatal("the VM the start booted is still running after the stop")
	}
}

// ---- 10: no redirects ------------------------------------------------------------

func TestSiteClientDoesNotFollowARedirect(t *testing.T) {
	var hits int
	var mu sync.Mutex
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { mu.Lock(); hits++; mu.Unlock() }))
	defer evil.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redir.Close()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	c := &SiteClient{Site: "node-a", BaseURL: redir.URL, Signer: NewInstructionSigner(priv)}
	err := c.Start(context.Background(), StartSpec{Computer: MoveComputer{ComputerID: "c1", VMID: "vm1"}, PlacementEpoch: 2, Site: "node-a", BootEpoch: 1, GatewayToken: "SECRET", ComputerCredentialEnvelope: "SECRET"})
	if err == nil {
		t.Fatal("a redirect was taken as success")
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Fatalf("the signed start, with its credentials, was replayed to the redirect target %d time(s)", hits)
	}
}

// ---- 12: names -------------------------------------------------------------------

func TestAMoveIdIsABaseNameInTheReceiptPath(t *testing.T) {
	r := FileReceipts{Dir: filepath.Join(t.TempDir(), "r")}
	for _, bad := range []string{"../x", "a/b", ".hidden", `a\b`} {
		if err := r.Save(MoveReceipt{ComputerID: "c", MoveID: bad, Outcome: "moved"}); err == nil {
			t.Errorf("move id %q was accepted", bad)
		}
	}
	if err := r.Save(MoveReceipt{ComputerID: "c", MoveID: "0a1b2c", Outcome: "moved"}); err != nil {
		t.Fatal(err)
	}
}

// ---- 5: nothing is adopted or booted at start ------------------------------------

func TestSiteModeBootsOnlyInStartAndReattachesOnlyInReconcile(t *testing.T) {
	raw, err := os.ReadFile("site_mode.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	if n := strings.Count(src, ".BootVM("); n != 1 {
		t.Fatalf("site_mode.go calls BootVM %d times; the only call is in start", n)
	}
	i := strings.Index(src, "func (s *SiteController) start(")
	j := strings.Index(src, "func (s *SiteController) Reconcile(")
	if k := strings.Index(src, ".BootVM("); k < i || k > j {
		t.Fatal("BootVM is called outside start")
	}
	if n := strings.Count(src, ".ReattachVM("); n != 1 || strings.Index(src, ".ReattachVM(") < j {
		t.Fatal("ReattachVM is called outside Reconcile")
	}
}

// ---- image store: the install and the copy survive a crash -----------------------

func TestACrashBetweenTheTwoRenamesOfTheInstallIsFinishedNotLeftWithoutAnImage(t *testing.T) {
	s := newImageStore(t.TempDir())
	const sumOld = "88d4266fd4e6338d13b845fcf289579d209c897823b9217da3e161936f031589" // abcd
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	if err := s.Finish("v", 1, 4, sumOld); err != nil {
		t.Fatal(err)
	}
	new := []byte("wxyz")
	s.WriteChunk("v", 2, 4, 0, new, false, 0)
	installCrashHook = func(point string) error {
		if point == "aside" {
			return errCrashed
		}
		return nil
	}
	err := s.Finish("v", 2, 4, fileSumOf(new))
	installCrashHook = nil
	if !errors.Is(err, errCrashed) {
		t.Fatalf("Finish = %v", err)
	}
	dir, _ := s.vmDir("v")
	if _, err := os.Stat(filepath.Join(dir, "data.img")); err == nil {
		t.Fatal("test setup: the crash did not land between the renames")
	}
	// A new process reads the directory: the install is completed.
	s2 := newImageStore(s.root)
	info, err := s2.Info("v")
	if err != nil || !info.Present || info.Epoch != 2 || info.SHA256 != fileSumOf(new) {
		t.Fatalf("after the crash: %+v %v", info, err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "data.img"))
	if string(got) != "wxyz" {
		t.Fatalf("live image = %q", got)
	}
	if old, err := os.ReadFile(filepath.Join(dir, "data.img.superseded-2")); err != nil || string(old) != "abcd" {
		t.Fatalf("the previous image was not kept: %q %v", old, err)
	}
	if _, err := os.Stat(filepath.Join(dir, installMeta)); err == nil {
		t.Fatal("the install intent was left behind")
	}
}

func TestACopyThatLostDataBehindItsSidecarResumesFromWhatIsOnDisk(t *testing.T) {
	s := newImageStore(t.TempDir())
	s.WriteChunk("v", 3, 200, 0, make([]byte, 100), false, 0)
	dir, _ := s.vmDir("v")
	if err := os.Truncate(filepath.Join(dir, "data.img.incoming"), 40); err != nil { // a crash lost the tail
		t.Fatal(err)
	}
	if got, _ := s.Received("v", 3, 200); got != 40 {
		t.Fatalf("Received = %d, want 40: the sidecar overstated what is durable", got)
	}
}

// ---- 6: home as target -----------------------------------------------------------

func TestHomeAsTargetStartsOnlyTheVerifiedImageOfThisEpochAndOnlyByTheMover(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	if _, err := f.reg.ResolveOrAssign("user-local"); err != nil {
		t.Fatal(err)
	}
	id := f.computerID("user-local")
	own := f.reg.GetOwnership("user-local")
	f.sleep("user-local")
	if _, err := f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	// moving from node-a to this host (node-b) at epoch 3
	if _, err := f.store.Move(ctx, id, 1, "node-a", placement.StatePlaced, "", "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Move(ctx, id, 2, "node-a", placement.StateMoving, placement.HomeSiteID, "move:x"); err != nil {
		t.Fatal(err)
	}
	e := &LocalEndpoint{Site: placement.HomeSiteID, Registry: f.reg, Images: newImageStore(t.TempDir()), Marker: fakeMarker{}, started: map[string]int64{}}
	f.reg.SetMoveStartVerifier(e.verifyMoveStart)
	c := MoveComputer{ComputerID: id, VMID: own.VMID}
	spec := StartSpec{Computer: c, PlacementEpoch: 3, Site: placement.HomeSiteID, BootEpoch: 2}

	// Any start that is not the mover's is refused by the gate.
	if _, err := f.reg.ResumeVM("user-local"); err == nil || !strings.Contains(err.Error(), "only the move starts it") {
		t.Fatalf("a non-mover start of the moving target = %v", err)
	}
	spawns := func() int {
		f.mgr.mu.Lock()
		defer f.mgr.mu.Unlock()
		return len(f.mgr.boots) + len(f.mgr.resumes) + len(f.mgr.recovers) + len(f.mgr.refreshes)
	}
	base := spawns()
	if base == 0 {
		t.Fatal("test setup: the first boot is not counted")
	}
	// The mover's, with no image, the wrong epoch, or a superseded one, is refused.
	if err := e.Start(ctx, spec); err == nil || !strings.Contains(err.Error(), "no data image") {
		t.Fatalf("start with no image = %v", err)
	}
	const sum = "88d4266fd4e6338d13b845fcf289579d209c897823b9217da3e161936f031589"
	e.Images.WriteChunk(own.VMID, 2, 4, 0, []byte("abcd"), false, 0)
	e.Images.Finish(own.VMID, 2, 4, sum)
	if err := e.Start(ctx, spec); err == nil || !strings.Contains(err.Error(), "verified for placement epoch 2") {
		t.Fatalf("start of an image verified for another epoch = %v", err)
	}
	e.Images.WriteChunk(own.VMID, 3, 4, 0, []byte("abcd"), false, 0)
	e.Images.Finish(own.VMID, 3, 4, sum)
	e.Images.Supersede(own.VMID, 3)
	if err := e.Start(ctx, spec); err == nil || !strings.Contains(err.Error(), "superseded") {
		t.Fatalf("start of a superseded image = %v", err)
	}
	if spawns() != base {
		t.Fatal("a refused start spawned")
	}
	if len(e.started) != 0 {
		t.Fatalf("a start that did not happen was recorded: %v", e.started)
	}
	// Verified for exactly this epoch: the mover's start goes through the gate.
	d, _ := e.Images.vmDir(own.VMID)
	_ = os.Remove(filepath.Join(d, supersededMeta))
	if err := e.Start(ctx, spec); err != nil {
		t.Fatalf("the mover's start of the verified image = %v", err)
	}
	if e.started[id] != 3 {
		t.Fatalf("started = %v", e.started)
	}
	// And the permission is gone afterwards.
	if err := f.reg.checkMoverStart(placement.Placement{ComputerID: id, Epoch: 3, State: placement.StateMoving}); err == nil {
		t.Fatal("the mover's permission outlived its start")
	}
}
