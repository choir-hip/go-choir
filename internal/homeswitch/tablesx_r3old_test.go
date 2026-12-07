package homeswitch

// Revision 3 as it stood at commit c21d4ba48, before the amendment of the
// appendix (commit e4d923a93 of the design): the third regression set. The
// check must still find in it the trace the model found, (i) of the design:
// take stops the site controller, the controller is started again before the
// commit, and after the commit it starts a computer. Its scripts name node B
// and node A directly (the rows are restricted to one host each), exactly as
// they were.

// ---------------------------------------------------------------------------
// Revision 3: appendix A, transcribed.

func oldSealScript() []XStep {
	return []XStep{
		{Name: "s0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool {
			b := &w.B
			return b.Hx && b.S == TSHome && b.Phase == cpHome && b.Site == cSiteB && b.Epoch == b.T && (b.Left == 0 || b.Left < b.T) &&
				b.Mnt && !b.RO && !b.Mt // no balance running
		}, Eff: func(w *XW, isA bool, r *XRun) {
			b := &w.B
			b.S, b.T, b.Fid, b.Fset = TSSealing, r.T, w.Seals, false // H := sealing(T) {S, final_id}
		}},
		{Name: "s1", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.B.Phase = cpQuiesced; w.B.Epoch = r.T - 1 }},
		{Name: "s2", Eff: func(w *XW, isA bool, r *XRun) { w.B.Wr, w.B.Ctl = false, ctlNone }, // stop the gate: every dependent
			Post: func(w *XW, isA bool, r *XRun) bool { return !w.B.Wr }},
		{Name: "s3", Must: func(w *XW, isA bool, r *XRun) bool { return !w.B.Wr }}, // shut down; nothing open for writing
		{Name: "s4", Eff: func(w *XW, isA bool, r *XRun) { w.B.RO = true }},
		{Name: "s5", Must: func(w *XW, isA bool, r *XRun) bool { return w.B.RO }, Eff: func(w *XW, isA bool, r *XRun) { // shipping final --id final_id
			b := &w.B
			b.Gen++
			b.Fx[b.Fid], b.FGen[b.Fid], b.FCtr[b.Fid] = true, b.Gen, b.Ctr
		}},
		{Name: "s5b", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.B.Fset = true }}, // H.F := uuid, after
		{Name: "s6", Must: func(w *XW, isA bool, r *XRun) bool {
			b := &w.B
			return b.Fx[b.Fid] && b.RO && b.FGen[b.Fid] == b.Gen
		}},
		{Name: "s7", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
			w.B.S = TSSealed
			w.emit(TRec{RKSealed, r.T, w.B.Fid})
		}},
	}
}

func oldRestoreScript() []XStep {
	return []XStep{
		{Name: "r0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool {
			b := &w.B
			return b.S == TSSealing || b.S == TSSealed || b.S == TSReleased
		}, Eff: func(w *XW, isA bool, r *XRun) {
			b := &w.B
			b.Auth = 1
			if b.S == TSReleased {
				b.Auth = 2
			}
			b.S = TSRestoring
		}},
		{Name: "r1", Eff: func(w *XW, isA bool, r *XRun) { w.B.Mnt = true }}, // the mount point of S, or mount it
		{Name: "r2", Eff: func(w *XW, isA bool, r *XRun) { w.B.RO = false }},
		{Name: "r3", Eff: func(w *XW, isA bool, r *XRun) {
			if b := &w.B; b.Auth == 1 && b.Fid != 0 {
				b.Fx[b.Fid] = false // unpin and delete the final, if it exists
			}
		}},
		{Name: "r4", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.B.Site, w.B.Phase, w.B.Epoch = cSiteB, cpHome, r.T+1 }},
		{Name: "r5", Eff: func(w *XW, isA bool, r *XRun) {
			// the gate's long-running dependents; then the timers. A timer-started one-shot is never started or waited for.
			if w.B.Cur == sysHome {
				if XCurrent.Gate(w, false) {
					w.B.Wr = true
				}
				if XCurrent.FenceCtl(w, false) {
					w.B.Ctl = ctlHome
				}
			}
		}, Post: func(w *XW, isA bool, r *XRun) bool { return w.B.Wr }},
		{Name: "r6", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.B.S, w.B.T = TSHome, r.T+1 }},
	}
}

