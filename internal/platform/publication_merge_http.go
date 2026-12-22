package platform

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
)

// HandleInternalMergePublication serves POST PublicationMergeInternalPath.
// Only a host-internal caller (the proxy, after its operator gate) reaches
// it; guests and ordinary callers fail closed with 403.
func (h *Handler) HandleInternalMergePublication(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	var req MergeDuplicateRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid merge request"})
		return
	}
	if err := req.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "platform service unavailable"})
		return
	}
	resp, err := h.service.MergeDuplicatePublication(r.Context(), req)
	if err != nil {
		if errors.Is(err, ErrPublicationNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: err.Error()})
			return
		}
		if errors.Is(err, ErrPublicationMergeRefused) {
			writeJSON(w, http.StatusConflict, apiError{Error: err.Error()})
			return
		}
		log.Printf("corpusd: merge publication: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to merge publication"})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandleInternalUnmergePublication serves POST PublicationUnmergeInternalPath.
func (h *Handler) HandleInternalUnmergePublication(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	var req UnmergeDuplicateRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid unmerge request"})
		return
	}
	if err := req.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "platform service unavailable"})
		return
	}
	resp, err := h.service.UnmergeDuplicatePublication(r.Context(), req)
	if err != nil {
		if errors.Is(err, ErrPublicationNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: err.Error()})
			return
		}
		if errors.Is(err, ErrPublicationMergeRefused) {
			writeJSON(w, http.StatusConflict, apiError{Error: err.Error()})
			return
		}
		log.Printf("corpusd: unmerge publication: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to unmerge publication"})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
