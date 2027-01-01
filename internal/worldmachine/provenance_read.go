package worldmachine

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// GetBacking reads the current attachment, including split/merge reassignment.
func (s *Store) GetBacking(ctx context.Context, source string) (Backing, bool, error) {
	if err := s.checkReady(); err != nil {
		return Backing{}, false, err
	}
	cid, err := s.canonicalID(KindBacking, source)
	if err != nil {
		return Backing{}, false, err
	}
	obj, ok, err := s.loadEgressLiveObject(ctx, cid)
	if !ok || err != nil {
		return Backing{}, false, err
	}
	var b Backing
	if err := json.Unmarshal(obj.Body, &b); err != nil {
		return Backing{}, false, err
	}
	return b, b.SourceID == source, nil
}

// TextureRevisionEvents returns just the candidates for publication ID,
// slug and version resolution. Never publish this partial view to the cache.
func (s *Store) TextureRevisionEvents(ctx context.Context) (*Snapshot, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	rows, err := s.backend.LoadWMProvenance(ctx, s.scope.OwnerID, s.scope.ComputerID, KindEvent, "")
	if err != nil {
		return nil, err
	}
	snap := newWorldSnapshot()
	for _, o := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		op, err := decodeSnapshotOp(o)
		if err != nil {
			return nil, err
		}
		op.apply(snap)
	}
	return snap, nil
}

// OutletSnapshot follows only the reachable Law L9 graph. UnderlyingOutlets
// still makes the final privacy, citation and publisher decisions on the
// canonical records. Retired edges are neither necessary nor sufficient.
func (s *Store) OutletSnapshot(ctx context.Context, root string) (*Snapshot, error) {
	snap := newWorldSnapshot()
	queue := []string{root}
	seen := map[string]bool{}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if seen[id] || id == "" {
			continue
		}
		seen[id] = true
		ev, ok, err := s.GetEvent(ctx, id)
		if err != nil {
			return nil, err
		}
		if !ok || ev.Envelope.ID != id {
			continue
		}
		snap.Events[id] = ev
		if IsOwnerPrivateEvent(ev) {
			continue
		}
		for _, kind := range []objectgraph.ObjectKind{KindBacking, KindCitation} {
			rows, err := s.backend.LoadWMProvenance(ctx, s.scope.OwnerID, s.scope.ComputerID, kind, id)
			if err != nil {
				return nil, err
			}
			// Citations is a map. Apply rows and enqueue targets in canonical
			// order regardless of the store's retrieval order.
			if kind == KindCitation {
				slices.SortFunc(rows, func(a, b objectgraph.Object) int { return cmp.Compare(a.CanonicalID, b.CanonicalID) })
			}
			for _, o := range rows {
				if kind == KindCitation {
					var c Citation
					if err := json.Unmarshal(o.Body, &c); err != nil {
						return nil, err
					}
					if c.FromEventID != id || !isCorroboratingCitation(c.Kind) || strings.TrimSpace(c.AuthorEntityID) == "" || strings.TrimSpace(c.AuthorEntityID) != ev.Envelope.AuthorEntityID {
						continue
					}
					snap.Citations[citationKey(id, c.ToEventID)] = c
					queue = append(queue, c.ToEventID)
					continue
				}
				var b Backing
				if err := json.Unmarshal(o.Body, &b); err != nil {
					return nil, err
				}
				if b.EventID != id {
					continue
				}
				cid, err := s.canonicalID(KindSource, b.SourceID)
				if err != nil {
					return nil, err
				}
				obj, live, err := s.loadEgressLiveObject(ctx, cid)
				if err != nil {
					return nil, err
				}
				if !live {
					continue
				}
				op, err := decodeSnapshotOp(obj)
				if err != nil {
					return nil, err
				}
				op.apply(snap)
				snap.Backings[b.SourceID] = b
			}
		}
	}
	return snap, nil
}
