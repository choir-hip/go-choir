package switchprog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/homeswitch"
)

// Options are the flags of one invocation.
type Options struct {
	DryRun       bool
	OwnerPresent bool   // the window needs the owner at the time
	ConfirmPONR  bool   // the owner's word to cross the point of no return
	Confirm      string // an owner act done: dns, mail, pushed, push-refused, unfrozen
	SwitchCommit string // with Confirm=pushed: the commit that was pushed (S, or S' after a refused push)
	SA, SB       string // freeze only: the toplevels of S_A and S_B
	SCommit      string // freeze only: S
}

// Outcome is how an invocation ended.
type Outcome int

const (
	OutNone           Outcome = iota // the zero value: never a result
	OutDone                          // the switch and everything after it is complete
	OutRefused                       // the facts are in a combination the program will not act on
	OutWaitA                         // node A cannot be reached: wait
	OutOwner                         // an owner act (or the owner's word) is needed; nothing more to do
	OutAborted                       // the abort ran and the starting state is proved
	OutAbortedPartial                // the abort restored node B; node A cannot be reached to finish
	OutDryRun
	OutPreflightOK
	OutFrozen
)

func (o Outcome) String() string {
	return [...]string{"none", "done", "refused", "wait-for-node-A", "owner-act-needed", "aborted-and-proved", "aborted-node-B-only", "dry-run", "preflight-ok", "frozen"}[o]
}

// ExitCode is the command's exit status for an outcome: 0 for a finished
// outcome, 3 for a refusal, 4 for a wait (node A or the owner).
func (o Outcome) ExitCode() int {
	switch o {
	case OutRefused:
		return 3
	case OutWaitA, OutOwner, OutAbortedPartial:
		return 4
	case OutNone:
		return 1
	}
	return 0
}

// Result is what an invocation reports.
type Result struct {
	Outcome     Outcome
	Reason      string
	Instruction string
	Plan        []string
}

// Program is the switch program.
type Program struct {
	cfg Config
	d   Deps
	out io.Writer
	// used is the owner confirmation this invocation has consumed
	used string
	// the attempt this invocation works on: the freeze record's identity and pair
	ident Ident
	pair  string
	// the newest timestamp in the journal, to refuse a clock that stepped back
	lastNote  time.Time
	noteReady bool
}

// New returns a program.
func New(cfg Config, d Deps, out io.Writer) *Program {
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 200
	}
	return &Program{cfg: cfg, d: d, out: out}
}

// ErrNoProgress is returned when the same action is returned twice and changes
// no fact, a loop the model's L2 forbids and the effects must not create.
var ErrNoProgress = errors.New("an action changed no fact twice in a row")

func (p *Program) printf(f string, a ...any) { fmt.Fprintf(p.out, f, a...) }

// note appends one entry, stamped with the attempt's identity. It refuses to
// write if this machine's clock is behind the newest entry already in the
// journal (a step back, or entries from the future): the ages that license a
// start are computed from these times.
func (p *Program) note(kind, label, detail string) error {
	now := p.d.Clock.Now()
	if !p.noteReady {
		es, err := p.d.Journal.Entries()
		if err != nil {
			return fmt.Errorf("journal: %w", err)
		}
		for _, e := range es {
			if e.At.After(p.lastNote) {
				p.lastNote = e.At
			}
		}
		p.noteReady = true
	}
	if now.Before(p.lastNote) {
		return fmt.Errorf("this machine's clock (%s) is behind the newest journal entry (%s): refusing to write; a clock that stepped back licenses nothing", now.Format(time.RFC3339), p.lastNote.Format(time.RFC3339))
	}
	if err := p.d.Journal.Append(Entry{At: now, Kind: kind, Label: label, Detail: detail, RecordID: p.ident.RecordID, Epoch: p.ident.Epoch, Pair: p.pair}); err != nil {
		return err
	}
	p.lastNote = now
	return nil
}

