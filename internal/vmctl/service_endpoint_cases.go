package vmctl

import (
	"context"
	"fmt"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The shared case table (build plan I0.11, I0.14 and S2a test 11): one list of
// steps and the answers a site must give, run against FakeServiceEndpoint here
// and against the real HostController in S2b with an equal configuration
// (ServiceCaseSite). This file is data and a runner; it imports no testing
// package and is not used by any running program.

// Release ids the cases use (32 characters of the nix alphabet).
const (
	caseImageProbe    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	caseImageProbe2   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	caseImageSecond   = "cccccccccccccccccccccccccccccccc"
	caseImageComputer = "dddddddddddddddddddddddddddddddd"
	caseImageMissing  = "ffffffffffffffffffffffffffffffff"
)

// Exported names of the same ids, for S2b's configuration of a real site.
const (
	CaseImageProbe    = caseImageProbe
	CaseImageProbe2   = caseImageProbe2
	CaseImageSecond   = caseImageSecond
	CaseImageComputer = caseImageComputer
	CaseImageMissing  = caseImageMissing
)

// ServiceCaseSite is the configuration every case assumes: services probe and
// second declared (max 2 vcpu, 512 MiB, 4 GiB; the site's current image is
// caseImageProbe and caseImageSecond); a budget of 1024 MiB, 10 GiB, keeping
// 5 GiB and 100 MiB free; 100 GiB free disk and 100000 MiB MemAvailable;
// images held for probe (two release ids), second, a computer's release (no
// service.json); caseImageMissing not held; the jailer ready; not a home host.
func ServiceCaseSite() FakeServiceSite {
	ceil := &sc.ServiceCeilingFile{
		Schema: 1,
		Budget: sc.ServiceBudget{MemMiB: 1024, DiskGiB: 10, MinFreeDiskGiB: 5, MinFreeMemMiB: 100},
		Services: map[string]sc.ServiceCeiling{
			"probe":  {Image: caseImageProbe, MaxVCPU: 2, MaxMemMiB: 512, MaxDiskGiB: 4},
			"second": {Image: caseImageSecond, MaxVCPU: 2, MaxMemMiB: 512, MaxDiskGiB: 4},
		},
	}
	return FakeServiceSite{
		ID: "node-a", Ceiling: ceil, FreeDiskGiB: 100, MemAvailableMiB: 100000,
		Images: map[string]FakeServiceImage{
			caseImageProbe:    {IsService: true, ServiceName: "probe"},
			caseImageProbe2:   {IsService: true, ServiceName: "probe"},
			caseImageSecond:   {IsService: true, ServiceName: "second"},
			caseImageComputer: {IsService: false},
		},
	}
}

// ServiceCaseHarness is what a case needs of a site beyond the four calls: a
// way to make the world do what no request can. The fake implements it; S2b's
// real-controller harness implements it over its fake SiteHost.
type ServiceCaseHarness interface {
	ServiceEndpoint
	// Crash: the process dies. The record is unchanged, nothing is down by instruction.
	Crash(name string)
	// DieMidStart: the controller wrote the record `starting` and died before
	// the boot finished.
	DieMidStart(ctx context.Context, placementEpoch int64, spec sc.ServiceStartSpec)
	// SetCeilingImage: the site's own ceiling now names this image (a deploy
	// reached it).
	SetCeilingImage(name, image string)
	// SetLive sets the liveness the site reads: sc.LiveUp, LiveUntracked,
	// LiveDown or LiveUnknown (with no record: a process no record names).
	SetLive(name, live string)
	// FailNextBoot: the next accepted boot of the service fails after its record
	// is written (boot_failed). FailNextStop: the next stop of a live process
	// fails its proof of down (not_proven_down, nothing recorded).
	FailNextBoot(name string)
	FailNextStop(name string)
	// FailNextImageCreate: the next creation of the service's data image fails
	// (image_create_failed, a pre-effect refusal).
	FailNextImageCreate(name string)
	// SetSecret: the site now holds (or no longer holds) the secret file <name> of the service.
	SetSecret(service, name string, held bool)
	// HoldNextBoot arms the next accepted boot of the service to wait in flight
	// (record written, per-service lock held) until Release.
	HoldNextBoot(name string) BootHold
	// The id the instruction carries is given separately from the name the body
	// carries, so a handler that omits the body-vs-instruction check fails.
	StartWithID(ctx context.Context, id string, placementEpoch int64, spec sc.ServiceStartSpec) error
	StopWithBody(ctx context.Context, id, bodyName string, placementEpoch int64) error
	RestartWithBody(ctx context.Context, id, bodyName string, placementEpoch, bootEpoch int64) error
}

// CaseStep is one call and what must be true after it.
type CaseStep struct {
	// Do: "start" | "stop" | "restart" | "status" | "crash" | "die_mid_start" |
	// "ceiling_image" (Launch.Name, Launch.ImageID) | "live" (Launch.Name, Live) |
	// "fail_next_boot" | "fail_next_stop" | "fail_next_image" (Launch.Name) |
	// "hold_next_boot" (arms) | "start_async" (a start that returns only when
	// released: the step waits until its boot is in flight) | "release_boot"
	// (releases it and checks the async start's answer against WantCode) |
	// "start_as" (ID is the instruction's, Launch the body's) |
	// "stop_body" | "restart_body" (ID is the instruction's, Launch.Name the body's).
	Do       string
	ID       string // principal; "" means service:<Launch.Name> or service:probe
	Launch   sc.ServiceLaunch
	Epoch    int64
	Boot     int64
	Restart  bool
	Replaces int64
	Live     string
	Secret   string // "secret": the secret file name; Launch.Name is the service
	Held     bool
	WantCode string // "" = success
	// After, if non-nil, is checked against a status read after the step.
	After *CaseStatus
}

// CaseStatus is the part of a status a case pins.
type CaseStatus struct {
	Name         string
	Running      bool
	BootEpoch    int64
	ObeyedEpoch  int64
	StoppedAt    int64
	RunningImage string
	StatusEpoch  int64 // the epoch the status is read at
	// CheckBudget pins the budget view's used figures; the totals, Kind, the
	// computer ring's empty release fields, Healthy == Running, the digest of
	// the running launch and the ceiling image are checked on EVERY status. A
	// service's Healthy is its LIVENESS (the guest's /health answered when it
	// became `running` and its process is up), not a separate probe.
	CheckBudget             bool
	MemMiBUsed, DiskGiBUsed int
	// CheckStarted pins StartedAtMove: the placement epoch of the last BOOT (0
	// when none). A restart that only stops, a stop and an epoch rise leave it.
	CheckStarted  bool
	StartedAtMove int64
	// Phase, if non-empty, pins the status's phase: none, starting, running, stopped.
	Phase string
}

// ServiceEndpointCase is a named sequence on a fresh site.
type ServiceEndpointCase struct {
	Name string
	// Tweak, if non-nil, changes the ServiceCaseSite configuration for this
	// case (a home role, no jailer, little free disk). A real site is
	// configured the same way by S2b.
	Tweak func(*FakeServiceSite)
	Steps []CaseStep
}

func withReach(l sc.ServiceLaunch, r sc.ServiceReach) sc.ServiceLaunch {
	l.Reach = r
	return l
}

// grantProbeReach is a Tweak that gives the probe's ceiling a reach.
func grantProbeReach(r sc.ServiceReach) func(*FakeServiceSite) {
	return func(c *FakeServiceSite) {
		svc := c.Ceiling.Services["probe"]
		svc.Reach = r
		c.Ceiling.Services["probe"] = svc
	}
}

// grantProbeSecrets is a Tweak that makes the probe's ceiling name secrets.
func grantProbeSecrets(names ...string) func(*FakeServiceSite) {
	return func(c *FakeServiceSite) {
		svc := c.Ceiling.Services["probe"]
		svc.Secrets = names
		c.Ceiling.Services["probe"] = svc
	}
}

func caseLaunch(name, image string, vcpu, mem, disk int) sc.ServiceLaunch {
	return sc.ServiceLaunch{Name: name, ImageID: image, VCPU: vcpu, MemMiB: mem, DiskGiB: disk, GuestPort: 8085}
}

// ServiceEndpointCases is the table; the state-machine rows of I0.14 each have
// a case here or in servicecontract's statemachine_test.go.
func ServiceEndpointCases() []ServiceEndpointCase {
	p := caseLaunch("probe", caseImageProbe, 1, 256, 1)
	p2 := caseLaunch("probe", caseImageProbe2, 1, 256, 1)
	up := &CaseStatus{Name: "probe", Running: true, BootEpoch: 1, ObeyedEpoch: 1, RunningImage: caseImageProbe, StatusEpoch: 1}
	down := func(boot int64) *CaseStatus {
		return &CaseStatus{Name: "probe", Running: false, BootEpoch: boot, ObeyedEpoch: 1, StatusEpoch: 1}
	}
	start := func(l sc.ServiceLaunch, e, b int64, code string) CaseStep {
		return CaseStep{Do: "start", Launch: l, Epoch: e, Boot: b, WantCode: code}
	}
	replace := func(l sc.ServiceLaunch, e, b, replaces int64, code string) CaseStep {
		return CaseStep{Do: "start", Launch: l, Epoch: e, Boot: b, Restart: true, Replaces: replaces, WantCode: code}
	}
	ceilImage := func(name, image string) CaseStep {
		return CaseStep{Do: "ceiling_image", Launch: sc.ServiceLaunch{Name: name, ImageID: image}}
	}
	withAfter := func(s CaseStep, a *CaseStatus) CaseStep { s.After = a; return s }
	return []ServiceEndpointCase{
		{Name: "start runs and reports", Steps: []CaseStep{withAfter(start(p, 1, 1, ""), up)}},
		{Name: "a repeat with the same digest is success, and only that", Steps: []CaseStep{
			start(p, 1, 1, ""), withAfter(start(p, 1, 1, ""), up)}},
		{Name: "a repeat with another launch is a digest mismatch", Steps: []CaseStep{
			start(p, 1, 1, ""), withAfter(start(caseLaunch("probe", caseImageProbe, 1, 300, 1), 1, 1, sc.CodeLaunchDigestMismatch), up)}},
		{Name: "a running service refuses another boot or a restart start", Steps: []CaseStep{
			start(p, 1, 1, ""), start(p, 1, 2, sc.CodeAlreadyRunning), replace(p, 1, 2, 1, sc.CodeAlreadyRunning), withAfter(start(p, 1, 1, ""), up)}},
		{Name: "a start behind the obeyed epoch is stale", Steps: []CaseStep{
			start(p, 2, 1, ""), {Do: "stop", Epoch: 2}, start(p, 1, 2, sc.CodeStaleEpoch)}},
		{Name: "a stop leaves a floor; only a higher epoch ends it", Steps: []CaseStep{
			start(p, 1, 1, ""),
			withAfter(CaseStep{Do: "stop", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StoppedAt: 1, StatusEpoch: 1}),
			start(p, 1, 2, sc.CodeBelowStopFloor),
			replace(p, 1, 2, 1, sc.CodeBelowStopFloor),
			withAfter(start(p, 2, 2, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 2, StoppedAt: 1, RunningImage: caseImageProbe, StatusEpoch: 2})}},
		{Name: "a new placement epoch must still raise the boot epoch", Steps: []CaseStep{
			start(p, 1, 5, ""), {Do: "stop", Epoch: 1}, start(p, 2, 3, sc.CodeBootEpochHeld)}},
		{Name: "a running repeat at a newer epoch is already_running and raises nothing: a mutating instruction between is accepted", Steps: []CaseStep{
			start(p, 1, 1, ""), start(p, 3, 1, sc.CodeAlreadyRunning),
			withAfter(CaseStep{Do: "status", Epoch: 1}, up),
			withAfter(CaseStep{Do: "stop", Epoch: 2}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 2, StoppedAt: 2, StatusEpoch: 2}),
			start(p, 3, 2, "")}},
		// S7a, the ordering the operator's stop and start rely on (design case 26): a stop
		// at the epoch of the start is accepted and floors it; a stop behind the obeyed
		// epoch is refused stale (so a late stop cannot undo a newer start); a start at
		// the floor's epoch is below the floor.
		{Name: "a stop at the epoch of the start is accepted, and a start at that epoch is then below the floor", Steps: []CaseStep{
			start(p, 1, 1, ""),
			withAfter(CaseStep{Do: "stop", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StoppedAt: 1, StatusEpoch: 1}),
			start(p, 1, 2, sc.CodeBelowStopFloor)}},
		{Name: "a stop behind a newer start is stale and changes nothing", Steps: []CaseStep{
			start(p, 2, 1, ""),
			{Do: "stop", Epoch: 1, WantCode: sc.CodeStaleEpoch},
			withAfter(CaseStep{Do: "status", Epoch: 2}, &CaseStatus{Name: "probe", Running: true, BootEpoch: 1, ObeyedEpoch: 2, RunningImage: caseImageProbe, StatusEpoch: 2})}},
		{Name: "a stop is idempotent", Steps: []CaseStep{
			start(p, 1, 1, ""), {Do: "stop", Epoch: 1}, withAfter(CaseStep{Do: "stop", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StoppedAt: 1, StatusEpoch: 1})}},
		{Name: "a stop of a service never started leaves a floor", Steps: []CaseStep{
			withAfter(CaseStep{Do: "stop", Epoch: 1}, &CaseStatus{Name: "probe", ObeyedEpoch: 1, StoppedAt: 1, StatusEpoch: 1}),
			start(p, 1, 1, sc.CodeBelowStopFloor)}},
		{Name: "a planned restart leaves no floor and moves to the new image", Steps: []CaseStep{
			start(p, 1, 1, ""),
			ceilImage("probe", caseImageProbe2),
			withAfter(CaseStep{Do: "restart", Epoch: 1, Boot: 1}, down(1)),
			withAfter(replace(p2, 1, 2, 1, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 1, RunningImage: caseImageProbe2, StatusEpoch: 1})}},
		{Name: "after a planned stop a start must say it restarts", Steps: []CaseStep{
			start(p, 1, 1, ""), {Do: "restart", Epoch: 1, Boot: 1}, start(p, 1, 2, sc.CodeRestartRequired), replace(p, 1, 8, 7, sc.CodeNothingToRestart)}},
		{Name: "a restart of another boot stops nothing", Steps: []CaseStep{
			start(p, 1, 1, ""), withAfter(CaseStep{Do: "restart", Epoch: 1, Boot: 7, WantCode: sc.CodeStaleEpoch}, up)}},
		{Name: "a restart of nothing, and a restart under a floor", Steps: []CaseStep{
			{Do: "restart", Epoch: 1, Boot: 1, WantCode: sc.CodeNothingToRestart},
			start(p, 1, 1, ""), {Do: "stop", Epoch: 1}, {Do: "restart", Epoch: 1, Boot: 1, WantCode: sc.CodeBelowStopFloor}}},
		{Name: "a restart start with no record is nothing to restart", Steps: []CaseStep{replace(p, 1, 2, 1, sc.CodeNothingToRestart)}},
		{Name: "a crash: restart_required, then recovery by service_restart", Steps: []CaseStep{
			start(p, 1, 1, ""), {Do: "crash", Launch: sc.ServiceLaunch{Name: "probe"}},
			withAfter(start(p, 1, 1, sc.CodeRestartRequired), down(1)),
			{Do: "restart", Epoch: 1, Boot: 1},
			withAfter(replace(p, 1, 2, 1, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 1, RunningImage: caseImageProbe, StatusEpoch: 1})}},
		{Name: "F8: a controller that died mid-start is recovered by restart then start", Steps: []CaseStep{
			{Do: "die_mid_start", Launch: p, Epoch: 1, Boot: 1},
			withAfter(CaseStep{Do: "status", Epoch: 1}, down(1)),
			start(p, 1, 1, sc.CodeRestartRequired),
			{Do: "restart", Epoch: 1, Boot: 1},
			withAfter(replace(p, 1, 2, 1, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 1, RunningImage: caseImageProbe, StatusEpoch: 1})}},
		{Name: "a starting record is never success while its process is untracked or unknown", Steps: []CaseStep{
			{Do: "die_mid_start", Launch: p, Epoch: 1, Boot: 1},
			{Do: "live", Launch: sc.ServiceLaunch{Name: "probe"}, Live: sc.LiveUntracked},
			start(p, 1, 1, sc.CodeStarting), replace(p, 1, 2, 1, sc.CodeStarting),
			{Do: "live", Launch: sc.ServiceLaunch{Name: "probe"}, Live: sc.LiveUnknown},
			start(p, 1, 1, sc.CodeStarting)}},
		{Name: "a process no record names is not proven down", Steps: []CaseStep{
			{Do: "live", Launch: sc.ServiceLaunch{Name: "probe"}, Live: sc.LiveUntracked}, start(p, 1, 1, sc.CodeNotProvenDown)}},
		{Name: "unknown liveness refuses every mutation", Steps: []CaseStep{
			start(p, 1, 1, ""), {Do: "live", Launch: sc.ServiceLaunch{Name: "probe"}, Live: sc.LiveUnknown},
			{Do: "stop", Epoch: 1, WantCode: sc.CodeNotProvenDown}, {Do: "restart", Epoch: 1, Boot: 1, WantCode: sc.CodeNotProvenDown},
			start(p, 1, 1, sc.CodeNotProvenDown), withAfter(CaseStep{Do: "status", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StatusEpoch: 1})}},
		{Name: "the release must be held", Steps: []CaseStep{
			ceilImage("probe", caseImageMissing), withAfter(start(caseLaunch("probe", caseImageMissing, 1, 256, 1), 1, 1, sc.CodeReleaseMissing), &CaseStatus{Name: "probe", StatusEpoch: 1})}},
		{Name: "a computer's release is not a service", Steps: []CaseStep{
			ceilImage("probe", caseImageComputer), start(caseLaunch("probe", caseImageComputer, 1, 256, 1), 1, 1, sc.CodeImageNotAService)}},
		{Name: "the release must be built for the name", Steps: []CaseStep{
			ceilImage("probe", caseImageSecond), start(caseLaunch("probe", caseImageSecond, 1, 256, 1), 1, 1, sc.CodeImageNameMismatch)}},
		{Name: "an image the site does not name is not current", Steps: []CaseStep{
			start(p2, 1, 1, sc.CodeImageNotCurrent), withAfter(CaseStep{Do: "status", Epoch: 1}, &CaseStatus{Name: "probe", StatusEpoch: 1})}},
		{Name: "the name must be declared", Steps: []CaseStep{start(caseLaunch("ghost", caseImageProbe, 1, 256, 1), 1, 1, sc.CodeServiceNotDeclared)}},
		{Name: "sizes are within the ceiling", Steps: []CaseStep{
			start(caseLaunch("probe", caseImageProbe, 3, 256, 1), 1, 1, sc.CodeServiceCeilingExceeded),
			start(caseLaunch("probe", caseImageProbe, 1, 513, 1), 1, 1, sc.CodeServiceCeilingExceeded),
			start(caseLaunch("probe", caseImageProbe, 1, 256, 5), 1, 1, sc.CodeServiceCeilingExceeded)}},
		{Name: "the budget binds a second service; a refusal reserves nothing", Steps: []CaseStep{
			start(caseLaunch("probe", caseImageProbe, 1, 512, 1), 1, 1, ""),
			start(caseLaunch("second", caseImageSecond, 1, 512, 1), 1, 1, sc.CodeServiceBudget),
			start(caseLaunch("second", caseImageSecond, 1, 256, 1), 1, 1, "")}},
		{Name: "MemAvailable must cover the floor and this charge", Tweak: func(c *FakeServiceSite) { c.MemAvailableMiB = 419 }, Steps: []CaseStep{
			start(p, 1, 1, sc.CodeServiceBudget)}},
		{Name: "free disk must stay above the minimum", Tweak: func(c *FakeServiceSite) { c.FreeDiskGiB = 5 }, Steps: []CaseStep{
			start(p, 1, 1, sc.CodeServiceBudget)}},
		{Name: "the data image is never resized", Steps: []CaseStep{
			start(p, 1, 1, ""), {Do: "restart", Epoch: 1, Boot: 1},
			replace(caseLaunch("probe", caseImageProbe, 1, 256, 2), 1, 2, 1, sc.CodeDiskShrink)}},
		// Revision 7: a reach is checked against the ceiling after the sizes
		// (service_ceiling_exceeded); a reach the contract does not carry at all is
		// reach_not_supported, before anything else of the site is read. Neither
		// leaves a record.
		{Name: "a reach the ceiling does not grant is refused", Steps: []CaseStep{
			withAfter(start(withReach(p, sc.ServiceReach{DNS: true}), 1, 1, sc.CodeServiceCeilingExceeded), &CaseStatus{Name: "probe", StatusEpoch: 1}),
			start(withReach(p, sc.ServiceReach{PublicTCP: []int{443}}), 1, 1, sc.CodeServiceCeilingExceeded)}},
		{Name: "a reach the contract does not carry is not supported", Steps: []CaseStep{
			start(withReach(p, sc.ServiceReach{PublicUDP: []int{123}}), 1, 1, sc.CodeReachNotSupported),
			start(withReach(p, sc.ServiceReach{PublicTCP: []int{22}}), 1, 1, sc.CodeReachNotSupported),
			start(withReach(p, sc.ServiceReach{PublicTCP: []int{443, 80}}), 1, 1, sc.CodeReachNotSupported)}},
		// Until station W1 a granted reach is still refused, pre-effect, on every
		// site (no record, no epoch); W1 turns this case into one that starts.
		{Name: "a reach within the ceiling is refused until the tap compiler exists", Tweak: grantProbeReach(sc.ServiceReach{DNS: true, PublicTCP: []int{80, 443}}), Steps: []CaseStep{
			withAfter(start(withReach(p, sc.ServiceReach{DNS: true, PublicTCP: []int{80, 443}}), 1, 1, sc.CodeReachNotSupported), &CaseStatus{Name: "probe", StatusEpoch: 1}),
			start(p, 1, 1, "")}},
		{Name: "a ceiling that grants less than the launch asks refuses it", Tweak: grantProbeReach(sc.ServiceReach{PublicTCP: []int{443}}), Steps: []CaseStep{
			start(withReach(p, sc.ServiceReach{DNS: true, PublicTCP: []int{443}}), 1, 1, sc.CodeServiceCeilingExceeded),
			start(withReach(p, sc.ServiceReach{PublicTCP: []int{80, 443}}), 1, 1, sc.CodeServiceCeilingExceeded),
			start(p, 1, 1, "")}},
		// Revision 7 / W2: a secret the ceiling names and the site does not hold is
		// secret_missing, pre-effect (no record, no epoch); the same start boots once
		// the file is held.
		{Name: "a secret the site does not hold is secret_missing", Tweak: grantProbeSecrets("api-key"), Steps: []CaseStep{
			withAfter(start(p, 1, 1, sc.CodeSecretMissing), &CaseStatus{Name: "probe", StatusEpoch: 1}),
			{Do: "secret", Launch: sc.ServiceLaunch{Name: "probe"}, Secret: "api-key", Held: true},
			start(p, 1, 1, "")}},
		{Name: "an invalid launch is refused", Steps: []CaseStep{start(caseLaunch("probe", caseImageProbe, 0, 256, 1), 1, 1, sc.CodeInvalidLaunch)}},
		{Name: "the jailer must be ready", Tweak: func(c *FakeServiceSite) { c.JailerMissing = true }, Steps: []CaseStep{
			start(p, 1, 1, sc.CodeJailerRequired)}},
		{Name: "a home host serves no service yet", Tweak: func(c *FakeServiceSite) { c.Home = true }, Steps: []CaseStep{
			start(p, 1, 1, sc.CodeWrongKind)}},
		{Name: "a computer id is wrong_kind on every service call", Steps: []CaseStep{
			{Do: "stop", ID: "computer-1", Epoch: 1, WantCode: sc.CodeWrongKind},
			{Do: "restart", ID: "computer-1", Epoch: 1, Boot: 1, WantCode: sc.CodeWrongKind},
			{Do: "status", ID: "computer-1", Epoch: 1, WantCode: sc.CodeWrongKind},
			{Do: "stop", ID: "Service:probe", Epoch: 1, WantCode: sc.CodeWrongKind}}},
		{Name: "a malformed service id is refused", Steps: []CaseStep{
			{Do: "stop", ID: "service:../x", Epoch: 1, WantCode: sc.CodeInvalidLaunch},
			{Do: "stop", ID: "service:", Epoch: 1, WantCode: sc.CodeInvalidLaunch}}},

		// ---- revision 4: the epoch rise, boot failure, order of checks, the fence
		{Name: "a tombstone path: remove, re-add, start at the new epoch", Steps: []CaseStep{
			start(p, 1, 1, ""), {Do: "stop", Epoch: 1}, start(p, 1, 2, sc.CodeBelowStopFloor),
			withAfter(start(p, 2, 2, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 2, StoppedAt: 1, RunningImage: caseImageProbe, StatusEpoch: 2})}},
		{Name: "an epoch rise over a running service recovers by restart then start", Steps: []CaseStep{
			start(p, 1, 1, ""),
			start(p, 2, 1, sc.CodeAlreadyRunning), start(p, 2, 2, sc.CodeAlreadyRunning), replace(p, 2, 2, 1, sc.CodeAlreadyRunning),
			withAfter(CaseStep{Do: "restart", Epoch: 2, Boot: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 2, StatusEpoch: 2, CheckStarted: true, StartedAtMove: 1}),
			withAfter(replace(p, 2, 2, 1, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 2, RunningImage: caseImageProbe, StatusEpoch: 2, CheckStarted: true, StartedAtMove: 2})}},
		{Name: "an epoch rise over a crashed service: restart writes the record's epoch, then start restarts", Steps: []CaseStep{
			start(p, 1, 1, ""), {Do: "crash", Launch: sc.ServiceLaunch{Name: "probe"}},
			replace(p, 2, 2, 1, sc.CodeNothingToRestart),
			{Do: "restart", Epoch: 2, Boot: 1},
			withAfter(replace(p, 2, 2, 1, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 2, RunningImage: caseImageProbe, StatusEpoch: 2})}},
		{Name: "an epoch rise over a crashed service: a plain start at the new epoch boots", Steps: []CaseStep{
			start(p, 1, 1, ""), {Do: "crash", Launch: sc.ServiceLaunch{Name: "probe"}},
			withAfter(start(p, 2, 2, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 2, RunningImage: caseImageProbe, StatusEpoch: 2})}},
		{Name: "F8 across an epoch rise (untracked process, then stopped by restart)", Steps: []CaseStep{
			{Do: "die_mid_start", Launch: p, Epoch: 1, Boot: 1},
			withAfter(CaseStep{Do: "status", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StatusEpoch: 1, CheckStarted: true, StartedAtMove: 1, CheckBudget: true, MemMiBUsed: 320, DiskGiBUsed: 1}),
			{Do: "live", Launch: sc.ServiceLaunch{Name: "probe"}, Live: sc.LiveUntracked},
			start(p, 2, 1, sc.CodeStarting),
			{Do: "restart", Epoch: 2, Boot: 1},
			withAfter(replace(p, 2, 2, 1, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 2, RunningImage: caseImageProbe, StatusEpoch: 2})}},
		{Name: "a failed first boot leaves a stopped record, raises the epoch and keeps the image", Steps: []CaseStep{
			{Do: "fail_next_boot", Launch: sc.ServiceLaunch{Name: "probe"}},
			withAfter(start(p, 1, 1, sc.CodeBootFailed), &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StatusEpoch: 1, CheckBudget: true, MemMiBUsed: 0, DiskGiBUsed: 1, CheckStarted: true, StartedAtMove: 1}),
			start(p, 1, 1, sc.CodeRestartRequired), start(p, 1, 2, sc.CodeRestartRequired),
			{Do: "restart", Epoch: 1, Boot: 1},
			withAfter(replace(p, 1, 2, 1, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 1, RunningImage: caseImageProbe, StatusEpoch: 1, CheckStarted: true, StartedAtMove: 1})}},
		{Name: "a failed restart boot leaves the record stopped, no floor, the reservation released", Steps: []CaseStep{
			start(p, 1, 1, ""), {Do: "restart", Epoch: 1, Boot: 1}, {Do: "fail_next_boot", Launch: sc.ServiceLaunch{Name: "probe"}},
			withAfter(replace(p, 1, 2, 1, sc.CodeBootFailed), &CaseStatus{Name: "probe", BootEpoch: 2, ObeyedEpoch: 1, StatusEpoch: 1, CheckBudget: true, MemMiBUsed: 0, DiskGiBUsed: 1}),
			replace(p, 1, 3, 1, sc.CodeNothingToRestart),
			{Do: "restart", Epoch: 1, Boot: 2},
			withAfter(replace(p, 1, 3, 2, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 3, ObeyedEpoch: 1, RunningImage: caseImageProbe, StatusEpoch: 1})}},
		{Name: "a stop whose proof of down fails is refused and records nothing", Steps: []CaseStep{
			start(p, 1, 1, ""), {Do: "fail_next_stop", Launch: sc.ServiceLaunch{Name: "probe"}},
			withAfter(CaseStep{Do: "stop", Epoch: 2, WantCode: sc.CodeNotProvenDown}, up),
			{Do: "fail_next_stop", Launch: sc.ServiceLaunch{Name: "probe"}},
			withAfter(CaseStep{Do: "restart", Epoch: 2, Boot: 1, WantCode: sc.CodeNotProvenDown}, up)}},
		{Name: "status is epoch-gated like every site route", Steps: []CaseStep{
			start(p, 2, 1, ""), {Do: "status", Epoch: 1, WantCode: sc.CodeStaleEpoch}, {Do: "status", Epoch: 2}}},
		{Name: "an epoch below 1 is invalid on every call", Steps: []CaseStep{
			start(p, 0, 1, sc.CodeInvalidLaunch), {Do: "stop", Epoch: 0, WantCode: sc.CodeInvalidLaunch},
			{Do: "restart", Epoch: 0, Boot: 1, WantCode: sc.CodeInvalidLaunch}, {Do: "status", Epoch: 0, WantCode: sc.CodeInvalidLaunch}}},
		{Name: "a home host refuses all four calls", Tweak: func(c *FakeServiceSite) { c.Home = true }, Steps: []CaseStep{
			start(p, 1, 1, sc.CodeWrongKind), {Do: "stop", Epoch: 1, WantCode: sc.CodeWrongKind},
			{Do: "restart", Epoch: 1, Boot: 1, WantCode: sc.CodeWrongKind}, {Do: "status", Epoch: 1, WantCode: sc.CodeWrongKind}}},
		{Name: "the body must name the service the instruction names", Steps: []CaseStep{
			{Do: "start_as", ID: "service:second", Launch: p, Epoch: 1, Boot: 1, WantCode: sc.CodePrincipalVMMismatch},
			{Do: "start_as", ID: "computer-1", Launch: p, Epoch: 1, Boot: 1, WantCode: sc.CodeWrongKind},
			{Do: "stop_body", ID: "service:probe", Launch: sc.ServiceLaunch{Name: "second"}, Epoch: 1, WantCode: sc.CodePrincipalVMMismatch},
			{Do: "restart_body", ID: "service:probe", Launch: sc.ServiceLaunch{Name: "second"}, Epoch: 1, Boot: 1, WantCode: sc.CodePrincipalVMMismatch},
			withAfter(CaseStep{Do: "status", Epoch: 1}, &CaseStatus{Name: "probe", StatusEpoch: 1})}},
		{Name: "two faults: a stale epoch outranks a not-current image", Steps: []CaseStep{
			start(p, 2, 1, ""), {Do: "restart", Epoch: 2, Boot: 1}, start(p2, 1, 2, sc.CodeStaleEpoch)}},
		{Name: "two faults: an invalid launch outranks an undeclared name", Steps: []CaseStep{
			start(caseLaunch("ghost", caseImageProbe, 0, 256, 1), 1, 1, sc.CodeInvalidLaunch)}},
		{Name: "two faults: a missing release outranks a missing jailer", Tweak: func(c *FakeServiceSite) { c.JailerMissing = true }, Steps: []CaseStep{
			ceilImage("probe", caseImageMissing), start(caseLaunch("probe", caseImageMissing, 1, 256, 1), 1, 1, sc.CodeReleaseMissing)}},
		{Name: "two faults: sizes outrank the jailer", Tweak: func(c *FakeServiceSite) { c.JailerMissing = true }, Steps: []CaseStep{
			start(caseLaunch("probe", caseImageProbe, 3, 256, 1), 1, 1, sc.CodeServiceCeilingExceeded), start(p, 1, 1, sc.CodeJailerRequired)}},
		{Name: "a starting record holds its reservation against a second service", Steps: []CaseStep{
			{Do: "die_mid_start", Launch: caseLaunch("probe", caseImageProbe, 1, 512, 1), Epoch: 1, Boot: 1},
			withAfter(CaseStep{Do: "status", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StatusEpoch: 1, CheckBudget: true, MemMiBUsed: 576, DiskGiBUsed: 1}),
			start(caseLaunch("second", caseImageSecond, 1, 512, 1), 1, 1, sc.CodeServiceBudget)}},
		{Name: "another starting service's charge is not yet resident", Tweak: func(c *FakeServiceSite) { c.MemAvailableMiB = 739 }, Steps: []CaseStep{
			{Do: "die_mid_start", Launch: caseLaunch("probe", caseImageProbe, 1, 256, 1), Epoch: 1, Boot: 1},
			start(caseLaunch("second", caseImageSecond, 1, 256, 1), 1, 1, sc.CodeServiceBudget)}},
		{Name: "a stopped service keeps its disk in the budget and gives its memory back", Steps: []CaseStep{
			start(caseLaunch("probe", caseImageProbe, 1, 512, 4), 1, 1, ""), {Do: "stop", Epoch: 1},
			withAfter(CaseStep{Do: "status", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StoppedAt: 1, StatusEpoch: 1, CheckBudget: true, MemMiBUsed: 0, DiskGiBUsed: 4}),
			start(caseLaunch("second", caseImageSecond, 1, 512, 4), 1, 1, "")}},
		{Name: "the data image is neither shrunk nor grown", Steps: []CaseStep{
			start(caseLaunch("probe", caseImageProbe, 1, 256, 2), 1, 1, ""), {Do: "restart", Epoch: 1, Boot: 1},
			replace(caseLaunch("probe", caseImageProbe, 1, 256, 1), 1, 2, 1, sc.CodeDiskShrink),
			replace(caseLaunch("probe", caseImageProbe, 1, 256, 3), 1, 2, 1, sc.CodeDiskShrink),
			replace(caseLaunch("probe", caseImageProbe, 1, 256, 2), 1, 2, 1, "")}},
		{Name: "a restart at the free-disk boundary: an existing image allocates nothing new", Tweak: func(c *FakeServiceSite) { c.FreeDiskGiB = 9 }, Steps: []CaseStep{
			start(caseLaunch("probe", caseImageProbe, 1, 256, 4), 1, 1, ""), {Do: "restart", Epoch: 1, Boot: 1},
			withAfter(replace(caseLaunch("probe", caseImageProbe, 1, 256, 4), 1, 2, 1, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 1, RunningImage: caseImageProbe, StatusEpoch: 1}),
			{Do: "stop", Epoch: 1}, start(caseLaunch("probe", caseImageProbe, 1, 256, 4), 2, 3, "")}},
		{Name: "a first boot at the boundary needs its image's space free", Tweak: func(c *FakeServiceSite) { c.FreeDiskGiB = 8 }, Steps: []CaseStep{
			start(caseLaunch("probe", caseImageProbe, 1, 256, 4), 1, 1, sc.CodeServiceBudget)}},
		{Name: "a crashed service charges disk and no memory; a hold may record it; it recovers when there is room", Steps: []CaseStep{
			start(caseLaunch("probe", caseImageProbe, 1, 512, 1), 1, 1, ""), {Do: "crash", Launch: sc.ServiceLaunch{Name: "probe"}},
			withAfter(CaseStep{Do: "status", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StatusEpoch: 1, CheckBudget: true, MemMiBUsed: 0, DiskGiBUsed: 1}),
			// the supervisor holds it: one idempotent record-epoch restart, memory stays free
			withAfter(CaseStep{Do: "restart", Epoch: 1, Boot: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StatusEpoch: 1, CheckBudget: true, MemMiBUsed: 0, DiskGiBUsed: 1}),
			start(caseLaunch("second", caseImageSecond, 1, 512, 1), 1, 1, ""),
			{Do: "restart", Epoch: 1, Boot: 1},
			replace(caseLaunch("probe", caseImageProbe, 1, 512, 1), 1, 2, 1, sc.CodeServiceBudget),
			withAfter(CaseStep{Do: "status", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StatusEpoch: 1, CheckBudget: true, MemMiBUsed: 576, DiskGiBUsed: 2}),
			{Do: "stop", ID: "service:second", Launch: sc.ServiceLaunch{Name: "second"}, Epoch: 1},
			withAfter(replace(caseLaunch("probe", caseImageProbe, 1, 512, 1), 1, 2, 1, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 2, ObeyedEpoch: 1, RunningImage: caseImageProbe, StatusEpoch: 1, CheckBudget: true, MemMiBUsed: 576, DiskGiBUsed: 2})}},
		{Name: "a tombstone's stop is retried until it lands, and is idempotent once it has", Steps: []CaseStep{
			start(p, 1, 1, ""), {Do: "fail_next_stop", Launch: sc.ServiceLaunch{Name: "probe"}},
			withAfter(CaseStep{Do: "stop", Epoch: 1, WantCode: sc.CodeNotProvenDown}, up),
			withAfter(CaseStep{Do: "stop", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StoppedAt: 1, StatusEpoch: 1}),
			withAfter(CaseStep{Do: "stop", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StoppedAt: 1, StatusEpoch: 1}),
			start(p, 1, 2, sc.CodeBelowStopFloor)}},
		{Name: "a restart's body is validated before the epoch is judged", Steps: []CaseStep{
			start(p, 2, 1, ""), {Do: "restart", Epoch: 1, Boot: 0, WantCode: sc.CodeInvalidLaunch}, {Do: "restart", Epoch: 1, Boot: 1, WantCode: sc.CodeStaleEpoch}}},
		// ---- revision 6: image before record, one lock per service
		{Name: "a failed image creation writes no record, raises no epoch and charges nothing", Steps: []CaseStep{
			{Do: "fail_next_image", Launch: sc.ServiceLaunch{Name: "probe"}},
			withAfter(start(p, 1, 1, sc.CodeImageCreateFailed), &CaseStatus{Name: "probe", StatusEpoch: 1, Phase: sc.PhaseNone, CheckBudget: true, CheckStarted: true}),
			// nothing exists to shrink: a different size is a first boot, and free disk is judged for it
			withAfter(start(caseLaunch("probe", caseImageProbe, 1, 256, 2), 1, 1, ""), &CaseStatus{Name: "probe", Running: true, BootEpoch: 1, ObeyedEpoch: 1, RunningImage: caseImageProbe, StatusEpoch: 1, Phase: sc.PhaseRunning, CheckBudget: true, MemMiBUsed: 320, DiskGiBUsed: 2})}},
		{Name: "a failed image creation leaves free disk untouched: the retry is a first boot at the boundary", Tweak: func(c *FakeServiceSite) { c.FreeDiskGiB = 9 }, Steps: []CaseStep{
			{Do: "fail_next_image", Launch: sc.ServiceLaunch{Name: "probe"}},
			start(caseLaunch("probe", caseImageProbe, 1, 256, 4), 1, 1, sc.CodeImageCreateFailed),
			start(caseLaunch("probe", caseImageProbe, 1, 256, 4), 1, 1, ""),
			{Do: "stop", Epoch: 1}, start(caseLaunch("probe", caseImageProbe, 1, 256, 4), 2, 2, "")}},
		{Name: "a retry, a restart start, a stop and a restart during a boot are answered starting, without effect", Steps: []CaseStep{
			{Do: "hold_next_boot", Launch: sc.ServiceLaunch{Name: "probe"}},
			{Do: "start_async", Launch: p, Epoch: 1, Boot: 1},
			withAfter(CaseStep{Do: "status", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StatusEpoch: 1, Phase: sc.PhaseStarting, CheckBudget: true, MemMiBUsed: 320, DiskGiBUsed: 1}),
			start(p, 1, 1, sc.CodeStarting), start(p, 1, 2, sc.CodeStarting), replace(p, 1, 2, 1, sc.CodeStarting),
			{Do: "stop", Epoch: 1, WantCode: sc.CodeStarting}, {Do: "restart", Epoch: 1, Boot: 1, WantCode: sc.CodeStarting},
			withAfter(CaseStep{Do: "release_boot", Launch: sc.ServiceLaunch{Name: "probe"}}, &CaseStatus{Name: "probe", Running: true, BootEpoch: 1, ObeyedEpoch: 1, RunningImage: caseImageProbe, StatusEpoch: 1, Phase: sc.PhaseRunning, CheckStarted: true, StartedAtMove: 1}),
			start(p, 1, 1, "")}},
		{Name: "a newer-epoch instruction during a boot does not touch the record, and the boot's save is its own", Steps: []CaseStep{
			{Do: "hold_next_boot", Launch: sc.ServiceLaunch{Name: "probe"}},
			{Do: "start_async", Launch: p, Epoch: 1, Boot: 1},
			start(p, 2, 2, sc.CodeStarting), {Do: "stop", Epoch: 2, WantCode: sc.CodeStarting}, {Do: "restart", Epoch: 2, Boot: 1, WantCode: sc.CodeStarting},
			start(p, 0, 2, sc.CodeInvalidLaunch), {Do: "stop", Epoch: 1, WantCode: sc.CodeStarting},
			withAfter(CaseStep{Do: "status", Epoch: 1}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StatusEpoch: 1, Phase: sc.PhaseStarting, CheckStarted: true, StartedAtMove: 1}),
			withAfter(CaseStep{Do: "release_boot", Launch: sc.ServiceLaunch{Name: "probe"}}, &CaseStatus{Name: "probe", Running: true, BootEpoch: 1, ObeyedEpoch: 1, RunningImage: caseImageProbe, StatusEpoch: 1, Phase: sc.PhaseRunning, CheckStarted: true, StartedAtMove: 1}),
			// the newer epoch is then served by the documented recovery
			start(p, 2, 2, sc.CodeAlreadyRunning), {Do: "restart", Epoch: 2, Boot: 1}, replace(p, 2, 2, 1, "")}},
		{Name: "a boot that fails in flight leaves the record stopped, and its retry during the boot was answered starting", Steps: []CaseStep{
			{Do: "hold_next_boot", Launch: sc.ServiceLaunch{Name: "probe"}}, {Do: "fail_next_boot", Launch: sc.ServiceLaunch{Name: "probe"}},
			{Do: "start_async", Launch: p, Epoch: 1, Boot: 1},
			start(p, 1, 1, sc.CodeStarting),
			withAfter(CaseStep{Do: "release_boot", Launch: sc.ServiceLaunch{Name: "probe"}, WantCode: sc.CodeBootFailed}, &CaseStatus{Name: "probe", BootEpoch: 1, ObeyedEpoch: 1, StatusEpoch: 1, Phase: sc.PhaseStopped, CheckBudget: true, MemMiBUsed: 0, DiskGiBUsed: 1})}},
		{Name: "the wire order: the body's id check comes before the id's form", Steps: []CaseStep{
			{Do: "stop_body", ID: "service:../x", Launch: sc.ServiceLaunch{Name: "probe"}, Epoch: 1, WantCode: sc.CodePrincipalVMMismatch},
			{Do: "restart_body", ID: "service:../x", Launch: sc.ServiceLaunch{Name: "probe"}, Epoch: 1, Boot: 1, WantCode: sc.CodePrincipalVMMismatch},
			// a valid service id with a malformed body name: the id check still comes first
			{Do: "stop_body", ID: "service:probe", Launch: sc.ServiceLaunch{Name: "Probe"}, Epoch: 1, WantCode: sc.CodePrincipalVMMismatch},
			{Do: "restart_body", ID: "service:probe", Launch: sc.ServiceLaunch{Name: "Probe"}, Epoch: 1, Boot: 1, WantCode: sc.CodePrincipalVMMismatch}}},
		{Name: "liveness the table refuses: starting+up, running+untracked, stopped+up (a restart of another boot); the restart of the record's boot reaps it with no floor", Steps: []CaseStep{
			{Do: "die_mid_start", Launch: p, Epoch: 1, Boot: 1}, {Do: "live", Launch: sc.ServiceLaunch{Name: "probe"}, Live: sc.LiveUp}, start(p, 1, 1, sc.CodeStarting),
			{Do: "live", Launch: sc.ServiceLaunch{Name: "probe"}, Live: sc.LiveDown}, {Do: "restart", Epoch: 1, Boot: 1},
			{Do: "live", Launch: sc.ServiceLaunch{Name: "probe"}, Live: sc.LiveUp}, replace(p, 1, 2, 1, sc.CodeNotProvenDown),
			{Do: "restart", Epoch: 1, Boot: 9, WantCode: sc.CodeNotProvenDown},
			// S7a: the restart that names the record's boot reaps the process with no floor.
			{Do: "restart", Epoch: 1, Boot: 1},
			withAfter(CaseStep{Do: "status", Epoch: 1}, &CaseStatus{Name: "probe", Running: false, BootEpoch: 1, ObeyedEpoch: 1, StoppedAt: 0, StatusEpoch: 1, Phase: sc.PhaseStopped})}},
	}
}

