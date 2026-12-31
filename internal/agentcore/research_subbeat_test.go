package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// K27 pre-story Research worker. Failure list written before the code:
//  1. a subbeat assignment has no persistent identity distinct from research:<doc>;
//  2. waking it requires or reads a story document;
//  3. the corpus brief searches a story conversation or loses the assigned question/evidence;
//  4. the first-turn prompt says records are from Texture and tells it to report to Texture or open/feed;
//  5. the subbeat desk can address Texture, management, or another subbeat's host inbox;
//  6. a final reply commits with no typed recommendation, a mismatched assignment, or no sources;
//  7. the reply is not stored as a matching record in the scoped host inbox or is not readable back;
//  8. legacy story research changes identity, prompt, digest, or routing;
//  9. a second assignment while the first round is open doubles up instead of refusing busy.
func subbeatAssignmentForTest() types.ResearchSubbeatAssignment {
	return types.ResearchSubbeatAssignment{
		SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
		AssignmentID:  "assign-1",
		Subbeat:       "sports",
		Question:      "Did the harbor strike end, and on what terms?",
		EventID:       "event-harbor",
		CaptureIDs:    []string{"cap-1", "cap-2"},
		Questions:     []string{"Who signed the agreement?"},
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func subbeatReportPacket(recommendation map[string]any) string {
	pkt := map[string]any{
		"kind":           "evidence_update",
		"summary":        "recommend opening a new story on the harbor settlement",
		"recommendation": recommendation,
		"claims": []map[string]any{
			{"text": "The harbor strike ended on Tuesday.", "source_ids": []string{"s1"}},
		},
		"sources": []map[string]any{
			{"source_id": "s1", "kind": "web_source", "target": map[string]any{
				"uri": "https://port.example/harbor", "capture_id": "cap-1", "title": "Harbor settlement",
			}},
		},
		"work_disposition": "completed",
	}
	raw, _ := json.Marshal(pkt)
	return string(raw)
}

func TestSubbeatResearchIdentityIsDistinctAndPreservesStoryResearch(t *testing.T) {
	sub := deskmanifest.ResearchSubbeatInbox("sports")
	if sub != "research:subbeat:sports" || !deskmanifest.IsResearchInbox(sub) || !deskmanifest.IsResearchSubbeatInbox(sub) {
		t.Fatalf("subbeat inbox = %q", sub)
	}
	if deskmanifest.IsResearchStoryInbox(sub) || !deskmanifest.IsResearchInbox("research:doc-1") || !deskmanifest.IsResearchStoryInbox("research:doc-1") {
		t.Fatal("subbeat and story research identities are not distinct")
	}
	if slug, ok := deskmanifest.ResearchSubbeatOfInbox(sub); !ok || slug != "sports" {
		t.Fatalf("subbeat slug = %q %v", slug, ok)
	}
	if host := deskmanifest.ResearchSubbeatHostInbox("sports"); host != "research-host:sports" {
		t.Fatalf("host inbox = %q", host)
	}
	if slug, ok := deskmanifest.ResearchSubbeatOfHostInbox("research-host:sports"); !ok || slug != "sports" {
		t.Fatalf("host slug = %q %v", slug, ok)
	}
	// Legacy first-turn prompt is unchanged for the story research desk.
	legacy, _ := recordsInboxPromptFor(agentprofile.Research)
	if !strings.Contains(legacy, "from Texture") || !strings.Contains(legacy, `ReportPacket("texture"`) {
		t.Fatalf("legacy research prompt changed: %s", legacy)
	}
}

func TestSubbeatAssignmentWakesPersistentResearchWithoutStory(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-subbeat-wake", rt.cfg.ComputerID
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })

	receipt, err := rt.AssignSubbeatResearch(ctx, owner, computer, subbeatAssignmentForTest())
	if err != nil {
		t.Fatalf("AssignSubbeatResearch: %v", err)
	}
	if receipt.Replay || receipt.RecordID == "" || receipt.Round != 1 || receipt.WakeID == "" {
		t.Fatalf("receipt = %+v", receipt)
	}
	desk := deskmanifest.ResearchSubbeatInbox("sports")
	if receipt.Inbox != desk || receipt.HostInbox != deskmanifest.ResearchSubbeatHostInbox("sports") {
		t.Fatalf("receipt inboxes = %+v", receipt)
	}
	agent, err := s.GetAgentByScope(ctx, owner, computer, desk)
	if err != nil || agent.Profile != agentprofile.Research || agent.Role != agentprofile.Research || agent.LifecycleVersion != 0 {
		t.Fatalf("persistent subbeat agent = %+v, %v", agent, err)
	}
	if _, err := s.GetLifecycleDocument(ctx, owner, computer, desk); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("assignment created or found a story document: %v", err)
	}

	run, err := rt.WakeRecordsInbox(ctx, owner, computer, desk)
	if err != nil || run == nil {
		t.Fatalf("WakeRecordsInbox = %v, %v", run, err)
	}
	if run.AgentID != desk || run.AgentProfile != agentprofile.Research {
		t.Fatalf("woken run = %+v", run)
	}
	record, err := s.GetCommitmentRecord(withKernelReader(ctx), owner, computer, receipt.RecordID)
	if err != nil {
		t.Fatal(err)
	}
	if brief, _ := researchSubbeatAssignmentBrief([]types.CommitmentRecord{*record}); !strings.Contains(brief, "subbeat: sports\nreply_to: research-host:sports\n") {
		t.Errorf("missing reply address: %s", brief)
	}
	prompt := run.Prompt
	for _, want := range []string{"persistent", "subbeat", "recommendation", "new", "existing", "hold", "never open or feed", `choir.ReportPacket(r.From`, "json.Marshal", "map[string]any", `"claims": [{"text":`, `"sources": [{"source_id": "s1"`, "live_story_id"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("subbeat prompt lacks %q: %s", want, prompt)
		}
	}
	if strings.Contains(prompt, "from Texture") {
		t.Fatalf("subbeat prompt still assumes Texture cast it: %s", prompt)
	}
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
		AssignmentID:  "assign-2", Subbeat: "sports", Question: "Second question?",
		CaptureIDs: []string{"cap-3"},
	}); !errors.Is(err, ErrSubbeatResearchAssignmentOpen) {
		t.Fatalf("second assignment while open = %v, want ErrSubbeatResearchAssignmentOpen", err)
	}
}

