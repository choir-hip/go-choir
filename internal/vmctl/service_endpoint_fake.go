package vmctl

import (
	"context"
	"fmt"
	"sort"
	"sync"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// FAKE. FakeServiceEndpoint is a test double for the stations that code
// against the service contract in parallel (S2b, S5a1, S5a2, S6). It is NOT a
// site, is never wired into a running program, and has no state on disk. It
// obeys the state machine of I0.14 by calling servicecontract.Decide, the same
// table the real HostController must use, plus the checks that come before it
// (ceiling, release, stale epoch) and after it (disk_shrink, budget). S2b
// asserts the real controller gives the same answers as this fake on
// ServiceEndpointCases; where the two differ, that is a defect in one of them.

// FakeServiceImage is what the fake site holds in its service release
// directory for one release id: whether it has a service.json, and for whom.
type FakeServiceImage struct {
	IsService   bool   // has service.json
	ServiceName string // its "name"
}

// FakeServiceSite configures the fake.
type FakeServiceSite struct {
	ID string
	// Home: a controller on the home role refuses every service call
	// (wrong_kind) until S5b (I0.7 rule 9).
	Home bool
	// Ceiling is the site's own ceiling file; nil declares nothing.
	Ceiling *sc.ServiceCeilingFile
	// Images maps a release id to what the site holds; absent is release_missing.
	Images map[string]FakeServiceImage
	// FreeDiskGiB and MemAvailableMiB are what the host reads.
	FreeDiskGiB     int
	MemAvailableMiB int
	// JailerMissing: the jailer is off, unprepared or the VM slice is missing.
	JailerMissing bool
	// SecretsHeld is the secret files the site holds, as "<service>/<name>"
	// (revision 7). A name in the service's ceiling that is not held is
	// secret_missing, pre-effect, after the budget.
	SecretsHeld map[string]bool
	// ReachCompiled: the site honors a non-zero reach. The real host does not
	// until station W1, so the shared cases run with it false; the tests that
	// need a reach to start set it. W1 deletes the field.
	ReachCompiled bool
}

// SetSecret adds or removes one secret file of the fake site.
func (f *FakeServiceEndpoint) SetSecret(service, name string, held bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cfg.SecretsHeld == nil {
		f.cfg.SecretsHeld = map[string]bool{}
	}
	f.cfg.SecretsHeld[service+"/"+name] = held
}

type fakeServiceRecord struct {
	phase         string
	epoch         int64 // the placement epoch of the last instruction that wrote the record
	startedAt     int64 // the placement epoch of the last BOOT (status StartedAtMove)
	boot          int64
	live          string
	launch        sc.ServiceLaunch
	digest, image string
	diskGiB       int // the data image's size
}

// FakeServiceEndpoint implements ServiceEndpoint in memory.
type FakeServiceEndpoint struct {
	mu       sync.Mutex
	cfg      FakeServiceSite
	recs     map[string]*fakeServiceRecord
	floors   map[string]int64  // the stop floor, kept beside the records (a stop of a never-started service leaves one)
	obeyed   map[string]int64  // the highest placement epoch obeyed
	ghosts   map[string]string // liveness of a process no record names
	failBoot map[string]bool
	failStop map[string]bool
	failImg  map[string]bool
	holds    map[string]*fakeBootHold // armed: the next accepted boot of the name waits in flight
	inflight map[string]bool          // a boot of the name holds its per-service lock
	calls    []string
	// doubleRuns counts boots accepted while a process for the service was not
	// proven down: the state machine must make it 0 (a test asserts it).
	doubleRuns int
}

var _ ServiceEndpoint = (*FakeServiceEndpoint)(nil)
var _ ServiceCaseHarness = (*FakeServiceEndpoint)(nil)

// NewFakeServiceEndpoint returns a fake site with no service started.
func NewFakeServiceEndpoint(cfg FakeServiceSite) *FakeServiceEndpoint {
	if cfg.ID == "" {
		cfg.ID = "node-a"
	}
	return &FakeServiceEndpoint{cfg: cfg, recs: map[string]*fakeServiceRecord{}, floors: map[string]int64{}, obeyed: map[string]int64{},
		ghosts: map[string]string{}, failBoot: map[string]bool{}, failStop: map[string]bool{}, failImg: map[string]bool{}, holds: map[string]*fakeBootHold{}, inflight: map[string]bool{}}
}

func (f *FakeServiceEndpoint) SiteID() string { return f.cfg.ID }

// Calls is the log of calls received, in order ("start probe e1 b1", ...).
func (f *FakeServiceEndpoint) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// The harness hooks below can only make states the real controller can reach:
// they refuse a name the ceiling does not declare, a bad liveness and a bad image.

func (f *FakeServiceEndpoint) declaredLocked(name string) error {
	_, err := f.cfg.Ceiling.Declared(name)
	return err
}

// Crash simulates the process dying: down, record phase unchanged, no floor,
// boot epoch unchanged.
func (f *FakeServiceEndpoint) Crash(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r := f.recs[name]; r != nil {
		r.live = sc.LiveDown
	}
}

// SetLive sets the liveness the site reads for a service: sc.LiveUp,
// LiveUntracked, LiveDown or LiveUnknown. With no record it is a process no
// record names.
func (f *FakeServiceEndpoint) SetLive(name, live string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch live {
	case sc.LiveUp, sc.LiveUntracked, sc.LiveDown, sc.LiveUnknown:
	default:
		panic("FakeServiceEndpoint.SetLive: " + live)
	}
	if f.declaredLocked(name) != nil {
		panic("FakeServiceEndpoint.SetLive: undeclared service " + name)
	}
	if r := f.recs[name]; r != nil {
		r.live = live
		return
	}
	f.ghosts[name] = live
}

// DieMidStart simulates a controller that wrote the record `starting` for the
// spec at placementEpoch and died before the boot finished: record starting,
// nothing running, the boot epoch consumed.
func (f *FakeServiceEndpoint) DieMidStart(_ context.Context, placementEpoch int64, spec sc.ServiceStartSpec) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := spec.Launch
	if spec.Validate() != nil || placementEpoch < 1 || f.declaredLocked(l.Name) != nil {
		panic("FakeServiceEndpoint.DieMidStart: a state the real controller cannot reach")
	}
	if old := f.recs[l.Name]; old != nil {
		panic("FakeServiceEndpoint.DieMidStart: the service already has a record")
	}
	f.recs[l.Name] = &fakeServiceRecord{phase: sc.PhaseStarting, epoch: placementEpoch, startedAt: placementEpoch, boot: spec.BootEpoch, live: sc.LiveDown,
		launch: l, digest: l.Digest(), image: l.ImageID, diskGiB: l.DiskGiB}
	f.cfg.FreeDiskGiB -= l.DiskGiB // the image is created with the record
	f.raiseLocked(l.Name, placementEpoch)
}

