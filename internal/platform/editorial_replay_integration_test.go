package platform

// Editorial replay against the real production Autopaper publication path.
//
// Fixture: a disposable production-schema PostgreSQL store (control + graph,
// cloned templates from openTestPlatformStore) is mutated only through real
// PublishTexture / MergeDuplicatePublication calls. Production projection
// events are built as real computerevent.ProjectionBatch values containing the
// actual objectgraph.Object and objectgraph.Edge rows written by the service,
// with fixed fixture timestamps. The editorial projection is then replayed
// incrementally, out of order, and compared at an explicit fixed head and clock
// with:
//   1. the real production front list + frontrank.RankScored path
//      (routes, selection/exclusion, scores, revision identity);
//   2. a full reconstruction of the same event log;
//   3. a fresh rebuild of the projection from the same event log;
//   4. the same witness read from an isolated migrated copy and after exact
//      rollback to the sealed original bytes.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/editorial"
	"github.com/yusefmosiah/go-choir/internal/frontrank"
	"github.com/yusefmosiah/go-choir/internal/isolatedmigration"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

type erFixture struct {
	t           *testing.T
	ctx         context.Context
	store       *Store
	svc         *Service
	root        string
	base        time.Time
	epoch       string
	seq         uint64
	events      []editorial.Event
	prevObjects map[string]string
	prevEdges   map[string]string
}

func newEditorialReplayFixture(t *testing.T) *erFixture {
	t.Helper()
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	return &erFixture{
		t: t, ctx: context.Background(), store: store, svc: svc, root: root,
		base: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC), epoch: "computer-paper:reducer-7",
		prevObjects: map[string]string{}, prevEdges: map[string]string{},
	}
}

func (f *erFixture) pinPublicationTimes(owner, doc string, at time.Time) {
	f.t.Helper()
	ident, err := publicationIdentityFor(owner, doc)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET updated_at=$1,
		metadata=jsonb_set(metadata::jsonb, '{front_updated_at}', to_jsonb($2::text))::text
		WHERE canonical_id=$3`, at, at.UTC().Format(time.RFC3339Nano), ident.CanonicalID); err != nil {
		f.t.Fatalf("pin publication %s times: %v", doc, err)
	}
}

func (f *erFixture) pinVersionTime(owner, versionID string, at time.Time) {
	f.t.Helper()
	cid, err := publicationVersionCanonicalID(owner, versionID)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET metadata=jsonb_set(metadata::jsonb, '{published_at}', to_jsonb($2::text))::text
		WHERE canonical_id=$1`, cid, at.UTC().Format(time.RFC3339Nano)); err != nil {
		f.t.Fatalf("pin version %s time: %v", versionID, err)
	}
}

func (f *erFixture) publish(req PublishTextureRequest, at time.Time) *PublishTextureResponse {
	f.t.Helper()
	res, err := f.svc.PublishTexture(f.ctx, req)
	if err != nil {
		f.t.Fatalf("PublishTexture %s %s: %v", req.OwnerID, req.SourceDocID, err)
	}
	f.pinPublicationTimes(req.OwnerID, req.SourceDocID, at)
	f.pinVersionTime(req.OwnerID, res.PublicationVersionID, at)
	f.recordProjectionEvent(at)
	return res
}

