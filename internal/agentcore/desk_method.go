package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/deskprogram"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	y "github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

type investigationLabelsKey struct{}

var methodName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,63}$`)
var methodPin = regexp.MustCompile(`^[0-9a-f]{64}$`)

func methodStoreContext(ctx context.Context) context.Context {
	return objectgraph.WithWriter(objectgraph.WithReader(ctx, objectgraph.WriterKernel), objectgraph.WriterKernel)
}

func (rt *Runtime) deskMethodEgress(ctx context.Context, role string, e toolregistry.ExecutionContext, action y.BrokerAction, raw json.RawMessage) (json.RawMessage, error) {
	desk := deskAgentForCursor(e)
	if caller(ctx) != nil || !validWakeInbox(role, e.OwnerID, desk) || desk != e.AgentID || strings.ContainsAny(desk, "@#") {
		return nil, fmt.Errorf("method workspace requires the calling persistent desk")
	}
	if len(raw) > 128<<10 {
		return nil, fmt.Errorf("method request exceeds 128 KiB")
	}
	if action == y.ActionReadMethod {
		var p y.ReadMethodRequest
		if err := y.DecodeMethodRequest(raw, &p); err != nil {
			return nil, err
		}
		if !methodName.MatchString(p.Name) || p.Digest != "" && !methodPin.MatchString(p.Digest) {
			return nil, fmt.Errorf("invalid method name or digest")
		}
		m, err := rt.store.ReadDeskMethod(methodStoreContext(ctx), e.OwnerID, e.ComputerID, desk, p.Name, p.Digest)
		if err != nil {
			return nil, err
		}
		rt.taintRun(e.RunID, types.NewLabelSet(m.Labels...))
		return json.Marshal(m)
	}
	var p y.SaveMethodRequest
	if err := y.DecodeMethodRequest(raw, &p); err != nil {
		return nil, err
	}
	if !methodName.MatchString(p.Name) || p.Previous != "" && !methodPin.MatchString(p.Previous) || len(p.Prompt) > 64<<10 || strings.ContainsRune(p.Prompt, 0) {
		return nil, fmt.Errorf("invalid method name, previous digest or prompt")
	}
	if p.Exact != "" {
		if p.Exact != "exact:"+deskprogram.Revision()+"#rank" || p.Prompt != "" || len(p.Grants) != 0 || p.Name == "investigate" && deskmanifest.IsResearchSubbeatInbox(desk) {
			return nil, fmt.Errorf("invalid pure Exact method")
		}
	} else if strings.TrimSpace(p.Prompt) == "" {
		return nil, fmt.Errorf("missing method prompt")
	}
	held := inheritedGrants(ctx, role)
	slices.Sort(p.Grants)
	for i, g := range p.Grants {
		if !slices.Contains(held, g) || i > 0 && p.Grants[i-1] == g {
			return nil, fmt.Errorf("invalid method ceiling %q", g)
		}
	}
	labels, err := rt.runLabelsStrict(ctx, e.OwnerID, e.ComputerID, e.RunID)
	if err != nil {
		return nil, err
	}
	m, err := rt.store.SaveDeskMethod(methodStoreContext(ctx), e.OwnerID, e.ComputerID, types.DeskMethod{Author: desk, RunID: e.RunID, Previous: p.Previous, Name: p.Name, Prompt: p.Prompt, Grants: p.Grants, Exact: p.Exact, Labels: labels.Union(worldReadLabels).Strings()})
	if err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

func (rt *Runtime) pinnedDeskMethod(ctx context.Context, e toolregistry.ExecutionContext, q methodRequest, r *types.InvocationReceipt) (*methodArtifact, error) {
	author, rest, ok := strings.Cut(strings.TrimPrefix(q.MethodRef, "method:"), "@")
	digest, name, pinned := strings.Cut(rest, "#")
	if !ok || !pinned || author == "" || !methodPin.MatchString(digest) || !methodName.MatchString(name) {
		return nil, fmt.Errorf("expected a pinned desk method")
	}
	m, err := rt.store.ReadDeskMethod(methodStoreContext(ctx), e.OwnerID, e.ComputerID, author, name, digest)
	if err != nil {
		return nil, err
	}
	// Private revisions never travel with a citation. The child retains
	// the initiating desk ID even though its execution role has narrowed.
	labels := types.NewLabelSet(m.Labels...)
	if m.Author != deskAgentForCursor(e) && labels.OwnerPrivate() {
		return nil, fmt.Errorf("private desk method")
	}
	r.Author = m.Author
	r.MethodDigest = m.Digest
	r.Labels = labels.Union(types.NewLabelSet(r.Labels...)).Strings()
	rt.taintRun(e.RunID, labels)
	if q.kind == y.ActionEval {
		if m.Exact != "exact:"+deskprogram.Revision()+"#rank" || m.Prompt != "" || len(m.Grants) > 0 {
			return nil, fmt.Errorf("not a registered pure Exact method")
		}
	} else if q.kind != y.ActionCall || m.Exact != "" || strings.TrimSpace(m.Prompt) == "" {
		return nil, fmt.Errorf("not an RLM method")
	}
	return &methodArtifact{Prompt: m.Prompt, Exact: m.Exact, Grants: m.Grants}, nil
}

func (rt *Runtime) investigationMethod(ctx context.Context, o, c, desk string) (types.DeskMethod, error) {
	ctx = methodStoreContext(ctx)
	read := func() (types.DeskMethod, error) { return rt.store.ReadDeskMethod(ctx, o, c, desk, "investigate", "") }
	m, err := read()
	if errors.Is(err, store.ErrNotFound) {
		m, err = rt.store.SaveDeskMethod(ctx, o, c, types.DeskMethod{Author: desk, RunID: "seed:investigate:v1", Name: "investigate", Prompt: subbeatResearchInboxPrompt, Grants: inheritedGrants(ctx, deskmanifest.ResearcherName())})
		if errors.Is(err, objectgraph.ErrConflict) {
			m, err = read()
		}
	}
	if err == nil && (m.Exact != "" || strings.TrimSpace(m.Prompt) == "") {
		return types.DeskMethod{}, fmt.Errorf("invalid investigation head")
	}
	return m, err
}
