package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Per-cell desk_go_eval telemetry (K19 T1, design slice 1a).
//
// Ways this could fail, written first:
//  1. a cell of one of the six classes (ok, compile, runtime, timeout,
//     poisoned, reduce_refused) logs no line, or the wrong class;
//  2. a line has a missing design key or a negative ms / out_bytes;
//  3. the per-run summary totals do not match the per-cell lines (cells,
//     class counts, ms, out_bytes, compile_errors, retries, call_args_bytes,
//     prose_chars);
//  4. telemetry leaks the cell source, a printed Texture body, a secret or
//     an unknown-desk objective into the console line, or an identifier can
//     inject a newline or key=value pair;
//  5. retries counts cells that followed a successful cell, or misses the
//     cell after a failed one;
//  6. the summary is emitted for a run with no cells, logged twice, or not
//     cleared at close.

func TestDeskCellTelemetryClassifiesAllSixClasses(t *testing.T) {
	cases := []struct {
		name    string
		outcome deskCellOutcome
		want    deskCellClass
	}{
		{name: "ok", outcome: deskCellOutcome{}, want: deskCellClassOK},
		{
			name:    "compile",
			outcome: deskCellOutcome{resultError: "undefined: x", diagKind: yaegikernel.DiagCompile, reuse: yaegikernel.ReusePreserve},
			want:    deskCellClassCompile,
		},
		{
			name:    "import preflight is compile",
			outcome: deskCellOutcome{resultError: "import not allowed", diagKind: yaegikernel.DiagImportPreflight, reuse: yaegikernel.ReusePreserve},
			want:    deskCellClassCompile,
		},
		{
			name:    "runtime",
			outcome: deskCellOutcome{resultError: "panic: boom", diagKind: yaegikernel.DiagRuntime, reuse: yaegikernel.ReuseUnsafeToReuse},
			want:    deskCellClassRuntime,
		},
		{
			name:    "panic is runtime",
			outcome: deskCellOutcome{resultError: "panic: boom", diagKind: yaegikernel.DiagPanic, reuse: yaegikernel.ReuseUnsafeToReuse},
			want:    deskCellClassRuntime,
		},
		{
			name:    "output overflow is runtime",
			outcome: deskCellOutcome{resultError: "output exceeded limit", diagKind: yaegikernel.DiagOverflow, reuse: yaegikernel.ReuseUnsafeToReuse},
			want:    deskCellClassRuntime,
		},
		{
			name:    "timeout own bound",
			outcome: deskCellOutcome{resultError: "context deadline exceeded", evalErr: context.DeadlineExceeded, ownBoundFired: true},
			want:    deskCellClassTimeout,
		},
		{
			name:    "timeout diag",
			outcome: deskCellOutcome{resultError: "yaegi: evaluation timed out", diagKind: yaegikernel.DiagTimeout},
			want:    deskCellClassTimeout,
		},
		{
			name:    "poisoned dead worker",
			outcome: deskCellOutcome{resultError: "worker died", evalErr: errors.New("desk eval: read header: EOF"), workerDead: true},
			want:    deskCellClassPoisoned,
		},
		{
			name:    "poisoned diag worker",
			outcome: deskCellOutcome{resultError: "worker unavailable", diagKind: yaegikernel.DiagWorker},
			want:    deskCellClassPoisoned,
		},
		{
			name:    "reduce refused",
			outcome: deskCellOutcome{reduceRefused: true},
			want:    deskCellClassReduceRefused,
		},
	}
	for _, tc := range cases {
		if got := classifyDeskCell(tc.outcome); got != tc.want {
			t.Errorf("%s: class = %q, want %q", tc.name, got, tc.want)
		}
	}
	// The six class tokens are the design's exact spelling.
	wantClasses := []deskCellClass{
		deskCellClassOK, deskCellClassCompile, deskCellClassRuntime,
		deskCellClassTimeout, deskCellClassPoisoned, deskCellClassReduceRefused,
	}
	for _, want := range wantClasses {
		if want == "" {
			t.Fatalf("empty class token")
		}
	}
}

func floorTelemetryFields(t *testing.T, line string) map[string]string {
	t.Helper()
	fields := map[string]string{}
	for _, f := range strings.Fields(line) {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			continue
		}
		if _, dup := fields[k]; dup {
			t.Fatalf("duplicate key %q in line %q", k, line)
		}
		fields[k] = v
	}
	return fields
}

