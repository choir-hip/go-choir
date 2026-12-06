package stateship

// The third review (ship3): each test failed before its change.
//   P1 the pin rule has ONE place (confirmLocked): the lost-confirm path pins too
//   P2 an in-flight final is never replaced or reaped while the host is frozen
//   P3 only ENOENT means a recorded snapshot is gone (the source's reconcile)
//   P4 the freeze fails closed; invariants of the record

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func recordOf(e *env) *record {
	r, err := loadRecord(e.src, e.clk.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func replicaPins(e *env) []string {
	ents, _ := listComplete(e.rep)
	var out []string
	for _, x := range ents {
		if x.Pinned {
			out = append(out, x.ID)
		}
	}
	return out
}

// P1: the final pass's Confirm is lost; the next two ordinary passes must not delete it
func TestP1ALostConfirmOfTheFinalPassStillPinsAndSurvives(t *testing.T) {
	e := newEnv(t)
	// an older pin on both sides, from an earlier switch
	e.remote.m.Final = true
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	old := complete(e)[0]
	if got := pinnedIDs(e); len(got) != 1 || got[0] != old {
		t.Fatalf("setup: pins %v", got)
	}
	// the final pass whose confirm is lost
	e.clk.Advance(5 * time.Hour)
	e.remote.failConfirm = true
	_ = pull(t, e) // the confirm error is loud; the snapshot arrived
	e.remote.failConfirm = false
	ents, _ := listComplete(e.rep)
	final := ents[len(ents)-1].ID
	if final == old {
		t.Fatal("the final pass did not arrive")
	}
	// two ordinary passes follow
	e.remote.m.Final = false
	for i := 0; i < 2; i++ {
		e.clk.Advance(5 * time.Hour)
		if err := pull(t, e); err != nil {
			t.Fatal(err)
		}
		ids := snapIDs(t, e.src.SnapshotsPath)
		has := false
		for _, id := range ids {
			if id == final {
				has = true
			}
		}
		if !has {
			t.Fatalf("after ordinary pass %d the final snapshot is gone from the source: %v", i+1, ids)
		}
	}
	if got := pinnedIDs(e); len(got) != 1 || got[0] != final {
		t.Fatalf("source pins %v, want exactly the final %s (the old pin %s released)", got, final, old)
	}
	if got := replicaPins(e); len(got) != 1 || got[0] != final {
		t.Fatalf("replica pins %v, want exactly %s", got, final)
	}
}

func TestP1TheRecordsInvariantIsRepairedOnLoadAndAssertedOnSave(t *testing.T) {
	e := newEnv(t)
	now := e.clk.Now()
	a, b := "ss-20260101T000000Z-aaaaaaaa", "ss-20260101T000100Z-bbbbbbbb"
	for _, id := range []string{a, b} {
		_ = os.MkdirAll(filepath.Join(e.src.SnapshotsPath, id), 0o755)
	}
	// two pins, and a confirmed final that is not pinned
	bad := `{"version":1,"next_seq":2,"snapshots":[` +
		`{"id":"` + a + `","uuid":"u","state":"confirmed","seq":1,"pinned":true},` +
		`{"id":"` + b + `","uuid":"u","state":"confirmed","seq":2,"final":true}]}`
	_ = os.WriteFile(filepath.Join(e.src.SnapshotsPath, recordName), []byte(bad), 0o600)
	r, err := loadRecord(e.src, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.find(b); !got.Pinned || r.find(a).Pinned {
		t.Fatalf("not repaired: %+v", r.Snapshots)
	}
	// a save that would break it is refused
	r.find(a).Pinned = true
	if err := r.save(e.src); err == nil {
		t.Fatal("a record with two pins was saved")
	}
	r.find(a).Pinned = false
	r.find(b).Pinned = false
	if err := r.save(e.src); err == nil {
		t.Fatal("a confirmed final that is not pinned was saved")
	}
}

func TestP1ManualPinMovesTheOnePinAndUnpinningAFinalEndsItsFinality(t *testing.T) {
	e := newEnv(t)
	f := finalSendBare(t, e, "none")
	_ = Confirm(context.Background(), e.src, e.srcD, "final "+f)
	e.clk.Advance(time.Minute)
	x := headerID(t, mustSend(t, e, f))
	_ = Confirm(context.Background(), e.src, e.srcD, x)
	if err := SetPin(context.Background(), e.src, e.srcD, x, true); err != nil {
		t.Fatal(err)
	}
	if got := pinnedIDs(e); len(got) != 1 || got[0] != x {
		t.Fatalf("pins %v", got)
	}
	if err := SetPin(context.Background(), e.src, e.srcD, x, false); err != nil {
		t.Fatal(err)
	}
	r := recordOf(e)
	if len(pinnedIDs(e)) != 0 || r.find(x).Final {
		t.Fatalf("%+v", r.Snapshots)
	}
}

// P2: an in-flight final is protected while frozen; another final replaces it
func TestP2AnInFlightFinalIsNotReapedWhileFrozen(t *testing.T) {
	e := newEnv(t)
	freeze := filepath.Join(e.root, "freeze")
	e.src.FreezeFile = freeze
	_ = os.WriteFile(freeze, nil, 0o600)
	f := finalSendBare(t, e, "none") // in flight, unconfirmed
	e.srcSys.free[e.src.SnapshotsPath] = 11 << 30
	err := Reap(context.Background(), e.src, e.srcD)
	if err == nil {
		t.Fatal("space is short with a protected final: the reaper must say so")
	}
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) != 1 || got[0] != f {
		t.Fatalf("the in-flight final was reaped while frozen: %v", got)
	}
	// an ordinary send does not replace it either
	var out bytes.Buffer
	_ = Send(context.Background(), e.src, e.srcD, "full none", &out)
	if got := snapIDs(t, e.src.SnapshotsPath); len(got) > 0 && !contains(got, f) {
		t.Fatalf("an ordinary send replaced the final during the freeze: %v", got)
	}
	// another final pass replaces it
	f2 := finalSendBare(t, e, "none")
	got := snapIDs(t, e.src.SnapshotsPath)
	if contains(got, f) || !contains(got, f2) {
		t.Fatalf("a second final should replace the first: %v (f %s f2 %s)", got, f, f2)
	}
	// and after the freeze is lifted it is an ordinary in-flight snapshot
	_ = os.Remove(freeze)
	_ = Reap(context.Background(), e.src, e.srcD)
	if contains(snapIDs(t, e.src.SnapshotsPath), f2) {
		t.Fatal("after the freeze the abandoned final is still protected")
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestP2RepeatedFinalsFromTheKeyLeaveOneInFlightEvenWhileFrozen(t *testing.T) {
	e := newEnv(t)
	e.src.FreezeFile = filepath.Join(e.root, "freeze")
	_ = os.WriteFile(e.src.FreezeFile, nil, 0o600)
	for i := 0; i < 5; i++ {
		e.clk.Advance(time.Minute)
		finalSendBare(t, e, "none")
		if n := len(snapIDs(t, e.src.SnapshotsPath)); n != 1 {
			t.Fatalf("after %d finals the source holds %d snapshots", i+1, n)
		}
	}
}

// P3
func TestP3OnlyENOENTMeansASourceSnapshotIsGone(t *testing.T) {
	e := newEnv(t)
	f := finalSendBare(t, e, "none")
	_ = Confirm(context.Background(), e.src, e.srcD, "final "+f)
	victim := e.src.snapPath(f)
	old := lstatFn
	lstatFn = func(p string) (fs.FileInfo, error) {
		if p == victim {
			return nil, &os.PathError{Op: "lstat", Path: p, Err: syscall.EIO}
		}
		return os.Lstat(p)
	}
	defer func() { lstatFn = old }()
	var out bytes.Buffer
	for name, fn := range map[string]func() error{
		"send":    func() error { return Send(context.Background(), e.src, e.srcD, "none", &out) },
		"confirm": func() error { return Confirm(context.Background(), e.src, e.srcD, f) },
		"reap":    func() error { return Reap(context.Background(), e.src, e.srcD) },
		"pin":     func() error { return SetPin(context.Background(), e.src, e.srcD, f, true) },
	} {
		if err := fn(); err == nil || !strings.Contains(err.Error(), "EIO") && !strings.Contains(err.Error(), "input/output") {
			t.Errorf("%s: an EIO on a recorded snapshot did not fail the pass: %v", name, err)
		}
	}
	lstatFn = old
	if _, err := os.Stat(victim); err != nil {
		t.Fatal("the subvolume was deleted")
	}
	if s := recordOf(e).find(f); s == nil || !s.Pinned {
		t.Fatalf("the record lost the pinned snapshot: %+v", recordOf(e).Snapshots)
	}
}

// P4: a freeze that cannot be read is a freeze
func TestP4TheFreezeFailsClosed(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	e := newEnv(t)
	dir := filepath.Join(e.root, "fz")
	_ = os.MkdirAll(dir, 0o755)
	e.src.FreezeFile = filepath.Join(dir, "freeze")
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	if !frozen(e.src) {
		t.Fatal("a freeze file that cannot be stat'ed was read as 'not frozen'")
	}
	_ = os.Chmod(dir, 0o755)
	if frozen(e.src) {
		t.Fatal("frozen without a file")
	}
}

// the prune never takes the newest by sequence or a pin, asserted where it deletes
func TestPruneAssertsNeverTheNewestNeverAPin(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	entries := []completeEntry{
		{ID: makeID(at, "00000001"), Seq: 1, At: at.AddDate(0, 0, -4), UUID: "u", Pinned: true},
		{ID: makeID(at, "00000002"), Seq: 2, At: at.AddDate(0, 0, -3), UUID: "u"},
		{ID: makeID(at.AddDate(0, 0, 9), "00000003"), Seq: 3, At: at, UUID: "u"},
	}
	for _, id := range safePrune(entries, PruneDelete(entries, 1, 1)) {
		if id == entries[0].ID || id == entries[2].ID {
			t.Fatalf("the prune would delete %s", id)
		}
	}
}

// the bound after an abort does not depend on the transport honouring it
func TestVerifyWithinIsBoundedEvenIfTheAbortDoesNothing(t *testing.T) {
	oldWait := abortWait
	abortWait = 300 * time.Millisecond
	defer func() { abortWait = oldWait }()
	tr := newTrailerReader(&stuckReader{})
	start := time.Now()
	err := verifyWithin(tr, 100*time.Millisecond, func() {})
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("%v after %s", err, time.Since(start))
	}
	_ = errors.New
}

type stuckReader struct{}

func (stuckReader) Read([]byte) (int, error) { time.Sleep(time.Hour); return 0, nil }

// nb1: two confirmed finals (a record the previous release could write) load, repair, save
func TestNB1TwoConfirmedFinalsLoadRepairAndSave(t *testing.T) {
	e := newEnv(t)
	a, b := "ss-20260101T000000Z-aaaaaaaa", "ss-20260101T000100Z-bbbbbbbb"
	for _, id := range []string{a, b} {
		_ = os.MkdirAll(filepath.Join(e.src.SnapshotsPath, id), 0o755)
	}
	two := `{"version":1,"next_seq":2,"snapshots":[` +
		`{"id":"` + a + `","uuid":"u","state":"confirmed","seq":1,"final":true},` +
		`{"id":"` + b + `","uuid":"u","state":"confirmed","seq":2,"final":true,"pinned":true}]}`
	_ = os.WriteFile(filepath.Join(e.src.SnapshotsPath, recordName), []byte(two), 0o600)
	r, err := loadRecord(e.src, e.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if r.find(a).Final || r.find(a).Pinned || !r.find(b).Pinned || !r.find(b).Final {
		t.Fatalf("not repaired: %+v", r.Snapshots)
	}
	if err := r.save(e.src); err != nil {
		t.Fatalf("a repaired record must save: %v", err)
	}
	// and the operations that save work on it
	if err := SetPin(context.Background(), e.src, e.srcD, b, true); err != nil {
		t.Fatal(err)
	}
}

// nb2: an error on the third of three leaves the record exactly as loaded
func TestNB2ReconcileDoesNotMutateTheRecordOnError(t *testing.T) {
	e := newEnv(t)
	ids := []string{"ss-20260101T000000Z-aaaaaaaa", "ss-20260101T000100Z-bbbbbbbb", "ss-20260101T000200Z-cccccccc"}
	for _, id := range ids[1:] {
		_ = os.MkdirAll(filepath.Join(e.src.SnapshotsPath, id), 0o755)
	}
	r := &record{Version: 1}
	for i, id := range ids {
		r.Snapshots = append(r.Snapshots, snapRecord{ID: id, UUID: "u", State: stateConfirmed, Seq: int64(i + 1)})
	}
	before := append([]snapRecord(nil), r.Snapshots...)
	old := lstatFn
	lstatFn = func(p string) (fs.FileInfo, error) {
		if p == e.src.snapPath(ids[2]) {
			return nil, &os.PathError{Op: "lstat", Path: p, Err: syscall.EIO}
		}
		return os.Lstat(p) // the first is ENOENT (never made), the second exists
	}
	defer func() { lstatFn = old }()
	if err := reconcile(e.src, r); err == nil {
		t.Fatal("no error")
	}
	if len(r.Snapshots) != 3 {
		t.Fatalf("mutated: %+v", r.Snapshots)
	}
	for i := range before {
		if r.Snapshots[i] != before[i] {
			t.Fatalf("snapshot %d changed", i)
		}
	}
}

// nb3 and nb5: an unreadable freeze says so, and check gives it a status of its own
func TestNB3AnUnreadableFreezeIsNamedAndCheckHasADistinctStatus(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	e := newEnv(t)
	dir := filepath.Join(e.root, "fz2")
	_ = os.MkdirAll(dir, 0o755)
	e.rep.FreezeFile = filepath.Join(dir, "freeze")
	rp := filepath.Join(e.root, "rep-fz.json")
	if err := SaveConfigForTest(rp, e.rep); err != nil {
		t.Fatal(err)
	}
	// a planned freeze: check says so and exits 0
	_ = os.WriteFile(e.rep.FreezeFile, nil, 0o600)
	if code, _, errs := runCmd(t, rp, e.repD, "", "-config", rp, "check"); code != 0 {
		t.Fatalf("a planned freeze: %d %s", code, errs)
	}
	_ = os.Remove(e.rep.FreezeFile)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	why := func() string { _, w := freezeState(e.rep); return w }()
	if !strings.Contains(why, "cannot be read") || !strings.Contains(why, "treated as frozen") || strings.Contains(why, "exists") {
		t.Fatalf("%q", why)
	}
	code, _, errs := runCmd(t, rp, e.repD, "", "-config", rp, "check")
	if code != exitFreezeUnreadable || !strings.Contains(errs, "cannot be read") {
		t.Fatalf("check: %d %q", code, errs)
	}
	// and an ordinary command's refusal carries the reason
	code, _, errs = runCmd(t, rp, e.repD, "", "-config", rp, "pull")
	if code == 0 || !strings.Contains(errs, "cannot be read") {
		t.Fatalf("pull: %d %q", code, errs)
	}
}

// nb4: a dangling symlink at the snapshot's name counts as occupied
func TestNB4ADanglingSymlinkAtTheNameIsOccupied(t *testing.T) {
	e := newEnv(t)
	_ = e.rep.ensureReplicaDirs()
	id := "ss-20260101T000000Z-aaaaaaaa"
	if err := placeTaken(e.rep, id); err != nil {
		t.Fatalf("free place: %v", err)
	}
	if err := os.Symlink("/nonexistent/target", filepath.Join(e.rep.complete(), id)); err != nil {
		t.Fatal(err)
	}
	if err := placeTaken(e.rep, id); err == nil {
		t.Fatal("a dangling symlink at the name read as free")
	}
}

// the pin goes to the newest confirmed FINAL, not to the newest confirmed snapshot or to an unconfirmed final
func TestRepairPinsTheNewestConfirmedFinalNotTheNewestSnapshot(t *testing.T) {
	e := newEnv(t)
	a, b, c := "ss-20260101T000000Z-aaaaaaaa", "ss-20260101T000100Z-bbbbbbbb", "ss-20260101T000200Z-cccccccc"
	for _, id := range []string{a, b, c} {
		_ = os.MkdirAll(filepath.Join(e.src.SnapshotsPath, id), 0o755)
	}
	rec := `{"version":1,"next_seq":3,"snapshots":[` +
		`{"id":"` + a + `","uuid":"u","state":"confirmed","seq":1,"final":true},` +
		`{"id":"` + b + `","uuid":"u","state":"confirmed","seq":2},` +
		`{"id":"` + c + `","uuid":"u","state":"in_flight","seq":3,"final":true}]}`
	_ = os.WriteFile(filepath.Join(e.src.SnapshotsPath, recordName), []byte(rec), 0o600)
	r, err := loadRecord(e.src, e.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if sa := r.find(a); !sa.Final || !sa.Pinned {
		t.Fatalf("the confirmed final lost its final or its pin: %+v", sa)
	}
	if sb := r.find(b); sb.Pinned || sb.Final {
		t.Fatalf("the newer confirmed non-final took the pin: %+v", sb)
	}
	if sc := r.find(c); sc.Pinned {
		t.Fatalf("the unconfirmed final was pinned: %+v", sc)
	}
	if got := 0; true {
		for _, s := range r.Snapshots {
			if s.Pinned {
				got++
			}
		}
		if got != 1 {
			t.Fatalf("%d pinned", got)
		}
	}
	if err := r.save(e.src); err != nil {
		t.Fatal(err)
	}
}
