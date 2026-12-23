package agentcore

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Paper throughput funnel telemetry (Converged 1a Slice #2). Pure atomic
// counters since boot, zero DB writes and zero hot-path locks, so every live
// capture/event/search/Texture/publish stage can be counted cheaply. One
// concise "paper funnel:" line is logged periodically when any counter has
// moved, and the same snapshot is available through PaperFunnelTelemetryStats.
// paperFunnelLogInterval is the wait between periodic funnel lines; a var so
// tests can shorten it.
var paperFunnelLogInterval = 15 * time.Minute

type paperFunnelCounters struct {
	captures             atomic.Int64
	eventsRouted         atomic.Int64
	corroborationStarted atomic.Int64
	corroborationFound   atomic.Int64
	twoOutletReady       atomic.Int64
	textureStarted       atomic.Int64
	distinctPublished    atomic.Int64

	// publishedMu guards publishedDocs, the set of story docIDs already
	// counted in distinctPublished so later version updates of the same story
	// do not inflate the distinct count.
	publishedMu   sync.Mutex
	publishedDocs map[string]struct{}
	// logMu serializes the periodic funnel line and guards lastLogged, the
	// snapshot of the previous logged line.
	logMu      sync.Mutex
	lastLogged PaperFunnelStats
}

// recordPublished counts a story docID once per boot; a later version of the
// same story does not inflate distinct_published.
func (c *paperFunnelCounters) recordPublished(docID string) {
	docID = strings.TrimSpace(docID)
	c.publishedMu.Lock()
	defer c.publishedMu.Unlock()
	if c.publishedDocs == nil {
		c.publishedDocs = map[string]struct{}{}
	}
	if _, seen := c.publishedDocs[docID]; seen {
		return
	}
	c.publishedDocs[docID] = struct{}{}
	c.distinctPublished.Add(1)
}

// PaperFunnelStats is the Paper throughput funnel since boot:
//
//	captures -> events_routed -> two_outlet_ready -> texture_started -> distinct_published
//	captures -> corroboration_started -> corroboration_found
type PaperFunnelStats struct {
	Captures             int64 `json:"captures"`
	EventsRouted         int64 `json:"events_routed"`
	TwoOutletReady       int64 `json:"two_outlet_ready"`
	CorroborationStarted int64 `json:"corroboration_started"`
	CorroborationFound   int64 `json:"corroboration_found"`
	TextureStarted       int64 `json:"texture_started"`
	DistinctPublished    int64 `json:"distinct_published"`
}

// PaperFunnelTelemetryStats returns the current funnel snapshot. Atomics only:
// safe on any hot path and under concurrent use.
func (rt *Runtime) PaperFunnelTelemetryStats() PaperFunnelStats {
	if rt == nil {
		return PaperFunnelStats{}
	}
	return rt.paperFunnel.snapshot()
}

func (c *paperFunnelCounters) snapshot() PaperFunnelStats {
	return PaperFunnelStats{
		Captures:             c.captures.Load(),
		EventsRouted:         c.eventsRouted.Load(),
		TwoOutletReady:       c.twoOutletReady.Load(),
		CorroborationStarted: c.corroborationStarted.Load(),
		CorroborationFound:   c.corroborationFound.Load(),
		TextureStarted:       c.textureStarted.Load(),
		DistinctPublished:    c.distinctPublished.Load(),
	}
}

func (s PaperFunnelStats) active() bool {
	return s.Captures > 0 || s.EventsRouted > 0 || s.TwoOutletReady > 0 ||
		s.CorroborationStarted > 0 || s.CorroborationFound > 0 ||
		s.TextureStarted > 0 || s.DistinctPublished > 0
}

func formatPaperFunnelLine(s PaperFunnelStats) string {
	return fmt.Sprintf("paper funnel: captures=%d events_routed=%d corroboration_started=%d corroboration_found=%d two_outlet_ready=%d texture_started=%d distinct_published=%d",
		s.Captures, s.EventsRouted, s.CorroborationStarted, s.CorroborationFound,
		s.TwoOutletReady, s.TextureStarted, s.DistinctPublished)
}

// logPaperFunnel logs one funnel summary line only when at least one counter
// changed since the last logged snapshot; an idle or unchanged computer stays
// quiet.
func (rt *Runtime) logPaperFunnel() {
	if rt == nil {
		return
	}
	c := &rt.paperFunnel
	stats := c.snapshot()
	c.logMu.Lock()
	defer c.logMu.Unlock()
	if !stats.active() || stats == c.lastLogged {
		return
	}
	c.lastLogged = stats
	log.Print(formatPaperFunnelLine(stats))
}

// startPaperFunnelLogger starts the one periodic Paper funnel log loop. Like
// other background sweeps it never runs synchronously in Start and is joined
// by Runtime.Stop's wait group.
func (rt *Runtime) startPaperFunnelLogger(ctx context.Context) {
	if rt == nil {
		return
	}
	rt.paperFunnelLogMu.Lock()
	if rt.paperFunnelStop != nil {
		rt.paperFunnelLogMu.Unlock()
		return
	}
	stop := make(chan struct{})
	rt.paperFunnelStop = stop
	interval := paperFunnelLogInterval
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	rt.paperFunnelLogMu.Unlock()

	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		timer := time.NewTimer(interval)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-timer.C:
				rt.logPaperFunnel()
				timer.Reset(interval)
			}
		}
	}()
}

func (rt *Runtime) stopPaperFunnelLogger() {
	if rt == nil {
		return
	}
	rt.paperFunnelLogMu.Lock()
	stop := rt.paperFunnelStop
	rt.paperFunnelStop = nil
	rt.paperFunnelLogMu.Unlock()
	if stop != nil {
		close(stop)
	}
}
