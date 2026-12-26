package store

import (
	"context"
	"encoding/binary"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// The corpus story search's index (docs/problems/research-more-slow-and-hidden-2026-10-21.md
// E1). Each document's head text is tokenized once per head revision and
// kept here; a search walks the current document list, reads only heads it
// has not seen, and ranks by BM25 with title terms weighted up. Revision
// ids name immutable content within one store, so a head change is a cache
// miss. The cache is derived, rebuilt from the store after a restart, and
// holds no authority; Reopen resets it because an adopted database can reuse a
// document and revision id with different text, which would otherwise rank and
// label the new head with the old terms while snippets came from the new
// database.
//
// An entry keeps the head's lede and its term counts, never its text: a
// search reads a head's text again only for the winning content matches'
// snippets (the boot+49m Paper held every story body here, 2026-12-26).

const (
	searchBM25K1        = 1.2
	searchBM25B         = 0.75
	searchTitleWeight   = 3
	searchHeadReadPool  = 4
	searchSnippetRadius = 100
)

type searchIndex struct {
	mu      sync.Mutex
	entries map[string]*searchEntry // by doc id
	// headReads counts head revisions read to fill the cache.
	headReads atomic.Uint64
	// snippetReads counts head revisions read again for a snippet.
	snippetReads atomic.Uint64
}

// searchTermBlock is how many terms share one restart offset in a
// searchTermIndex: a lookup binary-searches the restarts and then reads at
// most this many terms.
const searchTermBlock = 16

// searchTermIndex stores a head's distinct terms, sorted, as one byte stream:
// for each term its length (uvarint), its bytes and its count (uvarint), with
// the offset of every searchTermBlock'th term kept for binary search. It holds
// no map buckets, no per-term struct and no part of the head text: about 2.25
// bytes a term past the term's own bytes (the {end, count} table it replaces
// took 8).
type searchTermIndex struct {
	data     string
	restarts []uint32
}

// uvarintString decodes the uvarint at s[off:] and returns the offset past it.
func uvarintString(s string, off int) (uint64, int) {
	var v uint64
	for shift := 0; ; shift += 7 {
		b := s[off]
		off++
		if b < 0x80 {
			return v | uint64(b)<<shift, off
		}
		v |= uint64(b&0x7f) << shift
	}
}

// entry decodes the term at byte offset off and returns the next offset.
func (x searchTermIndex) entry(off int) (term string, count int, next int) {
	n, off := uvarintString(x.data, off)
	term = x.data[off : off+int(n)]
	c, off := uvarintString(x.data, off+int(n))
	return term, int(c), off
}

func (x searchTermIndex) count(term string) int {
	// The first block whose first term sorts after term; term is in the one
	// before it, or nowhere.
	i := sort.Search(len(x.restarts), func(i int) bool {
		first, _, _ := x.entry(int(x.restarts[i]))
		return first > term
	})
	if i == 0 {
		return 0
	}
	off := int(x.restarts[i-1])
	for n := 0; n < searchTermBlock && off < len(x.data); n++ {
		t, c, next := x.entry(off)
		if t >= term {
			if t == term {
				return c
			}
			return 0
		}
		off = next
	}
	return 0
}

// distinct is the number of distinct terms.
func (x searchTermIndex) distinct() int {
	n := 0
	for off := 0; off < len(x.data); n++ {
		_, _, off = x.entry(off)
	}
	return n
}

func (x searchTermIndex) weightedLength(weight int) int {
	n := 0
	for off := 0; off < len(x.data); {
		var c int
		_, c, off = x.entry(off)
		n += c * weight
	}
	return n
}

type searchEntry struct {
	revisionID string
	// version is the revision's VersionNumber (the story library's
	// summaries read it here too).
	version int
	terms   searchTermIndex
	length  int
	// lede is StoryLede of the head, for the story library's summaries.
	lede string
}

// newSearchEntry indexes one head. It keeps no reference to content.
func newSearchEntry(revisionID string, version int, content string) *searchEntry {
	terms, length := searchTermCounts(content)
	// StoryLede can return a substring of content, which would keep all of
	// it alive.
	return &searchEntry{revisionID: revisionID, version: version, terms: terms, length: length, lede: strings.Clone(StoryLede(content))}
}

// reset drops every entry (Reopen adopts another database). Entries are read
// and written under mu, so the map is cleared under it too.
func (x *searchIndex) reset() {
	x.mu.Lock()
	x.entries = nil
	x.mu.Unlock()
}

func (x *searchIndex) get(docID string) *searchEntry {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.entries[docID]
}

func (x *searchIndex) put(docID string, e *searchEntry) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.entries == nil {
		x.entries = map[string]*searchEntry{}
	}
	x.entries[docID] = e
}

// prune drops entries for documents the store no longer lists.
func (x *searchIndex) prune(listed map[string]bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for id := range x.entries {
		if !listed[id] {
			delete(x.entries, id)
		}
	}
}

