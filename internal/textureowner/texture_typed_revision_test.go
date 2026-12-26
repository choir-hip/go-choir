package textureowner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func typedV4EntitiesJSON(t *testing.T) json.RawMessage {
	t.Helper()
	entities := []texturedoc.SourceEntity{
		{
			SourceEntityID: "src_a",
			Target:         texturedoc.SourceTarget{Kind: "web_url", URI: "https://example.com/a"},
			Selectors:      []texturedoc.SourceSelector{{Kind: "whole_resource"}, {Kind: "text_quote", Data: map[string]any{"exact": "v1 quote"}}},
			Display:        texturedoc.SourceDisplay{Mode: "numbered_ref", Title: "Doc A"},
			Evidence:       texturedoc.SourceEvidence{State: "available", OpenSurface: "source"},
			Provenance:     texturedoc.SourceEntityProvenance{CreatedBy: "test"},
			ReaderSnapshot: map[string]any{"text": "snapshot a"},
		},
		{
			SourceEntityID: "src_b",
			Target:         texturedoc.SourceTarget{Kind: "web_url", URI: "https://example.org/b"},
			Selectors:      []texturedoc.SourceSelector{{Kind: "whole_resource"}},
			Display:        texturedoc.SourceDisplay{Mode: "numbered_ref", Title: "Source B"},
			Evidence:       texturedoc.SourceEvidence{State: "available", OpenSurface: "source"},
			Provenance:     texturedoc.SourceEntityProvenance{CreatedBy: "test"},
			ReaderSnapshot: map[string]any{"text": "snapshot b"},
		},
	}
	raw, err := json.Marshal(entities)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func typedV4DocJSON() json.RawMessage {
	return json.RawMessage(`{
		"schema": "choir.texture_doc.v4",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-v4"},
			"content": [
				{
					"type": "claims",
					"id": "c1",
					"rows": [
						{"id": "c1r1", "claim": "Paper health stayed green.", "refs": [{"source_entity_id": "src_a"}], "verdict": "supported", "as_of": "2026-12-26"},
						{"id": "c1r2", "claim": "Private draft pending check.", "refs": [{"source_entity_id": "src_b"}], "verdict": "partial", "as_of": "2026-12-26"}
					],
					"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]
				},
				{
					"type": "chart",
					"id": "ch1",
					"kind": "line",
					"x_mode": "date",
					"caption": "Stories published",
					"series": [
						{"id": "s1", "label": "Stories", "tone": "primary", "points": [{"x": "2026-12-24", "y": 5}, {"x": "2026-12-25", "y": 8}]}
					],
					"derived_from": [{"source_entity_id": "src_a"}]
				},
				{
					"type": "graph",
					"id": "g1",
					"layout": "dag",
					"caption": "Flow",
					"nodes": [
						{"id": "n1", "label": "Ingest", "status": "ok", "ref": {"source_entity_id": "src_a"}},
						{"id": "n2", "label": "Publish", "status": "ok", "target_block_id": "ch1"}
					],
					"edges": [{"from": "n1", "to": "n2", "kind": "flows"}],
					"derived_from": [{"source_entity_id": "src_a"}]
				},
				{
					"type": "scene",
					"id": "sc1",
					"caption": "Walkthrough",
					"fps": 10,
					"duration_frames": 20,
					"cues": [
						{"id": "q1", "start_frame": 0, "end_frame": 20, "target_block_id": "g1", "focus_ids": ["n1"], "spoken_text": "Ingest runs first.", "refs": [{"source_entity_id": "src_a"}]}
					],
					"derived_from": [{"source_entity_id": "src_a"}]
				}
			]
		}
	}`)
}

func TestTextureRevisionAPIAcceptsV4AndRefusesMalformed(t *testing.T) {
	_, handler := testAPISetup(t)

	createDocW := httptest.NewRecorder()
	handler.HandleTextureCreateDocument(createDocW, textureRequest(t, http.MethodPost, "/api/texture/documents", textureCreateDocRequest{Title: "V4 API"}))
	if createDocW.Code != http.StatusCreated {
		t.Fatalf("create doc status=%d body=%s", createDocW.Code, createDocW.Body.String())
	}
	var created textureCreateDocResponse
	if err := json.NewDecoder(createDocW.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}

	entities := typedV4EntitiesJSON(t)
	bodyDoc := typedV4DocJSON()
	postW := httptest.NewRecorder()
	handler.HandleTextureRevisions(postW, textureRequest(t, http.MethodPost, "/api/texture/documents/"+created.DocID+"/revisions", textureCreateRevisionRequest{
		BodyDoc: bodyDoc, SourceEntities: entities,
	}))
	if postW.Code != http.StatusCreated {
		t.Fatalf("create v4 revision status=%d body=%s", postW.Code, postW.Body.String())
	}
	var rev textureRevisionResponse
	if err := json.NewDecoder(postW.Body).Decode(&rev); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rev.Content, "Paper health stayed green.") || !strings.Contains(rev.Content, "Private draft pending check.") {
		t.Fatalf("v4 owner projection Content = %q", rev.Content)
	}

	// Malformed v4 must return 400 and leave current head untouched.
	badW := httptest.NewRecorder()
	handler.HandleTextureRevisions(badW, textureRequest(t, http.MethodPost, "/api/texture/documents/"+created.DocID+"/revisions", textureCreateRevisionRequest{
		BodyDoc:          json.RawMessage(`{"schema":"choir.texture_doc.v4","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"claims","id":"c1","color":"blue","rows":[{"id":"r1","claim":"Bad.","refs":[{"source_entity_id":"src_a"}],"verdict":"supported","as_of":"2026-12-26"}],"derived_from":[{"source_entity_id":"src_a"}]}]}}`),
		SourceEntities:   entities,
		ParentRevisionID: rev.RevisionID,
	}))
	if badW.Code != http.StatusBadRequest {
		t.Fatalf("malformed v4 status=%d want 400 body=%s", badW.Code, badW.Body.String())
	}
	getDocW := httptest.NewRecorder()
	handler.handleTextureGetDocument(getDocW, textureRequest(t, http.MethodGet, "/api/texture/documents/"+created.DocID, nil), created.DocID)
	var docResp textureDocumentResponse
	if err := json.NewDecoder(getDocW.Body).Decode(&docResp); err != nil {
		t.Fatal(err)
	}
	if docResp.CurrentRevisionID != rev.RevisionID {
		t.Fatalf("CurrentRevisionID moved to %q, want %q", docResp.CurrentRevisionID, rev.RevisionID)
	}

	// Diagnosis marker count reflects WalkTypedSourceRefs.
	parsed, err := texturedoc.ParseTyped(rev.BodyDoc)
	if err != nil {
		t.Fatal(err)
	}
	gotMarkers := textureRevisionSourceMarkerCount(types.Revision{BodyDoc: rev.BodyDoc, Content: rev.Content})
	wantMarkers := len(texturedoc.WalkTypedSourceRefs(parsed))
	if gotMarkers != wantMarkers {
		t.Fatalf("textureRevisionSourceMarkerCount = %d, want %d", gotMarkers, wantMarkers)
	}
}

