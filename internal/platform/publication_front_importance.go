package platform

// Model-judged importance on the Autopaper front list. A host timer
// (cmd/front-importance) asks Jev how important each front story is and
// writes the scores to a JSON file; corpusd only reads that file, so it
// gains no model access. Attaching is best effort: a missing, unreadable,
// corrupt or stale file attaches nothing and the front list is exactly
// what it was without scores.
//
// Sections are questions (docs/design/sections-as-questions-2026-11-10.md):
// the file carries the section list (ids, labels, thresholds, question
// hashes) and each row's P(yes) per question. corpusd applies the
// thresholds here, at load, so a threshold change re-sorts without Jev.

import (
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/frontoverlay"
	"github.com/yusefmosiah/go-choir/internal/sectionlist"
)

// frontManifestOnlyHeader asks corpusd's internal front route for each story's
// current version manifest values without the scores-file overlay. The host
// front-importance scorer sends it so its input cannot read back the cache it
// writes (internal/frontimportance.fetchFront). Public and other internal
// readers keep the overlay contract.
const frontManifestOnlyHeader = "X-Choir-Front-Manifest-Only"

// frontImportanceMaxAge is how old the scores file may be before it is
// ignored: the timer rewrites it every ten minutes, so a day-old file means
// the scorer is not running.
const frontImportanceMaxAge = frontoverlay.MaxAge

// frontImportanceFile and frontImportanceRow alias the shared parser types so
// the platform read path and editorial replay apply one scores-file schema.
type frontImportanceFile = frontoverlay.File
type frontImportanceRow = frontoverlay.Row

// frontImportanceCache holds the parsed scores file, reparsed only when its
// modification time or size changes.
type frontImportanceCache struct {
	mu      sync.Mutex
	path    string
	modTime time.Time
	size    int64
	scores  map[string]frontImportanceRow
	list    *sectionlist.Published
}

// frontNowTime is the explicit clock the front scores overlay and its keyset
// anchoring use. Production leaves frontClock nil (time.Now); tests pin one
// clock to compare the production read path with editorial replay at the same
// head and explicit witness clock.
func (s *Service) frontNowTime() time.Time {
	if s != nil && s.frontClock != nil {
		return s.frontClock().UTC()
	}
	return time.Now()
}

// SetFrontImportancePath names the scores file the front list reads; empty
// turns scores off.
func (s *Service) SetFrontImportancePath(path string) {
	if s == nil {
		return
	}
	c := &s.frontImportance
	c.mu.Lock()
	defer c.mu.Unlock()
	c.path = strings.TrimSpace(path)
	c.modTime, c.size, c.scores, c.list = time.Time{}, 0, nil, nil
}

// load returns the current scores, or nil when there are none to use.
func (c *frontImportanceCache) load(now time.Time) map[string]frontImportanceRow {
	scores, _ := c.loadWithList(now)
	return scores
}

// sectionList returns the current section list, or nil when the file has
// none (or there is no usable file).
func (c *frontImportanceCache) sectionList(now time.Time) *sectionlist.Published {
	_, list := c.loadWithList(now)
	return list
}

// loadWithList returns the current scores and the section list they answer.
func (c *frontImportanceCache) loadWithList(now time.Time) (map[string]frontImportanceRow, *sectionlist.Published) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.path == "" {
		return nil, nil
	}
	info, err := os.Stat(c.path)
	if err != nil || info.IsDir() || now.Sub(info.ModTime()) > frontImportanceMaxAge {
		c.modTime, c.size, c.scores, c.list = time.Time{}, 0, nil, nil
		return nil, nil
	}
	if c.scores != nil && info.ModTime().Equal(c.modTime) && info.Size() == c.size {
		return c.scores, c.list
	}
	scores := map[string]frontImportanceRow{}
	var list *sectionlist.Published
	raw, err := os.ReadFile(c.path)
	if err == nil {
		var parsed map[string]frontImportanceRow
		parsed, list, err = frontoverlay.Parse(raw)
		if err == nil {
			scores = parsed
		}
	}
	if err != nil {
		log.Printf("corpusd: front importance scores %s ignored: %v", c.path, err)
	}
	// A bad file is cached as empty so it is not reparsed on every request.
	c.modTime, c.size, c.scores, c.list = info.ModTime(), info.Size(), scores, list
	return scores, list
}

// FrontSectionInfo is a section of the paper as the front page lists it.
type FrontSectionInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// frontSectionInfos is the section list for the front page's switcher, in
// the list's order; nil when the scorer has published none (the client then
// uses its default).
func (s *Service) frontSectionInfos() []FrontSectionInfo {
	if s == nil {
		return nil
	}
	list := s.frontImportance.sectionList(s.frontNowTime())
	if list == nil {
		return nil
	}
	out := make([]FrontSectionInfo, 0, len(list.Entries))
	for _, e := range list.Entries {
		out = append(out, FrontSectionInfo{ID: e.ID, Label: e.Label})
	}
	return out
}

// frontSectionValid reports whether id may filter the front list: a section
// of the published list, or a legacy section.
func (s *Service) frontSectionValid(id string) bool {
	if frontoverlay.IsLegacySection(id) {
		return true
	}
	list := s.frontImportance.sectionList(s.frontNowTime())
	return list != nil && list.Has(id)
}

// attachFrontImportance sets Prominence, Promo and the sections on rows the
// scores file covers. Subjective 1-10 Importance is retired and never attached.
// A row scored at an older revision keeps that row until the scorer rescores it.
func (s *Service) attachFrontImportance(stories []FrontStory) {
	if s == nil || len(stories) == 0 {
		return
	}
	scores := s.frontImportance.load(s.frontNowTime())
	if len(scores) == 0 {
		return
	}
	for i := range stories {
		if row, ok := scores[stories[i].PublicationID]; ok {
			if row.Prominence != nil {
				v := *row.Prominence
				stories[i].Prominence = &v
			}
			stories[i].Promo = row.Promo
			stories[i].Section = row.Section
			stories[i].Sections = row.Sections
			stories[i].SectionFallback = row.SectionFallback
		}
	}
}
