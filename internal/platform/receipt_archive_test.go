package platform

// Failure list for the append-receipt archive (receipt_archive.go), written
// before the code. Each test names its item.
//
//	R1  genesis (sequence 1) is never archived or deleted;
//	R2  a row of another kind (snapshot_recorded, message_recorded) is never
//	    archived or deleted, even inside an archived range;
//	R3  a row at or above the oldest snapshot root is never archived;
//	R4  a computer with no snapshot root is skipped whole;
//	R5  a young row (inside the hot window) is never archived;
//	R6  an upload or HEAD failure leaves the table untouched, and so does a
//	    HEAD that disagrees with the upload;
//	R7  a delete that removes other than the rows the object holds rolls the
//	    transaction back, archive row included;
//	R8  a dry run, MaxChunks and the time budget do what they say;
//	R9  the tape sweep passes after an archive and still refuses an
//	    unarchived gap, an archive row that covers fewer rows than are gone, and
//	    a count that does not match;
//	R10 the sweep never lists a file an archived event names as an orphan: a
//	    walk that skipped archived rows refuses the orphan sweep, and a resumed
//	    walk keeps the references it stored;
//	R11 bundle.Export from the snapshot root succeeds and carries the same tape
//	    after the archive;
//	R12 rehydrate restores every archived row byte for byte (compact bodies
//	    too), removes the archive row, and refuses an object that does not
//	    match its row;
//	R13 the purge of a computer drops its archive rows;
//	R14 a snapshot root no snapshot_recorded row names (a Take that crashed
//	    between the two steps) is not a restore base: it sets no cutoff, and a
//	    computer with only such roots archives nothing;
//	R15 the archive stops before the first young row, whatever the order of
//	    the created_at values (a clock stepped back), so the ranges of one
//	    computer are strictly disjoint and rise, and a later run starts above
//	    the highest archived sequence;
//	R16 rehydrate checks every archived row (sequence, key, digest) against the
//	    table, not a count: a kept batch row inside the range does not fail it,
//	    and a key taken by another row, or a row of the same key with another
//	    digest, rolls it back;
//	R17 a living computer whose archived receipts a sweep walked past (no
//	    stored references for them) refuses the destroyed sweep too, because
//	    the payload a destroyed computer shares with it may be named only by
//	    an archived receipt;
//	R18 a destroyed computer with archived receipts is not purged (its
//	    archive rows would go, its files stay unnamed), and the apply pass's
//	    delta fails closed on a skipped receipt.

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/bundle"
	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

// fakeColdStore is an in-memory tapestore.ColdSegmentStore.
type fakeColdStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	puts    int
	// failures and tampering
	putErr    error
	headErr   error
	headSize  int64  // when non-zero, HEAD reports this size
	headSHA   string // when set, HEAD reports this digest
	afterPut  func(key string)
	fetchErr  error
	tamperGet bool
}

func newFakeColdStore() *fakeColdStore { return &fakeColdStore{objects: map[string][]byte{}} }

func (f *fakeColdStore) Prefix() string { return "choir-cold" }

func (f *fakeColdStore) PutFile(_ context.Context, key, localPath, sha256Hex string, size int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.putErr != nil {
		return f.putErr
	}
	raw, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != sha256Hex || int64(len(raw)) != size {
		return errors.New("fake store: upload does not match its digest")
	}
	f.objects[key] = raw
	f.puts++
	if f.afterPut != nil {
		f.afterPut(key)
	}
	return nil
}

func (f *fakeColdStore) HeadObject(_ context.Context, key string) (tapestore.ColdObjectMeta, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.headErr != nil {
		return tapestore.ColdObjectMeta{}, f.headErr
	}
	raw, ok := f.objects[key]
	if !ok {
		return tapestore.ColdObjectMeta{}, nil
	}
	sum := sha256.Sum256(raw)
	meta := tapestore.ColdObjectMeta{Exists: true, Size: int64(len(raw)), SHA256: hex.EncodeToString(sum[:])}
	if f.headSize != 0 {
		meta.Size = f.headSize
	}
	if f.headSHA != "" {
		meta.SHA256 = f.headSHA
	}
	return meta, nil
}

func (f *fakeColdStore) Fetch(_ context.Context, key, dstPath, expectedSHA256 string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fetchErr != nil {
		return 0, f.fetchErr
	}
	raw, ok := f.objects[key]
	if !ok {
		return 0, errors.New("fake store: not found")
	}
	if f.tamperGet {
		raw = append(append([]byte(nil), raw...), 0)
	}
	sum := sha256.Sum256(raw)
	if expectedSHA256 != "" && hex.EncodeToString(sum[:]) != expectedSHA256 {
		return 0, errors.New("fake store: SHA-256 mismatch")
	}
	if err := os.WriteFile(dstPath, raw, 0o600); err != nil {
		return 0, err
	}
	return int64(len(raw)), nil
}

const archiveTestComputer = "live-1"

// archiveFixture is a tapeFixture computer of 20 rows:
//
//	1 genesis_imported
//	2,3,4,6,7,8,10,11,12   projection_batch_recorded, aged     (archivable)
//	5                      message_recorded
//	9                      snapshot_recorded
//	13,14                  projection_batch_recorded, young
//	15..20                 projection_batch_recorded, aged, at or above the oldest root (15)
type archiveFixture struct {
	*tapeFixture
	main *tapeChain
	cold *fakeColdStore
}

