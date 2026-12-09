package outlet

import (
	"strings"
	"testing"
)

// Failure list for PublisherKey (G2a commit 1; docs/design/
// graph-attribution-edges-2026-12-09.md sections 5 and 8, test 7). Each
// clause names the change that turns its test red.
//
//  K1 The never-a-key table loses or gains a host: a deleted entry, or a
//     reason bucket that no longer counts 25, 16, 13 and 6 hosts and 2 path
//     patterns. TestNeverAKeyTableHasTheDesignedShape.
//  K2 A table host, or a subdomain of one, resolves to a key or to the wrong
//     reason. TestEveryTableHostAndItsSubdomainsHaveNoKeyAndTheRightReason.
//  K3 Suffix matching without the label boundary (strings.HasSuffix on the
//     bare entry): box.com read as x.com, cvt.co as t.co.
//     TestTableMatchingIsOnLabelBoundaries.
//  K4 An ordinary outlet resolves to no key or to two keys, the bbc fold or
//     the www strip is lost, or an unlisted platform stops resolving to its
//     registrable domain (the pinned gap, now only for a host the public suffix list does not know as a hosting suffix). TestOrdinaryOutletsGiveOneKey.
//  K5 The two path patterns (Mastodon post, ActivityPub status) stop giving
//     no key, or match a path that is not a post. TestSocialPostPathsHaveNoKey.
//  K6 A bad address resolves: not http(s), no host, an IP literal, a single
//     label. TestBadAddressesHaveNoKey.
//  K7 The reader proxy and the archive stop unwrapping (the inner host must
//     be judged), unwrapping skips the table, or a proxy or archive URL that
//     cannot be unwrapped yields a key (its own host) and not proxy_unresolved. TestProxyAndArchiveUnwrap.
//  K8 PublisherKey disagrees with resolvePublisher, or reports a key kind
//     other than "outlet" for a key. TestPublisherKeyWrapsTheResolver.
//  K10 (review r1) A malformed or IP-like host gets a key: an empty label
//     (a..com, .com, example.com..), an all-digit or hex last label (127.1,
//     0x7f.0x1), or an IP-like host that only appears after www. is stripped
//     (www.127.0.0.1, www.10.1.2.3). TestMalformedAndIPLikeHostsHaveNoKey.
//  K11 A host that is itself a public suffix gets a key (www.co.uk, www.gov.uk,
//     co.uk): reason bad_address. A private-suffix host (pages.dev) is a
//     platform_host. TestAPublicSuffixHostIsNoPublisher.
//  K12 A host under a private suffix of the public suffix list (netlify.app,
//     vercel.app, pages.dev, amazonaws.com, tumblr.com, githubusercontent.com,
//     herokuapp.com) resolves to its registrable domain and so to one key for
//     many publishers. TestHostingHostsAreNotPublishers.
//  K13 Proxy unwrapping recurses without a bound, or stops at the first layer
//     only, or keys a subdomain of a proxy host as the proxy (foo.r.jina.ai as
//     jina.ai): the loop unwraps at most 4 layers; deeper, or an unwrappable
//     one, is proxy_unresolved. TestProxyUnwrapIsBoundedAndMatchesLabelBoundaries.
//  K9 Of changes: t.me/<channel> and x.com/<handle> must still be outlets for
//     Of while PublisherKey gives no key (design: stricter than Of).
//     TestPublisherKeyIsStricterThanOf.

func TestNeverAKeyTableHasTheDesignedShape(t *testing.T) {
	counts := map[string]int{}
	for host, reason := range neverAKeyHosts {
		if host != strings.ToLower(host) || strings.HasPrefix(host, "www.") || strings.HasSuffix(host, ".") {
			t.Errorf("table host %q is not in the normal form", host)
		}
		counts[reason]++
	}
	want := map[string]int{ReasonPlatformHost: 27, ReasonShortener: 22, ReasonAggregatorHost: 13, ReasonFeedProxy: 9}
	for reason, n := range want {
		if counts[reason] != n {
			t.Errorf("reason %s: %d hosts, the design lists %d", reason, counts[reason], n)
		}
	}
	if len(neverAKeyHosts) != 71 {
		t.Errorf("table holds %d hosts, want 71: the design lists 59, review r1 added tumblr.com and the fix-forward added 11 (doi.org, dx.doi.org, archive.org, six shorteners, pinterest.com, vimeo.com)", len(neverAKeyHosts))
	}
	if len(neverAKeyPaths) != 2 {
		t.Errorf("table holds %d path patterns, the design lists 2", len(neverAKeyPaths))
	}
}

