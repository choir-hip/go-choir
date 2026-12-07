package placement

// BumpServiceEpoch (station S7a). Failure list:
//
//	B1  a placed row at the observed epoch goes to epoch+1, once; the same observed epoch again is
//	    (false, nil) and bumps nothing
//	B2  a removed row, a row at another epoch and an absent name are (false, nil) and unchanged
//	B3  service_state (restart times, the hold) is exactly as it was
//	B4  no computer row is reachable: a "service:" form is wrong_kind, a computer's id as a name
//	    finds no service row, a computer row's epoch is unchanged; a bad epoch is refused

import (
	"context"
	"testing"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

func TestBumpServiceEpoch(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mustExec(t, s, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)
	if _, _, err := s.EnsureService(ctx, "probe", "node-a"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Ensure(ctx, "computer-a", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := s.RecordServiceRestart(ctx, "probe", time.Now().Add(-time.Duration(i)*time.Minute), sc.ServiceRestartWindow, sc.ServiceMaxRestarts); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := s.ServiceState(ctx, "probe")

	p, ok, err := s.BumpServiceEpoch(ctx, "probe", 1)
	if err != nil || !ok || p.Epoch != 2 || p.State != StatePlaced || p.SiteID != "node-a" || p.Kind != sc.KindService {
		t.Fatalf("%+v %v %v", p, ok, err)
	}
	if _, ok, err := s.BumpServiceEpoch(ctx, "probe", 1); ok || err != nil { // B1: the repeat
		t.Fatalf("a repeat bumped: %v %v", ok, err)
	}
	if _, ok, _ := s.BumpServiceEpoch(ctx, "probe", 7); ok { // B2
		t.Fatal("a row at another epoch bumped")
	}
	if _, ok, err := s.BumpServiceEpoch(ctx, "absent", 1); ok || err != nil {
		t.Fatalf("absent: %v %v", ok, err)
	}
	after, _ := s.ServiceState(ctx, "probe") // B3
	if len(after.Restarts) != len(before.Restarts) || (after.HeldAt == nil) != (before.HeldAt == nil) {
		t.Fatalf("service_state changed: %+v -> %+v", before, after)
	}
	if ok, err := s.RemoveService(ctx, "probe", 2); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, ok, _ := s.BumpServiceEpoch(ctx, "probe", 2); ok {
		t.Fatal("a tombstone bumped")
	}
	rows, _ := s.ListServices(ctx, true)
	if len(rows) != 1 || rows[0].Epoch != 2 || rows[0].State != StateRemoved {
		t.Fatalf("%+v", rows)
	}
	// B4
	if _, _, err := s.BumpServiceEpoch(ctx, "service:probe", 1); sc.CodeOf(err) != sc.CodeWrongKind {
		t.Fatalf("service form: %v", err)
	}
	if _, ok, err := s.BumpServiceEpoch(ctx, "computer-a", 1); ok || err != nil {
		t.Fatalf("a computer's id as a name: %v %v", ok, err)
	}
	if _, _, err := s.BumpServiceEpoch(ctx, "probe", 0); err == nil {
		t.Fatal("epoch 0 accepted")
	}
	c, err := s.Get(ctx, "computer-a")
	if err != nil || c.Epoch != 1 {
		t.Fatalf("%+v %v", c, err)
	}
}
