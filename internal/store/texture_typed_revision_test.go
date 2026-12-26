package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for typed choir.texture_doc.v2 and choir.texture_doc.v4 store persistence:
//  1. CreateRevision and ValidateCreateRevision accept valid v2 and v4 revisions
//     (claims, chart, graph, scene, transclusion, prose), derive content, and
//     persist/read back unchanged.
//  2. Malformed typed revisions (color presentation field, dangling
//     scene.target_block_id, missing derived_from, HTML/script in plain text,
//     mismatched content, v4-only chart block inside v2, legacy sidecar) are
//     refused with ErrInvalidTextureRevision without moving current_revision_id.
//  3. An owner-only draft containing only partial claim rows saves cleanly on
//     CreateRevision and preserves its owner-projected content.
//  4. Lifecycle-bound CommitLifecycleArtifactHeadWithSourceGraph,
//     validateTextureTurnSourceManifest, and textureTurnProjectSourceSet
//     round-trip a v4 revision with source_entities and refs deterministically
//     and refuse a tampered source graph.
//  5. A v4 code_block whose raw JSON is under 1 MiB but whose HTML-escaped
//     canonical json.Marshal output exceeds 1 MiB is refused by both
//     ValidateCreateRevision and CreateRevision without moving head.
//  6. Untrimmed source_entity_id (" src_a ") and coexisting trimmed/untrimmed
//     IDs ("src_a" + " src_a ") are refused by ValidateCreateRevision and
//     CreateRevision without moving head.
//  7. ApplyTextureTurnWithSourceGraph with a v4 revision writes the projected
//     source_set v1 marker whose derived Refs, Pinned, and BatchSet match the
//     row-based oracle byte-for-byte.

func typedTestEntities() []texturedoc.SourceEntity {
	mk := func(id, kind, uri, title string) texturedoc.SourceEntity {
		return texturedoc.SourceEntity{
			SourceEntityID: id,
			Target:         texturedoc.SourceTarget{Kind: kind, URI: uri},
			Selectors:      []texturedoc.SourceSelector{{Kind: "whole_resource"}, {Kind: "text_quote", Data: map[string]any{"exact": "excerpt"}}},
			Display:        texturedoc.SourceDisplay{Mode: "numbered_ref", Title: title},
			Evidence:       texturedoc.SourceEvidence{State: "available", OpenSurface: "source"},
			Provenance:     texturedoc.SourceEntityProvenance{CreatedBy: "test"},
			ReaderSnapshot: map[string]any{"text": "snapshot " + id},
		}
	}
	return []texturedoc.SourceEntity{
		mk("src_a", "web_url", "https://example.com/report", "Primary report"),
		mk("src_b", "web_url", "https://example.org/data", "Secondary data"),
	}
}

func typedTestV2Body() json.RawMessage {
	return json.RawMessage(`{
		"schema": "choir.texture_doc.v2",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-v2-root"},
			"content": [
				{
					"type": "paragraph",
					"attrs": {"id": "p-prose"},
					"content": [
						{"type": "text", "text": "Overview"},
						{"type": "source_ref", "attrs": {"id": "sr-1", "source_entity_id": "src_a", "display_mode": "numbered_ref"}},
						{"type": "text", "text": "."}
					]
				},
				{
					"type": "claims",
					"id": "cl-1",
					"rows": [
						{"id": "cl-1-r1", "claim": "Service uptime held steady.", "refs": [{"source_entity_id": "src_a"}], "verdict": "supported", "as_of": "2026-12-26"}
					],
					"derived_from": [{"source_entity_id": "src_a"}]
				},
				{
					"type": "transclusion",
					"id": "tr-1",
					"ref": {"source_entity_id": "src_b"},
					"quote": "Latency stayed flat across regions.",
					"caption": "Secondary data",
					"derived_from": [{"source_entity_id": "src_b"}]
				}
			]
		}
	}`)
}

