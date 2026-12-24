package agentcore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list, written first:
//  1. a live Texture desk cell's choir.Write("@section b2\n...") with b2 a
//     paragraph returns nil and stages a turn; only the commit refuses it, so
//     the cell loses its turn;
//  2. a live desk cell's choir.Cast with a packet that is not JSON returns nil
//     and stages a Cast; only the reducer refuses it, so the cell loses its
//     whole turn;
//  3. the fix must still stage @section on a heading, @replace on a paragraph,
//     a Cast with a JSON object and an empty Cast packet;
//  4. a refused Write or Cast stages no intent and its error names what was
//     wrong and what to do.
func TestDeskCellWriteAndCastRefuseBeforeStaging(t *testing.T) {
	deskTestWorkerBin(t)
	rt, s := testRuntime(t)
	ctx := context.Background()
	now := time.Now().UTC()
	const owner, docID = "owner-cell-verb-checks", "doc-cell-verb-checks"
	if err := s.CreateDocument(ctx, types.Document{DocID: docID, OwnerID: owner, Title: "Chips", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("create document: %v", err)
	}
	if err := s.CreateRevision(ctx, types.Revision{RevisionID: "rev-cell-checks-1", DocID: docID, OwnerID: owner,
		AuthorKind: types.AuthorUser, Content: "# Chips\n\nWhat shipped this week?", Citations: json.RawMessage("[]"), CreatedAt: now}); err != nil {
		t.Fatalf("create revision: %v", err)
	}
	bindTextureCommitter(t, rt, &identityCommitter{})
	rec := types.RunRecord{RunID: "run-cell-checks", AgentID: "texture:" + docID, OwnerID: owner, ComputerID: rt.cfg.ComputerID,
		ChannelID: docID, AgentProfile: agentprofile.Texture, AgentRole: agentprofile.Texture, State: types.RunRunning,
		Metadata: map[string]any{"doc_id": docID}}
	if err := s.CreateRun(ctx, rec); err != nil {
		t.Fatalf("create run: %v", err)
	}
	execCtx := toolregistry.ExecutionContext{
		RunID: rec.RunID, AgentID: rec.AgentID, OwnerID: owner, ChannelID: docID, ComputerID: rt.cfg.ComputerID,
		Profile: agentprofile.Texture, Role: agentprofile.Texture, RunRecord: &rec, WorkingDir: t.TempDir(),
	}
	workers := newDeskSessionWorkers()
	t.Cleanup(workers.closeAll)
	tool := newDeskGoEvalTool(rt, workers, agentprofile.Texture)
	cellCtx := toolregistry.WithExecutionContext(ctx, execCtx)
	runCell := func(src string) (string, int) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"source": src, "timeout_ms": 15000})
		out, err := tool.Func(cellCtx, payload)
		if err != nil {
			t.Fatalf("cell should carry its refusal inside the cell, got tool error: %v", err)
		}
		var cell struct {
			Stdout  string `json:"stdout"`
			Stderr  string `json:"stderr"`
			Error   string `json:"error"`
			Intents int    `json:"intents"`
		}
		if err := json.Unmarshal([]byte(out), &cell); err != nil {
			t.Fatalf("decode cell result %q: %v", out, err)
		}
		return cell.Stdout + cell.Stderr + cell.Error, cell.Intents
	}

	req := `map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"}`
	got, intents := runCell(`_, err := choir.Write("@section b2\nNew text.", "change")
fmt.Println(err)`)
	if intents != 0 {
		t.Fatalf("@section on a paragraph staged %d intents: %q", intents, got)
	}
	for _, want := range []string{"line 1: @section b2: b2 is not a heading", "use @replace for a single block"} {
		if !strings.Contains(got, want) {
			t.Errorf("Write refusal %q lacks %q", got, want)
		}
	}

	got, intents = runCell(`_, err := choir.Cast("research", "cover chips", "not-an-object", ` + req + `)
fmt.Println(err)`)
	if intents != 0 {
		t.Fatalf("Cast of a non-JSON packet staged %d intents: %q", intents, got)
	}
	for _, want := range []string{"a Cast's packet is not JSON", "pass the packet as a JSON object"} {
		if !strings.Contains(got, want) {
			t.Errorf("Cast refusal %q lacks %q", got, want)
		}
	}

	if got, intents = runCell(`_, err := choir.Write("@section b1\n## New\n\nNew text.", "change")
fmt.Println(err)`); intents != 1 || strings.Contains(got, "refused") {
		t.Fatalf("@section on a heading: intents = %d output = %q, want one staged turn", intents, got)
	}
	if got, intents = runCell(`_, err := choir.Write("@replace b2\nNew text.", "change")
fmt.Println(err)`); intents != 1 || strings.Contains(got, "refused") {
		t.Fatalf("@replace on a paragraph: intents = %d output = %q, want one staged turn", intents, got)
	}
	if got, intents = runCell(`_, err := choir.Cast("research", "cover chips", map[string]any{"kind": "question"}, ` + req + `)
fmt.Println(err)`); intents != 1 || strings.Contains(got, "refused") {
		t.Fatalf("Cast of a JSON object: intents = %d output = %q, want one staged Cast", intents, got)
	}
	if got, intents = runCell(`_, err := choir.Cast("research", "cover chips", nil, ` + req + `)
fmt.Println(err)`); intents != 1 || strings.Contains(got, "refused") {
		t.Fatalf("Cast with an empty packet: intents = %d output = %q, want one staged Cast", intents, got)
	}
}
