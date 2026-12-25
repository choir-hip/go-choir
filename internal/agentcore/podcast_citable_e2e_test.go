package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/sourcecontract"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Failure list (written before code):
//  E1 Authoring a story citing podcast:clip:clip-1 and podcast:ep:ep-1#t=10000-40000
//     resolves via corpusd GET /internal/platform/published/podcast with zero web_capture
//     writes, builds schema-valid audio/transcript SourceEntities with timestamp_range
//     selectors, and pins ref.Doc to canonical IDs and CIDs (clip:0, seg:3).
//  E2 Law L9 (citedProvenanceInScope) resolves bounded podcast transcript spans via
//     Target.URI (never requesting an unbounded transcript), uses feed_url/audio_url
//     (never podcast: pseudo-URI) for external publisher provenance, and counts a
//     featured podcast plus one external web capture as 2 independent external publishers.
//  E3 emitTextureRevisionCitations does not misclassify podcast citations as Choir-owned
//     CiteTranscludes and emits zero bogus web_capture CiteSupports edges.

func TestPodcastCitableGuestE2EAndLawL9(t *testing.T) {
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner := "owner-pod"
	computer := rt.cfg.ComputerID
	now := time.Date(2026, 12, 25, 5, 0, 0, 0, time.UTC)

	clipSuffix := objectgraph.StableSuffixFromKey("clip-1")
	clipCanon, err := objectgraph.BuildCanonicalID(objectgraph.ObjectKind("choir.podcast_clip"), "platform", clipSuffix)
	if err != nil {
		t.Fatalf("BuildCanonicalID clip: %v", err)
	}
	trCanon, err := objectgraph.BuildCanonicalID(objectgraph.ObjectKind("choir.podcast_transcript"), "platform", objectgraph.StableSuffixFromKey("ep-1"))
	if err != nil {
		t.Fatalf("BuildCanonicalID transcript: %v", err)
	}
	reutersCanon, err := objectgraph.BuildCanonicalID(objectgraph.WebCaptureObjectKind, owner, "cap-reuters-pod")
	if err != nil {
		t.Fatalf("BuildCanonicalID reuters: %v", err)
	}
	const spanURI = "podcast:ep:ep-1#t=10000-40000"
	const clipQuote = "The harbor commission voted to reopen berth four at dawn."
	const spanQuote = "Crews cleared the east channel after overnight dredging wrapped."

	var captureWrites int
	var podcastQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/platform/captures" && r.Method == http.MethodPost {
			captureWrites++
			t.Errorf("unexpected web_capture write for podcast citation")
			http.Error(w, "no", http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/internal/platform/captures/"+reutersCanon {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"capture_id": reutersCanon,
				"doc_hash":   "sha256:reutershash",
				"url":        "https://www.reuters.com/world/us/harbor-reopens-2026-12-25/",
				"title":      "Harbor reopens",
				"blocks":     []map[string]any{{"id": "p1", "kind": "paragraph", "text": "Shipping resumed early Friday after inspection teams cleared berth four."}},
			})
			return
		}
		if r.URL.Path != "/internal/platform/published/podcast" {
			http.NotFound(w, r)
			return
		}
		podcastQueries = append(podcastQueries, r.URL.RawQuery)
		switch {
		case r.URL.Query().Get("clip_id") == clipSuffix:
			t.Errorf("canonical clip ID stripped to bare suffix %q (would double-hash on corpusd)", clipSuffix)
			http.NotFound(w, r)
		case r.URL.Query().Get("clip_id") == "clip-1" || r.URL.Query().Get("clip_id") == clipCanon:
			_ = json.NewEncoder(w).Encode(researchtools.PublishedPodcastResult{
				SourceKind:   "podcast_clip",
				CanonicalID:  clipCanon,
				VersionHash:  "sha256:clip-v1",
				ClipID:       "clip-1",
				EpisodeID:    "ep-1",
				Show:         "NPR News",
				EpisodeTitle: "Morning Brief",
				FeedURL:      "https://feeds.npr.org/500005/podcast.xml",
				AudioURL:     "https://audio.npr.org/ep-1.mp3",
				StartSec:     120,
				EndSec:       180,
				Quote:        clipQuote,
				URL:          "podcast:clip:clip-1",
				Blocks:       []researchtools.PublishedPodcastBlock{{ID: "clip:0", Kind: "podcast_clip", Text: clipQuote}},
			})
		case r.URL.Query().Get("episode_id") == "ep-1" && r.URL.Query().Get("start") == "10" && r.URL.Query().Get("end") == "40":
			_ = json.NewEncoder(w).Encode(researchtools.PublishedPodcastResult{
				SourceKind:   "podcast_transcript",
				CanonicalID:  trCanon,
				VersionHash:  "sha256:tr-v1",
				EpisodeID:    "ep-1",
				Show:         "NPR News",
				EpisodeTitle: "Morning Brief",
				FeedURL:      "https://feeds.npr.org/500005/podcast.xml",
				AudioURL:     "https://audio.npr.org/ep-1.mp3",
				StartSec:     10,
				EndSec:       40,
				URL:          spanURI,
				Blocks:       []researchtools.PublishedPodcastBlock{{ID: "seg:3", Kind: "transcript_segment", Text: spanQuote}},
			})
		default:
			t.Errorf("unexpected podcast query: %s", r.URL.RawQuery)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sink := researchtools.NewCorpusdCaptureSink(srv.URL)
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	rt.SetTextureCaptures(researchtools.NewTextureCaptures(sink, computer))

	// Verify ReadCapture goes straight to published/podcast without web_capture.
	rawRead, err := sink.ReadCapture(ctx, "podcast:clip:clip-1", 0, 4096)
	if err != nil {
		t.Fatalf("ReadCapture clip: %v", err)
	}
	if !strings.Contains(string(rawRead), clipCanon) {
		t.Fatalf("unexpected ReadCapture output: %s", rawRead)
	}

	base := texturedoc.StructuredTextureDoc{
		Schema: texturedoc.SchemaV1,
		Doc: texturedoc.Node{
			Type:  "doc",
			Attrs: map[string]any{"id": "doc-pod"},
			Content: []texturedoc.Node{
				{Type: "paragraph", Attrs: map[string]any{"id": "p1"}, Content: []texturedoc.Node{{Type: "text", Text: "Opening."}}},
			},
		},
	}
	applied, err := texturewrite.Apply(ctx, texturewrite.Input{
		OwnerID:  owner,
		DocID:    "doc-pod",
		Seed:     "rev-pod1",
		Base:     base,
		Resolver: rt.TextureCaptures(),
		Script: "@all\n# Harbor reopens\n\n" +
			"Commissioners voted to reopen berth four {{cite podcast:clip:clip-1 \"" + clipQuote + "\"}} " +
			"after crews cleared the east channel {{cite " + spanURI + " \"" + spanQuote + "\"}} " +
			"as shipping resumed early Friday {{cite " + reutersCanon + " \"Shipping resumed early Friday after inspection teams cleared berth four.\"}}.",
	})
	if err != nil {
		t.Fatalf("texturewrite.Apply: %v", err)
	}
	if len(applied.Entities) != 3 {
		t.Fatalf("entities len = %d, want 3: %+v", len(applied.Entities), applied.Entities)
	}
	var sawAudio, sawTranscript bool
	for _, e := range applied.Entities {
		if e.Target.Kind == sourcecontract.SourceKindAudio && e.Target.ID == clipCanon && len(e.Selectors) == 1 && e.Selectors[0].Kind == sourcecontract.SelectorKindTimestampRange {
			sawAudio = true
		}
		if e.Target.Kind == sourcecontract.SourceKindTranscript && e.Target.ID == trCanon && e.Target.URI == spanURI && len(e.Selectors) == 1 && e.Selectors[0].Kind == sourcecontract.SelectorKindTimestampRange {
			sawTranscript = true
		}
	}
	if !sawAudio || !sawTranscript {
		t.Fatalf("missing audio/transcript entity: sawAudio=%v sawTranscript=%v entities=%+v", sawAudio, sawTranscript, applied.Entities)
	}
	bodyJSON, err := json.Marshal(applied.Doc)
	if err != nil {
		t.Fatal(err)
	}
	entJSON, err := json.Marshal(applied.Entities)
	if err != nil {
		t.Fatal(err)
	}
	rev := types.Revision{
		DocID:          "doc-pod",
		RevisionID:     "rev-pod1",
		BodyDoc:        bodyJSON,
		SourceEntities: entJSON,
	}

	// E2: Law L9 counts external podcast feed (npr.org) + external web capture (reuters.com).
	pubs, _, _, err := rt.citedProvenanceInScope(ctx, owner, computer, "doc-pod", rev)
	if err != nil {
		t.Fatalf("citedProvenanceInScope: %v", err)
	}
	if len(pubs) != 2 {
		t.Fatalf("citedProvenanceInScope publishers = %v, want 2 (npr + reuters)", pubs)
	}
	var sawNPR, sawReuters bool
	for _, p := range pubs {
		if worldmachine.IsChoirOwnedHost(p) {
			t.Fatalf("Law L9 violation: Choir host %q counted for podcast", p)
		}
		if strings.Contains(p, "npr.org") {
			sawNPR = true
		}
		if p == "reuters.com" {
			sawReuters = true
		}
	}
	if !sawNPR || !sawReuters {
		t.Fatalf("expected npr.org and reuters.com in %v", pubs)
	}

	// E3: emitTextureRevisionCitations emits neither CiteTranscludes nor bogus web_capture CiteSupports for podcasts.
	wm := rt.store.WorldMachine(owner, computer)
	revEv := wmTextureRevEventID("rev-pod1")
	author := wmStoryDeskEntityID("doc-pod")
	if err := wm.Call(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               revEv,
			AuthorEntityID:   author,
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        now,
			JoinedEntities:   []string{"doc:doc-pod", author},
			TopicTags:        []string{"document:write", "doc:doc-pod", "version:v1"},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{Probability: 1.0, TargetKind: "texture_revision", Summary: "doc-pod"},
		},
	}); err != nil {
		t.Fatalf("wm.Call: %v", err)
	}
	rt.emitTextureRevisionCitations(ctx, wm, owner, computer, "doc-pod", revEv, author, &rev, nil, nil, nil, now)
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range snap.Citations {
		if c.FromEventID == revEv && c.Kind == worldmachine.CiteTranscludes {
			t.Fatalf("unexpected CiteTranscludes for podcast citation: %+v", c)
		}
		if c.FromEventID == revEv && c.Kind == worldmachine.CiteSupports && (strings.Contains(c.ToEventID, "podcast_clip") || strings.Contains(c.ToEventID, "podcast_transcript")) {
			t.Fatalf("unexpected CiteSupports for corpus podcast citation: %+v", c)
		}
	}
	if captureWrites != 0 {
		t.Fatalf("captureWrites = %d, want 0", captureWrites)
	}
	if len(podcastQueries) == 0 {
		t.Fatal("expected podcast corpusd queries")
	}

	// E4: observeCaptureEgressWorldMachine ignores corpus podcast reads.
	rawPod, _ := json.Marshal(researchtools.PublishedPodcastResult{
		SourceKind:  "podcast_clip",
		CanonicalID: clipCanon,
		ClipID:      "clip-1",
		Blocks:      []researchtools.PublishedPodcastBlock{{ID: "clip:0", Text: clipQuote}},
	})
	rawReq, _ := json.Marshal(yaegikernel.ReadCapturePayload{CaptureID: "podcast:clip:clip-1"})
	rt.observeCaptureEgressWorldMachine(ctx, "texture", toolregistry.ExecutionContext{
		OwnerID: owner, ComputerID: computer, RunID: "run-pod", AgentID: "texture:doc-pod",
	}, yaegikernel.ActionReadCapture, rawReq, rawPod)
	if state := rt.wmCaptureStateForRun("run-pod"); state != nil {
		state.mu.Lock()
		nRaw, nScored := len(state.rawRead), len(state.scored)
		state.mu.Unlock()
		if nRaw != 0 || nScored != 0 {
			t.Fatalf("corpus podcast read entered capture-desk raw audit: raw=%d scored=%d", nRaw, nScored)
		}
	}
}

