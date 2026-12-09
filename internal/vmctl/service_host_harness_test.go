package vmctl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/server"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Station S2b's test rig: a fake SiteHost that also implements ServiceHost with
// a process model of its own (alive, tracked, unknown), and a harness that
// drives the REAL SiteController over signed HTTP and implements
// ServiceCaseHarness, so the shared case table of service_endpoint_cases.go
// runs against the real controller exactly as it runs against the fake
// endpoint.

type svcHold struct {
	entered chan struct{}
	release chan struct{}
}

func (h *svcHold) InFlight() <-chan struct{} { return h.entered }
func (h *svcHold) Release()                  { close(h.release) }

type svcFakeHost struct {
	*fakeSiteHost
	smu      sync.Mutex
	alive    map[string]bool // a process exists
	tracked  map[string]bool // the manager tracks it (its entry says running)
	unknown  map[string]bool // the proof cannot be made
	images   map[string]int  // service name -> data image GiB
	releases map[string]FakeServiceImage
	jailer   bool // missing
	failBoot map[string]bool
	// failBootAlive: the boot errors AFTER a process exists (untracked), as a
	// manager whose own cleanup did not kill it would leave.
	failBootAlive map[string]bool
	failStop      map[string]bool
	failImg       map[string]bool
	holds         map[string]*svcHold
	stored        map[string]int64
	events        []string
	boots         []VMManagerConfig
	// onImage runs inside CreateServiceDataImage, before it makes anything.
	onImage func(name string)
	// onRelease runs inside CheckServiceRelease, before it answers.
	onRelease func(name string)
	// secrets are the secret files the site holds, "<service>/<name>" (the
	// manager's secret_missing, modelled; the manager's own tests prove the real one).
	secrets map[string]bool
	// secretNames are the names the last boot config carried per service.
	secretsBuilt map[string][]string
	// imageCfgs are the configs CreateServiceDataImage was given.
	imageCfgs []VMManagerConfig
}

func newSvcFakeHost() *svcFakeHost {
	return &svcFakeHost{fakeSiteHost: newFakeSiteHost(), alive: map[string]bool{}, tracked: map[string]bool{}, unknown: map[string]bool{},
		images: map[string]int{}, releases: map[string]FakeServiceImage{}, failBoot: map[string]bool{}, failBootAlive: map[string]bool{}, failStop: map[string]bool{},
		failImg: map[string]bool{}, holds: map[string]*svcHold{}, stored: map[string]int64{}}
}

func svcNameOf(vmID string) (string, bool) {
	if !HasServiceVMPrefix(vmID) {
		return "", false
	}
	return vmID[len(sc.ServiceVMPrefix):], true
}

func (h *svcFakeHost) event(s string) { h.events = append(h.events, s) }

func (h *svcFakeHost) CheckServiceRelease(cfg VMManagerConfig) error {
	h.smu.Lock()
	hook := h.onRelease
	h.smu.Unlock()
	if hook != nil {
		hook(cfg.Service.Name)
	}
	h.smu.Lock()
	defer h.smu.Unlock()
	h.event("check_release")
	img, ok := h.releases[cfg.Service.ImageID]
	switch {
	case !ok:
		return sc.Refuse(sc.CodeReleaseMissing, "not held")
	case !img.IsService:
		return sc.Refuse(sc.CodeImageNotAService, "no service.json")
	case img.ServiceName != cfg.Service.Name:
		return sc.Refuse(sc.CodeImageNameMismatch, "built for %q", img.ServiceName)
	}
	return nil
}

func (h *svcFakeHost) ServiceJailerReady(string) error {
	h.smu.Lock()
	defer h.smu.Unlock()
	if h.jailer {
		return sc.Refuse(sc.CodeJailerRequired, "no jailer")
	}
	return nil
}

