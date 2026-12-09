package gateway

// The supply alerts read the gateway's journal, so a line a caller can forge
// must not start with the gateway's own words (docs/problems/gateway-log-lines-
// carry-raw-guest-strings-2026-11-22.md). Failure list, written first:
//  L1  a log.Printf in this package prints, with a bare %s or %v, a string
//      derived from the request: the decoded request body (an identifier named
//      req), a peer address, an HTTP request's header, URL, form, host, remote
//      address or user agent (selectors on an identifier named r), or a local
//      variable assigned from any of those in the same function, however many
//      assignments away, or a call wrapping one of them (strings.TrimSpace(req.X),
//      fmt.Sprint(req.X), r.Header.Get(...)). An embedded newline becomes a new
//      journal entry that can begin "gateway: ".
//  L2  the authentication-denied lines print the auth error bare.
//
// WHAT THIS CATCHES, exactly: log.Printf calls with a literal format string in a
// non-test file of this package; each %s or %v whose argument mentions, at any
// depth (so strings.TrimSpace(req.X) and fmt.Sprint(req.X) are caught), the
// identifier req or peer, or one of r.Header, r.URL, r.Form, r.PostForm, r.Host,
// r.RemoteAddr, r.UserAgent, r.Referer, r.Body, unless the argument is wrapped in
// logField, logText, logModelField or strconv.Quote, or is named in logGuardAllowed
// (by file and enclosing function). In the authentication-denied lines the err
// argument is also checked.
// WHAT IT DOES NOT: a local variable assigned from req, peer or r.* (a trial of
// following those flagged 24 lines in this package today, nearly all of them not
// caller text, so it is not done), another logger (slog, log.Println, a helper that
// prints), a format string that is not a literal, indexed or starred verbs (%[2]s,
// %*s), a struct field of another variable, a function return, a closure or another
// function, a value reaching the line through fmt.Errorf text logged later, or any
// package but this one. The computerID values in the other lines come
// from the authenticated credential, not from the request, and are not flagged.
// A reviewer adding a log line that prints caller text still has to quote it.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var logVerb = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z%]`)

// allowed: file, enclosing function and argument as written, each with its reason.
var logGuardAllowed = map[string]string{
	"handlers.go req.Stream":                  "a bool of the decoded request",
	"handlers.go provider.SummarizeMedia()":   "image counts and 12-hex digests or LogField'd refs (provider/media.go), never caller text",
	"handlers.go HandleEnsureCredential peer": "a peer address parsed with net.ParseIP and checked against the guest range before it is logged",
}

var quotingCalls = map[string]bool{"logField": true, "logText": true, "logModelField": true, "strconv.Quote": true}

var requestSelectors = map[string]bool{"Header": true, "URL": true, "Form": true, "PostForm": true, "Host": true,
	"RemoteAddr": true, "UserAgent": true, "Referer": true, "Body": true}

// mentions walks e and reports whether it names a tainted identifier or a request
// selector, not looking inside a quoting call.
func mentions(e ast.Node, tainted map[string]bool) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if found {
			return false
		}
		switch x := n.(type) {
		case *ast.CallExpr:
			if quotingCalls[exprText(x.Fun)] {
				return false
			}
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && id.Name == "r" && requestSelectors[x.Sel.Name] {
				found = true
				return false
			}
		case *ast.Ident:
			if tainted[x.Name] {
				found = true
			}
		}
		return !found
	})
	return found
}

// taintedIn is the identifiers a log argument may not mention bare: the decoded request
// and a peer address. It does NOT follow locals assigned from them: a trial of that
// (2026-12-09) flagged 24 lines in this package today, almost all values that are not
// caller text (a bool, a stored identity, an enum), so it was not kept.
func taintedIn(*ast.FuncDecl) map[string]bool {
	return map[string]bool{"req": true, "peer": true}
}

