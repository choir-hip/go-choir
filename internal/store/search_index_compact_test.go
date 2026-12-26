package store

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Boot+49m Paper heap (2026-12-26): the search index's per-term table
// (58.59 MB flat) and packed term strings (30.54 MB) were 8% of all live heap,
// and every entry also kept its whole head body resident. The entry now keeps
// the lede, the terms are one varint stream, and a snippet's body is read only
// for the winning content hits. Ways that can fail, written before the code:
//
//	S1 count(term) differs from a map of term counts: absent terms, prefixes,
//	   terms at block edges, terms and counts past one varint byte;
//	S2 weightedLength differs from sum(count)*weight;
//	S3 the stored lede differs from StoryLede(content), or is a substring of
//	   the body that keeps the whole body alive;
//	S4 an entry still holds the head body;
//	S5 a content-matched hit's snippet differs from the snippet of the body it
//	   had in memory (multibyte boundaries included);
//	S6 a snippet body is read for a title hit or for a hit past the limit;
//	S7 a snippet read counts as a cache fill, or re-fills the cache;
//	S8 a head unreadable at snippet time drops the hit instead of leaving the
//	   snippet empty;
//	S9 concurrent searches over a shared cache race or disagree;
//	S10 ranking (scores, order, match source) differs from the map-based BM25;
//	S11 Reopen onto another database reuses a doc id and revision id with
//	   different text: cached terms or lede from the old database must not
//	   rank or label the new database's head while snippets come from it.

// compactCorpusWords is a vocabulary with shared prefixes, plurals, non-ASCII
// letters and long words.
var compactCorpusWords = func() []string {
	words := []string{"harbor", "harbour", "harbors", "harb", "storm", "stormy", "storms", "Protest", "protests", "curfew",
		"union", "unions", "café", "cafés", "naïve", "Zürich", "東京", "news", "new", "a", "an", "42", "2026",
		strings.Repeat("longword", 20), strings.Repeat("z", 130)}
	for i := 0; i < 900; i++ {
		words = append(words, fmt.Sprintf("term%d", i*7))
	}
	return words
}()

func compactRandomText(rng *rand.Rand, words int) string {
	var b strings.Builder
	for i := 0; i < words; i++ {
		if i > 0 {
			switch rng.Intn(12) {
			case 0:
				b.WriteString(". ")
			case 1:
				b.WriteString("\n\n")
			case 2:
				b.WriteString(", ")
			default:
				b.WriteByte(' ')
			}
		}
		// Zipf-ish: a few words repeat very often, most rarely.
		idx := rng.Intn(len(compactCorpusWords))
		if rng.Intn(3) == 0 {
			idx = rng.Intn(20)
		}
		b.WriteString(compactCorpusWords[idx])
	}
	return b.String()
}

func referenceTermCounts(text string) map[string]int {
	want := map[string]int{}
	for _, tok := range searchTokens(text) {
		want[tok]++
	}
	return want
}

// S1, S2.
func TestSearchTermIndexParityWithMapCounts(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	texts := []string{"", " ", "one", "Harbor harbor HARBOR", strings.Repeat("same ", 70000), strings.Repeat("x ", 127) + strings.Repeat("y ", 128) + strings.Repeat("z", 200)}
	for _, n := range []int{1, 2, 15, 16, 17, 31, 32, 33, 48, 200, 3000} {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "w%04d ", i)
		}
		texts = append(texts, b.String())
	}
	for i := 0; i < 60; i++ {
		texts = append(texts, compactRandomText(rng, rng.Intn(1500)))
	}
	for ti, text := range texts {
		idx, length := searchTermCounts(text)
		want := referenceTermCounts(text)
		if length != len(searchTokens(text)) {
			t.Fatalf("text %d: length %d, want %d", ti, length, len(searchTokens(text)))
		}
		if got := idx.distinct(); got != len(want) {
			t.Fatalf("text %d: distinct %d, want %d", ti, got, len(want))
		}
		sum := 0
		for term, count := range want {
			sum += count
			if got := idx.count(term); got != count {
				t.Fatalf("text %d: count(%.40q) = %d, want %d", ti, term, got, count)
			}
			// Neighbours of a present term: prefix, extension, successor.
			for _, probe := range []string{term + "a", term + "\x00", term[:len(term)-1], "!" + term} {
				if got := idx.count(probe); got != want[probe] {
					t.Fatalf("text %d: count(%.40q) = %d, want %d", ti, probe, got, want[probe])
				}
			}
		}
		for _, probe := range []string{"", "\x00", "~~~~", "\U0010ffff", "w9999"} {
			if got := idx.count(probe); got != want[probe] {
				t.Fatalf("text %d: count(%q) = %d, want %d", ti, probe, got, want[probe])
			}
		}
		for _, weight := range []int{0, 1, searchTitleWeight} {
			if got := idx.weightedLength(weight); got != sum*weight {
				t.Fatalf("text %d: weightedLength(%d) = %d, want %d", ti, weight, got, sum*weight)
			}
		}
	}
}

