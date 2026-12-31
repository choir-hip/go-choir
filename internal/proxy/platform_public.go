package proxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/types"
)

type proposalRequest struct {
	DocID                string                     `json:"doc_id"`
	RevisionID           string                     `json:"revision_id,omitempty"`
	PublicationVersionID string                     `json:"publication_version_id,omitempty"`
	Transclusions        []platform.TransclusionRef `json:"transclusions,omitempty"`
}

type publicationProposalClientResponse struct {
	ProposalID           string   `json:"proposal_id"`
	PublicationID        string   `json:"publication_id"`
	PublicationVersionID string   `json:"publication_version_id"`
	SubmitterID          string   `json:"submitter_id"`
	ContentHash          string   `json:"content_hash"`
	ProposalRevisionHash string   `json:"proposal_revision_hash"`
	ArtifactManifestID   string   `json:"artifact_manifest_id"`
	TransclusionIDs      []string `json:"transclusion_ids"`
	CitationIDs          []string `json:"citation_ids"`
	DeliveryID           string   `json:"delivery_id"`
	DeliveryState        string   `json:"delivery_state"`
	State                string   `json:"state"`
}

const (
	// publicResolveCacheControl lets browsers and mobile HTTP caches serve
	// article reopens and back-navigation immediately while bounding staleness
	// on revisions or retractions. view=nav polls bypass this with no-store.
	publicResolveCacheControl = "public, max-age=60, stale-while-revalidate=300"
	// publicFrontCacheControl caches the public Store B front list briefly for
	// fast reloads and tab switches.
	publicFrontCacheControl = "public, max-age=30, stale-while-revalidate=120"
)

func (h *Handler) HandlePlatformPublicationResolve(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	routePath := strings.TrimSpace(r.URL.Query().Get("route"))
	if routePath == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "route is required"})
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/platform/publications/resolve")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	u, err := url.Parse(target)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	q := u.Query()
	q.Set("route", routePath)
	cacheControl := publicResolveCacheControl
	if r.URL.Query().Get("view") == "nav" {
		// The reader's poll for a newer version: nav alone, never cached.
		q.Set("view", "nav")
		cacheControl = "no-store"
	}
	u.RawQuery = q.Encode()
	status, err := h.relayPlatformResolve(w, r, u.String(), routePath, cacheControl)
	if err != nil {
		if platformErr, ok := err.(*platformStatusError); ok && platformErr.status == http.StatusNotFound {
			http.NotFound(w, r)
			h.lifecycle.record("platform_publication.resolve", lifecycleHTTPStatus(http.StatusNotFound), time.Since(started))
			return
		}
		log.Printf("proxy: platform publication resolve: %q", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to resolve publication"})
		return
	}
	h.lifecycle.record("platform_publication.resolve", lifecycleHTTPStatus(status), time.Since(started))
}

// resolveBundleLogBytes is the size from which a resolve bundle is logged: 1 MiB,
// the size that used to fail, and 1/64 of maxPlatformDecodeBytes. A story's bundle
// is the current version's text carried several times (artifact, payload,
// retrieval, transclusions, checks); revisions do not grow it (nav is four
// integers). A long or heavily transcluded story is large, so the line shows the
// growth before anything refuses. The route is request text: logged with %q.
const resolveBundleLogBytes = 1 << 20

