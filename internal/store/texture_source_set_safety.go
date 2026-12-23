package store

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/vocabmigrate"
)

// textureSourceSetReplaySafe reports whether a replay of the tape leaves every
// input of the source set's projection unchanged, so that deriving the set
// from the revision gives the same records on a store rebuilt from the tape
// as on the live store, and the same records the rows would have held.
//
// The inputs are every string leaf of body_doc and source_entities, the run
// id, and the identifying fields the projection reads (owner, computer,
// document, revision and parent revision ids). A leaf is unsafe when the
// replay's own rule would change it: ogLeafMigrate (the function a replay
// applies to every string leaf of every object it deposits, called here, not
// copied; it has no error result) changes it, or it carries a canonical
// obj:/edge: token the replay alias ledger can rewrite (see
// textureSourceLeafReplaySafe). Text that is not JSON is unsafe. An empty run
// id is unsafe for a version 1 marker (the marker needs one); version 2
// retirement allows it because historical rows carry none.
//
// "Safe" is judged against today's replay rules (vocab_upcast_deposit.go,
// vocab_migrate_og.go). A later vocabulary rule that would rewrite a leaf of
// an already-marked revision must add a projection version (keeping version
// 1) or make this test refuse the new class;
// TestReplayLeafRuleIsPinnedForTheSourceSetSafetyTest and
// TestReplayLeafSourceSetSafetyRuleIsPinned pin what the rules do to a corpus
// so such a change is noticed (a rule for a token outside that corpus is
// not).
func textureSourceSetReplaySafe(rev types.Revision, runID string) bool {
	return textureSourceSetInputsReplaySafe(rev, runID, false)
}

// textureSourceSetRetireReplaySafe is the same leaf safety test for a version
// 2 retirement: the marker may carry an empty run_id (historical rows with no
// created_run_id), every other input still leaves every leaf unchanged by
// replay.
func textureSourceSetRetireReplaySafe(rev types.Revision, runID string) bool {
	return textureSourceSetInputsReplaySafe(rev, runID, true)
}

