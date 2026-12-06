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
	return &r, nil
}

func (r *record) save(cfg *Config) error {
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
	return os.Rename(tmp, path)
}

// FSProblems are the conditions of a filesystem under which a snapshot is one
// consistent instant and a writable copy of it leaves the original alone: no
// copy-on-write turned off anywhere under root, no autodefrag or nodatacow
// mount option on the mount that holds mountRef. The source asserts it on
// state; the replica asserts it before a rehearsal writes.
func FSProblems(d *Deps, root, mountRef string) []string {
	var bad []string
	if p, err := d.Sys.NoCOW(root); err != nil {
		bad = append(bad, "cannot read attributes: "+err.Error())
	} else if len(p) > 0 {
		bad = append(bad, fmt.Sprintf("%d path(s) with copy-on-write off (first: %s)", len(p), p[0]))
	}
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

// CheckStanding asserts the conditions under which a snapshot of state is
// one consistent instant (each is true today and would break the frame
// silently): FSProblems, no nested subvolume, no mount, no symlink that
// leaves the subvolume (a pg_wal or tablespace link would be copied as a
// link, without what it points at), no quota groups, no defragment or
// balance job.
func CheckStanding(ctx context.Context, cfg *Config, d *Deps) error {
	bad := FSProblems(d, cfg.StatePath, cfg.StatePath)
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
	if l, err := d.Sys.EscapingSymlinks(cfg.StatePath); err != nil {
		bad = append(bad, "cannot read symlinks: "+err.Error())
	} else if len(l) > 0 {
		bad = append(bad, fmt.Sprintf("symlink leaves the subvolume: %s", l[0]))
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
// deleted it, or a save failed after a delete): the record heals itself.
func reconcile(cfg *Config, r *record) {
	kept := r.Snapshots[:0]
	for _, s := range r.Snapshots {
		if _, err := os.Lstat(cfg.snapPath(s.ID)); err == nil {
			kept = append(kept, s)
		}
	}
	r.Snapshots = kept
}

func gone(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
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
func dropExcept(ctx context.Context, cfg *Config, d *Deps, r *record, keep string) error {
	var firstErr error
	for _, s := range append([]snapRecord(nil), r.Snapshots...) {
		if s.ID == keep {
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
	last atomic.Int64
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
		i.last.Store(time.Now().UnixNano())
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
	parentArg, err := ParseSendArg(arg)
	if err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	sl, err := lockFile(filepath.Join(cfg.SnapshotsPath, sendLockName), true, cfg.lockWait())
	if err != nil {
		return fmt.Errorf("another send is running or has not been released: %w", err)
	}
	defer sl.Close()
	h, snap, parentPath, err := prepareSend(ctx, cfg, d, parentArg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	iw := &idleWriter{ctx: ctx, w: out}
	iw.last.Store(time.Now().UnixNano())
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
				if time.Since(time.Unix(0, iw.last.Load())) > idle {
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
	if err := d.Btrfs.Send(ctx, snap, parentPath, w); err != nil {
		if idled.Load() {
			return idleErr()
		}
		return fmt.Errorf("btrfs send of %s: %w", h.ID, err)
	}
	return nil
}

// prepareSend, under the lock: conditions, the record's housekeeping (which
// can free space, so it comes before the space check), the space floor, the
// new snapshot, and the record of it as in flight. The send lock is held by
// the caller, so any snapshot still recorded as in flight belongs to a send
// that is over.
func prepareSend(ctx context.Context, cfg *Config, d *Deps, parentArg string) (sendHeader, string, string, error) {
	lk, err := lockFile(filepath.Join(cfg.SnapshotsPath, lockName), true, cfg.lockWait())
	if err != nil {
		return sendHeader{}, "", "", err
	}
	defer lk.Close()
	now := d.now()
	if err := CheckStanding(ctx, cfg, d); err != nil {
		return sendHeader{}, "", "", err
	}
	r, err := loadRecord(cfg, now)
	if err != nil {
		return sendHeader{}, "", "", err
	}
	sweepOrphans(ctx, cfg, d, r)
	reconcile(cfg, r)
	parent := "none"
	if parentArg != "none" {
		if s := r.find(parentArg); s != nil {
			parent = parentArg
			// the replica holds it complete: it is as good as confirmed
			if s.State != stateConfirmed {
				s.State = stateConfirmed
				r.LastConfirmed = now
			}
		}
	}
	// At most two snapshots exist at any time: the last confirmed and the one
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
	err2 := dropExcept(ctx, cfg, d, r, keep)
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
		return sendHeader{}, "", "", fmt.Errorf("free space %d bytes is below the floor %d", free, cfg.FloorBytes)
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
	r.NextSeq++
	r.Snapshots = append(r.Snapshots, snapRecord{ID: id, UUID: info.UUID, State: stateInFlight, Created: now, Seq: r.NextSeq})
	if err := r.save(cfg); err != nil {
		_ = d.Btrfs.Delete(ctx, snap)
		return sendHeader{}, "", "", err
	}
	parentPath := ""
	if parent != "none" {
		parentPath = cfg.snapPath(parent)
	}
	return sendHeader{ID: id, UUID: info.UUID, Parent: parent}, snap, parentPath, nil
}

// Confirm is the source's confirm command: the replica has the snapshot. It
// waits for a live send to end (the send lock) before it drops anything.
func Confirm(ctx context.Context, cfg *Config, d *Deps, arg string) error {
	if err := cfg.needSource(); err != nil {
		return err
	}
	id, err := ParseConfirmArg(arg)
	if err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	sl, err := lockFile(filepath.Join(cfg.SnapshotsPath, sendLockName), true, cfg.lockWait())
	if err != nil {
		return fmt.Errorf("a send is still running; nothing was dropped: %w", err)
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
	reconcile(cfg, r)
	s := r.find(id)
	if s == nil {
		return fmt.Errorf("refused: %s is not a snapshot this host issued", id)
	}
	if s.State != stateConfirmed {
		s.State = stateConfirmed
		r.LastConfirmed = now
	}
	err = dropExcept(ctx, cfg, d, r, id)
	if saveErr := r.save(cfg); saveErr != nil && err == nil {
		err = saveErr
	}
	return err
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
	reconcile(cfg, r)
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
				if s.State != state {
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
			problems = append(problems, fmt.Sprintf("free space %d bytes is still below the floor %d plus margin %d with nothing left to drop: shipping is blocked until space is freed", f2, cfg.FloorBytes, cfg.ReapMarginBytes))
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
type sendHeader struct{ ID, UUID, Parent string }

const headerMagic = "stateship-send 1"
const maxHeader = 256

func (h sendHeader) String() string {
	return fmt.Sprintf("%s id=%s uuid=%s parent=%s\n", headerMagic, h.ID, h.UUID, h.Parent)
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
	if len(f) != 5 || f[0]+" "+f[1] != headerMagic {
		return sendHeader{}, "", errors.New("header: wrong format or version")
	}
	get := func(i int, key string) string {
		if strings.HasPrefix(f[i], key+"=") {
			return f[i][len(key)+1:]
		}
		return ""
	}
	h := sendHeader{ID: get(2, "id"), UUID: get(3, "uuid"), Parent: get(4, "parent")}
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
			h, _, err := parseHeaderLine(string(line), "")
			return h, err
		}
		line = append(line, b)
	}
	return sendHeader{}, errors.New("header: too long")
}

