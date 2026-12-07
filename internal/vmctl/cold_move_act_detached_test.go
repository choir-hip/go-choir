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

// F1: resume and abandon outlive the request. The failure list, written first:
//
//  1. a resume's client hangs up right after the 202 (and a ?wait=1 caller
//     hangs up mid-act): the act still completes (row placed, receipt moved);
//  2. while the act runs a second resume, an abandon or a move is a typed 409 and
//     changes nothing;
//  3. a wrong epoch, a state no act applies to, an unknown target and a busy
//     lock are synchronous typed refusals, never a 202;
//  4. an abandon is detached the same way;
//  5. a vmctl that dies mid-act leaves the documented row (moving, counted as
//     stuck by StuckMoves) and nothing runs afterwards.

type pausedAct struct {
	reached chan struct{}
	release chan struct{}
}

// pauseAfter makes the mover's test hook block once, after the named step, until
// the test releases it (bounded: a test that forgets fails the act).
func (w *moveWorld) pauseAfter(step string) *pausedAct {
	p := &pausedAct{reached: make(chan struct{}, 1), release: make(chan struct{})}
	w.mover.hook = func(s string) error {
		if s != step {
			return nil
		}
		p.reached <- struct{}{}
		select {
		case <-p.release:
			return nil
		case <-time.After(30 * time.Second):
			return errors.New("the test never released the paused act")
		}
	}
	return p
}

func (p *pausedAct) waitReached(t *testing.T) {
	t.Helper()
	select {
	case <-p.reached:
	case <-time.After(30 * time.Second):
		t.Fatal("the act never reached its pause")
	}
}

// stuckAtStart: a move that failed at start, so the row is moving and stuck.
func stuckAtStart(t *testing.T, w *moveWorld) placement.Placement {
	t.Helper()
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	w.siteH.failBoot = nil
	return w.row()
}

func actPost(h *Handler, id, act, body, query string, ctx context.Context) *httptest.ResponseRecorder {
	return serve(h, "POST", "/internal/vmctl/computers/"+id+"/move/"+act+query, body, "127.0.0.1:5000", func(r *http.Request) {
		r.Header.Set(hostauth.Header, opToken)
		*r = *r.WithContext(ctx)
	})
}

