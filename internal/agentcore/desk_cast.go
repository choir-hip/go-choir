package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

const deskCastMaxResponseBytes = 32 * 1024

// readDeskCastEgress serves choir.ReadDeskCast(deskID, factor, revisionRef...):
// returns one individual cast factor ("pastcast", "nowcast", or "forecast")
// from the target desk's uniform 3-cast (choir.three_cast.v1) without exposing
// the target desk's full context. Enforces desk.cast.read authorization and
// strict cross-desk IFC boundaries (owner-private desks/records are refused to
// non-management desks).
func (rt *Runtime) readDeskCastEgress(ctx context.Context, deskRole string, cellExec toolregistry.ExecutionContext, payload json.RawMessage) (json.RawMessage, error) {
	role := strings.TrimSpace(deskRole)
	d, ok := resolveWorldViewDesk(role)
	if !ok || !d.HasGrant("desk.cast.read") {
		return nil, fmt.Errorf("choir.ReadDeskCast: desk %q is not authorized for desk.cast.read", role)
	}
	var req yaegikernel.ReadDeskCastPayload
	if len(bytes.TrimSpace(payload)) == 0 {
		return nil, errors.New("choir.ReadDeskCast: desk_id and factor are required")
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, fmt.Errorf("choir.ReadDeskCast: decode call: %w", err)
	}
	if req.Factor == "FrontNominations" {
		if !json.Valid(payload) || req.DeskID != "" || req.EntityID != "" {
			return nil, errors.New("invalid Front nomination request")
		}
		return rt.frontNominations(ctx, role, cellExec, req.RevisionRef)
	}
	if req.Factor == "ClaimLedger" || req.Factor == "ConceptHistory" {
		return rt.hypergraphRead(cellExec, req, payload)
	}
	if req.EntityID != "" {
		var speaker struct {
			EntityID string `json:"entity_id"`
		}
		strict := json.NewDecoder(bytes.NewReader(payload))
		strict.DisallowUnknownFields()
		if !json.Valid(payload) || strict.Decode(&speaker) != nil {
			return nil, errors.New("invalid speaker request")
		}
		return rt.speakerDependabilityRead(ctx, cellExec.OwnerID, cellExec.ComputerID, speaker.EntityID)
	}
	targetDesk := strings.TrimSpace(req.DeskID)
	if targetDesk == "" {
		return nil, errors.New("choir.ReadDeskCast: desk_id is required")
	}
	factor, err := types.ParseThreeCastFactor(req.Factor)
	if err != nil {
		return nil, fmt.Errorf("choir.ReadDeskCast: %w", err)
	}
	revisionRef := strings.TrimSpace(req.RevisionRef)
	if rt == nil || rt.store == nil {
		return nil, errors.New("choir.ReadDeskCast: no store on this computer")
	}
	ownerID := strings.TrimSpace(cellExec.OwnerID)
	computerID := strings.TrimSpace(cellExec.ComputerID)
	if ownerID == "" || computerID == "" {
		return nil, errors.New("choir.ReadDeskCast: owner and computer scope are required")
	}
	isMgmt := role == deskmanifest.AdmitterName()

	if role == deskmanifest.Front && !deskmanifest.IsCaptureInbox(targetDesk) && !deskmanifest.IsNewsroomInbox(targetDesk) {
		return nil, fmt.Errorf("refused: Front reads only committed newsroom casts")
	}
	var view types.DeskCastView
	switch {
	case deskmanifest.IsCaptureInbox(targetDesk):
		view, err = rt.captureCast(withKernelReader(ctx), ownerID, computerID, factor, revisionRef)
	case deskmanifest.IsNewsroomInbox(targetDesk):
		var rec *types.CommitmentRecord
		history := newsDecisions
		targetRole, _, _ := strings.Cut(targetDesk, ":")
		if cellExec.AgentID == targetDesk && role == targetRole {
			history = newsSelfBeliefs
		}
		rec, err = rt.appliedNewsHistory(withKernelReader(ctx), ownerID, computerID, targetDesk, revisionRef, history)
		if err == nil && rec == nil {
			err = fmt.Errorf("no applied decision on %s", targetDesk)
		}
		if err == nil {
			var tc types.ThreeCast
			if w := rec.Report.WorkingCast; w != nil {
				tc = w.ThreeCast
				tc.Scale = types.ThreeCastScale(targetRole)
			} else if targetDesk == deskmanifest.FrontInbox {
				tc = rec.Report.FrontDecision.ThreeCast
				tc.Scale = types.ThreeCastScaleFront
			} else {
				tc = rec.Report.BeatDecision.ThreeCast
				tc.Scale = types.ThreeCastScaleBeat
			}
			tc.DeskID, tc.RevisionRef, tc.CutoffAt = targetDesk, rec.RecordID, rec.Provenance.CommittedAt
			labels := types.NewLabelSet(rec.Provenance.Labels...).Union(types.NewLabelSet(types.LabelWorldUntrusted))
			var okCast bool
			view, okCast = tc.ExtractDeskCastView(factor, rec.RecordID, labels.Strings())
			if !okCast {
				err = fmt.Errorf("missing cast factor")
			}
		}
	case deskmanifest.IsResearchSubbeatInbox(targetDesk):
		view, err = rt.readSubbeatResearchDeskCast(ctx, ownerID, computerID, targetDesk, factor, revisionRef, isMgmt)
	case deskmanifest.IsDocumentInbox(targetDesk):
		view, err = rt.readTextureDeskCast(ctx, ownerID, computerID, targetDesk, factor, revisionRef, cellExec.AgentID, isMgmt)
	default:
		return nil, fmt.Errorf("choir.ReadDeskCast: unsupported target desk %q (supported: research:subbeat:<slug>, texture:<doc_id>, beat:<slug>, front:front, capture:capture)", targetDesk)
	}
	if err != nil {
		return nil, fmt.Errorf("choir.ReadDeskCast(%s, %s): %w", targetDesk, factor, err)
	}
	raw, err := json.Marshal(view)
	if err != nil {
		return nil, fmt.Errorf("choir.ReadDeskCast: encode view: %w", err)
	}
	if len(raw) > deskCastMaxResponseBytes {
		return nil, fmt.Errorf("choir.ReadDeskCast: view exceeds %d byte bound (%d bytes)", deskCastMaxResponseBytes, len(raw))
	}
	return json.RawMessage(raw), nil
}

