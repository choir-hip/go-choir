package stateship

// The second review (ship2): each test below failed before its change.
//   A  receive returns at END before the trailer arrives: verify before close
//   B  a pin is made when a final is CONFIRMED, at most one pin; the peer's key cannot accumulate pins
//   C  confirm drops only what is older, never what is newer or in flight
//   D  the standing walk runs on the read-only snapshot, not on live state
//   E  an incremental pass needs only the floor; prune runs before the space check
//   F  a transport failure before a header is not a parent failure

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A
func TestReceiveReturningAtENDBeforeTheTrailerArrivesIsAccepted(t *testing.T) {
	e := newEnv(t)
	e.bt.stopAtEnd = true
	e.remote.lateTrailer = 200 * time.Millisecond
	if err := pull(t, e); err != nil {
		t.Fatalf("a transfer whose trailer arrived after receive returned was rejected: %v", err)
	}
	if len(complete(e)) != 1 {
		t.Fatalf("complete %v", complete(e))
	}
}

func TestAStreamThatNeverEndsAfterEndIsKilledWithinTheGrace(t *testing.T) {
	old := drainGrace
	drainGrace = 150 * time.Millisecond
	defer func() { drainGrace = old }()
	e := newEnv(t)
	e.bt.stopAtEnd = true
	e.remote.lateTrailer = 5 * time.Second // the trailer does not come in time
	start := time.Now()
	err := pull(t, e)
	if err == nil {
		t.Fatal("accepted without a trailer")
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("not bounded: %v", time.Since(start))
	}
	if len(complete(e)) != 0 {
		t.Fatal("complete")
	}
}

// B
func finalSendBare(t *testing.T, e *env, parent string) string {
	t.Helper()
	var out bytes.Buffer
	if err := Send(context.Background(), e.src, e.srcD, "final full "+parent, &out); err != nil {
		t.Fatal(err)
	}
	return headerID(t, out.String())
}

func pinnedIDs(e *env) []string {
	r, _ := loadRecord(e.src, e.clk.Now())
	var out []string
	for _, s := range r.Snapshots {
		if s.Pinned {
			out = append(out, s.ID)
		}
	}
	return out
}

func TestBAFinalIsPinnedWhenConfirmedAndOnlyOnePinExists(t *testing.T) {
	e := newEnv(t)
	f1 := finalSendBare(t, e, "none")
	if len(pinnedIDs(e)) != 0 {
		t.Fatalf("pinned before it was confirmed: %v", pinnedIDs(e))
	}
	if err := Confirm(context.Background(), e.src, e.srcD, "final "+f1); err != nil {
		t.Fatal(err)
	}
	if got := pinnedIDs(e); len(got) != 1 || got[0] != f1 {
		t.Fatalf("pinned %v", got)
	}
	e.clk.Advance(time.Minute)
	f2 := finalSendBare(t, e, f1)
	if err := Confirm(context.Background(), e.src, e.srcD, "final "+f2); err != nil {
		t.Fatal(err)
	}
	if got := pinnedIDs(e); len(got) != 1 || got[0] != f2 {
		t.Fatalf("a new confirmed final must replace the old pin: %v", got)
	}
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) != 1 || got[0] != f2 {
		t.Fatalf("the old pin should have been dropped as older: %v", got)
	}
}

func TestBThePeersKeyCannotAccumulatePinsOrSnapshots(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 8; i++ {
		e.clk.Advance(time.Minute)
		finalSendBare(t, e, "none")
		if n := len(snapIDs(t, e.src.SnapshotsPath)); n > 2 {
			t.Fatalf("after %d finals the source holds %d snapshots", i+1, n)
		}
		if len(pinnedIDs(e)) != 0 {
			t.Fatalf("an unconfirmed final was pinned")
		}
	}
}

func TestBAnUnconfirmedFinalInFlightIsReplacedLikeAnyOther(t *testing.T) {
	e := newEnv(t)
	f1 := finalSendBare(t, e, "none")
	e.clk.Advance(time.Minute)
	n1 := headerID(t, mustSend(t, e, "none"))
	for _, id := range snapIDs(t, e.src.SnapshotsPath) {
		if id == f1 {
			t.Fatal("the stalled final stayed")
		}
	}
	_ = n1
}

