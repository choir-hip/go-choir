package platform

// Failure list for the HOST side of graph event identity (G1 step 1b;
// docs/design/graph-event-identity-2026-12-09.md sections 3, 4, 8 and 12, with
// the "opened_by" ruling of graph-event-sameness-2026-12-09.md item 5). Every
// test runs on the Postgres-backed corpus store; a skip is a failure. Each
// line says the change that turns its test red. Numbers are the design's.
//
//  F1  a non-minter may write the event row, or a second export of one event
//      writes a second row.                          TestExportOnlyTheMinterWritesAnEvent
//  F12 the edge id includes metadata, or a repeat writes a row.
//                                                    TestExportRepeatAndPartialDuplicateWriteNothingNew
//  F15 a sweep or retention entry names the kinds; a route tombstones or
//      deletes a claim, edge or event; a guest writes the kinds through the
//      generic routes.                               TestOldGraphEventRowsSurviveEverySweepAndNoRouteDeletesThem
//  F16 the old neighbours answer gains a field; an unknown scope is not a 400.
//                                                    TestNeighboursWithoutScopeAreByteIdenticalAndAnUnknownScopeIs400
//  F17 the owner or computer is taken from the body for a guest; an internal
//      caller skips the mechanical checks.           TestExportAuthorityBindsTheGuestAndChecksEveryCaller
//  F19 one statement per neighbour; the edge and object reads are unchunked.
//                                                    TestOwnerScopeNeighboursAreChunkedStatementsNotPerNeighbour
//  F22 the owner predicate dropped, or the computer predicate kept on the pool.
//                                                    TestOwnerScopeNeighboursCrossComputersOfOneOwnerAndNeverOwners
//  F24 the ready list answers the guest form of the event id, or a story read
//      reaches the new kinds.                        TestReadyListNamesTheEventObjectIDOfAJoinedCapture
//  F30 the capture check is owner-only.              TestExportRefusesAnotherComputersCapture
//  F31 the host trusts event_id; the opener is not checked.
//                                                    TestExportBadEventIDAndOpenerMustBeTheCallersOwn
//  F32 a check missing; the Go and SQL predicates differ.
//                                                    TestExportIneligibleCapturesAndTheTwoPredicatesAgree
//  F33 foreign joins refused; a claim inserted before the event check.
//                                                    TestMembershipToAnotherComputersEventAndToAnAbsentEvent
//  F34 check-then-act on the claim.                  TestConcurrentExportersPutOneCaptureInOneEvent
//  F35 an item aborts the batch.                     TestExportMixedBatchTypesEveryItemAndAnswers200
//  F38 the kinds are Reserved or unregistered (objectgraph/event_kinds_test.go).
//  F39 an object id as a key.                        TestEventKeysRoundTripExportNeighboursRead
//  F40 (host) the bounded answer lists no rest; a neighbour event without an entry.
//                                                    TestNeighboursAnswerIsBoundedAndListsTheRest
//  F42 the owner pool ignores the exact cap.         TestOwnerPoolOverTheExactCapAnswersApproximate
//  F45 a hash joins two captures.                    TestChangedDocHashGivesTwoEventsAndNoJoin
//  F58 ownership read from the projection.           TestExportReadsOwnershipFromTheObjectNotTheProjection
//  F59 complete read from the claim only; answering before the edge.
//                                                    TestAClaimWithoutItsEdgeIsPendingThenCompletedByReadOrExport
//  F61 the event looked up without the owner.        TestAnotherOwnersEventIDIsUnknownAndWritesNoClaim
//  F62 the unchunked IN list; no byte cap.           TestGetObjectsIsChunked
//  F65 a field dropped on write; a guest headline kept.
//                                                    TestEventAndClaimFieldsAreHostDerivedAndBounded
//  F67 the claim before the event check.             TestEventsBeforeMembershipsInOneBatch
//  F70 p unchecked.                                  TestMembershipWithAnInadmissiblePIsRefused
//  F71 ids looked up without the owner.              TestReadRouteIsOwnerScopedAndStatsCountOnlyTheBodysOwner
//  F72 repair only in re-read windows.               TestAClaimWithoutItsEdgeIsPendingThenCompletedByReadOrExport
//  F74 claims deleted before edges; a default-limit claim list.
//                                                    TestPurgeIsOwnerScopedPagedAndRerunnableAfterACrashAtEveryStep
//  F79 the default limit of 50 on the edge list; a cut read as complete.
//                                                    TestEdgeListReachingItsLimitIsAnErrorNotACut
//  F81 the fixed answer a switch, or a number before step 1c.
//                                                    TestCorroborationAndCountAreTheFixedUnavailableAnswer
//  F82 the pin hides the race.                       TestAnExportRacingPurgeRecreatesAnEdgeAKnownGap
//  S5  (sameness item 5) opened_by is not stored, is validated against the
//      request instead of the caller's capture, or is rewritten by a later
//      export.                                       TestOpenedByIsStoredOnceAndNeverRewritten
//  P1  an item with no outcome, or a 200 for a store failure.
//                                                    TestEveryItemGetsOneOutcomeInOrderAndAStoreFailureIs503

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/eventid"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

type graphFix struct {
	*vecFixture
	h *ObjectGraphHandler
}

const (
	guestC1 = "10.200.1.2" // owner o1, computer c1
	guestC2 = "10.200.1.3" // owner o1, computer c2
	guestO2 = "10.200.9.9" // owner o2, computer c9
)

func newGraphFix(t *testing.T) *graphFix {
	t.Helper()
	f := newVecFixture(t)
	h := NewObjectGraphHandler(objectgraph.NewService(objectgraph.Config{Durable: f.og}), f.og)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{
		guestC1: {Found: true, UserID: "o1", ComputerID: "c1"},
		guestC2: {Found: true, UserID: "o1", ComputerID: "c2"},
		guestO2: {Found: true, UserID: "o2", ComputerID: "c9"},
	}); err != nil {
		t.Fatal(err)
	}
	h.ConfigureCaptureIndex(f.store)
	t.Cleanup(func() { graphStatementHook, graphPurgeStepHook = nil, nil })
	return &graphFix{vecFixture: f, h: h}
}

// cap writes one eligible capture and returns its id.
func (g *graphFix) cap(t *testing.T, owner, computer, key, title string) string {
	t.Helper()
	return g.capture(t, owner, computer, key, title, "text of "+key, time.Now().UTC().Add(-time.Hour), false).CanonicalID
}

// call posts a body to a handler as a guest at an address ("" with internal
// true: a host-internal caller).
func (g *graphFix) call(t *testing.T, handler http.HandlerFunc, path, from string, internal bool, body any) (int, []byte) {
	t.Helper()
	raw, ok := body.([]byte)
	if !ok {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	if internal {
		r.Header.Set("X-Internal-Caller", "true")
		r.RemoteAddr = "127.0.0.1:1"
	} else {
		r.RemoteAddr = from + ":40000"
	}
	rec := httptest.NewRecorder()
	handler(rec, r)
	return rec.Code, rec.Body.Bytes()
}

func (g *graphFix) export(t *testing.T, from string, req GraphEventsRequest) GraphEventsResponse {
	t.Helper()
	code, body := g.call(t, g.h.HandleGraphEvents, "/internal/platform/graph-events", from, false, req)
	if code != http.StatusOK {
		t.Fatalf("export: %d %s", code, body)
	}
	var res GraphEventsResponse
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatalf("export answer %s: %v", body, err)
	}
	return res
}

func (g *graphFix) read(t *testing.T, from string, internal bool, req GraphEventsReadRequest) (int, GraphEventsReadResponse) {
	t.Helper()
	code, body := g.call(t, g.h.HandleGraphEventsRead, "/internal/platform/graph-events/read", from, internal, req)
	var res GraphEventsReadResponse
	if code == http.StatusOK {
		if err := json.Unmarshal(body, &res); err != nil {
			t.Fatalf("read answer %s: %v", body, err)
		}
	}
	return code, res
}

func ev(computer, opener string) GraphEventExport {
	return GraphEventExport{EventID: eventid.ID(computer, opener), OpenedBy: opener, FirstSeen: time.Now().UTC().Format(time.RFC3339)}
}

func mem(capture, event string) GraphMembershipExport {
	return GraphMembershipExport{CaptureID: capture, EventID: event, P: 0.95, ClaimedOrigin: "example.com", DecisionID: "decision-1"}
}

func req(owner, computer string, events []GraphEventExport, ms ...GraphMembershipExport) GraphEventsRequest {
	return GraphEventsRequest{OwnerID: owner, ComputerID: computer, Events: events, Memberships: ms}
}

func (g *graphFix) n(t *testing.T, where string) int {
	t.Helper()
	return g.count(t, where)
}

func (g *graphFix) rows(t *testing.T) (events, claims, edges int) {
	t.Helper()
	return g.n(t, `og_objects WHERE object_kind = 'choir.event_projection'`),
		g.n(t, `og_objects WHERE object_kind = 'choir.event_claim'`),
		g.n(t, `og_edges WHERE kind = 'in_event'`)
}

