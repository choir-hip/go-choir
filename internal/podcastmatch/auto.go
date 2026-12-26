package podcastmatch

// The automatic matcher: no model, no network. For each story it ranks the
// stored transcripts' passages (BM25, see Rank) and accepts a clip only when
// every rule below holds. A wrong clip on air is worse than no clip, so the
// rules refuse; a passage that clears them all is a candidate the server then
// verifies again (the story is on the front, the quote is in the transcript
// inside the clip's times).
//
// The rules, in the order they are tried (the first to refuse is the one
// counted):
//
//	time      the episode was published no more than Params.Before before the
//	          story's last update and no more than Params.After after it, so
//	          an old discussion of a recurring subject is not passed off as
//	          about today's event;
//	clip      a clip of 24 to 900 seconds exists on segment edges (preferring
//	          substantive >= 45 s content-driven spans when available);
//	boundary  and its edges are sentence or speaker-turn edges (a pause of 0.9 s
//	          or more) of the transcript, never mid-sentence or mid-word;
//	ad        the clip is not a sponsor message or a promotion;
//	score     the clip's own BM25 for the story is at least MinScore;
//	entity    the clip carries at least MinEntities of the story's distinctive
//	          terms and at least MinEntityShare of them, and at least one of
//	          those is rare in the transcript corpus (a name every show says
//	          all day is not evidence);
//	margin    the clip covers at most MaxOthers other stories (more is a
//	          roundup) and its score for this story is at least 1+MinMargin times its
//	          score for any other story of the list that is not the same
//	          event (a passage that matches five stories about equally matches
//	          none);
//	cap       at most PerStory clips per story and one per episode.
//
// Entities are found without a model: a word capitalised away from the start
// of a sentence, an all-capitals word, a word with a digit, and any title or
// dek term whose document frequency over the transcript windows is at most
// RareTermDF (rarity weights the story's own words by how few windows say
// them). Names every transcriber garbles are matched within one edit.

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Story is a story of the paper's front list.
type Story struct {
	ID      string
	Title   string
	Dek     string
	Updated time.Time
}

// Episode is a transcribed episode.
type Episode struct {
	Key string
	// AudioKey identifies the audio: two feed entries of one enclosure share
	// it. Empty means the Key is the identity.
	AudioKey        string
	Published       time.Time
	DurationSeconds float64
	Segs            []Segment
	// Load, when set, gives the segments in place of Segs each time they are
	// needed, so a run over thousands of transcripts holds one at a time. It
	// must answer the same segments every time.
	Load func() ([]Segment, error)
}

func (e *Episode) segments() ([]Segment, error) {
	if e.Load != nil {
		return e.Load()
	}
	return e.Segs, nil
}

// Params are the thresholds. Strict, Default and Loose are the three settings
// the tests print a precision and recall table for.
type Params struct {
	Before, After  time.Duration // episode publish time versus the story's last update
	MinScore       float64       // the clip's BM25 as a share of the best a passage could earn for the story
	MinMargin      float64
	MinEntities    int
	MinEntityShare float64
	MinNameShare   float64 // of the story's names (capitalised words), the share the clip carries
	MinTopic       int     // event words (the story's other distinctive terms) the clip carries
	MinFocus       float64 // share of the clip's segments that carry a distinctive term of the story
	RareDF         float64 // a matched term this rare (share of windows) must be among the matches
	RareTermDF     float64 // a title or dek term this rare joins the story's distinctive terms
	MaxOthers      int     // other stories (not the same event) a clip may also cover; more is a roundup
	PerStory       int
	TopK           int // passages ranked per story before the rules
}

// DefaultParams are the shipped thresholds.
var DefaultParams = Params{
	Before: 48 * time.Hour, After: 168 * time.Hour,
	MinScore: 0.15, MinMargin: 0.5, MinEntities: 2, MinEntityShare: 0.3, MinNameShare: 0.4, MinTopic: 1, MinFocus: 0.4,
	RareDF: 0.05, RareTermDF: 0.03, MaxOthers: 1, PerStory: 6, TopK: 24,
}

// StrictParams refuses more than DefaultParams.
var StrictParams = func() Params {
	p := DefaultParams
	p.MinScore, p.MinMargin, p.MinEntityShare = 0.25, 0.8, 0.5
	return p
}()

// LooseParams accepts more than DefaultParams.
var LooseParams = func() Params {
	p := DefaultParams
	p.MinScore, p.MinMargin, p.MinEntityShare = 0.1, 0.25, 0.2
	return p
}()

