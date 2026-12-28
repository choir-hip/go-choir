// Package isolatedmigration runs a storage migration only on a disposable
// copy of a sealed SQLite store, proves the source was untouched, records
// logical fingerprints before and after, and rolls the working copy back to
// the exact original bytes. It deletes nothing: the pristine original copy,
// migration evidence and any rolled-back sidecars are kept. This is the
// repeatable shape for an isolated migration and rollback test; it activates
// no production cutover.
package isolatedmigration

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const SchemaName = "choir.isolated-migration.v1"

var (
	ErrSealedInput   = errors.New("isolated migration: input is not a sealed regular SQLite file")
	ErrWorkspace     = errors.New("isolated migration: workspace already exists or is unsafe")
	ErrSourceChanged = errors.New("isolated migration: source changed during operation")
	ErrRollback      = errors.New("isolated migration: rollback refused")
)

type Receipt struct {
	Schema                string     `json:"schema"`
	MigrationName         string     `json:"migration_name"`
	SourcePath            string     `json:"source_path"`
	SourceSHA256          string     `json:"source_sha256"`
	OriginalSHA256        string     `json:"original_sha256"`
	WorkingSHA256Before   string     `json:"working_sha256_before"`
	WorkingSHA256After    string     `json:"working_sha256_after,omitempty"`
	BeforeFingerprint     string     `json:"before_fingerprint"`
	AfterFingerprint      string     `json:"after_fingerprint,omitempty"`
	BeforeTables          int        `json:"before_tables"`
	AfterTables           int        `json:"after_tables,omitempty"`
	BeforeRows            int64      `json:"before_rows"`
	AfterRows             int64      `json:"after_rows,omitempty"`
	Status                string     `json:"status"`
	Error                 string     `json:"error,omitempty"`
	StartedAt             time.Time  `json:"started_at"`
	FinishedAt            time.Time  `json:"finished_at"`
	RolledBackAt          *time.Time `json:"rolled_back_at,omitempty"`
	RolledBackSHA256      string     `json:"rolled_back_sha256,omitempty"`
	RolledBackFingerprint string     `json:"rolled_back_fingerprint,omitempty"`
	EvidenceDir           string     `json:"evidence_dir,omitempty"`
}

type Workspace struct {
	Dir          string
	SourcePath   string
	SourceSHA256 string
	OriginalPath string
	WorkingPath  string
	ReceiptPath  string
	EvidenceDir  string
}

