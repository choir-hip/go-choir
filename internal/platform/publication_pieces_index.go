package platform

// The paper's own archive, searched by BM25 (docs/problems/published-search-recall-2026-11-10.md,
// docs/design/autopaper-learning-materiality-2026-11-04.md section 8.6).
//
// The index is derived state: an in-memory inverted index over every
// published story and opinion piece, built from Store B and never written
// back. It stays current without a publish hook: each search first reads the
// publication rows newer than the newest one it has seen (one windowed query
// when nothing changed) and re-indexes those. A restart starts empty and
// rebuilds from the store, newest first, in the background
// (WarmPublishedPieceIndex); a search that arrives before the build is whole
// answers from what is indexed and says capped. No embeddings; no new durable
// store.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/captureterms"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	bm25K1 = 1.2
	bm25B  = 0.75
	// pieceTitleWeight counts a title word as this many body words.
	pieceTitleWeight = 3
	// pieceQueryMaxTerms bounds a query's distinct index terms (a CJK query
	// is unigrams and bigrams, so this is larger than the word count).
	pieceQueryMaxTerms = 32
)

// Variables so tests can shrink them. The slice budget bounds how long one
// search spends catching the index up; the warm budget bounds the boot build.
var (
	publishedPieceSliceBudget = 20 * time.Second
	publishedPieceWarmBudget  = 10 * time.Minute
)

// pieceDirtyMaxFails is how many failed loads a dirty entry survives. A
// transient fault (a blob read racing a write, a busy store) clears in one or
// two refreshes; a piece that fails this many in a row is unloadable, and
// retrying it on every search would cost store reads for nothing. A later
// update of its row indexes it again through the walk.
const pieceDirtyMaxFails = 3

type pieceDirty struct {
	row   frontPublicationRow
	fails int
}

type piecePosting struct {
	doc int32
	tf  uint16
}

type pieceDoc struct {
	id     string
	terms  []string
	length int32
	live   bool
	// updated is the publication row's update time when it was indexed.
	updated time.Time
}

// pieceIndex is the derived search state. refreshMu admits one refresher;
// mu guards the data.
type pieceIndex struct {
	refreshMu sync.Mutex
	mu        sync.RWMutex
	docs      []pieceDoc
	slot      map[string]int32
	postings  map[string][]piecePosting
	totalLen  int64
	live      int
	// watermark is the newest row update seen; cursor is where the backfill
	// stopped; complete is true once the walk reached the oldest row.
	watermark time.Time
	cursor    *frontCursor
	started   bool
	complete  bool
	// dirty holds rows whose load failed while they looked searchable; the
	// next refresh retries them.
	dirty map[string]*pieceDirty
	// gaveUp records the row version (its update time) of an entry the retry
	// gave up on, so the walk's overlap re-read of the same unchanged row does
	// not make it dirty again; a changed row is tried afresh.
	gaveUp map[string]time.Time
	// pending names publication rows whose metadata/content changed without
	// og_objects.updated_at (merge/unmerge and minor version updates), so the
	// updated_at watermark walk would not revisit them. invalidationSeq
	// versions each request so a newer write racing a refresh is not lost.
	invalidationSeq uint64
	pending         map[string]uint64
}

// invalidatePublishedPiece queues a publication row for a forced re-read on
// the next piece-index refresh, even when its updated_at did not change.
func (s *Service) invalidatePublishedPiece(canonicalID string) {
	if s == nil || strings.TrimSpace(canonicalID) == "" {
		return
	}
	ix := &s.pieces
	ix.mu.Lock()
	ix.invalidationSeq++
	if ix.pending == nil {
		ix.pending = map[string]uint64{}
	}
	ix.pending[canonicalID] = ix.invalidationSeq
	ix.mu.Unlock()
}

// pieceTokens is a text's index terms, repeats kept, with light plural
// folding on plain ASCII words so "harbors" finds "harbor". Other scripts
// are the capture term table's tokens (CJK unigrams and bigrams); accents
// are kept.
func pieceTokens(text string) []string {
	toks := captureterms.Tokens(text)
	for i, t := range toks {
		toks[i] = foldPlural(t)
	}
	return toks
}

func foldPlural(t string) string { return captureterms.PluralFold(t) }

func distinctQueryTerms(query string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range pieceTokens(query) {
		if seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
		if len(out) == pieceQueryMaxTerms {
			break
		}
	}
	return out
}