// loadIdentity reads the freeze record on node B, takes the attempt's identity
// from it, and refuses a journal that belongs to another host pair.
func (p *Program) loadIdentity(ctx context.Context) (*FreezeRecord, error) {
	rec, err := p.d.Freeze.ReadRecord(ctx, homeswitch.HostB)
	if err != nil {
		return nil, fmt.Errorf("read the freeze record on node B: %w", err)
	}
	if rec == nil {
		return nil, errors.New("no freeze record on node B: run freeze first")
	}
	if err := rec.validate(); err != nil {
		return nil, err
	}
	p.ident, p.pair = rec.ident(), rec.pair()
	es, err := p.d.Journal.Entries()
	if err != nil {
		return nil, fmt.Errorf("read the journal: %w", err)
	}
	for _, e := range es {
		if e.Pair != "" && e.Pair != p.pair {
			return nil, fmt.Errorf("the journal holds entries of another host pair (%q): it is not this switch's journal, and nothing in it is reused", e.Pair)
		}
	}
	return rec, nil
}

// reportHalfDone prints a step the previous invocation began and did not end.
func (p *Program) reportHalfDone() error {
	es, err := p.d.Journal.Entries()
	if err != nil {
		return err
	}
	for i := len(es) - 1; i >= 0; i-- {
		e := es[i]
		if e.RecordID != p.ident.RecordID || e.Epoch != p.ident.Epoch || e.Pair != p.pair {
			continue
		}
		switch e.Kind {
		case KindIntent:
			p.printf("NOTE: the previous invocation ended inside the step %q (an intent with no end); the facts are read again and nothing is assumed about it.\n", e.Label)
			return nil
		case KindDone, KindFailed, KindNoEffect:
			return nil
		}
	}
	return nil
}

// act is the one way any side effect happens: the intent is appended and has
// returned (durable) before fn runs. If the append fails, fn never runs.
func (p *Program) act(label string, fn func() error) error {
	if err := p.note(KindIntent, label, ""); err != nil {
		return fmt.Errorf("journal before %s: %w", label, err)
	}
	if err := fn(); err != nil {
		jerr := p.note(KindFailed, label, err.Error())
		return errors.Join(fmt.Errorf("%s: %w", label, err), jerr)
	}
	return p.note(KindDone, label, "")
}

// ---------------------------------------------------------------------------
// Reading.

// ErrAFlapped is returned when node A answered one read and dropped before the
// next of the same snapshot. The snapshot is not half-zeroed into "unreachable":
// a good reading is never discarded for another interface's failure.
var ErrAFlapped = errors.New("node A answered and then dropped during one snapshot: read again")

// snapshot reads both hosts, the final and the freeze record, and maps them
// into the model's Facts. Node A being unreachable is the one error that is a
// fact, and only when node A's own Read says so; every other error stops the
// invocation.
func (p *Program) snapshot(ctx context.Context) (Reading, homeswitch.Facts, error) {
	return p.snapshotWith(ctx, nil)
}

