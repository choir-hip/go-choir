package yaegikernel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/types"
)

type MethodExpect struct {
	Questions []types.TypedQuestion `json:"questions,omitempty"`
	PSuccess  *float64              `json:"p_success,omitempty"`
	Weight    *float64              `json:"weight,omitempty"`
}

type MethodSpec struct {
	MethodRef string          `json:"method_ref,omitempty"`
	Objective string          `json:"objective"`
	Inputs    json.RawMessage `json:"inputs,omitempty"`
	Role      string          `json:"role,omitempty"`
	// nil inherits the role ceiling. An explicit empty list delegates nothing.
	RequestedGrants []string     `json:"requested_grants"`
	Model           string       `json:"model,omitempty"`
	ModelClass      string       `json:"model_class,omitempty"`
	DeadlineMs      int64        `json:"deadline_ms,omitempty"`
	Expect          MethodExpect `json:"expect,omitempty"`
}

// ValidateBounds applies the legacy per-child limits without its batch cap.
func (q MethodSpec) ValidateBounds() error {
	if err := researchChildBounds(ResearchChild{Objective: q.Objective, Role: q.Role, Model: q.Model}); err != nil {
		return err
	}
	if len(q.ModelClass) > maxResearchRoleLen {
		return fmt.Errorf("model_class exceeds %d bytes", maxResearchRoleLen)
	}
	for _, g := range q.RequestedGrants {
		if len(g) > maxResearchModelLen {
			return fmt.Errorf("grant exceeds %d bytes", maxResearchModelLen)
		}
	}
	return nil
}

type CallPayload struct {
	Calls []MethodSpec `json:"calls"`
}
type InferRequest struct {
	ModelClass string            `json:"model_class,omitempty"`
	Model      string            `json:"model,omitempty"`
	Prompt     string            `json:"prompt"`
	Inputs     json.RawMessage   `json:"inputs,omitempty"`
	Schema     json.RawMessage   `json:"schema,omitempty"`
	Questions  []System1Question `json:"questions,omitempty"`
	Expect     MethodExpect      `json:"expect,omitempty"`
}
type EvalPayload struct {
	MethodRef string          `json:"method_ref"`
	Inputs    json.RawMessage `json:"inputs"`
}
type WakeRequest struct {
	Reason       string          `json:"reason"`
	Basis        json.RawMessage `json:"basis"`
	AfterSeconds int64           `json:"after_seconds,omitempty"`
	Precommit    MethodExpect    `json:"precommit,omitempty"`
}
type WakeResult struct {
	RecordID string `json:"record_id"`
}

// The same strict decoder is used for cell maps and directly written frames.
func DecodeMethodRequest(raw json.RawMessage, dst any) error {
	if !json.Valid(raw) {
		return fmt.Errorf("invalid method request")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dst)
}
func methodArg(arg, dst any) error {
	b, err := json.Marshal(arg)
	if err != nil {
		return err
	}
	return DecodeMethodRequest(b, dst)
}
func (s *ChoirScope) Call(calls ...any) ([]types.InvocationReceipt, error) {
	return s.CallMethods(calls)
}
func (s *ChoirScope) CallMethods(specs any) ([]types.InvocationReceipt, error) {
	var p CallPayload
	if err := methodArg(specs, &p.Calls); err != nil {
		return nil, err
	}
	var out []types.InvocationReceipt
	err := s.call(ActionCall, p, &out)
	return out, err
}
func (s *ChoirScope) Infer(req any) (types.InvocationReceipt, error) {
	var p InferRequest
	var out types.InvocationReceipt
	if err := methodArg(req, &p); err != nil {
		return out, err
	}
	err := s.call(ActionInfer, p, &out)
	return out, err
}
func (s *ChoirScope) Eval(methodRef string, inputs any) (types.InvocationReceipt, error) {
	var out types.InvocationReceipt
	b, err := json.Marshal(inputs)
	if err == nil {
		err = s.call(ActionEval, EvalPayload{MethodRef: methodRef, Inputs: b}, &out)
	}
	return out, err
}
func (s *ChoirScope) Wake(req any) (WakeResult, error) {
	var p WakeRequest
	var out WakeResult
	if err := methodArg(req, &p); err != nil {
		return out, err
	}
	err := s.call(ActionWake, p, &out)
	return out, err
}

// Ephemeral workers receive only the host's intersection. Their static
// role has no authority to call a model or spawn another worker on its own.
func MethodFrameAllowed(role string, epoch uint64, grants []string, action BrokerAction) bool {
	if role != SessionRoleResearchWeb && role != SessionRoleResearchTexture || grants == nil {
		return deskmanifest.FrameAllowedAt(role, epoch, string(action))
	}
	switch action {
	case ActionCall, ActionInfer, ActionEval:
		return slices.Contains(grants, "method."+string(action))
	case ActionSystem1:
		return slices.Contains(grants, "system1.call")
	}
	d, ok := deskmanifest.LookupAt(role, epoch)
	if !ok {
		return false
	}
	for _, v := range d.Verbs {
		a, _, _ := deskmanifest.VerbAction(v)
		g, _ := deskmanifest.VerbGrant(v)
		if a == string(action) && slices.Contains(grants, g) {
			return true
		}
	}
	return false
}

func (s *ChoirScope) bindMethod(grants []string) {
	if grants == nil || (s.desk != SessionRoleResearchWeb && s.desk != SessionRoleResearchTexture) {
		return
	}
	s.methodGrants = grants
	// Deliberately drop the baseline ReadFile and ListDir actions.
	// The working directory belongs to the caller. Neither read role
	// delegates access to that root through its method grants.
	s.actions = nil
	for _, a := range FrameBoundaryActions {
		if MethodFrameAllowed(s.desk, 0, grants, a) {
			s.actions = append(s.actions, a)
		}
	}
	s.reissueHandle()
}

type SaveMethodRequest struct {
	Name     string   `json:"name"`
	Previous string   `json:"previous,omitempty"`
	Prompt   string   `json:"prompt,omitempty"`
	Exact    string   `json:"exact,omitempty"`
	Grants   []string `json:"grants,omitempty"`
}
type ReadMethodRequest struct {
	Name   string `json:"name"`
	Digest string `json:"digest,omitempty"`
}

func (s *ChoirScope) SaveMethod(name string, revision any) (types.DeskMethod, error) {
	var p SaveMethodRequest
	var out types.DeskMethod
	if err := methodArg(revision, &p); err != nil {
		return out, err
	}
	if p.Name != "" {
		return out, fmt.Errorf("pass name separately")
	}
	p.Name = name
	err := s.call(ActionSaveMethod, p, &out)
	return out, err
}
func (s *ChoirScope) ReadMethod(name string, digest ...string) (types.DeskMethod, error) {
	p := ReadMethodRequest{Name: name}
	var out types.DeskMethod
	if len(digest) > 1 {
		return out, fmt.Errorf("expected at most one digest")
	}
	if len(digest) == 1 {
		p.Digest = digest[0]
	}
	err := s.call(ActionReadMethod, p, &out)
	return out, err
}
