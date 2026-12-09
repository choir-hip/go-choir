package platform

// Review r1 of G1 step 1b (orchestrator fix list). Each test names the
// mutation that turns it red; the guard tests (T1 to T8) were run against
// that mutation and seen failing, the bound tests (L1, L2) fail on the
// unfixed code.
//
//  L1 attachGraphEvents reads for every neighbour before the caps: it must
//     fetch asked ids in request order and stop at the cut.
//     TestOwnerScopeNeighboursStopReadingAtTheCut
//  L2 the read route counts repeated capture ids against its 5,000.
//     TestReadRouteDedupesIdsBeforeTheLimit
//  T1 mutation: drop `o.OwnerID == owner` in attachGraphEvents.
//     TestNeighboursNeverInlineAnotherOwnersEvent
//  T2 mutation: drop `|| target.Tombstone` in exportOneMembership. (Kind and
//     owner of the target are true by construction of its id; the tombstone
//     arm is the one that can be reached.)
//     TestMembershipToATombstonedEventIsUnknown
//  T3 mutation: drop `!graphCaptureEligible(opener)` in exportOneEvent.
//     TestEventWithAPrivateTombstonedOrSupersededOpenerIsRefused
//  T4 mutation: replace `q.computer_id = ?` with a tautology.
//     TestOwnerScopeQueryIdOfAnotherComputerIsExcluded
//  T5 mutation: the purge's page loops stop after the first page.
//     TestPurgePagesPastOnePageOfEventsAndClaims
//  T6 mutation: an export of an existing event rewrites its row.
//     TestReExportOfAnEventLeavesItsRowByteIdentical
//  T7 mutation: the stats count every claim as without a membership.
//     TestClaimWithoutMembershipIsZeroWhenTheEdgeExists
//  T8 mutations: drop the computer_id comparison in graphSameEvent; drop the
//     owner check on a claim's capture id in the purge. Both are kept, and
//     reached with hand-made rows.
//     TestOpenerChangedAlsoRefusesAnotherMintingComputer,
//     TestPurgeNeverTouchesAnotherOwnersEdgeNamedByAPoisonedClaim
//  T9 mutation: a new field on the old neighbours answer.
//     TestNeighboursWithoutScopeAnswerIsExactlyTheOldFields

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// clusters writes n clusters of three near-identical captures on computer c1
// of owner o1, each capture with an event of its own, embeds them, and returns
// the first capture of each cluster.
func (g *graphFix) clusters(t *testing.T, n int) []string {
	t.Helper()
	now := time.Now().UTC().Add(-time.Hour)
	var heads, all []string
	for c := 0; c < n; c++ {
		for k := 0; k < 3; k++ {
			text := fmt.Sprintf("zeta%[1]d alpha%[1]d beta%[1]d gamma%[1]d delta%[1]d omega%[1]d variant%[2]d", c, k)
			id := g.capture(t, "o1", "c1", fmt.Sprintf("cl%d-%d", c, k), "T", text, now, false).CanonicalID
			all = append(all, id)
			if k == 0 {
				heads = append(heads, id)
			}
		}
	}
	var events []GraphEventExport
	var ms []GraphMembershipExport
	for _, id := range all {
		e := ev("c1", id)
		events = append(events, e)
		ms = append(ms, mem(id, e.EventID))
	}
	g.export(t, guestC1, req("o1", "c1", events, ms...))
	g.pass(t)
	return heads
}