// snapshotWith is snapshot against a record that is not yet on the hosts (the
// rebase checks the state it is about to record).
func (p *Program) snapshotWith(ctx context.Context, override *FreezeRecord) (Reading, homeswitch.Facts, error) {
	var rd Reading
	rec, err := p.loadIdentity(ctx)
	if err != nil {
		return rd, homeswitch.Facts{}, err
	}
	if override != nil {
		rec = override
	}
	rd.Record = *rec
	if rd.B, err = p.d.B.Read(ctx); err != nil {
		return rd, homeswitch.Facts{}, fmt.Errorf("read node B: %w", err)
	}
	if rd.Markers, err = p.d.B.ReadMarkers(ctx); err != nil {
		return rd, homeswitch.Facts{}, fmt.Errorf("read node B's markers: %w", err)
	}
	ra, err := p.d.A.Read(ctx)
	switch {
	case errors.Is(err, ErrUnreachable):
		rd.AUnreach = true
	case err != nil:
		return rd, homeswitch.Facts{}, fmt.Errorf("read node A: %w", err)
	default:
		rd.A = ra
		arec, err := p.d.Freeze.ReadRecord(ctx, homeswitch.HostA)
		if errors.Is(err, ErrUnreachable) {
			return rd, homeswitch.Facts{}, ErrAFlapped
		}
		if err != nil {
			return rd, homeswitch.Facts{}, fmt.Errorf("read the freeze record on node A: %w", err)
		}
		if override == nil && (arec == nil || *arec != *rec) {
			return rd, homeswitch.Facts{}, errors.New("the freeze records on node A and node B differ: the freeze was not taken as one act; read both and run freeze again")
		}
	}
	if rd.Final, err = p.d.Ship.ReadFinal(ctx, !rd.AUnreach); err != nil {
		if errors.Is(err, ErrUnreachable) && !rd.AUnreach {
			return rd, homeswitch.Facts{}, ErrAFlapped
		}
		return rd, homeswitch.Facts{}, fmt.Errorf("read the final snapshot: %w", err)
	}
	if !rd.AUnreach {
		if rd.Computers, err = p.d.Ctl.Running(ctx); err != nil {
			if errors.Is(err, ErrUnreachable) {
				return rd, homeswitch.Facts{}, ErrAFlapped
			}
			return rd, homeswitch.Facts{}, fmt.Errorf("read the computers: %w", err)
		}
	}
	f, err := p.cfg.ToFacts(rd, p.d.Clock.Now())
	if err != nil {
		return rd, f, err
	}
	return rd, f, nil
}

// ---------------------------------------------------------------------------
// The loop.

// Run is both the first invocation and every resume: the next action is a
// function of the facts alone.
func (p *Program) Run(ctx context.Context, o Options) (Result, error) {
	rel, err := p.d.Locker.Acquire(ctx, "home-switch")
	if err != nil {
		return Result{}, err
	}
	defer rel()
	if err := p.cfg.Validate(); err != nil {
		return Result{}, err
	}
	if o.DryRun {
		return p.dryRun(ctx, o)
	}
	if _, err := p.loadIdentity(ctx); err != nil {
		return Result{}, err
	}
	if err := p.reportHalfDone(); err != nil {
		return Result{}, err
	}
	if err := p.note(KindStart, "run", fmt.Sprintf("owner-present=%v", o.OwnerPresent)); err != nil {
		return Result{}, err
	}
	return p.drive(ctx, o)
}

func (p *Program) refused(rd Reading, reason, instruction string) (Result, error) {
	p.printf("REFUSED: %s\n%sdo this: %s\n", reason, FormatReading(rd), instruction)
	_ = p.note(KindRefused, reason, instruction)
	return Result{Outcome: OutRefused, Reason: reason, Instruction: instruction}, nil
}

var systemChangedInstruction = "a system or boot profile differs from the freeze record; a system was changed outside the procedure; do nothing until the owner has read it"

// bRestored is node B home again, as it was.
func bRestored(f homeswitch.Facts) bool {
	cB := f.B.Copy.Claim
	return f.B.Copy.Present && cB.Kind == homeswitch.ClaimOK && cB.Site == homeswitch.SiteB && cB.Phase == homeswitch.PhaseHome &&
		f.B.Left < cB.Epoch && !f.B.ReadOnly && f.B.Mounted && f.B.Boot == homeswitch.OldRole && f.B.Cur == homeswitch.OldRole &&
		f.B.PG && f.B.Vmctl && f.B.Others && f.B.Copy.Sites == homeswitch.SiteB
}