func newArchiveFixture(t *testing.T) *archiveFixture {
	t.Helper()
	f := newTapeFixture(t)
	f.live(archiveTestComputer)
	c := f.chain(archiveTestComputer, 20, tapeAged)
	af := &archiveFixture{tapeFixture: f, main: c, cold: newFakeColdStore()}
	af.exec(`UPDATE computer_event_append_receipts SET event_kind='projection_batch_recorded' WHERE computer_id=? AND sequence>1`, archiveTestComputer)
	af.exec(`UPDATE computer_event_append_receipts SET event_kind='genesis_imported' WHERE computer_id=? AND sequence=1`, archiveTestComputer)
	af.exec(`UPDATE computer_event_append_receipts SET event_kind='message_recorded' WHERE computer_id=? AND sequence=5`, archiveTestComputer)
	af.exec(`UPDATE computer_event_append_receipts SET event_kind='snapshot_recorded' WHERE computer_id=? AND sequence=9`, archiveTestComputer)
	af.exec(`UPDATE computer_event_append_receipts SET created_at=? WHERE computer_id=? AND sequence IN (13,14)`, time.Now().UTC(), archiveTestComputer)
	af.snapRoot(archiveTestComputer, "root-a", 15)
	af.snapRoot(archiveTestComputer, "root-b", 18)
	// The tape names a root by a snapshot_recorded row after its head with
	// the key snapshot:<root> (bundle.readNamedSnapshotRoot); both rows are at
	// or above the oldest root, so the kept set is unchanged.
	af.nameRoot(archiveTestComputer, "root-a", 16)
	af.nameRoot(archiveTestComputer, "root-b", 20)
	return af
}

func (f *tapeFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.store.db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

func (f *tapeFixture) snapRoot(id, name string, head int64) {
	f.t.Helper()
	f.exec(`INSERT INTO computer_snapshot_roots (computer_id, root, head_sequence, chunks, created_at) VALUES (?,?,?,?,?)`, id, name, head, "[]", time.Now().UTC())
}

// nameRoot turns the row at sequence seq into the snapshot_recorded event that
// names root.
func (f *tapeFixture) nameRoot(id, root string, seq int64) {
	f.t.Helper()
	f.exec(`UPDATE computer_event_append_receipts SET event_kind='snapshot_recorded', idempotency_key=? WHERE computer_id=? AND sequence=?`, "snapshot:"+root, id, seq)
}

func (f *tapeFixture) sequences(id string) []int64 {
	f.t.Helper()
	rows, err := f.store.db.Query(`SELECT sequence FROM computer_event_append_receipts WHERE computer_id=? ORDER BY sequence`, id)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var s int64
		if err := rows.Scan(&s); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func archiveOpts() ReceiptArchiveOptions {
	return ReceiptArchiveOptions{MinAge: 14 * 24 * time.Hour, ChunkRows: 4, TempDir: ""}
}

func (a *archiveFixture) archive(opts ReceiptArchiveOptions) (ReceiptArchiveReport, error) {
	a.t.Helper()
	return ArchiveAppendReceipts(a.ctx, a.store.db, a.cold, opts)
}

func (a *archiveFixture) mustArchive(opts ReceiptArchiveOptions) ReceiptArchiveReport {
	a.t.Helper()
	rep, err := a.archive(opts)
	if err != nil {
		a.t.Fatalf("archive: %v", err)
	}
	return rep
}

var archivedSequences = []int64{2, 3, 4, 6, 7, 8, 10, 11, 12}
var keptSequences = []int64{1, 5, 9, 13, 14, 15, 16, 17, 18, 19, 20}

func requireSequences(t *testing.T, got, want []int64) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("table holds sequences %v, want %v", got, want)
	}
}

// R1, R2, R3, R5 in one chain: the rows left are exactly the rows the rule
// keeps, and the rows gone are exactly the ones in the objects.
func TestReceiptArchiveKeepsGenesisOtherKindsRootsAndYoungRows(t *testing.T) {
	a := newArchiveFixture(t)
	rep := a.mustArchive(archiveOpts())
	if rep.Rows != 9 || rep.Chunks != 3 {
		t.Fatalf("report = %+v, want 9 rows in 3 chunks", rep)
	}
	requireSequences(t, a.sequences(archiveTestComputer), keptSequences)
	rows, err := a.store.db.Query(`SELECT min_seq, max_seq, row_count, s3_key, sha256, size_bytes FROM computer_event_receipt_archives WHERE computer_id=? ORDER BY min_seq`, archiveTestComputer)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	want := [][3]int64{{2, 6, 4}, {7, 11, 4}, {12, 12, 1}}
	i := 0
	for rows.Next() {
		var min, max, n, size int64
		var key, sum string
		if err := rows.Scan(&min, &max, &n, &key, &sum, &size); err != nil {
			t.Fatal(err)
		}
		if i >= len(want) || [3]int64{min, max, n} != want[i] {
			t.Fatalf("archive row %d = %d..%d (%d rows), want %v", i, min, max, n, want)
		}
		if key != fmt.Sprintf("choir-cold/receipts/%s/seq-%d-%d.jsonl.gz", archiveTestComputer, min, max) {
			t.Fatalf("object key %q", key)
		}
		raw := a.cold.objects[key]
		got := sha256.Sum256(raw)
		if int64(len(raw)) != size || hex.EncodeToString(got[:]) != sum {
			t.Fatalf("object %s does not match its archive row", key)
		}
		i++
	}
	if i != len(want) {
		t.Fatalf("%d archive rows, want %d", i, len(want))
	}
}

// R4
func TestReceiptArchiveSkipsAComputerWithoutASnapshotRoot(t *testing.T) {
	a := newArchiveFixture(t)
	a.live("live-2")
	a.tapeFixture.chain("live-2", 6, tapeAged)
	a.exec(`UPDATE computer_event_append_receipts SET event_kind='projection_batch_recorded' WHERE computer_id=? AND sequence>1`, "live-2")
	rep := a.mustArchive(archiveOpts())
	if rep.SkippedNoSnapshot != 1 || rep.Computers != 1 {
		t.Fatalf("report = %+v, want live-2 skipped", rep)
	}
	requireSequences(t, a.sequences("live-2"), []int64{1, 2, 3, 4, 5, 6})
	requireSequences(t, a.sequences(archiveTestComputer), keptSequences)
	// Naming it does not archive it either.
	opts := archiveOpts()
	opts.Computers = []string{"live-2"}
	if rep, err := a.archive(opts); err != nil || rep.Rows != 0 || rep.SkippedNoSnapshot != 1 {
		t.Fatalf("named run = %+v, %v", rep, err)
	}
	requireSequences(t, a.sequences("live-2"), []int64{1, 2, 3, 4, 5, 6})
}