func TestPodcastTranscriptSpansSupportJudgeAndHeldHead(t *testing.T) {
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner := "owner-pod-sj"
	computer := rt.cfg.ComputerID
	now := time.Date(2026, 12, 25, 5, 30, 0, 0, time.UTC)

	trCanon, err := objectgraph.BuildCanonicalID(objectgraph.ObjectKind("choir.podcast_transcript"), "platform", objectgraph.StableSuffixFromKey("ep-2"))
	if err != nil {
		t.Fatalf("BuildCanonicalID transcript: %v", err)
	}
	const spanA = "podcast:ep:ep-2#t=10000-40000"
	const spanB = "podcast:ep:ep-2#t=600000-640000"
	const textA = "Port commissioners voted unanimously to reopen berth four on Friday morning."
	const textB = "Evening inspection teams confirmed that east channel depth exceeded twelve meters."

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/platform/published/podcast" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("episode_id") != "ep-2" {
			t.Errorf("unexpected podcast query: %s", r.URL.RawQuery)
			http.NotFound(w, r)
			return
		}
		switch {
		case r.URL.Query().Get("start") == "10" && r.URL.Query().Get("end") == "40":
			_ = json.NewEncoder(w).Encode(researchtools.PublishedPodcastResult{
				SourceKind: "podcast_transcript", CanonicalID: trCanon, VersionHash: "sha256:ep2",
				EpisodeID: "ep-2", Show: "NPR News", EpisodeTitle: "Harbor Report",
				FeedURL: "https://feeds.npr.org/500005/podcast.xml", AudioURL: "https://audio.npr.org/ep-2.mp3",
				StartSec: 10, EndSec: 40, URL: spanA,
				Blocks: []researchtools.PublishedPodcastBlock{{ID: "seg:1", Kind: "transcript_segment", Text: textA}},
			})
		case r.URL.Query().Get("start") == "600" && r.URL.Query().Get("end") == "640":
			_ = json.NewEncoder(w).Encode(researchtools.PublishedPodcastResult{
				SourceKind: "podcast_transcript", CanonicalID: trCanon, VersionHash: "sha256:ep2",
				EpisodeID: "ep-2", Show: "NPR News", EpisodeTitle: "Harbor Report",
				FeedURL: "https://feeds.npr.org/500005/podcast.xml", AudioURL: "https://audio.npr.org/ep-2.mp3",
				StartSec: 600, EndSec: 640, URL: spanB,
				Blocks: []researchtools.PublishedPodcastBlock{{ID: "seg:90", Kind: "transcript_segment", Text: textB}},
			})
		default:
			t.Errorf("unexpected span query: %s", r.URL.RawQuery)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sink := researchtools.NewCorpusdCaptureSink(srv.URL)
	rt.SetTextureCaptures(researchtools.NewTextureCaptures(sink, computer))

	// B1 + B2: askJevForSupport reads BOTH distinct spans of the same episode via Ref.URI
	// (single cite and grouped cite) without colliding in byDoc or leaving pairs pending.
	jev := &fakeSupportJudge{choice: "yes"}
	rt.SetCandidateJudge(jev)
	refA := types.Ref{Doc: trCanon, Version: "sha256:ep2", CID: "seg:1", Hash: texturewrite.TextHash(textA), Quote: textA, URI: spanA}
	refB := types.Ref{Doc: trCanon, Version: "sha256:ep2", CID: "seg:90", Hash: texturewrite.TextHash(textB), Quote: textB, URI: spanB}
	single := types.CitationPair{Key: "k-single", Text: "Berth four reopened Friday morning.", Cited: refA, Matcher: quotematch.Version}
	grouped := types.CitationPair{Key: "k-group", Text: "Berth four reopened with deep channel clearance.", Cited: refA, Group: []types.Ref{refA, refB}, Matcher: quotematch.Version}
	verdicts, err := rt.askJevForSupport(ctx, owner, "run-pod-sj", []types.SupportVerdict{
		{Key: single.Key, Pair: &single},
		{Key: grouped.Key, Pair: &grouped},
	})
	if err != nil {
		t.Fatalf("askJevForSupport: %v", err)
	}
	if len(verdicts) != 2 {
		t.Fatalf("askJevForSupport returned %d verdicts, want 2: %+v", len(verdicts), verdicts)
	}
	if !strings.Contains(jev.state, textA) || !strings.Contains(jev.state, textB) {
		t.Fatalf("Jev state missed one of the two transcript spans: %s", jev.state)
	}

	// B2: heldHeadReason resolves a stored single-span podcast citation through CitedCaptureRefs + PodcastLookupKey.
	const docID = "doc-pod-held"
	const trajectoryID = "traj-pod-held"
	const textureAgent = agentprofile.Texture + ":" + docID
	seedBodyJSON, _ := json.Marshal(texturewrite.PlainDoc(docID, "rev-seed-"+docID, "Seed."))
	start := types.StartLifecycleRequest{
		OwnerID: owner, ComputerID: computer, CommandID: "start-" + docID, TrajectoryID: trajectoryID, Kind: types.TrajectoryKindStory,
		SubjectRefs:     map[string]string{"artifact": "texture://documents/" + docID, "doc_id": docID, types.StoryRefPublish: types.CastPublishAuto, types.StoryRefOriginDesk: "management"},
		SettlementRule:  types.SettlementRule{Version: types.LifecycleReducerVersion, RequireNoOpenWorkItems: true, RequiredSubjectRefs: []string{"artifact"}},
		InitialWork:     types.WorkItemRecord{WorkItemID: "work-" + docID, Objective: "write story", AssignedAgentID: textureAgent, AuthorityProfile: agentprofile.Texture},
		InitialDocument: types.Document{DocID: docID, OwnerID: owner, ComputerID: computer, TrajectoryID: trajectoryID, Title: "Harbor Report", CreatedAt: now, UpdatedAt: now},
		InitialRevision: types.Revision{RevisionID: "rev-seed-" + docID, DocID: docID, OwnerID: owner, ComputerID: computer, TrajectoryID: trajectoryID, AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent", BodyDoc: seedBodyJSON, SourceEntities: json.RawMessage("[]"), Metadata: json.RawMessage(`{"revision_role":"seed"}`), CreatedAt: now},
		Agent:           types.AgentRecord{AgentID: textureAgent, OwnerID: owner, ComputerID: computer, Profile: agentprofile.Texture, Role: agentprofile.Texture, ChannelID: docID, CreatedAt: now, UpdatedAt: now},
	}
	start.StartRequestDigest, _ = store.ComputeStartLifecycleRequestDigest(start)
	if _, err := rt.store.StartLifecycle(ctx, start); err != nil {
		t.Fatalf("StartLifecycle: %v", err)
	}
	caller := types.RunRecord{RunID: "run-pod-held", OwnerID: owner, ComputerID: computer, AgentID: textureAgent, AgentProfile: agentprofile.Texture, AgentRole: agentprofile.Texture, ChannelID: docID, TrajectoryID: trajectoryID, State: types.RunRunning, CreatedAt: now, UpdatedAt: now}
	project := types.ReplaceLifecycleActivationRequest{OwnerID: owner, ComputerID: computer, CommandID: "proj-" + docID, TrajectoryID: trajectoryID, AgentID: textureAgent, Run: caller}
	project.CommandDigest, _ = store.ComputeReplaceLifecycleActivationDigest(project)
	if _, err := rt.store.ReplaceLifecycleActivation(ctx, project); err != nil {
		t.Fatalf("ReplaceLifecycleActivation: %v", err)
	}
	snap, err := rt.store.GetLifecycleSnapshot(ctx, owner, computer, trajectoryID)
	if err != nil {
		t.Fatal(err)
	}
	ag, err := rt.store.GetAgentByScope(ctx, owner, computer, textureAgent)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := texturewrite.Apply(ctx, texturewrite.Input{
		OwnerID: owner, DocID: docID, Seed: "rev-1-" + docID,
		Base:     texturedoc.StructuredTextureDoc{Schema: texturedoc.SchemaV1, Doc: texturedoc.Node{Type: "doc", Attrs: map[string]any{"id": docID}, Content: []texturedoc.Node{{Type: "paragraph", Attrs: map[string]any{"id": "p1"}, Content: []texturedoc.Node{{Type: "text", Text: "Draft."}}}}}},
		Resolver: rt.TextureCaptures(),
		Script:   "@all\n# Harbor Report\n\nCommissioners reopened berth four {{cite " + spanA + " \"" + textA + "\"}}.",
	})
	if err != nil {
		t.Fatalf("texturewrite.Apply: %v", err)
	}
	bodyJSON, _ := json.Marshal(applied.Doc)
	entJSON, _ := json.Marshal(applied.Entities)
	ent := applied.Entities[0]
	entCanonID, err := store.BuildTextureSourceEntityCanonicalID(owner, owner+"\x00"+computer, ent.Target.Kind, ent.Target.URI)
	if err != nil {
		t.Fatalf("BuildTextureSourceEntityCanonicalID: %v", err)
	}
	entMeta, _ := objectgraph.NormalizeMetadata(map[string]any{
		"schema_version": "choir.source_entity.v1", "legacy_entity_id": ent.SourceEntityID, "source_kind": ent.Target.Kind,
		"target":         map[string]any{"kind": ent.Target.Kind, "identity": ent.Target.URI, "uri": ent.Target.URI, "id": ent.Target.ID, "metadata": ent.Target.Metadata},
		"display":        map[string]any{"display_mode": ent.Display.Mode, "title": ent.Display.Title},
		"evidence":       map[string]any{"state": ent.Evidence.State, "open_surface": ent.Evidence.OpenSurface},
		"provenance":     map[string]any{"created_by": ent.Provenance.CreatedBy},
		"selectors":      ent.Selectors,
		"texture_doc_id": docID, "texture_revision_id": "rev-1-" + docID, "texture_parent_revision": start.InitialRevision.RevisionID, "computer_id": computer, "created_run_id": caller.RunID,
	})
	entVersion, entHash, entMeta, err := store.TextureSourceGraphVersionID(store.TextureSourceEntityObjectKind, nil, entMeta)
	if err != nil {
		t.Fatalf("TextureSourceGraphVersionID entity: %v", err)
	}
	entRec := store.TextureSourceEntityGraphRecord{
		CanonicalID: entCanonID, OwnerID: owner, ComputerID: computer, VersionID: entVersion,
		ContentHash: entHash, Metadata: entMeta, LegacySourceEntityID: ent.SourceEntityID,
	}
	refNodeID, refPath := "", ""
	for i, blk := range applied.Doc.Doc.Content {
		for j, child := range blk.Content {
			if child.Type == "source_ref" {
				refNodeID, _ = child.Attrs["id"].(string)
				refPath = fmt.Sprintf("doc.content[%d].content[%d]", i, j)
				break
			}
		}
		if refNodeID != "" {
			break
		}
	}
	if refNodeID == "" {
		t.Fatal("missing source_ref node in applied.Doc")
	}
	pathHash := objectgraph.SHA256([]byte(refPath))
	occurrence := pathHash + "\x00" + refNodeID + "\x00" + ent.SourceEntityID
	refCanonID, err := store.BuildTextureSourceRefCanonicalIDByScope(owner, computer, "rev-1-"+docID, occurrence)
	if err != nil {
		t.Fatalf("BuildTextureSourceRefCanonicalIDByScope: %v", err)
	}
	refMeta, _ := objectgraph.NormalizeMetadata(map[string]any{
		"identity_key": occurrence, "schema_version": "choir.source_ref.v1", "doc_id": docID, "texture_revision_id": "rev-1-" + docID,
		"body_node_id": refNodeID, "body_node_path_hash": pathHash, "legacy_source_entity_id": ent.SourceEntityID,
		"source_entity_canonical_id": entCanonID, "source_entity_version_id": entVersion, "display_mode": "numbered_ref",
		"citation_state": "cited", "texture_parent_revision_id": start.InitialRevision.RevisionID, "computer_id": computer, "created_run_id": caller.RunID,
	})
	refRec := store.TextureSourceRefGraphRecord{
		CanonicalID: refCanonID, OwnerID: owner, ComputerID: computer, DocID: docID, TextureRevisionID: "rev-1-" + docID,
		BodyNodeID: refNodeID, BodyNodePathHash: pathHash, LegacySourceEntityID: ent.SourceEntityID,
		SourceEntityCanonicalID: entCanonID, SourceEntityVersionID: entVersion, DisplayMode: "numbered_ref", CitationState: "cited", Metadata: refMeta,
	}
	refVersion, refHash, refMeta, err := store.TextureSourceGraphVersionID(store.TextureSourceRefObjectKind, sourceRefBody(refRec), refMeta)
	if err != nil {
		t.Fatalf("TextureSourceGraphVersionID ref: %v", err)
	}
	refRec.VersionID, refRec.ContentHash, refRec.Metadata = refVersion, refHash, refMeta
	graph := store.TextureSourceGraphWriteSet{
		SourceEntities: []store.TextureSourceEntityGraphRecord{entRec},
		SourceRefs:     []store.TextureSourceRefGraphRecord{refRec},
	}
	req := types.ApplyTextureTurnRequest{
		OwnerID: owner, ComputerID: computer, CommandID: "turn-" + docID, DocumentID: docID, TrajectoryID: trajectoryID,
		CallerAgentID: textureAgent, CallerRunID: caller.RunID,
		ExpectedLifecycleVersion: snap.Trajectory.LifecycleVersion, ExpectedCallerLifecycleVersion: ag.LifecycleVersion,
		ExpectedHeadRevisionID: start.InitialRevision.RevisionID, CallerWorkDisposition: types.WorkItemOpen, Outcome: types.TextureTurnRevision,
		Revision: types.Revision{RevisionID: "rev-1-" + docID, DocID: docID, ParentRevisionID: start.InitialRevision.RevisionID, AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent", BodyDoc: bodyJSON, SourceEntities: entJSON},
		Reason:   "cite one podcast span",
	}
	req.CommandDigest, _ = store.ComputeApplyTextureTurnWithSourceGraphDigest(req, graph)
	if _, err := rt.store.ApplyTextureTurnWithSourceGraph(ctx, req, graph); err != nil {
		t.Fatalf("ApplyTextureTurnWithSourceGraph: %v", err)
	}
	if held := rt.heldHeadReason(ctx, &caller); held == "" {
		t.Fatal("heldHeadReason returned empty for single-span podcast story; expected insufficient-outlet hold reason")
	}
}
