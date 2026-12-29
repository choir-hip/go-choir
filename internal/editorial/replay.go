package editorial

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/frontoverlay"
	"github.com/yusefmosiah/go-choir/internal/frontrank"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sectionlist"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// publicationMeta is the production choir.publication metadata subset the
// front page reads. Field names and JSON tags match the platform contract.
// (Selection policy follows platform.frontRow; ordering calls
// frontrank.RankScored.)
type publicationMeta struct {
	PublicationID   string `json:"publication_id"`
	Title           string `json:"title"`
	State           string `json:"state"`
	RoutePath       string `json:"route_path"`
	PublishMode     string `json:"publish_mode"`
	OwnerID         string `json:"owner_id"`
	AuthorLabel     string `json:"author_label"`
	FrontUpdatedAt  string `json:"front_updated_at,omitempty"`
	SourceDocID     string `json:"source_doc_id,omitempty"`
	MergedInto      string `json:"merged_into,omitempty"`
	MergedIntoRoute string `json:"merged_into_route,omitempty"`
	MergedReason    string `json:"merged_reason,omitempty"`
	MergedAt        string `json:"merged_at,omitempty"`
	MergedBy        string `json:"merged_by,omitempty"`
	PriorState      string `json:"prior_state,omitempty"`
}

// versionState is the production choir.publication_version metadata subset the
// front page reads.
type versionState struct {
	CanonicalID          string         `json:"canonical_id"`
	PublicationID        string         `json:"publication_id"`
	PublicationVersionID string         `json:"publication_version_id"`
	Revision             int            `json:"revision"`
	SourceDocID          string         `json:"source_doc_id"`
	SourceRevisionID     string         `json:"source_revision_id"`
	SourceRevisionHash   string         `json:"source_revision_hash"`
	RevisionHash         string         `json:"revision_hash,omitempty"`
	ManifestHash         string         `json:"manifest_hash"`
	SupersedesVersionID  string         `json:"supersedes_version_id,omitempty"`
	RoutePath            string         `json:"route_path"`
	PermalinkPath        string         `json:"permalink_path"`
	PublishedAt          string         `json:"published_at"`
	Manifest             manifestRecord `json:"manifest"`
	ManifestOK           bool           `json:"manifest_ok"`
	ManifestMissing      bool           `json:"manifest_missing,omitempty"`
	ManifestError        string         `json:"manifest_error,omitempty"`
}

type manifestRecord struct {
	PublicationID        string           `json:"publication_id"`
	PublicationVersionID string           `json:"publication_version_id"`
	Revision             int              `json:"revision"`
	RoutePath            string           `json:"route_path"`
	PermalinkPath        string           `json:"permalink_path"`
	Title                string           `json:"title"`
	ContentHash          string           `json:"content_hash"`
	BodyDoc              json.RawMessage  `json:"body_doc"`
	AccessPolicy         json.RawMessage  `json:"access_policy"`
	Prominence           *float64         `json:"prominence,omitempty"`
	Anchors              []manifestAnchor `json:"anchors"`
}

type manifestAnchor struct {
	AnchorID       string `json:"anchor_id"`
	SourceEntityID string `json:"source_entity_id"`
	Relation       string `json:"relation"`
	Ref            struct {
		Doc string `json:"doc"`
	} `json:"ref"`
}

type wmForecastState struct {
	EventID            string        `json:"event_id"`
	DocID              string        `json:"doc_id"`
	RevisionKey        string        `json:"revision_key"`
	Probability        float64       `json:"probability"`
	ProbabilityPresent bool          `json:"probability_present"`
	HorizonAt          time.Time     `json:"horizon_at"`
	GraceBuffer        time.Duration `json:"grace_buffer"`
	CreatedAt          time.Time     `json:"created_at"`
	Provenance         string        `json:"provenance"`
	SupersedesEventID  string        `json:"supersedes_event_id,omitempty"`
}

type wmSettlementState struct {
	ForecastEventID string                         `json:"forecast_event_id"`
	Horizon         time.Time                      `json:"horizon"`
	GraceBuffer     time.Duration                  `json:"grace_buffer"`
	SettledAt       time.Time                      `json:"settled_at"`
	Verdict         worldmachine.SettlementVerdict `json:"verdict"`
	Superseded      bool                           `json:"superseded,omitempty"`
	WitnessSourceID string                         `json:"witness_source_id,omitempty"`
	WitnessEventID  string                         `json:"witness_event_id,omitempty"`
}

type wmCitationState struct {
	FromEventID string `json:"from_event_id"`
	ToEventID   string `json:"to_event_id"`
	Kind        string `json:"kind"`
}

type publicationState struct {
	PublicationID string              `json:"publication_id"`
	CanonicalID   string              `json:"canonical_id,omitempty"`
	DocID         string              `json:"doc_id,omitempty"`
	Missing       bool                `json:"missing,omitempty"`
	Tombstone     bool                `json:"tombstone,omitempty"`
	UpdatedAt     time.Time           `json:"updated_at,omitempty"`
	Meta          publicationMeta     `json:"meta"`
	MetaInvalid   bool                `json:"meta_invalid,omitempty"`
	MetaError     string              `json:"meta_error,omitempty"`
	Versions      []versionState      `json:"versions,omitempty"`
	Forecasts     []wmForecastState   `json:"forecasts,omitempty"`
	Settlements   []wmSettlementState `json:"settlements,omitempty"`
	Citations     []wmCitationState   `json:"citations,omitempty"`
	MaxSequence   uint64              `json:"max_sequence"`
}

func trackedObjectKind(kind objectgraph.ObjectKind) bool {
	switch kind {
	case "choir.publication", "choir.publication_version", "choir.artifact_manifest",
		"choir.wm_event", "choir.wm_settlement", "choir.wm_citation":
		return true
	}
	return false
}

type applyScope struct {
	pubs map[string]bool
	docs map[string]bool
	all  bool
}

func newApplyScope() *applyScope {
	return &applyScope{pubs: map[string]bool{}, docs: map[string]bool{}}
}

func (s *applyScope) addPub(id string) {
	if id = strings.TrimSpace(id); id != "" {
		s.pubs[id] = true
	}
}

func (s *applyScope) addDoc(id string) {
	if id = strings.TrimSpace(id); id != "" {
		s.docs[id] = true
	}
}

