package historyread

import (
	"context"
	"errors"
	"fmt"

	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// RefusingHistoryReader is installed when the guest history catalog exists
// but cannot be opened safely at startup (for example because it was damaged
// or mutated outside the verified writer). Only incomplete coverage may fall
// back to the complete hot store; a damaged archive is a visible refusal for
// every archive-backed read while canonical guest writes stay available.
type RefusingHistoryReader struct {
	err error
}

func NewRefusingHistoryReader(err error) *RefusingHistoryReader {
	if err == nil {
		err = errors.New("history archive unavailable")
	}
	return &RefusingHistoryReader{err: fmt.Errorf("%w: historical archive refused at startup: %v", historycatalog.ErrCorrupt, err)}
}

func (r *RefusingHistoryReader) Error() error {
	if r == nil || r.err == nil {
		return historycatalog.ErrCorrupt
	}
	return r.err
}

func (r *RefusingHistoryReader) ReadRunEvents(context.Context, historycatalog.Authz, string, int64, int, uint64, string) (RunHistoryPage, error) {
	return RunHistoryPage{}, r.Error()
}

func (r *RefusingHistoryReader) ReadRunEventsOfKind(context.Context, historycatalog.Authz, string, string, uint64, string) ([]types.EventRecord, error) {
	return nil, r.Error()
}

func (r *RefusingHistoryReader) ReadTrajectoryEvents(context.Context, historycatalog.Authz, string, int, uint64, string) ([]types.EventRecord, error) {
	return nil, r.Error()
}

func (r *RefusingHistoryReader) ReadOwnerEventsAfter(context.Context, historycatalog.Authz, string, int64, int, uint64, string) ([]types.EventRecord, error) {
	return nil, r.Error()
}

func (r *RefusingHistoryReader) ReadOwnerEventsNewest(context.Context, historycatalog.Authz, string, int, uint64, string) ([]types.EventRecord, error) {
	return nil, r.Error()
}

func (r *RefusingHistoryReader) ReadRunMemoryEntries(context.Context, historycatalog.Authz, string, string, uint64, string) ([]types.RunMemoryEntry, error) {
	return nil, r.Error()
}

func (r *RefusingHistoryReader) ReadRunMemoryEntriesForAgent(context.Context, historycatalog.Authz, string, string, []string, uint64, string) ([]types.RunMemoryEntry, error) {
	return nil, r.Error()
}

func (r *RefusingHistoryReader) ReadLatestActorRunMemoryEntries(context.Context, historycatalog.Authz, string, string, string, string, uint64, string) (string, []types.RunMemoryEntry, error) {
	return "", nil, r.Error()
}
