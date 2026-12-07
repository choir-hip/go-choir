package vmctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The cancel handshake, every (abandon arrival point x loop exit path) pair; the
// states and transitions are the table above holdWait in cold_move.go. The answer
// to the abandoner is true only when the move ended unheld AND the row was
// cleared; in every other pair the abandon is refused busy and says so.

type hsRow struct {
	name      string
	script    []string // the hold's answers: busy | ok | err
	arrive    string   // pre-ask-N, in-ask-N, in-sleep-N, after-hold, after-end
	afterTake string   // "", cancel-ctx, lose-lock: a fault between the take and the clear
	// the abandon's answer: ErrWaitCancelled (true: unheld and clear) or ErrMoveBusy (false)
	abandon error
	// how the move ended
	move func(t *testing.T, w *moveWorld, sb *scriptedBusy, rc MoveReceipt, err error)
}

func neverPausedUnheld(t *testing.T, w *moveWorld, sb *scriptedBusy, rc MoveReceipt, err error) {
	t.Helper()
	if !errors.Is(err, ErrWaitCancelled) || rc.Outcome != "abandoned" {
		t.Fatalf("move = %v, receipt %+v, want ended abandoned", err, rc)
	}
	w.assertNeverPaused()
}

func completed(t *testing.T, w *moveWorld, sb *scriptedBusy, rc MoveReceipt, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("move = %v, want it to complete", err)
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != "node-a" || p.Stuck != "" {
		t.Fatalf("row %+v", p)
	}
}

func rowHoldingStill(t *testing.T, w *moveWorld) {
	t.Helper()
	p := w.row()
	if p.State != placement.StatePlaced || p.Stuck != placement.StuckMark(placement.StuckHolding, StepHold) || !w.homeRunning() {
		t.Fatalf("row %+v, home running %v: want placed, holding@hold, running", p, w.homeRunning())
	}
}

