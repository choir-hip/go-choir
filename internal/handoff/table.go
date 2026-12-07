package handoff

import (
	"errors"
	"fmt"
)

// Verdict is the verdict column of appendix A.2.
type Verdict string

const (
	VerdictRun     Verdict = "run"     // the steps from Start
	VerdictReprint Verdict = "reprint" // exit 0, the stored record, nothing changed
	VerdictNoop    Verdict = "noop"    // exit 0, the state printed, nothing changed
)

// TokenRule is how an input record's token is compared with the file's.
type TokenRule string

const (
	TokenAny TokenRule = ""   // no record, or the record's token is not compared
	TokenEq  TokenRule = "eq" // A.2: a token other than H.token is refused
	TokenGE  TokenRule = "ge" // receive in site(t): T >= t
	TokenGT  TokenRule = "gt" // receive in declined(t): T > t
)

// AcceptRow is one row of the transition tables of appendix A.2 and A.8: what
// an operation does in a state. Every pair not listed is refused (exit 3,
// nothing changed). Rows are keyed by the state, the operation, the record
// kind and (for the two rows of move-state in home, and the dirs-only rows)
// the layout; the chain column of A.2 is a label, not an input.
type AcceptRow struct {
	State   State
	Op      Op
	Input   RecordKind
	Verdict Verdict
	Start   string // the step the run begins at; "" for reprint and noop
	EndsIn  State  // "" for reprint and noop (the same state)
	// Layouts the row accepts. A.2's rows accept a host with no state
	// (LayoutNone) or the subvolume layout; A.8 says seal, step-down and
	// receive are refused on home(e) of layout dirs.
	Layouts []Layout
	Token   TokenRule
	// FEqual: the record's final must equal the one the file stores.
	FEqual bool
}

var (
	lyA2   = []Layout{LayoutNone, LayoutSubvol}
	lyAny  = []Layout{LayoutNone, LayoutDirs, LayoutSubvol}
	lyDirs = []Layout{LayoutDirs}
	lySub  = []Layout{LayoutSubvol}
	lyNone = []Layout{LayoutNone}
)

