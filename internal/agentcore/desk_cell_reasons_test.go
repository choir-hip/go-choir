package agentcore

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/disclosure"
	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Fixed failure reason codes on desk cells (docs/problems/exact-texture-v2-
// has-no-live-writer-and-research-scores-itself-2026-12-23.md section 3).
//
// Failure list, written first:
//  1. a failed cell's console line has no reason code, or the reason is the
//     wrong code, or it is derived only from a hand-written test string;
//  2. a reason code exists that no real compile, runtime, timeout, worker or
//     reducer failure produces;
//  3. the console line, per-desk counters or desk.cell.summary event carries
//     cell source, an invented verb, a secret, quoted text, a stored value, a
//     path, an address or a forged key=value pair from the error;
//  4. verb= names a verb that is not in the desk's fixed surface table, or
//     the table name is overwritten by text from the message;
//  5. the per-desk counters or summary event omit reason counts, or count a
//     child cell's reason under the wrong desk;
//  6. the existing line prefix/key order changes for existing readers;
//  7. a wrong_type or wrong_result_count line lacks got=/want=, names an
//     unbounded or non-fixed token, or omits verb= when the source position
//     names a choir verb on the desk's table;
//  8. a Texture reduce_refused other (unread fed records, turn shape,
//     citation source, script grammar, request fields, run state) stays
//     indistinguishable as other;
//  9. a runtime panic line carries no fixed cause (index, nil map/pointer,
//     type assertion, other);
//  10. a got=/want=/cause= token copies text from the error message, or any
//     of the three outputs carries cell source, secret text or a forged pair.

func TestDeskCellReasonCodesFromRealCells(t *testing.T) {
	deskTestWorkerBin(t)
	logs := captureLog(t)
	rt := &Runtime{}
	workers := newDeskSessionWorkers()
	t.Cleanup(workers.closeAll)
	tool := newDeskGoEvalTool(rt, workers, agentprofile.Texture)
	ctx := context.Background()
	execCtx := deskEvalExecCtx(t)
	execCtx.RunID = "run-reason-codes"
	execCtx.Profile = agentprofile.Texture
	execCtx.Role = agentprofile.Texture
	execCtx.ChannelID = "chan-reason-codes"
	cellCtx := toolregistry.WithExecutionContext(ctx, execCtx)

	run := func(source string, timeoutMS int) []string {
		t.Helper()
		before := len(telemetryLines(logs.String(), "runtime: cell run="))
		payload, _ := json.Marshal(map[string]any{"source": source, "timeout_ms": timeoutMS})
		_, _ = tool.Func(cellCtx, payload)
		lines := telemetryLines(logs.String(), "runtime: cell run=")
		if len(lines) != before+1 {
			t.Fatalf("cell %q logged %d new cell lines, want 1:\n%s", source, len(lines)-before, logs.String())
		}
		return lines[before:]
	}

	type kernelCase struct {
		name    string
		source  string
		timeout int
		class   deskCellClass
		reason  deskCellReason
		verb    string
		noVerb  bool
		got     string
		want    string
		cause   string
		secret  string
	}
	cas := []kernelCase{
		{name: "ok", source: `fmt.Println("ok")`, timeout: 15000, class: deskCellClassOK},
		{name: "undefined_name", source: `fmt.Println(SECRET_IDENTIFIER_abc123) // SECRET-LINE key=forged`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonUndefinedName, secret: "SECRET_IDENTIFIER_abc123"},
		{name: "unknown_verb", source: "choir.NotAChoirVerb(`SECRET_QUOTE\nreason=ok verb=Forged`)", timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonUnknownVerb, noVerb: true, secret: "SECRET_QUOTE"},
		{name: "wrong_arg_count", source: `choir.Write()`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongArgCount, verb: "Write"},
		{name: "wrong_type", source: `var onlyString string = 5`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "int", want: "string"},
		{name: "wrong_type names its verb", source: `choir.Write(1, 2)`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, verb: "Write", got: "int", want: "string"},
		{name: "wrong_type cast names its verb", source: `choir.Cast(1, "x", nil, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, verb: "Cast", got: "int", want: "string"},
		// A verb is named only when the failing line is that one call: a wrong
		// name would send the fix to the wrong verb.
		{name: "wrong_type beside other calls", source: "a := 1\n_ = a; choir.Records(); choir.ReadDoc(); var zz string = 5", timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, noVerb: true, got: "int", want: "string"},
		{name: "wrong_type in the last of several calls", source: "a := 1\n_ = a\nchoir.Records(); choir.Done(\"\u00e9\u00e9\"); choir.Write(\"\u00e9\", 2)", timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, noVerb: true, got: "int", want: "string"},
		{name: "wrong_type with a verb in the text", source: `choir.Write("see choir.Cast(", 5)`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, noVerb: true, got: "int", want: "string"},
		{name: "wrong_type on a later line", source: "a := 1\n_ = a\nchoir.Write(\"\u00e9\", 2)", timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, verb: "Write", got: "int", want: "string"},
		{name: "wrong_type after a string's last line", source: "choir.Write(`a\nchoir.Done(x)`, 5)", timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, noVerb: true, got: "int", want: "string"},
		{name: "wrong_type after one call and a semicolon", source: "a := 1\n_ = a\nchoir.Records(); var zz string = 5", timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, noVerb: true, got: "int", want: "string"},
		{name: "undefined_name beside a call", source: "neverDeclared = choir.Records()", timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonUndefinedName, noVerb: true},
		{name: "wrong_type records", source: `var s string = choir.Records()`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, verb: "Records", got: "records", want: "string"},
		{name: "wrong_type return", source: `_ = func() string { x := 5; return x }()`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "int", want: "string"},
		{name: "wrong_type strings", source: `var x []string = 5`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "int", want: "strings"},
		{name: "wrong_type map string any", source: `var x map[string]any = "s"`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "string", want: "map_string_any"},
		{name: "wrong_type map", source: `var x map[string]int = 5`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "int", want: "map"},
		{name: "wrong_type slice any", source: `var x []any = 5`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "int", want: "slice_any"},
		{name: "wrong_type bool", source: `var b bool = true; _ = b + 1`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "bool", want: "int"},
		{name: "wrong_type func", source: `var fn func() = 5`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "int", want: "func"},
		{name: "wrong_type float", source: `x := int64(3.2); _ = x`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "float", want: "int"},
		{name: "wrong_type error", source: `var e error; _ = e + 1`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "error", want: "int"},
		{name: "wrong_type record", source: `r := choir.Records(); r[0] = 5`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, noVerb: true, got: "int", want: "record"},
		{name: "wrong_type choir type", source: `r := choir.ReadDoc(); r = 5`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, noVerb: true, got: "int", want: "choir_type"},
		{name: "wrong_type other", source: `type zzT struct{ A int }; var x int = zzT{A: 1}`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "other", want: "int"},
		{name: "wrong_result_count", source: `a, b := choir.Records()`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongResultCount, verb: "Records", got: "1", want: "2"},
		{name: "import_refused", source: "import \"os\"\n_ = os.Args", timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonImportRefused},
		{name: "syntax_error", source: `fmt.Println(1`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonSyntaxError},
		{name: "unterminated_string", source: `s := "SECRET-UNTERMINATED`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonUnterminatedString, secret: "SECRET-UNTERMINATED"},
		{name: "redeclared", source: "func reasonDup() {}\nfunc reasonDup() {}", timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonRedeclared},
		// The families review found falling into "other" on 2026-12-24.
		{name: "definition_loop", source: `loopX := undefinedThing + 1; _ = loopX`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonDefinitionLoop, secret: "undefinedThing"},
		{name: "compile_panic return", source: `return 5`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonCompilePanic},
		{name: "compile_panic package value", source: `pkgX := fmt; _ = pkgX`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonCompilePanic},
		{name: "undefined_name in a package", source: `fmt.NopeSecret()`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonUndefinedName, noVerb: true, secret: "NopeSecret"},
		{name: "undefined_name field", source: "type fieldT struct{ A int }\nfieldX := fieldT{BSecret: 1}", timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonUndefinedName, secret: "BSecret"},
		{name: "wrong_type builtin", source: `fmt.Println(len(5))`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType},
		{name: "wrong_result_count names its verb", source: "func() { _, _, _ = choir.Write(\"a\", \"b\") }()", timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongResultCount, verb: "Write", got: "2", want: "3"},
		{name: "wrong_result_count of an assignment", source: `a, b, c := choir.Write("a", "b")`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongResultCount, verb: "Write", got: "2", want: "3"},
		{name: "syntax_error in a literal", source: `octX := 09; _ = octX`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonSyntaxError},
		{name: "compile_panic condition", source: `if 1 { fmt.Println("x") }`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonCompilePanic},
		{name: "wrong_type nil", source: `nilX := nil`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType, got: "nil"},
		{name: "other", source: `fmt.Println(1 / 0)`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonOther},
		{name: "panic", source: "panic(\"SECRET-PANIC\\nreason=other verb=Cast key=forged\")", timeout: 15000,
			class: deskCellClassRuntime, reason: deskCellReasonPanic, noVerb: true, cause: "other", secret: "SECRET-PANIC"},
		{name: "panic index out of range", source: `x := []int{1}; _ = x[5]`, timeout: 15000,
			class: deskCellClassRuntime, reason: deskCellReasonPanic, cause: "index_out_of_range"},
		{name: "panic nil map", source: `var m map[string]int; m["a"] = 1`, timeout: 15000,
			class: deskCellClassRuntime, reason: deskCellReasonPanic, cause: "nil_map"},
		{name: "panic nil pointer", source: `var p *int; fmt.Println(*p)`, timeout: 15000,
			class: deskCellClassRuntime, reason: deskCellReasonPanic, cause: "nil_pointer"},
		{name: "panic type assertion", source: `var x any = 1; _ = x.(string)`, timeout: 15000,
			class: deskCellClassRuntime, reason: deskCellReasonPanic, cause: "type_assertion"},
		{name: "timeout", source: "for {}", timeout: 300,
			class: deskCellClassTimeout, reason: deskCellReasonTimeout},
	}

	observed := map[deskCellReason]bool{}
	seenToken := map[string]bool{}
	seenCause := map[string]bool{}
	typeTokenSet := map[string]bool{}
	for _, tok := range deskCellTypeTokens {
		typeTokenSet[tok] = true
	}
	for _, tc := range cas {
		line := run(tc.source, tc.timeout)[0]
		fields := floorTelemetryFields(t, line)
		if fields["class"] != string(tc.class) {
			t.Errorf("%s: class = %q, want %q in %q", tc.name, fields["class"], tc.class, line)
		}
		gotReason := deskCellReason(fields["reason"])
		if tc.class == deskCellClassOK {
			if _, ok := fields["reason"]; ok {
				t.Errorf("%s: ok cell carries reason in %q", tc.name, line)
			}
		} else {
			if gotReason != tc.reason {
				t.Errorf("%s: reason = %q, want %q in %q", tc.name, gotReason, tc.reason, line)
			}
			observed[gotReason] = true
		}
		if tc.verb != "" && fields["verb"] != tc.verb {
			t.Errorf("%s: verb = %q, want %q in %q", tc.name, fields["verb"], tc.verb, line)
		}
		if tc.noVerb {
			if v, ok := fields["verb"]; ok {
				t.Errorf("%s: line carries verb=%q, want none: %q", tc.name, v, line)
			}
		}
		if tc.got == "" {
			if v, ok := fields["got"]; ok {
				t.Errorf("%s: line carries unexpected got=%q: %q", tc.name, v, line)
			}
		} else if fields["got"] != tc.got {
			t.Errorf("%s: got = %q, want %q in %q", tc.name, fields["got"], tc.got, line)
		}
		if tc.want == "" {
			if v, ok := fields["want"]; ok {
				t.Errorf("%s: line carries unexpected want=%q: %q", tc.name, v, line)
			}
		} else if fields["want"] != tc.want {
			t.Errorf("%s: want = %q, want %q in %q", tc.name, fields["want"], tc.want, line)
		}
		if tc.cause == "" {
			if v, ok := fields["cause"]; ok {
				t.Errorf("%s: line carries unexpected cause=%q: %q", tc.name, v, line)
			}
		} else if fields["cause"] != tc.cause {
			t.Errorf("%s: cause = %q, want %q in %q", tc.name, fields["cause"], tc.cause, line)
		}
		if typeTokenSet[fields["got"]] {
			seenToken[fields["got"]] = true
		}
		if typeTokenSet[fields["want"]] {
			seenToken[fields["want"]] = true
		}
		if fields["cause"] != "" {
			seenCause[fields["cause"]] = true
		}
		if tc.secret != "" && strings.Contains(line, tc.secret) {
			t.Errorf("%s: line leaked error text %q: %q", tc.name, tc.secret, line)
		}
		if strings.ContainsAny(line, "\r\n\"") {
			t.Errorf("%s: line carries a quote or newline: %q", tc.name, line)
		}
		for _, forged := range []string{"reason=ok", "verb=Forged", "key=forged"} {
			if strings.Contains(line, forged) {
				t.Errorf("%s: line carries a forged pair %q: %q", tc.name, forged, line)
			}
		}
	}

	// A killed worker is the poisoned class's real source.
	for _, tok := range deskCellTypeTokens {
		if !seenToken[tok] {
			t.Errorf("got/want token %q is not reached by a real failing cell", tok)
		}
	}
	for _, cause := range deskCellPanicCauses {
		if !seenCause[cause] {
			t.Errorf("panic cause %q is not reached by a real failing cell", cause)
		}
	}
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
	line := run("n := 0\nfor { n++ }", 20000)[0]
	fields := floorTelemetryFields(t, line)
	if fields["class"] != string(deskCellClassPoisoned) || fields["reason"] != string(deskCellReasonWorkerDead) {
		t.Fatalf("killed worker: class/reason = %q/%q, want poisoned/worker_dead in %q", fields["class"], fields["reason"], line)
	}
	observed[deskCellReasonWorkerDead] = true

	stats := rt.DeskCellTelemetryStats()[agentprofile.Texture]
	if stats.Reasons == nil {
		t.Fatal("per-desk counters carry no reasons")
	}
	for _, reason := range []deskCellReason{
		deskCellReasonUndefinedName, deskCellReasonUnknownVerb, deskCellReasonWrongArgCount,
		deskCellReasonWrongType, deskCellReasonWrongResultCount, deskCellReasonImportRefused,
		deskCellReasonSyntaxError, deskCellReasonUnterminatedString, deskCellReasonRedeclared,
		deskCellReasonOther, deskCellReasonPanic, deskCellReasonTimeout, deskCellReasonWorkerDead,
		deskCellReasonDefinitionLoop, deskCellReasonCompilePanic,
	} {
		if stats.Reasons[string(reason)] < 1 {
			t.Errorf("per-desk counters lack %s: %v", reason, stats.Reasons)
		}
	}
	for _, reason := range deskCellReasons {
		if observed[reason] {
			continue
		}
		// Reduce-refusal codes are reached by the reducer test below.
		switch reason {
		case deskCellReasonQuoteNotFound, deskCellReasonDisclosureRefused, deskCellReasonStaleBase,
			deskCellReasonChangesNothing, deskCellReasonAddressNotAllowed,
			deskCellReasonFedRecordsUnread, deskCellReasonTurnShape, deskCellReasonCitationUnresolved,
			deskCellReasonWriteScript, deskCellReasonRequestFields, deskCellReasonRunNotWritable:
			continue
		// Read from the refusal's fixed opening
		// (TestDeskCellReasonReadsTheRefusalNotTheStory).
		case deskCellReasonStoryLimits, deskCellReasonRequestOpen, deskCellReasonDoneRefused:
			continue
		}
		t.Errorf("reason code %s is not reached by a real failing cell", reason)
	}
}

// reasonValidateCommitter is the reducer's Texture commit seam in this test:
// it runs the real texturewrite.ValidateWrite the Texture committer runs and
// returns its refusal, so a real desk cell fails at reduction with the real
// validator error rather than a hand-written message.
type reasonValidateCommitter struct {
	s        *store.Store
	owner    string
	stale    bool
	captures texturewrite.CaptureSource
}

func (c *reasonValidateCommitter) Commit(ctx context.Context, rec *types.RunRecord, bodyJSON, _ string) (string, error) {
	if c.stale {
		return "", store.ErrStaleDocumentHead
	}
	var turn yaegikernel.TextureTurn
	if err := json.Unmarshal([]byte(bodyJSON), &turn); err != nil {
		return "", err
	}
	if turn.Write == nil {
		return `{"turn":"wait"}`, nil
	}
	baseRev, err := c.s.GetRevision(ctx, turn.BaseRevisionID, c.owner)
	if err != nil {
		return "", err
	}
	baseDoc, baseEntities, err := texturewrite.Base(baseRev)
	if err != nil {
		return "", err
	}
	var resolver texturewrite.CaptureSource = reasonCaptureSource{}
	if c.captures != nil {
		resolver = c.captures
	}
	v := texturewrite.ValidateWrite(ctx, texturewrite.ValidateInput{
		OwnerID: rec.OwnerID, DocID: baseRev.DocID, Seed: baseRev.RevisionID,
		BaseDoc: baseDoc, BaseEntities: baseEntities, BaseRevision: baseRev,
		Script: turn.Write.Edits, Resolver: resolver,
	})
	if refusal := v.Refusal(); refusal != "" {
		return "", errTextureRefusal(refusal)
	}
	return `{"turn":"revision"}`, nil
}

func errTextureRefusal(refusal string) error {
	return &textureRefusalError{refusal: refusal}
}

type textureRefusalError struct{ refusal string }

func (e *textureRefusalError) Error() string {
	return "choir.Write refused, nothing committed: " + e.refusal
}

type reasonCaptureSource struct{}

func (reasonCaptureSource) CaptureBlocks(context.Context, string, string) (texturewrite.Capture, error) {
	return texturewrite.Capture{
		Doc: "cap-reason", Version: "v1", URL: "https://example.org/court", Title: "Court ruling",
		Blocks: []quotematch.Block{{ID: "c1", Text: "The court ruled that the merger may proceed."}},
	}, nil
}

type reasonUncapturedSource struct{}

func (reasonUncapturedSource) CaptureBlocks(context.Context, string, string) (texturewrite.Capture, error) {
	return texturewrite.Capture{}, texturewrite.ErrNotCaptured
}

func TestDeskCellReasonCodesReducerRefusalsFromRealPaths(t *testing.T) {
	deskTestWorkerBin(t)
	logs := captureLog(t)
	rt, s := testRuntime(t)
	ctx := context.Background()
	now := time.Now().UTC()
	owner, docID := "owner-reason-reduce", "doc-reason"
	doc := types.Document{DocID: docID, OwnerID: owner, Title: "Chips", CreatedAt: now, UpdatedAt: now}
	if err := s.CreateDocument(ctx, doc); err != nil {
		t.Fatalf("create document: %v", err)
	}
	if err := s.CreateRevision(ctx, types.Revision{RevisionID: "rev-reason-1", DocID: docID, OwnerID: owner, AuthorKind: types.AuthorUser,
		Content: "# Chips\n\nWhat shipped this week?", Citations: json.RawMessage("[]"), CreatedAt: now}); err != nil {
		t.Fatalf("create revision: %v", err)
	}
	com := &reasonValidateCommitter{s: s, owner: owner}
	bindTextureCommitter(t, rt, com)
	rec := types.RunRecord{RunID: "run-reason-reduce", AgentID: "texture:" + docID, OwnerID: owner, ComputerID: rt.cfg.ComputerID,
		ChannelID: docID, AgentProfile: agentprofile.Texture, AgentRole: agentprofile.Texture, State: types.RunRunning,
		Metadata: map[string]any{"doc_id": docID}}
	if err := s.CreateRun(ctx, rec); err != nil {
		t.Fatalf("create run: %v", err)
	}
	execCtx := toolregistry.ExecutionContext{
		RunID: rec.RunID, AgentID: rec.AgentID, OwnerID: owner, ChannelID: docID, ComputerID: rt.cfg.ComputerID,
		Profile: agentprofile.Texture, Role: agentprofile.Texture, RunRecord: &rec,
	}
	workers := newDeskSessionWorkers()
	t.Cleanup(workers.closeAll)
	tool := newDeskGoEvalTool(rt, workers, agentprofile.Texture)
	cellCtx := toolregistry.WithExecutionContext(ctx, execCtx)
	run := func(src string) (string, string) {
		t.Helper()
		before := len(telemetryLines(logs.String(), "runtime: cell run="))
		payload, _ := json.Marshal(map[string]any{"source": src, "timeout_ms": 15000})
		_, _ = tool.Func(cellCtx, payload)
		lines := telemetryLines(logs.String(), "runtime: cell run=")
		if len(lines) != before+1 {
			t.Fatalf("cell did not log one line:\n%s", logs.String())
		}
		return lines[before], ""
	}

	observed := map[deskCellReason]bool{}
	check := func(name, src string, want deskCellReason, wantVerb string) {
		t.Helper()
		line, _ := run(src)
		fields := floorTelemetryFields(t, line)
		if fields["class"] != string(deskCellClassReduceRefused) {
			t.Errorf("%s: class = %q, want reduce_refused in %q", name, fields["class"], line)
		}
		if fields["reason"] != string(want) {
			t.Errorf("%s: reason = %q, want %q in %q", name, fields["reason"], want, line)
		}
		if wantVerb != "" && fields["verb"] != wantVerb {
			t.Errorf("%s: verb = %q, want %q in %q", name, fields["verb"], wantVerb, line)
		}
		if want == deskCellReasonDisclosureRefused || want == deskCellReasonAddressNotAllowed {
			for _, secret := range []string{"reason=ok", "key=value", "SECRET-", "not-a-real-desk"} {
				if strings.Contains(line, secret) {
					t.Errorf("%s: line leaked %q: %q", name, secret, line)
				}
			}
		}
		observed[want] = true
	}

	check("quote_not_found", `choir.Write("@replace b2\nClaim {{cite https://example.org/court \"words the court never said\"}}.", "cite")`,
		deskCellReasonQuoteNotFound, "Write")
	check("changes_nothing", `choir.Write("@replace b2\nWhat shipped this week?", "same")`,
		deskCellReasonChangesNothing, "Write")
	com.captures = reasonUncapturedSource{}
	check("citation_unresolved", `choir.Write("@replace b2\nClaim {{cite https://example.org/missing \"words\"}}.", "cite")`,
		deskCellReasonCitationUnresolved, "Write")
	com.captures = nil
	check("write_script", `choir.Write("@section b1\n## New section\n\nNew text.\n\n@replace b2\nChanged.", "change")`,
		deskCellReasonWriteScript, "Write")
	com.stale = true
	check("stale_base", `choir.Write("@replace b2\nNew text.", "change")`, deskCellReasonStaleBase, "")
	com.stale = false

	// Management cells for a rejected address and an unmatched reducer refusal.
	mrec := types.RunRecord{RunID: "run-reason-management", AgentID: "management:" + owner, OwnerID: owner,
		ComputerID: rt.cfg.ComputerID, ChannelID: "chan-reason-management",
		AgentProfile: agentprofile.Management, AgentRole: agentprofile.Management, State: types.RunRunning}
	if err := s.CreateRun(ctx, mrec); err != nil {
		t.Fatalf("create management run: %v", err)
	}
	mexec := toolregistry.ExecutionContext{
		RunID: mrec.RunID, AgentID: mrec.AgentID, OwnerID: owner, ChannelID: mrec.ChannelID,
		ComputerID: rt.cfg.ComputerID, Profile: agentprofile.Management, Role: agentprofile.Management, RunRecord: &mrec,
	}
	mworkers := newDeskSessionWorkers()
	t.Cleanup(mworkers.closeAll)
	mtool := newDeskGoEvalTool(rt, mworkers, agentprofile.Management)
	mcellCtx := toolregistry.WithExecutionContext(ctx, mexec)
	run = func(src string) (string, string) {
		t.Helper()
		before := len(telemetryLines(logs.String(), "runtime: cell run="))
		payload, _ := json.Marshal(map[string]any{"source": src, "timeout_ms": 15000})
		_, _ = mtool.Func(mcellCtx, payload)
		lines := telemetryLines(logs.String(), "runtime: cell run=")
		if len(lines) != before+1 {
			t.Fatalf("management cell did not log one line:\n%s", logs.String())
		}
		return lines[before], ""
	}
	check("address_not_allowed",
		`choir.Cast("SECRET-not-a-real-desk", "objective", nil, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`,
		deskCellReasonAddressNotAllowed, "")
	check("request_fields",
		`choir.Precommit(map[string]any{"question": "", "p": 0.5, "resolver": "research"})`,
		deskCellReasonRequestFields, "")
	check("other",
		`choir.Cast("texture:new", "Open the story", map[string]any{"summary": "no main point"}, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`,
		deskCellReasonOther, "")

	// A labelled Texture run's Cast to management is a disclosure sink: under
	// enforce, the real System 1 gate refuses it before the turn commits.
	restoreDisclosure := disclosure.SetModeForTest(disclosure.ModeEnforce)
	defer restoreDisclosure()
	rt.SetCandidateJudge(&fakeSystem1Judge{first: 0.5, prefer: map[string]string{disclosure.QuestionID: "yes"}})
	rt.taintRun(rec.RunID, types.NewLabelSet(types.OwnerPrivateLabel("document")))
	if _, err := rt.flushRunLabels(ctx, owner, rt.cfg.ComputerID, rec.RunID); err != nil {
		t.Fatal(err)
	}
	before := len(telemetryLines(logs.String(), "runtime: cell run="))
	payload, _ := json.Marshal(map[string]any{"source": `choir.Cast("engineering", "draft a note", nil, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`, "timeout_ms": 15000})
	discOut, discErr := tool.Func(cellCtx, payload)
	dlines := telemetryLines(logs.String(), "runtime: cell run=")
	if len(dlines) != before+1 {
		t.Fatalf("disclosure cell logged %d new lines, want 1 (%v):\n%s", len(dlines)-before, discErr, logs.String())
	}
	dfields := floorTelemetryFields(t, dlines[before])
	if dfields["class"] != string(deskCellClassReduceRefused) || dfields["reason"] != string(deskCellReasonDisclosureRefused) {
		t.Fatalf("disclosure cell: class/reason = %q/%q, want reduce_refused/disclosure_refused in %q (err=%v out=%s)", dfields["class"], dfields["reason"], dlines[before], discErr, discOut)
	}
	observed[deskCellReasonDisclosureRefused] = true

	// A real fold refusal: two staged turns in one cell.
	_, _, foldErr := foldTextureDispatch([]yaegikernel.StagedIntent{
		{Kind: yaegikernel.IntentTextureTurn, LocalID: "tray-1", Body: `{"base_revision_id":"rev-reason-1","wait":"one"}`},
		{Kind: yaegikernel.IntentTextureTurn, LocalID: "tray-2", Body: `{"base_revision_id":"rev-reason-1","wait":"two"}`},
	}, ReductionScope{DeskAgentID: "texture:" + docID, OwnerID: owner}, cellRecords{})
	if foldErr == nil {
		t.Fatal("two Texture turns folded without a refusal")
	}
	foldReason, _ := classifyDeskCellFailure(deskCellOutcome{resultError: foldErr.Error()}, deskCellClassReduceRefused, agentprofile.Texture)
	if foldReason != deskCellReasonTurnShape {
		t.Errorf("two turns: reason = %q, want turn_shape (err=%v)", foldReason, foldErr)
	}
	observed[deskCellReasonTurnShape] = true

	for _, reason := range []deskCellReason{
		deskCellReasonQuoteNotFound, deskCellReasonDisclosureRefused, deskCellReasonStaleBase,
		deskCellReasonChangesNothing, deskCellReasonAddressNotAllowed, deskCellReasonOther,
		deskCellReasonCitationUnresolved, deskCellReasonWriteScript, deskCellReasonRequestFields,
		deskCellReasonTurnShape,
	} {
		if !observed[reason] {
			t.Errorf("reason code %s is not reached by a real failing cell", reason)
		}
	}
}

// TestDeskCellReasonUnreadFedRecordsFromRealCell drives a story Texture's
// research Cast after a feed it has not read: the real reducer refusal must
// carry its own fixed code.
func TestDeskCellReasonUnreadFedRecordsFromRealCell(t *testing.T) {
	deskTestWorkerBin(t)
	logs := captureLog(t)
	rt, s := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-reason-unread", rt.cfg.ComputerID
	t0 := time.Now().UTC().Add(-time.Hour)
	doc := openStoryOf(t, s, owner, computer, "cell-1:cast:c1", "Dock strike", "Whether the dock strike ends and on what terms", "", []string{"c1"}, t0)
	researchCastAt(t, s, owner, computer, doc, "texture-cell:cast:r1", t0.Add(10*time.Minute))
	feedCastAt(t, s, owner, computer, doc, "cell-2:cast:f1", []string{"c4"}, t0.Add(20*time.Minute))
	rec := types.RunRecord{
		RunID: "run-reason-unread", AgentID: "texture:" + doc, OwnerID: owner, ComputerID: computer,
		ChannelID: doc, AgentProfile: agentprofile.Texture, AgentRole: agentprofile.Texture, State: types.RunRunning,
		Metadata: map[string]any{"doc_id": doc},
	}
	if err := s.CreateRun(ctx, rec); err != nil {
		t.Fatalf("seed run: %v", err)
	}
	execCtx := toolregistry.ExecutionContext{
		RunID: rec.RunID, AgentID: rec.AgentID, OwnerID: owner, ChannelID: doc, ComputerID: computer,
		Profile: agentprofile.Texture, Role: agentprofile.Texture, RunRecord: &rec,
	}
	workers := newDeskSessionWorkers()
	t.Cleanup(workers.closeAll)
	tool := newDeskGoEvalTool(rt, workers, agentprofile.Texture)
	cellCtx := toolregistry.WithExecutionContext(ctx, execCtx)
	before := len(telemetryLines(logs.String(), "runtime: cell run="))
	payload, _ := json.Marshal(map[string]any{"source": `choir.Cast("research", "cover chips", map[string]any{"kind":"question","summary":"s","questions":[]string{"q?"}}, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`, "timeout_ms": 15000})
	out, err := tool.Func(cellCtx, payload)
	lines := telemetryLines(logs.String(), "runtime: cell run=")
	if len(lines) != before+1 {
		t.Fatalf("cell logged %d new lines, want 1 (err=%v out=%s):\n%s", len(lines)-before, err, out, logs.String())
	}
	line := lines[before]
	fields := floorTelemetryFields(t, line)
	if fields["class"] != string(deskCellClassReduceRefused) || fields["reason"] != string(deskCellReasonFedRecordsUnread) {
		t.Fatalf("unread fed records: class/reason = %q/%q, want reduce_refused/fed_records_unread in %q (err=%v out=%s)", fields["class"], fields["reason"], line, err, out)
	}
}

// TestDeskCellReasonOutputsLeakNoErrorText feeds real failing cells whose
// errors carry secrets, quotes, newlines and key=value forgeries, then reads
// all three outputs (console lines, per-desk counters and the summary event)
// and checks none of that text reaches them.
func TestDeskCellReasonOutputsLeakNoErrorText(t *testing.T) {
	deskTestWorkerBin(t)
	logs := captureLog(t)
	rt := telemetryRuntime(t, "computer-reason-privacy")
	if err := rt.store.ConfigureTelemetryBatching(store.TelemetryBatchConfig{Enabled: true, Window: 2 * time.Second}); err != nil {
		t.Fatal(err)
	}
	rt.store.SetRunTerminalObserver(rt.logRunCellSummary)
	ctx := context.Background()
	const owner = "owner-telemetry"
	rec := types.RunRecord{
		RunID: "run-reason-privacy", AgentID: "management:" + owner, OwnerID: owner,
		ComputerID: "computer-reason-privacy", ChannelID: "chan-reason-privacy",
		AgentProfile: agentprofile.Management, AgentRole: agentprofile.Management,
		State: types.RunRunning,
	}
	if err := rt.store.CreateRun(ctx, rec); err != nil {
		t.Fatalf("seed run: %v", err)
	}
	execCtx := toolregistry.ExecutionContext{
		RunID: rec.RunID, AgentID: rec.AgentID, OwnerID: owner, ChannelID: rec.ChannelID,
		ComputerID: rec.ComputerID, Profile: agentprofile.Management, Role: agentprofile.Management,
		RunRecord: &rec, WorkingDir: t.TempDir(),
	}
	workers := newDeskSessionWorkers()
	t.Cleanup(workers.closeAll)
	tool := newDeskGoEvalTool(rt, workers, agentprofile.Management)
	cellCtx := toolregistry.WithExecutionContext(ctx, execCtx)
	secrets := []string{
		"SECRET_IDENTIFIER_abc123", "SECRET-LINE", "SECRET_QUOTE", "SECRET-PANIC",
		"SECRET-not-a-real-desk", "reason=ok", "verb=Forged", "key=forged", "key=value",
		"\"quoted\"", "SECRET-TYPE-77dd", "SECRET-FIELD-88ee", "SECRET-CAUSE-99ff",
	}
	cells := []string{
		"import \"fmt\"\nfmt.Println(SECRET_IDENTIFIER_abc123) // SECRET-LINE key=forged reason=ok verb=Forged",
		"choir.NotAChoirVerb(`SECRET_QUOTE \"quoted\"\nreason=ok verb=Forged key=value`)",
		"panic(\"SECRET-PANIC \\\"quoted\\\"\\nreason=ok verb=Forged key=forged\")",
		`choir.Cast("SECRET-not-a-real-desk", "objective", nil, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`,
		`var secretType int = "SECRET-TYPE-77dd reason=ok got=SECRET-FIELD-88ee"`,
		`choir.Cast(1, "SECRET-TYPE-77dd why=SECRET-FIELD-88ee", nil, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`,
		`a, b := choir.Records() // SECRET-FIELD-88ee`,
		`panic("SECRET-CAUSE-99ff index out of range reason=ok")`,
	}
	for _, src := range cells {
		payload, _ := json.Marshal(map[string]any{"source": src, "timeout_ms": 15000})
		_, _ = tool.Func(cellCtx, payload)
	}

	// Console output: per-cell lines are the first output; their prefix and
	// key order remain the design's with reason/verb appended.
	console := logs.String()
	perCell := telemetryLines(console, "runtime: cell run=")
	if len(perCell) != len(cells) {
		t.Fatalf("got %d per-cell lines, want %d:\n%s", len(perCell), len(cells), console)
	}
	for i, line := range perCell {
		if strings.ContainsAny(line, "\"\r\n") {
			t.Errorf("cell line %d carries a quote or newline: %q", i, line)
		}
		if !strings.HasPrefix(line, "runtime: cell run="+rec.RunID+" desk="+agentprofile.Management+" class=") {
			t.Errorf("cell line %d changed the design prefix: %q", i, line)
		}
		if !strings.Contains(line, " reason=") || strings.Index(line, " role=") > strings.Index(line, " reason=") {
			t.Errorf("cell line %d lacks appended reason: %q", i, line)
		}
		for _, secret := range secrets {
			if strings.Contains(line, secret) {
				t.Errorf("cell line %d leaked %q: %q", i, secret, line)
			}
		}
	}

	// Per-desk counters: only fixed reason codes and fixed desk/role tokens.
	statsRaw, err := json.Marshal(rt.DeskCellTelemetryStats())
	if err != nil {
		t.Fatal(err)
	}
	statsText := string(statsRaw)
	for _, secret := range secrets {
		if strings.Contains(statsText, secret) {
			t.Errorf("per-desk counters leaked %q: %s", secret, statsText)
		}
	}
	stats := rt.DeskCellTelemetryStats()[agentprofile.Management]
	allowed := map[string]bool{}
	for _, r := range deskCellReasons {
		allowed[string(r)] = true
	}
	for reason := range stats.Reasons {
		if !allowed[reason] {
			t.Errorf("per-desk counters carry an unknown reason %q", reason)
		}
	}
	for _, reason := range []deskCellReason{
		deskCellReasonUndefinedName, deskCellReasonUnknownVerb, deskCellReasonPanic, deskCellReasonAddressNotAllowed,
		deskCellReasonWrongType, deskCellReasonWrongResultCount,
	} {
		if stats.Reasons[string(reason)] < 1 {
			t.Errorf("per-desk counters lack %s: %v", reason, stats.Reasons)
		}
	}

	// Summary event: close the run through the store's terminal observer so
	// the real event is written, then inspect its payload.
	rec.State = types.RunFailed
	if err := rt.store.UpdateRun(ctx, rec); err != nil {
		t.Fatalf("close run: %v", err)
	}
	events := deskCellSummaryEvents(t, rt, rec.RunID)
	if len(events) != 1 {
		t.Fatalf("got %d summary events, want 1", len(events))
	}
	payloadText := string(events[0].Payload)
	for _, secret := range secrets {
		if strings.Contains(payloadText, secret) {
			t.Errorf("summary event leaked %q: %s", secret, payloadText)
		}
	}
	var payload struct {
		Reasons map[string]int64 `json:"reasons"`
	}
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatalf("decode summary payload: %v", err)
	}
	if payload.Reasons[string(deskCellReasonUndefinedName)] != 1 ||
		payload.Reasons[string(deskCellReasonUnknownVerb)] != 1 ||
		payload.Reasons[string(deskCellReasonPanic)] != 2 ||
		payload.Reasons[string(deskCellReasonAddressNotAllowed)] != 1 ||
		payload.Reasons[string(deskCellReasonWrongType)] != 2 ||
		payload.Reasons[string(deskCellReasonWrongResultCount)] != 1 {
		t.Errorf("summary reasons = %v, want the real failure codes", payload.Reasons)
	}
	var keys []string
	for k, n := range payload.Reasons {
		if !allowed[k] || n < 0 {
			t.Errorf("summary reasons carries %q=%d, want a fixed non-negative count", k, n)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if got := strings.Join(keys, ","); got != "address_not_allowed,panic,undefined_name,unknown_verb,wrong_result_count,wrong_type" {
		t.Errorf("summary reasons keys = %s", got)
	}

	// Crafted errors carrying the same hazards through the classifier itself
	// also never produce a token outside the fixed tables.
	crafted := []struct {
		class deskCellClass
		kind  yaegikernel.DiagnosticKind
		msg   string
		want  deskCellReason
	}{
		{deskCellClassCompile, yaegikernel.DiagCompile, "1:1: cannot convert \"SECRET_QUOTE reason=ok\" to int\n  | SECRET-LINE key=forged", deskCellReasonWrongType},
		{deskCellClassCompile, yaegikernel.DiagCompile, "1:1: package choir \"choir\" has no symbol SECRET_VERB\n  | choir.SECRET_VERB()", deskCellReasonUnknownVerb},
		{deskCellClassReduceRefused, "", "reduce: \"SECRET-not-a-real-desk\" is not a registered desk or inbox\nreason=ok", deskCellReasonAddressNotAllowed},
		{deskCellClassReduceRefused, "", "reduce: texture_turn tray-1: SECRET_QUOTE\nreason=ok verb=Forged", deskCellReasonOther},
	}
	for i, tc := range crafted {
		reason, verb := classifyDeskCellFailure(deskCellOutcome{resultError: tc.msg, diagKind: tc.kind}, tc.class, agentprofile.Management)
		if reason != tc.want {
			t.Errorf("crafted %d: reason = %q, want %q", i, reason, tc.want)
		}
		if verb != "" {
			t.Errorf("crafted %d: invented verb %q was accepted", i, verb)
		}
	}
	forged := formatDeskCellLine(deskCellTelemetryEvent{
		runID: "run-forged", desk: agentprofile.Management, role: agentprofile.Management,
		class: deskCellClassCompile, reason: deskCellReason("SECRET-REASON\nreason=ok"), verb: "Forged",
		got: "SECRET-GOT", want: "SECRET-WANT", cause: "SECRET-CAUSE",
	})
	if !strings.Contains(forged, " reason=other") || strings.Contains(forged, "verb=") ||
		strings.Contains(forged, "got=") || strings.Contains(forged, "want=") || strings.Contains(forged, "cause=") {
		t.Errorf("forged reason/verb/detail not normalized away: %q", forged)
	}
	if strings.Contains(forged, "SECRET") || strings.ContainsAny(forged, "\r\n") {
		t.Errorf("forged event leaked text: %q", forged)
	}
	forged = formatDeskCellLine(deskCellTelemetryEvent{
		runID: "run-forged", desk: agentprofile.Management, role: agentprofile.Management,
		class: deskCellClassRuntime, reason: deskCellReasonPanic, cause: "SECRET-CAUSE",
	})
	if !strings.Contains(forged, " reason=panic cause=other") || strings.Contains(forged, "SECRET") {
		t.Errorf("forged panic cause not normalized to other: %q", forged)
	}
}

// A refusal that quotes the story is classified by its own fixed opening, not
// by a word of the story: "deadline " once read as a script's "line ", and a
// story about a quote "not found" as a citation's.
func TestDeskCellReasonReadsTheRefusalNotTheStory(t *testing.T) {
	texts := []texturedoc.TextBlock{}
	for _, opening := range []string{"The deadline 5 for talks passed", "A quote was not found in the capture", "The act changes nothing"} {
		texts = append(texts, texturedoc.TextBlock{Type: "paragraph", Text: opening + strings.Repeat(" word", texturewrite.RunOnParagraphWords)})
	}
	for _, block := range texts {
		refusals := texturewrite.AccretionRefusals(nil, []texturedoc.TextBlock{block}, true)
		if len(refusals) != 1 {
			t.Fatalf("refusals = %q", refusals)
		}
		msg := "texture cell author: choir.Write refused, nothing committed: " + refusals[0]
		if got := classifyReduceRefusal(msg); got != deskCellReasonStoryLimits {
			t.Errorf("%s = %q, want story_limits", block.Text[:30], got)
		}
	}
	const write = "choir.Write refused, nothing committed: "
	for msg, want := range map[string]deskCellReason{
		write + "it adds 40 words to a paragraph that already holds 300 (\"the quote was not found in the capture\")": deskCellReasonStoryLimits,
		write + "the story is already 1700 words (a typical story is about 340) and this revision adds 9 more":        deskCellReasonStoryLimits,
		write + "line 3: b2 is not a heading":     deskCellReasonWriteScript,
		write + "the document would have no text": deskCellReasonWriteScript,
		write + "the text carries an unresolved citation token (\"{{cite r1.c1 the act changes nothing\")":             deskCellReasonWriteScript,
		"choir: turn refused: the owner's request is still open and nothing is working on it: Cast to start the work":  deskCellReasonRequestOpen,
		"choir: Done refused: candidate op-1 was rejected (attempt 1 of 3): stale base. A rejected round is sent back": deskCellReasonDoneRefused,
	} {
		if got := classifyReduceRefusal(msg); got != want {
			t.Errorf("%.90s = %q, want %q", msg, got, want)
		}
	}
}
