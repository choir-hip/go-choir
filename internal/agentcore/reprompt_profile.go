package agentcore

// The learned reprompt policy's profile reader and resolver (design
// docs/design/autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20.md
// section 4.5). It reads the listener's `## How I ask` section of My notebook
// as plain text and resolves one context deterministically. It calls no model
// and writes nothing.
//
// Grammar (one candidate per line):
//
//	- [mode=manual target=desk:autoradio page=story daypart=morning] "Ask about {{title}}" [R1 · accepted 6 of 9]
//
// The selector bracket holds zero or more key=value tokens (mode, target,
// page, daypart); an omitted key or the value any matches everything. The
// candidate is a JSON string literal bounded to 80 UTF-8 bytes, one line, no
// control characters and no fence tokens. The optional trailing tag is
// `[R<n> · accepted <a> of <m>]`; its counts are ignored on read (the live
// counts always come from settled ledger outcomes). A malformed line is
// skipped and other lines are kept.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	repromptSectionHeading = "How I ask"
	// repromptMaxSectionBytes and repromptMaxLines bound what one read takes
	// from the notebook's section.
	repromptMaxSectionBytes = 8 << 10
	repromptMaxLines        = 40
	// repromptMaxTextBytes bounds one candidate template and one shown text.
	repromptMaxTextBytes = 80
	// repromptMaxContextKeyBytes bounds a context key.
	repromptMaxContextKeyBytes = 200
	// repromptMaxQueryFieldBytes bounds one query component before it becomes
	// part of the context key.
	repromptMaxQueryFieldBytes = 120
)

var (
	repromptSelectorTokenRe = regexp.MustCompile(`^([a-z_]{1,16})=(.{1,100})$`)
	repromptTargetRe        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@-]{0,99}$`)
	repromptPageRe          = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	repromptLineIDRe        = regexp.MustCompile(`^R[A-Za-z0-9]{1,9}$`)
	repromptFallbackIDRe    = regexp.MustCompile(`^[0-9a-f]{8}$`)
	repromptRevisionRe      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	repromptTagRe           = regexp.MustCompile(`^\[R([0-9]{1,9})\s*·\s*accepted\s+[0-9]{1,9}\s+of\s+[0-9]{1,9}\]$`)
)

// repromptSelector is the parsed selector of one candidate line. An empty
// field is normalized to "any".
type repromptSelector struct {
	Mode    string
	Target  string
	Page    string
	Daypart string
}

func repromptAny(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "any") {
		return "any"
	}
	return v
}

func (s repromptSelector) normalized() repromptSelector {
	s.Mode = strings.ToLower(repromptAny(s.Mode))
	s.Target = repromptAny(s.Target)
	s.Page = strings.ToLower(repromptAny(s.Page))
	s.Daypart = strings.ToLower(repromptAny(s.Daypart))
	return s
}

// specificity is how many selector fields name something other than any.
func (s repromptSelector) specificity() int {
	n := 0
	for _, v := range []string{s.Mode, s.Target, s.Page, s.Daypart} {
		if repromptAny(v) != "any" {
			n++
		}
	}
	return n
}

// matches reports whether a candidate selector matches the query selector.
// A wildcard on either side matches (an omitted query field is any).
func (s repromptSelector) matches(q repromptSelector) bool {
	return repromptFieldMatches(s.Mode, q.Mode) && repromptFieldMatches(s.Target, q.Target) &&
		repromptFieldMatches(s.Page, q.Page) && repromptFieldMatches(s.Daypart, q.Daypart)
}

func repromptFieldMatches(sel, q string) bool {
	sel, q = repromptAny(sel), repromptAny(q)
	if sel == "any" || q == "any" {
		return true
	}
	return sel == q
}

func (s repromptSelector) canonical() string {
	return "mode=" + repromptAny(s.Mode) + " target=" + repromptAny(s.Target) +
		" page=" + repromptAny(s.Page) + " daypart=" + repromptAny(s.Daypart)
}

// repromptLine is one parsed candidate line.
type repromptLine struct {
	ID       string
	Selector repromptSelector
	Template string
}

// repromptProfile is the normalized parsed section. Lines are sorted by ID so
// the revision and every tie are deterministic.
type repromptProfile struct {
	Lines    []repromptLine
	Revision string
}

// repromptQuery is the context a page asks for.
type repromptQuery struct {
	Mode     string
	Target   string
	PageKind string
	Daypart  string
	Title    string
}

func (q repromptQuery) selector() repromptSelector {
	return repromptSelector{Mode: q.Mode, Target: q.Target, Page: q.PageKind, Daypart: q.Daypart}.normalized()
}

func (q repromptQuery) contextKey() string {
	return strings.Join([]string{repromptAny(q.Mode), repromptAny(q.Target), repromptAny(q.PageKind), repromptAny(q.Daypart)}, "|")
}

// parseRepromptProfile reads the `## How I ask` section from a notebook text.
// The section is bounded to repromptMaxSectionBytes and repromptMaxLines. A
// malformed line is skipped; the other lines are kept.
func parseRepromptProfile(md string) repromptProfile {
	profile := repromptProfile{Lines: []repromptLine{}}
	var rawLines []string
	inSection := false
	used, count := 0, 0
	md = strings.ReplaceAll(md, "\r\n", "\n")
	for _, raw := range strings.Split(md, "\n") {
		if heading, ok := strings.CutPrefix(raw, "## "); ok {
			if inSection {
				break
			}
			if strings.EqualFold(strings.TrimSpace(heading), repromptSectionHeading) {
				inSection = true
			}
			continue
		}
		if !inSection {
			continue
		}
		if count >= repromptMaxLines || used+len(raw)+1 > repromptMaxSectionBytes {
			break
		}
		used += len(raw) + 1
		count++
		rawLines = append(rawLines, raw)
	}
	seen := map[string]bool{}
	for _, raw := range rawLines {
		l, ok := parseRepromptLine(raw)
		if !ok {
			continue
		}
		if seen[l.ID] {
			continue
		}
		seen[l.ID] = true
		profile.Lines = append(profile.Lines, l)
	}
	sort.Slice(profile.Lines, func(i, j int) bool { return profile.Lines[i].ID < profile.Lines[j].ID })
	h := sha256.New()
	for _, l := range profile.Lines {
		fmt.Fprintf(h, "%s\t%s\t%s\n", l.ID, l.Selector.canonical(), l.Template)
	}
	profile.Revision = hex.EncodeToString(h.Sum(nil))
	return profile
}

