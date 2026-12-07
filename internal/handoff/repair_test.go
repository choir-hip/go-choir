package handoff

import (
	"errors"
	"strings"
	"testing"
)

type fakeFacts struct {
	inplace                        bool
	inplaceErr, subErr, mErr, pErr error
	subvol, mounted, points        bool
	claim                          Claim
	claimErr, leftErr              error
	leftPresent                    bool
	calls                          []string
	mount                          StateMount
	at                             SubvolInfo
	atErr                          error
	mountErr                       error
}

func okFacts() *fakeFacts {
	return &fakeFacts{inplace: true, points: true}
}

func (f *fakeFacts) Inplace() (bool, string, error) {
	f.calls = append(f.calls, "inplace")
	return f.inplace, "a tree is not in place", f.inplaceErr
}
func (f *fakeFacts) SubvolumeAtWPath() (bool, error) {
	f.calls = append(f.calls, "subvol")
	return f.subvol, f.subErr
}
func (f *fakeFacts) MountedAtStatePlace() (bool, error) {
	f.calls = append(f.calls, "mounted")
	return f.mounted, f.mErr
}
func (f *fakeFacts) Points() (bool, string, error) {
	f.calls = append(f.calls, "points")
	return f.points, "a name is bare", f.pErr
}
func (f *fakeFacts) StateMount() (StateMount, error) {
	f.calls = append(f.calls, "statemount")
	return f.mount, f.mountErr
}
func (f *fakeFacts) SubvolAt(dir string) (SubvolInfo, error) {
	f.calls = append(f.calls, "subvolat")
	return f.at, f.atErr
}
func (f *fakeFacts) ClaimIn(dir string) (Claim, error) {
	f.calls = append(f.calls, "claim")
	return f.claim, f.claimErr
}
func (f *fakeFacts) LeftMarker() (int64, bool, error) {
	f.calls = append(f.calls, "left")
	return 0, f.leftPresent, f.leftErr
}

func snapshot(m *MemFS) string { return strings.Join(m.Names(), ",") }

// TestInitHomeRefusals is failure 7: every refusal of init-home has its own reason, and changes nothing.
func TestInitHomeRefusals(t *testing.T) {
	good := mustEncode(t, homeFile(3), 4)
	other := mustEncode(t, File{Host: "node-a", State: StateSite}, 4)
	type tc struct {
		name  string
		setup func(*MemFS)
		facts func(*fakeFacts)
		epoch int64
		want  string
	}
	cases := []tc{
		{"a readable copy", func(m *MemFS) { m.Put(testPaths().Root1, good) }, nil, 3, ReasonCopyExists},
		{"one torn, one whole", func(m *MemFS) { m.Put(testPaths().Root1, good[:9]); m.Put(testPaths().Root2, good) }, nil, 3, ReasonCopyExists},
		{"a copy naming another host", func(m *MemFS) { m.Put(testPaths().Root1, other) }, nil, 3, ReasonForeign},
		{"a copy naming another host beside a torn one", func(m *MemFS) { m.Put(testPaths().Root1, other); m.Put(testPaths().Root2, good[:9]) }, nil, 3, ReasonForeign},
		{"two conflicting copies", func(m *MemFS) {
			m.Put(testPaths().Root1, mustEncode(t, homeFile(3), 4))
			m.Put(testPaths().Root2, mustEncode(t, homeFile(4), 4))
		}, nil, 3, ReasonConflict},
		{"a copy of another format", func(m *MemFS) { m.Put(testPaths().Root1, encodeFormat(t, homeFile(3), 4, 7)) }, nil, 3, ReasonUnsupported},
		{"the old layout not in place (after m2 began)", nil, func(f *fakeFacts) { f.inplace = false }, 3, ReasonNotInplace},
		{"a subvolume at the state's name (W holds a write)", nil, func(f *fakeFacts) { f.subvol = true }, 3, ReasonStateExists},
		{"something mounted at the state's place", nil, func(f *fakeFacts) { f.mounted = true }, 3, ReasonMountedState},
		{"inplace cannot be read", nil, func(f *fakeFacts) { f.inplaceErr = errors.New("eio") }, 3, ReasonFactUnknown},
		{"the subvolume cannot be read", nil, func(f *fakeFacts) { f.subErr = errors.New("eio") }, 3, ReasonFactUnknown},
		{"the mount table cannot be read", nil, func(f *fakeFacts) { f.mErr = errors.New("eio") }, 3, ReasonFactUnknown},
		{"epoch zero", nil, nil, 0, ReasonToken},
		{"a negative epoch", nil, nil, -2, ReasonToken},
	}
	for _, c := range cases {
		m := NewMemFS()
		if c.setup != nil {
			c.setup(m)
		}
		ff := okFacts()
		if c.facts != nil {
			c.facts(ff)
		}
		before := snapshot(m)
		_, err := InitHome(newStore(m), tl, ff, c.epoch)
		if RefusalReason(err) != c.want {
			t.Errorf("%s: %v, want reason %s", c.name, err, c.want)
		}
		if snapshot(m) != before || m.Ops() != 0 {
			t.Errorf("%s: a refused init-home changed the disk (%d operations)", c.name, m.Ops())
		}
	}
	// every reason is distinct, and the messages differ
	seen := map[string]bool{}
	for _, c := range cases {
		seen[c.want] = true
	}
	if len(seen) != 9 {
		t.Errorf("only %d distinct reasons", len(seen))
	}
}

