package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/store"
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

// deskCellReason is the fixed reason code a failed cell carries: on its
// console line, in the per-desk counters and in its run's desk.cell.summary
// event. Only these fixed tokens, and a verb validated against the desk's
// surface table, leave the process; the cell's error text never does.
type deskCellReason string

const (
	deskCellReasonUndefinedName      deskCellReason = "undefined_name"
	deskCellReasonUnknownVerb        deskCellReason = "unknown_verb"
	deskCellReasonWrongArgCount      deskCellReason = "wrong_arg_count"
	deskCellReasonWrongType          deskCellReason = "wrong_type"
	deskCellReasonWrongResultCount   deskCellReason = "wrong_result_count"
	deskCellReasonImportRefused      deskCellReason = "import_refused"
	deskCellReasonSyntaxError        deskCellReason = "syntax_error"
	deskCellReasonUnterminatedString deskCellReason = "unterminated_string"
	deskCellReasonRedeclared         deskCellReason = "redeclared"
	deskCellReasonDefinitionLoop     deskCellReason = "definition_loop"
	deskCellReasonCompilePanic       deskCellReason = "compile_panic"
	deskCellReasonPanic              deskCellReason = "panic"
	deskCellReasonTimeout            deskCellReason = "timeout"
	deskCellReasonWorkerDead         deskCellReason = "worker_dead"
	deskCellReasonQuoteNotFound      deskCellReason = "quote_not_found"
	deskCellReasonDisclosureRefused  deskCellReason = "disclosure_refused"
	deskCellReasonStaleBase          deskCellReason = "stale_base"
	deskCellReasonChangesNothing     deskCellReason = "changes_nothing"
	deskCellReasonAddressNotAllowed  deskCellReason = "address_not_allowed"
	deskCellReasonFedRecordsUnread   deskCellReason = "fed_records_unread"
	deskCellReasonTurnShape          deskCellReason = "turn_shape"
	deskCellReasonCitationUnresolved deskCellReason = "citation_unresolved"
	deskCellReasonWriteScript        deskCellReason = "write_script"
	deskCellReasonRequestFields      deskCellReason = "request_fields"
	deskCellReasonRunNotWritable     deskCellReason = "run_not_writable"
	deskCellReasonStoryLimits        deskCellReason = "story_limits"
	deskCellReasonRequestOpen        deskCellReason = "request_open"
	deskCellReasonDoneRefused        deskCellReason = "done_refused"
	deskCellReasonOther              deskCellReason = "other"
)

// deskCellReasons lists every fixed reason code. The tests require each one
// to be reached by a real failing cell or refusal, not only a crafted string.
var deskCellReasons = []deskCellReason{
	deskCellReasonUndefinedName, deskCellReasonUnknownVerb, deskCellReasonWrongArgCount,
	deskCellReasonWrongType, deskCellReasonWrongResultCount, deskCellReasonImportRefused,
	deskCellReasonSyntaxError, deskCellReasonUnterminatedString, deskCellReasonRedeclared,
	deskCellReasonDefinitionLoop, deskCellReasonCompilePanic,
	deskCellReasonPanic, deskCellReasonTimeout, deskCellReasonWorkerDead,
	deskCellReasonQuoteNotFound, deskCellReasonDisclosureRefused, deskCellReasonStaleBase,
	deskCellReasonChangesNothing, deskCellReasonAddressNotAllowed,
	deskCellReasonFedRecordsUnread, deskCellReasonTurnShape, deskCellReasonCitationUnresolved,
	deskCellReasonWriteScript, deskCellReasonRequestFields, deskCellReasonRunNotWritable,
	deskCellReasonStoryLimits, deskCellReasonRequestOpen, deskCellReasonDoneRefused,
	deskCellReasonOther,
}

// Fixed detail tables for a failed cell's console line. Only these tokens
// leave the process; any type, count or panic text is mapped into one of them
// and the message itself is never copied. The one other token is sig, hashes of
// a refusal that no code matches (deskCellSig).
var deskCellTypeTokens = []string{
	"string", "strings", "int", "float", "bool", "map", "map_string_any",
	"slice_any", "error", "nil", "func", "record", "records", "choir_type", "other",
}

