package vmctl

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/server"
)

// Station M5, review round 1. Both seats sent the change back. The principle
// behind most of what follows: "not known to be running" is never "stopped",
// and the credential fence does not stop a VM from writing its local image.
// The failure list, by the numbers of the review:
//
//	1  a rollback restarts the source only after the target site CONFIRMS it is
//	   down and the gateway acknowledges the epoch; else the move is stuck;
//	   boot recovery never rolls back on an unreachable or booting target
//	2  a site vmctl restart orphans nothing: a VM it cannot prove down is a 409,
//	   a recorded survivor is re-adopted or killed, a start is idempotent
//	3  the rollback's write is guarded like the completion's, in both orders
//	4  the role fails closed (site_mode_test.go: TestTheRoleFailsClosed)
//	5  nothing is adopted or booted at start without an instruction
//	6  home as target boots only the verified image of this epoch, only by the
//	   mover; the image install is crash safe
//	7  completing forward re-verifies the target's image; the target is read
//	   before the source
//	8  the quiesce settles on two equal samples of image and tape head
//	9  an instruction issued before the site started is refused; a state write
//	   that fails fails the operation
//	10 no redirects
//	11 start and stop on a VM are serialized
//	12 a VM id is bound to its computer; a move id is a base name
//	13 a move to where it is, or to an unknown site, changes nothing
//	14 a start is recorded only when it happened; a chunk is durable before it counts
//	15 a legacy moving row is surfaced; a supersede failure is in the receipt
//	16 a start needs both credentials

func (f *siteFixture) imageFor(vmID string, epoch int64) {
	f.t.Helper()
	const sum = "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8" // the image checksum of "abcd"
	if err := f.ctl.images.WriteChunk(vmID, epoch, 4, 0, []byte("abcd"), false, 0); err != nil {
		f.t.Fatal(err)
	}
	if err := f.ctl.images.Finish(vmID, epoch, 4, sum); err != nil {
		f.t.Fatal(err)
	}
}

func (f *siteFixture) do(op, method, path, body string, epoch int64) (int, string) {
	return f.call(method, path, body, f.signed(op, "c1", epoch, "node-a", body))
}

func TestASiteNeverTakesAVMItCannotSeeForStopped(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.host.orphans["vm1"] = true // a survivor of a restart: in the process table, not in the manager's
	const vm = `{"vm_id":"vm1"}`
	for name, call := range map[string]func() (int, string){
		"quiesce": func() (int, string) {
			return f.do("quiesce", "POST", "/internal/site/quiesce", `{"vm_id":"vm1","move_epoch":3}`, 2)
		},
		"checksum": func() (int, string) { return f.do("checksum", "POST", "/internal/site/checksum", vm, 2) },
		"read": func() (int, string) {
			return f.do("image_read", "GET", "/internal/site/image/read?vm_id=vm1&offset=0&length=4", "", 2)
		},
		"write": func() (int, string) {
			return f.do("image_write", "PUT", "/internal/site/image/write?vm_id=vm1&offset=0&size=4", "abcd", 2)
		},
		"supersede": func() (int, string) { return f.do("supersede", "POST", "/internal/site/supersede", vm, 2) },
		"start":     func() (int, string) { return f.do("start", "POST", "/internal/site/start", startBody, 2) },
	} {
		if status, body := call(); status != http.StatusConflict {
			t.Errorf("%s with a survivor running = %d %s, want 409", name, status, body)
		}
	}
	if f.host.bootCount() != 0 {
		t.Fatal("a second VM was booted over a survivor")
	}
	// Status says it runs; and says so when the process table cannot be read.
	_, body := f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2)
	if !strings.Contains(body, `"running":true`) {
		t.Fatalf("status = %s", body)
	}
	f.host.orphans = map[string]bool{}
	f.host.liveErr = errors.New("/proc unreadable")
	if status, _ := f.do("checksum", "POST", "/internal/site/checksum", vm, 2); status != http.StatusConflict {
		t.Fatalf("checksum with an unreadable process table = %d, want 409", status)
	}
	_, body = f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2)
	if !strings.Contains(body, `"unknown":true`) {
		t.Fatalf("status with an unreadable process table = %s", body)
	}
	if status, _ := f.do("stop", "POST", "/internal/site/stop", vm, 2); status != http.StatusConflict {
		t.Fatalf("stop that cannot prove the VM down = %d, want 409", status)
	}
}

