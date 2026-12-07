package switchprog

// The fakes are the pure model's world (homeswitch.Apply and Boot) wearing the
// interfaces of deps.go: every effect is the model's own transition, every
// reading is the model's facts rendered as the strings a host would give. The
// program is tested against them for what the program does (the order of its
// journal and its effects, what it refuses, what it never does), not for the
// model, which has its own check. Every fake can fail, be killed, or report a
// reading as unknown, and checks the arguments it is given (the wrong host, an
// empty or stale id, a name it was not told about).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/homeswitch"
)

type killed struct{}

type world struct {
	t  *testing.T
	mu sync.Mutex

	F       homeswitch.Facts
	rec     FreezeRecord
	recOn   map[homeswitch.HostID]*FreezeRecord
	files   map[homeswitch.HostID]bool
	wfOff   bool
	head    string
	mainHas map[string]bool
	now     time.Time
	skew    map[homeswitch.HostID]time.Duration

	// node B's markers, with the identity each was written under
	stagePresent     bool
	stageID, abortID Ident
	headsID          Ident
	archived         int
	topSA, topSB     string
	credA, credB     string
	followLeft       bool // the follow user survives activation
	follow, deploy   bool
	deployLeft       bool
	stateHeld        bool
	seededID         string
	scratchHook      func()
	runningOverride  *int
	partialDelete    bool

	busy           []string
	busyErr        error
	busyIncomplete bool
	probeFail      map[CheckID]bool
	probeUnknown   map[CheckID]bool
	probeErr       error
	dnsOK          bool
	dnsStale       map[string]bool // "name type" -> still at the old address
	edgeErr        error
	buildErr       error
	verifyErr      error
	scratchErr     error

	acts      int
	reads     int
	calls     []string
	failAt    int
	budget    int // acts allowed before every act fails; -1 is no bound
	failErr   error
	killAt    int
	killAfter bool
	double    bool
	noEffect  map[string]bool
	hook      func(label string)

	readErr  map[string]error  // "A.Read", "B.Read", "B.ReadMarkers", "Ship.ReadFinal", "Freeze.ReadRecord.A", "Ctl.Running"
	override map[string]string // "A.cur", "A.boot", "B.cur", "B.boot"
	unknown  map[string]bool   // "A.Mounted", "B.PG", "B.ContentID", "A.ContentRev", "Final.ID", ...
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, F: homeswitch.Start(), now: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
		head: "head1", mainHas: map[string]bool{}, files: map[homeswitch.HostID]bool{homeswitch.HostA: true, homeswitch.HostB: true},
		skew: map[homeswitch.HostID]time.Duration{}, stagePresent: true, stageID: Ident{1, 1}, topSA: "sa", topSB: "sb",
		budget: -1, wfOff: true, credA: "old", credB: "new", follow: true, deploy: true,
		probeFail: map[CheckID]bool{}, probeUnknown: map[CheckID]bool{}, noEffect: map[string]bool{}, readErr: map[string]error{},
		override: map[string]string{}, unknown: map[string]bool{}, dnsStale: map[string]bool{}}
	w.rec = FreezeRecord{ID: 1, Epoch: 1, AID: "idA", BID: "idB", GA0: "ga0", SA: "sa", GB0: "gb0", SB: "sb",
		ABoot: "ga0", ACur: "ga0", BBoot: "gb0", BCur: "gb0", MainHead: "head1", SCommit: "scommit", At: w.now}
	w.recOn = map[homeswitch.HostID]*FreezeRecord{}
	r := w.rec
	w.recOn[homeswitch.HostA], w.recOn[homeswitch.HostB] = &r, &r
	return w
}

func (w *world) deps(j Journal) Deps {
	return Deps{Journal: j, Locker: &fakeLocker{held: map[string]bool{}}, Clock: fakeClock{w},
		A: fakeA{w}, B: fakeB{w}, Ship: fakeShip{w}, Ctl: fakeCtl{w}, Fence: fakeFence{w}, Freeze: fakeFreeze{w},
		Probe: fakeProbe{w}, Busy: fakeBusy{w}, Scratch: fakeScratch{w}, Edge: fakeEdge{w}, Resolver: fakeResolver{w}, Build: fakeBuild{w}}
}

type fakeClock struct{ w *world }

func (c fakeClock) Now() time.Time { return c.w.now }

type fakeLocker struct {
	mu   sync.Mutex
	held map[string]bool
}

func (l *fakeLocker) Acquire(_ context.Context, name string) (func() error, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held[name] {
		return nil, ErrLocked
	}
	l.held[name] = true
	return func() error { l.mu.Lock(); delete(l.held, name); l.mu.Unlock(); return nil }, nil
}

