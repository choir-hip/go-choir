// Package podcastmatch finds the passages of podcast transcripts that may
// source a news story: overlapping windows of timed segments, ranked by BM25
// over normalised tokens with a tolerant match for names (every transcriber
// garbles them), and a clip chosen inside a window on segment boundaries
// (docs/design/podcast-clips-2026-11-15.md section 3). It is pure: no model,
// no store.
package podcastmatch

import (
	"context"
	"math"
	"sort"
	"strings"
	"unicode"
	"unique"
)

// Segment is one sentence or pause bounded stretch of a transcript.
type Segment struct {
	Start, End float64
	Text       string
}

// Window is a run of consecutive segments of one transcript.
type Window struct {
	Key         string // the caller's id for the transcript (an episode id)
	First, Last int    // segment indices, inclusive
	Start, End  float64
	// A window keeps its terms, not its words: a matcher run holds tens of
	// thousands of windows. Sorted by term; the strings are shared process-wide.
	terms  []termCount
	length int
}

// termCount is one distinct term of a window.
type termCount struct {
	term unique.Handle[string]
	n    int32
}

// tf is how often the window says term.
func (w *Window) tf(term string) int {
	i := sort.Search(len(w.terms), func(i int) bool { return w.terms[i].term.Value() >= term })
	if i < len(w.terms) && w.terms[i].term.Value() == term {
		return int(w.terms[i].n)
	}
	return 0
}

const (
	// WindowSeconds and StrideSeconds define the overlapping retrieval windows
	// (4 minutes wide on a 90 second stride) so sustained multi-minute podcast
	// discussions are scored whole rather than chopped at 60–75 s.
	WindowSeconds = 240.0
	StrideSeconds = 90.0
	// ClipMinSeconds and ClipMaxSeconds bound a chosen clip.
	// ClipMinSeconds stays at the 24 s audio-fingerprint floor (podcastfp.Cut),
	// while content-driven expansion keeps full podcast segments whole up to
	// ClipMaxSeconds (15 minutes: a full segment or deep-dive interview) and
	// stops at real topic shifts, ad breaks or section pauses instead of
	// trimming with a fixed threshold.
	ClipMinSeconds          = 24.0
	ClipPreferredMinSeconds = 45.0
	ClipMaxSeconds          = 900.0
	// TopicPauseSeconds is a long silence gap that indicates a section or topic
	// boundary between consecutive transcript segments.
	TopicPauseSeconds = 2.5

	bm25K1 = 1.2
	bm25B  = 0.75
	// fuzzyWeight is the share of a term's weight a near-miss spelling earns.
	fuzzyWeight = 0.5
	// MaxWindowsPerTranscript bounds the windows of one transcript (over ten
	// hours at a 90 s stride), so no transcript costs the ranking without bound.
	MaxWindowsPerTranscript = 420
	// QuoteMaxRunes is the longest display quote.
	QuoteMaxRunes = 280
)

var stopwords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`a about after again all also am an and any are as at be because been before being but by can could did do does doing down during each few for from further had has have having he her here hers him his how i if in into is it its just like me more most my no nor not now of off on once only or other our out over own said say says she should so some such than that the their them then there these they this those through to too under until up us very was we were what when where which while who whom why will with would you your yes yeah okay well really going get got one two`) {
		m[w] = true
	}
	return m
}()

// Tokens normalises text into comparable terms: lower case, letters and
// digits only, accents folded to their base letter where common, stop words
// dropped and a crude stem.
func Tokens(text string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		w := stem(cur.String())
		cur.Reset()
		if len(w) < 2 || stopwords[w] {
			return
		}
		out = append(out, w)
	}
	for _, r := range strings.ToLower(text) {
		r = fold(r)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else if r == '\'' || r == '’' {
			continue // joins "it's" to "its" and "Biden's" to "Bidens", then stemmed
		} else {
			flush()
		}
	}
	flush()
	return out
}

func fold(r rune) rune {
	switch r {
	case 'á', 'à', 'â', 'ä', 'ã', 'å':
		return 'a'
	case 'é', 'è', 'ê', 'ë':
		return 'e'
	case 'í', 'ì', 'î', 'ï':
		return 'i'
	case 'ó', 'ò', 'ô', 'ö', 'õ':
		return 'o'
	case 'ú', 'ù', 'û', 'ü':
		return 'u'
	case 'ç':
		return 'c'
	case 'ñ':
		return 'n'
	}
	return r
}

