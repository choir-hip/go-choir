package texturewrite

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for in-cell Texture validation (K19 T2, design slice 1b),
// written before the code, from the 8 observed choir.Write refusals in the
// 2026-12-20 audit (docs/design/textures-are-exact-and-yaegi-rlm-audit-
// 2026-12-20.md sections 1.4 and 2.10):
//
//  F1 an unresolved quote or an unknown/uncaptured handle is accepted by the
//     in-cell Check (4 observed Writer refusals);
//  F2 a story that grows past its size/accretion bound is accepted in the
//     cell and only refused one turn later (2 observed refusals);
//  F3 a Write whose text and citations equal the head's is accepted in the
//     cell and only refused one turn later (2 observed refusals);
//  F4 an edit that drops a citation is not reported in the cell;
//  F5 a raw {{cite}} leak in a publish-auto story is not refused in the cell;
//  F6 the in-cell Check and the reducer's commit disagree (two validators
//     drifting, failure #12 in design 2.10): every case, valid writes
//     included, must produce the same accept/refuse verdict.

func validationBase(t *testing.T, blocks ...texturedoc.Node) (texturedoc.StructuredTextureDoc, []texturedoc.SourceEntity) {
	t.Helper()
	doc := baseDoc(blocks...)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	_ = raw
	return doc, nil
}

func validationRevision(t *testing.T, doc texturedoc.StructuredTextureDoc, entities []texturedoc.SourceEntity, metadata map[string]any) types.Revision {
	t.Helper()
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	sources, err := json.Marshal(entities)
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(metadata)
	return types.Revision{RevisionID: "rev-base", DocID: "doc", OwnerID: "owner", BodyDoc: body, SourceEntities: sources, Metadata: meta}
}

func validateInput(base texturedoc.StructuredTextureDoc, entities []texturedoc.SourceEntity, rev types.Revision, script string) ValidateInput {
	return ValidateInput{
		OwnerID: "owner", DocID: "doc", Seed: rev.RevisionID,
		BaseDoc: base, BaseEntities: entities, BaseRevision: rev,
		Script: script, Resolver: newFakeCaptures(),
	}
}

func TestValidateWriteRefusesUnresolvedQuoteAndUnknownHandle(t *testing.T) {
	base, entities := validationBase(t,
		heading("h1", 1, "Merger"),
		paragraph("p1", "Opening line."),
	)
	rev := validationRevision(t, base, entities, nil)
	cases := map[string]struct {
		script string
		want   string
	}{
		"quote not in capture": {
			"@insert end\nA claim {{cite https://example.org/court \"words the court never said\"}}.",
			"was not found in the capture",
		},
		"unknown capture handle": {
			"@insert end\nA claim {{cite https://example.org/unknown \"the court ruled that the merger may proceed\"}}.",
			"not captured",
		},
		"frame handle without capture": {
			"@insert end\nA claim {{cite r2.c1 \"the court ruled\"}}.",
			"not captured",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			in := validateInput(base, entities, rev, tc.script)
			in.Handles = map[string]Source{"r2.c1": {Handle: "r2.c1", URL: "https://example.org/uncaptured"}}
			v := ValidateWrite(context.Background(), in)
			if !v.Refused() {
				t.Fatalf("F1: Write was accepted in the cell: %+v", v)
			}
			if got := v.Refusal(); !strings.Contains(got, tc.want) {
				t.Fatalf("F1: refusal %q does not contain %q", got, tc.want)
			}
		})
	}
}

func TestValidateWriteRefusesAWriteThatChangesNothing(t *testing.T) {
	doc, entities := citedBase(t)
	rev := validationRevision(t, doc, entities, nil)
	script := "@replace b2\nThe court ruled that the merger may proceed {{cite https://example.org/court \"the court ruled that the merger may proceed\"}}."
	v := ValidateWrite(context.Background(), validateInput(doc, entities, rev, script))
	if !v.Refused() || !strings.Contains(v.Refusal(), "changes nothing") {
		t.Fatalf("F3: no-op Write refusal = %q (refused=%v)", v.Refusal(), v.Refused())
	}
	if v.WordDelta != 0 {
		t.Fatalf("F3: no-op Write word delta = %d, want 0", v.WordDelta)
	}
}

