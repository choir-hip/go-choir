package platform

// Host-internal read-only HTTP routes for fixed-clock Paper observations
// (GAP-N0-6). Admits trustedInternalCaller ONLY (never guest-reachable, never
// mutates publications or wakes computers/models).

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/server"
)

const (
	PaperObservationsPath        = "/internal/platform/paper-observations"
	PaperObservationSnapshotPath = "/internal/platform/paper-observations/snapshot"
)

// RegisterPaperObservationRoutes registers the host-internal read-only Paper
// observation routes on corpusd.
func RegisterPaperObservationRoutes(s *server.Server, h *Handler) {
	s.HandleFunc(PaperObservationsPath, h.HandleInternalPaperObservations)
	s.HandleFunc(PaperObservationSnapshotPath, h.HandleInternalPaperObservationSnapshot)
}

// HandleInternalPaperObservations serves durable fixed-clock Paper observations
// over [from, to) UTC with explicit missing-slot coverage.
func (h *Handler) HandleInternalPaperObservations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	now := time.Now().UTC()
	to := now
	if rawTo := strings.TrimSpace(r.URL.Query().Get("to")); rawTo != "" {
		parsed, err := parsePaperTimestamp(rawTo)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid to timestamp"})
			return
		}
		to = parsed
	}
	from := to.Add(-24 * time.Hour)
	if rawFrom := strings.TrimSpace(r.URL.Query().Get("from")); rawFrom != "" {
		parsed, err := parsePaperTimestamp(rawFrom)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid from timestamp"})
			return
		}
		from = parsed
	}
	if !to.After(from) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "to must be after from"})
		return
	}
	if to.Sub(from) > paperObsMaxQuerySpan {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "query window exceeds 31 days"})
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind != "" && kind != "all" && kind != PaperObservationKindEditionCutoff && kind != PaperObservationKindBacklogSample {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid kind"})
		return
	}
	limit := 0
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "limit must be a non-negative integer"})
			return
		}
		limit = n
	}

	res, err := h.service.ReadPaperObservations(from, to, kind, limit)
	if err != nil {
		log.Printf("corpusd: read paper observations: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read paper observations"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// HandleInternalPaperObservationSnapshot serves a reproducible, read-only
// fixed-clock edition snapshot as of ?at=<RFC3339> (default now UTC), with
// optional ?window_start=<RFC3339> (default at - 1h). It never writes to the
// ledger, never wakes the Paper computer, and never fabricates live backlog.
func (h *Handler) HandleInternalPaperObservationSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	at := time.Now().UTC()
	if rawAt := strings.TrimSpace(r.URL.Query().Get("at")); rawAt != "" {
		parsed, err := parsePaperTimestamp(rawAt)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid at timestamp"})
			return
		}
		at = parsed
	}
	windowStart := at.Add(-DefaultPaperEditionInterval)
	if rawWS := strings.TrimSpace(r.URL.Query().Get("window_start")); rawWS != "" {
		parsed, err := parsePaperTimestamp(rawWS)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid window_start timestamp"})
			return
		}
		windowStart = parsed
	}
	if !at.After(windowStart) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "window_start must be before at"})
		return
	}

	rec, err := h.service.ObservePaperEditionCutoff(r.Context(), at, windowStart, "", false)
	if err != nil {
		log.Printf("corpusd: paper observation snapshot: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to observe paper snapshot"})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}
