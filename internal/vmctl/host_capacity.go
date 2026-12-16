package vmctl

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
)

// Host capacity guards. Node B ran out of memory on 2026-10-10 because
// Firecracker processes that a vmctl restart failed to reattach kept running
// outside the registry, invisible to pressure reclaim, the idle sweeper and
// stop; new computers kept booting onto the starved host; and every VM
// inherited vmctl's OOM protection
// (docs/archive/problems/node-b-oom-from-retained-qa-computers-2026-10-10.md).

const (
	// RecoveryRefusalHostMemoryPressure refuses a start that would add a VM
	// to a host already below its memory floor. It is transient: never
	// recorded as a durable recovery condition.
	RecoveryRefusalHostMemoryPressure RecoveryRefusalKind = "host_memory_pressure"
	// RecoveryRefusalHostDiskPressure refuses a start while the state
	// disk is under its floor (VMCTL_PRESSURE_MIN_STATE_DIR_AVAILABLE_*):
	// the guests' sparse data images grow into it. Transient, and not a
	// memory refusal, so make-room does not hibernate computers that free
	// no disk (guest isolation I4).
	RecoveryRefusalHostDiskPressure RecoveryRefusalKind = "host_disk_pressure"
	// RecoveryRefusalGuestReattachPending: a live guest vmctl is not tracking
	// did not answer reattach; resolve waits instead of rebooting it.
	RecoveryRefusalGuestReattachPending RecoveryRefusalKind = "guest_reattach_pending"
	hostMemoryRetryAfterSeconds                             = 60

	// The kernel kills the highest oom_score first. vmctl runs at -900
	// (nix/node-b.nix); protected computers rank below ordinary ones, so a
	// QA computer is the first VM to go and the owner computer the last.
	oomScoreAdjProtected = -400
	oomScoreAdjOrdinary  = 500
)

// vmProcessController is implemented by the Firecracker manager. It lets
// the registry see every VM process on the host, not only the ones it
// tracks, and power off the ones nothing owns.
type vmProcessController interface {
	// LiveFirecrackerVMs maps VM id to the Firecracker pids running it.
	LiveFirecrackerVMs() map[string][]int
	// ReapUnmanagedVM powers off a VM the manager does not track, keeping
	// its state directory, and fails if the process survives.
	ReapUnmanagedVM(vmID string) error
	// SetVMOOMScoreAdj sets the kernel OOM priority of the VM's processes.
	SetVMOOMScoreAdj(vmID string, adj int) error
}

// VMProcessReconcileResult summarizes one reconcile pass.
type VMProcessReconcileResult struct {
	At                 string `json:"at,omitempty"`
	Live               int    `json:"live"`
	Managed            int    `json:"managed"`
	Reattached         int    `json:"reattached"`
	Reaped             int    `json:"reaped"`
	Pending            int    `json:"pending"`
	ProtectedUnmanaged int    `json:"protected_unmanaged"`
	Wedged             int    `json:"wedged"`
	// Unmanaged names each live guest waiting to reattach, with how long it
	// has waited: a strand is visible from health, not only from SSH.
	Unmanaged map[string]string `json:"unmanaged,omitempty"`
}

func (r *OwnershipRegistry) now() time.Time {
	if r.clock != nil {
		return r.clock()
	}
	return time.Now()
}

func protectedWarmnessClass(class WarmnessClass) bool {
	switch class {
	case WarmnessClassPremiumAlwaysOn, WarmnessClassCriticalProtected, WarmnessClassPublicPlatform:
		return true
	}
	return false
}

// SetServiceVMSkip installs the provider returning the set of VM ids owned by
// home's service controller (station S5b, F2/F3). ReconcileVMProcesses skips
// exact members of this set so live service VMs are never reaped by reapOrphan
// or re-scored to computer OOM priorities, while genuine orphaned user VMs (and
// any unowned process) are still reaped.
func (r *OwnershipRegistry) SetServiceVMSkip(fn func() map[string]bool) {
	r.mu.Lock()
	r.serviceVMSkip = fn
	r.mu.Unlock()
}

