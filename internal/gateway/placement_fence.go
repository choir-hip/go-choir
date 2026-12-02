package gateway

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The epoch fence in the gateway (docs/design/multi-host-2026-12-02.md,
// station P2). A computer's model bearer records the placement epoch it was
// issued under (AutoputerIdentity.PlacementEpoch), and every route that
// authenticates a computer refuses a bearer whose epoch is below the
// computer's placement at home: the copy of a computer that was moved away
// cannot call a model, whatever its site has heard. The refusal is a 403 whose
// error is "stale placement epoch" and whose kind is placement.RefusalCode; a
// retry cannot clear it.
//
// The epoch of a bearer only rises with a new bearer: IssueCredential (a cold
// boot, a rotation) stamps the placement's epoch, and the host's ensure
// (which keeps the token across a refresh or a recovery) never raises it. So a
// realization at a new epoch must be issued a new bearer, and the old copy's
// bearer, still holding the old one, stays fenced.
//
// Where the placement comes from: the same `placements` table vmctl writes,
// read from the control database. A computer with no row (or an identity that
// names no product computer) is not fenced: nothing says it moved, and vmctl
// starts no computer that has no row. A removed computer admits no bearer.
// When the database cannot be read, the last placement read for that computer
// stands for placementStaleOK; past it, or with none, the call is refused as
// a retriable 503, because a bearer that cannot be checked is not known to be
// current.

// PlacementReader is what the fence reads placements through; *placement.Store
// is one.
type PlacementReader interface {
	Get(ctx context.Context, computerID string) (placement.Placement, error)
}

const (
	// placementReadTimeout bounds one read of the control database.
	placementReadTimeout = 2 * time.Second
	// placementStaleOK is how long the last placement read for a computer
	// stands while the database does not answer.
	placementStaleOK = 10 * time.Minute
)

// errPlacementUnavailable is a placement that could not be read and has no
// recent answer to stand on.
var errPlacementUnavailable = errors.New("placement could not be read; retry shortly")

type knownPlacement struct {
	p     placement.Placement
	found bool
	at    time.Time
}

// placementFenceState is the handler's fence; it is embedded so the Handler
// literals in the constructors stay unchanged.
type placementFenceState struct {
	fenceReader PlacementReader
	fenceMu     sync.Mutex
	fenceKnown  map[string]knownPlacement
	fenceNow    func() time.Time

	fenceRefused     atomic.Int64
	fenceUnavailable atomic.Int64
	fenceUnfenced    atomic.Int64
}

// SetPlacementFence installs the placement reader. A handler without one does
// not fence (development, or a host with no control database); /health says
// so.
func (h *Handler) SetPlacementFence(reader PlacementReader) {
	h.fenceMu.Lock()
	h.fenceReader = reader
	h.fenceKnown = make(map[string]knownPlacement)
	h.fenceMu.Unlock()
}

func (h *Handler) fenceClock() time.Time {
	if h.fenceNow != nil {
		return h.fenceNow()
	}
	return time.Now()
}

// placementOf reads the placement of a product computer. found is false when
// there is none to check against.
func (h *Handler) placementOf(ctx context.Context, productComputerID string) (placement.Placement, bool, error) {
	h.fenceMu.Lock()
	reader := h.fenceReader
	h.fenceMu.Unlock()
	if reader == nil || productComputerID == "" {
		return placement.Placement{}, false, nil
	}
	readCtx, cancel := context.WithTimeout(ctx, placementReadTimeout)
	defer cancel()
	p, err := reader.Get(readCtx, productComputerID)
	now := h.fenceClock()
	switch {
	case err == nil:
		h.rememberPlacement(productComputerID, knownPlacement{p: p, found: true, at: now})
		return p, true, nil
	case errors.Is(err, placement.ErrNotFound):
		h.rememberPlacement(productComputerID, knownPlacement{at: now})
		return placement.Placement{}, false, nil
	}
	h.fenceMu.Lock()
	last, ok := h.fenceKnown[productComputerID]
	h.fenceMu.Unlock()
	if ok && now.Sub(last.at) <= placementStaleOK {
		return last.p, last.found, nil
	}
	h.fenceUnavailable.Add(1)
	h.bindingLogf("placement-unreadable/"+productComputerID, "gateway: placement fence: the placement of %s could not be read and none is recent: %v", productComputerID, err)
	return placement.Placement{}, false, errPlacementUnavailable
}

func (h *Handler) rememberPlacement(id string, k knownPlacement) {
	const maxKnown = 8192
	h.fenceMu.Lock()
	if h.fenceKnown == nil {
		h.fenceKnown = make(map[string]knownPlacement)
	}
	if len(h.fenceKnown) >= maxKnown {
		h.fenceKnown = make(map[string]knownPlacement)
	}
	h.fenceKnown[id] = k
	h.fenceMu.Unlock()
}

// checkPlacementFence refuses a bearer issued under an epoch below the
// computer's placement. identityEpoch is the identity's recorded epoch; an
// identity from before epochs recorded none, which is epoch 1.
func (h *Handler) checkPlacementFence(ctx context.Context, productComputerID string, identityEpoch int64) error {
	h.fenceMu.Lock()
	reader := h.fenceReader
	h.fenceMu.Unlock()
	if reader == nil {
		return nil
	}
	if productComputerID == "" {
		// Issued before the product computer was recorded: there is no
		// placement to name. A cold boot re-issues it with the field.
		h.fenceUnfenced.Add(1)
		return nil
	}
	p, found, err := h.placementOf(ctx, productComputerID)
	if err != nil || !found {
		return err
	}
	if err := placement.CheckEpoch(p, identityEpoch); err != nil {
		h.fenceRefused.Add(1)
		h.bindingLogf("stale-epoch/"+productComputerID, "gateway: placement fence: refused a bearer of %s: %v", productComputerID, err)
		return err
	}
	return nil
}

// issueEpochFor is the epoch a bearer issued now for productComputerID is
// stamped with: the placement's. 0 stamps nothing (no fence, no row, no
// product computer). A removed computer is issued nothing.
func (h *Handler) issueEpochFor(ctx context.Context, productComputerID string) (int64, error) {
	p, found, err := h.placementOf(ctx, productComputerID)
	if err != nil || !found {
		return 0, err
	}
	if err := placement.CheckEpoch(p, p.Epoch); err != nil {
		return 0, err
	}
	return p.Epoch, nil
}

type placementFenceHealth struct {
	Active      bool  `json:"active"`
	Refused     int64 `json:"refused"`
	Unavailable int64 `json:"unavailable"`
	// Unfenced counts calls whose identity names no product computer.
	Unfenced int64 `json:"unfenced_identities"`
}

func (h *Handler) placementFenceHealth() *placementFenceHealth {
	h.fenceMu.Lock()
	active := h.fenceReader != nil
	h.fenceMu.Unlock()
	return &placementFenceHealth{Active: active, Refused: h.fenceRefused.Load(), Unavailable: h.fenceUnavailable.Load(), Unfenced: h.fenceUnfenced.Load()}
}

// fenceFailure maps a fence refusal to its answer; ok is false for any other
// error.
func fenceFailure(err error) (status int, retryAfter string, body ErrorResponse, ok bool) {
	var stale *placement.StaleEpochError
	switch {
	case errors.As(err, &stale):
		return http.StatusForbidden, "", ErrorResponse{Error: placement.ErrStalePlacementEpoch.Error(), Kind: placement.RefusalCode}, true
	case errors.Is(err, errPlacementUnavailable):
		return http.StatusServiceUnavailable, bindingRetryAfter, ErrorResponse{Error: errPlacementUnavailable.Error()}, true
	}
	return 0, "", ErrorResponse{}, false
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
