package store

// The telemetry retirement job: once a day the guest appends the retire ops
// (object_retire.go) that take aged, unread choir.event lines out of the
// working store (docs/design/object-graph-redesign-2026-10-30.md sections
// 11.3 and 11.6). It appends through the bound projection tape like every
// other guest-originated projection batch, so the retirement is a tape event
// and replay agrees on what was dropped. It never writes SQL around the tape.
//
// Space: a delete frees pages inside the file and does not shrink it. On a
// compacted file (auto_vacuum=INCREMENTAL) the wake returns them with bounded
// PRAGMA incremental_vacuum calls: at the start of every wake (so pages a
// previous interrupted wake freed are reclaimed right away), after a
// telemetry-retirement error once it committed ops, between run-memory
// passes and every few run-memory ops, and at the end after partition GC. The
// job still does not VACUUM; compaction is its own act (compact.go).

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/types"
)

var (
	// telemetryRetireFirstDelay is the wait after boot before the first run.
	telemetryRetireFirstDelay = 10 * time.Minute
	// telemetryRetireInterval is the gap between runs.
	telemetryRetireInterval = 24 * time.Hour
	// telemetryRetireChunkPause lets the desks' appends through between
	// chunks.
	telemetryRetireChunkPause = 250 * time.Millisecond
	// telemetryRetireRest is the least rest after an op, as a multiple of
	// the op's own time.
	telemetryRetireRest = 4.0
	// telemetryRetireMaxSlices bounds the ops one group appends in one run
	// (one per hour slice that has a row); the next run continues.
	telemetryRetireMaxSlices = 2000
	// telemetryRetireEmptyPause is the rest after a slice probe that found
	// matching rows but none to retire (all cited). Empty gaps between rows
	// are jumped in one indexed MIN lookup, never per hour.
	telemetryRetireEmptyPause = 10 * time.Millisecond
	// telemetryRetireMaxRows is the rows one op deletes, about: the emitter cuts
	// a slice at the updated_at of the row this many past its start, so a retry
	// storm's hour is many ops, not one transaction on the one writer. Rows
	// with the very same updated_at as the cut stay for the next op, and a slice
	// whose first rows share one timestamp is not cut (a degenerate case). The
	// slice is recorded on the op, so replay deletes the same rows.
	telemetryRetireMaxRows = 5000
	// telemetryRetireSlice is the slice one op covers.
	telemetryRetireSlice = time.Hour
	// telemetryRetireTraceWindow is how long the trace kinds stay (the
	// owner's default, section 11.6).
	telemetryRetireTraceWindow = 14 * 24 * time.Hour
	// telemetryRetireToolResultWindow is how long tool.result lines stay.
	telemetryRetireToolResultWindow = 7 * 24 * time.Hour
)

// telemetryRetireGroup is one retirement the job runs: the kinds, the phase
// filter, and how long the lines stay (0 retires every existing one).
type telemetryRetireGroup struct {
	name  string
	kinds []types.EventKind
	phase string
	// keepCited is the op's keep_cited: the rows it keeps past the window.
	keepCited string
	window    func() time.Duration
}

func retireNow() time.Duration   { return 0 }
func retireTrace() time.Duration { return telemetryRetireTraceWindow }
func retireToolResult() time.Duration {
	return telemetryRetireToolResultWindow
}

