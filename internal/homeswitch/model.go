// Package homeswitch is a pure model of the planned switch of home between two
// hosts (docs/design/planned-home-switch-2026-12-06.md): the durable facts both
// hosts hold, the one small action each step is, the decision function that
// maps facts to the next action, and the world those actions and the faults
// act on. Nothing here does I/O and nothing runs it on a host; it exists so a
// model check can try every interleaving of actions, reboots and the
// operator's abort against the invariants of the design.
//
// Naming: host A is the host that becomes home (it starts as a site), host B
// is the host that starts as home. "Old" and "New" name a system by when it is
// activated, not by role: for B the old system is the home role, for A the new
// system is the home role.
package homeswitch

import "fmt"

// FirstEpoch is the epoch "e" of the first attempt. An attempt's e is held in
// Facts.Rec.E (the freeze record); A's claim is e+1, the abort's claim on B is
// e+2, and a later attempt starts from the claim the abort left.
const FirstEpoch = 1

type HostID uint8

const (
	HostA HostID = iota
	HostB
)

func (h HostID) String() string {
	if h == HostA {
		return "A"
	}
	return "B"
}

func (h HostID) site() Site {
	if h == HostA {
		return SiteA
	}
	return SiteB
}

// homeRole is the system a host carries the home units in.
func (h HostID) homeRole() Sys {
	if h == HostA {
		return NewRole
	}
	return OldRole
}

// Site names a host in a claim or in the sites table.
type Site uint8

const (
	SiteNone Site = iota
	SiteB
	SiteA
)

type Phase uint8

const (
	PhaseNone Phase = iota
	PhaseHome
	PhaseQuiesced
	PhasePromoting
)

type ClaimKind uint8

const (
	ClaimAbsent ClaimKind = iota
	ClaimUnparseable
	ClaimOK
)

// Claim is the claim file inside a state subvolume.
type Claim struct {
	Kind  ClaimKind
	Site  Site
	Epoch uint8
	Phase Phase
}

func ok(s Site, epoch uint8, p Phase) Claim { return Claim{ClaimOK, s, epoch, p} }

func (c Claim) is(s Site, epoch uint8, p Phase) bool {
	return c.Kind == ClaimOK && c.Site == s && c.Epoch == epoch && c.Phase == p
}

func (c Claim) String() string {
	switch c.Kind {
	case ClaimAbsent:
		return "absent"
	case ClaimUnparseable:
		return "unparseable"
	}
	site := map[Site]string{SiteNone: "-", SiteA: "node-a", SiteB: "node-b"}[c.Site]
	ph := map[Phase]string{PhaseNone: "-", PhaseHome: "home", PhaseQuiesced: "quiesced", PhasePromoting: "promoting"}[c.Phase]
	return fmt.Sprintf("{%s e%d %s}", site, c.Epoch, ph)
}

// Sys is a host's system: the one it booted into by default (the boot profile)
// or the one running now (the activated system).
type Sys uint8

const (
	OldRole Sys = iota
	NewRole
)

type Unit uint8

const (
	UnitPG Unit = iota
	UnitVmctl
	UnitOthers // every home unit that holds the state open except PostgreSQL and vmctl
)

func (u Unit) String() string { return [...]string{"postgres", "vmctl", "other-home-units"}[u] }

// Copy is a state subvolume and what is inside it.
type Copy struct {
	Present bool
	Claim   Claim
	Data    uint8 // acknowledged client writes the copy holds
	Rev     uint8 // content revision; only host B's is read
	Corrupt bool  // the copy was made from a final that was not whole
	Sites   Site  // who holds home in this copy's sites table
}

// Host is everything durable or running on one host that the switch reads.
type Host struct {
	Copy        Copy
	ReadOnly    bool
	Mounted     bool
	Left        uint8 // left marker epoch; 0 is none
	Boot        Sys   // boot profile
	Cur         Sys   // activated system
	BootID      uint8 // host B only
	PG          bool
	Vmctl       bool
	Others      bool
	OthersStale bool // host A only: the other home units run a binary from before the pointer sync
	PtrSynced   bool // host A only: the service pointers resolve into the new system
}

