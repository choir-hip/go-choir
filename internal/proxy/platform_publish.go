package proxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/sourcecontract"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const maxPublishedSourceSnapshotRunes = 20000

type publishTextureRequest struct {
	DocID        string          `json:"doc_id"`
	RevisionID   string          `json:"revision_id,omitempty"`
	Slug         string          `json:"slug,omitempty"`
	AccessPolicy json.RawMessage `json:"access_policy,omitempty"`
	ExportPolicy json.RawMessage `json:"export_policy,omitempty"`
	// AuthorLabel is the opinion route's byline, set by the proxy from the
	// session and never read from a body.
	AuthorLabel string `json:"-"`
	// ComputerID is the publishing computer bound by the proxy's ownership
	// lookup for a guest story publish; never read from a body.
	ComputerID string `json:"-"`
}

type autoputerTextureDocument struct {
	DocID             string `json:"doc_id"`
	OwnerID           string `json:"owner_id"`
	Title             string `json:"title"`
	CurrentRevisionID string `json:"current_revision_id,omitempty"`
	ComputerID        string `json:"computer_id,omitempty"`
	TrajectoryID      string `json:"trajectory_id,omitempty"`
}

type autoputerTextureRevision struct {
	RevisionID       string          `json:"revision_id"`
	DocID            string          `json:"doc_id"`
	OwnerID          string          `json:"owner_id"`
	AuthorKind       string          `json:"author_kind,omitempty"`
	AuthorLabel      string          `json:"author_label,omitempty"`
	VersionNumber    int             `json:"version_number,omitempty"`
	Content          string          `json:"content"`
	BodyDoc          json.RawMessage `json:"body_doc,omitempty"`
	SourceEntities   json.RawMessage `json:"source_entities,omitempty"`
	Citations        json.RawMessage `json:"citations,omitempty"`
	Metadata         json.RawMessage `json:"metadata,omitempty"`
	Provenance       json.RawMessage `json:"provenance,omitempty"`
	RevisionHash     string          `json:"revision_hash,omitempty"`
	ParentRevisionID string          `json:"parent_revision_id,omitempty"`
	CreatedAt        string          `json:"created_at,omitempty"`
	// Prominence is the story's normalized multi-horizon prominence score in
	// [0,1] from the computer's world-machine forecasts, carried into the
	// published version manifest so front scoring can rank by it.
	Prominence *float64 `json:"prominence,omitempty"`
}

type autoputerContentItem struct {
	ContentID    string          `json:"content_id"`
	OwnerID      string          `json:"owner_id"`
	SourceType   string          `json:"source_type"`
	MediaType    string          `json:"media_type"`
	AppHint      string          `json:"app_hint"`
	Title        string          `json:"title,omitempty"`
	SourceURL    string          `json:"source_url,omitempty"`
	CanonicalURL string          `json:"canonical_url,omitempty"`
	TextContent  string          `json:"text_content,omitempty"`
	ContentHash  string          `json:"content_hash,omitempty"`
	Metadata     json.RawMessage `json:"metadata,omitempty"`
	Provenance   json.RawMessage `json:"provenance,omitempty"`
}

func (h *Handler) HandleTexturePublication(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if r.Method == http.MethodGet {
		h.readTexturePublication(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		h.lifecycle.record("platform_publish.method", "method_not_allowed", time.Since(started))
		return
	}

	authStarted := time.Now()
	authResult, err := h.authenticate(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		h.lifecycle.record("platform_publish.auth", "unauthorized", time.Since(authStarted))
		h.lifecycle.record("platform_publish.total", "unauthorized", time.Since(started))
		return
	}
	h.lifecycle.record("platform_publish.auth", "ok", time.Since(authStarted))
	if !h.authorizeAPIKeyScope(w, r, authResult) {
		h.lifecycle.record("platform_publish.authz", "forbidden", time.Since(authStarted))
		h.lifecycle.record("platform_publish.total", "forbidden", time.Since(started))
		return
	}

	desktopID := requestDesktopID(r)
	computerTarget, ok := h.requireAPIKeyComputerTarget(w, r, authResult, "", desktopID)
	if !ok {
		h.lifecycle.record("platform_publish.authz", "forbidden", time.Since(started))
		return
	}

	var req publishTextureRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request body"})
		h.lifecycle.record("platform_publish.total", "bad_request", time.Since(started))
		return
	}
	req.DocID = strings.TrimSpace(req.DocID)
	req.RevisionID = strings.TrimSpace(req.RevisionID)
	req.Slug = strings.TrimSpace(req.Slug)
	if req.DocID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "doc_id is required"})
		h.lifecycle.record("platform_publish.total", "bad_request", time.Since(started))
		return
	}
	if err := validateOptionalJSONObject(req.AccessPolicy, "access_policy"); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		h.lifecycle.record("platform_publish.total", "bad_request", time.Since(started))
		return
	}
	if err := validateOptionalJSONObject(req.ExportPolicy, "export_policy"); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		h.lifecycle.record("platform_publish.total", "bad_request", time.Since(started))
		return
	}

	resolveStarted := time.Now()
	route, err := h.resolveComputerRouteForComputerTarget(r.Context(), authResult, computerTarget, desktopID)
	if err != nil {
		log.Printf("proxy: platform publish failed to resolve autoputer for user %s desktop %s: %v", authResult.UserID, desktopID, err)
		writeAutoputerResolveFailure(w, http.StatusBadGateway, "failed to resolve user autoputer", err)
		h.lifecycle.record("platform_publish.resolve", "error", time.Since(resolveStarted))
		h.lifecycle.record("platform_publish.total", "resolve_error", time.Since(started))
		return
	}
	h.lifecycle.record("platform_publish.resolve", "ok", time.Since(resolveStarted))
	fetchR, release, ref := h.beginComputerReads(r, route)
	if ref != nil {
		writeRouteRefusal(w, ref)
		h.lifecycle.record("platform_publish.total", "route_"+ref.Kind, time.Since(started))
		return
	}
	defer release()
	h.publishTextureRevisionVia(w, r, fetchR, authResult.UserID, route.URL, req, platform.PublishModeOwner, started)
}

