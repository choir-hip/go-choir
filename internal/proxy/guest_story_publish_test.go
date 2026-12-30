package proxy

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computertiers"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// A computer publishes its own stories (Cut 2 2b, automatic publishing).
// Ways it can fail, written before the code:
//   - the guest has no publish path at all (the owner's route needs a
//     browser session), or a second publish path that skips the owner
//     path's reads and checks;
//   - a guest publishes another owner's or another computer's document
//     (corpusd trusts the proxy as an internal caller, so the proxy binds
//     the guest);
//   - an unbound caller publishes;
//   - the version number comes from the caller rather than the revision;
//   - a guest writes verdicts for another owner;
//   - the guest's publish is not marked publish_mode auto, so its story
//     never reaches the Autopaper front; or the guest names the owner or
//     the mode in its body and the proxy forwards it.

func TestGuestPublishesItsStoryThroughTheOwnerPath(t *testing.T) {
	var mu sync.Mutex
	var published []platform.PublishTextureRequest
	var verdicts []types.StoryVerdictsRequest
	corpusMux := http.NewServeMux()
	corpusMux.HandleFunc("/internal/platform/publications/texture", func(w http.ResponseWriter, r *http.Request) {
		var req platform.PublishTextureRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		published = append(published, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(platform.PublishTextureResponse{PublicationID: "pub-1", RoutePath: "/pub/texture/harbor-pub1",
			PermalinkPath: "/pub/texture/harbor-pub1/v" + strings.TrimPrefix(req.SourceRevisionID, "rev-"), Revision: req.RevisionNumber, State: "published"})
	})
	corpusMux.HandleFunc(types.StoryVerdictsPath, func(w http.ResponseWriter, r *http.Request) {
		var req types.StoryVerdictsRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		verdicts = append(verdicts, req)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]int{"recorded": len(req.Verdicts)})
	})
	corpusMux.HandleFunc(types.EventProjectionPath, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	corpusMux.HandleFunc(types.FrontEditionPath, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	var relations []types.StoryRelationsRequest
	corpusMux.HandleFunc(types.StoryRelationsPath, func(w http.ResponseWriter, r *http.Request) {
		var req types.StoryRelationsRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		relations = append(relations, req)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]int{"recorded": len(req.Relations)})
	})
	var entities []types.StoryEntitiesRequest
	corpusMux.HandleFunc(types.StoryEntitiesPath, func(w http.ResponseWriter, r *http.Request) {
		var req types.StoryEntitiesRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		entities = append(entities, req)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]int{"recorded": len(req.Entities)})
	})
	var candidates []types.EntityCandidatesRequest
	corpusMux.HandleFunc(types.StoryEntityCandidatesPath, func(w http.ResponseWriter, r *http.Request) {
		var req types.EntityCandidatesRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		candidates = append(candidates, req)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(types.EntityCandidatesResponse{Candidates: []types.EntityCandidate{}})
	})
	corpusd := httptest.NewServer(corpusMux)
	defer corpusd.Close()

	autoputer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Authenticated-User") != "paper-owner" {
			t.Errorf("autoputer read as %q", r.Header.Get("X-Authenticated-User"))
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/texture/documents/doc-story":
			_ = json.NewEncoder(w).Encode(autoputerTextureDocument{DocID: "doc-story", OwnerID: "paper-owner", Title: "Harbor reopens", CurrentRevisionID: "rev-3"})
		case "/api/texture/revisions/rev-2":
			prom := 0.75
			_ = json.NewEncoder(w).Encode(autoputerTextureRevision{RevisionID: "rev-2", DocID: "doc-story", OwnerID: "paper-owner", VersionNumber: 1,
				RevisionHash: "h2", Content: "The harbor reopens Monday.", Metadata: json.RawMessage(`{"texture_citation_checks":[]}`), Prominence: &prom})
		default:
			http.NotFound(w, r)
		}
	}))
	defer autoputer.Close()

	tiers, err := computertiers.Load()
	if err != nil || len(tiers.PlatformComputerIDs()) == 0 {
		t.Fatalf("load platform tiers: %v", err)
	}
	paperComputerID := tiers.PlatformComputerIDs()[0]

	guests := map[string]vmctl.GuestOwnership{
		"10.200.1.2": {Found: true, UserID: "paper-owner", ComputerID: paperComputerID, ComputerURL: autoputer.URL},
	}
	vmctlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RemoteAddr string `json:"remote_addr"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(guests[strings.Split(req.RemoteAddr, ":")[0]])
	}))
	defer vmctlServer.Close()

	handler, _, _ := testProxyEnv(t)
	handler.cfg.CorpusdURL = corpusd.URL
	handler.vmctlClient = vmctl.NewClient(vmctlServer.URL)
	srv := server.NewServer("proxy-test", "0")
	RegisterRoutes(srv, handler)
	send := func(path, from string, body any) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.RemoteAddr = from + ":40000"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	if rec := send(types.StoryPublishPath, "10.200.9.9", types.StoryPublishRequest{DocID: "doc-story", RevisionID: "rev-2"}); rec.Code != http.StatusForbidden {
		t.Fatalf("an unbound caller published: %d %s", rec.Code, rec.Body)
	}
	rec := send(types.StoryPublishPath, "10.200.1.2", types.StoryPublishRequest{DocID: "doc-story", RevisionID: "rev-2"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("guest publish = %d %s", rec.Code, rec.Body)
	}
	var resp platform.PublishTextureResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Revision != 2 {
		t.Fatalf("guest publish response = %+v (%v); want v2", resp, err)
	}
	mu.Lock()
	if len(published) != 1 || published[0].OwnerID != "paper-owner" || published[0].SourceDocID != "doc-story" ||
		published[0].SourceRevisionID != "rev-2" || published[0].RevisionNumber != 2 || published[0].Title != "Harbor reopens" ||
		!strings.Contains(string(published[0].Metadata), "texture_citation_checks") || published[0].PublishMode != platform.PublishModeAuto ||
		published[0].Prominence == nil || *published[0].Prominence != 0.75 {
		t.Fatalf("corpusd publish = %+v", published)
	}
	mu.Unlock()
	// The guest names only the document and revision: an owner or a mode
	// in its body is refused, never forwarded.
	for _, body := range []map[string]string{
		{"doc_id": "doc-story", "revision_id": "rev-2", "owner_id": "reader-owner"},
		{"doc_id": "doc-story", "revision_id": "rev-2", "publish_mode": "owner"},
	} {
		if rec := send(types.StoryPublishPath, "10.200.1.2", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("guest body %v: %d %s", body, rec.Code, rec.Body)
		}
	}
	// A revision the owner's computer does not have is not published.
	if rec := send(types.StoryPublishPath, "10.200.1.2", types.StoryPublishRequest{DocID: "doc-story", RevisionID: "rev-9"}); rec.Code < 400 {
		t.Fatalf("a missing revision published: %d", rec.Code)
	}

	verdict := []types.StoryVerdict{{Key: "sp-1", Verdict: types.SupportSupported, Judge: "management"}}
	if rec := send(types.StoryVerdictsPath, "10.200.1.2", types.StoryVerdictsRequest{OwnerID: "reader-owner", ComputerID: paperComputerID, Verdicts: verdict}); rec.Code != http.StatusForbidden {
		t.Fatalf("a guest wrote another owner's verdicts: %d %s", rec.Code, rec.Body)
	}
	if rec := send(types.StoryVerdictsPath, "10.200.1.2", types.StoryVerdictsRequest{OwnerID: "paper-owner", ComputerID: paperComputerID, Verdicts: verdict}); rec.Code != http.StatusOK {
		t.Fatalf("guest verdicts = %d %s", rec.Code, rec.Body)
	}
	// The judged pair relations of the related_story edge pass under the same
	// bound-guest rule: another owner's are refused, the guest's own reach
	// corpusd.
	rel := []types.StoryRelation{{StoryA: "pub-0123456789abcdef0123456789abcdef", StoryB: "pub-fedcba9876543210fedcba9876543210", Relation: types.StoryRelationSameIncident}}
	if rec := send(types.StoryRelationsPath, "10.200.1.2", types.StoryRelationsRequest{OwnerID: "reader-owner", ComputerID: paperComputerID, Relations: rel}); rec.Code != http.StatusForbidden {
		t.Fatalf("a guest wrote another owner's relations: %d %s", rec.Code, rec.Body)
	}
	if rec := send(types.StoryRelationsPath, "10.200.1.2", types.StoryRelationsRequest{OwnerID: "paper-owner", ComputerID: "computer-other", Relations: rel}); rec.Code != http.StatusForbidden {
		t.Fatalf("a guest wrote another computer's relations: %d %s", rec.Code, rec.Body)
	}
	if rec := send(types.StoryRelationsPath, "10.200.1.2", types.StoryRelationsRequest{OwnerID: "paper-owner", ComputerID: paperComputerID, Relations: rel}); rec.Code != http.StatusOK {
		t.Fatalf("guest relations = %d %s", rec.Code, rec.Body)
	}
	if rec := send(types.EventProjectionPath, "10.200.1.2", types.EventProjectionRequest{OwnerID: "paper-owner", ComputerID: paperComputerID, Projection: types.EventProjection{ComputerID: "other"}}); rec.Code != 403 {
		t.Fatal("nested event identity mismatch accepted")
	}
	for _, tc := range []struct {
		owner, computer string
		want            int
	}{{"reader-owner", paperComputerID, 403}, {"paper-owner", "computer-other", 403}, {"paper-owner", paperComputerID, 200}} {
		if rec := send(types.EventProjectionPath, "10.200.1.2", types.EventProjectionRequest{OwnerID: tc.owner, ComputerID: tc.computer}); rec.Code != tc.want {
			t.Fatalf("event projection: %d %s", rec.Code, rec.Body)
		}
		if rec := send(types.FrontEditionPath, "10.200.1.2", types.FrontEditionRequest{OwnerID: tc.owner, ComputerID: tc.computer}); rec.Code != tc.want {
			t.Fatalf("front edition: %d %s", rec.Code, rec.Body)
		}
	}
	// Entity attachments take the same rule.
	ents := []types.StoryEntity{{EntityID: types.MintedEntityID("Harbor Authority"), Name: "Harbor Authority", Type: types.EntityTypeOrganization, New: true, Role: types.EntityRoleCentral}}
	if rec := send(types.StoryEntitiesPath, "10.200.1.2", types.StoryEntitiesRequest{OwnerID: "reader-owner", ComputerID: paperComputerID, Story: rel[0].StoryA, Entities: ents}); rec.Code != http.StatusForbidden {
		t.Fatalf("a guest wrote another owner's entities: %d %s", rec.Code, rec.Body)
	}
	if rec := send(types.StoryEntitiesPath, "10.200.1.2", types.StoryEntitiesRequest{OwnerID: "paper-owner", ComputerID: "computer-other", Story: rel[0].StoryA, Entities: ents}); rec.Code != http.StatusForbidden {
		t.Fatalf("a guest wrote another computer's entities: %d %s", rec.Code, rec.Body)
	}
	if rec := send(types.StoryEntitiesPath, "10.200.1.2", types.StoryEntitiesRequest{OwnerID: "paper-owner", ComputerID: paperComputerID, Story: rel[0].StoryA, Entities: ents}); rec.Code != http.StatusOK {
		t.Fatalf("guest entities = %d %s", rec.Code, rec.Body)
	}
	// The entity candidates read (slice c0) takes the same rule: it reads the
	// owner's lexicon, so only the bound guest's own owner and computer pass.
	cand := types.EntityCandidatesRequest{OwnerID: "paper-owner", ComputerID: paperComputerID, Title: "Harbor", Text: "Later, Harbor Authority reopened."}
	other := cand
	other.OwnerID = "reader-owner"
	if rec := send(types.StoryEntityCandidatesPath, "10.200.1.2", other); rec.Code != http.StatusForbidden {
		t.Fatalf("a guest read another owner's lexicon: %d %s", rec.Code, rec.Body)
	}
	other = cand
	other.ComputerID = "computer-other"
	if rec := send(types.StoryEntityCandidatesPath, "10.200.1.2", other); rec.Code != http.StatusForbidden {
		t.Fatalf("a guest read as another computer: %d %s", rec.Code, rec.Body)
	}
	if rec := send(types.StoryEntityCandidatesPath, "10.200.1.2", cand); rec.Code != http.StatusOK {
		t.Fatalf("guest candidates = %d %s", rec.Code, rec.Body)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(candidates) != 1 || candidates[0].OwnerID != "paper-owner" || candidates[0].Text != cand.Text {
		t.Fatalf("corpusd candidates = %+v", candidates)
	}
	if len(verdicts) != 1 || verdicts[0].OwnerID != "paper-owner" || len(verdicts[0].Verdicts) != 1 {
		t.Fatalf("corpusd verdicts = %+v", verdicts)
	}
	if len(relations) != 1 || relations[0].OwnerID != "paper-owner" || len(relations[0].Relations) != 1 {
		t.Fatalf("corpusd relations = %+v", relations)
	}
	if len(entities) != 1 || entities[0].OwnerID != "paper-owner" || len(entities[0].Entities) != 1 {
		t.Fatalf("corpusd entities = %+v", entities)
	}
}

func TestOwnerPublishDropsGuestProminence(t *testing.T) {
	var mu sync.Mutex
	var published []platform.PublishTextureRequest
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/platform/publications/texture" {
			http.NotFound(w, r)
			return
		}
		var req platform.PublishTextureRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		published = append(published, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(platform.PublishTextureResponse{PublicationID: "pub-tenant", Revision: 1})
	}))
	defer corpusd.Close()

	autoputer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/texture/documents/doc-tenant":
			_ = json.NewEncoder(w).Encode(autoputerTextureDocument{DocID: "doc-tenant", OwnerID: "tenant-1", Title: "Tenant piece", CurrentRevisionID: "rev-1"})
		case "/api/texture/revisions/rev-1":
			prom := 1.0
			_ = json.NewEncoder(w).Encode(autoputerTextureRevision{RevisionID: "rev-1", DocID: "doc-tenant", OwnerID: "tenant-1", VersionNumber: 1,
				RevisionHash: "h1", Content: "Body.", Metadata: json.RawMessage(`{}`), Prominence: &prom})
		default:
			http.NotFound(w, r)
		}
	}))
	defer autoputer.Close()

	handler, _, _ := testProxyEnv(t)
	handler.cfg.CorpusdURL = corpusd.URL
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/platform/texture/publications", nil)
	handler.publishTextureRevision(rec, req, "tenant-1", autoputer.URL, publishTextureRequest{DocID: "doc-tenant", RevisionID: "rev-1"}, platform.PublishModeOwner, time.Now())
	if rec.Code != http.StatusCreated {
		t.Fatalf("owner publish = %d %s", rec.Code, rec.Body)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(published) != 1 {
		t.Fatalf("published = %+v", published)
	}
	if published[0].Prominence != nil {
		t.Fatalf("tenant owner publish forwarded prominence=%v, want nil", *published[0].Prominence)
	}
}
