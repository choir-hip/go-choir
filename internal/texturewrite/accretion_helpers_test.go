package texturewrite

import (
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

func textBlocks(kind, text string) []texturedoc.TextBlock {
	return []texturedoc.TextBlock{{Type: kind, Text: text}}
}

// vocab gives distinct invented content words so unrelated filler sentences
// never overlap by accident.
var vocab = strings.Fields(`amber basalt cobalt dolmen ember fjord garnet harbor indigo juniper kelp lantern marble nectar obsidian pewter quartz russet saffron tundra umber velvet willow xenon yarrow zephyr
	acorn bramble cinder dune estuary fern glacier heron isthmus jetty kiln lagoon meadow nettle orchard prairie quarry ridge spruce thicket upland vale wharf`)

// sentenceN is a distinct 12-word sentence for the n-th fact.
func sentenceN(n int) string {
	w := func(k int) string { return vocab[(n*7+k*3)%len(vocab)] }
	return fmt.Sprintf("The %s %s council approved the %s %s plan for district %d after the %s %s review.", w(0), w(1), w(2), w(3), n+100, w(4), w(5))
}

// paragraphOf joins n distinct sentences (about 14 words each).
func paragraphOf(start, n int) string {
	var s []string
	for i := 0; i < n; i++ {
		s = append(s, sentenceN(start+i))
	}
	return strings.Join(s, " ")
}

func story(headline string, paragraphs ...string) []texturedoc.TextBlock {
	out := []texturedoc.TextBlock{{Type: "heading", Text: headline}}
	for _, p := range paragraphs {
		out = append(out, texturedoc.TextBlock{Type: "paragraph", Text: p})
	}
	return out
}