func TestEveryTableHostAndItsSubdomainsHaveNoKeyAndTheRightReason(t *testing.T) {
	for host, reason := range neverAKeyHosts {
		for _, h := range []string{host, "www." + host, "a." + host, "a.b." + host, strings.ToUpper(host)} {
			for _, raw := range []string{"https://" + h + "/some/path", "http://" + h + "./x"} {
				key, kind, got := resolvePublisher(raw)
				if key != "" || kind != "" || got != reason {
					t.Errorf("%s: key %q kind %q reason %q, want no key and %q", raw, key, kind, got, reason)
				}
			}
		}
	}
}

func TestTableMatchingIsOnLabelBoundaries(t *testing.T) {
	for raw, key := range map[string]string{
		"https://box.com/a":     "box.com",
		"https://cvt.co/a":      "cvt.co",
		"https://notwitter.com": "notwitter.com",
		"https://fakebit.ly":    "fakebit.ly",
		"https://example.com/x": "example.com",
		"https://agoogle.com":   "agoogle.com",
	} {
		got, kind, reason := resolvePublisher(raw)
		if got != key || kind != KeyKindOutlet || reason != "" {
			t.Errorf("%s: got key %q kind %q reason %q, want %q", raw, got, kind, reason, key)
		}
	}
}

func TestOrdinaryOutletsGiveOneKey(t *testing.T) {
	for raw, key := range map[string]string{
		"https://www.bbc.com/news/world-1":      "bbc.com",
		"https://bbc.co.uk/news":                "bbc.com", // sameOutlet fold
		"https://feeds.bbci.co.uk/news/x.xml":   "bbc.com",
		"https://news.bbc.co.uk/a":              "bbc.com",
		"https://WWW.Example.COM./a":            "example.com",
		"https://edition.cnn.com/a":             "cnn.com",
		"https://www.abc.net.au/news/1":         "abc.net.au",
		"https://example.org:8443/a":            "example.org",
		"https://user:pw@www.nature.com/a":      "nature.com",
		"http://en.kremlin.ru/events":           "kremlin.ru",
		"https://mastodon.example.org/about":    "example.org", // an unlisted platform host that is no suffix: the pinned gap
		"https://mastodon.social/@a":            "mastodon.social",
		"https://www.theguardian.com/world/rss": "theguardian.com",
	} {
		got, kind, reason := resolvePublisher(raw)
		if got != key || kind != KeyKindOutlet || reason != "" {
			t.Errorf("%s: got key %q kind %q reason %q, want %q", raw, got, kind, reason, key)
		}
	}
}

func TestSocialPostPathsHaveNoKey(t *testing.T) {
	for _, raw := range []string{
		"https://mastodon.social/@alice/109876543210",
		"https://journa.host/@bob/1098765432101/",
		"https://example.social/users/alice/statuses/12345",
	} {
		key, kind, reason := resolvePublisher(raw)
		if key != "" || kind != "" || reason != ReasonPlatformHost {
			t.Errorf("%s: key %q kind %q reason %q, want no key and platform_host", raw, key, kind, reason)
		}
	}
	for _, raw := range []string{
		"https://mastodon.social/@alice",           // a profile, not a post
		"https://mastodon.social/@alice/12345",     // fewer than 10 digits
		"https://example.social/users/alice",       // not a status
		"https://example.social/about/statuses/12", // not /users/<u>/statuses/
	} {
		if key, _, reason := resolvePublisher(raw); key == "" {
			t.Errorf("%s: no key (%s), but it is not a post path", raw, reason)
		}
	}
}

func TestBadAddressesHaveNoKey(t *testing.T) {
	for _, raw := range []string{
		"", "   ", "not a url", "ftp://example.com/a", "javascript:alert(1)", "https://",
		"//example.com/a", "https://localhost/a", "http://intranet/x",
		"http://127.0.0.1/a", "http://10.1.2.3:8080/a", "http://[::1]/a", "http://[2001:db8::1]/a",
		"https://%zz.example.com/",
	} {
		key, kind, reason := resolvePublisher(raw)
		if key != "" || kind != "" || reason != ReasonBadAddress {
			t.Errorf("%q: key %q kind %q reason %q, want no key and bad_address", raw, key, kind, reason)
		}
	}
}