// Final is the final snapshot on both sides.
type Final struct {
	OnB, OnA   bool
	PinB, PinA bool
	Corrupt    bool
	Clean      bool // PostgreSQL was shut down when it was taken
	Gen        bool // flips with every snapshot: a new snapshot is a new identity
	Rev        uint8
	BootID     uint8
	Data       uint8
	Claim      Claim
	Sites      Site
}

// Heads is heads.json on host B.
type Heads struct {
	Present bool
	BootID  uint8
}

// Record is the freeze record: the attempt's identity and epoch, and each
// host's boot profile and activated system when the freeze was taken.
type Record struct {
	ID, E                    uint8
	ABoot, ACur, BBoot, BCur Sys
}

// Facts are the durable facts on both hosts the program reads. Computers is
// the abstraction of "which computers run where": none or some, running on
// host A's hardware. AUnreach is what the program observes when it cannot
// reach node A: every fact about A, the final's node-A side and the computers
// are then unknown and Next must not read them. Mark is a durable record on
// node B, written before the first write that can give node A a state: while
// it is absent, node A provably holds no state.
type Facts struct {
	A, B        Host
	Final       Final
	Heads       Heads
	Rec         Record
	AbortIntent bool
	Computers   bool
	AUnreach    bool
	Mark        bool
}

func (f *Facts) host(h HostID) *Host {
	if h == HostA {
		return &f.A
	}
	return &f.B
}

// Start is the state before the switch: B is home and serving, A is a site.
func Start() Facts {
	return Facts{
		B: Host{
			Copy:    Copy{Present: true, Claim: ok(SiteB, FirstEpoch, PhaseHome), Sites: SiteB},
			Mounted: true, Boot: OldRole, Cur: OldRole,
			PG: true, Vmctl: true, Others: true,
		},
		A:         Host{Boot: OldRole, Cur: OldRole},
		Computers: true,
		Rec:       Record{ID: 1, E: FirstEpoch},
	}
}

// Freeze is the freeze of a new attempt: it records the systems, takes the
// epoch from node B's home claim, and deletes the previous attempt's files
// (heads, final, mark, abort intent). Left markers and claims stay: older
// markers never match the new epoch.
func Freeze(f Facts) Facts {
	f.Rec = Record{ID: f.Rec.ID + 1, E: f.B.Copy.Claim.Epoch,
		ABoot: f.A.Boot, ACur: f.A.Cur, BBoot: f.B.Boot, BCur: f.B.Cur}
	f.Heads, f.Final, f.Mark, f.AbortIntent = Heads{}, Final{}, false, false
	return f
}

// view is what Next may read: with node A unreachable, nothing about it.
func (f Facts) view() Facts {
	if f.AUnreach {
		f.A = Host{}
		f.Final.OnA, f.Final.PinA = false, false
		f.Computers = false
	}
	return f
}

// ---------------------------------------------------------------------------
// Actions: one durable write, or one start, stop or activation.

type Kind uint8

const (
	KStopComputers Kind = iota + 1
	KStartComputers
	KWriteClaim
	KWriteHeads
	KStopUnit
	KStartUnit
	KSnapFinal
	KShipFinal
	KWriteLeft
	KSetRO
	KUnmount
	KProfile
	KActivate
	KSnapshotA
	KDeleteStateA
	KAdoptHome
	KSyncPtrs
	KWriteAbort
	KClearAbort
	KMount
	KWriteMark
)

// Action is a single effect. It is comparable, so it can sit in a state key.
type Action struct {
	Kind  Kind
	Host  HostID
	Unit  Unit
	Claim Claim
	Arg   uint8 // epoch, or 0/1 for a flag, or a Sys
}