func stem(w string) string {
	if stopwords[w] {
		return w
	}
	for _, suf := range []string{"ing", "ed", "es", "s"} {
		if len(w) > len(suf)+3 && strings.HasSuffix(w, suf) {
			return strings.TrimSuffix(w, suf)
		}
	}
	return w
}

// Windows cuts a transcript into overlapping windows of about WindowSeconds,
// one starting each StrideSeconds, each holding whole segments.
func Windows(key string, segs []Segment) []Window {
	var out []Window
	if len(segs) == 0 {
		return nil
	}
	lastStart := -1
	for next := segs[0].Start; len(out) < MaxWindowsPerTranscript; next += StrideSeconds {
		if next+StrideSeconds <= next {
			break // the float no longer advances
		}
		i := sort.Search(len(segs), func(i int) bool { return segs[i].Start >= next })
		if i >= len(segs) {
			break
		}
		if i == lastStart {
			continue
		}
		lastStart = i
		j := i
		for j+1 < len(segs) && segs[j+1].End-segs[i].Start <= WindowSeconds {
			j++
		}
		var b strings.Builder
		for k := i; k <= j; k++ {
			if k > i {
				b.WriteByte(' ')
			}
			b.WriteString(segs[k].Text)
		}
		w := Window{Key: key, First: i, Last: j, Start: segs[i].Start, End: segs[j].End}
		w.index(b.String())
		out = append(out, w)
		if j == len(segs)-1 {
			break
		}
	}
	return out
}

func (w *Window) index(text string) {
	toks := Tokens(text)
	sort.Strings(toks)
	w.length = len(toks)
	distinct := 0
	for i := range toks {
		if i == 0 || toks[i] != toks[i-1] {
			distinct++
		}
	}
	w.terms = make([]termCount, 0, distinct)
	for i := range toks {
		if i > 0 && toks[i] == toks[i-1] {
			w.terms[len(w.terms)-1].n++
			continue
		}
		w.terms = append(w.terms, termCount{term: unique.Make(toks[i]), n: 1})
	}
}

// Query is a story's words.
type Query struct {
	ID   string
	Text string
}

// Hit is a ranked window for a query.
type Hit struct {
	QueryID string
	Window  *Window
	Score   float64
	// Matched is how many distinct query terms the window carries, near-miss
	// spellings included.
	Matched int
}

// corpus holds the statistics BM25 needs: the document frequency of each term
// over the windows, the number of windows and the mean window length.
type corpus struct {
	windows []Window
	n, avg  float64
	df      map[string]int
}

func newCorpus(windows []Window) *corpus {
	c := &corpus{windows: windows, df: map[string]int{}}
	for i := range windows {
		c.count(&windows[i])
	}
	c.finish()
	return c
}

// count adds one window's terms and length to the statistics.
func (c *corpus) count(w *Window) {
	c.n++
	c.avg += float64(w.length)
	for _, e := range w.terms {
		c.df[e.term.Value()]++
	}
}

// finish turns the summed length into the mean, after the last count.
func (c *corpus) finish() {
	if c.n > 0 {
		c.avg /= c.n
	}
}

// score is the BM25 of one window for a query's terms, and how many distinct
// query terms the window carries (near-miss spellings included).
func (c *corpus) score(qterms map[string]int, w *Window) (score float64, matched int) {
	for term := range qterms {
		tf := float64(w.tf(term))
		weight := 1.0
		if tf == 0 && len(term) >= 6 {
			tf = nearTF(w, term)
			weight = fuzzyWeight
		}
		if tf == 0 {
			continue
		}
		matched++
		d := float64(c.df[term])
		if d == 0 {
			d = 1
		}
		idf := math.Log(1 + (c.n-d+0.5)/(d+0.5))
		score += weight * idf * (tf * (bm25K1 + 1)) / (tf + bm25K1*(1-bm25B+bm25B*float64(w.length)/c.avg))
	}
	return score, matched
}

func queryTerms(text string) map[string]int {
	qterms := map[string]int{}
	for _, t := range Tokens(text) {
		qterms[t]++
	}
	return qterms
}

