package computerevent

import (
	"bytes"
	"context"
	"fmt"
)

// eventHeadReceiptFields is the exact kind field set of an EventHeadReceipt.
// It is FIXED: every guest release verifies it with an exact count at replay,
// so a receipt with one more field stops every computer that holds it from
// booting. A new fact about an append goes in a new receipt kind or beside
// the receipt, never into this set.
var eventHeadReceiptFields = []string{
	"computer_id", "previous_head", "event_digest", "sequence", "event_kind",
	"request_commitment", "pin_receipt_digests", "desired_event_head",
	"effective_event_head", "pending_transition_ref", "desired_state_commitment",
	"effective_state_commitment",
}

// eventHeadFencedFields are the two fields corpusd added to head receipts on
// 2026-12-03, from the epoch fence's deploy until its fix
// (docs/problems/fence-added-fields-to-the-head-receipt-2026-12-03.md). Those
// receipts are signed and on tapes for good, so the one variant "the fixed
// set plus exactly these two" verifies. corpusd no longer writes them.
var eventHeadFencedFields = []string{"placement_epoch", "site"}

// EventHeadReceiptFields is a copy of the fixed set.
func EventHeadReceiptFields() []string {
	return append([]string(nil), eventHeadReceiptFields...)
}

// RequireEventHeadFields accepts the fixed set, or the fixed set plus exactly
// the two fenced fields, and nothing else. The values of the twelve are
// checked by the caller as before; the two extra values are signed but bind
// nothing a verifier relies on.
func RequireEventHeadFields(receipt Receipt) error {
	err := receipt.RequireKindFields(eventHeadReceiptFields...)
	if err == nil {
		return nil
	}
	if receipt.RequireKindFields(append(EventHeadReceiptFields(), eventHeadFencedFields...)...) == nil {
		return nil
	}
	return err
}

type EventHeadReceiptVerifier struct {
	Keys KeyResolver
}

func (v EventHeadReceiptVerifier) VerifyEventHeadReceipt(_ context.Context, receipt Receipt, request CASRequest) error {
	if v.Keys == nil {
		return fmt.Errorf("event head receipt: key resolver is required")
	}
	if receipt.ReceiptKind != "EventHeadReceipt" || receipt.Issuer != "corpusd" {
		return fmt.Errorf("event head receipt: wrong kind or issuer")
	}
	if err := receipt.Verify(v.Keys); err != nil {
		return err
	}
	expected := map[string]any{
		"computer_id":                request.Event.ComputerID,
		"previous_head":              request.Event.PreviousHead,
		"event_digest":               request.EventDigest,
		"sequence":                   request.Event.Sequence,
		"event_kind":                 request.Event.EventKind,
		"request_commitment":         request.Event.RequestCommitment,
		"pin_receipt_digests":        append([]string{request.EventPinReceiptDigest}, request.PayloadPinReceiptDigests...),
		"desired_event_head":         request.Next.DesiredEventHead,
		"effective_event_head":       request.Next.EffectiveEventHead,
		"pending_transition_ref":     request.Next.PendingTransitionRef,
		"desired_state_commitment":   request.Next.DesiredStateCommitment,
		"effective_state_commitment": request.Next.EffectiveStateCommitment,
	}
	if err := RequireEventHeadFields(receipt); err != nil {
		return err
	}
	for name, expectedValue := range expected {
		actualValue, ok := receipt.KindFields[name]
		if !ok {
			return fmt.Errorf("event head receipt: missing %s", name)
		}
		expectedJSON, err := CanonicalJSON(expectedValue)
		if err != nil {
			return err
		}
		actualJSON, err := CanonicalJSON(actualValue)
		if err != nil {
			return err
		}
		if !bytes.Equal(expectedJSON, actualJSON) {
			return fmt.Errorf("event head receipt: %s mismatch", name)
		}
	}
	return nil
}
