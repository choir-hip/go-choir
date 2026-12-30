package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"modernc.org/sqlite"
)

// B3 uses the existing validated side table. Ref headers omit their target,
// and either kind can have a compressed body. Decode once on maintenance or
// bounded backfill, never scan the computer while applying a deletion.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("choir_texture_dependency_v2", 7, textureDependencyV2)
	objectgraph.RegisterTextureRetirementKeys()
}

// Fixed-size keys avoid the index's 255-character truncation. Include scope
// even for legacy IDs. A malformed row blocks the entire affected scope.
func dependencyKey(parts ...string) string {
	b, _ := json.Marshal(parts)
	return objectgraph.SHA256(b)
}

func textureDependencyV2(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	kind, _ := args[0].(string)
	id, _ := args[1].(string)
	owner, _ := args[2].(string)
	computer, _ := args[3].(string)
	// V1 readers still see tombstoned dependencies. Only an origin must
	// be live, which the transaction checks separately.
	if kind != string(TextureSourceRefObjectKind) && computer == "" {
		return "ignored", nil
	}
	unsafe := dependencyKey(owner, computer, "unsafe")
	meta, _ := args[5].(string)
	raw, _ := args[6].([]byte)
	if text, ok := args[6].(string); ok {
		raw = []byte(text)
	}
	body, err := objectgraph.DecodeBody(raw)
	if err != nil {
		return unsafe, nil
	}
	if kind == string(TextureSourceRefObjectKind) {
		var r TextureSourceRefGraphRecord
		if json.Unmarshal(body, &r) != nil {
			return unsafe, nil
		}
		// Legacy writes omit the header scope. V1 matches the decoded record.
		scope := strings.TrimSpace(r.ComputerID)
		if computer == "" {
			if scope == "" {
				return "ignored", nil
			}
			computer = scope
			unsafe = dependencyKey(owner, computer, "unsafe")
		} else if scope != computer {
			// A contradictory header cannot tell us which scope to protect.
			return dependencyKey(owner, "", "unsafe"), nil
		}
		if r.OwnerID != owner || r.DocID == "" ||
			r.TextureRevisionID == "" || r.VersionID == "" || r.ContentHash == "" ||
			!textureSourceSetRetireRefOuterOK([]byte(meta), r) {
			return unsafe, nil
		}
		var inner struct {
			Target   string `json:"source_entity_canonical_id"`
			Version  string `json:"source_entity_version_id"`
			Doc      string `json:"doc_id"`
			Revision string `json:"texture_revision_id"`
		}
		if json.Unmarshal(r.Metadata, &inner) != nil || inner.Target != r.SourceEntityCanonicalID || inner.Version != r.SourceEntityVersionID ||
			inner.Doc != r.DocID || inner.Revision != r.TextureRevisionID || r.CreatedAt.IsZero() {
			return unsafe, nil
		}
		rev := types.Revision{OwnerID: owner, ComputerID: computer, DocID: r.DocID, RevisionID: r.TextureRevisionID}
		if _, err := normalizeTextureSourceRefGraphRecord(r, rev, r.CreatedAt); err != nil {
			return unsafe, nil
		}
		return dependencyKey(owner, computer, "pin", r.SourceEntityCanonicalID, r.SourceEntityVersionID), nil
	}
	target, _, ok := textureSourceSetRetireTargetOf(objectgraph.Object{CanonicalID: id, ObjectKind: objectgraph.ObjectKind(kind), OwnerID: owner, ComputerID: computer, Body: body})
	if !ok {
		return unsafe, nil
	}
	var header struct {
		Doc      string `json:"doc_id"`
		Revision string `json:"revision_id"`
	}
	if json.Unmarshal([]byte(meta), &header) != nil || header.Doc != target.DocID || header.Revision != target.RevisionID {
		return unsafe, nil
	}
	marker, err := parseTextureSourceSetMarker([]byte(meta))
	if err != nil || !marker.Present || marker.Form != textureSourceSetForm || marker.Version != textureSourceSetVersion2 {
		return dependencyKey(owner, computer, "unmarked", target.DocID), nil
	}
	return dependencyKey(owner, computer, "v2", target.DocID), nil
}