func oldReleaseScript() []XStep {
	return []XStep{
		{Name: "l0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool {
			b := &w.B
			return b.S == TSSealed && r.Rec.F == b.Fid && b.RO && b.Fx[b.Fid] && b.FGen[b.Fid] == b.Gen
		}, Eff: func(w *XW, isA bool, r *XRun) { w.B.S = TSReleasing }},
		{Name: "l1", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.B.Left = w.B.T - 1 }}, // the left marker {epoch T-1, final F, token T}
		{Name: "l2", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
			w.B.S = TSReleased
			w.emit(TRec{RKReleased, w.B.T, w.B.Fid})
		}},
	}
}

func oldStepDownScript() []XStep {
	return []XStep{
		{Name: "d0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool { return w.B.S == TSReleased }, Eff: func(w *XW, isA bool, r *XRun) {
			w.B.S, w.B.Clo = TSSteppingDown, true // site_closure named
		}},
		// d1 is "profile := site_closure; its switch-to-configuration switch": two writes, and a power cut may fall between them
		{Name: "d1a", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.B.Prof = sysSite }},
		{Name: "d1b", Eff: func(w *XW, isA bool, r *XRun) {
			b := &w.B
			b.Cur, b.Mnt, b.Wr = sysSite, false, false
		}},
		{Name: "d2", Eff: func(w *XW, isA bool, r *XRun) { // restart the controller; its role is site
			b := &w.B
			b.Ctl = ctlNone
			if XCurrent.SiteCtl(w, false) {
				b.Ctl = ctlSite
			}
		}},
		{Name: "d3", Must: func(w *XW, isA bool, r *XRun) bool { return !w.B.Wr && w.B.Ctl != ctlHome }},
		{Name: "d4", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.B.S = TSSite }},
	}
}

func oldReceiveScript() []XStep {
	return []XStep{
		{Name: "v0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool { return !w.A.Wex }, Eff: func(w *XW, isA bool, r *XRun) {
			a := &w.A
			a.S, a.T, a.Fid = TSReceiving, r.T, r.F
			a.Wnamed, a.PGnamed, a.Clo, a.Cur0 = true, true, true, true // w_path, pg_run, home_closure, cur0/prof0
		}},
		{Name: "v1", Must: func(w *XW, isA bool, r *XRun) bool { return w.B.Fx[w.A.Fid] }, Eff: func(w *XW, isA bool, r *XRun) { // pull final_id
			a := &w.A
			a.Rx[a.Fid], a.RCtr[a.Fid] = true, w.B.FCtr[a.Fid]
		}},
		{Name: "v1b", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.A.Rset = true }}, // H.R := uuid, after
		{Name: "v2", Must: func(w *XW, isA bool, r *XRun) bool { return w.A.Rx[w.A.Fid] }},
		{Name: "v3", Must: func(w *XW, isA bool, r *XRun) bool { return !w.A.Wex }, Eff: func(w *XW, isA bool, r *XRun) { // writable snapshot of R at w_path
			a := &w.A
			a.Wex, a.Wsrc, a.Ctr = true, a.Fid, a.RCtr[a.Fid]
			a.Site, a.Phase, a.Epoch, a.Mk = cSiteB, cpQuiesced, r.T-1, cSiteB // what the copy of the final carries
		}},
		{Name: "v3b", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.A.Wset = true }}, // H.W := uuid, after
		{Name: "v4", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.A.Site, w.A.Phase, w.A.Epoch = cSiteA, cpPromoting, r.T }},
		{Name: "v5a", Eff: func(w *XW, isA bool, r *XRun) { w.A.PG = true }},  // the private server under pg_run
		{Name: "v5b", Eff: func(w *XW, isA bool, r *XRun) { w.A.PG = false }}, // adopt-home, read back, clean stop
		{Name: "v6", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
			w.A.S = TSReceived
			w.emit(TRec{RKReceived, r.T, w.A.Fid})
		}},
	}
}