// telemetryRetireGroups is the retirement policy (section 11.6).
//
// tool.result goes after 7 days (L1 step 2), except the results a stored run
// acceptance cites as evidence: each cited event has a served read the record
// names (owner, 2026-10-31). Its readers are the run
// acceptance synthesis (agentcore/run_acceptance.go, an on-demand POST over the
// newest 3000 events of a trajectory, run after a deploy proof), the
// search-provider summary built inside it (trace_helpers.go) and the Texture
// workflow verifier (textureowner/texture_workflow_verifier.go, at the end of
// a run); all three read a run's results in the session that proves it, and a
// stored acceptance record is not recomputed. A week is far past that. The
// row stays on the sealed tape in the batch that recorded it.
//
// K7 R1 (2026-12-08) added no group. loop.delta, loop.retry and the two
// loop.compaction lines were audited and are deferred: loop.delta is counted in
// a re-warmed run's compaction summary (run_memory.go:1317) with no age bound;
// an acceptance cites loop.compaction.completed and is re-synthesised from the
// trajectory's events; a re-warmed passivated run's summary reads retry and
// compaction lines. The decision for every event kind is types.RetentionOf and
// computerevent.ObjectRetirableEventKinds; tests fail when this list and those
// differ; the audit is docs/design/retention-as-tape-operations-2026-12-08.md.
// Every window here is a recorded slice on the op, never the clock at replay.
//
// Kept on purpose, not listed:
//   - the run lifecycle, Texture revisions, judgments and channel lines:
//     product reads.
//
// loop.progress is split by phase, as the cost page needs: /api/costs reads
// the newest events by owner (at most 10,000) and extracts the "tool_loop",
// "jev_judgment" and "execution" lines, all phased. A phaseless progress line
// has no reader, so it goes at once; a phased one stays 14 days, far longer
// than the cost page's newest-10,000 window reaches.
var telemetryRetireGroups = []telemetryRetireGroup{
	{name: "unread kinds", kinds: []types.EventKind{types.EventToolInvoked, types.EventTextureAgentRevisionProgress}, window: retireNow},
	{name: "phaseless loop.progress", kinds: []types.EventKind{types.EventRunProgress}, phase: computerevent.ObjectRetirePhaseNone, window: retireNow},
	{name: "trace kinds", kinds: []types.EventKind{types.EventDeskCell, types.EventDeskEgress}, window: retireTrace},
	{name: "tool results", kinds: []types.EventKind{types.EventToolResult}, keepCited: computerevent.ObjectRetireKeepRunAcceptance, window: retireToolResult},
	{name: "phased loop.progress", kinds: []types.EventKind{types.EventRunProgress}, phase: computerevent.ObjectRetirePhaseSome, window: retireTrace},
}

func (g telemetryRetireGroup) projection(from, before time.Time) computerevent.ObjectRetireProjection {
	kinds := make([]string, len(g.kinds))
	for i, k := range g.kinds {
		kinds[i] = string(k)
	}
	return computerevent.ObjectRetireProjection{
		ObjectKind:    computerevent.ObjectRetireKindEvent,
		EventKinds:    kinds,
		UpdatedFrom:   from.UTC().Format(time.RFC3339Nano),
		UpdatedBefore: before.UTC().Format(time.RFC3339Nano),
		Phase:         g.phase,
		KeepCited:     g.keepCited,
		Reason:        "telemetry retirement: " + g.name,
	}
}

// retireProbeHook, set only by tests, observes each slice probe: unfiltered
// is the cheap header-only check that runs before the keep_cited exclusion
// query. Production leaves it nil.
var retireProbeHook func(p computerevent.ObjectRetireProjection, unfiltered bool)

// retireCleared is, per group, the time below which this process has retired
// every matching line: a later run starts an hour before it, not at the
// oldest row, which a kept kind (tool.result) holds back forever. A restart
// forgets it and the first run starts from the oldest row again.
var retireCleared sync.Map // group name -> time.Time

