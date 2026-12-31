package platform

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const frontEditionPrefix = "choir.front_edition:"

var ErrFrontEditionConflict = errors.New("front edition conflict")
var errInvalidFrontEdition = errors.New("invalid front edition")

type frontHead struct {
	EditionID string `json:"edition_id"`
}
type frontQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func frontHeadID(section string) string {
	if section == "" {
		return "head"
	}
	return "head:" + section
}

// Only the absence of the pointer permits chronological fallback. An unreadable
// pointer or missing target is a store failure, never a fresh paper.
func readFrontHead(ctx context.Context, q frontQuery) (string, error) {
	return readFrontHeadForSection(ctx, q, "")
}

func readFrontHeadForSection(ctx context.Context, q frontQuery, section string) (string, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT body FROM og_objects WHERE canonical_id=?`, frontEditionPrefix+frontHeadID(section)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var h frontHead
	if json.Unmarshal(raw, &h) != nil || !types.ValidFrontEditionID(h.EditionID) {
		return "", errors.New("invalid stored front head")
	}
	return h.EditionID, nil
}

func (s *Service) GetCurrentFrontEdition(ctx context.Context) (*types.FrontEdition, error) {
	id, err := readFrontHead(ctx, s.store.corpus())
	if err != nil || id == "" {
		return nil, err
	}
	e, err := s.GetFrontEdition(ctx, id)
	if err == nil && e.Section != "" {
		return nil, errors.New("invalid global front head")
	}
	return e, err
}

func (s *Service) GetFrontEdition(ctx context.Context, id string) (*types.FrontEdition, error) {
	e, _, err := s.frontEditionByID(ctx, id)
	return e, err
}

func (s *Service) frontEditionByID(ctx context.Context, id string) (*types.FrontEdition, string, error) {
	if !types.ValidFrontEditionID(id) {
		return nil, "", errInvalidFrontEdition
	}
	obj, err := s.ogStore().GetObject(ctx, frontEditionPrefix+id)
	if err != nil {
		return nil, "", err
	}
	var e types.FrontEdition
	if obj.Tombstone || obj.ObjectKind != "choir.front_edition" || json.Unmarshal(obj.Body, &e) != nil || e.EditionID != id || types.ValidateFrontEdition(e) != nil {
		return nil, "", errors.New("invalid stored front edition")
	}
	return &e, obj.OwnerID, nil
}

func (s *Service) PutFrontEdition(ctx context.Context, e types.FrontEdition) (*types.FrontEdition, error) {
	return s.putFrontEdition(ctx, "", e)
}

func (s *Service) putFrontEdition(ctx context.Context, owner string, e types.FrontEdition) (*types.FrontEdition, error) {
	e = types.NormalizeFrontEdition(e)
	if err := types.ValidateFrontEdition(e); err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalidFrontEdition, err)
	}
	body, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	tx, err := s.store.corpus().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// A row lock alone cannot serialize two attempts to create the first head.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?,0))`, frontEditionPrefix+frontHeadID(e.Section)); err != nil {
		return nil, err
	}
	var existing []byte
	var priorOwner string
	err = tx.QueryRowContext(ctx, `SELECT owner_id,body FROM og_objects WHERE canonical_id=? AND object_kind='choir.front_edition' AND NOT tombstone`, frontEditionPrefix+e.EditionID).Scan(&priorOwner, &existing)
	if err == nil {
		if (owner != "" && owner != priorOwner) || !bytes.Equal(existing, body) {
			return nil, ErrFrontEditionConflict
		}
		return &e, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	head, err := readFrontHeadForSection(ctx, tx, e.Section)
	if err != nil {
		return nil, err
	}
	if head != e.PredecessorEditionID {
		return nil, ErrFrontEditionConflict
	}
	if head != "" {
		var prior []byte
		err = tx.QueryRowContext(ctx, `SELECT body FROM og_objects WHERE canonical_id=? AND object_kind='choir.front_edition' AND NOT tombstone FOR SHARE`, frontEditionPrefix+head).Scan(&prior)
		if err != nil {
			return nil, err
		}
		var predecessor types.FrontEdition
		if json.Unmarshal(prior, &predecessor) != nil || predecessor.EditionID != head || predecessor.Section != e.Section || types.ValidateFrontEdition(predecessor) != nil {
			return nil, ErrFrontEditionConflict
		}
	}
	if owner == "" {
		// Direct service callers have no guest envelope. Resolve the publisher
		// once, then require all pins to belong to that same Paper.
		rows, err := tx.QueryContext(ctx, `SELECT owner_id, metadata FROM og_objects WHERE object_kind='choir.publication' AND NOT tombstone AND position(? in metadata) > 0`, e.Entries[0].PublicationID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var rowOwner, rawMeta string
			if err := rows.Scan(&rowOwner, &rawMeta); err != nil {
				rows.Close()
				return nil, err
			}
			var pm struct {
				PublicationID string `json:"publication_id"`
			}
			if json.Unmarshal([]byte(rawMeta), &pm) == nil && pm.PublicationID == e.Entries[0].PublicationID {
				owner = rowOwner
				break
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
		if owner == "" {
			return nil, errInvalidFrontEdition
		}
	}
	for _, r := range e.Entries {
		pin, err := s.frontPin(ctx, tx, owner, r)
		if err != nil {
			return nil, err
		}
		if pin == nil {
			return nil, fmt.Errorf("%w: rank %d is not a public story version", errInvalidFrontEdition, r.Rank)
		}
	}
	og := s.ogStore()
	if err = og.insertFrontObject(ctx, tx, owner, e.EditionID, body); err != nil {
		return nil, err
	}
	if err = og.insertFrontObject(ctx, tx, owner, frontHeadID(e.Section), mustJSONRaw(frontHead{e.EditionID})); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &e, nil
}

type pinnedFrontStory struct {
	pub      frontPublicationRow
	meta     frontPublicationMeta
	version  publishedVersion
	vm       versionMetadata
	manifest frontManifestFields
	count    int
}

// frontPinSQL builds the frontPin lookup query with explicit parameter binds on
// og_edges.from_id and ev.to_id. Production og_objects.canonical_id is
// COLLATE "C" while og_edges.from_id uses the database default collation;
// joining og_edges.from_id = p.canonical_id promotes the equality to COLLATE
// "C" and disqualifies idx_og_edges_from.
func frontPinSQL(lock bool, pubID, versionID, routeID, routePath string, versionNumber int) (string, []any) {
	query := `SELECT p.metadata,p.updated_at,v.metadata,m.body,m.body_ref,
 (SELECT count(*) FROM og_edges WHERE from_id=? AND kind='has_version' AND NOT tombstone)
 FROM og_objects p
 JOIN og_objects route ON route.canonical_id=? AND route.object_kind='choir.public_route' AND NOT route.tombstone
 AND route.metadata::jsonb->>'state'='active' AND route.metadata::jsonb->>'target_id'=?
 AND route.metadata::jsonb->>'route_path'=?
 JOIN og_edges ev ON ev.from_id=? AND ev.to_id=? AND ev.kind='has_version' AND NOT ev.tombstone
 JOIN og_objects v ON v.canonical_id=? AND v.object_kind='choir.publication_version' AND NOT v.tombstone
 JOIN og_edges em ON em.from_id=? AND em.kind='has_manifest' AND NOT em.tombstone
 JOIN og_objects m ON m.canonical_id=em.to_id AND m.object_kind='choir.artifact_manifest' AND NOT m.tombstone
 WHERE p.canonical_id=? AND p.object_kind='choir.publication' AND NOT p.tombstone
 AND ev.metadata::jsonb->>'revision'=?`
	if lock {
		query += " FOR SHARE OF route,p,ev,v,em,m"
	}
	args := []any{pubID, routeID, pubID, routePath, pubID, versionID, versionID, versionID, pubID, fmt.Sprint(versionNumber)}
	return query, args
}

// frontPin reads the publication and both live edges at one snapshot. On
// admission, hold shared locks through the head commit against revocations.
func (s *Service) frontPin(ctx context.Context, tx *sql.Tx, owner string, r types.FrontEditionEntry) (*pinnedFrontStory, error) {
	pubID, err := publicationCanonicalFor(owner, r.PublicationID)
	if err != nil {
		return nil, nil
	}
	versionID, err := publicationVersionCanonicalID(owner, publicationVersionID(r.PublicationID, r.VersionNumber))
	if err != nil {
		return nil, err
	}
	routeID, err := objectgraph.BuildCanonicalID("choir.public_route", owner, objectgraph.StableSuffixFromKey(r.RoutePath))
	if err != nil {
		return nil, err
	}
	var q frontQuery = s.store.corpus()
	if tx != nil {
		q = tx
	}
	query, args := frontPinSQL(tx != nil, pubID, versionID, routeID, r.RoutePath, r.VersionNumber)
	var p pinnedFrontStory
	var pubMeta, vm, ref string
	var manifest objectgraph.Object
	err = q.QueryRowContext(ctx, query, args...).Scan(&pubMeta, &p.pub.UpdatedAt, &vm, &manifest.Body, &ref, &p.count)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.pub.CanonicalID = pubID
	p.version = publishedVersion{Revision: r.VersionNumber, CanonicalID: versionID}
	if err = json.Unmarshal([]byte(pubMeta), &p.meta); err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(vm), &p.vm); err != nil {
		return nil, err
	}
	if p.meta.OwnerID != owner || p.meta.PublicationID != r.PublicationID || p.meta.State != "published" || !s.isAutopaperStory(p.meta) ||
		p.vm.PublicationID != r.PublicationID || p.vm.Revision != r.VersionNumber || p.vm.SourceRevisionID != r.RevisionID ||
		normalizePublicationRoutePath(p.meta.RoutePath) != r.RoutePath {
		return nil, nil
	}
	if err = s.ogStore().hydrateBody(&manifest, ref); err != nil {
		return nil, err
	}
	if err = json.Unmarshal(manifest.Body, &p.manifest); err != nil {
		return nil, err
	}
	if !publicationAccessPolicyAllowsPublicRoute(p.manifest.AccessPolicy) {
		return nil, nil
	}
	// Also enforce any live has_policy edge (choir.publication_policy) so a
	// restricted, missing, tombstoned, empty, or malformed policy object closes
	// both admission and read-time serving fail-closed.
	edgeQuery := `SELECT pe.to_id FROM og_edges pe WHERE pe.from_id=? AND pe.kind='has_policy' AND NOT pe.tombstone`
	if tx != nil {
		edgeQuery += " FOR SHARE OF pe"
	}
	policyRows, err := q.QueryContext(ctx, edgeQuery, versionID)
	if err != nil {
		return nil, err
	}
	var policyIDs []string
	for policyRows.Next() {
		var toID string
		if err := policyRows.Scan(&toID); err != nil {
			policyRows.Close()
			return nil, err
		}
		policyIDs = append(policyIDs, toID)
	}
	if err := policyRows.Err(); err != nil {
		policyRows.Close()
		return nil, err
	}
	policyRows.Close()
	objQuery := `SELECT tombstone, metadata FROM og_objects WHERE canonical_id=?`
	if tx != nil {
		objQuery += " FOR SHARE"
	}
	for _, policyID := range policyIDs {
		var poTombstone bool
		var poMeta string
		err := q.QueryRowContext(ctx, objQuery, policyID).Scan(&poTombstone, &poMeta)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if poTombstone {
			return nil, nil
		}
		var pm struct {
			AccessPolicyJSON string `json:"access_policy_json"`
		}
		if err := json.Unmarshal([]byte(poMeta), &pm); err != nil {
			return nil, nil
		}
		if strings.TrimSpace(pm.AccessPolicyJSON) == "" || !publicationAccessPolicyAllowsPublicRoute(json.RawMessage(pm.AccessPolicyJSON)) {
			return nil, nil
		}
	}
	// The mutable publication title and front time belong to the latest version.
	p.meta.Title = p.manifest.Title
	p.meta.FrontUpdatedAt = p.vm.PublishedAt
	return &p, nil
}

// Keep the scorer's labels and order, then append committed beats without
// scores. Read pointer keys only via B-tree range scan, never historical edition bodies.
func (s *Service) addBeatSections(ctx context.Context, page *FrontPage) (*FrontPage, error) {
	prefix := frontEditionPrefix + "head:"
	upper := frontEditionPrefix + "head;"
	rows, err := s.store.corpus().QueryContext(ctx, `SELECT canonical_id FROM og_objects WHERE object_kind='choir.front_edition' AND NOT tombstone AND canonical_id >= ? AND canonical_id < ? ORDER BY canonical_id`, prefix, upper)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for _, section := range page.Sections {
		seen[section.ID] = true
	}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		id, ok := strings.CutPrefix(key, prefix)
		if !ok || !types.ValidFrontEditionSection(id) || seen[id] || id == "offbeats" {
			continue
		}
		label := strings.NewReplacer("-", " ", "_", " ").Replace(id)
		page.Sections = append(page.Sections, FrontSectionInfo{ID: id, Label: strings.ToUpper(label[:1]) + label[1:]})
	}
	return page, rows.Err()
}
