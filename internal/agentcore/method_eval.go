package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/deskprogram"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	y "github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Texture metadata binds a named method to a prompt and ceiling or to
// a registered Exact contract. Never interpret source supplied as data.
type methodArtifact struct {
	Prompt string   `json:"prompt,omitempty"`
	Grants []string `json:"grants,omitempty"`
	Exact  string   `json:"exact,omitempty"`
}

func (rt *Runtime) resolveMethod(ctx context.Context, e toolregistry.ExecutionContext, role string, q methodRequest, r *types.InvocationReceipt) (*methodArtifact, error) {
	ref := q.MethodRef
	exact := "exact:" + deskprogram.Revision() + "#rank"
	switch q.kind {
	case y.ActionInfer, y.ActionSystem1:
		schema, err := normalizedJSON(q.infer.Schema)
		if err != nil {
			return nil, err
		}
		r.MethodDigest = digestText("infer/v1:" + schema)
		return nil, nil
	case y.ActionEval:
		if ref == exact {
			r.MethodDigest = deskprogram.Revision()
			return nil, nil
		}
	case y.ActionCall:
		if !q.legacy && (ref == "" || ref == "builtin:method" || ref == "builtin:research") {
			r.MethodRef = "builtin:method"
			r.MethodDigest = digestText(methodPrompt)
			return nil, nil
		}
		if q.legacy {
			r.MethodRef = "builtin:research"
			r.MethodDigest = digestText(researchChildPreamble[r.Role])
			return nil, nil
		}
	}
	if strings.HasPrefix(ref, "method:") {
		return rt.pinnedDeskMethod(ctx, e, q, r)
	}
	name, ok := deskmanifest.DocumentIDFromInbox(ref)
	pin, method, pinned := strings.Cut(name, "#")
	doc, rev, versioned := strings.Cut(pin, "@")
	if !ok || !pinned || !versioned || doc == "" || rev == "" || rev == "latest" || method == "" || strings.ContainsAny(rev+method, "#@") {
		return nil, fmt.Errorf("expected a pinned method")
	}
	// Only the custodian reading its own subject can resolve private
	// revisions. A ref alone is neither a grant nor an invitation to
	// read a different desk's document.
	subject, own := deskmanifest.DocumentIDFromInbox(deskAgentForCursor(e))
	if !own || subject != doc || !deskmanifest.IsDocumentCustodian(role) || caller(ctx) != nil {
		return nil, fmt.Errorf("missing document read authority")
	}
	revision, err := rt.store.GetLifecycleRevision(ctx, e.OwnerID, e.ComputerID, rev)
	if err != nil || revision.DocID != doc || revision.OwnerID != e.OwnerID || revision.ComputerID != e.ComputerID || revision.RevisionID != rev {
		return nil, fmt.Errorf("method revision not found in subject")
	}
	labels := types.LabelsFromMetadata(revision.Metadata).Union(researchTextureLabels)
	rt.taintRun(e.RunID, labels)
	r.Labels = labels.Union(types.NewLabelSet(r.Labels...)).Strings()
	var metadata struct {
		Methods map[string]json.RawMessage `json:"choir_methods"`
	}
	if json.Unmarshal(revision.Metadata, &metadata) != nil {
		return nil, fmt.Errorf("invalid method metadata")
	}
	var a methodArtifact
	if err := y.DecodeMethodRequest(metadata.Methods[method], &a); err != nil {
		return nil, fmt.Errorf("invalid method artifact: %w", err)
	}
	r.Author = revision.AuthorLabel
	if q.kind == y.ActionEval {
		if a.Exact != exact || a.Prompt != "" || len(a.Grants) > 0 {
			return nil, fmt.Errorf("not a registered pure Exact method")
		}
		r.MethodDigest = deskprogram.Revision()
	} else {
		if a.Exact != "" || strings.TrimSpace(a.Prompt) == "" {
			return nil, fmt.Errorf("not an RLM method")
		}
		canonical, err := normalizedJSON(metadata.Methods[method])
		if err != nil {
			return nil, err
		}
		r.MethodDigest = digestText(canonical)
	}
	return &a, nil
}

// Cache only a successful pin. A missing release can be installed or
// replaced without leaving an earlier failure stuck in the process.
var evaluatorPin struct {
	sync.Mutex
	path, digest string
	info         os.FileInfo
}

func evaluatorDigest() (string, error) {
	path := os.Getenv("CHOIR_RANK_BINARY")
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("missing absolute Exact evaluator path")
	}
	evaluatorPin.Lock()
	defer evaluatorPin.Unlock()
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("Exact evaluator unavailable: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if old := evaluatorPin.info; old != nil && evaluatorPin.path == path && os.SameFile(old, info) && old.Size() == info.Size() && old.ModTime() == info.ModTime() {
		return evaluatorPin.digest, nil
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	evaluatorPin.path, evaluatorPin.info, evaluatorPin.digest = path, info, fmt.Sprintf("%x", h.Sum(nil))
	return evaluatorPin.digest, nil
}

type exactCacheKey struct{ method, inputs, evaluator string }
type exactValue struct {
	key    exactCacheKey
	output string
}

// Cache immutable bytes only. No labels, receipts or authority are shared
// between calls. A new release or contract has a different cache identity.
func (rt *Runtime) evalExact(ctx context.Context, inputs json.RawMessage, r *types.InvocationReceipt) error {
	key := exactCacheKey{r.MethodDigest, r.InputDigest, r.EvaluatorDigest}
	if cached := rt.lastExact.Load(); cached != nil && cached.key == key {
		r.Output = cached.output
		r.CacheHit = true
		return nil
	}
	var s deskprogram.Snapshot
	if err := y.DecodeMethodRequest(inputs, &s); err != nil {
		return err
	}
	rows, err := s.Evaluate(ctx)
	if err != nil {
		return err
	}
	b, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	r.Output = string(b)
	rt.lastExact.Store(&exactValue{key, r.Output})
	return nil
}
