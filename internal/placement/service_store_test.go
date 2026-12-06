package placement

// Station S1 (docs/design/service-vm-build-plan-2026-12-06.md, I0.9 and I0.10):
// the kind of a placement row, the CHECK that ties it to the id's form, the
// service methods of the store, and the proof that no computer path can see,
// change, fence, move or route a service row.
//
// The failure list these tests were written from (before the code):
//
//	F1  a fresh database has kind (default computer) and the CHECK; EnsureSchema twice changes nothing
//	F2  a database from before S1 (rows, no column, no constraint) gets kind='computer' on every row, and
//	    four concurrent EnsureSchema calls on it all succeed
//	F3  the CHECK refuses: a service id with kind computer, a computer id with kind service, an unknown kind,
//	    a service id with an invalid name; it accepts the two good pairs; it says nothing of state/stuck/target
//	F4  EnsureService: every row of the I0.9 table; never bumps on a reload; refuses another site both placed
//	    and removed; revives at the next epoch at the same site; the error is errors.Is ErrSiteChangeRefused
//	    AND a typed site_change_refused
//	F5  RemoveService: tombstones once, (false,nil) after and for an absent row; never touches a computer
//	F6  ListServices: placed only unless includeRemoved; never a computer
//	F7  RecordServiceRestart: the bound, one transaction (concurrent callers append exactly the bound), prune,
//	    held_at and held_reason written and cleared, durable across a new Store; ServiceState zero for a
//	    missing row; the state survives a tombstone and a re-add
//	R1  List: computers only
//	R2  StuckRows: computers only (a hand-built service row in moving with a mark)
//	R3  StuckRowsNeedingOperator: computers only
//	R4  Get reads both kinds; the Kind field is set
//	R5  BindSiteGuest refuses a service form; ResolveRelayed finds none for a hand-built binding
//	R6  re-enrolment of a site and adopt-home count every kind and name the service
//	R7  the start-up backfill of `recovering` rows leaves a service row alone
//	R8  Ensure and EnsureAll refuse a service form (and write nothing), including the confusable "Service:x"
//	R9  every writer refuses a service form with ErrWrongKind and leaves a present service row unchanged;
//	    the SQL of the writers has no way to reach a service row even without the guard
//	R10 Remove (the registry tombstone) refuses a service form

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

