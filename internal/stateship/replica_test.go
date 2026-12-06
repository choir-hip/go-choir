package stateship

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

func pull(t *testing.T, e *env) error {
	t.Helper()
	return Pull(context.Background(), e.rep, e.repD)
}

// complete is the complete set: what the record names (and that exists).
func complete(e *env) []string {
	ents, _ := listComplete(e.rep)
	var out []string
	for _, x := range ents {
		out = append(out, x.ID)
	}
	sort.Strings(out)
	return out
}

// unrecorded are the directories in complete/ that the record does not name:
// incomplete receives, which are never a parent, a rehearsal target or counted.
func unrecorded(e *env) []string {
	named := map[string]bool{}
	for _, id := range complete(e) {
		named[id] = true
	}
	ents, _ := os.ReadDir(filepath.Join(e.rep.ReplicaRoot, "complete"))
	var out []string
	for _, x := range ents {
		if !named[x.Name()] {
			out = append(out, x.Name())
		}
	}
	return out
}

func status(t *testing.T, e *env) *Status {
	t.Helper()
	s, err := LoadStatus(filepath.Join(e.rep.ReplicaRoot, statusName))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPullFullThenIncremental(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	c := complete(e)
	if len(c) != 1 || len(unrecorded(e)) != 0 {
		t.Fatalf("complete %v unrecorded %v", c, unrecorded(e))
	}
	if e.remote.calls[0] != "send none" {
		t.Fatalf("calls %v", e.remote.calls)
	}
	// confirmed on the source: only the one snapshot there, and it is this one
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) != 1 || got[0] != c[0] {
		t.Fatalf("source %v replica %v", got, c)
	}
	e.clk.Advance(5 * time.Hour) // another four-hour window: the first is kept
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(e.remote.calls, ","), "send "+c[0]) {
		t.Fatalf("second pass did not name the newest complete: %v", e.remote.calls)
	}
	if len(complete(e)) != 2 {
		t.Fatalf("complete %v", complete(e))
	}
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) != 1 {
		t.Fatalf("source holds %v", got)
	}
}

// R1
func TestInterruptedReceiveLeavesPartialSweptNextPassNeverJoins(t *testing.T) {
	e := newEnv(t)
	e.bt.recvPartial = true
	if err := pull(t, e); err == nil {
		t.Fatal("an interrupted receive was reported as a pass")
	}
	if len(complete(e)) != 0 {
		t.Fatalf("partial joined the set: %v", complete(e))
	}
	if len(unrecorded(e)) != 1 {
		t.Fatalf("partial should stay detectable, unrecorded: %v", unrecorded(e))
	}
	if st := status(t, e); st.LastError == "" || !st.InProgressSince.IsZero() {
		t.Fatalf("status %+v", st)
	}
	e.bt.recvPartial = false
	e.clk.Advance(15 * time.Minute)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	// the sweep removed exactly the writable leftover, as a subvolume
	swept := 0
	for _, p := range e.bt.deleted {
		if filepath.Dir(p) == filepath.Join(e.rep.ReplicaRoot, "complete") {
			swept++
		}
	}
	if swept != 1 {
		t.Fatalf("the sweep should delete exactly the one leftover subvolume: %v", e.bt.deleted)
	}
	if len(unrecorded(e)) != 0 || len(complete(e)) != 1 {
		t.Fatalf("unrecorded %v complete %v", unrecorded(e), complete(e))
	}
}

// R2
func TestSenderZeroButReceiveFails(t *testing.T) {
	e := newEnv(t)
	e.bt.recvErr = os.ErrInvalid
	if err := pull(t, e); err == nil {
		t.Fatal("receive failure accepted")
	}
	if len(complete(e)) != 0 {
		t.Fatal("joined the set")
	}
	for _, c := range e.remote.calls {
		if strings.HasPrefix(c, "confirm") {
			t.Fatal("confirmed a snapshot that did not arrive")
		}
	}
}

// the stream is cut and the sender exits zero: receive gets a truncated stream
func TestCutStreamNeverJoins(t *testing.T) {
	e := newEnv(t)
	e.remote.cut = 40
	if err := pull(t, e); err == nil {
		t.Fatal("cut stream accepted")
	}
	if len(complete(e)) != 0 {
		t.Fatal("joined the set")
	}
}

