package agentcore

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// K9 Stations WM3b & WM5:
//   - GET /api/worldmachine/replay: read-only authenticated snapshot export
//   - GET/POST/DELETE /api/worldmachine/ci-schedule: durable wm_ci_due schedule
//   - GET /api/worldmachine/tree: read-only hierarchical Autopaper newsroom tree
//   - POST /api/worldmachine/beats: owner-authenticated sparse beat seed route

// wmReplayMaxResponseBytes caps the serialized snapshot response size so a
// runaway store cannot exhaust memory or response budgets on one GET.
var wmReplayMaxResponseBytes = 16 << 20

// wmTreeMaxResponseBytes caps the serialized newsroom tree response size.
var wmTreeMaxResponseBytes = 4 << 20

const wmCIScheduleMaxBodyBytes = 4 << 10

var errWMPayloadTooLarge = errors.New("world-machine response exceeds byte bound")

// wmLimitedBuffer is a bounded io.Writer that aborts incremental item-by-item
// JSON writes immediately as soon as encoded output would exceed limit bytes,
// avoiding whole-tree or whole-snapshot marshaling allocation on overflow.
type wmLimitedBuffer struct {
	buf        bytes.Buffer
	limit      int
	writeCount int
}

func (b *wmLimitedBuffer) Write(p []byte) (int, error) {
	b.writeCount++
	if b.buf.Len()+len(p) > b.limit {
		return 0, errWMPayloadTooLarge
	}
	return b.buf.Write(p)
}

func (b *wmLimitedBuffer) writeString(s string) error {
	_, err := b.Write([]byte(s))
	return err
}

func (b *wmLimitedBuffer) writeJSONValue(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = b.Write(raw)
	return err
}

func writeJSONSliceBounded[T any](lb *wmLimitedBuffer, items []T) error {
	if err := lb.writeString(`[`); err != nil {
		return err
	}
	for i, item := range items {
		if i > 0 {
			if err := lb.writeString(`,`); err != nil {
				return err
			}
		}
		if err := lb.writeJSONValue(item); err != nil {
			return err
		}
	}
	return lb.writeString(`]`)
}

