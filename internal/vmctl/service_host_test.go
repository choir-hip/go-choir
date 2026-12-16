package vmctl

import (
	"context"
	"encoding/json"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Station S2b. The failure list (build plan, S2b line) and the review
// obligations, each a test below; written before service_host.go.
//
//   N1  a site starts a service home did not place: wrong id, mismatched body,
//       stale epoch, floor, replay: the shared cases and TestServiceRoutes*.
//   N2  an image not held starts nothing: the shared cases ("the release must
//       be held" ...) and TestRefusedStartTouchesNothing.
//   F   every row of I0.14, the F8 and crash-before-boot sequences: the shared
//       cases run against the REAL controller over signed HTTP.
//   O1  a manager error is a typed boot_failed, nothing reported started.
//   O2  recovery: the image step runs before BootVM; a changed size refuses.
//   O3  the status names the boot it looks at.
//   O4  a stop below the placement epoch is stale_epoch.
//   O5  reach is reach_not_supported, never a generic 500.
//   O6  re-adoption at controller start, reading the kind from the record.
//   O7  the budget under the lock, released on every failure path.
//   O8  home role and a computer's id are wrong_kind.

// The shared case table against the real controller: the same answers as the
// fake endpoint gives (TestFakeServiceEndpointAgainstTheSharedCases).
func TestRealControllerAgainstTheSharedCases(t *testing.T) {
	for _, c := range ServiceEndpointCases() {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			rig := newRealServiceRig(t, c.Tweak)
			for _, msg := range RunServiceEndpointCase(context.Background(), rig, c) {
				t.Error(msg)
			}
		})
	}
}

// The fake and the real controller agree on a random walk of the four calls
// and the world's faults: the same codes at every step, and the same status.
func TestFakeAndRealControllerAgreeOnARandomWalk(t *testing.T) {
	ctx := context.Background()
	for seed := int64(1); seed <= 12; seed++ {
		rng := rand.New(rand.NewSource(seed))
		fake := NewFakeServiceEndpoint(ServiceCaseSite())
		real := newRealServiceRig(t, nil)
		l := caseLaunch("probe", caseImageProbe, 1, 256, 1)
		var log []string
		for i := 0; i < 60; i++ {
			e, b := int64(1+rng.Intn(2)), int64(1+rng.Intn(4))
			var fe, re error
			var what string
			switch k := rng.Intn(9); k {
			case 0, 1:
				spec := sc.ServiceStartSpec{Launch: l, BootEpoch: b}
				what = "start"
				fe, re = fake.Start(ctx, e, spec), real.Start(ctx, e, spec)
			case 2, 3:
				spec := sc.ServiceStartSpec{Launch: l, BootEpoch: b + 1, Restart: true, ReplacesBootEpoch: b}
				what = "restart-start"
				fe, re = fake.Start(ctx, e, spec), real.Start(ctx, e, spec)
			case 4:
				what = "stop"
				fe, re = fake.Stop(ctx, "service:probe", e), real.Stop(ctx, "service:probe", e)
			case 5, 6:
				what = "restart"
				fe, re = fake.Restart(ctx, "service:probe", e, b), real.Restart(ctx, "service:probe", e, b)
			case 7:
				what = "crash"
				fake.Crash("probe")
				real.Crash("probe")
			default:
				what = "status"
				fs, ferr := fake.Status(ctx, "service:probe", e)
				rs, rerr := real.Status(ctx, "service:probe", e)
				fe, re = ferr, rerr
				if ferr == nil && rerr == nil && (fs.Running != rs.Running || fs.BootEpoch != rs.BootEpoch || fs.ObeyedEpoch != rs.ObeyedEpoch || fs.StoppedAt != rs.StoppedAt ||
					fs.Phase != rs.Phase || fs.RunningImage != rs.RunningImage || fs.LaunchDigest != rs.LaunchDigest || fs.Budget != rs.Budget || fs.StartedAtMove != rs.StartedAtMove) {
					t.Fatalf("seed %d step %d status differs:\nfake %+v\nreal %+v\nafter %v", seed, i, fs, rs, log)
				}
			}
			log = append(log, what)
			if sc.CodeOf(fe) != sc.CodeOf(re) {
				t.Fatalf("seed %d step %d %s e%d b%d: fake %q (%v), real %q (%v)\nafter %v", seed, i, what, e, b, sc.CodeOf(fe), fe, sc.CodeOf(re), re, log)
			}
		}
	}
}

// O1: a boot the manager refuses is a typed boot_failed, the record is kept
// stopped, nothing is reported running, and the reservation is released.
func TestManagerBootErrorIsATypedFailureAndNothingIsStarted(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	rig.FailNextBoot("probe")
	err := rig.Start(ctx, 1, svcSpec(1))
	if sc.CodeOf(err) != sc.CodeBootFailed || !sc.Applied(sc.CodeOf(err)) {
		t.Fatalf("a manager error = %v, want boot_failed", err)
	}
	st, err := rig.Status(ctx, "service:probe", 1)
	if err != nil || st.Running || st.Healthy || st.Phase != sc.PhaseStopped || st.RunningImage != "" || st.LaunchDigest != "" || st.Budget.MemMiBUsed != 0 {
		t.Fatalf("after a failed boot: %+v %v", st, err)
	}
	// The manager's own typed refusal (a stale reservation) is the same answer.
	rig.host.smu.Lock()
	rig.host.stored["probe"] = 50
	rig.host.smu.Unlock()
	if err := rig.Restart(ctx, "service:probe", 1, 1); err != nil {
		t.Fatal(err)
	}
	err = rig.Start(ctx, 1, sc.ServiceStartSpec{Launch: svcSpec(1).Launch, BootEpoch: 2, Restart: true, ReplacesBootEpoch: 1})
	if sc.CodeOf(err) != sc.CodeBootFailed {
		t.Fatalf("a manager refusal = %v, want boot_failed", err)
	}
	if st, _ := rig.Status(ctx, "service:probe", 1); st.Running || st.Phase != sc.PhaseStopped {
		t.Fatalf("%+v", st)
	}
}

