//go:build realtest && linux

package stateship

// THE REAL TIER. Run by scripts/test-state-ship-real.sh as root, on two loop
// mounted btrfs images in an explicit scratch directory; never by `go test`
// alone (the build tag keeps it out of every other run). It drives the real
// binary (cmd/stateship, started as a subprocess for the source commands, as
// sshd's forced command would) and the real btrfs, PostgreSQL, ip and setpriv
// implementations. The only thing replaced is ssh: the source's commands run
// as local processes with SSH_ORIGINAL_COMMAND set, and the replica's stream
// is the same bytes through the same framing code, with faults injected on it.
//
// Cases:
//   happy              full send, then incremental, byte-identical trees
//   truncate           the stream is cut at N bytes, the sender exits zero
//   kill-sender        the sender is SIGKILLed mid-stream
//   kill-receiver      btrfs receive is killed mid-stream
//   delete-parent      the source's parent snapshot is deleted mid-stream
//   replica-full       the replica fills up during the receive (ENOSPC)
//   clock-step         the clock steps back three days between passes
//   reaper-full        the reaper drops the confirmed snapshot: next send is full
//   standing           each standing condition, against real btrfs/mountinfo/ioctl
//   rehearsal          a real PostgreSQL: crash recovery, hostile archive_command,
//                      pg_wal link refused, no network, SIGKILL then sweep
// After every step: no incomplete snapshot in complete/ (each one is read-only,
// carries the sender's identifier and is byte-identical to the state it was taken
// from), the source holds at most two snapshots, the next pass recovers by itself.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func envOr(t *testing.T, k string) string {
	v := os.Getenv(k)
	if v == "" {
		t.Skipf("%s is not set: this tier runs only from scripts/test-state-ship-real.sh", k)
	}
	return v
}

func sh(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out)
}

