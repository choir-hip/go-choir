package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yusefmosiah/go-choir/internal/types"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sourcefetch"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
)

// Autopaper captures are shared content (W1b2,
// docs/archive/definitions/choir-autopaper-w1-content-in-the-graph-2026-10-11.md):
// the paper's computer writes them here, into Store B, and any bound
// computer reads a world capture by id or by hash; a capture labelled
// owner-private is read (both by-id and by-hash via /captures/bodies/<sha>)
// only by the host and by guests of its owner. Unreferenced body hashes fail
// closed (404) for bound guests.
// Bodies live on host disk by sha256, never in Dolt rows (the 104 G lesson).
const (
	maxCaptureItemsPerRequest = 100
	maxCaptureBodyBytes       = 1 << 20
	// maxCaptureRawBytes bounds one item's fetched bytes (a page or a PDF
	// read by choir.Read); base64 in the request JSON keeps one such item
	// well under maxCaptureRequestBytes.
	maxCaptureRawBytes      = 16 << 20
	maxCaptureRequestBytes  = 64 << 20
	defaultCaptureReadChars = 8000
)

// CaptureReadResponse is one shared capture. A block capture (Cut 2 unit
// 2a) returns its blocks from FromBlock, as many as fit in max_chars of
// text (at least one), with NextBlock naming where the rest start (0 when
// none remain); its Body is empty, since the blocks are its text. A capture
// written before Cut 2 has no blocks and returns its flat body text.
type CaptureReadResponse struct {
	CaptureID     string              `json:"capture_id"`
	OwnerID       string              `json:"owner_id"`
	ComputerID    string              `json:"computer_id,omitempty"`
	SourceID      string              `json:"source_id,omitempty"`
	Title         string              `json:"title,omitempty"`
	URL           string              `json:"url"`
	PublishedAt   string              `json:"published_at,omitempty"`
	FetchedAt     string              `json:"fetched_at,omitempty"`
	ContentBlobID string              `json:"content_blob_id"`
	MediaType     string              `json:"media_type,omitempty"`
	RawBytes      int                 `json:"raw_bytes,omitempty"`
	Extractor     string              `json:"extractor,omitempty"`
	DocHash       string              `json:"doc_hash,omitempty"`
	BlockCount    int                 `json:"block_count,omitempty"`
	FromBlock     int                 `json:"from_block,omitempty"`
	Blocks        []sourcefetch.Block `json:"blocks,omitempty"`
	NextBlock     int                 `json:"next_block,omitempty"`
	Body          string              `json:"body,omitempty"`
	BodyChars     int                 `json:"body_chars"`
	Truncated     bool                `json:"truncated,omitempty"`
	// Labels are the provenance labels the capture record itself carries
	// (MA3.3): the host's frame handler resolves a capture's labels from here,
	// never from the cell. A world capture carries none beyond world_untrusted.
	// The field is always present (possibly []) so a reader can distinguish a
	// verified public capture from an old or broken answer and fail closed;
	// null means the record's labels could not be parsed and the capture is
	// unverified.
	Labels []string `json:"labels"`
	// SearchLineageID, SearchDiscovered and SearchProvenanceKnown carry the
	// Capture Router's discovery provenance so the event layer's neighbor
	// recovery preserves it (and fails closed when it is unknown).
	SearchLineageID       string `json:"search_lineage_id,omitempty"`
	SearchDiscovered      bool   `json:"search_discovered"`
	SearchProvenanceKnown bool   `json:"search_provenance_known"`
}

// CaptureWriteRequest is one poll's items, or one page read, from a
// computer.
type CaptureWriteRequest struct {
	OwnerID    string                    `json:"owner_id"`
	ComputerID string                    `json:"computer_id"`
	Items      []sourcegraph.CaptureItem `json:"items"`
}

// CaptureWriteResponse counts what the host wrote.
type CaptureWriteResponse = sourcegraph.CaptureWriteResult