var deskCellPanicCauses = []string{
	"index_out_of_range", "nil_map", "nil_pointer", "type_assertion", "other",
}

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

// deskCellFirstLine returns the first line of an error message: the compact
// classification reads only the kernel's or reducer's own first line, never
// the source line or hint appended beneath it.
func deskCellFirstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func deskCellOutcomeMessage(o deskCellOutcome) string {
	msg := o.resultError
	if msg == "" && o.evalErr != nil {
		msg = o.evalErr.Error()
	}
	return deskCellFirstLine(msg)
}

func containsAnyString(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

var (
	choirNoSymbolRE     = regexp.MustCompile(`package choir "choir" has no symbol ([A-Za-z_]\w*)`)
	choirVerbSelectorRE = regexp.MustCompile(`undefined selector:? choir\.([A-Za-z_]\w*)`)
	choirVerbCallRE     = regexp.MustCompile(`(?:in call to|in argument to|for|to|but) choir\.([A-Za-z_]\w*)`)
	choirVerbRefusedRE  = regexp.MustCompile(`choir\.([A-Za-z_]\w*) refused`)
	choirUnknownRE      = regexp.MustCompile(`(?:undefined selector:?|undefined:)\s+choir\b|package choir "choir" has no symbol`)
)

// classifyDeskCellReason maps one failed cell to its fixed reason code. It is
// structural first (the kernel's diagnostic kind, the host's bound and the
// reducer stage) and only reads the interpreter's message where the kernel
// carries no finer kind; an unmatched message is "other". The console, the
// counters and the summary event carry only these fixed tokens.
func classifyDeskCellReason(o deskCellOutcome, class deskCellClass) deskCellReason {
	switch class {
	case deskCellClassOK:
		return ""
	case deskCellClassTimeout:
		return deskCellReasonTimeout
	case deskCellClassPoisoned:
		return deskCellReasonWorkerDead
	case deskCellClassReduceRefused:
		if errors.Is(o.evalErr, store.ErrStaleDocumentHead) || errors.Is(o.evalErr, store.ErrConcurrentStateChange) {
			return deskCellReasonStaleBase
		}
		return classifyReduceRefusal(deskCellFirstLine(o.resultError))
	}
	if o.ownBoundFired || o.diagKind == yaegikernel.DiagTimeout || errors.Is(o.evalErr, context.DeadlineExceeded) {
		return deskCellReasonTimeout
	}
	msg := deskCellOutcomeMessage(o)
	switch o.diagKind {
	case yaegikernel.DiagImportPreflight:
		return classifyImportRefusal(msg)
	case yaegikernel.DiagCompile:
		return classifyCompileError(msg)
	case yaegikernel.DiagPanic:
		return deskCellReasonPanic
	case yaegikernel.DiagRuntime, yaegikernel.DiagOverflow:
		return deskCellReasonOther
	case yaegikernel.DiagWorker:
		return deskCellReasonWorkerDead
	}
	if class == deskCellClassCompile {
		return classifyCompileError(msg)
	}
	if class == deskCellClassRuntime {
		return deskCellReasonOther
	}
	return deskCellReasonOther
}

func classifyImportRefusal(msg string) deskCellReason {
	m := strings.ToLower(deskCellFirstLine(msg))
	if strings.Contains(m, "refused:") && strings.Contains(m, "import ") {
		return deskCellReasonImportRefused
	}
	if r := classifyCompileError(m); r != deskCellReasonOther {
		return r
	}
	return deskCellReasonImportRefused
}

func classifyCompileError(msg string) deskCellReason {
	raw := deskCellFirstLine(msg)
	m := strings.ToLower(raw)
	if choirUnknownRE.MatchString(raw) {
		return deskCellReasonUnknownVerb
	}
	// The interpreter's own failures, not Go's: it reports a top-level
	// definition it cannot resolve (often from an undefined name) as a loop,
	// and panics on others. The message says nothing finer.
	if strings.Contains(m, "constant definition loop") {
		return deskCellReasonDefinitionLoop
	}
	if strings.Contains(m, "compile panic") {
		return deskCellReasonCompilePanic
	}
	if strings.Contains(m, "literal not terminated") && containsAnyString(m, "string", "rune") {
		return deskCellReasonUnterminatedString
	}
	if containsAnyString(m, "redeclared in this block", "redeclared as imported package name",
		"no new variables on left side of :=", "repeated on left side of :=") {
		return deskCellReasonRedeclared
	}
	if containsAnyString(m, "not enough arguments", "too many arguments", "missing argument in conversion") {
		return deskCellReasonWrongArgCount
	}
	if strings.Contains(m, "assignment mismatch:") {
		return deskCellReasonWrongResultCount
	}
	if containsAnyString(m, "cannot convert", "cannot use", "mismatched types", "does not implement",
		"is not a type", "invalid operation: operator", "invalid argument type", "invalid types ",
		"cannot assign to", "cannot slice type", "cannot use type",
		"use of untyped nil", "invalid argument for") {
		return deskCellReasonWrongType
	}
	if containsAnyString(m, "undefined:", "undefined selector", "undefined method", "undefined type",
		"undefined array size", "undefined field", "unknown field", "type not found", "has no symbol") {
		return deskCellReasonUndefinedName
	}
	if containsAnyString(m, "expected ", "illegal character", "invalid character", "syntax error",
		"comment not terminated", "missing ','", "missing ')'", "missing ']'", "missing '}'",
		"missing ';'", "missing function body", "missing key in map literal", "unexpected ",
		"illegal rune literal", "invalid digit") {
		return deskCellReasonSyntaxError
	}
	return deskCellReasonOther
}

var (
	deskCellPositionRE   = regexp.MustCompile(`^(?:[^:\s]*\.go:)?\d+:\d+:\s*`)
	deskCellIntLiteralRE = regexp.MustCompile(`^[+-]?(?:0[xX][0-9a-fA-F]+|[0-9]+)$`)
	deskCellIntTypeRE    = regexp.MustCompile(`^(?:u?int(?:8|16|32|64)?|uintptr|byte|rune|untyped (?:int|rune|byte))$`)
	deskCellFloatTypeRE  = regexp.MustCompile(`^(?:float(?:32|64)|complex(?:64|128)|untyped (?:float|complex))$`)
	deskCellMismatchRE   = regexp.MustCompile(`^assignment mismatch: ([0-9]) variables? but .* returns ([0-9]) values?$`)
	deskCellTypeRules    = []struct {
		re        *regexp.Regexp
		got, want func(string) string
	}{
		{regexp.MustCompile(`^cannot convert expression of type (.+) to type (.+)$`), deskCellTypeToken, deskCellTypeToken},
		{regexp.MustCompile(`^cannot convert (.+) to (.+)$`), deskCellValueTypeToken, deskCellTypeToken},
		{regexp.MustCompile(`^cannot use type (.+) as type (.+?)(?: in .*)?$`), deskCellTypeToken, deskCellTypeToken},
		{regexp.MustCompile(`^cannot use .* \(type (.+?)\) as type (.+?)(?: in .*)?$`), deskCellTypeToken, deskCellTypeToken},
		{regexp.MustCompile(`^cannot use (.+) as type (.+?)(?: in .*)?$`), deskCellValueTypeToken, deskCellTypeToken},
		{regexp.MustCompile(`^invalid operation: mismatched types (.+) and (.+)$`), deskCellTypeToken, deskCellTypeToken},
		{regexp.MustCompile(`^invalid argument type (.+) for .+$`), deskCellTypeToken, nil},
		{regexp.MustCompile(`^invalid operation: operator .+ not defined on (.+)$`), deskCellTypeToken, nil},
	}
	deskCellOneCallRE = regexp.MustCompile(`^\s*(?:(?:var\s+)?[\w, ]+(?:\[\])?[\w.]*\s*:?=\s*)?choir\.([A-Za-z_]\w*)\(`)
)

func deskCellWithoutPosition(s string) string {
	return strings.TrimSpace(deskCellPositionRE.ReplaceAllString(s, ""))
}

var deskCellTypeAliases = map[string]string{
	"nil": "nil", "untyped nil": "nil", "string": "string", "untyped string": "string",
	"[]string": "strings", "bool": "bool", "untyped bool": "bool", "error": "error",
	"map[string]any": "map_string_any", "map[string]interface {}": "map_string_any",
	"map[string]interface{}": "map_string_any", "[]any": "slice_any",
	"[]interface {}": "slice_any", "[]interface{}": "slice_any",
	// A return mismatch prints the interpreter's own names.
	"stringt": "string", "intt": "int", "boolt": "bool", "errort": "error", "float64t": "float",
}

func deskCellKnownTypeToken(raw string) string {
	s := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "type ")))
	if tok, ok := deskCellTypeAliases[s]; ok {
		return tok
	}
	switch {
	case deskCellIntTypeRE.MatchString(s):
		return "int"
	case deskCellFloatTypeRE.MatchString(s):
		return "float"
	case strings.HasPrefix(s, "map["):
		return "map"
	case strings.HasPrefix(s, "func(") || strings.HasPrefix(s, "func "):
		return "func"
	case strings.HasPrefix(s, "[]") && strings.HasSuffix(s, "record"):
		return "records"
	case strings.HasPrefix(s, "["):
		return "other"
	case strings.Contains(s, "record"):
		return "record"
	}
	for _, p := range []string{"yaegikernel.", "types.", "texturewrite.", "texturedoc.", "store.", "agentprofile.", "choir."} {
		if strings.HasPrefix(s, p) {
			return "choir_type"
		}
	}
	return ""
}

