package vmrecords

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// FAILURE LIST (written before the package; each failed on the commit before it):
//  R1 with VMCTL_RECORDS_DIR unset a record's path is not exactly where it was
//     (<state dir>/<name>), for every name below
//  R2 with it set to a directory, every record moves there and nothing stays
//  R3 a blank or whitespace value counts as unset
//  R4 some code outside this package builds a record's path by hand (a string literal, a
//     split or constant-folded one, or consecutive literal arguments of a path call), or a
//     script or nix file names a record without naming the records setting; and the guard
//     itself finds none of the ways around it (TestTheGuardFindsTheWaysAroundIt)

func TestUnsetKeepsTodaysLocation(t *testing.T) {
	t.Setenv(EnvDir, "")
	state := "/var/lib/go-choir/vm-state"
	want := map[string]string{
		Ownerships(state):           "/var/lib/go-choir/vm-state/ownerships.json",
		RecoveryConditions(state):   "/var/lib/go-choir/vm-state/recovery-conditions.json",
		RingWalk(state):             "/var/lib/go-choir/vm-state/ring-walk.json",
		RingWalkHistory(state):      "/var/lib/go-choir/vm-state/ring-walk-history.jsonl",
		DeployRefreshPending(state): "/var/lib/go-choir/vm-state/deploy-refresh-pending.json",
		HostOpsState(state):         "/var/lib/go-choir/vm-state/host-ops-state.json",
		RetentionManifest(state):    "/var/lib/go-choir/vm-state/retention-manifest.jsonl",
		SnapshotVaultRoots(state):   "/var/lib/go-choir/vm-state/snapshot-vault-roots",
		DestructiveReceipts(state):  "/var/lib/go-choir/vm-state/receipts/destructive.jsonl",
		ColdMovesDir(state):         "/var/lib/go-choir/vm-state/cold-moves",
		SiteInstructions(state):     "/var/lib/go-choir/vm-state/.site-instructions.json",
		SwitchHold(state):           "/var/lib/go-choir/vm-state/.switch-hold.json",
		HomeFirstStart(state):       "/var/lib/go-choir/vm-state/.home-first-start.json",
	}
	for got, w := range want {
		if got != w {
			t.Errorf("got %q want %q", got, w)
		}
	}
}

func TestTheSiteFileInTheStateDirIgnoresTheRecordsDirectory(t *testing.T) {
	t.Setenv(EnvDir, "/state/vmctl")
	if got := SiteInstructionsInStateDir("/vm"); got != "/vm/.site-instructions.json" {
		t.Fatalf("got %q", got)
	}
	if got := SiteInstructions("/vm"); got != "/state/vmctl/.site-instructions.json" {
		t.Fatalf("got %q", got)
	}
}

func TestSetMovesEveryRecord(t *testing.T) {
	t.Setenv(EnvDir, "/state/vmctl")
	for _, p := range []string{
		Ownerships("/x"), RecoveryConditions("/x"), RingWalk("/x"), RingWalkHistory("/x"),
		DeployRefreshPending("/x"), HostOpsState("/x"), RetentionManifest("/x"), SnapshotVaultRoots("/x"),
		DestructiveReceipts("/x"), ColdMovesDir("/x"), SiteInstructions("/x"), SwitchHold("/x"), HomeFirstStart("/x"),
	} {
		if !strings.HasPrefix(p, "/state/vmctl/") {
			t.Errorf("%q did not move", p)
		}
	}
}

func TestBlankIsUnset(t *testing.T) {
	t.Setenv(EnvDir, "   ")
	if got := Ownerships("/s"); got != "/s/ownerships.json" {
		t.Fatalf("got %q", got)
	}
}

// R4: no code outside this package builds a record's path by hand. See the package comment for
// what is and is not seen.

const genericName = "receipts" // a common word: flagged only beside a state directory in a path call

var pathCalls = map[string]bool{"Join": true, "Sprintf": true, "Clean": true, "ReadFile": true, "WriteFile": true,
	"Open": true, "OpenFile": true, "Create": true, "MkdirAll": true, "Mkdir": true, "Stat": true, "Lstat": true,
	"Remove": true, "RemoveAll": true, "Rename": true, "ReadDir": true, "CreateTemp": true, "MkdirTemp": true}

