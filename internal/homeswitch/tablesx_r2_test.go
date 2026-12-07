package homeswitch

// Revision 2 of the design (the text before commit bae61cab0), encoded in the
// extended model as the second regression set. It differs from revision 3
// exactly where the second review found its defects, and nowhere else:
//
//   - no writer of node A's first handoff file (the host module writes none);
//   - receive names neither the writable state, nor the private server, nor
//     the closure before it has made them: the handoff file names them at the
//     end; decline deletes a writable state only if the file names it;
//   - the gate also asks that "the move's marker names this host", and the
//     marker inside the state is a copy of node B's and is never rewritten;
//   - the site controller and the maintenance units have no condition at all;
//   - take has no stop of the controller and no count of virtual machines at
//     k6 (it stopped the controller before the commit only).
//
// Where the text of revision 2 was silent the reading is revision 3's.

func gate2x(w *XW, isA bool) bool {
	h := w.host(isA)
	me := cSiteB
	if isA {
		me = cSiteA
	}
	site, _, epoch, ok := xClaim(w, isA)
	base := h.Hx && h.Mnt && !h.RO && ok && h.Mk == me && site == me && (h.Left == 0 || h.Left < epoch)
	return base && a5Role(w, isA)
}

// Rev2X is revision 2 in the extended model.
func Rev2X() *XTables {
	t := Rev3Old()
	t.Name = "revision 2 (extended model)"
	t.Gate = gate2x
	t.FenceCtl = func(w *XW, isA bool) bool { _, ph, _, _ := xClaim(w, isA); return gate2x(w, isA) && ph == cpHome }
	t.SiteCtl = func(w *XW, isA bool) bool { return true }
	t.Maint = func(w *XW, isA bool) bool { return true }
	t.ModuleFile = false
	seal := t.Scripts[xsSeal]
	override(seal, "s0", func(s *XStep) {
		old := s.Must
		s.Must = func(w *XW, isA bool, r *XRun) bool { w2 := *w; w2.B.Mt = false; return old(&w2, isA, r) } // revision 2 asked nothing of a running balance
	})
	rcv := t.Scripts[xsReceive]
	override(rcv, "v0", func(s *XStep) {
		old := s.Eff
		s.Eff = func(w *XW, isA bool, r *XRun) {
			old(w, isA, r)
			a := &w.A
			a.Wnamed, a.PGnamed = false, false // nothing is named before it is made
			a.Clo = true                       // (revision 2 did not record a path; its closure is assumed known so as to leave this defect out)
		}
	})
	override(rcv, "v1b", func(s *XStep) { s.Eff = nil; s.Wr = false })
	override(rcv, "v3b", func(s *XStep) { s.Eff = nil; s.Wr = false })
	override(rcv, "v6", func(s *XStep) {
		old := s.Eff
		s.Eff = func(w *XW, isA bool, r *XRun) {
			old(w, isA, r)
			w.A.Rset, w.A.Wset, w.A.Wnamed, w.A.PGnamed = true, true, true, true // the end of receive writes what it made
		}
	})
	dec := t.Scripts[xsDecline]
	override(dec, "n2", func(s *XStep) {
		s.Must = nil
		s.Eff = func(w *XW, isA bool, r *XRun) {
			a := &w.A
			if a.Wex && a.Wset && a.Wsrc == a.Fid && !a.Mnt { // delete only if the handoff file names it
				a.Wex, a.Wsrc, a.Ctr, a.Site, a.Phase, a.Epoch, a.Mk = false, 0, 0, 0, 0, 0, 0
			}
		}
	})
	take := t.Scripts[xsTake]
	override(take, "k6", func(s *XStep) { s.Eff = nil; s.Post = nil })
	return t
}

// Rev2XF is revision 2 with a first handoff file given to node A (what the
// host module of revision 3 does), so that the check reaches the defects behind
// it. Revision 2 itself, with no file, is Rev2X.
func Rev2XF() *XTables {
	t := Rev2X()
	t.Name = "revision 2 with node A's first file given"
	t.ModuleFile = true
	return t
}