func TestSubbeatCorpusBriefSearchesQuestionAndListsVerifiedEvidence(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-subbeat-brief", rt.cfg.ComputerID
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, subbeatAssignmentForTest()); err != nil {
		t.Fatal(err)
	}
	probe := &briefProbe{result: briefResult([]map[string]any{briefCapture(1, "workers voted")}, 0)}
	rt.researchBriefSearch = probe.search
	rec := &types.RunRecord{
		RunID: "run-subbeat-brief", OwnerID: owner, ComputerID: computer,
		AgentID: deskmanifest.ResearchSubbeatInbox("sports"), ChannelID: deskmanifest.ResearchSubbeatInbox("sports"),
		AgentProfile: agentprofile.Research, AgentRole: agentprofile.Research, State: types.RunRunning,
	}
	objectgraph.ResetUndeclaredReads()
	stop := objectgraph.TrackUndeclaredReadsFromProduct()
	b := rt.researchBriefOpening(ctx, rec)
	stop()
	if b == nil || b.digest != nil {
		t.Fatalf("subbeat brief/digest = %+v", b)
	}
	hasObjective := false
	for _, q := range probe.queries {
		if strings.Contains(q, "harbor strike") {
			hasObjective = true
		}
	}
	if !hasObjective {
		t.Fatalf("brief queries = %v, want assigned question", probe.queries)
	}
	opening := b.openingText()
	for _, want := range []string{"assign-1", "sports", "cap-1", "cap-2", "workers voted", "Who signed the agreement?"} {
		if !strings.Contains(opening, want) {
			t.Errorf("opening lacks %q:\n%s", want, opening)
		}
	}
	assertNoUndeclaredTextureReads(t)
	briefCommitFresh(t, rt, s, rec, b)
}

func TestSubbeatAssignmentValidationReplayAndConflict(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-subbeat-replay", rt.cfg.ComputerID
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	for name, bad := range map[string]types.ResearchSubbeatAssignment{
		"no captures": {AssignmentID: "a", Subbeat: "sports", Question: "q?"},
		"no question": {AssignmentID: "a", Subbeat: "sports", Question: "", CaptureIDs: []string{"c1"}},
		"front":       {AssignmentID: "a", Subbeat: "front", Question: "q?", CaptureIDs: []string{"c1"}},
		"bad slug":    {AssignmentID: "a", Subbeat: "../sports", Question: "q?", CaptureIDs: []string{"c1"}},
	} {
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, bad); err == nil {
			t.Errorf("%s assignment was accepted", name)
		}
	}
	assignment := subbeatAssignmentForTest()
	first, err := rt.AssignSubbeatResearch(ctx, owner, computer, assignment)
	if err != nil || first.Replay {
		t.Fatalf("first assignment = %+v, %v", first, err)
	}
	again, err := rt.AssignSubbeatResearch(ctx, owner, computer, assignment)
	if err != nil || !again.Replay || again.RecordID != first.RecordID || again.Round != first.Round {
		t.Fatalf("replay assignment = %+v, %v", again, err)
	}
	changed := assignment
	changed.Question = "Different question?"
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, changed); !errors.Is(err, ErrSubbeatResearchAssignmentConflict) {
		t.Fatalf("changed replay = %v, want ErrSubbeatResearchAssignmentConflict", err)
	}
	if head, _ := s.InboxHead(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("sports")); head != 1 {
		t.Fatalf("assignment inbox head = %d, want 1", head)
	}
}

