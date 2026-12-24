package textureowner

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/committer"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
)

// A real Texture desk cell whose run's mutation is no longer pending must
// log the fixed run_not_writable reason, not other. The worker binary is the
// test executable's sibling desk-worker, which deskWorkerBinaryFor prefers
// when present, so this uses the real commit path without package test hooks.
func TestDeskCellReasonRunNotWritableFromRealCell(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(filepath.Dir(exe), "desk-worker")
	if _, err := os.Stat(worker); err != nil {
		out, berr := exec.Command("go", "build", "-o", worker, "../../cmd/autoputer").CombinedOutput()
		if berr != nil {
			t.Fatalf("build desk worker: %v\n%s", berr, out)
		}
		t.Cleanup(func() { _ = os.Remove(worker) })
	}
	core, h := testAPISetup(t)
	if err := core.InstallDefaultAgentTools(); err != nil {
		t.Fatalf("install tools: %v", err)
	}
	if _, err := core.Committers().Register(agentcore.TextureRevisionKind, committer.Func(h.CommitCellTextureAuthor)); err != nil {
		t.Fatalf("register texture committer: %v", err)
	}
	ctx := context.Background()
	s := core.Store()
	rec := seedCellAuthorLifecycle(t, s, "owner-reason-run-state", "run-state", "# Merger\n\nOpening line.\n\nClosing line.")
	h.createAgentMutationForRun(ctx, &rec)
	if err := s.MarkAgentMutationStale(ctx, rec.OwnerID, rec.ComputerID, rec.RunID); err != nil {
		t.Fatalf("mark mutation stale: %v", err)
	}
	var logs bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(prev) })
	tool, ok := core.ToolRegistryForProfile(agentprofile.Texture).Lookup("desk_go_eval")
	if !ok {
		t.Fatal("no desk_go_eval tool")
	}
	execCtx := toolregistry.ExecutionContext{
		RunID: rec.RunID, AgentID: rec.AgentID, OwnerID: rec.OwnerID,
		ChannelID: rec.ChannelID, ComputerID: rec.ComputerID,
		Profile: agentprofile.Texture, Role: agentprofile.Texture,
		RunRecord: &rec, WorkingDir: t.TempDir(),
	}
	payload, _ := json.Marshal(map[string]any{"source": `choir.Write("@replace b2\nChanged text.", "change")`, "timeout_ms": 15000})
	out, err := tool.Func(toolregistry.WithExecutionContext(ctx, execCtx), payload)
	if err == nil || !strings.Contains(err.Error(), "no longer writable") {
		t.Fatalf("cell = %q err = %v, want the real run-not-writable refusal", out, err)
	}
	var line string
	for _, l := range strings.Split(logs.String(), "\n") {
		if strings.Contains(l, "runtime: cell run=") {
			line = l
		}
	}
	if !strings.Contains(line, "class=reduce_refused") || !strings.Contains(line, "reason=run_not_writable") {
		t.Fatalf("cell line = %q, want reduce_refused/run_not_writable", line)
	}
}