// RetireTelemetry runs the retirement once. For each group it finds the
// oldest candidate row (read pool, outside any write transaction), then
// appends one retire op per hour slice from that hour up to the group's
// cutoff, skipping a slice with no matching row. It returns the ops
// appended. A store with no bound projection tape retires nothing (the test
// seam keeps no tape, and a delete outside the tape would break replay).
func (s *Store) RetireTelemetry(ctx context.Context, now time.Time) (int, error) {
	if s == nil || s.projectionTape == nil {
		return 0, nil
	}
	// The ids the run acceptances cite are read once for the run: every probe
	// and apply below binds the snapshot, where each statement used to run its
	// own json_each over every acceptance body (about 14.5 GB read per run on
	// the paper). A temp table would not do: the probes run on the read pool
	// and the applies on the batch transaction, different connections. An
	// acceptance recorded mid-run is seen by the next run; the rows in
	// question are past their window, its evidence is recent.
	if telemetryRetireKeepsCited() {
		// The fingerprint first: an acceptance recorded between it and the ids
		// read makes the apply's fingerprint differ, which reads them afresh.
		fp, err := retireCitedFingerprint(ctx, s.retireReader())
		if err != nil {
			return 0, fmt.Errorf("telemetry retirement: fingerprint the acceptances: %w", err)
		}
		cited, err := citedEventIDsJSON(ctx, s.retireReader())
		if err != nil {
			return 0, fmt.Errorf("telemetry retirement: read the cited events: %w", err)
		}
		s.retireCitedFP.Store(&fp)
		s.retireCited.Store(cited)
		defer func() { s.retireCited.Store(nil); s.retireCitedFP.Store(nil) }()
	}
	appended := 0
	capped := map[string]bool{}
	for _, g := range telemetryRetireGroups {
		cutoff := now.Add(-g.window()).UTC()
		var start time.Time
		if v, ok := retireCleared.Load(s.retireClearedKey(g)); ok {
			start = v.(time.Time).Add(-time.Hour)
		} else {
			oldest, err := s.retireOldest(ctx, cutoff)
			if err != nil {
				return appended, err
			}
			start = oldest
		}
		if start.IsZero() || !start.Before(cutoff) {
			continue
		}
		t := start.Truncate(telemetryRetireSlice)
		ops := 0
		for t.Before(cutoff) && ops < telemetryRetireMaxSlices {
			if err := ctx.Err(); err != nil {
				return appended, err
			}
			// Jump directly to the next row matching this group's kinds and
			// phase rather than probing every empty hour slice one by one.
			next, err := s.retireNextSliceStart(ctx, g, t, cutoff)
			if err != nil {
				return appended, err
			}
			if next.IsZero() {
				t = cutoff
				break
			}
			if aligned := next.Truncate(telemetryRetireSlice); aligned.After(t) {
				t = aligned
			}
			end := t.Add(telemetryRetireSlice)
			if end.After(cutoff) {
				end = cutoff
			}
			p := g.projection(t, end)
			found, err := s.retireMatchExists(ctx, p)
			if err != nil {
				return appended, err
			}
			if found {
				cut, err := s.retireRowBound(ctx, p, t, end)
				if err != nil {
					return appended, err
				}
				end = cut
				p = g.projection(t, end)
				body, err := json.Marshal(p)
				if err != nil {
					return appended, err
				}
				opStart := time.Now()
				if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpObjectRetire, Body: body}}); err != nil {
					return appended, err
				}
				appended++
				ops++
				// Rest at least telemetryRetireRest times the op's own time, so
				// the job holds the one writer at most about a fifth of the time
				// whatever the disk (the paper's store stalled at 97% under the
				// index catch-up, 2026-10-31).
				rest := max(telemetryRetireChunkPause, time.Duration(telemetryRetireRest*float64(time.Since(opStart))))
				select {
				case <-ctx.Done():
					return appended, ctx.Err()
				case <-time.After(rest):
				}
				t = end
				continue
			}
			// The slice has matching rows (next found one) but none to
			// retire: every row is kept/cited or changed under us. Advance the
			// slice and yield modestly so a cited backlog never stalls the
			// group (or partition-day retirement) across restarts.
			t = end
			if telemetryRetireEmptyPause > 0 {
				select {
				case <-ctx.Done():
					return appended, ctx.Err()
				case <-time.After(telemetryRetireEmptyPause):
				}
			}
		}
		// Everything before t is retired for this group.
		retireCleared.Store(s.retireClearedKey(g), t)
		// Capped: the next run continues the rows, then the days.
		capped[g.name] = t.Before(cutoff)
	}
	for _, g := range telemetryRetireGroups {
		if capped[g.name] {
			continue
		}
		days, err := s.retirePartitionDays(ctx, g, now.Add(-g.window()).UTC())
		appended += days
		if err != nil {
			return appended, err
		}
	}
	return appended, nil
}

// retirePartitionDays appends one whole-day retire op for each live
// telemetry partition of the group's classes whose day ended before cutoff
// (telemetry_partition.go): the op retires the file, so a day costs one op
// and no row delete. The hourly walk above covers the rows in og_objects and
// choir_events only; a partition's rows wait for their whole day, so a row
// stays at least the window and less than a day past it.
func (s *Store) retirePartitionDays(ctx context.Context, g telemetryRetireGroup, cutoff time.Time) (int, error) {
	if g.phase != computerevent.ObjectRetirePhaseAny {
		return 0, nil
	}
	named := map[string]bool{}
	for _, k := range g.kinds {
		named[string(k)] = true
	}
	appended := 0
	for _, p := range s.partitions.live() {
		covered := true
		for _, k := range telemetryPartitionClassKinds(p.class) {
			covered = covered && named[k]
		}
		end := p.day.Add(telemetryPartitionDay)
		if !covered || end.After(cutoff) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return appended, err
		}
		body, err := json.Marshal(g.projection(p.day, end))
		if err != nil {
			return appended, err
		}
		opStart := time.Now()
		if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpObjectRetire, Body: body}}); err != nil {
			return appended, err
		}
		appended++
		rest := max(telemetryRetireChunkPause, time.Duration(telemetryRetireRest*float64(time.Since(opStart))))
		select {
		case <-ctx.Done():
			return appended, ctx.Err()
		case <-time.After(rest):
		}
	}
	return appended, nil
}

