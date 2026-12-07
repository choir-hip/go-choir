package switchprog

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/homeswitch"
)

// Reading is one complete read of both hosts, before it is mapped into the
// pure model's Facts.
type Reading struct {
	A, B      HostReading
	AUnreach  bool
	Markers   Markers
	Final     FinalReading
	Computers ComputersReading
	Record    FreezeRecord
}

type interner struct {
	m map[string]uint8
}

// id interns a known, non-empty identifier. The empty string is "not known"
// and is an error: it must never compare equal to another unknown.
func (in *interner) id(what, s string) (uint8, error) {
	if s == "" {
		return 0, fmt.Errorf("%s is empty: an identifier that is not known is an error", what)
	}
	if in.m == nil {
		in.m = map[string]uint8{}
	}
	if v, ok := in.m[s]; ok {
		return v, nil
	}
	if len(in.m) >= 250 {
		return 0, errors.New("too many distinct identifiers in one reading")
	}
	v := uint8(len(in.m) + 1)
	in.m[s] = v
	return v, nil
}

func epoch8(n int, what string) (uint8, error) {
	if n < 0 || n > 250 {
		return 0, fmt.Errorf("%s epoch %d is outside 0..250", what, n)
	}
	return uint8(n), nil
}

func (c Config) site(name string) (homeswitch.Site, error) {
	switch name {
	case "":
		return homeswitch.SiteNone, nil
	case c.SiteAName:
		return homeswitch.SiteA, nil
	case c.SiteBName:
		return homeswitch.SiteB, nil
	}
	return 0, fmt.Errorf("site %q is neither %q nor %q", name, c.SiteAName, c.SiteBName)
}

func (c Config) claim(r ClaimReading) (homeswitch.Claim, error) {
	switch r.State {
	case ClaimUnknown:
		return homeswitch.Claim{}, errors.New("a claim file's state is unknown: it could not be read")
	case ClaimAbsent:
		return homeswitch.Claim{Kind: homeswitch.ClaimAbsent}, nil
	case ClaimUnparseable:
		return homeswitch.Claim{Kind: homeswitch.ClaimUnparseable}, nil
	}
	s, err := c.site(r.Site)
	if err != nil {
		// a claim that names a site we do not know is not one this procedure made
		return homeswitch.Claim{Kind: homeswitch.ClaimUnparseable}, nil
	}
	var p homeswitch.Phase
	switch r.Phase {
	case "home":
		p = homeswitch.PhaseHome
	case "quiesced":
		p = homeswitch.PhaseQuiesced
	case "promoting":
		p = homeswitch.PhasePromoting
	default:
		return homeswitch.Claim{Kind: homeswitch.ClaimUnparseable}, nil
	}
	e, err := epoch8(r.Epoch, "claim")
	if err != nil {
		return homeswitch.Claim{Kind: homeswitch.ClaimUnparseable}, nil
	}
	return homeswitch.Claim{Kind: homeswitch.ClaimOK, Site: s, Epoch: e, Phase: p}, nil
}

// sysOf maps a toplevel to the model's Old or New, for the host. A toplevel
// that is neither of the two recorded for that host is a change made outside
// the procedure (I4: any difference refuses), and is an error here.
func sysOf(id homeswitch.HostID, rec FreezeRecord, top string) (homeswitch.Sys, error) {
	old, nw := rec.GB0, rec.SB
	if id == homeswitch.HostA {
		old, nw = rec.GA0, rec.SA
	}
	switch top {
	case old:
		return homeswitch.OldRole, nil
	case nw:
		return homeswitch.NewRole, nil
	}
	return 0, &SystemChangedError{Host: id, Toplevel: top, Old: old, New: nw}
}

// SystemChangedError is a host running or booting a system the freeze record
// does not list. The program refuses on it, always.
type SystemChangedError struct {
	Host     homeswitch.HostID
	Toplevel string
	Old, New string
}

func (e *SystemChangedError) Error() string {
	return fmt.Sprintf("node %s runs or boots %q, which is neither its recorded old system %q nor its new system %q", e.Host, e.Toplevel, e.Old, e.New)
}

