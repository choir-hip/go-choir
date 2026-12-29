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
	now := h.service.paperObsNow()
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
// optional ?window_start=<RFC3339> (default at - 1h). Future timestamps are
// refused (400). Historical timestamps beyond the live window return an exact
// verified recorded ledger cutoff when present (200), or explicit 409
// unavailable instead of reconstructing unversioned history.
func (h *Handler) HandleInternalPaperObservationSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	now := h.service.paperObsNow()
	at := now
	if rawAt := strings.TrimSpace(r.URL.Query().Get("at")); rawAt != "" {
		parsed, err := parsePaperTimestamp(rawAt)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid at timestamp"})
			return
		}
		at = parsed
	}
	if at.After(now) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "at must not be in the future"})
		return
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

	// For historical clocks beyond the live capture window, return a verified
	// durable ledger record if one exists at exact slot_clock == at; otherwise
	// fail closed with explicit 409 unavailable instead of reconstructing
	// unversioned choir.publication history.
	if now.Sub(at) > paperObsLiveWindow {
		if qres, err := h.service.ReadPaperObservations(at, at.Add(time.Second), PaperObservationKindEditionCutoff, 1); err == nil {
			wantClock := at.Format(time.RFC3339)
			for _, rec := range qres.Records {
				if rec.SlotClock == wantClock && rec.Edition != nil && rec.Edition.Status == PaperEditionObserved {
					writeJSON(w, http.StatusOK, rec)
					return
				}
			}
		}
		rec, err := h.service.ObservePaperEditionCutoff(r.Context(), at, windowStart, "", false)
		if err != nil {
			log.Printf("corpusd: paper observation historical unavailable: %v", err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to observe paper snapshot"})
			return
		}
		writeJSON(w, http.StatusConflict, rec)
		return
	}

	rec, err := h.service.ObservePaperEditionCutoff(r.Context(), at, windowStart, "", false)
	if err != nil {
		log.Printf("corpusd: paper observation snapshot: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to observe paper snapshot"})
		return
	}
	if rec.Edition != nil && rec.Edition.Status != PaperEditionObserved {
		writeJSON(w, http.StatusServiceUnavailable, rec)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}