// retireClearedKey scopes the watermark to this store and group.
func (s *Store) retireClearedKey(g telemetryRetireGroup) string {
	return fmt.Sprintf("%p/%s", s, g.name)
}

// SetActorContentPruner sets the step each retirement wake runs to blank old
// processed actor update content. The actor log belongs to the actor runtime,
// not the store, so the composition root hands the step in. Call it before
// StartTelemetryRetirement.
func (s *Store) SetActorContentPruner(prune func(context.Context) (int64, error)) {
	s.actorContentPruner = prune
}

func (s *Store) pruneActorContent(ctx context.Context) {
	if s.actorContentPruner == nil {
		return
	}
	start := time.Now()
	rows, err := s.actorContentPruner(ctx)
	if err != nil {
		log.Printf("store: actor log content prune: after %d rows: %v", rows, err)
		return
	}
	log.Printf("store: actor log content prune: %d rows blanked in %s", rows, time.Since(start).Round(time.Millisecond))
}

// retireRunMemoryBacklogFn is the run-memory step of a wake (a seam for the test
// that an error in it does not skip the rest).
var retireRunMemoryBacklogFn func(s *Store, ctx context.Context, ready func() bool) (int, int, error)

func init() {
	retireRunMemoryBacklogFn = func(s *Store, ctx context.Context, ready func() bool) (int, int, error) {
		return s.RetireRunMemoryBacklog(ctx, time.Now().UTC(), runMemoryCatchUpGap, ready)
	}
}

// retirementWakeDone is called at the end of a wake that reached its last step.
var retirementWakeDone = func() {}

// reclaimFreePagesLogged runs one bounded reclaim and logs what it returned.
// A cancelled context returns at once and never enters the vacuum pacing.
func (s *Store) reclaimFreePagesLogged(ctx context.Context, where string) int64 {
	if s == nil || ctx.Err() != nil {
		return 0
	}
	freed, err := s.reclaimFreePages(ctx)
	if err != nil {
		log.Printf("store: incremental vacuum (%s): after %d pages: %v", where, freed, err)
		return freed
	}
	if freed > 0 {
		log.Printf("store: incremental vacuum: %d pages returned", freed)
	}
	return freed
}

