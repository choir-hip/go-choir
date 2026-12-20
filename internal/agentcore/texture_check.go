package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/texturemedia"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// lifecycleTrajectoryReader is the read CheckWrite and the commit's story
// guard share, satisfied by *store.Store.
type lifecycleTrajectoryReader interface {
	GetLifecycleTrajectory(ctx context.Context, ownerID, computerID, trajectoryID string) (types.TrajectoryRecord, error)
}

// StoryWriteGuard reports whether a Write on a document must pass the
// publish-auto story guards (raw citation leak, accretion and story size,
// restatements). The commit and the cell's CheckWrite call this one gate so
// they cannot disagree on whether a document is a guarded story.
func StoryWriteGuard(ctx context.Context, st lifecycleTrajectoryReader, ownerID, computerID, trajectoryID string, durableLifecycle bool) bool {
	if !durableLifecycle || st == nil {
		return false
	}
	ctx = withKindReader(ctx, "choir.texture_document")
	trajectory, err := st.GetLifecycleTrajectory(ctx, strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(trajectoryID))
	if err != nil {
		return false
	}
	return types.StoryPublishesAuto(trajectory)
}

// CheckTextureWrite runs the commit's exact Texture Write validator on a
// candidate script for rec without staging or mutating anything (K19 T2,
// choir.CheckWrite). It returns the commit's refusal list, the citations the
// edit would drop, body word metrics, and a publish preview for a
// publish-auto story (cited outlets, link-only outlets, and the hold reason
// AutoPublishRevision would record). The handler is read-only: it holds no
// credentials in the cell and writes no store, asset/blob or document state.
func (rt *Runtime) CheckTextureWrite(ctx context.Context, rec *types.RunRecord, records []yaegikernel.InboxRecord, edits string) (yaegikernel.TextureCheckResult, error) {
	if rt == nil || rt.store == nil {
		return yaegikernel.TextureCheckResult{}, fmt.Errorf("texture check: runtime store unavailable")
	}
	if rec == nil {
		return yaegikernel.TextureCheckResult{}, fmt.Errorf("texture check: missing run record")
	}
	ctx = withKindReader(ctx, "choir.texture_document")
	snapshot := textureDocSnapshotForRun(ctx, rt, rec, cellRecords{view: records})
	doc, headRev, _, err := rt.textureRunRevision(ctx, rec, "")
	if err != nil {
		return yaegikernel.TextureCheckResult{}, fmt.Errorf("texture check: %w", err)
	}
	baseID := strings.TrimSpace(headRev.RevisionID)
	if snapshot != nil && strings.TrimSpace(snapshot.RevisionID) != "" {
		baseID = strings.TrimSpace(snapshot.RevisionID)
	}
	result := yaegikernel.TextureCheckResult{BaseRevisionID: baseID}
	if baseID != strings.TrimSpace(headRev.RevisionID) {
		result.Refused = true
		result.Refusals = []string{fmt.Sprintf("the document changed since your frame (your frame showed revision %s; the head is now %s). Nothing was committed; your next frame shows the new head, so write against it", baseID, headRev.RevisionID)}
		return result, nil
	}
	baseDoc, baseEntities, err := texturewrite.Base(headRev)
	if err != nil {
		return yaegikernel.TextureCheckResult{}, fmt.Errorf("texture check: read base revision: %w", err)
	}
	computerID := strings.TrimSpace(rec.ComputerID)
	subject, subjectErr := rt.store.GetAgentByScope(ctx, rec.OwnerID, computerID, rec.AgentID)
	durableLifecycle := subjectErr == nil && subject.LifecycleVersion > 0
	storyAuto := StoryWriteGuard(ctx, rt.store, rec.OwnerID, computerID, doc.TrajectoryID, durableLifecycle)
	handles := map[string]texturewrite.Source{}
	if snapshot != nil {
		for _, src := range snapshot.Sources {
			if strings.TrimSpace(src.Handle) != "" {
				handles[src.Handle] = src
			}
		}
	}
	var resolver texturewrite.CaptureSource
	if captures := rt.TextureCaptures(); captures != nil {
		resolver = captures
	}
	v := texturewrite.ValidateWrite(ctx, texturewrite.ValidateInput{
		OwnerID: rec.OwnerID, DocID: doc.DocID, Seed: headRev.RevisionID,
		BaseDoc: baseDoc, BaseEntities: baseEntities, BaseRevision: headRev,
		Script: edits, Handles: handles, Resolver: resolver,
		Media:     texturemedia.NativeFiles(rt.AssetStore(), true),
		StoryAuto: storyAuto,
	})
	result.Refusals = append([]string(nil), v.Refusals...)
	result.Refused = len(result.Refusals) > 0
	result.Dropped = append([]texturewrite.DroppedCitation(nil), v.Dropped...)
	result.BaseWords, result.NextWords, result.WordDelta = v.BaseWords, v.NextWords, v.WordDelta
	if result.Refused || !storyAuto {
		return result, nil
	}
	// The revision the next commit would create: version = head+1, parent the
	// head, body and entities exactly the validated result.
	previewRev := types.Revision{
		RevisionID: "check-preview", DocID: doc.DocID, OwnerID: rec.OwnerID, ComputerID: doc.ComputerID,
		ParentRevisionID: headRev.RevisionID, VersionNumber: headRev.VersionNumber + 1,
		BodyDoc: v.BodyDoc, SourceEntities: v.SourceEntities,
	}
	eval := rt.evaluateStoryPublish(ctx, rec.OwnerID, doc, previewRev)
	result.Outlets = append([]string(nil), eval.Outlets...)
	result.LinkOnlyOutlets = append([]string(nil), eval.LinkOnly...)
	result.PublishHold = eval.Held
	return result, nil
}

// withTextureCheckRecords carries the cell's frame records to the host's
// read-only Texture check handler (nil when none).
type textureCheckRecordsKey struct{}

func withTextureCheckRecords(ctx context.Context, records []yaegikernel.InboxRecord) context.Context {
	return context.WithValue(ctx, textureCheckRecordsKey{}, records)
}

func textureCheckRecordsFrom(ctx context.Context) []yaegikernel.InboxRecord {
	records, _ := ctx.Value(textureCheckRecordsKey{}).([]yaegikernel.InboxRecord)
	return records
}

// textureCheckEgress serves ActionTextureCheck as the host, read-only.
func (rt *Runtime) textureCheckEgress(ctx context.Context, deskRole string, cellExec toolregistry.ExecutionContext, payload json.RawMessage) (json.RawMessage, error) {
	if !deskmanifest.IsDocumentCustodian(deskRole) {
		return nil, fmt.Errorf("choir.CheckWrite: desk %q may not check a Texture Write", deskRole)
	}
	var in yaegikernel.TextureCheckPayload
	if err := json.Unmarshal(payload, &in); err != nil {
		return nil, fmt.Errorf("choir.CheckWrite: %w", err)
	}
	res, err := rt.CheckTextureWrite(ctx, cellExec.RunRecord, textureCheckRecordsFrom(ctx), in.Edits)
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}