func TestTextureLifecycleAPIAndToolSourceGraphParityForV4(t *testing.T) {
	rt, handler := testAPISetup(t)
	start := types.StartLifecycleRequest{
		OwnerID: "user-1", ComputerID: rt.TextureComputerID(), CommandID: "start-v4-lc",
		TrajectoryID: "trajectory-v4-lc", Kind: types.TrajectoryKindDocument,
		SubjectRefs:     map[string]string{"artifact": "texture://document/v4-lc", "doc_id": "document-v4-lc"},
		SettlementRule:  types.SettlementRule{Version: types.LifecycleReducerVersion, RequireNoOpenWorkItems: true, RequiredSubjectRefs: []string{"artifact"}},
		InitialWork:     types.WorkItemRecord{WorkItemID: "work-v4-lc", Objective: "revise v4 artifact"},
		InitialDocument: types.Document{DocID: "document-v4-lc", Title: "V4 lifecycle"},
		InitialRevision: types.Revision{RevisionID: "revision-v4-v0", AuthorKind: types.AuthorAppAgent, AuthorLabel: "Choir", BodyDoc: observationBodyDoc("Initial")},
		Agent:           types.AgentRecord{AgentID: "texture:document-v4-lc", Profile: "texture", Role: "texture", ChannelID: "document-v4-lc"},
	}
	start.StartRequestDigest, _ = store.ComputeStartLifecycleRequestDigest(start)
	if _, err := rt.Store().StartLifecycle(t.Context(), start); err != nil {
		t.Fatalf("StartLifecycle: %v", err)
	}

	bodyDoc := typedV4DocJSON()
	entities := typedV4EntitiesJSON(t)
	w := httptest.NewRecorder()
	handler.HandleTextureRevisions(w, textureRequest(t, http.MethodPost, "/api/texture/documents/"+start.InitialDocument.DocID+"/revisions", textureCreateRevisionRequest{
		BodyDoc: bodyDoc, SourceEntities: entities, ParentRevisionID: start.InitialRevision.RevisionID,
		IdempotencyKey: "v4-lc-r1", ExpectedLifecycleVersion: 1,
	}))
	if w.Code != http.StatusCreated {
		t.Fatalf("lifecycle v4 status=%d body=%s", w.Code, w.Body.String())
	}
	var rev textureRevisionResponse
	if err := json.NewDecoder(w.Body).Decode(&rev); err != nil {
		t.Fatal(err)
	}
	parsed, err := texturedoc.ParseTyped(rev.BodyDoc)
	if err != nil {
		t.Fatal(err)
	}
	wantRefs := texturedoc.WalkTypedSourceRefs(parsed)
	refs, err := rt.Store().ListTextureSourceRefsForRevisionByScope(context.Background(), start.OwnerID, start.ComputerID, start.InitialDocument.DocID, rev.RevisionID)
	if err != nil {
		t.Fatalf("ListTextureSourceRefsForRevisionByScope: %v", err)
	}
	if len(refs) != len(wantRefs) {
		t.Fatalf("lifecycle v4 refs=%d, want %d", len(refs), len(wantRefs))
	}
}

