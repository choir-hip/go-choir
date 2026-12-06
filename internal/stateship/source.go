package stateship

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const recordName = ".stateship.json"

// lstatFn and statFn are the file system's answers about a snapshot or the freeze;
// tests replace them to inject an error that is not "not found".
var (
	lstatFn = os.Lstat
	statFn  = os.Stat
)

// frozen: the host's freeze file exists. It fails closed: a freeze file that
// cannot be stat'ed for any reason but "not found" counts as a freeze.
func frozen(cfg *Config) bool {
	f, _ := freezeState(cfg)
	return f
}

// freezeState says whether the host counts as frozen and why, and tells apart the
// two reasons: unreadable is "the freeze file cannot be read" (treated as frozen).
func freezeState(cfg *Config) (isFrozen bool, why string) {
	if cfg.FreezeFile == "" {
		return false, ""
	}
	_, err := statFn(cfg.FreezeFile)
	switch {
	case err == nil:
		return true, fmt.Sprintf("the freeze file %s exists", cfg.FreezeFile)
	case errors.Is(err, fs.ErrNotExist):
		return false, ""
	default:
		return true, fmt.Sprintf("the freeze file %s cannot be read: %v; treated as frozen", cfg.FreezeFile, err)
	}
}

// freezeUnreadable: the freeze file's state could not be read (as opposed to
// existing): the case `check` reports with a status of its own.
func freezeUnreadable(cfg *Config) bool {
	if cfg.FreezeFile == "" {
		return false
	}
	_, err := statFn(cfg.FreezeFile)
	return err != nil && !errors.Is(err, fs.ErrNotExist)
}

func (c *Config) lockWait() time.Duration {
	if c.LockWait > 0 {
		return c.LockWait
	}
	return 30 * time.Second
}

// Snapshot states in the source's record.
const (
	stateInFlight  = "in_flight"
	stateConfirmed = "confirmed"
)

type snapRecord struct {
	ID      string    `json:"id"`
	UUID    string    `json:"uuid"`
	State   string    `json:"state"`
	Created time.Time `json:"created"`
	Seq     int64     `json:"seq"` // monotonic: the order of issue, never the clock
	// Pinned: never dropped by confirm, the reaper or any housekeeping, until
	// `unpin`, or until a later confirmed final pass moves the one pin (at most one
	// snapshot is pinned; the peer's confirm of a final can move it, as documented).
	Pinned bool `json:"pinned,omitempty"`
	// Final: made by the final pass of a planned switch; pinned when confirmed.
	Final bool `json:"final,omitempty"`
}

// record is the source's own memory of what it issued; an identifier not in
// it does not exist as far as any command is concerned.
type record struct {
	Version       int          `json:"version"`
	Created       time.Time    `json:"created"`
	LastConfirmed time.Time    `json:"last_confirmed"`
	NextSeq       int64        `json:"next_seq"`
	Snapshots     []snapRecord `json:"snapshots"`
}

func loadRecord(cfg *Config, now time.Time) (*record, error) {
	p := filepath.Join(cfg.SnapshotsPath, recordName)
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return &record{Version: 1, Created: now}, nil
	}
	if err != nil {
		return nil, err
	}
	var r record
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("record %s: %w", p, err)
	}
	// an identifier from the file is validated like any other: an edited
	// record cannot make a path leave the snapshots directory
	kept := r.Snapshots[:0]
	for _, s := range r.Snapshots {
		if ValidID(s.ID) && (s.State == stateInFlight || s.State == stateConfirmed) {
			kept = append(kept, s)
		}
	}
	r.Snapshots = kept
	r.repairInvariants()
	return &r, nil
}

