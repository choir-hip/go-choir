package store

// K7 R1, the property the cap must keep (docs/design/
// retention-as-tape-operations-2026-12-08.md): after ANY op of a run-memory pass
// is applied, not only after a finished pass, every document agent's carry
// source (LatestActorRunMemoryEntries) is the same run as before the pass, or
// none; never an older run. The tests apply a plan one op at a time, in the
// order RetireRunMemory emits, and check after each op.

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// putRunRecord writes a run record with the given times (zero times stay zero
// in the record) under the lifecycle id.
func putRunRecord(t *testing.T, h *tapeHarness, runID, agentID string, state types.RunState, created, updated time.Time, finished *time.Time, now time.Time) {
	t.Helper()
	rec := types.RunRecord{RunID: runID, AgentID: agentID, OwnerID: "owner-1", ComputerID: "computer-1", TrajectoryID: "trajectory-1",
		State: state, CreatedAt: created, UpdatedAt: updated, FinishedAt: finished}
	obj, err := lifecycleObject(ogKindRun, "owner-1", "computer-1", runID, rec, lifecycleMetadataAgent(runID, agentID), now, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.ogStore.PutBatch(context.Background(), objectgraph.Batch{Objects: []objectgraph.Object{obj}}); err != nil {
		t.Fatalf("put run %s: %v", runID, err)
	}
}

// carrySources is every agent's carry source now ("" for none).
func carrySources(t *testing.T, s *Store, agents []string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, a := range agents {
		id, _, err := s.LatestActorRunMemoryEntries(context.Background(), "owner-1", "computer-1", a, "")
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatalf("the reader failed: %v", err)
		}
		out[a] = id
	}
	return out
}

// passStats is what applyPassesOpByOp saw.
type passStats struct {
	ops, passes, maxPlan int
	sizes, bounds        []int
}

// applyPassesOpByOp runs the plan the live job would run, perOp runs to an op, in
// RetireRunMemory's emission order, and calls check after every op. bound(pass)
// is the runs the pass may name (0: the default).
func applyPassesOpByOp(t *testing.T, h *tapeHarness, now time.Time, perOp int, bound func(pass int) int, check func(op string)) passStats {
	t.Helper()
	ctx := context.Background()
	was := runMemoryRetirePassBound
	defer func() { runMemoryRetirePassBound = was }()
	var st passStats
	for pass := 0; pass < 200; pass++ {
		runMemoryRetirePassBound = bound(pass)
		plan, _, err := h.store.selectRunMemoryPlan(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		ids = append(ids, plan.recorded...)
		ids = append(ids, plan.noRecord...)
		if len(ids) == 0 {
			return st
		}
		st.passes++
		st.maxPlan = max(st.maxPlan, len(ids))
		st.sizes = append(st.sizes, len(ids))
		st.bounds = append(st.bounds, bound(pass))
		for start := 0; start < len(ids); start += perOp {
			chunk := ids[start:min(start+perOp, len(ids))]
			body, err := marshalJSON(computerevent.RunMemoryRetireProjection{RunIDs: chunk, KeepKinds: runMemoryRetireKeepKinds, Reason: "test"})
			if err != nil {
				t.Fatal(err)
			}
			if err := h.store.ensureProjectionBatchTrimFloor(); err != nil {
				t.Fatal(err)
			}
			if err := h.store.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpRunMemoryRetire, Body: body}}); err != nil {
				t.Fatal(err)
			}
			st.ops++
			check(fmt.Sprintf("pass %d op %v", pass, chunk))
		}
	}
	t.Fatal("the plan never ran dry")
	return st
}

