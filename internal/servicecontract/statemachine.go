package servicecontract

// The state machine of the four service routes (build plan I0.14) as DATA.
// SMStart, SMStop and SMRestart are ordered rows; Decide returns the first row
// whose conditions all match. The real HostController (S2b) and
// FakeServiceEndpoint both call Decide: there is one table, and the plan's
// prose is tested against it independently (statemachine_test.go).
//
// Checks that come BEFORE the table and are not in it: the (op, id, VM id)
// fence, the body checks, the ceiling, the release checks (a refusal there
// leaves the record untouched and the epoch not raised), and `E < O`
// (stale_epoch). Checks AFTER a boot decision: disk_shrink and the budget.
// service_status is read-only, has no row and answers in every state.

// Phases of a service's record at the site.
const (
	PhaseNone     = "none"
	PhaseStarting = "starting"
	PhaseRunning  = "running"
	PhaseStopped  = "stopped"
)

// Liveness, as read for every request (host_ops.go liveState and trackedUp).
const (
	LiveUp        = "up"        // a tracked running VM
	LiveUntracked = "untracked" // a process the manager does not track
	LiveDown      = "down"
	LiveUnknown   = "unknown" // the process table cannot be read
)

// The state-machine operations.
const (
	SMStart   = "service_start"
	SMStop    = "service_stop"
	SMRestart = "service_restart"
)

// Effects of an accepted request.
const (
	EffNone             = "none"                 // success, nothing changes (an idempotent repeat)
	EffBootFirst        = "boot_first"           // admission, then the idempotent image creation, then the record starting (boot b), then the launch; running on success; the record stopped on a failure after the image exists (an image-creation failure is a pre-effect refusal: no record)
	EffBoot             = "boot"                 // boot at b; the record goes starting then running; the obeyed epoch is raised
	EffStopFloor        = "stop_floor"           // stop, prove down, record stopped, floor raised to E
	EffFloorOnly        = "floor_only"           // floor raised to E; no record is created beyond the floor
	EffRecordStoppedFlr = "record_stopped_floor" // record stopped, floor raised to E
	EffStopNoFloor      = "stop_no_floor"        // stop (no marker), prove down, record stopped, NO floor
	EffRecordEpoch      = "record_epoch"         // success; a record already down becomes stopped (a starting or running record with nothing alive releases its reservation), its placement epoch becomes E, no floor
)