// AcceptRows is the one transition table of acceptance: appendix A.2 followed
// by the rows of A.8. A test requires every row of the model's table to be in
// it (testdata/model-rows.txt).
var AcceptRows = []AcceptRow{
	// A.2
	{StateHome, OpSeal, RecordNone, VerdictRun, "s0", StateSealed, lySub, TokenAny, false},
	{StateSealing, OpRestore, RecordNone, VerdictRun, "r0", StateHome, lyA2, TokenAny, false},
	{StateSealed, OpSeal, RecordNone, VerdictReprint, "", StateNone, lyA2, TokenAny, false},
	{StateSealed, OpRelease, RecordReceived, VerdictRun, "l0", StateReleased, lyA2, TokenEq, true},
	{StateSealed, OpRestore, RecordNone, VerdictRun, "r0", StateHome, lyA2, TokenAny, false},
	{StateReleasing, OpRelease, RecordNone, VerdictRun, "l1", StateReleased, lyA2, TokenAny, false},
	{StateReleased, OpRelease, RecordNone, VerdictReprint, "", StateNone, lyA2, TokenAny, false},
	{StateReleased, OpRestore, RecordDeclined, VerdictRun, "r0", StateHome, lyA2, TokenEq, true},
	{StateReleased, OpStepDown, RecordHome, VerdictRun, "d0", StateSite, lyA2, TokenEq, false},
	{StateRestoring, OpRestore, RecordNone, VerdictRun, "r1", StateHome, lyA2, TokenAny, false},
	{StateSteppingDown, OpStepDown, RecordNone, VerdictRun, "d1a", StateSite, lyA2, TokenAny, false},
	{StateSite, OpStepDown, RecordNone, VerdictNoop, "", StateNone, lyA2, TokenAny, false},
	{StateSite, OpReceive, RecordSealed, VerdictRun, "v0", StateReceived, lyA2, TokenGE, false},
	{StateReceiving, OpDecline, RecordNone, VerdictRun, "n0", StateSite, lyA2, TokenAny, false},
	{StateClearing, OpDecline, RecordNone, VerdictRun, "n1", StateSite, lyA2, TokenAny, false},
	{StateReceived, OpReceive, RecordSealed, VerdictReprint, "", StateNone, lyA2, TokenEq, true},
	{StateReceived, OpTake, RecordReleased, VerdictRun, "k0", StateHome, lyA2, TokenEq, true},
	{StateTaking, OpDecline, RecordNone, VerdictRun, "u0", StateReceived, lyA2, TokenAny, false},
	{StateUntaking, OpDecline, RecordNone, VerdictRun, "u1", StateReceived, lyA2, TokenAny, false},
	{StateMending, OpTake, RecordNone, VerdictRun, "k10b", StateHome, lyA2, TokenAny, false},
	{StateReceived, OpDecline, RecordNone, VerdictRun, "n0", StateDeclined, lyA2, TokenAny, false},
	{StateDeclining, OpDecline, RecordNone, VerdictRun, "n1", StateDeclined, lyA2, TokenAny, false},
	{StateDeclined, OpReceive, RecordSealed, VerdictRun, "v0", StateReceived, lyA2, TokenGT, false},
	{StateDeclined, OpDecline, RecordNone, VerdictReprint, "", StateNone, lyA2, TokenAny, false},
	{StateCommitted, OpTake, RecordNone, VerdictRun, "k6", StateHome, lyA2, TokenAny, false},
	{StateHome, OpTake, RecordNone, VerdictReprint, "", StateNone, lyAny, TokenAny, false}, // the model accepts it on layout dirs too
	// A.8 (window 1, +w1e)
	{StateNone, OpInitHome, RecordNone, VerdictRun, "i0", StateHome, lyNone, TokenAny, false},
	{StateNone, OpRestoreHandoff, RecordNone, VerdictRun, "r0h", StateRelaid, lyNone, TokenAny, false},
	{StateHome, OpMoveState, RecordNone, VerdictRun, "m0", StateMoving, lyDirs, TokenAny, false},
	{StateMoving, OpUnmove, RecordNone, VerdictRun, "x0", StateHome, lyDirs, TokenAny, false},
	{StateUnmoving, OpUnmove, RecordNone, VerdictRun, "x1", StateHome, lyDirs, TokenAny, false},
	{StateHome, OpUnmove, RecordNone, VerdictRun, "x6", StateNone, lyDirs, TokenAny, false},
	{StateRelaid, OpMoveState, RecordNone, VerdictRun, "m12b", StateHome, lySub, TokenAny, false}, // c3_pending: m12b first
	{StateRelaid, OpMoveState, RecordNone, VerdictRun, "m13", StateHome, lySub, TokenAny, false},  // settled
	{StateHome, OpMoveState, RecordNone, VerdictRun, "m13", StateNone, lySub, TokenAny, false},
}