func TestStopKillsASurvivorConfirmsItAndForbidsAnyStartAtThatEpoch(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.host.orphans["vm1"] = true
	const vm = `{"vm_id":"vm1"}`
	if status, body := f.do("stop", "POST", "/internal/site/stop", vm, 2); status != http.StatusOK {
		t.Fatalf("stop = %d %s", status, body)
	}
	if len(f.host.orphans) != 0 {
		t.Fatal("the survivor was not killed")
	}
	if status, _ := f.do("start", "POST", "/internal/site/start", startBody, 2); status != http.StatusConflict {
		t.Fatalf("a start at the stopped epoch = %d, want 409", status)
	}
	// A later move (a higher epoch) is not blocked by it.
	f.imageFor("vm1", 3)
	body3 := strings.Replace(startBody, `"placement_epoch":2`, `"placement_epoch":3`, 1)
	if status, b := f.do("start", "POST", "/internal/site/start", body3, 3); status != http.StatusOK {
		t.Fatalf("start at a higher epoch = %d %s", status, b)
	}
	if f.host.bootCount() != 1 {
		t.Fatalf("boots = %d", f.host.bootCount())
	}
	// Idempotent by (computer, epoch): again at 3 boots nothing.
	if status, _ := f.do("start", "POST", "/internal/site/start", body3, 3); status != http.StatusOK || f.host.bootCount() != 1 {
		t.Fatalf("a second start at the same epoch = %d, boots %d", status, f.host.bootCount())
	}
}

func TestSiteReconcileReadoptsWhatItStartedAndNeverKillsWhatItCannotAdopt(t *testing.T) {
	f := newSiteFixture(t)
	f.ctl.hc.st.VMs["vm-ours"] = &siteVMRecord{ComputerID: "c1", VMID: "vm-ours", PlacementEpoch: 2, BootEpoch: 5, HostURL: "http://x", Phase: "running"}
	f.host.orphans["vm-ours"], f.host.orphans["vm-stranger"] = true, true
	lines := strings.Join(f.ctl.Reconcile(), "\n")
	if len(f.host.reattach) != 1 || f.host.reattach[0] != "vm-ours" || f.host.GetVM("vm-ours") == nil {
		t.Fatalf("reattached %v:\n%s", f.host.reattach, lines)
	}
	if !f.host.orphans["vm-stranger"] || !strings.Contains(lines, "vm-stranger") || !strings.Contains(lines, "unproven") {
		t.Fatalf("a stranger was touched or not reported:\n%s", lines)
	}
	if len(f.host.reaped) != 0 || f.host.bootCount() != 0 {
		t.Fatalf("reconcile killed %v or booted %d", f.host.reaped, f.host.bootCount())
	}
}

// A service whose reattach is refused is recorded, its process stays running,
// and the pass goes on to adopt the computers: a service never blocks one.
func TestSiteReconcileContinuesPastAServiceWhoseReattachFails(t *testing.T) {
	f := newSiteFixture(t)
	for _, id := range []string{"vm-a", "vm-b", "vm-c"} {
		f.ctl.hc.st.VMs[id] = &siteVMRecord{ComputerID: "c-" + id, VMID: id, PlacementEpoch: 2, BootEpoch: 5, HostURL: "http://x", Phase: "running"}
		f.host.orphans[id] = true
	}
	f.ctl.hc.st.VMs["service-probe"] = &siteVMRecord{ComputerID: "service:probe", Kind: "service", VMID: "service-probe", PlacementEpoch: 2, BootEpoch: 5, HostURL: "http://x", Phase: "running"} // a consistent service record, as the site fence requires
	f.host.orphans["service-probe"] = true
	f.host.reattachFail = map[string]error{"service-probe": errors.New("pid is not the witnessed process")}
	lines := strings.Join(f.ctl.Reconcile(), "\n")
	for _, id := range []string{"vm-a", "vm-b", "vm-c"} {
		if f.host.GetVM(id) == nil {
			t.Errorf("computer %s was not adopted:\n%s", id, lines)
		}
	}
	if f.host.GetVM("service-probe") != nil {
		t.Error("the refused service was adopted")
	}
	if !f.host.orphans["service-probe"] || len(f.host.reaped) != 0 {
		t.Fatalf("the service's process was touched (reaped %v)", f.host.reaped)
	}
	// Since the site fence a service is left alone before ReattachVM is asked
	// (S2b adopts it); either way the refusal is recorded and the pass goes on.
	if !strings.Contains(lines, "service-probe") || !strings.Contains(lines, "left alone, unproven") {
		t.Fatalf("the refusal was not recorded:\n%s", lines)
	}
}

