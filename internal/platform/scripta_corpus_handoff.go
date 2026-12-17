package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ScriptaCorpusHandoffSchema is the wire schema of Scripta's consent-gated
// document → Choir corpus handoff (Mission 22 E4).
const ScriptaCorpusHandoffSchema = "choir.corpus_publication_handoff.v1"

// ScriptaCorpusHandoffRequest is one Scripta document version handed to the
// shared Choir corpus after the Scripta owner's explicit consent. The handoff
// maps onto the existing PublishTexture path so publication, route, retrieval
// span, citation and graph indexing all use the one platform stack.
type ScriptaCorpusHandoffRequest struct {
	Schema           string                       `json:"schema"`
	SourceDocID      string                       `json:"source_doc_id"`
	SourceRevisionID string                       `json:"source_revision_id"`
	RevisionNumber   int                          `json:"revision_number"`
	Title            string                       `json:"title"`
	Content          string                       `json:"content"`
	ContentSHA256    string                       `json:"content_sha256"`
	Consent          ScriptaCorpusHandoffConsent  `json:"consent"`
	Metadata         ScriptaCorpusHandoffMetadata `json:"metadata"`
}

type ScriptaCorpusHandoffConsent struct {
	Granted       bool   `json:"granted"`
	GrantedBy     string `json:"granted_by"`
	GrantedAt     string `json:"granted_at"`
	Audience      string `json:"audience"`
	Scope         string `json:"scope"`
	ContentSHA256 string `json:"content_sha256"`
}

type ScriptaCorpusHandoffMetadata struct {
	SourceKind string  `json:"source_kind"`
	DocumentID string  `json:"document_id"`
	VersionID  string  `json:"version_id"`
	Filename   string  `json:"filename"`
	ProjectID  *string `json:"project_id"`
	Provenance struct {
		Origin      string `json:"origin"`
		UserID      string `json:"user_id"`
		ExtractedAt string `json:"extracted_at"`
	} `json:"provenance"`
}

const scriptaCorpusConsentMaxAge = time.Hour

func validateScriptaCorpusHandoff(ownerID string, req ScriptaCorpusHandoffRequest, now time.Time) error {
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return fmt.Errorf("owner_id is required")
	}
	if strings.TrimSpace(req.Schema) != ScriptaCorpusHandoffSchema {
		return fmt.Errorf("schema must be %s", ScriptaCorpusHandoffSchema)
	}
	req.SourceDocID = strings.TrimSpace(req.SourceDocID)
	req.SourceRevisionID = strings.TrimSpace(req.SourceRevisionID)
	req.Title = strings.TrimSpace(req.Title)
	req.ContentSHA256 = strings.ToLower(strings.TrimSpace(req.ContentSHA256))
	req.Consent.GrantedBy = strings.TrimSpace(req.Consent.GrantedBy)
	req.Consent.ContentSHA256 = strings.ToLower(strings.TrimSpace(req.Consent.ContentSHA256))
	if req.RevisionNumber <= 0 {
		return fmt.Errorf("revision_number must be positive")
	}
	if req.Title == "" || len(req.Title) > 200 {
		return fmt.Errorf("title is required and bounded to 200 characters")
	}
	if req.Content == "" || len(req.Content) > 2*1024*1024 {
		return fmt.Errorf("content is required and bounded to 2 MB")
	}
	if req.ContentSHA256 == "" || req.ContentSHA256 != sha256Hex([]byte(req.Content)) {
		return fmt.Errorf("content_sha256 does not match content")
	}
	if !req.Consent.Granted || req.Consent.Audience != "public" || req.Consent.Scope != "document" {
		return fmt.Errorf("explicit public document consent is required")
	}
	if req.Consent.GrantedBy != ownerID {
		return fmt.Errorf("consent granted_by must be the authenticated owner")
	}
	if req.Consent.ContentSHA256 != req.ContentSHA256 {
		return fmt.Errorf("consent content_sha256 does not match content")
	}
	grantedAt, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(req.Consent.GrantedAt))
	if err != nil {
		return fmt.Errorf("consent granted_at must be RFC3339")
	}
	if now.Sub(grantedAt) > scriptaCorpusConsentMaxAge || grantedAt.Sub(now) > 5*time.Minute {
		return fmt.Errorf("consent granted_at is stale or out of range")
	}
	md := req.Metadata
	// Provenance names the Scripta user/account that owns the document; it
	// differs from the linked Choir owner (ownerID), who authenticates this
	// handoff and grants consent.
	if strings.TrimSpace(md.SourceKind) != "scripta_document" ||
		strings.TrimSpace(md.Provenance.Origin) != "scripta" ||
		strings.TrimSpace(md.Provenance.UserID) == "" ||
		strings.TrimSpace(md.DocumentID) == "" || strings.TrimSpace(md.VersionID) == "" {
		return fmt.Errorf("metadata must identify a Scripta document and its provenance")
	}
	if req.SourceDocID != "scripta:"+strings.TrimSpace(md.DocumentID) {
		return fmt.Errorf("source_doc_id does not match metadata.document_id")
	}
	if req.SourceRevisionID != "scripta:"+strings.TrimSpace(md.VersionID) {
		return fmt.Errorf("source_revision_id does not match metadata.version_id")
	}
	return nil
}

// PublishScriptaCorpusHandoff validates Scripta's consent-gated handoff and
// maps it onto PublishTexture, which owns publication identity, public route,
// retrieval spans, citations and object-graph indexing.
func (s *Service) PublishScriptaCorpusHandoff(ctx context.Context, ownerID string, req ScriptaCorpusHandoffRequest, now time.Time) (*PublishTextureResponse, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("platform service unavailable")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if err := validateScriptaCorpusHandoff(ownerID, req, now); err != nil {
		return nil, err
	}
	metadata, err := json.Marshal(map[string]any{
		"handoff_schema":      ScriptaCorpusHandoffSchema,
		"source_kind":         "scripta_document",
		"scripta_document_id": req.Metadata.DocumentID,
		"scripta_version_id":  req.Metadata.VersionID,
		"scripta_filename":    req.Metadata.Filename,
		"scripta_project_id":  req.Metadata.ProjectID,
		"consent":             req.Consent,
		"provenance":          req.Metadata.Provenance,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal handoff metadata: %w", err)
	}
	return s.PublishTexture(ctx, PublishTextureRequest{
		OwnerID:          strings.TrimSpace(ownerID),
		SourceDocID:      req.SourceDocID,
		SourceRevisionID: req.SourceRevisionID,
		RevisionNumber:   req.RevisionNumber,
		RevisionHash:     req.ContentSHA256,
		Title:            req.Title,
		Content:          req.Content,
		Citations:        json.RawMessage("[]"),
		Metadata:         metadata,
		PublishMode:      PublishModeOwner,
		RequestedBy:      strings.TrimSpace(ownerID),
	})
}

// HandleInternalScriptaCorpusHandoff is the corpusd host route for Scripta's
// handoff. It admits only a trusted internal caller (the proxy, after its own
// Choir authentication); owner_id names the linked Choir owner the handoff is
// published under.
func (h *Handler) HandleInternalScriptaCorpusHandoff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	ownerID := strings.TrimSpace(r.URL.Query().Get("owner_id"))
	if ownerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id is required"})
		return
	}
	var req ScriptaCorpusHandoffRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 3<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid corpus handoff body"})
		return
	}
	if err := validateScriptaCorpusHandoff(ownerID, req, time.Now().UTC()); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	resp, err := h.service.PublishScriptaCorpusHandoff(r.Context(), ownerID, req, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, resp)
}
