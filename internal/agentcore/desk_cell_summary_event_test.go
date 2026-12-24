package agentcore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Durable desk-cell summary and per-desk observability.
//
// Ways this could fail, written first:
//  1. the class counts a run ended with exist only in the console, so a
//     compile or reduce_refused failure vanishes on log rotation;
//  2. the summary event is acknowledged rather than batched, so every run
//     close forces a synchronous tape write and a barrier, or it enters the
//     queue and trips telemetry_class_violation;
//  3. the event carries cell source, stdout, an objective or other text;
//  4. closing a run twice writes two events;
//  5. the event lacks the run's owner, agent or trajectory, so no reader
//     finds it;
//  6. /api/runtime/observability omits desk_cells or changes its shape.

const deskCellSummaryKind = types.EventKind("desk.cell.summary")

// runDeskCellsToClose drives three real desk_go_eval cells (ok, compile,
// reducer refusal) on one tape-bound run with batching on, then terminalizes
// the run through the store, which fires the runtime's terminal observer.
func runDeskCellsToClose(t *testing.T, computerID string, secrets []string) (*Runtime, types.RunRecord) {
	t.Helper()
	deskTestWorkerBin(t)
	rt := telemetryRuntime(t, computerID)
	if err := rt.store.ConfigureTelemetryBatching(store.TelemetryBatchConfig{Enabled: true, Window: 2 * time.Second}); err != nil {
		t.Fatal(err)
	}
	// The bare tape-bound runtime skips New, so wire the cell half of New's
	// terminal observer.
	rt.store.SetRunTerminalObserver(rt.logRunCellSummary)
	ctx := context.Background()
	const owner = "owner-telemetry"
	rec := types.RunRecord{
		RunID: "run-cell-summary", AgentID: "management:" + owner, OwnerID: owner,
		ComputerID: computerID, ChannelID: "chan-cell-summary",
		AgentProfile: agentprofile.Management, AgentRole: agentprofile.Management,
		State: types.RunRunning,
	}
	if err := rt.store.CreateRun(ctx, rec); err != nil {
		t.Fatalf("seed run: %v", err)
	}
	execCtx := toolregistry.ExecutionContext{
		RunID: rec.RunID, AgentID: rec.AgentID, OwnerID: owner,
		ChannelID: rec.ChannelID, ComputerID: computerID,
		Profile: agentprofile.Management, Role: agentprofile.Management, RunRecord: &rec,
		WorkingDir: t.TempDir(),
	}
	workers := newDeskSessionWorkers()
	t.Cleanup(workers.closeAll)
	tool := newDeskGoEvalTool(rt, workers, agentprofile.Management)
	call := func(source string) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"source": source, "timeout_ms": 15000})
		// The reducer refusal is returned as an error; the classes are read
		// from the telemetry, not from here.
		_, _ = tool.Func(toolregistry.WithExecutionContext(ctx, execCtx), payload)
	}
	call(`import "fmt"
marker := "` + secrets[0] + `"
fmt.Println(marker)`)
	call(`import "fmt"
fmt.Println(undefinedSummarySymbol) // ` + secrets[1])
	call(`import "choir"
_, err := choir.Cast("not-a-real-desk", "` + secrets[2] + `", nil, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})
if err != nil { panic(err) }`)
	call(`choir.Precommit(map[string]any{"question": "", "p": 0.5, "resolver": "research"})`)
	return rt, rec
}

func deskCellSummaryEvents(t *testing.T, rt *Runtime, runID string) []types.EventRecord {
	t.Helper()
	events, err := rt.store.ListEvents(context.Background(), runID, 1000)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	var out []types.EventRecord
	for _, ev := range events {
		if ev.Kind == deskCellSummaryKind {
			out = append(out, ev)
		}
	}
	return out
}