func TestAStateWriteThatFailsFailsTheOperation(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.ctl.cfg.StateFile = filepath.Join(t.TempDir(), "no-such-dir", "state.json")
	if status, body := f.do("start", "POST", "/internal/site/start", startBody, 2); status == http.StatusOK {
		t.Fatalf("a start went ahead although the site could not save its state: %s", body)
	}
	if f.host.bootCount() != 0 {
		t.Fatal("booted without a saved record")
	}
}

func TestAnInstructionIssuedBeforeTheSiteStartedIsRefused(t *testing.T) {
	f := newSiteFixture(t)
	f.ctl.cfg.Verifier.NotBefore = time.Now().Add(-time.Minute)
	old := NewInstructionSigner(f.signer.key)
	old.now = func() time.Time { return time.Now().Add(-50 * time.Second) }
	if status, _ := f.call("GET", "/internal/site/status?vm_id=vm1", "", func(r *http.Request) {
		_ = old.Sign(r, "status", "c1", 2, "node-a", nil)
	}); status != http.StatusUnauthorized {
		t.Fatalf("an instruction from before the start = %d, want 401", status)
	}
	if status, _ := f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2); status != http.StatusOK {
		t.Fatalf("a fresh instruction = %d", status)
	}
}

func TestAVMIdIsBoundToTheFirstComputerThatUsesIt(t *testing.T) {
	f := newSiteFixture(t)
	// A status read is read-only: it does not first-bind the VM id.
	if status, _ := f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2); status != http.StatusOK {
		t.Fatalf("first status = %d", status)
	}
	if status, _ := f.call("GET", "/internal/site/status?vm_id=vm1", "", f.signed("status", "c2", 2, "node-a", "")); status != http.StatusOK {
		t.Fatalf("status of another computer after a read-only status = %d, want 200", status)
	}
	// The first mutating operation binds the VM id to its computer.
	if status, _ := f.do("stop", "POST", "/internal/site/stop", `{"vm_id":"vm1"}`, 2); status != http.StatusOK {
		t.Fatalf("first bind = %d", status)
	}
	if status, _ := f.call("GET", "/internal/site/status?vm_id=vm1", "", f.signed("status", "c2", 2, "node-a", "")); status != http.StatusForbidden {
		t.Fatalf("another computer naming the VM id = %d, want 403", status)
	}
}

func TestAStartNeedsBothCredentials(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	for name, body := range map[string]string{
		"no gateway token": strings.Replace(startBody, `"gateway_token":"g",`, "", 1),
		"no envelope":      strings.Replace(startBody, `,"computer_credential_envelope":"e"`, "", 1),
	} {
		if status, _ := f.do("start", "POST", "/internal/site/start", body, 2); status != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, status)
		}
	}
	if f.host.bootCount() != 0 {
		t.Fatal("booted with one credential")
	}
}

type gateHost struct {
	*fakeSiteHost
	gate chan struct{}
}

func TestAStopWaitsForAStartInFlightAndThenStopsIt(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	host := &gateHost{fakeSiteHost: newFakeSiteHost(), gate: make(chan struct{})}
	ctl, err := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: t.TempDir(), Verifier: NewInstructionVerifier(pub, "node-a"), Host: host,
		FreeDisk: func(string) (uint64, error) { return 1 << 40, nil }, FreeMemMiB: func() (int, error) { return 1 << 20, nil }})
	if err != nil {
		t.Fatal(err)
	}
	s := server.NewServer("site-test", "0")
	ctl.RegisterSiteRoutes(s)
	srv := httptest.NewServer(s)
	defer srv.Close()
	f := &siteFixture{t: t, host: host.fakeSiteHost, ctl: ctl, srv: srv, signer: NewInstructionSigner(priv), pub: pub}
	f.imageFor("vm1", 2)

	started := make(chan int, 1)
	go func() { st, _ := f.do("start", "POST", "/internal/site/start", startBody, 2); started <- st }()
	for i := 0; i < 200; i++ { // the record "starting" is written before BootVM
		f.ctl.hc.mu.Lock()
		have := f.ctl.hc.st.VMs["vm1"] != nil
		f.ctl.hc.mu.Unlock()
		if have {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	stopped := make(chan int, 1)
	go func() { st, _ := f.do("stop", "POST", "/internal/site/stop", `{"vm_id":"vm1"}`, 2); stopped <- st }()
	select {
	case <-stopped:
		t.Fatal("the stop ran while the start was still in BootVM")
	case <-time.After(150 * time.Millisecond):
	}
	close(host.gate)
	if st := <-started; st != http.StatusOK {
		t.Fatalf("start = %d", st)
	}
	if st := <-stopped; st != http.StatusOK {
		t.Fatalf("stop = %d", st)
	}
	if vm := f.host.GetVM("vm1"); vm != nil && vm.State != "stopped" {
		t.Fatal("the VM the start booted is still running after the stop")
	}
}

// ---- 10: no redirects ------------------------------------------------------------

func TestSiteClientDoesNotFollowARedirect(t *testing.T) {
	var hits int
	var mu sync.Mutex
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { mu.Lock(); hits++; mu.Unlock() }))
	defer evil.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redir.Close()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	c := &SiteClient{Site: "node-a", BaseURL: redir.URL, Signer: NewInstructionSigner(priv)}
	err := c.Start(context.Background(), StartSpec{Computer: MoveComputer{ComputerID: "c1", VMID: "vm1"}, PlacementEpoch: 2, Site: "node-a", BootEpoch: 1, GatewayToken: "SECRET", ComputerCredentialEnvelope: "SECRET"})
	if err == nil {
		t.Fatal("a redirect was taken as success")
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Fatalf("the signed start, with its credentials, was replayed to the redirect target %d time(s)", hits)
	}
}

