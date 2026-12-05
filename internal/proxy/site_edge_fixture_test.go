package proxy

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// A site as the proxy's tests see it: the REAL site controller (its verifier,
// its /internal/site/forward/ route, its record of what runs here at which
// placement epoch), over a VM manager fake that keeps what it stops in its table
// marked "stopped", as vmmanager.Manager does. Its state is seeded the way a
// restart loads it (the controller's state file), not through a start: a start
// needs an image and credentials, which are not what these tests are about.
//
// Where it is simpler than the thing it stands for: one guest URL serves every
// computer; the manager's table is a map; the seeded state file stands in for a
// start that ran. A test that would rely on those says so.

type siteVM struct {
	mu  sync.Mutex
	vms map[string]*vmctl.VMInstanceInfo
	url string
}

func (h *siteVM) ReserveBootEpoch(string, int64) (int64, error)               { return 1, nil }
func (h *siteVM) BootVM(vmctl.VMManagerConfig) (*vmctl.VMInstanceInfo, error) { return nil, nil }
func (h *siteVM) StopVM(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if vm := h.vms[id]; vm != nil {
		stopped := *vm
		stopped.State, stopped.Healthy = "stopped", false
		h.vms[id] = &stopped // kept in the table, as the real manager does
	}
	return nil
}
func (h *siteVM) GetVM(id string) *vmctl.VMInstanceInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.vms[id]
}
func (h *siteVM) CheckHealth(id string) (bool, error) { return h.GetVM(id) != nil, nil }
func (h *siteVM) LiveVMs() (map[string][]int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string][]int{}
	for id, vm := range h.vms {
		if vm.State != "stopped" {
			out[id] = []int{100}
		}
	}
	return out, nil
}
func (h *siteVM) ReapVM(string) error { return nil }
func (h *siteVM) ReattachVM(string, string, int64) (*vmctl.VMInstanceInfo, error) {
	return nil, os.ErrNotExist
}

type siteFixture struct {
	t        *testing.T
	guestURL string
	fwdPub   ed25519.PublicKey
	instrPub ed25519.PublicKey
	instrKey ed25519.PrivateKey
	host     *siteVM
	state    string

	mu        sync.Mutex
	handler   http.Handler
	computers map[string]int64
	// incoming is every request as the site's handler received it, before the
	// controller (and so before its reverse proxy) saw it.
	incoming []http.Header
	// defaultEpoch is the epoch an unseen computer is taken to run at.
	defaultEpoch int64
}

func newSiteFixture(t *testing.T, guestURL string, fwdPub ed25519.PublicKey) *siteFixture {
	t.Helper()
	f := &siteFixture{t: t, guestURL: guestURL, fwdPub: fwdPub, computers: map[string]int64{}, defaultEpoch: 3, state: filepath.Join(t.TempDir(), "site.json")}
	f.instrPub, f.instrKey, _ = ed25519.GenerateKey(nil)
	f.rebuild()
	return f
}

// runs says that the site started computer id at placement epoch (an unstarted
// computer is absent; a stopped one is `stops`).
func (f *siteFixture) runs(id string, epoch int64) {
	f.mu.Lock()
	f.computers[id] = epoch
	f.mu.Unlock()
	f.rebuild()
}

type seededRecord struct {
	ComputerID     string `json:"computer_id"`
	VMID           string `json:"vm_id"`
	PlacementEpoch int64  `json:"placement_epoch"`
	BootEpoch      int64  `json:"boot_epoch"`
	HostURL        string `json:"host_url"`
	Phase          string `json:"phase"`
}

func (f *siteFixture) rebuild() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.host = &siteVM{vms: map[string]*vmctl.VMInstanceInfo{}, url: f.guestURL}
	epochs, vms, bound := map[string]int64{}, map[string]*seededRecord{}, map[string]string{}
	for id, epoch := range f.computers {
		vm := "vm-" + id
		epochs[id], bound[vm] = epoch, id
		vms[vm] = &seededRecord{ComputerID: id, VMID: vm, PlacementEpoch: epoch, BootEpoch: 1, HostURL: f.guestURL, Phase: "running"}
		f.host.vms[vm] = &vmctl.VMInstanceInfo{State: "running", Healthy: true, Epoch: 1, HostURL: f.guestURL}
	}
	raw, _ := json.Marshal(map[string]any{"epochs": epochs, "stop_floor": map[string]int64{}, "vms": vms, "bound": bound})
	_ = os.WriteFile(f.state, raw, 0o600)
	ctl, err := vmctl.NewSiteController(vmctl.SiteConfig{
		SiteID: "site-a", StateDir: f.t.TempDir(), StateFile: f.state, Host: f.host,
		Verifier: vmctl.NewInstructionVerifier(f.instrPub, "site-a"),
		Forward:  siteforward.NewVerifier(f.fwdPub, "site-a"),
	})
	if err != nil {
		f.t.Fatal(err)
	}
	s := server.NewServer("site-fixture", "0")
	ctl.RegisterSiteRoutes(s)
	f.handler = s
}

// stops is home's instruction to stop the computer at a newer placement epoch
// (a move back), through the real instructed route.
func (f *siteFixture) stops(id string, epoch int64) {
	f.t.Helper()
	body := `{"vm_id":"vm-` + id + `"}`
	req := httptest.NewRequest(http.MethodPost, "/internal/site/stop", strings.NewReader(body))
	if err := vmctl.NewInstructionSigner(f.instrKey).Sign(req, "stop", id, epoch, "site-a", []byte(body)); err != nil {
		f.t.Fatal(err)
	}
	w := httptest.NewRecorder()
	f.mu.Lock()
	h := f.handler
	f.mu.Unlock()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		f.t.Fatalf("stop = %d %s", w.Code, w.Body)
	}
}

// ServeHTTP seeds an unseen computer at the default epoch (most tests only need
// one that runs) and serves through the real controller.
func (f *siteFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.incoming = append(f.incoming, r.Header.Clone())
	f.mu.Unlock()
	if id := r.Header.Get(siteforward.HeaderComputer); id != "" && f.defaultEpoch > 0 {
		f.mu.Lock()
		_, known := f.computers[id]
		f.mu.Unlock()
		if !known {
			f.runs(id, f.defaultEpoch)
		}
	}
	f.mu.Lock()
	h := f.handler
	f.mu.Unlock()
	h.ServeHTTP(w, r)
}