func deskCellTypeToken(raw string) string {
	if tok := deskCellKnownTypeToken(raw); tok != "" {
		return tok
	}
	return "other"
}

func deskCellValueTypeToken(raw string) string {
	s := strings.TrimSpace(raw)
	if tok := deskCellKnownTypeToken(s); tok != "" {
		return tok
	}
	switch {
	case strings.HasPrefix(s, `"`) || strings.HasPrefix(s, "`") || strings.HasPrefix(s, "“"):
		return "string"
	case strings.HasPrefix(s, "'") || deskCellIntLiteralRE.MatchString(s):
		return "int"
	}
	return ""
}

func deskCellTypeFields(msg string) (got, want string) {
	s := deskCellWithoutPosition(deskCellFirstLine(msg))
	if strings.HasPrefix(strings.ToLower(s), "use of untyped nil") {
		return "nil", ""
	}
	for _, r := range deskCellTypeRules {
		m := r.re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		if r.got != nil {
			got = r.got(m[1])
		}
		if r.want != nil && len(m) > 2 {
			want = r.want(m[2])
		}
		return got, want
	}
	return "", ""
}

func deskCellResultCountFields(msg string) (string, string) {
	s := deskCellWithoutPosition(deskCellFirstLine(msg))
	if m := deskCellMismatchRE.FindStringSubmatch(s); m != nil {
		return m[2], m[1]
	}
	return "", ""
}

