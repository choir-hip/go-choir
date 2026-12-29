package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"crypto/ed25519"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historyarchive"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

// cachedHistoryIndex is one computer's disposable host index plus the file
// stamp it was loaded from. A missing file is rebuilt on demand from the
// canonical append receipt and tape; a corrupt existing file is a visible
// refusal, never silently replaced.
type cachedHistoryIndex struct {
	index   *historyarchive.Index
	exists  bool
	size    int64
	modTime time.Time
}

// historyLocatorCacheLimit bounds how many lazy host locators the in-memory
// disposable index retains per computer. The opaque handle deterministically
// resolves any older handle again from the canonical append receipt and tape,
// so retention never grows with the length of a caught-up history. A variable
// only so a focused test can exercise the eviction path at a small bound.
var historyLocatorCacheLimit = 128

// historyIndexSlotLimit bounds the number of computers whose disposable index
// cache is retained at once (least recently used computer slots are evicted;
// a later lookup reloads from the file or resolves from the append receipt).
const historyIndexSlotLimit = 256

func historyIndexSecret(s *SigningKey) ([]byte, error) {
	if s == nil || len(s.Private) != ed25519.PrivateKeySize {
		return nil, errors.New("history archive: platform signing key is unavailable")
	}
	sum := sha256.Sum256(append([]byte("choir.host-history-index.v1\x00"), s.Private.Seed()...))
	return sum[:], nil
}

func (s *Service) historyIndexPath(computerID string) (string, error) {
	if s == nil || strings.TrimSpace(s.artifactsRoot) == "" {
		return "", errors.New("history archive: artifacts root is unavailable")
	}
	if !receiptArchiveSafeComputerID.MatchString(computerID) {
		return "", historyarchive.ErrNotFound
	}
	return filepath.Join(filepath.Clean(s.artifactsRoot), "history-index", computerID+".json"), nil
}

// historyIndexFor loads the computer's disposable index, or starts an empty
// one when its file is missing. A corrupt file returns its error.
func (s *Service) historyIndexFor(computerID string) (*cachedHistoryIndex, string, error) {
	path, err := s.historyIndexPath(computerID)
	if err != nil {
		return nil, "", err
	}
	secret, err := historyIndexSecret(s.signingKey)
	if err != nil {
		return nil, "", err
	}
	info, statErr := os.Stat(path)
	if errors.Is(statErr, os.ErrNotExist) {
		ix, nerr := historyarchive.NewBoundedIndex(secret, historyLocatorCacheLimit)
		if nerr != nil {
			return nil, "", nerr
		}
		return &cachedHistoryIndex{index: ix, exists: false}, path, nil
	}
	if statErr != nil {
		return nil, "", statErr
	}
	if info.IsDir() {
		return nil, "", historyarchive.ErrCorrupt
	}
	ix, lerr := historyarchive.LoadBoundedIndex(path, secret, historyLocatorCacheLimit)
	if lerr != nil {
		return nil, "", fmt.Errorf("%w: %v", historyarchive.ErrCorrupt, lerr)
	}
	return &cachedHistoryIndex{index: ix, exists: true, size: info.Size(), modTime: info.ModTime()}, path, nil
}