func oldDeclineScript() []XStep {
	return []XStep{
		{Name: "n0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool { return w.A.S == TSReceiving || w.A.S == TSReceived }, Eff: func(w *XW, isA bool, r *XRun) {
			if w.A.S == TSReceiving {
				w.A.S = TSClearing
			} else {
				w.A.S = TSDeclining
			}
		}},
		{Name: "n1", Eff: func(w *XW, isA bool, r *XRun) { w.A.PG = false }}, // stop the server, remove its run directory and namespace
		{Name: "n2", Must: func(w *XW, isA bool, r *XRun) bool {
			a := &w.A
			if !a.Wex {
				return true
			}
			// uuid = H.W and parent = H.R; or H.W unset, H.R set and parent = H.R; and not mounted, held by none
			return a.Wsrc == a.Fid && (a.Wset || a.Rset) && !a.Mnt
		}, Eff: func(w *XW, isA bool, r *XRun) {
			a := &w.A
			a.Wex, a.Wsrc, a.Ctr, a.Site, a.Phase, a.Epoch, a.Mk, a.Mnt = false, 0, 0, 0, 0, 0, 0, false
		}},
		{Name: "n3"}, // unpin R
		{Name: "n4", Eff: func(w *XW, isA bool, r *XRun) {
			if w.A.Ctl == ctlNone && XCurrent.SiteCtl(w, true) {
				w.A.Ctl = ctlSite
			}
		}},
		{Name: "n5", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
			a := &w.A
			from := a.S
			a.Wnamed, a.Wset, a.Rset, a.PGnamed, a.Clo, a.Cur0 = false, false, false, false, false, false
			if from == TSClearing {
				a.S = TSSite
				return
			}
			a.S = TSDeclined
			if a.T > a.Decl {
				a.Decl = a.T
			}
			w.emit(TRec{RKDeclined, a.T, a.Fid})
		}},
	}
}

func oldTakeScript() []XStep {
	return []XStep{
		{Name: "k0", Must: func(w *XW, isA bool, r *XRun) bool { return w.A.S == TSReceived }},
		{Name: "k1", Must: func(w *XW, isA bool, r *XRun) bool {
			a := &w.A
			return a.Rx[a.Fid] && a.Wex && a.Wset && a.Rset && a.Wsrc == a.Fid && a.Site == cSiteA && a.Phase == cpPromoting && a.Epoch == a.T
		}},
		{Name: "k2", Must: func(w *XW, isA bool, r *XRun) bool {
			a := &w.A
			return a.Clo && a.Cur == sysSite && a.Prof == sysSite // the keys, the closure, room (not modelled); cur = cur0, prof = prof0
		}},
		{Name: "k3", Eff: func(w *XW, isA bool, r *XRun) { w.A.Ctl = ctlNone }}, // systemctl stop the controller
		{Name: "k4", Must: func(w *XW, isA bool, r *XRun) bool { return w.A.Vm == 0 }, Fail: func(w *XW, isA bool, r *XRun) {
			if w.A.Ctl == ctlNone && XCurrent.SiteCtl(w, true) {
				w.A.Ctl = ctlSite // a refusal in k0..k4 starts the controller again before exit 3
			}
		}},
		{Name: "k5", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.A.S = TSCommitted }}, // the point of no return
		{Name: "k6", Eff: func(w *XW, isA bool, r *XRun) {
			if w.A.Ctl != ctlHome {
				w.A.Ctl = ctlNone
			}
		}, Post: func(w *XW, isA bool, r *XRun) bool { return w.A.Vm == 0 }},
		// k7 is "profile := home_closure; its switch-to-configuration switch": the bootloader's write, then the switch (A.4 names the cut between)
		{Name: "k7a", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.A.Prof = sysHome }},
		{Name: "k7b", Eff: func(w *XW, isA bool, r *XRun) {
			a := &w.A
			if a.Cur != sysHome {
				a.Cur = sysHome
				a.Mnt = a.Wex
				XCurrent.startUnits(w, true)
			}
		}, Post: func(w *XW, isA bool, r *XRun) bool { return XCurrent.Gate(w, true) && w.A.Wr }},
		{Name: "k8", Must: func(w *XW, isA bool, r *XRun) bool { return w.A.Cur == sysHome }}, // the pointer sync
		{Name: "k9", Eff: func(w *XW, isA bool, r *XRun) {
			if !w.A.Wr && XCurrent.Gate(w, true) {
				w.A.Wr = true
			}
		}, Post: func(w *XW, isA bool, r *XRun) bool { return w.A.Wr }},
		{Name: "k10"}, // home, read from the running database, is me (the adoption of receive's v5)
		{Name: "k11", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.A.Phase = cpHome }},
		{Name: "k12", Must: func(w *XW, isA bool, r *XRun) bool { return w.A.Vm == 0 }, Eff: func(w *XW, isA bool, r *XRun) {
			w.A.Ctl = ctlNone // systemctl restart: the old process is replaced
			if XCurrent.FenceCtl(w, true) {
				w.A.Ctl = ctlHome
			}
		}, Post: func(w *XW, isA bool, r *XRun) bool { return w.A.Ctl == ctlHome }},
		{Name: "k13"}, // the follow user and its key file are absent
		{Name: "k14", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
			w.A.S = TSHome
			w.emit(TRec{RKHome, w.A.T, w.A.Fid})
		}},
	}
}