// act is every effect of every fake.
func (w *world) act(label string, aBound bool, fn func() error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if aBound && w.F.AUnreach {
		return ErrUnreachable
	}
	if w.budget == 0 {
		return errors.New("stopped: act budget used")
	}
	if w.budget > 0 {
		w.budget--
	}
	w.acts++
	n := w.acts
	w.calls = append(w.calls, label)
	if w.hook != nil {
		w.hook(label)
	}
	if w.killAt == n && !w.killAfter {
		panic(killed{})
	}
	if w.failAt == n {
		if w.failErr != nil {
			return w.failErr
		}
		return errors.New("injected failure")
	}
	if !w.noEffect[label] {
		if err := fn(); err != nil {
			return err
		}
		if w.double {
			if err := fn(); err != nil {
				return err
			}
		}
	}
	if w.killAt == n && w.killAfter {
		panic(killed{})
	}
	return nil
}

func (w *world) read(name string) error {
	w.reads++
	return w.readErr[name]
}

func (w *world) model(a homeswitch.Action, check func() error) error {
	aBound := a.Host == homeswitch.HostA
	switch a.Kind {
	case homeswitch.KStopComputers, homeswitch.KStartComputers, homeswitch.KShipFinal, homeswitch.KSnapshotA, homeswitch.KDeleteStateA, homeswitch.KAdoptHome, homeswitch.KSyncPtrs:
		aBound = true
	}
	return w.act(a.String(), aBound, func() error {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		w.F = homeswitch.Apply(w.F, a)
		if a.Kind == homeswitch.KActivate && a.Host == homeswitch.HostA && !w.followLeft {
			w.follow = w.F.A.Cur == homeswitch.OldRole
		}
		if a.Kind == homeswitch.KActivate && a.Host == homeswitch.HostB && !w.deployLeft {
			w.deploy = w.F.B.Cur == homeswitch.OldRole
		}
		return nil
	})
}

// Reboot is a power cut or reboot of a host between two acts.
func (w *world) Reboot(id homeswitch.HostID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.F = homeswitch.Boot(w.F, id)
}

func hid(id homeswitch.HostID) string { return id.String() }

func (w *world) top(id homeswitch.HostID, s homeswitch.Sys) string {
	if id == homeswitch.HostA {
		return [...]string{"ga0", w.topSA}[s]
	}
	return [...]string{"gb0", w.topSB}[s]
}

func siteStr(s homeswitch.Site) string {
	switch s {
	case homeswitch.SiteA:
		return "node-a"
	case homeswitch.SiteB:
		return "node-b"
	}
	return ""
}

func claimRead(c homeswitch.Claim) ClaimReading {
	switch c.Kind {
	case homeswitch.ClaimAbsent:
		return ClaimReading{State: ClaimAbsent}
	case homeswitch.ClaimUnparseable:
		return ClaimReading{State: ClaimUnparseable}
	}
	ph := map[homeswitch.Phase]string{homeswitch.PhaseHome: "home", homeswitch.PhaseQuiesced: "quiesced", homeswitch.PhasePromoting: "promoting"}[c.Phase]
	return ClaimReading{State: ClaimParsed, Site: siteStr(c.Site), Epoch: int(c.Epoch), Phase: ph}
}