func (r FreezeRecord) validate() error {
	switch {
	case r.ID <= 0 || r.Epoch <= 0:
		return errors.New("the freeze record has no id or epoch")
	case r.AID == "" || r.BID == "" || r.AID == r.BID:
		return errors.New("the freeze record does not name two different hosts")
	case r.GA0 == "" || r.SA == "" || r.GB0 == "" || r.SB == "" || r.GA0 == r.SA || r.GB0 == r.SB:
		return errors.New("the freeze record's toplevels are empty or an old system equals its new one")
	case r.MainHead == "" || r.SCommit == "":
		return errors.New("the freeze record has no main head or switch commit")
	}
	return nil
}

func (c Config) clockOK(host string, t, now time.Time) error {
	if t.IsZero() {
		return fmt.Errorf("node %s did not report its clock", host)
	}
	d := t.Sub(now)
	if d < 0 {
		d = -d
	}
	if d > c.MaxSkew {
		return fmt.Errorf("node %s's clock differs from this machine's by %s, more than the %s allowed", host, d.Round(time.Second), c.MaxSkew)
	}
	return nil
}

func (c Config) host(id homeswitch.HostID, r HostReading, rec FreezeRecord, now time.Time, in *interner) (homeswitch.Host, error) {
	var h homeswitch.Host
	want := rec.AID
	if id == homeswitch.HostB {
		want = rec.BID
	}
	if r.Identity != want {
		return h, fmt.Errorf("node %s identifies as %q, but the freeze names %q: this is not the recorded host pair", id, r.Identity, want)
	}
	if err := c.clockOK(id.String(), r.Now, now); err != nil {
		return h, err
	}
	var b struct{ present, ro, mnt, pg, vm, oth, stale, ptr, whole bool }
	var err error
	get := func(dst *bool, t Tri, what string) {
		if err != nil {
			return
		}
		*dst, err = t.get(fmt.Sprintf("node %s %s", id, what))
	}
	get(&b.present, r.CopyPresent, "copy present")
	get(&b.ro, r.ReadOnly, "read-only")
	get(&b.mnt, r.Mounted, "mounted")
	get(&b.pg, r.PG, "postgres")
	get(&b.vm, r.Vmctl, "vmctl")
	get(&b.oth, r.Others, "other home units")
	var held bool
	get(&held, r.StateHeld, "state held open")
	if id == homeswitch.HostA {
		get(&b.stale, r.OthersStale, "other units stale")
		get(&b.ptr, r.PtrSynced, "pointers synced")
	}
	if err != nil {
		return h, err
	}
	if !r.Left.Known {
		return h, fmt.Errorf("node %s's left marker could not be read", id)
	}
	left, err := epoch8(r.Left.N, "left marker")
	if err != nil {
		return h, err
	}
	boot, err := sysOf(id, rec, r.BootToplevel)
	if err != nil {
		return h, err
	}
	cur, err := sysOf(id, rec, r.CurToplevel)
	if err != nil {
		return h, err
	}
	var bid uint8
	if id == homeswitch.HostB {
		if bid, err = in.id("node B's boot id", r.BootID); err != nil {
			return h, err
		}
	}
	h = homeswitch.Host{
		ReadOnly: b.ro, Mounted: b.mnt, Left: left, Boot: boot, Cur: cur, BootID: bid,
		PG: b.pg, Vmctl: b.vm, Others: b.oth, OthersStale: b.stale, PtrSynced: b.ptr,
	}
	if !b.present {
		return h, nil
	}
	cl, err := c.claim(r.Claim)
	if err != nil {
		return h, fmt.Errorf("node %s: %w", id, err)
	}
	if _, err := r.SitesKnown.get(fmt.Sprintf("node %s sites-home", id)); err != nil || r.SitesKnown != Yes {
		return h, fmt.Errorf("node %s: who holds home could not be read with the database stopped", id)
	}
	sites, err := c.site(r.SitesHome)
	if err != nil {
		return h, err
	}
	rev, err := in.id(fmt.Sprintf("node %s's content revision", id), r.ContentRev)
	if err != nil {
		return h, err
	}
	data, err := in.id(fmt.Sprintf("node %s's content id", id), r.ContentID)
	if err != nil {
		return h, err
	}
	corrupt := false
	if id == homeswitch.HostA {
		whole, err := r.CopyWhole.get("node A's copy whole")
		if err != nil {
			return h, err
		}
		corrupt = !whole
	}
	h.Copy = homeswitch.Copy{Present: true, Claim: cl, Data: data, Rev: rev, Sites: sites, Corrupt: corrupt}
	return h, nil
}