// THE RECORD RULES (revision 5), which every effect obeys:
//
//   - A record exists from the moment a boot is accepted (its data image is
//     created then) and is NEVER deleted in slice 1: record and image are the
//     same fact (the budget ledger in ceiling.go relies on it). Phase none means
//     "no record".
//   - The record has a PLACEMENT EPOCH: the epoch of the last instruction that
//     wrote it. Every accepted effect except EffNone and EffFloorOnly writes the
//     record and sets that epoch to E. EffFloorOnly writes no record (there is
//     none) but writes the floor. EVERY accepted effect except EffNone raises
//     the site's obeyed epoch to E (EffFloorOnly included); EffNone changes
//     nothing (it is only reachable at the record's own epoch, where the obeyed
//     epoch already is E). Status reports StartedAtMove, the epoch of the last
//     BOOT, separately; only a boot changes it.
//   - A refusal changes nothing and raises nothing.
//   - THE ORDER OF A BOOT: admission (Admit), then the idempotent creation of
//     the data image, THEN the record is written `starting`, then the VMM is
//     launched. An image-creation failure is a PRE-EFFECT refusal
//     (image_create_failed): no record, no epoch raised, nothing charged; the
//     same start may be retried. So a record exists only with its image.
//   - A boot (EffBootFirst, EffBoot) is accepted when its record is written
//     `starting`: the obeyed epoch is raised then, and the record's boot epoch
//     is b (a later start must name a higher one: BootHigher is b > the
//     record's boot, always true with no record). If the boot then FAILS after
//     a real image exists (jailer, VMM, /health, OOM score, terminal save) the
//     record becomes `stopped` (boot b, epoch E, image kept, no floor), for
//     first boots and restart boots alike; the reservation is released; the
//     obeyed epoch stays raised; the answer is the typed boot_failed, which is
//     an APPLIED failure (servicecontract.Applied): a client reads
//     service_status before it retries. Home recovers by service_restart then
//     service_start{Restart}.
//   - ONE LOCK PER SERVICE NAME (not per host), taken before liveness is read
//     and held through Decide, the image creation, the record write, the VMM
//     launch and the terminal save. A mutating call (start, stop, restart) for
//     the same service that cannot take it is answered `starting` AT ONCE,
//     without waiting and without effect (SMInput.InFlight, the first row of
//     every operation); service_status never takes it and reads the record, whose
//     phase is `starting`. A caller's timeout therefore means only that the
//     caller stopped listening: the boot continues to its terminal save; the
//     retry observes `starting`, then (status) `running` or `stopped`. Because
//     nothing else can write the record while it is held, the terminal save needs
//     no compare-and-set and an older boot cannot overwrite a newer record.
//   - AFTER A CONTROLLER CRASH no lock is held and a `starting` record is
//     resolved only by proving the process down BY THE DERIVED VM ID
//     (service-<name>) before any boot: `unknown` is not_proven_down,
//     `untracked` or `up` is `starting` (the state machine's rows), `down` is
//     recovered by service_restart then service_start{Restart}.
//   - RESIDENCY: a record counts memory only while `starting`, or `running`
//     with its process not proven down; a `running` record whose process is
//     proven down (a crash) is `running` in phase but charges disk only. It
//     holds its place for recovery, not its memory.
//   - A crashed service that the supervisor HOLDS (the restart bound) is left
//     as it is: its memory is already released by residency; the supervisor
//     MAY send one idempotent service_restart(E, boot) (EffRecordEpoch: the
//     record becomes `stopped`, no floor) so that the record says what is true.
//   - An epoch rise recovers by the same two moves for every record: a record
//     that is down at a newer epoch is started with Restart=false (row "new
//     placement epoch") or restarted (service_restart writes the record's epoch)
//     and then started with Restart=true; a record that is up at a newer epoch
//     is answered already_running and recovers by service_restart(E, boot) then
//     service_start{Restart:true, ReplacesBootEpoch: boot}.
//   - A TOMBSTONE'S STOP IS RETRIED until it lands: every pass, for each
//     tombstoned row, the placer reads service_status at the row's epoch and,
//     if the service is running or the site's floor is below the row's epoch,
//     sends service_stop at the row's epoch; a refusal or a transport failure
//     is retried on the next pass. A stop at the same epoch of a service already
//     down at that floor is EffNone, so the retry is idempotent and leaves no
//     second floor.

// Tri is a condition that must hold, must not hold, or does not matter.
type Tri int

const (
	Any Tri = iota
	Yes
	No
)

func (t Tri) matches(b bool) bool { return t == Any || (t == Yes) == b }

// SMInput is what Decide reads. Every field is a fact the site already has.
type SMInput struct {
	Phase           string // PhaseNone..PhaseStopped
	Live            string // LiveUp..LiveUnknown
	FloorAtOrAbove  bool   // F >= E: the stop floor is at or above the instruction's epoch
	NewerEpoch      bool   // E > the record's placement epoch (a record exists)
	Restart         bool   // start: Restart flag
	ReplacesMatches bool   // start: ReplacesBootEpoch == the record's boot
	BootHigher      bool   // start: BootEpoch > the record's boot
	SameBoot        bool   // start: BootEpoch == the record's boot
	SameDigest      bool   // start: the spec's digest == the record's
	BootMatches     bool   // restart: the request's boot_epoch == the record's boot
	InFlight        bool   // a boot of this service is in flight in this controller: its per-service lock is held
}

// SMRow is one row. A nil Phases or Live slice matches any. Answer is "" for
// success, else a refusal code.
type SMRow struct {
	Op     string
	Why    string // the plan's wording, for the reader and for failures
	Phases []string
	Live   []string

	Floor, NewerEpoch, Restart, Replaces, Higher, SameBoot, SameDigest, BootMatches, InFlight Tri

	Answer string
	Effect string // for a success; "" for a refusal
}

func in(set []string, v string) bool {
	if set == nil {
		return true
	}
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}

