package store

import (
	"sort"
	"strings"
	"time"
)

// textureRetireCensusSparedMax hard-bounds the number of distinct spare-reason
// entries kept in the in-memory B2 drain census.
const textureRetireCensusSparedMax = 64

// TextureSourceSetRetireSparedCount is one fixed-vocabulary spare reason and
// its count from the last completed K23-B2 drain.
type TextureSourceSetRetireSparedCount struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// TextureSourceSetRetireDrain is the bounded aggregate summary of the last
// completed or stopped K23-B2 Texture source-set retirement drain.
// It holds only fixed-vocabulary enums, timestamps, and aggregate counts —
// never raw errors, canonical IDs, document IDs, or row text.
type TextureSourceSetRetireDrain struct {
	StartedAt  time.Time                           `json:"started_at"`
	FinishedAt time.Time                           `json:"finished_at"`
	Stopped    string                              `json:"stopped"`
	Passes     int                                 `json:"passes"`
	Ops        int                                 `json:"ops"`
	Scanned    int                                 `json:"scanned"`
	Retired    int                                 `json:"retired"`
	Spared     []TextureSourceSetRetireSparedCount `json:"spared"`
}

// TextureSourceSetRetireCensus is the in-memory observability view of K23-B2
// Texture source-set retirement drains since boot or the last Reopen.
// Before any drain completes, Wakes is 0 and LastDrain is nil (omitted in
// JSON), distinguishing "no drain completed yet" from a completed drain that
// retired zero revisions.
type TextureSourceSetRetireCensus struct {
	Wakes     int64                        `json:"wakes"`
	LastDrain *TextureSourceSetRetireDrain `json:"last_drain,omitempty"`
}

var allowedTextureRetireStopReasons = map[string]bool{
	"end":                true,
	"barren":             true,
	"cap":                true,
	"not_ready":          true,
	"canceled":           true,
	"no_tape":            true,
	"keys_not_validated": true,
	"null_doc_key":       true,
	"error":              true,
}

func sanitizeTextureRetireStopReason(raw string) string {
	if allowedTextureRetireStopReasons[raw] {
		return raw
	}
	return "error"
}

var allowedTextureRetireStaticSpares = map[textureRetireSpareReason]bool{
	textureRetireSpareKeysNotValidated: true,
	textureRetireSpareNullDocKey:       true,
	textureRetireSpareDocTooLarge:      true,
	textureRetireSpareRevisionUnusable: true,
	textureRetireSpareRevisionMetadata: true,
	textureRetireSpareMarker:           true,
	textureRetireSpareNoRefs:           true,
	textureRetireSpareRefsUnreadable:   true,
	textureRetireSpareRunIDs:           true,
	textureRetireSpareProjection:       true,
	textureRetireSpareRefCount:         true,
	textureRetireSpareRefIdentity:      true,
	textureRetireSpareRefOuter:         true,
	textureRetireSpareEntityCount:      true,
	textureRetireSpareEntityUnreadable: true,
	textureRetireSpareEntityOuter:      true,
	textureRetireSpareReplayIDs:        true,
	textureRetireSpareReplayBody:       true,
	textureRetireSpareReplayEntities:   true,
}

var allowedTextureRetireFieldSuffixes = func() map[string]bool {
	m := map[string]bool{
		"other":                 true,
		"metadata":              true,
		"metadata_undecodable":  true,
		"created_at":            true,
		"created_at_subsecond":  true,
		"content_hash":          true,
		"display_mode":          true,
		"citation_state":        true,
		"body_node":             true,
		"identity":              true,
		"revision":              true,
		"entity":                true,
		"version":               true,
		"body":                  true,
	}
	for _, k := range textureRetireMetadataKeys {
		m["metadata_"+k] = true
	}
	return m
}()

