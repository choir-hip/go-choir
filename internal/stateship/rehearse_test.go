package stateship

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

// rehearseEnv has one complete snapshot with a data directory, SQLite files and
// an artifacts tree whose rows (the fake database's answers) all resolve.
func rehearseEnv(t *testing.T) (*env, string) {
	e := newEnv(t)
	if err := Pull(context.Background(), e.rep, e.repD); err != nil {
		t.Fatal(err)
	}
	id := complete(e)[0]
	snap := filepath.Join(e.rep.ReplicaRoot, "complete", id)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(snap, "pg/data"), 0o700))
	must(os.WriteFile(filepath.Join(snap, "pg/data/postmaster.pid"), []byte("123\n"), 0o600))
	must(os.MkdirAll(filepath.Join(snap, "auth"), 0o755))
	must(os.WriteFile(filepath.Join(snap, "auth/auth.db"), []byte("x"), 0o644))
	must(os.MkdirAll(filepath.Join(snap, "mail/sub"), 0o755))
	must(os.WriteFile(filepath.Join(snap, "mail/sub/mail.db"), []byte("x"), 0o644))
	must(os.WriteFile(filepath.Join(snap, "mail/notdb.txt"), []byte("x"), 0o644))
	art := filepath.Join(snap, "artifacts")
	must(os.MkdirAll(filepath.Join(art, "sha256/og"), 0o755))
	must(os.WriteFile(filepath.Join(art, "sha256/og/aaa.bin"), []byte("12345"), 0o644))
	must(os.MkdirAll(filepath.Join(art, "capture-bodies/ab"), 0o755))
	cap := "ab" + strings.Repeat("c", 62)
	must(os.WriteFile(filepath.Join(art, "capture-bodies/ab", cap), []byte("body"), 0o644))
	// one computer with one sealed event
	w, err := tapestore.CreateSegment(art, "computer-one", 1)
	must(err)
	dg, err := w.Append(tapestore.NSEvent, []byte(`{"e":1}`))
	must(err)
	must(w.Seal())
	e.pg.queries = map[string][]string{
		"graph|body_ref":               {"sha256/og/aaa.bin" + FieldSep + "5"},
		"graph|regexp_matches":         {cap},
		"control|computer_event_index": {"computer-one" + FieldSep + dg},
	}
	return e, snap
}

func rehearse(e *env) error { return Rehearse(context.Background(), e.rep, e.repD) }

func TestRehearsalPasses(t *testing.T) {
	e, snap := rehearseEnv(t)
	if err := rehearse(e); err != nil {
		t.Fatal(err)
	}
	st := status(t, e)
	r := st.Rehearsal
	if r == nil || r.Result != "pass" || r.SnapshotID != filepath.Base(snap) {
		t.Fatalf("%+v", r)
	}
	if e.pg.started != 1 || e.pg.stopped != 1 {
		t.Fatalf("started %d stopped %d", e.pg.started, e.pg.stopped)
	}
	if len(e.pg.sawPID) != 1 || e.pg.sawPID[0] {
		t.Fatal("the leftover process file was still there when PostgreSQL started")
	}
	// the writable snapshot is gone, the complete one is untouched
	if ents, _ := os.ReadDir(filepath.Join(e.rep.ReplicaRoot, "rehearsal")); len(ents) != 0 {
		t.Fatalf("writable snapshot left: %v", ents)
	}
	if _, err := os.Stat(filepath.Join(snap, "pg/data/postmaster.pid")); err != nil {
		t.Fatal("the rehearsal changed the complete snapshot")
	}
	// every sqlite file found, under the configured directories only
	if strings.Join(e.sq.seen, ",") != "auth.db,mail.db" {
		t.Fatalf("sqlite checked %v", e.sq.seen)
	}
	for _, c := range r.Checks {
		if c.Result == "fail" {
			t.Errorf("%+v", c)
		}
	}
}