// hasNonCapturePrivateLabel reports whether labels contains any owner-private
// label beyond the standard capture-store floor (owner_private:capture).
// Verified public web captures carry owner_private:capture only because they
// pass through the owner's capture store (publishAutoLabels); any other
// owner_private:* label (mail, texture, document, evidence, app data) blocks
// cross-desk ReadDeskCast for non-management callers.
func hasNonCapturePrivateLabel(labels types.LabelSet) bool {
	capFloor := types.OwnerPrivateLabel("capture")
	for _, l := range labels.Strings() {
		if strings.HasPrefix(l, types.LabelOwnerPrivatePrefix) && l != capFloor {
			return true
		}
	}
	return false
}

func (rt *Runtime) readSubbeatResearchDeskCast(ctx context.Context, ownerID, computerID, targetDesk string, factor types.ThreeCastFactor, revisionRef string, allowPrivate bool) (types.DeskCastView, error) {
	rawSlug, ok := deskmanifest.ResearchSubbeatOfInbox(targetDesk)
	if !ok {
		return types.DeskCastView{}, fmt.Errorf("invalid subbeat desk %q", targetDesk)
	}
	slug, err := normalizeResearchSubbeat(rawSlug)
	if err != nil {
		return types.DeskCastView{}, err
	}
	deskID := deskmanifest.ResearchSubbeatInbox(slug)
	hostInbox := deskmanifest.ResearchSubbeatHostInbox(slug)
	recs, _, err := rt.newestInboxRecords(withKernelReader(ctx), ownerID, computerID, hostInbox, 100)
	if err != nil {
		return types.DeskCastView{}, fmt.Errorf("read %s history: %w", deskID, err)
	}
	for i := len(recs) - 1; i >= 0; i-- {
		rec := recs[i]
		if !rec.Final || rec.SenderInbox != deskID || rec.Report == nil || rec.Report.Recommendation == nil {
			continue
		}
		rm := types.NormalizeResearchSubbeatRecommendation(*rec.Report.Recommendation)
		if rm.Subbeat != slug || rm.ThreeCast == nil {
			continue
		}
		if revisionRef != "" &&
			rec.RecordID != revisionRef &&
			rm.AssignmentID != revisionRef {
			continue
		}
		recLabels := types.NewLabelSet(rec.Provenance.Labels...)
		if hasNonCapturePrivateLabel(recLabels) && !allowPrivate {
			return types.DeskCastView{}, errors.New("refused: target desk cast carries owner-private provenance")
		}
		norm := types.NormalizeThreeCast(rm.ThreeCast)
		if norm == nil {
			continue
		}
		// Host-authoritative attribution: never preserve guest-spoofed desk_id,
		// scale, revision_ref, or cutoff_at on cross-desk DeskCastView.
		norm.DeskID = deskID
		norm.Scale = types.ThreeCastScaleResearch
		norm.RevisionRef = rec.RecordID
		norm.CutoffAt = strings.TrimSpace(rec.Provenance.CommittedAt)
		labels := recLabels.Union(types.NewLabelSet(types.LabelWorldUntrusted))
		view, found := norm.ExtractDeskCastView(factor, rec.RecordID, labels.Strings())
		if !found {
			return types.DeskCastView{}, fmt.Errorf("three_cast on %s revision %s does not populate %s", deskID, rec.RecordID, factor)
		}
		return view, nil
	}
	if revisionRef != "" {
		return types.DeskCastView{}, fmt.Errorf("no three_cast found for %s at revision %q", deskID, revisionRef)
	}
	return types.DeskCastView{}, fmt.Errorf("no three_cast committed yet for %s", deskID)
}