// hit says whether s IS a record's name or ends in "/<name>".
func hit(s string) (string, bool) {
	for _, n := range RecordNames() {
		if n == genericName {
			continue
		}
		if s == n || strings.HasSuffix(s, "/"+n) {
			return n, true
		}
	}
	return "", false
}

// fold evaluates a string expression made of literals, parentheses, "+" and package-level string
// constants or variables initialised the same way.
func fold(e ast.Expr, consts map[string]string) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", false
		}
		v, err := strconv.Unquote(x.Value)
		return v, err == nil
	case *ast.ParenExpr:
		return fold(x.X, consts)
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return "", false
		}
		l, ok1 := fold(x.X, consts)
		r, ok2 := fold(x.Y, consts)
		return l + r, ok1 && ok2
	case *ast.Ident:
		v, ok := consts[x.Name]
		return v, ok
	}
	return "", false
}

// packageConsts collects every constant and variable declared with a foldable value, at package
// level or inside any function body (by name alone: two of one name are over-approximated).
func packageConsts(files []*ast.File) map[string]string {
	consts := map[string]string{}
	for pass := 0; pass < 3; pass++ { // a constant may name an earlier one
		for _, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				gd, ok := n.(*ast.GenDecl)
				if !ok || (gd.Tok != token.CONST && gd.Tok != token.VAR) {
					return true
				}
				for _, sp := range gd.Specs {
					vs, ok := sp.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, nm := range vs.Names {
						if i < len(vs.Values) {
							if v, ok := fold(vs.Values[i], consts); ok {
								consts[nm.Name] = v
							}
						}
					}
				}
				return true
			})
		}
	}
	return consts
}

// scanGo returns what the guard finds in one package's non-test files.
func scanGo(fset *token.FileSet, files []*ast.File) []string {
	consts := packageConsts(files)
	var out []string
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				name := ""
				switch fn := x.Fun.(type) {
				case *ast.SelectorExpr:
					name = fn.Sel.Name
				case *ast.Ident:
					name = fn.Name
				}
				if !pathCalls[name] {
					return true
				}
				// consecutive foldable arguments: every run, every start, joined with "" and with "/"
				type arg struct {
					v  string
					ok bool
				}
				args := make([]arg, len(x.Args))
				stateSibling := false
				for i, a := range x.Args {
					args[i].v, args[i].ok = fold(a, consts)
					if !args[i].ok && strings.Contains(strings.ToLower(types.ExprString(a)), "state") {
						stateSibling = true
					}
				}
				for i := range args {
					if !args[i].ok {
						continue
					}
					joined, slashed := "", ""
					for j := i; j < len(args) && args[j].ok; j++ {
						joined += args[j].v
						if slashed != "" {
							slashed += "/"
						}
						slashed += args[j].v
						if n, ok := hit(joined); ok {
							out = append(out, fset.Position(x.Pos()).String()+": "+n+" (arguments joined: "+joined+")")
						} else if n, ok := hit(slashed); ok {
							out = append(out, fset.Position(x.Pos()).String()+": "+n+" (arguments joined: "+slashed+")")
						}
					}
					if args[i].v == genericName && stateSibling {
						out = append(out, fset.Position(x.Pos()).String()+": "+genericName+" beside a state directory")
					}
				}
			case ast.Expr:
				if v, ok := fold(x, consts); ok {
					if n, ok := hit(v); ok {
						out = append(out, fset.Position(x.Pos()).String()+": "+n+" (string: "+v+")")
					}
				}
			}
			return true
		})
	}
	// the same position can be found by a call and by its argument
	seen := map[string]bool{}
	uniq := out[:0]
	for _, o := range out {
		if !seen[o] {
			seen[o] = true
			uniq = append(uniq, o)
		}
	}
	return uniq
}

func parseDir(t *testing.T, fset *token.FileSet, dir string) []*ast.File {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, 0)
		if err == nil {
			files = append(files, f)
		}
	}
	return files
}

func TestNoGoCodeBuildsARecordPathByHand(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	var offenders []string
	for _, top := range []string{"internal", "cmd"} {
		_ = filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() || filepath.ToSlash(p) == "../../internal/vmrecords" {
				return nil
			}
			if files := parseDir(t, fset, p); len(files) > 0 {
				offenders = append(offenders, scanGo(fset, files)...)
			}
			return nil
		})
	}
	if len(offenders) > 0 {
		t.Fatalf("records named outside internal/vmrecords (use its functions):\n%s", strings.Join(offenders, "\n"))
	}
}

