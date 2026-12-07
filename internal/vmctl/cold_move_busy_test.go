package vmctl

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// F2: a busy computer is read at the preflight and the hold waits for idle. The
// failure list, written first:
//
//  1. a busy computer with no allow_busy is said busy at the preflight: in the
//     receipt (saved before any warm copy) and in the 202 body; with allow_busy,
//     or an idle computer, nothing is said; a source that cannot be read is said
//     not to have been read, never idle;
//  2. the hold asks a busy computer again, once per interval, and the move goes
//     on when it is idle;
//  3. a computer that is never idle ends the move with the FINAL outcome `busy`:
//     the row placed and unmarked, the computer running, never paused, the image
//     not aside, the asks bounded by the stated bound;
//  4. an abandon ends the wait: typed 409, the move ends unmarked;
//  5. a vmctl that dies in the wait leaves the documented holding@hold mark;
//  6. a row that cannot be cleared is not reported as busy: the move is stuck.

type scriptedBusy struct {
	MoveEndpoint
	mu        sync.Mutex
	reading   BusyReading
	readErr   error
	reads     int
	asks      int
	onAsk     func(n int) // called inside the nth ask, before it answers
	idleAfter int         // the hold is refused as busy for this many asks; -1: always
	script    []string    // when set, the nth ask answers script[n-1] (busy | ok | err); later asks are busy
}

func (s *scriptedBusy) Busy(ctx context.Context, c MoveComputer, e int64) (BusyReading, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	return s.reading, s.readErr
}

func (s *scriptedBusy) QuiesceAndHold(ctx context.Context, c MoveComputer, e, m int64, allowBusy bool) (ImageInfo, error) {
	s.mu.Lock()
	s.asks++
	n := s.asks
	s.mu.Unlock()
	if s.onAsk != nil {
		s.onAsk(n)
	}
	if s.script != nil {
		kind := "busy"
		if n-1 < len(s.script) {
			kind = s.script[n-1]
		}
		switch kind {
		case "busy":
			return ImageInfo{}, ErrComputerBusy
		case "err":
			return ImageInfo{}, errors.New("boom")
		}
		return s.MoveEndpoint.QuiesceAndHold(ctx, c, e, m, allowBusy)
	}
	if s.idleAfter < 0 || n <= s.idleAfter {
		return ImageInfo{}, ErrComputerBusy
	}
	return s.MoveEndpoint.QuiesceAndHold(ctx, c, e, m, allowBusy)
}

func (s *scriptedBusy) askCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asks
}

func busyWorld(t *testing.T, idleAfter int, reading BusyReading, readErr error) (*moveWorld, *scriptedBusy) {
	t.Helper()
	w := newMoveWorld(t)
	sb := &scriptedBusy{MoveEndpoint: w.home, reading: reading, readErr: readErr, idleAfter: idleAfter}
	w.wrapped[placement.DefaultHomeSiteID] = sb
	w.mover.BusyWait, w.mover.BusyAskEvery = 3*time.Minute, time.Minute // 4 asks
	return w, sb
}

func (w *moveWorld) assertNeverPaused() {
	w.t.Helper()
	p := w.row()
	if p.State != placement.StatePlaced || p.SiteID != placement.DefaultHomeSiteID || p.Stuck != "" || p.Epoch != 1 {
		w.t.Fatalf("row = %+v, want placed on home at epoch 1, unmarked", p)
	}
	if !w.homeRunning() || w.siteRunning() {
		w.t.Fatalf("home running %v, site running %v: the computer was paused or started", w.homeRunning(), w.siteRunning())
	}
	if img, _ := w.home.images.Info(testVM); img.Moved != 0 || !img.Present {
		w.t.Fatalf("the image is aside: %+v", img)
	}
}

func TestABusyComputerIsSaidBusyBeforeTheWarmCopy(t *testing.T) {
	w, _ := busyWorld(t, 0, BusyReading{Busy: true, Detail: "one run"}, nil)
	var atPreflight MoveReceipt
	w.mover.hook = func(s string) error {
		if s == StepPreflight {
			rc, ok, err := w.mover.Receipts.Load(testComputer)
			if err != nil || !ok {
				t.Errorf("no receipt after the preflight: %v %v", ok, err)
			}
			atPreflight = rc
		}
		return nil
	}
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	if !atPreflight.BusyNow || atPreflight.Outcome != "in_progress" || len(atPreflight.Steps) != 1 || atPreflight.Steps[0].Step != StepPreflight {
		t.Fatalf("the receipt after the preflight (before the warm copy) = %+v", atPreflight)
	}
	if !strings.Contains(strings.Join(atPreflight.Warnings, "\n"), "busy now") || !strings.Contains(strings.Join(atPreflight.Warnings, "\n"), "allow_busy") {
		t.Fatalf("warnings = %v", atPreflight.Warnings)
	}
}