// RunServiceEndpointCase runs the steps on h (a fresh site configured as
// ServiceCaseSite, then tweaked as the case says) and returns every mismatch;
// empty means the case passed. Every status it reads is checked in full.
func RunServiceEndpointCase(ctx context.Context, h ServiceCaseHarness, c ServiceEndpointCase) []string {
	var bad []string
	site := ServiceCaseSite()
	if c.Tweak != nil {
		c.Tweak(&site)
	}
	ceiling := map[string]string{"probe": caseImageProbe, "second": caseImageSecond}
	launches := map[string]sc.ServiceLaunch{} // the launch each service last booted with, for the digest
	holds := map[string]BootHold{}
	asyncs := map[string]chan error{}
	for i, s := range c.Steps {
		at := fmt.Sprintf("step %d (%s)", i+1, s.Do)
		name := s.Launch.Name
		if name == "" {
			name = "probe"
		}
		id := s.ID
		if id == "" {
			id = sc.ServiceIDPrefix + name
		}
		var err error
		switch s.Do {
		case "start":
			err = h.Start(ctx, s.Epoch, sc.ServiceStartSpec{Launch: s.Launch, BootEpoch: s.Boot, Restart: s.Restart, ReplacesBootEpoch: s.Replaces})
		case "start_as":
			err = h.StartWithID(ctx, id, s.Epoch, sc.ServiceStartSpec{Launch: s.Launch, BootEpoch: s.Boot, Restart: s.Restart, ReplacesBootEpoch: s.Replaces})
		case "stop":
			err = h.Stop(ctx, id, s.Epoch)
		case "stop_body":
			err = h.StopWithBody(ctx, id, name, s.Epoch)
		case "restart":
			err = h.Restart(ctx, id, s.Epoch, s.Boot)
		case "restart_body":
			err = h.RestartWithBody(ctx, id, name, s.Epoch, s.Boot)
		case "status":
			_, err = h.Status(ctx, id, s.Epoch)
		case "crash":
			h.Crash(name)
		case "die_mid_start":
			h.DieMidStart(ctx, s.Epoch, sc.ServiceStartSpec{Launch: s.Launch, BootEpoch: s.Boot})
			launches[name] = s.Launch
		case "ceiling_image":
			h.SetCeilingImage(name, s.Launch.ImageID)
			ceiling[name] = s.Launch.ImageID
		case "live":
			h.SetLive(name, s.Live)
		case "fail_next_boot":
			h.FailNextBoot(name)
		case "fail_next_stop":
			h.FailNextStop(name)
		case "secret":
			h.SetSecret(name, s.Secret, s.Held)
		case "fail_next_image":
			h.FailNextImageCreate(name)
		case "hold_next_boot":
			holds[name] = h.HoldNextBoot(name)
		case "start_async":
			hold := holds[name]
			if hold == nil {
				bad = append(bad, at+": start_async without hold_next_boot")
				continue
			}
			done := make(chan error, 1)
			asyncs[name] = done
			spec := sc.ServiceStartSpec{Launch: s.Launch, BootEpoch: s.Boot, Restart: s.Restart, ReplacesBootEpoch: s.Replaces}
			go func() { done <- h.Start(ctx, s.Epoch, spec) }()
			select {
			case <-hold.InFlight():
			case e := <-done:
				bad = append(bad, fmt.Sprintf("%s: the start ended before its boot was in flight: %v", at, e))
				delete(asyncs, name)
			}
			launches[name] = s.Launch
		case "release_boot":
			done, hold := asyncs[name], holds[name]
			if done == nil || hold == nil {
				bad = append(bad, at+": release_boot with no boot in flight")
				continue
			}
			hold.Release()
			err = <-done
			delete(asyncs, name)
			delete(holds, name)
		default:
			bad = append(bad, at+": unknown step")
			continue
		}
		if (s.Do == "start" || s.Do == "start_as") && (err == nil || sc.CodeOf(err) == sc.CodeBootFailed) {
			launches[name] = s.Launch
		}
		if got := sc.CodeOf(err); got != s.WantCode {
			bad = append(bad, fmt.Sprintf("%s: code %q (%v), want %q", at, got, err, s.WantCode))
		}
		if s.After == nil {
			continue
		}
		w := s.After
		st, err := h.Status(ctx, sc.ServiceIDPrefix+w.Name, w.StatusEpoch)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: status: %v", at, err))
			continue
		}
		if st.Running != w.Running || st.BootEpoch != w.BootEpoch || st.ObeyedEpoch != w.ObeyedEpoch || st.StoppedAt != w.StoppedAt || st.RunningImage != w.RunningImage {
			bad = append(bad, fmt.Sprintf("%s: status running=%v boot=%d obeyed=%d floor=%d image=%q, want running=%v boot=%d obeyed=%d floor=%d image=%q",
				at, st.Running, st.BootEpoch, st.ObeyedEpoch, st.StoppedAt, st.RunningImage, w.Running, w.BootEpoch, w.ObeyedEpoch, w.StoppedAt, w.RunningImage))
		}
		wantDigest := ""
		if w.Running {
			wantDigest = launches[w.Name].Digest()
		}
		if st.Kind != sc.KindService || st.Site != site.ID || st.Healthy != w.Running || st.LaunchDigest != wantDigest || st.CeilingImage != ceiling[w.Name] {
			bad = append(bad, fmt.Sprintf("%s: status kind=%q site=%q healthy=%v digest=%q ceiling=%q, want service %q %v %q %q", at, st.Kind, st.Site, st.Healthy, st.LaunchDigest, st.CeilingImage, site.ID, w.Running, wantDigest, ceiling[w.Name]))
		}
		if st.RunningRelease != "" || st.LaunchRelease != "" || st.GuestRelease != "" {
			bad = append(bad, at+": a service status carries a computer ring release field")
		}
		if st.Budget.MemMiBTotal != site.Ceiling.Budget.MemMiB || st.Budget.DiskGiBTotal != site.Ceiling.Budget.DiskGiB {
			bad = append(bad, fmt.Sprintf("%s: budget totals %+v, want %d MiB and %d GiB", at, st.Budget, site.Ceiling.Budget.MemMiB, site.Ceiling.Budget.DiskGiB))
		}
		if w.Phase != "" && st.Phase != w.Phase {
			bad = append(bad, fmt.Sprintf("%s: phase %q, want %q", at, st.Phase, w.Phase))
		}
		if w.CheckStarted && st.StartedAtMove != w.StartedAtMove {
			bad = append(bad, fmt.Sprintf("%s: started_at_placement_epoch %d, want %d", at, st.StartedAtMove, w.StartedAtMove))
		}
		if w.CheckBudget && (st.Budget.MemMiBUsed != w.MemMiBUsed || st.Budget.DiskGiBUsed != w.DiskGiBUsed) {
			bad = append(bad, fmt.Sprintf("%s: budget used %d MiB %d GiB, want %d MiB %d GiB", at, st.Budget.MemMiBUsed, st.Budget.DiskGiBUsed, w.MemMiBUsed, w.DiskGiBUsed))
		}
	}
	return bad
}
