package platform

// Capture-level entity links in Store B (gap #2 of
// docs/design/capture-desk-entity-visuals-and-exact-textures-2026-12-21.md).
//
// Captures arrive in Store B through sourcegraph.WriteCaptures (the hot path
// of HandleCaptures), and the ready list reads live mentions_entity edges that
// start at capture canonical ids. Before this bridge, only published stories
// wrote mentions_entity edges, so capture_ready.go had no capture-entity links
// to find. Here each live public capture is matched against the owner's
// existing choir.entity lexicon (names, aliases, and near/initials lookups
// already built from Store B) and every unambiguous hit becomes one
// deterministic, idempotent mentions_entity edge from the capture to the
// canonical entity row. Owner-private captures are skipped, no entity is
// minted from a capture, and ambiguous names are left for the judge.

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// RecordCaptureEntityLinks derives and persists a capture's mentions_entity
// edges to existing Store B choir.entity rows. It is idempotent, never mints
// entities, skips tombstoned/superseded/owner-private captures, and returns
// the number of live edges changed. When title or text is empty it falls back
// to the stored capture metadata and lead passage.
func (s *Service) RecordCaptureEntityLinks(ctx context.Context, owner, computer, captureID, title, text string) (int, error) {
	owner = strings.TrimSpace(owner)
	computer = strings.TrimSpace(computer)
	captureID = strings.TrimSpace(captureID)
	if s == nil || s.store == nil || owner == "" || captureID == "" {
		return 0, nil
	}
	og := s.ogStore()
	if og == nil {
		return 0, nil
	}
	obj, err := og.GetObject(ctx, captureID)
	if err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return 0, nil
		}
		return 0, err
	}
	if obj.ObjectKind != objectgraph.WebCaptureObjectKind || obj.Tombstone || strings.TrimSpace(obj.SupersededBy) != "" {
		return 0, nil
	}
	if strings.TrimSpace(obj.OwnerID) != owner {
		return 0, nil
	}
	if captureMetadataIsOwnerPrivate(obj.Metadata) {
		return 0, nil
	}
	if strings.TrimSpace(title) == "" || strings.TrimSpace(text) == "" {
		if meta, merr := objectgraph.WebCaptureMetadataFromObject(obj); merr == nil {
			if strings.TrimSpace(title) == "" {
				title = meta.Title
			}
			if strings.TrimSpace(text) == "" && s.captureBodies != nil {
				hash := strings.TrimPrefix(strings.TrimSpace(meta.ExtractedTextBlobID), "sha256:")
				if len(hash) == 64 {
					if lead, lerr := captureLeadPassage(s.captureBodies, hash); lerr == nil {
						text = lead
					}
				}
			}
		}
	}
	lex, err := s.entityLexicon(ctx, og, owner)
	if err != nil {
		return 0, err
	}
	return s.recordCaptureEntityLinksWithLexicon(ctx, og, lex, captureID, title, text, time.Now().UTC())
}

func captureRoleRank(role string) int {
	switch role {
	case types.EntityRoleCentral:
		return 3
	case types.EntityRoleIncidental:
		return 2
	case types.EntityRoleTentative:
		return 1
	default:
		return 0
	}
}

func (s *Service) recordCaptureEntityLinksWithLexicon(ctx context.Context, og *ObjectGraphStore, lex *entityLexicon, captureID, title, text string, now time.Time) (int, error) {
	if og == nil || lex == nil {
		return 0, nil
	}
	title = strings.TrimSpace(title)
	text = strings.TrimSpace(text)
	if title == "" && text == "" {
		return 0, nil
	}
	raws := lex.mentionsFor(title, text, nil)
	desired := map[string]string{}
	for _, m := range raws {
		if !m.hit || m.ambiguous || len(m.cands) != 1 {
			continue
		}
		c := m.cands[0]
		e, ok := lex.entity(c.id)
		if !ok || strings.TrimSpace(e.Canonical) == "" {
			continue
		}
		role := types.EntityRoleTentative
		if c.via == "exact" {
			if m.stats.InTitle || m.stats.InLead {
				role = types.EntityRoleCentral
			} else {
				role = types.EntityRoleIncidental
			}
		}
		if captureRoleRank(role) > captureRoleRank(desired[e.Canonical]) {
			desired[e.Canonical] = role
		}
	}
	if len(desired) == 0 {
		return 0, nil
	}
	live := false
	existing, err := og.ListEdges(ctx, objectgraph.EdgeFilter{
		FromID:    captureID,
		Kind:      edgeMentionsEntity,
		Tombstone: &live,
		Limit:     mentionEdgeLimit,
	})
	if err != nil {
		return 0, err
	}
	byTo := map[string][]objectgraph.Edge{}
	for _, e := range existing {
		byTo[e.ToID] = append(byTo[e.ToID], e)
	}
	targets := make([]string, 0, len(desired))
	for canonical := range desired {
		targets = append(targets, canonical)
	}
	sort.Strings(targets)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	changed := 0
	for _, canonical := range targets {
		role := desired[canonical]
		haveRole := false
		for _, e := range byTo[canonical] {
			if mentionRole(e) == role {
				haveRole = true
				continue
			}
			e.Tombstone = true
			if err := og.PutEdge(ctx, e); err != nil {
				return changed, err
			}
			changed++
		}
		if haveRole {
			continue
		}
		if err := og.PutEdge(ctx, makeEdge(captureID, canonical, edgeMentionsEntity, now, mentionMetadata(role))); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

func logCaptureEntityLinkError(captureID string, err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	log.Printf("corpusd: capture entity links %s: %v", captureID, err)
}