// O2: every boot, recovery included, runs the image step before the launch; an
// image of another size refuses and leaves no record; a record never resizes.
func TestRecoveryRunsTheImageStepBeforeTheBootAndNeverResizes(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	if err := rig.Start(ctx, 1, svcSpec(1)); err != nil {
		t.Fatal(err)
	}
	if err := rig.Restart(ctx, "service:probe", 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := rig.Start(ctx, 1, sc.ServiceStartSpec{Launch: svcSpec(1).Launch, BootEpoch: 2, Restart: true, ReplacesBootEpoch: 1}); err != nil {
		t.Fatal(err)
	}
	ev := rig.host.eventsCopy()
	// first boot: create_image then boot; recovery boot: create_image then boot.
	var seq []string
	for _, e := range ev {
		if e == "create_image" || e == "boot" {
			seq = append(seq, e)
		}
	}
	if strings.Join(seq, ",") != "create_image,boot,create_image,boot" {
		t.Fatalf("image step order = %v", ev)
	}
	// A record changed by a different DiskGiB refuses (the record's size).
	if err := rig.Restart(ctx, "service:probe", 1, 2); err != nil {
		t.Fatal(err)
	}
	for _, gib := range []int{2, 3} {
		l := caseLaunch("probe", caseImageProbe, 1, 256, gib)
		err := rig.Start(ctx, 1, sc.ServiceStartSpec{Launch: l, BootEpoch: 3, Restart: true, ReplacesBootEpoch: 2})
		if sc.CodeOf(err) != sc.CodeDiskShrink {
			t.Fatalf("disk %d: %v, want disk_shrink", gib, err)
		}
	}
	// An image on disk with no record (the record was lost): the manager's step
	// refuses a different size, before any record or epoch.
	rig2 := newRealServiceRig(t, nil)
	rig2.host.images["probe"] = 2
	err := rig2.Start(ctx, 1, svcSpec(1))
	if sc.CodeOf(err) != sc.CodeDiskShrink {
		t.Fatalf("an image of another size with no record: %v", err)
	}
	st, _ := rig2.Status(ctx, "service:probe", 1)
	if st.Phase != sc.PhaseNone || st.ObeyedEpoch != 0 || len(rig2.host.boots) != 0 {
		t.Fatalf("the refusal left traces: %+v boots=%d", st, len(rig2.host.boots))
	}
}

// O3: the status names the boot it looks at.
func TestStatusNamesTheBootItLooksAt(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	spec := svcSpec(7)
	if err := rig.Start(ctx, 3, spec); err != nil {
		t.Fatal(err)
	}
	raw, err := rig.do("service_status", http.MethodGet, "/internal/site/service/status?name=probe", nil, "service:probe", 3)
	if err != nil {
		t.Fatal(err)
	}
	var flat map[string]any
	_ = json.Unmarshal(raw, &flat)
	if flat["kind"] != "service" || flat["running_image"] != caseImageProbe || flat["launch_digest"] != spec.Launch.Digest() || flat["boot_epoch"] != float64(7) ||
		flat["started_at_placement_epoch"] != float64(3) || flat["obeyed_epoch"] != float64(3) || flat["phase"] != "running" || flat["budget"] == nil || flat["ceiling_image"] != caseImageProbe {
		t.Fatalf("the status does not name the boot: %s", raw)
	}
	if _, ok := flat["running_release"]; ok {
		t.Fatalf("a service status carries a computer's release field: %s", raw)
	}
}

// O4 and O5: a stop below the epoch is stale_epoch (409); reach is a typed 400.
func TestStaleStopAndReachAreTyped(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	if err := rig.Start(ctx, 2, svcSpec(1)); err != nil {
		t.Fatal(err)
	}
	err := rig.Stop(ctx, "service:probe", 1)
	var r *sc.Refusal
	if sc.CodeOf(err) != sc.CodeStaleEpoch || !asRefusal(err, &r) || r.Status != http.StatusConflict {
		t.Fatalf("a stop below the placement epoch = %v", err)
	}
	if st, _ := rig.Status(ctx, "service:probe", 2); !st.Running || st.StoppedAt != 0 {
		t.Fatalf("a stale stop changed the service: %+v", st)
	}
	spec := svcSpec(1)
	spec.Launch.Reach.PublicUDP = []int{123}
	err = rig.Start(ctx, 2, spec)
	if sc.CodeOf(err) != sc.CodeReachNotSupported || !asRefusal(err, &r) || r.Status != http.StatusBadRequest {
		t.Fatalf("reach = %v, want a typed 400", err)
	}
}

// A refused start touches nothing: no record, no epoch, no image, no boot.
func TestRefusedStartTouchesNothing(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		mut  func(*realServiceRig, *sc.ServiceStartSpec)
		want string
	}{
		"release not held": {func(r *realServiceRig, s *sc.ServiceStartSpec) {
			r.SetCeilingImage("probe", caseImageMissing)
			s.Launch.ImageID = caseImageMissing
		}, sc.CodeReleaseMissing},
		"not a service": {func(r *realServiceRig, s *sc.ServiceStartSpec) {
			r.SetCeilingImage("probe", caseImageComputer)
			s.Launch.ImageID = caseImageComputer
		}, sc.CodeImageNotAService},
		"not current":  {func(r *realServiceRig, s *sc.ServiceStartSpec) { s.Launch.ImageID = caseImageProbe2 }, sc.CodeImageNotCurrent},
		"over ceiling": {func(r *realServiceRig, s *sc.ServiceStartSpec) { s.Launch.VCPU = 3 }, sc.CodeServiceCeilingExceeded},
		"undeclared":   {func(r *realServiceRig, s *sc.ServiceStartSpec) { s.Launch.Name = "ghost" }, sc.CodeServiceNotDeclared},
	} {
		rig := newRealServiceRig(t, nil)
		spec := svcSpec(1)
		c.mut(rig, &spec)
		id, _ := sc.ServiceID(spec.Launch.Name) // the id names the body's service, so the call reaches the ceiling
		if err := rig.StartWithID(ctx, id, 1, spec); sc.CodeOf(err) != c.want {
			t.Fatalf("%s: %v, want %s", name, err, c.want)
		}
		rig.ctl.hc.mu.Lock()
		n, ep, bound := len(rig.ctl.hc.st.VMs), len(rig.ctl.hc.st.Epochs), len(rig.ctl.hc.st.Bound)
		rig.ctl.hc.mu.Unlock()
		if n != 0 || ep != 0 || bound != 0 || len(rig.host.images) != 0 || len(rig.host.boots) != 0 {
			t.Errorf("%s: left records=%d epochs=%d bound=%d images=%d boots=%d", name, n, ep, bound, len(rig.host.images), len(rig.host.boots))
		}
	}
}

