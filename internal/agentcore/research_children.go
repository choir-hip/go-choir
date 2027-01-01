package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/lease"
	"github.com/yusefmosiah/go-choir/internal/modelcatalog"
	"github.com/yusefmosiah/go-choir/internal/modelpolicy"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// The research desk's fan-out (plan MA4.6, section 8.6). A choir.Research
// child runs as one of two roles, each a narrowing of the research desk's
// grants (deskmanifest): research_web holds world.read and no lease, so no
// owner-private Texture text reaches the child that reads the web;
// research_texture holds only SearchTexture, under the texture.search lease
// the Texture custodian issues it for its call, and has no outbound channel.
// The parent writes every objective from its own context before any child
// runs, and receives only the children's Reports.

// The two child roles, in the kernel's spelling.
const (
	researchWebRole     = yaegikernel.SessionRoleResearchWeb
	researchTextureRole = yaegikernel.SessionRoleResearchTexture
)

// researchTextureLabels are the labels a Texture child's findings carry: the
// Texture custodian's search snippets (store.TextureSearchUnderLease).
var researchTextureLabels = types.NewLabelSet(store.TextureSearchLabel())

// researchChildRoleOf is the session role a child spec names: the callee of
// the Cast each child call is (subcall_record.go). An unknown role is refused,
// never run as a web child.
func researchChildRoleOf(spec yaegikernel.ResearchChild) (string, error) {
	switch strings.TrimSpace(spec.Role) {
	case "", yaegikernel.ResearchChildWeb:
		return researchWebRole, nil
	case yaegikernel.ResearchChildTexture:
		return researchTextureRole, nil
	}
	return "", fmt.Errorf("choir.Research: child role %q is not %q or %q", spec.Role, yaegikernel.ResearchChildWeb, yaegikernel.ResearchChildTexture)
}

// researchChildPreamble is prepended to the research desk prompt for a child
// activation. It states the child's job, not a procedure.
var researchChildPreamble = map[string]string{
	researchWebRole:     `You are a web child of a parent research desk, working on one objective. Do this objective's work yourself with the read-only world verbs. You cannot search the owner's own stories, report, message or write: whatever you end your turn with is returned to the parent as your Report. Investigate the objective deeply, then end with your findings: each claim with its date and source URL, and what remains uncertain.`,
	researchTextureRole: `You are the Texture child of a parent research desk, working on one objective. Your only observation beyond reading your own session is choir.SearchTexture(query, limit), the Texture custodian's guarded search of the owner's own stories: ranked refs with short snippets, never a whole document. You cannot reach the web, report, message or write: whatever you end your turn with is returned to the parent as your Report, labelled as the owner's private text. Search with several wordings, then end with your findings: each claim with the story ref it comes from, and what the owner's stories do not cover. The world verbs and the research procedure in the prompt below are not yours; ignore them.`,
}

// The legacy wire promised a finite window even when the caller had none.
var researchCallWindow = 10 * time.Minute

type researchLineageKey struct{}

// researchLineage is what a child inherits from the research run at the
// root of its tree: the owner's prompt identity and the model selection
// children default to.
type researchLineage struct {
	// channelID is the story the research tree's root run serves; a child runs
	// with no channel of its own, so its searches' leads are filed under this.
	channelID string
	ownerID   string
	selection provideriface.LLMSelection
	fallbacks []provideriface.LLMSelection
}

func researchLineageFrom(ctx context.Context, execCtx toolregistry.ExecutionContext) researchLineage {
	if lineage, ok := ctx.Value(researchLineageKey{}).(researchLineage); ok {
		return lineage
	}
	lineage := researchLineage{ownerID: execCtx.OwnerID, channelID: strings.TrimSpace(execCtx.ChannelID)}
	if execCtx.RunRecord != nil {
		lineage.selection = provideriface.ResolvedLLMConfigFromMetadata(execCtx.RunRecord.Metadata)
		lineage.fallbacks = provideriface.FallbackLLMConfigsFromMetadata(execCtx.RunRecord.Metadata, lineage.selection)
		if lineage.ownerID == "" {
			lineage.ownerID = execCtx.RunRecord.OwnerID
		}
	}
	return lineage
}