// Reason codes of a refusal. They are stable: a station and a test may
// compare them.
const (
	ReasonNoCopy       = "no-readable-copy"       // F5: every operation but the two repairs needs a readable file
	ReasonForeign      = "foreign-host"           // F5, F7: the file names another host
	ReasonNotAccepted  = "not-accepted"           // A.2: the pair is not a row
	ReasonLayout       = "layout"                 // A.8: the layout does not allow the row
	ReasonToken        = "token"                  // F1: a token other than the file's
	ReasonFinal        = "final"                  // the record's final differs from the stored one
	ReasonRecordKind   = "record-kind"            // the record is not the kind the row takes
	ReasonCopyExists   = "readable-copy-exists"   // a repair with a readable file
	ReasonUnsupported  = "unsupported-version"    // a copy of a format this build cannot read
	ReasonConflict     = "copies-conflict"        // two whole copies, one sequence number, two bodies
	ReasonEdge         = "no-such-transition"     // a durable write the table does not allow
	ReasonInvalidFile  = "invalid-file"           // a file that breaks an invariant of the format
	ReasonFactUnknown  = "fact-unknown"           // a reading that cannot be made refuses (4.5, 12)
	ReasonNotInplace   = "not-inplace"            // init-home: the old layout is not proven in place
	ReasonStateExists  = "state-subvolume-exists" // init-home: a subvolume at w_path
	ReasonMountedState = "state-place-mounted"    // init-home: something mounted at the state's place
	ReasonNoStateCopy  = "no-copy-in-state"       // restore-handoff: no whole copy inside the state
	ReasonStateCopy    = "state-copy-refused"     // restore-handoff: the copy is stale, foreign or in another state
	ReasonPoints       = "no-mount-points"        // restore-handoff: the mount points are not there
	ReasonNoSubvolume  = "no-state-subvolume"     // restore-handoff: no subvolume at w_path
	ReasonClaim        = "claim"                  // restore-handoff: the claim does not read (me, token, home)
	ReasonLeftMarker   = "left-marker"            // restore-handoff: a left marker exists
	ReasonNotMounted   = "state-not-mounted"      // restore-handoff: W is mounted nowhere
	ReasonNotW         = "state-mount-is-not-w"   // restore-handoff: what is mounted is not the subvolume at w_path (a snapshot, a copy)
	ReasonStateRO      = "state-read-only"        // restore-handoff: the mount or the subvolume is read-only, or was received
	ReasonIdentity     = "state-identity"         // restore-handoff: the copy does not record this subvolume's uuid
	ReasonStaleSeq     = "stale-sequence"         // restore-handoff: a root copy proves a higher sequence than the copy inside the state
	ReasonBadValue     = "bad-value"              // a verb was given a value the field does not take
	ReasonIncomplete   = "incomplete"             // a write whose preconditions in the file are not all recorded
	ReasonLockFD       = "lock-descriptor"        // --lock-held names a descriptor that is not this host's lock, held
	ReasonStaleRead    = "stale-read"             // a write derived from a file that is no longer the current one
	ReasonUnreadable   = "unreadable-copy"        // a repair over a torn copy whose bytes could not be read: it is not replaced
	ReasonNoStateDir   = "no-state-dir"           // a write that must rewrite the copy inside W and was not told where W is
	ReasonNoLock       = "no-lock"                // a write without the host lock held by this process
	ReasonInProgress   = "in-progress-lost"       // both root copies lost in moving or unmoving: the owner's repair
	ReasonPending      = "c3-pending"             // a write that is not deferred while c3_pending is set, or a reader that needs it clear
	ReasonOwnerRepair  = "owner-repair"           // one root lost in an in-progress or pending state, or roots two writes apart: the owner's repair
)

// Refusal is an operation or a write the tables do not allow: exit 3 before
// the first durable write of an operation (appendix A.3). It carries a stable
// reason code and a message.
type Refusal struct {
	Reason string
	Msg    string
}

func (r *Refusal) Error() string { return fmt.Sprintf("refused (%s): %s", r.Reason, r.Msg) }

func refuse(reason, format string, a ...any) error {
	return &Refusal{Reason: reason, Msg: fmt.Sprintf(format, a...)}
}

// RefusalReason returns the reason code of err if it is a Refusal, else "".
func RefusalReason(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Reason
	}
	return ""
}

// Decision is what Accept says: the row that governs.
type Decision struct {
	Row AcceptRow
}