// ToFacts maps a Reading into the pure model's Facts. Every unreadable or
// unknown value is an error; none is mapped to "absent", "no" or "none".
func (c Config) ToFacts(rd Reading, now time.Time) (homeswitch.Facts, error) {
	var f homeswitch.Facts
	var in interner
	rec := rd.Record
	if err := rec.validate(); err != nil {
		return f, err
	}
	e, err := epoch8(rec.Epoch, "freeze record")
	if err != nil {
		return f, err
	}
	id, err := epoch8(rec.ID, "freeze record id")
	if err != nil {
		return f, err
	}
	var sy [4]homeswitch.Sys
	for i, s := range []struct {
		h   homeswitch.HostID
		top string
	}{{homeswitch.HostA, rec.ABoot}, {homeswitch.HostA, rec.ACur}, {homeswitch.HostB, rec.BBoot}, {homeswitch.HostB, rec.BCur}} {
		if sy[i], err = sysOf(s.h, rec, s.top); err != nil {
			return f, fmt.Errorf("freeze record: %w", err)
		}
	}
	f.Rec = homeswitch.Record{ID: id, E: e, ABoot: sy[0], ACur: sy[1], BBoot: sy[2], BCur: sy[3]}

	if f.B, err = c.host(homeswitch.HostB, rd.B, rec, now, &in); err != nil {
		return f, fmt.Errorf("node B: %w", err)
	}
	f.AUnreach = rd.AUnreach
	if !rd.AUnreach {
		if f.A, err = c.host(homeswitch.HostA, rd.A, rec, now, &in); err != nil {
			return f, fmt.Errorf("node A: %w", err)
		}
		if rd.Computers.Total <= 0 || rd.Computers.Running < 0 || rd.Computers.Running > rd.Computers.Total {
			return f, fmt.Errorf("the computers' count is not a reading (running %d of %d)", rd.Computers.Running, rd.Computers.Total)
		}
		f.Computers = rd.Computers.Running > 0
	}
	// Markers belong to one attempt: this record id and epoch. A marker of
	// another record is stale (freeze archives them), one of a later record is a
	// file this program did not write; either refuses.
	here := rec.ident()
	mk := rd.Markers
	if mk.StageID != here || (mk.Stage != StagePre && mk.Stage != StagePromoteStarted) {
		return f, fmt.Errorf("node B's stage file is %q at %+v, not this attempt's %+v: run freeze again (a missing stage is not \"not past the point of no return\")", mk.Stage, mk.StageID, here)
	}
	f.Mark = mk.Stage == StagePromoteStarted
	for _, m := range []struct {
		what string
		id   Ident
	}{{"abort intent", mk.AbortID}, {"heads", mk.HeadsID}} {
		if !m.id.zero() && m.id != here {
			return f, fmt.Errorf("the %s on node B is of attempt %+v, not this attempt's %+v: it is stale or foreign and is archived by freeze, never reused", m.what, m.id, here)
		}
	}
	f.AbortIntent = mk.AbortID == here
	if mk.HeadsID == here {
		hb, err := in.id("the heads' boot id", mk.HeadsBootID)
		if err != nil {
			return f, err
		}
		f.Heads = homeswitch.Heads{Present: true, BootID: hb}
	}
	fin := rd.Final
	var onB, onA, pinB, pinA, corrupt, clean bool
	onB, err = fin.OnB.get("the final's presence on node B")
	if err != nil {
		return f, err
	}
	if !rd.AUnreach {
		if onA, err = fin.OnA.get("the final's presence on node A"); err != nil {
			return f, err
		}
	}
	if onB || onA {
		if pinB, err = fin.PinB.get("the final's pin on node B"); err != nil {
			return f, err
		}
		if !rd.AUnreach {
			if pinA, err = fin.PinA.get("the final's pin on node A"); err != nil {
				return f, err
			}
		}
		if corrupt, err = fin.Corrupt.get("the final's whole-check"); err != nil {
			return f, err
		}
		if clean, err = fin.Clean.get("the final's clean-shutdown fact"); err != nil {
			return f, err
		}
	}
	fm := homeswitch.Final{OnB: onB, OnA: onA, PinB: pinB, PinA: pinA, Corrupt: corrupt, Clean: clean}
	if onB || onA {
		if fm.Claim, err = c.claim(fin.Claim); err != nil {
			return f, fmt.Errorf("the final: %w", err)
		}
		if fm.Sites, err = c.site(fin.SitesHome); err != nil {
			return f, err
		}
		if fm.Rev, err = in.id("the final's source revision", fin.SourceRev); err != nil {
			return f, err
		}
		if fm.Data, err = in.id("the final's content id", fin.ContentID); err != nil {
			return f, err
		}
		if fm.BootID, err = in.id("the final's boot id", fin.BootID); err != nil {
			return f, err
		}
		if fin.ID == "" {
			return f, errors.New("the final's id is empty: an identifier that is not known is an error")
		}
	}
	f.Final = fm
	return f, nil
}