// Research is the compatibility spelling of Call with a read role.
func (rt *Runtime) runResearchChildren(ctx context.Context, parent toolregistry.ExecutionContext, payload json.RawMessage) (json.RawMessage, error) {
	var req yaegikernel.ResearchPayload
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, fmt.Errorf("research: decode children: %w", err)
	}
	if len(req.Children) == 0 {
		return nil, fmt.Errorf("research: no children")
	}
	// The cell's SDK checks the children too, but a cell can write a frame
	// without it: the host bounds every child before any runs (MA6.3).
	if err := yaegikernel.ResearchChildrenBounds(req.Children); err != nil {
		return nil, err
	}
	if rt == nil || rt.provider == nil {
		return nil, fmt.Errorf("research: no model provider on this computer")
	}
	ctx, cancel := context.WithTimeout(ctx, researchCallWindow)
	defer cancel()
	start := time.Now()
	methods := make([]methodRequest, len(req.Children))
	for i, spec := range req.Children {
		methods[i] = researchMethod(spec)
	}
	receipts := rt.methodBatch(ctx, parent, deskmanifest.ResearcherName(), methods)
	results := make([]yaegikernel.ResearchChildResult, len(receipts))
	for i, r := range receipts {
		results[i] = researchResult(req.Children[i], r)
	}
	log.Print(researchTreeSpendLine(parent.RunID, results, time.Since(start)))
	return json.Marshal(results)
}

// researchTreeSpendLine is one research tree's spending: its children's
// token totals, summed. It is tracked, never capped (owner: track spending,
// don't cap; DEC-07, docs/design/agent-tree-budgets-2026-10-21.md).
func researchTreeSpendLine(root string, results []yaegikernel.ResearchChildResult, elapsed time.Duration) string {
	var errs, in, out, cached int
	for _, r := range results {
		if r.Error != "" {
			errs++
		}
		in += r.InputTokens
		out += r.OutputTokens
		cached += r.CachedInputTokens
	}
	return fmt.Sprintf("research tree: root=%s children=%d errors=%d input_tokens=%d output_tokens=%d cached_input_tokens=%d duration_ms=%d",
		root, len(results), errs, in, out, cached, elapsed.Milliseconds())
}

// researchFanOut names one choir.Research call's fan-out and a child's place
// in it.
type researchFanOut struct {
	id    string
	index int
	size  int
}

func researchMethod(spec yaegikernel.ResearchChild) methodRequest {
	return methodRequest{kind: yaegikernel.ActionCall, legacy: true, MethodSpec: yaegikernel.MethodSpec{Objective: spec.Objective, Model: spec.Model, Role: spec.Role,
		Expect: yaegikernel.MethodExpect{Questions: spec.Questions, PSuccess: spec.PSuccess, Weight: spec.Weight}}}
}
func researchResult(spec yaegikernel.ResearchChild, r types.InvocationReceipt) yaegikernel.ResearchChildResult {
	return yaegikernel.ResearchChildResult{Objective: spec.Objective, Model: r.ModelID, Role: r.Role, Findings: r.Output, Error: r.Error, DurationMs: r.ElapsedMs, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, CachedInputTokens: r.CachedTokens, CastID: r.CastID, ReportID: r.ReportID, WeightZero: r.WeightZero}
}

func (rt *Runtime) runResearchChild(ctx context.Context, parent toolregistry.ExecutionContext, lineage researchLineage, spec yaegikernel.ResearchChild, fan researchFanOut) yaegikernel.ResearchChildResult {
	return researchResult(spec, rt.invoke(ctx, parent, deskmanifest.ResearcherName(), lineage, researchMethod(spec), fan, time.Now(), nil))
}

const methodPrompt = "Execute the caller's objective. Use the granted read and computation verbs in desk_go_eval as needed. Return your result directly. You cannot write, send, cast or wake. Delegated grants: "