// searchTokens lowercases and splits on anything that is not a letter or a
// digit, and folds a plural "s" so "protests" finds "protest".
func searchTokens(text string) []string {
	fields := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := fields[:0]
	for _, f := range fields {
		if len(f) > 3 && strings.HasSuffix(f, "s") && !strings.HasSuffix(f, "ss") {
			f = f[:len(f)-1]
		}
		out = append(out, f)
	}
	return out
}

func searchTermCounts(text string) (searchTermIndex, int) {
	tokens := searchTokens(text)
	sort.Strings(tokens)
	// A packed stream, not a map: the map's buckets were 230 MB in use on the
	// live Paper (2026-12-25 heap profile), and only query terms are ever
	// looked up. A first pass sizes the stream exactly.
	distinct, size := 0, 0
	for i := 0; i < len(tokens); {
		j := i + 1
		for j < len(tokens) && tokens[j] == tokens[i] {
			j++
		}
		distinct++
		size += uvarintLen(len(tokens[i])) + len(tokens[i]) + uvarintLen(j-i)
		i = j
	}
	var packed strings.Builder
	packed.Grow(size)
	restarts := make([]uint32, 0, (distinct+searchTermBlock-1)/searchTermBlock)
	var scratch [binary.MaxVarintLen64]byte
	for i, k := 0, 0; i < len(tokens); k++ {
		j := i + 1
		for j < len(tokens) && tokens[j] == tokens[i] {
			j++
		}
		if k%searchTermBlock == 0 {
			restarts = append(restarts, uint32(packed.Len()))
		}
		packed.Write(scratch[:binary.PutUvarint(scratch[:], uint64(len(tokens[i])))])
		packed.WriteString(tokens[i])
		packed.Write(scratch[:binary.PutUvarint(scratch[:], uint64(j-i))])
		i = j
	}
	return searchTermIndex{data: packed.String(), restarts: restarts}, len(tokens)
}

// uvarintLen is the encoded length of v as a uvarint.
func uvarintLen(v int) int {
	n := 1
	for u := uint64(v); u >= 0x80; u >>= 7 {
		n++
	}
	return n
}

func searchTermCount(terms searchTermIndex, term string) int {
	return terms.count(term)
}

// searchEntries returns each listed document's entry, reading the heads the
// cache has not seen (a few at a time), and drops entries for documents no
// longer listed: docs must be the whole corpus. A head that cannot be read
// leaves the document searchable by title only and is retried next time.
func (s *Store) searchEntries(ctx context.Context, docs []types.Document) []*searchEntry {
	entries := s.headEntries(ctx, docs)
	listed := make(map[string]bool, len(docs))
	for _, doc := range docs {
		listed[doc.DocID] = true
	}
	s.searchIdx.prune(listed)
	return entries
}

// headEntries returns each document's head entry, reading the heads the cache
// has not seen a few at a time; nil where a head cannot be read. It drops
// nothing, so it serves any subset of the corpus.
func (s *Store) headEntries(ctx context.Context, docs []types.Document) []*searchEntry {
	entries := make([]*searchEntry, len(docs))
	var missing []int
	for i, doc := range docs {
		if doc.CurrentRevisionID == "" {
			continue
		}
		if e := s.searchIdx.get(doc.DocID); e != nil && e.revisionID == doc.CurrentRevisionID {
			entries[i] = e
			continue
		}
		missing = append(missing, i)
	}
	if len(missing) > 0 {
		work := make(chan int)
		var wg sync.WaitGroup
		for w := 0; w < searchHeadReadPool && w < len(missing); w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				// The pool is the store filling its own index: a caller that
				// declared a reader keeps it (research's search reads as research).
				ctx := objectgraph.WithReaderIfAbsent(ctx, objectgraph.WriterStore)
				for i := range work {
					doc := docs[i]
					rev, err := s.searchHeadRevision(ctx, doc)
					s.searchIdx.headReads.Add(1)
					if err != nil {
						continue
					}
					e := newSearchEntry(doc.CurrentRevisionID, rev.VersionNumber, rev.Content)
					s.searchIdx.put(doc.DocID, e)
					entries[i] = e
				}
			}()
		}
		for _, i := range missing {
			if ctx.Err() != nil {
				break
			}
			work <- i
		}
		close(work)
		wg.Wait()
	}
	return entries
}

