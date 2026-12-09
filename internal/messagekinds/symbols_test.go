package messagekinds

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// repoRoot is the repository root: the tests run in internal/messagekinds.
const repoRoot = "../.."

var (
	parsedMu  sync.Mutex
	parsedDir = map[string][]*ast.File{}
)

// parseDir parses the non-test Go files of one repository directory.
func parseDir(dir string) ([]*ast.File, error) {
	parsedMu.Lock()
	defer parsedMu.Unlock()
	if fs, ok := parsedDir[dir]; ok {
		return fs, nil
	}
	ents, err := os.ReadDir(filepath.Join(repoRoot, dir))
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(repoRoot, dir, n), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	parsedDir[dir] = files
	return files, nil
}

// splitSymbol splits "internal/agentcore.Runtime.settleRulePrecommits" into
// the directory and the dotted name ("Runtime.settleRulePrecommits").
func splitSymbol(sym string) (dir, name string, err error) {
	slash := strings.LastIndex(sym, "/")
	dot := strings.Index(sym[slash+1:], ".")
	if slash < 0 || dot < 0 {
		return "", "", fmt.Errorf("symbol %q is not <dir>.<Name>[.<Member>]", sym)
	}
	return sym[:slash+1+dot], sym[slash+1+dot+1:], nil
}

func recvTypeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return recvTypeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return recvTypeName(t.X)
	}
	return ""
}

// symbolExists reports whether the named Go symbol is declared in the
// non-test files of its directory: a function, a method (Type.Method), a type,
// a const or var, or a struct field (Type.Field). It reads the source, so a
// symbol that is unexported and in another package is still checked, without
// importing that package.
func symbolExists(sym string) (bool, error) {
	dir, name, err := splitSymbol(sym)
	if err != nil {
		return false, err
	}
	files, err := parseDir(dir)
	if err != nil {
		return false, fmt.Errorf("symbol %q: %w", sym, err)
	}
	head, member, hasMember := strings.Cut(name, ".")
	for _, f := range files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && !hasMember && d.Name.Name == head {
					return true, nil
				}
				if d.Recv != nil && hasMember && d.Name.Name == member && len(d.Recv.List) == 1 && recvTypeName(d.Recv.List[0].Type) == head {
					return true, nil
				}
			case *ast.GenDecl:
				for _, s := range d.Specs {
					switch s := s.(type) {
					case *ast.TypeSpec:
						if s.Name.Name != head {
							continue
						}
						if !hasMember {
							return true, nil
						}
						if st, ok := s.Type.(*ast.StructType); ok {
							for _, fl := range st.Fields.List {
								for _, n := range fl.Names {
									if n.Name == member {
										return true, nil
									}
								}
							}
						}
					case *ast.ValueSpec:
						if hasMember {
							continue
						}
						for _, n := range s.Names {
							if n.Name == head {
								return true, nil
							}
						}
					}
				}
			}
		}
	}
	return false, nil
}

// stringConsts returns, for the non-test files of dir, every const whose
// value is a string literal, as name -> value, keeping the declared type name
// ("" when untyped) so a caller can filter on it.
type strConst struct{ Name, Type, Value, File string }

func stringConsts(dir string) ([]strConst, error) {
	files, err := parseDir(dir)
	if err != nil {
		return nil, err
	}
	var out []strConst
	for _, f := range files {
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, s := range gd.Specs {
				vs := s.(*ast.ValueSpec)
				typ := ""
				if id, ok := vs.Type.(*ast.Ident); ok {
					typ = id.Name
				}
				for i, n := range vs.Names {
					if i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					v, err := strconv.Unquote(lit.Value)
					if err != nil {
						continue
					}
					out = append(out, strConst{Name: n.Name, Type: typ, Value: v})
				}
			}
		}
	}
	return out, nil
}

// requestBlockConsts are the consts of the one const block that declares
// RequestCast: the request kinds.
func requestBlockConsts() ([]strConst, error) {
	files, err := parseDir("internal/types")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			var block []strConst
			found := false
			for _, s := range gd.Specs {
				vs := s.(*ast.ValueSpec)
				for i, n := range vs.Names {
					if n.Name == "RequestCast" {
						found = true
					}
					if i < len(vs.Values) {
						if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							v, _ := strconv.Unquote(lit.Value)
							block = append(block, strConst{Name: n.Name, Value: v})
						}
					}
				}
			}
			if found {
				return block, nil
			}
		}
	}
	return nil, fmt.Errorf("no const block declares RequestCast in internal/types")
}

// codeKeys derives, mechanically, every message kind the code declares, as
// "<namespace>:<value>": intent (every exported Intent* string const of
// internal/yaegikernel), request (the const block of RequestCast), directive
// (exported consts of type CommitmentDirectiveSubtype), recordkind (exported
// consts of type CommitmentRecordKind) and body (every pointer-to-struct
// field of types.CommitmentRecord whose type is named Commitment*, by
// reflection: the record bodies).
func codeKeys() (map[string]bool, error) {
	keys := map[string]bool{}
	ic, err := stringConsts("internal/yaegikernel")
	if err != nil {
		return nil, err
	}
	for _, c := range ic {
		if strings.HasPrefix(c.Name, "Intent") && c.Name != "Intent" {
			keys["intent:"+c.Value] = true
		}
	}
	rb, err := requestBlockConsts()
	if err != nil {
		return nil, err
	}
	for _, c := range rb {
		keys["request:"+c.Value] = true
	}
	tc, err := stringConsts("internal/types")
	if err != nil {
		return nil, err
	}
	for _, c := range tc {
		if !ast.IsExported(c.Name) {
			continue
		}
		switch c.Type {
		case "CommitmentDirectiveSubtype":
			keys["directive:"+c.Value] = true
		case "CommitmentRecordKind":
			keys["recordkind:"+c.Value] = true
		}
	}
	rt := reflect.TypeOf(types.CommitmentRecord{})
	for i := 0; i < rt.NumField(); i++ {
		ft := rt.Field(i).Type
		if ft.Kind() == reflect.Ptr && ft.Elem().Kind() == reflect.Struct && strings.HasPrefix(ft.Elem().Name(), "Commitment") {
			keys["body:"+rt.Field(i).Name] = true
		}
	}
	return keys, nil
}

// fileHits returns the repository-relative non-test .go files under dir
// (a directory or one file) that contain needle, sorted.
func fileHits(under, needle string) ([]string, error) {
	var hits []string
	root := filepath.Join(repoRoot, under)
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), needle) {
			rel, _ := filepath.Rel(repoRoot, p)
			hits = append(hits, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(hits)
	return hits, err
}
