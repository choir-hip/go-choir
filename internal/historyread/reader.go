package historyread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historyarchive"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// HostLookup is the only host archive surface the guest reader uses: it takes
// a computer id and one opaque handle and returns the verified tape record.
// The guest independently verifies every byte and receipt again.
type HostLookup interface {
	Lookup(ctx context.Context, computerID, token string) (*historyarchive.VerifiedRecord, error)
}

type readerLifecycle struct {
	mu       sync.RWMutex
	closed   bool
	closeErr error
}

// RunHistoryReader serves the run-events reader from the guest catalog and
// sealed tape. It does not read the hot store.
type RunHistoryReader struct {
	worker    *CatchUpWorker
	catalog   *historycatalog.Catalog
	lookup    HostLookup
	cipher    *computerevent.PrivateArtifactCipher
	keys      computerevent.KeyResolver
	lifecycle *readerLifecycle
}

// WithWorker returns a reader that also sees a refusal before the first
// catalog step can be written. Bind it before runtime publication.
func (r RunHistoryReader) WithWorker(w *CatchUpWorker) *RunHistoryReader {
	r.worker = w
	return &r
}

func NewRunHistoryReader(catalog *historycatalog.Catalog, lookup HostLookup, cipher *computerevent.PrivateArtifactCipher, keys computerevent.KeyResolver) (*RunHistoryReader, error) {
	if catalog == nil || lookup == nil || cipher == nil || keys == nil {
		return nil, errors.New("history read: catalog, host lookup, cipher and key resolver are required")
	}
	return &RunHistoryReader{catalog: catalog, lookup: lookup, cipher: cipher, keys: keys, lifecycle: &readerLifecycle{}}, nil
}

// Close quiesces any in-flight direct reads on this reader and rejects
// subsequent reads without touching the underlying catalog. Callers must invoke
// Close before closing or renaming the catalog database.
func (r *RunHistoryReader) Close(reason error) {
	if r == nil || r.lifecycle == nil {
		return
	}
	if reason == nil {
		reason = fmt.Errorf("%w: history reader closed", historycatalog.ErrUnavailable)
	}
	r.lifecycle.mu.Lock()
	r.lifecycle.closed = true
	r.lifecycle.closeErr = reason
	r.lifecycle.mu.Unlock()
}

func (r *RunHistoryReader) beginRead() (func(), error) {
	if r == nil || r.lifecycle == nil {
		return func() {}, nil
	}
	r.lifecycle.mu.RLock()
	if r.lifecycle.closed {
		err := r.lifecycle.closeErr
		r.lifecycle.mu.RUnlock()
		if err == nil {
			err = fmt.Errorf("%w: history reader closed", historycatalog.ErrUnavailable)
		}
		return nil, err
	}
	return r.lifecycle.mu.RUnlock, nil
}

// RunHistoryPage is the legacy run-events response shape. NextAfter is the
// last returned seq when another page exists, otherwise 0.
type RunHistoryPage struct {
	Events    []types.EventRecord `json:"events"`
	NextAfter int64               `json:"next_after"`
}

// ReadRunEvents returns one run's events with sequence > after ordered by
// sequence (then stream sequence, matching Store.ListEventsAfter), bounded by
// limit. Coverage through throughHead/headDigest must be verified contiguous;
// a gap, lower head or unverified catalog is refused as incomplete and never
// returned as an empty page. A catalog whose verified prefix contains a known
// unreadable projection batch step is a visible corrupt refusal instead of an
// incomplete hot fallback. Unavailable tape and corrupt records are visible
// refusals; forbidden authorization is refused before any lookup.
func (r *RunHistoryReader) ReadRunEvents(ctx context.Context, auth historycatalog.Authz, runID string, after int64, limit int, throughHead uint64, headDigest string) (RunHistoryPage, error) {
	if r == nil || r.catalog == nil || r.lookup == nil || r.cipher == nil || r.keys == nil {
		return RunHistoryPage{}, errors.New("history read: reader is not configured")
	}
	endRead, err := r.beginRead()
	if err != nil {
		return RunHistoryPage{}, err
	}
	defer endRead()
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return RunHistoryPage{}, err
		}
	}
	if strings.TrimSpace(runID) == "" {
		return RunHistoryPage{}, fmt.Errorf("%w: run id is required", historycatalog.ErrForbidden)
	}
	if limit <= 0 {
		limit = RunEventsDefaultLimit
	}
	if limit > RunEventsMaxLimit {
		limit = RunEventsMaxLimit
	}
	identity := historycatalog.LogicalIdentity{
		Kind: RunEventsKind, Schema: RunEventsSchema,
		ComputerID: auth.ComputerID, OwnerID: auth.OwnerID, StreamKey: runID,
	}
	if err := identity.Validate(); err != nil {
		return RunHistoryPage{}, fmt.Errorf("%w: %v", historycatalog.ErrForbidden, err)
	}
	page, err := r.catalog.LookupPage(ctx, auth, identity, after, limit+1, throughHead, headDigest)
	if err != nil {
		return RunHistoryPage{}, r.catalogReadError(ctx, auth.ComputerID, err)
	}
	events, err := r.verifyEntriesByHandle(ctx, auth.ComputerID, page.Entries, func(_ historycatalog.Entry, ev types.EventRecord) error {
		if ev.RunID != runID || ev.OwnerID != identity.OwnerID {
			return fmt.Errorf("%w: returned run event scope does not match run %q", historycatalog.ErrCorrupt, runID)
		}
		return nil
	})
	if err != nil {
		return RunHistoryPage{}, err
	}
	resp := RunHistoryPage{Events: events}
	if len(events) > limit {
		resp.Events = events[:limit]
		resp.NextAfter = resp.Events[limit-1].Seq
	}
	if resp.Events == nil {
		resp.Events = []types.EventRecord{}
	}
	return resp, nil
}

