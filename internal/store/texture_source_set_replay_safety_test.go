package store

// K23 source-ref projection safety: a Texture turn revision whose source
// entities cite Autopaper captures (canonical
// obj:choir.web_capture:<owner>:key-<hex> ids in SourceEntity.Target.ID) and
// whose prose contains words like "knowledge:" must still take the projected
// source-set path: zero choir.source_ref / choir.source_entity rows in
// og_objects, the revision object marked source_set projected, and a fresh
// tape replay reproducing the live store field for field and witness for
// witness. A genuinely rewritable legacy obj:/edge: token must keep the
// conservative row path (no marker, the revision's rows written).

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/computerversion"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// webCaptureReplayHarness is a live store bound to a recording tape whose
// genesis receipt is the same receipt replayed into a fresh store, so the
// stores' full witnesses are comparable.
type webCaptureReplayHarness struct {
	live     *Store
	appender *computerevent.ComputerEventAppender
	cas      *tapeRecorder
}

func newWebCaptureReplayHarness(t *testing.T, computerID string) *webCaptureReplayHarness {
	t.Helper()
	ctx := context.Background()
	live := openProjectStore(t)
	eventID, err := computerevent.NewEventID()
	if err != nil {
		t.Fatal(err)
	}
	event := computerevent.Event{
		SchemaVersion: computerevent.SchemaVersionV1, EventID: eventID, ComputerID: computerID,
		Sequence: 1, PreviousHead: computerevent.ZeroHead, EventKind: computerevent.EventGenesisImported,
		OccurredAt:     time.Date(2026, 8, 16, 17, 0, 0, 0, time.UTC).Format(time.RFC3339Nano),
		IdempotencyKey: "genesis-" + computerID, ActorProfile: "trusted-core", AuthorityRef: "authority:test",
		PayloadCommitment: storeTestDigest('a'), PrivacyClass: "private", ReducerVersion: computerevent.ReducerVersionV1,
		ExpectedDesiredEventHead: computerevent.ZeroHead, ExpectedEffectiveEventHead: computerevent.ZeroHead,
		ExpectedDesiredStateCommitment: computerevent.ZeroHead, ExpectedEffectiveStateCommitment: computerevent.ZeroHead,
		ResultingEffectiveCommitment: storeTestDigest('b'),
	}
	input := computerevent.TransitionInput{TargetStateCommitment: storeTestDigest('b')}
	pinIntent, err := computerevent.ComputePinIntentCommitment(event, input)
	if err != nil {
		t.Fatal(err)
	}
	event.RequestCommitment, err = computerevent.ComputeRequestCommitment(event, input, pinIntent, nil)
	if err != nil {
		t.Fatal(err)
	}
	next, err := computerevent.Reduce(nil, event, input)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := event.Digest()
	if err != nil {
		t.Fatal(err)
	}
	request := computerevent.CASRequest{
		Event: event, EventDigest: digest, EventArtifactDigest: digest,
		EventPinReceiptDigest: storeTestDigest('c'), Input: input, Next: next, PinIntentCommitment: pinIntent,
	}
	if err := live.Prepare(ctx, request); err != nil {
		t.Fatal(err)
	}
	receipt := signedReceipt(t, computerID, digest, 1)
	if err := live.Finalize(ctx, computerID, digest, receipt); err != nil {
		t.Fatal(err)
	}
	genesis := computerevent.DurableEvent{Request: request, Receipt: receipt}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer := computerevent.SigningKey{SignerRef: computerevent.SignerRef{SignerDomain: "platform-control", KeyID: "test"}, PrivateKey: privateKey}
	cas := &tapeRecorder{liveTapeCAS: liveTapeCAS{signer: signer, projection: live}}
	cas.events = append(cas.events, genesis)
	reader := computerevent.NewMemoryArtifactReader()
	appender, err := computerevent.NewComputerEventAppender(computerID, payloadKeepingPinner{liveTapePinner{signer: signer}, reader}, live, cas, liveTapeVerifier{})
	if err != nil {
		t.Fatal(err)
	}
	appender.SetPayloadResolver(reader, nil)
	if err := live.BindProjectionTape(computerID, appender); err != nil {
		t.Fatal(err)
	}
	return &webCaptureReplayHarness{live: live, appender: appender, cas: cas}
}

