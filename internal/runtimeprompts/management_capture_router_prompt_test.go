package runtimeprompts

import (
	"strings"
	"testing"
)

// Retire stale Management intake instructions (2026-12-22): live captures are
// routed to the Capture Desk and handled by the Capture Router, so the
// management prompt must say so and must not teach the retired host-minted
// intake task path. Ways it can fail:
//   - the overlay still says the platform starts an intake task per arrival;
//   - management is still told fresh arrivals are already delegated to tasks;
//   - the Capture Router is never named, so management believes it owns fresh
//     captures and calls choir.Delegate.Captures("intake", ...).
func TestRLMManagementOverlayRoutesFreshCapturesThroughCaptureRouter(t *testing.T) {
	for _, labels := range []bool{false, true} {
		overlay := RLMManagementOverlay(RLMManagementOverlayOptions{IntakeLabels: labels})
		for _, want := range []string{"Capture Router", "Capture Desk", "Fresh captures"} {
			if !strings.Contains(overlay, want) {
				t.Errorf("management overlay (labels %v) lacks %q", labels, want)
			}
		}
		for _, stale := range []string{
			"the platform starts an intake task",
			"Captures arrive already delegated",
			"A captures record you see has usually been delegated already",
			"Delegate capture intake",
			"Keep choir.Delegate (below)",
			"Delegate unrouted or residual capture intake",
			"recorded as a correction Jev learns from",
		} {
			if strings.Contains(overlay, stale) {
				t.Errorf("management overlay (labels %v) still says %q", labels, stale)
			}
		}
	}
}
