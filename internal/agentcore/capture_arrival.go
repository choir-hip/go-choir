package agentcore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Capture arrival (Cut 2 2b, "Living stories"; defaults taken 5): after a
// source poll writes new captures, the runtime appends one system record to
// management:<owner> naming them. The record wakes management; its cursor
// batches whatever accumulated, so there is no debounce. A poll that wrote
// nothing new and has nothing pending appends nothing. A failed append
// leaves its captures on the schedule's pending list, which the next poll's
// arrival names first (L2a A5, defect 2). Only a live poll appends one: a
// crash boot closes every schedule and its pending list, so no arrival is
// minted at boot.

// sourceArrivalPendingLimit bounds a source's pending-arrival list while
// appends keep failing (L2a A5, defect 2). Each arrival names at most the
// poll's own limit; past this bound the oldest pending captures are closed
// unannounced, counted on the schedule and logged.
const sourceArrivalPendingLimit = 200

// captureArrivalItems turns a poll's new captures into arrival items. Every
// field is a pure function of the capture, so a retried poll naming the
// same captures builds the same items.
func captureArrivalItems(captured []sourcegraph.CapturedItem) []types.CaptureArrival {
	items := make([]types.CaptureArrival, 0, len(captured))
	for _, c := range captured {
		id := strings.TrimSpace(c.CaptureID)
		if id == "" {
			continue
		}
		items = append(items, types.CaptureArrival{CaptureID: id, Title: strings.TrimSpace(c.Title), URL: strings.TrimSpace(c.URL),
			PublishedAt: strings.TrimSpace(c.PublishedAt), Language: strings.TrimSpace(c.Language), Script: strings.TrimSpace(c.Script)})
	}
	return items
}

// captureArrivalRequest builds the arrival record command for items. Its
// id is deterministic in the source and the capture set, and its content
// in the items as given, so a retry naming the same items replays instead
// of minting a second record.
func captureArrivalRequest(ownerID, computerID, sourceID string, items []types.CaptureArrival) (types.CommitInboxRecordsRequest, error) {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.CaptureID
	}
	return capturesRecordRequest(ownerID, computerID, sourceID, types.CaptureArrivalRecordID(strings.TrimSpace(sourceID), ids), false, nil, items)
}

// capturesRecordRequest builds a captures record command to management: a
// poll's arrival, or an event's record (a record kind the read side still
// carries; nothing mints one now).
func capturesRecordRequest(ownerID, computerID, sourceID, recordID string, held bool, event *types.CaptureEvent, items []types.CaptureArrival) (types.CommitInboxRecordsRequest, error) {
	ownerID, computerID, sourceID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(sourceID)
	management := deskmanifest.AdmitterInbox(ownerID)
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: recordID,
		Kind: types.CommitmentKindReport, Discrepancy: types.DiscrepancyUnresolved,
		Provenance:  types.CommitmentProvenance{AgentID: types.CaptureArrivalSystemAgentID},
		EmitterKind: types.CommitmentEmitterSystem, ComputerID: computerID,
		Inbox: management, SenderInbox: types.CaptureArrivalSenderInbox(sourceID), Addressee: management,
		SubjectRefs: map[string]string{"source_id": sourceID},
		Captures:    &types.CommitmentCaptures{SourceID: sourceID, Held: held, Event: event, Items: append([]types.CaptureArrival(nil), items...)},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: ownerID, ComputerID: computerID, CommandID: rec.RecordID, Records: []types.CommitmentRecord{rec}}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return types.CommitInboxRecordsRequest{}, err
	}
	req.CommandDigest = digest
	return req, nil
}

// appendCaptureArrival commits one arrival record naming items.
func (rt *Runtime) appendCaptureArrival(ctx context.Context, ownerID, computerID, sourceID string, items []types.CaptureArrival) error {
	if rt == nil || rt.store == nil || len(items) == 0 {
		return nil
	}
	req, err := captureArrivalRequest(ownerID, computerID, sourceID, items)
	if err != nil {
		return err
	}
	return rt.commitCapturesRecord(ctx, req)
}

// captureDeskRoutes reports whether a captures record is one the Capture Desk
// routes: the records the host used to start an intake task for (plain poll
// arrivals and corroborated, unresolved, grown and released event records).
// A record held for its event waits on the event layer, and an
// official_single_outlet record needs a second source that only management
// can ask research for, so both keep their old path: management is woken for
// the latter.
func captureDeskRoutes(rec types.CommitmentRecord) bool {
	c := rec.Captures
	if c == nil || len(c.Items) == 0 || c.RoutedTo != "" || len(c.StartedTasks) > 0 {
		return false
	}
	if c.Held && !(c.Event != nil && c.Event.Reason == types.CaptureEventGrew) {
		return false
	}
	return c.Event == nil || c.Event.Reason != types.CaptureEventOfficial
}