func writeJSONMapBounded[V any](lb *wmLimitedBuffer, fieldName string, m map[string]V, needComma *bool) error {
	if *needComma {
		if err := lb.writeString(`,`); err != nil {
			return err
		}
	}
	*needComma = true
	if err := lb.writeJSONValue(fieldName); err != nil {
		return err
	}
	if m == nil {
		return lb.writeString(`:null`)
	}
	if err := lb.writeString(`:{`); err != nil {
		return err
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for i, k := range keys {
		if i > 0 {
			if err := lb.writeString(`,`); err != nil {
				return err
			}
		}
		if err := lb.writeJSONValue(k); err != nil {
			return err
		}
		if err := lb.writeString(`:`); err != nil {
			return err
		}
		if err := lb.writeJSONValue(m[k]); err != nil {
			return err
		}
	}
	return lb.writeString(`}`)
}

func writeNewsroomNodeBounded(lb *wmLimitedBuffer, node worldmachine.NewsroomNodeView) error {
	if err := lb.writeString(`{"entity_id":`); err != nil {
		return err
	}
	if err := lb.writeJSONValue(node.EntityID); err != nil {
		return err
	}
	if err := lb.writeString(`,"role":`); err != nil {
		return err
	}
	if err := lb.writeJSONValue(node.Role); err != nil {
		return err
	}
	if node.Label != "" {
		if err := lb.writeString(`,"label":`); err != nil {
			return err
		}
		if err := lb.writeJSONValue(node.Label); err != nil {
			return err
		}
	}
	if node.Slug != "" {
		if err := lb.writeString(`,"slug":`); err != nil {
			return err
		}
		if err := lb.writeJSONValue(node.Slug); err != nil {
			return err
		}
	}
	if node.ParentEntityID != "" {
		if err := lb.writeString(`,"parent_entity_id":`); err != nil {
			return err
		}
		if err := lb.writeJSONValue(node.ParentEntityID); err != nil {
			return err
		}
	}
	if node.Emergent {
		if err := lb.writeString(`,"emergent":true`); err != nil {
			return err
		}
	}
	if node.Lifecycle != "" {
		if err := lb.writeString(`,"lifecycle":`); err != nil {
			return err
		}
		if err := lb.writeJSONValue(node.Lifecycle); err != nil {
			return err
		}
	}
	if node.BeatOrigin != "" {
		if err := lb.writeString(`,"beat_origin":`); err != nil {
			return err
		}
		if err := lb.writeJSONValue(node.BeatOrigin); err != nil {
			return err
		}
	}
	if node.FoldedStoryCount != 0 {
		if err := lb.writeString(`,"folded_story_count":`); err != nil {
			return err
		}
		if err := lb.writeJSONValue(node.FoldedStoryCount); err != nil {
			return err
		}
	}
	if node.WakeEligible != nil {
		if err := lb.writeString(`,"wake_eligible":`); err != nil {
			return err
		}
		if err := lb.writeJSONValue(*node.WakeEligible); err != nil {
			return err
		}
	}
	if len(node.TopicEntities) > 0 {
		if err := lb.writeString(`,"topic_entities":`); err != nil {
			return err
		}
		if err := writeJSONSliceBounded(lb, node.TopicEntities); err != nil {
			return err
		}
	}
	if len(node.TopicTags) > 0 {
		if err := lb.writeString(`,"topic_tags":`); err != nil {
			return err
		}
		if err := writeJSONSliceBounded(lb, node.TopicTags); err != nil {
			return err
		}
	}
	if len(node.OwnLessons) > 0 {
		if err := lb.writeString(`,"own_lessons":`); err != nil {
			return err
		}
		if err := writeJSONSliceBounded(lb, node.OwnLessons); err != nil {
			return err
		}
	}
	if node.InheritedLessonCount != 0 {
		if err := lb.writeString(`,"inherited_lesson_count":`); err != nil {
			return err
		}
		if err := lb.writeJSONValue(node.InheritedLessonCount); err != nil {
			return err
		}
	}
	if err := lb.writeString(`,"active_forecasts":`); err != nil {
		return err
	}
	if err := lb.writeJSONValue(node.ActiveForecasts); err != nil {
		return err
	}
	if err := lb.writeString(`,"calibration":`); err != nil {
		return err
	}
	if err := lb.writeJSONValue(node.Calibration); err != nil {
		return err
	}
	if err := lb.writeString(`,"trust":`); err != nil {
		return err
	}
	if err := lb.writeJSONValue(node.Trust); err != nil {
		return err
	}
	if err := lb.writeString(`,"recent_casts":`); err != nil {
		return err
	}
	if err := lb.writeJSONValue(node.RecentCasts); err != nil {
		return err
	}
	if len(node.SubBeats) > 0 {
		if err := lb.writeString(`,"sub_beats":[`); err != nil {
			return err
		}
		for i, sub := range node.SubBeats {
			if i > 0 {
				if err := lb.writeString(`,`); err != nil {
					return err
				}
			}
			if err := writeNewsroomNodeBounded(lb, sub); err != nil {
				return err
			}
		}
		if err := lb.writeString(`]`); err != nil {
			return err
		}
	}
	if len(node.Stories) > 0 {
		if err := lb.writeString(`,"stories":[`); err != nil {
			return err
		}
		for i, st := range node.Stories {
			if i > 0 {
				if err := lb.writeString(`,`); err != nil {
					return err
				}
			}
			if err := writeNewsroomNodeBounded(lb, st); err != nil {
				return err
			}
		}
		if err := lb.writeString(`]`); err != nil {
			return err
		}
	}
	if len(node.FoldedStories) > 0 {
		if err := lb.writeString(`,"folded_stories":[`); err != nil {
			return err
		}
		for i, st := range node.FoldedStories {
			if i > 0 {
				if err := lb.writeString(`,`); err != nil {
					return err
				}
			}
			if err := writeNewsroomNodeBounded(lb, st); err != nil {
				return err
			}
		}
		if err := lb.writeString(`]`); err != nil {
			return err
		}
	}
	return lb.writeString(`}`)
}

func encodeNewsroomTreeBoundedInto(lb *wmLimitedBuffer, computerID string, tree worldmachine.NewsroomTreeView) error {
	if err := lb.writeString(`{"computer_id":`); err != nil {
		return err
	}
	if err := lb.writeJSONValue(computerID); err != nil {
		return err
	}
	if err := lb.writeString(`,"tree":{"bootstrapped":`); err != nil {
		return err
	}
	if err := lb.writeJSONValue(tree.Bootstrapped); err != nil {
		return err
	}
	if tree.Front != nil {
		if err := lb.writeString(`,"front":`); err != nil {
			return err
		}
		if err := writeNewsroomNodeBounded(lb, *tree.Front); err != nil {
			return err
		}
	}
	if len(tree.Beats) > 0 {
		if err := lb.writeString(`,"beats":[`); err != nil {
			return err
		}
		for i, beat := range tree.Beats {
			if i > 0 {
				if err := lb.writeString(`,`); err != nil {
					return err
				}
			}
			if err := writeNewsroomNodeBounded(lb, beat); err != nil {
				return err
			}
		}
		if err := lb.writeString(`]`); err != nil {
			return err
		}
	}
	if tree.Offbeats != nil {
		if err := lb.writeString(`,"offbeats":`); err != nil {
			return err
		}
		if err := writeNewsroomNodeBounded(lb, *tree.Offbeats); err != nil {
			return err
		}
	}
	if len(tree.OrphanStories) > 0 {
		if err := lb.writeString(`,"orphan_stories":[`); err != nil {
			return err
		}
		for i, st := range tree.OrphanStories {
			if i > 0 {
				if err := lb.writeString(`,`); err != nil {
					return err
				}
			}
			if err := writeNewsroomNodeBounded(lb, st); err != nil {
				return err
			}
		}
		if err := lb.writeString(`]`); err != nil {
			return err
		}
	}
	if len(tree.PendingOffbeatClusters) > 0 {
		if err := lb.writeString(`,"pending_offbeat_clusters":`); err != nil {
			return err
		}
		if err := writeJSONSliceBounded(lb, tree.PendingOffbeatClusters); err != nil {
			return err
		}
	}
	if len(tree.RecentSurpriseCasts) > 0 {
		if err := lb.writeString(`,"recent_surprise_casts":`); err != nil {
			return err
		}
		if err := writeJSONSliceBounded(lb, tree.RecentSurpriseCasts); err != nil {
			return err
		}
	}
	if err := lb.writeString(`,"total_nodes":`); err != nil {
		return err
	}
	if err := lb.writeJSONValue(tree.TotalNodes); err != nil {
		return err
	}
	if err := lb.writeString(`,"total_beats":`); err != nil {
		return err
	}
	if err := lb.writeJSONValue(tree.TotalBeats); err != nil {
		return err
	}
	if err := lb.writeString(`,"total_stories":`); err != nil {
		return err
	}
	if err := lb.writeJSONValue(tree.TotalStories); err != nil {
		return err
	}
	return lb.writeString(`}}`)
}

// encodeNewsroomTreeBounded incrementally streams the newsroom tree JSON
// element-by-element into a bounded buffer, returning errWMPayloadTooLarge
// immediately on the item that would cross maxBytes.
func encodeNewsroomTreeBounded(computerID string, tree worldmachine.NewsroomTreeView, maxBytes int) ([]byte, int, error) {
	if maxBytes <= 0 {
		return nil, 0, errWMPayloadTooLarge
	}
	lb := &wmLimitedBuffer{limit: maxBytes}
	if err := encodeNewsroomTreeBoundedInto(lb, computerID, tree); err != nil {
		return nil, lb.writeCount, err
	}
	return lb.buf.Bytes(), lb.writeCount, nil
}

func encodeWorldMachineReplayBoundedInto(lb *wmLimitedBuffer, snap *worldmachine.Snapshot) error {
	if snap == nil {
		return lb.writeString(`null`)
	}
	if err := lb.writeString(`{`); err != nil {
		return err
	}
	needComma := false
	if err := writeJSONMapBounded(lb, "Entities", snap.Entities, &needComma); err != nil {
		return err
	}
	if err := writeJSONMapBounded(lb, "Sources", snap.Sources, &needComma); err != nil {
		return err
	}
	if err := writeJSONMapBounded(lb, "Events", snap.Events, &needComma); err != nil {
		return err
	}
	if err := writeJSONMapBounded(lb, "Backings", snap.Backings, &needComma); err != nil {
		return err
	}
	if err := writeJSONMapBounded(lb, "Citations", snap.Citations, &needComma); err != nil {
		return err
	}
	if err := writeJSONMapBounded(lb, "Supersessions", snap.Supersessions, &needComma); err != nil {
		return err
	}
	if err := writeJSONMapBounded(lb, "Settlements", snap.Settlements, &needComma); err != nil {
		return err
	}
	return lb.writeString(`}`)
}

// encodeWorldMachineReplayBounded incrementally streams Snapshot's top-level
// maps entry-by-entry into a bounded buffer, returning errWMPayloadTooLarge
// immediately on the entry that would cross maxBytes.
func encodeWorldMachineReplayBounded(snap *worldmachine.Snapshot, maxBytes int) ([]byte, int, error) {
	if maxBytes <= 0 {
		return nil, 0, errWMPayloadTooLarge
	}
	lb := &wmLimitedBuffer{limit: maxBytes}
	if err := encodeWorldMachineReplayBoundedInto(lb, snap); err != nil {
		return nil, lb.writeCount, err
	}
	return lb.buf.Bytes(), lb.writeCount, nil
}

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
	snap, release, err := rt.store.WorldMachine(ownerID, computerID).AcquireSharedSnapshot(r.Context())
	if err != nil {
		log.Printf("runtime api: worldmachine replay: %v", err)
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load world-machine snapshot"})
		return
	}
	defer release()
	raw, _, err := encodeWorldMachineReplayBounded(snap, wmReplayMaxResponseBytes)
	if err != nil {
		if errors.Is(err, errWMPayloadTooLarge) {
			writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "world-machine snapshot exceeds replay response bound"})
			return
		}
		log.Printf("runtime api: worldmachine replay marshal: %v", err)
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to serialize world-machine snapshot"})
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

