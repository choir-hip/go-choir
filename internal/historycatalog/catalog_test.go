package historycatalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Failure list, written before implementation:
//   - accept an entry before its receipt verifies, or with a mismatched receipt digest;
//   - leak host offsets/path vocabulary into the guest catalog handle;
//   - mix owners/computers or serve a caller without history.read;
//   - treat a coverage gap or lower head as complete, or return incomplete as absent;
//   - let a conflicting entry replace an ordinal or canonical id;
//   - fail to rebuild a lost catalog identically, or install a partially verified rebuild;
//   - ignore page bounds.

type fakeVerifier struct {
	failID string
	calls  int
}

func (f *fakeVerifier) VerifyHistoryReceipt(_ context.Context, e Entry, receipt []byte) error {
	f.calls++
	if f.failID != "" && e.EventID == f.failID {
		return errors.New("bad signature")
	}
	if !strings.HasPrefix(string(receipt), "RECEIPT:") || !strings.Contains(string(receipt), e.EventID) {
		return errors.New("wrong receipt")
	}
	return nil
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func hex64(c byte) string { return strings.Repeat(string(c), 64) }

func testIdentity(stream string) LogicalIdentity {
	return LogicalIdentity{Kind: "run_events", Schema: "choir.run_events.v1", ComputerID: "computer-1", OwnerID: "owner-1", StreamKey: stream}
}

func testAuth(i LogicalIdentity) Authz {
	return Authz{ComputerID: i.ComputerID, OwnerID: i.OwnerID, Capability: CapabilityRead}
}

func testEntry(n int, handle string) Entry {
	receipt := fmt.Sprintf("RECEIPT:%s:%d", fmt.Sprintf("ev-%d", n), n)
	if handle == "" {
		handle = fmt.Sprintf("opaqueHandleToken%04d", n)
		if len(handle) < 16 {
			handle = "opaqueHandleToken000" + handle
		}
	}
	return Entry{
		Ordinal:              OpOrdinal{TapeSeq: uint64(n), OpIndex: 0},
		LogicalSeq:           int64(n),
		CanonicalID:          fmt.Sprintf("obj:choir.event:owner-1:ev-%d", n),
		EventID:              fmt.Sprintf("ev-%d", n),
		EventKind:            "projection_batch_recorded",
		EventDigest:          hex64(byte('a' + n%6)),
		PayloadDigest:        hex64(byte('0' + n%6)),
		EventReceiptDigest:   digest([]byte(receipt)),
		PayloadReceiptDigest: digest([]byte(receipt + ":payload")),
		ContentSHA256:        digest([]byte(fmt.Sprintf("content-%d", n))),
		PrivacyClass:         "private",
		OpaqueHandle:         handle,
	}
}

func testReceipt(e Entry) (string, []byte) {
	raw := []byte(fmt.Sprintf("RECEIPT:%s:%d", e.EventID, e.LogicalSeq))
	return digest(raw), raw
}

func recordTestEntry(t *testing.T, c *Catalog, i LogicalIdentity, e Entry, v ReceiptVerifier) {
	t.Helper()
	rd, rb := testReceipt(e)
	if err := c.RecordEntryForIdentity(context.Background(), testAuth(i), v, i, e, rd, rb); err != nil {
		t.Fatalf("record entry %d: %v", e.LogicalSeq, err)
	}
}

func TestCatalogAcceptsOnlyVerifiedReceiptsAndRecordsContiguousCoverage(t *testing.T) {
	ctx := context.Background()
	cat, err := Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cat.Close()
	ident := testIdentity("run-1")
	v := &fakeVerifier{}
	e1 := testEntry(1, "")
	// Unverified receipt: fails verifier, nothing stored.
	badRd, badRb := testReceipt(e1)
	badRb = append(badRb, '!')
	if err := cat.RecordEntryForIdentity(ctx, testAuth(ident), v, ident, e1, badRd, badRb); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("hash-mismatched receipt: %v", err)
	}
	if n, _ := cat.EntryCount(ctx, ident); n != 0 {
		t.Fatalf("entry stored after bad receipt: %d", n)
	}
	v.failID = e1.EventID
	rd, rb := testReceipt(e1)
	if err := cat.RecordEntryForIdentity(ctx, testAuth(ident), v, ident, e1, rd, rb); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("verifier refusal: %v", err)
	}
	if n, _ := cat.EntryCount(ctx, ident); n != 0 {
		t.Fatalf("entry stored after verifier refusal: %d", n)
	}
	v.failID = ""
	recordTestEntry(t, cat, ident, e1, v)
	recordTestEntry(t, cat, ident, testEntry(2, ""), v)
	// Idempotent re-record.
	recordTestEntry(t, cat, ident, e1, v)
	// Conflicting entry at same ordinal refused.
	conflict := testEntry(1, "")
	conflict.ContentSHA256 = digest([]byte("other"))
	rd, rb = testReceipt(conflict)
	if err := cat.RecordEntryForIdentity(ctx, testAuth(ident), v, ident, conflict, rd, rb); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict accepted: %v", err)
	}
	// Incomplete until coverage is recorded through head.
	_, err = cat.LookupPage(ctx, testAuth(ident), ident, 0, 10, 2, hex64('f'))
	if !errors.Is(err, ErrIncomplete) {
		t.Fatalf("missing coverage error = %v", err)
	}
	if err := cat.RecordCoverage(ctx, testAuth(ident), Coverage{
		Identity: ident, FromTapeSeq: 1, ToTapeSeq: 1, ThroughHeadSequence: 1,
		ThroughHeadDigest: hex64('f'), StartReceiptDigest: e1.EventReceiptDigest, EndReceiptDigest: e1.EventReceiptDigest, Verified: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := cat.CoverageStatus(ctx, testAuth(ident), ident, 2, hex64('f')); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("head beyond coverage: %v", err)
	}
	// Adjacent range merges; still incomplete at head 2? now covers 1..2.
	e2 := testEntry(2, "")
	if err := cat.RecordCoverage(ctx, testAuth(ident), Coverage{
		Identity: ident, FromTapeSeq: 2, ToTapeSeq: 2, ThroughHeadSequence: 2,
		ThroughHeadDigest: hex64('f'), StartReceiptDigest: e2.EventReceiptDigest, EndReceiptDigest: e2.EventReceiptDigest, Verified: true,
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := cat.CoverageRows(ctx, ident)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].FromTapeSeq != 1 || rows[0].ToTapeSeq != 2 {
		t.Fatalf("coverage not merged contiguous: %+v", rows)
	}
	if err := cat.CoverageStatus(ctx, testAuth(ident), ident, 2, hex64('f')); err != nil {
		t.Fatalf("complete coverage refused: %v", err)
	}
	page, err := cat.LookupPage(ctx, testAuth(ident), ident, 0, 10, 2, hex64('f'))
	if err != nil || len(page.Entries) != 2 || page.More {
		t.Fatalf("page = %+v err=%v", page, err)
	}
	// A gap (sequence 4 after coverage ends at 2; range 4..4) is refused.
	if err := cat.RecordCoverage(ctx, testAuth(ident), Coverage{
		Identity: ident, FromTapeSeq: 4, ToTapeSeq: 4, ThroughHeadSequence: 4,
		ThroughHeadDigest: hex64('f'), StartReceiptDigest: e2.EventReceiptDigest, EndReceiptDigest: e2.EventReceiptDigest, Verified: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := cat.CoverageStatus(ctx, testAuth(ident), ident, 4, hex64('f')); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("gap charged as complete: %v", err)
	}
	// Absent inside verified coverage is distinct from incomplete.
	if _, err := cat.EntryAt(ctx, testAuth(ident), ident, OpOrdinal{TapeSeq: 99, OpIndex: 0}, 2, hex64('f')); !errors.Is(err, ErrAbsent) {
		t.Fatalf("missing ordinal inside coverage = %v", err)
	}
	if _, err := cat.EntryAt(ctx, testAuth(ident), ident, OpOrdinal{TapeSeq: 4, OpIndex: 0}, 4, hex64('f')); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("gap ordinal = %v", err)
	}
	// Wrong head digest/lower head contradiction is refused.
	if err := cat.RecordCoverage(ctx, testAuth(ident), Coverage{
		Identity: ident, FromTapeSeq: 3, ToTapeSeq: 3, ThroughHeadSequence: 2,
		ThroughHeadDigest: hex64('e'), StartReceiptDigest: e2.EventReceiptDigest, EndReceiptDigest: e2.EventReceiptDigest, Verified: true,
	}); err == nil {
		t.Fatal("conflicting head accepted")
	}
}

func TestCatalogAuthorizationAndOpaqueHandles(t *testing.T) {
	ctx := context.Background()
	cat, err := Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cat.Close()
	ident := testIdentity("run-auth")
	v := &fakeVerifier{}
	for _, bad := range []Authz{
		{ComputerID: "other", OwnerID: "owner-1", Capability: CapabilityRead},
		{ComputerID: "computer-1", OwnerID: "other", Capability: CapabilityRead},
		{ComputerID: "computer-1", OwnerID: "owner-1", Capability: "history.write"},
		{},
	} {
		e := testEntry(1, "")
		rd, rb := testReceipt(e)
		if err := cat.RecordEntryForIdentity(ctx, bad, v, ident, e, rd, rb); !errors.Is(err, ErrForbidden) {
			t.Fatalf("auth %+v error = %v", bad, err)
		}
	}
	for _, handle := range []string{
		"tape-seg/00000001", "../host/path", "sha256-deadbeefdeadbeef", "seg-00000001seg",
		"short", strings.Repeat("a", 129), "has.dot.somewhere", "has/slash/somewhere",
	} {
		if ValidOpaqueHandle(handle) {
			t.Fatalf("invalid handle accepted: %q", handle)
		}
	}
	e := testEntry(1, "opaqueHandleTokenValid0001")
	recordTestEntry(t, cat, ident, e, v)
	if err := cat.RecordCoverage(ctx, testAuth(ident), Coverage{
		Identity: ident, FromTapeSeq: 1, ToTapeSeq: 1, ThroughHeadSequence: 1,
		ThroughHeadDigest: hex64('a'), StartReceiptDigest: e.EventReceiptDigest, EndReceiptDigest: e.EventReceiptDigest, Verified: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cat.LookupPage(ctx, Authz{ComputerID: "computer-1", OwnerID: "other", Capability: CapabilityRead}, ident, 0, 10, 1, hex64('a')); !errors.Is(err, ErrForbidden) {
		t.Fatalf("forbidden lookup = %v", err)
	}
	// Guest catalog file must not contain host path vocabulary or offsets.
	raw, err := os.ReadFile(cat.Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"tape-seg", "/artifacts", "seg-0000", "host_path"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("catalog contains host vocabulary %q", forbidden)
		}
	}
}

func TestLostCatalogRebuildIsVerifiedAndIdentical(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.db")
	cat, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ident := testIdentity("run-rebuild")
	v := &fakeVerifier{}
	var records []SignedRecord
	for i := 1; i <= 3; i++ {
		e := testEntry(i, fmt.Sprintf("opaqueHandleTokenRebuild%02d", i))
		recordTestEntry(t, cat, ident, e, v)
		rd, rb := testReceipt(e)
		records = append(records, SignedRecord{Identity: ident, Entry: e, ReceiptDigest: rd, ReceiptBytes: rb})
	}
	cov := Coverage{Identity: ident, FromTapeSeq: 1, ToTapeSeq: 3, ThroughHeadSequence: 3, ThroughHeadDigest: hex64('c'), StartReceiptDigest: testEntry(1, "").EventReceiptDigest, EndReceiptDigest: testEntry(3, "").EventReceiptDigest, Verified: true}
	if err := cat.RecordCoverage(ctx, testAuth(ident), cov); err != nil {
		t.Fatal(err)
	}
	before, err := cat.LookupPage(ctx, testAuth(ident), ident, 0, 10, 3, hex64('c'))
	if err != nil {
		t.Fatal(err)
	}
	// Simulate loss of the guest catalog index.
	if err := cat.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(path + suffix)
	}
	// Tampered rebuild is refused and installs nothing.
	tampered := append([]SignedRecord(nil), records...)
	tampered[1].ReceiptBytes = []byte("RECEIPT:ev-2:wrong")
	if rebuilt, err := Rebuild(ctx, path, v, tampered, []Coverage{cov}, true); err == nil || rebuilt != nil {
		t.Fatalf("tampered rebuild accepted: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed rebuild left a catalog at path")
	}
	rebuilt, err := Rebuild(ctx, path, v, records, []Coverage{cov}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer rebuilt.Close()
	if err := rebuilt.TapeCoverageStatus(ctx, ident.ComputerID, 3, hex64('c')); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("record-only rebuild claimed tape coverage: %v", err)
	}
	after, err := rebuilt.LookupPage(ctx, testAuth(ident), ident, 0, 10, 3, hex64('c'))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%+v", before) != fmt.Sprintf("%+v", after) {
		t.Fatalf("rebuilt catalog differs:\nbefore=%+v\nafter=%+v", before, after)
	}
	// Rebuild refuses to overwrite a live catalog.
	if _, err := Rebuild(ctx, path, v, records, []Coverage{cov}, false); err == nil {
		t.Fatal("rebuild overwrote a live catalog")
	}
}

