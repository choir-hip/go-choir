package texturedoc

// What a source_ref of v2 prose records of Write's quote check: quote_tier, how
// the quote matched, and ref.span, where. Both are optional. An absent tier
// means what it means in v1: a reader of checks takes it as exact
// (internal/texturewrite/checks.go), so no other value, the empty string
// included, is accepted.

import (
	"encoding/json"
	"fmt"

	"github.com/yusefmosiah/go-choir/internal/quotematch"
)

const (
	// MaxQuoteSegments bounds the ellipsis segments of one quote span.
	MaxQuoteSegments = 64
	// MaxQuoteOffset bounds a span offset, in code points of the source block.
	MaxQuoteOffset = 1 << 30
)

// V2QuoteTiers are the tiers Write records: quotematch's, in cascade order.
var V2QuoteTiers = []string{string(quotematch.TierExact), string(quotematch.TierWSCase), string(quotematch.TierPunct)}

// QuoteSpan is ref.span, the wire form of types.RefSpan. Start and End are
// pointers so that an absent offset is not read as 0.
type QuoteSpan struct {
	Start    *int         `json:"start"`
	End      *int         `json:"end"`
	Segments []QuoteRange `json:"segments,omitempty"`
	TextHash string       `json:"text_hash"`
}

// QuoteRange is one ellipsis segment of a QuoteSpan.
type QuoteRange struct {
	Start *int `json:"start"`
	End   *int `json:"end"`
}

// checkQuoteSpan is the rule for ref.span: exactly the keys above, offsets
// 0 <= start <= end, the hash in Write's form, and segments that are in order,
// do not overlap and lie inside the span.
func checkQuoteSpan(at string, val any) error {
	raw, err := json.Marshal(val)
	if err != nil {
		return fmt.Errorf("%s: %w", at, err)
	}
	var span QuoteSpan
	if err := decodeStrict(raw, &span); err != nil {
		return fmt.Errorf("%s is not a quote span: %w", at, err)
	}
	start, end, err := checkQuoteRange(at, span.Start, span.End)
	if err != nil {
		return err
	}
	if !digestPattern.MatchString(span.TextHash) {
		return fmt.Errorf("%s.text_hash must be sha256: and 64 lowercase hex digits", at)
	}
	if span.Segments == nil {
		return nil
	}
	if n := len(span.Segments); n == 0 || n > MaxQuoteSegments {
		return fmt.Errorf("%s.segments has %d entries, 1 to %d", at, n, MaxQuoteSegments)
	}
	from := start
	for i, s := range span.Segments {
		where := fmt.Sprintf("%s.segments[%d]", at, i)
		a, b, err := checkQuoteRange(where, s.Start, s.End)
		if err != nil {
			return err
		}
		if a < from || b > end {
			return fmt.Errorf("%s: segments are in order, do not overlap and lie inside the span", where)
		}
		from = b
	}
	return nil
}

func checkQuoteRange(at string, start, end *int) (int, int, error) {
	switch {
	case start == nil:
		return 0, 0, fmt.Errorf("%s.start is required", at)
	case end == nil:
		return 0, 0, fmt.Errorf("%s.end is required", at)
	case *start < 0 || *start > *end:
		return 0, 0, fmt.Errorf("%s.start %d must be from 0 to end %d", at, *start, *end)
	case *end > MaxQuoteOffset:
		return 0, 0, fmt.Errorf("%s.end %d is over %d", at, *end, MaxQuoteOffset)
	}
	return *start, *end, nil
}
