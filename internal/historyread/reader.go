package historyread

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historyarchive"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// HostLookup is the only host archive surface the guest reader uses: it takes
// a computer id and one opaque handle and returns the verified tape record.
// The guest independently verifies every byte and receipt again.
type HostLookup interface {
	Lookup(ctx context.Context, computerID, token string) (*historyarchive.VerifiedRecord, error)
}

// RunHistoryReader serves the run-events reader from the guest catalog and
// sealed tape. It does not read the hot store.
type RunHistoryReader struct {
	catalog *historycatalog.Catalog
	lookup  HostLookup
	cipher  *computerevent.PrivateArtifactCipher
	keys    computerevent.KeyResolver
}

func NewRunHistoryReader(catalog *historycatalog.Catalog, lookup HostLookup, cipher *computerevent.PrivateArtifactCipher, keys computerevent.KeyResolver) (*RunHistoryReader, error) {
	if catalog == nil || lookup == nil || cipher == nil || keys == nil {
		return nil, errors.New("history read: catalog, host lookup, cipher and key resolver are required")
	}
	return &RunHistoryReader{catalog: catalog, lookup: lookup, cipher: cipher, keys: keys}, nil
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
// returned as an empty page. Unavailable tape and corrupt records are visible
// refusals; forbidden authorization is refused before any lookup.
func (r *RunHistoryReader) ReadRunEvents(ctx context.Context, auth historycatalog.Authz, runID string, after int64, limit int, throughHead uint64, headDigest string) (RunHistoryPage, error) {
	if r == nil || r.catalog == nil || r.lookup == nil || r.cipher == nil || r.keys == nil {
		return RunHistoryPage{}, errors.New("history read: reader is not configured")
	}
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
		return RunHistoryPage{}, err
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

func mapHostError(err error) error {
	switch {
	case errors.Is(err, historyarchive.ErrForbidden):
		return fmt.Errorf("%w: host refused opaque handle for this computer: %v", historycatalog.ErrForbidden, err)
	case errors.Is(err, historyarchive.ErrCorrupt):
		return fmt.Errorf("%w: %v", historycatalog.ErrCorrupt, err)
	case errors.Is(err, historyarchive.ErrNotFound):
		return fmt.Errorf("%w: host index does not hold the opaque handle: %v", historycatalog.ErrUnavailable, err)
	case errors.Is(err, historyarchive.ErrUnavailable):
		return fmt.Errorf("%w: %v", historycatalog.ErrUnavailable, err)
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
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(kind) == "" {
		return nil, fmt.Errorf("%w: run id and kind are required", historycatalog.ErrForbidden)
	}
	if err := auth.Authorize(historycatalog.LogicalIdentity{Kind: RunEventsKind, Schema: RunEventsSchema, ComputerID: auth.ComputerID, OwnerID: auth.OwnerID, StreamKey: runID}); err != nil {
		return nil, err
	}
	identity := historycatalog.LogicalIdentity{Kind: RunEventsKind, Schema: RunEventsSchema, ComputerID: auth.ComputerID, OwnerID: auth.OwnerID, StreamKey: runID}
	entries, err := r.catalog.LookupRunEventsOfKind(ctx, auth, identity, kind, throughHead, headDigest)
	if err != nil {
		return nil, err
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
		return nil, err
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
		return nil, err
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
		return nil, err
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
