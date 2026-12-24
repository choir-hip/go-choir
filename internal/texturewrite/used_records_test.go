package texturewrite

import (
	"context"
	"slices"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

// Which frame records a Write's newly cited sources came from. Failure list,
// written before the code:
//
//	U1 a handle citation credits nothing (or the record the frame lists is lost);
//	U2 a capture id or URL written instead of a handle credits nothing;
//	U3 a source the base document already cited is credited;
//	U4 a refused Write credits something;
//	U5 two records that brought the same source are not both credited;
//	U6 a record whose source the Write did not cite is credited.

const usedQuote = `"the court ruled that the merger may proceed"`

func usedCaptures() *fakeCaptures {
	caps := newFakeCaptures()
	court := caps.captures["https://example.org/court"]
	caps.captures["cap-court"] = court
	caps.captures["https://example.org/court#top"] = court
	caps.captures["https://example.org/other"] = Capture{Doc: "cap-other", Version: "v1", URL: "https://example.org/other",
		Blocks: []quotematch.Block{{ID: "o1", Text: "Unrelated words here."}}}
	return caps
}

func usedFrame() map[string]Source {
	return Handles(RecordsFrom([]RecordInput{
		{Seq: 1, RecordID: "rep-court", Body: `{"summary":"a","sources":[{"source_id":"s1","target":{"uri":"https://example.org/court","capture_id":"cap-court"}}]}`},
		{Seq: 2, RecordID: "rep-other", Body: `{"summary":"b","sources":[{"source_id":"s1","target":{"uri":"https://example.org/other","capture_id":"cap-other"}}]}`},
		{Seq: 3, RecordID: "rep-court-url", Body: `{"summary":"c","sources":[{"source_id":"s1","target":{"uri":"https://EXAMPLE.org/court/"}}]}`},
	}))
}

func usedWrite(t *testing.T, base texturedoc.StructuredTextureDoc, entities []texturedoc.SourceEntity, script string) ([]string, error) {
	t.Helper()
	res, err := Apply(context.Background(), Input{OwnerID: "owner", DocID: "doc", Seed: "rev-1", Base: base, Entities: entities,
		Script: script, Handles: usedFrame(), Resolver: usedCaptures()})
	return res.UsedRecords, err
}

func TestWriteReportsTheRecordsItsNewCitationsCameFrom(t *testing.T) {
	plain := baseDoc(paragraph("p1", "Opening line."))
	for name, c := range map[string]struct {
		token string
		want  []string
	}{
		"handle":     {"r1.c1", []string{"rep-court", "rep-court-url"}},
		"capture id": {"cap-court", []string{"rep-court"}},
		"url":        {"https://example.org/court", []string{"rep-court", "rep-court-url"}},
		"other":      {"https://example.org/other", []string{"rep-other"}},
	} {
		quote := usedQuote
		if name == "other" {
			quote = `"unrelated words here"`
		}
		got, err := usedWrite(t, plain, nil, "@insert end\nA claim {{cite "+c.token+" "+quote+"}}.")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: used records = %v, want %v", name, got, c.want)
		}
	}
}

func TestWriteDoesNotCreditASourceTheBaseAlreadyCited(t *testing.T) {
	base, entities := citedBase(t)
	for name, script := range map[string]string{
		"kept":                "@insert end\nAnother line.",
		"same quote again":    "@insert end\nAgain {{cite cap-court " + usedQuote + "}}.",
		"new quote by handle": "@insert end\nMore {{cite r1.c1 \"the appeal was filed on Monday\"}}.",
		"new quote by url":    "@insert end\nMore {{cite https://example.org/court \"the appeal was filed on Monday\"}}.",
	} {
		got, err := usedWrite(t, base, entities, script)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(got) != 0 {
			t.Errorf("%s: used records = %v, want none", name, got)
		}
	}
}

func TestRefusedWriteCreditsNothing(t *testing.T) {
	got, err := usedWrite(t, baseDoc(paragraph("p1", "Opening line.")), nil, "@insert end\nA {{cite r1.c1 "+usedQuote+"}}.\n\nB {{cite r2.c1 \"not there\"}}.")
	if err == nil || len(got) != 0 {
		t.Fatalf("refused Write: used %v, err %v", got, err)
	}
}