func (h *svcFakeHost) CreateServiceDataImage(cfg VMManagerConfig) error {
	name := cfg.Service.Name
	if h.onImage != nil {
		h.onImage(name)
	}
	h.smu.Lock()
	defer h.smu.Unlock()
	h.event("create_image")
	h.imageCfgs = append(h.imageCfgs, cfg)
	for _, sn := range cfg.Service.Secrets {
		if !h.secrets[name+"/"+sn] {
			return sc.Refuse(sc.CodeSecretMissing, "secret %q of %s is not held", sn, name)
		}
	}
	if h.secretsBuilt == nil {
		h.secretsBuilt = map[string][]string{}
	}
	h.secretsBuilt[name] = append([]string(nil), cfg.Service.Secrets...)
	if h.failImg[name] {
		delete(h.failImg, name)
		return sc.Refuse(sc.CodeImageCreateFailed, "mkfs failed")
	}
	if have, ok := h.images[name]; ok {
		if have != cfg.Service.DiskGiB {
			return sc.Refuse(sc.CodeDiskShrink, "the image is %d GiB", have)
		}
		return nil
	}
	h.images[name] = cfg.Service.DiskGiB
	return nil
}

func (h *svcFakeHost) RemoveServiceSecretsDisk(vmID string) {
	h.smu.Lock()
	defer h.smu.Unlock()
	h.event("remove_secrets")
	if name, ok := svcNameOf(vmID); ok {
		delete(h.secretsBuilt, name)
	}
}

func (h *svcFakeHost) ServiceProvenDown(name string) (bool, error) {
	h.smu.Lock()
	defer h.smu.Unlock()
	if h.unknown[name] {
		return false, errors.New("the process table cannot be read")
	}
	return !h.alive[name], nil
}

func (h *svcFakeHost) BootVM(cfg VMManagerConfig) (*VMInstanceInfo, error) {
	if cfg.Service == nil {
		return h.fakeSiteHost.BootVM(cfg)
	}
	name := cfg.Service.Name
	h.smu.Lock()
	h.event("boot")
	h.boots = append(h.boots, cfg)
	hold := h.holds[name]
	delete(h.holds, name)
	h.smu.Unlock()
	if hold != nil {
		close(hold.entered)
		select {
		case <-hold.release:
		case <-time.After(30 * time.Second):
			return nil, errors.New("the held boot was never released")
		}
	}
	h.smu.Lock()
	defer h.smu.Unlock()
	if _, ok := h.images[name]; !ok {
		return nil, errors.New("the data image is missing")
	}
	if cfg.Service.BootEpoch < h.stored[name] {
		return nil, sc.Refuse(sc.CodeStaleEpoch, "behind the manager's reservation")
	}
	h.stored[name] = cfg.Service.BootEpoch
	if h.failBoot[name] {
		delete(h.failBoot, name)
		return nil, errors.New("firecracker did not start")
	}
	if h.failBootAlive[name] {
		delete(h.failBootAlive, name)
		h.alive[name] = true
		return nil, errors.New("the guest never became ready, and its process was not killed")
	}
	h.alive[name], h.tracked[name] = true, true
	return &VMInstanceInfo{State: "running", Healthy: true, Epoch: cfg.Service.BootEpoch, HostURL: "http://10.0.0.9:8085"}, nil
}

// LiveVMs reports the live service processes too (as the real process table
// does), so the computer Reconcile loop is really exercised over them.
func (h *svcFakeHost) LiveVMs() (map[string][]int, error) {
	out, err := h.fakeSiteHost.LiveVMs()
	if err != nil {
		return nil, err
	}
	h.smu.Lock()
	defer h.smu.Unlock()
	for name, up := range h.alive {
		if up {
			out[sc.ServiceVMPrefix+name] = []int{300}
		}
	}
	return out, nil
}

func (h *svcFakeHost) GetVM(vmID string) *VMInstanceInfo {
	name, ok := svcNameOf(vmID)
	if !ok {
		return h.fakeSiteHost.GetVM(vmID)
	}
	h.smu.Lock()
	defer h.smu.Unlock()
	if h.tracked[name] {
		return &VMInstanceInfo{State: "running", Healthy: true, HostURL: "http://10.0.0.9:8085"}
	}
	return nil
}

