package snapshot

import (
	"context"
	"errors"
	"fmt"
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
	if len(phases) < 3 || phases[0] != "probe" || phases[1] != "download" || phases[len(phases)-1] != "verify" || lastDone == 0 {
		t.Fatalf("phases %v, last bytes done %d", phases, lastDone)
	}
}

// countingTape counts and optionally stalls record fetches.
type countingTape struct {
	*fakeTape
	fetches atomic.Int32
	stall   bool
}

func (c *countingTape) FetchPayload(ctx context.Context, id, digest string) ([]byte, error) {
	c.fetches.Add(1)
	if c.stall {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return c.fakeTape.FetchPayload(ctx, id, digest)
}

func TestARecordFetchThatNeverAnswersEndsAtItsStepTimeout(t *testing.T) {
	f := newFixture(t, ChunkSize)
	if _, err := TakeSnapshot(context.Background(), f.cfg); err != nil {
		t.Fatal(err)
	}
	prev := restoreStepTimeout
	restoreStepTimeout = 150 * time.Millisecond
	t.Cleanup(func() { restoreStepTimeout = prev })
	tape := &countingTape{fakeTape: f.tape, stall: true}
	dest := filepath.Join(t.TempDir(), "state.db")
	cfg := f.restoreConfig(dest)
	cfg.Source = tape
	started := time.Now()
	_, err := Restore(context.Background(), cfg)
	if err == nil {
		t.Fatal("a restore whose record never came succeeded")
	}
	if time.Since(started) > 20*time.Second {
		t.Fatalf("the restore waited %s on a record fetch with a 150ms step timeout", time.Since(started))
	}
	if _, statErr := os.Lstat(dest); statErr == nil {
		t.Fatal("a failed restore left a state file")
	}
}

// failingChunks answers every download after a delay with an error.
type failingChunks struct {
	*memChunks
	gets  atomic.Int32
	delay time.Duration
}

func (c *failingChunks) GetChunk(ctx context.Context, _ string) ([]byte, error) {
	c.gets.Add(1)
	select {
	case <-time.After(c.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return nil, errors.New("host refused")
}

func TestOneCeilingBoundsEveryCandidateTogether(t *testing.T) {
	f := twoSnapshots(t)
	if _, err := TakeSnapshot(context.Background(), f.cfg); err != nil {
		t.Fatal(err)
	}
	prev := restoreCeiling
	restoreCeiling = 250 * time.Millisecond
	t.Cleanup(func() { restoreCeiling = prev })
	fail := &failingChunks{memChunks: f.chunks, delay: 120 * time.Millisecond}
	cfg := f.restoreConfig(filepath.Join(t.TempDir(), "state.db"))
	cfg.Chunks = fail
	cfg.Budget = func(int64) (time.Duration, error) { return time.Hour, nil } // each candidate alone has an hour
	started := time.Now()
	_, err := Restore(context.Background(), cfg)
	if !errors.Is(err, ErrRestoreDeadline) {
		t.Fatalf("err = %v, want the ceiling's ErrRestoreDeadline", err)
	}
	if time.Since(started) > 10*time.Second || fail.gets.Load() > 3 {
		t.Fatalf("three candidates took %s and %d downloads under a 250ms ceiling", time.Since(started), fail.gets.Load())
	}
}

func TestATooLargeRefusalStopsTheInstallAtOnce(t *testing.T) {
	f := twoSnapshots(t)
	tape := &countingTape{fakeTape: f.tape}
	cfg := f.restoreConfig(filepath.Join(t.TempDir(), "state.db"))
	cfg.Source = tape
	cfg.Budget = func(int64) (time.Duration, error) { return 0, ErrRestoreTooLarge }
	if _, err := Restore(context.Background(), cfg); !errors.Is(err, ErrRestoreTooLarge) {
		t.Fatalf("err = %v", err)
	}
	if got := tape.fetches.Load(); got != 1 {
		t.Fatalf("%d record fetches: a snapshot too large for the time is not retried with older ones", got)
	}
}

func TestTheIntegrityCheckHasItsOwnDeadlineAndBeatsOnlyWhileItRuns(t *testing.T) {
	f := newFixture(t, ChunkSize)
	if _, err := TakeSnapshot(context.Background(), f.cfg); err != nil {
		t.Fatal(err)
	}
	prevBeat, prevDeadline := verifyHeartbeatEvery, verifyDeadlineFor
	verifyHeartbeatEvery = 10 * time.Millisecond
	verifyDeadlineFor = func(int64) time.Duration { return 200 * time.Millisecond }
	t.Cleanup(func() { verifyHeartbeatEvery, verifyDeadlineFor = prevBeat, prevDeadline })
	var beats atomic.Int32
	var lastBeat atomic.Int64
	var verifyEnded atomic.Int64
	cfg := f.restoreConfig(filepath.Join(t.TempDir(), "state.db"))
	cfg.Verify = func(ctx context.Context, _ Record, _ string) error {
		<-ctx.Done() // a check that hangs
		verifyEnded.Store(time.Now().UnixNano())
		return ctx.Err()
	}
	cfg.Progress = func(p RestoreProgress) {
		if p.Phase == "verify-beat" {
			beats.Add(1)
			lastBeat.Store(time.Now().UnixNano())
		}
	}
	started := time.Now()
	_, err := Restore(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "integrity check ran past its") {
		t.Fatalf("err = %v, want the check's own deadline", err)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatalf("a hung check ran %s past a 200ms deadline", time.Since(started))
	}
	if beats.Load() < 3 {
		t.Fatalf("%d heartbeats while the check ran", beats.Load())
	}
	if lastBeat.Load() > verifyEnded.Load() {
		t.Fatal("a heartbeat was reported after the check ended")
	}
}

// flakyGet fails the first `failures` downloads, then serves.
type flakyGet struct {
	*memChunks
	failures atomic.Int32
	gets     atomic.Int32
}

func (c *flakyGet) GetChunk(ctx context.Context, d string) ([]byte, error) {
	c.gets.Add(1)
	if c.failures.Add(-1) >= 0 {
		return nil, errors.New("connection reset")
	}
	return c.memChunks.GetChunk(ctx, d)
}

func TestAChunkDownloadThatFailsOnceIsRetriedAndNoGenerationIsLost(t *testing.T) {
	f := twoSnapshots(t)
	prev := chunkGetBackoff
	chunkGetBackoff = time.Millisecond
	t.Cleanup(func() { chunkGetBackoff = prev })
	want, err := Restore(context.Background(), f.restoreConfig(filepath.Join(t.TempDir(), "want.db")))
	if err != nil {
		t.Fatal(err)
	}
	flaky := &flakyGet{memChunks: f.chunks}
	flaky.failures.Store(1)
	var retries atomic.Int32
	cfg := f.restoreConfig(filepath.Join(t.TempDir(), "state.db"))
	cfg.Chunks = flaky
	cfg.Progress = func(p RestoreProgress) {
		if p.Phase == "retry" {
			retries.Add(1)
		}
	}
	rec, err := Restore(context.Background(), cfg)
	if err != nil {
		t.Fatalf("a single failed GET discarded the restore: %v", err)
	}
	if rec.PageDigest != want.PageDigest || retries.Load() != 1 {
		t.Fatalf("restored %s after %d retries, want the newest snapshot %s after one", rec.PageDigest, retries.Load(), want.PageDigest)
	}
	// Two failures in a row on one chunk: the candidate is abandoned.
	flaky.failures.Store(1 << 20)
	if _, err := Restore(context.Background(), RestoreConfig{ComputerID: testComputer, DestPath: filepath.Join(t.TempDir(), "s.db"), Source: f.tape, Chunks: flaky, Cipher: f.cipher, Verify: cfg.Verify}); err == nil {
		t.Fatal("a chunk that never downloads was restored")
	}
}

// slowHolds answers each batch of the held question after a delay.
type slowHolds struct {
	*memChunks
	calls atomic.Int32
	delay time.Duration
}

func (s *slowHolds) HoldsChunks(ctx context.Context, digests []string) (map[string]bool, error) {
	s.calls.Add(1)
	time.Sleep(s.delay)
	out := make(map[string]bool, len(digests))
	for _, d := range digests {
		out[d] = true
	}
	return out, nil
}

// At the paper's size the probe is 21 serial batches, each with its own
// timeout, each reporting progress; it is not one 5-minute request over every
// digest.
func TestTheHeldChunksProbeOf21000DigestsIsBatchedWithAProgressStepEach(t *testing.T) {
	digests := make([]string, 21000)
	for i := range digests {
		digests[i] = fmt.Sprintf("%064x", i)
	}
	prev := restoreStepTimeout
	restoreStepTimeout = 2 * time.Second // each batch's own timeout; the whole takes longer
	t.Cleanup(func() { restoreStepTimeout = prev })
	slow := &slowHolds{memChunks: newMemChunks(), delay: 150 * time.Millisecond}
	var steps int
	started := time.Now()
	if err := probeChunksBatch(context.Background(), slow, digests, func() { steps++ }); err != nil {
		t.Fatal(err)
	}
	want := (21000 + 1023) / 1024 // 21
	if int(slow.calls.Load()) != want || steps != want {
		t.Fatalf("%d requests and %d progress steps for 21,000 digests, want %d of each", slow.calls.Load(), steps, want)
	}
	if took := time.Since(started); took < time.Duration(want)*150*time.Millisecond || took > 20*time.Second {
		t.Fatalf("the probe took %s", took)
	}
	// Worst case at 25 ms a round trip: 21 requests, 0.5 s, far under one step timeout.
}

func (s *slowHolds) RestorableChunks(ctx context.Context, digests []string) (map[string]bool, error) {
	return s.HoldsChunks(ctx, digests)
}
