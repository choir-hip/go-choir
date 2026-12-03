package vmctl

import (
	"errors"
	"fmt"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The registry-facing half of home's host (rule 1): what the one host-side
// implementation (host_ops.go) needs of home that a site gets from its manager
// directly. homeHost is a SiteHost over the OwnershipRegistry and its manager.

type homeHost struct{ r *OwnershipRegistry }

var _ SiteHost = (*homeHost)(nil)

func (h *homeHost) manager() VMManager {
	h.r.mu.RLock()
	defer h.r.mu.RUnlock()
	return h.r.vmManager
}

func (h *homeHost) ownership(vmID string) *VMOwnership { return h.r.GetOwnershipByVMID(vmID) }

// GetVM is the manager's VM, or, when the registry reads the computer as
// running and the manager has lost it, a stand-in that says so: "not in the
// manager's table" is never "stopped".
func (h *homeHost) GetVM(vmID string) *VMInstanceInfo {
	if m := h.manager(); m != nil {
		if v := m.GetVM(vmID); v != nil {
			return v
		}
	}
	if own := h.ownership(vmID); own != nil && (own.State == VMStateActive || own.State == VMStateBooting || own.State == VMStateDegraded) {
		return &VMInstanceInfo{State: "running", HostURL: own.ComputerURL, Healthy: own.IsReady(), Epoch: own.Epoch}
	}
	return nil
}

func (h *homeHost) processes() (vmProcessController, error) {
	if m := h.manager(); m != nil {
		if pc, ok := m.(vmProcessController); ok {
			return pc, nil
		}
	}
	return nil, errors.New("the manager has no process table")
}

func (h *homeHost) LiveVMs() (map[string][]int, error) {
	pc, err := h.processes()
	if err != nil {
		return nil, err
	}
	live := pc.LiveFirecrackerVMs()
	if live == nil {
		return nil, errors.New("the host's process table cannot be read")
	}
	return live, nil
}

// StopVM stops by the registry's own stop of a (user, desktop). That is one
// computer: the registry keys an ownership by (user, desktop) and an ownership
// holds exactly one VM (ownershipKey and the ownerships map, ownership.go); the
// check below refuses to stop through a desktop whose ownership is another VM.
func (h *homeHost) StopVM(vmID string) error {
	own := h.ownership(vmID)
	if own == nil {
		return fmt.Errorf("home holds no ownership of VM %s", vmID)
	}
	if cur := h.r.GetOwnershipForDesktop(own.UserID, own.DesktopID); cur == nil || cur.VMID != vmID {
		return fmt.Errorf("the desktop of VM %s holds another VM: not stopped", vmID)
	}
	return h.r.StopVMForDesktop(own.UserID, own.DesktopID)
}

func (h *homeHost) ReapVM(vmID string) error {
	pc, err := h.processes()
	if err != nil {
		return err
	}
	return pc.ReapUnmanagedVM(vmID)
}

func (h *homeHost) CheckHealth(vmID string) (bool, error) {
	if m := h.manager(); m != nil && m.GetVM(vmID) != nil {
		return m.CheckHealth(vmID)
	}
	// Not the manager's: the registry's reading counts only if the process table
	// agrees (a live process nobody adopted is not "unhealthy", it is unknown).
	if up, unknown := vmUpState(func(string) bool { return false }, h.LiveVMs, vmID); unknown || up {
		own := h.ownership(vmID)
		if own != nil && up && (own.State == VMStateActive || own.State == VMStateBooting || own.State == VMStateDegraded) {
			return own.State == VMStateActive && own.IsReady(), nil
		}
		return false, fmt.Errorf("the VM %s runs or cannot be seen, and the manager does not track it: health is unknown", vmID)
	}
	if own := h.ownership(vmID); own != nil {
		return false, nil
	}
	return false, fmt.Errorf("home holds no ownership of VM %s", vmID)
}

// Home boots through the registry (its credentials, its admission), never
// through these.
func (h *homeHost) ReserveBootEpoch(string, int64) (int64, error) {
	return 0, errors.New("home reserves boot epochs through its registry")
}
func (h *homeHost) BootVM(VMManagerConfig) (*VMInstanceInfo, error) {
	return nil, errors.New("home boots through its registry")
}
func (h *homeHost) ReattachVM(string, string, int64) (*VMInstanceInfo, error) {
	return nil, errors.New("home re-adopts through its registry")
}

// NewHomeHostController builds home's HostController over the registry and
// installs it as the gate every ordinary start of a computer of this host enters
// (SetHostGuard). A state file that cannot be read is an error: it would lose
// every stop floor, so no controller and no guard.
func NewHomeHostController(r *OwnershipRegistry, stateFile string, marker func() guestPlannedRestartMarker) (*HostController, error) {
	host := &homeHost{r: r}
	if marker == nil {
		marker = func() guestPlannedRestartMarker { return httpGuestMarker{} }
	}
	hc, err := newHostController(HostConfig{
		Label:     placement.HomeSiteID,
		StateDir:  r.DataImageStateDir(),
		StateFile: func() string { return stateFile },
		Host:      func() SiteHost { return host },
		Marker:    marker,
	})
	if err != nil {
		return nil, fmt.Errorf("home's host state: %w", err)
	}
	r.SetHostGuard(hc.BeginOrdinaryStart)
	return hc, nil
}