// rankOne returns up to topK hits for one query: positive score, at least two
// distinct matched terms, best first, windows of one transcript that overlap
// a better hit left out.
func (c *corpus) rankOne(ctx context.Context, q Query, topK int) ([]Hit, error) {
	qterms := queryTerms(q.Text)
	var hits []Hit
	for wi := range c.windows {
		// The deadline cancels the ranking: it is the one unbounded loop.
		if wi%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if h, ok := c.hit(q.ID, qterms, &c.windows[wi]); ok {
			hits = append(hits, h)
		}
	}
	return best(hits, topK), nil
}

// hit scores one window for one query and reports whether it ranks at all.
func (c *corpus) hit(queryID string, qterms map[string]int, w *Window) (Hit, bool) {
	score, matched := c.score(qterms, w)
	return Hit{QueryID: queryID, Window: w, Score: score, Matched: matched}, score > 0 && matched >= 2
}

// best sorts hits, best first and otherwise as given, and keeps up to topK of
// them that overlap no better hit of their own transcript. Only hits of one
// transcript exclude each other, so the best of the best of each transcript,
// merged in the transcripts' order, is the best of all.
func best(hits []Hit, topK int) (kept []Hit) {
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	for _, h := range hits {
		overlap := false
		for _, k := range kept {
			if k.Window.Key == h.Window.Key && h.Window.Start < k.Window.End && k.Window.Start < h.Window.End {
				overlap = true
				break
			}
		}
		if !overlap {
			kept = append(kept, h)
		}
		if len(kept) == topK {
			break
		}
	}
	return kept
}

// Rank scores every window for every query by BM25 (document frequency from
// the windows themselves) and returns, per query, up to topK hits with a
// positive score and at least two distinct matched terms, best first, windows
// of one transcript that overlap a better hit left out.
func Rank(ctx context.Context, queries []Query, windows []Window, topK int) (map[string][]Hit, error) {
	out := map[string][]Hit{}
	c := newCorpus(windows)
	if c.n == 0 || c.avg == 0 {
		return out, nil
	}
	for _, q := range queries {
		kept, err := c.rankOne(ctx, q, topK)
		if err != nil {
			return nil, err
		}
		out[q.ID] = kept
	}
	return out, nil
}

// nearTF counts the window's tokens within edit distance 1 of term (both at
// least six letters), the garbled-name case.
func nearTF(w *Window, term string) float64 {
	n := 0
	// The terms are sorted, so those sharing the first letter are one run.
	first := term[:1]
	from := sort.Search(len(w.terms), func(i int) bool { return w.terms[i].term.Value() >= first })
	for _, e := range w.terms[from:] {
		t := e.term.Value()
		if t[0] != term[0] {
			break
		}
		if len(t) >= 6 && absInt(len(t)-len(term)) <= 1 && withinOne(t, term) {
			n += int(e.n)
		}
	}
	return float64(n)
}

func absInt(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// withinOne reports whether a and b differ by at most one substitution,
// insertion or deletion (over bytes; terms are ASCII after folding in the
// common case, and a miss on other scripts only loses a tolerant match).
func withinOne(a, b string) bool {
	if a == b {
		return true
	}
	if len(a) < len(b) {
		a, b = b, a
	}
	if len(a)-len(b) > 1 {
		return false
	}
	i, j, edits := 0, 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			i++
			j++
			continue
		}
		edits++
		if edits > 1 {
			return false
		}
		if len(a) == len(b) {
			i++
			j++
		} else {
			i++
		}
	}
	return edits+(len(a)-i)+(len(b)-j) <= 1
}

// Clip is a chosen range of a transcript.
type Clip struct {
	Start, End float64
	First      int
	Last       int
	Quote      string
	Text       string // the spoken words of the range, for judging
}

// ChooseClip picks a content-driven range of consecutive segments around the
// window that carries the story's discussion whole: it anchors on the highest-
// scoring topical core, expands outward across contiguous on-topic segments
// (tracking story terms, shared discussion vocabulary, lead-in context for
// mid-thought/pronoun openings, and conclusion carry-through), and stops at
// genuine topic shifts, sponsor/ad breaks, or long section pauses rather than
// chopping mid-argument. It returns false when no valid run fits
// [ClipMinSeconds, ClipMaxSeconds].
func ChooseClip(segs []Segment, win Window, query string) (Clip, bool) {
	return chooseClip(segs, win, query, false)
}