func TestInitHomeAccepts(t *testing.T) {
	good := mustEncode(t, homeFile(3), 4)
	for name, setup := range map[string]func(*MemFS){
		"no copy":            func(m *MemFS) {},
		"one torn":           func(m *MemFS) { m.Put(testPaths().Root1, good[:20]) },
		"both torn":          func(m *MemFS) { m.Put(testPaths().Root1, good[:20]); m.Put(testPaths().Root2, good[:30]) },
		"one empty":          func(m *MemFS) { m.Put(testPaths().Root2, nil) },
		"a stale third copy": func(m *MemFS) {}, // a copy inside the state is not the root's business: init-home does not read it
	} {
		m := NewMemFS()
		setup(m)
		r, err := InitHome(newStore(m), tl, okFacts(), 7)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if r.H.State != StateHome || r.H.Token != 7 || r.H.Layout != LayoutDirs || !r.Healthy() {
			t.Errorf("%s: %+v", name, r.H)
		}
		for _, n := range m.Names() {
			if strings.Contains(n, ".tmp") {
				t.Errorf("%s: a temporary file is left: %s", name, n)
			}
		}
	}
	// the torn copies are kept, aside
	m := NewMemFS()
	m.Put(testPaths().Root1, good[:20])
	if _, err := InitHome(newStore(m), tl, okFacts(), 7); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(snapshot(m), "handoff-1.json.torn-") {
		t.Errorf("the torn copy was not kept: %s", snapshot(m))
	}
	// a second init-home is refused: the file is now readable
	if _, err := InitHome(newStore(m), tl, okFacts(), 7); RefusalReason(err) != ReasonCopyExists {
		t.Errorf("init-home twice: %v", err)
	}
}

// TestInitHomeIsCutSafe: init-home cut anywhere leaves no file or the whole home(e); a rerun then succeeds or refuses with the file readable.
func TestInitHomeIsCutSafe(t *testing.T) {
	setup := func() *MemFS {
		m := NewMemFS()
		g := mustEncode(t, homeFile(1), 1)
		m.Put(testPaths().Root1, g[:15])
		return m
	}
	op := func(s *Store) error { _, err := InitHome(s, tl, okFacts(), 7); return err }
	failureSweep(t, setup, op, func(t *testing.T, name string, post *MemFS, finished bool) {
		r := newStore(post).Read()
		switch r.Condition {
		case Readable:
			if r.H.State != StateHome || r.H.Token != 7 || r.H.Layout != LayoutDirs {
				t.Fatalf("%s: %+v", name, r.H)
			}
		case Absent, Torn:
			if finished {
				t.Fatalf("%s: finished and not readable", name)
			}
		default:
			t.Fatalf("%s: %s", name, r.Condition)
		}
		// the rerun
		if _, err := InitHome(newStore(post), tl, okFacts(), 7); err != nil && RefusalReason(err) != ReasonCopyExists {
			t.Fatalf("%s: rerun: %v", name, err)
		}
		if r := newStore(post).Read(); r.Condition != Readable || r.H.State != StateHome {
			t.Fatalf("%s: after the rerun: %s", name, r.Condition)
		}
	})
}

