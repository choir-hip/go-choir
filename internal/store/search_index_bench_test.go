package store

import (
	"strconv"
	"strings"
	"testing"
)

var searchTermBenchSink any

// BenchmarkSearchTermIndexMemory measures tokenizing and storing one story
// head's term counts, the per-story entry the corpus search keeps in memory.
// The text carries a broad vocabulary (distinct terms), like a published
// story, so the stored index's per-term footprint is what is measured.
func BenchmarkSearchTermIndexMemory(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 400; i++ {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString("term")
		sb.WriteString(strconv.Itoa(i))
	}
	text := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		terms, length := searchTermCounts(text)
		if length == 0 {
			b.Fatal("empty term counts")
		}
		searchTermBenchSink = terms
	}
}