// R5
func TestReceiptArchiveKeepsEveryRowInsideTheHotWindow(t *testing.T) {
	a := newArchiveFixture(t)
	opts := archiveOpts()
	opts.MinAge = 365 * 24 * time.Hour
	if rep := a.mustArchive(opts); rep.Rows != 0 || rep.Chunks != 0 {
		t.Fatalf("report = %+v", rep)
	}
	if n := len(a.sequences(archiveTestComputer)); n != 20 {
		t.Fatalf("%d rows left, want 20", n)
	}
	if a.cold.puts != 0 {
		t.Fatal("an object was uploaded")
	}
}

// R6
func TestReceiptArchiveFailsClosedOnTheObjectStore(t *testing.T) {
	cases := map[string]func(a *archiveFixture){
		"upload fails":   func(a *archiveFixture) { a.cold.putErr = errors.New("s3 down") },
		"head fails":     func(a *archiveFixture) { a.cold.headErr = errors.New("s3 head down") },
		"head size":      func(a *archiveFixture) { a.cold.headSize = 7 },
		"head digest":    func(a *archiveFixture) { a.cold.headSHA = strings.Repeat("a", 64) },
		"object missing": func(a *archiveFixture) { a.cold.afterPut = func(key string) { delete(a.cold.objects, key) } },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			a := newArchiveFixture(t)
			setup(a)
			if _, err := a.archive(archiveOpts()); err == nil {
				t.Fatal("the archive went on")
			}
			if n := len(a.sequences(archiveTestComputer)); n != 20 {
				t.Fatalf("%d rows left, want 20", n)
			}
			if a.rowCount("computer_event_receipt_archives", archiveTestComputer) != 0 {
				t.Fatal("an archive row was written")
			}
		})
	}
}

// R7
func TestReceiptArchiveRollsBackWhenTheDeleteRemovesOtherThanTheObject(t *testing.T) {
	a := newArchiveFixture(t)
	a.cold.afterPut = func(string) {
		// A row of the chunk goes between the read and the delete.
		a.exec(`DELETE FROM computer_event_append_receipts WHERE computer_id=? AND sequence=3`, archiveTestComputer)
		a.cold.afterPut = nil
	}
	_, err := a.archive(archiveOpts())
	if err == nil || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("archive answered %v", err)
	}
	if a.rowCount("computer_event_receipt_archives", archiveTestComputer) != 0 {
		t.Fatal("the archive row survived the rollback")
	}
	got := a.sequences(archiveTestComputer)
	if len(got) != 19 || got[1] != 2 || got[2] != 4 {
		t.Fatalf("the rollback did not leave the rows: %v", got)
	}
}

// R8
func TestReceiptArchiveDryRunMaxChunksAndTimeBudget(t *testing.T) {
	t.Run("dry run", func(t *testing.T) {
		a := newArchiveFixture(t)
		opts := archiveOpts()
		opts.DryRun = true
		rep, err := ArchiveAppendReceipts(a.ctx, a.store.db, nil, opts)
		if err != nil || rep.WouldArchiveRows != 9 || rep.WouldArchiveChunks != 3 || rep.Rows != 0 {
			t.Fatalf("report = %+v, %v", rep, err)
		}
		if n := len(a.sequences(archiveTestComputer)); n != 20 || a.cold.puts != 0 {
			t.Fatalf("dry run changed something: %d rows, %d puts", n, a.cold.puts)
		}
	})
	t.Run("max chunks", func(t *testing.T) {
		a := newArchiveFixture(t)
		opts := archiveOpts()
		opts.MaxChunks = 1
		rep := a.mustArchive(opts)
		if rep.Chunks != 1 || rep.Rows != 4 {
			t.Fatalf("report = %+v", rep)
		}
		requireSequences(t, a.sequences(archiveTestComputer), []int64{1, 5, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20})
	})
	t.Run("time budget", func(t *testing.T) {
		a := newArchiveFixture(t)
		opts := archiveOpts()
		base := time.Now()
		calls := 0
		opts.Now = func() time.Time { calls++; return base.Add(time.Duration(calls-1) * time.Hour) }
		opts.TimeBudget = 90 * time.Minute
		rep, err := a.archive(opts)
		if err != nil || !rep.StoppedByBudget || rep.Chunks != 1 {
			t.Fatalf("report = %+v, %v", rep, err)
		}
	})
}

func (a *archiveFixture) orphanDryRun() TapeSweepReport {
	a.t.Helper()
	return a.dryRun(TapeSweepRequest{AcceptUnrecordedForkLineage: true, Sweeps: []string{TapeSweepOrphans}})
}

func (a *archiveFixture) listedOrphans(rep TapeSweepReport) map[string]bool {
	return listedDigests(a.manifestItems(rep), TapeSweepOrphans)
}

// R9, R10: a sweep that walked the chain before the archive keeps what it
// stored; the count and the anchors hold across archived rows.
func TestTapeSweepPassesAfterReceiptArchiveAndKeepsArchivedReferences(t *testing.T) {
	a := newArchiveFixture(t)
	a.svc.tapeSweep.refChunkEvents = 12 // chunks (0,12] and (12,20]: the first ends on an archived row
	warm := a.orphanDryRun()
	if warm.OrphansRefused != "" {
		t.Fatalf("the sweep before the archive refused: %s", warm.OrphansRefused)
	}
	a.mustArchive(archiveOpts())
	rep := a.orphanDryRun()
	if rep.OrphansRefused != "" {
		t.Fatalf("the sweep after the archive refused: %s (warnings %v)", rep.OrphansRefused, rep.Warnings)
	}
	listed := a.listedOrphans(rep)
	for _, seq := range archivedSequences {
		s := a.main.seqs[seq-1]
		for _, d := range []string{s.event, s.eventPin, s.payload, s.payloadPin} {
			if listed[d] {
				t.Fatalf("sequence %d: %s of an archived row is listed as an orphan", seq, d)
			}
		}
	}
	// The stored chunks were kept, not dropped.
	if a.rowCount("tape_sweep_ref_chunks", archiveTestComputer) == 0 {
		t.Fatal("the reference chunks were dropped")
	}
}