func (p *Program) drive(ctx context.Context, o Options) (Result, error) {
	lastLabel, repeats := "", 0
	for step := 0; step < p.cfg.MaxSteps; step++ {
		rd, f, err := p.snapshot(ctx)
		var sc *SystemChangedError
		if errors.As(err, &sc) {
			return p.refused(rd, sc.Error(), systemChangedInstruction)
		}
		if err != nil {
			return Result{}, err
		}
		if f.A.Boot == homeswitch.NewRole && f.A.Cur == homeswitch.NewRole && !f.AbortIntent && !rd.AUnreach {
			// after the point of no return the follow user must stay gone, and is
			// re-checked on every pass, after any power loss included
			gone, err := p.d.A.UserAbsent(ctx, p.cfg.FollowUser)
			if err != nil {
				return Result{}, fmt.Errorf("check that %s is gone on node A: %w", p.cfg.FollowUser, err)
			}
			if !gone {
				return Result{}, fmt.Errorf("the follow user %q still exists on node A after the point of no return: fix forward on node A (the freeze file still refuses its command)", p.cfg.FollowUser)
			}
		}
		d := homeswitch.Next(f)
		switch d.Kind {
		case homeswitch.DecRefuse:
			return p.refused(rd, d.Refusal.Reason.String(), d.Refusal.Instruction)
		case homeswitch.DecWait:
			p.printf("WAIT: %s\n%s", d.Refusal.Instruction, FormatReading(rd))
			_ = p.note(KindWait, d.Refusal.Reason.String(), d.Refusal.Instruction)
			if f.AbortIntent && bRestored(f) {
				return Result{Outcome: OutAbortedPartial, Reason: d.Refusal.Reason.String(), Instruction: d.Refusal.Instruction + "; when node A answers, run abort again to finish and prove it"}, nil
			}
			return Result{Outcome: OutWaitA, Reason: d.Refusal.Reason.String(), Instruction: d.Refusal.Instruction}, nil
		case homeswitch.DecDone:
			if f.AbortIntent {
				return p.proveAbort(ctx, rd, f)
			}
			if rd.Computers.Running != rd.Computers.Total {
				return Result{}, fmt.Errorf("the model says done but only %d of %d computers run", rd.Computers.Running, rd.Computers.Total)
			}
			return p.postPhase(ctx, o, rd, f)
		case homeswitch.DecDo:
			if len(d.Script) == 0 {
				return Result{}, errors.New("Next returned an empty script")
			}
			a := d.Script[0] // one action, then the facts are read again
			if f.AbortIntent {
				// a resumed abort re-establishes that node A is not past the point
				if ok, why := p.prePONR(rd, f); !ok {
					return p.refused(rd, "the abort cannot establish that node A is not past the point of no return: "+why, "do not abort; if node A is past the point of no return fix forward, otherwise wait for node A and run abort again")
				}
			}
			res, stopped, err := p.step(ctx, o, rd, f, a, &lastLabel, &repeats)
			if err != nil {
				return Result{}, err
			}
			if stopped {
				return res, nil
			}
		default:
			return Result{}, fmt.Errorf("Next returned decision kind %d", d.Kind)
		}
	}
	return Result{}, fmt.Errorf("stopped after %d actions in one invocation: run resume to continue from the facts", p.cfg.MaxSteps)
}

// prePONR is the one proof that licenses an abort: "node A is not past the
// point of no return", positively established. With node A readable it is its
// own boot profile reading old. With node A unreachable it is node B's stage
// file reading "pre", written by the freeze under this attempt's identity and
// advanced to "promote-started" before node A is given any state; an absent,
// foreign or unreadable stage is an error upstream, never a "pre". It is
// computed from the reading itself, so no other interface's failure can
// discard it.
func (p *Program) prePONR(rd Reading, f homeswitch.Facts) (bool, string) {
	if !rd.AUnreach {
		if f.A.Boot == homeswitch.OldRole {
			return true, ""
		}
		return false, "node A's boot profile is the new home system"
	}
	if rd.Markers.Stage == StagePre && rd.Markers.StageID == p.ident {
		return true, ""
	}
	return false, "node A cannot be read and node B's stage is not \"pre\" for this attempt: node A may hold a state"
}