func deskCellPanicCause(msg string) string {
	m := strings.ToLower(deskCellFirstLine(msg))
	switch {
	case strings.Contains(m, "index out of range") || strings.Contains(m, "slice bounds out of range"):
		return "index_out_of_range"
	case strings.Contains(m, "nil map"):
		return "nil_map"
	case strings.Contains(m, "nil pointer") || strings.Contains(m, "invalid memory address") || strings.Contains(m, "zero value"):
		return "nil_pointer"
	case strings.Contains(m, "interface conversion") || strings.Contains(m, "type assertion"):
		return "type_assertion"
	}
	return "other"
}

// refusalAfter returns what follows a refusal's fixed opening.
func refusalAfter(m, opening string) (string, bool) {
	_, rest, ok := strings.Cut(m, opening)
	return rest, ok
}

// classifyReduceRefusal reads a refusal by its fixed opening where it has one:
// what follows may quote the story, whose words must not pick the code.
func classifyReduceRefusal(msg string) deskCellReason {
	m := strings.ToLower(deskCellFirstLine(msg))
	if m == "" {
		return deskCellReasonOther
	}
	if _, ok := refusalAfter(m, "choir: turn refused: the owner's request is still open"); ok {
		return deskCellReasonRequestOpen
	}
	if _, ok := refusalAfter(m, "choir: done refused: "); ok {
		return deskCellReasonDoneRefused
	}
	script := false
	if why, ok := refusalAfter(m, "choir.write refused, nothing committed: "); ok {
		switch {
		case strings.HasPrefix(why, "line "):
			script = true
		case strings.HasPrefix(why, "the write changes nothing"):
			return deskCellReasonChangesNothing
		case strings.HasPrefix(why, "the text carries an unresolved citation token"), strings.HasPrefix(why, "the document would have no text"):
			return deskCellReasonWriteScript
		case strings.HasPrefix(why, "a paragraph runs on for "), strings.HasPrefix(why, "it adds "), strings.HasPrefix(why, "the story is already "):
			return deskCellReasonStoryLimits
		default:
			return deskCellReasonOther
		}
	}
	if strings.Contains(m, "was not found in the capture") ||
		(strings.Contains(m, "quote") && containsAnyString(m, "not found", "needs the quoted", "quotes one block", "quote the source")) {
		return deskCellReasonQuoteNotFound
	}
	if containsAnyString(m, "disclosure refused", "act gated") {
		return deskCellReasonDisclosureRefused
	}
	if containsAnyString(m, "changes nothing", "changed nothing", "changed no /workspace/platform source") {
		return deskCellReasonChangesNothing
	}
	if containsAnyString(m, "changed since your frame", "stale document head", "base_moved", "booted_base_moved", "stack_base_moved", "stale base", "stale head", "changed while this turn committed", "does not match parent", "concurrent state change") {
		return deskCellReasonStaleBase
	}
	if containsAnyString(m, "is not an address", "not on the records path", "registered desk", "known desk", "addressable desk", "does not address another", "does not take requests", "records inbox", "no inbox for", "cannot be forwarded", "system inbox", "address management", "management task sends only", "only management declines", "reaches only its own subject", "by its inbox", "is management's to address", "targets unknown desk", "is not a known desk", "is not an addressable desk") {
		return deskCellReasonAddressNotAllowed
	}
	if containsAnyString(m, "captures were fed to it that you have not read", "had no page write, done or wait to commit without its research cast", "read what you were fed before you research again") {
		return deskCellReasonFedRecordsUnread
	}
	if containsAnyString(m, "stages one turn, not two", "the turn has no write, done, wait or reject", "decode turn") ||
		(strings.Contains(m, "texture_turn") && strings.Contains(m, "missing its body")) {
		return deskCellReasonTurnShape
	}
	if containsAnyString(m, "is not a source in your frame", "is not captured", "could not be read from the capture store", "names no source of this document") {
		return deskCellReasonCitationUnresolved
	}
	if containsAnyString(m, "needs p_success, weight and settlement", "p_success is required", "weight is required", "settlement is required", "missing objective", "missing question", "missing body", "missing destination desk", "missing resolver", "missing p (or distribution)", "invalid typed body", "missing the claim or packet body", "weight 0 is refused") ||
		(strings.Contains(m, "p_success") && strings.Contains(m, "is outside [0,1]")) ||
		(strings.Contains(m, "weight") && strings.Contains(m, "outside [0,1]")) ||
		(strings.Contains(m, "settlement") && strings.Contains(m, "is neither")) ||
		(strings.Contains(m, "impact_class") && strings.Contains(m, "is not one of")) {
		return deskCellReasonRequestFields
	}
	if containsAnyString(m, "no longer writable", "texture mutation not found", "texture mutation does not match", "requires the exact lifecycle texture caller", "need a lifecycle texture document") {
		return deskCellReasonRunNotWritable
	}
	if script {
		return deskCellReasonWriteScript
	}
	return deskCellReasonOther
}

