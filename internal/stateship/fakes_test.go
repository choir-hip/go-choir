package stateship

// FAILURE LIST (written before the code; each test below names the failure).
//
// source:   F1 a parent the source no longer holds is a full send
//           F2 confirm of an unknown id, a path, a metacharacter or a traversal is refused
//           F3 the reaper never deletes the in-flight snapshot and takes the lock
//           F4 after any sequence of passes at most two snapshots exist on the source
//           F5 each standing condition failing fails the pass before a snapshot
//           F6 the free-space floor refuses a send; the reaper drops a confirmed one
//           F7 argument grammar: empty, too long, path, metacharacters, traversal, extra words
//           F8 the manifest refuses a symlink, prints no content, compares numbers
//           F9 no confirmed pass for a day is reported
// replica:  R1 an interrupted receive leaves an unrecorded partial in complete/, swept next pass, never joins the set
//           R2 sender exits zero but receive fails: nothing joins, no confirm
//           R3 received identifier differs from the announced one: nothing joins
//           R4 a received subvolume that is not read-only is refused
//           R5 free space for a full send is checked on the replica
//           R6 prune keeps six four-hourly and three daily and never the newest
//           R7 a stall kills the transfer and leaves the partial detectable
//           R8 the status file says what the spec says
//           R9 rehearsal records its result with the snapshot id and cleans up on failure
//           R10 the reference check: missing, wrong size, unnamed

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// fakeBtrfs works on real directories; a snapshot is a directory plus a
// registry entry. No real btrfs ran in these tests.
type fakeBtrfs struct {
	mu          sync.Mutex
	info        map[string]SubvolInfo
	n           int
	deleteErr   map[string]error
	sendErr     error
	recvErr     error
	recvPartial bool   // receive creates the subvolume then fails
	recvUUID    string // when set, the received uuid reported
	recvRW      bool   // received subvolume is writable
	nested      []string
	quota       bool
	sendBlock   chan struct{} // when non-nil, Send blocks before writing
	sent        []sentCall
	deleted     []string
	stopAtEnd   bool           // receive returns when it has the payload, as btrfs receive does at END, without reading to EOF
	sending     map[string]int // snapshots a live send reads (itself and its parent)
	renames     []string
}

type sentCall struct{ snap, parent string }

func newFakeBtrfs() *fakeBtrfs {
	return &fakeBtrfs{info: map[string]SubvolInfo{}, deleteErr: map[string]error{}, sending: map[string]int{}}
}