func entityKeysReady(d *objectgraph.DerivedKeys) bool {
	return d != nil && d.Validated(objectgraph.KeySourceRefPin) && d.Validated(objectgraph.KeyTextureRevisionDependency)
}

const entityDependencySQL = `SELECT EXISTS(SELECT 1 FROM og_key_index INDEXED BY idx_og_key_index_lookup WHERE key_name=? AND key_value=?)`

func entityBlocked(ctx context.Context, q textureRetireQuerier, family, key string) (bool, error) {
	var found bool
	err := q.QueryRowContext(ctx, entityDependencySQL, family, key).Scan(&found)
	return found, err
}

const entityNullSQL = `SELECT EXISTS(SELECT 1 FROM og_key_index INDEXED BY idx_og_key_index_lookup WHERE key_name=? AND key_value IS NULL AND canonical_id NOT IN ('','og_key_index/cursor'))`

// An indexed dependency failure (derive_ok=0) is never negative evidence.
// The two non-object sentinels have NULL values too.
func entityScopeUnsafe(ctx context.Context, q textureRetireQuerier, owner, computer string) (bool, error) {
	for _, family := range []string{objectgraph.KeySourceRefPin, objectgraph.KeyTextureRevisionDependency} {
		var bad bool
		if err := q.QueryRowContext(ctx, entityNullSQL, family).Scan(&bad); err != nil {
			return true, err
		}
		// A failed SQL derive is a local cache failure, unlike a malformed
		// record (which produces the same unsafe key on every reconstruction).
		// Never commit a different answer just because replay has a healthy cache.
		if bad {
			return true, fmt.Errorf("texture entity retirement: incomplete %s index", family)
		}
		if blocked, err := entityBlocked(ctx, q, family, dependencyKey(owner, computer, "unsafe")); err != nil || blocked {
			return true, err
		}
	}
	// An undecodable owner-scoped ref may belong to any computer.
	return entityBlocked(ctx, q, objectgraph.KeySourceRefPin, dependencyKey(owner, "", "unsafe"))
}

const entityOriginSQL = `SELECT og_objects.metadata FROM og_objects
 JOIN og_key_index k ON k.canonical_id=og_objects.canonical_id
 WHERE k.key_value=? AND k.key_name=? AND og_objects.canonical_id=?
 AND og_objects.tombstone=0 AND k.derive_ok=1 AND k.content_hash=` + objectgraph.TextureDependencyHashSQL

