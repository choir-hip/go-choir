package store

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// textureSourceSetReplaySafe reports whether a replay of the tape leaves every
// input of the source set's projection unchanged, so that deriving the set
// from the revision gives the same records on a store rebuilt from the tape
// as on the live store, and the same records the rows would have held.
//
// The inputs are every string leaf of body_doc and source_entities, the run
// id, and the identifying fields the projection reads (owner, computer,
// document, revision and parent revision ids). A leaf is unsafe when the
// replay's own rule would change it (ogLeafMigrate, the function a replay
// applies to every string leaf of every object it deposits, called here, not
// copied; it has no error result) or when it contains an obj: or edge: token
// at all (a replay rewrites such tokens through an alias ledger that belongs
// to one replay, so no token is assumed safe). Text that is not JSON is
// unsafe. An empty run id is unsafe: the marker needs one.
//
// "Safe" is judged against today's replay rules. A later vocabulary rule that
// would rewrite a leaf of an already-marked revision must add a projection
// version (keeping version 1) or make this test refuse the new class;
// TestReplayLeafRuleIsPinnedForTheSourceSetSafetyTest pins what ogLeafMigrate
// does to a corpus of desk tokens so such a change is noticed (a rule for a
// token outside that corpus is not).
func textureSourceSetReplaySafe(rev types.Revision, runID string) bool {
	if strings.TrimSpace(runID) == "" {
		return false
	}
	// CreatedAt is read by the projection (the records' created_at). It is
	// written by the store (an RFC3339 time with no whitespace and no token),
	// and is checked here as the leaf the revision object's body carries.
	for _, leaf := range []string{rev.OwnerID, rev.ComputerID, rev.DocID, rev.RevisionID, rev.ParentRevisionID, runID, rev.CreatedAt.UTC().Format(time.RFC3339Nano)} {
		if !textureSourceLeafReplaySafe(leaf) {
			return false
		}
	}
	for _, raw := range []json.RawMessage{rev.BodyDoc, rev.SourceEntities} {
		if len(strings.TrimSpace(string(raw))) == 0 {
			continue
		}
		var node any
		if err := json.Unmarshal(raw, &node); err != nil {
			return false
		}
		safe := true
		ogWalkStrings(node, "", func(_ string, v string) string {
			if !textureSourceLeafReplaySafe(v) {
				safe = false
			}
			return v
		})
		if !safe {
			return false
		}
	}
	return true
}

func textureSourceLeafReplaySafe(v string) bool {
	if strings.Contains(v, "obj:") || strings.Contains(v, "edge:") {
		return false
	}
	_, changed := ogLeafMigrate(v)
	return !changed
}
