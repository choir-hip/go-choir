package agentcore

import (
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
)

// Retire stale Management intake instructions (2026-12-22): the admitter
// inbox prompt told management that "the platform starts an intake task for
// each new arrival". Fresh captures are routed to the Capture Desk and handled
// by the Capture Router now. Ways it can fail:
//   - the prompt still says fresh captures are already delegated to host
//     intake tasks;
//   - it omits the Capture Router, leaving management to delegate fresh
//     captures with choir.Delegate.
func TestAdmitterInboxPromptRoutesFreshCapturesThroughCaptureRouter(t *testing.T) {
	for _, want := range []string{"Capture Router", "Capture Desk", "Fresh captures", "choir.Delegate"} {
		if !strings.Contains(admitterInboxPrompt, want) {
			t.Errorf("admitter inbox prompt lacks %q", want)
		}
	}
	for _, stale := range []string{
		"The platform starts an intake task",
		"platform starts an intake task for each new arrival",
		"most are already delegated to tasks",
	} {
		if strings.Contains(admitterInboxPrompt, stale) {
			t.Errorf("admitter inbox prompt still says %q", stale)
		}
	}
	if got, ok := recordsInboxPromptFor(agentprofile.Management); !ok || got != admitterInboxPrompt {
		t.Fatalf("recordsInboxPromptFor(management) = %q, %v; want the admitter prompt", got, ok)
	}
	for _, verb := range []string{"Delegate", "Decline"} {
		if !strings.Contains(admitterInboxPrompt, "choir."+verb) {
			t.Errorf("admitter inbox prompt lacks choir.%s", verb)
		}
	}
	if !strings.Contains(admitterInboxPrompt, "never open or feed a story yourself for a fresh capture") {
		t.Error("admitter inbox prompt no longer forbids opening/feeding stories for fresh captures")
	}
}
