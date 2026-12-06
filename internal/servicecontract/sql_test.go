package servicecontract

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Failure list: the SQL's name pattern drifting from ServiceNameRE; the
// constraint's form test drifting from IsServiceID's prefix; the constraint
// name constant not in the statement; any non-test Go file in the repository
// outside this package naming the SQL constants (it
// is not applied by anything yet); the restart bound: three recorded, the
// fourth held, old ones aging out, nothing mutated.

func TestSQLAgreesWithTheGoForms(t *testing.T) {
	for _, sql := range []string{PlacementsKindConstraintSQL, ServiceStateTableSQL} {
		if !strings.Contains(sql, ServiceNameRE.String()[1:len(ServiceNameRE.String())-1]) { // without ^ and $
			t.Errorf("SQL does not carry the service name pattern %s", ServiceNameRE)
		}
	}
	if !strings.Contains(PlacementsKindConstraintSQL, "'^service:[a-z][a-z0-9-]{1,30}$'") {
		t.Error("the id pattern in the constraint is not ^service:<ServiceNameRE>$")
	}
	if !strings.Contains(PlacementsKindConstraintSQL, "left(computer_id, "+strconv.Itoa(len(ServiceIDPrefix))+") = '"+ServiceIDPrefix+"'") {
		t.Error("the constraint's prefix test is not ServiceIDPrefix")
	}
	if !strings.Contains(PlacementsKindConstraintSQL, "CONSTRAINT "+PlacementsKindConstraintName) ||
		!strings.Contains(PlacementsKindConstraintExistsSQL, "'"+PlacementsKindConstraintName+"'") {
		t.Error("the constraint name constant is not in the statements")
	}
	for _, s := range []string{PlacementsKindColumnSQL, PlacementsKindConstraintSQL, ServiceStateTableSQL, PlacementsRecoveringScopeSQL} {
		if strings.Contains(s, ";") {
			t.Error("one statement per constant")
		}
	}
	// Revision 3: nothing about state, stuck or target site in the CHECK; no
	// desired or operator epoch in service_state.
	for _, banned := range []string{"state IN", "stuck", "target_site_id"} {
		if strings.Contains(PlacementsKindConstraintSQL, banned) {
			t.Errorf("the CHECK constrains %q, which would foreclose the S8 mover", banned)
		}
	}
	for _, banned := range []string{"desired", "operator_stopped_epoch"} {
		if strings.Contains(ServiceStateTableSQL, banned) {
			t.Errorf("service_state has %q", banned)
		}
	}
	if !strings.HasSuffix(PlacementsRecoveringScopeSQL, "AND kind = 'computer'") {
		t.Error("the recovering rewrite must be scoped to computers")
	}
	if !regexp.MustCompile(`name\s+VARCHAR\(31\)`).MatchString(ServiceStateTableSQL) {
		t.Error("service_state.name is 31 wide, the longest service name")
	}
}

// TestOnlyThePlacementSchemaStepAppliesTheSQL: station S1 wired the migration
// into placement.Store's schema step (internal/placement/store.go), and that
// file alone names the statements; every one of them, the precheck included, is
// used there. Tests may name them (sqlpg_test.go in this package does).
func TestOnlyThePlacementSchemaStepAppliesTheSQL(t *testing.T) {
	root := filepath.Join("..", "..")
	const home = "internal/placement/store.go"
	names := []string{"PlacementsKindColumnSQL", "PlacementsKindConstraintSQL", "PlacementsKindConstraintExistsSQL", "ServiceStateTableSQL", "PlacementsRecoveringScopeSQL", "PlacementsKindPrecheckSQL"}
	var hits []string
	found := map[string]bool{}
	for _, top := range []string{"internal", "cmd"} {
		_ = filepath.WalkDir(filepath.Join(root, top), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
				return nil
			}
			slash := filepath.ToSlash(p)
			if strings.Contains(slash, "internal/servicecontract/") {
				return nil
			}
			b, _ := os.ReadFile(p)
			for _, n := range names {
				if !strings.Contains(string(b), n) {
					continue
				}
				if strings.HasSuffix(slash, home) {
					found[n] = true
				} else if !strings.HasSuffix(slash, "_test.go") {
					hits = append(hits, p+": "+n)
				}
			}
			return nil
		})
	}
	if len(hits) != 0 {
		t.Errorf("the migration text is referenced outside %s: %v", home, hits)
	}
	for _, n := range names {
		if !found[n] {
			t.Errorf("%s is not applied by %s", n, home)
		}
	}
}

func TestApplyRestart(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	var rs []time.Time
	var held bool
	for i := 0; i < 3; i++ {
		rs, held = ApplyRestart(rs, t0.Add(time.Duration(i)*10*time.Minute), time.Hour, 3)
		if held {
			t.Fatalf("restart %d held", i+1)
		}
	}
	if len(rs) != 3 {
		t.Fatalf("%v", rs)
	}
	snapshot := append([]time.Time(nil), rs...)
	next, held := ApplyRestart(rs, t0.Add(30*time.Minute), time.Hour, 3)
	if !held || len(next) != 3 {
		t.Errorf("the fourth in the hour: held=%v next=%v", held, next)
	}
	for i := range rs {
		if rs[i] != snapshot[i] {
			t.Error("input mutated")
		}
	}
	// The first (t0) ages out at t0+1h exactly (a time AT the window edge is out).
	next, held = ApplyRestart(rs, t0.Add(time.Hour), time.Hour, 3)
	if held || len(next) != 3 {
		t.Errorf("after the oldest ages out: held=%v next=%v", held, next)
	}
	if next, held = ApplyRestart(nil, t0, time.Hour, 3); held || len(next) != 1 {
		t.Error("first restart")
	}
}

func TestHeldNowIsDerivedAndLiftsByItself(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rs := []time.Time{t0, t0.Add(10 * time.Minute), t0.Add(20 * time.Minute)}
	if !HeldNow(rs, t0.Add(30*time.Minute), time.Hour, 3) {
		t.Error("three inside the hour is held")
	}
	if HeldNow(rs, t0.Add(61*time.Minute), time.Hour, 3) {
		t.Error("the oldest aged out: the hold lifts by itself")
	}
	if HeldNow(rs[:2], t0.Add(30*time.Minute), time.Hour, 3) || HeldNow(nil, t0, time.Hour, 3) {
		t.Error("fewer than max")
	}
}
