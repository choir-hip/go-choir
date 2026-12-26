package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Deploy 1 of F-c (docs/archive/design/choir-event-table-f-c-2026-10-22.md) is inert:
// no production code sets ProjectionOp.Table. The guard is type-based (round
// 1c, DeepSeek): a syntactic check missed elided literals such as
// []computerevent.ProjectionOp{{Table: "choir_events"}}, the style most
// writers use. Every non-test package under internal/, cmd/ and scripts/
// that depends on computerevent, on this host's build tags, is type-checked
// from source against the build's export data, and the guard flags, by type:
//   - any composite literal of type ProjectionOp (or *ProjectionOp), written
//     out or elided, keyed or positional, whose Table is not the constant "";
//   - any assignment to the Table field of a ProjectionOp, other than the
//     constant "";
//   - any conversion to ProjectionOp, or to a pointer, slice, array or map
//     built on it, from a type that is not identical (round 1d, DeepSeek).
//     Go converts a struct or a pointer to one from any struct with the
//     same fields, which can carry a Table in. A slice, array or map
//     converts only from a type with an identical underlying type, so its
//     elements are already ProjectionOp; those conversions are flagged
//     anyway, to keep the rule one line.
//
// Boundary: the guard reads source. A ProjectionOp decoded from JSON
// (computerevent.DecodeProjectionBatch; json:"table,omitempty") can carry a
// Table without any literal. In deploy 1 the only producer of a projection
// batch is projectionTape.appendOpsAs, whose ops this guard covers; the
// decoders (the appender's dry run and replay) read batches already on the
// tape. A test fails if a type-check error appears or if a required package
// drops out of the checked set, so the guard cannot thin out silently.
//
// The lifecycle fold (F8) is covered like every other writer. Deploy 2 adds
// its writer's file to projectionTableStampers, with the setting that gates
// it; TestEventTableOnlyEventObjectOpStamps narrows that file to one
// function, eventObjectOp.
var projectionTableStampers = map[string]bool{
	"internal/store/event_table.go": true,
}

const computereventPath = "github.com/yusefmosiah/go-choir/internal/computerevent"

type listedPackage struct {
	ImportPath string
	Dir        string
	Export     string
	GoFiles    []string
	Imports    []string
	Deps       []string
	Standard   bool
}

var (
	exportDataOnce  sync.Once
	exportDataPkgs  []listedPackage
	exportDataPaths map[string]string
	exportDataErr   error
)

// listExportData lists every package under internal/, cmd/ and scripts/ and
// fetches export data only for the imports needed to type-check packages that
// depend on computerevent (plus computerevent and encoding/json for the guard's
// synthetic test). Splitting metadata discovery from -export avoids compiling
// leaf binaries and unrelated packages.
func listExportData(t *testing.T) []listedPackage {
	t.Helper()
	root := repoRoot(t)
	exportDataOnce.Do(func() {
		cmd := exec.Command("go", "list", "-e", "-deps",
			"-json=ImportPath,Dir,GoFiles,Imports,Deps,Standard", "./internal/...", "./cmd/...", "./scripts/...")
		cmd.Dir = root
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			exportDataErr = errors.New("go list -deps: " + err.Error() + ": " + stderr.String())
			return
		}
		needSet := map[string]bool{
			computereventPath: true,
			"encoding/json":   true,
		}
		rootPrefix := root + string(filepath.Separator)
		dec := json.NewDecoder(bytes.NewReader(out))
		for {
			var p listedPackage
			if err := dec.Decode(&p); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				exportDataErr = err
				return
			}
			exportDataPkgs = append(exportDataPkgs, p)
			if !p.Standard && strings.HasPrefix(p.Dir, rootPrefix) && dependsOn(p, computereventPath) {
				for _, imp := range p.Imports {
					if imp != "C" && imp != "unsafe" {
						needSet[imp] = true
					}
				}
			}
		}
		need := make([]string, 0, len(needSet))
		for imp := range needSet {
			need = append(need, imp)
		}
		sort.Strings(need)

		args := append([]string{"list", "-e", "-export", "-deps", "-json=ImportPath,Export"}, need...)
		expCmd := exec.Command("go", args...)
		expCmd.Dir = root
		stderr.Reset()
		expCmd.Stderr = &stderr
		expOut, err := expCmd.Output()
		if err != nil {
			exportDataErr = errors.New("go list -export: " + err.Error() + ": " + stderr.String())
			return
		}
		exportDataPaths = map[string]string{}
		expDec := json.NewDecoder(bytes.NewReader(expOut))
		for {
			var p struct {
				ImportPath string
				Export     string
			}
			if err := expDec.Decode(&p); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				exportDataErr = err
				return
			}
			if p.Export != "" {
				exportDataPaths[p.ImportPath] = p.Export
			}
		}
		for i := range exportDataPkgs {
			if exp, ok := exportDataPaths[exportDataPkgs[i].ImportPath]; ok {
				exportDataPkgs[i].Export = exp
			}
		}
	})
	if exportDataErr != nil {
		t.Fatal(exportDataErr)
	}
	return exportDataPkgs
}

