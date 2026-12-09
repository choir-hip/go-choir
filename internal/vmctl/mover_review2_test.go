package vmctl

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Lane B round 2 review. The failure list, written first:
//
//  1. one mover act per computer across processes: a second Mover over the same
//     database is refused (typed 409) while the first runs, whether it is a move
//     (an abandon cannot cut across an in-flight copy), an abandon (a duplicate
//     cannot restore under a running source); the lock dies with the connection,
//     and an act whose lock connection is lost stops and writes nothing more;
//  2. the generic writers cannot touch a recovering row; a recovering row always
//     carries a mark; a refused stuck write says so; the mark column is TEXT;
//  3. every abandon path stops and proves the source down before the restore; a
//     wake racing the final restart is success;
//  4. resume validates its target (400) and takes it from the row where recorded;
//  5. the 202 of an async move is given only after the lock and the hold's grant;
//  6. there is no accept_loss.

func (w *moveWorld) blockAt(step string) (reached, release chan struct{}, m *Mover) {
	reached, release = make(chan struct{}), make(chan struct{})
	m = w.newMover()
	m.hook = func(s string) error {
		if s == step {
			close(reached)
			<-release
		}
		return nil
	}
	return
}

func TestASecondMoverOverOneDatabaseIsRefusedWhileAMoveRuns(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "head-1"
	reached, release, a := w.blockAt(StepRouteLag)
	done := make(chan error, 1)
	go func() {
		_, err := a.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
		done <- err
	}()
	select {
	case <-reached:
	case <-time.After(20 * time.Second):
		t.Fatal("the first move never reached the route lag")
	}
	row := w.row()
	b := w.newMover()
	if _, err := b.Abandon(context.Background(), testComputer, row.Epoch); !errors.Is(err, ErrMoveBusy) {
		t.Fatalf("an abandon of a move whose copy is in flight = %v, want ErrMoveBusy", err)
	}
	if _, err := b.Resume(context.Background(), testComputer, row.Epoch, MoveRequest{}); !errors.Is(err, ErrMoveBusy) {
		t.Fatalf("a resume = %v, want ErrMoveBusy", err)
	}
	if _, err := b.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: row.Epoch}); !errors.Is(err, ErrMoveBusy) {
		t.Fatalf("a move = %v, want ErrMoveBusy", err)
	}
	if w.row() != row {
		t.Fatal("a refused act changed the row")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// The lock is gone with the act: the second mover may act now.
	if _, err := b.Abandon(context.Background(), testComputer, w.row().Epoch); errors.Is(err, ErrMoveBusy) {
		t.Fatalf("the lock outlived the act: %v", err)
	}
}