// referenceRank is rankDocuments as it was with each entry holding its body
// and the terms as maps: the oracle for S5, S6 and S10.
func referenceRank(query string, docs []types.Document, bodies []string, limit int) []SearchResult {
	seen := map[string]bool{}
	var terms []string
	for _, t := range searchTokens(query) {
		if !seen[t] {
			seen[t] = true
			terms = append(terms, t)
		}
	}
	if len(terms) == 0 || len(docs) == 0 {
		return nil
	}
	type scored struct {
		i       int
		score   float64
		inTitle bool
	}
	titles := make([]map[string]int, len(docs))
	content := make([]map[string]int, len(docs))
	lengths := make([]float64, len(docs))
	total := 0.0
	df := map[string]int{}
	for i, doc := range docs {
		titles[i] = referenceTermCounts(doc.Title)
		content[i] = referenceTermCounts(bodies[i])
		n := len(searchTokens(doc.Title))*searchTitleWeight + len(searchTokens(bodies[i]))
		lengths[i] = float64(n)
		total += float64(n)
		for _, t := range terms {
			if titles[i][t] > 0 || content[i][t] > 0 {
				df[t]++
			}
		}
	}
	avg := total / float64(len(docs))
	if avg == 0 {
		avg = 1
	}
	n := float64(len(docs))
	var hits []scored
	for i := range docs {
		score, inTitle := 0.0, false
		for _, t := range terms {
			tc := titles[i][t]
			tf := float64(tc*searchTitleWeight + content[i][t])
			if tc > 0 {
				inTitle = true
			}
			if tf == 0 {
				continue
			}
			idf := math.Log(1 + (n-float64(df[t])+0.5)/(float64(df[t])+0.5))
			score += idf * tf * (searchBM25K1 + 1) / (tf + searchBM25K1*(1-searchBM25B+searchBM25B*lengths[i]/avg))
		}
		if score > 0 {
			hits = append(hits, scored{i, score, inTitle})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool {
		if hits[a].score != hits[b].score {
			return hits[a].score > hits[b].score
		}
		da, db := docs[hits[a].i], docs[hits[b].i]
		if !da.UpdatedAt.Equal(db.UpdatedAt) {
			return da.UpdatedAt.After(db.UpdatedAt)
		}
		return da.DocID < db.DocID
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]SearchResult, 0, len(hits))
	for _, h := range hits {
		doc := docs[h.i]
		r := SearchResult{DocID: doc.DocID, Title: doc.Title, OwnerID: doc.OwnerID, UpdatedAt: doc.UpdatedAt, MatchSource: "content"}
		if h.inTitle {
			r.MatchSource = "title"
		} else {
			r.Snippet = searchSnippet(bodies[h.i], terms)
		}
		out = append(out, r)
	}
	return out
}

// S5, S6, S10: through the real store, queries over a random corpus give the
// oracle's results, and each search reads exactly one body per content hit
// within the limit.
func TestSearchDocumentsParityWithBodyHoldingRanker(t *testing.T) {
	s := textureTestStore(t)
	ctx := context.Background()
	rng := rand.New(rand.NewSource(5))
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	bodies := map[string]string{}
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("p%02d", i)
		body := "# Head " + id + "\n\n" + compactRandomText(rng, 30+rng.Intn(400))
		title := compactRandomText(rng, 1+rng.Intn(5))
		searchFixtureDoc(t, s, "owner", id, title, body, base.Add(time.Duration(i)*time.Minute))
		bodies[id] = body
	}
	queries := []string{"harbor", "harbour storms curfew", "café 東京", "term7 term14 term6293", "unions protest news naïve",
		strings.Repeat("z", 130), "nothingmatches", "2026 42 an", "Zürich longword", "term700"}
	for _, q := range queries {
		for _, limit := range []int{1, 3, 10, 100} {
			docs, err := s.searchableTextureDocuments(ctx, "owner")
			if err != nil {
				t.Fatal(err)
			}
			ordered := make([]string, len(docs))
			for i, d := range docs {
				ordered[i] = bodies[d.DocID]
			}
			want := referenceRank(q, docs, ordered, limit)
			before := s.searchIdx.snippetReads.Load()
			got, err := s.SearchDocuments(ctx, q, "owner", limit)
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
				t.Fatalf("q=%q limit=%d:\n got %+v\nwant %+v", q, limit, got, want)
			}
			contentHits := 0
			for _, r := range want {
				if r.MatchSource == "content" {
					contentHits++
				}
			}
			if reads := s.searchIdx.snippetReads.Load() - before; reads != uint64(contentHits) {
				t.Fatalf("q=%q limit=%d: %d body reads for %d content hits", q, limit, reads, contentHits)
			}
		}
	}
	// S7: the corpus was read once; snippet reads are not cache fills.
	if reads := s.searchIdx.headReads.Load(); reads != 40 {
		t.Fatalf("head reads = %d, want 40", reads)
	}
}