// deskCellSurfaceVerb returns the fixed-table name of the choir verb the
// failure names, or "". The candidate is read only to test membership in the
// desk's own surface table (DeskImportSet); the value returned is the table's
// token, never text copied from the message. A verb the model invented is
// not in the table and is reported only as unknown_verb.
func deskCellSurfaceVerb(msg, desk string) string {
	line := deskCellFirstLine(msg)
	if line == "" {
		return ""
	}
	candidate := ""
	switch {
	case choirVerbSelectorRE.MatchString(line):
		candidate = choirVerbSelectorRE.FindStringSubmatch(line)[1]
	case choirNoSymbolRE.MatchString(line):
		candidate = choirNoSymbolRE.FindStringSubmatch(line)[1]
	case choirVerbCallRE.MatchString(line):
		candidate = choirVerbCallRE.FindStringSubmatch(line)[1]
	case choirVerbRefusedRE.MatchString(line):
		candidate = choirVerbRefusedRE.FindStringSubmatch(line)[1]
	}
	desk = strings.TrimSpace(desk)
	if desk == "" {
		return ""
	}
	if candidate != "" {
		if deskCellSurfaceHasVerb(desk, candidate) {
			return candidate
		}
		return ""
	}
	// A compile error's first line often names no verb; the source line under
	// it can, when that line is one statement calling one verb. Anything less
	// certain names none.
	return deskCellVerbFromSourceLine(msg, desk)
}

