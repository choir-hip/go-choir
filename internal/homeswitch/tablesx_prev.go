package homeswitch

// Revision 3 as amended at commit e4d923a93 (before the restatement of property
// 6 at commit 62f20e236), as transcribed at ca4f0c4c8: the fourth regression
// set. Its scripts have no step Q, no k7d and no proofs; a controller that is
// running may start a computer at any time; and property 6 is checked in its
// first wording (LegacyP6).

func prevSealScript() []XStep {
	return []XStep{
		{Name: "s0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool {
			h := w.host(isA)
			return h.Hx && h.S == TSHome && h.Phase == cpHome && h.Site == meSite(isA) && h.Epoch == h.T && (h.Left == 0 || h.Left < h.T) &&
				h.Mnt && !h.Hold && !h.Mt // M, RW, no balance running, the holder scan finds nothing
		}, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.S, h.T, h.Fid, h.Fset, h.Swt, h.Act = TSSealing, r.T, w.Seals, false, false, false // H := sealing(T) {S, final_id}
		}},
		{Name: "s1", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { h := w.host(isA); h.Phase, h.Epoch = cpQuiesced, r.T-1 }},
		{Name: "s2", Eff: func(w *XW, isA bool, r *XRun) { h := w.host(isA); h.Wr, h.Ctl = false, ctlNone }, // stop the gate and so every dependent
			Post: func(w *XW, isA bool, r *XRun) bool { return !w.host(isA).Wr }},
		{Name: "s3", Must: func(w *XW, isA bool, r *XRun) bool { return !w.host(isA).Wr }}, // the control file says shut down, read while mounted
		{Name: "s4", Eff: func(w *XW, isA bool, r *XRun) { // a plain unmount: it fails while a descriptor is held
			if h := w.host(isA); !h.Hold {
				h.Mnt = false
			}
		}, Post: func(w *XW, isA bool, r *XRun) bool { return !w.host(isA).Mnt }},
		{Name: "s5", Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).RO = true }, // top level mounted in the operation's namespace; sync; flag; sync; G1
			Post: func(w *XW, isA bool, r *XRun) bool { return !w.host(isA).Mnt }}, // mountinfo once more
		{Name: "s6", Must: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).RO }, Eff: func(w *XW, isA bool, r *XRun) { // shipping final --id final_id
			h := w.host(isA)
			h.Gen++
			h.Fx[h.Fid], h.FGen[h.Fid], h.FCtr[h.Fid] = true, h.Gen, h.Ctr
		}},
		{Name: "s6b", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).Fset = true }}, // H.F := uuid, after
		{Name: "s7", Must: func(w *XW, isA bool, r *XRun) bool {
			h := w.host(isA)
			return h.Fx[h.Fid] && h.RO && h.FGen[h.Fid] == h.Gen && !h.Mnt
		}},
		{Name: "s8", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.S = TSSealed
			w.emit(TRec{RKSealed, r.T, h.Fid})
		}},
	}
}

func prevRestoreScript() []XStep {
	return []XStep{
		{Name: "r0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool {
			h := w.host(isA)
			return h.S == TSSealing || h.S == TSSealed || h.S == TSReleased
		}, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.Auth = 1
			if h.S == TSReleased {
				h.Auth = 2
			}
			h.S = TSRestoring
		}},
		{Name: "r1", Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).Mnt = true }},
		{Name: "r2", Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).RO = false }},
		{Name: "r3", Eff: func(w *XW, isA bool, r *XRun) { // unpin and delete the final, in every case: the token is dead
			if h := w.host(isA); h.Fid != 0 {
				h.Fx[h.Fid] = false
			}
		}},
		{Name: "r4", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.Site, h.Phase, h.Epoch = meSite(isA), cpHome, r.T+1
		}},
		{Name: "r5", Eff: func(w *XW, isA bool, r *XRun) { startHomeUnits(XCurrent, w, isA) }, // no timer is started
			Post: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).Wr }},
		{Name: "r6", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { // H := home(T+1), keeping only S
			h := w.host(isA)
			h.S, h.T, h.Fid, h.Auth = TSHome, r.T+1, 0, 0
			clearNames(h)
		}},
	}
}

