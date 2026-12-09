package outlet

import (
	"net"
	"net/url"
	"regexp"
	"strings"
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

// neverAKeyHosts is the never-a-key table: 59 hosts. A host matches when it
// equals an entry or ends with "." plus the entry (a label boundary: box.com
// is not x.com, cvt.co is not t.co). A platform missing here resolves to its
// registrable domain: the table is a list, and the gap is pinned by a test.
var neverAKeyHosts = buildNeverAKeyHosts(map[string][]string{
	ReasonPlatformHost: {
		"t.me", "telegram.me", "x.com", "twitter.com", "mobile.twitter.com", "bsky.app", "facebook.com",
		"instagram.com", "threads.net", "tiktok.com", "youtube.com", "youtu.be", "linkedin.com", "medium.com",
		"substack.com", "wordpress.com", "blogspot.com", "github.com", "github.io", "gitlab.io", "vk.com",
		"weibo.com", "spotify.com", "anchor.fm",
	},
	ReasonShortener: {
		"bit.ly", "t.co", "tinyurl.com", "ow.ly", "buff.ly", "goo.gl", "is.gd", "lnkd.in", "fb.me", "wp.me",
		"dlvr.it", "trib.al", "ift.tt", "cutt.ly", "rebrand.ly", "shorturl.at",
	},
	// The whole of notOutlets today.
	ReasonAggregatorHost: {
		"ycombinator.com", "google.com", "reddit.com", "lobste.rs", "yahoo.com", "aol.com", "aol.co.uk",
		"msn.com", "bing.com", "duckduckgo.com", "flipboard.com", "newsbreak.com", "europesays.com",
	},
	ReasonFeedProxy: {
		"feedburner.com", "rsshub.app", "archive.ph", "archive.today", "archive.is", "12ft.io",
	},
})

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

// resolvePublisher is PublisherKey with the reason an address has no key.
// Rules: scheme http or https; host lower-cased, no trailing dot, no www.;
// a reader proxy or archive is unwrapped as Of does; the never-a-key table
// first; then the registrable domain; then sameOutlet. IP literals and
// single-label hosts have no key (bad_address).
func resolvePublisher(rawURL string) (key, keyKind, reason string) {
	raw := strings.TrimSpace(rawURL)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", ReasonBadAddress
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return "", "", ReasonBadAddress
	}
	host = strings.TrimPrefix(host, "www.")
	if host == "r.jina.ai" || host == "web.archive.org" {
		if wrapped, ok := unwrapProxy(host, raw); ok {
			return resolvePublisher(wrapped)
		}
		return "", "", ReasonProxyUnresolved
	}
	for _, p := range neverAKeyPaths {
		if p.re.MatchString(u.Path) {
			return "", "", p.reason
		}
	}
	if reason, ok := neverAKeyReason(host); ok {
		return "", "", reason
	}
	labels := strings.Split(host, ".")
	keep := 2
	if n := len(labels); n >= 3 && len(labels[n-1]) == 2 && secondLevel[labels[n-2]] {
		keep = 3
	}
	if len(labels) < keep {
		return "", "", ReasonBadAddress
	}
	key = strings.Join(labels[len(labels)-keep:], ".")
	if folded, ok := sameOutlet[key]; ok {
		key = folded
	}
	return key, KeyKindOutlet, ""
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