func TestPinnedV4TransclusionSurvivesDocARevisionTwo(t *testing.T) {
	_, handler := testAPISetup(t)

	createDoc := func(title string) string {
		t.Helper()
		w := httptest.NewRecorder()
		handler.HandleTextureCreateDocument(w, textureRequest(t, http.MethodPost, "/api/texture/documents", textureCreateDocRequest{Title: title}))
		if w.Code != http.StatusCreated {
			t.Fatalf("create doc %s status=%d body=%s", title, w.Code, w.Body.String())
		}
		var resp textureCreateDocResponse
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatal(err)
		}
		return resp.DocID
	}
	postRev := func(docID string, req textureCreateRevisionRequest) textureRevisionResponse {
		t.Helper()
		w := httptest.NewRecorder()
		handler.HandleTextureRevisions(w, textureRequest(t, http.MethodPost, "/api/texture/documents/"+docID+"/revisions", req))
		if w.Code != http.StatusCreated {
			t.Fatalf("post rev %s status=%d body=%s", docID, w.Code, w.Body.String())
		}
		var resp textureRevisionResponse
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}
	getRev := func(docID, revID string) textureRevisionResponse {
		t.Helper()
		w := httptest.NewRecorder()
		handler.HandleTextureRevisions(w, textureRequest(t, http.MethodGet, "/api/texture/documents/"+docID+"/revisions", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("list revs %s status=%d body=%s", docID, w.Code, w.Body.String())
		}
		var resp struct {
			Revisions []textureRevisionResponse `json:"revisions"`
		}
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatal(err)
		}
		for _, r := range resp.Revisions {
			if r.RevisionID == revID {
				return r
			}
		}
		t.Fatalf("revision %s not found in doc %s", revID, docID)
		return textureRevisionResponse{}
	}

	docA := createDoc("Doc A")
	var allEntities []texturedoc.SourceEntity
	if err := json.Unmarshal(typedV4EntitiesJSON(t), &allEntities); err != nil {
		t.Fatal(err)
	}
	entitiesA, err := json.Marshal(allEntities[:1])
	if err != nil {
		t.Fatal(err)
	}
	docAR1Body := json.RawMessage(`{
		"schema": "choir.texture_doc.v4",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-a"},
			"content": [
				{
					"type": "claims",
					"id": "ca1",
					"rows": [
						{"id": "ca1r1", "claim": "Harbor reopened Monday morning.", "refs": [{"source_entity_id": "src_a"}], "verdict": "supported", "as_of": "2026-12-26"}
					],
					"derived_from": [{"source_entity_id": "src_a"}]
				}
			]
		}
	}`)
	r1 := postRev(docA, textureCreateRevisionRequest{BodyDoc: docAR1Body, SourceEntities: entitiesA})

	// docB pins docA r1 via a v4 transclusion block.
	docB := createDoc("Doc B")
	entitiesB, err := json.Marshal([]texturedoc.SourceEntity{{
		SourceEntityID: "pin_a_r1",
		Target:         texturedoc.SourceTarget{Kind: "texture_span", ID: docA + ":" + r1.RevisionID, Metadata: map[string]any{"doc_id": docA, "revision_id": r1.RevisionID}},
		Selectors:      []texturedoc.SourceSelector{{Kind: "text_quote", Data: map[string]any{"exact": "Harbor reopened Monday morning."}}},
		Display:        texturedoc.SourceDisplay{Mode: "numbered_ref", Title: "Doc A r1"},
		Evidence:       texturedoc.SourceEvidence{State: "available", OpenSurface: "source"},
		Provenance:     texturedoc.SourceEntityProvenance{CreatedBy: "test"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	docBBody := json.RawMessage(`{
		"schema": "choir.texture_doc.v4",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-b"},
			"content": [
				{
					"type": "transclusion",
					"id": "tr-pin",
					"ref": {"source_entity_id": "pin_a_r1"},
					"quote": "Harbor reopened Monday morning.",
					"caption": "Pinned from Doc A r1",
					"derived_from": [{"source_entity_id": "pin_a_r1"}]
				}
			]
		}
	}`)
	rB := postRev(docB, textureCreateRevisionRequest{BodyDoc: docBBody, SourceEntities: entitiesB})

	// Advance docA to r2 with completely different text.
	docAR2Body := json.RawMessage(`{
		"schema": "choir.texture_doc.v4",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-a"},
			"content": [
				{
					"type": "claims",
					"id": "ca1",
					"rows": [
						{"id": "ca1r1", "claim": "Revised harbor schedule for Tuesday.", "refs": [{"source_entity_id": "src_a"}], "verdict": "supported", "as_of": "2026-12-26"}
					],
					"derived_from": [{"source_entity_id": "src_a"}]
				}
			]
		}
	}`)
	r2 := postRev(docA, textureCreateRevisionRequest{BodyDoc: docAR2Body, SourceEntities: entitiesA, ParentRevisionID: r1.RevisionID})
	if !strings.Contains(r2.Content, "Tuesday") {
		t.Fatalf("r2 content = %q, want Tuesday", r2.Content)
	}

	gotR1 := getRev(docA, r1.RevisionID)
	gotB := getRev(docB, rB.RevisionID)
	if !strings.Contains(gotR1.Content, "Harbor reopened Monday morning.") || strings.Contains(gotR1.Content, "Tuesday") {
		t.Fatalf("r1 mutated after r2: %q", gotR1.Content)
	}
	if !strings.Contains(gotB.Content, "Harbor reopened Monday morning.") || strings.Contains(gotB.Content, "Tuesday") {
		t.Fatalf("docB pinned transclusion mutated after r2: %q", gotB.Content)
	}
}

func TestTextureRevisionAPIRefusesPostMarshalOversizeAndUntrimmedID(t *testing.T) {
	_, handler := testAPISetup(t)

	createDocW := httptest.NewRecorder()
	handler.HandleTextureCreateDocument(createDocW, textureRequest(t, http.MethodPost, "/api/texture/documents", textureCreateDocRequest{Title: "V4 Guards"}))
	if createDocW.Code != http.StatusCreated {
		t.Fatalf("create doc status=%d body=%s", createDocW.Code, createDocW.Body.String())
	}
	var created textureCreateDocResponse
	if err := json.NewDecoder(createDocW.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}

	entities := typedV4EntitiesJSON(t)
	postW := httptest.NewRecorder()
	handler.HandleTextureRevisions(postW, textureRequest(t, http.MethodPost, "/api/texture/documents/"+created.DocID+"/revisions", textureCreateRevisionRequest{
		BodyDoc: typedV4DocJSON(), SourceEntities: entities,
	}))
	if postW.Code != http.StatusCreated {
		t.Fatalf("base v4 revision status=%d body=%s", postW.Code, postW.Body.String())
	}
	var baseRev textureRevisionResponse
	if err := json.NewDecoder(postW.Body).Decode(&baseRev); err != nil {
		t.Fatal(err)
	}

	// Post-marshal oversize code_block (< 1 MiB unescaped, > 1 MiB after HTML escaping).
	payload := strings.Repeat("<a>&", 60000)
	rawOversize := json.RawMessage(`{"schema":"choir.texture_doc.v4","doc":{"type":"doc","attrs":{"id":"d-over"},"content":[{"type":"code_block","attrs":{"id":"cb1"},"content":[{"type":"text","text":"` + payload + `"}]},{"type":"claims","id":"c1","rows":[{"id":"r1","claim":"Small claim.","refs":[{"source_entity_id":"src_a"}],"verdict":"supported","as_of":"2026-12-26"}],"derived_from":[{"source_entity_id":"src_a"}]}]}}`)
	overW := httptest.NewRecorder()
	handler.HandleTextureRevisions(overW, textureRequest(t, http.MethodPost, "/api/texture/documents/"+created.DocID+"/revisions", textureCreateRevisionRequest{
		BodyDoc: rawOversize, SourceEntities: entities, ParentRevisionID: baseRev.RevisionID,
	}))
	if overW.Code != http.StatusBadRequest {
		t.Fatalf("oversize v4 status=%d want 400 body=%s", overW.Code, overW.Body.String())
	}

	// Untrimmed source_entity_id (" src_a ") must be refused.
	var paddedEntities []texturedoc.SourceEntity
	if err := json.Unmarshal(entities, &paddedEntities); err != nil {
		t.Fatal(err)
	}
	paddedEntities = paddedEntities[:1]
	paddedEntities[0].SourceEntityID = " src_a "
	paddedEntitiesJSON, err := json.Marshal(paddedEntities)
	if err != nil {
		t.Fatal(err)
	}
	paddedBody := json.RawMessage(`{"schema":"choir.texture_doc.v4","doc":{"type":"doc","attrs":{"id":"d-ws"},"content":[{"type":"claims","id":"c1","rows":[{"id":"r1","claim":"Claim text.","refs":[{"source_entity_id":" src_a "}],"verdict":"supported","as_of":"2026-12-26"}],"derived_from":[{"source_entity_id":" src_a "}]}]}}`)
	wsW := httptest.NewRecorder()
	handler.HandleTextureRevisions(wsW, textureRequest(t, http.MethodPost, "/api/texture/documents/"+created.DocID+"/revisions", textureCreateRevisionRequest{
		BodyDoc: paddedBody, SourceEntities: paddedEntitiesJSON, ParentRevisionID: baseRev.RevisionID,
	}))
	if wsW.Code != http.StatusBadRequest {
		t.Fatalf("untrimmed source_entity_id status=%d want 400 body=%s", wsW.Code, wsW.Body.String())
	}

	getDocW := httptest.NewRecorder()
	handler.handleTextureGetDocument(getDocW, textureRequest(t, http.MethodGet, "/api/texture/documents/"+created.DocID, nil), created.DocID)
	var docResp textureDocumentResponse
	if err := json.NewDecoder(getDocW.Body).Decode(&docResp); err != nil {
		t.Fatal(err)
	}
	if docResp.CurrentRevisionID != baseRev.RevisionID {
		t.Fatalf("CurrentRevisionID moved to %q, want %q", docResp.CurrentRevisionID, baseRev.RevisionID)
	}
}

func TestTextureToolSourceGraphWriteSetParityWithManifestForV4(t *testing.T) {
	rt, _ := testAPISetup(t)
	ctx := context.Background()
	now := time.Now().UTC()
	start := types.StartLifecycleRequest{
		OwnerID: "user-1", ComputerID: rt.TextureComputerID(), CommandID: "start-v4-tool-graph",
		TrajectoryID: "trajectory-v4-tool-graph", Kind: types.TrajectoryKindDocument,
		SubjectRefs:     map[string]string{"artifact": "texture://document/v4-tool-graph", "doc_id": "document-v4-tool-graph"},
		SettlementRule:  types.SettlementRule{Version: types.LifecycleReducerVersion, RequireNoOpenWorkItems: true, RequiredSubjectRefs: []string{"artifact"}},
		InitialWork:     types.WorkItemRecord{WorkItemID: "work-v4-tool-graph", Objective: "revise v4 via tool graph"},
		InitialDocument: types.Document{DocID: "document-v4-tool-graph", Title: "V4 tool graph"},
		InitialRevision: types.Revision{RevisionID: "revision-v4-tg-v0", AuthorKind: types.AuthorAppAgent, AuthorLabel: "Choir", BodyDoc: observationBodyDoc("Initial")},
		Agent:           types.AgentRecord{AgentID: "texture:document-v4-tool-graph", Profile: "texture", Role: "texture", ChannelID: "document-v4-tool-graph"},
	}
	start.StartRequestDigest, _ = store.ComputeStartLifecycleRequestDigest(start)
	if _, err := rt.Store().StartLifecycle(ctx, start); err != nil {
		t.Fatalf("StartLifecycle: %v", err)
	}
	caller := types.RunRecord{
		RunID: "run-v4-tool-graph", AgentID: start.Agent.AgentID, AgentProfile: "texture", AgentRole: "texture",
		ChannelID: start.InitialDocument.DocID, TrajectoryID: start.TrajectoryID, OwnerID: start.OwnerID, ComputerID: start.ComputerID,
		State: types.RunRunning, CreatedAt: now, UpdatedAt: now,
		Metadata: map[string]any{"lifecycle_work_item_id": start.InitialWork.WorkItemID},
	}
	projectCaller := types.ReplaceLifecycleActivationRequest{
		OwnerID: start.OwnerID, ComputerID: start.ComputerID, CommandID: "project-v4-tool-graph-caller",
		TrajectoryID: start.TrajectoryID, AgentID: caller.AgentID, Run: caller,
	}
	projectCaller.CommandDigest, _ = store.ComputeReplaceLifecycleActivationDigest(projectCaller)
	if _, err := rt.Store().ReplaceLifecycleActivation(ctx, projectCaller); err != nil {
		t.Fatalf("ReplaceLifecycleActivation: %v", err)
	}

	bodyDoc := typedV4DocJSON()
	entities := typedV4EntitiesJSON(t)
	rev := types.Revision{
		RevisionID: "revision-v4-tg-r1", DocID: start.InitialDocument.DocID,
		OwnerID: start.OwnerID, ComputerID: start.ComputerID, TrajectoryID: start.TrajectoryID,
		ParentRevisionID: start.InitialRevision.RevisionID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "texture",
		BodyDoc: bodyDoc, SourceEntities: entities,
	}
	// Canonicalize body_doc/content just as the tool authoring path does before building the source graph.
	graph, err := textureToolSourceGraphWriteSet(rev, materializedTextureEdit{BodyDoc: bodyDoc, SourceEntities: entities}, &caller)
	if err != nil {
		t.Fatalf("textureToolSourceGraphWriteSet: %v", err)
	}

	trajectory, err := rt.Store().GetLifecycleTrajectory(ctx, start.OwnerID, start.ComputerID, start.TrajectoryID)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := rt.Store().GetAgentByScope(ctx, start.OwnerID, start.ComputerID, start.Agent.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	req := types.ApplyTextureTurnRequest{
		OwnerID: start.OwnerID, ComputerID: start.ComputerID, CommandID: "apply-v4-tool-graph-r1",
		DocumentID: start.InitialDocument.DocID, TrajectoryID: start.TrajectoryID,
		CallerAgentID: caller.AgentID, CallerRunID: caller.RunID,
		ExpectedLifecycleVersion: trajectory.LifecycleVersion, ExpectedCallerLifecycleVersion: agent.LifecycleVersion,
		ExpectedHeadRevisionID: start.InitialRevision.RevisionID, CallerWorkItemID: start.InitialWork.WorkItemID,
		CallerWorkDisposition: types.WorkItemOpen, Outcome: types.TextureTurnRevision,
		Reason: "v4 tool source graph parity", Revision: rev,
	}
	req.CommandDigest, err = store.ComputeApplyTextureTurnWithSourceGraphDigest(req, graph)
	if err != nil {
		t.Fatalf("ComputeApplyTextureTurnWithSourceGraphDigest: %v", err)
	}
	res, err := rt.Store().ApplyTextureTurnWithSourceGraph(ctx, req, graph)
	if err != nil {
		t.Fatalf("ApplyTextureTurnWithSourceGraph: %v", err)
	}
	parsed, err := texturedoc.ParseTyped(res.Revision.BodyDoc)
	if err != nil {
		t.Fatal(err)
	}
	wantRefs := texturedoc.WalkTypedSourceRefs(parsed)
	gotRefs, err := rt.Store().ListTextureSourceRefsForRevisionByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, res.Revision.RevisionID)
	if err != nil {
		t.Fatalf("ListTextureSourceRefsForRevisionByScope: %v", err)
	}
	if len(gotRefs) != len(wantRefs) {
		t.Fatalf("got %d refs, want %d", len(gotRefs), len(wantRefs))
	}
	gotEntities, err := rt.Store().ListTextureSourceEntitiesForRevisionByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, res.Revision.RevisionID)
	if err != nil {
		t.Fatalf("ListTextureSourceEntitiesForRevisionByScope: %v", err)
	}
	if len(gotEntities) != 2 {
		t.Fatalf("got %d entities, want 2", len(gotEntities))
	}
}