func historyIndexFileMatches(cached *cachedHistoryIndex, path string) bool {
	if cached == nil || !cached.exists {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Size() == cached.size && info.ModTime().Equal(cached.modTime)
}

// Only cache membership uses the service lock. File loading and first
// publication serialize per computer. Index entries have their own lock.
type historyIndexSlot struct {
	mu     sync.Mutex
	cached *cachedHistoryIndex
}

func (s *Service) historySlot(id string) *historyIndexSlot {
	s.historyIndexMu.Lock()
	defer s.historyIndexMu.Unlock()
	if s.historyIndexes == nil {
		s.historyIndexes = make(map[string]*historyIndexSlot)
	}
	if slot := s.historyIndexes[id]; slot != nil {
		for i, existing := range s.historySlotOrder {
			if existing == id {
				s.historySlotOrder = append(s.historySlotOrder[:i], s.historySlotOrder[i+1:]...)
				break
			}
		}
		s.historySlotOrder = append(s.historySlotOrder, id)
		return slot
	}
	for len(s.historySlotOrder) >= historyIndexSlotLimit {
		evict := s.historySlotOrder[0]
		s.historySlotOrder = s.historySlotOrder[1:]
		delete(s.historyIndexes, evict)
	}
	slot := &historyIndexSlot{}
	s.historyIndexes[id] = slot
	s.historySlotOrder = append(s.historySlotOrder, id)
	return slot
}

func (slot *historyIndexSlot) load(s *Service, id, path string) (*historyarchive.Index, error) {
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if c := slot.cached; c != nil {
		if c.exists && historyIndexFileMatches(c, path) {
			return c.index, nil
		}
		if !c.exists {
			if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
				return c.index, nil
			} else if err != nil {
				return nil, err
			}
		}
	}
	c, _, err := s.historyIndexFor(id)
	if err != nil {
		return nil, err
	}
	slot.cached = c
	return c.index, nil
}