func TestDeskCellSummaryEventIsDurableBatchedTelemetry(t *testing.T) {
	secrets := []string{"SECRET-SUMMARY-OK-77aa", "SECRET-SUMMARY-COMPILE-88bb", "SECRET-SUMMARY-REFUSED-99cc"}
	rt, rec := runDeskCellsToClose(t, "computer-cell-summary", secrets)
	ctx := context.Background()

	before := rt.store.TelemetryStats()
	rec.State = types.RunFailed
	if err := rt.store.UpdateRun(ctx, rec); err != nil {
		t.Fatalf("close run: %v", err)
	}
	after := rt.store.TelemetryStats()

	if !deskCellSummaryKind.Batchable() {
		t.Errorf("%s is not classified batchable telemetry", deskCellSummaryKind)
	}
	if got := after.EventsAppendedByKind[string(deskCellSummaryKind)]; got != 1 {
		t.Fatalf("run close appended %d %s events, want 1", got, deskCellSummaryKind)
	}
	if got := after.EventsAppendedAcknowledged - before.EventsAppendedAcknowledged; got != 0 {
		t.Errorf("run close made %d acknowledged event appends, want 0", got)
	}
	if got := after.Batching.RecordsEnqueued - before.Batching.RecordsEnqueued; got != 1 {
		t.Errorf("run close queued %d telemetry records, want 1", got)
	}

	events := deskCellSummaryEvents(t, rt, rec.RunID)
	if len(events) != 1 {
		t.Fatalf("got %d summary events, want 1", len(events))
	}
	ev := events[0]
	if ev.OwnerID != rec.OwnerID || ev.AgentID != rec.AgentID || ev.ChannelID != rec.ChannelID || ev.RunID != rec.RunID {
		t.Fatalf("summary event identity = %+v, want the run's", ev)
	}
	if len(ev.Payload) > 512 {
		t.Errorf("summary payload is %d bytes, want a compact one: %s", len(ev.Payload), ev.Payload)
	}
	for _, leak := range append(secrets, "undefinedSummarySymbol", "not-a-real-desk", "choir.Cast", "Println") {
		if strings.Contains(string(ev.Payload), leak) {
			t.Fatalf("summary payload leaked %q: %s", leak, ev.Payload)
		}
	}
	var payload map[string]any
	if err := json.Unmarshal(ev.Payload, &payload); err != nil {
		t.Fatalf("payload: %v: %s", err, ev.Payload)
	}
	wantKeys := []string{"call_args_bytes", "cells", "compile", "desk", "ms", "ok", "out_bytes", "poisoned", "prose_chars", "reasons", "reduce_refused", "retries", "role", "runtime", "timeout"}
	var keys []string
	for k := range payload {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != strings.Join(wantKeys, ",") {
		t.Fatalf("payload keys = %v, want %v", keys, wantKeys)
	}
	if payload["desk"] != agentprofile.Management || payload["role"] != agentprofile.Management {
		t.Fatalf("payload desk/role = %v/%v", payload["desk"], payload["role"])
	}
	// Every other field is an integer except the fixed reason counters.
	for k, v := range payload {
		if k == "desk" || k == "role" || k == "reasons" {
			continue
		}
		n, ok := v.(float64)
		if !ok || n < 0 || n != float64(int64(n)) {
			t.Fatalf("payload %s = %v, want a non-negative integer", k, v)
		}
	}
	reasons, ok := payload["reasons"].(map[string]any)
	if !ok || len(reasons) != 3 || reasons["undefined_name"] != float64(1) || reasons["address_not_allowed"] != float64(1) || reasons["request_fields"] != float64(1) {
		t.Fatalf("payload reasons = %v, want one undefined_name, one address_not_allowed and one request_fields", payload["reasons"])
	}
	for key, want := range map[string]float64{
		"cells": 4, "ok": 1, "compile": 1, "runtime": 0, "timeout": 0,
		"poisoned": 0, "reduce_refused": 2, "retries": 2, "prose_chars": 0,
	} {
		if payload[key] != want {
			t.Errorf("payload %s = %v, want %v", key, payload[key], want)
		}
	}

	// A second close writes nothing more.
	rt.logRunCellSummary(rec.RunID)
	if err := rt.store.UpdateRun(ctx, rec); err != nil {
		t.Fatalf("close run again: %v", err)
	}
	if got := len(deskCellSummaryEvents(t, rt, rec.RunID)); got != 1 {
		t.Fatalf("after a second close there are %d summary events, want 1", got)
	}
	if err := rt.store.DrainTelemetry(ctx); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if got := rt.store.TelemetryStats().Batching.ClassViolations; got != 0 {
		t.Fatalf("telemetry_class_violation = %d, want 0", got)
	}
}

func TestObservabilityServesDeskCells(t *testing.T) {
	secrets := []string{"SECRET-OBS-OK-11dd", "SECRET-OBS-COMPILE-22ee", "SECRET-OBS-REFUSED-33ff"}
	rt, rec := runDeskCellsToClose(t, "computer-cell-observability", secrets)
	rec.State = types.RunFailed
	if err := rt.store.UpdateRun(context.Background(), rec); err != nil {
		t.Fatalf("close run: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/runtime/observability", nil)
	req.Header.Set("X-Authenticated-User", "owner-telemetry")
	resp := httptest.NewRecorder()
	(&APIHandler{rt: rt}).HandleGuestObservability(resp, req)
	var obs struct {
		DeskCells map[string]map[string]any `json:"desk_cells"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &obs); err != nil {
		t.Fatalf("observability = %d %v %s", resp.Code, err, resp.Body.String())
	}
	got, ok := obs.DeskCells[agentprofile.Management]
	if !ok {
		t.Fatalf("desk_cells lacks %s: %s", agentprofile.Management, resp.Body.String())
	}
	wantKeys := []string{"call_args_bytes", "cells", "compile", "ok", "poisoned", "prose_chars", "reasons", "reduce_refused", "retries", "runs_completed", "runs_with_failures", "runtime", "timeout", "total_ms", "total_out_bytes"}
	var keys []string
	for k := range got {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != strings.Join(wantKeys, ",") {
		t.Fatalf("desk_cells keys = %v, want %v", keys, wantKeys)
	}
	for key, want := range map[string]float64{
		"cells": 4, "ok": 1, "compile": 1, "reduce_refused": 2, "retries": 2,
		"runs_completed": 1, "runs_with_failures": 1,
	} {
		if got[key] != want {
			t.Errorf("desk_cells[%s] = %v, want %v", key, got[key], want)
		}
	}
	reasons, ok := got["reasons"].(map[string]any)
	if !ok || reasons["undefined_name"] != float64(1) || reasons["address_not_allowed"] != float64(1) || reasons["request_fields"] != float64(1) {
		t.Errorf("desk_cells reasons = %v, want undefined_name=1, address_not_allowed=1 and request_fields=1", got["reasons"])
	}
	for _, leak := range secrets {
		if strings.Contains(resp.Body.String(), leak) {
			t.Fatalf("observability leaked cell content %q", leak)
		}
	}
}

// A choir.Research child's cells carry the parent's run id and no run record,
// and are logged before the parent's cell returns. Ways this could fail,
// written first:
//  1. the child that logs first names the run's desk and role;
//  2. the run count, its failure count or its prose move to the child's desk;
//  3. a child's cell is counted under the parent's desk, or the reverse;
//  4. a child's failure makes the parent's first cell a retry.
func TestDeskCellChildLoggingFirstDoesNotTakeTheRunsDesk(t *testing.T) {
	deskTestWorkerBin(t)
	logs := captureLog(t)
	rt, s := testRuntime(t)
	ctx := context.Background()
	const owner = "owner-cell-child"
	research := deskmanifest.ResearcherName()
	rec := types.RunRecord{
		RunID: "run-cell-child", AgentID: research + ":" + owner, OwnerID: owner,
		ComputerID: rt.cfg.ComputerID, ChannelID: "chan-cell-child",
		AgentProfile: research, AgentRole: research, State: types.RunRunning,
	}
	if err := s.CreateRun(ctx, rec); err != nil {
		t.Fatalf("seed run: %v", err)
	}
	parent := toolregistry.ExecutionContext{
		RunID: rec.RunID, AgentID: rec.AgentID, OwnerID: owner,
		ChannelID: rec.ChannelID, ComputerID: rec.ComputerID,
		Profile: research, Role: research, RunRecord: &rec, WorkingDir: t.TempDir(),
	}
	// As runResearchChildWork builds it.
	child := parent
	child.RunRecord = nil
	child.ChannelID = ""
	child.Role = researchWebRole

	cell := func(execCtx toolregistry.ExecutionContext, workers *deskSessionWorkers, desk, source string) {
		t.Helper()
		t.Cleanup(workers.closeAll)
		payload, _ := json.Marshal(map[string]any{"source": source, "timeout_ms": 15000})
		if _, err := newDeskGoEvalTool(rt, workers, desk).Func(toolregistry.WithExecutionContext(ctx, execCtx), payload); err != nil {
			t.Fatalf("%s cell: %v", desk, err)
		}
	}
	cell(child, newResearchChildDeskWorkers(researchWebRole, "child-1"), researchWebRole, `import "fmt"
fmt.Println(undefinedChildSymbol)`)
	cell(parent, newDeskSessionWorkers(), research, `import "fmt"
fmt.Println("parent")`)
	rt.noteRunProseChars(rec.RunID, 31)

	rec.State = types.RunFailed
	if err := s.UpdateRun(ctx, rec); err != nil {
		t.Fatalf("close run: %v", err)
	}

	stats := rt.DeskCellTelemetryStats()
	got := stats[research]
	got.TotalMS, got.TotalOutBytes, got.CallArgsBytes = 0, 0, 0
	if want := (DeskCellStats{Cells: 1, OK: 1, ProseChars: 31, RunsCompleted: 1, RunsWithFailures: 1}); !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %+v, want %+v", research, got, want)
	}
	got = stats[researchWebRole]
	got.TotalMS, got.TotalOutBytes, got.CallArgsBytes = 0, 0, 0
	if want := (DeskCellStats{Cells: 1, Compile: 1, Reasons: map[string]int64{"undefined_name": 1}}); !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %+v, want %+v", researchWebRole, got, want)
	}

	summary := telemetryLines(logs.String(), "runtime: cell summary run="+rec.RunID)
	if len(summary) != 1 || !strings.Contains(summary[0], "desk="+research+" role="+research+" cells=2 ") {
		t.Errorf("summary lines = %v, want one for desk and role %s with 2 cells", summary, research)
	}
	events := deskCellSummaryEvents(t, rt, rec.RunID)
	if len(events) != 1 {
		t.Fatalf("got %d summary events, want 1", len(events))
	}
	var payload map[string]any
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if payload["desk"] != research || payload["role"] != research {
		t.Errorf("event desk/role = %v/%v, want %s", payload["desk"], payload["role"], research)
	}
}

// New wires the run's close to the summary: no hand-wired observer here.
func TestDeskCellSummaryIsWrittenByNewsTerminalObserver(t *testing.T) {
	captureLog(t)
	rt, s := testRuntime(t)
	ctx := context.Background()
	const owner = "owner-cell-new"
	rec := types.RunRecord{
		RunID: "run-cell-new", AgentID: "management:" + owner, OwnerID: owner,
		ComputerID: rt.cfg.ComputerID, ChannelID: "chan-cell-new",
		AgentProfile: agentprofile.Management, AgentRole: agentprofile.Management,
		State: types.RunRunning,
	}
	if err := s.CreateRun(ctx, rec); err != nil {
		t.Fatalf("seed run: %v", err)
	}
	rt.noteRunCellIdentity(toolregistry.ExecutionContext{RunID: rec.RunID, OwnerID: owner, Role: agentprofile.Management, RunRecord: &rec}, agentprofile.Management, agentprofile.Management)
	rt.logDeskCell(deskCellTelemetryEvent{
		runID: rec.RunID, desk: agentprofile.Management, role: agentprofile.Management, class: deskCellClassOK,
	})
	rec.State = types.RunFailed
	if err := s.UpdateRun(ctx, rec); err != nil {
		t.Fatalf("close run: %v", err)
	}
	if got := len(deskCellSummaryEvents(t, rt, rec.RunID)); got != 1 {
		t.Fatalf("got %d summary events, want 1", got)
	}
	if got := rt.DeskCellTelemetryStats()[agentprofile.Management].RunsCompleted; got != 1 {
		t.Fatalf("runs_completed = %d, want 1", got)
	}
}
