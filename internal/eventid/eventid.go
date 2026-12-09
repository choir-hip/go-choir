// Package eventid is the one place an event's identity is computed. A minted
// event's id is a hash of the computer that minted it and the capture that
// opened it, so a retried mint is the same event. The guest (internal/
// agentcore) names the id when it mints; corpusd recomputes it when the
// computer exports the event (docs/design/graph-event-identity-2026-12-09.md
// section 2), and refuses an export whose id the formula does not give. The
// package imports nothing of the repository, so both sides can import it
// without a cycle.
package eventid

import (
	"crypto/sha256"
	"encoding/hex"
)

// ID is a minted event's identity: "ev-" and the first 20 hex digits of
// sha256(computerID NUL openingCaptureID). The opening capture is the
// capture's canonical id.
func ID(computerID, openingCaptureID string) string {
	sum := sha256.Sum256([]byte(computerID + "\x00" + openingCaptureID))
	return "ev-" + hex.EncodeToString(sum[:10])
}