// S3, S4: the entry keeps the lede and no part of the body.
func TestSearchEntryKeepsLedeNotBody(t *testing.T) {
	s := textureTestStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	long := strings.Repeat("filler words in the body of this story ", 400)
	bodies := map[string]string{
		"plain":     "# Title\n\nOnesinglefield\n\n" + long,
		"wrapped":   "# Title\n\nThe harbor closed after a storm.\n\n" + long,
		"crlf":      "# Title\r\n\r\nCarriage lede here\r\n\r\n" + long,
		"truncated": strings.Repeat("é long lede ", 200) + "\n\n" + long,
		"headings":  "# One\n\n## Two",
		"empty":     "",
	}
	i := 0
	for id, body := range bodies {
		searchFixtureDoc(t, s, "owner", id, "t", body, base.Add(time.Duration(i)*time.Minute))
		i++
	}
	docs, err := s.searchableTextureDocuments(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	entries := s.headEntries(ctx, docs)
	for i, doc := range docs {
		e := entries[i]
		if e == nil {
			t.Fatalf("%s: no entry", doc.DocID)
		}
		want := StoryLede(bodies[doc.DocID])
		if e.lede != want {
			t.Fatalf("%s: lede %q, want %q", doc.DocID, e.lede, want)
		}
		sum := s.StorySummariesOf(ctx, []types.Document{doc})[0]
		if sum.Lede != want {
			t.Fatalf("%s: summary lede %q, want %q", doc.DocID, sum.Lede, want)
		}
		if len(e.lede) == 0 {
			continue
		}
		// A lede that aliases the stored body would keep all of it alive.
		if stored, err := s.searchHeadRevision(ctx, doc); err == nil {
			start := uintptr(unsafe.Pointer(unsafe.StringData(stored.Content)))
			at := uintptr(unsafe.Pointer(unsafe.StringData(e.lede)))
			if at >= start && at < start+uintptr(len(stored.Content)) {
				t.Fatalf("%s: lede aliases the body", doc.DocID)
			}
		}
	}
}

// The lede must be cloned at index time: StoryLede returns a substring of its
// argument for a one-field paragraph, which would keep the whole body alive.
func TestSearchEntryLedeIsDetachedFromTheBody(t *testing.T) {
	body := "# h\n\nOnesinglefield\n\n" + strings.Repeat("body ", 1000)
	e := newSearchEntry("rev", 1, body)
	start := uintptr(unsafe.Pointer(unsafe.StringData(body)))
	at := uintptr(unsafe.Pointer(unsafe.StringData(e.lede)))
	if e.lede != "Onesinglefield" || (at >= start && at < start+uintptr(len(body))) {
		t.Fatalf("lede %q aliases the body: %v", e.lede, at >= start && at < start+uintptr(len(body)))
	}
}

// S8: a head that stops being readable after indexing keeps its hit, with no
// snippet.
func TestSearchSnippetForAnUnreadableHeadKeepsTheHit(t *testing.T) {
	s := textureTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	searchFixtureDoc(t, s, "owner", "gone", "Quiet", "A harbor story body.", at)
	if got, err := s.SearchDocuments(ctx, "harbor", "owner", 5); err != nil || len(got) != 1 || got[0].Snippet == "" {
		t.Fatalf("before = %+v, %v", got, err)
	}
	obj, err := s.ogGetByIdentityKey(ctx, ogKindTexRev, "owner", "", "rev-gone-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ogStore.DeleteObject(ctx, obj.CanonicalID); err != nil {
		t.Fatal(err)
	}
	got, err := s.SearchDocuments(ctx, "harbor", "owner", 5)
	if err != nil || len(got) != 1 || got[0].Snippet != "" || got[0].MatchSource != "content" {
		t.Fatalf("after delete = %+v, %v; want the hit without a snippet", got, err)
	}
}

// S9 (run with -race).
func TestSearchDocumentsConcurrentContentHits(t *testing.T) {
	s := textureTestStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for i := 0; i < 12; i++ {
		searchFixtureDoc(t, s, "owner", fmt.Sprintf("c%02d", i), "Report", fmt.Sprintf("The harbor number %d closed. %s", i, strings.Repeat("more ", i)), base.Add(time.Duration(i)*time.Minute))
	}
	var wg sync.WaitGroup
	outs := make([]string, 8)
	for i := range outs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, err := s.SearchDocuments(ctx, "harbor closed", "owner", 5)
			if err != nil {
				t.Error(err)
			}
			outs[i] = fmt.Sprintf("%+v", r)
		}(i)
	}
	wg.Wait()
	for _, o := range outs[1:] {
		if o != outs[0] {
			t.Fatalf("concurrent searches disagree:\n%s\n%s", outs[0], o)
		}
	}
}

