package handoff

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
)

// repairPrecondition is the part both repairs share: no readable copy for
// this host on the root file system. A copy naming another host, two copies
// that conflict, and a copy of another format are refused (not repaired over).
func repairPrecondition(s *Store, op Op) (*Reading, error) {
	r := s.Read()
	switch r.Condition {
	case Absent, Torn:
		return r, nil
	case Readable:
		return r, refuse(ReasonCopyExists, "%s is accepted only with no readable copy; this host's file reads %s(%d) at sequence %d", op, r.H.State, r.H.Token, r.Seq)
	case Foreign:
		return r, refuse(ReasonForeign, "a copy names another host, not %q: neither repair is accepted", s.Me)
	case OwnerRepair:
		if op == OpRestoreHandoff {
			return r, nil // it may only finish its own interrupted write: RestoreHandoff checks that below
		}
		return r, refuse(ReasonOwnerRepair, "%s: %s: neither repair is accepted", r.Condition, r.Note)
	case Split:
		return r, refuse(ReasonOwnerRepair, "%s: %s: neither repair is accepted", r.Condition, r.Note)
	case Conflict:
		return r, refuse(ReasonConflict, "the two root copies are whole, share a sequence number and differ: the repair is the owner's")
	case Unsupported:
		return r, refuse(ReasonUnsupported, "a root copy has a format this build cannot read: it may be the newer file")
	}
	return r, refuse(ReasonNotAccepted, "unknown reading %s", r.Condition)
}

func factErr(what string, err error) error {
	return refuse(ReasonFactUnknown, "%s could not be read, which refuses: %v", what, err)
}

// InitHome is the repair `init-home e` (A.8 i0): it writes home(e) of layout
// dirs when no copy on the root file system is readable for this host, the old
// layout is proven in place, no subvolume is at the state's fixed name and
// nothing is mounted at the state's place. A torn copy is renamed aside
// first. It makes one durable write and no effect, so it can never declare
// the old layout home while a tombstone stands (`inplace` is false from m2 on
// until x4 has ended) or W holds a write (a subvolume at w_path is refused),
// and after m12 either is so.
//
// The caller holds the host lock.
func InitHome(s *Store, lock *Lock, facts Facts, epoch int64) (*Reading, error) {
	if !lock.Held() {
		return nil, refuse(ReasonNoLock, "init-home runs only with the host's change lock held")
	}
	r, err := repairPrecondition(s, OpInitHome)
	if err != nil {
		return r, err
	}
	if epoch < 1 {
		return r, refuse(ReasonToken, "the epoch must be at least 1, not %d", epoch)
	}
	inplace, why, err := facts.Inplace()
	if err != nil {
		return r, factErr("whether the old layout is in place", err)
	}
	if !inplace {
		return r, refuse(ReasonNotInplace, "the old layout is not proven in place (%s); with both root copies lost after m2 began the repair is the owner's, never init-home", why)
	}
	sub, err := facts.SubvolumeAtWPath()
	if err != nil {
		return r, factErr("whether a subvolume is at the state's name", err)
	}
	if sub {
		return r, refuse(ReasonStateExists, "a subvolume exists at the state's fixed name: init-home would declare the old layout home over it; use restore-handoff or the owner's repair")
	}
	mounted, err := facts.MountedAtStatePlace()
	if err != nil {
		return r, factErr("whether anything is mounted at the state's place", err)
	}
	if mounted {
		return r, refuse(ReasonMountedState, "something is mounted at the state's place")
	}
	next, err := Advance(nil, s.Me, OpInitHome, "i0", StateHome, epoch, nil)
	if err != nil {
		return r, err
	}
	made, err := s.KeepTornAside(r)
	if err != nil {
		return r, err
	}
	return afterAside(made)(s.Write(lock, Fresh(*next), WriteOpts{MinSeq: tornHint(r) + 1}))
}

// afterAside makes a write's failure durable once an aside file was made: something on disk changed (exit 4).
func afterAside(made bool) func(*Reading, error) (*Reading, error) {
	return func(r *Reading, err error) (*Reading, error) {
		var we *WriteError
		if made && errors.As(err, &we) {
			we.Durable = true
		}
		return r, err
	}
}

// tornHint is the highest sequence number a torn root copy still shows.
func tornHint(r *Reading) uint64 {
	var max uint64
	for i := 0; i < 2; i++ {
		if r.Copies[i].State == CopyTorn {
			if n := tornSequence(r.Copies[i].raw); n > max {
				max = n
			}
		}
	}
	return max
}