func outcomes(res GraphEventsResponse) (e, m []string) {
	for _, r := range res.Events {
		e = append(e, r.Outcome)
	}
	for _, r := range res.Memberships {
		m = append(m, r.Outcome)
	}
	return
}

func evObj(t *testing.T, owner, eventID string) string {
	return canonicalForTest(t, "choir.event_projection", owner, eventID)
}

func claimObj(t *testing.T, owner, capture string) string {
	return canonicalForTest(t, "choir.event_claim", owner, "member:"+capture)
}

func (g *graphFix) meta(t *testing.T, id string) map[string]any {
	t.Helper()
	obj, err := g.og.GetObject(context.Background(), id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	var m map[string]any
	if err := json.Unmarshal(obj.Metadata, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func want(t *testing.T, what string, got []string, wantList ...string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(wantList, ",") {
		t.Fatalf("%s = %v, want %v", what, got, wantList)
	}
}

// F1.
func TestExportOnlyTheMinterWritesAnEvent(t *testing.T) {
	g := newGraphFix(t)
	k1 := g.cap(t, "o1", "c1", "k1", "Treaty signed")
	k2 := g.cap(t, "o1", "c2", "k2", "Treaty signed again")
	e1 := ev("c1", k1)
	res := g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e1}))
	eo, _ := outcomes(res)
	want(t, "minter", eo, "written")
	// A non-minter of the same owner sends c1's event id with its own opener,
	// then with c1's opener: neither writes anything.
	for _, item := range []GraphEventExport{
		{EventID: e1.EventID, OpenedBy: k2, FirstSeen: e1.FirstSeen},
		{EventID: e1.EventID, OpenedBy: k1, FirstSeen: e1.FirstSeen},
	} {
		eo, _ := outcomes(g.export(t, guestC2, req("o1", "c2", []GraphEventExport{item})))
		want(t, "non-minter", eo, "refused:bad_event_id")
	}
	if events, _, _ := g.rows(t); events != 1 {
		t.Fatalf("%d event rows, want 1", events)
	}
	if got := g.meta(t, evObj(t, "o1", e1.EventID))["computer_id"]; got != "c1" {
		t.Fatalf("minter = %v", got)
	}
	// The minter again: existing, still one row.
	eo, _ = outcomes(g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e1})))
	want(t, "minter again", eo, "existing")
	if events, _, _ := g.rows(t); events != 1 {
		t.Fatalf("%d event rows after a repeat", events)
	}
}

// F12.
func TestExportRepeatAndPartialDuplicateWriteNothingNew(t *testing.T) {
	g := newGraphFix(t)
	ids := []string{}
	for i := 0; i < 3; i++ {
		ids = append(ids, g.cap(t, "o1", "c1", fmt.Sprintf("k%d", i), "Story"))
	}
	e := ev("c1", ids[0])
	first := req("o1", "c1", []GraphEventExport{e}, mem(ids[0], e.EventID), mem(ids[1], e.EventID))
	g.export(t, guestC1, first)
	objects, edges := g.n(t, `og_objects`), g.n(t, `og_edges`)
	events, claims, in := g.rows(t)
	if events != 1 || claims != 2 || in != 2 {
		t.Fatalf("after the first export: %d %d %d", events, claims, in)
	}
	res := g.export(t, guestC1, first)
	eo, mo := outcomes(res)
	want(t, "event again", eo, "existing")
	want(t, "members again", mo, "existing", "existing")
	if g.n(t, `og_objects`) != objects || g.n(t, `og_edges`) != edges {
		t.Fatal("a repeat changed the row counts")
	}
	// A partial duplicate: one old, one new.
	res = g.export(t, guestC1, req("o1", "c1", nil, mem(ids[1], e.EventID), mem(ids[2], e.EventID)))
	_, mo = outcomes(res)
	want(t, "partial", mo, "existing", "written")
	if g.n(t, `og_objects`) != objects+1 || g.n(t, `og_edges`) != edges+1 {
		t.Fatalf("a partial duplicate wrote %d objects and %d edges", g.n(t, `og_objects`)-objects, g.n(t, `og_edges`)-edges)
	}
	var meta string
	if err := g.store.corpus().QueryRow(`SELECT metadata FROM og_edges WHERE kind = 'in_event' LIMIT 1`).Scan(&meta); err != nil || strings.TrimSpace(meta) != "{}" {
		t.Fatalf("edge metadata %q %v: the edge id must not depend on metadata", meta, err)
	}
}

// F17.
func TestExportAuthorityBindsTheGuestAndChecksEveryCaller(t *testing.T) {
	g := newGraphFix(t)
	k1 := g.cap(t, "o1", "c1", "k1", "Story")
	o2cap := g.cap(t, "o2", "c9", "k9", "Other story")
	e := ev("c1", k1)
	post := func(from string, internal bool, body GraphEventsRequest) int {
		code, _ := g.call(t, g.h.HandleGraphEvents, "/internal/platform/graph-events", from, internal, body)
		return code
	}
	for name, c := range map[string]struct {
		from string
		body GraphEventsRequest
	}{
		"another computer of the owner":   {guestC1, req("o1", "c2", []GraphEventExport{e})},
		"another owner":                   {guestC1, req("o2", "c1", []GraphEventExport{e})},
		"another owner's guest, our body": {guestO2, req("o1", "c1", []GraphEventExport{e})},
		"an unbound address":              {"10.200.77.7", req("o1", "c1", []GraphEventExport{e})},
		"no owner":                        {guestC1, req("", "c1", []GraphEventExport{e})},
	} {
		if code := post(c.from, false, c.body); code != http.StatusForbidden && code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 403 or 400", name, code)
		}
	}
	// A request with no marker and no binding from a loopback address is no one.
	r := httptest.NewRequest(http.MethodPost, "/internal/platform/graph-events", strings.NewReader(`{"owner_id":"o1","computer_id":"c1"}`))
	r.RemoteAddr = "127.0.0.1:1"
	rec := httptest.NewRecorder()
	g.h.HandleGraphEvents(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Errorf("an unmarked loopback caller: %d", rec.Code)
	}
	if events, _, _ := g.rows(t); events != 0 {
		t.Fatalf("a refused caller wrote %d events", events)
	}
	// An internal caller names the owner and computer, and still meets the
	// mechanical checks: o2's capture is not o1/c1's.
	code, body := g.call(t, g.h.HandleGraphEvents, "/internal/platform/graph-events", "", true,
		req("o1", "c1", []GraphEventExport{e}, mem(o2cap, e.EventID)))
	var res GraphEventsResponse
	if code != http.StatusOK || json.Unmarshal(body, &res) != nil {
		t.Fatalf("internal: %d %s", code, body)
	}
	eo, mo := outcomes(res)
	want(t, "internal event", eo, "written")
	want(t, "internal foreign capture", mo, "refused:not_callers_capture")
	if _, claims, _ := g.rows(t); claims != 0 {
		t.Fatal("an internal caller wrote a claim for another owner's capture")
	}
	// A method other than POST.
	r = httptest.NewRequest(http.MethodGet, "/internal/platform/graph-events", nil)
	rec = httptest.NewRecorder()
	g.h.HandleGraphEvents(rec, r)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
}

// F30.
func TestExportRefusesAnotherComputersCapture(t *testing.T) {
	g := newGraphFix(t)
	k1 := g.cap(t, "o1", "c1", "k1", "Mine")
	k2 := g.cap(t, "o1", "c2", "k2", "Theirs")
	e1 := ev("c1", k1)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e1}))
	// c1 names c2's capture as a member, and as an opener.
	res := g.export(t, guestC1, req("o1", "c1", []GraphEventExport{ev("c1", k2)}, mem(k2, e1.EventID)))
	eo, mo := outcomes(res)
	want(t, "opener of another computer", eo, "refused:bad_event_id")
	want(t, "member of another computer", mo, "refused:not_callers_capture")
	if events, claims, edges := g.rows(t); events != 1 || claims != 0 || edges != 0 {
		t.Fatalf("rows %d %d %d: something was written", events, claims, edges)
	}
}

// F31.
func TestExportBadEventIDAndOpenerMustBeTheCallersOwn(t *testing.T) {
	g := newGraphFix(t)
	k1 := g.cap(t, "o1", "c1", "k1", "Mine")
	bad := GraphEventExport{EventID: "ev-00000000000000000000", OpenedBy: k1, FirstSeen: time.Now().UTC().Format(time.RFC3339)}
	eo, _ := outcomes(g.export(t, guestC1, req("o1", "c1", []GraphEventExport{bad})))
	want(t, "a guessed id", eo, "refused:bad_event_id")
	good := ev("c1", k1)
	if good.EventID != eventid.ID("c1", k1) {
		t.Fatal("the fixture does not use the neutral function")
	}
	eo, _ = outcomes(g.export(t, guestC1, req("o1", "c1", []GraphEventExport{good})))
	want(t, "the formula's id", eo, "written")
	// An opener that is no capture at all, and one that is not yet readable.
	eo, _ = outcomes(g.export(t, guestC1, req("o1", "c1", []GraphEventExport{ev("c1", mustCaptureID(t, "o1", "not-yet"))})))
	want(t, "an opener not yet readable", eo, "pending")
}