// Rule names a refusal.
type Rule string

const (
	RuleTime     Rule = "time"
	RuleClip     Rule = "clip"
	RuleBoundary Rule = "boundary"
	RuleAd       Rule = "ad"
	RuleScore    Rule = "score"
	RuleEntity   Rule = "entity"
	RuleMargin   Rule = "margin"
	RuleCap      Rule = "cap"
)

// Rules lists them in the order they are tried.
var Rules = []Rule{RuleTime, RuleClip, RuleBoundary, RuleAd, RuleScore, RuleEntity, RuleMargin, RuleCap}

// Accepted is a clip that cleared every rule.
type Accepted struct {
	StoryID     string
	EpisodeKey  string
	Start, End  float64
	Quote       string
	Text        string
	Score       float64
	Margin      float64 // the clip's score over the next story's, 0 when no other story scored
	EntityShare float64
	Support     float64
}

// Result is one run's answer and its counts.
type Result struct {
	Accepted   []Accepted
	Rejected   map[Rule]int
	Stories    int // stories considered
	Scored     int // (story, window) pairs scored
	Passages   int // passages the rules were tried on
	Candidates int // passages ranked for the stories (before the rules)
}

// Match runs the matcher over stories and episodes.
func Match(ctx context.Context, stories []Story, eps []Episode, p Params) (Result, error) {
	return MatchSubjects(ctx, stories, nil, nil, eps, p)
}

// Held is a clip the platform already holds for a story: it counts toward the
// story's cap, and its audio and words are not offered again unless Duration is
// recorded below ClipMaxSeconds and a new full-segment content-driven clip
// from the same episode is materially longer (replacing the cramped or capped
// clip in place).
type Held struct {
	AudioKey string
	Text     string  // the clip's quote
	Duration float64 // optional held clip length in seconds (0: unknown / never replace)
}

func (e *Episode) audio() string {
	if e.AudioKey != "" {
		return e.AudioKey
	}
	return e.Key
}

// adDeclarations are phrases that announce a sponsor message on their own.
var adDeclarations = []string{"brought to you by", "sponsored by", "this episode is supported by", "this podcast is supported by", "this show is supported by"}

// adSignals are phrases of a promotion; two different ones make an ad read.
// None is a bare word that editorial speech uses ("the bill's sponsors",
// "supported by the data", "subscribe to the view").
var adSignals = []string{"promo code", "use code", "terms apply", "learn more at", "visit our website", "free trial", "download the app", "limited time offer", "book today", "subscribe today", "subscribe now"}

// isAdRead reports whether a clip's words read as a sponsor message or a
// promotion: an ad that names the story's brand is not the story.
func isAdRead(text string) bool {
	low := strings.ToLower(text)
	for _, p := range adDeclarations {
		if strings.Contains(low, p) {
			return true
		}
	}
	n := 0
	for _, p := range adSignals {
		if strings.Contains(low, p) {
			n++
		}
	}
	return n >= 2
}

// sameWords reports whether two texts are one passage said twice: 80% of the
// shorter's distinct terms are in the other (an hourly brief repeating an item).
func sameWords(a, b string) bool {
	ta, tb := queryTerms(a), queryTerms(b)
	if len(ta) == 0 || len(tb) == 0 {
		return false
	}
	if len(ta) > len(tb) {
		ta, tb = tb, ta
	}
	in := 0
	for t := range ta {
		if tb[t] > 0 {
			in++
		}
	}
	return float64(in)/float64(len(ta)) >= 0.9
}

// PassageHint names a candidate transcript span discovered outside BM25 top-K
// (for example, by semantic search over vec_podcast_passages). Valid hints are
// merged after BM25 hits, deduplicated by (episode, first segment, last
// segment), and judged through the exact same clip-shaping, boundary, ad,
// score, entity, margin, and cap gates. Callers providing only StartSec and
// EndSec must pass FirstSeg: -1 and LastSeg: -1 (zero values select segment 0).
type PassageHint struct {
	EpisodeKey string
	FirstSeg   int
	LastSeg    int
	StartSec   float64
	EndSec     float64
	Score      float64
}

