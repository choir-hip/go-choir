package stateship

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func (c *Config) complete() string { return filepath.Join(c.ReplicaRoot, "complete") }
func (c *Config) rehearsalDir() string {
	return filepath.Join(c.ReplicaRoot, "rehearsal")
}

// ensureReplicaDirs makes the directories and sets their modes. The received
// snapshots (complete/) are root's alone. The rehearsal runs PostgreSQL as an
// unprivileged user on a writable copy under rehearsal/, so the path to it must
// be traversable by that user: the replica root and rehearsal/ are 0711 (others
// may pass through a name they know, never list), and the copy's own modes are
// the state's own. Nothing else of the received state is opened.
func (c *Config) ensureReplicaDirs() error {
	for _, d := range []struct {
		path string
		mode os.FileMode
	}{{c.ReplicaRoot, 0o711}, {c.complete(), 0o700}, {c.rehearsalDir(), 0o711}} {
		if err := os.MkdirAll(d.path, d.mode); err != nil {
			return err
		}
		if err := os.Chmod(d.path, d.mode); err != nil {
			return err
		}
	}
	return nil
}

// The complete set's own record: the order snapshots were received in (a
// monotonic sequence, never the clock or the name), the source's identifier of
// each, and when. The newest by sequence is the parent of the next pass, the
// one a rehearsal proves and the one a prune never takes.
type completeEntry struct {
	ID   string    `json:"id"`
	Seq  int64     `json:"seq"`
	UUID string    `json:"uuid"`
	At   time.Time `json:"at"`
	// Pinned: retention never prunes it (the final snapshot of a planned
	// switch stays until the first reverse pass is confirmed and it is unpinned)
	Pinned bool `json:"pinned,omitempty"`
}

type completeRecord struct {
	NextSeq int64           `json:"next_seq"`
	Entries []completeEntry `json:"entries"`
}

const (
	completeRecName  = "complete.json"
	completeLockName = ".complete.lock"
)

// withCompleteLock runs fn with the complete set's lock: the pass takes it to
// add and to prune, the rehearsal to choose and snapshot its target.
func withCompleteLock(cfg *Config, fn func(rec *completeRecord) (save bool, err error)) error {
	lk, err := lockFile(filepath.Join(cfg.ReplicaRoot, completeLockName), true, 10*time.Minute)
	if err != nil {
		return err
	}
	defer lk.Close()
	rec, err := loadComplete(cfg)
	if err != nil {
		return err
	}
	save, ferr := fn(rec)
	if save {
		if err := saveComplete(cfg, rec); err != nil && ferr == nil {
			ferr = err
		}
	}
	return ferr
}

func loadComplete(cfg *Config) (*completeRecord, error) {
	b, err := os.ReadFile(filepath.Join(cfg.ReplicaRoot, completeRecName))
	var rec completeRecord
	if errors.Is(err, os.ErrNotExist) {
		return &rec, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, fmt.Errorf("%s: %w", completeRecName, err)
	}
	kept := rec.Entries[:0]
	for _, e := range rec.Entries {
		if !ValidID(e.ID) {
			continue
		}
		fi, lerr := os.Lstat(filepath.Join(cfg.complete(), e.ID))
		if errors.Is(lerr, os.ErrNotExist) {
			continue // gone: only ENOENT means that
		}
		if lerr != nil {
			// anything else (a permission, an I/O error) is not "gone": a sweep that
			// believed it would delete a recorded snapshot
			return nil, fmt.Errorf("cannot stat %s in the complete set: %w", e.ID, lerr)
		}
		if !fi.IsDir() {
			continue
		}
		kept = append(kept, e)
	}
	rec.Entries = kept
	sort.Slice(rec.Entries, func(i, j int) bool { return rec.Entries[i].Seq < rec.Entries[j].Seq })
	return &rec, nil
}