// setupWebCaptureReplayFixture is the smallest lifecycle a Texture turn needs:
// a document with its Texture agent and one live caller run. Every id avoids
// replay-migrated desk tokens so the live and replayed stores have identical
// objects besides the source-set path under test.
func setupWebCaptureReplayFixture(t *testing.T, s *Store) (types.StartLifecycleRequest, types.RunRecord) {
	t.Helper()
	ctx := context.Background()
	start := lifecycleStartFixture()
	start.CommandID = "command-start-webcaptures"
	start.TrajectoryID = "trajectory-webcaptures"
	start.InitialWork.WorkItemID = "work-webcaptures"
	start.InitialDocument.DocID = "document-webcaptures"
	start.InitialRevision.RevisionID = "revision-webcaptures"
	start.Agent.AgentID = "texture:document-webcaptures"
	start.Agent.ChannelID = start.InitialDocument.DocID
	start.SubjectRefs["doc_id"] = start.InitialDocument.DocID
	start.SubjectRefs["artifact"] = "texture://" + start.InitialDocument.DocID
	start.StartRequestDigest, _ = ComputeStartLifecycleRequestDigest(start)
	if _, err := s.StartLifecycle(ctx, start); err != nil {
		t.Fatalf("start lifecycle: %v", err)
	}
	caller := lifecycleRunFixture(start, "run-webcaptures", types.RunRunning)
	caller.ChannelID = start.InitialDocument.DocID
	project := types.ReplaceLifecycleActivationRequest{
		OwnerID: start.OwnerID, ComputerID: start.ComputerID,
		CommandID: "project-webcaptures-caller", TrajectoryID: start.TrajectoryID,
		AgentID: start.Agent.AgentID, Run: caller,
	}
	project.CommandDigest, _ = ComputeReplaceLifecycleActivationDigest(project)
	if _, err := s.ReplaceLifecycleActivation(ctx, project); err != nil {
		t.Fatalf("project caller activation: %v", err)
	}
	return start, caller
}

func projectedWebCaptureID(t *testing.T, ownerID, key string) string {
	t.Helper()
	id, err := objectgraph.BuildCanonicalID(objectgraph.WebCaptureObjectKind, ownerID, objectgraph.StableSuffixFromKey(key))
	if err != nil {
		t.Fatalf("web capture canonical id: %v", err)
	}
	return id
}

func projectedLegacyAgentID(t *testing.T, ownerID, computerID, agentID string) string {
	t.Helper()
	id, err := objectgraph.BuildCanonicalID("choir.agent", ownerID, objectgraph.StableSuffixFromKey(computerID+"\x00"+agentID))
	if err != nil {
		t.Fatalf("legacy agent canonical id: %v", err)
	}
	return id
}

// textureReplayWitness reads the store witness with the configuration the
// checkpoint, replay probe and snapshot use (store/witness_tables.go): split
// logical tables, derived keys excluded, wall-clock columns of the event index
// and projection head excluded.
func textureReplayWitness(t *testing.T, s *Store) computerversion.StateDigests {
	t.Helper()
	extractor := computerversion.SQLiteStateExtractor{
		DB:       s.ReadDB(),
		Database: "texture",
		IgnoredTables: map[string]struct{}{
			objectgraph.DerivedKeysTable: {},
		},
		LogicalTables: WitnessLogicalTables(),
		IgnoredContentColumns: map[string]map[string]struct{}{
			"computer_event_index":            EventIndexIgnoredColumns(),
			"computer_event_projection_heads": {"updated_at": {}},
		},
	}
	digests, err := extractor.Digests(context.Background())
	if err != nil {
		t.Fatalf("store witness: %v", err)
	}
	return digests
}