// catalogReadError keeps ordinary incomplete coverage (catalog behind the
// requested head, legacy coverage tables or a legacy run-memory marker) as
// ErrIncomplete so the runtime may fall back to the complete hot store, but
// turns a known unreadable projection batch in the catalog's verified prefix
// into a visible ErrCorrupt refusal. The catalog expresses an unreadable step
// as ErrIncomplete over the covered range; LastTapeStep plus a full-prefix
// TapeCoverageStatus check uses only the catalog's public read API and never
// modifies historycatalog.
func (r *RunHistoryReader) catalogReadError(ctx context.Context, computerID string, err error) error {
	if err == nil || !errors.Is(err, historycatalog.ErrIncomplete) {
		return err
	}
	if w := r.worker; w != nil && w.catalog == r.catalog && w.computerID == computerID {
		w.mu.Lock()
		refusal := w.refusal
		w.mu.Unlock()
		if refusal != nil {
			return refusal
		}
	}
	last, found, lastErr := r.catalog.LastTapeStep(ctx, computerID)
	if lastErr != nil {
		return lastErr
	}
	if !found {
		return err
	}
	prefixErr := r.catalog.TapeCoverageStatus(ctx, computerID, last.Sequence, last.EventDigest)
	if prefixErr == nil {
		return err
	}
	if errors.Is(prefixErr, historycatalog.ErrIncomplete) {
		return fmt.Errorf("%w: catalog knows verified steps through %d but its covered range contains an unreadable projection batch step: %v",
			historycatalog.ErrCorrupt, last.Sequence, prefixErr)
	}
	return prefixErr
}

