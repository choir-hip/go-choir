package platform

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/outlet"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// RegisterObjectGraphRoutes adds object graph API endpoints to the platform
// server. These endpoints allow VMs to project and query
// object graph data stored in corpusd (the platform Dolt SQL server).
func RegisterObjectGraphRoutes(s *server.Server, h *ObjectGraphHandler) {
	s.HandleFunc("/internal/platform/objects", h.HandleObjects)
	s.HandleFunc("/internal/platform/objects/", h.HandleObjectByID)
	s.HandleFunc("/internal/platform/edges", h.HandleEdges)
	s.HandleFunc("/internal/platform/captures", h.HandleCaptures)
	s.HandleFunc("/internal/platform/captures/bodies/", h.HandleCaptureBody)
	s.HandleFunc("/internal/platform/captures/search", h.HandleCaptureSearch)
	s.HandleFunc("/internal/platform/captures/by-url", h.HandleCaptureByURL)
	s.HandleFunc("/internal/platform/captures/neighbours", h.HandleCaptureNeighbours)
	s.HandleFunc("/internal/platform/captures/page", h.HandleCorpusCaptures)
	s.HandleFunc("/internal/platform/captures/near", h.HandleCorpusNear)
	s.HandleFunc("/internal/platform/captures/edges", h.HandleCorpusEdges)
	s.HandleFunc("/internal/platform/captures/texts", h.HandleCorpusTexts)
	s.HandleFunc(EntityVisualPath, h.HandleEntityVisual)
	s.HandleFunc(ImageSearchPath, h.HandleImageSearch)
	s.HandleFunc(ImageViewPath, h.HandleImageView)
	s.HandleFunc(ImageForecastPath, h.HandleImageForecast)
	s.HandleFunc(ImageForecastSettlePath, h.HandleImageForecastSettle)
	s.HandleFunc(ImagePriorsPath, h.HandleImagePriors)
	s.HandleFunc(PublicationImagePath, h.HandlePublicationImage)
	s.HandleFunc("/internal/platform/captures/", h.HandleCaptureRead)
	s.HandleFunc(types.GraphEventsPath, h.HandleGraphEvents)
	s.HandleFunc(types.GraphEventsReadPath, h.HandleGraphEventsRead)
	s.HandleFunc("/internal/platform/search-leads", h.HandleSearchLeads)
	s.HandleFunc("/internal/platform/search-leads/tried", h.HandleSearchLeadsTried)
	s.HandleFunc("/internal/platform/search-leads/by-capture", h.HandleSearchLeadsByCapture)
	s.HandleFunc("/internal/platform/search-leads/by-conversation", h.HandleSearchLeadsByConversation)
}

type ObjectGraphHandler struct {
	service     *objectgraph.Service
	store       objectgraph.Store
	guestLookup guestOwnershipLookup
	// captureBodies holds Autopaper capture bodies on host disk (W1b2).
	captureBodies *CaptureBodyStore
	// captureIndex is the platform store whose capture projection the
	// search and URL lookup routes read (nil: they refuse).
	captureIndex *Store
	// readyService answers the ready list of the neighbours route
	// (capture_ready.go); nil: a request for it gets the plain answer.
	readyService *Service
}

// ConfigureReadyList gives the handler the service whose entity lexicon the
// ready list's candidates read.
func (h *ObjectGraphHandler) ConfigureReadyList(svc *Service) {
	if h != nil {
		h.readyService = svc
	}
}

// paperKey is the publisher key of the paper's public base URL, the key a
// capture's address is judged own against (sourcegraph attribution).
func (h *ObjectGraphHandler) paperKey() string {
	base := DefaultPublicBaseURL
	if h != nil && h.readyService != nil {
		base = h.readyService.publicBase()
	}
	key, _ := outlet.PublisherKey(base)
	return key
}

// NewObjectGraphHandler builds a handler that exposes both Service-level
// methods (CreateObject/GET, used by VMs that want the
// platform to derive object identity) and Store-level PUT methods (used by
// runtimes that derive identity locally and only need durable persistence).
func NewObjectGraphHandler(svc *objectgraph.Service, store objectgraph.Store) *ObjectGraphHandler {
	return &ObjectGraphHandler{service: svc, store: store}
}