func TestLookupPageIsBounded(t *testing.T) {
	ctx := context.Background()
	cat, err := Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cat.Close()
	ident := testIdentity("run-bounded")
	v := &fakeVerifier{}
	for i := 1; i <= 5; i++ {
		recordTestEntry(t, cat, ident, testEntry(i, fmt.Sprintf("opaqueHandleTokenBound%04d", i)), v)
	}
	if err := cat.RecordCoverage(ctx, testAuth(ident), Coverage{
		Identity: ident, FromTapeSeq: 1, ToTapeSeq: 5, ThroughHeadSequence: 5, ThroughHeadDigest: hex64('d'),
		StartReceiptDigest: testEntry(1, "").EventReceiptDigest, EndReceiptDigest: testEntry(5, "").EventReceiptDigest, Verified: true,
	}); err != nil {
		t.Fatal(err)
	}
	page, err := cat.LookupPage(ctx, testAuth(ident), ident, 0, 2, 5, hex64('d'))
	if err != nil || len(page.Entries) != 2 || !page.More || page.Entries[0].LogicalSeq != 1 || page.Entries[1].LogicalSeq != 2 {
		t.Fatalf("page = %+v err=%v", page, err)
	}
	// Limit is capped, never unbounded.
	if _, err := cat.LookupPage(ctx, testAuth(ident), ident, 0, 100000, 5, hex64('d')); err != nil {
		t.Fatal(err)
	}
	_ = time.Now
}