func typedTestV4Body() json.RawMessage {
	return json.RawMessage(`{
		"schema": "choir.texture_doc.v4",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-v4-root"},
			"content": [
				{
					"type": "paragraph",
					"attrs": {"id": "p-prose"},
					"content": [
						{"type": "text", "text": "Briefing"},
						{"type": "source_ref", "attrs": {"id": "sr-1", "source_entity_id": "src_a", "display_mode": "numbered_ref"}},
						{"type": "text", "text": "."}
					]
				},
				{
					"type": "claims",
					"id": "cl-1",
					"rows": [
						{"id": "cl-1-r1", "claim": "Paper health stayed green.", "refs": [{"source_entity_id": "src_a"}], "verdict": "supported", "as_of": "2026-12-26"},
						{"id": "cl-1-r2", "claim": "Owner draft note.", "refs": [{"source_entity_id": "src_b"}], "verdict": "partial", "as_of": "2026-12-26"}
					],
					"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]
				},
				{
					"type": "chart",
					"id": "ch-1",
					"kind": "line",
					"x_mode": "date",
					"caption": "Published stories",
					"y_unit": "items",
					"series": [
						{
							"id": "pub",
							"label": "Published",
							"tone": "primary",
							"ref": {"source_entity_id": "src_a"},
							"points": [
								{"x": "2026-12-24", "y": 10},
								{"x": "2026-12-25", "y": 14, "ref": {"source_entity_id": "src_b"}}
							]
						}
					],
					"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]
				},
				{
					"type": "graph",
					"id": "gr-1",
					"layout": "dag",
					"caption": "Pipeline",
					"nodes": [
						{"id": "ingest", "label": "Ingest", "status": "ok", "ref": {"source_entity_id": "src_a"}},
						{"id": "publish", "label": "Publish", "status": "ok", "target_block_id": "ch-1"}
					],
					"edges": [
						{"from": "ingest", "to": "publish", "kind": "flows"}
					],
					"derived_from": [{"source_entity_id": "src_a"}]
				},
				{
					"type": "scene",
					"id": "sc-1",
					"caption": "Walkthrough",
					"fps": 10,
					"duration_frames": 40,
					"cues": [
						{"id": "cue-1", "start_frame": 0, "end_frame": 20, "target_block_id": "gr-1", "focus_ids": ["ingest"], "spoken_text": "Ingest reads sources.", "refs": [{"source_entity_id": "src_a"}]},
						{"id": "cue-2", "start_frame": 20, "end_frame": 40, "target_block_id": "ch-1", "focus_ids": ["pub"], "spoken_text": "Chart shows output.", "refs": [{"source_entity_id": "src_b"}]}
					],
					"derived_from": [{"source_entity_id": "src_a"}, {"source_entity_id": "src_b"}]
				},
				{
					"type": "transclusion",
					"id": "tr-1",
					"ref": {"source_entity_id": "src_b"},
					"quote": "Latency stayed flat.",
					"caption": "Secondary data",
					"derived_from": [{"source_entity_id": "src_b"}]
				}
			]
		}
	}`)
}

func TestStoreAcceptsTypedV2AndV4Revisions(t *testing.T) {
	now := time.Date(2026, 12, 26, 5, 0, 0, 0, time.UTC)
	entities := typedTestEntities()
	entitiesJSON, err := json.Marshal(entities)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		docID   string
		revID   string
		bodyDoc json.RawMessage
	}{
		{name: "v2", docID: "doc-typed-v2", revID: "rev-typed-v2", bodyDoc: typedTestV2Body()},
		{name: "v4", docID: "doc-typed-v4", revID: "rev-typed-v4", bodyDoc: typedTestV4Body()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := textureTestStore(t)
			if err := s.CreateDocument(context.Background(), types.Document{
				DocID: tc.docID, OwnerID: "user-1", Title: "Typed " + tc.name, CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				t.Fatalf("CreateDocument: %v", err)
			}
			parsed, err := texturedoc.ParseTyped(tc.bodyDoc)
			if err != nil {
				t.Fatalf("ParseTyped fixture: %v", err)
			}
			wantProj, err := texturedoc.ProjectTyped(parsed, entities, texturedoc.ProjectOptions{})
			if err != nil {
				t.Fatalf("ProjectTyped fixture: %v", err)
			}
			rev := types.Revision{
				RevisionID: tc.revID, DocID: tc.docID, OwnerID: "user-1",
				AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
				BodyDoc: tc.bodyDoc, SourceEntities: entitiesJSON, CreatedAt: now,
			}
			if err := ValidateCreateRevision(context.Background(), rev); err != nil {
				t.Fatalf("ValidateCreateRevision: %v", err)
			}
			if err := s.CreateRevision(context.Background(), rev); err != nil {
				t.Fatalf("CreateRevision: %v", err)
			}
			got, err := s.GetTextureRevisionOG(context.Background(), "user-1", tc.revID)
			if err != nil {
				t.Fatalf("GetTextureRevisionOG: %v", err)
			}
			if got.Content != wantProj.Text {
				t.Fatalf("Content = %q, want %q", got.Content, wantProj.Text)
			}
			roundTripped, err := texturedoc.ParseTyped(got.BodyDoc)
			if err != nil {
				t.Fatalf("stored BodyDoc ParseTyped: %v", err)
			}
			if roundTripped.Schema != parsed.Schema {
				t.Fatalf("stored Schema = %q, want %q", roundTripped.Schema, parsed.Schema)
			}
			var gotEntities []texturedoc.SourceEntity
			if err := json.Unmarshal(got.SourceEntities, &gotEntities); err != nil || len(gotEntities) != len(entities) {
				t.Fatalf("stored SourceEntities = %s err=%v", got.SourceEntities, err)
			}
		})
	}
}