func parseRepromptLine(raw string) (repromptLine, bool) {
	var out repromptLine
	line := strings.TrimSpace(raw)
	if !strings.HasPrefix(line, "- ") {
		return out, false
	}
	body := strings.TrimSpace(line[2:])
	if !strings.HasPrefix(body, "[") {
		return out, false
	}
	close := strings.IndexByte(body, ']')
	if close < 0 {
		return out, false
	}
	selectorText := strings.TrimSpace(body[1:close])
	rest := strings.TrimSpace(body[close+1:])
	if !strings.HasPrefix(rest, `"`) {
		return out, false
	}
	// Decode the JSON string literal and find where it ends.
	end := -1
	escaped := false
	for i := 1; i < len(rest); i++ {
		switch {
		case escaped:
			escaped = false
		case rest[i] == '\\':
			escaped = true
		case rest[i] == '"':
			end = i
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return out, false
	}
	var tmpl string
	if err := json.Unmarshal([]byte(rest[:end+1]), &tmpl); err != nil {
		return out, false
	}
	// Selector tokens.
	sel := repromptSelector{}
	seenKeys := map[string]bool{}
	for _, tok := range strings.Fields(selectorText) {
		m := repromptSelectorTokenRe.FindStringSubmatch(tok)
		if m == nil {
			return out, false
		}
		key, value := m[1], m[2]
		if seenKeys[key] {
			return out, false
		}
		seenKeys[key] = true
		value = strings.TrimSpace(value)
		if value == "" {
			return out, false
		}
		switch key {
		case "mode":
			value = strings.ToLower(repromptAny(value))
			if value != "any" && value != "manual" && value != "voice" {
				return out, false
			}
			sel.Mode = value
		case "target":
			value = repromptAny(value)
			if value != "any" && !repromptTargetRe.MatchString(value) {
				return out, false
			}
			sel.Target = value
		case "page":
			value = strings.ToLower(repromptAny(value))
			if value != "any" && !repromptPageRe.MatchString(value) {
				return out, false
			}
			sel.Page = value
		case "daypart":
			value = strings.ToLower(repromptAny(value))
			if value != "any" && value != "morning" && value != "afternoon" && value != "evening" && value != "night" {
				return out, false
			}
			sel.Daypart = value
		default:
			return out, false
		}
	}
	if !validRepromptTemplate(tmpl) {
		return out, false
	}
	tail := strings.TrimSpace(rest[end+1:])
	lineID := ""
	if tail != "" {
		m := repromptTagRe.FindStringSubmatch(tail)
		if m == nil {
			return out, false
		}
		lineID = "R" + m[1]
	} else {
		// A hand-written line without a tag gets a deterministic bounded id
		// from the normalized line.
		sum := sha256.Sum256([]byte(sel.normalized().canonical() + "\t" + tmpl))
		lineID = "R" + hex.EncodeToString(sum[:])[:8]
		if !repromptFallbackIDRe.MatchString(lineID[1:]) {
			return out, false
		}
	}
	if !repromptLineIDRe.MatchString(lineID) {
		return out, false
	}
	return repromptLine{ID: lineID, Selector: sel.normalized(), Template: tmpl}, true
}

func validRepromptTemplate(s string) bool {
	if len(s) > repromptMaxTextBytes || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return false
		}
	}
	if strings.Contains(s, "<<<") || strings.Contains(s, "```") {
		return false
	}
	return true
}

