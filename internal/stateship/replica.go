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

func (c *Config) staging() string  { return filepath.Join(c.ReplicaRoot, "staging") }
func (c *Config) complete() string { return filepath.Join(c.ReplicaRoot, "complete") }
func (c *Config) rehearsalDir() string {
	return filepath.Join(c.ReplicaRoot, "rehearsal")
}

func (c *Config) ensureReplicaDirs() error {
	for _, d := range []string{c.staging(), c.complete(), c.rehearsalDir()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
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
		if fi, err := os.Lstat(filepath.Join(cfg.complete(), e.ID)); err != nil || !fi.IsDir() {
			continue // recorded before the move, never moved or since deleted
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
// snapshot is recorded before it is moved in, so none is accepted.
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
	last atomic.Int64 // unix nano
}

func newProgressReader(r io.Reader) *progressReader {
	p := &progressReader{r: r}
	p.last.Store(time.Now().UnixNano())
	return p
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.n.Add(int64(n))
		p.last.Store(time.Now().UnixNano())
	}
	return n, err
}

// sweepStaging removes everything in staging: no receive in staging
// survives a pass, so nothing there is ever complete.
func sweepStaging(ctx context.Context, cfg *Config, d *Deps) error {
	ents, err := os.ReadDir(cfg.staging())
	if err != nil {
		return err
	}
	for _, e := range ents {
		p := filepath.Join(cfg.staging(), e.Name())
		if _, ierr := d.Btrfs.Info(ctx, p); ierr == nil {
			if err := d.Btrfs.Delete(ctx, p); err != nil {
				return fmt.Errorf("sweep staging: %w", err)
			}
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			return fmt.Errorf("sweep staging: %w", err)
		}
	}
	return nil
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
	streamed := false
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
			case streamed && parent != "none":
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
	if err := sweepStaging(ctx, cfg, d); err != nil {
		return err
	}
	if err := sweepUnrecorded(ctx, cfg, d); err != nil {
		return err
	}
	free, err := d.Sys.FreeBytes(cfg.ReplicaRoot)
	if err != nil {
		return fmt.Errorf("free space: %w", err)
	}
	if need := cfg.FullSendBytes + cfg.FloorBytes; free < need {
		return fmt.Errorf("free space %d bytes on the replica is below what a full send needs (%d)", free, need)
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
	if note != "" {
		log.Printf("stateship: %s", note)
	}
	_ = updateStatus(cfg, func(s *Status) { s.Note = note })

	// 2-3. the stream, into staging
	streamed = true
	hdr, err := receiveInto(ctx, cfg, d, parent)
	if err != nil {
		return err
	}
	var moveErr error
	if err := withCompleteLock(cfg, func(rec *completeRecord) (bool, error) {
		// recorded before the move: a crash between the two leaves an entry
		// with no directory (ignored) and never a directory with no entry
		rec.NextSeq++
		rec.Entries = append(rec.Entries, completeEntry{ID: hdr.ID, Seq: rec.NextSeq, UUID: hdr.UUID, At: d.now()})
		if err := saveComplete(cfg, rec); err != nil {
			return false, err
		}
		moveErr = os.Rename(filepath.Join(cfg.staging(), hdr.ID), filepath.Join(cfg.complete(), hdr.ID))
		return false, nil
	}); err != nil {
		return err
	}
	if moveErr != nil {
		return fmt.Errorf("move %s to the complete set: %w", hdr.ID, moveErr)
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
	_ = withCompleteLock(cfg, func(rec *completeRecord) (bool, error) {
		for _, id := range PruneDelete(rec.Entries, cfg.KeepFourHourly, cfg.KeepDaily) {
			if id == hdr.ID {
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
	return confirmErr
}

// receiveInto runs the remote send into staging and accepts it only if the
// receive exited zero, the sender exited zero, the subvolume is read-only
// and its received identifier is the one the sender announced.
func receiveInto(ctx context.Context, cfg *Config, d *Deps, parent string) (sendHeader, error) {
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
				if cfg.StallTimeout > 0 && time.Since(time.Unix(0, pr.last.Load())) > cfg.StallTimeout {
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
			return sendHeader{}, fmt.Errorf("stall: no bytes for %s; the transfer was killed and the partial is left in staging: %v", cfg.StallTimeout, err)
		}
		return sendHeader{}, err
	}

	br := bufio.NewReaderSize(pr, 1<<20)
	hdr, err := readHeaderFrom(br)
	if err != nil {
		return fail(err)
	}
	if hdr.Parent != "none" && hdr.Parent != parent {
		return fail(fmt.Errorf("the sender used parent %s, which is not our newest complete snapshot %s", hdr.Parent, parent))
	}
	if _, err := os.Stat(filepath.Join(cfg.complete(), hdr.ID)); err == nil {
		return fail(fmt.Errorf("snapshot %s is already in the complete set", hdr.ID))
	}
	recvErr := d.Btrfs.Receive(ctx, cfg.staging(), br)
	if recvErr != nil || stalled.Load() {
		abort()
	}
	sendErr := rc.Close()
	finish()
	if stalled.Load() {
		return sendHeader{}, fmt.Errorf("stall: no bytes for %s; the transfer was killed and the partial is left in staging (receive: %v)", cfg.StallTimeout, recvErr)
	}
	if recvErr != nil {
		return sendHeader{}, fmt.Errorf("btrfs receive failed: %w", recvErr)
	}
	if sendErr != nil {
		return sendHeader{}, fmt.Errorf("the sender failed (receive exited zero; refused): %w", sendErr)
	}
	p := filepath.Join(cfg.staging(), hdr.ID)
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
	ents, _ := os.ReadDir(cfg.staging())
	if len(ents) != 1 {
		return sendHeader{}, fmt.Errorf("staging holds %d entries after the receive, want exactly the snapshot", len(ents))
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
