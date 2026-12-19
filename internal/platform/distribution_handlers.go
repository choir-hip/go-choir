package platform

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/distribution"
	"github.com/yusefmosiah/go-choir/internal/owneract"
)

// ConfigureDistributionOwnerActs installs the owner-act verifier used by the
// distribution approval route. Without it every approval refuses.
func (h *Handler) ConfigureDistributionOwnerActs(authority *OwnerActAuthority) {
	if h != nil {
		h.distributionOwnerActs = authority
	}
}

const (
	distributionTakesPath       = DistributionPath + "/takes"
	distributionTakesPrefix     = DistributionPath + "/takes/"
	distributionTakesAudioPath  = DistributionPath + "/takes/audio"
	distributionDraftsPath      = DistributionPath + "/drafts"
	distributionDraftsPrefix    = DistributionPath + "/drafts/"
	distributionMetricsPath     = DistributionPath + "/metrics"
	distributionCalibrationPath = DistributionPath + "/calibration"
	distributionCardsPrefix     = DistributionPath + "/cards/"
	distributionMaxBody         = 1 << 20
)

func decodeDistributionBody(w http.ResponseWriter, r *http.Request, limit int64, out any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return false
	}
	return true
}

func distributionQueryOwner(r *http.Request) string {
	return strings.TrimSpace(r.URL.Query().Get("owner_id"))
}

type distributionErrorResponse struct {
	Error    string                          `json:"error"`
	Platform string                          `json:"platform,omitempty"`
	Draft    *distribution.DistributionDraft `json:"draft,omitempty"`
}

func writeDistributionError(w http.ResponseWriter, err error, draft *distribution.DistributionDraft) {
	if err == nil {
		return
	}
	var srcErr *distribution.SourceError
	var inv *distribution.InvalidError
	switch {
	case errors.As(err, &srcErr):
		writeJSON(w, http.StatusUnprocessableEntity, distributionErrorResponse{Error: srcErr.Error()})
	case distribution.IsNotConfigured(err):
		var nce *distribution.NotConfiguredError
		platform := ""
		if errors.As(err, &nce) {
			platform = nce.Platform
		}
		writeJSON(w, http.StatusServiceUnavailable, distributionErrorResponse{Error: "platform not configured", Platform: platform, Draft: draft})
	case errors.As(err, &inv):
		writeJSON(w, http.StatusBadRequest, distributionErrorResponse{Error: inv.Error(), Draft: draft})
	case errors.Is(err, distribution.ErrStaleVersion):
		writeJSON(w, http.StatusConflict, distributionErrorResponse{Error: "version_hash is stale", Draft: draft})
	case errors.Is(err, distribution.ErrReceiptReplayed):
		writeJSON(w, http.StatusConflict, distributionErrorResponse{Error: "owner-act receipt already used", Draft: draft})
	case errors.Is(err, distribution.ErrAlreadyApproved):
		writeJSON(w, http.StatusConflict, distributionErrorResponse{Error: "draft version already approved", Draft: draft})
	case errors.Is(err, distribution.ErrForbidden):
		writeJSON(w, http.StatusForbidden, distributionErrorResponse{Error: "distribution action forbidden"})
	case errors.Is(err, distribution.ErrNotFound):
		writeJSON(w, http.StatusNotFound, distributionErrorResponse{Error: "not found"})
	case errors.Is(err, distribution.ErrConflict):
		writeJSON(w, http.StatusConflict, distributionErrorResponse{Error: err.Error(), Draft: draft})
	case errors.Is(err, distribution.ErrInvalid) || errors.Is(err, distribution.ErrUnsupportedKind):
		writeJSON(w, http.StatusBadRequest, distributionErrorResponse{Error: err.Error(), Draft: draft})
	default:
		log.Printf("corpusd: distribution: %v", err)
		writeJSON(w, http.StatusBadGateway, distributionErrorResponse{Error: distribution.SanitizedError(err), Draft: draft})
	}
}

func (h *Handler) HandleDistributionTakes(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		ownerID := distributionQueryOwner(r)
		if ownerID == "" {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id is required"})
			return
		}
		limit := 0
		if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "limit must be a non-negative integer"})
				return
			}
			limit = n
		}
		takes, err := h.service.ListDistributionTakes(r.Context(), ownerID, limit)
		if err != nil {
			writeDistributionError(w, err, nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"takes": takes})
	case http.MethodPost:
		var in distributionTakeInput
		if !decodeDistributionBody(w, r, distributionMaxBody, &in) {
			return
		}
		if ownerID := distributionQueryOwner(r); ownerID != "" {
			in.OwnerID = ownerID
		}
		rec, created, err := h.service.CreateDistributionTake(r.Context(), in)
		if err != nil {
			writeDistributionError(w, err, nil)
			return
		}
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		writeJSON(w, status, rec)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
	}
}

