package platform

// The Autopaper front list (Cut 2 unit 2b, Reader W3a,
// docs/archive/definitions/choir-reeng-cut2-evidence-to-publication-2026-10-12.md):
// one row per story publication, in committed order or newest first before the first edition.
// Building a row reads the publication, its has_version edges, its selected
// version and that version's manifest, all object-graph rows behind corpusd;
// nothing here calls a computer, so the front page keeps working while the
// paper computer is stopped.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	frontDefaultLimit        = 20
	frontMaxLimit            = 100
	frontTailCandidateWindow = 80
	frontTailScanMax         = 160
	// frontDekRunes bounds a row's dek: the story's first paragraph, cut at
	// a word.
	frontDekRunes = 240
)

// FrontStory is one row of the front list: one story publication, shown by
// its latest version or the edition's pinned version.
type FrontStory struct {
	Rank        int    `json:"rank,omitempty"`
	IsLead      bool   `json:"is_lead,omitempty"`
	FoldedUnder string `json:"folded_under,omitempty"`
	BeatSlug    string `json:"beat_slug,omitempty"`
	ImageFields
	PublicationID  string     `json:"publication_id"`
	Title          string     `json:"title"`
	Dek            string     `json:"dek"`
	UpdatedAt      time.Time  `json:"updated_at"`
	VersionCount   int        `json:"version_count"`
	LatestRevision int        `json:"latest_revision"`
	Route          FrontRoute `json:"route"`
	// Prominence is the normalized multi-horizon prominence score in [0, 1]
	// derived from world-machine prominence forecasts (K9 Station WM6, R56-R58).
	Prominence *float64 `json:"prominence,omitempty"`
	// Importance (subjective 1..10) is retired (K9 Station WM6) and omitted.
	Importance int  `json:"importance,omitempty"`
	Promo      bool `json:"promo,omitempty"`
	// Section is the story's primary section id, and Sections every section
	// it belongs to (a story can be in several), from the scores file under
	// the section list's thresholds; absent when unscored. A story no
	// section's threshold admits is placed in its top section with
	// SectionFallback set.
	Section         string   `json:"section,omitempty"`
	Sections        []string `json:"sections,omitempty"`
	SectionFallback bool     `json:"section_fallback,omitempty"`
	// SourceCount and Words are the depth of the latest version: distinct
	// cited sources, counted as the reader's "Sources N" counts them, and
	// the body's length in words. Both are absent when the version has no
	// structured body (a projected-text publish), so absent means unknown,
	// and zero means a body with no citations.
	SourceCount *int `json:"source_count,omitempty"`
	Words       *int `json:"words,omitempty"`
	// Kind is "opinion" for a row of the Opinion section; empty for an
	// Autopaper story. Author is the opinion piece's byline (a handle, never
	// an email); empty for a story.
	Kind   string `json:"kind,omitempty"`
	Author string `json:"author,omitempty"`
	// RespondsTo is the story version an opinion piece answers; absent for
	// stories and standalone essays.
	RespondsTo *types.OpedRespondsTo `json:"responds_to,omitempty"`
	// Entities are the entities the story is centrally about (id and
	// label), from the research desk's mentions_entity edges; absent when
	// the story has none.
	Entities []StoryEntityRef `json:"entities,omitempty"`
	// canonical is the publication's object id, for the batched entity read.
	canonical string
	// latestVersionID is the canonical id of the latest published version,
	// used by host-internal vector readers without re-walking edges.
	latestVersionID string
}

// FrontRoute is a story's bare link (serves the latest version in place)
// and its latest version's permanent link.
type FrontRoute struct {
	Bare      string `json:"bare"`
	Permalink string `json:"permalink"`
}

// FrontPage is one page of the front list. NextCursor is empty on the last
// page.
type FrontPage struct {
	EditionID  string       `json:"edition_id,omitempty"`
	Stories    []FrontStory `json:"stories"`
	NextCursor string       `json:"next_cursor,omitempty"`
	// Sections is the paper's section list, from the scorer's published
	// list; absent when the scorer has published none.
	Sections []FrontSectionInfo `json:"sections,omitempty"`
}

// An edition cursor records the next array offset in one immutable edition.
// A chronological cursor is the keyset position after the last publication a page
// read: publications are ordered by (updated_at, canonical_id) descending,
// and the cursor holds that pair at the row's full precision (whole seconds
// in UpdatedAt, the rest in Nanos), because the SQL compares full-precision
// times. Every caller builds it with frontCursorAt. It is opaque outside this
// package: a client hands back the string it was given.
type frontCursor struct {
	Resume      *frontTailResume `json:"resume,omitempty"`
	EditionID   string           `json:"edition_id,omitempty"`
	Offset      int              `json:"offset,omitempty"`
	UpdatedAt   int64            `json:"u"`
	CanonicalID string           `json:"id"`
	// Nanos is the sub-second part of UpdatedAt. It is always written; a
	// cursor without it was minted before 2026-11-19 (whole seconds only)
	// and decodeFrontCursor widens it.
	Nanos int32 `json:"n"`
}

// A reordered first tail page resumes at the first displaced row. Only
// the IDs already shown beyond that point need to travel with the cursor.
type frontTailResume struct {
	Promoted  []string `json:"promoted"`
	Inclusive bool     `json:"inclusive,omitempty"`
}

// frontCursorAt is the cursor after a publication row at full precision.
func frontCursorAt(row frontPublicationRow) *frontCursor {
	return &frontCursor{UpdatedAt: row.UpdatedAt.Unix(), Nanos: int32(row.UpdatedAt.Nanosecond()), CanonicalID: row.CanonicalID}
}

