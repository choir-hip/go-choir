package platform

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/yusefmosiah/go-choir/internal/buildinfo"
	"github.com/yusefmosiah/go-choir/internal/hostbuild"
	"github.com/yusefmosiah/go-choir/internal/pkgrelease"
)

type Handler struct {
	service              *Service
	eventCAS             *ComputerEventCAS
	eventArtifacts       *EventArtifactService
	eventAuth            EventCapabilityAuthorizer
	selfDevelopmentModes *SelfDevelopmentModeCAS
	consensus            *ConsensusActuator
	checkpointAuthority  *CheckpointAuthority
	keyEscrow            *keyEscrowRuntime
	// youtube is the Shows YouTube grant (youtube.go); nil or unconfigured
	// answers not_configured.
	youtube     *YouTubeService
	guestLookup guestOwnershipLookup
	hostBuild   *hostbuild.Service
	// siteBaseMismatch counts the site computers whose booted base home does
	// not hold (host_build_admission.go; /health host_build).
	siteBaseMismatch siteBaseMismatches
	// packageBaseDir is the object store directory behind packageBase, the
	// repository a package seat drafts in; publisherAddress is the lookup a
	// publish by decision asks (package_decision.go).
	packageBaseDir   string
	publisherAddress publisherAddressLookup
	// Library S2: the base-parent object store, its health detail, the
	// publish's owner-act policy, and the lock that serializes a track's
	// head and seq.
	packageBase       pkgrelease.BaseTrees
	packageBaseStatus *PackageBaseStatus
	packageOwnerActs  *OwnerActAuthority
	// publicListingReads counts the listing objects catalog reads fetched
	// through the record_kind key (review 291 F1; the test reads it).
	publicListingReads atomic.Int64
	// packageMu serializes package publishes: the track head read, the
	// seq and the listing write. It is the only thing that keeps a track
	// linear, and it holds only while one corpusd process writes Store B
	// (today's single-writer deployment). A second writer (an HA pair, a
	// second corpusd on the same store) needs a store constraint on
	// (owner, package, seq) or a store-level compare-and-set first (review
	// 274 F5).
	packageMu sync.Mutex
	// platformOperators are the named operators of the break-glass yank and
	// forced update (F1, CHOIR_PLATFORM_OPERATORS); the route is closed
	// when none are configured.
	platformOperators     map[string][32]byte
	platformOperatorsOpen bool
	// platformOperatorUsers are the accounts that hold the platform
	// operator role and act from their own session with an owner-act
	// receipt (CHOIR_PLATFORM_OPERATOR_USERS, supplied at deploy;
	// docs/design/platform-operator-account-2026-11-06.md). Empty: no
	// account holds it.
	platformOperatorUsers map[string]bool
	// distributionOwnerActs verifies the owneract.ActDistributionPublish
	// receipt on internal approval routes (K16 Track 4b).
	distributionOwnerActs *OwnerActAuthority
}
type healthResponse struct {
	Status  string         `json:"status"`
	Service string         `json:"service"`
	Store   string         `json:"store"`
	Build   buildinfo.Info `json:"build"`
	// Retrieval counts and times Store B retrieval calls since start
	// (docs/archive/problems/corpus-retrieval-windowed-unindexed-untimed-2026-10-14.md).
	Retrieval *RetrievalSnapshot `json:"retrieval,omitempty"`
	// Tape is the tape segment flag and the file/record counters of the pin
	// path and the reader (docs/reports/tape-volume-forward-fix-and-surgery-2026-10-19.md
	// section 4.5): files created per 1,000 pins without SSH.
	Tape *TapeDiagnostics `json:"tape,omitempty"`
	// CaptureBodies is the capture-body store's S3 cold read-through: whether
	// it is attached and its hit, cache-hit and fetch-error counters (K11 D3b).
	CaptureBodies *CaptureBodiesHealth `json:"capture_bodies,omitempty"`
	// PlacementFence is the epoch fence (placement_fence.go): active when the
	// placements table answers. corpusd keeps no copy of any epoch: the tape
	// head and the key release read the placement row FOR SHARE in their own
	// transaction, so a mover has nothing to push here.
	PlacementFence *PlacementFenceHealth `json:"placement_fence,omitempty"`
	// HostBuild is the host build service's health: present when it is
	// configured.
	HostBuild *HostBuildHealth `json:"host_build,omitempty"`
	// Packages is the Library's base-parent store and its shallow flag
	// (S2, docs/design/library-package-propagation-2026-10-26.md 3.2).
	Packages *PackageBaseStatus `json:"packages,omitempty"`
	// SnapshotsOverdue and SnapshotsUnrecoverable count live computers whose
	// newest snapshot root trails the tape head by more than the overdue
	// threshold and by more than the rebuild's refusal bound
	// (snapshot_currency.go). Left out when the query fails, so the alarm unit
	// fails instead of reading a quiet zero. Cached for 30 s.
	SnapshotsOverdue       *int `json:"snapshots_overdue,omitempty"`
	SnapshotsUnrecoverable *int `json:"snapshots_unrecoverable,omitempty"`
	// SnapshotsAhead counts computers with a snapshot root above their tape head.
	SnapshotsAhead *int `json:"snapshots_ahead,omitempty"`
}

