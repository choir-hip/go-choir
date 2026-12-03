package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgconn"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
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
// computer with no row; the caller decides what that means (the tape and key
// checks serve a token that exists, the issuance route and key release refuse
// it). A placements table that is not there is an outage (placement.ErrUnavailable,
// answered as a retriable 503), never "no placement": Bootstrap creates it. With
// lock the row is held FOR SHARE until the caller's transaction ends, so the
// placer cannot move the computer between this check and the commit.
func readPlacement(ctx context.Context, q placementQuerier, computerID string, lock bool) (placement.Placement, bool, error) {
	query := `SELECT site_id, epoch, state, target_site_id FROM placements WHERE computer_id=?`
	if lock {
		query += ` FOR SHARE`
	}
	p := placement.Placement{ComputerID: computerID}
	err := q.QueryRowContext(ctx, query, computerID).Scan(&p.SiteID, &p.Epoch, &p.State, &p.TargetSiteID)
	if errors.Is(err, sql.ErrNoRows) {
		return placement.Placement{}, false, nil
	}
	if err != nil {
		return placement.Placement{}, false, placement.Unavailable(fmt.Errorf("read placement: %w", err))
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
		// Including a binding table that is not there yet (SQLSTATE 42P01,
		// a binary ahead of its schema): retriable, never a verdict.
		return 0, placement.Unavailable(fmt.Errorf("read binding: %w", err))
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
	if err != nil {
		return p, found, err
	}
	if !found {
		return p, false, requirePlacementForRelayed(ctx, computerID)
	}
	if err := placement.CheckEpoch(p, presented); err != nil {
		return p, true, err
	}
	return p, true, checkRelayedSite(ctx, p)
}

// checkRelayedSite is the site half of the fence for a relayed call (station
// R1): the relayed site, which home's ingress verified, must be the site the
// computer's placement serves at its current epoch (placement.ServesRelayed:
// placed there, or moving with that site as the target). A computer moved away
// from a site, or a site claiming a computer placed elsewhere, is refused with
// the typed site mismatch (403, code placement_site_mismatch). A call that is
// not relayed (a local guest, a host service) is not asked.
func checkRelayedSite(ctx context.Context, p placement.Placement) error {
	if id, ok := guestident.FromContext(ctx); ok && id.Relayed() {
		return placement.ServesRelayed(p, id.Site)
	}
	return nil
}

// requirePlacementForRelayed: a computer with no placement row is served
// unfenced for a local caller (nothing says it moved), but never to a relayed
// one: with no row nothing says which site holds it.
func requirePlacementForRelayed(ctx context.Context, computerID string) error {
	if id, ok := guestident.FromContext(ctx); ok && id.Relayed() {
		return &placement.MissingError{ComputerID: computerID}
	}
	return nil
}

// fenceEpochAndSite is CheckEpoch followed by the relayed site check.
func fenceEpochAndSite(ctx context.Context, p placement.Placement, presented int64) error {
	if err := placement.CheckEpoch(p, presented); err != nil {
		return err
	}
	return checkRelayedSite(ctx, p)
}

// writeFenceRefusal answers a fence refusal with its typed body and reports
// whether err was one. A verdict about the writer (stale epoch, missing
// placement, wrong site, a start not allowed) is a 403, which the guest's
// appender reads as a definite refusal; a placement that could not be read is
// a retriable 503 with Retry-After and is never a 403: a database blip is not
// a verdict, and the guest clients retry it.
func writeFenceRefusal(w http.ResponseWriter, err error) bool {
	body := placement.RefusalWire(err)
	if body.Code == "" {
		return false
	}
	status := placement.RefusalStatus(err)
	if status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "1")
	} else {
		w.Header().Set("X-Choir-Refusal", body.Code)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
	return true
}

// EpochCapabilityAuthorizer is an EventCapabilityAuthorizer that also says
// which placement epoch the verified token was issued under.
type EpochCapabilityAuthorizer interface {
	AuthorizeEpoch(r *http.Request, computerID, requiredScope string) (int64, error)
	AuthorizeRenewalEpoch(r *http.Request, computerID string) (int64, error)
}

// PlacementFenceHealth is corpusd's /health "placement_fence". Active means the
// placements table is readable and the bindings table is there; Cache is "none"
// because corpusd holds no epoch.
type PlacementFenceHealth struct {
	Active bool   `json:"active"`
	Mode   string `json:"mode"`
	Cache  string `json:"cache"`
}

func (s *Store) placementFenceHealth(ctx context.Context) PlacementFenceHealth {
	h := PlacementFenceHealth{Mode: "for_share_in_the_write_transaction", Cache: "none"}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM placements LIMIT 1) p`).Scan(&n); err != nil {
		return h
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM computer_placement_bindings LIMIT 1) b`).Scan(&n); err != nil {
		return h
	}
	h.Active = true
	return h
}

// isDatabaseError reports an error that comes from the database not answering
// (a driver error, a closed pool, a deadline), as opposed to a verdict.
func isDatabaseError(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	var netErr net.Error
	return errors.As(err, &pgErr) || errors.As(err, &netErr) ||
		errors.Is(err, sql.ErrConnDone) || errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(err.Error(), "database is closed")
}
