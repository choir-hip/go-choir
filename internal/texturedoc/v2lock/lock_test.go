package v2lock

// The v2 block vocabulary is locked like the desk protocol (internal/deskprotocol, F1 to F17): a surface extracted from the Go types, one lock per version in
// internal/texturedoc/lock/, a checker that classifies a change as none, patch, minor or major and refuses a change whose version did not move by enough.
// Exact is pre-1.0 with no API stability, so this lock, not Exact's, is what keeps stored revisions readable (design 2.3).
//
// Ways it can fail, written before the code:
//   - L1  the surface changes and texturedoc.V2Version does not move (a new block kind, a new field, a new enum value, a raised bound)
//   - L2  texturedoc.V2Version moves by less than the change needs (a closed enum gaining a value is major)
//   - L3  a lock is edited in place, renamed or deleted
//   - L4  a broken extractor yields a small surface that matches a small lock (floors)
//   - L5  the extraction depends on the machine or on map order
//   - L6  the vocabulary the validator uses and the vocabulary the lock records are two lists

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskprotocol"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

func TestV2SurfaceEqualsItsLock(t *testing.T) {
	locks, err := LoadLocks("../lock")
	if err != nil {
		t.Fatal(err)
	}
	var at *deskprotocol.Surface
	for _, l := range locks {
		if l.Version == texturedoc.V2Version {
			at = l
		}
	}
	if at == nil {
		t.Fatalf("no lock for texturedoc.V2Version %s: run `go run ./cmd/texturedoc-lock --write` once the bump is right", texturedoc.V2Version)
	}
	cur := Surface()
	if !at.Equal(cur) {
		res := deskprotocol.Classify(at, cur)
		t.Fatalf("the v2 surface differs from lock %s (%s change): locks are never edited; bump texturedoc.V2Version by at least a %s step and --write a new lock:\n%s",
			at.Version, res.Level, res.Level, deskprotocol.FormatChanges(res))
	}
}

func TestV2LockSetIsSteppedEnough(t *testing.T) {
	locks, err := LoadLocks("../lock")
	if err != nil {
		t.Fatal(err)
	}
	if problems := CheckLockSet(locks); len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
}

func TestV2SurfaceFloorsAndDeterminism(t *testing.T) {
	a, b := Surface(), Surface()
	if !a.Equal(b) {
		t.Fatal("two extractions differ")
	}
	ja, _ := a.Marshal()
	jb, _ := b.Marshal()
	if string(ja) != string(jb) {
		t.Fatal("two extractions are not byte equal")
	}
	if len(a.Names) < MinNames {
		t.Errorf("the surface has %d names, below the floor %d", len(a.Names), MinNames)
	}
	for _, must := range []string{"texturedoc.Scenario", "texturedoc.ClaimRow", "texturedoc.ExprNode", "texturedoc.BlockKinds", "texturedoc.Verdicts", "texturedoc.ExprOps", "texturedoc.MaxExprNodes", "texturedoc.MaxClaimRows"} {
		if _, ok := a.Names[must]; !ok {
			t.Errorf("the surface lacks %s", must)
		}
	}
	// L6: the lock lists exactly the vocabulary the validator checks against
	for _, kind := range texturedoc.V2BlockKinds {
		if got := a.Names["texturedoc.BlockKinds"].Values[kind]; got != kind {
			t.Errorf("block kind %q is not in the lock's enum (%q)", kind, got)
		}
	}
	if q := a.Names["texturedoc.MaxExprNodes"]; !q.Quota || q.Value != "40" {
		t.Errorf("MaxExprNodes in the lock: %+v", q)
	}
}

func TestV2LockClassifiesChangesLikeTheDeskProtocol(t *testing.T) {
	base := Surface()
	clone := func() *deskprotocol.Surface {
		raw, _ := base.Marshal()
		var s deskprotocol.Surface
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		return &s
	}
	// a new value in a closed enum is major; a raised bound is minor; a lowered bound is major; a removed block kind is major
	s := clone()
	e := s.Names["texturedoc.Verdicts"]
	e.Values["retracted"] = "retracted"
	s.Names["texturedoc.Verdicts"] = e
	if got := deskprotocol.Classify(base, s).Level; got != deskprotocol.LevelMajor {
		t.Errorf("a new verdict is %s, want major", got)
	}
	s = clone()
	q := s.Names["texturedoc.MaxClaimRows"]
	q.Value = "13"
	s.Names["texturedoc.MaxClaimRows"] = q
	if got := deskprotocol.Classify(base, s).Level; got != deskprotocol.LevelMinor {
		t.Errorf("a raised bound is %s, want minor", got)
	}
	q.Value = "11"
	s.Names["texturedoc.MaxClaimRows"] = q
	if got := deskprotocol.Classify(base, s).Level; got != deskprotocol.LevelMajor {
		t.Errorf("a lowered bound is %s, want major", got)
	}
	s = clone()
	delete(s.Names, "texturedoc.Frame")
	if got := deskprotocol.Classify(base, s).Level; got != deskprotocol.LevelMajor {
		t.Errorf("a removed block is %s, want major", got)
	}
	// a required field added to a block is major (an older writer does not send it)
	s = clone()
	c := s.Names["texturedoc.Clip"]
	c.Fields["Extra"] = deskprotocol.Field{Type: "string", JSON: "extra"}
	s.Names["texturedoc.Clip"] = c
	if got := deskprotocol.Classify(base, s).Level; got != deskprotocol.LevelMajor {
		t.Errorf("a required field added is %s, want major", got)
	}
}

func TestV2LockSetRefusesASmallBumpAndAnEditedLock(t *testing.T) {
	cur := Surface()
	older := Surface()
	older.Version = "1.0.0"
	v := older.Names["texturedoc.Verdicts"]
	delete(v.Values, "contested") // pretend the older lock had one fewer verdict: the step to cur is major
	older.Names["texturedoc.Verdicts"] = v
	if err := older.Seal(); err != nil {
		t.Fatal(err)
	}
	next := Surface()
	next.Version = "1.1.0"
	if err := next.Seal(); err != nil {
		t.Fatal(err)
	}
	if problems := CheckLockSet([]*deskprotocol.Surface{older, next}); len(problems) == 0 {
		t.Error("a minor step over a major change passed")
	}
	_ = cur
	// an edited lock fails its own seal
	dir := t.TempDir()
	raw, _ := Surface().Marshal()
	edited := strings.Replace(string(raw), `"quota": true`, `"quota": false`, 1)
	if err := os.WriteFile(filepath.Join(dir, texturedoc.V2Version+".json"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadLocks(dir); err == nil || !strings.Contains(err.Error(), "edited in place") {
		t.Errorf("an edited lock loaded: %v", err)
	}
	// a lock named for another version
	if err := os.WriteFile(filepath.Join(dir, "9.9.9.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadLocks(dir); err == nil {
		t.Error("a lock under the wrong name loaded")
	}
}
