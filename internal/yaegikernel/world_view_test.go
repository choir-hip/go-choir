package yaegikernel

import (
	"strings"
	"testing"
)

// K9 WM3b: choir.WorldView is exclusively on the first-party Methods desk's
// surface and rejects unknown fields or unauthorized desks.
func TestWorldViewIsMethodsDeskAlone(t *testing.T) {
	registerSurfaceProbeApp()
	for _, role := range []string{"management", "research", "texture", "engineering", "app:surfaceprobe", "app:mail-reader-drill", "app:methods"} {
		has := strings.Contains(DeskSurface(role, "", false), "choir.WorldView(")
		if want := role == "app:methods"; has != want {
			t.Errorf("role %s: choir.WorldView on surface = %v, want %v", role, has, want)
		}
	}

	other := &ChoirScope{desk: "app:surfaceprobe"}
	if _, err := other.WorldView(nil); err == nil {
		t.Fatal("a desk without WorldView verb called it")
	}

	methods := &ChoirScope{desk: "app:methods"}
	if _, err := methods.WorldView(map[string]any{"raw_captures": true}); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("expected unknown field refusal, got %v", err)
	}
}
