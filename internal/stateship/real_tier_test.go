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
// A snapshot is complete when the record (complete.json) names it, written after the
// accept rule; a received subvolume is read-only and btrfs cannot rename it into
// another directory, so it is received straight into complete/ under its own name.
// After every step: nothing the record names is incomplete (each one is read-only,
// carries the sender's identifier and is byte-identical to the state it was taken
// from), the source holds at most two snapshots, the next pass recovers by itself.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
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

// logf prints one line per step with a time, at once (not at the end of the
// test), so a hang names its step.
func logf(t *testing.T, format string, a ...any) {
	fmt.Fprintf(os.Stderr, "%s [%s] %s\n", time.Now().Format("15:04:05.000"), t.Name(), fmt.Sprintf(format, a...))
}

// tc is exec.Command with WaitDelay: a command whose child (a server it started)
// keeps the output pipe open must not make Wait hang until the child exits.
func tc(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.WaitDelay = 5 * time.Second
	return c
}

func envOr(t *testing.T, k string) string {
	v := os.Getenv(k)
	if v == "" {
		t.Skipf("%s is not set: this tier runs only from scripts/test-state-ship-real.sh", k)
	}
	return v
}

func sh(t *testing.T, name string, args ...string) string {
	t.Helper()
	logf(t, "run %s %s", name, strings.Join(args, " "))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.WaitDelay = 5 * time.Second
	out, err := c.CombinedOutput()
	if err != nil && ctx.Err() != nil {
		t.Fatalf("%s %s was killed after 3m", name, strings.Join(args, " "))
	}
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
// The fixture's room. The source and replica images are 1 GiB each (the script);
// a scenario writes at most about 16 MiB of state, 8 MiB per mutation, and a few
// snapshots and copies of them: well under needBytes. needBytes is checked free
// before the scenario starts, so running out is reported as a fixture fault.
const needBytes = 200 << 20

func freeOn(path string) uint64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0
	}
	return st.Bavail * uint64(st.Bsize)
}

func mustHaveRoom(t *testing.T, mnt, what string, need uint64) {
	t.Helper()
	if free := freeOn(mnt); free < need {
		t.Fatalf("FIXTURE FAULT, not a program fault: the scratch %s filesystem has %d MiB free and this scenario needs %d MiB (earlier scenarios did not clean up, or the image is too small)", what, free>>20, need>>20)
	}
}

// removeScenario deletes a scenario's subvolumes and snapshots, then its directories,
// tolerating whatever the case already removed, and waits for the space to come back.
func removeScenario(t *testing.T, mnt, dir string, subs ...string) {
	var victims []string
	for _, sub := range subs {
		ents, _ := os.ReadDir(filepath.Join(dir, sub))
		for _, x := range ents {
			if strings.HasPrefix(x.Name(), ".") { // the record, the locks, the status: files, not subvolumes
				continue
			}
			victims = append(victims, filepath.Join(dir, sub, x.Name()))
		}
	}
	for _, name := range []string{"state", "exp-snap"} {
		victims = append(victims, filepath.Join(dir, name))
	}
	for _, v := range victims {
		if _, err := os.Lstat(v); err != nil {
			continue
		}
		if out, err := exec.Command("btrfs", "subvolume", "delete", "-c", v).CombinedOutput(); err != nil {
			logf(t, "cleanup: not deleted as a subvolume (%s): %v %s", v, err, strings.TrimSpace(string(out)))
		}
	}
	_ = os.RemoveAll(dir)
	if out, err := exec.Command("btrfs", "subvolume", "sync", mnt).CombinedOutput(); err != nil {
		logf(t, "cleanup: subvolume sync %s: %v %s", mnt, err, strings.TrimSpace(string(out)))
	}
}

func newReal(t *testing.T) *realEnv {
	t.Helper()
	return newRealOn(t, envOr(t, "STATESHIP_REAL_SRC"), envOr(t, "STATESHIP_REAL_REP"), needBytes, needBytes)
}

