package agentcore

import (
	"fmt"
	"reflect"
	"sync"
	"testing"
)

// Per-desk cumulative cell stats.
//
// Ways this could fail, written first:
//  1. a class is counted under the wrong desk or not at all;
//  2. retries counts cells that followed a successful cell;
//  3. runs_completed or runs_with_failures double-count a run closed twice, or
//     count a run that ran no cell;
//  4. the snapshot aliases the live counters, so a reader races the writers;
//  5. a desk name carries spaces or '=' into the JSON keys.

func TestDeskCellTelemetryStatsAggregatePerDesk(t *testing.T) {
	captureLog(t)
	rt := &Runtime{}
	if got := rt.DeskCellTelemetryStats(); got == nil || len(got) != 0 {
		t.Fatalf("stats before any cell = %v, want an empty non-nil map", got)
	}
	cell := func(run, desk string, class deskCellClass, ms int64, out, args int) {
		rt.logDeskCell(deskCellTelemetryEvent{
			runID: run, desk: desk, role: desk, class: class, ms: ms, outBytes: out, callArgsBytes: args,
		})
	}
	// research run-a: every class, four retries.
	rt.noteRunProseChars("run-a", 40)
	cell("run-a", "research", deskCellClassOK, 1, 10, 100)
	cell("run-a", "research", deskCellClassCompile, 2, 20, 200)
	cell("run-a", "research", deskCellClassRuntime, 3, 30, 300)
	cell("run-a", "research", deskCellClassTimeout, 4, 40, 400)
	cell("run-a", "research", deskCellClassPoisoned, 5, 50, 500)
	cell("run-a", "research", deskCellClassReduceRefused, 6, 60, 600)
	// research run-b: clean.
	cell("run-b", "research", deskCellClassOK, 7, 70, 700)
	// texture run-c: one compile then a good retry.
	cell("run-c", "texture", deskCellClassCompile, 8, 80, 800)
	cell("run-c", "texture", deskCellClassOK, 9, 90, 900)
	// A run that only wrote prose counts nowhere.
	rt.noteRunProseChars("run-prose", 9999)

	open := rt.DeskCellTelemetryStats()["research"]
	if open.Cells != 7 || open.RunsCompleted != 0 || open.RunsWithFailures != 0 || open.ProseChars != 0 {
		t.Fatalf("research before close = %+v", open)
	}

	for _, run := range []string{"run-a", "run-b", "run-c", "run-prose"} {
		rt.logRunCellSummary(run)
		rt.logRunCellSummary(run) // a second close counts nothing
	}

	stats := rt.DeskCellTelemetryStats()
	if len(stats) != 2 {
		t.Fatalf("desks = %v, want research and texture", stats)
	}
	wantResearch := DeskCellStats{
		Cells: 7, OK: 2, Compile: 1, Runtime: 1, Timeout: 1, Poisoned: 1, ReduceRefused: 1,
		Reasons: map[string]int64{"other": 5},
		Retries: 4, TotalMS: 28, TotalOutBytes: 280, ProseChars: 40, CallArgsBytes: 2800,
		RunsCompleted: 2, RunsWithFailures: 1,
	}
	if got := stats["research"]; !reflect.DeepEqual(got, wantResearch) {
		t.Fatalf("research = %+v, want %+v", got, wantResearch)
	}
	wantTexture := DeskCellStats{
		Cells: 2, OK: 1, Compile: 1, Reasons: map[string]int64{"other": 1},
		Retries: 1, TotalMS: 17, TotalOutBytes: 170,
		CallArgsBytes: 1700, RunsCompleted: 1, RunsWithFailures: 1,
	}
	if got := stats["texture"]; !reflect.DeepEqual(got, wantTexture) {
		t.Fatalf("texture = %+v, want %+v", got, wantTexture)
	}

	// The snapshot is a copy, including its reason map.
	stats["research"].Reasons["other"] = 999
	stats["research"] = DeskCellStats{}
	if got := rt.DeskCellTelemetryStats()["research"]; !reflect.DeepEqual(got, wantResearch) {
		t.Fatalf("editing a snapshot changed the runtime's counters: %+v", got)
	}

	cell("run-d", "bad desk=x", deskCellClassOK, 1, 1, 1)
	if _, ok := rt.DeskCellTelemetryStats()["bad_desk_x"]; !ok {
		t.Fatalf("desk name was not sanitized: %v", rt.DeskCellTelemetryStats())
	}
}

func TestDeskCellTelemetryStatsAreSafeForConcurrentUse(t *testing.T) {
	captureLog(t)
	rt := &Runtime{}
	const runs, cells = 16, 25
	var wg sync.WaitGroup
	for i := 0; i < runs; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			run := fmt.Sprintf("run-%d", i)
			desk := []string{"research", "texture"}[i%2]
			for j := 0; j < cells; j++ {
				rt.noteRunProseChars(run, 1)
				rt.logDeskCell(deskCellTelemetryEvent{runID: run, desk: desk, role: desk, class: deskCellClassCompile, ms: 1})
				_ = rt.DeskCellTelemetryStats()
			}
			var closes sync.WaitGroup
			for k := 0; k < 4; k++ {
				closes.Add(1)
				go func() {
					defer closes.Done()
					rt.logRunCellSummary(run)
					_ = rt.DeskCellTelemetryStats()
				}()
			}
			closes.Wait()
		}(i)
	}
	wg.Wait()
	for _, desk := range []string{"research", "texture"} {
		got := rt.DeskCellTelemetryStats()[desk]
		want := DeskCellStats{
			Cells: runs / 2 * cells, Compile: runs / 2 * cells, Reasons: map[string]int64{"other": runs / 2 * cells},
			Retries: runs / 2 * (cells - 1),
			TotalMS: runs / 2 * cells, ProseChars: runs / 2 * cells,
			RunsCompleted: runs / 2, RunsWithFailures: runs / 2,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s = %+v, want %+v", desk, got, want)
		}
	}
}