func StopComputers() Action  { return Action{Kind: KStopComputers} }
func StartComputers() Action { return Action{Kind: KStartComputers} }
func WriteClaim(h HostID, c Claim) Action {
	return Action{Kind: KWriteClaim, Host: h, Claim: c}
}
func WriteHeads() Action                 { return Action{Kind: KWriteHeads, Host: HostB} }
func StopUnit(h HostID, u Unit) Action   { return Action{Kind: KStopUnit, Host: h, Unit: u} }
func StartUnit(h HostID, u Unit) Action  { return Action{Kind: KStartUnit, Host: h, Unit: u} }
func SnapFinal() Action                  { return Action{Kind: KSnapFinal, Host: HostB} }
func ShipFinal() Action                  { return Action{Kind: KShipFinal, Host: HostA} }
func WriteLeft(h HostID, e uint8) Action { return Action{Kind: KWriteLeft, Host: h, Arg: e} }
func SetRO(h HostID, ro bool) Action {
	a := Action{Kind: KSetRO, Host: h}
	if ro {
		a.Arg = 1
	}
	return a
}
func Unmount(h HostID) Action        { return Action{Kind: KUnmount, Host: h} }
func Profile(h HostID, s Sys) Action { return Action{Kind: KProfile, Host: h, Arg: uint8(s)} }
func Activate(h HostID) Action       { return Action{Kind: KActivate, Host: h} }
func SnapshotA() Action              { return Action{Kind: KSnapshotA, Host: HostA} }
func DeleteStateA() Action           { return Action{Kind: KDeleteStateA, Host: HostA} }
func AdoptHome() Action              { return Action{Kind: KAdoptHome, Host: HostA} }
func SyncPtrs() Action               { return Action{Kind: KSyncPtrs, Host: HostA} }
func ClearAbort() Action             { return Action{Kind: KClearAbort, Host: HostB} }
func Mount(h HostID) Action          { return Action{Kind: KMount, Host: h} }
func WriteMark() Action              { return Action{Kind: KWriteMark, Host: HostB} }
func WriteAbort() Action             { return Action{Kind: KWriteAbort, Host: HostB} }

func (a Action) String() string {
	switch a.Kind {
	case KStopComputers:
		return "stop-computers"
	case KStartComputers:
		return "start-computers"
	case KWriteClaim:
		return fmt.Sprintf("write-claim(%s %s)", a.Host, a.Claim)
	case KWriteHeads:
		return "write-heads(B)"
	case KStopUnit:
		return fmt.Sprintf("stop(%s %s)", a.Host, a.Unit)
	case KStartUnit:
		return fmt.Sprintf("start(%s %s)", a.Host, a.Unit)
	case KSnapFinal:
		return "snapshot-final(B)"
	case KShipFinal:
		return "ship-final(A)"
	case KWriteLeft:
		return fmt.Sprintf("write-left-marker(%s e%d)", a.Host, a.Arg)
	case KSetRO:
		return fmt.Sprintf("set-read-only(%s %v)", a.Host, a.Arg == 1)
	case KUnmount:
		return fmt.Sprintf("unmount(%s)", a.Host)
	case KProfile:
		return fmt.Sprintf("boot-profile(%s -> %s)", a.Host, [...]string{"old", "new"}[a.Arg])
	case KActivate:
		return fmt.Sprintf("activate(%s)", a.Host)
	case KSnapshotA:
		return "snapshot-final-into-@state(A)"
	case KDeleteStateA:
		return "delete-@state(A)"
	case KAdoptHome:
		return "adopt-home(A)"
	case KSyncPtrs:
		return "sync-service-pointers(A)"
	case KWriteAbort:
		return "write-abort-intent"
	case KClearAbort:
		return "delete-abort-intent"
	case KMount:
		return fmt.Sprintf("mount(%s)", a.Host)
	case KWriteMark:
		return "write-promote-mark(B)"
	}
	return fmt.Sprintf("action(%d)", a.Kind)
}

// ---------------------------------------------------------------------------
// Decisions.

