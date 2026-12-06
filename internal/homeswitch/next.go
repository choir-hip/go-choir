package homeswitch

// Next is the decision function: a pure, total, deterministic function of the
// durable facts. It returns one action, "done", a wait, or a refusal. Order:
//
//  1. refusals, every one of them, before any row;
//  2. node A unreachable: nothing about node A is read;
//  3. the abort, if its intent is durable, before any forward row;
//  4. the forward rows.
//
// Every row reads the left markers (relative to the attempt's epoch, so an
// older attempt's markers never match), the abort intent and the boot profile;
// a step is skipped only when its fact shows it done.
func Next(f Facts) Decision {
	f = f.view()
	if d, bad := nextRefusal(f); bad {
		return d
	}
	if f.AUnreach {
		return nextUnreachable(f)
	}
	if f.AbortIntent {
		return nextAbort(f)
	}
	return nextForward(f)
}

// nextRefusal lists the combinations the design marks "refuse and print".
func nextRefusal(f Facts) (Decision, bool) {
	e := f.Rec.E
	for _, h := range []*Host{&f.A, &f.B} {
		if h.Copy.Present && h.Copy.Claim.Kind != ClaimOK {
			return refuse(ReasonClaimUnreadable), true
		}
		if h.Copy.Present && (h.Copy.Claim.Epoch < e || h.Copy.Claim.Epoch > e+2) {
			return refuse(ReasonEpochRange), true
		}
	}
	if f.B.Left > e || f.A.Left > e+1 {
		return refuse(ReasonEpochRange), true
	}
	cA, cB := f.A.Copy.Claim, f.B.Copy.Claim
	switch {
	case f.A.Copy.Present && cA.Site == SiteA && cA.Phase == PhaseHome && f.A.PG && f.A.Copy.Sites == SiteB:
		return refuse(ReasonAHomeSitesB), true
	case f.A.Copy.Present && cA.Site == SiteA && f.B.Left < e:
		return refuse(ReasonAClaimNoMarker), true
	case cB.Site == SiteB && cB.Phase == PhaseHome && f.B.Left != 0 && f.B.Left >= cB.Epoch:
		return refuse(ReasonBHomeFenced), true
	case f.A.Boot == NewRole && (!f.A.Copy.Present || cA.Site != SiteA):
		return refuse(ReasonBootANewNoClaim), true
	case f.A.Left == e+1 && f.A.Boot == NewRole:
		return refuse(ReasonLeftAWithBootA), true
	case f.AbortIntent && f.A.Boot == NewRole:
		return refuse(ReasonAbortPastPONR), true
	}
	if !f.AbortIntent && !f.AUnreach {
		rec := f.Rec
		switch {
		case cB.is(SiteB, e, PhaseHome) && f.B.Left < e && !f.A.Copy.Present: // W2
			if f.A.Boot != rec.ABoot || f.A.Cur != rec.ACur || f.B.Boot != rec.BBoot || f.B.Cur != rec.BCur {
				return refuse(ReasonSystemChanged), true
			}
		case f.A.Boot == OldRole && f.A.Copy.Present && cA.is(SiteA, e+1, PhasePromoting): // before W8
			if f.A.Boot != rec.ABoot || f.A.Cur != rec.ACur || f.B.Boot != NewRole || f.B.Cur != NewRole {
				return refuse(ReasonSystemChanged), true
			}
		}
	}
	return Decision{}, false
}

func unmatched() Decision { return refuse(ReasonUnmatched) }

// finalUsable is the W4 check, always re-run: the final snapshot is on both
// sides, pinned, whole, taken with PostgreSQL shut down, carries node B's
// quiesced claim and holds the data node B holds. Before the left marker
// exists the final must also match node B's content revision (any write since
// forces a new pass); after it, node B's revision may move (a unit started at
// a reboot) but its database cannot, because the fence refuses PostgreSQL.
func finalUsable(f Facts) bool {
	fn := f.Final
	if !(fn.OnA && fn.PinA && fn.PinB && !fn.Corrupt && fn.Clean) {
		return false
	}
	if !fn.Claim.is(SiteB, f.Rec.E, PhaseQuiesced) || fn.Data != f.B.Copy.Data {
		return false
	}
	return f.B.Left >= f.Rec.E || fn.Rev == f.B.Copy.Rev
}