func (f *erFixture) recordProjectionEvent(at time.Time, extra ...objectgraph.Object) {
	f.t.Helper()
	var ops []computerevent.ProjectionOp
	ids, err := func() ([]string, error) {
		rows, err := f.store.corpus().QueryContext(f.ctx, `SELECT canonical_id FROM og_objects
			WHERE object_kind IN ('choir.publication','choir.publication_version','choir.artifact_manifest')
			ORDER BY canonical_id`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		return ids, rows.Err()
	}()
	if err != nil {
		f.t.Fatal(err)
	}
	objs, err := f.svc.ogStore().GetObjects(f.ctx, ids)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, id := range ids {
		obj := objs[id]
		raw, err := json.Marshal(obj)
		if err != nil {
			f.t.Fatal(err)
		}
		key := "obj:" + id
		if f.prevObjects[key] == string(raw) {
			continue
		}
		f.prevObjects[key] = string(raw)
		ops = append(ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: id, Body: raw})
	}
	edgeRows, err := f.store.corpus().QueryContext(f.ctx, `SELECT edge_id, from_id, to_id, kind, metadata, created_at, tombstone
		FROM og_edges WHERE kind IN ('has_version','has_manifest') ORDER BY edge_id`)
	if err != nil {
		f.t.Fatal(err)
	}
	var edges []objectgraph.Edge
	for edgeRows.Next() {
		var e objectgraph.Edge
		var kind, meta string
		if err := edgeRows.Scan(&e.EdgeID, &e.FromID, &e.ToID, &kind, &meta, &e.CreatedAt, &e.Tombstone); err != nil {
			edgeRows.Close()
			f.t.Fatal(err)
		}
		e.Kind = objectgraph.EdgeKind(kind)
		e.Metadata = json.RawMessage(meta)
		edges = append(edges, e)
	}
	if err := edgeRows.Err(); err != nil {
		edgeRows.Close()
		f.t.Fatal(err)
	}
	edgeRows.Close()
	for _, edge := range edges {
		raw, err := json.Marshal(edge)
		if err != nil {
			f.t.Fatal(err)
		}
		key := "edge:" + edge.EdgeID
		if f.prevEdges[key] == string(raw) {
			continue
		}
		f.prevEdges[key] = string(raw)
		ops = append(ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObjectEdge, CanonicalID: edge.EdgeID, Body: raw})
	}
	for _, obj := range extra {
		raw, err := json.Marshal(obj)
		if err != nil {
			f.t.Fatal(err)
		}
		key := "obj:" + obj.CanonicalID
		if f.prevObjects[key] == string(raw) {
			continue
		}
		f.prevObjects[key] = string(raw)
		ops = append(ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: raw})
	}
	if len(ops) == 0 {
		return
	}
	f.seq++
	eventID := fmt.Sprintf("integration-projection-%03d", f.seq)
	batch := computerevent.ProjectionBatch{
		Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
		ComputerID: "computer-paper", EventID: eventID, Ops: ops,
	}
	ev, err := editorial.NewEvent(f.seq, eventID, "", at, batch)
	if err != nil {
		f.t.Fatalf("build projection event %d: %v", f.seq, err)
	}
	f.events = append(f.events, ev)
}

func (f *erFixture) wmForecastObject(docID, revisionID string, horizonHours int, probability float64, createdAt time.Time) objectgraph.Object {
	f.t.Helper()
	horizon := createdAt.Add(time.Duration(horizonHours) * time.Hour)
	grace := 15 * time.Minute
	ev := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             fmt.Sprintf("wm:prominence:%s:%s:%dh", docID, revisionID, horizonHours),
			AuthorEntityID: "desk:texture:" + docID, Stroke: worldmachine.StrokeForecast, Tense: worldmachine.TenseForecast,
			CreatedAt: createdAt, Horizon: horizon, GraceBuffer: grace,
			TopicTags: []string{"prominence", "doc:" + docID, fmt.Sprintf("horizon:%dh", horizonHours), "tense:forecast", "prominence_value:declared"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
			Probability: probability, Horizon: horizon, GraceBuffer: grace,
			TargetKind: worldmachine.ProminenceTargetKind, Summary: "integration forecast",
		}},
	}
	body, err := json.Marshal(ev)
	if err != nil {
		f.t.Fatal(err)
	}
	return objectgraph.Object{
		CanonicalID: "obj:choir.wm_event:paper-owner:" + ev.Envelope.ID, ObjectKind: "choir.wm_event",
		OwnerID: "paper-owner", ComputerID: "computer-paper",
		ContentHash: shaHex(body), Body: body, Metadata: mustJSONRaw(map[string]any{"wm_id": ev.Envelope.ID}),
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}
}

func (f *erFixture) wmSettlementObject(forecastID string, verdict worldmachine.SettlementVerdict, settledAt time.Time) objectgraph.Object {
	f.t.Helper()
	st := worldmachine.HorizonSettlement{
		ForecastEventID: forecastID, Horizon: settledAt.Add(-time.Hour), GraceBuffer: 15 * time.Minute,
		SettledAt: settledAt, Verdict: verdict,
	}
	body, err := json.Marshal(st)
	if err != nil {
		f.t.Fatal(err)
	}
	return objectgraph.Object{
		CanonicalID: "obj:choir.wm_settlement:paper-owner:" + forecastID, ObjectKind: "choir.wm_settlement",
		OwnerID: "paper-owner", ComputerID: "computer-paper",
		ContentHash: shaHex(body), Body: body, Metadata: mustJSONRaw(map[string]any{"wm_id": forecastID, "verdict": string(verdict)}),
		CreatedAt: settledAt, UpdatedAt: settledAt,
	}
}

func shaHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestEditorialReplayMatchesProductionFrontPathAndIsolatedMigration(t *testing.T) {
	f := newEditorialReplayFixture(t)
	base := f.base
	bodyCanal := json.RawMessage(`{"schema":"choir.texture_doc.v1","doc":{"type":"doc","attrs":{"id":"doc-canal"},"content":[
		{"type":"heading","attrs":{"id":"h1","level":1},"content":[{"type":"text","text":"Canal dredged"}]},
		{"type":"paragraph","attrs":{"id":"p1"},"content":[{"type":"text","text":"Dredging began on the canal early today."}]}]}}`)
	pubA := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-a", SourceRevisionID: "doc-a-rev-1", RevisionNumber: 1,
		Title: "Harbor reopens", Content: "The harbor reopened after storms.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.8),
	}, base.Add(1*time.Second))
	f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-a", SourceRevisionID: "doc-a-rev-2", RevisionNumber: 2,
		Title: "Harbor reopens", Content: "The harbor reopened at dawn after storms and ferries resumed.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0), // explicit zero, present
	}, base.Add(2*time.Second))
	pubB := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-b", SourceRevisionID: "doc-b-rev-1", RevisionNumber: 1,
		Title: "Bridge closes", Content: "The old bridge closed for repairs.", PublishMode: PublishModeAuto,
		// no prominence: absent
	}, base.Add(3*time.Second))
	pubC := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-canal", SourceRevisionID: "doc-canal-rev-1", RevisionNumber: 1,
		Title: "Canal dredged", Content: "", BodyDoc: bodyCanal, PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.9),
	}, base.Add(4*time.Second))
	pubMissing := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-missing-score", SourceRevisionID: "doc-missing-score-rev-1", RevisionNumber: 1,
		Title: "Missing score story", Content: "This story has no prominence score at all.", PublishMode: PublishModeAuto,
		// no prominence: absent, distinct from explicit zero
	}, base.Add(4500*time.Millisecond))
	pubD := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-dup", SourceRevisionID: "doc-dup-rev-1", RevisionNumber: 1,
		Title: "Duplicate quake report", Content: "Duplicate report about the quake.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.7),
	}, base.Add(5*time.Second))
	// Real production merge marks the duplicate state=merged and names the survivor.
	if _, err := f.svc.MergeDuplicatePublication(f.ctx, MergeDuplicateRequest{
		DuplicatePublicationID: pubD.PublicationID, SurvivorPublicationID: pubC.PublicationID,
		Reason: "same event", ActorID: "operator-integration",
	}); err != nil {
		t.Fatalf("merge duplicate: %v", err)
	}
	f.recordProjectionEvent(base.Add(6 * time.Second))

	pubPrivate := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-private", SourceRevisionID: "doc-private-rev-1", RevisionNumber: 1,
		Title: "Private story", Content: "A private story.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.95), AccessPolicy: json.RawMessage(`{"visibility":"private","route":"private"}`),
	}, base.Add(7*time.Second))
	pubOwner := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-owner", SourceRevisionID: "doc-owner-rev-1", RevisionNumber: 1,
		Title: "Owner essay", Content: "A hand published piece.", PublishMode: PublishModeOwner,
	}, base.Add(8*time.Second))
	pubOpinion := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-opinion", SourceRevisionID: "doc-opinion-rev-1", RevisionNumber: 1,
		Title: "Reader view", Content: "An opinion piece.", PublishMode: PublishModeOpinion, AuthorLabel: "writer-abc",
	}, base.Add(9*time.Second))
	pubOther := f.publish(PublishTextureRequest{
		OwnerID: "other-owner", SourceDocID: "doc-other", SourceRevisionID: "doc-other-rev-1", RevisionNumber: 1,
		Title: "Other owner story", Content: "Another owner's story.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.6),
	}, base.Add(10*time.Second))
	// Withdraw B by changing the production publication state as existing
	// withdrawal paths do; the projection event carries the changed object.
	identB, err := publicationIdentityFor("paper-owner", "doc-b")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET metadata=jsonb_set(metadata::jsonb, '{state}', '"withdrawn"')::text WHERE canonical_id=$1`, identB.CanonicalID); err != nil {
		t.Fatalf("withdraw story B: %v", err)
	}
	f.recordProjectionEvent(base.Add(11 * time.Second))

	// Actual world-machine projection objects for a forecast and its later
	// settlement at an explicit clock boundary.
	fcAt := base.Add(12 * time.Second)
	fcObj := f.wmForecastObject("doc-a", "doc-a-rev-2", 1, 0.4, fcAt)
	settledAt := base.Add(2*time.Hour + time.Minute)
	f.recordProjectionEvent(fcAt, fcObj)
	settled := f.wmSettlementObject("wm:prominence:doc-a:doc-a-rev-2:1h", worldmachine.VerdictMet, settledAt)
	f.recordProjectionEvent(settledAt, settled)

	// --- Production front path: real ListFrontStories + frontrank.RankScored. ---
	f.svc.SetAutopaperOwners([]string{"paper-owner"})
	page, err := f.svc.ListFrontStories(f.ctx, 100, "")
	if err != nil {
		t.Fatalf("production ListFrontStories: %v", err)
	}
	prodRows := make([]frontrank.Row, len(page.Stories))
	for i, st := range page.Stories {
		prodRows[i] = frontRowOf(st)
	}
	prodScored := frontrank.RankScored(prodRows)
	type prodExpect struct {
		story  FrontStory
		scored frontrank.Scored
	}
	prodByID := map[string]prodExpect{}
	for i, sc := range prodScored {
		// Find the FrontStory with this publication id (rows and stories align
		// before ranking; map by publication id).
		for _, st := range page.Stories {
			if st.PublicationID == sc.Row.PublicationID {
				prodByID[st.PublicationID] = prodExpect{story: st, scored: sc}
				break
			}
		}
		_ = i
	}
	if len(prodByID) != 3 {
		t.Fatalf("production front included %d stories (%v), want 3 (A, C, missing-score; other owner excluded by allowlist)", len(prodByID), prodScored)
	}

	// --- Editorial incremental replay with out-of-order delivery. ---
	projPath := filepath.Join(t.TempDir(), "editorial.db")
	proj, err := editorial.Open(projPath)
	if err != nil {
		t.Fatal(err)
	}
	// Deliver the A v2 event (seq 2) before the A v1 event (seq 1) to prove a
	// delayed older revision cannot replace newer state or break parity.
	if len(f.events) < 11 {
		t.Fatalf("too few projection events: %d", len(f.events))
	}
	first := f.events[1] // A v2
	rest := append([]editorial.Event{f.events[0]}, f.events[2:]...)
	cur1, err := proj.ApplyWithExpectation(f.ctx, f.epoch, nil, []editorial.Event{first})
	if err != nil {
		t.Fatalf("apply delayed-revision seed: %v", err)
	}
	cur2, err := proj.ApplyWithExpectation(f.ctx, f.epoch, cur1.Expectation(), rest)
	if err != nil {
		t.Fatalf("apply remaining projection events: %v", err)
	}
	// Stale cursor and epoch refusal on the real event stream.
	if _, err := proj.ApplyWithExpectation(f.ctx, f.epoch, cur1.Expectation(), []editorial.Event{f.events[0]}); !errors.Is(err, editorial.ErrStaleCursor) {
		t.Fatalf("stale cursor on integration stream = %v", err)
	}
	if _, err := proj.ApplyWithExpectation(f.ctx, "computer-paper:reducer-8", cur2.Expectation(), []editorial.Event{f.events[0]}); !errors.Is(err, editorial.ErrEpochMismatch) {
		t.Fatalf("epoch mismatch on integration stream = %v", err)
	}
	clock := base.Add(3 * time.Hour) // after settlement and forecast horizon at explicit clock
	opts := editorial.WitnessOptions{
		Head: cur2.HeadSequence, HeadDigest: cur2.HeadDigest, Epoch: f.epoch, Clock: clock,
		Calibration: "cal-1", Eligibility: "news", AutopaperOwners: []string{"paper-owner"},
	}
	w, err := proj.Witness(f.ctx, opts)
	if err != nil {
		t.Fatalf("editorial witness: %v", err)
	}
	// --- Compare real ordered routes, selection, scores and revision identity. ---
	if len(w.Stories) != len(prodScored) {
		t.Fatalf("editorial included %d stories, production %d\neditorial=%+v\nproduction=%+v", len(w.Stories), len(prodScored), w.Stories, prodScored)
	}
	for i, sc := range prodScored {
		ws := w.Stories[i]
		pe, ok := prodByID[sc.Row.PublicationID]
		if !ok {
			t.Fatalf("production row %d has no matching FrontStory: %+v", i, sc.Row)
		}
		st := pe.story
		if ws.Rank != i+1 || ws.PublicationID != sc.Row.PublicationID {
			t.Fatalf("rank %d mismatch: editorial=%s production=%s", i+1, ws.PublicationID, sc.Row.PublicationID)
		}
		if ws.Title != st.Title || ws.Route.Bare != st.Route.Bare || ws.Route.Permalink != st.Route.Permalink {
			t.Fatalf("row %s title/route mismatch: editorial title=%q route=%+v production title=%q route=%+v", ws.PublicationID, ws.Title, ws.Route, st.Title, st.Route)
		}
		if ws.LatestRevision != st.LatestRevision || ws.VersionCount != st.VersionCount || !ws.UpdatedAt.Equal(st.UpdatedAt) {
			t.Fatalf("row %s revision/version/updated mismatch: editorial rev=%d ver=%d at=%s production rev=%d ver=%d at=%s",
				ws.PublicationID, ws.LatestRevision, ws.VersionCount, ws.UpdatedAt, st.LatestRevision, st.VersionCount, st.UpdatedAt)
		}
		wantRevCID := st.latestVersionID
		wantVerID := publicationVersionID(st.PublicationID, st.LatestRevision)
		if ws.RevisionCanonicalID != wantRevCID || ws.RevisionID != wantVerID {
			t.Fatalf("row %s revision identity: editorial cid=%s id=%s production cid=%s id=%s", ws.PublicationID, ws.RevisionCanonicalID, ws.RevisionID, wantRevCID, wantVerID)
		}
		if !floatPtrEqual(ws.Prominence, st.Prominence) || ws.ProminencePresent != (st.Prominence != nil) {
			t.Fatalf("row %s prominence presence/value mismatch: editorial=%v/%v production=%v", ws.PublicationID, ws.ProminencePresent, showFloat(ws.Prominence), showFloat(st.Prominence))
		}
		if ws.Promo != st.Promo || ws.Section != st.Section || !reflect.DeepEqual(ws.Sections, st.Sections) || ws.SectionFallback != st.SectionFallback {
			t.Fatalf("row %s promo/section mismatch: editorial=%+v production=%+v", ws.PublicationID, ws, st)
		}
		if !intPtrEqual(ws.SourceCount, st.SourceCount) || !intPtrEqual(ws.Words, st.Words) {
			t.Fatalf("row %s depth mismatch: editorial sources=%v words=%v production sources=%v words=%v", ws.PublicationID, ws.SourceCount, ws.Words, st.SourceCount, st.Words)
		}
		if math.Float64bits(ws.Score) != math.Float64bits(sc.Score) || ws.ScoreKnown != sc.Known || ws.Demoted != sc.Demoted || ws.ByProminence != sc.ByProminence {
			t.Fatalf("row %s score/rank basis mismatch: editorial score=%v known=%v demoted=%v byprom=%v production score=%v known=%v demoted=%v byprom=%v",
				ws.PublicationID, ws.Score, ws.ScoreKnown, ws.Demoted, ws.ByProminence, sc.Score, sc.Known, sc.Demoted, sc.ByProminence)
		}
		if ws.Lead != (i == 0 && sc.Row.CanLead()) || ws.LeadEligible != sc.Row.CanLead() {
			t.Fatalf("row %s lead mismatch: editorial lead=%v eligible=%v production canlead=%v", ws.PublicationID, ws.Lead, ws.LeadEligible, sc.Row.CanLead())
		}
	}
	// Explicit zero vs missing score survives the production path: A latest
	// revision has prominence 0 present; C has 0.9; B was withdrawn. (A is
	// included with explicit zero; B is excluded by withdrawal.)
	foundExplicitZero := false
	foundMissing := false
	for _, ws := range w.Stories {
		if ws.PublicationID == pubA.PublicationID && ws.LatestRevision == 2 {
			if !ws.ProminencePresent || ws.Prominence == nil || *ws.Prominence != 0 {
				t.Fatalf("explicit zero prominence lost: %+v", ws)
			}
			foundExplicitZero = true
		}
		if ws.PublicationID == pubMissing.PublicationID {
			if ws.ProminencePresent || ws.Prominence != nil {
				t.Fatalf("missing prominence collapsed to present: %+v", ws)
			}
			foundMissing = true
		}
	}
	if !foundExplicitZero {
		t.Fatalf("story A v2 not found in witness: %+v", w.Stories)
	}
	if !foundMissing {
		t.Fatalf("missing-score story not found in witness: %+v", w.Stories)
	}
	// Forecast settlement from the real world-machine projection object is
	// visible at the explicit clock and bound to the exact revision.
	foundSettled := false
	for _, ws := range w.Stories {
		if ws.PublicationID == pubA.PublicationID {
			for _, fc := range ws.Forecasts {
				if fc.ForecastID == "wm:prominence:doc-a:doc-a-rev-2:1h" {
					if !fc.Bound || fc.PublicationVersionID != pubA.PublicationID+"-v2" ||
						!fc.Settled || fc.Verdict != string(worldmachine.VerdictMet) || fc.SettledAt == "" {
						t.Fatalf("forecast binding/settlement mismatch: %+v", fc)
					}
					foundSettled = true
				}
			}
		}
	}
	if !foundSettled {
		t.Fatalf("settled forecast missing from witness: %+v", w.Stories)
	}

	// Every known production publication is accounted for exactly once, and
	// every exclusion matches the real production list's absence.
	knownPubIDs := map[string]bool{}
	rows, err := f.store.corpus().QueryContext(f.ctx, `SELECT metadata::jsonb->>'publication_id' FROM og_objects WHERE object_kind='choir.publication'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id sql.NullString
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		if id.String != "" {
			knownPubIDs[id.String] = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()
	accounted := map[string]int{}
	for _, ws := range w.Stories {
		accounted[ws.PublicationID]++
		if _, ok := prodByID[ws.PublicationID]; !ok {
			t.Fatalf("editorial included %s not in production front", ws.PublicationID)
		}
	}
	exclReasons := map[string]string{}
	for _, ex := range w.Exclusions {
		accounted[ex.PublicationID]++
		if _, ok := prodByID[ex.PublicationID]; ok {
			t.Fatalf("editorial excluded %s but production includes it (reason %s)", ex.PublicationID, ex.Reason)
		}
		exclReasons[ex.PublicationID] = ex.Reason
	}
	for id := range knownPubIDs {
		if accounted[id] != 1 {
			t.Fatalf("publication %s accounted %d times (stories+exclusions), want exactly 1; exclusions=%+v", id, accounted[id], w.Exclusions)
		}
	}
	for id, want := range map[string]string{
		pubB.PublicationID:       "state_withdrawn",
		pubD.PublicationID:       "state_merged",
		pubPrivate.PublicationID: "access_policy_not_public",
		pubOwner.PublicationID:   "publish_mode_owner",
		pubOpinion.PublicationID: "publish_mode_opinion",
		pubOther.PublicationID:   "owner_not_allowed",
	} {
		if got := exclReasons[id]; got != want {
			t.Fatalf("exclusion reason for %s = %q, want %q", id, got, want)
		}
	}
	// The private, owner, opinion, other-owner and withdrawn publications must
	// have been excluded by production and editorial alike.
	if len(prodScored) != 3 {
		t.Fatalf("production ranked stories = %+v", prodScored)
	}

	// --- Same witness from full reconstruction and fresh rebuild. ---
	full, err := editorial.FullWitness(f.events, opts)
	if err != nil {
		t.Fatalf("FullWitness: %v", err)
	}
	if !reflect.DeepEqual(full, w) {
		t.Fatalf("full reconstruction witness differs from incremental:\ninc=%+v\nfull=%+v", w, full)
	}
	rebuildPath := filepath.Join(t.TempDir(), "rebuilt.db")
	rebuilt, err := editorial.RebuildWithEpoch(f.ctx, rebuildPath, f.epoch, f.events)
	if err != nil {
		t.Fatalf("RebuildWithEpoch: %v", err)
	}
	rw, err := rebuilt.Witness(f.ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rw, w) {
		t.Fatalf("rebuilt witness differs from incremental")
	}
	if err := rebuilt.Close(); err != nil {
		t.Fatal(err)
	}

	// --- Isolated migration pre/post witness and exact rollback of the
	// sealed editorial projection file. ---
	if err := proj.Close(); err != nil {
		t.Fatal(err)
	}
	sealEditorialFile(t, projPath)
	if err := os.Chmod(projPath, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(projPath, 0o644) })
	sourceSHA, err := fileSHA256Test(projPath)
	if err != nil {
		t.Fatal(err)
	}
	preWitness := witnessFromEditorialFile(t, projPath, opts)
	if !reflect.DeepEqual(preWitness, w) {
		t.Fatalf("sealed file witness differs from live incremental witness")
	}
	ws, err := isolatedmigration.Prepare(projPath, filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatalf("isolated migration Prepare: %v", err)
	}
	if ws.SourceSHA256 != sourceSHA {
		t.Fatalf("workspace source hash mismatch")
	}
	receipt, err := isolatedmigration.Apply(f.ctx, ws, "editorial-rebuild-derived", func(ctx context.Context, workingPath string) error {
		if err := editorial.MigrateRebuildDerived(ctx, workingPath); err != nil {
			return err
		}
		db, err := sql.Open("sqlite", workingPath)
		if err != nil {
			return err
		}
		defer db.Close()
		if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS editorial_migration_proof (version INTEGER NOT NULL)`); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO editorial_migration_proof(version) VALUES (2)`); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
			return err
		}
		_, err = db.ExecContext(ctx, `PRAGMA journal_mode=DELETE`)
		return err
	})
	if err != nil {
		t.Fatalf("isolated migration Apply: %v", err)
	}
	if receipt.Status != "applied" || receipt.AfterFingerprint == receipt.BeforeFingerprint {
		t.Fatalf("isolated migration receipt = %+v", receipt)
	}
	if got, _ := fileSHA256Test(projPath); got != sourceSHA {
		t.Fatalf("sealed source changed during migration")
	}
	postWitness := witnessFromEditorialFile(t, ws.WorkingPath, opts)
	if !reflect.DeepEqual(postWitness, preWitness) {
		t.Fatalf("post-migration witness differs from pre-migration")
	}
	rolled, err := isolatedmigration.Rollback(f.ctx, ws)
	if err != nil {
		t.Fatalf("isolated Rollback: %v", err)
	}
	if rolled.Status != "rolled_back" || rolled.RolledBackSHA256 != sourceSHA || rolled.RolledBackFingerprint != receipt.BeforeFingerprint {
		t.Fatalf("rollback receipt = %+v", rolled)
	}
	if got, _ := fileSHA256Test(ws.WorkingPath); got != sourceSHA {
		t.Fatalf("rolled back working copy hash %s != source %s", got, sourceSHA)
	}
	rolledWitness := witnessFromEditorialFile(t, ws.WorkingPath, opts)
	if !reflect.DeepEqual(rolledWitness, preWitness) {
		t.Fatalf("rolled-back witness differs from pre-migration")
	}
}

func sealEditorialFile(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
}

func witnessFromEditorialFile(t *testing.T, path string, opts editorial.WitnessOptions) editorial.Witness {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "witness-copy.db")
	if err := os.WriteFile(copyPath, raw, 0o640); err != nil {
		t.Fatal(err)
	}
	p, err := editorial.Open(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	w, err := p.Witness(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func fileSHA256Test(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func floatPtrEqual(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func intPtrEqual(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func showFloat(p *float64) string {
	if p == nil {
		return "absent"
	}
	return fmt.Sprintf("%g", *p)
}
