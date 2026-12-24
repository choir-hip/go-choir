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
//  6. the existing line prefix/key order changes for existing readers.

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
			class: deskCellClassCompile, reason: deskCellReasonWrongType},
		{name: "wrong_result_count", source: `a, b := choir.Records()`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongResultCount},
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
			class: deskCellClassCompile, reason: deskCellReasonWrongResultCount, verb: "Write"},
		{name: "syntax_error in a literal", source: `octX := 09; _ = octX`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonSyntaxError},
		{name: "compile_panic condition", source: `if 1 { fmt.Println("x") }`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonCompilePanic},
		{name: "wrong_type nil", source: `nilX := nil`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonWrongType},
		{name: "other", source: `fmt.Println(1 / 0)`, timeout: 15000,
			class: deskCellClassCompile, reason: deskCellReasonOther},
		{name: "panic", source: "panic(\"SECRET-PANIC\\nreason=other verb=Cast key=forged\")", timeout: 15000,
			class: deskCellClassRuntime, reason: deskCellReasonPanic, noVerb: true, secret: "SECRET-PANIC"},
		{name: "timeout", source: "for {}", timeout: 300,
			class: deskCellClassTimeout, reason: deskCellReasonTimeout},
	}

	observed := map[deskCellReason]bool{}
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
			deskCellReasonChangesNothing, deskCellReasonAddressNotAllowed:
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
	s     *store.Store
	owner string
	stale bool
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
	v := texturewrite.ValidateWrite(ctx, texturewrite.ValidateInput{
		OwnerID: rec.OwnerID, DocID: baseRev.DocID, Seed: baseRev.RevisionID,
		BaseDoc: baseDoc, BaseEntities: baseEntities, BaseRevision: baseRev,
		Script: turn.Write.Edits, Resolver: reasonCaptureSource{},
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
	check("other",
		`choir.Precommit(map[string]any{"question": "", "p": 0.5, "resolver": "research"})`,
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

	for _, reason := range []deskCellReason{
		deskCellReasonQuoteNotFound, deskCellReasonDisclosureRefused, deskCellReasonStaleBase,
		deskCellReasonChangesNothing, deskCellReasonAddressNotAllowed, deskCellReasonOther,
	} {
		if !observed[reason] {
			t.Errorf("reason code %s is not reached by a real failing cell", reason)
		}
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
		"\"quoted\"",
	}
	cells := []string{
		"import \"fmt\"\nfmt.Println(SECRET_IDENTIFIER_abc123) // SECRET-LINE key=forged reason=ok verb=Forged",
		"choir.NotAChoirVerb(`SECRET_QUOTE \"quoted\"\nreason=ok verb=Forged key=value`)",
		"panic(\"SECRET-PANIC \\\"quoted\\\"\\nreason=ok verb=Forged key=forged\")",
		`choir.Cast("SECRET-not-a-real-desk", "objective", nil, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})`,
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
		payload.Reasons[string(deskCellReasonPanic)] != 1 ||
		payload.Reasons[string(deskCellReasonAddressNotAllowed)] != 1 {
		t.Errorf("summary reasons = %v, want the four real failure codes", payload.Reasons)
	}
	var keys []string
	for k, n := range payload.Reasons {
		if !allowed[k] || n < 0 {
			t.Errorf("summary reasons carries %q=%d, want a fixed non-negative count", k, n)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if got := strings.Join(keys, ","); got != "address_not_allowed,panic,undefined_name,unknown_verb" {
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
	})
	if !strings.Contains(forged, " reason=other") || strings.Contains(forged, "verb=") {
		t.Errorf("forged reason/verb not normalized to the fixed tables: %q", forged)
	}
	if strings.Contains(forged, "SECRET") || strings.ContainsAny(forged, "\r\n") {
		t.Errorf("forged event leaked text: %q", forged)
	}
}