func (rt *Runtime) runResearchChildWork(ctx context.Context, parent toolregistry.ExecutionContext, lineage researchLineage, spec yaegikernel.ResearchChild, role, childKey string) yaegikernel.ResearchChildResult {
	start := time.Now()
	result := yaegikernel.ResearchChildResult{Objective: spec.Objective, Role: role}
	selection, fallbacks, err := rt.researchChildSelection(ctx, lineage, spec.Model, childKey)
	if err != nil {
		result.Model = spec.Model
		result.Error = err.Error()
		return result
	}
	result.Model = selection.Model
	childExec := parent
	childExec.RunRecord = nil
	childExec.ChannelID = ""
	childExec.ToolCallID = ""
	childExec.Profile = deskmanifest.ResearcherName()
	childExec.Role = role
	share := methodDeadline(ctx, time.Now(), 0)
	ctx, cancel := context.WithDeadline(ctx, share)
	defer cancel()
	childCtx := context.WithValue(ctx, researchLineageKey{}, researchLineage{ownerID: lineage.ownerID, channelID: lineage.channelID, selection: selection, fallbacks: fallbacks})
	childCtx = toolregistry.WithExecutionContext(childCtx, childExec)
	// MA3.3: the child reads as the desk it runs as, not as its parent; the
	// web child holds no lease, and the Texture child holds only its own.
	childCtx = researchChildReadContext(childCtx, childExec.Profile)
	if role == researchTextureRole && slices.Contains(childGrants(ctx), "texture.search") {
		childCtx = objectgraph.WithLeases(withDeskReader(childCtx, researchTextureRole), rt.leaseAuthority(), parent.RunID)
	}
	workers := newResearchChildDeskWorkers(role, childKey)
	defer workers.release(deskWorkerActivationID(childExec))
	registry, err := toolregistry.NewToolRegistryWithTools(newDeskGoEvalTool(rt, workers, role))
	if err != nil {
		result.Error = err.Error()
		return result
	}
	objectiveText := spec.Objective
	systemPrompt := methodPrompt + strings.Join(childGrants(ctx), ", ")
	if scope := caller(ctx); scope == nil || scope.legacy {
		systemPrompt, err = rt.researchChildSystemPrompt(lineage.ownerID, role)
		if err != nil {
			result.Error = err.Error()
			return result
		}
		if lessonsBlock, lessonLabels := rt.worldMachineChildLessonsPrompt(childCtx, lineage.ownerID, parent.ComputerID, wmAuthorEntityID(parent.RunRecord, parent.Profile, parent.AgentID), "desk:"+role); lessonsBlock != "" {
			objectiveText = lessonsBlock + "\n" + objectiveText
			if len(lessonLabels) > 0 {
				rt.taintRun(childExec.RunID, lessonLabels)
			}
		}
	}
	userMsg, _ := json.Marshal(map[string]any{
		"role":    "user",
		"content": []any{map[string]string{"type": "text", "text": objectiveText}},
	})
	// A child is not a run: its one durable line is the models it served,
	// written on the parent run under the child's role so the
	// parent's document reads them (review r1, B2).
	childEmit := rt.researchChildServedEmitter(ctx, parent, role)
	provider := toolregistry.AsToolLoopProvider(rt.provider)
	text, usage, loopErr := toolregistry.RunToolLoop(childCtx, provider, registry,
		[]json.RawMessage{runContextMessage(time.Now(), researchChildTime(share)), userMsg}, systemPrompt,
		provideriface.MaxInteractiveOutputTokensForSelection(selection, deskmanifest.ResearcherName()),
		childEmit, nil, toolregistry.WithToolLoopLLMConfig(selection),
		toolregistry.WithToolLoopFallbackLLMConfigs(fallbacks),
		// OpenCode refuses a call without a conversation id; each child is
		// its own provider conversation.
		toolregistry.WithToolLoopConversationID("research-child:"+childKey),
		// Siblings of one role share one system prompt and tools, so they
		// share one cache thread under their parent desk.
		toolregistry.WithToolLoopPromptCache(researchChildCacheScope(parent, role)),
		// A child gets the same quota machinery as a run: the computer's
		// shared ledger, its continuation chain, and a visible incident
		// keyed by the child (never the parent's run).
		toolregistry.WithQuotaLedger(&rt.quotaLedger),
		toolregistry.WithProviderIncident(rt.providerQuotaIncidentHookFor(lineage.ownerID, parent.ComputerID, "research-child:"+childKey, parent.AgentID, "research child "+childKey, nil)),
		toolregistry.WithContinuationChain(rt.quotaContinuationChainFor(lineage.ownerID)))
	result.Findings = strings.TrimSpace(text)
	result.InputTokens, result.OutputTokens, result.CachedInputTokens = usage.InputTokens, usage.OutputTokens, usage.CachedInputTokens
	if loopErr != nil {
		result.Error = loopErr.Error()
	}
	result.DurationMs = time.Since(start).Milliseconds()
	log.Printf("research child: root=%s role=%s model=%s duration_ms=%d input_tokens=%d output_tokens=%d findings_chars=%d error=%q",
		childExec.RunID, role, selection.Model, result.DurationMs, usage.InputTokens, usage.OutputTokens, len(result.Findings), result.Error)
	return result
}