func (w *world) hostReading(id homeswitch.HostID) HostReading {
	h := w.F.A
	ident := "idA"
	if id == homeswitch.HostB {
		h, ident = w.F.B, "idB"
	}
	r := HostReading{Identity: ident, Now: w.now.Add(w.skew[id]), CopyPresent: T(h.Copy.Present), ReadOnly: T(h.ReadOnly), Mounted: T(h.Mounted),
		StateHeld: T(w.stateHeld || (h.Mounted && (h.PG || h.Vmctl || h.Others))), Left: At(int(h.Left)),
		BootToplevel: w.top(id, h.Boot), CurToplevel: w.top(id, h.Cur), PG: T(h.PG), Vmctl: T(h.Vmctl), Others: T(h.Others),
		OthersStale: T(h.OthersStale), PtrSynced: T(h.PtrSynced), BootID: fmt.Sprintf("boot%d", h.BootID)}
	if h.Copy.Present {
		r.Claim, r.CopyWhole, r.SitesKnown, r.SitesHome = claimRead(h.Copy.Claim), T(!h.Copy.Corrupt), Yes, siteStr(h.Copy.Sites)
		r.ContentRev, r.ContentID = fmt.Sprintf("r%d", h.Copy.Rev), fmt.Sprintf("d%d", h.Copy.Data)
	}
	if o, ok := w.override[hid(id)+".cur"]; ok {
		r.CurToplevel = o
	}
	if o, ok := w.override[hid(id)+".boot"]; ok {
		r.BootToplevel = o
	}
	if o, ok := w.override[hid(id)+".identity"]; ok {
		r.Identity = o
	}
	// readings that could not be made
	u := func(k string) bool { return w.unknown[hid(id)+"."+k] }
	for k, p := range map[string]*Tri{"CopyPresent": &r.CopyPresent, "ReadOnly": &r.ReadOnly, "Mounted": &r.Mounted, "StateHeld": &r.StateHeld,
		"PG": &r.PG, "Vmctl": &r.Vmctl, "Others": &r.Others, "OthersStale": &r.OthersStale, "PtrSynced": &r.PtrSynced, "CopyWhole": &r.CopyWhole, "SitesKnown": &r.SitesKnown} {
		if u(k) {
			*p = Unknown
		}
	}
	if u("Left") {
		r.Left = EpochReading{}
	}
	if u("BootID") {
		r.BootID = ""
	}
	if u("ContentID") {
		r.ContentID = ""
	}
	if u("ContentRev") {
		r.ContentRev = ""
	}
	if u("Claim") {
		r.Claim = ClaimReading{}
	}
	if u("Now") {
		r.Now = time.Time{}
	}
	if u("Identity") {
		r.Identity = ""
	}
	return r
}

// ---- hosts

type fakeHost struct {
	w  *world
	id homeswitch.HostID
}

func (h fakeHost) Read(context.Context) (HostReading, error) {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	if err := h.w.read(hid(h.id) + ".Read"); err != nil {
		return HostReading{}, err
	}
	if h.id == homeswitch.HostA && h.w.F.AUnreach {
		return HostReading{}, ErrUnreachable
	}
	return h.w.hostReading(h.id), nil
}

func (h fakeHost) WriteClaim(_ context.Context, c ClaimWrite) error {
	ph := map[string]homeswitch.Phase{"home": homeswitch.PhaseHome, "quiesced": homeswitch.PhaseQuiesced, "promoting": homeswitch.PhasePromoting}[c.Phase]
	site := homeswitch.SiteB
	switch c.Site {
	case "node-a":
		site = homeswitch.SiteA
	case "node-b":
	default:
		return fmt.Errorf("unknown site %q", c.Site)
	}
	if ph == 0 || c.Epoch <= 0 {
		return fmt.Errorf("bad claim %+v", c)
	}
	return h.w.model(homeswitch.WriteClaim(h.id, homeswitch.Claim{Kind: homeswitch.ClaimOK, Site: site, Epoch: uint8(c.Epoch), Phase: ph}), nil)
}
func (h fakeHost) WriteLeftMarker(_ context.Context, e int) error {
	if e <= 0 {
		return fmt.Errorf("left marker epoch %d", e)
	}
	return h.w.model(homeswitch.WriteLeft(h.id, uint8(e)), nil)
}
func (h fakeHost) SetReadOnly(_ context.Context, ro bool) error {
	return h.w.model(homeswitch.SetRO(h.id, ro), nil)
}
func (h fakeHost) Mount(context.Context) error   { return h.w.model(homeswitch.Mount(h.id), nil) }
func (h fakeHost) Unmount(context.Context) error { return h.w.model(homeswitch.Unmount(h.id), nil) }
func (h fakeHost) StopUnit(_ context.Context, u homeswitch.Unit) error {
	return h.w.model(homeswitch.StopUnit(h.id, u), nil)
}
func (h fakeHost) StartUnit(_ context.Context, u homeswitch.Unit) error {
	return h.w.model(homeswitch.StartUnit(h.id, u), nil)
}
func (h fakeHost) SetBootProfile(_ context.Context, top string) error {
	s := homeswitch.OldRole
	if top == h.w.top(h.id, homeswitch.NewRole) {
		s = homeswitch.NewRole
	} else if top != h.w.top(h.id, homeswitch.OldRole) {
		return fmt.Errorf("node %s: unknown toplevel %q", h.id, top)
	}
	return h.w.model(homeswitch.Profile(h.id, s), nil)
}
func (h fakeHost) Activate(_ context.Context, top string) error {
	hh := h.w.F.A
	if h.id == homeswitch.HostB {
		hh = h.w.F.B
	}
	if want := h.w.top(h.id, hh.Boot); top != want {
		return fmt.Errorf("node %s: asked to activate %q, but its boot profile is %q", h.id, top, want)
	}
	return h.w.model(homeswitch.Activate(h.id), nil)
}
func (h fakeHost) UserAbsent(_ context.Context, name string) (bool, error) {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	h.w.reads++
	if h.id == homeswitch.HostA {
		if name != "choir-follow" {
			return false, fmt.Errorf("node A has no user %q to check", name)
		}
		return !h.w.follow, nil
	}
	if name != "choir-deploy" {
		return false, fmt.Errorf("node B has no user %q to check", name)
	}
	return !h.w.deploy, nil
}