// ConfigureGuestBinding installs vmctl's ownership lookup for tap-sourced
// object graph calls. Guest requests fail closed until this is configured.
func (h *ObjectGraphHandler) ConfigureGuestBinding(lookup guestOwnershipLookup) error {
	if h == nil || lookup == nil {
		return fmt.Errorf("objectgraph handler: guest ownership lookup is required")
	}
	h.guestLookup = lookup
	return nil
}

// HandleObjects handles POST /internal/platform/objects (Service create),
// PUT /internal/platform/objects (Store put with a pre-built Object), and
// GET /internal/platform/objects (list with optional kind/owner/limit filters).
func (h *ObjectGraphHandler) HandleObjects(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		// A guest lists only its own owner's and computer's objects: the
		// filter must name exactly the computer vmctl binds the caller to
		// (docs/problems/auth-boundary-gaps-from-surface-audit-2026-10-14.md F5).
		query := r.URL.Query()
		if err := h.requireInternalOrBoundGuest(r, query.Get("owner"), query.Get("computer"), false); err != nil {
			writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
			return
		}
		h.listObjects(w, r)
	case http.MethodPost, http.MethodPut:
		if !h.requireHostGraphWrite(w, r) {
			return
		}
		if r.Method == http.MethodPost {
			h.createObject(w, r)
		} else {
			h.putObject(w, r)
		}
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
	}
}

// HandleObjectByID handles GET /internal/platform/objects/{id} (get one).
func (h *ObjectGraphHandler) HandleObjectByID(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: errInternalCallerRequired.Error()})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/internal/platform/objects/")
	id = strings.Trim(id, "/")
	if id == "" {
		http.NotFound(w, r)
		return
	}
	obj, err := h.service.GetObject(r.Context(), id)
	if err != nil {
		if err == objectgraph.ErrNotFound {
			http.NotFound(w, r)
			return
		}
		log.Printf("corpusd: get object %s: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to get object"})
		return
	}
	writeJSON(w, http.StatusOK, obj)
}

// HandleEdges handles POST /internal/platform/edges (Service create),
// PUT /internal/platform/edges (Store put with a pre-built Edge), and
// GET /internal/platform/edges (list with optional from/to/kind/limit filters).
func (h *ObjectGraphHandler) HandleEdges(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		// Edge filters name no owner, and no guest lists edges: host
		// callers only (auth-boundary-gaps F5).
		if !trustedInternalCaller(r) {
			writeJSON(w, http.StatusForbidden, apiError{Error: errInternalCallerRequired.Error()})
			return
		}
		h.listEdges(w, r)
	case http.MethodPost, http.MethodPut:
		if !h.requireHostGraphWrite(w, r) {
			return
		}
		if r.Method == http.MethodPost {
			h.createEdge(w, r)
		} else {
			h.putEdge(w, r)
		}
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
	}
}

// requireHostGraphWrite keeps the generic object and edge writes to host
// callers. A guest reaches corpusd directly at its platform URL, and the
// store stamps every write as corpusd's, so a guest write here could file a
// public route or a publication that skips the publish path
// (docs/problems/guest-can-write-public-routes-2026-10-30.md). Guests write
// through the typed routes: captures, verdicts, relations and entities.
func (h *ObjectGraphHandler) requireHostGraphWrite(w http.ResponseWriter, r *http.Request) bool {
	if trustedInternalCaller(r) {
		return true
	}
	writeJSON(w, http.StatusForbidden, apiError{Error: "guests do not write the shared graph through the generic object and edge routes"})
	return false
}

type createObjectRequest struct {
	Kind        string          `json:"kind"`
	OwnerID     string          `json:"owner_id"`
	ComputerID  string          `json:"computer_id,omitempty"`
	VersionID   string          `json:"version_id,omitempty"`
	IdentityKey string          `json:"identity_key,omitempty"`
	Body        []byte          `json:"body,omitempty"`
	Metadata    json.RawMessage `json:"metadata"`
	Now         string          `json:"now,omitempty"`
}

