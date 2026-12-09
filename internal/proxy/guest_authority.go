package proxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// maxGuestCaptureRequestBytes matches corpusd's capture request bound.
const maxGuestCaptureRequestBytes = 64 << 20

func trustedInternalProxyTransport(r *http.Request) bool {
	return trustedInternalProxyTransportFor(r, testing.Testing())
}

// trustedInternalProxyTransportFor: loopback or a unix socket; TEST-NET-1
// (httptest's RemoteAddr) only inside a Go test binary, never in
// production (SEC-11; hostauth.TestNetworkAllowed).
func trustedInternalProxyTransportFor(r *http.Request, inTestBinary bool) bool {
	if r == nil {
		return false
	}
	if placement.Relayed(r) {
		return false // a relayed call is never a host-internal transport
	}
	remoteAddr := strings.TrimSpace(r.RemoteAddr)
	if remoteAddr == "" || remoteAddr == "@" || strings.HasPrefix(remoteAddr, "/") {
		return true
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	if host == "127.0.0.1" || host == "::1" {
		return true
	}
	ip := net.ParseIP(host).To4()
	return inTestBinary && ip != nil && ip[0] == 192 && ip[1] == 0 && ip[2] == 2
}

// objectGraphInternalAuth is the route's hostauth cap; unset is enforce.
func (h *Handler) objectGraphInternalAuth() hostauth.Mode {
	if h == nil || h.cfg == nil || h.cfg.ObjectGraphInternalAuth == "" {
		return hostauth.ModeEnforce
	}
	return h.cfg.ObjectGraphInternalAuth
}

func (h *Handler) boundProxyGuest(r *http.Request) (*vmctl.GuestOwnership, error) {
	if h == nil || h.vmctlClient == nil {
		return nil, fmt.Errorf("guest caller binding unavailable")
	}
	// The guest is the pair (site, address): a local guest's tap address, or the
	// relayed pair home's ingress verified (internal/guestident); vmctl binds a
	// relayed one only to a computer placed on that site.
	id, err := guestident.Resolve(r)
	if err != nil || net.ParseIP(id.Address) == nil {
		return nil, fmt.Errorf("guest caller is not bound to a live computer")
	}
	ownership, err := h.vmctlClient.LookupGuestContext(r.Context(), id)
	if err != nil || ownership == nil || !ownership.Found || strings.TrimSpace(ownership.ComputerID) == "" {
		return nil, fmt.Errorf("guest caller is not bound to a live computer")
	}
	return ownership, nil
}

func (h *Handler) requirePlatformObjectGraphCaller(r *http.Request) error {
	_, err := h.authorizePlatformObjectGraphCaller(r)
	return err
}

// authorizePlatformObjectGraphCaller is the one check of a request to the
// object-graph routes. It returns the guest vmctl bound (nil for a
// host-internal caller), so the relay names that same owner to corpusd with no
// second lookup.
func (h *Handler) authorizePlatformObjectGraphCaller(r *http.Request) (*vmctl.GuestOwnership, error) {
	if trustedInternalProxyTransport(r) {
		// Loopback is a location, not a credential: a host caller also
		// presents the host credential (SEC-11;
		// docs/problems/loopback-is-a-credential-2026-10-14.md). The route's
		// own mode lets it observe while the proxy enforces elsewhere.
		if r.Header.Get(hostauth.MarkerHeader) != "true" {
			return nil, fmt.Errorf("internal caller required")
		}
		if !hostauth.AuthorizeAtMost(r, h.objectGraphInternalAuth()) {
			return nil, fmt.Errorf("internal caller credential required")
		}
		return nil, nil
	}
	ownership, err := h.boundProxyGuest(r)
	if err != nil {
		return nil, err
	}
	if err := h.checkGuestObjectGraphRequest(r, ownership); err != nil {
		return nil, err
	}
	return ownership, nil
}

// checkGuestObjectGraphRequest is the rule for what a bound guest may send.
func (h *Handler) checkGuestObjectGraphRequest(r *http.Request, ownership *vmctl.GuestOwnership) error {
	if r.Method == http.MethodGet {
		// Captures and their bodies are shared Autopaper content: any bound
		// guest reads them by id or by hash (W1b2). A read that names an
		// owner or a computer names only the guest's own, as for the object
		// list below: corpusd sees this request as the proxy's and takes the
		// names at face value. Every value of every such key is checked, and
		// the body-style spellings too, so an alias cannot slip through. A
		// by-url read that names neither passes here and corpusd answers 400
		// (it requires both).
		if strings.HasPrefix(r.URL.Path, "/internal/platform/captures/") {
			query := r.URL.Query()
			for key, own := range map[string]string{
				"owner": ownership.UserID, "owner_id": ownership.UserID,
				"computer": ownership.ComputerID, "computer_id": ownership.ComputerID,
			} {
				for _, value := range query[key] {
					if strings.TrimSpace(value) != strings.TrimSpace(own) {
						return fmt.Errorf("guest capture read must name its own owner and computer")
					}
				}
			}
			return nil
		}
		// Published Autopaper stories and opinion pieces are public: any
		// bound guest searches them (research's SearchWireCorpus). This one
		// path (and the ask below) is the whole carve-out; corpusd serves only pieces a reader
		// can already open.
		// The ask beside it (one GET path, the same stories): the Autoradio
		// desk's turn asks the paper for a listener's words.
		if r.URL.Path == "/internal/platform/published/search" || r.URL.Path == "/internal/platform/published/ask" {
			return nil
		}
		// A computer's own feeds (op-eds on its stories, notices for its
		// owner): the proxy overwrites the owner with the one it bound.
		if isGuestFeedPath(r.URL.Path) && r.URL.Path != opedVerdictsPathProxy {
			return nil
		}
		// One published version by its id: a take, merge or fork reads the
		// version it names (Texture's revise call). Public, immutable, and
		// the id names one object, so the carve-out is a single segment.
		if rest, ok := strings.CutPrefix(r.URL.Path, "/internal/platform/publications/versions/"); ok && rest != "" && !strings.Contains(rest, "/") {
			return nil
		}
		// An object list is scoped to the guest's own owner and computer;
		// corpusd sees this request as the proxy's, so the proxy enforces it
		// (auth-boundary-gaps F5). No guest lists edges.
		if r.URL.Path == "/internal/platform/objects" {
			query := r.URL.Query()
			if strings.TrimSpace(query.Get("owner")) != strings.TrimSpace(ownership.UserID) ||
				strings.TrimSpace(query.Get("computer")) != strings.TrimSpace(ownership.ComputerID) {
				return fmt.Errorf("guest object list must name its own owner and computer")
			}
			return nil
		}
		return fmt.Errorf("guest object graph reads must use a collection route")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxGuestCaptureRequestBytes+1))
	if err != nil {
		return fmt.Errorf("read object graph request: %w", err)
	}
	if len(body) > maxGuestCaptureRequestBytes {
		return fmt.Errorf("object graph request too large")
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if r.URL.Path == opedVerdictsPathProxy {
		// The paper's computer posting its gate verdict; the proxy sets the
		// owner from the binding before relaying it.
		return nil
	}
	if r.URL.Path == "/internal/platform/captures" || r.URL.Path == types.StoryVerdictsPath || r.URL.Path == types.StoryRelationsPath || r.URL.Path == types.StoryEntitiesPath || r.URL.Path == types.StoryEntityCandidatesPath {
		// corpusd sees the proxy as an internal caller, so the guest's
		// ownership of the captures it writes is checked here, as for
		// object writes.
		var captures struct {
			OwnerID    string `json:"owner_id"`
			ComputerID string `json:"computer_id"`
		}
		if err := json.Unmarshal(body, &captures); err != nil ||
			strings.TrimSpace(captures.OwnerID) != strings.TrimSpace(ownership.UserID) ||
			strings.TrimSpace(captures.ComputerID) != strings.TrimSpace(ownership.ComputerID) {
			return fmt.Errorf("guest caller is not bound to capture owner and computer")
		}
		return nil
	}
	// No guest writes the shared graph through the generic object or edge
	// routes: captures, verdicts, relations and entities have the typed
	// routes above, a publication goes through the publish path, and a
	// release through the owner's act. corpusd sees a relayed write as the
	// proxy's and stamps itself as the writer, so a generic guest write could
	// file a public route or a publication that skips the publish path
	// (docs/problems/guest-can-write-public-routes-2026-10-30.md).
	return fmt.Errorf("guests do not write the shared graph through the generic object and edge routes")
}
