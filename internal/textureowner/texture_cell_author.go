package textureowner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// texture_cell_author.go — a Texture cell's turn (Cut 2 2a). The cell builds
// one yaegikernel.TextureTurn with choir.Write, Done, Wait and Reject; the
// reducer folds its dispatch in and calls CommitCellTextureAuthor (the
// committer autoputer registers for agentcore.TextureRevisionKind), which
// commits it through the atomic
// ApplyTextureTurn transaction:
//
//   - Write: the script materializes against the revision the cell's frame
//     showed (internal/texturewrite) and commits as the next revision; with
//     Done in the same cell it completes the caller's work.
//   - Done alone completes the work at the current revision.
//   - Wait commits a wait turn; Reject and the runtime's Idle commit a turn
//     with no semantic change. Rejects name records (the reason is the
//     turn's) or leftover update packets (rejected dispositions).
//
// Texture stays the sole writer of canonical revisions: nothing else here
// mints one.

// CommitCellTextureAuthor is the texture_revision committer (autoputer
// registers it as a committer.Func). bodyJSON
// is the folded turn; revisionIdentity is the deterministic per-cell
// idempotency identity the reducer derives, so a replayed cell replays the
// same commit. Returns a JSON receipt describing the commit.
func (h *Handler) CommitCellTextureAuthor(ctx context.Context, rec *types.RunRecord, bodyJSON string, revisionIdentity string) (string, error) {
	if h == nil || h.Store == nil {
		return "", fmt.Errorf("texture cell author: runtime store unavailable")
	}
	if rec == nil {
		return "", fmt.Errorf("texture cell author: missing run record")
	}
	// A replayed cell re-derives the same identity: return the receipt the
	// committed turn already recorded on the durable run tape instead of
	// re-committing — ApplyTextureTurn is head-pinned, so a second dispatch
	// would CAS-conflict on the head the first commit advanced.
	var turn yaegikernel.TextureTurn
	dec := json.NewDecoder(strings.NewReader(bodyJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&turn); err != nil {
		return "", fmt.Errorf("texture cell author: decode turn: %w", err)
	}
	receipt, ok := h.cellAuthorReceipt(ctx, rec, revisionIdentity)
	if !ok {
		var err error
		if receipt, err = h.commitTextureTurn(ctx, rec, turn, strings.TrimSpace(revisionIdentity)); err != nil {
			return "", err
		}
		h.recordCellAuthorReceipt(ctx, rec, revisionIdentity, receipt)
	} else {
		receipt = replayedReceipt(receipt)
	}
	// What the turn did with the Research Reports it consumed, recorded at
	// its commit point; a replay repeats it under the same record ids.
	var consumed struct {
		Reports []types.ConsumedReport `json:"research_reports"`
	}
	if json.Unmarshal([]byte(receipt), &consumed) == nil && len(consumed.Reports) > 0 {
		h.Core.RecordResearchUse(ctx, rec.OwnerID, strings.TrimSpace(rec.ComputerID), textureTurnDocID(rec), consumed.Reports)
	}
	// The backstop runs on a replay too: an Idle turn whose request close
	// failed after the turn committed closes it on the retry.
	if turn.Idle != "" {
		if err := h.closeUnattendedRequest(ctx, rec, textureTurnDocID(rec), turn); err != nil {
			return "", fmt.Errorf("texture cell author: %w", err)
		}
	}
	// So does the Wait leg: a Wait is only as good as the thing that wakes
	// it, and nothing arms a wake for free text.
	if turn.Wait != "" {
		if err := h.closeUnservedWait(ctx, rec, textureTurnDocID(rec), turn); err != nil {
			return "", fmt.Errorf("texture cell author: %w", err)
		}
	}
	return receipt, nil
}

// replayedReceipt is a turn's stored receipt as a replay answers it: it says it
// is one and names no records, which were named when the turn first committed
// (the runtime logs a research Cast once).
func replayedReceipt(receipt string) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(receipt), &fields) != nil {
		return receipt
	}
	delete(fields, "inbox_records")
	fields["replay"] = json.RawMessage("true")
	out, err := json.Marshal(fields)
	if err != nil {
		return receipt
	}
	return string(out)
}

