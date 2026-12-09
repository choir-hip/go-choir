package store

import (
	"sort"
	"strings"
	"testing"
)

// "Safe" in textureSourceSetReplaySafe is judged against today's replay rule
// (ogLeafMigrate). A later vocabulary rule that rewrites a leaf of an
// already-marked revision would move that revision's derived ids with no
// version bump. This table pins what the rule does to a corpus of desk
// tokens, prefixes and infixes and of ordinary words; a change to the rule
// that moves any entry fails here and must be decided deliberately: add a
// projection version (and keep version 1) or make the safety test refuse the
// new class. Residual: a new rule for a token outside this corpus is not
// caught by this test.
func TestReplayLeafRuleIsPinnedForTheSourceSetSafetyTest(t *testing.T) {
	corpus := []string{
		"texture", "Texture", "TEXTURE", "conductor", "Conductor", "processor", "reconciler", "email", "Email", "mail", "Mail",
		"research", "Research", "researcher", "Researcher", "engineering", "Engineering", "verifier", "Verifier", "management", "Management",
		"super", "Super", "researcher:doc-1", "Researcher:doc-1", "super:abc", "texture:doc-1", "x-super-y", "run-super-1", "email:inbox",
		"obj:choir.x:abc:key-1", "edge:abc",
		"web_url", "text_quote", "numbered_ref", "confirms", "source", "agent-one", "https://example.com/a", "Plain title",
		"2026-12-08T12:00:00.123456Z", "run-texture-target", "document-texture-target", "owner-lifecycle", "computer-lifecycle",
	}
	var lines []string
	for _, v := range corpus {
		m, changed := ogLeafMigrate(v)
		lines = append(lines, v+" => "+m+" "+boolWord(changed))
	}
	sort.Strings(lines)
	got := strings.Join(lines, "\n")
	if got != pinnedReplayLeafRule {
		t.Fatalf("ogLeafMigrate's rule moved for the pinned corpus; decide a projection version or a safety refusal, then update this table:\n%s", got)
	}
}

func boolWord(b bool) string {
	if b {
		return "changed"
	}
	return "same"
}

const pinnedReplayLeafRule = `2026-12-08T12:00:00.123456Z => 2026-12-08T12:00:00.123456Z same
Conductor => conductor changed
Email => email changed
Engineering => engineering changed
Mail => Mail same
Management => Management same
Plain title => Plain title same
Research => research changed
Researcher => research changed
Researcher:doc-1 => Researcher:doc-1 same
Super => management changed
TEXTURE => texture changed
Texture => texture changed
Verifier => verifier changed
agent-one => agent-one same
computer-lifecycle => computer-lifecycle same
conductor => conductor same
confirms => confirms same
document-texture-target => document-texture-target same
edge:abc => edge:abc same
email => email same
email:inbox => email:inbox same
engineering => engineering same
https://example.com/a => https://example.com/a same
mail => mail same
management => management same
numbered_ref => numbered_ref same
obj:choir.x:abc:key-1 => obj:choir.x:abc:key-1 same
owner-lifecycle => owner-lifecycle same
processor => processor same
reconciler => reconciler same
research => research same
researcher => research changed
researcher:doc-1 => research:doc-1 changed
run-super-1 => run-management-1 changed
run-texture-target => run-texture-target same
source => source same
super => management changed
super:abc => management:abc changed
text_quote => text_quote same
texture => texture same
texture:doc-1 => texture:doc-1 same
verifier => verifier same
web_url => web_url same
x-super-y => x-super-y same`
