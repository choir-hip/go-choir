package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Four-stroke learning records and at-most-once corroboration entitlements.
// Both are append-only commitment records in dedicated silent system inboxes
// (no new database): learning:<owner> and corroboration:<owner>. System
// records wake no reader (store.RecordWakesReader), and every record id is
// deterministic so a retry or replay appends nothing twice.

type LearningRecord = types.LearningRecord
type LearningForecast = types.LearningForecast
type LearningOutcome = types.LearningOutcome
type CorroborationAttempt = types.CorroborationAttempt
type EvidencePacket = types.EvidencePacket
type EvidenceCapture = types.EvidenceCapture

const learningSystemInboxPrefix = "learning:"
const corroborationSystemInboxPrefix = "corroboration:"
const learningSystemSender = "system:capture_router"
const captureRouterPolicyRev = "capture_router.v1"

// routerLearningCache folds the append-only learning records and
// corroboration attempts per (owner, computer) in memory so an event-layer
// flush reads O(new records) instead of listing all commitment history from
// SQLite on every tick. It is lazily cold-loaded once on a fresh Runtime and
// updated incrementally whenever appendLearningRecord or
// appendCorroborationAttempt commits a new record.
//
// The cache is bounded: all-time posterior counts are rolling summary
// counters (updated once per outcome, never copied per flush), while only the
// most recent records and attempts (LRU/window limits) are kept for callers
// needing recent detail. A proposed record is never cached unless the store
// actually committed it.
const (
	routerLearningRecentLimit  = 256
	routerLearningPendingLimit = 256
	routerAttemptCacheLimit    = 256
	// P0 cold-boot bound (2026-12-30): reading all-time learning:<owner> and
	// corroboration:<owner> rows from seq 0 in one query exceeded the 30s load
	// deadline on live Paper and wedged Capture Router across every flush.
	// Bounding cold load to the newest seq window in small pages keeps boot
	// O(window) while preserving 16x recent/pending history for Beta posteriors
	// and 2x the 256-item corroboration attempt cache.
	routerLearningColdWindow int64 = 4096
	routerAttemptColdWindow  int64 = 512
)

var routerLearningColdPageSize int64 = 500

type routerLearningCache struct {
	mu        sync.Mutex
	entries   map[string]*routerLearningFold
	coldLoads int
}

// routerPosteriorCounts are the rolling empirical counters behind the Capture
// Router's Beta posteriors. p0 is spontaneous natural corroboration only:
// single-origin park trials are negative until the same event gains a second
// independent natural origin without search; search-discovered origins never
// update p0.
type routerPosteriorCounts struct {
	Material int
	Quiet    int
	SearchOK int
	SearchN  int
	Dup      int
	// LeadSearchN and LeadSearchOK are the searches of events no counted
	// outlet had reported.
	LeadSearchN  int
	LeadSearchOK int
	P0Trials     int
	P0OK         int
}

type routerLearningFold struct {
	counts       routerPosteriorCounts
	pending      map[string]bool
	pendingOrder []string

	records         []LearningRecord
	recentRecordIDs []string
	recordIDs       map[string]struct{}

	attempts         []CorroborationAttempt
	recentAttemptIDs []string
	attemptIDs       map[string]struct{}

	research researchGapFold
}

func routerLearningKey(ownerID, computerID string) string {
	return strings.TrimSpace(ownerID) + "\x00" + strings.TrimSpace(computerID)
}

func newRouterLearningFold() *routerLearningFold {
	return &routerLearningFold{
		pending:    make(map[string]bool),
		recordIDs:  make(map[string]struct{}),
		attemptIDs: make(map[string]struct{}),
	}
}

func (f *routerLearningFold) addPending(subject string) {
	if subject == "" || f.pending[subject] {
		return
	}
	if len(f.pending) >= routerLearningPendingLimit {
		// Drop the oldest pending subject's pending marker; its trial remains
		// counted negative and a later natural success is simply not credited.
		for len(f.pendingOrder) > 0 {
			old := f.pendingOrder[0]
			f.pendingOrder = f.pendingOrder[1:]
			if f.pending[old] {
				delete(f.pending, old)
				break
			}
		}
	}
	f.pending[subject] = true
	f.pendingOrder = append(f.pendingOrder, subject)
	if len(f.pendingOrder) > 2*routerLearningPendingLimit {
		kept := f.pendingOrder[:0]
		for _, s := range f.pendingOrder {
			if f.pending[s] {
				kept = append(kept, s)
			}
		}
		f.pendingOrder = kept
	}
}