func TestTextureSourceSetWebCaptureProjectionReplaysExactly(t *testing.T) {
	ctx := context.Background()
	computerID := "computer-lifecycle"
	h := newWebCaptureReplayHarness(t, computerID)
	s := h.live
	start, caller := setupWebCaptureReplayFixture(t, s)
	f := &projectedFixture{s: s, start: start, caller: caller}

	captureA := projectedWebCaptureID(t, start.OwnerID, "autopaper:capture:https://example.com/story-a#hash-a")
	captureB := projectedWebCaptureID(t, start.OwnerID, "autopaper:capture:https://example.com/story-b#hash-b")
	if !strings.HasPrefix(captureA, "obj:choir.web_capture:") || !strings.Contains(captureA, ":key-") {
		t.Fatalf("test capture id %q is not the Autopaper key-suffixed capture shape", captureA)
	}
	entityA := projectedEntity("src-a", "https://example.com/story-a")
	entityA.Target.ID = captureA
	entityA.Target.Metadata = map[string]any{"capture_doc": captureA, "capture_version": "hash-a"}
	entityA.ReaderSnapshot = map[string]any{"text": "knowledge: pledge: " + captureA}
	entityB := projectedEntity("src-b", "https://example.com/story-b")
	entityB.Target.ID = captureB
	entityB.Target.Metadata = map[string]any{"capture_doc": captureB, "capture_version": "hash-b"}
	entityB.ReaderSnapshot = map[string]any{"text": "pledge: knowledge: " + captureB}
	text := "Two captured sources. knowledge: pledge: " + captureA + " and " + captureB

	rev, graph := f.commitGraph(t, "rev-web-captures", text, []texturedoc.SourceEntity{entityA, entityB}, []string{"src-a", "src-b", "src-a"})
	if !textureSourceSetReplaySafe(rev, caller.RunID) {
		t.Fatal("a revision whose only obj: tokens are key-suffixed frozen web_capture ids was judged replay-unsafe")
	}
	if !f.revisionHasMarker(t, rev.RevisionID) {
		t.Fatal("the web_capture revision carries no source_set marker")
	}
	if refs, entities := sourceRowCount(t, s, start.OwnerID, start.ComputerID); refs != 0 || entities != 0 {
		t.Fatalf("the web_capture revision wrote %d source-ref and %d source-entity rows; want 0 and 0", refs, entities)
	}

	liveSet, derived, err := s.derivedTextureSourceSet(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, rev.RevisionID)
	if err != nil || !derived {
		t.Fatalf("live derived source set: derived=%v err=%v", derived, err)
	}
	if len(liveSet.SourceEntities) != 2 || len(liveSet.SourceRefs) != 3 {
		t.Fatalf("live derived set has %d entities and %d refs, want 2 and 3", len(liveSet.SourceEntities), len(liveSet.SourceRefs))
	}
	requireSameJSON(t, "live readers vs oracle", f.answers(t, rev.RevisionID), f.oracle(t, rev, graph))

	liveRefs, err := s.ListTextureSourceRefsForRevisionByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, rev.RevisionID)
	if err != nil {
		t.Fatalf("live refs: %v", err)
	}
	liveEntities, err := s.ListTextureSourceEntitiesForRevisionByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, rev.RevisionID)
	if err != nil {
		t.Fatalf("live entities: %v", err)
	}
	livePinned, liveScanned, err := s.ListTextureSourceEntitiesForRefsByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, rev.RevisionID, liveRefs)
	if err != nil {
		t.Fatalf("live citation lookup: %v", err)
	}
	liveDoc, err := s.GetLifecycleDocument(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID)
	if err != nil {
		t.Fatalf("live document: %v", err)
	}
	liveRevision, err := s.GetLifecycleRevision(ctx, start.OwnerID, start.ComputerID, rev.RevisionID)
	if err != nil {
		t.Fatalf("live revision: %v", err)
	}

	replay := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, replay); err != nil {
		t.Fatalf("replay the committed tape into a fresh store: %v", err)
	}
	rf := &projectedFixture{s: replay, start: start, caller: caller}
	if !rf.revisionHasMarker(t, rev.RevisionID) {
		t.Fatal("the replayed revision lost its source_set marker")
	}
	if refs, entities := sourceRowCount(t, replay, start.OwnerID, start.ComputerID); refs != 0 || entities != 0 {
		t.Fatalf("the replayed store holds %d source-ref and %d source-entity rows; want 0 and 0", refs, entities)
	}

	replaySet, replayDerived, err := replay.derivedTextureSourceSet(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, rev.RevisionID)
	if err != nil || !replayDerived {
		t.Fatalf("replayed derived source set: derived=%v err=%v", replayDerived, err)
	}
	requireSameJSON(t, "derived source set", replaySet, liveSet)

	replayRefs, err := replay.ListTextureSourceRefsForRevisionByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, rev.RevisionID)
	if err != nil {
		t.Fatalf("replayed refs: %v", err)
	}
	requireSameJSON(t, "source refs", replayRefs, liveRefs)
	replayEntities, err := replay.ListTextureSourceEntitiesForRevisionByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, rev.RevisionID)
	if err != nil {
		t.Fatalf("replayed entities: %v", err)
	}
	requireSameJSON(t, "source entities", replayEntities, liveEntities)
	replayPinned, replayScanned, err := replay.ListTextureSourceEntitiesForRefsByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, rev.RevisionID, replayRefs)
	if err != nil {
		t.Fatalf("replayed citation lookup: %v", err)
	}
	if replayScanned != liveScanned {
		t.Fatalf("citation lookup scanned=%v on replay, %v on live", replayScanned, liveScanned)
	}
	requireSameJSON(t, "citation lookup", replayPinned, livePinned)

	liveBatch, err := s.ListTextureSourceGraphForRevisionsByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, []string{rev.RevisionID})
	if err != nil {
		t.Fatalf("live batch source set: %v", err)
	}
	replayBatch, err := replay.ListTextureSourceGraphForRevisionsByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, []string{rev.RevisionID})
	if err != nil {
		t.Fatalf("replayed batch source set: %v", err)
	}
	requireSameJSON(t, "batch source set", replayBatch, liveBatch)

	replayDoc, err := replay.GetLifecycleDocument(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID)
	if err != nil {
		t.Fatalf("replayed document: %v", err)
	}
	requireSameJSON(t, "document", replayDoc, liveDoc)
	replayRevision, err := replay.GetLifecycleRevision(ctx, start.OwnerID, start.ComputerID, rev.RevisionID)
	if err != nil {
		t.Fatalf("replayed revision: %v", err)
	}
	requireSameJSON(t, "revision", replayRevision, liveRevision)

	liveWitness, replayWitness := textureReplayWitness(t, s), textureReplayWitness(t, replay)
	if liveWitness.SchemaHash != replayWitness.SchemaHash || liveWitness.ContentRoot != replayWitness.ContentRoot {
		var differing []string
		for name, want := range liveWitness.Tables {
			if got := replayWitness.Tables[name]; got != want {
				differing = append(differing, name)
			}
		}
		for name, want := range liveWitness.TableSchemas {
			if got := replayWitness.TableSchemas[name]; got != want {
				differing = append(differing, name+"(schema)")
			}
		}
		t.Fatalf("store witness differs: live schema/root %s/%s replay %s/%s differing tables %v",
			liveWitness.SchemaHash, liveWitness.ContentRoot, replayWitness.SchemaHash, replayWitness.ContentRoot, differing)
	}
}