type LogicalFingerprint struct {
	SHA256 string `json:"sha256"`
	Tables int    `json:"tables"`
	Rows   int64  `json:"rows"`
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checkSealedSource(path string) (os.FileInfo, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("%w: path required", ErrSealedInput)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSealedInput, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() || fi.Size() <= 0 {
		return nil, fmt.Errorf("%w: not a non-empty regular file", ErrSealedInput)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); err == nil {
			return nil, fmt.Errorf("%w: sidecar %s present; provide an isolated sealed copy", ErrSealedInput, suffix)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return fi, nil
}

func copyAtomic(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".copy-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(name)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		return err
	}
	if err := os.Rename(name, dst); err != nil {
		return err
	}
	ok = true
	return nil
}

// Prepare copies a sealed source store into a fresh isolated workspace:
// original/state.db is the pristine copy and working/state.db is the copy a
// migration may change. The source is never opened for writing.
func Prepare(sourcePath, workspaceDir string) (*Workspace, error) {
	absSource, err := filepath.Abs(strings.TrimSpace(sourcePath))
	if err != nil {
		return nil, err
	}
	before, err := checkSealedSource(absSource)
	if err != nil {
		return nil, err
	}
	wsDir, err := filepath.Abs(strings.TrimSpace(workspaceDir))
	if err != nil {
		return nil, err
	}
	if wsDir == "" || wsDir == string(filepath.Separator) {
		return nil, fmt.Errorf("%w: workspace path invalid", ErrWorkspace)
	}
	if _, err := os.Lstat(wsDir); err == nil {
		return nil, fmt.Errorf("%w: %s exists", ErrWorkspace, wsDir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(wsDir, 0o750); err != nil {
		return nil, err
	}
	ws := &Workspace{
		Dir: wsDir, SourcePath: absSource,
		OriginalPath: filepath.Join(wsDir, "original", "state.db"),
		WorkingPath:  filepath.Join(wsDir, "working", "state.db"),
		ReceiptPath:  filepath.Join(wsDir, "receipt.json"),
		EvidenceDir:  filepath.Join(wsDir, "evidence"),
	}
	if err := copyAtomic(absSource, ws.OriginalPath, 0o440); err != nil {
		return nil, err
	}
	if err := copyAtomic(ws.OriginalPath, ws.WorkingPath, 0o640); err != nil {
		return nil, err
	}
	sourceSHA, err := fileSHA256(absSource)
	if err != nil {
		return nil, err
	}
	origSHA, err := fileSHA256(ws.OriginalPath)
	if err != nil {
		return nil, err
	}
	workSHA, err := fileSHA256(ws.WorkingPath)
	if err != nil {
		return nil, err
	}
	after, err := os.Lstat(absSource)
	if err != nil {
		return nil, err
	}
	if !before.ModTime().Equal(after.ModTime()) || before.Size() != after.Size() || sourceSHA != origSHA || sourceSHA != workSHA {
		return nil, fmt.Errorf("%w: input changed while isolating", ErrSourceChanged)
	}
	ws.SourceSHA256 = sourceSHA
	return ws, nil
}

// Fingerprint computes a deterministic logical digest of every non-internal
// table and row. It reads values only; no row text is returned or retained.
func Fingerprint(ctx context.Context, dbPath string) (LogicalFingerprint, error) {
	absolute, err := filepath.Abs(dbPath)
	if err != nil {
		return LogicalFingerprint{}, err
	}
	uri := url.URL{Scheme: "file", Path: absolute, RawQuery: "mode=ro&_pragma=query_only(1)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return LogicalFingerprint{}, err
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return LogicalFingerprint{}, err
	}
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return LogicalFingerprint{}, err
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return LogicalFingerprint{}, err
		}
		names = append(names, name)
	}
	if err := rows.Close(); err != nil {
		return LogicalFingerprint{}, err
	}
	sort.Strings(names)
	h := sha256.New()
	write := func(s string) { fmt.Fprintf(h, "%d:%s\n", len(s), s) }
	fp := LogicalFingerprint{Tables: len(names)}
	for _, name := range names {
		write("table:" + name)
		cols, err := tableColumns(ctx, db, name)
		if err != nil {
			return LogicalFingerprint{}, err
		}
		for _, c := range cols {
			write("col:" + c)
		}
		if len(cols) == 0 {
			continue
		}
		quoted := make([]string, len(cols))
		for i, c := range cols {
			quoted[i] = quoteIdent(c)
		}
		order := "rowid"
		if tableIsWithoutRowid(ctx, db, name) {
			order = strings.Join(quoted, ",")
		}
		q := `SELECT ` + strings.Join(quoted, ",") + ` FROM ` + quoteIdent(name) + ` ORDER BY ` + order
		rs, err := db.QueryContext(ctx, q)
		if err != nil {
			return LogicalFingerprint{}, fmt.Errorf("fingerprint %s: %w", name, err)
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		for rs.Next() {
			if err := rs.Scan(ptrs...); err != nil {
				rs.Close()
				return LogicalFingerprint{}, err
			}
			fp.Rows++
			for _, v := range vals {
				write(fmt.Sprintf("%T:%v", v, v))
			}
		}
		if err := rs.Err(); err != nil {
			rs.Close()
			return LogicalFingerprint{}, err
		}
		rs.Close()
	}
	fp.SHA256 = hex.EncodeToString(h.Sum(nil))
	return fp, nil
}

func tableColumns(ctx context.Context, db *sql.DB, table string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT name, hidden FROM pragma_table_xinfo(?)`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		var hidden int
		if err := rows.Scan(&name, &hidden); err != nil {
			return nil, err
		}
		if hidden != 0 && hidden != 3 {
			continue
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func tableIsWithoutRowid(ctx context.Context, db *sql.DB, table string) bool {
	var sqlText string
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(sql,'') FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&sqlText); err != nil {
		return false
	}
	return strings.Contains(strings.ToUpper(sqlText), "WITHOUT ROWID")
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// MigrationFunc changes only workingPath.
type MigrationFunc func(ctx context.Context, workingPath string) error

func writeReceipt(path string, r Receipt) error {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(path, raw)
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".receipt-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o640); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// Apply runs migration on the isolated working copy and records a receipt.
// The source and pristine original are verified unchanged. A migration error
// is recorded as failed and returned; the working copy and evidence stay for
// rollback/inspection.
func Apply(ctx context.Context, ws *Workspace, name string, migration MigrationFunc) (Receipt, error) {
	if ws == nil {
		return Receipt{}, errors.New("isolated migration: nil workspace")
	}
	if migration == nil {
		return Receipt{}, errors.New("isolated migration: migration function required")
	}
	started := time.Now().UTC()
	sourceSHA, err := fileSHA256(ws.SourcePath)
	if err != nil {
		return Receipt{}, err
	}
	origSHA, err := fileSHA256(ws.OriginalPath)
	if err != nil {
		return Receipt{}, err
	}
	workSHA, err := fileSHA256(ws.WorkingPath)
	if err != nil {
		return Receipt{}, err
	}
	if sourceSHA != ws.SourceSHA256 || origSHA != ws.SourceSHA256 || workSHA != ws.SourceSHA256 {
		return Receipt{}, fmt.Errorf("%w: source/original/working hashes differ before migration", ErrSourceChanged)
	}
	before, err := Fingerprint(ctx, ws.WorkingPath)
	if err != nil {
		return Receipt{}, err
	}
	r := Receipt{
		Schema: SchemaName, MigrationName: name, SourcePath: ws.SourcePath,
		SourceSHA256: ws.SourceSHA256, OriginalSHA256: origSHA,
		WorkingSHA256Before: workSHA, BeforeFingerprint: before.SHA256,
		BeforeTables: before.Tables, BeforeRows: before.Rows, StartedAt: started,
	}
	err = migration(ctx, ws.WorkingPath)
	// Verify the source and pristine original never changed.
	if afterSource, serr := fileSHA256(ws.SourcePath); serr != nil || afterSource != ws.SourceSHA256 {
		r.Status = "failed"
		r.Error = "source changed during migration"
		r.FinishedAt = time.Now().UTC()
		_ = writeReceipt(ws.ReceiptPath, r)
		return r, fmt.Errorf("%w: source changed during migration", ErrSourceChanged)
	}
	if afterOrig, oerr := fileSHA256(ws.OriginalPath); oerr != nil || afterOrig != ws.SourceSHA256 {
		r.Status = "failed"
		r.Error = "pristine original changed during migration"
		r.FinishedAt = time.Now().UTC()
		_ = writeReceipt(ws.ReceiptPath, r)
		return r, fmt.Errorf("%w: pristine original changed during migration", ErrSourceChanged)
	}
	if err != nil {
		r.Status = "failed"
		r.Error = err.Error()
		if sha, herr := fileSHA256(ws.WorkingPath); herr == nil {
			r.WorkingSHA256After = sha
		}
		if fp, ferr := Fingerprint(ctx, ws.WorkingPath); ferr == nil {
			r.AfterFingerprint = fp.SHA256
			r.AfterTables = fp.Tables
			r.AfterRows = fp.Rows
		}
		r.FinishedAt = time.Now().UTC()
		_ = writeReceipt(ws.ReceiptPath, r)
		return r, err
	}
	after, err := Fingerprint(ctx, ws.WorkingPath)
	if err != nil {
		r.Status = "failed"
		r.Error = "fingerprint after migration: " + err.Error()
		r.FinishedAt = time.Now().UTC()
		_ = writeReceipt(ws.ReceiptPath, r)
		return r, err
	}
	afterSHA, err := fileSHA256(ws.WorkingPath)
	if err != nil {
		return Receipt{}, err
	}
	r.Status = "applied"
	r.FinishedAt = time.Now().UTC()
	r.WorkingSHA256After = afterSHA
	r.AfterFingerprint = after.SHA256
	r.AfterTables = after.Tables
	r.AfterRows = after.Rows
	if err := writeReceipt(ws.ReceiptPath, r); err != nil {
		return Receipt{}, err
	}
	return r, nil
}

// ReadReceipt loads a receipt strictly.
func ReadReceipt(path string) (Receipt, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Receipt{}, err
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	var r Receipt
	if err := dec.Decode(&r); err != nil {
		return Receipt{}, err
	}
	if r.Schema != SchemaName {
		return Receipt{}, fmt.Errorf("isolated migration: unsupported receipt schema %q", r.Schema)
	}
	return r, nil
}

// Rollback restores the working copy to the exact pristine original bytes and
// verifies hash and logical fingerprint. It does not delete the source, the
// original backup or migration evidence; sidecars left by the migration are
// moved into evidence/rolled-back-sidecars. A corrupt original or changed
// original is refused, leaving the working copy untouched.
func Rollback(ctx context.Context, ws *Workspace) (Receipt, error) {
	if ws == nil {
		return Receipt{}, errors.New("isolated migration: nil workspace")
	}
	r, err := ReadReceipt(ws.ReceiptPath)
	if err != nil {
		return Receipt{}, err
	}
	if r.Status == "rolled_back" {
		return r, nil
	}
	if r.SourceSHA256 != ws.SourceSHA256 {
		return Receipt{}, fmt.Errorf("%w: receipt source hash does not match workspace", ErrRollback)
	}
	origSHA, err := fileSHA256(ws.OriginalPath)
	if err != nil {
		return Receipt{}, fmt.Errorf("%w: pristine original unreadable: %v", ErrRollback, err)
	}
	if origSHA != r.OriginalSHA256 {
		return Receipt{}, fmt.Errorf("%w: pristine original hash changed", ErrRollback)
	}
	sourceSHA, err := fileSHA256(ws.SourcePath)
	if err != nil {
		return Receipt{}, fmt.Errorf("%w: source unreadable: %v", ErrRollback, err)
	}
	if sourceSHA != r.SourceSHA256 {
		return Receipt{}, fmt.Errorf("%w: source changed since preparation", ErrRollback)
	}
	// Stage the replacement before detaching any journal. If a later
	// rename fails, put already moved journals back in reverse order.
	tmp := ws.WorkingPath + ".rollback.tmp"
	if err := copyAtomic(ws.OriginalPath, tmp, 0640); err != nil {
		return Receipt{}, err
	}
	defer os.Remove(tmp)
	if err := os.MkdirAll(filepath.Join(ws.Dir, "evidence"), 0750); err != nil {
		return Receipt{}, err
	}
	evidenceDir, err := os.MkdirTemp(filepath.Join(ws.Dir, "evidence"), "rolled-back-sidecars-")
	if err != nil {
		return Receipt{}, err
	}
	var moved []string
	undo := func(cause error) error {
		for i := len(moved) - 1; i >= 0; i-- {
			side := moved[i]
			cause = errors.Join(cause, os.Rename(filepath.Join(evidenceDir, filepath.Base(side)), side))
		}
		return cause
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		side := ws.WorkingPath + suffix
		info, err := os.Lstat(side)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return Receipt{}, undo(err)
		}
		if !info.Mode().IsRegular() {
			return Receipt{}, undo(fmt.Errorf("%w: unexpected sidecar type", ErrRollback))
		}
		if err := os.Rename(side, filepath.Join(evidenceDir, filepath.Base(side))); err != nil {
			return Receipt{}, undo(err)
		}
		moved = append(moved, side)
	}
	if err := os.Rename(tmp, ws.WorkingPath); err != nil {
		return Receipt{}, undo(err)
	}
	workSHA, err := fileSHA256(ws.WorkingPath)
	if err != nil {
		return Receipt{}, err
	}
	if workSHA != r.WorkingSHA256Before || workSHA != r.SourceSHA256 {
		return Receipt{}, fmt.Errorf("%w: restored working hash %s is not original %s", ErrRollback, workSHA, r.SourceSHA256)
	}
	fp, err := Fingerprint(ctx, ws.WorkingPath)
	if err != nil {
		return Receipt{}, err
	}
	if fp.SHA256 != r.BeforeFingerprint {
		return Receipt{}, fmt.Errorf("%w: restored fingerprint %s is not original %s", ErrRollback, fp.SHA256, r.BeforeFingerprint)
	}
	now := time.Now().UTC()
	r.Status = "rolled_back"
	r.RolledBackAt = &now
	r.RolledBackSHA256 = workSHA
	r.RolledBackFingerprint = fp.SHA256
	if evidenceDir != "" {
		if _, err := os.Stat(evidenceDir); err == nil {
			r.EvidenceDir = evidenceDir
		}
	}
	if err := writeReceipt(ws.ReceiptPath, r); err != nil {
		return Receipt{}, err
	}
	return r, nil
}