// Rev3Old is revision 3 as it stood at commit c21d4ba48, before the amendment of e4d923a93: the third regression set.
func Rev3Old() *XTables {
	t := &XTables{Name: "revision 3 as of c21d4ba48", Gate: a5Gate, FenceCtl: a5FenceCtl, SiteCtl: a5SiteCtl, Maint: a5Maint, ModuleFile: true, LegacyP6: true, MaxSeals: 1, MaxWrites: 1, MaxVm: xMaxVm}
	t.Scripts = map[uint8][]XStep{xsSeal: oldSealScript(), xsRestore: oldRestoreScript(), xsRelease: oldReleaseScript(), xsStepDown: oldStepDownScript(),
		xsReceive: oldReceiveScript(), xsDecline: oldDeclineScript(), xsTake: oldTakeScript()}
	sealOK := func(w *XW, h *XH, r TRec) bool { return int(h.T)+1 <= TMaxTok && int(w.Seals) < t.MaxSeals }
	t.Rows = []XRow{
		// node B (A.2)
		{Only: 1, S: TSHome, Op: TOpSeal, Rec: RKNone, Scr: xsSeal, Mint: true, Guard: sealOK},
		{Only: 1, S: TSSealing, Op: TOpRestore, Rec: RKNone, Scr: xsRestore},
		{Only: 1, S: TSSealed, Op: TOpSeal, Rec: RKNone, Reprint: true},
		{Only: 1, S: TSSealed, Op: TOpRelease, Rec: RKReceived, Scr: xsRelease, Guard: sameTF},
		{Only: 1, S: TSSealed, Op: TOpRestore, Rec: RKNone, Scr: xsRestore},
		{Only: 1, S: TSReleasing, Op: TOpRelease, Rec: RKNone, Scr: xsRelease, Start: 1},
		{Only: 1, S: TSReleased, Op: TOpRelease, Rec: RKNone, Reprint: true},
		{Only: 1, S: TSReleased, Op: TOpRestore, Rec: RKDeclined, Scr: xsRestore, Guard: sameTF},
		{Only: 1, S: TSReleased, Op: TOpStepDown, Rec: RKHome, Scr: xsStepDown, Guard: sameTF},
		{Only: 1, S: TSRestoring, Op: TOpRestore, Rec: RKNone, Scr: xsRestore, Start: 1},
		{Only: 1, S: TSSteppingDown, Op: TOpStepDown, Rec: RKNone, Scr: xsStepDown, Start: 1},
		// site(T) step-down: noop, exit 0: no row needed (nothing changes)
		// node A
		{Only: 2, S: TSSite, Op: TOpReceive, Rec: RKSealed, Scr: xsReceive, Guard: func(w *XW, h *XH, r TRec) bool { return r.T >= h.T }},
		{Only: 2, S: TSReceiving, Op: TOpDecline, Rec: RKNone, Scr: xsDecline},
		{Only: 2, S: TSClearing, Op: TOpDecline, Rec: RKNone, Scr: xsDecline, Start: 1},
		{Only: 2, S: TSReceived, Op: TOpReceive, Rec: RKSealed, Reprint: true, Guard: sameTF},
		{Only: 2, S: TSReceived, Op: TOpTake, Rec: RKReleased, Scr: xsTake, Guard: sameTF},
		{Only: 2, S: TSReceived, Op: TOpDecline, Rec: RKNone, Scr: xsDecline},
		{Only: 2, S: TSDeclining, Op: TOpDecline, Rec: RKNone, Scr: xsDecline, Start: 1},
		{Only: 2, S: TSDeclined, Op: TOpReceive, Rec: RKSealed, Scr: xsReceive, Guard: func(w *XW, h *XH, r TRec) bool { return r.T > h.T }},
		{Only: 2, S: TSDeclined, Op: TOpDecline, Rec: RKNone, Reprint: true},
		{Only: 2, S: TSCommitted, Op: TOpTake, Rec: RKNone, Scr: xsTake, Start: 6},
		{Only: 2, S: TSHome, Op: TOpTake, Rec: RKNone, Reprint: true},
	}
	t.Prog = []InProgress{
		{TSSealing, TOpSeal, TOpRestore}, {TSReleasing, TOpRelease, TOpNone}, {TSRestoring, TOpRestore, TOpNone},
		{TSSteppingDown, TOpStepDown, TOpNone}, {TSReceiving, TOpReceive, TOpDecline}, {TSClearing, TOpDecline, TOpNone},
		{TSDeclining, TOpDecline, TOpNone}, {TSCommitted, TOpTake, TOpNone},
	}
	return t
}