// repairInvariants: Final && confirmed => Pinned, and at most one snapshot is
// pinned (the newest by sequence keeps it). A record that breaks them (an edit, an
// older program) is repaired on load; save refuses to write one.
func (r *record) repairInvariants() {
	newest := -1
	for i, s := range r.Snapshots {
		if s.State == stateConfirmed && s.Final && (newest < 0 || s.Seq > r.Snapshots[newest].Seq) {
			newest = i
		}
	}
	if newest >= 0 {
		keep := r.Snapshots[newest].ID
		for i := range r.Snapshots {
			if i == newest {
				continue
			}
			if r.Snapshots[i].State == stateConfirmed && (r.Snapshots[i].Final || r.Snapshots[i].Pinned) {
				// it is unpinned, so it can no longer be a final (the save check would
				// refuse every save): say so, naming both
				log.Printf("stateship: record repaired: %s is no longer the final or the pin; %s, the newest confirmed final, keeps the pin", r.Snapshots[i].ID, keep)
				r.Snapshots[i].Final = false
			}
			r.Snapshots[i].Pinned = false
		}
		r.Snapshots[newest].Pinned = true
		return
	}
	best := -1
	for i, s := range r.Snapshots {
		if s.Pinned && (best < 0 || s.Seq > r.Snapshots[best].Seq) {
			best = i
		}
	}
	for i := range r.Snapshots {
		r.Snapshots[i].Pinned = i == best
	}
}

// invariantError says what a record about to be saved breaks.
func (r *record) invariantError() error {
	pins := 0
	for _, s := range r.Snapshots {
		if s.Pinned {
			pins++
		}
		if s.Final && s.State == stateConfirmed && !s.Pinned {
			return fmt.Errorf("record invariant broken: %s is a confirmed final and is not pinned", s.ID)
		}
	}
	if pins > 1 {
		return fmt.Errorf("record invariant broken: %d snapshots are pinned, at most one may be", pins)
	}
	return nil
}

func (r *record) save(cfg *Config) error {
	if err := r.invariantError(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(cfg.SnapshotsPath, recordName), b, 0o600)
}

func (r *record) find(id string) *snapRecord {
	for i := range r.Snapshots {
		if r.Snapshots[i].ID == id {
			return &r.Snapshots[i]
		}
	}
	return nil
}

func (r *record) remove(id string) {
	out := r.Snapshots[:0]
	for _, s := range r.Snapshots {
		if s.ID != id {
			out = append(out, s)
		}
	}
	r.Snapshots = out
}

