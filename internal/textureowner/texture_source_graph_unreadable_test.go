package textureowner

// A revision whose source records cannot be read is not served as a revision
// without sources: it carries source_graph_status "unreadable", on the list
// route and on the single-revision route, and the revisions beside it keep
// their records. Fails if the handler logs and serves an empty set (the
// failure is then invisible to the client).

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestUnreadableSourceSetIsServedAsUnreadableNotAsSourceless(t *testing.T) {
	rt, handler := testAPISetup(t)
	start := types.StartLifecycleRequest{
		OwnerID: "user-1", ComputerID: rt.TextureComputerID(), CommandID: "start-unreadable",
		TrajectoryID: "trajectory-unreadable", Kind: types.TrajectoryKindDocument,
		SubjectRefs:     map[string]string{"artifact": "texture://document/unreadable", "doc_id": "document-unreadable"},
		SettlementRule:  types.SettlementRule{Version: types.LifecycleReducerVersion, RequireNoOpenWorkItems: true, RequiredSubjectRefs: []string{"artifact"}},
		InitialWork:     types.WorkItemRecord{WorkItemID: "work-unreadable", Objective: "revise artifact"},
		InitialDocument: types.Document{DocID: "document-unreadable", Title: "Unreadable"},
		InitialRevision: types.Revision{RevisionID: "revision-unreadable-v0", AuthorKind: types.AuthorAppAgent, AuthorLabel: "Choir", BodyDoc: observationBodyDoc("Initial")},
		Agent:           types.AgentRecord{AgentID: "texture:document-unreadable", Profile: "texture", Role: "texture", ChannelID: "document-unreadable"},
	}
	start.StartRequestDigest, _ = store.ComputeStartLifecycleRequestDigest(start)
	if _, err := rt.Store().StartLifecycle(t.Context(), start); err != nil {
		t.Fatalf("start lifecycle: %v", err)
	}
	bodyDoc, sourceEntities := runtimeStructuredRevisionFixture(t)
	post := textureRequest(t, http.MethodPost, "/api/texture/documents/"+start.InitialDocument.DocID+"/revisions", textureCreateRevisionRequest{
		BodyDoc: bodyDoc, SourceEntities: sourceEntities, ParentRevisionID: start.InitialRevision.RevisionID,
		IdempotencyKey: "unreadable-command", ExpectedLifecycleVersion: 1,
	})
	postW := httptest.NewRecorder()
	handler.HandleTextureRevisions(postW, post)
	if postW.Code != http.StatusCreated {
		t.Fatalf("create revision status = %d body=%s", postW.Code, postW.Body.String())
	}
	var revision textureRevisionResponse
	if err := json.NewDecoder(postW.Body).Decode(&revision); err != nil {
		t.Fatal(err)
	}
	if len(revision.SourceRefs) != 1 || revision.SourceGraphStatus != "" {
		t.Fatalf("setup: revision = %+v", revision)
	}
	// Make the revision a marked one the readers cannot honour: no rows, and
	// a marker of a version this binary does not know (a binary rolled back
	// after a later marker version is on the tape).
	db := rt.Store().DB()
	if _, err := db.ExecContext(t.Context(), `DELETE FROM og_objects WHERE object_kind IN ('choir.source_ref','choir.source_entity')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE og_objects SET metadata = json_set(metadata, '$.source_set', json('{"form":"projected","version":2,"run_id":"run-x"}'))
		WHERE object_kind = 'choir.texture_revision' AND json_extract(metadata, '$.revision_id') = ?`, revision.RevisionID); err != nil {
		t.Fatal(err)
	}

	// The list route.
	listW := httptest.NewRecorder()
	handler.HandleTextureRevisions(listW, textureRequest(t, http.MethodGet, "/api/texture/documents/"+start.InitialDocument.DocID+"/revisions", nil))
	if listW.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", listW.Code, listW.Body.String())
	}
	var list struct {
		Revisions []textureRevisionResponse `json:"revisions"`
	}
	if err := json.NewDecoder(listW.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	seen := map[string]textureRevisionResponse{}
	for _, r := range list.Revisions {
		seen[r.RevisionID] = r
	}
	bad, ok := seen[revision.RevisionID]
	if !ok || bad.SourceGraphStatus != textureSourceGraphUnreadable || len(bad.SourceRefs) != 0 {
		t.Fatalf("list route served the unreadable revision as %+v (present=%v); want source_graph_status %q", bad, ok, textureSourceGraphUnreadable)
	}
	if first := seen[start.InitialRevision.RevisionID]; first.SourceGraphStatus != "" {
		t.Fatalf("the revision beside it was marked %q", first.SourceGraphStatus)
	}
	if len(bad.SourceEntities) == 0 {
		t.Fatal("the revision's own inline source_entities must still be served")
	}

	// The single-revision route.
	oneW := httptest.NewRecorder()
	handler.HandleTextureRevision(oneW, textureRequest(t, http.MethodGet, textureRevisionsPathPrefix+revision.RevisionID, nil))
	if oneW.Code != http.StatusOK {
		t.Fatalf("revision status = %d body=%s", oneW.Code, oneW.Body.String())
	}
	var one textureRevisionResponse
	if err := json.NewDecoder(oneW.Body).Decode(&one); err != nil {
		t.Fatal(err)
	}
	if one.SourceGraphStatus != textureSourceGraphUnreadable || len(one.SourceRefs) != 0 {
		t.Fatalf("single-revision route served %+v; want source_graph_status %q", one, textureSourceGraphUnreadable)
	}
}