// stampCaptureDeskRouted marks every captures record of req as routed to the
// Capture Desk, and recomputes the command digest when it changed one. It
// never adds a task to req.
func stampCaptureDeskRouted(req types.CommitInboxRecordsRequest) (types.CommitInboxRecordsRequest, error) {
	records := append([]types.CommitmentRecord(nil), req.Records...)
	changed := false
	for i, rec := range records {
		if !captureDeskRoutes(rec) {
			continue
		}
		c := *rec.Captures
		c.RoutedTo = types.CaptureRoutedCaptureDesk
		records[i].Captures = &c
		changed = true
	}
	if !changed {
		return req, nil
	}
	req.Records = records
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return types.CommitInboxRecordsRequest{}, fmt.Errorf("capture arrival %s: digest routed record: %w", req.CommandID, err)
	}
	req.CommandDigest = digest
	return req, nil
}

// commitCapturesRecord commits a captures record command.
func (rt *Runtime) commitCapturesRecord(ctx context.Context, req types.CommitInboxRecordsRequest) error {
	commit := rt.commitCaptureArrival
	if commit == nil {
		commit = func(ctx context.Context, req types.CommitInboxRecordsRequest) error {
			_, err := rt.store.CommitInboxRecords(ctx, req)
			return err
		}
	}
	// Host start on arrival (enforce flip 13.5): the intake task and its
	// opening Cast commit in the arrival's own batch. A failure to plan the
	// task commits the plain arrival, which wakes management as before.
	//
	// The premature Capture Desk cutover (cb4a68cc4) stamped arrivals
	// routed_to capture_desk and minted no task before the Capture Desk opened
	// or fed stories; the paper stopped publishing and OOM-looped. Live
	// arrivals mint their intake task again until the Capture Desk wires that
	// wake path (docs/problems/paper-oom-and-premature-capture-desk-cutover-
	// 2026-12-21.md). stampCaptureDeskRouted and CaptureRoutedCaptureDesk stay
	// available for that later cutover, but are not stamped on live arrivals.
	if minted, started, err := rt.withIntakeTask(ctx, req); err != nil {
		log.Printf("capture arrival %s: no intake task minted, management is woken instead: %v", req.CommandID, err)
	} else if started {
		req = minted
		ctx = withKindCustodian(ctx, "choir.management_task")
	}
	if err := commit(ctx, req); err != nil {
		return fmt.Errorf("capture arrival %s: %w", req.CommandID, err)
	}
	return nil
}

// announceCaptures appends one arrival naming the source's pending
// captures first (oldest first), then this poll's new ones, at most limit
// of them (L2a A5, defect 2). It returns what is still pending: the
// captures past the limit, or, when the append failed, all of them. An
// append refused as a conflicting command means a record naming exactly
// these captures was already committed, so they were announced and leave
// the list.
func (rt *Runtime) announceCaptures(ctx context.Context, ownerID, computerID, sourceID string, pending []types.CaptureArrival, captured []sourcegraph.CapturedItem, limit int) ([]types.CaptureArrival, error) {
	rest, _, _, err := rt.announceCapturesRecord(ctx, ownerID, computerID, sourceID, pending, captured, limit)
	return rest, err
}

// announceCapturesRecord is announceCaptures returning the committed arrival
// record's id and the capture ids it names (empty recordID when the commit
// failed).
func (rt *Runtime) announceCapturesRecord(ctx context.Context, ownerID, computerID, sourceID string, pending []types.CaptureArrival, captured []sourcegraph.CapturedItem, limit int) ([]types.CaptureArrival, string, map[string]bool, error) {
	queue := make([]types.CaptureArrival, 0, len(pending)+len(captured))
	seen := map[string]bool{}
	for _, item := range append(append([]types.CaptureArrival(nil), pending...), captureArrivalItems(captured)...) {
		if item.CaptureID == "" || seen[item.CaptureID] {
			continue
		}
		seen[item.CaptureID] = true
		queue = append(queue, item)
	}
	if len(queue) == 0 {
		return nil, "", nil, nil
	}
	if limit <= 0 {
		limit = researchtools.EffectivePollMaxItems(0)
	}
	announce := queue[:min(limit, len(queue))]
	rest := queue[len(announce):]
	recordID := types.CaptureArrivalRecordID(strings.TrimSpace(sourceID), arrivalIDs(announce))
	announced := make(map[string]bool, len(announce))
	for _, item := range announce {
		announced[item.CaptureID] = true
	}
	if err := rt.appendCaptureArrival(ctx, ownerID, computerID, sourceID, announce); err != nil {
		if errors.Is(err, store.ErrLifecycleCommandConflict) {
			log.Printf("capture arrival: %s: %d captures already announced by a committed record: %v", sourceID, len(announce), err)
			return rest, recordID, announced, nil
		}
		return queue, "", nil, err
	}
	return rest, recordID, announced, nil
}

// boundPendingArrivals keeps the newest sourceArrivalPendingLimit pending
// captures and reports how many older ones it dropped.
func boundPendingArrivals(pending []types.CaptureArrival) ([]types.CaptureArrival, int) {
	if len(pending) <= sourceArrivalPendingLimit {
		return pending, 0
	}
	dropped := len(pending) - sourceArrivalPendingLimit
	return append([]types.CaptureArrival(nil), pending[dropped:]...), dropped
}