func (h *svcFakeHost) StopVM(vmID string) error {
	name, ok := svcNameOf(vmID)
	if !ok {
		return h.fakeSiteHost.StopVM(vmID)
	}
	h.smu.Lock()
	defer h.smu.Unlock()
	h.event("stop")
	if !h.failStop[name] {
		h.alive[name], h.tracked[name] = false, false
	}
	return nil
}

func (h *svcFakeHost) ReapVM(vmID string) error {
	name, ok := svcNameOf(vmID)
	if !ok {
		return h.fakeSiteHost.ReapVM(vmID)
	}
	h.smu.Lock()
	defer h.smu.Unlock()
	h.event("reap")
	if h.failStop[name] {
		delete(h.failStop, name)
		return errors.New("the process would not die")
	}
	h.alive[name] = false
	return nil
}

func (h *svcFakeHost) ReattachVM(vmID, hostURL string, epoch int64) (*VMInstanceInfo, error) {
	name, ok := svcNameOf(vmID)
	if !ok {
		return h.fakeSiteHost.ReattachVM(vmID, hostURL, epoch)
	}
	h.smu.Lock()
	defer h.smu.Unlock()
	h.event("reattach")
	if !h.alive[name] {
		return nil, errors.New("no such process")
	}
	h.tracked[name] = true
	return &VMInstanceInfo{State: "running", Healthy: true, Epoch: epoch, HostURL: hostURL}, nil
}

func (h *svcFakeHost) eventsCopy() []string {
	h.smu.Lock()
	defer h.smu.Unlock()
	return append([]string(nil), h.events...)
}

// ---- the harness ------------------------------------------------------------

type realServiceRig struct {
	t      *testing.T
	host   *svcFakeHost
	ctl    *SiteController
	srv    *httptest.Server
	signer *InstructionSigner
	pub    ed25519.PublicKey
	site   FakeServiceSite
	state  string
	dir    string

	cmu     sync.Mutex
	ceiling *sc.ServiceCeilingFile
}

func (r *realServiceRig) ceilingCopy() *sc.ServiceCeilingFile {
	r.cmu.Lock()
	defer r.cmu.Unlock()
	if r.ceiling == nil {
		return nil
	}
	c := *r.ceiling
	c.Services = map[string]sc.ServiceCeiling{}
	for k, v := range r.ceiling.Services {
		c.Services[k] = v
	}
	return &c
}

func (r *realServiceRig) freeDiskGiB() int {
	r.host.smu.Lock()
	defer r.host.smu.Unlock()
	free := r.site.FreeDiskGiB
	for _, g := range r.host.images {
		free -= g
	}
	return free
}

func (r *realServiceRig) build(host *svcFakeHost) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	if r.pub == nil {
		r.pub, r.signer = pub, NewInstructionSigner(priv)
	}
	role := SiteRoleSite
	if r.site.Home {
		role = SiteRoleHome
	}
	ctl, err := NewSiteController(SiteConfig{SiteID: r.site.ID, StateDir: r.dir, StateFile: r.state, Verifier: NewInstructionVerifier(r.pub, r.site.ID), Host: host,
		FreeDisk:       func(string) (uint64, error) { return uint64(r.freeDiskGiB()) << 30, nil },
		FreeMemMiB:     func() (int, error) { return r.site.MemAvailableMiB, nil },
		Role:           role,
		ServiceCeiling: r.ceilingCopy})
	if err != nil {
		r.t.Fatal(err)
	}
	s := server.NewServer("svc-test", "0")
	ctl.RegisterSiteRoutes(s)
	if r.srv != nil {
		r.srv.Close()
	}
	r.srv = httptest.NewServer(s)
	r.t.Cleanup(r.srv.Close)
	r.ctl, r.host = ctl, host
}