// F32.
func TestExportIneligibleCapturesAndTheTwoPredicatesAgree(t *testing.T) {
	g := newGraphFix(t)
	now := time.Now().UTC().Add(-time.Hour)
	k0 := g.cap(t, "o1", "c1", "open", "Opener")
	good := g.cap(t, "o1", "c1", "good", "Good")
	priv := g.capture(t, "o1", "c1", "priv", "Private", "p", now, true).CanonicalID
	gone := g.cap(t, "o1", "c1", "gone", "Gone")
	sup := g.cap(t, "o1", "c1", "sup", "Superseded")
	if _, err := g.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, gone); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.corpus().Exec(`UPDATE og_objects SET superseded_by = ? WHERE canonical_id = ?`, good, sup); err != nil {
		t.Fatal(err)
	}
	e := ev("c1", k0)
	res := g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}, mem(good, e.EventID), mem(priv, e.EventID), mem(gone, e.EventID), mem(sup, e.EventID)))
	_, mo := outcomes(res)
	want(t, "members", mo, "written", "ineligible", "ineligible", "ineligible")
	if _, claims, edges := g.rows(t); claims != 1 || edges != 1 {
		t.Fatalf("claims %d edges %d, want 1 and 1", claims, edges)
	}
	// The Go predicate and the SQL one agree over the same fixture.
	var objs []objectgraph.Object
	for _, id := range []string{k0, good, priv, gone, sup} {
		o, err := g.og.GetObject(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		objs = append(objs, o)
	}
	sqlOK, err := g.store.sqlEligibleCaptures(context.Background(), objs)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objs {
		if graphCaptureEligible(o) != sqlOK[o.CanonicalID] {
			t.Errorf("%s: go %v, sql %v", o.CanonicalID, graphCaptureEligible(o), sqlOK[o.CanonicalID])
		}
	}
	// And neighbours never offers a private one (owner scope).
	g.pass(t)
	code, body := g.call(t, g.h.HandleCaptureNeighbours, "/internal/platform/captures/neighbours", guestC1, false,
		CaptureNeighboursRequest{OwnerID: "o1", ComputerID: "c1", Scope: "owner", CaptureIDs: []string{good}})
	if code != http.StatusOK || bytes.Contains(body, []byte(priv)) {
		t.Fatalf("owner scope offered a private capture: %d %s", code, body)
	}
}

// F33.
func TestMembershipToAnotherComputersEventAndToAnAbsentEvent(t *testing.T) {
	g := newGraphFix(t)
	k1 := g.cap(t, "o1", "c1", "k1", "Mine")
	k2 := g.cap(t, "o1", "c2", "k2", "Theirs")
	e2 := ev("c2", k2)
	g.export(t, guestC2, req("o1", "c2", []GraphEventExport{e2}, mem(k2, e2.EventID)))
	res := g.export(t, guestC1, req("o1", "c1", nil, mem(k1, e2.EventID)))
	_, mo := outcomes(res)
	want(t, "a join of another computer's event", mo, "written")
	_, claims, edges := g.rows(t)
	if claims != 2 || edges != 2 {
		t.Fatalf("claims %d edges %d", claims, edges)
	}
	k3 := g.cap(t, "o1", "c1", "k3", "Third")
	res = g.export(t, guestC1, req("o1", "c1", nil, mem(k3, eventid.ID("c2", "nowhere"))))
	_, mo = outcomes(res)
	want(t, "an absent event", mo, "unknown_event")
	if _, claims, _ := g.rows(t); claims != 2 {
		t.Fatalf("an unknown event left a claim: %d", claims)
	}
}

// F34.
func TestConcurrentExportersPutOneCaptureInOneEvent(t *testing.T) {
	g := newGraphFix(t)
	k1 := g.cap(t, "o1", "c1", "k1", "One")
	k3 := g.cap(t, "o1", "c1", "k3", "Three")
	ea, eb := ev("c1", k1), ev("c1", k3)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{ea, eb}))
	var wg sync.WaitGroup
	results := make([]GraphEventsResponse, 8)
	targets := make([]string, 8)
	for i := range results {
		wg.Add(1)
		targets[i] = []string{ea.EventID, eb.EventID}[i%2]
		go func(i int) {
			defer wg.Done()
			code, body := g.call(t, g.h.HandleGraphEvents, "/internal/platform/graph-events", guestC1, false, req("o1", "c1", nil, mem(k1, targets[i])))
			if code != http.StatusOK || json.Unmarshal(body, &results[i]) != nil {
				t.Errorf("exporter %d: %d %s", i, code, body)
			}
		}(i)
	}
	wg.Wait()
	written, winner := 0, ""
	for i, r := range results {
		if len(r.Memberships) != 1 {
			t.Fatalf("exporter %d: %+v", i, r)
		}
		if r.Memberships[0].Outcome == "written" {
			written++
			winner = targets[i]
		}
	}
	if written != 1 {
		t.Fatalf("%d exporters wrote the claim, want exactly 1", written)
	}
	for i, r := range results {
		m := r.Memberships[0]
		switch {
		case targets[i] == winner && m.Outcome != "written" && m.Outcome != "existing":
			t.Errorf("exporter %d to the winner: %+v", i, m)
		case targets[i] != winner && (m.Outcome != "conflict" || m.ExistingEventID != winner):
			t.Errorf("exporter %d to the loser: %+v (winner %s)", i, m, winner)
		}
	}
	if _, claims, edges := g.rows(t); claims != 1 || edges != 1 {
		t.Fatalf("claims %d edges %d, want 1 and 1", claims, edges)
	}
	for i := 0; i < 3; i++ {
		_, mo := outcomes(g.export(t, guestC1, req("o1", "c1", nil, mem(k1, winner))))
		want(t, "a repeat", mo, "existing")
	}
	if _, claims, edges := g.rows(t); claims != 1 || edges != 1 {
		t.Fatalf("repeats changed counts: %d %d", claims, edges)
	}
}

// F35.
func TestExportMixedBatchTypesEveryItemAndAnswers200(t *testing.T) {
	g := newGraphFix(t)
	opener := g.cap(t, "o1", "c1", "open", "Opener")
	other := g.cap(t, "o1", "c1", "other", "Other opener")
	good := g.cap(t, "o1", "c1", "good", "Good")
	priv := g.capture(t, "o1", "c1", "priv", "Private", "p", time.Now().UTC().Add(-time.Hour), true).CanonicalID
	dup := g.cap(t, "o1", "c1", "dup", "Joined once")
	absent := mustCaptureID(t, "o1", "no-such-capture")
	e, e2 := ev("c1", opener), ev("c1", other)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e, e2}, mem(dup, e.EventID)))
	res := g.export(t, guestC1, req("o1", "c1", nil,
		mem(good, e.EventID),
		mem(good, eventid.ID("c1", "no-event")),
		mem(priv, e.EventID),
		mem(dup, e2.EventID),
		mem(absent, e.EventID),
		mem(opener, "bad id with spaces and nothing"),
	))
	_, mo := outcomes(res)
	want(t, "mixed", mo, "written", "unknown_event", "ineligible", "conflict", "pending", "unknown_event")
	if res.Memberships[3].ExistingEventID != e.EventID {
		t.Fatalf("conflict names %q, want %q", res.Memberships[3].ExistingEventID, e.EventID)
	}
	if _, claims, _ := g.rows(t); claims != 2 {
		t.Fatalf("claims %d, want 2 (dup and good)", claims)
	}
}

// F58.
func TestExportReadsOwnershipFromTheObjectNotTheProjection(t *testing.T) {
	g := newGraphFix(t)
	opener := g.cap(t, "o1", "c1", "open", "Opener")
	noRow := g.cap(t, "o1", "c1", "norow", "No projection row")
	wrongRow := g.cap(t, "o1", "c1", "wrongrow", "Projection names c2")
	e := ev("c1", opener)
	if _, err := g.store.corpus().Exec(`DELETE FROM proj_capture_index WHERE capture_id = ?`, noRow); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.corpus().Exec(`UPDATE proj_capture_index SET computer_id = 'c2' WHERE capture_id = ?`, wrongRow); err != nil {
		t.Fatal(err)
	}
	res := g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}, mem(noRow, e.EventID), mem(wrongRow, e.EventID)))
	_, mo := outcomes(res)
	want(t, "projection missing or wrong", mo, "written", "written")
	// An object not yet written is pending, and written once it exists.
	late := mustCaptureID(t, "o1", "late")
	_, mo = outcomes(g.export(t, guestC1, req("o1", "c1", nil, mem(late, e.EventID))))
	want(t, "an absent object", mo, "pending")
	g.cap(t, "o1", "c1", "late", "Late")
	_, mo = outcomes(g.export(t, guestC1, req("o1", "c1", nil, mem(late, e.EventID))))
	want(t, "the object now exists", mo, "written")
}

