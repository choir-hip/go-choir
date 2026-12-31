package siterelay

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The route parity test (station G2 of docs/design/the-paper-on-a-site-2026-12-07.md).
// On 2026-12-06 the paper was moved to a site and published nothing for twenty
// hours because four routes it calls were not on the allowlist, and nothing
// connected "what a guest calls" to "what the door relays". The failure list:
//
//  1. every (method, route) a guest sends to a home service is in guestCalls,
//     and is either relayed for that method or listed closed with its reason;
//  2. a row listed closed that the door relays fails (the table cannot go
//     stale in the safe direction either);
//  3. a home route named in the code of a guest-side package (a string literal,
//     or a types constant) that no row of the table names fails, whatever its
//     method: the next route the pipeline needs is caught by this test and not
//     by silence;
//  4. a row names a service the door knows.
//
// What it cannot see: a path built at run time from parts (only the literal
// pieces are read, and a prefix literal is covered by any row under it); the
// method of a call (the table's methods are the author's reading of the call
// site, checked against the door but not against the call); a guest package
// that is not in guestPackages (the list is kept by hand); a route reached
// through a base URL taken from configuration with no home prefix in the
// literal.

type guestCall struct {
	service int
	methods string // "GET POST"
	path    string // "<x>" stands for one dynamic segment
	closed  string // "" relayed; else why the door keeps it closed
	// either marks a route another station is changing: the publication route
	// (P1, P2) is closed today and opens in that lane; either accepts both.
	either bool
}

func relayedCall(service int, methods, path string) guestCall {
	return guestCall{service: service, methods: methods, path: path}
}

func closedCall(service int, methods, path, why string) guestCall {
	return guestCall{service: service, methods: methods, path: path, closed: why}
}

const (
	whySelfDev      = "self-development from a site is a named residual of docs/reference/COLD-MOVE.md (owner question 6 of the paper-on-a-site design)"
	whyMirror       = "the capsule mirrors are ports 8088 and 8089, which the relay does not carry (a named residual of the runbook)"
	whyHostDiag     = "a diagnostic the host triggers; no guest sends it to home"
	whyPublication  = "owned by the publication lane (P1, P2)"
	whyEntityVisual = "entity visual enrichment triggers host-side Wikidata/Commons egress and image_attachments writes without a platform-tier gate; kept closed at the relay door until platform-tier gating and relayed E2E tests land (paper runs at home)"
)

