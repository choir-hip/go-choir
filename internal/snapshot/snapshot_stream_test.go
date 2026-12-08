package snapshot

import (
	"bytes"
	"context"
	"database/sql"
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

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/dbx"
)

// Ways the streaming capture (pages of one read transaction straight into the
// chunker, sealer and uploader, with a running page digest; no scratch copy)
// could fail, written before the code:
//
//  S1. the capture still writes a second copy of the store beside the store
//      (a scratch directory, a temp file, any new file in the store's
//      directory while the pages are read), so a store over half its volume
//      cannot be captured;
//  S2. the record is not a page-digest record (version 2, a page digest, the
//      page geometry, no witness), or its digest is not the digest of the
//      file the restore installs;
//  S3. the pages are not all from one snapshot: with writes committed while the
//      stream runs (to pages already read and to pages not yet read), the
//      restored file differs from what the capture's own read transaction saw
//      (the test reads a copy in that same transaction) or its head row
//      disagrees with the recorded head;
//  S4. two captures of an unchanged store seal different chunks or upload any
//      chunk the host already holds;
//  S5. the write-ahead log, which the open read transaction keeps from being
//      checkpointed, grows without bound: past the bound the capture does not
//      abort, or the abort leaves the transaction open (checkpointing never
//      resumes), a root, an event or a recorded record;
//  S6. a growth rate that projects past the bound is noticed only at the end
//      of the stream instead of early (hours on the paper's store);
//  S7. a chunk upload that fails once or twice ends the capture (a retry must
//      be possible), or the retry reads pages again (a different transaction),
//      or sends other bytes than the first try;
//  S8. an upload that never finishes outlives the deadline, or a permanent
//      failure leaves a root, an event or an open transaction;
//  S9. a root is registered, or an event appended, before every chunk it names
//      is on the host;
//  S10. the old version 1 records stop restoring (kept in
//      snapshot_page_digest_test.go: TestPageDigestRecordRestoresAndVersionOneStillDoes
//      and TestRecordFormMatrix).

func init() { putBackoff = time.Millisecond }

// pagesOf reads every page of the transaction tx sees.
func pagesOf(ctx context.Context, tx *sql.Tx) ([]byte, error) {
	rows, err := tx.QueryContext(ctx, `SELECT data FROM sqlite_dbpage ORDER BY pgno`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []byte
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		out = append(out, data...)
	}
	return out, rows.Err()
}

// headRowVerify is the head tie the production restore makes: the head row of
// the installed file equals the record's head.
func headRowVerify(_ context.Context, record Record, path string) error {
	db, err := dbx.OpenSQLite(path, dbx.SQLiteOptions{ReadConns: 1})
	if err != nil {
		return err
	}
	defer db.Close()
	var seq uint64
	if err := db.Read.QueryRow(`SELECT seq FROM heads WHERE id = 1`).Scan(&seq); err != nil {
		return err
	}
	if seq != record.StoreHeadSequence {
		return fmt.Errorf("the file's head row is %d, the record names %d", seq, record.StoreHeadSequence)
	}
	return nil
}

func walSize(f *fixture) int64 {
	info, err := os.Stat(f.db.Path + "-wal")
	if err != nil {
		return 0
	}
	return info.Size()
}

// releasedCounter counts ReadReleased calls.
func releasedCounter(f *fixture) *atomic.Int32 {
	var n atomic.Int32
	f.cfg.ReadReleased = func(context.Context) { n.Add(1) }
	return &n
}

func nothingLeft(t *testing.T, f *fixture, released *atomic.Int32) {
	t.Helper()
	if len(f.tape.events) != 0 || len(f.chunks.roots) != 0 {
		t.Fatalf("a failed capture left %d events and %d registered roots", len(f.tape.events), len(f.chunks.roots))
	}
	if got := released.Load(); got != 1 {
		t.Fatalf("ReadReleased ran %d times, want once (the hook that resumes checkpointing)", got)
	}
	assertWALReleased(t, f)
}

