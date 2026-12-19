package textureowner

// The commit-path accretion guard for publish-auto stories (docs/problems/
// autopaper-stories-accrete-without-bound-2026-12-19.md). Ways it can fail,
// written before the code:
//
//  S1 a first version (the seed is the base) is refused for being long, or a
//     400-word run-on paragraph commits as v1;
//  S2 a revision that adds only an "<Outlet> reports ..." restatement of a
//     sentence the story keeps commits, or the refusal lacks the directive to
//     merge the citation; a revision adding a real new fact is refused;
//  S3 a story over 1,600 words gains words and commits, or a revision that
//     condenses it is refused (the bloated story can never be repaired);
//  S4 a raw {{cite}} (a code span of a token) commits on a story; the v192
//     LaTeX-quote pattern still leaves a raw token; a document that is no
//     story is refused for it;
//  S5 a refused Write leaves a revision behind.

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func storyWriteErr(t *testing.T, h *Handler, s any, rec *types.RunRecord, base, identity, text string) error {
	t.Helper()
	turn := turnBody(t, yaegikernel.TextureTurn{BaseRevisionID: base, Write: &yaegikernel.TextureWrite{
		Edits: "@all\n# Harbor\n\n" + text, Why: "report the harbor",
	}})
	_, err := h.CommitCellTextureAuthor(context.Background(), rec, turn, identity)
	return err
}

// bulkParagraphs is n distinct paragraphs of about 60 words each.
func bulkParagraphs(n int) string {
	var ps []string
	for i := 0; i < n; i++ {
		ps = append(ps, fmt.Sprintf("Item %d of the harbor board agenda covered the pier %d inspection, the quay %d budget line and the %d new crane contract, and members asked staff to report back on cost, timing and safety before the next quarterly meeting on schedule %d.", i, i*3+1, i*7+2, i*11+3, i*13+4))
	}
	return strings.Join(ps, "\n\n")
}

func TestRunOnFirstVersionIsRefusedAndNothingCommits(t *testing.T) {
	_, h, s, _ := storySetup(t)
	rec := openStoryForTexture(t, h, s, "runon", types.CastPublishAuto)
	seed := headOf(t, s, rec)

	runOn := strings.Repeat("The harbor authority described the schedule, the cost and the people affected in plain terms, and neighbors said the change would be felt first on the morning commute. ", 14) // ~380 words, one paragraph
	err := storyWriteErr(t, h, s, &rec, seed.RevisionID, "runon-1", cited(runOn))
	if err == nil || !strings.Contains(err.Error(), "runs on") || !strings.Contains(err.Error(), "nothing committed") {
		t.Fatalf("S1: err = %v; want a run-on refusal", err)
	}
	if head := headOf(t, s, rec); head.RevisionID != seed.RevisionID {
		t.Fatalf("S5: a refused Write left revision %s", head.RevisionID)
	}
	// A long first version of tight paragraphs commits.
	if err := storyWriteErr(t, h, s, &rec, seed.RevisionID, "runon-2", cited(bulkParagraphs(30))); err != nil {
		t.Fatalf("S1: a long first version of short paragraphs was refused: %v", err)
	}
}

func TestOutletRestatementIsRefusedWithTheMergeDirectiveAndANewFactCommits(t *testing.T) {
	_, h, s, pub := storySetup(t)
	rec := openStoryForTexture(t, h, s, "restate", types.CastPublishAuto)
	const fact = "The harbor authority reopened the east pier on Monday after repairs costing 40 million dollars."
	v2 := storyWrite(t, h, s, &rec, "restate-1", cited(fact))
	pub.next(t)

	const restated = " Reuters reports that the harbor authority reopened the east pier on Monday following repairs costing 40 million dollars."
	err := storyWriteErr(t, h, s, &rec, v2.RevisionID, "restate-2", cited(fact+restated))
	if err == nil || !strings.Contains(err.Error(), "only restate") || !strings.Contains(err.Error(), "{{cite ...}}") || !strings.Contains(err.Error(), "nothing committed") {
		t.Fatalf("S2: err = %v; want the restatement refusal with the merge directive", err)
	}
	if head := headOf(t, s, rec); head.RevisionID != v2.RevisionID {
		t.Fatalf("S5: a refused Write left revision %s", head.RevisionID)
	}
	// A new fact under the same outlet wrapper, with a new number, commits.
	v3 := storyWrite(t, h, s, &rec, "restate-3", cited(fact+" Reuters reports that ferries resume on Tuesday with 12 daily sailings."))
	if v := pub.next(t); v.RevisionID != v3.RevisionID {
		t.Fatalf("S2: published %+v; want the new-fact revision %s", v, v3.RevisionID)
	}
}

