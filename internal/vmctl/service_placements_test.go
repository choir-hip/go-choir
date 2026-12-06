package vmctl

// Station S1, the vmctl side of I0.10: a service row in the placements table is
// invisible to every computer path of vmctl. The store's own readers are tested
// in internal/placement (service_store_test.go).
//
// Failure list (written first):
//
//	V1  *placement.Store satisfies ServiceStore, and gives the same answers as FakeServiceStore on one script
//	V2  R1: HandlePlacements (the proxy's snapshot) omits a service row; Tick makes no Computer call for it
//	V3  R4: every public Mover method with a service id is ErrWrongKind BEFORE the in-process mark and the lock
//	V4  R4: the gate's Admit refuses a service id even when the row is placed on this host
//	V5  R8/R10: the gate's Ensure, EnsureAll and Remove refuse a service form, are a verdict (not an outage),
//	    and leave the row alone
//	V6  the operator's GET of a computer's move state does not answer for a service row
//	V7  R13: a removed service is not in ListServices(false), and a tombstone is not a start target

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

var _ ServiceStore = (*placement.Store)(nil)

func TestV1RealStoreAndFakeStoreAnswerAScriptAlike(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	real, fake := ServiceStore(w.store), ServiceStore(NewFakeServiceStore())
	t0 := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	type step struct {
		name string
		run  func(s ServiceStore) (string, error)
	}
	show := func(p placement.Placement) string {
		return p.ComputerID + "@" + p.SiteID + "#" + string(rune('0'+p.Epoch)) + ":" + p.State + "/" + p.Kind
	}
	steps := []step{
		{"ensure", func(s ServiceStore) (string, error) {
			p, c, err := s.EnsureService(ctx, "probe", "node-a")
			return show(p) + boolS(c), err
		}},
		{"reload", func(s ServiceStore) (string, error) {
			p, c, err := s.EnsureService(ctx, "probe", "node-a")
			return show(p) + boolS(c), err
		}},
		{"other site", func(s ServiceStore) (string, error) {
			_, _, err := s.EnsureService(ctx, "probe", "node-b")
			return "", err
		}},
		{"remove at a stale epoch", func(s ServiceStore) (string, error) { c, err := s.RemoveService(ctx, "probe", 7); return boolS(c), err }},
		{"remove at the right epoch", func(s ServiceStore) (string, error) { c, err := s.RemoveService(ctx, "probe", 1); return boolS(c), err }},
		{"remove a tombstone", func(s ServiceStore) (string, error) { c, err := s.RemoveService(ctx, "probe", 1); return boolS(c), err }},
		{"remove a missing row", func(s ServiceStore) (string, error) { c, err := s.RemoveService(ctx, "never", 1); return boolS(c), err }},
		{"remove again", func(s ServiceStore) (string, error) { c, err := s.RemoveService(ctx, "probe", 1); return boolS(c), err }},
		{"other site removed", func(s ServiceStore) (string, error) {
			_, _, err := s.EnsureService(ctx, "probe", "node-b")
			return "", err
		}},
		{"revive", func(s ServiceStore) (string, error) {
			p, c, err := s.EnsureService(ctx, "probe", "node-a")
			return show(p) + boolS(c), err
		}},
		{"stale remove of the revived row", func(s ServiceStore) (string, error) {
			c, err := s.RemoveService(ctx, "probe", 1)
			rows, _ := s.ListServices(ctx, false)
			return boolS(c) + show(rows[0]), err
		}},
		{"remove with no observed epoch", func(s ServiceStore) (string, error) { c, err := s.RemoveService(ctx, "probe", 0); return boolS(c), err }},
		{"restart bound: no window", func(s ServiceStore) (string, error) {
			h, err := s.RecordServiceRestart(ctx, "probe", t0, 0, 3)
			return boolS(h), err
		}},
		{"restart bound: no maximum", func(s ServiceStore) (string, error) {
			h, err := s.RecordServiceRestart(ctx, "probe", t0, time.Hour, 0)
			return boolS(h), err
		}},
		{"bad name", func(s ServiceStore) (string, error) {
			_, _, err := s.EnsureService(ctx, "Bad", "node-a")
			return "", err
		}},
	}
	for i := 0; i < 5; i++ {
		i := i
		steps = append(steps, step{"restart", func(s ServiceStore) (string, error) {
			h, err := s.RecordServiceRestart(ctx, "probe", t0.Add(time.Duration(i)*time.Minute), time.Hour, 3)
			st, _ := s.ServiceState(ctx, "probe")
			return boolS(h) + "/" + strings.Repeat("r", len(st.Restarts)), err
		}})
	}
	for _, st := range steps {
		gr, ge := st.run(real)
		fr, fe := st.run(fake)
		if gr != fr || sc.CodeOf(ge) != sc.CodeOf(fe) || (ge == nil) != (fe == nil) {
			t.Errorf("%s: real (%q, %v) vs fake (%q, %v)", st.name, gr, ge, fr, fe)
		}
	}
	// Kind is in the lockstep comparison above; the real store must also say
	// "service" on every row it returns.
	rows, _ := real.ListServices(ctx, true)
	for _, p := range rows {
		if p.Kind != sc.KindService {
			t.Errorf("the real store returned %s with kind %q", p.ComputerID, p.Kind)
		}
	}
	for _, inc := range []bool{false, true} {
		r, _ := real.ListServices(ctx, inc)
		f, _ := fake.ListServices(ctx, inc)
		if len(r) != len(f) {
			t.Errorf("ListServices(%v): real %d rows, fake %d", inc, len(r), len(f))
		}
	}
}