var guestCalls = []guestCall{
	// gateway
	relayedCall(8084, "POST", "/provider/v1/inference"),
	relayedCall(8084, "POST", "/provider/v1/judgments"),
	relayedCall(8084, "POST", "/provider/v1/search"),
	relayedCall(8084, "POST", "/provider/v1/source-api"),
	relayedCall(8084, "POST", "/provider/v1/fetch"),
	relayedCall(8084, "GET", "/provider/anthropic/grant"),
	relayedCall(8084, "POST", "/provider/anthropic/v1/messages"),
	relayedCall(8084, "POST", "/provider/anthropic/v1/messages/count_tokens"),
	relayedCall(8084, "GET", "/provider/anthropic/v1/models"),
	// corpusd: boot and running
	relayedCall(8086, "POST", "/internal/computers/credentials/exchange"),
	relayedCall(8086, "POST", "/internal/computers/credentials/consume"),
	relayedCall(8086, "POST", "/internal/computers/credentials/renew"),
	relayedCall(8086, "POST", "/internal/computers/keys/realization-delivery"),
	relayedCall(8086, "GET", "/internal/computers/events/head"),
	relayedCall(8086, "GET", "/internal/computers/events/payload"),
	relayedCall(8086, "GET", "/internal/computers/events/replay"),
	relayedCall(8086, "POST", "/internal/computers/events/append"),
	relayedCall(8086, "POST", "/internal/computers/events/pin"),
	relayedCall(8086, "GET", "/internal/computers/keys/escrow/status"),
	relayedCall(8086, "GET", "/internal/computers/keys/escrow-public-key"),
	relayedCall(8086, "PUT", "/internal/computers/keys/escrow"),
	relayedCall(8086, "GET PUT", "/internal/computers/files/root"),
	relayedCall(8086, "GET", "/internal/computers/files/roots"),
	relayedCall(8086, "GET HEAD PUT", "/internal/computers/files/chunks/<digest>"),
	relayedCall(8086, "POST", "/internal/computers/files/held-chunks"),
	relayedCall(8086, "PUT", "/internal/computers/files/snapshot-root"),
	relayedCall(8086, "GET POST", "/internal/computers/checkpoints"),
	relayedCall(8086, "GET", "/internal/computers/checkpoints/list"),
	relayedCall(8086, "POST", "/internal/computers/verifier-key/preflight"),
	relayedCall(8086, "POST", "/internal/computers/route-projection-certificates"),
	relayedCall(8086, "GET POST", "/internal/computers/self-development/mode"),
	relayedCall(8086, "POST", "/internal/computers/self-development/consensus"),
	relayedCall(8086, "POST", "/internal/computers/self-development/package-publish"),
	relayedCall(8086, "GET", "/internal/computers/platform-updates/blob/<digest>"),
	relayedCall(8086, "POST", "/internal/computers/selfdev-builds"),
	relayedCall(8086, "GET", "/internal/computers/selfdev-builds/<job>"),
	closedCall(8086, "POST", "/internal/computers/platform-updates/offer", whyHostDiag),
	// corpusd: the platform routes a guest is bound to by (site, address)
	relayedCall(8086, "POST", "/internal/platform/images/search"),
	relayedCall(8086, "POST", "/internal/platform/images/view"),
	relayedCall(8086, "POST", "/internal/platform/images/forecast"),
	relayedCall(8086, "POST", "/internal/platform/images/forecast-settle"),
	relayedCall(8086, "GET", "/internal/platform/images/priors"),
	relayedCall(8086, "POST", "/internal/platform/publications/image"),
	relayedCall(8086, "POST", "/internal/platform/captures"),
	relayedCall(8086, "GET", "/internal/platform/captures/<id>"),
	relayedCall(8086, "GET", "/internal/platform/captures/bodies/<sha>"),
	relayedCall(8086, "GET", "/internal/platform/captures/by-url"),
	relayedCall(8086, "POST", "/internal/platform/captures/search"),
	relayedCall(8086, "POST", "/internal/platform/captures/neighbours"),
	relayedCall(8086, "POST", "/internal/platform/captures/page"),
	relayedCall(8086, "POST", "/internal/platform/captures/near"),
	relayedCall(8086, "POST", "/internal/platform/captures/edges"),
	relayedCall(8086, "POST", "/internal/platform/captures/texts"),
	relayedCall(8086, "GET", "/internal/platform/objects"),
	relayedCall(8086, "POST", "/internal/platform/search-leads"),
	relayedCall(8086, "POST", "/internal/platform/search-leads/by-capture"),
	relayedCall(8086, "POST", "/internal/platform/search-leads/by-conversation"),
	relayedCall(8086, "POST", "/internal/platform/search-leads/tried"),
	relayedCall(8086, "GET", "/internal/platform/published/search"),
	relayedCall(8086, "GET", "/internal/platform/published/ask"),
	relayedCall(8086, "GET", "/internal/platform/published/story"),
	relayedCall(8086, "GET", "/internal/platform/published/podcast"),
	relayedCall(8086, "GET", "/internal/platform/published/podcast-clips"),
	relayedCall(8086, "GET", "/internal/platform/publications/versions/<id>"),
	relayedCall(8086, "GET", "/internal/platform/publications/related"),
	relayedCall(8086, "GET", "/internal/platform/opeds"),
	relayedCall(8086, "GET", "/internal/platform/notices"),
	relayedCall(8086, "POST", "/internal/platform/oped-verdicts"),
	relayedCall(8086, "POST", "/internal/platform/support-verdicts"),
	relayedCall(8086, "POST", "/internal/platform/story-relations"),
	relayedCall(8086, "POST", "/internal/platform/front-editions"),
	relayedCall(8086, "POST", "/internal/platform/event-projections"),
	relayedCall(8086, "POST", "/internal/platform/story-entities"),
	relayedCall(8086, "POST", "/internal/platform/story-entities/candidates"),
	closedCall(8086, "POST", "/internal/platform/entities/visual", whyEntityVisual),
	// proxy
	// relayed since P1 and P2 (internal/proxy/publish_relayed.go) and WM8
	relayedCall(8082, "POST", "/internal/platform/texture/publications"),
	relayedCall(8082, "POST", "/internal/platform/worldmachine/anon-aggregates"),
	// vmctl
	relayedCall(8083, "POST", "/internal/vmctl/computers/capsule-reservations"),
	relayedCall(8083, "GET", "/internal/vmctl/computer-version-routes/resolve"),
	relayedCall(8083, "POST", "/internal/vmctl/computers/effective-release"),
	closedCall(8083, "POST", "/internal/vmctl/computer-version-routes/apply-self-development", whySelfDev),
	closedCall(8083, "POST", "/internal/vmctl/computer-version-routes/apply-platform-follow", whySelfDev),
	closedCall(8083, "POST", "/internal/vmctl/computer-version-inputs/resolve", whySelfDev),
	// maild
	relayedCall(8087, "GET", "/api/email/messages/<ref>"),
}

