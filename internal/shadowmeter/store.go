package shadowmeter

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// TableName is the shadow table in the control database. It is a meter, not a
// ledger: counts and identifiers only. No decision reads it; the shadow report
// and the reconciliation are its only readers.
const TableName = "autocapital_shadow_meter"

// schemaSQL has no column for money, balance, account or credit, and a test
// holds it so (TestShadowTableHasNoLedgerOrCurrencyColumn).
const schemaSQL = `CREATE TABLE IF NOT EXISTS ` + TableName + ` (
	event_id      TEXT PRIMARY KEY,
	kind          TEXT NOT NULL,
	observed_at   TIMESTAMPTZ NOT NULL,
	subject       TEXT NOT NULL DEFAULT '',
	provider      TEXT NOT NULL DEFAULT '',
	model         TEXT NOT NULL DEFAULT '',
	engine        TEXT NOT NULL DEFAULT '',
	worker        TEXT NOT NULL DEFAULT '',
	input_tokens  BIGINT NOT NULL DEFAULT 0,
	output_tokens BIGINT NOT NULL DEFAULT 0,
	cached_tokens BIGINT NOT NULL DEFAULT 0,
	audio_seconds DOUBLE PRECISION NOT NULL DEFAULT 0,
	file_seconds  DOUBLE PRECISION NOT NULL DEFAULT 0
)`

const indexSQL = `CREATE INDEX IF NOT EXISTS ` + TableName + `_kind_time ON ` + TableName + ` (kind, observed_at)`

// PGStore is the PostgreSQL shadow store (the control database the gateway
// already opens for its placement fence).
type PGStore struct{ db *sql.DB }

// NewPGStore wraps db.
func NewPGStore(db *sql.DB) *PGStore { return &PGStore{db: db} }

// EnsureSchema creates the table and its index; both steps are idempotent and,
// at steady state, execute no DDL (a catalog read guards them).
func (s *PGStore) EnsureSchema(ctx context.Context) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("shadowmeter: no database")
	}
	var ready bool
	if err := s.db.QueryRowContext(ctx, `SELECT to_regclass('`+TableName+`') IS NOT NULL AND to_regclass('`+TableName+`_kind_time') IS NOT NULL`).Scan(&ready); err != nil {
		return fmt.Errorf("shadowmeter: read the catalog: %w", err)
	}
	if ready {
		return nil
	}
	for _, stmt := range []string{schemaSQL, indexSQL} {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			// Two processes creating at once lose one race; the other won.
			if !strings.Contains(err.Error(), "already exists") && !strings.Contains(err.Error(), "23505") && !strings.Contains(err.Error(), "42P07") {
				return fmt.Errorf("shadowmeter: create schema: %w", err)
			}
		}
	}
	return nil
}

// WriteBatch inserts events, ignoring any whose EventID is already stored.
func (s *PGStore) WriteBatch(ctx context.Context, events []Event) error {
	if len(events) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO `+TableName+` (event_id, kind, observed_at, subject, provider, model, engine, worker, input_tokens, output_tokens, cached_tokens, audio_seconds, file_seconds)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT (event_id) DO NOTHING`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, e := range events {
		e = e.Sanitized()
		if !ValidKind(e.Kind) {
			continue
		}
		if _, err := stmt.ExecContext(ctx, e.EventID, string(e.Kind), e.At, e.Subject, e.Provider, e.Model, e.Engine, e.Worker,
			e.InputTokens, e.OutputTokens, e.CachedTokens, e.AudioSeconds, e.FileSeconds); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Events reads the events observed in [from, to), oldest first. The report and
// the tests read it; nothing on a request path does.
func (s *PGStore) Events(ctx context.Context, from, to time.Time) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT event_id, kind, observed_at, subject, provider, model, engine, worker, input_tokens, output_tokens, cached_tokens, audio_seconds, file_seconds
		FROM `+TableName+` WHERE observed_at >= ? AND observed_at < ? ORDER BY observed_at, event_id`, from.UTC(), to.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var kind string
		if err := rows.Scan(&e.EventID, &kind, &e.At, &e.Subject, &e.Provider, &e.Model, &e.Engine, &e.Worker,
			&e.InputTokens, &e.OutputTokens, &e.CachedTokens, &e.AudioSeconds, &e.FileSeconds); err != nil {
			return nil, err
		}
		e.Kind = Kind(kind)
		e.At = e.At.UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// Totals sums the events observed in [from, to) by kind, provider, model and
// engine.
func (s *PGStore) Totals(ctx context.Context, from, to time.Time) ([]Total, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, provider, model, engine, COUNT(*), SUM(input_tokens), SUM(output_tokens), SUM(cached_tokens), SUM(audio_seconds), SUM(file_seconds)
		FROM `+TableName+` WHERE observed_at >= ? AND observed_at < ? GROUP BY kind, provider, model, engine ORDER BY kind, provider, model, engine`, from.UTC(), to.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Total
	for rows.Next() {
		var t Total
		var kind string
		if err := rows.Scan(&kind, &t.Provider, &t.Model, &t.Engine, &t.Calls, &t.InputTokens, &t.OutputTokens, &t.CachedTokens, &t.AudioSeconds, &t.FileSeconds); err != nil {
			return nil, err
		}
		t.Kind = Kind(kind)
		out = append(out, t)
	}
	return out, rows.Err()
}

// Total is a group of events summed.
type Total struct {
	Kind         Kind
	Provider     string
	Model        string
	Engine       string
	Calls        int64
	InputTokens  int64
	OutputTokens int64
	CachedTokens int64
	AudioSeconds float64
	FileSeconds  float64
}

// SumEvents groups events the way Totals does (for events read from a journal
// rather than the table).
func SumEvents(events []Event) []Total {
	type key struct {
		kind                    Kind
		provider, model, engine string
	}
	idx := map[key]int{}
	var out []Total
	for _, e := range events {
		k := key{e.Kind, e.Provider, e.Model, e.Engine}
		i, ok := idx[k]
		if !ok {
			i = len(out)
			idx[k] = i
			out = append(out, Total{Kind: e.Kind, Provider: e.Provider, Model: e.Model, Engine: e.Engine})
		}
		t := &out[i]
		t.Calls++
		t.InputTokens += e.InputTokens
		t.OutputTokens += e.OutputTokens
		t.CachedTokens += e.CachedTokens
		t.AudioSeconds += e.AudioSeconds
		t.FileSeconds += e.FileSeconds
	}
	sortTotals(out)
	return out
}