// CaptureBodyStore keeps capture bodies on host disk, addressed by sha256.
type CaptureBodyStore struct {
	root string
	// reuseMu is the platform store's CAS reuse lock (Store.casReuseMu): the
	// artifact collector re-checks and unlinks under it exclusively, so a
	// write holds it shared. Nil only where no collector runs (tests that
	// build a bare store).
	reuseMu *sync.RWMutex
	// cold is the optional S3 read-through (K11 D3b, capture_cold.go). Nil
	// until SetColdStore: a body absent from local disk is then simply absent.
	coldMu sync.RWMutex
	cold   *captureCold
}

// newCaptureBodyStore builds the store for root; reuseMu is the platform
// store's reuse lock, shared with the artifact collector.
func newCaptureBodyStore(root string, reuseMu *sync.RWMutex) *CaptureBodyStore {
	return &CaptureBodyStore{root: filepath.Clean(root), reuseMu: reuseMu}
}

// PutBody stores body under its hash and returns "sha256:<hex>". A body
// already present is not rewritten, but its mtime is refreshed (under the
// reuse lock, so the collector cannot unlink it between the check and the
// touch); a new one is written to a temp file, synced and renamed, so a
// crash never leaves a partial body under its hash.
func (s *CaptureBodyStore) PutBody(body []byte) (string, error) {
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	path := s.path(hash)
	if s.reuseMu != nil {
		s.reuseMu.RLock()
		defer s.reuseMu.RUnlock()
	}
	if _, err := os.Stat(path); err == nil {
		// A reused body is new to the collector (artifact_gc.go): it reads
		// the capture rows before this capture's row lands, so only the
		// body's mtime says it is wanted again. A refresh that fails is an
		// error: success would leave a row naming a collectable body.
		now := time.Now()
		if err := os.Chtimes(path, now, now); err == nil {
			return "sha256:" + hash, nil
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("capture body: refresh reused body: %w", err)
		}
		// Gone between the check and the touch (removed by hand): write it.
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", fmt.Errorf("capture body: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".body-*")
	if err != nil {
		return "", fmt.Errorf("capture body: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("capture body: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("capture body: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("capture body: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", fmt.Errorf("capture body: %w", err)
	}
	return "sha256:" + hash, nil
}

// Body returns the stored bytes for hash, verifying them. A body absent from
// local disk is read through the S3 cold store when one is set (capture_cold.go):
// bytes from there are verified against the hash as well, and a body that is
// in neither place is os.ErrNotExist.
func (s *CaptureBodyStore) Body(hash string) ([]byte, error) {
	if len(hash) != 64 {
		return nil, os.ErrNotExist
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return nil, os.ErrNotExist
	}
	body, err := os.ReadFile(s.path(hash))
	if errors.Is(err, os.ErrNotExist) {
		return s.coldBody(hash)
	}
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != hash {
		return nil, fmt.Errorf("capture body %s fails its hash", hash)
	}
	return body, nil
}

func (s *CaptureBodyStore) path(hash string) string {
	return filepath.Join(s.root, hash[:2], hash)
}

// CaptureBodiesRoot is the host directory of capture bodies under the
// platform artifacts root: the capture routes write it and publish reads it
// to pin cited blocks.
func CaptureBodiesRoot(artifactsRoot string) string {
	return filepath.Join(filepath.Clean(artifactsRoot), "capture-bodies")
}

// ConfigureCaptureBodies sets the host directory for capture bodies.
func (h *ObjectGraphHandler) ConfigureCaptureBodies(root string) {
	var mu *sync.RWMutex
	if og, ok := h.store.(*ObjectGraphStore); ok && og != nil && og.store != nil {
		mu = &og.store.casReuseMu
	}
	h.captureBodies = newCaptureBodyStore(root, mu)
}

// ConfigureHostCaptureBodies is ConfigureCaptureBodies for the host process
// (corpusd), where the artifact collector runs: it refuses, rather than
// silently take no lock, when the handler's store has no CAS reuse lock to
// share with the collector.
func (h *ObjectGraphHandler) ConfigureHostCaptureBodies(root string) error {
	og, ok := h.store.(*ObjectGraphStore)
	if !ok || og == nil || og.store == nil {
		return fmt.Errorf("capture bodies: the handler's store has no CAS reuse lock to share with the artifact collector")
	}
	h.captureBodies = newCaptureBodyStore(root, &og.store.casReuseMu)
	return nil
}

// CaptureBodyStore returns the configured capture body store, or nil.
func (h *ObjectGraphHandler) CaptureBodyStore() *CaptureBodyStore {
	if h == nil {
		return nil
	}
	return h.captureBodies
}

// HandleCaptures handles POST /internal/platform/captures: one poll's items
// from a bound guest (or an internal caller). The guest must own the
// captures it writes, as for every guest object write.
func (h *ObjectGraphHandler) HandleCaptures(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if h == nil || h.service == nil || h.captureBodies == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "capture store unavailable"})
		return
	}
	var req CaptureWriteRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCaptureRequestBytes)).Decode(&req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "capture request too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	if err := h.requireInternalOrBoundGuest(r, req.OwnerID, req.ComputerID, false); err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	if len(req.Items) > maxCaptureItemsPerRequest {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: fmt.Sprintf("at most %d items per request", maxCaptureItemsPerRequest)})
		return
	}
	for i := range req.Items {
		if len(req.Items[i].Raw) > maxCaptureRawBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: fmt.Sprintf("an item's raw bytes exceed %d", maxCaptureRawBytes)})
			return
		}
		if len(req.Items[i].Body) > maxCaptureBodyBytes {
			req.Items[i].Body = req.Items[i].Body[:maxCaptureBodyBytes]
		}
		req.Items[i].RawJSON = ""
	}
	ownerID := strings.TrimSpace(req.OwnerID)
	computerID := strings.TrimSpace(req.ComputerID)
	entitySvc := h.readyService
	if entitySvc == nil {
		if og, ok := h.store.(*ObjectGraphStore); ok && og != nil && og.store != nil {
			entitySvc = &Service{store: og.store}
		}
	}
	var afterWrite func(ctx context.Context, captureID, title, text string)
	if entitySvc != nil {
		afterWrite = func(ctx context.Context, captureID, title, text string) {
			if _, lerr := entitySvc.RecordCaptureEntityLinks(ctx, ownerID, computerID, captureID, title, text); lerr != nil {
				logCaptureEntityLinkError(captureID, lerr)
			}
		}
	}
	result, err := sourcegraph.WriteCaptures(r.Context(), h.service, h.captureBodies, req.Items, sourcegraph.CaptureWriteConfig{
		OwnerID: ownerID, ComputerID: computerID, Now: time.Now().UTC(),
		PaperKey:   h.paperKey(),
		AfterWrite: afterWrite,
	})
	if err != nil {
		log.Printf("corpusd: write captures for %s: %v", req.ComputerID, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// HandleCaptureBody handles GET /internal/platform/captures/bodies/<sha256>
// for any bound guest or internal caller. A host-internal caller (with no
// X-Choir-Bound-Owner) may read any stored body. A bound guest may read a body
// ONLY when at least one live choir.web_capture referencing that hash is either
// non-owner-private (world capture) or owned by the caller's own owner (K9 WM8
// cross-owner private capture body isolation, fail closed: unauthorized and
// missing hashes both return 404).
func (h *ObjectGraphHandler) HandleCaptureBody(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	caller, err := h.admitCaptureRead(r)
	if err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	if h == nil || h.captureBodies == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "capture store unavailable"})
		return
	}
	hash := strings.ToLower(strings.TrimPrefix(strings.Trim(strings.TrimPrefix(r.URL.Path, "/internal/platform/captures/bodies/"), "/"), "sha256:"))
	if len(hash) != 64 {
		http.NotFound(w, r)
		return
	}
	if _, err := hex.DecodeString(hash); err != nil {
		http.NotFound(w, r)
		return
	}
	if !caller.host {
		allowed, err := h.captureBodyReadableBy(r.Context(), "sha256:"+hash, caller)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, apiError{Error: err.Error()})
			return
		}
		if !allowed {
			http.NotFound(w, r)
			return
		}
	}
	body, err := h.captureBodies.Body(hash)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusInternalServerError, apiError{Error: err.Error()})
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.Copy(w, strings.NewReader(string(body)))
}

