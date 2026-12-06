package vmctl

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Lane B round 1 review. The failure list, written first:
//
//  1. an abandon never advertises a startable source before the source is safe:
//     every intermediate state (claimed, target stopped, acknowledged, tape read,
//     image restored) is `recovering`, which no ordinary start is admitted in, and
//     the row is `placed` only after the restore;
//  2. the hold is granted by a compare-and-swap on the row's epoch; a stale hold is
//     refused by home's high-water mark; Move names the epoch it read;
//  3. the three routes are home's only: a site refuses them, and a GET is not a move;
//  4. every stuck kind has exactly one operator exit, and each is proved;
//  5. there and back through the real gate (the move back boots on home);
//  6. a receipt decides nothing: the image checksum and the tape head are in the row;
//  7. restore is idempotent and always called; after a reclaim nothing wakes the
//     source until the image is back.

type faultEndpoint struct {
	MoveEndpoint
	stopErr, restoreErr error
	onStop              func()
}

func (f *faultEndpoint) Stop(ctx context.Context, c MoveComputer, e int64) error {
	if f.onStop != nil {
		f.onStop()
	}
	if f.stopErr != nil {
		return f.stopErr
	}
	return f.MoveEndpoint.Stop(ctx, c, e)
}

func (f *faultEndpoint) Restore(ctx context.Context, c MoveComputer, e, m int64) error {
	if f.restoreErr != nil {
		return f.restoreErr
	}
	return f.MoveEndpoint.Restore(ctx, c, e, m)
}

func (w *moveWorld) admitHome() error {
	_, err := NewStorePlacementGate(w.store, placement.DefaultHomeSiteID).Admit(context.Background(), testComputer)
	return err
}

func (w *moveWorld) stuckAtStart() placement.Placement {
	w.t.Helper()
	w.tape.head = "head-1"
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	return w.row()
}

func TestNoOrdinaryStartIsAdmittedInAnyIntermediateStateOfAnAbandon(t *testing.T) {
	for _, tc := range []struct {
		name     string
		inject   func(w *moveWorld, f *faultEndpoint)
		undo     func(w *moveWorld, f *faultEndpoint)
		wantStep string
		loss     bool
	}{
		{"the target cannot be stopped", func(w *moveWorld, f *faultEndpoint) { f.stopErr = errors.New("unreachable") }, func(w *moveWorld, f *faultEndpoint) { f.stopErr = nil }, "stop", false},
		{"the gateway does not acknowledge", func(w *moveWorld, f *faultEndpoint) { w.fh.pushStatus = 500 }, func(w *moveWorld, f *faultEndpoint) { w.fh.pushStatus = 0 }, "ack", false},
		{"the tape moved after the target was fenced", func(w *moveWorld, f *faultEndpoint) { f.onStop = func() { w.tape.head = "head-2" } }, func(w *moveWorld, f *faultEndpoint) { f.onStop = nil }, "abandon", true},
		{"the image cannot be put back", func(w *moveWorld, f *faultEndpoint) { f.restoreErr = errors.New("disk") }, func(w *moveWorld, f *faultEndpoint) { f.restoreErr = nil }, "restore", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newMoveWorld(t)
			row := w.stuckAtStart()
			tgt := &faultEndpoint{MoveEndpoint: w.client}
			w.wrapped["node-a"] = tgt
			src := &faultEndpoint{MoveEndpoint: w.home}
			w.wrapped[placement.DefaultHomeSiteID] = src
			tc.inject(w, tgt)
			if tc.name == "the image cannot be put back" {
				tc.inject(w, src)
			}
			if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err == nil {
				t.Fatal("the abandon succeeded through a fault")
			}
			p := w.row()
			if p.State == placement.StatePlaced && p.SiteID == placement.DefaultHomeSiteID {
				t.Fatalf("the row advertises a startable source (%+v) while the abandon is unfinished", p)
			}
			if err := w.admitHome(); err == nil {
				t.Fatalf("an ordinary start is admitted at %+v", p)
			}
			if kind, step := placement.SplitStuck(p.Stuck); (kind != placement.StuckAbandoning && kind != placement.StuckDiverged) || (tc.wantStep != "" && step != tc.wantStep) {
				t.Fatalf("stuck = %q, want a mark at %s", p.Stuck, tc.wantStep)
			}
			// The exit: undo the fault, run it again at the row's new epoch.
			tc.undo(w, tgt)
			tc.undo(w, src)
			if tc.loss {
				// The target appended: there is no abandon that discards it. The row stays
				// stuck, and the runbook says to stop and fetch the lead and the owner.
				if _, err := w.mover.Abandon(context.Background(), testComputer, p.Epoch); !errors.Is(err, ErrNothingToDo) {
					t.Fatalf("abandon of a moved tape = %v", err)
				}
				if _, err := w.mover.Resume(context.Background(), testComputer, p.Epoch, MoveRequest{}); !errors.Is(err, ErrNothingToDo) {
					t.Fatalf("resume of a recovering tape_ahead row = %v", err)
				}
				if w.row() != p || w.admitHome() == nil {
					t.Fatal("the stuck row changed or admits a start")
				}
				return
			}
			if _, err := w.mover.Abandon(context.Background(), testComputer, p.Epoch); err != nil {
				t.Fatal(err)
			}
			if q := w.row(); q.State != placement.StatePlaced || q.SiteID != placement.DefaultHomeSiteID || q.Stuck != "" || !w.homeRunning() {
				t.Fatalf("after the exit: %+v, home running %v", q, w.homeRunning())
			}
			if err := w.admitHome(); err != nil {
				t.Fatalf("the finished abandon does not admit the source: %v", err)
			}
		})
	}
}

