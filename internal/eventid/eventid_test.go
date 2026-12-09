package eventid

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"testing"
)

// F31 (the neutral half): the golden ids below were computed from the formula
// the guest has used since the event layer (internal/agentcore/event_layer.go
// eventID: "ev-" + hex(sha256(computer NUL capture)[:10])), independently of
// this package. A change of the formula here, or of the separator, moves them.
func TestIDIsTheGuestsFormulaOverFixedInputs(t *testing.T) {
	golden := []struct{ computer, capture, want string }{
		{"computer-1", "obj:choir.web_capture:o1:key-abc", "ev-cd257a08eb5b0b64b459"},
		{"c2", "cap-2", "ev-c7f4ca67b356ca8e17d3"},
	}
	form := regexp.MustCompile(`^ev-[0-9a-f]{20}$`)
	for _, g := range golden {
		got := ID(g.computer, g.capture)
		if got != g.want {
			t.Errorf("ID(%q, %q) = %s, want %s", g.computer, g.capture, got, g.want)
		}
		sum := sha256.Sum256([]byte(g.computer + "\x00" + g.capture))
		if inline := "ev-" + hex.EncodeToString(sum[:10]); got != inline {
			t.Errorf("ID differs from the inline formula: %s vs %s", got, inline)
		}
		if !form.MatchString(got) {
			t.Errorf("id %q is not ev- and 20 hex digits", got)
		}
	}
	if ID("a", "bc") == ID("ab", "c") {
		t.Error("the computer and the capture are not separated")
	}
}
