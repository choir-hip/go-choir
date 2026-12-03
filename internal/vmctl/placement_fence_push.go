package vmctl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The mover's side of the epoch fence (station P2; station M5 calls it).
//
// Two home services enforce a computer's epoch, and they hold it differently.
//   - corpusd keeps no copy: the tape head and the key release read the
//     placement row FOR SHARE in their own write transaction, so a mover that
//     bumps the row has nothing to push to it. The mover must update placements
//     FIRST in any transaction that also touches a head (the tape paths take the
//     placement, then the head), and retry a deadlock.
//   - the gateway holds each computer's epoch in memory (no database read per
//     model call), so the mover pushes the new epoch to it and does not
//     continue the move until the gateway acknowledges it.
//
// BumpEpochFenced is the one call a move makes to change an epoch: it refuses
// unless every home service reports the fence active, writes the placement by
// compare-and-swap, pushes, and waits for the acknowledgement. A move that gets
// ErrFenceNotAcknowledged back must stop and retry FenceAndAwaitAck (it is
// idempotent and monotonic); the placement is already bumped, which is the safe
// direction: the gateway's own reload and the next issue also learn it.

var (
	// ErrFenceNotReady: a home service does not report the fence active (a
	// binary from before the fence, a gateway that has not loaded, a database
	// that does not answer). No epoch is bumped. This is what keeps "no binding
	// row is epoch 1" true: a computer's epoch rises only while every home
	// service enforces it, so a rolling restart with old binaries can happen
	// only while no move is possible.
	ErrFenceNotReady = errors.New("placement fence is not active on every home service; no epoch is bumped")
	// ErrFenceNotAcknowledged: the gateway did not acknowledge the new epoch.
	ErrFenceNotAcknowledged = errors.New("the gateway did not acknowledge the new epoch; the move must not continue")
)

// FenceClient reaches the home services the fence lives in.
type FenceClient struct {
	GatewayURL string
	CorpusdURL string
	HTTP       *http.Client
}

func (c *FenceClient) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

type fenceHealth struct {
	PlacementFence struct {
		Active bool `json:"active"`
		Loaded bool `json:"loaded"`
		// UnboundIdentities counts live gateway identities that name no
		// computer: nothing can fence them, so no epoch may be bumped while
		// one is live (they expire; none can be created).
		UnboundIdentities int `json:"unbound_identities"`
	} `json:"placement_fence"`
}

// Ready reports whether every home service reports its fence active: the
// gateway has loaded the placements, corpusd reads them.
func (c *FenceClient) Ready(ctx context.Context) error {
	for name, base := range map[string]string{"gateway": c.GatewayURL, "corpusd": c.CorpusdURL} {
		base = strings.TrimRight(strings.TrimSpace(base), "/")
		if base == "" {
			return fmt.Errorf("%w: %s is not configured", ErrFenceNotReady, name)
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/health", nil)
		if err != nil {
			return fmt.Errorf("%w: %s: %v", ErrFenceNotReady, name, err)
		}
		response, err := c.client().Do(request)
		if err != nil {
			return fmt.Errorf("%w: %s: %v", ErrFenceNotReady, name, err)
		}
		var health fenceHealth
		err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&health)
		response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK || !health.PlacementFence.Active {
			return fmt.Errorf("%w: %s reports no active fence", ErrFenceNotReady, name)
		}
		if name == "gateway" && !health.PlacementFence.Loaded {
			return fmt.Errorf("%w: the gateway has not loaded the placements", ErrFenceNotReady)
		}
		if name == "gateway" && health.PlacementFence.UnboundIdentities != 0 {
			return fmt.Errorf("%w: the gateway holds %d live identities that name no computer", ErrFenceNotReady, health.PlacementFence.UnboundIdentities)
		}
	}
	return nil
}

// FenceAndAwaitAck pushes the placement's epoch (and state) to the gateway and
// returns nil only when the gateway acknowledges an epoch at least that high.
// It is idempotent and monotonic; call it again after an error.
func (c *FenceClient) FenceAndAwaitAck(ctx context.Context, p placement.Placement) error {
	base := strings.TrimRight(strings.TrimSpace(c.GatewayURL), "/")
	if base == "" {
		return fmt.Errorf("%w: no gateway configured", ErrFenceNotAcknowledged)
	}
	body, _ := json.Marshal(map[string]any{"computer_id": p.ComputerID, "epoch": p.Epoch, "state": p.State})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/provider/v1/placement/fence", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFenceNotAcknowledged, err)
	}
	request.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(request)
	response, err := c.client().Do(request)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFenceNotAcknowledged, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: the gateway answered %d", ErrFenceNotAcknowledged, response.StatusCode)
	}
	var ack struct {
		Epoch int64 `json:"epoch"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<16)).Decode(&ack); err != nil || ack.Epoch < p.Epoch {
		return fmt.Errorf("%w: the gateway holds epoch %d, wanted %d", ErrFenceNotAcknowledged, ack.Epoch, p.Epoch)
	}
	return nil
}

// BumpEpochFenced changes a computer's placement (which bumps its epoch) under
// the fence: readiness first, then the compare-and-swap on expectedEpoch, then
// the push and its acknowledgement. The returned placement is the new row; on
// ErrFenceNotAcknowledged it is returned with the error, the row is already
// bumped, and the caller retries FenceAndAwaitAck.
func BumpEpochFenced(ctx context.Context, store *placement.Store, c *FenceClient, computerID string, expectedEpoch int64, siteID, state, targetSiteID, reason string) (placement.Placement, error) {
	if err := c.Ready(ctx); err != nil {
		return placement.Placement{}, err
	}
	p, err := store.Move(ctx, computerID, expectedEpoch, siteID, state, targetSiteID, reason)
	if err != nil {
		return placement.Placement{}, err
	}
	if err := c.FenceAndAwaitAck(ctx, p); err != nil {
		return p, err
	}
	return p, nil
}

// RollbackEpochFenced abandons a move under the fence: readiness first, then
// the guarded compare-and-swap (placement.Store.Rollback: state moving, this
// epoch, this target), then the push and its acknowledgement. The row is
// returned even with ErrFenceNotAcknowledged (it is written).
func RollbackEpochFenced(ctx context.Context, store *placement.Store, c *FenceClient, computerID string, epoch int64, source, target, reason, stuck string) (placement.Placement, error) {
	if err := c.Ready(ctx); err != nil {
		return placement.Placement{}, err
	}
	p, err := store.Rollback(ctx, computerID, epoch, source, target, reason, stuck)
	if err != nil {
		return placement.Placement{}, err
	}
	if err := c.FenceAndAwaitAck(ctx, p); err != nil {
		return p, err
	}
	return p, nil
}

// BeginMoveFenced is the mover's write of `moving` under the fence: readiness
// first, then the guarded compare-and-swap (Store.BeginMove), then the push and
// its acknowledgement. The row is returned even with ErrFenceNotAcknowledged (it
// is written).
func BeginMoveFenced(ctx context.Context, store *placement.Store, c *FenceClient, computerID string, epoch int64, source, target, reason string) (placement.Placement, error) {
	if err := c.Ready(ctx); err != nil {
		return placement.Placement{}, err
	}
	p, err := store.BeginMove(ctx, computerID, epoch, source, target, reason)
	if err != nil {
		return placement.Placement{}, err
	}
	if err := c.FenceAndAwaitAck(ctx, p); err != nil {
		return p, err
	}
	return p, nil
}