// A verified prefix must not expose staged future entries or claim a missing tail.
func TestHistoryReadStopsAtVerifiedHead(t *testing.T) {
	ctx := context.Background()
	cat, err := Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cat.Close()
	i := testIdentity("cutoff")
	auth := testAuth(i)
	e := testEntry(1, "")
	v := &fakeVerifier{}
	recordTestEntry(t, cat, i, e, v)
	future := testEntry(2, "")
	recordTestEntry(t, cat, i, future, v)
	cov := Coverage{Identity: i, FromTapeSeq: 1, ToTapeSeq: 1, ThroughHeadSequence: 2, ThroughHeadDigest: hex64('a'), StartReceiptDigest: e.EventReceiptDigest, EndReceiptDigest: e.EventReceiptDigest, Verified: true}
	if err := cat.RecordCoverage(ctx, auth, cov); err != nil {
		t.Fatal(err)
	}
	if err := cat.CoverageStatus(ctx, auth, i, 2, hex64('a')); !errors.Is(err, ErrIncomplete) {
		t.Errorf("missing tail accepted: %v", err)
	}
	page, err := cat.LookupPage(ctx, auth, i, 0, 1, 1, "")
	if err != nil || len(page.Entries) != 1 || page.More {
		t.Errorf("prefix leaks future page: count=%d more=%v err=%v", len(page.Entries), page.More, err)
	}
	if _, err := cat.EntryAt(ctx, auth, i, future.Ordinal, 1, ""); !errors.Is(err, ErrAbsent) {
		t.Errorf("future ordinal visible: %v", err)
	}
}