// textureTurnDocID is the document a Texture run's turn commits on.
func textureTurnDocID(rec *types.RunRecord) string {
	return strings.TrimSpace(firstNonEmpty(metadataStringValue(rec.Metadata, "doc_id"), rec.ChannelID))
}

// cellAuthorReceiptKind marks the durable receipt a committed cell-author turn
// leaves on the run tape. It is the replay identity for a re-reduced cell and
// the restart-durable record that the authoring episode completed.
const cellAuthorReceiptKind = types.RunMemoryEntryKind("texture_cell_author_receipt")

func (h *Handler) cellAuthorReceipt(ctx context.Context, rec *types.RunRecord, revisionIdentity string) (string, bool) {
	if strings.TrimSpace(revisionIdentity) == "" {
		return "", false
	}
	entries, err := h.Store.ListRunMemoryEntries(ctx, rec.OwnerID, rec.RunID)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if e.Kind != cellAuthorReceiptKind {
			continue
		}
		if metadataStringValue(e.Details, "intent_identity") != revisionIdentity {
			continue
		}
		if receipt := metadataStringValue(e.Details, "receipt"); receipt != "" {
			return receipt, true
		}
	}
	return "", false
}

func (h *Handler) recordCellAuthorReceipt(ctx context.Context, rec *types.RunRecord, revisionIdentity, receipt string) {
	if strings.TrimSpace(revisionIdentity) == "" || strings.TrimSpace(receipt) == "" {
		return
	}
	_, _ = h.Store.AppendRunMemoryEntry(ctx, types.RunMemoryEntry{
		RunID:   rec.RunID,
		OwnerID: rec.OwnerID,
		AgentID: rec.AgentID,
		Kind:    cellAuthorReceiptKind,
		Summary: "texture cell authored turn committed",
		Details: map[string]any{"intent_identity": revisionIdentity, "receipt": receipt},
	})
}

// textureTurnReason is the committed reason of a turn: why it was written,
// done or waited, and every rejection.
func textureTurnReason(turn yaegikernel.TextureTurn) string {
	var parts []string
	if turn.Write != nil {
		parts = append(parts, strings.TrimSpace(turn.Write.Why))
	}
	if turn.Done != "" {
		parts = append(parts, "done: "+strings.TrimSpace(turn.Done))
	}
	if turn.Wait != "" {
		parts = append(parts, "waiting: "+strings.TrimSpace(turn.Wait))
	}
	for _, r := range turn.Rejects {
		parts = append(parts, "rejected "+firstNonEmpty(r.RecordID, r.UpdateID)+": "+strings.TrimSpace(r.Why))
	}
	if turn.Idle != "" {
		parts = append(parts, strings.TrimSpace(turn.Idle))
	}
	return strings.Join(parts, "; ")
}

// textureCaptures is the capture store a Write cites from.
func (h *Handler) textureCaptures() texturewrite.CaptureSource {
	if h == nil || h.Core == nil {
		return nil
	}
	return h.Core.TextureCaptures()
}