func (slot *historyIndexSlot) persistFirst(ix *historyarchive.Index, path string) error {
	slot.mu.Lock()
	defer slot.mu.Unlock()
	c := slot.cached
	if c.index != ix || c.exists {
		return nil
	}
	if err := ix.Save(path); err != nil {
		return fmt.Errorf("%w: save history index: %v", historyarchive.ErrUnavailable, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	c.exists, c.size, c.modTime = true, info.Size(), info.ModTime()
	return nil
}

// LookupHistoryRecord is the host side of the authorized opaque history
// transport. The guest presents one opaque handle and its computer id; the
// host resolves only that handle to a locator, reads the hot or cold sealed
// tape artifacts through the one tape reader, verifies the signed pin receipts
// with the platform key, and returns the still-encrypted payload. The host
// never sees a logical identity or decrypts the private envelope.
func (s *Service) LookupHistoryRecord(ctx context.Context, computerID, token string) (*historyarchive.VerifiedRecord, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if s == nil || s.store == nil || s.store.db == nil || s.signingKey == nil {
		return nil, historyarchive.ErrUnavailable
	}
	computerID = strings.TrimSpace(computerID)
	if computerID == "" || !historycatalog.ValidOpaqueHandle(token) {
		return nil, historyarchive.ErrNotFound
	}
	keys := s.ControlKeyResolver()
	if keys == nil {
		return nil, historyarchive.ErrUnavailable
	}
	path, err := s.historyIndexPath(computerID)
	if err != nil {
		return nil, err
	}
	slot := s.historySlot(computerID)
	ix, err := slot.load(s, computerID, path)
	if err != nil {
		return nil, err
	}
	if _, err = ix.LookupLocator(token, computerID); errors.Is(err, historyarchive.ErrNotFound) {
		// Resolve against the receipt store and tape outside both cache locks.
		loc, lerr := s.resolveHistoryLocator(ctx, computerID, token)
		if lerr != nil {
			return nil, lerr
		}
		if err := ix.AddLocator(computerID, token, loc); err != nil {
			return nil, err
		}
		if err := slot.persistFirst(ix, path); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	archive, aerr := historyarchive.NewArchive(s.tapeReader(), ix, keys)
	if aerr != nil {
		return nil, aerr
	}
	return archive.Lookup(ctx, computerID, token)
}

func (s *Service) resolveHistoryLocator(ctx context.Context, computerID, token string) (historyarchive.Locator, error) {
	digest, ok := historyarchive.RecordDigestFromHandle(token)
	if !ok {
		return historyarchive.Locator{}, historyarchive.ErrNotFound
	}
	row, rawReceipt, err := scanExpandedAppendReceipt(s.store.db.QueryRowContext(ctx, `SELECT `+appendReceiptRowColumns+` FROM computer_event_append_receipts WHERE computer_id=? AND event_digest=?`, computerID, digest))
	if err == nil {
		return s.verifyHistoryLocator(ctx, computerID, digest, row, rawReceipt, nil, nil)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return historyarchive.Locator{}, fmt.Errorf("%w: append receipt: %v", historyarchive.ErrUnavailable, err)
	}
	var ownerComputer string
	otherErr := s.store.db.QueryRowContext(ctx, `SELECT computer_id FROM computer_event_append_receipts WHERE event_digest=? LIMIT 1`, digest).Scan(&ownerComputer)
	if otherErr == nil && ownerComputer != computerID {
		return historyarchive.Locator{}, historyarchive.ErrForbidden
	}
	if otherErr != nil && !errors.Is(otherErr, sql.ErrNoRows) {
		return historyarchive.Locator{}, fmt.Errorf("%w: append receipt scope: %v", historyarchive.ErrUnavailable, otherErr)
	}
	// No hot append receipt: the canonical receipt may have been archived to
	// S3 by receipt_archive.go. Read the sealed event to learn its sequence,
	// find the one archive span that covers it, fetch that one object with its
	// recorded SHA-256/size and verify the exact archived row, its signed event
	// head receipt and both pin receipts. Nothing is rehydrated or written to
	// the hot table, and a missing or corrupt archive is a visible refusal.
	tape := s.tapeReader()
	eventJSON, _, rerr := tape.Read(computerID, tapestore.NSEvent, digest)
	if rerr != nil {
		switch {
		case errors.Is(rerr, tapestore.ErrNotFound):
			return historyarchive.Locator{}, historyarchive.ErrNotFound
		case errors.Is(rerr, tapestore.ErrColdStoreUnavailable):
			return historyarchive.Locator{}, fmt.Errorf("%w: event: %v", historyarchive.ErrUnavailable, rerr)
		case errors.Is(rerr, tapestore.ErrCorrupt), errors.Is(rerr, tapestore.ErrDigestMismatch), errors.Is(rerr, tapestore.ErrUnsupportedVersion):
			return historyarchive.Locator{}, fmt.Errorf("%w: event: %v", historyarchive.ErrCorrupt, rerr)
		default:
			return historyarchive.Locator{}, fmt.Errorf("%w: event: %v", historyarchive.ErrUnavailable, rerr)
		}
	}
	if computerevent.DigestBytes(eventJSON) != digest {
		return historyarchive.Locator{}, historyarchive.ErrCorrupt
	}
	event, derr := computerevent.DecodeHistoricEvent(eventJSON)
	if derr != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: decode event: %v", historyarchive.ErrCorrupt, derr)
	}
	if event.ComputerID != computerID {
		return historyarchive.Locator{}, historyarchive.ErrForbidden
	}
	span, found, serr := s.archivedReceiptSpan(ctx, computerID, event.Sequence)
	if serr != nil {
		return historyarchive.Locator{}, serr
	}
	if !found {
		return historyarchive.Locator{}, historyarchive.ErrNotFound
	}
	row, rawReceipt, ferr := s.fetchArchivedAppendReceipt(ctx, computerID, digest, event.Sequence, span)
	if ferr != nil {
		return historyarchive.Locator{}, ferr
	}
	return s.verifyHistoryLocator(ctx, computerID, digest, row, rawReceipt, eventJSON, &event)
}

// archivedReceiptSpan is the one computer_event_receipt_archives row covering
// a sequence: the object key and the exact SHA-256/size/row count it was
// uploaded and committed with.
type archivedReceiptSpan struct {
	minSeq, maxSeq      int64
	rowCount, sizeBytes int64
	s3Key, sha256       string
}

func (s *Service) archivedReceiptSpan(ctx context.Context, computerID string, sequence uint64) (archivedReceiptSpan, bool, error) {
	if sequence > uint64(^uint64(0)>>1) {
		return archivedReceiptSpan{}, false, historyarchive.ErrCorrupt
	}
	seq := int64(sequence)
	rows, err := s.store.db.QueryContext(ctx, `SELECT min_seq, max_seq, row_count, s3_key, sha256, size_bytes
		FROM computer_event_receipt_archives
		WHERE computer_id=? AND min_seq<=? AND max_seq>=?
		ORDER BY min_seq DESC, max_seq DESC LIMIT 2`, computerID, seq, seq)
	if err != nil {
		return archivedReceiptSpan{}, false, fmt.Errorf("%w: receipt archive metadata: %v", historyarchive.ErrUnavailable, err)
	}
	defer rows.Close()
	var out archivedReceiptSpan
	n := 0
	for rows.Next() {
		var span archivedReceiptSpan
		if err := rows.Scan(&span.minSeq, &span.maxSeq, &span.rowCount, &span.s3Key, &span.sha256, &span.sizeBytes); err != nil {
			return archivedReceiptSpan{}, false, fmt.Errorf("%w: receipt archive metadata: %v", historyarchive.ErrUnavailable, err)
		}
		n++
		if n > 1 {
			return archivedReceiptSpan{}, false, fmt.Errorf("%w: conflicting receipt archive spans cover sequence %d", historyarchive.ErrCorrupt, sequence)
		}
		out = span
	}
	if err := rows.Err(); err != nil {
		return archivedReceiptSpan{}, false, fmt.Errorf("%w: receipt archive metadata: %v", historyarchive.ErrUnavailable, err)
	}
	if n == 0 {
		return archivedReceiptSpan{}, false, nil
	}
	if out.minSeq <= 0 || out.maxSeq < out.minSeq || seq < out.minSeq || seq > out.maxSeq ||
		out.rowCount <= 0 || out.sizeBytes <= 0 || strings.TrimSpace(out.s3Key) == "" ||
		!computerevent.IsSHA256(out.sha256) {
		return archivedReceiptSpan{}, false, fmt.Errorf("%w: receipt archive metadata is invalid for sequence %d", historyarchive.ErrCorrupt, sequence)
	}
	return out, true, nil
}

// coldFetcher returns the attached tape cold fetcher; the same S3 client reads
// archived append receipts, so no second object-store configuration exists.
func (s *Service) coldFetcher() tapestore.ColdFetcher {
	if s == nil {
		return nil
	}
	s.tapeReaderMu.Lock()
	defer s.tapeReaderMu.Unlock()
	return s.tapeColdFetcher
}

// streamReceiptObjectSHA256 hashes the archive object's exact bytes in
// fixed-size chunks without loading the whole object into memory. It reads at
// most maxSize+1 bytes so a file that grew is distinguishable from one of the
// expected length. Cancellation is checked before and after every read and is
// returned as the context error, never classified as corruption.
func streamReceiptObjectSHA256(ctx context.Context, r io.Reader, maxSize int64, buf []byte) (int64, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if maxSize < 0 {
		return 0, "", fmt.Errorf("invalid maximum size %d", maxSize)
	}
	if len(buf) == 0 {
		buf = make([]byte, 64*1024)
	}
	h := sha256.New()
	var total int64
	limit := maxSize + 1
	for total < limit {
		if err := ctx.Err(); err != nil {
			return total, "", err
		}
		readLen := int64(len(buf))
		if remaining := limit - total; readLen > remaining {
			readLen = remaining
		}
		n, readErr := r.Read(buf[:readLen])
		if n > 0 {
			if _, err := h.Write(buf[:n]); err != nil {
				return total, "", err
			}
			total += int64(n)
		}
		if err := ctx.Err(); err != nil {
			return total, "", err
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return total, "", readErr
		}
	}
	return total, hex.EncodeToString(h.Sum(nil)), nil
}

// verifyArchivedReceiptFile checks one fetched archive object against the
// archive row's exact byte size and SHA-256 by streaming the file. It makes no
// whole-object allocation and observes ctx cancellation while reading.
func verifyArchivedReceiptFile(ctx context.Context, path string, expectedSize int64, expectedSHA256 string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if expectedSize < 0 || !computerevent.IsSHA256(expectedSHA256) {
		return fmt.Errorf("%w: receipt archive row has an invalid size or digest", historyarchive.ErrCorrupt)
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%w: read receipt archive object: %v", historyarchive.ErrUnavailable, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("%w: stat receipt archive object: %v", historyarchive.ErrUnavailable, err)
	}
	if !info.Mode().IsRegular() || info.Size() != expectedSize {
		return fmt.Errorf("%w: receipt archive object is %d bytes, archive row says %d", historyarchive.ErrCorrupt, info.Size(), expectedSize)
	}
	n, digest, err := streamReceiptObjectSHA256(ctx, f, expectedSize, make([]byte, 64*1024))
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("%w: read receipt archive object: %v", historyarchive.ErrUnavailable, err)
	}
	if n != expectedSize {
		return fmt.Errorf("%w: receipt archive object is %d bytes, archive row says %d", historyarchive.ErrCorrupt, n, expectedSize)
	}
	if digest != expectedSHA256 {
		return fmt.Errorf("%w: receipt archive object digest mismatch", historyarchive.ErrCorrupt)
	}
	return nil
}

func (s *Service) fetchArchivedAppendReceipt(ctx context.Context, computerID, digest string, sequence uint64, span archivedReceiptSpan) (computerevent.HeadReceiptRow, []byte, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return computerevent.HeadReceiptRow{}, nil, err
		}
	}
	fetcher := s.coldFetcher()
	if fetcher == nil {
		return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: no object store is attached for archived append receipts", historyarchive.ErrUnavailable)
	}
	dir, err := os.MkdirTemp("", "choir-history-receipt-*")
	if err != nil {
		return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: receipt archive temp dir: %v", historyarchive.ErrUnavailable, err)
	}
	defer os.RemoveAll(dir)
	local := filepath.Join(dir, "archive.jsonl.gz")
	n, err := fetcher.Fetch(ctx, span.s3Key, local, span.sha256)
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return computerevent.HeadReceiptRow{}, nil, ctx.Err()
		}
		switch {
		case errors.Is(err, s3cold.ErrNotFound), errors.Is(err, os.ErrNotExist):
			return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: receipt archive object %s: %v", historyarchive.ErrUnavailable, span.s3Key, err)
		case errors.Is(err, s3cold.ErrDigestMismatch):
			return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: receipt archive object %s: %v", historyarchive.ErrCorrupt, span.s3Key, err)
		default:
			return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: receipt archive object %s: %v", historyarchive.ErrUnavailable, span.s3Key, err)
		}
	}
	if n != span.sizeBytes {
		return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: receipt archive object %s is %d bytes, archive row says %d", historyarchive.ErrCorrupt, span.s3Key, n, span.sizeBytes)
	}
	if err := verifyArchivedReceiptFile(ctx, local, span.sizeBytes, span.sha256); err != nil {
		if ctx != nil && ctx.Err() != nil {
			return computerevent.HeadReceiptRow{}, nil, ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return computerevent.HeadReceiptRow{}, nil, err
		}
		if errors.Is(err, historyarchive.ErrCorrupt) {
			return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: receipt archive object %s: %v", historyarchive.ErrCorrupt, span.s3Key, err)
		}
		return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: receipt archive object %s: %v", historyarchive.ErrUnavailable, span.s3Key, err)
	}
	archive := receiptArchiveRow{
		computerID: computerID, minSeq: span.minSeq, maxSeq: span.maxSeq, rowCount: span.rowCount,
		s3Key: span.s3Key, sha256: span.sha256, sizeBytes: span.sizeBytes,
	}
	var (
		row    computerevent.HeadReceiptRow
		stored string
		found  bool
	)
	count, err := scanReceiptArchiveObjectContext(ctx, local, archive, func(l receiptArchiveLine) error {
		if l.Sequence != int64(sequence) {
			return nil
		}
		if found {
			return fmt.Errorf("duplicate archived receipt for sequence %d", l.Sequence)
		}
		if l.EventDigest != digest || l.EventKind != receiptArchiveKind {
			return fmt.Errorf("archived receipt at sequence %d does not match event digest or kind", l.Sequence)
		}
		row = computerevent.HeadReceiptRow{
			ComputerID: l.ComputerID, Sequence: uint64(l.Sequence), EventKind: l.EventKind,
			EventDigest: l.EventDigest, RequestCommitment: l.RequestCommitment,
			EventPinReceiptDigest: l.EventPinReceiptDigest, ReceiptID: l.EventHeadReceiptID,
		}
		stored = l.EventHeadReceiptJSON
		found = true
		return nil
	})
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return computerevent.HeadReceiptRow{}, nil, ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return computerevent.HeadReceiptRow{}, nil, err
		}
		return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: receipt archive object %s: %v", historyarchive.ErrCorrupt, span.s3Key, err)
	}
	if count != span.rowCount {
		return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: receipt archive object %s holds %d rows, archive row says %d", historyarchive.ErrCorrupt, span.s3Key, count, span.rowCount)
	}
	if !found {
		return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: receipt archive object %s has no receipt for sequence %d", historyarchive.ErrCorrupt, span.s3Key, sequence)
	}
	rawReceipt, err := expandAppendReceipt(row, stored)
	if err != nil {
		return computerevent.HeadReceiptRow{}, nil, fmt.Errorf("%w: expand archived event head receipt: %v", historyarchive.ErrCorrupt, err)
	}
	return row, rawReceipt, nil
}

