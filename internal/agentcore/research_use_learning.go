package agentcore

import (
	"context"
	"errors"
	"log"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// researchUseAction marks the outcome Texture's use of a Report decides.
// Research's own score of its packet (recordResearchOutcome) stays beside it.
const researchUseAction = "research_use"

// RecordResearchUse writes, once per consumed Research Report, whether the
// consuming turn's Write cited a source it brought. A record Research never
// scored is not a Research Report and is skipped, and the self-score carries
// the link to the Cast's forecast. The record's id comes from the Report's,
// so a repeated commit writes nothing new. A failed append is logged and the
// outcome is lost unless the same commit is retried: the turn stands.
func (rt *Runtime) RecordResearchUse(ctx context.Context, ownerID, computerID, doc string, reports []types.ConsumedReport) {
	if rt == nil || rt.store == nil {
		return
	}
	for _, r := range reports {
		self, err := rt.store.GetCommitmentRecord(ctx, ownerID, computerID, learningRecordID("research-outcome:"+doc+":"+r.RecordID, types.LearningStrokeOutcome))
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			log.Printf("research use story=%s report=%s: %v", doc, r.RecordID, err)
		}
		if err != nil || self == nil || self.Learning == nil || self.Learning.Outcome == nil {
			continue
		}
		verdict := "unused"
		if r.Used {
			verdict = "used"
		}
		rec := LearningRecord{
			Version:      types.LearningVersion,
			DecisionID:   "research-use:" + doc + ":" + r.RecordID,
			ParentID:     self.Learning.ParentID,
			Stroke:       types.LearningStrokeOutcome,
			Desk:         deskmanifest.DocumentCustodianName(),
			SubjectRef:   "story:" + doc,
			Action:       researchUseAction,
			PolicyRev:    captureRouterPolicyRev,
			EvidenceRefs: []string{r.RecordID},
			Outcome: &LearningOutcome{
				Verdict: verdict, Success: r.Used, Final: r.Final,
				Supported: self.Learning.Outcome.Success, StoryDoc: doc,
			},
		}
		if err := rt.appendLearningRecord(ctx, ownerID, computerID, rec); err != nil {
			log.Printf("research use story=%s report=%s: %v", doc, r.RecordID, err)
		}
	}
}
