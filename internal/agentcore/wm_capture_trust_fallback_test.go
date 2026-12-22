package agentcore

import (
	"context"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Failure-first test for wm_capture.go snapshot fallback: a failed Snapshot
// load must report unknown/neutral capture trust, never the false full-trust
// value CaptureTrustScore: 1.0.
func TestWMCaptureTrustSnapshotFailureReportsUnknownNotFullTrust(t *testing.T) {
	rt, _ := testRuntime(t)
	owner, computer := "owner-capture-trust-fallback", rt.TextureComputerID()
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	rec := &types.RunRecord{
		RunID:      "run-capture-trust-fallback",
		OwnerID:    owner,
		ComputerID: computer,
	}
	handles := map[string]texturewrite.Source{
		"r1.c1": {Handle: "r1.c1", CaptureID: "cap-capture-trust-fallback"},
	}
	fallback := rt.textureCaptureTrustBudget(canceledCtx, rec, "doc-capture-trust", "rev-capture-trust", 1, handles)
	if fallback == nil {
		t.Fatal("expected non-nil fail-closed fallback budget on snapshot error")
	}
	if fallback.CaptureTrustScore == 1.0 {
		t.Fatalf("snapshot failure reported false full trust CaptureTrustScore=1.0: %+v", fallback)
	}
	if fallback.CaptureTrustScore != 0 {
		t.Fatalf("snapshot failure CaptureTrustScore = %v, want 0 (unknown)", fallback.CaptureTrustScore)
	}
	if !fallback.NTooSmall {
		t.Fatalf("snapshot failure fallback must remain NTooSmall/warming_up: %+v", fallback)
	}
	if fallback.RawReadFloor != worldmachine.CaptureRawReadFloor || fallback.RawReadShare != worldmachine.DefaultCaptureRawReadShare {
		t.Fatalf("snapshot failure fallback changed share/floor: %+v", fallback)
	}
	_, section := texturewrite.BoundFrameCaptureTrustBudget(fallback)
	if strings.Contains(section, "trust=1.00") {
		t.Fatalf("rendered fallback section still claims trust=1.00:\n%s", section)
	}
}