// researchChildServedEmitter forwards a child's model.served line to its
// parent run, under the child's role; every other child event is dropped.
func (rt *Runtime) researchChildServedEmitter(ctx context.Context, parent toolregistry.ExecutionContext, role string) func(types.EventKind, string, json.RawMessage) {
	return func(kind types.EventKind, _ string, payload json.RawMessage) {
		if kind != types.EventModelServed {
			return
		}
		var rec types.ModelServedRecord
		if json.Unmarshal(payload, &rec) != nil {
			return
		}
		if scope := caller(ctx); scope != nil && len(rec.Models) > 0 {
			scope.served = rec.Models[len(rec.Models)-1]
		}
		rec.Role = role
		raw, err := json.Marshal(rec)
		if err != nil {
			return
		}
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil {
			return
		}
		rt.recordDeskEvent(context.WithoutCancel(ctx), parent, types.EventModelServed, m)
	}
}

// researchChildTime tells the child how long it has. It is per child and
// to the second, so it rides the child's run-context turn, never its system
// prompt (B3, docs/problems/prompt-cache-breaks-across-turns-2026-10-14.md).
func researchChildTime(deadline time.Time) string {
	return fmt.Sprintf("You have about %s for this objective; findings you have not returned by then are lost.", time.Until(deadline).Round(time.Second))
}

// researchChildSystemPrompt is every child's stable system prompt: its role's
// preamble and the research desk's prompt, byte-identical across children of
// one role, parents and time.
func (rt *Runtime) researchChildSystemPrompt(ownerID, role string) (string, error) {
	preamble, ok := researchChildPreamble[role]
	if !ok {
		return "", fmt.Errorf("choir.Research: no child role %q", role)
	}
	rolePrompt, err := rt.systemPromptForRun(&types.RunRecord{OwnerID: ownerID, AgentProfile: deskmanifest.ResearcherName(), AgentRole: deskmanifest.ResearcherName()})
	if err != nil {
		return "", err
	}
	return preamble + "\n\nUse choir.Call for smaller objectives, choir.Eval for pinned pure methods and choir.Infer for model calls when granted. Return your result directly.\n\n" + rolePrompt, nil
}

// researchChildCacheScope is the cache thread research children of one role
// share: the parent desk's agent on its computer.
func researchChildCacheScope(parent toolregistry.ExecutionContext, role string) (label, scope string) {
	agentID := strings.TrimSpace(parent.AgentID)
	if agentID == "" {
		return "", ""
	}
	return role, strings.TrimSpace(parent.OwnerID) + "\x00" + strings.TrimSpace(parent.ComputerID) + "\x00" + agentID + "\x00" + role
}