// R10: a cold walk cannot see the archived events' references, so it refuses
// to list orphans rather than list them.
func TestTapeSweepRefusesOrphansWhenItWalkedPastArchivedReceipts(t *testing.T) {
	a := newArchiveFixture(t)
	a.mustArchive(archiveOpts())
	rep := a.orphanDryRun()
	if !strings.Contains(rep.OrphansRefused, "archived append receipts were not walked") {
		t.Fatalf("OrphansRefused = %q", rep.OrphansRefused)
	}
	if got := a.listedOrphans(rep); len(got) != 0 {
		t.Fatalf("orphans listed: %v", got)
	}
	// Nothing was stored for the chunk that skipped them, so the next run is
	// as careful as this one.
	again := a.orphanDryRun()
	if !strings.Contains(again.OrphansRefused, "archived append receipts were not walked") {
		t.Fatalf("second run OrphansRefused = %q", again.OrphansRefused)
	}
}

// R9
func TestTapeSweepWalkStillFailsClosedOnAnUnarchivedGap(t *testing.T) {
	visit := func(tapeChainRow) error { return nil }
	t.Run("walk passes after the archive", func(t *testing.T) {
		a := newArchiveFixture(t)
		a.mustArchive(archiveOpts())
		visited := 0
		skipped, err := a.svc.walkTapeChainWith(a.ctx, nil, archiveTestComputer, 0, 20, false, func(tapeChainRow) error { visited++; return nil })
		if err != nil || visited != 11 || skipped != 9 {
			t.Fatalf("walk visited %d, skipped %d: %v", visited, skipped, err)
		}
	})
	t.Run("unarchived row deleted", func(t *testing.T) {
		a := newArchiveFixture(t)
		a.mustArchive(archiveOpts())
		a.exec(`DELETE FROM computer_event_append_receipts WHERE computer_id=? AND sequence=13`, archiveTestComputer)
		err := a.svc.walkTapeChain(a.ctx, archiveTestComputer, 0, 20, false, visit)
		if err == nil || !strings.Contains(err.Error(), "gap at sequence 13") {
			t.Fatalf("walk answered %v", err)
		}
		rep := a.orphanDryRun()
		if !strings.Contains(rep.OrphansRefused, "gap at sequence 13") {
			t.Fatalf("the sweep did not refuse the gap: %q", rep.OrphansRefused)
		}
	})
	t.Run("a kept row inside an archived range deleted", func(t *testing.T) {
		a := newArchiveFixture(t)
		a.mustArchive(archiveOpts())
		a.exec(`DELETE FROM computer_event_append_receipts WHERE computer_id=? AND sequence=5`, archiveTestComputer)
		err := a.svc.walkTapeChain(a.ctx, archiveTestComputer, 0, 20, false, visit)
		if err == nil || !strings.Contains(err.Error(), "gap at sequence") {
			t.Fatalf("walk answered %v", err)
		}
	})
	t.Run("a sequence below every archive row", func(t *testing.T) {
		a := newArchiveFixture(t)
		a.mustArchive(archiveOpts())
		a.exec(`DELETE FROM computer_event_append_receipts WHERE computer_id=? AND sequence=1`, archiveTestComputer)
		if err := a.svc.walkTapeChain(a.ctx, archiveTestComputer, 0, 20, false, visit); err == nil || !strings.Contains(err.Error(), "gap at sequence 1") {
			t.Fatalf("walk answered %v", err)
		}
	})
}

// R9: the count compares the table, the archive rows and the chain walked.
func TestTapeSweepRefusesWhenAnArchiveRowDoesNotMatchTheChain(t *testing.T) {
	a := newArchiveFixture(t)
	if rep := a.orphanDryRun(); rep.OrphansRefused != "" {
		t.Fatalf("refused before the archive: %s", rep.OrphansRefused)
	}
	a.mustArchive(archiveOpts())
	a.exec(`UPDATE computer_event_receipt_archives SET row_count=row_count+1 WHERE computer_id=? AND min_seq=2`, archiveTestComputer)
	rep := a.orphanDryRun()
	if !strings.Contains(rep.OrphansRefused, "do not match the head-bounded chain") {
		t.Fatalf("OrphansRefused = %q", rep.OrphansRefused)
	}
}

func fullReceiptRows(t *testing.T, db *sql.DB, id string) []string {
	t.Helper()
	rows, err := db.Query(`SELECT computer_id, idempotency_key, request_commitment, sequence, event_kind, event_digest, event_pin_receipt_digest, event_head_receipt_id, event_head_receipt_json, created_at FROM computer_event_append_receipts WHERE computer_id=? ORDER BY sequence`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c, k, rc, kind, d, pin, rid, body string
		var seq int64
		var created time.Time
		if err := rows.Scan(&c, &k, &rc, &seq, &kind, &d, &pin, &rid, &body, &created); err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.Join([]string{c, k, rc, fmt.Sprint(seq), kind, d, pin, rid, body, created.UTC().Format(time.RFC3339Nano)}, "\x00"))
	}
	return out
}

func archiveDrill(t *testing.T, id string) (*drillComputer, bundle.SnapshotRoot) {
	t.Helper()
	d := newDrillComputer(t, id)
	d.appendEvent(computerevent.EventGenesisImported, "", nil)
	d.appendMixed(9, "ra") // sequences 2..10; batches at 3, 6 and 9
	root := d.snapshot(2)  // at the head, sequence 10
	d.appendSnapshotRecorded(root.Root)
	d.appendMixed(3, "post") // 12..14
	return d, root
}

func drillArchiveOpts() ReceiptArchiveOptions {
	later := time.Now().Add(48 * time.Hour)
	return ReceiptArchiveOptions{MinAge: time.Hour, ChunkRows: 2, Now: func() time.Time { return later }}
}

// R11
func TestBundleExportFromTheSnapshotRootAfterReceiptArchive(t *testing.T) {
	d, root := archiveDrill(t, "computer-archive-export")
	beforeDir := t.TempDir()
	before := mustExport(t, d, beforeDir)
	cold := newFakeColdStore()
	rep, err := ArchiveAppendReceipts(context.Background(), d.store.db, cold, drillArchiveOpts())
	if err != nil || rep.Rows != 3 {
		t.Fatalf("archive = %+v, %v", rep, err)
	}
	afterDir := t.TempDir()
	after := mustExport(t, d, afterDir)
	if after.SnapshotRoot.Root != root.Root || after.Tape.HeadSeq != before.Tape.HeadSeq || after.Tape.HeadDigest != before.Tape.HeadDigest {
		t.Fatalf("the bundle changed: before %+v after %+v", before.Tape, after.Tape)
	}
	if _, err := bundle.Verify(afterDir, d.trust()); err != nil {
		t.Fatalf("verify after the archive: %v", err)
	}
	if a, b := readBundleReceipts(t, beforeDir), readBundleReceipts(t, afterDir); !reflect.DeepEqual(a, b) {
		t.Fatal("the bundle carries other receipts after the archive")
	}
}