// F59 and F72.
func TestAClaimWithoutItsEdgeIsPendingThenCompletedByReadOrExport(t *testing.T) {
	g := newGraphFix(t)
	opener := g.cap(t, "o1", "c1", "open", "Opener")
	byRead := g.cap(t, "o1", "c1", "byread", "Completed by a read")
	byExport := g.cap(t, "o1", "c1", "byexport", "Completed by an export")
	e := ev("c1", opener)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}))
	// The store fails after the claim, before the edge.
	graphStatementHook = func(op string) error {
		if op == "edge_write" {
			return errors.New("injected fault")
		}
		return nil
	}
	_, mo := outcomes(g.export(t, guestC1, req("o1", "c1", nil, mem(byRead, e.EventID), mem(byExport, e.EventID))))
	want(t, "claim written, edge failed", mo, "pending", "pending")
	graphStatementHook = nil
	if _, claims, edges := g.rows(t); claims != 2 || edges != 0 {
		t.Fatalf("claims %d edges %d, want 2 and 0", claims, edges)
	}
	// All guest state dropped (a new handler): a read says incomplete or
	// completes it. The first named capture is completed by a read.
	fresh := NewObjectGraphHandler(objectgraph.NewService(objectgraph.Config{Durable: g.og}), g.og)
	_ = fresh.ConfigureGuestBinding(fakeGuestLookup{guestC1: {Found: true, UserID: "o1", ComputerID: "c1"}})
	fresh.ConfigureCaptureIndex(g.store)
	g.h = fresh
	code, rd := g.read(t, guestC1, false, GraphEventsReadRequest{OwnerID: "o1", ComputerID: "c1", CaptureIDs: []string{byRead}})
	if code != http.StatusOK || len(rd.Captures) != 1 || rd.Captures[0].State != "complete" {
		t.Fatalf("read: %d %+v", code, rd)
	}
	if _, claims, edges := g.rows(t); claims != 2 || edges != 1 {
		t.Fatalf("after the read: claims %d edges %d", claims, edges)
	}
	// A different-event request is still a conflict against the claim, and the
	// edge to the claim's OWN target is written first.
	other := g.cap(t, "o1", "c1", "other", "Another opener")
	e2 := ev("c1", other)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e2}))
	res := g.export(t, guestC1, req("o1", "c1", nil, mem(byExport, e2.EventID)))
	_, mo = outcomes(res)
	want(t, "a different event", mo, "conflict")
	if res.Memberships[0].ExistingEventID != e.EventID {
		t.Fatalf("conflict names %q", res.Memberships[0].ExistingEventID)
	}
	if _, _, edges := g.rows(t); edges != 2 {
		t.Fatalf("edges %d: the conflict path did not complete the claim's own edge", edges)
	}
	// A claim whose event is gone stays, reads incomplete, and is counted.
	if err := g.og.DeleteObject(context.Background(), evObj(t, "o1", e.EventID)); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.corpus().Exec(`DELETE FROM og_edges WHERE from_id = ?`, byRead); err != nil {
		t.Fatal(err)
	}
	code, rd = g.read(t, guestC1, false, GraphEventsReadRequest{OwnerID: "o1", ComputerID: "c1", CaptureIDs: []string{byRead}, Stats: true})
	if code != http.StatusOK || rd.Captures[0].State != "incomplete" {
		t.Fatalf("event gone: %d %+v", code, rd)
	}
	if rd.Stats == nil || rd.Stats.ClaimWithoutMembership < 1 {
		t.Fatalf("stats %+v: the claim without a membership is not counted", rd.Stats)
	}
}

// F61.
func TestAnotherOwnersEventIDIsUnknownAndWritesNoClaim(t *testing.T) {
	g := newGraphFix(t)
	k1 := g.cap(t, "o1", "c1", "k1", "Owner one")
	k9 := g.cap(t, "o2", "c9", "k9", "Owner two")
	e := ev("c1", k1)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}))
	// o2 names o1's event id (the same string).
	_, mo := outcomes(g.export(t, guestO2, req("o2", "c9", nil, mem(k9, e.EventID))))
	want(t, "another owner's event", mo, "unknown_event")
	if _, claims, edges := g.rows(t); claims != 0 || edges != 0 {
		t.Fatalf("claims %d edges %d", claims, edges)
	}
}

// F65.
func TestEventAndClaimFieldsAreHostDerivedAndBounded(t *testing.T) {
	g := newGraphFix(t)
	title := strings.Repeat("é", 400)
	opener := g.cap(t, "o1", "c1", "open", title)
	k := g.cap(t, "o1", "c1", "k", "Member")
	e := ev("c1", opener)
	// The body carries a headline of the guest's: it is ignored.
	raw, _ := json.Marshal(map[string]any{"owner_id": "o1", "computer_id": "c1",
		"events":      []map[string]any{{"event_id": e.EventID, "opened_by": opener, "first_seen": e.FirstSeen, "headline": "evil headline"}},
		"memberships": []GraphMembershipExport{mem(k, e.EventID)}})
	code, body := g.call(t, g.h.HandleGraphEvents, "/internal/platform/graph-events", guestC1, false, raw)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	em := g.meta(t, evObj(t, "o1", e.EventID))
	headline, _ := em["headline"].(string)
	if len([]rune(headline)) != 300 || strings.Contains(headline, "evil") {
		t.Fatalf("headline has %d runes: %q", len([]rune(headline)), headline)
	}
	for _, f := range []string{"event_id", "opened_by", "first_seen", "recorded_at", "computer_id"} {
		if em[f] == nil || em[f] == "" {
			t.Errorf("event field %s missing: %v", f, em)
		}
	}
	cm := g.meta(t, claimObj(t, "o1", k))
	if cm["basis"] != "guest_asserted" || cm["decision_id"] != "decision-1" || cm["computer_id"] != "c1" || cm["claimed_origin"] != "example.com" ||
		cm["event_id"] != e.EventID || cm["capture_id"] != k || cm["recorded_at"] == nil || cm["p"] != 0.95 {
		t.Fatalf("claim fields: %v", cm)
	}
	// Over-long fields refuse that item.
	long := g.cap(t, "o1", "c1", "long", "Long")
	m := mem(long, e.EventID)
	m.ClaimedOrigin = strings.Repeat("x", 101)
	m2 := mem(g.cap(t, "o1", "c1", "long2", "Long2"), e.EventID)
	m2.DecisionID = strings.Repeat("d", 129)
	m3 := mem(g.cap(t, "o1", "c1", "long3", "Long3"), e.EventID)
	m3.DecisionID = ""
	_, mo := outcomes(g.export(t, guestC1, req("o1", "c1", nil, m, m2, m3)))
	want(t, "over-long fields", mo, "refused:too_long", "refused:too_long", "refused:bad_decision")
}

// F67.
func TestEventsBeforeMembershipsInOneBatch(t *testing.T) {
	g := newGraphFix(t)
	opener := g.cap(t, "o1", "c1", "open", "Opener")
	k := g.cap(t, "o1", "c1", "k", "Member")
	skewed := g.cap(t, "o1", "c1", "skewed", "Skewed clock")
	e := ev("c1", opener)
	future := ev("c1", skewed)
	future.FirstSeen = time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	res := g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e, future}, mem(k, e.EventID), mem(skewed, future.EventID)))
	eo, mo := outcomes(res)
	want(t, "events", eo, "written", "pending")
	want(t, "memberships", mo, "written", "unknown_event")
	if _, claims, _ := g.rows(t); claims != 1 {
		t.Fatalf("claims %d: an unknown event left a claim row", claims)
	}
	// An event whose time is not a time is refused, not pending.
	bad := ev("c1", g.cap(t, "o1", "c1", "badtime", "Bad time"))
	bad.FirstSeen = "yesterday-ish"
	eo, _ = outcomes(g.export(t, guestC1, req("o1", "c1", []GraphEventExport{bad})))
	want(t, "a bad time", eo, "refused:bad_time")
}

// F70.
func TestMembershipWithAnInadmissiblePIsRefused(t *testing.T) {
	g := newGraphFix(t)
	opener := g.cap(t, "o1", "c1", "open", "Opener")
	e := ev("c1", opener)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}))
	var ms []GraphMembershipExport
	for i, p := range []float64{0.91, 1.2, 0, -1, 0.92, 1} {
		m := mem(g.cap(t, "o1", "c1", fmt.Sprintf("p%d", i), "P"), e.EventID)
		m.P = p
		ms = append(ms, m)
	}
	_, mo := outcomes(g.export(t, guestC1, req("o1", "c1", nil, ms...)))
	want(t, "p", mo, "refused:bad_p", "refused:bad_p", "refused:bad_p", "refused:bad_p", "written", "written")
	if _, claims, edges := g.rows(t); claims != 2 || edges != 2 {
		t.Fatalf("claims %d edges %d: a refused p left a row", claims, edges)
	}
}

