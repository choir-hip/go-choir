package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The external score of a Research Cast: did a Texture revision committed
// after Texture read the Report cite a source that Report's packet brought
// and the story did not already cite before the Report? Research's own
// outcome (recordResearchOutcome) stays as it is, for history and as the self
// score; these append-only LearningRecords are the external witness Texture's
// committed revisions provide. They are written by host code from committed
// state only (the revision's actual citations and the stored Report records
// in Texture's inbox), never from a model's claim that it used a source.
// They carry the same forecast as ParentID and a deterministic DecisionID per
// Cast and state, so a replay or retry appends nothing twice.

const (
	researchExternalPending = "pending"
	researchExternalUsed    = "used"
	researchExternalUnused  = "unused"
)

// researchExternalSettleTimeout bounds one settlement at a Texture commit:
// a bounded set of point reads and the one learning write. The commit has
// already landed, so a timeout or failure is logged and never fails it.
var researchExternalSettleTimeout = 5 * time.Second

func researchExternalDecisionID(doc, castID, state string) string {
	return "research-external-" + strings.TrimSpace(state) + ":" + strings.TrimSpace(doc) + ":" + strings.TrimSpace(castID)
}

func isResearchExternalRecord(rec LearningRecord) bool {
	return rec.Action == "cast_research" && rec.Stroke == types.LearningStrokeOutcome &&
		rec.Outcome != nil && rec.Desk == deskmanifest.DocumentCustodianName() &&
		strings.HasPrefix(strings.TrimSpace(rec.DecisionID), "research-external-")
}

// recordResearchExternalPending marks a Cast open when Research's Report is
// recorded. It is written after the self-score record and only when the
// Report was paired to an exact Texture Cast, so a Report with no Cast stays
// unscoreable and old self-only history (which carries no such marker) is
// never settled or counted as pending.
func (rt *Runtime) recordResearchExternalPending(ctx context.Context, ownerID, computerID, doc, castID, parentID string) {
	doc, castID, parentID = strings.TrimSpace(doc), strings.TrimSpace(castID), strings.TrimSpace(parentID)
	if rt == nil || rt.store == nil || doc == "" || castID == "" || parentID == "" {
		return
	}
	rec := LearningRecord{
		Version:    types.LearningVersion,
		DecisionID: researchExternalDecisionID(doc, castID, researchExternalPending),
		ParentID:   parentID,
		Stroke:     types.LearningStrokeOutcome,
		Desk:       deskmanifest.DocumentCustodianName(),
		SubjectRef: "story:" + doc,
		Action:     "cast_research",
		PolicyRev:  captureRouterPolicyRev,
		Outcome: &LearningOutcome{
			Verdict:  researchExternalPending,
			Success:  false,
			StoryDoc: doc,
			Summary:  "Research Report recorded; waiting for Texture's first revision after reading it",
		},
	}
	if err := rt.appendLearningRecord(ctx, ownerID, computerID, rec); err != nil {
		log.Printf("research external pending story=%s cast=%s: %v", doc, castID, err)
	}
}

func (rt *Runtime) appendResearchExternalOutcome(ctx context.Context, ownerID, computerID, doc, castID, parentID, verdict string, evidence []string, matched int) error {
	verdict = strings.TrimSpace(verdict)
	if verdict != researchExternalUsed && verdict != researchExternalUnused {
		return fmt.Errorf("research external outcome: unknown verdict %q", verdict)
	}
	doc, castID, parentID = strings.TrimSpace(doc), strings.TrimSpace(castID), strings.TrimSpace(parentID)
	if doc == "" || castID == "" || parentID == "" {
		return fmt.Errorf("research external outcome: doc, cast and parent are required")
	}
	summary := "Texture's revision did not cite a new source from the Report"
	if verdict == researchExternalUsed {
		summary = "Texture's revision cited " + intWord(matched) + " new source(s) from the Report"
	}
	rec := LearningRecord{
		Version:      types.LearningVersion,
		DecisionID:   researchExternalDecisionID(doc, castID, verdict),
		ParentID:     parentID,
		Stroke:       types.LearningStrokeOutcome,
		Desk:         deskmanifest.DocumentCustodianName(),
		SubjectRef:   "story:" + doc,
		Action:       "cast_research",
		PolicyRev:    captureRouterPolicyRev,
		EvidenceRefs: evidence,
		Outcome: &LearningOutcome{
			Verdict:    verdict,
			Success:    verdict == researchExternalUsed,
			NewOrigins: matched,
			StoryDoc:   doc,
			Summary:    summary,
		},
	}
	return rt.appendLearningRecord(ctx, ownerID, computerID, rec)
}

