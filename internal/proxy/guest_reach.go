// Guest-reach decisions of this package, moved here whole from handlers.go so the
// security-epoch gate (nix/guest-security-surfaces.txt) sees a change to them. A
// change to this file changes what a guest computer may reach on the host.
// Keep it to those decisions; put anything else in another file.

package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// HandlePlatformObjectGraph forwards object graph API requests from the
// runtime (inside a VM) to corpusd. Guest requests are bound by their tap
// source address to the owning computer before the proxy becomes corpusd's
// loopback internal caller.
func (h *Handler) HandlePlatformObjectGraph(w http.ResponseWriter, r *http.Request) {
	guest, err := h.authorizePlatformObjectGraphCaller(r)
	if err != nil {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: err.Error()})
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, r.URL.Path)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build corpusd URL"})
		return
	}
	rawQuery, relayBody := r.URL.RawQuery, io.Reader(r.Body)
	if isGuestFeedPath(r.URL.Path) && !trustedInternalProxyTransport(r) {
		var scopeErr error
		if rawQuery, relayBody, scopeErr = h.scopeGuestFeedRequest(r); scopeErr != nil {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: scopeErr.Error()})
			return
		}
	}
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	httpReq, err := http.NewRequestWithContext(r.Context(), r.Method, target, relayBody)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build corpusd request"})
		return
	}
	// The proxy is the trusted internal caller to corpusd. Strip any
	// caller-supplied X-Internal-Caller header and set it ourselves so a
	// VM process cannot forge internal-caller privileges.
	hostauth.MarkInternal(httpReq)
	// corpusd cannot tell a relayed guest from the host, so the proxy names
	// the owner it bound; corpusd uses it to keep an owner's private
	// captures from another owner's guest.
	// A guest-bound request always carries the header, empty when the bound
	// owner is empty (corpusd then refuses private captures), never absent.
	if guest != nil {
		httpReq.Header.Set(guestident.HeaderBoundOwner, strings.TrimSpace(guest.UserID))
	}
	if v := r.Header.Get("Content-Type"); v != "" {
		httpReq.Header.Set("Content-Type", v)
	}

	resp, err := h.corpusd.Do(httpReq)
	if err != nil {
		log.Printf("proxy: corpusd objectgraph: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to reach corpusd"})
		return
	}
	defer func() { _ = resp.Body.Close() }()

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/json"
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		log.Printf("proxy: corpusd objectgraph copy: %v", err)
	}
}