// The reviewer's counterexample: one agent's three completed runs, many old
// runs of other agents, a pass bounded below the backlog. Run ids sort so the
// agent's newest runs come before its oldest in loop_id order.
func TestBoundedPassNeverHandsTheCarryToAnOlderRun(t *testing.T) {
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	agent := docAgent("seat")
	memSeedLifecycle(t, h, "owner-1", "a-new1", agent, types.RunCompleted, 40*day, 40*day, now)
	memSeedLifecycle(t, h, "owner-1", "a-new2", agent, types.RunCompleted, 45*day, 45*day, now)
	memSeedLifecycle(t, h, "owner-1", "z-old", agent, types.RunCompleted, 60*day, 60*day, now)
	for i := 0; i < 30; i++ {
		memSeedLifecycle(t, h, "owner-1", fmt.Sprintf("m-other-%02d", i), fmt.Sprintf("worker-%d", i), types.RunCompleted, 50*day, 50*day, now)
	}
	agents := []string{agent}
	before := carrySources(t, h.store, agents)
	if before[agent] != "a-new1" {
		t.Fatalf("before: %v", before)
	}
	// The pass names one run at a time, in loop id order, as the plan walks.
	st := applyPassesOpByOp(t, h, now, 1, func(int) int { return 1 }, func(op string) {
		if got := carrySources(t, h.store, agents)[agent]; got != "" && got != before[agent] {
			t.Fatalf("after %s: the carry is %q, was %q", op, got, before[agent])
		}
	})
	if st.ops < 10 {
		t.Fatalf("only %d ops; the pass bound did not bite", st.ops)
	}
}

// Each reason an older run keeps entries blocks the newer slots, and the pass
// that cannot release the older run leaves the carry alone.
func TestOlderRunKeptForAnyReasonBlocksTheNewerSlots(t *testing.T) {
	for _, tc := range []struct {
		name string
		old  func(t *testing.T, h *tapeHarness, agent string, now time.Time)
	}{
		{"mixed-owner rows", func(t *testing.T, h *tapeHarness, agent string, now time.Time) {
			day := 24 * time.Hour
			memSeedLifecycle(t, h, "owner-1", "old", agent, types.RunCompleted, 90*day, 90*day, now)
			if _, err := h.store.AppendRunMemoryEntry(context.Background(), types.RunMemoryEntry{RunID: "old", OwnerID: "owner-2", AgentID: agent, Kind: "message", Role: "user", CreatedAt: now.Add(-90 * day)}); err != nil {
				t.Fatal(err)
			}
		}},
		{"a record with no dates at all", func(t *testing.T, h *tapeHarness, agent string, now time.Time) {
			putRunRecord(t, h, "old", agent, types.RunCompleted, time.Time{}, time.Time{}, nil, now)
			memSeedEntries(t, h, "old", agent, entryKinds, 90*24*time.Hour, now)
		}},
		{"recent entries inside the window", func(t *testing.T, h *tapeHarness, agent string, now time.Time) {
			day := 24 * time.Hour
			memSeedLifecycle(t, h, "owner-1", "old", agent, types.RunCompleted, 90*day, 2*day, now)
		}},
		{"a passivated run", func(t *testing.T, h *tapeHarness, agent string, now time.Time) {
			day := 24 * time.Hour
			memSeedLifecycle(t, h, "owner-1", "old", agent, types.RunPassivated, 90*day, 90*day, now)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withRetireKnobs(t)
			h := newTapeHarness(t)
			now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
			day := 24 * time.Hour
			agent := docAgent("kept")
			tc.old(t, h, agent, now)
			memSeedLifecycle(t, h, "owner-1", "new1", agent, types.RunCompleted, 35*day, 35*day, now)
			memSeedLifecycle(t, h, "owner-1", "new2", agent, types.RunCompleted, 40*day, 40*day, now)
			before := carrySources(t, h.store, []string{agent})[agent]
			if before == "" {
				t.Fatal("no carry source before")
			}
			applyPassesOpByOp(t, h, now, 1, func(int) int { return 0 }, func(op string) {
				if got := carrySources(t, h.store, []string{agent})[agent]; got != "" && got != before {
					t.Fatalf("after %s the carry is %q, was %q", op, got, before)
				}
			})
		})
	}
}