// finalFreshOnB is whether the snapshot on B is the one to ship.
func finalFreshOnB(f Facts) bool {
	fn := f.Final
	return fn.OnB && fn.PinB && fn.Clean && fn.Claim.is(SiteB, f.Rec.E, PhaseQuiesced) &&
		fn.Rev == f.B.Copy.Rev && fn.Data == f.B.Copy.Data
}

func nextForward(f Facts) Decision {
	if f.A.Boot == NewRole {
		return forwardPastPONR(f)
	}
	e := f.Rec.E
	cB := f.B.Copy.Claim
	switch {
	case cB.is(SiteB, e, PhaseHome):
		if f.B.Left >= e || f.A.Copy.Present || f.B.ReadOnly || !f.B.Mounted {
			return unmatched()
		}
		if f.Computers { // W1
			return do(StopComputers())
		}
		return do(WriteClaim(HostB, ok(SiteB, e, PhaseQuiesced))) // W2, the fence first
	case cB.is(SiteB, e, PhaseQuiesced):
		return forwardQuiesced(f)
	}
	return unmatched()
}

func forwardQuiesced(f Facts) Decision {
	A, B := &f.A, &f.B
	e := f.Rec.E
	if f.Computers { // W2's check: no Firecracker process may run on node A
		return do(StopComputers())
	}
	if B.Left < e {
		if A.Copy.Present || B.ReadOnly || !B.Mounted {
			return unmatched()
		}
		if B.Vmctl {
			return do(StopUnit(HostB, UnitVmctl))
		}
		if B.Others {
			return do(StopUnit(HostB, UnitOthers))
		}
		if !f.Heads.Present {
			if B.PG { // CHECKPOINT and the heads need a running PostgreSQL
				return do(WriteHeads())
			}
			// the fence keeps PostgreSQL down under the quiesced claim and the
			// heads cannot be read: abort, written as a durable fact
			return do(WriteAbort())
		}
		if B.PG {
			return do(StopUnit(HostB, UnitPG))
		}
		if !finalFreshOnB(f) || f.Final.Corrupt {
			return do(SnapFinal())
		}
		if !f.Final.OnA {
			return do(ShipFinal())
		}
		if !finalUsable(f) {
			return unmatched()
		}
		return do(WriteLeft(HostB, e)) // the left marker before read-only
	}
	// B is fenced: the left marker is durable.
	if !A.Copy.Present && !finalUsable(f) {
		return do(WriteAbort()) // a final that fails its checks is never promoted
	}
	switch {
	case B.Others:
		return do(StopUnit(HostB, UnitOthers))
	case B.Vmctl:
		return do(StopUnit(HostB, UnitVmctl))
	case B.PG:
		return do(StopUnit(HostB, UnitPG))
	case !B.ReadOnly:
		return do(SetRO(HostB, true))
	case B.Mounted:
		return do(Unmount(HostB))
	case B.Boot == OldRole:
		return do(Profile(HostB, NewRole))
	case B.Cur == OldRole:
		return do(Activate(HostB))
	case !A.Copy.Present && !f.Mark:
		return do(WriteMark()) // node A provably holds no state until this is on node B
	case !A.Copy.Present:
		return do(SnapshotA())
	}
	// Node A holds a copy: it must still be provably B's last content, and the
	// final it came from must still be whole, before anything more is written.
	if A.Copy.Corrupt || !(f.Final.OnA && !f.Final.Corrupt) || A.Copy.Data != B.Copy.Data {
		return do(WriteAbort())
	}
	if A.ReadOnly {
		return unmatched()
	}
	cA := A.Copy.Claim
	switch {
	case cA.is(SiteB, e, PhaseQuiesced):
		return do(WriteClaim(HostA, ok(SiteA, e+1, PhasePromoting))) // the claim last
	case cA.is(SiteA, e+1, PhasePromoting):
		return do(Profile(HostA, NewRole)) // the point of no return: one write
	}
	return unmatched()
}