// O6 and N9: a controller restart keeps the record; a consistent running
// service is re-adopted reading the kind from the record; an unproven
// `starting` record is left alone and killed by nothing but a signed stop.
func TestControllerRestartReadoptsAndLeavesTheUnprovenAlone(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	if err := rig.Start(ctx, 1, svcSpec(1)); err != nil {
		t.Fatal(err)
	}
	spec2 := sc.ServiceStartSpec{Launch: caseLaunch("second", caseImageSecond, 1, 256, 1), BootEpoch: 1}
	rig.DieMidStart(ctx, 1, spec2) // second: record starting, died
	// The controller restarts: the manager of the new process tracks nothing, the
	// firecracker of probe survived, and a stray process of second runs.
	host := newSvcFakeHost()
	for k, v := range rig.host.releases {
		host.releases[k] = v
	}
	host.images = rig.host.images
	host.alive["probe"] = true
	host.alive["second"] = true
	rig.build(host)
	lines := rig.ctl.Reconcile()
	ev := host.eventsCopy()
	reattach := 0
	for _, e := range ev {
		if e == "reattach" {
			reattach++
		}
		if e == "stop" || e == "reap" {
			t.Fatalf("Reconcile killed something: %v", ev)
		}
	}
	if reattach != 1 {
		t.Fatalf("re-adopted %d services (%v), want probe only; lines %v", reattach, ev, lines)
	}
	if st, err := rig.Status(ctx, "service:probe", 1); err != nil || !st.Running || st.Phase != sc.PhaseRunning {
		t.Fatalf("probe after restart: %+v %v", st, err)
	}
	// The same start repeats as success with no second boot.
	if err := rig.Start(ctx, 1, svcSpec(1)); err != nil || len(host.boots) != 0 {
		t.Fatalf("the idempotent repeat after a restart: %v boots=%d", err, len(host.boots))
	}
	// second: starting + a live untracked process: starting, never success, and
	// nothing was killed by Reconcile or by these refusals.
	if err := rig.Start(ctx, 1, spec2); sc.CodeOf(err) != sc.CodeStarting {
		t.Fatalf("an unproven starting record: %v", err)
	}
	for _, e := range host.eventsCopy() {
		if e == "stop" || e == "reap" || e == "boot" {
			t.Fatalf("a refusal killed or booted: %v", host.eventsCopy())
		}
	}
	// Only a signed restart ends it.
	if err := rig.Restart(ctx, "service:second", 1, 1); err != nil {
		t.Fatal(err)
	}
	if down, _ := host.ServiceProvenDown("second"); !down {
		t.Fatal("the signed restart did not stop it")
	}
	// The kind is read from the record: a state file with a service record and no
	// launch is left alone and refused.
	rig.ctl.hc.mu.Lock()
	rig.ctl.hc.st.VMs["service-probe"].Service = nil
	rig.ctl.hc.mu.Unlock()
	if err := rig.Start(ctx, 1, svcSpec(1)); sc.CodeOf(err) != sc.CodeWrongKind {
		t.Fatalf("a record that describes no launch: %v", err)
	}
}

// O7: the budget is read and reserved under one lock: two concurrent starts
// that together exceed it, exactly one passes, and every failure path releases.
func TestConcurrentStartsExceedingTheBudgetExactlyOnePasses(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	// 512 MiB each: 576 charged each, 1152 > 1024 together.
	a := sc.ServiceStartSpec{Launch: caseLaunch("probe", caseImageProbe, 1, 512, 1), BootEpoch: 1}
	b := sc.ServiceStartSpec{Launch: caseLaunch("second", caseImageSecond, 1, 512, 1), BootEpoch: 1}
	inImage := make(chan string, 2)
	release := make(chan struct{})
	rig.host.onImage = func(name string) {
		inImage <- name
		<-release // the first start sits past admission, before its record
	}
	var wg sync.WaitGroup
	errs := map[string]error{}
	var mu sync.Mutex
	run := func(name string, spec sc.ServiceStartSpec) {
		defer wg.Done()
		err := rig.Start(ctx, 1, spec)
		mu.Lock()
		errs[name] = err
		mu.Unlock()
	}
	wg.Add(2)
	go run("probe", a)
	first := <-inImage
	go run("second", b)
	// The other start is refused while the first holds its reservation.
	deadline := time.After(10 * time.Second)
	for {
		mu.Lock()
		n := len(errs)
		mu.Unlock()
		if n == 1 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("the second start did not return")
		case <-time.After(5 * time.Millisecond):
		}
	}
	close(release)
	wg.Wait()
	passed, refused := 0, 0
	for name, err := range errs {
		switch {
		case err == nil:
			passed++
			if name != first {
				t.Errorf("%s passed, the one past admission was %s", name, first)
			}
		case sc.CodeOf(err) == sc.CodeServiceBudget:
			refused++
		default:
			t.Errorf("%s: %v", name, err)
		}
	}
	if passed != 1 || refused != 1 {
		t.Fatalf("passed %d refused %d: %v", passed, refused, errs)
	}
}

