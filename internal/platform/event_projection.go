package platform

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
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

// Public captures normally have no publication policy. A policy once
// attached is an additional constraint, including when its edge is revoked.
func publicEventEvidence(ctx context.Context, tx *sql.Tx, e types.EventProjection, lock bool) (bool, error) {
	if len(e.SourceCaptureIDs) == 0 {
		return false, nil
	}
	captures := map[string]bool{}
	for _, id := range e.SourceCaptureIDs {
		captures[id] = true
	}
	stories := map[string]bool{}
	for _, id := range e.StoryDocumentIDs {
		if captures[id] {
			return false, nil
		}
		stories[id] = true
	}
	ok, err := publicEventCaptures(ctx, tx, captures, lock)
	if err != nil || !ok || len(stories) == 0 {
		return ok, err
	}
	return publicEventStories(ctx, tx, stories, lock)
}

func publicEventCaptureMetadata(raw []byte) bool {
	labels, ok := captureMetadataLabels(raw)
	if !ok || labels.OwnerPrivate() || bytes.Contains(bytes.ToLower(raw), []byte(types.LabelOwnerPrivatePrefix)) {
		return false
	}
	// The shared parser validates the object and label atoms, but its map
	// collapses identical keys. Inspect every decoded string, even in values
	// shadowed by duplicate keys, and require one canonical spelling of labels.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	depth := 0
	key, seenLabels := false, false
	for {
		tok, err := dec.Token()
		if err != nil {
			return false
		}
		switch v := tok.(type) {
		case json.Delim:
			switch v {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return true
				}
			}
		case string:
			if strings.Contains(strings.ToLower(v), types.LabelOwnerPrivatePrefix) {
				return false
			}
			if depth == 1 && key && strings.EqualFold(v, types.LabelsMetadataKey) {
				if seenLabels || v != types.LabelsMetadataKey {
					return false
				}
				seenLabels = true
			}
		}
		if depth == 1 {
			key = !key
		}
	}
}

func publicEventCaptureEdgesSQL(lock bool, n int) string {
	query := `SELECT to_id,tombstone FROM og_edges
 WHERE from_id IN (` + inPlaceholders(n) + `) AND kind='has_policy'`
	if lock {
		query += " FOR SHARE"
	}
	return query
}

func publicEventCaptures(ctx context.Context, tx *sql.Tx, refs map[string]bool, lock bool) (bool, error) {
	if len(refs) == 0 {
		return false, nil
	}
	args := sortedRefArgs(refs)
	query := `SELECT canonical_id,metadata FROM og_objects
 WHERE canonical_id IN (` + inPlaceholders(len(args)) + `) AND object_kind='choir.web_capture'
 AND NOT tombstone AND COALESCE(superseded_by,'')=''`
	if lock {
		query += " FOR SHARE"
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return false, err
		}
		if !publicEventCaptureMetadata(raw) {
			return false, nil
		}
		delete(refs, id)
	}
	if err := rows.Err(); err != nil || len(refs) != 0 {
		return false, err
	}
	rows, err = tx.QueryContext(ctx, publicEventCaptureEdgesSQL(lock, len(args)), args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	policies := map[string]bool{}
	for rows.Next() {
		var id string
		var revoked bool
		if err := rows.Scan(&id, &revoked); err != nil {
			return false, err
		}
		if revoked {
			return false, nil
		}
		policies[id] = true
	}
	if err := rows.Err(); err != nil || len(policies) == 0 {
		return err == nil, err
	}
	return publicEventPolicies(ctx, tx, policies, lock, true)
}

func sortedRefArgs(refs map[string]bool) []any {
	keys := make([]string, 0, len(refs))
	for k := range refs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	return args
}

func inPlaceholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// publicEventStoryEdgesSQL queries og_edges directly via explicit IN binds so
// og_edges.from_id uses idx_og_edges_from under non-C database collations
// instead of joining against COLLATE "C" og_objects.canonical_id or triggering
// a Hash Semi Join Seq Scan over jsonb_object_keys.
func publicEventStoryEdgesSQL(lock bool, n int) string {
	query := `SELECT from_id,to_id FROM og_edges
 WHERE from_id IN (` + inPlaceholders(n) + `) AND kind='has_policy' AND NOT tombstone`
	if lock {
		query += " FOR SHARE"
	}
	return query
}

// An inner join directly to policies would silently discard a dangling
// second edge beside a valid public one.
func publicEventStories(ctx context.Context, tx *sql.Tx, refs map[string]bool, lock bool) (bool, error) {
	if len(refs) == 0 {
		return false, nil
	}
	args := sortedRefArgs(refs)
	query := `SELECT canonical_id,object_kind,metadata FROM og_objects
 WHERE canonical_id IN (` + inPlaceholders(len(args)) + `) AND NOT tombstone AND COALESCE(superseded_by,'')=''`
	if lock {
		query += " FOR SHARE"
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	found := map[string]bool{}
	for rows.Next() {
		var id, kind, meta string
		if err := rows.Scan(&id, &kind, &meta); err != nil {
			return false, err
		}
		if kind != "choir.publication_version" && kind != "choir.publication" && kind != "choir.texture_document" {
			return false, nil
		}
		var decoded map[string]any
		if json.Unmarshal([]byte(meta), &decoded) != nil || decoded == nil || strings.Contains(strings.ToLower(string(mustJSONRaw(decoded))), types.LabelOwnerPrivatePrefix) {
			return false, nil
		}
		found[id] = true
	}
	if err := rows.Err(); err != nil || len(found) != len(refs) {
		return false, err
	}
	edgeRows, err := tx.QueryContext(ctx, publicEventStoryEdgesSQL(lock, len(args)), args...)
	if err != nil {
		return false, err
	}
	defer edgeRows.Close()
	withPolicy := map[string]bool{}
	policies := map[string]bool{}
	for edgeRows.Next() {
		var fromID, policy string
		if err := edgeRows.Scan(&fromID, &policy); err != nil {
			return false, err
		}
		withPolicy[fromID] = true
		policies[policy] = true
	}
	if err := edgeRows.Err(); err != nil {
		return false, err
	}
	if len(withPolicy) != len(refs) || len(policies) == 0 {
		return false, nil
	}
	return publicEventPolicies(ctx, tx, policies, lock, false)
}

func publicEventPolicies(ctx context.Context, tx *sql.Tx, policies map[string]bool, lock, capture bool) (bool, error) {
	query := `SELECT canonical_id,metadata FROM og_objects WHERE canonical_id IN (SELECT jsonb_object_keys(?::jsonb))
 AND object_kind='choir.publication_policy' AND NOT tombstone`
	if capture {
		query += " AND COALESCE(superseded_by,'')=''"
	}
	if lock {
		query += " FOR SHARE"
	}
	rows, err := tx.QueryContext(ctx, query, string(mustJSONRaw(policies)))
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