func forwardPastPONR(f Facts) Decision {
	A := &f.A
	e := f.Rec.E
	if A.Copy.Corrupt { // never started, never claimed home, never "done"
		return refuse(ReasonCopyCorrupt)
	}
	if A.ReadOnly {
		return unmatched()
	}
	if A.Cur != NewRole {
		return do(Activate(HostA))
	}
	cA := A.Copy.Claim
	switch {
	case cA.is(SiteA, e+1, PhasePromoting):
		switch {
		case !A.PG:
			return do(StartUnit(HostA, UnitPG))
		case A.Copy.Sites != SiteA:
			return do(AdoptHome())
		case !A.PtrSynced:
			return do(SyncPtrs())
		case A.Others && A.OthersStale:
			return do(StopUnit(HostA, UnitOthers))
		case !A.Others:
			return do(StartUnit(HostA, UnitOthers))
		}
		return do(WriteClaim(HostA, ok(SiteA, e+1, PhaseHome))) // the claim last
	case cA.is(SiteA, e+1, PhaseHome):
		switch {
		case !A.PG:
			return do(StartUnit(HostA, UnitPG))
		case !A.Others:
			return do(StartUnit(HostA, UnitOthers))
		case !A.Vmctl:
			return do(StartUnit(HostA, UnitVmctl))
		case !f.Computers:
			return do(StartComputers())
		}
		return done()
	}
	return unmatched()
}

// nextUnreachable is every decision while node A cannot be reached. Forward
// work waits. The abort may return node B to home without node A only when node
// A provably never held a state: no mark on node B means no write that could
// give node A a state was ever issued, so no copy of node A can be admitted.
// With the mark, the abort needs node A's left marker first, and waits.
func nextUnreachable(f Facts) Decision {
	if !f.AbortIntent || f.Mark {
		return wait()
	}
	return nextAbortB(f, false)
}

// nextAbort is the one exit before the point of no return. Node A's side
// first (its left marker, then its copy), then node B's.
func nextAbort(f Facts) Decision {
	e := f.Rec.E
	if f.A.Copy.Present {
		if f.A.Left != e+1 {
			return do(WriteLeft(HostA, e+1))
		}
		return do(DeleteStateA())
	}
	return nextAbortB(f, true)
}

// nextAbortB: the profile back to its old system, read-write, the mount, the
// claim home at e+2 last, then the switch and the units; the computers last,
// and they are node A's to start.
func nextAbortB(f Facts, aReachable bool) Decision {
	B := &f.B
	e := f.Rec.E
	cB := B.Copy.Claim
	if !(cB.is(SiteB, e, PhaseHome) || cB.is(SiteB, e, PhaseQuiesced) || cB.is(SiteB, e+2, PhaseHome)) || B.Copy.Sites != SiteB {
		return unmatched()
	}
	switch {
	case B.Boot == NewRole:
		return do(Profile(HostB, OldRole))
	case B.ReadOnly:
		return do(SetRO(HostB, false))
	case !B.Mounted:
		return do(Mount(HostB))
	case cB.Phase == PhaseQuiesced:
		return do(WriteClaim(HostB, ok(SiteB, e+2, PhaseHome)))
	case B.Cur == NewRole:
		return do(Activate(HostB))
	case !B.PG:
		return do(StartUnit(HostB, UnitPG))
	case !B.Vmctl:
		return do(StartUnit(HostB, UnitVmctl))
	case !B.Others:
		return do(StartUnit(HostB, UnitOthers))
	case !aReachable:
		return wait()
	case !f.Computers:
		return do(StartComputers())
	}
	return done()
}
