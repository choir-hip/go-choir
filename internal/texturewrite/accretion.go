package texturewrite

// Accretion guards for a story's revisions (docs/problems/autopaper-stories-
// accrete-without-bound-2026-12-19.md). A story revised by capture feeds
// grew by one sentence and one source per capture and almost never merged
// or retired anything: pub2d1fe1299 went from 769 words (v64) to 3,808
// words (v198), 48 of its 167 sentences were "<Outlet> reports ..."
// restatements, and its largest paragraphs were 644 and 501 words. Across
// the newest 1,200 stories 215 had 10 or more revisions and 11 had 100 or
// more, against a median of 5 revisions and 339 words.
//
// The thresholds below are read off that audit, not invented:
//
//   - OversizedParagraphWords (220): the frame flags a paragraph over it;
//     about two-thirds of the median story's whole length in one block.
//   - LargeParagraphWords (250): a paragraph this large may not grow while
//     the story as a whole grows.
//   - RunOnParagraphWords (350): a paragraph over it is a run-on; a new or
//     growing one is refused. The audit's runaway blocks were 501 and 644.
//   - MatureStoryWords (1,600): about 4.7 times the median story (339). A
//     story this long may not net-add words: it condenses or its beat has
//     moved and a successor story ("succeeds") opens.
//
// Every refusal is bounded by one escape that is never closed: a revision
// that does not add words (nextWords <= baseWords) is always allowed, so a
// bloated story can be condensed and repaired. The guards read only the
// text blocks of the two revisions; they cost no model call.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

const (
	OversizedParagraphWords = 220
	LargeParagraphWords     = 250
	RunOnParagraphWords     = 350
	MatureStoryWords        = 1600
)

// minRestatementTokens is the fewest content tokens a sentence needs before
// its overlap with another says anything.
const minRestatementTokens = 5

// rawCiteRE finds an unresolved citation token in text a reader sees. A
// resolved citation is a source_ref node and has no text, so any {{cite,
// {{ref or {{embed in a block's text was never resolved.
var rawCiteRE = regexp.MustCompile(`(?i)\{\{\s*(cite|ref|embed)\b`)

// RawCiteMarker returns the text around the first unresolved citation token
// in blocks, or "". The leak of 2026-12-19 (v192 of pub2d1fe1299 onward):
// a LaTeX-style “quote” made two backticks that paired with the next
// backtick, the span between them became a code mark, and the {{cite ...}}
// inside it was kept as literal text (scanInline, inline.go).
func RawCiteMarker(blocks []texturedoc.TextBlock) string {
	for _, b := range blocks {
		loc := rawCiteRE.FindStringIndex(b.Text)
		if loc == nil {
			continue
		}
		runes := []rune(b.Text[:loc[0]])
		if len(runes) > 30 {
			runes = runes[len(runes)-30:]
		}
		tail := []rune(b.Text[loc[0]:])
		if len(tail) > 60 {
			tail = tail[:60]
		}
		return string(runes) + string(tail)
	}
	return ""
}

// BodyWords counts the words of the body: every text block except the
// leading headline, as the publish word floor counts them.
func BodyWords(blocks []texturedoc.TextBlock) int {
	words := 0
	for i, b := range blocks {
		if i == 0 && b.Type == "heading" {
			continue
		}
		words += texturedoc.CountWords(b.Text)
	}
	return words
}

var (
	tokenTextRE = regexp.MustCompile(`\{\{\s*(?:cite|ref)\b.*?\}\}`)
	spaceRE     = regexp.MustCompile(`\s+`)
)

// PlainText is a block's frame text without its citation tokens: the words
// a reader reads.
func PlainText(s string) string {
	return strings.TrimSpace(spaceRE.ReplaceAllString(tokenTextRE.ReplaceAllString(s, " "), " "))
}

// WordCount counts the words a reader reads in a frame block's text.
func WordCount(s string) int { return texturedoc.CountWords(PlainText(s)) }

