package historyread

import (
	"context"
	"errors"
	"fmt"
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
	events := make([]types.EventRecord, 0, len(page.Entries))
	for _, entry := range page.Entries {
		rec, err := r.lookup.Lookup(ctx, auth.ComputerID, entry.OpaqueHandle)
		if err != nil {
			return RunHistoryPage{}, mapHostError(err)
		}
		verified, err := VerifyRecord(ctx, r.keys, r.cipher, auth.ComputerID, entry, rec)
		if err != nil {
			return RunHistoryPage{}, err
		}
		ev := verified.Event
		if ev.RunID != runID || ev.OwnerID != identity.OwnerID {
			return RunHistoryPage{}, fmt.Errorf("%w: returned run event scope does not match run %q", historycatalog.ErrCorrupt, runID)
		}
		events = append(events, ev)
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
