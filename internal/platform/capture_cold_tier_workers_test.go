package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/s3cold"
)

// Parallel tiering of capture bodies. Failure list, written before the code;
// each is a way CaptureTierOptions.Workers goes wrong:
//
//  1. the workers do not run at once (the backlog drains no faster), or more
//     than Workers run at once (memory and connections are unbounded);
//  2. the shared counts are wrong or raced;
//  3. MaxFiles is exceeded, or a failed body uses up one of its slots;
//  4. TimeBudget or a cancelled context hangs the pass, returns while a worker
//     is still running, or is not reported;
//  5. one body's failure removes it, or stops or corrupts a sibling;
//  6. a body a writer refreshed during its upload is removed.

// gatedCaptureStore holds every first HEAD until `want` of them are in flight
// (or one second passed), and records the peak number of bodies in flight.
type gatedCaptureStore struct {
	*s3cold.Client
	want      int32
	inFlight  atomic.Int32
	peak      atomic.Int32
	open      chan struct{}
	openOnce  sync.Once
	putDelay  time.Duration
	failPutOf map[string]bool
}

func newGatedCaptureStore(c *s3cold.Client, want int) *gatedCaptureStore {
	return &gatedCaptureStore{Client: c, want: int32(want), open: make(chan struct{})}
}

func (g *gatedCaptureStore) PutFile(ctx context.Context, key, localPath, sha string, size int64) error {
	n := g.inFlight.Add(1)
	defer g.inFlight.Add(-1)
	for {
		p := g.peak.Load()
		if n <= p || g.peak.CompareAndSwap(p, n) {
			break
		}
	}
	if n >= g.want {
		g.openOnce.Do(func() { close(g.open) })
	}
	select {
	case <-g.open:
	case <-time.After(time.Second):
	case <-ctx.Done():
		return ctx.Err()
	}
	time.Sleep(g.putDelay)
	if g.failPutOf[sha] {
		return errors.New("put refused")
	}
	return g.Client.PutFile(ctx, key, localPath, sha, size)
}

func manyColdBodies(t *testing.T, root string, n int) (hashes, paths []string, bytes int64) {
	t.Helper()
	for i := 0; i < n; i++ {
		content := fmt.Sprintf("parallel body %03d", i)
		h, p := coldBodyAt(t, root, content, thirtyOneDays)
		hashes, paths = append(hashes, h), append(paths, p)
		bytes += int64(len(content))
	}
	return hashes, paths, bytes
}

func remaining(paths []string) (n int) {
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			n++
		}
	}
	return n
}

func TestTierCaptureBodiesWorkersTierEverythingWithExactCounts(t *testing.T) {
	for _, workers := range []int{8, 16} {
		t.Run(fmt.Sprint(workers), func(t *testing.T) {
			root := t.TempDir()
			mock, client := newCaptureS3(t)
			hashes, paths, total := manyColdBodies(t, root, 60)
			for i := 0; i < 5; i++ {
				coldBodyAt(t, root, fmt.Sprintf("young %d", i), time.Hour)
			}
			// Seven objects are already on S3.
			for i := 0; i < 7; i++ {
				fi, err := os.Stat(paths[i])
				if err != nil {
					t.Fatal(err)
				}
				if err := client.PutFile(context.Background(), captureColdKey("choir-cold", hashes[i]), paths[i], hashes[i], fi.Size()); err != nil {
					t.Fatal(err)
				}
			}
			store := newGatedCaptureStore(client, workers)
			var lines []string // appended without a lock: Progress is serialized
			rep, err := TierCaptureBodies(context.Background(), root, store, CaptureTierOptions{
				Workers: workers, CollectResults: true,
				Progress: func(s string) { lines = append(lines, s) },
			})
			if err != nil {
				t.Fatalf("tier: %v (%+v)", err, rep)
			}
			if rep.Scanned != 65 || rep.Tiered != 60 || rep.AlreadyOnS3 != 7 || rep.BytesTiered != total || rep.SkippedYoung != 5 || rep.Errors != 0 {
				t.Fatalf("report: %+v", rep)
			}
			if len(rep.Results) != 60 || len(lines) != 60 {
				t.Fatalf("results %d, progress %d", len(rep.Results), len(lines))
			}
			if remaining(paths) != 0 || mock.objectCount() != 60 {
				t.Fatalf("%d local bodies left, %d objects", remaining(paths), mock.objectCount())
			}
			if peak := int(store.peak.Load()); peak != workers {
				t.Fatalf("peak bodies in flight = %d, want %d", peak, workers)
			}
		})
	}
}

