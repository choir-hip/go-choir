package store

// The census the run-memory retirement pass takes of every run group it
// considers (run_memory_retire.go). Ways it can fail, written before the code:
//
//   - C1: a run group is counted twice, or not at all, so the dispositions do
//     not sum to the groups (or the rows to the table);
//   - C2: the census changes what is retired: the selected set differs from the
//     selection before the census existed (legacySelectRunMemoryRetirements);
//   - C3: a run past the per-pass cap is silently dropped instead of counted
//     as not reached;
//   - C4: the census needs a wider read than the covering index;
//   - C5: the last pass's census is not kept, or is lost between passes.

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// memSeedEntries writes entries of the given kinds for a run with no run
// record unless record is true (then through memSeed's state).
func memSeedEntries(t *testing.T, h *tapeHarness, runID, agentID string, kinds []types.RunMemoryEntryKind, entryAgo time.Duration, now time.Time) {
	t.Helper()
	for i, kind := range kinds {
		_, err := h.store.AppendRunMemoryEntry(context.Background(), types.RunMemoryEntry{
			RunID: runID, OwnerID: "owner-1", AgentID: agentID, Kind: kind, Role: "user",
			Message: json.RawMessage(`{"text":"hello"}`), CreatedAt: now.Add(-entryAgo + time.Duration(i)*time.Second),
		})
		if err != nil {
			t.Fatalf("append %s: %v", runID, err)
		}
	}
}

// memCensusScript is memScript plus a run in each remaining disposition.
func memCensusScript(t *testing.T, h *tapeHarness, now time.Time) {
	day := 24 * time.Hour
	memScript(t, h, now)
	memSeed(t, h, "z-pass", docAgent("z"), types.RunPassivated, 40*day, 40*day, now)
	memSeed(t, h, "z-blk", docAgent("z"), types.RunBlocked, 40*day, 40*day, now)
	memSeed(t, h, "z-run", docAgent("z"), types.RunRunning, 0, 40*day, now)
	memSeed(t, h, "z-fin", docAgent("z"), types.RunCompleted, 2*day, 40*day, now)
	memSeedEntries(t, h, "z-nf", docAgent("z"), []types.RunMemoryEntryKind{"message", "message", "rlm_inbox_cursor"}, 41*day, now)
	// No record, newest entry inside the thirty day hold.
	memSeedEntries(t, h, "z-nh", "agent-n", []types.RunMemoryEntryKind{"message", "message", "rlm_inbox_cursor"}, 20*day, now)
	// Finished inside the window though the entries are old: a worker, so unprotected.
	memSeed(t, h, "f-fin", "agent-f", types.RunCompleted, 2*day, 40*day, now)
	// A finished run holding only its cursor (retirable = 0).
	if err := h.store.CreateRunOG(context.Background(), types.RunRecord{RunID: "z-cur", AgentID: docAgent("z"), OwnerID: "owner-1", ComputerID: "computer-1", State: types.RunCompleted, CreatedAt: now.Add(-51 * day), UpdatedAt: now.Add(-50 * day)}); err != nil {
		t.Fatal(err)
	}
	memSeedEntries(t, h, "z-cur", docAgent("z"), []types.RunMemoryEntryKind{"rlm_inbox_cursor"}, 50*day, now)
	memSeed(t, h, "z-new1", docAgent("z"), types.RunCompleted, 10*day, 10*day, now)
	memSeed(t, h, "z-new2", docAgent("z"), types.RunCompleted, 9*day, 9*day, now)
}

func censusByName(c RunMemoryCensus) map[string]RunMemoryDisposition {
	out := map[string]RunMemoryDisposition{}
	for _, d := range c.Dispositions {
		out[d.Disposition] = d
	}
	return out
}

