package texturewrite

// The digested frame and the bloated-block feedback loop (docs/problems/
// autopaper-stories-accrete-without-bound-2026-12-19.md). Ways it can fail,
// written before the code:
//
//  F1 a digested block shows no word or sentence count, so the writer cannot
//     see where the mass sits;
//  F2 an oversized block (over 220 words) is not flagged, in the digest line
//     or in a notice at the head of the frame;
//  F3 the oversized blocks stay hidden while a small edited block is shown in
//     full, so each new sentence lands where the writer already is;
//  F4 the frame grows past its budget (an oversized block shown in full on top
//     of the edited ones), or differs between two renders of the same input;
//  F5 a document under the budget changes: it is shown whole, with no notice;
//  F6 the notice does not tell the writer to condense or hand off.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

// bloatedDoc is a story over the frame budget: a headline, 30 short
// paragraphs of filler, and two run-on paragraphs (about 600 and 330 words).
func bloatedDoc() (texturedoc.StructuredTextureDoc, []Block) {
	var nodes []texturedoc.Node
	nodes = append(nodes, heading("h1", 1, "Coalition forms"))
	for i := 0; i < 30; i++ {
		nodes = append(nodes, paragraph(fmt.Sprintf("short%d", i), paragraphOf(i*3, 2)+" "+strings.Repeat("padding words extend this block. ", 4)))
	}
	nodes = append(nodes, paragraph("huge", paragraphOf(200, 38))) // ~600 words
	nodes = append(nodes, paragraph("big", paragraphOf(300, 21)))  // ~330 words
	nodes = append(nodes, paragraph("tail", "The newest sentence the writer just added."))
	doc := baseDoc(nodes...)
	return doc, DocBlocks(doc)
}

func blockByID(blocks []Block, id string) Block {
	for _, b := range blocks {
		if b.ID == id {
			return b
		}
	}
	return Block{}
}

func TestDigestedFrameFlagsOversizedBlocksAndShowsSizes(t *testing.T) {
	_, blocks := bloatedDoc()
	huge, big, tail := blockByID(blocks, "huge"), blockByID(blocks, "big"), blockByID(blocks, "tail")
	total := 0
	for _, b := range blocks {
		total += len(b.Text)
	}
	if total <= FrameDocBudget {
		t.Fatalf("fixture is %d chars, under the %d budget", total, FrameDocBudget)
	}
	// The writer's last revision edited only the tail block: the old frame
	// showed the tail in full and the two run-ons as 80-character digests.
	frame := Frame{DocID: "d", RevisionID: "r", Blocks: blocks, Changed: map[string]bool{"tail": true}}.Render()

	// F2, F6: the notice names both oversized blocks, largest first, and says what to do.
	notice := "Oversized blocks, over 220 words, largest first: " + huge.Alias + " ("
	if !strings.Contains(frame, notice) || strings.Index(frame, huge.Alias+" (") > strings.Index(frame, big.Alias+" (") {
		t.Fatalf("F2: no oversized notice naming %s then %s:\n%s", huge.Alias, big.Alias, head(frame, 1500))
	}
	for _, want := range []string{"Condense these before adding to them", "combined citations", `"succeeds"`, "do not append another sentence"} {
		if !strings.Contains(frame, want) {
			t.Errorf("F6: notice lacks %q", want)
		}
	}
	// F3: the largest oversized blocks are in full, next to the edited tail.
	for _, b := range []Block{huge, big, tail} {
		if !strings.Contains(frame, b.Alias+" "+strings.SplitN(b.Text, "\n", 2)[0]) {
			t.Errorf("F3: %s is not shown in full", b.Alias)
		}
	}
	// F1: a digested block states its words and sentences.
	short := blockByID(blocks, "short3")
	var line string
	for _, l := range strings.Split(frame, "\n") {
		if strings.HasPrefix(l, short.Alias+" [") {
			line = l
		}
	}
	if !strings.Contains(line, "words,") || !strings.Contains(line, "sentences") || !strings.Contains(line, "chars") {
		t.Fatalf("F1: digest line of %s = %q", short.Alias, line)
	}
}

func head(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// The oversized block that does not fit stays digested and is flagged; the
// frame's document text stays within the budget (F4).
func TestDigestedFrameKeepsItsBudgetAndFlagsWhatDoesNotFit(t *testing.T) {
	var nodes []texturedoc.Node
	nodes = append(nodes, heading("h1", 1, "Coalition forms"))
	// Five 1,900-word blocks (about 11,400 characters each): only one fits whole.
	for i := 0; i < 5; i++ {
		nodes = append(nodes, paragraph(fmt.Sprintf("huge%d", i), paragraphOf(i*130, 120)))
	}
	blocks := DocBlocks(baseDoc(nodes...))
	f := Frame{DocID: "d", RevisionID: "r", Blocks: blocks, Changed: map[string]bool{"huge4": true}}
	frame := f.Render()
	inFull := 0
	for _, b := range blocks {
		if strings.Contains(frame, b.Alias+" "+b.Text) {
			inFull++
		}
	}
	if inFull > 1 {
		t.Fatalf("F4: %d oversized blocks in full, over the %d budget", inFull, FrameDocBudget)
	}
	if got := strings.Count(frame, "OVERSIZED"); got < 4 {
		t.Fatalf("F2: %d digest lines flagged OVERSIZED, want the digested blocks flagged:\n%s", got, head(frame, 2500))
	}
	if again := f.Render(); again != frame {
		t.Fatal("F4: two renders of one frame differ")
	}
}

func TestSmallDocumentFrameIsUnchangedByTheOversizedNotice(t *testing.T) {
	doc := baseDoc(heading("h1", 1, "Short"), paragraph("p1", paragraphOf(0, 20)), paragraph("p2", "Tail."))
	frame := Frame{DocID: "d", RevisionID: "r", Blocks: DocBlocks(doc)}.Render()
	if strings.Contains(frame, "Oversized") || strings.Contains(frame, "digested") || !strings.Contains(frame, "Document blocks (address them by alias in choir.Write):") {
		t.Fatalf("F5: a document under the budget changed:\n%s", head(frame, 600))
	}
}

// The number of recently edited blocks shown in full is bounded, so a revision
// that touched 40 blocks does not push the oversized blocks out of the frame.
func TestEditedBlocksShownInFullAreBounded(t *testing.T) {
	_, blocks := bloatedDoc()
	changed := map[string]bool{}
	for _, b := range blocks {
		if strings.HasPrefix(b.ID, "short") {
			changed[b.ID] = true
		}
	}
	frame := Frame{DocID: "d", RevisionID: "r", Blocks: blocks, Changed: changed}.Render()
	full := 0
	for _, b := range blocks {
		if strings.HasPrefix(b.ID, "short") && strings.Contains(frame, b.Alias+" "+b.Text) {
			full++
		}
	}
	if full != frameChangedFull {
		t.Fatalf("%d edited blocks in full, want the bound %d", full, frameChangedFull)
	}
	huge := blockByID(blocks, "huge")
	if !strings.Contains(frame, huge.Alias+" "+huge.Text) {
		t.Fatalf("the largest oversized block was pushed out by the edited blocks")
	}
}