// resolveHintWindow maps a PassageHint onto valid segment indices of segs.
// Segment indices take precedence when non-negative; negative indices fall
// back to StartSec/EndSec overlap only when both indices are negative.
func resolveHintWindow(epKey string, segs []Segment, h PassageHint) (Window, bool) {
	if len(segs) == 0 {
		return Window{}, false
	}
	first, last := -1, -1
	switch {
	case h.FirstSeg >= 0 || h.LastSeg >= 0:
		if h.FirstSeg < 0 || h.LastSeg < h.FirstSeg || h.LastSeg >= len(segs) {
			return Window{}, false
		}
		first, last = h.FirstSeg, h.LastSeg
	case h.EndSec > h.StartSec:
		for i, sg := range segs {
			if sg.End > h.StartSec && sg.Start < h.EndSec {
				if first < 0 {
					first = i
				}
				last = i
			}
		}
	default:
		return Window{}, false
	}
	if first < 0 || last < first {
		return Window{}, false
	}
	return Window{Key: epKey, First: first, Last: last, Start: segs[first].Start, End: segs[last].End}, true
}

// MatchSubjects is Match for the stories named in subjects only (nil means all
// of them); the others still count as competitors for the margin rule.
func MatchSubjects(ctx context.Context, stories []Story, subjects map[string]bool, held map[string][]Held, eps []Episode, p Params) (Result, error) {
	return MatchSubjectsWithHints(ctx, stories, subjects, held, eps, nil, p)
}

// MatchSubjectsWithHints is MatchSubjects with optional extra candidate spans
// per story ID merged into the candidate list after BM25 top-K. Hinted spans
// pass through every rule in judge and the per-story/per-episode caps.
func MatchSubjectsWithHints(ctx context.Context, stories []Story, subjects map[string]bool, held map[string][]Held, eps []Episode, hints map[string][]PassageHint, p Params) (Result, error) {
	res := Result{Rejected: map[Rule]int{}}
	byKey := map[string]*Episode{}
	gists := make([]string, len(stories))
	qts := make([]map[string]int, len(stories))
	for i, st := range stories {
		gists[i] = strings.TrimSpace(st.Title + ". " + st.Dek)
		qts[i] = queryTerms(gists[i])
		if subjects == nil || subjects[st.ID] {
			res.Stories++
		}
	}
	// One transcript at a time, twice: once for the corpus statistics, once to
	// rank. No window is kept, so memory does not grow with the windows.
	c := &corpus{df: map[string]int{}}
	each := func(do func([]Window)) error {
		for i := range eps {
			if err := ctx.Err(); err != nil {
				return err
			}
			segs, err := eps[i].segments()
			if err != nil {
				return fmt.Errorf("transcript %s: %w", eps[i].Key, err)
			}
			do(Windows(eps[i].Key, segs))
		}
		return nil
	}
	for i := range eps {
		byKey[eps[i].Key] = &eps[i]
	}
	if err := each(func(wins []Window) {
		for j := range wins {
			c.count(&wins[j])
		}
	}); err != nil {
		return res, err
	}
	c.finish()
	if c.n == 0 || c.avg == 0 || len(stories) == 0 {
		return res, nil
	}
	topK := p.TopK
	if topK <= 0 {
		topK = 12
	}
	ents := make([]entitySet, len(stories))
	for i := range stories {
		ents[i] = c.entities(gists[i], p.RareTermDF)
	}
	top := make([][]Hit, len(stories))
	if err := each(func(wins []Window) {
		for i, st := range stories {
			if subjects != nil && !subjects[st.ID] {
				continue
			}
			var hits []Hit
			for j := range wins {
				if h, ok := c.hit(st.ID, qts[i], &wins[j]); ok {
					hits = append(hits, h)
				}
			}
			res.Scored += len(wins)
			if len(hits) == 0 {
				continue
			}
			top[i] = best(append(top[i], best(hits, topK)...), topK)
			for k, h := range top[i] {
				if h.Window.terms != nil {
					// A kept hit holds its window's place, not the
					// transcript's windows and their terms.
					w := *h.Window
					w.terms = nil
					top[i][k].Window = &w
				}
			}
		}
	}); err != nil {
		return res, err
	}
	for i, st := range stories {
		if subjects != nil && !subjects[st.ID] {
			continue
		}
		hits := top[i]
		if rawHints := hints[st.ID]; len(rawHints) > 0 {
			type winKey struct {
				key         string
				first, last int
			}
			seen := make(map[winKey]bool, len(hits)+len(rawHints))
			for _, h := range hits {
				if h.Window != nil {
					seen[winKey{h.Window.Key, h.Window.First, h.Window.Last}] = true
				}
			}
			ordered := append([]PassageHint(nil), rawHints...)
			sort.SliceStable(ordered, func(a, b int) bool { return ordered[a].Score > ordered[b].Score })
			for _, ph := range ordered {
				ep := byKey[ph.EpisodeKey]
				if ep == nil {
					continue
				}
				segs, err := ep.segments()
				if err != nil {
					return res, fmt.Errorf("transcript %s: %w", ep.Key, err)
				}
				w, ok := resolveHintWindow(ep.Key, segs, ph)
				if !ok {
					continue
				}
				wk := winKey{w.Key, w.First, w.Last}
				if seen[wk] {
					continue
				}
				seen[wk] = true
				win := w
				hits = append(hits, Hit{QueryID: st.ID, Window: &win, Score: ph.Score})
			}
		}
		res.Candidates += len(hits)
		taken := map[string]bool{}
		upgradeable := map[string]float64{} // audio key -> held clip duration (< ClipMaxSeconds)
		accepted := len(held[st.ID])
		var said []string
		for _, h := range held[st.ID] {
			taken[h.AudioKey] = true
			if h.Duration > 0 && h.Duration < ClipMaxSeconds {
				upgradeable[h.AudioKey] = h.Duration
			} else {
				said = append(said, h.Text)
			}
		}
		for _, h := range hits {
			ep := byKey[h.Window.Key]
			if ep == nil {
				continue
			}
			res.Passages++
			segs, err := ep.segments()
			if err != nil {
				return res, fmt.Errorf("transcript %s: %w", ep.Key, err)
			}
			loaded := *ep
			loaded.Segs = segs
			rule, acc := c.judge(ctx, stories, qts, ents, i, &loaded, h, p)
			if rule == "" {
				epAudio := ep.audio()
				dur := acc.End - acc.Start
				if oldDur, canUpgrade := upgradeable[epAudio]; canUpgrade && dur >= oldDur*1.25 && dur >= oldDur+15.0 {
					// Replaces the cramped or capped held clip for the same episode
					// without consuming an extra slot against p.PerStory.
					delete(upgradeable, epAudio)
					said = append(said, acc.Text)
					res.Accepted = append(res.Accepted, acc)
					continue
				}
				dup := taken[epAudio] || accepted >= p.PerStory
				for _, w := range said {
					if !dup && sameWords(w, acc.Text) {
						dup = true
					}
				}
				if dup {
					res.Rejected[RuleCap]++
					continue
				}
				taken[epAudio] = true
				said = append(said, acc.Text)
				accepted++
				res.Accepted = append(res.Accepted, acc)
				continue
			}
			res.Rejected[rule]++
		}
	}
	sort.SliceStable(res.Accepted, func(a, b int) bool { return res.Accepted[a].Support > res.Accepted[b].Support })
	return res, ctx.Err()
}