func TestOwnerScopeNeighboursStopReadingAtTheCut(t *testing.T) {
	g := newGraphFix(t)
	heads := g.clusters(t, 8)
	oldGroup, oldChunk, oldEv := graphNeighboursGroup, graphEdgeChunk, graphNeighboursMaxEvents
	t.Cleanup(func() { graphNeighboursGroup, graphEdgeChunk, graphNeighboursMaxEvents = oldGroup, oldChunk, oldEv })
	graphNeighboursGroup, graphEdgeChunk = 1, 3
	ask := func() (CaptureNeighboursResponse, int) {
		edges := 0
		graphStatementHook = func(op string) error {
			if op == "edges_list" {
				edges++
			}
			return nil
		}
		code, raw := g.call(t, g.h.HandleCaptureNeighbours, "/internal/platform/captures/neighbours", guestC1, false,
			CaptureNeighboursRequest{OwnerID: "o1", ComputerID: "c1", Scope: "owner", CaptureIDs: heads, Limit: 2})
		graphStatementHook = nil
		var res CaptureNeighboursResponse
		if code != http.StatusOK || json.Unmarshal(raw, &res) != nil {
			t.Fatalf("%d %s", code, raw)
		}
		return res, edges
	}
	full, fullEdges := ask()
	if len(full.IncompleteIDs) != 0 || len(full.Neighbours) != 8 {
		t.Fatalf("unbounded: %d answered, %d edge statements, incomplete %v", len(full.Neighbours), fullEdges, full.IncompleteIDs)
	}
	graphNeighboursMaxEvents = 2 // the first id's two neighbours fill it
	cut, cutEdges := ask()
	if len(cut.Neighbours) != 1 || len(cut.IncompleteIDs) != 7 || len(cut.GraphEvents) != 2 {
		t.Fatalf("cut: %d answered, incomplete %v, %d events", len(cut.Neighbours), cut.IncompleteIDs, len(cut.GraphEvents))
	}
	if _, ok := cut.Neighbours[heads[0]]; !ok || len(cut.Neighbours[heads[0]]) != len(full.Neighbours[heads[0]]) {
		t.Fatalf("the answered prefix differs from the unbounded answer")
	}
	if cutEdges > 2 {
		t.Fatalf("%d edge statements after the cut, want at most 2 (one per group read before the cut; unbounded took %d)", cutEdges, fullEdges)
	}
}

func TestReadRouteDedupesIdsBeforeTheLimit(t *testing.T) {
	g := newGraphFix(t)
	a, b := g.cap(t, "o1", "c1", "a", "A"), g.cap(t, "o1", "c1", "b", "B")
	ids := make([]string, 0, 5002)
	for i := 0; i < 2500; i++ {
		ids = append(ids, a, b)
	}
	ids = append(ids, a, b)
	code, res := g.read(t, guestC1, false, GraphEventsReadRequest{OwnerID: "o1", ComputerID: "c1", CaptureIDs: ids})
	if code != http.StatusOK || len(res.Captures) != 2 || res.Captures[0].CaptureID != a || res.Captures[1].CaptureID != b {
		t.Fatalf("%d captures answered with code %d, want the 2 distinct ids in order", len(res.Captures), code)
	}
}

func TestNeighboursNeverInlineAnotherOwnersEvent(t *testing.T) {
	g := newGraphFix(t)
	now := time.Now().UTC().Add(-time.Hour)
	text := "quorum valdoria amber treaty ratified"
	q := g.capture(t, "o1", "c1", "q", "T", text, now, false).CanonicalID
	n := g.capture(t, "o1", "c2", "n", "T", text+" more", now, false).CanonicalID
	k9 := g.cap(t, "o2", "c9", "k9", "Stranger")
	e9 := ev("c9", k9)
	g.export(t, guestO2, req("o2", "c9", []GraphEventExport{e9}))
	g.pass(t)
	// A planted in_event edge from o1's capture to o2's event object.
	to := evObj(t, "o2", e9.EventID)
	id, err := objectgraph.BuildEdgeID(n, to, "in_event", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.og.InsertEdgeIfAbsent(context.Background(), objectgraph.Edge{EdgeID: id, FromID: n, ToID: to, Kind: "in_event", Metadata: json.RawMessage(`{}`), CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	res := g.ownerNeighbours(t, guestC1, "o1", "c1", q)
	if len(res.Neighbours[q]) != 1 || res.Neighbours[q][0].EventID != "" || len(res.GraphEvents) != 0 {
		t.Fatalf("another owner's event was inlined: %+v %+v", res.Neighbours[q], res.GraphEvents)
	}
}

func TestMembershipToATombstonedEventIsUnknown(t *testing.T) {
	g := newGraphFix(t)
	opener := g.cap(t, "o1", "c1", "open", "Opener")
	k := g.cap(t, "o1", "c1", "k", "Member")
	e := ev("c1", opener)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}))
	if _, err := g.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, evObj(t, "o1", e.EventID)); err != nil {
		t.Fatal(err)
	}
	_, mo := outcomes(g.export(t, guestC1, req("o1", "c1", nil, mem(k, e.EventID))))
	want(t, "a tombstoned event", mo, "unknown_event")
	if _, claims, _ := g.rows(t); claims != 0 {
		t.Fatalf("%d claims", claims)
	}
}

