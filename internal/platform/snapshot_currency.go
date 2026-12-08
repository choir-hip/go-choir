package platform

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/yusefmosiah/go-choir/internal/recoveryplan"
)

// Snapshot currency: how far behind its tape head each live computer's newest
// snapshot root is. A guest takes a snapshot when one is due
// (recoveryplan.SnapshotDueTailEvents of tail) and a lost-disk rebuild refuses
// a base more than recoveryplan.MaxRecoveryTailEvents behind. The bound holds
// only while the producer succeeds; the paper's guest refused every capture
// for eleven days (its store no longer fit beside itself on its volume) and
// nothing noticed, because the refusal was a console line and the host never
// compared a root to a head
// (docs/problems/the-paper-has-had-no-snapshot-since-november-and-a-lost-disk-would-be-refused-2026-12-08.md).
// The host holds both facts, so it says so: corpusd /health carries
// snapshots_overdue and snapshots_unrecoverable, SnapshotCurrencyPath names the
// computers, and a host unit (go-choir-snapshot-currency) fails on either.

const (
	// SnapshotCurrencyPath is the host-internal list behind the /health counts.
	SnapshotCurrencyPath = "/internal/platform/snapshots/currency"
	// snapshotCurrencyCacheAge is how long /health reuses one answer. The
	// alarm reads it every minute; /health is also hit by probes.
	snapshotCurrencyCacheAge = 30 * time.Second
	// snapshotCurrencyActiveWindow: a computer that has not appended in this
	// long is idle and its tail does not grow, so it is not called OVERDUE (an
	// early warning that nothing is producing). It is never excused from
	// UNRECOVERABLE or AHEAD: idleness does not bring the base closer, and a
	// lost disk is refused the same. The escape hatch for a retired computer is
	// its tape tombstone. computer_event_heads.updated_at moves on every head
	// compare-and-swap (computer_events.go: the UPDATE sets updated_at=now with
	// the new sequence, and the first append INSERTs it), so it is the time of
	// the last append.
	snapshotCurrencyActiveWindow = 7 * 24 * time.Hour
	// snapshotCurrencyListMax bounds the answer. Past it the counts still say
	// how many (they are taken before the cut) and the list is a prefix, the
	// worst tails first.
	snapshotCurrencyListMax = 200
)

// snapshotCurrencyQueryTimeout bounds the query: /health is on the deploy and
// liveness path and must not wait on a stalled database. A variable so a test
// can shorten it.
var snapshotCurrencyQueryTimeout = 3 * time.Second

// SnapshotCurrencyEntry is one computer whose newest snapshot is overdue.
type SnapshotCurrencyEntry struct {
	ComputerID           string `json:"computer_id"`
	HeadSequence         int64  `json:"head_sequence"`
	SnapshotHeadSequence int64  `json:"snapshot_head_sequence"`
	TailEvents           int64  `json:"tail_events"`
	// SnapshotAgeSeconds is nil when the computer has no snapshot root.
	SnapshotAgeSeconds *int64 `json:"snapshot_age_seconds"`
	// Unrecoverable: the tail is past the bound a rebuild refuses.
	Unrecoverable bool `json:"unrecoverable"`
	// Ahead: a snapshot root names a head above the tape head, which cannot
	// be (a rolled-back heads row, or a bad root). The tail above is measured
	// from the newest root at or below the head.
	Ahead                  bool  `json:"ahead"`
	NewestRootHeadSequence int64 `json:"newest_root_head_sequence"`
}

// SnapshotCurrencyReport is the list route's answer and the source of the
// /health counts.
type SnapshotCurrencyReport struct {
	Overdue            int                     `json:"overdue"`
	Unrecoverable      int                     `json:"unrecoverable"`
	Ahead              int                     `json:"ahead"`
	DueTailEvents      int64                   `json:"due_tail_events"`
	OverdueTailEvents  int64                   `json:"overdue_tail_events"`
	RefusalBoundEvents int64                   `json:"refusal_bound_events"`
	Computers          []SnapshotCurrencyEntry `json:"computers"`
}