// The guard itself: each way of writing a record name by hand is found (a guard that finds none of
// them proves nothing). The sources are parsed, never compiled.
func TestTheGuardFindsTheWaysAroundIt(t *testing.T) {
	const src = `package x
import ("path/filepath"; "os")
const half = "ownership"
const whole = half + "s.json"
func f(stateDir string, dir string) {
	_ = filepath.Join(dir, "ownerships.json")
	_ = filepath.Join(dir, "ownership"+"s.json")
	_ = filepath.Join(dir, "ring-walk", ".json")
	_ = filepath.Join(dir, whole)
	_ = dir + "/" + "recovery-conditions.json"
	_ = "/var/lib/go-choir/vm-state/ring-walk-history.jsonl"
	const local = "recovery-"
	_ = filepath.Join(dir, local+"conditions.json")
	_ = filepath.Join(stateDir, "receipts", "other")
	_, _ = os.ReadFile(filepath.Join(stateDir, "cold-moves"))
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(scanGo(fset, []*ast.File{f}), "\n")
	for _, want := range []string{"ownerships.json", "ring-walk.json", "recovery-conditions.json", "ring-walk-history.jsonl", "receipts beside a state directory", "cold-moves"} {
		if !strings.Contains(got, want) {
			t.Errorf("the guard did not find %q in:\n%s", want, got)
		}
	}
	// five ways to write ownerships.json (whole, concatenated, constant, joined run... ) are all found
	if strings.Count(got, "ownerships.json") < 3 || strings.Count(got, "recovery-conditions.json") < 2 {
		t.Errorf("fewer than three finds of ownerships.json:\n%s", got)
	}
	// and a clean file is clean
	clean := `package y
import "path/filepath"
func g(dir string) string { return filepath.Join(dir, "receipts", "x") }
`
	f2, _ := parser.ParseFile(fset, "y.go", clean, 0)
	if r := scanGo(fset, []*ast.File{f2}); len(r) != 0 {
		t.Errorf("false positive: %v", r)
	}
}

// Scripts and nix: a record's name may appear only in a file that also names the records setting.
func TestScriptsAndNixNameRecordsOnlyWhereTheSettingIsRead(t *testing.T) {
	root := filepath.Join("..", "..")
	tokens := []string{"VMCTL_RECORDS_DIR", "OFFHOST_RECORDS_DIR", "vmRecordsDir"}
	var names []string
	for _, n := range RecordNames() {
		// "receipts" is a word and "cold-moves" is also a URL path (/internal/vmctl/cold-moves/stuck): a
		// script that reads either as a FILE also reads destructive.jsonl or ownerships.json beside it
		if n != genericName && n != "cold-moves" {
			names = append(names, n)
		}
	}
	isFixture := func(base string) bool { // tests build their own fixture trees
		return strings.HasPrefix(base, "test-") || strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "-test.sh") ||
			strings.Contains(base, "selftest") || strings.HasSuffix(base, "_test.py")
	}
	var offenders []string
	for _, top := range []string{"scripts", "nix"} {
		_ = filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || isFixture(d.Name()) {
				return nil
			}
			ext := filepath.Ext(d.Name())
			if top == "scripts" && ext != "" && ext != ".sh" && ext != ".py" && ext != ".mjs" {
				return nil
			}
			raw, rerr := os.ReadFile(p)
			if rerr != nil || len(raw) > 4<<20 {
				return nil
			}
			text := string(raw)
			readsSetting := false
			for _, tk := range tokens {
				if strings.Contains(text, tk) {
					readsSetting = true
				}
			}
			if readsSetting {
				return nil
			}
			for _, n := range names {
				if strings.Contains(text, n) {
					offenders = append(offenders, filepath.ToSlash(p)+": names "+n+" and does not name VMCTL_RECORDS_DIR (or OFFHOST_RECORDS_DIR, or vmRecordsDir)")
					break
				}
			}
			return nil
		})
	}
	if len(offenders) > 0 {
		t.Fatalf("%s", strings.Join(offenders, "\n"))
	}
}
