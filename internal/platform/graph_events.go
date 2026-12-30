package platform

// The HOST side of graph event identity (G1 step 1b; docs/design/
// graph-event-identity-2026-12-09.md). A computer exports the events it minted
// and its counted memberships; corpusd (the custodian) checks each item
// mechanically, never judging sameness, and writes
//
//	choir.event_projection  one graph event, key event_id, written once
//	choir.event_claim       the one attachment of a capture, key member:<capture>
//	in_event edge           capture -> graph event, from the claim's content
//
// Append-only: nothing here tombstones, rewrites or deletes a row; only an
// owner's purge does (account_purge.go). The owner and computer of a guest
// come from vmctl's binding, never from the body; every lookup derives its
// object id from the body's owner, so one owner never reads, links or deletes
// another's rows.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/eventid"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	ogKindEventProjection = objectgraph.ObjectKind("choir.event_projection")
	ogKindEventClaim      = objectgraph.ObjectKind("choir.event_claim")

	// graphJoinMinP is the guest's eventJoinP (internal/agentcore/
	// event_layer.go): a counted membership has p in [graphJoinMinP, 1].
	graphJoinMinP = 0.92

	graphMaxItems       = 1000 // events and memberships a request may carry
	graphMaxReadIDs     = 5000 // ids a read request may name
	graphMaxIDRunes     = 128
	graphMaxOriginRunes = 100
	graphHeadlineRunes  = 300
	graphClockSkew      = 5 * time.Minute
	graphBodyMax        = 1 << 20

	// graphCorroborationUnavailable is step 1b's answer for the count and for
	// each event's corroboration; step 1c replaces it with the number.
	graphCorroborationUnavailable = "unavailable: attribution not landed"
)

var (
	// graphStatementHook, when set (tests only), is called before each
	// statement the graph event code makes, by operation name; an error it
	// returns is that statement's error.
	graphStatementHook func(op string) error
	// graphPurgeStepHook, when set (tests only), is called after each step of
	// the graph event purge (1 claims listed, 2 edges, 3 claims, 4 events); an
	// error stops the purge there, as a crash would.
	graphPurgeStepHook func(step int) error
	// graphPurgePage is how many claims or events one purge page reads.
	graphPurgePage = 500
	// graphEdgeChunk is how many ids one edge statement names.
	graphEdgeChunk = 1000

	// The bounds of the owner-scope neighbours answer (bounds on what a caller
	// can cause, not limits on any model call).
	graphNeighboursMaxBytes  = 16 << 20
	graphNeighboursMaxEvents = 5000
	// graphNeighboursGroup is how many asked ids attachGraphEvents resolves
	// per round of store reads before it checks the caps again.
	graphNeighboursGroup = 100
)

func graphHook(op string) error {
	if graphStatementHook != nil {
		return graphStatementHook(op)
	}
	return nil
}

type GraphEventExport struct {
	EventID   string `json:"event_id"`
	OpenedBy  string `json:"opened_by"`
	FirstSeen string `json:"first_seen"`
}

type GraphMembershipExport struct {
	CaptureID     string  `json:"capture_id"`
	EventID       string  `json:"event_id"`
	P             float64 `json:"p"`
	ClaimedOrigin string  `json:"claimed_origin"`
	DecisionID    string  `json:"decision_id"`
}

type GraphEventsRequest struct {
	OwnerID     string                  `json:"owner_id"`
	ComputerID  string                  `json:"computer_id"`
	Events      []GraphEventExport      `json:"events"`
	Memberships []GraphMembershipExport `json:"memberships"`
}

type GraphEventResult struct {
	EventID string `json:"event_id"`
	Outcome string `json:"outcome"`
}

type GraphMembershipResult struct {
	CaptureID       string `json:"capture_id"`
	Outcome         string `json:"outcome"`
	ExistingEventID string `json:"existing_event_id,omitempty"`
}

// GraphEventsResponse answers every item of the request, in its order. An
// item the guest finds no outcome for is pending, for every item kind.
type GraphEventsResponse struct {
	Events      []GraphEventResult      `json:"events"`
	Memberships []GraphMembershipResult `json:"memberships"`
}

type GraphEventsReadRequest struct {
	OwnerID    string   `json:"owner_id"`
	ComputerID string   `json:"computer_id"`
	CaptureIDs []string `json:"capture_ids,omitempty"`
	EventIDs   []string `json:"event_ids,omitempty"`
	Stats      bool     `json:"stats,omitempty"`
}

type GraphCaptureState struct {
	CaptureID string `json:"capture_id"`
	State     string `json:"state"`
}