func TestProxyAndArchiveUnwrap(t *testing.T) {
	for raw, want := range map[string]struct{ key, reason string }{
		"https://r.jina.ai/https://www.example.com/a":                       {"example.com", ""},
		"https://web.archive.org/web/20240101000000/https://www.nature.com": {"nature.com", ""},
		"https://r.jina.ai/https://t.co/abc":                                {"", ReasonShortener},
		"https://r.jina.ai/https://www.reddit.com/r/x":                      {"", ReasonAggregatorHost},
		"https://web.archive.org/web/2024/https://x.com/a/status/1":         {"", ReasonPlatformHost},
		// A proxy or archive that cannot be unwrapped is no key: its own host is
		// never the publisher (design: a table host never yields a key).
		"https://r.jina.ai/ftp://example.com/a":                {"", ReasonProxyUnresolved},
		"https://r.jina.ai/":                                   {"", ReasonProxyUnresolved},
		"https://web.archive.org/":                             {"", ReasonProxyUnresolved},
		"https://web.archive.org/web/2024/notaurl":             {"", ReasonProxyUnresolved},
		"https://www.web.archive.org/save/https://x.example/a": {"", ReasonProxyUnresolved},
	} {
		key, _, reason := resolvePublisher(raw)
		if key != want.key || reason != want.reason {
			t.Errorf("%s: key %q reason %q, want %q %q", raw, key, reason, want.key, want.reason)
		}
	}
}

func TestPublisherKeyWrapsTheResolver(t *testing.T) {
	for _, raw := range []string{"https://www.bbc.com/a", "https://t.co/x", "ftp://x", "https://box.com", "https://news.google.com/x"} {
		wantKey, wantKind, _ := resolvePublisher(raw)
		key, kind := PublisherKey(raw)
		if key != wantKey || kind != wantKind {
			t.Errorf("%s: PublisherKey = %q %q, resolver %q %q", raw, key, kind, wantKey, wantKind)
		}
		if (key == "") != (kind == "") {
			t.Errorf("%s: key %q with kind %q", raw, key, kind)
		}
		if key != "" && kind != "outlet" {
			t.Errorf("%s: kind %q, want outlet", raw, kind)
		}
	}
	if KeyFuncVersion == "" {
		t.Error("KeyFuncVersion is empty")
	}
}

func TestPublisherKeyIsStricterThanOf(t *testing.T) {
	for raw, of := range map[string]string{
		"https://t.me/s/channel_a/10":    "t.me/channel_a",
		"https://x.com/someone/status/1": "x.com/someone",
	} {
		if got := Of(raw); got != of {
			t.Errorf("Of(%s) = %q, want %q (Of must be unchanged)", raw, got, of)
		}
		if key, _ := PublisherKey(raw); key != "" {
			t.Errorf("PublisherKey(%s) = %q, want no key", raw, key)
		}
	}
}

func TestMalformedAndIPLikeHostsHaveNoKey(t *testing.T) {
	for _, raw := range []string{
		"https://a..com/x", "https://.com/x", "https://example.com../x", "https://..example.com/x",
		"http://127.1/a", "http://www.127.0.0.1/a", "http://www.10.1.2.3/", "http://www.20.1.2.3/",
		"http://0x7f.0x1/a", "http://1.2.3/a", "http://www.1/a", "https://www./a", "https://www..com/a",
		"https://example.123/a", "https://www.com/a", "https://www.localhost/a", "http://www.[::1]/a",
	} {
		key, kind, reason := resolvePublisher(raw)
		if key != "" || kind != "" || reason != ReasonBadAddress {
			t.Errorf("%s: key %q kind %q reason %q, want no key and bad_address", raw, key, kind, reason)
		}
	}
	// A real host that merely begins with digits or www is still a host.
	for raw, want := range map[string]string{
		"https://www.1password.com/a": "1password.com", "https://3m.com/a": "3m.com", "https://www.wwwexample.com/": "wwwexample.com",
	} {
		if key, _ := PublisherKey(raw); key != want {
			t.Errorf("%s: key %q, want %q", raw, key, want)
		}
	}
}