type DecKind uint8

const (
	DecInvalid DecKind = iota // the zero value is never a decision
	DecDo                     // run Script in order; each action is one crash point
	DecDone                   // terminal: nothing left to do
	DecRefuse                 // refuse and print
	DecWait                   // node A cannot be reached: print the instruction and wait
)

type Reason uint8

const (
	ReasonNone Reason = iota
	ReasonEpochRange
	ReasonClaimUnreadable
	ReasonAHomeSitesB     // cA = home and sites = node-b
	ReasonAClaimNoMarker  // @stateA with a node-a claim and lB none
	ReasonBHomeFenced     // cB = home and lB at its epoch
	ReasonBootANewNoClaim // bootA = S_A with cA absent or naming node-b
	ReasonLeftAWithBootA  // lA = e+1 with bootA = S_A
	ReasonAbortPastPONR   // abort intent with bootA = S_A (added: the design says no exit after the point of no return)
	ReasonUnmatched       // no row matches (not listed by the design)
	ReasonSystemChanged   // a host's system or boot profile differs from the freeze record (checkpoints only)
	ReasonCopyCorrupt     // node A's copy fails its check past the point of no return
	ReasonWaitA           // node A unreachable: wait
)

func (r Reason) String() string {
	return [...]string{"none", "epoch-outside-e..e+2", "claim-unreadable", "A-home-but-sites-says-B",
		"A-claims-node-a-but-B-has-no-left-marker", "B-home-but-left-marker-at-its-epoch",
		"A-boots-new-system-without-promoting-claim", "A-left-marker-with-A-on-new-system",
		"abort-requested-after-point-of-no-return", "no-row-matches",
		"system-differs-from-freeze-record", "node-A-copy-corrupt-past-point-of-no-return", "wait-for-node-A"}[r]
}

// Refusal is "refuse and print": the reason and what the operator is told.
type Refusal struct {
	Reason      Reason
	Instruction string
}

// Decision is what Next returns: an action sequence, done, or a refusal.
// A script of more than one action is an ordering the program runs without
// reading the facts again unless it is interrupted; Next of this package
// always returns one action.
type Decision struct {
	Kind    DecKind
	Script  []Action
	Refusal Refusal
}

func do(a ...Action) Decision { return Decision{Kind: DecDo, Script: a} }
func done() Decision          { return Decision{Kind: DecDone} }

var instructions = map[Reason]string{
	ReasonEpochRange:      "print both hosts' claims and left markers; an epoch outside e..e+2 means another switch ran or a file was edited; do nothing until the owner reads them",
	ReasonClaimUnreadable: "print the claim file of the host; a state subvolume without a readable claim is not one this procedure made; do nothing until the owner reads it",
	ReasonAHomeSitesB:     "print the facts; node A claims home but its database says node B holds it; do nothing and ask the owner",
	ReasonAClaimNoMarker:  "print the facts; node A's copy claims node-a while node B has no left marker, so two copies may be admitted; stop all home units on A and ask the owner",
	ReasonBHomeFenced:     "print the facts; node B claims home at an epoch its own left marker fences; it will not start; ask the owner",
	ReasonBootANewNoClaim: "print the facts; node A boots the new system without a promoting claim for itself; the system was changed outside the procedure; ask the owner",
	ReasonLeftAWithBootA:  "print the facts; node A is fenced by an abort but boots the new system; the system was changed outside the procedure; ask the owner",
	ReasonAbortPastPONR:   "print the facts; the point of no return has passed, so there is no abort; fix forward only",
	ReasonUnmatched:       "print the facts; no row of the resume function matches; ask the owner",
	ReasonSystemChanged:   "print which system or boot profile differs from the freeze record; a system was changed outside the procedure; do nothing until the owner has read it",
	ReasonCopyCorrupt:     "print the facts; node A's copy fails its check after the point of no return; do not start vmctl or write claim home; re-promote from the pinned final before any client is directed to node A (section 7), or ask the owner",
	ReasonWaitA:           "node A cannot be reached; print the facts read from node B; wait until node A answers; do not promote node B (D9)",
}

