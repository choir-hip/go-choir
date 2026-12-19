package sources

import (
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/outlet"
)

// Failure list for the relay_kind field (G2a, commit 1; docs/design/
// graph-attribution-edges-2026-12-09.md sections 6 and 8, test 13). Each
// clause names the change that turns its test red.
//
//  R1 A registry row carries no relay_kind, or one outside the four values
//     (a row added without the field; a typo such as "orginal").
//     TestEveryRegistryRowHasAKnownRelayKind.
//  R2 A social_lead row is set original (a post is never the original).
//     TestSocialLeadRowsAreNeverOriginal.
//  R3 A primary_government row is not set original.
//     TestPrimaryGovernmentRowsAreOriginal.
//  R4 One of the 73 Telegram rows is not relay (design section 6).
//     TestTelegramRowsAreRelay.
//  R5 A row set original whose own URL has no publisher key (a platform,
//     shortener, aggregator or public-suffix host): the host_mismatch rule could
//     never be satisfied. TestOriginalRowsHaveAPublisherKeyOfTheirOwn names the
//     three exempt rows (noKeyOriginals) and fails a stale exemption.
//  R6 RelayKind.Valid accepts the empty string or an unknown word.
//     TestRelayKindValid.

func TestRelayKindValid(t *testing.T) {
	for _, k := range []RelayKind{RelayKindOriginal, RelayKindAggregator, RelayKindRelay, RelayKindMixed} {
		if !k.Valid() {
			t.Errorf("%q must be valid", k)
		}
	}
	for _, k := range []RelayKind{"", "orginal", "Original", "other", " relay"} {
		if k.Valid() {
			t.Errorf("%q must not be valid", k)
		}
	}
}

func TestEveryRegistryRowHasAKnownRelayKind(t *testing.T) {
	reg, err := DefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Sources) != 254 {
		t.Fatalf("registry has %d rows; update this count with the rows (the design counted 253 plus github_repo)", len(reg.Sources))
	}
	for _, s := range reg.Sources {
		if s.RelayKind == "" {
			t.Errorf("row %s has no relay_kind", s.ID)
		} else if !s.RelayKind.Valid() {
			t.Errorf("row %s has relay_kind %q, outside original, aggregator, relay, mixed", s.ID, s.RelayKind)
		}
	}
}

func TestSocialLeadRowsAreNeverOriginal(t *testing.T) {
	reg, _ := DefaultRegistry()
	n := 0
	for _, s := range reg.Sources {
		if s.SourceStanding == SourceStandingSocialLead {
			n++
			if s.RelayKind == RelayKindOriginal {
				t.Errorf("social_lead row %s is set original", s.ID)
			}
		}
	}
	if n == 0 {
		t.Fatal("no social_lead rows found; the guard checks nothing")
	}
}

func TestPrimaryGovernmentRowsAreOriginal(t *testing.T) {
	reg, _ := DefaultRegistry()
	n := 0
	for _, s := range reg.Sources {
		if s.SourceStanding == "primary_government" {
			n++
			if s.RelayKind != RelayKindOriginal {
				t.Errorf("primary_government row %s is relay_kind %q, not original", s.ID, s.RelayKind)
			}
		}
	}
	if n == 0 {
		t.Fatal("no primary_government rows found; the guard checks nothing")
	}
}

func TestTelegramRowsAreRelay(t *testing.T) {
	reg, _ := DefaultRegistry()
	n := 0
	for _, s := range reg.Sources {
		if s.Type == SourceTypeTelegram {
			n++
			if s.RelayKind != RelayKindRelay {
				t.Errorf("telegram row %s is relay_kind %q, not relay", s.ID, s.RelayKind)
			}
		}
	}
	if n != 73 {
		t.Fatalf("found %d telegram rows, the design counted 73", n)
	}
}

// noKeyOriginals are the original rows whose own URL has no publisher key,
// named with the reason (review r1 of G2a commit 1). The design's rule "a row
// whose own URL has no key cannot be original" collides with primary_government
// rows that must be original: www.gov.uk is a public suffix (PublisherKey gives
// it no key: a registry, not a publisher) and the test fixture lives on a
// hosting host. The cost: such a row has an empty source_key, and an address of
// its items with no key reads its own reason (bad_address for www.gov.uk,
// platform_host for raw.githubusercontent.com); only a keyed foreign address
// reads host_mismatch. So these rows' items never resolve to a publisher under
// publisher-key-v1: a miss, never a wrong merge. rss:zerohedge (feedburner, a
// feed_proxy host) is not here: it is set mixed. rss:marketwatch_top
// (dowjones.io, which has a key) is original and reads host_mismatch for the
// article host, a listed false positive.
var noKeyOriginals = map[string]string{
	"official:uk_fcdo:news":               "www.gov.uk is a public suffix: no key",
	"official:uk_dsit:news":               "www.gov.uk is a public suffix: no key",
	"fixture:l2a_multilingual_2026_10_14": "raw.githubusercontent.com is a hosting host: no key (a test fixture)",
}

func TestOriginalRowsHaveAPublisherKeyOfTheirOwn(t *testing.T) {
	reg, _ := DefaultRegistry()
	seen := map[string]bool{}
	for _, s := range reg.Sources {
		seen[s.ID] = true
		key, _ := outlet.PublisherKey(s.URL)
		reason, exempt := noKeyOriginals[s.ID]
		switch {
		case s.RelayKind != RelayKindOriginal:
			if exempt {
				t.Errorf("row %s is exempt as an original but is %q; drop it from noKeyOriginals", s.ID, s.RelayKind)
			}
		case key == "" && !exempt:
			t.Errorf("row %s is original but its URL %s has no publisher key (%s); fix the row or name it in noKeyOriginals with a reason", s.ID, s.URL, strings.TrimSpace(s.Name))
		case key != "" && exempt:
			t.Errorf("row %s is exempt (%s) but its URL now has key %q; drop it from noKeyOriginals", s.ID, reason, key)
		}
	}
	for id := range noKeyOriginals {
		if !seen[id] {
			t.Errorf("noKeyOriginals names %s, which is no row of the registry; drop it", id)
		}
	}
}

// D2 (review r1): the embedded registry is hashed once per process, not once
// per captured item. Red when RegistryHash hashes the file on every call
// (it allocates).
func TestRegistryHashIsComputedOnce(t *testing.T) {
	first := RegistryHash()
	if first == "" {
		t.Fatal("empty hash")
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = RegistryHash() }); allocs != 0 {
		t.Fatalf("RegistryHash allocates %v per call: it is hashing the file each time", allocs)
	}
}