// step performs one action of Next. stopped reports that the invocation ends
// here with res.
func (p *Program) step(ctx context.Context, o Options, rd Reading, f homeswitch.Facts, a homeswitch.Action, lastLabel *string, repeats *int) (res Result, stopped bool, err error) {
	label := a.String()
	gr, wait, acted, err := p.guard(ctx, o, rd, f, a)
	if err != nil {
		return Result{}, false, err
	}
	if gr != nil {
		r, _ := p.refused(rd, gr.reason, gr.instruction)
		return r, true, nil
	}
	if wait != nil {
		p.printf("OWNER: %s\n", wait.instruction)
		_ = p.note(KindOwnerWait, wait.label, wait.instruction)
		return Result{Outcome: OutOwner, Reason: wait.label, Instruction: wait.instruction}, true, nil
	}
	if acted {
		// the guard ran acts of its own (W4 and W5, minutes long): what it
		// checked may have changed under it (a reboot, an unpinned final), so
		// the facts are read again and the action is taken only if Next still
		// returns it
		rd2, f2, err := p.snapshot(ctx)
		if err != nil {
			return Result{}, false, fmt.Errorf("after the guard's checks: %w", err)
		}
		d2 := homeswitch.Next(f2)
		if d2.Kind != homeswitch.DecDo || len(d2.Script) == 0 || d2.Script[0] != a {
			return Result{}, false, nil
		}
		rd, f = rd2, f2
	}
	if err := p.note(KindIntent, label, ""); err != nil {
		return Result{}, false, fmt.Errorf("journal before %s: %w", label, err)
	}
	if err := p.perform(ctx, rd, f, a); err != nil {
		jerr := p.note(KindFailed, label, err.Error())
		return Result{}, false, errors.Join(fmt.Errorf("%s: %w", label, err), jerr)
	}
	rd2, f2, err := p.snapshot(ctx)
	if err != nil {
		// the act happened and its result cannot be read: leave the intent
		// without a done, which the next invocation reports
		return Result{}, false, fmt.Errorf("after %s: %w", label, err)
	}
	if err := p.postVerify(ctx, rd2, f2, a); err != nil {
		_ = p.note(KindFailed, label, err.Error())
		return Result{}, false, fmt.Errorf("after %s: %w", label, err)
	}
	if f2 == f {
		_ = p.note(KindNoEffect, label, "no fact changed")
		if *lastLabel == label {
			*repeats++
		} else {
			*lastLabel, *repeats = label, 1
		}
		if *repeats >= 2 {
			return Result{}, false, fmt.Errorf("%s: %w", label, ErrNoProgress)
		}
		return Result{}, false, nil
	}
	*lastLabel, *repeats = "", 0
	return Result{}, false, p.note(KindDone, label, "")
}

func (p *Program) top(id homeswitch.HostID, s homeswitch.Sys, rec FreezeRecord) string {
	switch {
	case id == homeswitch.HostA && s == homeswitch.OldRole:
		return rec.GA0
	case id == homeswitch.HostA:
		return rec.SA
	case s == homeswitch.OldRole:
		return rec.GB0
	}
	return rec.SB
}

func (p *Program) hostOps(id homeswitch.HostID) Host {
	if id == homeswitch.HostA {
		return p.d.A
	}
	return p.d.B
}

func (p *Program) siteName(s homeswitch.Site) string {
	if s == homeswitch.SiteA {
		return p.cfg.SiteAName
	}
	return p.cfg.SiteBName
}

var phaseName = map[homeswitch.Phase]string{homeswitch.PhaseHome: "home", homeswitch.PhaseQuiesced: "quiesced", homeswitch.PhasePromoting: "promoting"}