func TestBTheReaperSaysWhenOnlyAPinIsLeft(t *testing.T) {
	e := newEnv(t)
	f := finalSendBare(t, e, "none")
	_ = Confirm(context.Background(), e.src, e.srcD, "final "+f)
	e.srcSys.free[e.src.SnapshotsPath] = 11 << 30
	err := Reap(context.Background(), e.src, e.srcD)
	if err == nil || !strings.Contains(err.Error(), "pinned") || !strings.Contains(err.Error(), f) {
		t.Fatalf("%v", err)
	}
}

// C
func TestCConfirmNeverDropsANewerOrInFlightSnapshot(t *testing.T) {
	e := newEnv(t)
	x := headerID(t, mustSend(t, e, "none"))
	_ = Confirm(context.Background(), e.src, e.srcD, x)
	e.clk.Advance(time.Minute)
	y := headerID(t, mustSend(t, e, x)) // y in flight, its send is over
	// a delayed or replayed confirm of x
	err := Confirm(context.Background(), e.src, e.srcD, x)
	var ref *Refusal
	if err != nil && !errors.As(err, &ref) {
		t.Fatalf("%v", err)
	}
	got := snapIDs(t, e.src.SnapshotsPath)
	haveY := false
	for _, id := range got {
		if id == y {
			haveY = true
		}
	}
	if !haveY {
		t.Fatalf("the replayed confirm deleted the newer snapshot: %v", got)
	}
}

func TestCConfirmOfASupersededSnapshotIsATypedNoop(t *testing.T) {
	e := newEnv(t)
	x := headerID(t, mustSend(t, e, "none"))
	_ = Confirm(context.Background(), e.src, e.srcD, x)
	e.clk.Advance(time.Minute)
	f := finalSendBare(t, e, x)
	_ = Confirm(context.Background(), e.src, e.srcD, "final "+f) // pins f; x is dropped as older
	e.clk.Advance(time.Minute)
	y := headerID(t, mustSend(t, e, f))
	_ = Confirm(context.Background(), e.src, e.srcD, y)
	// f is pinned and older than y: a late confirm of f changes nothing and says so
	err := Confirm(context.Background(), e.src, e.srcD, f)
	var ref *Refusal
	if !errors.As(err, &ref) || ref.Code != CodeSuperseded {
		t.Fatalf("%v", err)
	}
	if got := pinnedIDs(e); len(got) != 1 || got[0] != f {
		t.Fatalf("pins %v", got)
	}
}

// D
func TestDTheFileWalksRunOnTheSnapshotAndAFailingSnapshotIsDropped(t *testing.T) {
	e := newEnv(t)
	e.srcSys.nocow = []string{"x"}
	if _, err := sendTo(t, e, "none"); err == nil || !strings.Contains(err.Error(), "copy-on-write") {
		t.Fatalf("%v", err)
	}
	if len(snapIDs(t, e.src.SnapshotsPath)) != 0 {
		t.Fatal("a failing snapshot was kept")
	}
	r, _ := loadRecord(e.src, e.clk.Now())
	if len(r.Snapshots) != 0 {
		t.Fatalf("recorded %+v", r.Snapshots)
	}
	if len(e.srcSys.noCOWRoots) == 0 {
		t.Fatal("no walk")
	}
	for _, root := range e.srcSys.noCOWRoots {
		if root == e.src.StatePath || !strings.Contains(filepath.Base(root), "ss-") {
			t.Fatalf("the no-COW walk ran on %s, not on a snapshot", root)
		}
	}
	e.srcSys.nocow = nil
	e.srcSys.escRoots = nil
	if _, err := sendTo(t, e, "none"); err != nil {
		t.Fatal(err)
	}
	last := e.srcSys.escRoots[len(e.srcSys.escRoots)-1]
	if last[0] == e.src.StatePath || last[1] != e.src.StatePath {
		t.Fatalf("symlink walk root %q alias %q", last[0], last[1])
	}
}