func TestEventWithAPrivateTombstonedOrSupersededOpenerIsRefused(t *testing.T) {
	g := newGraphFix(t)
	priv := g.capture(t, "o1", "c1", "priv", "Private", "p", time.Now().UTC().Add(-time.Hour), true).CanonicalID
	gone := g.cap(t, "o1", "c1", "gone", "Gone")
	sup := g.cap(t, "o1", "c1", "sup", "Superseded")
	if _, err := g.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, gone); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.corpus().Exec(`UPDATE og_objects SET superseded_by = ? WHERE canonical_id = ?`, priv, sup); err != nil {
		t.Fatal(err)
	}
	eo, _ := outcomes(g.export(t, guestC1, req("o1", "c1", []GraphEventExport{ev("c1", priv), ev("c1", gone), ev("c1", sup)})))
	want(t, "ineligible openers", eo, "refused:bad_event_id", "refused:bad_event_id", "refused:bad_event_id")
	if events, _, _ := g.rows(t); events != 0 {
		t.Fatalf("%d events written", events)
	}
}

func TestOwnerScopeQueryIdOfAnotherComputerIsExcluded(t *testing.T) {
	g := newGraphFix(t)
	now := time.Now().UTC().Add(-time.Hour)
	text := "quorum valdoria amber treaty ratified"
	g.capture(t, "o1", "c1", "mine", "T", text, now, false)
	theirs := g.capture(t, "o1", "c2", "theirs", "T", text+" more", now, false).CanonicalID
	g.pass(t)
	res := g.ownerNeighbours(t, guestC1, "o1", "c1", theirs)
	if len(res.Neighbours) != 0 || res.Excluded != 1 {
		t.Fatalf("another computer's id as a query id: %+v", res)
	}
}

func TestPurgePagesPastOnePageOfEventsAndClaims(t *testing.T) {
	g := newGraphFix(t)
	old := graphPurgePage
	graphPurgePage = 3
	t.Cleanup(func() { graphPurgePage = old })
	var events []GraphEventExport
	var ms []GraphMembershipExport
	for i := 0; i < 8; i++ {
		id := g.cap(t, "o1", "c1", fmt.Sprintf("k%d", i), "T")
		e := ev("c1", id)
		events = append(events, e)
		ms = append(ms, mem(id, e.EventID))
	}
	g.export(t, guestC1, req("o1", "c1", events, ms...))
	c, err := g.svc.PurgeAccountData(context.Background(), "o1", []string{"c1"}, acctOld, acctNow)
	if err != nil {
		t.Fatal(err)
	}
	if c.GraphEventsDeleted != 8 || c.GraphClaimsDeleted != 8 || c.GraphEdgesDeleted != 8 {
		t.Fatalf("counts %+v", c)
	}
	if e, cl, ed := g.rows(t); e+cl+ed != 0 {
		t.Fatalf("rows remain: %d %d %d", e, cl, ed)
	}
}