func captureMetadataIsOwnerPrivate(meta []byte) bool {
	return types.LabelsFromMetadata(meta).OwnerPrivate() ||
		strings.Contains(string(meta), types.LabelOwnerPrivatePrefix)
}

// captureMetadataLabels reads a capture record's label set strictly. A record
// whose metadata or labels field is malformed (or carries an invalid atom)
// returns ok=false: callers fail closed instead of coercing a malformed or
// private-looking label into the verified-public [].
func captureMetadataLabels(meta []byte) (types.LabelSet, bool) {
	if len(meta) == 0 {
		return nil, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(meta, &obj); err != nil || obj == nil {
		return nil, false
	}
	// Match the labels key case-insensitively, as Go's encoding/json does for
	// types.LabelsFromMetadata. More than one case-variant is ambiguous: fail
	// closed so the parser and LabelsFromMetadata can never disagree.
	var raw json.RawMessage
	present := false
	for k, v := range obj {
		if !strings.EqualFold(k, types.LabelsMetadataKey) {
			continue
		}
		if present {
			return nil, false
		}
		raw, present = v, true
	}
	if !present {
		return nil, true
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, false
	}
	var labels []string
	if err := json.Unmarshal(trimmed, &labels); err != nil {
		return nil, false
	}
	for _, l := range labels {
		if !types.ValidLabel(l) {
			return nil, false
		}
	}
	return types.NewLabelSet(labels...), true
}

// captureServedLabels is the wire label list for a capture record. A record
// that parses strictly serves its labels; a malformed record that still names
// an owner-private label fails closed as owner_private:capture so every reader
// treats it as private; any other malformed record stays nil (unverified).
func captureServedLabels(meta []byte) []string {
	private := captureMetadataIsOwnerPrivate(meta) || types.LabelsFromMetadata(meta).OwnerPrivate()
	if lbls, ok := captureMetadataLabels(meta); ok {
		if private && !lbls.OwnerPrivate() {
			return []string{types.OwnerPrivateLabel("capture")}
		}
		if s := lbls.Strings(); s != nil {
			return s
		}
		return []string{}
	}
	if private {
		return []string{types.OwnerPrivateLabel("capture")}
	}
	return nil
}

// captureBodyReadableBy reports whether a non-host caller is authorized to read
// capture body blobRef ("sha256:<64-hex>"). Fails closed: returns true only if
// at least one live choir.web_capture object referencing blobRef is either not
// owner-private or owned by caller.owner.
func (h *ObjectGraphHandler) captureBodyReadableBy(ctx context.Context, blobRef string, caller captureReadCaller) (bool, error) {
	if caller.host {
		return true, nil
	}
	if h == nil || h.service == nil {
		return false, nil
	}
	if og, ok := h.store.(*ObjectGraphStore); ok && og != nil && og.store != nil && og.store.db != nil {
		return og.captureBodyReadableBy(ctx, blobRef, caller)
	}
	checkObj := func(obj objectgraph.Object) bool {
		if obj.Tombstone {
			return false
		}
		meta, err := objectgraph.WebCaptureMetadataFromObject(obj)
		if err != nil {
			return false
		}
		if meta.ContentBlobID != blobRef && meta.ExtractedTextBlobID != blobRef && meta.BlocksBlobID != blobRef {
			return false
		}
		return !captureMetadataIsOwnerPrivate(obj.Metadata) || caller.mayReadPrivateOf(obj.OwnerID)
	}
	if scanner, ok := h.store.(interface {
		ForEachLiveObject(kind objectgraph.ObjectKind, fn func(objectgraph.Object) bool)
	}); ok {
		allowed := false
		scanner.ForEachLiveObject(objectgraph.WebCaptureObjectKind, func(obj objectgraph.Object) bool {
			if checkObj(obj) {
				allowed = true
				return false
			}
			return true
		})
		return allowed, nil
	}
	liveOnly := false
	objs, err := h.service.ListObjects(ctx, objectgraph.ListFilter{
		Kind:      objectgraph.WebCaptureObjectKind,
		Tombstone: &liveOnly,
		Limit:     1 << 20,
	})
	if err != nil {
		return false, err
	}
	for _, obj := range objs {
		if checkObj(obj) {
			return true, nil
		}
	}
	return false, nil
}

// HandleCaptureRead handles GET /internal/platform/captures/<capture id>
// (?max_chars=) for any bound guest or internal caller: one capture's
// metadata and body text, read from Store B and host disk. A world capture is
// shared content and any bound guest reads it; an owner-private capture is
// read only by the host and by guests of its owner. The caller is bound once,
// before the capture is looked up.
func (h *ObjectGraphHandler) HandleCaptureRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	caller, err := h.admitCaptureRead(r)
	if err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	if h == nil || h.service == nil || h.captureBodies == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "capture store unavailable"})
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/internal/platform/captures/"), "/")
	kind, _, _, err := objectgraph.ParseCanonicalID(id)
	if err != nil || kind != objectgraph.WebCaptureObjectKind {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "not a capture id"})
		return
	}
	obj, err := h.service.GetObject(r.Context(), id)
	if errors.Is(err, objectgraph.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, apiError{Error: "capture not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: err.Error()})
		return
	}
	// An owner-private capture is read only by its owner's computers and by
	// the host; to anyone else the answer is a missing id's: the same status
	// and body, and the same one binding lookup (admission above). The test
	// is the union of the parsed labels and the substring the corpus list and
	// text routes use (vecCaptureEligibleSQL), so a label the parser drops
	// still keeps the capture from another owner.
	private := captureMetadataIsOwnerPrivate(obj.Metadata)
	if private && !caller.mayReadPrivateOf(obj.OwnerID) {
		writeJSON(w, http.StatusNotFound, apiError{Error: "capture not found"})
		return
	}
	meta, err := objectgraph.WebCaptureMetadataFromObject(obj)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: err.Error()})
		return
	}
	// ExtractedTextBlobID is the text in both shapes: the block projection,
	// or the one flat body of a capture written before Cut 2.
	body, err := h.captureBodies.Body(strings.TrimPrefix(meta.ExtractedTextBlobID, "sha256:"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "capture body: " + err.Error()})
		return
	}
	maxChars := defaultCaptureReadChars
	if v, convErr := strconv.Atoi(r.URL.Query().Get("max_chars")); convErr == nil && v > 0 && v < maxCaptureBodyBytes {
		maxChars = v
	}
	text := []rune(string(body))
	captureLabels := captureServedLabels(obj.Metadata)
	out := CaptureReadResponse{
		CaptureID: obj.CanonicalID, OwnerID: obj.OwnerID, ComputerID: obj.ComputerID,
		SourceID: meta.SourceID, Title: meta.Title, URL: meta.URL, PublishedAt: meta.PublishedAt,
		FetchedAt: meta.FetchedAt, ContentBlobID: meta.ContentBlobID, BodyChars: len(text),
		MediaType: meta.MediaType, RawBytes: meta.RawBytes, Extractor: meta.Extractor, DocHash: meta.DocHash, BlockCount: meta.BlockCount,
		Labels:          captureLabels,
		SearchLineageID: meta.SearchLineageID, SearchDiscovered: meta.SearchDiscovered,
		SearchProvenanceKnown: meta.SearchProvenanceKnown,
	}
	if meta.BlocksBlobID == "" {
		if len(text) > maxChars {
			text, out.Truncated = text[:maxChars], true
		}
		out.Body = string(text)
		writeJSON(w, http.StatusOK, out)
		return
	}
	raw, err := h.captureBodies.Body(strings.TrimPrefix(meta.BlocksBlobID, "sha256:"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "capture blocks: " + err.Error()})
		return
	}
	var doc sourcegraph.CaptureBlocks
	if err := json.Unmarshal(raw, &doc); err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "capture blocks: " + err.Error()})
		return
	}
	from, _ := strconv.Atoi(r.URL.Query().Get("from_block"))
	from = max(0, min(from, len(doc.Blocks)))
	out.FromBlock, out.Blocks = from, []sourcefetch.Block{}
	chars := 0
	for i := from; i < len(doc.Blocks); i++ {
		b := doc.Blocks[i]
		n := len([]rune(b.Text))
		if len(out.Blocks) > 0 && chars+n > maxChars {
			out.NextBlock, out.Truncated = i, true
			break
		}
		chars += n
		b.Links = nil // the blob keeps them; a reader quotes text
		out.Blocks = append(out.Blocks, b)
	}
	writeJSON(w, http.StatusOK, out)
}

