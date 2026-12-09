package objectgraph

import (
	"context"
	"database/sql"
)

// The derived side tables of the paper redesign (ST5). They are not
// og_key_index families: a family is one value per object, and these tables
// hold several rows per record and rows folded across records (a resolve
// closes its target's forecast rows). They follow og_key_index's pattern
// where it fits: created empty at open, maintained in the transaction that
// writes the record (live, replay and the projector all reach the hook
// through Maintain and Drop), withdrawn on any failure, and trusted at open
// only through a mark bound to the projection head. The fold rules live in
// the store package, which knows the record types; this file is the hook and
// the names.

// The side table names. A derived table is not state: the witness extractors
// ignore every name in SideTableNames, as they ignore DerivedKeysTable.
const (
	NodeIndexTable       = "og_node_index"
	DeskTreeTable        = "og_desk_tree"
	TrustSumsTable       = "og_trust_sums"
	CommitmentLinksTable = "og_commitment_links"
	CaptureGraphedTable  = "og_capture_graphed"
	SideTableMarksTable  = "og_side_marks"
)

// SideTableNames lists every table of the side-table set, marks included.
func SideTableNames() []string {
	return []string{NodeIndexTable, DeskTreeTable, TrustSumsTable, CommitmentLinksTable, CaptureGraphedTable, SideTableMarksTable}
}

// SideTableTx is the part of *sql.Tx the fold needs: unlike DerivedKeyExecer
// it reads, because a record's rows depend on the rows already written.
type SideTableTx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// SideTables is what the store installs on the shared DerivedKeys: the
// maintenance of the side tables for the object kinds it folds.
type SideTables interface {
	// Maintain folds one object into the tables, after its og_objects upsert
	// and in the same transaction. It never fails the write: on any error it
	// withdraws the tables (they fall back to the scan paths and the next
	// rebuild restores them).
	Maintain(ctx context.Context, tx SideTableTx, canonicalID string, kind ObjectKind)
	// Withdraw is Maintain's answer for a writer that cannot read (its
	// executor is not a SideTableTx): the tables are not current.
	Withdraw(ctx context.Context, x DerivedKeyExecer, reason string)
	// Drop removes one object's rows, with the delete or rename of its row.
	Drop(ctx context.Context, tx SideTableTx, canonicalID string)
	// StampMarks binds the tables' mark to the head the transaction has just
	// written (or deletes it when the tables are not readable). head is the
	// store's fingerprint, "" when it has none.
	StampMarks(ctx context.Context, tx DerivedKeyTx, head string)
}

// SetSideTables installs the side-table maintenance. It is set once at open,
// before any writer.
func (d *DerivedKeys) SetSideTables(st SideTables) {
	if d != nil {
		d.side.Store(&st)
	}
}

func (d *DerivedKeys) sideTables() SideTables {
	if d == nil {
		return nil
	}
	if p := d.side.Load(); p != nil {
		return *p
	}
	return nil
}

// HeadFingerprint is the store's projection head fingerprint read inside q's
// transaction, "" when the store has none or no binding was made.
func (d *DerivedKeys) HeadFingerprint(ctx context.Context, q DerivedKeyTx) (string, error) {
	return d.headFingerprint(ctx, q)
}
