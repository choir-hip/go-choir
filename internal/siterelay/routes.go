package siterelay

import (
	"net/http"
	"net/url"
	"path"
	"strings"
)

// What the ingress relays, per home service (station R1). Default deny: a route
// not on this list is refused at the door (403 service_restricted), whatever
// the service would have done with it. The list is the table of
// docs/reference/COLD-MOVE.md, "What home must accept from a relayed guest",
// and nothing more; every route on it is one the home service judges by the
// guest's (site, address) pair (internal/guestident) or by an epoch-bound
// credential, and checks the relayed site against the computer's placement
// (placement.ServesRelayed).
//
// Left closed on purpose, named so a reader does not take their absence for an
// oversight (each is also refused inside the service for a request with a relay
// header, placement.Relayed, where it is a mint, an import or an operator act):
//
//	corpusd  credentials/issue (the issuer's mint), lifecycle/control,
//	         platform-updates/offer (operator mint), keys/unwrap-requests*
//	         and keys/transparency-head, verifier-key/repin, checkpoints/verdict,
//	         tape/bundle, packages, listings, every
//	         /internal/platform route that is not in the list below
//	         (publications/*, texture/*, podcasts, takes, account purge,
//	         artifact-gc, vectors/import), the operator routes;
//	gateway  credentials/issue|ensure|forget, placement/fence (the epoch push),
//	         spend, breakers, host/judgments, models, openai/*, search/health*;
//	vmctl    everything but the two guest routes and /health: resolve, lookup,
//	         lookup-guest, stop, remove, move, placements, sites, account/*,
//	         refresh, every operator route;
//	proxy    everything but the publication route (the object-graph routes a
//	         guest reaches at the proxy, captures, verdicts, feeds, are closed);
//	maild    everything but the message read.
type route struct {
	path    string // exact path, or a prefix when it ends in "/"
	methods string // "GET POST": the methods the route answers for a guest
}

func (r route) matches(method, p string) bool {
	if !strings.Contains(" "+r.methods+" ", " "+method+" ") {
		return false
	}
	if strings.HasSuffix(r.path, "/") {
		return strings.HasPrefix(p, r.path) && len(p) > len(r.path)
	}
	return p == r.path
}

func exact(p, methods string) route  { return route{path: p, methods: methods} }
func prefix(p, methods string) route { return route{path: p + "/", methods: methods} }

// relayedRoutes maps a service port to the routes a relayed guest may reach.
var relayedRoutes = map[int][]route{
	// proxy: the publication route and the opt-in anonymous aggregate submit
	// route only. Both enforce host-authoritative owneract checks on the proxy
	// (port 8082) before touching corpusd; every other proxy route stays closed.
	8082: {
		exact("/internal/platform/texture/publications", "POST"),
		exact("/internal/platform/worldmachine/anon-aggregates", "POST"),
	},
	// vmctl
	8083: {
		exact("/internal/vmctl/computers/capsule-reservations", "POST"),
		exact("/internal/vmctl/computer-version-routes/resolve", "GET"),
		// the computer's report of the release it runs; vmctl binds the
		// caller by (site, address) and takes the computer from the binding
		exact("/internal/vmctl/computers/effective-release", "POST"),
	},
	// gateway
	8084: {
		exact("/provider/v1/inference", "POST"),
		exact("/provider/v1/judgments", "POST"),
		exact("/provider/v1/search", "POST"),
		exact("/provider/v1/source-api", "POST"),
		exact("/provider/v1/fetch", "POST"),
		prefix("/provider/anthropic", "GET POST"),
	},
	// corpusd
	8086: {
		// boot
		exact("/internal/computers/credentials/exchange", "POST"),
		exact("/internal/computers/credentials/consume", "POST"),
		exact("/internal/computers/keys/realization-delivery", "POST"),
		exact("/internal/computers/events/head", "GET"),
		exact("/internal/computers/events/replay", "GET"),
		exact("/internal/computers/events/payload", "GET"),
		exact("/internal/computers/events/append", "POST"),
		exact("/internal/computers/events/pin", "POST"),
		// running
		exact("/internal/computers/credentials/renew", "POST"),
		exact("/internal/computers/keys/escrow", "PUT"),
		exact("/internal/computers/keys/escrow/status", "GET"),
		exact("/internal/computers/keys/escrow-public-key", "GET"),
		exact("/internal/computers/files/root", "GET PUT"),
		exact("/internal/computers/files/roots", "GET"),
		prefix("/internal/computers/files/chunks", "GET HEAD PUT"),
		// the batch form of the HEAD above: which of these digests are held
		// (same capability, append scope and namespace as the HEAD)
		exact("/internal/computers/files/held-chunks", "POST"),
		exact("/internal/computers/files/snapshot-root", "PUT"),
		exact("/internal/computers/checkpoints", "GET POST"),
		exact("/internal/computers/checkpoints/list", "GET"),
		exact("/internal/computers/verifier-key/preflight", "POST"),
		exact("/internal/computers/route-projection-certificates", "POST"),
		prefix("/internal/computers/platform-updates/blob", "GET"),
		exact("/internal/computers/self-development/mode", "GET POST"),
		exact("/internal/computers/self-development/consensus", "POST"),
		exact("/internal/computers/self-development/package-publish", "POST"),
		// the self-development host build (station SD1 of
		// docs/design/self-development-on-a-site-2026-12-09.md): the
		// capability verifier reaches the fence and the relayed-site check
		// (placement.ServesRelayed), and the route answers the fence's typed
		// refusals. The build runs at home under section 5's two-lane bounds.
		// SD4 takes this entry back out, when the route terminates on the site.
		exact("/internal/computers/selfdev-builds", "POST"),
		prefix("/internal/computers/selfdev-builds", "GET"),
		// the platform read routes (a guest bound by (site, address))
		exact("/internal/platform/images/search", "POST"),
		exact("/internal/platform/images/view", "POST"),
		exact("/internal/platform/images/forecast", "POST"),
		exact("/internal/platform/images/forecast-settle", "POST"),
		exact("/internal/platform/images/priors", "GET"),
		exact("/internal/platform/publications/image", "POST"),
		exact("/internal/platform/captures", "POST"),
		prefix("/internal/platform/captures", "GET POST"),
		exact("/internal/platform/objects", "GET"),
		prefix("/internal/platform/published", "GET"),
		exact("/internal/platform/opeds", "GET"),
		exact("/internal/platform/notices", "GET"),
		exact("/internal/platform/oped-verdicts", "POST"),
		// search leads: the research desk's reads and writes, judged by the
		// same (site, address) binding and owner/computer match as captures
		exact("/internal/platform/search-leads", "POST"),
		prefix("/internal/platform/search-leads", "POST"),
		prefix("/internal/platform/publications/versions", "GET"),
		exact("/internal/platform/publications/related", "GET"),
		// the story pipeline's writes: each handler admits only the guest
		// vmctl binds to exactly the owner and computer the body names
		// (requireInternalOrBoundGuestWrite), writes under that owner, and
		// the three entity and relation routes only for a platform-tier
		// computer. POST only; the handlers cap the body (1 to 4 MiB) and the
		// relay's own cap applies first.
		exact("/internal/platform/support-verdicts", "POST"),
		exact("/internal/platform/story-relations", "POST"),
		exact("/internal/platform/front-editions", "POST"),
		exact("/internal/platform/event-projections", "POST"),
		exact("/internal/platform/story-entities", "POST"),
		exact("/internal/platform/story-entities/candidates", "POST"),
	},
	// maild
	8087: {
		prefix("/api/email/messages", "GET"),
	},
}