// Accept applies appendix A.2 and A.8 to the file, the host's own name, the
// operation and the record handed in. h is nil when the host has no readable
// copy. It reads nothing else, and decides nothing but the row: the steps are
// the operation's own. Every pair not in AcceptRows is refused.
func Accept(h *File, me string, op Op, rec Record) (Decision, error) {
	if rec.Kind == "" {
		rec.Kind = RecordNone
	}
	if h == nil {
		for _, row := range AcceptRows {
			if row.State == StateNone && row.Op == op {
				return Decision{row}, nil // the repairs' own preconditions are theirs (repair.go)
			}
		}
		return Decision{}, refuse(ReasonNoCopy, "no readable handoff file: only init-home and restore-handoff are accepted")
	}
	if h.Host != me {
		return Decision{}, refuse(ReasonForeign, "the handoff file names host %q, this host is %q", h.Host, me)
	}
	if op == OpInitHome || op == OpRestoreHandoff {
		return Decision{}, refuse(ReasonCopyExists, "%s is accepted only with no readable copy; this host's file reads %s(%d)", op, h.State, h.Token)
	}
	var seen bool
	var lastErr error
	for _, row := range AcceptRows {
		if row.State != h.State || row.Op != op || row.State == StateNone {
			continue
		}
		seen = true
		if row.Input != rec.Kind {
			lastErr = refuse(ReasonRecordKind, "%s in %s(%d) takes %s, not %s", op, h.State, h.Token, row.Input, rec.Kind)
			continue
		}
		if row.State == StateRelaid && row.Op == OpMoveState {
			if row.Start == "m12b" && !h.C3Pending {
				lastErr = refuse(ReasonNotAccepted, "m12b runs only with c3_pending set")
				continue
			}
			if row.Start == "m13" && h.C3Pending {
				lastErr = refuse(ReasonPending, "c3_pending is set: m12b runs before m13")
				continue
			}
		}
		okLayout := false
		for _, l := range row.Layouts {
			if l == h.Layout {
				okLayout = true
			}
		}
		if !okLayout {
			lastErr = refuse(ReasonLayout, "%s in %s of layout %s is refused", op, h.State, h.Layout)
			continue
		}
		switch row.Token {
		case TokenEq:
			if rec.Token != h.Token {
				lastErr = refuse(ReasonToken, "the record's token %d is not the file's %d", rec.Token, h.Token)
				continue
			}
		case TokenGE:
			if rec.Token < h.Token {
				lastErr = refuse(ReasonToken, "the record's token %d is below the file's %d", rec.Token, h.Token)
				continue
			}
		case TokenGT:
			if rec.Token <= h.Token {
				lastErr = refuse(ReasonToken, "the record's token %d is not above the declined %d", rec.Token, h.Token)
				continue
			}
		}
		if row.FEqual && rec.Final != h.F && rec.Final != h.FinalID {
			lastErr = refuse(ReasonFinal, "the record's final %q is not the stored one", rec.Final)
			continue
		}
		return Decision{row}, nil
	}
	if seen && lastErr != nil {
		return Decision{}, lastErr
	}
	return Decision{}, refuse(ReasonNotAccepted, "%s is not accepted in %s(%d) of layout %s", op, h.State, h.Token, h.Layout)
}

// TokenFn names how an edge changes the token.
type TokenFn string

const (
	TokSame  TokenFn = ""     // unchanged
	TokPlus1 TokenFn = "+1"   // seal s0 mints T = t+1; restore r6 leaves node B at T+1
	TokSet   TokenFn = "set"  // receive v0 takes the record's T (checked against the row's rule)
	TokFrom  TokenFn = "init" // init-home and restore-handoff: the epoch handed in or read
)

// Edge is one durable write of appendix A.3 or A.8 that changes the file's
// state or fields: one row of the write table, by the model's step name.
type Edge struct {
	Op     Op
	Step   string
	From   []State // StateNone: no readable copy
	To     State
	Token  TokenFn
	Before []Layout // layouts the file may hold before the write
	After  Layout   // the layout after; LayoutNone: unchanged
	Note   string
}

func sts(s ...State) []State { return s }

