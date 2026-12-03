package placement

import (
	"errors"
	"fmt"
)

// The epoch fence (docs/design/multi-host-2026-12-02.md, station P2).
//
// A computer's placement epoch only rises. A writer that holds an epoch below
// the placement's has been moved away from, and home refuses it: its tape
// head, its escrowed key requests and its gateway calls. The refusal is typed
// (ErrStalePlacementEpoch, RefusalCode on the wire) so a caller can tell a
// fenced writer from a lost race, an expired token or an outage; it is a
// correctness refusal, not a limit, and retrying it cannot succeed.

// LegacyEpoch is the epoch of a record written before epochs existed: every
// computer was on node-b at epoch 1 when the table landed.
const LegacyEpoch int64 = 1

// RefusalCode is the machine-readable code of a stale-epoch refusal in a
// response body.
const RefusalCode = "stale_placement_epoch"

// ErrStalePlacementEpoch matches every stale-epoch refusal (errors.Is).
var ErrStalePlacementEpoch = errors.New("stale placement epoch")

// StaleEpochError is a writer's refusal: it presented Presented, the
// placement is at Current (or the computer is removed).
type StaleEpochError struct {
	ComputerID string
	Presented  int64
	Current    int64
	Removed    bool
}

func (e *StaleEpochError) Error() string {
	if e.Removed {
		return fmt.Sprintf("stale placement epoch: computer %s is removed (epoch %d)", e.ComputerID, e.Current)
	}
	return fmt.Sprintf("stale placement epoch: computer %s presented epoch %d, placement is at %d", e.ComputerID, e.Presented, e.Current)
}

// Is makes errors.Is(err, ErrStalePlacementEpoch) true.
func (e *StaleEpochError) Is(target error) bool { return target == ErrStalePlacementEpoch }

// EffectiveEpoch is the epoch a writer's record means: anything below 1 is a
// record from before epochs existed, which is epoch 1.
func EffectiveEpoch(presented int64) int64 {
	if presented < LegacyEpoch {
		return LegacyEpoch
	}
	return presented
}

// CheckEpoch is the rule: nil when a writer holding presented may write for
// the computer p describes. A removed computer admits no writer. Only the
// epoch decides; the site and the state (placed, moving, recovering) do not,
// because until the placer swaps the epoch the source's writer is still the
// owner.
func CheckEpoch(p Placement, presented int64) error {
	effective := EffectiveEpoch(presented)
	if p.State == StateRemoved {
		return &StaleEpochError{ComputerID: p.ComputerID, Presented: effective, Current: p.Epoch, Removed: true}
	}
	if effective < p.Epoch {
		return &StaleEpochError{ComputerID: p.ComputerID, Presented: effective, Current: p.Epoch}
	}
	return nil
}

// Reasons, in a refusal body. The first is what a snapshot-resumed guest at an
// older epoch sees (design W1: a warm move must re-issue its credentials at
// the admitted epoch on resume).
const (
	ReasonCredentialBehind = "credential epoch behind placement; re-issue required"
	ReasonRemoved          = "computer removed"
)

// RefusalBody is what a refusal looks like on the wire. It carries a code and
// a reason and nothing a caller could use to read the placement: no epoch, no
// computer, no site.
type RefusalBody struct {
	Error  string `json:"error"`
	Code   string `json:"code"`
	Reason string `json:"reason,omitempty"`
}

// StaleEpochWire is RefusalWire for a stale-epoch refusal only.
func StaleEpochWire(err error) RefusalBody {
	var stale *StaleEpochError
	if !errors.As(err, &stale) {
		return RefusalBody{}
	}
	return RefusalWire(err)
}