func mapHostError(err error) error {
	switch {
	case errors.Is(err, historycatalog.ErrCorrupt):
		return fmt.Errorf("%w: %v", historycatalog.ErrCorrupt, err)
	case errors.Is(err, historycatalog.ErrConflict):
		return fmt.Errorf("%w: %v", historycatalog.ErrConflict, err)
	case errors.Is(err, historycatalog.ErrForbidden):
		return fmt.Errorf("%w: %v", historycatalog.ErrForbidden, err)
	case errors.Is(err, historyarchive.ErrForbidden):
		return fmt.Errorf("%w: host refused opaque handle for this computer: %v", historycatalog.ErrForbidden, err)
	case errors.Is(err, historyarchive.ErrCorrupt):
		return fmt.Errorf("%w: %v", historycatalog.ErrCorrupt, err)
	case errors.Is(err, historyarchive.ErrNotFound):
		return fmt.Errorf("%w: host index does not hold the opaque handle: %v", historycatalog.ErrUnavailable, err)
	case errors.Is(err, historyarchive.ErrUnavailable):
		return fmt.Errorf("%w: %v", historycatalog.ErrUnavailable, err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return fmt.Errorf("%w: host lookup failed: %v", historycatalog.ErrUnavailable, err)
	}
}

func (r *RunHistoryReader) verifyEntries(ctx context.Context, auth historycatalog.Authz, entries []historycatalog.Entry) ([]types.EventRecord, error) {
	return r.verifyEntriesByHandle(ctx, auth.ComputerID, entries, func(_ historycatalog.Entry, ev types.EventRecord) error {
		if ev.OwnerID != auth.OwnerID {
			return fmt.Errorf("%w: returned event scope does not match owner", historycatalog.ErrCorrupt)
		}
		return nil
	})
}

// verifyEntriesByHandle deduplicates same-opaque-handle fetches within one
// page/read: entries sharing a handle (ops of one projection batch) are
// verified against one host lookup. Groups are processed one handle at a
// time, so at most one host record is resident before it is dropped and the
// results are placed back in the original entry order. Memory is bounded by
// the page's entries and one verified record, never by distinct handles.
func (r *RunHistoryReader) verifyEntriesByHandle(ctx context.Context, computerID string, entries []historycatalog.Entry, validate func(historycatalog.Entry, types.EventRecord) error) ([]types.EventRecord, error) {
	if len(entries) == 0 {
		return []types.EventRecord{}, nil
	}
	type handleGroup struct {
		handle  string
		indexes []int
	}
	groups := make([]handleGroup, 0)
	groupByHandle := make(map[string]int)
	for i, entry := range entries {
		if idx, ok := groupByHandle[entry.OpaqueHandle]; ok {
			groups[idx].indexes = append(groups[idx].indexes, i)
			continue
		}
		groupByHandle[entry.OpaqueHandle] = len(groups)
		groups = append(groups, handleGroup{handle: entry.OpaqueHandle, indexes: []int{i}})
	}
	events := make([]types.EventRecord, len(entries))
	for _, group := range groups {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		rec, err := r.lookup.Lookup(ctx, computerID, group.handle)
		if err != nil {
			return nil, mapHostError(err)
		}
		if rec == nil {
			return nil, fmt.Errorf("%w: host returned an empty record for handle", historycatalog.ErrCorrupt)
		}
		for _, idx := range group.indexes {
			entry := entries[idx]
			verified, err := VerifyRecord(ctx, r.keys, r.cipher, computerID, entry, rec)
			if err != nil {
				return nil, err
			}
			ev := verified.Event
			if validate != nil {
				if err := validate(entry, ev); err != nil {
					return nil, err
				}
			}
			events[idx] = ev
		}
		// Drop the verified record before fetching the next handle so a page
		// with many distinct handles never holds more than one record.
		rec = nil
	}
	return events, nil
}

// ReadRunEventsOfKind returns every run event of one kind from the verified
// run stream, ordered as Store.ListRunEventsOfKind.
func (r *RunHistoryReader) ReadRunEventsOfKind(ctx context.Context, auth historycatalog.Authz, runID, kind string, throughHead uint64, headDigest string) ([]types.EventRecord, error) {
	if r == nil || r.catalog == nil || r.lookup == nil || r.cipher == nil || r.keys == nil {
		return nil, errors.New("history read: reader is not configured")
	}
	endRead, err := r.beginRead()
	if err != nil {
		return nil, err
	}
	defer endRead()
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(kind) == "" {
		return nil, fmt.Errorf("%w: run id and kind are required", historycatalog.ErrForbidden)
	}
	if err := auth.Authorize(historycatalog.LogicalIdentity{Kind: RunEventsKind, Schema: RunEventsSchema, ComputerID: auth.ComputerID, OwnerID: auth.OwnerID, StreamKey: runID}); err != nil {
		return nil, err
	}
	identity := historycatalog.LogicalIdentity{Kind: RunEventsKind, Schema: RunEventsSchema, ComputerID: auth.ComputerID, OwnerID: auth.OwnerID, StreamKey: runID}
	entries, err := r.catalog.LookupRunEventsOfKind(ctx, auth, identity, kind, throughHead, headDigest)
	if err != nil {
		return nil, r.catalogReadError(ctx, auth.ComputerID, err)
	}
	events, err := r.verifyEntries(ctx, auth, entries)
	if err != nil {
		return nil, err
	}
	for _, ev := range events {
		if ev.RunID != runID || string(ev.Kind) != kind {
			return nil, fmt.Errorf("%w: returned event scope does not match run/kind", historycatalog.ErrCorrupt)
		}
	}
	return events, nil
}

// ReadTrajectoryEvents returns a trajectory's owner events ordered oldest
// stream_seq first after the legacy newest-10,000 timestamp window, matching
// Store.ListEventsByTrajectory.
func (r *RunHistoryReader) ReadTrajectoryEvents(ctx context.Context, auth historycatalog.Authz, trajectoryID string, limit int, throughHead uint64, headDigest string) ([]types.EventRecord, error) {
	if r == nil || r.catalog == nil || r.lookup == nil || r.cipher == nil || r.keys == nil {
		return nil, errors.New("history read: reader is not configured")
	}
	endRead, err := r.beginRead()
	if err != nil {
		return nil, err
	}
	defer endRead()
	if limit <= 0 {
		limit = 500
	}
	if strings.TrimSpace(trajectoryID) == "" {
		return nil, fmt.Errorf("%w: trajectory id is required", historycatalog.ErrForbidden)
	}
	identity := historycatalog.LogicalIdentity{Kind: TrajectoryEventsKind, Schema: TrajectoryEventsSchema, ComputerID: auth.ComputerID, OwnerID: auth.OwnerID, StreamKey: trajectoryID}
	if err := auth.Authorize(identity); err != nil {
		return nil, err
	}
	entries, err := r.catalog.LookupTrajectoryWindow(ctx, auth, identity, 10000, throughHead, headDigest)
	if err != nil {
		return nil, r.catalogReadError(ctx, auth.ComputerID, err)
	}
	events, err := r.verifyEntries(ctx, auth, entries)
	if err != nil {
		return nil, err
	}
	for _, ev := range events {
		if ev.TrajectoryID != trajectoryID {
			return nil, fmt.Errorf("%w: returned event trajectory does not match", historycatalog.ErrCorrupt)
		}
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].StreamSeq != events[j].StreamSeq {
			return events[i].StreamSeq < events[j].StreamSeq
		}
		return events[i].Seq < events[j].Seq
	})
	if len(events) > limit {
		events = events[:limit]
	}
	return events, nil
}

