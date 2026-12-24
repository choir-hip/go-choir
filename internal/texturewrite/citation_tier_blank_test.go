package texturewrite

import (
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

// The publication check reads a blank or null quote_tier as exact, so a blank
// one must never count as weaker than a tolerant copy.
func TestBlankTierRanksAsExact(t *testing.T) {
	node := func(attrs map[string]any) texturedoc.Node {
		return texturedoc.Node{Type: "source_ref", Attrs: attrs}
	}
	exact := tierRank(node(map[string]any{"quote_tier": "exact"}))
	for name, attrs := range map[string]map[string]any{
		"absent": {}, "empty": {"quote_tier": ""}, "space": {"quote_tier": " "}, "null": {"quote_tier": nil},
	} {
		if got := tierRank(node(attrs)); got != exact {
			t.Errorf("%s tier ranks %d, want exact's %d", name, got, exact)
		}
	}
	if tierRank(node(map[string]any{"quote_tier": "made_up"})) >= tierRank(node(map[string]any{"quote_tier": "tolerant_punct"})) {
		t.Error("an unknown tier ranks above a known one")
	}
}