func nonNegativeField(t *testing.T, fields map[string]string, key, line string) int64 {
	t.Helper()
	raw, ok := fields[key]
	if !ok {
		t.Fatalf("line lacks %s=: %q", key, line)
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		t.Fatalf("%s=%q is not an integer in %q", key, raw, line)
	}
	if n < 0 {
		t.Fatalf("%s=%d is negative in %q", key, n, line)
	}
	return n
}

func telemetryLines(out, prefix string) []string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if idx := strings.Index(line, prefix); idx >= 0 {
			lines = append(lines, strings.TrimSpace(line[idx:]))
		}
	}
	return lines
}

func TestDeskCellTelemetryLinesAndSummaryTotals(t *testing.T) {
	logs := captureLog(t)
	rt := &Runtime{}
	rt.noteRunProseChars("run-1", 250)

	events := []deskCellTelemetryEvent{
		{runID: "run-1", desk: "texture", role: "texture", class: deskCellClassOK, ms: 5, outBytes: 10, callArgsBytes: 100},
		{runID: "run-1", desk: "texture", role: "texture", class: deskCellClassCompile, ms: 2, outBytes: 20, callArgsBytes: 200},
		{runID: "run-1", desk: "texture", role: "texture", class: deskCellClassRuntime, ms: 4, outBytes: 40, callArgsBytes: 400},
		{runID: "run-1", desk: "texture", role: "texture", class: deskCellClassTimeout, ms: 6, outBytes: 50, callArgsBytes: 500},
		{runID: "run-1", desk: "texture", role: "texture", class: deskCellClassPoisoned, ms: 7, outBytes: 60, callArgsBytes: 600},
		{runID: "run-1", desk: "texture", role: "texture", class: deskCellClassReduceRefused, ms: 8, outBytes: 70, callArgsBytes: 700},
	}
	var wantMS, wantOut, wantArgs int64
	for _, ev := range events {
		wantMS += ev.ms
		wantOut += int64(ev.outBytes)
		wantArgs += int64(ev.callArgsBytes)
		rt.logDeskCell(ev)
	}

	lineRe := regexp.MustCompile(`^runtime: cell run=(\S+) desk=(\S+) class=([a-z_]+) ms=([0-9]+) out_bytes=([0-9]+) role=(\S+)(?: reason=([a-z_]+))?(?: verb=(\S+))?$`)
	lines := telemetryLines(logs.String(), "runtime: cell run=")
	if len(lines) != len(events) {
		t.Fatalf("got %d per-cell lines, want %d:\n%s", len(lines), len(events), logs.String())
	}
	classes := map[deskCellClass]int{}
	for i, line := range lines {
		m := lineRe.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("line %d does not match the design format: %q", i, line)
		}
		if m[1] != "run-1" || m[2] != "texture" || m[3] != string(events[i].class) || m[6] != "texture" {
			t.Fatalf("line %d fields = %v, want class %s:", i, m, events[i].class)
		}
		if events[i].class == deskCellClassOK {
			if m[7] != "" || m[8] != "" {
				t.Fatalf("ok line %d gained reason/verb: %q", i, line)
			}
		} else if m[7] == "" {
			t.Fatalf("failed line %d lacks a reason: %q", i, line)
		}
		fields := floorTelemetryFields(t, line)
		if ms := nonNegativeField(t, fields, "ms", line); ms != events[i].ms {
			t.Fatalf("line %d ms=%d, want %d", i, ms, events[i].ms)
		}
		if ob := nonNegativeField(t, fields, "out_bytes", line); ob != int64(events[i].outBytes) {
			t.Fatalf("line %d out_bytes=%d, want %d", i, ob, events[i].outBytes)
		}
		classes[events[i].class]++
	}
	if len(classes) != 6 {
		t.Fatalf("per-cell lines covered %d classes, want 6: %v", len(classes), classes)
	}

	rt.logRunCellSummary("run-1")
	summaryLines := telemetryLines(logs.String(), "runtime: cell summary run=")
	if len(summaryLines) != 1 {
		t.Fatalf("got %d summary lines, want 1:\n%s", len(summaryLines), logs.String())
	}
	summary := summaryLines[0]
	if !strings.Contains(summary, "run=run-1 desk=texture role=texture") {
		t.Fatalf("summary lacks run/desk/role: %q", summary)
	}
	fields := floorTelemetryFields(t, summary)
	wants := map[string]int64{
		"cells":           int64(len(events)),
		"ok":              1,
		"compile":         1,
		"runtime":         1,
		"timeout":         1,
		"poisoned":        1,
		"reduce_refused":  1,
		"compile_errors":  1,
		"retries":         4, // compile->runtime, runtime->timeout, timeout->poisoned, poisoned->reduce_refused
		"ms":              wantMS,
		"out_bytes":       wantOut,
		"prose_chars":     250,
		"call_args_bytes": wantArgs,
	}
	for key, want := range wants {
		got := nonNegativeField(t, fields, key, summary)
		if got != want {
			t.Errorf("summary %s=%d, want %d in %q", key, got, want, summary)
		}
	}

	// The summary is logged once and cleared at close.
	before := logs.String()
	rt.logRunCellSummary("run-1")
	if logs.String() != before {
		t.Fatalf("summary logged a second time:\n%s", logs.String())
	}
	if _, ok := rt.takeRunCellSummary("run-1"); ok {
		t.Fatal("summary remained after close")
	}

	// A run that never ran a cell emits no summary.
	rt.noteRunProseChars("run-prose-only", 99)
	rt.logRunCellSummary("run-prose-only")
	if got := telemetryLines(logs.String(), "runtime: cell summary run=run-prose-only"); len(got) != 0 {
		t.Fatalf("summary emitted for a run with no cells: %v", got)
	}
}