func (h *Handler) commitTextureTurn(ctx context.Context, rec *types.RunRecord, turn yaegikernel.TextureTurn, identity string) (string, error) {
	ctx = asTextureReader(ctx)
	h.textureEditMu.Lock()
	unlock := sync.OnceFunc(h.textureEditMu.Unlock)
	defer unlock()
	if turn.Write == nil && turn.Done == "" && turn.Wait == "" && len(turn.Rejects) == 0 && turn.Idle == "" {
		return "", fmt.Errorf("texture cell author: the turn has no Write, Done, Wait or Reject")
	}
	// A consumed Report is used only if this turn's Write cites what it
	// brought (commitTextureWrite).
	for i := range turn.Reports {
		turn.Reports[i].Used = false
	}
	computerID := strings.TrimSpace(rec.ComputerID)
	mutation, err := h.Store.GetAgentMutationByRun(ctx, rec.OwnerID, agentMutationComputerID(rec), rec.RunID)
	if err != nil {
		return "", fmt.Errorf("get texture mutation: %w", err)
	}
	if mutation == nil {
		return "", fmt.Errorf("texture mutation not found for run %s", rec.RunID)
	}
	if mutation.State != "pending" {
		return "", fmt.Errorf("texture mutation is %s, not pending: this Texture actor run is no longer writable", mutation.State)
	}
	docID := strings.TrimSpace(firstNonEmpty(metadataStringValue(rec.Metadata, "doc_id"), rec.ChannelID, mutation.DocID))
	if docID == "" {
		return "", fmt.Errorf("doc_id must not be empty")
	}
	if rec.ChannelID != "" && rec.ChannelID != docID {
		return "", fmt.Errorf("doc_id %q does not match texture channel %q", docID, rec.ChannelID)
	}
	if mutation.DocID != docID || mutation.OwnerID != rec.OwnerID {
		return "", fmt.Errorf("texture mutation does not match the turn's document")
	}
	subject, subjectErr := h.Store.GetAgentByScope(ctx, rec.OwnerID, computerID, rec.AgentID)
	durableLifecycle := subjectErr == nil && subject.LifecycleVersion > 0
	if metadataStringValue(rec.Metadata, "lifecycle_work_item_id") != "" && !durableLifecycle {
		return "", fmt.Errorf("get scoped lifecycle Texture subject: %w", subjectErr)
	}
	var doc types.Document
	if durableLifecycle {
		doc, err = h.Store.GetLifecycleDocument(ctx, rec.OwnerID, computerID, docID)
	} else {
		doc, err = h.Store.GetDocument(ctx, docID, rec.OwnerID)
	}
	if err != nil {
		return "", fmt.Errorf("get texture document: %w", err)
	}
	head := strings.TrimSpace(doc.CurrentRevisionID)
	if head == "" {
		return "", fmt.Errorf("document has no current revision")
	}
	base := strings.TrimSpace(turn.BaseRevisionID)
	if base == "" {
		base = head
	}
	if base != head {
		return "", fmt.Errorf("the document changed since your frame (your frame showed revision %s; the head is now %s). Nothing was committed; your next frame shows the new head, so write against it", base, head)
	}
	if durableLifecycle {
		if err := h.refuseDoneOnRejectedRound(ctx, rec, doc, turn); err != nil {
			return "", err
		}
	}
	args := textureTurnArgs{InboxRecords: stampRecordModel(turn.InboxRecords, textureTurnModelID(ctx, rec)), InboxCursor: turn.InboxCursor, WorkDisposition: types.WorkItemOpen, ToolCallID: identity}
	if turn.Done != "" {
		args.WorkDisposition = types.WorkItemCompleted
	}
	for _, r := range turn.Rejects {
		if r.UpdateID != "" {
			args.UpdateDispositions = append(args.UpdateDispositions, textureUpdateDisposition{UpdateID: r.UpdateID, Disposition: string(types.UpdateRejected), Reason: r.Why})
		}
	}
	reason := textureTurnReason(turn)
	if !durableLifecycle && (turn.Write == nil || len(args.InboxRecords) > 0 || args.InboxCursor != nil || len(args.UpdateDispositions) > 0) {
		return "", fmt.Errorf("Texture turns without a revision, dispatch and rejections need a lifecycle Texture document")
	}
	if turn.Write == nil {
		outcome := types.TextureTurnNoSemanticChange
		if turn.Wait != "" {
			outcome = types.TextureTurnWait
		}
		if doc.TrajectoryID == "" || rec.AgentID != currentTextureAgentID(docID) {
			return "", fmt.Errorf("texture turn requires the exact lifecycle Texture caller")
		}
		// A turn that leaves the owner's request open names its next
		// actor, or nothing commits (texture_next_actor.go).
		if err := h.refuseUnattendedTurn(ctx, rec, doc, turn); err != nil {
			return "", err
		}
		result, err := h.applyTextureLifecycleTurn(ctx, rec, doc, args, outcome, types.Revision{}, store.TextureSourceGraphWriteSet{}, reason)
		if err != nil {
			return "", fmt.Errorf("apply atomic Texture turn: %w", err)
		}
		out, _ := json.Marshal(map[string]any{
			"turn": string(result.TextureTurn.Outcome), "doc_id": docID, "head_revision_id": result.TextureTurn.HeadRevisionID,
			"command_id": result.Receipt.CommandID, "replay": result.Replay, "done": turn.Done != "",
			"inbox_records": sentRecords(result), "research_reports": turn.Reports,
		})
		return string(out), nil
	}
	return h.commitTextureWrite(ctx, rec, doc, mutation, turn, args, reason, durableLifecycle, unlock)
}