// Prefix returns at most max bytes from the start of a stored body, without
// reading the rest or verifying the hash (the full read path verifies; this
// one serves the full-text index, which reads a capped prefix).
func (s *CaptureBodyStore) Prefix(hash string, max int) ([]byte, error) {
	return s.Range(hash, 0, max)
}

// Range returns the bytes [start, end) of a stored body (fewer at its end),
// without verifying the hash. A passage of the full-text index is such a range
// of the body its page names.
func (s *CaptureBodyStore) Range(hash string, start, end int) ([]byte, error) {
	if len(hash) != 64 || start < 0 || end < start {
		return nil, os.ErrNotExist
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return nil, os.ErrNotExist
	}
	f, err := os.Open(s.path(hash))
	if errors.Is(err, os.ErrNotExist) {
		// Cold-tiered: the verified body from the cache or S3, then the range.
		body, cerr := s.coldBody(hash)
		if cerr != nil {
			return nil, cerr
		}
		start = min(start, len(body))
		return body[start:min(end, len(body))], nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, end-start)
	n, err := f.ReadAt(buf, int64(start))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:n], nil
}

// captureReadCaller is who an admitted capture read is for: the host, or an
// owner (empty when the caller's owner is unknown or unclear).
type captureReadCaller struct {
	host  bool
	owner string
}