type fakeB struct{ w *world }

func (b fakeB) host() fakeHost                                       { return fakeHost{b.w, homeswitch.HostB} }
func (b fakeB) Read(c context.Context) (HostReading, error)          { return b.host().Read(c) }
func (b fakeB) WriteClaim(c context.Context, x ClaimWrite) error     { return b.host().WriteClaim(c, x) }
func (b fakeB) WriteLeftMarker(c context.Context, e int) error       { return b.host().WriteLeftMarker(c, e) }
func (b fakeB) SetReadOnly(c context.Context, ro bool) error         { return b.host().SetReadOnly(c, ro) }
func (b fakeB) Mount(c context.Context) error                        { return b.host().Mount(c) }
func (b fakeB) Unmount(c context.Context) error                      { return b.host().Unmount(c) }
func (b fakeB) StopUnit(c context.Context, u homeswitch.Unit) error  { return b.host().StopUnit(c, u) }
func (b fakeB) StartUnit(c context.Context, u homeswitch.Unit) error { return b.host().StartUnit(c, u) }
func (b fakeB) SetBootProfile(c context.Context, t string) error {
	return b.host().SetBootProfile(c, t)
}
func (b fakeB) Activate(c context.Context, t string) error { return b.host().Activate(c, t) }
func (b fakeB) UserAbsent(c context.Context, n string) (bool, error) {
	return b.host().UserAbsent(c, n)
}
func (b fakeB) ReadMarkers(context.Context) (Markers, error) {
	b.w.mu.Lock()
	defer b.w.mu.Unlock()
	if err := b.w.read("B.ReadMarkers"); err != nil {
		return Markers{}, err
	}
	var m Markers
	if b.w.stagePresent {
		m.StageID, m.Stage = b.w.stageID, StagePre
		if b.w.F.Mark {
			m.Stage = StagePromoteStarted
		}
	}
	if b.w.F.AbortIntent {
		m.AbortID = b.w.abortID
	}
	if b.w.F.Heads.Present {
		m.HeadsID, m.HeadsBootID = b.w.headsID, fmt.Sprintf("boot%d", b.w.F.Heads.BootID)
	}
	m.FreezeFileOn = T(b.w.files[homeswitch.HostB])
	return m, nil
}

// currentIdent is the identity the freeze record on node B carries: the fake
// refuses a marker write that names another.
func (w *world) currentIdent() Ident {
	r := w.recOn[homeswitch.HostB]
	if r == nil {
		return Ident{}
	}
	return r.ident()
}

func (b fakeB) checkIdent(id Ident) error {
	if id.zero() || id != b.w.currentIdent() {
		return fmt.Errorf("marker written under %+v, but the freeze record is %+v", id, b.w.currentIdent())
	}
	return nil
}

func (b fakeB) WriteStage(_ context.Context, id Ident, stage string) error {
	return b.w.act("write-stage(pre)", false, func() error {
		if err := b.checkIdent(id); err != nil || stage != StagePre {
			return fmt.Errorf("stage %q at %+v: %v", stage, id, err)
		}
		b.w.stagePresent, b.w.stageID = true, id
		b.w.F.Mark = false
		return nil
	})
}
func (b fakeB) WriteHeads(_ context.Context, id Ident) error {
	return b.w.model(homeswitch.WriteHeads(), func() error { b.w.headsID = id; return b.checkIdent(id) })
}
func (b fakeB) WriteMark(_ context.Context, id Ident) error {
	return b.w.model(homeswitch.WriteMark(), func() error {
		if !b.w.stagePresent || b.w.stageID != id {
			return errors.New("the promote mark needs this attempt's stage file")
		}
		return b.checkIdent(id)
	})
}
func (b fakeB) WriteAbortIntent(_ context.Context, id Ident) error {
	return b.w.model(homeswitch.WriteAbort(), func() error { b.w.abortID = id; return b.checkIdent(id) })
}
func (b fakeB) ClearAbortIntent(_ context.Context, id Ident) error {
	return b.w.model(homeswitch.ClearAbort(), func() error { return b.checkIdent(id) })
}
func (b fakeB) ArchiveMarkers(_ context.Context, keep Ident) error {
	return b.w.act("archive-markers", false, func() error {
		for _, m := range []Ident{b.w.stageID, b.w.abortID, b.w.headsID} {
			if !m.zero() && m.RecordID >= keep.RecordID {
				return fmt.Errorf("a marker of record %d is at or above %d: not archived", m.RecordID, keep.RecordID)
			}
		}
		b.w.F.Mark, b.w.F.AbortIntent, b.w.F.Heads = false, false, homeswitch.Heads{}
		b.w.stagePresent, b.w.stageID, b.w.abortID, b.w.headsID = false, Ident{}, Ident{}, Ident{}
		b.w.archived++
		return nil
	})
}
func (b fakeB) CredentialDigest(context.Context) (string, error) {
	b.w.mu.Lock()
	defer b.w.mu.Unlock()
	return b.w.credB, nil
}