func saveComplete(cfg *Config, rec *completeRecord) error {
	b, err := json.MarshalIndent(rec, "", " ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(cfg.ReplicaRoot, completeRecName), b, 0o600)
}

// listComplete returns the complete set, oldest received first.
func listComplete(cfg *Config) ([]completeEntry, error) {
	rec, err := loadComplete(cfg)
	if err != nil {
		return nil, err
	}
	return rec.Entries, nil
}

// sweepUnrecorded removes directories in complete/ that no entry names: a
// snapshot is complete only when the record names it (written after the accept
// rule), so anything else is an incomplete receive and is never a parent, a
// rehearsal target or part of the retention.
func sweepUnrecorded(ctx context.Context, cfg *Config, d *Deps) error {
	return withCompleteLock(cfg, func(rec *completeRecord) (bool, error) {
		named := map[string]bool{}
		for _, e := range rec.Entries {
			named[e.ID] = true
		}
		ents, err := os.ReadDir(cfg.complete())
		if err != nil {
			return false, err
		}
		for _, e := range ents {
			if !named[e.Name()] {
				p := filepath.Join(cfg.complete(), e.Name())
				if err := d.Btrfs.Delete(ctx, p); err != nil {
					if rerr := os.RemoveAll(p); rerr != nil {
						return false, fmt.Errorf("sweep complete: %w", err)
					}
				}
			}
		}
		return true, nil
	})
}

// progressReader counts what passes and remembers when it last did.
type progressReader struct {
	r    io.Reader
	n    atomic.Int64
	base time.Time    // monotonic: a clock step cannot make a healthy transfer look stalled
	last atomic.Int64 // nanoseconds since base of the last byte
}

func newProgressReader(r io.Reader) *progressReader {
	return &progressReader{r: r, base: time.Now()}
}

// idle is how long since the last byte, on the monotonic clock.
func (p *progressReader) idle() time.Duration {
	return time.Since(p.base) - time.Duration(p.last.Load())
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.n.Add(int64(n))
		p.last.Store(int64(time.Since(p.base)))
	}
	return n, err
}

// parentFailLimit identical failures on one parent make the next pass a full
// send (loudly).
const parentFailLimit = 3