// newRealOn is a scenario on the given source and replica filesystems. Its
// subvolumes are deleted when it ends, on both.
func newRealOn(t *testing.T, srcMnt, repMnt string, needSrc, needRep uint64) *realEnv {
	t.Helper()
	bin := envOr(t, "STATESHIP_BIN")
	mustHaveRoom(t, srcMnt, "source", needSrc)
	mustHaveRoom(t, repMnt, "replica", needRep)
	scenarioN++
	sc := fmt.Sprintf("s%d", scenarioN)
	e := &realEnv{t: t, bin: bin, versions: map[string]bool{}}
	srcDir, repDir := filepath.Join(srcMnt, sc), filepath.Join(repMnt, sc)
	t.Cleanup(func() {
		removeScenario(t, srcMnt, srcDir, "snaps")
		removeScenario(t, repMnt, repDir, "root/complete", "root/rehearsal")
	})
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
	e.lr = &localRemote{e: e, m: mods{Full: true}} // the operator has started the first full send
	e.repD.Remote = e.lr
	e.bt = &killRecvBtrfs{realBtrfs: e.repD.Btrfs.(*realBtrfs)}
	e.repD.Btrfs = e.bt
	e.snapState()
	logf(t, "scenario %s ready", sc)
	return e
}

func (e *realEnv) snapState() { e.versions[treeDigest(e.t, e.srcCfg.StatePath)] = true }