// R12
func TestReceiptRehydrateRestoresArchivedRowsByteForByte(t *testing.T) {
	d, _ := archiveDrill(t, "computer-archive-rehydrate")
	d.store.SetReceiptCompaction(ReceiptCompactionPolicy{Computers: map[string]string{d.id: ReceiptCompactActive}})
	runCompaction(t, noSleepCompactor(d.store))
	compact := 0
	for _, r := range storedReceipts(t, d.store, d.id) {
		if computerevent.IsCompactHeadReceipt(r.stored) {
			compact++
		}
	}
	if compact == 0 {
		t.Fatal("the fixture has no compact receipt")
	}
	before := fullReceiptRows(t, d.store.db, d.id)
	cold := newFakeColdStore()
	ctx := context.Background()
	if rep, err := ArchiveAppendReceipts(ctx, d.store.db, cold, drillArchiveOpts()); err != nil || rep.Rows != 3 || rep.Chunks != 2 {
		t.Fatalf("archive = %+v, %v", rep, err)
	}
	if got := fullReceiptRows(t, d.store.db, d.id); len(got) != len(before)-3 {
		t.Fatalf("%d rows after the archive, want %d", len(got), len(before)-3)
	}

	// An object that does not match its row restores nothing.
	cold.tamperGet = true
	if _, err := RehydrateAppendReceipts(ctx, d.store.db, cold, ReceiptRehydrateOptions{}); err == nil {
		t.Fatal("a tampered object was restored")
	}
	cold.tamperGet = false
	if _, err := d.store.db.Exec(`UPDATE computer_event_receipt_archives SET row_count=row_count+1 WHERE computer_id=? AND min_seq=(SELECT MIN(min_seq) FROM computer_event_receipt_archives WHERE computer_id=?)`, d.id, d.id); err != nil {
		t.Fatal(err)
	}
	if _, err := RehydrateAppendReceipts(ctx, d.store.db, cold, ReceiptRehydrateOptions{}); err == nil {
		t.Fatal("an object with another row count was restored")
	}
	if _, err := d.store.db.Exec(`UPDATE computer_event_receipt_archives SET row_count=row_count-1 WHERE computer_id=? AND min_seq=(SELECT MIN(min_seq) FROM computer_event_receipt_archives WHERE computer_id=?)`, d.id, d.id); err != nil {
		t.Fatal(err)
	}
	if got := fullReceiptRows(t, d.store.db, d.id); len(got) != len(before)-3 {
		t.Fatalf("a refused rehydrate changed the table: %d rows", len(got))
	}

	dry, err := RehydrateAppendReceipts(ctx, d.store.db, cold, ReceiptRehydrateOptions{DryRun: true})
	if err != nil || dry.WouldRehydrate != 2 || dry.WouldRows != 3 || dry.Chunks != 0 {
		t.Fatalf("dry run = %+v, %v", dry, err)
	}
	rep, err := RehydrateAppendReceipts(ctx, d.store.db, cold, ReceiptRehydrateOptions{Computers: []string{d.id}})
	if err != nil || rep.Chunks != 2 || rep.Rows != 3 {
		t.Fatalf("rehydrate = %+v, %v", rep, err)
	}
	if got := fullReceiptRows(t, d.store.db, d.id); !reflect.DeepEqual(got, before) {
		t.Fatalf("the restored table differs from the original:\n got %d rows\nwant %d rows", len(got), len(before))
	}
	var left int64
	if err := d.store.db.QueryRow(`SELECT COUNT(*) FROM computer_event_receipt_archives`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d archive rows left: %v", left, err)
	}
	if len(cold.objects) != 2 {
		t.Fatalf("%d objects in the bucket, want 2 (rehydrate leaves them)", len(cold.objects))
	}
	// The same archive can be made again.
	if rep, err := ArchiveAppendReceipts(ctx, d.store.db, cold, drillArchiveOpts()); err != nil || rep.Rows != 3 {
		t.Fatalf("archive again = %+v, %v", rep, err)
	}
}

// The object is one JSON object per line, gzip, with the stored column values.
func TestReceiptArchiveObjectIsGzipJSONLines(t *testing.T) {
	a := newArchiveFixture(t)
	a.mustArchive(archiveOpts())
	key := fmt.Sprintf("choir-cold/receipts/%s/seq-2-6.jsonl.gz", archiveTestComputer)
	gz, err := gzip.NewReader(bytes.NewReader(a.cold.objects[key]))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 4 || !strings.Contains(lines[0], `"sequence":2,`) || !strings.Contains(lines[3], `"sequence":6,`) || !strings.Contains(lines[0], `"event_head_receipt_json":"`) {
		t.Fatalf("object lines = %q", lines)
	}
}

// R13
func TestPurgeDropsTheComputersReceiptArchiveRows(t *testing.T) {
	f := newTapeFixture(t)
	f.live("live-1")
	f.fullComputer("live-1", 2)
	f.fullComputer("dead-1", 2)
	for _, id := range []string{"live-1", "dead-1"} {
		f.exec(`INSERT INTO computer_event_receipt_archives (computer_id, min_seq, max_seq, row_count, s3_key, sha256, size_bytes, archived_at) VALUES (?,?,?,?,?,?,?,?)`, id, 500, 600, 3, "choir-cold/receipts/"+id+"/seq-500-600.jsonl.gz", strings.Repeat("a", 64), 10, time.Now().UTC())
	}
	dry := f.dryRun(destroyedReq(false))
	if _, err := f.apply(dry, destroyedReq(false)); err != nil {
		t.Fatal(err)
	}
	if n := f.rowCount("computer_event_receipt_archives", "dead-1"); n != 0 {
		t.Fatalf("%d archive rows of the purged computer survived", n)
	}
	if n := f.rowCount("computer_event_receipt_archives", "live-1"); n != 1 {
		t.Fatalf("the live computer has %d archive rows, want 1", n)
	}
}