// S11: a restore or base install swaps the state file under the Store and can
// reuse a doc id and revision id with different text.
func TestSearchIndexResetsOnReopenOntoAnotherFile(t *testing.T) {
	s := textureTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	searchFixtureDoc(t, s, "owner", "shared", "Same Title", "# Same Title\n\nHarbor lede from the first database.", at)
	if got, err := s.SearchDocuments(ctx, "harbor", "owner", 5); err != nil || len(got) != 1 || got[0].DocID != "shared" || !strings.Contains(got[0].Snippet, "Harbor") {
		t.Fatalf("first database search = %+v, %v", got, err)
	}
	beforeHead := s.searchIdx.headReads.Load()

	// The adopted database has the same doc id ("shared") and revision id
	// ("rev-shared-1") with different text.
	otherPath := filepath.Join(t.TempDir(), "runtime.db")
	other, err := Open(otherPath)
	if err != nil {
		t.Fatal(err)
	}
	searchFixtureDoc(t, other, "owner", "shared", "Same Title", "# Same Title\n\nCurfew lede in the adopted database.", at)
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Reopen(otherPath); err != nil {
		t.Fatal(err)
	}

	if got, err := s.SearchDocuments(ctx, "harbor", "owner", 5); err != nil || len(got) != 0 {
		t.Fatalf("after reopen, stale old-database term matched: %+v, %v", got, err)
	}
	got, err := s.SearchDocuments(ctx, "curfew", "owner", 5)
	if err != nil || len(got) != 1 || got[0].DocID != "shared" || got[0].MatchSource != "content" ||
		!strings.Contains(got[0].Snippet, "Curfew") || strings.Contains(got[0].Snippet, "Harbor") {
		t.Fatalf("after reopen, adopted-database search = %+v, %v", got, err)
	}
	if reads := s.searchIdx.headReads.Load() - beforeHead; reads == 0 {
		t.Fatal("the adopted database's head was not read again after Reopen")
	}
	docs, err := s.searchableTextureDocuments(ctx, "owner")
	if err != nil || len(docs) != 1 || docs[0].DocID != "shared" {
		t.Fatalf("adopted documents = %+v, %v", docs, err)
	}
	if sum := s.StorySummariesOf(ctx, docs)[0]; !strings.Contains(sum.Lede, "Curfew") || strings.Contains(sum.Lede, "Harbor") {
		t.Fatalf("after reopen, story summary lede = %q", sum.Lede)
	}
}