func TestMatureStoryRefusesGrowthAndAllowsCondensing(t *testing.T) {
	_, h, s, _ := storySetup(t)
	rec := openStoryForTexture(t, h, s, "mature", types.CastPublishAuto)
	seed := headOf(t, s, rec)
	v2 := storyWrite(t, h, s, &rec, "mature-1", cited(bulkParagraphs(45))) // ~2,000 words (45 x 42 plus the filler)
	if v2.RevisionID == seed.RevisionID {
		t.Fatal("fixture did not commit")
	}

	err := storyWriteErr(t, h, s, &rec, v2.RevisionID, "mature-2", cited(bulkParagraphs(45)+"\n\nThe mayor announced a new ferry timetable on Tuesday."))
	if err == nil || !strings.Contains(err.Error(), "condenses instead of growing") || !strings.Contains(err.Error(), `"succeeds"`) {
		t.Fatalf("S3: err = %v; want the condense-or-succeed refusal", err)
	}
	// Condensing the same story commits, even with a new sentence in it.
	v3 := storyWrite(t, h, s, &rec, "mature-3", cited(bulkParagraphs(20)+"\n\nThe mayor announced a new ferry timetable on Tuesday."))
	if v3.RevisionID == v2.RevisionID {
		t.Fatal("S3: the condensing revision did not commit")
	}
}

func TestRawCiteInAStoryIsRefusedAndTheV192LatexQuotePatternNowResolves(t *testing.T) {
	_, h, s, _ := storySetup(t)
	rec := openStoryForTexture(t, h, s, "rawcite", types.CastPublishAuto)
	seed := headOf(t, s, rec)

	// A code span of a token prints it: refused on a story.
	err := storyWriteErr(t, h, s, &rec, seed.RevisionID, "raw-1", cited("The harbor reopens Monday, as in `{{cite https://example.org/court}}`."))
	if err == nil || !strings.Contains(err.Error(), "unresolved citation token") {
		t.Fatalf("S4: err = %v; want the raw-cite refusal", err)
	}
	if head := headOf(t, s, rec); head.RevisionID != seed.RevisionID {
		t.Fatalf("S5: a refused Write left revision %s", head.RevisionID)
	}
	// The v192 pattern: ``quote'' ... {{cite}} ... ``quote''. The parser no
	// longer pairs the backticks, so the citation resolves and no token prints.
	v192 := "Critics called the harbor plan ``racist'' {{cite https://example.org/court \"the court ruled that the merger may proceed\"}}, and later ``unfair'' too."
	rev := storyWrite(t, h, s, &rec, "raw-2", cited(v192))
	if strings.Contains(rev.Content, "{{") {
		t.Fatalf("S4: the committed text still carries a raw token: %q", rev.Content)
	}
}

func TestRawCiteLiteralIsNotRefusedOnADocumentThatIsNoStory(t *testing.T) {
	h, s, rec := cellAuthorSetup(t, "raw-nonstory")
	head := headOf(t, s, rec)
	turn := turnBody(t, yaegikernel.TextureTurn{BaseRevisionID: head.RevisionID, Done: "notes the syntax", Write: &yaegikernel.TextureWrite{
		Edits: "@replace b2\nTo cite a source write `{{cite handle}}` in the text.", Why: "document the syntax",
	}})
	if _, err := h.CommitCellTextureAuthor(context.Background(), &rec, turn, "raw-nonstory-1"); err != nil {
		t.Fatalf("S4: a document that is no story was refused: %v", err)
	}
}