func (rt *Runtime) readTextureDeskCast(ctx context.Context, ownerID, computerID, targetDesk string, factor types.ThreeCastFactor, revisionRef, callerAgentID string, allowPrivate bool) (types.DeskCastView, error) {
	docID := strings.TrimSpace(strings.TrimPrefix(targetDesk, deskmanifest.DocumentCustodianName()+":"))
	if docID == "" {
		return types.DeskCastView{}, errors.New("empty texture document id")
	}
	doc, err := rt.store.GetLifecycleDocument(withKernelReader(ctx), ownerID, computerID, docID)
	if errors.Is(err, store.ErrNotFound) {
		doc, err = rt.store.GetDocument(withKernelReader(ctx), docID, ownerID)
		if err == nil && doc.ComputerID != "" && doc.ComputerID != computerID {
			err = store.ErrNotFound
		}
	}
	if err != nil {
		return types.DeskCastView{}, fmt.Errorf("load document %s: %w", docID, err)
	}
	if doc.ArchivedAt != nil {
		return types.DeskCastView{}, fmt.Errorf("document %s is archived", docID)
	}
	sameDesk := strings.TrimSpace(callerAgentID) == targetDesk
	isPublicStory := false
	if strings.TrimSpace(doc.TrajectoryID) != "" {
		traj, tErr := rt.store.GetLifecycleTrajectory(withKernelReader(ctx), ownerID, computerID, doc.TrajectoryID)
		if tErr != nil && !errors.Is(tErr, store.ErrNotFound) {
			return types.DeskCastView{}, fmt.Errorf("load trajectory: %w", tErr)
		}
		if tErr == nil && traj.ComputerID == computerID && types.StoryPublishesAuto(traj) {
			isPublicStory = true
		}
	}
	if !isPublicStory && !allowPrivate && !sameDesk {
		return types.DeskCastView{}, errors.New("refused: target document is owner-private or not auto-published")
	}
	revID := revisionRef
	if revID == "" {
		revID = strings.TrimSpace(doc.CurrentRevisionID)
	}
	if revID == "" {
		return types.DeskCastView{}, fmt.Errorf("document %s has no committed revision yet", docID)
	}
	rev, err := rt.store.GetLifecycleRevision(withKernelReader(ctx), ownerID, computerID, revID)
	if errors.Is(err, store.ErrNotFound) {
		if revs, lErr := rt.store.ListRevisionsByScope(withKernelReader(ctx), docID, ownerID, computerID, 50); lErr == nil {
			for _, candidate := range revs {
				if candidate.RevisionID == revID {
					rev = candidate
					err = nil
					break
				}
			}
		}
	}
	if err != nil {
		return types.DeskCastView{}, fmt.Errorf("load revision %s: %w", revID, err)
	}
	if rev.DocID != docID {
		return types.DeskCastView{}, fmt.Errorf("revision %s does not belong to document %s", revID, docID)
	}
	revLabels := types.LabelsFromMetadata(rev.Metadata).Union(types.LabelsFromMetadata(rev.Provenance))
	if revLabels.OwnerPrivate() && !allowPrivate && !sameDesk {
		return types.DeskCastView{}, errors.New("refused: target revision carries owner-private provenance")
	}
	var meta struct {
		ThreeCast *types.ThreeCast `json:"three_cast"`
	}
	if len(rev.Metadata) > 0 {
		_ = json.Unmarshal(rev.Metadata, &meta)
	}
	if meta.ThreeCast == nil {
		return types.DeskCastView{}, fmt.Errorf("revision %s carries no three_cast", revID)
	}
	norm := types.NormalizeThreeCast(meta.ThreeCast)
	if norm == nil {
		return types.DeskCastView{}, fmt.Errorf("revision %s carries empty three_cast", revID)
	}
	// Host-authoritative attribution: overwrite guest-supplied fields.
	norm.DeskID = targetDesk
	norm.Scale = types.ThreeCastScaleStory
	norm.RevisionRef = rev.RevisionID
	if !rev.CreatedAt.IsZero() {
		norm.CutoffAt = rev.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
	} else {
		norm.CutoffAt = ""
	}
	labels := revLabels.Union(types.NewLabelSet(types.LabelWorldUntrusted))
	if !isPublicStory {
		// Non-auto-published documents (notebooks, private drafts) always carry
		// owner_private:texture so management/sameDesk reads taint their run.
		labels = labels.Union(types.NewLabelSet(types.OwnerPrivateLabel(deskmanifest.DocumentCustodianName())))
	}
	view, found := norm.ExtractDeskCastView(factor, rev.RevisionID, labels.Strings())
	if !found {
		return types.DeskCastView{}, fmt.Errorf("three_cast on %s revision %s does not populate %s", targetDesk, rev.RevisionID, factor)
	}
	return view, nil
}

// deskCastReadLabels extracts IFC provenance labels carried by a ReadDeskCast
// response so rt.taintRun propagates them onto the calling run. Floors with
// world_untrusted and fails closed with world_untrusted on parse failure.
func deskCastReadLabels(result json.RawMessage) types.LabelSet {
	if len(result) == 0 {
		return types.NewLabelSet(types.LabelWorldUntrusted)
	}
	var body struct {
		ProvenanceLabels []string `json:"provenance_labels"`
	}
	if err := json.Unmarshal(result, &body); err != nil {
		return types.NewLabelSet(types.LabelWorldUntrusted)
	}
	return types.NewLabelSet(body.ProvenanceLabels...).Union(types.NewLabelSet(types.LabelWorldUntrusted))
}
