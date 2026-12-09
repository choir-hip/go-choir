//go:build papercontract

package agentcore

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// Paper contract C4: bootstrap timing against the crash boot and marker epochs.
// The cut deploy's planned restart writes its marker with the OLD binary's
// epoch; the NEW binary (epoch bumped, T2 "Cutover") reads it. This models the
// new binary as "a marker one epoch behind this binary".
func TestPaperContractC4CutBootMarkerIsACrashBoot(t *testing.T) {
	store := filepath.Join(t.TempDir(), "store.db")
	now := time.Now().UTC()
	behind := strconv.Itoa(CurrentWorkStateEpoch - 1)
	raw := `{"reason":"platform_update","requested_at":"` + now.Format(time.RFC3339Nano) + `","work_state_epoch":` + behind + `}`
	if err := os.WriteFile(PlannedRestartMarkerPath(store), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	marker, planned := ConsumePlannedRestartMarker(store, now)
	if planned {
		t.Fatal("a marker from the previous epoch read as planned")
	}
	// The boot is a crash boot: what the boot path records, then asks.
	rt := &Runtime{}
	WithBootRestart(marker, planned)(rt)
	if _, boot := rt.BootWasPlannedRestart(); boot || rt.bootResumesWork() {
		t.Fatalf("the cut boot is not a crash boot: planned=%v resumes=%v", boot, rt.bootResumesWork())
	}
	// Consume removed it: a second look finds nothing, so nothing later in the
	// same boot can tell the cut boot from any other crash boot.
	if _, err := os.Stat(PlannedRestartMarkerPath(store)); !os.IsNotExist(err) {
		t.Fatalf("marker still present after consume: %v", err)
	}
	// Positive control: a marker at this binary's epoch is a planned boot that
	// resumes work, so the assertions above can fail.
	cur := filepath.Join(t.TempDir(), "store.db")
	good := `{"reason":"platform_update","requested_at":"` + now.Format(time.RFC3339Nano) + `","work_state_epoch":` + strconv.Itoa(CurrentWorkStateEpoch) + `}`
	if err := os.WriteFile(PlannedRestartMarkerPath(cur), []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	m2, planned2 := ConsumePlannedRestartMarker(cur, now)
	rt2 := &Runtime{}
	WithBootRestart(m2, planned2)(rt2)
	if !planned2 || !rt2.bootResumesWork() {
		t.Fatalf("a current-epoch marker is not a planned boot: planned=%v", planned2)
	}
}

// Start has no error return, and its phases are func(), so a refused
// bootstrap chunk cannot fail the boot's step as close 2 words it.
func TestPaperContractC4StartHasNoErrorReturn(t *testing.T) {
	m, ok := reflect.TypeOf(&Runtime{}).MethodByName("Start")
	if !ok {
		t.Fatal("Runtime.Start missing")
	}
	if m.Type.NumOut() != 0 {
		t.Fatalf("Start returns %d values; the design's failed-boot path may exist", m.Type.NumOut())
	}
	// The phases take a func() and bootPhase returns nothing: read its literal
	// from runtime.go (it is a local closure, so reflection cannot see it).
	file, err := parser.ParseFile(token.NewFileSet(), "runtime.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
			return true
		}
		id, ok := as.Lhs[0].(*ast.Ident)
		lit, isLit := as.Rhs[0].(*ast.FuncLit)
		if !ok || id.Name != "bootPhase" || !isLit {
			return true
		}
		found = true
		ft := lit.Type
		if ft.Results != nil || ft.Params.NumFields() != 2 {
			t.Fatalf("bootPhase has %d params and results %v; the design's failed-boot path may exist", ft.Params.NumFields(), ft.Results)
		}
		fn, ok := ft.Params.List[len(ft.Params.List)-1].Type.(*ast.FuncType)
		if !ok || fn.Params.NumFields() != 0 || fn.Results != nil {
			t.Fatalf("bootPhase's phase parameter is not func()")
		}
		return true
	})
	if !found {
		t.Fatal("bootPhase literal not found in runtime.go")
	}
}
