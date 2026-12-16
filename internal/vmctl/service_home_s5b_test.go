package vmctl

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// homeServiceTestVMManager combines processControlVMManager (reaper + OOM)
// with ServiceHost so tests exercise the full home-host stack (HostController +
// OwnershipRegistry + LocalServiceEndpoint + ServiceSupervisor) end-to-end.
type homeServiceTestVMManager struct {
	*processControlVMManager
	mu       sync.Mutex
	images   map[string]string // releaseID -> service name
	alive    map[string]bool   // service name -> running
	booted   map[string]VMManagerConfig
	nextPort int
}

func newHomeServiceTestVMManager() *homeServiceTestVMManager {
	return &homeServiceTestVMManager{
		processControlVMManager: newProcessControlVMManager(),
		images:                  map[string]string{},
		alive:                   map[string]bool{},
		booted:                  map[string]VMManagerConfig{},
		nextPort:                19000,
	}
}

func (m *homeServiceTestVMManager) BootVM(cfg VMManagerConfig) (*VMInstanceInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.booted[cfg.VMID] = cfg
	m.nextPort++
	url := fmt.Sprintf("http://127.0.0.1:%d", m.nextPort)
	info := &VMInstanceInfo{HostURL: url, Epoch: cfg.Epoch, Healthy: true, State: "running"}
	m.getVMs[cfg.VMID] = info
	m.live[cfg.VMID] = []int{40000 + m.nextPort}
	if cfg.Service != nil {
		m.alive[cfg.Service.Name] = true
	}
	return info, nil
}

func (m *homeServiceTestVMManager) StopVM(vmID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.getVMs, vmID)
	delete(m.live, vmID)
	if strings.HasPrefix(vmID, sc.ServiceVMPrefix) {
		delete(m.alive, strings.TrimPrefix(vmID, sc.ServiceVMPrefix))
	}
	return nil
}

func (m *homeServiceTestVMManager) GetVM(vmID string) *VMInstanceInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.getVMs[vmID]
}

func (m *homeServiceTestVMManager) ReattachVM(vmID, hostURL string, bootEpoch int64) (*VMInstanceInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	info := &VMInstanceInfo{HostURL: hostURL, Epoch: bootEpoch, Healthy: true, State: "running"}
	m.getVMs[vmID] = info
	return info, nil
}

func (m *homeServiceTestVMManager) LiveFirecrackerVMs() map[string][]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.processControlVMManager.LiveFirecrackerVMs()
}

func (m *homeServiceTestVMManager) ReapUnmanagedVM(vmID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.processControlVMManager.ReapUnmanagedVM(vmID)
}

func (m *homeServiceTestVMManager) SetVMOOMScoreAdj(vmID string, adj int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.processControlVMManager.SetVMOOMScoreAdj(vmID, adj)
}

func (m *homeServiceTestVMManager) ServiceJailerReady(string) error { return nil }

func (m *homeServiceTestVMManager) CheckServiceRelease(cfg VMManagerConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cfg.Service == nil {
		return sc.Refuse(sc.CodeInvalidLaunch, "missing service config")
	}
	got, ok := m.images[cfg.Service.ImageID]
	if !ok {
		return sc.Refuse(sc.CodeReleaseMissing, "missing %s", cfg.Service.ImageID)
	}
	if got != cfg.Service.Name {
		return sc.Refuse(sc.CodeImageNameMismatch, "image is for %s", got)
	}
	return nil
}

func (m *homeServiceTestVMManager) CreateServiceDataImage(VMManagerConfig) error { return nil }

func (m *homeServiceTestVMManager) ServiceProvenDown(serviceName string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.alive[serviceName], nil
}

func (m *homeServiceTestVMManager) RemoveServiceSecretsDisk(string) {}