// perform maps one action of the model onto exactly one interface call.
func (p *Program) perform(ctx context.Context, rd Reading, f homeswitch.Facts, a homeswitch.Action) error {
	switch a.Kind {
	case homeswitch.KStopComputers:
		return p.d.Ctl.StopAll(ctx)
	case homeswitch.KStartComputers:
		on := homeswitch.HostB
		if f.A.Boot == homeswitch.NewRole {
			on = homeswitch.HostA
		}
		return p.d.Ctl.StartAll(ctx, on)
	case homeswitch.KWriteClaim:
		ph, ok := phaseName[a.Claim.Phase]
		if !ok || a.Claim.Kind != homeswitch.ClaimOK {
			return fmt.Errorf("refusing to write claim %s", a.Claim)
		}
		return p.hostOps(a.Host).WriteClaim(ctx, ClaimWrite{Site: p.siteName(a.Claim.Site), Epoch: int(a.Claim.Epoch), Phase: ph})
	case homeswitch.KWriteHeads:
		return p.d.B.WriteHeads(ctx, p.ident)
	case homeswitch.KStopUnit:
		return p.hostOps(a.Host).StopUnit(ctx, a.Unit)
	case homeswitch.KStartUnit:
		return p.hostOps(a.Host).StartUnit(ctx, a.Unit)
	case homeswitch.KSnapFinal:
		return p.d.Ship.SnapshotFinal(ctx)
	case homeswitch.KShipFinal:
		return p.d.Ship.PullFinal(ctx)
	case homeswitch.KWriteLeft:
		return p.hostOps(a.Host).WriteLeftMarker(ctx, int(a.Arg))
	case homeswitch.KSetRO:
		return p.hostOps(a.Host).SetReadOnly(ctx, a.Arg == 1)
	case homeswitch.KUnmount:
		return p.hostOps(a.Host).Unmount(ctx)
	case homeswitch.KMount:
		return p.hostOps(a.Host).Mount(ctx)
	case homeswitch.KProfile:
		return p.hostOps(a.Host).SetBootProfile(ctx, p.top(a.Host, homeswitch.Sys(a.Arg), rd.Record))
	case homeswitch.KActivate:
		boot := rd.B.BootToplevel
		if a.Host == homeswitch.HostA {
			boot = rd.A.BootToplevel
		}
		return p.hostOps(a.Host).Activate(ctx, boot)
	case homeswitch.KSnapshotA:
		return p.d.A.SnapshotState(ctx, rd.Final.ID)
	case homeswitch.KDeleteStateA:
		return p.d.A.DeleteState(ctx, rd.Final.ID)
	case homeswitch.KAdoptHome:
		return p.d.A.AdoptHome(ctx)
	case homeswitch.KSyncPtrs:
		return p.d.A.SyncServicePointers(ctx)
	case homeswitch.KWriteAbort:
		return p.d.B.WriteAbortIntent(ctx, p.ident)
	case homeswitch.KClearAbort:
		return p.d.B.ClearAbortIntent(ctx, p.ident)
	case homeswitch.KWriteMark:
		return p.d.B.WriteMark(ctx, p.ident)
	}
	return fmt.Errorf("no effect is defined for action kind %d", a.Kind)
}