// FormatReading is what a refusal prints: the facts as read, one per line.
func FormatReading(rd Reading) string {
	var b strings.Builder
	cl := func(c ClaimReading) string {
		switch c.State {
		case ClaimAbsent:
			return "absent"
		case ClaimUnparseable:
			return "unparseable"
		case ClaimParsed:
			return fmt.Sprintf("{%s e%d %s}", c.Site, c.Epoch, c.Phase)
		}
		return "unknown"
	}
	tri := func(t Tri) string { return [...]string{"?", "no", "yes"}[t] }
	host := func(n string, r HostReading) {
		fmt.Fprintf(&b, "  node %s: copy=%s claim=%s readonly=%s mounted=%s held=%s left-marker=e%d boot=%s current=%s pg=%s vmctl=%s others=%s sites-home=%q\n",
			n, tri(r.CopyPresent), cl(r.Claim), tri(r.ReadOnly), tri(r.Mounted), tri(r.StateHeld), r.Left.N, r.BootToplevel, r.CurToplevel, tri(r.PG), tri(r.Vmctl), tri(r.Others), r.SitesHome)
	}
	host("B", rd.B)
	if rd.AUnreach {
		b.WriteString("  node A: UNREACHABLE (nothing about it was read)\n")
	} else {
		host("A", rd.A)
		fmt.Fprintf(&b, "  computers running on node A: %d of %d\n", rd.Computers.Running, rd.Computers.Total)
	}
	fmt.Fprintf(&b, "  node B markers: stage=%s at %+v abort=%+v heads=%+v\n", rd.Markers.Stage, rd.Markers.StageID, rd.Markers.AbortID, rd.Markers.HeadsID)
	fmt.Fprintf(&b, "  final: id=%q onB=%s onA=%s pinB=%s pinA=%s corrupt=%s clean=%s claim=%s\n", rd.Final.ID, tri(rd.Final.OnB), tri(rd.Final.OnA), tri(rd.Final.PinB), tri(rd.Final.PinA), tri(rd.Final.Corrupt), tri(rd.Final.Clean), cl(rd.Final.Claim))
	fmt.Fprintf(&b, "  freeze record: id=%d epoch=%d rev=%d\n", rd.Record.ID, rd.Record.Epoch, rd.Record.Rev)
	return b.String()
}