// logArgBad is the rule for one %s or %v argument of a log.Printf with this format.
func logArgBad(format string, arg ast.Expr, tainted map[string]bool) bool {
	return mentions(arg, tainted) ||
		(strings.Contains(format, "authentication denied") && mentions(arg, map[string]bool{"err": true}))
}

func TestNoBareRequestOrPeerStringInGatewayLogLines(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fs := token.NewFileSet()
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fs, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range af.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			tainted := taintedIn(fn)
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok || len(c.Args) == 0 {
					return true
				}
				se, ok := c.Fun.(*ast.SelectorExpr)
				if !ok || se.Sel.Name != "Printf" {
					return true
				}
				if id, ok := se.X.(*ast.Ident); !ok || id.Name != "log" {
					return true
				}
				lit, ok := c.Args[0].(*ast.BasicLit)
				if !ok {
					return true
				}
				checked++
				k := 0
				for _, v := range logVerb.FindAllString(lit.Value, -1) {
					if v == "%%" {
						continue
					}
					k++
					if k >= len(c.Args) || !(strings.HasSuffix(v, "s") || strings.HasSuffix(v, "v")) {
						continue
					}
					arg := exprText(c.Args[k])
					bad := logArgBad(lit.Value, c.Args[k], tainted)
					if bad && logGuardAllowed[f+" "+arg] == "" && logGuardAllowed[f+" "+fn.Name.Name+" "+arg] == "" {
						t.Errorf("%s: log.Printf in %s prints %s with %s unquoted; pass it through logField or logText", fs.Position(c.Pos()), fn.Name.Name, arg, v)
					}
				}
				return true
			})
		}
	}
	// The package has 78 literal-format log.Printf calls today. The floor only
	// proves the guard is reading the package (an empty glob or a changed layout
	// would leave it checking nothing); 50 leaves room to delete lines without
	// failing, and a drop below it is a reason to look, not a line count to keep.
	if checked < 50 {
		t.Fatalf("the guard looked at only %d log.Printf calls; it is not reading the package", checked)
	}
}

// The guard catches what its header says it catches (a seeded violation of each shape).
func TestLogGuardCatchesTheShapesItClaims(t *testing.T) {
	src := `package x
import ("log";"net/http";"strings";"fmt")
func a(req Req) { log.Printf("x %s", req.Name) }
func b(req Req) { log.Printf("x %s", strings.TrimSpace(req.Name)) }
func c(req Req) { log.Printf("x %v", fmt.Sprint(req.Name)) }
func d(r *http.Request) { log.Printf("x %s", r.Header.Get("A")) }
func e(req Req) { v := strings.TrimSpace(req.Name); log.Printf("x %s", v) }
func f(req Req) { log.Printf("x %s", logField(req.Name, 9)) }
func g(auth string) { log.Printf("authentication denied: %v", err) }
func h(err error) { log.Printf("something else: %v", err) }
`
	af, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	flagged := map[string]bool{}
	for _, d := range af.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		tainted := taintedIn(fn)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok && exprText(c.Fun) == "log.Printf" && len(c.Args) > 1 {
				lit, _ := c.Args[0].(*ast.BasicLit)
				if lit != nil && logArgBad(lit.Value, c.Args[1], tainted) {
					flagged[fn.Name.Name] = true
				}
			}
			return true
		})
	}
	if flagged["h"] {
		t.Errorf("the guard flags a plain err outside the authentication-denied lines")
	}
	for _, name := range []string{"a", "b", "c", "d", "g"} {
		if !flagged[name] {
			t.Errorf("the guard does not flag shape %s", name)
		}
	}
	if flagged["e"] {
		t.Errorf("the guard follows a local, which its header says it does not")
	}
	if flagged["f"] {
		t.Errorf("the guard flags a quoted value")
	}
}

func exprText(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return exprText(x.X) + "." + x.Sel.Name
	case *ast.CallExpr:
		return exprText(x.Fun) + "()"
	}
	return "?"
}