type fakeA struct{ w *world }

func (a fakeA) host() fakeHost                                       { return fakeHost{a.w, homeswitch.HostA} }
func (a fakeA) Read(c context.Context) (HostReading, error)          { return a.host().Read(c) }
func (a fakeA) WriteClaim(c context.Context, x ClaimWrite) error     { return a.host().WriteClaim(c, x) }
func (a fakeA) WriteLeftMarker(c context.Context, e int) error       { return a.host().WriteLeftMarker(c, e) }
func (a fakeA) SetReadOnly(c context.Context, ro bool) error         { return a.host().SetReadOnly(c, ro) }
func (a fakeA) Mount(c context.Context) error                        { return a.host().Mount(c) }
func (a fakeA) Unmount(c context.Context) error                      { return a.host().Unmount(c) }
func (a fakeA) StopUnit(c context.Context, u homeswitch.Unit) error  { return a.host().StopUnit(c, u) }
func (a fakeA) StartUnit(c context.Context, u homeswitch.Unit) error { return a.host().StartUnit(c, u) }
func (a fakeA) SetBootProfile(c context.Context, t string) error {
	return a.host().SetBootProfile(c, t)
}
func (a fakeA) Activate(c context.Context, t string) error { return a.host().Activate(c, t) }
func (a fakeA) UserAbsent(c context.Context, n string) (bool, error) {
	return a.host().UserAbsent(c, n)
}
func (a fakeA) SnapshotState(_ context.Context, id string) error {
	return a.w.model(homeswitch.SnapshotA(), func() error {
		if id == "" || id != a.w.finalID() || !a.w.F.Final.OnA || !a.w.F.Final.PinA || a.w.F.A.Copy.Present && a.w.F.A.Copy.Corrupt {
			return fmt.Errorf("cannot snapshot %q: final pinned on A=%v, copy present=%v", id, a.w.F.Final.PinA, a.w.F.A.Copy.Present)
		}
		return nil
	})
}
func (a fakeA) DeleteState(_ context.Context, id string) error {
	return a.w.model(homeswitch.DeleteStateA(), func() error {
		if id == "" || id != a.w.finalID() || !a.w.F.A.Copy.Present || !a.w.F.Final.PinA || a.w.F.A.Copy.Corrupt || a.w.F.A.Mounted {
			return fmt.Errorf("refusing to delete: final %q, copy present %v, pinned on A %v, parent whole %v, mounted %v", id, a.w.F.A.Copy.Present, a.w.F.Final.PinA, !a.w.F.A.Copy.Corrupt, a.w.F.A.Mounted)
		}
		return nil
	})
}
func (a fakeA) AdoptHome(context.Context) error { return a.w.model(homeswitch.AdoptHome(), nil) }
func (a fakeA) SyncServicePointers(context.Context) error {
	return a.w.model(homeswitch.SyncPtrs(), nil)
}
func (a fakeA) CredentialDigest(context.Context) (string, error) {
	a.w.mu.Lock()
	defer a.w.mu.Unlock()
	if a.w.F.AUnreach {
		return "", ErrUnreachable
	}
	return a.w.credA, nil
}
func (a fakeA) CopyCredential(context.Context) error {
	return a.w.act("copy-credential", true, func() error { a.w.credA = a.w.credB; return nil })
}

func (w *world) finalID() string { return fmt.Sprintf("final-%v", w.F.Final.Gen) }

// ---- shipping, controller, fence, freeze, probes

type fakeShip struct{ w *world }

