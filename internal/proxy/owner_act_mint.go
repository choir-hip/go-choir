package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/owneract"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// K9 Station WM8 rev2: Owner-authenticated host mint endpoints for explicit
// single-use owner-act receipts (ActTexturePublish and ActAnonAggregateSubmit).
//
// Only an authenticated owner (browser session or appropriately scoped API key)
// may mint a host-signed owner-act receipt bound to their own computer; the
// guest VM itself never holds the host-owner-act signing key and can never
// self-attest publish or anonymous-aggregate authorization.

const maxOwnerActMintBodyBytes = 4 << 10

type mintTexturePublishOwnerActRequest struct {
	DocID      string `json:"doc_id"`
	RevisionID string `json:"revision_id"`
}

type mintAnonAggregateSubmitOwnerActRequest struct {
	DayBucket string `json:"day_bucket"`
}

func (h *Handler) resolveOwnerActComputerID(r *http.Request, authResult *AuthResult, computerTarget *resolvedComputerTarget, desktopID string) (string, error) {
	if computerTarget != nil && strings.TrimSpace(computerTarget.ComputerID) != "" {
		return strings.TrimSpace(computerTarget.ComputerID), nil
	}
	if h.vmctlClient == nil {
		return "", http.ErrMissingFile
	}
	userID := strings.TrimSpace(authResult.UserID)
	if userID == "" {
		return "", http.ErrMissingFile
	}
	named := strings.TrimSpace(r.URL.Query().Get("computer_id"))
	if named == "" {
		named = strings.TrimSpace(r.Header.Get("X-Choir-Computer"))
	}
	if named != "" {
		own, err := h.vmctlClient.LookupComputerContext(r.Context(), userID, named)
		if err != nil {
			return "", err
		}
		if own == nil || strings.TrimSpace(own.UserID) != userID || strings.TrimSpace(own.ComputerID) != named {
			return "", http.ErrMissingFile
		}
		return named, nil
	}
	own, err := h.vmctlClient.LookupDesktopContext(r.Context(), userID, desktopID)
	if err != nil {
		return "", err
	}
	if own == nil || strings.TrimSpace(own.UserID) != userID || strings.TrimSpace(own.ComputerID) == "" {
		return "", http.ErrMissingFile
	}
	return strings.TrimSpace(own.ComputerID), nil
}

func ownerActAuthMethod(authResult *AuthResult) (string, string) {
	method := owneract.AuthMethodSession
	if authResult.AuthMethod == "api_key" {
		method = owneract.AuthMethodAPIKey
	}
	credRef := strings.TrimSpace(authResult.CredentialRef)
	if credRef == "" {
		credRef = method + ":" + strings.TrimSpace(authResult.UserID)
	}
	return method, credRef
}

// HandleMintTexturePublishOwnerAct serves POST /api/platform/owner-acts/texture-publish.
// Authenticates the owner, resolves their computer, and mints a single-use
// owneract.ActTexturePublish receipt binding exact (owner_id, computer_id,
// doc_id, revision_id).
func (h *Handler) HandleMintTexturePublishOwnerAct(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, err := h.authenticate(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if !h.authorizeAPIKeyScope(w, r, authResult) {
		return
	}
	if !authorizeOwnerAct(w, authResult, owneract.ActTexturePublish) {
		return
	}
	if h.ownerActSigner == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "owner-act signer unavailable"})
		return
	}
	desktopID := requestDesktopID(r)
	computerTarget, ok := h.requireAPIKeyComputerTarget(w, r, authResult, "", desktopID)
	if !ok {
		return
	}
	var req mintTexturePublishOwnerActRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, maxOwnerActMintBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request body"})
		return
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request body"})
		return
	}
	req.DocID = strings.TrimSpace(req.DocID)
	req.RevisionID = strings.TrimSpace(req.RevisionID)
	if !validPublishID(req.DocID) || !validPublishID(req.RevisionID) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "doc_id and revision_id are required"})
		return
	}
	computerID, err := h.resolveOwnerActComputerID(r, authResult, computerTarget, desktopID)
	if err != nil || computerID == "" {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to resolve owner computer"})
		return
	}
	method, credRef := ownerActAuthMethod(authResult)
	receipt, err := h.ownerActSigner.Mint(owneract.Act{
		Kind:          owneract.ActTexturePublish,
		OwnerUserID:   strings.TrimSpace(authResult.UserID),
		AuthMethod:    method,
		CredentialRef: credRef,
		ComputerID:    computerID,
		Subject:       owneract.TexturePublishSubject(req.DocID, req.RevisionID),
	}, h.ownerActClock())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to mint publish owner act"})
		return
	}
	encoded, err := owneract.Encode(receipt)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to encode publish owner act"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"receipt":     encoded,
		"act_kind":    owneract.ActTexturePublish,
		"computer_id": computerID,
		"doc_id":      req.DocID,
		"revision_id": req.RevisionID,
	})
}

// HandleMintAnonAggregateSubmitOwnerAct serves
// POST /api/platform/owner-acts/anon-aggregate-submit.
// Authenticates the owner, resolves their computer, validates day_bucket
// within [nowUTC-7d, nowUTC+1d], and mints a single-use
// owneract.ActAnonAggregateSubmit receipt binding exact
// (owner_id, computer_id, day_bucket).
func (h *Handler) HandleMintAnonAggregateSubmitOwnerAct(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, err := h.authenticate(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if !h.authorizeAPIKeyScope(w, r, authResult) {
		return
	}
	if !authorizeOwnerAct(w, authResult, owneract.ActAnonAggregateSubmit) {
		return
	}
	if h.ownerActSigner == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "owner-act signer unavailable"})
		return
	}
	desktopID := requestDesktopID(r)
	computerTarget, ok := h.requireAPIKeyComputerTarget(w, r, authResult, "", desktopID)
	if !ok {
		return
	}
	var req mintAnonAggregateSubmitOwnerActRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, maxOwnerActMintBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request body"})
		return
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request body"})
		return
	}
	now := h.ownerActClock()
	req.DayBucket = strings.TrimSpace(req.DayBucket)
	if req.DayBucket == "" {
		req.DayBucket = now.Format("2006-01-02")
	}
	if err := worldmachine.ValidateAnonAggregateDayBucketAt(req.DayBucket, now); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	computerID, err := h.resolveOwnerActComputerID(r, authResult, computerTarget, desktopID)
	if err != nil || computerID == "" {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to resolve owner computer"})
		return
	}
	method, credRef := ownerActAuthMethod(authResult)
	receipt, err := h.ownerActSigner.Mint(owneract.Act{
		Kind:          owneract.ActAnonAggregateSubmit,
		OwnerUserID:   strings.TrimSpace(authResult.UserID),
		AuthMethod:    method,
		CredentialRef: credRef,
		ComputerID:    computerID,
		Subject:       owneract.AnonAggregateSubmitSubject(req.DayBucket),
	}, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to mint anon aggregate owner act"})
		return
	}
	encoded, err := owneract.Encode(receipt)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to encode anon aggregate owner act"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"receipt":     encoded,
		"act_kind":    owneract.ActAnonAggregateSubmit,
		"computer_id": computerID,
		"day_bucket":  req.DayBucket,
	})
}
