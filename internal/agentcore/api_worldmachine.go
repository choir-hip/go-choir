package agentcore

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/store"
)

// K9 Station WM3b: read-only GET /api/worldmachine/replay route serving the
// authenticated owner's computer *worldmachine.Snapshot JSON for reproducible
// chronological Brier replay verification (compatible with prove-wm3-lane-ci),
// and owner-authenticated GET/POST/DELETE /api/worldmachine/ci-schedule for
// managing the durable wm_ci_due poll & settlement schedule.

// wmReplayMaxResponseBytes caps the serialized snapshot response size so a
// runaway store cannot exhaust memory or response budgets on one GET.
const wmReplayMaxResponseBytes = 16 << 20

const wmCIScheduleMaxBodyBytes = 4 << 10

// HandleWorldMachineReplay serves GET /api/worldmachine/replay.
// Strictly read-only, authenticated via authenticateUser (owner-scoped), bound
// to this computer's TextureComputerID (never trusts caller-supplied owner or
// computer query parameters), and bounded in response size.
func (h *APIHandler) HandleWorldMachineReplay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	ownerID, err := authenticateUser(r)
	if err != nil {
		writeAPIJSON(w, http.StatusUnauthorized, apiError{Error: "authentication required"})
		return
	}
	rt := h.rt
	if rt == nil || rt.store == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "store unavailable"})
		return
	}
	computerID := rt.TextureComputerID()
	snap, err := rt.store.WorldMachine(ownerID, computerID).Snapshot(r.Context())
	if err != nil {
		log.Printf("runtime api: worldmachine replay: %v", err)
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load world-machine snapshot"})
		return
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		log.Printf("runtime api: worldmachine replay marshal: %v", err)
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to serialize world-machine snapshot"})
		return
	}
	if len(raw) > wmReplayMaxResponseBytes {
		writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "world-machine snapshot exceeds replay response bound"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

type wmCISchedulePostRequest struct {
	IntervalSeconds int64 `json:"interval_seconds,omitempty"`
}

// HandleWorldMachineCISchedule serves GET/POST/DELETE /api/worldmachine/ci-schedule.
// Authenticated via authenticateUser (owner-scoped) and bound to this
// computer's TextureComputerID:
//   - GET returns the computer's choir.wm_ci_schedule state (or {"active": false}).
//   - POST starts or restarts the durable wm_ci_due schedule (default 5m,
//     clamped to [60s, 24h]).
//   - DELETE stops the schedule cleanly (invalidating any pending wake).
func (h *APIHandler) HandleWorldMachineCISchedule(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ownerID, err := authenticateUser(r)
	if err != nil {
		writeAPIJSON(w, http.StatusUnauthorized, apiError{Error: "authentication required"})
		return
	}
	rt := h.rt
	if rt == nil || rt.store == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "store unavailable"})
		return
	}
	computerID := rt.TextureComputerID()

	switch r.Method {
	case http.MethodGet:
		sched, err := rt.store.GetWMCISchedule(wmCIScheduleCustodianRead(r.Context()), ownerID, store.DefaultWMCIScheduleID)
		if errors.Is(err, store.ErrNotFound) {
			writeAPIJSON(w, http.StatusOK, map[string]any{
				"active":      false,
				"computer_id": computerID,
			})
			return
		}
		if err != nil {
			log.Printf("runtime api: worldmachine ci-schedule get: %v", err)
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load lane-ci schedule"})
			return
		}
		writeAPIJSON(w, http.StatusOK, map[string]any{
			"active":      sched.State == store.WMCIScheduleActive,
			"overdue":     wmCIScheduleOverdue(sched, rt.wmCINow()),
			"computer_id": computerID,
			"schedule":    sched,
		})

	case http.MethodPost:
		var req wmCISchedulePostRequest
		if r.Body != nil {
			body, readErr := io.ReadAll(io.LimitReader(r.Body, wmCIScheduleMaxBodyBytes+1))
			if readErr != nil {
				writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "failed to read request body"})
				return
			}
			if len(body) > wmCIScheduleMaxBodyBytes {
				writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "request body too large"})
				return
			}
			if len(strings.TrimSpace(string(body))) > 0 {
				if err := decodeStrict(body, &req); err != nil {
					writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid JSON body"})
					return
				}
			}
		}
		if req.IntervalSeconds < 0 {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "interval_seconds must be non-negative"})
			return
		}
		interval := time.Duration(req.IntervalSeconds) * time.Second
		sched, err := rt.StartWMCISchedule(r.Context(), ownerID, computerID, interval)
		if err != nil {
			log.Printf("runtime api: worldmachine ci-schedule start: %v", err)
			writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: err.Error()})
			return
		}
		writeAPIJSON(w, http.StatusOK, map[string]any{
			"active":      sched.State == store.WMCIScheduleActive,
			"computer_id": computerID,
			"schedule":    sched,
		})

	case http.MethodDelete:
		reason := strings.TrimSpace(r.URL.Query().Get("reason"))
		if reason == "" {
			reason = "stopped by owner"
		}
		sched, err := rt.StopWMCISchedule(r.Context(), ownerID, reason)
		if errors.Is(err, store.ErrNotFound) {
			writeAPIJSON(w, http.StatusNotFound, apiError{Error: "no lane-ci schedule"})
			return
		}
		if err != nil {
			log.Printf("runtime api: worldmachine ci-schedule stop: %v", err)
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to stop lane-ci schedule"})
			return
		}
		writeAPIJSON(w, http.StatusOK, map[string]any{
			"active":      false,
			"computer_id": computerID,
			"schedule":    sched,
		})

	default:
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
	}
}