func deskCellVerbFromSourceLine(msg, desk string) string {
	_, rest, _ := strings.Cut(msg, "\n")
	source, _, _ := strings.Cut(rest, "\n")
	source, ok := strings.CutPrefix(source, "  | ")
	if !ok || strings.Count(source, "choir.") != 1 || strings.Contains(source, ";") ||
		strings.Count(source, "`")%2 != 0 || containsAnyString(source, "&&", "||") {
		return ""
	}
	m := deskCellOneCallRE.FindStringSubmatch(source)
	if m == nil || !deskCellSurfaceHasVerb(desk, m[1]) {
		return ""
	}
	return m[1]
}

type deskCellFailureDetail struct {
	reason                 deskCellReason
	verb, got, want, cause string
	// sig is deskCellSig's, for a refusal whose reason is "other".
	sig string
}

func classifyDeskCellFailure(o deskCellOutcome, class deskCellClass, desk string) (deskCellReason, string) {
	d := classifyDeskCellFailureDetail(o, class, desk)
	return d.reason, d.verb
}

func classifyDeskCellFailureDetail(o deskCellOutcome, class deskCellClass, desk string) deskCellFailureDetail {
	reason := classifyDeskCellReason(o, class)
	if class == deskCellClassOK || reason == "" {
		return deskCellFailureDetail{}
	}
	full := o.resultError
	if full == "" && o.evalErr != nil {
		full = o.evalErr.Error()
	}
	first := deskCellFirstLine(full)
	d := deskCellFailureDetail{reason: reason}
	switch reason {
	case deskCellReasonWrongType:
		if class == deskCellClassCompile {
			d.got, d.want = deskCellTypeFields(first)
		}
	case deskCellReasonWrongResultCount:
		if class == deskCellClassCompile {
			d.got, d.want = deskCellResultCountFields(first)
		}
	case deskCellReasonPanic:
		d.cause = deskCellPanicCause(first)
	}
	if class == deskCellClassCompile {
		// Only an error about a call's arguments or results is the call's: an
		// undefined name on its line may be anything.
		src := first
		if reason == deskCellReasonWrongType || reason == deskCellReasonWrongArgCount || reason == deskCellReasonWrongResultCount {
			src = full
		}
		d.verb = deskCellSurfaceVerb(src, desk)
	} else if class == deskCellClassReduceRefused {
		d.verb = deskCellSurfaceVerb(first, desk)
		if reason == deskCellReasonOther {
			d.sig = deskCellSig(first)
		}
	}
	return d
}

const (
	deskCellSigMinWords = 4  // a shorter message is not signed
	deskCellSigMaxWords = 16 // words signed
)

var deskCellSigRE = regexp.MustCompile(`^[0-9a-f]{4,16}$`)

