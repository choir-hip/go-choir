package outlet

import (
	"strings"
	"testing"
)

// Fix-forward of the landed key function (G2a, tree-reading review of commit
// 1; docs/design/graph-attribution-edges-2026-12-09.md section 5). The table
// below is written by hand: every expected key or reason is a literal, not
// the output of a function under test, so a rule that is wrong in every
// implementation (go.com as one publisher) cannot pass. Each clause names the
// change that turns it red.
//
//  K1 Portals that host several publishers under one registrable domain
//     (go.com, uol.com.br, europa.eu, indiatimes.com) key the registrable
//     domain plus the label next to it; the portal's own host keys the portal.
//     Red when multiPublisherDomains is empty or the leftmost label is used.
//  K2 Resolvers and archives (doi.org, archive.org) and common shorteners and
//     platforms (nyti.ms, wapo.st, bbc.in, redd.it, g.co, forms.gle,
//     pinterest.com, vimeo.com) never key. Red when a host is dropped.
//  K3 A host over 253 bytes or with a label over 63 bytes is bad_address.
//  K4 An IDN and its punycode form give one key; an ideographic full stop is a
//     dot; an invalid IDN is bad_address. Red when the host is not normalised
//     to ASCII before the rules.
//  K5 Proxy unwrapping reads the parsed URL: host case, port and a trailing dot
//     do not matter. Red when the raw string is cut case-sensitively.
//  T1 TestPublisherKeyAgainstHandWrittenExpectations.