// RegisterRoutes registers all proxy routes on the given server.
// The proxy /health handler is registered via SetHealthHandler to
// override the default server health handler with one that reports
// upstream autoputer reachability.
func RegisterRoutes(s *server.Server, h *Handler) {
	s.SetHealthHandler(h.HandleHealth)
	s.HandleFunc(appleAppSiteAssociationPath, h.HandleAppleAppSiteAssociation)
	s.HandleFunc(assetlinksPath, h.HandleAndroidAssetLinks)
	s.HandleFunc("/api/shell/bootstrap", h.HandleBootstrap)
	s.HandleFunc("/api/ws", h.HandleWS)
	// The Choir Desk Live tab's owner-only telemetry aggregate. Registered
	// here beside the route table; the handler applies its own client-header
	// strip, owner gate and no-store cache header.
	s.HandleFunc(choirTelemetryPath, h.HandleChoirTelemetry)
	s.HandleFunc("/api/", h.HandleAPI)
	// VAL-GATEWAY-002: Deny all browser access to /provider/* routes.
	// The gateway is the only component authorized to call upstream
	// providers; browser callers must never bypass the runtime/proxy
	// boundary to invoke inference directly.
	s.HandleFunc("/provider/", h.HandleProviderDeny)
	// VAL-VM-012: Deny all browser access to /internal/vmctl/* routes.
	// vmctl control endpoints are internal-only; they must not be
	// exposed as public browser-facing routes.
	s.HandleFunc("/internal/vmctl/", h.HandleVMctlDeny)
	// Object graph API: forward runtime objectgraph HTTPStore calls to
	// corpusd. The runtime (inside a VM) reaches corpusd through the
	// proxy; these routes pass through /internal/platform/objects and
	// /internal/platform/edges to corpusd's object graph handler.
	s.HandleFunc("/internal/platform/objects", h.HandlePlatformObjectGraph)
	s.HandleFunc("/internal/platform/objects/", h.HandlePlatformObjectGraph)
	s.HandleFunc("/internal/platform/edges", h.HandlePlatformObjectGraph)
	// Autopaper captures (W1b2): a guest writes one poll's captures and reads
	// shared capture bodies through the same bound-guest pass-through.
	s.HandleFunc("/internal/platform/captures", h.HandlePlatformObjectGraph)
	s.HandleFunc("/internal/platform/captures/bodies/", h.HandlePlatformObjectGraph)
	s.HandleFunc("/internal/platform/captures/", h.HandlePlatformObjectGraph)
	// Research's read-only search over published stories and opinion pieces
	// (guest_authority.go carves out this one GET path).
	s.HandleFunc("/internal/platform/published/search", h.HandlePlatformObjectGraph)
	// The Autoradio desk's ask of the paper: the same carve-out, one more path.
	s.HandleFunc("/internal/platform/published/ask", h.HandlePlatformObjectGraph)
	// Corpus-native read of an active public published story's blocks.
	s.HandleFunc("/internal/platform/published/story", h.HandlePlatformObjectGraph)
	// Bounded read of a featured-feed podcast clip or transcript span.
	s.HandleFunc("/internal/platform/published/podcast", h.HandlePlatformObjectGraph)
	// A computer's polls of its op-ed and notice feeds, and the paper's
	// verdict post (the proxy scopes each to the owner it bound).
	s.HandleFunc("/internal/platform/opeds", h.HandlePlatformObjectGraph)
	s.HandleFunc("/internal/platform/notices", h.HandlePlatformObjectGraph)
	s.HandleFunc(opedVerdictsPathProxy, h.HandlePlatformObjectGraph)
	// One published version by id, for Texture's take, merge and fork
	// (guest_authority.go carves out this one GET path shape).
	s.HandleFunc("/internal/platform/publications/versions/", h.HandlePlatformObjectGraph)
	// Living stories (Cut 2 2b): a guest publishes its own story revisions
	// through the owner's publish path, and writes its stories' support
	// verdicts to Store B, both bound to the guest's owner and computer.
	s.HandleFunc(types.StoryPublishPath, h.HandleGuestTexturePublication)
	s.HandleFunc(types.StoryVerdictsPath, h.HandlePlatformObjectGraph)
	s.HandleFunc(types.EventProjectionPath, h.HandlePlatformObjectGraph)
	s.HandleFunc(types.FrontEditionPath, h.HandlePlatformObjectGraph)
	s.HandleFunc(types.StoryRelationsPath, h.HandlePlatformObjectGraph)
	s.HandleFunc(types.StoryEntitiesPath, h.HandlePlatformObjectGraph)
	s.HandleFunc(types.StoryEntityCandidatesPath, h.HandlePlatformObjectGraph)
	// World-machine opt-in anonymous aggregate statistics (K9 Station WM8):
	// fixed-schema 16 KiB route that validates strictly, checks opt-in on
	// personal computers, and strips caller identity before forwarding to corpusd.
	s.HandleFunc(types.WorldMachineAnonAggregatesPath, h.HandleGuestAnonAggregate)
	// The Exact Web builds beside the desktop, and the server-rendered story
	// pages (exact_web.go, public_texture_page.go). Both are public reads of
	// host files and published stories; neither reaches a computer.
	s.HandleFunc("/exact", h.HandleExactWeb)
	s.HandleFunc(exactWebPrefix, h.HandleExactWeb)
	s.HandleFunc("/exact3", h.HandleExact3Web)
	s.HandleFunc(exact3WebPrefix, h.HandleExact3Web)
	// Allowlisted Apache-2.0 mesm-tts voice assets from host disk beside
	// /exact/; public read-only files, never reaches a computer.
	s.HandleFunc(mesmTTSPrefix, h.HandleMesmTTS)
	s.HandleFunc(publicTexturePrefix, h.HandlePublicTexturePage)
	s.HandleFunc("/assets/", h.HandleComputerSurface)
	s.HandleFunc("/", h.HandleComputerSurface)
}