func (f *routerLearningFold) noteRecord(recordID string, rec LearningRecord) {
	if recordID == "" {
		recordID = learningRecordID(rec.DecisionID, rec.Stroke)
	}
	if _, seen := f.recordIDs[recordID]; seen {
		return
	}
	f.recordIDs[recordID] = struct{}{}
	f.records = append(f.records, rec)
	f.recentRecordIDs = append(f.recentRecordIDs, recordID)
	if len(f.records) > routerLearningRecentLimit {
		oldID := f.recentRecordIDs[0]
		f.records = f.records[1:]
		f.recentRecordIDs = f.recentRecordIDs[1:]
		delete(f.recordIDs, oldID)
	}
	f.applyOutcome(rec)
	f.research.note(recordID, rec)
}

func (f *routerLearningFold) noteAttempt(recordID string, attempt CorroborationAttempt) {
	if recordID == "" {
		recordID = corroborationRecordID(attempt.AttemptID, attempt.State)
	}
	if _, seen := f.attemptIDs[recordID]; seen {
		return
	}
	f.attemptIDs[recordID] = struct{}{}
	f.attempts = append(f.attempts, attempt)
	f.recentAttemptIDs = append(f.recentAttemptIDs, recordID)
	if len(f.attempts) > routerAttemptCacheLimit {
		oldID := f.recentAttemptIDs[0]
		f.attempts = f.attempts[1:]
		f.recentAttemptIDs = f.recentAttemptIDs[1:]
		delete(f.attemptIDs, oldID)
	}
}

func (f *routerLearningFold) applyOutcome(rec LearningRecord) {
	out := rec.Outcome
	if out == nil {
		return
	}
	subject := strings.TrimSpace(rec.SubjectRef)
	if subject == "" {
		subject = "decision:" + rec.DecisionID
	}
	switch rec.Action {
	case captureRoutePark:
		// A park is not a quiet coverage success (it never lowers pm/pp); a
		// parked 1-origin event is a negative trial for spontaneous natural
		// corroboration until the same event gains a second natural origin.
		if out.Success && rec.OriginRank == 1 && !out.SearchDiscovered && out.SearchDiscoveredOrigins == 0 {
			if !f.pending[subject] {
				f.counts.P0Trials++
				f.addPending(subject)
			}
		}
	case captureRouteAttachQuiet:
		if out.Success {
			f.counts.Quiet++
		}
	case captureRouteResearch, captureRouteOpen, captureRouteFeed:
		if out.Success {
			f.counts.Material++
		}
		if !out.SearchDiscovered && out.SearchDiscoveredOrigins == 0 && out.NaturalOrigins >= 2 && f.pending[subject] {
			delete(f.pending, subject)
			f.counts.P0OK++
		}
	case captureRouteSearch1Source:
		if out.SearchDiscovered || out.SearchDiscoveredOrigins > 0 || len(out.ResultCaptureIDs) > 0 {
			// Search-discovered origins never update spontaneous p0.
			if f.pending[subject] {
				delete(f.pending, subject)
			}
		}
		if rec.OriginRank == 0 {
			f.counts.LeadSearchN++
			if out.Success {
				f.counts.LeadSearchOK++
			}
			return
		}
		f.counts.SearchN++
		if out.Success && out.NewOrigins > 0 && out.SearchDiscoveredOrigins > 0 {
			f.counts.SearchOK++
		} else {
			f.counts.Dup++
		}
	}
}

// routerLearningLoadTimeout bounds the one cold read of the learning and
// corroboration inboxes; a load that fails is not cached and the router fails
// closed.
var routerLearningLoadTimeout = 30 * time.Second

type routerLearningSnapshot struct {
	counts   routerPosteriorCounts
	records  []LearningRecord
	attempts []CorroborationAttempt
	research researchGapTotals
}

