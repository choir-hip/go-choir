package switchprog

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/homeswitch"
)

// The owner's acts after the switch. The program never changes DNS, never
// touches mail routing and never deletes anything of the owner's: for each it
// prints exactly what is to be done and stops with outcome OutOwner. It goes on
// only when the next invocation carries --confirm=<act> and the evidence the
// program can read agrees (the resolvers for DNS, main for the push, the
// freeze files and the workflow for the unfreeze).

func (p *Program) confirmation(label string) (string, bool, error) {
	es, err := p.d.Journal.Entries()
	if err != nil {
		return "", false, err
	}
	var d string
	var ok bool
	for _, e := range es {
		// only this attempt's confirmations count: same freeze record, epoch and host pair
		if e.Kind == KindOwner && e.Label == label && e.RecordID == p.ident.RecordID && e.Epoch == p.ident.Epoch && e.Pair == p.pair && !p.ident.zero() {
			d, ok = e.Detail, true
		}
	}
	return d, ok, nil
}

// await returns (proceed, result, err). proceed is true when the act is
// confirmed (now or before).
func (p *Program) await(o Options, label, instruction string, verify func() (bool, string, error)) (bool, Result, error) {
	if _, ok, err := p.confirmation(label); err != nil || ok {
		return ok, Result{}, err
	}
	if o.Confirm == label {
		ok, why, err := verify()
		if err != nil {
			return false, Result{}, err
		}
		if ok {
			p.used = label
			return true, Result{}, p.note(KindOwner, label, why)
		}
		p.printf("NOT CONFIRMED: %s\n", why)
		_ = p.note(KindOwnerWait, label, why)
		return false, Result{Outcome: OutOwner, Reason: label, Instruction: why}, nil
	}
	if o.Confirm != "" && o.Confirm != p.used {
		return false, Result{}, fmt.Errorf("--confirm=%s was given but the program is waiting for %q", o.Confirm, label)
	}
	p.printf("OWNER: %s\n", instruction)
	_ = p.note(KindOwnerWait, label, instruction)
	return false, Result{Outcome: OutOwner, Reason: label, Instruction: instruction}, nil
}