// archiveRanges is the computer's archive rows, oldest first.
func (f *tapeFixture) archiveRanges(id string) [][2]int64 {
	f.t.Helper()
	rows, err := f.store.db.Query(`SELECT min_seq, max_seq FROM computer_event_receipt_archives WHERE computer_id=? ORDER BY min_seq`, id)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out [][2]int64
	for rows.Next() {
		var r [2]int64
		if err := rows.Scan(&r[0], &r[1]); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func requireDisjointRising(t *testing.T, ranges [][2]int64) {
	t.Helper()
	for i := 1; i < len(ranges); i++ {
		if ranges[i][0] <= ranges[i-1][1] {
			t.Fatalf("archive ranges %v overlap or fall: %v then %v", ranges, ranges[i-1], ranges[i])
		}
	}
}

// R14
func TestReceiptArchiveUsesOnlySnapshotRootsTheTapeNames(t *testing.T) {
	t.Run("a root nothing names archives nothing", func(t *testing.T) {
		a := newArchiveFixture(t)
		a.live("live-2")
		a.tapeFixture.chain("live-2", 12, tapeAged)
		a.exec(`UPDATE computer_event_append_receipts SET event_kind='projection_batch_recorded' WHERE computer_id=? AND sequence>1`, "live-2")
		a.snapRoot("live-2", "unnamed", 10)
		// The dry run agrees with the run.
		dry := archiveOpts()
		dry.DryRun = true
		if rep, err := ArchiveAppendReceipts(a.ctx, a.store.db, nil, dry); err != nil || rep.SkippedNoSnapshot != 1 || rep.WouldArchiveRows != 9 {
			t.Fatalf("dry run = %+v, %v", rep, err)
		}
		rep := a.mustArchive(archiveOpts())
		if rep.SkippedNoSnapshot != 1 || rep.Computers != 1 {
			t.Fatalf("report = %+v, want live-2 skipped", rep)
		}
		if n := len(a.sequences("live-2")); n != 12 {
			t.Fatalf("live-2 has %d rows, want 12", n)
		}
	})
	t.Run("an event at or below the root's head does not name it", func(t *testing.T) {
		a := newArchiveFixture(t)
		a.live("live-2")
		a.tapeFixture.chain("live-2", 12, tapeAged)
		a.exec(`UPDATE computer_event_append_receipts SET event_kind='projection_batch_recorded' WHERE computer_id=? AND sequence>1`, "live-2")
		a.snapRoot("live-2", "early", 10)
		a.nameRoot("live-2", "early", 10) // the event is the head itself, not after it
		if rep := a.mustArchive(archiveOpts()); rep.SkippedNoSnapshot != 1 {
			t.Fatalf("report = %+v", rep)
		}
		if n := len(a.sequences("live-2")); n != 12 {
			t.Fatalf("live-2 has %d rows, want 12", n)
		}
	})
	t.Run("the cutoff is the oldest named root, an unnamed one below it is not a base", func(t *testing.T) {
		a := newArchiveFixture(t)
		a.snapRoot(archiveTestComputer, "unnamed-low", 6) // no event names it
		a.mustArchive(archiveOpts())
		requireSequences(t, a.sequences(archiveTestComputer), keptSequences)
	})
	t.Run("a named root is used", func(t *testing.T) {
		a := newArchiveFixture(t)
		a.live("live-2")
		a.tapeFixture.chain("live-2", 12, tapeAged)
		a.exec(`UPDATE computer_event_append_receipts SET event_kind='projection_batch_recorded' WHERE computer_id=? AND sequence>1`, "live-2")
		a.snapRoot("live-2", "named", 10)
		a.nameRoot("live-2", "named", 11)
		opts := archiveOpts()
		opts.Computers = []string{"live-2"}
		if rep := a.mustArchive(opts); rep.Rows != 8 {
			t.Fatalf("report = %+v, want rows 2..9", rep)
		}
		requireSequences(t, a.sequences("live-2"), []int64{1, 10, 11, 12})
	})
}

// R15: seq 7 is young while 8 and later are old (the clock stepped back).
func TestReceiptArchiveStopsBeforeAYoungRowWhateverTheOrderOfCreatedAt(t *testing.T) {
	a := newArchiveFixture(t)
	a.exec(`UPDATE computer_event_append_receipts SET created_at=? WHERE computer_id=? AND sequence=7`, time.Now().UTC(), archiveTestComputer)
	opts := archiveOpts()
	opts.ChunkRows = 3 // 2,3,4 | 6 (stops: 7 is young) ; the old code made 6,8,10 across the young row
	a.mustArchive(opts)
	first := a.archiveRanges(archiveTestComputer)
	if len(first) == 0 || first[len(first)-1][1] >= 7 {
		t.Fatalf("archive ranges %v reach the young row 7", first)
	}
	requireDisjointRising(t, first)
	if got := a.sequences(archiveTestComputer); !reflect.DeepEqual(got, []int64{1, 5, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}) {
		t.Fatalf("table holds %v after the first run", got)
	}
	// The walk still reads the chain.
	if skipped, err := a.svc.walkTapeChainWith(a.ctx, nil, archiveTestComputer, 0, 20, false, func(tapeChainRow) error { return nil }); err != nil || skipped != 4 {
		t.Fatalf("walk skipped %d: %v", skipped, err)
	}
	// Row 7 ages; the next run starts above the highest archived sequence.
	a.exec(`UPDATE computer_event_append_receipts SET created_at=? WHERE computer_id=? AND sequence=7`, time.Now().UTC().Add(-30*24*time.Hour), archiveTestComputer)
	a.mustArchive(opts)
	all := a.archiveRanges(archiveTestComputer)
	requireDisjointRising(t, all)
	if len(all) <= len(first) || all[len(first)][0] != 7 {
		t.Fatalf("archive ranges %v: the second run did not continue at 7 above %v", all, first)
	}
	requireSequences(t, a.sequences(archiveTestComputer), keptSequences)
	if skipped, err := a.svc.walkTapeChainWith(a.ctx, nil, archiveTestComputer, 0, 20, false, func(tapeChainRow) error { return nil }); err != nil || skipped != 9 {
		t.Fatalf("walk skipped %d: %v", skipped, err)
	}
	// Rehydrate and the sweep both succeed.
	if rep, err := RehydrateAppendReceipts(a.ctx, a.store.db, a.cold, ReceiptRehydrateOptions{}); err != nil || rep.Rows != 9 {
		t.Fatalf("rehydrate = %+v, %v", rep, err)
	}
	if got := a.sequences(archiveTestComputer); len(got) != 20 {
		t.Fatalf("%d rows after the rehydrate, want 20", len(got))
	}
	if rep := a.orphanDryRun(); rep.OrphansRefused != "" {
		t.Fatalf("the sweep after the rehydrate refused: %s", rep.OrphansRefused)
	}
}

// A run that stopped on its budget, or a second one, never starts below the
// highest archived sequence, whatever the rows say.
func TestReceiptArchiveStartsAboveTheHighestArchivedSequence(t *testing.T) {
	a := newArchiveFixture(t)
	opts := archiveOpts()
	opts.MaxChunks = 1
	a.mustArchive(opts)
	// A row below the highest archive range becomes eligible later (kind and
	// age change under the archive); it must not be archived into a range
	// that overlaps the first.
	a.exec(`UPDATE computer_event_append_receipts SET event_kind='projection_batch_recorded' WHERE computer_id=? AND sequence=5`, archiveTestComputer)
	a.mustArchive(archiveOpts())
	requireDisjointRising(t, a.archiveRanges(archiveTestComputer))
	for _, r := range a.archiveRanges(archiveTestComputer) {
		if r[0] <= 6 && r[1] >= 5 && r != [2]int64{2, 6} {
			t.Fatalf("a range %v overlaps the first, %v", r, [2]int64{2, 6})
		}
	}
}

func (a *archiveFixture) keyOf(seq int64) string {
	a.t.Helper()
	var key string
	if err := a.store.db.QueryRow(`SELECT idempotency_key FROM computer_event_append_receipts WHERE computer_id=? AND sequence=?`, archiveTestComputer, seq).Scan(&key); err != nil {
		a.t.Fatal(err)
	}
	return key
}

func (a *archiveFixture) insertRow(key string, seq int64, kind, digest string) {
	a.t.Helper()
	a.exec(`INSERT INTO computer_event_append_receipts (computer_id, idempotency_key, request_commitment, sequence, event_kind, event_digest, event_pin_receipt_digest, event_head_receipt_id, event_head_receipt_json, created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		archiveTestComputer, key, strings.Repeat("c", 64), seq, kind, digest, strings.Repeat("d", 64), "receipt-x", "{}", time.Now().UTC())
}

// R16
func TestReceiptRehydrateChecksEveryArchivedRowAndNotACount(t *testing.T) {
	archived := func(t *testing.T) (*archiveFixture, string) {
		a := newArchiveFixture(t)
		key3 := a.keyOf(3)
		a.mustArchive(archiveOpts()) // [2,6] holds 2,3,4,6
		if got := a.archiveRanges(archiveTestComputer); got[0] != [2]int64{2, 6} {
			t.Fatalf("ranges %v", got)
		}
		return a, key3
	}
	t.Run("a kept batch row inside the range does not fail it", func(t *testing.T) {
		a, _ := archived(t)
		// Row 5 (message_recorded, never archived) is a batch row now.
		a.exec(`UPDATE computer_event_append_receipts SET event_kind='projection_batch_recorded' WHERE computer_id=? AND sequence=5`, archiveTestComputer)
		if rep, err := RehydrateAppendReceipts(a.ctx, a.store.db, a.cold, ReceiptRehydrateOptions{}); err != nil || rep.Rows != 9 {
			t.Fatalf("rehydrate = %+v, %v", rep, err)
		}
		if got := a.sequences(archiveTestComputer); len(got) != 20 {
			t.Fatalf("%d rows after the rehydrate, want 20", len(got))
		}
		if n := a.rowCount("computer_event_receipt_archives", archiveTestComputer); n != 0 {
			t.Fatalf("%d archive rows left", n)
		}
	})
	t.Run("a key held by another row rolls it back", func(t *testing.T) {
		a, key3 := archived(t)
		a.exec(`UPDATE computer_event_append_receipts SET event_kind='projection_batch_recorded' WHERE computer_id=? AND sequence=5`, archiveTestComputer)
		// The key of archived row 3 is taken by a row at another sequence:
		// the insert skips row 3 on its key, and 2, 4 and 6 come back, so a
		// count of batch rows in the range (2, 4, 5, 6) matches the object.
		a.insertRow(key3, 100, "message_recorded", strings.Repeat("e", 64))
		before := a.sequences(archiveTestComputer)
		if _, err := RehydrateAppendReceipts(a.ctx, a.store.db, a.cold, ReceiptRehydrateOptions{}); err == nil {
			t.Fatal("rehydrate went on over a key another row holds")
		}
		requireSequences(t, a.sequences(archiveTestComputer), before)
		if n := a.rowCount("computer_event_receipt_archives", archiveTestComputer); n != 3 {
			t.Fatalf("%d archive rows after the refusal, want 3", n)
		}
	})
	t.Run("the same key and sequence with another digest rolls it back", func(t *testing.T) {
		a, key3 := archived(t)
		// A count of batch rows in the range (2, 3, 4, 6) matches the object.
		a.insertRow(key3, 3, "projection_batch_recorded", strings.Repeat("e", 64))
		before := a.sequences(archiveTestComputer)
		if _, err := RehydrateAppendReceipts(a.ctx, a.store.db, a.cold, ReceiptRehydrateOptions{}); err == nil {
			t.Fatal("rehydrate went on over a row with another digest")
		}
		requireSequences(t, a.sequences(archiveTestComputer), before)
		if n := a.rowCount("computer_event_receipt_archives", archiveTestComputer); n != 3 {
			t.Fatalf("%d archive rows after the refusal, want 3", n)
		}
	})
}

// sharedWithLiveArchived is a destroyed computer whose first sequence names the
// payload of an archived row of the living archive computer (sequence 3).
func (a *archiveFixture) destroyedSharingArchivedPayload() (*tapeChain, tapeSeq) {
	a.t.Helper()
	dead := a.tapeFixture.chain("dead-1", 2, tapeAged)
	shared := a.appendSeq(dead, []byte(fmt.Sprintf("payload %s %d", archiveTestComputer, 3)), tapeAged)
	if shared.payload != a.main.seqs[2].payload {
		a.t.Fatal("the fixture's payload is not shared")
	}
	return dead, shared
}

// R17
func TestTapeSweepRefusesDestroyedWhenALivingComputersArchivedReceiptsWereNotWalked(t *testing.T) {
	a := newArchiveFixture(t)
	dead, shared := a.destroyedSharingArchivedPayload()
	a.mustArchive(archiveOpts())
	req := TapeSweepRequest{AcceptUnrecordedForkLineage: true}
	dry := a.dryRun(req)
	if !strings.Contains(dry.OrphansRefused, "archived append receipts were not walked") {
		t.Fatalf("OrphansRefused = %q", dry.OrphansRefused)
	}
	if !strings.Contains(dry.DestroyedRefused, "archived append receipts were not walked") {
		t.Fatalf("DestroyedRefused = %q: the destroyed sweep would delete a payload only an archived receipt of a living computer names", dry.DestroyedRefused)
	}
	if got := listedDigests(a.manifestItems(dry), TapeSweepDestroyed); len(got) != 0 {
		t.Fatalf("destroyed items listed: %v", got)
	}
	_, _ = a.apply(dry, req)
	if !a.exists(tapeNSPayload, shared.payload) {
		t.Fatal("the payload an archived receipt of a living computer names was deleted")
	}
	a.allExist(dead, true)
	a.allExist(a.main, true)
	// With the archive rehydrated the destroyed sweep goes on, and keeps the
	// shared payload.
	if _, err := RehydrateAppendReceipts(a.ctx, a.store.db, a.cold, ReceiptRehydrateOptions{}); err != nil {
		t.Fatal(err)
	}
	again := a.dryRun(req)
	if again.DestroyedRefused != "" || again.OrphansRefused != "" {
		t.Fatalf("after the rehydrate: destroyed=%q orphans=%q", again.DestroyedRefused, again.OrphansRefused)
	}
	if got := listedDigests(a.manifestItems(again), TapeSweepDestroyed); got[shared.payload] || len(got) == 0 {
		t.Fatalf("destroyed items after the rehydrate = %v", got)
	}
}

// R18
func TestTapeSweepDoesNotPurgeADestroyedComputerWithArchivedReceipts(t *testing.T) {
	a := newArchiveFixture(t)
	// The archive computer is destroyed: nobody lists or owns it.
	delete(a.reg.owned, archiveTestComputer)
	delete(a.reg.listed, archiveTestComputer)
	a.mustArchive(archiveOpts())
	archives := a.rowCount("computer_event_receipt_archives", archiveTestComputer)
	if archives == 0 {
		t.Fatal("nothing archived")
	}
	heads, err := a.svc.tapeHeads(a.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var live digestPrefixSet
	live.seal()
	if _, _, err := a.svc.tapeDestroyedItems(a.ctx, archiveTestComputer, heads[archiveTestComputer], &live, map[string]bool{}, time.Now()); err == nil || !strings.Contains(err.Error(), "archived append receipts") {
		t.Fatalf("tapeDestroyedItems over archived receipts = %v; want a refusal", err)
	}
	req := destroyedReq(false)
	dry := a.dryRun(req)
	var proof *TapeSweepComputerProof
	for i := range dry.DestroyedProofs {
		if dry.DestroyedProofs[i].ComputerID == archiveTestComputer {
			proof = &dry.DestroyedProofs[i]
		}
	}
	if proof == nil || proof.Deletable || !strings.Contains(proof.Reason, "archived append receipts") {
		t.Fatalf("proof = %+v; want the computer not deletable for its archived receipts", proof)
	}
	_, _ = a.apply(dry, req)
	if n := a.rowCount("computer_event_receipt_archives", archiveTestComputer); n != archives {
		t.Fatalf("%d archive rows left of %d: the purge dropped the only record of the objects", n, archives)
	}
	if st := a.tombstoneStatus(archiveTestComputer); st == "deleted" {
		t.Fatal("the computer was marked deleted with its receipts archived")
	}
	a.allExist(a.main, true)
	// Rehydrated, the same computer is deletable again.
	if _, err := RehydrateAppendReceipts(a.ctx, a.store.db, a.cold, ReceiptRehydrateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.svc.tapeDestroyedItems(a.ctx, archiveTestComputer, heads[archiveTestComputer], &live, map[string]bool{}, time.Now()); err != nil {
		t.Fatalf("tapeDestroyedItems after the rehydrate = %v", err)
	}
}

// R18: the apply pass's delta never reads a skipped receipt as read.
func TestTapeSweepDeltaFailsClosedOnArchivedReceipts(t *testing.T) {
	a := newArchiveFixture(t)
	a.mustArchive(archiveOpts())
	run := &tapeSweepApplyRun{header: tapeSweepManifestHeader{Heads: map[string]tapeHead{archiveTestComputer: {ComputerID: archiveTestComputer, Sequence: 1}}}}
	if err := a.svc.tapeSweepDelta(a.ctx, run); err == nil || !strings.Contains(err.Error(), "archived append receipts") {
		t.Fatalf("delta over archived receipts = %v; want a refusal", err)
	}
	// A delta above the archive is read.
	run = &tapeSweepApplyRun{header: tapeSweepManifestHeader{Heads: map[string]tapeHead{archiveTestComputer: {ComputerID: archiveTestComputer, Sequence: 12}}}}
	if err := a.svc.tapeSweepDelta(a.ctx, run); err != nil {
		t.Fatalf("delta above the archive = %v", err)
	}
	if !run.deltaOK && len(run.delta) == 0 {
		t.Fatal("the delta read nothing")
	}
}

var _ = filepath.Join