func TestTheCancelHandshakeEveryArrivalAndExit(t *testing.T) {
	busy4 := []string{"busy", "busy", "busy", "busy"}
	rows := []hsRow{
		{name: "before an ask, then the asks would run out", script: busy4, arrive: "pre-ask-2", abandon: ErrWaitCancelled, move: neverPausedUnheld},
		{name: "before an ask, the ask would have failed", script: []string{"busy", "err"}, arrive: "pre-ask-2", abandon: ErrWaitCancelled, move: neverPausedUnheld},
		{name: "before an ask, the ask would have succeeded", script: []string{"busy", "ok"}, arrive: "pre-ask-2", abandon: ErrWaitCancelled, move: neverPausedUnheld},
		{name: "in the ask that succeeds (first)", script: []string{"ok"}, arrive: "in-ask-1", abandon: ErrMoveBusy, move: completed},
		{name: "in the ask that succeeds (later)", script: []string{"busy", "ok"}, arrive: "in-ask-2", abandon: ErrMoveBusy, move: completed},
		{name: "in the last ask, which is refused: the asks run out", script: busy4, arrive: "in-ask-4", abandon: ErrMoveBusy,
			move: func(t *testing.T, w *moveWorld, sb *scriptedBusy, rc MoveReceipt, err error) {
				if !errors.Is(err, ErrComputerBusy) || rc.Outcome != "busy" {
					t.Fatalf("move = %v, %+v", err, rc)
				}
				w.assertNeverPaused()
			}},
		{name: "in a refused ask that is not the last", script: []string{"busy", "ok"}, arrive: "in-ask-1", abandon: ErrWaitCancelled, move: neverPausedUnheld},
		{name: "in an ask that fails with a non-busy error", script: []string{"err"}, arrive: "in-ask-1", abandon: ErrMoveBusy,
			move: func(t *testing.T, w *moveWorld, sb *scriptedBusy, rc MoveReceipt, err error) {
				w.failedAt(StepHold, err)
				if p := w.row(); p.Stuck != placement.StuckMark(placement.StuckFailed, StepHold) {
					t.Fatalf("row %+v", p)
				}
			}},
		{name: "in the sleep", script: []string{"busy", "ok"}, arrive: "in-sleep-1", abandon: ErrWaitCancelled, move: neverPausedUnheld},
		{name: "taken, then the act's context is cancelled before the clear", script: busy4, arrive: "pre-ask-2", afterTake: "cancel-ctx", abandon: ErrMoveBusy,
			move: func(t *testing.T, w *moveWorld, sb *scriptedBusy, rc MoveReceipt, err error) {
				rowHoldingStill(t, w) // the row was NOT cleared, and the abandon was not told it was
			}},
		{name: "taken, then the lock is lost before the clear", script: busy4, arrive: "pre-ask-2", afterTake: "lose-lock", abandon: ErrMoveBusy,
			move: func(t *testing.T, w *moveWorld, sb *scriptedBusy, rc MoveReceipt, err error) {
				if !errors.Is(err, ErrLockLost) {
					t.Fatalf("move = %v", err)
				}
				rowHoldingStill(t, w)
			}},
		{name: "after the hold succeeded", script: []string{"busy", "ok"}, arrive: "after-hold", abandon: ErrMoveBusy, move: completed},
		{name: "after the move ended busy (nothing runs: nothing to abandon)", script: busy4, arrive: "after-end", abandon: ErrNothingToDo,
			move: func(t *testing.T, w *moveWorld, sb *scriptedBusy, rc MoveReceipt, err error) {
				if !errors.Is(err, ErrComputerBusy) {
					t.Fatalf("move = %v", err)
				}
			}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			w, sb := busyWorld(t, -1, BusyReading{Busy: true}, nil)
			sb.script = row.script
			moveCtx, cancelMove := context.WithCancel(context.Background())
			defer cancelMove()
			var arrive struct {
				kind string
				n    int
			}
			fmt.Sscanf(strings.Replace(row.arrive, "-ask-", " ", 1), "%s %d", &arrive.kind, &arrive.n)
			abandoned := make(chan error, 1)
			var once sync.Once
			fire := func() {
				once.Do(func() {
					go func() { _, err := w.mover.PrepareAbandon(context.Background(), testComputer, 1); abandoned <- err }()
					w.untilRequested()
				})
			}
			sleeps := 0
			w.mover.Sleep = func(ctx context.Context, d time.Duration) error {
				sleeps++
				switch row.arrive {
				case fmt.Sprintf("pre-ask-%d", sleeps+1):
					fire()
				case fmt.Sprintf("in-sleep-%d", sleeps):
					fire()
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(30 * time.Second):
						return errors.New("the sleep was never woken")
					}
				}
				return nil
			}
			if strings.HasPrefix(row.arrive, "in-ask-") {
				sb.onAsk = func(n int) {
					if n == arrive.n {
						fire()
					}
				}
			}
			w.mover.hook = func(s string) error {
				switch s {
				case "wait_cancelled":
					switch row.afterTake {
					case "cancel-ctx":
						cancelMove()
					case "lose-lock":
						if _, err := w.db.Exec(`SELECT pg_terminate_backend($1)`, w.mover.lockPID(testComputer)); err != nil {
							t.Error(err)
						}
					}
				case StepChecksum:
					if row.arrive == "after-hold" {
						_, err := w.mover.PrepareAbandon(context.Background(), testComputer, 1)
						abandoned <- err
					}
				}
				return nil
			}
			rc, err := w.mover.Move(moveCtx, MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
			if row.arrive == "after-end" {
				_, aerr := w.mover.PrepareAbandon(context.Background(), testComputer, 1)
				abandoned <- aerr
			}
			select {
			case aerr := <-abandoned:
				if !errors.Is(aerr, row.abandon) {
					t.Fatalf("the abandon was answered %v, want %v", aerr, row.abandon)
				}
				if row.abandon == ErrMoveBusy && errors.Is(aerr, ErrWaitCancelled) {
					t.Fatalf("the abandon was told the wait ended: %v", aerr)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("the abandon was never answered")
			}
			row.move(t, w, sb, rc, err)
			if w.mover.InFlight(testComputer) {
				t.Fatal("the lock was not released")
			}
		})
	}
}