// abbreviations that end in a period without ending a sentence.
var abbreviations = map[string]bool{
	"mr": true, "mrs": true, "ms": true, "dr": true, "prof": true, "sr": true, "jr": true,
	"st": true, "no": true, "vs": true, "inc": true, "ltd": true, "co": true, "corp": true,
	"gen": true, "col": true, "lt": true, "sgt": true, "rep": true, "sen": true, "gov": true,
	"mt": true, "ft": true, "etc": true, "approx": true, "dept": true, "est": true,
	"jan": true, "feb": true, "mar": true, "apr": true, "jun": true, "jul": true,
	"aug": true, "sep": true, "sept": true, "oct": true, "nov": true, "dec": true,
}

// SplitSentences splits prose into sentences: a ., ! or ? (with any closing
// quote or bracket) followed by space and a capital letter, digit or opening
// quote ends one, unless the word before it is an abbreviation ("Dr.",
// "U.S."), an initial or a decimal. Deterministic and allocation-light; it
// is a measure, not a grammar.
func SplitSentences(text string) []string {
	text = strings.TrimSpace(spaceRE.ReplaceAllString(text, " "))
	if text == "" {
		return nil
	}
	runes := []rune(text)
	var out []string
	start := 0
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r != '.' && r != '!' && r != '?' {
			continue
		}
		j := i + 1
		for j < len(runes) && strings.ContainsRune(`"'”’)]`, runes[j]) {
			j++
		}
		if j >= len(runes) {
			break
		}
		if runes[j] != ' ' {
			continue
		}
		k := j
		for k < len(runes) && runes[k] == ' ' {
			k++
		}
		if k >= len(runes) {
			break
		}
		next := runes[k]
		if !(unicode.IsUpper(next) || unicode.IsDigit(next) || strings.ContainsRune(`"'“‘([`, next)) {
			continue
		}
		if r == '.' && endsInAbbreviation(runes[start:i]) {
			continue
		}
		out = append(out, strings.TrimSpace(string(runes[start:j])))
		start = k
		i = k - 1
	}
	if tail := strings.TrimSpace(string(runes[start:])); tail != "" {
		out = append(out, tail)
	}
	return out
}

// endsInAbbreviation reports a period that follows an abbreviation, a
// single-letter initial or a dotted acronym such as "U.S".
func endsInAbbreviation(before []rune) bool {
	end := len(before)
	i := end
	for i > 0 && !unicode.IsSpace(before[i-1]) && !strings.ContainsRune(`("'“‘[`, before[i-1]) {
		i--
	}
	word := string(before[i:end])
	if word == "" {
		return false
	}
	if strings.Contains(word, ".") {
		return true
	}
	if len([]rune(word)) == 1 && unicode.IsUpper([]rune(word)[0]) {
		return true
	}
	return abbreviations[strings.ToLower(word)]
}

// Outlet attribution wrapped around a claim: "<Outlet> reports (that) X",
// "According to <Outlet>, X", and "X, <Outlet> reported". Removed before
// sentences are compared, so eight outlets restating one event compare as
// the one event.
var (
	attributionVerbs = `(?:reports?|reported|says?|said|writes?|wrote|notes?|noted|adds?|added|states?|stated|confirms?|confirmed|reiterates?|reiterated|cites?|cited|claims?|claimed|describes?|described|quotes?|quoted|details?|detailed|stresses|stressed|highlights?|highlighted)`
	attrLeadRE       = regexp.MustCompile(`^(?i:according to|per)\s+(?:[A-Z][\w.&'’-]*\s*){1,5},?\s*`)
	attrSubjectRE    = regexp.MustCompile(`^(?:[A-Z][\w.&'’-]*\s+){1,5}` + attributionVerbs + `\s+(?:that\s+)?[,:]?\s*`)
	attrTrailRE      = regexp.MustCompile(`,?\s*(?i:according to|as reported by|as per)\s+[^.!?]*[.!?]?$`)
	attrTrailVerbRE  = regexp.MustCompile(`,\s*(?:[A-Z][\w.&'’-]*\s+){1,4}` + attributionVerbs + `\s*[.!?]?$`)
)

// StripAttribution removes an outlet-attribution preamble or tail from a
// sentence, leaving the claim it relays.
func StripAttribution(s string) string {
	s = strings.TrimSpace(s)
	for pass := 0; pass < 2; pass++ {
		prev := s
		s = attrLeadRE.ReplaceAllString(s, "")
		s = attrSubjectRE.ReplaceAllString(s, "")
		s = attrTrailRE.ReplaceAllString(s, "")
		s = attrTrailVerbRE.ReplaceAllString(s, "")
		s = strings.TrimSpace(s)
		if s == prev {
			break
		}
	}
	return s
}