// pieceLoad is one publication read for indexing or for a hit.
type pieceLoad struct {
	meta    frontPublicationMeta
	kind    string
	title   string
	content string
	route   string
}

// loadPiece reads a publication's latest published version. ok is false for
// anything research does not search or cannot read.
func (s *Service) loadPiece(ctx context.Context, og *ObjectGraphStore, row frontPublicationRow) (pieceLoad, bool) {
	load, ok, _ := s.loadPublicationRow(ctx, og, row, true)
	return load, ok
}

// loadPublicPublication reads any active public publication's latest published
// version (including public owner-mode Textures). permanent is true when the
// row is deterministically non-public/ineligible (not a transient read error).
func (s *Service) loadPublicPublication(ctx context.Context, og *ObjectGraphStore, row frontPublicationRow) (pieceLoad, bool, bool) {
	return s.loadPublicationRow(ctx, og, row, false)
}

func (s *Service) loadPublicationRow(ctx context.Context, og *ObjectGraphStore, row frontPublicationRow, requirePieceKind bool) (pieceLoad, bool, bool) {
	var meta frontPublicationMeta
	if err := json.Unmarshal(row.Metadata, &meta); err != nil {
		return pieceLoad{}, false, true
	}
	if meta.State != "published" || strings.TrimSpace(meta.RoutePath) == "" {
		return pieceLoad{}, false, true
	}
	kind := s.pieceKind(meta)
	if requirePieceKind && kind == "" {
		return pieceLoad{}, false, true
	}
	if kind == "" {
		kind = "publication"
	}
	versions, err := publishedVersions(ctx, og, row.CanonicalID)
	if err != nil {
		return pieceLoad{}, false, false
	}
	if len(versions) == 0 {
		return pieceLoad{}, false, true
	}
	versionObj, err := og.GetObject(ctx, versions[len(versions)-1].CanonicalID)
	if err != nil {
		return pieceLoad{}, false, false
	}
	manifest, err := s.frontManifest(ctx, og, versionObj.CanonicalID)
	if err != nil {
		return pieceLoad{}, false, false
	}
	if !publicationAccessPolicyAllowsPublicRoute(manifest.AccessPolicy) {
		return pieceLoad{}, false, true
	}
	if manifest.StorageRef == "" {
		return pieceLoad{}, false, false
	}
	contentBytes, err := s.readBlob(manifest.StorageRef)
	if err != nil {
		return pieceLoad{}, false, false
	}
	return pieceLoad{
		meta:    meta,
		kind:    kind,
		title:   strings.TrimSpace(firstNonEmpty(meta.Title, manifest.Title)),
		content: string(contentBytes),
		route:   normalizePublicationRoutePath(meta.RoutePath),
	}, true, false
}

func (ix *pieceIndex) ensureInitLocked() {
	if ix.slot == nil {
		ix.slot = map[string]int32{}
		ix.postings = map[string][]piecePosting{}
	}
}

func (ix *pieceIndex) removeAndClear(id string) {
	ix.mu.Lock()
	ix.removeLocked(id)
	delete(ix.dirty, id)
	delete(ix.gaveUp, id)
	ix.mu.Unlock()
}

func (ix *pieceIndex) putAndClear(id, title, content string, updated time.Time) {
	ix.mu.Lock()
	ix.ensureInitLocked()
	ix.putLocked(id, title, content, updated)
	delete(ix.dirty, id)
	delete(ix.gaveUp, id)
	ix.mu.Unlock()
}

func (ix *pieceIndex) markDirty(row frontPublicationRow) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if at, ok := ix.gaveUp[row.CanonicalID]; ok && at.Equal(row.UpdatedAt) {
		return
	}
	delete(ix.gaveUp, row.CanonicalID)
	if ix.dirty == nil {
		ix.dirty = map[string]*pieceDirty{}
	}
	d := ix.dirty[row.CanonicalID]
	if d == nil {
		d = &pieceDirty{}
		ix.dirty[row.CanonicalID] = d
	}
	d.row = row
	d.fails++
	if d.fails >= pieceDirtyMaxFails {
		log.Printf("corpusd: published piece index: giving up on %s after %d failed loads", row.CanonicalID, d.fails)
		delete(ix.dirty, row.CanonicalID)
		if ix.gaveUp == nil {
			ix.gaveUp = map[string]time.Time{}
		}
		ix.gaveUp[row.CanonicalID] = row.UpdatedAt
	}
}

