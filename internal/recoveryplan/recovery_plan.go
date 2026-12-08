package recoveryplan

import (
	"errors"
	"fmt"
)

// ErrBaseRefused is the typed error when recovery refuses a plan.
var ErrBaseRefused = errors.New("projection base refused")

// MaxRecoveryTailEvents is the largest (start, H] a recovery path may apply.
// A retained computer whose remaining work exceeds this bound refuses rather
// than lifetime-replaying the prefix. The guest's snapshot producer fires at
// three quarters of it, so the tail since the newest snapshot stays inside.
//
// The bound is replay time: about 40 minutes at the 298 events a second
// measured on d@e (2026-10-30 18:34, with the payload prefetch), inside the
// 90-minute boot deadline with the snapshot install beside it. It was 10,000
// events, set when replay ran through Dolt; the paper writes about 660,000 a
// day, so a daily snapshot covered its lost disk for the first 20 minutes
// only. Restate it when the paper's own rate is measured.
const MaxRecoveryTailEvents uint64 = 720000

// SnapshotDueTailEvents is the tail at which a computer's guest takes a
// snapshot: three quarters of the bound (a tail reaches the bound only if the
// snapshot due here fails for a third as long again). The guest's producer and
// the host's currency alarm read the same constant.
const SnapshotDueTailEvents = MaxRecoveryTailEvents / 4 * 3

// SnapshotOverdueTailEvents is the tail past which the host calls a snapshot
// overdue: seven eighths of the bound, 630,000. Past due, a producer that is
// merely between attempts (its backoff ceiling adds about 65,000 events) is
// still under it; a producer that is failing crosses it and then the bound.
const SnapshotOverdueTailEvents = MaxRecoveryTailEvents / 8 * 7

// RecoveryAction is the boot/refresh/rematerialize decision for one retained
// store, advertised watermark, and frozen target head.
type RecoveryAction int

const (
	// RecoveryRefuse is a typed failure: missing required base, stale
	// watermark, or an illegal retained store. Callers must not genesis.
	RecoveryRefuse RecoveryAction = iota
	// RecoveryGenesis is the only genesis path: empty store and no platform chain.
	RecoveryGenesis
	// RecoveryResume continues from a retained head that already descends from W
	// with a tail inside MaxRecoveryTailEvents.
	RecoveryResume
	// RecoveryInstall unpacks W into an empty storeDir, then the caller replays (W,H].
	RecoveryInstall
	// RecoveryRebase stage-installs W beside a non-empty store, swaps, then
	// the caller replays (W,H]. It never overwrites the live SQLite file in place.
	RecoveryRebase
)

func (a RecoveryAction) String() string {
	switch a {
	case RecoveryRefuse:
		return "refuse"
	case RecoveryGenesis:
		return "genesis"
	case RecoveryResume:
		return "resume"
	case RecoveryInstall:
		return "install"
	case RecoveryRebase:
		return "rebase"
	default:
		return "unknown"
	}
}

// RecoveryPlan is the pure local/W/H decision. Installation and replay happen
// after the plan is accepted; this type does not touch disk.
type RecoveryPlan struct {
	Action            RecoveryAction
	LocalSequence     uint64
	WatermarkSequence uint64
	TargetSequence    uint64
	StartSequence     uint64
	TailEvents        uint64
	Reason            string
}

func tailLen(start, target uint64) uint64 {
	if target <= start {
		return 0
	}
	return target - start
}

// PlanRecovery decides how a computer may reach H without lifetime-replaying.
//
//	empty + no chain → genesis
//	non-empty + no chain → refuse
//	chain + missing/stale W → refuse
//	empty + fresh W → install
//	local < W + fresh W → rebase
//	local ≥ W + tail inside bound → resume
func PlanRecovery(emptyStore bool, localSeq uint64, chainExists bool, watermarkSeq, targetSeq uint64) (RecoveryPlan, error) {
	plan := RecoveryPlan{
		LocalSequence:     localSeq,
		WatermarkSequence: watermarkSeq,
		TargetSequence:    targetSeq,
	}
	if !chainExists {
		// "Empty" for genesis is no projected events. store.Open always
		// creates marker files, so directory emptiness is not the signal.
		if emptyStore || localSeq == 0 {
			plan.Action = RecoveryGenesis
			plan.Reason = "no canonical chain; explicit new-computer bootstrap"
			return plan, nil
		}
		plan.Reason = "non-empty store has no canonical chain"
		return plan, fmt.Errorf("%w: %s", ErrBaseRefused, plan.Reason)
	}
	if targetSeq == 0 {
		plan.Reason = "recovery target sequence must be positive"
		return plan, fmt.Errorf("%w: %s", ErrBaseRefused, plan.Reason)
	}

	// An advertised base is only required when the plan must materialize one:
	// an empty/zero-head store (Install) or a retained store behind the
	// watermark (Rebase). A retained store whose own head descends from the
	// canonical chain resumes from localSeq and never reads the base, so a
	// missing watermark must not strand it — that was the guest-restart fatal.
	needsBase := emptyStore || localSeq == 0 || localSeq < watermarkSeq
	if watermarkSeq == 0 && needsBase {
		plan.Reason = "required base is missing for an existing chain"
		return plan, fmt.Errorf("%w: %s", ErrBaseRefused, plan.Reason)
	}
	if watermarkSeq > targetSeq {
		plan.Reason = fmt.Sprintf("watermark %d is after target %d", watermarkSeq, targetSeq)
		return plan, fmt.Errorf("%w: %s", ErrBaseRefused, plan.Reason)
	}

	start := watermarkSeq
	if !emptyStore && localSeq >= watermarkSeq {
		start = localSeq
	}
	plan.StartSequence = start
	plan.TailEvents = tailLen(start, targetSeq)
	if plan.TailEvents > MaxRecoveryTailEvents {
		plan.Reason = fmt.Sprintf("recovery tail %d events exceeds %d; publish a fresher base (local=%d W=%d H=%d)", plan.TailEvents, MaxRecoveryTailEvents, localSeq, watermarkSeq, targetSeq)
		return plan, fmt.Errorf("%w: %s", ErrBaseRefused, plan.Reason)
	}
	if emptyStore {
		plan.Action = RecoveryInstall
		plan.Reason = "empty store installs verified base"
		return plan, nil
	}
	if localSeq < watermarkSeq {
		plan.Action = RecoveryRebase
		plan.Reason = "retained store is behind advertised watermark"
		return plan, nil
	}
	plan.Action = RecoveryResume
	plan.Reason = "retained store already descends from watermark"
	return plan, nil
}