// sourcesWithExcludes is each agent's carry source with nothing excluded and
// with each of its runs excluded in turn (the reader's excludeRunID).
func sourcesWithExcludes(t *testing.T, s *Store, runs map[string][]string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for agent, ids := range runs {
		for _, ex := range append([]string{""}, ids...) {
			id, _, err := s.LatestActorRunMemoryEntries(context.Background(), "owner-1", "computer-1", agent, ex)
			if err != nil && !errors.Is(err, ErrNotFound) {
				t.Fatalf("the reader failed: %v", err)
			}
			out[agent+"|"+ex] = id
		}
	}
	return out
}

// The property over random agents: one to five runs, every state the reader can
// return or skip, finish times that are equal, absent or dated, entry ages
// independent of finish ages, a run whose rows carry an unreadable time or a
// padded loop id, random pass bounds, the real ten runs to an op or one, the
// reader asked with each run excluded in turn; checked after every op.
func TestCarrySourceIsTheSameOrNoneAfterEveryOp(t *testing.T) {
	for seed := int64(1); seed <= 4; seed++ {
		seed := seed
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) {
			withRetireKnobs(t)
			h := newTapeHarness(t)
			rng := rand.New(rand.NewSource(seed))
			now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
			day := 24 * time.Hour
			states := []types.RunState{types.RunCompleted, types.RunCompleted, types.RunCompleted, types.RunPassivated, types.RunFailed, types.RunBlocked, types.RunRunning, types.RunCancelled}
			ages := []time.Duration{3 * day, 10 * day, 20 * day, 31 * day, 35 * day, 50 * day, 90 * day}
			entryAges := []time.Duration{1 * day, 8 * day, 40 * day, 90 * day}
			runs := map[string][]string{}
			for a := 0; a < 12; a++ {
				agent := docAgent(fmt.Sprintf("r%d-%d", seed, a))
				var prevFin time.Time
				for r := 0; r < 1+rng.Intn(5); r++ {
					// Some runs sort late (prefix z) so an agent's older holders can
					// lie beyond the first window of the plan's loop id walk.
					prefix := "s"
					if (a+r)%3 == 1 {
						prefix = "z"
					}
					id := fmt.Sprintf("%s%d-a%02d-r%d", prefix, seed, a, r)
					runs[agent] = append(runs[agent], id)
					st := states[rng.Intn(len(states))]
					fin := now.Add(-ages[rng.Intn(len(ages))])
					if !prevFin.IsZero() && rng.Intn(6) == 0 {
						fin = prevFin // equal finish times
					}
					prevFin = fin
					switch {
					case rng.Intn(10) == 0:
						putRunRecord(t, h, id, agent, st, time.Time{}, time.Time{}, nil, now) // no dates
					case st.Terminal():
						putRunRecord(t, h, id, agent, st, fin.Add(-time.Hour), fin, &fin, now)
					default:
						putRunRecord(t, h, id, agent, st, fin.Add(-time.Hour), fin, nil, now)
					}
					if rng.Intn(8) != 0 {
						memSeedEntries(t, h, id, agent, entryKinds, entryAges[rng.Intn(len(entryAges))], now)
						// (An unreadable time makes the reader itself fail on that run, as
						// before this change; TestUnreadableOlderGroupBlocksTheNewerSlots
						// covers the group where the reader never reaches it.)
						switch rng.Intn(12) {
						case 1: // a padded loop id beside the real one
							if _, err := h.store.db.Exec(`INSERT INTO run_memory_entries (entry_id, loop_id, owner_id, agent_id, seq, kind, role, message_json, created_at)
								VALUES (?, ?, 'owner-1', ?, 99, 'message', 'user', '{}', ?)`, "pad-"+id, id+" ", agent, now.Add(-60*day).Format("2006-01-02 15:04:05")); err != nil {
								t.Fatal(err)
							}
						}
					}
				}
			}
			before := sourcesWithExcludes(t, h.store, runs)
			bounds := []int{1, 2, 3, 5, 0}
			perOp := 1
			if seed%2 == 0 {
				perOp = runMemoryRetireRunsPerOp // the real chunk, ten to an op
			}
			checked := 0
			st := applyPassesOpByOp(t, h, now, perOp, func(pass int) int { return bounds[(pass+int(seed))%len(bounds)] }, func(op string) {
				checked++
				got := sourcesWithExcludes(t, h.store, runs)
				var bad []string
				for k, id := range got {
					if id != "" && id != before[k] {
						bad = append(bad, fmt.Sprintf("%s: %q was %q", k, id, before[k]))
					}
				}
				if len(bad) > 0 {
					sort.Strings(bad)
					t.Fatalf("after %s the carry moved to an older run: %v", op, bad)
				}
			})
			if checked == 0 {
				t.Fatal("the generated store retired nothing; the property was not exercised")
			}
			for i, n := range st.sizes {
				if b := st.bounds[i]; b > 0 && n > b+runMemoryRetireScanFactor*b {
					t.Errorf("pass %d named %d runs; the bound is %d + %d x %d", i, n, b, runMemoryRetireScanFactor, b)
				}
			}
		})
	}
}