func (r SMRow) matches(op string, i SMInput) bool {
	return r.Op == op && in(r.Phases, i.Phase) && in(r.Live, i.Live) &&
		r.Floor.matches(i.FloorAtOrAbove) && r.NewerEpoch.matches(i.NewerEpoch) && r.Restart.matches(i.Restart) &&
		r.Replaces.matches(i.ReplacesMatches) && r.Higher.matches(i.BootHigher) && r.SameBoot.matches(i.SameBoot) &&
		r.SameDigest.matches(i.SameDigest) && r.BootMatches.matches(i.BootMatches) && r.InFlight.matches(i.InFlight)
}

// SMDecision is the answer.
type SMDecision struct {
	Code   string // "" is success
	Effect string // EffNone... for a success; "" for a refusal
	Row    int    // index into StateMachine, -1 if no row matched
}

// Decide returns the first matching row's answer. No match is not_proven_down
// with Row -1: a state the table does not name fails closed, and a test
// asserts it never happens over the whole input space.
func Decide(op string, i SMInput) SMDecision {
	for n, r := range StateMachine {
		if r.matches(op, i) {
			return SMDecision{Code: r.Answer, Effect: r.Effect, Row: n}
		}
	}
	return SMDecision{Code: CodeNotProvenDown, Row: -1}
}

func ph(p ...string) []string { return p }