func TestTextureSourceSetRewritableLegacyRefsStillWriteRows(t *testing.T) {
	legacyAgent := projectedLegacyAgentID(t, "owner-lifecycle", "computer-lifecycle", "super:legacy-agent")
	edgeToken := "edge:doc_revision:" + strings.Repeat("b", 64)
	cases := map[string]func(e *texturedoc.SourceEntity){
		"legacy obj: token": func(e *texturedoc.SourceEntity) {
			e.Target.Metadata = map[string]any{"legacy_agent_id": legacyAgent}
		},
		"edge: token in prose": func(e *texturedoc.SourceEntity) {
			e.Display.Label = "see " + edgeToken + " for details"
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newProjectedFixture(t)
			e := projectedEntity("src-a", "https://example.com/a")
			mutate(&e)
			rev, graph := f.commitGraph(t, "rev-unsafe", "Unsafe.", []texturedoc.SourceEntity{e}, []string{"src-a"})
			if f.revisionHasMarker(t, rev.RevisionID) {
				t.Fatalf("a revision carrying a rewritable legacy ref was marked projected")
			}
			if refs, entities := sourceRowCount(t, f.s, f.start.OwnerID, f.start.ComputerID); refs != 1 || entities != 1 {
				t.Fatalf("an unmarked revision wrote %d refs and %d entities, want its rows (1 and 1)", refs, entities)
			}
			requireSameJSON(t, "readers", f.answers(t, rev.RevisionID), f.oracle(t, rev, graph))
		})
	}
}