// removeLocked drops a document's postings. The caller holds mu.
func (ix *pieceIndex) removeLocked(id string) {
	slot, ok := ix.slot[id]
	if !ok {
		return
	}
	d := &ix.docs[slot]
	if !d.live {
		return
	}
	for _, term := range d.terms {
		list := ix.postings[term]
		for i := range list {
			if list[i].doc == slot {
				list[i] = list[len(list)-1]
				list = list[:len(list)-1]
				break
			}
		}
		if len(list) == 0 {
			delete(ix.postings, term)
		} else {
			ix.postings[term] = list
		}
	}
	ix.totalLen -= int64(d.length)
	ix.live--
	d.terms, d.live, d.length = nil, false, 0
}

// putLocked indexes a document, replacing any earlier version of it.
func (ix *pieceIndex) putLocked(id, title, content string, updated time.Time) {
	ix.removeLocked(id)
	counts := map[string]int{}
	length := 0
	for _, t := range pieceTokens(content) {
		counts[t]++
		length++
	}
	for _, t := range pieceTokens(title) {
		counts[t] += pieceTitleWeight
		length += pieceTitleWeight
	}
	slot, ok := ix.slot[id]
	if !ok {
		slot = int32(len(ix.docs))
		ix.docs = append(ix.docs, pieceDoc{id: id})
		ix.slot[id] = slot
	}
	terms := make([]string, 0, len(counts))
	for term, n := range counts {
		if n > 65535 {
			n = 65535
		}
		ix.postings[term] = append(ix.postings[term], piecePosting{doc: slot, tf: uint16(n)})
		terms = append(terms, term)
	}
	ix.docs[slot] = pieceDoc{id: id, terms: terms, length: int32(length), live: true, updated: updated}
	ix.totalLen += int64(length)
	ix.live++
}

