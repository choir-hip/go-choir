package agentcore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Per-cell desk_go_eval telemetry (K19 T1, design slice 1a; audit finding
// F6). One console line per cell carries its class, duration and result
// bytes, and one summary line at run close totals the run's cells, prose and
// tool-call argument bytes. Nothing here gates or changes cell execution.
// Lines carry fixed tokens and integers only: never cell source, stdout,
// stored values, prompts, secrets or Texture body text.
//
// The console lines die with log rotation, so the same counts are also kept
// per desk since boot (DeskCellTelemetryStats, served as desk_cells on
// /api/runtime/observability) and recorded at run close as one batched
// desk.cell.summary event, under the same rule.

type deskCellClass string

const (
	deskCellClassOK            deskCellClass = "ok"
	deskCellClassCompile       deskCellClass = "compile"
	deskCellClassRuntime       deskCellClass = "runtime"
	deskCellClassTimeout       deskCellClass = "timeout"
	deskCellClassPoisoned      deskCellClass = "poisoned"
	deskCellClassReduceRefused deskCellClass = "reduce_refused"
)

// deskCellOutcome is the structural result of one desk_go_eval call: the
// worker diagnostic kind, the host's own bound, worker death, and whether the
// reducer refused the tray.
type deskCellOutcome struct {
	resultError   string
	diagKind      yaegikernel.DiagnosticKind
	reuse         yaegikernel.ReuseDisposition
	evalErr       error
	ownBoundFired bool
	workerDead    bool
	reduceRefused bool
}

// classifyDeskCell maps one call's outcome to the six design classes. The
// decision is structural (the worker's DiagnosticKind and the host's bound),
// never string matching, so a compile rejection is not mistaken for a
// runtime error and a reducer refusal is never hidden inside "ok".
func classifyDeskCell(o deskCellOutcome) deskCellClass {
	if o.reduceRefused {
		return deskCellClassReduceRefused
	}
	if o.resultError == "" && o.evalErr == nil {
		return deskCellClassOK
	}
	if o.ownBoundFired || o.diagKind == yaegikernel.DiagTimeout || errors.Is(o.evalErr, context.DeadlineExceeded) {
		return deskCellClassTimeout
	}
	switch o.diagKind {
	case yaegikernel.DiagCompile, yaegikernel.DiagImportPreflight:
		return deskCellClassCompile
	case yaegikernel.DiagRuntime, yaegikernel.DiagPanic, yaegikernel.DiagOverflow:
		return deskCellClassRuntime
	}
	if o.reuse == yaegikernel.ReusePreserve {
		// A preserving rejection with no other marker is a compile-phase
		// refusal (production compile errors name DiagCompile or
		// DiagImportPreflight).
		return deskCellClassCompile
	}
	// A dead worker, a transport error or a poisoned session with no
	// diagnostic kind: the cell failed without a classified phase.
	return deskCellClassPoisoned
}

// deskCellTelemetryEvent is one cell's log record. callArgsBytes is the
// model's raw tool-call argument size; it is accumulated for the run summary
// and not printed on the per-cell line.
type deskCellTelemetryEvent struct {
	runID         string
	desk          string
	role          string
	class         deskCellClass
	ms            int64
	outBytes      int
	callArgsBytes int
	// loop is the tool loop's own worker set, so a retry is a cell after a
	// failed one of the same loop, not of a sibling research child.
	loop *deskSessionWorkers
}

// formatDeskCellLine formats the design's per-cell line:
//
//	runtime: cell run=<id> desk=<d> class=ok|compile|runtime|timeout|poisoned|reduce_refused ms=<n> out_bytes=<n> role=<r>
//
// The design's keys come first in their exact order; role is appended so the
// design's regex prefix stays intact.
func formatDeskCellLine(ev deskCellTelemetryEvent) string {
	if ev.ms < 0 {
		ev.ms = 0
	}
	if ev.outBytes < 0 {
		ev.outBytes = 0
	}
	return fmt.Sprintf("runtime: cell run=%s desk=%s class=%s ms=%d out_bytes=%d role=%s",
		telemetryToken(ev.runID), telemetryToken(ev.desk), ev.class, ev.ms, ev.outBytes, telemetryToken(ev.role))
}

// telemetryToken makes an identifier safe for a key=value console line:
// empty becomes "-", whitespace, control characters, '=' and non-printables
// become '_', so an identifier cannot break the line or forge a key.
func telemetryToken(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "-"
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '=' || r <= ' ' || r == 0x7f || !unicode.IsPrint(r) {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// runCellTotals accumulates one run's cell telemetry until its summary line
// is logged at run close. The cells include those of its research children,
// which carry the run's id.
type runCellTotals struct {
	// desk and role name the run: its own cell pins them (rootPinned); until
	// one does, they are the first cell's.
	desk          string
	role          string
	rootPinned    bool
	cells         int
	byClass       map[deskCellClass]int
	totalMS       int64
	totalOutBytes int64
	retries       int
	lastFailed    map[deskCellLoop]bool
	proseChars    int64
	callArgsBytes int64
	// The run the summary event is filed under. record holds identity fields
	// only, copied at cell time; it is nil for a cell with no run record (a
	// choir.Research child), whose root run is read by ownerID at close.
	ownerID string
	record  *types.RunRecord
}

type deskCellLoop struct {
	desk    string
	workers *deskSessionWorkers
}

// DeskCellStats is one desk's cumulative cell telemetry since boot. Cell
// counts move under the desk that ran the cell as cells finish; prose_chars
// and the run counts move under the run's own desk when a run that ran a cell
// closes.
type DeskCellStats struct {
	Cells            int64 `json:"cells"`
	OK               int64 `json:"ok"`
	Compile          int64 `json:"compile"`
	Runtime          int64 `json:"runtime"`
	Timeout          int64 `json:"timeout"`
	Poisoned         int64 `json:"poisoned"`
	ReduceRefused    int64 `json:"reduce_refused"`
	Retries          int64 `json:"retries"`
	TotalMS          int64 `json:"total_ms"`
	TotalOutBytes    int64 `json:"total_out_bytes"`
	ProseChars       int64 `json:"prose_chars"`
	CallArgsBytes    int64 `json:"call_args_bytes"`
	RunsCompleted    int64 `json:"runs_completed"`
	RunsWithFailures int64 `json:"runs_with_failures"`
}

func (s *DeskCellStats) countClass(class deskCellClass) {
	switch class {
	case deskCellClassOK:
		s.OK++
	case deskCellClassCompile:
		s.Compile++
	case deskCellClassRuntime:
		s.Runtime++
	case deskCellClassTimeout:
		s.Timeout++
	case deskCellClassPoisoned:
		s.Poisoned++
	case deskCellClassReduceRefused:
		s.ReduceRefused++
	}
}

// runCellMu guards every run's totals and the per-desk stats. It is never
// held across I/O.
var runCellMu sync.Mutex

func (rt *Runtime) deskCellStatsLocked(desk string) *DeskCellStats {
	desk = telemetryToken(desk)
	s := rt.deskCells[desk]
	if s == nil {
		if rt.deskCells == nil {
			rt.deskCells = map[string]*DeskCellStats{}
		}
		s = &DeskCellStats{}
		rt.deskCells[desk] = s
	}
	return s
}

// DeskCellTelemetryStats returns a copy of the per-desk cell counters.
func (rt *Runtime) DeskCellTelemetryStats() map[string]DeskCellStats {
	out := map[string]DeskCellStats{}
	if rt == nil {
		return out
	}
	runCellMu.Lock()
	defer runCellMu.Unlock()
	for desk, s := range rt.deskCells {
		out[desk] = *s
	}
	return out
}

// noteRunCellIdentity records which run a cell's summary event belongs to. A
// cell with a run record is the run's own (a research child's has none), so it
// names the run's desk and role, whichever cell finishes first.
func (rt *Runtime) noteRunCellIdentity(exec toolregistry.ExecutionContext, desk, role string) {
	runID := strings.TrimSpace(exec.RunID)
	if rt == nil || runID == "" {
		return
	}
	var record *types.RunRecord
	if rec := exec.RunRecord; rec != nil {
		record = &types.RunRecord{
			RunID: rec.RunID, AgentID: rec.AgentID, ChannelID: rec.ChannelID,
			OwnerID: rec.OwnerID, TrajectoryID: trajectoryIDForRun(rec),
		}
	}
	runCellMu.Lock()
	defer runCellMu.Unlock()
	t := rt.runCellTotalsLocked(runID)
	if t.ownerID == "" {
		t.ownerID = exec.OwnerID
	}
	if t.record == nil {
		t.record = record
	}
	if record != nil && !t.rootPinned {
		t.desk, t.role, t.rootPinned = desk, role, true
	}
}

func (rt *Runtime) runCellTotalsLocked(runID string) *runCellTotals {
	v, _ := rt.runCells.Load(runID)
	t, _ := v.(*runCellTotals)
	if t == nil {
		t = &runCellTotals{byClass: map[deskCellClass]int{}, lastFailed: map[deskCellLoop]bool{}}
		rt.runCells.Store(runID, t)
	}
	return t
}

// logDeskCell emits one cell's console line and adds it to the run's totals.
func (rt *Runtime) logDeskCell(ev deskCellTelemetryEvent) {
	log.Print(formatDeskCellLine(ev))
	runID := strings.TrimSpace(ev.runID)
	if rt == nil || runID == "" {
		return
	}
	if ev.ms < 0 {
		ev.ms = 0
	}
	if ev.outBytes < 0 {
		ev.outBytes = 0
	}
	if ev.callArgsBytes < 0 {
		ev.callArgsBytes = 0
	}
	runCellMu.Lock()
	t := rt.runCellTotalsLocked(runID)
	if t.desk == "" {
		t.desk = ev.desk
	}
	if t.role == "" {
		t.role = ev.role
	}
	d := rt.deskCellStatsLocked(ev.desk)
	loop := deskCellLoop{desk: ev.desk, workers: ev.loop}
	if t.lastFailed[loop] {
		t.retries++
		d.Retries++
	}
	d.Cells++
	d.countClass(ev.class)
	d.TotalMS += ev.ms
	d.TotalOutBytes += int64(ev.outBytes)
	d.CallArgsBytes += int64(ev.callArgsBytes)
	t.cells++
	t.byClass[ev.class]++
	t.totalMS += ev.ms
	t.totalOutBytes += int64(ev.outBytes)
	t.callArgsBytes += int64(ev.callArgsBytes)
	t.lastFailed[loop] = ev.class != deskCellClassOK
	runCellMu.Unlock()
}

// noteRunProseChars adds one model response's visible prose length to the
// run's summary totals (from the tool loop's response_text_chars progress
// field; the text itself is never read or logged here).
func (rt *Runtime) noteRunProseChars(runID string, chars int) {
	runID = strings.TrimSpace(runID)
	if rt == nil || runID == "" || chars <= 0 {
		return
	}
	runCellMu.Lock()
	t := rt.runCellTotalsLocked(runID)
	t.proseChars += int64(chars)
	runCellMu.Unlock()
}

// takeRunCellTotals removes and returns a closing run's totals and counts
// the run in its desk's stats; ok is false when the run never completed a desk
// cell. A second call for the same run finds nothing.
func (rt *Runtime) takeRunCellTotals(runID string) (*runCellTotals, bool) {
	runID = strings.TrimSpace(runID)
	if rt == nil || runID == "" {
		return nil, false
	}
	runCellMu.Lock()
	defer runCellMu.Unlock()
	v, loaded := rt.runCells.LoadAndDelete(runID)
	t, _ := v.(*runCellTotals)
	if !loaded || t == nil || t.cells == 0 {
		return nil, false
	}
	d := rt.deskCellStatsLocked(t.desk)
	d.RunsCompleted++
	if t.cells > t.byClass[deskCellClassOK] {
		d.RunsWithFailures++
	}
	d.ProseChars += t.proseChars
	return t, true
}

func formatRunCellSummaryLine(runID string, t *runCellTotals) string {
	compile := t.byClass[deskCellClassCompile]
	return fmt.Sprintf("runtime: cell summary run=%s desk=%s role=%s cells=%d ok=%d compile=%d runtime=%d timeout=%d poisoned=%d reduce_refused=%d compile_errors=%d retries=%d ms=%d out_bytes=%d prose_chars=%d call_args_bytes=%d",
		telemetryToken(runID), telemetryToken(t.desk), telemetryToken(t.role),
		t.cells,
		t.byClass[deskCellClassOK],
		compile,
		t.byClass[deskCellClassRuntime],
		t.byClass[deskCellClassTimeout],
		t.byClass[deskCellClassPoisoned],
		t.byClass[deskCellClassReduceRefused],
		compile,
		t.retries,
		t.totalMS,
		t.totalOutBytes,
		t.proseChars,
		t.callArgsBytes,
	)
}

// takeRunCellSummary returns the run's summary line and forgets its totals;
// ok is false when the run never completed a desk cell.
func (rt *Runtime) takeRunCellSummary(runID string) (string, bool) {
	t, ok := rt.takeRunCellTotals(runID)
	if !ok {
		return "", false
	}
	return formatRunCellSummaryLine(strings.TrimSpace(runID), t), true
}

// recordRunCellSummary appends the run's desk.cell.summary event the way a
// desk.cell event is appended: a batched kind, queued for the telemetry
// sealer when batching is on, and never failing the close.
func (rt *Runtime) recordRunCellSummary(runID string, t *runCellTotals) {
	if t.ownerID == "" && t.record == nil {
		return
	}
	exec := toolregistry.ExecutionContext{RunID: runID, OwnerID: t.ownerID, RunRecord: t.record}
	rt.recordDeskEvent(context.Background(), exec, types.EventDeskCellSummary, map[string]any{
		"desk":            telemetryToken(t.desk),
		"role":            telemetryToken(t.role),
		"cells":           t.cells,
		"ok":              t.byClass[deskCellClassOK],
		"compile":         t.byClass[deskCellClassCompile],
		"runtime":         t.byClass[deskCellClassRuntime],
		"timeout":         t.byClass[deskCellClassTimeout],
		"poisoned":        t.byClass[deskCellClassPoisoned],
		"reduce_refused":  t.byClass[deskCellClassReduceRefused],
		"retries":         t.retries,
		"ms":              t.totalMS,
		"out_bytes":       t.totalOutBytes,
		"prose_chars":     t.proseChars,
		"call_args_bytes": t.callArgsBytes,
	})
}

// logRunCellSummary logs and records the run's summary when the run closes.
func (rt *Runtime) logRunCellSummary(runID string) {
	runID = strings.TrimSpace(runID)
	t, ok := rt.takeRunCellTotals(runID)
	if !ok {
		return
	}
	log.Print(formatRunCellSummaryLine(runID, t))
	rt.recordRunCellSummary(runID, t)
}
