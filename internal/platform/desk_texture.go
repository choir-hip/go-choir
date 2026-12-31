package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const deskDocPrefix = "newsroom-desk:"

type DeskLink struct {
	DeskSlug      string `json:"desk_slug"`
	PublicationID string `json:"publication_id"`
	RoutePath     string `json:"route_path"`
	RevisionID    string `json:"desk_revision_id"`
	Version       int    `json:"desk_version"`
}

type DeskMetadata struct {
	DeskSlug       string                    `json:"desk_slug"`
	ParentDeskSlug string                    `json:"parent_desk_slug"`
	ChildDeskSlugs []string                  `json:"child_desk_slugs"`
	Children       []DeskLink                `json:"children"`
	Entries        []types.FrontEditionEntry `json:"entries"`
	omittedIDs     []string                  // private, only persisted on versionMetadata
	ThreeCast      *types.DeskCastSummary    `json:"three_cast"`
	DecisionID     string                    `json:"decision_id"`
	DecisionHash   string                    `json:"decision_hash"`
}

type DeskTexture struct {
	raw *DeskMetadata // original ranks and exclusions, including revoked pins
	*DeskMetadata
	Version        int             `json:"version"`
	VersionID      string          `json:"publication_version_id"`
	RoutePath      string          `json:"route_path"`
	BodyDoc        json.RawMessage `json:"body_doc"`
	SourceEntities json.RawMessage `json:"source_entities"`
}

type deskHead struct {
	DeskLink
	Owner string `json:"owner_id"`
	State string `json:"state"`
	Mode  string `json:"publish_mode"`
}