// relayPlatformResolve streams corpusd's resolve answer to the client. The proxy
// adds nothing to the bundle (same type both sides, no re-shaping), so it is
// copied through without buffering: no size bound can truncate it. Three things
// keep that honest:
//   - It uses corpusdRelay, whose total timeout is the server's write budget: the
//     client's drain is inside the call, and the shared 30 s corpusd client would
//     cut a slow phone's download that the buffered path delivered.
//   - A non-2xx answer, or a 2xx with no body (the old decode turned that into a
//     502), is returned as an error before anything is written to w.
//   - A copy that fails after the header is sent cannot be repaired: a chunked 200
//     with a short body looks complete to the client. So it is logged and the
//     connection is aborted (http.ErrAbortHandler), and the client sees a
//     transport error, not a clean 200.
func (h *Handler) relayPlatformResolve(w http.ResponseWriter, r *http.Request, target, route, cacheControl string) (int, error) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		return 0, fmt.Errorf("build platform request: %w", err)
	}
	hostauth.MarkInternal(req)
	resp, err := h.corpusdRelay.Do(req)
	if err != nil {
		return 0, fmt.Errorf("call corpusd: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return resp.StatusCode, &platformStatusError{status: resp.StatusCode, body: string(body)}
	}
	body := bufio.NewReader(resp.Body)
	if _, err := body.Peek(1); err != nil {
		return resp.StatusCode, fmt.Errorf("corpusd answered %d with an empty or unreadable body: %v", resp.StatusCode, err)
	}
	w.Header().Set("Content-Type", "application/json")
	if resp.StatusCode == http.StatusOK && cacheControl != "" {
		w.Header().Set("Cache-Control", cacheControl)
	}
	w.WriteHeader(resp.StatusCode)
	n, err := io.Copy(w, body)
	if n >= resolveBundleLogBytes {
		log.Printf("proxy: platform publication resolve bundle size: route=%q bytes=%d", route, n)
	}
	if err != nil {
		log.Printf("proxy: platform publication resolve: relay broke after %d bytes of route=%q, aborting the connection: %q", n, route, err)
		h.lifecycle.record("platform_publication.resolve", lifecycleHTTPStatus(http.StatusBadGateway), 0)
		panic(http.ErrAbortHandler)
	}
	return resp.StatusCode, nil
}

// HandlePlatformFrontStories serves the Autopaper front list to anyone,
// signed in or not. It forwards to corpusd, which reads Store B alone: no
// computer is resolved or called, so the front page stays up while the
// paper computer is stopped (Cut 2 unit 2b, Reader W3a).
func (h *Handler) HandlePlatformFrontStories(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/platform/publications/front")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	u, err := url.Parse(target)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	q := u.Query()
	if limit := strings.TrimSpace(r.URL.Query().Get("limit")); limit != "" {
		q.Set("limit", limit)
	}
	if cursor := strings.TrimSpace(r.URL.Query().Get("cursor")); cursor != "" {
		q.Set("cursor", cursor)
	}
	if section := strings.TrimSpace(r.URL.Query().Get("section")); section != "" {
		q.Set("section", section)
	}
	u.RawQuery = q.Encode()
	var out platform.FrontPage
	status, err := h.getPlatformJSON(r, u.String(), &out)
	if err != nil {
		if platformErr, ok := err.(*platformStatusError); ok && platformErr.status == http.StatusBadRequest {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid front list request"})
			h.lifecycle.record("platform_front.list", lifecycleHTTPStatus(http.StatusBadRequest), time.Since(started))
			return
		}
		log.Printf("proxy: platform front stories: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to list stories"})
		h.lifecycle.record("platform_front.list", "platform_error", time.Since(started))
		return
	}
	if status == http.StatusOK {
		w.Header().Set("Cache-Control", publicFrontCacheControl)
	}
	writeJSON(w, status, out)
	h.lifecycle.record("platform_front.list", lifecycleHTTPStatus(status), time.Since(started))
}

const (
	// publicAskQueryMaxBytes is the most words one public ask may carry. It is
	// corpusd's own bound (platform.askQueryMaxBytes); the proxy refuses an
	// over-long ask itself so a stranger's oversize query never reaches it.
	publicAskQueryMaxBytes = 300
	// publicAskDefaultLimit and publicAskMaxLimit are how many stories a
	// public ask is for: the landing page's edition holds 18; at most 24.
	publicAskDefaultLimit = 18
	publicAskMaxLimit     = 24
	// publicAskCacheControl lets a browser absorb a repeated chip click; a
	// published story set moves slowly and the ask costs no model call.
	publicAskCacheControl = "public, max-age=60"
)

