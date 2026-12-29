package platform

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/historyarchive"
)

// Failure list, written before implementation for archived-receipt checksum:
//   - compute the archive object's checksum by reading the whole object into one
//     heap allocation (os.ReadFile) instead of streaming exact bytes;
//   - accept a file whose byte count differs from the archive row (short or
//     extra trailing bytes) or whose digest differs;
//   - report a cancellation as corruption or unavailable, or keep hashing /
//     scanning rows after the context is cancelled;
//   - mutate hot receipt rows or fetch again while checking a local file.

type cancelAfterNReader struct {
	data   []byte
	offset int
	cancel context.CancelFunc
	after  int
}

func (r *cancelAfterNReader) Read(p []byte) (int, error) {
	if r.offset >= len(r.data) {
		return 0, io.EOF
	}
	n := len(p)
	if n > len(r.data)-r.offset {
		n = len(r.data) - r.offset
	}
	copy(p, r.data[r.offset:r.offset+n])
	r.offset += n
	if r.offset >= r.after {
		r.cancel()
	}
	return n, nil
}

func TestStreamReceiptObjectSHA256ValidatesExactBytesAndCancels(t *testing.T) {
	ctx := context.Background()
	payload := bytes.Repeat([]byte("choir-archive-row\n"), 1024)
	sum := sha256.Sum256(payload)
	wantDigest := hex.EncodeToString(sum[:])
	buf := make([]byte, 4096)
	n, digest, err := streamReceiptObjectSHA256(ctx, bytes.NewReader(payload), int64(len(payload)), buf)
	if err != nil {
		t.Fatalf("stream exact bytes: %v", err)
	}
	if n != int64(len(payload)) || digest != wantDigest {
		t.Fatalf("stream = %d/%s, want %d/%s", n, digest, len(payload), wantDigest)
	}
	if len(buf) != 4096 || cap(buf) != 4096 {
		// The buffer is caller-owned; no whole-object allocation is made here.
		t.Fatalf("buffer changed size: len=%d cap=%d", len(buf), cap(buf))
	}

	// Cancellation before the stream starts is returned as the context error.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := streamReceiptObjectSHA256(canceled, bytes.NewReader(payload), int64(len(payload)), buf); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled stream = %v, want context.Canceled", err)
	}

	// Cancellation after the first chunk stops the stream before it reads the
	// whole object, and the error is cancellation (not corruption).
	mid, midCancel := context.WithCancel(ctx)
	reader := &cancelAfterNReader{data: payload, cancel: midCancel, after: 4096}
	gotN, _, err := streamReceiptObjectSHA256(mid, reader, int64(len(payload)), buf)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("mid-stream cancellation = %v, want context.Canceled", err)
	}
	if gotN >= int64(len(payload)) || reader.offset >= len(payload) {
		t.Fatalf("stream kept reading after cancellation: read=%d offset=%d total=%d", gotN, reader.offset, len(payload))
	}
}

