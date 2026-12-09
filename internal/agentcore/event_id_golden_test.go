package agentcore

import "testing"

// The guest's event id and the host's recomputation are one function
// (internal/eventid.ID): eventID delegates to it, and these golden values are
// the same as internal/eventid/eventid_test.go. Mutation: eventID computes its
// own hash, or the neutral package's formula changes.
func TestEventIDIsTheNeutralPackagesID(t *testing.T) {
	for _, g := range []struct{ computer, capture, want string }{
		{"computer-1", "obj:choir.web_capture:o1:key-abc", "ev-cd257a08eb5b0b64b459"},
		{"c2", "cap-2", "ev-c7f4ca67b356ca8e17d3"},
	} {
		if got := eventID(g.computer, g.capture); got != g.want {
			t.Errorf("eventID(%q, %q) = %s, want %s", g.computer, g.capture, got, g.want)
		}
	}
}