// beginComputerReads is where an owner's act reads the computer it names
// (owner ruling R13: a computer's abilities do not depend on which server
// carries it). For a computer on this host it is r itself, read at the
// computer's URL as ever. For a computer on a site it is r pinned to the
// placement the route was resolved on and carrying the site route, so every
// read is the signed forward to that computer at that epoch, made as the
// owner, under one deadline for all the reads together (relayedReadDeadline);
// a placement that moves under the reads cuts them and nothing is published.
// This is the same pin the computer's own story publish takes
// (HandleGuestTexturePublication).
func (h *Handler) beginComputerReads(r *http.Request, route *computerRoute) (*http.Request, func(), *routeRefusal) {
	if route == nil || route.Site == nil {
		return r, func() {}, nil
	}
	readCtx, cancelReads := context.WithTimeout(r.Context(), relayedReadDeadline)
	fetchR, release, ref := h.beginRoute(r.WithContext(readCtx), route)
	if ref != nil {
		cancelReads()
		return r, func() {}, ref
	}
	return fetchR, func() { release(); cancelReads() }, nil
}

// opinionPublishRequest is the body of POST /api/platform/texture/opinions:
// the document, its revision and a slug. The mode, the owner, the access
// policy and the byline are the route's, never the body's.
type opinionPublishRequest struct {
	DocID      string `json:"doc_id"`
	RevisionID string `json:"revision_id,omitempty"`
	Slug       string `json:"slug,omitempty"`
}

// opinionAccessPolicy is the access policy of every opinion piece: public
// and routed, so the Opinion section can list it.
var opinionAccessPolicy = json.RawMessage(`{"visibility":"public","route":"public"}`)

// opinionAuthorLabel is a signed-in user's byline: a short stable handle
// derived from the user id. The auth store holds no display name, and the
// email is never published.
func opinionAuthorLabel(userID string) string {
	sum := sha256.Sum256([]byte("choir-opinion-author:" + strings.TrimSpace(userID)))
	return "writer-" + hex.EncodeToString(sum[:])[:6]
}