// stampChecker type-checks sources against export data with one importer, so
// computerevent's types have one identity everywhere.
type stampChecker struct {
	fset *token.FileSet
	imp  types.Importer
}

func newStampChecker(t *testing.T) *stampChecker {
	t.Helper()
	listExportData(t)
	exports := exportDataPaths
	fset := token.NewFileSet()
	lookup := func(path string) (io.ReadCloser, error) {
		file, ok := exports[path]
		if !ok {
			return nil, errors.New("no export data for " + path)
		}
		return os.Open(file)
	}
	return &stampChecker{fset: fset, imp: importer.ForCompiler(fset, "gc", lookup)}
}

// check type-checks one package and returns its type errors. The tree
// guard fails on any (round 1d): an expression whose type does not resolve
// is an expression the guard cannot judge.
func (c *stampChecker) check(path string, files []*ast.File) (*types.Info, []error) {
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	var errs []error
	conf := types.Config{Importer: c.imp, Error: func(err error) { errs = append(errs, err) }, FakeImportC: true}
	_, _ = conf.Check(path, c.fset, files, info)
	return info, errs
}

// holdsProjectionOp reports whether t is ProjectionOp or a pointer, slice,
// array or map (key or element) built on it.
func holdsProjectionOp(t types.Type) bool {
	switch u := types.Unalias(t).(type) {
	case *types.Pointer:
		return holdsProjectionOp(u.Elem())
	case *types.Slice:
		return holdsProjectionOp(u.Elem())
	case *types.Array:
		return holdsProjectionOp(u.Elem())
	case *types.Map:
		return holdsProjectionOp(u.Key()) || holdsProjectionOp(u.Elem())
	}
	return isProjectionOp(t)
}

func isProjectionOp(t types.Type) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	n, ok := t.(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == computereventPath && n.Obj().Name() == "ProjectionOp"
}

func projectionOpTableIndex(t types.Type) int {
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	st, ok := t.Underlying().(*types.Struct)
	if !ok {
		return -1
	}
	for i := 0; i < st.NumFields(); i++ {
		if st.Field(i).Name() == "Table" {
			return i
		}
	}
	return -1
}

func isEmptyStringConstant(info *types.Info, expr ast.Expr) bool {
	tv, ok := info.Types[expr]
	return ok && tv.Value != nil && tv.Value.Kind() == constant.String && constant.StringVal(tv.Value) == ""
}

