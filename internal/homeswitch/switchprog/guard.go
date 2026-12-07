package switchprog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/homeswitch"
)

type guardRefusal struct{ reason, instruction string }
type ownerWait struct{ label, instruction string }

// ExcludedNow reports whether t (UTC) falls in an hour the switch must not
// run in. The design's P14 names 02:25-03:05, 04:30 and 12:00-13:00; the
// program takes the conservative reading, a margin of five minutes either side
// of 04:30, and the brief's 02:30-03:00 is inside the first window.
func ExcludedNow(t time.Time) (string, bool) {
	t = t.UTC()
	m := t.Hour()*60 + t.Minute()
	switch {
	case m >= 2*60+25 && m < 3*60+5:
		return "02:25-03:05 UTC (the nightly jobs)", true
	case m >= 4*60+25 && m < 4*60+35:
		return "04:25-04:35 UTC (the 04:30 job)", true
	case m >= 12*60 && m < 13*60:
		return "12:00-13:00 UTC", true
	}
	return "", false
}

// forwardBeforePONR is "an act that moves toward the switch and can still be
// aborted": not the abort, and node A's boot profile not yet new.
func forwardBeforePONR(f homeswitch.Facts) bool {
	return !f.AbortIntent && f.A.Boot == homeswitch.OldRole
}

// licence is the newest journal entry of this kind that belongs to this
// attempt: the same freeze record, epoch and host pair. An entry of another
// attempt is ignored (never reused), and one stamped in the future refuses.
func (p *Program) licence(kind, label string) (time.Time, bool, error) {
	es, err := p.d.Journal.Entries()
	if err != nil {
		return time.Time{}, false, err
	}
	now := p.d.Clock.Now()
	var t time.Time
	var ok bool
	for _, e := range es {
		if e.Kind != kind || (label != "" && e.Label != label) {
			continue
		}
		if e.RecordID != p.ident.RecordID || e.Epoch != p.ident.Epoch || e.Pair != p.pair || p.ident.zero() {
			continue
		}
		if e.At.After(now) {
			return time.Time{}, false, fmt.Errorf("the journal holds a %s entry stamped %s, in the future of this machine's clock %s: refusing", kind, e.At.Format(time.RFC3339), now.Format(time.RFC3339))
		}
		if e.At.After(t) {
			t, ok = e.At, true
		}
	}
	return t, ok, nil
}

// commonGuards are the read-only refusals that hold an act: the owner is
// present, the hour is allowed (when withClock), nothing that must not run
// beside the switch is running, and the listing of it is complete. The clock
// is decided explicitly: an act before the point of no return and the freeze
// are held by the hour, fix-forward acts after it are not (the design: after
// the point of no return the way is forward, and a window that crosses an
// excluded hour must not strand node A half switched). They keep the owner
// and the busy guards.
func (p *Program) commonGuards(ctx context.Context, o Options, withClock bool) (*guardRefusal, error) {
	if !o.OwnerPresent {
		return &guardRefusal{"the owner is not marked present", "the switch runs only with the owner present: pass --owner-present"}, nil
	}
	if withClock {
		if w, bad := ExcludedNow(p.d.Clock.Now()); bad {
			return &guardRefusal{"the hour is excluded: " + w, "wait until the hour has passed; nothing was changed by this invocation"}, nil
		}
	}
	l, err := p.d.Busy.Running(ctx)
	if err != nil {
		return nil, fmt.Errorf("read what is running: %w", err)
	}
	if !l.Complete {
		return nil, errors.New("what is running could not be listed completely: a deploy, a move or a snapshot send may be running unseen")
	}
	if len(l.Running) > 0 {
		return &guardRefusal{"something is running that must not run beside the switch: " + strings.Join(l.Running, ", "), "wait for it to finish; nothing was changed by this invocation"}, nil
	}
	return nil, nil
}

// freezeGuard is P7: the freeze files on both hosts, the workflow disabled,
// main's head as recorded.
func (p *Program) freezeGuard(ctx context.Context, rec FreezeRecord) (*guardRefusal, error) {
	for _, id := range []homeswitch.HostID{homeswitch.HostB, homeswitch.HostA} {
		on, err := p.d.Freeze.FilePresent(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("read the freeze file on node %s: %w", id, err)
		}
		if !on {
			return &guardRefusal{fmt.Sprintf("P7: the freeze file is missing on node %s", id), "write the freeze files (freeze) before anything else"}, nil
		}
	}
	dis, err := p.d.Freeze.WorkflowDisabled(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the workflow state: %w", err)
	}
	if !dis {
		return &guardRefusal{"P7: the deploy workflow is enabled", "disable the workflow; it is the lead's act"}, nil
	}
	head, err := p.d.Freeze.MainHead(ctx)
	if err != nil {
		return nil, fmt.Errorf("read main's head: %w", err)
	}
	if head == "" {
		return nil, errors.New("main's head is empty: it could not be read")
	}
	if head != rec.MainHead {
		return &guardRefusal{"P7: main's head moved since the freeze", "someone landed during the freeze: read their commits; rebase S onto the new head and freeze again"}, nil
	}
	return nil, nil
}

