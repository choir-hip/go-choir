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
//     shortener or aggregator host): the host_mismatch rule could never be
//     satisfied. TestOriginalRowsHaveAPublisherKeyOfTheirOwn lists the rows
//     that are exempt by name (Bluesky and Telegram are not original anyway;
//     the CDN-hosted original feeds still have a key, of the CDN).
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
	if len(reg.Sources) != 253 {
		t.Fatalf("registry has %d rows; update this count with the rows (the design counted 253)", len(reg.Sources))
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

func TestOriginalRowsHaveAPublisherKeyOfTheirOwn(t *testing.T) {
	reg, _ := DefaultRegistry()
	for _, s := range reg.Sources {
		if s.RelayKind != RelayKindOriginal {
			continue
		}
		if key, _ := outlet.PublisherKey(s.URL); key == "" {
			t.Errorf("row %s is original but its URL %s has no publisher key (%s)", s.ID, s.URL, strings.TrimSpace(s.Name))
		}
	}
}
