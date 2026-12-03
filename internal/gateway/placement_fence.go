package gateway

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The epoch fence in the gateway (docs/design/multi-host-2026-12-02.md,
// station P2, and its review round 1).
//
// A computer's model bearer records the placement epoch it was issued under
// (AutoputerIdentity.PlacementEpoch). Every route that authenticates a computer
// refuses a bearer whose epoch is below the computer's epoch, so the copy of a
// computer that was moved away cannot call a model.
//
// The gateway does NOT read the database per call. It holds each computer's
// current epoch in memory: loaded at start (and every placementReloadEvery, a
// safety net against a missed push), read for the one computer at an issue, and
// PUSHED by the mover (vmctl.FenceAndAwaitAck; POST /provider/v1/placement/fence)
// when it bumps an epoch, which does not continue the move until the gateway
// acknowledges. So after an acknowledged push the old copy is refused with no
// database read, and a database outage does not touch healthy computers' model
// calls. There is no positive cache of the database: the table only moves up.
//
// Until its first successful load the gateway answers a fenced call with the
// typed, retriable 503 (never serving stale, never unfenced). A database that
// cannot be read is never a 403: it is that 503 when the gateway has no answer
// (not loaded, or an issue that must read the row), and it is nothing at all
// when the gateway already holds the epoch.
//
// A bearer is issued only for the epoch and site the controller admitted
// (placement.CheckAdmission against the row), and only for a computer: an
// empty product computer id is refused on the issue and ensure routes, so no
// route hands out a bearer that no placement can fence. Identities that
// predate the field are kept until they expire and are counted on /health
// (unbound_identities); the mover refuses to bump an epoch while any is live.

// PlacementSource is what the fence reads placements through; *placement.Store
// is one.
type PlacementSource interface {
	List(ctx context.Context) ([]placement.Placement, error)
	Get(ctx context.Context, computerID string) (placement.Placement, error)
}

const placementReadTimeout = 2 * time.Second // one read of the control database

var (
	// placementReloadEvery is how often the table is reloaded from the
	// database once loaded. Not a cache: a load only raises epochs, and a
	// failed reload changes nothing (the gateway keeps serving from memory).
	placementReloadEvery = 30 * time.Second
	// placementRetryFirst and placementRetryMax bound the backoff between
	// loads until the first one succeeds.
	placementRetryFirst = time.Second
	placementRetryMax   = 10 * time.Second
)

// errPlacementUnavailable is a fence that cannot answer yet.
var errPlacementUnavailable = placement.Unavailable(errors.New("the gateway has no placement to check against yet"))

type fenceEntry struct {
	epoch int64
	state string
	// site and target are the placement's site and move target, for the relayed
	// site check (station R1). A push from the mover carries neither: an entry
	// with no site is refreshed from the database before a relayed call is
	// served.
	site, target string
}

// placementFenceState is the handler's fence; it is embedded so the Handler
// literals in the constructors stay unchanged.
type placementFenceState struct {
	fenceMu       sync.Mutex
	fenceEnabled  bool
	fenceSource   PlacementSource
	fenceTable    map[string]fenceEntry
	fenceLoaded   bool
	fenceLoadedAt time.Time
	fenceLastPush time.Time

	fenceRefused     atomic.Int64
	fenceUnavailable atomic.Int64
	fencePushes      atomic.Int64
}

// EnablePlacementFence turns the fence on: from here every computer route
// answers the typed 503 until the placements are loaded.
func (h *Handler) EnablePlacementFence() {
	h.fenceMu.Lock()
	h.fenceEnabled = true
	if h.fenceTable == nil {
		h.fenceTable = make(map[string]fenceEntry)
	}
	h.fenceMu.Unlock()
}

// SetPlacementSource gives the fence its database.
func (h *Handler) SetPlacementSource(src PlacementSource) {
	h.fenceMu.Lock()
	h.fenceSource = src
	h.fenceMu.Unlock()
}

// SetPlacementFence enables the fence over src and loads it once.
func (h *Handler) SetPlacementFence(src PlacementSource) error {
	h.EnablePlacementFence()
	h.SetPlacementSource(src)
	return h.LoadPlacements(context.Background())
}

func (h *Handler) fenceActive() bool {
	h.fenceMu.Lock()
	defer h.fenceMu.Unlock()
	return h.fenceEnabled
}

func (h *Handler) source() PlacementSource {
	h.fenceMu.Lock()
	defer h.fenceMu.Unlock()
	return h.fenceSource
}

// mergeEntry records an epoch, never lowering one the gateway holds.
func (h *Handler) mergeEntry(computerID string, e fenceEntry) fenceEntry {
	h.fenceMu.Lock()
	defer h.fenceMu.Unlock()
	if h.fenceTable == nil {
		h.fenceTable = make(map[string]fenceEntry)
	}
	cur, ok := h.fenceTable[computerID]
	if !ok || e.epoch > cur.epoch || (e.epoch == cur.epoch && e.state != "") {
		h.fenceTable[computerID] = e
		return e
	}
	return cur
}

// LoadPlacements reads every placement and merges it into the table. It marks
// the fence loaded on success; on failure the table is left as it was.
func (h *Handler) LoadPlacements(ctx context.Context) error {
	src := h.source()
	if src == nil {
		return errPlacementUnavailable
	}
	readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rows, err := src.List(readCtx)
	if err != nil {
		return placement.Unavailable(err)
	}
	for _, p := range rows {
		h.mergeEntry(p.ComputerID, fenceEntry{epoch: p.Epoch, state: p.State, site: p.SiteID, target: p.TargetSiteID})
	}
	h.fenceMu.Lock()
	h.fenceLoaded = true
	h.fenceLoadedAt = time.Now()
	h.fenceMu.Unlock()
	return nil
}

// RunPlacementFence loads the placements, retrying with backoff until the
// first success, then reloads them every placementReloadEvery until ctx ends.
func (h *Handler) RunPlacementFence(ctx context.Context) {
	delay := placementRetryFirst
	for {
		err := h.LoadPlacements(ctx)
		wait := placementReloadEvery
		if err != nil {
			if h.placementFenceHealth().Loaded {
				log.Printf("gateway: placement fence: reload failed (serving from memory): %v", err)
			} else {
				log.Printf("gateway: placement fence: load failed (computer calls answer 503 until it succeeds): %v", err)
				wait = delay
				if delay < placementRetryMax {
					delay *= 2
				}
			}
		} else {
			delay = placementRetryFirst
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// checkPlacementFence refuses a bearer issued under an epoch below the
// computer's. identityEpoch is the identity's recorded epoch; an identity from
// before epochs recorded none, which is epoch 1. It reads no database unless
// the gateway has never heard of the computer.
func (h *Handler) checkPlacementFence(ctx context.Context, productComputerID string, identityEpoch int64) error {
	if id, ok := guestident.FromContext(ctx); ok && id.Relayed() && (!h.fenceActive() || productComputerID == "") {
		// A relayed call is served only against a placement that says the
		// site holds the computer: with no fence, or an identity that names no
		// computer, there is nothing to say so (station R1).
		return &placement.SiteMismatchError{ComputerID: productComputerID}
	}
	if !h.fenceActive() {
		return nil
	}
	if productComputerID == "" {
		// An identity from before the field: kept until it expires, counted,
		// and never created again (issue and ensure refuse an empty id).
		return nil
	}
	h.fenceMu.Lock()
	loaded := h.fenceLoaded
	entry, known := h.fenceTable[productComputerID]
	h.fenceMu.Unlock()
	if !loaded {
		h.fenceUnavailable.Add(1)
		return errPlacementUnavailable
	}
	if !known {
		// Not in the table after a full load: a computer placed since. Ask
		// the database once; no row is a refusal, not "unfenced".
		p, err := h.readPlacement(ctx, productComputerID)
		if err != nil {
			return err
		}
		entry = fenceEntry{epoch: p.Epoch, state: p.State, site: p.SiteID, target: p.TargetSiteID}
	}
	if err := placement.CheckEpoch(placement.Placement{ComputerID: productComputerID, Epoch: entry.epoch, State: entry.state}, identityEpoch); err != nil {
		h.fenceRefused.Add(1)
		h.bindingLogf("stale-epoch/"+productComputerID, "gateway: placement fence: refused a bearer of %s: %v", productComputerID, err)
		return err
	}
	return h.checkRelayedSite(ctx, productComputerID, identityEpoch, entry)
}

// checkRelayedSite is the site half of the fence for a relayed call (station
// R1): the site home's ingress verified must be the site the computer's
// placement serves at its current epoch (placement.ServesRelayed). The
// in-memory entry answers a match; a mismatch or an entry that carries no
// site (one the mover pushed) is checked once against the database row before
// it is refused, so a site is not refused for the 30 s a reload lags. A call
// that is not relayed is not asked. The identity is the one the request's
// context carries (guestident.Middleware, installed by server.NewServer).
func (h *Handler) checkRelayedSite(ctx context.Context, computerID string, identityEpoch int64, entry fenceEntry) error {
	id, ok := guestident.FromContext(ctx)
	if !ok || !id.Relayed() {
		return nil
	}
	p := placement.Placement{ComputerID: computerID, Epoch: entry.epoch, State: entry.state, SiteID: entry.site, TargetSiteID: entry.target}
	if entry.site != "" && placement.ServesRelayed(p, id.Site) == nil {
		return nil
	}
	fresh, err := h.readPlacement(ctx, computerID)
	if err != nil {
		return err
	}
	if err := placement.CheckEpoch(fresh, identityEpoch); err != nil {
		h.fenceRefused.Add(1)
		return err
	}
	if err := placement.ServesRelayed(fresh, id.Site); err != nil {
		h.fenceRefused.Add(1)
		h.bindingLogf("relayed-site/"+computerID+"/"+id.Site, "gateway: placement fence: refused a relayed bearer of %s from site %s: %v", computerID, id.Site, err)
		return err
	}
	return nil
}

// readPlacement reads one computer's row from the database (a miss in the
// table, or an issue) and merges it. No row is a placement.MissingError; an
// unreadable database is the unavailable error.
func (h *Handler) readPlacement(ctx context.Context, computerID string) (placement.Placement, error) {
	src := h.source()
	if src == nil {
		h.fenceUnavailable.Add(1)
		return placement.Placement{}, errPlacementUnavailable
	}
	readCtx, cancel := context.WithTimeout(ctx, placementReadTimeout)
	defer cancel()
	p, err := src.Get(readCtx, computerID)
	switch {
	case errors.Is(err, placement.ErrNotFound):
		return placement.Placement{}, &placement.MissingError{ComputerID: computerID}
	case err != nil:
		h.fenceUnavailable.Add(1)
		h.bindingLogf("placement-unreadable/"+computerID, "gateway: placement fence: the placement of %s could not be read: %v", computerID, err)
		return placement.Placement{}, placement.Unavailable(err)
	}
	h.mergeEntry(computerID, fenceEntry{epoch: p.Epoch, state: p.State, site: p.SiteID, target: p.TargetSiteID})
	return p, nil
}

// issueEpochFor is the epoch a bearer is stamped with: the epoch the
// controller ADMITTED, after home has checked it against the placement (row
// present, epoch equal, site equal, a state that allows a start; no admission
// only at epoch 1, for a vmctl from before the fence). Nothing is read from the
// placement to decide what to stamp. With no fence (development) the admitted
// epoch is stamped unchecked, or none.
func (h *Handler) issueEpochFor(ctx context.Context, productComputerID string, adm placement.Admission) (int64, error) {
	if !h.fenceActive() {
		if adm.Present {
			return adm.Epoch, nil
		}
		return 0, nil
	}
	p, err := h.readPlacement(ctx, productComputerID)
	var missing *placement.MissingError
	found := !errors.As(err, &missing)
	if err != nil && found {
		return 0, err
	}
	p.ComputerID = productComputerID
	if err := placement.CheckAdmission(p, found, adm); err != nil {
		return 0, err
	}
	if adm.Present {
		return adm.Epoch, nil
	}
	// No admission: only a computer that has never moved, stamped epoch 1.
	// Checked here too, so a zero-value Admission{} is safe without relying on
	// CheckAdmission.
	if p.Epoch != placement.LegacyEpoch {
		return 0, &placement.StaleEpochError{ComputerID: productComputerID, Presented: placement.LegacyEpoch, Current: p.Epoch}
	}
	return placement.LegacyEpoch, nil
}

// HandlePlacementFence handles POST /provider/v1/placement/fence: the mover
// tells the gateway a computer's epoch (and state) was bumped, and waits for
// the answer, which holds the epoch the gateway now has. Host-internal callers
// only (the other credential routes' gate). It never lowers an epoch.
func (h *Handler) HandlePlacementFence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeGatewayJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "method not allowed"})
		return
	}
	if !isAuthorizedCredentialCaller(r) {
		writeGatewayJSON(w, http.StatusForbidden, ErrorResponse{Error: "access denied"})
		return
	}
	if !h.fenceActive() {
		writeGatewayJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "placement fence is not active"})
		return
	}
	var req struct {
		ComputerID string `json:"computer_id"`
		Epoch      int64  `json:"epoch"`
		State      string `json:"state"`
	}
	if err := h.decodeBody(w, r, bodyRouteOperator, "host", &req, false); err != nil {
		if status, ok := bodyRefusal(w, err); ok {
			writeGatewayJSON(w, status, ErrorResponse{Error: err.Error()})
			return
		}
		writeGatewayJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid request body"})
		return
	}
	id := strings.TrimSpace(req.ComputerID)
	if !validProductComputerID(id) || req.Epoch < placement.LegacyEpoch {
		writeGatewayJSON(w, http.StatusBadRequest, ErrorResponse{Error: "a computer id and an epoch of at least 1 are required"})
		return
	}
	held := h.mergeEntry(id, fenceEntry{epoch: req.Epoch, state: strings.TrimSpace(req.State)})
	h.fenceMu.Lock()
	h.fenceLastPush = time.Now()
	h.fenceMu.Unlock()
	h.fencePushes.Add(1)
	log.Printf("gateway: placement fence: %s is at epoch %d", id, held.epoch)
	writeGatewayJSON(w, http.StatusOK, map[string]any{"computer_id": id, "epoch": held.epoch})
}

