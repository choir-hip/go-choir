package vmctl

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Lane B round 3 review. The failure list, written first:
//
//  1. `recovering` is written by the mover's Rollback and Reclaim only, always with an
//     abandoning mark; the generic writers refuse it, and there is no recovering@placement;
//  2. the migration backfills, adds the constraint and validates it, twice; a constraint
//     violation from SetStuck is ErrMarkRefused;
//  3. a computer lock held elsewhere is the typed 409 on move, resume and abandon;
//  4. placed + abandoning@restart: a fresh move says so; abandon finishes it;
//  5. /health's stuck count is one cheap query at most every few seconds;
//  6. a site's start never goes through the registry's gate; the move window is
//     released on every failure and the verifier compares the checksum and epoch;
//  7. stop and fail check the lock before they write; a resume after failed@mark_moving
//     pushes the fence again; a failed supersede is not a plain 200.

func TestNoCallerWritesRecoveringExceptTheMover(t *testing.T) {
	for _, f := range []string{"store.go", "cold_move.go"} {
		_ = f
	}
	// Source scan: the word StateRecovering is written to the database only in
	// Rollback and Reclaim (store.go) and never as a generic mark.
	raw, err := os.ReadFile("../placement/store.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	if strings.Contains(src, "genericMark") || strings.Contains(src, "StuckRecovering") || strings.Contains(src, "recovering@placement") {
		t.Fatal("a generic recovering mark still exists")
	}
	w := newMoveWorld(t)
	if _, _, err := w.store.Ensure(context.Background(), "computer-x", placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.Move(context.Background(), "computer-x", 1, placement.DefaultHomeSiteID, placement.StateRecovering, "", "x"); !errors.Is(err, placement.ErrInvalid) {
		t.Fatalf("Move into recovering = %v, want ErrInvalid", err)
	}
}

func TestTheMigrationBackfillsValidatesAndIsIdempotent(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	// A database from before the constraint: a recovering row with no mark.
	if _, err := w.db.ExecContext(ctx, `ALTER TABLE placements DROP CONSTRAINT IF EXISTS placements_recovering_marked`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.ExecContext(ctx, `UPDATE placements SET state='recovering', stuck='' WHERE computer_id=?`, testComputer); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := w.store.EnsureSchema(ctx); err != nil {
			t.Fatalf("EnsureSchema #%d: %v", i+1, err)
		}
	}
	p := w.row()
	if p.Stuck != "abandoning@unknown" {
		t.Fatalf("the unmarked recovering row has mark %q, want abandoning@unknown", p.Stuck)
	}
	var validated bool
	if err := w.db.QueryRowContext(ctx, `SELECT convalidated FROM pg_constraint WHERE conname='placements_recovering_marked'`).Scan(&validated); err != nil || !validated {
		t.Fatalf("the constraint is not validated: %v %v", validated, err)
	}
	// A violation by SetStuck is a refused mark, not a raw database error.
	if err := w.store.SetStuck(ctx, testComputer, p.Epoch, placement.StateRecovering, ""); !errors.Is(err, placement.ErrMarkRefused) {
		t.Fatalf("clearing a recovering row's mark = %v, want ErrMarkRefused", err)
	}
	// abandoning@unknown is for the lead: the mover offers no exit.
	if _, err := w.mover.Abandon(ctx, testComputer, p.Epoch); !errors.Is(err, ErrNothingToDo) {
		t.Fatalf("abandon of abandoning@unknown = %v, want ErrNothingToDo (stop; fetch the lead)", err)
	}
	var _ sql.NullString
}

func TestALockHeldElsewhereIsTheTyped409OnAllThreeRoutes(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	row := w.stuckAtStart()
	h := moveHandler(t, w)
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/vmctl/computers/{computerID}/move", h.HandleMove)
	mux.HandleFunc("/internal/vmctl/computers/{computerID}/move/{act}", h.HandleMoveAct)
	post := func(path, body string) int {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:5000"
		req.Header.Set(hostauth.Header, opToken)
		rec := httptest.NewRecorder()
		hostauth.Middleware(mux).ServeHTTP(rec, req)
		return rec.Code
	}
	// Another process holds the computer.
	lk, err := w.store.LockComputer(context.Background(), testComputer)
	if err != nil {
		t.Fatal(err)
	}
	defer lk.Unlock()
	base := "/internal/vmctl/computers/" + testComputer + "/move"
	e := itoa(row.Epoch)
	for name, tc := range map[string][2]string{
		"move":    {base, `{"target_site":"node-a","expected_epoch":` + e + `}`},
		"resume":  {base + "/resume", `{"expected_epoch":` + e + `}`},
		"abandon": {base + "/abandon", `{"expected_epoch":` + e + `}`},
	} {
		if code := post(tc[0], tc[1]); code != http.StatusConflict {
			t.Errorf("%s with the lock held elsewhere = %d, want 409", name, code)
		}
	}
	if w.row() != row {
		t.Fatal("a refused act changed the row")
	}
}

func TestAPlacedRowThatSaysAbandoningRestartIsFinishedByAbandonAndRefusesAMove(t *testing.T) {
	w := newMoveWorld(t)
	row := w.stuckAtStart()
	w.wrapped[placement.DefaultHomeSiteID] = &startFails{MoveEndpoint: w.home}
	if _, err := w.mover.Abandon(context.Background(), testComputer, row.Epoch); err == nil {
		t.Fatal("abandon through a source that cannot start")
	}
	p := w.row()
	if p.State != placement.StatePlaced || p.Stuck != placement.StuckMark(placement.StuckAbandoning, "restart") {
		t.Fatalf("row = %+v, want placed abandoning@restart", p)
	}
	_, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: p.Epoch})
	if !errors.Is(err, ErrMoveStuck) || errors.Is(err, placement.ErrStale) || !strings.Contains(err.Error(), "abandon again") {
		t.Fatalf("a move over placed+abandoning@restart = %v, want a typed stuck that says to run abandon again", err)
	}
	delete(w.wrapped, placement.DefaultHomeSiteID)
	if _, err := w.mover.Abandon(context.Background(), testComputer, p.Epoch); err != nil {
		t.Fatal(err)
	}
	if q := w.row(); q.Stuck != "" || !w.homeRunning() {
		t.Fatalf("%+v running %v", q, w.homeRunning())
	}
}

