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
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Lane B round 4 follow-up. Each item was checked first; the ones that were
// already handled are pinned by a test here, the others are fixed. The list,
// written first:
//
//  A. an abandon restarts the source through the real gate on home, and through a
//     real site controller, with no checksum (the restart is exempt: the row is
//     placed, not moving, and Restart skips the verified-epoch rule);
//  B. a reclaim of a hold that never moved the image aside restores as success;
//  C. tape_ahead exists only on a moving row (its exit is resume); a missing head
//     is not tape_ahead; the post-fence divergence is its own kind;
//  D. the schema step at steady state drops and adds nothing;
//  E. health counts rows that need an operator, not a healthy move in flight, and
//     queries outside its mutex;
//  F. every abandon path pushes and awaits the fence; a source that runs refuses
//     the start; a lost lock refuses before the refusal is written;
//  G. a generic writer meeting a move gets a typed error; a refused mark is 409;
//  H. an oversize partial copy is discarded; lockPID of nothing is 0.

type stubTarget struct{ MoveEndpoint }

func (stubTarget) Stop(ctx context.Context, c MoveComputer, e int64) error { return nil }

func TestAAnAbandonRestartsTheSourceThroughTheRealGateOnHome(t *testing.T) {
	f, hc, c, _, _ := homeHostFixture(t)
	ctx := context.Background()
	f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)
	const sum4 = "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8"
	if err := hc.images.WriteChunk(c.VMID, 1, 4, 0, []byte("abcd"), false, 0); err != nil {
		t.Fatal(err)
	}
	if err := hc.images.Finish(c.VMID, 1, 4, sum4); err != nil {
		t.Fatal(err)
	}
	if _, err := hc.QuiesceAndHold(ctx, c.VMID, c.ComputerID, 1, 2, true); err != nil {
		t.Fatal(err)
	}
	moving, err := f.store.BeginMove(ctx, c.ComputerID, 1, placement.DefaultHomeSiteID, "node-a", "move:x head:h sha:"+sum4)
	if err != nil {
		t.Fatal(err)
	}
	fence, _ := newFenceClient(t)
	local := NewLocalEndpoint(placement.DefaultHomeSiteID, f.reg, hc)
	m := &Mover{Store: f.store, Fence: fence, Tape: &fakeTape{head: "h"}, Minter: &recordingMinter{},
		Computer: func(context.Context, string) (MoveComputer, error) { return c, nil },
		Endpoints: func(_ context.Context, id string) (MoveEndpoint, error) {
			if id == placement.DefaultHomeSiteID {
				return local, nil
			}
			return stubTarget{}, nil
		},
		Logf: func(string, ...any) {}, Sleep: func(context.Context, time.Duration) error { return nil }}
	before := len(f.mgr.boots) + len(f.mgr.resumes)
	if _, err := m.Abandon(ctx, c.ComputerID, moving.Epoch); err != nil {
		t.Fatalf("an abandon through the real gate on home: %v", err)
	}
	if p, _ := f.store.Get(ctx, c.ComputerID); p.State != placement.StatePlaced || p.Stuck != "" || p.SiteID != placement.DefaultHomeSiteID {
		t.Fatalf("row = %+v", p)
	}
	if len(f.mgr.boots)+len(f.mgr.resumes) <= before {
		t.Fatal("the source was not started")
	}
}

func TestAAnAbandonRestartsTheSourceOnARealSiteController(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.home.startErr = errors.New("home cannot start")
	_, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch})
	w.failedAt(StepStart, err)
	row := w.row()
	if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err != nil {
		t.Fatalf("an abandon whose source is a real site: %v", err)
	}
	if q := w.row(); q.State != placement.StatePlaced || q.SiteID != "node-a" || q.Stuck != "" || !w.siteRunning() {
		t.Fatalf("%+v, site running %v", q, w.siteRunning())
	}
}