// HandlePlatformPublishedAsk serves GET /api/platform/publications/ask?q=&limit=
// to anyone, signed in or not: the visitor's words asked of the paper's
// published stories (keyword and vector in one answer, corpusd's AskPublished)
// with no model call. It is the public landing page's prompt bar. Like the
// front list it reads Store B alone through corpusd: no computer is resolved or
// called, and none of the visitor's headers or cookies are forwarded. A stranger
// is bounded here: the words 1 to 300 bytes, the count 1 to 24 (default 18).
func (h *Handler) HandlePlatformPublishedAsk(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" || len(query) > publicAskQueryMaxBytes {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "the query must be 1 to 300 bytes"})
		h.lifecycle.record("platform_published_ask", lifecycleHTTPStatus(http.StatusBadRequest), time.Since(started))
		return
	}
	limit := publicAskDefaultLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "limit must be an integer"})
			h.lifecycle.record("platform_published_ask", lifecycleHTTPStatus(http.StatusBadRequest), time.Since(started))
			return
		}
		limit = min(max(n, 1), publicAskMaxLimit)
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/platform/published/ask")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	u, err := url.Parse(target)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("limit", strconv.Itoa(limit))
	u.RawQuery = q.Encode()
	var out platform.PublishedAsk
	status, err := h.getPlatformJSON(r, u.String(), &out)
	if err != nil {
		if platformErr, ok := err.(*platformStatusError); ok && platformErr.status == http.StatusBadRequest {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid ask request"})
			h.lifecycle.record("platform_published_ask", lifecycleHTTPStatus(http.StatusBadRequest), time.Since(started))
			return
		}
		log.Printf("proxy: platform published ask: %v", err)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to ask the paper"})
		h.lifecycle.record("platform_published_ask", "platform_error", time.Since(started))
		return
	}
	// A capped or partial answer (the index still building, rows unread) is
	// not cacheable: a thin answer must not outlive the moment that made it.
	if out.Capped || out.Partial != "" || out.Vector != "answered" {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", publicAskCacheControl)
	}
	writeJSON(w, status, out)
	h.lifecycle.record("platform_published_ask", lifecycleHTTPStatus(status), time.Since(started))
}

func (h *Handler) HandlePlatformPublicationExport(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	routePath := strings.TrimSpace(r.URL.Query().Get("route"))
	if routePath == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "route is required"})
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/platform/publications/export")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	u, err := url.Parse(target)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	q := u.Query()
	q.Set("route", routePath)
	q.Set("format", r.URL.Query().Get("format"))
	u.RawQuery = q.Encode()
	var out platform.PublicationExport
	status, err := h.getPlatformJSON(r, u.String(), &out)
	if err != nil {
		if platformErr, ok := err.(*platformStatusError); ok && platformErr.status == http.StatusNotFound {
			http.NotFound(w, r)
			h.lifecycle.record("platform_publication.export", lifecycleHTTPStatus(http.StatusNotFound), time.Since(started))
			return
		}
		log.Printf("proxy: platform publication export: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to export publication"})
		return
	}
	// raw=1 returns a text format's body as itself, so choir.Read can
	// capture a published piece (it refuses the JSON envelope).
	if r.URL.Query().Get("raw") == "1" {
		if status != http.StatusOK || out.Content == "" || out.ContentBase64 != "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "raw export needs a text format (txt, md or html)"})
			return
		}
		w.Header().Set("Content-Type", firstNonEmptyString(out.MediaType, "text/plain; charset=utf-8"))
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, out.Content)
		h.lifecycle.record("platform_publication.export", lifecycleHTTPStatus(status), time.Since(started))
		return
	}
	writeJSON(w, status, out)
	h.lifecycle.record("platform_publication.export", lifecycleHTTPStatus(status), time.Since(started))
}

func (h *Handler) HandlePlatformRetrievalSearch(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/platform/retrieval/search")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	u, err := url.Parse(target)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	q := u.Query()
	q.Set("q", r.URL.Query().Get("q"))
	u.RawQuery = q.Encode()
	var out platform.RetrievalSearchResponse
	status, err := h.getPlatformJSON(r, u.String(), &out)
	if err != nil {
		log.Printf("proxy: platform retrieval search: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to search published retrieval sources"})
		return
	}
	writeJSON(w, status, out)
	h.lifecycle.record("platform_retrieval.search", lifecycleHTTPStatus(status), time.Since(started))
}