// legacySearchEntry is the entry as it was: {end, count} per term over a packed
// string, and the whole head body. The memory benchmark compares against it.
type legacySearchTerm struct{ end, count uint32 }

type legacySearchEntry struct {
	revisionID string
	version    int
	data       string
	terms      []legacySearchTerm
	length     int
	content    string
}

func newLegacySearchEntry(rev string, version int, content string) *legacySearchEntry {
	tokens := searchTokens(content)
	sort.Strings(tokens)
	distinct, size := 0, 0
	for i, t := range tokens {
		if i == 0 || t != tokens[i-1] {
			distinct++
			size += len(t)
		}
	}
	var packed strings.Builder
	packed.Grow(size)
	terms := make([]legacySearchTerm, 0, distinct)
	for i, t := range tokens {
		if i > 0 && t == tokens[i-1] {
			terms[len(terms)-1].count++
			continue
		}
		packed.WriteString(t)
		terms = append(terms, legacySearchTerm{uint32(packed.Len()), 1})
	}
	return &legacySearchEntry{revisionID: rev, version: version, data: packed.String(), terms: terms, length: len(tokens), content: content}
}

var searchEntryBenchSink any

func benchStoryBody(rng *rand.Rand, i int) string {
	return fmt.Sprintf("# Story %d\n\nThe %d lede paragraph says what happened today.\n\n", i, i) + compactRandomText(rng, 700)
}

func heapAfterGC() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// BenchmarkSearchIndexLiveHeap5000 reports the live heap 5,000 indexed story
// heads of about 5 KiB keep, old entry against new.
func BenchmarkSearchIndexLiveHeap5000(b *testing.B) {
	const docs = 5000
	for _, shape := range []struct {
		name  string
		build func(i int, body string) any
	}{
		{"before", func(i int, body string) any { return newLegacySearchEntry("rev", i, body) }},
		{"before-without-body", func(i int, body string) any {
			e := newLegacySearchEntry("rev", i, body)
			e.content = ""
			return e
		}},
		{"after", func(i int, body string) any { return newSearchEntry("rev", i, body) }},
	} {
		b.Run(shape.name, func(b *testing.B) {
			var total uint64
			for n := 0; n < b.N; n++ {
				rng := rand.New(rand.NewSource(3))
				entries := make([]any, docs)
				base := heapAfterGC()
				for i := range entries {
					// The body is built per doc, as a revision read hands it over.
					entries[i] = shape.build(i, benchStoryBody(rng, i))
				}
				total += heapAfterGC() - base
				searchEntryBenchSink = entries
				runtime.KeepAlive(entries)
				searchEntryBenchSink = nil
			}
			b.ReportMetric(float64(total)/float64(b.N)/1e6, "live-MB/5000docs")
		})
	}
}

// BenchmarkSearchTermLookup measures one count() over a story-sized index.
func BenchmarkSearchTermLookup(b *testing.B) {
	idx, _ := searchTermCounts(benchStoryBody(rand.New(rand.NewSource(3)), 1))
	probes := []string{"harbor", "term700", "absentterm", "zzzz", "curfew", "a"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		searchEntryBenchSink = idx.count(probes[i%len(probes)])
	}
}
