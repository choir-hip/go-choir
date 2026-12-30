package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestWALMaintenanceSnapshotGap(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	path := filepath.Join(t.TempDir(), "runtime.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	read := func() {
		t.Helper()
		if _, err := s.ogReadStore.ReadObjectSnapshotFiltered(ctx, "owner", "computer", []objectgraph.ObjectKind{"choir.commitment_record"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, reopen := range []bool{false, true} {
		if reopen {
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if err := s.Reopen(path); err != nil {
				t.Fatal(err)
			}
		}
		s.configureWALMaintenance(func(c *walMaintenanceConfig) { c.interval = time.Hour; c.triggerBytes = dbx.SQLiteJournalSizeLimit })
		read()
		if st := s.walMaintenanceStatsSnapshot(); st != nil {
			t.Fatalf("idle read ran maintenance %+v", st)
		}
		_, release := seedAndPinWAL(t, ctx, s, 70)
		defer release()
		arm := func() {
			t.Helper()
			// Let the worker's timer fire once, then move the next tick out of reach.
			before := s.walMaintenanceStatsSnapshot()
			s.configureWALMaintenance(func(c *walMaintenanceConfig) { c.interval = 100 * time.Millisecond })
			for {
				st := s.walMaintenanceStatsSnapshot()
				if st != nil && (before == nil || st.Runs > before.Runs) && st.LastMaintenance.BackfillIncomplete {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(time.Millisecond):
				}
			}
			s.configureWALMaintenance(func(c *walMaintenanceConfig) { c.interval = time.Hour })
		}
		if !reopen {
			arm()
			read()
			after := s.walMaintenanceStatsSnapshot()
			if after.Runs < 2 || !after.LastMaintenance.SnapshotGap || !after.LastMaintenance.BackfillIncomplete {
				t.Fatalf("missing pinned retry %+v", after)
			}
			read()
			if s.walMaintenanceStatsSnapshot().Runs != after.Runs {
				t.Fatal("retried twice on one incomplete tick")
			}
		}
		arm()
		release()
		read()
		if st := s.walMaintenanceStatsSnapshot(); st.Resets != 1 || !st.LastMaintenance.SnapshotGap || !st.LastMaintenance.ResetSucceeded {
			t.Fatalf("reopen=%t missing gap reset %+v", reopen, st)
		}
	}
}

func TestWALMaintenanceSnapshotGapCancellation(t *testing.T) {
	for _, stop := range []bool{true, false} {
		s := &Store{}
		m := &s.walMaint
		m.gaps = make(chan snapshotGap, 1)
		m.done = make(chan struct{})
		s.recordWALMaintenanceCycle(WALMaintenanceCycle{BackfillIncomplete: true})
		ctx, cancel := context.WithCancel(context.Background())
		finished := make(chan struct{})
		go func() { defer close(finished); s.offerSnapshotGap(ctx) }()
		select {
		case <-m.gaps:
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatal("no gap requested")
		}
		if stop {
			close(m.done)
		} else {
			cancel()
		}
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatal("reader stranded")
		}
		cancel()
		probe, stopProbe := context.WithTimeout(context.Background(), time.Second)
		s.offerSnapshotGap(probe)
		stopProbe()
		if len(m.gaps) != 0 {
			t.Fatal("reused consumed opportunity")
		}
	}
}