// ReadOwnerEventsAfter returns owner events with stream_seq > after across all
// runs, ordered by stream_seq ascending, matching Store.ListEventsByOwnerAfter.
func (r *RunHistoryReader) ReadOwnerEventsAfter(ctx context.Context, auth historycatalog.Authz, ownerID string, after int64, limit int, throughHead uint64, headDigest string) ([]types.EventRecord, error) {
	if r == nil || r.catalog == nil || r.lookup == nil || r.cipher == nil || r.keys == nil {
		return nil, errors.New("history read: reader is not configured")
	}
	endRead, err := r.beginRead()
	if err != nil {
		return nil, err
	}
	defer endRead()
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" || ownerID != auth.OwnerID {
		return nil, fmt.Errorf("%w: owner does not match caller", historycatalog.ErrForbidden)
	}
	if limit <= 0 {
		limit = 200
	}
	identity := historycatalog.LogicalIdentity{Kind: OwnerEventsKind, Schema: OwnerEventsSchema, ComputerID: auth.ComputerID, OwnerID: auth.OwnerID, StreamKey: ownerID}
	if err := auth.Authorize(identity); err != nil {
		return nil, err
	}
	entries, err := r.catalog.LookupOwnerEventsAfter(ctx, auth, identity, after, limit, throughHead, headDigest)
	if err != nil {
		return nil, r.catalogReadError(ctx, auth.ComputerID, err)
	}
	events, err := r.verifyEntries(ctx, auth, entries)
	if err != nil {
		return nil, err
	}
	for _, ev := range events {
		if ev.OwnerID != ownerID || ev.StreamSeq <= after {
			return nil, fmt.Errorf("%w: returned owner event scope does not match cursor", historycatalog.ErrCorrupt)
		}
	}
	if len(events) > limit {
		events = events[:limit]
	}
	return events, nil
}

// ReadOwnerEventsNewest returns the owner's newest events ordered by timestamp
// then stream_seq descending, matching Store.ListEventsByOwner.
func (r *RunHistoryReader) ReadOwnerEventsNewest(ctx context.Context, auth historycatalog.Authz, ownerID string, limit int, throughHead uint64, headDigest string) ([]types.EventRecord, error) {
	if r == nil || r.catalog == nil || r.lookup == nil || r.cipher == nil || r.keys == nil {
		return nil, errors.New("history read: reader is not configured")
	}
	endRead, err := r.beginRead()
	if err != nil {
		return nil, err
	}
	defer endRead()
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" || ownerID != auth.OwnerID {
		return nil, fmt.Errorf("%w: owner does not match caller", historycatalog.ErrForbidden)
	}
	if limit <= 0 {
		limit = 200
	}
	identity := historycatalog.LogicalIdentity{Kind: OwnerEventsKind, Schema: OwnerEventsSchema, ComputerID: auth.ComputerID, OwnerID: auth.OwnerID, StreamKey: ownerID}
	if err := auth.Authorize(identity); err != nil {
		return nil, err
	}
	entries, err := r.catalog.LookupOwnerEventsNewest(ctx, auth, identity, limit, throughHead, headDigest)
	if err != nil {
		return nil, r.catalogReadError(ctx, auth.ComputerID, err)
	}
	events, err := r.verifyEntries(ctx, auth, entries)
	if err != nil {
		return nil, err
	}
	for _, ev := range events {
		if ev.OwnerID != ownerID {
			return nil, fmt.Errorf("%w: returned owner event scope does not match", historycatalog.ErrCorrupt)
		}
	}
	sort.Slice(events, func(i, j int) bool {
		if !events[i].Timestamp.Equal(events[j].Timestamp) {
			return events[i].Timestamp.After(events[j].Timestamp)
		}
		return events[i].StreamSeq > events[j].StreamSeq
	})
	if len(events) > limit {
		events = events[:limit]
	}
	return events, nil
}