func textureSourceSetInputsReplaySafe(rev types.Revision, runID string, allowEmptyRunID bool) bool {
	if runID != strings.TrimSpace(runID) {
		return false
	}
	if runID == "" {
		if !allowEmptyRunID {
			return false
		}
	} else if strings.TrimSpace(runID) == "" {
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

// textureSourceLeafReplaySafe reports whether replay leaves one string leaf
// unchanged: ogLeafMigrate does not change it, and it carries no canonical
// object or edge reference a replay can rewrite through the alias ledger.
func textureSourceLeafReplaySafe(v string) bool {
	if _, changed := ogLeafMigrate(v); changed {
		return false
	}
	return !textureSourceLeafCarriesRewritableRef(v)
}

// textureSourceLeafCarriesRewritableRef scans v for a canonical obj:/edge:
// token a replay can rewrite. A replay rewrites references in two places:
// the deposit upcaster's rewriteLeafRefs looks up whole-leaf ids and tokens in
// the alias ledger (vocab_upcast_deposit.go), and planOGMigration's seed
// pass rewrites any occurrence of an aliased id inside a leaf that mentions
// obj: or edge: (vocab_migrate_og.go). The ledger holds old→new identities
// only for objects or edges whose canonical id replay re-derived (ogRekey):
//
//   - a content-hash-suffixed id (sha256-) can be renamed whenever any leaf
//     of the object migrates or an embedded reference rewrites;
//   - a key-suffixed id (key-) can be renamed only for a frozen kind with an
//     identity formula in ogIdentityFormulas whose identity fields migrated;
//   - a key-suffixed id of a frozen kind with no identity formula (Autopaper
//     capture ids, obj:choir.web_capture:<owner>:key-<hex>, are this shape)
//     keeps its canonical id in ogRekey — or the migration refuses loudly
//     when an identity-shaped leaf migrated — so its old id can never enter
//     the alias ledger;
//   - edge ids hash their endpoints and metadata, so any valid
//     edge:<kind>:<suffix> token (matching objectgraph.validateEdgeKind,
//     including kinds that contain spaces) fails closed.
//
// The scan never skips past an accepted key- suffix, so a second obj: or edge:
// token glued onto a capture id is still scanned and refused. Every obj:
// occurrence fails closed unless it parses as an exact never-aliased id;
// ordinary prose such as "knowledge:" or "pledge:" (whose "edge:" has no
// second colon and suffix) is unchanged by replay.
func textureSourceLeafCarriesRewritableRef(v string) bool {
	for i := 0; i < len(v); i++ {
		switch {
		case strings.HasPrefix(v[i:], "obj:"):
			kind, owner, suffix, ok := textureSourceObjectRefAt(v, i)
			if !ok || !textureSourceObjectRefNeverAliased(kind, owner, suffix) {
				return true
			}
		case strings.HasPrefix(v[i:], "edge:"):
			if textureSourceEdgeRefAt(v, i) {
				return true
			}
		}
	}
	return false
}

// textureSourceObjectRefAt parses obj:<kind>:<owner>:<suffix> at value[start]
// for strict URL-safe/ID-safe segments. Callers fail closed whenever ok is
// false, so malformed or space-containing obj: tokens are always refused.
func textureSourceObjectRefAt(value string, start int) (kind, owner, suffix string, ok bool) {
	if !strings.HasPrefix(value[start:], "obj:") {
		return "", "", "", false
	}
	cursor := start + len("obj:")
	kindStart := cursor
	cursor = textureSourceRefSegmentEnd(value, cursor)
	if cursor == kindStart || cursor >= len(value) || value[cursor] != ':' {
		return "", "", "", false
	}
	kind = value[kindStart:cursor]
	cursor++
	ownerStart := cursor
	cursor = textureSourceRefSegmentEnd(value, cursor)
	if cursor == ownerStart || cursor >= len(value) || value[cursor] != ':' {
		return "", "", "", false
	}
	owner = value[ownerStart:cursor]
	cursor++
	suffixStart := cursor
	cursor = textureSourceRefSegmentEnd(value, cursor)
	if cursor == suffixStart {
		return "", "", "", false
	}
	return kind, owner, value[suffixStart:cursor], true
}

// textureSourceEdgeRefAt reports whether value[start:] begins with a valid
// edge:<kind>:<suffix> token under objectgraph.validateEdgeKind (kind is
// non-blank and contains none of the forbidden separator bytes, so kinds with
// spaces such as "edge:custom kind:<hex>" are caught and refused). Prose such
// as "pledge: obj:choir.web_capture:..." has a leading space immediately after
// "edge:" and a non-hex word after the second colon, so it is distinguished
// from a canonical edge id (whose BuildEdgeID suffix is hex).
func textureSourceEdgeRefAt(value string, start int) bool {
	if !strings.HasPrefix(value[start:], "edge:") {
		return false
	}
	cursor := start + len("edge:")
	kindStart := cursor
	for cursor < len(value) && !textureSourceForbiddenKindByte(value[cursor]) {
		cursor++
	}
	if cursor >= len(value) || value[cursor] != ':' {
		return false
	}
	if strings.TrimSpace(value[kindStart:cursor]) == "" {
		return false
	}
	suffixStart := cursor + 1
	suffixEnd := textureSourceRefSegmentEnd(value, suffixStart)
	if suffixEnd == suffixStart {
		return false
	}
	if value[kindStart] <= ' ' {
		return textureSourceHasHexPrefix(value[suffixStart:], 4)
	}
	return true
}

// textureSourceHasHexPrefix reports whether s begins with at least n lowercase
// hex digits, regardless of trailing punctuation or glued letters (so
// "edge: custom kind:<64hex>." and "edge: x:<hex>zz" both fail closed).
func textureSourceHasHexPrefix(s string, n int) bool {
	if len(s) < n {
		return false
	}
	for i := 0; i < n; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func textureSourceForbiddenKindByte(c byte) bool {
	return strings.ContainsRune(":/\\?#[]@!$&'()*+,;=", rune(c))
}

// textureSourceRefSegmentEnd returns the end of one strict canonical-id
// segment starting at start (no forbidden separator, control char, or space).
func textureSourceRefSegmentEnd(value string, start int) int {
	end := start
	for end < len(value) && textureSourceRefSegmentByte(value[end]) {
		end++
	}
	return end
}

func textureSourceRefSegmentByte(c byte) bool {
	if c <= ' ' || c == 0x7f {
		return false
	}
	return !textureSourceForbiddenKindByte(c)
}

// textureSourceObjectRefNeverAliased reports whether replay can never rename
// an object whose canonical id is obj:<kind>:<owner>:<suffix>, and so can
// never record that id in its alias ledger. Only a key-suffixed id of a
// frozen object kind with no identity formula in ogIdentityFormulas meets
// that: ogRekey keeps its canonical id (or the migration refuses when an
// identity-shaped leaf migrated), and no other object can re-derive to that
// key-suffixed id.
func textureSourceObjectRefNeverAliased(kind, owner, suffix string) bool {
	if kind == "" || owner == "" || !strings.HasPrefix(suffix, "key-") || len(suffix) == len("key-") {
		return false
	}
	if _, frozen := vocabmigrate.DecodeOGObjectKind(kind); !frozen {
		return false
	}
	for _, formula := range ogIdentityFormulas {
		if formula.kind == kind {
			return false
		}
	}
	return true
}
