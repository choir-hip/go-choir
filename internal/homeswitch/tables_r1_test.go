package homeswitch

// Revision 1 of the design (commit 286e04e30, section 4), encoded as a second
// set of tables so that the check can be shown to find what the two seats
// found in it. Where the document's text leaves a choice, both readings are
// cells, and the check explores each; where it is silent the reading is
// stated beside the cell. Nothing here is a recommendation.

const (
	r1Seal uint8 = iota + 40
	r1Unseal
	r1Release
	r1Reclaim
	r1StepDown
	r1ReceivePull
	r1ReceiveRetained
	r1Take
	r1Decline
	r1Reprint
)

// gate1: revision 1's fence reads the claim inside the state (4.3 invariant
// 7: "admitted by the fence"), and the handoff file not at all.
func gate1(w *TW, isA bool) bool {
	h := w.host(isA)
	if h.RO || h.Unm || !h.St {
		return false
	}
	if !isA {
		return h.Site == cSiteB && (h.Phase == cpHome || h.Phase == cpPromoting) && h.Left < h.Epoch
	}
	return h.Site == cSiteA && (h.Phase == cpPromoting || h.Phase == cpHome)
}

func exec1(t *Tables, w *TW, isA bool, r *TRun) bool {
	b, a := &w.B, &w.A
	switch r.Script {
	case r1Reprint:
		if r.Rec.K != RKNone {
			w.emit(r.Rec)
		}
		return true
	case r1Seal:
		switch r.Step {
		case 0:
			b.S, b.T = TSSealing, r.T
		case 1:
			b.Phase = cpQuiesced
		case 2:
			b.W = false
		case 3:
			b.RO = true
		case 4:
			b.S = TSSealed
			w.emit(TRec{RKSealed, r.T, 0}) // the final does not exist yet: shipping takes it when node A pulls
			return true
		}
	case r1Unseal: // no in-progress state: the handoff file keeps reading sealed until the end
		switch r.Step {
		case 0:
			b.RO = false
		case 1:
			w.setClaim(b, cSiteB, cpHome, r.T+1)
		case 2:
			b.W = t.Gate(w, false)
		case 3:
			b.S, b.T = TSHome, r.T+1
			return true
		}
	case r1Release: // left marker, unmount, handoff: no in-progress state
		switch r.Step {
		case 0:
			b.F, b.Left = r.F, r.T
		case 1:
			b.Unm = true
		case 2:
			b.S = TSReleased
			w.emit(TRec{RKReleased, r.T, b.F})
			return true
		}
	case r1Reclaim:
		switch r.Step {
		case 0:
			b.Unm = false
		case 1:
			b.RO = false
		case 2:
			w.setClaim(b, cSiteB, cpHome, r.T+1)
		case 3:
			b.W = t.Gate(w, false)
		case 4:
			b.S, b.T = TSHome, r.T+1
			return true
		}
	case r1StepDown:
		switch r.Step {
		case 0:
			b.Prof, b.W = true, false
		case 1:
			b.S = TSSite
			return true
		}
	case r1ReceivePull: // handoff received(T) in progress; shipping takes a new snapshot and pulls it
		switch r.Step {
		case 0:
			a.S, a.T = TSReceived, r.T
		case 1:
			w.NF++
			f := w.NF
			b.Gen++
			w.Fin[f] = TFin{On: true, Ctr: b.Ctr, Gen: b.Gen, Tok: r.T}
			a.F = f
			a.Rcv[f], a.RcvCtr[f] = true, b.Ctr
		case 2:
			w.emit(TRec{RKReceived, r.T, a.F})
			return true
		}
	case r1ReceiveRetained: // "re-verifying the retained copy": no network
		switch r.Step {
		case 0:
			a.S, a.T = TSReceived, r.T
		case 1:
			w.emit(TRec{RKReceived, r.T, a.F})
			return true
		}
	case r1Take:
		switch r.Step {
		case 0:
			a.S = TSTaking
		case 1:
			a.St, a.Ctr, a.StF = true, a.RcvCtr[a.F], a.F
		case 2:
			w.setClaim(a, cSiteA, cpPromoting, r.T)
		case 3: // the boot profile: the point of no return of revision 1
			a.Prof = true
		case 4:
			a.S = TSCommitted
		case 5:
			a.W = t.Gate(w, true)
		case 6:
			a.Phase = cpHome
		case 7:
			a.S = TSHome
			w.emit(TRec{RKHome, a.T, a.F})
			return true
		}
	case r1Decline:
		switch r.Step {
		case 0:
			a.S, a.T = TSDeclining, r.T
		case 1:
			a.St = false
		case 2:
			a.S = TSDeclined
			if a.T > w.MaxDecl {
				w.MaxDecl = a.T
			}
			w.emit(TRec{RKDeclined, a.T, a.F})
			return true
		}
	}
	return false
}