func TestVerifyArchivedReceiptFileExactDigestAndSize(t *testing.T) {
	dir := t.TempDir()
	payload := bytes.Repeat([]byte("archived-receipt-row\n"), 8192)
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	path := filepath.Join(dir, "archive.jsonl.gz")
	if err := os.WriteFile(path, payload, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := verifyArchivedReceiptFile(context.Background(), path, int64(len(payload)), digest); err != nil {
		t.Fatalf("exact archive file refused: %v", err)
	}
	// Wrong digest, short file, extra trailing byte and missing file are
	// distinct refusals.
	if err := verifyArchivedReceiptFile(context.Background(), path, int64(len(payload)), strings.Repeat("0", 64)); !errors.Is(err, historyarchive.ErrCorrupt) {
		t.Fatalf("wrong digest = %v, want corrupt", err)
	}
	if err := verifyArchivedReceiptFile(context.Background(), path, int64(len(payload)-1), digest); !errors.Is(err, historyarchive.ErrCorrupt) {
		t.Fatalf("short expected size = %v, want corrupt", err)
	}
	if err := verifyArchivedReceiptFile(context.Background(), path, int64(len(payload)+1), digest); !errors.Is(err, historyarchive.ErrCorrupt) {
		t.Fatalf("long expected size = %v, want corrupt", err)
	}
	extra := append(append([]byte(nil), payload...), 'X')
	if err := os.WriteFile(path, extra, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := verifyArchivedReceiptFile(context.Background(), path, int64(len(payload)), digest); !errors.Is(err, historyarchive.ErrCorrupt) {
		t.Fatalf("trailing byte = %v, want corrupt", err)
	}
	if err := verifyArchivedReceiptFile(context.Background(), filepath.Join(dir, "missing"), int64(len(payload)), digest); !errors.Is(err, historyarchive.ErrUnavailable) {
		t.Fatalf("missing file = %v, want unavailable", err)
	}
	// Cancellation is the context error, not corrupt/unavailable.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := verifyArchivedReceiptFile(canceled, path, int64(len(extra)), hex.EncodeToString(func() []byte { h := sha256.Sum256(extra); return h[:] }())); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled verify = %v, want context.Canceled", err)
	}
}

func TestScanReceiptArchiveObjectContextCancelsMidScan(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.jsonl.gz")
	archive := receiptArchiveRow{
		computerID: "computer-scan", minSeq: 1, maxSeq: 2, rowCount: 2,
		s3Key: "receipts/computer-scan/seq-1-2.jsonl.gz", sha256: strings.Repeat("a", 64),
	}
	rows := []receiptArchiveLine{
		{ComputerID: archive.computerID, IdempotencyKey: "k1", RequestCommitment: "rc1", Sequence: 1, EventKind: receiptArchiveKind, EventDigest: strings.Repeat("1", 64), EventPinReceiptDigest: strings.Repeat("2", 64), EventHeadReceiptID: "head-1", EventHeadReceiptJSON: "{}", CreatedAt: "2026-12-27T12:00:00Z"},
		{ComputerID: archive.computerID, IdempotencyKey: "k2", RequestCommitment: "rc2", Sequence: 2, EventKind: receiptArchiveKind, EventDigest: strings.Repeat("3", 64), EventPinReceiptDigest: strings.Repeat("4", 64), EventHeadReceiptID: "head-2", EventHeadReceiptJSON: "{}", CreatedAt: "2026-12-27T12:00:01Z"},
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	enc := json.NewEncoder(zw)
	enc.SetEscapeHTML(false)
	for _, row := range rows {
		if err := enc.Encode(&row); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o640); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	visited := 0
	_, err := scanReceiptArchiveObjectContext(ctx, path, archive, func(l receiptArchiveLine) error {
		visited++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("mid-scan cancellation = %v, want context.Canceled", err)
	}
	if visited != 1 {
		t.Fatalf("scan visited %d rows after cancellation, want 1", visited)
	}
	// Whole scan still validates both rows when not cancelled.
	if n, err := scanReceiptArchiveObjectContext(context.Background(), path, archive, nil); err != nil || n != 2 {
		t.Fatalf("complete scan = %d, %v; want 2, nil", n, err)
	}
}

func TestArchivedReceiptLookupHonorsCanceledContext(t *testing.T) {
	fx := newHistoryReceiptArchiveFixture(t, "computer-history-stream-cancel")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fx.d.service.LookupHistoryRecord(ctx, fx.d.id, fx.targets[0].token); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled archived lookup = %v, want context.Canceled", err)
	}
	if n := fx.counter.getCount(fx.archiveKey); n != 0 {
		t.Fatalf("canceled lookup fetched archive %d times, want 0", n)
	}
	if fx.hotArchivedRows(t) != 0 || fx.archiveRows(t) != 1 {
		t.Fatalf("canceled lookup mutated receipt state: hot=%d archive=%d", fx.hotArchivedRows(t), fx.archiveRows(t))
	}
	// The same handle resolves when the context is live.
	if _, err := fx.d.service.LookupHistoryRecord(context.Background(), fx.d.id, fx.targets[0].token); err != nil {
		t.Fatalf("live lookup after canceled one: %v", err)
	}
}
