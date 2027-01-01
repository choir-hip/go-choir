package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/modelcatalog"
	"github.com/yusefmosiah/go-choir/internal/modelpolicy"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	y "github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func (rt *Runtime) methodSelection(ctx context.Context, lineage researchLineage, q methodRequest, id string) (provideriface.LLMSelection, []provideriface.LLMSelection, error) {
	var sel provideriface.LLMSelection
	var fallbacks []provideriface.LLMSelection
	var err error
	if q.Model != "" && q.ModelClass != "" {
		return sel, nil, fmt.Errorf("choose model or model_class")
	}
	switch q.ModelClass {
	case "system1":
		// A bound decision judge answers closed questions through System1.Ask.
		// It has no text-model selection or generic fallback chain.
		if q.kind == y.ActionCall {
			return sel, nil, fmt.Errorf("system1 requires Infer with closed questions")
		}
		if rt.candidateJudge == nil {
			return sel, nil, fmt.Errorf("no decision model is bound on this computer")
		}
		return sel, nil, nil
	case "on_device":
		// The guest has no local inference binding. A catalog entry alone
		// cannot authorize sending a local-only prompt through the gateway.
		return sel, nil, fmt.Errorf("no local on_device provider bound")
	case "cheap", "frontier", "":
		if q.ModelClass == "" && !(q.legacy && q.Model == "" && lineage.selection.Model == "") {
			sel, fallbacks, err = rt.researchChildSelection(ctx, lineage, q.Model, id)
			break
		}
		// Prefer a computer's named class pool. Otherwise use the computer's
		// verifier for small judgments and management for frontier work.
		manager := rt.modelPolicy
		if manager == nil {
			manager = modelpolicy.NewManager(modelpolicy.ManagerConfig{})
		}
		policy, _ := manager.Load(ctx, lineage.ownerID) // last valid or platform fallback
		role := deskmanifest.ResearcherName()
		if q.ModelClass == "cheap" {
			role = modelpolicy.VerifierRole
		}
		if q.ModelClass == "frontier" {
			role = deskmanifest.AdmitterName()
		}
		spec := policy.Resolve(role)
		if q.ModelClass != "" && policy.HasPool(q.ModelClass) {
			spec.Provider = ""
			spec.Model = modelcatalog.PoolSpecPrefix + q.ModelClass
		}
		var assignment string
		sel, fallbacks, assignment = policy.Assign(spec, id)
		if assignment == modelpolicy.AssignmentUnknownPool {
			return sel, nil, fmt.Errorf("unknown method model pool")
		}
	default:
		return sel, nil, fmt.Errorf("unknown model_class %q", q.ModelClass)
	}
	if err != nil {
		return sel, nil, err
	}
	for _, candidate := range append([]provideriface.LLMSelection{sel}, fallbacks...) {
		if candidate.Provider == "on_device" {
			return sel, nil, fmt.Errorf("no local on_device provider bound")
		}
		if _, ok := modelcatalog.Lookup(candidate.Provider, candidate.Model); !ok {
			return sel, nil, fmt.Errorf("model not in catalog: %s/%s", candidate.Provider, candidate.Model)
		}
	}
	return sel, fallbacks, nil
}