func concretePath(p string) string {
	for {
		i := strings.Index(p, "<")
		if i < 0 {
			return p
		}
		j := strings.Index(p[i:], ">")
		if j < 0 {
			return p
		}
		p = p[:i] + "x" + p[i+j+1:]
	}
}

func TestEveryGuestCallIsRelayedOrClosedWithAReason(t *testing.T) {
	known := map[int]bool{}
	for _, p := range Ports {
		known[p] = true
	}
	for _, c := range guestCalls {
		if !known[c.service] {
			t.Errorf("%s: service %d is not one the door knows", c.path, c.service)
		}
		for _, m := range strings.Fields(c.methods) {
			got := Allowed(c.service, m, concretePath(c.path))
			switch {
			case c.either:
			case c.closed == "" && !got:
				t.Errorf("a guest calls %d %s %s and the door does not relay it: relay it, or list it closed with its reason", c.service, m, c.path)
			case c.closed != "" && got:
				t.Errorf("%d %s %s is listed closed (%s) and the door relays it: update the table", c.service, m, c.path, c.closed)
			}
		}
	}
}

// guestPackages are the packages (and single files) whose code runs in a
// computer and calls a home service. Kept by hand: a new guest package is not
// seen until it is added here.
var guestPackages = []string{
	"gatewayruntime", "search", "hostfetch", "capsule", "selfdev", "autoputer",
	"computerevent", "snapshot", "researchtools", "agentcore", "hostbuild", "maildesk",
	"vmctl/route_client.go", "vmctl/reported_release.go",
}

var homePrefixes = []string{"/internal/computers/", "/internal/platform/", "/internal/vmctl/", "/provider/", "/api/email/"}

func isHomePath(s string) bool {
	for _, p := range homePrefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// typesPaths reads every string constant of internal/types that names a home
// route, by constant name.
func typesPaths(t *testing.T, root string) map[string]string {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, filepath.Join(root, "types"), func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, pkg := range pkgs {
		for _, f := range pkg.Files {
			for _, d := range f.Decls {
				gd, ok := d.(*ast.GenDecl)
				if !ok || gd.Tok != token.CONST {
					continue
				}
				for _, spec := range gd.Specs {
					vs := spec.(*ast.ValueSpec)
					for i, n := range vs.Names {
						if i >= len(vs.Values) {
							continue
						}
						lit, ok := vs.Values[i].(*ast.BasicLit)
						if !ok || lit.Kind != token.STRING {
							continue
						}
						if s, err := strconv.Unquote(lit.Value); err == nil && isHomePath(s) {
							out[n.Name] = s
						}
					}
				}
			}
		}
	}
	return out
}

// guestRouteNames returns every home route the guest packages name, with where.
func guestRouteNames(t *testing.T, root string) map[string]string {
	t.Helper()
	consts := typesPaths(t, root)
	found := map[string]string{}
	visit := func(file string) {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, file)
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					if s, err := strconv.Unquote(x.Value); err == nil && isHomePath(s) {
						// A literal that starts a query string names the path before it.
						found[strings.SplitN(s, "?", 2)[0]] = rel
					}
				}
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok && id.Name == "types" {
					if s, ok := consts[x.Sel.Name]; ok {
						found[s] = rel + " (types." + x.Sel.Name + ")"
					}
				}
			}
			return true
		})
	}
	for _, p := range guestPackages {
		full := filepath.Join(root, p)
		st, err := os.Stat(full)
		if err != nil {
			t.Fatalf("guest package %s: %v", p, err)
		}
		if !st.IsDir() {
			visit(full)
			continue
		}
		entries, err := os.ReadDir(full)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			visit(filepath.Join(full, e.Name()))
		}
	}
	return found
}

// bases are literals that are a strict prefix of rows and are a base URL, not
// a route: the code appends the rest at run time, and each rest is a row. A
// literal that is a strict prefix of rows and is not listed here FAILS, so a
// route built as base + "/new" cannot slip in under a row's stem.
var bases = map[string]string{
	"/provider/anthropic": "the capsule's model relay base (capsule/egress_model_relay.go); /grant, /v1/messages, /v1/models are rows",
}

func covered(literal string) bool {
	if _, ok := bases[literal]; ok {
		return true
	}
	for _, c := range guestCalls {
		p := c.path
		if i := strings.Index(p, "<"); i >= 0 {
			p = p[:i] // a dynamic row covers every path under its stem
			if strings.HasPrefix(literal, p) {
				return true
			}
		}
		if p == literal {
			return true
		}
	}
	return false
}

