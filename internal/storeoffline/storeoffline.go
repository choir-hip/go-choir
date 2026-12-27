// Package storeoffline measures an isolated, sealed copy of a computer's
// SQLite state file. It is a read-only diagnostic, not a runtime reader and
// not a migration tool.
//
// The input contract is strict: one regular SQLite file with no -wal, -shm or
// -journal sidecar beside it. The file is opened read-only and immutable, in
// one read-only transaction, and its device, inode, size and modification time
// must be the same before and after the reading. Anything else is refused: an
// active or interrupted copy is not a sealed snapshot.
//
// The report reconciles the file's pages exactly:
//
//	table b-tree pages + index b-tree pages + table overflow pages +
//	index overflow pages + freelist pages + other pages = page_count
//
// where "other" is whatever dbstat does not attribute (pointer-map and
// lock-byte pages, for example), and the same sum is given in bytes. Within
// attributed pages it also reports payload, unused and cell-overhead bytes.
// Unlike internal/storetables' live reading, there is no budget, no share and
// no 15 s per-tree cap: every tree must finish or the reading fails. Unlike
// internal/storecomposition's live reading, every count is from one snapshot,
// and a cancelled, interrupted, partial or changed-file reading returns an
// error and no report.
//
// Per-kind numbers are logical payload estimates (stored column bytes only),
// never physical kind sizes. One reading cannot show growth; a second reading
// at another head is required. No row content, metadata text, body, title or
// secret is copied into the report: only counts, byte lengths, schema
// identifiers and validated kind labels.
package storeoffline

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/storecomposition"
	"github.com/yusefmosiah/go-choir/internal/storetables"
)

// StateComplete is the only report state Run returns. Incomplete readings are
// errors, not reports.
const StateComplete = "complete"

// Scope says what the report measures and leaves out.
const Scope = "one isolated sealed SQLite main database file only, in one read-only immutable transaction: physical page accounting for every table and index tree (including overflow), freelist and unattributed pages, and logical stored-column payload estimates per table and per kind; no sidecar, WAL, journal or telemetry partition; no row content; one reading, never growth"

// ReadingNotes are fixed statements about what the numbers mean.
var ReadingNotes = []string{
	"physical table/index bytes are page allocations including overflow; they are not a kind's size",
	"logical per-kind payload counts stored column bytes only: no page, cell or index overhead",
	"one reading cannot measure growth or a trend; take another at a different snapshot head",
	"no row content, metadata, body or key is copied into this report; only schema names, counts and sizes",
	"every tree is complete and the physical page reconciliation is exact; there are no floors",
}

// Unclassified is the vocabulary for facts not yet classified.
const Unclassified = "unclassified"

// Options configures one offline reading.
type Options struct {
	// Path is the sealed SQLite copy. Required.
	Path string
	// SnapshotID names the sealed snapshot the copy came from. Required.
	SnapshotID string
	// ExpectedHeadSequence and ExpectedHead, when set, must match the store's
	// recorded projection head. ExpectedComputerID likewise checks identity.
	ExpectedHeadSequence uint64
	ExpectedHead         string
	ExpectedComputerID   string
	// Now is the clock (tests). Nil means time.Now.
	Now func() time.Time
	// BatchRows bounds row batches in the logical walks (default 2000).
	BatchRows int
}

// Report is the complete result of one successful reading.
type Report struct {
	SchemaVersion int      `json:"schema_version"`
	State         string   `json:"state"`
	Snapshot      Snapshot `json:"snapshot"`
	Bounds        Bounds   `json:"bounds"`
	Scope         string   `json:"scope"`
	ReadingNotes  []string `json:"reading_notes"`
	Physical      Physical `json:"physical"`
	Logical       Logical  `json:"logical"`
}

