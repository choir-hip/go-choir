package stateship

// What the planned switch asks of shipping (docs/design/planned-home-switch-2026-12-06.md, B1):
//   W1 every command refuses while the freeze file exists, except with the
//      override the switch program passes for its final pass (check only reads)
//   W2 a snapshot is pinned on creation (the final pass) and on receipt;
//      nothing prunes, drops or reaps a pinned one until it is unpinned
//   W3 a source with no confirmed history never starts a full send by itself

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runCmd(t *testing.T, cfgPath string, d *Deps, sshArg string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Run(context.Background(), args, func(k string) string {
		if k == "SSH_ORIGINAL_COMMAND" {
			return sshArg
		}
		return ""
	}, d, &out, &errb)
	return code, out.String(), errb.String()
}

func freezeEnv(t *testing.T) (*env, string, string) {
	e := newEnv(t)
	freeze := filepath.Join(e.root, "freeze")
	e.src.FreezeFile, e.rep.FreezeFile = freeze, freeze
	sp := filepath.Join(e.root, "src.json")
	rp := filepath.Join(e.root, "rep.json")
	if err := SaveConfigForTest(sp, e.src); err != nil {
		t.Fatal(err)
	}
	if err := SaveConfigForTest(rp, e.rep); err != nil {
		t.Fatal(err)
	}
	return e, sp, rp
}

func TestW1EveryCommandRefusesWhileFrozen(t *testing.T) {
	e, sp, rp := freezeEnv(t)
	if err := os.WriteFile(e.src.FreezeFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		cfg, ssh string
		d        *Deps
		args     []string
	}{
		{sp, "full none", e.srcD, []string{"send"}},
		{sp, "ss-20260101T000000Z-aaaaaaaa", e.srcD, []string{"confirm"}},
		{sp, "", e.srcD, []string{"manifest"}},
		{sp, "", e.srcD, []string{"reap"}},
		{rp, "", e.repD, []string{"pull"}},
		{rp, "", e.repD, []string{"rehearse"}},
		{sp, "", e.srcD, []string{"pin", "ss-20260101T000000Z-aaaaaaaa"}},
		{rp, "", e.repD, []string{"unpin", "ss-20260101T000000Z-aaaaaaaa"}},
	} {
		args := append([]string{"-config", c.cfg}, c.args...)
		code, out, errs := runCmd(t, c.cfg, c.d, c.ssh, args...)
		isSrc := c.args[0] == "send" || c.args[0] == "confirm" || c.args[0] == "manifest"
		if code == 0 || !strings.Contains(errs, "frozen") || (isSrc && !strings.HasPrefix(out, refusedMagic+"frozen ")) || (!isSrc && out != "") {
			t.Errorf("%v: code %d out %q err %q", c.args, code, out, errs)
		}
	}
	if len(e.remote.calls) != 0 || len(snapIDs(t, e.src.SnapshotsPath)) != 0 {
		t.Fatalf("something ran: %v", e.remote.calls)
	}
	// check only reads: it says it is frozen and does not alert
	if code, _, errs := runCmd(t, rp, e.repD, "", "-config", rp, "check"); code != 0 || !strings.Contains(errs, "frozen") {
		t.Fatalf("check: %d %q", code, errs)
	}
	// not frozen: they run
	_ = os.Remove(e.src.FreezeFile)
	if code, _, errs := runCmd(t, rp, e.repD, "", "-config", rp, "pull"); code != 0 {
		t.Fatalf("pull: %d %s", code, errs)
	}
}

func TestW1TheFinalPassOverridesTheFreeze(t *testing.T) {
	e, sp, rp := freezeEnv(t)
	_ = os.WriteFile(e.src.FreezeFile, nil, 0o600)
	// the replica's pull with the override: the source's commands receive "final"
	e.remote.m.Final = true
	code, _, errs := runCmd(t, rp, e.repD, "", "-config", rp, "-override-freeze", "pull")
	_ = sp
	if code != 0 {
		t.Fatalf("the final pass was refused: %s", errs)
	}
	// the source's forced command with the word, on a frozen source
	if code, _, errs := runCmd(t, sp, e.srcD, "final full none", "-config", sp, "send"); code != 0 {
		t.Fatalf("send with the final word: %s", errs)
	}
	// without the word it is still refused
	if code, _, errs := runCmd(t, sp, e.srcD, "full none", "-config", sp, "send"); code == 0 || !strings.Contains(errs, "frozen") {
		t.Fatalf("%d %s", code, errs)
	}
	// the flag is a local command: never through an ssh key
	if code, _, errs := runCmd(t, sp, e.srcD, "none", "-config", sp, "-override-freeze", "send"); code == 0 || !strings.Contains(errs, "local") {
		t.Fatalf("%d %s", code, errs)
	}
	// "final" before a command that is not a source command is refused
	if code, _, _ := runCmd(t, rp, e.repD, "final none", "-config", rp, "reap"); code == 0 {
		t.Fatal("the word final was accepted by reap")
	}
}