func TestSubbeatFinalReplyRequiresSourcedRecommendation(t *testing.T) {
	deskTestWorkerBin(t)
	rt, s := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-subbeat-source", rt.cfg.ComputerID
	desk := deskmanifest.ResearchSubbeatInbox("sports")
	host := deskmanifest.ResearchSubbeatHostInbox("sports")
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, subbeatAssignmentForTest()); err != nil {
		t.Fatal(err)
	}
	run := types.RunRecord{
		RunID: "run-subbeat-source", AgentID: desk, OwnerID: owner, ComputerID: computer, ChannelID: desk,
		AgentProfile: agentprofile.Research, AgentRole: agentprofile.Research, State: types.RunRunning,
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	execCtx := toolregistry.ExecutionContext{
		RunID: run.RunID, AgentID: desk, OwnerID: owner, ChannelID: desk, ComputerID: computer,
		Profile: agentprofile.Research, Role: agentprofile.Research, RunRecord: &run,
	}
	tool := newDeskGoEvalTool(rt, newDeskSessionWorkers(), agentprofile.Research)
	cell := func(src string) (string, error) {
		payload, _ := json.Marshal(map[string]any{"source": src, "timeout_ms": 15000})
		return tool.Func(toolregistry.WithExecutionContext(ctx, execCtx), payload)
	}
	recommendation := map[string]any{
		"schema_version": types.ResearchSubbeatRecommendationSchemaV1,
		"assignment_id":  "assign-1", "subbeat": "sports", "action": "hold", "reason": "Only one verified source so far.",
		"summary": "Hold until corroborated.",
	}
	noSources, _ := json.Marshal(map[string]any{
		"kind": "evidence_update", "summary": "hold",
		"recommendation":   recommendation,
		"claims":           []map[string]any{{"text": "A source exists."}},
		"work_disposition": "completed",
	})
	src := "import \"choir\"\nchoir.Records()\nchoir.ReportPacket(\"" + host + "\", `" + string(noSources) + "`, \"\")"
	if out, err := cell(src); !strings.Contains(out+errorText(err), "sourced") {
		t.Fatalf("sourceless final reply not refused: out=%q err=%v", out, err)
	}
	// A reply to any other inbox is refused by scoped routing before commit.
	if out, err := cell("import \"choir\"\nchoir.ReportPacket(\"texture:doc-1\", `" + subbeatReportPacket(recommendation) + "`, \"\")"); !strings.Contains(out+errorText(err), "scoped host inbox") {
		t.Fatalf("wrong-inbox reply not refused: out=%q err=%v", out, err)
	}
	if got, _ := s.ListInboxRecords(ctx, owner, computer, host, 0, 10); len(got) != 0 {
		t.Fatalf("refused replies committed %d records", len(got))
	}
}