// StartTelemetryRetirement runs RetireTelemetry about ten minutes after
// start, then every 24 hours, until ctx ends. Call it once the replay is done
// and the runtime is up. ready, when set, gates each run: a computer whose
// file-tree hydration is pending, or whose store.telemetry_retire setting is
// off, skips the run and looks again ten minutes later. It never fails the
// process. forceCompact, when set, is read at each run: on, the compact copy
// is due whatever the file's free pages (SettingCompactForce).
func (s *Store) StartTelemetryRetirement(ctx context.Context, ready, forceCompact func() bool) {
	if s == nil {
		return
	}
	go func() {
		// The replay is done: a rollback copy kept by a compaction rebase is
		// no longer needed (compact.go).
		s.removePrecompact()
		wait := telemetryRetireFirstDelay
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			if ready != nil && !ready() {
				// Not settled, or the setting is off: look again soon, so
				// turning it on takes effect without a restart.
				wait = telemetryRetireFirstDelay
				continue
			}
			wait = telemetryRetireInterval
			// Pages an interrupted previous wake (a deploy restart, a failed
			// backlog) already freed go back to the filesystem before this
			// wake does any long retirement work.
			s.reclaimFreePagesLogged(ctx, "wake start")
			// Drop retired redundant og_objects indexes out-of-band (never in
			// store.Open) and immediately run a bounded incremental vacuum if
			// any existed so freed pages return to the filesystem without
			// blocking boot. Already-upgraded stores probe sqlite_master on
			// the read handle and do zero write work.
			if dropped, dropErr := s.DropRedundantObjectIndexes(ctx); dropErr != nil {
				log.Printf("store: drop redundant object indexes: after %d dropped: %v", len(dropped), dropErr)
				if len(dropped) > 0 {
					s.reclaimFreePagesLogged(ctx, "redundant object index drop error")
				}
			} else if len(dropped) > 0 {
				s.reclaimFreePagesLogged(ctx, "redundant object index drop")
			}
			// The actor log is its own file, so it goes first: a failure below
			// does not starve it.
			s.pruneActorContent(ctx)
			start := time.Now()
			ops, err := s.RetireTelemetry(ctx, time.Now().UTC())
			if err != nil {
				log.Printf("store: telemetry retirement: after %d ops: %v", ops, err)
				if ops > 0 {
					// The committed ops freed pages; reclaim them before the
					// next wake so an error cannot pin them in the file for a day.
					s.reclaimFreePagesLogged(ctx, "telemetry retirement error")
				}
			} else {
				log.Printf("store: telemetry retirement: %d ops in %s", ops, time.Since(start).Round(time.Millisecond))
			}
			// Actor wake outbox retirement is its own step: an error in
			// telemetry retirement must not starve it (or vice versa).
			awStart := time.Now()
			awOps, awErr := s.RetireActorWakeOutbox(ctx, time.Now().UTC())
			if awErr != nil {
				log.Printf("store: actor wake outbox retirement: after %d ops: %v", awOps, awErr)
				if awOps > 0 {
					s.reclaimFreePagesLogged(ctx, "actor wake outbox retirement error")
				}
			} else {
				log.Printf("store: actor wake outbox retirement: %d ops in %s", awOps, time.Since(awStart).Round(time.Millisecond))
			}
			// Texture source-set retirement is its own isolated step: an error
			// in telemetry, actor wake outbox or source-set retirement never
			// starves the other steps. A backlog beyond one pass's cap drains
			// in bounded passes with a short yield between them, not one pass a
			// day, so the paper's 3.83M-row backlog clears in hours.
			tsStart := time.Now()
			tsOps, tsPasses, tsErr := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), textureSourceSetRetireCatchUpGap, ready)
			if tsErr != nil {
				log.Printf("store: texture source set retirement: after %d ops in %d passes: %v", tsOps, tsPasses, tsErr)
				if tsOps > 0 {
					s.reclaimFreePagesLogged(ctx, "texture source set retirement error")
				}
			} else {
				log.Printf("store: texture source set retirement: %d ops in %d passes in %s", tsOps, tsPasses, time.Since(tsStart).Round(time.Millisecond))
			}
			memStart := time.Now()
			// A backlog beyond one pass's cap runs back to back, not a pass a day.
			memOps, memPasses, memErr := retireRunMemoryBacklogFn(s, ctx, ready)
			if memErr != nil {
				// The rest of the maintenance goes on: a backlog that failed after
				// freeing pages must not hold them (and the compact copy) a day.
				log.Printf("store: run memory retirement: after %d ops in %d passes: %v", memOps, memPasses, memErr)
			} else {
				log.Printf("store: run memory retirement: %d ops in %d passes in %s", memOps, memPasses, time.Since(memStart).Round(time.Millisecond))
			}
			// The files of the partitions the ops retired (telemetry_partition.go).
			if _, gcErr := s.GCTelemetryPartitions(ctx); gcErr != nil {
				log.Printf("store: telemetry partitions: delete retired files: %v", gcErr)
			}
			// Pages the retirements freed go back to the filesystem, bounded
			// (compact.go; only a compacted file has incremental auto_vacuum).
			s.reclaimFreePagesLogged(ctx, "post-retirement")
			// A file the retirements left mostly free gets a compact copy,
			// swapped in at the next planned restart (compact.go,
			// docs/design/paper-compaction-2026-10-31.md).
			if _, cErr := s.prepareCompactCopy(ctx, forceCompact != nil && forceCompact()); cErr != nil {
				log.Printf("store: compact copy: %v", cErr)
			}
			retirementWakeDone()
		}
	}()
}

// TelemetryRetireOn reports whether the store.telemetry_retire setting is on
// for this computer. It is read at each run; off on any read failure.
func (s *Store) TelemetryRetireOn(ctx context.Context, ownerID string) bool {
	return s.graphHomeOn(ctx, ownerID, SettingTelemetryRetire)
}

// CompactForceOn reports whether the store.compact_force setting is on for
// this computer; off on any read failure.
func (s *Store) CompactForceOn(ctx context.Context, ownerID string) bool {
	return s.graphHomeOn(ctx, ownerID, SettingCompactForce)
}

// telemetryRetireKeepsCited reports whether any group keeps the cited rows.
func telemetryRetireKeepsCited() bool {
	for _, g := range telemetryRetireGroups {
		if g.keepCited == computerevent.ObjectRetireKeepRunAcceptance {
			return true
		}
	}
	return false
}