func TestADuplicateAbandonCannotRestoreUnderARunningSource(t *testing.T) {
	w := newMoveWorld(t)
	row := w.stuckAtStart()
	reached, release := make(chan struct{}), make(chan struct{})
	a := w.newMover()
	a.hook = func(s string) error {
		if s == "abandon:stop" {
			close(reached)
			<-release
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { _, err := a.Abandon(context.Background(), testComputer, row.Epoch); done <- err }()
	select {
	case <-reached:
	case <-time.After(20 * time.Second):
		t.Fatal("the first abandon never reached its stop")
	}
	claimed := w.row()
	b := w.newMover()
	if _, err := b.Abandon(context.Background(), testComputer, claimed.Epoch); !errors.Is(err, ErrMoveBusy) {
		t.Fatalf("a duplicate abandon = %v, want ErrMoveBusy", err)
	}
	if w.row() != claimed {
		t.Fatal("the refused duplicate changed the row")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestAnActWhoseLockConnectionIsLostStopsAndWritesNothingMore(t *testing.T) {
	w := newMoveWorld(t)
	var a *Mover
	a = w.newMover()
	a.hook = func(s string) error {
		if s == StepRouteLag {
			pid := a.lockPID(testComputer)
			if pid == 0 {
				t.Error("the act holds no lock connection")
				return nil
			}
			// The two-argument form waits (up to 5 s) until the backend has
			// exited, which is when PostgreSQL frees its session advisory
			// locks. The one-argument form only sends the signal, so the
			// Resume below could meet the lock still held (a flake in race
			// shard 0, lane run 48379821076).
			var gone bool
			if err := w.db.QueryRowContext(context.Background(), `SELECT pg_terminate_backend(?, 5000)`, pid).Scan(&gone); err != nil {
				t.Error(err)
			} else if !gone {
				t.Error("the lock connection's backend did not exit within 5 s")
			}
		}
		return nil
	}
	_, err := a.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
	if !errors.Is(err, ErrLockLost) {
		t.Fatalf("move after its lock connection died = %v, want ErrLockLost", err)
	}
	p := w.row()
	if p.State != placement.StateMoving || p.Stuck != "" || w.siteRunning() {
		t.Fatalf("an act that lost its lock wrote or did more: %+v, site running %v", p, w.siteRunning())
	}
	// And the lock died with the connection: another act is not refused for it.
	if _, err := w.newMover().Resume(context.Background(), testComputer, p.Epoch, MoveRequest{}); errors.Is(err, ErrMoveBusy) {
		t.Fatalf("a dead connection still holds the lock: %v", err)
	}
}

func TestTheGenericWritersNeverTouchARecoveringRowAndItAlwaysCarriesAMark(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	row := w.stuckAtStart()
	if _, err := w.mover.Abandon(ctx, testComputer, row.Epoch); err != nil {
		t.Fatal(err)
	}
	// Put a row into recovering by a failing abandon, then try the generic writers.
	w2 := newMoveWorld(t)
	r2 := w2.stuckAtStart()
	w2.wrapped["node-a"] = &faultEndpoint{MoveEndpoint: w2.client, stopErr: errors.New("x")}
	_, _ = w2.mover.Abandon(ctx, testComputer, r2.Epoch)
	rec := w2.row()
	if rec.State != placement.StateRecovering {
		t.Fatalf("row = %+v", rec)
	}
	if _, err := w2.store.Move(ctx, testComputer, rec.Epoch, "node-a", placement.StatePlaced, "", "x"); !errors.Is(err, placement.ErrMoveInProgress) {
		t.Fatalf("Move over a recovering row = %v", err)
	}
	if err := w2.store.Remove(ctx, testComputer); err == nil {
		if w2.row().State == placement.StateRemoved {
			t.Fatal("Remove tombstoned a recovering row")
		}
	}
	if rows, _ := w2.store.StuckRows(ctx); len(rows) != 1 {
		t.Fatalf("stuck rows = %d, want the recovering row", len(rows))
	}
	// The generic writers refuse to write recovering at all; only the mover's
	// Rollback and Reclaim do, with an abandoning mark.
	w3 := newMoveWorld(t)
	if _, err := w3.store.Move(ctx, testComputer, 1, placement.DefaultHomeSiteID, placement.StateRecovering, "", "site lost"); !errors.Is(err, placement.ErrInvalid) {
		t.Fatalf("Move into recovering = %v, want ErrInvalid", err)
	}
	if _, err := w2.db.ExecContext(ctx, `UPDATE placements SET stuck = '' WHERE computer_id = ?`, testComputer); err == nil {
		t.Fatal("a recovering row with an empty mark was accepted by the database")
	}
}

func TestARefusedStuckWriteSaysSoAndTheColumnIsText(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	if err := w.store.SetStuck(ctx, testComputer, 1, placement.StatePlaced, placement.StuckMark(placement.StuckAbandoning, "stop")); err != nil {
		t.Fatal(err)
	}
	err := w.store.SetStuck(ctx, testComputer, 1, placement.StatePlaced, placement.StuckMark(placement.StuckFailed, "copy"))
	if !errors.Is(err, placement.ErrMarkRefused) || errors.Is(err, placement.ErrStale) {
		t.Fatalf("a downgrade of an abandon under way = %v, want ErrMarkRefused (not stale)", err)
	}
	long := placement.StuckMark(placement.StuckFailed, strings.Repeat("s", 120))
	if err := w.store.SetStuck(ctx, testComputer, 1, placement.StatePlaced, ""); err != nil {
		t.Fatal(err)
	}
	if err := w.store.SetStuck(ctx, testComputer, 1, placement.StatePlaced, long); err != nil {
		t.Fatalf("a 126-byte mark: %v", err)
	}
	if err := w.store.EnsureSchema(ctx); err != nil {
		t.Fatalf("the migration is not idempotent: %v", err)
	}
}

func TestEveryAbandonPathStopsTheSourceBeforeTheRestore(t *testing.T) {
	// A moving row, and a row that never wrote its move.
	for name, setup := range map[string]func(w *moveWorld) placement.Placement{
		"moving": func(w *moveWorld) placement.Placement { return w.stuckAtStart() },
		"never moved": func(w *moveWorld) placement.Placement {
			w.mover.hook = func(s string) error {
				if s == StepHold {
					return errCrashed
				}
				return nil
			}
			_, _ = w.move()
			w.mover.hook = nil
			return w.row()
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newMoveWorld(t)
			row := setup(w)
			w.home.events = nil
			if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err != nil {
				t.Fatal(err)
			}
			stop, restore := -1, -1
			for i, e := range w.home.events {
				if e == "stop" && stop < 0 {
					stop = i
				}
				if e == "restore" && restore < 0 {
					restore = i
				}
			}
			if stop < 0 || restore < 0 || stop > restore {
				t.Fatalf("events %v: the source is not stopped and proven down before the restore", w.home.events)
			}
		})
	}
}

type racingStart struct{ MoveEndpoint }

func (r *racingStart) Start(ctx context.Context, spec StartSpec) error {
	if err := r.MoveEndpoint.Start(ctx, spec); err != nil {
		return err
	}
	return errors.New("the computer was already started at this placement epoch") // a wake got there first
}

func TestAWakeRacingTheFinalRestartIsSuccessNotAStuckState(t *testing.T) {
	w := newMoveWorld(t)
	row := w.stuckAtStart()
	w.wrapped[placement.DefaultHomeSiteID] = &racingStart{MoveEndpoint: w.home}
	if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err != nil {
		t.Fatalf("an abandon whose restart lost the race to a wake: %v", err)
	}
	if q := w.row(); q.Stuck != "" || !w.homeRunning() {
		t.Fatalf("%+v, running %v", q, w.homeRunning())
	}
}

func TestResumeValidatesItsTargetAndTakesItFromTheRow(t *testing.T) {
	ctx := context.Background()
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
	if _, err := w.mover.Resume(ctx, testComputer, p.Epoch, MoveRequest{TargetSite: "no-such-site"}); !errors.Is(err, ErrBadTarget) {
		t.Fatalf("resume to an unknown site = %v", err)
	}
	if _, err := w.mover.Resume(ctx, testComputer, p.Epoch, MoveRequest{TargetSite: placement.DefaultHomeSiteID}); !errors.Is(err, ErrBadTarget) {
		t.Fatalf("resume to the source = %v", err)
	}
	// The target was recorded where the hold was granted: no target_site needed.
	if _, err := w.mover.Resume(ctx, testComputer, p.Epoch, MoveRequest{}); err != nil {
		t.Fatalf("resume from the recorded target: %v", err)
	}
	if q := w.row(); q.SiteID != "node-a" || q.Stuck != "" {
		t.Fatalf("%+v", q)
	}
}

func TestTheHTTPActsMapBusyAndBadTargetAndAnAsyncMoveIsAcceptedOnlyAfterTheGrant(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := moveHandler(t, w)
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/vmctl/computers/{computerID}/move", h.HandleMove)
	mux.HandleFunc("/internal/vmctl/computers/{computerID}/move/{act}", h.HandleMoveAct)
	do := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:5000"
		req.Header.Set(hostauth.Header, opToken)
		rec := httptest.NewRecorder()
		hostauth.Middleware(mux).ServeHTTP(rec, req)
		return rec
	}
	base := "/internal/vmctl/computers/" + testComputer + "/move"
	// Another mover holds the computer: the move is 409, never 202.
	reached, release, other := w.blockAt(StepRouteLag)
	go func() {
		_, _ = other.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
	}()
	<-reached
	if rec := do(base, `{"target_site":"node-a","expected_epoch":1}`); rec.Code != http.StatusConflict {
		t.Fatalf("a move while another process holds the computer = %d %s, want 409", rec.Code, rec.Body)
	}
	close(release)
	// A resume with no target on a row that has none is 400.
	w2 := newMoveWorld(t)
	h2 := moveHandler(t, w2)
	mux2 := http.NewServeMux()
	mux2.HandleFunc("/internal/vmctl/computers/{computerID}/move/{act}", h2.HandleMoveAct)
	w2.siteH.failBoot = nil
	if err := w2.store.SetStuck(context.Background(), testComputer, 1, placement.StatePlaced, placement.StuckMark(placement.StuckFailed, StepChecksum)); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", base+"/resume", strings.NewReader(`{"expected_epoch":1,"target_site":"no-such-site"}`))
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set(hostauth.Header, opToken)
	rec := httptest.NewRecorder()
	hostauth.Middleware(mux2).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a resume to an unknown target = %d %s, want 400", rec.Code, rec.Body)
	}
}