// S1
func TestTheCaptureWritesNoSecondCopyOfTheStore(t *testing.T) {
	f := newFixture(t, ChunkSize*3)
	dir := filepath.Dir(f.db.Path)
	allowed := map[string]bool{filepath.Base(f.db.Path): true, filepath.Base(f.db.Path) + "-wal": true, filepath.Base(f.db.Path) + "-shm": true}
	var bad []string
	look := func() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Error(err)
			return
		}
		for _, e := range entries {
			if !allowed[e.Name()] {
				bad = append(bad, e.Name())
			}
		}
	}
	before := bytesInTree(t, dir)
	f.cfg.pageHook = func(pgno int64) {
		if pgno%512 == 0 {
			look()
		}
	}
	if _, err := TakeSnapshot(context.Background(), f.cfg); err != nil {
		t.Fatal(err)
	}
	look()
	if len(bad) > 0 {
		t.Fatalf("the capture left files beside the store: %v", bad)
	}
	// The store directory holds the database, its log and nothing else; the
	// bytes there did not grow by anything like the store's size.
	if grown := bytesInTree(t, dir) - before; grown > 1<<20 {
		t.Fatalf("the directory grew by %d bytes during the capture", grown)
	}
}

func bytesInTree(t *testing.T, dir string) int64 {
	t.Helper()
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// S2, S3: the restored file is the file the capture's own transaction saw, with
// writes committed during the stream.
func TestTheRestoredFileIsWhatTheReadTransactionSawWithWritesDuringTheStream(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, ChunkSize*3)
	headsFixture(t, f)
	var rowsBefore int
	if err := f.db.Write.QueryRow(`SELECT COUNT(*) FROM blobs`).Scan(&rowsBefore); err != nil {
		t.Fatal(err)
	}
	// TEST ONLY: a copy of every page, read inside the capture's own
	// transaction (Head is its first statement and runs on it).
	var seen []byte
	head := f.cfg.Head
	f.cfg.Head = func(ctx context.Context, tx *sql.Tx) (*computerevent.Head, error) {
		h, err := head(ctx, tx)
		if err != nil {
			return nil, err
		}
		seen, err = pagesOf(ctx, tx)
		return h, err
	}
	var writes atomic.Int32
	f.cfg.pageHook = func(pgno int64) {
		if pgno != 3 && pgno != 1100 && pgno != 2500 {
			return
		}
		for i := 0; i < 4; i++ {
			if err := commitRow(f.db, 300000+int(writes.Add(1))); err != nil {
				t.Errorf("write during the stream: %v", err)
			}
		}
		// A rewrite of a page already read and one not yet read.
		if _, err := f.db.Write.Exec(`UPDATE blobs SET body = randomblob(65536) WHERE id IN (1, ?)`, rowsBefore); err != nil {
			t.Errorf("rewrite during the stream: %v", err)
		}
	}
	ref, err := TakeSnapshot(ctx, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if writes.Load() == 0 || len(seen) == 0 {
		t.Fatal("test premise: no write ran during the stream, or no pages were read")
	}
	rec := ref.Record
	if rec.Version != VersionPageDigest || rec.PageDigest == "" || rec.WitnessRoot != "" || rec.SchemaHash != "" || rec.PageSize != 4096 || rec.PageCount*int64(rec.PageSize) != int64(len(seen)) {
		t.Fatalf("not a page-digest record of the transaction's file: %+v (the transaction saw %d bytes)", rec, len(seen))
	}
	d := NewPageDigest(rec.PageSize, rec.PageCount)
	_, _ = d.Write(seen)
	if d.Sum() != rec.PageDigest {
		t.Fatal("the recorded page digest is not the digest of the pages the transaction saw")
	}

	dest := filepath.Join(t.TempDir(), "state.db")
	cfg := f.restoreConfig(dest)
	cfg.Verify = headRowVerify
	if _, err := Restore(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, seen) {
		t.Fatal("the restored file is not byte-identical to the transaction's view")
	}
	var live int
	if err := f.db.Read.QueryRow(`SELECT COUNT(*) FROM blobs`).Scan(&live); err != nil {
		t.Fatal(err)
	}
	if live == rowsBefore {
		t.Fatal("test premise: the live store did not move on during the stream")
	}
	assertWALReleased(t, f)
}

// S4
func TestTwoCapturesOfAnUnchangedStoreUploadNothingTheSecondTime(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, ChunkSize*3)
	first, err := TakeSnapshot(ctx, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.chunks.resetPuts()
	second, err := TakeSnapshot(ctx, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if second.Stats.ChunksUploaded != 0 || len(f.chunks.puts) != 0 || second.Stats.BytesUploaded != 0 {
		t.Fatalf("the second capture of an unchanged store uploaded %d chunks (%d PUTs)", second.Stats.ChunksUploaded, len(f.chunks.puts))
	}
	if !equalStrings(first.Record.Manifest.Files[0].Chunks, second.Record.Manifest.Files[0].Chunks) || first.Record.PageDigest != second.Record.PageDigest {
		t.Fatal("two captures of an unchanged store sealed different chunks or digests")
	}
}

// S5
func TestTheCaptureAbortsWhenThePinnedWALGrowsPastItsBoundAndCheckpointingResumes(t *testing.T) {
	f := newFixture(t, ChunkSize*3)
	headsFixture(t, f)
	released := releasedCounter(f)
	f.cfg.WALBytes = func() int64 { return walSize(f) }
	f.cfg.WALGrowthLimit = 256 << 10
	f.cfg.pageHook = func(pgno int64) {
		if pgno == 100 { // the log grows by about 3 MiB while the transaction is open
			for i := 0; i < 48; i++ {
				if _, err := f.db.Write.Exec(`INSERT INTO blobs (id, body, note) VALUES (?, randomblob(65536), 'w')`, 500000+i); err != nil {
					t.Errorf("write: %v", err)
				}
			}
		}
	}
	_, err := TakeSnapshot(context.Background(), f.cfg)
	if !errors.Is(err, ErrWALBound) {
		t.Fatalf("err = %v, want ErrWALBound", err)
	}
	nothingLeft(t, f, released)
	// With the reader gone the log can be reset: normal checkpointing resumed.
	if got := walSize(f); got != 0 {
		t.Fatalf("the log is still %d bytes after the abort and a truncating checkpoint", got)
	}
}

// S5, S6
func TestAWALGrowthThatProjectsPastTheBoundEndsTheCaptureEarly(t *testing.T) {
	f := newFixture(t, ChunkSize*3)
	headsFixture(t, f)
	released := releasedCounter(f)
	var read atomic.Int64
	f.cfg.pageHook = func(pgno int64) { read.Store(pgno) }
	// The log grows 10 bytes a page: at the first chunk (1024 of about 3100
	// pages) it is 10 KiB, which is under the 25 KB limit, and on course for 31 KB.
	f.cfg.WALBytes = func() int64 { return 1000 + 10*read.Load() }
	f.cfg.WALGrowthLimit = 25_000
	_, err := TakeSnapshot(context.Background(), f.cfg)
	if !errors.Is(err, ErrWALBound) || !strings.Contains(err.Error(), "on course") {
		t.Fatalf("err = %v, want ErrWALBound by projection", err)
	}
	// Two over-projections in a row are needed: the first at the first chunk
	// (1024 pages), the second at the next (2048).
	if got := read.Load(); got > 2100 || got < 2000 {
		t.Fatalf("the capture read %d pages before it noticed; it should stop at the second chunk (2048)", got)
	}
	nothingLeft(t, f, released)

	// A bound the projection stays under does not abort.
	f2 := newFixture(t, ChunkSize*3)
	headsFixture(t, f2)
	var read2 atomic.Int64
	f2.cfg.pageHook = func(pgno int64) { read2.Store(pgno) }
	f2.cfg.WALBytes = func() int64 { return 1000 + 10*read2.Load() }
	f2.cfg.WALGrowthLimit = 40_000
	if _, err := TakeSnapshot(context.Background(), f2.cfg); err != nil {
		t.Fatalf("a growth inside the bound aborted the capture: %v", err)
	}
}

// flakyChunks fails the first `failures` PUTs and records what every attempt sent.
type flakyChunks struct {
	*memChunks
	mu       sync.Mutex
	failures int
	sent     map[string][][]byte
}

func (c *flakyChunks) PutChunk(ctx context.Context, d string, b []byte) error {
	c.mu.Lock()
	if c.sent == nil {
		c.sent = map[string][][]byte{}
	}
	c.sent[d] = append(c.sent[d], append([]byte(nil), b...))
	fail := c.failures > 0
	if fail {
		c.failures--
	}
	c.mu.Unlock()
	if fail {
		return errors.New("host refused")
	}
	return c.memChunks.PutChunk(ctx, d, b)
}

// S7
func TestAChunkThatFailsToUploadIsRetriedWithTheSameBytesAndNoPageIsReadTwice(t *testing.T) {
	f := newFixture(t, ChunkSize*3)
	flaky := &flakyChunks{memChunks: f.chunks, failures: 2}
	f.cfg.Chunks = flaky
	var reads atomic.Int64
	f.cfg.pageHook = func(int64) { reads.Add(1) }
	ref, err := TakeSnapshot(context.Background(), f.cfg)
	if err != nil {
		t.Fatalf("two refused PUTs must be retried: %v", err)
	}
	if reads.Load() != ref.Record.PageCount {
		t.Fatalf("%d page reads for %d pages: a retry read pages again", reads.Load(), ref.Record.PageCount)
	}
	retried := 0
	for d, sends := range flaky.sent {
		for _, s := range sends[1:] {
			retried++
			if !bytes.Equal(s, sends[0]) {
				t.Fatalf("a retry of chunk %s sent other bytes", d)
			}
		}
	}
	if retried != 2 {
		t.Fatalf("%d retries seen, want 2", retried)
	}
	for _, d := range ref.Record.Manifest.Files[0].Chunks {
		if _, err := f.chunks.GetChunk(context.Background(), d); err != nil {
			t.Fatalf("chunk %s is not on the host: %v", d, err)
		}
	}
}

// S8
func TestAChunkTheHostNeverTakesEndsTheCaptureWithNoRoot(t *testing.T) {
	f := newFixture(t, ChunkSize*3)
	released := releasedCounter(f)
	f.cfg.Chunks = &flakyChunks{memChunks: f.chunks, failures: 1 << 20}
	_, err := TakeSnapshot(context.Background(), f.cfg)
	if err == nil || !strings.Contains(err.Error(), "host refused") {
		t.Fatalf("err = %v, want the host's refusal", err)
	}
	nothingLeft(t, f, released)
}

// hangChunks never answers a PUT until its context ends.
type hangChunks struct{ *memChunks }

func (hangChunks) PutChunk(ctx context.Context, _ string, _ []byte) error {
	<-ctx.Done()
	return ctx.Err()
}

// S8
func TestAnUploadThatNeverFinishesEndsAtTheDeadlineWithNoRoot(t *testing.T) {
	f := newFixture(t, ChunkSize*6)
	released := releasedCounter(f)
	f.cfg.Chunks = hangChunks{f.chunks}
	f.cfg.MaxDuration = 300 * time.Millisecond
	started := time.Now()
	_, err := TakeSnapshot(context.Background(), f.cfg)
	if !errors.Is(err, ErrTimeBudget) {
		t.Fatalf("err = %v, want ErrTimeBudget", err)
	}
	if time.Since(started) > 30*time.Second {
		t.Fatalf("the capture ran %s past a 300ms budget", time.Since(started))
	}
	nothingLeft(t, f, released)
}

// rootChecker fails the registration if a chunk the root names is not stored.
type rootChecker struct {
	*memChunks
	t *testing.T
}

func (r rootChecker) RegisterSnapshotRoot(ctx context.Context, root string, head uint64, chunks []string) error {
	for _, d := range chunks {
		if _, err := r.memChunks.GetChunk(ctx, d); err != nil {
			r.t.Errorf("root registered before chunk %s was on the host", d)
		}
	}
	return r.memChunks.RegisterSnapshotRoot(ctx, root, head, chunks)
}

// S9
func TestTheRootIsRegisteredOnlyWhenEveryChunkItNamesIsOnTheHost(t *testing.T) {
	f := newFixture(t, ChunkSize*4)
	f.cfg.Chunks = rootChecker{memChunks: f.chunks, t: t}
	if _, err := TakeSnapshot(context.Background(), f.cfg); err != nil {
		t.Fatal(err)
	}
	if len(f.chunks.roots) != 1 {
		t.Fatalf("%d roots registered", len(f.chunks.roots))
	}
}

// peakHeapBound is the most heap a capture may hold over its start while the
// uploader is stalled, whatever the store's size: 9 page buffers of 4 MiB, the
// sealed bytes behind the byte gate (128 MiB), the sealed chunks workers hold
// while waiting on it (4 x 4 MiB) and one batch (64 MiB and one chunk), about
// 260 MiB; the bound leaves room for the runtime's own garbage.
const peakHeapBound = 400 << 20

// S11: a stalled uploader blocks the reader and memory stays bounded.
func TestAStalledUploaderBlocksTheReaderAndHeapStaysUnderItsBound(t *testing.T) {
	f := newFixture(t, 400<<20)
	f.cfg.Chunks = hangChunks{f.chunks}
	f.cfg.MaxDuration = 3 * time.Second
	var pagesRead atomic.Int64
	f.cfg.pageHook = func(pgno int64) { pagesRead.Store(pgno) }
	var total int64
	if err := f.db.Read.QueryRow(`PRAGMA page_count`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	base := ms.HeapAlloc
	var peak atomic.Uint64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				if m.HeapAlloc > peak.Load() {
					peak.Store(m.HeapAlloc)
				}
			}
		}
	}()
	_, err := TakeSnapshot(context.Background(), f.cfg)
	close(stop)
	<-done
	if !errors.Is(err, ErrTimeBudget) {
		t.Fatalf("err = %v, want ErrTimeBudget", err)
	}
	if got := pagesRead.Load(); got >= total {
		t.Fatalf("the reader read all %d pages with every PUT stalled: it did not block", total)
	}
	grown := int64(peak.Load()) - int64(base)
	t.Logf("reader stopped at page %d of %d; peak heap %d MiB over its start (bound %d MiB)", pagesRead.Load(), total, grown>>20, peakHeapBound>>20)
	if grown > peakHeapBound {
		t.Fatalf("heap grew %d MiB over its start with a stalled uploader, bound %d MiB", grown>>20, peakHeapBound>>20)
	}
}