// Snapshot identifies the copy and the projection head recorded inside it.
type Snapshot struct {
	ID                        string    `json:"id"`
	ComputerID                string    `json:"computer_id"`
	HeadSequence              uint64    `json:"head_sequence"`
	CanonicalEventHead        string    `json:"canonical_event_head"`
	DesiredEventHead          string    `json:"desired_event_head,omitempty"`
	EffectiveEventHead        string    `json:"effective_event_head,omitempty"`
	ReducerVersion            int       `json:"reducer_version"`
	CredentialRevocationEpoch uint64    `json:"credential_revocation_epoch,omitempty"`
	File                      FileStamp `json:"file"`
}

// FileStamp identifies the exact file measured.
type FileStamp struct {
	Device     uint64    `json:"device,omitempty"`
	Inode      uint64    `json:"inode,omitempty"`
	Bytes      int64     `json:"bytes"`
	ModifiedAt time.Time `json:"modified_at"`
}

// Bounds records the limits of this reading and the generation used.
type Bounds struct {
	StartedAt        time.Time `json:"started_at"`
	FinishedAt       time.Time `json:"finished_at"`
	ElapsedMillis    int64     `json:"elapsed_ms"`
	Deadline         time.Time `json:"deadline,omitempty"`
	PerTreeCapMillis int64     `json:"per_tree_cap_millis"`
	ReadTransaction  string    `json:"read_transaction"`
	Complete         bool      `json:"complete"`
	InputUnchanged   bool      `json:"input_unchanged"`
	SidecarsAbsent   bool      `json:"sidecars_absent"`
	BatchRows        int       `json:"batch_rows"`
}

// Physical is the page accounting of the file.
type Physical struct {
	PageSize           int64                    `json:"page_size"`
	PageCount          int64                    `json:"page_count"`
	FileBytes          int64                    `json:"file_bytes"`
	StatBytes          int64                    `json:"stat_bytes"`
	AutoVacuum         int64                    `json:"auto_vacuum"`
	FreelistPages      int64                    `json:"freelist_pages"`
	FreelistBytes      int64                    `json:"freelist_bytes"`
	AttributedPages    int64                    `json:"attributed_pages"`
	AttributedBytes    int64                    `json:"attributed_bytes"`
	TableBTreePages    int64                    `json:"table_btree_pages"`
	TableBTreeBytes    int64                    `json:"table_btree_bytes"`
	IndexBTreePages    int64                    `json:"index_btree_pages"`
	IndexBTreeBytes    int64                    `json:"index_btree_bytes"`
	TableOverflowPages int64                    `json:"table_overflow_pages"`
	TableOverflowBytes int64                    `json:"table_overflow_bytes"`
	IndexOverflowPages int64                    `json:"index_overflow_pages"`
	IndexOverflowBytes int64                    `json:"index_overflow_bytes"`
	PayloadBytes       int64                    `json:"payload_bytes"`
	UnusedBytes        int64                    `json:"unused_bytes"`
	CellOverheadBytes  int64                    `json:"cell_overhead_bytes"`
	OtherPages         int64                    `json:"other_pages"`
	OtherBytes         int64                    `json:"other_bytes"`
	Reconciliation     Reconciliation           `json:"reconciliation"`
	Trees              []storetables.Tree       `json:"trees"`
	Tables             []storetables.TableTotal `json:"tables"`
	TableBreakdown     []TablePhysical          `json:"table_breakdown"`
}

// Reconciliation is the exact page and byte sum of the file.
type Reconciliation struct {
	PageCount          int64 `json:"page_count"`
	TableBTreePages    int64 `json:"table_btree_pages"`
	IndexBTreePages    int64 `json:"index_btree_pages"`
	TableOverflowPages int64 `json:"table_overflow_pages"`
	IndexOverflowPages int64 `json:"index_overflow_pages"`
	FreelistPages      int64 `json:"freelist_pages"`
	OtherPages         int64 `json:"other_pages"`
	SumPages           int64 `json:"sum_pages"`
	FileBytes          int64 `json:"file_bytes"`
	SumBytes           int64 `json:"sum_bytes"`
	Exact              bool  `json:"exact"`
}