// genericCaptureWriteRefusal keeps captures off the generic object routes.
// Captures are shared content with bodies on host disk: a guest writes them
// only through /internal/platform/captures, and no caller puts a capture
// body in a row (problems/w1-panel-capture-boundary-and-lost-items-2026-10-11.md).
func genericCaptureWriteRefusal(r *http.Request, kind objectgraph.ObjectKind, body []byte) (int, string) {
	if kind != objectgraph.WebCaptureObjectKind {
		return 0, ""
	}
	if !trustedInternalCaller(r) {
		return http.StatusForbidden, "captures are written through /internal/platform/captures"
	}
	if len(body) > 0 {
		return http.StatusBadRequest, "a capture's body belongs in host content storage, not the object row"
	}
	return 0, ""
}

func (h *ObjectGraphHandler) createObject(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "objectgraph unavailable"})
		return
	}
	var req createObjectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	if status, msg := genericCaptureWriteRefusal(r, objectgraph.ObjectKind(req.Kind), req.Body); status != 0 {
		writeJSON(w, status, apiError{Error: msg})
		return
	}
	now := time.Now().UTC()
	if rawNow := strings.TrimSpace(req.Now); rawNow != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, rawNow); err == nil {
			now = parsed.UTC()
		}
	}
	obj, err := h.service.CreateObject(r.Context(), objectgraph.CreateObjectRequest{
		Kind:        objectgraph.ObjectKind(req.Kind),
		OwnerID:     req.OwnerID,
		ComputerID:  req.ComputerID,
		VersionID:   req.VersionID,
		IdentityKey: req.IdentityKey,
		Body:        req.Body,
		Metadata:    req.Metadata,
		Now:         now,
	})
	if err != nil {
		log.Printf("corpusd: create object: %v", err)
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, obj)
}

// putObject handles PUT /internal/platform/objects. It accepts a full
// objectgraph.Object (with a pre-built canonical_id and content_hash) and
// persists it directly via the Store, bypassing Service.CreateObject's ID
// derivation. This is the path used by runtimes that derive identity locally.
// The handler validates that the canonical_id is well-formed and consistent
// with the object_kind and owner_id before storing.
func (h *ObjectGraphHandler) putObject(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "objectgraph store unavailable"})
		return
	}
	var obj objectgraph.Object
	if err := json.NewDecoder(r.Body).Decode(&obj); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	if err := validateObject(obj); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	if status, msg := genericCaptureWriteRefusal(r, obj.ObjectKind, obj.Body); status != 0 {
		writeJSON(w, status, apiError{Error: msg})
		return
	}
	if err := h.store.PutObject(r.Context(), obj); err != nil {
		log.Printf("corpusd: put object %s: %v", obj.CanonicalID, err)
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, obj)
}

func (h *ObjectGraphHandler) listObjects(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "objectgraph unavailable"})
		return
	}
	q := r.URL.Query()
	filter := objectgraph.ListFilter{
		Kind:       objectgraph.ObjectKind(q.Get("kind")),
		OwnerID:    q.Get("owner"),
		ComputerID: q.Get("computer"),
		Limit:      parseLimit(q.Get("limit")),
	}
	if raw := q.Get("tombstone"); raw != "" {
		t := strings.ToLower(raw) == "true" || raw == "1"
		filter.Tombstone = &t
	}
	objs, err := h.service.ListObjects(r.Context(), filter)
	if err != nil {
		log.Printf("corpusd: list objects: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list objects"})
		return
	}
	writeJSON(w, http.StatusOK, objs)
}