// F71 and the read route's answers.
func TestReadRouteIsOwnerScopedAndStatsCountOnlyTheBodysOwner(t *testing.T) {
	g := newGraphFix(t)
	k1 := g.cap(t, "o1", "c1", "k1", "Mine")
	k2 := g.cap(t, "o1", "c2", "k2", "Another computer's")
	k9 := g.cap(t, "o2", "c9", "k9", "Another owner's")
	e1, e9 := ev("c1", k1), ev("c9", k9)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e1}, mem(k1, e1.EventID)))
	g.export(t, guestO2, req("o2", "c9", []GraphEventExport{e9}, mem(k9, e9.EventID)))
	missing := mustCaptureID(t, "o1", "missing")
	code, res := g.read(t, guestC1, false, GraphEventsReadRequest{OwnerID: "o1", ComputerID: "c1",
		CaptureIDs: []string{k1, k9, k2, missing, g.cap(t, "o1", "c1", "unclaimed", "No claim")},
		EventIDs:   []string{e1.EventID, e9.EventID, "ev-ffffffffffffffffffff"}})
	if code != http.StatusOK {
		t.Fatalf("read: %d", code)
	}
	var states []string
	for _, c := range res.Captures {
		states = append(states, c.State)
	}
	want(t, "capture states", states, "complete", "absent", "absent", "absent", "incomplete")
	var es []string
	for _, e := range res.Events {
		es = append(es, e.EventID+"="+e.State)
	}
	want(t, "event states", es, e1.EventID+"=found", e9.EventID+"=unknown", "ev-ffffffffffffffffffff=unknown")
	if res.Events[0].Members != 1 {
		t.Fatalf("members %d", res.Events[0].Members)
	}
	// Stats count the body's owner only, and a guest cannot name another.
	_, res = g.read(t, guestC1, false, GraphEventsReadRequest{OwnerID: "o1", ComputerID: "c1", Stats: true})
	if res.Stats == nil || res.Stats.Events != 1 || res.Stats.Claims != 1 || res.Stats.Edges != 1 {
		t.Fatalf("stats of o1: %+v", res.Stats)
	}
	if code, _ := g.read(t, guestC1, false, GraphEventsReadRequest{OwnerID: "o2", ComputerID: "c9", Stats: true}); code != http.StatusForbidden {
		t.Fatalf("a guest naming another owner's stats: %d", code)
	}
	if code, _ := g.read(t, guestC1, false, GraphEventsReadRequest{OwnerID: "o1", ComputerID: "c2", Stats: true}); code != http.StatusForbidden {
		t.Fatalf("a guest naming another computer: %d", code)
	}
	code, res = g.read(t, "", true, GraphEventsReadRequest{OwnerID: "o2", ComputerID: "c9", Stats: true})
	if code != http.StatusOK || res.Stats == nil || res.Stats.Events != 1 || res.Stats.Claims != 1 {
		t.Fatalf("an internal caller's stats of o2: %d %+v", code, res.Stats)
	}
	// More than 5,000 ids is a 400.
	ids := make([]string, 5001)
	for i := range ids {
		ids[i] = fmt.Sprintf("id-%d", i)
	}
	if code, _ := g.read(t, guestC1, false, GraphEventsReadRequest{OwnerID: "o1", ComputerID: "c1", CaptureIDs: ids}); code != http.StatusBadRequest {
		t.Fatalf("5001 ids: %d", code)
	}
}

// F81.
func TestCorroborationAndCountAreTheFixedUnavailableAnswer(t *testing.T) {
	g := newGraphFix(t)
	k1 := g.cap(t, "o1", "c1", "k1", "Mine")
	e1 := ev("c1", k1)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e1}, mem(k1, e1.EventID)))
	_, res := g.read(t, guestC1, false, GraphEventsReadRequest{OwnerID: "o1", ComputerID: "c1", EventIDs: []string{e1.EventID}, Stats: true})
	if len(res.Events) != 1 || res.Events[0].Corroboration != "unavailable: attribution not landed" {
		t.Fatalf("corroboration %+v", res.Events)
	}
	if res.Stats == nil || res.Stats.Count != "unavailable: attribution not landed" {
		t.Fatalf("count %+v", res.Stats)
	}
}

// S5: opened_by is stored at creation, validated as the caller's own capture,
// and immutable.
func TestOpenedByIsStoredOnceAndNeverRewritten(t *testing.T) {
	g := newGraphFix(t)
	capA := g.cap(t, "o1", "c1", "a", "Opener A")
	capB := g.cap(t, "o1", "c1", "b", "Opener B")
	e := ev("c1", capA)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}))
	if got := g.meta(t, evObj(t, "o1", e.EventID))["opened_by"]; got != capA {
		t.Fatalf("opened_by = %v, want %s", got, capA)
	}
	// The same event with another opener: its id is not the formula's for that
	// opener, so it is refused, and the row is not touched.
	eo, _ := outcomes(g.export(t, guestC1, req("o1", "c1", []GraphEventExport{{EventID: e.EventID, OpenedBy: capB, FirstSeen: e.FirstSeen}})))
	want(t, "a different opener", eo, "refused:bad_event_id")
	// A row that disagrees with the formula (hand-made: the only way the
	// check below is reachable) is refused and left as it is, never rewritten.
	forged := eventid.ID("c1", capB)
	obj := objectgraph.Object{CanonicalID: evObj(t, "o1", forged), ObjectKind: "choir.event_projection", OwnerID: "o1",
		Metadata:  json.RawMessage(`{"event_id":"` + forged + `","opened_by":"` + capA + `","headline":"h","first_seen":"2026-12-09T00:00:00Z","recorded_at":"2026-12-09T00:00:00Z","computer_id":"c1"}`),
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	obj.ContentHash = objectgraph.ContentHash(obj.ObjectKind, nil, obj.Metadata)
	if _, err := g.og.InsertObjectIfAbsent(corpusdWriter(context.Background()), obj); err != nil {
		t.Fatal(err)
	}
	eo, _ = outcomes(g.export(t, guestC1, req("o1", "c1", []GraphEventExport{{EventID: forged, OpenedBy: capB, FirstSeen: e.FirstSeen}})))
	want(t, "a row that names another opener", eo, "refused:opener_changed")
	if got := g.meta(t, evObj(t, "o1", forged))["opened_by"]; got != capA {
		t.Fatalf("opened_by was rewritten to %v", got)
	}
	// An opener that is not the caller's own capture is refused at creation.
	foreign := g.cap(t, "o1", "c2", "foreign", "Another computer's")
	eo, _ = outcomes(g.export(t, guestC1, req("o1", "c1", []GraphEventExport{ev("c1", foreign)})))
	want(t, "an opener of another computer", eo, "refused:bad_event_id")
}

// P1.
func TestEveryItemGetsOneOutcomeInOrderAndAStoreFailureIs503(t *testing.T) {
	g := newGraphFix(t)
	a, b := g.cap(t, "o1", "c1", "a", "A"), g.cap(t, "o1", "c1", "b", "B")
	ea, eb := ev("c1", a), ev("c1", b)
	res := g.export(t, guestC1, req("o1", "c1", []GraphEventExport{ea, eb, ea}, mem(a, ea.EventID), mem(b, eb.EventID), mem(a, ea.EventID)))
	if len(res.Events) != 3 || len(res.Memberships) != 3 {
		t.Fatalf("answers %d and %d for 3 and 3 items", len(res.Events), len(res.Memberships))
	}
	for i, id := range []string{ea.EventID, eb.EventID, ea.EventID} {
		if res.Events[i].EventID != id || res.Events[i].Outcome == "" {
			t.Errorf("event %d: %+v", i, res.Events[i])
		}
	}
	for i, id := range []string{a, b, a} {
		if res.Memberships[i].CaptureID != id || res.Memberships[i].Outcome == "" {
			t.Errorf("membership %d: %+v", i, res.Memberships[i])
		}
	}
	eo, mo := outcomes(res)
	want(t, "duplicates in one batch", append(eo, mo...), "written", "written", "existing", "written", "written", "existing")
	// A store failure is a 503, never a 200 with nothing to do.
	c := g.cap(t, "o1", "c1", "c", "C")
	graphStatementHook = func(op string) error {
		if op == "objects_get" {
			return errors.New("injected store failure")
		}
		return nil
	}
	code, body := g.call(t, g.h.HandleGraphEvents, "/internal/platform/graph-events", guestC1, false, req("o1", "c1", nil, mem(c, ea.EventID)))
	if code != http.StatusServiceUnavailable {
		t.Fatalf("store failure: %d %s", code, body)
	}
	graphStatementHook = nil
	// Envelope limits.
	many := make([]GraphEventExport, 1001)
	if code, _ := g.call(t, g.h.HandleGraphEvents, "/internal/platform/graph-events", guestC1, false, req("o1", "c1", many)); code != http.StatusBadRequest {
		t.Fatalf("1001 events: %d", code)
	}
	if code, _ := g.call(t, g.h.HandleGraphEvents, "/internal/platform/graph-events", guestC1, false, req("o1", "c1", nil, make([]GraphMembershipExport, 1001)...)); code != http.StatusBadRequest {
		t.Fatalf("1001 memberships: %d", code)
	}
	if code, _ := g.call(t, g.h.HandleGraphEvents, "/internal/platform/graph-events", guestC1, false, []byte(`{not json`)); code != http.StatusBadRequest {
		t.Fatalf("malformed: %d", code)
	}
}