func TestTierCaptureBodiesWorkersNeverExceedMaxFiles(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	_, paths, _ := manyColdBodies(t, root, 40)
	for _, max := range []int{1, 5, 13} {
		before := remaining(paths)
		rep, err := TierCaptureBodies(context.Background(), root, newGatedCaptureStore(client, min(max, 8)), CaptureTierOptions{Workers: 8, MaxFiles: max})
		if err != nil || rep.Tiered != max || before-remaining(paths) != max {
			t.Fatalf("MaxFiles %d: removed %d, %+v %v", max, before-remaining(paths), rep, err)
		}
	}
	if mock.objectCount() != 19 {
		t.Fatalf("objects = %d, want 19", mock.objectCount())
	}
	rep, err := TierCaptureBodies(context.Background(), root, nil, CaptureTierOptions{Workers: 8, MaxFiles: 3, DryRun: true})
	if err != nil || rep.WouldTier != 3 {
		t.Fatalf("dry run MaxFiles: %+v %v", rep, err)
	}
}

func TestTierCaptureBodiesWorkersFailedBodiesKeepTheirFileAndUseNoSlot(t *testing.T) {
	root := t.TempDir()
	_, client := newCaptureS3(t)
	hashes, paths, _ := manyColdBodies(t, root, 30)
	store := newGatedCaptureStore(client, 8)
	store.failPutOf = map[string]bool{hashes[0]: true, hashes[1]: true, hashes[2]: true}
	// A corrupt body: right name, other bytes.
	corrupt := paths[3]
	if err := os.WriteFile(corrupt, []byte("not what the name says"), 0o640); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-thirtyOneDays)
	if err := os.Chtimes(corrupt, old, old); err != nil {
		t.Fatal(err)
	}
	rep, err := TierCaptureBodies(context.Background(), root, store, CaptureTierOptions{Workers: 8, MaxFiles: 26})
	if err == nil || rep.FirstError == "" || rep.Errors != 4 || rep.Tiered != 26 {
		t.Fatalf("report: %+v %v", rep, err)
	}
	for _, p := range paths[:4] {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("a failed body was removed: %v", err)
		}
	}
	if remaining(paths) != 4 {
		t.Fatalf("%d local bodies left, want the 4 failed", remaining(paths))
	}
}

func TestTierCaptureBodiesWorkersStopOnBudgetAndCancelWithoutLeaking(t *testing.T) {
	root := t.TempDir()
	_, client := newCaptureS3(t)
	_, paths, _ := manyColdBodies(t, root, 60)
	store := newGatedCaptureStore(client, 8)
	store.putDelay = 60 * time.Millisecond
	rep, err := TierCaptureBodies(context.Background(), root, store, CaptureTierOptions{Workers: 8, TimeBudget: 30 * time.Millisecond})
	if err != nil || !rep.StoppedByBudget || rep.Tiered >= 60 {
		t.Fatalf("budget: %+v %v", rep, err)
	}
	if store.inFlight.Load() != 0 || 60-remaining(paths) != rep.Tiered {
		t.Fatalf("returned with work in flight: %d, removed %d, %+v", store.inFlight.Load(), 60-remaining(paths), rep)
	}

	ctx, cancel := context.WithCancel(context.Background())
	left := remaining(paths)
	store = newGatedCaptureStore(client, 8)
	store.putDelay = 20 * time.Millisecond
	var once sync.Once
	rep, err = TierCaptureBodies(ctx, root, store, CaptureTierOptions{Workers: 8, Progress: func(string) { once.Do(cancel) }})
	if !errors.Is(err, context.Canceled) && (err == nil || !strings.Contains(err.Error(), "context canceled")) {
		t.Fatalf("cancel: %+v %v", rep, err)
	}
	if store.inFlight.Load() != 0 || left-remaining(paths) != rep.Tiered || rep.Tiered >= left {
		t.Fatalf("cancel: in flight %d, removed %d, %+v", store.inFlight.Load(), left-remaining(paths), rep)
	}

	// A worker's last statement releases the WaitGroup, so it may still be
	// unwinding for an instant.
	deadline := time.Now().Add(2 * time.Second)
	buf := make([]byte, 1<<20)
	for {
		stacks := string(buf[:runtime.Stack(buf, true)])
		if !strings.Contains(stacks, "platform.TierCaptureBodies.func") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("a tiering worker outlived its pass:\n%s", stacks)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTierCaptureBodiesWorkersKeepRefreshedBodies(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	_, paths, _ := manyColdBodies(t, root, 32)
	reused := map[string]bool{}
	for i := 0; i < len(paths); i += 2 {
		reused[filepath.Base(paths[i])] = true
	}
	rep, err := TierCaptureBodies(context.Background(), root, client, CaptureTierOptions{
		Workers: 8,
		beforeEvict: func(p string) {
			if reused[filepath.Base(p)] {
				now := time.Now()
				if err := os.Chtimes(p, now, now); err != nil {
					t.Error(err)
				}
			}
		},
	})
	if err != nil || rep.Tiered != 16 || rep.SkippedYoung != 16 {
		t.Fatalf("report: %+v %v", rep, err)
	}
	for i, p := range paths {
		_, err := os.Stat(p)
		if (i%2 == 0) != (err == nil) {
			t.Fatalf("body %d: stat %v", i, err)
		}
	}
	if mock.objectCount() != 32 {
		t.Fatalf("objects = %d", mock.objectCount())
	}
}