type apiError struct {
	Error string `json:"error"`
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

type EventCapabilityAuthorizer interface {
	Authorize(r *http.Request, computerID, requiredScope string) error
	AuthorizeRenewal(r *http.Request, computerID string) error
}

func (h *Handler) ConfigureComputerEvents(cas *ComputerEventCAS, artifacts *EventArtifactService, auth EventCapabilityAuthorizer) error {
	if h == nil || cas == nil || artifacts == nil || auth == nil {
		return fmt.Errorf("corpusd handler: complete computer event dependencies are required")
	}
	h.eventCAS = cas
	h.eventArtifacts = artifacts
	h.eventAuth = auth
	checkpoints, err := NewCheckpointAuthority(cas, h.service)
	if err != nil {
		return err
	}
	h.checkpointAuthority = checkpoints
	return nil
}

func (h *Handler) ConfigureSelfDevelopmentModes(modes *SelfDevelopmentModeCAS) error {
	if h == nil || modes == nil {
		return fmt.Errorf("corpusd handler: self-development mode authority is required")
	}
	h.selfDevelopmentModes = modes
	return nil
}

// ConfigureGuestBinding installs vmctl's ownership lookup for guest-scoped
// corpusd routes. Without it, tap-sourced requests fail closed.
func (h *Handler) ConfigureGuestBinding(lookup guestOwnershipLookup) error {
	if h == nil || lookup == nil {
		return fmt.Errorf("corpusd handler: guest ownership lookup is required")
	}
	h.guestLookup = lookup
	return nil
}

func (h *Handler) HandleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	status := "ok"
	storeStatus := "ok"
	if h == nil || h.service == nil || h.service.Health(r.Context()) != nil {
		status = "degraded"
		storeStatus = "unreachable"
	}
	resp := healthResponse{
		Status:  status,
		Service: "corpusd",
		Store:   storeStatus,
		Build:   buildinfo.Snapshot("corpusd"),
	}
	if h != nil && h.service != nil && h.service.store != nil {
		snap := h.service.store.RetrievalSnapshot()
		resp.Retrieval = &snap
	}
	if h != nil && h.service != nil {
		tape := h.service.TapeDiagnostics()
		resp.Tape = &tape
		resp.CaptureBodies = h.service.CaptureBodyStore().Health()
	}
	if h != nil && h.service != nil && h.service.store != nil {
		fence := h.service.store.placementFenceHealth(r.Context())
		resp.PlacementFence = &fence
	}
	if h != nil && h.service != nil && h.service.store != nil {
		if report, err := h.service.SnapshotCurrency(r.Context()); err != nil {
			log.Printf("corpusd: health: %v", err)
		} else {
			resp.SnapshotsOverdue, resp.SnapshotsUnrecoverable, resp.SnapshotsAhead = &report.Overdue, &report.Unrecoverable, &report.Ahead
		}
	}
	if h != nil && h.hostBuild != nil {
		resp.HostBuild = &HostBuildHealth{SiteBaseUnheld: h.siteBaseMismatch.count()}
	}
	if h != nil && h.packageBaseStatus != nil {
		status := *h.packageBaseStatus
		resp.Packages = &status
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) HandleInternalPublishTexture(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	var req PublishTextureRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	resp, err := h.service.PublishTexture(r.Context(), req)
	if err != nil {
		log.Printf("corpusd: publish texture: %v", err)
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, ErrOpinionDailyLimit):
			status = http.StatusTooManyRequests
		case errors.Is(err, ErrOpinionModeConflict), errors.Is(err, ErrInvalidParent):
			status = http.StatusConflict
		}
		writeJSON(w, status, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, resp)
}

