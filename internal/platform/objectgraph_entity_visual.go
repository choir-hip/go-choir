package platform

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// EntityVisualPath is the route a research desk's choir.EntityVisual (and the
// host, ahead of a research turn) reaches: POST with an EntityVisualRequest.
const EntityVisualPath = "/internal/platform/entities/visual"

// EntityVisualRequest names an owner's entity by its canonical id, its entity
// id (wd:Q<n> or ent:<hex>) or its name.
type EntityVisualRequest struct {
	OwnerID    string `json:"owner_id"`
	ComputerID string `json:"computer_id"`
	Entity     string `json:"entity"`
}

// resolveEntityVisualSubject finds the owner's choir.entity a key names. A name
// matches the entity's name or a recorded alias, normalised, and only when it
// names exactly one entity.
func (s *Service) resolveEntityVisualSubject(ctx context.Context, og *ObjectGraphStore, owner, key string) (EntityVisualSubject, bool, error) {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 512 {
		return EntityVisualSubject{}, false, nil
	}
	canonical := ""
	switch {
	case strings.HasPrefix(key, "obj:"+string(ogKindEntity)+":"):
		canonical = key
	case types.EntityIDRE.MatchString(key):
		id, err := entityCanonicalFor(owner, key)
		if err != nil {
			return EntityVisualSubject{}, false, nil
		}
		canonical = id
	default:
		lex, err := s.entityLexicon(ctx, og, owner)
		if err != nil {
			return EntityVisualSubject{}, false, err
		}
		norm := types.NormalizeEntityName(key)
		for _, e := range lex.all() {
			names := append([]string{e.Name}, e.Aliases...)
			for _, n := range names {
				if types.NormalizeEntityName(n) != norm || norm == "" {
					continue
				}
				if canonical != "" && canonical != e.Canonical {
					return EntityVisualSubject{}, false, nil
				}
				canonical = e.Canonical
				break
			}
		}
	}
	if canonical == "" {
		return EntityVisualSubject{}, false, nil
	}
	obj, err := og.GetObject(ctx, canonical)
	if errors.Is(err, objectgraph.ErrNotFound) {
		return EntityVisualSubject{}, false, nil
	}
	if err != nil {
		return EntityVisualSubject{}, false, err
	}
	if obj.Tombstone || obj.ObjectKind != ogKindEntity || obj.OwnerID != owner {
		return EntityVisualSubject{}, false, nil
	}
	var row entityRow
	if json.Unmarshal(obj.Body, &row) != nil || strings.TrimSpace(row.Name) == "" {
		return EntityVisualSubject{}, false, nil
	}
	qid := strings.TrimSpace(row.WikidataID)
	if qid == "" && strings.HasPrefix(row.EntityID, "wd:") {
		qid = strings.TrimPrefix(row.EntityID, "wd:")
	}
	return EntityVisualSubject{CanonicalID: obj.CanonicalID, Name: row.Name, WikidataID: qid}, true, nil
}

// EnsureOwnerEntityVisual resolves one of the owner's entities and ensures its
// picture. An entity the owner does not have is not an error: the answer says
// so (Status "unknown").
func (s *Service) EnsureOwnerEntityVisual(ctx context.Context, owner, key string) (EntityVisual, error) {
	og := s.ogStore()
	if og == nil {
		return EntityVisual{}, errors.New("entity visual: object graph store unavailable")
	}
	subject, ok, err := s.resolveEntityVisualSubject(ctx, og, strings.TrimSpace(owner), key)
	if err != nil {
		return EntityVisual{}, err
	}
	if !ok {
		return EntityVisual{Entity: strings.TrimSpace(key), Status: "unknown"}, nil
	}
	return s.EnsureEntityVisual(ctx, subject)
}

// HandleEntityVisual handles POST /internal/platform/entities/visual.
func (h *ObjectGraphHandler) HandleEntityVisual(w http.ResponseWriter, r *http.Request) {
	var req EntityVisualRequest
	if !h.corpusReplGate(w, r, &req, func() string { return req.OwnerID }, func() string { return req.ComputerID }) {
		return
	}
	if h.readyService == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "entity visuals are not configured"})
		return
	}
	res, err := h.readyService.EnsureOwnerEntityVisual(r.Context(), req.OwnerID, req.Entity)
	if err != nil {
		corpusReplFailure(w, "entity_visual", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