// treeDigest hashes names, modes, sizes and contents.
func treeDigest(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		info, err := de.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s|%o|%d|", rel, info.Mode(), info.Size())
		if info.Mode().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(h, f)
			f.Close()
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("digest %s: %v", root, err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

var scenarioN int

type realEnv struct {
	t        *testing.T
	srcCfg   *Config
	repCfg   *Config
	srcPath  string // the source config file the subprocess reads
	bin      string // the real stateship binary
	srcD     *Deps
	repD     *Deps
	clk      *fakeClock
	lr       *localRemote
	versions map[string]bool // digests of every state this scenario has been in
	bt       *killRecvBtrfs
}

// newReal makes one scenario: a state subvolume with incompressible files, a
// snapshots directory, and the replica's root, each in its own directory.
func newReal(t *testing.T) *realEnv {
	t.Helper()
	srcMnt, repMnt, bin := envOr(t, "STATESHIP_REAL_SRC"), envOr(t, "STATESHIP_REAL_REP"), envOr(t, "STATESHIP_BIN")
	scenarioN++
	sc := fmt.Sprintf("s%d", scenarioN)
	e := &realEnv{t: t, bin: bin, versions: map[string]bool{}}
	srcDir, repDir := filepath.Join(srcMnt, sc), filepath.Join(repMnt, sc)
	for _, d := range []string{srcDir, repDir, filepath.Join(srcDir, "snaps"), filepath.Join(srcDir, "keys"), filepath.Join(repDir, "keys")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(srcDir, "state")
	sh(t, "btrfs", "subvolume", "create", state)
	for i := 0; i < 16; i++ {
		b := make([]byte, 1<<20)
		_, _ = rand.Read(b)
		if err := os.WriteFile(filepath.Join(state, fmt.Sprintf("f%02d", i)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{filepath.Join(srcDir, "keys"), filepath.Join(repDir, "keys")} {
		_ = os.WriteFile(filepath.Join(d, "k"), []byte("same"), 0o600)
	}
	e.srcCfg = &Config{StatePath: state, SnapshotsPath: filepath.Join(srcDir, "snaps"), KeyDirs: map[string]string{"keys": filepath.Join(srcDir, "keys")},
		SendIdle: time.Minute, LockWait: 20 * time.Second, ConfirmedAlertAfter: 24 * time.Hour}
	e.srcPath = filepath.Join(srcDir, "stateship.json")
	if err := SaveConfigForTest(e.srcPath, e.srcCfg); err != nil {
		t.Fatal(err)
	}
	e.repCfg = &Config{ReplicaRoot: filepath.Join(repDir, "root"), KeyDirs: map[string]string{"keys": filepath.Join(repDir, "keys")},
		FullSendBytes: 8 << 20, FloorBytes: 1 << 20, KeepFourHourly: 6, KeepDaily: 3,
		StallTimeout: time.Minute, StatusEvery: 200 * time.Millisecond, StaleAfter: 45 * time.Minute,
		NetnsName: os.Getenv("STATESHIP_REAL_NETNS")}
	e.clk = &fakeClock{t: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}
	e.srcD = NewRealDeps(e.srcCfg)
	e.srcD.Now = e.clk.Now
	e.repD = NewRealDeps(e.repCfg)
	e.repD.Now = e.clk.Now
	e.lr = &localRemote{e: e}
	e.repD.Remote = e.lr
	e.bt = &killRecvBtrfs{realBtrfs: e.repD.Btrfs.(*realBtrfs)}
	e.repD.Btrfs = e.bt
	e.snapState()
	return e
}

func (e *realEnv) snapState() { e.versions[treeDigest(e.t, e.srcCfg.StatePath)] = true }

func (e *realEnv) mutate() {
	b := make([]byte, 1<<20)
	_, _ = rand.Read(b)
	if err := os.WriteFile(filepath.Join(e.srcCfg.StatePath, "f00"), b, 0o644); err != nil {
		e.t.Fatal(err)
	}
	e.snapState()
}

func (e *realEnv) pull() error { return Pull(context.Background(), e.repCfg, e.repD) }

func (e *realEnv) sourceIDs() []string {
	ents, _ := os.ReadDir(e.srcCfg.SnapshotsPath)
	var ids []string
	for _, x := range ents {
		if ValidID(x.Name()) {
			ids = append(ids, x.Name())
		}
	}
	return ids
}

// invariants: what must hold after every step, whatever failed.
func (e *realEnv) invariants(step string) {
	e.t.Helper()
	if n := len(e.sourceIDs()); n > 2 {
		e.t.Fatalf("%s: the source holds %d snapshots %v", step, n, e.sourceIDs())
	}
	ents, err := os.ReadDir(e.repCfg.complete())
	if err != nil {
		return
	}
	rec, err := loadComplete(e.repCfg)
	if err != nil {
		e.t.Fatalf("%s: %v", step, err)
	}
	byID := map[string]completeEntry{}
	for _, x := range rec.Entries {
		byID[x.ID] = x
	}
	for _, x := range ents {
		en, ok := byID[x.Name()]
		if !ok {
			e.t.Fatalf("%s: complete/%s is not in the record", step, x.Name())
		}
		p := filepath.Join(e.repCfg.complete(), x.Name())
		info, err := e.repD.Btrfs.Info(context.Background(), p)
		if err != nil || !info.ReadOnly || info.ReceivedUUID != en.UUID {
			e.t.Fatalf("%s: complete/%s is not a complete received snapshot: %+v %v", step, x.Name(), info, err)
		}
		if d := treeDigest(e.t, p); !e.versions[d] {
			e.t.Fatalf("%s: complete/%s is not byte-identical to any state the source was in", step, x.Name())
		}
	}
}

func (e *realEnv) mustPass(step string) {
	e.t.Helper()
	if err := e.pull(); err != nil {
		e.t.Fatalf("%s: the pass failed: %v", step, err)
	}
	e.invariants(step)
}

func (e *realEnv) mustFail(step string) {
	e.t.Helper()
	if err := e.pull(); err == nil {
		e.t.Fatalf("%s: the pass was accepted", step)
	}
	e.invariants(step)
}

func (e *realEnv) completeIDs() []string {
	ents, _ := listComplete(e.repCfg)
	var ids []string
	for _, x := range ents {
		ids = append(ids, x.ID)
	}
	return ids
}

// localRemote is ssh without the network: each call is the real stateship
// binary as a subprocess with SSH_ORIGINAL_COMMAND, as the forced command.
type faults struct {
	truncateAt   int
	killSenderAt int
	atHeader     func(h sendHeader)
}

type localRemote struct {
	e      *realEnv
	f      faults
	header sendHeader
	calls  []string
}

func (l *localRemote) cmd(ctx context.Context, sub, arg string) *exec.Cmd {
	c := exec.CommandContext(ctx, l.e.bin, "-config", l.e.srcPath, sub)
	c.Env = append(os.Environ(), "SSH_ORIGINAL_COMMAND="+arg)
	return c
}

func (l *localRemote) Send(ctx context.Context, parent string) (io.ReadCloser, error) {
	l.calls = append(l.calls, "send "+parent)
	c := l.cmd(ctx, "send", parent)
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var errb bytes.Buffer
	c.Stderr = &errb
	if err := c.Start(); err != nil {
		return nil, err
	}
	ss := &sshStream{rc: out, cmd: c}
	return &faultStream{inner: ss, l: l, f: l.f}, nil
}

func (l *localRemote) Confirm(ctx context.Context, id string) error {
	l.calls = append(l.calls, "confirm "+id)
	if out, err := l.cmd(ctx, "confirm", id).CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

func (l *localRemote) Manifest(ctx context.Context) ([]byte, error) {
	return l.cmd(ctx, "manifest", "").Output()
}

type faultStream struct {
	inner *sshStream
	l     *localRemote
	f     faults
	n     int
	line  []byte
	seen  bool
}

func (s *faultStream) Read(b []byte) (int, error) {
	if s.f.truncateAt > 0 && s.n >= s.f.truncateAt {
		return 0, io.EOF
	}
	if s.f.truncateAt > 0 && len(b) > s.f.truncateAt-s.n {
		b = b[:s.f.truncateAt-s.n]
	}
	n, err := s.inner.Read(b)
	s.n += n
	if !s.seen {
		s.line = append(s.line, b[:n]...)
		if i := bytes.IndexByte(s.line, '\n'); i >= 0 {
			s.seen = true
			if h, _, herr := splitHeader(string(s.line[:i+1])); herr == nil {
				s.l.header = h
				if s.f.atHeader != nil {
					s.f.atHeader(h)
				}
			}
		}
	}
	if s.f.killSenderAt > 0 && s.n >= s.f.killSenderAt {
		_ = s.inner.cmd.Process.Kill()
		s.f.killSenderAt = 0
	}
	return n, err
}
func (s *faultStream) Close() error { return s.inner.Close() }
func (s *faultStream) Abort()       { s.inner.Abort() }

// killRecvBtrfs kills the real btrfs receive after `after` bytes.
type killRecvBtrfs struct {
	*realBtrfs
	after int
}

func (k *killRecvBtrfs) Receive(ctx context.Context, dir string, r io.Reader) error {
	if k.after == 0 {
		return k.realBtrfs.Receive(ctx, dir, r)
	}
	ctx2, cancel := context.WithCancel(ctx)
	defer cancel()
	c := exec.CommandContext(ctx2, k.bin, "receive", dir)
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	_, _ = io.CopyN(in, r, int64(k.after))
	cancel()
	in.Close()
	werr := c.Wait()
	return fmt.Errorf("btrfs receive was killed after %d bytes: %v", k.after, werr)
}

// ---------------------------------------------------------------- the cases

func TestRealHappy(t *testing.T) {
	e := newReal(t)
	e.mustPass("full")
	if e.lr.header.Parent != "none" {
		t.Fatalf("first send is not full: %+v", e.lr.header)
	}
	if got := e.sourceIDs(); len(got) != 1 {
		t.Fatalf("the source holds %v after a confirmed pass", got)
	}
	e.clk.Advance(5 * time.Hour)
	e.mutate()
	e.mustPass("incremental")
	if e.lr.header.Parent == "none" {
		t.Fatalf("second send was full: %+v", e.lr.header)
	}
	if len(e.completeIDs()) != 2 {
		t.Fatalf("complete %v", e.completeIDs())
	}
}

// each fault, first on a full send and then on an incremental one
func TestRealFaults(t *testing.T) {
	type fault struct {
		name  string
		apply func(e *realEnv)
		clear func(e *realEnv)
	}
	faultsList := []fault{
		{"truncate", func(e *realEnv) { e.lr.f.truncateAt = 3 << 20 }, func(e *realEnv) { e.lr.f.truncateAt = 0 }},
		{"truncate-in-header", func(e *realEnv) { e.lr.f.truncateAt = 40 }, func(e *realEnv) { e.lr.f.truncateAt = 0 }},
		{"kill-sender", func(e *realEnv) { e.lr.f.killSenderAt = 3 << 20 }, func(e *realEnv) { e.lr.f.killSenderAt = 0 }},
		{"kill-receiver", func(e *realEnv) { e.bt.after = 3 << 20 }, func(e *realEnv) { e.bt.after = 0 }},
	}
	for _, f := range faultsList {
		f := f
		t.Run(f.name+"/full", func(t *testing.T) {
			e := newReal(t)
			f.apply(e)
			e.mustFail("faulty full send")
			if len(e.completeIDs()) != 0 {
				t.Fatalf("a partial joined the set: %v", e.completeIDs())
			}
			f.clear(e)
			e.clk.Advance(15 * time.Minute)
			e.mustPass("recovery")
			if e.lr.header.Parent != "none" || len(e.completeIDs()) != 1 {
				t.Fatalf("recovery: %+v %v", e.lr.header, e.completeIDs())
			}
			if got := e.sourceIDs(); len(got) > 2 {
				t.Fatalf("source %v", got)
			}
		})
		t.Run(f.name+"/incremental", func(t *testing.T) {
			e := newReal(t)
			e.mustPass("first")
			first := e.completeIDs()[0]
			e.mutate()
			e.clk.Advance(5 * time.Hour)
			f.apply(e)
			e.mustFail("faulty incremental")
			if got := e.completeIDs(); len(got) != 1 || got[0] != first {
				t.Fatalf("complete after the fault: %v", got)
			}
			f.clear(e)
			e.clk.Advance(15 * time.Minute)
			e.mustPass("recovery")
			if e.lr.header.Parent == "none" {
				t.Fatalf("the recovery was a full resend where the parent still existed: %+v", e.lr.header)
			}
		})
	}
}

// the source's parent is deleted while the stream is in flight
func TestRealDeleteParentMidStream(t *testing.T) {
	e := newReal(t)
	e.mustPass("first")
	first := e.completeIDs()[0]
	e.mutate()
	e.clk.Advance(5 * time.Hour)
	var delErr error
	e.lr.f.atHeader = func(h sendHeader) {
		out, err := exec.Command("btrfs", "subvolume", "delete", filepath.Join(e.srcCfg.SnapshotsPath, first)).CombinedOutput()
		delErr = err
		t.Logf("deleting the parent of a live send: err=%v output=%q", err, strings.TrimSpace(string(out)))
	}
	err := e.pull()
	e.invariants("delete parent")
	t.Logf("pass result with the parent deleted mid-stream: %v (delete error: %v)", err, delErr)
	e.lr.f.atHeader = nil
	e.clk.Advance(15 * time.Minute)
	e.mustPass("recovery")
	parentGone := !func() bool { _, e2 := os.Stat(filepath.Join(e.srcCfg.SnapshotsPath, first)); return e2 == nil }()
	if e.lr.header.Parent == "none" && !parentGone {
		t.Fatalf("a full resend with the parent still on the source")
	}
}

// the replica fills up during the receive
func TestRealReplicaFull(t *testing.T) {
	e := newReal(t)
	rep := filepath.Dir(e.repCfg.ReplicaRoot)
	if err := os.MkdirAll(e.repCfg.ReplicaRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	// the free-space refusal first
	big := *e.repCfg
	big.FullSendBytes = 1 << 40
	if err := Pull(context.Background(), &big, e.repD); err == nil || !strings.Contains(err.Error(), "free space") {
		t.Fatalf("a replica with no room for a full send was not refused: %v", err)
	}
	if len(e.lr.calls) != 0 {
		t.Fatalf("asked the source for a send: %v", e.lr.calls)
	}
	// then a real ENOSPC
	filler := filepath.Join(rep, "filler")
	var free uint64
	var st syscall.Statfs_t
	_ = syscall.Statfs(rep, &st)
	free = st.Bavail * uint64(st.Bsize)
	if free < 6<<20 {
		t.Skip("the replica image is too small for this case")
	}
	filled := false
	for size := free - 4<<20; size > 8<<20 && !filled; size -= 2 << 20 {
		filled = exec.Command("fallocate", "-l", strconv.FormatUint(size, 10), filler).Run() == nil
	}
	if !filled {
		t.Fatal("could not fill the replica image")
	}
	small := *e.repCfg
	small.FullSendBytes, small.FloorBytes = 0, 0
	e.repCfg = &small
	e.repD.Now = e.clk.Now
	e.mustFail("replica full")
	if len(e.completeIDs()) != 0 {
		t.Fatalf("a partial joined the set: %v", e.completeIDs())
	}
	if err := os.Remove(filler); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(15 * time.Minute)
	e.mustPass("recovery after freeing space")
}

func TestRealClockStep(t *testing.T) {
	e := newReal(t)
	e.mustPass("first")
	first := e.completeIDs()[0]
	e.clk.Advance(-72 * time.Hour)
	e.mutate()
	e.mustPass("after the clock stepped back")
	if e.lr.header.Parent != first {
		t.Fatalf("the pass after the step did not use the last received as parent: %+v (first %s)", e.lr.header, first)
	}
	e.mutate()
	e.mustPass("third")
	ents, _ := listComplete(e.repCfg)
	if e.lr.header.Parent != ents[len(ents)-2].ID {
		t.Fatalf("third pass parent %s, last received before it %s", e.lr.header.Parent, ents[len(ents)-2].ID)
	}
}

// a full resend only where specified: after the reaper dropped the confirmed snapshot
func TestRealReaperThenFullResend(t *testing.T) {
	e := newReal(t)
	e.mustPass("first")
	var st syscall.Statfs_t
	_ = syscall.Statfs(e.srcCfg.SnapshotsPath, &st)
	free := st.Bavail * uint64(st.Bsize)
	tight := *e.srcCfg
	tight.FloorBytes, tight.ReapMarginBytes = free+(1<<20), 1<<20
	_ = Reap(context.Background(), &tight, e.srcD) // short space with nothing left to drop is an error here
	if got := e.sourceIDs(); len(got) != 0 {
		t.Fatalf("the reaper left %v", got)
	}
	e.mutate()
	e.clk.Advance(5 * time.Hour)
	e.mustPass("after the reaper")
	if e.lr.header.Parent != "none" {
		t.Fatalf("expected the specified full resend, got %+v", e.lr.header)
	}
}

// the standing conditions against the real filesystem
func TestRealStandingConditions(t *testing.T) {
	e := newReal(t)
	ctx := context.Background()
	must := func(step string, want bool) {
		t.Helper()
		err := CheckStanding(ctx, e.srcCfg, e.srcD)
		if want && err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if !want && err == nil {
			t.Fatalf("%s: the condition was not seen", step)
		}
	}
	must("clean", true)
	nocow := filepath.Join(e.srcCfg.StatePath, "nocow")
	if err := os.WriteFile(nocow, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	sh(t, "chattr", "+C", nocow)
	must("a file with copy-on-write off", false)
	_ = os.Remove(nocow)
	must("nocow removed", true)

	nested := filepath.Join(e.srcCfg.StatePath, "nested")
	sh(t, "btrfs", "subvolume", "create", nested)
	must("a nested subvolume", false)
	sh(t, "btrfs", "subvolume", "delete", nested)
	must("nested removed", true)

	out := filepath.Join(filepath.Dir(e.srcCfg.StatePath), "outside")
	_ = os.MkdirAll(out, 0o755)
	link := filepath.Join(e.srcCfg.StatePath, "pg_wal")
	_ = os.Symlink(out, link)
	must("a pg_wal link outside the subvolume", false)
	_ = os.Remove(link)
	must("link removed", true)

	mnt := filepath.Dir(filepath.Dir(e.srcCfg.StatePath))
	sh(t, "mount", "-o", "remount,autodefrag", mnt)
	must("autodefrag", false)
	sh(t, "mount", "-o", "remount,noautodefrag", mnt)
	must("autodefrag off", true)

	sh(t, "btrfs", "quota", "enable", mnt)
	must("quota groups", false)
	sh(t, "btrfs", "quota", "disable", mnt)
	must("quota off", true)
}

func TestRealManifestRealFiles(t *testing.T) {
	e := newReal(t)
	e.mustPass("pass with identical key files")
	if st := loadStatus(t, e); st.Manifest.Result != "ok" {
		t.Fatalf("%+v", st.Manifest)
	}
	_ = os.WriteFile(filepath.Join(e.repCfg.KeyDirs["keys"], "k"), []byte("different"), 0o600)
	e.clk.Advance(5 * time.Hour)
	e.mustPass("pass with a different key file")
	if st := loadStatus(t, e); st.Manifest.Result != "mismatch" {
		t.Fatalf("%+v", st.Manifest)
	}
	_ = os.Symlink("/etc/passwd", filepath.Join(e.srcCfg.KeyDirs["keys"], "link"))
	if _, err := e.lr.Manifest(context.Background()); err == nil {
		t.Fatal("the source's manifest listed a directory with a symlink")
	}
}

func loadStatus(t *testing.T, e *realEnv) *Status {
	st, err := LoadStatus(filepath.Join(e.repCfg.ReplicaRoot, statusName))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// ---------------------------------------------------------- the rehearsal

type pgEnv struct {
	bin      string
	uid, gid uint32
	sock     string
	port     int
}

func (p *pgEnv) asPG(name string, args ...string) *exec.Cmd {
	full := append([]string{"--reuid", strconv.Itoa(int(p.uid)), "--regid", strconv.Itoa(int(p.gid)), "--clear-groups", "--", filepath.Join(p.bin, name)}, args...)
	return exec.Command("setpriv", full...)
}

func (p *pgEnv) psql(t *testing.T, db, q string) string {
	t.Helper()
	out, err := p.asPG("psql", "-X", "-At", "-h", p.sock, "-p", strconv.Itoa(p.port), "-U", "postgres", "-d", db, "-c", q).CombinedOutput()
	if err != nil {
		t.Fatalf("psql %q: %v\n%s", q, err, out)
	}
	return strings.TrimSpace(string(out))
}

func pgFromEnv(t *testing.T) *pgEnv {
	bin := os.Getenv("STATESHIP_PG_BIN")
	uid, gid := os.Getenv("STATESHIP_PG_UID"), os.Getenv("STATESHIP_PG_GID")
	if bin == "" || uid == "" || gid == "" {
		t.Skip("no PostgreSQL binaries or no unprivileged user for it (STATESHIP_PG_BIN, STATESHIP_PG_UID, STATESHIP_PG_GID)")
	}
	u, _ := strconv.Atoi(uid)
	g, _ := strconv.Atoi(gid)
	return &pgEnv{bin: bin, uid: uint32(u), gid: uint32(g)}
}

// rehearsalFixture: a real cluster in the source's state subvolume, with a
// hostile postgresql.auto.conf, and one completed pass of it.
func rehearsalFixture(t *testing.T) (*realEnv, *pgEnv, string) {
	pg := pgFromEnv(t)
	e := newReal(t)
	state := e.srcCfg.StatePath
	root := filepath.Dir(filepath.Dir(state)) // the source mount
	outside := filepath.Join(os.Getenv("STATESHIP_REAL_SCRATCH"), "outside")
	_ = os.MkdirAll(outside, 0o777)
	_ = os.Chmod(outside, 0o777) // the unprivileged server must be able to write the marker, if it ever runs the command
	marker := filepath.Join(outside, "MARKER-outside-the-snapshot")
	_ = os.Remove(marker)
	pg.sock = filepath.Join(os.Getenv("STATESHIP_REAL_SCRATCH"), "srcsock")
	pg.port = 55434
	for _, d := range []string{pg.sock, filepath.Join(state, "pg"), filepath.Join(state, "auth"), filepath.Join(state, "platform-artifacts", "sha256", "og")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = root
	data := filepath.Join(state, "pg", "data")
	for _, d := range []string{pg.sock, filepath.Join(state, "pg")} {
		sh(t, "chown", fmt.Sprintf("%d:%d", pg.uid, pg.gid), d)
	}
	if out, err := pg.asPG("initdb", "-D", data, "-U", "postgres", "--auth=trust", "-E", "UTF8").CombinedOutput(); err != nil {
		t.Fatalf("initdb: %v\n%s", err, out)
	}
	opts := fmt.Sprintf("-c listen_addresses= -c unix_socket_directories=%s -c port=%d -c archive_mode=off", pg.sock, pg.port)
	start := func() {
		if out, err := pg.asPG("pg_ctl", "-w", "-D", data, "-o", opts, "-l", filepath.Join(pg.sock, "log"), "start").CombinedOutput(); err != nil {
			t.Fatalf("pg_ctl start: %v\n%s", err, out)
		}
	}
	start()
	pg.psql(t, "postgres", "CREATE DATABASE control")
	pg.psql(t, "postgres", "CREATE DATABASE graph")
	pg.psql(t, "graph", "CREATE TABLE og_objects(canonical_id text, object_kind text, body_ref text, body_size bigint, metadata text)")
	pg.psql(t, "graph", "INSERT INTO og_objects VALUES ('o1','x','sha256/og/obj1.bin',11,'{}')")
	pg.psql(t, "control", "CREATE TABLE computer_event_index(computer_id text, event_artifact_digest text, sequence bigint)")
	pg.psql(t, "control", "CREATE TABLE proof AS SELECT g AS n FROM generate_series(1,1000) g")
	// the hostile settings live in postgresql.auto.conf; the source itself runs with them overridden
	pg.psql(t, "postgres", fmt.Sprintf("ALTER SYSTEM SET archive_command = 'touch %s'", marker))
	pg.psql(t, "postgres", "ALTER SYSTEM SET archive_mode = on")
	pg.psql(t, "postgres", "ALTER SYSTEM SET archive_timeout = 1")
	pg.psql(t, "postgres", fmt.Sprintf("ALTER SYSTEM SET restore_command = 'touch %s.restore'", marker))
	pg.psql(t, "postgres", "ALTER SYSTEM SET port = 55999") // hostile, but never 5432
	sh(t, "chown", "-R", fmt.Sprintf("%d:%d", pg.uid, pg.gid), data)
	if out, err := pg.asPG("pg_ctl", "-w", "-D", data, "-m", "fast", "restart", "-o", opts).CombinedOutput(); err != nil {
		t.Fatalf("restart with the command line overriding the hostile file: %v\n%s", err, out)
	}
	if v := pg.psql(t, "postgres", "SHOW archive_mode"); v != "off" {
		t.Fatalf("the source's own server must not archive: %s", v)
	}
	// WAL after the last checkpoint: the copy has to recover it
	pg.psql(t, "control", "INSERT INTO proof SELECT g FROM generate_series(1001,2000) g")
	if err := os.WriteFile(filepath.Join(state, "platform-artifacts", "sha256", "og", "obj1.bin"), []byte("hello world"), 0o644); err != nil {
		t.Fatal(err)
	}
	// a real SQLite file
	db, err := sql.Open("sqlite", "file:"+filepath.Join(state, "auth", "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = db.Exec("CREATE TABLE t(a)")
	_, _ = db.Exec("INSERT INTO t VALUES (1)")
	db.Close()
	e.snapState()
	e.repCfg.PGDataRel, e.repCfg.PGPort = "pg/data", 55432
	e.repCfg.PGUID, e.repCfg.PGGID, e.repCfg.PGBin = pg.uid, pg.gid, pg.bin
	e.repCfg.ArtifactsRel, e.repCfg.SQLiteDirs = "platform-artifacts", []string{"auth"}
	e.repCfg.RecoveryTimeout, e.repCfg.StructureTimeout, e.repCfg.TapeSample = 3*time.Minute, 5*time.Minute, 1
	e.repD = NewRealDeps(e.repCfg)
	e.repD.Now, e.repD.Remote = e.clk.Now, e.lr
	// the pass copies a running server's files, as home's would
	if err := e.pull(); err != nil {
		t.Fatalf("the pass of the cluster: %v", err)
	}
	if out, err := pg.asPG("pg_ctl", "-w", "-D", data, "-m", "fast", "stop").CombinedOutput(); err != nil {
		t.Fatalf("stop: %v\n%s", err, out)
	}
	return e, pg, marker
}

func netnsExists(t *testing.T, name string) bool {
	out, _ := exec.Command("ip", "netns", "list").Output()
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Fields(l); len(f) > 0 && f[0] == name {
			return true
		}
	}
	return false
}

func TestRealRehearsal(t *testing.T) {
	e, pg, marker := rehearsalFixture(t)
	ctx := context.Background()

	// positive control: the same hostile data, with no protection, does run the command
	newest := e.completeIDs()[0]
	ctl := filepath.Join(e.repCfg.ReplicaRoot, "rehearsal", "control")
	sh(t, "btrfs", "subvolume", "snapshot", filepath.Join(e.repCfg.complete(), newest), ctl)
	_ = os.Remove(filepath.Join(ctl, "pg", "data", "postmaster.pid"))
	sock := filepath.Join(os.Getenv("STATESHIP_REAL_SCRATCH"), "ctlsock")
	_ = os.MkdirAll(sock, 0o755)
	sh(t, "chown", fmt.Sprintf("%d:%d", pg.uid, pg.gid), sock)
	ctlPG := &pgEnv{bin: pg.bin, uid: pg.uid, gid: pg.gid, sock: sock, port: 55433}
	if out, err := ctlPG.asPG("pg_ctl", "-w", "-D", filepath.Join(ctl, "pg", "data"), "-o",
		fmt.Sprintf("-c listen_addresses= -c unix_socket_directories=%s -c port=%d", sock, ctlPG.port), "-l", filepath.Join(sock, "log"), "start").CombinedOutput(); err != nil {
		t.Fatalf("control start: %v\n%s", err, out)
	}
	ctlPG.psql(t, "control", "INSERT INTO proof VALUES (0)")
	ctlPG.psql(t, "postgres", "SELECT pg_switch_wal()")
	fired := false
	for i := 0; i < 60 && !fired; i++ {
		if _, err := os.Stat(marker); err == nil {
			fired = true
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	_, _ = ctlPG.asPG("pg_ctl", "-w", "-D", filepath.Join(ctl, "pg", "data"), "-m", "immediate", "stop").CombinedOutput()
	sh(t, "btrfs", "subvolume", "delete", ctl)
	if !fired {
		t.Fatal("the positive control did not fire: the hostile archive_command is not effective here, so the absence of the marker below would prove nothing")
	}
	_ = os.Remove(marker)

	// the rehearsal
	if err := Rehearse(ctx, e.repCfg, e.repD); err != nil {
		t.Fatalf("rehearsal: %v", err)
	}
	st := loadStatus(t, e)
	if st.Rehearsal == nil || st.Rehearsal.Result != "pass" || st.Rehearsal.SnapshotID != newest {
		t.Fatalf("%+v", st.Rehearsal)
	}
	t.Logf("rehearsal checks: %+v", st.Rehearsal.Checks)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the rehearsed server ran the hostile archive_command")
	}
	if _, err := os.Stat(marker + ".restore"); err == nil {
		t.Fatal("the rehearsed server ran the hostile restore_command")
	}
	if ents, _ := os.ReadDir(filepath.Join(e.repCfg.ReplicaRoot, "rehearsal")); len(ents) != 0 {
		t.Fatalf("left behind: %v", ents)
	}
	if netnsExists(t, e.repCfg.netns()) {
		t.Fatal("the namespace was left")
	}
	if _, err := os.Stat(filepath.Join(e.repCfg.complete(), newest, "pg", "data", "postgresql.auto.conf")); err != nil {
		t.Fatal("the complete snapshot's own file was changed")
	}
}

// the namespace has no route out: a connect from inside fails, to the host's own
// loopback listener and to an outside address
func TestRealRehearsalHasNoNetwork(t *testing.T) {
	e, pg, _ := rehearsalFixture(t)
	ctx := context.Background()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	hostPort := ln.Addr().(*net.TCPAddr).Port
	newest := e.completeIDs()[0]
	w := filepath.Join(e.repCfg.ReplicaRoot, "rehearsal", "w-"+newest)
	sh(t, "btrfs", "subvolume", "snapshot", filepath.Join(e.repCfg.complete(), newest), w)
	defer func() { _ = exec.Command("btrfs", "subvolume", "delete", w).Run() }()
	data := filepath.Join(w, "pg", "data")
	if _, err := neutralise(data); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(data, "postmaster.pid"))
	inst, err := e.repD.PG.Start(ctx, data, e.repCfg.PGPort)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inst.Stop(ctx); _ = e.repD.PG.Sweep(ctx) }()
	if err := inst.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	probe := func(addr string) error {
		return exec.Command("ip", "netns", "exec", e.repCfg.netns(), "setpriv", "--reuid", strconv.Itoa(int(pg.uid)), "--regid", strconv.Itoa(int(pg.gid)), "--clear-groups", "--",
			"timeout", "8", "bash", "-c", "exec 3<>/dev/tcp/"+addr).Run()
	}
	if err := probe("127.0.0.1/" + strconv.Itoa(hostPort)); err == nil {
		t.Fatal("a connect from inside the namespace reached a listener on the host's loopback")
	}
	if err := probe("192.0.2.1/80"); err == nil {
		t.Fatal("a connect from inside the namespace to an outside address succeeded")
	}
	routes, _ := exec.Command("ip", "-n", e.repCfg.netns(), "route", "show").Output()
	if strings.TrimSpace(string(routes)) != "" {
		t.Fatalf("the namespace has routes: %s", routes)
	}
	// and the rehearsed server answers inside it
	rows, err := inst.Query(ctx, "control", "SELECT count(*) FROM proof")
	if err != nil || len(rows) != 1 || rows[0] != "2000" {
		t.Fatalf("recovery did not replay the WAL after the last checkpoint: %v %v", rows, err)
	}
}

// the pg_wal link: refused at the source
func TestRealPgWalLinkRefusedAtTheSource(t *testing.T) {
	e := newReal(t)
	outside := filepath.Join(os.Getenv("STATESHIP_REAL_SCRATCH"), "waldir")
	_ = os.MkdirAll(outside, 0o755)
	if err := os.MkdirAll(filepath.Join(e.srcCfg.StatePath, "pg", "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(e.srcCfg.StatePath, "pg", "data", "pg_wal")); err != nil {
		t.Fatal(err)
	}
	if err := e.pull(); err == nil {
		t.Fatal("a send went ahead with a pg_wal link leaving the subvolume")
	}
	if len(e.sourceIDs()) != 0 {
		t.Fatal("a snapshot was taken")
	}
}

// the rehearsal child: killed with SIGKILL by TestRealRehearsalKilledThenSwept
func TestRealChildRehearse(t *testing.T) {
	cfgPath := os.Getenv("STATESHIP_REAL_CHILD_CFG")
	if cfgPath == "" {
		t.Skip("child of the kill test")
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	d := NewRealDeps(cfg)
	d.PG = &hangingPG{realPG{cfg}}
	_ = Rehearse(context.Background(), cfg, d)
}

// hangingPG starts the real PostgreSQL and then hangs in the structure check,
// so the test has a stable moment to kill the rehearsal in.
type hangingPG struct{ realPG }

func (h *hangingPG) Start(ctx context.Context, dataDir string, port int) (PGInstance, error) {
	i, err := h.realPG.Start(ctx, dataDir, port)
	if err != nil {
		return nil, err
	}
	return &hangingInst{i}, nil
}

type hangingInst struct{ PGInstance }

func (h *hangingInst) Structure(ctx context.Context) (string, error) {
	_ = os.WriteFile(filepath.Join(os.Getenv("STATESHIP_REAL_SCRATCH"), "child-ready"), nil, 0o644)
	time.Sleep(10 * time.Minute)
	return "", nil
}

func TestRealRehearsalKilledThenSwept(t *testing.T) {
	e, pg, _ := rehearsalFixture(t)
	ctx := context.Background()
	scratch := os.Getenv("STATESHIP_REAL_SCRATCH")
	ready := filepath.Join(scratch, "child-ready")
	_ = os.Remove(ready)
	// the child reads its configuration from a file: the minute-resolution fields
	// of the file form are enough for it
	cfgPath := filepath.Join(scratch, "child.json")
	if err := SaveConfigForTest(cfgPath, e.repCfg); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run", "^TestRealChildRehearse$", "-test.v")
	child.Env = append(os.Environ(), "STATESHIP_REAL_CHILD_CFG="+cfgPath)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 240; i++ {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if _, err := os.Stat(ready); err != nil {
		_ = child.Process.Kill()
		t.Fatal("the child never reached the structure check")
	}
	pidsOut, _ := exec.Command("ip", "netns", "pids", e.repCfg.netns()).Output()
	pids := strings.Fields(string(pidsOut))
	if len(pids) == 0 {
		_ = child.Process.Kill()
		t.Fatal("no PostgreSQL process in the namespace: nothing to leak")
	}
	_ = child.Process.Kill() // SIGKILL: no defer runs
	_, _ = child.Process.Wait()
	// what a killed rehearsal leaves
	left, _ := os.ReadDir(filepath.Join(e.repCfg.ReplicaRoot, "rehearsal"))
	if len(left) == 0 || !netnsExists(t, e.repCfg.netns()) {
		t.Fatalf("expected leftovers after SIGKILL: snapshots %v, namespace %v", left, netnsExists(t, e.repCfg.netns()))
	}
	// the next run sweeps them, and passes
	if err := Rehearse(ctx, e.repCfg, e.repD); err != nil {
		t.Fatalf("the rehearsal after the kill: %v", err)
	}
	if ents, _ := os.ReadDir(filepath.Join(e.repCfg.ReplicaRoot, "rehearsal")); len(ents) != 0 {
		t.Fatalf("left behind after the sweep: %v", ents)
	}
	if netnsExists(t, e.repCfg.netns()) {
		t.Fatal("the namespace survived the sweep")
	}
	for _, p := range pids {
		n, _ := strconv.Atoi(p)
		if syscall.Kill(n, 0) == nil {
			// a zombie of the killed child may remain until reaped; its cmdline is empty
			if b, _ := os.ReadFile("/proc/" + p + "/cmdline"); len(b) > 0 {
				t.Fatalf("process %s (%q) survived the sweep", p, strings.ReplaceAll(string(b), "\x00", " "))
			}
		}
	}
	_ = pg
}