// newRealServiceRig is a site configured as the shared cases assume
// (ServiceCaseSite, then tweaked as the case says).
func newRealServiceRig(t *testing.T, tweak func(*FakeServiceSite)) *realServiceRig {
	t.Helper()
	site := ServiceCaseSite()
	if tweak != nil {
		tweak(&site)
	}
	host := newSvcFakeHost()
	for id, img := range site.Images {
		host.releases[id] = img
	}
	host.jailer = site.JailerMissing
	dir := t.TempDir()
	r := &realServiceRig{t: t, site: site, ceiling: site.Ceiling, dir: dir, state: filepath.Join(dir, ".site-instructions.json")}
	r.build(host)
	return r
}

var _ ServiceCaseHarness = (*realServiceRig)(nil)

func (r *realServiceRig) SiteID() string { return r.site.ID }

func (r *realServiceRig) do(op, method, path string, body []byte, id string, epoch int64) ([]byte, error) {
	req, err := http.NewRequest(method, r.srv.URL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if err := r.signer.Sign(req, op, id, epoch, r.site.ID, body); err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusOK {
		return raw, nil
	}
	var e vmctlErrorResponse
	_ = json.Unmarshal(raw, &e)
	if e.Code != "" {
		return nil, &sc.Refusal{Code: e.Code, Status: resp.StatusCode, Detail: e.Error}
	}
	return nil, fmt.Errorf("%d %s", resp.StatusCode, raw)
}

// The instruction verifier refuses an epoch below 1 (401) before any handler
// runs, so an epoch below 1 can only reach the controller's own check by a
// direct call: the harness makes that call.
func (r *realServiceRig) Status(_ context.Context, id string, epoch int64) (ServiceStatus, error) {
	name, err := sc.ServiceName(id)
	if err != nil {
		name = "probe"
	}
	if epoch < 1 {
		return r.ctl.hc.StatusService(name, SiteInstruction{ComputerID: id, PlacementEpoch: epoch})
	}
	raw, err := r.do("service_status", http.MethodGet, "/internal/site/service/status?name="+name, nil, id, epoch)
	if err != nil {
		return ServiceStatus{}, err
	}
	var st ServiceStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return ServiceStatus{}, err
	}
	return st, nil
}

func (r *realServiceRig) Start(ctx context.Context, epoch int64, spec sc.ServiceStartSpec) error {
	id, _ := sc.ServiceID(spec.Launch.Name)
	return r.StartWithID(ctx, id, epoch, spec)
}

func (r *realServiceRig) StartWithID(_ context.Context, id string, epoch int64, spec sc.ServiceStartSpec) error {
	if epoch < 1 {
		return r.ctl.hc.StartService(spec, SiteInstruction{ComputerID: id, PlacementEpoch: epoch})
	}
	body, _ := json.Marshal(spec)
	_, err := r.do("service_start", http.MethodPost, "/internal/site/service/start", body, id, epoch)
	return err
}

func (r *realServiceRig) Stop(ctx context.Context, id string, epoch int64) error {
	if err := sc.CheckOpKind("service_stop", id); err != nil {
		return err
	}
	name, err := sc.ServiceName(id)
	if err != nil {
		return err
	}
	return r.StopWithBody(ctx, id, name, epoch)
}

func (r *realServiceRig) StopWithBody(_ context.Context, id, bodyName string, epoch int64) error {
	if epoch < 1 {
		return r.ctl.hc.StopService(bodyName, SiteInstruction{ComputerID: id, PlacementEpoch: epoch})
	}
	body, _ := json.Marshal(sc.ServiceStopRequest{Name: bodyName})
	_, err := r.do("service_stop", http.MethodPost, "/internal/site/service/stop", body, id, epoch)
	return err
}

func (r *realServiceRig) Restart(ctx context.Context, id string, epoch, boot int64) error {
	if err := sc.CheckOpKind("service_restart", id); err != nil {
		return err
	}
	name, err := sc.ServiceName(id)
	if err != nil {
		return err
	}
	return r.RestartWithBody(ctx, id, name, epoch, boot)
}