func TestDeskCellTelemetryTokensCannotInjectKeysOrLines(t *testing.T) {
	line := formatDeskCellLine(deskCellTelemetryEvent{
		runID: "run-1\nphase=SECRET", desk: "texture value", role: "a=b c",
		class: deskCellClassOK, ms: 1, outBytes: 2,
	})
	if strings.ContainsAny(line, "\r\n") {
		t.Fatalf("line contains a newline: %q", line)
	}
	fields := floorTelemetryFields(t, line)
	for _, key := range []string{"run", "desk", "class", "ms", "out_bytes", "role"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("line lost key %s=%q in %q", key, line, line)
		}
	}
	if len(fields) != 6 {
		t.Fatalf("injected keys present: %v in %q", fields, line)
	}
}

func TestDeskCellTelemetryCountsProseFromRunProgress(t *testing.T) {
	logs := captureLog(t)
	rt, _ := testRuntime(t)
	rec := &types.RunRecord{RunID: "run-prose-hook", AgentID: "research:doc", OwnerID: "owner-1", ComputerID: rt.cfg.ComputerID}
	emit := rt.runEventEmitter(context.Background(), rec)
	payload, _ := json.Marshal(map[string]any{
		"response_text_chars": 37,
		"response_text":       "SECRET-PROSE-BODY",
	})
	emit(types.EventRunProgress, "tool_loop", payload)
	rt.logDeskCell(deskCellTelemetryEvent{
		runID: "run-prose-hook", desk: "research", role: "research",
		class: deskCellClassOK, ms: 1, outBytes: 2, callArgsBytes: 3,
	})
	rt.logRunCellSummary("run-prose-hook")
	summary := telemetryLines(logs.String(), "runtime: cell summary run=run-prose-hook")
	if len(summary) != 1 {
		t.Fatalf("got %d summaries, want 1:\n%s", len(summary), logs.String())
	}
	fields := floorTelemetryFields(t, summary[0])
	if got := nonNegativeField(t, fields, "prose_chars", summary[0]); got != 37 {
		t.Fatalf("prose_chars=%d, want 37 in %q", got, summary[0])
	}
	if strings.Contains(logs.String(), "SECRET-PROSE-BODY") {
		t.Fatalf("telemetry leaked model prose: %s", logs.String())
	}
}