// routerLearningSnapshot returns the cached posterior summary counts (scalar
// copy) plus bounded recent records and attempts.
func (rt *Runtime) routerLearningSnapshot(ctx context.Context, ownerID, computerID string) (routerLearningSnapshot, error) {
	if rt == nil || rt.store == nil {
		return routerLearningSnapshot{}, fmt.Errorf("learning records: runtime store unavailable")
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	key := routerLearningKey(ownerID, computerID)
	c := &rt.routerLearning
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	if entry == nil {
		if c.entries == nil {
			c.entries = make(map[string]*routerLearningFold)
		}
		entry = newRouterLearningFold()
		ctx, cancel := context.WithTimeout(ctx, routerLearningLoadTimeout)
		defer cancel()
		recs, err := rt.listLearningInboxWindow(ctx, ownerID, computerID, "learning", learningInbox(ownerID), routerLearningColdWindow)
		if err != nil {
			return routerLearningSnapshot{}, err
		}
		for _, rec := range recs {
			if rec.Learning != nil {
				entry.noteRecord(rec.RecordID, *rec.Learning)
			}
		}
		attemptRecs, err := rt.listLearningInboxWindow(ctx, ownerID, computerID, "corroboration", corroborationInbox(ownerID), routerAttemptColdWindow)
		if err != nil {
			return routerLearningSnapshot{}, err
		}
		for _, rec := range attemptRecs {
			if rec.Corroboration != nil {
				entry.noteAttempt(rec.RecordID, *rec.Corroboration)
			}
		}
		c.entries[key] = entry
		c.coldLoads++
	}
	return routerLearningSnapshot{
		counts:   entry.counts,
		records:  append([]LearningRecord(nil), entry.records...),
		attempts: append([]CorroborationAttempt(nil), entry.attempts...),
		research: entry.research.totals,
	}, nil
}

// routerLearningFold keeps the older inspection surface: bounded recent
// records and attempts.
func (rt *Runtime) routerLearningFold(ctx context.Context, ownerID, computerID string) ([]LearningRecord, []CorroborationAttempt, error) {
	snap, err := rt.routerLearningSnapshot(ctx, ownerID, computerID)
	if err != nil {
		return nil, nil, err
	}
	return snap.records, snap.attempts, nil
}

func (rt *Runtime) noteCachedLearningRecord(ownerID, computerID, recordID string, rec LearningRecord) {
	if rt == nil {
		return
	}
	c := &rt.routerLearning
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[routerLearningKey(ownerID, computerID)]
	if entry == nil {
		return
	}
	entry.noteRecord(recordID, rec)
}

func (rt *Runtime) noteCachedCorroborationAttempt(ownerID, computerID, recordID string, attempt CorroborationAttempt) {
	if rt == nil {
		return
	}
	c := &rt.routerLearning
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[routerLearningKey(ownerID, computerID)]
	if entry == nil {
		return
	}
	entry.noteAttempt(recordID, attempt)
}

func (rt *Runtime) resetRouterLearningCacheForTest() {
	if rt == nil {
		return
	}
	c := &rt.routerLearning
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = nil
	c.coldLoads = 0
}

func (rt *Runtime) routerLearningCacheStatsForTest() (coldLoads, records, attempts int) {
	if rt == nil {
		return 0, 0, 0
	}
	c := &rt.routerLearning
	c.mu.Lock()
	defer c.mu.Unlock()
	coldLoads = c.coldLoads
	for _, entry := range c.entries {
		records += len(entry.records)
		attempts += len(entry.attempts)
	}
	return coldLoads, records, attempts
}

func learningInbox(ownerID string) string {
	return learningSystemInboxPrefix + strings.TrimSpace(ownerID)
}
func corroborationInbox(ownerID string) string {
	return corroborationSystemInboxPrefix + strings.TrimSpace(ownerID)
}
func learningRecordID(decisionID, stroke string) string {
	return "learning:" + strings.TrimSpace(decisionID) + ":" + strings.TrimSpace(stroke)
}
func corroborationRecordID(attemptID, suffix string) string {
	return "corroboration:" + strings.TrimSpace(attemptID) + ":" + strings.TrimSpace(suffix)
}

func systemRecordRequest(ownerID, computerID string, rec types.CommitmentRecord) (types.CommitInboxRecordsRequest, error) {
	rec.SchemaID = types.CommitmentRecordSchemaV1
	if rec.Kind == "" {
		rec.Kind = types.CommitmentKindReport
	}
	if rec.Discrepancy == "" {
		rec.Discrepancy = types.DiscrepancyUnresolved
	}
	if rec.EmitterKind == "" {
		rec.EmitterKind = types.CommitmentEmitterSystem
	}
	if strings.TrimSpace(rec.Provenance.AgentID) == "" {
		rec.Provenance.AgentID = learningSystemSender
	}
	rec.ComputerID = computerID
	if strings.TrimSpace(rec.Provenance.CommittedAt) == "" {
		rec.Provenance.CommittedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if strings.TrimSpace(rec.Addressee) == "" {
		rec.Addressee = rec.Inbox
	}
	req := types.CommitInboxRecordsRequest{
		OwnerID: ownerID, ComputerID: computerID,
		CommandID: rec.RecordID, Records: []types.CommitmentRecord{rec},
	}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return types.CommitInboxRecordsRequest{}, err
	}
	req.CommandDigest = digest
	return req, nil
}

// appendLearningRecord persists one LearningRecord append-only. A repeated
// call with the same decision and stroke is idempotent; a proposed record is
// only cached when this call actually committed it.
func (rt *Runtime) appendLearningRecord(ctx context.Context, ownerID, computerID string, rec LearningRecord) error {
	if rt == nil || rt.store == nil {
		return fmt.Errorf("learning record: runtime store unavailable")
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return fmt.Errorf("learning record: owner_id and computer_id are required")
	}
	if rec.Version == 0 {
		rec.Version = types.LearningVersion
	}
	if rec.CreatedAt == "" {
		rec.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if strings.TrimSpace(rec.PolicyRev) == "" {
		rec.PolicyRev = captureRouterPolicyRev
	}
	recordID := learningRecordID(rec.DecisionID, rec.Stroke)
	if rt.routerLearningWriteFail != nil {
		if err := rt.routerLearningWriteFail(recordID); err != nil {
			return err
		}
	}
	body := rec
	record := types.CommitmentRecord{
		RecordID: recordID, Kind: types.CommitmentKindReport,
		Discrepancy: types.DiscrepancyUnresolved,
		Provenance:  types.CommitmentProvenance{AgentID: learningSystemSender, Origin: types.OriginSystem},
		EmitterKind: types.CommitmentEmitterSystem, ComputerID: computerID,
		Inbox: learningInbox(ownerID), SenderInbox: learningSystemSender, Addressee: learningInbox(ownerID),
		SubjectRefs: map[string]string{"decision_id": rec.DecisionID, "stroke": rec.Stroke, "subject_ref": rec.SubjectRef},
		Learning:    &body,
	}
	req, err := systemRecordRequest(ownerID, computerID, record)
	if err != nil {
		return err
	}
	receipt, err := rt.store.CommitInboxRecords(withKernelWriter(ctx), req)
	if err != nil {
		if strings.Contains(err.Error(), "already committed") || errors.Is(err, store.ErrLifecycleCommandConflict) {
			return nil
		}
		return fmt.Errorf("learning record %s: %w", recordID, err)
	}
	if !receipt.Replay {
		rt.noteCachedLearningRecord(ownerID, computerID, recordID, body)
	}
	return nil
}

func (rt *Runtime) listLearningInboxRecords(ctx context.Context, ownerID, computerID, kind, inbox string) ([]types.CommitmentRecord, error) {
	if rt.routerLearningListHook != nil {
		rt.routerLearningListHook(kind)
	}
	if rt.routerLearningListFail != nil {
		if err := rt.routerLearningListFail(kind); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return rt.store.ListInboxRecords(ctx, ownerID, computerID, inbox, 0, 0)
}

// listLearningInboxWindow reads at most the newest maxSeqSpan sequence numbers
// of an append-only system learning inbox in bounded routerLearningColdPageSize
// slices so cold boots never scan weeks of historical commitment records in one
// query.
func (rt *Runtime) listLearningInboxWindow(ctx context.Context, ownerID, computerID, kind, inbox string, maxSeqSpan int64) ([]types.CommitmentRecord, error) {
	if rt.routerLearningListHook != nil {
		rt.routerLearningListHook(kind)
	}
	if rt.routerLearningListFail != nil {
		if err := rt.routerLearningListFail(kind); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	head, err := rt.store.InboxHead(ctx, ownerID, computerID, inbox)
	if err != nil {
		return nil, err
	}
	if head <= 0 {
		return nil, nil
	}
	after := int64(0)
	if maxSeqSpan > 0 && head > maxSeqSpan {
		after = head - maxSeqSpan
	}
	pageSize := routerLearningColdPageSize
	if pageSize <= 0 {
		pageSize = 500
	}
	var out []types.CommitmentRecord
	for cur := after; cur < head; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		through := min(cur+pageSize, head)
		page, err := rt.store.ListInboxRecords(ctx, ownerID, computerID, inbox, cur, through)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		cur = through
	}
	return out, nil
}

// LearningRecords returns the append-only learning records in commit order.
func (rt *Runtime) LearningRecords(ctx context.Context, ownerID, computerID string) ([]LearningRecord, error) {
	if rt == nil || rt.store == nil {
		return nil, fmt.Errorf("learning records: runtime store unavailable")
	}
	recs, err := rt.listLearningInboxRecords(ctx, ownerID, computerID, "learning", learningInbox(ownerID))
	if err != nil {
		return nil, err
	}
	out := make([]LearningRecord, 0, len(recs))
	for _, rec := range recs {
		if rec.Learning != nil {
			out = append(out, *rec.Learning)
		}
	}
	return out, nil
}

func (rt *Runtime) corroborationAttemptRecord(ownerID, computerID string, attempt CorroborationAttempt, suffix string) (types.CommitmentRecord, string, error) {
	if rt == nil || rt.store == nil {
		return types.CommitmentRecord{}, "", fmt.Errorf("corroboration attempt: runtime store unavailable")
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return types.CommitmentRecord{}, "", fmt.Errorf("corroboration attempt: owner_id and computer_id are required")
	}
	if attempt.CreatedAt == "" {
		attempt.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	recordID := corroborationRecordID(attempt.AttemptID, suffix)
	body := attempt
	record := types.CommitmentRecord{
		RecordID: recordID, Kind: types.CommitmentKindReport,
		Discrepancy: types.DiscrepancyUnresolved,
		Provenance:  types.CommitmentProvenance{AgentID: learningSystemSender, Origin: types.OriginSystem},
		EmitterKind: types.CommitmentEmitterSystem, ComputerID: computerID,
		Inbox: corroborationInbox(ownerID), SenderInbox: learningSystemSender, Addressee: corroborationInbox(ownerID),
		SubjectRefs:   map[string]string{"attempt_id": attempt.AttemptID, "lineage": attempt.Lineage, "state": attempt.State},
		Corroboration: &body,
	}
	return record, recordID, nil
}

// claimCorroborationAttempt atomically records a pre-dispatch at-most-once
// claim. created is true only when this call inserted the claim; an existing
// claim (same record id or a replayed command) returns created=false, nil.
// The external host search must dispatch only when created && err == nil.
func (rt *Runtime) claimCorroborationAttempt(ctx context.Context, ownerID, computerID string, attempt CorroborationAttempt) (bool, error) {
	record, recordID, err := rt.corroborationAttemptRecord(ownerID, computerID, attempt, "claim")
	if err != nil {
		return false, err
	}
	if rt.routerLearningWriteFail != nil {
		if err := rt.routerLearningWriteFail(recordID); err != nil {
			return false, err
		}
	}
	req, err := systemRecordRequest(ownerID, computerID, record)
	if err != nil {
		return false, err
	}
	receipt, err := rt.store.CommitInboxRecords(withKernelWriter(ctx), req)
	if err != nil {
		if strings.Contains(err.Error(), "already committed") || errors.Is(err, store.ErrLifecycleCommandConflict) {
			return false, nil
		}
		return false, fmt.Errorf("corroboration claim %s: %w", recordID, err)
	}
	if receipt.Replay {
		return false, nil
	}
	rt.noteCachedCorroborationAttempt(ownerID, computerID, recordID, attempt)
	return true, nil
}

// appendCorroborationAttempt persists one durable CorroborationAttempt record
// (claim, receipt, or indeterminate mark). suffix distinguishes append-only
// phases of one attempt: "claim", "receipt", "indeterminate".
func (rt *Runtime) appendCorroborationAttempt(ctx context.Context, ownerID, computerID string, attempt CorroborationAttempt, suffix string) error {
	record, recordID, err := rt.corroborationAttemptRecord(ownerID, computerID, attempt, suffix)
	if err != nil {
		return err
	}
	if rt.routerLearningWriteFail != nil {
		if err := rt.routerLearningWriteFail(recordID); err != nil {
			return err
		}
	}
	req, err := systemRecordRequest(ownerID, computerID, record)
	if err != nil {
		return err
	}
	receipt, err := rt.store.CommitInboxRecords(withKernelWriter(ctx), req)
	if err != nil {
		if strings.Contains(err.Error(), "already committed") || errors.Is(err, store.ErrLifecycleCommandConflict) {
			return nil
		}
		return fmt.Errorf("corroboration attempt %s: %w", recordID, err)
	}
	if !receipt.Replay {
		rt.noteCachedCorroborationAttempt(ownerID, computerID, recordID, attempt)
	}
	return nil
}

// CorroborationAttempts returns the append-only corroboration attempt records
// in commit order.
func (rt *Runtime) CorroborationAttempts(ctx context.Context, ownerID, computerID string) ([]CorroborationAttempt, error) {
	if rt == nil || rt.store == nil {
		return nil, fmt.Errorf("corroboration attempts: runtime store unavailable")
	}
	recs, err := rt.listLearningInboxRecords(ctx, ownerID, computerID, "corroboration", corroborationInbox(ownerID))
	if err != nil {
		return nil, err
	}
	out := make([]CorroborationAttempt, 0, len(recs))
	for _, rec := range recs {
		if rec.Corroboration != nil {
			out = append(out, *rec.Corroboration)
		}
	}
	return out, nil
}

// learningRunCallTelemetry reads optional call telemetry already recorded on a
// run: model.served lines give the primary provider/model and summed token
// use; loop.progress lines give summed provider_call_ms. Missing lines omit the
// fields rather than inventing values.
func (rt *Runtime) learningRunCallTelemetry(ctx context.Context, ownerID, runID string) (provider, model string, inputTokens, cachedTokens, callMs int64) {
	if rt == nil || rt.store == nil || strings.TrimSpace(runID) == "" {
		return "", "", 0, 0, 0
	}
	if evs, err := rt.store.ListRunEventsOfKind(ctx, ownerID, runID, types.EventModelServed); err == nil {
		bestCalls := 0
		for _, ev := range evs {
			var rec types.ModelServedRecord
			if json.Unmarshal(ev.Payload, &rec) != nil || rec.Schema != types.ModelServedSchema {
				continue
			}
			for _, m := range rec.Models {
				inputTokens += int64(m.InputTokens)
				cachedTokens += int64(m.CachedInputTokens)
				if m.Calls > bestCalls || (m.Calls == bestCalls && provider == "") {
					bestCalls = m.Calls
					provider, model = strings.TrimSpace(m.Provider), strings.TrimSpace(m.Model)
				}
			}
		}
	}
	if evs, err := rt.store.ListEvents(ctx, runID, 1000); err == nil {
		for _, ev := range evs {
			if ev.Kind != types.EventRunProgress {
				continue
			}
			var payload map[string]json.RawMessage
			if json.Unmarshal(ev.Payload, &payload) != nil {
				continue
			}
			raw, ok := payload["provider_call_ms"]
			if !ok {
				continue
			}
			var ms int64
			if json.Unmarshal(raw, &ms) == nil && ms > 0 {
				callMs += ms
			}
		}
	}
	return provider, model, inputTokens, cachedTokens, callMs
}
