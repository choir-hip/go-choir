package placement

// The operator's stop of a service: one boolean of the placement row (station S7a).
// Failure list (the design's cases 1 to 7; the behaviours 1 to 6 are also proved on
// both stores in internal/vmctl/service_operator_test.go):
//
//	P1  Set on a service row changes only the bit, the reason and the time; the epoch and a
//	    computer row never move; a computer's id and a "service:" form find nothing
//	P2  Lift clears the bit and raises the epoch by one in one statement, for the observed
//	    epoch only; the reads see the bit and the epoch together
//	P3  a computer's reads and writes name their columns: the column is not in placementColumns
//	P4  the schema step on a database without the column adds it, concurrently and twice, and a
//	    binary that does not name the column (ListServices, EnsureService, restarts) keeps working

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

func TestOperatorStopIsOneBitOfTheServiceRow(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustExec(t, s, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)
	if _, _, err := s.Ensure(ctx, "computer-a", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.SetOperatorStop(ctx, "probe"); found || err != nil {
		t.Fatalf("an absent name: %v %v", found, err)
	}
	if _, found, err := s.SetOperatorStop(ctx, "computer-a"); found || err != nil {
		t.Fatalf("a computer's id as a name: %v %v", found, err)
	}
	if _, _, err := s.SetOperatorStop(ctx, "service:probe"); sc.CodeOf(err) != sc.CodeWrongKind {
		t.Fatalf("%v", err)
	}
	if _, _, err := s.EnsureService(ctx, "probe", "node-a"); err != nil {
		t.Fatal(err)
	}
	row, found, err := s.SetOperatorStop(ctx, "probe")
	if err != nil || !found || !row.OperatorStopped || row.Epoch != 1 || row.Reason != "operator_stop" || row.Kind != sc.KindService {
		t.Fatalf("%+v %v %v", row, found, err)
	}
	if _, _, err := s.LiftOperatorStop(ctx, "probe", 0); err == nil {
		t.Fatal("epoch 0 accepted")
	}
	if _, ok, _ := s.LiftOperatorStop(ctx, "probe", 9); ok {
		t.Fatal("a stale lift matched")
	}
	row, ok, err := s.LiftOperatorStop(ctx, "probe", 1)
	if err != nil || !ok || row.OperatorStopped || row.Epoch != 2 || row.Reason != "operator_start" {
		t.Fatalf("%+v %v %v", row, ok, err)
	}
	rows, _ := s.ListServiceRows(ctx, true)
	if len(rows) != 1 || rows[0].OperatorStopped || rows[0].Epoch != 2 {
		t.Fatalf("%+v", rows)
	}
	if c, err := s.Get(ctx, "computer-a"); err != nil || c.Epoch != 1 {
		t.Fatalf("a computer row moved: %+v %v", c, err)
	}
	if strings.Contains(placementColumns, "operator_stopped") {
		t.Fatal("the column must be read only by the service reads")
	}
}

func TestOperatorStopColumnIsAddedToAnExistingDatabase(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustExec(t, s, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)
	if _, _, err := s.EnsureService(ctx, "probe", "node-a"); err != nil {
		t.Fatal(err)
	}
	s.SetOperatorStop(ctx, "probe")
	mustExec(t, s, `ALTER TABLE placements DROP COLUMN operator_stopped`)
	// A binary that does not name the column keeps working against the old table.
	if rows, err := s.ListServices(ctx, true); err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	if _, _, err := s.EnsureService(ctx, "other", "node-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordServiceRestart(ctx, "probe", time.Now(), sc.ServiceRestartWindow, sc.ServiceMaxRestarts); err != nil {
		t.Fatal(err)
	}
	// Two concurrent schema steps, then once more.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func(i int) { defer wg.Done(); errs[i] = s.EnsureSchema(ctx) }(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListServiceRows(ctx, true)
	if err != nil || len(rows) != 2 || rows[0].OperatorStopped || rows[1].OperatorStopped {
		t.Fatalf("%+v %v", rows, err)
	}
	if _, found, err := s.SetOperatorStop(ctx, "probe"); !found || err != nil {
		t.Fatal(found, err)
	}
}
