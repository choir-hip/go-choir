package snapshot

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/filecas"
)

// Ways a snapshot could still probe the host once per chunk, or break when it
// asks once for many, written before the code (the relay's replay memory,
// 2026-12-07: an 85 GB store is about 20,000 chunks, so 20,000 probes):
//
//  1. a store that can answer for a list is still probed once per chunk;
//  2. a chunk the host did not list as held is not uploaded (the root would be
//     refused), or one it listed is uploaded again;
//  3. a host without the batch route (ErrHeldChunksUnsupported) fails the
//     snapshot instead of falling back to one probe per chunk, or asks the
//     batch question again for each chunk (a loop) instead of once;
//  4. a refusal of the question (any other error) uploads every chunk anyway,
//     the load this removes, instead of failing the snapshot;
//  5. an uploader's batch stage loses a chunk at the end of the stream (the
//     last, partial batch is not asked or not uploaded), or deadlocks;
//  6. the restore's pruned-root probe still asks per chunk.
type batchChunks struct {
	*memChunks
	bmu    sync.Mutex
	asks   int
	asked  int
	refuse error
}

func (b *batchChunks) HoldsChunks(_ context.Context, digests []string) (map[string]bool, error) {
	b.bmu.Lock()
	b.asks++
	b.asked += len(digests)
	refuse := b.refuse
	b.bmu.Unlock()
	if refuse != nil {
		return nil, refuse
	}
	b.memChunks.mu.Lock()
	defer b.memChunks.mu.Unlock()
	out := map[string]bool{}
	for _, d := range digests {
		if _, ok := b.memChunks.chunks[d]; ok {
			out[d] = true
		}
	}
	return out, nil
}

// deadlineCtx bounds a test's snapshot or restore, so a regression of the
// asking rule fails the test at the deadline instead of hanging the package.
func deadlineCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// within runs fn and fails the test, not the package, if it has not returned
// by the deadline.
func within(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not finish within %s", what, d)
	}
}

// withMaxWait sets the shipper's wait for the test. A very long wait takes
// wall time out of every count: a batch is then asked about only when it is
// full, the stream has ended, or the byte gate is at its bound.
func withMaxWait(t *testing.T, d time.Duration) {
	old := shipMaxWait
	shipMaxWait = d
	t.Cleanup(func() { shipMaxWait = old })
}

func batchFixture(t *testing.T, chunks int) (*fixture, *batchChunks) {
	f := newFixture(t, ChunkSize*chunks)
	b := &batchChunks{memChunks: f.chunks}
	f.cfg.Chunks = b
	return f, b
}

