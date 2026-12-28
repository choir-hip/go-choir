// Package frontoverlay parses the host-written front-importance scores file
// and resolves its section placement exactly as corpusd's front read path does.
// Platform reads the live file through it; editorial replay applies an
// immutable snapshot of the same bytes with the same rules. Keeping one parser
// and one section resolver prevents a second, divergent classifier.
package frontoverlay

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/sectionlist"
)

// MaxAge is how old the scores file may be before the front read path ignores
// it as a whole (the scorer rewrites it every ten minutes; a day-old file means
// the scorer is not running).
const MaxAge = 24 * time.Hour

// ErrUnsupportedVersion marks a scores file whose schema version is not 1.
var ErrUnsupportedVersion = errors.New("unsupported scores file version")

// File is the scores file's schema (version 1).
type File struct {
	Version int            `json:"version"`
	Scores  map[string]Row `json:"scores"`
	// SectionList is the section list the rows' probabilities answer, written
	// by the host scorer (internal/frontimportance); absent in files written
	// before section lists.
	SectionList *sectionlist.Published `json:"section_list,omitempty"`
}

// Row is one publication's score row. Sections and SectionFallback are
// resolved at load from SectionP and the list's thresholds.
type Row struct {
	Revision int `json:"revision"`
	// Prominence is the optional normalized multi-horizon prominence score in
	// [0, 1].
	Prominence *float64 `json:"prominence,omitempty"`
	// Importance (subjective 1..10) is retired (K9 Station WM6); never applied.
	Importance int  `json:"importance,omitempty"`
	Promo      bool `json:"promo"`
	// Section is the row's primary section as the scorer wrote it. With a
	// section list it is recomputed at load from SectionP and the list's
	// thresholds; without one it is a legacy section.
	Section string `json:"section,omitempty"`
	// SectionP is P(yes) per section question, keyed by the SHA-256 of the
	// normalized question text.
	SectionP map[string]float64 `json:"section_p,omitempty"`

	// Sections and SectionFallback are resolved at load: every section the
	// story belongs to, and whether it was placed by its top section because
	// none reached its threshold.
	Sections        []string `json:"-"`
	SectionFallback bool     `json:"-"`
}

var legacySections = map[string]bool{
	"world": true, "us_politics": true, "business": true, "tech_ai": true,
}

// IsLegacySection reports whether id is one of the legacy sections a scores
// file written before section lists may name. They remain accepted as section
// filters so an older client gets no error.
func IsLegacySection(id string) bool { return legacySections[id] }

// Parse decodes a scores file and resolves every row's section placement. A
// wrong version or malformed JSON is returned as an error and no rows; an
// out-of-range prominence drops that row as production does.
func Parse(raw []byte) (map[string]Row, *sectionlist.Published, error) {
	var file File
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, nil, err
	}
	if file.Version != 1 {
		return nil, nil, ErrUnsupportedVersion
	}
	var list *sectionlist.Published
	if file.SectionList != nil && file.SectionList.Valid() {
		list = file.SectionList
	}
	scores := map[string]Row{}
	for id, row := range file.Scores {
		if strings.TrimSpace(id) == "" {
			continue
		}
		if row.Prominence != nil {
			p := *row.Prominence
			if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1 {
				continue
			}
		}
		row.Importance = 0
		scores[id] = ResolveSections(row, list)
	}
	return scores, list, nil
}

// ResolveSections applies the list's thresholds to a row's stored
// probabilities. Probabilities that are not in [0,1] are dropped (the file is
// host-written, but a corrupt one must not place a story). Without a list, a
// row keeps only a legacy section.
func ResolveSections(row Row, list *sectionlist.Published) Row {
	row.Sections, row.SectionFallback = nil, false
	if list == nil {
		if !legacySections[row.Section] {
			row.Section = ""
		} else {
			row.Sections = []string{row.Section}
		}
		return row
	}
	if len(row.SectionP) > 0 {
		probs := make(map[string]float64, len(row.SectionP))
		for h, v := range row.SectionP {
			if v >= 0 && v <= 1 {
				probs[h] = v
			}
		}
		pl := list.Place(probs)
		row.Section, row.Sections, row.SectionFallback = pl.Primary, pl.Sections, pl.Fallback
		return row
	}
	// A legacy row under a list: it keeps its section only when the list has
	// it; the scorer's next run asks it the list's questions.
	if list.Has(row.Section) {
		row.Sections = []string{row.Section}
	} else {
		row.Section = ""
	}
	return row
}