func encodeFrontCursor(c frontCursor) string {
	raw, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// frontCursorMaxUnix is the last second of the year 9999.
const frontCursorMaxUnix = 253402300799

// decodeFrontCursor reads a cursor. One minted before the sub-second part
// existed (no "n" member) cannot say where inside its second the page ended,
// so it is read as the end of that second: the page after it starts at the
// newest row older than the next second, and rows of the cursor's second that
// were already listed may be listed again. A repeat is acceptable; a skip is
// not.
func decodeFrontCursor(s string) (*frontCursor, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("invalid cursor")
	}
	var wire struct {
		Resume      *frontTailResume `json:"resume,omitempty"`
		EditionID   string           `json:"edition_id,omitempty"`
		Offset      int              `json:"offset,omitempty"`
		UpdatedAt   int64            `json:"u"`
		CanonicalID string           `json:"id"`
		Nanos       *int32           `json:"n"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, ErrInvalidFrontCursor
	}
	if r := wire.Resume; r != nil && (len(r.Promoted) == 0 || len(r.Promoted) > frontTailCandidateWindow || wire.EditionID == "" || wire.CanonicalID == "") {
		return nil, ErrInvalidFrontCursor
	}
	if wire.EditionID != "" {
		if !types.ValidFrontEditionID(wire.EditionID) {
			return nil, ErrInvalidFrontCursor
		}
		if wire.CanonicalID == "" {
			if wire.Offset <= 0 || wire.Offset > types.MaxFrontEditionEntries || wire.UpdatedAt != 0 || wire.Nanos != nil && *wire.Nanos != 0 {
				return nil, ErrInvalidFrontCursor
			}
			return &frontCursor{EditionID: wire.EditionID, Offset: wire.Offset}, nil
		}
		if wire.Offset != 0 || wire.UpdatedAt < 0 || wire.UpdatedAt > frontCursorMaxUnix || wire.Nanos == nil || *wire.Nanos < 0 || *wire.Nanos >= 1e9 {
			return nil, ErrInvalidFrontCursor
		}
		return &frontCursor{Resume: wire.Resume, EditionID: wire.EditionID, UpdatedAt: wire.UpdatedAt, Nanos: *wire.Nanos, CanonicalID: wire.CanonicalID}, nil
	}
	if wire.Offset != 0 || wire.CanonicalID == "" {
		return nil, fmt.Errorf("invalid cursor")
	}
	// Bound on u: the years 1970 through 9999 (Unix seconds 0 to
	// frontCursorMaxUnix); anything else is not a time this store holds, and
	// u+1 below must not wrap.
	if wire.UpdatedAt < 0 || wire.UpdatedAt > frontCursorMaxUnix {
		return nil, fmt.Errorf("invalid cursor")
	}
	if wire.Nanos == nil {
		// updated_at < the next second, and no tie row: "" sorts below every id.
		return &frontCursor{UpdatedAt: wire.UpdatedAt + 1}, nil
	}
	if *wire.Nanos < 0 || *wire.Nanos >= 1e9 {
		return nil, fmt.Errorf("invalid cursor")
	}
	return &frontCursor{UpdatedAt: wire.UpdatedAt, Nanos: *wire.Nanos, CanonicalID: wire.CanonicalID}, nil
}

// ErrInvalidFrontCursor marks a cursor the front list did not mint.
var ErrInvalidFrontCursor = errors.New("invalid cursor")

// frontPublicationMeta is the part of a choir.publication's metadata the
// front list reads.
type frontPublicationMeta struct {
	DeskSlug      string `json:"desk_slug"`
	PublicationID string `json:"publication_id"`
	Title         string `json:"title"`
	State         string `json:"state"`
	RoutePath     string `json:"route_path"`
	PublishMode   string `json:"publish_mode"`
	OwnerID       string `json:"owner_id"`
	// AuthorLabel is an opinion piece's byline, fixed by its first version.
	AuthorLabel string `json:"author_label"`
	// FrontUpdatedAt is the publication's front-page time, held across minor
	// updates so front-page ordering and cursor paging stay consistent with
	// og_objects.updated_at. Absent on older publications.
	FrontUpdatedAt string `json:"front_updated_at,omitempty"`
	// Merge audit fields: a merged duplicate leaves the front (state !=
	// published), keeps all versions, and names the surviving publication.
	MergedInto      string `json:"merged_into,omitempty"`
	MergedIntoRoute string `json:"merged_into_route,omitempty"`
	MergedReason    string `json:"merged_reason,omitempty"`
	MergedAt        string `json:"merged_at,omitempty"`
	MergedBy        string `json:"merged_by,omitempty"`
	PriorState      string `json:"prior_state,omitempty"`
}

// ParseAutopaperOwners splits CORPUSD_AUTOPAPER_OWNERS: comma-separated
// owner ids, blanks dropped.
func ParseAutopaperOwners(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// SetAutopaperOwners limits the front list to these owners' stories; an
// empty list lists every owner's.
func (s *Service) SetAutopaperOwners(owners []string) {
	set := map[string]bool{}
	for _, owner := range owners {
		if owner = strings.TrimSpace(owner); owner != "" {
			set[owner] = true
		}
	}
	s.frontMu.Lock()
	defer s.frontMu.Unlock()
	if len(set) == 0 {
		set = nil
	}
	s.autopaperOwners = set
}

// isAutopaperStory decides whether a publication is an Autopaper story: a
// publication a computer opened through its story publish route
// (publish_mode auto), from an allowed owner when an allowlist is set. A
// hand-published Texture (mode owner) or one with no recorded mode is not.
func (s *Service) isAutopaperStory(meta frontPublicationMeta) bool {
	if meta.PublishMode != PublishModeAuto {
		return false
	}
	s.frontMu.RLock()
	defer s.frontMu.RUnlock()
	return s.autopaperOwners == nil || s.autopaperOwners[strings.TrimSpace(meta.OwnerID)]
}

// ListFrontStories returns a page of the committed edition or the pre-edition chronological list. limit
// is clamped to [1, 100] (20 when zero); cursor is the previous page's
// NextCursor, or empty for the first page.
//
// Publications are paged by their updated_at, which each version's publish
// rewrites; rows within a page are ordered by their latest version's
// published_at (DATETIME holds seconds, published_at holds nanoseconds).
func (s *Service) ListFrontStories(ctx context.Context, limit int, cursor string) (*FrontPage, error) {
	return s.ListFrontStoriesInSection(ctx, limit, cursor, "")
}

// ErrInvalidFrontSection marks a section filter that names none of the four
// sections.
var ErrInvalidFrontSection = errors.New("invalid section")

// Section-filtered listing reads publications in batches of
// frontSectionBatchSize and gives up after scanning frontSectionScanMax of
// them in one request, so a rare section cannot make one request walk the
// whole paper; the page then carries a cursor and the client continues.
// Variables so tests can shrink them.
var (
	frontSectionBatchSize = 100
	frontSectionScanMax   = 2000
)

// ListFrontStoriesInSection uses the committed Front or Beat order when
// available, including before the first section scores arrive. Otherwise the
// scores file defines section membership. Opinion uses its own publish mode.
//
// A filtered page is filled by reading further publication batches, at most
// frontSectionScanMax publications per call. NextCursor is set whenever
// publications remain past the last one scanned, so a filtered page may be
// short, or empty, with a cursor: the client keeps following it. A page that
// ends exactly at the last match can offer a cursor whose page is empty.
func (s *Service) ListFrontStoriesInSection(ctx context.Context, limit int, cursor, section string) (*FrontPage, error) {
	return s.listFrontStoriesInSection(ctx, limit, cursor, section, true)
}

// listFrontStoriesInSection is ListFrontStoriesInSection; attachImportance
// false leaves the scores-file overlay off so each row carries the latest
// version manifest's own values (the front-importance scorer's input).
func (s *Service) listFrontStoriesInSection(ctx context.Context, limit int, cursor, section string, attachImportance bool) (*FrontPage, error) {
	if s == nil || s.store == nil || s.store.db == nil {
		return nil, fmt.Errorf("platform service unavailable")
	}
	og := s.ogStore()
	if og == nil {
		return nil, fmt.Errorf("platform service: object graph store unavailable")
	}
	section = strings.TrimSpace(section)
	if limit <= 0 {
		limit = frontDefaultLimit
	}
	if limit > frontMaxLimit {
		limit = frontMaxLimit
	}
	after, err := decodeFrontCursor(cursor)
	if err != nil {
		return nil, ErrInvalidFrontCursor
	}
	if attachImportance && (section == "" || types.CanonicalBeat(section) != "") {
		if page, err := s.deskPage(ctx, section, limit, after); err != nil || page != nil {
			return page, err
		}
	}
	// During cutover either Technology spelling may name the old head.
	if attachImportance && (section == "tech_ai" || section == "technology") {
		alt := "technology"
		if section == "technology" {
			alt = "tech_ai"
		}
		id, err := readFrontHeadForSection(ctx, s.store.corpus(), section)
		if err != nil {
			return nil, err
		}
		if id == "" {
			other, err := readFrontHeadForSection(ctx, s.store.corpus(), alt)
			if err != nil {
				return nil, err
			}
			if other != "" {
				section = alt
			} else {
				section = "tech_ai"
			}
		}
	}
	if after != nil && after.EditionID != "" {
		if section == FrontSectionOpinion || !attachImportance {
			return nil, ErrInvalidFrontCursor
		}
		return s.listFrontEdition(ctx, og, limit, section, after.EditionID, after)
	}
	if attachImportance && (section == "" || types.CanonicalBeat(section) != "") {
		id, err := readFrontHeadForSection(ctx, s.store.corpus(), section)
		if err != nil {
			return nil, err
		}
		if id != "" {
			// A chronological cursor cannot address a committed edition.
			if after != nil {
				return nil, ErrInvalidFrontCursor
			}
			return s.listFrontEdition(ctx, og, limit, section, id, nil)
		}
	}
	if section == FrontSectionOpinion {
		return s.listFrontOpinion(ctx, og, limit, after)
	}
	if section != "" {
		if !s.frontSectionValid(section) {
			return nil, ErrInvalidFrontSection
		}
		return s.listFrontSection(ctx, og, limit, after, section, attachImportance)
	}

	page := &FrontPage{Stories: []FrontStory{}}
	// Publications that are not listable (not a story, no public version)
	// are skipped, so keep reading batches until the page is full or the
	// publications run out.
	for len(page.Stories) < limit {
		batch, err := s.frontPublicationBatch(ctx, after, limit+1)
		if err != nil {
			return nil, err
		}
		more := len(batch) > limit
		if more {
			batch = batch[:limit]
		}
		for _, pub := range batch {
			after = frontCursorAt(pub)
			row, ok, err := s.frontRow(ctx, og, pub, false)
			if err != nil {
				return nil, err
			}
			if ok {
				page.Stories = append(page.Stories, row)
				if len(page.Stories) == limit {
					break
				}
			}
		}
		if len(page.Stories) == limit {
			// A next page exists only if publications remain past the
			// last one read.
			rest, err := s.frontPublicationBatch(ctx, after, 1)
			if err != nil {
				return nil, err
			}
			if len(rest) > 0 {
				page.NextCursor = encodeFrontCursor(*after)
			}
			break
		}
		if !more {
			break
		}
	}
	sort.SliceStable(page.Stories, func(i, j int) bool {
		return page.Stories[i].UpdatedAt.After(page.Stories[j].UpdatedAt)
	})
	s.attachFrontEntities(ctx, og, page.Stories)
	if attachImportance {
		s.attachFrontImportance(page.Stories)
	}
	page.Sections = s.frontSectionInfos()
	if attachImportance {
		return s.addBeatSections(ctx, page)
	}
	return page, nil
}

// frontOpinionBatchMin is the smallest batch an Opinion page reads: a small
// limit still asks for a useful number of rows in one query.
const frontOpinionBatchMin = 25

// listFrontOpinion fills a page with opinion pieces. frontOpinionPublicationSQL
// filters publish_mode in PostgreSQL, so the loop reads only opinion rows and
// an empty Opinion section is one fast query rather than a walk over the
// whole paper.
func (s *Service) listFrontOpinion(ctx context.Context, og *ObjectGraphStore, limit int, after *frontCursor) (*FrontPage, error) {
	page := &FrontPage{Stories: []FrontStory{}}
	batchSize := limit + 1
	if batchSize < frontOpinionBatchMin {
		batchSize = frontOpinionBatchMin
	}
	for len(page.Stories) < limit {
		batch, err := s.frontOpinionPublicationBatch(ctx, after, batchSize)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		for _, pub := range batch {
			after = frontCursorAt(pub)
			row, ok, err := s.frontRow(ctx, og, pub, true)
			if err != nil {
				return nil, err
			}
			if ok {
				page.Stories = append(page.Stories, row)
				if len(page.Stories) == limit {
					break
				}
			}
		}
		if len(page.Stories) == limit || len(batch) < batchSize {
			break
		}
	}
	if len(page.Stories) == limit && after != nil {
		rest, err := s.frontOpinionPublicationBatch(ctx, after, 1)
		if err != nil {
			return nil, err
		}
		if len(rest) > 0 {
			page.NextCursor = encodeFrontCursor(*after)
		}
	}
	sort.SliceStable(page.Stories, func(i, j int) bool {
		return page.Stories[i].UpdatedAt.After(page.Stories[j].UpdatedAt)
	})
	return page, nil
}

// listFrontSection fills a page with the stories scored into section. The
// scores file is the only source of a story's section, so a publication
// whose score names another section is skipped before its row is built; a
// publication whose metadata carries no publication id is built and checked
// after. With no scores file nothing has a section and the page is empty.
func (s *Service) listFrontSection(ctx context.Context, og *ObjectGraphStore, limit int, after *frontCursor, section string, attachImportance bool) (*FrontPage, error) {
	page := &FrontPage{Stories: []FrontStory{}}
	scores := s.frontImportance.load(time.Now())
	if len(scores) == 0 {
		return page, nil
	}
	inSection := func(id string) bool {
		for _, in := range scores[id].Sections {
			if in == section {
				return true
			}
		}
		return false
	}
	batchSize := frontSectionBatchSize
	if batchSize < 1 {
		batchSize = 1
	}
	scanned := 0
	for len(page.Stories) < limit && scanned < frontSectionScanMax {
		n := batchSize
		if left := frontSectionScanMax - scanned; n > left {
			n = left
		}
		batch, err := s.frontPublicationBatch(ctx, after, n)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		for _, pub := range batch {
			scanned++
			after = frontCursorAt(pub)
			var meta frontPublicationMeta
			if err := json.Unmarshal(pub.Metadata, &meta); err == nil && meta.PublicationID != "" && !inSection(meta.PublicationID) {
				continue
			}
			row, ok, err := s.frontStory(ctx, og, pub)
			if err != nil {
				return nil, err
			}
			if !ok || !inSection(row.PublicationID) {
				continue
			}
			page.Stories = append(page.Stories, row)
			if len(page.Stories) == limit {
				break
			}
		}
	}
	if after != nil {
		rest, err := s.frontPublicationBatch(ctx, after, 1)
		if err != nil {
			return nil, err
		}
		if len(rest) > 0 {
			page.NextCursor = encodeFrontCursor(*after)
		}
	}
	sort.SliceStable(page.Stories, func(i, j int) bool {
		return page.Stories[i].UpdatedAt.After(page.Stories[j].UpdatedAt)
	})
	s.attachFrontEntities(ctx, og, page.Stories)
	if attachImportance {
		s.attachFrontImportance(page.Stories)
	}
	page.Sections = s.frontSectionInfos()
	if attachImportance {
		return s.addBeatSections(ctx, page)
	}
	return page, nil
}

// frontPublicationRow is the part of a choir.publication row the front
// list pages over.
type frontPublicationRow struct {
	CanonicalID string
	Metadata    json.RawMessage
	UpdatedAt   time.Time
}

// frontPublicationWindowSQL is one window of the front list's publication
// read: after the cursor, within the window, newest first, at most want
// rows. The plan tests explain this text.
func frontPublicationWindowSQL(after *frontCursor, w newestWindow, want int) (string, []any) {
	query := `SELECT canonical_id, metadata, updated_at FROM og_objects
		WHERE object_kind = 'choir.publication' AND tombstone = FALSE`
	var args []any
	if after != nil {
		at := time.Unix(after.UpdatedAt, int64(after.Nanos)).UTC()
		if after.Resume != nil && after.Resume.Inclusive {
			query += ` AND (updated_at < ? OR (updated_at = ? AND canonical_id <= ?))`
		} else {
			query += ` AND (updated_at < ? OR (updated_at = ? AND canonical_id < ?))`
		}
		args = append(args, at, at, after.CanonicalID)
	}
	cond, condArgs := w.windowSQL("updated_at")
	query += cond + ` ORDER BY updated_at DESC, canonical_id DESC LIMIT ?`
	return query, append(append(args, condArgs...), want)
}

// frontPublicationBatch reads up to n publications after the cursor,
// newest updated first.
func (s *Service) frontPublicationBatch(ctx context.Context, after *frontCursor, n int) (out []frontPublicationRow, err error) {
	done := s.store.retrievalTimer(retrievalFrontPublication)
	shape := ""
	defer func() { done(shape, len(out), err) }()
	anchor := time.Now()
	if after != nil {
		anchor = time.Unix(after.UpdatedAt, 0).UTC()
	}
	// Newest first, time-bounded from the cursor (retrieval_newest.go).
	shape, err = readNewestWindows(ctx, anchor, n, func(w newestWindow, want int) (int, error) {
		query, args := frontPublicationWindowSQL(after, w, want)
		rows, err := s.store.corpus().QueryContext(ctx, query, args...)
		if err != nil {
			return 0, fmt.Errorf("platform front: list publications: %w", err)
		}
		defer rows.Close()
		got := 0
		for rows.Next() {
			var row frontPublicationRow
			var metadata string
			if err := rows.Scan(&row.CanonicalID, &metadata, &row.UpdatedAt); err != nil {
				return got, fmt.Errorf("platform front: scan publication: %w", err)
			}
			row.Metadata = json.RawMessage(metadata)
			row.UpdatedAt = row.UpdatedAt.UTC()
			out = append(out, row)
			got++
		}
		if err := rows.Err(); err != nil {
			return got, fmt.Errorf("platform front: iterate publications: %w", err)
		}
		return got, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// frontOpinionPublicationSQL reads up to want opinion publications after the
// cursor, newest updated first, in one keyset query. The publish_mode filter
// is pushed into PostgreSQL so a rare or empty Opinion section does not walk
// every publication; pg_input_is_valid guards malformed metadata rows.
//
// The MATERIALIZED CTE is the planner fence: without it PostgreSQL answers
// ORDER BY updated_at DESC LIMIT ? with an index scan backward on
// idx_og_objects_updated across every object kind (millions of captures and
// attributions when no opinion piece exists). Materializing the opinion rows
// first restricts the scan to object_kind = 'choir.publication' and sorts only
// those rows. Do not remove MATERIALIZED (TestOpinionFrontSectionPlanAvoidsUpdatedAtFullTableWalk).
func frontOpinionPublicationSQL(after *frontCursor, want int) (string, []any) {
	query := `WITH opinion_pubs AS MATERIALIZED (
		SELECT canonical_id, metadata, updated_at FROM og_objects
		WHERE object_kind = 'choir.publication' AND tombstone = FALSE
			AND CASE WHEN pg_input_is_valid(metadata, 'jsonb') THEN metadata::jsonb->>'publish_mode' = 'opinion' ELSE FALSE END`
	var args []any
	if after != nil {
		at := time.Unix(after.UpdatedAt, int64(after.Nanos)).UTC()
		query += ` AND (updated_at < ? OR (updated_at = ? AND canonical_id < ?))`
		args = append(args, at, at, after.CanonicalID)
	}
	query += `)
		SELECT canonical_id, metadata, updated_at FROM opinion_pubs
		ORDER BY updated_at DESC, canonical_id DESC LIMIT ?`
	return query, append(args, want)
}

// frontOpinionPublicationBatch reads up to n opinion publications after the
// cursor, newest updated first, in one query.
func (s *Service) frontOpinionPublicationBatch(ctx context.Context, after *frontCursor, n int) (out []frontPublicationRow, err error) {
	done := s.store.retrievalTimer(retrievalFrontPublication)
	shape := "opinion"
	defer func() { done(shape, len(out), err) }()
	if n < 1 {
		n = 1
	}
	query, args := frontOpinionPublicationSQL(after, n)
	rows, err := s.store.corpus().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("platform front: list opinion publications: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row frontPublicationRow
		var metadata string
		if err := rows.Scan(&row.CanonicalID, &metadata, &row.UpdatedAt); err != nil {
			return out, fmt.Errorf("platform front: scan publication: %w", err)
		}
		row.Metadata = json.RawMessage(metadata)
		row.UpdatedAt = row.UpdatedAt.UTC()
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("platform front: iterate publications: %w", err)
	}
	return out, nil
}

// frontStory builds a publication's row from its latest version. ok is
// false for a publication the front list does not show: not a story, not
// published, no version, or a latest version whose access policy keeps it
// off public routes.
func (s *Service) frontStory(ctx context.Context, og *ObjectGraphStore, pub frontPublicationRow) (FrontStory, bool, error) {
	return s.frontRow(ctx, og, pub, false)
}

// frontRow is frontStory for either list: the news front (opinion false:
// Autopaper stories only) or the Opinion section (opinion true: opinion
// pieces only, with the kill switch on).
func (s *Service) frontRow(ctx context.Context, og *ObjectGraphStore, pub frontPublicationRow, opinion bool) (FrontStory, bool, error) {
	var meta frontPublicationMeta
	if err := json.Unmarshal(pub.Metadata, &meta); err != nil {
		return FrontStory{}, false, nil
	}
	if meta.State != "published" || strings.TrimSpace(meta.RoutePath) == "" {
		return FrontStory{}, false, nil
	}
	if opinion {
		if !s.isOpinionPiece(meta) {
			return FrontStory{}, false, nil
		}
	} else if !s.isAutopaperStory(meta) {
		return FrontStory{}, false, nil
	}
	versions, err := publishedVersions(ctx, og, pub.CanonicalID)
	if err != nil {
		return FrontStory{}, false, fmt.Errorf("platform front: list versions of %s: %w", pub.CanonicalID, err)
	}
	if len(versions) == 0 {
		return FrontStory{}, false, nil
	}
	latest := versions[len(versions)-1]
	versionObj, err := og.GetObject(ctx, latest.CanonicalID)
	if err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return FrontStory{}, false, nil
		}
		return FrontStory{}, false, fmt.Errorf("platform front: get v%d of %s: %w", latest.Revision, pub.CanonicalID, err)
	}
	versionMeta, err := decodeVersionMetadata(versionObj)
	if err != nil {
		return FrontStory{}, false, fmt.Errorf("platform front: %w", err)
	}
	manifest, err := s.frontManifest(ctx, og, versionObj.CanonicalID)
	if err != nil {
		return FrontStory{}, false, err
	}
	if !publicationAccessPolicyAllowsPublicRoute(manifest.AccessPolicy) {
		return FrontStory{}, false, nil
	}
	return s.frontVersionRow(ctx, pub, meta, latest, versionMeta, manifest, len(versions), opinion), true, nil
}

// frontVersionRow renders exactly the version selected by the caller.
func (s *Service) frontVersionRow(ctx context.Context, pub frontPublicationRow, meta frontPublicationMeta, latest publishedVersion, versionMeta versionMetadata, manifest frontManifestFields, count int, opinion bool) FrontStory {
	updatedAt, err := time.Parse(time.RFC3339Nano, meta.FrontUpdatedAt)
	if err != nil {
		updatedAt, err = time.Parse(time.RFC3339Nano, versionMeta.PublishedAt)
		if err != nil {
			updatedAt = pub.UpdatedAt
		}
	}
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = strings.TrimSpace(manifest.Title)
	}
	dek := dekFromBodyDoc(manifest.BodyDoc)
	if dek == "" && manifest.StorageRef != "" {
		if content, err := s.readBlob(manifest.StorageRef); err == nil {
			dek = dekFromText(string(content))
		}
	}
	bare := normalizePublicationRoutePath(meta.RoutePath)
	sourceCount, words := frontDepth(manifest.BodyDoc, manifest.Anchors)
	kind, author := "", ""
	var respondsTo *types.OpedRespondsTo
	if opinion {
		kind, author = "opinion", meta.AuthorLabel
		respondsTo = opinionRespondsTo(manifest.RespondsTo, versionMeta.RespondsTo)
	}
	return FrontStory{
		ImageFields:     s.publicationHero(ctx, versionMeta.PublicationVersionID, versionMeta.SupersedesVersionID),
		Kind:            kind,
		Author:          author,
		RespondsTo:      respondsTo,
		PublicationID:   firstNonEmpty(meta.PublicationID, versionMeta.PublicationID),
		Title:           title,
		Dek:             dek,
		UpdatedAt:       updatedAt.UTC(),
		VersionCount:    count,
		LatestRevision:  latest.Revision,
		Route:           FrontRoute{Bare: bare, Permalink: versionPermalink(bare, latest.Revision)},
		Prominence:      manifest.Prominence,
		SourceCount:     sourceCount,
		Words:           words,
		canonical:       pub.CanonicalID,
		latestVersionID: latest.CanonicalID,
	}
}

func (s *Service) listFrontEdition(ctx context.Context, og *ObjectGraphStore, limit int, section, id string, after *frontCursor) (*FrontPage, error) {
	e, owner, err := s.frontEditionByID(ctx, id)
	if after != nil && errors.Is(err, objectgraph.ErrNotFound) {
		return nil, ErrInvalidFrontCursor
	}
	if err != nil {
		return nil, err
	}
	if e.Section != section {
		return nil, ErrInvalidFrontCursor
	}
	excluded := make(map[string]bool, len(e.Entries)+len(e.Omissions))
	for _, r := range e.Entries {
		excluded[r.PublicationID] = true
	}
	for _, om := range e.Omissions {
		excluded[om.PublicationID] = true
	}
	page := &FrontPage{EditionID: id, Stories: []FrontStory{}, Sections: s.frontSectionInfos()}
	var tailAfter *frontCursor
	if after != nil && after.CanonicalID != "" {
		tailAfter = after
	} else {
		offset := 0
		if after != nil {
			offset = after.Offset
		}
		if offset > len(e.Entries) {
			return nil, ErrInvalidFrontCursor
		}
		for offset < len(e.Entries) && len(page.Stories) < limit {
			r := e.Entries[offset]
			offset++
			pin, err := s.frontPin(ctx, nil, owner, r)
			if err != nil {
				return nil, err
			}
			if pin == nil {
				continue
			}
			row := s.frontVersionRow(ctx, pin.pub, pin.meta, pin.version, pin.vm, pin.manifest, pin.count, false)
			row.Prominence = &r.Prominence
			row.Rank, row.IsLead, row.FoldedUnder, row.BeatSlug = r.Rank, r.IsLead, r.FoldedUnder, r.BeatSlug
			page.Stories = append(page.Stories, row)
		}
		s.attachFrontEntities(ctx, og, page.Stories)
		s.attachFrontScores(page.Stories, true)
		if offset < len(e.Entries) {
			page.NextCursor = encodeFrontCursor(frontCursor{EditionID: id, Offset: offset})
			return s.addBeatSections(ctx, page)
		}
	}
	if _, err := s.fillEditionTail(ctx, og, page, limit, len(e.Entries), tailAfter, section, excluded); err != nil {
		return nil, err
	}
	return s.addBeatSections(ctx, page)
}

// Both legacy editions and desk versions keep the same promoted-story
// exclusions across every chronological continuation.
func (s *Service) fillEditionTail(ctx context.Context, og *ObjectGraphStore, page *FrontPage, limit, ranked int, tailAfter *frontCursor, section string, excluded map[string]bool) (*FrontPage, error) {
	if tailAfter != nil {
		if tailAfter.Resume != nil {
			if section != "" {
				return nil, ErrInvalidFrontCursor
			}
			for _, pub := range tailAfter.Resume.Promoted {
				excluded[pub] = true
			}
		}
	}
	if len(page.Stories) == limit {
		more, moreCur, err := s.scanEditionTail(ctx, og, 1, nil, section, excluded, false)
		if err != nil {
			return nil, err
		}
		if len(more) > 0 || moreCur != nil {
			page.NextCursor = encodeFrontCursor(frontCursor{EditionID: page.EditionID, Offset: ranked})
		}
		return page, nil
	}
	want := limit - len(page.Stories)
	tail, nextTail, err := s.frontEditionTail(ctx, og, want, tailAfter, section, excluded)
	if err != nil {
		return nil, err
	}
	if len(tail) > 0 {
		if section != "" || tailAfter != nil {
			sort.SliceStable(tail, func(i, j int) bool {
				return tail[i].UpdatedAt.After(tail[j].UpdatedAt)
			})
			s.attachFrontImportance(tail)
		}
		s.attachFrontEntities(ctx, og, tail)
		page.Stories = append(page.Stories, tail...)
	}
	if nextTail != nil {
		if tailAfter != nil && tailAfter.Resume != nil {
			nextTail.Resume = &frontTailResume{Promoted: tailAfter.Resume.Promoted}
		}
		nextTail.EditionID = page.EditionID
		nextTail.Offset = 0
		page.NextCursor = encodeFrontCursor(*nextTail)
	}
	return page, nil
}

// frontEditionTail fills remaining page slots below a committed Front or Beat
// edition with recent public stories not already ranked, revoked, or omitted
// by the edition. Rank and IsLead stay zero so callers distinguish ranked
// edition entries from the unranked tail.
func (s *Service) frontEditionTail(ctx context.Context, og *ObjectGraphStore, limit int, after *frontCursor, section string, excluded map[string]bool) ([]FrontStory, *frontCursor, error) {
	return s.scanEditionTail(ctx, og, limit, after, section, excluded, section == "" && after == nil)
}

func (s *Service) scanEditionTail(ctx context.Context, og *ObjectGraphStore, limit int, after *frontCursor, section string, excluded map[string]bool, rank bool) ([]FrontStory, *frontCursor, error) {
	if limit <= 0 {
		return nil, nil, nil
	}
	pageSize := limit
	var positions []*frontCursor
	if rank {
		limit = max(limit, frontTailCandidateWindow)
	}
	var inSection func(string) bool
	if section != "" {
		scores := s.frontImportance.load(time.Now())
		if len(scores) == 0 {
			return nil, nil, nil
		}
		inSection = func(id string) bool {
			for _, in := range scores[id].Sections {
				if in == section {
					return true
				}
			}
			return false
		}
	}
	var stories []FrontStory
	var lastIncluded *frontCursor
	scanned := 0
	hitScanCap := false
	for len(stories) < limit {
		var batchSize int
		if section != "" {
			if scanned >= frontSectionScanMax {
				hitScanCap = true
				break
			}
			batchSize = frontSectionBatchSize
			if batchSize < 1 {
				batchSize = 1
			}
			if left := frontSectionScanMax - scanned; batchSize > left {
				batchSize = left
			}
		} else {
			batchSize = max(limit-len(stories)+1, len(excluded)+2)
		}
		if rank {
			batchSize = min(batchSize, frontTailScanMax-scanned)
			if batchSize == 0 {
				hitScanCap = true
				break
			}
		}
		batch, err := s.frontPublicationBatch(ctx, after, batchSize)
		if err != nil {
			return nil, nil, err
		}
		if len(batch) == 0 {
			break
		}
		for _, pub := range batch {
			scanned++
			cur := frontCursorAt(pub)
			after = cur
			var meta frontPublicationMeta
			if err := json.Unmarshal(pub.Metadata, &meta); err == nil && meta.PublicationID != "" {
				if excluded[meta.PublicationID] {
					continue
				}
				if inSection != nil && !inSection(meta.PublicationID) {
					continue
				}
			}
			row, ok, err := s.frontRow(ctx, og, pub, false)
			if err != nil {
				return nil, nil, err
			}
			if !ok || excluded[row.PublicationID] {
				continue
			}
			if inSection != nil && !inSection(row.PublicationID) {
				continue
			}
			stories = append(stories, row)
			if rank {
				positions = append(positions, cur)
			}
			lastIncluded = cur
			if len(stories) == limit {
				break
			}
		}
		if len(stories) == limit {
			break
		}
		if len(batch) < batchSize {
			break
		}
		if section != "" && scanned >= frontSectionScanMax {
			hitScanCap = true
			break
		}
	}
	if rank {
		// Keep manifest prominence when present. A stable sort preserves the
		// publication keyset order for ties, including unscored stories.
		scores := s.frontImportance.load(time.Now())
		for i := range stories {
			r := &stories[i]
			score := scores[r.PublicationID]
			if r.Prominence == nil {
				r.Prominence = score.Prominence
			}
			r.Promo, r.Section, r.Sections, r.SectionFallback = score.Promo, score.Section, score.Sections, score.SectionFallback
		}
		var cursor *frontCursor
		stories, cursor = rankFrontTail(stories, positions, pageSize)
		if cursor != nil {
			return stories, cursor, nil
		}
	}
	var nextCursor *frontCursor
	if hitScanCap && after != nil {
		rest, err := s.frontPublicationBatch(ctx, after, 1)
		if err != nil {
			return nil, nil, err
		}
		if len(rest) > 0 {
			nextCursor = after
		}
	} else if len(stories) == limit && lastIncluded != nil {
		probeSize := len(excluded) + 1
		if section != "" {
			probeSize = 1
		}
		rest, err := s.frontPublicationBatch(ctx, lastIncluded, probeSize)
		if err != nil {
			return nil, nil, err
		}
		if section != "" {
			if len(rest) > 0 {
				nextCursor = lastIncluded
			}
		} else {
			for _, pub := range rest {
				var meta frontPublicationMeta
				if err := json.Unmarshal(pub.Metadata, &meta); err == nil && meta.PublicationID != "" && excluded[meta.PublicationID] {
					continue
				}
				nextCursor = lastIncluded
				break
			}
		}
	}
	return stories, nextCursor, nil
}

// rankFrontTail keeps SQL positions separate from display timestamps. A
// score refresh between requests cannot change which rows have been shown.
func rankFrontTail(rows []FrontStory, positions []*frontCursor, limit int) ([]FrontStory, *frontCursor) {
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	prominence := func(r FrontStory) float64 {
		if r.Prominence != nil {
			return *r.Prominence
		}
		return 0
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := rows[order[i]], rows[order[j]]
		if a.Promo != b.Promo {
			return !a.Promo
		}
		return prominence(a) > prominence(b)
	})
	page := make([]FrontStory, min(limit, len(rows)))
	shown := make([]bool, len(rows))
	for j, i := range order[:len(page)] {
		page[j] = rows[i]
		shown[i] = true
	}
	if len(rows) <= limit {
		return page, nil
	}
	first := 0
	for shown[first] {
		first++
	}
	if first == limit {
		return page, positions[first-1]
	}
	next := positions[first]
	next.Resume = &frontTailResume{Inclusive: true}
	for i := first + 1; i < len(rows); i++ {
		if shown[i] {
			next.Resume.Promoted = append(next.Resume.Promoted, rows[i].PublicationID)
		}
	}
	return page, next
}

// opinionRespondsTo is the story an opinion piece answers. The verified link
// is stored in the version metadata at publish; a manifest that carries one
// (older or future writers) is read first.
func opinionRespondsTo(manifest *types.OpedRespondsTo, meta *versionLink) *types.OpedRespondsTo {
	if manifest != nil && strings.TrimSpace(manifest.PublicationVersionID) != "" {
		out := *manifest
		return &out
	}
	if meta == nil || strings.TrimSpace(meta.PublicationVersionID) == "" {
		return nil
	}
	return &types.OpedRespondsTo{
		PublicationVersionID: meta.PublicationVersionID,
		RoutePath:            meta.RoutePath,
		PublicationID:        meta.PublicationID,
	}
}

// frontManifestFields is the part of a version manifest a front row reads.
type frontManifestFields struct {
	StructuredSourceEntities json.RawMessage       `json:"structured_source_entities"`
	Title                    string                `json:"title"`
	StorageRef               string                `json:"storage_ref"`
	BodyDoc                  json.RawMessage       `json:"body_doc"`
	AccessPolicy             json.RawMessage       `json:"access_policy"`
	Anchors                  []PublicationAnchor   `json:"anchors"`
	Prominence               *float64              `json:"prominence,omitempty"`
	RespondsTo               *types.OpedRespondsTo `json:"responds_to,omitempty"`
}

func (s *Service) frontManifest(ctx context.Context, og *ObjectGraphStore, versionCanonicalID string) (frontManifestFields, error) {
	var out frontManifestFields
	edges, err := og.ListEdgesByKind(ctx, versionCanonicalID, "has_manifest")
	if err != nil {
		return out, fmt.Errorf("platform front: manifest edges of %s: %w", versionCanonicalID, err)
	}
	if len(edges) == 0 {
		return out, fmt.Errorf("platform front: no manifest for %s", versionCanonicalID)
	}
	obj, err := og.GetObject(ctx, edges[0].ToID)
	if err != nil {
		return out, fmt.Errorf("platform front: get manifest of %s: %w", versionCanonicalID, err)
	}
	if err := json.Unmarshal(obj.Body, &out); err != nil {
		return out, fmt.Errorf("platform front: parse manifest of %s: %w", versionCanonicalID, err)
	}
	return out, nil
}

// dekFromBodyDoc is a story's first paragraph, its citations left out.
func dekFromBodyDoc(raw json.RawMessage) string {
	if len(strings.TrimSpace(string(raw))) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return ""
	}
	var doc texturedoc.StructuredTextureDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ""
	}
	for _, block := range doc.Doc.Content {
		if block.Type != "paragraph" {
			continue
		}
		var b strings.Builder
		for _, n := range block.Content {
			switch n.Type {
			case "text":
				b.WriteString(n.Text)
			case "hard_break":
				b.WriteByte(' ')
			}
		}
		if text := truncateDek(b.String()); text != "" {
			return text
		}
	}
	return ""
}

// dekFromText is the first paragraph of a projected body that is not a
// heading, a list, a quote or a code fence.
func dekFromText(content string) string {
	for _, para := range strings.Split(content, "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" || strings.HasPrefix(para, "#") || strings.HasPrefix(para, ">") || strings.HasPrefix(para, "```") || strings.HasPrefix(para, "- ") || para == "---" {
			continue
		}
		if text := truncateDek(para); text != "" {
			return text
		}
	}
	return ""
}

// truncateDek collapses whitespace and cuts at a word within frontDekRunes.
func truncateDek(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= frontDekRunes {
		return text
	}
	runes := []rune(text)
	cut := string(runes[:frontDekRunes])
	if i := strings.LastIndex(cut, " "); i > frontDekRunes/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.-") + "…"
}