// HandleGuestTexturePublication serves POST types.StoryPublishPath: a
// computer publishing one revision of its own story (Cut 2 2b). The proxy
// binds the calling guest to its owner and computer and runs the owner's
// publish path for it, reading the document and revision from that
// computer; the guest names only the document and revision.
func (h *Handler) HandleGuestTexturePublication(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	ownership, err := h.boundProxyGuest(r)
	if err != nil || strings.TrimSpace(ownership.UserID) == "" {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "guest caller is not bound to a live computer"})
		h.lifecycle.record("platform_publish.guest", "forbidden", time.Since(started))
		return
	}
	// A computer on this host is read at its own URL, as ever. A computer on a
	// site has no URL home can dial: it is read through the signed forward
	// (publish_relayed.go). The pair was verified by boundProxyGuest; a request
	// that is not a relayed guest resolves to a local identity here.
	id, _ := guestident.Resolve(r)
	relayed := id.Relayed()
	if !relayed && strings.TrimSpace(ownership.ComputerURL) == "" {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "guest caller is not bound to a live computer"})
		h.lifecycle.record("platform_publish.guest", "forbidden", time.Since(started))
		return
	}
	var story types.StoryPublishRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&story); err != nil || strings.TrimSpace(story.DocID) == "" || strings.TrimSpace(story.RevisionID) == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "doc_id and revision_id are required"})
		return
	}
	req := publishTextureRequest{DocID: strings.TrimSpace(story.DocID), RevisionID: strings.TrimSpace(story.RevisionID),
		ComputerID: strings.TrimSpace(ownership.ComputerID)}
	// K9 Station WM8 explicit-publish-only content boundary (fail closed):
	// automatic guest publication is admitted ONLY for platform-tier computers
	// (embedded computertiers roster, never warmness classes). A personal
	// (non-platform) computer MUST carry a verified, single-use owner publish
	// act (owneract.ActTexturePublish) binding the exact (owner_id,
	// computer_id, doc_id, revision_id).
	publishMode := platform.PublishModeAuto
	if !isPlatformPublishComputer(ownership.ComputerID) {
		if err := h.verifyGuestPublishOwnerAct(r, ownership, req.DocID, req.RevisionID); err != nil {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: err.Error()})
			h.lifecycle.record("platform_publish.guest", "personal_publish_refused", time.Since(started))
			return
		}
		publishMode = platform.PublishModeOwner
	}
	if !relayed {
		h.publishTextureRevision(w, r, strings.TrimSpace(ownership.UserID), strings.TrimSpace(ownership.ComputerURL), req, publishMode, started)
		return
	}
	// The ids name one document and one revision in a path home builds; one
	// that names a separator or a dot segment names nothing a guest holds.
	if !validPublishID(req.DocID) || !validPublishID(req.RevisionID) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "doc_id and revision_id must each be one id"})
		return
	}
	route, ref := h.relayedComputerRoute(r.Context(), id, ownership)
	if ref != nil {
		writeRouteRefusal(w, ref)
		h.lifecycle.record("platform_publish.guest", "relayed_"+ref.Kind, time.Since(started))
		return
	}
	// Pin the reads to the placement just read: the placement moving under them
	// cuts them and nothing is published (the epoch is also in the signature, so
	// a site that holds another refuses).
	// One deadline for all the reads together.
	readCtx, cancelReads := context.WithTimeout(r.Context(), relayedReadDeadline)
	defer cancelReads()
	fetchR, release, ref := h.beginRoute(r.WithContext(readCtx), route)
	if ref != nil {
		writeRouteRefusal(w, ref)
		h.lifecycle.record("platform_publish.guest", "relayed_"+ref.Kind, time.Since(started))
		return
	}
	defer release()
	h.publishTextureRevisionVia(w, r, fetchR, strings.TrimSpace(ownership.UserID), route.URL, req, publishMode, started)
}