func (s fakeShip) ReadFinal(_ context.Context, aReachable bool) (FinalReading, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	if err := s.w.read("Ship.ReadFinal"); err != nil {
		return FinalReading{}, err
	}
	f := s.w.F.Final
	r := FinalReading{OnB: T(f.OnB), PinB: T(f.PinB), Corrupt: T(f.Corrupt), Clean: T(f.Clean)}
	if aReachable {
		r.OnA, r.PinA = T(f.OnA), T(f.PinA)
	}
	if f.OnB || f.OnA {
		r.ID, r.SourceRev, r.BootID = s.w.finalID(), fmt.Sprintf("r%d", f.Rev), fmt.Sprintf("boot%d", f.BootID)
		r.ContentID, r.Claim, r.SitesHome = fmt.Sprintf("d%d", f.Data), claimRead(f.Claim), siteStr(f.Sites)
	}
	if s.w.unknown["Final.ID"] {
		r.ID = ""
	}
	if s.w.unknown["Final.OnB"] {
		r.OnB = Unknown
	}
	return r, nil
}
func (s fakeShip) SnapshotFinal(context.Context) error { return s.w.model(homeswitch.SnapFinal(), nil) }
func (s fakeShip) PullFinal(context.Context) error     { return s.w.model(homeswitch.ShipFinal(), nil) }
func (s fakeShip) WarmUp(context.Context) error {
	return s.w.act("warm-up-pass", false, func() error { return nil })
}
func (s fakeShip) SeedSource(_ context.Context, id string) error {
	return s.w.act("seed-source(A)", true, func() error {
		if id == "" || id != s.w.finalID() {
			return fmt.Errorf("seed of %q, but the final is %q", id, s.w.finalID())
		}
		return nil
	})
}
func (s fakeShip) SeedReplica(_ context.Context, id string) error {
	return s.w.act("seed-replica(B)", false, func() error {
		if id == "" || id != s.w.finalID() {
			return fmt.Errorf("seed of %q, but the final is %q", id, s.w.finalID())
		}
		s.w.seededID = id
		return nil
	})
}
func (s fakeShip) SeedsDone(_ context.Context, id string) (bool, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	if id == "" {
		return false, errors.New("seeds asked for an empty final")
	}
	return s.w.seededID == id, nil
}

type fakeCtl struct{ w *world }

func (c fakeCtl) Running(context.Context) (ComputersReading, error) {
	c.w.mu.Lock()
	defer c.w.mu.Unlock()
	if err := c.w.read("Ctl.Running"); err != nil {
		return ComputersReading{}, err
	}
	if c.w.F.AUnreach {
		return ComputersReading{}, ErrUnreachable
	}
	n := 0
	if c.w.F.Computers {
		n = 6
	}
	if c.w.runningOverride != nil {
		n = *c.w.runningOverride
	}
	return ComputersReading{Running: n, Total: 6}, nil
}
func (c fakeCtl) StopAll(context.Context) error { return c.w.model(homeswitch.StopComputers(), nil) }
func (c fakeCtl) StartAll(_ context.Context, on homeswitch.HostID) error {
	return c.w.model(homeswitch.StartComputers(), func() error {
		want := homeswitch.HostB
		if c.w.F.A.Boot == homeswitch.NewRole {
			want = homeswitch.HostA
		}
		if on != want {
			return fmt.Errorf("StartAll on node %s, but home is on node %s", on, want)
		}
		return nil
	})
}
func (c fakeCtl) VerifyAll(context.Context) error { return c.w.verifyErr }

type fakeFence struct{ w *world }

func (f fakeFence) Admits(_ context.Context, id homeswitch.HostID, u homeswitch.Unit) (bool, error) {
	f.w.mu.Lock()
	defer f.w.mu.Unlock()
	if u != homeswitch.UnitPG && u != homeswitch.UnitVmctl {
		return false, fmt.Errorf("the fence guards postgres and vmctl, not %s", u)
	}
	ok := homeswitch.Admittable(f.w.F, id)
	h := f.w.F.B
	if id == homeswitch.HostA {
		h = f.w.F.A
	}
	if u == homeswitch.UnitVmctl {
		ok = ok && h.Copy.Claim.Phase == homeswitch.PhaseHome
	}
	return ok, nil
}

type fakeFreeze struct{ w *world }