// HandleOpinionPublication serves POST /api/platform/texture/opinions: a
// signed-in user publishes one revision of their own Texture as an opinion
// piece. It takes a browser session only (an API key, which a headless agent
// may hold, is refused), runs the owner's publish path with the opinion mode
// the route sets, and leaves the kill switch, the daily limit and the byline
// rules to corpusd.
func (h *Handler) HandleOpinionPublication(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, err := h.authenticate(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		h.lifecycle.record("platform_opinion.auth", "unauthorized", time.Since(started))
		return
	}
	if authResult.AuthMethod != "cookie" || strings.TrimSpace(authResult.UserID) == "" {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "publishing as opinion needs a signed-in browser session"})
		h.lifecycle.record("platform_opinion.auth", "forbidden", time.Since(started))
		return
	}
	var body opinionPublishRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || strings.TrimSpace(body.DocID) == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request body: doc_id is required"})
		h.lifecycle.record("platform_opinion.total", "bad_request", time.Since(started))
		return
	}
	desktopID := requestDesktopID(r)
	computerTarget, ok := h.requireAPIKeyComputerTarget(w, r, authResult, "", desktopID)
	if !ok {
		h.lifecycle.record("platform_opinion.authz", "forbidden", time.Since(started))
		return
	}
	route, err := h.resolveComputerRouteForComputerTarget(r.Context(), authResult, computerTarget, desktopID)
	if err != nil {
		log.Printf("proxy: platform opinion failed to resolve autoputer for user %s desktop %s: %v", authResult.UserID, desktopID, err)
		writeAutoputerResolveFailure(w, http.StatusBadGateway, "failed to resolve user autoputer", err)
		h.lifecycle.record("platform_opinion.total", "resolve_error", time.Since(started))
		return
	}
	fetchR, release, ref := h.beginComputerReads(r, route)
	if ref != nil {
		writeRouteRefusal(w, ref)
		h.lifecycle.record("platform_opinion.total", "route_"+ref.Kind, time.Since(started))
		return
	}
	defer release()
	req := publishTextureRequest{
		DocID:        strings.TrimSpace(body.DocID),
		RevisionID:   strings.TrimSpace(body.RevisionID),
		Slug:         strings.TrimSpace(body.Slug),
		AccessPolicy: opinionAccessPolicy,
		AuthorLabel:  opinionAuthorLabel(authResult.UserID),
	}
	h.publishTextureRevisionVia(w, r, fetchR, authResult.UserID, route.URL, req, platform.PublishModeOpinion, started)
}

// publishTextureRevision is the publish path once the caller is bound to an
// owner and a computer: read the owner's document and revision from that
// computer, prepare its source metadata, and publish it to corpusd as
// version n, n its number on the revision chain. userID is the bound
// owner and publishMode is set by the route, never by the request body.
func (h *Handler) publishTextureRevision(w http.ResponseWriter, r *http.Request, userID, autoputerURL string, req publishTextureRequest, publishMode string, started time.Time) {
	h.publishTextureRevisionVia(w, r, r, userID, autoputerURL, req, publishMode, started)
}