// ChooseSentenceClip is ChooseClip with the clip's edges on sentence or
// speaker-turn edges: it starts where the segment before ends a sentence (or
// a pause of PauseEdgeSeconds or more precedes it) and ends on a segment that
// ends a sentence (or is followed by such a pause). The transcript's segments
// are sentence or pause bounded, so a clip never starts or ends mid-word; this
// also keeps it from starting or ending mid-sentence.
func ChooseSentenceClip(segs []Segment, win Window, query string) (Clip, bool) {
	return chooseClip(segs, win, query, true)
}

// PauseEdgeSeconds is the silence that counts as a turn edge.
const PauseEdgeSeconds = 0.9

// SentenceEnd reports whether text ends a sentence.
func SentenceEnd(text string) bool {
	t := strings.TrimRight(strings.TrimSpace(text), `"')]}»”’`)
	return strings.HasSuffix(t, ".") || strings.HasSuffix(t, "?") || strings.HasSuffix(t, "!")
}

func startsClean(segs []Segment, i int) bool {
	return i == 0 || SentenceEnd(segs[i-1].Text) || segs[i].Start-segs[i-1].End >= PauseEdgeSeconds
}

func endsClean(segs []Segment, j int) bool {
	return j == len(segs)-1 || SentenceEnd(segs[j].Text) || segs[j+1].Start-segs[j].End >= PauseEdgeSeconds
}

// topicShiftPrefixes are explicit spoken pivot/section/sign-off phrases that
// mark a genuine topic change rather than a continuation of the current story.
// Discourse connectors used inside a single story (such as "meanwhile") are
// deliberately excluded so mid-story perspective shifts do not falsely truncate.
var topicShiftPrefixes = []string{
	"turning now to",
	"in other news",
	"moving on to",
	"next up",
	"up next",
	"our next story",
	"for our next story",
	"the next segment",
	"switching gears",
	"coming up",
	"coming up next",
	"when we come back",
	"we'll be right back",
	"we will be right back",
	"after the break",
	"after a quick break",
	"stick around",
	"in a moment",
	"before we go",
	"thanks for listening",
	"that's all for",
	"that's all for today",
	"that is all for",
	"that's our first story",
	"that wraps up",
	"welcome back",
	"on another note",
	"shifting to",
	"a listener wrote in",
	"elsewhere today",
	"let's move on",
	"let us move on",
}

// continuationPrefixes are opening words that indicate a segment continues the
// immediately preceding thought or refers back to an antecedent via pronoun.
var continuationPrefixes = []string{
	"and ", "but ", "so ", "because ", "however", "still,", "also,",
	"it ", "it's ", "it’s ", "its ", "this ", "that ", "that's ", "that’s ",
	"these ", "those ", "they ", "they're ", "they’re ", "their ", "them ",
	"he ", "he's ", "he’s ", "his ", "she ", "she's ", "she’s ", "her ",
	"which ", "for example", "in fact", "specifically", "ultimately",
	"as a result", "on top of that", "even so", "yet ", "mean ",
}

// hasPhrasePrefix reports whether low starts with the whole-word phrase p.
func hasPhrasePrefix(low, p string) bool {
	if !strings.HasPrefix(low, p) {
		return false
	}
	if len(low) == len(p) {
		return true
	}
	c := low[len(p)]
	return !(c >= 'a' && c <= 'z')
}

func isTopicShift(text string) bool {
	low := strings.ToLower(strings.TrimSpace(text))
	low = strings.ReplaceAll(low, "’", "'")
	// Mid-story discourse that merely shares a signpost's opening words is not
	// a segment boundary.
	if strings.HasPrefix(low, "in a moment of") || strings.HasPrefix(low, "coming up with") {
		return false
	}
	for _, p := range topicShiftPrefixes {
		if hasPhrasePrefix(low, p) {
			return true
		}
	}
	return false
}

func needsLeadInOrContinues(text string) bool {
	low := strings.ToLower(strings.TrimSpace(text))
	for _, p := range continuationPrefixes {
		if strings.HasPrefix(low, p) {
			return true
		}
	}
	return false
}

