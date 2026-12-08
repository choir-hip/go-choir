package snapshot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Ways the restore's time could fail, written before the code:
//
//  R1. the deadline is a fixed number (30 minutes) that an 82 GiB restore
//      cannot meet: it is the snapshot's size over a stated rate above a floor,
//      under a ceiling, and the three sizes of the problem (1 GiB, 82 GiB,
//      500 GiB) come out as stated;
//  R2. a restore that runs past its deadline leaves a state file, a staging
//      file or a partial install, or goes on to download an older snapshot of
//      the same size, or reports a bare "context deadline exceeded";
//  R3. a caller that cannot wait (the in-place request) is not told, before
//      anything is downloaded, that the snapshot cannot be installed in its
//      time;
//  R4. a long restore says nothing until it ends.

func TestRestoreDeadlineScalesWithTheSnapshotAndIsBoundedBothWays(t *testing.T) {
	const gib = int64(1) << 30
	for _, tc := range []struct {
		name string
		size int64
		want time.Duration
	}{
		{"nothing", 0, RestoreDeadlineFloor},
		{"1 GiB", gib, 30*time.Minute + 51*time.Second},
		{"82 GiB", 82 * gib, 30*time.Minute + 4198*time.Second}, // 99 m 58 s
		{"500 GiB", 500 * gib, 30*time.Minute + 25600*time.Second},
		{"2 TiB", 2048 * gib, RestoreDeadlineCeiling},
	} {
		if got := RestoreDeadline(tc.size); got != tc.want {
			t.Errorf("%s: deadline %s, want %s", tc.name, got, tc.want)
		}
	}
	if got := RestoreDeadline(82 * gib); got < 90*time.Minute {
		t.Errorf("an 82 GiB restore gets %s, under the host's 90 minute boot window it must outlast", got)
	}
}

// slowChunks never answers a download until its context ends.
type slowChunks struct {
	*memChunks
	gets atomic.Int32
}

func (s *slowChunks) GetChunk(ctx context.Context, _ string) ([]byte, error) {
	s.gets.Add(1)
	<-ctx.Done()
	return nil, ctx.Err()
}

func twoSnapshots(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, ChunkSize*2)
	for i := 0; i < 2; i++ {
		if _, err := TakeSnapshot(context.Background(), f.cfg); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Write.Exec(`INSERT INTO blobs (id, body, note) VALUES (?, randomblob(70000), 'next')`, 900000+i); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func TestARestorePastItsDeadlineFailsCleanlyAndTriesNoOlderSnapshot(t *testing.T) {
	f := twoSnapshots(t)
	slow := &slowChunks{memChunks: f.chunks}
	dest := filepath.Join(t.TempDir(), "state.db")
	cfg := f.restoreConfig(dest)
	cfg.Chunks = slow
	cfg.Budget = func(int64) (time.Duration, error) { return 150 * time.Millisecond, nil }
	started := time.Now()
	_, err := Restore(context.Background(), cfg)
	if !errors.Is(err, ErrRestoreDeadline) {
		t.Fatalf("err = %v, want ErrRestoreDeadline", err)
	}
	if !strings.Contains(err.Error(), "-byte snapshot") {
		t.Fatalf("the error does not say what the deadline was for: %v", err)
	}
	if time.Since(started) > 20*time.Second {
		t.Fatalf("the restore ran %s past a 150ms deadline", time.Since(started))
	}
	if got := slow.gets.Load(); got != 1 {
		t.Fatalf("%d chunk downloads: a deadline must not go on to an older snapshot", got)
	}
	if _, statErr := os.Lstat(dest); statErr == nil {
		t.Fatal("a restore past its deadline left a state file")
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), ".snapshot-restore-*"))
	if len(left) != 0 {
		t.Fatalf("a restore past its deadline left staging files %v", left)
	}
}

func TestABudgetThatRefusesRefusesBeforeAnythingIsDownloaded(t *testing.T) {
	f := newFixture(t, ChunkSize*2)
	if _, err := TakeSnapshot(context.Background(), f.cfg); err != nil {
		t.Fatal(err)
	}
	slow := &slowChunks{memChunks: f.chunks}
	dest := filepath.Join(t.TempDir(), "state.db")
	cfg := f.restoreConfig(dest)
	cfg.Chunks = slow
	cfg.Budget = func(size int64) (time.Duration, error) { return 0, ErrRestoreTooLarge }
	_, err := Restore(context.Background(), cfg)
	if !errors.Is(err, ErrRestoreTooLarge) {
		t.Fatalf("err = %v, want ErrRestoreTooLarge", err)
	}
	if slow.gets.Load() != 0 {
		t.Fatal("a refused snapshot was downloaded")
	}
	if _, statErr := os.Lstat(dest); statErr == nil {
		t.Fatal("a refused snapshot left a state file")
	}
}

func TestARestoreReportsItsPhasesAndBytes(t *testing.T) {
	f := newFixture(t, ChunkSize*3)
	if _, err := TakeSnapshot(context.Background(), f.cfg); err != nil {
		t.Fatal(err)
	}
	var phases []string
	var lastDone int64
	cfg := f.restoreConfig(filepath.Join(t.TempDir(), "state.db"))
	cfg.ProgressEvery = time.Nanosecond // every chunk
	cfg.Progress = func(p RestoreProgress) {
		phases = append(phases, p.Phase)
		if p.Phase == "download" && p.Done < lastDone {
			t.Errorf("progress went back: %d after %d", p.Done, lastDone)
		}
		if p.Phase == "download" {
			lastDone = p.Done
		}
	}
	if _, err := Restore(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if len(phases) < 3 || phases[0] != "download" || phases[len(phases)-1] != "verify" || lastDone == 0 {
		t.Fatalf("phases %v, last bytes done %d", phases, lastDone)
	}
}
