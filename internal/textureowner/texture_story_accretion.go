package textureowner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// storyWriteRefusal is the commit-path guard for a publish-auto story's Write
// (docs/problems/autopaper-stories-accrete-without-bound-2026-12-19.md). A
// story fed by captures grew by one sentence and one source per capture and
// merged or retired almost nothing, up to 3,808 words with 48 of 167 sentences
// "<Outlet> reports ..." restatements, and a raw {{cite}} leaked into the
// published text. writeChangesNothing passed any +1-sentence append, and the
// publish gate checked only a floor. This refuses, before anything commits,
// the revision that:
//
//   - carries an unresolved {{cite}} / {{ref}} in its text;
//   - adds a run-on paragraph (over 350 words), or grows one already large;
//   - adds words to a story already over 1,600 words;
//   - adds only sentences that restate ones it keeps.
//
// A revision that does not add words is never refused for accretion, so a
// bloated story can be condensed. The seed (nothing published yet) is refused
// only for a run-on. Only a publish-auto story is guarded; any other document
// is not a story. The thresholds and the checks are texturewrite/accretion.go.
// It costs no model call and reads no ledger beyond the head and the
// trajectory.
func (h *Handler) storyWriteRefusal(ctx context.Context, rec *types.RunRecord, doc types.Document, baseRev types.Revision, nextBody json.RawMessage, durableLifecycle bool) string {
	if !durableLifecycle || strings.TrimSpace(doc.TrajectoryID) == "" || h.Store == nil {
		return ""
	}
	computerID := strings.TrimSpace(doc.ComputerID)
	if computerID == "" {
		computerID = strings.TrimSpace(rec.ComputerID)
	}
	trajectory, err := h.Store.GetLifecycleTrajectory(ctx, rec.OwnerID, computerID, doc.TrajectoryID)
	if err != nil || !types.StoryPublishesAuto(trajectory) {
		return ""
	}
	next := texturedoc.TextBlocks(nextBody)
	var reasons []string
	if marker := texturewrite.RawCiteMarker(next); marker != "" {
		reasons = append(reasons, fmt.Sprintf("the text carries an unresolved citation token (%q): a citation is {{cite <handle> \"quote\"}} written outside any backticks, and a LaTeX-style ``quote'' (two backticks) must not be used, because its backticks can pair into a code span that prints the token instead of resolving it; rewrite that sentence with the cite after the words it supports", marker))
	}
	firstVersion := metadataStringValue(decodeRevisionMetadata(baseRev.Metadata), "revision_role") == types.StorySeedRole
	reasons = append(reasons, texturewrite.AccretionRefusals(texturedoc.TextBlocks(baseRev.BodyDoc), next, firstVersion)...)
	if len(reasons) == 0 {
		return ""
	}
	return strings.Join(reasons, "; also ")
}