func applyEventObjectsTx(ctx context.Context, tx *sql.Tx, ev Event, scope *applyScope) error {
	for opIndex, op := range ev.Batch.Ops {
		switch strings.TrimSpace(op.Kind) {
		case "object_recorded":
			var obj objectgraph.Object
			if err := json.Unmarshal(op.Body, &obj); err != nil {
				return fmt.Errorf("decode object op %d: %w", opIndex, err)
			}
			if strings.TrimSpace(obj.CanonicalID) == "" || strings.TrimSpace(string(obj.ObjectKind)) == "" {
				return fmt.Errorf("object op %d has no identity", opIndex)
			}
			pubID, docID := objectScope(obj)
			rawObj := op.Body
			res, err := tx.ExecContext(ctx, `INSERT INTO editorial_objects(canonical_id, object_kind, publication_id, doc_id, sequence, op_index, object_json)
				VALUES (?,?,?,?,?,?,?)
				ON CONFLICT(canonical_id) DO UPDATE SET
				  object_kind=excluded.object_kind, publication_id=excluded.publication_id, doc_id=excluded.doc_id,
				  sequence=excluded.sequence, op_index=excluded.op_index, object_json=excluded.object_json
				WHERE excluded.sequence > editorial_objects.sequence OR (excluded.sequence = editorial_objects.sequence AND excluded.op_index > editorial_objects.op_index)`,
				obj.CanonicalID, string(obj.ObjectKind), pubID, docID, ev.Sequence, opIndex, string(rawObj))
			if err != nil {
				return err
			}
			if applied, err := res.RowsAffected(); err != nil {
				return err
			} else if applied == 0 {
				// A newer canonical op already holds this object; a delayed
				// older op cannot change state or dependencies.
				continue
			}
			switch obj.ObjectKind {
			case "choir.publication", "choir.publication_version", "choir.artifact_manifest":
				scope.addPub(pubID)
				scope.addDoc(docID)
				if pubID == "" && docID == "" {
					// No publication or document identity can be indexed;
					// refuse to silently miss a dependent publication.
					scope.all = true
				}
			case "choir.wm_event":
				var evt worldmachine.Event
				if err := json.Unmarshal(obj.Body, &evt); err != nil {
					if docID != "" {
						scope.addDoc(docID)
					} else {
						scope.all = true
					}
					continue
				}
				eventID := strings.TrimSpace(evt.Envelope.ID)
				edoc := strings.TrimSpace(wmEventDocID(evt))
				if edoc == "" {
					edoc = docID
				}
				oldDoc, err := upsertEventDocTx(ctx, tx, eventID, edoc, ev.Sequence, opIndex)
				if err != nil {
					return err
				}
				if oldDoc != "" && oldDoc != edoc {
					scope.addDoc(oldDoc)
				}
				if edoc != "" {
					scope.addDoc(edoc)
				} else {
					scope.all = true
				}
			case "choir.wm_settlement":
				var st worldmachine.HorizonSettlement
				if err := json.Unmarshal(obj.Body, &st); err != nil {
					return fmt.Errorf("decode world-machine settlement %s: %w", obj.CanonicalID, err)
				}
				if err := replaceWMRefsAndCollectDocsTx(ctx, tx, obj.CanonicalID, []string{st.ForecastEventID}, scope); err != nil {
					return err
				}
			case "choir.wm_citation":
				var c worldmachine.Citation
				if err := json.Unmarshal(obj.Body, &c); err != nil {
					return fmt.Errorf("decode world-machine citation %s: %w", obj.CanonicalID, err)
				}
				if err := replaceWMRefsAndCollectDocsTx(ctx, tx, obj.CanonicalID, []string{c.FromEventID, c.ToEventID}, scope); err != nil {
					return err
				}
			default:
				// Other production object kinds are stored for edge lookup but
				// are not editorial candidates and have no dependency index.
			}
		case "object_edge_recorded":
			var edge objectgraph.Edge
			if err := json.Unmarshal(op.Body, &edge); err != nil {
				return fmt.Errorf("decode edge op %d: %w", opIndex, err)
			}
			if strings.TrimSpace(edge.EdgeID) == "" || strings.TrimSpace(edge.FromID) == "" || strings.TrimSpace(edge.ToID) == "" {
				return fmt.Errorf("edge op %d has no identity", opIndex)
			}
			res, err := tx.ExecContext(ctx, `INSERT INTO editorial_edges(edge_id, from_id, to_id, kind, sequence, op_index, edge_json)
				VALUES (?,?,?,?,?,?,?)
				ON CONFLICT(edge_id) DO UPDATE SET
				  from_id=excluded.from_id, to_id=excluded.to_id, kind=excluded.kind,
				  sequence=excluded.sequence, op_index=excluded.op_index, edge_json=excluded.edge_json
				WHERE excluded.sequence > editorial_edges.sequence OR (excluded.sequence = editorial_edges.sequence AND excluded.op_index > editorial_edges.op_index)`,
				edge.EdgeID, edge.FromID, edge.ToID, string(edge.Kind), ev.Sequence, opIndex, string(op.Body))
			if err != nil {
				return err
			}
			if applied, err := res.RowsAffected(); err != nil {
				return err
			} else if applied == 0 {
				continue
			}
			switch edge.Kind {
			case "has_version", "has_manifest":
				for _, endpoint := range []string{edge.FromID, edge.ToID} {
					var pubID, docID string
					err := tx.QueryRowContext(ctx, `SELECT publication_id, doc_id FROM editorial_objects WHERE canonical_id=?`, endpoint).Scan(&pubID, &docID)
					if err == nil {
						scope.addPub(pubID)
						scope.addDoc(docID)
					} else if !errors.Is(err, sql.ErrNoRows) {
						return err
					}
				}
			default:
				// Other edge kinds are not editorial dependencies.
			}
		default:
			// Other batch ops (run memory, desktop state, retire, ...) are not
			// editorial publication state; they remain in the stored event JSON.
		}
	}
	return nil
}

