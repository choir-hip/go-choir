package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// textureFrameFixture builds a deterministic Texture run whose frame carries
// the head document, its inbox records, an active world-model lesson with
// provenance labels, and the capture-trust raw-read budget for two captures.
// The text rendered from it is hashed so the frame refactor can prove the
// writer's text is byte-identical.
func textureFrameFixture(tb testing.TB, extraCaptures int) (*Runtime, *types.RunRecord, string) {
	tb.Helper()
	return textureFrameFixtureWith(tb, extraCaptures, []string{types.LabelWorldUntrusted})
}

func textureFrameFixtureWith(tb testing.TB, extraCaptures int, lessonLabels []string) (*Runtime, *types.RunRecord, string) {
	tb.Helper()
	rt, s := testRuntime(tb)
	ctx := context.Background()
	owner, computer := "owner-frame-golden", rt.TextureComputerID()
	t0 := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

	ingest := func(id, titleSuffix string, at time.Time) {
		tb.Helper()
		if _, err := rt.IngestCaptureWorldMachine(ctx, owner, computer, worldmachine.CaptureIngestInput{
			CaptureID:        id,
			URL:              "https://reuters.com/world/gold-" + id,
			Title:            "Grid report " + titleSuffix,
			Summary:          "Grid stability details for " + titleSuffix,
			ArrivedAt:        at,
			ProvenanceLabels: []string{types.LabelWorldUntrusted},
		}); err != nil {
			tb.Fatalf("ingest capture %s: %v", id, err)
		}
	}
	for i, id := range []string{"cap-gold-a", "cap-gold-b"} {
		ingest(id, id, t0.Add(time.Duration(i)*time.Minute))
	}
	for i := 0; i < extraCaptures; i++ {
		id := "cap-extra-" + strconv.Itoa(i)
		ingest(id, id, t0.Add(time.Duration(2+i)*time.Second))
	}

	wm := s.WorldMachine(owner, computer)
	if err := wm.PutEntity(ctx, worldmachine.Entity{ID: "desk:texture", Kind: worldmachine.EntityDesk, CreatedAt: t0}); err != nil {
		tb.Fatalf("put texture desk entity: %v", err)
	}
	if err := wm.Learn(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             "lesson-golden-1",
			AuthorEntityID: "desk:texture",
			Stroke:         worldmachine.StrokeLesson,
			Tense:          worldmachine.TenseForecast,
			BackingKind:    worldmachine.BackingEvents,
			CreatedAt:      t0,
			Horizon:        t0.Add(24 * time.Hour),
			JoinedEntities: []string{"ent:grid-gold"},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{
				Text:             "Check grid telemetry before claiming outages",
				ScopeDeskID:      "desk:texture",
				Rule:             "verify with official ISO notices",
				ProvenanceLabels: lessonLabels,
			},
			Claim: &worldmachine.ClaimSpec{Probability: 0.8, Horizon: t0.Add(24 * time.Hour)},
		},
	}, nil); err != nil {
		tb.Fatalf("learn lesson: %v", err)
	}

	management := agentprofile.Management + ":" + owner
	cast := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: "cell-golden:cast:c1", Kind: types.CommitmentKindDirective,
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: "Golden frame story"},
		Cast: &types.CommitmentCast{
			Captures: []string{"cap-gold-a", "cap-gold-b"}, Publish: types.CastPublishAuto, MainPoint: "grid stability",
		},
		Inbox: types.StoryOpenInbox(), SenderInbox: management, Addressee: types.StoryOpenInbox(),
		EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{
			AgentID: management, CommittedAt: t0.Format(time.RFC3339Nano),
		},
	}
	req := types.CommitInboxRecordsRequest{
		OwnerID: owner, ComputerID: computer, CommandID: "cell-golden:open",
		Records: []types.CommitmentRecord{cast},
	}
	req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
	receipt, err := s.CommitInboxRecords(ctx, req)
	if err != nil || len(receipt.Records) != 1 {
		tb.Fatalf("open story: %+v, %v", receipt, err)
	}
	agentID := receipt.Records[0].Inbox
	docID := strings.TrimPrefix(agentID, agentprofile.Texture+":")
	doc, err := s.GetLifecycleDocument(ctx, owner, computer, docID)
	if err != nil {
		tb.Fatalf("story document: %v", err)
	}
	rec := &types.RunRecord{
		RunID: "run-frame-golden", OwnerID: owner, ComputerID: computer,
		AgentID: agentID, AgentProfile: agentprofile.Texture, AgentRole: agentprofile.Texture,
		ChannelID: docID, TrajectoryID: doc.TrajectoryID,
		Metadata: map[string]any{"doc_id": docID, "records_route": true, "request_source": "inbox_record"},
	}
	frame, err := rt.currentTextureFrame(ctx, rec)
	if err != nil {
		tb.Fatalf("current frame: %v", err)
	}
	return rt, rec, frame.Render()
}

func frameTextHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func TestTextureFrameTextIsByteIdentical(t *testing.T) {
	rt, rec, want := textureFrameFixture(t, 0)
	ctx := context.Background()
	// The golden hash was captured from the frame before the injector
	// stopped rebuilding an unchanged frame.
	const golden = "4957d87a5fd6cfcdb914334b3a27a847a3301ccb3b316ae3d498bffec451b715"
	if got := frameTextHash(want); got != golden {
		t.Fatalf("currentTextureFrame text hash = %s, want %s\n%s", got, golden, want)
	}
	turns, err := rt.textureFrameInjector(rec)(false)
	if err != nil || len(turns) != 1 {
		t.Fatalf("inject frame = %d turns, %v; want 1", len(turns), err)
	}
	var msg struct {
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(turns[0], &msg); err != nil {
		t.Fatalf("decode injected frame: %v", err)
	}
	if len(msg.Content) != 1 || msg.Content[0].Text != want {
		t.Fatalf("injected frame text differs from currentTextureFrame:\ninjected=%q\nwant=%q", msg.Content[0].Text, want)
	}
	// Persist the shown frame; an unchanged run gets no second frame.
	if _, err := rt.store.AppendRunMemoryEntry(ctx, types.RunMemoryEntry{
		RunID: rec.RunID, OwnerID: rec.OwnerID, Kind: types.RunMemoryEntryMessage,
		Role: types.RunMemoryRoleRuntimeInjection, Message: turns[0],
	}); err != nil {
		t.Fatalf("persist frame: %v", err)
	}
	if again, err := rt.textureFrameInjector(rec)(false); err != nil || len(again) != 0 {
		t.Fatalf("unchanged frame = %d turns, %v; want 0", len(again), err)
	}
	// Taint from the emitted frame still reaches the run.
	labels := rt.runLabelSet(rec.RunID)
	if !labels.Has(types.LabelWorldUntrusted) {
		t.Fatalf("run labels = %v; want the frame's world_untrusted taint", labels)
	}
	// A new record moves the cursor's through seq: the next frame is shown
	// again and its text is still byte-identical to currentTextureFrame.
	management := agentprofile.Management + ":" + rec.OwnerID
	next := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: "cell-golden:feed:1", Kind: types.CommitmentKindDirective,
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: "Follow-up on the golden frame"},
		Cast:      &types.CommitmentCast{Captures: []string{"cap-gold-a"}},
		Inbox:     rec.AgentID, SenderInbox: management, Addressee: rec.AgentID,
		EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{
			AgentID: management, CommittedAt: time.Date(2026, 12, 16, 9, 5, 0, 0, time.UTC).Format(time.RFC3339Nano),
		},
	}
	req := types.CommitInboxRecordsRequest{
		OwnerID: rec.OwnerID, ComputerID: rec.ComputerID, CommandID: "cell-golden:feed",
		Records: []types.CommitmentRecord{next},
	}
	req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
	if _, err := rt.store.CommitInboxRecords(ctx, req); err != nil {
		t.Fatalf("append inbox record: %v", err)
	}
	changed, err := rt.textureFrameInjector(rec)(false)
	if err != nil || len(changed) != 1 {
		t.Fatalf("changed frame = %d turns, %v; want 1", len(changed), err)
	}
	frameChanged, err := rt.currentTextureFrame(ctx, rec)
	if err != nil {
		t.Fatalf("changed current frame: %v", err)
	}
	var changedMsg struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(changed[0], &changedMsg); err != nil || len(changedMsg.Content) != 1 {
		t.Fatalf("decode changed frame: %v (%s)", err, changed[0])
	}
	if changedMsg.Content[0].Text != frameChanged.Render() {
		t.Fatalf("changed injected frame differs from currentTextureFrame:\ninjected=%q\nwant=%q", changedMsg.Content[0].Text, frameChanged.Render())
	}
}

func BenchmarkTextureFrameInjectorUnchanged(b *testing.B) {
	// Populate the world-machine snapshot with captures, like the live Paper,
	// so the unchanged-turn skip can be measured against the snapshot and
	// capture-trust work it avoids.
	rt, rec, text := textureFrameFixture(b, 300)
	if text == "" {
		b.Fatal("empty fixture frame")
	}
	ctx := context.Background()
	turns, err := rt.textureFrameInjector(rec)(false)
	if err != nil || len(turns) != 1 {
		b.Fatalf("initial frame = %d turns, %v", len(turns), err)
	}
	if _, err := rt.store.AppendRunMemoryEntry(ctx, types.RunMemoryEntry{
		RunID: rec.RunID, OwnerID: rec.OwnerID, Kind: types.RunMemoryEntryMessage,
		Role: types.RunMemoryRoleRuntimeInjection, Message: turns[0],
	}); err != nil {
		b.Fatalf("persist frame: %v", err)
	}
	inject := rt.textureFrameInjector(rec)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		again, err := inject(false)
		if err != nil || len(again) != 0 {
			b.Fatalf("unchanged frame = %d turns, %v", len(again), err)
		}
	}
}