func TestRunMemoryCensusCountsEveryGroupExactlyOnce(t *testing.T) {
	carryCapPastTheFixtures(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	memCensusScript(t, h, now)

	ids, c, err := h.store.selectRunMemory(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"v1", "v2", "v3", "v4", "x-new", "z-new1", "z-nf"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("selected %v, want %v", ids, want)
	}
	got := censusByName(c)
	want := map[string][2]int64{ // runs, entries
		"retired":                     {6, 18}, // v1-v4, x-new (failed), z-new1
		"retired_no_run_record":       {1, 3},  // z-nf
		"kept_no_run_record_in_hold":  {1, 3},  // z-nh
		"kept_only_cursor_entries":    {1, 1},
		"kept_newest_entry_in_window": {1, 3},
		"kept_carry_source_7_30d":     {3, 9}, // x-old (its newest entry is two seconds inside thirty days), x-mid, z-new2
		"kept_carry_source_over_30d":  {1, 3}, // z-fin
		"kept_state_passivated":       {2, 6},
		"kept_state_blocked":          {2, 6},
		"kept_state_other:running":    {2, 6},
		"kept_finished_in_window":     {1, 3}, // f-fin
		"not_reached_over_cap":        {0, 0},
		"kept_unreadable_time":        {0, 0},
		"kept_run_record_unreadable":  {0, 0},
		"kept_run_agent_disagrees":    {0, 0},
		"kept_append_failed":          {0, 0},
		"kept_run_copies_disagree":    {0, 0},
		"kept_mixed_owner_rows":       {0, 0},
		"kept_loop_id_invalid":        {0, 0},
	}
	var runs, entries int64
	for _, d := range c.Dispositions {
		runs += d.Runs
		entries += d.Entries
	}
	for name, w := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("no disposition %s in %+v", name, c.Dispositions)
			continue
		}
		if g.Runs != w[0] || g.Entries != w[1] {
			t.Errorf("%s = %d runs %d entries, want %d, %d", name, g.Runs, g.Entries, w[0], w[1])
		}
	}
	if len(got) != len(want) {
		t.Errorf("dispositions %v, want exactly %d", c.Dispositions, len(want))
	}
	if runs != 21 || c.Groups != 21 {
		t.Errorf("dispositions sum to %d runs, groups %d, want 21", runs, c.Groups)
	}
	var tableRows int
	for _, n := range memRunsWithRows(t, h.store) {
		tableRows += n
	}
	if entries != int64(tableRows) || c.Entries != int64(tableRows) {
		t.Errorf("dispositions sum to %d entries, census %d, table %d", entries, c.Entries, tableRows)
	}
	if got["retired"].RetirableEntries != 12 {
		t.Errorf("retired retirable entries = %d, want 12", got["retired"].RetirableEntries)
	}
	if c.Agents != 9 || c.AgentsWithOneOrTwoRuns != 6 {
		t.Errorf("agents = %d (%d with 1-2 runs), want 9 (6)", c.Agents, c.AgentsWithOneOrTwoRuns)
	}
	// The protected set (document custodians only) regardless of the order
	// the rules apply in.
	ov := c.CarrySources
	if ov.Within7d.Runs != 0 || ov.From7To30d.Runs != 3 || ov.Over30d.Runs != 1 {
		t.Errorf("carry sources = %+v, want 0/3/1", ov)
	}
}

// C2 (the census leaves the selection as it was) had an oracle that was a copy
// of the rule it checked, so it could only agree with it; it is gone. The
// selected sets are asserted by name in the tests above and in
// run_memory_retire_r1_test.go.

// C3: runs beyond the cap are counted as not reached, and the set is still the
// legacy set.
func TestRunMemoryCensusCountsRunsBeyondTheCap(t *testing.T) {
	carryCapPastTheFixtures(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	ops := runMemoryRetireMaxOps
	runMemoryRetireMaxOps = 1
	t.Cleanup(func() { runMemoryRetireMaxOps = ops })
	total := computerevent.RunMemoryRetireMaxRuns + 5 + runMemoryKeepPerAgent
	for i := 0; i < total; i++ {
		memSeed(t, h, "c"+strconv.Itoa(1000+i), docAgent("c"), types.RunCompleted, 40*day-time.Duration(i)*time.Minute, 40*day-time.Duration(i)*time.Minute, now)
	}
	ids, c, err := h.store.selectRunMemory(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != computerevent.RunMemoryRetireMaxRuns {
		t.Fatalf("selected %d, want %d", len(ids), computerevent.RunMemoryRetireMaxRuns)
	}
	// The two newest runs are the carry sources; the oldest hundred go.
	if ids[0] != "c1000" || slices.Contains(ids, "c"+strconv.Itoa(1000+total-1)) {
		t.Fatalf("selection %v... is not the oldest runs", ids[:3])
	}
	got := censusByName(c)
	if got["retired"].Runs != int64(len(ids)) || got["not_reached_over_cap"].Runs != 5 || got["kept_carry_source_over_30d"].Runs != 2 {
		t.Fatalf("census %+v", c.Dispositions)
	}
	if c.Groups != int64(total) {
		t.Fatalf("groups %d, want %d", c.Groups, total)
	}
}

// C5: a pass records its census with its times; none before the first pass.
func TestRunMemoryCensusIsKeptFromTheLastPass(t *testing.T) {
	carryCapPastTheFixtures(t)
	ctx := context.Background()
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	before := h.store.RunMemoryRetirementCensus()
	if before.Passes != 0 || before.StartedAt != nil || before.FinishedAt != nil || before.Dispositions == nil || len(before.Dispositions) != 0 {
		t.Fatalf("before any pass: %+v", before)
	}
	memCensusScript(t, h, now)
	if _, err := h.store.RetireRunMemory(ctx, now); err != nil {
		t.Fatal(err)
	}
	c := h.store.RunMemoryRetirementCensus()
	if c.Passes != 1 || c.StartedAt == nil || c.FinishedAt == nil || c.FinishedAt.Before(*c.StartedAt) {
		t.Fatalf("after a pass: %+v", c)
	}
	if censusByName(c)["retired"].Runs != 6 || censusByName(c)["retired_no_run_record"].Runs != 1 {
		t.Fatalf("census %+v", c.Dispositions)
	}
	// The second pass finds the retired runs holding only cursors.
	if _, err := h.store.RetireRunMemory(ctx, now); err != nil {
		t.Fatal(err)
	}
	c = h.store.RunMemoryRetirementCensus()
	if c.Passes != 2 || censusByName(c)["retired"].Runs != 0 {
		t.Fatalf("second pass: %+v", c)
	}
}
