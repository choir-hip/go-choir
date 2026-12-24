package texturewrite

import (
	"net/url"
	"os"
	"strconv"
	"strings"
)

const publicationVersionCanonicalPrefix = "obj:choir.publication_version:"

// PublishedStoryRef identifies an own Choir published story in the corpus
// without treating it as an external web capture.
type PublishedStoryRef struct {
	VersionID     string
	PublicationID string
	Route         string
	Revision      int
}

// CanonicalKey returns a stable key for lookup/caching of this story ref.
func (r PublishedStoryRef) CanonicalKey() string {
	if r.VersionID != "" {
		return r.VersionID
	}
	if r.Route != "" {
		if r.Revision > 0 {
			return r.Route + "/v" + strconv.Itoa(r.Revision)
		}
		return r.Route
	}
	if r.PublicationID != "" {
		if r.Revision > 0 {
			return r.PublicationID + "-v" + strconv.Itoa(r.Revision)
		}
		return r.PublicationID
	}
	return ""
}

// ParsePublishedStoryRef parses a corpus-native handle to an own published
// Choir story:
//   - canonical obj:choir.publication_version:<owner>:<suffix>
//   - pub:/pub/texture/<slug>[/v<n>]
//   - /pub/texture/<slug>[/v<n>]
//   - pub-<32 lowercase hex>[-v<n>]
//   - Choir-owned http/https story or /api/platform/publications/export URL
//
// It rejects external hosts, forged subdomains, traversal, control chars,
// whitespace, v0/negative versions, and non-story paths.
func ParsePublishedStoryRef(raw string) (PublishedStoryRef, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return PublishedStoryRef{}, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == 0x7f {
			return PublishedStoryRef{}, false
		}
	}
	if strings.HasPrefix(s, publicationVersionCanonicalPrefix) {
		rest := strings.TrimPrefix(s, publicationVersionCanonicalPrefix)
		parts := strings.Split(rest, ":")
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return PublishedStoryRef{}, false
		}
		if strings.Contains(rest, "/") || strings.Contains(rest, "\\") || strings.Contains(rest, "..") {
			return PublishedStoryRef{}, false
		}
		return PublishedStoryRef{VersionID: s}, true
	}
	if strings.HasPrefix(s, "pub:") {
		bare, rev, ok := parseStoryRouteWithVersion(strings.TrimPrefix(s, "pub:"))
		if !ok {
			return PublishedStoryRef{}, false
		}
		return PublishedStoryRef{Route: bare, Revision: rev}, true
	}
	if strings.HasPrefix(s, "/pub/texture/") {
		bare, rev, ok := parseStoryRouteWithVersion(s)
		if !ok {
			return PublishedStoryRef{}, false
		}
		return PublishedStoryRef{Route: bare, Revision: rev}, true
	}
	if pubID, rev, ok := parsePubHexRef(s); ok {
		return PublishedStoryRef{PublicationID: pubID, Revision: rev}, true
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || !choirOwnedHost(u.Hostname()) {
		return PublishedStoryRef{}, false
	}
	path := strings.Trim(u.Path, "/")
	route := ""
	switch {
	case path == "api/platform/publications/export":
		route = strings.TrimSpace(u.Query().Get("route"))
	case strings.HasPrefix(u.Path, "/pub/texture/"):
		route = u.Path
	default:
		return PublishedStoryRef{}, false
	}
	bare, rev, ok := parseStoryRouteWithVersion(route)
	if !ok {
		return PublishedStoryRef{}, false
	}
	return PublishedStoryRef{Route: bare, Revision: rev}, true
}

func parseStoryRouteWithVersion(raw string) (bare string, rev int, ok bool) {
	if !strings.HasPrefix(raw, "/pub/texture/") {
		return "", 0, false
	}
	if strings.ContainsAny(raw, "\\?#") || strings.Contains(raw, "..") {
		return "", 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] <= 0x20 || raw[i] == 0x7f {
			return "", 0, false
		}
	}
	rest := strings.TrimSuffix(strings.TrimPrefix(raw, "/pub/texture/"), "/")
	if rest == "" {
		return "", 0, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) > 2 {
		return "", 0, false
	}
	slug := parts[0]
	if !isSafeStorySlug(slug) {
		return "", 0, false
	}
	if len(parts) == 2 {
		verSeg := parts[1]
		if !isStoryVersionSegment(verSeg) {
			return "", 0, false
		}
		n, err := strconv.Atoi(verSeg[1:])
		if err != nil || n <= 0 {
			return "", 0, false
		}
		rev = n
	}
	return "/pub/texture/" + slug, rev, true
}

func isSafeStorySlug(slug string) bool {
	if slug == "" || strings.HasPrefix(slug, ".") || strings.HasSuffix(slug, ".") || strings.Contains(slug, "..") {
		return false
	}
	for i := 0; i < len(slug); i++ {
		c := slug[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
		if !ok {
			return false
		}
	}
	return true
}

func parsePubHexRef(s string) (pubID string, rev int, ok bool) {
	if !strings.HasPrefix(s, "pub-") {
		return "", 0, false
	}
	rest := strings.TrimPrefix(s, "pub-")
	hexPart := rest
	if i := strings.Index(rest, "-v"); i >= 0 {
		hexPart = rest[:i]
		verStr := rest[i+2:]
		if verStr == "" {
			return "", 0, false
		}
		n, err := strconv.Atoi(verStr)
		if err != nil || n <= 0 {
			return "", 0, false
		}
		rev = n
	}
	if len(hexPart) != 32 {
		return "", 0, false
	}
	for i := 0; i < len(hexPart); i++ {
		c := hexPart[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", 0, false
		}
	}
	return "pub-" + hexPart, rev, true
}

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
