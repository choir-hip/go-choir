//go:build papercontract

package types

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Proposed types of paper-contract cluster C4 (front order, bootstrap). Nothing
// here is wired: with the tag off none of it exists.

// OrderEntry is one ranked story in the front's order (T2 rev5 section 2).
type OrderEntry struct {
	DocID string `json:"doc_id"`
}

// CommitmentOrder is the body of the proposed `order` directive (SPINE 1).
// CommitmentRecord has no field for it today.
type CommitmentOrder struct {
	Entries []OrderEntry `json:"entries"`
}

// CommitmentDirectiveOrderProposed is the proposed directive subtype. It is
// not in IsValidDirectiveSubtype, which is the point of the store test.
const CommitmentDirectiveOrderProposed CommitmentDirectiveSubtype = "order"

// ProposedOrderMaxEntries is T2's frontOrderMaxEntries.
const ProposedOrderMaxEntries = 100

// ValidateProposedOrder is T2's validator as the spine leaves it: an empty
// order is the front's own act and is admitted (SPINE 10.5); an empty doc id,
// a duplicate or more than 100 entries is refused.
func ValidateProposedOrder(o CommitmentOrder) error {
	if len(o.Entries) > ProposedOrderMaxEntries {
		return fmt.Errorf("front order is over %d stories", ProposedOrderMaxEntries)
	}
	seen := map[string]bool{}
	for _, e := range o.Entries {
		id := strings.TrimSpace(e.DocID)
		if id == "" {
			return fmt.Errorf("front order has an empty story")
		}
		if seen[id] {
			return fmt.Errorf("front order names a story twice")
		}
		seen[id] = true
	}
	return nil
}

// ProposedOrderBody serialises the order into the one existing text field a
// directive carries (Directive.Body), since CommitmentRecord has no Order field.
func ProposedOrderBody(o CommitmentOrder) string {
	if o.Entries == nil {
		o.Entries = []OrderEntry{}
	}
	raw, _ := json.Marshal(o)
	return string(raw)
}
