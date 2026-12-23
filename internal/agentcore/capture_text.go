package agentcore

import (
	"strings"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
)

// Small text helpers the capture path shares (capture_router.go,
// event_layer.go, story_match.go, the research digest).

var intakeStopwords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true, "after": true, "over": true, "says": true, "into": true,
	"that": true, "this": true, "are": true, "was": true, "has": true, "have": true, "its": true, "les": true, "des": true,
	"une": true, "los": true, "las": true, "del": true, "por": true, "con": true, "que": true, "der": true, "die": true,
	"das": true, "und": true, "mit": true, "von": true, "para": true, "com": true, "uma": true,
}

// titleTokens are a title's lower-cased words of three or more runes.
func titleTokens(title string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) {
		if len([]rune(w)) >= 3 && !intakeStopwords[w] {
			out[w] = true
		}
	}
	return out
}

func intakeClip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if runes := []rune(s); len(runes) > n {
		return strings.TrimSpace(string(runes[:n])) + "…"
	}
	return s
}

// docOfStoryRef is the document id a story ref (texture:<doc>) names.
func docOfStoryRef(ref string) string {
	return strings.TrimPrefix(strings.TrimSpace(ref), deskmanifest.DocumentCustodianName()+":")
}
