package apihandler

import (
	"context"
	"encoding/json"
	"log"
	"net/http"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/kernel"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Handler provides HTTP handlers backed by the application store.
type OwnerEventReader interface {
	ListOwnerEventsNewest(ctx context.Context, ownerID string, limit int) ([]types.EventRecord, error)
}

type Handler struct {
	store       *store.Store
	kernel      *kernel.Kernel
	slots       func(ctx context.Context, ownerID string) []agentcore.InstalledSlot
	ownerEvents OwnerEventReader
}

// NewHandler creates a Handler backed by the given store.
// SetOwnerEventReader installs the runtime's archive-backed owner event
// reader for history reads (the production guest sets it at route
// registration). Without one the handler reads the hot store unchanged.
func (h *Handler) SetOwnerEventReader(reader OwnerEventReader) {
	if h == nil {
		return
	}
	h.ownerEvents = reader
}

func NewHandler(store *store.Store) *Handler {
	k := kernel.New(kernel.Options{})
	// A fresh journal folds to nothing: no unit exists until a package registers one.
	if err := k.Boot(); err != nil {
		log.Printf("api handler: kernel boot: %v", err)
	}
	return &Handler{store: store, kernel: k}
}

// apiError is the JSON error envelope for API responses.
type apiError struct {
	Error string `json:"error"`
}

// authenticateUser extracts the authenticated user identity from the trusted
// X-Authenticated-User header injected by the proxy.
// authenticateUser is the guest's one owner-identity rule: the proxy's
// X-Authenticated-User, believed only from the host side of the guest
// boundary, never from an in-guest caller
// (docs/problems/auth-boundary-gaps-from-surface-audit-2026-10-14.md F2).
var authenticateUser = server.AuthenticatedOwner

func writeAPIJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("api handler: json encode error: %v", err)
	}
}