// R3
func TestReceivedIdentifierMismatch(t *testing.T) {
	e := newEnv(t)
	e.bt.recvUUID = "someone-elses"
	err := pull(t, e)
	if err == nil || !strings.Contains(err.Error(), "identifier") {
		t.Fatalf("err %v", err)
	}
	if len(complete(e)) != 0 {
		t.Fatal("joined the set")
	}
	for _, c := range e.remote.calls {
		if strings.HasPrefix(c, "confirm") {
			t.Fatal("confirmed")
		}
	}
}

// R4
func TestReceivedSubvolumeNotReadOnly(t *testing.T) {
	e := newEnv(t)
	e.bt.recvRW = true
	err := pull(t, e)
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("err %v", err)
	}
	if len(complete(e)) != 0 {
		t.Fatal("joined the set")
	}
}

func TestConfirmFailureIsLoudAndNextPassRecovers(t *testing.T) {
	e := newEnv(t)
	e.remote.failConfirm = true
	if err := pull(t, e); err == nil {
		t.Fatal("confirm failure silent")
	}
	c := complete(e)
	if len(c) != 1 {
		t.Fatalf("the snapshot did arrive and stays: %v", c)
	}
	e.remote.failConfirm = false
	e.clk.Advance(15 * time.Minute)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	// the second pass named the first as its parent, which the source took as
	// confirmation; its own confirm then left the source holding only the new one
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) != 1 || got[0] != status(t, e).LastCompleteID {
		t.Fatalf("source %v", got)
	}
	if !strings.Contains(strings.Join(e.remote.calls, ","), "send "+c[0]) {
		t.Fatalf("the next pass did not name the unconfirmed snapshot as parent: %v", e.remote.calls)
	}
}

// R5
func TestReplicaFreeSpaceForAFullSend(t *testing.T) {
	e := newEnv(t)
	e.repSys.free[e.rep.ReplicaRoot] = 50 << 30
	err := pull(t, e)
	if err == nil || !strings.Contains(err.Error(), "free space") {
		t.Fatalf("err %v", err)
	}
	if len(e.remote.calls) != 0 {
		t.Fatalf("asked the source for a send with no room: %v", e.remote.calls)
	}
}

func TestHeaderParentMustBeOurs(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	// the source thinks a different parent
	if _, _, err := splitHeader("stateship-send 1 id=ss-20260101T000000Z-aaaaaaaa uuid=u parent=ss-20260101T000000Z-bbbbbbbb pin=0\nxx"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "garbage\n", "stateship-send 2 id=x uuid=u parent=none pin=0\n", "stateship-send 1 id=../x uuid=u parent=none pin=0\n", "stateship-send 1 id=ss-20260101T000000Z-aaaaaaaa uuid=u parent=none pin=2\n", "stateship-send 1 id=ss-20260101T000000Z-aaaaaaaa uuid=u parent=none\n",
		"stateship-send 1 id=ss-20260101T000000Z-aaaaaaaa uuid=u parent=../x pin=0\n", "stateship-send 1 id=ss-20260101T000000Z-aaaaaaaa uuid= parent=none pin=0\n",
		strings.Repeat("a", 1000)} {
		if _, _, err := splitHeader(bad); err == nil {
			t.Errorf("header %q accepted", bad)
		}
	}
}

// R6
func TestPruneKeepsSixFourHourlyAndThreeDailyNeverNewest(t *testing.T) {
	base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	const total = 5 * 24 * 4
	var entries []completeEntry
	for i := total - 1; i >= 0; i-- { // oldest first
		at := base.Add(-time.Duration(i) * 15 * time.Minute)
		entries = append(entries, completeEntry{ID: makeID(at, fmt.Sprintf("%08x", i)), Seq: int64(total - i), At: at, UUID: "u"})
	}
	newest := entries[len(entries)-1].ID
	del := PruneDelete(entries, 6, 3)
	delSet := map[string]bool{}
	for _, d := range del {
		delSet[d] = true
	}
	if delSet[newest] {
		t.Fatal("the newest was pruned")
	}
	var kept []completeEntry
	for _, e := range entries {
		if !delSet[e.ID] {
			kept = append(kept, e)
		}
	}
	if len(kept) < 7 || len(kept) > 9 {
		t.Fatalf("kept %d", len(kept))
	}
	if more := PruneDelete(kept, 6, 3); len(more) != 0 {
		t.Fatalf("not idempotent: %v", more)
	}
	if d := PruneDelete(entries[len(entries)-1:], 6, 3); len(d) != 0 {
		t.Fatal("the only snapshot pruned")
	}
}