func TestPublisherKeyAgainstHandWrittenExpectations(t *testing.T) {
	for _, c := range []struct{ addr, key, reason string }{
		// ordinary publishers, two-label public suffixes
		{"https://www.bbc.com/news/world-1", "bbc.com", ""},
		{"https://www.bbc.co.uk/news/uk-1", "bbc.com", ""},
		{"https://feeds.bbci.co.uk/news/rss.xml", "bbc.com", ""},
		{"https://www.theguardian.com/world/2026/x", "theguardian.com", ""},
		{"https://www.nytimes.com/2026/12/09/x.html", "nytimes.com", ""},
		{"https://www.example.co.uk/a", "example.co.uk", ""},
		{"https://news.example.com.au/a", "example.com.au", ""},
		// K1 portals
		{"https://abcnews.go.com/US/story?id=1", "abcnews.go.com", ""},
		{"https://espn.go.com/nfl/", "espn.go.com", ""},
		{"https://go.com/", "go.com", ""},
		{"https://www.go.com/", "go.com", ""},
		{"https://www1.folha.uol.com.br/mundo/x", "folha.uol.com.br", ""},
		{"https://feeds.folha.uol.com.br/mundo/rss.xml", "folha.uol.com.br", ""},
		{"https://www.uol.com.br/", "uol.com.br", ""},
		{"https://noticias.uol.com.br/x", "noticias.uol.com.br", ""},
		{"https://ec.europa.eu/commission/presscorner/x", "ec.europa.eu", ""},
		{"https://ecb.europa.eu/press/x", "ecb.europa.eu", ""},
		{"https://timesofindia.indiatimes.com/world/x", "timesofindia.indiatimes.com", ""},
		{"https://economictimes.indiatimes.com/x", "economictimes.indiatimes.com", ""},
		// K2 resolvers, archives, shorteners, platforms
		{"https://doi.org/10.1038/nature12373", "", ReasonFeedProxy},
		{"https://dx.doi.org/10.1000/182", "", ReasonFeedProxy},
		{"https://archive.org/details/x", "", ReasonFeedProxy},
		{"https://ia800000.us.archive.org/x", "", ReasonFeedProxy},
		{"https://nyti.ms/3abc", "", ReasonShortener},
		{"https://wapo.st/abc", "", ReasonShortener},
		{"https://bbc.in/abc", "", ReasonShortener},
		{"https://redd.it/abc", "", ReasonShortener},
		{"https://g.co/abc", "", ReasonShortener},
		{"https://forms.gle/abc", "", ReasonShortener},
		{"https://www.pinterest.com/pin/1", "", ReasonPlatformHost},
		{"https://vimeo.com/123", "", ReasonPlatformHost},
		{"https://x.com/someone/status/1", "", ReasonPlatformHost},
		{"https://mysite.netlify.app/", "", ReasonPlatformHost},
		{"https://news.ycombinator.com/item?id=1", "", ReasonAggregatorHost},
		// K4 IDN
		{"https://bücher.de/", "xn--bcher-kva.de", ""},
		{"https://xn--bcher-kva.de/", "xn--bcher-kva.de", ""},
		{"https://BÜCHER.de/x", "xn--bcher-kva.de", ""},
		{"https://example。com/", "example.com", ""},
		{"https://xn--/", "", ReasonBadAddress},
		// K5 proxies
		{"https://web.archive.org/web/2024/https://www.bbc.com/x", "bbc.com", ""},
		{"https://R.JINA.AI/https://www.bbc.com/x", "bbc.com", ""},
		{"https://r.jina.ai:443/https://www.bbc.com/x", "bbc.com", ""},
		{"https://r.jina.ai./https://www.bbc.com/x", "bbc.com", ""},
		{"https://r.jina.ai/https://www.bbc.com/x?a=1", "bbc.com", ""},
		{"https://r.jina.ai/not-a-url", "", ReasonProxyUnresolved},
		// closing review: platforms outside the table
		{"https://some.beehiiv.com/p/1", "", ReasonPlatformHost},
		{"https://some.ameblo.jp/p/1", "", ReasonPlatformHost},
		{"https://some.note.com/p/1", "", ReasonPlatformHost},
		{"https://some.hashnode.dev/p/1", "", ReasonPlatformHost},
		{"https://some.ghost.io/p/1", "", ReasonPlatformHost},
		{"https://some.livejournal.com/p/1", "", ReasonPlatformHost},
		{"https://some.weebly.com/p/1", "", ReasonPlatformHost},
		{"https://some.squarespace.com/p/1", "", ReasonPlatformHost},
		{"https://some.fandom.com/p/1", "", ReasonPlatformHost},
		{"https://some.mirror.xyz/p/1", "", ReasonPlatformHost},
		{"https://some.buzzsprout.com/p/1", "", ReasonPlatformHost},
		{"https://some.dev.to/p/1", "", ReasonPlatformHost},
		{"https://some.soundcloud.com/p/1", "", ReasonPlatformHost},
		{"https://some.linktr.ee/p/1", "", ReasonPlatformHost},
		{"https://some.apple.news/p/1", "", ReasonPlatformHost},
		{"https://some.twimg.com/p/1", "", ReasonPlatformHost},
		{"https://some.nitter.net/p/1", "", ReasonPlatformHost},
		{"https://some.mailchi.mp/p/1", "", ReasonPlatformHost},
		{"https://some.telegra.ph/p/1", "", ReasonPlatformHost},
		// closing review: country forms of tabled brands, one rule by brand label
		{"https://news.google.de/x", "", ReasonAggregatorHost},
		{"https://news.google.co.uk/x", "", ReasonAggregatorHost},
		{"https://news.yahoo.co.jp/x", "", ReasonAggregatorHost},
		{"https://news.yahoo.com/x", "", ReasonAggregatorHost},
		{"https://u.blogspot.co.uk/x", "", ReasonPlatformHost},
		{"https://u.blogspot.com.br/x", "", ReasonPlatformHost},
		{"https://u.blogspot.de/x", "", ReasonPlatformHost},
		{"https://googleplex.de/x", "googleplex.de", ""},
		// closing review: more portals
		// naver.com and baidu.com are search portals whose subdomains are user-content
		// platforms: no key for the host and every subdomain (round 3, blocking)
		{"https://blog.naver.com/u/1", "", ReasonAggregatorHost},
		{"https://news.naver.com/x", "", ReasonAggregatorHost},
		{"https://naver.com/", "", ReasonAggregatorHost},
		{"https://baijiahao.baidu.com/s?id=1", "", ReasonAggregatorHost},
		{"https://www.baidu.com/s?wd=x", "", ReasonAggregatorHost},
		// a mobile host of a portal's own site keys the portal; m. before a publisher label is dropped
		{"https://m.sapo.pt/x", "sapo.pt", ""},
		{"https://m.globo.com/x", "globo.com", ""},
		{"https://m.abril.com.br/x", "abril.com.br", ""},
		{"https://m.g1.globo.com/x", "g1.globo.com", ""},
		{"https://g1.globo.com/x", "g1.globo.com", ""},
		{"https://ge.globo.com/x", "ge.globo.com", ""},
		{"https://24.sapo.pt/x", "24.sapo.pt", ""},
		{"https://expresso.sapo.pt/x", "expresso.sapo.pt", ""},
		{"https://veja.abril.com.br/x", "veja.abril.com.br", ""},
		{"https://exame.abril.com.br/x", "exame.abril.com.br", ""},
		{"https://m.timesofindia.indiatimes.com/x", "timesofindia.indiatimes.com", ""},
		{"https://europa.eu/x", "europa.eu", ""},
		{"https://www.consilium.europa.eu/x", "consilium.europa.eu", ""},
		// closing review: proxies
		{"https://r.jina.ai/HTTPS://www.bbc.com/x", "bbc.com", ""},
		{"https://web.archive.org/web/https://www.bbc.com/x", "bbc.com", ""},
		// closing review: IDN profile. The UTS-46 lookup profile is strict (STD3):
		// an underscore host is bad_address by intent; sharp s is kept (not
		// transitional), so straße.de and strasse.de are two keys.
		{"https://foo_bar.example.com/", "", ReasonBadAddress},
		{"https://xn--a.com/", "", ReasonBadAddress},
		{"https://straße.de/", "xn--strae-oqa.de", ""},
		{"https://strasse.de/", "strasse.de", ""},
		// bad addresses
		{"https://127.0.0.1/", "", ReasonBadAddress},
		{"https://www.gov.uk/x", "", ReasonBadAddress},
		{"ftp://example.com/", "", ReasonBadAddress},
		// K6 residual, pinned: the fediverse status path applies on any host (inherited from Of)
		{"https://www.example.com/users/alice/statuses/123", "", ReasonPlatformHost},
	} {
		key, kind, reason := ResolvePublisher(c.addr)
		if key != c.key || reason != c.reason || (key != "") != (kind == KeyKindOutlet) {
			t.Errorf("%s: key %q kind %q reason %q, want key %q reason %q", c.addr, key, kind, reason, c.key, c.reason)
		}
	}
}