func TestDeskCellTelemetryActualCellsAndNoSecrets(t *testing.T) {
	deskTestWorkerBin(t)
	logs := captureLog(t)
	workers := newDeskSessionWorkers()
	t.Cleanup(workers.closeAll)
	rt := &Runtime{}
	tool := newDeskGoEvalTool(rt, workers, agentprofile.Texture)
	execCtx := deskEvalExecCtx(t)
	execCtx.RunID = "run-telemetry-actual"
	execCtx.Profile = agentprofile.Texture
	execCtx.Role = agentprofile.Texture
	ctx := toolregistry.WithExecutionContext(context.Background(), execCtx)
	const secret = "SECRET-CELL-BODY-9f3a7c"
	const bodyProse = "Grid operators said the reserve margin prose never belongs in telemetry"

	call := func(source string, timeoutMS int) string {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"source": source, "timeout_ms": timeoutMS})
		out, err := tool.Func(ctx, payload)
		if err != nil {
			t.Fatalf("desk_go_eval returned error: %v", err)
		}
		return out
	}

	// ok: source and stdout carry markers the log line must not carry.
	out := call(`marker := "`+secret+`"
_ = marker
fmt.Println("`+bodyProse+`")`, 15000)
	if !strings.Contains(out, bodyProse) {
		t.Fatalf("ok cell did not print its body: %s", out)
	}
	// compile: an undefined symbol is a compile-phase rejection.
	out = call(`fmt.Println(undefinedTelemetrySymbol) // `+secret, 15000)
	if !strings.Contains(out, "undefined") {
		t.Fatalf("compile cell did not report a compile error: %s", out)
	}
	// runtime: a panic is an execution-phase failure.
	out = call(`panic("`+secret+`")`, 15000)
	if !strings.Contains(out, secret) {
		t.Fatalf("runtime cell result lost its error: %s", out)
	}
	// timeout: the cell's own bound kills the worker.
	out = call(`n := 0
for {
	n++
}
// `+secret, 400)
	if !strings.Contains(out, "timeout_ms=400") {
		t.Fatalf("timeout cell did not report its timeout: %s", out)
	}
	// poisoned: the worker is killed mid-cell; the cell reduces nothing and
	// respawns next time.
	key, _ := deskSessionKey(execCtx, 0)
	go func() {
		var pid int
		for i := 0; i < 200 && pid == 0; i++ {
			workers.mu.Lock()
			if s := workers.sessions[key]; s != nil && s.worker != nil {
				pid = s.worker.PID()
			}
			workers.mu.Unlock()
			if pid == 0 {
				time.Sleep(25 * time.Millisecond)
			}
		}
		if pid > 0 {
			time.Sleep(250 * time.Millisecond)
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}()
	out = call(`n := 0
for {
	n++
}
// `+secret, 20000)
	if !strings.Contains(out, "worker died") && !strings.Contains(out, "EOF") {
		t.Fatalf("killed cell did not report worker death: %s", out)
	}

	perCell := telemetryLines(logs.String(), "runtime: cell run=")
	if len(perCell) != 5 {
		t.Fatalf("got %d per-cell lines, want 5:\n%s", len(perCell), logs.String())
	}
	wantClasses := []deskCellClass{
		deskCellClassOK, deskCellClassCompile, deskCellClassRuntime,
		deskCellClassTimeout, deskCellClassPoisoned,
	}
	for i, line := range perCell {
		fields := floorTelemetryFields(t, line)
		if fields["run"] != execCtx.RunID || fields["desk"] != agentprofile.Texture || fields["role"] != agentprofile.Texture {
			t.Fatalf("line %d identity fields = %v", i, fields)
		}
		if fields["class"] != string(wantClasses[i]) {
			t.Fatalf("line %d class = %q, want %q: %q", i, fields["class"], wantClasses[i], line)
		}
		if nonNegativeField(t, fields, "ms", line) < 0 {
			t.Fatalf("line %d negative ms", i)
		}
		if got := nonNegativeField(t, fields, "out_bytes", line); got <= 0 {
			t.Fatalf("line %d out_bytes=%d, want > 0: %q", i, got, line)
		}
	}
	for _, line := range perCell {
		if strings.Contains(line, secret) || strings.Contains(line, bodyProse) || strings.Contains(line, "undefinedTelemetrySymbol") {
			t.Fatalf("telemetry leaked cell content: %q", line)
		}
	}

	rt.logRunCellSummary(execCtx.RunID)
	summary := telemetryLines(logs.String(), "runtime: cell summary run=")
	if len(summary) != 1 {
		t.Fatalf("got %d summaries, want 1:\n%s", len(summary), logs.String())
	}
	fields := floorTelemetryFields(t, summary[0])
	wants := map[string]int64{
		"cells": 5, "ok": 1, "compile": 1, "runtime": 1, "timeout": 1,
		"poisoned": 1, "reduce_refused": 0, "compile_errors": 1, "retries": 3,
	}
	for key, want := range wants {
		if got := nonNegativeField(t, fields, key, summary[0]); got != want {
			t.Errorf("summary %s=%d, want %d in %q", key, got, want, summary[0])
		}
	}
}

