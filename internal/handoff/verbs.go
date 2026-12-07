package handoff

// The verbs the state-move program calls (scripts/home-state-move in lane state-move; A.8 m0 to m18 and x0 to x5),
// each a thin function over Accept, Advance and Write. A verb refuses what the tables refuse; it adds no edge.
// Every write verb takes the host lock (held and the host's lock file: Write proves it), derives its file from
// the reading it just made (Write refuses a stale one), and rewrites the copy inside the state when the store
// names one (then the directory must be W itself: the uuid the file records).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MoveBeginInput is the file `move-begin` reads (A.8 m0: the names the run makes, written before it makes them).
type MoveBeginInput struct {
	AsideID string   `json:"aside_id"`
	Names   []string `json:"names"`
	S0ID    string   `json:"s0_id"`
	S1ID    string   `json:"s1_id"`
	S2ID    string   `json:"s2_id"`
	WPath   string   `json:"w_path"`
	WbPath  string   `json:"wb_path"`
	WtID    string   `json:"wt_id"`
	PGRun   string   `json:"pg_run"`
}

// current reads the file and refuses unless it is readable for this host.
func current(s *Store) (*Reading, error) {
	r := s.Read()
	if r.Condition == Split || r.Condition == OwnerRepair {
		return r, refuse(ReasonOwnerRepair, "the handoff file has no decision reading (%s): %s", r.Condition, r.Note)
	}
	if r.Condition != Readable {
		return r, refuse(ReasonNoCopy, "the handoff file is not readable (%s)", r.Condition)
	}
	return r, nil
}

// identity is the uuid of the subvolume the state directory must be: `s` in a finished home, `w` once W is recorded
// (m9w to m17), and in moving with W unrecorded B (the building subvolume, where m9 makes the claim and the third copy).
func identity(f *File) string {
	if f.State == StateHome {
		return f.S
	}
	if f.W == "" && f.State == StateMoving {
		return f.B
	}
	return f.W
}

// identityName says which object identity is: B in moving with W unrecorded, S in a finished home, else W.
func identityName(f *File) string {
	switch {
	case f.State == StateHome:
		return "S"
	case f.W == "" && f.State == StateMoving:
		return "B"
	}
	return "W"
}

// bindState requires dir to be the root of the subvolume the file records.
func bindState(facts Facts, f *File, dir string) error {
	id := identity(f)
	what := identityName(f)
	if id == "" {
		return refuse(ReasonIdentity, "the file records no subvolume yet (state %s)", f.State)
	}
	if facts == nil {
		return refuse(ReasonFactUnknown, "no host facts to bind %s to W", dir)
	}
	info, err := facts.SubvolAt(dir)
	if err != nil {
		return factErr("the identity of "+dir, err)
	}
	if !SameUUID(info.UUID, id) {
		return refuse(ReasonIdentity, "%s is subvolume %q, the file records %s as %q", dir, info.UUID, what, id)
	}
	return nil
}

// write modes of a verb
type wmode int

const (
	wPlain  wmode = iota // the third copy is not required (before it exists)
	wState               // the third copy must exist and is rewritten
	wDefer               // root copies only, c3_pending set
	wUnpend              // plain, and it may leave a pending file
)

// write is Write for a verb: the copy inside the state, if the store names one, must be W.
func write(s *Store, lock *Lock, facts Facts, r *Reading, f File, mode wmode) (*Reading, error) {
	needState := mode == wState
	if r.H.C3Pending && mode != wDefer && mode != wUnpend {
		return r, refuse(ReasonPending, "c3_pending is set: only m12b (settle), a deferred write or x5 may follow")
	}
	if mode == wDefer {
		return s.Write(lock, Derived{File: f, Pred: r.Pred()}, WriteOpts{DeferState: true})
	}
	if needState {
		// from m9 on the copy inside W is rewritten by every write made while W is mounted: a verb that is told no
		// state directory, or finds no copy there, refuses instead of skipping it
		if s.P.State == "" {
			return r, refuse(ReasonNoStateDir, "this write must rewrite the copy inside W: name W's directory (--state-dir)")
		}
		if r.Copies[2].State == CopyAbsent {
			return r, refuse(ReasonNoStateCopy, "there is no copy inside %s: make it with third-copy first", filepath.Dir(s.P.State))
		}
	}
	if s.P.State != "" && identity(r.H) != "" {
		if err := bindState(facts, r.H, filepath.Dir(s.P.State)); err != nil {
			return r, err
		}
	}
	return s.Write(lock, Derived{File: f, Pred: r.Pred()}, WriteOpts{ClearPending: mode == wUnpend})
}