func prevReleaseScript() []XStep {
	return []XStep{
		{Name: "l0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool {
			h := w.host(isA)
			return h.S == TSSealed && r.Rec.F == h.Fid && h.RO && h.Fx[h.Fid] && h.FGen[h.Fid] == h.Gen
		}, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).S = TSReleasing }},
		{Name: "l1", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { h := w.host(isA); h.Left = h.T - 1 }},
		{Name: "l2", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.S = TSReleased
			w.emit(TRec{RKReleased, h.T, h.Fid})
		}},
	}
}

func prevStepDownScript() []XStep {
	return []XStep{
		{Name: "d0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).S == TSReleased }, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.S, h.Clo, h.Swt = TSSteppingDown, true, false
		}},
		{Name: "d1a", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).Prof = sysSite }}, // profile := site_closure
		{Name: "d1b", Eff: func(w *XW, isA bool, r *XRun) { // the bootloader's entry, then the units: skip only if switched and cur equals it
			h := w.host(isA)
			if !(h.Swt && h.Cur == sysSite) {
				h.Cur, h.Mnt, h.Hold, h.Wr = sysSite, false, false, false
			}
		}},
		{Name: "d1c", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).Swt = true }},
		{Name: "d2", Eff: func(w *XW, isA bool, r *XRun) { // restart the controller; its role is site
			h := w.host(isA)
			h.Ctl = ctlNone
			if XCurrent.SiteCtl(w, isA) {
				h.Ctl = ctlSite
			}
		}},
		{Name: "d3", Must: func(w *XW, isA bool, r *XRun) bool { h := w.host(isA); return !h.Wr && h.Ctl != ctlHome }},
		{Name: "d4", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).S = TSSite }},
	}
}

func prevReceiveScript() []XStep {
	return []XStep{
		{Name: "v0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool {
			h := w.host(isA)
			return !h.Wex && !h.Mnt // at(w_path) absent and M false
		}, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.S, h.T, h.Fid, h.Swt, h.Act = TSReceiving, r.T, r.F, false, false
			h.Wnamed, h.PGnamed, h.Clo, h.Cur0 = true, true, true, true // w_path, pg_run, home_closure, cur0/prof0
		}},
		{Name: "v1", Must: func(w *XW, isA bool, r *XRun) bool { return w.other(isA).Fx[w.host(isA).Fid] }, Eff: func(w *XW, isA bool, r *XRun) { // pull final_id
			h := w.host(isA)
			h.Rx[h.Fid], h.RCtr[h.Fid] = true, w.other(isA).FCtr[h.Fid]
		}},
		{Name: "v1b", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).Rset = true }},
		{Name: "v2", Must: func(w *XW, isA bool, r *XRun) bool { h := w.host(isA); return h.Rx[h.Fid] }},
		{Name: "v3", Must: func(w *XW, isA bool, r *XRun) bool { return !w.host(isA).Wex }, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.Wex, h.Wsrc, h.Ctr, h.Gen, h.Hme = true, h.Fid, h.RCtr[h.Fid], 0, false
			h.Site, h.Phase, h.Epoch, h.Mk = meSite(!isA), cpQuiesced, r.T-1, meSite(!isA)
		}},
		{Name: "v3b", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).Wset = true }},
		{Name: "v4", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.Site, h.Phase, h.Epoch = meSite(isA), cpPromoting, r.T
		}},
		{Name: "v5a", Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).PG = true }},
		{Name: "v5b", Eff: func(w *XW, isA bool, r *XRun) { h := w.host(isA); h.PG, h.Hme = false, true }}, // adopt-home, read back, clean stop
		{Name: "v6", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool { return !w.host(isA).PG }, Eff: func(w *XW, isA bool, r *XRun) {
			w.host(isA).S = TSReceived
			w.emit(TRec{RKReceived, r.T, w.host(isA).Fid})
		}},
	}
}