func TestDeskCellTelemetryReduceRefused(t *testing.T) {
	deskTestWorkerBin(t)
	logs := captureLog(t)
	rt, s := testRuntime(t)
	ctx := context.Background()
	owner := "owner-telemetry-reduce"
	computer := rt.cfg.ComputerID
	rec := types.RunRecord{
		RunID: "run-telemetry-reduce", AgentID: "management:" + owner, OwnerID: owner,
		ComputerID: computer, ChannelID: "chan-telemetry-reduce",
		AgentProfile: agentprofile.Management, AgentRole: agentprofile.Management,
		State: types.RunRunning,
	}
	if err := s.CreateRun(ctx, rec); err != nil {
		t.Fatalf("seed run: %v", err)
	}
	execCtx := toolregistry.ExecutionContext{
		RunID: rec.RunID, AgentID: rec.AgentID, OwnerID: owner,
		ChannelID: rec.ChannelID, ComputerID: computer,
		Profile: agentprofile.Management, Role: agentprofile.Management, RunRecord: &rec,
	}
	workers := newDeskSessionWorkers()
	t.Cleanup(workers.closeAll)
	tool := newDeskGoEvalTool(rt, workers, agentprofile.Management)
	const secret = "SECRET-OBJECTIVE-4d8e1a"
	source := `import "choir"
_, err := choir.Cast("not-a-real-desk", "` + secret + `", nil, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})
if err != nil { panic(err) }`
	payload, _ := json.Marshal(map[string]any{"source": source, "timeout_ms": 15000})
	out, err := tool.Func(toolregistry.WithExecutionContext(ctx, execCtx), payload)
	if err == nil {
		t.Fatalf("unknown-desk Cast was accepted: %s", out)
	}
	if !strings.Contains(err.Error(), "reduce:") || !strings.Contains(err.Error(), "unknown desk") {
		t.Fatalf("refusal error %q is not the reducer's unknown-desk refusal", err)
	}

	perCell := telemetryLines(logs.String(), "runtime: cell run=")
	if len(perCell) != 1 {
		t.Fatalf("got %d per-cell lines, want 1:\n%s", len(perCell), logs.String())
	}
	line := perCell[0]
	fields := floorTelemetryFields(t, line)
	if fields["run"] != rec.RunID || fields["desk"] != agentprofile.Management || fields["role"] != agentprofile.Management {
		t.Fatalf("line identity fields = %v", fields)
	}
	if fields["class"] != string(deskCellClassReduceRefused) {
		t.Fatalf("class = %q, want reduce_refused: %q", fields["class"], line)
	}
	if nonNegativeField(t, fields, "ms", line) < 0 {
		t.Fatalf("negative ms in %q", line)
	}
	if nonNegativeField(t, fields, "out_bytes", line) <= 0 {
		t.Fatalf("out_bytes must count the returned refusal: %q", line)
	}
	if strings.Contains(line, secret) {
		t.Fatalf("telemetry leaked the objective: %q", line)
	}

	rt.logRunCellSummary(rec.RunID)
	summary := telemetryLines(logs.String(), "runtime: cell summary run=")
	if len(summary) != 1 {
		t.Fatalf("got %d summaries, want 1:\n%s", len(summary), logs.String())
	}
	summaryFields := floorTelemetryFields(t, summary[0])
	wants := map[string]int64{
		"cells": 1, "ok": 0, "compile": 0, "runtime": 0, "timeout": 0,
		"poisoned": 0, "reduce_refused": 1, "compile_errors": 0, "retries": 0,
		"call_args_bytes": int64(len(payload)), "prose_chars": 0,
	}
	for key, want := range wants {
		if got := nonNegativeField(t, summaryFields, key, summary[0]); got != want {
			t.Errorf("summary %s=%d, want %d in %q", key, got, want, summary[0])
		}
	}
}