func (r *realServiceRig) RestartWithBody(_ context.Context, id, bodyName string, epoch, boot int64) error {
	if epoch < 1 {
		return r.ctl.hc.RestartService(bodyName, boot, SiteInstruction{ComputerID: id, PlacementEpoch: epoch})
	}
	body, _ := json.Marshal(sc.ServiceRestartRequest{Name: bodyName, BootEpoch: boot})
	_, err := r.do("service_restart", http.MethodPost, "/internal/site/service/restart", body, id, epoch)
	return err
}

func (r *realServiceRig) Crash(name string) {
	r.host.smu.Lock()
	defer r.host.smu.Unlock()
	r.host.alive[name] = false // the manager's entry stays: a stale one
}

func (r *realServiceRig) SetLive(name, live string) {
	h := r.host
	h.smu.Lock()
	defer h.smu.Unlock()
	h.unknown[name] = false
	switch live {
	case sc.LiveUp:
		h.alive[name], h.tracked[name] = true, true
	case sc.LiveUntracked:
		h.alive[name], h.tracked[name] = true, false
	case sc.LiveDown:
		h.alive[name], h.tracked[name] = false, false
	case sc.LiveUnknown:
		h.unknown[name] = true
	default:
		panic("SetLive " + live)
	}
}

// DieMidStart: the controller wrote the record `starting` and its image exists,
// and the controller died: nothing runs.
func (r *realServiceRig) DieMidStart(_ context.Context, epoch int64, spec sc.ServiceStartSpec) {
	l := spec.Launch
	id, _ := sc.ServiceID(l.Name)
	vmID, _ := sc.ServiceVMID(l.Name)
	r.host.smu.Lock()
	r.host.images[l.Name] = l.DiskGiB
	r.host.smu.Unlock()
	h := r.ctl.hc
	h.mu.Lock()
	defer h.mu.Unlock()
	h.st.Epochs[id] = epoch
	h.st.Bound[vmID] = id
	h.st.VMs[vmID] = &siteVMRecord{ComputerID: id, VMID: vmID, Kind: sc.KindService, PlacementEpoch: epoch, BootEpoch: spec.BootEpoch, Phase: sc.PhaseStarting,
		Service: &siteServiceState{Launch: l, Digest: l.Digest(), StartedAt: epoch}}
	if err := h.saveLocked(); err != nil {
		r.t.Fatal(err)
	}
}

func (r *realServiceRig) SetCeilingImage(name, image string) {
	r.cmu.Lock()
	defer r.cmu.Unlock()
	c := r.ceiling.Services[name]
	c.Image = image
	r.ceiling.Services[name] = c
}

func (r *realServiceRig) FailNextBoot(name string) {
	r.host.smu.Lock()
	defer r.host.smu.Unlock()
	r.host.failBoot[name] = true
}

func (r *realServiceRig) FailNextStop(name string) {
	r.host.smu.Lock()
	defer r.host.smu.Unlock()
	r.host.failStop[name] = true
}

func (r *realServiceRig) FailNextImageCreate(name string) {
	r.host.smu.Lock()
	defer r.host.smu.Unlock()
	r.host.failImg[name] = true
}

func (r *realServiceRig) SetSecret(service, name string, held bool) {
	r.host.smu.Lock()
	defer r.host.smu.Unlock()
	if r.host.secrets == nil {
		r.host.secrets = map[string]bool{}
	}
	r.host.secrets[service+"/"+name] = held
}

func (r *realServiceRig) HoldNextBoot(name string) BootHold {
	r.host.smu.Lock()
	defer r.host.smu.Unlock()
	h := &svcHold{entered: make(chan struct{}), release: make(chan struct{})}
	r.host.holds[name] = h
	return h
}

// svcSpec is a plain start of the probe service.
func svcSpec(boot int64) sc.ServiceStartSpec {
	return sc.ServiceStartSpec{Launch: caseLaunch("probe", caseImageProbe, 1, 256, 1), BootEpoch: boot}
}

func svcInstr(name string, epoch int64) SiteInstruction {
	id, _ := sc.ServiceID(name)
	return SiteInstruction{ComputerID: id, PlacementEpoch: epoch}
}