// publishTextureRevisionVia is publishTextureRevision with the reads of the
// computer made on fetchR: r itself for a computer on this host, and, for a
// computer on a site, r pinned to the placement it was routed on, carrying the
// site route (publish_relayed.go). The publication to corpusd is made on r, not
// on fetchR, so a placement that moves after the last read cannot cancel a
// publication half done; the fetch phase has ended by then.
func (h *Handler) publishTextureRevisionVia(w http.ResponseWriter, r, fetchR *http.Request, userID, autoputerURL string, req publishTextureRequest, publishMode string, started time.Time) {
	authResult := &AuthResult{UserID: userID}
	var doc autoputerTextureDocument
	if err := h.fetchAutoputerJSON(fetchR, autoputerURL, "/api/texture/documents/"+url.PathEscape(req.DocID), authResult.UserID, &doc); err != nil {
		log.Printf("proxy: platform publish fetch document: %v", err)
		writePublishFetchError(w, fetchR, err, "failed to load private texture document")
		h.lifecycle.record("platform_publish.private_read", "document_error", time.Since(started))
		return
	}
	if doc.OwnerID != authResult.UserID || doc.DocID != req.DocID {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "document does not belong to authenticated user"})
		h.lifecycle.record("platform_publish.private_read", "owner_mismatch", time.Since(started))
		return
	}
	if req.RevisionID == "" {
		req.RevisionID = doc.CurrentRevisionID
	}
	if req.RevisionID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "document has no revision to publish"})
		h.lifecycle.record("platform_publish.total", "bad_request", time.Since(started))
		return
	}

	var rev autoputerTextureRevision
	if err := h.fetchAutoputerJSON(fetchR, autoputerURL, "/api/texture/revisions/"+url.PathEscape(req.RevisionID), authResult.UserID, &rev); err != nil {
		log.Printf("proxy: platform publish fetch revision: %v", err)
		writePublishFetchError(w, fetchR, err, "failed to load private texture revision")
		h.lifecycle.record("platform_publish.private_read", "revision_error", time.Since(started))
		return
	}
	if rev.OwnerID != authResult.UserID || rev.DocID != req.DocID || rev.RevisionID != req.RevisionID {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "revision does not belong to authenticated document"})
		h.lifecycle.record("platform_publish.private_read", "revision_mismatch", time.Since(started))
		return
	}
	if req.ComputerID != "" && doc.ComputerID != "" && strings.TrimSpace(doc.ComputerID) != req.ComputerID {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "document does not belong to the publishing computer"})
		h.lifecycle.record("platform_publish.private_read", "computer_mismatch", time.Since(started))
		return
	}
	// Station TE (E6): a document holding private embeds (capsule evidence)
	// is refused here, before corpusd, which refuses it too.
	if private := texturedoc.PrivateEmbedsInBody(rev.BodyDoc); len(private) > 0 {
		writeJSON(w, http.StatusConflict, errorResponse{Error: platform.PrivateEmbedRefusal(private)})
		h.lifecycle.record("platform_publish.private_read", "private_embed", time.Since(started))
		return
	}
	if textureSourceEntitiesRequireBodyDoc(rev.SourceEntities, rev.BodyDoc) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "source_entities require body_doc source_ref nodes"})
		h.lifecycle.record("platform_publish.private_read", "detached_source_entities", time.Since(started))
		return
	}
	enrichedSourceEntities, err := h.enrichTexturePublicationSourceEntities(fetchR, autoputerURL, authResult.UserID, rev.SourceEntities)
	if err != nil {
		log.Printf("proxy: platform publish enrich source metadata: %v", err)
		writePublishFetchError(w, fetchR, err, "failed to prepare publication source metadata")
		h.lifecycle.record("platform_publish.private_read", "source_metadata_error", time.Since(started))
		return
	}
	h.lifecycle.record("platform_publish.private_read", "ok", time.Since(started))
	// The models that served the document's runs ride into the version
	// (docs/problems/model-provenance-unwired-2026-11-05.md). A computer
	// that cannot answer publishes without them; the read is logged. (For a
	// computer on a site, only an answer of the computer's own is tolerated.)
	var modelProvenance json.RawMessage
	if err := h.fetchAutoputerJSON(fetchR, autoputerURL, "/api/texture/documents/"+url.PathEscape(req.DocID)+"/models", authResult.UserID, &modelProvenance); err != nil {
		log.Printf("proxy: platform publish fetch model provenance for %s: %v", req.DocID, err)
		if siteTransient(fetchR, err) {
			// A computer on a site whose read failed for the site's or the
			// forward's sake, not by its own answer, is not published without
			// its models: the publication cannot be replaced, so it is retried.
			writePublishFetchError(w, fetchR, err, "failed to load the document's model provenance")
			h.lifecycle.record("platform_publish.private_read", "models_transient", time.Since(started))
			return
		}
		modelProvenance = nil
	}

	// Only platform-tier Autopaper auto-publishes (publishMode == PublishModeAuto,
	// set exclusively by HandleGuestTexturePublication for computertiers platform
	// computers) may carry a self-computed prominence score onto the shared front.
	// Tenant/owner/opinion publishes drop guest-reported prominence.
	var prominence *float64
	if publishMode == platform.PublishModeAuto {
		prominence = rev.Prominence
	}
	platformReq := platform.PublishTextureRequest{
		OwnerID:          authResult.UserID,
		ComputerID:       strings.TrimSpace(req.ComputerID),
		SourceDocID:      doc.DocID,
		SourceRevisionID: rev.RevisionID,
		Title:            doc.Title,
		Content:          rev.Content,
		BodyDoc:          rev.BodyDoc,
		SourceEntities:   enrichedSourceEntities,
		Citations:        rev.Citations,
		Metadata:         rev.Metadata,
		Slug:             req.Slug,
		AccessPolicy:     req.AccessPolicy,
		ExportPolicy:     req.ExportPolicy,
		RequestedBy:      authResult.UserID,
		// The revision publishes as version n of the doc's one publication,
		// n its number on the revision chain (Cut 2 unit 2b).
		RevisionNumber:  types.RevisionNumber(rev.VersionNumber),
		RevisionHash:    rev.RevisionHash,
		PublishMode:     publishMode,
		AuthorLabel:     req.AuthorLabel,
		ModelProvenance: modelProvenance,
		Prominence:      prominence,
	}
	// The revision's own links, never a body's; corpusd verifies them.
	links, err := h.publishLinksFor(fetchR, autoputerURL, authResult.UserID, rev, publishMode)
	if err != nil {
		log.Printf("proxy: platform publish fetch revision chain: %v", err)
		writePublishFetchError(w, fetchR, err, "failed to load the revision chain")
		h.lifecycle.record("platform_publish.private_read", "chain_transient", time.Since(started))
		return
	}
	platformReq.Parents, platformReq.RespondsTo = links.Parents, links.RespondsTo
	// The one place the reads are declared complete, after the last read of any
	// kind; the post takes what it returns.
	done, ref := readsCompleted(fetchR)
	if ref != nil {
		writeRouteRefusal(w, ref)
		h.lifecycle.record("platform_publish.private_read", "placement_cut", time.Since(started))
		return
	}
	platformResp, status, err := h.postPlatformPublication(r, platformReq, done)
	if err != nil {
		log.Printf("proxy: platform publish post corpusd: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to publish texture"})
		h.lifecycle.record("platform_publish.corpusd", "error", time.Since(started))
		h.lifecycle.record("platform_publish.total", "platform_error", time.Since(started))
		return
	}
	if status < 200 || status >= 300 {
		writeJSON(w, status, platformResp)
		h.lifecycle.record("platform_publish.corpusd", lifecycleHTTPStatus(status), time.Since(started))
		h.lifecycle.record("platform_publish.total", lifecycleHTTPStatus(status), time.Since(started))
		return
	}
	if resp, ok := platformResp.(*platform.PublishTextureResponse); ok && resp.RoutePath != "" {
		resp.PublicURL = publicURLForRoute(r, resp.RoutePath)
		if resp.PermalinkPath != "" {
			resp.PermalinkURL = publicURLForRoute(r, resp.PermalinkPath)
		}
	}
	writeJSON(w, status, platformResp)
	h.lifecycle.record("platform_publish.corpusd", lifecycleHTTPStatus(status), time.Since(started))
	h.lifecycle.record("platform_publish.total", "published", time.Since(started))
	// The computer that published hears what happens to it: tell it, after the
	// response, so it arms its polls of the notice and op-ed feeds. Best
	// effort on its own bounded context; a publish is never delayed or failed
	// by it, and the next publish tells it again.
	go h.tellComputerPublished(fetchR.Context(), autoputerURL, authResult.UserID, req.DocID)
}

