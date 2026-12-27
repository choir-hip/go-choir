package platform

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
// so retention never grows with the length of a caught-up history.
const historyLocatorCacheLimit = 128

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
	if errors.Is(err, sql.ErrNoRows) {
		var ownerComputer string
		otherErr := s.store.db.QueryRowContext(ctx, `SELECT computer_id FROM computer_event_append_receipts WHERE event_digest=? LIMIT 1`, digest).Scan(&ownerComputer)
		if otherErr == nil && ownerComputer != computerID {
			return historyarchive.Locator{}, historyarchive.ErrForbidden
		}
		return historyarchive.Locator{}, historyarchive.ErrNotFound
	}
	if err != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: append receipt: %v", historyarchive.ErrUnavailable, err)
	}
	if row.ComputerID != computerID || row.EventDigest != digest || row.EventKind != string(computerevent.EventProjectionBatchRecorded) {
		return historyarchive.Locator{}, historyarchive.ErrCorrupt
	}
	tape := s.tapeReader()
	eventJSON, _, err := tape.Read(computerID, tapestore.NSEvent, digest)
	if err != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: event: %v", historyarchive.ErrUnavailable, err)
	}
	if computerevent.DigestBytes(eventJSON) != digest {
		return historyarchive.Locator{}, historyarchive.ErrCorrupt
	}
	event, err := computerevent.DecodeHistoricEvent(eventJSON)
	if err != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: decode event: %v", historyarchive.ErrCorrupt, err)
	}
	eventDigest, derr := event.Digest()
	if derr != nil || eventDigest != digest || event.ComputerID != computerID || event.Sequence != row.Sequence || string(event.EventKind) != row.EventKind {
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
	if err := receipt.Verify(keys); err != nil {
		return historyarchive.Locator{}, fmt.Errorf("%w: event head receipt: %v", historyarchive.ErrCorrupt, err)
	}
	strField := func(name string) string { v, _ := receipt.KindFields[name].(string); return v }
	if strField("computer_id") != computerID || strField("event_digest") != digest ||
		strField("event_kind") != string(event.EventKind) || strField("previous_head") != event.PreviousHead ||
		strField("request_commitment") != event.RequestCommitment {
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
		switch {
		case errors.Is(err, historyarchive.ErrForbidden):
			writeJSON(w, http.StatusForbidden, apiError{Error: "history handle refused"})
		case errors.Is(err, historyarchive.ErrNotFound):
			writeJSON(w, http.StatusNotFound, apiError{Error: "history handle not found"})
		case errors.Is(err, historyarchive.ErrUnavailable):
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "history record unavailable"})
		case errors.Is(err, historyarchive.ErrCorrupt):
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "history record corrupt"})
		default:
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "history record failed"})
		}
		return
	}
	writeJSON(w, http.StatusOK, record)
}
