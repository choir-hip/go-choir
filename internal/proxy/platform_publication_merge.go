package proxy

import (
	"encoding/json"
	"log"
	"net/http"

	"github.com/yusefmosiah/go-choir/internal/platform"
)

// Operator-only duplicate-story merge and unmerge.
//
//	POST /api/platform/publications/merge    mark a duplicate Autopaper story merged into its survivor
//	POST /api/platform/publications/unmerge  restore the duplicate to published
//
// Both routes sit behind authorizePlatformOperator, the same strict gate as
// /api/platform/operator/*: an unauthenticated caller is refused with 401, a
// non-operator (including a computer-bound API key or an email session) with
// 403, and a guest computer on the tap has neither a session nor the role.
// The proxy overrides ActorID with the authenticated operator account before
// forwarding to corpusd's host-internal route, which takes only the host
// credential.

const (
	platformPublicationMergePath   = "/api/platform/publications/merge"
	platformPublicationUnmergePath = "/api/platform/publications/unmerge"
	platformPublicationMergeBody   = 16 << 10
)

func decodePlatformPublicationMergeBody(w http.ResponseWriter, r *http.Request, out any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, platformPublicationMergeBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request body"})
		return false
	}
	return true
}

func (h *Handler) HandlePlatformPublicationMerge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, ok := h.authorizePlatformOperator(w, r)
	if !ok {
		return
	}
	var req platform.MergeDuplicateRequest
	if !decodePlatformPublicationMergeBody(w, r, &req) {
		return
	}
	// The actor is the authenticated operator, never a body field.
	req.ActorID = authResult.UserID
	if err := req.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	body, err := json.Marshal(req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "merge request failed"})
		return
	}
	log.Printf("proxy: platform publication merge %s into %s by account %s via %s", req.DuplicatePublicationID, req.SurvivorPublicationID, authResult.UserID, authResult.AuthMethod)
	status, raw, err := h.corpusdCall(r.Context(), http.MethodPost, platform.PublicationMergeInternalPath, "application/json", body)
	if err != nil {
		log.Printf("proxy: platform publication merge: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "publication service unavailable"})
		return
	}
	relayJSON(w, status, raw)
}

func (h *Handler) HandlePlatformPublicationUnmerge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, ok := h.authorizePlatformOperator(w, r)
	if !ok {
		return
	}
	var req platform.UnmergeDuplicateRequest
	if !decodePlatformPublicationMergeBody(w, r, &req) {
		return
	}
	req.ActorID = authResult.UserID
	if err := req.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	body, err := json.Marshal(req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "unmerge request failed"})
		return
	}
	log.Printf("proxy: platform publication unmerge %s by account %s via %s", req.DuplicatePublicationID, authResult.UserID, authResult.AuthMethod)
	status, raw, err := h.corpusdCall(r.Context(), http.MethodPost, platform.PublicationUnmergeInternalPath, "application/json", body)
	if err != nil {
		log.Printf("proxy: platform publication unmerge: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "publication service unavailable"})
		return
	}
	relayJSON(w, status, raw)
}