func validateOptionalJSONObject(raw json.RawMessage, label string) error {
	if len(raw) == 0 {
		return nil
	}
	if !json.Valid(raw) {
		return fmt.Errorf("%s must be valid JSON", label)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("%s must be a JSON object", label)
	}
	return nil
}

func (h *Handler) enrichTexturePublicationSourceEntities(r *http.Request, autoputerURL, userID string, raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	var entities []any
	if err := json.Unmarshal(raw, &entities); err != nil {
		return raw, nil
	}
	if len(entities) == 0 {
		return raw, nil
	}
	changed := false
	forwarded := 0
	for _, value := range entities {
		entity, ok := value.(map[string]any)
		if !ok || !sourceEntityAllowsPublishedSnapshot(entity) || mapValue(entity["reader_snapshot"]) != nil {
			continue
		}
		if siteRouteFrom(r.Context()) != nil {
			// One request is not many forwards: past the cap an entity keeps
			// its excerpt and the snapshot is not read.
			if forwarded++; forwarded > maxSiteSourceReads {
				entity["reader_snapshot_status"] = sourceSnapshotStatus(sourcecontract.ReaderArtifactStateBoundedExcerptOnly, "source_snapshot_limit", nil)
				changed = true
				continue
			}
		}
		item, status, ok, err := h.publicationSourceSnapshotItem(r, autoputerURL, userID, entity)
		if err != nil {
			return nil, err
		}
		if !ok {
			if status != nil {
				entity["reader_snapshot_status"] = status
				changed = true
			}
			continue
		}
		if !contentItemAllowsPublishedSnapshot(item) {
			entity["reader_snapshot_status"] = map[string]any{"state": sourcecontract.ReaderArtifactStateNotPublicationSafe}
			changed = true
			continue
		}
		text := strings.TrimSpace(item.TextContent)
		if text == "" {
			entity["reader_snapshot_status"] = map[string]any{"state": sourcecontract.ReaderArtifactStateBoundedExcerptOnly, "reason": "source_import_empty"}
			changed = true
			continue
		}
		snapshotText, truncated := truncateRunes(text, maxPublishedSourceSnapshotRunes)
		entity["reader_snapshot"] = map[string]any{
			"snapshot_kind":       "cleaned_reader_markdown",
			"source":              "content_item",
			"source_content_id":   item.ContentID,
			"title":               firstNonEmptyString(item.Title, item.SourceURL, item.CanonicalURL),
			"source_url":          item.SourceURL,
			"canonical_url":       item.CanonicalURL,
			"media_type":          "text/markdown",
			"original_media_type": item.MediaType,
			"content_hash":        item.ContentHash,
			"text_content":        snapshotText,
			"text_char_count":     len([]rune(text)),
			"truncated":           truncated,
			"access_scope":        "publication_reader",
		}
		entity["reader_snapshot_status"] = map[string]any{
			"state":           sourcecontract.ReaderArtifactStateReady,
			"text_char_count": len([]rune(text)),
			"truncated":       truncated,
		}
		status = mapValue(entity["reader_snapshot_status"])
		for key, value := range publicationReaderSnapshotQuality(item) {
			status[key] = value
		}
		changed = true
	}
	if !changed {
		return raw, nil
	}
	out, err := json.Marshal(entities)
	if err != nil {
		return nil, fmt.Errorf("marshal enriched source_entities: %w", err)
	}
	return out, nil
}