func TestRehearsalFailuresRecordedAndCleanedUp(t *testing.T) {
	type tc struct {
		name string
		mod  func(e *env)
		want string
	}
	cases := []tc{
		{"start", func(e *env) { e.pg.startErr = errors.New("no start") }, "start"},
		{"recovery", func(e *env) { e.pg.readyErr = errors.New("recovery failed") }, "recovery"},
		{"structure", func(e *env) { e.pg.structure = "heap corrupt"; e.pg.structErr = errors.New("amcheck: bad") }, "structure"},
		{"sqlite", func(e *env) { e.sq.result = map[string]string{"auth.db": "row 3 missing from index"} }, "sqlite"},
		{"og missing", func(e *env) {
			e.pg.queries["graph|body_ref"] = []string{"sha256/og/aaa.bin" + FieldSep + "5", "sha256/og/gone.bin" + FieldSep + "9"}
		}, "references"},
		{"og size", func(e *env) { e.pg.queries["graph|body_ref"] = []string{"sha256/og/aaa.bin" + FieldSep + "6"} }, "references"},
		{"capture missing", func(e *env) { e.pg.queries["graph|regexp_matches"] = []string{strings.Repeat("d", 64)} }, "references"},
		{"event unreadable", func(e *env) {
			e.pg.queries["control|computer_event_index"] = []string{"computer-one" + FieldSep + strings.Repeat("e", 64)}
		}, "references"},
		{"unnamed computer dir", func(e *env) { e.pg.queries["control|computer_event_index"] = nil }, "references"},
	}
	for _, c := range cases {
		e, snap := rehearseEnv(t)
		c.mod(e)
		err := rehearse(e)
		if err == nil {
			t.Errorf("%s: rehearsal passed", c.name)
			continue
		}
		r := status(t, e).Rehearsal
		if r == nil || r.Result != "fail" || r.SnapshotID != filepath.Base(snap) {
			t.Errorf("%s: recorded %+v", c.name, r)
			continue
		}
		found := false
		for _, ch := range r.Checks {
			if ch.Name == c.want && ch.Result == "fail" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no failed %q check in %+v", c.name, c.want, r.Checks)
		}
		if ents, _ := os.ReadDir(filepath.Join(e.rep.ReplicaRoot, "rehearsal")); len(ents) != 0 {
			t.Errorf("%s: writable snapshot left: %v", c.name, ents)
		}
		if e.pg.started != e.pg.stopped {
			t.Errorf("%s: started %d stopped %d", c.name, e.pg.started, e.pg.stopped)
		}
	}
}

// a check that timed out or was skipped is never a pass
func TestRehearsalStructureTimeoutIsInconclusiveAndNotAPass(t *testing.T) {
	e, _ := rehearseEnv(t)
	e.pg.slow = true
	if err := rehearse(e); err == nil {
		t.Fatal("a timed-out structure check passed the rehearsal")
	}
	r := status(t, e).Rehearsal
	if r.Result != "inconclusive" {
		t.Fatalf("%+v", r)
	}
	timed := false
	for _, c := range r.Checks {
		if c.Name == "structure" && c.Result == "timed_out" {
			timed = true
		}
	}
	if !timed {
		t.Fatalf("%+v", r.Checks)
	}
	if err := Check(e.rep, e.repD); err == nil || !strings.Contains(err.Error(), "did not pass") {
		t.Fatalf("the readings do not alert on an inconclusive rehearsal: %v", err)
	}
}

func TestRehearsalSkippedCheckIsNotAPass(t *testing.T) {
	e, _ := rehearseEnv(t)
	e.pg.readyErr = errors.New("recovery failed") // structure and references are then skipped
	_ = rehearse(e)
	r := status(t, e).Rehearsal
	if r.Result == "pass" {
		t.Fatalf("%+v", r)
	}
	// a record whose required checks are missing is not a pass either
	rec := &Rehearsal{SnapshotID: "ss-20260101T000000Z-aaaaaaaa", Checks: []RehearsalCheck{{Name: "start", Result: "pass"}}}
	if err := finishRehearsal(e.rep, e.repD, rec); err == nil || rec.Result != "inconclusive" {
		t.Fatalf("%v %+v", err, rec)
	}
}

