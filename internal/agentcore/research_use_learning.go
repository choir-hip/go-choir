package agentcore

import (
	"context"
	"log"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// researchUseAction marks the outcome Texture's use of a Report decides.
// Research's own score of its packet (recordResearchOutcome) stays beside it.
const researchUseAction = "research_use"

// The two scores of one Report name it the same way after these prefixes.
const (
	researchSelfScorePrefix = "research-outcome:"
	researchUsePrefix       = "research-use:"
)

// RecordResearchUse writes, once per consumed Research Report, whether the
// consuming turn's Write cited a source it brought. It names the Report only:
// Research's self-score names the Cast, may be written after this record, and
// the fold (researchGapFold) joins the two. The record's id comes from the
// Report's, so a repeated commit writes nothing new. A failed append is logged
// and the outcome is lost unless the same commit is retried: the turn stands.
func (rt *Runtime) RecordResearchUse(ctx context.Context, ownerID, computerID, doc string, reports []types.ConsumedReport) {
	if rt == nil || rt.store == nil {
		return
	}
	for _, r := range reports {
		verdict := "unused"
		if r.Used {
			verdict = "used"
		}
		rec := LearningRecord{
			Version:      types.LearningVersion,
			DecisionID:   researchUsePrefix + doc + ":" + r.RecordID,
			Stroke:       types.LearningStrokeOutcome,
			Desk:         deskmanifest.DocumentCustodianName(),
			SubjectRef:   "story:" + doc,
			Action:       researchUseAction,
			PolicyRev:    captureRouterPolicyRev,
			EvidenceRefs: []string{r.RecordID},
			Outcome:      &LearningOutcome{Verdict: verdict, Success: r.Used, Final: r.Final, StoryDoc: doc},
		}
		if err := rt.appendLearningRecord(ctx, ownerID, computerID, rec); err != nil {
			log.Printf("research use story=%s report=%s: %v", doc, r.RecordID, err)
		}
	}
}
