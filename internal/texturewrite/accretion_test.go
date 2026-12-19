package texturewrite

// The failure list for the accretion guards, written before the code
// (docs/problems/autopaper-stories-accrete-without-bound-2026-12-19.md):
//
//  A1 a revision that condenses (fewer words) or holds the length of a long
//     bloated story is refused: the story can never be repaired;
//  A2 a first publish (the seed is the base) is refused for being long, or a
//     run-on over the paragraph ceiling is let through;
//  A3 a new or growing paragraph over 350 words commits;
//  A4 a 250+-word paragraph grows by a sentence while the story grows;
//  A5 a story over 1,600 words gains words and commits;
//  A6 "<Outlet> reports ..." sentences that restate a kept sentence, with no
//     new number or name, commit;
//  A7 a genuinely new sentence is read as a restatement because it shares
//     words with an old one (new numbers and names always count as new);
//  A8 a sentence edited in place is read as a restatement of the one it
//     replaced, or an attribution wrapper hides the overlap;
//  A9 a small story or an ordinary update (a new fact) is refused;
//  A10 sentence splitting breaks at "U.S.", "Dr." or "3.5" and so counts one
//     sentence as two (or two as one);
//  A11 the refusal does not tell the writer what to do (condense, merge the
//     citation, or hand off for a successor).

import (
	"strings"
	"testing"
)

func refusalText(rs []string) string { return strings.Join(rs, " | ") }

func TestFirstVersionIsRefusedOnlyForARunOnParagraph(t *testing.T) {
	seed := story("Brief")
	long := story("Harbor", paragraphOf(0, 30), paragraphOf(40, 30), paragraphOf(80, 30)) // 3 paragraphs of ~400 words? check below
	if w := WordCount(long[1].Text); w <= RunOnParagraphWords {
		t.Fatalf("fixture paragraph is %d words", w)
	}
	if got := AccretionRefusals(seed, long, true); len(got) != 1 || !strings.Contains(got[0], "runs on") {
		t.Fatalf("A3: run-on first version: %v", got)
	}
	// A2: a long story of tight paragraphs publishes as v1.
	var paras []string
	for i := 0; i < 12; i++ {
		paras = append(paras, paragraphOf(i*5, 5)) // ~70 words each, ~840 words
	}
	if got := AccretionRefusals(seed, story("Harbor", paras...), true); got != nil {
		t.Fatalf("A2: a long first version of short paragraphs refused: %v", got)
	}
}

func TestCondensingOrHoldingLengthIsAlwaysAllowed(t *testing.T) {
	// A bloated story: one 640-word run-on paragraph, and more than 1,600 words.
	bloated := story("Government forms", paragraphOf(0, 46), paragraphOf(50, 46), paragraphOf(100, 46)) // about 3 x 640
	if BodyWords(bloated) <= MatureStoryWords {
		t.Fatalf("fixture is only %d words", BodyWords(bloated))
	}
	// Condensed: the first paragraph is cut in half and the rest kept.
	condensed := story("Government forms", paragraphOf(0, 20), paragraphOf(50, 46), paragraphOf(100, 46))
	if got := AccretionRefusals(bloated, condensed, false); got != nil {
		t.Fatalf("A1: a condensing revision refused: %v", got)
	}
	// Same length, a sentence swapped for another of the same length.
	swapped := story("Government forms", paragraphOf(0, 45)+" "+sentenceN(300), paragraphOf(50, 46), paragraphOf(100, 46))
	if got := AccretionRefusals(bloated, swapped, false); got != nil {
		t.Fatalf("A1: a revision of equal length refused: %v", got)
	}
}

func TestRunOnParagraphThatGrowsOrIsNewIsRefused(t *testing.T) {
	small := story("Harbor", paragraphOf(0, 6))
	runOn := story("Harbor", paragraphOf(0, 6), paragraphOf(20, 30)) // a new 400-word paragraph
	if got := AccretionRefusals(small, runOn, false); len(got) != 1 || !strings.Contains(got[0], "runs on") || !strings.Contains(got[0], "combined citations") {
		t.Fatalf("A3 new run-on: %v", got)
	}
	// An existing run-on that does not grow is left alone while another
	// paragraph adds a fresh sentence (the story is under the mature ceiling).
	base := story("Harbor", paragraphOf(20, 30))
	next := story("Harbor", paragraphOf(20, 30), sentenceN(200)+" "+sentenceN(201))
	if got := AccretionRefusals(base, next, false); got != nil {
		t.Fatalf("an unchanged oversized paragraph was refused: %v", got)
	}
	// The same run-on growing by one sentence is refused.
	grown := story("Harbor", paragraphOf(20, 30)+" "+sentenceN(202))
	if got := AccretionRefusals(base, grown, false); len(got) == 0 || !strings.Contains(got[0], "runs on") {
		t.Fatalf("A3 growing run-on: %v", got)
	}
}

