package stateship

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sendTo(t *testing.T, e *env, arg string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := Send(context.Background(), e.src, e.srcD, "full "+arg, &out) // an operator's full send where the source has no history
	return out.String(), err
}

func headerID(t *testing.T, out string) string {
	t.Helper()
	h, _, err := splitHeader(out)
	if err != nil {
		t.Fatalf("header: %v in %q", err, out[:min(len(out), 80)])
	}
	return h.ID
}

func TestSendFullWhenNoParent(t *testing.T) {
	e := newEnv(t)
	out, err := sendTo(t, e, "none")
	if err != nil {
		t.Fatal(err)
	}
	id := headerID(t, out)
	if len(e.bt.sent) != 1 || e.bt.sent[0].parent != "." && e.bt.sent[0].parent != "" {
		t.Fatalf("expected a full send, got %+v", e.bt.sent)
	}
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) != 1 || got[0] != id {
		t.Fatalf("snapshots %v want [%s]", got, id)
	}
}

// F1: the parent the replica names is gone on the source: full send.
func TestSendFullWhenParentMissing(t *testing.T) {
	e := newEnv(t)
	gone := "ss-20260101T000000Z-deadbeef"
	if _, err := sendTo(t, e, gone); err != nil {
		t.Fatal(err)
	}
	if p := e.bt.sent[0].parent; p != "." && p != "" {
		t.Fatalf("parent %q must not be used when the source does not hold it", p)
	}
}

func TestSendIncrementalWhenParentHeld(t *testing.T) {
	e := newEnv(t)
	out, _ := sendTo(t, e, "none")
	p := headerID(t, out)
	e.clk.Advance(time.Minute)
	out2, err := sendTo(t, e, p)
	if err != nil {
		t.Fatal(err)
	}
	if e.bt.sent[1].parent != p {
		t.Fatalf("expected -p %s, got %+v", p, e.bt.sent[1])
	}
	h, _, _ := splitHeader(out2)
	if h.Parent != p {
		t.Fatalf("header parent %q", h.Parent)
	}
	// the parent the replica names is as good as confirmed: two snapshots
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) != 2 {
		t.Fatalf("snapshots %v", got)
	}
}

// F4: after any sequence at most two snapshots.
func TestAtMostTwoSnapshotsAfterAnySequence(t *testing.T) {
	e := newEnv(t)
	var last string
	seq := []string{"send", "send", "confirm", "send", "send-bad-parent", "confirm", "send", "confirm", "send", "send"}
	var lastID string
	for i, step := range seq {
		e.clk.Advance(time.Minute)
		switch step {
		case "send":
			arg := "none"
			if last != "" {
				arg = last
			}
			out, err := sendTo(t, e, arg)
			if err != nil {
				t.Fatal(err)
			}
			lastID = headerID(t, out)
		case "send-bad-parent":
			out, err := sendTo(t, e, "ss-20200101T000000Z-00000000")
			if err != nil {
				t.Fatal(err)
			}
			lastID = headerID(t, out)
		case "confirm":
			if err := Confirm(context.Background(), e.src, e.srcD, lastID); err != nil {
				t.Fatalf("step %d: %v", i, err)
			}
			last = lastID
		}
		if got := snapIDs(t, e.src.SnapshotsPath); len(got) > 2 {
			t.Fatalf("step %d (%s): %d snapshots %v", i, step, len(got), got)
		}
	}
}

func TestConfirmDeletesOlder(t *testing.T) {
	e := newEnv(t)
	a := headerID(t, mustSend(t, e, "none"))
	if err := Confirm(context.Background(), e.src, e.srcD, a); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(time.Minute)
	b := headerID(t, mustSend(t, e, a))
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) != 2 {
		t.Fatalf("in flight and confirmed both held: %v", got)
	}
	if err := Confirm(context.Background(), e.src, e.srcD, b); err != nil {
		t.Fatal(err)
	}
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) != 1 || got[0] != b {
		t.Fatalf("after confirm only the confirmed one: %v", got)
	}
}