// researchChildSelection resolves a child's model: the caller's own when
// none is named; a role name means that role's spec; "pool:<name>" is
// assigned per child like any thread; a model ID ("model" or
// "provider/model") must be in the host catalog, which is the authority for
// what can be called (docs/model-pools-design-2026-10-12.md). It returns the
// failover order after the chosen model.
func (rt *Runtime) researchChildSelection(ctx context.Context, lineage researchLineage, model, childKey string) (provideriface.LLMSelection, []provideriface.LLMSelection, error) {
	inherited := lineage.selection
	model = strings.TrimSpace(model)
	if model == "" || model == inherited.Model {
		return inherited, lineage.fallbacks, nil
	}
	var policy modelpolicy.Policy
	if rt.modelPolicy != nil {
		// An invalid policy file still yields the last valid or platform policy.
		policy, _ = rt.modelPolicy.Load(ctx, lineage.ownerID)
	}
	assign := func(selection provideriface.LLMSelection) (provideriface.LLMSelection, []provideriface.LLMSelection, error) {
		chosen, fallbacks, assignment := policy.Assign(selection, childKey)
		if assignment == modelpolicy.AssignmentUnknownPool {
			return inherited, lineage.fallbacks, fmt.Errorf("research: model policy names unknown pool %q", strings.TrimPrefix(selection.Model, modelcatalog.PoolSpecPrefix))
		}
		chosen.Source = "research_child"
		return chosen, fallbacks, nil
	}
	if _, ok := policy.Roles[model]; ok {
		return assign(policy.Resolve(model))
	}
	if strings.HasPrefix(model, modelcatalog.PoolSpecPrefix) {
		if policy.HasPool(strings.TrimPrefix(model, modelcatalog.PoolSpecPrefix)) {
			return assign(provideriface.LLMSelection{Model: model, ReasoningEffort: inherited.ReasoningEffort})
		}
	}
	providerName, modelID := "", model
	if slash := strings.Index(model, "/"); slash > 0 {
		providerName, modelID = model[:slash], model[slash+1:]
	}
	ids := make([]string, 0)
	for _, info := range modelcatalog.SupportedModels() {
		if info.ID == modelID && (providerName == "" || info.Provider == providerName) {
			return assign(provideriface.LLMSelection{Provider: info.Provider, Model: info.ID, ReasoningEffort: inherited.ReasoningEffort})
		}
		ids = append(ids, info.Provider+"/"+info.ID)
	}
	return inherited, lineage.fallbacks, fmt.Errorf("research: model %q is not in the catalog; use a role name such as %q, %q, or one of: %s", model, deskmanifest.ResearcherName(), modelcatalog.PoolSpecPrefix+modelcatalog.DefaultPool, strings.Join(ids, ", "))
}

// researchChildReadContext is the reading identity of a research child: the
// desk it runs as, and no lease. The child shares its parent's run id and so
// would read the parent's leases; a web-capable child must not hold
// owner-private Texture text (MA3.7c, MA4.6).
func researchChildReadContext(ctx context.Context, profile string) context.Context {
	return objectgraph.WithoutLeases(withDeskReader(ctx, profile))
}

// researchTextureChildContext is the Texture child's reading identity: the
// research_texture role as reader, holding the texture.search lease the
// Texture custodian issues it for this one child call (bound to the parent's
// run, which the child works for). The lease is the child's alone: the
// research desk reads as itself and the web child as research with no lease,
// so neither is admitted by it. end revokes it when the child ends; the
// parent run's end, or a restart, ends it too.
func (rt *Runtime) researchTextureChildContext(ctx context.Context, parent toolregistry.ExecutionContext, lineage researchLineage, childKey string, scope ...*invocation) (context.Context, func(), error) {
	if rt.leases == nil {
		return nil, nil, fmt.Errorf("choir.Research: a Texture child needs the lease service, and this computer has none")
	}
	runID := strings.TrimSpace(parent.RunID)
	owner := firstNonEmpty(parent.OwnerID, lineage.ownerID)
	granted, err := rt.leases.IssueTextureSearch(ctx, owner, strings.TrimSpace(parent.ComputerID), runID, researchTextureRole+":"+childKey)
	if err != nil {
		return nil, nil, fmt.Errorf("choir.Research: the Texture custodian did not issue texture.search: %w", err)
	}
	if len(scope) > 0 {
		scope[0].leaseID = granted.LeaseID
	}
	end := func() {
		if err := rt.leases.End(context.WithoutCancel(ctx), granted.LeaseID, "research Texture child ended"); err != nil {
			log.Printf("choir.Research: end the texture.search lease %s: %v", granted.LeaseID, err)
		}
	}
	leased := objectgraph.WithLeases(withDeskReader(ctx, researchTextureRole), rt.leaseAuthority(), runID)
	return leased, end, nil
}