func (s *Service) verifyHistoryLocator(ctx context.Context, computerID, digest string, row computerevent.HeadReceiptRow, rawReceipt, eventJSON []byte, decoded *computerevent.Event) (historyarchive.Locator, error) {
	if row.ComputerID != computerID || row.EventDigest != digest || row.EventKind != string(computerevent.EventProjectionBatchRecorded) {
		return historyarchive.Locator{}, historyarchive.ErrCorrupt
	}
	tape := s.tapeReader()
	var event computerevent.Event
	if decoded == nil {
		var err error
		eventJSON, _, err = tape.Read(computerID, tapestore.NSEvent, digest)
		if err != nil {
			if errors.Is(err, tapestore.ErrNotFound) {
				return historyarchive.Locator{}, fmt.Errorf("%w: event: %v", historyarchive.ErrUnavailable, err)
			}
			return historyarchive.Locator{}, fmt.Errorf("%w: event: %v", historyarchive.ErrUnavailable, err)
		}
		if computerevent.DigestBytes(eventJSON) != digest {
			return historyarchive.Locator{}, historyarchive.ErrCorrupt
		}
		event, err = computerevent.DecodeHistoricEvent(eventJSON)
		if err != nil {
			return historyarchive.Locator{}, fmt.Errorf("%w: decode event: %v", historyarchive.ErrCorrupt, err)
		}
	} else {
		event = *decoded
	}
	eventDigest, derr := event.Digest()
	if derr != nil || eventDigest != digest || event.ComputerID != computerID || event.Sequence != row.Sequence || string(event.EventKind) != row.EventKind || event.RequestCommitment != row.RequestCommitment {
		return historyarchive.Locator{}, historyarchive.ErrCorrupt
	}
	keys := s.ControlKeyResolver()
	var receipt computerevent.Receipt
	if err := json.Unmarshal(rawReceipt, &receipt); err != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: decode event head receipt: %v", historyarchive.ErrCorrupt, err)
	}
	if receipt.ReceiptKind != "EventHeadReceipt" || receipt.Issuer != "corpusd" {
		return historyarchive.Locator{}, historyarchive.ErrCorrupt
	}
	if err := computerevent.RequireEventHeadFields(receipt); err != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: event head receipt fields: %v", historyarchive.ErrCorrupt, err)
	}
	if receipt.ReceiptID != row.ReceiptID {
		return historyarchive.Locator{}, fmt.Errorf("%w: event head receipt id does not match row", historyarchive.ErrCorrupt)
	}
	if err := receipt.Verify(keys); err != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: event head receipt: %v", historyarchive.ErrCorrupt, err)
	}
	strField := func(name string) string { v, _ := receipt.KindFields[name].(string); return v }
	if strField("computer_id") != computerID || strField("event_digest") != digest ||
		strField("event_kind") != string(event.EventKind) || strField("previous_head") != event.PreviousHead ||
		strField("request_commitment") != event.RequestCommitment || !receiptFieldEquals(receipt, "sequence", row.Sequence) {
		return historyarchive.Locator{}, historyarchive.ErrCorrupt
	}
	pins, ok := receiptPinDigests(receipt.KindFields)
	if !ok || len(pins) != 2 || pins[0] != row.EventPinReceiptDigest || !computerevent.IsSHA256(pins[1]) {
		return historyarchive.Locator{}, historyarchive.ErrCorrupt
	}
	envelope, _, err := tape.Read(computerID, tapestore.NSPayload, event.PayloadCommitment)
	if err != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: payload: %v", historyarchive.ErrUnavailable, err)
	}
	if computerevent.DigestBytes(envelope) != event.PayloadCommitment {
		return historyarchive.Locator{}, historyarchive.ErrCorrupt
	}
	payloadReceiptJSON, _, err := tape.Read(computerID, tapestore.NSReceipt, pins[1])
	if err != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: payload pin receipt: %v", historyarchive.ErrUnavailable, err)
	}
	if computerevent.DigestBytes(payloadReceiptJSON) != pins[1] {
		return historyarchive.Locator{}, historyarchive.ErrCorrupt
	}
	var payloadReceipt computerevent.Receipt
	if err := json.Unmarshal(payloadReceiptJSON, &payloadReceipt); err != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: decode payload receipt: %v", historyarchive.ErrCorrupt, err)
	}
	mediaType, _ := payloadReceipt.KindFields["media_type"].(string)
	plaintextType := mediaType
	if event.PrivacyClass == "private" {
		md, ierr := computerevent.InspectPrivateArtifactEnvelope(envelope)
		if ierr != nil || md.ComputerID != computerID || md.EventID != event.EventID {
			return historyarchive.Locator{}, fmt.Errorf("%w: private envelope scope: %v", historyarchive.ErrCorrupt, ierr)
		}
		if md.MediaType != computerevent.ProjectionBatchMediaType {
			return historyarchive.Locator{}, historyarchive.ErrCorrupt
		}
		plaintextType = md.MediaType
	}
	loc := historyarchive.Locator{
		ComputerID: computerID, TapeSeq: row.Sequence, OpIndex: 0,
		EventID: event.EventID, EventKind: string(event.EventKind),
		EventDigest: digest, PayloadDigest: event.PayloadCommitment,
		EventReceiptDigest: row.EventPinReceiptDigest, PayloadReceiptDigest: pins[1],
		MediaType: mediaType, PlaintextMediaType: plaintextType, PrivacyClass: event.PrivacyClass,
	}
	if err := loc.Validate(); err != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: locator: %v", historyarchive.ErrCorrupt, err)
	}
	return loc, nil
}

