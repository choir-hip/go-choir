package platform

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Owner-scoped graph identities use obj:choir.event_projection:... and share
// the registry kind. Only this namespace holds global public revisions.
const eventProjectionPrefix = types.EventProjectionKind + ":"
const eventHeadPrefix = eventProjectionPrefix + "head:"

var ErrEventProjectionConflict = errors.New("event projection conflict")
var errInvalidProjection = errors.New("invalid event or non-public evidence")

// Check the entire set in two queries. An inner join directly to policies
// would silently discard a dangling second edge beside a valid public one.
func publicEventEvidence(ctx context.Context, tx *sql.Tx, e types.EventProjection, lock bool) (bool, error) {
	refs := map[string]bool{}
	for _, id := range e.SourceCaptureIDs {
		refs[id] = true
	}
	for _, id := range e.StoryDocumentIDs {
		if refs[id] {
			return false, nil
		}
		refs[id] = false
	}
	query := `SELECT o.canonical_id,o.object_kind,o.metadata,p.to_id
 FROM og_objects o JOIN og_edges p ON p.from_id=o.canonical_id AND p.kind='has_policy' AND NOT p.tombstone
 WHERE o.canonical_id IN (SELECT jsonb_object_keys(?::jsonb)) AND NOT o.tombstone AND COALESCE(o.superseded_by,'')=''`
	if lock {
		query += " FOR SHARE OF o,p"
	}
	rows, err := tx.QueryContext(ctx, query, string(mustJSONRaw(refs)))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	found := map[string]bool{}
	policies := map[string]bool{}
	for rows.Next() {
		var id, kind, meta, policy string
		if err := rows.Scan(&id, &kind, &meta, &policy); err != nil {
			return false, err
		}
		if refs[id] {
			if kind != "choir.web_capture" {
				return false, nil
			}
		} else if kind != "choir.publication_version" && kind != "choir.publication" && kind != "choir.texture_document" {
			return false, nil
		}
		var decoded map[string]any
		if json.Unmarshal([]byte(meta), &decoded) != nil || decoded == nil || strings.Contains(strings.ToLower(string(mustJSONRaw(decoded))), types.LabelOwnerPrivatePrefix) {
			return false, nil
		}
		found[id] = true
		policies[policy] = true
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if len(found) != len(refs) || len(policies) == 0 {
		return false, nil
	}
	query = `SELECT canonical_id,metadata FROM og_objects WHERE canonical_id IN (SELECT jsonb_object_keys(?::jsonb))
 AND object_kind='choir.publication_policy' AND NOT tombstone`
	if lock {
		query += " FOR SHARE"
	}
	rows, err = tx.QueryContext(ctx, query, string(mustJSONRaw(policies)))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return false, err
		}
		var meta struct {
			Policy string `json:"access_policy_json"`
		}
		if json.Unmarshal([]byte(raw), &meta) != nil || !publicationAccessPolicyAllowsPublicRoute(json.RawMessage(meta.Policy)) {
			return false, nil
		}
		delete(policies, id)
	}
	return len(policies) == 0, rows.Err()
}

