package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// K7 W1: run-memory tape ops per turn, counted at the tape. Writes happen at
// the same moments as before (the assistant's call before its tool runs, the
// result after); the batched op is used only where entries were already
// appended together.

const (
	turnAssistantToolUse = `{"role":"assistant","content":[{"type":"tool_use","id":"call-1","name":"echo","input":{}},{"type":"tool_use","id":"call-2","name":"echo","input":{}}]}`
	turnToolResult       = `{"role":"user","content":[{"type":"tool_result","tool_use_id":"call-1","content":"a"},{"type":"tool_result","tool_use_id":"call-2","content":"b"}]}`
	turnFinalAssistant   = `{"role":"assistant","content":[{"type":"text","text":"done"}]}`
)

func turnManager(t *testing.T) (*runMemoryManager, *Runtime, *types.RunRecord) {
	t.Helper()
	rt := telemetryRuntime(t, "computer-turn-one-op")
	rec := &types.RunRecord{RunID: "run-turn", OwnerID: "owner-turn", AgentID: "agent-turn", ComputerID: "computer-turn-one-op"}
	return newRunMemoryManager(rt.store, rec, rt.cfg, nil), rt, rec
}

func runMemoryOps(rt *Runtime) int64 {
	return rt.store.TelemetryStats().TapeOpsByFamily["run_memory"]
}

func manyMessages(n int) []json.RawMessage {
	out := make([]json.RawMessage, n)
	for i := range out {
		out[i] = json.RawMessage(fmt.Sprintf(`{"role":"user","content":"m%d"}`, i))
	}
	return out
}

// The ops-per-turn table (before the change, after), asserted. A plain answer
// and a tool turn cost what they cost: the call is written before its tool
// runs and the result after, each at its own moment.
func TestRunMemoryTapeOpsPerTurn(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name         string
		do           func(m *runMemoryManager) error
		before, want int64
	}{
		{"plain answer turn", func(m *runMemoryManager) error {
			return m.hooks().AfterAppendMessage(ctx, "assistant", json.RawMessage(turnFinalAssistant))
		}, 1, 1},
		{"one-tool turn", func(m *runMemoryManager) error {
			if err := m.hooks().AfterAppendMessage(ctx, "assistant", json.RawMessage(`{"role":"assistant","content":[{"type":"tool_use","id":"call-1","name":"echo","input":{}}]}`)); err != nil {
				return err
			}
			return m.hooks().AfterAppendMessage(ctx, "user", json.RawMessage(`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call-1","content":"a"}]}`))
		}, 2, 2},
		{"turn with 2 parallel tools (one result message)", func(m *runMemoryManager) error {
			if err := m.hooks().AfterAppendMessage(ctx, "assistant", json.RawMessage(turnAssistantToolUse)); err != nil {
				return err
			}
			return m.hooks().AfterAppendMessage(ctx, "user", json.RawMessage(turnToolResult))
		}, 2, 2},
		{"three injections at one moment", func(m *runMemoryManager) error {
			return m.hooks().AfterAppendInjected(ctx, types.RunMemoryRoleRuntimeInjection, manyMessages(3))
		}, 3, 1},
		{"opening of a fresh run, 3 messages", func(m *runMemoryManager) error {
			_, err := m.initialize(ctx, manyMessages(3))
			return err
		}, 3, 1},
		{"rewarm opening with a 40-message carried conversation", func(m *runMemoryManager) error {
			return m.appendMessages(ctx, manyMessages(40))
		}, 40, 2},
	}
	for _, c := range cases {
		m, rt, _ := turnManager(t)
		before := runMemoryOps(rt)
		if err := c.do(m); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := runMemoryOps(rt) - before
		t.Logf("%-55s ops: before %2d, after %2d", c.name, c.before, got)
		if got != c.want {
			t.Errorf("%s: %d run-memory ops, want %d", c.name, got, c.want)
		}
	}
}

// A batch of injections reads back as the same entries, in order, with the
// injection role, and each still counts as an injection for dedupe.
func TestInjectedBatchReadsBackAsInjections(t *testing.T) {
	m, rt, rec := turnManager(t)
	ctx := context.Background()
	if err := m.hooks().AfterAppendInjected(ctx, types.RunMemoryRoleRuntimeInjection, manyMessages(3)); err != nil {
		t.Fatal(err)
	}
	entries, err := rt.store.ListRunMemoryEntries(ctx, rec.OwnerID, rec.RunID)
	if err != nil || len(entries) != 3 {
		t.Fatalf("entries = %d, %v; want 3", len(entries), err)
	}
	for i, e := range entries {
		if e.Role != types.RunMemoryRoleRuntimeInjection || e.Seq != int64(i+1) || string(e.Message) != string(manyMessages(3)[i]) {
			t.Fatalf("entry %d = %+v", i, e)
		}
	}
}