func TestW1TheGrammarOfTheWords(t *testing.T) {
	m, rest := splitMods("final full none", true)
	if !m.Final || !m.Full || rest != "none" {
		t.Fatal(m, rest)
	}
	m, rest = splitMods("full none", true)
	if m.Final || !m.Full || rest != "none" {
		t.Fatal(m, rest)
	}
	// a confirm takes no full
	if _, rest = splitMods("full ss-20260101T000000Z-aaaaaaaa", false); ValidID(rest) {
		t.Fatal("full accepted by confirm")
	}
	for _, bad := range []string{"full final none", "final  none", "FINAL none", "final full full none", "final", "full"} {
		_, r := splitMods(bad, true)
		if _, err := ParseSendArg(r); err == nil {
			t.Errorf("%q accepted (rest %q)", bad, r)
		}
	}
}

func finalSend(t *testing.T, e *env, parent string) string {
	t.Helper()
	var out bytes.Buffer
	if err := Send(context.Background(), e.src, e.srcD, "final full "+parent, &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestW2AFinalSnapshotIsPinnedOnTheSourceAndSurvivesEverything(t *testing.T) {
	e := newEnv(t)
	fin := headerID(t, finalSend(t, e, "none"))
	if err := Confirm(context.Background(), e.src, e.srcD, "final "+fin); err != nil { // pinned when confirmed
		t.Fatal(err)
	}
	r, _ := loadRecord(e.src, e.clk.Now())
	if s := r.find(fin); s == nil || !s.Pinned {
		t.Fatalf("not pinned: %+v", r)
	}
	// confirm of a later snapshot, a full send, and the reaper under space pressure
	next := headerID(t, mustSend(t, e, "none"))
	if err := Confirm(context.Background(), e.src, e.srcD, next); err != nil {
		t.Fatal(err)
	}
	e.srcSys.free[e.src.SnapshotsPath] = 11 << 30
	_ = Reap(context.Background(), e.src, e.srcD)
	got := snapIDs(t, e.src.SnapshotsPath)
	pinnedHeld := false
	for _, id := range got {
		if id == fin {
			pinnedHeld = true
		}
	}
	if !pinnedHeld {
		t.Fatalf("the pinned snapshot was dropped: %v", got)
	}
	// unpinning makes it droppable again
	if err := SetPin(context.Background(), e.src, e.srcD, fin, false); err != nil {
		t.Fatal(err)
	}
	_ = Reap(context.Background(), e.src, e.srcD)
	for _, id := range snapIDs(t, e.src.SnapshotsPath) {
		if id == fin {
			t.Fatal("an unpinned snapshot was kept by the reaper under pressure")
		}
	}
	if err := SetPin(context.Background(), e.src, e.srcD, "ss-20260101T000000Z-aaaaaaaa", true); err == nil {
		t.Fatal("pinned a snapshot the host does not hold")
	}
}

func finalSend2(t *testing.T, e *env) string { // a second final send on the same source
	t.Helper()
	e.clk.Advance(time.Minute)
	return finalSend(t, e, "none")
}

func TestW2APinnedSnapshotIsPinnedOnReceiptAndNeverPruned(t *testing.T) {
	e := newEnv(t)
	e.rep.KeepFourHourly, e.rep.KeepDaily = 1, 1
	e.remote.m.Final = true
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	ents, _ := listComplete(e.rep)
	if len(ents) != 1 || !ents[0].Pinned {
		t.Fatalf("%+v", ents)
	}
	pinned := ents[0].ID
	e.remote.m.Final = false
	for i := 0; i < 4; i++ {
		e.clk.Advance(5 * time.Hour)
		if err := pull(t, e); err != nil {
			t.Fatal(err)
		}
	}
	found := false
	for _, id := range complete(e) {
		if id == pinned {
			found = true
		}
	}
	if !found {
		t.Fatalf("prune took the pinned snapshot: %v", complete(e))
	}
	if len(complete(e)) > 2 {
		t.Fatalf("the pinned one is outside retention: %v", complete(e))
	}
	// the source kept it pinned too, and a pinned snapshot is the same wherever
	r, _ := loadRecord(e.src, e.clk.Now())
	if s := r.find(pinned); s == nil || !s.Pinned {
		t.Fatalf("source %+v", r.Snapshots)
	}
	// unpin on the replica, then it is prunable
	if err := SetCompletePin(e.rep, pinned, false); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(5 * time.Hour)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	for _, id := range complete(e) {
		if id == pinned {
			t.Fatal("an unpinned snapshot stayed beyond retention")
		}
	}
}

func TestW2PinAndUnpinAreLocalCommandsOnly(t *testing.T) {
	e := newEnv(t)
	sp := writeConfig(t, e)
	id := headerID(t, mustSend(t, e, "none"))
	if code, _, errs := runCmd(t, sp, e.srcD, "", "-config", sp, "pin", id); code != 0 {
		t.Fatalf("%s", errs)
	}
	if r, _ := loadRecord(e.src, e.clk.Now()); !r.find(id).Pinned {
		t.Fatal("not pinned")
	}
	if code, _, _ := runCmd(t, sp, e.srcD, "none", "-config", sp, "unpin", id); code == 0 {
		t.Fatal("unpin through an ssh key")
	}
	for _, bad := range []string{"", "../x", "none", id + "x"} {
		if code, _, _ := runCmd(t, sp, e.srcD, "", "-config", sp, "pin", bad); code == 0 {
			t.Errorf("pin %q accepted", bad)
		}
	}
	if code, _, _ := runCmd(t, sp, e.srcD, "", "-config", sp, "pin"); code == 0 {
		t.Error("pin with no identifier")
	}
	if code, _, _ := runCmd(t, sp, e.srcD, "", "-config", sp, "reap", "extra"); code == 0 {
		t.Error("a word after reap")
	}
}

func TestW3NoAutomaticFullSendFromASourceWithNoHistory(t *testing.T) {
	e := newEnv(t)
	var out bytes.Buffer
	err := Send(context.Background(), e.src, e.srcD, "none", &out)
	if err == nil || !strings.Contains(err.Error(), "explicit operator act") || out.Len() != 0 {
		t.Fatalf("%v", err)
	}
	if len(snapIDs(t, e.src.SnapshotsPath)) != 0 {
		t.Fatal("a snapshot was taken")
	}
	// an unknown parent is a full send too: refused the same way
	if err := Send(context.Background(), e.src, e.srcD, "ss-20260101T000000Z-aaaaaaaa", &out); err == nil {
		t.Fatal("a full send from an unknown parent on a source with no history")
	}
	// the operator's act
	if err := Send(context.Background(), e.src, e.srcD, "full none", &out); err != nil {
		t.Fatal(err)
	}
}

func TestW3ThePullNeedsTheOperatorForTheFirstFullSend(t *testing.T) {
	e := newEnv(t)
	e.remote.m.Full = false
	if err := pull(t, e); err == nil || !strings.Contains(err.Error(), "explicit operator act") {
		t.Fatalf("the first pull went ahead by itself: %v", err)
	}
	if len(complete(e)) != 0 {
		t.Fatal("something is complete")
	}
	e.remote.m.Full = true
	e.clk.Advance(time.Minute)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	// now the source has a confirmed history: later full sends (a reaped parent) are automatic
	e.remote.m.Full = false
	r, _ := loadRecord(e.src, e.clk.Now())
	if r.LastConfirmed.IsZero() {
		t.Fatal("no history recorded")
	}
	for _, s := range r.Snapshots { // the reaper dropped everything
		_ = e.bt.Delete(context.Background(), e.src.snapPath(s.ID))
	}
	e.clk.Advance(5 * time.Hour)
	if err := pull(t, e); err != nil {
		t.Fatalf("a source with history must send in full by itself when its parent is gone: %v", err)
	}
	if e.remote.calls[len(e.remote.calls)-3][:5] != "send " {
		t.Fatalf("%v", e.remote.calls)
	}
}

func TestW3ALostRecordIsNoHistory(t *testing.T) {
	e := newEnv(t)
	a := headerID(t, mustSend(t, e, "none"))
	_ = Confirm(context.Background(), e.src, e.srcD, a)
	_ = os.Remove(filepath.Join(e.src.SnapshotsPath, recordName))
	var out bytes.Buffer
	if err := Send(context.Background(), e.src, e.srcD, "none", &out); err == nil {
		t.Fatal("a source whose record was lost started a full send by itself")
	}
}

// the form the module writes (nix/choir-state-ship.nix `entry`) and the real tier's sshd uses:
// scripts/test-state-ship-eval.sh checks the module's text against this same literal
func TestAuthorizedKeyLineIsTheModulesForm(t *testing.T) {
	got := AuthorizedKeyLine("10.66.0.2", "/run/wrappers/bin/sudo -n /store/p/bin/stateship -config /store/c.json send", "ssh-ed25519 AAAAK")
	want := `restrict,from="10.66.0.2",command="/run/wrappers/bin/sudo -n /store/p/bin/stateship -config /store/c.json send" ssh-ed25519 AAAAK`
	if got != want {
		t.Fatalf("%q", got)
	}
}