func clean(v string) bool { return v != "" && !strings.ContainsAny(v, "\x00\n\r") }

// MoveBegin is A.8 m0: home(e) of layout dirs becomes moving(e) with the names the run will make.
func MoveBegin(s *Store, lock *Lock, facts Facts, in MoveBeginInput) (*Reading, error) {
	r, err := current(s)
	if err != nil {
		return r, err
	}
	d, err := Accept(r.H, s.Me, OpMoveState, Record{})
	if err != nil {
		return r, err
	}
	if d.Row.Start != "m0" {
		return r, refuse(ReasonNotAccepted, "move-begin is m0; move-state in %s of layout %s runs from %s", r.H.State, r.H.Layout, d.Row.Start)
	}
	ids := map[string]bool{}
	for _, id := range []string{in.S0ID, in.S1ID, in.S2ID} {
		if !clean(id) || ids[id] {
			return r, refuse(ReasonBadValue, "the three snapshot ids must be named and distinct")
		}
		ids[id] = true
	}
	if !clean(in.AsideID) || !clean(in.WPath) || !clean(in.WbPath) || !clean(in.WtID) || !clean(in.PGRun) || len(in.Names) == 0 {
		return r, refuse(ReasonBadValue, "aside_id, w_path, wb_path, wt_id, pg_run and at least one name are required")
	}
	if in.WbPath == in.WPath || ids[in.WtID] {
		return r, refuse(ReasonBadValue, "wb_path must differ from w_path and wt_id from the snapshot ids")
	}
	seen := map[string]bool{}
	for _, n := range in.Names {
		if !clean(n) || seen[n] {
			return r, refuse(ReasonBadValue, "names must be non-empty and distinct")
		}
		seen[n] = true
	}
	next, err := Advance(r.H, s.Me, OpMoveState, "m0", StateMoving, 0, func(f *File) {
		f.AsideID, f.Names, f.WPath, f.PGRun = in.AsideID, append([]string(nil), in.Names...), in.WPath, in.PGRun
		f.WbPath, f.WtID = in.WbPath, in.WtID
		f.Snapshots = []string{in.S0ID, in.S1ID, in.S2ID}
	})
	if err != nil {
		return r, err
	}
	return write(s, lock, facts, r, *next, wPlain)
}

