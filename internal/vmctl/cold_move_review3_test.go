package vmctl

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station M5, round 3. Three rounds without convergence: the structural
// assessment (docs/problems/cold-move-review-does-not-converge-2026-12-03.md)
// replaces the lists with five rules, each closing a family by construction. One
// test per rule that would have caught that family's round-3 finding:
//
//	1 ONE ENDPOINT        home stops, proves down, keeps a floor and a per-computer gate
//	                      with the same code as a site; an ordinary start honours it
//	2 CLAIM, THEN ACT     the rollback writes the row before it stops anything; a lost
//	                      race touches no host and finishes forward
//	3 ABSENT WHILE MOVING the source's image is out of the name every start opens
//	                      before the checksum; recovery finds it from the row
//	4 STUCK IS THE ROW    the stuck kind is a column; resolver and health read rows only
//	5 THE TAPE DECIDES    a rollback is refused when the head moved since the quiesce

// ---- rule 1 -------------------------------------------------------------------

func newHomeEndpoint(t *testing.T, f *placementFixture) (*LocalEndpoint, MoveComputer, *processControlVMManager) {
	t.Helper()
	pc := &processControlVMManager{mockVMManager: f.mgr, live: map[string][]int{}, oomAdj: map[string]int{}}
	f.reg.SetVMManager(pc)
	f.reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: t.TempDir()})
	if _, err := f.reg.ResolveOrAssign("user-r1"); err != nil {
		t.Fatal(err)
	}
	own := f.reg.GetOwnership("user-r1")
	f.sleep("user-r1")
	e, lerr := NewLocalEndpoint(placement.HomeSiteID, f.reg, "")
	if lerr != nil {
		t.Fatal(lerr)
	}
	e.Marker = fakeMarker{}
	return e, MoveComputer{ComputerID: f.computerID("user-r1"), VMID: own.VMID}, pc
}

func TestHomeStopKeepsAFloorThatEveryOrdinaryStartHonours(t *testing.T) {
	f := newPlacementFixture(t)
	e, c, _ := newHomeEndpoint(t, f)
	if err := e.Stop(context.Background(), c, 1); err != nil {
		t.Fatal(err)
	}
	before := len(f.mgr.boots) + len(f.mgr.resumes)
	_, err := f.reg.ResumeVM("user-r1") // a wake, the ordinary start path
	if err == nil || !strings.Contains(err.Error(), "stopped at placement epoch") {
		t.Fatalf("an ordinary start after the stop = %v, want a refusal that names the floor", err)
	}
	if len(f.mgr.boots)+len(f.mgr.resumes) != before {
		t.Fatal("the manager was asked to start a computer that was stopped at this epoch")
	}
}