// Edges is the one write table. A write not listed is refused by Advance
// whatever the caller says. Same-state rows (From = {To}) are the writes that
// record a name or an object in a state that stays (the model's s6b, v1b,
// v3b, v4, d1a, d1c, k7a, k7c, k11, m4, m5, m8, m11, m15, m18).
var Edges = []Edge{
	// seal
	{OpSeal, "s0", sts(StateHome), StateSealing, TokPlus1, lySub, LayoutNone, "H := sealing(T), T = t+1, {S, final_id}"},
	{OpSeal, "s6b", sts(StateSealing), StateSealing, TokSame, lyA2, LayoutNone, "H.F := uuid"},
	{OpSeal, "s8", sts(StateSealing), StateSealed, TokSame, lyA2, LayoutNone, "H := sealed(T) {rec.sealed}"},
	// restore
	{OpRestore, "r0", sts(StateSealing, StateSealed, StateReleased), StateRestoring, TokSame, lyA2, LayoutNone, "H := restoring(T) {how authorised}"},
	{OpRestore, "r4", sts(StateRestoring), StateRestoring, TokSame, lyA2, LayoutNone, "a write inside restoring"},
	{OpRestore, "r6", sts(StateRestoring), StateHome, TokPlus1, lyA2, LayoutNone, "H := home(T+1), keeping only S"},
	// release
	{OpRelease, "l0", sts(StateSealed), StateReleasing, TokSame, lyA2, LayoutNone, "H := releasing(T) {rec.received}"},
	{OpRelease, "l2", sts(StateReleasing), StateReleased, TokSame, lyA2, LayoutNone, "H := released(T) {rec.released}"},
	// step-down
	{OpStepDown, "d0", sts(StateReleased), StateSteppingDown, TokSame, lyA2, LayoutNone, "H := stepping-down(T) {rec.home, site_closure}"},
	{OpStepDown, "d1a", sts(StateSteppingDown), StateSteppingDown, TokSame, lyA2, LayoutNone, "profile := site_closure"},
	{OpStepDown, "d1c", sts(StateSteppingDown), StateSteppingDown, TokSame, lyA2, LayoutNone, "H.switched := true"},
	{OpStepDown, "d4", sts(StateSteppingDown), StateSite, TokSame, lyA2, LayoutNone, "H := site(T)"},
	// receive
	{OpReceive, "v0", sts(StateSite, StateDeclined), StateReceiving, TokSet, lyA2, LayoutNone, "H := receiving(T) {rec.sealed, w_path, pg_run, home_closure, cur0, prof0}"},
	{OpReceive, "v1b", sts(StateReceiving), StateReceiving, TokSame, lyA2, LayoutNone, "H.R := uuid"},
	{OpReceive, "v3b", sts(StateReceiving), StateReceiving, TokSame, lyA2, LayoutNone, "H.W := uuid"},
	{OpReceive, "v4", sts(StateReceiving), StateReceiving, TokSame, lyA2, LayoutNone, "a write inside receiving"},
	{OpReceive, "v6", sts(StateReceiving), StateReceived, TokSame, lyA2, LayoutNone, "H := received(T) {rec.received}"},
	// decline
	{OpDecline, "n0", sts(StateReceiving, StateReceived), StateNone, TokSame, lyA2, LayoutNone, "clearing(T) from receiving; declining(T) from received"},
	{OpDecline, "n5", sts(StateClearing, StateDeclining), StateNone, TokSame, lyA2, LayoutNone, "site(T) from clearing; declined(T) from declining"},
	{OpDecline, "u0", sts(StateTaking), StateUntaking, TokSame, lyA2, LayoutNone, "H := untaking(T)"},
	{OpDecline, "u2", sts(StateUntaking), StateReceived, TokSame, lyA2, LayoutNone, "H := received(T), everything kept"},
	// take
	{OpTake, "k2w", sts(StateReceived), StateTaking, TokSame, lyA2, LayoutNone, "H := taking(T) {rec.released}"},
	{OpTake, "k5", sts(StateTaking), StateCommitted, TokSame, lyA2, LayoutNone, "H := committed(T): the point of no return"},
	{OpTake, "k7a", sts(StateCommitted), StateCommitted, TokSame, lyA2, LayoutNone, "profile := home_closure"},
	{OpTake, "k7c", sts(StateCommitted), StateCommitted, TokSame, lyA2, LayoutNone, "H.activated := true"},
	{OpTake, "k10a", sts(StateCommitted), StateMending, TokSame, lyA2, LayoutNone, "H := mending(T): GATE is false"},
	{OpTake, "k10c", sts(StateMending), StateCommitted, TokSame, lyA2, LayoutNone, "H := committed(T), activated kept"},
	{OpTake, "k11", sts(StateCommitted), StateCommitted, TokSame, lyA2, LayoutNone, "a write inside committed"},
	{OpTake, "k14", sts(StateCommitted), StateHome, TokSame, lyA2, LayoutSubvol, "H := home(T) {rec.home}, S := W"},
	// window 1
	{OpInitHome, "i0", sts(StateNone), StateHome, TokFrom, lyNone, LayoutDirs, "H := home(e), layout=dirs"},
	{OpRestoreHandoff, "r0h", sts(StateNone), StateNone, TokFrom, lyNone, LayoutSubvol, "H on root := the copy inside the state: relaid(e) or home(e), subvol"},
	{OpMoveState, "m0", sts(StateHome), StateMoving, TokSame, lyDirs, LayoutNone, "H := moving(e) {aside_id, names, s0_id, s1_id, s2_id, w_path, wb_path, wt_id, pg_run}"},
	{OpMoveState, "m4", sts(StateMoving), StateMoving, TokSame, lyDirs, LayoutNone, "H.S0 after"},
	{OpMoveState, "m5", sts(StateMoving), StateMoving, TokSame, lyDirs, LayoutNone, "H.B after (B created at wb_path)"},
	{OpMoveState, "m8", sts(StateMoving), StateMoving, TokSame, lyDirs, LayoutNone, "H.keys after"},
	{OpMoveState, "m9w", sts(StateMoving), StateMoving, TokSame, lyDirs, LayoutNone, "H.W after the freeze: root copies only, c3_pending set"},
	{OpMoveState, "m12", sts(StateMoving), StateRelaid, TokSame, lyDirs, LayoutSubvol, "H := relaid(e), layout := subvol: the commit"},
	{OpMoveState, "m12d", sts(StateRelaid), StateRelaid, TokSame, lySub, LayoutNone, "m12b's roots: pending cleared, H.S1 with them"},
	{OpMoveState, "m15", sts(StateRelaid), StateRelaid, TokSame, lySub, LayoutNone, "the new snapshot id before, its uuid after; the acknowledged digest"},
	{OpMoveState, "m17", sts(StateRelaid), StateHome, TokSame, lySub, LayoutNone, "H := home(e), layout=subvol, S := W"},
	{OpMoveState, "m18", sts(StateHome), StateHome, TokSame, lySub, LayoutNone, "every snapshot id but the last dropped"},
	{OpUnmove, "x0", sts(StateMoving), StateUnmoving, TokSame, lyDirs, LayoutNone, "H := unmoving(e)"},
	{OpUnmove, "x5", sts(StateUnmoving), StateHome, TokSame, lyDirs, LayoutDirs, "H := home(e), layout=dirs, names dropped"},
}