func (f fakeFreeze) FilePresent(_ context.Context, id homeswitch.HostID) (bool, error) {
	return f.w.files[id], nil
}
func (f fakeFreeze) WriteFile(_ context.Context, id homeswitch.HostID) error {
	return f.w.act("freeze-file("+id.String()+")", id == homeswitch.HostA, func() error { f.w.files[id] = true; return nil })
}
func (f fakeFreeze) ReadRecord(_ context.Context, id homeswitch.HostID) (*FreezeRecord, error) {
	f.w.mu.Lock()
	defer f.w.mu.Unlock()
	if err := f.w.read("Freeze.ReadRecord." + id.String()); err != nil {
		return nil, err
	}
	if err := f.w.read("Freeze.ReadRecord"); err != nil {
		return nil, err
	}
	if id == homeswitch.HostA && f.w.F.AUnreach {
		return nil, ErrUnreachable
	}
	r := f.w.recOn[id]
	if r == nil {
		return nil, nil
	}
	c := *r
	return &c, nil
}
func (f fakeFreeze) WriteRecord(_ context.Context, id homeswitch.HostID, r FreezeRecord) error {
	return f.w.act("freeze-record("+id.String()+")", id == homeswitch.HostA, func() error {
		if err := r.validate(); err != nil {
			return err
		}
		c := r
		f.w.recOn[id] = &c
		return nil
	})
}
func (f fakeFreeze) MainHead(context.Context) (string, error) { return f.w.head, nil }
func (f fakeFreeze) MainContains(_ context.Context, c string) (bool, error) {
	if c == "" {
		return false, errors.New("MainContains of an empty commit")
	}
	return f.w.mainHas[c], nil
}
func (f fakeFreeze) WorkflowDisabled(context.Context) (bool, error) { return f.w.wfOff, nil }

type fakeProbe struct{ w *world }

func (p fakeProbe) Check(_ context.Context, id CheckID) (CheckResult, error) {
	p.w.reads++
	if p.w.probeErr != nil {
		return CheckResult{}, p.w.probeErr
	}
	return CheckResult{Known: !p.w.probeUnknown[id], OK: !p.w.probeFail[id], Detail: "fake"}, nil
}

type fakeBusy struct{ w *world }

func (b fakeBusy) Running(context.Context) (BusyListing, error) {
	b.w.reads++
	return BusyListing{Complete: !b.w.busyIncomplete, Running: b.w.busy}, b.w.busyErr
}

type fakeScratch struct{ w *world }

func (s fakeScratch) CanRun(context.Context) error { s.w.reads++; return s.w.scratchErr }
func (s fakeScratch) VerifyFinal(_ context.Context, id string) error {
	return s.w.act("scratch-verify-final", false, func() error {
		if id == "" || id != s.w.finalID() {
			return fmt.Errorf("verify of %q, but the final is %q", id, s.w.finalID())
		}
		return nil
	})
}
func (s fakeScratch) AdoptHomeOnScratch(_ context.Context, id string) error {
	if s.w.scratchErr != nil {
		return s.w.scratchErr
	}
	err := s.w.act("scratch-adopt-home", false, func() error {
		if id == "" || id != s.w.finalID() {
			return fmt.Errorf("adopt-home of %q, but the final is %q", id, s.w.finalID())
		}
		return nil
	})
	if err == nil && s.w.scratchHook != nil {
		s.w.scratchHook()
	}
	return err
}

type fakeEdge struct{ w *world }

func (e fakeEdge) ResolveCheck(_ context.Context, name string) error {
	e.w.reads++
	if name != "one.example" && name != "two.example" {
		return fmt.Errorf("edge check of unknown name %q", name)
	}
	return e.w.edgeErr
}

type fakeResolver struct{ w *world }

func (r fakeResolver) Lookup(_ context.Context, name, rt string) (DNSAnswer, error) {
	if name != "one.example" && name != "two.example" {
		return DNSAnswer{}, fmt.Errorf("lookup of unknown name %q", name)
	}
	if rt != "A" && rt != "AAAA" {
		return DNSAnswer{}, fmt.Errorf("lookup of record type %q", rt)
	}
	ok := r.w.dnsOK && !r.w.dnsStale[name+" "+rt]
	return DNSAnswer{Known: true, Exists: true, AllAtNodeA: ok}, nil
}

type fakeBuild struct{ w *world }

func (b fakeBuild) NoopCheck(_ context.Context, on homeswitch.HostID) error {
	if on != homeswitch.HostA && on != homeswitch.HostB {
		return errors.New("noop check of an unknown host")
	}
	return b.w.buildErr
}

// ---- harness

func testConfig() Config {
	c := DefaultConfig()
	c.PublicNames = []string{"one.example", "two.example"}
	return c
}