func TestSubbeatResearchReplyIsScopedTypedSourcedAndMatched(t *testing.T) {
	deskTestWorkerBin(t)
	rt, s := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-subbeat-reply", rt.cfg.ComputerID
	desk := deskmanifest.ResearchSubbeatInbox("sports")
	host := deskmanifest.ResearchSubbeatHostInbox("sports")
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	receipt, err := rt.AssignSubbeatResearch(ctx, owner, computer, subbeatAssignmentForTest())
	if err != nil {
		t.Fatal(err)
	}

	// Scoped routing: the subbeat desk reaches its own host inbox or a distinct peer subbeat desk.
	for _, to := range []string{"texture:doc-1", "management", "research-host:world", "research:subbeat:sports", "research:doc-1"} {
		if _, err := ResolveAddress(desk, owner, to); err == nil {
			t.Errorf("subbeat desk addressed %q; want scoped refusal", to)
		}
	}
	if route, err := ResolveAddress(desk, owner, "research:subbeat:world"); err != nil || !route.OnRoute || route.Inbox != "research:subbeat:world" {
		t.Fatalf("peer subbeat route = %+v, %v", route, err)
	}
	if route, err := ResolveAddress(desk, owner, host); err != nil || !route.OnRoute || route.Inbox != host {
		t.Fatalf("subbeat host route = %+v, %v", route, err)
	}
	if _, err := ResolveAddress("research:doc-1", owner, host); err == nil {
		t.Fatal("legacy story research addressed a subbeat host inbox")
	}

	run := types.RunRecord{
		RunID: "run-subbeat-reply", AgentID: desk, OwnerID: owner, ComputerID: computer, ChannelID: desk,
		AgentProfile: agentprofile.Research, AgentRole: agentprofile.Research, State: types.RunRunning,
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	execCtx := toolregistry.ExecutionContext{
		RunID: run.RunID, AgentID: desk, OwnerID: owner, ChannelID: desk, ComputerID: computer,
		Profile: agentprofile.Research, Role: agentprofile.Research, RunRecord: &run,
	}
	tool := newDeskGoEvalTool(rt, newDeskSessionWorkers(), agentprofile.Research)
	cell := func(src string) (string, error) {
		payload, _ := json.Marshal(map[string]any{"source": src, "timeout_ms": 15000})
		return tool.Func(toolregistry.WithExecutionContext(ctx, execCtx), payload)
	}
	recommendation := map[string]any{
		"schema_version": types.ResearchSubbeatRecommendationSchemaV1,
		"assignment_id":  "assign-1", "subbeat": "sports", "action": "new",
		"title": "Harbor strike ends", "main_point": "The harbor strike ended on Tuesday on terms.",
		"summary": "Open a new story.",
	}
	// Missing recommendation is refused.
	missing := `{"kind":"evidence_update","summary":"x","claims":[{"text":"x","source_ids":["s1"]}],"sources":[{"source_id":"s1","kind":"web_source","target":{"uri":"https://port.example/x"}}],"work_disposition":"completed"}`
	missingSrc := "import \"choir\"\nchoir.Records()\nchoir.ReportPacket(\"" + host + "\", `" + missing + "`, \"\")"
	if out, err := cell(missingSrc); err == nil || !strings.Contains(err.Error(), "recommendation") {
		t.Fatalf("unsourced/missing recommendation not refused: out=%q err=%v", out, err)
	}
	// Mismatched assignment id is refused.
	badAssignment := map[string]any{}
	for k, v := range recommendation {
		badAssignment[k] = v
	}
	badAssignment["assignment_id"] = "assign-other"
	badPayload := strings.Replace(subbeatReportPacket(badAssignment), "\n", " ", -1)
	badSrc := "import \"choir\"\nchoir.ReportPacket(\"" + host + "\", `" + badPayload + "`, \"\")"
	if out, err := cell(badSrc); err == nil || !strings.Contains(err.Error(), "assignment") {
		t.Fatalf("mismatched assignment not refused: out=%q err=%v", out, err)
	}
	// Matching sourced final recommendation commits once and returns to the host.
	payload := subbeatReportPacket(recommendation)
	out, err := cell(`import "choir"
rs := choir.Records()
fmt.Println(len(rs), rs[0].Kind, rs[0].From, rs[0].Objective)
choir.ReportPacket(rs[0].From, ` + "`" + payload + "`" + `, "")`)
	if err != nil {
		t.Fatalf("subbeat report cell: %v\n%s", err, out)
	}
	if !strings.Contains(out, "1 cast "+host+" Did the harbor strike end") {
		t.Fatalf("cell did not see host assignment: %s", out)
	}
	hostRecords, err := s.ListInboxRecords(ctx, owner, computer, host, 0, 10)
	if err != nil || len(hostRecords) != 1 {
		t.Fatalf("host inbox records = %+v, %v", hostRecords, err)
	}
	reply := hostRecords[0]
	if !reply.Final || reply.SenderInbox != desk || reply.Inbox != host || reply.ParentID != receipt.RecordID {
		t.Fatalf("reply record = %+v", reply)
	}
	if reply.Report == nil || reply.Report.Recommendation == nil || reply.Report.Recommendation.Action != types.ResearchSubbeatActionNew || len(reply.Report.Sources) == 0 {
		t.Fatalf("reply report = %+v", reply.Report)
	}
	outcome, found, err := rt.ResearchSubbeatOutcome(ctx, owner, computer, "sports", "assign-1")
	if err != nil || !found || outcome.Recommendation.Action != types.ResearchSubbeatActionNew || len(outcome.Report.Sources) == 0 {
		t.Fatalf("ResearchSubbeatOutcome = %+v found=%v err=%v", outcome, found, err)
	}
	if rounds, _ := s.OpenRounds(ctx, owner, computer, host); len(rounds) != 0 {
		t.Fatalf("host round still open: %+v", rounds)
	}
	// A new assignment is allowed after the round closed.
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
		AssignmentID:  "assign-2", Subbeat: "sports", Question: "Next question?", CaptureIDs: []string{"cap-3"},
	}); err != nil {
		t.Fatalf("assignment after reply: %v", err)
	}
}