type placementFenceHealth struct {
	Active      bool       `json:"active"`
	Loaded      bool       `json:"loaded"`
	LoadedAt    *time.Time `json:"loaded_at,omitempty"`
	EpochsKnown int        `json:"epochs_known"`
	LastPush    *time.Time `json:"last_push,omitempty"`
	Pushes      int64      `json:"pushes"`
	Refused     int64      `json:"refused"`
	Unavailable int64      `json:"unavailable"`
	// UnboundIdentities counts live identities that name no product computer:
	// they predate the field, no placement can fence them, and none can be
	// created now. The mover refuses to bump an epoch while any is live.
	UnboundIdentities int `json:"unbound_identities"`
}

func (h *Handler) placementFenceHealth() *placementFenceHealth {
	h.fenceMu.Lock()
	out := &placementFenceHealth{Active: h.fenceEnabled, Loaded: h.fenceLoaded, EpochsKnown: len(h.fenceTable)}
	if !h.fenceLoadedAt.IsZero() {
		t := h.fenceLoadedAt
		out.LoadedAt = &t
	}
	if !h.fenceLastPush.IsZero() {
		t := h.fenceLastPush
		out.LastPush = &t
	}
	h.fenceMu.Unlock()
	out.Pushes = h.fencePushes.Load()
	out.Refused = h.fenceRefused.Load()
	out.Unavailable = h.fenceUnavailable.Load()
	out.UnboundIdentities = h.registry.UnboundLive()
	return out
}

// fenceFailure maps a fence refusal to its answer; ok is false for any other
// error. The bodies are the typed ones of internal/placement: a code and a
// reason, no epoch, no computer.
func fenceFailure(err error) (status int, retryAfter string, body ErrorResponse, ok bool) {
	wire := placement.RefusalWire(err)
	if wire.Code == "" {
		return 0, "", ErrorResponse{}, false
	}
	status = placement.RefusalStatus(err)
	if status == http.StatusServiceUnavailable {
		retryAfter = bindingRetryAfter
	}
	return status, retryAfter, ErrorResponse{Error: wire.Error, Kind: wire.Code, Reason: wire.Reason}, true
}

// writeFenceRefusal answers a fence refusal and reports whether err was one.
func writeFenceRefusal(w http.ResponseWriter, err error) bool {
	status, retry, body, ok := fenceFailure(err)
	if !ok {
		return false
	}
	if retry != "" {
		w.Header().Set("Retry-After", retry)
	}
	writeGatewayJSON(w, status, body)
	return true
}