func prevDeclineScript() []XStep {
	return []XStep{
		{Name: "n0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool { h := w.host(isA); return h.S == TSReceiving || h.S == TSReceived }, Eff: func(w *XW, isA bool, r *XRun) {
			if h := w.host(isA); h.S == TSReceiving {
				h.S = TSClearing
			} else {
				h.S = TSDeclining
			}
		}},
		{Name: "n1", Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).PG = false }},
		{Name: "n2", Must: func(w *XW, isA bool, r *XRun) bool {
			h := w.host(isA)
			return !h.Wex || (h.Wsrc == h.Fid && !h.Mnt) // absent; or parent = the copy of final_id, uuid = H.W or H.W unset; not mounted
		}, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.Wex, h.Wsrc, h.Ctr, h.Gen, h.Site, h.Phase, h.Epoch, h.Mk, h.Mnt, h.Hme = false, 0, 0, 0, 0, 0, 0, 0, false, false
		}},
		{Name: "n3"}, // unpin shipping's copy of final_id, whether or not H.R was recorded
		{Name: "n4", Eff: func(w *XW, isA bool, r *XRun) {
			if h := w.host(isA); h.Ctl == ctlNone && XCurrent.SiteCtl(w, isA) {
				h.Ctl = ctlSite
			}
		}},
		{Name: "n5", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			from := h.S
			clearNames(h)
			if from == TSClearing {
				h.S = TSSite
				return
			}
			h.S = TSDeclined
			if h.T > h.Decl {
				h.Decl = h.T
			}
			w.emit(TRec{RKDeclined, h.T, h.Fid})
		}},
	}
}

// untakeScript is decline from taking(T): it undoes what take did before the
// commit and is not final for T.
func prevUntakeScript() []XStep {
	return []XStep{
		{Name: "u0", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).S == TSTaking }, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).S = TSUntaking }},
		{Name: "u1", Eff: func(w *XW, isA bool, r *XRun) {
			if h := w.host(isA); h.Ctl == ctlNone && XCurrent.SiteCtl(w, isA) {
				h.Ctl = ctlSite
			}
		}},
		{Name: "u2", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).S = TSReceived }},
	}
}