// tableStamps returns the position of every place in files that may set
// ProjectionOp.Table to something other than "".
func (c *stampChecker) tableStamps(files []*ast.File, info *types.Info) []token.Position {
	var found []token.Position
	for _, file := range files {
		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CompositeLit:
				tv, ok := info.Types[node]
				if !ok || !isProjectionOp(tv.Type) {
					return true
				}
				idx := projectionOpTableIndex(tv.Type)
				for i, elt := range node.Elts {
					if kv, keyed := elt.(*ast.KeyValueExpr); keyed {
						if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Table" && !isEmptyStringConstant(info, kv.Value) {
							found = append(found, c.fset.Position(kv.Pos()))
						}
					} else if i == idx && !isEmptyStringConstant(info, elt) {
						found = append(found, c.fset.Position(elt.Pos()))
					}
				}
			case *ast.AssignStmt:
				for i, lhs := range node.Lhs {
					sel, ok := lhs.(*ast.SelectorExpr)
					if !ok {
						continue
					}
					s := info.Selections[sel]
					if s == nil || s.Kind() != types.FieldVal || s.Obj().Name() != "Table" ||
						s.Obj().Pkg() == nil || s.Obj().Pkg().Path() != computereventPath {
						continue
					}
					if node.Tok != token.ASSIGN || len(node.Rhs) != len(node.Lhs) || !isEmptyStringConstant(info, node.Rhs[i]) {
						found = append(found, c.fset.Position(sel.Pos()))
					}
				}
			case *ast.CallExpr:
				// A conversion to ProjectionOp, or to a container of it, from
				// another struct type could carry a Table value in.
				if fun, ok := info.Types[node.Fun]; ok && fun.IsType() && holdsProjectionOp(fun.Type) && len(node.Args) == 1 {
					if arg, ok := info.Types[node.Args[0]]; !ok || !types.Identical(arg.Type, fun.Type) {
						found = append(found, c.fset.Position(node.Pos()))
					}
				}
			}
			return true
		})
	}
	return found
}

func dependsOn(p listedPackage, path string) bool {
	if p.ImportPath == path {
		return true
	}
	for _, d := range p.Deps {
		if d == path {
			return true
		}
	}
	return false
}

func TestEventTableNothingStampsInDeploy1(t *testing.T) {
	root := repoRoot(t)
	pkgs := listExportData(t)
	rootPrefix := root + string(filepath.Separator)
	var targets []listedPackage
	for _, p := range pkgs {
		if p.Standard || !strings.HasPrefix(p.Dir, rootPrefix) || !dependsOn(p, computereventPath) {
			continue
		}
		targets = append(targets, p)
	}
	// Schedule largest packages first so agentcore/store/platform overlap.
	sort.Slice(targets, func(i, j int) bool {
		if len(targets[i].GoFiles) != len(targets[j].GoFiles) {
			return len(targets[i].GoFiles) > len(targets[j].GoFiles)
		}
		return targets[i].ImportPath < targets[j].ImportPath
	})

	type pkgResult struct {
		importPath string
		parseErr   string
		typeErrors []string
		unexpected []string
	}
	jobs := make(chan listedPackage, len(targets))
	for _, p := range targets {
		jobs <- p
	}
	close(jobs)

	results := make(chan pkgResult, len(targets))
	workers := runtime.GOMAXPROCS(0)
	if workers > len(targets) {
		workers = len(targets)
	}
	if workers < 1 {
		workers = 1
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		c := newStampChecker(t)
		wg.Add(1)
		go func(c *stampChecker) {
			defer wg.Done()
			for p := range jobs {
				res := pkgResult{importPath: p.ImportPath}
				var files []*ast.File
				for _, name := range p.GoFiles {
					file, err := parser.ParseFile(c.fset, filepath.Join(p.Dir, name), nil, 0)
					if err != nil {
						res.parseErr = "parse " + name + ": " + err.Error()
						break
					}
					files = append(files, file)
				}
				if res.parseErr != "" {
					results <- res
					continue
				}
				info, errs := c.check(p.ImportPath, files)
				for _, err := range errs {
					res.typeErrors = append(res.typeErrors, p.ImportPath+": "+err.Error())
				}
				for _, pos := range c.tableStamps(files, info) {
					rel, _ := filepath.Rel(root, pos.Filename)
					rel = filepath.ToSlash(rel)
					if !projectionTableStampers[rel] {
						res.unexpected = append(res.unexpected, rel+":"+strconv.Itoa(pos.Line))
					}
				}
				results <- res
			}
		}(c)
	}
	wg.Wait()
	close(results)

	checked := map[string]bool{}
	var unexpected, typeErrors []string
	for res := range results {
		if res.parseErr != "" {
			t.Fatal(res.parseErr)
		}
		checked[res.importPath] = true
		typeErrors = append(typeErrors, res.typeErrors...)
		unexpected = append(unexpected, res.unexpected...)
	}
	sort.Strings(typeErrors)
	if len(typeErrors) > 0 {
		t.Fatalf("the guard cannot judge packages with type errors:\n%s", strings.Join(typeErrors, "\n"))
	}
	// The writers of projection batches and the packages around them must be
	// in the checked set; a build-tag or pattern change that drops one fails
	// here rather than thinning the guard (round 1d, DeepSeek).
	const module = "github.com/yusefmosiah/go-choir/"
	for _, required := range []string{
		"internal/computerevent", "internal/store", "internal/agentcore", "internal/autoputer",
		"internal/textureowner", "internal/selfdev", "internal/platform",
		"internal/updater",
	} {
		if !checked[module+required] {
			t.Errorf("%s was not type-checked; the guard does not cover it", required)
		}
	}
	if len(checked) < 40 {
		t.Fatalf("type-checked only %d packages that depend on computerevent; the guard is not reading the tree", len(checked))
	}
	sort.Strings(unexpected)
	if len(unexpected) > 0 {
		t.Fatalf("production code sets ProjectionOp.Table; deploy 1 has no writer (the lifecycle fold must never stamp):\n%s", strings.Join(unexpected, "\n"))
	}
}