func sanitizeTextureRetireSpareReason(raw textureRetireSpareReason) string {
	if allowedTextureRetireStaticSpares[raw] {
		return string(raw)
	}
	s := string(raw)
	if rest, ok := strings.CutPrefix(s, string(textureRetireSpareRefFieldPrefix)); ok && allowedTextureRetireFieldSuffixes[rest] {
		return s
	}
	if rest, ok := strings.CutPrefix(s, string(textureRetireSpareEntityFieldPrefix)); ok && allowedTextureRetireFieldSuffixes[rest] {
		return s
	}
	return "other"
}

func boundedTextureRetireSpared(spared map[textureRetireSpareReason]int) []TextureSourceSetRetireSparedCount {
	if len(spared) == 0 {
		return []TextureSourceSetRetireSparedCount{}
	}
	folded := make(map[string]int, min(len(spared), textureRetireCensusSparedMax))
	for raw, n := range spared {
		if n <= 0 {
			continue
		}
		folded[sanitizeTextureRetireSpareReason(raw)] += n
	}
	if len(folded) == 0 {
		return []TextureSourceSetRetireSparedCount{}
	}
	out := make([]TextureSourceSetRetireSparedCount, 0, len(folded))
	for reason, count := range folded {
		out = append(out, TextureSourceSetRetireSparedCount{Reason: reason, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Reason < out[j].Reason
	})
	if len(out) > textureRetireCensusSparedMax {
		overflow := 0
		for _, item := range out[textureRetireCensusSparedMax-1:] {
			overflow += item.Count
		}
		out = out[:textureRetireCensusSparedMax-1]
		// Merge overflow into existing "other" slot if already kept, else append.
		merged := false
		for i := range out {
			if out[i].Reason == "other" {
				out[i].Count += overflow
				merged = true
				break
			}
		}
		if !merged {
			out = append(out, TextureSourceSetRetireSparedCount{Reason: "other", Count: overflow})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Count != out[j].Count {
				return out[i].Count > out[j].Count
			}
			return out[i].Reason < out[j].Reason
		})
	}
	return out
}

func (st *textureSourceSetRetireState) currentGen() uint64 {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.censusGen
}

func (st *textureSourceSetRetireState) recordDrain(gen uint64, startedAt, finishedAt time.Time, stopped string, passes, ops, scanned, retired int, spared map[textureRetireSpareReason]int) {
	startedAt = startedAt.UTC()
	finishedAt = finishedAt.UTC()
	if finishedAt.Before(startedAt) {
		finishedAt = startedAt
	}
	drain := &TextureSourceSetRetireDrain{
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
		Stopped:    sanitizeTextureRetireStopReason(stopped),
		Passes:     passes,
		Ops:        ops,
		Scanned:    scanned,
		Retired:    retired,
		Spared:     boundedTextureRetireSpared(spared),
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.censusGen != gen {
		return
	}
	st.wakes++
	st.lastDrain = drain
}

func (st *textureSourceSetRetireState) censusSnapshot() *TextureSourceSetRetireCensus {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := &TextureSourceSetRetireCensus{
		Wakes: st.wakes,
	}
	if st.lastDrain != nil {
		cp := *st.lastDrain
		cp.Spared = append([]TextureSourceSetRetireSparedCount{}, st.lastDrain.Spared...)
		out.LastDrain = &cp
	}
	return out
}

func (st *textureSourceSetRetireState) resetCensusForReopen() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.censusGen++
	st.wakes = 0
	st.lastDrain = nil
}

// TextureSourceSetRetireCensus returns a defensive copy of the last completed
// K23-B2 Texture source-set retirement drain summary held in memory.
// It runs zero SQL, is safe on a closed store, and returns nil only on a nil
// *Store receiver. Before any drain completes (or after Reopen), Wakes is 0
// and LastDrain is nil.
func (s *Store) TextureSourceSetRetireCensus() *TextureSourceSetRetireCensus {
	if s == nil {
		return nil
	}
	return s.textureSourceSetRetire.censusSnapshot()
}