// ---- 12: names -------------------------------------------------------------------

func TestSiteModeBootsOnlyInStartAndReattachesOnlyInReconcile(t *testing.T) {
	raw, err := os.ReadFile("site_mode.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	if n := strings.Count(src, ".BootVM("); n != 1 {
		t.Fatalf("site_mode.go calls BootVM %d times; the only call is in start", n)
	}
	i := strings.Index(src, "func (s *SiteController) start(")
	if k := strings.Index(src, ".BootVM("); k < i {
		t.Fatal("BootVM is called outside start")
	}
	if strings.Contains(src, ".ReattachVM(") {
		t.Fatal("site_mode.go re-adopts a VM: only HostController.Reconcile does")
	}
	ops, _ := os.ReadFile("host_ops.go")
	h := string(ops)
	r := strings.Index(h, "func (h *HostController) Reconcile(")
	if n := strings.Count(h, ".ReattachVM("); n != 1 || strings.Index(h, ".ReattachVM(") < r {
		t.Fatal("ReattachVM is called outside Reconcile")
	}
}

// ---- image store: the install and the copy survive a crash -----------------------

func TestACrashBetweenTheTwoRenamesOfTheInstallIsFinishedNotLeftWithoutAnImage(t *testing.T) {
	s := newImageStore(t.TempDir())
	const sumOld = "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8" // abcd
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	if err := s.Finish("v", 1, 4, sumOld); err != nil {
		t.Fatal(err)
	}
	new := []byte("wxyz")
	s.WriteChunk("v", 2, 4, 0, new, false, 0)
	installCrashHook = func(point string) error {
		if point == "aside" {
			return errCrashed
		}
		return nil
	}
	err := s.Finish("v", 2, 4, fileSumOf(new))
	installCrashHook = nil
	if !errors.Is(err, errCrashed) {
		t.Fatalf("Finish = %v", err)
	}
	dir, _ := s.vmDir("v")
	if _, err := os.Stat(filepath.Join(dir, "data.img")); err == nil {
		t.Fatal("test setup: the crash did not land between the renames")
	}
	// A new process reads the directory: the install is completed.
	s2 := newImageStore(s.root)
	info, err := s2.Info("v")
	if err != nil || !info.Present || info.Epoch != 2 || info.SHA256 != fileSumOf(new) {
		t.Fatalf("after the crash: %+v %v", info, err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "data.img"))
	if string(got) != "wxyz" {
		t.Fatalf("live image = %q", got)
	}
	if old, err := os.ReadFile(filepath.Join(dir, "data.img.superseded-2")); err != nil || string(old) != "abcd" {
		t.Fatalf("the previous image was not kept: %q %v", old, err)
	}
	if _, err := os.Stat(filepath.Join(dir, installMeta)); err == nil {
		t.Fatal("the install intent was left behind")
	}
}

func TestACopyThatLostDataBehindItsSidecarResumesFromWhatIsOnDisk(t *testing.T) {
	s := newImageStore(t.TempDir())
	s.WriteChunk("v", 3, 200, 0, make([]byte, 100), false, 0)
	dir, _ := s.vmDir("v")
	if err := os.Truncate(filepath.Join(dir, "data.img.incoming"), 40); err != nil { // a crash lost the tail
		t.Fatal(err)
	}
	if got, _ := s.Received("v", 3, 200); got != 40 {
		t.Fatalf("Received = %d, want 40: the sidecar overstated what is durable", got)
	}
}

// ---- 6: home as target -----------------------------------------------------------