func isAdSegment(segs []Segment, i int) bool {
	if isAdRead(segs[i].Text) {
		return true
	}
	// Two promo signals can span two adjacent segments (e.g. "Use code NEWS"
	// followed by "Terms apply"). Treat a segment that carries a promo signal
	// alongside an adjacent promo-signal segment as part of an ad break.
	low := strings.ToLower(segs[i].Text)
	hasSignal := false
	for _, p := range adSignals {
		if strings.Contains(low, p) {
			hasSignal = true
			break
		}
	}
	if !hasSignal {
		return false
	}
	if i > 0 && isAdRead(segs[i-1].Text+" "+segs[i].Text) {
		return true
	}
	if i+1 < len(segs) && isAdRead(segs[i].Text+" "+segs[i+1].Text) {
		return true
	}
	return false
}

// bridgeGeneric are high-frequency temporal, numeric, and conversational words
// that appear across unrelated news stories. They are never promoted into
// chooseClip's rolling coreVocab (unless explicitly in the story query), so
// sharing words like "today", "million", or "week" never bridges into an
// unmarked second story.
var bridgeGeneric = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`today yesterday tomorrow morning afternoon evening tonight week month year time day hour minute second spring summer fall winter million billion thousand hundred percent since still first last next new old good great big long little other same every another make made take took come came know knew think thought look want give gave tell told ask work seem feel try leave call keep let begin began start end move live believe bring happen write wrote provide sit stand lose pay meet include continue set learn change lead understand watch follow stop create speak read allow add spend grow open walk win offer remember love consider appear buy wait serve die send expect build stay fall cut reach kill remain people thing part way lot much many back right point case place number group problem fact report news story show`) {
		m[stem(w)] = true
	}
	return m
}()

func tokenOverlap(a, b map[string]bool) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	n := 0
	for t := range a {
		if b[t] {
			n++
		}
	}
	return n
}