var (
	stopWords       = map[string]bool{}
	sentenceOpeners = map[string]bool{}
)

func stemWord(w string) string {
	lw := strings.ToLower(w)
	if len(lw) > 3 && strings.HasSuffix(lw, "s") && !strings.HasSuffix(lw, "ss") {
		lw = strings.TrimSuffix(lw, "s")
	}
	return lw
}

func init() {
	for _, w := range strings.Fields(`a an the and or but if of to in on at by for with from as is are was were be been being
		it its this that these those he she they them his her their we our you your i not no so than then there
		has have had do does did will would could should may might can also after before over under into out up down
		about more most some any all each other such which who whom what when where while during new said says say`) {
		stopWords[stemWord(w)] = true
	}
	// Common non-proper sentence starters (roles, discourse adverbs, temporal
	// words, generic institutions). Any capitalised word at index 0 that is
	// neither a stop word nor one of these counts as a proper name in caps.
	for _, w := range strings.Fields(`official officials lawmaker lawmakers minister ministers protester protesters
		resident residents critic critics supporter supporters analyst analysts witness witnesses source sources
		however meanwhile earlier later yesterday today tomorrow monday tuesday wednesday thursday friday saturday sunday
		january february march april may june july august september october november december
		police prosecutor prosecutors judge judges court courts government ministry coalition opposition
		parliament senate congress president prime premier chancellor speaker leader leaders member members
		delegate delegates deputy deputies senator senators representative representatives governor mayor
		ambassador envoy spokesperson spokesman spokeswoman report reports statement statements data figure figures
		group groups party parties voter voters citizen citizens worker workers union unions company firms firm bank
		market markets investor investors economy talk talks vote votes plan plans deal deals agreement bill law
		measure rule order case trial ruling effort move step change shift crisis war conflict clash strike attack
		protest rally election poll survey study review inquiry probe investigation
		despite although though because since unless until still yet even only just now here both neither either
		several many few another first second third last next following according separately additionally
		furthermore moreover instead overall ultimately eventually initially previously recently currently
		shortly soon already nearly almost roughly approximately around within without between among across
		against toward towards through throughout beyond behind above below`) {
		sentenceOpeners[stemWord(w)] = true
	}
}

// sentenceFacts is a sentence read for comparison: its content tokens, its
// numbers, and its proper names (capitalised words, including sentence-initial
// words that are not common non-proper openers).
type sentenceFacts struct {
	text   string
	norm   string
	tokens map[string]bool
	nums   []string
	caps   []string
}