// SnapshotCurrency reads (or reuses, for snapshotCurrencyCacheAge) the report.
//
// One query. It scans computer_event_heads (one row per computer, primary key
// computer_id; the 17-million-row append receipts table is not touched) and,
// for each, takes the newest root by head with one backward index probe of
// idx_computer_snapshot_roots_computer_head (computer_id, head_sequence,
// created_at), at or below the head (a root above the head is not a base, and
// is reported as its own state, ahead); the tombstone check is a primary-key
// probe. A computer with no usable root has tail = head. Unrecoverable (tail
// over the bound) and ahead count whatever the computer's activity; overdue
// (tail over recoveryplan.SnapshotOverdueTailEvents) counts computers that
// appended in the last seven days, and every unrecoverable one. A computer with
// a tombstone (tape archived or being deleted) is left out.
func (s *Service) SnapshotCurrency(ctx context.Context) (SnapshotCurrencyReport, error) {
	now := time.Now
	if s.snapshotCurrencyClock != nil {
		now = s.snapshotCurrencyClock
	}
	s.snapshotCurrencyMu.Lock()
	at := now()
	if age := at.Sub(s.snapshotCurrencyAt); !s.snapshotCurrencyAt.IsZero() && age >= 0 && age < snapshotCurrencyCacheAge {
		report := s.snapshotCurrencyLast
		s.snapshotCurrencyMu.Unlock()
		return report, nil
	}
	if f := s.snapshotCurrencyFlight; f != nil {
		// single flight: one query serves every caller that arrives meanwhile
		s.snapshotCurrencyMu.Unlock()
		select {
		case <-f.done:
			return f.report, f.err
		case <-ctx.Done():
			return SnapshotCurrencyReport{}, ctx.Err()
		}
	}
	f := &snapshotCurrencyFlight{done: make(chan struct{})}
	s.snapshotCurrencyFlight = f
	s.snapshotCurrencyMu.Unlock()

	// The query runs outside the lock, under its own deadline, so a stalled
	// database costs a caller at most snapshotCurrencyQueryTimeout.
	qctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), snapshotCurrencyQueryTimeout)
	f.report, f.err = s.store.snapshotCurrency(qctx, at)
	cancel()

	s.snapshotCurrencyMu.Lock()
	if f.err == nil {
		s.snapshotCurrencyAt, s.snapshotCurrencyLast = at, f.report
	}
	s.snapshotCurrencyFlight = nil
	s.snapshotCurrencyMu.Unlock()
	close(f.done)
	return f.report, f.err
}

type snapshotCurrencyFlight struct {
	done   chan struct{}
	report SnapshotCurrencyReport
	err    error
}

func (st *Store) snapshotCurrency(ctx context.Context, now time.Time) (SnapshotCurrencyReport, error) {
	report := SnapshotCurrencyReport{
		DueTailEvents:      int64(recoveryplan.SnapshotDueTailEvents),
		OverdueTailEvents:  int64(recoveryplan.SnapshotOverdueTailEvents),
		RefusalBoundEvents: int64(recoveryplan.MaxRecoveryTailEvents),
		Computers:          []SnapshotCurrencyEntry{},
	}
	rows, err := st.db.QueryContext(ctx, `SELECT h.computer_id, h.sequence, COALESCE(r.head_sequence, 0), r.created_at,
  COALESCE((SELECT MAX(a.head_sequence) FROM computer_snapshot_roots a WHERE a.computer_id = h.computer_id), 0)
FROM computer_event_heads h
LEFT JOIN LATERAL (
  SELECT head_sequence, created_at FROM computer_snapshot_roots s
  WHERE s.computer_id = h.computer_id AND s.head_sequence <= h.sequence
  ORDER BY s.head_sequence DESC LIMIT 1
) r ON TRUE
WHERE NOT EXISTS (SELECT 1 FROM computer_tape_tombstones t WHERE t.computer_id = h.computer_id)
  AND (
    h.sequence - COALESCE(r.head_sequence, 0) > ?
    OR (h.sequence - COALESCE(r.head_sequence, 0) > ? AND h.updated_at > ?)
    OR EXISTS (SELECT 1 FROM computer_snapshot_roots b WHERE b.computer_id = h.computer_id AND b.head_sequence > h.sequence)
  )
ORDER BY h.sequence - COALESCE(r.head_sequence, 0) DESC, h.computer_id`,
		report.RefusalBoundEvents, report.OverdueTailEvents, now.Add(-snapshotCurrencyActiveWindow))
	if err != nil {
		return SnapshotCurrencyReport{}, fmt.Errorf("snapshot currency: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var e SnapshotCurrencyEntry
		var made *time.Time
		if err := rows.Scan(&e.ComputerID, &e.HeadSequence, &e.SnapshotHeadSequence, &made, &e.NewestRootHeadSequence); err != nil {
			return SnapshotCurrencyReport{}, fmt.Errorf("snapshot currency: %w", err)
		}
		e.TailEvents = e.HeadSequence - e.SnapshotHeadSequence
		e.Unrecoverable = e.TailEvents > report.RefusalBoundEvents
		if made != nil {
			age := int64(now.Sub(*made).Seconds())
			e.SnapshotAgeSeconds = &age
		}
		e.Ahead = e.NewestRootHeadSequence > e.HeadSequence
		if e.Ahead {
			report.Ahead++
		}
		if e.TailEvents > report.OverdueTailEvents {
			report.Overdue++
		}
		if e.Unrecoverable {
			report.Unrecoverable++
		}
		if len(report.Computers) < snapshotCurrencyListMax {
			report.Computers = append(report.Computers, e)
		}
	}
	if err := rows.Err(); err != nil {
		return SnapshotCurrencyReport{}, fmt.Errorf("snapshot currency: %w", err)
	}
	return report, nil
}

// HandleSnapshotCurrency is GET SnapshotCurrencyPath: the computers named
// behind the /health counts. Host-internal only.
func (h *Handler) HandleSnapshotCurrency(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	report, err := h.service.SnapshotCurrency(r.Context())
	if err != nil {
		log.Printf("corpusd: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "snapshot currency: the query failed; no list returned"})
		return
	}
	writeJSON(w, http.StatusOK, report)
}