// Rev1 returns the tables of revision 1.
func Rev1() *Tables {
	// one attempt and fewer finals: the four traces need no more, and the fixture
	// is not the design
	t := &Tables{Name: "revision 1", Gate: gate1, Exec: exec1, MaxSeals: 1, MaxFin: 3, MaxWrites: 1}
	t.B = []Cell{
		{S: TSHome, Op: TOpSeal, Rec: RKNone, Script: r1Seal, Mint: true, Guard: func(w *TW, h *THost, r TRec) bool {
			return int(h.T)+1 <= TMaxTok && int(w.Seals) < t.MaxSeals
		}},
		// unseal: "sealing(T) or sealed(T)"; refused once release wrote its marker (revision 1's failure list, 17 and 29)
		{S: TSSealing, Op: TOpRestore, Rec: RKAny, Script: r1Unseal, Guard: func(w *TW, h *THost, r TRec) bool { return h.Left < h.T }},
		{S: TSSealed, Op: TOpRestore, Rec: RKAny, Script: r1Unseal, Guard: func(w *TW, h *THost, r TRec) bool { return h.Left < h.T }},
		// release: sealed(T), the received record, invariant 8 (read-only, readable, the named final's generation is the state's)
		{S: TSSealed, Op: TOpRelease, Rec: RKReceived, Script: r1Release, Guard: func(w *TW, h *THost, r TRec) bool {
			f := w.Fin[r.F]
			return r.T == h.T && h.RO && !h.Unm && f.On && f.Gen == h.Gen
		}},
		// reclaim: released(T), the declined record, node B still on its home system
		{S: TSReleased, Op: TOpRestore, Rec: RKDeclined, Script: r1Reclaim, Guard: func(w *TW, h *THost, r TRec) bool {
			return r.T == h.T && r.F == h.F && !h.Prof
		}},
		{S: TSReleased, Op: TOpStepDown, Rec: RKHome, Script: r1StepDown, Guard: func(w *TW, h *THost, r TRec) bool {
			return r.T == h.T && r.F == h.F
		}},
	}
	recvOK := func(w *TW, h *THost, r TRec) bool { return !h.St && r.T >= h.T }
	pull := func(w *TW, h *THost, r TRec) bool { return recvOK(w, h, r) && w.B.RO && int(w.NF) < t.MaxFin }
	retained := func(w *TW, h *THost, r TRec) bool { return recvOK(w, h, r) && h.F != 0 && h.Rcv[h.F] }
	for _, s := range []TS{TSSite, TSReceived, TSDeclined} {
		t.A = append(t.A,
			Cell{S: s, Op: TOpReceive, Rec: RKSealed, Script: r1ReceivePull, Guard: pull, Note: "pull a new final"},
			Cell{S: s, Op: TOpReceive, Rec: RKSealed, Script: r1ReceiveRetained, Guard: retained, Note: "re-verify the retained copy"})
	}
	takeOK := func(w *TW, h *THost, r TRec) bool { return r.T == h.T && r.F == h.F && !h.Prof }
	t.A = append(t.A,
		Cell{S: TSReceived, Op: TOpTake, Rec: RKReleased, Script: r1Take, Guard: takeOK},
		Cell{S: TSTaking, Op: TOpTake, Rec: RKReleased, Script: r1Take, Start: 1, Guard: takeOK},
		Cell{S: TSCommitted, Op: TOpTake, Rec: RKReleased, Script: r1Take, Start: 5, Guard: func(w *TW, h *THost, r TRec) bool {
			return r.T == h.T && r.F == h.F
		}})
	// decline: any state before committed(T) and the boot profile old; works when node A received nothing (token: its own)
	for _, s := range []TS{TSSite, TSReceived, TSTaking, TSDeclining, TSDeclined} {
		t.A = append(t.A, Cell{S: s, Op: TOpDecline, Rec: RKAny, Script: r1Decline, Guard: func(w *TW, h *THost, r TRec) bool { return !h.Prof }})
	}
	t.Prog = []InProgress{{TSSealing, TOpSeal, TOpRestore}}
	return t
}
