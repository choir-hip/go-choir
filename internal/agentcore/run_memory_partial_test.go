package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// failingCAS fails every head CAS from the nth call after arm on. A definite
// failure is the host's refusal; otherwise the reply is lost (outcome unknown;
// the appender's re-send fails the same way, and nothing was committed).
type failingCAS struct {
	computerevent.HeadCAS
	calls    atomic.Int32
	failFrom atomic.Int32 // 0: never
	definite bool
}

func (c *failingCAS) CompareAndSwap(ctx context.Context, request computerevent.CASRequest) (computerevent.Receipt, error) {
	n := c.calls.Add(1)
	if from := c.failFrom.Load(); from > 0 && n >= from {
		if c.definite {
			return computerevent.Receipt{}, &computerevent.CASError{Status: 409, Definite: true, Err: errors.New("test host: refused")}
		}
		return computerevent.Receipt{}, errors.New("test host: reply lost")
	}
	return c.HeadCAS.CompareAndSwap(ctx, request)
}

// arm makes the nth CAS from now fail, and every one after it.
func (c *failingCAS) arm(n int) { c.failFrom.Store(c.calls.Load() + int32(n)) }
func (c *failingCAS) disarm()   { c.failFrom.Store(0) }

const partialEventBudget = 48 << 10 // two 20 KiB messages to an event

func partialManager(t *testing.T, definite bool) (*runMemoryManager, *Runtime, *types.RunRecord, *failingCAS) {
	t.Helper()
	restore := store.LowerRunMemoryEventMaxBytesForTest(partialEventBudget)
	t.Cleanup(restore)
	var cas *failingCAS
	rt := telemetryRuntimeWithCAS(t, "computer-partial", func(inner computerevent.HeadCAS) computerevent.HeadCAS {
		cas = &failingCAS{HeadCAS: inner, definite: definite}
		return cas
	})
	rec := &types.RunRecord{RunID: "run-partial", OwnerID: "owner-partial", AgentID: "agent-partial", ComputerID: "computer-partial"}
	return newRunMemoryManager(rt.store, rec, rt.cfg, nil), rt, rec, cas
}

// updatePackets are n coagent update packets for rec, each a user message of
// about 20 KiB carrying one update id, as the injector builds them.
func updatePackets(rec *types.RunRecord, n int) ([]json.RawMessage, []string) {
	var msgs []json.RawMessage
	var ids []string
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("update-%d", i)
		envelope, _ := json.Marshal(map[string]any{
			"schema": lifecycleInjectionEnvelopeSchemaV1, "packet_type": coagentPacketTypeUpdate,
			"owner_id": rec.OwnerID, "computer_id": rec.ComputerID, "target_run_id": rec.RunID,
			"trajectory_id": lifecycleControlTrajectoryForRun(rec), "target_agent_id": rec.AgentID,
			"updates": []map[string]string{{"update_id": id}}, "pad": strings.Repeat("p", 20<<10),
		})
		text := coagentUpdatePacketPreamble(coagentPacketDeliveryMid) + "\n\n" + string(envelope)
		msg, _ := json.Marshal(map[string]any{"role": "user", "content": []map[string]string{{"type": "text", "text": text}}})
		msgs = append(msgs, msg)
		ids = append(ids, id)
	}
	return msgs, ids
}

func notedUpdateIDs(rec *types.RunRecord) []string {
	ids := append([]string(nil), metadataStringSlice(rec.Metadata["worker_update_ids"])...)
	sort.Strings(ids)
	return ids
}

