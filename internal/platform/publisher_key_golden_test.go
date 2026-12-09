package platform

import (
	"flag"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/outlet"
	"github.com/yusefmosiah/go-choir/internal/sources"
)

// This golden is a PARITY record, not a correctness proof: it lists where
// PublisherKey differs from the older key functions. What the key SHOULD be is
// pinned by the hand-written table in internal/outlet
// (publisher_key_literal_test.go).
//
// Failure list for the PublisherKey golden (G2a commit 1; design section 5
// "Gate before commit 1", section 8 test 13). PublisherKey is compared with
// registrableDomain (the public suffix list, which feeds ReadyCapture.Outlet)
// AND with outlet.Of (which agentcore keys on) over the registry's hosts and
// a fixture of redirectors and platforms. Every disagreement is listed in
// testdata/publisher_key_golden.txt, one line each; the test fails on:
//
//  G1 a disagreement the file does not list: a change of the suffix handling
//     in PublisherKey, of the table, of Of or of registrableDomain, or a new
//     registry host whose three answers differ.
//  G2 a listed disagreement that no longer exists (the file is kept honest, so
//     it cannot grow into a list nobody reads).
//  G3 a registry too small to be the registry (fewer than 130 hosts) or a
//     fixture host dropped: the gate would check nothing.
//
// Refresh after a reviewed change: go test ./internal/platform -run
// TestPublisherKeyGolden -update-publisher-key-golden, and read the diff.

var updatePublisherKeyGolden = flag.Bool("update-publisher-key-golden", false, "rewrite testdata/publisher_key_golden.txt")

const publisherKeyGoldenFile = "testdata/publisher_key_golden.txt"

// publisherKeyFixture is the redirectors, platforms and folds the registry
// hosts do not cover (design section 5): every table host family, the two
// platform paths Of keys on, the sameOutlet fold, a proxy and a path pattern.
var publisherKeyFixture = []string{
	"https://t.me/s/some_channel/12", "https://t.me/some_channel", "https://x.com/someone/status/1",
	"https://twitter.com/someone", "https://bsky.app/profile/did:plc:abc/post/1",
	"https://www.youtube.com/watch?v=1", "https://youtu.be/abc", "https://medium.com/@a/b",
	"https://someone.substack.com/p/x", "https://github.com/a/b", "https://a.github.io/",
	"https://bit.ly/abc", "https://t.co/abc", "https://tinyurl.com/abc", "https://ow.ly/abc",
	"https://www.reddit.com/r/x/comments/1", "https://news.ycombinator.com/item?id=1",
	"https://news.google.com/rss/articles/1", "https://www.msn.com/en-us/news/1",
	"https://feeds.feedburner.com/zerohedge/feed", "https://archive.ph/abc", "https://rsshub.app/x",
	"https://www.bbc.co.uk/news/1", "https://www.bbc.com/news/1", "https://feeds.bbci.co.uk/news/world/rss.xml",
	"https://news.bbc.co.uk/1", "https://www.abc.net.au/news/1",
	"https://mastodon.social/@alice/109876543210", "https://example.social/users/alice/statuses/12345",
	"https://r.jina.ai/https://www.example.com/a", "https://web.archive.org/web/2024/https://www.example.com/a",
	"https://mysite.netlify.app/", "https://mysite.vercel.app/", "https://mysite.pages.dev/", "https://bucket.s3.amazonaws.com/x",
	"https://someone.tumblr.com/post/1", "https://www.co.uk/", "https://www.example.gov.uk/a", "http://www.127.0.0.1/a",
	"https://box.com/a", "https://cvt.co/a", "https://www.example.com/a", "https://example.co.uk/a",
}

type publisherKeyRow struct{ input, pk, rd, of string }

func (r publisherKeyRow) String() string {
	return fmt.Sprintf("%s\tpublisher_key=%q\tregistrable_domain=%q\toutlet_of=%q", r.input, r.pk, r.rd, r.of)
}

func publisherKeyGoldenInputs(t *testing.T) []string {
	t.Helper()
	reg, err := sources.DefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range reg.Sources {
		u, err := url.Parse(s.URL)
		if err != nil || u.Hostname() == "" {
			t.Fatalf("registry row %s has an unparseable URL", s.ID)
		}
		in := u.Scheme + "://" + u.Hostname() + "/"
		if !seen[in] {
			seen[in] = true
			out = append(out, in)
		}
	}
	if len(out) < 130 {
		t.Fatalf("registry gives %d distinct hosts, the design counted 134", len(out))
	}
	for _, in := range publisherKeyFixture {
		if !seen[in] {
			seen[in] = true
			out = append(out, in)
		}
	}
	sort.Strings(out)
	return out
}

func TestPublisherKeyGolden(t *testing.T) {
	var disagree []string
	for _, in := range publisherKeyGoldenInputs(t) {
		pk, _ := outlet.PublisherKey(in)
		rd := registrableDomain(hostOfURL(in))
		row := publisherKeyRow{input: in, pk: pk, rd: rd, of: outlet.Of(in)}
		if row.pk != row.rd || row.pk != row.of {
			disagree = append(disagree, row.String())
		}
	}
	got := strings.Join(disagree, "\n") + "\n"
	if *updatePublisherKeyGolden {
		if err := os.WriteFile(publisherKeyGoldenFile, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(publisherKeyGoldenFile)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	listed := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if l != "" {
			listed[l] = true
		}
	}
	actual := map[string]bool{}
	for _, l := range disagree {
		actual[l] = true
		if !listed[l] {
			t.Errorf("unlisted disagreement: %s", l)
		}
	}
	for l := range listed {
		if !actual[l] {
			t.Errorf("listed disagreement no longer exists: %s", l)
		}
	}
	for _, host := range []string{"https://t.me/s/some_channel/12", "https://feeds.bbci.co.uk/news/world/rss.xml", "https://t.co/abc"} {
		found := false
		for _, l := range disagree {
			found = found || strings.HasPrefix(l, host+"\t")
		}
		if !found {
			t.Errorf("fixture input %s no longer disagrees with Of or registrableDomain; the fixture lost its point", host)
		}
	}
}
