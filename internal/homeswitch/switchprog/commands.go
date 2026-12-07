package switchprog

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/homeswitch"
)

// Freeze takes the freeze (T-3 h): the freeze files on both hosts, the record
// of both hosts' systems and identities, main's head, the epoch from node B's
// home claim, and the stage "pre" that makes "node A is not past the point of
// no return" provable. It carries the owner, hour and busy guards of any act
// that moves toward the switch. Markers of an earlier record (a leftover abort
// intent, heads, the stage) are archived, with their names in the journal,
// never reused; a completed abort therefore leaves a state from which a second
// attempt starts with this command.
func (p *Program) Freeze(ctx context.Context, o Options) (Result, error) {
	rel, err := p.d.Locker.Acquire(ctx, "home-switch")
	if err != nil {
		return Result{}, err
	}
	defer rel()
	if err := p.cfg.Validate(); err != nil {
		return Result{}, err
	}
	if o.SA == "" || o.SB == "" || o.SCommit == "" {
		return Result{}, errors.New("freeze needs the toplevels of S_A and S_B and the commit S")
	}
	if g, err := p.commonGuards(ctx, o, true); err != nil {
		return Result{}, err
	} else if g != nil {
		p.printf("REFUSED: %s\ndo this: %s\n", g.reason, g.instruction)
		return Result{Outcome: OutRefused, Reason: g.reason, Instruction: g.instruction}, nil
	}
	rb, err := p.d.B.Read(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("read node B: %w", err)
	}
	ra, err := p.d.A.Read(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("read node A (the freeze needs both hosts): %w", err)
	}
	now := p.d.Clock.Now()
	for _, h := range []struct {
		n string
		r HostReading
	}{{"B", rb}, {"A", ra}} {
		if h.r.Identity == "" {
			return Result{}, fmt.Errorf("node %s did not report its identity", h.n)
		}
		if err := p.cfg.clockOK(h.n, h.r.Now, now); err != nil {
			return Result{}, err
		}
	}
	if ra.Identity == rb.Identity {
		return Result{}, errors.New("the two hosts report the same identity")
	}
	var bad []string
	chk := func(t Tri, what string, want bool) {
		v, err := t.get(what)
		if err != nil {
			bad = append(bad, err.Error())
		} else if v != want {
			bad = append(bad, what+" is not as a freeze needs")
		}
	}
	chk(rb.CopyPresent, "node B holds its state", true)
	chk(ra.CopyPresent, "node A holds @state (P15)", false)
	chk(rb.ReadOnly, "node B's state is read-only", false)
	if !rb.Left.Known {
		bad = append(bad, "node B's left marker could not be read")
	}
	c := rb.Claim
	if !(c.State == ClaimParsed && c.Site == p.cfg.SiteBName && c.Phase == "home") || (rb.Left.Known && rb.Left.N >= c.Epoch) {
		bad = append(bad, "node B must claim home with no left marker at its epoch")
	}
	if rb.CurToplevel == "" || rb.CurToplevel != rb.BootToplevel || ra.CurToplevel == "" || ra.CurToplevel != ra.BootToplevel {
		bad = append(bad, "a host's running system differs from its boot profile or is unknown: reboot or activate it before the freeze")
	}
	if len(bad) > 0 {
		return Result{}, errors.New("not a state to freeze from: " + strings.Join(bad, "; "))
	}
	dis, err := p.d.Freeze.WorkflowDisabled(ctx)
	if err != nil {
		return Result{}, err
	}
	if !dis {
		return Result{}, errors.New("disable the deploy workflow first (the lead's act), then freeze")
	}
	head, err := p.d.Freeze.MainHead(ctx)
	if err != nil {
		return Result{}, err
	}
	if head == "" {
		return Result{}, errors.New("main's head could not be read")
	}
	id := 1
	for _, h := range []homeswitch.HostID{homeswitch.HostB, homeswitch.HostA} {
		prev, err := p.d.Freeze.ReadRecord(ctx, h)
		if err != nil {
			return Result{}, fmt.Errorf("read the earlier freeze record on node %s: %w", h, err)
		}
		if prev != nil && prev.ID >= id {
			id = prev.ID + 1
		}
	}
	rec := FreezeRecord{ID: id, Epoch: c.Epoch, AID: ra.Identity, BID: rb.Identity, GA0: ra.BootToplevel, SA: o.SA, GB0: rb.BootToplevel, SB: o.SB,
		ABoot: ra.BootToplevel, ACur: ra.CurToplevel, BBoot: rb.BootToplevel, BCur: rb.CurToplevel,
		MainHead: head, SCommit: o.SCommit, At: now}
	if err := rec.validate(); err != nil {
		return Result{}, err
	}
	p.ident, p.pair = rec.ident(), rec.pair()
	for _, h := range []homeswitch.HostID{homeswitch.HostB, homeswitch.HostA} {
		h := h
		if err := p.act(fmt.Sprintf("freeze-file(%s)", h), func() error { return p.d.Freeze.WriteFile(ctx, h) }); err != nil {
			return Result{}, err
		}
		if err := p.act(fmt.Sprintf("freeze-record(%s)", h), func() error { return p.d.Freeze.WriteRecord(ctx, h, rec) }); err != nil {
			return Result{}, err
		}
		got, err := p.d.Freeze.ReadRecord(ctx, h)
		if err != nil {
			return Result{}, err
		}
		if got == nil || *got != rec {
			return Result{}, fmt.Errorf("the freeze record read back on node %s differs from what was written", h)
		}
	}
	old, err := p.d.B.ReadMarkers(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("read node B's markers: %w", err)
	}
	_ = p.note(KindFreeze, "markers-found", fmt.Sprintf("stage %q at %+v, abort at %+v, heads at %+v", old.Stage, old.StageID, old.AbortID, old.HeadsID))
	if err := p.act("archive-markers", func() error { return p.d.B.ArchiveMarkers(ctx, rec.ident()) }); err != nil {
		return Result{}, err
	}
	if err := p.act("write-stage(pre)", func() error { return p.d.B.WriteStage(ctx, rec.ident(), StagePre) }); err != nil {
		return Result{}, err
	}
	mk, err := p.d.B.ReadMarkers(ctx)
	if err != nil {
		return Result{}, err
	}
	if mk.Stage != StagePre || mk.StageID != rec.ident() || !mk.AbortID.zero() || !mk.HeadsID.zero() {
		return Result{}, fmt.Errorf("after the freeze node B's markers are stage %q at %+v, abort %+v, heads %+v: not a clean start", mk.Stage, mk.StageID, mk.AbortID, mk.HeadsID)
	}
	_ = p.note(KindFreeze, "freeze", fmt.Sprintf("record %d epoch %d", rec.ID, rec.Epoch))
	p.printf("FROZEN: record %d at epoch %d; main's head %s.\n", rec.ID, rec.Epoch, rec.MainHead)
	return Result{Outcome: OutFrozen}, nil
}

