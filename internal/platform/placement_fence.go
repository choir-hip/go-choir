package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The epoch fence in corpusd (docs/design/multi-host-2026-12-02.md, station
// P2). A computer's placement epoch only rises; a writer that was started at a
// lower one is refused here, at home, whatever its site has heard.
//
// How a running computer holds its epoch. The capability a guest presents is
// signed by corpusd and keeps its exact fields: the previous release decodes
// it with DisallowUnknownFields, so a new claim would strand every running
// token on a rollback. The epoch is instead bound server-side to the token's
// nonce, in computer_placement_bindings, written when corpusd issues the
// envelope (the placement it names then) or renews a token (the epoch of the
// token that asked, never a newer one). A token with no row is a token from
// before epochs: epoch 1, because every computer was on node-b at epoch 1 when
// the placements table landed. That default is explicit here and tested.
//
// What is not fenced: a computer with no placement row, or a database with no
// placements table (corpusd started before vmctl created it). Nothing says
// such a computer was moved, and vmctl's own gate refuses to start a computer
// that has no row. A removed computer admits no writer.

const placementBindingsDDL = `
CREATE TABLE IF NOT EXISTS computer_placement_bindings (
  nonce VARCHAR(255) NOT NULL,
  computer_id VARCHAR(128) NOT NULL,
  placement_epoch BIGINT NOT NULL,
  expires_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (nonce)
);
CREATE INDEX IF NOT EXISTS computer_placement_bindings_expiry_idx ON computer_placement_bindings (expires_at);`

// placementBindingKeep is how long after a token's expiry its binding row is
// kept (a renewal prunes older rows).
const placementBindingKeep = time.Hour

type placementQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type placementExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// readPlacement reads the computer's placement row. found is false for a
// computer with no row and for a database with no placements table. With lock
// the row is held FOR SHARE until the caller's transaction ends, so the placer
// cannot move the computer between this check and the commit; a transaction
// that fails a statement is aborted, so that path asks whether the table exists
// first (to_regclass never fails), and the others read it and take an undefined
// table (SQLSTATE 42P01) as no row.
func readPlacement(ctx context.Context, q placementQuerier, computerID string, lock bool) (placement.Placement, bool, error) {
	if lock {
		var exists bool
		if err := q.QueryRowContext(ctx, `SELECT to_regclass('placements') IS NOT NULL`).Scan(&exists); err != nil {
			return placement.Placement{}, false, fmt.Errorf("placement fence: probe placements table: %w", err)
		}
		if !exists {
			return placement.Placement{}, false, nil
		}
	}
	query := `SELECT site_id, epoch, state FROM placements WHERE computer_id=?`
	if lock {
		query += ` FOR SHARE`
	}
	p := placement.Placement{ComputerID: computerID}
	err := q.QueryRowContext(ctx, query, computerID).Scan(&p.SiteID, &p.Epoch, &p.State)
	if errors.Is(err, sql.ErrNoRows) {
		return placement.Placement{}, false, nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
		return placement.Placement{}, false, nil
	}
	if err != nil {
		return placement.Placement{}, false, fmt.Errorf("placement fence: read placement: %w", err)
	}
	return p, true, nil
}

// boundPlacementEpoch is the epoch the token with this nonce was issued
// under. A token with no row predates epochs and is epoch 1.
func boundPlacementEpoch(ctx context.Context, q placementQuerier, computerID, nonce string) (int64, error) {
	var epoch int64
	err := q.QueryRowContext(ctx, `SELECT placement_epoch FROM computer_placement_bindings WHERE nonce=? AND computer_id=?`, nonce, computerID).Scan(&epoch)
	if errors.Is(err, sql.ErrNoRows) {
		return placement.LegacyEpoch, nil
	}
	if err != nil {
		return 0, fmt.Errorf("placement fence: read binding: %w", err)
	}
	return placement.EffectiveEpoch(epoch), nil
}

// bindPlacementEpoch records the epoch a token nonce was issued under. The
// first binding of a nonce stands: a replayed issuance keeps its epoch.
func bindPlacementEpoch(ctx context.Context, e placementExecer, nonce, computerID string, epoch int64, expiresAt time.Time) error {
	_, err := e.ExecContext(ctx, `INSERT INTO computer_placement_bindings (nonce, computer_id, placement_epoch, expires_at) VALUES (?, ?, ?, ?) ON CONFLICT (nonce) DO NOTHING`, nonce, computerID, epoch, expiresAt.UTC())
	if err != nil {
		return fmt.Errorf("placement fence: bind token epoch: %w", err)
	}
	return nil
}

func prunePlacementBindings(ctx context.Context, e placementExecer, now time.Time) {
	_, _ = e.ExecContext(ctx, `DELETE FROM computer_placement_bindings WHERE expires_at < ?`, now.UTC().Add(-placementBindingKeep))
}

// fencePlacement refuses a writer holding presented when the computer's
// placement is above it. It returns the placement it checked against (found
// false when there is none to check).
func fencePlacement(ctx context.Context, q placementQuerier, computerID string, presented int64, lock bool) (placement.Placement, bool, error) {
	p, found, err := readPlacement(ctx, q, computerID, lock)
	if err != nil || !found {
		return p, found, err
	}
	return p, true, placement.CheckEpoch(p, presented)
}

// writeStalePlacementEpoch answers a stale-epoch refusal with its typed body
// and reports whether err was one. 403 is a definite refusal to the guest's
// appender (it drops the row and does not retry as a conflict).
func writeStalePlacementEpoch(w http.ResponseWriter, err error) bool {
	body := placement.StaleEpochWire(err)
	if body.Code == "" {
		return false
	}
	w.Header().Set("X-Choir-Refusal", "stale-placement-epoch")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(body)
	return true
}

// EpochCapabilityAuthorizer is an EventCapabilityAuthorizer that also says
// which placement epoch the verified token was issued under.
type EpochCapabilityAuthorizer interface {
	AuthorizeEpoch(r *http.Request, computerID, requiredScope string) (int64, error)
	AuthorizeRenewalEpoch(r *http.Request, computerID string) (int64, error)
}