// SetCeilingImage changes the image the site's own ceiling names for a service
// (a deploy reached the site).
func (f *FakeServiceEndpoint) SetCeilingImage(name, image string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.declaredLocked(name) != nil || !sc.ReleaseIDRE.MatchString(image) {
		panic("FakeServiceEndpoint.SetCeilingImage: a ceiling the real site cannot have")
	}
	c := f.cfg.Ceiling.Services[name]
	c.Image = image
	f.cfg.Ceiling.Services[name] = c
}

// FailNextBoot makes the next accepted boot of the service fail after its
// record is written (the answer is boot_failed; see the record rules).
func (f *FakeServiceEndpoint) FailNextBoot(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failBoot[name] = true
}

// FailNextStop makes the next stop of a live process fail its proof of down:
// the answer is not_proven_down and nothing changes.
func (f *FakeServiceEndpoint) FailNextStop(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failStop[name] = true
}

// FailNextImageCreate makes the next creation of the service's data image fail
// (the answer is image_create_failed: a pre-effect refusal; no record, no epoch).
func (f *FakeServiceEndpoint) FailNextImageCreate(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failImg[name] = true
}

type fakeBootHold struct {
	entered chan struct{}
	release chan struct{}
}

// BootHold is a boot held in flight: the per-service lock is held and the record
// is `starting` until Release.
type BootHold interface {
	InFlight() <-chan struct{} // closed once the boot holds its lock with its record written
	Release()                  // lets the boot finish (or fail, if FailNextBoot was armed)
}