// S12: one cold first chunk must not refuse a capture that would fit.
func TestASingleOverProjectionDoesNotRefuseTheCapture(t *testing.T) {
	f := newFixture(t, ChunkSize*3)
	headsFixture(t, f)
	var read, calls atomic.Int64
	f.cfg.pageHook = func(pgno int64) { read.Store(pgno) }
	// The first guard check sees a spike (as if the first chunk were cold), the
	// later ones the steady rate, which fits.
	f.cfg.WALBytes = func() int64 {
		if calls.Add(1) <= 2 { // the baseline and the first check
			return 1000 + 40*read.Load()*boolToInt(calls.Load() == 2)
		}
		return 1000 + 5*read.Load()
	}
	f.cfg.WALGrowthLimit = 50_000
	if _, err := TakeSnapshot(context.Background(), f.cfg); err != nil {
		t.Fatalf("a single over-projection refused the capture: %v", err)
	}
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// S13: the WAL bound holds while the uploader is stalled and the stream makes
// no progress: the watchdog, not the stream's guard, ends the capture.
func TestTheWatchdogEndsACaptureWhoseUploadIsStalledWhileTheLogGrows(t *testing.T) {
	f := newFixture(t, 400<<20)
	headsFixture(t, f)
	released := releasedCounter(f)
	f.cfg.Chunks = hangChunks{f.chunks}
	f.cfg.MaxDuration = time.Minute
	f.cfg.WALBytes = func() int64 { return walSize(f) }
	f.cfg.WALGrowthLimit = 1 << 20
	f.cfg.WALWatchEvery = 100 * time.Millisecond
	var pagesRead atomic.Int64
	var lastMove atomic.Int64
	f.cfg.pageHook = func(pgno int64) { pagesRead.Store(pgno); lastMove.Store(time.Now().UnixNano()) }
	stop := make(chan struct{})
	writerDone := make(chan struct{})
	go func() { // starts only once the reader has been still for a while
		defer close(writerDone)
		for time.Since(time.Unix(0, lastMove.Load())) < 500*time.Millisecond || lastMove.Load() == 0 {
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
		stalledAt := pagesRead.Load()
		_ = stalledAt
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := f.db.Write.Exec(`INSERT INTO blobs (id, body, note) VALUES (?, randomblob(65536), 'w')`, 900000+i); err != nil {
				return
			}
		}
	}()
	started := time.Now()
	_, err := TakeSnapshot(context.Background(), f.cfg)
	close(stop)
	<-writerDone
	if !errors.Is(err, ErrWALBound) || !strings.Contains(err.Error(), "watchdog") {
		t.Fatalf("err = %v, want ErrWALBound from the watchdog", err)
	}
	if took := time.Since(started); took > 40*time.Second {
		t.Fatalf("the capture ended after %s; the watchdog period is 100ms", took)
	}
	nothingLeft(t, f, released)
}

// S14: a chunk no worker confirmed is not a confirmed capture, whatever the
// digests say.
func TestConfirmedRejectsACancelledRunAndAnUnaccountedChunk(t *testing.T) {
	mk := func() *fileStream {
		return &fileStream{chunkCount: 2, cut: 2, up: &chunkUploader{digests: []string{"a", "b"}}}
	}
	cause := func(err error) error { return err }
	fs := mk()
	fs.up.uploaded.Store(1)
	if err := fs.confirmed(context.Background(), cause); err == nil || !strings.Contains(err.Error(), "1 of 2 chunks") {
		t.Fatalf("one of two chunks accounted for was confirmed: %v", err)
	}
	fs = mk()
	fs.up.uploaded.Store(1)
	fs.up.held.Store(1)
	if err := fs.confirmed(context.Background(), cause); err != nil {
		t.Fatalf("every chunk accounted for was refused: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := fs.confirmed(ctx, cause); err == nil {
		t.Fatal("a cancelled run was confirmed")
	}
}

// S15: state that lives only in the WAL is streamed. wal_autocheckpoint=0 on
// the one write connection keeps the pages out of the main file.
func TestPagesThatLiveOnlyInTheWALAreStreamedAndRestoreByteIdentical(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 1<<10)
	headsFixture(t, f)
	if _, err := f.db.Write.Exec(`PRAGMA wal_autocheckpoint=0`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Write.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		if _, err := f.db.Write.Exec(`INSERT INTO blobs (id, body, note) VALUES (?, randomblob(60000), 'wal only')`, 70000+i); err != nil {
			t.Fatal(err)
		}
	}
	var pageSize, pageCount int64
	_ = f.db.Read.QueryRow(`PRAGMA page_size`).Scan(&pageSize)
	_ = f.db.Read.QueryRow(`PRAGMA page_count`).Scan(&pageCount)
	main, err := os.Stat(f.db.Path)
	if err != nil {
		t.Fatal(err)
	}
	if main.Size() >= pageSize*pageCount || walSize(f) == 0 {
		t.Fatalf("test premise: the pages must live in the WAL: main file %d bytes, %d pages of %d, WAL %d", main.Size(), pageCount, pageSize, walSize(f))
	}
	var seen []byte
	head := f.cfg.Head
	f.cfg.Head = func(ctx context.Context, tx *sql.Tx) (*computerevent.Head, error) {
		h, err := head(ctx, tx)
		if err != nil {
			return nil, err
		}
		seen, err = pagesOf(ctx, tx)
		return h, err
	}
	if _, err := TakeSnapshot(ctx, f.cfg); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "state.db")
	cfg := f.restoreConfig(dest)
	cfg.Verify = headRowVerify
	if _, err := Restore(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(got)) != pageSize*pageCount || !bytes.Equal(got, seen) {
		t.Fatalf("the restored file (%d bytes) is not the %d pages the transaction saw, WAL pages included", len(got), pageCount)
	}
}