func (h *Handler) HandleDistributionTakeAudio(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	ownerID := distributionQueryOwner(r)
	takeRecordID := strings.TrimSpace(r.URL.Query().Get("take_record_id"))
	if ownerID == "" || takeRecordID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id and take_record_id are required"})
		return
	}
	data, mime, err := h.service.DistributionTakeAudio(r.Context(), ownerID, takeRecordID)
	if err != nil {
		writeDistributionError(w, err, nil)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (h *Handler) HandleDistributionTakeGet(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, distributionTakesPrefix)
	if strings.Contains(rest, "/") || strings.TrimSpace(rest) == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	ownerID := distributionQueryOwner(r)
	if ownerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id is required"})
		return
	}
	rec, err := h.service.GetDistributionTake(r.Context(), ownerID, rest)
	if err != nil {
		writeDistributionError(w, err, nil)
		return
	}
	if rec == nil {
		writeDistributionError(w, distribution.ErrNotFound, nil)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (h *Handler) HandleDistributionDrafts(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		ownerID := distributionQueryOwner(r)
		if ownerID == "" {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id is required"})
			return
		}
		limit := 0
		if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "limit must be a non-negative integer"})
				return
			}
			limit = n
		}
		drafts, err := h.service.ListDistributionDrafts(r.Context(), ownerID, r.URL.Query().Get("state"), limit)
		if err != nil {
			writeDistributionError(w, err, nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"drafts": drafts})
	case http.MethodPost:
		ownerID := distributionQueryOwner(r)
		if ownerID == "" {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id is required"})
			return
		}
		var req distributionCreateDraftRequest
		if !decodeDistributionBody(w, r, distributionCreateDraftLimit, &req) {
			return
		}
		draft, created, err := h.service.CreateDistributionDraft(r.Context(), ownerID, req)
		if err != nil {
			writeDistributionError(w, err, nil)
			return
		}
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		writeJSON(w, status, draft)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
	}
}

func (h *Handler) HandleDistributionDraftAction(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, distributionDraftsPrefix)
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || strings.TrimSpace(parts[0]) == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	draftID := parts[0]
	if !distribution.ValidDraftID(draftID) {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	ownerID := distributionQueryOwner(r)
	if ownerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id is required"})
		return
	}
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			draft, err := h.service.GetDistributionDraft(r.Context(), ownerID, draftID)
			if err != nil {
				writeDistributionError(w, err, nil)
				return
			}
			if draft == nil {
				writeDistributionError(w, distribution.ErrNotFound, nil)
				return
			}
			writeJSON(w, http.StatusOK, draft)
		case http.MethodPut:
			var req distributionEditDraftRequest
			if !decodeDistributionBody(w, r, distributionCreateDraftLimit, &req) {
				return
			}
			draft, err := h.service.EditDistributionDraft(r.Context(), ownerID, draftID, req)
			if err != nil {
				writeDistributionError(w, err, nil)
				return
			}
			writeJSON(w, http.StatusOK, draft)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		}
		return
	}
	if len(parts) != 2 {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	switch parts[1] {
	case "submit":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
			return
		}
		draft, err := h.service.SubmitDistributionDraft(r.Context(), ownerID, draftID)
		if err != nil {
			writeDistributionError(w, err, nil)
			return
		}
		writeJSON(w, http.StatusOK, draft)
	case "reject":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
			return
		}
		var body struct {
			Reason string `json:"reason"`
		}
		if !decodeDistributionBody(w, r, 16<<10, &body) {
			return
		}
		draft, err := h.service.RejectDistributionDraft(r.Context(), ownerID, draftID, body.Reason)
		if err != nil {
			writeDistributionError(w, err, nil)
			return
		}
		writeJSON(w, http.StatusOK, draft)
	case "approve":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
			return
		}
		h.handleDistributionApprove(w, r, ownerID, draftID)
	case "metrics":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
			return
		}
		draft, err := h.service.GetDistributionDraft(r.Context(), ownerID, draftID)
		if err != nil {
			writeDistributionError(w, err, nil)
			return
		}
		metrics, err := h.service.ListDistributionMetrics(r.Context(), ownerID, draftID)
		if err != nil {
			writeDistributionError(w, err, nil)
			return
		}
		rt := h.service.distributionRuntimeReady()
		lessons, err := rt.svc.ListLessons(r.Context(), ownerID, draftID)
		if err != nil {
			writeDistributionError(w, err, nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"draft_id": draftID, "state": draft.State, "metrics": metrics, "lessons": lessons})
	default:
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
	}
}

