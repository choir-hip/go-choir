package agentcore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	y "github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Host-only ancestry. A cell can nominate a ceiling but cannot set its own
// parent, author, grants, labels or lease. Siblings share no mutable stack.
type causalKey struct{ method, inputs, objective string }
type invocationKey struct{}
type invocation struct {
	activationDigest string
	id               string
	parent           *invocation
	key              causalKey
	grants           []string
	leaseID          string
	legacy           bool
	served           types.ModelServedUsage
	cancel           context.CancelCauseFunc
}

func caller(ctx context.Context) *invocation {
	p, _ := ctx.Value(invocationKey{}).(*invocation)
	return p
}
func childGrants(ctx context.Context) []string {
	if p := caller(ctx); p != nil {
		return p.grants
	}
	return nil
}
func digestText(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

// Canonicalize decimal digits without rounding large integers through
// float64 or expanding a short exponent into an enormous allocation.
func canonicalNumber(n json.Number) (json.Number, error) {
	raw, negative := strings.CutPrefix(n.String(), "-")
	mantissa, exponent, ok := strings.Cut(strings.ToLower(raw), "e")
	var exp int64
	if ok {
		var err error
		exp, err = strconv.ParseInt(exponent, 10, 32)
		if err != nil {
			return "", fmt.Errorf("invalid method number exponent: %w", err)
		}
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return "0", nil
	}
	point := exp + int64(len(digits)-len(fraction))
	digits = strings.TrimRight(digits, "0")
	switch {
	case point > 0 && point <= 21:
		if point >= int64(len(digits)) {
			digits += strings.Repeat("0", int(point)-len(digits))
		} else {
			digits = digits[:point] + "." + digits[point:]
		}
	case point <= 0 && point > -6:
		digits = "0." + strings.Repeat("0", int(-point)) + digits
	default:
		if len(digits) > 1 {
			digits = digits[:1] + "." + digits[1:]
		}
		digits += "e" + strconv.FormatInt(point-1, 10)
	}
	if negative {
		digits = "-" + digits
	}
	return json.Number(digits), nil
}

func normalizedJSON(in json.RawMessage) (string, error) {
	if len(in) == 0 {
		return "null", nil
	}
	if !json.Valid(in) {
		return "", fmt.Errorf("invalid method JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(in))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return "", err
	}
	var normalize func(any) (any, error)
	normalize = func(v any) (any, error) {
		var err error
		switch x := v.(type) {
		case json.Number:
			return canonicalNumber(x)
		case []any:
			for i := range x {
				x[i], err = normalize(x[i])
				if err != nil {
					return nil, err
				}
			}
		case map[string]any:
			for k := range x {
				x[k], err = normalize(x[k])
				if err != nil {
					return nil, err
				}
			}
		}
		return v, nil
	}
	value, err := normalize(value)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(value)
	return string(b), err
}
func methodDeadline(ctx context.Context, start time.Time, ms int64) time.Time {
	d, ok := ctx.Deadline()
	if !ok {
		d = start.Add(researchCallWindow)
	}
	if ms > 0 && ms <= d.Sub(start).Milliseconds() {
		return start.Add(time.Duration(ms) * time.Millisecond)
	}
	return d
}

type methodRequest struct {
	y.MethodSpec
	kind   y.BrokerAction
	infer  *y.InferRequest
	legacy bool
}

func (q methodRequest) childSpec() y.ResearchChild {
	role := strings.TrimSpace(q.Role)
	if role == "" && slices.Contains(q.RequestedGrants, "texture.search") {
		role = y.ResearchChildTexture
	}
	return y.ResearchChild{Role: role, Objective: q.Objective, Model: q.Model, Questions: q.Expect.Questions, PSuccess: q.Expect.PSuccess, Weight: q.Expect.Weight}
}

func (rt *Runtime) methodEgress(ctx context.Context, role string, e toolregistry.ExecutionContext, action y.BrokerAction, raw json.RawMessage) (json.RawMessage, error) {
	if !y.MethodFrameAllowed(role, 0, childGrants(ctx), action) {
		return nil, fmt.Errorf("choir.%s: refused for %s", action, role)
	}
	if rt.store == nil || e.OwnerID == "" || e.ComputerID == "" || e.RunID == "" {
		return nil, fmt.Errorf("choir.%s: missing durable run scope", action)
	}
	var reqs []methodRequest
	switch action {
	case y.ActionReadMethod, y.ActionSaveMethod:
		return rt.deskMethodEgress(ctx, role, e, action, raw)
	case y.ActionWake:
		if caller(ctx) != nil {
			return nil, fmt.Errorf("ephemeral invocation cannot wake")
		}
		return rt.methodWake(ctx, role, e, raw)
	case y.ActionCall:
		var p y.CallPayload
		if err := y.DecodeMethodRequest(raw, &p); err != nil {
			return nil, err
		}
		// Even the fixed fields of the reply must fit the worker transport.
		// A frame of empty specs must not expand to a ledger write per null.
		minimal, _ := json.Marshal(types.InvocationReceipt{})
		if len(p.Calls) > y.MaxFramePayload/len(minimal) {
			return nil, fmt.Errorf("Call receipts cannot fit the worker frame")
		}
		if len(p.Calls) == 0 {
			return nil, fmt.Errorf("choir.Call requires method specs")
		}
		for _, spec := range p.Calls {
			if err := spec.ValidateBounds(); err != nil {
				return nil, fmt.Errorf("choir.Call: %w", err)
			}
			if strings.TrimSpace(spec.Objective) == "" {
				return nil, fmt.Errorf("choir.Call requires an objective for each method")
			}
			reqs = append(reqs, methodRequest{MethodSpec: spec, kind: action})
		}
	case y.ActionEval:
		var p y.EvalPayload
		if err := y.DecodeMethodRequest(raw, &p); err != nil {
			return nil, err
		}
		reqs = []methodRequest{{kind: action, MethodSpec: y.MethodSpec{MethodRef: p.MethodRef, Objective: p.MethodRef, Inputs: p.Inputs}}}
	case y.ActionInfer:
		var p y.InferRequest
		if err := y.DecodeMethodRequest(raw, &p); err != nil {
			return nil, err
		}
		objective := p.Prompt
		if objective == "" && p.ModelClass == "system1" {
			if len(p.Questions) > 0 {
				objective = p.Questions[0].Text
			} else {
				var err error
				objective, err = normalizedJSON(p.Inputs)
				if err != nil {
					return nil, err
				}
			}
		}
		reqs = []methodRequest{{kind: action, infer: &p, MethodSpec: y.MethodSpec{ModelClass: p.ModelClass, Model: p.Model, Objective: objective, Inputs: p.Inputs, Expect: p.Expect}}}
	default:
		return nil, fmt.Errorf("unknown method action")
	}
	results := rt.methodBatch(ctx, e, role, reqs)
	if action == y.ActionCall {
		return marshalMethodResults(results)
	}
	return marshalMethodResults(results[0])
}

func marshalMethodResults(results any) (json.RawMessage, error) {
	b, err := json.Marshal(results)
	if err != nil {
		return nil, err
	}
	if len(b) > y.MaxFramePayload {
		return nil, fmt.Errorf("method receipts exceed worker frame (%d bytes)", y.MaxFramePayload)
	}
	return b, nil
}

func (rt *Runtime) methodBatch(ctx context.Context, e toolregistry.ExecutionContext, role string, reqs []methodRequest) []types.InvocationReceipt {
	lineage := researchLineageFrom(ctx, e)
	batch := deskmanifest.ResearchInbox(firstNonEmpty(e.RunID, "norun")) + ":" + uuid.NewString()
	start := time.Now()
	results := make([]types.InvocationReceipt, len(reqs))
	var wg sync.WaitGroup
	for i, q := range reqs {
		fan := researchFanOut{id: batch, index: i, size: len(reqs)}
		// Reserve before creating the goroutine, never park a child waiting
		// for memory held by its own ancestors.
		var release func()
		var admission error
		if q.kind == y.ActionCall {
			_, roleErr := researchChildRoleOf(q.childSpec())
			if roleErr != nil {
				admission = roleErr
			} else {
				release, admission = y.ReserveMethodStack()
			}
		}
		work := func() {
			if release != nil {
				release() // The running goroutine is now in host memory.
			}
			results[i] = rt.invoke(ctx, e, role, lineage, q, fan, start, admission)
		}
		if admission != nil || len(reqs) == 1 {
			work()
		} else {
			wg.Go(work)
		}
	}
	wg.Wait()
	var ids []string
	for _, r := range results {
		if r.ReportID != "" && needsMethodJudge(&r) {
			ids = append(ids, r.CastID)
		}
	}
	if len(ids) > 0 {
		rt.enqueueSubCallJudge(firstNonEmpty(e.OwnerID, lineage.ownerID), e.ComputerID, batch, ids, 0)
	}
	return results
}

// Pure evaluation has no judge. Asking a model an unforecasted question
// must not turn into a second provider call, including on a planned boot.
func needsMethodJudge(r *types.InvocationReceipt) bool {
	return r == nil || (r.Error != types.ClosureReasonInterruptedByRestart && (r.Kind == string(y.ActionCall) || (r.Kind == string(y.ActionInfer) && r.WeightZero == "")))
}

// A standing Cast permits a persistent desk to request a scoped method.
// Inside a method only method.* and specifically delegated read capabilities
// survive. Neither act.cast nor an author's capabilities cross this boundary.
func inheritedGrants(ctx context.Context, role string) []string {
	if p := caller(ctx); p != nil {
		return p.grants
	}
	d, ok := deskmanifest.Lookup(role)
	if !ok || !d.HasVerb("Call") {
		return nil
	}
	g := []string{"method.call", "method.infer", "method.eval"}
	for _, name := range []string{"world.read", "texture.search", "system1.call", "captures.read", "evidence.read"} {
		if d.HasGrant(name) {
			g = append(g, name)
		}
	}
	return g
}

func (rt *Runtime) methodGrants(ctx context.Context, e toolregistry.ExecutionContext, role string, q methodRequest, r *types.InvocationReceipt, artifact *methodArtifact) error {
	held := inheritedGrants(ctx, role)
	if caller(ctx) == nil && e.RunRecord != nil && metadataStringValue(e.RunRecord.Metadata, "method_digest") != "" {
		var ceiling []string
		if err := json.Unmarshal([]byte(metadataStringValue(e.RunRecord.Metadata, "method_grants")), &ceiling); err != nil {
			return fmt.Errorf("invalid activation grants")
		}
		held = slices.DeleteFunc(held, func(g string) bool { return !slices.Contains(ceiling, g) })
	}
	if q.kind == y.ActionSystem1 && slices.Contains(held, "system1.call") {
		return nil
	}
	if !slices.Contains(held, "method."+r.Kind) {
		return fmt.Errorf("missing method.%s grant", r.Kind)
	}
	if q.kind == y.ActionEval {
		return nil
	}
	if q.kind == y.ActionInfer {
		if q.ModelClass == "system1" && !slices.Contains(held, "system1.call") {
			return fmt.Errorf("missing system1.call grant")
		}
		return nil
	}
	ceiling := []string{"method.call", "method.eval", "method.infer", "system1.call"}
	switch r.Role {
	case researchWebRole:
		ceiling = append(ceiling, "world.read", "captures.read", "evidence.read")
	case researchTextureRole:
		ceiling = append(ceiling, "texture.search")
	default:
		return fmt.Errorf("unknown method role %q", r.Role)
	}
	requested := q.RequestedGrants
	if requested == nil {
		requested = []string{}
		for _, g := range ceiling {
			if !slices.Contains(held, g) {
				continue
			}
			// Inline methods run with computation only unless a read role
			// was requested. Legacy Research keeps its web default.
			if !q.legacy && (g == "captures.read" || g == "evidence.read") {
				continue
			}
			if !q.legacy && q.Role == "" && !strings.HasPrefix(g, "method.") && g != "system1.call" {
				continue
			}
			if artifact != nil && !slices.Contains(artifact.Grants, g) {
				continue
			}
			requested = append(requested, g)
		}
	}
	grants := []string{}
	for _, g := range requested {
		if !slices.Contains(held, g) || !slices.Contains(ceiling, g) || artifact != nil && !slices.Contains(artifact.Grants, g) {
			return fmt.Errorf("refused grant %q", g)
		}
		if g == "world.read" && hasNonCaptureOwnerPrivate(r.Labels) {
			return fmt.Errorf("owner_private forbids world.read")
		}
		grants = append(grants, g)
	}
	if q.Role == y.ResearchChildTexture && !slices.Contains(grants, "texture.search") || q.Role == y.ResearchChildWeb && !slices.Contains(grants, "world.read") {
		return fmt.Errorf("missing grant for %s", q.Role)
	}
	slices.Sort(grants)
	r.Grants = slices.Compact(grants)
	return nil
}

func (rt *Runtime) invoke(ctx context.Context, e toolregistry.ExecutionContext, role string, lineage researchLineage, q methodRequest, fan researchFanOut, start time.Time, admission error) types.InvocationReceipt {
	ctx, cancel := context.WithDeadline(ctx, methodDeadline(ctx, start, q.DeadlineMs))
	defer cancel()
	parent := caller(ctx)
	deadline, _ := ctx.Deadline()
	r := types.InvocationReceipt{BatchID: fan.id, BatchIndex: fan.index, BatchSize: fan.size, DeadlineUnixMs: deadline.UnixMilli(), InvocationID: uuid.NewString(), ParentInvocationID: e.RunID, MethodRef: q.MethodRef, Kind: string(q.kind), ModelID: q.Model}
	if e.RunRecord != nil {
		r.ActivationMethodDigest = metadataStringValue(e.RunRecord.Metadata, "method_digest")
	}
	if parent != nil {
		r.ActivationMethodDigest = parent.activationDigest
		r.ParentInvocationID = parent.id
	}
	q.Role = strings.TrimSpace(q.Role)
	roleSpec := q.childSpec()
	var err error
	if q.kind == y.ActionCall {
		r.Role, err = researchChildRoleOf(roleSpec)
		if err != nil && q.legacy {
			return types.InvocationReceipt{Error: err.Error(), ModelID: q.Model}
		}
	} else {
		r.Role = r.Kind
	}
	labels, readErr := rt.runLabelsStrict(context.WithoutCancel(ctx), e.OwnerID, e.ComputerID, e.RunID)
	r.Labels = labels.Strings()
	if err == nil {
		err = readErr
	}
	if err == nil {
		err = admission
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && (q.Expect.Weight != nil && (*q.Expect.Weight < 0 || *q.Expect.Weight > 1) || q.Expect.PSuccess != nil && (*q.Expect.PSuccess < 0 || *q.Expect.PSuccess > 1)) {
		err = fmt.Errorf("precommitment values must be in [0,1]")
	}
	if err == nil && (q.DeadlineMs < 0 || strings.TrimSpace(q.Objective) == "") {
		err = fmt.Errorf("objective and nonnegative deadline required")
	}
	rawInputs := q.Inputs
	if q.infer != nil && len(q.infer.Questions) > 0 {
		batch, _ := json.Marshal(q.infer.Questions)
		rawInputs = batch
	}
	inputs, inputErr := normalizedJSON(rawInputs)
	if err == nil {
		err = inputErr
	}
	r.InputDigest = digestText(inputs)
	r.ObjectiveDigest = digestText(strings.Join(strings.Fields(q.Objective), " "))
	r.MethodDigest = digestText(r.Kind + "\x00" + q.MethodRef)
	var artifact *methodArtifact
	if err == nil {
		artifact, err = rt.resolveMethod(ctx, e, role, q, &r)
	}
	if err == nil && q.kind == y.ActionEval {
		r.EvaluatorDigest, err = evaluatorDigest()
	}
	key := causalKey{r.MethodDigest, r.InputDigest, r.ObjectiveDigest}
	// Keep the exact prompt digest in the receipt. For recursion the two
	// spellings of a built-in role name the same operation.
	if q.kind == y.ActionCall && (r.MethodRef == "builtin:method" || r.MethodRef == "builtin:research") {
		key.method = "builtin:" + r.Role
	}
	for prev := parent; err == nil && prev != nil; prev = prev.parent {
		if prev.key == key {
			err = fmt.Errorf("cycle: identical method, inputs and objective")
		}
	}
	if err == nil {
		err = rt.methodGrants(ctx, e, role, q, &r, artifact)
	}
	var selection provideriface.LLMSelection
	var fallbacks []provideriface.LLMSelection
	if err == nil && q.kind != y.ActionEval {
		selection, fallbacks, err = rt.methodSelection(ctx, lineage, q, r.InvocationID)
		if err == nil && q.ModelClass != "system1" {
			r.ModelID, r.Provider = selection.Model, selection.Provider
			r.ModelDigest = digestText(r.Provider + "\x00" + r.ModelID)
		}
	}
	if err == nil && q.kind != y.ActionEval && q.ModelClass != "system1" && rt.provider == nil {
		err = fmt.Errorf("no model provider")
	}
	scope := &invocation{activationDigest: r.ActivationMethodDigest, legacy: q.legacy, id: r.InvocationID, key: key, parent: parent, grants: r.Grants}
	if err == nil && slices.Contains(r.Grants, "texture.search") {
		var end func()
		ctx, end, err = rt.methodTextureLease(ctx, e, lineage, scope)
		if err == nil {
			defer end()
		} else {
			r.Grants = nil
		}
	}
	if err != nil {
		r.Error = err.Error()
	}
	cast, openErr := rt.openChildCast(ctx, e, lineage, roleSpec, r.Role, fan, r.InvocationID, &r)
	if openErr != nil {
		r.Error = openErr.Error()
		r.Partial = true
		r.CastID = ""
		return r
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		switch q.kind {
		case y.ActionCall:
			rt.noteRunChild(e.RunID)
			child, cancelChild := context.WithCancelCause(ctx)
			defer cancelChild(nil)
			scope.cancel = cancelChild
			child = context.WithValue(child, invocationKey{}, scope)
			if inputs != "null" {
				roleSpec.Objective += "\nInputs (JSON): " + inputs
			}
			if artifact != nil {
				roleSpec.Objective = "Method:\n" + artifact.Prompt + "\nObjective:\n" + roleSpec.Objective
			}
			lineage.selection, lineage.fallbacks = selection, fallbacks
			roleSpec.Model = ""
			result := rt.runResearchChildWork(child, e, lineage, roleSpec, r.Role, r.InvocationID)
			r.Output, r.Error = result.Findings, result.Error
			if cause := context.Cause(child); cause != nil {
				err = cause
				r.Output = ""
			}
			if scope.served.Model != "" {
				r.ModelID = scope.served.Model
				r.Provider = firstNonEmpty(scope.served.Provider, r.Provider)
			}
			r.InputTokens, r.OutputTokens, r.CachedTokens = result.InputTokens, result.OutputTokens, result.CachedInputTokens
			if r.Role == researchTextureRole && slices.Contains(r.Grants, "texture.search") {
				rt.taintRun(e.RunID, researchTextureLabels)
			}
		case y.ActionEval:
			err = rt.evalExact(ctx, q.Inputs, &r)
		case y.ActionInfer, y.ActionSystem1:
			err = rt.inferMethod(ctx, e, selection, *q.infer, &r)
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
	}
	if err != nil {
		r.Error = err.Error()
	}
	r.Partial = r.Error != ""
	r.ElapsedMs = time.Since(start).Milliseconds()
	// One unit per processed token plus wall milliseconds, with one
	// dispatch unit even when a local result took less than a millisecond.
	r.ShadowCostUnits = 1 + r.ElapsedMs + int64(r.InputTokens) + int64(r.OutputTokens)
	closing, closeErr := rt.runLabelsStrict(context.WithoutCancel(ctx), e.OwnerID, e.ComputerID, e.RunID)
	if closeErr != nil {
		// No result may leave the broker with uncertain provenance.
		r.Output, r.Error, r.Partial = "", closeErr.Error(), true
		closing = rt.runLabelSet(e.RunID)
	}
	r.Labels = types.NewLabelSet(r.Labels...).Union(closing).Strings()
	if r.ModelID != "" {
		r.ModelDigest = digestText(r.Provider + "\x00" + r.ModelID)
	}
	r.OutputDigest = digestText(r.Output)
	return rt.closeInvocation(ctx, cast, r)
}
