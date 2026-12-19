package texturewrite

// The raw {{cite}} leak of 2026-12-19 (docs/problems/autopaper-stories-
// accrete-without-bound-2026-12-19.md): from v192 of pub2d1fe1299 a published
// paragraph carried a literal {{cite obj:choir.web_capture:...}} and ``quote''
// artifacts. Root cause: scanInline paired backticks one by one; the second
// backtick of a LaTeX-style ``racist'' paired with the next backtick in the
// line, and the text between them became a code mark, whose contents are
// literal, so the {{cite}} inside it was never parsed: no error, no
// source_ref, and the token printed. Ways the fix can fail, written first:
//
//  1. the v192 pattern (a ``quote'' then a cite then another ``quote'')
//     still leaves the token as text, or leaves no citation;
//  2. a pair of stray single backticks around a real cite still swallows it;
//  3. a deliberate code span of a malformed token (a document about the
//     syntax) stops being literal;
//  4. an ordinary code span next to a cite loses its code mark;
//  5. runs of backticks that are not quotes (a lone "``") are dropped.

import (
	"strings"
	"testing"
	"time"
)

const leakCapture = "obj:choir.web_capture:owner:key-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestLatexQuotesDoNotMakeACodeSpanThatSwallowsACite(t *testing.T) {
	src := "Critics called the plan ``racist'' {{cite https://example.org/court \"the court ruled that the merger may proceed\"}}, and later ``unfair'' too."
	_, p := writeOne(t, src)
	if got := len(sourceRefs(p)); got != 1 {
		t.Fatalf("failure 1: %d citations resolved, want 1: %+v", got, runsOf(p))
	}
	for _, r := range runsOf(p) {
		if strings.Contains(r.text, "{{") || r.marks == "code" {
			t.Fatalf("failure 1: raw token or code mark in the text: %+v", runsOf(p))
		}
	}
	// The quote artifacts stay as the writer wrote them: the guard is the
	// cite, not the quote style.
	if !strings.Contains(runsOf(p)[0].text, "``racist''") {
		t.Fatalf("failure 5: the double backticks were dropped: %+v", runsOf(p))
	}
}

func TestV192PatternParsesTheCaptureIDCiteBetweenQuotes(t *testing.T) {
	line := "He called it ``racist'' {{cite " + leakCapture + " \"the minister called the policy racist\"}} and ``a betrayal'' {{cite " + leakCapture + " \"a betrayal of voters\"}}."
	segs, err := parseInline(line, 1)
	if err != nil {
		t.Fatalf("parseInline: %v", err)
	}
	tokens := 0
	for _, s := range segs {
		if s.Token != nil {
			tokens++
			continue
		}
		if strings.Contains(s.Text, "{{") {
			t.Fatalf("failure 1: a raw token stayed in text %q (marks %v)", s.Text, s.Marks)
		}
	}
	if tokens != 2 {
		t.Fatalf("failure 1: %d tokens, want 2: %+v", tokens, segs)
	}
}

func TestStrayBackticksAroundACiteDoNotSwallowIt(t *testing.T) {
	_, p := writeOne(t, "The `minister said {{cite https://example.org/court \"the court ruled that the merger may proceed\"}} and the other` side agreed.")
	if got := len(sourceRefs(p)); got != 1 {
		t.Fatalf("failure 2: %d citations, want 1: %+v", got, runsOf(p))
	}
	for _, r := range runsOf(p) {
		if r.marks == "code" || strings.Contains(r.text, "{{") {
			t.Fatalf("failure 2: %+v", runsOf(p))
		}
	}
}

func TestACodeSpanOfAMalformedTokenAndAnOrdinaryCodeSpanBesideACiteStayCode(t *testing.T) {
	_, p := writeOne(t, "Write `{{cite x}}` to cite, as in `14a-8` {{cite https://example.org/court \"the court ruled that the merger may proceed\"}}.")
	var codes []string
	for _, r := range runsOf(p) {
		if r.marks == "code" {
			codes = append(codes, r.text)
		}
	}
	if len(codes) != 2 || codes[0] != "{{cite x}}" || codes[1] != "14a-8" {
		t.Fatalf("failures 3 and 4: code spans = %q: %+v", codes, runsOf(p))
	}
	if len(sourceRefs(p)) != 1 {
		t.Fatalf("failure 4: the cite beside the code span was lost: %+v", runsOf(p))
	}
}

func TestRawCiteMarkerFindsAnUnresolvedTokenInPublishedText(t *testing.T) {
	// The projected text of the leaked v192 paragraph.
	leaked := "Critics called the plan `racist'' {{cite " + leakCapture + " \"x\"}}, and later ``unfair'' too."
	got := RawCiteMarker(textBlocks("paragraph", leaked))
	if !strings.Contains(got, "{{cite obj:choir.web_capture:") {
		t.Fatalf("marker = %q", got)
	}
	for _, clean := range []string{"The vote passed 68 to 52.", "Use cite and ref as words: cite the source.", "A { single } brace and {braces}."} {
		if m := RawCiteMarker(textBlocks("paragraph", clean)); m != "" {
			t.Errorf("%q flagged: %q", clean, m)
		}
	}
	if m := RawCiteMarker(textBlocks("paragraph", "See {{ ref s1 }} here.")); m == "" {
		t.Error("{{ ref ...}} with inner spaces not flagged")
	}
}

func TestTokenStartsInDoesNotCrossClosingBacktick(t *testing.T) {
	// `{{ref x`}} has its closing braces outside the backtick span, so the
	// code span must stay a literal code span rather than borrowing the closing
	// backtick into a fake token handle.
	segs, err := parseInline("Use `{{ref x`}} in notes.", 1)
	if err != nil {
		t.Fatalf("parseInline: %v", err)
	}
	foundCode := false
	for _, s := range segs {
		if s.Token != nil {
			t.Fatalf("unexpected token parsed across closing backtick: %+v", segs)
		}
		if len(s.Marks) == 1 && s.Marks[0] == MarkCode && s.Text == "{{ref x" {
			foundCode = true
		}
	}
	if !foundCode {
		t.Fatalf("expected literal code span {{ref x, got %+v", segs)
	}
}

func TestTokenStartsInLinearOnAdversarialBacktickSpans(t *testing.T) {
	cases := []string{
		"`" + strings.Repeat("{{a", 65000) + "`",
		"`" + strings.Repeat("{{cite a “", 15000) + "” x }}`",
		"`" + strings.Repeat("{{cite a \"", 15000) + "\" x }}`",
	}
	for i, line := range cases {
		start := time.Now()
		segs, err := parseInline(line, 1)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("case %d: parseInline error: %v", i, err)
		}
		if len(segs) != 1 || len(segs[0].Marks) != 1 || segs[0].Marks[0] != MarkCode {
			t.Fatalf("case %d: expected single code span, got %d segs", i, len(segs))
		}
		if elapsed > 250*time.Millisecond {
			t.Fatalf("case %d: took %v (super-linear scan)", i, elapsed)
		}
	}
}