func TestAPublicSuffixHostIsNoPublisher(t *testing.T) {
	for _, raw := range []string{
		"https://www.co.uk/a", "https://co.uk/a", "https://www.gov.uk/a", "https://gov.uk/a", "https://com.au/a", "https://www.org.uk/x",
	} {
		key, kind, reason := resolvePublisher(raw)
		if key != "" || kind != "" || reason != ReasonBadAddress {
			t.Errorf("%s: key %q kind %q reason %q, want no key and bad_address (a registry, not a publisher)", raw, key, kind, reason)
		}
	}
	// A private suffix named as a host is a hosting platform.
	for _, raw := range []string{"https://pages.dev/a", "https://www.netlify.app/", "https://vercel.app/"} {
		key, _, reason := resolvePublisher(raw)
		if key != "" || reason != ReasonPlatformHost {
			t.Errorf("%s: key %q reason %q, want no key and platform_host", raw, key, reason)
		}
	}
	// A host under a public suffix is a publisher: gov.uk departments have
	// their own registrable domain.
	if key, _ := PublisherKey("https://www.example.gov.uk/a"); key != "example.gov.uk" {
		t.Errorf("www.example.gov.uk: key %q", key)
	}
}

func TestHostingHostsAreNotPublishers(t *testing.T) {
	for _, raw := range []string{
		"https://mysite.netlify.app/", "https://a.b.netlify.app/", "https://mysite.vercel.app/", "https://mysite.pages.dev/",
		"https://bucket.s3.amazonaws.com/x", "https://s3.amazonaws.com/bucket/x", "https://x.s3.us-east-1.amazonaws.com/y",
		"https://someone.tumblr.com/post/1", "https://tumblr.com/post", "https://raw.githubusercontent.com/a/b/main/x",
		"https://myapp.herokuapp.com/", "https://a.github.io/", "https://a.blogspot.com/2020/01/x.html",
	} {
		key, kind, reason := resolvePublisher(raw)
		if key != "" || kind != "" || reason != ReasonPlatformHost {
			t.Errorf("%s: key %q kind %q reason %q, want no key and platform_host", raw, key, kind, reason)
		}
	}
}

func TestProxyUnwrapIsBoundedAndMatchesLabelBoundaries(t *testing.T) {
	nest := func(n int) string {
		raw := "https://www.bbc.com/news/x"
		for i := 0; i < n; i++ {
			raw = "https://r.jina.ai/" + raw
		}
		return raw
	}
	if key, _, reason := resolvePublisher(nest(4)); key != "bbc.com" || reason != "" {
		t.Errorf("4 layers: key %q reason %q, want bbc.com", key, reason)
	}
	for _, n := range []int{5, 6, 200} {
		if key, _, reason := resolvePublisher(nest(n)); key != "" || reason != ReasonProxyUnresolved {
			t.Errorf("%d layers: key %q reason %q, want proxy_unresolved", n, key, reason)
		}
	}
	mixed := "https://web.archive.org/web/2024/https://r.jina.ai/https://web.archive.org/web/2023/https://www.bbc.com/x"
	if key, _, reason := resolvePublisher(mixed); key != "bbc.com" || reason != "" {
		t.Errorf("mixed layers: key %q reason %q", key, reason)
	}
	for _, raw := range []string{
		"https://foo.r.jina.ai/https://www.bbc.com/x", "https://x.web.archive.org/web/2024/https://www.bbc.com/x",
		"https://www.r.jina.ai/https://www.bbc.com/x",
	} {
		key, _, reason := resolvePublisher(raw)
		if key != "bbc.com" || reason != "" {
			t.Errorf("%s: key %q reason %q, want the inner publisher bbc.com, never jina.ai or archive.org", raw, key, reason)
		}
	}
	for _, raw := range []string{"https://foo.r.jina.ai/", "https://x.web.archive.org/", "https://foo.r.jina.ai/ftp://a.example/b"} {
		if key, _, reason := resolvePublisher(raw); key != "" || reason != ReasonProxyUnresolved {
			t.Errorf("%s: key %q reason %q, want proxy_unresolved", raw, key, reason)
		}
	}
	// A look-alike is not a proxy.
	if key, _ := PublisherKey("https://notr.jina.ai.example.com/a"); key != "example.com" {
		t.Errorf("look-alike: key %q", key)
	}
}