// HandleGuestAnonAggregate serves POST types.WorldMachineAnonAggregatesPath
// (K9 Station WM8 rev2): accepts one strictly validated, k-anonymous, zero-PII
// calibration aggregate report (<= 16 KiB, DisallowUnknownFields, date window
// [now-7d, now+1d], 0.01 grid, bounded counts). For non-platform (personal)
// computers it enforces a host-signed, single-use owneract.ActAnonAggregateSubmit
// receipt binding exact (owner_id, computer_id, day_bucket) — NEVER asking the
// guest VM to attest its own opt-in — and enforces at-most-1 submission per
// (computer_id, day_bucket) before stripping ALL caller identity and forwarding
// to corpusd:8086 as trustedInternalCaller.
func (h *Handler) HandleGuestAnonAggregate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	var ownership *vmctl.GuestOwnership
	if trustedInternalProxyTransport(r) {
		if r.Header.Get(hostauth.MarkerHeader) != "true" || !hostauth.AuthorizeAtMost(r, h.objectGraphInternalAuth()) {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "internal caller credential required"})
			return
		}
	} else {
		var err error
		ownership, err = h.boundProxyGuest(r)
		if err != nil || strings.TrimSpace(ownership.UserID) == "" {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "guest caller is not bound to a live computer"})
			return
		}
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxGuestAnonAggregateBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "failed to read aggregate report"})
		return
	}
	if len(body) > maxGuestAnonAggregateBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "aggregate report exceeds 16 KiB limit"})
		return
	}
	now := h.ownerActClock()
	report, err := validateGuestAnonAggregateBody(body, now)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	releaseSlot := func() {}
	if ownership != nil {
		// Personal (non-platform) computers MUST carry a host-signed,
		// single-use owneract.ActAnonAggregateSubmit receipt binding exact
		// (owner_id, computer_id, day_bucket). Fail closed; never trust guest
		// self-attestation.
		if !isPlatformPublishComputer(ownership.ComputerID) {
			if err := h.verifyGuestAnonAggregateOwnerAct(r, ownership, report.DayBucket); err != nil {
				writeJSON(w, http.StatusForbidden, errorResponse{Error: err.Error()})
				return
			}
		}
		// Enforce at-most-1 submission per (computer_id, day_bucket) at proxy
		// ingress before stripping identity so one computer cannot poison a
		// day's aggregates with repeated submissions.
		var slotErr error
		releaseSlot, slotErr = h.claimGuestAnonAggregateDaySlot(ownership.ComputerID, report.DayBucket, now)
		if slotErr != nil {
			writeJSON(w, http.StatusConflict, errorResponse{Error: slotErr.Error()})
			return
		}
	}
	// Strip caller identity at ingress: re-marshal ONLY the validated
	// fixed-schema report and forward as a host-internal call with NO
	// X-Choir-Bound-Owner, NO owner_id, and NO computer_id.
	cleanPayload, err := json.Marshal(report)
	if err != nil {
		releaseSlot()
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to encode aggregate report"})
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, types.WorldMachineAnonAggregatesPath)
	if err != nil {
		releaseSlot()
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build corpusd URL"})
		return
	}
	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, bytes.NewReader(cleanPayload))
	if err != nil {
		releaseSlot()
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build corpusd request"})
		return
	}
	hostauth.MarkInternal(httpReq)
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := h.corpusd.Do(httpReq)
	if err != nil {
		releaseSlot()
		log.Printf("proxy: corpusd anon-aggregates: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to reach corpusd"})
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		releaseSlot()
	}
	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/json"
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		log.Printf("proxy: corpusd anon-aggregates copy: %v", err)
	}
}