func TestEveryFailurePathReleasesTheReservation(t *testing.T) {
	ctx := context.Background()
	big := func(name, img string) sc.ServiceStartSpec {
		return sc.ServiceStartSpec{Launch: caseLaunch(name, img, 1, 512, 1), BootEpoch: 1}
	}
	paths := map[string]struct {
		arm  func(r *realServiceRig)
		code string
	}{
		"image": {func(r *realServiceRig) { r.FailNextImageCreate("probe") }, sc.CodeImageCreateFailed},
		"jailer": {func(r *realServiceRig) {
			r.host.smu.Lock()
			r.host.jailer = true
			r.host.smu.Unlock()
		}, sc.CodeJailerRequired},
		"boot (including the OOM score, which is the manager's)": {func(r *realServiceRig) { r.FailNextBoot("probe") }, sc.CodeBootFailed},
		"starting-record save": {func(r *realServiceRig) {
			calls := 0
			r.ctl.hc.cfg.StateFile = func() string {
				calls++
				if calls > 0 { // the first save is the starting record's, and it fails
					return filepath.Join(r.dir, "missing", "x", "state.json")
				}
				return r.state
			}
		}, ""},
	}
	for name, p := range paths {
		rig := newRealServiceRig(t, nil)
		p.arm(rig)
		err := rig.Start(ctx, 1, big("probe", caseImageProbe))
		if err == nil || (p.code != "" && sc.CodeOf(err) != p.code) {
			t.Fatalf("%s: %v, want %q", name, err, p.code)
		}
		rig.ctl.hc.cfg.StateFile = func() string { return rig.state }
		if name == "starting-record save" {
			rig.ctl.hc.mu.Lock()
			if rig.ctl.hc.st.VMs["service-probe"] != nil || rig.ctl.hc.st.Epochs["service:probe"] != 0 {
				t.Errorf("a record save that failed left a record or an epoch")
			}
			rig.ctl.hc.mu.Unlock()
		}
		rig.ctl.hc.mu.Lock()
		pending := len(rig.ctl.hc.svcPending)
		rig.ctl.hc.mu.Unlock()
		if pending != 0 {
			t.Errorf("%s: %d reservations left", name, pending)
		}
		rig.host.smu.Lock()
		rig.host.jailer = false
		rig.host.smu.Unlock()
		// The reservation is gone: a 512 MiB service fits beside nothing at all.
		if err := rig.Start(ctx, 1, big("second", caseImageSecond)); err != nil {
			t.Errorf("%s: the budget is still held: %v", name, err)
		}
	}
	// The terminal save fails: the VM is stopped, the record is stopped, nothing is charged.
	rig := newRealServiceRig(t, nil)
	calls := 0
	rig.ctl.hc.cfg.StateFile = func() string {
		calls++
		if calls > 1 { // the starting record's save holds; every terminal save fails
			return filepath.Join(rig.dir, "missing", "x", "state.json")
		}
		return rig.state
	}
	err := rig.Start(ctx, 1, big("probe", caseImageProbe))
	if sc.CodeOf(err) != sc.CodeBootFailed {
		t.Fatalf("terminal save: %v", err)
	}
	if down, _ := rig.host.ServiceProvenDown("probe"); !down {
		t.Fatal("a VM the host could not record was left running")
	}
	rig.ctl.hc.cfg.StateFile = func() string { return rig.state }
	if st, _ := rig.Status(ctx, "service:probe", 1); st.Running || st.Phase != sc.PhaseStopped || st.Budget.MemMiBUsed != 0 {
		t.Fatalf("%+v", st)
	}
}

// O8 (updated for S5b): a home-role controller serves services cleanly; a
// controller with no role set and computer IDs are still wrong_kind.
func TestHomeRoleAndComputerIDsAreWrongKind(t *testing.T) {
	rig := newRealServiceRig(t, func(c *FakeServiceSite) { c.Home = true })
	h := rig.ctl.hc
	if err := h.StartService(svcSpec(1), svcInstr("probe", 1)); err != nil {
		t.Fatalf("a home-role controller must start a service (S5b): %v", err)
	}
	if st, err := h.StatusService("probe", svcInstr("probe", 1)); err != nil || !st.Running {
		t.Fatalf("home status: %+v %v", st, err)
	}
	if err := h.StopService("probe", svcInstr("probe", 1)); err != nil {
		t.Fatalf("home stop: %v", err)
	}
	// A controller with no role set refuses service calls.
	hc, _ := newHostController(HostConfig{Label: "home", StateDir: t.TempDir(), StateFile: func() string { return "" }, Host: func() SiteHost { return newSvcFakeHost() }})
	if sc.CodeOf(hc.StartService(svcSpec(1), svcInstr("probe", 1))) != sc.CodeWrongKind {
		t.Fatal("a controller with no role started a service")
	}
	site := newRealServiceRig(t, nil)
	for _, err := range []error{
		site.ctl.hc.StopService("probe", SiteInstruction{ComputerID: "computer-1", PlacementEpoch: 1}),
		site.ctl.hc.RestartService("probe", 1, SiteInstruction{ComputerID: "computer-1", PlacementEpoch: 1}),
		site.ctl.hc.StartService(svcSpec(1), SiteInstruction{ComputerID: "computer-1", PlacementEpoch: 1}),
	} {
		if sc.CodeOf(err) != sc.CodeWrongKind {
			t.Errorf("a computer's id: %v", err)
		}
	}
	if _, err := site.ctl.hc.StatusService("probe", SiteInstruction{ComputerID: "computer-1", PlacementEpoch: 1}); sc.CodeOf(err) != sc.CodeWrongKind {
		t.Errorf("status of a computer's id: %v", err)
	}
	// A host with no service launch path answers wrong_kind, never a panic, and
	// only to a request that is otherwise current (the epoch comes first).
	plain, _ := newHostController(HostConfig{Label: "x", StateDir: t.TempDir(), StateFile: func() string { return "" }, Host: func() SiteHost { return newFakeSiteHost() }, Role: SiteRoleSite})
	if sc.CodeOf(plain.StopService("probe", svcInstr("probe", 1))) != sc.CodeWrongKind {
		t.Fatal("a host without the service seam served a stop")
	}
	if sc.CodeOf(plain.StopService("probe", svcInstr("probe", 0))) != sc.CodeInvalidLaunch {
		t.Fatal("the epoch check must come before the host seam")
	}
}