// F45.
func TestChangedDocHashGivesTwoEventsAndNoJoin(t *testing.T) {
	g := newGraphFix(t)
	// One URL, two captures (a changed doc hash is a new capture id).
	a := g.capture(t, "o1", "c1", "same-url", "Story", "first text", time.Now().UTC().Add(-time.Hour), false).CanonicalID
	b := g.capture(t, "o1", "c1", "same-url-v2", "Story", "changed text", time.Now().UTC().Add(-time.Hour), false).CanonicalID
	ea, eb := ev("c1", a), ev("c1", b)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{ea, eb}, mem(a, ea.EventID), mem(b, eb.EventID)))
	events, claims, edges := g.rows(t)
	if events != 2 || claims != 2 || edges != 2 || ea.EventID == eb.EventID {
		t.Fatalf("events %d claims %d edges %d", events, claims, edges)
	}
}

// F15.
func TestOldGraphEventRowsSurviveEverySweepAndNoRouteDeletesThem(t *testing.T) {
	g := newGraphFix(t)
	opener := g.cap(t, "o1", "c1", "open", "Opener")
	k := g.cap(t, "o1", "c1", "k", "Member")
	e := ev("c1", opener)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}, mem(k, e.EventID)))
	old := "2020-01-01T00:00:00Z"
	for _, q := range []string{
		`UPDATE og_objects SET created_at = '` + old + `', updated_at = '` + old + `' WHERE object_kind IN ('choir.event_projection','choir.event_claim')`,
		`UPDATE og_edges SET created_at = '` + old + `' WHERE kind = 'in_event'`,
	} {
		if _, err := g.store.corpus().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// Every retention and sweep entry the host has: the vector pass (its
	// sweep), the artifact collector (active, no grace), a repeat of every
	// route.
	g.pass(t)
	if _, err := g.svc.RunArtifactGC(context.Background(), ArtifactGCConfig{Mode: ArtifactGCModeActive, Grace: time.Nanosecond, MaxDeletes: 1 << 20, MaxBytes: 1 << 40}); err != nil {
		t.Logf("artifact gc: %v", err)
	}
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}, mem(k, e.EventID)))
	g.read(t, guestC1, false, GraphEventsReadRequest{OwnerID: "o1", ComputerID: "c1", CaptureIDs: []string{k}, EventIDs: []string{e.EventID}, Stats: true})
	events, claims, edges := g.rows(t)
	if events != 1 || claims != 1 || edges != 1 {
		t.Fatalf("after the sweeps: %d %d %d", events, claims, edges)
	}
	if n := g.n(t, `og_objects WHERE object_kind IN ('choir.event_projection','choir.event_claim') AND tombstone`) + g.n(t, `og_edges WHERE kind = 'in_event' AND tombstone`); n != 0 {
		t.Fatalf("%d rows tombstoned", n)
	}
	// A guest does not write the kinds through the generic routes.
	obj := objectgraph.Object{CanonicalID: evObj(t, "o1", "ev-aaaaaaaaaaaaaaaaaaaa"), ObjectKind: "choir.event_projection", OwnerID: "o1", Metadata: json.RawMessage(`{}`)}
	obj.ContentHash = objectgraph.ContentHash(obj.ObjectKind, nil, obj.Metadata)
	raw, _ := json.Marshal(obj)
	r := httptest.NewRequest(http.MethodPut, "/internal/platform/objects", bytes.NewReader(raw))
	r.RemoteAddr = guestC1 + ":40000"
	rec := httptest.NewRecorder()
	g.h.HandleObjects(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a guest PUT of an event object: %d", rec.Code)
	}
}

// F74.
func TestPurgeIsOwnerScopedPagedAndRerunnableAfterACrashAtEveryStep(t *testing.T) {
	for step := 0; step <= 4; step++ {
		t.Run(fmt.Sprintf("crash after step %d", step), func(t *testing.T) {
			g := newGraphFix(t)
			oldPage := graphPurgePage
			graphPurgePage = 20 // the claim list pages (an event with 120 members)
			t.Cleanup(func() { graphPurgePage = oldPage })
			seed := func(owner, computer, guest string, n int) {
				opener := g.cap(t, owner, computer, "open", "Opener")
				e := ev(computer, opener)
				var ms []GraphMembershipExport
				for i := 0; i < n; i++ {
					ms = append(ms, mem(g.cap(t, owner, computer, fmt.Sprintf("m%d", i), "Member"), e.EventID))
				}
				res := g.export(t, guest, req(owner, computer, []GraphEventExport{e}, ms...))
				if _, mo := outcomes(res); len(mo) != n || mo[n-1] != "written" {
					t.Fatalf("seed %s: %v", owner, mo)
				}
			}
			seed("o1", "c1", guestC1, 120)
			seed("o2", "c9", guestO2, 3)
			ctx := context.Background()
			if step > 0 {
				graphPurgeStepHook = func(s int) error {
					if s == step {
						return errors.New("crash")
					}
					return nil
				}
				if _, err := g.svc.PurgeAccountData(ctx, "o1", []string{"c1"}, acctOld, acctNow); err == nil || !strings.Contains(err.Error(), "crash") {
					t.Fatalf("the crash at step %d was not reported: %v", step, err)
				}
				graphPurgeStepHook = nil
				if step <= 2 { // claims are still listable until step 3 finishes
					if n := g.n(t, `og_objects WHERE object_kind = 'choir.event_claim' AND owner_id = 'o1'`); n != 120 {
						t.Fatalf("after a crash at step %d: %d claims", step, n)
					}
				}
			}
			c, err := g.svc.PurgeAccountData(ctx, "o1", []string{"c1"}, acctOld, acctNow)
			if err != nil {
				t.Fatalf("rerun: %v", err)
			}
			if step == 0 && (c.GraphClaimsDeleted != 120 || c.GraphEdgesDeleted != 120 || c.GraphEventsDeleted != 1) {
				t.Fatalf("counts: %+v", c)
			}
			for _, q := range []string{
				`og_objects WHERE owner_id = 'o1' AND object_kind IN ('choir.event_claim','choir.event_projection')`,
			} {
				if n := g.n(t, q); n != 0 {
					t.Fatalf("%d rows remain of %s", n, q)
				}
			}
			if c.RemainingByKind["choir.event_claim"] != 0 || c.RemainingByKind["choir.event_projection"] != 0 {
				t.Fatalf("remaining by kind: %v", c.RemainingByKind)
			}
			events, claims, edges := g.rows(t)
			if events != 1 || claims != 3 || edges != 3 {
				t.Fatalf("owner o2 changed: %d %d %d", events, claims, edges)
			}
		})
	}
}

// F82: a pin of a known gap, not a guarantee. An export that arrives between
// the purge's steps (a computer restarted during the grace) re-creates an
// edge: PutEdge is an upsert. The delete flow stops the computers at the
// request; the precondition of the purge is that none restarts.
func TestAnExportRacingPurgeRecreatesAnEdgeAKnownGap(t *testing.T) {
	g := newGraphFix(t)
	opener := g.cap(t, "o1", "c1", "open", "Opener")
	k := g.cap(t, "o1", "c1", "k", "Member")
	e := ev("c1", opener)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}, mem(k, e.EventID)))
	graphPurgeStepHook = func(step int) error {
		if step == 2 { // the edges are gone, the claims are not
			if _, mo := outcomes(g.export(t, guestC1, req("o1", "c1", nil, mem(k, e.EventID)))); len(mo) != 1 || mo[0] != "existing" {
				t.Errorf("the racing export: %v", mo)
			}
		}
		return nil
	}
	if _, err := g.svc.PurgeAccountData(context.Background(), "o1", []string{"c1"}, acctOld, acctNow); err != nil {
		t.Fatal(err)
	}
	if n := g.n(t, `og_edges WHERE kind = 'in_event'`); n != 1 {
		t.Fatalf("%d edges: the pin expects the racing export's edge to remain (a named gap, docs/design/graph-event-identity-2026-12-09.md section 8)", n)
	}
}

// F24: the ready list names the event OBJECT id, and the new routes change
// nothing else in it.
func TestReadyListNamesTheEventObjectIDOfAJoinedCapture(t *testing.T) {
	g := newGraphFix(t)
	now := time.Now().UTC()
	g.capture(t, "o1", "c1", "q", "Treaty", "quorum valdoria amber treaty ratified", now.Add(-time.Hour), false)
	n1 := g.capture(t, "o1", "c1", "n1", "Treaty again", "quorum valdoria amber treaty ratified today", now.Add(-2*time.Hour), false).CanonicalID
	g.pass(t)
	e := ev("c1", n1)
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}, mem(n1, e.EventID)))
	res := g.ready(t, readyReq(5))
	found := false
	for _, c := range res.Ready.Captures {
		for _, n := range c.Neighbours {
			if n.CaptureID == n1 {
				found = true
				if n.EventID != evObj(t, "o1", e.EventID) {
					t.Fatalf("EventID = %q, want the object id %q", n.EventID, evObj(t, "o1", e.EventID))
				}
			}
		}
	}
	if !found {
		t.Fatalf("n1 is nobody's neighbour: %+v", res.Ready)
	}
}

