package store

import (
	"context"
	"path/filepath"
	"testing"
	"testing/synctest"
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
		// A slow flush can outlive the reader's 250 ms budget. No additional
		// timer fires here and no writer can reset the file on our behalf.
		for s.walMaintenanceStatsSnapshot().GapRuns < s.walMaintenanceStatsSnapshot().GapOffers {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(time.Millisecond):
			}
		}
		if st := s.walMaintenanceStatsSnapshot(); st.Resets != 1 || st.GapResets != 1 || st.GapRuns < 1 || st.GapOffers < 1 || !st.LastMaintenance.SnapshotGap || !st.LastMaintenance.ResetSucceeded {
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

func TestWALMaintenanceGapWaitBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Store{}
		m := &s.walMaint
		m.gaps = make(chan snapshotGap, 1)
		m.done = make(chan struct{})
		s.recordWALMaintenanceCycle(WALMaintenanceCycle{BackfillIncomplete: true})
		short, cancelShort := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancelShort()
		start := time.Now()
		s.offerSnapshotGap(short)
		if time.Since(start) != 0 || len(m.gaps) != 0 {
			t.Fatal("short deadline spent on maintenance")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.offerSnapshotGap(ctx)
		if elapsed := time.Since(start); elapsed != 250*time.Millisecond || ctx.Err() != nil || len(m.gaps) != 1 {
			t.Fatalf("stalled maintenance consumed %s", elapsed)
		}
		st := s.walMaintenanceStatsSnapshot()
		if st.GapOffers != 1 || st.GapWaitMillis != 250 || st.GapWaitTimeouts != 1 {
			t.Fatalf("stalled wait stats %+v", st)
		}

	})
}

func TestWALMaintenanceGapSharedDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Store{}
		m := &s.walMaint
		m.gaps = make(chan snapshotGap, 1)
		m.done = make(chan struct{})
		s.recordWALMaintenanceCycle(WALMaintenanceCycle{ResetAttempted: true, ResetBusy: true})
		first, cancel := context.WithCancel(context.Background())
		defer cancel()
		start := time.Now()
		time.AfterFunc(100*time.Millisecond, cancel)
		s.offerSnapshotGap(first)
		if len(m.gaps) != 1 || time.Since(start) != 100*time.Millisecond {
			t.Fatal("busy reset did not offer a gap")
		}
		s.offerSnapshotGap(context.Background())
		if time.Since(start) != 250*time.Millisecond || len(m.gaps) != 1 {
			t.Fatal("next read did not share original deadline")
		}
		s.offerSnapshotGap(context.Background())
		if time.Since(start) != 250*time.Millisecond {
			t.Fatal("extended an expired gap")
		}
	})
}