// TablePhysical splits one table's physical pages into its own b-tree,
// indexes, and overflow.
type TablePhysical struct {
	Table         string `json:"table"`
	TablePages    int64  `json:"table_pages"`
	IndexPages    int64  `json:"index_pages"`
	OverflowPages int64  `json:"overflow_pages"`
	TableBytes    int64  `json:"table_bytes"`
	IndexBytes    int64  `json:"index_bytes"`
	OverflowBytes int64  `json:"overflow_bytes"`
	TotalBytes    int64  `json:"total_bytes"`
	Indexes       int    `json:"indexes"`
	Rows          int64  `json:"rows"`
	Complete      bool   `json:"complete"`
}

// Logical holds logical payload estimates: stored column bytes only.
type Logical struct {
	Tables    []storecomposition.TableStat `json:"tables"`
	Objects   *LogicalObjects              `json:"objects,omitempty"`
	Events    *LogicalObjects              `json:"events,omitempty"`
	RunMemory *storecomposition.RunMemory  `json:"run_memory,omitempty"`
}

// LogicalObjects is a header table joined to its body table by kind.
type LogicalObjects struct {
	HeaderTable string        `json:"header_table"`
	BodyTable   string        `json:"body_table"`
	Complete    bool          `json:"complete"`
	Kinds       []LogicalKind `json:"kinds"`
	Total       LogicalKind   `json:"total"`
	Note        string        `json:"note"`
}

// LogicalKind is one kind's logical payload estimate. Bytes are stored column
// bytes, not pages.
type LogicalKind struct {
	Kind                string `json:"kind"`
	Objects             int64  `json:"objects"`
	Current             int64  `json:"current"`
	Superseded          int64  `json:"superseded"`
	Tombstoned          int64  `json:"tombstoned"`
	HeaderBytes         int64  `json:"header_bytes"`
	BodyCount           int64  `json:"body_count"`
	BodyBytes           int64  `json:"body_bytes"`
	BodyMin             int64  `json:"body_min"`
	BodyMax             int64  `json:"body_max"`
	BodyMedianAtMost    int64  `json:"body_median_at_most"`
	LogicalPayloadBytes int64  `json:"logical_payload_bytes"`
	CurrentBytes        int64  `json:"current_bytes"`
	SupersededBytes     int64  `json:"superseded_bytes"`
	TombstonedBytes     int64  `json:"tombstoned_bytes"`
}

const logicalNote = "logical payload is stored column bytes only (text/blob length, integer/real 8, null 0); it is not physical page or index size; body bytes are joined to the header row"