// admitCaptureRead admits a capture read and binds its caller, once. A
// host-internal caller is the host unless it carries the owner the proxy bound
// for a guest it relays (guestident.HeaderBoundOwner): exactly one such value
// makes that owner the caller; two or more leave the caller with no owner. A
// guest that reaches corpusd directly is the owner vmctl binds it to.
func (h *ObjectGraphHandler) admitCaptureRead(r *http.Request) (captureReadCaller, error) {
	if trustedInternalCaller(r) {
		bound := r.Header.Values(guestident.HeaderBoundOwner)
		switch len(bound) {
		case 0:
			return captureReadCaller{host: true}, nil
		case 1:
			return captureReadCaller{owner: strings.TrimSpace(bound[0])}, nil
		}
		return captureReadCaller{}, nil
	}
	ownership, err := bindTapCaller(r.Context(), h.guestLookup, r)
	if err != nil {
		return captureReadCaller{}, errInternalCallerRequired
	}
	return captureReadCaller{owner: strings.TrimSpace(ownership.UserID)}, nil
}

// mayReadPrivateOf reports whether the caller may read what is owner-private
// to ownerID. The host may, whatever the capture's owner id. Any other caller
// may only when its own owner is known and equals ownerID: an empty owner on
// either side is refused.
func (c captureReadCaller) mayReadPrivateOf(ownerID string) bool {
	ownerID = strings.TrimSpace(ownerID)
	return c.host || (c.owner != "" && c.owner == ownerID)
}
