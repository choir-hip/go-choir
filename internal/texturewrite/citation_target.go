package texturewrite

import (
	"net/url"
	"os"
	"strings"
)

// The public base URL settings mirror internal/publicsite, the one place the
// paper's public host is configured. This package is in the guest floor, and
// publicsite is not, so the floor keeps the same env/default check here
// instead of pulling publicsite into the floor's hash.
const (
	publicBaseURLEnv     = "CORPUSD_PUBLIC_BASE_URL"
	defaultPublicBaseURL = "https://choir.news"
)

func configuredPublicBaseURL() string {
	if v := strings.TrimRight(strings.TrimSpace(os.Getenv(publicBaseURLEnv)), "/"); v != "" {
		return v
	}
	return defaultPublicBaseURL
}

// ChoirStoryRoute returns the bare Choir story route a cited capture URL
// names on a Choir-owned host: /pub/texture/<slug> for a public page or
// /api/platform/publications/export?route=/pub/texture/<slug> for the plain
// text export research reads. Empty when the URL names no Choir story route.
// It is metadata only: resolve and clients still verify the route through the
// platform's active publication graph (classifyOwnURL).
func ChoirStoryRoute(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || !choirOwnedHost(u.Hostname()) {
		return ""
	}
	path := strings.Trim(u.Path, "/")
	route := ""
	switch {
	case path == "api/platform/publications/export":
		route = strings.TrimSpace(u.Query().Get("route"))
	case strings.HasPrefix(u.Path, "/pub/texture/"):
		route = u.Path
	default:
		return ""
	}
	if !strings.HasPrefix(route, "/pub/texture/") {
		return ""
	}
	rest := strings.TrimPrefix(route, "/pub/texture/")
	if i := strings.Index(rest, "/"); i >= 0 {
		version := rest[i+1:]
		if !isStoryVersionSegment(version) {
			return ""
		}
		rest = rest[:i]
	}
	rest = strings.Trim(rest, "/")
	if rest == "" {
		return ""
	}
	return "/pub/texture/" + rest
}

func choirOwnedHost(host string) bool {
	host = normalizeChoirHost(host)
	if host == "" {
		return false
	}
	if hostServedBy(host, "choir.news") {
		return true
	}
	base := configuredPublicBaseURL()
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	return hostServedBy(host, normalizeChoirHost(u.Hostname()))
}

func normalizeChoirHost(host string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "www."), "."))
}

func hostServedBy(host, base string) bool {
	return base != "" && (host == base || strings.HasSuffix(host, "."+base))
}

func isStoryVersionSegment(seg string) bool {
	if len(seg) < 2 || (seg[0] != 'v' && seg[0] != 'V') {
		return false
	}
	for _, r := range seg[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