func validRepromptRenderedText(s string) bool {
	if len(s) > repromptMaxTextBytes || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return false
		}
	}
	if strings.Contains(s, "<<<") || strings.Contains(s, "```") {
		return false
	}
	return true
}

// sanitizeRepromptSlot makes a substituted title or target plain text: one
// line, no control characters and no fence tokens.
func sanitizeRepromptSlot(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	for strings.Contains(out, "<<<") {
		out = strings.ReplaceAll(out, "<<<", "< < <")
	}
	for strings.Contains(out, "```") {
		out = strings.ReplaceAll(out, "```", "` ` `")
	}
	return out
}

// renderRepromptText interpolates {{title}} and {{target}} in one pass (a
// substituted value is never itself interpreted as a slot) and clamps the
// result to 80 UTF-8 bytes on one line.
func renderRepromptText(tmpl, title, target string) string {
	var b strings.Builder
	for i := 0; i < len(tmpl); {
		switch {
		case strings.HasPrefix(tmpl[i:], "{{title}}"):
			b.WriteString(sanitizeRepromptSlot(title))
			i += len("{{title}}")
		case strings.HasPrefix(tmpl[i:], "{{target}}"):
			b.WriteString(sanitizeRepromptSlot(target))
			i += len("{{target}}")
		default:
			r, size := utf8.DecodeRuneInString(tmpl[i:])
			b.WriteRune(r)
			i += size
		}
	}
	return finalizeRepromptText(b.String())
}

func finalizeRepromptText(s string) string {
	s = sanitizeRepromptSlot(s)
	s = strings.TrimSpace(s)
	if len(s) <= repromptMaxTextBytes {
		return s
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		n := utf8.RuneLen(r)
		if n < 0 || used+n > repromptMaxTextBytes {
			break
		}
		b.WriteRune(r)
		used += n
	}
	return strings.TrimSpace(b.String())
}

// repromptTextMatchesTemplate reports whether text can be the rendered form of
// tmpl for some title/target. A candidate with no slots matches its template
// exactly; one with slots matches with any substituted single-line text.
func repromptTextMatchesTemplate(tmpl, text string) bool {
	hasSlot := strings.Contains(tmpl, "{{title}}") || strings.Contains(tmpl, "{{target}}")
	if !hasSlot {
		return text == tmpl
	}
	var b strings.Builder
	b.WriteString("^")
	rest := tmpl
	for {
		ti := strings.Index(rest, "{{title}}")
		ta := strings.Index(rest, "{{target}}")
		next := -1
		slotLen := 0
		switch {
		case ti >= 0 && (ta < 0 || ti < ta):
			next, slotLen = ti, len("{{title}}")
		case ta >= 0:
			next, slotLen = ta, len("{{target}}")
		}
		if next < 0 {
			b.WriteString(regexp.QuoteMeta(rest))
			break
		}
		b.WriteString(regexp.QuoteMeta(rest[:next]))
		b.WriteString(".*")
		rest = rest[next+slotLen:]
	}
	b.WriteString("$")
	ok, err := regexp.MatchString(b.String(), text)
	return err == nil && ok
}

// repromptAcceptedCounts is a=accepted settled outcomes and m=all settled
// outcomes for one line id.
type repromptAcceptedCounts map[string][2]int

func repromptPosterior(a, m int) float64 {
	return float64(a+1) / float64(m+2)
}

func (c repromptAcceptedCounts) posterior(lineID string) float64 {
	v := c[lineID]
	return repromptPosterior(v[0], v[1])
}

// repromptResolution is the GET /api/autoradio/reprompt answer.
type repromptResolution struct {
	Revision   string
	LineID     string
	Text       string
	ContextKey string
	PAccept    float64
}

// resolveReprompt picks the one matching candidate for q: most specific
// selector first, then higher posterior p_accept, then deterministic line_id
// order. With no match it answers the empty default (text "", line_id "",
// p_accept 0), never a hard-coded sentence.
func resolveReprompt(profile repromptProfile, q repromptQuery, counts repromptAcceptedCounts) repromptResolution {
	qsel := q.selector()
	type candidate struct {
		line repromptLine
		p    float64
		spec int
	}
	var cands []candidate
	for _, l := range profile.Lines {
		if !l.Selector.matches(qsel) {
			continue
		}
		cands = append(cands, candidate{line: l, p: counts.posterior(l.ID), spec: l.Selector.specificity()})
	}
	res := repromptResolution{Revision: profile.Revision, ContextKey: q.contextKey()}
	if len(cands) == 0 {
		return res
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].spec != cands[j].spec {
			return cands[i].spec > cands[j].spec
		}
		if cands[i].p != cands[j].p {
			return cands[i].p > cands[j].p
		}
		return cands[i].line.ID < cands[j].line.ID
	})
	best := cands[0]
	res.LineID = best.line.ID
	res.Text = renderRepromptText(best.line.Template, q.Title, q.Target)
	res.PAccept = best.p
	return res
}

func formatRepromptFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