// Seek only the desk namespace in the existing source_doc_id index. Never
// infer live desks from untrusted legacy edition keys or entity names.
func (s *Service) deskHeads(ctx context.Context) ([]deskHead, error) {
	query := `SELECT p.metadata FROM og_objects p WHERE p.object_kind='choir.publication' AND p.metadata::jsonb->>'publish_mode'='desk' AND NOT p.tombstone`
	if s.store.lookupKeyLiveFor("choir.publication", "source_doc_id") {
		query = `SELECT p.metadata FROM og_lookup_field_keys k JOIN og_objects p ON p.canonical_id=k.canonical_id WHERE k.object_kind='choir.publication' AND k.lookup_field='source_doc_id' AND k.lookup_key >= 'newsroom-desk:' AND k.lookup_key < 'newsroom-desk;' AND NOT p.tombstone`
	}
	rows, err := s.store.corpus().QueryContext(ctx, query+" ORDER BY p.metadata::jsonb->>'desk_slug'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var heads []deskHead
	seen := map[string]bool{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var h deskHead
		if err := json.Unmarshal([]byte(raw), &h); err != nil {
			return nil, err
		}
		s.frontMu.RLock()
		allowed := s.autopaperOwners[h.Owner]
		s.frontMu.RUnlock()
		if !allowed || h.Mode != PublishModeDesk || h.DeskSlug == "" || h.DeskSlug != "front" && types.CanonicalBeat(h.DeskSlug) != h.DeskSlug {
			continue
		}
		if seen[h.DeskSlug] || h.State != "published" || h.Version < 1 || h.PublicationID != types.StoryPublicationID(h.Owner, deskDocPrefix+h.DeskSlug) {
			return nil, errInvalidFrontEdition
		}
		seen[h.DeskSlug] = true
		heads = append(heads, h)
	}
	return heads, rows.Err()
}

func deskSlug(section string) string {
	if section == "" || section == "front" {
		return "front"
	}
	return types.CanonicalBeat(section)
}

func (s *Service) deskPin(ctx context.Context, tx *sql.Tx, owner string, link DeskLink) (*pinnedFrontStory, error) {
	r := types.FrontEditionEntry{PublicationID: link.PublicationID, RoutePath: link.RoutePath, RevisionID: link.RevisionID, VersionNumber: link.Version}
	pin, err := s.publicPin(ctx, tx, owner, r, link.DeskSlug)
	if err == nil && (pin == nil || pin.vm.RoutePath != link.RoutePath || pin.vm.PublicationVersionID != publicationVersionID(link.PublicationID, link.Version)) {
		return nil, errInvalidFrontEdition
	}
	return pin, err
}

// Build from public manifest titles, never guest-provided quotations. The
// second pass takes share locks in the transaction that advances the head.
func (s *Service) deskPins(ctx context.Context, tx *sql.Tx, owner string, d *DeskMetadata) ([]texturedoc.DeskPin, []*pinnedFrontStory, error) {
	var pins []texturedoc.DeskPin
	var stories []*pinnedFrontStory
	add := func(p *pinnedFrontStory) {
		pins = append(pins, texturedoc.DeskPin{PublicationID: p.vm.PublicationID, RevisionID: p.vm.SourceRevisionID, Route: p.vm.RoutePath, Version: p.vm.Revision, Quote: p.manifest.Title})
	}
	for i, r := range d.Entries {
		p, err := s.frontPin(ctx, tx, owner, r)
		if err != nil {
			return nil, nil, err
		}
		if p == nil || r.Rank != i+1 || p.vm.RoutePath != r.RoutePath || p.vm.PublicationVersionID != publicationVersionID(r.PublicationID, r.VersionNumber) {
			return nil, nil, errInvalidFrontEdition
		}
		add(p)
		stories = append(stories, p)
	}
	for _, child := range d.Children {
		if types.ParentDesk(child.DeskSlug) != d.DeskSlug || types.CanonicalBeat(child.DeskSlug) == "" {
			return nil, nil, errInvalidFrontEdition
		}
		p, err := s.deskPin(ctx, tx, owner, child)
		if err != nil {
			return nil, nil, err
		}
		add(p)
	}
	return pins, stories, nil
}

// readDeskPins resolves a published desk's pins at read time: structural
// corruption and store errors still fail closed, while individual stories or
// child desks that were later merged, withdrawn, or policy-revoked are skipped
// so one revoked pin never takes down the public Front or section with a 500.
func (s *Service) readDeskPins(ctx context.Context, owner string, d *DeskMetadata) ([]texturedoc.DeskPin, []*pinnedFrontStory, *DeskMetadata, bool, error) {
	var pins []texturedoc.DeskPin
	var stories []*pinnedFrontStory
	filtered := *d
	filtered.Entries = make([]types.FrontEditionEntry, 0, len(d.Entries))
	filtered.Children = make([]DeskLink, 0, len(d.Children))
	filtered.ChildDeskSlugs = make([]string, 0, len(d.Children))
	dropped := false
	add := func(p *pinnedFrontStory) {
		pins = append(pins, texturedoc.DeskPin{PublicationID: p.vm.PublicationID, RevisionID: p.vm.SourceRevisionID, Route: p.vm.RoutePath, Version: p.vm.Revision, Quote: p.manifest.Title})
	}
	for i, r := range d.Entries {
		if r.Rank != i+1 {
			return nil, nil, nil, false, errInvalidFrontEdition
		}
		p, err := s.frontPin(ctx, nil, owner, r)
		if err != nil {
			return nil, nil, nil, false, err
		}
		if p == nil || p.vm.RoutePath != r.RoutePath || p.vm.PublicationVersionID != publicationVersionID(r.PublicationID, r.VersionNumber) {
			dropped = true
			continue
		}
		add(p)
		stories = append(stories, p)
		filtered.Entries = append(filtered.Entries, r)
	}
	for _, child := range d.Children {
		if types.ParentDesk(child.DeskSlug) != d.DeskSlug || types.CanonicalBeat(child.DeskSlug) == "" {
			return nil, nil, nil, false, errInvalidFrontEdition
		}
		p, err := s.deskPin(ctx, nil, owner, child)
		if err != nil {
			if errors.Is(err, errInvalidFrontEdition) {
				dropped = true
				continue
			}
			return nil, nil, nil, false, err
		}
		add(p)
		filtered.Children = append(filtered.Children, child)
		filtered.ChildDeskSlugs = append(filtered.ChildDeskSlugs, child.DeskSlug)
	}
	return pins, stories, &filtered, dropped, nil
}

func (s *Service) checkDeskWrite(ctx context.Context, tx *sql.Tx, owner, id string, revision int, d *DeskMetadata) error {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?,0))`, id); err != nil {
		return err
	}
	var prior int
	err := tx.QueryRowContext(ctx, `SELECT (metadata::jsonb->>'desk_version')::int FROM og_objects WHERE canonical_id=? FOR UPDATE`, id).Scan(&prior)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if prior+1 != revision {
		return ErrFrontEditionConflict
	}
	_, _, err = s.deskPins(ctx, tx, owner, d)
	return err
}

func (s *Service) publishDesk(ctx context.Context, owner, computer string, e types.FrontEdition) error {
	e = types.NormalizeFrontEdition(e)
	slug := deskSlug(e.Section)
	if slug == "" || types.ValidateFrontEdition(e) != nil || len(e.Entries) > types.MaxNewsroomEditorialEntries {
		return errInvalidFrontEdition
	}
	s.frontMu.RLock()
	allowed := s.autopaperOwners[owner]
	s.frontMu.RUnlock()
	if !allowed || computer == "" {
		return errInvalidFrontEdition
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	heads, err := s.deskHeads(ctx)
	if err != nil {
		return err
	}
	d := &DeskMetadata{DeskSlug: slug, ParentDeskSlug: types.ParentDesk(slug), Entries: e.Entries, DecisionID: e.EditionID, DecisionHash: sha256Hex(mustJSONRaw(e)), ThreeCast: e.ThreeCast}
	for _, om := range e.Omissions {
		d.omittedIDs = append(d.omittedIDs, om.PublicationID)
	}
	revision := 1
	for _, h := range heads {
		if h.DeskSlug == slug {
			if h.Owner != owner {
				return ErrFrontEditionConflict
			}
			prior, err := s.deskPin(ctx, nil, owner, h.DeskLink)
			if err != nil {
				return err
			}
			if prior.vm.DecisionID == e.EditionID {
				if prior.vm.DecisionHash == d.DecisionHash {
					return nil
				}
				return ErrFrontEditionConflict
			}
			if prior.vm.DecisionID != e.PredecessorEditionID {
				return ErrFrontEditionConflict
			}
			revision = h.Version + 1
		}
		// Stories take priority. The v4.1 vocabulary has 36 slots. Select
		// direct children in stable slug order and list every desk in Sections.
		if h.Owner == owner && types.ParentDesk(h.DeskSlug) == slug && len(d.Entries)+len(d.Children) < texturedoc.MaxTransclusions {
			d.Children = append(d.Children, h.DeskLink)
			d.ChildDeskSlugs = append(d.ChildDeskSlugs, h.DeskSlug)
		}
	}
	if revision == 1 {
		legacy, err := readFrontHeadForSection(ctx, s.store.corpus(), e.Section)
		if err != nil {
			return err
		}
		if legacy != e.PredecessorEditionID {
			return ErrFrontEditionConflict
		}
	}
	pins, _, err := s.deskPins(ctx, nil, owner, d)
	if err != nil {
		return err
	}
	docID := deskDocPrefix + slug
	doc, entities, err := texturedoc.DeskDocument(docID, pins)
	if err != nil {
		return fmt.Errorf("%w: %v", errInvalidFrontEdition, err)
	}
	_, err = s.publishTextureLocked(ctx, PublishTextureRequest{OwnerID: owner, ComputerID: computer, PublishMode: PublishModeDesk, SourceDocID: docID, SourceRevisionID: e.FrontRevisionID, RevisionNumber: revision, Title: deskLabel(slug), Slug: "desk-" + strings.ReplaceAll(slug, "/", "-"), BodyDoc: mustJSONRaw(doc), SourceEntities: mustJSONRaw(entities)}, d)
	return err
}

func deskLabel(slug string) string {
	words := strings.Fields(strings.NewReplacer("/", " / ", "-", " ").Replace(slug))
	for i, w := range words {
		if w == "us" || w == "ai" {
			words[i] = strings.ToUpper(w)
		} else {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// A cursor stays on the immutable version that issued it. Only a missing
// publication permits fallback to legacy editions.
func (s *Service) readDesk(ctx context.Context, slug string, after *frontCursor) (*DeskTexture, []*pinnedFrontStory, []deskHead, error) {
	heads, err := s.deskHeads(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, h := range heads {
		if h.DeskSlug != slug {
			continue
		}
		if after != nil {
			v, err := strconv.Atoi(strings.TrimPrefix(after.EditionID, h.PublicationID+"-v"))
			if err != nil || v < 1 || v > h.Version || after.EditionID != publicationVersionID(h.PublicationID, v) {
				return nil, nil, nil, ErrInvalidFrontCursor
			}
			id, err := publicationVersionCanonicalID(h.Owner, after.EditionID)
			if err != nil {
				return nil, nil, nil, err
			}
			obj, err := s.ogStore().GetObject(ctx, id)
			if err != nil {
				return nil, nil, nil, err
			}
			vm, err := decodeVersionMetadata(obj)
			if err != nil {
				return nil, nil, nil, err
			}
			h.Version, h.RevisionID = v, vm.SourceRevisionID
		}
		pin, err := s.deskPin(ctx, nil, h.Owner, h.DeskLink)
		if err != nil {
			return nil, nil, nil, err
		}
		d := pin.vm.DeskMetadata
		if d == nil {
			return nil, nil, nil, errInvalidFrontEdition
		}
		pins, stories, filtered, dropped, err := s.readDeskPins(ctx, h.Owner, d)
		if err != nil {
			return nil, nil, nil, err
		}
		bodyDoc := pin.manifest.BodyDoc
		sourceEntities := pin.manifest.StructuredSourceEntities
		if len(pins) == 0 {
			bodyDoc, sourceEntities = nil, nil
		} else {
			doc, entities, err := texturedoc.DeskDocument(deskDocPrefix+slug, pins)
			if err != nil {
				return nil, nil, nil, errInvalidFrontEdition
			}
			rebuiltDoc, rebuiltEntities := mustJSONRaw(doc), mustJSONRaw(entities)
			if !dropped {
				if string(rebuiltDoc) != string(pin.manifest.BodyDoc) || string(rebuiltEntities) != string(pin.manifest.StructuredSourceEntities) {
					return nil, nil, nil, errInvalidFrontEdition
				}
			} else {
				bodyDoc, sourceEntities = rebuiltDoc, rebuiltEntities
			}
		}
		d.omittedIDs = pin.vm.DeskOmittedIDs
		return &DeskTexture{raw: d, DeskMetadata: filtered, Version: h.Version, VersionID: pin.vm.PublicationVersionID, RoutePath: h.RoutePath, BodyDoc: bodyDoc, SourceEntities: sourceEntities}, stories, heads, nil
	}
	return nil, nil, heads, nil
}

func (s *Service) deskPage(ctx context.Context, section string, limit int, after *frontCursor) (*FrontPage, error) {
	d, stories, heads, err := s.readDesk(ctx, deskSlug(section), after)
	if err != nil || d == nil {
		return nil, err
	}
	page := &FrontPage{EditionID: d.VersionID, Stories: []FrontStory{}}
	for _, slug := range types.CanonicalSections() {
		page.Sections = append(page.Sections, FrontSectionInfo{ID: slug, Label: deskLabel(slug)})
	}
	for _, h := range heads {
		if strings.Contains(h.DeskSlug, "/") {
			page.Sections = append(page.Sections, FrontSectionInfo{ID: h.DeskSlug, Label: deskLabel(h.DeskSlug)})
		}
	}
	og := s.ogStore()
	nested := strings.Contains(d.DeskSlug, "/")
	var tailAfter *frontCursor
	if after != nil && after.CanonicalID != "" {
		if nested {
			return nil, ErrInvalidFrontCursor
		}
		tailAfter = after
	} else {
		offset := 0
		if after != nil {
			offset = after.Offset
			if offset > len(d.raw.Entries) || nested && offset == len(d.raw.Entries) {
				return nil, ErrInvalidFrontCursor
			}
		}
		for i, p := range stories {
			r := d.Entries[i]
			if r.Rank <= offset {
				continue
			}
			if len(page.Stories) == limit {
				page.NextCursor = encodeFrontCursor(frontCursor{EditionID: d.VersionID, Offset: r.Rank - 1})
				break
			}
			row := s.frontVersionRow(ctx, p.pub, p.meta, p.version, p.vm, p.manifest, p.count, false)
			row.Prominence, row.Rank, row.IsLead, row.FoldedUnder, row.BeatSlug = &r.Prominence, r.Rank, r.IsLead, r.FoldedUnder, r.BeatSlug
			page.Stories = append(page.Stories, row)
		}
		s.attachFrontEntities(ctx, og, page.Stories)
		s.attachFrontScores(page.Stories, true)
		if nested || page.NextCursor != "" {
			return page, nil
		}
	}
	excluded := make(map[string]bool, len(d.raw.Entries)+len(d.raw.omittedIDs))
	for _, r := range d.raw.Entries {
		excluded[r.PublicationID] = true
	}
	for _, om := range d.raw.omittedIDs {
		excluded[om] = true
	}
	tailSection := d.DeskSlug
	switch tailSection {
	case "front":
		tailSection = ""
	case "technology":
		tailSection = "tech_ai"
	}
	return s.fillEditionTail(ctx, og, page, limit, len(d.raw.Entries), tailAfter, tailSection, excluded)
}

func (h *Handler) HandleDeskTexture(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	if !trustedInternalCaller(r) {
		http.Error(w, "internal caller required", 403)
		return
	}
	slug := r.URL.Query().Get("slug")
	if slug == "" || deskSlug(slug) == "" {
		http.Error(w, "invalid desk", 400)
		return
	}
	d, _, _, err := h.service.readDesk(r.Context(), deskSlug(slug), nil)
	if err != nil {
		http.Error(w, "desk unavailable", 500)
		return
	}
	if d == nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, 200, d)
}