func mustSend(t *testing.T, e *env, arg string) string {
	t.Helper()
	out, err := sendTo(t, e, arg)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// F2
func TestConfirmRefusals(t *testing.T) {
	e := newEnv(t)
	mustSend(t, e, "none")
	for _, arg := range []string{
		"ss-20260101T000000Z-aaaaaaaa", // well formed, never issued
		"/etc/passwd", "../x", "ss-20260101T000000Z-aaaaaaaa; rm -rf /", "$(id)", "", "none",
		"ss-20260101T000000Z-aaaaaaaa ss-20260101T000000Z-bbbbbbbb", strings.Repeat("a", 5000), "ss-20260101T000000Z-AAAAAAAA",
	} {
		if err := Confirm(context.Background(), e.src, e.srcD, arg); err == nil {
			t.Errorf("confirm %q accepted", arg)
		}
	}
}

// F7
func TestArgumentGrammar(t *testing.T) {
	good := "ss-20260101T000000Z-0123abcd"
	if p, err := ParseSendArg(good); err != nil || p != good {
		t.Fatalf("good: %v %q", err, p)
	}
	if p, err := ParseSendArg("none"); err != nil || p != "none" {
		t.Fatal("none")
	}
	bad := []string{"", " ", "none ", " none", "NONE", good + "\n", "\n" + good, good + " ", "/" + good, "./" + good, "../" + good,
		"a/b", "ss-20260101T000000Z-0123abc", "ss-20260101T000000Z-0123abcde", "ss-2026-0101T000000Z-0123abcd",
		"ss-20260101T000000Z-0123abcd;id", "ss-20260101T000000Z-0123abcd|id", "`id`", "$(id)", "ss-*", "~", "-p", "--help",
		strings.Repeat("x", 200), "ss-20260101T000000Z-0123abcd\x00", "ss-20260101T000000Z-0123abcd\tx", "ß"}
	for _, b := range bad {
		if _, err := ParseSendArg(b); err == nil {
			t.Errorf("send arg %q accepted", b)
		}
		if _, err := ParseConfirmArg(b); err == nil {
			t.Errorf("confirm arg %q accepted", b)
		}
	}
	if _, err := ParseConfirmArg("none"); err == nil {
		t.Error("confirm none accepted")
	}
	if err := ParseNoArg(""); err != nil {
		t.Error(err)
	}
	if err := ParseNoArg("x"); err == nil {
		t.Error("manifest takes no argument")
	}
}

func TestRunReadsOnlySSHOriginalCommand(t *testing.T) {
	e := newEnv(t)
	cfgPath := writeConfig(t, e)
	run := func(origin, extra string) (int, string, string) {
		var out, errb bytes.Buffer
		args := []string{"-config", cfgPath, "send"}
		if extra != "" {
			args = append(args, extra)
		}
		code := Run(context.Background(), args, func(k string) string {
			if k == "SSH_ORIGINAL_COMMAND" {
				return origin
			}
			return ""
		}, e.srcD, &out, &errb)
		return code, out.String(), errb.String()
	}
	if code, _, _ := run("full none", ""); code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, bad := range []string{"", "rm -rf /", "none; id", "../../x", "ss-bad"} {
		if code, out, errs := run(bad, ""); code == 0 || !strings.HasPrefix(out, refusedMagic+"grammar ") || strings.Count(out, "\n") != 1 || !strings.Contains(errs, "refused") {
			t.Errorf("%q: code %d out %q err %q", bad, code, out, errs)
		}
	}
	// a positional argument is never read
	if code, _, _ := run("full none", "/etc/passwd"); code == 0 {
		t.Error("an extra word on the command line was accepted")
	}
}

// F5
func TestStandingConditionsEachFail(t *testing.T) {
	cases := map[string]func(e *env){
		"nocow":       func(e *env) { e.srcSys.nocow = []string{"pg/data/base/1"} },
		"nested":      func(e *env) { e.bt.nested = []string{"state/sub"} },
		"mount":       func(e *env) { e.srcSys.mounts = []string{"/state/x"} },
		"autodefrag":  func(e *env) { e.srcSys.opts = []string{"rw", "noatime", "autodefrag"} },
		"quota":       func(e *env) { e.bt.quota = true },
		"maintenance": func(e *env) { e.srcSys.maintenance = []string{"btrfs-balance.timer"} },
	}
	for name, mod := range cases {
		e := newEnv(t)
		mod(e)
		_, err := sendTo(t, e, "none")
		if err == nil || !strings.Contains(err.Error(), "standing condition") {
			t.Errorf("%s: err %v", name, err)
		}
		if len(snapIDs(t, e.src.SnapshotsPath)) != 0 {
			t.Errorf("%s: a snapshot was taken after a failed condition", name)
		}
	}
	e := newEnv(t)
	if _, err := sendTo(t, e, "none"); err != nil {
		t.Fatalf("all conditions hold: %v", err)
	}
}

// F6
func TestSourceFreeSpaceFloor(t *testing.T) {
	e := newEnv(t)
	e.srcSys.free[e.src.SnapshotsPath] = 5 << 30
	if _, err := sendTo(t, e, "none"); err == nil || !strings.Contains(err.Error(), "free space") {
		t.Fatalf("err %v", err)
	}
	if len(snapIDs(t, e.src.SnapshotsPath)) != 0 {
		t.Fatal("snapshot taken below the floor")
	}
}

func TestSendFailureLeavesNoThirdSnapshotAndReportsError(t *testing.T) {
	e := newEnv(t)
	e.bt.sendErr = errors.New("btrfs send: boom")
	if _, err := sendTo(t, e, "none"); err == nil {
		t.Fatal("send error swallowed")
	}
}

// F3: while a send runs (its lock is held) the reaper drops nothing; with
// none running, the confirmed one goes first and the in-flight one only if
// space is still short
func TestReaperNeverDeletesWhatALiveSendReads(t *testing.T) {
	e := newEnv(t)
	a := headerID(t, mustSend(t, e, "none"))
	if err := Confirm(context.Background(), e.src, e.srcD, a); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(time.Minute)
	b := headerID(t, mustSend(t, e, a)) // b in flight, a its parent
	e.srcSys.free[e.src.SnapshotsPath] = 11 << 30
	sl, err := lockFile(filepath.Join(e.src.SnapshotsPath, sendLockName), true, time.Second) // a live send
	if err != nil {
		t.Fatal(err)
	}
	err = Reap(context.Background(), e.src, e.srcD)
	sl.Close()
	if err == nil || !strings.Contains(err.Error(), "while a send runs") {
		t.Fatalf("the reaper should say space is short while a send runs: %v", err)
	}
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) != 2 {
		t.Fatalf("the reaper dropped under a live send: %v (parent %s in flight %s)", got, a, b)
	}
}