// A 254-byte host that is 250 bytes once www. is stripped is still too long
// (the check is on the name as written, before the strip). Red when the strip
// comes first.
func TestTheLengthCheckRunsBeforeWwwIsStripped(t *testing.T) {
	l63 := strings.Repeat("a", 63)
	host := "www." + strings.Join([]string{l63, l63, l63, strings.Repeat("b", 54)}, ".") + ".com"
	if len(host) != 254 {
		t.Fatalf("fixture is %d bytes", len(host))
	}
	if key, _, reason := ResolvePublisher("https://" + host + "/"); key != "" || reason != ReasonBadAddress {
		t.Errorf("254-byte host: key %q reason %q, want bad_address", key, reason)
	}
}

func TestAHostOverTheDNSLimitsIsABadAddress(t *testing.T) {
	label63 := strings.Repeat("a", 63)
	hosts := []string{
		strings.Repeat("a", 64) + ".com",
		"x." + strings.Repeat("a", 64) + ".example.com",
		strings.Join([]string{label63, label63, label63, label63}, ".") + ".com", // 4*63+3+4 = 259 bytes
	}
	for _, h := range hosts {
		if key, _, reason := ResolvePublisher("https://" + h + "/"); key != "" || reason != ReasonBadAddress {
			t.Errorf("host of %d bytes: key %q reason %q, want bad_address", len(h), key, reason)
		}
	}
	// A host at the limits still keys.
	ok := strings.Repeat("a", 63) + ".com"
	if key, _, _ := ResolvePublisher("https://" + ok + "/"); key != ok {
		t.Errorf("a 63-byte label host: key %q", key)
	}
}