// ReadRunMemoryEntries returns one run's verified run-memory entries ordered
// as Store.ListRunMemoryEntries, applying recorded retirements through the
// requested head. Coverage must be contiguous through throughHead/headDigest;
// unavailable or corrupt tape is a visible refusal, never an empty list.
func (r *RunHistoryReader) ReadRunMemoryEntries(ctx context.Context, auth historycatalog.Authz, ownerID, runID string, throughHead uint64, headDigest string) ([]types.RunMemoryEntry, error) {
	if r == nil || r.catalog == nil || r.lookup == nil || r.cipher == nil || r.keys == nil {
		return nil, errors.New("history read: reader is not configured")
	}
	endRead, err := r.beginRead()
	if err != nil {
		return nil, err
	}
	defer endRead()
	return r.readRunMemoryEntriesLocked(ctx, auth, ownerID, runID, throughHead, headDigest)
}

func (r *RunHistoryReader) readRunMemoryEntriesLocked(ctx context.Context, auth historycatalog.Authz, ownerID, runID string, throughHead uint64, headDigest string) ([]types.RunMemoryEntry, error) {
	ownerID, runID = strings.TrimSpace(ownerID), strings.TrimSpace(runID)
	if ownerID == "" || runID == "" || ownerID != auth.OwnerID {
		return nil, fmt.Errorf("%w: run memory run read scope", historycatalog.ErrForbidden)
	}
	records, err := r.catalog.LookupRunMemoryEntries(ctx, auth, ownerID, runID, throughHead, headDigest)
	if err != nil {
		return nil, r.catalogReadError(ctx, auth.ComputerID, err)
	}
	entries, err := r.verifyRunMemoryRecords(ctx, auth, ownerID, records)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.RunID != runID || entry.OwnerID != ownerID {
			return nil, fmt.Errorf("%w: returned run memory does not match run/owner", historycatalog.ErrCorrupt)
		}
	}
	return entries, nil
}

// ReadRunMemoryEntriesForAgent returns one agent's verified run-memory entries
// across runs (optionally filtered by kinds) ordered as
// Store.ListRunMemoryEntriesForAgent, applying recorded retirements through
// the requested head.
func (r *RunHistoryReader) ReadRunMemoryEntriesForAgent(ctx context.Context, auth historycatalog.Authz, ownerID, agentID string, kinds []string, throughHead uint64, headDigest string) ([]types.RunMemoryEntry, error) {
	if r == nil || r.catalog == nil || r.lookup == nil || r.cipher == nil || r.keys == nil {
		return nil, errors.New("history read: reader is not configured")
	}
	endRead, err := r.beginRead()
	if err != nil {
		return nil, err
	}
	defer endRead()
	ownerID, agentID = strings.TrimSpace(ownerID), strings.TrimSpace(agentID)
	if ownerID == "" || agentID == "" || ownerID != auth.OwnerID {
		return nil, fmt.Errorf("%w: run memory agent read scope", historycatalog.ErrForbidden)
	}
	records, err := r.catalog.LookupRunMemoryEntriesForAgent(ctx, auth, ownerID, agentID, kinds, throughHead, headDigest)
	if err != nil {
		return nil, r.catalogReadError(ctx, auth.ComputerID, err)
	}
	entries, err := r.verifyRunMemoryRecords(ctx, auth, ownerID, records)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.OwnerID != ownerID || entry.AgentID != agentID {
			return nil, fmt.Errorf("%w: returned run memory does not match agent/owner", historycatalog.ErrCorrupt)
		}
	}
	return entries, nil
}

// verifyRunMemoryRecords fetches each shared opaque handle at most once per
// read, decrypts and verifies the sealed projection batch, and matches every
// catalog record to its exact projection entry and content digest. Groups are
// processed one verified record at a time so memory stays bounded.
func (r *RunHistoryReader) verifyRunMemoryRecords(ctx context.Context, auth historycatalog.Authz, ownerID string, records []historycatalog.RunMemoryRecord) ([]types.RunMemoryEntry, error) {
	if len(records) == 0 {
		return []types.RunMemoryEntry{}, nil
	}
	type handleGroup struct {
		handle  string
		indexes []int
	}
	groups := make([]handleGroup, 0)
	groupIndex := map[string]int{}
	for i, record := range records {
		if j, ok := groupIndex[record.OpaqueHandle]; ok {
			groups[j].indexes = append(groups[j].indexes, i)
			continue
		}
		groupIndex[record.OpaqueHandle] = len(groups)
		groups = append(groups, handleGroup{handle: record.OpaqueHandle, indexes: []int{i}})
	}
	entries := make([]types.RunMemoryEntry, len(records))
	for _, group := range groups {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		hostRecord, err := r.lookup.Lookup(ctx, auth.ComputerID, group.handle)
		if err != nil {
			return nil, mapHostError(err)
		}
		if hostRecord == nil {
			return nil, fmt.Errorf("%w: host returned an empty record for handle", historycatalog.ErrCorrupt)
		}
		first := records[group.indexes[0]]
		verified, err := VerifyProjectionRecord(ctx, r.keys, r.cipher, auth.ComputerID, first.EventDigest, hostRecord)
		if err != nil {
			return nil, err
		}
		for _, idx := range group.indexes {
			record := records[idx]
			entry, err := runMemoryEntryFromVerified(verified, record, auth.ComputerID, ownerID)
			if err != nil {
				return nil, err
			}
			entries[idx] = entry
		}
		// Drop the decrypted batch before fetching the next opaque handle.
		verified = VerifiedProjectionRecord{}
		hostRecord = nil
	}
	return entries, nil
}

