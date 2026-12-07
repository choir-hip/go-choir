// Package handoff is the handoff file of the home switch program (station H1
// of docs/design/home-switch-program-structural-assessment-2026-12-07.md):
// the durable record of which host is home, at which epoch, and which state
// layout is authoritative.
//
// The file has two copies on the root file system and, once the state
// subvolume carries a copy, a third inside it. Every name here (state names,
// operation names, step names, record kinds, copy names) is the name the
// model check uses (lane switch-h0, internal/homeswitch), so a later station
// can replay a model trace against this package.
//
// Nothing here moves state, starts or stops a unit, or is called by a running
// system: it is a library and a command that nothing calls yet.
package handoff

import "fmt"

// State is a handoff state name (the model's TS names, appendix A.2 and A.8).
// StateNone is "no readable copy for this host".
type State string

const (
	StateNone         State = ""
	StateHome         State = "home"
	StateSealing      State = "sealing"
	StateSealed       State = "sealed"
	StateReleasing    State = "releasing"
	StateReleased     State = "released"
	StateRestoring    State = "restoring"
	StateSteppingDown State = "stepping-down"
	StateSite         State = "site"
	StateReceiving    State = "receiving"
	StateReceived     State = "received"
	StateClearing     State = "clearing"
	StateDeclining    State = "declining"
	StateDeclined     State = "declined"
	StateTaking       State = "taking"
	StateCommitted    State = "committed"
	StateUntaking     State = "untaking"
	StateMending      State = "mending"
	StateMoving       State = "moving"
	StateUnmoving     State = "unmoving"
	StateRelaid       State = "relaid"
)

// AllStates lists every state a file may hold, in the model's order.
var AllStates = []State{
	StateHome, StateSealing, StateSealed, StateReleasing, StateReleased,
	StateRestoring, StateSteppingDown, StateSite, StateReceiving, StateReceived,
	StateClearing, StateDeclining, StateDeclined, StateTaking, StateCommitted,
	StateUntaking, StateMending, StateMoving, StateUnmoving, StateRelaid,
}

func (s State) String() string {
	if s == StateNone {
		return "-"
	}
	return string(s)
}

// Valid reports whether s is a state a file may hold.
func (s State) Valid() bool {
	for _, x := range AllStates {
		if x == s {
			return true
		}
	}
	return false
}

// InProgress reports whether s is an in-progress state: one an operation wrote
// first and has not finished (appendix A.5: MAINTENANCE is false in each).
func (s State) InProgress() bool {
	switch s {
	case StateSealing, StateReleasing, StateRestoring, StateSteppingDown,
		StateReceiving, StateClearing, StateDeclining, StateTaking,
		StateUntaking, StateMending, StateMoving, StateUnmoving, StateRelaid, StateCommitted:
		return true
	}
	return false
}

// Layout is the handoff file's layout field: which state layout is
// authoritative (appendix A.8). LayoutNone is a host that has no state (a
// fresh site).
type Layout string

const (
	LayoutNone   Layout = ""
	LayoutDirs   Layout = "dirs"
	LayoutSubvol Layout = "subvol"
)

func (l Layout) String() string {
	if l == LayoutNone {
		return "none"
	}
	return string(l)
}

// Op is an operation name (the model's TOp names).
type Op string

const (
	OpSeal           Op = "seal"
	OpRelease        Op = "release"
	OpRestore        Op = "restore"
	OpStepDown       Op = "step-down"
	OpReceive        Op = "receive"
	OpTake           Op = "take"
	OpDecline        Op = "decline"
	OpMoveState      Op = "move-state"
	OpUnmove         Op = "unmove"
	OpInitHome       Op = "init-home"
	OpRestoreHandoff Op = "restore-handoff"
)

// RecordKind is the kind of the one record an operation is handed (the
// model's TRK names). RecordNone is "no input".
type RecordKind string

const (
	RecordNone     RecordKind = "-"
	RecordSealed   RecordKind = "sealed"
	RecordReceived RecordKind = "received"
	RecordReleased RecordKind = "released"
	RecordDeclined RecordKind = "declined"
	RecordHome     RecordKind = "home"
)

// Record is a record handed to an operation: a replayable input anyone may
// hold, naming the token and the final it vouches for (4.3).
type Record struct {
	Kind  RecordKind
	Token int64
	Final string
}

func (r Record) String() string {
	if r.Kind == "" || r.Kind == RecordNone {
		return "no record"
	}
	return fmt.Sprintf("%s(T=%d,F=%s)", r.Kind, r.Token, r.Final)
}