func TestHomeStopWaitsForAnOrdinaryStartInFlightAndThenStopsIt(t *testing.T) {
	f := newPlacementFixture(t)
	e, c, _ := newHomeEndpoint(t, f)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.mgr.bootHook = func(VMManagerConfig) {
		once.Do(func() { close(entered) })
		<-release
	}
	go f.reg.ResumeVM("user-r1") // a wake admitted before the move
	<-entered
	stopped := make(chan error, 1)
	go func() { stopped <- e.Stop(context.Background(), c, 1) }()
	select {
	case <-stopped:
		t.Fatal("the stop ran while a start admitted before it was still booting")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	if err := <-stopped; err != nil {
		t.Fatalf("stop after the start finished = %v", err)
	}
	if own := f.reg.GetOwnership("user-r1"); own.State == VMStateActive {
		t.Fatal("the computer is running after the stop returned")
	}
}

func TestTheHomeEndpointHasNoLogicOfItsOwn(t *testing.T) {
	raw, err := os.ReadFile("cold_move_local.go")
	if err != nil {
		t.Fatal(err)
	}
	var code []string
	for _, line := range strings.Split(string(raw), "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		code = append(code, line)
	}
	src := strings.Join(code, "\n")
	for _, own := range []string{"vmUpState(", "StopVMForDesktop(", "LiveFirecrackerVMs", "writeJSONAtomic(", "installCrashHook", "os.Rename", "AllowMoveStart("} {
		if strings.Contains(src, own) {
			t.Errorf("cold_move_local.go carries its own %s: that belongs to the one host-side implementation (host_ops.go)", own)
		}
	}
}

// ---- rule 2 -------------------------------------------------------------------

func TestTheRollbackWritesTheRowBeforeItStopsTheTarget(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	we := w.wrap("node-a", w.client)
	var seen placement.Placement
	we.onStop = func() { seen = w.row() }
	if _, err := w.move(); err == nil {
		t.Fatal("setup")
	}
	if seen.State != placement.StatePlaced || seen.SiteID != placement.HomeSiteID || seen.Epoch != 3 {
		t.Fatalf("at the moment the target was stopped the row was %+v: the claim must come first", seen)
	}
}

func TestARollbackThatLosesTheRaceTouchesNothingAndFinishesForward(t *testing.T) {
	w := newMoveWorld(t)
	we := w.wrap("node-a", w.client)
	// The completion commits, and the reply that would have said so is lost: the
	// mover sees a failed start although the target runs and the row says placed.
	we.afterStart = func() error {
		if _, err := w.store.CompleteMove(context.Background(), testComputer, 2, "node-a", "move:other done", ""); err != nil {
			t.Error(err)
		}
		return errors.New("the reply was lost")
	}
	rc, err := w.move()
	if err != nil {
		t.Fatalf("a move whose completion had committed must finish forward: %v", err)
	}
	if we.stops != 0 {
		t.Fatalf("the rightful target was stopped %d time(s) by a rollback that lost the race", we.stops)
	}
	if rc.Outcome != "moved" || !w.siteRunning() || w.homeRunning() || w.homeStarts() != 0 {
		t.Fatalf("outcome %q site running %v home running %v starts %d", rc.Outcome, w.siteRunning(), w.homeRunning(), w.homeStarts())
	}
	if p := w.row(); p.SiteID != "node-a" || p.State != placement.StatePlaced || p.Epoch != 2 || p.Stuck != "" {
		t.Fatalf("row = %+v", p)
	}
}

// ---- rule 3 -------------------------------------------------------------------

func TestTheSourceImageIsOutOfTheStartNameBeforeItIsChecksummed(t *testing.T) {
	w := newMoveWorld(t)
	var atChecksum string
	w.wrap(placement.HomeSiteID, w.home).checksumErr = nil
	w.mover.hook = crashAt(StepQuiesce)
	if _, err := w.move(); !errors.Is(err, errCrashed) {
		t.Fatal(err)
	}
	dir := filepath.Join(w.dir, "home", testVM)
	if fi, err := os.Stat(filepath.Join(dir, "data.img")); err == nil && fi.Mode().IsRegular() {
		t.Fatalf("after the quiesce the image is still readable under the name every start opens (%s)", atChecksum)
	}
	if _, err := os.Stat(filepath.Join(dir, "data.img.moved-2")); err != nil {
		t.Fatalf("the image is not under its moved name: %v", err)
	}
	info, _ := w.home.images.Info(testVM)
	if info.Present || info.Moved != 2 {
		t.Fatalf("image info = %+v, want absent with moved epoch 2", info)
	}
}

func TestBootRecoveryRestoresAnImageMovedAsideByAMoveThatNeverWroteItsRow(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = crashAt(StepQuiesce) // the image is aside, the row still says placed
	if _, err := w.move(); !errors.Is(err, errCrashed) {
		t.Fatal(err)
	}
	if err := w.newMover().RecoverOnBoot(context.Background()); err != nil {
		t.Fatal(err)
	}
	info, _ := w.home.images.Info(testVM)
	if !info.Present || info.Moved != 0 {
		t.Fatalf("the image was not put back: %+v", info)
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != placement.HomeSiteID || p.Epoch != 1 {
		t.Fatalf("row = %+v", p)
	}
}

func TestEachRenameOfTheMovedImageSurvivesACrashOnEachSide(t *testing.T) {
	const content = "abcd"
	setup := func(t *testing.T) (*imageStore, string) {
		s := newImageStore(t.TempDir())
		s.WriteChunk("v", 1, 4, 0, []byte(content), false, 0)
		if err := s.Finish("v", 1, 4, "88d4266fd4e6338d13b845fcf289579d209c897823b9217da3e161936f031589"); err != nil {
			t.Fatal(err)
		}
		d, _ := s.vmDir("v")
		return s, d
	}
	crash := func(at string) {
		movedCrashHook = func(p string) error {
			if p == at {
				return errCrashed
			}
			return nil
		}
	}
	defer func() { movedCrashHook = nil }()
	for _, side := range []string{"aside_before", "aside_after"} {
		t.Run(side, func(t *testing.T) {
			s, d := setup(t)
			crash(side)
			if err := s.MoveAside("v", 2); !errors.Is(err, errCrashed) {
				t.Fatalf("MoveAside = %v (no crash point %s)", err, side)
			}
			movedCrashHook = nil
			s2 := newImageStore(s.root)
			// the row says placed on this host at epoch 1: the move never started
			if err := s2.RecoverMoved("v", func(int64) string { return "restore" }); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(filepath.Join(d, "data.img")); err != nil || string(got) != content {
				t.Fatalf("after a crash at %s and a recovery the image is %q %v", side, got, err)
			}
			if info, _ := s2.Info("v"); !info.Present || info.Moved != 0 {
				t.Fatalf("info = %+v", info)
			}
		})
	}
	for _, side := range []string{"restore_before", "restore_after"} {
		t.Run(side, func(t *testing.T) {
			s, d := setup(t)
			if err := s.MoveAside("v", 2); err != nil {
				t.Fatal(err)
			}
			crash(side)
			if err := s.Restore("v", 2); !errors.Is(err, errCrashed) {
				t.Fatalf("Restore = %v (no crash point %s)", err, side)
			}
			movedCrashHook = nil
			s2 := newImageStore(s.root)
			if err := s2.RecoverMoved("v", func(int64) string { return "restore" }); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(filepath.Join(d, "data.img")); string(got) != content {
				t.Fatalf("after a crash at %s the image is %q", side, got)
			}
		})
	}
	for _, side := range []string{"supersede_before", "supersede_after"} {
		t.Run(side, func(t *testing.T) {
			s, d := setup(t)
			if err := s.MoveAside("v", 2); err != nil {
				t.Fatal(err)
			}
			crash(side)
			if err := s.SupersedeMoved("v", 2); !errors.Is(err, errCrashed) {
				t.Fatalf("SupersedeMoved = %v (no crash point %s)", err, side)
			}
			movedCrashHook = nil
			s2 := newImageStore(s.root)
			// the row says the move completed: the image stays aside, superseded
			if err := s2.RecoverMoved("v", func(int64) string { return "supersede" }); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(filepath.Join(d, "data.img.superseded-2")); err != nil || string(got) != content {
				t.Fatalf("after a crash at %s the superseded image is %q %v", side, got, err)
			}
			if info, _ := s2.Info("v"); info.Present {
				t.Fatalf("a superseded image is startable again: %+v", info)
			}
		})
	}
}

func TestAStaleSupersededMarkerDoesNotSurviveAReReceive(t *testing.T) {
	s := newImageStore(t.TempDir())
	const sum = "88d4266fd4e6338d13b845fcf289579d209c897823b9217da3e161936f031589"
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	s.Finish("v", 1, 4, sum)
	s.Supersede("v", 1) // left behind by a move away
	nw := []byte("wxyz")
	s.WriteChunk("v", 5, 4, 0, nw, false, 0)
	installCrashHook = func(p string) error {
		if p == "aside" {
			return errCrashed
		}
		return nil
	}
	err := s.Finish("v", 5, 4, fileSumOf(nw))
	installCrashHook = nil
	if !errors.Is(err, errCrashed) {
		t.Fatal(err)
	}
	info, err := newImageStore(s.root).Info("v")
	if err != nil || !info.Present || info.Superseded || info.Epoch != 5 {
		t.Fatalf("after the crash and recovery %+v %v: the new image must not read superseded", info, err)
	}
}

// ---- rule 4 -------------------------------------------------------------------

func TestStuckIsAFactOfTheRowAndOutlivesEveryReceipt(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	w.mover.hook = func(step string) error {
		if step == StepRouteLag {
			w.fh.pushStatus = http.StatusServiceUnavailable // the gateway will not acknowledge
		}
		return nil
	}
	if _, err := w.move(); err == nil {
		t.Fatal("setup: the move did not end stuck")
	}
	p := w.row()
	if p.State != placement.StatePlaced || p.SiteID != placement.HomeSiteID || p.Stuck != placement.StuckRollbackPending {
		t.Fatalf("row = %+v, want placed on the source and stuck rollback_pending in the SAME write", p)
	}
	_ = os.RemoveAll(filepath.Join(w.dir, "receipts")) // every receipt is gone
	m := w.newMover()
	if got := m.StuckMoves(); len(got) != 1 || got[0].Stuck != placement.StuckRollbackPending {
		t.Fatalf("StuckMoves = %+v: the count must come from the rows", got)
	}
	w.fh.pushStatus = 0
	if err := m.ResolveStuck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if w.homeStarts() != 1 || !w.homeRunning() {
		t.Fatalf("the resolver did not finish the rollback from the row alone (starts %d)", w.homeStarts())
	}
	if p := w.row(); p.Stuck != "" {
		t.Fatalf("row still stuck: %+v", p)
	}
}

func TestAReceiptThatCannotBeSavedLosesNoState(t *testing.T) {
	w := newMoveWorld(t)
	blocked := filepath.Join(w.dir, "not-a-dir")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.mover.Receipts = FileReceipts{Dir: filepath.Join(blocked, "receipts")}
	w.siteH.failBoot = errors.New("no kernel")
	w.mover.hook = func(step string) error {
		if step == StepRouteLag {
			w.fh.pushStatus = http.StatusServiceUnavailable
		}
		return nil
	}
	if _, err := w.move(); err == nil {
		t.Fatal("setup")
	}
	if got := w.newMover().StuckMoves(); len(got) != 1 {
		t.Fatalf("with no receipt at all the stuck move is not in the rows: %+v", got)
	}
}

// ---- rule 5 -------------------------------------------------------------------

func TestARollbackIsRefusedWhenTheTapeHeadMovedSinceTheQuiesce(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	w.mover.hook = func(step string) error {
		if step == StepMarkMoving {
			w.tape.head = "head-the-target-appended" // an append at the moving epoch
		}
		return nil
	}
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) || !f.Stuck {
		t.Fatalf("err = %v, want stuck", err)
	}
	p := w.row()
	if p.State != placement.StateMoving || p.Epoch != 2 || p.Stuck != placement.StuckTapeAhead {
		t.Fatalf("row = %+v, want still moving, stuck tape_ahead: the rollback is not claimed", p)
	}
	if w.homeStarts() != 0 {
		t.Fatal("the source was restarted although the tape moved under the target")
	}
}

// ---- also from round 3 --------------------------------------------------------

func TestABootFailureLeavesNoStartingRecordToPoisonTheEpoch(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.host.failBoot = errors.New("no kernel")
	if status, _ := f.do("start", "POST", "/internal/site/start", startBody, 2); status == http.StatusOK {
		t.Fatal("a failed boot answered 200")
	}
	f.host.failBoot = nil
	// The manager spent boot epoch 1 on the failed boot, so the retry names 2.
	retry := strings.Replace(startBody, `"boot_epoch":1`, `"boot_epoch":2`, 1)
	if status, body := f.do("start", "POST", "/internal/site/start", retry, 2); status != http.StatusOK {
		t.Fatalf("a retry at the same epoch after a transient boot failure = %d %s", status, body)
	}
}

type healthErrHost struct {
	*fakeSiteHost
	err error
}

func (h *healthErrHost) CheckHealth(string) (bool, error) { return false, h.err }

func TestAHealthCheckThatErrorsIsUnknownNotTheLastValue(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	if status, body := f.do("start", "POST", "/internal/site/start", startBody, 2); status != http.StatusOK {
		t.Fatalf("start = %d %s", status, body)
	}
	f.ctl.cfg.Host = &healthErrHost{fakeSiteHost: f.host, err: errors.New("probe failed")}
	_, body := f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2)
	if strings.Contains(body, `"healthy":true`) || !strings.Contains(body, `"unknown":true`) {
		t.Fatalf("status = %s: a health check that errors must not report the last value", body)
	}
}