func (r *OwnershipRegistry) serviceVMSkipSet() map[string]bool {
	r.mu.RLock()
	fn := r.serviceVMSkip
	r.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

// ReconcileVMProcesses makes the registry account for every Firecracker
// process on the host. A process the manager tracks gets its class's OOM
// priority. A process behind a stopped ownership is reattached when its
// guest answers; otherwise, unless the computer is protected or held, it is
// powered off after the grace period. A process with no ownership at all is
// powered off on its second sighting. A process a start interrupted by a
// vmctl restart left behind is only ever closed (boot_claim.go).
func (r *OwnershipRegistry) ReconcileVMProcesses(ctx context.Context, guard ComputerVersionRouteGuard) VMProcessReconcileResult {
	var res VMProcessReconcileResult
	r.mu.RLock()
	mgr := r.vmManager
	r.mu.RUnlock()
	pc, ok := mgr.(vmProcessController)
	if !ok || pc == nil {
		return res
	}
	// Retry the close of every start a vmctl restart interrupted whose
	// process survived the kill (boot_claim.go).
	r.closeInterruptedStarts()
	live := pc.LiveFirecrackerVMs()
	skipServices := r.serviceVMSkipSet()
	vmIDs := make([]string, 0, len(live))
	for vmID := range live {
		vmIDs = append(vmIDs, vmID)
	}
	sort.Strings(vmIDs)
	now := r.now()
	seen := make(map[string]bool, len(vmIDs))

	for _, vmID := range vmIDs {
		if skipServices[vmID] {
			continue
		}
		res.Live++
		r.mu.RLock()
		own := cloneOwnership(r.vmByID[vmID])
		class := WarmnessClassPrimary
		if own != nil {
			class = warmnessClassForOwnership(own, r.warmnessPolicy)
		}
		r.mu.RUnlock()

		if info := mgr.GetVM(vmID); info != nil {
			res.Managed++
			// A tracked running guest that refuses connections for the
			// wedge window is stopped; a booting one is never probed.
			if own != nil && (own.State == VMStateActive || own.State == VMStateDegraded) && !own.IsHeld() &&
				strings.EqualFold(strings.TrimSpace(info.State), "running") &&
				r.guestWedged(vmID, firstNonEmpty(info.HostURL, own.ComputerURL), now) {
				r.stopWedgedManaged(own, &res)
				continue
			}
			adj := oomScoreAdjOrdinary
			if protectedWarmnessClass(class) {
				adj = oomScoreAdjProtected
			}
			if err := pc.SetVMOOMScoreAdj(vmID, adj); err != nil {
				log.Printf("vmctl: set oom_score_adj=%d for VM %s: %v", adj, vmID, err)
			}
			continue
		}
		if own != nil && (own.State == VMStateActive || own.State == VMStateDegraded || own.State == VMStateBooting) {
			// The registry believes it is running; a start or recovery owns
			// this transition. Never race it.
			res.Pending++
			continue
		}

		seen[vmID] = true
		r.mu.Lock()
		first, known := r.unmanagedSince[vmID]
		if !known {
			r.unmanagedSince[vmID] = now
			first = now
		}
		r.mu.Unlock()

		if r.startInterrupted(vmID) {
			// What an interrupted start left behind is neither the computer
			// to adopt nor evidence of its wedge; the close above retries.
			res.Pending++
			log.Printf("vmctl: VM %s runs outside the registry for %s after its start was interrupted by a vmctl restart; the close is retried", vmID, now.Sub(first).Round(time.Second))
			continue
		}
		if own == nil {
			if !known {
				res.Pending++
				continue
			}
			r.reapOrphan(pc, vmID, &res)
			continue
		}
		if own.State == VMStateStopped && own.StoppedBy == stoppedByVMCTLRestart && strings.TrimSpace(own.ComputerURL) != "" &&
			authorizeLifecycleRoute(ctx, guard, own.UserID, normalizeDesktopID(own.DesktopID)) && r.reattachOwnership(*own, mgr) {
			res.Reattached++
			delete(seen, vmID)
			continue
		}
		if !own.IsHeld() && r.guestWedged(vmID, own.ComputerURL, now) {
			// Protection covers a guest that may be working, not one that
			// refuses every connection: the bound on protection is evidence.
			r.stopWedgedUnmanaged(pc, own, &res)
			continue
		}
		// A live guest behind an ownership is a running computer, not a leak:
		// it stays until it reattaches, its owner stops it, or it is wedged
		// (docs/vmctl-360-review-2026-10-10.md, Phase 0 step 3). A grace
		// period is not evidence; admission's memory floor keeps the host
		// from booting past what these hold.
		if own.IsHeld() || protectedWarmnessClass(class) {
			res.ProtectedUnmanaged++
			log.Printf("vmctl: protected VM %s (%s) runs outside the registry; reattach pending", vmID, class)
			continue
		}
		res.Pending++
		log.Printf("vmctl: VM %s (user %s) runs outside the registry for %s; reattach pending", vmID, own.UserID, now.Sub(first).Round(time.Second))
	}

	r.forgetWedgeProbes(live)
	r.mu.Lock()
	for vmID := range r.unmanagedSince {
		if !seen[vmID] {
			delete(r.unmanagedSince, vmID)
		}
	}
	r.mu.Unlock()
	res.At = now.UTC().Format(time.RFC3339)
	r.mu.Lock()
	for vmID, since := range r.unmanagedSince {
		if res.Unmanaged == nil {
			res.Unmanaged = map[string]string{}
		}
		res.Unmanaged[vmID] = now.Sub(since).Round(time.Second).String()
	}
	r.lastProcessReconcile = res
	r.mu.Unlock()
	if res.Reattached > 0 {
		go r.ReconcileReadyGatewayCredentials()
	}
	if res.Reaped > 0 || res.Reattached > 0 || res.ProtectedUnmanaged > 0 || res.Wedged > 0 {
		log.Printf("vmctl: process reconcile live=%d managed=%d reattached=%d reaped=%d pending=%d protected_unmanaged=%d wedged=%d",
			res.Live, res.Managed, res.Reattached, res.Reaped, res.Pending, res.ProtectedUnmanaged, res.Wedged)
	}
	return res
}

// reapOrphan powers off a Firecracker process with no ownership at all, on
// its second sighting: no computer claims it, so nothing running is lost.
func (r *OwnershipRegistry) reapOrphan(pc vmProcessController, vmID string, res *VMProcessReconcileResult) {
	if err := pc.ReapUnmanagedVM(vmID); err != nil {
		log.Printf("vmctl: reap orphaned VM %s failed: %v", vmID, err)
		return
	}
	res.Reaped++
	r.mu.Lock()
	delete(r.unmanagedSince, vmID)
	r.mu.Unlock()
	log.Printf("vmctl: powered off orphaned VM process %s with no ownership; state kept", vmID)
}

// reapUnmanagedLocked powers off a live process behind an ownership the
// manager does not track, so stop and logout only report success once the
// VM is actually gone. Caller holds r.mu.
func (r *OwnershipRegistry) reapUnmanagedLocked(own *VMOwnership) error {
	if own == nil || r.vmManager == nil || r.vmManager.GetVM(own.VMID) != nil {
		return nil
	}
	pc, ok := r.vmManager.(vmProcessController)
	if !ok || pc == nil {
		return nil
	}
	if len(pc.LiveFirecrackerVMs()[own.VMID]) == 0 {
		return nil
	}
	if err := pc.ReapUnmanagedVM(own.VMID); err != nil {
		return fmt.Errorf("stop VM %s: unmanaged process still running: %w", own.VMID, err)
	}
	delete(r.unmanagedSince, own.VMID)
	log.Printf("vmctl: powered off unmanaged VM %s on stop", own.VMID)
	return nil
}

// admitHostMemory (start admission by measured use) lives in
// host_admission.go.

const guestReattachRetryAfterSeconds = 15

// liveUnmanagedProcess reports whether a Firecracker process for vmID is
// running although the VM manager does not track it.
func (r *OwnershipRegistry) liveUnmanagedProcess(vmID string, mgr VMManager) bool {
	pc, ok := mgr.(vmProcessController)
	if !ok {
		return false
	}
	_, live := pc.LiveFirecrackerVMs()[vmID]
	return live
}

// LastProcessReconcile reports the most recent reconcile pass for health.
func (r *OwnershipRegistry) LastProcessReconcile() VMProcessReconcileResult {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := r.lastProcessReconcile
	if out.Unmanaged != nil {
		copied := make(map[string]string, len(out.Unmanaged))
		for k, v := range out.Unmanaged {
			copied[k] = v
		}
		out.Unmanaged = copied
	}
	return out
}