// Allowed reports whether the ingress relays method and requestURI to the
// service. GET /health is relayed to every service. A path that is not
// already clean (a dot segment, a doubled slash), a backslash, or an encoded
// slash or backslash is refused: the service would route a different path
// from the one that was matched here.
func Allowed(service int, method, requestURI string) bool {
	// Origin-form only: an absolute-URI target ("http://host/path", "//host/path")
	// would be matched by its path here and routed by its host elsewhere.
	if !strings.HasPrefix(requestURI, "/") || strings.HasPrefix(requestURI, "//") {
		return false
	}
	t, err := url.ParseRequestURI(requestURI)
	if err != nil || t.Scheme != "" || t.Host != "" {
		return false
	}
	p := t.Path
	if p == "" || strings.Contains(p, "\\") || strings.Contains(p, "\x00") {
		return false
	}
	if esc := strings.ToLower(t.EscapedPath()); strings.Contains(esc, "%2f") || strings.Contains(esc, "%5c") {
		return false
	}
	if c := path.Clean(p); c != strings.TrimSuffix(p, "/") && c != p {
		return false
	}
	if method == http.MethodGet && p == "/health" {
		return true
	}
	for _, r := range relayedRoutes[service] {
		if r.matches(method, p) {
			return true
		}
	}
	return false
}

// RoutePattern is the allowlist row a request matches, "METHOD path" with a
// prefix row's trailing slash ("PUT /files/"), or "" when the door does not
// relay it. It is what a log line names instead of the raw path, which may
// hold an id. Call it only for a request Allowed accepts.
func RoutePattern(service int, method, requestURI string) string {
	t, err := url.ParseRequestURI(requestURI)
	if err != nil {
		return ""
	}
	if method == http.MethodGet && t.Path == "/health" {
		return "GET /health"
	}
	for _, r := range relayedRoutes[service] {
		if r.matches(method, t.Path) {
			return method + " " + r.path
		}
	}
	return ""
}

// RelayedRoutes lists the allowlist (service, method, path) for tests and
// the change record.
func RelayedRoutes() map[int][]string {
	out := map[int][]string{}
	for svc, rs := range relayedRoutes {
		for _, r := range rs {
			out[svc] = append(out[svc], r.methods+" "+r.path)
		}
	}
	return out
}

// namedClosedRoutes are routes the door keeps closed on purpose and that a
// refusal log should name, because their refusal is the cause of work a site's
// computer cannot finish. They are not an allowlist: nothing here is relayed,
// and Allowed never reads this table. A name is a fixed label, never the raw
// path, so a job id in the path does not reach the log. The table is empty
// today: the host build route was named here until station SD1 of
// docs/design/self-development-on-a-site-2026-12-09.md relayed it (owner
// ruling R13, 2026-12-09).
var namedClosedRoutes = map[int][]route{}

// ClosedRoutePattern is the fixed label of a closed route named in
// namedClosedRoutes ("POST /path (closed)", a prefix row with its trailing
// slash), or "" for any other route. Call it only for a request Allowed
// refused.
func ClosedRoutePattern(service int, method, requestURI string) string {
	t, err := url.ParseRequestURI(requestURI)
	if err != nil {
		return ""
	}
	for _, r := range namedClosedRoutes[service] {
		if r.matches(method, t.Path) {
			return method + " " + r.path + " (closed)"
		}
	}
	return ""
}

// RefusalFor is the typed refusal of a route the door does not relay. Every
// closed route answers the same: restricted.
func RefusalFor(service int, method, requestURI string) (code, message string) {
	return "service_restricted", "this route is not relayed to home"
}
