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

type paperObsIntegrityError struct {
	Error     string   `json:"error"`
	Anomalies []string `json:"anomalies"`
}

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
	if len(res.Anomalies) != 0 {
		log.Printf("corpusd: paper observations ledger integrity failure [%s, %s): %d anomalies", from.Format(time.RFC3339Nano), to.Format(time.RFC3339Nano), len(res.Anomalies))
		writeJSON(w, http.StatusInternalServerError, paperObsIntegrityError{
			Error:     "paper observation ledger integrity failure",
			Anomalies: res.Anomalies,
		})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// HandleInternalPaperObservationSnapshot serves a reproducible, read-only
// edition observation:
//   - When ?at=<RFC3339/RFC3339Nano> is explicitly supplied: refuses future
//     timestamps (400), looks up the exact verified durable ledger cutoff
//     preserving fractional precision (200), and fails closed with explicit
//     409 unavailable on a ledger miss — never inferring an exact historical
//     slot from a caller-supplied clock against mutable live state.
//   - When ?at is omitted: acquires one consistent live REPEATABLE READ READ
//     ONLY snapshot via ObservePaperEditionNow and returns 200 (or 503 if
//     unavailable due to scan cap or corrupt interval data).
func (h *Handler) HandleInternalPaperObservationSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	requestNow := h.service.paperObsNow()
	rawAt := strings.TrimSpace(r.URL.Query().Get("at"))
	rawWS := strings.TrimSpace(r.URL.Query().Get("window_start"))
	var explicitWindowStart time.Time
	if rawWS != "" {
		parsed, err := parsePaperTimestamp(rawWS)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid window_start timestamp"})
			return
		}
		explicitWindowStart = parsed
	}

	if rawAt == "" {
		if !explicitWindowStart.IsZero() && !requestNow.After(explicitWindowStart) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "window_start must be before now"})
			return
		}
		rec, err := h.service.ObservePaperEditionNow(r.Context(), explicitWindowStart, "", false)
		if err != nil {
			log.Printf("corpusd: paper observation live snapshot: %v", err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to observe paper snapshot"})
			return
		}
		if rec.Edition != nil && rec.Edition.Status != PaperEditionObserved {
			writeJSON(w, http.StatusServiceUnavailable, rec)
			return
		}
		writeJSON(w, http.StatusOK, rec)
		return
	}

	at, err := parsePaperTimestamp(rawAt)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid at timestamp"})
		return
	}
	if at.After(requestNow) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "at must not be in the future"})
		return
	}
	windowStart := at.Add(-DefaultPaperEditionInterval)
	if !explicitWindowStart.IsZero() {
		windowStart = explicitWindowStart
	}
	if !at.After(windowStart) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "window_start must be before at"})
		return
	}

	// Caller-supplied ?at= is strictly verified-ledger lookup (preserving exact
	// nanosecond precision):
	//   - ledger read error -> 500 (never silently swallowed as a miss)
	//   - recorded observed cutoff -> 200 with exact verified ledger record
	//   - recorded unavailable cutoff -> 503 with exact verified ledger record
	//     (preserving its original content_sha256 and unavailable_reason)
	//   - unrecorded slot -> 409 unavailable (never infer historical slot from
	//     mutable live state)
	qres, rerr := h.service.ReadPaperObservations(at, at.Add(time.Nanosecond), PaperObservationKindEditionCutoff, 0)
	if rerr != nil {
		log.Printf("corpusd: paper observation ledger lookup at %s: %v", at.Format(time.RFC3339Nano), rerr)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read paper observation ledger"})
		return
	}
	if len(qres.Anomalies) != 0 {
		log.Printf("corpusd: paper observation ledger integrity failure at %s: %d anomalies", at.Format(time.RFC3339Nano), len(qres.Anomalies))
		writeJSON(w, http.StatusInternalServerError, paperObsIntegrityError{
			Error:     "paper observation ledger integrity failure",
			Anomalies: qres.Anomalies,
		})
		return
	}
	for _, rec := range qres.Records {
		recSlot, perr := parsePaperTimestamp(rec.SlotClock)
		if perr != nil || !recSlot.Equal(at) || rec.Edition == nil {
			continue
		}
		if rec.Edition.Status == PaperEditionObserved {
			writeJSON(w, http.StatusOK, rec)
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, rec)
		return
	}

	missBacklog := &PaperBacklogObservation{
		Status:        PaperBacklogMissing,
		MissingReason: "historical_clock_no_live_backlog",
		ComputerID:    h.service.paperObsScope().ComputerID,
		ObservedAt:    requestNow.Format(time.RFC3339Nano),
	}
	rec, err := h.service.finalizeUnavailableEditionRecord(at, requestNow, windowStart, "historical_unversioned_history_unavailable", missBacklog)
	if err != nil {
		log.Printf("corpusd: paper observation unavailable snapshot: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to build unavailable paper snapshot"})
		return
	}
	writeJSON(w, http.StatusConflict, rec)
}