// Rebased records the switch commit after a refused push: the hosts now run
// S'_A and S'_B (activated as a deploy would), which the program checks, and
// the freeze record is revised (same id and epoch, so the markers keep their
// identity) so that the rest of the switch is read against them. It runs only
// after the forward switch is complete and push-refused was confirmed.
func (p *Program) Rebased(ctx context.Context, o Options) (Result, error) {
	rel, err := p.d.Locker.Acquire(ctx, "home-switch")
	if err != nil {
		return Result{}, err
	}
	defer rel()
	if err := p.cfg.Validate(); err != nil {
		return Result{}, err
	}
	rec, err := p.loadIdentity(ctx)
	if err != nil {
		return Result{}, err
	}
	if _, ok, err := p.confirmation("push-refused"); err != nil {
		return Result{}, err
	} else if !ok {
		return Result{}, errors.New("rebased is for after a refused push: run resume --confirm=push-refused first")
	}
	if o.SA == "" || o.SB == "" || o.SwitchCommit == "" {
		return Result{}, errors.New("rebased needs the toplevels of S'_A and S'_B and the commit S'")
	}
	head, err := p.d.Freeze.MainHead(ctx)
	if err != nil || head == "" {
		return Result{}, fmt.Errorf("read main's head: %v", err)
	}
	rec2 := *rec
	rec2.SA, rec2.SB, rec2.SCommit, rec2.MainHead, rec2.Rev, rec2.At = o.SA, o.SB, o.SwitchCommit, head, rec.Rev+1, p.d.Clock.Now()
	if err := rec2.validate(); err != nil {
		return Result{}, err
	}
	rd, f, err := p.snapshotWith(ctx, &rec2)
	if err != nil {
		return Result{}, fmt.Errorf("the hosts are not on S'_A and S'_B as given: %w", err)
	}
	if d := homeswitch.Next(f); d.Kind != homeswitch.DecDone || f.AbortIntent || rd.Computers.Running != rd.Computers.Total {
		return Result{}, errors.New("the switch is not complete on the S' systems (Next is not done): fix forward first")
	}
	for _, h := range []homeswitch.HostID{homeswitch.HostB, homeswitch.HostA} {
		h := h
		if err := p.act(fmt.Sprintf("freeze-record(%s)", h), func() error { return p.d.Freeze.WriteRecord(ctx, h, rec2) }); err != nil {
			return Result{}, err
		}
	}
	if _, _, err := p.snapshot(ctx); err != nil {
		return Result{}, fmt.Errorf("after the revision: %w", err)
	}
	p.printf("REBASED: the record is revised to %s; run resume --confirm=pushed --switch-commit=%s once it is on main.\n", o.SwitchCommit, o.SwitchCommit)
	return Result{Outcome: OutFrozen}, nil
}