// HandleInternalOwnedPublication serves one owner's publication of one doc,
// ?owner_id=&doc_id=, whatever its mode and whether or not the front list
// shows it. The proxy names the owner from the caller's credential.
func (h *Handler) HandleInternalOwnedPublication(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	ownerID := strings.TrimSpace(r.URL.Query().Get("owner_id"))
	docID := strings.TrimSpace(r.URL.Query().Get("doc_id"))
	if ownerID == "" || docID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id and doc_id are required"})
		return
	}
	pub, err := h.service.OwnedPublication(r.Context(), ownerID, docID)
	if errors.Is(err, ErrPublicationNotFound) {
		writeJSON(w, http.StatusNotFound, apiError{Error: "publication not found"})
		return
	}
	if err != nil {
		log.Printf("corpusd: owned publication: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read publication"})
		return
	}
	writeJSON(w, http.StatusOK, pub)
}

func (h *Handler) HandleInternalResolvePublication(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	routePath := strings.TrimSpace(r.URL.Query().Get("route"))
	if routePath == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "route is required"})
		return
	}
	resolve := h.service.GetPublicationBundleByRoute
	if r.URL.Query().Get("view") == "nav" {
		// The reader's poll for a newer version needs the nav alone.
		resolve = h.service.GetPublicationNavByRoute
	}
	bundle, err := resolve(r.Context(), routePath)
	if err != nil {
		if err == sql.ErrNoRows {
			http.NotFound(w, r)
			return
		}
		log.Printf("corpusd: resolve publication %s: %v", routePath, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to resolve publication"})
		return
	}
	writeJSON(w, http.StatusOK, bundle)
}