func mustExec(t *testing.T, s *Store, q string, args ...any) {
	t.Helper()
	if _, err := s.db.ExecContext(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func pgCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// seedService inserts a service row by hand, past the store, in the given state.
func seedService(t *testing.T, s *Store, name, site, state, stuck string, epoch int64) {
	t.Helper()
	mustExec(t, s, `INSERT INTO placements (computer_id, site_id, epoch, state, target_site_id, reason, stuck, kind, updated_at)
		VALUES (?, ?, ?, ?, '', 'hand', ?, 'service', now())`, "service:"+name, site, epoch, state, stuck)
}

func TestSchemaHasKindAndTheCheckAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	var def string
	if err := s.db.QueryRowContext(ctx, `SELECT pg_get_expr(adbin, adrelid) FROM pg_attrdef d JOIN pg_attribute a ON a.attrelid = d.adrelid AND a.attnum = d.adnum
		WHERE a.attrelid = 'placements'::regclass AND a.attname = 'kind'`).Scan(&def); err != nil || !strings.Contains(def, "computer") {
		t.Fatalf("kind default = %q %v", def, err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM pg_constraint WHERE conname = ? AND conrelid = 'placements'::regclass`, sc.PlacementsKindConstraintName).Scan(&n); err != nil || n != 1 {
		t.Fatalf("constraint count = %d %v", n, err)
	}
	var hasState bool
	if err := s.db.QueryRowContext(ctx, `SELECT to_regclass('service_state') IS NOT NULL`).Scan(&hasState); err != nil || !hasState {
		t.Fatalf("service_state exists = %v %v", hasState, err)
	}
	cols := map[string]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT column_name FROM information_schema.columns WHERE table_name = 'service_state'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		cols[c] = true
	}
	rows.Close()
	for _, c := range []string{"name", "restarts", "held_at", "held_reason", "updated_at"} {
		if !cols[c] {
			t.Errorf("service_state has no column %s (has %v)", c, cols)
		}
	}
	var notNull bool
	if err := s.db.QueryRowContext(ctx, `SELECT attnotnull FROM pg_attribute WHERE attrelid = 'placements'::regclass AND attname = 'kind'`).Scan(&notNull); err != nil || !notNull {
		t.Fatalf("placements.kind is NOT NULL = %v %v", notNull, err)
	}
	if _, _, err := s.Ensure(ctx, "computer-a", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := s.EnsureSchema(ctx); err != nil {
			t.Fatalf("EnsureSchema #%d: %v", i, err)
		}
	}
	p, err := s.Get(ctx, "computer-a")
	if err != nil || p.Kind != sc.KindComputer || p.Epoch != 1 {
		t.Fatalf("computer row after three more schema steps = %+v %v", p, err)
	}
}

func TestADatabaseFromBeforeS1GetsKindComputerOnEveryRow(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	for _, id := range []string{"computer-a", "computer-b"} {
		if _, _, err := s.Ensure(ctx, id, DefaultHomeSiteID); err != nil {
			t.Fatal(err)
		}
	}
	// A tombstone and a row with a mark are rows too.
	if err := s.Remove(ctx, "computer-b"); err != nil {
		t.Fatal(err)
	}
	mustExec(t, s, `UPDATE placements SET stuck = 'failed@copy' WHERE computer_id = 'computer-a'`)
	// Take the database back to what S1 found: no column, no constraint, no service_state.
	mustExec(t, s, `ALTER TABLE placements DROP CONSTRAINT placements_kind_form`)
	mustExec(t, s, `ALTER TABLE placements DROP COLUMN kind`)
	mustExec(t, s, `DROP TABLE service_state`)
	// Four vmctls starting at once all succeed.
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- NewStore(s.db).EnsureSchema(ctx)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a concurrent EnsureSchema on an old database: %v", err)
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT computer_id, kind FROM placements`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			t.Fatal(err)
		}
		if kind != "computer" {
			t.Fatalf("%s has kind %q after the schema step", id, kind)
		}
		seen++
	}
	if seen != 2 {
		t.Fatalf("saw %d rows, want 2", seen)
	}
	if st, err := s.ServiceState(ctx, "probe"); err != nil || st.Name != "probe" {
		t.Fatalf("service_state was not recreated: %+v %v", st, err)
	}
}

func TestTheKindCheckRefusesTheWrongPairAndAllowsTheRight(t *testing.T) {
	s := newStore(t)
	bad := []struct{ name, id, kind string }{
		{"a service id marked computer", "service:probe", "computer"},
		{"a computer id marked service", "computer-a", "service"},
		{"an unknown kind", "computer-a", "robot"},
		{"a service with an uppercase name", "service:Probe", "service"},
		{"a service with an empty name", "service:", "service"},
		{"a service with a one-character name", "service:a", "service"},
		{"a service with a name that starts with a digit", "service:1abc", "service"},
		{"a service with a name too long", "service:" + strings.Repeat("a", 32), "service"},
		{"a service with a colon in the name", "service:a:b", "service"},
		{"a service with a slash in the name", "service:a/b", "service"},
		{"a service with a newline", "service:ab\n", "service"},
	}
	for _, c := range bad {
		_, err := s.db.ExecContext(context.Background(), `INSERT INTO placements (computer_id, site_id, epoch, state, reason, kind, updated_at)
			VALUES (?, ?, 1, 'placed', 'hand', ?, now())`, c.id, DefaultHomeSiteID, c.kind)
		if pgCode(err) != "23514" {
			t.Errorf("%s: err = %v, want a check violation", c.name, err)
		}
	}
	for _, c := range []struct{ id, kind string }{{"service:probe", "service"}, {"computer-a", "computer"}, {"Service:x", "computer"}, {"service-x", "computer"}} {
		if _, err := s.db.ExecContext(context.Background(), `INSERT INTO placements (computer_id, site_id, epoch, state, reason, kind, updated_at)
			VALUES (?, ?, 1, 'placed', 'hand', ?, now())`, c.id, DefaultHomeSiteID, c.kind); err != nil {
			t.Errorf("%s as %s refused: %v", c.id, c.kind, err)
		}
	}
	// An UPDATE cannot turn a row into the wrong pair either.
	if _, err := s.db.ExecContext(context.Background(), `UPDATE placements SET kind = 'service' WHERE computer_id = 'computer-a'`); pgCode(err) != "23514" {
		t.Errorf("a computer row turned into a service: %v", err)
	}
	if _, err := s.db.ExecContext(context.Background(), `UPDATE placements SET computer_id = 'service:other' WHERE computer_id = 'computer-a'`); pgCode(err) != "23514" {
		t.Errorf("a computer row renamed into the service form: %v", err)
	}
}

// The CHECK says nothing of a service's state, mark or target: the S8 mover
// defines its own (I0.9, revision 3). The plan's failure list for S1 says the
// CHECK rejects a service row in moving or with a stuck mark; the frozen SQL
// text does not, and this test pins the SQL. The store never writes either
// (below), which is the protection in slice 1.
func TestTheKindCheckDoesNotConstrainAServicesStateOrMark(t *testing.T) {
	s := newStore(t)
	mustExec(t, s, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','server','site','active',1,now())`)
	seedService(t, s, "moving-one", "node-b", "moving", "", 2)
	seedService(t, s, "marked-one", "node-a", "placed", "failed@x", 1)
}

func TestEnsureServiceFollowsTheTableOfI09(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustExec(t, s, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','server','site','active',1,now())`)

	p, created, err := s.EnsureService(ctx, "probe", "node-a")
	if err != nil || !created || p.ComputerID != "service:probe" || p.SiteID != "node-a" || p.Epoch != 1 || p.State != StatePlaced || p.Kind != sc.KindService {
		t.Fatalf("no row -> %+v created=%v err=%v", p, created, err)
	}
	for i := 0; i < 3; i++ {
		again, created, err := s.EnsureService(ctx, "probe", "node-a")
		if err != nil || created || again.Epoch != 1 || again.ComputerID != p.ComputerID {
			t.Fatalf("placed at the same site, reload %d -> %+v created=%v err=%v", i, again, created, err)
		}
	}
	// Another site: refused, and the row is untouched.
	mustExec(t, s, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-c','server','site','active',1,now())`)
	_, _, err = s.EnsureService(ctx, "probe", "node-c")
	if !errors.Is(err, ErrSiteChangeRefused) || sc.CodeOf(err) != sc.CodeSiteChangeRefused {
		t.Fatalf("placed at another site -> %v, want ErrSiteChangeRefused and the typed code", err)
	}
	if got, _ := s.Get(ctx, "service:probe"); got.SiteID != "node-a" || got.Epoch != 1 {
		t.Fatalf("a refused site change wrote: %+v", got)
	}
	// Removed at the same site: revived at the next epoch.
	changed, err := s.RemoveService(ctx, "probe", 1)
	if err != nil || !changed {
		t.Fatalf("RemoveService = %v %v", changed, err)
	}
	tomb, _ := s.Get(ctx, "service:probe")
	if tomb.State != StateRemoved || tomb.Epoch != 1 {
		t.Fatalf("tombstone = %+v (the epoch is kept)", tomb)
	}
	// Removed, other site: refused (the disk stays where the tombstone says).
	if _, _, err := s.EnsureService(ctx, "probe", "node-c"); !errors.Is(err, ErrSiteChangeRefused) {
		t.Fatalf("removed at another site -> %v", err)
	}
	if got, _ := s.Get(ctx, "service:probe"); got.State != StateRemoved || got.SiteID != "node-a" {
		t.Fatalf("a refused revival wrote: %+v", got)
	}
	rev, created, err := s.EnsureService(ctx, "probe", "node-a")
	if err != nil || !created || rev.Epoch != 2 || rev.State != StatePlaced || rev.Kind != sc.KindService {
		t.Fatalf("removed at the same site -> %+v created=%v err=%v", rev, created, err)
	}
	// Bad names and sites.
	for _, name := range []string{"", "Probe", "a", "service:probe", "probe/x", strings.Repeat("a", 32), "1probe"} {
		if _, _, err := s.EnsureService(ctx, name, "node-a"); err == nil {
			t.Errorf("EnsureService(%q) succeeded", name)
		}
	}
	if _, _, err := s.EnsureService(ctx, "other", ""); err == nil {
		t.Error("EnsureService with no site succeeded")
	}
	if _, _, err := s.EnsureService(ctx, "other", "no-such-site"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown site -> %v, want ErrInvalid", err)
	}
}

func TestEnsureServiceRacesLeaveOneRowAtEpochOne(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustExec(t, s, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','server','site','active',1,now())`)
	var wg sync.WaitGroup
	var mu sync.Mutex
	creates := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, created, err := s.EnsureService(ctx, "racer", "node-a")
			if err != nil {
				t.Error(err)
				return
			}
			if created {
				mu.Lock()
				creates++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if p, _ := s.Get(ctx, "service:racer"); creates != 1 || p.Epoch != 1 {
		t.Fatalf("creates = %d, row = %+v", creates, p)
	}
}

func TestRemoveServiceTombstonesOnceAndNeverTouchesAComputer(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if changed, err := s.RemoveService(ctx, "absent", 1); err != nil || changed {
		t.Fatalf("absent -> %v %v", changed, err)
	}
	if _, err := s.RemoveService(ctx, "service:probe", 1); err == nil {
		t.Fatal("a service id is not a name")
	}
	if _, _, err := s.EnsureService(ctx, "probe", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	// A computer whose id is also a valid service NAME is a different row.
	if _, _, err := s.Ensure(ctx, "probe", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.RemoveService(ctx, "probe", 1); err != nil || !changed {
		t.Fatalf("first removal -> %v %v", changed, err)
	}
	if changed, err := s.RemoveService(ctx, "probe", 1); err != nil || changed {
		t.Fatalf("second removal -> %v %v", changed, err)
	}
	if c, err := s.Get(ctx, "probe"); err != nil || c.State != StatePlaced || c.Epoch != 1 || c.Kind != sc.KindComputer {
		t.Fatalf("the computer named like the service changed: %+v %v", c, err)
	}
}

func TestListServicesIsServicesOnlyAndPlacedUnlessAsked(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, _, err := s.Ensure(ctx, "computer-a", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"b-svc", "a-svc"} {
		if _, _, err := s.EnsureService(ctx, n, DefaultHomeSiteID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.RemoveService(ctx, "b-svc", 1); err != nil {
		t.Fatal(err)
	}
	placed, err := s.ListServices(ctx, false)
	if err != nil || len(placed) != 1 || placed[0].ComputerID != "service:a-svc" {
		t.Fatalf("placed = %+v %v", placed, err)
	}
	all, err := s.ListServices(ctx, true)
	if err != nil || len(all) != 2 || all[0].ComputerID != "service:a-svc" || all[1].ComputerID != "service:b-svc" || all[1].State != StateRemoved {
		t.Fatalf("all = %+v %v", all, err)
	}
	for _, p := range all {
		if p.Kind != sc.KindService {
			t.Fatalf("a listed service has kind %q", p.Kind)
		}
	}
}

func TestRecordServiceRestartIsBoundedDurableAndAtomic(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if st, err := s.ServiceState(ctx, "probe"); err != nil || st.Name != "probe" || len(st.Restarts) != 0 || st.HeldAt != nil {
		t.Fatalf("a missing row = %+v %v", st, err)
	}
	if _, err := s.ServiceState(ctx, "Bad Name"); err == nil {
		t.Fatal("a bad name read")
	}
	if _, err := s.RecordServiceRestart(ctx, "Bad Name", time.Now(), time.Hour, 3); err == nil {
		t.Fatal("a bad name written")
	}
	t0 := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		held, err := s.RecordServiceRestart(ctx, "probe", t0.Add(time.Duration(i)*time.Minute), time.Hour, 3)
		if err != nil || held {
			t.Fatalf("restart %d: held=%v err=%v", i, held, err)
		}
	}
	held, err := s.RecordServiceRestart(ctx, "probe", t0.Add(10*time.Minute), time.Hour, 3)
	if err != nil || !held {
		t.Fatalf("the fourth restart: held=%v err=%v", held, err)
	}
	st, _ := s.ServiceState(ctx, "probe")
	if len(st.Restarts) != 3 || st.HeldAt == nil || st.HeldReason == "" || !st.Restarts[2].Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("a refused restart must not append, and must say why: %+v", st)
	}
	if !sc.HeldNow(st.Restarts, t0.Add(10*time.Minute), time.Hour, 3) {
		t.Fatal("the stored times do not derive a hold")
	}
	// Durable: a new store on the same database (a vmctl restart) sees it.
	st2, err := NewControlStore(s.db).ServiceState(ctx, "probe")
	if err != nil || len(st2.Restarts) != 3 || st2.HeldAt == nil {
		t.Fatalf("after a restart = %+v %v", st2, err)
	}
	// The hold lifts by itself: after the window fewer than three remain, the
	// next restart appends and clears the alarm.
	held, err = s.RecordServiceRestart(ctx, "probe", t0.Add(61*time.Minute+30*time.Second), time.Hour, 3)
	if err != nil || held {
		t.Fatalf("after the window: held=%v err=%v", held, err)
	}
	st, _ = s.ServiceState(ctx, "probe")
	if st.HeldAt != nil || st.HeldReason != "" || len(st.Restarts) != 2 {
		t.Fatalf("append must clear the alarm and prune: %+v", st)
	}
	// Equal to the one rule the fake uses.
	want, wantHeld := sc.ApplyRestart([]time.Time{t0, t0.Add(time.Minute), t0.Add(2 * time.Minute)}, t0.Add(61*time.Minute+30*time.Second), time.Hour, 3)
	if wantHeld || len(want) != len(st.Restarts) {
		t.Fatalf("store and ApplyRestart disagree: %v vs %+v", want, st.Restarts)
	}
	for i := range want {
		if !want[i].Equal(st.Restarts[i]) {
			t.Fatalf("restart %d: %v vs %v", i, want[i], st.Restarts[i])
		}
	}
}

func TestRecordServiceRestartConcurrentCallersAppendExactlyTheBound(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	t0 := time.Now().UTC()
	var wg sync.WaitGroup
	var mu sync.Mutex
	appended := 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			held, err := s.RecordServiceRestart(ctx, "racer", t0.Add(time.Duration(i)*time.Second), time.Hour, 3)
			if err != nil {
				t.Error(err)
				return
			}
			if !held {
				mu.Lock()
				appended++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	st, _ := s.ServiceState(ctx, "racer")
	if appended != 3 || len(st.Restarts) != 3 {
		t.Fatalf("appended %d, stored %d: want exactly 3", appended, len(st.Restarts))
	}
}

func TestServiceStateSurvivesATombstoneAndAReAdd(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, _, err := s.EnsureService(ctx, "probe", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordServiceRestart(ctx, "probe", time.Now(), time.Hour, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RemoveService(ctx, "probe", 1); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
		t.Fatalf("a tombstone cleared the state: %+v", st)
	}
	if _, _, err := s.EnsureService(ctx, "probe", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
		t.Fatalf("a re-add cleared the state: %+v", st)
	}
}

// ---- the readers and writers of I0.10: a service row is invisible to every
// computer path ----------------------------------------------------------------

func worldWithOneOfEach(t *testing.T) *Store {
	t.Helper()
	s := newStore(t)
	mustExec(t, s, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','server','site','active',1,now())`)
	if _, _, err := s.Ensure(context.Background(), "computer-a", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.EnsureService(context.Background(), "probe", "node-a"); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestR1ListIsComputersOnly(t *testing.T) {
	ctx := context.Background()
	s := worldWithOneOfEach(t)
	seedService(t, s, "gone", "node-a", "removed", "", 3)
	rows, err := s.List(ctx)
	if err != nil || len(rows) != 1 || rows[0].ComputerID != "computer-a" || rows[0].Kind != sc.KindComputer {
		t.Fatalf("List = %+v %v", rows, err)
	}
}

func TestR2StuckRowsIsComputersOnly(t *testing.T) {
	ctx := context.Background()
	s := worldWithOneOfEach(t)
	seedService(t, s, "mover", "node-b", "moving", "", 2)
	seedService(t, s, "marked", "node-a", "placed", "failed@x", 1)
	mustExec(t, s, `UPDATE placements SET stuck = 'failed@copy' WHERE computer_id = 'computer-a'`)
	rows, err := s.StuckRows(ctx)
	if err != nil || len(rows) != 1 || rows[0].ComputerID != "computer-a" {
		t.Fatalf("StuckRows = %+v %v", rows, err)
	}
}

func TestR3StuckRowsNeedingOperatorIsComputersOnly(t *testing.T) {
	ctx := context.Background()
	s := worldWithOneOfEach(t)
	seedService(t, s, "mover", "node-b", "moving", "", 2) // a moving row with no lock holder would be reported for a computer
	seedService(t, s, "marked", "node-a", "placed", "failed@x", 1)
	if rows, err := s.StuckRowsNeedingOperator(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("service rows reached the operator list: %+v %v", rows, err)
	}
	mustExec(t, s, `UPDATE placements SET stuck = 'failed@copy' WHERE computer_id = 'computer-a'`)
	if rows, err := s.StuckRowsNeedingOperator(ctx); err != nil || len(rows) != 1 || rows[0].ComputerID != "computer-a" {
		t.Fatalf("StuckRowsNeedingOperator = %+v %v", rows, err)
	}
}

func TestR4GetReadsBothKinds(t *testing.T) {
	ctx := context.Background()
	s := worldWithOneOfEach(t)
	if p, err := s.Get(ctx, "service:probe"); err != nil || p.Kind != sc.KindService || p.SiteID != "node-a" {
		t.Fatalf("Get(service) = %+v %v", p, err)
	}
	if p, err := s.Get(ctx, "computer-a"); err != nil || p.Kind != sc.KindComputer {
		t.Fatalf("Get(computer) = %+v %v", p, err)
	}
}

func TestR5ABindOfAServiceIsRefusedAndAHandBuiltBindingResolvesToNothing(t *testing.T) {
	ctx := context.Background()
	s := worldWithOneOfEach(t)
	err := s.BindSiteGuest(ctx, SiteGuest{SiteID: "node-a", Address: "10.200.0.2", ComputerID: "service:probe", Epoch: 1})
	if !errors.Is(err, ErrWrongKind) {
		t.Fatalf("BindSiteGuest(service) = %v, want ErrWrongKind", err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM site_guests`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a refused bind wrote %d rows (%v)", n, err)
	}
	mustExec(t, s, `INSERT INTO site_guests (site_id, address, computer_id, epoch, bound_at) VALUES ('node-a', '10.200.0.3', 'service:probe', 1, now())`)
	if _, err := s.ResolveRelayed(ctx, "node-a", "10.200.0.3"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ResolveRelayed of a service binding = %v, want ErrNotFound", err)
	}
	// A computer still binds and resolves.
	mustExec(t, s, `UPDATE placements SET site_id = 'node-a' WHERE computer_id = 'computer-a'`)
	if err := s.BindSiteGuest(ctx, SiteGuest{SiteID: "node-a", Address: "10.200.0.4", ComputerID: "computer-a", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	if g, err := s.ResolveRelayed(ctx, "node-a", "10.200.0.4"); err != nil || g.ComputerID != "computer-a" {
		t.Fatalf("ResolveRelayed(computer) = %+v %v", g, err)
	}
}

func TestR6EnrolmentAndAdoptHomeCountEveryKindAndNameTheService(t *testing.T) {
	ctx := context.Background()
	s := tunnelStore(t)
	if _, _, err := s.EnrollSite(ctx, enrollment()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.EnsureService(ctx, "probe", "node-a"); err != nil {
		t.Fatal(err)
	}
	e := enrollment()
	e.Endpoint = "http://10.66.0.2:8094"
	_, _, err := s.EnrollSite(ctx, e)
	if !errors.Is(err, ErrSiteInUse) || !strings.Contains(err.Error(), "service:probe") {
		t.Fatalf("a changed enrolment of a site with a service = %v, want ErrSiteInUse naming the service", err)
	}
	if got, _ := s.Site(ctx, "node-a"); got.Endpoint != "http://10.66.0.2:8093" {
		t.Fatalf("the site row changed: %+v", got)
	}

	// Adopt-home: a service placed on the old home refuses, naming it.
	db, a := adoptWorld(t)
	if _, _, err := a.EnsureService(ctx, "probe", "node-b"); err != nil {
		t.Fatal(err)
	}
	_, err = a.AdoptHome(ctx, "node-b", "node-a")
	if err == nil || !strings.Contains(err.Error(), "service:probe") {
		t.Fatalf("AdoptHome with a service on the old home = %v", err)
	}
	requireOneHome(t, db, "node-b")
	// A tombstoned service does not hold the old home.
	if _, err := a.RemoveService(ctx, "probe", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AdoptHome(ctx, "node-b", "node-a"); err != nil {
		t.Fatalf("a tombstoned service held the old home: %v", err)
	}
}

func TestR7TheRecoveringBackfillLeavesAServiceRowAlone(t *testing.T) {
	ctx := context.Background()
	s := worldWithOneOfEach(t)
	// The marked-recovering constraint refuses an unmarked recovering row, so
	// take it away to make the rows the backfill exists for.
	mustExec(t, s, `ALTER TABLE placements DROP CONSTRAINT placements_recovering_marked`)
	mustExec(t, s, `INSERT INTO placements (computer_id, site_id, epoch, state, reason, stuck, kind, updated_at) VALUES ('service:recov', 'node-a', 5, 'recovering', 'hand', '', 'service', now())`)
	mustExec(t, s, `INSERT INTO placements (computer_id, site_id, epoch, state, reason, stuck, updated_at) VALUES ('computer-recov', 'node-b', 5, 'recovering', 'hand', '', now())`)
	// The constraint cannot be validated while the service row stands unmarked
	// (that is the cost of leaving it alone), so the step may end in that error;
	// what matters is what it did to the rows before.
	_ = s.EnsureSchema(ctx)
	var svc, comp string
	if err := s.db.QueryRowContext(ctx, `SELECT stuck FROM placements WHERE computer_id = 'service:recov'`).Scan(&svc); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT stuck FROM placements WHERE computer_id = 'computer-recov'`).Scan(&comp); err != nil {
		t.Fatal(err)
	}
	if svc != "" {
		t.Fatalf("the backfill marked a service row: %q", svc)
	}
	if comp != "abandoning@unknown" {
		t.Fatalf("the backfill no longer marks a computer: %q", comp)
	}
}

func TestR8EnsureAndEnsureAllRefuseAServiceForm(t *testing.T) {
	ctx := context.Background()
	s := worldWithOneOfEach(t)
	for _, id := range []string{"service:probe", "service:new", "service:", "Service:x", "SERVICE:x", " service:x "} {
		if _, _, err := s.Ensure(ctx, id, DefaultHomeSiteID); !errors.Is(err, ErrWrongKind) {
			t.Errorf("Ensure(%q) = %v, want ErrWrongKind", id, err)
		}
	}
	n, err := s.EnsureAll(ctx, DefaultHomeSiteID, []string{"computer-n1", "service:probe", "computer-n2"})
	if !errors.Is(err, ErrWrongKind) || n != 0 {
		t.Fatalf("EnsureAll = %d %v, want 0 and ErrWrongKind", n, err)
	}
	for _, id := range []string{"computer-n1", "computer-n2", "service:new", "Service:x"} {
		if _, err := s.Get(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s was written: %v", id, err)
		}
	}
	// The error is also a typed refusal.
	if _, _, err := s.Ensure(ctx, "service:new", DefaultHomeSiteID); sc.CodeOf(err) != sc.CodeWrongKind {
		t.Errorf("the refusal is not typed: %v", err)
	}
}

func TestR9EveryComputerWriterRefusesAServiceFormAndLeavesTheRowAlone(t *testing.T) {
	ctx := context.Background()
	s := worldWithOneOfEach(t)
	before, _ := s.Get(ctx, "service:probe")
	const id = "service:probe"
	calls := map[string]func() error{
		"Move":          func() error { _, err := s.Move(ctx, id, 1, "node-b", StatePlaced, "", "x"); return err },
		"CompleteMove":  func() error { _, err := s.CompleteMove(ctx, id, 1, "node-b", "x", ""); return err },
		"SetStuck":      func() error { return s.SetStuck(ctx, id, 1, StatePlaced, "failed@x") },
		"BeginMove":     func() error { _, err := s.BeginMove(ctx, id, 1, "node-a", "node-b", "x"); return err },
		"Reclaim":       func() error { _, err := s.Reclaim(ctx, id, 1, "node-a", "x"); return err },
		"Rollback":      func() error { _, err := s.Rollback(ctx, id, 1, "node-a", "node-b", "x", "abandoning@x"); return err },
		"Remove":        func() error { return s.Remove(ctx, id) },
		"BeginHold":     func() error { return s.BeginHold(ctx, id, 1, "node-a", "node-b", "x") },
		"ResumeHold":    func() error { return s.ResumeHold(ctx, id, 1, "node-a", "node-b", "x") },
		"FinishAbandon": func() error { _, err := s.FinishAbandon(ctx, id, 1, "node-a"); return err },
		"LockComputer": func() error {
			l, err := s.LockComputer(ctx, id)
			if err == nil {
				l.Unlock()
			}
			return err
		},
		"ReleaseSiteGuests": func() error { return s.ReleaseSiteGuests(ctx, id) },
		"BindSiteGuest": func() error {
			return s.BindSiteGuest(ctx, SiteGuest{SiteID: "node-a", Address: "10.200.0.9", ComputerID: id, Epoch: 1})
		},
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrWrongKind) {
			t.Errorf("%s(service) = %v, want ErrWrongKind", name, err)
		}
	}
	after, _ := s.Get(ctx, id)
	if after != before {
		t.Fatalf("a service row changed: %+v -> %+v", before, after)
	}
	// And the SQL itself cannot reach it, with the guard out of the way: the
	// generic writers match on kind = 'computer'.
	if _, err := s.cas(ctx, id, 1, "node-b", StatePlaced, "", "x"); err == nil {
		t.Error("cas reached a service row")
	}
	if _, err := s.bumpWrite(ctx, `UPDATE placements SET epoch = epoch + 1 WHERE computer_id = ? AND kind = 'computer' RETURNING `+placementColumns, id); err == nil {
		t.Error("the guard shape of bumpWrite reached a service row")
	}
	if after, _ = s.Get(ctx, id); after != before {
		t.Fatalf("a service row changed through the SQL: %+v -> %+v", before, after)
	}
	// A computer row still takes every one of these (no behavior change).
	if _, err := s.Move(ctx, "computer-a", 1, "node-a", StatePlaced, "", "x"); err != nil {
		t.Fatalf("a computer Move after the guards: %v", err)
	}
}

func TestR10TheRegistryTombstoneRefusesAServiceForm(t *testing.T) {
	ctx := context.Background()
	s := worldWithOneOfEach(t)
	if err := s.Remove(ctx, "service:probe"); !errors.Is(err, ErrWrongKind) {
		t.Fatalf("Remove(service) = %v", err)
	}
	if p, _ := s.Get(ctx, "service:probe"); p.State != StatePlaced {
		t.Fatalf("a registry removal tombstoned a service: %+v", p)
	}
	if err := s.Remove(ctx, "Service:probe"); !errors.Is(err, ErrWrongKind) {
		t.Fatalf("Remove(confusable) = %v", err)
	}
	if err := s.Remove(ctx, "computer-a"); err != nil {
		t.Fatal(err)
	}
}

// A legacy computer row whose id the route fence would refuse stops the schema
// step before the CHECK, by name; it is never rewritten (revision 6, S1).
func TestTheKindStepRefusesALegacyComputerRowItWouldMakeUnaddressable(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustExec(t, s, `ALTER TABLE placements DROP CONSTRAINT placements_kind_form`)
	mustExec(t, s, `INSERT INTO placements (computer_id, site_id, epoch, state, reason, updated_at) VALUES ('Service:legacy', ?, 1, 'placed', 'hand', now()), ('service:old', ?, 1, 'placed', 'hand', now()), ('fine-1', ?, 1, 'placed', 'hand', now())`, DefaultHomeSiteID, DefaultHomeSiteID, DefaultHomeSiteID)
	err := s.EnsureSchema(ctx)
	if err == nil || !strings.Contains(err.Error(), `"Service:legacy"`) || !strings.Contains(err.Error(), `"service:old"`) || strings.Contains(err.Error(), "fine-1") {
		t.Fatalf("EnsureSchema = %v, want a refusal naming exactly the two legacy ids", err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM placements WHERE computer_id IN ('Service:legacy', 'service:old', 'fine-1') AND kind = 'computer'`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("the refused step rewrote rows: %d %v", n, err)
	}
	mustExec(t, s, `DELETE FROM placements WHERE computer_id IN ('Service:legacy', 'service:old')`)
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("after the rows are gone: %v", err)
	}
}

// RemoveService is a compare and swap on the observed epoch (S5a1's review): a
// stale pass cannot tombstone a newer epoch.
func TestRemoveServiceIsConditionalOnTheObservedEpoch(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, _, err := s.EnsureService(ctx, "probe", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if ch, err := s.RemoveService(ctx, "probe", 7); err != nil || ch {
		t.Fatalf("another epoch tombstoned: %v %v", ch, err)
	}
	if p, _ := s.Get(ctx, "service:probe"); p.State != StatePlaced {
		t.Fatalf("a stale epoch changed the row: %+v", p)
	}
	if ch, err := s.RemoveService(ctx, "probe", 1); err != nil || !ch {
		t.Fatalf("the observed epoch did not tombstone: %v %v", ch, err)
	}
	if ch, err := s.RemoveService(ctx, "probe", 1); err != nil || ch {
		t.Fatalf("a tombstone was removed again: %v %v", ch, err)
	}
	if ch, err := s.RemoveService(ctx, "never", 1); err != nil || ch {
		t.Fatalf("a missing row: %v %v", ch, err)
	}
	for _, e := range []int64{0, -1} {
		if ch, err := s.RemoveService(ctx, "probe", e); ch || sc.CodeOf(err) != sc.CodeInvalidLaunch {
			t.Fatalf("observed epoch %d: %v %v, want invalid_launch", e, ch, err)
		}
	}
	// The row is revived to epoch 2 first; then stale removes at epoch 1 arrive
	// from many callers at once. None may change anything.
	if _, created, err := s.EnsureService(ctx, "probe", DefaultHomeSiteID); err != nil || !created {
		t.Fatalf("revive: %v %v", created, err)
	}
	if p, _ := s.Get(ctx, "service:probe"); p.Epoch != 2 || p.State != StatePlaced {
		t.Fatalf("after the revive: %+v", p)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	changed := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if ch, err := s.RemoveService(ctx, "probe", 1); err != nil {
					t.Error(err)
				} else if ch {
					mu.Lock()
					changed++
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	p, _ := s.Get(ctx, "service:probe")
	if changed != 0 || p.State != StatePlaced || p.Epoch != 2 {
		t.Fatalf("a stale remove won: changed=%d row=%+v", changed, p)
	}
}

// nb2: the constraint IS added on a legacy table (the exists-read returns no row
// when it is absent); this fails if the ADD is ever skipped.
func TestTheKindConstraintExistsAfterSchemaOnALegacyTable(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustExec(t, s, `ALTER TABLE placements DROP CONSTRAINT placements_kind_form`)
	mustExec(t, s, `ALTER TABLE placements DROP COLUMN kind`)
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, sc.PlacementsKindConstraintExistsSQL).Scan(&n); err != nil {
		t.Fatalf("the constraint is not there after EnsureSchema on a legacy table: %v", err)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO placements (computer_id, site_id, epoch, state, reason, kind, updated_at) VALUES ('service:late', ?, 1, 'placed', 'hand', 'computer', now())`, DefaultHomeSiteID)
	if pgCode(err) != "23514" {
		t.Fatalf("a wrong pair was accepted after the schema step: %v", err)
	}
}

// nb4: the precheck and the ADD see one table. A row an older binary inserts
// while the step runs is either seen by the precheck (named) or makes the step
// wait. The insert is open when the step starts; the step must wait for it (the
// test polls pg_locks until the step is waiting, no sleep) and then name the row.
// The assertion that DISCRIMINATES is the last one: with no SHARE ROW EXCLUSIVE
// lock the precheck runs before the row is committed, the ADD then fails on it,
// and the refusal does not name it. (That the step waits at all does not
// discriminate: the ADD's own lock waits for the open insert too.)
func TestTheKindStepLocksTheTableBetweenPrecheckAndAdd(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustExec(t, s, `ALTER TABLE placements DROP CONSTRAINT placements_kind_form`)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO placements (computer_id, site_id, epoch, state, reason, updated_at) VALUES ('service:late', ?, 1, 'placed', 'hand', now())`, DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- NewStore(s.db).EnsureSchema(ctx) }()
	waiting := false
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-done:
			_ = tx.Rollback()
			t.Fatalf("the step finished while an insert was open: %v", err)
		default:
		}
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM pg_locks WHERE NOT granted AND relation = 'placements'::regclass`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			waiting = true
			break
		}
	}
	if !waiting {
		_ = tx.Rollback()
		t.Fatal("the step never waited on the open insert")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), `"service:late"`) {
		t.Fatalf("the step = %v, want a refusal that names the row committed during it", err)
	}
}

// nb1 (review 2): a conflicting long transaction makes the step FAIL within the
// bound and change nothing; the next run, once the lock is gone, succeeds.
func TestTheKindStepFailsWithinTheLockBoundAndLaterSucceeds(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustExec(t, s, `ALTER TABLE placements DROP CONSTRAINT placements_kind_form`)
	old := kindLockTimeout
	kindLockTimeout = 300 * time.Millisecond
	defer func() { kindLockTimeout = old }()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `LOCK TABLE placements IN ROW EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err = s.EnsureSchema(ctx)
	took := time.Since(start)
	_ = tx.Rollback()
	if err == nil || !strings.Contains(err.Error(), "lock timeout") {
		t.Fatalf("the step under a conflicting lock = %v, want a lock-timeout failure", err)
	}
	if took > 5*time.Second {
		t.Fatalf("the step took %v with a 300ms bound", took)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, sc.PlacementsKindConstraintExistsSQL).Scan(&n); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("the failed step changed the table: %v", err)
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("the next run, with the lock gone: %v", err)
	}
	if err := s.db.QueryRowContext(ctx, sc.PlacementsKindConstraintExistsSQL).Scan(&n); err != nil {
		t.Fatalf("the constraint is not there after the next run: %v", err)
	}
}

// nb1: the refusal says rename first and warns about deleting a live computer.
func TestTheKindRefusalSaysRenameAndWarnsAboutDeleting(t *testing.T) {
	s := newStore(t)
	mustExec(t, s, `ALTER TABLE placements DROP CONSTRAINT placements_kind_form`)
	mustExec(t, s, `INSERT INTO placements (computer_id, site_id, epoch, state, reason, updated_at) VALUES ('service:old', ?, 1, 'placed', 'hand', now())`, DefaultHomeSiteID)
	err := s.EnsureSchema(context.Background())
	if err == nil {
		t.Fatal("no refusal")
	}
	m := err.Error()
	r, d := strings.Index(m, "rename"), strings.Index(m, "delete")
	if r < 0 || d < 0 || r > d || !strings.Contains(m, "stranded") {
		t.Fatalf("the refusal does not say rename first and warn about deleting: %v", err)
	}
}

func TestGetComputerRefusesAServiceAndReadsAComputer(t *testing.T) {
	ctx := context.Background()
	s := worldWithOneOfEach(t)
	if _, err := s.GetComputer(ctx, "service:probe"); !errors.Is(err, ErrWrongKind) {
		t.Fatalf("GetComputer(service) = %v", err)
	}
	if p, err := s.GetComputer(ctx, " computer-a "); err != nil || p.ComputerID != "computer-a" {
		t.Fatalf("GetComputer(computer) = %+v %v", p, err)
	}
	if _, err := s.GetComputer(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetComputer(absent) = %v", err)
	}
}

func TestRecordServiceRestartValidatesTheBound(t *testing.T) {
	s := newStore(t)
	for _, c := range []struct {
		w time.Duration
		m int
	}{{0, 3}, {-time.Hour, 3}, {time.Hour, 0}, {time.Hour, -1}} {
		if _, err := s.RecordServiceRestart(context.Background(), "probe", time.Now(), c.w, c.m); sc.CodeOf(err) != sc.CodeInvalidLaunch {
			t.Errorf("window %v max %d: %v, want invalid_launch", c.w, c.m, err)
		}
	}
	if st, _ := s.ServiceState(context.Background(), "probe"); len(st.Restarts) != 0 || !st.UpdatedAt.IsZero() {
		t.Errorf("a refused bound wrote state: %+v", st)
	}
}