func TestSnapshotAsksOnceForManyChunksAndUploadsOnlyWhatTheHostLacks(t *testing.T) {
	withMaxWait(t, time.Hour)
	ctx := deadlineCtx(t)
	f, b := batchFixture(t, 6)
	first, err := TakeSnapshot(ctx, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	total := first.Stats.Chunks
	if total < 6 || b.memChunks.probes != 0 {
		t.Fatalf("%d chunks, %d per-chunk probes, want 6+ and none", total, b.memChunks.probes)
	}
	// 6+ chunks of 4 MiB are under one batch (64 MiB): the stream ending is the
	// only reason to ask, so exactly one question, whatever the machine's speed.
	if b.asks != 1 {
		t.Fatalf("%d questions for %d chunks, want exactly 1", b.asks, total)
	}
	if first.Stats.ChunksUploaded+first.Stats.ChunksRepeated != total {
		t.Fatalf("first snapshot stats %+v", first.Stats)
	}
	// Again: everything held, nothing uploaded, a handful of questions.
	f.chunks.resetPuts()
	b.asks, b.asked = 0, 0
	same, err := TakeSnapshot(ctx, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.chunks.puts) != 0 || same.Stats.ChunksUploaded != 0 || same.Stats.ChunksHeld+same.Stats.ChunksRepeated != total {
		t.Fatalf("an unchanged store uploaded %d chunks: %+v", len(f.chunks.puts), same.Stats)
	}
	if b.asks != 1 || b.memChunks.probes != 0 {
		t.Fatalf("an unchanged snapshot asked %d questions and probed %d times, want 1 and 0", b.asks, b.memChunks.probes)
	}
	// The host loses one chunk: exactly it is uploaded.
	f.chunks.mu.Lock()
	for d := range f.chunks.chunks {
		delete(f.chunks.chunks, d)
		break
	}
	f.chunks.mu.Unlock()
	f.chunks.resetPuts()
	third, err := TakeSnapshot(ctx, f.cfg)
	if err != nil || len(f.chunks.puts) != 1 || third.Stats.ChunksUploaded != 1 {
		t.Fatalf("after losing a chunk: %d puts, %+v, %v", len(f.chunks.puts), third.Stats, err)
	}
	// Restore's pruned-root probe asks for the list as well.
	b.asks = 0
	f.chunks.resetPuts()
	rc := f.restoreConfig(filepath.Join(t.TempDir(), "state.db"))
	rc.Chunks = b
	if _, err := Restore(ctx, rc); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if b.asks == 0 || f.chunks.probes != 0 {
		t.Fatalf("restore asked %d questions and probed %d times, want batch only", b.asks, f.chunks.probes)
	}
}

// An older host (no held-chunks route): the one fallback lives in HTTPChunks.
// It probes one chunk per HEAD, stops at the first failure, and a snapshot
// that cannot get an answer fails and uploads nothing.
func TestAnOlderHostIsHandledInsideHTTPChunksAndStopsAtTheFirstFailedProbe(t *testing.T) {
	var mu sync.Mutex
	posts, heads, puts := 0, 0, 0
	headStatus := http.StatusNotFound
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPost:
			posts++
			w.WriteHeader(http.StatusNotFound) // no such route
		case r.Method == http.MethodHead:
			heads++
			w.WriteHeader(headStatus)
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/snapshot-root"):
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut:
			puts++
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	f := newFixture(t, ChunkSize*4)
	f.cfg.Chunks = HTTPChunks{BaseURL: server.URL, ComputerID: testComputer}
	first, err := TakeSnapshot(deadlineCtx(t), f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if posts == 0 || heads != first.Stats.Chunks-first.Stats.ChunksRepeated || puts != heads {
		t.Fatalf("%d POSTs, %d HEADs, %d PUTs for %+v: want the fallback to probe each distinct chunk once", posts, heads, puts, first.Stats)
	}
	heads, puts, headStatus = 0, 0, http.StatusServiceUnavailable
	mu.Unlock()
	f2 := newFixture(t, ChunkSize*4)
	f2.cfg.Chunks = HTTPChunks{BaseURL: server.URL, ComputerID: testComputer}
	if _, err := TakeSnapshot(deadlineCtx(t), f2.cfg); err == nil {
		t.Fatal("a probe the host refused reported success")
	}
	mu.Lock()
	defer mu.Unlock()
	if heads > uploadWorkers+1 || puts != 0 {
		t.Fatalf("%d HEADs and %d PUTs after the first refused probe, want a stop at once and no upload", heads, puts)
	}
}

type groupStore struct {
	groups []func([]string) (map[string]bool, error)
	calls  int
}

func (g *groupStore) PutChunk(context.Context, string, []byte) error   { return nil }
func (g *groupStore) GetChunk(context.Context, string) ([]byte, error) { return nil, nil }
func (g *groupStore) HoldsChunks(_ context.Context, d []string) (map[string]bool, error) {
	f := g.groups[g.calls]
	g.calls++
	return f(d)
}

func allOf(d []string) map[string]bool {
	m := map[string]bool{}
	for _, x := range d {
		m[x] = true
	}
	return m
}

func TestTheRestoreProbeKeepsEarlierBatchesAnswersWhenALaterBatchFails(t *testing.T) {
	var digests []string
	for i := 0; i < 2*filecas.HeldChunksBatch+10; i++ {
		digests = append(digests, fmt.Sprintf("%064x", i))
	}
	boom := errors.New("status 503")
	// a miss in batch 1, an error in batch 2: the miss prunes
	miss := &groupStore{groups: []func([]string) (map[string]bool, error){
		func(d []string) (map[string]bool, error) { m := allOf(d); delete(m, d[3]); return m, nil },
		func([]string) (map[string]bool, error) { return nil, boom },
	}}
	if err := probeChunksBatch(context.Background(), miss, digests, nil); !errors.Is(err, errChunkPruned) {
		t.Fatalf("a miss in batch 1 then an error: %v, want the root pruned", err)
	}
	// all held, an error, all held: unknown, the download decides
	unknown := &groupStore{groups: []func([]string) (map[string]bool, error){
		func(d []string) (map[string]bool, error) { return allOf(d), nil },
		func([]string) (map[string]bool, error) { return nil, boom },
		func(d []string) (map[string]bool, error) { return allOf(d), nil },
	}}
	if err := probeChunksBatch(context.Background(), unknown, digests, nil); err != nil || unknown.calls != 3 {
		t.Fatalf("an unanswered batch: %v after %d calls, want nil after 3", err, unknown.calls)
	}
	// a cancelled context is an error, not unknown
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelled := &groupStore{groups: []func([]string) (map[string]bool, error){
		func([]string) (map[string]bool, error) { return nil, ctx.Err() },
	}}
	if err := probeChunksBatch(ctx, cancelled, digests, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled context: %v, want the cancellation", err)
	}
}

func TestSnapshotFailsWithoutUploadingEverythingWhenTheHostRefusesTheQuestion(t *testing.T) {
	f, b := batchFixture(t, 3)
	b.refuse = errors.New("held chunks: status 503")
	if _, err := TakeSnapshot(deadlineCtx(t), f.cfg); err == nil {
		t.Fatal("a refused question reported success")
	}
	if len(f.chunks.puts) != 0 {
		t.Fatalf("%d chunks uploaded after the host refused the question", len(f.chunks.puts))
	}
}

// Added after review (2026-12-07):
//
//  7. the queue between the sealing workers and the shipper holds sealed bytes
//     without a byte bound (1024 chunks of 4 MiB is 4 GiB): the held bytes must
//     never pass the gate's limit and the feeder must block at it;
//  8. on the per-chunk fallback a refused upload is followed by a burst of
//     further uploads instead of stopping at the first;
//  9. a restore whose batch question is refused (503) falls through to
//     per-chunk probes instead of failing the step.
type blockingChunks struct {
	*memChunks
	release chan struct{}
	asks    atomic.Int32
}

func (b *blockingChunks) HoldsChunks(ctx context.Context, digests []string) (map[string]bool, error) {
	b.asks.Add(1)
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	return map[string]bool{}, nil
}

func TestTheShipQueueIsBoundedInBytesAndTheFeederBlocksAtTheBound(t *testing.T) {
	// With no wall-time flush at all, the gate being at its bound is what asks.
	withMaxWait(t, time.Hour)
	store := &blockingChunks{memChunks: newMemChunks(), release: make(chan struct{})}
	cfg := Config{ComputerID: testComputer, Chunks: store}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	const dataBytes = 64 << 10
	u := newChunkUploader(cfg, make([]byte, 32), dataBytes, 40, cancel)
	u.gate = newByteGate(3 * dataBytes) // about three sealed chunks
	u.start(ctx)
	go func() { // the reader's side of the free list
		for range u.free {
		}
	}()
	var fed atomic.Int32
	go func() {
		for i := 0; i < 40; i++ {
			data := make([]byte, dataBytes)
			_, _ = rand.Read(data)
			u.jobs <- chunkJob{index: i, data: data}
			fed.Add(1)
		}
		close(u.jobs)
	}()
	// The shipper must ask by itself, with no wall-time flush: poll for it.
	deadline := time.Now().Add(20 * time.Second)
	for store.asks.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the byte gate stalled and the shipper never asked about the batch holding it")
		}
		time.Sleep(5 * time.Millisecond)
	}
	u.gate.mu.Lock()
	held, peak, limit := u.gate.used, u.gate.peak, u.gate.limit
	u.gate.mu.Unlock()
	if held > limit || peak > limit {
		t.Fatalf("held %d peak %d bytes, limit %d", held, peak, limit)
	}
	if f := fed.Load(); f >= 40 {
		t.Fatalf("the feeder pushed all %d chunks past a blocked shipper; it must block at the byte bound", f)
	}
	close(store.release) // the host answers: everything drains
	within(t, 30*time.Second, "the workers and the shipper draining", func() {
		u.wg.Wait()
		u.shipOnce.Do(func() { close(u.ship) })
		u.shipWG.Wait()
	})
	if got := int(u.uploaded.Load()); got != 40 {
		t.Fatalf("%d uploaded, want 40", got)
	}
	if u.gate.peak > u.gate.limit {
		t.Fatalf("peak %d over limit %d", u.gate.peak, u.gate.limit)
	}
}

