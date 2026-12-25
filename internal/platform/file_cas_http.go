package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/filecas"
)

const maxFileCASChunkBytes = 8 << 20

const (
	// maxHeldChunkDigests bounds one held-chunk question. Derived from the
	// body limit a relayed call may use (1 MiB, relayed_body_caps_test): a
	// digest is 64 hex characters, two quotes and a comma, 67 bytes, so 4096
	// of them are about 275 KB, a quarter of the cap.
	maxHeldChunkDigests = 4096
	maxHeldChunkBody    = 1 << 20
)

type heldChunksRequest struct {
	ComputerID string   `json:"computer_id"`
	Digests    []string `json:"digests"`
}

// HandleFileCASHeldChunks is POST /internal/computers/files/held-chunks: the
// batch form of the chunk route's HEAD. It answers which of the digests the
// computer's own namespace holds, in the request's order, and claims each held
// chunk exactly as HEAD does (the mtime refresh the GC grace window honours),
// under the same authority (the computer's capability with the append scope).
// A guest asks once for a list where it asked once per chunk.
func (h *Handler) HandleFileCASHeldChunks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	var input heldChunksRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxHeldChunkBody)
	if !decodeFileCASJSON(r, &input) || strings.TrimSpace(input.ComputerID) == "" || len(input.Digests) == 0 || len(input.Digests) > maxHeldChunkDigests {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "computer_id and 1 to 4096 chunk digests are required"})
		return
	}
	for _, digest := range input.Digests {
		if !validFileCASDigest(digest) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid chunk digest"})
			return
		}
	}
	computerID := strings.TrimSpace(input.ComputerID) // as the chunk route's HEAD does
	if !h.authorizeFileCAS(r, computerID, "event:append") {
		writeJSON(w, http.StatusForbidden, apiError{Error: "computer capability required"})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "file storage unavailable"})
		return
	}
	held := make([]string, 0, len(input.Digests))
	asked := make(map[string]struct{}, len(input.Digests))
	for _, digest := range input.Digests {
		if _, dup := asked[digest]; dup {
			continue
		}
		asked[digest] = struct{}{}
		found, err := h.service.ClaimFileChunk(r.Context(), computerID, digest)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to check chunk"})
			return
		}
		if found {
			held = append(held, digest)
		}
	}
	answer := map[string][]string{"held": held}
	// A restore also asks which it could read back from S3, in a list of its
	// own: an uploader must send those again.
	if r.URL.Query().Get("cold") == "1" && len(held) < len(asked) {
		for _, digest := range held {
			delete(asked, digest)
		}
		missing := make([]string, 0, len(asked))
		for digest := range asked {
			missing = append(missing, digest)
		}
		cold, err := h.service.coldSnapshotChunks(r.Context(), computerID, missing)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to check archived chunks"})
			return
		}
		answer["cold"] = sortedKeys(cold)
	}
	writeJSON(w, http.StatusOK, answer)
}

type fileCASRootRequest struct {
	ComputerID   string `json:"computer_id"`
	Manifest     string `json:"manifest"`
	HeadSequence int64  `json:"head_sequence"`
}

func (h *Handler) HandleFileCASChunk(w http.ResponseWriter, r *http.Request) {
	digest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/internal/computers/files/chunks/"), "/")
	computerID := strings.TrimSpace(r.URL.Query().Get("computer_id"))
	if !validFileCASDigest(digest) || computerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "computer_id and chunk digest are required"})
		return
	}
	scope := "event:read"
	if r.Method == http.MethodPut {
		scope = "event:append"
	}
	if r.Method == http.MethodHead {
		// HEAD claims a chunk (it refreshes the chunk's mtime, which the
		// artifact GC's grace window honours), so it needs the append scope.
		scope = "event:append"
	}
	if r.Method != http.MethodPut && r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !h.authorizeFileCAS(r, computerID, scope) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "computer capability required"})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "file storage unavailable"})
		return
	}
	switch r.Method {
	case http.MethodHead:
		// The guest's snapshot stream asks whether this computer's namespace
		// already holds a chunk before it uploads 4 MiB again. 200 means the
		// chunk is stored and claimed (mtime refreshed, so the GC grace window
		// protects it until the snapshot root that names it is registered);
		// 404 means upload it.
		found, err := h.service.ClaimFileChunk(r.Context(), computerID, digest)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to check chunk"})
			return
		}
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	case http.MethodPut:
		r.Body = http.MaxBytesReader(w, r.Body, maxFileCASChunkBytes)
		data, err := io.ReadAll(r.Body)
		if err != nil {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "chunk exceeds 8 MiB limit"})
			return
		}
		sum := sha256.Sum256(data)
		if digest != hex.EncodeToString(sum[:]) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "chunk digest mismatch"})
			return
		}
		if why := h.service.fileCASSpaceRefusal(); why != "" {
			writeJSON(w, http.StatusInsufficientStorage, apiError{Error: why})
			return
		}
		if err := h.service.PinFileChunk(r.Context(), computerID, digest, data); err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusCreated, map[string]string{"digest": digest})
	case http.MethodGet:
		data, err := h.service.GetFileChunk(r.Context(), computerID, digest)
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read chunk"})
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

