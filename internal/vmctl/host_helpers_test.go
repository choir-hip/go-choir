package vmctl

import (
	"context"
	"errors"
	"sync"
)

type fakeSiteHost struct {
	mu       sync.Mutex
	vms      map[string]*VMInstanceInfo
	orphans  map[string]bool // processes the manager does not track (a restart's survivors)
	gone     map[string]bool // tracked VMs whose process exited without the manager knowing
	epochs   map[string]int64
	boots    []VMManagerConfig
	failBoot error
	liveErr  error
	reapErr  error
	// reapKeeps: ReapVM answers nil but the process is still in the table (a
	// signal that did not take within the wait).
	reapKeeps bool
	reattach  []string
	// reattachErr makes ReattachVM fail; reaped records every ReapVM call;
	// afterReserve runs inside ReserveBootEpoch; afterBoot after a boot.
	reattachErr  error
	reattachFail map[string]error // per VM id: a service whose reattach is refused
	reaped       []string
	afterReserve func()
	afterBoot    func()
	// release is the guest release this site boots now ("" as before this
	// field: no release named); a boot records it on the VM.
	release string
	// launch, when set, is the release a boot of any computer here uses
	// instead of release (a layered-ring computer); a boot records it.
	launch string
	// addr is the guest address a boot reports (default 10.200.0.2).
	addr string
	// hostURL, when set, is the whole URL a boot reports (a test guest).
	hostURL string
}

func newFakeSiteHost() *fakeSiteHost {
	return &fakeSiteHost{vms: map[string]*VMInstanceInfo{}, orphans: map[string]bool{}, epochs: map[string]int64{}}
}
func (h *fakeSiteHost) ReserveBootEpoch(vmID string, min int64) (int64, error) {
	if h.afterReserve != nil {
		h.afterReserve()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	next := h.epochs[vmID] + 1
	if next < min {
		next = min
	}
	h.epochs[vmID] = next
	return next, nil
}
func (h *fakeSiteHost) BootVM(cfg VMManagerConfig) (*VMInstanceInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failBoot != nil {
		return nil, h.failBoot
	}
	h.boots = append(h.boots, cfg)
	delete(h.gone, cfg.VMID) // a new boot has its process
	h.vms[cfg.VMID] = &VMInstanceInfo{State: "running", Healthy: true, Epoch: cfg.Epoch, HostURL: h.bootURL(), GuestRelease: h.launchLocked()}
	if h.afterBoot != nil {
		h.afterBoot()
	}
	return h.vms[cfg.VMID], nil
}
func (h *fakeSiteHost) StopVM(vmID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	// As the real manager does (vmmanager.Manager.StopVM): the process is killed
	// and the instance STAYS in the table, marked stopped. A fake that forgot the
	// VM here hid a refusal of every hold of a running computer (2026-12-05).
	if vm := h.vms[vmID]; vm != nil {
		stopped := *vm
		stopped.State, stopped.Healthy = "stopped", false
		h.vms[vmID] = &stopped
	}
	return nil
}
func (h *fakeSiteHost) LiveVMs() (map[string][]int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.liveErr != nil {
		return nil, h.liveErr
	}
	out := map[string][]int{}
	for id, vm := range h.vms {
		if vm.State == "stopped" || vm.State == "hibernated" || vm.State == "failed" || h.gone[id] {
			continue // no process
		}
		out[id] = []int{100}
	}
	for id := range h.orphans {
		out[id] = []int{200}
	}
	return out, nil
}
func (h *fakeSiteHost) ReapVM(vmID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reaped = append(h.reaped, vmID)
	if h.reapErr != nil {
		return h.reapErr
	}
	if !h.reapKeeps {
		delete(h.orphans, vmID)
	}
	return nil
}
func (h *fakeSiteHost) ReattachVM(vmID, hostURL string, epoch int64) (*VMInstanceInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.reattachFail[vmID]; err != nil {
		h.reattach = append(h.reattach, vmID+" (refused)")
		return nil, err
	}
	if h.reattachErr != nil {
		return nil, h.reattachErr
	}
	if !h.orphans[vmID] {
		return nil, errors.New("no such process")
	}
	delete(h.orphans, vmID)
	h.vms[vmID] = &VMInstanceInfo{State: "running", Healthy: true, Epoch: epoch, HostURL: hostURL}
	h.reattach = append(h.reattach, vmID)
	return h.vms[vmID], nil
}
func (h *fakeSiteHost) GetVM(vmID string) *VMInstanceInfo {
	h.mu.Lock()
	vm := h.vms[vmID]
	gone := h.gone[vmID]
	h.mu.Unlock()
	// As the site's real host does (cmd/vmctl siteHost.GetVM): a running entry
	// whose process is gone is reported failed.
	if vm != nil && vm.State == "running" && gone {
		failed := *vm
		failed.State, failed.Healthy = "failed", false
		return &failed
	}
	return vm
}
func (h *fakeSiteHost) CheckHealth(vmID string) (bool, error) { return h.GetVM(vmID) != nil, nil }
func (h *fakeSiteHost) bootCount() int                        { h.mu.Lock(); defer h.mu.Unlock(); return len(h.boots) }

type fakeMarker struct{ outcome guestMarkOutcome }

func (m fakeMarker) mark(ctx context.Context, own VMOwnership, target string, allowBusy bool) (guestMarkOutcome, string) {
	if m.outcome != 0 {
		return m.outcome, "refused"
	}
	return guestMarkWritten, ""
}

func (fakeMarker) clear(ctx context.Context, own VMOwnership) {}

func (g *gateHost) BootVM(cfg VMManagerConfig) (*VMInstanceInfo, error) {
	<-g.gate
	return g.fakeSiteHost.BootVM(cfg)
}

func (h *healthErrHost) CheckHealth(string) (bool, error) { return false, h.err }

func (h *fakeSiteHost) guestAddr() string {
	if h.addr != "" {
		return h.addr
	}
	return "10.200.0.2"
}

func (h *fakeSiteHost) bootURL() string {
	if h.hostURL != "" {
		return h.hostURL
	}
	return "http://" + h.guestAddr() + ":8080"
}

func (h *fakeSiteHost) launchLocked() string {
	if h.launch != "" {
		return h.launch
	}
	return h.release
}