// SetField records a field of the moving or relaid file: S0 (m4), B (m5), keys (m8), W (m9w, deferred) while moving;
// extra_snaps, pending and ack (m15) while relaid. Each of S0, B, W and keys is recorded once (the same value
// again is done; another is refused). m1's facts have no write in the model (m1 has no durable write): refused.
func SetField(s *Store, lock *Lock, facts Facts, field string, value json.RawMessage) (*Reading, error) {
	r, err := current(s)
	if err != nil {
		return r, err
	}
	if field == "m1" {
		return r, refuse(ReasonEdge, "A.8 m1 has no durable write and the model's tables have none: nothing records m1's facts in the handoff file")
	}
	steps := map[string]string{"S0": "m4", "B": "m5", "W": "m9w", "keys": "m8", "extra_snaps": "m15", "pending": "m15", "ack": "m15"}
	step, ok := steps[field]
	if !ok {
		return r, refuse(ReasonBadValue, "no field %q (S0 B keys W extra_snaps pending ack)", field)
	}
	str := func() (string, error) {
		var v string
		if err := json.Unmarshal(value, &v); err != nil {
			return "", refuse(ReasonBadValue, "%s takes a JSON string", field)
		}
		return v, nil
	}
	h := r.H
	var mut func(*File)
	switch field {
	case "S0", "B", "W":
		v, err := str()
		if err != nil {
			return r, err
		}
		c, ok := CanonUUID(v)
		if !ok {
			return r, refuse(ReasonBadValue, "%s must be a uuid (32 hex digits, with or without dashes), not %q", field, v)
		}
		v = c
		p := map[string]*string{"S0": &h.S0, "B": &h.B, "W": &h.W}[field]
		if SameUUID(*p, v) {
			return r, nil // recorded: done
		}
		if *p != "" {
			return r, refuse(ReasonBadValue, "%s is recorded as %q: it is recorded once", field, *p)
		}
		mut = func(f *File) {
			map[string]func(string){"S0": func(x string) { f.S0 = x }, "B": func(x string) { f.B = x }, "W": func(x string) { f.W = x }}[field](v)
		}
	case "keys":
		var v map[string]string
		if err := json.Unmarshal(value, &v); err != nil || len(v) == 0 {
			return r, refuse(ReasonBadValue, "keys takes a non-empty JSON object of digests")
		}
		if h.Keys != nil {
			a, _ := json.Marshal(h.Keys)
			b, _ := json.Marshal(v)
			if bytes.Equal(a, b) {
				return r, nil
			}
			return r, refuse(ReasonBadValue, "the key digests are recorded once")
		}
		mut = func(f *File) { f.Keys = v }
	case "extra_snaps":
		var v []string
		if err := json.Unmarshal(value, &v); err != nil {
			return r, refuse(ReasonBadValue, "extra_snaps takes a JSON array of strings")
		}
		if len(v) < len(h.ExtraSnaps) || strings.Join(v[:len(h.ExtraSnaps)], "\n") != strings.Join(h.ExtraSnaps, "\n") {
			return r, refuse(ReasonBadValue, "extra_snaps only grows")
		}
		used := map[string]bool{}
		for _, id := range h.Snapshots {
			used[id] = true
		}
		for _, id := range v {
			if !clean(id) || used[id] {
				return r, refuse(ReasonBadValue, "snapshot ids must be non-empty and new")
			}
			used[id] = true
		}
		if len(v) == len(h.ExtraSnaps) {
			return r, nil
		}
		mut = func(f *File) { f.ExtraSnaps = v }
	case "pending":
		v, err := str()
		if err != nil {
			return r, err
		}
		if v == "" && h.Pending != "" && h.Ack != h.Pending {
			return r, refuse(ReasonBadValue, "the pending digest is cleared only once it is acknowledged")
		}
		if v == h.Pending {
			return r, nil
		}
		if v != "" && h.Pending != "" && h.Ack != h.Pending {
			return r, refuse(ReasonBadValue, "a digest is pending and not acknowledged: it is not replaced by another")
		}
		mut = func(f *File) { f.Pending = v }
	case "ack":
		v, err := str()
		if err != nil {
			return r, err
		}
		if !clean(v) || v != h.Pending {
			return r, refuse(ReasonBadValue, "an acknowledgement names the pending digest")
		}
		if h.Ack == v {
			return r, nil
		}
		mut = func(f *File) { f.Ack = v }
	}
	next, err := Advance(h, s.Me, OpMoveState, step, h.State, 0, mut)
	if err != nil {
		return r, err
	}
	mode := wPlain
	switch step {
	case "m15":
		mode = wState
	case "m9w":
		mode = wDefer
	}
	return write(s, lock, facts, r, *next, mode)
}