func (h *Handler) publicationSourceSnapshotItem(r *http.Request, autoputerURL, userID string, entity map[string]any) (autoputerContentItem, map[string]any, bool, error) {
	if contentID := sourceEntityContentID(entity); contentID != "" {
		var item autoputerContentItem
		if err := h.fetchAutoputerJSON(r, autoputerURL, "/api/content/items/"+url.PathEscape(contentID), userID, &item); err != nil {
			return autoputerContentItem{}, nil, false, fmt.Errorf("load content item %s: %w", contentID, err)
		}
		if item.OwnerID != userID || item.ContentID != contentID {
			return autoputerContentItem{}, nil, false, fmt.Errorf("content item %s does not belong to authenticated user", contentID)
		}
		return item, nil, true, nil
	}
	sourceURL := sourceEntityTargetURL(entity)
	if sourceURL == "" {
		return autoputerContentItem{}, sourceSnapshotStatus("source_target_missing", "source_target_missing", nil), false, nil
	}
	item, err := h.importComputerURLContent(r, autoputerURL, userID, sourceURL, sourceEntityImportQuery(entity))
	if err != nil {
		if siteTransient(r, err) {
			return autoputerContentItem{}, nil, false, err
		}
		log.Printf("proxy: platform publish source URL snapshot import failed for %s: %v", sourceURL, err)
		return autoputerContentItem{}, sourceSnapshotStatus("import_failed", "source_import_failed", classifySourceImportError(err)), false, nil
	}
	if item.OwnerID != userID {
		return autoputerContentItem{}, nil, false, fmt.Errorf("imported source URL item does not belong to authenticated user")
	}
	return item, nil, true, nil
}

func sourceSnapshotStatus(state, reason string, attrs map[string]any) map[string]any {
	if normalized := sourcecontract.NormalizeReaderArtifactState(state); normalized != "" {
		state = normalized
	}
	status := map[string]any{"state": state}
	if strings.TrimSpace(reason) != "" {
		status["reason"] = strings.TrimSpace(reason)
	}
	for key, value := range attrs {
		if strings.TrimSpace(key) == "" || value == nil {
			continue
		}
		if text, ok := value.(string); ok && strings.TrimSpace(text) == "" {
			continue
		}
		status[key] = value
	}
	return status
}

func classifySourceImportError(err error) map[string]any {
	message := ""
	if err != nil {
		message = strings.ToLower(err.Error())
	}
	out := map[string]any{"error_class": "import_error"}
	for _, status := range []int{400, 401, 403, 404, 408, 429, 500, 502, 503, 504} {
		if strings.Contains(message, fmt.Sprintf("%d", status)) {
			out["http_status"] = status
			out["error_class"] = fmt.Sprintf("http_%d", status)
			return out
		}
	}
	switch {
	case strings.Contains(message, "timeout"), strings.Contains(message, "deadline exceeded"):
		out["error_class"] = "timeout"
	case strings.Contains(message, "no such host"), strings.Contains(message, "dns"):
		out["error_class"] = "dns_error"
	case strings.Contains(message, "low-content"):
		out["error_class"] = "low_content"
	}
	return out
}

func sourceEntityAllowsPublishedSnapshot(entity map[string]any) bool {
	provenance := mapValue(entity["provenance"])
	rights := strings.ToLower(strings.TrimSpace(stringValue(provenance["rights_scope"])))
	switch rights {
	case "public_source", "official_public_source", "public_domain", "open_access", "public_url_snapshot":
		return true
	}
	policy := mapValue(entity["publication_policy"])
	if policy == nil {
		policy = mapValue(entity["access_policy"])
	}
	return boolValue(policy["publish_source_snapshot"]) || boolValue(policy["reader_snapshot"])
}

func contentItemAllowsPublishedSnapshot(item autoputerContentItem) bool {
	provenance := jsonObjectValue(item.Provenance)
	rights := strings.ToLower(strings.TrimSpace(stringValue(provenance["rights_scope"])))
	switch rights {
	case "", "public_source", "official_public_source", "public_domain", "open_access":
		return true
	case "private_user_source":
		return false
	}
	return boolValue(provenance["publish_source_snapshot"]) || boolValue(provenance["reader_snapshot"])
}

func sourceEntityContentID(entity map[string]any) string {
	target := mapValue(entity["target"])
	if strings.TrimSpace(stringValue(target["kind"])) == "content_item" {
		if id := strings.TrimSpace(stringValue(target["id"])); id != "" {
			return id
		}
	}
	return firstNonEmptyString(
		stringValue(target["content_id"]),
		stringValue(target["content_item_id"]),
		stringValue(entity["content_id"]),
		stringValue(entity["content_item_id"]),
	)
}

func sourceEntityTargetURL(entity map[string]any) string {
	target := mapValue(entity["target"])
	return firstNonEmptyString(
		stringValue(target["uri"]),
		stringValue(target["canonical_url"]),
		stringValue(target["url"]),
		stringValue(entity["canonical_url"]),
		stringValue(entity["url"]),
	)
}