// judge tries the rules on one passage and returns the first that refuses it
// (empty when it clears them all) and the accepted clip.
func (c *corpus) judge(ctx context.Context, stories []Story, qts []map[string]int, ents []entitySet, si int, ep *Episode, h Hit, p Params) (Rule, Accepted) {
	st := stories[si]
	if !st.Updated.IsZero() && !ep.Published.IsZero() {
		if ep.Published.Before(st.Updated.Add(-p.Before)) || ep.Published.After(st.Updated.Add(p.After)) {
			return RuleTime, Accepted{}
		}
	}
	gist := strings.TrimSpace(st.Title + ". " + st.Dek)
	clip, ok := ChooseClip(ep.Segs, *h.Window, gist)
	if !ok || (ep.DurationSeconds > 0 && clip.End > ep.DurationSeconds+5) {
		return RuleClip, Accepted{}
	}
	clip, ok = ChooseSentenceClip(ep.Segs, *h.Window, gist)
	if !ok || (ep.DurationSeconds > 0 && clip.End > ep.DurationSeconds+5) {
		return RuleBoundary, Accepted{}
	}
	if isAdRead(clip.Text) {
		return RuleAd, Accepted{}
	}
	cw := Window{Key: ep.Key, First: clip.First, Last: clip.Last, Start: clip.Start, End: clip.End}
	cw.index(clip.Text)
	ownRaw, _ := c.score(qts[si], &cw)
	ceiling := c.ceiling(qts[si])
	own := 0.0
	if ceiling > 0 {
		own = ownRaw / ceiling
	}
	if own < p.MinScore {
		return RuleScore, Accepted{}
	}
	if !c.entityGate(ents[si], qts[si], &cw, clip, ep.Segs, p) {
		return RuleEntity, Accepted{}
	}
	all := ents[si].all()
	_, share, _ := c.entityHits(all, &cw, p.RareDF)
	other, ownMargin := 0.0, ownRaw
	for j := range stories {
		if j == si || sameEvent(ents[si].all(), ents[j].all()) {
			continue
		}
		if s, _ := c.score(qts[j], &cw); s > other {
			other = s
		}
	}
	crowd := 0
	for j := range stories {
		if j == si || sameEvent(ents[si].all(), ents[j].all()) {
			continue
		}
		if m, sh, _ := c.entityHits(ents[j].all(), &cw, p.RareDF); m >= p.MinEntities && sh >= p.MinEntityShare {
			crowd++
		}
	}
	if crowd > p.MaxOthers {
		return RuleMargin, Accepted{}
	}
	margin := 0.0
	if other > 0 {
		margin = ownMargin / other
		if margin < 1+p.MinMargin {
			return RuleMargin, Accepted{}
		}
	}
	support := 0.5 + 0.3*share
	if other > 0 {
		support += 0.15 * math.Min(1, (margin-1)/3)
	} else {
		support += 0.15
	}
	return "", Accepted{
		StoryID: st.ID, EpisodeKey: ep.Key, Start: clip.Start, End: clip.End, Quote: clip.Quote, Text: clip.Text,
		Score: own, Margin: margin, EntityShare: share, Support: math.Min(0.95, support),
	}
}