// F16.
func TestNeighboursWithoutScopeAreByteIdenticalAndAnUnknownScopeIs400(t *testing.T) {
	g := newGraphFix(t)
	now := time.Now().UTC()
	a := g.capture(t, "o1", "c1", "a", "A", "quorum valdoria amber treaty ratified", now.Add(-time.Hour), false).CanonicalID
	g.capture(t, "o1", "c1", "b", "B", "quorum valdoria harvest", now.Add(-2*time.Hour), false)
	g.pass(t)
	post := func(body CaptureNeighboursRequest) (int, []byte) {
		return g.call(t, g.h.HandleCaptureNeighbours, "/internal/platform/captures/neighbours", guestC1, false, body)
	}
	code, raw := post(CaptureNeighboursRequest{OwnerID: "o1", ComputerID: "c1", CaptureIDs: []string{a}})
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, raw)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"scope", "incomplete_ids", "graph_events"} {
		if _, ok := m[k]; ok {
			t.Errorf("the computer-scope answer gained %q", k)
		}
	}
	for _, list := range m["neighbours"].(map[string]any) {
		for _, n := range list.([]any) {
			if len(n.(map[string]any)) != 2 {
				t.Errorf("a neighbour carries %v, want capture_id and score only", n)
			}
		}
	}
	// The literal bytes of the neighbour entries are the old shape.
	if !regexp.MustCompile(`"neighbours":\{"[^"]+":\[\{"capture_id":"[^"]+","score":[0-9.e-]+\}`).Match(raw) {
		t.Fatalf("the neighbour bytes changed: %s", raw)
	}
	for _, scope := range []string{"owner ", "Owner", "computer", "all", "x"} {
		if code, _ := post(CaptureNeighboursRequest{OwnerID: "o1", ComputerID: "c1", Scope: scope, CaptureIDs: []string{a}}); code != http.StatusBadRequest {
			t.Errorf("scope %q: %d, want 400", scope, code)
		}
	}
	code, raw = post(CaptureNeighboursRequest{OwnerID: "o1", ComputerID: "c1", Scope: "owner", CaptureIDs: []string{a}})
	var res CaptureNeighboursResponse
	if code != http.StatusOK || json.Unmarshal(raw, &res) != nil || res.Scope != "owner" {
		t.Fatalf("owner scope: %d %s", code, raw)
	}
	// The ready list is a computer-scope answer.
	if code, _ := post(CaptureNeighboursRequest{OwnerID: "o1", ComputerID: "c1", Scope: "owner", Ready: true, CaptureIDs: []string{a}}); code != http.StatusBadRequest {
		t.Errorf("owner scope with the ready list: %d, want 400", code)
	}
}

// ownerNeighbours is the owner-scope answer of one guest.
func (g *graphFix) ownerNeighbours(t *testing.T, from, owner, computer string, ids ...string) CaptureNeighboursResponse {
	t.Helper()
	code, raw := g.call(t, g.h.HandleCaptureNeighbours, "/internal/platform/captures/neighbours", from, false,
		CaptureNeighboursRequest{OwnerID: owner, ComputerID: computer, Scope: "owner", CaptureIDs: ids, Limit: 20})
	var res CaptureNeighboursResponse
	if code != http.StatusOK || json.Unmarshal(raw, &res) != nil {
		t.Fatalf("owner neighbours: %d %s", code, raw)
	}
	return res
}

// F22, F39 and the inline events.
func TestOwnerScopeNeighboursCrossComputersOfOneOwnerAndNeverOwners(t *testing.T) {
	g := newGraphFix(t)
	now := time.Now().UTC()
	text := "quorum valdoria amber treaty ratified"
	q := g.capture(t, "o1", "c1", "q", "Treaty", text, now.Add(-time.Hour), false).CanonicalID
	far := g.capture(t, "o1", "c2", "far", "Treaty from the other computer", text+" today", now.Add(-2*time.Hour), false).CanonicalID
	g.capture(t, "o2", "c9", "stranger", "Treaty of a stranger", text, now.Add(-2*time.Hour), false)
	g.pass(t)
	e := ev("c2", far)
	g.export(t, guestC2, req("o1", "c2", []GraphEventExport{e}, mem(far, e.EventID)))
	// An event of the stranger: it never shows up for o1.
	strangerCap := mustCaptureID(t, "o2", "stranger")
	es := ev("c9", strangerCap)
	g.export(t, guestO2, req("o2", "c9", []GraphEventExport{es}, mem(strangerCap, es.EventID)))

	res := g.ownerNeighbours(t, guestC1, "o1", "c1", q)
	list := res.Neighbours[q]
	if len(list) != 1 || list[0].CaptureID != far {
		t.Fatalf("neighbours of q: %+v (want the other computer's capture only, never o2's)", list)
	}
	if list[0].EventID != e.EventID {
		t.Fatalf("neighbour event %q, want the guest form %q", list[0].EventID, e.EventID)
	}
	gev, ok := res.GraphEvents[e.EventID]
	if !ok || len(res.GraphEvents) != 1 || gev.EventID != e.EventID || gev.Headline != "Treaty from the other computer" || gev.Members != 1 || gev.FirstSeen == "" || gev.LastSeen == "" {
		t.Fatalf("graph events: %+v", res.GraphEvents)
	}
	if !regexp.MustCompile(`^ev-[0-9a-f]{20}$`).MatchString(e.EventID) || strings.Contains(list[0].EventID, "obj:") {
		t.Fatal("an object id leaked as a key")
	}
	if res.Scope != "owner" || len(res.IncompleteIDs) != 0 {
		t.Fatalf("scope %q incomplete %v", res.Scope, res.IncompleteIDs)
	}
	// The edge ends are object ids (F39).
	var from, to string
	if err := g.store.corpus().QueryRow(`SELECT from_id, to_id FROM og_edges WHERE kind = 'in_event' AND from_id = ?`, far).Scan(&from, &to); err != nil ||
		from != far || to != evObj(t, "o1", e.EventID) {
		t.Fatalf("edge ends %q %q %v", from, to, err)
	}
	// The stranger's guest sees only its own owner.
	if r := g.ownerNeighbours(t, guestO2, "o2", "c9", strangerCap); len(r.Neighbours[strangerCap]) != 0 {
		t.Fatalf("o2 was offered %+v", r.Neighbours[strangerCap])
	}
}

// F39 (the round trip): export, neighbours, read, in one key form.
func TestEventKeysRoundTripExportNeighboursRead(t *testing.T) {
	g := newGraphFix(t)
	now := time.Now().UTC()
	text := "quorum valdoria amber treaty ratified"
	a := g.capture(t, "o1", "c1", "a", "A", text, now.Add(-time.Hour), false).CanonicalID
	b := g.capture(t, "o1", "c2", "b", "B", text+" again", now.Add(-time.Hour), false).CanonicalID
	g.pass(t)
	e := ev("c2", b)
	g.export(t, guestC2, req("o1", "c2", []GraphEventExport{e}, mem(b, e.EventID)))
	res := g.ownerNeighbours(t, guestC1, "o1", "c1", a)
	if len(res.Neighbours[a]) != 1 || res.Neighbours[a][0].EventID != e.EventID {
		t.Fatalf("%+v", res.Neighbours[a])
	}
	_, rd := g.read(t, guestC2, false, GraphEventsReadRequest{OwnerID: "o1", ComputerID: "c2", EventIDs: []string{res.Neighbours[a][0].EventID}})
	if len(rd.Events) != 1 || rd.Events[0].State != "found" || rd.Events[0].EventID != e.EventID {
		t.Fatalf("read of the neighbour's event: %+v", rd.Events)
	}
}

// F19: statements are per chunk of ids, never per neighbour.
func TestOwnerScopeNeighboursAreChunkedStatementsNotPerNeighbour(t *testing.T) {
	g := newGraphFix(t)
	now := time.Now().UTC()
	var ids []string
	for i := 0; i < 12; i++ {
		ids = append(ids, g.capture(t, "o1", "c1", fmt.Sprintf("n%d", i), "T", fmt.Sprintf("quorum valdoria amber treaty %d", i), now.Add(-time.Hour), false).CanonicalID)
	}
	opener := ids[0]
	e := ev("c1", opener)
	var ms []GraphMembershipExport
	for _, id := range ids {
		ms = append(ms, mem(id, e.EventID))
	}
	g.export(t, guestC1, req("o1", "c1", []GraphEventExport{e}, ms...))
	g.pass(t)
	count := map[string]int{}
	graphStatementHook = func(op string) error { count[op]++; return nil }
	res := g.ownerNeighbours(t, guestC1, "o1", "c1", ids...)
	graphStatementHook = nil
	neighbours := 0
	for _, l := range res.Neighbours {
		neighbours += len(l)
	}
	if neighbours < 100 {
		t.Fatalf("only %d neighbour entries; the fixture does not exercise the point", neighbours)
	}
	if count["edges_list"] != 1 || count["objects_get"] != 1 || count["events_members"] != 1 {
		t.Fatalf("statements %v for %d neighbour entries over %d distinct ids, want one of each", count, neighbours, len(ids))
	}
	// Chunked at graphEdgeChunk ids a statement.
	old := graphEdgeChunk
	graphEdgeChunk = 5
	t.Cleanup(func() { graphEdgeChunk = old })
	count = map[string]int{}
	graphStatementHook = func(op string) error { count[op]++; return nil }
	g.ownerNeighbours(t, guestC1, "o1", "c1", ids...)
	graphStatementHook = nil
	if count["edges_list"] != 3 { // 12 distinct neighbour ids in chunks of 5
		t.Fatalf("edge statements %d, want 3 for 12 ids in chunks of 5", count["edges_list"])
	}
}

