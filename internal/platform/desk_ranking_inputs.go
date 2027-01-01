package platform

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// DeskRankingInput is a placement. BeatSlug identifies the selecting category,
// even when Entry.BeatSlug names a nominating subbeat.
type DeskRankingInput struct {
	DecisionID, SourceRevision string
	PublicationID              string
	RevisionID                 string
	BeatSlug                   string
	Rank                       int
	Prominence                 float64
	BeatVersionID              string
	Entry                      types.FrontEditionEntry
}

// FrontRankingInputs reads category heads once, in CanonicalSections order,
// retaining committed ranks and repeated placements. Each story resolves and
// checks access at its own read, as on a live desk. This is not a transactional
// snapshot or an authorization for later publication. Latency includes one
// desk scan and serial pin checks per category and placement, with no child
// traversal, rendered documents, or cache across calls.
func (s *Service) FrontRankingInputs(ctx context.Context, owner string) ([]DeskRankingInput, error) {
	s.frontMu.RLock()
	allowed := s.autopaperOwners[owner]
	s.frontMu.RUnlock()
	if !allowed {
		return nil, errInvalidFrontEdition
	}
	heads, err := s.deskHeads(ctx)
	if err != nil {
		return nil, err
	}
	bySlug := make(map[string]DeskLink)
	for _, h := range heads {
		if h.Owner == owner {
			bySlug[h.DeskSlug] = h.DeskLink
		}
	}
	var inputs []DeskRankingInput
	for _, slug := range types.CanonicalSections() {
		link, ok := bySlug[slug]
		if !ok {
			continue
		}
		pin, err := s.deskPin(ctx, nil, owner, link)
		if err != nil {
			return nil, err
		}
		// Only direct story entries participate. Child links have independent heads.
		direct := DeskMetadata{DeskSlug: slug, Entries: pin.vm.Entries}
		_, _, live, _, err := s.readDeskPins(ctx, owner, &direct, liveDesk)
		if err != nil {
			return nil, err
		}
		for _, entry := range live.Entries {
			inputs = append(inputs, DeskRankingInput{
				DecisionID: pin.vm.DecisionID, SourceRevision: pin.vm.SourceRevisionID, PublicationID: entry.PublicationID, RevisionID: entry.RevisionID,
				BeatSlug: slug, Rank: entry.Rank, Prominence: entry.Prominence,
				BeatVersionID: pin.vm.PublicationVersionID, Entry: entry,
			})
		}
	}
	return inputs, nil
}

// programInputs includes the current reporting day (rolling 24h) even when
// no editor has nominated a story. A committed placement has no age cutoff.
// An observation has no editorial rank or category decision. Never infer
// authority from a scorer label, or attach a stale revision's measurement.
func (s *Service) programInputs(ctx context.Context, owner string, clock int64) ([]DeskRankingInput, error) {
	rows, err := s.FrontRankingInputs(ctx, owner)
	if err != nil {
		return nil, err
	}
	at := time.Unix(clock, 0).UTC()
	scores := s.frontImportance.load(at)
	assigned := map[string]bool{}
	for _, r := range rows {
		assigned[r.PublicationID] = true
	}
	candidates, err := s.store.corpus().QueryContext(ctx, `SELECT metadata FROM og_objects WHERE object_kind='choir.publication' AND owner_id=? AND NOT tombstone AND updated_at>=? AND updated_at<? ORDER BY canonical_id`, owner, at.Add(-24*time.Hour), at)
	if err != nil {
		return nil, err
	}
	var metas []frontPublicationMeta
	defer candidates.Close()
	for candidates.Next() {
		var raw string
		if err := candidates.Scan(&raw); err != nil {
			return nil, err
		}
		var m frontPublicationMeta
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, err
		}
		if m.OwnerID == owner && s.isAutopaperStory(m) && m.State == "published" && !assigned[m.PublicationID] {
			metas = append(metas, m)
		}
	}
	if err := candidates.Err(); err != nil {
		return nil, err
	}
	for _, m := range metas {
		e := types.FrontEditionEntry{PublicationID: m.PublicationID, RoutePath: m.RoutePath}
		pin, err := s.publicPin(ctx, nil, owner, e, "", liveDesk)
		if err != nil {
			return nil, err
		}
		if pin == nil {
			continue
		}
		e.RevisionID, e.VersionNumber = pin.vm.SourceRevisionID, pin.vm.Revision
		strength := programProminence(pin.manifest.Prominence, scores[e.PublicationID], e.VersionNumber)
		if strength >= 0 {
			e.Prominence = strength
		}
		rows = append(rows, DeskRankingInput{PublicationID: e.PublicationID, RevisionID: e.RevisionID, BeatSlug: "observation", Prominence: strength, Entry: e})
	}
	return rows, nil
}

// An observation can reach Front before the scorer sees this version.
// Zero is a measurement. Only absence or invalid input yields -1.
func programProminence(manifest *float64, score frontImportanceRow, version int) float64 {
	valid := func(p *float64) bool {
		return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) && *p >= 0 && *p <= 1
	}
	if valid(manifest) {
		return *manifest
	}
	if score.Revision == version && valid(score.Prominence) {
		return *score.Prominence
	}
	return -1
}