func TestBAReclaimOfAHoldThatNeverMovedTheImageAsideRestoresAsSuccess(t *testing.T) {
	w := newMoveWorld(t)
	pm, err := w.mover.Prepare(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
	if err != nil {
		t.Fatal(err)
	}
	pm.Cancel() // the grant is written, the image never moved
	row := w.row()
	if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err != nil {
		t.Fatalf("reclaim with the image still in place: %v", err)
	}
	if q := w.row(); q.State != placement.StatePlaced || q.Stuck != "" || !w.homeRunning() {
		t.Fatalf("%+v", q)
	}
}

func TestCTapeAheadIsOnlyEverOnAMovingRowAndAMissingHeadIsNotTapeAhead(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	// Not on a placed row, not on a recovering row.
	if err := w.store.SetStuck(ctx, testComputer, 1, placement.StatePlaced, placement.StuckMark(placement.StuckTapeAhead, "abandon")); !errors.Is(err, placement.ErrMarkRefused) {
		t.Fatalf("tape_ahead on a placed row = %v", err)
	}
	w2 := newMoveWorld(t)
	row := w2.stuckAtStart()
	w2.tape.head = "head-2"
	_, _ = w2.mover.Abandon(ctx, testComputer, row.Epoch)
	if p := w2.row(); p.State != placement.StateMoving || !strings.HasPrefix(p.Stuck, placement.StuckTapeAhead) {
		t.Fatalf("a refused abandon of a moving row = %+v, want tape_ahead on the moving row", p)
	}
	// The post-fence divergence is its own kind, on the recovering row.
	w3 := newMoveWorld(t)
	r3 := w3.stuckAtStart()
	w3.wrapped["node-a"] = &faultEndpoint{MoveEndpoint: w3.client, onStop: func() { w3.tape.head = "head-2" }}
	_, _ = w3.mover.Abandon(ctx, testComputer, r3.Epoch)
	if p := w3.row(); p.State != placement.StateRecovering || !strings.HasPrefix(p.Stuck, placement.StuckDiverged) {
		t.Fatalf("a divergence after the fence = %+v, want diverged@… on a recovering row", p)
	}
	if err := w3.store.SetStuck(ctx, testComputer, w3.row().Epoch, placement.StateRecovering, placement.StuckMark(placement.StuckTapeAhead, "abandon")); !errors.Is(err, placement.ErrMarkRefused) {
		t.Fatalf("tape_ahead onto a recovering row = %v", err)
	}
	// A moving row with no recorded head: nothing appended, so not tape_ahead.
	w4 := newMoveWorld(t)
	if _, err := w4.store.Move(ctx, testComputer, 1, "node-a", placement.StatePlaced, "", "x"); err != nil {
		t.Fatal(err)
	}
	moving, err := w4.store.BeginMove(ctx, testComputer, 2, "node-a", placement.DefaultHomeSiteID, "move:nohead")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w4.mover.Abandon(ctx, testComputer, moving.Epoch)
	if p := w4.row(); strings.HasPrefix(p.Stuck, placement.StuckTapeAhead) {
		t.Fatalf("a missing head was marked %q: nothing appended", p.Stuck)
	}
}

func TestDTheSchemaStepAtSteadyStateDropsAndAddsNothing(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	oid := func() (id int64) {
		if err := w.db.QueryRowContext(ctx, `SELECT oid::bigint FROM pg_constraint WHERE conname='placements_recovering_marked'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return
	}
	before := oid()
	if err := w.store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if oid() != before {
		t.Fatal("EnsureSchema dropped and re-added the constraint at steady state")
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- w.store.EnsureSchema(ctx) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a concurrent start: %v", err)
		}
	}
	if oid() != before {
		t.Fatal("the constraint changed under concurrent starts")
	}
}

func TestEHealthCountsRowsThatNeedAnOperatorNotAMoveInFlight(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "h"
	reached, release, a := w.blockAt(StepRouteLag)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = a.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
	}()
	<-reached
	if n := len(w.mover.StuckMoves(context.Background())); n != 0 {
		t.Fatalf("a healthy move in flight is counted as stuck (%d)", n)
	}
	close(release)
	<-done
	// A move whose process died (a crash, the lock gone) does need an operator.
	w2 := newMoveWorld(t)
	w2.mover.hook = func(s string) error {
		if s == StepRouteLag {
			return errCrashed
		}
		return nil
	}
	_, _ = w2.move()
	if n := len(w2.mover.StuckMoves(context.Background())); n != 1 {
		t.Fatalf("a crashed move is not counted (%d)", n)
	}
}

func TestEHealthQueriesOutsideItsMutex(t *testing.T) {
	w := newMoveWorld(t)
	h := &Handler{mover: w.mover}
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	h.stuckCount = func(ctx context.Context) int {
		select {
		case started <- struct{}{}:
		default:
		}
		<-gate
		return 0
	}
	go h.coldMoveStuck(context.Background())
	<-started
	got := make(chan int, 1)
	go func() { got <- h.coldMoveStuck(context.Background()) }()
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("a second health request waited for the first's query: one query, the others serve the cache")
	}
	close(gate)
}

func TestFEveryAbandonPathPushesTheFenceIncludingAReclaim(t *testing.T) {
	w := newMoveWorld(t)
	pm, err := w.mover.Prepare(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
	if err != nil {
		t.Fatal(err)
	}
	pm.Cancel()
	row := w.row()
	w.fh.mu.Lock()
	before := len(w.fh.pushes)
	w.fh.mu.Unlock()
	if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err != nil {
		t.Fatal(err)
	}
	w.fh.mu.Lock()
	defer w.fh.mu.Unlock()
	if len(w.fh.pushes) <= before {
		t.Fatal("a reclaim wrote the next epoch and never told the gateway")
	}
	if int64(w.fh.pushes[before]["epoch"].(float64)) != row.Epoch+1 {
		t.Fatalf("push = %v, want epoch %d", w.fh.pushes[before], row.Epoch+1)
	}
}

type runningSource struct {
	MoveEndpoint
	on *bool
}

func (r *runningSource) Status(ctx context.Context, c MoveComputer, e int64) (EndpointStatus, error) {
	st, err := r.MoveEndpoint.Status(ctx, c, e)
	if *r.on {
		st.Running = true
	}
	return st, err
}

func TestFTheTargetIsNotStartedWhileTheSourceRuns(t *testing.T) {
	w := newMoveWorld(t)
	on := false
	w.wrapped[placement.DefaultHomeSiteID] = &runningSource{MoveEndpoint: w.home, on: &on}
	w.mover.hook = func(s string) error {
		if s == StepCopy {
			on = true
		}
		return nil
	}
	_, err := w.move()
	w.failedAt(StepStart, err)
	if w.siteRunning() {
		t.Fatal("the target started while the source said it was running")
	}
}

func TestFARefusalIsNotWrittenWhenTheLockIsGone(t *testing.T) {
	w := newMoveWorld(t)
	row := w.stuckAtStart()
	var m *Mover
	m = w.newMover()
	w.tape.next = func(call int) string {
		_, _ = w.db.ExecContext(context.Background(), `SELECT pg_terminate_backend(?)`, m.lockPID(testComputer))
		return "head-2"
	}
	_, _ = m.Abandon(context.Background(), testComputer, row.Epoch)
	if p := w.row(); strings.HasPrefix(p.Stuck, placement.StuckTapeAhead) {
		t.Fatalf("an act that lost its lock wrote %q", p.Stuck)
	}
}

func TestGAGenericWriterMeetingAMoveGetsATypedError(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	row := w.stuckAtStart()
	if err := w.store.Remove(ctx, testComputer); !errors.Is(err, placement.ErrMoveInProgress) || errors.Is(err, placement.ErrStale) {
		t.Fatalf("Remove over a moving row = %v", err)
	}
	if _, err := w.store.Move(ctx, testComputer, row.Epoch, "node-a", placement.StatePlaced, "", "x"); !errors.Is(err, placement.ErrMoveInProgress) {
		t.Fatalf("Move over a moving row = %v", err)
	}
	// A stale epoch on an ordinary row is still ErrStale.
	w2 := newMoveWorld(t)
	if _, err := w2.store.Move(ctx, testComputer, 9, "node-a", placement.StatePlaced, "", "x"); !errors.Is(err, placement.ErrStale) {
		t.Fatalf("Move at a wrong epoch = %v", err)
	}
}

func TestGAnActThatMeetsARefusedMarkIs409AndATargetEqualToTheSourceIsRefused(t *testing.T) {
	rec := httptest.NewRecorder()
	writeMoveResult(rec, MoveReceipt{}, errors.New("x: "+placement.ErrMarkRefused.Error()))
	_ = rec
	rec = httptest.NewRecorder()
	writeMoveResult(rec, MoveReceipt{}, errorsJoinMark())
	if rec.Code != http.StatusConflict {
		t.Fatalf("ErrMarkRefused = %d, want 409", rec.Code)
	}
	w := newMoveWorld(t)
	if _, err := w.mover.Prepare(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: 1}); !errors.Is(err, ErrAlreadyPlaced) {
		t.Fatalf("a move to the source = %v", err)
	}
}

func errorsJoinMark() error { return &wrapped{placement.ErrMarkRefused} }

type wrapped struct{ err error }

func (w *wrapped) Error() string { return "act: " + w.err.Error() }
func (w *wrapped) Unwrap() error { return w.err }

func TestHAnOversizePartialCopyIsDiscardedAndTheLockOfNothingIsZero(t *testing.T) {
	s := newImageStore(t.TempDir())
	dir := filepath.Join(s.root, "vm1")
	_ = os.MkdirAll(dir, 0o750)
	// A partial image of this epoch and size that is longer than the size, with wrong content.
	if err := s.WriteChunk("vm1", 4, 4, 0, []byte("abcd"), false, 0); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(filepath.Join(dir, incomingFile), os.O_WRONLY, 0)
	_, _ = f.WriteAt([]byte("XXXXXXXXXXXX"), 0)
	f.Close()
	const sum4 = "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8"
	if err := s.Finish("vm1", 4, 4, sum4); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("finish over a corrupted partial = %v", err)
	}
	if n, _ := s.Received("vm1", 4, 4); n != 0 {
		t.Fatalf("the corrupted partial was kept (%d bytes)", n)
	}
	if (&Mover{}).lockPID("nothing") != 0 {
		t.Fatal("lockPID of nothing is not 0")
	}
	pm := &Mover{Store: nil}
	_ = pm
}

func TestIAThePlacedImageChecksumIsInsideTheSignedBody(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	// An instruction signed for one start body does not cover another that differs
	// only in the image checksum.
	signedFor := strings.Replace(startBody, `"computer"`, `"image_sha256":"aa","computer"`, 1)
	other := strings.Replace(startBody, `"computer"`, `"image_sha256":"bb","computer"`, 1)
	status, _ := f.call("POST", "/internal/site/start", other, f.signed("start", "c1", 2, "node-a", signedFor))
	if status != http.StatusUnauthorized {
		t.Fatalf("a start whose checksum was altered after signing = %d, want 401", status)
	}
}