// Failure list for the verified batch/coverage producer seam:
//   - record a projection batch step without both signed pin receipts, even
//     when the batch yields no entries for a stream;
//   - accept a step that skips a sequence, breaks the previous-head lineage,
//     or conflicts with an already recorded step;
//   - mark coverage complete when the requested head is past coverage, the
//     requested digest differs, or a step is unreadable.
func TestRecordBatchRequiresVerifiedReceiptsAndExactLineage(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cat, err := Open(filepath.Join(dir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cat.Close()
	verifier := &recordingBatchVerifier{failEventID: ""}
	eventJSON := []byte("event-1")
	payloadJSON := []byte("payload-1")
	eventDigest := digest(eventJSON)
	payloadDigest := digest(payloadJSON)
	step := TapeStep{
		ComputerID: "computer-1", Sequence: 1, EventID: "ev-1", EventDigest: hex64('a'),
		PreviousHead: strings.Repeat("0", 64), EventKind: "projection_batch_recorded",
		PrivacyClass: "private", PayloadDigest: hex64('b'), EventHeadReceiptDigest: hex64('c'),
		EventPinReceiptDigest: eventDigest, PayloadPinReceiptDigest: payloadDigest, OpCount: 2,
	}
	if err := cat.RecordBatch(ctx, verifier, step, nil, nil, nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("empty batch without receipts accepted: %v", err)
	}
	// A batch with ops that yields no entries still requires and verifies both
	// signed pin receipts before recording coverage.
	if err := cat.RecordBatch(ctx, verifier, step, eventJSON, []byte("wrong"), nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("mismatched payload receipt accepted: %v", err)
	}
	if err := cat.RecordBatch(ctx, verifier, step, eventJSON, payloadJSON, nil); err != nil {
		t.Fatalf("verified empty-for-stream batch refused: %v", err)
	}
	if verifier.calls != 2 {
		t.Fatalf("verifier calls = %d, want 2 for the accepted batch", verifier.calls)
	}
	if err := cat.TapeCoverageStatus(ctx, "computer-1", 1, hex64('a')); err != nil {
		t.Fatalf("step 1 coverage: %v", err)
	}
	if err := cat.TapeCoverageStatus(ctx, "computer-1", 2, hex64('a')); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("missing tail accepted: %v", err)
	}
	if err := cat.TapeCoverageStatus(ctx, "computer-1", 1, hex64('f')); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("wrong head digest accepted: %v", err)
	}
	// A gap (step 3 without step 2) is refused.
	step3 := step
	step3.Sequence = 3
	step3.EventID = "ev-3"
	step3.EventDigest = hex64('d')
	step3.PreviousHead = hex64('e')
	step3.OpCount = 1
	if err := cat.RecordBatch(ctx, verifier, step3, eventJSON, payloadJSON, nil); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("gap step accepted: %v", err)
	}
	// Broken lineage at step 2 is refused.
	step2 := step
	step2.Sequence = 2
	step2.EventID = "ev-2"
	step2.EventDigest = hex64('d')
	step2.PreviousHead = hex64('9')
	step2.OpCount = 1
	if err := cat.RecordBatch(ctx, verifier, step2, eventJSON, payloadJSON, nil); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("broken lineage accepted: %v", err)
	}
	// Exact lineage step 2 is accepted; a conflicting replay is refused; an
	// unreadable step makes coverage refuse.
	step2.PreviousHead = step.EventDigest
	if err := cat.RecordBatch(ctx, verifier, step2, eventJSON, payloadJSON, nil); err != nil {
		t.Fatalf("contiguous step 2 refused: %v", err)
	}
	conflict := step2
	conflict.EventDigest = hex64('f')
	if err := cat.RecordBatch(ctx, verifier, conflict, eventJSON, payloadJSON, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting step accepted: %v", err)
	}
	if err := cat.TapeCoverageStatus(ctx, "computer-1", 2, step2.EventDigest); err != nil {
		t.Fatalf("contiguous lineage coverage: %v", err)
	}
	unreadable := step2
	unreadable.Sequence = 3
	unreadable.EventID = "ev-3"
	unreadable.EventDigest = hex64('e')
	unreadable.PreviousHead = step2.EventDigest
	unreadable.OpCount = 0
	unreadable.Unreadable = true
	if err := cat.RecordBatch(ctx, verifier, unreadable, eventJSON, payloadJSON, nil); err != nil {
		t.Fatalf("unreadable step record: %v", err)
	}
	if err := cat.TapeCoverageStatus(ctx, "computer-1", 3, unreadable.EventDigest); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("unreadable batch counted as complete: %v", err)
	}
}