// mutate rewrites eight files: an incremental stream of about 8 MiB, larger than
// every fault's byte offset, so a fault cannot land after the end of the data.
func (e *realEnv) mutate() {
	for i := 0; i < 8; i++ {
		b := make([]byte, 1<<20)
		_, _ = rand.Read(b)
		if err := os.WriteFile(filepath.Join(e.srcCfg.StatePath, fmt.Sprintf("f%02d", i)), b, 0o644); err != nil {
			e.t.Fatal(err)
		}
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
func (e *realEnv) invariants(step string, passed bool) {
	e.t.Helper()
	logf(e.t, "invariants after %s", step)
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
			// an incomplete receive: allowed to exist after a failed pass (it is
			// swept by the next one), never after a successful pass
			if passed {
				e.t.Fatalf("%s: complete/%s is unrecorded after a successful pass", step, x.Name())
			}
			continue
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
	logf(e.t, "pass (expected to succeed): %s", step)
	if err := e.pull(); err != nil {
		e.t.Fatalf("%s: the pass failed: %v", step, err)
	}
	e.invariants(step, true)
}

func (e *realEnv) mustFail(step string) error {
	e.t.Helper()
	logf(e.t, "pass (expected to fail): %s", step)
	err := e.pull()
	if err == nil {
		e.t.Fatalf("%s: the pass was accepted (fault fired: %v, receiver fault fired: %v)", step, e.lr.f.fired, e.bt.fired)
	}
	logf(e.t, "failed as expected: %v", err)
	e.invariants(step, false)
	return err
}

// A receive that failed after it began leaves a subvolume in complete/ that is
// writable and carries no received identifier (observed, run 5). It is not in the
// record; the next pass's sweep deletes exactly that. Only for faults that cut
// the stream after the header (a cut in the header never starts a receive).
func (e *realEnv) leftoverIsAWritableSubvolumeWithNoReceivedUUID(fault string) {
	e.t.Helper()
	ents, _ := os.ReadDir(e.repCfg.complete())
	rec, _ := loadComplete(e.repCfg)
	named := map[string]bool{}
	for _, x := range rec.Entries {
		named[x.ID] = true
	}
	var left []string
	for _, x := range ents {
		if !named[x.Name()] {
			left = append(left, x.Name())
		}
	}
	if fault == "truncate-in-header" {
		if len(left) != 0 {
			e.t.Fatalf("a cut in the header left %v", left)
		}
		return
	}
	if len(left) != 1 {
		e.t.Fatalf("%s: expected exactly one unrecorded leftover, got %v", fault, left)
	}
	info, err := e.repD.Btrfs.Info(context.Background(), filepath.Join(e.repCfg.complete(), left[0]))
	if err != nil || info.ReadOnly || info.ReceivedUUID != "" {
		e.t.Fatalf("%s: the leftover is not a writable subvolume without a received identifier: %+v %v", fault, info, err)
	}
	logf(e.t, "leftover %s is writable with no received identifier, and not in the record; the next pass sweeps it", left[0])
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
	fired        bool // the fault really happened: data was cut, or the sender was killed mid-stream
}

type localRemote struct {
	e      *realEnv
	m      mods // the replica's modes: final, full
	f      faults
	header sendHeader
	calls  []string
}

func (l *localRemote) cmd(ctx context.Context, sub, arg string) *exec.Cmd {
	c := exec.CommandContext(ctx, l.e.bin, "-config", l.e.srcPath, sub)
	c.WaitDelay = 5 * time.Second
	c.Env = append(os.Environ(), "SSH_ORIGINAL_COMMAND="+arg)
	return c
}

func (l *localRemote) Send(ctx context.Context, parent string) (io.ReadCloser, error) {
	l.calls = append(l.calls, "send "+parent)
	c := l.cmd(ctx, "send", l.m.prefix()+parent)
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	ss := &sshStream{rc: out, cmd: c}
	c.Stderr = &limitWriter{w: &ss.err, left: 64 << 10, soft: true} // as sshRemote does; the design does not rely on it
	if err := c.Start(); err != nil {
		return nil, err
	}
	l.f.fired = false
	l.header = sendHeader{}
	return &faultStream{inner: ss, l: l}, nil
}

func (l *localRemote) Confirm(ctx context.Context, id string) error {
	l.calls = append(l.calls, "confirm "+id)
	var stdout bytes.Buffer
	c := l.cmd(ctx, "confirm", mods{Final: l.m.Final}.prefix()+id)
	c.Stdout = &stdout // stderr is deliberately not captured: the refusal must arrive in-band
	if err := c.Run(); err != nil {
		return refusalFrom(stdout.String(), fmt.Errorf("%w", err))
	}
	return nil
}

func (l *localRemote) Manifest(ctx context.Context) ([]byte, error) {
	arg := ""
	if l.m.Final {
		arg = "final"
	}
	var stdout bytes.Buffer
	c := l.cmd(ctx, "manifest", arg)
	c.Stdout = &stdout
	if err := c.Run(); err != nil {
		return nil, refusalFrom(stdout.String(), err)
	}
	return stdout.Bytes(), nil
}

type faultStream struct {
	inner  *sshStream
	l      *localRemote
	n      int
	line   []byte
	seen   bool
	probed bool
}

func (s *faultStream) Read(b []byte) (int, error) {
	f := &s.l.f
	if f.truncateAt > 0 && s.n >= f.truncateAt {
		// the cut: one more byte from the real stream proves there was something to cut
		if !s.probed {
			s.probed = true
			var one [1]byte
			if k, _ := s.inner.Read(one[:]); k > 0 {
				f.fired = true
			}
		}
		return 0, io.EOF
	}
	if f.truncateAt > 0 && len(b) > f.truncateAt-s.n {
		b = b[:f.truncateAt-s.n]
	}
	n, err := s.inner.Read(b)
	s.n += n
	if !s.seen {
		s.line = append(s.line, b[:n]...)
		if i := bytes.IndexByte(s.line, '\n'); i >= 0 {
			s.seen = true
			if h, _, herr := splitHeader(string(s.line[:i+1])); herr == nil {
				s.l.header = h
				if f.atHeader != nil {
					f.atHeader(h)
				}
			}
		}
	}
	if f.killSenderAt > 0 && s.n >= f.killSenderAt && err == nil {
		_ = s.inner.cmd.Process.Kill()
		f.killSenderAt = 0
		f.fired = true
	}
	return n, err
}
func (s *faultStream) Close() error { return s.inner.Close() }
func (s *faultStream) Abort()       { s.inner.Abort() }

// killRecvBtrfs kills the real btrfs receive after `after` bytes.
type killRecvBtrfs struct {
	*realBtrfs
	after int
	fired bool
}

func (k *killRecvBtrfs) Receive(ctx context.Context, dir string, r io.Reader) error {
	if k.after == 0 {
		return k.realBtrfs.Receive(ctx, dir, r)
	}
	ctx2, cancel := context.WithCancel(ctx)
	defer cancel()
	c := exec.CommandContext(ctx2, k.bin, "receive", dir)
	c.WaitDelay = 5 * time.Second
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	if n, _ := io.CopyN(in, r, int64(k.after)); n == int64(k.after) {
		k.fired = true
	}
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
		fired func(e *realEnv) bool
	}
	faultsList := []fault{
		{"truncate", func(e *realEnv) { e.lr.f.truncateAt = 3 << 20 }, func(e *realEnv) { e.lr.f.truncateAt = 0 }, func(e *realEnv) bool { return e.lr.f.fired }},
		{"truncate-in-header", func(e *realEnv) { e.lr.f.truncateAt = 40 }, func(e *realEnv) { e.lr.f.truncateAt = 0 }, func(e *realEnv) bool { return e.lr.f.fired }},
		{"kill-sender", func(e *realEnv) { e.lr.f.killSenderAt = 3 << 20 }, func(e *realEnv) { e.lr.f.killSenderAt = 0 }, func(e *realEnv) bool { return e.lr.f.fired }},
		{"kill-receiver", func(e *realEnv) { e.bt.after = 3 << 20 }, func(e *realEnv) { e.bt.after = 0 }, func(e *realEnv) bool { return e.bt.fired }},
	}
	for _, f := range faultsList {
		f := f
		t.Run(f.name+"/full", func(t *testing.T) {
			e := newReal(t)
			f.apply(e)
			e.mustFail("faulty full send")
			if !f.fired(e) {
				t.Fatalf("the %s fault never fired: this case proved nothing", f.name)
			}
			if len(e.completeIDs()) != 0 {
				t.Fatalf("a partial joined the set: %v", e.completeIDs())
			}
			e.leftoverIsAWritableSubvolumeWithNoReceivedUUID(f.name)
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
			if !f.fired(e) {
				t.Fatalf("the %s fault never fired: the incremental stream was shorter than the cut", f.name)
			}
			if h := e.lr.header; h.ID != "" && h.Parent == "none" {
				t.Fatalf("the faulty pass was a full send: %+v", h)
			}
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
	hookRan := false
	e.lr.f.atHeader = func(h sendHeader) {
		hookRan = true
		out, err := tc("btrfs", "subvolume", "delete", filepath.Join(e.srcCfg.SnapshotsPath, first)).CombinedOutput()
		delErr = err
		t.Logf("deleting the parent of a live send: err=%v output=%q", err, strings.TrimSpace(string(out)))
	}
	err := e.pull()
	e.invariants("delete parent", err == nil)
	t.Logf("pass result with the parent deleted mid-stream: %v (delete error: %v)", err, delErr)
	if !hookRan {
		t.Fatal("the parent was never deleted: this case proved nothing")
	}
	if delErr == nil && err == nil {
		t.Fatal("the parent of a live send was deleted and the pass was still accepted")
	}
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
	// a deliberately small filesystem of its own (the script's third image), so no cleanup
	// elsewhere can free the room this case takes away
	e := newRealOn(t, envOr(t, "STATESHIP_REAL_SRC"), envOr(t, "STATESHIP_REAL_FULL"), needBytes, 64<<20)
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
		filled = tc("fallocate", "-l", strconv.FormatUint(size, 10), filler).Run() == nil
	}
	if !filled {
		t.Fatal("could not fill the replica image")
	}
	small := *e.repCfg
	small.FullSendBytes, small.FloorBytes = 0, 0
	e.repCfg = &small
	e.repD.Now = e.clk.Now
	if err := e.mustFail("replica full"); !strings.Contains(err.Error(), "No space left") {
		t.Fatalf("the failure was not ENOSPC (the fill did not bite): %v", err)
	}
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
	// the last received, by the record's sequence, before the third pass (retention may
	// prune an older one of the same four-hour window after it: read the record first)
	before, _ := listComplete(e.repCfg)
	lastReceived := before[len(before)-1].ID
	if lastReceived == first {
		t.Fatalf("the second pass is not the last received: %+v", before)
	}
	e.mutate()
	e.mustPass("third")
	if e.lr.header.Parent != lastReceived {
		t.Fatalf("third pass parent %s, last received before it %s", e.lr.header.Parent, lastReceived)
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

// asPG runs a PostgreSQL program as the unprivileged user, with a deadline that
// kills it and names it. Its output goes to a pipe that no server inherits (a
// server started by pg_ctl must be given -l, or CombinedOutput waits for it to exit).
func (p *pgEnv) asPG(name string, args ...string) *exec.Cmd {
	full := append([]string{"--reuid", strconv.Itoa(int(p.uid)), "--regid", strconv.Itoa(int(p.gid)), "--clear-groups", "--", filepath.Join(p.bin, name)}, args...)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	_ = cancel // released with the timeout: a leak of at most two minutes per command
	c := exec.CommandContext(ctx, "setpriv", full...)
	c.WaitDelay = 5 * time.Second
	fmt.Fprintf(os.Stderr, "%s run (as pg, 2m limit) %s %s\n", time.Now().Format("15:04:05.000"), name, strings.Join(args, " "))
	return c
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
	// NixOS links postgresql.conf into /nix/store; with a PostgreSQL from the store do the same,
	// and allow exactly that link by name
	sample, _ := filepath.EvalSymlinks(filepath.Join(pg.bin, "..", "share", "postgresql", "postgresql.conf.sample"))
	if strings.HasPrefix(sample, "/nix/store/") {
		conf := filepath.Join(data, "postgresql.conf")
		_ = os.Remove(conf)
		if err := os.Symlink(sample, conf); err != nil {
			t.Fatal(err)
		}
		e.srcCfg.AllowStoreLinks = []string{"pg/data/postgresql.conf"}
		if err := SaveConfigForTest(e.srcPath, e.srcCfg); err != nil {
			t.Fatal(err)
		}
		logf(t, "postgresql.conf in the data directory is a link into the store: %s", sample)
	} else {
		logf(t, "no store-linked postgresql.conf in this run (the PostgreSQL is not from /nix/store)")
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
	if out, err := pg.asPG("pg_ctl", "-w", "-D", data, "-m", "fast", "-l", filepath.Join(pg.sock, "log"), "restart", "-o", opts).CombinedOutput(); err != nil {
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

// rehearsalPostgres lists the processes of a PostgreSQL started on a rehearsal copy (their
// command line names the copy under the replica filesystem). None may survive a stop or a
// sweep.
func rehearsalPostgres(t *testing.T) []string {
	scratch := os.Getenv("STATESHIP_REAL_SCRATCH")
	ents, _ := os.ReadDir("/proc")
	var found []string
	for _, x := range ents {
		if _, err := strconv.Atoi(x.Name()); err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + x.Name() + "/cmdline")
		if err != nil || len(b) == 0 {
			continue
		}
		cl := strings.ReplaceAll(string(b), "\x00", " ")
		if strings.Contains(cl, "postgres") && strings.Contains(cl, scratch+"/mnt-rep") && strings.Contains(cl, "/rehearsal/") {
			found = append(found, x.Name()+": "+cl)
		}
	}
	return found
}

func netnsExists(t *testing.T, name string) bool {
	out, _ := tc("ip", "netns", "list").Output()
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Fields(l); len(f) > 0 && f[0] == name {
			return true
		}
	}
	return false
}

func TestRealRehearsal(t *testing.T) {
	e, pg, marker := rehearsalFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute) // a tiny cluster: minutes, not the production budget
	defer cancel()
	e.repCfg.RecoveryTimeout, e.repCfg.StructureTimeout = 2*time.Minute, 2*time.Minute
	logf(t, "the rehearsal case has an 8 minute budget")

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
	logf(t, "positive control done; rehearsing")
	if err := Rehearse(ctx, e.repCfg, e.repD); err != nil {
		t.Fatalf("rehearsal: %v", err)
	}
	st := loadStatus(t, e)
	if st.Rehearsal == nil || st.Rehearsal.Result != "pass" || st.Rehearsal.SnapshotID != newest {
		t.Fatalf("%+v", st.Rehearsal)
	}
	t.Logf("rehearsal checks: %+v", st.Rehearsal.Checks)
	if fi, err := os.Lstat(filepath.Join(e.repCfg.complete(), newest, "pg", "data", "postgresql.conf")); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		// the link was in the state and was allowed by name; without the allow-list it is refused
		noAllow := *e.srcCfg
		noAllow.AllowStoreLinks = nil
		if err := CheckStanding(ctx, &noAllow, e.srcD); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("the store link was not refused without its allow-list entry: %v", err)
		}
		logf(t, "the store-linked postgresql.conf is refused without the allow-list and was set aside in the rehearsal's copy")
	}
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
	if left := rehearsalPostgres(t); len(left) != 0 {
		t.Fatalf("a PostgreSQL of the rehearsal survived its stop: %v", left)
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
	defer func() { _ = tc("btrfs", "subvolume", "delete", w).Run() }()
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
		return tc("ip", "netns", "exec", e.repCfg.netns(), "setpriv", "--reuid", strconv.Itoa(int(pg.uid)), "--regid", strconv.Itoa(int(pg.gid)), "--clear-groups", "--",
			"timeout", "8", "bash", "-c", "exec 3<>/dev/tcp/"+addr).Run()
	}
	if err := probe("127.0.0.1/" + strconv.Itoa(hostPort)); err == nil {
		t.Fatal("a connect from inside the namespace reached a listener on the host's loopback")
	}
	if err := probe("192.0.2.1/80"); err == nil {
		t.Fatal("a connect from inside the namespace to an outside address succeeded")
	}
	routes, _ := tc("ip", "-n", e.repCfg.netns(), "route", "show").Output()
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
	child := tc(os.Args[0], "-test.run", "^TestRealChildRehearse$", "-test.v")
	child.Stdout, child.Stderr = os.Stderr, os.Stderr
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
	pidsOut, _ := tc("ip", "netns", "pids", e.repCfg.netns()).Output()
	pids := strings.Fields(string(pidsOut))
	if len(pids) == 0 {
		_ = child.Process.Kill()
		t.Fatal("no PostgreSQL process in the namespace: nothing to leak")
	}
	_ = child.Process.Kill() // SIGKILL: no defer runs
	_, _ = child.Process.Wait()
	// what a killed rehearsal leaves
	if len(rehearsalPostgres(t)) == 0 {
		t.Fatal("expected the killed rehearsal's PostgreSQL to be still running before the sweep")
	}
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
	if left := rehearsalPostgres(t); len(left) != 0 {
		t.Fatalf("a PostgreSQL survived the sweep and the rehearsal that followed: %v", left)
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

// W3: a source with no confirmed history never starts a full send by itself
func TestRealNoAutomaticFullSend(t *testing.T) {
	e := newReal(t)
	e.lr.m.Full = false
	mustRefuse(t, e.mustFail("the first pull, with no operator's leave"), CodeNoHistory)
	if len(e.sourceIDs()) != 0 || len(e.completeIDs()) != 0 {
		t.Fatalf("something was made: %v %v", e.sourceIDs(), e.completeIDs())
	}
	e.lr.m.Full = true
	e.mustPass("the operator's full send")
	e.lr.m.Full = false
	e.mutate()
	e.clk.Advance(5 * time.Hour)
	e.mustPass("an incremental pass needs no leave")
	// with history, a full send by itself is allowed (the reaper took the parent)
	var st syscall.Statfs_t
	_ = syscall.Statfs(e.srcCfg.SnapshotsPath, &st)
	tight := *e.srcCfg
	tight.FloorBytes, tight.ReapMarginBytes = (st.Bavail*uint64(st.Bsize))+(1<<20), 1<<20
	_ = Reap(context.Background(), &tight, e.srcD)
	e.mutate()
	e.clk.Advance(5 * time.Hour)
	e.mustPass("a full send from a source that has history")
	if e.lr.header.Parent != "none" {
		t.Fatalf("expected a full send: %+v", e.lr.header)
	}
	// a lost record is no history
	_ = os.Remove(filepath.Join(e.srcCfg.SnapshotsPath, recordName))
	e.mutate()
	e.clk.Advance(5 * time.Hour)
	mustRefuse(t, e.mustFail("a source whose record was lost"), CodeNoHistory)
}

// W1 and W2 with the real binary: the freeze refuses, the final pass overrides it and
// pins on both hosts, retention and the reaper leave the pinned snapshot alone
func TestRealFreezeFinalPassAndPin(t *testing.T) {
	e := newReal(t)
	freeze := filepath.Join(filepath.Dir(e.srcCfg.StatePath), "freeze")
	e.srcCfg.FreezeFile, e.repCfg.FreezeFile = freeze, freeze
	if err := SaveConfigForTest(e.srcPath, e.srcCfg); err != nil {
		t.Fatal(err)
	}
	repCfgPath := filepath.Join(filepath.Dir(e.srcCfg.StatePath), "rep.json")
	e.repCfg.KeepFourHourly, e.repCfg.KeepDaily = 1, 1
	if err := SaveConfigForTest(repCfgPath, e.repCfg); err != nil {
		t.Fatal(err)
	}
	e.mustPass("a pass before the freeze")
	if err := os.WriteFile(freeze, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// the source's own commands, as real processes
	for _, sub := range []string{"reap"} {
		out, err := exec.Command(e.bin, "-config", e.srcPath, sub).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "frozen") {
			t.Fatalf("%s while frozen: %v %s", sub, err, out)
		}
	}
	e.clk.Advance(5 * time.Hour)
	e.mutate()
	mustRefuse(t, e.mustFail("a pass of a frozen source (no override)"), CodeFrozen)
	// the replica's commands, through Run
	code := Run(context.Background(), []string{"-config", repCfgPath, "pull"}, func(string) string { return "" }, e.repD, io.Discard, io.Discard)
	if code == 0 {
		t.Fatal("the replica's pull ran while frozen")
	}
	// the final pass
	e.lr.m.Final = true
	e.repD.Final = true
	code = Run(context.Background(), []string{"-config", repCfgPath, "-override-freeze", "pull"}, func(string) string { return "" }, e.repD, os.Stderr, os.Stderr)
	if code != 0 {
		t.Fatal("the final pass was refused")
	}
	e.invariants("final pass", true)
	ents, _ := listComplete(e.repCfg)
	final := ents[len(ents)-1]
	if !final.Pinned {
		t.Fatalf("not pinned on receipt: %+v", final)
	}
	rec, _ := loadRecord(e.srcCfg, e.clk.Now())
	if s := rec.find(final.ID); s == nil || !s.Pinned {
		t.Fatalf("not pinned on the source: %+v", rec.Snapshots)
	}
	// unfreeze; later passes, the reaper and retention leave it alone
	_ = os.Remove(freeze)
	e.lr.m.Final, e.repD.Final = false, false
	for i := 0; i < 3; i++ {
		e.mutate()
		e.clk.Advance(5 * time.Hour)
		e.mustPass("a pass after the switch")
	}
	var st syscall.Statfs_t
	_ = syscall.Statfs(e.srcCfg.SnapshotsPath, &st)
	tight := *e.srcCfg
	tight.FloorBytes, tight.ReapMarginBytes = (st.Bavail*uint64(st.Bsize))+(1<<20), 1<<20
	_ = Reap(context.Background(), &tight, e.srcD)
	if _, err := os.Stat(filepath.Join(e.srcCfg.SnapshotsPath, final.ID)); err != nil {
		t.Fatal("the reaper dropped the pinned snapshot on the source")
	}
	if _, err := os.Stat(filepath.Join(e.repCfg.complete(), final.ID)); err != nil {
		t.Fatal("retention pruned the pinned snapshot on the replica")
	}
	// the switch program unpins it with the real binary, locally
	if out, err := exec.Command(e.bin, "-config", e.srcPath, "unpin", final.ID).CombinedOutput(); err != nil {
		t.Fatalf("unpin: %v %s", err, out)
	}
	if err := SetCompletePin(e.repCfg, final.ID, false); err != nil {
		t.Fatal(err)
	}
	e.mutate()
	e.clk.Advance(5 * time.Hour)
	e.mustPass("a pass after the unpin")
}

// mustRefuse: the pass was refused by the source with this code, which reached the
// replica in-band over a transport that does not deliver the source's stderr.
func mustRefuse(t *testing.T, err error, code string) {
	t.Helper()
	var ref *Refusal
	if !errors.As(err, &ref) || ref.Code != code || ref.Text == "" {
		t.Fatalf("expected the source's typed refusal %q with a text, got: %v", code, err)
	}
	logf(t, "the source refused, code %s: %s", ref.Code, ref.Text)
}

// What `btrfs receive` itself does with a stream that stops at a command boundary
// (the END command removed): measured, not assumed. The design does not rest on
// the answer (the trailer), but the answer is recorded in docs/reference/STATE-SHIP.md.
func TestRealReceiveAtACommandBoundary(t *testing.T) {
	e := newReal(t)
	srcDir := filepath.Dir(e.srcCfg.StatePath)
	snap := filepath.Join(srcDir, "exp-snap")
	sh(t, "btrfs", "subvolume", "snapshot", "-r", e.srcCfg.StatePath, snap)
	full := filepath.Join(srcDir, "exp.stream")
	f, err := os.Create(full)
	if err != nil {
		t.Fatal(err)
	}
	c := tc("btrfs", "send", "--compressed-data", snap)
	c.Stdout = f
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	fi, _ := os.Stat(full)
	recvInto := func(label string, stream string, size int64) {
		dir := filepath.Join(e.repCfg.ReplicaRoot, label)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		in, _ := os.Open(stream)
		defer in.Close()
		r := tc("btrfs", "receive", dir)
		r.Stdin = io.LimitReader(in, size)
		var out bytes.Buffer
		r.Stdout, r.Stderr = &out, &out
		rerr := r.Run()
		info, ierr := e.repD.Btrfs.Info(context.Background(), filepath.Join(dir, "exp-snap"))
		logf(t, "OBSERVED %s: stream %d bytes: btrfs receive exit: %v; output %q; subvolume: info %+v err %v", label, size, rerr, strings.TrimSpace(out.String()), info, ierr)
	}
	recvInto("whole", full, fi.Size())
	recvInto("no-end-cmd", full, fi.Size()-10) // the END command is a 10 byte header with no payload
	recvInto("mid-command", full, fi.Size()-5)
	if fi.Size() < 1000 {
		t.Fatal("the stream is implausibly small")
	}
}

// D: what the file walks cost. A tree of known size is walked on a read-only snapshot, as a send
// does, and the rate is logged so a 300 GiB tree can be estimated from its file count: the
// cost is per file (an open and an ioctl, and a directory entry), not per byte.
func TestRealStandingWalkCost(t *testing.T) {
	e := newReal(t)
	const dirs, per = 200, 150 // 30000 small files
	for i := 0; i < dirs; i++ {
		d := filepath.Join(e.srcCfg.StatePath, fmt.Sprintf("d%03d", i))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < per; j++ {
			if err := os.WriteFile(filepath.Join(d, fmt.Sprintf("f%03d", j)), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	snap := filepath.Join(filepath.Dir(e.srcCfg.StatePath), "cost-snap")
	sh(t, "btrfs", "subvolume", "snapshot", "-r", e.srcCfg.StatePath, snap)
	defer exec.Command("btrfs", "subvolume", "delete", snap).Run()
	start := time.Now()
	bad := snapshotProblems(e.srcD, snap, e.srcCfg.StatePath, nil)
	took := time.Since(start)
	files := dirs*per + dirs + 16
	logf(t, "COST: the standing file walks (no-COW ioctl and symlink scan) of %d entries took %s: %.1f microseconds per entry; a tree of 1,000,000 entries would take about %s", files, took, float64(took.Microseconds())/float64(files), time.Duration(float64(took)/float64(files)*1e6))
	if len(bad) != 0 {
		t.Fatalf("%v", bad)
	}
	if took > 60*time.Second {
		t.Fatalf("the walk of %d entries took %s", files, took)
	}
}