// the newest is the last received, whatever the names and the clock say
func TestPruneNewestIsByReceiptNotByName(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	future := completeEntry{ID: makeID(at.AddDate(0, 0, 4), "00000001"), Seq: 1, At: at, UUID: "u"}
	last := completeEntry{ID: makeID(at, "00000002"), Seq: 2, At: at.Add(time.Hour), UUID: "u"}
	for _, d := range PruneDelete([]completeEntry{future, last}, 1, 1) {
		if d == last.ID {
			t.Fatal("the last received was pruned because its name sorts earlier")
		}
	}
}

// after a clock step backwards the next pass still names the last received as
// its parent (an incremental send), and the rehearsal proves it
func TestClockStepDoesNotBreakParentOrRehearsalTarget(t *testing.T) {
	e, _ := rehearseEnv(t)
	first := complete(e)[0]
	e.clk.Advance(-72 * time.Hour)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(e.remote.calls, ","), "send "+first) {
		t.Fatalf("after the step the pass was not incremental on %s: %v", first, e.remote.calls)
	}
	ents, _ := listComplete(e.rep)
	newest := ents[len(ents)-1].ID
	if newest == first {
		t.Fatal("the newest by receipt is the old one")
	}
	// the third pass names the second, though its name sorts before the first's
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(e.remote.calls, ","), "send "+newest) {
		t.Fatalf("parent not the last received: %v", e.remote.calls)
	}
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) > 2 {
		t.Fatalf("source %v", got)
	}
	if st := status(t, e); st.LastCompleteID == first {
		t.Fatal("status newest is stale")
	}
}

// a parent whose identifier the replica cannot vouch for is not announced
func TestParentWithoutItsReceivedIdentifierBecomesAFullSend(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	first := complete(e)[0]
	e.bt.mu.Lock()
	p := filepath.Join(e.rep.ReplicaRoot, "complete", first)
	i := e.bt.info[p]
	i.ReceivedUUID = "lost-by-a-plain-copy"
	e.bt.info[p] = i
	e.bt.mu.Unlock()
	e.clk.Advance(5 * time.Hour)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	if last := e.remote.calls[len(e.remote.calls)-3]; last != "send none" {
		t.Fatalf("calls %v", e.remote.calls)
	}
	if st := status(t, e); st.Note != "" && !strings.Contains(st.Note, "full send") {
		t.Fatalf("note %q", st.Note)
	}
}

// three passes in a row failing on one parent: the fourth is a full send
func TestRepeatedParentFailureFallsBackToAFullSend(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	first := complete(e)[0]
	e.bt.recvErr = errors.New("cannot find parent subvolume")
	for i := 0; i < parentFailLimit; i++ {
		e.clk.Advance(time.Minute)
		if err := pull(t, e); err == nil {
			t.Fatal("receive failure accepted")
		}
	}
	e.bt.recvErr = nil
	e.clk.Advance(time.Minute)
	n := len(e.remote.calls)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range e.remote.calls[n:] {
		if c == "send none" {
			found = true
		}
		if c == "send "+first {
			t.Fatal("named the failing parent a fourth time")
		}
	}
	if !found {
		t.Fatalf("calls %v", e.remote.calls[n:])
	}
	if st := status(t, e); st.ParentFailCount != 0 {
		t.Fatalf("%+v", st)
	}
}

// the order of receipt is recorded before the move; nothing unrecorded is complete
func TestUnrecordedDirectoryInCompleteIsSwept(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	stray := filepath.Join(e.rep.ReplicaRoot, "complete", "ss-20260101T000000Z-aaaaaaaa")
	if err := os.Mkdir(stray, 0o755); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(5 * time.Hour)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stray); err == nil {
		t.Fatal("an unrecorded directory stayed in the complete set")
	}
}

func TestPullPrunes(t *testing.T) {
	e := newEnv(t)
	e.rep.KeepFourHourly, e.rep.KeepDaily = 1, 1
	for i := 0; i < 4; i++ {
		if err := pull(t, e); err != nil {
			t.Fatal(err)
		}
		e.clk.Advance(5 * time.Hour)
	}
	got := complete(e)
	if len(got) == 0 || len(got) > 2 {
		t.Fatalf("complete after prune: %v", got)
	}
	// the newest is kept
	st := status(t, e)
	if got[len(got)-1] != st.LastCompleteID {
		t.Fatalf("newest %s not kept: %v", st.LastCompleteID, got)
	}
}