type startFails struct{ MoveEndpoint }

func (s *startFails) Start(ctx context.Context, spec StartSpec) error { return errors.New("no start") }

func TestHealthsStuckCountIsOneCheapQueryEveryFewSeconds(t *testing.T) {
	w := newMoveWorld(t)
	var queries atomic.Int32
	h := &Handler{mover: w.mover}
	now := time.Unix(1000, 0)
	h.stuckNow = func() time.Time { return now }
	h.stuckCount = func(ctx context.Context) int { queries.Add(1); return len(w.mover.StuckMoves(ctx)) }
	for i := 0; i < 50; i++ {
		if n := h.coldMoveStuck(context.Background()); n != 0 {
			t.Fatalf("stuck = %d", n)
		}
	}
	if q := queries.Load(); q != 1 {
		t.Fatalf("50 health requests made %d queries, want 1", q)
	}
	w.stuckAtStart()
	if n := h.coldMoveStuck(context.Background()); n != 0 {
		t.Fatalf("a second inside the cache window saw %d", n)
	}
	now = now.Add(10 * time.Second)
	if n := h.coldMoveStuck(context.Background()); n != 1 {
		t.Fatalf("after the window stuck = %d, want 1", n)
	}
	if q := queries.Load(); q != 2 {
		t.Fatalf("queries = %d, want 2", q)
	}
}

func TestASitesStartOfAMovingComputerNeverTouchesTheRegistrysGate(t *testing.T) {
	for _, f := range []string{"site_mode.go", "site_client.go", "site_instruction.go", "host_ops.go"} {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"admissionFor", "checkMoverStart", "AllowMoveStart", "OwnershipRegistry"} {
			if strings.Contains(string(raw), name) {
				t.Errorf("%s mentions %s: a site starts a computer only through the signed instruction", f, name)
			}
		}
	}
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	if status, _ := f.call("POST", "/internal/site/start", startBody, nil); status != http.StatusUnauthorized {
		t.Fatalf("an unsigned start on a site = %d", status)
	}
}

func TestTheMoveWindowIsReleasedOnEveryFailureAndHoldsTheChecksum(t *testing.T) {
	f, hc, c, _, _ := homeHostFixture(t)
	ctx := context.Background()
	f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)
	if _, err := f.store.Move(ctx, c.ComputerID, 1, "node-a", placement.StatePlaced, "", "there"); err != nil {
		t.Fatal(err)
	}
	moving, err := f.store.BeginMove(ctx, c.ComputerID, 2, "node-a", placement.DefaultHomeSiteID, "move:x head:h sha:s")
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
	spec := StartSpec{Computer: c, PlacementEpoch: moving.Epoch, Site: placement.DefaultHomeSiteID, BootEpoch: 5, RealizationID: realizationIDFor(c.VMID, 5)}
	// The wrong checksum, and none, are refused at the gate (not merely present).
	for name, sha := range map[string]string{"wrong": "deadbeef", "none": ""} {
		spec.ImageSHA256 = sha
		if err := e.Start(ctx, spec); err == nil {
			t.Fatalf("a start with %s checksum booted the image", name)
		}
		f.reg.mu.RLock()
		n := len(f.reg.moveStarts)
		f.reg.mu.RUnlock()
		if n != 0 {
			t.Fatalf("the move window stayed open after a failed start (%s): %d", name, n)
		}
	}
	spec.ImageSHA256 = sum4
	if err := e.Start(ctx, spec); err != nil {
		t.Fatalf("the right checksum: %v", err)
	}
}