// The guard itself, on sources that stamp in every form it must catch, and
// on ones that do not stamp, type-checked against the real computerevent.
func TestEventTableStampGuardCatchesEveryForm(t *testing.T) {
	c := newStampChecker(t)
	const header = "package x\n\nimport (\n\t\"encoding/json\"\n\n\tce \"" + computereventPath + "\"\n)\n\nvar _ json.RawMessage\n\ntype alias = ce.ProjectionOp\n\ntype other struct{ Table string }\n\nconst stamp = \"choir_events\"\n\nvar table string\n\nfunc use(...any) {}\n\nfunc f() {\n"
	stamps := map[string]string{
		"keyed":                      `op := ce.ProjectionOp{Kind: "object_recorded", Table: "choir_events"}; use(op)`,
		"keyed, a constant":          `op := ce.ProjectionOp{Kind: "object_recorded", Table: stamp}; use(op)`,
		"keyed, a variable":          `op := ce.ProjectionOp{Kind: "object_recorded", Table: table}; use(op)`,
		"pointer":                    `op := &ce.ProjectionOp{Table: "choir_events"}; use(op)`,
		"positional":                 `op := ce.ProjectionOp{"object_recorded", "id", "choir_events", nil}; use(op)`,
		"positional, a variable":     `op := ce.ProjectionOp{"object_recorded", "id", table, nil}; use(op)`,
		"elided keyed":               `ops := []ce.ProjectionOp{{Kind: "object_recorded", CanonicalID: "id", Table: "choir_events"}}; use(ops)`,
		"elided positional":          `ops := []ce.ProjectionOp{{"object_recorded", "id", "choir_events", nil}}; use(ops)`,
		"elided pointer":             `ops := []*ce.ProjectionOp{{Table: "choir_events"}}; use(ops)`,
		"elided in a map":            `ops := map[string]ce.ProjectionOp{"a": {Table: "choir_events"}}; use(ops)`,
		"elided in an array":         `ops := [1]ce.ProjectionOp{{Table: "choir_events"}}; use(ops)`,
		"inside a batch":             `b := ce.ProjectionBatch{Ops: []ce.ProjectionOp{{Table: "choir_events"}}}; use(b)`,
		"through an alias":           `op := alias{Table: "choir_events"}; use(op)`,
		"elided through an alias":    `ops := []alias{{Table: "choir_events"}}; use(ops)`,
		"assigned":                   `var op ce.ProjectionOp; op.Table = "choir_events"; use(op)`,
		"assigned through a pointer": `op := &ce.ProjectionOp{}; op.Table = table; use(op)`,
		"assigned in a slice":        `ops := make([]ce.ProjectionOp, 1); ops[0].Table = stamp; use(ops)`,
		"appended to":                `var op ce.ProjectionOp; op.Table += "x"; use(op)`,
		"tuple assignment":           `var op ce.ProjectionOp; op.Table, op.Kind = "choir_events", "k"; use(op)`,
		"converted to a slice":       `type opList []ce.ProjectionOp; var rs opList; ops := []ce.ProjectionOp(rs); use(ops)`,
		"converted to an array":      `type opArray [1]ce.ProjectionOp; var rs opArray; ops := [1]ce.ProjectionOp(rs); use(ops)`,
		"converted to a map":         `type opMap map[string]ce.ProjectionOp; var rs opMap; ops := map[string]ce.ProjectionOp(rs); use(ops)`,
		"converted to a pointer":     `r := &struct{ Kind, CanonicalID, Table string; Body json.RawMessage }{Table: "choir_events"}; op := (*ce.ProjectionOp)(r); use(op)`,
		"converted":                  `op := ce.ProjectionOp(struct{ Kind, CanonicalID, Table string; Body json.RawMessage }{Table: "choir_events"}); use(op)`,
	}
	clean := map[string]string{
		"keyed, no table":           `op := ce.ProjectionOp{Kind: "object_recorded", CanonicalID: "id"}; use(op)`,
		"keyed, empty table":        `op := ce.ProjectionOp{Kind: "object_recorded", Table: ""}; use(op)`,
		"positional, empty table":   `op := ce.ProjectionOp{"object_recorded", "id", "", nil}; use(op)`,
		"elided, no table":          `ops := []ce.ProjectionOp{{Kind: "object_recorded"}}; use(ops)`,
		"assigned empty":            `var op ce.ProjectionOp; op.Table = ""; use(op)`,
		"another type's Table":      `o := other{Table: "choir_events"}; o.Table = table; use(o)`,
		"elided, another type":      `os := []other{{Table: "choir_events"}}; use(os)`,
		"reading the table":         `var op ce.ProjectionOp; t := op.Table; use(t)`,
		"copying a whole op":        `var a, b ce.ProjectionOp; a = b; use(a)`,
		"converting a slice of ops": `var a []alias; b := []ce.ProjectionOp(a); use(b)`,
		"converting a ProjectionOp": `var a alias; b := ce.ProjectionOp(a); use(b)`,
	}
	run := func(name, body string) []token.Position {
		file, err := parser.ParseFile(c.fset, name+".go", header+body+"\n}\n", 0)
		if err != nil {
			t.Fatalf("%s: parse: %v", name, err)
		}
		files := []*ast.File{file}
		info, errs := c.check("example.com/x/"+strings.ReplaceAll(name, " ", "_"), files)
		if len(errs) > 0 {
			t.Fatalf("%s: the sample does not type-check: %v", name, errs)
		}
		return c.tableStamps(files, info)
	}
	for name, body := range stamps {
		if len(run(name, body)) == 0 {
			t.Errorf("%s: the guard missed %s", name, body)
		}
	}
	for name, body := range clean {
		if got := run(name, body); len(got) != 0 {
			t.Errorf("%s: the guard flagged %s at %v", name, body, got)
		}
	}
}

// Round 1c (DeepSeek, finding 3): the dry-run position hook is set only by
// tests. A non-test write to it in this package fails here.
func TestEventTableDryRunHookIsTestOnly(t *testing.T) {
	for name, file := range storeSourceFiles(t, func(string) bool { return true }) {
		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.AssignStmt:
				for _, lhs := range node.Lhs {
					if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "dryRunPositionHook" {
						t.Errorf("%s assigns dryRunPositionHook outside a test", name)
					}
				}
			case *ast.KeyValueExpr:
				if key, ok := node.Key.(*ast.Ident); ok && key.Name == "dryRunPositionHook" {
					t.Errorf("%s sets dryRunPositionHook in a literal outside a test", name)
				}
			}
			return true
		})
	}
}