// Pull is one pass of the replica.
func Pull(ctx context.Context, cfg *Config, d *Deps) (err error) {
	if err := cfg.needReplica(); err != nil {
		return err
	}
	if err := cfg.ensureReplicaDirs(); err != nil {
		return err
	}
	lk, err := lockFile(filepath.Join(cfg.ReplicaRoot, lockName), true, 0)
	if err != nil {
		return err
	}
	defer lk.Close()

	start := d.now()
	if serr := updateStatus(cfg, func(s *Status) {
		s.InProgressSince, s.LastProgress, s.BytesSoFar, s.LastError = start, start, 0, ""
		if s.FirstPass.IsZero() {
			s.FirstPass = start
		}
	}); serr != nil {
		return serr
	}
	parent := "none"
	headerOK := false // a valid header for this parent arrived: only then can a failure be the parent's
	defer func() {
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if serr := updateStatus(cfg, func(s *Status) {
			s.InProgressSince = time.Time{}
			s.LastError = msg
			switch {
			case err == nil:
				s.ParentFailID, s.ParentFailCount = "", 0
			case headerOK && parent != "none" && !isRefusal(err):
				if s.ParentFailID == parent {
					s.ParentFailCount++
				} else {
					s.ParentFailID, s.ParentFailCount = parent, 1
				}
			}
		}); serr != nil && err == nil {
			err = serr
		}
	}()

	// 1. sweep, space, newest
	if err := sweepUnrecorded(ctx, cfg, d); err != nil {
		return err
	}
	// retention first: a replica short of space must be able to free what its own
	// rules allow before it is refused (never the newest, never a pin)
	if perr := pruneComplete(ctx, cfg, d, ""); perr != nil {
		log.Printf("stateship: retention could not run: %v", perr)
	}
	entries, err := listComplete(cfg)
	if err != nil {
		return err
	}
	note := ""
	if len(entries) > 0 {
		newest := entries[len(entries)-1]
		parent = newest.ID
		// the parent must still be what the source sent: a copy that lost its
		// received identifier (restored by a plain copy) cannot be a parent
		if info, ierr := d.Btrfs.Info(ctx, filepath.Join(cfg.complete(), newest.ID)); ierr != nil || info.ReceivedUUID != newest.UUID {
			note = fmt.Sprintf("the newest complete snapshot %s no longer carries the identifier the source sent; this pass is a full send", newest.ID)
			parent = "none"
		}
		var failID string
		var failN int
		if st, serr := LoadStatus(filepath.Join(cfg.ReplicaRoot, statusName)); serr == nil {
			failID, failN = st.ParentFailID, st.ParentFailCount
		}
		if parent != "none" && failID == parent && failN >= parentFailLimit {
			note = fmt.Sprintf("%d passes in a row failed on parent %s; this pass is a full send", failN, parent)
			parent = "none"
		}
	}
	// an incremental pass needs the floor; only a full send needs room for the whole state
	free, err := d.Sys.FreeBytes(cfg.ReplicaRoot)
	if err != nil {
		return fmt.Errorf("free space: %w", err)
	}
	need, what := cfg.FloorBytes, "the floor"
	if parent == "none" {
		need, what = cfg.FullSendBytes+cfg.FloorBytes, "a full send (the state's size plus the floor)"
	}
	if free < need {
		pinned := ""
		for _, e := range entries {
			if e.Pinned {
				pinned += " " + e.ID
			}
		}
		return fmt.Errorf("free space %d bytes on the replica is below %s (%d); retention already keeps only what it must (%d complete snapshots; pinned:%s): free space on the filesystem, lower keepFourHourly/keepDaily, or unpin a snapshot whose switch is over", free, what, need, len(entries), strings.TrimSpace(" "+pinned))
	}
	if note != "" {
		log.Printf("stateship: %s", note)
	}
	_ = updateStatus(cfg, func(s *Status) { s.Note = note })

	// 2-3. the stream, received directly into the one snapshots directory under its final name
	// (a received subvolume is read-only and btrfs refuses to rename it into another
	// directory); it is complete only when the record names it, which happens after
	// the accept rule below has passed
	hdr, err := receiveInto(ctx, cfg, d, parent, &headerOK)
	if err != nil {
		return err
	}
	headerOK = false // accepted: a failed confirm or manifest after this is not the parent's failure
	if err := withCompleteLock(cfg, func(rec *completeRecord) (bool, error) {
		rec.NextSeq++
		if hdr.Pin { // at most one final pin: a new one replaces the previous
			for i := range rec.Entries {
				rec.Entries[i].Pinned = false
			}
		}
		rec.Entries = append(rec.Entries, completeEntry{ID: hdr.ID, Seq: rec.NextSeq, UUID: hdr.UUID, At: d.now(), Pinned: hdr.Pin})
		return true, nil // saved durably (fsync of file and directory) before the pass goes on
	}); err != nil {
		return fmt.Errorf("record %s as complete: %w", hdr.ID, err)
	}
	done := d.now()
	_ = updateStatus(cfg, func(s *Status) { s.LastCompleteID, s.LastCompleteTime = hdr.ID, done })

	// 4. confirm; a failure is loud but the snapshot stays, and the next pass
	// names it as the parent, which the source takes as confirmation.
	var confirmErr error
	if err := d.Remote.Confirm(ctx, hdr.ID); err != nil {
		confirmErr = fmt.Errorf("confirm %s: %w", hdr.ID, err)
	}

	// 5. the key manifest, then the prune
	manifestCheck(ctx, cfg, d, hdr.ID)
	if perr := pruneComplete(ctx, cfg, d, hdr.ID); perr != nil {
		_ = updateStatus(cfg, func(s *Status) { s.Note = "retention could not run: " + perr.Error() })
		log.Printf("stateship: retention could not run: %v", perr)
	}
	return confirmErr
}