// refreshPieceIndex catches the index up: the rows newer than the watermark,
// then, until the walk is complete, more of the backlog, within budget.
// With wait false, a refresh already running (the boot build) is not waited
// for: the caller answers from what is indexed.
func (s *Service) refreshPieceIndex(ctx context.Context, budget time.Duration, wait bool) (complete bool, err error) {
	ix := &s.pieces
	if wait {
		ix.refreshMu.Lock()
	} else if !ix.refreshMu.TryLock() {
		ix.mu.RLock()
		defer ix.mu.RUnlock()
		return ix.complete, nil
	}
	defer ix.refreshMu.Unlock()
	og := s.ogStore()
	if og == nil {
		return false, nil
	}
	ix.mu.Lock()
	if ix.slot == nil {
		ix.slot = map[string]int32{}
		ix.postings = map[string][]piecePosting{}
	}
	started, watermark, cursor, done := ix.started, ix.watermark, ix.cursor, ix.complete
	ix.mu.Unlock()
	deadline := time.Now().Add(budget)
	ix.mu.RLock()
	retry := make([]frontPublicationRow, 0, len(ix.dirty))
	seenRetry := make(map[string]bool, len(ix.dirty))
	for _, d := range ix.dirty {
		retry = append(retry, d.row)
		seenRetry[d.row.CanonicalID] = true
	}
	ix.mu.RUnlock()
	s.otherPublicPieces.mu.RLock()
	for _, d := range s.otherPublicPieces.dirty {
		if !seenRetry[d.row.CanonicalID] {
			retry = append(retry, d.row)
			seenRetry[d.row.CanonicalID] = true
		}
	}
	s.otherPublicPieces.mu.RUnlock()
	for _, row := range retry {
		if ctx.Err() != nil || time.Now().After(deadline) {
			break
		}
		// A publication the store no longer has, or has tombstoned, is not
		// retried.
		if obj, err := og.GetObject(ctx, row.CanonicalID); err != nil || obj.Tombstone {
			if ctx.Err() != nil {
				break
			}
			ix.mu.Lock()
			ix.removeLocked(row.CanonicalID)
			delete(ix.dirty, row.CanonicalID)
			ix.mu.Unlock()
			s.otherPublicPieces.removeAndClear(row.CanonicalID)
			continue
		}
		s.indexPieceRow(ctx, og, row)
	}

	// Re-read rows invalidated without an updated_at change (minor updates,
	// merge/unmerge). A newer invalidation that lands while this refresh is
	// reading stays queued for the next one.
	ix.mu.Lock()
	type pendingPiece struct {
		id  string
		seq uint64
	}
	pendingNow := make([]pendingPiece, 0, len(ix.pending))
	for id, seq := range ix.pending {
		pendingNow = append(pendingNow, pendingPiece{id: id, seq: seq})
	}
	ix.mu.Unlock()
	for _, p := range pendingNow {
		if ctx.Err() != nil || time.Now().After(deadline) {
			break
		}
		obj, err := og.GetObject(ctx, p.id)
		if err != nil {
			if errors.Is(err, objectgraph.ErrNotFound) {
				ix.mu.Lock()
				ix.removeLocked(p.id)
				delete(ix.dirty, p.id)
				delete(ix.gaveUp, p.id)
				if ix.pending[p.id] == p.seq {
					delete(ix.pending, p.id)
				}
				ix.mu.Unlock()
				s.otherPublicPieces.removeAndClear(p.id)
			}
			continue
		}
		if obj.Tombstone {
			ix.mu.Lock()
			ix.removeLocked(p.id)
			delete(ix.dirty, p.id)
			delete(ix.gaveUp, p.id)
			if ix.pending[p.id] == p.seq {
				delete(ix.pending, p.id)
			}
			ix.mu.Unlock()
			s.otherPublicPieces.removeAndClear(p.id)
			continue
		}
		s.indexPieceRow(ctx, og, frontPublicationRow{
			CanonicalID: p.id,
			Metadata:    obj.Metadata,
			UpdatedAt:   obj.UpdatedAt.UTC(),
		})
		ix.mu.Lock()
		if ix.pending[p.id] == p.seq {
			delete(ix.pending, p.id)
		}
		ix.mu.Unlock()
	}

	// walk reads windows after the cursor and indexes each row, until the
	// archive ends, a row is older than stopBefore, or the budget is spent.
	walk := func(after *frontCursor, stopBefore time.Time, record bool) (*frontCursor, bool, time.Time, error) {
		batch := publishedPieceBatch
		if batch < 1 {
			batch = 1
		}
		var newest time.Time
		for {
			if ctx.Err() != nil {
				return after, false, newest, ctx.Err()
			}
			rows, err := s.frontPublicationBatch(ctx, after, batch)
			if err != nil {
				return after, false, newest, err
			}
			reached := false
			for _, row := range rows {
				if !stopBefore.IsZero() && row.UpdatedAt.Before(stopBefore) {
					reached = true
					break
				}
				if newest.IsZero() {
					newest = row.UpdatedAt
				}
				s.indexPieceRow(ctx, og, row)
			}
			if reached || len(rows) < batch {
				return after, true, newest, nil
			}
			last := rows[len(rows)-1]
			after = frontCursorAt(last)
			if record {
				ix.mu.Lock()
				ix.cursor = after
				ix.mu.Unlock()
			}
			if time.Now().After(deadline) {
				return after, false, newest, nil
			}
		}
	}

	if !started {
		ix.mu.Lock()
		ix.started = true
		ix.mu.Unlock()
		next, finished, newest, err := walk(nil, time.Time{}, true)
		ix.mu.Lock()
		ix.watermark, ix.cursor, ix.complete = newest, next, finished && err == nil
		complete = ix.complete
		ix.mu.Unlock()
		return complete, err
	}
	if _, finished, newest, err := walk(nil, watermark, false); err != nil {
		return done, err
	} else if finished && newest.After(watermark) {
		ix.mu.Lock()
		ix.watermark = newest
		ix.mu.Unlock()
	}
	if done {
		return true, nil
	}
	next, finished, _, err := walk(cursor, time.Time{}, true)
	ix.mu.Lock()
	ix.cursor, ix.complete = next, finished && err == nil
	complete = ix.complete
	ix.mu.Unlock()
	return complete, err
}

// looksSearchable reports whether a row's metadata says a searchable piece,
// so a failed load of it is transient and not a withdrawal.
func (s *Service) looksSearchable(row frontPublicationRow) bool {
	var meta frontPublicationMeta
	if json.Unmarshal(row.Metadata, &meta) != nil {
		return false
	}
	return meta.State == "published" && strings.TrimSpace(meta.RoutePath) != "" && s.pieceKind(meta) != ""
}

