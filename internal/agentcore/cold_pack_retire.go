package agentcore

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/store"
)

type retireColdPackRequest struct {
	ComputerID string                                   `json:"computer_id"`
	Batches    []computerevent.ColdPackRetireProjection `json:"batches"`
}

// HandleInternalStorageRetireColdPack trusts only the host to verify the
// archive. Validate the entire request before the first durable append.
func (h *APIHandler) HandleInternalStorageRetireColdPack(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if requireInternalRuntimeCaller(r) != nil {
		writeAPIJSON(w, http.StatusForbidden, apiError{Error: "host caller required"})
		return
	}
	if h == nil || h.rt == nil || h.rt.store == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "store unavailable"})
		return
	}
	var req retireColdPackRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil || d.Decode(new(json.RawMessage)) != io.EOF || len(req.Batches) < 1 || len(req.Batches) > 64 {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid retirement request"})
		return
	}
	req.ComputerID = strings.TrimSpace(req.ComputerID)
	if id := h.rt.TextureComputerID(); req.ComputerID == "" || id != "" && req.ComputerID != id {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid computer ID"})
		return
	}
	for _, b := range req.Batches {
		if b.ComputerID != req.ComputerID || b.Validate() != nil {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid retirement batch"})
			return
		}
	}
	report, err := h.rt.store.RetireColdPackBatches(r.Context(), req.Batches)
	if errors.Is(err, store.ErrColdPackComputerMismatch) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "computer mismatch"})
		return
	}
	if err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cold pack retirement failed"})
		return
	}
	writeAPIJSON(w, http.StatusOK, report)
}