// HandleInternalFrontStories serves the Autopaper front list: one row per
// story publication, newest first, paged by ?limit=&cursor=, optionally only
// one section's stories (?section=world|us_politics|business|tech_ai). A
// host-internal caller sending X-Choir-Front-Manifest-Only: 1 reads each
// story's current version manifest values without the scores-file overlay (the
// front-importance scorer's input); public reads keep the overlay contract. It
// reads Store B alone (Cut 2 unit 2b, Reader W3a).
func (h *Handler) HandleInternalFrontStories(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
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
	manifestOnly := strings.TrimSpace(r.Header.Get(frontManifestOnlyHeader)) == "1"
	page, err := h.service.listFrontStoriesInSection(r.Context(), limit, r.URL.Query().Get("cursor"), r.URL.Query().Get("section"), !manifestOnly)
	if err != nil {
		if errors.Is(err, ErrInvalidFrontSection) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid section"})
			return
		}
		if errors.Is(err, ErrInvalidFrontCursor) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid cursor"})
			return
		}
		log.Printf("corpusd: front stories: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list stories"})
		return
	}
	// The render record is observation of the served public page: hashed
	// inline, written by a bounded background writer. A failure is logged and
	// never fails or delays the page. A manifest-only scorer read is not a
	// served page and records nothing.
	if !manifestOnly {
		if _, err := h.service.RecordFrontRender(r.Context(), limit, r.URL.Query().Get("cursor"), r.URL.Query().Get("section"), page); err != nil {
			log.Printf("corpusd: front render record not written: %v", err)
		}
	}
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) HandleInternalExportPublication(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	routePath := strings.TrimSpace(r.URL.Query().Get("route"))
	if routePath == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "route is required"})
		return
	}
	format := strings.TrimSpace(r.URL.Query().Get("format"))
	out, err := h.service.ExportPublicationByRoute(r.Context(), routePath, format)
	if err != nil {
		if err == sql.ErrNoRows {
			http.NotFound(w, r)
			return
		}
		log.Printf("corpusd: export publication %s: %v", routePath, err)
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) HandleInternalRetrievalSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	resp, err := h.service.SearchPublished(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		log.Printf("corpusd: retrieval search: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to search published retrieval sources"})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandleInternalPublishedSearch serves GET /internal/platform/published/search
// ?q=&limit=: the published Autopaper stories and opinion pieces whose words
// match, for research. Research calls corpusd directly from its guest, so the
// route admits a host-internal caller or any guest vmctl binds to a live
// computer: the pieces are public, and the read names no owner
// (docs/problems/published-search-refuses-every-guest-2026-11-09.md). It reads
// Store B alone.
func (h *Handler) HandleInternalPublishedSearch(w http.ResponseWriter, r *http.Request) {
	if !h.admitPublishedRead(w, r) {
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
	resp, err := h.service.SearchPublishedPieces(r.Context(), r.URL.Query().Get("q"), limit)
	if err != nil {
		log.Printf("corpusd: published search: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to search published pieces"})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandleInternalPublishedAsk serves GET /internal/platform/published/ask
// ?q=&limit=: a listener's words asked of the paper, keyword and vector in one
// answer (published_ask.go), for the Autoradio desk's turn on the listener's
// computer. The admission is the published search's: the stories are public
// and the read names no owner. The words are bounded (300 bytes), the limit
// clamped (20) and the call has a deadline (1 s, and 250 ms more for the row reads).
func (h *Handler) HandleInternalPublishedAsk(w http.ResponseWriter, r *http.Request) {
	if !h.admitPublishedRead(w, r) {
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
	resp, err := h.service.AskPublished(r.Context(), r.URL.Query().Get("q"), limit)
	if errors.Is(err, ErrAskQuery) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	if err != nil {
		log.Printf("corpusd: published ask: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to search the paper"})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) HandleInternalPublicationProposal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	publicationID := publicationIDFromProposalPath(r.URL.Path)
	if publicationID == "" {
		http.NotFound(w, r)
		return
	}
	var req SubmitPublicationProposalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	req.PublicationID = publicationID
	resp, err := h.service.SubmitPublicationProposal(r.Context(), req)
	if err != nil {
		log.Printf("corpusd: submit publication proposal: %v", err)
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (h *Handler) HandleInternalProposalDeliveryState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	var req UpdateProposalDeliveryStateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	resp, err := h.service.UpdateProposalDeliveryState(r.Context(), req)
	if err != nil {
		log.Printf("corpusd: update proposal delivery: %v", err)
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) HandleInternalSyncTextureDocument(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	var req SyncTextureDocumentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	resp, err := h.service.SyncTextureDocument(r.Context(), req)
	if err != nil {
		log.Printf("corpusd: sync texture document: %v", err)
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) HandleInternalGetTextureDocument(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	docID := strings.TrimPrefix(r.URL.Path, "/internal/platform/texture/documents/")
	docID = strings.TrimSuffix(docID, "/revisions")
	docID = strings.Trim(docID, "/")
	docID = strings.TrimSpace(docID)
	if docID == "" {
		http.NotFound(w, r)
		return
	}
	doc, err := h.service.GetPlatformTextureDocument(r.Context(), docID)
	if err != nil {
		if err == sql.ErrNoRows {
			http.NotFound(w, r)
			return
		}
		log.Printf("corpusd: get texture document %s: %v", docID, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to get texture document"})
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *Handler) HandleInternalListTextureRevisions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if !strings.HasSuffix(r.URL.Path, "/revisions") {
		h.HandleInternalGetTextureDocument(w, r)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/internal/platform/texture/documents/")
	docID := strings.TrimSuffix(path, "/revisions")
	docID = strings.Trim(docID, "/")
	docID = strings.TrimSpace(docID)
	if docID == "" {
		http.NotFound(w, r)
		return
	}
	revisions, err := h.service.ListPlatformTextureRevisions(r.Context(), docID)
	if err != nil {
		log.Printf("corpusd: list texture revisions %s: %v", docID, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list texture revisions"})
		return
	}
	writeJSON(w, http.StatusOK, PlatformTextureRevisionListResponse{Revisions: revisions})
}

func (h *Handler) HandleInternalGetTextureRevision(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	revisionID := strings.TrimPrefix(r.URL.Path, "/internal/platform/texture/revisions/")
	revisionID = strings.Trim(revisionID, "/")
	revisionID = strings.TrimSpace(revisionID)
	if revisionID == "" {
		http.NotFound(w, r)
		return
	}
	rev, err := h.service.GetPlatformTextureRevision(r.Context(), revisionID)
	if err != nil {
		if err == sql.ErrNoRows {
			http.NotFound(w, r)
			return
		}
		log.Printf("corpusd: get texture revision %s: %v", revisionID, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to get texture revision"})
		return
	}
	writeJSON(w, http.StatusOK, rev)
}

// HandleArtifactGC runs one platform-artifacts reachability sweep on demand.
// POST {"mode":"dry-run"|"active", "grace", "max_deletes", "max_bytes"} —
// internal only. The request is clamped to the configured policy
// (SetArtifactGCPolicy): active only when the policy is active (409
// otherwise), grace never below the policy window, caps never above the
// policy caps, and the policy's namespace allowlist. Dry-run returns the
// full eligible report without deleting.
func (h *Handler) HandleArtifactGC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	var req ArtifactGCConfig
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	cfg, err := h.service.clampArtifactGCRequest(req)
	if err != nil {
		writeJSON(w, http.StatusConflict, apiError{Error: err.Error()})
		return
	}
	report, err := h.service.RunArtifactGC(r.Context(), cfg)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// HandleTapeSweep starts (POST) or reads (GET ?job=<id>, latest when empty)
// a tape sweep job: dry-run by default; apply names a dry-run's run_id and
// manifest_sha256 and needs PLATFORM_TAPE_SWEEP_MODE=active
// (docs/problems/tape-sweeps-destroyed-and-orphans-2026-10-20.md). The run
// is asynchronous: a classification outlasts the HTTP write timeout.
func (h *Handler) HandleTapeSweep(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		job, ok := h.service.TapeSweepJobStatus(strings.TrimSpace(r.URL.Query().Get("job")))
		if !ok {
			writeJSON(w, http.StatusNotFound, apiError{Error: "tape sweep job not found"})
			return
		}
		writeJSON(w, http.StatusOK, job)
	case http.MethodPost:
		var req TapeSweepRequest
		if r.Body != nil {
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid tape sweep request: " + err.Error()})
				return
			}
		}
		job, err := h.service.StartTapeSweep(req)
		switch {
		case errors.Is(err, errTapeSweepBusy), errors.Is(err, errTapeSweepActiveNotConfigured):
			writeJSON(w, http.StatusConflict, apiError{Error: err.Error()})
		case err != nil:
			writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		default:
			writeJSON(w, http.StatusAccepted, job)
		}
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("corpusd: json encode: %v", err)
	}
}

func publicationIDFromProposalPath(path string) string {
	const prefix = "/internal/platform/publications/"
	const suffix = "/proposals"
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return ""
	}
	return strings.Trim(strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix), "/")
}