type GraphEventState struct {
	EventID       string `json:"event_id"`
	State         string `json:"state"`
	Members       int64  `json:"members,omitempty"`
	Corroboration any    `json:"corroboration,omitempty"`
}

type GraphEventStats struct {
	Events                 int64  `json:"events"`
	Claims                 int64  `json:"claims"`
	Edges                  int64  `json:"edges"`
	ClaimWithoutMembership int64  `json:"claim_without_local_membership"`
	Count                  string `json:"count"`
}

type GraphEventsReadResponse struct {
	Captures []GraphCaptureState `json:"captures,omitempty"`
	Events   []GraphEventState   `json:"events,omitempty"`
	Stats    *GraphEventStats    `json:"stats,omitempty"`
}

// GraphEventSummary is one graph event inline in an owner-scope neighbours
// answer. Readers must tolerate fields added later.
type GraphEventSummary struct {
	EventID   string `json:"event_id"`
	Headline  string `json:"headline"`
	FirstSeen string `json:"first_seen"`
	LastSeen  string `json:"last_seen"`
	Members   int64  `json:"members"`
}

func graphEventObjectID(owner, eventID string) (string, error) {
	return objectgraph.BuildCanonicalID(ogKindEventProjection, owner, objectgraph.StableSuffixFromKey(eventID))
}

func graphClaimObjectID(owner, captureID string) (string, error) {
	return objectgraph.BuildCanonicalID(ogKindEventClaim, owner, objectgraph.StableSuffixFromKey("member:"+captureID))
}

// graphCaptureEligible is the Go twin of vecCaptureEligibleSQL's object
// conditions: a web capture, not tombstoned, not superseded, no private label.
func graphCaptureEligible(obj objectgraph.Object) bool {
	return obj.ObjectKind == objectgraph.WebCaptureObjectKind && !obj.Tombstone && obj.SupersededBy == "" &&
		!strings.Contains(string(obj.Metadata), types.LabelOwnerPrivatePrefix)
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }

// idOwner is the owner a canonical id names, read from the id alone (so a
// foreign id is refused without any lookup). That means no existence oracle
// ACROSS owners; within one owner a guest can tell a present capture of
// another computer (refused) from an absent one (pending): accepted, the same
// principal already sees those captures through the owner scope.
func idOwner(id string) (objectgraph.ObjectKind, string, bool) {
	kind, owner, _, err := objectgraph.ParseCanonicalID(id)
	return kind, owner, err == nil
}

// ---- store additions -------------------------------------------------------

// ListEdgesFromAnyChecked lists the live edges of one kind leaving any of the
// ids, in chunks of graphEdgeChunk ids. Each chunk reads with an explicit limit
// of one more than its ids; a chunk that fills it is an error, never a silent
// cut (ListEdgesFromAny's 0 means 50).
func (o *ObjectGraphStore) ListEdgesFromAnyChecked(ctx context.Context, fromIDs []string, kind objectgraph.EdgeKind) ([]objectgraph.Edge, error) {
	var out []objectgraph.Edge
	for start := 0; start < len(fromIDs); start += graphEdgeChunk {
		chunk := fromIDs[start:min(start+graphEdgeChunk, len(fromIDs))]
		if err := graphHook("edges_list"); err != nil {
			return nil, err
		}
		limit := len(chunk) + 1
		edges, err := o.ListEdgesFromAny(ctx, chunk, kind, limit)
		if err != nil {
			return nil, err
		}
		if len(edges) >= limit {
			return nil, fmt.Errorf("platform objectgraph: %d %s edges leave %d objects: the read reached its limit", len(edges), kind, len(chunk))
		}
		out = append(out, edges...)
	}
	return out, nil
}

// ListObjectsByKindPage is one keyset page of an owner's objects of one kind,
// in canonical id order after the given id. The limit must be positive (0 would
// be the default of 50). Generic in the kind: the graph event purge pages
// claims and events with it, and the sameness design's purge reuses it.
func (o *ObjectGraphStore) ListObjectsByKindPage(ctx context.Context, kind objectgraph.ObjectKind, ownerID, after string, limit int) ([]objectgraph.Object, error) {
	if kind == "" || strings.TrimSpace(ownerID) == "" || limit <= 0 {
		return nil, fmt.Errorf("platform objectgraph: list by kind page: kind, owner and a positive limit are required")
	}
	return o.ListObjectsByMetadataPage(ctx, string(kind), "", "", ownerID, after, limit)
}

type graphMemberInfo struct {
	count int64
	last  time.Time
}