// receiveInto runs the remote send into the snapshots directory and accepts it only if the
// receive exited zero, the sender exited zero, the subvolume is read-only
// and its received identifier is the one the sender announced.
func receiveInto(ctx context.Context, cfg *Config, d *Deps, parent string, headerOK *bool) (sendHeader, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rc, err := d.Remote.Send(ctx, parent)
	if err != nil {
		return sendHeader{}, fmt.Errorf("start remote send: %w", err)
	}
	pr := newProgressReader(rc)
	var stalled atomic.Bool
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { // the stall detector: no bytes for StallTimeout kills the transfer; no wall-clock limit
		defer wg.Done()
		tick := cfg.StallTimeout / 5
		if tick < time.Millisecond {
			tick = time.Millisecond
		}
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if cfg.StallTimeout > 0 && pr.idle() > cfg.StallTimeout {
					stalled.Store(true)
					cancel()
					return
				}
			}
		}
	}()
	go func() { // the status: bytes so far
		defer wg.Done()
		every := cfg.StatusEvery
		if every <= 0 {
			every = 5 * time.Second
		}
		t := time.NewTicker(every)
		defer t.Stop()
		var lastN int64 = -1
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				n := pr.n.Load()
				if n == lastN {
					continue
				}
				lastN = n
				at := d.now()
				_ = updateStatus(cfg, func(s *Status) { s.BytesSoFar, s.LastProgress = n, at })
			}
		}
	}()
	finish := func() {
		close(stop)
		wg.Wait()
		n := pr.n.Load()
		at := d.now()
		_ = updateStatus(cfg, func(s *Status) { s.BytesSoFar, s.LastProgress = n, at })
	}
	abort := func() {
		if a, ok := rc.(interface{ Abort() }); ok {
			a.Abort()
		}
	}
	fail := func(err error) (sendHeader, error) {
		abort()
		_ = rc.Close()
		finish()
		if stalled.Load() {
			return sendHeader{}, fmt.Errorf("stall: no bytes for %s; the transfer was killed and the partial is left unrecorded in complete/ and is swept by the next pass: %v", cfg.StallTimeout, err)
		}
		return sendHeader{}, err
	}

	br := bufio.NewReaderSize(pr, 1<<20)
	hdr, err := readHeaderFrom(br)
	if err != nil {
		// no header: the sender most likely refused (its reason is on its stderr,
		// which Close returns); let it end by itself before reading the reason
		cerr := rc.Close()
		finish()
		var ref *Refusal
		if errors.As(err, &ref) {
			return sendHeader{}, ref // the source said no, in-band, with a code
		}
		if stalled.Load() {
			return sendHeader{}, fmt.Errorf("stall: no bytes for %s: %v", cfg.StallTimeout, err)
		}
		if cerr != nil {
			return sendHeader{}, fmt.Errorf("%w (the source said: %v)", err, cerr)
		}
		return sendHeader{}, err
	}
	if hdr.Parent != "none" && hdr.Parent != parent {
		return fail(fmt.Errorf("the sender used parent %s, which is not our newest complete snapshot %s", hdr.Parent, parent))
	}
	*headerOK = hdr.Parent == parent // a failure from here on is that parent's
	if err := placeTaken(cfg, hdr.ID); err != nil {
		return fail(err)
	}
	tr := newTrailerReader(br)
	recvErr := d.Btrfs.Receive(ctx, cfg.complete(), tr)
	// receive returns at the stream's END command, before the end of the pipe: the
	// trailer is read (bounded) BEFORE the stream is closed, or closing discards it
	var verr error
	if recvErr == nil && !stalled.Load() {
		verr = verifyWithin(tr, drainGrace, abort)
	}
	if recvErr != nil || stalled.Load() || verr != nil {
		abort()
	}
	sendErr := rc.Close()
	finish()
	if stalled.Load() {
		return sendHeader{}, fmt.Errorf("stall: no bytes for %s; the transfer was killed and the partial is left unrecorded in complete/ and is swept by the next pass (receive: %v)", cfg.StallTimeout, recvErr)
	}
	if recvErr != nil {
		return sendHeader{}, fmt.Errorf("btrfs receive failed: %w", recvErr)
	}
	if verr != nil {
		return sendHeader{}, verr
	}
	if sendErr != nil {
		return sendHeader{}, fmt.Errorf("the sender failed (receive exited zero; refused): %w", sendErr)
	}
	// receive's own exit status is not enough: the stream must end with the
	// sender's trailer, and its byte count must be what receive was given
	if verr != nil {
		return sendHeader{}, verr
	}
	p := filepath.Join(cfg.complete(), hdr.ID)
	info, err := d.Btrfs.Info(ctx, p)
	if err != nil {
		return sendHeader{}, fmt.Errorf("received subvolume %s: %w", hdr.ID, err)
	}
	if !info.ReadOnly {
		return sendHeader{}, fmt.Errorf("received subvolume %s is not read-only; refused", hdr.ID)
	}
	if info.ReceivedUUID == "" || info.ReceivedUUID != hdr.UUID {
		return sendHeader{}, fmt.Errorf("received identifier of %s does not match the one the sender announced; refused", hdr.ID)
	}
	// nothing but this snapshot arrived unrecorded
	set, lerr := loadComplete(cfg)
	if lerr != nil {
		return sendHeader{}, lerr
	}
	named := map[string]bool{}
	for _, e := range set.Entries {
		named[e.ID] = true
	}
	ents, derr := os.ReadDir(cfg.complete())
	if derr != nil {
		return sendHeader{}, fmt.Errorf("cannot read the snapshots directory after the receive: %w", derr)
	}
	for _, e := range ents {
		if !named[e.Name()] && e.Name() != hdr.ID {
			return sendHeader{}, fmt.Errorf("an unexpected entry %s arrived in the snapshots directory with %s; refused", e.Name(), hdr.ID)
		}
	}
	return hdr, nil
}