func TestTheAcceptedAnswerSaysBusyNow(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w, sb := busyWorld(t, -1, BusyReading{Busy: true, Detail: "one run"}, nil)
	h := moveHandler(t, w)
	rec := serve(h, "POST", "/internal/vmctl/computers/"+testComputer+"/move", `{"target_site":"node-a","expected_epoch":1}`, "127.0.0.1:5000",
		func(r *http.Request) { r.Header.Set(hostauth.Header, opToken) })
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"busy_now":true`) {
		t.Fatalf("answer = %d %s, want 202 with busy_now", rec.Code, rec.Body)
	}
	waitIdle(t, w)
	if sb.askCount() != 4 {
		t.Fatalf("asks = %d, want 4", sb.askCount())
	}
}

func TestNothingIsSaidOfAnIdleComputerOrAnAllowedBusyOne(t *testing.T) {
	for name, tc := range map[string]struct {
		reading BusyReading
		allow   bool
	}{"idle": {BusyReading{}, false}, "busy but allowed": {BusyReading{Busy: true}, true}} {
		t.Run(name, func(t *testing.T) {
			w, sb := busyWorld(t, 0, tc.reading, nil)
			rc, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1, AllowBusy: tc.allow})
			if err != nil {
				t.Fatal(err)
			}
			if rc.BusyNow || strings.Contains(strings.Join(rc.Warnings, "\n"), "busy") {
				t.Fatalf("receipt says busy: %+v", rc)
			}
			if tc.allow && sb.reads != 0 {
				t.Fatal("a move given allow_busy read the busy state")
			}
		})
	}
}

func TestAnUnreadableSourceIsSaidNotReadNeverIdle(t *testing.T) {
	w, _ := busyWorld(t, 0, BusyReading{}, errors.New("health did not answer"))
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	said := strings.Join(rc.Warnings, "\n")
	if rc.BusyNow || !strings.Contains(said, "not read") || !strings.Contains(said, "health did not answer") {
		t.Fatalf("receipt = busy_now %v, warnings %q", rc.BusyNow, said)
	}
}

func TestTheHoldAsksAgainAndGoesOnWhenTheComputerIsIdle(t *testing.T) {
	w, sb := busyWorld(t, 2, BusyReading{Busy: true}, nil)
	rc, err := w.move()
	if err != nil {
		t.Fatalf("move = %v", err)
	}
	if sb.askCount() != 3 || rc.Outcome != "moved" {
		t.Fatalf("asks %d, outcome %s", sb.askCount(), rc.Outcome)
	}
	var minute int
	for _, d := range w.sleeps {
		if d == time.Minute {
			minute++
		}
	}
	if minute != 2 {
		t.Fatalf("one-minute waits = %d (sleeps %v), want 2", minute, w.sleeps)
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != "node-a" || p.Stuck != "" {
		t.Fatalf("row %+v", p)
	}
}

func TestAComputerThatIsNeverIdleEndsTheMoveAsBusyAndWasNeverPaused(t *testing.T) {
	w, sb := busyWorld(t, -1, BusyReading{Busy: true}, nil)
	rc, err := w.move()
	if !errors.Is(err, ErrComputerBusy) {
		t.Fatalf("move = %v, want ErrComputerBusy", err)
	}
	if sb.askCount() != 4 {
		t.Fatalf("asks = %d, want exactly the bound (4)", sb.askCount())
	}
	w.assertNeverPaused()
	got, ok, _ := w.mover.Receipts.Load(testComputer)
	if !ok || got.Outcome != "busy" || got.FinishedAt.IsZero() || !strings.Contains(got.Error, "still busy after 4 asks") {
		t.Fatalf("saved receipt = %+v", got)
	}
	if rc.Outcome != "busy" {
		t.Fatalf("returned receipt = %+v", rc)
	}
	// Nothing is stuck and a new move is allowed.
	if rows := w.mover.StuckMoves(context.Background()); len(rows) != 0 {
		t.Fatalf("stuck rows = %v", rows)
	}
	w.home.mu.Lock()
	holds := w.home.holds
	w.home.mu.Unlock()
	if holds != 0 {
		t.Fatal("a hold was made")
	}
}

func TestAnAbandonEndsTheWaitAndTheMoveEndsUnmarked(t *testing.T) {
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
			return errors.New("nobody ended the wait")
		}
	}
	type res struct {
		rc  MoveReceipt
		err error
	}
	out := make(chan res, 1)
	go func() {
		rc, err := w.move()
		out <- res{rc, err}
	}()
	select {
	case <-waiting:
	case <-time.After(30 * time.Second):
		t.Fatal("the move never waited")
	}
	_, err := w.mover.PrepareAbandon(context.Background(), testComputer, 1)
	if !errors.Is(err, ErrWaitCancelled) {
		t.Fatalf("abandon = %v, want ErrWaitCancelled", err)
	}
	select {
	case r := <-out:
		if !errors.Is(r.err, ErrWaitCancelled) || r.rc.Outcome != "abandoned" {
			t.Fatalf("move ended with %v, receipt %+v", r.err, r.rc)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the move did not end after the abandon")
	}
	w.assertNeverPaused()
	if ok, _ := w.mover.CancelWait(testComputer, 1); ok {
		t.Fatal("a wait is still registered after the move ended")
	}
}

func TestAProcessThatDiesInTheWaitLeavesTheDocumentedMark(t *testing.T) {
	w, _ := busyWorld(t, -1, BusyReading{Busy: true}, nil)
	w.mover.Sleep = func(ctx context.Context, d time.Duration) error { return errCrashed }
	_, err := w.move()
	if !errors.Is(err, errCrashed) {
		t.Fatalf("move = %v", err)
	}
	p := w.row()
	if p.State != placement.StatePlaced || p.Stuck != placement.StuckMark(placement.StuckHolding, StepHold) {
		t.Fatalf("row = %+v, want placed with holding@hold", p)
	}
	if rows := w.mover.StuckMoves(context.Background()); len(rows) != 1 {
		t.Fatalf("stuck rows = %d, want 1", len(rows))
	}
	if !w.homeRunning() {
		t.Fatal("the computer stopped")
	}
}

// A move whose intent cannot be cleared is stuck at the hold, never `busy`: the
// receipt does not say the row is clean when it is not.
func TestARowThatCannotBeClearedIsNotReportedAsBusy(t *testing.T) {
	w, _ := busyWorld(t, -1, BusyReading{Busy: true}, nil)
	// The row moves under the act at its last ask: clearing the intent is refused.
	w.mover.Sleep = func(ctx context.Context, d time.Duration) error { return nil }
	asks := 0
	w.wrapped[placement.DefaultHomeSiteID] = &rowMover{scriptedBusy: w.wrapped[placement.DefaultHomeSiteID].(*scriptedBusy), after: 4, move: func() {
		asks++
		if _, err := w.db.Exec(`UPDATE placements SET epoch = epoch + 1 WHERE computer_id = $1`, testComputer); err != nil {
			t.Error(err)
		}
	}}
	_, err := w.move()
	w.failedAt(StepHold, err)
	if got := w.savedOutcome(); got != "stuck" {
		t.Fatalf("receipt outcome = %q, want stuck: a row that was not cleared was reported busy", got)
	}
	if p := w.row(); p.Stuck != placement.StuckMark(placement.StuckHolding, StepHold) && p.Stuck != placement.StuckMark(placement.StuckFailed, StepHold) {
		t.Fatalf("row stuck = %q", p.Stuck)
	}
}

type rowMover struct {
	*scriptedBusy
	after int
	move  func()
}

func (r *rowMover) QuiesceAndHold(ctx context.Context, c MoveComputer, e, m int64, allowBusy bool) (ImageInfo, error) {
	img, err := r.scriptedBusy.QuiesceAndHold(ctx, c, e, m, allowBusy)
	if r.scriptedBusy.askCount() == r.after {
		r.move()
	}
	return img, err
}

func (w *moveWorld) savedOutcome() string {
	rc, _, _ := w.mover.Receipts.Load(testComputer)
	return rc.Outcome
}

// ---- review: the abandon's cancel is acknowledged by the wait, never assumed ----

func (w *moveWorld) waitRequested() bool {
	w.mover.mu.Lock()
	defer w.mover.mu.Unlock()
	hw := w.mover.waits[testComputer]
	return hw != nil && hw.req != nil
}

func (w *moveWorld) untilRequested() {
	w.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !w.waitRequested() {
		if time.Now().After(deadline) {
			w.t.Fatal("the abandon's request never reached the wait")
		}
		time.Sleep(time.Millisecond)
	}
}

// An abandon after the hold succeeded is an ordinary refused act: busy, not "the
// wait ends". The move goes on and completes.
func TestAnAbandonDuringTheForwardStepsIsRefusedBusyAndTheMoveCompletes(t *testing.T) {
	w, _ := busyWorld(t, 1, BusyReading{Busy: true}, nil)
	pause := w.pauseAfter(StepChecksum)
	out := make(chan error, 1)
	go func() { _, err := w.move(); out <- err }()
	pause.waitReached(t)
	_, err := w.mover.PrepareAbandon(context.Background(), testComputer, 1)
	if !errors.Is(err, ErrMoveBusy) || errors.Is(err, ErrWaitCancelled) {
		t.Fatalf("abandon after the hold = %v, want ErrMoveBusy and not ErrWaitCancelled", err)
	}
	close(pause.release)
	select {
	case err := <-out:
		if err != nil {
			t.Fatalf("move = %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the move never ended")
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != "node-a" {
		t.Fatalf("row %+v", p)
	}
}

// The abandon lands while an ask is succeeding: the hold goes ahead, the abandon
// is refused busy; never the false answer.
func TestAnAbandonRacingASucceedingAskIsRefusedBusy(t *testing.T) {
	w, sb := busyWorld(t, 1, BusyReading{Busy: true}, nil)
	abandoned := make(chan error, 1)
	sb.onAsk = func(n int) {
		if n != 2 {
			return
		}
		go func() { _, err := w.mover.PrepareAbandon(context.Background(), testComputer, 1); abandoned <- err }()
		w.untilRequested() // the request is in before the ask answers
	}
	if _, err := w.move(); err != nil {
		t.Fatalf("move = %v", err)
	}
	select {
	case err := <-abandoned:
		if !errors.Is(err, ErrMoveBusy) || errors.Is(err, ErrWaitCancelled) {
			t.Fatalf("abandon = %v, want ErrMoveBusy", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the abandon never answered")
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != "node-a" || p.Stuck != "" {
		t.Fatalf("row %+v", p)
	}
}

// The abandon is in before the next ask: the move ends unheld, the computer
// runs, and the abandon is told so.
func TestAnAbandonBeforeTheNextAskEndsTheMoveUnheld(t *testing.T) {
	w, sb := busyWorld(t, -1, BusyReading{Busy: true}, nil)
	abandoned := make(chan error, 1)
	first := true
	w.mover.Sleep = func(ctx context.Context, d time.Duration) error {
		if first {
			first = false
			go func() { _, err := w.mover.PrepareAbandon(context.Background(), testComputer, 1); abandoned <- err }()
			w.untilRequested()
		}
		return nil
	}
	rc, err := w.move()
	if !errors.Is(err, ErrWaitCancelled) || rc.Outcome != "abandoned" {
		t.Fatalf("move = %v, receipt %+v", err, rc)
	}
	select {
	case err := <-abandoned:
		if !errors.Is(err, ErrWaitCancelled) {
			t.Fatalf("abandon = %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the abandon never answered")
	}
	if sb.askCount() != 1 {
		t.Fatalf("asks = %d: the loop asked again after the abandon", sb.askCount())
	}
	w.assertNeverPaused()
}

// The wait is visible: its own step, with the ask count, while the move runs.
func TestTheWaitIsAStepWithTheAskCount(t *testing.T) {
	w, _ := busyWorld(t, 2, BusyReading{Busy: true}, nil)
	var seen string
	w.mover.Sleep = func(ctx context.Context, d time.Duration) error {
		rc, _, _ := w.mover.Receipts.Load(testComputer)
		for _, s := range rc.Steps {
			if s.Step == "waiting_idle" {
				seen = s.Detail
			}
		}
		return nil
	}
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(seen, "ask 2 of 4") || rcOutcome(w) != "moved" {
		t.Fatalf("the receipt during the wait said %q", seen)
	}
}

func rcOutcome(w *moveWorld) string { return w.savedOutcome() }

// A vmctl that died in the wait leaves holding@hold on a RUNNING computer; both
// exits from that row are correct.
func TestFromAWaitThatDiedBothExitsAreCorrect(t *testing.T) {
	dead := func() *moveWorld {
		w, _ := busyWorld(t, -1, BusyReading{Busy: true}, nil)
		w.mover.Sleep = func(ctx context.Context, d time.Duration) error { return errCrashed }
		if _, err := w.move(); !errors.Is(err, errCrashed) {
			t.Fatalf("move = %v", err)
		}
		return w
	}
	t.Run("abandon", func(t *testing.T) {
		w := dead()
		w.mover.Sleep = func(context.Context, time.Duration) error { return nil }
		if _, err := w.mover.Abandon(context.Background(), testComputer, w.row().Epoch); err != nil {
			t.Fatalf("abandon = %v", err)
		}
		p := w.row()
		if p.State != placement.StatePlaced || p.SiteID != placement.DefaultHomeSiteID || p.Stuck != "" || !w.homeRunning() || w.siteRunning() {
			t.Fatalf("row %+v, home running %v", p, w.homeRunning())
		}
	})
	t.Run("resume", func(t *testing.T) {
		w := dead()
		w.mover.Sleep = func(context.Context, time.Duration) error { return nil }
		w.wrapped[placement.DefaultHomeSiteID] = w.home // idle now: the plain host
		if _, err := w.mover.Resume(context.Background(), testComputer, w.row().Epoch, MoveRequest{ComputerID: testComputer, TargetSite: "node-a"}); err != nil {
			t.Fatalf("resume = %v", err)
		}
		if p := w.row(); p.State != placement.StatePlaced || p.SiteID != "node-a" || p.Stuck != "" || !w.siteRunning() {
			t.Fatalf("row %+v", p)
		}
	})
}

// A site source whose guest cannot be bound again after a busy refusal is stuck
// at the hold with the reason, never `busy` with a clean row.
type unbindable struct{ MoveEndpoint }

func (u unbindable) QuiesceAndHold(context.Context, MoveComputer, int64, int64, bool) (ImageInfo, error) {
	return ImageInfo{}, ErrComputerBusy
}
func (u unbindable) Status(ctx context.Context, c MoveComputer, e int64) (EndpointStatus, error) {
	st, err := u.MoveEndpoint.Status(ctx, c, e)
	st.GuestAddress = ""
	return st, err
}

func TestARunningSiteGuestThatCannotBeBoundAfterABusyAskIsStuckNotBusy(t *testing.T) {
	w := newMoveWorld(t)
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.wrapped["node-a"] = unbindable{MoveEndpoint: w.client}
	_, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch})
	w.failedAt(StepHold, err)
	if errors.Is(err, ErrComputerBusy) || w.savedOutcome() != "stuck" {
		t.Fatalf("err %v, outcome %q: reported busy with the guest unbound", err, w.savedOutcome())
	}
	if !strings.Contains(err.Error(), "could not be bound") {
		t.Fatalf("the reason is not given: %v", err)
	}
}

// A move to home never reads the sites table to pass the work check.
func TestTheWorkCheckOfAMoveToHomeReadsNoTable(t *testing.T) {
	w := newMoveWorld(t)
	r := &moveRun{m: &Mover{Class: platformClass, RelayAllows: relayNothing}, dst: w.home, req: MoveRequest{TargetSite: "anywhere"}}
	if err := r.siteCarriesTheWork(context.Background()); err != nil { // a nil Store would panic on any read
		t.Fatal(err)
	}
}

// ?wait=1 on a move does not depend on the request's context.
func TestAWaitingMoveThatIsHungUpOnStillCompletes(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := moveHandler(t, w)
	pause := w.pauseAfter(StepRouteLag)
	ctx, hangUp := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		rec := serve(h, "POST", "/internal/vmctl/computers/"+testComputer+"/move?wait=1", `{"target_site":"node-a","expected_epoch":1}`, "127.0.0.1:5000", func(r *http.Request) {
			r.Header.Set(hostauth.Header, opToken)
			*r = *r.WithContext(ctx)
		})
		done <- rec.Code
	}()
	pause.waitReached(t)
	hangUp()
	close(pause.release)
	select {
	case code := <-done:
		if code != http.StatusOK {
			t.Fatalf("move?wait=1 = %d", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("never answered")
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != "node-a" {
		t.Fatalf("row %+v", p)
	}
}

func TestAWaitCancelledAnswerIsAConflictNotA500(t *testing.T) {
	rec := httptest.NewRecorder()
	writeMoveResult(rec, MoveReceipt{}, ErrWaitCancelled)
	if rec.Code != http.StatusConflict {
		t.Fatalf("code = %d", rec.Code)
	}
}