func verifiedEntityIDs(ctx context.Context, q textureRetireQuerier, p computerevent.TextureSourceEntityRetireProjection) ([]string, error) {
	owner, c := p.OwnerID, p.ComputerID
	if unsafe, err := entityScopeUnsafe(ctx, q, owner, c); err != nil || unsafe {
		return nil, err
	}
	var verified []string
	for _, id := range p.CanonicalIDs {
		var outer string
		var raw []byte
		err := q.QueryRowContext(ctx, `SELECT h.metadata,b.body FROM og_objects h JOIN og_bodies b USING(obj_id)
 WHERE h.canonical_id=? AND h.object_kind='choir.source_entity' AND h.owner_id=? AND h.computer_id=? AND h.tombstone=0`, id, owner, c).Scan(&outer, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		body, err := objectgraph.DecodeBody(raw)
		var r TextureSourceEntityGraphRecord
		if err != nil || json.Unmarshal(body, &r) != nil || r.OwnerID != owner ||
			r.ComputerID != c || r.CreatedAt.IsZero() ||
			!textureSourceSetRetireEntityOuterOK([]byte(outer), r) || validateLifecycleSourceEntityIdentity(r) != nil {
			continue
		}
		norm, err := normalizeTextureSourceEntityGraphRecord(r, owner, c, r.CreatedAt)
		if err != nil || !textureSourceSetRetireEntityRecordEqual(norm, r) {
			continue
		}
		identity := r.CanonicalID + "\x00" + r.VersionID
		expected, err := lifecycleSourceGraphCanonicalID(TextureSourceEntityObjectKind, owner, c, identity)
		if err != nil || expected != id {
			continue
		}
		var m struct {
			Schema            string `json:"schema_version"`
			Doc               string `json:"texture_doc_id"`
			AlternateDoc      string `json:"doc_id"`
			AlternateRevision string `json:"revision_id"`
			Revision          string `json:"texture_revision_id"`
			Computer          string `json:"computer_id"`
			Legacy            string `json:"legacy_entity_id"`
			Kind              string `json:"source_kind"`
			Target            struct {
				Identity string `json:"identity"`
			} `json:"target"`
		}
		if json.Unmarshal(r.Metadata, &m) != nil || m.Schema != "choir.source_entity.v1" ||
			m.Doc == "" || m.Revision == "" || m.Computer != c || m.Legacy != r.LegacySourceEntityID ||
			(m.AlternateDoc != "" && m.AlternateDoc != m.Doc) || (m.AlternateRevision != "" && m.AlternateRevision != m.Revision) ||
			strings.TrimSpace(m.Doc) != m.Doc || strings.TrimSpace(m.Revision) != m.Revision {
			continue
		}
		// Match logical target IDs (including the old owner-scoped identity)
		// and direct object IDs in both scoped and bare version-key layouts.
		legacy, err := BuildTextureSourceEntityCanonicalID(owner, owner, m.Kind, m.Target.Identity)
		if err != nil {
			continue
		}
		bare, err := objectgraph.BuildCanonicalID(TextureSourceEntityObjectKind, owner, objectgraph.StableSuffixFromKey(identity))
		if err != nil {
			continue
		}
		pinned := false
		for _, key := range []string{r.CanonicalID, legacy, id, bare} {
			hit, err := entityBlocked(ctx, q, objectgraph.KeySourceRefPin, dependencyKey(owner, c, "pin", key, r.VersionID))
			if err != nil {
				return nil, err
			}
			if hit {
				pinned = true
				break
			}
		}
		if pinned {
			continue
		}
		blocked, err := entityBlocked(ctx, q, objectgraph.KeyTextureRevisionDependency, dependencyKey(owner, c, "unmarked", m.Doc))
		if err != nil {
			return nil, err
		}
		if blocked {
			continue
		}
		// The named origin must not resolve to another document, even if
		// that document is also fully migrated.
		origin, err := lifecycleCanonicalID(ogKindTexRev, owner, c, m.Revision)
		if err != nil {
			continue
		}
		var metadata string
		err = q.QueryRowContext(ctx, entityOriginSQL, dependencyKey(owner, c, "v2", m.Doc), objectgraph.KeyTextureRevisionDependency, origin).Scan(&metadata)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		marker, markerErr := parseTextureSourceSetMarker([]byte(metadata))
		if markerErr != nil || !marker.Present || marker.Form != textureSourceSetForm || marker.Version != textureSourceSetVersion2 {
			continue
		}
		verified = append(verified, id)
	}
	return verified, nil
}

func projectTextureSourceEntityRetire(ctx context.Context, tx *sql.Tx, body json.RawMessage, d *objectgraph.DerivedKeys) error {
	p, err := computerevent.DecodeTextureSourceEntityRetire(body)
	if err != nil {
		return err
	}
	if !entityKeysReady(d) {
		return errors.New("source entity retirement requires validated dependencies")
	}
	ids, err := verifiedEntityIDs(ctx, tx, p)
	if err != nil || len(ids) == 0 {
		return err
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	d.DropBatch(ctx, tx, ids)
	if !entityKeysReady(d) {
		return errors.New("source entity retirement lost validated dependencies")
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id IN (`+marks+`)`, args...)
	return err
}

const entityPageSQL = `SELECT canonical_id,owner_id,computer_id FROM og_objects INDEXED BY idx_og_objects_kind_id
 WHERE object_kind='choir.source_entity' AND canonical_id>? ORDER BY canonical_id LIMIT ?`

// This disposable hint never grants eligibility. A crash before rename can
// repeat one page, and reaching the end wraps to revisit previously pinned IDs.
func (s *Store) entityCursor() (string, error) {
	if s.statePath == "" {
		return "", nil
	}
	b, err := os.ReadFile(s.statePath + ".entity-cursor")
	if os.IsNotExist(err) {
		return "", nil
	}
	return string(b), err
}

func (s *Store) saveEntityCursor(id string) error {
	if s.statePath == "" {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(s.statePath), ".entity-cursor-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(id)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), s.statePath+".entity-cursor")
}

// RetireTextureSourceEntities visits a single bounded page, returning the
// number of tape operations appended. Only the transaction decides deletion.
func (s *Store) RetireTextureSourceEntities(ctx context.Context, _ time.Time) (int, error) {
	n, _, err := s.retireEntityPage(ctx, computerevent.TextureSourceEntityRetireMaxIDs)
	return n, err
}

func (s *Store) retireEntityPage(ctx context.Context, limit int) (ops int, end bool, err error) {
	if s == nil || s.projectionTape == nil || !entityKeysReady(s.derivedKeys()) {
		return 0, true, nil
	}
	if limit < 1 || limit > computerevent.TextureSourceEntityRetireMaxIDs {
		return 0, false, fmt.Errorf("invalid entity page size %d", limit)
	}
	after, err := s.entityCursor()
	if err != nil {
		return 0, false, err
	}
	db := s.retireReader()
	rows, err := db.QueryContext(ctx, entityPageSQL, after, limit)
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	var scopes []textureRetireScope
	groups := map[textureRetireScope][]string{}
	count := 0
	for rows.Next() {
		var sc textureRetireScope
		if err := rows.Scan(&after, &sc.OwnerID, &sc.ComputerID); err != nil {
			return 0, false, err
		}
		count++
		if sc.ComputerID != s.projectionTape.computerID || sc.OwnerID == "" || sc.OwnerID != strings.TrimSpace(sc.OwnerID) {
			continue
		}
		if groups[sc] == nil {
			scopes = append(scopes, sc)
		}
		groups[sc] = append(groups[sc], after)
	}
	if err := rows.Err(); err != nil {
		return 0, false, err
	}
	if err := rows.Close(); err != nil {
		return 0, false, err
	}
	for _, sc := range scopes {
		p := computerevent.TextureSourceEntityRetireProjection{OwnerID: sc.OwnerID, ComputerID: sc.ComputerID, ProofVersion: 1, CanonicalIDs: groups[sc]}
		p.CanonicalIDs, err = verifiedEntityIDs(ctx, db, p)
		if err != nil {
			return ops, false, err
		}
		if len(p.CanonicalIDs) == 0 {
			continue
		}
		if err := p.Validate(); err != nil {
			return ops, false, err
		}
		body, err := json.Marshal(p)
		if err != nil {
			return ops, false, err
		}
		start := time.Now()
		if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpTextureSourceEntityRetire, Body: body}}); err != nil {
			return ops, false, err
		}
		ops++
		s.reclaimTextureSourceSetRetireInterim(ctx)
		select {
		case <-ctx.Done():
			return ops, false, ctx.Err()
		case <-time.After(max(telemetryRetireChunkPause, time.Duration(telemetryRetireRest*float64(time.Since(start))))):
		}
	}
	end = count < limit
	if end {
		after = ""
	}
	return ops, end, s.saveEntityCursor(after)
}

func (s *Store) retireTextureSourceEntityBacklog(ctx context.Context, ready func() bool) error {
	total := 0
	defer func() { log.Printf("store: texture source entity retirement: %d ops", total) }()
	for page := 0; page < textureSourceSetRetireWakeMaxPasses && (ready == nil || ready()); page++ {
		start := time.Now()
		n, end, err := s.retireEntityPage(ctx, computerevent.TextureSourceEntityRetireMaxIDs)
		total += n
		if err != nil {
			return fmt.Errorf("entity page %d: %w", page, err)
		}
		if end {
			return nil
		}
		if n == 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Since(start)):
			}
		}
	}
	return nil
}