// HandleWorldMachineTree serves GET /api/worldmachine/tree.
// Strictly read-only, authenticated via authenticateUser (owner-scoped), bound
// to this computer's TextureComputerID (never trusts caller-supplied owner or
// computer query parameters), Cache-Control: no-store, bounded in response size,
// and blocked from management product_api by the /api/worldmachine/ prefix rule.
func (h *APIHandler) HandleWorldMachineTree(w http.ResponseWriter, r *http.Request) {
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
	snap, release, err := rt.store.WorldMachine(ownerID, computerID).AcquireSharedSnapshot(wmKernelContext(r.Context()))
	if err != nil {
		log.Printf("runtime api: worldmachine tree: %v", err)
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load world-machine snapshot"})
		return
	}
	defer release()
	tree := worldmachine.NewsroomTreeSnapshot(snap)
	raw, _, err := encodeNewsroomTreeBounded(computerID, tree, wmTreeMaxResponseBytes)
	if err != nil {
		if errors.Is(err, errWMPayloadTooLarge) {
			writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "newsroom tree exceeds response bound"})
			return
		}
		log.Printf("runtime api: worldmachine tree marshal: %v", err)
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to serialize newsroom tree"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

type wmAnonConsentPostRequest struct {
	MinK   int    `json:"min_k,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// HandleWorldMachineAnonAggregateConsent serves
// GET/POST/DELETE /api/worldmachine/anon-aggregate-consent (K9 Station WM8).
// Owner-authenticated via authenticateUser, bound to rt.TextureComputerID(),
// Cache-Control: no-store, and blocked from desk product_api by the
// /api/worldmachine/ prefix rule.
//   - GET returns the current tape-folded consent state (default opted_in: false).
//   - POST records an explicit opt-in owner act on the tape (min_k >= 5).
//   - DELETE records an explicit opt-out owner act on the tape.
func (h *APIHandler) HandleWorldMachineAnonAggregateConsent(w http.ResponseWriter, r *http.Request) {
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
		state, err := rt.AnonAggregateConsent(r.Context(), ownerID, computerID)
		if err != nil {
			log.Printf("runtime api: worldmachine anon-aggregate-consent get: %v", err)
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read anonymous aggregate consent"})
			return
		}
		writeAPIJSON(w, http.StatusOK, state)

	case http.MethodPost:
		var req wmAnonConsentPostRequest
		if r.Body != nil {
			body, readErr := io.ReadAll(io.LimitReader(r.Body, wmAnonConsentMaxBodyBytes+1))
			if readErr != nil {
				writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "failed to read request body"})
				return
			}
			if len(body) > wmAnonConsentMaxBodyBytes {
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
		if req.MinK != 0 && req.MinK < worldmachine.MinAnonAggregateK {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "min_k must be at least 5"})
			return
		}
		state, err := rt.SetAnonAggregateConsent(r.Context(), ownerID, computerID, true, req.MinK, req.Reason)
		if err != nil {
			if errors.Is(err, worldmachine.ErrInvalidInput) {
				writeAPIJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
				return
			}
			log.Printf("runtime api: worldmachine anon-aggregate-consent opt-in: %v", err)
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to record opt-in consent"})
			return
		}
		writeAPIJSON(w, http.StatusOK, state)

	case http.MethodDelete:
		reason := strings.TrimSpace(r.URL.Query().Get("reason"))
		if reason == "" {
			reason = "opted out by owner"
		}
		state, err := rt.SetAnonAggregateConsent(r.Context(), ownerID, computerID, false, worldmachine.DefaultAnonAggregateMinK, reason)
		if err != nil {
			log.Printf("runtime api: worldmachine anon-aggregate-consent opt-out: %v", err)
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to record opt-out consent"})
			return
		}
		writeAPIJSON(w, http.StatusOK, state)

	default:
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
	}
}

const wmBeatSeedMaxBodyBytes = 64 << 10

type wmBeatSeedSpecRequest struct {
	Slug          string   `json:"slug"`
	Label         string   `json:"label,omitempty"`
	TopicEntities []string `json:"topic_entities,omitempty"`
	TopicTags     []string `json:"topic_tags,omitempty"`
}

type wmBeatSeedPostRequest struct {
	Beats   []wmBeatSeedSpecRequest `json:"beats"`
	Origin  string                  `json:"origin,omitempty"`
	SeedRef string                  `json:"seed_ref,omitempty"`
}

// HandleWorldMachineBeats serves POST /api/worldmachine/beats.
// Owner-authenticated via authenticateUser, bound to rt.TextureComputerID(),
// Cache-Control: no-store, strict JSON (DisallowUnknownFields, bounded body),
// and blocked from desk product_api by the /api/worldmachine/ prefix rule.
// It idempotently registers only the sparse requested beat spine (plus any
// missing path ancestors, never sibling beats) with beat_origin metadata and
// returns the registered beat IDs and a current tree summary.
func (h *APIHandler) HandleWorldMachineBeats(w http.ResponseWriter, r *http.Request) {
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
	if r.Method != http.MethodPost {
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	var req wmBeatSeedPostRequest
	if r.Body == nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "request body is required"})
		return
	}
	body, readErr := io.ReadAll(io.LimitReader(r.Body, wmBeatSeedMaxBodyBytes+1))
	if readErr != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "failed to read request body"})
		return
	}
	if len(body) > wmBeatSeedMaxBodyBytes {
		writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "request body too large"})
		return
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "request body is required"})
		return
	}
	if err := decodeStrict(body, &req); err != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid JSON body"})
		return
	}
	if len(req.Beats) == 0 {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "beats is required"})
		return
	}
	origin := worldmachine.BeatOrigin(strings.TrimSpace(req.Origin))
	if origin == "" {
		origin = worldmachine.BeatOriginOwnerSeed
	}
	if origin != worldmachine.BeatOriginOwnerSeed && origin != worldmachine.BeatOriginOrgSeed {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "origin must be owner_seed or org_seed"})
		return
	}
	seedRef := strings.TrimSpace(req.SeedRef)

	specs := make([]worldmachine.NewsroomBeatSpec, 0, len(req.Beats))
	seenSlugs := make(map[string]bool, len(req.Beats))
	for _, b := range req.Beats {
		norm, err := worldmachine.NormalizeBeatSlug(b.Slug)
		if err != nil {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
			return
		}
		if strings.Count(norm, "/")+1 > 4 {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "beat slug exceeds depth bounds"})
			return
		}
		if seenSlugs[norm] {
			continue
		}
		seenSlugs[norm] = true
		specs = append(specs, worldmachine.NewsroomBeatSpec{
			Slug:          norm,
			Label:         strings.TrimSpace(b.Label),
			TopicEntities: append([]string(nil), b.TopicEntities...),
			TopicTags:     append([]string(nil), b.TopicTags...),
			BeatOrigin:    origin,
			SeedRef:       seedRef,
		})
	}
	// Register ancestors before descendants so a seeded parent's metadata is
	// written before any child bootstraps it as a bare intermediate.
	sort.SliceStable(specs, func(i, j int) bool {
		return strings.Count(specs[i].Slug, "/") < strings.Count(specs[j].Slug, "/")
	})

	now := time.Now().UTC()
	ids := make([]string, 0, len(specs))
	for _, spec := range specs {
		ent, err := rt.RegisterNewsroomBeat(r.Context(), ownerID, computerID, spec, now)
		if err != nil {
			if errors.Is(err, worldmachine.ErrInvalidInput) {
				writeAPIJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
				return
			}
			log.Printf("runtime api: worldmachine beats seed %s: %v", spec.Slug, err)
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to register beat"})
			return
		}
		if err := rt.RecordNewsroomBeatSeed(r.Context(), ownerID, computerID, ent.ID, now); err != nil {
			if errors.Is(err, worldmachine.ErrInvalidInput) {
				writeAPIJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
				return
			}
			log.Printf("runtime api: worldmachine beats seed lifecycle %s: %v", spec.Slug, err)
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to record beat seed lifecycle"})
			return
		}
		ids = append(ids, ent.ID)
	}
	sort.Strings(ids)
	tree, err := rt.WorldMachineNewsroomTree(r.Context(), ownerID, computerID)
	if err != nil {
		log.Printf("runtime api: worldmachine beats tree: %v", err)
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load newsroom tree"})
		return
	}
	beatIDs := make([]string, 0)
	var collectBeatIDs func([]worldmachine.NewsroomNodeView)
	collectBeatIDs = func(nodes []worldmachine.NewsroomNodeView) {
		for _, n := range nodes {
			if n.Role == worldmachine.NewsroomRoleBeat {
				beatIDs = append(beatIDs, n.EntityID)
			}
			collectBeatIDs(n.SubBeats)
		}
	}
	collectBeatIDs(tree.Beats)
	sort.Strings(beatIDs)
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"computer_id":         computerID,
		"origin":              string(origin),
		"registered_beat_ids": ids,
		"tree": map[string]any{
			"bootstrapped":  tree.Bootstrapped,
			"total_beats":   tree.TotalBeats,
			"total_stories": tree.TotalStories,
			"total_nodes":   tree.TotalNodes,
			"beat_ids":      beatIDs,
		},
	})
}

// HandleWorldMachineSupersedeIntake serves POST
// /api/worldmachine/supersede-intake: the owner-authenticated maintenance
// trigger that drains the queued intake task backlog on this computer through
// SupersedeLegacyIntakeTasks and requeues its recent undisposed captures. It is a host call, never a boot
// resumer (Law L6), and idempotent (a second pass closes nothing).
func (h *APIHandler) HandleWorldMachineSupersedeIntake(w http.ResponseWriter, r *http.Request) {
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
	if r.Method != http.MethodPost {
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	var req struct {
		Limit int `json:"limit,omitempty"`
	}
	if r.Body != nil {
		body, readErr := io.ReadAll(io.LimitReader(r.Body, 4<<10+1))
		if readErr != nil {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "failed to read request body"})
			return
		}
		if len(body) > 4<<10 {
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
	if req.Limit < 0 {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "limit must be zero or positive"})
		return
	}
	computerID := rt.TextureComputerID()
	res, err := rt.SupersedeLegacyIntakeTasks(r.Context(), ownerID, computerID, req.Limit)
	if err != nil {
		log.Printf("runtime api: worldmachine supersede intake: %v", err)
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "failed to supersede legacy intake tasks"})
		return
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{"computer_id": computerID, "result": res})
}
