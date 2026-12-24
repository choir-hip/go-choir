package runtimeprompts

import (
	"strings"
	"testing"
)

// The research overlay's worked cell is graph first. The policy it
// demonstrates (the objective, graph first, the stop rule, adds:/missing:)
// is stated once in the role prompt (promptstore defaults/research.yaml and
// TestResearchPromptSearchesForWhatTheRunLacks), which every research run and
// research child receives (research_children.go researchChildSystemPrompt
// calls systemPromptForRun). Failure list, written before the edit: the
// overlay still teaches read-first refusals and SearchFresh; its worked cell
// searches the web first; the Report is not told to name what it adds and
// what the corpus lacked.
func TestResearchOverlayStatesTheObjectiveAndIsGraphFirst(t *testing.T) {
	overlay := RLMResearchOverlay()
	flat := strings.Join(strings.Fields(overlay), " ")
	for _, want := range []string{
		"Worked cell (graph, then the web for what is missing",
		"report now only if two independent outlets among them support the claim",
		"outlets read without error:",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("research overlay lacks %q", want)
		}
	}
	for _, absent := range []string{"SearchFresh", "A search is not sent while you hold pages", "next round of searches", "Search, read and send an interim packet in one cell", "choir.Search(query, true)", "Your job is to build on and use the paper's corpus", "The graph is the better first source", "Your objective is met when you have read a page from a second independent outlet"} {
		if strings.Contains(flat, absent) {
			t.Errorf("research overlay still says %q", absent)
		}
	}
	// The worked cell reads the graph before it searches the web, and by capture id.
	cell := overlay[strings.Index(overlay, "```go"):]
	graph, web := strings.Index(cell, "choir.SearchWireCorpus("), strings.Index(cell, "choir.SearchAll(")
	if graph < 0 || web < 0 || graph > web {
		t.Errorf("the worked cell must search the graph (at %d) before the web (at %d)", graph, web)
	}
	if !strings.Contains(cell, "choir.ReadCapture(c.CaptureID, 0, 0)") {
		t.Error("the worked cell reads the graph's pages by capture id")
	}
	if n := strings.Count(overlay, "choir.SearchAll("); n != 1 {
		t.Errorf("the worked cell sends one wording to one SearchAll call (found %d calls)", n)
	}
}