// RestoreHandoff is the repair `restore-handoff` (A.8 r0h): when no copy on
// the root file system is readable for this host, the copy inside the state
// (mounted privately or not at s.P.State's directory) is whole, names this
// host, is relaid or home of layout subvol, the mount points exist, the
// subvolume exists at its fixed name, its claim reads (me, H.token, home) and
// no left marker exists, the root copies are rewritten from it. A copy left
// behind by a later `seal`, whose claim reads quiesced, is refused. With a
// copy in moving or unmoving the repair is the owner's.
//
// s.P.State must be the copy inside the place where W is mounted; the repair
// refuses unless the mount table and the subvolume's identity say that place is W.
func RestoreHandoff(s *Store, lock *Lock, facts Facts) (*Reading, error) {
	if !lock.Held() {
		return nil, refuse(ReasonNoLock, "restore-handoff runs only with the host's change lock held")
	}
	r, err := repairPrecondition(s, OpRestoreHandoff)
	if err != nil {
		return r, err
	}
	if s.P.State == "" {
		return r, refuse(ReasonNoStateCopy, "no place for the copy inside the state was given")
	}
	// The state is not a path the caller names: it is where W itself is mounted. The mount table and the
	// subvolume's own identity say so, or the repair is refused (an older snapshot of W, a copy of W, any
	// directory holding a self-consistent older claim and copy).
	m, err := facts.StateMount()
	if err != nil {
		return r, factErr("what is mounted where the state is read", err)
	}
	if m.WUUID == "" {
		return r, refuse(ReasonNoSubvolume, "no subvolume at the state's fixed name")
	}
	if m.Place == "" {
		return r, refuse(ReasonNotMounted, "the state subvolume is mounted nowhere: it is mounted by the gate, never by this repair")
	}
	if !SameUUID(m.MountedUUID, m.WUUID) || s.P.State != filepath.Join(m.Place, StateCopyName) {
		return r, refuse(ReasonNotW, "the copy is read from %s, where subvolume %q is mounted; W is %q", s.P.State, m.MountedUUID, m.WUUID)
	}
	if !m.MountRW || m.SubvolReadOnly || m.Received {
		return r, refuse(ReasonStateRO, "W is mounted read-only, flagged read-only or was received (rw=%v, read-only flag=%v, received=%v): a snapshot is not the state", m.MountRW, m.SubvolReadOnly, m.Received)
	}
	third := r.Copies[2]
	switch third.State {
	case CopyAbsent:
		return r, refuse(ReasonNoStateCopy, "no copy of the handoff file inside the state at %s", third.Path)
	case CopyTorn, CopyUnsupported:
		return r, refuse(ReasonNoStateCopy, "the copy inside the state at %s is not whole (%s)", third.Path, third.Detail)
	}
	c := third.File
	if c.Host != s.Me {
		return r, refuse(ReasonStateCopy, "the copy inside the state names host %q, not %q", c.Host, s.Me)
	}
	switch c.State {
	case StateRelaid, StateHome:
	case StateMoving, StateUnmoving:
		return r, refuse(ReasonInProgress, "the copy inside the state reads %s(%d): with both root copies lost in an in-progress state neither repair is accepted and the repair is the owner's", c.State, c.Token)
	default:
		return r, refuse(ReasonStateCopy, "the copy inside the state reads %s(%d), not relaid or home", c.State, c.Token)
	}
	if c.C3Pending {
		return r, refuse(ReasonStateCopy, "the copy inside the state carries c3_pending: it is not a settled copy")
	}
	if c.Layout != LayoutSubvol {
		return r, refuse(ReasonStateCopy, "the copy inside the state has layout %s, not subvol", c.Layout)
	}
	// the copy records the subvolume's identity: W after m5 (relaid), S after m17 (home)
	id := c.W
	if c.State == StateHome {
		id = c.S
	}
	if id == "" || !SameUUID(id, m.WUUID) {
		return r, refuse(ReasonIdentity, "the copy records subvolume %q, W is %q", id, m.WUUID)
	}
	if hint := tornHint(r); hint > third.Seq {
		return r, refuse(ReasonStaleSeq, "a torn root copy still shows sequence %d, above the copy inside the state (%d): that copy is older", hint, third.Seq)
	}
	pts, why, err := facts.Points()
	if err != nil {
		return r, factErr("whether the mount points exist", err)
	}
	if !pts {
		return r, refuse(ReasonPoints, "the tree names are not all mount points or mounts (%s)", why)
	}
	claim, err := facts.ClaimIn(m.Place)
	if err != nil {
		return r, factErr("the claim inside the state", err)
	}
	if claim.Site != s.Me || claim.Epoch != c.Token || claim.Phase != "home" {
		return r, refuse(ReasonClaim, "the claim reads (%s, %d, %s), not (%s, %d, home): the copy is stale or was left by a later seal", claim.Site, claim.Epoch, claim.Phase, s.Me, c.Token)
	}
	_, present, err := facts.LeftMarker()
	if err != nil {
		return r, factErr("the left marker", err)
	}
	if present {
		return r, refuse(ReasonLeftMarker, "a left marker exists: this state was left")
	}
	resume := false
	if r.Condition == OwnerRepair {
		// a lone root that reads relaid or home is what an earlier run of this repair wrote before it was cut: the
		// copy inside the state, one sequence number up, byte for byte. Anything else is the owner's.
		var lone *CopyInfo
		for i := 0; i < 2; i++ {
			if r.Copies[i].State == CopyWhole {
				lone = &r.Copies[i]
			}
		}
		x, _ := Encode(*c, 1)
		var y []byte
		if lone != nil {
			y, _ = Encode(*lone.File, 1)
		}
		if lone == nil || lone.Seq != third.Seq+1 || x == nil || !bytes.Equal(x, y) {
			return r, refuse(ReasonOwnerRepair, "%s: %s", r.Condition, r.Note)
		}
		resume = true
	}
	body := c.Clone()
	next, err := Advance(nil, s.Me, OpRestoreHandoff, "r0h", c.State, c.Token, func(f *File) {
		keep := f.Host
		*f = body
		f.Host = keep
	})
	if err != nil {
		return r, err
	}
	made, err := s.KeepTornAside(r)
	if err != nil {
		return r, err
	}
	return afterAside(made)(s.Write(lock, Fresh(*next), WriteOpts{MinSeq: third.Seq + 1, Resume: resume}))
}

// Describe is a one-line description of a reading for a human or a log.
func (r *Reading) Describe() string {
	if r.Condition != Readable {
		return fmt.Sprintf("not readable (%s)", r.Condition)
	}
	return fmt.Sprintf("%s(%d) layout %s, sequence %d", r.H.State, r.H.Token, r.H.Layout, r.Seq)
}