func manifestCheck(ctx context.Context, cfg *Config, d *Deps, id string) {
	res := ManifestResult{SnapshotID: id, At: d.now()}
	remote, err := d.Remote.Manifest(ctx)
	var local string
	if err == nil {
		local, err = BuildManifest(cfg.KeyDirs)
	}
	switch {
	case err != nil:
		res.Result, res.Error = "error", err.Error()
	default:
		if diffs := CompareManifests(string(remote), local); len(diffs) > 0 {
			res.Result, res.Differences = "mismatch", diffs
		} else {
			res.Result = "ok"
		}
	}
	_ = updateStatus(cfg, func(s *Status) { s.Manifest = res })
}

// Check is the readings: it fails, with every reason, while something needs a
// person. A unit that runs it fails with it, and the host alerts mail a
// failed unit. A send in progress is judged by its progress, never its age,
// but only while the pass lock is actually held (a killed pass leaves the
// in-progress mark behind), and nothing may go unanswered for longer than
// MaxSendDuration however the passes die.
func Check(cfg *Config, d *Deps) error {
	st, err := LoadStatus(filepath.Join(cfg.ReplicaRoot, statusName))
	if err != nil {
		return fmt.Errorf("no status: no pass has run (%v)", err)
	}
	now := d.now()
	var bad []string
	active := false
	if !st.InProgressSince.IsZero() {
		if l, lerr := lockFile(filepath.Join(cfg.ReplicaRoot, lockName), true, 0); lerr == nil {
			l.Close() // nobody holds it: the mark is a dead pass's
			bad = append(bad, fmt.Sprintf("a pass marked in progress since %s is not running (it was killed)", st.InProgressSince.Format(time.RFC3339)))
		} else {
			active = true
		}
	}
	if active {
		limit := orDur(cfg.NoProgressAlert, 30*time.Minute)
		if idle := now.Sub(st.LastProgress); idle > limit {
			bad = append(bad, fmt.Sprintf("a send in progress since %s has made no progress for %s", st.InProgressSince.Format(time.RFC3339), idle.Truncate(time.Second)))
		}
		if dur := now.Sub(st.InProgressSince); dur > cfg.maxSend() {
			bad = append(bad, fmt.Sprintf("a send has been in progress for %s, longer than %s", dur.Truncate(time.Minute), cfg.maxSend()))
		}
	} else {
		stale := orDur(cfg.StaleAfter, 45*time.Minute)
		switch {
		case st.LastCompleteID == "":
			bad = append(bad, "no complete snapshot yet and no send in progress")
		case now.Sub(st.LastCompleteTime) > stale:
			bad = append(bad, fmt.Sprintf("the newest complete snapshot %s is older than %s (%s)", st.LastCompleteID, stale, now.Sub(st.LastCompleteTime).Truncate(time.Minute)))
		}
	}
	ref, what := st.LastCompleteTime, "complete snapshot"
	if ref.IsZero() {
		ref, what = st.FirstPass, "complete snapshot since the first pass"
	}
	if !ref.IsZero() && now.Sub(ref) > cfg.maxSend() {
		bad = append(bad, fmt.Sprintf("no %s for %s (more than %s), however the passes ended", what, now.Sub(ref).Truncate(time.Minute), cfg.maxSend()))
	}
	if m := st.Manifest; m.Result == "mismatch" || m.Result == "error" {
		bad = append(bad, fmt.Sprintf("key manifest %s (%d differences) at %s", m.Result, len(m.Differences), m.SnapshotID))
	}
	switch r := st.Rehearsal; {
	case r == nil:
		if !st.FirstPass.IsZero() && now.Sub(st.FirstPass) > cfg.rehearsalMaxAge() {
			bad = append(bad, fmt.Sprintf("no rehearsal has completed in the %s since the first pass", now.Sub(st.FirstPass).Truncate(time.Minute)))
		}
	case r.Result != "pass":
		bad = append(bad, fmt.Sprintf("rehearsal of %s did not pass (%s)", r.SnapshotID, r.Result))
	case now.Sub(r.Finished) > cfg.rehearsalMaxAge():
		bad = append(bad, fmt.Sprintf("the last rehearsal finished %s ago, more than %s", now.Sub(r.Finished).Truncate(time.Minute), cfg.rehearsalMaxAge()))
	}
	if len(bad) > 0 {
		return errors.New(strings.Join(bad, "; "))
	}
	return nil
}