// Commit is A.8 m12, the commit: moving(e) becomes relaid(e), layout subvol, root copies only, c3_pending set (the
// first root copy's rename is the commit point). The file must already name what the proofs made: S0, B, W and the
// key digests. S1 is recorded by Settle, with the roots that clear pending.
func Commit(s *Store, lock *Lock, facts Facts) (*Reading, error) {
	r, err := current(s)
	if err != nil {
		return r, err
	}
	if r.H.State == StateMoving {
		var missing []string
		for k, v := range map[string]bool{"S0": r.H.S0 == "", "B": r.H.B == "", "W": r.H.W == "", "keys": r.H.Keys == nil} {
			if v {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			return r, refuse(ReasonIncomplete, "the commit needs the file to name %s", strings.Join(sorted(missing), ", "))
		}
	}
	next, err := Advance(r.H, s.Me, OpMoveState, "m12", StateRelaid, 0, nil)
	if err != nil {
		return r, err
	}
	return write(s, lock, facts, r, *next, wDefer)
}

// Finish is A.8 m17: relaid(e) becomes home(e), layout subvol, S := W; the set-aside id and every snapshot id are
// kept and every other name dropped. It is refused while a digest of m15 awaits its acknowledgement.
func Finish(s *Store, lock *Lock, facts Facts) (*Reading, error) {
	r, err := current(s)
	if err != nil {
		return r, err
	}
	if r.H.C3Pending {
		return r, refuse(ReasonPending, "c3_pending is set: m12b (settle) comes before m17")
	}
	if r.H.State == StateRelaid && r.H.Pending != "" {
		return r, refuse(ReasonIncomplete, "m15's digest is pending: the files it names are the owner's until it is acknowledged and cleared")
	}
	if r.H.State == StateRelaid && len(r.H.ExtraSnaps) == 0 {
		return r, refuse(ReasonIncomplete, "m17 follows m15: no snapshot id of m15 is recorded (set extra_snaps before the snapshot)")
	}
	keep := r.H.Clone()
	next, err := Advance(r.H, s.Me, OpMoveState, "m17", StateHome, 0, func(f *File) {
		*f = File{Host: keep.Host, State: keep.State, Token: keep.Token, Layout: keep.Layout, S: keep.W,
			AsideID: keep.AsideID, Snapshots: append(append([]string(nil), keep.Snapshots...), keep.ExtraSnaps...)}
		f.State, f.Layout = StateHome, LayoutSubvol
	})
	if err != nil {
		return r, err
	}
	return write(s, lock, facts, r, *next, wState)
}

// Prune is A.8 m18: in home(e) of layout subvol every snapshot id but the last is dropped (the last and the
// set-aside id stay). With one or none left it is done and writes nothing.
func Prune(s *Store, lock *Lock, facts Facts) (*Reading, error) {
	r, err := current(s)
	if err != nil {
		return r, err
	}
	all := append(append([]string(nil), r.H.Snapshots...), r.H.ExtraSnaps...)
	if r.H.State == StateHome && r.H.Layout == LayoutSubvol && len(all) <= 1 && len(r.H.ExtraSnaps) == 0 {
		return r, nil
	}
	next, err := Advance(r.H, s.Me, OpMoveState, "m18", StateHome, 0, func(f *File) {
		f.Snapshots, f.ExtraSnaps = all[len(all)-1:], nil
	})
	if err != nil {
		return r, err
	}
	return write(s, lock, facts, r, *next, wState)
}

// UnmoveBegin is A.8 x0: moving(e) becomes unmoving(e). In unmoving(e) the operation is resumed from x1 and
// writes nothing (done). In home(e) of layout dirs `unmove` runs x6 only, which is not this write: refused.
func UnmoveBegin(s *Store, lock *Lock, facts Facts) (*Reading, error) {
	r, err := current(s)
	if err != nil {
		return r, err
	}
	d, err := Accept(r.H, s.Me, OpUnmove, Record{})
	if err != nil {
		return r, err
	}
	// both root copies readable in every case: a root lost after a cut commit can never lead to a delete of W
	if !r.BothRoots() {
		return r, refuse(ReasonOwnerRepair, "unmove needs both root copies whole (root 1 is %s, root 2 is %s)", r.Copies[0].State, r.Copies[1].State)
	}
	switch d.Row.Start {
	case "x1":
		return r, nil
	case "x0":
	default:
		return r, refuse(ReasonNotAccepted, "unmove-begin is x0; unmove in %s of layout %s runs from %s and writes nothing", r.H.State, r.H.Layout, d.Row.Start)
	}
	next, err := Advance(r.H, s.Me, OpUnmove, "x0", StateUnmoving, 0, nil)
	if err != nil {
		return r, err
	}
	return write(s, lock, facts, r, *next, wDefer)
}

// UnmoveEnd is A.8 x5: unmoving(e) becomes home(e) of layout dirs, every name dropped.
func UnmoveEnd(s *Store, lock *Lock, facts Facts) (*Reading, error) {
	r, err := current(s)
	if err != nil {
		return r, err
	}
	keep := r.H.Clone()
	next, err := Advance(r.H, s.Me, OpUnmove, "x5", StateHome, 0, func(f *File) {
		*f = File{Host: keep.Host, State: StateHome, Token: keep.Token, Layout: LayoutDirs}
	})
	if err != nil {
		return r, err
	}
	// W is gone by x2: there is nothing to bind the third copy to, and none is rewritten; this write clears pending
	return s.Write(lock, Derived{File: *next, Pred: r.Pred()}, WriteOpts{ClearPending: true})
}

// Settle is A.8 m12b's write, after the program has cleared W's flag with W mounted read-write at the state directory:
// the third copy, final bytes, into the state directory FIRST (fsync), THEN the two root copies with c3_pending
// cleared and H.S1 with them. It is idempotent and resumable from relaid with pending whatever was already done: the
// final bytes are those of the next sequence number (or, when a root already carries them and the pending is cleared,
// of the current one), and a copy that already holds them is not written again.
func Settle(s *Store, lock *Lock, facts Facts, s1 string) (*Reading, error) {
	if err := lock.holds(s.LockFile); err != nil {
		return nil, err
	}
	r, err := current(s)
	if err != nil {
		return r, err
	}
	s1c, ok := CanonUUID(s1)
	if !ok {
		return r, refuse(ReasonBadValue, "S1 must be a uuid (32 hex digits, with or without dashes), not %q", s1)
	}
	s1 = s1c
	if r.H.State != StateRelaid {
		return r, refuse(ReasonNotAccepted, "settle is m12b: the file reads %s", r.H.State)
	}
	if s.P.State == "" {
		return r, refuse(ReasonNoStateDir, "m12b writes the copy inside W: name W's directory (--state-dir)")
	}
	if err := bindState(facts, r.H, filepath.Dir(s.P.State)); err != nil {
		return r, err
	}
	if r.H.S1 != "" && !SameUUID(r.H.S1, s1) {
		return r, refuse(ReasonBadValue, "S1 is recorded as %q", r.H.S1)
	}
	final, seq := r.H.Clone(), r.Seq
	if r.H.C3Pending {
		if r.Seq >= maxSequence-1 {
			return r, refuse(ReasonInvalidFile, "the sequence number is exhausted at %d", r.Seq)
		}
		next, err := Advance(r.H, s.Me, OpMoveState, "m12d", StateRelaid, 0, func(f *File) { f.S1, f.C3Pending = s1, false })
		if err != nil {
			return r, err
		}
		final, seq = *next, r.Seq+1
	} else if r.H.S1 == "" {
		return r, refuse(ReasonBadValue, "the file is settled without S1: not recorded here")
	}
	data, err := Encode(final, seq)
	if err != nil {
		return r, err
	}
	durable := false
	// Settle has its own write loop and not Write's: Write is roots first and the copy inside the state last, and m12b
	// is the other way (the third copy, final bytes, then the roots), and Write would derive a new file from the
	// reading where settle must resume bytes it already wrote.
	roots := []struct{ name, path string }{{"root copy 1", s.P.Root1}, {"root copy 2", s.P.Root2}}
	if lowerFirst(r) { // the root that is behind first: the two never stand more than one write apart
		roots[0], roots[1] = roots[1], roots[0]
	}
	for _, c := range append([]struct{ name, path string }{{"copy inside the state", s.P.State}}, roots...) {
		if got, rerr := s.FS.ReadFile(c.path); rerr == nil && bytes.Equal(got, data) {
			continue
		}
		if cur := s.readCopy(c.name, c.path); cur.State == CopyUnsupported {
			return r, &WriteError{Step: c.name, Durable: durable, Err: fmt.Errorf("a copy of a format this build cannot read is never rewritten")}
		}
		ren, err := s.writeCopy(c.path, data)
		durable = durable || ren
		if err != nil {
			return r, &WriteError{Step: c.name, Durable: durable, Err: err}
		}
		if err := s.readBack(c.path, data); err != nil {
			return r, &WriteError{Step: "read back of the " + c.name, Durable: durable, Err: err}
		}
	}
	after := s.Read()
	if after.Condition != Readable || after.Seq != seq || after.H == nil || after.H.C3Pending {
		return after, &WriteError{Step: "final read", Durable: true, Err: fmt.Errorf("condition %s after the settle", after.Condition)}
	}
	return after, nil
}

// claimBytes is the claim of A.8 m9 as scripts/choir-state-gate reads it.
func claimBytes(site string, epoch int64) []byte {
	return []byte(fmt.Sprintf("{\"schema\":1,\"site_id\":%q,\"epoch\":%d,\"phase\":\"home\",\"from_snapshot\":\"\"}\n", site, epoch))
}

// WriteClaim is A.8 m9's claim: (me, e, home) in dir, which must be the root of W. A claim already there that reads
// the same is done; a different one is never overwritten.
func WriteClaim(s *Store, lock *Lock, facts Facts, dir string) error {
	if err := lock.holds(s.LockFile); err != nil {
		return err
	}
	r, err := current(s)
	if err != nil {
		return err
	}
	if r.H.State != StateMoving {
		return refuse(ReasonNotAccepted, "the claim is written at m9, in moving(e); the file reads %s", r.H.State)
	}
	if err := bindState(facts, r.H, dir); err != nil {
		return err
	}
	path := filepath.Join(dir, ClaimFileName)
	if c, err := ReadClaim(dir); err == nil {
		if c.Site == s.Me && c.Epoch == r.H.Token && c.Phase == "home" {
			return nil
		}
		return refuse(ReasonClaim, "a claim (%s, %d, %s) is already in %s", c.Site, c.Epoch, c.Phase, dir)
	} else if _, serr := os.Lstat(path); serr == nil {
		return refuse(ReasonClaim, "a claim file is in %s and cannot be read (%v): it is not replaced", dir, err)
	}
	data := claimBytes(s.Me, r.H.Token)
	if _, err := s.writeCopy(path, data); err != nil {
		return &WriteError{Step: "claim", Durable: true, Err: err}
	}
	if err := s.readBack(path, data); err != nil {
		return &WriteError{Step: "read back of the claim", Durable: true, Err: err}
	}
	return nil
}

// WriteThirdCopy is A.8 m9's third copy: the file as it stands, at its sequence, in dir (the root of W). From then
// on a store that names that path rewrites it on every write.
func WriteThirdCopy(s *Store, lock *Lock, facts Facts, dir string) error {
	if err := lock.holds(s.LockFile); err != nil {
		return err
	}
	r, err := current(s)
	if err != nil {
		return err
	}
	ok := r.H.State == StateMoving || r.H.State == StateRelaid || (r.H.State == StateHome && r.H.Layout == LayoutSubvol)
	if !ok {
		return refuse(ReasonNotAccepted, "the third copy is made in moving, relaid or home of layout subvol; the file reads %s of layout %s", r.H.State, r.H.Layout)
	}
	if err := bindState(facts, r.H, dir); err != nil {
		return err
	}
	if c, cerr := ReadClaim(dir); cerr != nil || c.Site != s.Me || c.Epoch != r.H.Token || c.Phase != "home" {
		return refuse(ReasonClaim, "the third copy follows the claim: %s holds no claim (%s, %d, home)", dir, s.Me, r.H.Token)
	}
	data, err := Encode(*r.H, r.Seq)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, StateCopyName)
	if cur := s.readCopy("state", path); cur.State == CopyUnsupported {
		return refuse(ReasonUnsupported, "the copy inside the state has a format this build cannot read: it is never rewritten")
	}
	if _, err := s.writeCopy(path, data); err != nil {
		return &WriteError{Step: "copy inside the state", Durable: true, Err: err}
	}
	if err := s.readBack(path, data); err != nil {
		return &WriteError{Step: "read back of the copy inside the state", Durable: true, Err: err}
	}
	return nil
}