func wait() Decision {
	return Decision{Kind: DecWait, Refusal: Refusal{Reason: ReasonWaitA, Instruction: instructions[ReasonWaitA]}}
}

func refuse(r Reason) Decision {
	return Decision{Kind: DecRefuse, Refusal: Refusal{Reason: r, Instruction: instructions[r]}}
}

// ---------------------------------------------------------------------------
// The fence and the world's response to actions.

// admitsPG is the fence for PostgreSQL: the state is a read-write mountpoint,
// the claim parses and names this host, its phase is home or promoting, and no
// left marker is at the claim's epoch or above.
func admitsPG(h *Host, id HostID) bool {
	c := h.Copy.Claim
	return h.Copy.Present && !h.ReadOnly && c.Kind == ClaimOK && c.Site == id.site() &&
		(c.Phase == PhaseHome || c.Phase == PhasePromoting) && h.Left < c.Epoch
}

// admitsVmctl is the fence for home's vmctl: the phase must be home.
func admitsVmctl(h *Host, id HostID) bool {
	c := h.Copy.Claim
	return admitsPG(h, id) && c.Phase == PhaseHome
}

// Admittable is whether the fence would admit PostgreSQL on this host if it
// were started now, ignoring the mount.
func Admittable(f Facts, id HostID) bool { return admitsPG(f.host(id), id) }

// startHome starts, on a host running its home-role system, every home unit
// that is not running. PostgreSQL and vmctl are behind the fence; the other
// home units are not.
func startHome(f *Facts, id HostID) {
	h := f.host(id)
	if h.Cur != id.homeRole() || !h.Copy.Present {
		return
	}
	h.Mounted = true
	if !h.PG && admitsPG(h, id) {
		h.PG = true
		if id == HostB {
			h.Copy.Rev++
		}
	}
	if !h.Vmctl && admitsVmctl(h, id) {
		h.Vmctl = true
	}
	if !h.Others {
		h.Others = true
		if id == HostA {
			h.OthersStale = !h.PtrSynced
		}
		if id == HostB && !h.ReadOnly {
			h.Copy.Rev++
		}
	}
}

// Boot is what a host does when it is rebooted: it activates its boot profile,
// starts nothing it should not, and then starts what its system says, behind
// the fence. A reboot of A also kills the computers.
func Boot(f Facts, id HostID) Facts {
	h := f.host(id)
	h.Cur = h.Boot
	h.PG, h.Vmctl, h.Others, h.OthersStale = false, false, false, false
	h.Mounted = false
	if id == HostB {
		h.BootID++
	} else {
		f.Computers = false
	}
	startHome(&f, id)
	return f
}

// aBound is whether an action needs node A to answer: a write or unit change
// on node A, anything that sends to or snapshots on node A, and the computers,
// which run on node A's hardware.
func aBound(a Action) bool {
	switch a.Kind {
	case KStopComputers, KStartComputers, KShipFinal, KSnapshotA, KDeleteStateA, KAdoptHome, KSyncPtrs:
		return true
	}
	return a.Host == HostA
}

// anyUnit reports whether any home unit holds the host's state open.
func anyUnit(h *Host) bool { return h.PG || h.Vmctl || h.Others }

