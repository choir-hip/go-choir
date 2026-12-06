package placement

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
)

func TestMain(m *testing.M) { os.Exit(dbxtest.Main(m)) }

func newStore(t *testing.T) *Store {
	t.Helper()
	s := NewStore(dbxtest.Postgres(t))
	if err := s.EnsureSchema(context.Background()); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	return s
}

func TestSchemaSeedsNodeBAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	site, err := s.Site(ctx, DefaultHomeSiteID)
	if err != nil {
		t.Fatal(err)
	}
	if !site.HasRole(RoleHome) || !site.HasRole(RoleSite) || !site.HasRole(RoleEdge) || site.State != SiteActive || site.Epoch != 1 {
		t.Fatalf("node-b = %+v", site)
	}
	// An operator's change survives a second EnsureSchema (a vmctl restart).
	if _, err := s.SetSiteState(ctx, DefaultHomeSiteID, 1, SiteDraining); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	site, _ = s.Site(ctx, DefaultHomeSiteID)
	if site.State != SiteDraining || site.Epoch != 2 {
		t.Fatalf("EnsureSchema rewrote the site row: %+v", site)
	}
}

func TestEnsureIsIdempotentAndNeverBumpsEpoch(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	p, created, err := s.Ensure(ctx, "computer-a", DefaultHomeSiteID)
	if err != nil || !created || p.Epoch != 1 || p.SiteID != DefaultHomeSiteID || p.State != StatePlaced {
		t.Fatalf("first Ensure = %+v created=%v err=%v", p, created, err)
	}
	for i := 0; i < 3; i++ {
		again, created, err := s.Ensure(ctx, "computer-a", DefaultHomeSiteID)
		if err != nil || created || again != p {
			t.Fatalf("Ensure #%d = %+v created=%v err=%v, want %+v untouched", i, again, created, err, p)
		}
	}
	// An Ensure at another site does not move a placed computer either.
	if _, err := s.SetSiteState(ctx, DefaultHomeSiteID, 1, SiteActive); err != nil {
		t.Fatal(err)
	}
	n, err := s.EnsureAll(ctx, DefaultHomeSiteID, []string{"computer-a", "computer-b"})
	if err != nil || n != 1 {
		t.Fatalf("EnsureAll wrote %d (%v), want 1", n, err)
	}
}

func TestTwoWritersAtOneEpochExactlyOneSucceeds(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','server','site,edge','active',1,now())`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Ensure(ctx, "computer-race", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 20; round++ {
		cur, _ := s.Get(ctx, "computer-race")
		var wins, stale int32
		var wg sync.WaitGroup
		for _, to := range []string{"node-a", DefaultHomeSiteID} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := s.Move(ctx, "computer-race", cur.Epoch, to, StatePlaced, "", "test")
				switch {
				case err == nil:
					atomic.AddInt32(&wins, 1)
				case errors.Is(err, ErrStale):
					atomic.AddInt32(&stale, 1)
				default:
					t.Errorf("Move: %v", err)
				}
			}()
		}
		wg.Wait()
		if wins != 1 || stale != 1 {
			t.Fatalf("round %d: wins=%d stale=%d, want 1 and 1", round, wins, stale)
		}
		after, _ := s.Get(ctx, "computer-race")
		if after.Epoch != cur.Epoch+1 {
			t.Fatalf("epoch %d -> %d", cur.Epoch, after.Epoch)
		}
	}
	// A writer holding an old epoch is refused.
	if _, err := s.Move(ctx, "computer-race", 1, "node-a", StatePlaced, "", "late"); !errors.Is(err, ErrStale) {
		t.Fatalf("late writer: %v", err)
	}
	if _, err := s.Move(ctx, "computer-none", 1, "node-a", StatePlaced, "", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing row: %v", err)
	}
}

func TestSiteStateIsCompareAndSwap(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, err := s.SetSiteState(ctx, DefaultHomeSiteID, 7, SiteDraining); !errors.Is(err, ErrStale) {
		t.Fatalf("stale site write: %v", err)
	}
	if _, err := s.SetSiteState(ctx, DefaultHomeSiteID, 1, "bogus"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bogus state: %v", err)
	}
	if _, err := s.SetSiteState(ctx, "node-z", 1, SiteActive); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing site: %v", err)
	}
}

func TestRemoveTombstonesAndRecreationTakesTheNextEpoch(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, _, err := s.Ensure(ctx, "computer-r", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, "computer-r"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, "computer-r"); err != nil {
		t.Fatalf("second Remove: %v", err)
	}
	if err := s.Remove(ctx, "computer-never"); err != nil {
		t.Fatalf("Remove of a missing row: %v", err)
	}
	p, _ := s.Get(ctx, "computer-r")
	if p.State != StateRemoved || p.Epoch != 2 {
		t.Fatalf("tombstone = %+v", p)
	}
	p, created, err := s.Ensure(ctx, "computer-r", DefaultHomeSiteID)
	if err != nil || !created || p.State != StatePlaced || p.Epoch != 3 {
		t.Fatalf("recreated = %+v created=%v err=%v", p, created, err)
	}
}