// An older run whose rows the selection cannot read (an unreadable time) may
// hold carry entries: it blocks the newer slots.
func TestUnreadableOlderGroupBlocksTheNewerSlots(t *testing.T) {
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	agent := docAgent("unk")
	memSeedLifecycle(t, h, "owner-1", "u-new", agent, types.RunCompleted, 35*day, 35*day, now)
	memSeedLifecycle(t, h, "owner-1", "u-mid", agent, types.RunCompleted, 40*day, 40*day, now)
	memSeedLifecycle(t, h, "owner-1", "u-old", agent, types.RunCompleted, 60*day, 60*day, now)
	if _, err := h.store.db.Exec(`UPDATE run_memory_entries SET created_at = 'not a time' WHERE loop_id = 'u-old'`); err != nil {
		t.Fatal(err)
	}
	runs := map[string][]string{agent: {"u-new", "u-mid", "u-old"}}
	before := sourcesWithExcludes(t, h.store, runs)
	if before[agent+"|"] != "u-new" {
		t.Fatalf("before: %v", before)
	}
	applyPassesOpByOp(t, h, now, 1, func(int) int { return 0 }, func(op string) {
		for k, id := range sourcesWithExcludes(t, h.store, runs) {
			if id != "" && id != before[k] {
				t.Fatalf("after %s: %s is %q, was %q", op, k, id, before[k])
			}
		}
	})
	rows := memRunsWithRows(t, h.store)
	for _, id := range []string{"u-new", "u-mid"} {
		if rows[id] != 3 {
			t.Fatalf("%s holds %d entries; the unreadable older run should have kept it", id, rows[id])
		}
	}
}

// One agent with several times the pass's pull budget of old runs: the passes
// release a suffix each, oldest first, the property holds after every op, no
// pass names more than its bound plus the scan cap, and the agent drains in a bounded number
// of passes (the livelock of a bounded pass whose runs are all blocked stays gone).
func TestBoundedPassesDrainAnAgentOfManyOldRuns(t *testing.T) {
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	agent := docAgent("many")
	var ids []string
	// Newest first in the reader's order; run ids sort the other way round, so
	// the plan's loop-id walk reaches the newest runs first.
	for i := 0; i < 14; i++ {
		id := fmt.Sprintf("m-%02d", i)
		memSeedLifecycle(t, h, "owner-1", id, agent, types.RunCompleted, time.Duration(35+i)*day, time.Duration(35+i)*day, now)
		ids = append(ids, id)
	}
	runs := map[string][]string{agent: ids}
	before := sourcesWithExcludes(t, h.store, runs)
	st := applyPassesOpByOp(t, h, now, 1, func(int) int { return 2 }, func(op string) {
		for k, id := range sourcesWithExcludes(t, h.store, runs) {
			if id != "" && id != before[k] {
				t.Fatalf("after %s: %s is %q, was %q", op, k, id, before[k])
			}
		}
	})
	if st.maxPlan > 4 {
		t.Errorf("a pass named %d runs; its bound is 2 and it may pull at most 2 more", st.maxPlan)
	}
	if st.passes > 40 {
		t.Errorf("%d passes for 14 runs", st.passes)
	}
	for _, id := range ids {
		if n := memRunsWithRows(t, h.store)[id]; n != 1 {
			t.Errorf("%s still holds %d entries after the passes ran dry", id, n)
		}
	}
}