func runMemoryEntryFromVerified(verified VerifiedProjectionRecord, record historycatalog.RunMemoryRecord, computerID, ownerID string) (types.RunMemoryEntry, error) {
	loc := verified.Locator
	if loc.ComputerID != computerID || loc.TapeSeq != record.TapeSeq || loc.EventID != record.EventID ||
		loc.EventKind != record.EventKind || loc.EventDigest != record.EventDigest ||
		loc.PayloadDigest != record.PayloadDigest || loc.EventReceiptDigest != record.EventReceiptDigest ||
		loc.PayloadReceiptDigest != record.PayloadReceiptDigest || loc.PrivacyClass != record.PrivacyClass {
		return types.RunMemoryEntry{}, fmt.Errorf("%w: returned locator does not match run memory record", historycatalog.ErrCorrupt)
	}
	if record.OpIndex < 0 || record.OpIndex >= len(verified.Batch.Ops) {
		return types.RunMemoryEntry{}, fmt.Errorf("%w: run memory op ordinal is outside the projection batch", historycatalog.ErrCorrupt)
	}
	op := verified.Batch.Ops[record.OpIndex]
	var projection computerevent.RunMemoryEntryProjection
	switch strings.TrimSpace(op.Kind) {
	case computerevent.ProjectionOpRunMemoryEntry:
		if record.EntryIndex != 0 {
			return types.RunMemoryEntry{}, fmt.Errorf("%w: single run memory op entry index is invalid", historycatalog.ErrCorrupt)
		}
		if err := json.Unmarshal(op.Body, &projection); err != nil {
			return types.RunMemoryEntry{}, fmt.Errorf("%w: decode run memory entry: %v", historycatalog.ErrCorrupt, err)
		}
	case computerevent.ProjectionOpRunMemoryEntries:
		entries, err := computerevent.DecodeRunMemoryEntries(op.Body)
		if err != nil {
			return types.RunMemoryEntry{}, fmt.Errorf("%w: decode run memory entries: %v", historycatalog.ErrCorrupt, err)
		}
		if record.EntryIndex < 0 || record.EntryIndex >= len(entries.Entries) {
			return types.RunMemoryEntry{}, fmt.Errorf("%w: batched run memory entry index is invalid", historycatalog.ErrCorrupt)
		}
		projection = entries.Entries[record.EntryIndex]
	default:
		return types.RunMemoryEntry{}, fmt.Errorf("%w: catalog run memory ordinal names op kind %q", historycatalog.ErrCorrupt, op.Kind)
	}
	digest, err := runMemoryProjectionDigest(projection)
	if err != nil || digest != record.EntrySHA256 {
		return types.RunMemoryEntry{}, fmt.Errorf("%w: run memory projection digest mismatch", historycatalog.ErrCorrupt)
	}
	created, err := runMemoryCreatedAt(projection.CreatedAt)
	if err != nil || !created.Equal(record.CreatedAt) {
		return types.RunMemoryEntry{}, fmt.Errorf("%w: run memory creation time mismatch", historycatalog.ErrCorrupt)
	}
	if projection.EntryID != record.EntryID || projection.RunID != record.RunID || projection.OwnerID != record.OwnerID ||
		projection.AgentID != record.AgentID || projection.Kind != record.Kind || projection.Seq != record.Seq {
		return types.RunMemoryEntry{}, fmt.Errorf("%w: run memory projection identity mismatch", historycatalog.ErrCorrupt)
	}
	if record.OwnerID != ownerID {
		return types.RunMemoryEntry{}, fmt.Errorf("%w: run memory owner does not match reader scope", historycatalog.ErrCorrupt)
	}
	entry := types.RunMemoryEntry{
		EntryID: projection.EntryID, RunID: projection.RunID, OwnerID: projection.OwnerID,
		AgentID: projection.AgentID, ParentEntryID: projection.ParentEntryID, Seq: projection.Seq,
		Kind: types.RunMemoryEntryKind(projection.Kind), Role: projection.Role,
		Summary: projection.Summary, FirstKeptEntryID: projection.FirstKeptEntryID,
		TokensBefore: projection.TokensBefore, Reason: projection.Reason, Model: projection.Model,
		CreatedAt: created,
	}
	if projection.MessageJSON != "" {
		entry.Message = json.RawMessage(projection.MessageJSON)
	}
	if projection.DetailsJSON != "" && projection.DetailsJSON != "{}" {
		if err := json.Unmarshal([]byte(projection.DetailsJSON), &entry.Details); err != nil {
			return types.RunMemoryEntry{}, fmt.Errorf("%w: decode run memory details: %v", historycatalog.ErrCorrupt, err)
		}
	}
	if entry.Details == nil {
		entry.Details = map[string]any{}
	}
	return entry, nil
}