// textureSearchEgress serves choir.SearchTexture: the Texture custodian's
// guarded search (store.TextureSearchUnderLease), ranked refs with bounded
// snippets labelled owner_private:texture and never a body. It is served only
// under a texture.search lease the calling context holds, which only the
// research desk's Texture child is issued (researchTextureChildContext); any
// other caller is refused by the custodian.
func (rt *Runtime) textureSearchEgress(ctx context.Context, exec toolregistry.ExecutionContext, payload json.RawMessage) (json.RawMessage, error) {
	if rt.store == nil {
		return nil, fmt.Errorf("texture_search: no store on this computer")
	}
	var req yaegikernel.TextureSearchPayload
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, fmt.Errorf("texture_search: decode: %w", err)
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return nil, fmt.Errorf("texture_search: query is required")
	}
	owner := strings.TrimSpace(exec.OwnerID)
	if owner == "" && exec.RunRecord != nil {
		owner = strings.TrimSpace(exec.RunRecord.OwnerID)
	}
	if owner == "" {
		return nil, fmt.Errorf("texture_search: the call carries no owner")
	}
	hits, err := rt.store.TextureSearchUnderLease(ctx, owner, query, req.Limit)
	if err != nil {
		return nil, fmt.Errorf("texture_search: %w", err)
	}
	if hits == nil {
		hits = []store.TextureSearchHit{}
	}
	return json.Marshal(map[string]any{"results": hits, "count": len(hits), "query": query})
}

// A descendant borrows the same live lease. Revocation cannot be undone
// by asking for a new nested activation.
func (rt *Runtime) methodTextureLease(ctx context.Context, e toolregistry.ExecutionContext, l researchLineage, scope *invocation) (context.Context, func(), error) {
	if scope.parent != nil {
		if !rt.methodLeaseLive(e, scope.parent.leaseID) {
			return ctx, nil, fmt.Errorf("texture.search lease expired")
		}
		scope.leaseID = scope.parent.leaseID
		return ctx, func() {}, nil
	}
	leased, end, err := rt.researchTextureChildContext(ctx, e, l, scope.id, scope)
	if err != nil {
		return ctx, nil, err
	}
	return leased, end, nil
}
func (rt *Runtime) methodLeaseLive(e toolregistry.ExecutionContext, id string) bool {
	if rt.leases == nil || id == "" {
		return false
	}
	for _, l := range rt.leases.Live(e.OwnerID) {
		if l.LeaseID == id && l.ComputerID == e.ComputerID && l.HolderRunID == e.RunID && slices.Contains(l.Scope.Grants, lease.GrantTextureSearch) && (l.ExpiresAt.IsZero() || time.Now().Before(l.ExpiresAt)) {
			return true
		}
	}
	return false
}
func (rt *Runtime) checkInvocationRead(ctx context.Context, e toolregistry.ExecutionContext, a yaegikernel.BrokerAction) error {
	p := caller(ctx)
	if p == nil {
		return nil
	}
	switch a {
	case yaegikernel.ActionTextureSearch:
		if !rt.methodLeaseLive(e, p.leaseID) {
			return fmt.Errorf("texture.search lease expired")
		}
	case yaegikernel.ActionRead, yaegikernel.ActionSearchStart:
		labels, err := rt.runLabelsStrict(ctx, e.OwnerID, e.ComputerID, e.RunID)
		if err != nil {
			return err
		}
		if hasNonCaptureOwnerPrivate(labels) {
			return fmt.Errorf("owner_private forbids world.read")
		}
	}
	return nil
}