// The ceiling file is read at every request: a deploy that rewrites it takes
// effect without a restart, and a ceiling that is gone starts nothing.
func TestCeilingIsReadAtEveryRequest(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	rig.cmu.Lock()
	saved := rig.ceiling
	rig.ceiling = nil
	rig.cmu.Unlock()
	if err := rig.Start(ctx, 1, svcSpec(1)); sc.CodeOf(err) != sc.CodeServiceNotDeclared {
		t.Fatalf("no ceiling: %v", err)
	}
	rig.cmu.Lock()
	rig.ceiling = saved
	rig.cmu.Unlock()
	if err := rig.Start(ctx, 1, svcSpec(1)); err != nil {
		t.Fatalf("with the ceiling back: %v", err)
	}
}

// The routes: a body with an unknown field is invalid_launch, an unsigned call
// is 401, and the state file carries the service record across a restart.
func TestServiceRoutesDecodeStrictlyAndKeepTheRecord(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	_, err := rig.do("service_stop", http.MethodPost, "/internal/site/service/stop", []byte(`{"name":"probe","extra":1}`), "service:probe", 1)
	if sc.CodeOf(err) != sc.CodeInvalidLaunch {
		t.Fatalf("unknown field: %v", err)
	}
	if err := rig.Start(ctx, 1, svcSpec(1)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(rig.state)
	if err != nil || !strings.Contains(string(raw), `"service-probe"`) || !strings.Contains(string(raw), `"kind": "service"`) && !strings.Contains(string(raw), `"kind":"service"`) {
		t.Fatalf("the state file lacks the service record: %v %s", err, raw)
	}
	resp, err := http.Post(rig.srv.URL+"/internal/site/service/start", "application/json", strings.NewReader("{}"))
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unsigned: %v %v", resp, err)
	}
}

// B1: `stopped` is written only after the process is proven down. A boot that
// errors AFTER a process exists is stopped and then recorded stopped; if the
// stop cannot be proven the record stays `starting` and the answer is `starting`.
func TestBootErrorWithALiveProcessIsNeverRecordedStoppedUnproven(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	rig.host.failBootAlive["probe"] = true
	err := rig.Start(ctx, 1, svcSpec(1))
	if sc.CodeOf(err) != sc.CodeBootFailed {
		t.Fatalf("a boot error with a live process, stoppable: %v", err)
	}
	if down, _ := rig.host.ServiceProvenDown("probe"); !down {
		t.Fatal("the process the failed boot left was not stopped")
	}
	if st, _ := rig.Status(ctx, "service:probe", 1); st.Phase != sc.PhaseStopped || st.Running {
		t.Fatalf("%+v", st)
	}

	// The same, and the stop cannot be proven.
	rig = newRealServiceRig(t, nil)
	rig.host.failBootAlive["probe"] = true
	rig.FailNextStop("probe")
	err = rig.Start(ctx, 1, svcSpec(1))
	if sc.CodeOf(err) != sc.CodeStarting {
		t.Fatalf("an unproven failed boot = %v, want starting", err)
	}
	st, _ := rig.Status(ctx, "service:probe", 1)
	if st.Phase != sc.PhaseStarting || st.Running || st.Budget.MemMiBUsed == 0 {
		t.Fatalf("the unproven record must stay starting and charged: %+v", st)
	}
	if err := rig.Start(ctx, 1, svcSpec(1)); sc.CodeOf(err) != sc.CodeStarting {
		t.Fatalf("the retry: %v", err)
	}
	// Recovery is the documented one: service_restart stops it, then start{Restart}.
	if err := rig.Restart(ctx, "service:probe", 1, 1); err != nil {
		t.Fatalf("service_restart of the unproven record: %v", err)
	}
	if down, _ := rig.host.ServiceProvenDown("probe"); !down {
		t.Fatal("the restart did not stop it")
	}
	if err := rig.Start(ctx, 1, sc.ServiceStartSpec{Launch: svcSpec(1).Launch, BootEpoch: 2, Restart: true, ReplacesBootEpoch: 1}); err != nil {
		t.Fatal(err)
	}
}

// B1: the terminal save fails and the stop cannot be proven: the record is not
// stopped, in memory or on disk, and a later save does not make it so.
func TestUnsavableRunningRecordWithAnUnprovenStopStaysStarting(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	calls := 0
	rig.ctl.hc.cfg.StateFile = func() string {
		calls++
		if calls > 1 { // the starting record's save holds; every terminal save fails
			return filepath.Join(rig.dir, "missing", "x", "state.json")
		}
		return rig.state
	}
	rig.FailNextStop("probe")
	err := rig.Start(ctx, 1, svcSpec(1))
	if sc.CodeOf(err) != sc.CodeStarting {
		t.Fatalf("= %v, want starting", err)
	}
	rig.ctl.hc.cfg.StateFile = func() string { return rig.state }
	rig.ctl.hc.mu.Lock()
	phase := rig.ctl.hc.st.VMs["service-probe"].Phase
	if err := rig.ctl.hc.saveLocked(); err != nil { // any later save carries the whole state
		t.Fatal(err)
	}
	rig.ctl.hc.mu.Unlock()
	var saved siteState
	if err := readJSON(rig.state, &saved); err != nil {
		t.Fatal(err)
	}
	if phase != sc.PhaseStarting || saved.VMs["service-probe"].Phase != sc.PhaseStarting {
		t.Fatalf("memory %q, disk %q: want starting in both", phase, saved.VMs["service-probe"].Phase)
	}
	if down, _ := rig.host.ServiceProvenDown("probe"); down {
		t.Fatal("the test needs the process alive")
	}
}

