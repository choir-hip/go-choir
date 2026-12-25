package store

import (
	"reflect"
	"testing"
)

// The packed search-term index must answer a lookup exactly as the old
// map[string]int did for every term, including absent terms and terms that
// share a prefix, and report the same weighted length.
func TestSearchTermIndexMatchesTermCounts(t *testing.T) {
	text := "Harbor harbors protest! The PROTEST ended; protests, curfew. 42 tests test testing"
	tokens, _ := searchTermCounts(text)
	want := map[string]int{}
	for _, tok := range searchTokens(text) {
		want[tok]++
	}
	if got := len(tokens.terms); got != len(want) {
		t.Fatalf("distinct terms = %d, want %d", got, len(want))
	}
	for term, count := range want {
		if got := tokens.count(term); got != count {
			t.Errorf("count(%q) = %d, want %d", term, got, count)
		}
	}
	for _, absent := range []string{"", "harbo", "harborx", "protestx", "curfe", "zzz", "42x"} {
		if got := tokens.count(absent); got != 0 {
			t.Errorf("count(%q) = %d, want 0", absent, got)
		}
	}
	sum := 0
	for _, c := range want {
		sum += c
	}
	if got := tokens.weightedLength(1); got != sum {
		t.Errorf("weightedLength(1) = %d, want %d", got, sum)
	}
	if got := tokens.weightedLength(3); got != sum*3 {
		t.Errorf("weightedLength(3) = %d, want %d", got, sum*3)
	}
	empty, length := searchTermCounts("")
	if length != 0 || len(empty.terms) != 0 || empty.count("anything") != 0 {
		t.Fatalf("empty text index = %+v, length %d", empty, length)
	}
	// A term repeated with different case folds into one entry.
	one, _ := searchTermCounts("Harbor harbor HARBOR")
	if !reflect.DeepEqual([]searchTerm{{end: uint32(len("harbor")), count: 3}}, one.terms) {
		t.Fatalf("folded terms = %+v", one.terms)
	}
}