// The product emitter, not the test's own: RetireRunMemory emits in plan order
// and stops at the first failed op, so a pass interrupted after any prefix of its
// ops leaves every agent's source the same or none.
func TestRetireRunMemoryInterruptedAfterAnyOpKeepsTheSource(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	for stopAfter := 1; stopAfter <= 4; stopAfter++ {
		t.Run(fmt.Sprint("after", stopAfter), func(t *testing.T) {
			clearRetireWatermarks()
			h := newTapeHarness(t)
			was, wasPer, wasPause, wasRest := runMemoryRetirePassBound, runMemoryRetireRunsPerOp, telemetryRetireChunkPause, telemetryRetireRest
			runMemoryRetireRunsPerOp, telemetryRetireChunkPause, telemetryRetireRest = 1, 80*time.Millisecond, 0
			t.Cleanup(func() {
				runMemoryRetirePassBound, runMemoryRetireRunsPerOp, telemetryRetireChunkPause, telemetryRetireRest = was, wasPer, wasPause, wasRest
			})
			agent := docAgent("emit")
			var ids []string
			for i := 0; i < 6; i++ {
				id := fmt.Sprintf("e-%d", i)
				memSeedLifecycle(t, h, "owner-1", id, agent, types.RunCompleted, time.Duration(35+i)*day, time.Duration(35+i)*day, now)
				ids = append(ids, id)
			}
			runs := map[string][]string{agent: ids}
			before := sourcesWithExcludes(t, h.store, runs)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			start := len(h.tape.snapshot())
			done := make(chan struct{})
			go func() {
				defer close(done)
				for i := 0; i < 400; i++ {
					if len(h.tape.snapshot())-start >= stopAfter {
						cancel()
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
				cancel()
			}()
			_, _ = h.store.RetireRunMemory(ctx, now)
			<-done
			if emitted := len(h.tape.snapshot()) - start; emitted < stopAfter {
				t.Fatalf("only %d ops were emitted before the interruption, want at least %d", emitted, stopAfter)
			}
			for k, id := range sourcesWithExcludes(t, h.store, runs) {
				if id != "" && id != before[k] {
					t.Fatalf("interrupted after %d ops: %s is %q, was %q", stopAfter, k, id, before[k])
				}
			}
		})
	}
}

// A run whose rows name one document agent and whose record names another is
// kept: the slot pre-pass protects it (r.rec.AgentID != g.agentID, fail closed),
// so the safety pass never sees it as a planned run of the wrong chain.
func TestRunWithRowsAndRecordNamingDifferentDocumentAgentsIsKept(t *testing.T) {
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	memSeedLifecycle(t, h, "owner-1", "x-1", docAgent("rec"), types.RunCompleted, 60*day, 60*day, now)
	if _, err := h.store.db.Exec(`UPDATE run_memory_entries SET agent_id = ? WHERE loop_id = 'x-1'`, docAgent("rows")); err != nil {
		t.Fatal(err)
	}
	ids, err := h.store.SelectRunMemoryRetirements(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Fatalf("selected %v; rows and record name different document agents", ids)
	}
}

// The reviewer's liveness probe: an agent whose newest slots are pinned by an old
// passivated run (zp, kept for ever) sorts before five retirable runs. With any
// pass bound the pass must retire the five, bound at a time, and the pinned slots
// stay.
func TestPinnedAgentDoesNotStallABoundedPass(t *testing.T) {
	for _, bound := range []int{1, 2, 3} {
		t.Run(fmt.Sprint("bound", bound), func(t *testing.T) {
			withRetireKnobs(t)
			h := newTapeHarness(t)
			now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
			day := 24 * time.Hour
			agent := docAgent("pin")
			memSeedLifecycle(t, h, "owner-1", "a1", agent, types.RunCompleted, 35*day, 35*day, now)
			memSeedLifecycle(t, h, "owner-1", "a2", agent, types.RunCompleted, 40*day, 40*day, now)
			memSeedLifecycle(t, h, "owner-1", "zp", agent, types.RunPassivated, 90*day, 90*day, now)
			for i := 0; i < 5; i++ {
				memSeedLifecycle(t, h, "owner-1", fmt.Sprintf("m%d", i), fmt.Sprintf("worker-%d", i), types.RunCompleted, 50*day, 50*day, now)
			}
			if !("a1" < "m0" && "a2" < "m0" && "zp" > "m4") {
				t.Fatal("the premise: the pinned agent's slots sort ahead of the retirable runs")
			}
			runs := map[string][]string{agent: {"a1", "a2", "zp"}}
			before := sourcesWithExcludes(t, h.store, runs)
			st := applyPassesOpByOp(t, h, now, 1, func(int) int { return bound }, func(op string) {
				for k, id := range sourcesWithExcludes(t, h.store, runs) {
					if id != "" && id != before[k] {
						t.Fatalf("after %s: %s is %q, was %q", op, k, id, before[k])
					}
				}
			})
			total := 0
			for i, n := range st.sizes {
				total += n
				if i < len(st.sizes)-1 && n != bound {
					t.Errorf("pass %d retired %d runs, want its bound %d (sizes %v)", i, n, bound, st.sizes)
				}
			}
			if total != 5 {
				t.Fatalf("passes retired %d runs, want the 5 retirable (sizes %v)", total, st.sizes)
			}
			rows := memRunsWithRows(t, h.store)
			for _, id := range []string{"a1", "a2", "zp"} {
				if rows[id] != 3 {
					t.Errorf("pinned run %s holds %d entries, want 3", id, rows[id])
				}
			}
		})
	}
}

// The scaled shape: more pinned agents ahead in loop id order than the bound.
// Every pass retires its bound until only pinned slots remain, then the plan is
// empty and stays empty.
func TestManyPinnedAgentsDoNotStallBoundedPasses(t *testing.T) {
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	for p := 0; p < 8; p++ {
		agent := docAgent(fmt.Sprintf("pinned%d", p))
		memSeedLifecycle(t, h, "owner-1", fmt.Sprintf("p%02d-a1", p), agent, types.RunCompleted, 35*day, 35*day, now)
		memSeedLifecycle(t, h, "owner-1", fmt.Sprintf("p%02d-a2", p), agent, types.RunCompleted, 40*day, 40*day, now)
		memSeedLifecycle(t, h, "owner-1", fmt.Sprintf("p%02d-zp", p), agent, types.RunPassivated, 90*day, 90*day, now)
	}
	for i := 0; i < 7; i++ {
		memSeedLifecycle(t, h, "owner-1", fmt.Sprintf("w-%d", i), fmt.Sprintf("worker-%d", i), types.RunCompleted, 50*day, 50*day, now)
	}
	if !("p07-zp" < "w-0") {
		t.Fatal("the premise: the pinned agents sort ahead of the retirable runs")
	}
	st := applyPassesOpByOp(t, h, now, 1, func(int) int { return 3 }, func(string) {})
	want := []int{3, 3, 1}
	if fmt.Sprint(st.sizes) != fmt.Sprint(want) {
		t.Fatalf("pass sizes %v, want %v", st.sizes, want)
	}
	plan, _, err := h.store.selectRunMemoryPlan(context.Background(), now)
	if err != nil || len(plan.recorded)+len(plan.noRecord) != 0 {
		t.Fatalf("the plan after the drain: %v %v, %v", plan.recorded, plan.noRecord, err)
	}
	rows := memRunsWithRows(t, h.store)
	for p := 0; p < 8; p++ {
		for _, suffix := range []string{"a1", "a2", "zp"} {
			if id := fmt.Sprintf("p%02d-%s", p, suffix); rows[id] != 3 {
				t.Errorf("pinned run %s holds %d entries", id, rows[id])
			}
		}
	}
}

// A group whose loop id is padded cannot be listed by the reader, but its run
// record is a candidate: it counts as a holder and keeps the newer slots (the
// conservative side).
func TestPaddedLoopIdGroupBlocksTheNewerSlots(t *testing.T) {
	withRetireKnobs(t)
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	agent := docAgent("padded")
	memSeedLifecycle(t, h, "owner-1", "q-new", agent, types.RunCompleted, 35*day, 35*day, now)
	memSeedLifecycle(t, h, "owner-1", "q-mid", agent, types.RunCompleted, 40*day, 40*day, now)
	memSeedLifecycle(t, h, "owner-1", "q-old", agent, types.RunCompleted, 60*day, 60*day, now)
	if _, err := h.store.db.Exec(`UPDATE run_memory_entries SET loop_id = 'q-old ' WHERE loop_id = 'q-old'`); err != nil {
		t.Fatal(err)
	}
	if ids, err := h.store.SelectRunMemoryRetirements(context.Background(), now); err != nil || len(ids) != 0 {
		t.Fatalf("selected %v, %v; the padded group should block the newer slots", ids, err)
	}
}

// The late fill: pinned agents sort first, then an agent whose newest slots wait
// for older holders that sort last. The fill adds runs after the first analysis;
// every op of the result is checked, bounds 1 to 3, and the pass's size stays
// within the stated bound: the first bound's worth plus the scan cap.
func TestLateFillKeepsTheCarrySourceAndTheStatedBound(t *testing.T) {
	for _, bound := range []int{1, 2, 3} {
		t.Run(fmt.Sprint("bound", bound), func(t *testing.T) {
			withRetireKnobs(t)
			h := newTapeHarness(t)
			now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
			day := 24 * time.Hour
			runs := map[string][]string{}
			for p := 0; p < 4; p++ {
				agent := docAgent(fmt.Sprintf("lp%d", p))
				a1, a2, zp := fmt.Sprintf("a%d-1", p), fmt.Sprintf("a%d-2", p), fmt.Sprintf("a%d-zp", p)
				memSeedLifecycle(t, h, "owner-1", a1, agent, types.RunCompleted, 35*day, 35*day, now)
				memSeedLifecycle(t, h, "owner-1", a2, agent, types.RunCompleted, 40*day, 40*day, now)
				memSeedLifecycle(t, h, "owner-1", zp, agent, types.RunPassivated, 90*day, 90*day, now)
				runs[agent] = []string{a1, a2, zp}
			}
			q := docAgent("lq")
			memSeedLifecycle(t, h, "owner-1", "b-q1", q, types.RunCompleted, 35*day, 35*day, now)
			memSeedLifecycle(t, h, "owner-1", "b-q2", q, types.RunCompleted, 40*day, 40*day, now)
			memSeedLifecycle(t, h, "owner-1", "z-q3", q, types.RunCompleted, 60*day, 60*day, now)
			memSeedLifecycle(t, h, "owner-1", "z-q4", q, types.RunCompleted, 70*day, 70*day, now)
			runs[q] = []string{"b-q1", "b-q2", "z-q3", "z-q4"}
			before := sourcesWithExcludes(t, h.store, runs)
			st := applyPassesOpByOp(t, h, now, 1, func(int) int { return bound }, func(op string) {
				for k, id := range sourcesWithExcludes(t, h.store, runs) {
					if id != "" && id != before[k] {
						t.Fatalf("after %s: %s is %q, was %q", op, k, id, before[k])
					}
				}
			})
			for i, n := range st.sizes {
				if n > bound+runMemoryRetireScanFactor*bound {
					t.Errorf("pass %d named %d runs; the bound is %d + %d x %d", i, n, bound, runMemoryRetireScanFactor, bound)
				}
			}
			if rows := memRunsWithRows(t, h.store); rows["z-q4"] != 1 || rows["b-q1"] != 1 {
				t.Errorf("agent q did not drain: %v", rows)
			}
		})
	}
}