// eventMembers counts the live in_event edges into each event object and the
// newest edge's time: one grouped statement per chunk on idx_og_edges_to.
func (o *ObjectGraphStore) eventMembers(ctx context.Context, eventObjIDs []string) (map[string]graphMemberInfo, error) {
	out := map[string]graphMemberInfo{}
	for start := 0; start < len(eventObjIDs); start += graphEdgeChunk {
		chunk := eventObjIDs[start:min(start+graphEdgeChunk, len(eventObjIDs))]
		if err := graphHook("events_members"); err != nil {
			return nil, err
		}
		args := make([]any, 0, len(chunk)+1)
		args = append(args, string(edgeInEvent))
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := o.store.corpus().QueryContext(ctx, `SELECT to_id, COUNT(*), MAX(created_at) FROM og_edges WHERE kind = ? AND NOT tombstone AND to_id IN (?`+
			strings.Repeat(",?", len(chunk)-1)+`) GROUP BY to_id`, args...)
		if err != nil {
			return nil, fmt.Errorf("platform objectgraph: event members: %w", err)
		}
		for rows.Next() {
			var id string
			var info graphMemberInfo
			if err := rows.Scan(&id, &info.count, &info.last); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[id] = info
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (o *ObjectGraphStore) graphStats(ctx context.Context, owner string) (GraphEventStats, error) {
	st := GraphEventStats{Count: graphCorroborationUnavailable}
	db := o.store.corpus()
	for _, q := range []struct {
		dst   *int64
		query string
		args  []any
	}{
		{&st.Events, `SELECT COUNT(*) FROM og_objects WHERE owner_id = ? AND object_kind = ? AND NOT starts_with(canonical_id, ?)`, []any{owner, string(ogKindEventProjection), eventProjectionPrefix}},
		{&st.Claims, `SELECT COUNT(*) FROM og_objects WHERE owner_id = ? AND object_kind = ?`, []any{owner, string(ogKindEventClaim)}},
		{&st.Edges, `SELECT COUNT(*) FROM og_edges e JOIN og_objects c ON c.canonical_id = e.to_id
			WHERE c.owner_id = ? AND c.object_kind = ? AND e.kind = ? AND NOT e.tombstone`, []any{owner, string(ogKindEventProjection), string(edgeInEvent)}},
		{&st.ClaimWithoutMembership, `SELECT COUNT(*) FROM og_objects c WHERE c.owner_id = ? AND c.object_kind = ? AND NOT EXISTS (
			SELECT 1 FROM og_edges e WHERE e.from_id = c.metadata::jsonb->>'capture_id' AND e.to_id = c.metadata::jsonb->>'event_object_id'
			AND e.kind = ? AND NOT e.tombstone)`, []any{owner, string(ogKindEventClaim), string(edgeInEvent)}},
	} {
		if err := graphHook("stats"); err != nil {
			return st, err
		}
		if err := db.QueryRowContext(ctx, q.query, q.args...).Scan(q.dst); err != nil {
			return st, fmt.Errorf("platform objectgraph: graph stats: %w", err)
		}
	}
	return st, nil
}

// ---- the routes ------------------------------------------------------------

func (h *ObjectGraphHandler) graphEventStore() *ObjectGraphStore {
	if h == nil || h.service == nil {
		return nil
	}
	og, _ := h.store.(*ObjectGraphStore)
	return og
}

// HandleGraphEvents handles POST /internal/platform/graph-events.
func (h *ObjectGraphHandler) HandleGraphEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	var req GraphEventsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, graphBodyMax)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	req.OwnerID, req.ComputerID = strings.TrimSpace(req.OwnerID), strings.TrimSpace(req.ComputerID)
	if req.OwnerID == "" || req.ComputerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id and computer_id are required"})
		return
	}
	// A guest is bound to exactly the owner and computer the body names; an
	// internal caller names them. Either way the checks below apply.
	if err := h.requireInternalOrBoundGuest(r, req.OwnerID, req.ComputerID, false); err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	if len(req.Events) > graphMaxItems || len(req.Memberships) > graphMaxItems {
		writeJSON(w, http.StatusBadRequest, apiError{Error: fmt.Sprintf("at most %d events and %d memberships a request", graphMaxItems, graphMaxItems)})
		return
	}
	og := h.graphEventStore()
	if og == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "graph events unavailable"})
		return
	}
	res, err := h.exportGraphEvents(corpusdWriter(r.Context()), og, req)
	if err != nil {
		log.Printf("corpusd: graph events export for %s: %v", req.ComputerID, err)
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "graph events export failed"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type graphEventRef struct {
	obj    objectgraph.Object
	meta   map[string]any
	exists bool
}

func metaString(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func decodeMeta(raw json.RawMessage) map[string]any {
	m := map[string]any{}
	_ = json.Unmarshal(raw, &m)
	return m
}

func (h *ObjectGraphHandler) exportGraphEvents(ctx context.Context, og *ObjectGraphStore, req GraphEventsRequest) (GraphEventsResponse, error) {
	owner, computer := req.OwnerID, req.ComputerID
	now := time.Now().UTC()
	res := GraphEventsResponse{Events: make([]GraphEventResult, len(req.Events)), Memberships: make([]GraphMembershipResult, len(req.Memberships))}

	// One chunked read of every capture and every event object the request
	// names. Foreign ids are never read: their owner is in the id.
	want := map[string]bool{}
	addOwn := func(id string) {
		if id != "" && runeLen(id) <= graphMaxIDRunes*4 {
			if _, o, ok := idOwner(id); ok && o == owner {
				want[id] = true
			}
		}
	}
	for _, e := range req.Events {
		addOwn(e.OpenedBy)
		if id, err := graphEventObjectID(owner, e.EventID); err == nil && e.EventID != "" {
			want[id] = true
		}
	}
	for _, m := range req.Memberships {
		addOwn(m.CaptureID)
		if id, err := graphEventObjectID(owner, m.EventID); err == nil && m.EventID != "" {
			want[id] = true
		}
		if id, err := graphClaimObjectID(owner, m.CaptureID); err == nil && m.CaptureID != "" {
			want[id] = true
		}
	}
	ids := make([]string, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	objs, err := og.GetObjects(ctx, ids)
	if err != nil {
		return res, err
	}

	// Events first.
	for i, e := range req.Events {
		res.Events[i] = GraphEventResult{EventID: e.EventID}
		out, err := h.exportOneEvent(ctx, og, owner, computer, e, objs, now)
		if err != nil {
			return res, err
		}
		res.Events[i].Outcome = out
	}

	// Then memberships.
	for i, m := range req.Memberships {
		res.Memberships[i] = GraphMembershipResult{CaptureID: m.CaptureID}
		out, existing, err := h.exportOneMembership(ctx, og, owner, computer, m, objs, now)
		if err != nil {
			return res, err
		}
		res.Memberships[i].Outcome, res.Memberships[i].ExistingEventID = out, existing
	}
	return res, nil
}

// ownCapture reads a capture the caller names: its object must be the owner's
// and the computer's own. ok is false with a refusal outcome; an absent object
// is "pending".
func ownCapture(objs map[string]objectgraph.Object, owner, computer, id string) (objectgraph.Object, string) {
	if kind, o, ok := idOwner(id); !ok || o != owner || kind != objectgraph.WebCaptureObjectKind {
		return objectgraph.Object{}, "foreign"
	}
	obj, ok := objs[id]
	if !ok {
		return objectgraph.Object{}, "pending"
	}
	if obj.OwnerID != owner || obj.ComputerID != computer {
		return objectgraph.Object{}, "foreign"
	}
	return obj, ""
}

func (h *ObjectGraphHandler) exportOneEvent(ctx context.Context, og *ObjectGraphStore, owner, computer string, e GraphEventExport, objs map[string]objectgraph.Object, now time.Time) (string, error) {
	if e.EventID == "" || e.OpenedBy == "" {
		return "refused:bad_event_id", nil
	}
	if runeLen(e.EventID) > graphMaxIDRunes || runeLen(e.OpenedBy) > graphMaxIDRunes*4 {
		return "refused:too_long", nil
	}
	firstSeen, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(e.FirstSeen))
	if err != nil {
		return "refused:bad_time", nil
	}
	// The host recomputes the id: a guest cannot name an event it did not mint.
	if e.EventID != eventid.ID(computer, e.OpenedBy) {
		return "refused:bad_event_id", nil
	}
	objID, err := graphEventObjectID(owner, e.EventID)
	if err != nil {
		return "refused:bad_event_id", nil
	}
	if existing, ok := objs[objID]; ok {
		return graphSameEvent(existing, e, computer), nil
	}
	opener, why := ownCapture(objs, owner, computer, e.OpenedBy)
	switch why {
	case "pending":
		return "pending", nil
	case "foreign":
		return "refused:bad_event_id", nil
	}
	if !graphCaptureEligible(opener) {
		return "refused:bad_event_id", nil
	}
	if firstSeen.After(now.Add(graphClockSkew)) {
		return "pending", nil
	}
	var cm objectgraph.WebCaptureMetadata
	_ = json.Unmarshal(opener.Metadata, &cm)
	meta, err := objectgraph.NormalizeMetadata(map[string]any{
		"event_id":    e.EventID,
		"opened_by":   e.OpenedBy,
		"headline":    clipRunes(strings.TrimSpace(cm.Title), graphHeadlineRunes),
		"first_seen":  firstSeen.UTC().Format(time.RFC3339Nano),
		"recorded_at": now.Format(time.RFC3339Nano),
		"computer_id": computer,
	})
	if err != nil {
		return "", err
	}
	obj := objectgraph.Object{CanonicalID: objID, ObjectKind: ogKindEventProjection, OwnerID: owner,
		ContentHash: objectgraph.ContentHash(ogKindEventProjection, nil, meta), Metadata: meta, CreatedAt: now, UpdatedAt: now}
	inserted, err := og.InsertObjectIfAbsent(ctx, obj)
	if err != nil {
		return "", err
	}
	if inserted {
		objs[objID] = obj
		return "written", nil
	}
	// A concurrent exporter wrote it first: read what is there.
	got, err := og.GetObject(ctx, objID)
	if err != nil {
		return "", err
	}
	objs[objID] = got
	return graphSameEvent(got, e, computer), nil
}

// graphSameEvent compares an event row that exists with the item. Through the
// route "refused:opener_changed" cannot happen: another opener fails the id
// formula first, and the minting computer is in the formula too. The check
// keeps the guarantee on the stored row (opener and minter written once, never
// rewritten) against a row made another way; a test reaches it by hand. It
// compares: the stored
// opener and minting computer are written once and never rewritten, so an item
// that disagrees with them is refused and the row is left as it is.
func graphSameEvent(existing objectgraph.Object, e GraphEventExport, computer string) string {
	m := decodeMeta(existing.Metadata)
	if existing.ObjectKind != ogKindEventProjection || metaString(m, "opened_by") != e.OpenedBy || metaString(m, "computer_id") != computer {
		return "refused:opener_changed"
	}
	return "existing"
}

func (h *ObjectGraphHandler) exportOneMembership(ctx context.Context, og *ObjectGraphStore, owner, computer string, m GraphMembershipExport, objs map[string]objectgraph.Object, now time.Time) (outcome, existingEvent string, err error) {
	if m.CaptureID == "" || m.EventID == "" {
		return "refused:bad_event_id", "", nil
	}
	if runeLen(m.CaptureID) > graphMaxIDRunes*4 || runeLen(m.EventID) > graphMaxIDRunes || runeLen(m.DecisionID) > graphMaxIDRunes || runeLen(m.ClaimedOrigin) > graphMaxOriginRunes {
		return "refused:too_long", "", nil
	}
	if strings.TrimSpace(m.DecisionID) == "" {
		return "refused:bad_decision", "", nil
	}
	if !(m.P >= graphJoinMinP && m.P <= 1) {
		return "refused:bad_p", "", nil
	}
	capture, why := ownCapture(objs, owner, computer, m.CaptureID)
	switch why {
	case "pending":
		return "pending", "", nil
	case "foreign":
		return "refused:not_callers_capture", "", nil
	}
	if !graphCaptureEligible(capture) {
		return "ineligible", "", nil
	}
	evObjID, berr := graphEventObjectID(owner, m.EventID)
	target, ok := objs[evObjID]
	if berr != nil || !ok || target.ObjectKind != ogKindEventProjection || target.OwnerID != owner || target.Tombstone {
		return "unknown_event", "", nil
	}
	claimID, err := graphClaimObjectID(owner, m.CaptureID)
	if err != nil {
		return "refused:bad_event_id", "", nil
	}
	meta, err := objectgraph.NormalizeMetadata(map[string]any{
		"capture_id":      m.CaptureID,
		"event_id":        m.EventID,
		"event_object_id": evObjID,
		"p":               m.P,
		"basis":           "guest_asserted",
		"decision_id":     m.DecisionID,
		"claimed_origin":  m.ClaimedOrigin,
		"computer_id":     computer,
		"recorded_at":     now.Format(time.RFC3339Nano),
	})
	if err != nil {
		return "", "", err
	}
	claim := objectgraph.Object{CanonicalID: claimID, ObjectKind: ogKindEventClaim, OwnerID: owner,
		ContentHash: objectgraph.ContentHash(ogKindEventClaim, nil, meta), Metadata: meta, CreatedAt: now, UpdatedAt: now}
	inserted, err := og.InsertObjectIfAbsent(ctx, claim)
	if err != nil {
		return "", "", err
	}
	claimEvent, claimEventObj := m.EventID, evObjID
	if !inserted {
		got, err := og.GetObject(ctx, claimID)
		if err != nil {
			return "", "", err
		}
		cm := decodeMeta(got.Metadata)
		claimEvent, claimEventObj = metaString(cm, "event_id"), metaString(cm, "event_object_id")
	}
	// The edge, from the claim's own content (host completion): a different
	// request does not change which event the claim names.
	if werr := h.writeMembershipEdge(ctx, m.CaptureID, claimEventObj); werr != nil {
		log.Printf("corpusd: graph events: edge of %s: %v", m.CaptureID, werr)
		if claimEvent != m.EventID {
			return "conflict", claimEvent, nil
		}
		return "pending", "", nil
	}
	if claimEvent != m.EventID {
		return "conflict", claimEvent, nil
	}
	if inserted {
		return "written", "", nil
	}
	return "existing", "", nil
}

// writeMembershipEdge upserts the in_event edge from a capture to a graph
// event: no metadata, so a retry is the same edge id.
func (h *ObjectGraphHandler) writeMembershipEdge(ctx context.Context, captureID, eventObjID string) error {
	if err := graphHook("edge_write"); err != nil {
		return err
	}
	_, err := h.service.PutEdge(ctx, captureID, eventObjID, edgeInEvent, nil)
	return err
}

// HandleGraphEventsRead handles POST /internal/platform/graph-events/read.
func (h *ObjectGraphHandler) HandleGraphEventsRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	var req GraphEventsReadRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, graphBodyMax*8)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	req.OwnerID, req.ComputerID = strings.TrimSpace(req.OwnerID), strings.TrimSpace(req.ComputerID)
	if req.OwnerID == "" || req.ComputerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id and computer_id are required"})
		return
	}
	if err := h.requireInternalOrBoundGuest(r, req.OwnerID, req.ComputerID, false); err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	// A repeated id is one id: dedupe before the limit counts them.
	req.CaptureIDs, req.EventIDs = uniqueIDs(req.CaptureIDs), uniqueIDs(req.EventIDs)
	if len(req.CaptureIDs)+len(req.EventIDs) > graphMaxReadIDs {
		writeJSON(w, http.StatusBadRequest, apiError{Error: fmt.Sprintf("at most %d ids a request", graphMaxReadIDs)})
		return
	}
	og := h.graphEventStore()
	if og == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "graph events unavailable"})
		return
	}
	res, err := h.readGraphEvents(corpusdWriter(r.Context()), og, req)
	if err != nil {
		log.Printf("corpusd: graph events read for %s: %v", req.ComputerID, err)
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "graph events read failed"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *ObjectGraphHandler) readGraphEvents(ctx context.Context, og *ObjectGraphStore, req GraphEventsReadRequest) (GraphEventsReadResponse, error) {
	owner, computer := req.OwnerID, req.ComputerID
	var res GraphEventsReadResponse

	// Captures: a foreign, another computer's or a missing id is "absent".
	want := map[string]bool{}
	claimOf := map[string]string{}
	for _, id := range req.CaptureIDs {
		if kind, o, ok := idOwner(id); ok && o == owner && kind == objectgraph.WebCaptureObjectKind {
			want[id] = true
			if cid, err := graphClaimObjectID(owner, id); err == nil {
				claimOf[id] = cid
				want[cid] = true
			}
		}
	}
	evObjOf := map[string]string{}
	for _, id := range req.EventIDs {
		if oid, err := graphEventObjectID(owner, id); err == nil {
			evObjOf[id] = oid
			want[oid] = true
		}
	}
	ids := make([]string, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	objs, err := og.GetObjects(ctx, ids)
	if err != nil {
		return res, err
	}
	var owned []string
	for _, id := range req.CaptureIDs {
		if c, ok := objs[id]; ok && c.OwnerID == owner && c.ComputerID == computer && c.ObjectKind == objectgraph.WebCaptureObjectKind {
			owned = append(owned, id)
		}
	}
	edges, err := og.ListEdgesFromAnyChecked(ctx, owned, edgeInEvent)
	if err != nil {
		return res, err
	}
	hasEdge := map[string]bool{}
	for _, e := range edges {
		hasEdge[e.FromID+"\x00"+e.ToID] = true
	}
	for _, id := range req.CaptureIDs {
		st := GraphCaptureState{CaptureID: id, State: "absent"}
		if c, ok := objs[id]; ok && c.OwnerID == owner && c.ComputerID == computer && c.ObjectKind == objectgraph.WebCaptureObjectKind {
			st.State = "incomplete"
			if claim, ok := objs[claimOf[id]]; ok && claim.ObjectKind == ogKindEventClaim && claim.OwnerID == owner {
				target := metaString(decodeMeta(claim.Metadata), "event_object_id")
				if hasEdge[id+"\x00"+target] {
					st.State = "complete"
				} else if target != "" {
					// Host completion: the claim is there and its edge is not.
					if werr := h.writeMembershipEdge(ctx, id, target); werr == nil {
						st.State = "complete"
					}
				}
			}
		}
		res.Captures = append(res.Captures, st)
	}

	// Events: the object id is derived from the body's owner.
	var found []string
	for _, id := range req.EventIDs {
		if o, ok := objs[evObjOf[id]]; ok && o.ObjectKind == ogKindEventProjection && o.OwnerID == owner && !o.Tombstone {
			found = append(found, o.CanonicalID)
		}
	}
	members, err := og.eventMembers(ctx, found)
	if err != nil {
		return res, err
	}
	for _, id := range req.EventIDs {
		st := GraphEventState{EventID: id, State: "unknown"}
		if o, ok := objs[evObjOf[id]]; ok && o.ObjectKind == ogKindEventProjection && o.OwnerID == owner && !o.Tombstone {
			st.State, st.Members, st.Corroboration = "found", members[o.CanonicalID].count, graphCorroborationUnavailable
		}
		res.Events = append(res.Events, st)
	}
	if req.Stats {
		st, err := og.graphStats(ctx, owner)
		if err != nil {
			return res, err
		}
		res.Stats = &st
	}
	return res, nil
}

// ---- owner-scope neighbours ------------------------------------------------

// attachGraphEvents gives each neighbour its graph event, by edge, and bounds
// the whole answer: asked ids in request order until the answer would pass
// graphNeighboursMaxBytes or graphNeighboursMaxEvents; the rest are listed in
// IncompleteIDs, which the guest reads as unknown, never as no neighbours.
func (h *ObjectGraphHandler) attachGraphEvents(ctx context.Context, owner string, asked []string, res *CaptureNeighboursResponse) error {
	res.Scope = "owner"
	if len(res.Neighbours) == 0 {
		return nil
	}
	og := h.graphEventStore()
	if og == nil {
		return errors.New("graph events unavailable")
	}
	// Asked ids are resolved in groups, in request order, and the reads stop at
	// the cut: a request that the caps will cut at its first ids costs the
	// reads of those ids, not of every candidate it named (5,000 ids at limit
	// 50 would be 250,000).
	group := graphNeighboursGroup
	if group <= 0 {
		group = 100
	}
	eventOf := map[string]string{}            // neighbour capture id -> event object id
	fetchedNeighbour := map[string]bool{}     //
	summary := map[string]GraphEventSummary{} // by event object id, valid events only
	fetchedEvent := map[string]bool{}
	resolve := func(ids []string) error {
		var fresh []string
		for _, id := range ids {
			for _, n := range res.Neighbours[id] {
				if !fetchedNeighbour[n.CaptureID] {
					fetchedNeighbour[n.CaptureID] = true
					fresh = append(fresh, n.CaptureID)
				}
			}
		}
		edges, err := og.ListEdgesFromAnyChecked(ctx, fresh, edgeInEvent)
		if err != nil {
			return err
		}
		var evIDs []string
		for _, e := range edges {
			if _, dup := eventOf[e.FromID]; dup {
				continue
			}
			eventOf[e.FromID] = e.ToID
			if !fetchedEvent[e.ToID] {
				fetchedEvent[e.ToID] = true
				evIDs = append(evIDs, e.ToID)
			}
		}
		evObjs, err := og.GetObjects(ctx, evIDs)
		if err != nil {
			return err
		}
		var valid []string
		for _, id := range evIDs {
			// An edge can name any object: only this owner's live events count.
			if o, ok := evObjs[id]; ok && o.ObjectKind == ogKindEventProjection && o.OwnerID == owner && !o.Tombstone {
				valid = append(valid, id)
			}
		}
		members, err := og.eventMembers(ctx, valid)
		if err != nil {
			return err
		}
		for _, id := range valid {
			m := decodeMeta(evObjs[id].Metadata)
			s := GraphEventSummary{EventID: metaString(m, "event_id"), Headline: metaString(m, "headline"), FirstSeen: metaString(m, "first_seen"), Members: members[id].count}
			if t := members[id].last; !t.IsZero() {
				s.LastSeen = t.UTC().Format(time.RFC3339Nano)
			}
			summary[id] = s
		}
		return nil
	}

	out := map[string][]CaptureNeighbour{}
	events := map[string]GraphEventSummary{}
	bytesUsed := 0
	cut := false
	for start := 0; start < len(asked); start += group {
		chunk := asked[start:min(start+group, len(asked))]
		if cut {
			for _, id := range chunk {
				if _, ok := res.Neighbours[id]; ok {
					res.IncompleteIDs = append(res.IncompleteIDs, id)
				}
			}
			continue
		}
		if err := resolve(chunk); err != nil {
			return err
		}
		for _, id := range chunk {
			list, ok := res.Neighbours[id]
			if !ok {
				continue
			}
			if cut {
				res.IncompleteIDs = append(res.IncompleteIDs, id)
				continue
			}
			next := make([]CaptureNeighbour, len(list))
			copy(next, list)
			newEvents := map[string]GraphEventSummary{}
			for i := range next {
				if oid, ok := eventOf[next[i].CaptureID]; ok {
					if s, ok := summary[oid]; ok {
						next[i].EventID = s.EventID
						if _, have := events[s.EventID]; !have {
							newEvents[s.EventID] = s
						}
					}
				}
			}
			size := 0
			if raw, err := json.Marshal(next); err == nil {
				size += len(raw) + len(id) + 8
			}
			for _, s := range newEvents {
				if raw, err := json.Marshal(s); err == nil {
					size += len(raw) + len(s.EventID) + 8
				}
			}
			if len(events)+len(newEvents) > graphNeighboursMaxEvents || bytesUsed+size > graphNeighboursMaxBytes {
				cut = true
				res.IncompleteIDs = append(res.IncompleteIDs, id)
				continue
			}
			bytesUsed += size
			out[id] = next
			for k, s := range newEvents {
				events[k] = s
			}
		}
	}
	res.Neighbours = out
	if len(events) > 0 {
		res.GraphEvents = events
	}
	return nil
}

// ---- purge -----------------------------------------------------------------

// purgeGraphEvents removes an owner's graph event rows. Its limits, all of
// them: edges are found from the claims only, so an edge whose claim is gone is
// not removed by a re-run; an export that arrives after the claim list is made
// is not seen (its claim, edge and event can remain); it is safe only while the
// owner's computers are stopped, which the account-delete flow does at the
// request (design section 8, F82 pins the race). The rows go in this order: in this order, so that
// a crash at any point leaves the claims listable and a rerun completes:
// (1) list the owner's claims in pages, (2) delete the in_event edges leaving
// the claims' captures, (3) delete the claims, (4) delete the events LAST.
// Edges are found from the claims only. A step that fails stops the purge
// there; a later step never runs ahead of an earlier one.
func (s *Service) purgeGraphEvents(ctx context.Context, og *ObjectGraphStore, owner string, c *AccountPurgeCounts) error {
	step := func(n int) error {
		if graphPurgeStepHook != nil {
			return graphPurgeStepHook(n)
		}
		return nil
	}
	page := graphPurgePage
	if page <= 0 {
		page = 500
	}
	var claimIDs, captureIDs []string
	for after := ""; ; {
		objs, err := og.ListObjectsByKindPage(ctx, ogKindEventClaim, owner, after, page)
		if err != nil {
			return fmt.Errorf("graph event claims: %w", err)
		}
		for _, o := range objs {
			claimIDs = append(claimIDs, o.CanonicalID)
			if cid := metaString(decodeMeta(o.Metadata), "capture_id"); cid != "" {
				if _, own, ok := idOwner(cid); ok && own == owner {
					captureIDs = append(captureIDs, cid)
				}
			}
		}
		if len(objs) < page {
			break
		}
		after = objs[len(objs)-1].CanonicalID
	}
	if err := step(1); err != nil {
		return err
	}
	if len(captureIDs) > 0 {
		n, err := og.DeleteEdgesFrom(ctx, owner, captureIDs, []objectgraph.EdgeKind{edgeInEvent})
		c.GraphEdgesDeleted += n
		if err != nil {
			return fmt.Errorf("graph event edges: %w", err)
		}
	}
	if err := step(2); err != nil {
		return err
	}
	for _, id := range claimIDs {
		if err := og.DeleteObject(ctx, id); err != nil {
			return fmt.Errorf("graph event claim %s: %w", id, err)
		}
		c.GraphClaimsDeleted++
	}
	if err := step(3); err != nil {
		return err
	}
	var after string
	for {
		objs, err := og.ListObjectsByKindPage(ctx, ogKindEventProjection, owner, after, page)
		if err != nil {
			return fmt.Errorf("graph events: %w", err)
		}
		for _, o := range objs {
			after = o.CanonicalID
			if strings.HasPrefix(after, eventProjectionPrefix) {
				continue
			}
			if err := og.DeleteObject(ctx, o.CanonicalID); err != nil {
				return fmt.Errorf("graph event %s: %w", o.CanonicalID, err)
			}
			c.GraphEventsDeleted++
		}
		if len(objs) < page {
			break
		}
	}
	return step(4)
}