func (h *fakeBootHold) InFlight() <-chan struct{} { return h.entered }
func (h *fakeBootHold) Release()                  { close(h.release) }

// HoldNextBoot arms the next accepted boot of the service to wait in flight,
// after its record is written and before it launches, so a test can send other
// instructions while the per-service lock is held.
func (f *FakeServiceEndpoint) HoldNextBoot(name string) BootHold {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := &fakeBootHold{entered: make(chan struct{}), release: make(chan struct{})}
	f.holds[name] = h
	return h
}

// AddImage makes the site hold a release.
func (f *FakeServiceEndpoint) AddImage(id string, img FakeServiceImage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cfg.Images == nil {
		f.cfg.Images = map[string]FakeServiceImage{}
	}
	f.cfg.Images[id] = img
}

func (f *FakeServiceEndpoint) liveLocked(name string) string {
	if r := f.recs[name]; r != nil {
		return r.live
	}
	if g, ok := f.ghosts[name]; ok {
		return g
	}
	return sc.LiveDown
}

func (f *FakeServiceEndpoint) phaseLocked(name string) string {
	if r := f.recs[name]; r != nil {
		return r.phase
	}
	return sc.PhaseNone
}

func (f *FakeServiceEndpoint) raiseLocked(name string, e int64) {
	if e > f.obeyed[name] {
		f.obeyed[name] = e
	}
}

// admit is checks (1) fence, (2) home, (4) epoch for the three calls that
// carry no launch: it returns the name. bodyName is the name the body carries
// (the harness may make it differ from the id's).
func (f *FakeServiceEndpoint) admitLocked(op, id, bodyName string, epoch int64, validate func() error) (string, error) {
	if err := sc.CheckOpKind(op, id); err != nil {
		return "", err
	}
	// The wire order: the body's id check comes before the id's own form check.
	if err := (sc.ServiceStopRequest{Name: bodyName}).CheckInstruction(id); err != nil {
		return "", err
	}
	if _, err := sc.ServiceName(id); err != nil {
		return "", err
	}
	if f.cfg.Home {
		return "", sc.Refuse(sc.CodeWrongKind, "a home host serves no service until S5b")
	}
	if validate != nil {
		if err := validate(); err != nil {
			return "", err
		}
	}
	if epoch < 1 {
		return "", sc.Refuse(sc.CodeInvalidLaunch, "placement epoch %d: an instruction names an epoch of 1 or more", epoch)
	}
	if epoch < f.obeyed[bodyName] {
		return "", sc.Refuse(sc.CodeStaleEpoch, "epoch %d is behind %d", epoch, f.obeyed[bodyName])
	}
	return bodyName, nil
}

func (f *FakeServiceEndpoint) Status(ctx context.Context, id string, placementEpoch int64) (ServiceStatus, error) {
	name, _ := sc.ServiceName(id)
	return f.statusLocked(id, name, placementEpoch)
}

func (f *FakeServiceEndpoint) statusLocked(id, name string, placementEpoch int64) (ServiceStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("status %s e%d", id, placementEpoch))
	// service_status carries no body: the name is the id's.
	if err := sc.CheckOpKind("service_status", id); err != nil {
		return ServiceStatus{}, err
	}
	name, err := sc.ServiceName(id)
	if err != nil {
		return ServiceStatus{}, err
	}
	if _, err := f.admitLocked("service_status", id, name, placementEpoch, nil); err != nil {
		return ServiceStatus{}, err
	}
	st := ServiceStatus{Budget: f.budgetViewLocked()}
	st.Site, st.Kind, st.ObeyedEpoch, st.StoppedAt = f.cfg.ID, sc.KindService, f.obeyed[name], f.floors[name]
	st.Phase = f.phaseLocked(name)
	live := f.liveLocked(name)
	st.Unknown, st.Live = live == sc.LiveUnknown, live
	if f.cfg.Ceiling != nil {
		st.CeilingImage = f.cfg.Ceiling.Services[name].Image
	}
	if r := f.recs[name]; r != nil {
		st.BootEpoch, st.StartedAtMove = r.boot, r.startedAt
		if r.phase == sc.PhaseRunning && r.live == sc.LiveUp {
			st.Running, st.Healthy = true, true
			st.RunningImage, st.LaunchDigest = r.image, r.digest
		}
	}
	return st, nil
}