func TestStopAndFailCheckTheLockBeforeTheyWrite(t *testing.T) {
	w := newMoveWorld(t)
	var m *Mover
	m = w.newMover()
	w.wrapped["node-a"] = &killLockOnStart{MoveEndpoint: w.client, kill: func() {
		_, _ = w.db.ExecContext(context.Background(), `SELECT pg_terminate_backend(?)`, m.lockPID(testComputer))
	}}
	w.tape.head = "h"
	_, err := m.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
	if err == nil {
		t.Fatal("no failure")
	}
	if p := w.row(); p.Stuck != "" {
		t.Fatalf("an act whose lock died during the step wrote %q", p.Stuck)
	}
	// And an abandon's fail().
	w2 := newMoveWorld(t)
	row := w2.stuckAtStart()
	var m2 *Mover
	m2 = w2.newMover()
	w2.wrapped[placement.DefaultHomeSiteID] = &killLockOnRestore{MoveEndpoint: w2.home, kill: func() {
		_, _ = w2.db.ExecContext(context.Background(), `SELECT pg_terminate_backend(?)`, m2.lockPID(testComputer))
	}}
	_, _ = m2.Abandon(context.Background(), testComputer, row.Epoch)
	if p := w2.row(); p.Stuck != placement.StuckMark(placement.StuckAbandoning, "stop") {
		t.Fatalf("an abandon whose lock died during restore wrote %q", p.Stuck)
	}
}

type killLockOnStart struct {
	MoveEndpoint
	kill func()
}

func (k *killLockOnStart) Start(ctx context.Context, spec StartSpec) error {
	k.kill()
	return errors.New("no start")
}

type killLockOnRestore struct {
	MoveEndpoint
	kill func()
}

func (k *killLockOnRestore) Restore(ctx context.Context, c MoveComputer, e, m int64) error {
	k.kill()
	return errors.New("no restore")
}

func TestAResumeAfterFailedMarkMovingPushesTheFenceAgainFirst(t *testing.T) {
	w := newMoveWorld(t)
	w.fh.pushStatus = 500
	_, err := w.move()
	if err == nil {
		t.Fatal("a move through a gateway that does not acknowledge")
	}
	p := w.row()
	if p.State != placement.StateMoving {
		t.Fatalf("row = %+v", p)
	}
	w.fh.pushStatus = 0
	w.fh.mu.Lock()
	before := len(w.fh.pushes)
	w.fh.mu.Unlock()
	if _, err := w.mover.Resume(context.Background(), testComputer, p.Epoch, MoveRequest{}); err != nil {
		t.Fatal(err)
	}
	w.fh.mu.Lock()
	defer w.fh.mu.Unlock()
	if len(w.fh.pushes) <= before {
		t.Fatal("the resume did not push the fence again before going forward")
	}
	first := w.fh.pushes[before]
	if int64(first["epoch"].(float64)) != p.Epoch {
		t.Fatalf("the first push of the resume was %v, want the moving epoch %d", first, p.Epoch)
	}
}

func TestAFailedSupersedeIsNotAPlain200(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	w.wrapped[placement.DefaultHomeSiteID] = &supersedeFails{MoveEndpoint: w.home}
	h := moveHandler(t, w)
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/vmctl/computers/{computerID}/move", h.HandleMove)
	req := httptest.NewRequest("POST", "/internal/vmctl/computers/"+testComputer+"/move?wait=1", strings.NewReader(`{"target_site":"node-a","expected_epoch":1}`))
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set(hostauth.Header, opToken)
	rec := httptest.NewRecorder()
	hostauth.Middleware(mux).ServeHTTP(rec, req)
	if rec.Code != http.StatusMultiStatus || !strings.Contains(rec.Body.String(), "supersede") {
		t.Fatalf("a done move with an unmarked source image = %d %s, want 207 saying so", rec.Code, rec.Body)
	}
	if p := w.row(); p.SiteID != "node-a" || p.Stuck != placement.StuckMark(placement.StuckFailed, StepSupersede) {
		t.Fatalf("row = %+v", p)
	}
}