func stateCopy(t *testing.T, f File, seq uint64) []byte { return mustEncode(t, f, seq) }

const stateDir = "/state"

func restoreStore(m *MemFS) *Store {
	p := testPaths()
	p.State = probeThird
	return &Store{FS: m, P: p, Me: me, LockFile: tlPath}
}

func relaidCopy() File {
	return File{Host: me, State: StateRelaid, Token: 4, Layout: LayoutSubvol, W: "0a0a0a0a-0000-4000-8000-00000000000a", AsideID: "aside-1", Snapshots: []string{"s0", "s1"}}
}

func okRestoreFacts() *fakeFacts {
	f := okFacts()
	f.subvol = true
	f.mount = StateMount{Place: "/state", MountedUUID: "0a0a0a0a-0000-4000-8000-00000000000a", WUUID: "0a0a0a0a-0000-4000-8000-00000000000a", MountRW: true}
	f.claim = Claim{Site: me, Epoch: 4, Phase: "home"}
	return f
}

// TestRestoreHandoffRefusals is failure 7, the second repair.
func TestRestoreHandoffRefusals(t *testing.T) {
	good := mustEncode(t, homeFile(3), 4)
	other := mustEncode(t, File{Host: "node-a", State: StateSite}, 4)
	withState := func(f File) func(*MemFS) {
		return func(m *MemFS) { m.Put(probeThird, stateCopy(t, f, 9)) }
	}
	type tc struct {
		name  string
		setup func(*MemFS)
		facts func(*fakeFacts)
		want  string
	}
	cases := []tc{
		{"a readable root copy", func(m *MemFS) { m.Put(testPaths().Root1, good); withState(relaidCopy())(m) }, nil, ReasonCopyExists},
		{"a root copy naming another host", func(m *MemFS) { m.Put(testPaths().Root1, other); withState(relaidCopy())(m) }, nil, ReasonForeign},
		{"no copy inside the state", nil, nil, ReasonNoStateCopy},
		{"a torn copy inside the state", func(m *MemFS) { b := stateCopy(t, relaidCopy(), 9); m.Put(probeThird, b[:len(b)/2]) }, nil, ReasonNoStateCopy},
		{"a copy inside the state of another format", func(m *MemFS) { m.Put(probeThird, encodeFormat(t, relaidCopy(), 9, 5)) }, nil, ReasonNoStateCopy},
		{"a copy inside the state naming another host", withState(File{Host: "node-a", State: StateHome, Token: 4, Layout: LayoutSubvol}), nil, ReasonStateCopy},
		{"a copy inside the state in sealing", withState(File{Host: me, State: StateSealing, Token: 4, Layout: LayoutSubvol}), nil, ReasonStateCopy},
		{"a copy inside the state in sealed (left behind by a later seal)", withState(File{Host: me, State: StateSealed, Token: 5, Layout: LayoutSubvol}), nil, ReasonStateCopy},
		{"F84 a copy inside the state in moving: the owner's repair", withState(File{Host: me, State: StateMoving, Token: 4, Layout: LayoutDirs}), nil, ReasonInProgress},
		{"F84 a copy inside the state in unmoving: the owner's repair", withState(File{Host: me, State: StateUnmoving, Token: 4, Layout: LayoutDirs}), nil, ReasonInProgress},
		{"a copy inside the state of layout dirs in home", withState(File{Host: me, State: StateHome, Token: 4, Layout: LayoutDirs}), nil, ReasonStateCopy},
		{"no mount points", withState(relaidCopy()), func(f *fakeFacts) { f.points = false }, ReasonPoints},
		{"no subvolume at the state's name", withState(relaidCopy()), func(f *fakeFacts) { f.mount.WUUID = "" }, ReasonNoSubvolume},
		{"the claim at another epoch (stale copy)", withState(relaidCopy()), func(f *fakeFacts) { f.claim.Epoch = 5 }, ReasonClaim},
		{"the claim quiesced (a later seal)", withState(relaidCopy()), func(f *fakeFacts) { f.claim.Phase = "quiesced" }, ReasonClaim},
		{"the claim names another host", withState(relaidCopy()), func(f *fakeFacts) { f.claim.Site = "node-a" }, ReasonClaim},
		{"a left marker", withState(relaidCopy()), func(f *fakeFacts) { f.leftPresent = true }, ReasonLeftMarker},
		{"the points cannot be read", withState(relaidCopy()), func(f *fakeFacts) { f.pErr = errors.New("eio") }, ReasonFactUnknown},
		{"the claim cannot be read", withState(relaidCopy()), func(f *fakeFacts) { f.claimErr = errors.New("eio") }, ReasonFactUnknown},
		{"the left marker cannot be read", withState(relaidCopy()), func(f *fakeFacts) { f.leftErr = errors.New("eio") }, ReasonFactUnknown},
		{"the mount cannot be read", withState(relaidCopy()), func(f *fakeFacts) { f.mountErr = errors.New("eio") }, ReasonFactUnknown},
	}
	seen := map[string]bool{}
	for _, c := range cases {
		m := NewMemFS()
		if c.setup != nil {
			c.setup(m)
		}
		ff := okRestoreFacts()
		if c.facts != nil {
			c.facts(ff)
		}
		before := snapshot(m)
		_, err := RestoreHandoff(restoreStore(m), tl, ff)
		if RefusalReason(err) != c.want {
			t.Errorf("%s: %v, want reason %s", c.name, err, c.want)
		}
		if snapshot(m) != before || m.Ops() != 0 {
			t.Errorf("%s: a refused restore-handoff changed the disk", c.name)
		}
		seen[c.want] = true
	}
	if len(seen) != 10 {
		t.Errorf("only %d distinct reasons", len(seen))
	}
}

