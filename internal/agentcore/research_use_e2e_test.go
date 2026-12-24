package agentcore_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/committer"
	contentowner "github.com/yusefmosiah/go-choir/internal/content"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/textureowner"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

type courtCaptures struct{}

func (courtCaptures) CaptureBlocks(_ context.Context, _ string, handle string) (texturewrite.Capture, error) {
	if handle != "https://example.org/court" {
		return texturewrite.Capture{}, texturewrite.ErrNotCaptured
	}
	return texturewrite.Capture{Doc: "cap-court", Version: "v1", URL: handle, Title: "Court ruling",
		Blocks: []quotematch.Block{{ID: "cid-1", Text: "The court ruled that the merger may proceed."}}}, nil
}

// A real Cast from a Texture cell, a real Report from a Research cell through
// the reducer, and a real Texture commit: the Cast's forecast is settled by
// the citation, not by Research's packet. Written before the code.
func TestResearchUseEndToEnd(t *testing.T) {
	agentcore.DeskTestWorkerBin(t)
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "e2e.db")
	s, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewEventBus()
	core := agentcore.New(provideriface.Config{ComputerID: "autoputer-test", StorePath: dbPath, PromptRoot: filepath.Join(dir, "prompts"), ProviderTimeout: time.Second},
		s, bus, provider.NewStubProvider(0), agentcore.WithContentService(contentowner.NewService(s, bus)))
	core.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	if err := core.InstallDefaultAgentTools(); err != nil {
		t.Fatal(err)
	}
	h := textureowner.NewHandler(core)
	t.Cleanup(func() { core.Stop(); _ = s.Close() })
	core.SetTextureCaptures(courtCaptures{})
	if _, err := core.Committers().Register(agentcore.TextureRevisionKind, committer.Func(h.CommitCellTextureAuthor)); err != nil {
		t.Fatal(err)
	}

	owner, computer, doc := "owner-e2e", "autoputer-test", "doc-e2e"
	texture, research := agentprofile.Texture+":"+doc, agentprofile.Research+":"+doc
	now := time.Now().UTC()
	start := types.StartLifecycleRequest{
		OwnerID: owner, ComputerID: computer, CommandID: "start-e2e", TrajectoryID: "traj-e2e", Kind: types.TrajectoryKindDocument,
		SubjectRefs:     map[string]string{"artifact": "texture://documents/" + doc, "doc_id": doc},
		SettlementRule:  types.SettlementRule{Version: types.LifecycleReducerVersion, RequireNoOpenWorkItems: true, RequiredSubjectRefs: []string{"artifact"}},
		InitialWork:     types.WorkItemRecord{WorkItemID: "work-e2e", Objective: "write it", AssignedAgentID: texture, AuthorityProfile: agentprofile.Texture},
		InitialDocument: types.Document{DocID: doc, OwnerID: owner, ComputerID: computer, TrajectoryID: "traj-e2e", Title: "Merger", CreatedAt: now, UpdatedAt: now},
		InitialRevision: types.Revision{RevisionID: "rev-e2e", DocID: doc, OwnerID: owner, ComputerID: computer, TrajectoryID: "traj-e2e", AuthorKind: types.AuthorUser, AuthorLabel: owner, Content: "# Merger\n\nOpening line.", CreatedAt: now},
		Agent:           types.AgentRecord{AgentID: texture, OwnerID: owner, ComputerID: computer, Profile: agentprofile.Texture, Role: agentprofile.Texture, ChannelID: doc, CreatedAt: now, UpdatedAt: now},
	}
	start.StartRequestDigest, _ = store.ComputeStartLifecycleRequestDigest(start)
	if _, err := s.StartLifecycle(ctx, start); err != nil {
		t.Fatal(err)
	}
	textureRun := types.RunRecord{RunID: "run-tex", OwnerID: owner, ComputerID: computer, AgentID: texture, AgentProfile: agentprofile.Texture, AgentRole: agentprofile.Texture,
		ChannelID: doc, TrajectoryID: "traj-e2e", State: types.RunRunning, CreatedAt: now, UpdatedAt: now,
		Metadata: map[string]any{"lifecycle_work_item_id": "work-e2e", "work_item_ids": []string{"work-e2e"}, "doc_id": doc}}
	project := types.ReplaceLifecycleActivationRequest{OwnerID: owner, ComputerID: computer, CommandID: "project-e2e", TrajectoryID: "traj-e2e", AgentID: texture, Run: textureRun}
	project.CommandDigest, _ = store.ComputeReplaceLifecycleActivationDigest(project)
	if _, err := s.ReplaceLifecycleActivation(ctx, project); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAgentMutation(ctx, store.AgentMutation{DocID: doc, RunID: textureRun.RunID, OwnerID: owner, ComputerID: computer, State: "pending", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}

	calls := 0
	cell := func(profile string, rec *types.RunRecord, src string) string {
		t.Helper()
		calls++
		tool, ok := core.ToolRegistryForProfile(profile).Lookup("desk_go_eval")
		if !ok {
			t.Fatalf("%s has no desk_go_eval", profile)
		}
		payload, _ := json.Marshal(map[string]any{"source": src, "timeout_ms": 30000})
		out, err := tool.Func(toolregistry.WithExecutionContext(ctx, toolregistry.ExecutionContext{
			RunID: rec.RunID, AgentID: rec.AgentID, OwnerID: owner, ChannelID: doc, ComputerID: computer,
			Profile: profile, Role: profile, RunRecord: rec, ToolCallID: "call-" + string(rune('a'+calls)),
		}), payload)
		if err != nil {
			out += err.Error()
		}
		t.Logf("%s cell: %s", profile, out)
		return out
	}

	cell(agentprofile.Texture, &textureRun, `choir.Cast("research", "what did the court rule", map[string]interface{}{"kind":"question","summary":"the ruling","questions":[]string{"what did it rule?"}}, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`)
	casts, err := s.ListInboxRecords(ctx, owner, computer, research, 0, 0)
	if err != nil || len(casts) != 1 {
		t.Fatalf("casts = %d, %v", len(casts), err)
	}
	researchRun := types.RunRecord{RunID: "run-res", OwnerID: owner, ComputerID: computer, AgentID: research, AgentProfile: agentprofile.Research, AgentRole: agentprofile.Research,
		ChannelID: doc, State: types.RunRunning, CreatedAt: now, UpdatedAt: now, Metadata: map[string]any{"cast_id": casts[0].RecordID}}
	if err := s.CreateRun(ctx, researchRun); err != nil {
		t.Fatal(err)
	}
	cell(agentprofile.Research, &researchRun, `choir.ReportPacket("texture", map[string]interface{}{"kind":"evidence_update","summary":"ruled","claims":[]map[string]interface{}{{"text":"the merger may proceed","source_ids":[]string{"s1"}}},"sources":[]map[string]interface{}{{"source_id":"s1","kind":"web_source","target":map[string]interface{}{"uri":"https://example.org/court"}}}}, "")`)
	reports, err := s.ListInboxRecords(ctx, owner, computer, texture, 0, 0)
	if err != nil || len(reports) != 1 {
		t.Fatalf("reports = %d, %v", len(reports), err)
	}
	agentcore.ShowTextureFrameForTest(t, core, &textureRun)
	out := cell(agentprofile.Texture, &textureRun, `choir.Write("@insert end\nThe court ruled {{cite r1.c1 \"the court ruled that the merger may proceed\"}}.", "state the ruling")
choir.Done("answered")`)

	records, err := core.LearningRecords(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	forecast, use := "", (*types.LearningRecord)(nil)
	for i, r := range records {
		if r.Action == "cast_research" && r.Stroke == types.LearningStrokeForecast {
			forecast = r.DecisionID
		}
		if r.Action == "research_use" {
			use = &records[i]
		}
	}
	if forecast == "" || use == nil {
		t.Fatalf("forecast %q, use %+v; records %+v\n%s", forecast, use, records, out)
	}
	if !use.Outcome.Success || use.Outcome.Final || !strings.Contains(use.DecisionID, reports[0].RecordID) {
		t.Fatalf("use = %+v outcome %+v", use, use.Outcome)
	}
	// The Cast's forecast (0.5) settles as used, on a first posterior of 2 in 4.
	if got := agentcore.ResearchGapPosteriorsForTest(t, core, owner, computer); got.Used != 1 || got.Unused != 0 || got.UnsupportedUsed != 0 || got.BrierScore != 0.25 {
		t.Fatalf("posterior = %+v", got)
	}
}