// F40 (host half): the bounded answer.
func TestNeighboursAnswerIsBoundedAndListsTheRest(t *testing.T) {
	g := newGraphFix(t)
	now := time.Now().UTC()
	var ids []string
	for i := 0; i < 6; i++ {
		ids = append(ids, g.capture(t, "o1", "c1", fmt.Sprintf("n%d", i), "T", fmt.Sprintf("quorum valdoria amber treaty %d", i), now.Add(-time.Hour), false).CanonicalID)
	}
	// Each capture its own event, so each asked id adds one event.
	var events []GraphEventExport
	var ms []GraphMembershipExport
	for _, id := range ids {
		e := ev("c1", id)
		events = append(events, e)
		ms = append(ms, mem(id, e.EventID))
	}
	g.export(t, guestC1, req("o1", "c1", events, ms...))
	g.pass(t)
	full := g.ownerNeighbours(t, guestC1, "o1", "c1", ids...)
	if len(full.IncompleteIDs) != 0 || len(full.Neighbours) != 6 {
		t.Fatalf("unbounded: %d answered, incomplete %v", len(full.Neighbours), full.IncompleteIDs)
	}
	check := func(name string, res CaptureNeighboursResponse) {
		t.Helper()
		// Request order: the answered ids are a prefix, the rest are listed, none both.
		answered := 0
		for i, id := range ids {
			_, has := res.Neighbours[id]
			inc := false
			for _, x := range res.IncompleteIDs {
				inc = inc || x == id
			}
			if has == inc {
				t.Fatalf("%s bound: %s answered=%v incomplete=%v", name, id, has, inc)
			}
			if has {
				answered++
				if answered != i+1 {
					t.Fatalf("%s bound: the answers are not a prefix of the request order", name)
				}
			}
		}
		for _, list := range res.Neighbours {
			for _, n := range list {
				if n.EventID != "" {
					if _, ok := res.GraphEvents[n.EventID]; !ok {
						t.Fatalf("%s bound: neighbour event %s has no graph_events entry", name, n.EventID)
					}
				}
			}
		}
	}
	// Events: each id's neighbours are 5 events; the second id adds a sixth.
	oldEv := graphNeighboursMaxEvents
	graphNeighboursMaxEvents = 5
	res := g.ownerNeighbours(t, guestC1, "o1", "c1", ids...)
	graphNeighboursMaxEvents = oldEv
	if len(res.Neighbours) != 1 || len(res.IncompleteIDs) != 5 || len(res.GraphEvents) != 5 {
		t.Fatalf("event bound: %d answered, incomplete %v, %d events", len(res.Neighbours), res.IncompleteIDs, len(res.GraphEvents))
	}
	check("events", res)
	// Bytes: some bound answers a prefix and lists the rest.
	oldBytes := graphNeighboursMaxBytes
	defer func() { graphNeighboursMaxBytes = oldBytes }()
	hit := false
	for b := 300; b <= 30000 && !hit; b += 300 {
		graphNeighboursMaxBytes = b
		r := g.ownerNeighbours(t, guestC1, "o1", "c1", ids...)
		if len(r.IncompleteIDs) > 0 && len(r.Neighbours) > 0 {
			check("bytes", r)
			hit = true
		}
	}
	if !hit {
		t.Fatal("no byte bound produced a partial answer")
	}
}

// F42.
func TestOwnerPoolOverTheExactCapAnswersApproximate(t *testing.T) {
	g := newGraphFix(t)
	now := time.Now().UTC()
	var ids []string
	for i := 0; i < 8; i++ {
		ids = append(ids, g.capture(t, "o1", []string{"c1", "c2"}[i%2], fmt.Sprintf("n%d", i), "T", fmt.Sprintf("quorum valdoria amber treaty %d", i), now.Add(-time.Hour), false).CanonicalID)
	}
	g.pass(t)
	old := vectorExactMaxRows
	vectorExactMaxRows = 5 // c1 holds 4 of the 8 (exact by itself); the owner pool is 8
	defer func() { vectorExactMaxRows = old }()
	res := g.ownerNeighbours(t, guestC1, "o1", "c1", ids[0])
	if res.State != "approximate" || len(res.Neighbours[ids[0]]) == 0 {
		t.Fatalf("state %q, neighbours %v", res.State, res.Neighbours)
	}
}

// F62.
func TestGetObjectsIsChunked(t *testing.T) {
	g := newGraphFix(t)
	a := g.cap(t, "o1", "c1", "a", "A")
	ids := make([]string, 66000)
	for i := range ids {
		ids[i] = fmt.Sprintf("obj:choir.web_capture:o1:absent-%d", i)
	}
	ids[40000] = a
	count := 0
	graphStatementHook = func(op string) error {
		if op == "objects_get" {
			count++
		}
		return nil
	}
	got, err := g.og.GetObjects(context.Background(), ids)
	graphStatementHook = nil
	if err != nil || len(got) != 1 || got[a].CanonicalID != a {
		t.Fatalf("66,000 ids: %d found, %v", len(got), err)
	}
	if count != 66 {
		t.Fatalf("%d statements for 66,000 ids, want 66 chunks of 1,000", count)
	}
}

// F79.
func TestEdgeListReachingItsLimitIsAnErrorNotACut(t *testing.T) {
	g := newGraphFix(t)
	ctx := context.Background()
	put := func(from, to string) {
		id, err := objectgraph.BuildEdgeID(from, to, "in_event", json.RawMessage(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		if err := g.og.InsertEdgeIfAbsent(ctx, objectgraph.Edge{EdgeID: id, FromID: from, ToID: to, Kind: "in_event", Metadata: json.RawMessage(`{}`), CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for i := 0; i < 1000; i++ {
		id := fmt.Sprintf("obj:choir.web_capture:o1:c-%d", i)
		ids = append(ids, id)
		put(id, "obj:choir.event_projection:o1:e1")
	}
	edges, err := g.og.ListEdgesFromAnyChecked(ctx, ids, "in_event")
	if err != nil || len(edges) != 1000 {
		t.Fatalf("1,000 edges for 1,000 ids: %d %v", len(edges), err)
	}
	put(ids[0], "obj:choir.event_projection:o1:e2") // 1,001 edges for 1,000 ids
	if _, err := g.og.ListEdgesFromAnyChecked(ctx, ids, "in_event"); err == nil {
		t.Fatal("1,001 edges for 1,000 ids was read as complete")
	}
	// More ids than one chunk are several statements and all of their edges.
	more := append(append([]string{}, ids[1:]...), "obj:choir.web_capture:o1:extra")
	put("obj:choir.web_capture:o1:extra", "obj:choir.event_projection:o1:e1")
	old := graphEdgeChunk
	graphEdgeChunk = 400
	defer func() { graphEdgeChunk = old }()
	if _, err := g.og.ListEdgesFromAnyChecked(ctx, more, "in_event"); err != nil {
		t.Fatalf("a chunked read: %v", err)
	}
	// The route errors rather than answering a cut list.
	graphEdgeChunk = 2
	now := time.Now().UTC()
	q := g.capture(t, "o1", "c1", "q", "T", "quorum valdoria amber treaty", now.Add(-time.Hour), false).CanonicalID
	n1 := g.capture(t, "o1", "c2", "n1", "T", "quorum valdoria amber treaty one", now.Add(-time.Hour), false).CanonicalID
	g.pass(t)
	put(n1, "obj:choir.event_projection:o1:e1")
	put(n1, "obj:choir.event_projection:o1:e2")
	put(n1, "obj:choir.event_projection:o1:e3") // 3 edges from 1 id: the chunk's limit (2+... ) is reached
	graphEdgeChunk = 1
	code, _ := g.call(t, g.h.HandleCaptureNeighbours, "/internal/platform/captures/neighbours", guestC1, false,
		CaptureNeighboursRequest{OwnerID: "o1", ComputerID: "c1", Scope: "owner", CaptureIDs: []string{q}})
	if code != http.StatusInternalServerError {
		t.Fatalf("a cut edge list answered %d, want 500", code)
	}
}