func distributionSubjectPlatforms(verified *owneract.Verified) []string {
	if verified == nil {
		return nil
	}
	raw, ok := verified.Subject["platforms"]
	if !ok {
		return nil
	}
	switch list := raw.(type) {
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return distribution.SortPlatforms(out)
	case []string:
		return distribution.SortPlatforms(list)
	}
	return nil
}

func sameDistributionPlatforms(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (h *Handler) handleDistributionApprove(w http.ResponseWriter, r *http.Request, ownerID, draftID string) {
	if h.distributionOwnerActs == nil {
		writeJSON(w, http.StatusServiceUnavailable, distributionErrorResponse{Error: "owner act verifier unavailable"})
		return
	}
	var in distribution.ApproveInput
	if !decodeDistributionBody(w, r, 16<<10, &in) {
		return
	}
	verified, err := h.distributionOwnerActs.VerifyPlatformOwnerAct(r.Header.Get(owneract.Header), owneract.ActDistributionPublish)
	if err != nil {
		writeJSON(w, http.StatusForbidden, distributionErrorResponse{Error: "owner act refused: " + distribution.SanitizedError(err)})
		return
	}
	if strings.TrimSpace(verified.OwnerUserID) != ownerID {
		writeJSON(w, http.StatusForbidden, distributionErrorResponse{Error: "owner act is for another owner"})
		return
	}
	if verified.SubjectString("draft_id") != draftID || verified.SubjectString("version_hash") != strings.TrimSpace(in.VersionHash) {
		writeJSON(w, http.StatusForbidden, distributionErrorResponse{Error: "owner act does not bind this draft and version"})
		return
	}
	platforms := distribution.SortPlatforms(in.Platforms)
	if len(platforms) == 0 {
		writeJSON(w, http.StatusBadRequest, distributionErrorResponse{Error: "platforms is required"})
		return
	}
	if !sameDistributionPlatforms(platforms, distributionSubjectPlatforms(verified)) {
		writeJSON(w, http.StatusForbidden, distributionErrorResponse{Error: "owner act does not bind these platforms"})
		return
	}
	in.Platforms = platforms
	in.ApprovedBy = verified.OwnerUserID
	in.AuthMethod = verified.AuthMethod
	in.ReceiptDigest = verified.Digest
	in.ReceiptID = verified.ReceiptID
	in.Nonce = verified.Nonce
	draft, _, idempotent, err := h.service.ApproveDistributionDraft(r.Context(), ownerID, draftID, in)
	if err != nil {
		writeDistributionError(w, err, nil)
		return
	}
	if idempotent {
		writeJSON(w, http.StatusOK, draft)
		return
	}
	if strings.TrimSpace(draft.ScheduledAt) != "" {
		if when, perr := time.Parse(time.RFC3339, draft.ScheduledAt); perr == nil && when.After(time.Now().UTC()) {
			writeJSON(w, http.StatusOK, draft)
			return
		}
	}
	published, err := h.service.PublishDistributionDraft(r.Context(), ownerID, draftID)
	if err != nil {
		writeDistributionError(w, err, &published)
		return
	}
	writeJSON(w, http.StatusOK, published)
}

func (h *Handler) HandleDistributionMetrics(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	var m distribution.MetricSnapshot
	if !decodeDistributionBody(w, r, 64<<10, &m) {
		return
	}
	ownerID := distributionQueryOwner(r)
	if ownerID == "" {
		ownerID = strings.TrimSpace(m.OwnerID)
	}
	if ownerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id is required"})
		return
	}
	stored, lessons, err := h.service.IngestDistributionMetric(r.Context(), ownerID, m)
	if err != nil {
		writeDistributionError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"metric": stored, "lessons": lessons})
}

func (h *Handler) HandleDistributionCalibration(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	ownerID := distributionQueryOwner(r)
	if ownerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id is required"})
		return
	}
	summary, err := h.service.DistributionCalibration(r.Context(), ownerID)
	if err != nil {
		writeDistributionError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (h *Handler) HandleDistributionCard(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, distributionCardsPrefix)
	if !strings.HasSuffix(rest, ".png") {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	digest := strings.TrimSuffix(rest, ".png")
	data, err := h.service.distributionCardBytes(r.Context(), digest)
	if err != nil {
		if errors.Is(err, distribution.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "card unavailable"})
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("ETag", `"`+digest+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