// researchExternalCandidates lists the Casts of a story that may be settled
// or upgraded at this revision: a Cast marked pending, or a Cast already
// settled unused. The fold is the bounded in-memory snapshot the forecast
// already reads; no tape scan runs on the commit path.
func (rt *Runtime) researchExternalCandidates(ctx context.Context, ownerID, computerID, doc string) ([]researchExternalCandidate, error) {
	if rt == nil || rt.store == nil {
		return nil, fmt.Errorf("learning records: runtime store unavailable")
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	c := &rt.routerLearning
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, err := rt.routerLearningEntryLocked(ctx, ownerID, computerID)
	if err != nil {
		return nil, err
	}
	return entry.research.externalCandidates(doc), nil
}

// SettleResearchOutcomeForTextureRevision records Texture's external score
// for every open or unused Research Cast of the revision's story when the
// revision is Texture's own (an owner edit is not Texture's use). It reads
// the stored Report packets and Texture's read cursor; it never changes the
// committed revision. Called after the revision commits, its error is
// logged by the caller and never fails the commit.
func (rt *Runtime) SettleResearchOutcomeForTextureRevision(ctx context.Context, ownerID, computerID string, rev types.Revision) error {
	if rt == nil || rt.store == nil {
		return fmt.Errorf("research external outcome: runtime store unavailable")
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	doc := strings.TrimSpace(rev.DocID)
	if ownerID == "" || computerID == "" || doc == "" || strings.TrimSpace(rev.RevisionID) == "" {
		return nil
	}
	if rev.AuthorKind != types.AuthorAppAgent {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, researchExternalSettleTimeout)
	defer cancel()
	candidates, err := rt.researchExternalCandidates(ctx, ownerID, computerID, doc)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		return nil
	}
	textureInbox := deskmanifest.DocumentInbox(doc)
	cursor, err := rt.store.ReaderCursor(ctx, ownerID, computerID, textureInbox, textureInbox)
	if err != nil {
		return fmt.Errorf("research external outcome: Texture read cursor: %w", err)
	}
	revCites, err := researchRevisionCitedKeys(rev)
	if err != nil {
		return fmt.Errorf("research external outcome: revision citations: %w", err)
	}
	var parentCites researchCitedKeys
	if parentID := strings.TrimSpace(rev.ParentRevisionID); parentID != "" {
		parent, err := rt.loadRevisionForResearchSettlement(ctx, ownerID, computerID, rev, parentID)
		if err != nil {
			return fmt.Errorf("research external outcome: parent revision %s: %w", parentID, err)
		}
		if parentCites, err = researchRevisionCitedKeys(parent); err != nil {
			return fmt.Errorf("research external outcome: parent citations: %w", err)
		}
	}
	for _, cand := range candidates {
		sourceKeys, read, err := rt.researchReportSourceKeys(ctx, ownerID, computerID, textureInbox, cursor, cand.reportIDs)
		if err != nil {
			return err
		}
		if !read {
			continue
		}
		var novel, matched []string
		for _, key := range sourceKeys {
			if parentCites.has(key) {
				continue
			}
			novel = append(novel, key)
			if revCites.has(key) {
				matched = append(matched, key)
			}
		}
		if cand.extSettled {
			// Already unused: only a later revision that newly cites one of
			// the Report's sources upgrades it, once.
			if len(matched) == 0 {
				continue
			}
			if err := rt.appendResearchExternalOutcome(ctx, ownerID, computerID, doc, cand.castID, cand.forecastRecordID,
				researchExternalUsed, externalEvidenceKeys(matched), len(matched)); err != nil {
				return err
			}
			continue
		}
		verdict, evidence := researchExternalUnused, externalEvidenceKeys(novel)
		if len(matched) > 0 {
			verdict, evidence = researchExternalUsed, externalEvidenceKeys(matched)
		}
		if err := rt.appendResearchExternalOutcome(ctx, ownerID, computerID, doc, cand.castID, cand.forecastRecordID,
			verdict, evidence, len(matched)); err != nil {
			return err
		}
	}
	return nil
}

func externalEvidenceKeys(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	out := make([]string, 0, len(keys))
	seen := map[string]bool{}
	for _, key := range keys {
		value := strings.TrimPrefix(strings.TrimPrefix(key, "cap:"), "uri:")
		if value == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func (rt *Runtime) loadRevisionForResearchSettlement(ctx context.Context, ownerID, computerID string, rev types.Revision, revisionID string) (types.Revision, error) {
	ctx = withKindReader(ctx, "choir.texture_revision")
	if strings.TrimSpace(rev.TrajectoryID) != "" {
		return rt.store.GetLifecycleRevision(ctx, ownerID, computerID, revisionID)
	}
	return rt.store.GetRevision(ctx, revisionID, ownerID)
}

type researchCitedKeys struct {
	captures map[string]bool
	uris     map[string]bool
}

func (k researchCitedKeys) has(key string) bool {
	if strings.HasPrefix(key, "cap:") {
		return k.captures[strings.TrimPrefix(key, "cap:")]
	}
	if strings.HasPrefix(key, "uri:") {
		return k.uris[strings.TrimPrefix(key, "uri:")]
	}
	return false
}

func researchRevisionCitedKeys(rev types.Revision) (researchCitedKeys, error) {
	captures, uris, err := texturewrite.CitedSourceKeys(rev)
	if err != nil {
		return researchCitedKeys{}, err
	}
	out := researchCitedKeys{captures: map[string]bool{}, uris: map[string]bool{}}
	for _, id := range captures {
		if id = strings.TrimSpace(id); id != "" {
			out.captures[id] = true
		}
	}
	for _, uri := range uris {
		if norm := sources.NormalizeURL(uri); norm != "" {
			out.uris[norm] = true
		}
	}
	return out, nil
}

func researchReportSourceKey(src types.CoagentPacketSource) string {
	if cid := strings.TrimSpace(src.Target.CaptureID); cid != "" {
		return "cap:" + cid
	}
	if uri := sources.NormalizeURL(src.Target.URI); uri != "" {
		return "uri:" + uri
	}
	return ""
}

// researchReportSourceKeys reads the stored Report records of one Cast that
// Texture's read cursor has reached, returning their source keys in a
// stable order. A Cast whose Reports are all past the cursor is not read:
// its external score stays pending.
func (rt *Runtime) researchReportSourceKeys(ctx context.Context, ownerID, computerID, textureInbox string, cursor int64, reportIDs []string) ([]string, bool, error) {
	seen := map[string]bool{}
	read := false
	for _, reportID := range reportIDs {
		reportID = strings.TrimSpace(reportID)
		if reportID == "" {
			continue
		}
		rec, err := rt.store.GetCommitmentRecord(ctx, ownerID, computerID, reportID)
		if err != nil {
			return nil, false, fmt.Errorf("research external outcome: report %s: %w", reportID, err)
		}
		if rec == nil || rec.Inbox != textureInbox || rec.InboxSeq <= 0 || rec.InboxSeq > cursor {
			continue
		}
		read = true
		raw := strings.TrimSpace(rec.Prediction.Hypothesis)
		if raw == "" {
			continue
		}
		var packet types.SourcePacket
		if err := json.Unmarshal([]byte(raw), &packet); err != nil {
			log.Printf("research external outcome: report %s packet unreadable: %v", reportID, err)
			continue
		}
		for _, src := range packet.Sources {
			if key := researchReportSourceKey(src); key != "" {
				seen[key] = true
			}
		}
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys, read, nil
}
