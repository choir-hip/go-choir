package textureowner

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Draft rebase over multibyte prose must keep both the newer head edit and the
// user's new text as valid UTF-8 (go-diff patch fixes in v1.4.x).
func TestRebaseUserDraftContentKeepsMultibyteEdits(t *testing.T) {
	base := "héllo\nwörld\n"
	head := "héllo\nwörld\nhead edit ✓\n"
	user := "héllo\nwörld\nuser edit ✓\n"
	merged, strategy, ok := rebaseUserDraftContent(base, head, user, "rev-old")
	if !ok || strategy != "diff_match_patch" {
		t.Fatalf("rebase = (%q, %q, %v), want clean diff_match_patch", merged, strategy, ok)
	}
	if !utf8.ValidString(merged) {
		t.Fatalf("merged content is not valid UTF-8: %q", merged)
	}
	if !strings.Contains(merged, "head edit ✓") || !strings.Contains(merged, "user edit ✓") {
		t.Fatalf("merged content lost an edit: %q", merged)
	}
}

// A changed head that no longer fits the user's patch falls back to the
// explicit recovered-draft shape without panicking.
func TestRebaseUserDraftContentFallsBackOnShorterHead(t *testing.T) {
	base := "line1\nline2\nline3\nline4\nline5\n"
	head := "a\n"
	user := "line1 changed\nline2\nline3\nline4\nline5\n"
	merged, strategy, ok := rebaseUserDraftContent(base, head, user, "rev-old")
	if ok || strategy != "append_recovered_draft" {
		t.Fatalf("rebase = (%q, %q, %v), want append_recovered_draft", merged, strategy, ok)
	}
	if !strings.Contains(merged, "line1 changed") || !strings.Contains(merged, "rev-old") {
		t.Fatalf("recovered draft missing user text or parent id: %q", merged)
	}
}