func factsOf(sentence string) sentenceFacts {
	claim := StripAttribution(sentence)
	f := sentenceFacts{text: sentence, tokens: map[string]bool{}}
	words := strings.FieldsFunc(claim, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var norm []string
	for idx, w := range words {
		lw := stemWord(w)
		norm = append(norm, lw)
		if stopWords[lw] {
			continue
		}
		f.tokens[lw] = true
		runes := []rune(w)
		switch {
		case unicode.IsDigit(runes[0]):
			f.nums = append(f.nums, lw)
		case unicode.IsUpper(runes[0]) && (idx > 0 || !sentenceOpeners[lw]):
			f.caps = append(f.caps, lw)
		}
	}
	f.norm = strings.Join(norm, " ")
	return f
}

// restates reports whether a only restates s: its content words are
// (nearly) the same words, and it carries no number and no name s lacks.
func (a sentenceFacts) restates(s sentenceFacts) bool {
	if len(a.tokens) < minRestatementTokens {
		return false
	}
	for _, n := range a.nums {
		if !s.tokens[n] {
			return false
		}
	}
	for _, c := range a.caps {
		if !s.tokens[c] {
			return false
		}
	}
	inter := 0
	for t := range a.tokens {
		if s.tokens[t] {
			inter++
		}
	}
	union := len(a.tokens) + len(s.tokens) - inter
	containment := float64(inter) / float64(len(a.tokens))
	jaccard := float64(inter) / float64(union)
	return containment >= 0.75 || jaccard >= 0.6
}

// sentencesOf lists every sentence of the body's paragraphs and lists, in
// order (headings are not claims).
func sentencesOf(blocks []texturedoc.TextBlock) []sentenceFacts {
	var out []sentenceFacts
	for _, b := range blocks {
		if b.Type == "heading" {
			continue
		}
		for _, s := range SplitSentences(b.Text) {
			out = append(out, factsOf(s))
		}
	}
	return out
}

// restatedSentences returns the sentences a revision adds that only restate
// a sentence it keeps, and whether it adds any other sentence. A sentence
// that edits or replaces a removed one is compared to the sentences kept,
// not to the one it replaced.
func restatedSentences(base, next []texturedoc.TextBlock) (restated []string, otherAdded int) {
	baseCount := map[string]int{}
	for _, f := range sentencesOf(base) {
		baseCount[f.norm]++
	}
	var kept, added []sentenceFacts
	for _, f := range sentencesOf(next) {
		if baseCount[f.norm] > 0 {
			baseCount[f.norm]--
			kept = append(kept, f)
			continue
		}
		added = append(added, f)
	}
	for _, a := range added {
		isRestatement := false
		for _, k := range kept {
			if a.restates(k) {
				isRestatement = true
				break
			}
		}
		if isRestatement {
			restated = append(restated, a.text)
		} else {
			otherAdded++
		}
	}
	return restated, otherAdded
}

// matchParagraphs pairs each paragraph in next with at most one paragraph in
// base (1-to-1) and returns a map from next index to the matched base
// paragraph's word count (absent/0 when unmatched). Exact text matches claim
// their base paragraph first; remaining pairs with at least 0.4 content-word
// Jaccard are claimed greedily from highest overlap down, so a newly added
// run-on paragraph cannot borrow the prior word count of an already-kept
// oversized base paragraph.
func matchParagraphs(base, next []texturedoc.TextBlock) map[int]int {
	type basePara struct {
		idx    int
		text   string
		words  int
		tokens map[string]bool
	}
	var baseParas []basePara
	exactQueue := map[string][]int{}
	for i, b := range base {
		if b.Type != "paragraph" {
			continue
		}
		bp := len(baseParas)
		baseParas = append(baseParas, basePara{
			idx:    i,
			text:   b.Text,
			words:  texturedoc.CountWords(b.Text),
			tokens: factsOf(b.Text).tokens,
		})
		exactQueue[b.Text] = append(exactQueue[b.Text], bp)
	}
	matched := map[int]int{}
	baseUsed := make([]bool, len(baseParas))
	nextUsed := make([]bool, len(next))
	for ni, n := range next {
		if n.Type != "paragraph" {
			continue
		}
		if q := exactQueue[n.Text]; len(q) > 0 {
			bp := q[0]
			exactQueue[n.Text] = q[1:]
			baseUsed[bp] = true
			nextUsed[ni] = true
			matched[ni] = baseParas[bp].words
		}
	}
	type pair struct {
		ni int
		bp int
		j  float64
	}
	var cands []pair
	for ni, n := range next {
		if n.Type != "paragraph" || nextUsed[ni] {
			continue
		}
		nt := factsOf(n.Text).tokens
		for bp, b := range baseParas {
			if baseUsed[bp] {
				continue
			}
			inter := 0
			for t := range b.tokens {
				if nt[t] {
					inter++
				}
			}
			union := len(b.tokens) + len(nt) - inter
			if union == 0 {
				continue
			}
			if j := float64(inter) / float64(union); j >= 0.4 {
				cands = append(cands, pair{ni: ni, bp: bp, j: j})
			}
		}
	}
	sort.Slice(cands, func(a, b int) bool {
		if cands[a].j != cands[b].j {
			return cands[a].j > cands[b].j
		}
		if cands[a].ni != cands[b].ni {
			return cands[a].ni < cands[b].ni
		}
		return cands[a].bp < cands[b].bp
	})
	for _, c := range cands {
		if nextUsed[c.ni] || baseUsed[c.bp] {
			continue
		}
		nextUsed[c.ni] = true
		baseUsed[c.bp] = true
		matched[c.ni] = baseParas[c.bp].words
	}
	return matched
}

func clipWords(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}

// AccretionRefusals reads a story revision against the revision it edits and
// returns why it must not commit, one actionable reason each, or nil. base is
// the head's text blocks, next the revision's. firstVersion is true when base
// is the story's seed (nothing was published yet): only a run-on paragraph
// is refused then, never anything by growth.
//
// Ways it can fail, written before the code (the failure list):
//   - it blocks a revision that condenses (fewer or equal words): never;
//   - it blocks a first publish for being long (not a run-on);
//   - it blocks a genuinely new fact because the sentence shares words with
//     an old one (a new number or name always counts as new);
//   - it lets a "<Outlet> reports ..." sentence be added again after the
//     same event is already stated;
//   - it lets a 600-word paragraph grow one more sentence, or a 2,000-word
//     story gain more words, instead of condensing or opening a successor.
func AccretionRefusals(base, next []texturedoc.TextBlock, firstVersion bool) []string {
	var reasons []string
	nextWords := BodyWords(next)
	if firstVersion {
		for _, b := range next {
			if b.Type == "paragraph" && texturedoc.CountWords(b.Text) > RunOnParagraphWords {
				reasons = append(reasons, runOnReason(b.Text, texturedoc.CountWords(b.Text)))
				break
			}
		}
		return reasons
	}
	baseWords := BodyWords(base)
	if nextWords <= baseWords {
		return nil // condensing or holding the length: always allowed
	}
	grew := nextWords - baseWords

	priorWords := matchParagraphs(base, next)

	// A paragraph that is new or larger than it was and is a run-on.
	for i, b := range next {
		if b.Type != "paragraph" {
			continue
		}
		w := texturedoc.CountWords(b.Text)
		if w <= RunOnParagraphWords {
			continue
		}
		if prior := priorWords[i]; prior == 0 || w > prior {
			reasons = append(reasons, runOnReason(b.Text, w))
			break
		}
	}
	// A large paragraph that grew while the story grew.
	if len(reasons) == 0 {
		for i, b := range next {
			if b.Type != "paragraph" {
				continue
			}
			w := texturedoc.CountWords(b.Text)
			if prior := priorWords[i]; prior > LargeParagraphWords && w > prior {
				reasons = append(reasons, fmt.Sprintf("it adds %d words to a paragraph that already holds %d (%q) while the story grows by %d; an oversized paragraph is condensed, not appended to: merge the outlets that restate one event into one sentence with combined citations ({{cite ...}} {{cite ...}}), retire the text the news has overtaken, or split the paragraph by what it covers", w-prior, prior, clipWords(b.Text, 60), grew))
				break
			}
		}
	}
	// The mature story that net-adds words.
	if baseWords > MatureStoryWords {
		reasons = append(reasons, fmt.Sprintf("the story is already %d words (a typical story is about 340) and this revision adds %d more; a story this long condenses instead of growing: merge corroborating outlet reports onto one sentence with combined citations, and retire what the news has overtaken (past-tense it, or delete it), so the revision ends no longer than it began. If the beat has moved on (a new headline-worthy phase), do not retitle this story in place: leave this one as it stands so management can open a successor story with \"succeeds\"", baseWords, grew))
	}
	// Only restatements added.
	if restated, other := restatedSentences(base, next); len(restated) > 0 && other == 0 {
		reasons = append(reasons, fmt.Sprintf("it adds %d sentence(s) that only restate sentences the story already has, with no new fact, number or name (first: %q); a second outlet that reports the same event adds its {{cite ...}} to the existing sentence, after it, not a new \"<Outlet> reports ...\" sentence. Merge the new citation onto the sentence it supports, or add a sentence only for what the story did not yet say", len(restated), clipWords(restated[0], 100)))
	}
	return reasons
}

func runOnReason(text string, words int) string {
	return fmt.Sprintf("a paragraph runs on for %d words (%q); a paragraph is a few sentences about one point, under %d words: condense outlets that restate one event into one sentence with combined citations ({{cite ...}} {{cite ...}}), and split what remains by topic", words, clipWords(text, 60), RunOnParagraphWords)
}