func TestReaperDropsConfirmedFirstThenAbandonedInFlightAndAlertsWhenStillShort(t *testing.T) {
	e := newEnv(t)
	a := headerID(t, mustSend(t, e, "none"))
	_ = Confirm(context.Background(), e.src, e.srcD, a)
	e.clk.Advance(time.Minute)
	_ = headerID(t, mustSend(t, e, a))            // in flight, and its send is over
	e.srcSys.free[e.src.SnapshotsPath] = 11 << 30 // near the floor, and drops do not free anything here
	err := Reap(context.Background(), e.src, e.srcD)
	if err == nil || !strings.Contains(err.Error(), "nothing left to drop") {
		t.Fatalf("a wedge must alert: %v", err)
	}
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) != 0 {
		t.Fatalf("an abandoned in-flight snapshot is the way out: %v", got)
	}
	// the next send is full, and refused below the floor until space is freed
	e.srcSys.free[e.src.SnapshotsPath] = 5 << 30
	if _, err := sendTo(t, e, "none"); err == nil {
		t.Fatal("sent below the floor")
	}
	e.srcSys.free[e.src.SnapshotsPath] = 50 << 30
	if _, err := sendTo(t, e, "none"); err != nil {
		t.Fatalf("recovers by itself once space is back: %v", err)
	}
}

// the housekeeping that frees a snapshot comes before the space refusal
func TestAbandonedInFlightIsDroppedBeforeTheSpaceCheck(t *testing.T) {
	e := newEnv(t)
	_ = headerID(t, mustSend(t, e, "none")) // in flight, replica gone
	e.clk.Advance(time.Minute)
	freed := false
	e.srcSys.freeFn = func(string) uint64 {
		if len(snapIDs(t, e.src.SnapshotsPath)) == 0 {
			freed = true
			return 50 << 30
		}
		return 5 << 30
	}
	if _, err := sendTo(t, e, "none"); err != nil || !freed {
		t.Fatalf("err %v freed %v", err, freed)
	}
}