func (p *Program) postPhase(ctx context.Context, o Options, rd Reading, f homeswitch.Facts) (Result, error) {
	rec := rd.Record
	if g, err := p.commonGuards(ctx, o, false); err != nil {
		return Result{}, err
	} else if g != nil {
		return p.refused(rd, g.reason, g.instruction)
	}
	p.used = ""
	if o.Confirm != "" {
		if _, ok, err := p.confirmation(o.Confirm); err != nil {
			return Result{}, err
		} else if ok {
			p.used = o.Confirm // already recorded on an earlier invocation
		}
	}
	if _, ok, err := p.confirmation("dns"); err != nil {
		return Result{}, err
	} else if !ok {
		// before the owner changes the names: both answer on node A by name
		for _, n := range p.cfg.PublicNames {
			if err := p.d.Edge.ResolveCheck(ctx, n); err != nil {
				return Result{}, fmt.Errorf("off-host check of %s against node A before the DNS change: %w", n, err)
			}
		}
	}
	dnsEvidence := func() (bool, string, error) {
		var stale []string
		for _, n := range p.cfg.PublicNames {
			for _, rt := range []string{"A", "AAAA"} {
				ans, err := p.d.Resolver.Lookup(ctx, n, rt)
				if err != nil {
					return false, "", fmt.Errorf("resolve %s %s: %w", n, rt, err)
				}
				if !ans.Known {
					return false, "", fmt.Errorf("the resolvers' answer for %s %s is not known", n, rt)
				}
				if rt == "A" && !ans.Exists {
					return false, "", fmt.Errorf("%s has no A record at the resolvers", n)
				}
				if ans.Exists && !ans.AllAtNodeA {
					stale = append(stale, n+" "+rt)
				}
			}
		}
		if len(stale) > 0 {
			return false, "the resolvers still answer the old address for " + strings.Join(stale, ", ") + ": wait for the TTL and run again", nil
		}
		return true, "two resolvers return node A", nil
	}
	if ok, r, err := p.await(o, "dns", "node A is home and serves both names (checked off-host). The owner changes the A and AAAA records of "+strings.Join(p.cfg.PublicNames, ", ")+" to node A. The program does not touch DNS. Both the A and the AAAA records, if the name has them, must point at node A. Then run resume --confirm=dns.", dnsEvidence); !ok {
		return r, err
	}
	if err := p.d.Ctl.VerifyAll(ctx); err != nil {
		return Result{}, fmt.Errorf("the computers are not all ready (each ready, an append, a model call): %w", err)
	}
	if ok, r, err := p.await(o, "mail", "nothing changes at the mail provider: inbound mail arrives as a webhook on the public name and follows DNS. Send a test message to an address on the public name and confirm it arrives, then run resume --confirm=mail. If it does not arrive, that is the owner's to read at the provider.", func() (bool, string, error) { return true, "the owner saw the test message", nil }); !ok {
		return r, err
	}
	if rd.Final.ID == "" {
		return Result{}, errors.New("the final's id is empty: the seeds cannot be named")
	}
	done, err := p.d.Ship.SeedsDone(ctx, rd.Final.ID)
	if err != nil {
		return Result{}, fmt.Errorf("read the seeds: %w", err)
	}
	if !done {
		if err := p.act("seed-source(A)", func() error { return p.d.Ship.SeedSource(ctx, rd.Final.ID) }); err != nil {
			return Result{}, err
		}
		if err := p.act("seed-replica(B)", func() error { return p.d.Ship.SeedReplica(ctx, rd.Final.ID) }); err != nil {
			return Result{}, err
		}
		if done, err = p.d.Ship.SeedsDone(ctx, rd.Final.ID); err != nil || !done {
			return Result{}, fmt.Errorf("the seeds were written but are not read back as done: %v", err)
		}
	}
	commit := rec.SCommit
	if o.SwitchCommit != "" {
		commit = o.SwitchCommit
	}
	pushedDetail, pushedOK, err := p.confirmation("pushed")
	if err != nil {
		return Result{}, err
	}
	if pushedOK && pushedDetail != "" {
		commit = pushedDetail // what was pushed: S, or S' after a refused push
	}
	if !pushedOK && o.Confirm == "push-refused" {
		_ = p.note(KindOwner, "push-refused", "main moved")
		msg := "the push of S was refused because main moved. CI stays disabled and the freeze files stay. Read the commits that landed during the freeze. Rebase S onto the new main as S', build S'_A and S'_B on their hosts and activate each as a deploy would (on node A the pointer sync and the restarts), then run rebased --sa <S'_A> --sb <S'_B> --switch-commit <S'> (the program checks both hosts run them and revises the freeze record), push S' fast-forward, then run resume --confirm=pushed --switch-commit=<S'>. CI is never enabled while main lacks S."
		p.printf("OWNER: %s\n", msg)
		return Result{Outcome: OutOwner, Reason: "push-refused", Instruction: msg}, nil
	}
	pushEvidence := func() (bool, string, error) {
		in, err := p.d.Freeze.MainContains(ctx, commit)
		if err != nil {
			return false, "", err
		}
		if !in {
			return false, "main does not contain " + commit + ": push it fast-forward first", nil
		}
		return true, commit, nil
	}
	if ok, r, err := p.await(o, "pushed", "push S ("+commit+") to main fast-forward, then run resume --confirm=pushed. If the push is refused because main moved, run resume --confirm=push-refused.", pushEvidence); !ok {
		return r, err
	}
	for _, id := range []homeswitch.HostID{homeswitch.HostA, homeswitch.HostB} {
		if err := p.d.Build.NoopCheck(ctx, id); err != nil {
			return Result{}, fmt.Errorf("building main on node %s does not give its activated path (the no-op deploy is not proved): %w", id, err)
		}
	}
	unfrozeEvidence := func() (bool, string, error) {
		for _, id := range []homeswitch.HostID{homeswitch.HostA, homeswitch.HostB} {
			on, err := p.d.Freeze.FilePresent(ctx, id)
			if err != nil {
				return false, "", err
			}
			if on {
				return false, fmt.Sprintf("the freeze file is still on node %s", id), nil
			}
		}
		dis, err := p.d.Freeze.WorkflowDisabled(ctx)
		if err != nil {
			return false, "", err
		}
		if dis {
			return false, "the workflow is still disabled", nil
		}
		in, err := p.d.Freeze.MainContains(ctx, commit)
		if err != nil {
			return false, "", err
		}
		if !in {
			return false, "CI is never enabled while main lacks S", nil
		}
		if rd.A.CurToplevel != rec.SA || rd.B.CurToplevel != rec.SB {
			return false, "a host's running system is not the activated S_A or S_B", nil
		}
		return true, "freeze lifted, system unchanged", nil
	}
	if ok, r, err := p.await(o, "unfrozen", "the no-op build is proved on both hosts. The lead deletes the freeze files, enables the workflow and dispatches it on main, then runs resume --confirm=unfrozen. The program deletes nothing.", unfrozeEvidence); !ok {
		return r, err
	}
	_ = p.note(KindComplete, "switch", "")
	p.printf("COMPLETE: node A is home, the names answer, the seeds are written, main holds S and the freeze is lifted.\n")
	return Result{Outcome: OutDone}, nil
}