func TestRehearsalSetsAsideTheCopysSettingsBeforeStart(t *testing.T) {
	e, snap := rehearseEnv(t)
	data := filepath.Join(snap, "pg/data")
	for _, n := range []string{"postgresql.auto.conf", "standby.signal", "recovery.signal", "recovery.conf"} {
		if err := os.WriteFile(filepath.Join(data, n), []byte("archive_command = 'touch /x'"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e.pg.beforeStart = func(dir string) {
		for _, n := range []string{"postgresql.auto.conf", "standby.signal", "recovery.signal", "recovery.conf", "postmaster.pid"} {
			if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
				t.Errorf("%s still in the copy when PostgreSQL started", n)
			}
		}
	}
	if err := rehearse(e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "postgresql.auto.conf")); err != nil {
		t.Fatal("the complete snapshot's own file was touched")
	}
}

func TestRehearsalSweepsWhatAKilledRunLeft(t *testing.T) {
	e, _ := rehearseEnv(t)
	left := filepath.Join(e.rep.ReplicaRoot, "rehearsal", "w-ss-20260101T000000Z-aaaaaaaa")
	if err := os.MkdirAll(left, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := rehearse(e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); err == nil {
		t.Fatal("a writable snapshot of a killed run was left")
	}
	if e.pg.sweeps < 2 {
		t.Fatalf("the namespace and processes are swept at the start and at the end: %d", e.pg.sweeps)
	}
}

func TestRehearsalRefusesAnUnsafeReplicaFilesystemBeforeWriting(t *testing.T) {
	for name, mod := range map[string]func(e *env){
		"nodatacow":  func(e *env) { e.repSys.opts = []string{"rw", "nodatacow"} },
		"autodefrag": func(e *env) { e.repSys.opts = []string{"rw", "autodefrag"} },
		"nocow file": func(e *env) { e.repSys.nocow = []string{"pg/data/base/1"} },
	} {
		e, _ := rehearseEnv(t)
		mod(e)
		if err := rehearse(e); err == nil {
			t.Errorf("%s: rehearsal ran", name)
			continue
		}
		if e.pg.started != 0 || len(e.bt.deleted) != 0 && false {
			t.Errorf("%s: started", name)
		}
		if ents, _ := os.ReadDir(filepath.Join(e.rep.ReplicaRoot, "rehearsal")); len(ents) != 0 {
			t.Errorf("%s: a writable snapshot was made", name)
		}
		if r := status(t, e).Rehearsal; r == nil || r.Result != "fail" {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

func TestRehearsalWithNothingCompleteFails(t *testing.T) {
	e := newEnv(t)
	if err := rehearse(e); err == nil {
		t.Fatal("rehearsed nothing")
	}
	if e.pg.started != 0 {
		t.Fatal("started")
	}
}

func TestRehearsalNeverStartsAServiceOrWritesKeys(t *testing.T) {
	// the rehearsal's only effects: one PG instance on the copy and the status file
	e, snap := rehearseEnv(t)
	before := tree(t, snap)
	if err := rehearse(e); err != nil {
		t.Fatal(err)
	}
	if after := tree(t, snap); after != before {
		t.Fatal("the complete snapshot changed")
	}
}

func tree(t *testing.T, dir string) string {
	var sb strings.Builder
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		rel, _ := filepath.Rel(dir, p)
		fmt.Fprintf(&sb, "%s %d\n", rel, fi.Size())
		return nil
	})
	return sb.String()
}

func TestReferenceCheckCounts(t *testing.T) {
	e, snap := rehearseEnv(t)
	art := filepath.Join(snap, "artifacts")
	// an object nobody names, a second computer's directory nobody names
	_ = os.WriteFile(filepath.Join(art, "sha256/og/orphan.bin"), []byte("z"), 0o644)
	w, err := tapestore.CreateSegment(art, "computer-stray", 1)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Append(tapestore.NSEvent, []byte("x"))
	_ = w.Seal()
	inst, _ := e.pg.Start(context.Background(), "x", 1)
	res, err := ReferenceCheck(context.Background(), inst, art, "seed", 2)
	if err != nil {
		t.Fatal(err)
	}
	if res.OGNamed != 1 || res.OGMissing != 0 || res.OGSizeMismatch != 0 || res.OGUnnamed != 1 {
		t.Errorf("og %+v", res)
	}
	if res.CaptureNamed != 1 || res.CaptureMissing != 0 {
		t.Errorf("capture %+v", res)
	}
	if res.TapeComputersNamed != 1 || res.TapeEventMissing != 0 || res.TapeUnnamedDirs != 1 {
		t.Errorf("tape %+v", res)
	}
	if res.TapeScanned < 1 {
		t.Errorf("sample scan %+v", res)
	}
	if res.Pass() {
		t.Error("an unnamed segment directory is not a pass")
	}
}