func TestRestoreTreatsAnUnansweredBatchQuestionAsUnknownAndTheDownloadDecides(t *testing.T) {
	ctx := deadlineCtx(t)
	f, b := batchFixture(t, 3)
	if _, err := TakeSnapshot(ctx, f.cfg); err != nil {
		t.Fatal(err)
	}
	b.refuse = errors.New("held chunks: status 503")
	f.chunks.resetPuts()
	rc := f.restoreConfig(filepath.Join(t.TempDir(), "state.db"))
	rc.Chunks = b
	if _, err := Restore(ctx, rc); err != nil {
		t.Fatalf("a transient failure of the probe failed the restore (it would fall to an older snapshot): %v", err)
	}
	if f.chunks.probes != 0 {
		t.Fatalf("%d per-chunk probes after a refused batch question, want none", f.chunks.probes)
	}
}

// The way production builds it (agentcore/snapshot_producer.go:820 and
// restore_snapshot.go:69): a snapshot.HTTPChunks value as Config.Chunks. A
// faithful fake of the host's routes counts what one pass sends.
func TestTheRealHTTPStoreAsksWithOnePostPerBatchAndNeverWithAHead(t *testing.T) {
	withMaxWait(t, time.Hour)
	var mu sync.Mutex
	store := map[string][]byte{}
	posts, heads, puts := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		const chunkPrefix = "/internal/computers/files/chunks/"
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/internal/computers/files/held-chunks":
			posts++
			var in struct {
				Digests []string `json:"digests"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			held := []string{}
			for _, d := range in.Digests {
				if _, ok := store[d]; ok {
					held = append(held, d)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string][]string{"held": held})
		case r.Method == http.MethodHead && strings.HasPrefix(r.URL.Path, chunkPrefix):
			heads++
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, chunkPrefix):
			puts++
			data, _ := io.ReadAll(r.Body)
			store[strings.TrimPrefix(r.URL.Path, chunkPrefix)] = data
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, chunkPrefix):
			data, ok := store[strings.TrimPrefix(r.URL.Path, chunkPrefix)]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(data)
		case r.Method == http.MethodPut && r.URL.Path == "/internal/computers/files/snapshot-root":
			w.WriteHeader(http.StatusCreated)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	f := newFixture(t, ChunkSize*6)
	real := HTTPChunks{BaseURL: server.URL, ComputerID: testComputer, Capability: func(context.Context) (string, error) { return "tok", nil }}
	f.cfg.Chunks = real
	first, err := TakeSnapshot(deadlineCtx(t), f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if posts == 0 || posts >= first.Stats.Chunks || heads != 0 || puts == 0 {
		t.Fatalf("a snapshot of %d chunks: %d POSTs, %d HEADs, %d PUTs; want batched POSTs, no HEAD", first.Stats.Chunks, posts, heads, puts)
	}
	posts, puts = 0, 0
	mu.Unlock()
	if _, err := TakeSnapshot(deadlineCtx(t), f.cfg); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if posts == 0 || heads != 0 || puts != 0 {
		t.Fatalf("a repeat snapshot: %d POSTs, %d HEADs, %d PUTs; want POSTs only", posts, heads, puts)
	}
	posts = 0
	mu.Unlock()
	rc := f.restoreConfig(filepath.Join(t.TempDir(), "state.db"))
	rc.Chunks = real
	if _, err := Restore(deadlineCtx(t), rc); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 || heads != 0 {
		t.Fatalf("a restore probe: %d POSTs, %d HEADs; want 1 and 0", posts, heads)
	}
}

// The wall-time rule: a lone chunk that never sees its batch fill, with the
// stream still open, is asked about once its wait is over.
func TestAChunkThatWaitedTheMaxWaitIsAskedAboutWithTheStreamStillOpen(t *testing.T) {
	withMaxWait(t, 20*time.Millisecond)
	asked := make(chan struct{}, 1)
	store := &signalChunks{memChunks: newMemChunks(), asked: asked}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	u := newChunkUploader(Config{ComputerID: testComputer, Chunks: store}, make([]byte, 32), 4096, 1, cancel)
	u.start(ctx)
	go func() {
		for range u.free {
		}
	}()
	data := make([]byte, 4096)
	_, _ = rand.Read(data)
	u.jobs <- chunkJob{index: 0, data: data}
	select {
	case <-asked:
	case <-time.After(30 * time.Second):
		t.Fatal("a waiting chunk was never asked about with the stream open")
	}
	within(t, 30*time.Second, "finish", u.finish)
	if u.uploaded.Load() != 1 {
		t.Fatalf("%d uploaded, want 1", u.uploaded.Load())
	}
}

type signalChunks struct {
	*memChunks
	asked chan struct{}
}

func (s *signalChunks) HoldsChunks(ctx context.Context, d []string) (map[string]bool, error) {
	select {
	case s.asked <- struct{}{}:
	default:
	}
	return s.memChunks.HoldsChunks(ctx, d)
}

func (b *batchChunks) RestorableChunks(ctx context.Context, digests []string) (map[string]bool, error) {
	return b.HoldsChunks(ctx, digests)
}

func (g *groupStore) RestorableChunks(ctx context.Context, digests []string) (map[string]bool, error) {
	return g.HoldsChunks(ctx, digests)
}

func (b *blockingChunks) RestorableChunks(ctx context.Context, digests []string) (map[string]bool, error) {
	return b.HoldsChunks(ctx, digests)
}

func (s *signalChunks) RestorableChunks(ctx context.Context, digests []string) (map[string]bool, error) {
	return s.HoldsChunks(ctx, digests)
}