type createEdgeRequest struct {
	FromID   string          `json:"from_id"`
	ToID     string          `json:"to_id"`
	Kind     string          `json:"kind"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
}

func (h *ObjectGraphHandler) createEdge(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "objectgraph unavailable"})
		return
	}
	var req createEdgeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	edge, err := h.service.PutEdge(r.Context(), req.FromID, req.ToID, objectgraph.EdgeKind(req.Kind), req.Metadata)
	if err != nil {
		log.Printf("corpusd: create edge: %v", err)
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, edge)
}

// putEdge handles PUT /internal/platform/edges. It accepts a full
// objectgraph.Edge (with a pre-built edge_id) and persists it directly via the
// Store, bypassing Service.PutEdge's validation/derivation. This is the path
// used by runtimes that derive edge identity locally. The handler validates
// that required fields are non-empty before storing.
func (h *ObjectGraphHandler) putEdge(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "objectgraph store unavailable"})
		return
	}
	var edge objectgraph.Edge
	if err := json.NewDecoder(r.Body).Decode(&edge); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	if err := validateEdge(edge); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	if err := h.store.PutEdge(r.Context(), edge); err != nil {
		log.Printf("corpusd: put edge %s: %v", edge.EdgeID, err)
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, edge)
}

func (h *ObjectGraphHandler) listEdges(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "objectgraph unavailable"})
		return
	}
	q := r.URL.Query()
	filter := objectgraph.EdgeFilter{
		FromID: q.Get("from"),
		ToID:   q.Get("to"),
		Kind:   objectgraph.EdgeKind(q.Get("kind")),
		Limit:  parseLimit(q.Get("limit")),
	}
	if raw := q.Get("tombstone"); raw != "" {
		t := strings.ToLower(raw) == "true" || raw == "1"
		filter.Tombstone = &t
	}
	edges, err := h.service.ListEdges(r.Context(), filter)
	if err != nil {
		log.Printf("corpusd: list edges: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list edges"})
		return
	}
	writeJSON(w, http.StatusOK, edges)
}

func (h *ObjectGraphHandler) requireInternalOrBoundGuest(r *http.Request, ownerID, computerID string, allowAnyGuest bool) error {
	if !allowAnyGuest {
		return requireInternalOrBoundGuestWrite(r.Context(), h.guestLookup, r, ownerID, computerID)
	}
	if trustedInternalCaller(r) {
		return nil
	}
	if _, err := bindTapCaller(r.Context(), h.guestLookup, r); err != nil {
		return errInternalCallerRequired
	}
	return nil
}

var errInternalCallerRequired = &internalCallerError{}

type internalCallerError struct{}

func (e *internalCallerError) Error() string { return "internal caller required" }

func parseLimit(s string) int {
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// validateObject checks that a pre-built Object has a well-formed canonical_id
// consistent with its object_kind and owner_id, and that the content_hash
// matches the body/metadata. This prevents a buggy or malicious internal
// caller from persisting inconsistent graph rows via the PUT endpoint.
func validateObject(obj objectgraph.Object) error {
	if strings.TrimSpace(obj.CanonicalID) == "" {
		return fmt.Errorf("canonical_id is required")
	}
	kind, ownerID, _, err := objectgraph.ParseCanonicalID(obj.CanonicalID)
	if err != nil {
		return fmt.Errorf("invalid canonical_id: %w", err)
	}
	if kind != obj.ObjectKind {
		return fmt.Errorf("canonical_id kind %q does not match object_kind %q", kind, obj.ObjectKind)
	}
	if ownerID != obj.OwnerID {
		return fmt.Errorf("canonical_id owner %q does not match owner_id %q", ownerID, obj.OwnerID)
	}
	if strings.TrimSpace(obj.ContentHash) == "" {
		return fmt.Errorf("content_hash is required")
	}
	expectedHash := objectgraph.ContentHash(obj.ObjectKind, obj.Body, obj.Metadata)
	if obj.ContentHash != expectedHash {
		return fmt.Errorf("content_hash %q does not match computed hash %q", obj.ContentHash, expectedHash)
	}
	return nil
}

// validateEdge checks that a pre-built Edge has all required non-empty fields.
func validateEdge(edge objectgraph.Edge) error {
	if strings.TrimSpace(edge.EdgeID) == "" {
		return fmt.Errorf("edge_id is required")
	}
	if strings.TrimSpace(edge.FromID) == "" {
		return fmt.Errorf("from_id is required")
	}
	if strings.TrimSpace(edge.ToID) == "" {
		return fmt.Errorf("to_id is required")
	}
	if strings.TrimSpace(string(edge.Kind)) == "" {
		return fmt.Errorf("kind is required")
	}
	return nil
}
