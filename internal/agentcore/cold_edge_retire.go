package agentcore

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/store"
)

type retireColdEdgesRequest struct {
	DryRun     bool                                     `json:"dry_run"`
	ComputerID string                                   `json:"computer_id"`
	Batches    []computerevent.ColdEdgeRetireProjection `json:"batches"`
}

func (h *APIHandler) HandleInternalStorageRetireColdEdges(w http.ResponseWriter, r *http.Request) {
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
	var req retireColdEdgesRequest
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
	if err := h.rt.store.ValidateColdEdgeBatches(r.Context(), req.Batches); err != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid retirement batches"})
		return
	}
	var summary store.RetireColdEdgeReport
	for _, b := range req.Batches {
		summary.Batches++
		summary.CandidateEdges += len(b.EdgeIDs)
		if b.ComputerID != req.ComputerID {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid retirement batch"})
			return
		}
	}
	if req.DryRun {
		writeAPIJSON(w, http.StatusOK, summary)
		return
	}
	report, err := h.rt.store.RetireColdEdgeBatches(r.Context(), req.Batches)
	if err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cold edge retirement failed"})
		return
	}
	writeAPIJSON(w, http.StatusOK, report)
}