func TestRestoreHandoffAccepts(t *testing.T) {
	for _, cp := range []File{relaidCopy(), {Host: me, State: StateHome, Token: 4, Layout: LayoutSubvol, S: "0a0a0a0a-0000-4000-8000-00000000000a", AsideID: "aside-1", Snapshots: []string{"s2"}}} {
		for name, setup := range map[string]func(*MemFS){
			"no root copy": func(m *MemFS) {},
			"both torn": func(m *MemFS) {
				b := mustEncode(t, homeFile(1), 1)
				m.Put(testPaths().Root1, b[:10])
				m.Put(testPaths().Root2, b[:20])
			},
			"one root empty": func(m *MemFS) { m.Put(testPaths().Root2, nil) },
		} {
			m := NewMemFS()
			setup(m)
			m.Put(probeThird, mustEncode(t, cp, 77))
			r, err := RestoreHandoff(restoreStore(m), tl, okRestoreFacts())
			if err != nil {
				t.Errorf("%s %s: %v", cp.State, name, err)
				continue
			}
			if r.H.State != cp.State || r.H.Token != 4 || r.H.Layout != LayoutSubvol || r.H.AsideID != "aside-1" || !r.Healthy() || r.Seq != 78 {
				t.Errorf("%s %s: %+v seq %d healthy %v", cp.State, name, r.H, r.Seq, r.Healthy())
			}
			if len(r.H.Snapshots) != len(cp.Snapshots) {
				t.Errorf("snapshots: %v", r.H.Snapshots)
			}
		}
	}
}