// B1: the check refuses only when it has established that an abandon is possible.
func TestAnUnreadableInputOnAMovingRowMeansForwardWithAWarning(t *testing.T) {
	for name, tc := range map[string]struct {
		class   func(context.Context, string) (string, error)
		tapeFn  func(int) string // nil: the tape reads fine
		tapeErr bool
	}{
		"class unreadable": {class: func(context.Context, string) (string, error) { return "", errors.New("registry gone") }},
		"tape unreadable":  {class: platformClass, tapeErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newMoveWorld(t)
			row := stuckAtStart(t, w)
			w.mover.Class, w.mover.RelayAllows = tc.class, relayNothing
			if tc.tapeErr {
				w.mover.Tape = errTape{}
			}
			pa, err := w.mover.PrepareResume(context.Background(), testComputer, row.Epoch, MoveRequest{})
			if err != nil {
				t.Fatalf("resume = %v, want it to go forward", err)
			}
			if !strings.Contains(strings.Join(pa.Seen().Warnings, "\n"), "WARNING") {
				t.Fatalf("no warning: %v", pa.Seen().Warnings)
			}
			pa.Cancel()
		})
	}
	// Provably abandonable and provably incapable: refused (the other tests); and a
	// readable forward-only row still goes forward.
}

type errTape struct{}

func (errTape) Head(context.Context, MoveComputer) (string, error) {
	return "", errors.New("corpusd down")
}

func TestAHeldRowRefusalSaysTheComputerIsStopped(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = func(s string) error {
		if s == StepHold {
			return errCrashed
		}
		return nil
	}
	_, _ = w.move()
	w.mover.hook = nil
	w.mover.Class, w.mover.RelayAllows = platformClass, relayNothing
	_, err := w.mover.Resume(context.Background(), testComputer, w.row().Epoch, MoveRequest{ComputerID: testComputer, TargetSite: "node-a"})
	if !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "already stopped") || !strings.Contains(err.Error(), "abandon it") || strings.Contains(err.Error(), "nothing was held") {
		t.Fatalf("resume = %v", err)
	}
}

// A healthy wait is not logged as stuck.
func TestAHealthyWaitIsNotLoggedAsStuck(t *testing.T) {
	w, _ := busyWorld(t, -1, BusyReading{Busy: true}, nil)
	var mu sync.Mutex
	var log bytes.Buffer
	w.mover.Logf = func(f string, a ...any) { mu.Lock(); fmt.Fprintf(&log, f+"\n", a...); mu.Unlock() }
	release := make(chan struct{})
	waiting := make(chan struct{}, 1)
	w.mover.Sleep = func(ctx context.Context, d time.Duration) error {
		select {
		case waiting <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(30 * time.Second):
			return errors.New("timeout")
		}
	}
	out := make(chan struct{})
	go func() { _, _ = w.move(); close(out) }()
	select {
	case <-waiting:
	case <-time.After(30 * time.Second):
		t.Fatal("never waited")
	}
	w.mover.ReportStuck(context.Background())
	mu.Lock()
	got := log.String()
	mu.Unlock()
	if strings.Contains(got, "COLD-MOVE-STUCK") {
		t.Fatalf("a healthy wait was logged as stuck: %s", got)
	}
	close(release)
	<-out
}

// A move back home reads busy before the warm copy too.
type siteBusy struct {
	MoveEndpoint
}

func (siteBusy) Busy(context.Context, MoveComputer, int64) (BusyReading, error) {
	return BusyReading{Busy: true, Detail: "a run"}, nil
}

func TestAMoveBackHomeReadsBusyBeforeTheCopy(t *testing.T) {
	w := newMoveWorld(t)
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.wrapped["node-a"] = siteBusy{MoveEndpoint: w.client}
	rc, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch})
	if err != nil {
		t.Fatal(err)
	}
	if !rc.BusyNow {
		t.Fatalf("a move home did not read busy: %+v", rc)
	}
}