func sourceEntityImportQuery(entity map[string]any) string {
	display := mapValue(entity["display"])
	target := mapValue(entity["target"])
	return firstNonEmptyString(
		stringValue(entity["label"]),
		stringValue(entity["title"]),
		stringValue(display["title"]),
		stringValue(display["label"]),
		stringValue(target["title"]),
		stringValue(entity["source_entity_id"]),
		stringValue(entity["entity_id"]),
	)
}

func jsonObjectValue(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func publicationReaderSnapshotQuality(item autoputerContentItem) map[string]any {
	out := map[string]any{}
	if item.MediaType != "" {
		out["original_media_type"] = item.MediaType
	}
	if metadata := jsonObjectValue(item.Metadata); metadata != nil {
		if retrievalStrategy := stringValue(metadata["retrieval_strategy"]); retrievalStrategy != "" {
			out["retrieval_strategy"] = retrievalStrategy
		}
	}
	warnings := contentItemExtractionWarnings(item)
	if len(warnings) > 0 {
		out["warnings"] = warnings
		out["warning_count"] = len(warnings)
		out["quality"] = "warning"
	} else {
		out["warning_count"] = 0
		out["quality"] = "cleaned_reader"
	}
	return out
}

func contentItemExtractionWarnings(item autoputerContentItem) []string {
	provenance := jsonObjectValue(item.Provenance)
	if provenance == nil {
		return nil
	}
	return compactStringList(provenance["warnings"], 8)
}

func compactStringList(value any, limit int) []string {
	values := []string{}
	seen := map[string]bool{}
	appendValue := func(raw any) {
		text := strings.TrimSpace(fmt.Sprint(raw))
		if text == "" || seen[text] {
			return
		}
		seen[text] = true
		values = append(values, text)
	}
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			appendValue(item)
			if limit > 0 && len(values) >= limit {
				break
			}
		}
	case []string:
		for _, item := range typed {
			appendValue(item)
			if limit > 0 && len(values) >= limit {
				break
			}
		}
	case string:
		appendValue(typed)
	}
	return values
}

func mapValue(value any) map[string]any {
	if typed, ok := value.(map[string]any); ok {
		return typed
	}
	return nil
}

func stringValue(value any) string {
	if typed, ok := value.(string); ok {
		return strings.TrimSpace(typed)
	}
	return ""
}

func boolValue(value any) bool {
	if typed, ok := value.(bool); ok {
		return typed
	}
	if typed, ok := value.(string); ok {
		return strings.EqualFold(strings.TrimSpace(typed), "true")
	}
	return false
}

func truncateRunes(value string, limit int) (string, bool) {
	if limit <= 0 {
		return "", value != ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value, false
	}
	return string(runes[:limit]), true
}

func (h *Handler) fetchAutoputerJSON(r *http.Request, autoputerBase, path, userID string, out any) error {
	return h.fetchAutoputerJSONWithContext(r.Context(), autoputerBase, path, userID, out)
}

func (h *Handler) fetchAutoputerJSONWithContext(ctx context.Context, autoputerBase, path, userID string, out any) error {
	target, err := joinBasePath(autoputerBase, path)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("build autoputer request: %w", err)
	}
	req.Header.Set("X-Authenticated-User", userID)
	client := h.autoputerClient(ctx, 30*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("call autoputer: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return &autoputerStatusError{Status: resp.StatusCode, Body: strings.TrimSpace(string(body)), Site: siteRouteFrom(ctx) != nil}
	}
	if siteRouteFrom(ctx) != nil {
		return decodeSiteJSON(resp.Body, out)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode autoputer response: %w", err)
	}
	return nil
}