// rankDocuments scores docs against the query with BM25 over title and head
// text (title terms count searchTitleWeight times) and returns the best limit,
// ties newest first. A document sharing no query term is never returned.
// headContent reads an entry's head text for a snippet; it is called only for
// the returned content matches.
func rankDocuments(query string, docs []types.Document, entries []*searchEntry, limit int, headContent func(types.Document) (string, bool)) []SearchResult {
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
	titles := make([]searchTermIndex, len(docs))
	lengths := make([]float64, len(docs))
	total := 0.0
	df := make(map[string]int, len(terms))
	for i, doc := range docs {
		titles[i], _ = searchTermCounts(doc.Title)
		n := titles[i].weightedLength(searchTitleWeight)
		if e := entries[i]; e != nil {
			n += e.length
		}
		lengths[i] = float64(n)
		total += float64(n)
		for _, t := range terms {
			if count := searchTermCount(titles[i], t); count > 0 {
				df[t]++
			} else if entries[i] != nil && searchTermCount(entries[i].terms, t) > 0 {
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
			titleCount := searchTermCount(titles[i], t)
			tf := float64(titleCount * searchTitleWeight)
			if titleCount > 0 {
				inTitle = true
			}
			if entries[i] != nil {
				tf += float64(searchTermCount(entries[i].terms, t))
			}
			if tf == 0 {
				continue
			}
			idf := math.Log(1 + (n-float64(df[t])+0.5)/(float64(df[t])+0.5))
			score += idf * tf * (searchBM25K1 + 1) / (tf + searchBM25K1*(1-searchBM25B+searchBM25B*lengths[i]/avg))
		}
		if score > 0 {
			hits = append(hits, scored{i: i, score: score, inTitle: inTitle})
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
	results := make([]SearchResult, 0, len(hits))
	for _, h := range hits {
		doc := docs[h.i]
		r := SearchResult{DocID: doc.DocID, Title: doc.Title, OwnerID: doc.OwnerID, UpdatedAt: doc.UpdatedAt, MatchSource: "content"}
		if h.inTitle {
			r.MatchSource = "title"
		} else if entries[h.i] != nil {
			if content, ok := headContent(doc); ok {
				// Cloned so a result does not keep the whole head alive.
				r.Snippet = strings.Clone(searchSnippet(content, terms))
			}
		}
		results = append(results, r)
	}
	return results
}

// searchSnippetContent reads a document's head text for a snippet, as the
// index's own fill reads it. An unreadable head gives no snippet.
func (s *Store) searchSnippetContent(ctx context.Context, doc types.Document) (string, bool) {
	s.searchIdx.snippetReads.Add(1)
	rev, err := s.searchHeadRevision(objectgraph.WithReaderIfAbsent(ctx, objectgraph.WriterStore), doc)
	if err != nil {
		return "", false
	}
	return rev.Content, true
}

// searchSnippet is about 200 bytes of content around the first query term.
func searchSnippet(content string, terms []string) string {
	lower := strings.ToLower(content)
	at := -1
	for _, t := range terms {
		if i := strings.Index(lower, t); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	start := 0
	if at > searchSnippetRadius {
		start = at - searchSnippetRadius
	}
	end := start + 2*searchSnippetRadius
	if end > len(content) {
		end = len(content)
	}
	return strings.ToValidUTF8(content[start:end], "")
}

// WarmSearchIndex reads every listed document's head into the search cache,
// so the first corpus search after a boot does not pay for the whole corpus.
// It returns how many documents it saw and how many heads it read.
func (s *Store) WarmSearchIndex(ctx context.Context) (docs int, reads uint64, err error) {
	listed, err := s.searchableTextureDocuments(ctx, "")
	if err != nil {
		return 0, 0, err
	}
	before := s.searchIdx.headReads.Load()
	s.searchEntries(ctx, listed)
	s.warmStoryKinds(ctx, listed)
	return len(listed), s.searchIdx.headReads.Load() - before, ctx.Err()
}

// StoryLibraryIDF returns the inverse document frequency of a word over the
// owner's story library, from the search index's head term counts, for the
// entity extraction's rarity (docs/problems/related-stories-no-entity-layer-
// 2026-10-26.md, slice c0 §1): ln((N+1)/(df+1)) + 1, so a word in every
// story weighs about 1 and a word in none weighs most. A word is looked up
// as the index tokenizes it. An empty library gives nil (rarity unknown).
// The function memoizes and is for one goroutine.
func (s *Store) StoryLibraryIDF(ctx context.Context, ownerID string) (func(string) float64, error) {
	docs, err := s.searchableTextureDocuments(ctx, strings.TrimSpace(ownerID))
	if err != nil {
		return nil, err
	}
	var live []*searchEntry
	for _, e := range s.headEntries(ctx, docs) {
		if e != nil {
			live = append(live, e)
		}
	}
	if len(live) == 0 {
		return nil, nil
	}
	n := float64(len(live))
	memo := map[string]float64{}
	return func(word string) float64 {
		toks := searchTokens(word)
		if len(toks) == 0 {
			return 1
		}
		term := toks[0]
		if v, ok := memo[term]; ok {
			return v
		}
		df := 0
		for _, e := range live {
			if searchTermCount(e.terms, term) > 0 {
				df++
			}
		}
		v := math.Log((n+1)/(float64(df)+1)) + 1
		memo[term] = v
		return v
	}, nil
}