// B3: a restart of a record already down only writes the record (no stop is
// asked of the manager); a restart of a live one stops it before it writes.
func TestRestartWritesStoppedOnlyAfterTheProof(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	if err := rig.Start(ctx, 1, svcSpec(1)); err != nil {
		t.Fatal(err)
	}
	rig.Crash("probe")
	n := len(rig.host.eventsCopy())
	if err := rig.Restart(ctx, "service:probe", 1, 1); err != nil {
		t.Fatal(err)
	}
	for _, e := range rig.host.eventsCopy()[n:] {
		if e == "stop" || e == "reap" {
			t.Fatalf("a restart of a record that is down stopped something: %v", rig.host.eventsCopy())
		}
	}
	// A live one whose stop cannot be proven stays running.
	rig = newRealServiceRig(t, nil)
	if err := rig.Start(ctx, 1, svcSpec(1)); err != nil {
		t.Fatal(err)
	}
	rig.FailNextStop("probe")
	if err := rig.Restart(ctx, "service:probe", 1, 1); sc.CodeOf(err) != sc.CodeNotProvenDown {
		t.Fatalf("%v", err)
	}
	if st, _ := rig.Status(ctx, "service:probe", 1); st.Phase != sc.PhaseRunning || !st.Running {
		t.Fatalf("an unproven stop changed the record: %+v", st)
	}
}

