package siterelay

import (
	"net/http"
	"strings"
)

// What a computer must reach to do its job, kept next to the allowlist it is
// checked against (docs/design/the-paper-on-a-site-2026-12-07.md, G1). The cold
// mover asks this before it holds anything: a computer is not moved to a site
// that cannot carry its work. The check reads Allowed, the relay's own rule, so
// a refusal ends the day the route is relayed, with no setting to turn it off.
//
// The table is a person's list (the audit of that design, section 1.1); the
// parity test of station G2 keeps it honest. Each entry names a route a
// guest-side caller builds, the way the relay will see it.

// Need is one guest call to a home service.
type Need struct {
	Service int    // the service's port at home: 8082 proxy, 8083 vmctl, 8086 corpusd
	Method  string // the HTTP method the guest sends
	Path    string // the path the guest sends
	Why     string // what the computer cannot do while the route is closed
}

// String names the route for a refusal.
func (n Need) String() string {
	return n.Method + " " + n.Path + " (" + n.Why + ")"
}

// platformNeeds: what the platform computer (the paper) must reach: it exists
// to publish. Rows 43, 39, 40, 41, 42 and 23 of the audit.
var platformNeeds = []Need{
	{8082, http.MethodPost, "/internal/platform/texture/publications", "the platform computer publishes a story through this route"},
	{8086, http.MethodPost, "/internal/platform/support-verdicts", "its citation verdicts reach the published check overlay through this route"},
	{8086, http.MethodPost, "/internal/platform/story-relations", "a story's relations are validated and exported through this route"},
	{8086, http.MethodPost, "/internal/platform/front-editions", "the Paper exports its Front edition"},
	{8086, http.MethodPost, "/internal/platform/event-projections", "the Paper exports its event projection"},
	{8086, http.MethodPost, "/internal/platform/story-entities", "a story's entities are validated and exported through this route"},
	{8086, http.MethodPost, "/internal/platform/story-entities/candidates", "a story is analysed against candidate entities through this route"},
	{8086, http.MethodPut, "/internal/computers/files/snapshot-root", "a snapshot is declared complete through this route"},
}

// limits: what any computer on a site cannot do today, from the audit's rows
// that are closed. A move of an ordinary computer is admitted with these said
// in its receipt; a limit that has since been relayed is not said.
var limits = []Need{
	{8082, http.MethodPost, "/internal/platform/texture/publications", "cannot publish a story"},
	{8086, http.MethodPost, "/internal/platform/support-verdicts", "citation verdicts are not published"},
	{8086, http.MethodPost, "/internal/platform/story-relations", "story relations are not recorded"},
	{8086, http.MethodPost, "/internal/platform/front-editions", "the Front edition cannot be committed"},
	{8086, http.MethodPost, "/internal/platform/event-projections", "the event projection cannot be committed"},
	{8086, http.MethodPost, "/internal/platform/story-entities", "story entities are not recorded"},
	{8086, http.MethodPost, "/internal/platform/story-entities/candidates", "story analysis has no candidate entities"},
	{8086, http.MethodPut, "/internal/computers/files/snapshot-root", "no snapshot completes, so the replay a rebuild needs grows"},
	{8086, http.MethodPut, "/internal/computers/keys/escrow", "a computer that never escrowed its disk key cannot do it from a site"},
	{8086, http.MethodHead, "/internal/computers/files/chunks/0000", "the chunk-held probe fails and chunks are sent again"},
	{8083, http.MethodPost, "/internal/vmctl/computers/effective-release", "home's record of the release it runs goes stale"},
	{8083, http.MethodPost, "/internal/vmctl/computer-version-routes/apply-self-development", "route projection for self-development fails"},
	{8083, http.MethodPost, "/internal/vmctl/computer-version-routes/apply-platform-follow", "route projection for platform follow fails"},
	{8083, http.MethodPost, "/internal/vmctl/computer-version-inputs/resolve", "route projection inputs cannot be resolved"},
}

// ModuleMirrorLimit is the one limit no route table can show: the two package
// mirrors a capsule fetches from are on ports the relay does not carry at all.
const ModuleMirrorLimit = "a capsule build that fetches a Go module or a package fails (ports 8088 and 8089 are not relayed)"

// classNeeds is the CLOSED set of warmness classes (internal/vmctl/warmness_policy.go
// is the authority; a vmctl test fails when a class exists there that has no row
// here) and what each must reach. A class not in this map is not admitted to a
// site: unknown is a refusal, never "needs nothing".
var classNeeds = map[string][]Need{
	"critical_protected": platformNeeds,
	"public_platform":    platformNeeds,
	"primary":            nil,
	"premium_always_on":  nil,
	"test":               nil,
}

// KnownClasses lists the classes the table covers.
func KnownClasses() []string {
	out := make([]string, 0, len(classNeeds))
	for c := range classNeeds {
		out = append(out, c)
	}
	return out
}

// NeedsOf is the routes a computer of this warmness class must reach, and whether
// the class is one the table knows. The platform classes need the publication
// path; the other known classes need none and say their limits instead (Limits).
// An unknown or empty class returns false: the caller refuses.
func NeedsOf(class string) ([]Need, bool) {
	needs, ok := classNeeds[strings.TrimSpace(class)]
	return append([]Need(nil), needs...), ok
}

// Closed returns the needs the relay does not carry today.
func Closed(needs []Need) []Need { return ClosedBy(needs, Allowed) }

// ClosedBy is Closed against another rule than the relay's (a test relays a
// route by passing its own).
func ClosedBy(needs []Need, allows func(service int, method, requestURI string) bool) []Need {
	var out []Need
	for _, n := range needs {
		if !allows(n.Service, n.Method, n.Path) {
			out = append(out, n)
		}
	}
	return out
}

// Limits is what a computer on a site cannot do now, in the relay's own words:
// the audited routes that are closed.
func Limits() []Need { return LimitsBy(Allowed) }

// LimitsBy is Limits against another rule.
func LimitsBy(allows func(service int, method, requestURI string) bool) []Need {
	return ClosedBy(limits, allows)
}