// deskCellSig names a refusal no code matches without copying it: one hex digit
// of the hash of each of its first words, taken before the first quote mark
// (what is quoted is the story's or the model's) and without any word that
// holds a digit (an id, a count). scripts/match-cell-sig finds the messages in
// the source whose words fit it in order. Each word has its own digit so that a
// value the message was filled with, or the seam of a wrapped error, costs the
// match that word and not its neighbours. One digit on purpose: a refusal may
// print the model's words unquoted, and a sixteenth of all words share each
// digit, so a guess at a word is not confirmed, while the many fixed words of a
// message in the source together are.
func deskCellSig(msg string) string {
	if i := strings.IndexAny(msg, "\"'`“‘"); i >= 0 {
		msg = msg[:i]
	}
	var out strings.Builder
	words := 0
	for _, w := range strings.Fields(strings.ToLower(msg)) {
		if strings.ContainsAny(w, "0123456789") {
			continue
		}
		sum := sha256.Sum256([]byte(w))
		out.WriteString(hex.EncodeToString(sum[:1])[:1])
		if words++; words == deskCellSigMaxWords {
			break
		}
	}
	if words < deskCellSigMinWords {
		return ""
	}
	return out.String()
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
	// reason, verb and detail tokens are fixed table values ("" when absent).
	reason          deskCellReason
	verb, got, want string
	cause           string
	// sig is a refusal's word hashes when its reason is "other" (deskCellSig).
	sig string
	// loop is the tool loop's own worker set, so a retry is a cell after a
	// failed one of the same loop, not of a sibling research child.
	loop *deskSessionWorkers
}

// formatDeskCellLine formats the design's per-cell line:
//
//	runtime: cell run=<id> desk=<d> class=ok|compile|runtime|timeout|poisoned|reduce_refused ms=<n> out_bytes=<n> role=<r> reason=<code> verb=<Name> got=<t> want=<t> cause=<c> sig=<hex>
//
// The keys keep this order, so a reader's prefix match holds; an absent field
// is left out and an ok cell ends at role.
func formatDeskCellLine(ev deskCellTelemetryEvent) string {
	if ev.ms < 0 {
		ev.ms = 0
	}
	if ev.outBytes < 0 {
		ev.outBytes = 0
	}
	ev = normalizeDeskCellEvent(ev)
	line := fmt.Sprintf("runtime: cell run=%s desk=%s class=%s ms=%d out_bytes=%d role=%s",
		telemetryToken(ev.runID), telemetryToken(ev.desk), ev.class, ev.ms, ev.outBytes, telemetryToken(ev.role))
	if ev.class == deskCellClassOK {
		return line
	}
	line += " reason=" + string(ev.reason)
	for _, f := range [][2]string{{"verb", ev.verb}, {"got", ev.got}, {"want", ev.want}, {"cause", ev.cause}, {"sig", ev.sig}} {
		if f[1] != "" {
			line += " " + f[0] + "=" + f[1]
		}
	}
	return line
}

func deskCellReasonIsFixed(r deskCellReason) bool {
	for _, code := range deskCellReasons {
		if r == code {
			return true
		}
	}
	return false
}

func deskCellSurfaceHasVerb(desk, verb string) bool {
	desk = strings.TrimSpace(desk)
	if desk == "" || verb == "" {
		return false
	}
	for _, name := range yaegikernel.DeskImportSet(desk, nil).Choir {
		if name == verb {
			return true
		}
	}
	return false
}

func deskCellTokenIn(tok string, table []string) bool {
	for _, t := range table {
		if tok == t {
			return true
		}
	}
	return false
}

func deskCellCountFixed(tok string) bool {
	return len(tok) == 1 && tok[0] >= '0' && tok[0] <= '9'
}