func (s *Service) looksPublicPublication(row frontPublicationRow) bool {
	var meta frontPublicationMeta
	if json.Unmarshal(row.Metadata, &meta) != nil {
		return false
	}
	return meta.State == "published" && strings.TrimSpace(meta.RoutePath) != ""
}

func (s *Service) indexPieceRow(ctx context.Context, og *ObjectGraphStore, row frontPublicationRow) {
	load, ok := s.loadPiece(ctx, og, row)
	ix := &s.pieces
	if ok {
		ix.putAndClear(row.CanonicalID, load.title, load.content, row.UpdatedAt)
		s.otherPublicPieces.removeAndClear(row.CanonicalID)
		return
	}
	if s.looksSearchable(row) {
		// A published piece that could not be read: keep what is indexed
		// and retry on the next refresh.
		ix.markDirty(row)
		return
	}
	// Not a searchable piece now (withdrawn, or an owner-mode / other public
	// publication). Remove from s.pieces first without nesting mutexes.
	ix.mu.Lock()
	ix.removeLocked(row.CanonicalID)
	delete(ix.dirty, row.CanonicalID)
	ix.mu.Unlock()

	if pubLoad, pubOK, permanent := s.loadPublicPublication(ctx, og, row); pubOK {
		s.otherPublicPieces.putAndClear(row.CanonicalID, pubLoad.title, pubLoad.content, row.UpdatedAt)
		return
	} else if !permanent && s.looksPublicPublication(row) {
		s.otherPublicPieces.markDirty(row)
		return
	}
	s.otherPublicPieces.removeAndClear(row.CanonicalID)
}

// WarmPublishedPieceIndex builds the index from the store, in the
// background at boot, within publishedPieceWarmBudget.
func (s *Service) WarmPublishedPieceIndex(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	start := time.Now()
	complete, err := s.refreshPieceIndex(ctx, publishedPieceWarmBudget, true)
	s.pieces.mu.RLock()
	n := s.pieces.live
	s.pieces.mu.RUnlock()
	log.Printf("corpusd: published piece index warm: pieces=%d complete=%v ms=%d err=%v", n, complete, time.Since(start).Milliseconds(), err)
}

type pieceCandidate struct {
	id      string
	score   float64
	slot    int32
	updated time.Time
}

// rank scores every live document that holds at least one query term and
// returns the best n, strongest first; ties go to the later slot (a newer
// indexing). Partial matches count: a document missing a word loses only that
// word's score.
func (ix *pieceIndex) rank(terms []string, n int) (best []pieceCandidate, idf map[string]float64) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	idf = map[string]float64{}
	if ix.live == 0 {
		return nil, idf
	}
	avg := float64(ix.totalLen) / float64(ix.live)
	if avg < 1 {
		avg = 1
	}
	scores := map[int32]float64{}
	for _, term := range terms {
		list := ix.postings[term]
		if len(list) == 0 {
			continue
		}
		df := float64(len(list))
		w := math.Log(1 + (float64(ix.live)-df+0.5)/(df+0.5))
		idf[term] = w
		for _, p := range list {
			tf := float64(p.tf)
			dl := float64(ix.docs[p.doc].length)
			scores[p.doc] += w * tf * (bm25K1 + 1) / (tf + bm25K1*(1-bm25B+bm25B*dl/avg))
		}
	}
	best = make([]pieceCandidate, 0, len(scores))
	for slot, sc := range scores {
		best = append(best, pieceCandidate{id: ix.docs[slot].id, score: sc, slot: slot})
	}
	sort.Slice(best, func(i, j int) bool {
		if best[i].score != best[j].score {
			return best[i].score > best[j].score
		}
		return best[i].slot > best[j].slot
	})
	if len(best) > n {
		best = best[:n]
	}
	return best, idf
}

// recent lists the n newest live pieces by the publication's updated time
// (slot order is the order the index first saw them, which is not time order).
func (ix *pieceIndex) recent(n int) []pieceCandidate {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	var out []pieceCandidate
	for slot := range ix.docs {
		if ix.docs[slot].live {
			out = append(out, pieceCandidate{id: ix.docs[slot].id, score: 1, slot: int32(slot), updated: ix.docs[slot].updated})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := ix.docs[out[i].slot].updated, ix.docs[out[j].slot].updated
		if !a.Equal(b) {
			return a.After(b)
		}
		return out[i].id > out[j].id
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}