// StateMachine is I0.14. Order is the plan's order of checks.
//
// OPEN POINTS (lead), where the plan's table is silent or two rows overlap and
// the stricter reading was taken:
//  1. starting + up (a tracked VM while the record says starting) is answered
//     `starting` like untracked and unknown.
//  2. running + untracked, and stopped + up/untracked, are not_proven_down.
//  3. running + up + Restart=true with a Replaces that does not match is
//     already_running (the live VM is the stronger fact), not nothing_to_restart.
//  4. A boot that would not raise the boot epoch (b <= the record's) is
//     boot_epoch_held, in every boot row.
//  5. Restart=true at a newer placement epoch than the RECORD's is
//     nothing_to_restart: service_restart first writes the record's epoch
//     (EffRecordEpoch), so the sequence restart, start{Restart} recovers.
//  6. service_restart of a stopped record that is up or untracked is
//     not_proven_down, unless it names the record's boot: then it reaps the
//     process with no floor (S7a), the same stop half a running record gets.
var StateMachine = []SMRow{
	// service_start
	{Op: SMStart, Why: "a boot is in flight (the service's lock is held): answered at once, without effect", InFlight: Yes, Answer: CodeStarting},
	{Op: SMStart, Why: "any | any | F >= E | any", Floor: Yes, Answer: CodeBelowStopFloor},
	{Op: SMStart, Why: "starting | untracked or unknown | any", Phases: ph(PhaseStarting), Live: ph(LiveUntracked, LiveUnknown, LiveUp), Answer: CodeStarting},
	{Op: SMStart, Why: "unknown liveness: every mutating operation", Live: ph(LiveUnknown), Answer: CodeNotProvenDown},
	{Op: SMStart, Why: "none | up/untracked: a process the record does not know", Phases: ph(PhaseNone), Live: ph(LiveUp, LiveUntracked), Answer: CodeNotProvenDown},
	{Op: SMStart, Why: "none | down | r=false: first boot", Phases: ph(PhaseNone), Live: ph(LiveDown), Restart: No, Answer: "", Effect: EffBootFirst},
	{Op: SMStart, Why: "none | down | r=true", Phases: ph(PhaseNone), Restart: Yes, Answer: CodeNothingToRestart},
	{Op: SMStart, Why: "running | up | r=false, same b, same d: the one idempotent repeat", Phases: ph(PhaseRunning), Live: ph(LiveUp), Restart: No, NewerEpoch: No, SameBoot: Yes, SameDigest: Yes, Answer: "", Effect: EffNone},
	{Op: SMStart, Why: "running | up | same b, other d", Phases: ph(PhaseRunning), Live: ph(LiveUp), Restart: No, NewerEpoch: No, SameBoot: Yes, SameDigest: No, Answer: CodeLaunchDigestMismatch},
	{Op: SMStart, Why: "running | up | other b or r=true, or any start at a newer epoch", Phases: ph(PhaseRunning), Live: ph(LiveUp), Answer: CodeAlreadyRunning},
	{Op: SMStart, Why: "running or stopped | untracked, or stopped | up: not proven down", Live: ph(LiveUp, LiveUntracked), Answer: CodeNotProvenDown},
	{Op: SMStart, Why: "any | any | F < E, E > rec.epoch | r=true: a restart is at the epoch obeyed", NewerEpoch: Yes, Restart: Yes, Answer: CodeNothingToRestart},
	{Op: SMStart, Why: "any | any | F < E, E > rec.epoch | r=false, down: a new placement epoch", NewerEpoch: Yes, Restart: No, Higher: Yes, Answer: "", Effect: EffBoot},
	{Op: SMStart, Why: "a new placement epoch with a boot epoch that does not rise", NewerEpoch: Yes, Restart: No, Higher: No, Answer: CodeBootEpochHeld},
	{Op: SMStart, Why: "any | any | any | r=true with p not the record's boot", Restart: Yes, Replaces: No, Answer: CodeNothingToRestart},
	{Op: SMStart, Why: "starting/running/stopped | down | r=false", Restart: No, Answer: CodeRestartRequired},
	{Op: SMStart, Why: "| down | r=true, p == rec.boot, b > rec.boot: boot at b", Restart: Yes, Replaces: Yes, Higher: Yes, Answer: "", Effect: EffBoot},
	{Op: SMStart, Why: "| down | r=true, p == rec.boot, b <= rec.boot", Restart: Yes, Replaces: Yes, Higher: No, Answer: CodeBootEpochHeld},

	// service_stop
	{Op: SMStop, Why: "a boot is in flight (the service's lock is held): answered at once, without effect", InFlight: Yes, Answer: CodeStarting},
	{Op: SMStop, Why: "any | unknown | any", Live: ph(LiveUnknown), Answer: CodeNotProvenDown},
	{Op: SMStop, Why: "any | up/untracked | any: stop, prove down, floor", Live: ph(LiveUp, LiveUntracked), Answer: "", Effect: EffStopFloor},
	{Op: SMStop, Why: "any | down | F >= E: already stopped at this epoch", Live: ph(LiveDown), Floor: Yes, Answer: "", Effect: EffNone},
	{Op: SMStop, Why: "none | down | any: floor only", Phases: ph(PhaseNone), Live: ph(LiveDown), Answer: "", Effect: EffFloorOnly},
	{Op: SMStop, Why: "any | down | F < E: record stopped, floor", Live: ph(LiveDown), Answer: "", Effect: EffRecordStoppedFlr},

	// service_restart
	{Op: SMRestart, Why: "a boot is in flight (the service's lock is held): answered at once, without effect", InFlight: Yes, Answer: CodeStarting},
	{Op: SMRestart, Why: "any | any | F >= E", Floor: Yes, Answer: CodeBelowStopFloor},
	{Op: SMRestart, Why: "none | any | any", Phases: ph(PhaseNone), Answer: CodeNothingToRestart},
	{Op: SMRestart, Why: "any | unknown | any", Live: ph(LiveUnknown), Answer: CodeNotProvenDown},
	{Op: SMRestart, Why: "stopped | up/untracked with rec.boot == b: reap the process, no floor (S7a: a controller crash leaves an orphan beside a stopped record; only a stop with no floor lets the ordinary start follow)", Phases: ph(PhaseStopped), Live: ph(LiveUp, LiveUntracked), BootMatches: Yes, Answer: "", Effect: EffStopNoFloor},
	{Op: SMRestart, Why: "stopped | up/untracked with another boot", Phases: ph(PhaseStopped), Live: ph(LiveUp, LiveUntracked), BootMatches: No, Answer: CodeNotProvenDown},
	{Op: SMRestart, Why: "running | up with process epoch != b", Live: ph(LiveUp, LiveUntracked), BootMatches: No, Answer: CodeStaleEpoch},
	{Op: SMRestart, Why: "starting, running | up/untracked with epoch == b: stop, no floor", Live: ph(LiveUp, LiveUntracked), BootMatches: Yes, Answer: "", Effect: EffStopNoFloor},
	{Op: SMRestart, Why: "starting, running, stopped | down: already down, the recovery path: the record becomes stopped at E", Live: ph(LiveDown), Answer: "", Effect: EffRecordEpoch},
}