func TestDatabaseErrorsAreNotReportedAsStale(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, _, err := s.Ensure(ctx, "computer-e", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	_ = s.db.Close()
	if _, err := s.Move(ctx, "computer-e", 1, DefaultHomeSiteID, StatePlaced, "", ""); err == nil || errors.Is(err, ErrStale) || errors.Is(err, ErrNotFound) {
		t.Fatalf("Move on a dead database = %v, want a real error", err)
	}
	if _, err := s.SetSiteState(ctx, DefaultHomeSiteID, 1, SiteActive); err == nil || errors.Is(err, ErrStale) || errors.Is(err, ErrNotFound) {
		t.Fatalf("SetSiteState on a dead database = %v, want a real error", err)
	}
}

func TestMoveToAnUnknownSiteIsInvalidNotStale(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, _, err := s.Ensure(ctx, "computer-f", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(ctx, "computer-f", 1, "node-nowhere", StatePlaced, "", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Move to an unknown site = %v, want ErrInvalid", err)
	}
	if p, _ := s.Get(ctx, "computer-f"); p.Epoch != 1 || p.SiteID != DefaultHomeSiteID {
		t.Fatalf("a refused move changed the row: %+v", p)
	}
}

func TestMoveReturnsTheRowItWroteEvenUnderContention(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, _, err := s.Ensure(ctx, "computer-g", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	p, err := s.Move(ctx, "computer-g", 1, DefaultHomeSiteID, StateMoving, DefaultHomeSiteID, "mine")
	if err != nil || p.Epoch != 2 || p.Reason != "mine" || p.State != StateMoving {
		t.Fatalf("Move = %+v %v", p, err)
	}
}

func TestIdsAreTrimmedEverywhere(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, _, err := s.Ensure(ctx, "  computer-h ", " "+DefaultHomeSiteID+" "); err != nil {
		t.Fatal(err)
	}
	p, err := s.Get(ctx, " computer-h")
	if err != nil || p.ComputerID != "computer-h" || p.SiteID != DefaultHomeSiteID {
		t.Fatalf("Get = %+v %v", p, err)
	}
	if _, err := s.Move(ctx, " computer-h ", 1, " "+DefaultHomeSiteID, StatePlaced, "", ""); err != nil {
		t.Fatalf("Move: %v", err)
	}
	if err := s.Remove(ctx, " computer-h "); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Get(ctx, "computer-h"); p.State != StateRemoved {
		t.Fatalf("Remove did not find the trimmed id: %+v", p)
	}
	if rows, _ := s.List(ctx); len(rows) != 1 {
		t.Fatalf("rows = %+v, want exactly one", rows)
	}
}

func TestEnsureNeverAnswersARemovedRowWithNoError(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, _, err := s.Ensure(ctx, "computer-i", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if err := s.Remove(ctx, "computer-i"); err != nil && !errors.Is(err, ErrStale) {
					t.Errorf("Remove: %v", err)
				}
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				p, _, err := s.Ensure(ctx, "computer-i", DefaultHomeSiteID)
				if err == nil && p.State == StateRemoved {
					t.Errorf("Ensure answered a removed row with no error: %+v", p)
				}
				if err != nil && !errors.Is(err, ErrStale) {
					t.Errorf("Ensure: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}

// Station M5: moving -> placed on the target at the SAME epoch, by
// compare-and-swap, idempotent, and refused for any other row.
func TestCompleteMoveKeepsTheMovingEpochAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','server','site','active',1,now())`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Ensure(ctx, "computer-m5", DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteMove(ctx, "computer-m5", 1, "node-a", "x", ""); !errors.Is(err, ErrStale) {
		t.Fatalf("CompleteMove of a placed row = %v, want ErrStale", err)
	}
	m, err := s.Move(ctx, "computer-m5", 1, DefaultHomeSiteID, StateMoving, "node-a", "move:1")
	if err != nil || m.Epoch != 2 {
		t.Fatalf("Move = %+v %v", m, err)
	}
	if _, err := s.CompleteMove(ctx, "computer-m5", 2, "node-b", "x", ""); !errors.Is(err, ErrStale) {
		t.Fatalf("CompleteMove to a site that is not the target = %v, want ErrStale", err)
	}
	if _, err := s.CompleteMove(ctx, "computer-m5", 1, "node-a", "x", ""); !errors.Is(err, ErrStale) {
		t.Fatalf("CompleteMove at another epoch = %v, want ErrStale", err)
	}
	p, err := s.CompleteMove(ctx, "computer-m5", 2, "node-a", "move:1 done", "")
	if err != nil || p.Epoch != 2 || p.SiteID != "node-a" || p.State != StatePlaced || p.TargetSiteID != "" {
		t.Fatalf("CompleteMove = %+v %v", p, err)
	}
	again, err := s.CompleteMove(ctx, "computer-m5", 2, "node-a", "move:1 done", "")
	if err != nil || again.Epoch != 2 || again.SiteID != "node-a" {
		t.Fatalf("second CompleteMove = %+v %v", again, err)
	}
}