// sentRecords are the records a turn's transaction sent, each with the round it
// opened, for the committer's receipt. A replayed turn names none: its records
// were named when it first committed.
func sentRecords(result types.LifecycleResult) []types.InboxRecordReceipt {
	if result.Replay || result.TextureTurn == nil {
		return nil
	}
	return result.TextureTurn.InboxRecords
}

// writeChangesNothing reports a Write whose result reads and cites exactly as
// its base: the same projected text (whitespace aside), the same citations
// and the same embedded assets. Bytes of the body differ for reasons that are
// no change to a reader (node ids, ref offsets), and such a Write used to
// commit and publish identical text as a new version, 8% of the revision steps
// of the stories most revised (docs/problems/unsupported-cites-duplicates-and-
// churn-2026-11-10.md, Q3). This is the desk's own content revision only: a
// merge request revision or an owner act commits through other paths.
func writeChangesNothing(base texturedoc.StructuredTextureDoc, baseEntities []texturedoc.SourceEntity, next texturedoc.StructuredTextureDoc, nextEntities []texturedoc.SourceEntity, docID string) bool {
	return texturewrite.ChangesNothing(base, baseEntities, next, nextEntities, docID)
}

// commitTextureWrite materializes a Write against the head and commits it.
func (h *Handler) commitTextureWrite(ctx context.Context, rec *types.RunRecord, doc types.Document, mutation *store.AgentMutation, turn yaegikernel.TextureTurn, args textureTurnArgs, reason string, durableLifecycle bool, unlock func()) (string, error) {
	ctx = asTextureReader(ctx)
	computerID := strings.TrimSpace(rec.ComputerID)
	var baseRev types.Revision
	var err error
	if durableLifecycle {
		baseRev, err = h.Store.GetLifecycleRevision(ctx, rec.OwnerID, computerID, doc.CurrentRevisionID)
	} else {
		baseRev, err = h.Store.GetRevision(ctx, doc.CurrentRevisionID, rec.OwnerID)
	}
	if err != nil {
		return "", fmt.Errorf("get base revision: %w", err)
	}
	baseDoc, baseEntities, err := texturewrite.Base(baseRev)
	if err != nil {
		return "", fmt.Errorf("read base revision: %w", err)
	}
	storyAuto := agentcore.StoryWriteGuard(ctx, h.Store, rec.OwnerID, computerID, doc.TrajectoryID, durableLifecycle)
	v := texturewrite.ValidateWrite(ctx, texturewrite.ValidateInput{
		OwnerID: rec.OwnerID, DocID: doc.DocID, Seed: baseRev.RevisionID,
		BaseDoc: baseDoc, BaseEntities: baseEntities, BaseRevision: baseRev,
		Script: turn.Write.Edits, Handles: turn.Handles,
		Resolver: h.textureCaptures(), Media: h.textureMedia(), StoryAuto: storyAuto,
	})
	if refusal := v.Refusal(); refusal != "" {
		return "", fmt.Errorf("choir.Write refused, nothing committed: %s", refusal)
	}
	result, projection, bodyDoc, entities, content := v.Result, v.Projection, v.BodyDoc, v.SourceEntities, v.Content
	for i, r := range turn.Reports {
		turn.Reports[i].Used = slices.Contains(result.UsedRecords, r.RecordID)
	}
	// After the Write's own checks, so a script error is named first: a
	// Write that leaves the owner's request open names its next actor, or
	// nothing commits (texture_next_actor.go).
	if durableLifecycle {
		if err := h.refuseUnattendedTurn(ctx, rec, doc, turn); err != nil {
			return "", err
		}
	}
	if strings.TrimSpace(doc.TrajectoryID) == "" {
		if err := h.canonicalizeAliasedTextureDocumentTitle(asTextureCustodian(ctx), rec.OwnerID, &doc, time.Now().UTC()); err != nil {
			return "", fmt.Errorf("canonicalize texture document title: %w", err)
		}
	}
	meta := decodeRevisionMetadata(h.buildAppagentRevisionMetadata(ctx, rec, doc, rec.OwnerID, mutation, 0))
	if meta == nil {
		meta = map[string]any{}
	}
	// A cast belongs to this exact revision. Never inherit a prior cast.
	delete(meta, "three_cast")
	if tc := turn.Write.ThreeCast; tc != nil {
		if err := types.ValidateThreeCast(tc); err != nil {
			return "", err
		}
		clean := types.NormalizeThreeCast(tc)
		if clean == nil {
			return "", fmt.Errorf("empty three_cast")
		}
		clean.DeskID, clean.Scale, clean.RevisionRef, clean.CutoffAt = "", types.ThreeCastScaleStory, "", ""
		meta["three_cast"] = clean
	}
	if len(turn.Write.ProminenceHorizons) > 0 {
		meta["prominence_horizons"] = turn.Write.ProminenceHorizons
	}
	if len(turn.Write.Entities) > 0 {
		meta["topical_entities"] = turn.Write.Entities
	}
	meta["texture_write_why"] = strings.TrimSpace(turn.Write.Why)
	if len(turn.Reports) > 0 {
		meta["texture_research_reports"] = turn.Reports
	}
	if p := turn.Write.PSupported; p != nil {
		// The Write's self-score; the turn's transaction copies it onto
		// each new citation's check memo (icrl-calibration-experiment).
		meta[store.RevisionMetaPSupported] = *p
	}
	meta["texture_write_directives"] = result.Ops
	meta["texture_write_base_revision_id"] = baseRev.RevisionID
	embeddedDigests := texturedoc.EmbeddedDigests(result.Doc)
	if len(embeddedDigests) > 0 {
		meta[textureEmbeddedAssetsMetadataKey] = embeddedDigests
	}
	if len(result.Dropped) > 0 {
		meta[texturewrite.DroppedMetadataKey] = result.Dropped
	}
	// Each citation's quote check rides the revision, where the reader and
	// the version overlay read it (Cut 2 2a (v)); the support pairs are
	// listed to management by the turn's transaction below.
	checks, _ := texturewrite.Checks(result.Doc, doc.DocID, "")
	if len(checks) > 0 {
		meta[texturewrite.ChecksMetadataKey] = checks
	}
	// The first revision a prompt document gets from the desk, when it cites
	// nothing, is v1 from the model's own knowledge, and says so.
	// A store error is not "no mail": it stamps nothing.
	if mailHead, headErr := h.Store.InboxHead(ctx, rec.OwnerID, doc.ComputerID, strings.TrimSpace(rec.AgentID)); headErr == nil {
		markModelPriorInterim(rec, meta, baseRev, len(projection.SourceRefs), mailHead > 0)
	}
	if strings.TrimSpace(doc.TrajectoryID) == "" {
		canonicalPath, err := h.ensureCanonicalTextureProjectionPath(ctx, rec.OwnerID, doc)
		if err != nil {
			return "", fmt.Errorf("ensure canonical texture projection path: %w", err)
		}
		if canonicalPath != "" {
			meta[canonicalTextureSourcePathMetadataKey] = canonicalPath
		}
	}
	rawMeta, _ := json.Marshal(meta)
	now := time.Now().UTC()
	rev := types.Revision{
		RevisionID:       uuid.NewString(),
		DocID:            doc.DocID,
		OwnerID:          rec.OwnerID,
		AuthorKind:       types.AuthorAppAgent,
		AuthorLabel:      "appagent",
		Content:          content,
		BodyDoc:          bodyDoc,
		SourceEntities:   entities,
		Citations:        json.RawMessage("[]"),
		Metadata:         sanitizeTextureToolRevisionMetadata(rawMeta),
		Provenance:       stampOpedLinks(inheritParentLinks(buildStructuredAppagentRevisionProvenance(rec, entities, now), baseRev), rec),
		ParentRevisionID: baseRev.RevisionID,
		CreatedAt:        now,
	}
	graph, err := textureToolSourceGraphWriteSet(rev, materializedTextureEdit{BodyDoc: bodyDoc, SourceEntities: entities}, rec)
	if err != nil {
		return "", fmt.Errorf("build Texture source graph: %w", err)
	}
	var sent []types.InboxRecordReceipt
	if strings.TrimSpace(doc.TrajectoryID) != "" {
		// A turn on records has no work item (Cut 1); the caller agent and
		// run authorize it, and the store checks a named work item.
		if agentID := strings.TrimSpace(rec.AgentID); agentID == "" || agentID != currentTextureAgentID(doc.DocID) {
			return "", fmt.Errorf("create Texture revision: run agent %q does not own lifecycle subject %q", agentID, currentTextureAgentID(doc.DocID))
		}
		rev.RevisionID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(strings.Join([]string{
			"choir:texture:lifecycle-revision", doc.TrajectoryID, baseRev.RevisionID, objectgraph.SHA256(bodyDoc),
		}, ":"))).String()
		rev.ComputerID = strings.TrimSpace(doc.ComputerID)
		if graph, err = textureToolSourceGraphWriteSet(rev, materializedTextureEdit{BodyDoc: bodyDoc, SourceEntities: entities}, rec); err != nil {
			return "", fmt.Errorf("build Texture source graph: %w", err)
		}
		_, args.Citations = texturewrite.Checks(result.Doc, doc.DocID, rev.RevisionID)
		// Pin before the commit, as the evidence path does: a pin whose
		// commit then fails is an extra hold; a revision without its pin
		// could be orphaned.
		if err := h.pinEmbeddedAssets(embeddedDigests, doc.DocID, rev.RevisionID); err != nil {
			return "", fmt.Errorf("choir.Write refused, nothing committed: %w", err)
		}
		applied, applyErr := h.applyTextureLifecycleTurn(ctx, rec, doc, args, types.TextureTurnRevision, rev, graph, reason)
		if applyErr != nil {
			if errors.Is(applyErr, store.ErrConcurrentStateChange) || errors.Is(applyErr, store.ErrStaleDocumentHead) {
				// A late owner edit invalidates this attempt only: the run and
				// its mutation stay alive and the next frame shows the head.
				return "", fmt.Errorf("the document or its owner instructions changed while this turn committed; nothing was committed, and your next frame shows the new head: %w", applyErr)
			}
			return "", fmt.Errorf("apply atomic Texture turn: %w", applyErr)
		}
		sent = sentRecords(applied)
		h.recordTextureAudit(ctx, "revision_committed", rec.OwnerID, doc.ComputerID, doc.TrajectoryID, doc.DocID, rev.RevisionID, applied.Receipt.CommandID, applied.Receipt.CommandDigest, applied.Trajectory.LifecycleVersion)
		h.emitUpdateFinished(ctx, rec.OwnerID, doc, baseRev, rev.RevisionID)
		// The commit listed its new citation pairs; Jev judges them off
		// this path (support-judgement-to-jev-design-2026-10-14). The
		// hand-off returns at once; a failure reaches this Texture's inbox.
		if h.Core != nil {
			h.Core.JudgeRevisionSupport(rec.OwnerID, doc.ComputerID, rec.RunID, rev.RevisionID, args.Citations)
		}
	} else if err := h.pinEmbeddedAssets(embeddedDigests, doc.DocID, rev.RevisionID); err != nil {
		return "", fmt.Errorf("choir.Write refused, nothing committed: %w", err)
	} else if err := h.Store.CreateRevisionWithSourceGraph(ctx, rev, graph); err != nil {
		return "", fmt.Errorf("create Texture revision: %w", err)
	}
	var stored types.Revision
	if durableLifecycle {
		stored, err = h.Store.GetLifecycleRevision(ctx, rec.OwnerID, computerID, rev.RevisionID)
	} else {
		stored, err = h.Store.GetRevision(ctx, rev.RevisionID, rec.OwnerID)
	}
	if err != nil {
		return "", fmt.Errorf("load created Texture revision: %w", err)
	}
	if !durableLifecycle {
		auditDigest := textureAuditDigest("revision_committed", rec.OwnerID, computerID, doc.DocID, stored.RevisionID, stored.RevisionHash)
		h.recordTextureAudit(ctx, "revision_committed", rec.OwnerID, computerID, stored.TrajectoryID, doc.DocID, stored.RevisionID, "texture-revision:"+doc.DocID+":"+stored.RevisionID, auditDigest, 0)
	}
	h.emitTextureDocumentRevisionEventForRun(ctx, rec, stored)
	completed, _ := json.Marshal(map[string]string{"doc_id": doc.DocID, "revision_id": stored.RevisionID, "loop_id": rec.RunID})
	h.emitTextureAgentEvent(ctx, rec, types.EventTextureAgentRevisionCompleted, events.CauseToolExecution, completed)
	// The revision is durable and emitted. The remaining work uses this
	// revision and this turn, independent of subsequent document edits.
	unlock()
	// A live Texture write records its multi-horizon prominence forecasts in
	// the world machine before auto-publish reads the revision, so the
	// published manifest and the revision response carry the normalized
	// prominence score the front page ranks by. The later turn bundle writes
	// the same deterministic event IDs idempotently.
	if h.Core != nil && durableLifecycle && turn.Write != nil {
		if perr := h.Core.RecordTextureWriteProminence(ctx, rec, stored.DocID, stored.RevisionID, turn.Write); perr != nil {
			log.Printf("texture commit: prominence for %s revision %s: %v", stored.DocID, stored.RevisionID, perr)
		}
	}
	// A story opened with publish auto publishes this revision as its next
	// version, after the commit and off its path (Cut 2 2b). A failed
	// publish is a gap; nothing here waits for it. A revision that cites
	// no source is held, and the turn's result says why.
	publishHeld := ""
	switch {
	case !durableLifecycle:
		log.Printf("story publish: %s revision %s not considered: the document is not a lifecycle document", doc.DocID, stored.RevisionID)
	case h.Core == nil:
		log.Printf("story publish: %s revision %s not considered: no runtime to publish through", doc.DocID, stored.RevisionID)
	default:
		// The disclosure gate for publication runs inside AutoPublishRevision,
		// only where a publish will happen.
		publishHeld = h.Core.AutoPublishRevision(ctx, *rec, doc, stored)
	}
	committed := map[string]any{
		"turn": string(types.TextureTurnRevision), "doc_id": stored.DocID, "revision_id": stored.RevisionID,
		"base_revision_id": stored.ParentRevisionID, "trajectory_id": stored.TrajectoryID,
		"dropped_citations": len(result.Dropped), "done": turn.Done != "",
		// The records the turn sent, each with the round it opened: the
		// runtime logs a story's Casts to research from them.
		"inbox_records": sent, "research_reports": turn.Reports,
	}
	if publishHeld != "" {
		committed["publish_held"] = "not published: " + publishHeld
	}
	out, _ := json.Marshal(committed)
	return string(out), nil
}
