package platform

// Failure list: identity checked too late, invalid evidence accepted or served,
// retries rewind a head, CAS loses an update, pagination leaks revoked events,
// or an account purge removes global history.
import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/eventid"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestEventProjection(t *testing.T) {
	f, _ := editionFixture(t)
	svc := f.svc
	ctx := t.Context()
	svc.relationTier = func(id string) (bool, error) { return id == "paper", nil }
	h := NewHandler(svc)
	now := time.Now().UTC()
	e := types.EventProjection{SchemaVersion: types.EventProjectionSchemaV1, ComputerID: "paper", Title: "Harbor", BeatSlug: "world", SourceCaptureIDs: []string{"cap"}, StoryDocumentIDs: []string{"story"}, FirstSeenAt: now, UpdatedAt: now, Status: "published"}
	e.EventID = eventid.ID("paper", "cap")
	post := func(owner string, v any, want int) string {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"owner_id": owner, "computer_id": "paper", "projection": v})
		r := httptest.NewRequest("POST", types.EventProjectionPath, bytes.NewReader(raw))
		r.Header.Set("X-Internal-Caller", "true")
		w := httptest.NewRecorder()
		h.HandleEventProjection(w, r)
		if w.Code != want {
			t.Fatalf("post %d want %d %s", w.Code, want, w.Body)
		}
		var out struct {
			ID string `json:"projection_id"`
		}
		json.Unmarshal(w.Body.Bytes(), &out)
		return out.ID
	}
	get := func(q string, n int) []types.EventProjection {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", types.InternalEventsPath+"?"+q, nil)
		r.Header.Set("X-Internal-Caller", "true")
		h.HandleInternalEvents(w, r)
		var page types.EventPage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Events) != n {
			t.Fatalf("get %s %d %s want %d", q, w.Code, w.Body, n)
		}
		return page.Events
	}
	const owner = "paper-owner"
	post("other", map[string]int{"unexpected": 1}, 403)
	post(owner, map[string]int{"unexpected": 1}, 400)
	post(owner, e, 400)
	public := string(mustJSONRaw(map[string]string{"access_policy_json": `{"visibility":"public"}`}))
	og := svc.ogStore()
	for id, kind := range map[string]string{"cap": "choir.web_capture", "story": "choir.publication_version"} {
		if err := og.PutBatch(ctx, objectgraph.Batch{Objects: []objectgraph.Object{
			{CanonicalID: id, ObjectKind: objectgraph.ObjectKind(kind), OwnerID: owner, Metadata: json.RawMessage("{}")},
			{CanonicalID: id + "-policy", ObjectKind: "choir.publication_policy", OwnerID: owner, Metadata: json.RawMessage(public)}},
			Edges: []objectgraph.Edge{{EdgeID: id + "-policy-edge", FromID: id, ToID: id + "-policy", Kind: "has_policy", Metadata: json.RawMessage("{}")}}}); err != nil {
			t.Fatal(err)
		}
	}
	a := post(owner, e, 200)
	if a == "" || post(owner, e, 200) != a {
		t.Fatal("replay")
	}
	b := e
	b.Title = "Updated"
	b.PredecessorID = a
	post(owner, b, 200)
	post(owner, e, 200)
	b.Title = "Stale"
	post(owner, b, 409)
	if get("event_id="+e.EventID, 1)[0].Title != "Updated" {
		t.Fatal("rewound")
	}
	c := e
	c.EventID = eventid.ID("paper", "other")
	c.BeatSlug = "local"
	post(owner, c, 200)
	first, err := svc.publicEvents(ctx, 1, "", "", "")
	if err != nil || len(first.Events) != 1 || first.NextCursor == "" {
		t.Fatal(first, err)
	}
	if get("cursor="+first.NextCursor, 1)[0].EventID == first.Events[0].EventID {
		t.Fatal("cursor repeated first event")
	}
	get("limit=1", 1)
	get("beat=local", 1)
	get("beat=foreign", 0)
	if err := svc.purgeGraphEvents(ctx, og, owner, &AccountPurgeCounts{}); err != nil {
		t.Fatal(err)
	}
	get("", 2)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := svc.store.corpus().ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE og_objects SET tombstone=true WHERE canonical_id=?", eventHeadPrefix+c.EventID)
	get("", 1)
	exec("UPDATE og_objects SET tombstone=false WHERE canonical_id=?", eventHeadPrefix+c.EventID)
	for _, id := range []string{"cap", "story"} {
		check := func() { t.Helper(); post(owner, e, 400); get("", 0); get("event_id="+e.EventID, 0) }
		for _, meta := range []string{"{", "{}", `{"access_policy_json":"{\"visibility\":\"private\"}"}`} {
			exec("UPDATE og_objects SET metadata=? WHERE canonical_id=?", meta, id+"-policy")
			check()
		}
		exec("UPDATE og_objects SET metadata=? WHERE canonical_id=?", public, id+"-policy")
		for _, key := range []string{id, id + "-policy"} {
			exec("UPDATE og_objects SET tombstone=true WHERE canonical_id=?", key)
			check()
			exec("UPDATE og_objects SET tombstone=false WHERE canonical_id=?", key)
		}
		exec("UPDATE og_edges SET tombstone=true WHERE from_id=?", id)
		check()
		exec("UPDATE og_edges SET tombstone=false WHERE from_id=?", id)
		exec("UPDATE og_edges SET to_id=? WHERE from_id=?", "missing", id)
		check()
		exec("UPDATE og_edges SET to_id=? WHERE from_id=?", id+"-policy", id)
		get("", 2)
	}
	for i := 0; i < 99; i++ {
		c.EventID = fmt.Sprintf("wm:capture:outcome:%d", i)
		post(owner, c, 200)
	}
	get("", 30)
	get("limit=999", 100)

}