func storyValidationDoc(t *testing.T, headline string, paragraphs ...string) (texturedoc.StructuredTextureDoc, []texturedoc.SourceEntity) {
	t.Helper()
	blocks := []texturedoc.Node{heading("h1", 1, headline)}
	for i, p := range paragraphs {
		blocks = append(blocks, paragraph(fmt.Sprintf("p%d", i+1), p))
	}
	doc := baseDoc(blocks...)
	return doc, nil
}

func TestValidateWriteRefusesStoryGrowthAndRawCiteLeak(t *testing.T) {
	var paras []string
	for i := 0; i < 45; i++ {
		paras = append(paras, paragraphOf(i*8, 4))
	}
	base, entities := storyValidationDoc(t, "Coalition", paras...)
	rev := validationRevision(t, base, entities, map[string]any{"revision_role": "article_revision"})
	grown := "@all\n# Coalition\n\n" + strings.Join(append(paras, "The mayor announced a new ferry timetable on Tuesday."), "\n\n")
	in := validateInput(base, entities, rev, grown)
	in.StoryAuto = true
	v := ValidateWrite(context.Background(), in)
	if !v.Refused() || !strings.Contains(v.Refusal(), "condenses instead of growing") {
		t.Fatalf("F2: mature story growth refusal = %q (refused=%v)", v.Refusal(), v.Refused())
	}
	if v.WordDelta <= 0 {
		t.Fatalf("F2: mature story word delta = %d, want positive", v.WordDelta)
	}

	small, entities := storyValidationDoc(t, "Harbor", "The harbor reopens Monday.")
	rev = validationRevision(t, small, entities, map[string]any{"revision_role": "article_revision"})
	leak := "@all\n# Harbor\n\nA sentence with `{{cite https://example.org/court}}` prints the token."
	in = validateInput(small, entities, rev, leak)
	in.StoryAuto = true
	v = ValidateWrite(context.Background(), in)
	if !v.Refused() || !strings.Contains(v.Refusal(), "unresolved citation token") {
		t.Fatalf("F5: raw cite leak refusal = %q (refused=%v)", v.Refusal(), v.Refused())
	}
}

func TestValidateWriteReportsDroppedCitationsAndWordDelta(t *testing.T) {
	doc, entities := citedBase(t)
	rev := validationRevision(t, doc, entities, nil)
	script := "@replace b2\nThe court ruled on the merger."
	v := ValidateWrite(context.Background(), validateInput(doc, entities, rev, script))
	if v.Refused() {
		t.Fatalf("F4: a Write that drops a citation was refused: %s", v.Refusal())
	}
	if len(v.Dropped) != 1 || v.Dropped[0].Quote == "" || v.Dropped[0].Token == "" {
		t.Fatalf("F4: dropped citations = %+v, want the one citation the edit lost", v.Dropped)
	}
	if v.WordDelta != v.NextWords-v.BaseWords {
		t.Fatalf("word delta %d != next %d - base %d", v.WordDelta, v.NextWords, v.BaseWords)
	}
}

func TestValidateWriteAcceptsACorrectCitedWrite(t *testing.T) {
	base, entities := validationBase(t,
		heading("h1", 1, "Merger"),
		paragraph("p1", "Opening line."),
	)
	rev := validationRevision(t, base, entities, nil)
	script := "@insert end\nThe court ruled that the merger may proceed {{cite https://example.org/court \"the court ruled that the merger may proceed\"}}."
	v := ValidateWrite(context.Background(), validateInput(base, entities, rev, script))
	if v.Refused() {
		t.Fatalf("valid Write refused in cell: %s", v.Refusal())
	}
	if len(v.Dropped) != 0 {
		t.Fatalf("valid Write dropped citations: %+v", v.Dropped)
	}
	if v.WordDelta <= 0 || v.NextWords <= v.BaseWords {
		t.Fatalf("valid Write words base=%d next=%d delta=%d, want growth", v.BaseWords, v.NextWords, v.WordDelta)
	}
	if strings.TrimSpace(v.Content) == "" {
		t.Fatal("valid Write has no projected content")
	}
}