func TestEveryHomeRouteAGuestPackageNamesIsInTheTable(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..")
	found := guestRouteNames(t, root)
	if len(found) < 40 {
		t.Fatalf("the scan found %d home routes in the guest packages; it is not reading them", len(found))
	}
	var missing []string
	for lit, where := range found {
		if !covered(lit) {
			missing = append(missing, lit+"  (in "+where+")")
		}
	}
	sort.Strings(missing)
	for _, m := range missing {
		t.Errorf("a guest package names the home route %s and guestCalls has no row for it: add the row, and relay the route or list it closed with its reason", m)
	}
}

// The scan has to be able to fail: a route that is not in the table is found.
func TestTheScanFindsARouteThatIsNotInTheTable(t *testing.T) {
	if covered("/internal/platform/a-route-no-table-row-names") {
		t.Fatal("covered() accepts a route no row names")
	}
	if !covered("/internal/platform/story-entities/candidates") {
		t.Fatal("covered() does not accept a row's own path")
	}
}

// P5: the release report a computer sends vmctl at every boot is relayed for
// POST, and for no other method or route of the same directory.
func TestTheEffectiveReleaseReportIsRelayedForPostOnly(t *testing.T) {
	const route = "/internal/vmctl/computers/effective-release"
	if !Allowed(8083, "POST", route) {
		t.Error("POST effective-release is not relayed")
	}
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		if Allowed(8083, m, route) {
			t.Errorf("%s effective-release is relayed", m)
		}
	}
	for _, p := range []string{"/internal/vmctl/computers/effective-release/x", "/internal/vmctl/computers/capsule-reservations/x", "/internal/vmctl/computers/c1/move", "/internal/vmctl/computers"} {
		if Allowed(8083, "POST", p) {
			t.Errorf("POST %s is relayed", p)
		}
	}
	if Allowed(8086, "POST", route) {
		t.Error("the route is relayed at corpusd's port")
	}
}

// A path that climbs out of an allowed prefix is refused by the door's matcher,
// raw or encoded (the service would route the cleaned path).
func TestATraversalOutOfTheChunkPrefixIsNotRelayed(t *testing.T) {
	for _, p := range []string{
		"/internal/computers/files/chunks/../keys/escrow",
		"/internal/computers/files/chunks/../../events/append",
		"/internal/computers/files/chunks/%2e%2e/keys/escrow",
		"/internal/computers/files/chunks/..%2fkeys%2fescrow",
		"/internal/computers/files/chunks/a%2f..%2f..%2fkeys%2fescrow",
		"/internal/computers/files/chunks/a%5c..%5ckeys",
		"/internal/computers/files/chunks/./a",
		"/internal/computers/files/chunks//a",
	} {
		for _, m := range []string{"GET", "HEAD", "PUT"} {
			if Allowed(8086, m, p) {
				t.Errorf("%s %s is relayed", m, p)
			}
		}
	}
	if !Allowed(8086, "HEAD", "/internal/computers/files/chunks/"+strings.Repeat("a", 64)+"?computer_id=c") {
		t.Error("the plain probe is not relayed")
	}
}

// A literal that is a strict prefix of rows and is not a listed base is not
// covered by those rows.
func TestABareBaseLiteralIsNotCoveredByTheRowsUnderIt(t *testing.T) {
	for _, l := range []string{"/internal/platform", "/internal/computers/files", "/internal/vmctl/computers"} {
		if covered(l) {
			t.Errorf("%q is covered by the rows under it", l)
		}
	}
	if !covered("/provider/anthropic") {
		t.Error("the listed base is not covered")
	}
}

// A row relays the methods the guest uses on it and no others: the row's
// method set equals the union of the table's methods for the paths it matches.
// A method the handler never answers is no case for a guest, and was a way to
// reach a handler's 405 path (or, once, a decode before its authorization).
func TestEveryRowRelaysExactlyTheMethodsTheTableUses(t *testing.T) {
	for service, rows := range relayedRoutes {
		for _, r := range rows {
			want := map[string]bool{}
			for _, c := range guestCalls {
				if c.service != service || c.closed != "" {
					continue
				}
				p := concretePath(c.path)
				if (strings.HasSuffix(r.path, "/") && strings.HasPrefix(p, r.path) && len(p) > len(r.path)) || p == r.path {
					for _, m := range strings.Fields(c.methods) {
						want[m] = true
					}
				}
			}
			got := map[string]bool{}
			for _, m := range strings.Fields(r.methods) {
				got[m] = true
			}
			if len(want) == 0 {
				t.Errorf("%d %s %s: the table has no guest call for this row", service, r.methods, r.path)
				continue
			}
			for m := range got {
				if !want[m] {
					t.Errorf("%d %s: the row relays %s and no guest call in the table uses it", service, r.path, m)
				}
			}
			for m := range want {
				if !got[m] {
					t.Errorf("%d %s: the table uses %s and the row does not relay it", service, r.path, m)
				}
			}
		}
	}
}