// TestHomeReaperSkipsLiveServiceVMsAndReapsOrphanUserVMs is the S5b reaper
// regression test: NewHomeHostController wires the live-service skip set BEFORE
// the first reconcile so ReconcileVMProcesses NEVER reaps (or overwrites the
// OOM score of) an owned live service-* VM on home, while STILL reaping genuine
// orphaned user VMs AND unowned rogue service-* processes.
func TestHomeReaperSkipsLiveServiceVMsAndReapsOrphanUserVMs(t *testing.T) {
	dir := t.TempDir()
	mgr := newHomeServiceTestVMManager()
	img := strings.Repeat("a", 32)
	mgr.images[img] = "matrix"

	reg, now := hostCapacityRegistry(t, mgr)
	reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: dir})

	hc, err := NewHomeHostController(reg, filepath.Join(dir, "host-ops-state.json"), nil)
	if err != nil {
		t.Fatalf("NewHomeHostController: %v", err)
	}
	hc.SetLabel("node-b")
	hc.cfg.FreeDisk = func(string) (uint64, error) { return 200 << 30, nil }
	hc.cfg.FreeMemMiB = func() (int, error) { return 16384, nil }
	hc.SetServiceCeiling(func() *sc.ServiceCeilingFile {
		return &sc.ServiceCeilingFile{
			Schema: 1,
			Budget: sc.ServiceBudget{MemMiB: 4096, DiskGiB: 64},
			Services: map[string]sc.ServiceCeiling{
				"matrix": {
					Image: img, MaxVCPU: 2, MaxMemMiB: 1024, MaxDiskGiB: 10,
					HTTPIngress: &sc.ServiceHTTPIngress{GuestPort: 8008, HostPort: 18008},
				},
			},
		}
	})

	// Start a live service VM on home.
	spec := sc.ServiceStartSpec{
		BootEpoch: 1,
		Launch: sc.ServiceLaunch{
			Name: "matrix", ImageID: img, VCPU: 2, MemMiB: 1024, DiskGiB: 10,
			GuestPort:   8085,
			HTTPIngress: &sc.ServiceHTTPIngress{GuestPort: 8008, HostPort: 18008},
		},
	}
	if err := hc.StartService(spec, SiteInstruction{ComputerID: "service:matrix", PlacementEpoch: 1}); err != nil {
		t.Fatalf("StartService on home: %v", err)
	}

	// Inject:
	//  1. A genuine orphaned user VM (vm-orphan-user) with no ownership.
	//  2. An unowned rogue service-rogue process (NOT in hc.OwnedServiceVMIDs()).
	// Also simulate service-matrix being untracked in reg's VM manager (e.g.
	// mid-restart before re-adoption) so the skip set is exercised on both paths.
	mgr.mu.Lock()
	mgr.live["vm-orphan-user"] = []int{55001}
	mgr.live["service-rogue"] = []int{55002}
	delete(mgr.getVMs, "service-matrix")
	mgr.mu.Unlock()

	// Tick 1: first sight of orphans (starts grace clock).
	reg.ReconcileVMProcesses(context.Background(), nil)
	// Advance past orphan grace window and run two more ticks.
	*now = now.Add(10 * time.Minute)
	reg.ReconcileVMProcesses(context.Background(), nil)
	*now = now.Add(time.Minute)
	reg.ReconcileVMProcesses(context.Background(), nil)

	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	if _, stillLive := mgr.live["service-matrix"]; !stillLive {
		t.Fatalf("live owned service-matrix was reaped on home! reaped=%v", mgr.reaped)
	}
	if adj, touched := mgr.oomAdj["service-matrix"]; touched {
		t.Fatalf("computer reconcile overwrote OOM score of owned service-matrix to %d", adj)
	}
	if _, orphanAlive := mgr.live["vm-orphan-user"]; orphanAlive {
		t.Fatalf("genuine orphan user VM vm-orphan-user was NOT reaped; reaped=%v", mgr.reaped)
	}
	if _, rogueAlive := mgr.live["service-rogue"]; rogueAlive {
		t.Fatalf("unowned rogue service-rogue was NOT reaped; reaped=%v", mgr.reaped)
	}
	var reapedOrphan, reapedRogue, reapedMatrix bool
	for _, id := range mgr.reaped {
		switch id {
		case "vm-orphan-user":
			reapedOrphan = true
		case "service-rogue":
			reapedRogue = true
		case "service-matrix":
			reapedMatrix = true
		}
	}
	if !reapedOrphan || !reapedRogue || reapedMatrix {
		t.Fatalf("unexpected reap set %v (orphan=%v rogue=%v matrix=%v)", mgr.reaped, reapedOrphan, reapedRogue, reapedMatrix)
	}
}

