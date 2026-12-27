package agentcore

import (
	"context"

	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/historyread"
)

// RunHistoryReader is the archive-backed run-events reader contract. The
// runtime holds an optional dependency; when one is installed and its guest
// catalog has contiguous verified coverage through the projection head,
// GET /api/runs/{id}/events is served from sealed tape. Incomplete coverage
// falls back to the hot store for reader-first rollout; unavailable or corrupt
// archive data is a visible refusal, never an empty page.
type RunHistoryReader interface {
	ReadRunEvents(ctx context.Context, auth historycatalog.Authz, runID string, after int64, limit int, throughHead uint64, headDigest string) (historyread.RunHistoryPage, error)
}

// SetRunHistoryReader installs (or clears) the archive-backed run-events
// reader. It is a dependency seam, not a feature switch: no production
// process installs one until the guest catalog and host index exist.
func (rt *Runtime) SetRunHistoryReader(reader RunHistoryReader) {
	if rt == nil {
		return
	}
	rt.runHistoryMu.Lock()
	rt.runHistory = reader
	rt.runHistoryMu.Unlock()
}

func (rt *Runtime) runHistoryReader() RunHistoryReader {
	if rt == nil {
		return nil
	}
	rt.runHistoryMu.RLock()
	defer rt.runHistoryMu.RUnlock()
	return rt.runHistory
}