func (h *Handler) HandlePublicationProposal(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	publicationID := publicationIDFromAPIProposalPath(r.URL.Path)
	if publicationID == "" {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
		return
	}
	authResult, err := h.authenticate(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		h.lifecycle.record("platform_proposal.auth", "unauthorized", time.Since(started))
		return
	}
	if !h.authorizeAPIKeyScope(w, r, authResult) {
		h.lifecycle.record("platform_proposal.authz", "forbidden", time.Since(started))
		return
	}

	desktopID := requestDesktopID(r)
	computerTarget, ok := h.requireAPIKeyComputerTarget(w, r, authResult, "", desktopID)
	if !ok {
		h.lifecycle.record("platform_proposal.authz", "forbidden", time.Since(started))
		return
	}
	var req proposalRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request body"})
		return
	}
	req.DocID = strings.TrimSpace(req.DocID)
	req.RevisionID = strings.TrimSpace(req.RevisionID)
	if req.DocID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "doc_id is required"})
		return
	}

	route, err := h.resolveComputerRouteForComputerTarget(r.Context(), authResult, computerTarget, desktopID)
	if err != nil {
		log.Printf("proxy: platform proposal resolve autoputer: %v", err)
		writeAutoputerResolveFailure(w, http.StatusBadGateway, "failed to resolve user autoputer", err)
		return
	}
	// A computer on a site is read through the signed forward (beginComputerReads).
	fetchR, release, ref := h.beginComputerReads(r, route)
	if ref != nil {
		writeRouteRefusal(w, ref)
		return
	}
	defer release()
	autoputerURL := route.URL
	var doc autoputerTextureDocument
	if err := h.fetchAutoputerJSON(fetchR, autoputerURL, "/api/texture/documents/"+url.PathEscape(req.DocID), authResult.UserID, &doc); err != nil {
		log.Printf("proxy: platform proposal fetch document: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to load private texture document"})
		return
	}
	if doc.OwnerID != authResult.UserID || doc.DocID != req.DocID {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "document does not belong to authenticated user"})
		return
	}
	if req.RevisionID == "" {
		req.RevisionID = doc.CurrentRevisionID
	}
	if req.RevisionID == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "document has no revision to propose"})
		return
	}
	var rev autoputerTextureRevision
	if err := h.fetchAutoputerJSON(fetchR, autoputerURL, "/api/texture/revisions/"+url.PathEscape(req.RevisionID), authResult.UserID, &rev); err != nil {
		log.Printf("proxy: platform proposal fetch revision: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to load private texture revision"})
		return
	}
	if rev.OwnerID != authResult.UserID || rev.DocID != req.DocID || rev.RevisionID != req.RevisionID {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "revision does not belong to authenticated document"})
		return
	}

	platformReq := platform.SubmitPublicationProposalRequest{
		PublicationID:        publicationID,
		PublicationVersionID: strings.TrimSpace(req.PublicationVersionID),
		SubmitterID:          authResult.UserID,
		SubmitterDocID:       doc.DocID,
		SubmitterRevisionID:  rev.RevisionID,
		Title:                doc.Title,
		Content:              rev.Content,
		Transclusions:        req.Transclusions,
		Citations:            rev.Citations,
		RequestedBy:          authResult.UserID,
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/platform/publications/"+url.PathEscape(publicationID)+"/proposals")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	data, err := json.Marshal(platformReq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, bytes.NewReader(data))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(httpReq)
	resp, err := h.corpusd.Do(httpReq)
	if err != nil {
		log.Printf("proxy: platform proposal post corpusd: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to submit publication proposal"})
		return
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readPlatformBody(resp.Body, resp.ContentLength)
	if err != nil {
		log.Printf("proxy: platform proposal post: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to read platform response"})
		return
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var out platform.SubmitPublicationProposalResponse
		if err := json.Unmarshal(body, &out); err != nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to decode platform response"})
			return
		}
		// corpusd records the proposal for its author (delivery_state
		// recorded_for_author). There is no guest delivery: R3d deleted the
		// author computer's /internal/texture/proposals route, and the proxy
		// must not resolve (and so start) the author's computer for a reader.
		writeJSON(w, resp.StatusCode, publicationProposalClientResponse{
			ProposalID:           out.ProposalID,
			PublicationID:        out.PublicationID,
			PublicationVersionID: out.PublicationVersionID,
			SubmitterID:          out.SubmitterID,
			ContentHash:          out.ContentHash,
			ProposalRevisionHash: out.ProposalRevisionHash,
			ArtifactManifestID:   out.ArtifactManifestID,
			TransclusionIDs:      out.TransclusionIDs,
			CitationIDs:          out.CitationIDs,
			DeliveryID:           out.DeliveryID,
			DeliveryState:        out.DeliveryState,
			State:                out.State,
		})
		h.lifecycle.record("platform_proposal.total", lifecycleHTTPStatus(resp.StatusCode), time.Since(started))
		return
	}
	var out errorResponse
	if err := json.Unmarshal(body, &out); err != nil || out.Error == "" {
		out.Error = strings.TrimSpace(string(body))
		if out.Error == "" {
			out.Error = fmt.Sprintf("corpusd status %d", resp.StatusCode)
		}
	}
	writeJSON(w, resp.StatusCode, out)
	h.lifecycle.record("platform_proposal.total", lifecycleHTTPStatus(resp.StatusCode), time.Since(started))
}