// R7
func TestStallKillsTransferAndLeavesPartialDetectable(t *testing.T) {
	e := newEnv(t)
	e.remote.stall = true
	start := time.Now()
	err := pull(t, e)
	if err == nil || !strings.Contains(err.Error(), "stall") {
		t.Fatalf("err %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("stall took too long to detect")
	}
	if len(complete(e)) != 0 {
		t.Fatal("stalled transfer joined the set")
	}
	st := status(t, e)
	if !strings.Contains(st.LastError, "stall") || !st.InProgressSince.IsZero() {
		t.Fatalf("status %+v", st)
	}
}

func TestNoWallClockLimit(t *testing.T) {
	// a transfer that makes progress for longer than the stall timeout is not killed
	e := newEnv(t)
	e.rep.StallTimeout = 2 * time.Second
	if err := pull(t, e); err != nil {
		t.Fatalf("a healthy transfer failed: %v", err)
	}
}

// R8
func TestStatusFile(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile(filepath.Join(e.src.KeyDirs["secrets"], "k"), []byte("v"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.rep.KeyDirs["secrets"], "k"), []byte("v"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	st := status(t, e)
	if !st.InProgressSince.IsZero() {
		t.Error("in progress after the pass")
	}
	if st.LastCompleteID != complete(e)[0] || !st.LastCompleteTime.Equal(e.clk.Now()) {
		t.Errorf("last complete %+v", st)
	}
	if st.BytesSoFar < 1000 {
		t.Errorf("bytes %d", st.BytesSoFar)
	}
	if st.Manifest.Result != "ok" || st.Manifest.SnapshotID != st.LastCompleteID {
		t.Errorf("manifest %+v", st.Manifest)
	}
}

func TestStatusShowsProgressWhileInFlight(t *testing.T) {
	e := newEnv(t)
	e.bt.sendBlock = make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- pull(t, e) }()
	deadline := time.After(3 * time.Second)
	for {
		s, err := LoadStatus(filepath.Join(e.rep.ReplicaRoot, statusName))
		if err == nil && !s.InProgressSince.IsZero() {
			if !s.InProgressSince.Equal(e.clk.Now()) {
				t.Errorf("since %v", s.InProgressSince)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("never in progress")
		case <-time.After(5 * time.Millisecond):
		}
	}
	close(e.bt.sendBlock)
	if err := waitErr(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestManifestMismatchRecorded(t *testing.T) {
	e := newEnv(t)
	_ = os.WriteFile(filepath.Join(e.src.KeyDirs["secrets"], "k"), []byte("v1"), 0o600)
	_ = os.WriteFile(filepath.Join(e.rep.KeyDirs["secrets"], "k"), []byte("v2"), 0o600)
	_ = os.WriteFile(filepath.Join(e.rep.KeyDirs["secrets"], "extra"), []byte("v"), 0o600)
	_ = os.WriteFile(filepath.Join(e.src.KeyDirs["secrets"], "missing"), []byte("v"), 0o600)
	if err := pull(t, e); err != nil {
		t.Fatalf("a mismatch is a reading, not a failed copy: %v", err)
	}
	st := status(t, e)
	if st.Manifest.Result != "mismatch" || len(st.Manifest.Differences) != 3 {
		t.Fatalf("%+v", st.Manifest)
	}
	for _, d := range st.Manifest.Differences {
		if strings.Contains(d, "v1") || strings.Contains(d, "v2") {
			t.Fatal("content in a difference")
		}
	}
	if err := Check(e.rep, e.repD); err == nil || !strings.Contains(err.Error(), "manifest") {
		t.Fatalf("check %v", err)
	}
}

func TestManifestComparesOwnerAndMode(t *testing.T) {
	a := "secrets/k\tabc\t0\t0\t0600\n"
	if d := CompareManifests(a, a); len(d) != 0 {
		t.Fatal(d)
	}
	for _, b := range []string{"secrets/k\tabd\t0\t0\t0600\n", "secrets/k\tabc\t1\t0\t0600\n", "secrets/k\tabc\t0\t1\t0600\n", "secrets/k\tabc\t0\t0\t0644\n", ""} {
		if d := CompareManifests(a, b); len(d) != 1 {
			t.Errorf("%q: %v", b, d)
		}
	}
}

func TestManifestFailureRecorded(t *testing.T) {
	e := newEnv(t)
	e.remote.manifestErr = os.ErrPermission
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	if st := status(t, e); st.Manifest.Result != "error" {
		t.Fatalf("%+v", st.Manifest)
	}
}

// the readings
func TestCheckReadings(t *testing.T) {
	e := newEnv(t)
	if err := Check(e.rep, e.repD); err == nil {
		t.Fatal("no status is not healthy")
	}
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	if err := Check(e.rep, e.repD); err != nil {
		t.Fatalf("fresh: %v", err)
	}
	e.clk.Advance(44 * time.Minute)
	if err := Check(e.rep, e.repD); err != nil {
		t.Fatalf("44m: %v", err)
	}
	e.clk.Advance(2 * time.Minute)
	if err := Check(e.rep, e.repD); err == nil || !strings.Contains(err.Error(), "older") {
		t.Fatalf("46m: %v", err)
	}
}

func TestCheckDoesNotAlertOnAgeDuringASendButOnNoProgress(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	st := status(t, e)
	st.InProgressSince = e.clk.Now()
	st.LastProgress = e.clk.Now()
	st.BytesSoFar = 10
	if err := SaveStatus(filepath.Join(e.rep.ReplicaRoot, statusName), st); err != nil {
		t.Fatal(err)
	}
	l, err := lockFile(filepath.Join(e.rep.ReplicaRoot, lockName), true, time.Second) // a pass is really running
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	e.clk.Advance(5 * time.Hour) // a full send is hours; the snapshot is old, but bytes move
	st.LastProgress = e.clk.Now().Add(-time.Minute)
	_ = SaveStatus(filepath.Join(e.rep.ReplicaRoot, statusName), st)
	if err := Check(e.rep, e.repD); err != nil {
		t.Fatalf("alerted on age during a send: %v", err)
	}
	st.LastProgress = e.clk.Now().Add(-time.Hour)
	_ = SaveStatus(filepath.Join(e.rep.ReplicaRoot, statusName), st)
	if err := Check(e.rep, e.repD); err == nil || !strings.Contains(err.Error(), "progress") {
		t.Fatalf("no progress for an hour: %v", err)
	}
}

// a pass killed without cleaning up leaves "in progress" behind; the lock is the truth
func TestCheckDeadPassMarkIsNotBelieved(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	st := status(t, e)
	st.InProgressSince, st.LastProgress = e.clk.Now(), e.clk.Now()
	_ = SaveStatus(filepath.Join(e.rep.ReplicaRoot, statusName), st)
	e.clk.Advance(2 * time.Hour)
	st.LastProgress = e.clk.Now()
	_ = SaveStatus(filepath.Join(e.rep.ReplicaRoot, statusName), st)
	if err := Check(e.rep, e.repD); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("%v", err)
	}
}

// nothing stays unanswered however the passes die: a pass that restarts every
// 15 minutes and never completes still alerts
func TestCheckNoCompleteSnapshotForTooLongAlertsEvenWhileRunning(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	l, _ := lockFile(filepath.Join(e.rep.ReplicaRoot, lockName), true, time.Second)
	defer l.Close()
	e.clk.Advance(25 * time.Hour)
	st := status(t, e)
	st.InProgressSince, st.LastProgress = e.clk.Now().Add(-time.Minute), e.clk.Now()
	_ = SaveStatus(filepath.Join(e.rep.ReplicaRoot, statusName), st)
	if err := Check(e.rep, e.repD); err == nil || !strings.Contains(err.Error(), "however the passes ended") {
		t.Fatalf("%v", err)
	}
}

func TestCheckRehearsalNeverRunOrTooOld(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	keep := func() { // keep the snapshot fresh so only the rehearsal reading is in play
		st := status(t, e)
		st.LastCompleteTime = e.clk.Now()
		_ = SaveStatus(filepath.Join(e.rep.ReplicaRoot, statusName), st)
	}
	e.clk.Advance(35 * time.Hour)
	keep()
	if err := Check(e.rep, e.repD); err != nil {
		t.Fatalf("35h with no rehearsal yet: %v", err)
	}
	e.clk.Advance(2 * time.Hour)
	keep()
	if err := Check(e.rep, e.repD); err == nil || !strings.Contains(err.Error(), "no rehearsal") {
		t.Fatalf("37h: %v", err)
	}
	st := status(t, e)
	st.Rehearsal = &Rehearsal{SnapshotID: st.LastCompleteID, Result: "pass", Finished: e.clk.Now()}
	_ = SaveStatus(filepath.Join(e.rep.ReplicaRoot, statusName), st)
	if err := Check(e.rep, e.repD); err != nil {
		t.Fatalf("fresh pass: %v", err)
	}
	e.clk.Advance(37 * time.Hour)
	keep()
	if err := Check(e.rep, e.repD); err == nil || !strings.Contains(err.Error(), "last rehearsal finished") {
		t.Fatalf("old pass: %v", err)
	}
}

func TestCheckRehearsalFailure(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	st := status(t, e)
	st.Rehearsal = &Rehearsal{SnapshotID: st.LastCompleteID, Result: "fail"}
	_ = SaveStatus(filepath.Join(e.rep.ReplicaRoot, statusName), st)
	if err := Check(e.rep, e.repD); err == nil || !strings.Contains(err.Error(), "rehearsal") {
		t.Fatalf("%v", err)
	}
}

func TestPullIsOneAtATime(t *testing.T) {
	e := newEnv(t)
	l, err := lockFile(filepath.Join(e.rep.ReplicaRoot, lockName), true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := pull(t, e); err != ErrBusy {
		t.Fatalf("err %v", err)
	}
	if len(e.remote.calls) != 0 {
		t.Fatal("ran beside another pass")
	}
}

// A received subvolume is read-only, and btrfs refuses to rename a read-only
// subvolume into a different directory (EROFS). A snapshot is therefore received
// straight into the one directory under its final name, and is complete when the
// record names it. These tests encode the kernel's rule in the fake and show the
// old design (receive into staging/, rename into complete/) failing on it.
func TestTheFakeRefusesToMoveAReadOnlySubvolumeToAnotherDirectory(t *testing.T) {
	e := newEnv(t)
	staging := filepath.Join(e.root, "staging")
	_ = os.MkdirAll(staging, 0o755)
	if err := e.bt.Receive(context.Background(), staging, strings.NewReader("STREAM|ss-20260101T000000Z-aaaaaaaa|.|u|xxxx")); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(staging, "ss-20260101T000000Z-aaaaaaaa")
	err := e.bt.Rename(old, filepath.Join(e.rep.ReplicaRoot, "complete", "ss-20260101T000000Z-aaaaaaaa"))
	if err == nil || !errors.Is(err, syscall.EROFS) {
		t.Fatalf("the old design's move must be refused with EROFS: %v", err)
	}
}

func TestPullNeverMovesASnapshotAndTheRecordMakesItComplete(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	if len(e.bt.renames) != 0 {
		t.Fatalf("renames %v", e.bt.renames)
	}
	// received under its final name in the one directory; complete because named
	ents, _ := os.ReadDir(filepath.Join(e.rep.ReplicaRoot, "complete"))
	if len(ents) != 1 || len(complete(e)) != 1 || ents[0].Name() != complete(e)[0] {
		t.Fatalf("%v %v", ents, complete(e))
	}
	if _, err := os.Stat(filepath.Join(e.rep.ReplicaRoot, "staging")); err == nil {
		t.Fatal("a staging directory exists")
	}
}

// the record is written only after the accept rule: a refused snapshot is in the
// directory but is not complete, is never the parent, and is swept
func TestRefusedSnapshotIsUnrecordedNeverAParentAndSwept(t *testing.T) {
	e := newEnv(t)
	e.bt.recvUUID = "someone-elses"
	if err := pull(t, e); err == nil {
		t.Fatal("accepted")
	}
	if len(unrecorded(e)) != 1 || len(complete(e)) != 0 {
		t.Fatalf("unrecorded %v complete %v", unrecorded(e), complete(e))
	}
	if _, err := os.Stat(filepath.Join(e.rep.ReplicaRoot, completeRecName)); err == nil {
		if ents, _ := listComplete(e.rep); len(ents) != 0 {
			t.Fatalf("recorded: %v", ents)
		}
	}
	e.bt.recvUUID = ""
	e.clk.Advance(5 * time.Hour)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	if e.remote.calls[len(e.remote.calls)-3] != "send none" {
		t.Fatalf("an unrecorded snapshot was used as a parent: %v", e.remote.calls)
	}
	if len(unrecorded(e)) != 0 {
		t.Fatal("the partial was not swept")
	}
}

// nothing in production code renames a snapshot directory
func TestNoProductionCodeRenamesASnapshot(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		if n := strings.Count(string(b), "os.Rename("); n > 0 && f != "source.go" {
			t.Errorf("%s calls os.Rename: only writeFileAtomic (a regular file) may", f)
		}
	}
	b, _ := os.ReadFile("source.go")
	if strings.Count(string(b), "os.Rename(") != 1 {
		t.Error("source.go: os.Rename is for writeFileAtomic only")
	}
}

// Observed on real btrfs: deleting the parent of a live send is not refused. The
// fake allows it, the send then fails; and the program never deletes what a send
// reads, by its own send lock (TestSendLockOneAtATime, the reaper tests).
func TestFakeAllowsDeletingTheParentOfALiveSendAndTheSendFails(t *testing.T) {
	e := newEnv(t)
	a := headerID(t, mustSend(t, e, "none"))
	_ = Confirm(context.Background(), e.src, e.srcD, a)
	e.clk.Advance(time.Minute)
	e.bt.sendBlock = make(chan struct{})
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- Send(context.Background(), e.src, e.srcD, "full "+a, &out) }()
	for i := 0; i < 400; i++ {
		e.bt.mu.Lock()
		live := e.bt.sending[filepath.Join(e.src.SnapshotsPath, a)] > 0
		e.bt.mu.Unlock()
		if live {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := e.bt.Delete(context.Background(), filepath.Join(e.src.SnapshotsPath, a)); err != nil {
		t.Fatalf("real btrfs allows it: %v", err)
	}
	close(e.bt.sendBlock)
	if err := waitErr(t, done); err == nil {
		t.Fatal("the send of a vanished parent succeeded")
	}
	// and the replica refuses what arrives: a header and no stream
	if _, _, err := splitHeader(out.String()); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out.Bytes(), []byte(trailerMagic)) {
		t.Fatal("a trailer after a failed send")
	}
}

// The central promise does not rest on btrfs receive's exit status: a stream cut
// anywhere, even where a receive would exit zero, has no trailer and is refused.
func TestTruncatedStreamThatReceiveAcceptsIsRefusedByTheTrailer(t *testing.T) {
	for _, cut := range []int{300, 700, 1100} { // past the header, inside the data: the fake receive exits zero
		e := newEnv(t)
		e.remote.cut = cut
		err := pull(t, e)
		if err == nil || !strings.Contains(err.Error(), "trailer") {
			t.Fatalf("cut %d: %v", cut, err)
		}
		if len(complete(e)) != 0 {
			t.Fatalf("cut %d: complete %v", cut, complete(e))
		}
		for _, c := range e.remote.calls {
			if strings.HasPrefix(c, "confirm") {
				t.Fatalf("cut %d: confirmed", cut)
			}
		}
	}
}

func TestTrailerRoundTrip(t *testing.T) {
	for _, n := range []int64{0, 1, 1 << 40} {
		tr := makeTrailer(n)
		if len(tr) != trailerLen {
			t.Fatal(len(tr))
		}
		got, err := parseTrailer(tr)
		if err != nil || got != n {
			t.Fatalf("%d: %d %v", n, got, err)
		}
	}
	for _, bad := range [][]byte{nil, make([]byte, trailerLen), append(makeTrailer(5)[:trailerLen-1], 'x'), []byte(strings.Repeat("x", trailerLen))} {
		if _, err := parseTrailer(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	// a stream longer than the sender says
	r := newTrailerReader(bytes.NewReader(append([]byte("payload"), makeTrailer(3)...)))
	_, _ = io.Copy(io.Discard, r)
	if r.verify() == nil {
		t.Fatal("a wrong count passed")
	}
	r = newTrailerReader(bytes.NewReader(append([]byte("payload"), makeTrailer(7)...)))
	got, _ := io.ReadAll(r)
	if string(got) != "payload" || r.verify() != nil {
		t.Fatalf("%q %v", got, r.verify())
	}
	// receive stopped early
	r = newTrailerReader(bytes.NewReader(append([]byte("payload"), makeTrailer(7)...)))
	one := make([]byte, 3)
	_, _ = r.Read(one)
	if r.verify() == nil {
		t.Fatal("an unread rest passed")
	}
}

// waitErr receives from a goroutine's result channel with a bound: a test fails, not hangs.
func waitErr(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("a goroutine of the test did not finish within 30s")
		return nil
	}
}