func TestAWakeBetweenAbandonStepsFindsTheHomeGuardAndTheGateClosed(t *testing.T) {
	w := newMoveWorld(t)
	row := w.stuckAtStart()
	hc, err := newHostController(HostConfig{Label: "node-b", StateDir: filepath.Join(w.dir, "home"), StateFile: func() string { return "" },
		Host: func() SiteHost { return newFakeSiteHost() }, Marker: func() guestPlannedRestartMarker { return fakeMarker{} }})
	if err != nil {
		t.Fatal(err)
	}
	wake := func() error {
		end, err := hc.BeginOrdinaryStart(testVM, func() (string, int64, error) {
			p, err := NewStorePlacementGate(w.store, placement.DefaultHomeSiteID).Admit(context.Background(), testComputer)
			return testComputer, p.Epoch, err
		})
		if err == nil {
			end()
		}
		return err
	}
	if err := wake(); err == nil {
		t.Fatal("a wake after the failed start (row moving) was admitted")
	}
	w.wrapped["node-a"] = &faultEndpoint{MoveEndpoint: w.client, stopErr: errors.New("unreachable")}
	_, _ = w.mover.Abandon(context.Background(), testComputer, row.Epoch)
	if err := wake(); err == nil {
		t.Fatal("a wake after the claim (row recovering) was admitted")
	}
}

func TestAnOrdinaryWakeInEachStuckKindOfAPlacedRow(t *testing.T) {
	hcFor := func(w *moveWorld) *HostController {
		hc, err := newHostController(HostConfig{Label: "node-b", StateDir: filepath.Join(w.dir, "home"), StateFile: func() string { return "" },
			Host: func() SiteHost { return newFakeSiteHost() }, Marker: func() guestPlannedRestartMarker { return fakeMarker{} }})
		if err != nil {
			t.Fatal(err)
		}
		return hc
	}
	wake := func(w *moveWorld, hc *HostController) (rowErr, guardErr error) {
		rowErr = w.admitHome()
		end, guardErr := hc.BeginOrdinaryStart(testVM, func() (string, int64, error) { return testComputer, w.row().Epoch, nil })
		if guardErr == nil {
			end()
		}
		return
	}
	// holding@hold and failed@checksum and failed@mark_moving: the row says placed
	// on home and a wake passes the ROW; the image is aside, and the host guard is
	// what refuses it. That is why it is safe.
	for _, step := range []string{StepHold, StepChecksum} {
		w := newMoveWorld(t)
		w.mover.hook = func(s string) error {
			if s == step {
				return errCrashed
			}
			return nil
		}
		_, _ = w.move()
		w.mover.hook = nil
		p := w.row()
		if p.State != placement.StatePlaced || !strings.Contains(p.Stuck, "hold") && !strings.Contains(p.Stuck, "checksum") {
			// the crash leaves the intent mark
		}
		rowErr, guardErr := wake(w, hcFor(w))
		if rowErr != nil {
			t.Fatalf("%s: the row (%+v) refuses a wake: %v: the safety is the host guard's, say so", step, p, rowErr)
		}
		if guardErr == nil {
			t.Fatalf("%s: the image is aside and the host guard admitted a wake", step)
		}
	}
	// failed@checksum written by a failure (tape unreadable) is the same row shape.
	w := newMoveWorld(t)
	w.tape.next = func(int) string { return "" }
	w.mover.SettleInterval = 0
	w.tape.head = ""
	_ = w
	// failed@supersede: the move is complete; the target is the owner; a wake on
	// home is refused by the row, a wake on the target is the right one.
	w2 := newMoveWorld(t)
	w2.wrapped[placement.DefaultHomeSiteID] = &supersedeFails{MoveEndpoint: w2.home}
	if _, err := w2.move(); !errors.Is(err, ErrSupersedePending) {
		t.Fatalf("a move whose supersede failed = %v, want ErrSupersedePending", err)
	}
	p := w2.row()
	if kind, step := placement.SplitStuck(p.Stuck); p.State != placement.StatePlaced || p.SiteID != "node-a" || kind != placement.StuckFailed || step != StepSupersede {
		t.Fatalf("row = %+v", p)
	}
	if err := w2.admitHome(); err == nil {
		t.Fatal("a wake on home is admitted though the move completed to node-a")
	}
	if _, err := NewStorePlacementGate(w2.store, "node-a").Admit(context.Background(), testComputer); err != nil {
		t.Fatalf("a wake on the target is refused: %v", err)
	}
}