// S16: an incrementally vacuumed store (free pages, auto_vacuum=2) captures and
// restores byte-identical.
func TestAnIncrementallyVacuumedStoreCapturesAndRestores(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "vac.db")
	seed, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	seed.SetMaxOpenConns(1)
	for _, q := range []string{`PRAGMA auto_vacuum=2`, `CREATE TABLE blobs (id INTEGER PRIMARY KEY, body BLOB NOT NULL, note TEXT)`} {
		if _, err := seed.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 60; i++ {
		if _, err := seed.Exec(`INSERT INTO blobs (id, body, note) VALUES (?, randomblob(100000), 'x')`, i); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := seed.Exec(`DELETE FROM blobs WHERE id % 2 = 0`); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Exec(`PRAGMA incremental_vacuum(10)`); err != nil {
		t.Fatal(err)
	}
	var free int
	if err := seed.QueryRow(`PRAGMA freelist_count`).Scan(&free); err != nil || free == 0 {
		t.Fatalf("test premise: freelist_count %d, %v", free, err)
	}
	_ = seed.Close()
	db, err := dbx.OpenSQLite(path, dbx.SQLiteOptions{ReadConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := newFixture(t, 1<<10)
	f.db, f.cfg.DB = db, db.Read
	var seen []byte
	f.cfg.Head = func(ctx context.Context, tx *sql.Tx) (*computerevent.Head, error) {
		var err error
		seen, err = pagesOf(ctx, tx)
		return &computerevent.Head{ComputerID: testComputer, Sequence: 1, CanonicalEventHead: strings.Repeat("a", 64)}, err
	}
	if _, err := TakeSnapshot(ctx, f.cfg); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "state.db")
	if _, err := Restore(ctx, f.restoreConfig(dest)); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, seen) {
		t.Fatal("the restored vacuumed store is not the transaction's view")
	}
}

// S17: an empty store (no head) records head 0 and an empty head, and restores.
func TestAnEmptyStoreRecordsNoHeadAndRestores(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 1<<10)
	f.cfg.Head = func(context.Context, *sql.Tx) (*computerevent.Head, error) { return nil, nil }
	ref, err := TakeSnapshot(ctx, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if ref.Record.StoreHeadSequence != 0 || ref.Record.StoreHead != "" {
		t.Fatalf("a nil head recorded %d %q", ref.Record.StoreHeadSequence, ref.Record.StoreHead)
	}
	if _, err := Restore(ctx, f.restoreConfig(filepath.Join(t.TempDir(), "state.db"))); err != nil {
		t.Fatal(err)
	}
}