// guard runs before every action of Next. It returns a refusal (the act is not
// run and nothing is changed), an owner wait, or an error (a read failed).
// acted reports that the guard ran acts of its own.
func (p *Program) guard(ctx context.Context, o Options, rd Reading, f homeswitch.Facts, a homeswitch.Action) (gr *guardRefusal, wait *ownerWait, acted bool, err error) {
	e := f.Rec.E
	switch {
	case forwardBeforePONR(f):
		if g, err := p.commonGuards(ctx, o, true); g != nil || err != nil {
			return g, nil, false, err
		}
		if claimIs(f.B.Copy.Claim, homeswitch.SiteB, e, homeswitch.PhaseHome) {
			// the first act of an attempt needs a fresh preflight and warm-up of
			// this attempt
			for _, c := range []struct {
				kind string
				age  time.Duration
				what string
			}{{KindPreflight, p.cfg.PreflightMaxAge, "preflight"}, {KindWarmup, p.cfg.WarmupMaxAge, "warm-up pass"}} {
				at, ok, err := p.licence(c.kind, "")
				if err != nil {
					return nil, nil, false, fmt.Errorf("read the journal: %w", err)
				}
				if !ok || p.d.Clock.Now().Sub(at) > c.age {
					return &guardRefusal{"no " + c.what + " of this freeze within " + c.age.String(), "run " + c.what + " again; nothing was changed by this invocation"}, nil, false, nil
				}
			}
			if g, err := p.freezeGuard(ctx, rd.Record); g != nil || err != nil {
				return g, nil, false, err
			}
		}
	case !f.AbortIntent:
		// past the point of no return: fix forward, not held by the hour
		if g, err := p.commonGuards(ctx, o, false); g != nil || err != nil {
			return g, nil, false, err
		}
	}
	switch {
	case a.Kind == homeswitch.KWriteLeft && a.Host == homeswitch.HostB:
		// W4 and W5, before W6's first write
		if g, err := p.freezeGuard(ctx, rd.Record); g != nil || err != nil {
			return g, nil, false, err
		}
		if rd.Final.ID == "" {
			return nil, nil, false, errors.New("the final's id is empty")
		}
		acted = true
		if err := p.act("scratch-verify-final", func() error { return p.d.Scratch.VerifyFinal(ctx, rd.Final.ID) }); err != nil {
			return nil, nil, acted, err
		}
		if err := p.act("scratch-adopt-home", func() error { return p.d.Scratch.AdoptHomeOnScratch(ctx, rd.Final.ID) }); err != nil {
			return nil, nil, acted, err
		}
	case a.Kind == homeswitch.KSetRO && a.Host == homeswitch.HostB && a.Arg == 1:
		if rd.B.StateHeld != No {
			return nil, nil, false, errors.New("a process still holds node B's state open (or it could not be asked): stop every home unit and timer by name, then run resume")
		}
	case a.Kind == homeswitch.KSnapshotA:
		if err := p.ensureCredential(ctx, rd, true); err != nil {
			return nil, nil, false, err
		}
	case a.Kind == homeswitch.KProfile && a.Host == homeswitch.HostA && homeswitch.Sys(a.Arg) == homeswitch.NewRole:
		// W8, the point of no return
		if g, err := p.freezeGuard(ctx, rd.Record); g != nil || err != nil {
			return g, nil, false, err
		}
		if err := p.ensureCredential(ctx, rd, false); err != nil {
			return nil, nil, false, err
		}
		if !o.ConfirmPONR {
			return nil, &ownerWait{"point-of-no-return", "everything before the point of no return is in place. The next write sets node A's boot profile to the new home system, and after it there is no abort. If the owner says go, run resume again with --confirm-point-of-no-return; to turn back, run abort."}, false, nil
		}
		_ = p.note(KindOwner, "point-of-no-return", "the owner said go")
	}
	return nil, nil, acted, nil
}

// ensureCredential is U7: the one rotating credential that lives outside the
// state is copied after its writer stops, and its digest on node A must equal
// node B's before node A is given a state (copy=true) and again before the
// point of no return (copy=false: compare only).
func (p *Program) ensureCredential(ctx context.Context, rd Reading, copy bool) error {
	if rd.B.Others != No || rd.B.PG != No {
		return errors.New("the credential's writer is still running on node B: it is copied only after the home units stop")
	}
	db, err := p.d.B.CredentialDigest(ctx)
	if err != nil {
		return fmt.Errorf("read node B's credential: %w", err)
	}
	da, err := p.d.A.CredentialDigest(ctx)
	if err != nil {
		return fmt.Errorf("read node A's credential: %w", err)
	}
	if db == "" {
		return errors.New("node B's credential digest is empty: refusing to compare against nothing")
	}
	if da == db {
		return nil
	}
	if !copy {
		return errors.New("node A's copy of the rotating credential differs from node B's; the point of no return is not crossed")
	}
	if err := p.act("copy-credential", func() error { return p.d.A.CopyCredential(ctx) }); err != nil {
		return err
	}
	da, err = p.d.A.CredentialDigest(ctx)
	if err != nil {
		return err
	}
	if da != db {
		return errors.New("node A's credential still differs after the copy")
	}
	return nil
}

func claimIs(c homeswitch.Claim, s homeswitch.Site, e uint8, p homeswitch.Phase) bool {
	return c.Kind == homeswitch.ClaimOK && c.Site == s && c.Epoch == e && c.Phase == p
}