func rowsOf(t *testing.T, rt *Runtime, rec *types.RunRecord) []types.RunMemoryEntry {
	t.Helper()
	rows, err := rt.store.ListRunMemoryEntries(context.Background(), rec.OwnerID, rec.RunID)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// Six injections over three events; the host refuses the second event for
// certain. The two durable injections are noted exactly as the per-entry path
// noted each, the four unwritten are not, the failure is the injection-append
// failure, and delivering the four again writes them once, after the two.
func TestAPartlyWrittenInjectionBatchNotesItsDurablePrefix(t *testing.T) {
	m, rt, rec, cas := partialManager(t, true)
	ctx := context.Background()
	msgs, ids := updatePackets(rec, 6)
	cas.arm(2)
	err := m.hooks().AfterAppendInjected(ctx, types.RunMemoryRoleRuntimeInjection, msgs)
	if !errors.Is(err, ErrRuntimeInjectionAppendFailed) {
		t.Fatalf("err = %v; want ErrRuntimeInjectionAppendFailed", err)
	}
	var partial *store.RunMemoryPartialError
	if !errors.As(err, &partial) || len(partial.Durable) != 2 || partial.OutcomeUnknown() {
		t.Fatalf("partial = %+v; want 2 durable, outcome known", partial)
	}
	if got := notedUpdateIDs(rec); strings.Join(got, ",") != strings.Join(ids[:2], ",") {
		t.Fatalf("noted %v; want exactly the durable prefix %v", got, ids[:2])
	}
	if rows := rowsOf(t, rt, rec); len(rows) != 2 {
		t.Fatalf("rows = %d; want 2", len(rows))
	}
	// The rest is still deliverable: it is not noted, and the durable rows
	// name only the prefix, which is what the dedupe reads.
	seen, _ := lifecycleInjectionIDsFromRunMemory(rec, rowsOf(t, rt, rec))
	if len(seen) != 2 || !seen[ids[0]] || !seen[ids[1]] {
		t.Fatalf("durable memory names %v; want the first two", seen)
	}
	cas.disarm()
	if err := m.hooks().AfterAppendInjected(ctx, types.RunMemoryRoleRuntimeInjection, msgs[2:]); err != nil {
		t.Fatalf("delivering the rest: %v", err)
	}
	rows := rowsOf(t, rt, rec)
	if len(rows) != 6 {
		t.Fatalf("rows = %d; want 6, each update once", len(rows))
	}
	seen, _ = lifecycleInjectionIDsFromRunMemory(rec, rows)
	if len(seen) != 6 || strings.Join(notedUpdateIDs(rec), ",") != strings.Join(ids, ",") {
		t.Fatalf("durable %v, noted %v; want all six", seen, notedUpdateIDs(rec))
	}
}

// The failing event's outcome is unknown: its two injections are not noted
// (as the per-entry path noted nothing for a failed entry); the durable two
// are.
func TestAnUnknownInjectionEventIsNotNoted(t *testing.T) {
	m, rt, rec, cas := partialManager(t, false)
	msgs, ids := updatePackets(rec, 6)
	cas.arm(2)
	err := m.hooks().AfterAppendInjected(context.Background(), types.RunMemoryRoleRuntimeInjection, msgs)
	var partial *store.RunMemoryPartialError
	if !errors.As(err, &partial) || !partial.OutcomeUnknown() || len(partial.Unknown) != 2 || len(partial.Durable) != 2 {
		t.Fatalf("err = %v; want 2 durable and 2 of unknown outcome", err)
	}
	if got := notedUpdateIDs(rec); strings.Join(got, ",") != strings.Join(ids[:2], ",") {
		t.Fatalf("noted %v; want only %v", got, ids[:2])
	}
	if rows := rowsOf(t, rt, rec); len(rows) != 2 {
		t.Fatalf("rows = %d; want 2", len(rows))
	}
}

// A run's opening refused at its second event: the run fails with the typed
// error, the prefix stays durable, and a resumed run sees non-empty memory and
// resumes (it does not write the opening again). This is what the one-entry-
// at-a-time opening did before batching when its second entry was refused; it
// can now happen only for an opening over the event budget.
func TestAPartlyWrittenOpeningFailsTheRunAndAResumedRunReadsThePrefix(t *testing.T) {
	m, rt, rec, cas := partialManager(t, true)
	ctx := context.Background()
	opening, _ := updatePackets(rec, 6)
	cas.arm(2)
	_, err := m.initialize(ctx, opening)
	var partial *store.RunMemoryPartialError
	if err == nil || !errors.As(err, &partial) || len(partial.Durable) != 2 {
		t.Fatalf("initialize err = %v; want a partial error with 2 durable", err)
	}
	if isRunMemoryBlockedError(err) {
		t.Fatal("a partly written opening is a failed run, not a blocked one")
	}
	cas.disarm()
	resumed := newRunMemoryManager(rt.store, rec, rt.cfg, nil)
	if _, err := resumed.initialize(ctx, opening); err != nil {
		t.Fatalf("resumed initialize: %v", err)
	}
	if resumed.startedFresh {
		t.Fatal("a resumed run wrote its opening again")
	}
	if rows := rowsOf(t, rt, rec); len(rows) != 2 {
		t.Fatalf("rows = %d; want the 2 durable and nothing duplicated", len(rows))
	}
}

// The same for a carried conversation: the new run fails, the prefix is
// durable under the new run only, the source run is untouched.
func TestAPartlyWrittenCarryFailsTheRunAndLeavesTheSourceAlone(t *testing.T) {
	m, rt, rec, cas := partialManager(t, true)
	ctx := context.Background()
	src := &types.RunRecord{RunID: "run-source", OwnerID: rec.OwnerID, AgentID: rec.AgentID, ComputerID: rec.ComputerID}
	srcMsgs, _ := updatePackets(src, 6)
	for i := range srcMsgs {
		srcMsgs[i], _ = json.Marshal(map[string]string{"role": "user", "content": fmt.Sprintf("%d%s", i, strings.Repeat("c", 20<<10))})
	}
	seed := newRunMemoryManager(rt.store, src, rt.cfg, nil)
	if err := seed.appendMessages(ctx, srcMsgs); err != nil {
		t.Fatal(err)
	}
	rec.Metadata = map[string]any{runMetadataActorRewarmSource: "run-source"}
	cas.arm(2)
	err := m.carryActorConversation(ctx, rec.OwnerID, rec.ComputerID, rec.AgentID, rec.RunID)
	var partial *store.RunMemoryPartialError
	if err == nil || !errors.As(err, &partial) || len(partial.Durable) != 2 {
		t.Fatalf("carry err = %v; want a partial error with 2 durable", err)
	}
	if rows := rowsOf(t, rt, rec); len(rows) != 2 {
		t.Fatalf("new run rows = %d; want 2", len(rows))
	}
	if rows := rowsOf(t, rt, src); len(rows) != 6 {
		t.Fatalf("source rows = %d; want 6", len(rows))
	}
}