func (b *fakeBtrfs) SnapshotRO(ctx context.Context, src, dst string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n++
	if err := os.Mkdir(dst, 0o755); err != nil {
		return err
	}
	b.info[dst] = SubvolInfo{UUID: fmt.Sprintf("uuid-%d", b.n), ReadOnly: true}
	return nil
}
func (b *fakeBtrfs) SnapshotRW(ctx context.Context, src, dst string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n++
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	// a writable copy of the tree, enough for the rehearsal's fixtures
	if err := copyTree(src, dst); err != nil {
		return err
	}
	b.info[dst] = SubvolInfo{UUID: fmt.Sprintf("uuid-%d", b.n), ReadOnly: false}
	return nil
}
func (b *fakeBtrfs) Delete(ctx context.Context, path string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.deleteErr[path]; err != nil {
		return err
	}
	b.deleted = append(b.deleted, path)
	delete(b.info, path)
	return os.RemoveAll(path)
}
func (b *fakeBtrfs) Send(ctx context.Context, snap, parent string, w io.Writer) error {
	b.mu.Lock()
	b.sent = append(b.sent, sentCall{filepath.Base(snap), filepath.Base(parent)})
	b.sending[snap]++
	if parent != "" {
		b.sending[parent]++
	}
	defer func() {
		b.mu.Lock()
		b.sending[snap]--
		if parent != "" {
			b.sending[parent]--
		}
		b.mu.Unlock()
	}()
	// observed on real btrfs (6.18, 2026-12-06): deleting the parent of a live
	// send SUCCEEDS, and the send then fails with an empty stream. The program
	// must not rely on a refusal: it never deletes what a send reads by its own lock.
	gone := func() bool {
		if _, e := os.Stat(snap); e != nil {
			return true
		}
		if parent != "" {
			if _, e := os.Stat(parent); e != nil {
				return true
			}
		}
		return false
	}
	err, block := b.sendErr, b.sendBlock
	uuid := b.info[snap].UUID
	b.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if gone() {
		return errors.New("btrfs send: the snapshot or its parent is gone")
	}
	if _, werr := fmt.Fprintf(w, "STREAM|%s|%s|%s|", filepath.Base(snap), filepath.Base(parent), uuid); werr != nil {
		return werr
	}
	if _, werr := w.Write([]byte(strings.Repeat("x", 1000))); werr != nil {
		return werr
	}
	return err
}
func (b *fakeBtrfs) Receive(ctx context.Context, dir string, r io.Reader) error {
	var data []byte
	var err error
	if b.stopAtEnd {
		// "STREAM|name|parent|uuid|" and 1000 bytes of payload: the END of this fake stream
		br := bufio.NewReader(r)
		var head []byte
		for bars := 0; bars < 4 && err == nil; {
			var c byte
			if c, err = br.ReadByte(); err == nil {
				head = append(head, c)
				if c == '|' {
					bars++
				}
			}
		}
		if err == nil {
			body := make([]byte, 1000)
			_, err = io.ReadFull(br, body)
			data = append(head, body...)
		} else {
			data = head
		}
	} else {
		data, err = io.ReadAll(r)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil && !b.recvPartial {
		return err
	}
	parts := strings.SplitN(string(data), "|", 5)
	if len(parts) < 5 || parts[0] != "STREAM" {
		return errors.New("fake receive: not a stream")
	}
	if b.recvPartial {
		_ = os.Mkdir(filepath.Join(dir, parts[1]), 0o755)
		// as real btrfs leaves it (run 5): writable, no received identifier
		b.info[filepath.Join(dir, parts[1])] = SubvolInfo{UUID: "partial-" + parts[1], ReadOnly: false}
		return errors.New("fake receive: interrupted")
	}
	if b.recvErr != nil {
		return b.recvErr
	}
	p := filepath.Join(dir, parts[1])
	if err := os.Mkdir(p, 0o755); err != nil {
		return err
	}
	ru := parts[3]
	if b.recvUUID != "" {
		ru = b.recvUUID
	}
	b.info[p] = SubvolInfo{UUID: fmt.Sprintf("local-%s", parts[1]), ReceivedUUID: ru, ReadOnly: !b.recvRW}
	return nil
}
func (b *fakeBtrfs) Info(ctx context.Context, path string) (SubvolInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i, ok := b.info[path]
	if !ok {
		return SubvolInfo{}, errors.New("not a subvolume: " + path)
	}
	return i, nil
}
func (b *fakeBtrfs) NestedSubvolumes(ctx context.Context, path string) ([]string, error) {
	return b.nested, nil
}
func (b *fakeBtrfs) QuotaEnabled(ctx context.Context, path string) (bool, error) {
	return b.quota, nil
}

// Rename is what btrfs allows: moving a read-only subvolume into a different
// directory is refused with EROFS (vfs_rename must change the subvolume
// directory's '..' and asks inode_permission(source, MAY_WRITE), which
// btrfs_permission refuses on a read-only subvolume).
func (b *fakeBtrfs) Rename(old, new string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i, ok := b.info[old]; ok && i.ReadOnly && filepath.Dir(old) != filepath.Dir(new) {
		b.renames = append(b.renames, old+" -> "+new+": EROFS")
		return &os.LinkError{Op: "rename", Old: old, New: new, Err: syscall.EROFS}
	}
	if err := os.Rename(old, new); err != nil {
		return err
	}
	if i, ok := b.info[old]; ok {
		delete(b.info, old)
		b.info[new] = i
	}
	return nil
}

func copyTree(src, dst string) error {
	return filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		t := filepath.Join(dst, rel)
		if fi.IsDir() {
			return os.MkdirAll(t, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(t, b, 0o644)
	})
}

type fakeSys struct {
	free        map[string]uint64 // by path prefix; default 1<<60
	freeFn      func(path string) uint64
	opts        []string
	mounts      []string
	nocow       []string
	maintenance []string
	escaping    []string
	noCOWRoots  []string
	escRoots    [][2]string
}

func (s *fakeSys) FreeBytes(path string) (uint64, error) {
	if s.freeFn != nil {
		return s.freeFn(path), nil
	}
	best, bestLen := uint64(1<<60), -1
	for p, v := range s.free {
		if strings.HasPrefix(path, p) && len(p) > bestLen {
			best, bestLen = v, len(p)
		}
	}
	return best, nil
}
func (s *fakeSys) MountOptions(path string) ([]string, error) {
	return s.opts, nil
}
func (s *fakeSys) MountsUnder(path string) ([]string, error) { return s.mounts, nil }
func (s *fakeSys) NoCOW(root string) ([]string, error) {
	s.noCOWRoots = append(s.noCOWRoots, root)
	return s.nocow, nil
}
func (s *fakeSys) MaintenanceJobs() ([]string, error) { return s.maintenance, nil }
func (s *fakeSys) EscapingSymlinks(root, alias string, allow []string) ([]string, error) {
	s.escRoots = append(s.escRoots, [2]string{root, alias})
	return s.escaping, nil
}

type fakeSQLite struct {
	result map[string]string // base name -> result; default ok
	seen   []string
}

func (f *fakeSQLite) Integrity(ctx context.Context, path string) (string, error) {
	f.seen = append(f.seen, filepath.Base(path))
	if r, ok := f.result[filepath.Base(path)]; ok {
		return r, nil
	}
	return "ok", nil
}

// fakePG records its life; its answers are set by the test.
type fakePG struct {
	startErr    error
	readyErr    error
	structure   string
	structErr   error
	slow        bool
	queries     map[string][]string // by database + "|" + a marker word in the query
	started     int
	stopped     int
	dataDirs    []string
	sawPID      []bool
	sweeps      int
	beforeStart func(dir string)
	sweepErr    error
}

type fakePGInst struct{ p *fakePG }

func (p *fakePG) Sweep(ctx context.Context) error { p.sweeps++; return p.sweepErr }

func (p *fakePG) Start(ctx context.Context, dataDir string, port int) (PGInstance, error) {
	if _, err := os.Stat(filepath.Join(dataDir, "postmaster.pid")); err == nil {
		p.sawPID = append(p.sawPID, true)
	} else {
		p.sawPID = append(p.sawPID, false)
	}
	p.dataDirs = append(p.dataDirs, dataDir)
	if p.beforeStart != nil {
		p.beforeStart(dataDir)
	}
	if p.startErr != nil {
		return nil, p.startErr
	}
	p.started++
	return &fakePGInst{p}, nil
}
func (i *fakePGInst) WaitReady(ctx context.Context) error { return i.p.readyErr }
func (i *fakePGInst) Query(ctx context.Context, db, sql string) ([]string, error) {
	for k, v := range i.p.queries {
		parts := strings.SplitN(k, "|", 2)
		if parts[0] == db && strings.Contains(sql, parts[1]) {
			return v, nil
		}
	}
	return nil, nil
}
func (i *fakePGInst) Structure(ctx context.Context) (string, error) {
	if i.p.slow {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return i.p.structure, i.p.structErr
}
func (i *fakePGInst) Stop(ctx context.Context) error { i.p.stopped++; return nil }

// fakeRemote is the real source code behind a pipe: the tests of the replica
// exercise the sender's own refusals and records.
type fakeRemote struct {
	cfg  *Config
	d    *Deps
	mu   sync.Mutex
	hook func(r io.Reader) io.Reader // wraps the stream the replica sees
	// failConfirm makes confirm fail
	failConfirm bool
	manifestErr error
	calls       []string
	m           mods          // the replica's modes (final, full) as words before the argument
	lateTrailer time.Duration // the trailer reaches the replica this long after the rest
	failSend    error         // the transport fails before any header (a tunnel outage)
	cut         int           // when >0, the stream is cut after this many bytes and the sender exits zero
	stall       bool
}

type pipeStream struct {
	r    *io.PipeReader
	done chan error
	eof  bool
}

func (p *pipeStream) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if err == io.EOF {
		p.eof = true
	}
	return n, err
}

// Close behaves as sshStream.Close does: with the end of the stream not yet seen
// it drains what is left (discarding it), bounded, and then waits for the process.
func (p *pipeStream) Close() error {
	if !p.eof {
		fin := make(chan struct{})
		go func() { _, _ = io.Copy(io.Discard, p.r); close(fin) }()
		select {
		case <-fin:
		case <-time.After(3 * time.Second):
			_ = p.r.Close()
		}
	}
	_ = p.r.Close()
	select { // bounded: a test must not hang on a sender that never ends
	case err := <-p.done: // hang-guard: inside a select with a timeout arm
		return err
	case <-time.After(30 * time.Second):
		return errors.New("pipeStream.Close: the sender did not finish within 30s")
	}
}
func (p *pipeStream) Abort() { _ = p.r.CloseWithError(errors.New("aborted")) }

func (f *fakeRemote) Send(ctx context.Context, parent string) (io.ReadCloser, error) {
	f.mu.Lock()
	f.calls = append(f.calls, "send "+parent)
	f.mu.Unlock()
	if f.failSend != nil {
		return nil, f.failSend
	}
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	var w io.Writer = pw
	if f.cut > 0 {
		w = &cutWriter{w: pw, left: f.cut}
	}
	if f.lateTrailer > 0 {
		w = &lateTrailerWriter{w: w, delay: f.lateTrailer}
	}
	go func() {
		// the source runs as its forced command does: through runCommand, with
		// SSH_ORIGINAL_COMMAND, and nothing of its stderr reaches the replica
		code := runCommand(ctx, f.cfg, f.d, "send", nil, f.m.prefix()+parent, false, false, w, io.Discard)
		var err error
		if code != 0 && f.cut == 0 {
			err = fmt.Errorf("exit status %d", code)
		}
		pw.Close()
		done <- err
	}()
	var rc io.ReadCloser = &pipeStream{r: pr, done: done}
	if f.stall {
		return &stallStream{ctx: ctx, inner: rc}, nil
	}
	return rc, nil
}

type lateTrailerWriter struct {
	w     io.Writer
	delay time.Duration
}

func (l *lateTrailerWriter) Write(p []byte) (int, error) {
	if bytes.HasPrefix(p, []byte(trailerMagic)) {
		time.Sleep(l.delay)
	}
	return l.w.Write(p)
}

type cutWriter struct {
	w    io.Writer
	left int
}

func (c *cutWriter) Write(b []byte) (int, error) {
	if c.left <= 0 {
		return len(b), nil // swallow
	}
	if len(b) > c.left {
		n, err := c.w.Write(b[:c.left])
		c.left = 0
		if err != nil {
			return n, err
		}
		return len(b), nil
	}
	c.left -= len(b)
	return c.w.Write(b)
}

// stallStream gives the header and then blocks until the context ends.
type stallStream struct {
	ctx   context.Context
	inner io.ReadCloser
	n     int
}

func (s *stallStream) Read(b []byte) (int, error) {
	if s.n >= 200 { // header and a little
		<-s.ctx.Done()
		return 0, s.ctx.Err()
	}
	if len(b) > 200-s.n {
		b = b[:200-s.n]
	}
	n, err := s.inner.Read(b)
	s.n += n
	return n, err
}
func (s *stallStream) Close() error { return s.inner.Close() }

func (f *fakeRemote) Confirm(ctx context.Context, id string) error {
	f.mu.Lock()
	f.calls = append(f.calls, "confirm "+id)
	f.mu.Unlock()
	if f.failConfirm {
		return errors.New("confirm: ssh failed")
	}
	var out bytes.Buffer
	if code := runCommand(ctx, f.cfg, f.d, "confirm", nil, mods{Final: f.m.Final}.prefix()+id, false, false, &out, io.Discard); code != 0 {
		return refusalFrom(out.String(), fmt.Errorf("exit status %d", code))
	}
	return nil
}
func (f *fakeRemote) Manifest(ctx context.Context) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, "manifest")
	f.mu.Unlock()
	if f.manifestErr != nil {
		return nil, f.manifestErr
	}
	var out bytes.Buffer
	arg := ""
	if f.m.Final {
		arg = "final"
	}
	if code := runCommand(ctx, f.cfg, f.d, "manifest", nil, arg, false, false, &out, io.Discard); code != 0 {
		return nil, refusalFrom(out.String(), fmt.Errorf("exit status %d", code))
	}
	return out.Bytes(), nil
}