func TestStoreRefusesMalformedTypedV2AndV4Revisions(t *testing.T) {
	now := time.Date(2026, 12, 26, 5, 0, 0, 0, time.UTC)
	entities := typedTestEntities()
	entitiesJSON, _ := json.Marshal(entities)

	s := textureTestStore(t)
	if err := s.CreateDocument(context.Background(), types.Document{
		DocID: "doc-typed-refuse", OwnerID: "user-1", Title: "Refusals", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	base := types.Revision{
		RevisionID: "rev-base-v4", DocID: "doc-typed-refuse", OwnerID: "user-1",
		AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
		BodyDoc: typedTestV4Body(), SourceEntities: entitiesJSON, CreatedAt: now,
	}
	if err := s.CreateRevision(context.Background(), base); err != nil {
		t.Fatalf("CreateRevision base: %v", err)
	}

	cases := []struct {
		name      string
		bodyDoc   json.RawMessage
		content   string
		citations json.RawMessage
		entities  json.RawMessage
	}{
		{
			name:    "color presentation field",
			bodyDoc: json.RawMessage(`{"schema":"choir.texture_doc.v4","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"claims","id":"c1","color":"red","rows":[{"id":"r1","claim":"Claim text.","refs":[{"source_entity_id":"src_a"}],"verdict":"supported","as_of":"2026-12-26"}],"derived_from":[{"source_entity_id":"src_a"}]}]}}`),
		},
		{
			name:    "dangling scene target_block_id",
			bodyDoc: json.RawMessage(`{"schema":"choir.texture_doc.v4","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"scene","id":"sc1","caption":"Bad","fps":10,"duration_frames":20,"cues":[{"id":"c1","start_frame":0,"end_frame":10,"target_block_id":"missing-block","spoken_text":"Missing target."}],"derived_from":[{"source_entity_id":"src_a"}]}]}}`),
		},
		{
			name:    "missing derived_from",
			bodyDoc: json.RawMessage(`{"schema":"choir.texture_doc.v4","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"claims","id":"c1","rows":[{"id":"r1","claim":"Claim text.","refs":[{"source_entity_id":"src_a"}],"verdict":"supported","as_of":"2026-12-26"}]}]}}`),
		},
		{
			name:    "html script in plain text",
			bodyDoc: json.RawMessage(`{"schema":"choir.texture_doc.v4","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"claims","id":"c1","rows":[{"id":"r1","claim":"<script>alert(1)</script>","refs":[{"source_entity_id":"src_a"}],"verdict":"supported","as_of":"2026-12-26"}],"derived_from":[{"source_entity_id":"src_a"}]}]}}`),
		},
		{
			name:    "mismatched content",
			bodyDoc: typedTestV4Body(),
			content: "completely unrelated content",
		},
		{
			name:    "v4 chart inside v2",
			bodyDoc: json.RawMessage(`{"schema":"choir.texture_doc.v2","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"chart","id":"ch1","kind":"line","x_mode":"date","caption":"Bad","series":[{"id":"s1","label":"S","tone":"primary","points":[{"x":"2026-12-25","y":1}]}],"derived_from":[{"source_entity_id":"src_a"}]}]}}`),
		},
		{
			name:      "legacy citations sidecar",
			bodyDoc:   typedTestV4Body(),
			citations: json.RawMessage(`[{"id":"old"}]`),
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ent := tc.entities
			if ent == nil {
				ent = entitiesJSON
			}
			rev := types.Revision{
				RevisionID: "rev-bad-" + string(rune('a'+i)), DocID: "doc-typed-refuse", OwnerID: "user-1",
				AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
				Content: tc.content, BodyDoc: tc.bodyDoc, SourceEntities: ent, Citations: tc.citations,
				ParentRevisionID: "rev-base-v4", CreatedAt: now,
			}
			if err := ValidateCreateRevision(context.Background(), rev); !errors.Is(err, ErrInvalidTextureRevision) {
				t.Fatalf("ValidateCreateRevision = %v, want ErrInvalidTextureRevision", err)
			}
			if err := s.CreateRevision(context.Background(), rev); !errors.Is(err, ErrInvalidTextureRevision) {
				t.Fatalf("CreateRevision = %v, want ErrInvalidTextureRevision", err)
			}
			doc, err := s.GetDocument(context.Background(), "doc-typed-refuse", "user-1")
			if err != nil {
				t.Fatalf("GetDocument: %v", err)
			}
			if doc.CurrentRevisionID != "rev-base-v4" {
				t.Fatalf("CurrentRevisionID moved to %q, want rev-base-v4", doc.CurrentRevisionID)
			}
		})
	}
}

func TestStoreSavesOwnerOnlyPartialClaimsV4Draft(t *testing.T) {
	now := time.Date(2026, 12, 26, 5, 0, 0, 0, time.UTC)
	entities := typedTestEntities()[:1]
	entitiesJSON, _ := json.Marshal(entities)
	bodyDoc := json.RawMessage(`{
		"schema": "choir.texture_doc.v4",
		"doc": {
			"type": "doc",
			"attrs": {"id": "doc-private-v4"},
			"content": [
				{
					"type": "claims",
					"id": "cl-priv",
					"rows": [
						{"id": "cl-priv-r1", "claim": "Unpublished draft finding.", "refs": [{"source_entity_id": "src_a"}], "verdict": "partial", "as_of": "2026-12-26"}
					],
					"derived_from": [{"source_entity_id": "src_a"}]
				}
			]
		}
	}`)
	s := textureTestStore(t)
	if err := s.CreateDocument(context.Background(), types.Document{
		DocID: "doc-priv", OwnerID: "user-1", Title: "Private v4 draft", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	rev := types.Revision{
		RevisionID: "rev-priv-1", DocID: "doc-priv", OwnerID: "user-1",
		AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
		BodyDoc: bodyDoc, SourceEntities: entitiesJSON, CreatedAt: now,
	}
	if err := s.CreateRevision(context.Background(), rev); err != nil {
		t.Fatalf("CreateRevision private draft: %v", err)
	}
	got, err := s.GetTextureRevisionOG(context.Background(), "user-1", "rev-priv-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Content, "Unpublished draft finding.") || !strings.Contains(got.Content, "(partial, as of 2026-12-26)") {
		t.Fatalf("owner draft Content = %q, want partial claim preserved", got.Content)
	}
}

func TestStoreTypedV4SourceGraphManifestAndProjectionRoundTrip(t *testing.T) {
	f := newProjectedFixture(t)
	ctx := context.Background()
	now := f.start.InitialRevision.CreatedAt.Add(time.Second)
	entities := typedTestEntities()
	entitiesJSON, err := json.Marshal(entities)
	if err != nil {
		t.Fatal(err)
	}
	rev := types.Revision{
		RevisionID: "rev-v4-graph", DocID: f.start.InitialDocument.DocID, OwnerID: f.start.OwnerID,
		ComputerID: f.start.ComputerID, TrajectoryID: f.start.TrajectoryID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "texture",
		BodyDoc: typedTestV4Body(), SourceEntities: entitiesJSON,
		ParentRevisionID: f.start.InitialRevision.RevisionID, CreatedAt: now,
	}
	prepared, _, _, err := prepareTextureRevisionV2(rev)
	if err != nil {
		t.Fatalf("prepareTextureRevisionV2: %v", err)
	}
	// Build manifest-order graph matching validateTextureTurnSourceManifest's
	// expectation, and verify textureTurnProjectSourceSet returns the exact
	// same entities and refs (sorted by canonical object ID).
	byLegacyID := make(map[string]TextureSourceEntityGraphRecord, len(entities))
	manifestGraph := TextureSourceGraphWriteSet{}
	for _, entity := range entities {
		rec, err := textureTurnExpectedSourceEntity(prepared, entity, f.caller.RunID)
		if err != nil {
			t.Fatalf("textureTurnExpectedSourceEntity: %v", err)
		}
		byLegacyID[entity.SourceEntityID] = rec
		manifestGraph.SourceEntities = append(manifestGraph.SourceEntities, rec)
	}
	parsed, err := texturedoc.ParseTyped(prepared.BodyDoc)
	if err != nil {
		t.Fatalf("ParseTyped: %v", err)
	}
	wantRefs := texturedoc.WalkTypedSourceRefs(parsed)
	manifestGraph.SourceRefs, err = textureTurnExpectedTypedSourceRefs(prepared, parsed, byLegacyID, f.caller.RunID)
	if err != nil {
		t.Fatalf("textureTurnExpectedTypedSourceRefs: %v", err)
	}
	if err := validateTextureTurnSourceManifest(prepared, manifestGraph, f.caller.RunID); err != nil {
		t.Fatalf("validateTextureTurnSourceManifest: %v", err)
	}

	graph, err := textureTurnProjectSourceSet(prepared, f.caller.RunID)
	if err != nil {
		t.Fatalf("textureTurnProjectSourceSet: %v", err)
	}
	if len(graph.SourceEntities) != 2 {
		t.Fatalf("SourceEntities = %d, want 2", len(graph.SourceEntities))
	}
	if len(graph.SourceRefs) != len(wantRefs) {
		t.Fatalf("SourceRefs = %d, want %d", len(graph.SourceRefs), len(wantRefs))
	}
	projEntityIDs := map[string]string{}
	for _, e := range graph.SourceEntities {
		projEntityIDs[e.CanonicalID] = e.VersionID
	}
	for _, e := range manifestGraph.SourceEntities {
		if projEntityIDs[e.CanonicalID] != e.VersionID {
			t.Fatalf("projected entity mismatch for %s: got %q want %q", e.CanonicalID, projEntityIDs[e.CanonicalID], e.VersionID)
		}
	}
	projRefIDs := map[string]string{}
	for _, r := range graph.SourceRefs {
		projRefIDs[r.CanonicalID] = r.VersionID
	}
	for _, r := range manifestGraph.SourceRefs {
		if projRefIDs[r.CanonicalID] != r.VersionID {
			t.Fatalf("projected ref mismatch for %s: got %q want %q", r.CanonicalID, projRefIDs[r.CanonicalID], r.VersionID)
		}
	}

	// Tampered source graph must be refused.
	tampered := manifestGraph
	tampered.SourceRefs = append([]TextureSourceRefGraphRecord(nil), manifestGraph.SourceRefs...)
	tampered.SourceRefs[0].BodyNodeID = "tampered-node"
	if err := validateTextureTurnSourceManifest(prepared, tampered, f.caller.RunID); err == nil {
		t.Fatal("expected validateTextureTurnSourceManifest to reject tampered source graph")
	}

	// Commit through CommitLifecycleArtifactHeadWithSourceGraph.
	snapshot, err := f.s.GetLifecycleSnapshot(ctx, f.start.OwnerID, f.start.ComputerID, f.start.TrajectoryID)
	if err != nil {
		t.Fatal(err)
	}
	cmd := types.CommitLifecycleArtifactHeadRequest{
		OwnerID: f.start.OwnerID, ComputerID: f.start.ComputerID, CommandID: "cmd-v4-graph",
		TrajectoryID: f.start.TrajectoryID, ExpectedLifecycleVersion: snapshot.Trajectory.LifecycleVersion,
		ExpectedHeadRevisionID: snapshot.HeadRevision.RevisionID, Revision: prepared,
	}
	cmd.CommandDigest, err = ComputeCommitLifecycleArtifactHeadWithSourceGraphDigest(cmd, manifestGraph)
	if err != nil {
		t.Fatalf("digest: %v", err)
	}
	res, err := f.s.CommitLifecycleArtifactHeadWithSourceGraph(ctx, cmd, manifestGraph)
	if err != nil {
		t.Fatalf("CommitLifecycleArtifactHeadWithSourceGraph: %v", err)
	}
	if res.Revision == nil || res.Revision.RevisionID != prepared.RevisionID {
		t.Fatalf("unexpected commit result: %+v", res.Revision)
	}
	gotRefs, err := f.s.ListTextureSourceRefsForRevisionByScope(ctx, f.start.OwnerID, f.start.ComputerID, f.start.InitialDocument.DocID, prepared.RevisionID)
	if err != nil {
		t.Fatalf("ListTextureSourceRefsForRevisionByScope: %v", err)
	}
	if len(gotRefs) != len(wantRefs) {
		t.Fatalf("persisted SourceRefs = %d, want %d", len(gotRefs), len(wantRefs))
	}
	gotEntities, err := f.s.ListTextureSourceEntitiesForRevisionByScope(ctx, f.start.OwnerID, f.start.ComputerID, f.start.InitialDocument.DocID, prepared.RevisionID)
	if err != nil {
		t.Fatalf("ListTextureSourceEntitiesForRevisionByScope: %v", err)
	}
	if len(gotEntities) != 2 {
		t.Fatalf("persisted SourceEntities = %d, want 2", len(gotEntities))
	}
}

func TestStoreTypedV4RejectsPostMarshalOversizeCodeBlock(t *testing.T) {
	now := time.Date(2026, 12, 26, 5, 0, 0, 0, time.UTC)
	entitiesJSON, err := json.Marshal(typedTestEntities()[:1])
	if err != nil {
		t.Fatal(err)
	}
	s := textureTestStore(t)
	if err := s.CreateDocument(context.Background(), types.Document{
		DocID: "doc-typed-oversize", OwnerID: "user-1", Title: "Oversize typed", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	base := types.Revision{
		RevisionID: "rev-base-ok", DocID: "doc-typed-oversize", OwnerID: "user-1",
		AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
		BodyDoc: typedTestV4Body(), SourceEntities: func() json.RawMessage { b, _ := json.Marshal(typedTestEntities()); return b }(), CreatedAt: now,
	}
	if err := s.CreateRevision(context.Background(), base); err != nil {
		t.Fatalf("CreateRevision base: %v", err)
	}

	payload := strings.Repeat("<a>&", 60000)
	oversizeDoc := map[string]any{
		"schema": "choir.texture_doc.v4",
		"doc": map[string]any{
			"type":  "doc",
			"attrs": map[string]any{"id": "d-over"},
			"content": []any{
				map[string]any{
					"type":    "code_block",
					"attrs":   map[string]any{"id": "cb1"},
					"content": []any{map[string]any{"type": "text", "text": payload}},
				},
				map[string]any{
					"type": "claims",
					"id":   "c1",
					"rows": []any{
						map[string]any{"id": "r1", "claim": "Small claim.", "refs": []any{map[string]any{"source_entity_id": "src_a"}}, "verdict": "supported", "as_of": "2026-12-26"},
					},
					"derived_from": []any{map[string]any{"source_entity_id": "src_a"}},
				},
			},
		},
	}
	bodyDoc, err := json.Marshal(oversizeDoc)
	if err != nil {
		t.Fatal(err)
	}
	// Sanity-check that HTML-escaped json.Marshal exceeds MaxDocBytes while
	// unescaped JSON sits well below it.
	if len(bodyDoc) <= texturedoc.MaxDocBytes {
		t.Fatalf("expected marshaled oversize body > %d bytes, got %d", texturedoc.MaxDocBytes, len(bodyDoc))
	}
	// Build unescaped JSON representing the exact wire payload an HTTP client sends.
	rawUnescaped := []byte(`{"schema":"choir.texture_doc.v4","doc":{"type":"doc","attrs":{"id":"d-over"},"content":[{"type":"code_block","attrs":{"id":"cb1"},"content":[{"type":"text","text":"` + payload + `"}]},{"type":"claims","id":"c1","rows":[{"id":"r1","claim":"Small claim.","refs":[{"source_entity_id":"src_a"}],"verdict":"supported","as_of":"2026-12-26"}],"derived_from":[{"source_entity_id":"src_a"}]}]}}`)
	if len(rawUnescaped) >= texturedoc.MaxDocBytes {
		t.Fatalf("expected unescaped input < %d bytes, got %d", texturedoc.MaxDocBytes, len(rawUnescaped))
	}
	rev := types.Revision{
		RevisionID: "rev-oversize", DocID: "doc-typed-oversize", OwnerID: "user-1",
		AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
		BodyDoc: rawUnescaped, SourceEntities: entitiesJSON, ParentRevisionID: "rev-base-ok", CreatedAt: now,
	}
	if err := ValidateCreateRevision(context.Background(), rev); !errors.Is(err, ErrInvalidTextureRevision) {
		t.Fatalf("ValidateCreateRevision = %v, want ErrInvalidTextureRevision", err)
	}
	if err := s.CreateRevision(context.Background(), rev); !errors.Is(err, ErrInvalidTextureRevision) {
		t.Fatalf("CreateRevision = %v, want ErrInvalidTextureRevision", err)
	}
	doc, err := s.GetDocument(context.Background(), "doc-typed-oversize", "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if doc.CurrentRevisionID != "rev-base-ok" {
		t.Fatalf("CurrentRevisionID moved to %q, want rev-base-ok", doc.CurrentRevisionID)
	}
}

func TestStoreTypedV4RejectsUntrimmedSourceEntityIDs(t *testing.T) {
	now := time.Date(2026, 12, 26, 5, 0, 0, 0, time.UTC)
	s := textureTestStore(t)
	if err := s.CreateDocument(context.Background(), types.Document{
		DocID: "doc-typed-ws", OwnerID: "user-1", Title: "Whitespace IDs", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	baseEntities, _ := json.Marshal(typedTestEntities())
	base := types.Revision{
		RevisionID: "rev-base-ws", DocID: "doc-typed-ws", OwnerID: "user-1",
		AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
		BodyDoc: typedTestV4Body(), SourceEntities: baseEntities, CreatedAt: now,
	}
	if err := s.CreateRevision(context.Background(), base); err != nil {
		t.Fatalf("CreateRevision base: %v", err)
	}

	reproAEntities := typedTestEntities()[:1]
	reproAEntities[0].SourceEntityID = " src_a "
	reproAEntitiesJSON, _ := json.Marshal(reproAEntities)
	reproABody := json.RawMessage(`{"schema":"choir.texture_doc.v4","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"claims","id":"c1","rows":[{"id":"r1","claim":"Claim text.","refs":[{"source_entity_id":" src_a "}],"verdict":"supported","as_of":"2026-12-26"}],"derived_from":[{"source_entity_id":" src_a "}]}]}}`)

	reproBEntities := typedTestEntities()
	reproBEntities[1].SourceEntityID = " src_a "
	reproBEntitiesJSON, _ := json.Marshal(reproBEntities)
	reproBBody := json.RawMessage(`{"schema":"choir.texture_doc.v4","doc":{"type":"doc","attrs":{"id":"d"},"content":[{"type":"claims","id":"c1","rows":[{"id":"r1","claim":"Claim one.","refs":[{"source_entity_id":"src_a"}],"verdict":"supported","as_of":"2026-12-26"},{"id":"r2","claim":"Claim two.","refs":[{"source_entity_id":" src_a "}],"verdict":"supported","as_of":"2026-12-26"}],"derived_from":[{"source_entity_id":"src_a"},{"source_entity_id":" src_a "}]}]}}`)

	for _, tc := range []struct {
		name     string
		revID    string
		body     json.RawMessage
		entities json.RawMessage
	}{
		{name: "repro A padded source_entity_id", revID: "rev-ws-a", body: reproABody, entities: reproAEntitiesJSON},
		{name: "repro B coexisting trimmed and padded", revID: "rev-ws-b", body: reproBBody, entities: reproBEntitiesJSON},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rev := types.Revision{
				RevisionID: tc.revID, DocID: "doc-typed-ws", OwnerID: "user-1",
				AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
				BodyDoc: tc.body, SourceEntities: tc.entities, ParentRevisionID: "rev-base-ws", CreatedAt: now,
			}
			if err := ValidateCreateRevision(context.Background(), rev); !errors.Is(err, ErrInvalidTextureRevision) {
				t.Fatalf("ValidateCreateRevision = %v, want ErrInvalidTextureRevision", err)
			}
			if err := s.CreateRevision(context.Background(), rev); !errors.Is(err, ErrInvalidTextureRevision) {
				t.Fatalf("CreateRevision = %v, want ErrInvalidTextureRevision", err)
			}
			doc, err := s.GetDocument(context.Background(), "doc-typed-ws", "user-1")
			if err != nil {
				t.Fatal(err)
			}
			if doc.CurrentRevisionID != "rev-base-ws" {
				t.Fatalf("CurrentRevisionID moved to %q, want rev-base-ws", doc.CurrentRevisionID)
			}
		})
	}
}

func TestStoreTypedV4ApplyTextureTurnProjectedSourceSetParity(t *testing.T) {
	f := newProjectedFixture(t)
	ctx := context.Background()
	entities := typedTestEntities()
	entitiesJSON, err := json.Marshal(entities)
	if err != nil {
		t.Fatal(err)
	}
	req := textureTurnBaseRequest(t, f.s, f.start, f.caller, types.TextureTurnRevision)
	req.CommandID, req.Reason = "texture-turn-v4-projected", "v4 source set"
	req.Revision = types.Revision{
		RevisionID: "rev-v4-projected", ParentRevisionID: req.ExpectedHeadRevisionID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
		BodyDoc: typedTestV4Body(), SourceEntities: entitiesJSON,
	}
	preview := req.Revision
	preview.OwnerID, preview.ComputerID, preview.TrajectoryID, preview.DocID = f.start.OwnerID, f.start.ComputerID, f.start.TrajectoryID, f.start.InitialDocument.DocID
	preview, _, _, err = prepareTextureRevisionV2(preview)
	if err != nil {
		t.Fatalf("prepareTextureRevisionV2: %v", err)
	}
	byLegacy := map[string]TextureSourceEntityGraphRecord{}
	var graph TextureSourceGraphWriteSet
	for _, entity := range entities {
		rec, err := textureTurnExpectedSourceEntity(preview, entity, f.caller.RunID)
		if err != nil {
			t.Fatal(err)
		}
		byLegacy[entity.SourceEntityID] = rec
		graph.SourceEntities = append(graph.SourceEntities, rec)
	}
	parsed, err := texturedoc.ParseTyped(preview.BodyDoc)
	if err != nil {
		t.Fatal(err)
	}
	graph.SourceRefs, err = textureTurnExpectedTypedSourceRefs(preview, parsed, byLegacy, f.caller.RunID)
	if err != nil {
		t.Fatal(err)
	}
	setTextureTurnDigest(t, &req, graph)
	result, err := f.s.ApplyTextureTurnWithSourceGraph(ctx, req, graph)
	if err != nil {
		t.Fatalf("ApplyTextureTurnWithSourceGraph: %v", err)
	}
	got := f.answers(t, result.Revision.RevisionID)
	want := f.oracle(t, *result.Revision, graph)
	if len(got.Refs) == 0 || len(got.Pinned) != 2 {
		t.Fatalf("unexpected projected counts: refs=%d pinned=%d", len(got.Refs), len(got.Pinned))
	}
	if !reflect.DeepEqual(got.Refs, want.Refs) {
		t.Fatalf("projected Refs differ from oracle:\ngot=%+v\nwant=%+v", got.Refs, want.Refs)
	}
	if !reflect.DeepEqual(got.Pinned, want.Pinned) {
		t.Fatalf("projected Pinned differ from oracle:\ngot=%+v\nwant=%+v", got.Pinned, want.Pinned)
	}
	if !reflect.DeepEqual(got.BatchSet, want.BatchSet) {
		t.Fatalf("projected BatchSet differs from oracle:\ngot=%+v\nwant=%+v", got.BatchSet, want.BatchSet)
	}
}
