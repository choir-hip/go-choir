package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Structured dispositions (L2a R2-5). Ways they can fail:
//   - choir.Feed or choir.Decline writes a different record from the Note
//     a hand-written feed or decline writes (another inbox, kind or body),
//     so Texture or the source reads something new;
//   - the capture list is lost, so the "every capture has a disposition"
//     score cannot be read from the ledger;
//   - a decline goes to the wrong source, or one capture's source is
//     guessed when the record does not name it;
//   - with intake.labels off, Feed and Decline work.

func managementCell(t *testing.T, rt *Runtime, owner, computer, runID string) func(string) string {
	t.Helper()
	ctx := context.Background()
	management := agentprofile.Management + ":" + owner
	rec := types.RunRecord{RunID: runID, AgentID: management, OwnerID: owner, ComputerID: computer, ChannelID: management,
		AgentProfile: agentprofile.Management, AgentRole: agentprofile.Management, State: types.RunRunning,
		Metadata: map[string]any{"request_source": inboxRecordRequestSource}}
	if err := rt.store.CreateRun(ctx, rec); err != nil {
		t.Fatalf("seed run: %v", err)
	}
	execCtx := toolregistry.ExecutionContext{RunID: rec.RunID, AgentID: rec.AgentID, OwnerID: owner, ChannelID: management, ComputerID: computer,
		Profile: agentprofile.Management, Role: agentprofile.Management, RunRecord: &rec}
	tool := newDeskGoEvalTool(rt, newDeskSessionWorkers(), agentprofile.Management)
	calls := 0
	return func(src string) string {
		t.Helper()
		calls++
		execCtx.ToolCallID = fmt.Sprintf("call-%s-%d", runID, calls)
		payload, _ := json.Marshal(map[string]any{"source": src, "timeout_ms": 15000})
		out, err := tool.Func(toolregistry.WithExecutionContext(ctx, execCtx), payload)
		if err != nil {
			out += err.Error()
		}
		return out
	}
}

func TestFeedAndDeclineWriteTheNoteRecordsWithCaptures(t *testing.T) {
	deskTestWorkerBin(t)
	ctx := context.Background()
	rt, s := testRuntime(t)
	owner, computer := "owner-dispose", rt.cfg.ComputerID
	pope := openTestStory(t, s, owner, computer, "Pope has lung surgery")
	trial := openTestStory(t, s, owner, computer, "Nord Stream trial opens in Hamburg")
	seedArrival(t, s, owner, computer, "rss:dispose", []types.CaptureArrival{
		{CaptureID: "cap-d1", Title: "Vatican confirms diagnosis", URL: "https://d.example/1"},
		{CaptureID: "cap-d2", Title: "Ukrainian goes on trial", URL: "https://d.example/2"},
		{CaptureID: "cap-d3", Title: "Newsletter signup", URL: "https://d.example/3"},
		{CaptureID: "cap-d4", Title: "Hamburg court adjourns", URL: "https://d.example/4"},
	})
	for _, l := range []store.CaptureLabel{
		{CaptureID: "cap-d1", Title: "Vatican confirms diagnosis", Event: store.CaptureLabelEventStory, EventDocID: pope, EventHeadline: "Pope has lung surgery", EventP: 0.95},
		{CaptureID: "cap-d2", Title: "Ukrainian goes on trial", Event: store.CaptureLabelEventStory, EventDocID: pope, EventHeadline: "Pope has lung surgery", EventP: 0.55},
		{CaptureID: "cap-d3", Title: "Newsletter signup", Event: store.CaptureLabelEventNew, EventP: 0.9},
		{CaptureID: "cap-d4", Title: "Hamburg court adjourns", Event: store.CaptureLabelEventStory, EventDocID: trial, EventHeadline: "Nord Stream trial opens in Hamburg", EventP: 0.8},
	} {
		l.OwnerID, l.ComputerID, l.Model = owner, computer, "jev"
		if _, err := s.AppendCaptureLabel(ctx, l); err != nil {
			t.Fatal(err)
		}
	}

	// Off: Feed and Decline are refused and commit nothing.
	storeIntakeLabelsOff(t, s, owner, computer)
	cell := managementCell(t, rt, owner, computer, "run-dispose-off")
	if out := cell(`choir.Feed("` + pope + `", []string{"cap-d1"}, "adds the diagnosis", map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`); !strings.Contains(out, "intake.labels") {
		t.Fatalf("Feed with intake.labels off: %s", out)
	}
	if got, _ := s.ListInboxRecords(ctx, owner, computer, "texture:"+pope, 0, 0); len(got) != 1 {
		t.Fatalf("a refused Feed committed: %+v", got)
	}

	if err := s.PutComputerSetting(ctx, store.ComputerSetting{OwnerID: owner, ComputerID: computer, Key: store.SettingIntakeLabels, Value: true}); err != nil {
		t.Fatal(err)
	}
	cell = managementCell(t, rt, owner, computer, "run-dispose-on")
	out := cell(`rs := choir.Records()
fmt.Println(rs[0].Labels["cap-d2"].Says)
choir.Feed("texture:` + pope + `", []string{"cap-d1"}, "adds the Vatican's confirmation of the diagnosis", map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})
choir.Feed("` + trial + `", []string{"cap-d2"}, "this is the Nord Stream trial, not the pope's surgery", map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})
choir.Decline([]string{"cap-d3", "cap-d4"}, "no news event: a signup page and a procedural note", map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`)
	if !strings.Contains(out, "Jev: same event as texture:"+pope) || strings.Count(out, "rlm:") < 3 {
		t.Fatalf("dispositions did not commit: %s", out)
	}

	// The feed is the Feed, plus the captures.
	popeInbox, _ := s.ListInboxRecords(ctx, owner, computer, "texture:"+pope, 0, 0)
	feed := popeInbox[len(popeInbox)-1]
	if feed.Directive == nil || feed.Directive.Subtype != types.CommitmentDirectiveFeed || feed.SenderInbox != agentprofile.Management+":"+owner ||
		!strings.Contains(feed.Directive.Body, "Vatican's confirmation") || !strings.Contains(feed.Directive.Body, "cap-d1") {
		t.Fatalf("feed record = %+v", feed)
	}
	if d := feed.Disposition; d == nil || d.Kind != types.DispositionFeed || strings.Join(d.Captures, ",") != "cap-d1" || d.Reason == "" {
		t.Fatalf("feed disposition = %+v", feed.Disposition)
	}
	// The decline is the Note to the source, plus the captures.
	declines, _ := s.ListInboxRecords(ctx, owner, computer, types.CaptureArrivalSenderInbox("rss:dispose"), 0, 0)
	if len(declines) != 1 || declines[0].Directive == nil || !strings.Contains(declines[0].Directive.Body, "cap-d3, cap-d4") ||
		declines[0].Disposition == nil || declines[0].Disposition.Kind != types.DispositionDecline || len(declines[0].Disposition.Captures) != 2 {
		t.Fatalf("decline records = %+v", declines)
	}

	if out := cell(`choir.Decline([]string{"cap-unknown"}, "no", map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`); !strings.Contains(out, "not named by a captures record") {
		t.Fatalf("Decline of a capture no record names: %s", out)
	}
}