func TestReExportOfAnEventLeavesItsRowByteIdentical(t *testing.T) {
	g := newGraphFix(t)
	opener := g.cap(t, "o1", "c1", "open", "First title")
	e := ev("c1", opener)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}))
	read := func() string {
		var meta, hash string
		if err := g.store.corpus().QueryRow(`SELECT metadata, content_hash FROM og_objects WHERE canonical_id = ?`, evObj(t, "o1", e.EventID)).Scan(&meta, &hash); err != nil {
			t.Fatal(err)
		}
		return meta + "|" + hash
	}
	before := read()
	if _, err := g.store.corpus().Exec(`UPDATE og_objects SET metadata = replace(metadata, 'First title', 'Retitled') WHERE canonical_id = ?`, opener); err != nil {
		t.Fatal(err)
	}
	later := e
	later.FirstSeen = time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339)
	eo, _ := outcomes(g.export(t, guestC1, req("o1", "c1", []GraphEventExport{later})))
	want(t, "re-export", eo, "existing")
	if after := read(); after != before || !strings.Contains(after, "First title") {
		t.Fatalf("the event row changed:\nbefore %s\nafter  %s", before, after)
	}
}

func TestClaimWithoutMembershipIsZeroWhenTheEdgeExists(t *testing.T) {
	g := newGraphFix(t)
	opener := g.cap(t, "o1", "c1", "open", "Opener")
	e := ev("c1", opener)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}, mem(opener, e.EventID)))
	_, res := g.read(t, guestC1, false, GraphEventsReadRequest{OwnerID: "o1", ComputerID: "c1", Stats: true})
	if res.Stats == nil || res.Stats.Claims != 1 || res.Stats.ClaimWithoutMembership != 0 {
		t.Fatalf("stats %+v", res.Stats)
	}
}

func TestOpenerChangedAlsoRefusesAnotherMintingComputer(t *testing.T) {
	g := newGraphFix(t)
	opener := g.cap(t, "o1", "c1", "open", "Opener")
	e := ev("c1", opener)
	// A hand-made row with the right opener and the id of c1's event, but
	// minted by c2 (unreachable through the route).
	obj := objectgraph.Object{CanonicalID: evObj(t, "o1", e.EventID), ObjectKind: "choir.event_projection", OwnerID: "o1",
		Metadata:  json.RawMessage(`{"event_id":"` + e.EventID + `","opened_by":"` + opener + `","headline":"h","first_seen":"2026-12-09T00:00:00Z","recorded_at":"2026-12-09T00:00:00Z","computer_id":"c2"}`),
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	obj.ContentHash = objectgraph.ContentHash(obj.ObjectKind, nil, obj.Metadata)
	if _, err := g.og.InsertObjectIfAbsent(corpusdWriter(context.Background()), obj); err != nil {
		t.Fatal(err)
	}
	eo, _ := outcomes(g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e})))
	want(t, "a row of another minter", eo, "refused:opener_changed")
}