// Apply returns the facts after a successful action. An action whose
// precondition does not hold changes nothing: Apply returns f unchanged, and a
// caller that finds the result equal to f has found an action without effect.
func Apply(f Facts, a Action) Facts {
	if f.AUnreach && aBound(a) {
		return f
	}
	h := f.host(a.Host)
	switch a.Kind {
	case KStopComputers:
		f.Computers = false
	case KStartComputers:
		if (f.B.Vmctl && f.B.Copy.Claim.Phase == PhaseHome) || (f.A.Vmctl && f.A.Copy.Claim.Phase == PhaseHome) {
			f.Computers = true
		}
	case KMount:
		if h.Copy.Present && !h.Mounted {
			h.Mounted = true
		}
	case KWriteMark:
		f.Mark = true
	case KWriteClaim:
		// the claim is read at <STATE>: node B writes it through the mount;
		// node A's copy is written through the top-level mount before it is home's
		if h.Copy.Present && !h.ReadOnly && (a.Host == HostA || h.Mounted) {
			h.Copy.Claim = a.Claim
			if a.Host == HostB {
				h.Copy.Rev++
			}
		}
	case KWriteHeads:
		if f.B.PG && !f.B.Vmctl && !f.B.Others {
			f.Heads = Heads{true, f.B.BootID}
		}
	case KStopUnit:
		switch a.Unit {
		case UnitPG:
			h.PG = false
		case UnitVmctl:
			h.Vmctl = false
		case UnitOthers:
			h.Others = false
			h.OthersStale = false
		}
	case KStartUnit:
		if h.Cur != a.Host.homeRole() || !h.Copy.Present {
			break
		}
		switch a.Unit {
		case UnitPG:
			if !h.PG && admitsPG(h, a.Host) {
				h.Mounted = true
				h.PG = true
				if a.Host == HostB {
					h.Copy.Rev++
				}
			}
		case UnitVmctl:
			if !h.Vmctl && admitsVmctl(h, a.Host) {
				h.Mounted = true
				h.Vmctl = true
			}
		case UnitOthers:
			if !h.Others {
				h.Mounted = true
				h.Others = true
				if a.Host == HostA {
					h.OthersStale = !h.PtrSynced
				}
				if a.Host == HostB && !h.ReadOnly {
					h.Copy.Rev++
				}
			}
		}
	case KSnapFinal:
		if f.B.Copy.Present {
			f.Final = Final{Gen: !f.Final.Gen, OnB: true, PinB: true, Clean: !f.B.PG, Rev: f.B.Copy.Rev,
				BootID: f.B.BootID, Data: f.B.Copy.Data, Claim: f.B.Copy.Claim, Sites: f.B.Copy.Sites}
		}
	case KShipFinal:
		if f.Final.OnB {
			f.Final.OnA, f.Final.PinA = true, true
		}
	case KWriteLeft:
		h.Left = a.Arg
	case KSetRO:
		if h.Copy.Present {
			h.ReadOnly = a.Arg == 1
		}
	case KUnmount:
		if h.Mounted && !anyUnit(h) {
			h.Mounted = false
		}
	case KProfile:
		h.Boot = Sys(a.Arg)
	case KActivate:
		if h.Cur == h.Boot {
			break
		}
		h.Cur = h.Boot
		if h.Cur != a.Host.homeRole() {
			h.PG, h.Vmctl, h.Others, h.OthersStale = false, false, false, false
			h.Mounted = false
		} else {
			startHome(&f, a.Host)
		}
	case KSnapshotA:
		if f.Final.OnA && !f.A.Copy.Present {
			f.A.Copy = Copy{Present: true, Claim: f.Final.Claim, Data: f.Final.Data, Rev: f.Final.Rev,
				Corrupt: f.Final.Corrupt || !f.Final.Clean, Sites: f.Final.Sites}
			f.A.ReadOnly, f.A.Mounted = false, false
		}
	case KDeleteStateA:
		if f.A.Copy.Present {
			f.A.Copy = Copy{}
			f.A.ReadOnly, f.A.Mounted = false, false
			f.A.PG, f.A.Vmctl, f.A.Others, f.A.OthersStale = false, false, false, false
		}
	case KAdoptHome:
		if f.A.PG && f.A.Copy.Present && f.A.Copy.Sites != SiteA {
			f.A.Copy.Sites = SiteA
		}
	case KSyncPtrs:
		f.A.PtrSynced = true
	case KWriteAbort:
		f.AbortIntent = true
	case KClearAbort:
		f.AbortIntent = false
	}
	return f
}