// PreflightLine is one precondition's outcome.
type PreflightLine struct {
	Check  string
	OK     bool
	Detail string
}

func (p *Program) runChecks(ctx context.Context, rd Reading, f homeswitch.Facts) ([]PreflightLine, error) {
	var lines []PreflightLine
	if rd.AUnreach {
		return nil, errors.New("node A cannot be reached: P15 and the other checks cannot be made")
	}
	for _, id := range AllChecks {
		r, err := p.d.Probe.Check(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		if !r.Known {
			return nil, fmt.Errorf("%s: the check could not be made", id)
		}
		lines = append(lines, PreflightLine{string(id), r.OK, r.Detail})
	}
	// P7, P14, P15 are the program's own
	g, err := p.freezeGuard(ctx, rd.Record)
	if err != nil {
		return nil, err
	}
	l := PreflightLine{Check: "P7 freeze files, workflow disabled, main's head as recorded", OK: g == nil}
	if g != nil {
		l.Detail = g.reason
	}
	lines = append(lines, l)
	w, bad := ExcludedNow(p.d.Clock.Now())
	lines = append(lines, PreflightLine{"P14 outside the excluded hours", !bad, w})
	p15 := !f.A.Copy.Present && f.B.Left < f.Rec.E
	lines = append(lines, PreflightLine{"P15 no @state on node A; no left marker on node B at this epoch", p15, ""})
	bl, err := p.d.Busy.Running(ctx)
	if err != nil {
		return nil, fmt.Errorf("read what is running: %w", err)
	}
	if !bl.Complete {
		return nil, errors.New("what is running could not be listed completely")
	}
	lines = append(lines, PreflightLine{"nothing running that must not (deploy, move, snapshot send)", len(bl.Running) == 0, strings.Join(bl.Running, ",")})
	return lines, nil
}

// Preflight runs every precondition. Only a run in which every line passes is
// recorded, and only a recorded preflight licenses a start.
func (p *Program) Preflight(ctx context.Context, o Options) (Result, error) {
	rel, err := p.d.Locker.Acquire(ctx, "home-switch")
	if err != nil {
		return Result{}, err
	}
	defer rel()
	if err := p.cfg.Validate(); err != nil {
		return Result{}, err
	}
	rd, f, err := p.snapshot(ctx)
	if err != nil {
		return Result{}, err
	}
	lines, err := p.runChecks(ctx, rd, f)
	if err != nil {
		return Result{}, err
	}
	var failed []string
	for _, l := range lines {
		mark := "ok  "
		if !l.OK {
			mark = "FAIL"
			failed = append(failed, l.Check)
		}
		p.printf("%s %s %s\n", mark, l.Check, l.Detail)
	}
	if len(failed) > 0 {
		return p.refused(rd, "preflight failed: "+strings.Join(failed, "; "), "fix each failed line; a failed preflight is not recorded")
	}
	if err := p.note(KindPreflight, "preflight", fmt.Sprintf("%d checks", len(lines))); err != nil {
		return Result{}, err
	}
	return Result{Outcome: OutPreflightOK}, nil
}

// WarmUp runs the T-5 min pass.
func (p *Program) WarmUp(ctx context.Context, o Options) (Result, error) {
	rel, err := p.d.Locker.Acquire(ctx, "home-switch")
	if err != nil {
		return Result{}, err
	}
	defer rel()
	if err := p.cfg.Validate(); err != nil {
		return Result{}, err
	}
	rd, _, err := p.snapshot(ctx)
	if err != nil {
		return Result{}, err
	}
	if g, err := p.commonGuards(ctx, o, true); err != nil {
		return Result{}, err
	} else if g != nil {
		return p.refused(rd, g.reason, g.instruction)
	}
	if err := p.act("warm-up-pass", func() error { return p.d.Ship.WarmUp(ctx) }); err != nil {
		return Result{}, err
	}
	if err := p.note(KindWarmup, "warm-up", ""); err != nil {
		return Result{}, err
	}
	return Result{Outcome: OutPreflightOK}, nil
}

// dryRun performs every read and every check and no act. It follows the model
// forward from the facts as they are, to show the plan, and reports each
// action's guards and what would hold it. It never writes the preflight or
// warm-up record: a dry run licenses nothing.
func (p *Program) dryRun(ctx context.Context, o Options) (Result, error) {
	rd, f, err := p.snapshot(ctx)
	var sc *SystemChangedError
	if errors.As(err, &sc) {
		return p.refused(rd, sc.Error(), systemChangedInstruction)
	}
	if err != nil {
		return Result{}, err
	}
	var plan []string
	lines, err := p.runChecks(ctx, rd, f)
	if err != nil {
		return Result{}, err
	}
	for _, l := range lines {
		if !l.OK {
			plan = append(plan, fmt.Sprintf("would be refused by preflight: %s %s", l.Check, l.Detail))
		}
	}
	if err := p.d.Scratch.CanRun(ctx); err != nil {
		plan = append(plan, "W5's scratch run cannot start: "+err.Error())
	}
	if g, err := p.commonGuards(ctx, o, true); err != nil {
		return Result{}, err
	} else if g != nil {
		plan = append(plan, "would be refused: "+g.reason)
	}
	for _, c := range []struct{ kind, what string }{{KindPreflight, "preflight"}, {KindWarmup, "warm-up"}} {
		if _, ok, err := p.licence(c.kind, ""); err != nil {
			return Result{}, err
		} else if !ok {
			plan = append(plan, "no recorded "+c.what+": a start would be refused")
		}
	}
	if !f.AbortIntent && !rd.AUnreach {
		da, errA := p.d.A.CredentialDigest(ctx)
		db, errB := p.d.B.CredentialDigest(ctx)
		if err := errors.Join(errA, errB); err != nil {
			return Result{}, fmt.Errorf("read the credential digests: %w", err)
		}
		if da != db {
			plan = append(plan, "the rotating credential would be copied to node A after node B's units stop")
		}
	}
	seen := map[homeswitch.Facts]bool{}
	cur := f
	for i := 0; i < p.cfg.MaxSteps; i++ {
		if seen[cur] {
			plan = append(plan, "the model revisits a state: the plan has a cycle")
			break
		}
		seen[cur] = true
		d := homeswitch.Next(cur)
		if d.Kind == homeswitch.DecDo && len(d.Script) > 0 {
			a := d.Script[0]
			note := ""
			if a.Kind == homeswitch.KProfile && a.Host == homeswitch.HostA && homeswitch.Sys(a.Arg) == homeswitch.NewRole {
				note = "  [POINT OF NO RETURN: waits for --confirm-point-of-no-return]"
			}
			plan = append(plan, a.String()+note)
			nxt := homeswitch.Apply(cur, a)
			if nxt == cur {
				plan = append(plan, "that action changes no fact in the model: the plan stalls here")
				break
			}
			cur = nxt
			continue
		}
		switch d.Kind {
		case homeswitch.DecDone:
			plan = append(plan, "done: then the owner's acts: DNS, mail test, push of S, unfreeze")
		case homeswitch.DecRefuse:
			plan = append(plan, "refuse: "+d.Refusal.Reason.String()+": "+d.Refusal.Instruction)
		case homeswitch.DecWait:
			plan = append(plan, "wait: "+d.Refusal.Instruction)
		}
		break
	}
	sort.SliceStable(plan, func(i, j int) bool { return false })
	_ = p.note(KindDryRun, "dry-run", fmt.Sprintf("%d lines", len(plan)))
	p.printf("DRY RUN (no act was performed):\n")
	for _, l := range plan {
		p.printf("  %s\n", l)
	}
	return Result{Outcome: OutDryRun, Plan: plan}, nil
}