// Run performs one complete offline reading of a sealed SQLite copy.
func Run(ctx context.Context, opts Options) (*Report, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	batch := opts.BatchRows
	if batch <= 0 {
		batch = 2000
	}
	snapshotID := strings.TrimSpace(opts.SnapshotID)
	if snapshotID == "" {
		return nil, errors.New("storeoffline: snapshot id is required")
	}
	if strings.ContainsAny(snapshotID, "\r\n") || len(snapshotID) > 256 {
		return nil, errors.New("storeoffline: snapshot id is not a valid label")
	}
	path, abs, before, err := validatePath(opts.Path)
	if err != nil {
		return nil, err
	}
	if err := checkNoSidecars(path); err != nil {
		return nil, err
	}
	started := now().UTC()
	deadline, hasDeadline := ctx.Deadline()

	db, err := sql.Open("sqlite", sealedDSN(abs))
	if err != nil {
		return nil, fmt.Errorf("storeoffline: open: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("storeoffline: open sealed copy: %w", err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA query_only = ON`); err != nil {
		return nil, fmt.Errorf("storeoffline: set query_only: %w", err)
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("storeoffline: begin read-only transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	reading, err := storetables.ReadComplete(ctx, tx)
	if err != nil {
		return nil, fmt.Errorf("storeoffline: complete physical reading: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snapshot, err := readSnapshotHead(ctx, tx, snapshotID, before)
	if err != nil {
		return nil, err
	}
	if err := checkExpected(snapshot, opts); err != nil {
		return nil, err
	}
	physical, err := buildPhysical(reading, before)
	if err != nil {
		return nil, err
	}
	logical, err := collectLogical(ctx, tx, started, batch)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("storeoffline: finish read transaction: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	after, err := os.Lstat(abs)
	if err != nil {
		return nil, fmt.Errorf("storeoffline: restat: %w", err)
	}
	if !sameFile(before, after) {
		return nil, errors.New("storeoffline: input file changed during reading")
	}
	if err := checkNoSidecars(path); err != nil {
		return nil, err
	}
	finished := now().UTC()
	bounds := Bounds{
		StartedAt:        started,
		FinishedAt:       finished,
		ElapsedMillis:    finished.Sub(started).Milliseconds(),
		PerTreeCapMillis: 0,
		ReadTransaction:  "single read-only immutable transaction",
		Complete:         true,
		InputUnchanged:   true,
		SidecarsAbsent:   true,
		BatchRows:        batch,
	}
	if hasDeadline {
		bounds.Deadline = deadline.UTC()
	}
	return &Report{
		SchemaVersion: 1,
		State:         StateComplete,
		Snapshot:      snapshot,
		Bounds:        bounds,
		Scope:         Scope,
		ReadingNotes:  append([]string(nil), ReadingNotes...),
		Physical:      physical,
		Logical:       logical,
	}, nil
}

func validatePath(p string) (string, string, os.FileInfo, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", "", nil, errors.New("storeoffline: db path is required")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", "", nil, fmt.Errorf("storeoffline: resolve path: %w", err)
	}
	fi, err := os.Lstat(abs)
	if err != nil {
		return "", "", nil, fmt.Errorf("storeoffline: stat input: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return "", "", nil, errors.New("storeoffline: input must be a regular file, not a symlink")
	}
	if !fi.Mode().IsRegular() {
		return "", "", nil, errors.New("storeoffline: input must be a regular file")
	}
	if fi.Size() <= 0 {
		return "", "", nil, errors.New("storeoffline: input is empty")
	}
	return p, abs, fi, nil
}

func checkNoSidecars(path string) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_, err := os.Lstat(path + suffix)
		if err == nil {
			return fmt.Errorf("storeoffline: sidecar %s is present; give an isolated sealed copy", suffix)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("storeoffline: check sidecar %s: %w", suffix, err)
		}
	}
	return nil
}

func sealedDSN(abs string) string {
	u := url.URL{Scheme: "file", Path: abs}
	q := url.Values{}
	q.Set("mode", "ro")
	q.Set("immutable", "1")
	q.Set("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()
	return u.String()
}

func readSnapshotHead(ctx context.Context, tx *sql.Tx, snapshotID string, before os.FileInfo) (Snapshot, error) {
	rows, err := tx.QueryContext(ctx, `SELECT computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, reducer_version, credential_revocation_epoch FROM computer_event_projection_heads ORDER BY computer_id`)
	if err != nil {
		return Snapshot{}, fmt.Errorf("storeoffline: read projection head: %w", err)
	}
	defer rows.Close()
	type headRow struct {
		computer                      string
		sequence                      uint64
		canonical, desired, effective string
		reducerVersion                int
		credentialRevocationEpoch     uint64
	}
	var heads []headRow
	for rows.Next() {
		var h headRow
		if err := rows.Scan(&h.computer, &h.sequence, &h.canonical, &h.desired, &h.effective, &h.reducerVersion, &h.credentialRevocationEpoch); err != nil {
			return Snapshot{}, fmt.Errorf("storeoffline: scan projection head: %w", err)
		}
		heads = append(heads, h)
	}
	if err := rows.Err(); err != nil {
		return Snapshot{}, fmt.Errorf("storeoffline: read projection head: %w", err)
	}
	if len(heads) != 1 {
		return Snapshot{}, fmt.Errorf("storeoffline: expected exactly one projection head row, found %d", len(heads))
	}
	h := heads[0]
	if strings.TrimSpace(h.computer) == "" || strings.TrimSpace(h.canonical) == "" {
		return Snapshot{}, errors.New("storeoffline: projection head row has no computer or canonical head")
	}
	dev, ino := sysIdentity(before)
	return Snapshot{
		ID:                        snapshotID,
		ComputerID:                h.computer,
		HeadSequence:              h.sequence,
		CanonicalEventHead:        h.canonical,
		DesiredEventHead:          h.desired,
		EffectiveEventHead:        h.effective,
		ReducerVersion:            h.reducerVersion,
		CredentialRevocationEpoch: h.credentialRevocationEpoch,
		File: FileStamp{
			Device:     dev,
			Inode:      ino,
			Bytes:      before.Size(),
			ModifiedAt: before.ModTime().UTC(),
		},
	}, nil
}

func checkExpected(s Snapshot, opts Options) error {
	if want := strings.TrimSpace(opts.ExpectedComputerID); want != "" && s.ComputerID != want {
		return fmt.Errorf("storeoffline: snapshot computer %q is not expected %q", s.ComputerID, want)
	}
	if want := opts.ExpectedHeadSequence; want != 0 && s.HeadSequence != want {
		return fmt.Errorf("storeoffline: snapshot head sequence %d is not expected %d", s.HeadSequence, want)
	}
	if want := strings.TrimSpace(opts.ExpectedHead); want != "" && s.CanonicalEventHead != want {
		return fmt.Errorf("storeoffline: snapshot canonical head %q is not expected %q", s.CanonicalEventHead, want)
	}
	return nil
}

func buildPhysical(reading *storetables.Reading, fi os.FileInfo) (Physical, error) {
	if reading == nil {
		return Physical{}, errors.New("storeoffline: no physical reading")
	}
	h := reading.Header
	if h.Error != "" {
		return Physical{}, fmt.Errorf("storeoffline: physical header error: %s", h.Error)
	}
	if h.PageSize <= 0 || h.PageCount <= 0 || h.FreelistCount < 0 {
		return Physical{}, errors.New("storeoffline: invalid SQLite page header")
	}
	fileBytes := h.PageCount * h.PageSize
	if h.FileBytes != fileBytes || h.FreeBytes != h.FreelistCount*h.PageSize {
		return Physical{}, errors.New("storeoffline: SQLite header accounting does not add up")
	}
	if fi.Size() != fileBytes {
		return Physical{}, fmt.Errorf("storeoffline: file size %d differs from header page geometry %d", fi.Size(), fileBytes)
	}
	p := Physical{
		PageSize:      h.PageSize,
		PageCount:     h.PageCount,
		FileBytes:     fileBytes,
		StatBytes:     fi.Size(),
		AutoVacuum:    h.AutoVacuum,
		FreelistPages: h.FreelistCount,
		FreelistBytes: h.FreeBytes,
		Trees:         append([]storetables.Tree(nil), reading.Trees...),
		Tables:        append([]storetables.TableTotal(nil), reading.Tables...),
	}
	type acc struct {
		tablePages, indexPages, overflowPages int64
		tableBytes, indexBytes, overflowBytes int64
		indexes                               int
		rows                                  int64
		complete                              bool
	}
	byTable := map[string]*acc{}
	for _, tr := range reading.Trees {
		if !tr.Complete {
			return Physical{}, fmt.Errorf("storeoffline: tree %q is not complete", tr.Name)
		}
		btree := tr.LeafPages + tr.InternalPages
		overflow := tr.OverflowPages
		pages := btree + overflow
		if pages*h.PageSize != tr.Bytes {
			return Physical{}, fmt.Errorf("storeoffline: tree %q bytes %d do not match %d pages at %d", tr.Name, tr.Bytes, pages, h.PageSize)
		}
		a := byTable[tr.Table]
		if a == nil {
			a = &acc{complete: true}
			byTable[tr.Table] = a
		}
		if tr.Type == "table" {
			p.TableBTreePages += btree
			p.TableBTreeBytes += btree * h.PageSize
			p.TableOverflowPages += overflow
			p.TableOverflowBytes += overflow * h.PageSize
			a.tablePages += btree
			a.tableBytes += btree * h.PageSize
			a.overflowPages += overflow
			a.overflowBytes += overflow * h.PageSize
			a.rows = tr.Rows
		} else {
			p.IndexBTreePages += btree
			p.IndexBTreeBytes += btree * h.PageSize
			p.IndexOverflowPages += overflow
			p.IndexOverflowBytes += overflow * h.PageSize
			a.indexPages += btree
			a.indexBytes += btree * h.PageSize
			a.overflowPages += overflow
			a.overflowBytes += overflow * h.PageSize
			a.indexes++
		}
		a.complete = a.complete && tr.Complete
		p.PayloadBytes += tr.PayloadBytes
		p.UnusedBytes += tr.UnusedBytes
	}
	p.AttributedPages = p.TableBTreePages + p.IndexBTreePages + p.TableOverflowPages + p.IndexOverflowPages
	p.AttributedBytes = p.AttributedPages * h.PageSize
	if p.AttributedBytes != p.TableBTreeBytes+p.IndexBTreeBytes+p.TableOverflowBytes+p.IndexOverflowBytes {
		return Physical{}, errors.New("storeoffline: attributed byte categories disagree")
	}
	p.CellOverheadBytes = p.AttributedBytes - p.PayloadBytes - p.UnusedBytes
	if p.CellOverheadBytes < 0 {
		return Physical{}, errors.New("storeoffline: dbstat payload and unused exceed attributed bytes")
	}
	p.OtherPages = h.PageCount - p.AttributedPages - h.FreelistCount
	if p.OtherPages < 0 {
		return Physical{}, errors.New("storeoffline: trees and freelist exceed page_count")
	}
	p.OtherBytes = p.OtherPages * h.PageSize
	if p.OtherBytes != reading.UnattributedBytes {
		return Physical{}, fmt.Errorf("storeoffline: unattributed bytes %d disagree with page geometry %d", reading.UnattributedBytes, p.OtherBytes)
	}
	sumPages := p.TableBTreePages + p.IndexBTreePages + p.TableOverflowPages + p.IndexOverflowPages + p.FreelistPages + p.OtherPages
	sumBytes := p.TableBTreeBytes + p.IndexBTreeBytes + p.TableOverflowBytes + p.IndexOverflowBytes + p.FreelistBytes + p.OtherBytes
	exact := sumPages == h.PageCount && sumBytes == p.FileBytes
	if !exact {
		return Physical{}, fmt.Errorf("storeoffline: reconciliation failed: pages %d != %d or bytes %d != %d", sumPages, h.PageCount, sumBytes, p.FileBytes)
	}
	p.Reconciliation = Reconciliation{
		PageCount:          h.PageCount,
		TableBTreePages:    p.TableBTreePages,
		IndexBTreePages:    p.IndexBTreePages,
		TableOverflowPages: p.TableOverflowPages,
		IndexOverflowPages: p.IndexOverflowPages,
		FreelistPages:      p.FreelistPages,
		OtherPages:         p.OtherPages,
		SumPages:           sumPages,
		FileBytes:          p.FileBytes,
		SumBytes:           sumBytes,
		Exact:              exact,
	}
	order := make([]string, 0, len(byTable))
	for name := range byTable {
		order = append(order, name)
	}
	sort.Strings(order)
	for _, name := range order {
		a := byTable[name]
		p.TableBreakdown = append(p.TableBreakdown, TablePhysical{
			Table:         name,
			TablePages:    a.tablePages,
			IndexPages:    a.indexPages,
			OverflowPages: a.overflowPages,
			TableBytes:    a.tableBytes,
			IndexBytes:    a.indexBytes,
			OverflowBytes: a.overflowBytes,
			TotalBytes:    a.tableBytes + a.indexBytes + a.overflowBytes,
			Indexes:       a.indexes,
			Rows:          a.rows,
			Complete:      a.complete,
		})
	}
	return p, nil
}