// maxPlatformDecodeBytes bounds what the proxy buffers to decode from corpusd:
// 64 MiB, about 180 times the largest bundle seen (361 KB) and 64 times the old
// limit that truncated a live story. It exists so a runaway answer cannot fill the
// proxy's memory, not to fit a real story; past it the call fails with an explicit
// "too large" error, never a truncated read. A var so a test can lower it.
var maxPlatformDecodeBytes int64 = 64 << 20

type platformBodyTooLargeError struct {
	limit    int64
	upstream int64 // Content-Length, or -1 when the upstream did not say
}

func (e *platformBodyTooLargeError) Error() string {
	if e.upstream >= 0 {
		return fmt.Sprintf("corpusd response too large: %d bytes upstream, bound %d", e.upstream, e.limit)
	}
	return fmt.Sprintf("corpusd response too large: more than the bound of %d bytes (upstream length unknown)", e.limit)
}

// readPlatformBody reads a body that must be decoded, refusing (not truncating)
// one over maxPlatformDecodeBytes. contentLength is the upstream's, or -1.
func readPlatformBody(body io.Reader, contentLength int64) ([]byte, error) {
	if contentLength > maxPlatformDecodeBytes {
		return nil, &platformBodyTooLargeError{limit: maxPlatformDecodeBytes, upstream: contentLength}
	}
	data, err := io.ReadAll(io.LimitReader(body, maxPlatformDecodeBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxPlatformDecodeBytes {
		return nil, &platformBodyTooLargeError{limit: maxPlatformDecodeBytes, upstream: contentLength}
	}
	return data, nil
}

type platformStatusError struct {
	status int
	body   string
}

func (e *platformStatusError) Error() string {
	return fmt.Sprintf("corpusd status %d: %s", e.status, strings.TrimSpace(e.body))
}

func (h *Handler) getPlatformJSON(r *http.Request, target string, out any) (int, error) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		return 0, fmt.Errorf("build platform request: %w", err)
	}
	hostauth.MarkInternal(req)
	resp, err := h.corpusd.Do(req)
	if err != nil {
		return 0, fmt.Errorf("call corpusd: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readPlatformBody(resp.Body, resp.ContentLength)
	if err != nil {
		return resp.StatusCode, fmt.Errorf("read corpusd response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, &platformStatusError{status: resp.StatusCode, body: string(body)}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return resp.StatusCode, fmt.Errorf("decode corpusd response: %w", err)
	}
	return resp.StatusCode, nil
}

func publicationIDFromAPIProposalPath(path string) string {
	const prefix = "/api/platform/publications/"
	const suffix = "/proposals"
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return ""
	}
	return strings.Trim(strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix), "/")
}

// HandlePlatformEvents serves only corpusd's public projection, without
// resolving a computer or forwarding caller credentials.
func (h *Handler) HandlePlatformEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, types.InternalEventsPath)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "invalid corpus URL"})
		return
	}
	q := url.Values{}
	for _, key := range []string{"event_id", "limit", "beat", "cursor"} {
		if v := r.URL.Query().Get(key); v != "" {
			q.Set(key, v)
		}
	}
	var page types.EventPage
	status, err := h.getPlatformJSON(r, target+"?"+q.Encode(), &page)
	if err != nil {
		if status == http.StatusBadRequest {
			writeJSON(w, status, errorResponse{Error: "invalid event query"})
			return
		}
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "event lookup failed"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) HandlePlatformDeskTexture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		writeJSON(w, 405, errorResponse{Error: "method not allowed"})
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/platform/desks/texture")
	if err != nil {
		writeJSON(w, 502, errorResponse{Error: "invalid platform URL"})
		return
	}
	var out platform.DeskTexture
	status, err := h.getPlatformJSON(r, target+"?slug="+url.QueryEscape(r.URL.Query().Get("slug")), &out)
	if err != nil {
		if status != 400 && status != 404 {
			status = 502
		}
		writeJSON(w, status, errorResponse{Error: "desk unavailable"})
		return
	}
	writeJSON(w, status, out)
}