// durable is the hook of the first rule: at the first side effect of any act,
// the last line in the journal on disk is that act's intent.
func durable(t *testing.T, path string) func(label string) {
	return func(label string) {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("act %q began with no journal on disk: %v", label, err)
			return
		}
		lines := bytes.Split(bytes.TrimSpace(b), []byte("\n"))
		var e Entry
		if err := json.Unmarshal(lines[len(lines)-1], &e); err != nil {
			t.Errorf("act %q: last journal line unreadable: %v", label, err)
			return
		}
		if e.Kind != KindIntent || e.Label != label {
			t.Errorf("act %q began but the last durable journal entry is %s %q", label, e.Kind, e.Label)
		}
	}
}

type env struct {
	t   *testing.T
	w   *world
	dir string
	out *bytes.Buffer
	p   *Program
	j   *FileJournal
}

// newEnv builds a program on a fresh world with a file journal, durable hook on.
func newEnv(t *testing.T) *env {
	w := newWorld(t)
	return envOn(t, w, t.TempDir())
}

func envOn(t *testing.T, w *world, dir string) *env {
	path := filepath.Join(dir, "journal.jsonl")
	j, err := OpenFileJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	j.noSync = true
	w.hook = durable(t, path)
	out := &bytes.Buffer{}
	e := &env{t: t, w: w, dir: dir, out: out, j: j}
	e.p = New(testConfig(), w.deps(j), out)
	return e
}

// restart is a new process: the same hosts, a reopened journal, a new program.
func (e *env) restart() *env {
	w := e.w
	w.killAt, w.failAt, w.budget = 0, 0, -1
	return envOn(e.t, w, e.dir)
}

func (e *env) opts() Options { return Options{OwnerPresent: true} }

// prepare records the preflight and the warm-up.
func (e *env) prepare() {
	e.t.Helper()
	o := e.opts()
	if r, err := e.p.Preflight(context.Background(), o); err != nil || r.Outcome != OutPreflightOK {
		e.t.Fatalf("preflight: %v %v\n%s", r, err, e.out)
	}
	if _, err := e.p.WarmUp(context.Background(), o); err != nil {
		e.t.Fatal(err)
	}
	e.w.acts, e.w.calls = 0, nil
}

// safeRun runs fn and reports whether the program was killed by the fake.
func safeRun(fn func()) (wasKilled bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(killed); ok {
				wasKilled = true
				return
			}
			panic(r)
		}
	}()
	fn()
	return false
}

// finish drives resumes, supplying the owner's confirmations and the evidence
// for each, until the program completes. Bounded.
func (e *env) finish() Result {
	e.t.Helper()
	_, res := e.drive(false)
	return res
}

// drive is finish, optionally ending early when the fake kills the program.
func (e *env) drive(killable bool) (wasKilled bool, final Result) {
	e.t.Helper()
	o := e.opts()
	for i := 0; i < 30; i++ {
		var res Result
		var err error
		k := safeRun(func() { res, err = e.p.Run(context.Background(), o) })
		if k {
			if !killable {
				e.t.Fatal("killed outside a kill test")
			}
			return true, Result{}
		}
		if err != nil {
			e.t.Fatalf("run: %v\n%s", err, e.out)
		}
		switch res.Outcome {
		case OutDone:
			return false, res
		case OutOwner:
			o = e.opts()
			switch res.Reason {
			case "point-of-no-return":
				o.ConfirmPONR = true
			case "dns":
				e.w.dnsOK = true
				o.Confirm = "dns"
			case "pushed":
				e.w.mainHas["scommit"] = true
				o.Confirm = "pushed"
			case "unfrozen":
				e.w.files[homeswitch.HostA], e.w.files[homeswitch.HostB] = false, false
				e.w.wfOff = false
				o.Confirm = "unfrozen"
			default:
				o.Confirm = res.Reason
			}
		default:
			e.t.Fatalf("finish: unexpected outcome %v (%s)\n%s", res.Outcome, res.Reason, e.out)
		}
	}
	e.t.Fatal("finish: too many invocations")
	return false, Result{}
}

func (w *world) summary() string {
	f := w.F
	return fmt.Sprintf("A{copy=%v claim=%s pg=%v vm=%v oth=%v boot=%d cur=%d left=%d} B{ro=%v mnt=%v pg=%v vm=%v oth=%v boot=%d cur=%d left=%d} comp=%v seeded=%v",
		f.A.Copy.Present, f.A.Copy.Claim, f.A.PG, f.A.Vmctl, f.A.Others, f.A.Boot, f.A.Cur, f.A.Left,
		f.B.ReadOnly, f.B.Mounted, f.B.PG, f.B.Vmctl, f.B.Others, f.B.Boot, f.B.Cur, f.B.Left, f.Computers, w.seededID != "")
}

func hasCall(w *world, prefix string) bool {
	for _, c := range w.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}