type env struct {
	t      *testing.T
	clk    *fakeClock
	bt     *fakeBtrfs
	srcSys *fakeSys
	repSys *fakeSys
	src    *Config
	rep    *Config
	srcD   *Deps
	repD   *Deps
	remote *fakeRemote
	pg     *fakePG
	sq     *fakeSQLite
	root   string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{t: t, root: root}
	e.clk = &fakeClock{t: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}
	e.bt = newFakeBtrfs()
	e.srcSys, e.repSys = &fakeSys{free: map[string]uint64{}}, &fakeSys{free: map[string]uint64{}}
	e.pg, e.sq = &fakePG{structure: "ok"}, &fakeSQLite{}
	mk := func(p ...string) string {
		d := filepath.Join(append([]string{root}, p...)...)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}
	e.src = &Config{
		StatePath: mk("state"), SnapshotsPath: mk("snaps"),
		KeyDirs:    map[string]string{"secrets": mk("keys-src")},
		FloorBytes: 10 << 30, ReapMarginBytes: 5 << 30,
		ConfirmedAlertAfter: 24 * time.Hour,
	}
	e.rep = &Config{
		ReplicaRoot: mk("rep"), Peer: "10.66.0.1", SSHUser: "stateship",
		KeyDirs:       map[string]string{"secrets": mk("keys-rep")},
		FullSendBytes: 100 << 30, FloorBytes: 10 << 30,
		KeepFourHourly: 6, KeepDaily: 3,
		StallTimeout: 300 * time.Millisecond, StatusEvery: 5 * time.Millisecond,
		StaleAfter: 45 * time.Minute,
		PGDataRel:  "pg/data", PGPort: 54329, ArtifactsRel: "artifacts",
		SQLiteDirs:      []string{"auth", "mail"},
		RecoveryTimeout: time.Second, StructureTimeout: 200 * time.Millisecond, TapeSample: 2,
	}
	rnd := &seqRand{}
	e.srcD = &Deps{Btrfs: e.bt, Sys: e.srcSys, Now: e.clk.Now, Rand: rnd}
	e.remote = &fakeRemote{cfg: e.src, d: e.srcD, m: mods{Full: true}} // the operator has started the first full send
	e.repD = &Deps{Btrfs: e.bt, Sys: e.repSys, Remote: e.remote, PG: e.pg, SQLite: e.sq, Now: e.clk.Now, Rand: rnd}
	return e
}

// seqRand yields distinct bytes so ids made in one second still differ.
type seqRand struct{ n byte }

func (r *seqRand) Read(b []byte) (int, error) {
	for i := range b {
		r.n++
		b[i] = r.n
	}
	return len(b), nil
}

func snapIDs(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		if ValidID(e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}