func prevTakeScript() []XStep {
	sc := []XStep{
		{Name: "k0", Must: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).S == TSReceived }},
		{Name: "k1", Must: func(w *XW, isA bool, r *XRun) bool {
			h := w.host(isA)
			return h.Rx[h.Fid] && h.Wex && h.Wset && h.Rset && h.Wsrc == h.Fid && h.Site == meSite(isA) && h.Phase == cpPromoting && h.Epoch == h.T
		}},
		{Name: "k2", Must: func(w *XW, isA bool, r *XRun) bool {
			h := w.host(isA)
			return h.Clo && h.Cur == sysSite && h.Prof == sysSite && !h.Mnt // cur = cur0, prof = prof0
		}},
		{Name: "k2w", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).S = TSTaking }},
		{Name: "k3", Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).Ctl = ctlNone }, Post: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).Ctl == ctlNone }},
		{Name: "k4", Must: func(w *XW, isA bool, r *XRun) bool { h := w.host(isA); return h.Vm == 0 && h.Ctl == ctlNone }},
		{Name: "k5", Wr: true, Must: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).S == TSTaking }, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).S = TSCommitted }},
		{Name: "k6", Eff: func(w *XW, isA bool, r *XRun) {
			if h := w.host(isA); h.Ctl != ctlHome {
				h.Ctl = ctlNone
			}
		}, Post: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).Vm == 0 }},
		{Name: "k7a", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).Prof = sysHome }}, // profile := home_closure
		{Name: "k7b", Eff: func(w *XW, isA bool, r *XRun) { // the bootloader's entry, then the units; skip only if activated and cur equals it
			h := w.host(isA)
			if !(h.Act && h.Cur == sysHome) {
				h.Cur = sysHome
				XCurrent.startUnits(w, isA)
			}
		}, Post: func(w *XW, isA bool, r *XRun) bool { return XCurrent.Gate(w, isA) && w.host(isA).Wr }},
		{Name: "k7c", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).Act = true }},
		{Name: "k8", Must: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).Cur == sysHome }},
		{Name: "k9", Eff: func(w *XW, isA bool, r *XRun) {
			if h := w.host(isA); !h.Wr && XCurrent.Gate(w, isA) {
				h.Wr = true
			}
		}, Post: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).Wr }},
		{Name: "k10"}, // home, read from the running database, is me: go to k11, else k10a (set below)
		{Name: "k10a", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).S = TSMending }},
		{Name: "k10b", Eff: func(w *XW, isA bool, r *XRun) { // stop the gate: every writer, and none can start again; adopt-home on W's database
			h := w.host(isA)
			h.Wr, h.Ctl, h.Hme = false, ctlNone, true
		}},
		{Name: "k10c", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).S = TSCommitted }},
		{Name: "k10d", Eff: func(w *XW, isA bool, r *XRun) { startHomeUnits(XCurrent, w, isA) }}, // then k9 again
		{Name: "k11", Wr: true, Eff: func(w *XW, isA bool, r *XRun) { w.host(isA).Phase = cpHome }},
		{Name: "k12", Must: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).Vm == 0 }, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.Ctl = ctlNone // systemctl restart: the old process is replaced
			if XCurrent.FenceCtl(w, isA) {
				h.Ctl = ctlHome
			}
		}, Post: func(w *XW, isA bool, r *XRun) bool { return w.host(isA).Ctl == ctlHome }},
		{Name: "k13"}, // the follow user and its key file are absent
		{Name: "k14", Wr: true, Eff: func(w *XW, isA bool, r *XRun) {
			h := w.host(isA)
			h.S = TSHome
			w.emit(TRec{RKHome, h.T, h.Fid})
		}},
	}
	k11, k9, k10a := at(sc, "k11"), at(sc, "k9"), at(sc, "k10a")
	sc[at(sc, "k10")].Eff = func(w *XW, isA bool, r *XRun) {
		if w.host(isA).Hme {
			r.Step = k11 - 1 // advance adds one
		} else {
			r.Step = k10a - 1
		}
	}
	sc[at(sc, "k10d")].Post = func(w *XW, isA bool, r *XRun) bool { r.Step = k9 - 1; return true }
	return sc
}

// Rev3Prev is revision 3 as amended at commit e4d923a93 and transcribed at ca4f0c4c8: the fourth regression set. Its five findings (the writer left running in sealing(T) after a kill, a maintenance unit running through receive, take and decline, the site controller running in taking(T) and a computer it starts, a writer running in mending(T), and the wedge after k10c) must still be found in it.
func Rev3Prev() *XTables {
	t := &XTables{Name: "revision 3 as amended at e4d923a93", Gate: a5Gate, FenceCtl: a5FenceCtl, SiteCtl: a5SiteCtl, Maint: a5Maint, ModuleFile: true, OwnerDeletes: true, LegacyP6: true, MaxSeals: 1, MaxWrites: 1, MaxVm: xMaxVm}
	t.Scripts = map[uint8][]XStep{xsSeal: prevSealScript(), xsRestore: prevRestoreScript(), xsRelease: prevReleaseScript(), xsStepDown: prevStepDownScript(),
		xsReceive: prevReceiveScript(), xsDecline: prevDeclineScript(), xsTake: prevTakeScript(), xsUntake: prevUntakeScript()}
	t.Rows = rev3Rows(t)
	t.Prog = rev3Prog()
	return t
}

// Rev3Lit is Rev3 with k7b read literally ("then: the gate is true; PostgreSQL active" after the
// switch whether or not it ran): the reading of commit 62f20e236, in which take cut after k10c is
// never repaired by any operation. A regression set: the check must still find the wedge.
func Rev3Lit() *XTables {
	t := Rev3()
	t.Name = "revision 3 with k7b read literally"
	t.Scripts[xsTake] = takeScriptR(true)
	t.Rows = rev3Rows(t)
	return t
}
