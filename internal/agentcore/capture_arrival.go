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
// routes: every live arrival record naming captures that has not already been
// routed or given a legacy task. Held records, grown event records and
// official_single_outlet records all route to the Capture Desk now: the
// Capture Router opens/feeds Texture on corroborated events and runs the one
// crash-safe host corroboration search for promising single-origin events, so
// no legacy management_task intake is minted and no arrival is blocked on
// intake labels.
func captureDeskRoutes(rec types.CommitmentRecord) bool {
	c := rec.Captures
	if c == nil || len(c.Items) == 0 || c.RoutedTo != "" || len(c.StartedTasks) > 0 {
		return false
	}
	return true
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

// captureRoutePendingRecords builds the durable Capture Router pending-route
// records for each capture arrival record in records that is stamped routed to
// the Capture Desk. They commit in the arrival's own atomic batch so a crash
// after acceptance and before the live event-layer flush or routing cannot
// leave a capture with no consumer; the periodic background router sweep
// drains them to a terminal disposition (capture_router_recovery.go).
func captureRoutePendingRecords(ownerID, computerID string, records []types.CommitmentRecord) []types.CommitmentRecord {
	var out []types.CommitmentRecord
	inbox := captureRouterInbox(ownerID)
	for _, rec := range records {
		c := rec.Captures
		if c == nil || len(c.Items) == 0 || c.RoutedTo != types.CaptureRoutedCaptureDesk || len(c.StartedTasks) > 0 {
			continue
		}
		body := &types.CaptureRoutePending{
			ArrivalRecordID: rec.RecordID,
			SourceID:        strings.TrimSpace(c.SourceID),
			Items:           append([]types.CaptureArrival(nil), c.Items...),
		}
		out = append(out, types.CommitmentRecord{
			SchemaID:    types.CommitmentRecordSchemaV1,
			RecordID:    captureRoutePendingRecordID(rec.RecordID),
			Kind:        types.CommitmentKindReport,
			Discrepancy: types.DiscrepancyUnresolved,
			Provenance:  types.CommitmentProvenance{AgentID: learningSystemSender, Origin: types.OriginSystem},
			EmitterKind: types.CommitmentEmitterSystem, ComputerID: computerID,
			Inbox: inbox, SenderInbox: learningSystemSender, Addressee: inbox,
			SubjectRefs:  map[string]string{"arrival_record_id": rec.RecordID, "source_id": body.SourceID},
			CaptureRoute: body,
		})
	}
	return out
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
	// Slice 3 cutover: live arrivals are stamped routed_to capture_desk and
	// mint no legacy management_task intake. The Capture Router
	// (capture_router.go) is now the live consumer: it opens/feeds Texture on
	// corroborated events and runs the at-most-once host corroboration search
	// for promising single-origin events. Routing never waits on intake labels.
	stamped, err := stampCaptureDeskRouted(req)
	if err != nil {
		log.Printf("capture arrival %s: stamp capture desk route: %v", req.CommandID, err)
	} else {
		req = stamped
	}
	// The routed arrival and its durable pending-route item commit together.
	// A crash after this commit but before the event-layer flush or router
	// wrote a terminal disposition leaves the pending item for the periodic
	// background router sweep (never synchronous in Start, Law L6).
	if pending := captureRoutePendingRecords(req.OwnerID, req.ComputerID, req.Records); len(pending) > 0 {
		records := append(append([]types.CommitmentRecord(nil), req.Records...), pending...)
		req.Records = records
		digest, derr := store.ComputeCommitInboxRecordsDigest(req)
		if derr != nil {
			return fmt.Errorf("capture arrival %s: digest pending route: %w", req.CommandID, derr)
		}
		req.CommandDigest = digest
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