func (h *Handler) HandleFileCASRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		var input fileCASRootRequest
		if !decodeFileCASJSON(r, &input) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
			return
		}
		if !h.authorizeFileCAS(r, input.ComputerID, "event:append") {
			writeJSON(w, http.StatusForbidden, apiError{Error: "computer capability required"})
			return
		}
		manifest, err := filecas.ParseManifest([]byte(input.Manifest))
		if err != nil || manifest.ComputerID != input.ComputerID || input.HeadSequence < 0 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid file manifest"})
			return
		}
		if h == nil || h.service == nil || h.service.store == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "file storage unavailable"})
			return
		}
		// A root that names a chunk the host does not hold would restore a
		// file that cannot be read; refuse it so the guest sends it again.
		if missing, err := h.service.missingFileChunk(r.Context(), input.ComputerID, manifest); err != nil {
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to check the manifest's chunks"})
			return
		} else if missing != "" {
			writeJSON(w, http.StatusConflict, apiError{Error: "manifest names chunk " + missing + ", which the host does not hold; send it again"})
			return
		}
		manifestRef, err := h.service.pinFileManifest(input.ComputerID, manifest.Root, []byte(input.Manifest))
		if err == nil {
			err = h.service.store.RecordFileRoot(r.Context(), input.ComputerID, manifest.Root, manifestRef, input.HeadSequence)
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusCreated, map[string]string{"root": manifest.Root, "manifest_ref": manifestRef})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	computerID, root := strings.TrimSpace(r.URL.Query().Get("computer_id")), strings.TrimSpace(r.URL.Query().Get("root"))
	if !h.authorizeFileCAS(r, computerID, "event:read") {
		writeJSON(w, http.StatusForbidden, apiError{Error: "computer capability required"})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "file storage unavailable"})
		return
	}
	data, err := h.service.getFileManifest(computerID, root)
	if errors.Is(err, fs.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid file root"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// HandleFileCASWatermark reports the base a lost disk recovers from: the
// computer's newest snapshot root, as watermark_sequence (its head) and
// base_ref (its manifest root). It is read-only: vmctl's empty-store
// admission reads it as evidence.
func (h *Handler) HandleFileCASWatermark(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.service == nil || h.service.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "file storage unavailable"})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	computerID := strings.TrimSpace(r.URL.Query().Get("computer_id"))
	if !h.authorizeFileCAS(r, computerID, "event:read") {
		writeJSON(w, http.StatusForbidden, apiError{Error: "computer capability required"})
		return
	}
	seq, baseRef, err := h.service.store.RecoveryBase(r.Context(), computerID)
	if errors.Is(err, ErrNoWatermark) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read watermark"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watermark_sequence": seq, "base_ref": baseRef})
}

func (h *Handler) HandleFileCASRoots(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	computerID := strings.TrimSpace(r.URL.Query().Get("computer_id"))
	if !h.authorizeFileCAS(r, computerID, "event:read") {
		writeJSON(w, http.StatusForbidden, apiError{Error: "computer capability required"})
		return
	}
	if h == nil || h.service == nil || h.service.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "file storage unavailable"})
		return
	}
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 1000 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid limit"})
			return
		}
		limit = parsed
	}
	roots, err := h.service.store.LatestFileRoots(r.Context(), computerID, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list roots"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"roots": roots})
}

func (h *Handler) authorizeFileCAS(r *http.Request, computerID, scope string) bool {
	return h != nil && strings.TrimSpace(computerID) != "" && (trustedInternalCaller(r) || (h.eventAuth != nil && h.eventAuth.Authorize(r, computerID, scope) == nil))
}

func decodeFileCASJSON(r *http.Request, target any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return false
	}
	return decoder.Decode(&struct{}{}) == io.EOF
}
