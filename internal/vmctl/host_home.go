package vmctl

import (
	"errors"
	"fmt"
	"sync"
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
	if HasServiceVMPrefix(vmID) {
		m := h.manager()
		if m == nil {
			return errors.New("home has no VM manager")
		}
		return m.StopVM(vmID)
	}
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

// Home boots computers through the registry (its credentials, its admission);
// service VMs (station S5b) boot and reattach directly through the manager's
// service launch path with zero computer credentials or ownership rows.
func (h *homeHost) serviceHost() (ServiceHost, bool) {
	if m := h.manager(); m != nil {
		if svch, ok := m.(ServiceHost); ok {
			return svch, true
		}
	}
	return nil, false
}

func (h *homeHost) ReserveBootEpoch(string, int64) (int64, error) {
	return 0, errors.New("home reserves boot epochs through its registry")
}
func (h *homeHost) BootVM(cfg VMManagerConfig) (*VMInstanceInfo, error) {
	if cfg.Service != nil {
		m := h.manager()
		if m == nil {
			return nil, errors.New("home has no VM manager")
		}
		return m.BootVM(cfg)
	}
	return nil, errors.New("home boots through its registry")
}
func (h *homeHost) ReattachVM(vmID, hostURL string, bootEpoch int64) (*VMInstanceInfo, error) {
	if HasServiceVMPrefix(vmID) {
		m := h.manager()
		if m == nil {
			return nil, errors.New("home has no VM manager")
		}
		return m.ReattachVM(vmID, hostURL, bootEpoch)
	}
	return nil, errors.New("home re-adopts through its registry")
}

var moverStartMu sync.Mutex

// boot is home's boot closure for HostController.Start: the registry resumes the
// computer under the mover's permission for exactly this epoch, which the gate
// (checkMoverStart) holds to the image the move brought.
func (h *homeHost) boot(spec StartSpec) func() (*VMInstanceInfo, error) {
	return func() (*VMInstanceInfo, error) {
		own := h.ownership(spec.Computer.VMID)
		if own == nil {
			return nil, fmt.Errorf("home holds no ownership of computer %s", spec.Computer.ComputerID)
		}
		// The mover names the boot epoch (one above the higher of the two hosts').
		// Home's registry counts only its own boots, so without it the next
		// number could be one the site already used for this VM.
		if spec.BootEpoch < 1 || spec.BootEpoch >= moveBootFloorBound {
			return nil, fmt.Errorf("the move names boot epoch %d for %s: not a boot epoch", spec.BootEpoch, spec.Computer.VMID)
		}
		release := h.r.AllowMoveStart(spec.Computer.ComputerID, spec.PlacementEpoch, spec.ImageSHA256, spec.BootEpoch)
		defer release()
		started, err := h.r.ResumeVMForDesktop(own.UserID, own.DesktopID)
		if err != nil {
			return nil, err
		}
		return &VMInstanceInfo{HostURL: started.ComputerURL, Epoch: started.Epoch}, nil
	}
}

// verifyMoveStart is the image rule of a start of this host as the TARGET of a
// move, asked by the gate of whoever starts the computer while the row says
// moving: present, not superseded, verified for exactly this epoch.
func (h *homeHost) verifyMoveStart(hc *HostController, computerID string, epoch int64, sha string) error {
	own := h.r.GetOwnershipByComputerID(computerID)
	if own == nil {
		return fmt.Errorf("home holds no ownership of computer %s", computerID)
	}
	img, err := hc.images.Info(own.VMID)
	switch {
	case err != nil:
		return err
	case !img.Present:
		return fmt.Errorf("home holds no data image for the computer")
	case img.Superseded:
		return fmt.Errorf("the data image here is superseded")
	case sha == "" || img.SHA256 != sha:
		return fmt.Errorf("the data image is not the one the move brought (checksum %.12s, expected %.12s)", img.SHA256, sha)
	case img.Epoch != epoch:
		return fmt.Errorf("the data image was verified for placement epoch %d, not %d", img.Epoch, epoch)
	}
	return nil
}

func (h *homeHost) preflight(root string, need PreflightNeed) PreflightResult {
	res := PreflightResult{OK: true}
	if free, err := freeBytes(root); err != nil {
		res.OK, res.Reasons = false, append(res.Reasons, "disk space not readable: "+err.Error())
	} else if need.DiskBytes > 0 && free < uint64(need.DiskBytes) {
		res.OK, res.Reasons = false, append(res.Reasons, fmt.Sprintf("disk: %d bytes free, the image needs %d", free, need.DiskBytes))
	}
	if mem, err := hostAvailableMemMiB(); err == nil && need.MemMiB > 0 && mem < need.MemMiB {
		res.OK, res.Reasons = false, append(res.Reasons, fmt.Sprintf("memory: %d MiB available, the computer needs %d", mem, need.MemMiB))
	}
	return res
}

// NewHomeHostController builds home's HostController over the registry and
// installs it as the gate every ordinary start of a computer of this host enters
// (SetHostGuard). A state file that cannot be read is an error: it would lose
// every stop floor, so no controller and no guard. It is the ONE controller of
// home: the cold move's LocalEndpoint is an adapter over this same value.
//
// Its log label is "home" until the caller, who has read home's id from the
// sites table, gives it (SetLabel).
func NewHomeHostController(r *OwnershipRegistry, stateFile string, marker func() guestPlannedRestartMarker) (*HostController, error) {
	host := &homeHost{r: r}
	if marker == nil {
		marker = func() guestPlannedRestartMarker { return httpGuestMarker{} }
	}
	hc, err := newHostController(HostConfig{
		Label:      "home",
		StateDir:   r.DataImageStateDir(),
		StateFile:  func() string { return stateFile },
		Host:       func() SiteHost { return host },
		Marker:     marker,
		Role:       SiteRoleHome,
		FreeDisk:   freeBytes,
		FreeMemMiB: hostAvailableMemMiB,
	})
	if err != nil {
		return nil, fmt.Errorf("home's host state: %w", err)
	}
	r.SetHostGuard(hc.BeginOrdinaryStart)
	// Station S5b (F2/F3): wire the service VM skip set onto the registry
	// immediately so ReconcileVMProcesses never reaps a live service VM owned
	// by this controller, even before the first reconcile or supervisor tick.
	r.SetServiceVMSkip(hc.OwnedServiceVMIDs)
	return hc, nil
}

// SetLabel sets the site id this controller's log lines carry. It is called
// once, at start, before the controller serves.
//
// The label is read only to write a log line when an ordinary start has begun;
// it is stored atomically so that a start that races the call (none can: the
// caller runs before the server, the sweepers and the reattach) would at worst
// log the earlier label.
func (h *HostController) SetLabel(label string) { h.label.Store(&label) }

// siteLabel is the label to log: the one set, else the config's.
func (h *HostController) siteLabel() string {
	if p := h.label.Load(); p != nil {
		return *p
	}
	return h.cfg.Label
}
