package snapshot

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	// pages) it is 10 KiB, which is under the 20 KB limit, and on course for 31 KB.
	f.cfg.WALBytes = func() int64 { return 1000 + 10*read.Load() }
	f.cfg.WALGrowthLimit = 20_000
	_, err := TakeSnapshot(context.Background(), f.cfg)
	if !errors.Is(err, ErrWALBound) || !strings.Contains(err.Error(), "on course") {
		t.Fatalf("err = %v, want ErrWALBound by projection", err)
	}
	if got := read.Load(); got > 1100 {
		t.Fatalf("the capture read %d pages before it noticed; it should stop at the first chunk (1024)", got)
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