func waitIdle(t *testing.T, w *moveWorld) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for w.mover.InFlight(testComputer) {
		if time.Now().After(deadline) {
			t.Fatal("the act never ended")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAResumeAnswers202AndCompletesAfterTheClientIsGone(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := moveHandler(t, w)
	row := stuckAtStart(t, w)
	pause := w.pauseAfter(StepRouteLag)
	ctx, hangUp := context.WithCancel(context.Background())
	rec := actPost(h, testComputer, "resume", `{"expected_epoch":`+itoa(row.Epoch)+`}`, "", ctx)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("resume = %d %s, want 202", rec.Code, rec.Body)
	}
	pause.waitReached(t)
	hangUp() // the client's timeout: the request's context is cancelled mid-act
	close(pause.release)
	waitIdle(t, w)
	p := w.row()
	if p.State != placement.StatePlaced || p.SiteID != "node-a" || p.Stuck != "" || !w.siteRunning() {
		t.Fatalf("the act did not finish after the client left: row %+v, site running %v", p, w.siteRunning())
	}
	if rc, ok, _ := w.mover.Receipts.Load(testComputer); !ok || rc.Outcome != "moved" {
		t.Fatalf("receipt = %+v", rc)
	}
}

func TestAWaitingResumeThatIsHungUpOnStillCompletes(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := moveHandler(t, w)
	row := stuckAtStart(t, w)
	pause := w.pauseAfter(StepRouteLag)
	ctx, hangUp := context.WithCancel(context.Background())
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- actPost(h, testComputer, "resume", `{"expected_epoch":`+itoa(row.Epoch)+`}`, "?wait=1", ctx)
	}()
	pause.waitReached(t)
	hangUp()
	close(pause.release)
	select {
	case rec := <-done:
		if rec.Code != http.StatusOK {
			t.Fatalf("resume?wait=1 = %d %s", rec.Code, rec.Body)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the waiting resume never answered")
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != "node-a" || p.Stuck != "" {
		t.Fatalf("row %+v", p)
	}
}

func TestASecondActWhileOneRunsIsATypedConflict(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := moveHandler(t, w)
	row := stuckAtStart(t, w)
	pause := w.pauseAfter(StepRouteLag)
	body := `{"expected_epoch":` + itoa(row.Epoch) + `}`
	if rec := actPost(h, testComputer, "resume", body, "", context.Background()); rec.Code != http.StatusAccepted {
		t.Fatalf("resume = %d %s", rec.Code, rec.Body)
	}
	pause.waitReached(t)
	for _, act := range []string{"resume", "abandon"} {
		if rec := actPost(h, testComputer, act, body, "", context.Background()); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "act") {
			t.Errorf("a second %s while one runs = %d %s, want 409", act, rec.Code, rec.Body)
		}
	}
	if rec := serve(h, "POST", "/internal/vmctl/computers/"+testComputer+"/move", `{"target_site":"node-a","expected_epoch":`+itoa(row.Epoch)+`}`, "127.0.0.1:5000",
		func(r *http.Request) { r.Header.Set(hostauth.Header, opToken) }); rec.Code != http.StatusConflict {
		t.Errorf("a move while an act runs = %d, want 409", rec.Code)
	}
	if rec := serve(h, "GET", "/internal/vmctl/computers/"+testComputer+"/move", "", "127.0.0.1:5000", func(r *http.Request) { r.Header.Set(hostauth.Header, opToken) }); !strings.Contains(rec.Body.String(), `"in_flight":true`) {
		t.Errorf("GET does not say the act runs: %s", rec.Body)
	}
	close(pause.release)
	waitIdle(t, w)
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != "node-a" {
		t.Fatalf("the refused acts disturbed the running one: %+v", p)
	}
}

func TestARefusedActIsSynchronousAndChangesNothing(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := moveHandler(t, w)
	row := stuckAtStart(t, w)
	// A wrong epoch.
	if rec := actPost(h, testComputer, "resume", `{"expected_epoch":`+itoa(row.Epoch+5)+`}`, "", context.Background()); rec.Code != http.StatusConflict {
		t.Errorf("a wrong epoch = %d %s, want 409", rec.Code, rec.Body)
	}
	if rec := actPost(h, testComputer, "abandon", `{"expected_epoch":`+itoa(row.Epoch+5)+`}`, "", context.Background()); rec.Code != http.StatusConflict {
		t.Errorf("a wrong epoch on abandon = %d, want 409", rec.Code)
	}
	if got := w.row(); got != row {
		t.Fatalf("a refused act changed the row: %+v", got)
	}
	if w.mover.InFlight(testComputer) {
		t.Fatal("a refused act left the computer in flight")
	}
	// A state no act applies to: a placed row with no mark.
	w2 := newMoveWorld(t)
	h2 := moveHandler(t, w2)
	if rec := actPost(h2, testComputer, "resume", `{"expected_epoch":1}`, "", context.Background()); rec.Code != http.StatusConflict {
		t.Errorf("a resume of a healthy row = %d %s, want 409", rec.Code, rec.Body)
	}
	if rec := actPost(h2, testComputer, "abandon", `{"expected_epoch":1}`, "", context.Background()); rec.Code != http.StatusConflict {
		t.Errorf("an abandon of a healthy row = %d %s, want 409", rec.Code, rec.Body)
	}
	if w2.mover.InFlight(testComputer) {
		t.Fatal("a refused act left the computer in flight")
	}
}

func TestAnAbandonIsDetachedToo(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := moveHandler(t, w)
	row := stuckAtStart(t, w)
	ctx, hangUp := context.WithCancel(context.Background())
	rec := actPost(h, testComputer, "abandon", `{"expected_epoch":`+itoa(row.Epoch)+`}`, "", ctx)
	hangUp()
	if rec.Code != http.StatusAccepted {
		t.Fatalf("abandon = %d %s, want 202", rec.Code, rec.Body)
	}
	waitIdle(t, w)
	p := w.row()
	if p.State != placement.StatePlaced || p.SiteID != placement.DefaultHomeSiteID || p.Stuck != "" || !w.homeRunning() {
		t.Fatalf("the abandon did not finish after the client left: row %+v, home running %v", p, w.homeRunning())
	}
}

func TestAProcessThatDiesMidActLeavesTheDocumentedRow(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := moveHandler(t, w)
	row := stuckAtStart(t, w)
	w.mover.hook = func(s string) error {
		if s == StepCopy {
			return errCrashed // vmctl dies after the copy: nothing more is written
		}
		return nil
	}
	if rec := actPost(h, testComputer, "resume", `{"expected_epoch":`+itoa(row.Epoch)+`}`, "", context.Background()); rec.Code != http.StatusAccepted {
		t.Fatalf("resume = %d %s", rec.Code, rec.Body)
	}
	waitIdle(t, w)
	p := w.row()
	if p.State != placement.StateMoving || p.Epoch != row.Epoch {
		t.Fatalf("a crashed act changed the row to %+v", p)
	}
	found := false
	for _, s := range w.mover.StuckMoves(context.Background()) {
		if s.ComputerID == testComputer {
			found = true
		}
	}
	if !found {
		t.Fatal("a moving row with no process behind it is not counted as stuck")
	}
	if w.siteRunning() || w.homeRunning() {
		t.Fatal("something runs after the crash that nothing started")
	}
}