// A successful cancel is 200 with the cleared receipt, not a 409.
func TestASuccessfulCancelIsA200WithTheClearedReceipt(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w, _ := busyWorld(t, -1, BusyReading{Busy: true}, nil)
	h := moveHandler(t, w)
	waiting := make(chan struct{}, 1)
	w.mover.Sleep = func(ctx context.Context, d time.Duration) error {
		select {
		case waiting <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(30 * time.Second):
			return errors.New("timeout")
		}
	}
	out := make(chan error, 1)
	go func() { _, err := w.move(); out <- err }()
	select {
	case <-waiting:
	case <-time.After(30 * time.Second):
		t.Fatal("never waited")
	}
	rec := actPost(h, testComputer, "abandon", `{"expected_epoch":1}`, "", context.Background())
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"outcome":"abandoned"`) {
		t.Fatalf("answer = %d %s, want 200 with the abandoned receipt", rec.Code, rec.Body)
	}
	<-out
}

// A panic in a detached act is contained: logged, the row marked stuck with the
// reason, the lock released.
func TestAPanicInADetachedActIsContained(t *testing.T) {
	w := newMoveWorld(t)
	row := stuckAtStart(t, w)
	w.mover.hook = func(s string) error {
		if s == StepRouteLag {
			panic("boom in the act")
		}
		return nil
	}
	_, err := w.mover.Resume(context.Background(), testComputer, row.Epoch, MoveRequest{})
	w.mover.hook = nil
	var f *MoveFailure
	if !errors.As(err, &f) || !strings.Contains(err.Error(), "boom in the act") {
		t.Fatalf("resume = %v", err)
	}
	if p := w.row(); !strings.HasSuffix(p.Stuck, "@panic") {
		t.Fatalf("row stuck = %q, want a mark naming the panic", p.Stuck)
	}
	if w.mover.InFlight(testComputer) {
		t.Fatal("the lock was not released")
	}
	// The stuck row is resumable again.
	if _, err := w.mover.Resume(context.Background(), testComputer, w.row().Epoch, MoveRequest{}); err != nil {
		t.Fatalf("resume after the panic = %v", err)
	}
}

// A panic between the lock and the return of a prepare releases both the lock and
// the in-process mark: a later act is not refused forever.
func TestAPanicWhilePreparingReleasesTheLock(t *testing.T) {
	for _, act := range []string{"resume", "abandon"} {
		t.Run(act, func(t *testing.T) {
			w := newMoveWorld(t)
			row := stuckAtStart(t, w)
			w.mover.hook = func(s string) error {
				if s == "prepared" {
					panic("boom while preparing")
				}
				return nil
			}
			func() {
				defer func() {
					if recover() == nil {
						t.Error("the panic was swallowed")
					}
				}()
				if act == "resume" {
					_, _ = w.mover.PrepareResume(context.Background(), testComputer, row.Epoch, MoveRequest{})
				} else {
					_, _ = w.mover.PrepareAbandon(context.Background(), testComputer, row.Epoch)
				}
			}()
			w.mover.hook = nil
			if w.mover.InFlight(testComputer) {
				t.Fatal("the in-process mark is still held")
			}
			if _, err := w.mover.Resume(context.Background(), testComputer, row.Epoch, MoveRequest{}); errors.Is(err, ErrMoveBusy) {
				t.Fatalf("a later act is refused busy forever: %v", err)
			} else if err != nil {
				t.Fatalf("resume = %v", err)
			}
		})
	}
}

// A panic after the row was cleared must not re-mark it: the abandoner was told
// the row is clear.
func TestAPanicAfterTheClearLeavesTheRowClear(t *testing.T) {
	w, _ := busyWorld(t, -1, BusyReading{Busy: true}, nil)
	waiting := make(chan struct{}, 1)
	w.mover.Sleep = func(ctx context.Context, d time.Duration) error {
		select {
		case waiting <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(30 * time.Second):
			return errors.New("timeout")
		}
	}
	w.mover.hook = func(s string) error {
		if s == "unheld_cleared" {
			panic("boom after the clear")
		}
		return nil
	}
	out := make(chan error, 1)
	go func() { _, err := w.move(); out <- err }()
	select {
	case <-waiting:
	case <-time.After(30 * time.Second):
		t.Fatal("never waited")
	}
	if _, err := w.mover.PrepareAbandon(context.Background(), testComputer, 1); !errors.Is(err, ErrWaitCancelled) {
		t.Fatalf("abandon = %v, want it told the wait ended", err)
	}
	if err := <-out; err == nil || !strings.Contains(err.Error(), "after its row was cleared") {
		t.Fatalf("move = %v", err)
	}
	w.assertNeverPaused() // placed, unmarked: the answer the abandoner got is still true
}