// SetCompletePin pins or unpins a complete snapshot on the replica.
func SetCompletePin(cfg *Config, id string, pin bool) error {
	if err := cfg.needReplica(); err != nil {
		return err
	}
	if !ValidID(id) {
		return errors.New("refused: not a snapshot identifier")
	}
	return withCompleteLock(cfg, func(rec *completeRecord) (bool, error) {
		for i := range rec.Entries {
			if rec.Entries[i].ID == id {
				rec.Entries[i].Pinned = pin
				return true, nil
			}
		}
		return false, fmt.Errorf("refused: %s is not in the complete set", id)
	})
}

func isRefusal(err error) bool {
	var ref *Refusal
	return errors.As(err, &ref)
}

// pruneComplete deletes what retention allows, under the complete set's lock:
// never the newest, never a pin, never keep (the snapshot just received).
func pruneComplete(ctx context.Context, cfg *Config, d *Deps, keep string) error {
	return withCompleteLock(cfg, func(rec *completeRecord) (bool, error) {
		for _, id := range safePrune(rec.Entries, PruneDelete(rec.Entries, cfg.KeepFourHourly, cfg.KeepDaily)) {
			if id == keep {
				continue
			}
			if err := d.Btrfs.Delete(ctx, filepath.Join(cfg.complete(), id)); err != nil {
				log.Printf("stateship: prune %s: %v", id, err)
				continue
			}
			kept := rec.Entries[:0]
			for _, e := range rec.Entries {
				if e.ID != id {
					kept = append(kept, e)
				}
			}
			rec.Entries = kept
		}
		return true, nil
	})
}

// safePrune asserts, where the deleting happens, what retention promises: the
// newest by receipt sequence and every pin are never in the list.
func safePrune(entries []completeEntry, ids []string) []string {
	protect := map[string]bool{}
	var newest *completeEntry
	for i := range entries {
		if entries[i].Pinned {
			protect[entries[i].ID] = true
		}
		if newest == nil || entries[i].Seq > newest.Seq {
			newest = &entries[i]
		}
	}
	if newest != nil {
		protect[newest.ID] = true
	}
	var out []string
	for _, id := range ids {
		if protect[id] {
			log.Printf("stateship: INVARIANT: retention chose %s, the newest or a pin; not deleted", id)
			continue
		}
		out = append(out, id)
	}
	return out
}

// drainGrace bounds the wait for the end of the stream (and the trailer) once
// btrfs receive has returned: it stops at its END command, before ssh has
// necessarily delivered the rest.
var drainGrace = 15 * time.Second

// abortWait bounds the wait for a transport to stop after it was aborted.
var abortWait = 5 * time.Second

// verifyWithin checks the trailer, bounded: a stream that does not end within
// grace is aborted and refused.
func verifyWithin(tr *trailerReader, grace time.Duration, abort func()) error {
	done := make(chan error, 1)
	go func() { done <- tr.verify() }()
	select {
	case err := <-done:
		return err
	case <-time.After(grace):
		abort()
		select {
		case err := <-done:
			return fmt.Errorf("the stream did not end within %s after btrfs receive returned (%v); refused", grace, err)
		case <-time.After(abortWait): // the transport did not honour the abort
			return fmt.Errorf("the stream did not end within %s after btrfs receive returned, and did not stop when aborted; refused", grace)
		}
	}
}

// placeTaken: the snapshot's place in complete/ is occupied, or cannot be read.
// Lstat, so a dangling symlink at the name counts as occupied.
func placeTaken(cfg *Config, id string) error {
	_, err := lstatFn(filepath.Join(cfg.complete(), id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil {
		return fmt.Errorf("snapshot %s is already in the complete set (or something else is at its name)", id)
	}
	return fmt.Errorf("the place of snapshot %s cannot be read: %v", id, err)
}