func (f *FakeServiceEndpoint) recordsLocked(except string) []sc.BudgetEntry {
	var out []sc.BudgetEntry
	names := make([]string, 0, len(f.recs))
	for n := range f.recs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if r := f.recs[n]; n != except {
			out = append(out, sc.BudgetEntry{Launch: r.launch, Phase: r.phase, Live: r.live})
		}
	}
	return out
}

func (f *FakeServiceEndpoint) budgetViewLocked() ServiceBudgetView {
	var v ServiceBudgetView
	if f.cfg.Ceiling != nil {
		v.MemMiBTotal, v.DiskGiBTotal = f.cfg.Ceiling.Budget.MemMiB, f.cfg.Ceiling.Budget.DiskGiB
	}
	v.MemMiBUsed, v.DiskGiBUsed = sc.Ledger(f.recordsLocked(""))
	return v
}

func (f *FakeServiceEndpoint) Start(ctx context.Context, placementEpoch int64, spec sc.ServiceStartSpec) error {
	id, _ := sc.ServiceID(spec.Launch.Name)
	return f.StartWithID(ctx, id, placementEpoch, spec)
}

// StartWithID is Start with the instruction's id given separately from the
// body's name: a real handler must refuse a body that names another service.
func (f *FakeServiceEndpoint) StartWithID(_ context.Context, id string, placementEpoch int64, spec sc.ServiceStartSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("start %s as %s e%d b%d restart=%v replaces=%d", spec.Launch.Name, id, placementEpoch, spec.BootEpoch, spec.Restart, spec.ReplacesBootEpoch))
	// (1) the fence and the body's id check
	if err := sc.CheckOpKind("service_start", id); err != nil {
		return err
	}
	if err := spec.CheckInstruction(id); err != nil {
		return err
	}
	// (2) home, (3) Validate
	if f.cfg.Home {
		return sc.Refuse(sc.CodeWrongKind, "a home host serves no service until S5b")
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	name, l := spec.Launch.Name, spec.Launch
	// (4) the epoch
	if placementEpoch < 1 {
		return sc.Refuse(sc.CodeInvalidLaunch, "placement epoch %d: an instruction names an epoch of 1 or more", placementEpoch)
	}
	if placementEpoch < f.obeyed[name] {
		return sc.Refuse(sc.CodeStaleEpoch, "epoch %d is behind %d", placementEpoch, f.obeyed[name])
	}
	// (5) declared, (6) image current, (7) release, (8) sizes, (9) jailer
	ceil, err := f.cfg.Ceiling.Declared(name)
	if err != nil {
		return err
	}
	if err := ceil.CheckImage(l); err != nil {
		return err
	}
	img, held := f.cfg.Images[l.ImageID]
	switch {
	case !held:
		return sc.Refuse(sc.CodeReleaseMissing, "this site does not hold release %s", l.ImageID)
	case !img.IsService:
		return sc.Refuse(sc.CodeImageNotAService, "release %s has no service.json", l.ImageID)
	case img.ServiceName != l.Name:
		return sc.Refuse(sc.CodeImageNameMismatch, "release %s is built for %q", l.ImageID, img.ServiceName)
	}
	if err := ceil.CheckSizes(l); err != nil {
		return err
	}
	if !l.Reach.IsZero() && !f.cfg.ReachCompiled {
		return sc.Refuse(sc.CodeReachNotSupported, "this site compiles no tap reach yet (station W1): a launch's reach must be empty")
	}
	if f.cfg.JailerMissing {
		return sc.Refuse(sc.CodeJailerRequired, "the jailer is not ready")
	}
	// (10) the state machine
	r := f.recs[name]
	in := sc.SMInput{Phase: f.phaseLocked(name), Live: f.liveLocked(name), FloorAtOrAbove: f.floors[name] >= placementEpoch, Restart: spec.Restart,
		BootHigher: true, InFlight: f.inflight[name]}
	if r != nil {
		in.BootHigher = spec.BootEpoch > r.boot
		in.NewerEpoch = placementEpoch > r.epoch
		in.ReplacesMatches = spec.ReplacesBootEpoch == r.boot
		in.SameBoot = spec.BootEpoch == r.boot
		in.SameDigest = l.Digest() == r.digest
	}
	d := sc.Decide(sc.SMStart, in)
	if d.Code != "" {
		return sc.Refuse(d.Code, "service_start: %s", sc.StateMachine[maxInt(d.Row, 0)].Why)
	}
	if d.Effect == sc.EffNone {
		return nil
	}
	// A boot. (11) the data image's size equals the launch's, then the budget.
	if r != nil && r.diskGiB != 0 && l.DiskGiB != r.diskGiB {
		return sc.Refuse(sc.CodeDiskShrink, "the data image is %d GiB; slice 1 neither shrinks nor grows it", r.diskGiB)
	}
	if err := f.cfg.Ceiling.Budget.Admit(f.recordsLocked(name), l, f.cfg.FreeDiskGiB, f.cfg.MemAvailableMiB, r == nil); err != nil {
		return err
	}
	// (12, revision 7) the site's secrets: the files the ceiling names must all be
	// held. Pre-effect: no record, no epoch, nothing charged.
	for _, sn := range ceil.Secrets {
		if !f.cfg.SecretsHeld[l.Name+"/"+sn] {
			return sc.Refuse(sc.CodeSecretMissing, "secret %q of %s is not held by this site", sn, l.Name)
		}
	}
	// The order of a boot: admission (above), then the idempotent creation of the
	// data image, THEN the record. A failed image creation is a pre-effect refusal.
	if f.liveLocked(name) != sc.LiveDown {
		f.doubleRuns++
	}
	if r == nil {
		if f.failImg[name] {
			delete(f.failImg, name)
			return sc.Refuse(sc.CodeImageCreateFailed, "the data image could not be created; nothing is recorded")
		}
		f.cfg.FreeDiskGiB -= l.DiskGiB
		r = &fakeServiceRecord{diskGiB: l.DiskGiB}
		f.recs[name] = r
	}
	// Accepted: the record is written `starting` (the reservation), the epoch is
	// obeyed, the per-service lock is taken until the terminal save.
	f.raiseLocked(name, placementEpoch)
	delete(f.ghosts, name)
	r.phase, r.epoch, r.startedAt, r.boot, r.live, r.launch, r.digest, r.image = sc.PhaseStarting, placementEpoch, placementEpoch, spec.BootEpoch, sc.LiveDown, l, l.Digest(), l.ImageID
	f.inflight[name] = true
	if h := f.holds[name]; h != nil {
		delete(f.holds, name)
		close(h.entered)
		f.mu.Unlock() // other calls run now: a mutating one is answered `starting`, status reads `starting`
		<-h.release
		f.mu.Lock()
	}
	delete(f.inflight, name)
	if f.failBoot[name] {
		delete(f.failBoot, name)
		r.phase = sc.PhaseStopped // after a real image exists: the record is kept, stopped, no floor
		return sc.Refuse(sc.CodeBootFailed, "the boot failed after the instruction was applied; the reservation is released")
	}
	r.phase, r.live = sc.PhaseRunning, sc.LiveUp
	return nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (f *FakeServiceEndpoint) Stop(ctx context.Context, id string, placementEpoch int64) error {
	name, err := f.bodyNameFor("service_stop", id)
	if err != nil {
		return err
	}
	return f.StopWithBody(ctx, id, name, placementEpoch)
}

// bodyNameFor is the harness's body name for an id (the name the id carries):
// a malformed id cannot be given one, so the harness answers invalid_launch
// (after the fence). The wire order for a malformed id with a VALID body name is
// StopWithBody and RestartWithBody's: principal_vm_mismatch.
func (f *FakeServiceEndpoint) bodyNameFor(op, id string) (string, error) {
	if err := sc.CheckOpKind(op, id); err != nil {
		return "", err
	}
	return sc.ServiceName(id)
}

// StopWithBody is Stop with the body's name given separately from the id.
func (f *FakeServiceEndpoint) StopWithBody(_ context.Context, id, bodyName string, placementEpoch int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("stop %s body=%s e%d", id, bodyName, placementEpoch))
	name, err := f.admitLocked("service_stop", id, bodyName, placementEpoch, nil)
	if err != nil {
		return err
	}
	live := f.liveLocked(name)
	d := sc.Decide(sc.SMStop, sc.SMInput{Phase: f.phaseLocked(name), Live: live, FloorAtOrAbove: f.floors[name] >= placementEpoch, InFlight: f.inflight[name]})
	if d.Code != "" {
		return sc.Refuse(d.Code, "service_stop: %s", sc.StateMachine[maxInt(d.Row, 0)].Why)
	}
	if f.failStop[name] && d.Effect == sc.EffStopFloor {
		delete(f.failStop, name)
		return sc.Refuse(sc.CodeNotProvenDown, "the process did not stop; nothing is recorded")
	}
	r := f.recs[name]
	switch d.Effect {
	case sc.EffNone:
		return nil
	case sc.EffStopFloor, sc.EffRecordStoppedFlr:
		if r != nil {
			r.phase, r.live, r.epoch = sc.PhaseStopped, sc.LiveDown, placementEpoch
		}
		delete(f.ghosts, name)
		fallthrough
	case sc.EffFloorOnly:
		if placementEpoch > f.floors[name] {
			f.floors[name] = placementEpoch
		}
	}
	f.raiseLocked(name, placementEpoch)
	return nil
}

