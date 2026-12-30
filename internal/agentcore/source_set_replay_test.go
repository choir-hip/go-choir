package agentcore

// K7 station W2 (tape), failure 8 and the mixed tape: a Texture turn revision no longer writes its
// source-reference and source-entity rows; a computer's tape replayed into a
// fresh store must equal the live store (the whole-store witness, through
// ReplayCompleteness) and every reader of the replayed store must answer the
// same set as the live one. It fails if a reader's answer depends on
// anything the tape does not carry (a row written off the tape, or a marker
// the replay drops), or if the live store differs from its replay.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestSourceSetsSurviveTapeReplayOnAMixedTape(t *testing.T) {
	ctx := context.Background()
	computerID := "computer-source-set-replay"
	rt, _ := selfdevReplayRuntime(t, computerID)
	s := rt.store
	owner, docID := "owner-source-set", "doc-source-set"
	trajectoryID, texture := "trajectory-"+docID, agentprofile.Texture+":"+docID
	now := time.Now().UTC()
	start := types.StartLifecycleRequest{
		OwnerID: owner, ComputerID: computerID, CommandID: "start-" + docID, TrajectoryID: trajectoryID, Kind: types.TrajectoryKindDocument,
		SubjectRefs:     map[string]string{"artifact": "texture://documents/" + docID, "doc_id": docID},
		SettlementRule:  types.SettlementRule{Version: types.LifecycleReducerVersion, RequireNoOpenWorkItems: true, RequiredSubjectRefs: []string{"artifact"}},
		InitialWork:     types.WorkItemRecord{WorkItemID: "work-" + docID, Objective: "write", AssignedAgentID: texture, AuthorityProfile: agentprofile.Texture},
		InitialDocument: types.Document{DocID: docID, OwnerID: owner, ComputerID: computerID, TrajectoryID: trajectoryID, Title: "T", CreatedAt: now, UpdatedAt: now},
		InitialRevision: types.Revision{RevisionID: "rev-base", DocID: docID, OwnerID: owner, ComputerID: computerID, TrajectoryID: trajectoryID, AuthorKind: types.AuthorUser, AuthorLabel: owner, Content: "Draft.", CreatedAt: now},
		Agent:           types.AgentRecord{AgentID: texture, OwnerID: owner, ComputerID: computerID, Profile: agentprofile.Texture, Role: agentprofile.Texture, ChannelID: docID, CreatedAt: now, UpdatedAt: now},
	}
	start.StartRequestDigest, _ = choirstore.ComputeStartLifecycleRequestDigest(start)
	if _, err := s.StartLifecycle(ctx, start); err != nil {
		t.Fatalf("start lifecycle: %v", err)
	}
	caller := types.RunRecord{RunID: "run-source-set", OwnerID: owner, ComputerID: computerID, AgentID: texture,
		AgentProfile: agentprofile.Texture, AgentRole: agentprofile.Texture, ChannelID: docID, TrajectoryID: trajectoryID,
		State: types.RunRunning, CreatedAt: now, UpdatedAt: now}
	project := types.ReplaceLifecycleActivationRequest{OwnerID: owner, ComputerID: computerID, CommandID: "project-" + docID, TrajectoryID: trajectoryID, AgentID: texture, Run: caller}
	project.CommandDigest, _ = choirstore.ComputeReplaceLifecycleActivationDigest(project)
	if _, err := s.ReplaceLifecycleActivation(ctx, project); err != nil {
		t.Fatal(err)
	}

	head := "rev-base"
	revisions := []string{}
	// graphFor builds the write set a turn supplies, the exact projection of
	// the revision, from the strings of its one source entity.
	graphFor := func(id, parent, text, createdBy, title, description, kind, snapshot string) (json.RawMessage, json.RawMessage, choirstore.TextureSourceGraphWriteSet) {
		entity := texturedoc.SourceEntity{SourceEntityID: "src-1", Target: texturedoc.SourceTarget{Kind: kind, URI: "https://example.test/one"},
			ReaderSnapshot: snapshotMap(snapshot),
			Display:        texturedoc.SourceDisplay{Mode: "numbered_ref", Title: title, Description: description},
			Evidence:       texturedoc.SourceEvidence{State: "confirms", OpenSurface: "source"}, Provenance: texturedoc.SourceEntityProvenance{CreatedBy: createdBy}}
		doc := texturedoc.StructuredTextureDoc{Schema: texturedoc.SchemaV1, Doc: texturedoc.Node{Type: "doc", Attrs: map[string]any{"id": "root"}, Content: []texturedoc.Node{{
			Type: "paragraph", Attrs: map[string]any{"id": "p"}, Content: []texturedoc.Node{{Type: "text", Text: text},
				{Type: "source_ref", Attrs: map[string]any{"id": "ref", "source_entity_id": "src-1"}}}}}}}
		rawDoc, _ := json.Marshal(doc)
		rawEntities, _ := json.Marshal([]texturedoc.SourceEntity{entity})
		entityID, err := choirstore.BuildTextureSourceEntityCanonicalID(owner, owner+"\x00"+computerID, kind, "https://example.test/one")
		if err != nil {
			t.Fatal(err)
		}
		display := map[string]any{"display_mode": "numbered_ref"}
		if title != "" {
			display["title"] = title
		}
		if description != "" {
			display["description"] = description
		}
		entityMeta, _ := objectgraph.NormalizeMetadata(map[string]any{
			"schema_version": "choir.source_entity.v1", "legacy_entity_id": "src-1", "source_kind": kind,
			"target":  map[string]any{"kind": kind, "identity": "https://example.test/one", "uri": "https://example.test/one"},
			"display": display, "evidence": map[string]any{"state": "confirms", "open_surface": "source"}, "provenance": map[string]any{"created_by": createdBy},
			"texture_doc_id": docID, "texture_revision_id": id, "texture_parent_revision": parent, "computer_id": computerID, "created_run_id": caller.RunID,
		})
		entityBody := []byte(snapshot)
		entityVersion, entityHash, entityMeta, err := choirstore.TextureSourceGraphVersionID(choirstore.TextureSourceEntityObjectKind, entityBody, entityMeta)
		if err != nil {
			t.Fatal(err)
		}
		entityRec := choirstore.TextureSourceEntityGraphRecord{CanonicalID: entityID, OwnerID: owner, ComputerID: computerID, VersionID: entityVersion,
			ContentHash: entityHash, Body: entityBody, Metadata: entityMeta, LegacySourceEntityID: "src-1"}
		path := "doc.content[0].content[1]"
		pathHash := objectgraph.SHA256([]byte(path))
		occurrence := pathHash + "\x00ref\x00src-1"
		refID, err := choirstore.BuildTextureSourceRefCanonicalIDByScope(owner, computerID, id, occurrence)
		if err != nil {
			t.Fatal(err)
		}
		refMeta, _ := objectgraph.NormalizeMetadata(map[string]any{
			"identity_key": occurrence, "schema_version": "choir.source_ref.v1", "doc_id": docID, "texture_revision_id": id,
			"body_node_id": "ref", "body_node_path_hash": pathHash, "legacy_source_entity_id": "src-1",
			"source_entity_canonical_id": entityID, "source_entity_version_id": entityVersion, "display_mode": "numbered_ref",
			"citation_state": "cited", "texture_parent_revision_id": parent, "computer_id": computerID, "created_run_id": caller.RunID,
		})
		refRec := choirstore.TextureSourceRefGraphRecord{CanonicalID: refID, OwnerID: owner, ComputerID: computerID, DocID: docID, TextureRevisionID: id,
			BodyNodeID: "ref", BodyNodePathHash: pathHash, LegacySourceEntityID: "src-1", SourceEntityCanonicalID: entityID,
			SourceEntityVersionID: entityVersion, DisplayMode: "numbered_ref", CitationState: "cited", Metadata: refMeta}
		refVersion, refHash, refMeta, err := choirstore.TextureSourceGraphVersionID(choirstore.TextureSourceRefObjectKind, sourceRefBody(refRec), refMeta)
		if err != nil {
			t.Fatal(err)
		}
		refRec.VersionID, refRec.ContentHash, refRec.Metadata = refVersion, refHash, refMeta
		return rawDoc, rawEntities, choirstore.TextureSourceGraphWriteSet{SourceEntities: []choirstore.TextureSourceEntityGraphRecord{entityRec}, SourceRefs: []choirstore.TextureSourceRefGraphRecord{refRec}}
	}
	versions := func() (int64, int64) {
		snapshot, err := s.GetLifecycleSnapshot(ctx, owner, computerID, trajectoryID)
		if err != nil {
			t.Fatal(err)
		}
		agent, err := s.GetAgentByScope(ctx, owner, computerID, texture)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot.Trajectory.LifecycleVersion, agent.LifecycleVersion
	}

	// An old-form revision on the same tape: the owner-editor path still
	// writes rows (no token in its strings).
	{
		id := "rev-old"
		rawDoc, rawEntities, graph := graphFor(id, head, "Old form. ", "agent-old", "Plain title", "", "web_url", "")
		lifecycleVersion, _ := versions()
		command := types.CommitLifecycleArtifactHeadRequest{OwnerID: owner, ComputerID: computerID, CommandID: "commit-" + id, TrajectoryID: trajectoryID,
			ExpectedLifecycleVersion: lifecycleVersion, ExpectedHeadRevisionID: head,
			Revision: types.Revision{RevisionID: id, DocID: docID, ParentRevisionID: head, AuthorKind: types.AuthorUser, AuthorLabel: owner, BodyDoc: rawDoc, SourceEntities: rawEntities}}
		command.CommandDigest, _ = choirstore.ComputeCommitLifecycleArtifactHeadWithSourceGraphDigest(command, graph)
		if _, err := s.CommitLifecycleArtifactHeadWithSourceGraph(ctx, command, graph); err != nil {
			t.Fatalf("old-form revision: %v", err)
		}
		head = id
		revisions = append(revisions, id)
	}
	// Turn revisions: one the replay cannot change (marker, no rows), and
	// three it could (rows, no marker): a title equal to a desk token, a
	// researcher: prefix, and a canonical id quoted in a command_output
	// snapshot.
	type turn struct {
		id, createdBy, title, description, kind, snapshot string
		rows                                              bool
	}
	turns := []turn{
		{"rev-safe", "agent-one", "Plain title", "", "web_url", "", false},
		{"rev-title", "texture-agent", "Research", "", "web_url", "", true},
		{"rev-prefix", "agent-two", "Plain title", "researcher:doc-1", "web_url", "", true},
		{"rev-quote", "agent-three", "Plain title", "", "command_output", "see obj:choir.texture_revision:b3duZXI:key-abc", true},
	}
	rowRevisions := map[string]bool{"rev-old": true}
	for _, tn := range turns {
		rawDoc, rawEntities, graph := graphFor(tn.id, head, tn.id+". ", tn.createdBy, tn.title, tn.description, tn.kind, tn.snapshot)
		lifecycleVersion, callerVersion := versions()
		req := types.ApplyTextureTurnRequest{
			OwnerID: owner, ComputerID: computerID, CommandID: "turn-" + tn.id, DocumentID: docID, TrajectoryID: trajectoryID,
			CallerAgentID: texture, CallerRunID: caller.RunID,
			ExpectedLifecycleVersion: lifecycleVersion, ExpectedCallerLifecycleVersion: callerVersion,
			ExpectedHeadRevisionID: head, CallerWorkDisposition: types.WorkItemOpen, Outcome: types.TextureTurnRevision,
			Revision: types.Revision{RevisionID: tn.id, DocID: docID, ParentRevisionID: head, AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
				BodyDoc: rawDoc, SourceEntities: rawEntities},
			Reason: "revise",
		}
		req.CommandDigest, _ = choirstore.ComputeApplyTextureTurnWithSourceGraphDigest(req, graph)
		if _, err := s.ApplyTextureTurnWithSourceGraph(ctx, req, graph); err != nil {
			t.Fatalf("turn %s: %v", tn.id, err)
		}
		head = tn.id
		revisions = append(revisions, tn.id)
		if tn.rows {
			rowRevisions[tn.id] = true
		}
	}

	// The path each revision took: rows per revision, and the marker.
	refs, entities := map[string]int{}, map[string]int{}
	sourceRows, err := s.DB().QueryContext(ctx, `SELECT o.object_kind,b.body FROM og_objects o JOIN og_bodies b ON b.obj_id=o.obj_id WHERE o.object_kind IN ('choir.source_ref','choir.source_entity')`)
	if err != nil {
		t.Fatal(err)
	}
	defer sourceRows.Close()
	for sourceRows.Next() {
		var kind string
		var body []byte
		if err := sourceRows.Scan(&kind, objectgraph.ScanBody(&body)); err != nil {
			t.Fatal(err)
		}
		var record struct {
			Revision string `json:"texture_revision_id"`
			Metadata struct {
				Revision string `json:"texture_revision_id"`
			} `json:"metadata"`
		}
		if err := json.Unmarshal(body, &record); err != nil {
			t.Fatal(err)
		}
		if kind == "choir.source_ref" {
			refs[record.Revision]++
		} else {
			entities[record.Metadata.Revision]++
		}
	}
	if err := sourceRows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, id := range revisions {
		refRows, entityRows := refs[id], entities[id]
		rows := refRows + entityRows
		if rowRevisions[id] && (refRows != 1 || entityRows != 1) {
			t.Fatalf("%s: %d ref rows and %d entity rows, want one of each", id, refRows, entityRows)
		}
		var marked int
		if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE object_kind='choir.texture_revision' AND json_extract(metadata,'$.source_set') IS NOT NULL AND json_extract(metadata,'$.revision_id')=?`, id).Scan(&marked); err != nil {
			t.Fatal(err)
		}
		switch {
		case rowRevisions[id] && (rows == 0 || marked != 0):
			t.Fatalf("%s: rows=%d marked=%d; want its rows and no marker", id, rows, marked)
		case !rowRevisions[id] && (rows != 0 || marked != 1):
			t.Fatalf("%s: rows=%d marked=%d; want no rows and the marker", id, rows, marked)
		}
	}

	report, err := rt.ReplayCompleteness(ctx, computerID)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Result.Equivalent() {
		t.Fatalf("live store differs from its tape replay: %#v", report.Result)
	}

	replay, err := choirstore.OpenFresh(filepath.Join(t.TempDir(), "replay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	if err := rt.eventAppender.ReconstructInto(ctx, replay); err != nil {
		t.Fatal(err)
	}
	for _, id := range revisions {
		liveRefs, err := s.ListTextureSourceRefsForRevisionByScope(ctx, owner, computerID, docID, id)
		if err != nil || len(liveRefs) != 1 {
			t.Fatalf("live refs of %s = %d, %v; want 1", id, len(liveRefs), err)
		}
		replayRefs, err := replay.ListTextureSourceRefsForRevisionByScope(ctx, owner, computerID, docID, id)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := json.Marshal(liveRefs)
		b, _ := json.Marshal(replayRefs)
		if len(replayRefs) != 1 {
			t.Fatalf("replayed refs of %s = %d, want 1", id, len(replayRefs))
		}
		// A revision whose rows hold a leaf the replay upcasts (the unsafe
		// ones) is a row path: the replay rewrites the deposited row exactly
		// as it did before this change (ogLeafMigrate over every leaf of the
		// row's body and metadata, store/vocab_upcast_deposit.go
		// upcastObjectOp), so its answers may differ from the live ones in
		// those leaves. That is not new and not fixed here; the test states
		// it by comparing the revisions the replay cannot change exactly and
		// logging the others.
		if string(a) != string(b) {
			t.Fatalf("replayed refs of %s differ:\n live %s\n replay %s", id, a, b)
		}
		liveEnts, err := s.ListTextureSourceEntitiesForRevisionByScope(ctx, owner, computerID, docID, id)
		if err != nil || len(liveEnts) != 1 {
			t.Fatalf("live entities of %s = %d, %v", id, len(liveEnts), err)
		}
		replayEnts, err := replay.ListTextureSourceEntitiesForRevisionByScope(ctx, owner, computerID, docID, id)
		if err != nil {
			t.Fatal(err)
		}
		a, _ = json.Marshal(liveEnts)
		b, _ = json.Marshal(replayEnts)
		if len(replayEnts) != 1 {
			t.Fatalf("replayed entities of %s = %d, want 1", id, len(replayEnts))
		}
		// The documented pre-existing behaviour, asserted so that a fix of it
		// fails here and is accepted deliberately: the rows of these two
		// revisions hold a leaf the replay upcasts ("Research" in a title, a
		// researcher: prefix), so the replayed entity differs from the live
		// one. The other revisions, row path or not, are equal.
		divergent := id == "rev-title" || id == "rev-prefix"
		if divergent != (string(a) != string(b)) {
			t.Fatalf("replayed entities of %s: differ=%v, want %v\n live %s\n replay %s", id, string(a) != string(b), divergent, a, b)
		}
	}
}

// sourceRefBody is the body the ref's version id hashes (the store's
// sourceRefVersionBody, which is not exported).
func sourceRefBody(rec choirstore.TextureSourceRefGraphRecord) []byte {
	payload, _ := json.Marshal(struct {
		DocID                   string `json:"doc_id"`
		TextureRevisionID       string `json:"texture_revision_id"`
		BodyNodeID              string `json:"body_node_id,omitempty"`
		BodyNodePathHash        string `json:"body_node_path_hash,omitempty"`
		SourceEntityCanonicalID string `json:"source_entity_canonical_id"`
		SourceEntityVersionID   string `json:"source_entity_version_id"`
		DisplayMode             string `json:"display_mode"`
		CitationState           string `json:"citation_state"`
	}{rec.DocID, rec.TextureRevisionID, rec.BodyNodeID, rec.BodyNodePathHash, rec.SourceEntityCanonicalID, rec.SourceEntityVersionID, rec.DisplayMode, rec.CitationState})
	return payload
}

func snapshotMap(text string) map[string]any {
	if text == "" {
		return nil
	}
	return map[string]any{"text": text}
}
