package platform

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/types"
)

func (h *Handler) HandleFrontEdition(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	var req types.FrontEditionRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	owner, computer := strings.TrimSpace(req.OwnerID), strings.TrimSpace(req.ComputerID)
	if err := requireInternalOrBoundGuestWrite(r.Context(), h.guestLookup, r, owner, computer); err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	tier := h.service.relationTier
	if tier == nil {
		tier = platformComputer
	}
	platform, err := tier(computer)
	h.service.frontMu.RLock()
	paperOwner := h.service.autopaperOwners[owner]
	h.service.frontMu.RUnlock()
	if owner == "" || computer == "" || err != nil || !platform || !paperOwner {
		writeJSON(w, http.StatusForbidden, apiError{Error: "only the Paper computer may commit a front edition"})
		return
	}
	if err := types.ValidateFrontEdition(types.NormalizeFrontEdition(req.Edition)); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	e := types.NormalizeFrontEdition(req.Edition)
	err = h.service.publishDesk(r.Context(), owner, computer, e)
	switch {
	case errors.Is(err, ErrFrontEditionConflict):
		writeJSON(w, http.StatusConflict, apiError{Error: err.Error()})
	case errors.Is(err, errInvalidFrontEdition):
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "front edition commit failed"})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"edition_id": e.EditionID, "decision_digest": e.DecisionDigest, "recorded": len(e.Entries)})
	}
}