func receiptFieldEquals(receipt computerevent.Receipt, name string, want any) bool {
	actual, ok := receipt.KindFields[name]
	if !ok {
		return false
	}
	aj, err := computerevent.CanonicalJSON(actual)
	if err != nil {
		return false
	}
	wj, err := computerevent.CanonicalJSON(want)
	if err != nil {
		return false
	}
	return bytes.Equal(aj, wj)
}

// HandleComputerEventHistory is GET /internal/computers/events/history:
// authorized event:read, opaque handle only, encrypted verified record back.
func (h *Handler) HandleComputerEventHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	computerID := strings.TrimSpace(r.URL.Query().Get("computer_id"))
	handle := strings.TrimSpace(r.URL.Query().Get("handle"))
	if !h.authorizeComputerEvent(w, r, computerID, "event:read") {
		return
	}
	if handle == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "handle is required"})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "history archive unavailable"})
		return
	}
	record, err := h.service.LookupHistoryRecord(r.Context(), computerID, handle)
	if err != nil {
		writeHistoryLookupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, record)
}

func writeHistoryLookupError(w http.ResponseWriter, err error) {
	switch {
	// Authorization has already succeeded. Only report whether the
	// handle is available in this computer's own archive.
	case errors.Is(err, historyarchive.ErrForbidden), errors.Is(err, historyarchive.ErrNotFound):
		writeJSON(w, http.StatusNotFound, apiError{Error: "history handle not found"})
	case errors.Is(err, historyarchive.ErrUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "history record unavailable"})
	case errors.Is(err, historyarchive.ErrCorrupt):
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "history record corrupt"})
	default:
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "history record failed"})
	}
}
