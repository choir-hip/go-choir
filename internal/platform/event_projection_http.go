package platform

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/types"
)

func strictEventJSON(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if !utf8.Valid(raw) || dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		return errInvalidProjection
	}
	return nil
}

func (h *Handler) HandleEventProjection(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, apiError{Error: "method not allowed"})
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	var envelope struct {
		Owner    string `json:"owner_id"`
		Computer string `json:"computer_id"`
	}
	if err != nil || json.Unmarshal(raw, &envelope) != nil || requireInternalOrBoundGuestWrite(r.Context(), h.guestLookup, r, envelope.Owner, envelope.Computer) != nil {
		writeJSON(w, 403, apiError{Error: "bound Paper identity required"})
		return
	}
	owner, computer := envelope.Owner, envelope.Computer
	tier := h.service.relationTier
	if tier == nil {
		tier = platformComputer
	}
	platform, err := tier(computer)
	h.service.frontMu.RLock()
	paper := h.service.autopaperOwners[owner]
	h.service.frontMu.RUnlock()
	if err != nil || !platform || !paper || owner == "" || computer == "" || strings.TrimSpace(owner) != owner || strings.TrimSpace(computer) != computer {
		writeJSON(w, 403, apiError{Error: "only the Paper computer may commit an event projection"})
		return
	}
	var req types.EventProjectionRequest
	if strictEventJSON(raw, &req) != nil || strings.Contains(strings.ToLower(owner), types.LabelOwnerPrivatePrefix) {
		writeJSON(w, 400, apiError{Error: "invalid event request"})
		return
	}
	if req.Projection.ComputerID != "" && req.Projection.ComputerID != computer {
		writeJSON(w, 403, apiError{Error: "projection computer mismatch"})
		return
	}
	hash, err := h.service.putEventProjection(r.Context(), owner, req.Projection)
	switch {
	case errors.Is(err, ErrEventProjectionConflict):
		writeJSON(w, 409, apiError{Error: err.Error()})
	case errors.Is(err, errInvalidProjection):
		writeJSON(w, 400, apiError{Error: err.Error()})
	case err != nil:
		writeJSON(w, 500, apiError{Error: "event commit failed"})
	default:
		writeJSON(w, 200, map[string]string{"event_id": req.Projection.EventID, "projection_id": hash})
	}
}

func (h *Handler) HandleInternalEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, 403, apiError{Error: "internal caller required"})
		return
	}
	q := r.URL.Query()
	beat, id, cursor := q.Get("beat"), q.Get("event_id"), q.Get("cursor")
	limit := 30
	var err error
	if q.Get("limit") != "" {
		limit, err = strconv.Atoi(q.Get("limit"))
	}
	if err != nil || limit <= 0 || beat != "" && !types.ValidEventBeat(beat) || id != "" && !types.ValidProjectionEventID(id) || cursor != "" && (!strings.HasPrefix(cursor, "sha256:") || !types.ValidProjectionEventID(cursor)) {
		writeJSON(w, 400, apiError{Error: "invalid event query"})
		return
	}
	page, err := h.service.publicEvents(r.Context(), min(limit, 100), beat, id, cursor)
	if errors.Is(err, errInvalidProjection) {
		writeJSON(w, 400, apiError{Error: "invalid event cursor"})
		return
	}
	if err != nil {
		writeJSON(w, 500, apiError{Error: "event lookup failed"})
		return
	}
	writeJSON(w, 200, page)
}
