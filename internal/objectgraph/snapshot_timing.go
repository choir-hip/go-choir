package objectgraph

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
)

// SnapshotFilteredFailureTiming holds privacy-safe aggregate timings and row
// counts captured only when a filtered or projected SQL snapshot fails after
// input validation. It never logs owner, computer, or canonical IDs, metadata,
// bodies, unregistered kind strings, or SQL text.
type SnapshotFilteredFailureTiming struct {
	// Projected reads count only verified live rows in HeadersKept.
	Projected        bool
	Phase            string
	ErrKind          string
	KindsCount       int
	Kinds            string
	Filtered         bool
	Total            time.Duration
	SlotWait         time.Duration
	SnapshotGap      time.Duration
	BeginTx          time.Duration
	HeaderQuery      time.Duration
	HeaderIter       time.Duration
	IDsSelected      int
	HeadersScanned   int
	HeadersKept      int
	HeadersTombstone int
	BodyFetch        time.Duration
	BodyBatches      int
	BodiesFetched    int
	BodyBytes        int64
	CanonSort        time.Duration
	Commit           time.Duration
}

type snapshotBodyStats struct {
	batches int
	fetched int
	bytes   int64
}

// LogLine formats the failure timing as a single structured aggregate log line
// with all sensitive inputs and SQL text excluded.
func (t SnapshotFilteredFailureTiming) LogLine() string {
	method := "ReadObjectSnapshotFiltered"
	if t.Projected {
		method = "ReadObjectSnapshotProjected"
	}
	return fmt.Sprintf(
		"objectgraph sql: %s failed phase=%s err_kind=%s total=%s slot_wait=%s snapshot_gap=%s begin_tx=%s header_query=%s header_iter=%s ids_selected=%d headers_scanned=%d headers_kept=%d headers_tombstone=%d body_fetch=%s body_batches=%d bodies_fetched=%d body_bytes=%d canon_sort=%s commit=%s kinds_count=%d kinds=%s filtered=%t",
		method,
		t.Phase,
		t.ErrKind,
		t.Total.Round(time.Millisecond),
		t.SlotWait.Round(time.Millisecond),
		t.SnapshotGap.Round(time.Millisecond),
		t.BeginTx.Round(time.Millisecond),
		t.HeaderQuery.Round(time.Millisecond),
		t.HeaderIter.Round(time.Millisecond),
		t.IDsSelected,
		t.HeadersScanned,
		t.HeadersKept,
		t.HeadersTombstone,
		t.BodyFetch.Round(time.Millisecond),
		t.BodyBatches,
		t.BodiesFetched,
		t.BodyBytes,
		t.CanonSort.Round(time.Millisecond),
		t.Commit.Round(time.Millisecond),
		t.KindsCount,
		t.Kinds,
		t.Filtered,
	)
}

func classifySnapshotFailureErr(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)):
		return "deadline_exceeded"
	case errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)):
		return "canceled"
	case errors.Is(err, ErrMissingBody):
		return "missing_body"
	default:
		return "sql_error"
	}
}

// safeRegisteredKindSummary returns a sorted, deduplicated comma list of static
// registry kind names only, replacing any unregistered string with
// "unregistered" so untrusted inputs can never appear in logs.
func safeRegisteredKindSummary(kinds []ObjectKind) string {
	if len(kinds) == 0 {
		return "all"
	}
	seen := make(map[string]struct{}, len(kinds))
	names := make([]string, 0, len(kinds))
	for _, k := range kinds {
		name := "unregistered"
		if _, err := writeRegistry.LookupKind(k); err == nil {
			name = string(k)
		}
		if _, ok := seen[name]; !ok {
			seen[name] = struct{}{}
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

func (s *SQLStore) emitSnapshotFailure(t SnapshotFilteredFailureTiming) {
	if s != nil {
		if fn := s.snapshotFailureSink.Load(); fn != nil && *fn != nil {
			(*fn)(t)
			return
		}
	}
	log.Print(t.LogLine())
}