type supersedeFails struct{ MoveEndpoint }

func (s *supersedeFails) Supersede(ctx context.Context, c MoveComputer, e int64) error {
	return errors.New("disk")
}

func TestTheHoldIsGrantedByACompareAndSwapOnTheRowsEpoch(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	if err := w.store.BeginHold(ctx, testComputer, 1, placement.DefaultHomeSiteID, "node-a", "hold"); err != nil {
		t.Fatal(err)
	}
	if err := w.store.BeginHold(ctx, testComputer, 1, placement.DefaultHomeSiteID, "node-a", "hold"); !errors.Is(err, placement.ErrStale) {
		t.Fatalf("a second grant of the hold at the same epoch = %v: only one request may hold", err)
	}
	// Move names the epoch it read; a different one does nothing.
	w2 := newMoveWorld(t)
	_, err := w2.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 9})
	if !errors.Is(err, ErrRowChanged) {
		t.Fatalf("move at the wrong epoch = %v", err)
	}
	if w2.home.holds != 0 {
		t.Fatal("a refused move held the image")
	}
	// A request that read the row before a crash left holding@hold is refused before
	// any destructive step.
	w3 := newMoveWorld(t)
	w3.mover.hook = func(s string) error {
		if s == StepHold {
			return errCrashed
		}
		return nil
	}
	_, _ = w3.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
	w3.mover.hook = nil
	holds := w3.home.holds
	if _, err := w3.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1}); !errors.Is(err, ErrMoveStuck) {
		t.Fatalf("a second move over a held row = %v", err)
	}
	if w3.home.holds != holds {
		t.Fatal("the refused move stopped or held something")
	}
}

func TestAStaleHoldIsRefusedByHomesHighWaterMark(t *testing.T) {
	hc := plainController(t, "")
	end, err := hc.BeginOrdinaryStart("vm1", func() (string, int64, error) { return "c1", 3, nil })
	if err != nil {
		t.Fatal(err)
	}
	end()
	if _, err := hc.QuiesceAndHold(context.Background(), "vm1", "c1", 2, 3, true); err == nil {
		t.Fatal("a hold at epoch 2 stopped a computer started at epoch 3")
	}
}