// ClaimCheck is A.8 m14's claim read: dir is the root of W, its claim reads (me, e, home) and no left marker exists.
func ClaimCheck(s *Store, facts Facts, dir string) error {
	r, err := current(s)
	if err != nil {
		return err
	}
	if r.H.C3Pending {
		return refuse(ReasonPending, "claim-check is m14, after m12b: c3_pending is set")
	}
	if r.H.State != StateRelaid && !(r.H.State == StateHome && r.H.Layout == LayoutSubvol) {
		return refuse(ReasonStateCopy, "claim-check is m14: the file reads %s of layout %s", r.H.State, r.H.Layout)
	}
	if err := bindState(facts, r.H, dir); err != nil {
		return err
	}
	c, err := facts.ClaimIn(dir)
	if err != nil {
		return factErr("the claim in "+dir, err)
	}
	if c.Site != s.Me || c.Epoch != r.H.Token || c.Phase != "home" {
		return refuse(ReasonClaim, "the claim reads (%s, %d, %s), not (%s, %d, home)", c.Site, c.Epoch, c.Phase, s.Me, r.H.Token)
	}
	_, present, err := facts.LeftMarker()
	if err != nil {
		return factErr("the left marker", err)
	}
	if present {
		return refuse(ReasonLeftMarker, "a left marker exists: this state was left")
	}
	return nil
}

func sorted(a []string) []string {
	out := append([]string(nil), a...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