func writeFileAtomic(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	// the new name must be durable too: a record that says "complete" is the
	// only thing that makes a snapshot complete
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// fsMountProblems: no automatic defragmentation and no nodatacow on the mount
// that holds mountRef.
func fsMountProblems(d *Deps, mountRef string) []string {
	var bad []string
	if o, err := d.Sys.MountOptions(mountRef); err != nil {
		bad = append(bad, "cannot read mount options: "+err.Error())
	} else {
		for _, x := range o {
			if x == "autodefrag" || x == "nodatacow" {
				bad = append(bad, "mount option "+x)
			}
		}
	}
	return bad
}

// FSProblems are the conditions of a filesystem under which a snapshot is one
// consistent instant and a writable copy of it leaves the original alone: no
// copy-on-write turned off anywhere under root, no autodefrag or nodatacow
// mount option on the mount that holds mountRef. The replica asserts it before
// a rehearsal writes.
func FSProblems(d *Deps, root, mountRef string) []string {
	var bad []string
	if p, err := d.Sys.NoCOW(root); err != nil {
		bad = append(bad, "cannot read attributes: "+err.Error())
	} else if len(p) > 0 {
		bad = append(bad, fmt.Sprintf("%d path(s) with copy-on-write off (first: %s)", len(p), p[0]))
	}
	return append(bad, fsMountProblems(d, mountRef)...)
}

// structuralProblems are the standing conditions that are cheap and about the
// filesystem, not the files: the mount options, no nested subvolume, no mount
// under state, no quota groups, no defragment or balance timer.
func structuralProblems(ctx context.Context, cfg *Config, d *Deps) []string {
	bad := fsMountProblems(d, cfg.StatePath)
	if n, err := d.Btrfs.NestedSubvolumes(ctx, cfg.StatePath); err != nil {
		bad = append(bad, "cannot list subvolumes: "+err.Error())
	} else if len(n) > 0 {
		bad = append(bad, fmt.Sprintf("nested subvolume %s", n[0]))
	}
	if m, err := d.Sys.MountsUnder(cfg.StatePath); err != nil {
		bad = append(bad, "cannot read mounts: "+err.Error())
	} else if len(m) > 0 {
		bad = append(bad, fmt.Sprintf("mount under state: %s", m[0]))
	}
	if q, err := d.Btrfs.QuotaEnabled(ctx, cfg.StatePath); err != nil {
		bad = append(bad, "cannot read quota state: "+err.Error())
	} else if q {
		bad = append(bad, "quota groups are enabled")
	}
	if j, err := d.Sys.MaintenanceJobs(); err != nil {
		bad = append(bad, "cannot read scheduled jobs: "+err.Error())
	} else if len(j) > 0 {
		bad = append(bad, "scheduled defragment or balance job: "+j[0])
	}
	return bad
}

// snapshotProblems are the standing conditions that need a walk of the files:
// no copy-on-write turned off, and no symlink that leaves the subvolume (a
// pg_wal or tablespace link would be copied as a link, without what it points
// at). The walk is made on the read-only snapshot just taken, which is
// immutable: no file vanishes under it and live state is not scanned under a
// lock. alias is the live path, so an absolute link into the live state is
// inside, not outside.
func snapshotProblems(d *Deps, snap, alias string, allow []string) []string {
	var bad []string
	if p, err := d.Sys.NoCOW(snap); err != nil {
		bad = append(bad, "cannot read attributes: "+err.Error())
	} else if len(p) > 0 {
		bad = append(bad, fmt.Sprintf("%d path(s) with copy-on-write off (first: %s)", len(p), p[0]))
	}
	if l, err := d.Sys.EscapingSymlinks(snap, alias, allow); err != nil {
		bad = append(bad, "cannot read symlinks: "+err.Error())
	} else if len(l) > 0 {
		bad = append(bad, fmt.Sprintf("symlink leaves the subvolume: %s", l[0]))
	}
	return bad
}

// CheckStanding asserts every standing condition on the live state (each is
// true today and would break the frame silently). A send does not call it: it
// runs structuralProblems on the live filesystem and snapshotProblems on the
// snapshot it takes. This is for an operator and for the real tier.
func CheckStanding(ctx context.Context, cfg *Config, d *Deps) error {
	bad := append(structuralProblems(ctx, cfg, d), snapshotProblems(d, cfg.StatePath, cfg.StatePath, cfg.AllowStoreLinks)...)
	if len(bad) > 0 {
		return fmt.Errorf("standing condition failed: %s", strings.Join(bad, "; "))
	}
	return nil
}

func (c *Config) snapPath(id string) string { return filepath.Join(c.SnapshotsPath, id) }

const sendLockName = ".stateship.send.lock"

// sweepOrphans deletes directories in the snapshots directory that carry an
// identifier but that the record does not name (a crash between taking a
// snapshot and recording it). Under the lock, with no send running.
func sweepOrphans(ctx context.Context, cfg *Config, d *Deps, r *record) {
	ents, err := os.ReadDir(cfg.SnapshotsPath)
	if err != nil {
		return
	}
	for _, e := range ents {
		if ValidID(e.Name()) && r.find(e.Name()) == nil {
			if err := d.Btrfs.Delete(ctx, cfg.snapPath(e.Name())); err != nil {
				log.Printf("stateship: could not delete unrecorded snapshot %s: %v", e.Name(), err)
			}
		}
	}
}

// reconcile forgets records whose snapshot directory is gone (an operator
// deleted it, or a save failed after a delete): the record heals itself. Only
// "not found" means gone: any other error (EIO, EACCES, ESTALE) fails the pass
// before anything is saved or swept, so a transient stat error cannot turn into the
// deletion of a recorded snapshot.
func reconcile(cfg *Config, r *record) error {
	var kept []snapRecord // a fresh slice: the record is mutated only after every stat succeeded
	for _, s := range r.Snapshots {
		_, err := lstatFn(cfg.snapPath(s.ID))
		switch {
		case err == nil:
			kept = append(kept, s)
		case errors.Is(err, fs.ErrNotExist):
		default:
			return fmt.Errorf("cannot stat recorded snapshot %s (not treated as gone): %w", s.ID, err)
		}
	}
	r.Snapshots = kept
	return nil
}

func gone(path string) bool {
	_, err := lstatFn(path)
	return errors.Is(err, fs.ErrNotExist)
}

// protectedFinal: an in-flight final snapshot is never replaced or reaped while the
// host is frozen (the freeze exists exactly during a switch); another final pass
// replaces it, and after the freeze it is an ordinary in-flight snapshot.
func protectedFinal(cfg *Config, s snapRecord) bool {
	return s.Final && s.State == stateInFlight && frozen(cfg)
}

// confirmLocked is the ONLY place a snapshot becomes confirmed (Confirm and the
// parent path of prepareSend both call it, under the locks). A final snapshot unpins
// every other one and is pinned itself, and what is older is then dropped: the
// invariant Final && confirmed => Pinned, and at most one pin, holds after it.
func confirmLocked(ctx context.Context, cfg *Config, d *Deps, r *record, s *snapRecord, now time.Time) error {
	if s.State != stateConfirmed {
		s.State = stateConfirmed
		r.LastConfirmed = now
	}
	if s.Final {
		releasePins(r)
		s.Pinned = true
	}
	return dropOlder(ctx, cfg, d, r, s.Seq)
}

// dropSnap deletes one recorded snapshot. A snapshot that is already gone is a
// success; any other failure keeps the record and is returned.
func dropSnap(ctx context.Context, cfg *Config, d *Deps, r *record, id string) error {
	if err := d.Btrfs.Delete(ctx, cfg.snapPath(id)); err != nil && !gone(cfg.snapPath(id)) {
		return fmt.Errorf("could not release snapshot %s: %w", id, err)
	}
	r.remove(id)
	return nil
}

// dropExcept deletes every recorded snapshot except keep. The first failure
// is returned after the rest were tried. The caller holds the send lock, so
// no live send is reading any of them.
func dropExcept(ctx context.Context, cfg *Config, d *Deps, r *record, keep string, replaceFinal bool) error {
	var firstErr error
	for _, s := range append([]snapRecord(nil), r.Snapshots...) {
		if s.ID == keep || s.Pinned || (!replaceFinal && protectedFinal(cfg, s)) {
			continue
		}
		if err := dropSnap(ctx, cfg, d, r, s.ID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func readHeader(w io.Writer, h sendHeader) error {
	_, err := io.WriteString(w, h.String())
	return err
}

// idleWriter forwards to w, records the time of each completed write, and
// returns as soon as ctx ends, even if w is blocked: a peer that stopped
// reading must not hold a snapshot and a process forever.
type idleWriter struct {
	ctx  context.Context
	w    io.Writer
	base time.Time    // monotonic: a clock step cannot kill a healthy send
	last atomic.Int64 // nanoseconds since base of the last completed write
}

func (i *idleWriter) idle() time.Duration {
	return time.Since(i.base) - time.Duration(i.last.Load())
}

func (i *idleWriter) Write(p []byte) (int, error) {
	if err := i.ctx.Err(); err != nil {
		return 0, err
	}
	type res struct {
		n   int
		err error
	}
	cp := append([]byte(nil), p...)
	done := make(chan res, 1)
	go func() {
		n, err := i.w.Write(cp)
		done <- res{n, err}
	}()
	select {
	case r := <-done:
		i.last.Store(int64(time.Since(i.base)))
		return r.n, r.err
	case <-i.ctx.Done():
		return 0, i.ctx.Err()
	}
}

// Send is the source's send command. arg is the whole of SSH_ORIGINAL_COMMAND.
// One send runs at a time: the send lock is held for the whole stream, so the
// reaper and confirm never drop a snapshot or a parent a live send reads, and
// a send with no completed write for SendIdle is killed.
func Send(ctx context.Context, cfg *Config, d *Deps, arg string, out io.Writer) error {
	if err := cfg.needSource(); err != nil {
		return err
	}
	m, bare := splitMods(arg, true)
	parentArg, err := ParseSendArg(bare)
	if err != nil {
		return refuse(CodeGrammar, "%v", err)
	}
	sl, err := lockFile(filepath.Join(cfg.SnapshotsPath, sendLockName), true, cfg.lockWait())
	if err != nil {
		return lockRefusal("another send is running or has not been released", err)
	}
	defer sl.Close()
	h, snap, parentPath, err := prepareSend(ctx, cfg, d, parentArg, m)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	iw := &idleWriter{ctx: ctx, w: out, base: time.Now()}
	var idled atomic.Bool
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		idle := cfg.sendIdle()
		t := time.NewTicker(max(idle/5, time.Millisecond))
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if iw.idle() > idle {
					idled.Store(true)
					cancel()
					return
				}
			}
		}
	}()
	idleErr := func() error {
		return fmt.Errorf("btrfs send of %s: no write completed for %s; the peer stopped reading and the send was killed", h.ID, cfg.sendIdle())
	}
	if err := readHeader(iw, h); err != nil {
		if idled.Load() {
			return idleErr()
		}
		return err
	}
	var w io.Writer = iw
	if cfg.RateBytesPerSec > 0 {
		w = newRateWriter(ctx, iw, cfg.RateBytesPerSec)
	}
	cw := &countWriter{w: w}
	if err := d.Btrfs.Send(ctx, snap, parentPath, cw); err != nil {
		if idled.Load() {
			return idleErr()
		}
		return fmt.Errorf("btrfs send of %s: %w", h.ID, err)
	}
	// only a send that btrfs finished writes the trailer the replica requires
	if _, err := w.Write(makeTrailer(cw.n)); err != nil {
		if idled.Load() {
			return idleErr()
		}
		return fmt.Errorf("trailer of %s: %w", h.ID, err)
	}
	return nil
}

// prepareSend, under the lock: conditions, the record's housekeeping (which
// can free space, so it comes before the space check), the space floor, the
// new snapshot, and the record of it as in flight. The send lock is held by
// the caller, so any snapshot still recorded as in flight belongs to a send
// that is over.
func prepareSend(ctx context.Context, cfg *Config, d *Deps, parentArg string, m mods) (sendHeader, string, string, error) {
	lk, err := lockFile(filepath.Join(cfg.SnapshotsPath, lockName), true, cfg.lockWait())
	if err != nil {
		return sendHeader{}, "", "", lockRefusal("the snapshots record is locked", err)
	}
	defer lk.Close()
	now := d.now()
	if bad := structuralProblems(ctx, cfg, d); len(bad) > 0 {
		return sendHeader{}, "", "", refuse(CodeStanding, "standing condition failed: %s", strings.Join(bad, "; "))
	}
	r, err := loadRecord(cfg, now)
	if err != nil {
		return sendHeader{}, "", "", err
	}
	if err := reconcile(cfg, r); err != nil {
		return sendHeader{}, "", "", err
	}
	sweepOrphans(ctx, cfg, d, r)
	parent := "none"
	var confirmErr error
	if parentArg != "none" {
		if s := r.find(parentArg); s != nil {
			parent = parentArg
			// the replica holds it complete: it is as good as confirmed, by the same
			// helper Confirm uses, so a final whose confirm was lost is pinned too
			confirmErr = confirmLocked(ctx, cfg, d, r, s, now)
		}
	}
	// A full send from a source with no confirmed history is an explicit
	// operator act, never an automatic one: a record that was lost or never
	// confirmed anything must not start a hours-long full send by itself.
	if parent == "none" && r.LastConfirmed.IsZero() && !m.Full {
		return sendHeader{}, "", "", refuse(CodeNoHistory, "this source has no confirmed history, and a full send from it is an explicit operator act: run `pull -full` on the replica")
	}
	// At most two snapshots exist at any time (not counting pinned ones): the last confirmed and the one
	// in flight. Anything else (an abandoned in-flight pass, an older
	// confirmed one) goes before the new snapshot is taken.
	keep := parent
	if parent == "none" {
		// a full send: keep the newest confirmed one (by issue order, not clock)
		keep = ""
		var best int64 = -1
		for _, s := range r.Snapshots {
			if s.State == stateConfirmed && s.Seq > best {
				keep, best = s.ID, s.Seq
			}
		}
	}
	err2 := confirmErr
	if e := dropExcept(ctx, cfg, d, r, keep, m.Final); e != nil && err2 == nil {
		err2 = e
	}
	if saveErr := r.save(cfg); saveErr != nil && err2 == nil {
		err2 = saveErr
	}
	if err2 != nil {
		return sendHeader{}, "", "", err2
	}
	free, err := d.Sys.FreeBytes(cfg.SnapshotsPath)
	if err != nil {
		return sendHeader{}, "", "", fmt.Errorf("free space: %w", err)
	}
	if free < cfg.FloorBytes {
		return sendHeader{}, "", "", refuse(CodeSpace, "free space %d bytes is below the floor %d", free, cfg.FloorBytes)
	}
	id, err := newID(now, d.Rand)
	if err != nil {
		return sendHeader{}, "", "", err
	}
	snap := cfg.snapPath(id)
	if err := d.Btrfs.SnapshotRO(ctx, cfg.StatePath, snap); err != nil {
		return sendHeader{}, "", "", fmt.Errorf("snapshot: %w", err)
	}
	info, err := d.Btrfs.Info(ctx, snap)
	if err != nil || !info.ReadOnly || info.UUID == "" {
		_ = d.Btrfs.Delete(ctx, snap)
		return sendHeader{}, "", "", fmt.Errorf("the new snapshot is not a read-only subvolume with an identifier: %v", err)
	}
	// the file walks run on the snapshot (immutable): a failing snapshot is dropped
	if bad := snapshotProblems(d, snap, cfg.StatePath, cfg.AllowStoreLinks); len(bad) > 0 {
		msg := "standing condition failed: " + strings.Join(bad, "; ")
		if derr := d.Btrfs.Delete(ctx, snap); derr != nil && !gone(snap) {
			// the failing snapshot could not be dropped: say so (the pass fails, which alerts)
			msg += fmt.Sprintf("; AND the failing snapshot %s could not be deleted (%v); it is unrecorded and the next pass sweeps it", filepath.Base(snap), derr)
		}
		return sendHeader{}, "", "", refuse(CodeStanding, "%s", msg)
	}
	r.NextSeq++
	// Final: made by a final pass; it is pinned when it is CONFIRMED, never before
	r.Snapshots = append(r.Snapshots, snapRecord{ID: id, UUID: info.UUID, State: stateInFlight, Created: now, Seq: r.NextSeq, Final: m.Final})
	if err := r.save(cfg); err != nil {
		_ = d.Btrfs.Delete(ctx, snap)
		return sendHeader{}, "", "", err
	}
	parentPath := ""
	if parent != "none" {
		parentPath = cfg.snapPath(parent)
	}
	return sendHeader{ID: id, UUID: info.UUID, Parent: parent, Pin: m.Final}, snap, parentPath, nil
}

// Confirm is the source's confirm command: the replica has the snapshot. It
// waits for a live send to end (the send lock) before it drops anything.
func Confirm(ctx context.Context, cfg *Config, d *Deps, arg string) error {
	if err := cfg.needSource(); err != nil {
		return err
	}
	_, bare := splitMods(arg, false)
	id, err := ParseConfirmArg(bare)
	if err != nil {
		return refuse(CodeGrammar, "%v", err)
	}
	sl, err := lockFile(filepath.Join(cfg.SnapshotsPath, sendLockName), true, cfg.lockWait())
	if err != nil {
		return lockRefusal("a send is still running; nothing was dropped", err)
	}
	defer sl.Close()
	lk, err := lockFile(filepath.Join(cfg.SnapshotsPath, lockName), true, cfg.lockWait())
	if err != nil {
		return err
	}
	defer lk.Close()
	now := d.now()
	r, err := loadRecord(cfg, now)
	if err != nil {
		return err
	}
	if err := reconcile(cfg, r); err != nil {
		return err
	}
	s := r.find(id)
	if s == nil {
		return refuse(CodeUnknownID, "%s is not a snapshot this host issued", id)
	}
	// a confirm for something a newer confirmed snapshot has superseded changes nothing
	for _, o := range r.Snapshots {
		if o.State == stateConfirmed && o.Seq > s.Seq {
			return refuse(CodeSuperseded, "%s is already superseded by %s; nothing was dropped", id, o.ID)
		}
	}
	err = confirmLocked(ctx, cfg, d, r, s, now)
	if saveErr := r.save(cfg); saveErr != nil && err == nil {
		err = saveErr
	}
	return err
}

// releasePins unpins every snapshot; a confirmed one that was a final is then an
// ordinary snapshot (the switch's final is the pinned one).
func releasePins(r *record) {
	for i := range r.Snapshots {
		r.Snapshots[i].Pinned = false
		if r.Snapshots[i].State == stateConfirmed {
			r.Snapshots[i].Final = false
		}
	}
}

// dropOlder deletes the unpinned snapshots issued before seq.
func dropOlder(ctx context.Context, cfg *Config, d *Deps, r *record, seq int64) error {
	var firstErr error
	for _, s := range append([]snapRecord(nil), r.Snapshots...) {
		if s.Seq >= seq || s.Pinned {
			continue
		}
		if err := dropSnap(ctx, cfg, d, r, s.ID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Reap is the source's timer: under the lock, it drops a confirmed snapshot
// when free space nears the floor and reports a day without a confirmed pass.
// While a send runs (the send lock is held) it drops nothing. A snapshot still
// in flight with no send running belongs to a pass that died and is dropped
// last, only when space is still short; the unit fails while space stays
// short after everything droppable is gone, so a wedge is an alert, not a silence.
func Reap(ctx context.Context, cfg *Config, d *Deps) error {
	if err := cfg.needSource(); err != nil {
		return err
	}
	sl, serr := lockFile(filepath.Join(cfg.SnapshotsPath, sendLockName), true, 0)
	sendRunning := serr != nil
	if serr == nil {
		defer sl.Close()
	} else if !errors.Is(serr, ErrBusy) {
		return serr
	}
	lk, err := lockFile(filepath.Join(cfg.SnapshotsPath, lockName), true, cfg.lockWait())
	if err != nil {
		return err
	}
	defer lk.Close()
	now := d.now()
	r, err := loadRecord(cfg, now)
	if err != nil {
		return err
	}
	if err := reconcile(cfg, r); err != nil {
		return err
	}
	if !sendRunning {
		sweepOrphans(ctx, cfg, d, r)
	}
	var problems []string
	near := func() (uint64, bool, error) {
		free, err := d.Sys.FreeBytes(cfg.SnapshotsPath)
		return free, free < cfg.FloorBytes+cfg.ReapMarginBytes, err
	}
	free, isNear, err := near()
	if err != nil {
		problems = append(problems, "free space: "+err.Error())
	}
	if isNear && !sendRunning {
		dropState := func(state string) {
			for _, s := range append([]snapRecord(nil), r.Snapshots...) {
				if s.State != state || s.Pinned || protectedFinal(cfg, s) {
					continue
				}
				if err := dropSnap(ctx, cfg, d, r, s.ID); err != nil {
					problems = append(problems, err.Error())
					continue
				}
				log.Printf("stateship: free space %d is near the floor %d: dropped %s snapshot %s; the next pass is a full send", free, cfg.FloorBytes, state, s.ID)
			}
		}
		dropState(stateConfirmed)
		if _, still, _ := near(); still {
			dropState(stateInFlight)
		}
		if f2, still, _ := near(); still {
			msg := fmt.Sprintf("free space %d bytes is still below the floor %d plus margin %d with nothing left to drop: shipping is blocked until space is freed", f2, cfg.FloorBytes, cfg.ReapMarginBytes)
			for _, s := range r.Snapshots {
				if protectedFinal(cfg, s) {
					why := ""
					if _, w := freezeState(cfg); w != "" {
						why = " (" + w + ")"
					}
					msg += fmt.Sprintf("; snapshot %s is the final pass's, unconfirmed, and is kept while the host is frozen%s: while frozen it is a deliberate third snapshot, bounded to one (a second final pass replaces it; `stateship pin %s` keeps it; lift the freeze to make it ordinary)", s.ID, why, s.ID)
				}
				if s.Pinned {
					msg += fmt.Sprintf("; snapshot %s is pinned and holds space (`stateship unpin %s` when the switch it belongs to is over)", s.ID, s.ID)
				}
			}
			problems = append(problems, msg)
		}
	} else if isNear {
		problems = append(problems, fmt.Sprintf("free space %d bytes is near the floor %d while a send runs", free, cfg.FloorBytes))
	}
	since := r.LastConfirmed
	what := "since the last confirmed pass"
	if since.IsZero() {
		since, what = r.Created, "since this record began (no pass has been confirmed)"
	}
	limit := cfg.ConfirmedAlertAfter
	if limit <= 0 {
		limit = 24 * time.Hour
	}
	if age := now.Sub(since); age > limit {
		problems = append(problems, fmt.Sprintf("no confirmed pass for %s %s", age.Truncate(time.Minute), what))
	}
	if err := r.save(cfg); err != nil {
		problems = append(problems, err.Error())
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// sendHeader is the line that starts a send stream. The replica compares the
// subvolume it received with it.
type sendHeader struct {
	ID, UUID, Parent string
	Pin              bool // the snapshot is pinned on the source and is to be pinned on receipt
}

const headerMagic = "stateship-send 1"
const maxHeader = 256

func (h sendHeader) String() string {
	pin := "0"
	if h.Pin {
		pin = "1"
	}
	return fmt.Sprintf("%s id=%s uuid=%s parent=%s pin=%s\n", headerMagic, h.ID, h.UUID, h.Parent, pin)
}

// splitHeader parses the first line of s, strictly, and returns the rest.
func splitHeader(s string) (sendHeader, string, error) {
	i := strings.IndexByte(s, '\n')
	if i < 0 || i > maxHeader {
		return sendHeader{}, "", errors.New("no header line")
	}
	return parseHeaderLine(s[:i], s[i+1:])
}

func parseHeaderLine(line, rest string) (sendHeader, string, error) {
	f := strings.Split(line, " ")
	if len(f) != 6 || f[0]+" "+f[1] != headerMagic {
		return sendHeader{}, "", errors.New("header: wrong format or version")
	}
	get := func(i int, key string) string {
		if strings.HasPrefix(f[i], key+"=") {
			return f[i][len(key)+1:]
		}
		return ""
	}
	h := sendHeader{ID: get(2, "id"), UUID: get(3, "uuid"), Parent: get(4, "parent")}
	switch get(5, "pin") {
	case "0":
	case "1":
		h.Pin = true
	default:
		return sendHeader{}, "", errors.New("header: bad pin")
	}
	if !ValidID(h.ID) {
		return sendHeader{}, "", errors.New("header: bad snapshot identifier")
	}
	if h.UUID == "" || len(h.UUID) > 64 || strings.ContainsAny(h.UUID, " \t\r\n\x00/") {
		return sendHeader{}, "", errors.New("header: bad subvolume identifier")
	}
	if h.Parent != "none" && !ValidID(h.Parent) {
		return sendHeader{}, "", errors.New("header: bad parent")
	}
	return h, rest, nil
}

// readHeaderFrom reads the header line from a stream, byte-bounded.
func readHeaderFrom(r *bufio.Reader) (sendHeader, error) {
	var line []byte
	for len(line) <= maxHeader {
		b, err := r.ReadByte()
		if err != nil {
			return sendHeader{}, fmt.Errorf("header: %w", err)
		}
		if b == '\n' {
			if ref, ok := parseRefusal(string(line)); ok {
				return sendHeader{}, ref
			}
			h, _, err := parseHeaderLine(string(line), "")
			return h, err
		}
		line = append(line, b)
	}
	return sendHeader{}, errors.New("header: too long")
}

// SetPin pins or unpins a snapshot on the source (a local command of the
// switch program, never reachable through an ssh key).
func SetPin(ctx context.Context, cfg *Config, d *Deps, id string, pin bool) error {
	if err := cfg.needSource(); err != nil {
		return err
	}
	if !ValidID(id) {
		return errors.New("refused: not a snapshot identifier")
	}
	lk, err := lockFile(filepath.Join(cfg.SnapshotsPath, lockName), true, cfg.lockWait())
	if err != nil {
		return err
	}
	defer lk.Close()
	r, err := loadRecord(cfg, d.now())
	if err != nil {
		return err
	}
	if err := reconcile(cfg, r); err != nil {
		return err
	}
	s := r.find(id)
	if s == nil {
		return fmt.Errorf("refused: %s is not a snapshot this host holds", id)
	}
	if pin { // at most one snapshot is pinned: pinning moves the pin
		releasePins(r)
	} else {
		s.Final = false // an unpinned final is no longer the switch's final
	}
	s.Pinned = pin
	return r.save(cfg)
}

// lockRefusal: a lock that is held is "busy"; anything else is the plain error.
func lockRefusal(what string, err error) error {
	if errors.Is(err, ErrBusy) {
		return refuse(CodeBusy, "%s", what)
	}
	return fmt.Errorf("%s: %w", what, err)
}