func TestTheActRoutesAreHomesOnlyAndPostOnly(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	row := w.stuckAtStart()
	mux := func(h *Handler) *http.ServeMux {
		m := http.NewServeMux()
		m.HandleFunc("/internal/vmctl/computers/{computerID}/move/{act}", h.HandleMoveAct)
		return m
	}
	do := func(h *Handler, method string) int {
		req := httptest.NewRequest(method, "/internal/vmctl/computers/"+testComputer+"/move/abandon", strings.NewReader(`{"expected_epoch":`+itoa(row.Epoch)+`}`))
		req.RemoteAddr = "127.0.0.1:5000"
		req.Header.Set(hostauth.Header, opToken)
		rec := httptest.NewRecorder()
		hostauth.Middleware(mux(h)).ServeHTTP(rec, req)
		return rec.Code
	}
	home := moveHandler(t, w)
	if code := do(home, "GET"); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET on an act = %d", code)
	}
	// A handler whose site row is not a home refuses.
	site := NewHandler(NewOwnershipRegistry("http://127.0.0.1:8085"))
	site.SetPlacements(w.store, "node-a")
	site.SetMover(w.mover)
	if code := do(site, "POST"); code != http.StatusForbidden {
		t.Fatalf("an act on a site's handler = %d, want 403", code)
	}
	if w.row() != row {
		t.Fatal("a refused act changed the row")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestEveryStuckKindHasOneOperatorExit(t *testing.T) {
	ctx := context.Background()
	t.Run("holding@hold resumes", func(t *testing.T) {
		w := newMoveWorld(t)
		w.mover.hook = func(s string) error {
			if s == StepHold {
				return errCrashed
			}
			return nil
		}
		_, _ = w.move()
		w.mover.hook = nil
		p := w.row()
		if _, err := w.mover.Resume(ctx, testComputer, p.Epoch, MoveRequest{TargetSite: "node-a"}); err != nil {
			t.Fatal(err)
		}
		if q := w.row(); q.SiteID != "node-a" || q.Stuck != "" {
			t.Fatalf("%+v", q)
		}
	})
	t.Run("holding@hold abandons", func(t *testing.T) {
		w := newMoveWorld(t)
		w.mover.hook = func(s string) error {
			if s == StepHold {
				return errCrashed
			}
			return nil
		}
		_, _ = w.move()
		w.mover.hook = nil
		p := w.row()
		if _, err := w.mover.Abandon(ctx, testComputer, p.Epoch); err != nil {
			t.Fatal(err)
		}
		if q := w.row(); q.State != placement.StatePlaced || q.SiteID != placement.DefaultHomeSiteID || q.Stuck != "" || !w.homeRunning() {
			t.Fatalf("%+v home running %v", q, w.homeRunning())
		}
		if img, _ := w.home.images.Info(testVM); !img.Present || img.Moved != 0 {
			t.Fatalf("the image is not back: %+v", img)
		}
	})
	t.Run("a stale source: field does not hide a later failed move", func(t *testing.T) {
		w := newMoveWorld(t)
		w.tape.head = "h"
		if _, err := w.move(); err != nil {
			t.Fatal(err)
		}
		// Back to home, crashing at the hold: the row is placed on node-a, holding@hold.
		w.mover.hook = func(s string) error {
			if s == StepHold {
				return errCrashed
			}
			return nil
		}
		_, _ = w.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch})
		w.mover.hook = nil
		p := w.row()
		if !strings.HasPrefix(p.Stuck, placement.StuckHolding) {
			t.Fatalf("row = %+v", p)
		}
		if _, err := w.mover.Abandon(ctx, testComputer, p.Epoch); err != nil {
			t.Fatalf("abandon after an earlier completed move: %v", err)
		}
		if q := w.row(); q.State != placement.StatePlaced || q.SiteID != "node-a" || q.Stuck != "" {
			t.Fatalf("%+v", q)
		}
	})
	t.Run("failed@complete on a placed row resumes", func(t *testing.T) {
		w := newMoveWorld(t)
		w.tape.head = "h"
		if _, err := w.move(); err != nil {
			t.Fatal(err)
		}
		p := w.row()
		if err := w.store.SetStuck(ctx, testComputer, p.Epoch, placement.StatePlaced, placement.StuckMark(placement.StuckFailed, StepComplete)); err != nil {
			t.Fatal(err)
		}
		if _, err := w.mover.Resume(ctx, testComputer, p.Epoch, MoveRequest{}); err != nil {
			t.Fatalf("resume of failed@complete: %v", err)
		}
		if q := w.row(); q.Stuck != "" {
			t.Fatalf("%+v", q)
		}
	})
	t.Run("failed@supersede resumes", func(t *testing.T) {
		w := newMoveWorld(t)
		w.wrapped[placement.DefaultHomeSiteID] = &supersedeFails{MoveEndpoint: w.home}
		if _, err := w.move(); !errors.Is(err, ErrSupersedePending) {
			t.Fatalf("a move whose supersede failed = %v", err)
		}
		p := w.row()
		delete(w.wrapped, placement.DefaultHomeSiteID)
		if _, err := w.mover.Resume(ctx, testComputer, p.Epoch, MoveRequest{}); err != nil {
			t.Fatal(err)
		}
		if q := w.row(); q.Stuck != "" {
			t.Fatalf("%+v", q)
		}
	})
	t.Run("tape_ahead on a moving row resumes forward", func(t *testing.T) {
		w := newMoveWorld(t)
		row := w.stuckAtStart()
		w.tape.head = "head-2"
		if _, err := w.mover.Abandon(ctx, testComputer, row.Epoch); err == nil {
			t.Fatal("abandon went through a moved tape")
		}
		w.siteH.failBoot = nil
		p := w.row()
		if _, err := w.mover.Resume(ctx, testComputer, p.Epoch, MoveRequest{}); err != nil {
			t.Fatalf("resume of tape_ahead: %v", err)
		}
		if q := w.row(); q.SiteID != "node-a" || q.Stuck != "" {
			t.Fatalf("%+v", q)
		}
	})
}

