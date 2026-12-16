package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Package desks' read-only object verbs (WM2 retired generic Put and Retract;
// only Get and List remain on the cell surface). In both, the desk is the run
// record's desk, never anything the cell says: the host reads as the session's
// desk.

const (
	deskObjectDefaultPage = 50
	deskObjectMaxPage     = 200
)

// appDeskPackage returns the package an app desk belongs to. role is the
// desk's registered name (app:<pkg>) or the bare package name; a built-in
// desk is no package's.
func appDeskPackage(role string) (string, bool) {
	role = strings.TrimSpace(role)
	d, ok := deskmanifest.Lookup(role)
	if !ok {
		d, ok = deskmanifest.Lookup("app:" + role)
	}
	if !ok || d.Kind != deskmanifest.KindApp {
		return "", false
	}
	return strings.TrimPrefix(d.Name, "app:"), true
}

// deskObjectTarget is a Get or List resolved against the desk:
// the writer the run's desk holds and the kind's registration.
type deskObjectTarget struct {
	pkg     string
	writer  objectgraph.Writer
	kind    objectgraph.ObjectKind
	reg     objectgraph.KindRegistration
	version int
}

// resolveDeskObject checks that role is a package desk and that kind is one of
// its package's registered kinds. It does not look at an id or a body.
func resolveDeskObject(role, kind string) (deskObjectTarget, error) {
	pkg, ok := appDeskPackage(role)
	if !ok {
		return deskObjectTarget{}, fmt.Errorf("desk %q is not a package desk; only a package desk keeps package objects", strings.TrimSpace(role))
	}
	writer, ok := objectgraph.DeskWriter(role)
	if !ok {
		return deskObjectTarget{}, fmt.Errorf("desk %q has no writer", strings.TrimSpace(role))
	}
	k := objectgraph.ObjectKind(strings.TrimSpace(kind))
	if owner, ok := objectgraph.PackageOfKind(k); !ok || owner != pkg {
		return deskObjectTarget{}, fmt.Errorf("kind %q is not a kind of package %s (%s<kind>)", kind, pkg, objectgraph.PackageKindNamespace(pkg))
	}
	reg, ok := objectgraph.LookupPackageKind(k)
	if !ok {
		return deskObjectTarget{}, fmt.Errorf("kind %q is not registered: the package %s declares no such kind", kind, pkg)
	}
	if reg.Writer != writer {
		return deskObjectTarget{}, fmt.Errorf("kind %q is written by %q, not by %q", kind, reg.Writer, writer)
	}
	version := 0
	if _, v, ok := strings.Cut(reg.Schema, "@"); ok {
		version, _ = strconv.Atoi(v)
	}
	return deskObjectTarget{pkg: pkg, writer: writer, kind: k, reg: reg, version: version}, nil
}

// deskObjectJSON is what Get and List return to the cell.
func deskObjectJSON(o store.PackageObject) map[string]any {
	out := map[string]any{
		"kind": o.Kind, "id": o.ID, "body": json.RawMessage(o.Body), "schema_version": o.SchemaVersion,
		"created_at": o.CreatedAt, "updated_at": o.UpdatedAt,
	}
	return out
}

// objectGetEgress serves choir.Get: one live object of the session's package
// desk, read as that desk.
func (rt *Runtime) objectGetEgress(ctx context.Context, deskRole string, exec toolregistry.ExecutionContext, payload json.RawMessage) (json.RawMessage, error) {
	var req yaegikernel.ObjectGetPayload
	if err := decodeStrict(payload, &req); err != nil {
		return nil, fmt.Errorf("choir.Get: decode the call: %w", err)
	}
	t, err := resolveDeskObject(deskRole, req.Kind)
	if err != nil {
		return nil, fmt.Errorf("choir.Get: %w", err)
	}
	if !objectgraph.ValidPackageObjectID(req.ID) {
		return nil, fmt.Errorf("choir.Get: object id %q is not a valid id", req.ID)
	}
	if rt == nil || rt.store == nil {
		return nil, errors.New("choir.Get: no store on this computer")
	}
	obj, err := rt.store.GetPackageObject(objectgraph.WithReader(ctx, t.writer), t.kind, exec.OwnerID, req.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("choir.Get: no object %s of %s", req.ID, t.kind)
	}
	if err != nil {
		return nil, fmt.Errorf("choir.Get: %w", err)
	}
	out := deskObjectJSON(obj)
	out["labels"] = obj.Labels
	return json.Marshal(out)
}

// objectListEgress serves choir.List: the session's package desk's live objects
// of one of its kinds, newest first.
func (rt *Runtime) objectListEgress(ctx context.Context, deskRole string, exec toolregistry.ExecutionContext, payload json.RawMessage) (json.RawMessage, error) {
	var req yaegikernel.ObjectListPayload
	if err := decodeStrict(payload, &req); err != nil {
		return nil, fmt.Errorf("choir.List: decode the call: %w", err)
	}
	t, err := resolveDeskObject(deskRole, req.Kind)
	if err != nil {
		return nil, fmt.Errorf("choir.List: %w", err)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = deskObjectDefaultPage
	}
	if limit > deskObjectMaxPage {
		limit = deskObjectMaxPage
	}
	if rt == nil || rt.store == nil {
		return nil, errors.New("choir.List: no store on this computer")
	}
	objs, err := rt.store.ListPackageObjects(objectgraph.WithReader(ctx, t.writer), t.kind, exec.OwnerID, limit)
	if err != nil {
		return nil, fmt.Errorf("choir.List: %w", err)
	}
	items := make([]map[string]any, 0, len(objs))
	labels := types.LabelSet{}
	for _, o := range objs {
		items = append(items, deskObjectJSON(o))
		labels = labels.Union(types.NewLabelSet(o.Labels...))
	}
	return json.Marshal(map[string]any{"objects": items, "labels": labels.Strings()})
}

// objectReadLabels labels a Get or List result: the owner's package data, and
// what the writing runs held.
func objectReadLabels(result json.RawMessage) types.LabelSet {
	var body struct {
		Labels []string `json:"labels"`
	}
	_ = json.Unmarshal(result, &body)
	return types.NewLabelSet(types.OwnerPrivateLabel("app_object")).Union(types.NewLabelSet(body.Labels...))
}

func decodeStrict(raw json.RawMessage, into any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(into)
}