func TestSiteClientWaitsOutTheBlackoutAfterASiteRestart(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) <= 2 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"the instruction was issued before this site started; home signs a new one"}`))
			return
		}
		_, _ = w.Write([]byte(`{"site":"node-a"}`))
	}))
	defer srv.Close()
	f := newSiteFixture(t)
	c := &SiteClient{Site: "node-a", BaseURL: srv.URL, Signer: f.signer, RetryWait: time.Millisecond}
	if _, err := c.Status(context.Background(), MoveComputer{ComputerID: "c1", VMID: "vm1"}, 2); err != nil {
		t.Fatalf("a status in the blackout after a site restart = %v: the client must sign again and retry", err)
	}
}

func TestARollbackStopsAndRestartsASourceThatRunsUnderAnOldEpoch(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	w.mover.hook = func(step string) error {
		if step == StepCopy { // a start slipped past: the source runs under epoch 99
			w.home.mu.Lock()
			w.home.running, w.home.startedAt = true, 99
			w.home.mu.Unlock()
		}
		return nil
	}
	if _, err := w.move(); err == nil {
		t.Fatal("setup")
	}
	w.home.mu.Lock()
	defer w.home.mu.Unlock()
	if !w.home.running || w.home.startedAt != 3 || w.home.starts != 1 {
		t.Fatalf("the stale source was taken for the restarted one: running %v at %d, starts %d", w.home.running, w.home.startedAt, w.home.starts)
	}
}

// placement: the stuck column is a fact the row keeps.
func TestTheStuckKindIsKeptOnTheRowAndClearedByTheNextWrite(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	if _, err := w.store.Move(ctx, testComputer, 1, placement.HomeSiteID, placement.StateMoving, "node-a", "move:x"); err != nil {
		t.Fatal(err)
	}
	if err := w.store.SetStuck(ctx, testComputer, 2, placement.StateMoving, placement.StuckTargetUnproven); err != nil {
		t.Fatal(err)
	}
	if err := w.store.SetStuck(ctx, testComputer, 3, placement.StateMoving, "x"); !errors.Is(err, placement.ErrStale) {
		t.Fatalf("SetStuck on another epoch = %v", err)
	}
	if rows, _ := w.store.StuckRows(ctx); len(rows) != 1 || rows[0].Stuck != placement.StuckTargetUnproven {
		t.Fatalf("StuckRows = %+v", rows)
	}
	if _, err := w.store.CompleteMove(ctx, testComputer, 2, "node-a", "done", ""); err != nil {
		t.Fatal(err)
	}
	if p := w.row(); p.Stuck != "" {
		t.Fatalf("a completed move is still stuck: %+v", p)
	}
}