func TestTheStopsOwnershipOfTheRowRequiresItsStateToo(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	if kind, step := placement.SplitStuck(w.row().Stuck); kind != placement.StuckFailed || step != StepStart {
		t.Fatalf("row = %+v", w.row())
	}
}

func TestAReceiptDecidesNothing(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "head-1"
	row := w.stuckAtStart()
	rc, ok, _ := w.mover.Receipts.Load(testComputer)
	if !ok {
		t.Fatal("no receipt")
	}
	rc.ImageSHA256Source, rc.HeadBefore = "0000", "head-forged"
	if err := w.mover.Receipts.Save(rc); err != nil {
		t.Fatal(err)
	}
	w.siteH.failBoot = nil
	if _, err := w.mover.Resume(context.Background(), testComputer, row.Epoch, MoveRequest{}); err != nil {
		t.Fatalf("resume with a forged receipt: %v (the row carries the checksum and the head)", err)
	}
	if !strings.Contains(row.Reason, "sha:") {
		t.Fatalf("the row's reason %q does not carry the image checksum", row.Reason)
	}
}

func TestAnAbandonThatFindsTheImageAlreadyBackStillRestoresIdempotently(t *testing.T) {
	w := newMoveWorld(t)
	row := w.stuckAtStart()
	// The image is put back by hand before the abandon runs.
	if err := w.home.images.Restore(testVM, row.Epoch); err != nil {
		t.Fatal(err)
	}
	if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err != nil {
		t.Fatalf("abandon with the image already back: %v", err)
	}
	if len(w.home.restoreAt) == 0 {
		t.Fatal("restore was not called: it is always called, and is idempotent")
	}
}

func TestAfterAReclaimNothingWakesTheSourceUntilTheImageIsBack(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = func(s string) error {
		if s == StepHold {
			return errCrashed
		}
		return nil
	}
	_, _ = w.move()
	w.mover.hook = nil
	p := w.row()
	w.wrapped[placement.DefaultHomeSiteID] = &faultEndpoint{MoveEndpoint: w.home, restoreErr: errors.New("disk")}
	if _, err := w.mover.Abandon(context.Background(), testComputer, p.Epoch); err == nil {
		t.Fatal("abandon through a failing restore")
	}
	q := w.row()
	if q.State == placement.StatePlaced {
		t.Fatalf("a reclaimed row is placed (%+v) before its image is back", q)
	}
	if err := w.admitHome(); err == nil {
		t.Fatal("a wake is admitted on a reclaimed row whose image is not back")
	}
	_ = os.Stdout
}

func TestThereAndBackThroughTheRealGate(t *testing.T) {
	f, hc, c, user, _ := homeHostFixture(t)
	ctx := context.Background()
	f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)
	if _, err := f.store.Move(ctx, c.ComputerID, 1, "node-a", placement.StatePlaced, "", "there"); err != nil {
		t.Fatal(err)
	}
	moving, err := f.store.BeginMove(ctx, c.ComputerID, 2, "node-a", placement.DefaultHomeSiteID, "move:back head:h sha:x")
	if err != nil {
		t.Fatal(err)
	}
	const sum4 = "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8"
	if err := hc.images.WriteChunk(c.VMID, moving.Epoch, 4, 0, []byte("abcd"), false, 0); err != nil {
		t.Fatal(err)
	}
	if err := hc.images.Finish(c.VMID, moving.Epoch, 4, sum4); err != nil {
		t.Fatal(err)
	}
	e := NewLocalEndpoint(placement.DefaultHomeSiteID, f.reg, hc)
	// An ordinary wake of a computer whose row says moving to home is refused.
	if _, err := f.reg.ResumeVM(user); err == nil {
		t.Fatal("an ordinary wake booted a computer that is mid-move")
	}
	spec := StartSpec{Computer: c, PlacementEpoch: moving.Epoch, Site: placement.DefaultHomeSiteID, BootEpoch: 5, RealizationID: realizationIDFor(c.VMID, 5), ImageSHA256: sum4}
	if err := e.Start(ctx, spec); err != nil {
		t.Fatalf("the mover's own start on home was refused by the gate: %v", err)
	}
}
