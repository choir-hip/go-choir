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
	// long is idle, its tail does not grow, and it is not alarmed.
	snapshotCurrencyActiveWindow = 7 * 24 * time.Hour
	// snapshotCurrencyListMax bounds the answer. Past it the counts still say
	// how many (they are taken before the cut) and the list is a prefix, the
	// worst tails first.
	snapshotCurrencyListMax = 200
)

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
}

// SnapshotCurrencyReport is the list route's answer and the source of the
// /health counts.
type SnapshotCurrencyReport struct {
	Overdue            int                     `json:"overdue"`
	Unrecoverable      int                     `json:"unrecoverable"`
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
// created_at); the tombstone check is a primary-key probe. Overdue means a tail
// over recoveryplan.SnapshotOverdueTailEvents; a computer with no root has
// tail = head. A computer with a tombstone (tape archived or being deleted) or
// no append for seven days is left out.
func (s *Service) SnapshotCurrency(ctx context.Context) (SnapshotCurrencyReport, error) {
	now := time.Now
	if s.snapshotCurrencyClock != nil {
		now = s.snapshotCurrencyClock
	}
	s.snapshotCurrencyMu.Lock()
	defer s.snapshotCurrencyMu.Unlock()
	at := now()
	if age := at.Sub(s.snapshotCurrencyAt); !s.snapshotCurrencyAt.IsZero() && age >= 0 && age < snapshotCurrencyCacheAge {
		return s.snapshotCurrencyLast, nil
	}
	report, err := s.store.snapshotCurrency(ctx, at)
	if err != nil {
		return SnapshotCurrencyReport{}, err
	}
	s.snapshotCurrencyAt, s.snapshotCurrencyLast = at, report
	return report, nil
}

func (st *Store) snapshotCurrency(ctx context.Context, now time.Time) (SnapshotCurrencyReport, error) {
	report := SnapshotCurrencyReport{
		DueTailEvents:      int64(recoveryplan.SnapshotDueTailEvents),
		OverdueTailEvents:  int64(recoveryplan.SnapshotOverdueTailEvents),
		RefusalBoundEvents: int64(recoveryplan.MaxRecoveryTailEvents),
		Computers:          []SnapshotCurrencyEntry{},
	}
	rows, err := st.db.QueryContext(ctx, `SELECT h.computer_id, h.sequence, COALESCE(r.head_sequence, 0), r.created_at
FROM computer_event_heads h
LEFT JOIN LATERAL (
  SELECT head_sequence, created_at FROM computer_snapshot_roots s
  WHERE s.computer_id = h.computer_id ORDER BY s.head_sequence DESC LIMIT 1
) r ON TRUE
WHERE h.updated_at > ?
  AND h.sequence - COALESCE(r.head_sequence, 0) > ?
  AND NOT EXISTS (SELECT 1 FROM computer_tape_tombstones t WHERE t.computer_id = h.computer_id)
ORDER BY h.sequence - COALESCE(r.head_sequence, 0) DESC, h.computer_id`,
		now.Add(-snapshotCurrencyActiveWindow), report.OverdueTailEvents)
	if err != nil {
		return SnapshotCurrencyReport{}, fmt.Errorf("snapshot currency: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var e SnapshotCurrencyEntry
		var made *time.Time
		if err := rows.Scan(&e.ComputerID, &e.HeadSequence, &e.SnapshotHeadSequence, &made); err != nil {
			return SnapshotCurrencyReport{}, fmt.Errorf("snapshot currency: %w", err)
		}
		e.TailEvents = e.HeadSequence - e.SnapshotHeadSequence
		e.Unrecoverable = e.TailEvents > report.RefusalBoundEvents
		if made != nil {
			age := int64(now.Sub(*made).Seconds())
			e.SnapshotAgeSeconds = &age
		}
		report.Overdue++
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