// TestHomeLocalServiceEndpointEndToEndWithHTTPIngress exercises the full S5b
// control loop on home: LocalServiceEndpoint -> HomeHostController ->
// ServicePlacer + ServiceSupervisor + ServiceOperator, carrying HTTPIngress all
// the way to BootVM.
func TestHomeLocalServiceEndpointEndToEndWithHTTPIngress(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	mgr := newHomeServiceTestVMManager()
	img := strings.Repeat("b", 32)
	mgr.images[img] = "matrix"

	reg, _ := hostCapacityRegistry(t, mgr)
	reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: dir})

	hc, err := NewHomeHostController(reg, filepath.Join(dir, "host-ops-state.json"), nil)
	if err != nil {
		t.Fatalf("NewHomeHostController: %v", err)
	}
	hc.SetLabel("node-b")
	hc.cfg.FreeDisk = func(string) (uint64, error) { return 200 << 30, nil }
	hc.cfg.FreeMemMiB = func() (int, error) { return 16384, nil }
	hc.SetServiceCeiling(func() *sc.ServiceCeilingFile {
		return &sc.ServiceCeilingFile{
			Schema: 1,
			Budget: sc.ServiceBudget{MemMiB: 4096, DiskGiB: 64},
			Services: map[string]sc.ServiceCeiling{
				"matrix": {
					Image: img, MaxVCPU: 2, MaxMemMiB: 1024, MaxDiskGiB: 10,
					HTTPIngress: &sc.ServiceHTTPIngress{GuestPort: 8008, HostPort: 18008},
				},
			},
		}
	})

	localEP := &LocalServiceEndpoint{Site: "node-b", HC: hc}
	store := NewFakeServiceStore()
	ing := &sc.ServiceHTTPIngress{GuestPort: 8008, HostPort: 18008}
	catEntry := sc.CatalogEntry{
		Name: "matrix", Image: img, Site: "node-b",
		VCPU: 2, MemMiB: 1024, DiskGiB: 10, GuestPort: 8085,
		Persistence: sc.PersistenceCache, HTTPIngress: ing, Desired: "running",
	}
	sup := &ServiceSupervisor{
		Store:   store,
		HomeID:  "node-b",
		Reading: okReading(catEntry),
		Placer:  &ServicePlacer{Store: store, HomeID: "node-b"},
		Endpoints: func(siteID string) (ServiceEndpoint, error) {
			if siteID == "node-b" {
				return localEP, nil
			}
			return nil, fmt.Errorf("unknown site %s", siteID)
		},
	}

	// First tick places and starts the service on home.
	steps := sup.Tick(ctx)
	if len(steps) != 1 || steps[0].Action != SupStarted || steps[0].Err != nil {
		t.Fatalf("tick 1: got %+v, want SupStarted", steps)
	}
	// Verify HTTPIngress reached BootVM cleanly.
	mgr.mu.Lock()
	bootCfg := mgr.booted["service-matrix"]
	mgr.mu.Unlock()
	if bootCfg.Service == nil || bootCfg.Service.HTTPIngress == nil ||
		bootCfg.Service.HTTPIngress.GuestPort != 8008 || bootCfg.Service.HTTPIngress.HostPort != 18008 {
		t.Fatalf("BootVM did not receive HTTPIngress: %+v", bootCfg.Service)
	}

	// Second tick observes healthy running service on home.
	steps = sup.Tick(ctx)
	if len(steps) != 1 || steps[0].Action != SupHealthy || steps[0].Err != nil {
		t.Fatalf("tick 2: got %+v, want SupHealthy", steps)
	}
	st, err := localEP.Status(ctx, "service:matrix", 1)
	if err != nil || !st.Running || !st.Healthy || st.Site != "node-b" {
		t.Fatalf("local status: st=%+v err=%v", st, err)
	}

	// Operator stop records operator_stopped; next supervisor tick stops it cleanly.
	op := &ServiceOperator{
		Store:     store,
		HomeID:    "node-b",
		Reading:   sup.Reading,
		Endpoints: sup.Endpoints,
	}
	req := httptest.NewRequest(http.MethodPost, "/internal/vmctl/services/matrix/stop", strings.NewReader(`{}`))
	req.SetPathValue("name", "matrix")
	rec := httptest.NewRecorder()
	op.HandleStop(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator stop on home: HTTP %d body=%s", rec.Code, rec.Body.String())
	}
	steps = sup.Tick(ctx)
	if len(steps) != 1 || steps[0].Err != nil {
		t.Fatalf("supervisor tick after operator stop: %+v", steps)
	}
	st, err = localEP.Status(ctx, "service:matrix", 1)
	if err != nil || st.Running || st.Phase != sc.PhaseStopped {
		t.Fatalf("after stop: st=%+v err=%v", st, err)
	}
}