// N1, N2 (updated for S5b): Reconcile on a home-role controller re-adopts a
// consistent running service record cleanly (never reaps); a service-prefixed
// record with no kind (or another) is left alone, never handed to the computer path.
func TestReconcileRoleAndTheKindlessServiceRecord(t *testing.T) {
	write := func(dir, state string, vms map[string]*siteVMRecord) {
		raw, _ := json.Marshal(siteState{Epochs: map[string]int64{}, StopFloor: map[string]int64{}, Bound: map[string]string{}, VMs: vms})
		if err := os.WriteFile(state, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	good := &siteVMRecord{ComputerID: "service:probe", VMID: "service-probe", Kind: sc.KindService, PlacementEpoch: 1, BootEpoch: 1, Phase: sc.PhaseRunning, HostURL: "http://10.0.0.9:8085",
		Service: &siteServiceState{Launch: svcSpec(1).Launch, Digest: svcSpec(1).Launch.Digest(), StartedAt: 1}}
	// Home role re-adopts a consistent running service record and never reaps it.
	{
		rig := newRealServiceRig(t, func(c *FakeServiceSite) { c.Home = true })
		write(rig.dir, rig.state, map[string]*siteVMRecord{"service-probe": good})
		host := newSvcFakeHost()
		host.alive["probe"] = true
		host.orphans["service-probe"] = true
		rig.build(host)
		rig.ctl.Reconcile()
		if len(host.reaped) != 0 {
			t.Errorf("home role: reaped %v", host.reaped)
		}
		if evs := host.eventsCopy(); len(evs) != 1 || evs[0] != "reattach" {
			t.Errorf("home role: expected re-adoption of service-probe, got events=%v reattach=%v", evs, host.reattach)
		}
	}
	for name, recs := range map[string]map[string]*siteVMRecord{
		"kindless":      {"service-probe": {ComputerID: "service:probe", VMID: "service-probe", PlacementEpoch: 1, BootEpoch: 1, Phase: sc.PhaseRunning, HostURL: "http://10.0.0.9:8085"}},
		"computer kind": {"service-probe": {ComputerID: "c1", VMID: "service-probe", Kind: "computer", PlacementEpoch: 1, BootEpoch: 1, Phase: sc.PhaseRunning, HostURL: "http://10.0.0.9:8085"}},
		"unknown kind":  {"service-probe": {ComputerID: "service:probe", VMID: "service-probe", Kind: "robot", PlacementEpoch: 1, BootEpoch: 1, Phase: sc.PhaseRunning, HostURL: "http://10.0.0.9:8085"}},
	} {
		rig := newRealServiceRig(t, nil)
		write(rig.dir, rig.state, recs)
		host := newSvcFakeHost()
		host.alive["probe"] = true
		host.orphans["service-probe"] = true
		rig.build(host)
		rig.ctl.Reconcile()
		for _, e := range append(host.eventsCopy(), host.reattach...) {
			if e == "reattach" || e == "stop" || e == "reap" || e == "service-probe" {
				t.Errorf("%s: Reconcile acted on the service record: %v %v", name, host.eventsCopy(), host.reattach)
			}
		}
		if len(host.reaped) != 0 {
			t.Errorf("%s: reaped %v", name, host.reaped)
		}
		if live, _ := host.LiveVMs(); len(live["service-probe"]) == 0 {
			t.Errorf("%s: the fake's process table does not show the service, so the computer loop was not exercised", name)
		}
	}
}

// N5: the site constructor's role is explicit.
func TestSiteControllerRoleIsExplicit(t *testing.T) {
	cfg := SiteConfig{SiteID: "node-a", StateDir: t.TempDir(), Host: newFakeSiteHost()}
	ctl, err := NewSiteController(cfg)
	if err != nil || ctl.hc.cfg.Role != SiteRoleSite {
		t.Fatalf("an unset role: %v %q", err, ctl.hc.cfg.Role)
	}
	cfg.Role = "bogus"
	if _, err := NewSiteController(cfg); err == nil {
		t.Fatal("a role that is neither site nor home was accepted")
	}
}

// N6: the free disk is measured where the service's image lives.
func TestFreeDiskIsMeasuredWhereTheServiceLives(t *testing.T) {
	rig := newRealServiceRig(t, nil)
	var got []string
	rig.ctl.hc.cfg.FreeDisk = func(p string) (uint64, error) { got = append(got, p); return 100 << 30, nil }
	rig.ctl.hc.freeDiskGiB("service-probe")
	if err := os.MkdirAll(filepath.Join(rig.dir, "service-probe"), 0o750); err != nil {
		t.Fatal(err)
	}
	rig.ctl.hc.freeDiskGiB("service-probe")
	if len(got) != 2 || got[0] != rig.dir || got[1] != filepath.Join(rig.dir, "service-probe") {
		t.Fatalf("measured %v", got)
	}
}

// A failed image step leaves nothing bound.
func TestFailedImageStepBindsNothing(t *testing.T) {
	rig := newRealServiceRig(t, nil)
	rig.FailNextImageCreate("probe")
	if err := rig.Start(context.Background(), 1, svcSpec(1)); sc.CodeOf(err) != sc.CodeImageCreateFailed {
		t.Fatal(err)
	}
	rig.ctl.hc.mu.Lock()
	defer rig.ctl.hc.mu.Unlock()
	if len(rig.ctl.hc.st.Bound) != 0 {
		t.Fatalf("bound %v", rig.ctl.hc.st.Bound)
	}
}

// B4: the epoch is judged again once the per-service lock is held. A start that
// passed admission at epoch 3 and is held in its pre-effect release check loses
// to a restart at epoch 5; when released it is stale_epoch: no boot, the record
// is the restart's.
func TestStartBehindARestartThatFinishedWhileItWaitedIsStale(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	if err := rig.Start(ctx, 1, svcSpec(1)); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	rig.host.onRelease = func(string) { close(entered); <-release }
	done := make(chan error, 1)
	go func() {
		done <- rig.Start(ctx, 3, sc.ServiceStartSpec{Launch: svcSpec(1).Launch, BootEpoch: 2, Restart: true, ReplacesBootEpoch: 1})
	}()
	<-entered
	rig.host.onRelease = nil
	if err := rig.Restart(ctx, "service:probe", 5, 1); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; sc.CodeOf(err) != sc.CodeStaleEpoch {
		t.Fatalf("the start behind a finished restart = %v, want stale_epoch", err)
	}
	if len(rig.host.boots) != 1 {
		t.Fatalf("boots %d: the stale start booted", len(rig.host.boots))
	}
	rig.ctl.hc.mu.Lock()
	rec, obeyed := *rig.ctl.hc.st.VMs["service-probe"], rig.ctl.hc.st.Epochs["service:probe"]
	rig.ctl.hc.mu.Unlock()
	if rec.PlacementEpoch != 5 || rec.Phase != sc.PhaseStopped || rec.BootEpoch != 1 || obeyed != 5 {
		t.Fatalf("the record is not the restart's: %+v obeyed %d", rec, obeyed)
	}
}

// B4 for stop and restart: the window between admission and the lock, opened by
// a test hook.
func TestStopAndRestartBehindAnInstructionThatFinishedAreStale(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		op       string
		behind   func(r *realServiceRig) error // the stale one, epoch 3
		ahead    func(r *realServiceRig) error // runs to completion meanwhile, epoch 5
		wantRec  string
		wantFlr  int64
		wantLive bool
	}{
		{"service_stop", func(r *realServiceRig) error { return r.Stop(ctx, "service:probe", 3) },
			func(r *realServiceRig) error { return r.Restart(ctx, "service:probe", 5, 1) }, sc.PhaseStopped, 0, false},
		{"service_restart", func(r *realServiceRig) error { return r.Restart(ctx, "service:probe", 3, 1) },
			func(r *realServiceRig) error { return r.Stop(ctx, "service:probe", 5) }, sc.PhaseStopped, 5, false},
	} {
		rig := newRealServiceRig(t, nil)
		if err := rig.Start(ctx, 1, svcSpec(1)); err != nil {
			t.Fatal(err)
		}
		fired := false
		var aheadErr error
		serviceTestHookAfterAdmit = func(op string) {
			if op != c.op || fired {
				return
			}
			fired = true
			aheadErr = c.ahead(rig)
		}
		err := c.behind(rig)
		serviceTestHookAfterAdmit = nil
		if aheadErr != nil || !fired {
			t.Fatalf("%s: the instruction ahead: %v fired=%v", c.op, aheadErr, fired)
		}
		if sc.CodeOf(err) != sc.CodeStaleEpoch {
			t.Fatalf("%s behind a finished instruction = %v, want stale_epoch", c.op, err)
		}
		st, _ := rig.Status(ctx, "service:probe", 5)
		if st.Phase != c.wantRec || st.StoppedAt != c.wantFlr || st.ObeyedEpoch != 5 || st.Running {
			t.Fatalf("%s: %+v", c.op, st)
		}
	}
}

// The stopped record of an existing service is charged when it boots again.
func TestRebootOfAStoppedRecordIsChargedToTheBudget(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	big := func(name, img string, b int64, restart bool, repl int64) sc.ServiceStartSpec {
		return sc.ServiceStartSpec{Launch: caseLaunch(name, img, 1, 512, 1), BootEpoch: b, Restart: restart, ReplacesBootEpoch: repl}
	}
	if err := rig.Start(ctx, 1, big("probe", caseImageProbe, 1, false, 0)); err != nil {
		t.Fatal(err)
	}
	if err := rig.Restart(ctx, "service:probe", 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := rig.Start(ctx, 1, big("second", caseImageSecond, 1, false, 0)); err != nil { // the stopped one holds no memory
		t.Fatal(err)
	}
	err := rig.Start(ctx, 1, big("probe", caseImageProbe, 2, true, 1))
	if sc.CodeOf(err) != sc.CodeServiceBudget {
		t.Fatalf("a reboot beside a running 512 MiB service = %v, want service_budget", err)
	}
	if st, _ := rig.Status(ctx, "service:probe", 1); st.Phase != sc.PhaseStopped {
		t.Fatalf("a refused reboot changed the record: %+v", st)
	}
}

// A config with no FreeDisk gets the real one and does not panic on a start.
func TestSiteControllerWithoutFreeDiskDoesNotPanic(t *testing.T) {
	rig := newRealServiceRig(t, nil)
	host := rig.host
	ctl, err := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: t.TempDir(), Host: host, ServiceCeiling: rig.ceilingCopy})
	if err != nil {
		t.Fatal(err)
	}
	err = ctl.hc.StartService(svcSpec(1), svcInstr("probe", 1))
	if err != nil && sc.CodeOf(err) != sc.CodeServiceBudget {
		t.Fatalf("%v", err)
	}
}