func chooseClip(segs []Segment, win Window, query string, edges bool) (Clip, bool) {
	if len(segs) == 0 || win.First < 0 || win.Last >= len(segs) || win.First > win.Last {
		return Clip{}, false
	}
	q := map[string]bool{}
	for _, t := range Tokens(query) {
		q[t] = true
	}
	if len(q) == 0 {
		return Clip{}, false
	}

	// Search envelope: allow expanding beyond the retrieval window's edges up
	// to ClipMaxSeconds on either side so a sustained discussion straddling a
	// window boundary is kept whole.
	lo := win.First
	for lo > 0 && segs[win.First].Start-segs[lo-1].Start <= ClipMaxSeconds {
		lo--
	}
	hi := win.Last
	for hi+1 < len(segs) && segs[hi+1].End-segs[win.Last].End <= ClipMaxSeconds {
		hi++
	}

	n := len(segs)
	weight := make([]float64, n)
	segToks := make([]map[string]bool, n)
	adSeg := make([]bool, n)
	shiftSeg := make([]bool, n)

	for i := lo; i <= hi; i++ {
		toks := Tokens(segs[i].Text)
		m := make(map[string]bool, len(toks))
		for _, t := range toks {
			m[t] = true
			if q[t] {
				weight[i]++
			} else if len(t) >= 6 {
				for qt := range q {
					if len(qt) >= 6 && absInt(len(qt)-len(t)) <= 1 && qt[0] == t[0] && withinOne(qt, t) {
						weight[i] += fuzzyWeight
						break
					}
				}
			}
		}
		segToks[i] = m
		adSeg[i] = isAdSegment(segs, i)
		shiftSeg[i] = isTopicShift(segs[i].Text)
	}

	// 1. Anchor on the highest-scoring non-ad segment inside the retrieval window.
	peak := -1
	peakW, peakLocal := 0.0, 0.0
	for i := win.First; i <= win.Last; i++ {
		if adSeg[i] || weight[i] <= 0 {
			continue
		}
		local := weight[i]
		if i > lo && !adSeg[i-1] {
			local += 0.5 * weight[i-1]
		}
		if i < hi && !adSeg[i+1] {
			local += 0.5 * weight[i+1]
		}
		if weight[i] > peakW || (weight[i] == peakW && local > peakLocal) {
			peak, peakW, peakLocal = i, weight[i], local
		}
	}
	if peak < 0 {
		// Fall back to any positive-weight segment in the window (e.g. ad read
		// fixtures, which auto.go's RuleAd will inspect and reject explicitly).
		for i := win.First; i <= win.Last; i++ {
			if weight[i] > peakW {
				peak, peakW = i, weight[i]
			}
		}
	}
	if peak < 0 || peakW == 0 {
		return Clip{}, false
	}

	// Helper: reports whether stepping across boundary (a -> a+1) crosses a
	// hard section break (long pause, ad break, or topic-shift marker at a+1).
	hardBreakBefore := func(idx int) bool {
		if idx <= lo || idx > hi {
			return true
		}
		if adSeg[idx] != adSeg[peak] {
			return true
		}
		if shiftSeg[idx] {
			return true
		}
		return segs[idx].Start-segs[idx-1].End >= TopicPauseSeconds
	}

	// 2. Build the dense topical core [coreL, coreR] around peak by absorbing
	// nearby query-bearing segments that are not separated by a hard break or a
	// long gap. A multi-sentence anecdote, quote or interjection inside the same
	// discussion does not fragment the core.
	coreL, coreR := peak, peak
	const maxCoreBridgeSegs = 8
	const maxCoreBridgeSec = 75.0

	for step := coreL - 1; step >= lo; step-- {
		if hardBreakBefore(step + 1) {
			break
		}
		if shiftSeg[step] || adSeg[step] != adSeg[peak] {
			break
		}
		if segs[coreR].End-segs[step].Start > ClipMaxSeconds {
			break
		}
		if coreL-step > maxCoreBridgeSegs+1 || segs[coreL].Start-segs[step].End > maxCoreBridgeSec {
			break
		}
		if weight[step] > 0 {
			coreL = step
		}
	}
	for step := coreR + 1; step <= hi; step++ {
		if hardBreakBefore(step) {
			break
		}
		if adSeg[step] != adSeg[peak] {
			break
		}
		if segs[step].End-segs[coreL].Start > ClipMaxSeconds {
			break
		}
		if step-coreR > maxCoreBridgeSegs+1 || segs[step].Start-segs[coreR].End > maxCoreBridgeSec {
			break
		}
		if weight[step] > 0 {
			coreR = step
		}
	}

	// Build the discussion's discriminative topical vocabulary:
	//   - coreVocab: query terms plus non-generic stems from weight>0 segments
	//     or repeated (>=2) across on-topic segments (enables smooth adjacent
	//     elaboration right out of the opening core).
	//   - strongVocab: query terms plus non-generic stems repeated across >=2
	//     on-topic segments (required to bridge across a gap or carry a single-
	//     stem continuation, so one-off incidental words and generic words like
	//     "today"/"million"/"spring" can never bridge into an unmarked story B).
	coreVocab := make(map[string]bool, len(q)+32)
	strongVocab := make(map[string]bool, len(q)+32)
	for t := range q {
		coreVocab[t] = true
		strongVocab[t] = true
	}
	coreFreq := map[string]int{}
	for i := coreL; i <= coreR; i++ {
		for t := range segToks[i] {
			coreFreq[t]++
			if weight[i] > 0 && !bridgeGeneric[t] {
				coreVocab[t] = true
			}
		}
	}
	for t, f := range coreFreq {
		if f >= 2 && !bridgeGeneric[t] {
			coreVocab[t] = true
			strongVocab[t] = true
		}
	}
	addVocab := func(idx int) {
		for t := range segToks[idx] {
			coreFreq[t]++
			if !bridgeGeneric[t] {
				if weight[idx] > 0 {
					coreVocab[t] = true
				}
				if coreFreq[t] >= 2 {
					coreVocab[t] = true
					strongVocab[t] = true
				}
			}
		}
	}

	// 3. Content-driven outward expansion along contiguous on-topic segments.
	// Up to 6 consecutive bridged segments (at most 60 s of gap between
	// on-topic anchors) are absorbed when the topic resumes, so a natural
	// on-segment anecdote or reporting digression stays whole, while every
	// genuine boundary (ad break, explicit topic shift, >=2.5 s pause) stops
	// expansion strictly. Bridging across a gap requires a strong topical
	// return (weight > 0, or >= 2 coreVocab stems including at least one
	// strongVocab query/repeated stem) so one-off or generic stems never bridge
	// into a preamble or an unmarked second story, and only verified on-topic
	// anchor segments (never skipped gap segments) update vocab.
	isOnTopic := func(idx, anchor int) bool {
		if weight[idx] > 0 {
			return true
		}
		cv := tokenOverlap(segToks[idx], coreVocab)
		sv := tokenOverlap(segToks[idx], strongVocab)
		if absInt(idx-anchor) == 1 {
			if cv >= 2 {
				return true
			}
			if sv >= 1 {
				if tokenOverlap(segToks[idx], segToks[anchor]) >= 2 {
					return true
				}
				if needsLeadInOrContinues(segs[idx].Text) {
					return true
				}
			}
			return false
		}
		return cv >= 2 && sv >= 1
	}

	const maxBridgeLookahead = 6
	const maxBridgeGapSec = 60.0
	L, R := coreL, coreR

	// Backward expansion from coreL: find the nearest prior on-topic anchor
	// within the bridge window, absorbing the digression between them only when
	// the discussion resumes before any hard break.
	for L > lo {
		found := -1
		for probe := L - 1; probe >= lo && L-probe <= maxBridgeLookahead; probe-- {
			if hardBreakBefore(probe + 1) {
				break
			}
			if shiftSeg[probe] || adSeg[probe] != adSeg[peak] || segs[R].End-segs[probe].Start > ClipMaxSeconds {
				break
			}
			if segs[L].Start-segs[probe].End > maxBridgeGapSec {
				break
			}
			if isOnTopic(probe, L) {
				found = probe
				break
			}
		}
		if found < 0 {
			break
		}
		addVocab(found)
		L = found
	}

	// Lead-in context: if the clip opens mid-pronoun or mid-thought, pull in
	// the immediately preceding context sentence when no hard break separates
	// them.
	if L > lo && !hardBreakBefore(L) && adSeg[L-1] == adSeg[peak] && !shiftSeg[L-1] &&
		(needsLeadInOrContinues(segs[L].Text) || (edges && !startsClean(segs, L))) &&
		segs[R].End-segs[L-1].Start <= ClipMaxSeconds {
		addVocab(L - 1)
		L--
	}

	// Forward expansion from coreR through the speaker's conclusion, bridging
	// up to 6 consecutive digression segments (<= 60 s of gap) when the topic
	// resumes before a hard break, and stopping at sustained off-topic drift.
	for R < hi {
		found := -1
		for probe := R + 1; probe <= hi && probe-R <= maxBridgeLookahead; probe++ {
			if hardBreakBefore(probe) {
				break
			}
			if adSeg[probe] != adSeg[peak] || segs[probe].End-segs[L].Start > ClipMaxSeconds {
				break
			}
			if segs[probe].Start-segs[R].End > maxBridgeGapSec {
				break
			}
			if isOnTopic(probe, R) {
				found = probe
				break
			}
		}
		if found >= 0 {
			addVocab(found)
			R = found
			continue
		}
		// Conclusion carry-through: at most one immediately adjacent
		// continuation sentence (pronoun/connective opening sharing a term with
		// the absorbed discussion) completes the point without chaining into a
		// new topic.
		probe := R + 1
		if probe <= hi && !hardBreakBefore(probe) && adSeg[probe] == adSeg[peak] && !shiftSeg[probe] &&
			segs[probe].End-segs[L].Start <= ClipMaxSeconds && needsLeadInOrContinues(segs[probe].Text) {
			recentOverlap := tokenOverlap(segToks[probe], coreVocab) > 0 || tokenOverlap(segToks[probe], segToks[R]) > 0
			if recentOverlap {
				R = probe
			}
		}
		break
	}

	// 4. Snap to clean sentence/turn boundaries when requested.
	if edges {
		for !startsClean(segs, L) {
			if L > lo && !hardBreakBefore(L) && !shiftSeg[L-1] && adSeg[L-1] == adSeg[peak] && segs[R].End-segs[L-1].Start <= ClipMaxSeconds {
				L--
			} else {
				break
			}
		}
		for !startsClean(segs, L) && L < R {
			L++
		}
		for !endsClean(segs, R) {
			if R < hi && !hardBreakBefore(R+1) && adSeg[R+1] == adSeg[peak] && segs[R+1].End-segs[L].Start <= ClipMaxSeconds {
				R++
			} else {
				break
			}
		}
		for !endsClean(segs, R) && R > L {
			R--
		}
	}

	// 5. If the natural topical span is shorter than the 24 s fingerprint
	// floor, expand by minimal clean sentence steps within the same topic
	// (never crossing an ad break, an explicit topic shift, or a >=2.5 s pause).
	canStepLeft := func() (int, bool) {
		cand := L - 1
		if cand < lo || adSeg[cand] != adSeg[peak] {
			return 0, false
		}
		if shiftSeg[L] || shiftSeg[cand] || segs[L].Start-segs[cand].End >= TopicPauseSeconds {
			return 0, false
		}
		if edges {
			for cand > lo && !startsClean(segs, cand) {
				if adSeg[cand-1] != adSeg[peak] || shiftSeg[cand] || shiftSeg[cand-1] || segs[cand].Start-segs[cand-1].End >= TopicPauseSeconds {
					return 0, false
				}
				cand--
			}
			if !startsClean(segs, cand) {
				return 0, false
			}
		}
		if segs[R].End-segs[cand].Start > ClipMaxSeconds {
			return 0, false
		}
		return cand, true
	}
	canStepRight := func() (int, bool) {
		cand := R + 1
		if cand > hi || adSeg[cand] != adSeg[peak] {
			return 0, false
		}
		if shiftSeg[cand] || segs[cand].Start-segs[R].End >= TopicPauseSeconds {
			return 0, false
		}
		if edges {
			for cand < hi && !endsClean(segs, cand) {
				if adSeg[cand+1] != adSeg[peak] || shiftSeg[cand+1] || segs[cand+1].Start-segs[cand].End >= TopicPauseSeconds {
					return 0, false
				}
				cand++
			}
			if !endsClean(segs, cand) {
				return 0, false
			}
		}
		if segs[cand].End-segs[L].Start > ClipMaxSeconds {
			return 0, false
		}
		return cand, true
	}

	for segs[R].End-segs[L].Start < ClipMinSeconds {
		lc, lok := canStepLeft()
		rc, rok := canStepRight()
		if !lok && !rok {
			break
		}
		pickRight := false
		switch {
		case lok && !rok:
			pickRight = false
		case rok && !lok:
			pickRight = true
		default:
			lScore := weight[lc] + 0.25*float64(tokenOverlap(segToks[lc], coreVocab))
			rScore := weight[rc] + 0.25*float64(tokenOverlap(segToks[rc], coreVocab))
			if rScore != lScore {
				pickRight = rScore > lScore
			} else {
				lGap := segs[L].Start - segs[L-1].End
				rGap := segs[R+1].Start - segs[R].End
				pickRight = rGap <= lGap
			}
		}
		if pickRight {
			R = rc
		} else {
			L = lc
		}
	}

	dur := segs[R].End - segs[L].Start
	if dur < ClipMinSeconds || dur > ClipMaxSeconds {
		return Clip{}, false
	}
	if edges && (!startsClean(segs, L) || !endsClean(segs, R)) {
		return Clip{}, false
	}

	pick := Clip{Start: segs[L].Start, End: segs[R].End, First: L, Last: R}
	var spoken strings.Builder
	quoteSeg, quoteW := pick.First, -1.0
	for k := pick.First; k <= pick.Last; k++ {
		if k > pick.First {
			spoken.WriteByte(' ')
		}
		spoken.WriteString(segs[k].Text)
		if weight[k] > quoteW {
			quoteSeg, quoteW = k, weight[k]
		}
	}
	if quoteW <= 0 {
		return Clip{}, false
	}
	pick.Text = spoken.String()
	pick.Quote = cutRunes(strings.Join(strings.Fields(segs[quoteSeg].Text), " "), QuoteMaxRunes)
	return pick, true
}

// cutRunes cuts at most n runes on a word boundary and adds nothing: the quote
// is a prefix of what was said.
func cutRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := n
	for cut > 0 && r[cut] != ' ' {
		cut--
	}
	if cut == 0 {
		cut = n
	}
	return strings.TrimSpace(string(r[:cut]))
}