func TestLargeParagraphMayNotGrowWhileTheStoryGrows(t *testing.T) {
	base := story("Harbor", paragraphOf(0, 17), paragraphOf(50, 3)) // a ~270-word paragraph
	if w := WordCount(base[1].Text); w <= LargeParagraphWords || w > RunOnParagraphWords {
		t.Fatalf("fixture paragraph is %d words, want %d..%d", w, LargeParagraphWords, RunOnParagraphWords)
	}
	grown := story("Harbor", paragraphOf(0, 17)+" "+sentenceN(300), paragraphOf(50, 3))
	got := AccretionRefusals(base, grown, false)
	if len(got) != 1 || !strings.Contains(got[0], "oversized paragraph is condensed, not appended to") {
		t.Fatalf("A4: %v", got)
	}
	// Growing a small paragraph is fine.
	smallGrown := story("Harbor", paragraphOf(0, 17), paragraphOf(50, 3)+" "+sentenceN(301))
	if got := AccretionRefusals(base, smallGrown, false); got != nil {
		t.Fatalf("A9: growing a small paragraph refused: %v", got)
	}
	// The large paragraph grows but another paragraph shrinks by more: net
	// condensing, allowed.
	trade := story("Harbor", paragraphOf(0, 17)+" "+sentenceN(302), paragraphOf(50, 1))
	if got := AccretionRefusals(base, trade, false); got != nil {
		t.Fatalf("A1: a net-condensing trade refused: %v", got)
	}
}

func TestMatureStoryMayNotNetAddWordsAndIsToldToCondenseOrSucceed(t *testing.T) {
	var paras []string
	for i := 0; i < 24; i++ {
		paras = append(paras, paragraphOf(i*4, 4)) // 24 x ~56 words = ~1,340 ... check
	}
	base := story("Coalition", paras...)
	for BodyWords(base) <= MatureStoryWords {
		paras = append(paras, paragraphOf(len(paras)*4, 4))
		base = story("Coalition", paras...)
	}
	next := story("Coalition", append(append([]string{}, paras...), sentenceN(400))...)
	got := AccretionRefusals(base, next, false)
	if len(got) != 1 || !strings.Contains(got[0], "condenses instead of growing") || !strings.Contains(got[0], "successor story") || !strings.Contains(got[0], `"succeeds"`) {
		t.Fatalf("A5/A11: %v", got)
	}
	// A story just under the ceiling takes a new sentence.
	short := story("Coalition", paras[:10]...)
	if got := AccretionRefusals(short, story("Coalition", append(append([]string{}, paras[:10]...), sentenceN(401))...), false); got != nil {
		t.Fatalf("A9: a story under the ceiling refused: %v", got)
	}
}

func TestOutletRestatementsOfAKeptSentenceAreRefusedAndNewFactsAreNot(t *testing.T) {
	base := story("Israel forms government",
		"Israel's parliament approved the new coalition government on Sunday, with 68 lawmakers voting in favor. The government must pass a budget by 6 December. The prime minister promised a ministerial reshuffle.")
	restating := story("Israel forms government",
		"Israel's parliament approved the new coalition government on Sunday, with 68 lawmakers voting in favor. "+
			"Le Monde reports that Israel's parliament approved the new coalition government on Sunday with 68 lawmakers in favor. "+
			"According to Spiegel, the new coalition government was approved by Israel's parliament on Sunday, with 68 lawmakers voting in favor. "+
			"The government must pass a budget by 6 December. The prime minister promised a ministerial reshuffle.")
	got := AccretionRefusals(base, restating, false)
	if len(got) != 1 || !strings.Contains(got[0], "only restate") || !strings.Contains(got[0], "{{cite ...}}") {
		t.Fatalf("A6: restatements of a kept sentence committed or lack the directive: %v", got)
	}
	// A8: the outlet wrapper hides nothing: a trailing attribution too.
	trailing := story("Israel forms government",
		base[1].Text+" The new coalition government was approved on Sunday by Israel's parliament with 68 lawmakers in favor, Reuters reported.")
	if got := AccretionRefusals(base, trailing, false); len(got) != 1 {
		t.Fatalf("A8: a trailing-attribution restatement committed: %v", got)
	}
	// A7: the same outlet wrapper around a new fact passes: a new number, a new name.
	fresh := story("Israel forms government",
		base[1].Text+" Reuters reports that the new coalition government appointed 29 ministers on Monday. Spiegel reports that Defense Minister Gantz resigned the same day.")
	if got := AccretionRefusals(base, fresh, false); got != nil {
		t.Fatalf("A7: new facts under an outlet wrapper refused: %v", got)
	}
	// One new fact among restatements is an ordinary update.
	mixed := story("Israel forms government",
		base[1].Text+" Le Monde reports that Israel's parliament approved the new coalition government on Sunday with 68 lawmakers in favor. The ministers were sworn in on Monday.")
	if got := AccretionRefusals(base, mixed, false); got != nil {
		t.Fatalf("A7: a revision with a new fact refused: %v", got)
	}
}

