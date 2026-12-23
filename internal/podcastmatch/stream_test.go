package podcastmatch

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// The matcher ranks one transcript at a time and merges. Failure: the merged
// hits differ from a ranking of all the windows at once, in members or order.
func TestRankingOneTranscriptAtATimeIsRankingThemAll(t *testing.T) {
	lines := []string{
		"A passenger ferry called the Marlin hit a pier in Tessaly Bay this morning.",
		"The coast guard says the Harborveiw vessel lost steering during its crossing.", // misheard
		"Gardeners expect a good apple season this year.",
		"Rescue boats reached the ferry within minutes of the collision.",
		"Forty people on the ferry were hurt in Tessaly Bay.",
	}
	var all []Window
	var each [][]Window
	for e := 0; e < 8; e++ {
		var segs []Segment
		for i := 0; i < 12; i++ {
			segs = append(segs, Segment{Start: float64(i) * 80, End: float64(i)*80 + 75,
				// Filler of a length of its own: no two windows tie.
				Text: lines[(i*(e+1)+e/3)%len(lines)] + strings.Repeat(" weather", e*13+i)})
		}
		wins := Windows(fmt.Sprint(e%6, "-", e), segs)
		all = append(all, wins...)
		each = append(each, wins)
	}
	q := Query{ID: "s", Text: "Harborview ferry Marlin strikes pier in Tessaly Bay. The vessel lost steering."}
	c := newCorpus(all)
	for _, topK := range []int{1, 3, 12, 100} {
		want, err := c.rankOne(context.Background(), q, topK)
		if err != nil {
			t.Fatal(err)
		}
		var got []Hit
		for _, wins := range each {
			var hits []Hit
			for i := range wins {
				if h, ok := c.hit(q.ID, queryTerms(q.Text), &wins[i]); ok {
					hits = append(hits, h)
				}
			}
			got = best(append(got, best(hits, topK)...), topK)
		}
		if len(want) == 0 || len(got) != len(want) {
			t.Fatalf("topK %d: %d hits, want %d", topK, len(got), len(want))
		}
		for i := range want {
			if got[i].Window.Key != want[i].Window.Key || got[i].Window.First != want[i].Window.First {
				t.Fatalf("topK %d hit %d: %+v, want %+v", topK, i, got[i].Window, want[i].Window)
			}
		}
	}
}