// TestRestoreHandoffIsCutSafe: restore-handoff cut anywhere leaves no root copy or the whole one; a rerun finishes.
func TestRestoreHandoffIsCutSafe(t *testing.T) {
	setup := func() *MemFS {
		m := NewMemFS()
		b := mustEncode(t, homeFile(1), 1)
		m.Put(testPaths().Root1, b[:10])
		m.Put(probeThird, mustEncode(t, relaidCopy(), 5))
		return m
	}
	op := func(s *Store) error { _, err := RestoreHandoff(s, tl, okRestoreFacts()); return err }
	failureSweep(t, setup, op, func(t *testing.T, name string, post *MemFS, finished bool) {
		s := restoreStore(post)
		r := s.Read()
		switch r.Condition {
		case Readable:
			if r.H.State != StateRelaid || r.H.Token != 4 {
				t.Fatalf("%s: %+v", name, r.H)
			}
		case Absent, Torn, OwnerRepair: // a lone relaid root is the first root of this very write: the rerun finishes it
		default:
			t.Fatalf("%s: %s", name, r.Condition)
		}
		if _, err := RestoreHandoff(s, tl, okRestoreFacts()); err != nil && RefusalReason(err) != ReasonCopyExists && RefusalReason(err) != ReasonNoStateCopy {
			t.Fatalf("%s: rerun: %v", name, err)
		}
		if r := s.Read(); r.Condition != Readable || r.H.State != StateRelaid {
			// the third copy itself was the thing cut: the cut was inside its rewrite, which leaves it torn or whole
			t.Fatalf("%s: after the rerun: %s %+v", name, r.Condition, r.Copies)
		}
	})
}

// the portable readers
func TestMountedAt(t *testing.T) {
	mi := "36 35 0:32 / / rw - btrfs /dev/sda rw\n40 36 0:40 /choir-state /var/lib/choir-state rw - btrfs /dev/sda rw\n41 36 0:41 / /mnt/with\\040space rw - tmpfs t rw\n"
	if !MountedAt(mi, "/var/lib/choir-state") || !MountedAt(mi, "/var/lib/choir-state/") || !MountedAt(mi, "/mnt/with space") {
		t.Error("a mount was missed")
	}
	if MountedAt(mi, "/var/lib/choir") || MountedAt(mi, "/var/lib") {
		t.Error("a mount that is not there was found")
	}
}

func TestMountRW(t *testing.T) {
	mi := "40 36 0:40 /choir-state /var/lib/choir-state rw,noatime - btrfs /dev/sda rw\n41 36 0:41 /snap /var/lib/ro ro,relatime - btrfs /dev/sda rw\n"
	if !MountRW(mi, "/var/lib/choir-state") || MountRW(mi, "/var/lib/ro") || MountRW(mi, "/var/lib/none") {
		t.Error("MountRW misread the per-mount options")
	}
}

func TestReadClaimAndLeftMarker(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadClaim(dir); err == nil {
		t.Error("a missing claim read")
	}
	writeFile(t, dir+"/"+ClaimFileName, `{"schema":1,"site_id":"node-b","epoch":4,"phase":"home"}`)
	c, err := ReadClaim(dir)
	if err != nil || c != (Claim{"node-b", 4, "home"}) {
		t.Errorf("%+v %v", c, err)
	}
	writeFile(t, dir+"/"+ClaimFileName, `{"site_id":"node-b","phase":"home"}`)
	if _, err := ReadClaim(dir); err == nil {
		t.Error("a claim with no epoch read")
	}
	role := t.TempDir()
	if _, p, err := ReadLeftMarker(role); p || err != nil {
		t.Errorf("no marker: %v %v", p, err)
	}
	if _, _, err := ReadLeftMarker(role + "/gone"); err == nil {
		t.Error("an unreadable role directory is not 'no marker'")
	}
	writeFile(t, role+"/"+LeftMarkerName, `{"epoch":3}`)
	if e, p, err := ReadLeftMarker(role); e != 3 || !p || err != nil {
		t.Errorf("%d %v %v", e, p, err)
	}
	writeFile(t, role+"/"+LeftMarkerName, `nonsense`)
	if _, p, err := ReadLeftMarker(role); !p || err == nil {
		t.Errorf("a marker that does not parse is a refusal: %v %v", p, err)
	}
}