// A null record, and a record whose digest is not its launch's, in the state
// file are left alone and logged: no panic.
func TestReconcileLeavesNullAndDigestMismatchedRecordsAlone(t *testing.T) {
	rig := newRealServiceRig(t, nil)
	bad := &siteVMRecord{ComputerID: "service:probe", VMID: "service-probe", Kind: sc.KindService, PlacementEpoch: 1, BootEpoch: 1, Phase: sc.PhaseRunning, HostURL: "http://10.0.0.9:8085",
		Service: &siteServiceState{Launch: svcSpec(1).Launch, Digest: strings.Repeat("0", 64), StartedAt: 1}}
	raw := `{"epochs":{},"stop_floor":{},"bound":{},"vms":{"service-ghost":null,"service-probe":` + svcJSON(t, bad) + `}}`
	if err := os.WriteFile(rig.state, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	host := newSvcFakeHost()
	host.alive["probe"] = true
	rig.build(host)
	lines := strings.Join(rig.ctl.Reconcile(), "\n")
	if !strings.Contains(lines, "service-ghost") || !strings.Contains(lines, "service-probe") {
		t.Fatalf("what was left alone is not said: %q", lines)
	}
	for _, e := range host.eventsCopy() {
		if e == "reattach" || e == "stop" || e == "reap" {
			t.Fatalf("acted on a bad record: %v", host.eventsCopy())
		}
	}
}

func svcJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A null record in the state file: skipped in every scan and ledger (logged
// once), refused where it is the targeted id, and the file is never rewritten
// by a refusal.
func TestNullRecordsInTheStateFile(t *testing.T) {
	ctx := context.Background()
	write := func(r *realServiceRig, vms string) {
		raw := `{"epochs":{},"stop_floor":{},"bound":{},"vms":` + vms + `}`
		if err := os.WriteFile(r.state, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		host := newSvcFakeHost()
		for k, v := range r.host.releases {
			host.releases[k] = v
		}
		r.build(host)
	}
	// A null computer record elsewhere: status and start both work, and the
	// ledger skips it.
	rig := newRealServiceRig(t, nil)
	write(rig, `{"vm1":null}`)
	if st, err := rig.Status(ctx, "service:probe", 1); err != nil || st.Phase != sc.PhaseNone {
		t.Fatalf("status beside a null computer record: %+v %v", st, err)
	}
	if err := rig.Start(ctx, 1, svcSpec(1)); err != nil {
		t.Fatalf("start beside a null computer record: %v", err)
	}
	if st, err := rig.Status(ctx, "service:probe", 1); err != nil || !st.Running {
		t.Fatalf("%+v %v", st, err)
	}
	rig.ctl.Reconcile() // must not panic either

	// A null record at the targeted service id: every call is refused wrong_kind,
	// nothing is booted or created, the file is byte for byte unchanged.
	rig = newRealServiceRig(t, nil)
	write(rig, `{"service-probe":null}`)
	before, _ := os.ReadFile(rig.state)
	for name, err := range map[string]error{
		"start":   rig.Start(ctx, 1, svcSpec(1)),
		"stop":    rig.Stop(ctx, "service:probe", 1),
		"restart": rig.Restart(ctx, "service:probe", 1, 1),
		"status":  func() error { _, e := rig.Status(ctx, "service:probe", 1); return e }(),
	} {
		if sc.CodeOf(err) != sc.CodeWrongKind {
			t.Errorf("%s over a null record = %v, want wrong_kind", name, err)
		}
	}
	after, _ := os.ReadFile(rig.state)
	if string(before) != string(after) || len(rig.host.boots) != 0 || len(rig.host.images) != 0 {
		t.Fatalf("a refusal changed something: boots=%d images=%d\n%s\n%s", len(rig.host.boots), len(rig.host.images), before, after)
	}
	if v, present := rig.ctl.hc.st.VMs["service-probe"]; !present || v != nil {
		t.Fatal("the null record was overwritten")
	}
	// Another service is unaffected.
	if err := rig.Start(ctx, 1, sc.ServiceStartSpec{Launch: caseLaunch("second", caseImageSecond, 1, 256, 1), BootEpoch: 1}); err != nil {
		t.Fatalf("a null record elsewhere stopped another service: %v", err)
	}
}

// A refusal persists nothing: a stop that cannot be proven leaves no binding,
// and a stop or restart that is applied binds in the same save.
func TestBindingIsPersistedOnlyWithTheAppliedInstruction(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	if err := rig.Start(ctx, 1, svcSpec(1)); err != nil {
		t.Fatal(err)
	}
	// Forget the binding (as a state file written before it would), then a stop
	// that cannot be proven must not write it.
	rig.ctl.hc.mu.Lock()
	delete(rig.ctl.hc.st.Bound, "service-probe")
	rig.ctl.hc.mu.Unlock()
	rig.FailNextStop("probe")
	if err := rig.Stop(ctx, "service:probe", 2); sc.CodeOf(err) != sc.CodeNotProvenDown {
		t.Fatal(err)
	}
	rig.ctl.hc.mu.Lock()
	n := len(rig.ctl.hc.st.Bound)
	rig.ctl.hc.mu.Unlock()
	if n != 0 {
		t.Fatalf("a refused stop bound the VM id")
	}
	if err := rig.Stop(ctx, "service:probe", 2); err != nil {
		t.Fatal(err)
	}
	var saved siteState
	if err := readJSON(rig.state, &saved); err != nil || saved.Bound["service-probe"] != "service:probe" {
		t.Fatalf("the applied stop did not persist the binding: %v %v", err, saved.Bound)
	}
}
