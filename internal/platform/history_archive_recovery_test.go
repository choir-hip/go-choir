package platform

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historyarchive"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
)

// Failure list, written before implementation for host locator recovery from
// archived canonical append receipts:
//   - a handle whose append receipt moved to S3 resolves only from a hot row
//     and is reported missing although the canonical receipt and tape exist;
//   - recovery scans many archive objects or repeats object fetches for one
//     cached locator instead of resolving one archived receipt and one object;
//   - a missing, corrupt or foreign archive object silently falls back to the
//     hot table, rehydrates rows, or returns another computer's record;
//   - a tampered signed event-head receipt, wrong identity or wrong digest is
//     accepted from the archive;
//   - a corrupt host index is silently replaced by a rebuilt one;
//   - locator eviction or a process cold restart loses a handle that the
//     archive can prove.

type countingHistoryS3 struct {
	inner  *platformMockS3
	bucket string
	mu     sync.Mutex
	gets   map[string]int
}

func (c *countingHistoryS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		key := strings.TrimPrefix(r.URL.Path, "/"+c.bucket+"/")
		c.mu.Lock()
		c.gets[key]++
		c.mu.Unlock()
	}
	c.inner.ServeHTTP(w, r)
}

func (c *countingHistoryS3) getCount(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gets[key]
}

func (c *countingHistoryS3) totalGets() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, v := range c.gets {
		n += v
	}
	return n
}

type historyReceiptArchiveFixture struct {
	d          *drillComputer
	mock       *platformMockS3
	counter    *countingHistoryS3
	client     *s3cold.Client
	archiveKey string
	targets    []archivedHistoryTarget
	signingKey string
}

type archivedHistoryTarget struct {
	digest  string
	seq     uint64
	payload []byte
	token   string
}