func (s *Service) putEventProjection(ctx context.Context, owner string, e types.EventProjection) (string, error) {
	e = types.NormalizeEventProjection(e)
	if types.ValidateEventProjection(e) != nil {
		return "", errInvalidProjection
	}
	body, err := json.Marshal(e)
	if err != nil {
		return "", errInvalidProjection
	}
	hash := objectgraph.ContentHash(ogKindEventProjection, body, json.RawMessage("{}"))
	revision, head := eventProjectionPrefix+hash, eventHeadPrefix+e.EventID
	tx, err := s.store.corpus().BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?,0))`, head); err != nil {
		return "", err
	}
	ok, err := publicEventEvidence(ctx, tx, e, true)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errInvalidProjection
	}
	var existing []byte
	var priorOwner, priorHash, kind string
	var dead bool
	err = tx.QueryRowContext(ctx, `SELECT owner_id,object_kind,body,tombstone FROM og_objects WHERE canonical_id=? FOR SHARE`, revision).Scan(&priorOwner, &kind, &existing, &dead)
	if err == nil {
		if dead || priorOwner != owner || kind != types.EventProjectionKind || !bytes.Equal(existing, body) {
			return "", ErrEventProjectionConflict
		}
		return hash, nil // A historical retry never moves the pointer.
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	err = tx.QueryRowContext(ctx, `SELECT owner_id,object_kind,content_hash FROM og_objects WHERE canonical_id=? FOR UPDATE`, head).Scan(&priorOwner, &kind, &priorHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if err == nil && (priorOwner != owner || kind != types.EventProjectionKind) || priorHash != e.PredecessorID {
		return "", ErrEventProjectionConflict
	}
	// The head duplicates the bounded body so content_hash is the revision key.
	for _, id := range []string{revision, head} {
		obj := objectgraph.Object{CanonicalID: id, ObjectKind: ogKindEventProjection, OwnerID: owner, Body: body, Metadata: json.RawMessage("{}")}
		if err := objectgraph.CheckWriteAs(corpusdWriter(ctx), []objectgraph.Object{obj}, nil); err != nil {
			return "", err
		}
		query := `INSERT INTO og_objects (canonical_id,object_kind,owner_id,content_hash,body,body_size,metadata,created_at,updated_at)
 VALUES (?,?,?,?,?,?,'{}',now(),now())`
		if id == head {
			query += ` ON CONFLICT (canonical_id) DO UPDATE SET content_hash=excluded.content_hash,body=excluded.body,body_size=excluded.body_size,tombstone=FALSE,updated_at=excluded.updated_at`
		}
		if _, err = tx.ExecContext(ctx, query, id, types.EventProjectionKind, owner, hash, body, len(body)); err != nil {
			return "", err
		}
	}
	return hash, tx.Commit()
}

func (s *Service) publicEvents(ctx context.Context, limit int, beat, id, cursor string) (types.EventPage, error) {
	page := types.EventPage{Events: []types.EventProjection{}}
	tx, err := s.store.corpus().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	// A sparse page may end on revoked evidence. Publish only an opaque
	// revision digest as the cursor, never that event's identifier.
	after := ""
	if cursor != "" {
		var raw []byte
		err := tx.QueryRowContext(ctx, `SELECT body FROM og_objects WHERE canonical_id=? AND object_kind=? AND content_hash=?`, eventProjectionPrefix+cursor, types.EventProjectionKind, cursor).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return page, err
		}
		var prior types.EventProjection
		if err != nil || strictEventJSON(raw, &prior) != nil || !types.ValidProjectionEventID(prior.EventID) {
			return page, errInvalidProjection
		}
		after = prior.EventID
	}
	query := `SELECT h.canonical_id,h.content_hash,v.body FROM og_objects h
 JOIN og_objects v ON v.canonical_id=?||h.content_hash AND v.content_hash=h.content_hash AND v.owner_id=h.owner_id AND v.object_kind=h.object_kind AND NOT v.tombstone
 WHERE h.canonical_id>=? AND h.canonical_id<? AND h.object_kind=? AND NOT h.tombstone AND h.canonical_id>?`
	args := []any{eventProjectionPrefix, eventHeadPrefix, eventProjectionPrefix + "head;", types.EventProjectionKind, eventHeadPrefix + after}
	if id != "" {
		query += " AND h.canonical_id=?"
		args = append(args, eventHeadPrefix+id)
	}
	// Bound work even when most rows are revoked. Continue after the last
	// examined key so a sparse beat can be traversed without a full scan.
	const scanLimit = 100
	rows, err := tx.QueryContext(ctx, query+" ORDER BY h.canonical_id LIMIT ?", append(args, scanLimit+1)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	type candidate struct {
		key, hash string
		body      []byte
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.key, &c.hash, &c.body); err != nil {
			return page, err
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	for i, c := range candidates {
		if i == scanLimit || len(page.Events) == limit {
			page.NextCursor = candidates[i-1].hash
			break
		}
		var e types.EventProjection
		if objectgraph.ContentHash(ogKindEventProjection, c.body, json.RawMessage("{}")) != c.hash || strictEventJSON(c.body, &e) != nil || types.ValidateEventProjection(e) != nil || eventHeadPrefix+e.EventID != c.key || beat != "" && beat != e.BeatSlug {
			continue
		}
		ok, err := publicEventEvidence(ctx, tx, e, false)
		if err != nil {
			return page, err
		}
		if ok {
			page.Events = append(page.Events, e)
		}
	}
	return page, nil
}