func (h *Handler) importComputerURLContent(r *http.Request, autoputerBase, userID, sourceURL, query string) (autoputerContentItem, error) {
	target, err := joinBasePath(autoputerBase, "/api/content/import-url")
	if err != nil {
		return autoputerContentItem{}, err
	}
	payload := map[string]string{"url": sourceURL}
	if strings.TrimSpace(query) != "" {
		payload["query"] = strings.TrimSpace(query)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return autoputerContentItem{}, fmt.Errorf("marshal content import request: %w", err)
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, bytes.NewReader(data))
	if err != nil {
		return autoputerContentItem{}, fmt.Errorf("build autoputer import request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Authenticated-User", userID)
	client := h.autoputerClient(r.Context(), 30*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return autoputerContentItem{}, fmt.Errorf("call autoputer import: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return autoputerContentItem{}, &autoputerStatusError{Status: resp.StatusCode, Body: strings.TrimSpace(string(body)), Import: true, Site: siteRouteFrom(r.Context()) != nil}
	}
	var item autoputerContentItem
	if siteRouteFrom(r.Context()) != nil {
		// The same bound and single-value rule as every other read of a site.
		if err := decodeSiteJSON(resp.Body, &item); err != nil {
			return autoputerContentItem{}, err
		}
		return item, nil
	}
	if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
		return autoputerContentItem{}, fmt.Errorf("decode autoputer import response: %w", err)
	}
	return item, nil
}

// readTexturePublication serves GET /api/platform/texture/publications
// ?doc_id=: the caller's own publication of one doc, whatever its mode and
// whether or not the front list shows it. The owner is the authenticated
// user; the query names only the doc.
func (h *Handler) readTexturePublication(w http.ResponseWriter, r *http.Request) {
	authResult, err := h.authenticate(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if !h.authorizeAPIKeyScope(w, r, authResult) {
		return
	}
	if _, ok := h.requireAPIKeyComputerTarget(w, r, authResult, "", requestDesktopID(r)); !ok {
		return
	}
	docID := strings.TrimSpace(r.URL.Query().Get("doc_id"))
	if docID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "doc_id is required"})
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/platform/publications/owned")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to read publication"})
		return
	}
	target += "?" + url.Values{"owner_id": {authResult.UserID}, "doc_id": {docID}}.Encode()
	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to read publication"})
		return
	}
	hostauth.MarkInternal(httpReq)
	resp, err := h.corpusd.Do(httpReq)
	if err != nil {
		log.Printf("proxy: owned publication read: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to read publication"})
		return
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readPlatformBody(resp.Body, resp.ContentLength)
	if err != nil {
		log.Printf("proxy: owned publication read: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to read publication"})
		return
	}
	if resp.StatusCode != http.StatusOK {
		var out errorResponse
		if err := json.Unmarshal(body, &out); err != nil || out.Error == "" {
			out.Error = fmt.Sprintf("corpusd status %d", resp.StatusCode)
		}
		writeJSON(w, resp.StatusCode, out)
		return
	}
	var out struct {
		platform.OwnedPublication
		PublicURL string `json:"public_url,omitempty"`
	}
	if err := json.Unmarshal(body, &out.OwnedPublication); err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to read publication"})
		return
	}
	if out.Route.Bare != "" {
		out.PublicURL = publicURLForRoute(r, out.Route.Bare)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) postPlatformPublication(r *http.Request, req platform.PublishTextureRequest, done readsComplete) (any, int, error) {
	if !done.vouched {
		return nil, 0, errors.New("the reads of the computer were not declared complete")
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/platform/publications/texture")
	if err != nil {
		return nil, 0, err
	}
	data, err := json.Marshal(req)
	if err != nil {
		return nil, 0, fmt.Errorf("marshal platform request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, bytes.NewReader(data))
	if err != nil {
		return nil, 0, fmt.Errorf("build platform request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(httpReq)
	resp, err := h.corpusd.Do(httpReq)
	if err != nil {
		return nil, 0, fmt.Errorf("call corpusd: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readPlatformBody(resp.Body, resp.ContentLength)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read corpusd response: %w", err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var out platform.PublishTextureResponse
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, resp.StatusCode, fmt.Errorf("decode corpusd response: %w", err)
		}
		return &out, resp.StatusCode, nil
	}
	var out errorResponse
	if err := json.Unmarshal(body, &out); err != nil || out.Error == "" {
		out.Error = strings.TrimSpace(string(body))
		if out.Error == "" {
			out.Error = fmt.Sprintf("corpusd status %d", resp.StatusCode)
		}
	}
	return out, resp.StatusCode, nil
}

func joinBasePath(rawBase, path string) (string, error) {
	u, err := url.Parse(strings.TrimRight(rawBase, "/"))
	if err != nil {
		return "", fmt.Errorf("parse base URL: %w", err)
	}
	u.Path = "/" + strings.TrimLeft(path, "/")
	u.RawQuery = ""
	return u.String(), nil
}

func publicURLForRoute(r *http.Request, routePath string) string {
	proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if proto == "" {
		proto = "https"
		if r.TLS == nil && strings.HasPrefix(r.Host, "127.0.0.1") {
			proto = "http"
		}
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return routePath
	}
	return proto + "://" + host + "/" + strings.TrimLeft(routePath, "/")
}

func textureSourceEntitiesRequireBodyDoc(sourceEntities, bodyDoc json.RawMessage) bool {
	sourceEntitiesText := strings.TrimSpace(string(sourceEntities))
	if sourceEntitiesText == "" || sourceEntitiesText == "null" || sourceEntitiesText == "[]" {
		return false
	}
	return strings.TrimSpace(string(bodyDoc)) == ""
}