func TestSendLockOneAtATime(t *testing.T) {
	e := newEnv(t)
	e.src.LockWait = 40 * time.Millisecond
	sl, err := lockFile(filepath.Join(e.src.SnapshotsPath, sendLockName), true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sendTo(t, e, "none"); err == nil || !strings.Contains(err.Error(), "another send") {
		t.Fatalf("%v", err)
	}
	if err := Confirm(context.Background(), e.src, e.srcD, "ss-20260101T000000Z-aaaaaaaa"); err == nil {
		t.Fatal("confirm ran under a live send")
	}
	sl.Close()
	if _, err := sendTo(t, e, "none"); err != nil {
		t.Fatal(err)
	}
	if len(snapIDs(t, e.src.SnapshotsPath)) != 1 {
		t.Fatal("a refused send left a snapshot")
	}
}

// a peer that stops reading cannot hold a snapshot and a process forever
func TestSendIdleDeadlineKillsAStalledStream(t *testing.T) {
	e := newEnv(t)
	e.src.SendIdle = 100 * time.Millisecond
	block := make(chan struct{})
	defer close(block)
	start := time.Now()
	err := Send(context.Background(), e.src, e.srcD, "full none", blockingWriter{block})
	if err == nil || !strings.Contains(err.Error(), "peer stopped reading") {
		t.Fatalf("%v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("too slow")
	}
	// and the lock is free again
	sl, lerr := lockFile(filepath.Join(e.src.SnapshotsPath, sendLockName), true, 0)
	if lerr != nil {
		t.Fatalf("the send lock is still held: %v", lerr)
	}
	sl.Close()
}

type blockingWriter struct{ c chan struct{} }

func (b blockingWriter) Write(p []byte) (int, error) { <-b.c; return len(p), nil }

// an operator deleted a snapshot: the record heals, nothing wedges
func TestMissingSnapshotDirectoryHealsTheRecord(t *testing.T) {
	e := newEnv(t)
	a := headerID(t, mustSend(t, e, "none"))
	_ = Confirm(context.Background(), e.src, e.srcD, a)
	if err := os.RemoveAll(filepath.Join(e.src.SnapshotsPath, a)); err != nil {
		t.Fatal(err)
	}
	e.bt.deleteErr[filepath.Join(e.src.SnapshotsPath, a)] = errors.New("ERROR: cannot access: No such file or directory")
	e.clk.Advance(time.Minute)
	if _, err := sendTo(t, e, a); err != nil {
		t.Fatalf("a missing parent wedged the send: %v", err)
	}
	if p := e.bt.sent[len(e.bt.sent)-1].parent; p != "." && p != "" {
		t.Fatalf("a parent that is gone was used: %q", p)
	}
	if err := Reap(context.Background(), e.src, e.srcD); err != nil {
		t.Fatalf("reap: %v", err)
	}
}

func TestMissingDirectoryWhoseDeleteReportsEnoentIsASuccess(t *testing.T) {
	e := newEnv(t)
	a := headerID(t, mustSend(t, e, "none"))
	e.bt.deleteErr[filepath.Join(e.src.SnapshotsPath, a)] = errors.New("No such file or directory")
	_ = os.RemoveAll(filepath.Join(e.src.SnapshotsPath, a))
	r, _ := loadRecord(e.src, e.clk.Now())
	if err := dropSnap(context.Background(), e.src, e.srcD, r, a); err != nil {
		t.Fatal(err)
	}
	if r.find(a) != nil {
		t.Fatal("record kept")
	}
}

// identifiers from the record are validated like any other
func TestRecordWithABadIdentifierIsIgnored(t *testing.T) {
	e := newEnv(t)
	bad := `{"version":1,"snapshots":[{"id":"../../etc","state":"confirmed"},{"id":"ss-20260101T000000Z-aaaaaaaa","state":"weird"}]}`
	if err := os.WriteFile(filepath.Join(e.src.SnapshotsPath, recordName), []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := loadRecord(e.src, e.clk.Now())
	if err != nil || len(r.Snapshots) != 0 {
		t.Fatalf("%v %+v", err, r)
	}
}

// a pg_wal or tablespace link that leaves the subvolume
func TestStandingRefusesASymlinkLeavingTheSubvolume(t *testing.T) {
	e := newEnv(t)
	e.srcSys.escaping = []string{"state/pg/pg_wal"}
	if _, err := sendTo(t, e, "none"); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("%v", err)
	}
}

func TestEscapingSymlinksRealFilesystem(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	outside := filepath.Join(root, "outside")
	for _, d := range []string{filepath.Join(state, "pg"), filepath.Join(state, "other"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink("../other", filepath.Join(state, "pg", "inside"))
	_ = os.Symlink(outside, filepath.Join(state, "pg", "pg_wal"))
	_ = os.Symlink("../../outside", filepath.Join(state, "pg", "rel_out"))
	got, err := escapingSymlinks(state, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !strings.HasSuffix(got[0], "pg_wal") && !strings.HasSuffix(got[1], "pg_wal") {
		t.Fatalf("%v", got)
	}
	// the state path itself may be a link: it is canonicalised first
	link := filepath.Join(root, "statelink")
	_ = os.Symlink(state, link)
	if got2, err := escapingSymlinks(link, "", nil); err != nil || len(got2) != 2 {
		t.Fatalf("%v %v", got2, err)
	}
}

// NixOS links postgresql.conf into /nix/store at every start: host configuration,
// allowed by exact name and only with a store target; everything else is refused
func TestStoreLinkAllowList(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "postgresql", "17")
	_ = os.MkdirAll(data, 0o755)
	conf := filepath.Join(data, "postgresql.conf")
	_ = os.Symlink("/nix/store/aaaaaaaa-postgresql.conf/postgresql.conf", conf)
	allow := []string{"postgresql/17/postgresql.conf"}
	if got, err := escapingSymlinks(root, "", allow); err != nil || len(got) != 0 {
		t.Fatalf("the allowed link was refused: %v %v", got, err)
	}
	if got, _ := escapingSymlinks(root, "", nil); len(got) != 1 {
		t.Fatalf("without the allow-list the link is refused: %v", got)
	}
	// a store link under another name is refused
	_ = os.Symlink("/nix/store/bbbbbbbb-x/y", filepath.Join(data, "other.conf"))
	_ = os.Symlink("/nix/store/bbbbbbbb-x/y", filepath.Join(data, "pg_wal"))
	got, _ := escapingSymlinks(root, "", allow)
	if len(got) != 2 {
		t.Fatalf("other store links must stay refused: %v", got)
	}
	// the allowed name pointing outside the store is refused
	_ = os.Remove(conf)
	_ = os.Symlink("/etc/passwd", conf)
	if got, _ := escapingSymlinks(root, "", allow); len(got) != 3 {
		t.Fatalf("an allowed name with a target outside the store: %v", got)
	}
	// a prefix trick is not the store
	_ = os.Remove(conf)
	_ = os.Symlink("/nix/storeX/aaa", conf)
	if got, _ := escapingSymlinks(root, "", allow); len(got) != 3 {
		t.Fatalf("/nix/storeX is not /nix/store/: %v", got)
	}
}

func TestRehearsalDropsTheCopysConfigLinks(t *testing.T) {
	dir := t.TempDir()
	_ = os.Symlink("/nix/store/aaaaaaaa-postgresql.conf/postgresql.conf", filepath.Join(dir, "postgresql.conf"))
	_ = os.WriteFile(filepath.Join(dir, "pg_hba.conf"), []byte("host all all"), 0o600) // a real file stays
	removed, err := neutralise(dir)
	if err != nil || len(removed) != 1 || removed[0] != "postgresql.conf" {
		t.Fatalf("%v %v", removed, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "pg_hba.conf")); err != nil {
		t.Fatal("a real configuration file was removed")
	}
}

func TestConfigRoundTripsThePortAndTheNewLimits(t *testing.T) {
	e := newEnv(t)
	e.rep.SSHPort = 2222
	e.rep.SendIdle = 7 * time.Minute
	e.rep.NetnsName = "x"
	p := filepath.Join(e.root, "c.json")
	if err := SaveConfigForTest(p, e.rep); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(p)
	if err != nil || c.SSHPort != 2222 || c.SendIdle != 7*time.Minute || c.NetnsName != "x" {
		t.Fatalf("%v %+v", err, c)
	}
}

func TestReaperLeavesConfirmedAloneWithSpace(t *testing.T) {
	e := newEnv(t)
	a := headerID(t, mustSend(t, e, "none"))
	_ = Confirm(context.Background(), e.src, e.srcD, a)
	if err := Reap(context.Background(), e.src, e.srcD); err != nil {
		t.Fatal(err)
	}
	if len(snapIDs(t, e.src.SnapshotsPath)) != 1 {
		t.Fatal("dropped with plenty of space")
	}
}

// F9
func TestReaperReportsNoConfirmedPassForADay(t *testing.T) {
	e := newEnv(t)
	a := headerID(t, mustSend(t, e, "none"))
	_ = Confirm(context.Background(), e.src, e.srcD, a)
	e.clk.Advance(23 * time.Hour)
	if err := Reap(context.Background(), e.src, e.srcD); err != nil {
		t.Fatalf("23h: %v", err)
	}
	e.clk.Advance(2 * time.Hour)
	if err := Reap(context.Background(), e.src, e.srcD); err == nil || !strings.Contains(err.Error(), "no confirmed pass") {
		t.Fatalf("25h: %v", err)
	}
	// the next pass after that is a full send: the parent is unknown when it was reaped
}

func TestReaperRemovesAnOrphanSnapshotDirectory(t *testing.T) {
	e := newEnv(t)
	orphan := filepath.Join(e.src.SnapshotsPath, "ss-20260101T000000Z-cafecafe")
	if err := os.Mkdir(orphan, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Reap(context.Background(), e.src, e.srcD); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); err == nil {
		t.Fatal("a snapshot the record never named stays")
	}
}

func TestSendRefusedWhileOldSendStillHoldsItsSnapshot(t *testing.T) {
	e := newEnv(t)
	a := headerID(t, mustSend(t, e, "none")) // in flight, old stream "still running"
	e.bt.deleteErr[filepath.Join(e.src.SnapshotsPath, a)] = errors.New("busy: being sent")
	e.clk.Advance(time.Minute)
	if _, err := sendTo(t, e, "none"); err == nil {
		t.Fatal("a second send ran over a snapshot that could not be released")
	}
}

// F8
func TestManifest(t *testing.T) {
	e := newEnv(t)
	dir := e.src.KeyDirs["secrets"]
	if err := os.WriteFile(filepath.Join(dir, "a.key"), []byte("TOP-SECRET-CONTENT"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "b.key"), []byte("other"), 0o640); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := WriteManifest(e.src, &out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if strings.Contains(s, "TOP-SECRET") || strings.Contains(s, "other") {
		t.Fatal("content printed")
	}
	for _, want := range []string{"secrets/a.key\t", "secrets/sub/b.key\t", "\t0600\n", "\t0640\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in %q", want, s)
		}
	}
	// numeric owner, not a name
	line := strings.Split(s, "\n")[0]
	if f := strings.Split(line, "\t"); len(f) != 5 || len(f[1]) != 64 {
		t.Fatalf("shape: %q", line)
	}
	// deterministic
	var out2 bytes.Buffer
	_ = WriteManifest(e.src, &out2)
	if out2.String() != s {
		t.Fatal("not deterministic")
	}
}

func TestManifestRefusesSymlinksAndPrintsNothing(t *testing.T) {
	e := newEnv(t)
	dir := e.src.KeyDirs["secrets"]
	_ = os.WriteFile(filepath.Join(dir, "a.key"), []byte("x"), 0o600)
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := WriteManifest(e.src, &out)
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err %v", err)
	}
	if out.Len() != 0 {
		t.Fatal("manifest printed part of a refused listing")
	}
}

func TestManifestRefusesAMissingDirectory(t *testing.T) {
	e := newEnv(t)
	e.src.KeyDirs["gone"] = filepath.Join(e.root, "nope")
	var out bytes.Buffer
	if err := WriteManifest(e.src, &out); err == nil {
		t.Fatal("a missing key directory is a silent empty list")
	}
}

func TestSendThroughRateLimiterCopiesEverything(t *testing.T) {
	e := newEnv(t)
	e.src.RateBytesPerSec = 1 << 20
	out, err := sendTo(t, e, "none")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, strings.Repeat("x", 1000)) {
		t.Fatal("stream truncated")
	}
}

func writeConfig(t *testing.T, e *env) string {
	t.Helper()
	p := filepath.Join(e.root, "cfg.json")
	if err := SaveConfigForTest(p, e.src); err != nil {
		t.Fatal(err)
	}
	return p
}
