package platform

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/siterelay"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// P3 with the binding proved, not assumed (review of lane relay-story-routes,
// blocking 2). The real relay and ingress stand in front of the real handlers
// over a real store (the related-story lab). Two guests: site-a's is the paper
// (owner paper-owner, computer computer-paper, platform tier); site-b's is an
// ordinary computer (owner-b, computer-b, not platform tier). The failure list:
//
//  1. the bound platform computer writes verdicts, relations, entities, and
//     reads candidates, through the door, with the row present afterwards;
//  2. site-b's guest naming the PLATFORM owner and computer, with and without a
//     forged internal marker and pair, is refused by the binding's own message
//     ("internal caller required") on all four routes and writes nothing;
//  3. site-b's guest naming itself writes verdicts under owner-b only, and is
//     refused the three platform-tier routes by the service's tier message;
//  4. the bound platform computer naming another owner's story or entity writes
//     nothing (the ids are rebound to the bound owner).

type storyChain struct {
	l      *relatedLab
	relays map[string]string
}

func newStoryChain(t *testing.T) *storyChain {
	t.Helper()
	restore := guestident.SetIngressIPForTest(net.ParseIP("127.0.0.1"))
	t.Cleanup(restore)
	l := newRealisticLab(t)
	l.svc.relationTier = func(computerID string) (bool, error) { return computerID == labComputer, nil }
	h := NewHandler(l.svc)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{
		"site-a/127.0.0.1": {Found: true, UserID: labOwner, ComputerID: labComputer},
		"site-b/127.0.0.1": {Found: true, UserID: "owner-b", ComputerID: "computer-b"},
	}); err != nil {
		t.Fatal(err)
	}
	srv := server.NewServer("corpusd", "0")
	RegisterRoutes(srv, h)
	front := httptest.NewServer(srv)
	t.Cleanup(front.Close)
	reg := fakeSites{}
	keys := map[string]ed25519.PrivateKey{}
	for _, id := range []string{"site-a", "site-b"} {
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		keys[id] = priv
		reg[id] = siterelay.Site{ID: id, KeyID: siterelay.KeyID(pub), State: "active"}
	}
	ing, err := siterelay.NewIngressHandler(siterelay.IngressConfig{Service: 8086, Backend: strings.TrimPrefix(front.URL, "http://"), Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	ingest := httptest.NewServer(ing)
	t.Cleanup(ingest.Close)
	c := &storyChain{l: l, relays: map[string]string{}}
	for id := range reg {
		rh, err := siterelay.NewRelayHandler(siterelay.RelayConfig{Service: 8086, HomeAddr: strings.TrimPrefix(ingest.URL, "http://"), Signer: siterelay.Signer{SiteID: id, Key: keys[id]}})
		if err != nil {
			t.Fatal(err)
		}
		rs := httptest.NewServer(rh)
		t.Cleanup(rs.Close)
		c.relays[id] = rs.URL
	}
	return c
}

func (c *storyChain) post(t *testing.T, site, path string, v any, marker bool) (int, string) {
	t.Helper()
	b, _ := json.Marshal(v)
	req, err := http.NewRequest("POST", c.relays[site]+path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if marker {
		req.Header.Set("X-Internal-Caller", "true")
		req.Header.Set(guestident.HeaderSite, "site-a")
		req.Header.Set(guestident.HeaderGuest, "site-a/127.0.0.1")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

const bindingRefusal = `"internal caller required"`

func (c *storyChain) verdictRow(owner, key string) bool {
	_, err := c.l.svc.ogStore().GetObject(context.Background(), supportJudgementID(owner, key))
	return err == nil
}

func oneVerdict(key string) []types.StoryVerdict {
	return []types.StoryVerdict{{Key: key, Verdict: types.SupportSupported, Judge: "judge-1"}}
}

func TestTheBoundPlatformComputerWritesTheStoryRowsThroughTheDoor(t *testing.T) {
	c := newStoryChain(t)
	l := c.l
	a := l.publish("doc-a", 1, "Vucic concedes", l.capture("https://wire.example/a", "", "Vucic conceded the election"))
	b := l.publish("doc-b", 1, "Opposition claims win", l.capture("https://other.example/b", "", "The opposition claimed victory"))

	if code, body := c.post(t, "site-a", types.StoryVerdictsPath, types.StoryVerdictsRequest{OwnerID: labOwner, ComputerID: labComputer, Verdicts: oneVerdict("pair-1")}, true); code != http.StatusOK {
		t.Fatalf("verdicts: %d %s", code, body)
	}
	if !c.verdictRow(labOwner, "pair-1") {
		t.Fatal("the verdict row is not under the bound owner")
	}
	if code, body := c.post(t, "site-a", types.StoryRelationsPath, l.relateReq(types.StoryRelationSameIncident, a, b), true); code != http.StatusOK || !strings.Contains(body, `"recorded":1`) {
		t.Fatalf("relations: %d %s", code, body)
	}
	if got := l.relatedStoryEdges(a.PublicationID); len(got) != 1 {
		t.Fatalf("%d related_story edges, want 1", len(got))
	}
	vucic := newEntity("Aleksandar Vucic", types.EntityTypePerson, types.EntityRoleCentral)
	if code, body := c.post(t, "site-a", types.StoryEntitiesPath, l.entitiesReq(a, vucic), true); code != http.StatusOK || !strings.Contains(body, `"recorded":1`) {
		t.Fatalf("entities: %d %s", code, body)
	}
	if row, ok := l.entityRow(labOwner, vucic.EntityID); !ok || row.OwnerID != labOwner {
		t.Fatalf("entity row = %+v (found %v)", row, ok)
	}
	if got := l.mentionEdges(a.PublicationID, true); len(got) != 1 {
		t.Fatalf("%d mentions_entity edges, want 1", len(got))
	}
	code, body := c.post(t, "site-a", types.StoryEntityCandidatesPath, types.EntityCandidatesRequest{OwnerID: labOwner, ComputerID: labComputer, Title: "Vucic concedes", Text: "Aleksandar Vucic conceded the election."}, false)
	var cand types.EntityCandidatesResponse
	if code != http.StatusOK || json.Unmarshal([]byte(body), &cand) != nil {
		t.Fatalf("candidates: %d %s", code, body)
	}
	found := false
	for _, e := range cand.Candidates {
		if e.EntityID == vucic.EntityID {
			found = true
		}
	}
	if !found {
		t.Fatalf("candidates did not offer the entity just written: %s", body)
	}
}

func TestAnotherSitesGuestCannotWriteAsThePlatformOwner(t *testing.T) {
	c := newStoryChain(t)
	l := c.l
	a := l.publish("doc-a", 1, "Vucic concedes", l.capture("https://wire.example/a", "", "Vucic conceded the election"))
	b := l.publish("doc-b", 1, "Opposition claims win", l.capture("https://other.example/b", "", "The opposition claimed victory"))
	vucic := newEntity("Aleksandar Vucic", types.EntityTypePerson, types.EntityRoleCentral)
	bodies := map[string]any{
		types.StoryVerdictsPath:         types.StoryVerdictsRequest{OwnerID: labOwner, ComputerID: labComputer, Verdicts: oneVerdict("forged")},
		types.StoryRelationsPath:        l.relateReq(types.StoryRelationSameIncident, a, b),
		types.StoryEntitiesPath:         l.entitiesReq(a, vucic),
		types.StoryEntityCandidatesPath: types.EntityCandidatesRequest{OwnerID: labOwner, ComputerID: labComputer, Title: "t", Text: "x"},
	}
	for path, body := range bodies {
		for _, marker := range []bool{false, true} {
			code, resp := c.post(t, "site-b", path, body, marker)
			if code != http.StatusForbidden || !strings.Contains(resp, bindingRefusal) {
				t.Errorf("%s naming the platform owner from site-b (marker %v): %d %s, want 403 %s", path, marker, code, resp, bindingRefusal)
			}
		}
		// A body that mixes the bound owner with the platform computer, and the
		// other way round, is refused for the same reason.
		mixed, _ := json.Marshal(body)
		var m map[string]any
		_ = json.Unmarshal(mixed, &m)
		m["owner_id"] = "owner-b"
		if code, resp := c.post(t, "site-b", path, m, false); code != http.StatusForbidden || !strings.Contains(resp, bindingRefusal) {
			t.Errorf("%s naming owner-b with the platform computer: %d %s, want the binding's refusal", path, code, resp)
		}
	}
	if c.verdictRow(labOwner, "forged") {
		t.Error("a refused verdict was written under the platform owner")
	}
	if len(l.relatedStoryEdges(a.PublicationID)) != 0 || len(l.mentionEdges(a.PublicationID, true)) != 0 {
		t.Error("a refused call wrote an edge")
	}
	if _, ok := l.entityRow(labOwner, vucic.EntityID); ok {
		t.Error("a refused call wrote an entity row")
	}
}

func TestAnOrdinaryComputerWritesVerdictsForItsOwnerOnlyAndIsRefusedTheTierRoutes(t *testing.T) {
	c := newStoryChain(t)
	own := func(computer string) (string, string) { return "owner-b", computer }
	o, comp := own("computer-b")
	if code, body := c.post(t, "site-b", types.StoryVerdictsPath, types.StoryVerdictsRequest{OwnerID: o, ComputerID: comp, Verdicts: oneVerdict("pair-b")}, true); code != http.StatusOK {
		t.Fatalf("an ordinary computer's own verdicts: %d %s", code, body)
	}
	if !c.verdictRow("owner-b", "pair-b") || c.verdictRow(labOwner, "pair-b") {
		t.Fatal("the verdict is not under owner-b alone")
	}
	for path, body := range map[string]any{
		types.StoryRelationsPath:        types.StoryRelationsRequest{OwnerID: o, ComputerID: comp, Relations: []types.StoryRelation{{StoryA: "pub-" + strings.Repeat("a", 32), StoryB: "pub-" + strings.Repeat("b", 32), Relation: types.StoryRelationSameIncident}}},
		types.StoryEntitiesPath:         types.StoryEntitiesRequest{OwnerID: o, ComputerID: comp, Story: "pub-" + strings.Repeat("a", 32), Entities: []types.StoryEntity{newEntity("Serbia", types.EntityTypePlace, types.EntityRoleIncidental)}},
		types.StoryEntityCandidatesPath: types.EntityCandidatesRequest{OwnerID: o, ComputerID: comp, Title: "t", Text: "x"},
	} {
		code, resp := c.post(t, "site-b", path, body, true)
		if code != http.StatusBadRequest || !strings.Contains(resp, "platform computer only") {
			t.Errorf("%s by an ordinary computer: %d %s, want the tier refusal", path, code, resp)
		}
	}
}

func TestTheBoundPlatformComputerCannotAttachAnotherOwnersStoryOrEntity(t *testing.T) {
	c := newStoryChain(t)
	l := c.l
	mine := l.publish("doc-a", 1, "Mine", l.capture("https://wire.example/a", "", "My own report of the day"))
	mine2 := l.publish("doc-m", 1, "Mine too", l.capture("https://wire.example/m", "", "My second report of the day"))
	otherCapture := l.captureAs("other-owner", "computer-other", "https://wire.example/o", "", "Another owner's report")
	theirs := l.publishAs("other-owner", PublishModeAuto, nil, "doc-o", 1, "Theirs", otherCapture)
	// Another owner's entity row exists.
	other := newEntity("Danube Bridge", types.EntityTypePlace, types.EntityRoleCentral)
	if _, err := l.svc.RecordStoryEntities(context.Background(), types.StoryEntitiesRequest{OwnerID: "other-owner", ComputerID: labComputer, Story: theirs.PublicationID, Entities: []types.StoryEntity{other}}); err != nil {
		t.Fatalf("seed another owner's entity: %v", err)
	}

	// A story that is another owner's.
	code, body := c.post(t, "site-a", types.StoryRelationsPath, types.StoryRelationsRequest{OwnerID: labOwner, ComputerID: labComputer, Relations: []types.StoryRelation{{StoryA: mine.PublicationID, StoryB: theirs.PublicationID, Relation: types.StoryRelationSameIncident}}}, true)
	if code != http.StatusBadRequest || !strings.Contains(body, "is not a published Autopaper story of owner "+labOwner) {
		t.Errorf("relation to another owner's story: %d %s", code, body)
	}
	if len(l.relatedStoryEdges(mine.PublicationID)) != 0 {
		t.Error("an edge to another owner's story was written")
	}
	code, body = c.post(t, "site-a", types.StoryEntitiesPath, types.StoryEntitiesRequest{OwnerID: labOwner, ComputerID: labComputer, Story: theirs.PublicationID, Entities: []types.StoryEntity{newEntity("Serbia", types.EntityTypePlace, types.EntityRoleIncidental)}}, true)
	if code != http.StatusConflict || !strings.Contains(body, "is not a published Autopaper story of owner "+labOwner) {
		t.Errorf("entities on another owner's story: %d %s", code, body)
	}
	// Another owner's entity id, attached by id to the bound owner's story.
	code, body = c.post(t, "site-a", types.StoryEntitiesPath, types.StoryEntitiesRequest{OwnerID: labOwner, ComputerID: labComputer, Story: mine2.PublicationID, Entities: []types.StoryEntity{{EntityID: other.EntityID, Role: types.EntityRoleCentral}}}, true)
	if code != http.StatusBadRequest || !strings.Contains(body, "unknown entity") {
		t.Errorf("another owner's entity by id: %d %s", code, body)
	}
	if len(l.mentionEdges(mine2.PublicationID, true)) != 0 {
		t.Error("a mention of another owner's entity was written")
	}
	if _, ok := l.entityRow(labOwner, other.EntityID); ok {
		t.Error("another owner's entity appeared under the bound owner")
	}
}