func boolS(b bool) string {
	if b {
		return "!"
	}
	return "."
}

func TestV2ASnapshotAndATickNeverSeeAServiceRow(t *testing.T) {
	ctx := context.Background()
	w, sw := watchWorld(t)
	if _, _, err := w.store.EnsureService(ctx, "probe", "node-a"); err != nil {
		t.Fatal(err)
	}
	// A hand-built service row in a state a watcher or the mover would act on.
	if _, err := w.db.ExecContext(ctx, `INSERT INTO placements (computer_id, site_id, epoch, state, reason, stuck, kind, updated_at) VALUES ('service:odd', 'node-a', 3, 'moving', 'hand', 'failed@x', 'service', now())`); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(NewOwnershipRegistry("http://127.0.0.1:8085"))
	h.SetPlacements(w.store, placement.DefaultHomeSiteID)
	rec := httptest.NewRecorder()
	h.HandlePlacements(rec, internalReq(http.MethodGet, "/internal/vmctl/placements", ""))
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "service:") {
		t.Fatalf("the snapshot names a service: %d %s", rec.Code, rec.Body)
	}
	var list struct {
		Placements []placement.Placement `json:"placements"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Placements) != 1 || list.Placements[0].Kind != sc.KindComputer {
		t.Fatalf("snapshot = %+v %v", list, err)
	}

	var mu sync.Mutex
	var asked []string
	inner := w.mover.Computer
	w.mover.Computer = func(ctx context.Context, id string) (MoveComputer, error) {
		mu.Lock()
		asked = append(asked, id)
		mu.Unlock()
		return inner(ctx, id)
	}
	for i := 0; i < 3; i++ {
		sw.Tick(ctx)
	}
	for _, id := range asked {
		if strings.HasPrefix(id, "service:") {
			t.Fatalf("Tick asked for the computer %s", id)
		}
	}
	if len(asked) == 0 {
		t.Fatal("Tick looked at no computer at all: the test proves nothing")
	}
	if rows := w.mover.StuckMoves(ctx); len(rows) != 0 {
		t.Fatalf("a service row is a stuck move: %+v", rows)
	}
}

func TestV3EveryMoverActRefusesAServiceBeforeAnyMarkOrLock(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	if _, _, err := w.store.EnsureService(ctx, "probe", "node-a"); err != nil {
		t.Fatal(err)
	}
	const id = "service:probe"
	before, _ := w.store.Get(ctx, id)
	// If any act got as far as the in-process mark it would answer busy.
	if !w.mover.begin(id) {
		t.Fatal("begin")
	}
	defer w.mover.end(id)
	acts := map[string]func() error{
		"Move": func() error {
			_, err := w.mover.Move(ctx, MoveRequest{ComputerID: id, TargetSite: "node-a", ExpectedEpoch: 1})
			return err
		},
		"Prepare": func() error {
			_, err := w.mover.Prepare(ctx, MoveRequest{ComputerID: id, TargetSite: "node-a", ExpectedEpoch: 1})
			return err
		},
		"Resume": func() error {
			_, err := w.mover.Resume(ctx, id, 1, MoveRequest{ComputerID: id, TargetSite: "node-a", ExpectedEpoch: 1})
			return err
		},
		"Abandon":        func() error { _, err := w.mover.Abandon(ctx, id, 1); return err },
		"RestartInPlace": func() error { _, err := w.mover.RestartInPlace(ctx, id, 1); return err },
		"RefreshInPlace": func() error { _, err := w.mover.RefreshInPlace(ctx, id, 1, true); return err },
	}
	for name, act := range acts {
		if err := act(); !errors.Is(err, placement.ErrWrongKind) {
			t.Errorf("%s(service) = %v, want ErrWrongKind (not busy, not a lock error)", name, err)
		}
	}
	if w.mover.lockPID(id) != 0 {
		t.Error("a lock was taken")
	}
	if after, _ := w.store.Get(ctx, id); after != before {
		t.Fatalf("the row changed: %+v -> %+v", before, after)
	}
}

func TestV4V5TheGateRefusesAServiceFormAsAVerdict(t *testing.T) {
	ctx := context.Background()
	f := newPlacementFixture(t)
	if _, _, err := f.store.EnsureService(ctx, "probe", placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	before, _ := f.store.Get(ctx, "service:probe")
	// V4: a service row placed on THIS host does not admit a computer start.
	if _, err := f.gate.Admit(ctx, "service:probe"); err == nil {
		t.Fatal("Admit admitted a service id")
	} else {
		var ref *PlacementRefusal
		if !errors.As(err, &ref) {
			t.Fatalf("Admit(service) = %v, want a PlacementRefusal", err)
		}
	}
	// V5.
	for name, err := range map[string]error{
		"Ensure":    f.gate.Ensure(ctx, "service:probe"),
		"Remove":    f.gate.Remove(ctx, "service:probe"),
		"EnsureAll": func() error { _, err := f.gate.EnsureAll(ctx, []string{"c-1", "service:probe"}); return err }(),
	} {
		if !errors.Is(err, placement.ErrWrongKind) || errors.Is(err, errPlacementUnavailable) {
			t.Errorf("gate.%s(service) = %v, want ErrWrongKind and not an outage", name, err)
		}
	}
	if after, _ := f.store.Get(ctx, "service:probe"); after != before {
		t.Fatalf("the row changed: %+v -> %+v", before, after)
	}
	if _, err := f.store.Get(ctx, "c-1"); !errors.Is(err, placement.ErrNotFound) {
		t.Fatalf("a refused EnsureAll wrote: %v", err)
	}
	if got := classifyPlacementErr(placement.ErrWrongKind); !errors.Is(got, placement.ErrWrongKind) {
		t.Fatalf("classifyPlacementErr turned the verdict into %v", got)
	}
}

func TestV6TheMoveStateRouteDoesNotAnswerForAServiceRow(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	ctx := context.Background()
	w := newMoveWorld(t)
	if _, _, err := w.store.EnsureService(ctx, "probe", "node-a"); err != nil {
		t.Fatal(err)
	}
	h := moveHandler(t, w)
	token := func(r *http.Request) { r.Header.Set(hostauth.Header, opToken) }
	rec := serve(h, "GET", "/internal/vmctl/computers/service:probe/move", "", "127.0.0.1:5000", token)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), `"site_id"`) {
		t.Fatalf("GET move state of a service = %d %s", rec.Code, rec.Body)
	}
	// A computer still answers.
	if rec := serve(h, "GET", "/internal/vmctl/computers/"+testComputer+"/move", "", "127.0.0.1:5000", token); rec.Code != http.StatusOK {
		t.Fatalf("GET move state of a computer = %d %s", rec.Code, rec.Body)
	}
}

func TestV7ATombstoneIsNotInThePlacedList(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	for _, n := range []string{"probe", "worker"} {
		if _, _, err := w.store.EnsureService(ctx, n, "node-a"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.store.RemoveService(ctx, "probe", 1); err != nil {
		t.Fatal(err)
	}
	for tick := 0; tick < 3; tick++ {
		rows, err := w.store.ListServices(ctx, false)
		if err != nil || len(rows) != 1 || rows[0].ComputerID != "service:worker" {
			t.Fatalf("tick %d: placed services = %+v %v", tick, rows, err)
		}
	}
}

// A padded id marks, locks and reads as the bare id does: one act per computer.
func TestV8EnterTrimsOnceSoAPaddedIdIsTheSameComputer(t *testing.T) {
	w := newMoveWorld(t)
	if !w.mover.begin(testComputer) {
		t.Fatal("begin")
	}
	defer w.mover.end(testComputer)
	_, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: "  " + testComputer + " ", TargetSite: "node-a", ExpectedEpoch: 1})
	if !errors.Is(err, ErrMoveBusy) {
		t.Fatalf("a padded id escaped the in-process mark: %v", err)
	}
}