// ceiling is the BM25 a window would earn for the query if it carried every
// term once at the mean length: the score a perfect passage reaches. MinScore
// is a share of it, so the threshold does not move with the corpus size.
func (c *corpus) ceiling(qterms map[string]int) float64 {
	total := 0.0
	for term := range qterms {
		d := float64(c.df[term])
		if d == 0 {
			d = 1
		}
		idf := math.Log(1 + (c.n-d+0.5)/(d+0.5))
		total += idf * (bm25K1 + 1) / (1 + bm25K1)
	}
	return total
}

// sameEvent reports whether two stories' distinctive terms overlap by half or
// more (two versions of one event), so they do not count against each other's
// margin.
func sameEvent(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	set := map[string]bool{}
	for _, t := range a {
		set[t] = true
	}
	inter := 0
	for _, t := range b {
		if set[t] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	return float64(inter)/float64(union) >= 0.5
}

// entities returns the story's distinctive normalised terms: capitalised,
// all-capitals and digit words away from a sentence start, plus any term of
// the text whose document frequency is at most rareDF of the windows.
func (c *corpus) entities(text string, rareDF float64) entitySet {
	seen := map[string]bool{}
	var set entitySet
	add := func(w string, name bool) {
		for _, t := range Tokens(w) {
			if !seen[t] {
				seen[t] = true
				if name {
					set.Names = append(set.Names, t)
				} else {
					set.Topic = append(set.Topic, t)
				}
			}
		}
	}
	words := strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' || r == '(' || r == ')' })
	start := true
	for i, w := range words {
		bare := strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if bare == "" {
			continue
		}
		first := []rune(bare)[0]
		hasDigit := strings.IndexFunc(bare, unicode.IsDigit) >= 0
		allCaps := len([]rune(bare)) >= 2 && strings.ToUpper(bare) == bare && strings.IndexFunc(bare, unicode.IsLetter) >= 0
		capital := unicode.IsUpper(first)
		nextCap := false
		if i+1 < len(words) {
			if nr := []rune(strings.TrimLeft(words[i+1], `"'(`)); len(nr) > 0 {
				nextCap = unicode.IsUpper(nr[0])
			}
		}
		switch {
		case hasDigit:
			add(bare, false)
		case allCaps:
			add(bare, true)
		case capital && (!start || nextCap):
			add(bare, true)
		}
		start = strings.HasSuffix(w, ".") || strings.HasSuffix(w, "?") || strings.HasSuffix(w, "!") || strings.HasSuffix(w, ":")
	}
	for _, t := range Tokens(text) {
		if seen[t] {
			continue
		}
		if c.n > 0 && float64(c.df[t])/c.n <= rareDF {
			seen[t] = true
			set.Topic = append(set.Topic, t)
		}
	}
	return set
}

// entitySet is a story's distinctive terms: Names are capitalised or all
// capitals words; Topic is the rest (numbers and rare words of the title and dek).
type entitySet struct{ Names, Topic []string }

func (e entitySet) all() []string { return append(append([]string{}, e.Names...), e.Topic...) }

// entityGate is the rule that the clip is about this story and not merely
// near its words: enough of the story's terms, at least one rare in the
// corpus, a good share of its names AND event words (a firm's name in an
// unrelated item is not the event), and most of the clip's segments on the
// story (a headline roundup is one sentence per story).
func (c *corpus) entityGate(e entitySet, qterms map[string]int, cw *Window, clip Clip, segs []Segment, p Params) bool {
	all := e.all()
	matched, share, rare := c.entityHits(all, cw, p.RareDF)
	if len(all) < p.MinEntities || matched < p.MinEntities || share < p.MinEntityShare || !rare {
		return false
	}
	nm, nShare, _ := c.entityHits(e.Names, cw, p.RareDF)
	tm, _, _ := c.entityHits(e.Topic, cw, p.RareDF)
	if len(e.Names) > 0 {
		if nShare < p.MinNameShare || nm < 1 {
			return false
		}
		if len(e.Topic) > 0 && tm < min(p.MinTopic, len(e.Topic)) {
			return false
		}
	} else if share < 0.5 {
		return false
	}
	nSegs := clip.Last - clip.First + 1
	direct := make([]bool, nSegs)
	segWins := make([]Window, nSegs)
	coreRare := map[string]bool{}
	directOn := 0
	for i := clip.First; i <= clip.Last; i++ {
		idx := i - clip.First
		var sw Window
		sw.index(segs[i].Text)
		segWins[idx] = sw
		hit := false
		for t := range qterms {
			if float64(c.df[t])/c.n > 0.2 {
				continue
			}
			if sw.tf(t) > 0 || (len(t) >= 6 && nearTF(&sw, t) > 0) {
				hit = true
				break
			}
		}
		if hit {
			direct[idx] = true
			directOn++
			for _, e := range sw.terms {
				t := e.term.Value()
				if float64(c.df[t])/c.n <= 0.2 {
					coreRare[t] = true
				}
			}
		}
	}
	// Require substantive direct story anchors (a roundup or tangential prior
	// mention has few direct hits). For short clips (<= 60 s) keep the strict
	// direct-segment focus ratio; for longer full segments (> 60 s) allow
	// elaboration segments that share multiple rare discussion terms with the
	// direct story segments, require an overall direct-anchor density floor,
	// and check focus on the clip OR on the best 240 s core window inside it
	// (headline names appear in the opening/core, followed by pronouns and
	// context). RuleScore, RuleEntity's whole-clip entity share/rare term,
	// RuleMargin and MaxOthers stay unchanged for roundup rejection.
	if clip.End-clip.Start <= 60.0 || nSegs <= 8 {
		return float64(directOn)/float64(nSegs) >= p.MinFocus
	}
	if directOn < 3 || float64(directOn)/float64(nSegs) < 0.10 {
		return false
	}
	cohesive := make([]bool, nSegs)
	cohesiveOn := directOn
	for idx := range segWins {
		if direct[idx] {
			cohesive[idx] = true
			continue
		}
		shared := 0
		for _, e := range segWins[idx].terms {
			if coreRare[e.term.Value()] {
				shared++
				if shared >= 2 {
					cohesive[idx] = true
					cohesiveOn++
					break
				}
			}
		}
	}
	if float64(cohesiveOn)/float64(nSegs) >= p.MinFocus {
		return true
	}
	const coreWindowSeconds = 240.0
	for startIdx := 0; startIdx < nSegs; startIdx++ {
		endIdx := startIdx
		for endIdx+1 < nSegs && segs[clip.First+endIdx+1].End-segs[clip.First+startIdx].Start <= coreWindowSeconds {
			endIdx++
		}
		on := 0
		for k := startIdx; k <= endIdx; k++ {
			if cohesive[k] {
				on++
			}
		}
		if float64(on)/float64(endIdx-startIdx+1) >= p.MinFocus {
			return true
		}
		if endIdx == nSegs-1 {
			break
		}
	}
	return false
}

// entityHits counts the entity terms the clip carries (a near-miss spelling of
// a long term counts), their share of the story's terms, and whether one of
// them is rare in the corpus.
func (c *corpus) entityHits(ents []string, w *Window, rareDF float64) (matched int, share float64, rare bool) {
	if len(ents) == 0 {
		return 0, 0, false
	}
	for _, t := range ents {
		hit := w.tf(t) > 0
		if !hit && len(t) >= 6 {
			hit = nearTF(w, t) > 0
		}
		if !hit {
			continue
		}
		matched++
		if c.n > 0 && float64(c.df[t])/c.n <= rareDF {
			rare = true
		}
	}
	return matched, float64(matched) / float64(len(ents)), rare
}