func TestPurgeNeverTouchesAnotherOwnersEdgeNamedByAPoisonedClaim(t *testing.T) {
	g := newGraphFix(t)
	k9 := g.cap(t, "o2", "c9", "k9", "Stranger")
	e9 := ev("c9", k9)
	g.export(t, guestO2, req("o2", "c9", []GraphEventExport{e9}, mem(k9, e9.EventID)))
	// An o1 claim whose capture_id names o2's capture (hand-made).
	meta := json.RawMessage(`{"capture_id":"` + k9 + `","event_id":"x","event_object_id":"y"}`)
	claim := objectgraph.Object{CanonicalID: claimObj(t, "o1", "poison"), ObjectKind: "choir.event_claim", OwnerID: "o1", Metadata: meta,
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	claim.ContentHash = objectgraph.ContentHash(claim.ObjectKind, nil, meta)
	if _, err := g.og.InsertObjectIfAbsent(corpusdWriter(context.Background()), claim); err != nil {
		t.Fatal(err)
	}
	c, err := g.svc.PurgeAccountData(context.Background(), "o1", []string{"c1"}, acctOld, acctNow)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if c.GraphClaimsDeleted != 1 {
		t.Fatalf("counts %+v", c)
	}
	if e, cl, ed := g.rows(t); e != 1 || cl != 1 || ed != 1 {
		t.Fatalf("o2's rows changed: %d %d %d", e, cl, ed)
	}
}

// legacyNeighbours is the whole computer-scope answer as it was before the
// owner scope: nothing else may appear.
type legacyNeighbours struct {
	Neighbours map[string][]struct {
		CaptureID string  `json:"capture_id"`
		Score     float64 `json:"score"`
	} `json:"neighbours"`
	Unembedded  int    `json:"unembedded"`
	Excluded    int    `json:"excluded"`
	Refused     int    `json:"refused"`
	Cut         int    `json:"cut"`
	Unavailable string `json:"unavailable,omitempty"`
	State       string `json:"state,omitempty"`
}

func TestNeighboursWithoutScopeAnswerIsExactlyTheOldFields(t *testing.T) {
	g := newGraphFix(t)
	now := time.Now().UTC()
	a := g.capture(t, "o1", "c1", "a", "A", "quorum valdoria amber treaty ratified", now.Add(-time.Hour), false).CanonicalID
	b := g.capture(t, "o1", "c1", "b", "B", "quorum valdoria harvest", now.Add(-2*time.Hour), false).CanonicalID
	g.pass(t)
	// Even with a graph event on the neighbour, the old scope shows none of it.
	e := ev("c1", b)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}, mem(b, e.EventID)))
	code, raw := g.call(t, g.h.HandleCaptureNeighbours, "/internal/platform/captures/neighbours", guestC1, false,
		CaptureNeighboursRequest{OwnerID: "o1", ComputerID: "c1", CaptureIDs: []string{a}})
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, raw)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var old legacyNeighbours
	if err := dec.Decode(&old); err != nil {
		t.Fatalf("the answer has a field beyond the old ones: %v\n%s", err, raw)
	}
	again, err := json.Marshal(old)
	if err != nil || !bytes.Equal(bytes.TrimSpace(raw), again) {
		t.Fatalf("the answer is not the old shape byte for byte:\n%s\n%s", raw, again)
	}
	if len(old.Neighbours[a]) != 1 || old.Neighbours[a][0].CaptureID != b {
		t.Fatalf("%+v", old.Neighbours)
	}
}

// T2 (kind and owner arms): a row at a graph event's id whose kind or owner
// column disagrees with its id (hand-made: InsertObjectIfAbsent does not
// check the id against them) is not a target. Mutations: drop
// `target.ObjectKind != ogKindEventProjection` or `target.OwnerID != owner`
// in exportOneMembership.
func TestMembershipToARowOfTheWrongKindOrOwnerIsUnknown(t *testing.T) {
	for name, mutate := range map[string]func(*objectgraph.Object){
		"wrong kind":  func(o *objectgraph.Object) { o.ObjectKind = "choir.event_claim" },
		"wrong owner": func(o *objectgraph.Object) { o.OwnerID = "o2" },
	} {
		t.Run(name, func(t *testing.T) {
			g := newGraphFix(t)
			k := g.cap(t, "o1", "c1", "k", "Member")
			e := ev("c1", g.cap(t, "o1", "c1", "open", "Opener"))
			obj := objectgraph.Object{CanonicalID: evObj(t, "o1", e.EventID), ObjectKind: "choir.event_projection", OwnerID: "o1",
				Metadata:  json.RawMessage(`{"event_id":"` + e.EventID + `"}`),
				CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
			mutate(&obj)
			obj.ContentHash = objectgraph.ContentHash(obj.ObjectKind, nil, obj.Metadata)
			if _, err := g.og.InsertObjectIfAbsent(corpusdWriter(context.Background()), obj); err != nil {
				t.Fatal(err)
			}
			_, mo := outcomes(g.export(t, guestC1, req("o1", "c1", nil, mem(k, e.EventID))))
			want(t, name, mo, "unknown_event")
			if _, err := g.og.GetObject(context.Background(), claimObj(t, "o1", k)); err == nil {
				t.Fatal("a claim was written for an unknown target")
			}
			if _, _, edges := g.rows(t); edges != 0 {
				t.Fatalf("%d edges", edges)
			}
		})
	}
}