func TestEditedSentenceIsNotARestatementOfItsOldVersion(t *testing.T) {
	base := story("Vote", "Israel's parliament approved the new coalition government on Sunday, with 68 lawmakers voting in favor. The budget deadline is 6 December and talks continue.")
	// The first sentence is corrected in place (68 -> 70) and one clause
	// added: the revision adds words but no restatement of a kept sentence.
	edited := story("Vote", "Israel's parliament approved the new coalition government on Sunday, with 70 lawmakers voting in favor, a margin larger than expected. The budget deadline is 6 December and talks continue.")
	if got := AccretionRefusals(base, edited, false); got != nil {
		t.Fatalf("A8: an edited sentence refused: %v", got)
	}
}

func TestSplitSentencesKeepsAbbreviationsInitialsAndDecimals(t *testing.T) {
	cases := map[string]int{
		"Dr. Smith met U.S. officials in St. Louis on Monday. They agreed on 3.5 percent. J. R. Ewing declined.": 3,
		"The ministry said so. \"We will appeal.\" Nobody replied!":                                              3,
		"Costs rose 4.2% in Sept. 2026 and the Fed paused.":                                                      1,
		"One sentence without a final stop":                                                                      1,
	}
	for text, want := range cases {
		if got := SplitSentences(text); len(got) != want {
			t.Errorf("A10: %q split into %d %q, want %d", text, len(got), got, want)
		}
	}
	if got := SplitSentences(""); got != nil {
		t.Errorf("empty text split into %q", got)
	}
}

func TestStripAttributionLeavesTheClaim(t *testing.T) {
	cases := map[string]string{
		"Le Monde reports that the parliament approved the government.": "the parliament approved the government.",
		"According to Spiegel, the parliament approved the government.": "the parliament approved the government.",
		"The parliament approved the government, according to Reuters.": "The parliament approved the government",
		"The parliament approved the government, Reuters reported.":     "The parliament approved the government",
		"The parliament approved the government.":                       "The parliament approved the government.",
	}
	for in, want := range cases {
		if got := StripAttribution(in); got != want {
			t.Errorf("StripAttribution(%q) = %q, want %q", in, got, want)
		}
	}
}

// Determinism: the same inputs give the same reasons, in the same order.
func TestAccretionRefusalsAreDeterministic(t *testing.T) {
	base := story("Harbor", paragraphOf(20, 30))
	next := story("Harbor", paragraphOf(20, 30)+" "+sentenceN(202))
	a, b := AccretionRefusals(base, next, false), AccretionRefusals(base, next, false)
	if refusalText(a) != refusalText(b) || len(a) == 0 {
		t.Fatalf("non-deterministic or empty: %v / %v", a, b)
	}
}

func TestNewRunOnCannotBorrowPriorWordsFromKeptOversizedParagraph(t *testing.T) {
	// P is a kept ~640-word base paragraph. Q is a newly added ~420-word
	// paragraph sharing >=0.4 content-word Jaccard with P (built from P's
	// first 27 sentences). 1-to-1 matching gives P to P and leaves Q unmatched
	// (prior=0), so Q is refused as a new run-on.
	p := paragraphOf(0, 42)
	q := paragraphOf(0, 28)
	if WordCount(p) <= WordCount(q) || WordCount(q) <= RunOnParagraphWords {
		t.Fatalf("fixture lengths p=%d q=%d", WordCount(p), WordCount(q))
	}
	base := story("Harbor", p)
	next := story("Harbor", p, q)
	got := AccretionRefusals(base, next, false)
	if len(got) == 0 || !strings.Contains(refusalText(got), "runs on") {
		t.Fatalf("new run-on Q borrowed kept paragraph P's word count: %v", got)
	}
}

func TestSentenceInitialProperNameCountsAsNewWhileCommonOpenerDoesNot(t *testing.T) {
	base := story("Budget", "The coalition approved the budget on Sunday with 68 lawmakers voting in favor.")
	// New proper name at sentence index 0 ("Gantz") is a new fact, not a restatement.
	withName := story("Budget", base[1].Text+" Gantz approved the budget on Sunday with 68 lawmakers voting in favor.")
	if got := AccretionRefusals(base, withName, false); got != nil {
		t.Fatalf("sentence-initial proper name refused as restatement: %v", got)
	}
	// Common discourse/role opener at index 0 ("Earlier") is not a proper name,
	// so restating the same sentence still refuses.
	withOpener := story("Budget", base[1].Text+" Earlier, the coalition approved the budget on Sunday with 68 lawmakers voting in favor.")
	if got := AccretionRefusals(base, withOpener, false); len(got) == 0 || !strings.Contains(refusalText(got), "restate") {
		t.Fatalf("common sentence opener bypassed restatement guard: %v", got)
	}
}