func (rt *Runtime) inferMethod(ctx context.Context, e toolregistry.ExecutionContext, sel provideriface.LLMSelection, p y.InferRequest, r *types.InvocationReceipt) error {
	if p.ModelClass == "on_device" || sel.Provider == "on_device" {
		return fmt.Errorf("no local on_device provider bound")
	}
	if p.ModelClass == "system1" {
		if p.Model != "" || len(p.Schema) > 0 {
			return fmt.Errorf("system1 requires closed questions, not a text model or schema")
		}
		if len(p.Inputs) > 0 {
			if len(p.Questions) > 0 {
				return fmt.Errorf("pass a single batch of questions")
			}
			if err := y.DecodeMethodRequest(p.Inputs, &p.Questions); err != nil {
				return err
			}
		}
		if prefix := strings.TrimSpace(p.Prompt); prefix != "" {
			for i := range p.Questions {
				p.Questions[i].Text = prefix + "\n" + p.Questions[i].Text
			}
		}
		qs, err := y.ValidateSystem1Questions(p.Questions)
		if err != nil {
			return err
		}
		if err := rt.methodQuestions(ctx, e, qs); err != nil {
			return err
		}
		raw, err := rt.System1().Ask(ctx, e, e.OwnerID, e.ComputerID, system1Ask{questions: qs, meter: r})
		r.Output = string(raw)
		return err
	}
	if len(p.Questions) > 0 {
		return fmt.Errorf("closed questions require system1")
	}
	var schema methodSchema
	system := "Return the requested text. No tools are available."
	if len(p.Schema) > 0 {
		if err := y.DecodeMethodRequest(p.Schema, &schema); err != nil {
			return err
		}
		if err := schema.check(); err != nil {
			return err
		}
		system = "Return only JSON matching this schema: " + string(p.Schema)
	}
	prompt := p.Prompt
	if len(p.Inputs) > 0 {
		inputs, err := normalizedJSON(p.Inputs)
		if err != nil {
			return err
		}
		prompt += "\nInputs (JSON): " + inputs
	}
	raw, _ := json.Marshal(map[string]any{"role": "user", "content": []map[string]string{{"type": "text", "text": prompt}}})
	provider := toolregistry.AsToolLoopProvider(rt.provider)
	if provider == nil {
		return fmt.Errorf("model provider unavailable")
	}
	// Keep conversation identity per invocation, but reuse the desk's prefix.
	var deskAgentID string
	if e.RunRecord != nil {
		deskAgentID = e.RunRecord.AgentID
	}
	var scope string
	if agent := firstNonEmpty(e.AgentID, deskAgentID); agent != "" {
		scope = e.OwnerID + "\x00" + e.ComputerID + "\x00" + agent
	}
	res, err := provider.CallWithTools(ctx, provideriface.ToolLoopRequest{
		ConversationID: "infer:" + r.InvocationID,
		CacheKey:       toolregistry.PromptCacheKey("infer", scope, system, nil),
		Provider:       sel.Provider, Model: sel.Model, ReasoningEffort: sel.ReasoningEffort,
		System: system, Messages: []json.RawMessage{raw}, MaxTokens: provideriface.MaxOutputTokensForSelection(sel),
	})
	if res == nil {
		if err != nil {
			return err
		}
		return fmt.Errorf("empty model response")
	}
	r.InputTokens, r.OutputTokens, r.CachedTokens = res.Usage.InputTokens, res.Usage.OutputTokens, res.Usage.CachedInputTokens
	r.ModelID = firstNonEmpty(res.Model, sel.Model)
	r.Output = res.Text
	if err != nil {
		return err
	}
	if len(res.ToolCalls) > 0 || res.StopReason == "tool_use" || res.StopReason == "max_tokens" {
		return fmt.Errorf("incomplete inference: %s", res.StopReason)
	}
	if len(p.Schema) > 0 {
		var v any
		if json.Unmarshal([]byte(r.Output), &v) != nil || !schema.accepts(v) {
			r.Output = ""
			return fmt.Errorf("answer does not match schema")
		}
	}
	return nil
}

// No network references, coercion or silently ignored constraints.
type methodSchema struct {
	Type       string                  `json:"type"`
	Properties map[string]methodSchema `json:"properties,omitempty"`
	Required   []string                `json:"required,omitempty"`
	Additional *bool                   `json:"additionalProperties,omitempty"`
	Items      *methodSchema           `json:"items,omitempty"`
}

func (s methodSchema) check() error {
	if s.Type != "object" && (s.Properties != nil || s.Required != nil || s.Additional != nil) || s.Type != "array" && s.Items != nil {
		return fmt.Errorf("schema fields do not match type")
	}
	switch s.Type {
	case "object":
		for _, sub := range s.Properties {
			if err := sub.check(); err != nil {
				return err
			}
		}
	case "array":
		if s.Items != nil {
			return s.Items.check()
		}
	case "integer", "number", "string", "boolean", "null":
	default:
		return fmt.Errorf("unsupported schema type %q", s.Type)
	}
	return nil
}
func (s methodSchema) accepts(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		if s.Type != "object" {
			return false
		}
		for _, k := range s.Required {
			if _, ok := x[k]; !ok {
				return false
			}
		}
		for k, item := range x {
			sub, ok := s.Properties[k]
			if ok && !sub.accepts(item) || !ok && s.Additional != nil && !*s.Additional {
				return false
			}
		}
		return true
	case []any:
		if s.Type != "array" {
			return false
		}
		if s.Items != nil {
			for _, item := range x {
				if !s.Items.accepts(item) {
					return false
				}
			}
		}
		return true
	case bool:
		return s.Type == "boolean"
	case string:
		return s.Type == "string"
	case float64:
		return s.Type == "number" || s.Type == "integer" && math.Trunc(x) == x
	default:
		return v == nil && s.Type == "null"
	}
}

// Captures are a separate read capability even inside a System 1 request.
func (rt *Runtime) methodQuestions(ctx context.Context, e toolregistry.ExecutionContext, qs []y.System1Question) error {
	for _, q := range qs {
		for _, ref := range q.ContextRefs {
			if strings.HasPrefix(ref, y.System1TextRefPrefix) {
				continue
			}
			if p := caller(ctx); p != nil && !slices.Contains(p.grants, "captures.read") {
				return fmt.Errorf("missing captures.read grant")
			}
			rt.taintRun(e.RunID, captureReadLabels)
		}
	}
	return nil
}
