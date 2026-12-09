package outlet

import (
	"net"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// PublisherKey is the key function of the Autopaper object graph's
// attribution edges (G2a, docs/design/graph-attribution-edges-2026-12-09.md
// section 5). It is pure: no I/O, no model, no page text. It is stricter than
// Of: a Telegram channel and an X account are platforms, not publishers, so
// they have no key here (Of gives them t.me/<channel> and x.com/<handle>).
// Of is unchanged; agentcore keeps using it until G1 chooses to switch.

// KeyFuncVersion is stored in every attribution row, so a later change of the
// function rewrites nothing and the old decision stays reproducible. Change
// it with any change of the rules or the table below.
const KeyFuncVersion = "publisher-key-v1"

// KeyKindOutlet is the one key kind today; "" means no key.
const KeyKindOutlet = "outlet"

// The reasons an address has no key.
const (
	ReasonPlatformHost   = "platform_host"
	ReasonShortener      = "shortener"
	ReasonAggregatorHost = "aggregator_host"
	ReasonFeedProxy      = "feed_proxy"
	ReasonBadAddress     = "bad_address"
	// ReasonProxyUnresolved: a reader proxy or archive URL whose inner address
	// cannot be unwrapped. The proxy's own host is never the publisher.
	ReasonProxyUnresolved = "proxy_unresolved"
)

// neverAKeyHosts is the never-a-key table: 92 hosts and 2 path patterns (the
// design's 59, tumblr.com (a social platform the pinned public suffix list holds
// only under the ICANN suffix com), the fix-forward's 11 and the closing
// review's 19 platforms and naver.com and baidu.com).
// Hosting suffixes (netlify.app, pages.dev, amazonaws.com ...) are not listed:
// they come from the private section of the public suffix list (keyOfHost). A host matches when it
// equals an entry or ends with "." plus the entry (a label boundary: box.com
// is not x.com, cvt.co is not t.co). A platform missing here resolves to its
// registrable domain: the table is a list, and the gap is pinned by a test.
var neverAKeyHosts = buildNeverAKeyHosts(map[string][]string{
	ReasonPlatformHost: {
		"t.me", "telegram.me", "x.com", "twitter.com", "mobile.twitter.com", "bsky.app", "facebook.com",
		"instagram.com", "threads.net", "tiktok.com", "youtube.com", "youtu.be", "linkedin.com", "medium.com",
		"substack.com", "wordpress.com", "blogspot.com", "github.com", "github.io", "gitlab.io", "vk.com",
		"weibo.com", "spotify.com", "anchor.fm", "tumblr.com", "pinterest.com", "vimeo.com",
		// newsletter, blog, podcast and link platforms (closing review r2): none is a
		// private suffix of the pinned public suffix list, so each keyed itself.
		"beehiiv.com", "ameblo.jp", "note.com", "hashnode.dev", "ghost.io", "livejournal.com", "weebly.com",
		"squarespace.com", "fandom.com", "mirror.xyz", "buzzsprout.com", "dev.to", "soundcloud.com", "linktr.ee",
		"apple.news", "twimg.com", "nitter.net", "mailchi.mp", "telegra.ph",
	},
	ReasonShortener: {
		"bit.ly", "t.co", "tinyurl.com", "ow.ly", "buff.ly", "goo.gl", "is.gd", "lnkd.in", "fb.me", "wp.me",
		"dlvr.it", "trib.al", "ift.tt", "cutt.ly", "rebrand.ly", "shorturl.at",
		"nyti.ms", "wapo.st", "bbc.in", "redd.it", "g.co", "forms.gle",
	},
	// The whole of notOutlets today.
	ReasonAggregatorHost: {
		"ycombinator.com", "google.com", "reddit.com", "lobste.rs", "yahoo.com", "aol.com", "aol.co.uk",
		"msn.com", "bing.com", "duckduckgo.com", "flipboard.com", "newsbreak.com", "europesays.com",
		// search portals whose subdomains are user-content platforms (blog.naver.com/<user>,
		// baijiahao.baidu.com): no key for the host and every subdomain.
		"naver.com", "baidu.com",
	},
	ReasonFeedProxy: {
		"feedburner.com", "rsshub.app", "archive.ph", "archive.today", "archive.is", "12ft.io",
		// Resolvers and archives: a DOI or an archived copy names no publisher.
		"doi.org", "dx.doi.org", "archive.org",
	},
})

// multiPublisherDomains are registrable domains that host several publishers
// under their subdomains (a portal): a host under one keys the registrable
// domain plus the label next to it (abcnews.go.com, folha.uol.com.br for
// www1.folha.uol.com.br), and the portal's own host keys the portal. A hand
// list, found among the registry's own hosts and the cases the review named;
// a portal missing here resolves to its registrable domain (residual R3).
var multiPublisherDomains = map[string]bool{
	"go.com": true, "uol.com.br": true, "europa.eu": true, "indiatimes.com": true,
	"globo.com": true, "sapo.pt": true, "abril.com.br": true,
}

func buildNeverAKeyHosts(byReason map[string][]string) map[string]string {
	out := map[string]string{}
	for reason, hosts := range byReason {
		for _, h := range hosts {
			if _, dup := out[h]; dup {
				panic("outlet: never-a-key host listed twice: " + h)
			}
			out[h] = reason
		}
	}
	return out
}

// neverAKeyPaths are the two post-path patterns (Mastodon /@user/<10+
// digits>, ActivityPub /users/<u>/statuses/<id>), the same as Of's.
var neverAKeyPaths = []struct {
	re     *regexp.Regexp
	reason string
}{
	{mastodonPostPath, ReasonPlatformHost},
	{statusPostPath, ReasonPlatformHost},
}

// PublisherKey returns the publisher key of an address and its kind: the kind
// is KeyKindOutlet when there is a key and "" when there is none.
func PublisherKey(rawURL string) (key, keyKind string) {
	key, keyKind, _ = resolvePublisher(rawURL)
	return key, keyKind
}

// ResolvePublisher is PublisherKey with the reason an address has no key
// (the Reason constants; empty when there is a key). The attribution writer
// records the reason in the resolution row.
func ResolvePublisher(rawURL string) (key, keyKind, reason string) {
	return resolvePublisher(rawURL)
}

// maxProxyLayers is how many reader-proxy or archive layers resolvePublisher
// unwraps; a deeper address is proxy_unresolved (the address is guest-supplied,
// so the loop is bounded and never recursive).
const maxProxyLayers = 4

// proxyHosts are the reader proxies and archives whose URLs wrap another URL.
var proxyHosts = []string{"r.jina.ai", "web.archive.org"}

// proxyHostOf returns the proxy a host is, on a label boundary: the host
// equals the proxy or ends with "." plus it.
func proxyHostOf(host string) (string, bool) {
	for _, p := range proxyHosts {
		if host == p || strings.HasSuffix(host, "."+p) {
			return p, true
		}
	}
	return "", false
}

// hostProfile maps a host to its ASCII (punycode) form before every rule, so
// bücher.de and xn--bcher-kva.de give one key and an ideographic full stop is
// a dot. MapForLookup is the UTS-46 lookup profile and it is strict (STD3):
// an underscore in a label makes the host a bad_address, by intent; the sharp s
// is kept (not transitional), so straße.de and strasse.de are two keys.
var hostProfile = idna.New(idna.MapForLookup(), idna.BidiRule())

// cleanHost lower-cases the host of u, removes one trailing dot and a leading
// "www.", and refuses what is not a name: an empty label, no dot, an IP
// literal, or a last label that is all digits or hex (127.1, 0x7f.0x1). The
// host is mapped to ASCII first, the 253 byte limit is checked on the name as
// written, and the other checks run AFTER www. is stripped.
func cleanHost(u *url.URL) (string, bool) {
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ascii, err := hostProfile.ToASCII(host); err != nil {
		return "", false // an invalid IDN
	} else {
		host = ascii
	}
	if len(host) > 253 { // before www. is stripped: the limit is the name as written
		return "", false
	}
	host = strings.TrimPrefix(host, "www.")
	if host == "" || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return "", false
	}
	labels := strings.Split(host, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 {
			return "", false
		}
	}
	if last := labels[len(labels)-1]; allDigits(last) || (strings.HasPrefix(last, "0x") && allHex(last[2:])) {
		return "", false
	}
	return host, true
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func allHex(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// resolvePublisher is PublisherKey with the reason an address has no key.
// Rules: scheme http or https; host lower-cased, no trailing dot, no www.;
// a reader proxy or archive is unwrapped (at most maxProxyLayers, proxy hosts
// matched on label boundaries) and an address that cannot be unwrapped has no
// key (proxy_unresolved); the never-a-key table first; then the public suffix
// list: a host under a private suffix (netlify.app, pages.dev, amazonaws.com,
// tumblr.com ...) is a hosting platform (platform_host), a host that is itself
// a public suffix (co.uk, gov.uk) names no publisher (bad_address), and
// otherwise the registrable domain is the key; then sameOutlet. IP literals,
// single-label hosts and malformed hosts have no key (bad_address).
func resolvePublisher(rawURL string) (key, keyKind, reason string) {
	raw := strings.TrimSpace(rawURL)
	for layer := 0; ; layer++ {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return "", "", ReasonBadAddress
		}
		host, ok := cleanHost(u)
		if !ok {
			return "", "", ReasonBadAddress
		}
		if proxy, isProxy := proxyHostOf(host); isProxy {
			if layer >= maxProxyLayers {
				return "", "", ReasonProxyUnresolved
			}
			wrapped, ok := unwrapParsed(proxy, u)
			if !ok {
				return "", "", ReasonProxyUnresolved
			}
			raw = wrapped
			continue
		}
		return keyOfHost(host, u.Path)
	}
}

// unwrapParsed returns the URL a reader proxy or archive wraps, read from the
// parsed URL (so host case, a port and a trailing dot do not matter): r.jina.ai
// carries it as the path and query, web.archive.org after /web/<stamp>/.
func unwrapParsed(proxy string, u *url.URL) (string, bool) {
	rest := strings.TrimPrefix(u.Path, "/")
	switch proxy {
	case "r.jina.ai":
	case "web.archive.org":
		after, ok := strings.CutPrefix(u.Path, "/web/")
		if !ok {
			return "", false
		}
		if hasHTTPScheme(after) {
			rest = after // no timestamp
		} else {
			_, rest, _ = strings.Cut(after, "/")
		}
	default:
		return "", false
	}
	if u.RawQuery != "" {
		rest += "?" + u.RawQuery
	}
	if !hasHTTPScheme(rest) {
		return "", false
	}
	return rest, true
}

// hasHTTPScheme reports whether s starts with http:// or https://, any case.
func hasHTTPScheme(s string) bool {
	l := strings.ToLower(s)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// brandReasons are brands whose country forms (google.de, yahoo.co.jp,
// blogspot.com.br) are the tabled .com host under another ICANN suffix: one
// rule by brand label, not a list of suffixes.
var brandReasons = map[string]string{"google": ReasonAggregatorHost, "yahoo": ReasonAggregatorHost, "blogspot": ReasonPlatformHost}

// keyOfHost applies the table, the public suffix list and the fold to a
// cleaned host that is not a proxy.
func keyOfHost(host, path string) (key, keyKind, reason string) {
	for _, p := range neverAKeyPaths {
		if p.re.MatchString(path) {
			return "", "", p.reason
		}
	}
	if reason, ok := neverAKeyReason(host); ok {
		return "", "", reason
	}
	suffix, icann := publicsuffix.PublicSuffix(host)
	// A dotted suffix the ICANN section does not hold is a private suffix of
	// the list (a hosting platform); the implicit rule for an unknown top
	// level is one label and is not.
	if !icann && strings.Contains(suffix, ".") {
		return "", "", ReasonPlatformHost
	}
	registrable, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return "", "", ReasonBadAddress // the host is itself a public suffix
	}
	if brand, _, ok := strings.Cut(registrable, "."); ok {
		if reason, tabled := brandReasons[brand]; tabled {
			if sfx, icann := publicsuffix.PublicSuffix(registrable); icann && registrable == brand+"."+sfx {
				return "", "", reason
			}
		}
	}
	if multiPublisherDomains[registrable] && host != registrable {
		// The label next to the portal, not the leftmost: www1.folha.uol.com.br
		// is folha.uol.com.br.
		rest := strings.TrimSuffix(host, "."+registrable)
		if rest == "m" {
			return registrable, KeyKindOutlet, "" // a mobile host of the portal's own site
		}
		if i := strings.LastIndex(rest, "."); i >= 0 {
			rest = rest[i+1:]
		}
		return rest + "." + registrable, KeyKindOutlet, ""
	}
	if folded, ok := sameOutlet[registrable]; ok {
		registrable = folded
	}
	return registrable, KeyKindOutlet, ""
}

// neverAKeyReason matches host against the table on label boundaries: the
// host is an entry, or ends with "." plus an entry.
func neverAKeyReason(host string) (string, bool) {
	for h := host; h != ""; {
		if reason, ok := neverAKeyHosts[h]; ok {
			return reason, true
		}
		_, rest, found := strings.Cut(h, ".")
		if !found {
			break
		}
		h = rest
	}
	return "", false
}