func (f *FakeServiceEndpoint) Restart(ctx context.Context, id string, placementEpoch, bootEpoch int64) error {
	name, err := f.bodyNameFor("service_restart", id)
	if err != nil {
		return err
	}
	return f.RestartWithBody(ctx, id, name, placementEpoch, bootEpoch)
}

// RestartWithBody is Restart with the body's name given separately from the id.
func (f *FakeServiceEndpoint) RestartWithBody(_ context.Context, id, bodyName string, placementEpoch, bootEpoch int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("restart %s body=%s e%d b%d", id, bodyName, placementEpoch, bootEpoch))
	name, err := f.admitLocked("service_restart", id, bodyName, placementEpoch, func() error {
		return (sc.ServiceRestartRequest{Name: bodyName, BootEpoch: bootEpoch}).Validate()
	})
	if err != nil {
		return err
	}
	r := f.recs[name]
	live := f.liveLocked(name)
	in := sc.SMInput{Phase: f.phaseLocked(name), Live: live, FloorAtOrAbove: f.floors[name] >= placementEpoch, InFlight: f.inflight[name]}
	if r != nil {
		in.BootMatches = bootEpoch == r.boot
	}
	d := sc.Decide(sc.SMRestart, in)
	if d.Code != "" {
		return sc.Refuse(d.Code, "service_restart: %s", sc.StateMachine[maxInt(d.Row, 0)].Why)
	}
	if f.failStop[name] && d.Effect == sc.EffStopNoFloor {
		delete(f.failStop, name)
		return sc.Refuse(sc.CodeNotProvenDown, "the process did not stop; nothing is recorded")
	}
	if r != nil && (d.Effect == sc.EffStopNoFloor || d.Effect == sc.EffRecordEpoch) {
		r.phase, r.live = sc.PhaseStopped, sc.LiveDown // no floor, no marker
		r.epoch = placementEpoch                       // the record takes E
	}
	f.raiseLocked(name, placementEpoch)
	return nil
}

// RestartForTest brings a service's record to `stopped` with no floor and the
// process as it is: the state a controller crash leaves beside an orphan.
func (f *FakeServiceEndpoint) RestartForTest(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r := f.recs[name]; r != nil {
		r.phase = sc.PhaseStopped
	}
}