// edgeTo resolves the To of the two edges whose end depends on the start
// (n0, n5; r0h's end is what the copy inside the state says).
func edgeTo(e Edge, from State, want State) (State, bool) {
	switch {
	case e.Op == OpDecline && e.Step == "n0":
		if from == StateReceiving {
			return StateClearing, want == StateClearing
		}
		return StateDeclining, want == StateDeclining
	case e.Op == OpDecline && e.Step == "n5":
		if from == StateClearing {
			return StateSite, want == StateSite
		}
		return StateDeclined, want == StateDeclined
	case e.Op == OpRestoreHandoff:
		return want, want == StateRelaid || want == StateHome
	}
	return e.To, want == e.To
}

// Advance is every durable write of the file as a function: it refuses
// anything the write table does not allow. It returns the file after the
// write, with its token and layout changed as the edge says; mut, if not nil,
// records the write's names and objects in the copy. step is the model's step
// name; to is the state the write ends in; token is the new token for the
// edges that take one (TokSet, TokFrom), else ignored. h is nil for the two
// edges that start from no readable copy.
//
// Advance does not check the host facts that a step's "must be true" names:
// those are the operation's, read under the lock. What it makes impossible is
// a write the tables never allow: from another state, to another state, with
// a token that falls or jumps, or onto a layout the row does not take.
func Advance(h *File, me string, op Op, step string, to State, token int64, mut func(*File)) (*File, error) {
	var e *Edge
	for i := range Edges {
		if Edges[i].Op == op && Edges[i].Step == step {
			e = &Edges[i]
			break
		}
	}
	if e == nil {
		return nil, refuse(ReasonEdge, "no write %s of %s in the table", step, op)
	}
	var out File
	from := StateNone
	if h != nil {
		out = h.Clone()
		from = h.State
		if h.Host != me {
			return nil, refuse(ReasonForeign, "the file names host %q, this host is %q", h.Host, me)
		}
	} else {
		out.Host = me
	}
	fromOK := false
	for _, f := range e.From {
		if f == from {
			fromOK = true
		}
	}
	if !fromOK {
		return nil, refuse(ReasonEdge, "write %s of %s is not allowed from %s", step, op, from)
	}
	resolved, ok := edgeTo(*e, from, to)
	if !ok {
		return nil, refuse(ReasonEdge, "write %s of %s from %s does not end in %s (it ends in %s)", step, op, from, to, resolved)
	}
	layoutOK := false
	cur := LayoutNone
	if h != nil {
		cur = h.Layout
	}
	for _, l := range e.Before {
		if l == cur {
			layoutOK = true
		}
	}
	if !layoutOK {
		return nil, refuse(ReasonLayout, "write %s of %s is refused on layout %s", step, op, cur)
	}
	switch e.Token {
	case TokSame:
		// unchanged
	case TokPlus1:
		out.Token = h.Token + 1
	case TokSet:
		// v0: T >= t from site, T > t from declined (appendix A.2); a token never falls
		if from == StateDeclined && token <= h.Token || from == StateSite && token < h.Token {
			return nil, refuse(ReasonToken, "token %d is not allowed after %s(%d)", token, from, h.Token)
		}
		out.Token = token
	case TokFrom:
		if token < 1 {
			return nil, refuse(ReasonToken, "the epoch must be at least 1, not %d", token)
		}
		out.Token = token
	}
	out.State = resolved
	if e.After != LayoutNone {
		out.Layout = e.After
	}
	if mut != nil {
		mut(&out)
		// the write's own fields only: the state, the token, the host and the layout are the edge's
		if out.State != resolved || out.Host != me || out.Layout != layoutAfter(e, cur) || out.Token != tokenAfter(e, h, token) {
			return nil, refuse(ReasonEdge, "write %s of %s changed the state, token, host or layout beyond the edge", step, op)
		}
	}
	if err := out.Validate(); err != nil {
		return nil, err
	}
	if h != nil && out.Token < h.Token {
		return nil, refuse(ReasonToken, "a host's token never falls (%d to %d)", h.Token, out.Token)
	}
	return &out, nil
}

func layoutAfter(e *Edge, cur Layout) Layout {
	if e.After != LayoutNone {
		return e.After
	}
	return cur
}

func tokenAfter(e *Edge, h *File, token int64) int64 {
	switch e.Token {
	case TokPlus1:
		return h.Token + 1
	case TokSet, TokFrom:
		return token
	}
	return h.Token
}