func upsertEventDocTx(ctx context.Context, tx *sql.Tx, eventID, docID string, seq uint64, opIndex int) (string, error) {
	if strings.TrimSpace(eventID) == "" || strings.TrimSpace(docID) == "" {
		return "", nil
	}
	var oldDoc string
	err := tx.QueryRowContext(ctx, `SELECT doc_id FROM editorial_event_docs WHERE event_id=?`, eventID).Scan(&oldDoc)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO editorial_event_docs(event_id, doc_id, sequence, op_index) VALUES (?,?,?,?)
		ON CONFLICT(event_id) DO UPDATE SET doc_id=excluded.doc_id, sequence=excluded.sequence, op_index=excluded.op_index
		WHERE excluded.sequence > editorial_event_docs.sequence OR (excluded.sequence = editorial_event_docs.sequence AND excluded.op_index >= editorial_event_docs.op_index)`,
		eventID, docID, seq, opIndex); err != nil {
		return "", err
	}
	return oldDoc, nil
}

func replaceWMRefsAndCollectDocsTx(ctx context.Context, tx *sql.Tx, canonicalID string, eventIDs []string, scope *applyScope) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM editorial_wm_refs WHERE object_canonical_id=?`, canonicalID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, id := range eventIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO editorial_wm_refs(object_canonical_id, event_id) VALUES (?,?)`, canonicalID, id); err != nil {
			return err
		}
		var docID string
		err := tx.QueryRowContext(ctx, `SELECT doc_id FROM editorial_event_docs WHERE event_id=?`, id).Scan(&docID)
		if err == nil {
			scope.addDoc(docID)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

func resolveAffectedPublicationsTx(ctx context.Context, tx *sql.Tx, scope *applyScope) error {
	if scope.all {
		ids, err := allPublicationIDsTx(ctx, tx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			scope.addPub(id)
		}
	}
	// A changed publication/version/manifest object can name its document in
	// the object row or only in the stored publication state; resolve both.
	docs := make([]string, 0, len(scope.docs)+len(scope.pubs))
	seenDocs := map[string]bool{}
	addDoc := func(doc string) {
		doc = strings.TrimSpace(doc)
		if doc != "" && !seenDocs[doc] {
			seenDocs[doc] = true
			docs = append(docs, doc)
		}
	}
	for doc := range scope.docs {
		addDoc(doc)
	}
	for pubID := range scope.pubs {
		if strings.TrimSpace(pubID) == "" {
			continue
		}
		var doc string
		if err := tx.QueryRowContext(ctx, `SELECT doc_id FROM editorial_objects WHERE publication_id=? AND doc_id<>'' ORDER BY sequence DESC, op_index DESC LIMIT 1`, pubID).Scan(&doc); err == nil {
			addDoc(doc)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT doc_id FROM editorial_publications WHERE publication_id=? AND doc_id<>''`, pubID).Scan(&doc); err == nil {
			addDoc(doc)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	for _, doc := range docs {
		rows, err := tx.QueryContext(ctx, `SELECT publication_id FROM editorial_objects WHERE doc_id=? AND publication_id<>''
			UNION SELECT publication_id FROM editorial_publications WHERE doc_id=? AND doc_id<>''`, doc, doc)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			scope.addPub(id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	return nil
}

var materializeHook func(pubID string)

func objectScope(obj objectgraph.Object) (pubID, docID string) {
	switch obj.ObjectKind {
	case "choir.publication":
		var meta publicationMeta
		if json.Unmarshal(obj.Metadata, &meta) == nil {
			pubID = strings.TrimSpace(meta.PublicationID)
			docID = strings.TrimSpace(meta.SourceDocID)
		}
	case "choir.publication_version":
		var meta versionState
		if json.Unmarshal(obj.Metadata, &meta) == nil {
			pubID = strings.TrimSpace(meta.PublicationID)
			docID = strings.TrimSpace(meta.SourceDocID)
		}
	case "choir.artifact_manifest":
		var manifest manifestRecord
		if json.Unmarshal(obj.Body, &manifest) == nil {
			pubID = strings.TrimSpace(manifest.PublicationID)
		}
	case "choir.wm_event":
		var ev worldmachine.Event
		if json.Unmarshal(obj.Body, &ev) == nil {
			docID = wmEventDocID(ev)
		}
	}
	return pubID, docID
}

func wmEventDocID(ev worldmachine.Event) string {
	for _, tag := range ev.Envelope.TopicTags {
		if strings.HasPrefix(tag, "doc:") {
			if id := strings.TrimSpace(strings.TrimPrefix(tag, "doc:")); id != "" {
				return id
			}
		}
	}
	for _, ent := range ev.Envelope.JoinedEntities {
		if strings.HasPrefix(ent, "doc:") {
			if id := strings.TrimSpace(strings.TrimPrefix(ent, "doc:")); id != "" {
				return id
			}
		}
	}
	return ""
}

func materializeAndStorePublicationTx(ctx context.Context, tx *sql.Tx, pubID string) error {
	if materializeHook != nil {
		materializeHook(pubID)
	}
	state, maxSeq, err := materializePublicationTx(ctx, tx, pubID)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO editorial_publications(publication_id, doc_id, state_json, state_hash, max_sequence) VALUES (?,?,?,?,?)
		ON CONFLICT(publication_id) DO UPDATE SET doc_id=excluded.doc_id, state_json=excluded.state_json, state_hash=excluded.state_hash, max_sequence=excluded.max_sequence`,
		pubID, state.DocID, string(raw), shaHex(raw), maxSeq); err != nil {
		return err
	}
	return nil
}

func materializePublicationTx(ctx context.Context, tx *sql.Tx, pubID string) (publicationState, uint64, error) {
	st := publicationState{PublicationID: pubID}
	var maxSeq uint64
	raise := func(seq uint64) {
		if seq > maxSeq {
			maxSeq = seq
		}
	}

	// --- Publication object (latest canonical arrival). ---
	var pubJSON string
	var pubSeq uint64
	err := tx.QueryRowContext(ctx, `SELECT object_json, sequence FROM editorial_objects WHERE object_kind='choir.publication' AND publication_id=? ORDER BY sequence DESC, op_index DESC LIMIT 1`, pubID).Scan(&pubJSON, &pubSeq)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		st.Missing = true
	case err != nil:
		return st, maxSeq, err
	default:
		raise(pubSeq)
		var obj objectgraph.Object
		if err := json.Unmarshal([]byte(pubJSON), &obj); err != nil {
			return st, maxSeq, fmt.Errorf("decode publication %s: %w", pubID, err)
		}
		st.CanonicalID = obj.CanonicalID
		st.Tombstone = obj.Tombstone
		st.UpdatedAt = obj.UpdatedAt.UTC()
		if err := json.Unmarshal(obj.Metadata, &st.Meta); err != nil {
			st.MetaInvalid = true
			st.MetaError = err.Error()
		} else {
			st.Meta.PublicationID = strings.TrimSpace(st.Meta.PublicationID)
			if st.Meta.PublicationID == "" {
				st.Meta.PublicationID = pubID
			}
			st.DocID = strings.TrimSpace(st.Meta.SourceDocID)
		}
	}
	if st.DocID == "" {
		_ = tx.QueryRowContext(ctx, `SELECT doc_id FROM editorial_objects WHERE object_kind='choir.publication_version' AND publication_id=? AND doc_id<>'' LIMIT 1`, pubID).Scan(&st.DocID)
	}

	// --- Versions through the production has_version edges, sorted by
	// revision number; duplicate revision edges are skipped like
	// platform.publishedVersions, and tombstoned edges are absent like
	// platform.ListEdgesByKind. ---
	var versionEdges []objectgraph.Edge
	if st.CanonicalID != "" {
		rows, err := tx.QueryContext(ctx, `SELECT edge_json FROM editorial_edges WHERE from_id=? AND kind='has_version' ORDER BY sequence ASC, op_index ASC`, st.CanonicalID)
		if err != nil {
			return st, maxSeq, err
		}
		for rows.Next() {
			var edgeJSON string
			if err := rows.Scan(&edgeJSON); err != nil {
				rows.Close()
				return st, maxSeq, err
			}
			var edge objectgraph.Edge
			if err := json.Unmarshal([]byte(edgeJSON), &edge); err != nil {
				rows.Close()
				return st, maxSeq, fmt.Errorf("decode has_version edge: %w", err)
			}
			if edge.Tombstone {
				continue
			}
			versionEdges = append(versionEdges, edge)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return st, maxSeq, err
		}
		rows.Close()
	}
	seenRevision := map[int]bool{}
	for _, edge := range versionEdges {
		var verObjRaw string
		var verSeq uint64
		err := tx.QueryRowContext(ctx, `SELECT object_json, sequence FROM editorial_objects WHERE canonical_id=? AND object_kind='choir.publication_version'`, edge.ToID).Scan(&verObjRaw, &verSeq)
		if errors.Is(err, sql.ErrNoRows) {
			// Production frontRow returns no row for a version object missing
			// from the graph; keep a placeholder so the exclusion is visible.
			continue
		}
		if err != nil {
			return st, maxSeq, err
		}
		raise(verSeq)
		var verObj objectgraph.Object
		if err := json.Unmarshal([]byte(verObjRaw), &verObj); err != nil {
			return st, maxSeq, fmt.Errorf("decode version %s: %w", edge.ToID, err)
		}
		var vs versionState
		if err := json.Unmarshal(verObj.Metadata, &vs); err != nil {
			return st, maxSeq, fmt.Errorf("decode version metadata %s: %w", edge.ToID, err)
		}
		vs.CanonicalID = verObj.CanonicalID
		if vs.Revision <= 0 || seenRevision[vs.Revision] {
			continue
		}
		seenRevision[vs.Revision] = true
		if err := attachManifestTx(ctx, tx, &vs, &maxSeq); err != nil {
			return st, maxSeq, err
		}
		st.Versions = append(st.Versions, vs)
	}
	sort.Slice(st.Versions, func(i, j int) bool {
		if st.Versions[i].Revision != st.Versions[j].Revision {
			return st.Versions[i].Revision < st.Versions[j].Revision
		}
		return st.Versions[i].CanonicalID < st.Versions[j].CanonicalID
	})
	if len(st.Versions) > 0 && st.DocID == "" {
		st.DocID = st.Versions[len(st.Versions)-1].SourceDocID
	}

	// --- World-machine prominence forecasts and their settlements/citations
	// for this publication's document. Bound revisions are resolved in the
	// witness from each version's SourceRevisionID; a forecast for one
	// revision is never inherited by another. ---
	if st.DocID != "" {
		rows, err := tx.QueryContext(ctx, `SELECT canonical_id, object_json, sequence FROM editorial_objects WHERE object_kind='choir.wm_event' AND doc_id=? ORDER BY canonical_id ASC`, st.DocID)
		if err != nil {
			return st, maxSeq, err
		}
		for rows.Next() {
			var cid, raw string
			var seq uint64
			if err := rows.Scan(&cid, &raw, &seq); err != nil {
				rows.Close()
				return st, maxSeq, err
			}
			raise(seq)
			var obj objectgraph.Object
			if err := json.Unmarshal([]byte(raw), &obj); err != nil {
				rows.Close()
				return st, maxSeq, fmt.Errorf("decode world-machine object %s: %w", cid, err)
			}
			fc, ok, ferr := parseWMForecast(string(obj.Body))
			if ferr != nil {
				rows.Close()
				return st, maxSeq, fmt.Errorf("decode world-machine event %s: %w", cid, ferr)
			}
			if !ok {
				continue
			}
			if fc.DocID == "" {
				fc.DocID = st.DocID
			}
			st.Forecasts = append(st.Forecasts, fc)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return st, maxSeq, err
		}
		rows.Close()
		sort.Slice(st.Forecasts, func(i, j int) bool { return st.Forecasts[i].EventID < st.Forecasts[j].EventID })
	}
	forecastIDs := map[string]bool{}
	for _, fc := range st.Forecasts {
		forecastIDs[fc.EventID] = true
	}
	if len(forecastIDs) > 0 {
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT o.canonical_id, o.object_kind, o.object_json, o.sequence
			FROM editorial_wm_refs r
			JOIN editorial_event_docs ed ON ed.event_id = r.event_id
			JOIN editorial_objects o ON o.canonical_id = r.object_canonical_id
			WHERE ed.doc_id = ? AND o.object_kind IN ('choir.wm_settlement','choir.wm_citation')
			ORDER BY o.canonical_id ASC`, st.DocID)
		if err != nil {
			return st, maxSeq, err
		}
		for rows.Next() {
			var cid, kind, raw string
			var seq uint64
			if err := rows.Scan(&cid, &kind, &raw, &seq); err != nil {
				rows.Close()
				return st, maxSeq, err
			}
			var obj objectgraph.Object
			if err := json.Unmarshal([]byte(raw), &obj); err != nil {
				rows.Close()
				return st, maxSeq, fmt.Errorf("decode world-machine object %s: %w", cid, err)
			}
			switch kind {
			case "choir.wm_settlement":
				var s worldmachine.HorizonSettlement
				if err := json.Unmarshal(obj.Body, &s); err != nil {
					rows.Close()
					return st, maxSeq, fmt.Errorf("decode world-machine settlement %s: %w", cid, err)
				}
				if !forecastIDs[s.ForecastEventID] {
					continue
				}
				raise(seq)
				st.Settlements = append(st.Settlements, wmSettlementState{
					ForecastEventID: s.ForecastEventID, Horizon: s.Horizon, GraceBuffer: s.GraceBuffer,
					SettledAt: s.SettledAt, Verdict: s.Verdict, Superseded: s.Superseded,
					WitnessSourceID: s.WitnessSourceID, WitnessEventID: s.WitnessEventID,
				})
			case "choir.wm_citation":
				var c worldmachine.Citation
				if err := json.Unmarshal(obj.Body, &c); err != nil {
					rows.Close()
					return st, maxSeq, fmt.Errorf("decode world-machine citation %s: %w", cid, err)
				}
				if !forecastIDs[c.FromEventID] && !forecastIDs[c.ToEventID] {
					continue
				}
				raise(seq)
				st.Citations = append(st.Citations, wmCitationState{FromEventID: c.FromEventID, ToEventID: c.ToEventID, Kind: c.Kind})
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return st, maxSeq, err
		}
		rows.Close()
		sort.Slice(st.Settlements, func(i, j int) bool { return st.Settlements[i].ForecastEventID < st.Settlements[j].ForecastEventID })
		sort.Slice(st.Citations, func(i, j int) bool {
			if st.Citations[i].FromEventID != st.Citations[j].FromEventID {
				return st.Citations[i].FromEventID < st.Citations[j].FromEventID
			}
			return st.Citations[i].ToEventID < st.Citations[j].ToEventID
		})
	}
	st.MaxSequence = maxSeq
	return st, maxSeq, nil
}

func attachManifestTx(ctx context.Context, tx *sql.Tx, vs *versionState, maxSeq *uint64) error {
	// Match the host's first live edge by creation time. Decode timestamps
	// before ordering so offsets and fractional seconds compare correctly.
	rows, err := tx.QueryContext(ctx, `SELECT edge_json, sequence FROM editorial_edges WHERE from_id=? AND kind='has_manifest' ORDER BY sequence,op_index,edge_id`, vs.CanonicalID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var edge objectgraph.Edge
	found := false
	for rows.Next() {
		var raw string
		var seq uint64
		if err := rows.Scan(&raw, &seq); err != nil {
			return err
		}
		var candidate objectgraph.Edge
		if err := json.Unmarshal([]byte(raw), &candidate); err != nil {
			return err
		}
		if seq > *maxSeq {
			*maxSeq = seq
		}
		if !candidate.Tombstone && (!found || candidate.CreatedAt.Before(edge.CreatedAt)) {
			edge, found = candidate, true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !found {
		vs.ManifestMissing = true
		return nil
	}
	var manifestRaw string
	var manSeq uint64
	err = tx.QueryRowContext(ctx, `SELECT object_json, sequence FROM editorial_objects WHERE canonical_id=? AND object_kind='choir.artifact_manifest'`, edge.ToID).Scan(&manifestRaw, &manSeq)
	if errors.Is(err, sql.ErrNoRows) {
		vs.ManifestMissing = true
		return nil
	}
	if err != nil {
		return err
	}
	if manSeq > *maxSeq {
		*maxSeq = manSeq
	}
	var manObj objectgraph.Object
	if err := json.Unmarshal([]byte(manifestRaw), &manObj); err != nil {
		vs.ManifestError = err.Error()
		return nil
	}
	var manifest manifestRecord
	if err := json.Unmarshal(manObj.Body, &manifest); err != nil {
		vs.ManifestError = err.Error()
		return nil
	}
	vs.Manifest = manifest
	vs.ManifestOK = true
	return nil
}

func parseWMForecast(raw string) (wmForecastState, bool, error) {
	var ev worldmachine.Event
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		return wmForecastState{}, false, err
	}
	if !worldmachine.IsProminenceEvent(ev) || ev.Envelope.Stroke != worldmachine.StrokeForecast {
		return wmForecastState{}, false, nil
	}
	docID := wmEventDocID(ev)
	revKey := forecastRevisionKey(ev.Envelope.ID, docID)
	var probPresent bool
	if ev.Payload != nil && ev.Payload.Claim != nil {
		// Probe the raw claim object for the presence of the probability key,
		// so an explicit zero stays distinct from an absent probability.
		var probe struct {
			Payload *struct {
				Claim map[string]json.RawMessage `json:"claim"`
			} `json:"payload"`
		}
		if err := json.Unmarshal([]byte(raw), &probe); err == nil && probe.Payload != nil && probe.Payload.Claim != nil {
			_, probPresent = probe.Payload.Claim["probability"]
		}
	}
	horizon := ev.Envelope.Horizon
	if horizon.IsZero() && ev.Payload != nil && ev.Payload.Claim != nil {
		horizon = ev.Payload.Claim.Horizon
	}
	grace := ev.Envelope.GraceBuffer
	if grace == 0 && ev.Payload != nil && ev.Payload.Claim != nil {
		grace = ev.Payload.Claim.GraceBuffer
	}
	prob := 0.0
	if ev.Payload != nil && ev.Payload.Claim != nil {
		prob = ev.Payload.Claim.Probability
	}
	return wmForecastState{
		EventID: ev.Envelope.ID, DocID: docID, RevisionKey: revKey,
		Probability: prob, ProbabilityPresent: probPresent,
		HorizonAt: horizon.UTC(), GraceBuffer: grace, CreatedAt: ev.Envelope.CreatedAt.UTC(),
		Provenance:        worldmachine.ProminenceValueProvenance(ev),
		SupersedesEventID: strings.TrimSpace(ev.Envelope.SupersedesEventID),
	}, true, nil
}

func forecastRevisionKey(eventID, docID string) string {
	prefix := "wm:prominence:" + docID + ":"
	if strings.TrimSpace(docID) == "" || !strings.HasPrefix(eventID, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(eventID, prefix)
	if i := strings.LastIndex(rest, ":"); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

// --- Witness model and production front selection/ranking ---

type FrontRoute struct {
	Bare      string `json:"bare"`
	Permalink string `json:"permalink"`
}

// ScoreOverlay is an immutable snapshot of the host-written front-importance
// scores file. Raw is the exact file bytes; SHA256 is the identity those bytes
// and the witness are bound to; ModTime is the file mtime used for the 24-hour
// freshness rule at the explicit witness clock. Source names where the
// immutable bytes were copied from (informational only).
type ScoreOverlay struct {
	Raw     []byte    `json:"-"`
	SHA256  string    `json:"sha256,omitempty"`
	ModTime time.Time `json:"mod_time,omitempty"`
	Source  string    `json:"source,omitempty"`
}

// LoadScoreOverlay reads one scores file once into an immutable snapshot.
func LoadScoreOverlay(path string) (*ScoreOverlay, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("editorial: score overlay path required")
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("editorial: score overlay %s is a directory", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	after, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !after.ModTime().Equal(info.ModTime()) || after.Size() != info.Size() {
		return nil, fmt.Errorf("editorial: score overlay %s changed while being read", path)
	}
	return &ScoreOverlay{Raw: raw, SHA256: shaHex(raw), ModTime: info.ModTime().UTC(), Source: path}, nil
}

// VerifiedDigest returns the SHA-256 of Raw, refusing a supplied SHA256 that
// does not match the exact bytes.
func (o *ScoreOverlay) VerifiedDigest() (string, error) {
	if o == nil {
		return "", nil
	}
	actual := shaHex(o.Raw)
	want := strings.ToLower(strings.TrimSpace(o.SHA256))
	if want != "" && want != actual {
		return "", fmt.Errorf("%w: declared %s, bytes %s", ErrScoreOverlayMismatch, want, actual)
	}
	return actual, nil
}

type resolvedScoreOverlay struct {
	status  string
	sha256  string
	modTime time.Time
	source  string
	errText string
	rows    map[string]frontoverlay.Row
	list    *sectionlist.Published
}

func resolveScoreOverlay(o *ScoreOverlay, clock time.Time) (resolvedScoreOverlay, error) {
	if o == nil {
		return resolvedScoreOverlay{status: "missing"}, nil
	}
	sha, err := o.VerifiedDigest()
	if err != nil {
		return resolvedScoreOverlay{}, err
	}
	res := resolvedScoreOverlay{status: "invalid", sha256: sha, modTime: o.ModTime.UTC(), source: strings.TrimSpace(o.Source)}
	if clock.Sub(o.ModTime) > frontoverlay.MaxAge {
		res.status = "stale"
		return res, nil
	}
	rows, list, perr := frontoverlay.Parse(o.Raw)
	if perr != nil {
		res.errText = perr.Error()
		return res, nil
	}
	res.status = "applied"
	res.rows = rows
	res.list = list
	return res, nil
}

type WitnessOptions struct {
	Head            uint64
	HeadDigest      string
	Epoch           string
	Clock           time.Time
	Calibration     string
	Eligibility     string
	AutopaperOwners []string
	// ScoreOverlay is the immutable scores-file snapshot overlaid by the
	// production read path at the same head and explicit clock. Nil is a
	// missing file.
	ScoreOverlay *ScoreOverlay
	// Section filters the eligible candidate set before frontrank ranking,
	// as ListFrontStoriesInSection filters its publication scan to section
	// members. Empty is the whole front.
	Section string
}

type Witness struct {
	Schema           string             `json:"schema"`
	Epoch            string             `json:"epoch"`
	Head             uint64             `json:"head"`
	HeadDigest       string             `json:"head_digest"`
	Clock            string             `json:"clock"`
	Calibration      string             `json:"calibration"`
	Eligibility      string             `json:"eligibility"`
	SectionFilter    string             `json:"section_filter,omitempty"`
	ScoreFileSHA256  string             `json:"score_file_sha256,omitempty"`
	ScoreFileStatus  string             `json:"score_file_status,omitempty"`
	ScoreFileModTime string             `json:"score_file_mod_time,omitempty"`
	ScoreFileSource  string             `json:"score_file_source,omitempty"`
	ScoreFileError   string             `json:"score_file_error,omitempty"`
	Stories          []WitnessStory     `json:"stories"`
	Exclusions       []WitnessExclusion `json:"exclusions"`
	Historical       []HistoricalRef    `json:"historical_refs"`
	Digest           string             `json:"digest"`
}

type WitnessStory struct {
	PublicationID       string            `json:"publication_id"`
	Title               string            `json:"title"`
	Route               FrontRoute        `json:"route"`
	UpdatedAt           time.Time         `json:"updated_at"`
	VersionCount        int               `json:"version_count"`
	LatestRevision      int               `json:"latest_revision"`
	RevisionID          string            `json:"revision_id"`
	RevisionCanonicalID string            `json:"revision_canonical_id"`
	SourceDocID         string            `json:"source_doc_id"`
	SourceRevisionID    string            `json:"source_revision_id"`
	ContentDigest       string            `json:"content_digest"`
	Prominence          *float64          `json:"prominence,omitempty"`
	ProminencePresent   bool              `json:"prominence_present"`
	ProminenceSource    string            `json:"prominence_source,omitempty"`
	Promo               bool              `json:"promo"`
	Section             string            `json:"section,omitempty"`
	Sections            []string          `json:"sections,omitempty"`
	SectionFallback     bool              `json:"section_fallback,omitempty"`
	SourceCount         *int              `json:"source_count,omitempty"`
	Words               *int              `json:"words,omitempty"`
	Rank                int               `json:"rank"`
	Score               float64           `json:"score"`
	ScoreKnown          bool              `json:"score_known"`
	ScoreBasis          string            `json:"score_basis"`
	ByProminence        bool              `json:"by_prominence"`
	Demoted             bool              `json:"demoted"`
	Lead                bool              `json:"lead"`
	LeadEligible        bool              `json:"lead_eligible"`
	Forecasts           []WitnessForecast `json:"forecasts"`
	Historical          []HistoricalRef   `json:"historical_refs"`
}

type WitnessExclusion struct {
	PublicationID string `json:"publication_id"`
	CanonicalID   string `json:"canonical_id,omitempty"`
	Reason        string `json:"reason"`
	Detail        string `json:"detail,omitempty"`
}

type WitnessForecast struct {
	ForecastID           string  `json:"forecast_id"`
	RevisionKey          string  `json:"revision_key"`
	PublicationVersionID string  `json:"publication_version_id,omitempty"`
	Bound                bool    `json:"bound"`
	Probability          float64 `json:"probability"`
	ProbabilityPresent   bool    `json:"probability_present"`
	Provenance           string  `json:"provenance,omitempty"`
	Horizon              string  `json:"horizon,omitempty"`
	GraceUntil           string  `json:"grace_until,omitempty"`
	Expired              bool    `json:"expired"`
	Due                  bool    `json:"due"`
	SupersededBy         string  `json:"superseded_by,omitempty"`
	Settled              bool    `json:"settled"`
	SettledAt            string  `json:"settled_at,omitempty"`
	Verdict              string  `json:"verdict,omitempty"`
	HistoricalRef        string  `json:"historical_ref,omitempty"`
}

type HistoricalRef struct {
	Ref string `json:"ref"`
}

func (p *Projection) Witness(ctx context.Context, opts WitnessOptions) (Witness, error) {
	if p == nil || p.db == nil {
		return Witness{}, errors.New("editorial: nil projection")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Head == 0 {
		return Witness{}, fmt.Errorf("%w: head required", ErrInvalidEvent)
	}
	if opts.Clock.IsZero() {
		return Witness{}, fmt.Errorf("%w: explicit witness clock required", ErrInvalidEvent)
	}
	cur, err := p.Cursor(ctx)
	if err != nil {
		return Witness{}, err
	}
	if opts.Head < cur.HeadSequence {
		return Witness{}, fmt.Errorf("%w: requested %d, cursor %d", ErrStaleHead, opts.Head, cur.HeadSequence)
	}
	if opts.Head > cur.HeadSequence {
		return Witness{}, fmt.Errorf("%w: requested %d, cursor %d", ErrFutureHead, opts.Head, cur.HeadSequence)
	}
	if opts.HeadDigest != "" && opts.HeadDigest != cur.HeadDigest {
		return Witness{}, fmt.Errorf("%w: witness head digest %s, cursor %s", ErrStaleCursor, opts.HeadDigest, cur.HeadDigest)
	}
	if opts.Epoch != "" && opts.Epoch != cur.Epoch {
		return Witness{}, fmt.Errorf("%w: witness epoch %q, cursor %q", ErrEpochMismatch, opts.Epoch, cur.Epoch)
	}
	rows, err := p.queryContext(ctx, `SELECT state_json FROM editorial_publications ORDER BY publication_id ASC`)
	if err != nil {
		return Witness{}, err
	}
	defer rows.Close()
	var states []publicationState
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return Witness{}, err
		}
		var st publicationState
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return Witness{}, fmt.Errorf("editorial: decode publication state: %w", err)
		}
		states = append(states, st)
	}
	if err := rows.Err(); err != nil {
		return Witness{}, err
	}
	return buildWitness(states, cur, opts)
}

func buildWitness(states []publicationState, cur Cursor, opts WitnessOptions) (Witness, error) {
	clock := opts.Clock.UTC()
	head := opts.Head
	overlay, err := resolveScoreOverlay(opts.ScoreOverlay, clock)
	if err != nil {
		return Witness{}, err
	}
	sectionFilter := strings.TrimSpace(opts.Section)
	if sectionFilter != "" && !frontoverlay.IsLegacySection(sectionFilter) {
		if overlay.status != "applied" || overlay.list == nil || !overlay.list.Has(sectionFilter) {
			return Witness{}, fmt.Errorf("%w: %s", ErrInvalidSection, sectionFilter)
		}
	}
	w := Witness{Schema: SchemaName, Epoch: cur.Epoch, Head: head, HeadDigest: cur.HeadDigest,
		Clock: clock.Format(time.RFC3339Nano), Calibration: opts.Calibration, Eligibility: opts.Eligibility,
		SectionFilter: sectionFilter, ScoreFileSHA256: overlay.sha256, ScoreFileStatus: overlay.status,
		Stories: []WitnessStory{}, Exclusions: []WitnessExclusion{}, Historical: []HistoricalRef{}}
	if !overlay.modTime.IsZero() {
		w.ScoreFileModTime = overlay.modTime.Format(time.RFC3339Nano)
	}
	w.ScoreFileSource = overlay.source
	w.ScoreFileError = overlay.errText
	allow := map[string]bool{}
	for _, owner := range opts.AutopaperOwners {
		if owner = strings.TrimSpace(owner); owner != "" {
			allow[owner] = true
		}
	}
	type candidate struct {
		state   publicationState
		version versionState
		row     frontrank.Row
		story   WitnessStory
	}
	var cands []candidate
	var allHist []HistoricalRef

	for _, st := range states {
		if st.Missing {
			w.Exclusions = append(w.Exclusions, WitnessExclusion{PublicationID: st.PublicationID, CanonicalID: st.CanonicalID, Reason: "publication_missing", Detail: "no choir.publication object is present for this publication id"})
			continue
		}
		if st.Tombstone {
			w.Exclusions = append(w.Exclusions, WitnessExclusion{PublicationID: statePubID(st), CanonicalID: st.CanonicalID, Reason: "publication_tombstoned"})
			continue
		}
		if st.MetaInvalid {
			w.Exclusions = append(w.Exclusions, WitnessExclusion{PublicationID: statePubID(st), CanonicalID: st.CanonicalID, Reason: "metadata_invalid", Detail: st.MetaError})
			continue
		}
		meta := st.Meta
		pubID := statePubID(st)
		if strings.TrimSpace(meta.State) != "published" {
			stateName := strings.TrimSpace(meta.State)
			if stateName == "" {
				stateName = "empty"
			}
			reason := "state_" + sanitizeReason(stateName)
			detail := ""
			if stateName == "merged" {
				detail = "merged_into=" + meta.MergedInto
				if meta.MergedIntoRoute != "" {
					detail += " route=" + meta.MergedIntoRoute
				}
				ref := "publication:" + pubID + ":merged_into:" + meta.MergedInto
				if meta.MergedAt != "" {
					ref += "@" + meta.MergedAt
				}
				allHist = append(allHist, HistoricalRef{Ref: ref})
			} else {
				ref := "publication:" + pubID + ":state_" + stateName
				if !st.UpdatedAt.IsZero() {
					ref += "@" + st.UpdatedAt.UTC().Format(time.RFC3339Nano)
				}
				allHist = append(allHist, HistoricalRef{Ref: ref})
			}
			w.Exclusions = append(w.Exclusions, WitnessExclusion{PublicationID: pubID, CanonicalID: st.CanonicalID, Reason: reason, Detail: detail})
			continue
		}
		bareRoute := normalizePublicationRoutePath(meta.RoutePath)
		if strings.TrimSpace(meta.RoutePath) == "" || bareRoute == "/" {
			w.Exclusions = append(w.Exclusions, WitnessExclusion{PublicationID: pubID, CanonicalID: st.CanonicalID, Reason: "route_missing"})
			continue
		}
		if strings.TrimSpace(meta.PublishMode) != "auto" {
			mode := strings.TrimSpace(meta.PublishMode)
			if mode == "" {
				mode = "unrecorded"
			}
			w.Exclusions = append(w.Exclusions, WitnessExclusion{PublicationID: pubID, CanonicalID: st.CanonicalID, Reason: "publish_mode_" + sanitizeReason(mode), Detail: "only publish_mode=auto publications are Autopaper stories"})
			continue
		}
		owner := strings.TrimSpace(meta.OwnerID)
		if owner == "" {
			owner = strings.TrimSpace(meta.OwnerID)
		}
		if len(allow) > 0 && !allow[owner] {
			w.Exclusions = append(w.Exclusions, WitnessExclusion{PublicationID: pubID, CanonicalID: st.CanonicalID, Reason: "owner_not_allowed", Detail: owner})
			continue
		}
		if len(st.Versions) == 0 {
			w.Exclusions = append(w.Exclusions, WitnessExclusion{PublicationID: pubID, CanonicalID: st.CanonicalID, Reason: "no_versions"})
			continue
		}
		latest := st.Versions[len(st.Versions)-1]
		if latest.CanonicalID == "" || latest.PublicationVersionID == "" && latest.Revision <= 0 {
			w.Exclusions = append(w.Exclusions, WitnessExclusion{PublicationID: pubID, CanonicalID: st.CanonicalID, Reason: "version_missing"})
			continue
		}
		if latest.ManifestMissing {
			return Witness{}, fmt.Errorf("editorial: publication %s version v%d has no manifest edge", pubID, latest.Revision)
		}
		if latest.ManifestError != "" {
			return Witness{}, fmt.Errorf("editorial: publication %s version v%d manifest: %s", pubID, latest.Revision, latest.ManifestError)
		}
		if !latest.ManifestOK {
			return Witness{}, fmt.Errorf("editorial: publication %s version v%d has no manifest", pubID, latest.Revision)
		}
		if !publicationAccessPolicyAllowsPublicRoute(latest.Manifest.AccessPolicy) {
			w.Exclusions = append(w.Exclusions, WitnessExclusion{PublicationID: pubID, CanonicalID: st.CanonicalID, Reason: "access_policy_not_public"})
			continue
		}

		updatedAt := st.UpdatedAt
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(meta.FrontUpdatedAt)); err == nil {
			updatedAt = t.UTC()
		} else if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(latest.PublishedAt)); err == nil {
			updatedAt = t.UTC()
		}
		title := strings.TrimSpace(meta.Title)
		if title == "" {
			title = strings.TrimSpace(latest.Manifest.Title)
		}
		sourceCount, words := frontDepth(latest.Manifest.BodyDoc, latest.Manifest.Anchors)
		route := FrontRoute{Bare: bareRoute, Permalink: versionPermalink(bareRoute, latest.Revision)}
		baseProminencePresent := latest.Manifest.Prominence != nil
		prominenceSource := "absent"
		if baseProminencePresent {
			prominenceSource = "manifest"
		}
		story := WitnessStory{
			PublicationID: pubID, Title: title, Route: route, UpdatedAt: updatedAt,
			VersionCount: len(st.Versions), LatestRevision: latest.Revision,
			RevisionID: latest.PublicationVersionID, RevisionCanonicalID: latest.CanonicalID,
			SourceDocID: st.DocID, SourceRevisionID: latest.SourceRevisionID,
			ContentDigest: firstNonEmpty(latest.ManifestHash, latest.Manifest.ContentHash),
			Prominence:    copyFloatPtr(latest.Manifest.Prominence), ProminencePresent: baseProminencePresent,
			SourceCount: copyIntPtr(sourceCount), Words: copyIntPtr(words),
			Forecasts: []WitnessForecast{}, Historical: []HistoricalRef{},
		}
		if row, ok := overlay.rows[pubID]; ok {
			if row.Prominence != nil {
				v := *row.Prominence
				story.Prominence = &v
				prominenceSource = "score_file"
			}
			story.ProminencePresent = story.Prominence != nil
			story.Promo = row.Promo
			story.Section = row.Section
			story.Sections = append([]string(nil), row.Sections...)
			story.SectionFallback = row.SectionFallback
		}
		story.ProminenceSource = prominenceSource
		if sectionFilter != "" && !stringSliceContains(story.Sections, sectionFilter) {
			w.Exclusions = append(w.Exclusions, WitnessExclusion{
				PublicationID: pubID, CanonicalID: st.CanonicalID, Reason: "section_not_member",
				Detail: "filter=" + sectionFilter + " members=" + strings.Join(story.Sections, ","),
			})
			continue
		}
		if story.SourceDocID == "" {
			story.SourceDocID = latest.SourceDocID
		}
		var storyHist, storyAllHist []HistoricalRef
		story.Forecasts, storyHist, storyAllHist = buildStoryHistory(st, latest, clock)
		allHist = append(allHist, storyAllHist...)
		story.Historical = storyHist
		row := frontrank.Row{
			PublicationID: pubID, Title: title, UpdatedAt: updatedAt.UTC().Format(time.RFC3339Nano),
			VersionCount: float64(len(st.Versions)), LatestRevision: latest.Revision,
			Promo: story.Promo, Section: story.Section,
		}
		if story.Prominence != nil {
			v := *story.Prominence
			row.Prominence = &v
		}
		if sourceCount != nil {
			v := float64(*sourceCount)
			row.SourceCount = &v
		}
		if words != nil {
			v := float64(*words)
			row.Words = &v
		}
		row.Route.Bare, row.Route.Permalink = route.Bare, route.Permalink
		cands = append(cands, candidate{state: st, version: latest, row: row, story: story})
	}

	rows := make([]frontrank.Row, len(cands))
	for i := range cands {
		rows[i] = cands[i].row
	}
	scored := frontrank.RankScored(rows)
	byID := map[string]candidate{}
	for _, c := range cands {
		byID[c.story.PublicationID] = c
	}
	for i, sc := range scored {
		c := byID[sc.Row.PublicationID]
		s := c.story
		s.Rank = i + 1
		s.Score = sc.Score
		s.ScoreKnown = sc.Known
		s.ByProminence = sc.ByProminence
		s.Demoted = sc.Demoted
		s.LeadEligible = sc.Row.CanLead()
		s.Lead = i == 0 && sc.Row.CanLead()
		s.ScoreBasis = scoreBasis(sc, rows, s.ProminenceSource, overlay)
		s.Historical = dedupeHistorical(s.Historical)
		w.Stories = append(w.Stories, s)
	}
	sort.Slice(w.Exclusions, func(i, j int) bool {
		if w.Exclusions[i].PublicationID != w.Exclusions[j].PublicationID {
			return w.Exclusions[i].PublicationID < w.Exclusions[j].PublicationID
		}
		return w.Exclusions[i].Reason < w.Exclusions[j].Reason
	})
	w.Historical = dedupeHistorical(allHist)
	if w.Historical == nil {
		w.Historical = []HistoricalRef{}
	}

	// Canonical digest over all witness fields except Digest.
	body := struct {
		Schema           string             `json:"schema"`
		Epoch            string             `json:"epoch"`
		Head             uint64             `json:"head"`
		HeadDigest       string             `json:"head_digest"`
		Clock            string             `json:"clock"`
		Calibration      string             `json:"calibration"`
		Eligibility      string             `json:"eligibility"`
		SectionFilter    string             `json:"section_filter,omitempty"`
		ScoreFileSHA256  string             `json:"score_file_sha256,omitempty"`
		ScoreFileStatus  string             `json:"score_file_status,omitempty"`
		ScoreFileModTime string             `json:"score_file_mod_time,omitempty"`
		ScoreFileSource  string             `json:"score_file_source,omitempty"`
		ScoreFileError   string             `json:"score_file_error,omitempty"`
		Stories          []WitnessStory     `json:"stories"`
		Exclusions       []WitnessExclusion `json:"exclusions"`
		Historical       []HistoricalRef    `json:"historical_refs"`
	}{Schema: w.Schema, Epoch: w.Epoch, Head: w.Head, HeadDigest: w.HeadDigest, Clock: w.Clock,
		Calibration: w.Calibration, Eligibility: w.Eligibility, SectionFilter: w.SectionFilter,
		ScoreFileSHA256: w.ScoreFileSHA256, ScoreFileStatus: w.ScoreFileStatus, ScoreFileModTime: w.ScoreFileModTime,
		ScoreFileSource: w.ScoreFileSource, ScoreFileError: w.ScoreFileError,
		Stories: w.Stories, Exclusions: w.Exclusions, Historical: w.Historical}
	raw, err := json.Marshal(body)
	if err != nil {
		return Witness{}, err
	}
	w.Digest = shaHex(raw)
	return w, nil
}

func buildStoryHistory(st publicationState, latest versionState, clock time.Time) ([]WitnessForecast, []HistoricalRef, []HistoricalRef) {
	var storyHist, allHist []HistoricalRef
	forecasts := []WitnessForecast{}
	for i := 0; i < len(st.Versions)-1; i++ {
		old := st.Versions[i]
		next := st.Versions[i+1]
		ref := "revision:" + old.PublicationVersionID + ":superseded_by:" + next.PublicationVersionID
		storyHist = append(storyHist, HistoricalRef{Ref: ref})
		allHist = append(allHist, HistoricalRef{Ref: ref})
	}
	if latest.SupersedesVersionID != "" {
		ref := "revision:" + latest.SupersedesVersionID + ":superseded_by:" + latest.PublicationVersionID
		storyHist = append(storyHist, HistoricalRef{Ref: ref})
		allHist = append(allHist, HistoricalRef{Ref: ref})
	}
	supersededBy := map[string]string{}
	for _, fc := range st.Forecasts {
		if fc.SupersedesEventID != "" {
			supersededBy[fc.SupersedesEventID] = fc.EventID
		}
	}
	for _, c := range st.Citations {
		if c.Kind == worldmachine.CiteSupersedes && c.ToEventID != "" && supersededBy[c.ToEventID] == "" {
			supersededBy[c.ToEventID] = c.FromEventID
		}
	}
	settlements := map[string]wmSettlementState{}
	for _, s := range st.Settlements {
		settlements[s.ForecastEventID] = s
	}
	revBySource := map[string]versionState{}
	for _, v := range st.Versions {
		if v.SourceRevisionID != "" {
			revBySource[v.SourceRevisionID] = v
		}
		revBySource[v.PublicationVersionID] = v
	}
	for _, fc := range st.Forecasts {
		wf := WitnessForecast{
			ForecastID: fc.EventID, RevisionKey: fc.RevisionKey,
			Probability: fc.Probability, ProbabilityPresent: fc.ProbabilityPresent,
			Provenance: fc.Provenance,
		}
		if rev, ok := revBySource[fc.RevisionKey]; ok {
			wf.Bound = true
			wf.PublicationVersionID = rev.PublicationVersionID
		}
		if !fc.HorizonAt.IsZero() {
			wf.Horizon = fc.HorizonAt.UTC().Format(time.RFC3339Nano)
			graceUntil := fc.HorizonAt.Add(fc.GraceBuffer)
			wf.GraceUntil = graceUntil.UTC().Format(time.RFC3339Nano)
			wf.Expired = !clock.Before(fc.HorizonAt.UTC())
			wf.Due = clock.After(graceUntil.UTC())
		}
		if sup := supersededBy[fc.EventID]; sup != "" {
			wf.SupersededBy = sup
			ref := "forecast:" + fc.EventID + ":superseded_by:" + sup
			if fc.RevisionKey != "" {
				ref = "forecast:" + fc.EventID + ":revision:" + fc.RevisionKey + ":superseded_by:" + sup
			}
			wf.HistoricalRef = ref
			storyHist = append(storyHist, HistoricalRef{Ref: ref})
			allHist = append(allHist, HistoricalRef{Ref: ref})
		}
		if s, ok := settlements[fc.EventID]; ok && !s.SettledAt.After(clock) {
			wf.Settled = true
			wf.SettledAt = s.SettledAt.UTC().Format(time.RFC3339Nano)
			wf.Verdict = string(s.Verdict)
			ref := "forecast:" + fc.EventID + ":revision:" + fc.RevisionKey + ":settled:" + string(s.Verdict) + "@" + wf.SettledAt
			if wf.RevisionKey == "" {
				ref = "forecast:" + fc.EventID + ":settled:" + string(s.Verdict) + "@" + wf.SettledAt
			}
			if wf.HistoricalRef != "" {
				ref = wf.HistoricalRef + ";settled:" + string(s.Verdict) + "@" + wf.SettledAt
			}
			wf.HistoricalRef = ref
			storyHist = append(storyHist, HistoricalRef{Ref: ref})
			allHist = append(allHist, HistoricalRef{Ref: ref})
		}
		if wf.Expired && wf.HistoricalRef == "" {
			ref := "forecast:" + fc.EventID + ":revision:" + fc.RevisionKey + ":expired"
			if wf.RevisionKey == "" {
				ref = "forecast:" + fc.EventID + ":expired"
			}
			wf.HistoricalRef = ref
			storyHist = append(storyHist, HistoricalRef{Ref: ref})
			allHist = append(allHist, HistoricalRef{Ref: ref})
		}
		forecasts = append(forecasts, wf)
	}
	sort.Slice(forecasts, func(i, j int) bool { return forecasts[i].ForecastID < forecasts[j].ForecastID })
	return forecasts, storyHist, allHist
}

func copyFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
func copyIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
func statePubID(st publicationState) string {
	if strings.TrimSpace(st.Meta.PublicationID) != "" {
		return st.Meta.PublicationID
	}
	return st.PublicationID
}
func sanitizeReason(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	var b strings.Builder
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}
func dedupeHistorical(in []HistoricalRef) []HistoricalRef {
	seen := map[string]bool{}
	out := []HistoricalRef{}
	for _, h := range in {
		if h.Ref == "" || seen[h.Ref] {
			continue
		}
		seen[h.Ref] = true
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ref < out[j].Ref })
	return out
}

func normalizePublicationRoutePath(routePath string) string {
	normalized := "/" + strings.TrimLeft(strings.TrimSpace(routePath), "/")
	if normalized != "/" && strings.HasPrefix(normalized, "/pub/texture/") {
		normalized = strings.TrimRight(normalized, "/")
	}
	return normalized
}
func versionPermalink(bare string, revision int) string {
	return strings.TrimRight(bare, "/") + "/v" + fmt.Sprintf("%d", revision)
}

func publicationAccessPolicyAllowsPublicRoute(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var policy struct {
		Visibility string `json:"visibility"`
		Route      string `json:"route"`
	}
	if err := json.Unmarshal(raw, &policy); err != nil {
		return false
	}
	visibility := strings.ToLower(strings.TrimSpace(policy.Visibility))
	route := strings.ToLower(strings.TrimSpace(policy.Route))
	return visibility == "public" && (route == "" || route == "public")
}

func frontDepth(bodyDoc json.RawMessage, anchors []manifestAnchor) (*int, *int) {
	raw := strings.TrimSpace(string(bodyDoc))
	if raw == "" || raw == "null" {
		return nil, nil
	}
	var doc texturedoc.StructuredTextureDoc
	if err := json.Unmarshal(bodyDoc, &doc); err != nil {
		return nil, nil
	}
	sources := map[string]bool{}
	for _, a := range anchors {
		if strings.TrimSpace(a.AnchorID) == "" || strings.TrimSpace(a.Ref.Doc) == "" {
			continue
		}
		key := strings.TrimSpace(a.SourceEntityID)
		if key == "" {
			key = strings.TrimSpace(a.Ref.Doc)
		}
		sources[key] = true
	}
	words := 0
	var walk func(texturedoc.Node)
	walk = func(n texturedoc.Node) {
		if n.Type == "text" {
			words += texturedoc.CountWords(n.Text)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(doc.Doc)
	sourceCount := len(sources)
	return &sourceCount, &words
}

func scoreBasis(sc frontrank.Scored, rows []frontrank.Row, prominenceSource string, overlay resolvedScoreOverlay) string {
	present := "absent"
	if sc.Row.Prominence != nil {
		present = fmt.Sprintf("%g", *sc.Row.Prominence)
	}
	newest, haveNewest := int64(math.MinInt64), false
	for _, r := range rows {
		if ms, ok := r.UpdatedMs(); ok && (!haveNewest || ms > newest) {
			newest, haveNewest = ms, true
		}
	}
	edition := ""
	if haveNewest {
		edition = fmt.Sprintf("%d", newest)
	}
	basis := fmt.Sprintf("frontrank.RankScored;by_prominence=%t;prominence_source=%s;prominence=%s;prominence_present=%t;demoted=%t;updated_ms=%s;edition_ms=%s;score_file_status=%s",
		sc.ByProminence, prominenceSource, present, sc.Row.Prominence != nil, sc.Demoted, fmt.Sprintf("%d", mustUpdatedMs(sc.Row)), edition, overlay.status)
	if overlay.sha256 != "" {
		basis += ";score_file_sha256=" + overlay.sha256
	}
	return basis
}

func stringSliceContains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func mustUpdatedMs(r frontrank.Row) int64 {
	ms, ok := r.UpdatedMs()
	if !ok {
		return math.MinInt64
	}
	return ms
}