// ReadLatestActorRunMemoryEntries is the verified archive implementation of
// Store.LatestActorRunMemoryEntries: it selects the newest completed or
// passivated run of the computer-scoped agent from the verified run-record
// stream, takes the first candidate that holds a message or compaction entry
// through the verified run-memory reader, and applies recorded retirements
// through the exact requested head. The candidate copies, state filter and
// total order are the store's own shared rules. Incomplete coverage is
// ErrIncomplete so the runtime may fall back to the complete hot store;
// unavailable or corrupt data is a visible refusal. No source is
// store.ErrNotFound, matching the hot reader.
func (r *RunHistoryReader) ReadLatestActorRunMemoryEntries(ctx context.Context, auth historycatalog.Authz, ownerID, computerID, agentID, excludeRunID string, throughHead uint64, headDigest string) (string, []types.RunMemoryEntry, error) {
	if r == nil || r.catalog == nil || r.lookup == nil || r.cipher == nil || r.keys == nil {
		return "", nil, errors.New("history read: reader is not configured")
	}
	endRead, err := r.beginRead()
	if err != nil {
		return "", nil, err
	}
	defer endRead()
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	agentID, excludeRunID = strings.TrimSpace(agentID), strings.TrimSpace(excludeRunID)
	if auth.Capability != historycatalog.CapabilityRead || auth.OwnerID != ownerID || auth.ComputerID != computerID ||
		ownerID == "" || computerID == "" || agentID == "" {
		return "", nil, fmt.Errorf("%w: run record carry read scope", historycatalog.ErrForbidden)
	}
	records, err := r.catalog.LookupRunRecords(ctx, auth, ownerID, agentID, throughHead, headDigest)
	if err != nil {
		return "", nil, r.catalogReadError(ctx, computerID, err)
	}
	latest, err := r.verifyRunRecords(ctx, auth.ComputerID, ownerID, agentID, records)
	if err != nil {
		return "", nil, err
	}
	best := map[string]types.RunRecord{}
	for _, rec := range latest {
		if rec.RunID == "" || rec.OwnerID != ownerID || rec.ComputerID != computerID || rec.RunID == excludeRunID {
			continue
		}
		prev, have := best[rec.RunID]
		best[rec.RunID] = store.ResolveRunCopies(prev, have, rec)
	}
	candidates := make([]types.RunRecord, 0, len(best))
	for _, rec := range best {
		if store.CarrySourceState(rec.State) {
			candidates = append(candidates, rec)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return store.CarryRunBefore(store.RunCarryFinishedAt(candidates[i]), candidates[i].RunID,
			store.RunCarryFinishedAt(candidates[j]), candidates[j].RunID)
	})
	for _, candidate := range candidates {
		entries, err := r.readRunMemoryEntriesLocked(ctx, auth, ownerID, candidate.RunID, throughHead, headDigest)
		if err != nil {
			return "", nil, err
		}
		if store.RunMemoryHasCarryBody(entries) {
			return candidate.RunID, entries, nil
		}
	}
	return "", nil, store.ErrNotFound
}