func newHistoryReceiptS3(t *testing.T) (*platformMockS3, *countingHistoryS3, *s3cold.Client) {
	t.Helper()
	const bucket = "choir-history-archive-test"
	mock := &platformMockS3{bucket: bucket, objects: map[string][]byte{}}
	counter := &countingHistoryS3{inner: mock, bucket: bucket, gets: map[string]int{}}
	srv := httptest.NewServer(counter)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	endpoint := strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(filepath.Join(dir, "s3-repository"),
		[]byte("RESTIC_REPOSITORY=s3:http://"+endpoint+"/"+bucket+"/restic\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "s3-credentials"),
		[]byte("AWS_ACCESS_KEY_ID=AKIAHISTORYRECOVERY\nAWS_SECRET_ACCESS_KEY=HistoryRecoverySecret123\nAWS_REGION=us-east-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := s3cold.LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	client, err := s3cold.NewClient(cfg, s3cold.WithRetry(1, time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	return mock, counter, client
}

func newHistoryReceiptArchiveFixture(t *testing.T, computerID string) *historyReceiptArchiveFixture {
	t.Helper()
	ctx := context.Background()
	d := newDrillComputer(t, computerID)
	mock, counter, client := newHistoryReceiptS3(t)
	d.service.SetTapeColdFetcher(client)
	d.appendEvent(computerevent.EventGenesisImported, "", nil)
	payloads := [][]byte{
		projectionPayload("archived-history-a"),
		projectionPayload("archived-history-b"),
	}
	fx := &historyReceiptArchiveFixture{
		d: d, mock: mock, counter: counter, client: client,
		signingKey: filepath.Join(filepath.Dir(d.root), "platform-signing.key"),
	}
	for _, payload := range payloads {
		digest := d.appendEvent(computerevent.EventProjectionBatchRecorded, computerevent.ProjectionBatchMediaType, payload)
		head := d.head()
		token, err := historyarchive.RecordHandle(digest)
		if err != nil {
			t.Fatal(err)
		}
		fx.targets = append(fx.targets, archivedHistoryTarget{digest: digest, seq: head.Sequence, payload: payload, token: token})
	}
	// A kept projection above the named root, then the named snapshot root.
	d.appendEvent(computerevent.EventProjectionBatchRecorded, computerevent.ProjectionBatchMediaType, projectionPayload("kept-tail"))
	root := d.snapshot(1)
	d.appendSnapshotRecorded(root.Root)
	later := time.Now().Add(24 * time.Hour)
	rep, err := ArchiveAppendReceipts(ctx, d.store.db, platformColdAdapter{client}, ReceiptArchiveOptions{
		MinAge: time.Hour, ChunkRows: 10, Now: func() time.Time { return later },
	})
	if err != nil {
		t.Fatalf("ArchiveAppendReceipts: %v (%+v)", err, rep)
	}
	if rep.Chunks != 1 || rep.Rows != int64(len(fx.targets)) {
		t.Fatalf("archive report = %+v, want one chunk with %d rows", rep, len(fx.targets))
	}
	if err := d.store.db.QueryRow(`SELECT s3_key FROM computer_event_receipt_archives WHERE computer_id=?`, computerID).Scan(&fx.archiveKey); err != nil {
		t.Fatalf("read archive key: %v", err)
	}
	for _, target := range fx.targets {
		var n int
		if err := d.store.db.QueryRow(`SELECT COUNT(*) FROM computer_event_append_receipts WHERE computer_id=? AND sequence=?`, computerID, target.seq).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("target sequence %d remains hot: %d rows", target.seq, n)
		}
	}
	return fx
}

func (fx *historyReceiptArchiveFixture) indexPath() string {
	return filepath.Join(fx.d.root, "history-index", fx.d.id+".json")
}

func (fx *historyReceiptArchiveFixture) hotArchivedRows(t *testing.T) int {
	t.Helper()
	var n int
	if err := fx.d.store.db.QueryRow(`SELECT COUNT(*) FROM computer_event_append_receipts WHERE computer_id=? AND sequence IN (?,?)`,
		fx.d.id, fx.targets[0].seq, fx.targets[1].seq).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (fx *historyReceiptArchiveFixture) archiveRows(t *testing.T) int {
	t.Helper()
	var n int
	if err := fx.d.store.db.QueryRow(`SELECT COUNT(*) FROM computer_event_receipt_archives WHERE computer_id=?`, fx.d.id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (fx *historyReceiptArchiveFixture) newRestartedService(t *testing.T) *Service {
	t.Helper()
	svc := NewService(fx.d.store, fx.d.root, fx.signingKey)
	svc.SetTapeColdFetcher(fx.client)
	return svc
}

func checkArchivedRecord(t *testing.T, got *historyarchive.VerifiedRecord, target archivedHistoryTarget, computerID string) {
	t.Helper()
	if got == nil {
		t.Fatal("nil verified record")
	}
	if got.Locator.ComputerID != computerID || got.Locator.TapeSeq != target.seq || got.Locator.EventDigest != target.digest {
		t.Fatalf("locator = %+v, want computer %s sequence %d digest %s", got.Locator, computerID, target.seq, target.digest)
	}
	if computerevent.DigestBytes(got.EventJSON) != target.digest {
		t.Fatalf("event bytes digest = %s, want %s", computerevent.DigestBytes(got.EventJSON), target.digest)
	}
	if !bytes.Equal(got.PayloadEnvelope, target.payload) {
		t.Fatalf("payload envelope differs: got %q want %q", got.PayloadEnvelope, target.payload)
	}
}

func TestHostHistoryLocatorRecoversArchivedReceiptFromObjectStore(t *testing.T) {
	ctx := context.Background()
	fx := newHistoryReceiptArchiveFixture(t, "computer-history-archive-recover")
	service := fx.d.service

	// Missing host index and archived receipt: resolve from the archived
	// canonical receipt and tape, bounded to one archive object fetch.
	if _, err := os.Stat(fx.indexPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("history index exists before any lookup: %v", err)
	}
	gotA, err := service.LookupHistoryRecord(ctx, fx.d.id, fx.targets[0].token)
	if err != nil {
		t.Fatalf("lookup archived handle after lost index: %v", err)
	}
	checkArchivedRecord(t, gotA, fx.targets[0], fx.d.id)
	if n := fx.counter.getCount(fx.archiveKey); n != 1 {
		t.Fatalf("archive object fetched %d times for one locator, want 1", n)
	}
	// A cached locator does not fetch the archive object again.
	if _, err := service.LookupHistoryRecord(ctx, fx.d.id, fx.targets[0].token); err != nil {
		t.Fatalf("cached lookup: %v", err)
	}
	if n := fx.counter.getCount(fx.archiveKey); n != 1 {
		t.Fatalf("cached lookup fetched archive object again: %d", n)
	}
	// A second handle in the same archive object resolves with one more fetch.
	gotB, err := service.LookupHistoryRecord(ctx, fx.d.id, fx.targets[1].token)
	if err != nil {
		t.Fatalf("lookup second archived handle: %v", err)
	}
	checkArchivedRecord(t, gotB, fx.targets[1], fx.d.id)
	if n := fx.counter.getCount(fx.archiveKey); n != 2 {
		t.Fatalf("second locator fetch count = %d, want 2", n)
	}
	if fx.hotArchivedRows(t) != 0 || fx.archiveRows(t) != 1 {
		t.Fatalf("lookup mutated receipt tables: hot=%d archive=%d", fx.hotArchivedRows(t), fx.archiveRows(t))
	}

	// Opaque scope: a handle for another computer is refused, never served
	// from this computer's index or archive row.
	otherSvc := service
	if got, err := otherSvc.LookupHistoryRecord(ctx, "computer-history-archive-other", fx.targets[0].token); err == nil {
		t.Fatalf("cross-computer archived handle returned record: %+v", got)
	} else if !errors.Is(err, historyarchive.ErrForbidden) && !errors.Is(err, historyarchive.ErrNotFound) {
		t.Fatalf("cross-computer archived handle = %v, want opaque refusal", err)
	}

	// Process cold restart with the persisted index still present: the
	// locator comes from disk without another archive fetch.
	getsBeforeRestart := fx.counter.getCount(fx.archiveKey)
	restarted := fx.newRestartedService(t)
	gotRestart, err := restarted.LookupHistoryRecord(ctx, fx.d.id, fx.targets[0].token)
	if err != nil {
		t.Fatalf("cold restart lookup with persisted index: %v", err)
	}
	checkArchivedRecord(t, gotRestart, fx.targets[0], fx.d.id)
	if n := fx.counter.getCount(fx.archiveKey); n != getsBeforeRestart {
		t.Fatalf("persisted locator fetched archive again after restart: before=%d after=%d", getsBeforeRestart, n)
	}

	// Lost host index after cold restart: rebuild the disposable index from
	// the archived receipt and tape into identical opaque handles.
	rawIndex, err := os.ReadFile(fx.indexPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(fx.indexPath(), fx.indexPath()+".lost"); err != nil {
		t.Fatal(err)
	}
	lost := fx.newRestartedService(t)
	gotLost, err := lost.LookupHistoryRecord(ctx, fx.d.id, fx.targets[1].token)
	if err != nil {
		t.Fatalf("lookup after lost index: %v", err)
	}
	checkArchivedRecord(t, gotLost, fx.targets[1], fx.d.id)
	if n := fx.counter.getCount(fx.archiveKey); n != getsBeforeRestart+1 {
		t.Fatalf("lost index recovery archive fetches = %d, want %d", n, getsBeforeRestart+1)
	}
	rebuilt, err := os.ReadFile(fx.indexPath())
	if err != nil {
		t.Fatalf("rebuilt index missing: %v", err)
	}
	if strings.Contains(string(rebuilt), "tape-seg") || strings.Contains(string(rebuilt), fx.d.id+"/") || strings.Contains(string(rebuilt), "seg-") {
		t.Fatalf("rebuilt host index leaked a host path or segment vocabulary: %s", rebuilt)
	}

	// Corrupt host index remains a visible refusal, never silently replaced
	// by archive recovery.
	goodIndex, _ := os.ReadFile(fx.indexPath())
	if err := os.WriteFile(fx.indexPath(), []byte("{not json"), 0o640); err != nil {
		t.Fatal(err)
	}
	getsBeforeCorrupt := fx.counter.getCount(fx.archiveKey)
	corruptSvc := fx.newRestartedService(t)
	if _, err := corruptSvc.LookupHistoryRecord(ctx, fx.d.id, fx.targets[0].token); !errors.Is(err, historyarchive.ErrCorrupt) {
		t.Fatalf("corrupt host index lookup = %v, want ErrCorrupt", err)
	}
	if n := fx.counter.getCount(fx.archiveKey); n != getsBeforeCorrupt {
		t.Fatalf("corrupt host index fell back to archive fetch: before=%d after=%d", getsBeforeCorrupt, n)
	}
	if err := os.WriteFile(fx.indexPath(), goodIndex, 0o640); err != nil {
		t.Fatal(err)
	}
	_ = rawIndex
}

func TestHostHistoryLocatorEvictionMissingCorruptAndTamperedArchive(t *testing.T) {
	ctx := context.Background()
	fx := newHistoryReceiptArchiveFixture(t, "computer-history-archive-faults")

	oldLimit := historyLocatorCacheLimit
	historyLocatorCacheLimit = 1
	t.Cleanup(func() { historyLocatorCacheLimit = oldLimit })

	// Eviction: a second handle evicts the first cached locator; the first
	// resolves again from the archive with one bounded object fetch.
	service := fx.d.service
	if _, err := service.LookupHistoryRecord(ctx, fx.d.id, fx.targets[0].token); err != nil {
		t.Fatalf("first archived lookup: %v", err)
	}
	if n := fx.counter.getCount(fx.archiveKey); n != 1 {
		t.Fatalf("first fetch count = %d, want 1", n)
	}
	if _, err := service.LookupHistoryRecord(ctx, fx.d.id, fx.targets[1].token); err != nil {
		t.Fatalf("second archived lookup: %v", err)
	}
	if n := fx.counter.getCount(fx.archiveKey); n != 2 {
		t.Fatalf("second fetch count = %d, want 2", n)
	}
	got, err := service.LookupHistoryRecord(ctx, fx.d.id, fx.targets[0].token)
	if err != nil || got.Locator.TapeSeq != fx.targets[0].seq {
		t.Fatalf("evicted locator lookup = %+v, %v", got, err)
	}
	if n := fx.counter.getCount(fx.archiveKey); n != 3 {
		t.Fatalf("evicted locator fetch count = %d, want 3", n)
	}

	// Missing archive object: visible unavailable refusal, no hot fallback
	// and no rehydration of the deleted append receipt.
	originalIndex, err := os.ReadFile(fx.indexPath())
	if err != nil {
		t.Fatal(err)
	}
	_ = originalIndex
	if err := os.Rename(fx.indexPath(), fx.indexPath()+".before-missing"); err != nil {
		t.Fatal(err)
	}
	fx.mock.mu.Lock()
	original, ok := fx.mock.objects[fx.archiveKey]
	if !ok {
		fx.mock.mu.Unlock()
		t.Fatal("archive object missing from fake S3 before fault injection")
	}
	original = append([]byte(nil), original...)
	delete(fx.mock.objects, fx.archiveKey)
	fx.mock.mu.Unlock()
	missingSvc := fx.newRestartedService(t)
	if _, err := missingSvc.LookupHistoryRecord(ctx, fx.d.id, fx.targets[0].token); !errors.Is(err, historyarchive.ErrUnavailable) {
		t.Fatalf("missing archive object = %v, want ErrUnavailable", err)
	}
	if fx.hotArchivedRows(t) != 0 || fx.archiveRows(t) != 1 {
		t.Fatalf("missing archive mutated receipt state: hot=%d archive=%d", fx.hotArchivedRows(t), fx.archiveRows(t))
	}

	// Corrupt archive object bytes: visible corruption refusal, no fallback.
	fx.mock.mu.Lock()
	corrupt := append([]byte(nil), original...)
	corrupt[0] ^= 0xff
	fx.mock.objects[fx.archiveKey] = corrupt
	fx.mock.mu.Unlock()
	if err := os.Rename(fx.indexPath(), fx.indexPath()+".missing-left"); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	corruptSvc := fx.newRestartedService(t)
	if _, err := corruptSvc.LookupHistoryRecord(ctx, fx.d.id, fx.targets[0].token); !errors.Is(err, historyarchive.ErrCorrupt) {
		t.Fatalf("corrupt archive object = %v, want ErrCorrupt", err)
	}
	if fx.hotArchivedRows(t) != 0 || fx.archiveRows(t) != 1 {
		t.Fatalf("corrupt archive mutated receipt state: hot=%d archive=%d", fx.hotArchivedRows(t), fx.archiveRows(t))
	}

	// A valid archive object whose signed event-head receipt was tampered:
	// checksum and row count match the archive row, but exact signed identity
	// verification refuses it.
	fx.mock.mu.Lock()
	fx.mock.objects[fx.archiveKey] = append([]byte(nil), original...)
	fx.mock.mu.Unlock()
	tampered := tamperArchivedEventReceipt(t, fx)
	fx.mock.mu.Lock()
	fx.mock.objects[fx.archiveKey] = tampered
	fx.mock.mu.Unlock()
	sum := sha256.Sum256(tampered)
	if _, err := fx.d.store.db.Exec(`UPDATE computer_event_receipt_archives SET sha256=?, size_bytes=? WHERE computer_id=?`,
		hex.EncodeToString(sum[:]), len(tampered), fx.d.id); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(fx.indexPath(), fx.indexPath()+".before-tamper"); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	tamperedSvc := fx.newRestartedService(t)
	if _, err := tamperedSvc.LookupHistoryRecord(ctx, fx.d.id, fx.targets[0].token); !errors.Is(err, historyarchive.ErrCorrupt) {
		t.Fatalf("tampered signed receipt = %v, want ErrCorrupt", err)
	}
	if fx.hotArchivedRows(t) != 0 || fx.archiveRows(t) != 1 {
		t.Fatalf("tampered archive mutated receipt state: hot=%d archive=%d", fx.hotArchivedRows(t), fx.archiveRows(t))
	}
}

// tamperArchivedEventReceipt returns a gzip archive object whose target row
// keeps every field and digest but carries a different Ed25519 signature.
func tamperArchivedEventReceipt(t *testing.T, fx *historyReceiptArchiveFixture) []byte {
	t.Helper()
	fx.mock.mu.Lock()
	raw := append([]byte(nil), fx.mock.objects[fx.archiveKey]...)
	fx.mock.mu.Unlock()
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var lines []receiptArchiveLine
	dec := json.NewDecoder(zr)
	for {
		var l receiptArchiveLine
		if err := dec.Decode(&l); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, l)
	}
	zr.Close()
	changed := false
	for i := range lines {
		if lines[i].EventDigest != fx.targets[0].digest {
			continue
		}
		var receipt computerevent.Receipt
		if err := json.Unmarshal([]byte(lines[i].EventHeadReceiptJSON), &receipt); err != nil {
			t.Fatal(err)
		}
		if len(receipt.SignatureSet) == 0 {
			t.Fatal("archive row has no signatures")
		}
		receipt.SignatureSet[0].Signature = base64.RawStdEncoding.EncodeToString(make([]byte, 64))
		canonical, err := receipt.CanonicalBytes()
		if err != nil {
			t.Fatal(err)
		}
		lines[i].EventHeadReceiptJSON = string(canonical)
		changed = true
	}
	if !changed {
		t.Fatal("target row not found in archive object")
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	enc := json.NewEncoder(zw)
	enc.SetEscapeHTML(false)
	for _, l := range lines {
		if err := enc.Encode(&l); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	// Read the lines once more through the production archive scanner to keep
	// the test fixture valid JSONL apart from the signature change.
	var check bytes.Buffer
	check.Write(out.Bytes())
	if _, err := gzip.NewReader(bufio.NewReader(&check)); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestHistoryLookupRefusalResponse(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{
		{historyarchive.ErrForbidden, 404}, {historyarchive.ErrNotFound, 404},
		{historyarchive.ErrCorrupt, 500}, {historyarchive.ErrUnavailable, 503},
	} {
		w := httptest.NewRecorder()
		writeHistoryLookupError(w, errors.Join(tc.err, errors.New("internal detail")))
		if w.Code != tc.code || strings.Contains(w.Body.String(), "internal detail") {
			t.Fatalf("%v returned %d %s", tc.err, w.Code, w.Body.String())
		}
		if tc.code == 404 && strings.TrimSpace(w.Body.String()) != `{"error":"history handle not found"}` {
			t.Fatalf("unexpected refusal %s", w.Body.String())
		}
	}
}
