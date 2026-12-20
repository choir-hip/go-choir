package agentcore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Per-cell desk_go_eval telemetry (K19 T1, design slice 1a; audit finding
// F6). One console line per cell carries its class, duration and result
// bytes, and one summary line at run close totals the run's cells, prose and
// tool-call argument bytes. Nothing here gates or changes cell execution.
// Lines carry fixed tokens and integers only: never cell source, stdout,
// stored values, prompts, secrets or Texture body text.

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
// is logged at run close.
type runCellTotals struct {
	desk          string
	role          string
	cells         int
	byClass       map[deskCellClass]int
	totalMS       int64
	totalOutBytes int64
	retries       int
	lastFailed    bool
	proseChars    int64
	callArgsBytes int64
}

var runCellMu sync.Mutex

func (rt *Runtime) runCellTotalsLocked(runID string) *runCellTotals {
	v, _ := rt.runCells.Load(runID)
	t, _ := v.(*runCellTotals)
	if t == nil {
		t = &runCellTotals{byClass: map[deskCellClass]int{}}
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
	if t.cells > 0 && t.lastFailed {
		t.retries++
	}
	t.cells++
	t.byClass[ev.class]++
	t.totalMS += ev.ms
	t.totalOutBytes += int64(ev.outBytes)
	t.callArgsBytes += int64(ev.callArgsBytes)
	t.lastFailed = ev.class != deskCellClassOK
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

// takeRunCellSummary returns the run's summary line and forgets its totals;
// ok is false when the run never completed a desk cell.
func (rt *Runtime) takeRunCellSummary(runID string) (string, bool) {
	runID = strings.TrimSpace(runID)
	if rt == nil || runID == "" {
		return "", false
	}
	runCellMu.Lock()
	v, loaded := rt.runCells.LoadAndDelete(runID)
	runCellMu.Unlock()
	t, _ := v.(*runCellTotals)
	if !loaded || t == nil || t.cells == 0 {
		return "", false
	}
	compile := t.byClass[deskCellClassCompile]
	line := fmt.Sprintf("runtime: cell summary run=%s desk=%s role=%s cells=%d ok=%d compile=%d runtime=%d timeout=%d poisoned=%d reduce_refused=%d compile_errors=%d retries=%d ms=%d out_bytes=%d prose_chars=%d call_args_bytes=%d",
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
	return line, true
}

// logRunCellSummary logs the run's summary line when the run closes.
func (rt *Runtime) logRunCellSummary(runID string) {
	if line, ok := rt.takeRunCellSummary(runID); ok {
		log.Print(line)
	}
}