// verifyRunRecords verifies every run-record catalog row against its sealed
// tape record and returns the latest decoded live record per canonical id.
// A tombstone or an undecodable latest body removes that canonical id from
// the active set (matching the hot store's skip of tombstone/undecodable
// rows) instead of falling through to an older version. Same-batch ops share
// one host lookup and one decrypted batch at a time.
func (r *RunHistoryReader) verifyRunRecords(ctx context.Context, computerID, ownerID, agentID string, records []historycatalog.RunRecord) ([]types.RunRecord, error) {
	if len(records) == 0 {
		return nil, nil
	}
	latest := map[string]*types.RunRecord{}
	var currentHandle string
	var verified VerifiedProjectionRecord
	haveVerified := false
	for _, record := range records {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if record.OwnerID != ownerID || record.MetadataAgentID != agentID {
			return nil, fmt.Errorf("%w: run record catalog scope mismatch", historycatalog.ErrCorrupt)
		}
		if !haveVerified || record.OpaqueHandle != currentHandle {
			hostRecord, err := r.lookup.Lookup(ctx, computerID, record.OpaqueHandle)
			if err != nil {
				return nil, mapHostError(err)
			}
			if hostRecord == nil {
				return nil, fmt.Errorf("%w: host returned an empty record for handle", historycatalog.ErrCorrupt)
			}
			loc := hostRecord.Locator
			if loc.ComputerID != computerID || loc.TapeSeq != record.TapeSeq ||
				(loc.OpIndex != record.OpIndex && loc.OpIndex != 0) ||
				loc.EventID != record.EventID || loc.EventKind != record.EventKind ||
				loc.EventDigest != record.EventDigest || loc.PayloadDigest != record.PayloadDigest ||
				loc.EventReceiptDigest != record.EventReceiptDigest || loc.PayloadReceiptDigest != record.PayloadReceiptDigest ||
				loc.PrivacyClass != record.PrivacyClass {
				return nil, fmt.Errorf("%w: returned locator does not match run record", historycatalog.ErrCorrupt)
			}
			verified, err = VerifyProjectionRecord(ctx, r.keys, r.cipher, computerID, record.EventDigest, hostRecord)
			if err != nil {
				return nil, err
			}
			currentHandle = record.OpaqueHandle
			haveVerified = true
		} else {
			loc := verified.Locator
			if record.TapeSeq != loc.TapeSeq || record.EventID != loc.EventID || record.EventKind != loc.EventKind ||
				record.EventDigest != loc.EventDigest || record.PayloadDigest != loc.PayloadDigest ||
				record.EventReceiptDigest != loc.EventReceiptDigest || record.PayloadReceiptDigest != loc.PayloadReceiptDigest ||
				record.PrivacyClass != loc.PrivacyClass {
				return nil, fmt.Errorf("%w: catalog run record does not match batch event", historycatalog.ErrCorrupt)
			}
		}
		if record.OpIndex < 0 || record.OpIndex >= len(verified.Batch.Ops) {
			return nil, fmt.Errorf("%w: run record op ordinal is outside the projection batch", historycatalog.ErrCorrupt)
		}
		op := verified.Batch.Ops[record.OpIndex]
		if strings.TrimSpace(op.Kind) != computerevent.ProjectionOpObject {
			return nil, fmt.Errorf("%w: run record ordinal names op kind %q", historycatalog.ErrCorrupt, op.Kind)
		}
		var obj objectgraph.Object
		if err := json.Unmarshal(op.Body, &obj); err != nil {
			return nil, fmt.Errorf("%w: decode run object: %v", historycatalog.ErrCorrupt, err)
		}
		if obj.CanonicalID != record.CanonicalID || string(obj.ObjectKind) != choirRunObjectKind ||
			strings.TrimSpace(obj.OwnerID) != record.OwnerID {
			return nil, fmt.Errorf("%w: run object identity does not match catalog record", historycatalog.ErrCorrupt)
		}
		if shaHex(obj.Body) != record.ContentSHA256 {
			return nil, fmt.Errorf("%w: run object body digest does not match catalog record", historycatalog.ErrCorrupt)
		}
		updated := obj.UpdatedAt.UTC()
		if updated.IsZero() {
			updated = obj.CreatedAt.UTC()
		}
		if !updated.Equal(record.ObjectUpdatedAt) || obj.Tombstone != record.Tombstone {
			return nil, fmt.Errorf("%w: run object update metadata does not match catalog record", historycatalog.ErrCorrupt)
		}
		var metadata map[string]any
		if err := json.Unmarshal(obj.Metadata, &metadata); err != nil {
			return nil, fmt.Errorf("%w: decode run object metadata: %v", historycatalog.ErrCorrupt, err)
		}
		actualAgent, _ := metadata["agent_id"].(string)
		if strings.TrimSpace(actualAgent) != record.MetadataAgentID {
			return nil, fmt.Errorf("%w: run object metadata agent does not match catalog stream", historycatalog.ErrCorrupt)
		}
		if obj.Tombstone {
			latest[record.CanonicalID] = nil
			continue
		}
		var rec types.RunRecord
		if err := json.Unmarshal(obj.Body, &rec); err != nil || rec.RunID == "" {
			// The hot carry reader skips a row that does not decode; a latest
			// invalid version also must not fall back to an older version.
			latest[record.CanonicalID] = nil
			continue
		}
		if record.RunID != "" && rec.RunID != record.RunID {
			return nil, fmt.Errorf("%w: run object body id does not match catalog record", historycatalog.ErrCorrupt)
		}
		cp := rec
		latest[record.CanonicalID] = &cp
	}
	out := make([]types.RunRecord, 0, len(latest))
	for _, rec := range latest {
		if rec != nil {
			out = append(out, *rec)
		}
	}
	return out, nil
}