type recordingBatchVerifier struct {
	failEventID string
	calls       int
}

func (v *recordingBatchVerifier) VerifyHistoryReceipt(_ context.Context, e Entry, receipt []byte) error {
	v.calls++
	if v.failEventID != "" && e.EventID == v.failEventID {
		return errors.New("bad signature")
	}
	if len(receipt) == 0 {
		return errors.New("empty receipt")
	}
	return nil
}

// A damaged or newer catalog must never be initialized as a fresh one.
func TestOpenRefusesUnknownCatalogBeforeMutation(t *testing.T) {
	for _, q := range []string{
		"UPDATE history_catalog_meta SET value='future' WHERE key='schema'",
		"UPDATE history_catalog_meta SET value='future' WHERE key='run_memory_schema'",
		"UPDATE history_catalog_meta SET value='future' WHERE key='run_record_schema'",
		"DELETE FROM history_catalog_meta WHERE key='schema'",
		"DROP TABLE history_catalog_meta",
	} {
		t.Run(q, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "catalog.db")
			c, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.db.Exec(q); err != nil {
				t.Fatal(err)
			}
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := Open(path); err == nil {
				got.Close()
				t.Error("accepted unknown or damaged catalog")
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if sha256.Sum256(before) != sha256.Sum256(after) {
				t.Error("catalog changed during refusal")
			}
		})
	}
}

func TestRebuildRefusesOrphanWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.db")
	if err := os.WriteFile(path+"-wal", []byte("orphan"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Rebuild(context.Background(), path, &fakeVerifier{}, nil, nil, true)
	if c != nil {
		c.Close()
	}
	if err == nil {
		t.Fatal("installed catalog over orphan WAL")
	}
}
