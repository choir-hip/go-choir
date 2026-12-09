//go:build papercontract

package agentcore

import (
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
	if _, planned := ConsumePlannedRestartMarker(store, now); planned {
		t.Fatal("a marker from the previous epoch read as planned")
	}
	// Consume removed it: a second look finds nothing, so nothing later in the
	// same boot can tell the cut boot from any other crash boot.
	if _, err := os.Stat(PlannedRestartMarkerPath(store)); !os.IsNotExist(err) {
		t.Fatalf("marker still present after consume: %v", err)
	}
	t.Logf("the cut boot's marker is consumed and refused (crash boot); `behind the marker` can never hold on the cut boot")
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
	t.Logf("Runtime.Start returns nothing (runtime.go bootPhase takes func())")
}