func normalizeDeskCellEvent(ev deskCellTelemetryEvent) deskCellTelemetryEvent {
	if ev.class == deskCellClassOK {
		ev.reason, ev.verb, ev.got, ev.want, ev.cause, ev.sig = "", "", "", "", "", ""
		return ev
	}
	if !deskCellReasonIsFixed(ev.reason) {
		ev.reason = deskCellReasonOther
	}
	if ev.verb != "" && (ev.class != deskCellClassCompile && ev.class != deskCellClassReduceRefused || !deskCellSurfaceHasVerb(ev.desk, ev.verb)) {
		ev.verb = ""
	}
	ev.got, ev.want, ev.cause = deskCellFixedDetail(ev.reason, ev.got, ev.want, ev.cause)
	if ev.reason != deskCellReasonOther || ev.class != deskCellClassReduceRefused || !deskCellSigRE.MatchString(ev.sig) {
		ev.sig = ""
	}
	return ev
}

func deskCellFixedDetail(reason deskCellReason, got, want, cause string) (string, string, string) {
	pick := func(tok string, ok bool) string {
		if ok {
			return tok
		}
		return ""
	}
	switch reason {
	case deskCellReasonWrongType:
		got, want = pick(got, deskCellTokenIn(got, deskCellTypeTokens)), pick(want, deskCellTokenIn(want, deskCellTypeTokens))
	case deskCellReasonWrongResultCount:
		got, want = pick(got, deskCellCountFixed(got)), pick(want, deskCellCountFixed(want))
	default:
		got, want = "", ""
	}
	if reason != deskCellReasonPanic {
		return got, want, ""
	}
	if cause = pick(cause, deskCellTokenIn(cause, deskCellPanicCauses)); cause == "" {
		cause = "other"
	}
	return got, want, cause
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
	byReason      map[deskCellReason]int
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
	Cells         int64 `json:"cells"`
	OK            int64 `json:"ok"`
	Compile       int64 `json:"compile"`
	Runtime       int64 `json:"runtime"`
	Timeout       int64 `json:"timeout"`
	Poisoned      int64 `json:"poisoned"`
	ReduceRefused int64 `json:"reduce_refused"`
	// Reasons counts failed cells by fixed reason code (compile, runtime,
	// timeout, poisoned and reduce_refused cells). Nil/omitted until one
	// failed; always a copy, never a live map.
	Reasons          map[string]int64 `json:"reasons,omitempty"`
	Retries          int64            `json:"retries"`
	TotalMS          int64            `json:"total_ms"`
	TotalOutBytes    int64            `json:"total_out_bytes"`
	ProseChars       int64            `json:"prose_chars"`
	CallArgsBytes    int64            `json:"call_args_bytes"`
	RunsCompleted    int64            `json:"runs_completed"`
	RunsWithFailures int64            `json:"runs_with_failures"`
}

func (s *DeskCellStats) countReason(reason deskCellReason) {
	if reason == "" {
		return
	}
	if s.Reasons == nil {
		s.Reasons = map[string]int64{}
	}
	s.Reasons[string(reason)]++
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
		cp := *s
		if len(s.Reasons) > 0 {
			cp.Reasons = make(map[string]int64, len(s.Reasons))
			for reason, n := range s.Reasons {
				cp.Reasons[reason] = n
			}
		}
		out[desk] = cp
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
		t = &runCellTotals{byClass: map[deskCellClass]int{}, byReason: map[deskCellReason]int{}, lastFailed: map[deskCellLoop]bool{}}
		rt.runCells.Store(runID, t)
	}
	return t
}

// logDeskCell emits one cell's console line and adds it to the run's totals.
func (rt *Runtime) logDeskCell(ev deskCellTelemetryEvent) {
	ev = normalizeDeskCellEvent(ev)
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
	if t.byReason == nil {
		t.byReason = map[deskCellReason]int{}
	}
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
	if ev.reason != "" {
		d.countReason(ev.reason)
		t.byReason[ev.reason]++
	}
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
	payload := map[string]any{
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
	}
	if len(t.byReason) > 0 {
		reasons := make(map[string]int64, len(t.byReason))
		for reason, n := range t.byReason {
			if reason != "" && n > 0 {
				reasons[string(reason)] = int64(n)
			}
		}
		if len(reasons) > 0 {
			payload["reasons"] = reasons
		}
	}
	rt.recordDeskEvent(context.Background(), exec, types.EventDeskCellSummary, payload)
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