// postVerify checks, after an action, the facts that are not in the model.
func (p *Program) postVerify(ctx context.Context, rd Reading, f homeswitch.Facts, a homeswitch.Action) error {
	switch {
	case a.Kind == homeswitch.KUnmount && a.Host == homeswitch.HostB:
		for _, u := range []homeswitch.Unit{homeswitch.UnitPG, homeswitch.UnitVmctl} {
			ok, err := p.d.Fence.Admits(ctx, homeswitch.HostB, u)
			if err != nil {
				return fmt.Errorf("run the fence on node B: %w", err)
			}
			if ok {
				return fmt.Errorf("the fence still admits %s on node B after the unmount", u)
			}
		}
	case a.Kind == homeswitch.KActivate && a.Host == homeswitch.HostB && f.B.Cur == homeswitch.NewRole:
		gone, err := p.d.B.UserAbsent(ctx, p.cfg.DeployUser)
		if err != nil {
			return err
		}
		if !gone {
			return fmt.Errorf("the deploy user %q still exists on node B after activating S_B", p.cfg.DeployUser)
		}
	case a.Kind == homeswitch.KActivate && a.Host == homeswitch.HostA && f.A.Cur == homeswitch.NewRole:
		gone, err := p.d.A.UserAbsent(ctx, p.cfg.FollowUser)
		if err != nil {
			return err
		}
		if !gone {
			return fmt.Errorf("the follow user %q still exists on node A after activating S_A: fix forward on node A", p.cfg.FollowUser)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// The abort.

// Abort is the one exit before the point of no return. It is licensed only by
// the proof prePONR gives, and that proof is established again on every call,
// including when the intent is already durable. The intent is journalled, then
// written durably on node B, and from then on Next returns only abort rows.
func (p *Program) Abort(ctx context.Context, o Options) (Result, error) {
	rel, err := p.d.Locker.Acquire(ctx, "home-switch")
	if err != nil {
		return Result{}, err
	}
	defer rel()
	if err := p.cfg.Validate(); err != nil {
		return Result{}, err
	}
	rd, f, err := p.snapshot(ctx)
	var sc *SystemChangedError
	if errors.As(err, &sc) {
		return p.refused(rd, sc.Error(), systemChangedInstruction)
	}
	if err != nil {
		return Result{}, err
	}
	if ok, why := p.prePONR(rd, f); !ok {
		return p.refused(rd, "the abort cannot establish that node A is not past the point of no return: "+why, "there is no abort past the point of no return: fix forward on node A; if node A cannot be read, wait until it answers")
	}
	if !f.AbortIntent {
		if err := p.note(KindAbort, "operator", "abort requested"); err != nil {
			return Result{}, err
		}
		if err := p.act("write-abort-intent", func() error { return p.d.B.WriteAbortIntent(ctx, p.ident) }); err != nil {
			return Result{}, err
		}
	}
	return p.drive(ctx, o)
}

// proveAbort checks that the starting state is back: node B home, as it was,
// its units running, its deploy user restored, node A without a copy, its home
// units stopped and unmounted, on its old system with its follow user, and
// every computer running.
func (p *Program) proveAbort(ctx context.Context, rd Reading, f homeswitch.Facts) (Result, error) {
	var bad []string
	if !bRestored(f) {
		bad = append(bad, "node B is not home again as it was (claim, left marker, mount, system, units or sites)")
	}
	if f.A.Copy.Present || f.A.Boot != homeswitch.OldRole || f.A.Cur != homeswitch.OldRole {
		bad = append(bad, "node A holds a copy or is not on its old system")
	}
	if f.A.PG || f.A.Vmctl || f.A.Others || f.A.Mounted {
		bad = append(bad, "node A still runs or mounts a home unit")
	}
	if rd.Computers.Running != rd.Computers.Total {
		bad = append(bad, fmt.Sprintf("only %d of %d computers run", rd.Computers.Running, rd.Computers.Total))
	}
	if err := p.d.Ctl.VerifyAll(ctx); err != nil {
		bad = append(bad, "the computers are not all ready: "+err.Error())
	}
	for _, u := range []struct {
		h    Host
		name string
		on   string
	}{{p.d.B, p.cfg.DeployUser, "B"}, {p.d.A, p.cfg.FollowUser, "A"}} {
		gone, err := u.h.UserAbsent(ctx, u.name)
		if err != nil {
			return Result{}, fmt.Errorf("check %s on node %s: %w", u.name, u.on, err)
		}
		if gone {
			bad = append(bad, fmt.Sprintf("%s is missing on node %s", u.name, u.on))
		}
	}
	if len(bad) > 0 {
		return p.refused(rd, "the abort finished but the starting state is not proved: "+strings.Join(bad, "; "), "print the facts and ask the owner; do not start another attempt")
	}
	cB := f.B.Copy.Claim
	_ = p.note(KindProved, "abort", fmt.Sprintf("node B home at epoch %d", cB.Epoch))
	p.printf("ABORTED AND PROVED: node B is home again at epoch %d, its units and every computer run, node A holds no copy and is on its old system.\nThe freeze stays until the cause is fixed; a new attempt starts with freeze again.\n", cB.Epoch)
	return Result{Outcome: OutAborted}, nil
}