// E
func TestEAnIncrementalPassNeedsOnlyTheFloor(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(5 * time.Hour)
	// below FullSendBytes + FloorBytes (110 GiB), above the floor (10 GiB)
	e.repSys.free[e.rep.ReplicaRoot] = 50 << 30
	if err := pull(t, e); err != nil {
		t.Fatalf("an incremental pass was refused for lack of full-send room: %v", err)
	}
	// a pass that must be full still needs the room, and says what would free it
	e.repSys.free[e.rep.ReplicaRoot] = 5 << 30
	e.clk.Advance(5 * time.Hour)
	err := pull(t, e)
	if err == nil || !strings.Contains(err.Error(), "free space") || !strings.Contains(err.Error(), "retention") {
		t.Fatalf("%v", err)
	}
}

func TestEPruneRunsBeforeTheSpaceCheck(t *testing.T) {
	e := newEnv(t)
	e.rep.KeepFourHourly, e.rep.KeepDaily = 1, 1
	for i := 0; i < 3; i++ {
		if err := pull(t, e); err != nil {
			t.Fatal(err)
		}
		e.clk.Advance(5 * time.Hour)
	}
	// retention allows fewer than the set holds only after a clock change: shrink it, then starve the pass
	e.rep.KeepFourHourly, e.rep.KeepDaily = 1, 1
	before := len(complete(e))
	e.repSys.free[e.rep.ReplicaRoot] = 1 << 30 // below even the floor
	_ = pull(t, e)
	if after := len(complete(e)); after > before {
		t.Fatal("grew")
	}
	if len(complete(e)) > 2 {
		t.Fatalf("the refused pass did not prune first: %v", complete(e))
	}
}

// F
func TestFTransportFailuresBeforeAHeaderAreNotParentFailures(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	first := complete(e)[0]
	e.remote.failSend = errors.New("ssh: connect to host: Connection timed out")
	for i := 0; i < parentFailLimit+2; i++ {
		e.clk.Advance(time.Minute)
		if err := pull(t, e); err == nil {
			t.Fatal("accepted")
		}
	}
	e.remote.failSend = nil
	e.remote.calls = nil
	e.clk.Advance(5 * time.Hour)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	if e.remote.calls[0] != "send "+first {
		t.Fatalf("a tunnel outage forced a full resend: %v", e.remote.calls)
	}
}

// non-blocking items taken now
func TestOnlyENOENTMeansASnapshotIsGone(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(e.rep.ReplicaRoot, "complete")
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if _, err := loadComplete(e.rep); err == nil {
		t.Fatal("a stat error other than ENOENT dropped the record's entry silently")
	}
}

func TestAChainThroughAnAllowedStoreLinkIsRefused(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "pg")
	_ = os.MkdirAll(data, 0o755)
	_ = os.Symlink("/nix/store/aaaaaaaa-conf/postgresql.conf", filepath.Join(data, "postgresql.conf"))
	allow := []string{"pg/postgresql.conf"}
	_ = os.Symlink("postgresql.conf", filepath.Join(data, "alias")) // resolves inside state, through the store link
	got, err := escapingSymlinks(root, "", allow)
	if err != nil || len(got) != 1 || filepath.Base(got[0]) != "alias" {
		t.Fatalf("%v %v", got, err)
	}
}

func TestTheReferenceCheckDoesNotPassOnNothing(t *testing.T) {
	e, snap := rehearseEnv(t)
	e.pg.queries = map[string][]string{} // no rows anywhere
	art := filepath.Join(snap, "artifacts")
	inst, _ := e.pg.Start(context.Background(), "x", 1)
	if _, err := ReferenceCheck(context.Background(), inst, art, "s", 1); err == nil {
		t.Fatal("0 objects, 0 captures, 0 computers passed")
	}
	if _, err := ReferenceCheck(context.Background(), inst, filepath.Join(snap, "no-such-artifacts"), "s", 1); err == nil {
		t.Fatal("an absent artifacts root passed")
	}
}

func TestMaintenanceTimersAreMatchedByExactName(t *testing.T) {
	cases := map[string]bool{
		"btrfs-balance.timer": true, "btrfs-defrag.timer": true,
		"load-balancer-check.timer": false, "defragmenter-of-cache.timer": false,
	}
	list := []string{"btrfs-balance.timer", "btrfs-defrag.timer"}
	for unit, want := range cases {
		if got := matchesMaintenance(unit, list); got != want {
			t.Errorf("%s: %v", unit, got)
		}
	}
	_ = syscall.EPERM
}
