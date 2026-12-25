package platform

// Older restore points on S3 (owner, 2026-12-24). A computer's newest
// localSnapshotRoots named snapshot roots are served from the host; the older
// ones the restore window keeps (snapshotRootChain) are copied to S3 as a few
// packs per root. A pack is a tar of sealed chunks, each named by its digest,
// so it can be read without this database. Nothing is unsealed.
//
// Ways it could fail, written before the code (tests name them):
//
//  1. a root counts as archived when an object is missing, short or wrong:
//     archived_at is set only after every pack was uploaded and HeadObject
//     reported its exact size and SHA-256, and the packs hold every chunk the
//     root's row names now;
//  2. a crash or the time budget leaves half an archive: the header row is
//     written before the first upload, so the next pass finishes it, or
//     removes it when the root is gone;
//  3. objects outlive their root (the prune or an account's deletion took it):
//     every pass first removes the archives whose root row is gone, the
//     objects before the rows that name them;
//  4. a chunk only S3 holds is called held to a snapshot upload: a new root
//     would then rest on an object that expires with the old one. The claim
//     and the registration look at local files only; the restore's probe asks
//     with cold=1 and gets a separate list;
//  5. an S3 or database failure, or a missing credential, reads as "pruned":
//     both are errors, never a missing chunk;
//  6. a damaged pack installs a wrong chunk: the pack is checked against its
//     SHA-256 and each chunk is stored under its own digest or not at all;
//  7. many readers of one pack download it many times: one download each;
//  8. bringing a root back fills the host's disk: the free-space floor that
//     guards uploads guards this too.
//
// Rehydrated chunks are ordinary local files again, protected by the
// collector's upload grace (24 hours) from their write.

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/s3cold"
)

const snapshotRootArchiveSchemaDDL = `
CREATE TABLE IF NOT EXISTS computer_snapshot_root_archives (
	computer_id VARCHAR(255) NOT NULL,
	root VARCHAR(128) NOT NULL,
	started_at TIMESTAMPTZ NOT NULL,
	archived_at TIMESTAMPTZ,
	PRIMARY KEY(computer_id, root)
);
CREATE TABLE IF NOT EXISTS computer_snapshot_root_packs (
	computer_id VARCHAR(255) NOT NULL,
	root VARCHAR(128) NOT NULL,
	pack INTEGER NOT NULL,
	s3_key TEXT NOT NULL,
	sha256 CHAR(64) NOT NULL,
	size_bytes BIGINT NOT NULL,
	chunks TEXT NOT NULL,
	verified_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY(computer_id, root, pack)
);
`

const (
	// localSnapshotRoots is how many of a computer's newest named roots stay
	// on the host. A restore tries the newest first, so an ordinary one never
	// needs S3.
	localSnapshotRoots = 2
	// DefaultSnapshotRootArchiveMinAge is the least age of a root to archive:
	// a computer that takes many snapshots a day would otherwise upload roots
	// the prune drops hours later.
	DefaultSnapshotRootArchiveMinAge = 24 * time.Hour
	// snapshotRootPackBytes is the chunk bytes after which a pack is closed. A
	// reader waits for one pack at most.
	snapshotRootPackBytes = 64 << 20
	// snapshotRootPackFetchTimeout bounds one pack's download and unpacking.
	// corpusd ends a response after 2 minutes; the download goes on, and the
	// guest's one retry joins it or finds the chunk.
	snapshotRootPackFetchTimeout = 4 * time.Minute

	snapshotRootColdDir = "snapshot-roots"
)

// SnapshotRootColdStore is what archiving needs of S3; *s3cold.Client
// satisfies it.
type SnapshotRootColdStore interface {
	CaptureColdStore
	DeleteObject(ctx context.Context, key string) error
}

// SnapshotRootArchiveOptions selects what ArchiveSnapshotRoots does.
type SnapshotRootArchiveOptions struct {
	Computers    []string // empty = every computer
	MinAge       time.Duration
	AllowZeroAge bool
	// TimeBudget stops cleanly before another pack once spent (0 = none).
	TimeBudget time.Duration
	DryRun     bool
	Progress   func(string)

	packBytes int64 // tests
}

// SnapshotRootArchiveReport is one pass.
type SnapshotRootArchiveReport struct {
	DryRun          bool   `json:"dry_run"`
	Eligible        int    `json:"eligible"`
	Archived        int    `json:"archived"`
	Packs           int    `json:"packs"`
	Bytes           int64  `json:"bytes"`
	Expired         int    `json:"expired"`
	Gone            int    `json:"gone"`
	Errors          int    `json:"errors"`
	FirstError      string `json:"first_error,omitempty"`
	StoppedByBudget bool   `json:"stopped_by_budget,omitempty"`
}

type snapshotRootKey struct{ computer, root string }

var errSnapshotRootGone = errors.New("the snapshot root was pruned")

// ArchiveSnapshotRoots runs one pass: it removes the archives of roots that
// are gone, then archives every eligible root. It removes no local file. One
// root's failure does not stop the others; the pass then returns an error.
func ArchiveSnapshotRoots(ctx context.Context, db *sql.DB, artifactsRoot string, store SnapshotRootColdStore, opts SnapshotRootArchiveOptions) (SnapshotRootArchiveReport, error) {
	rep := SnapshotRootArchiveReport{DryRun: opts.DryRun}
	if db == nil || (store == nil && !opts.DryRun) {
		return rep, errors.New("snapshot root archive: a database and an S3 store are required")
	}
	minAge := opts.MinAge
	if minAge <= 0 && !opts.AllowZeroAge {
		minAge = DefaultSnapshotRootArchiveMinAge
	}
	if opts.packBytes <= 0 {
		opts.packBytes = snapshotRootPackBytes
	}
	started := time.Now()
	spent := func() bool { return opts.TimeBudget > 0 && time.Since(started) >= opts.TimeBudget }
	progress := func(format string, args ...any) {
		if opts.Progress != nil {
			opts.Progress(fmt.Sprintf(format, args...))
		}
	}
	// One pass at a time: two could expire and upload the same root and leave
	// an object no row names. The lock goes with its connection.
	lock, err := db.Conn(ctx)
	if err != nil {
		return rep, fmt.Errorf("snapshot root archive: connection: %w", err)
	}
	defer lock.Close()
	var alone bool
	if err := lock.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtext('snapshot-root-archive'))`).Scan(&alone); err != nil {
		return rep, fmt.Errorf("snapshot root archive: lock: %w", err)
	}
	if !alone {
		return rep, errors.New("snapshot root archive: another pass is running; nothing was done")
	}
	defer func() {
		_, _ = lock.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext('snapshot-root-archive'))`)
	}()
	if !opts.DryRun {
		sweepSnapshotRootTemp(artifactsRoot, time.Now().Add(-24*time.Hour))
	}
	fail := func(k snapshotRootKey, err error) {
		rep.Errors++
		if rep.FirstError == "" {
			rep.FirstError = err.Error()
		}
		progress("error %s %s: %v", k.computer, k.root, err)
	}

	gone, err := querySnapshotRootKeys(ctx, db, `SELECT a.computer_id, a.root FROM computer_snapshot_root_archives a
		WHERE NOT EXISTS (SELECT 1 FROM computer_snapshot_roots r WHERE r.computer_id=a.computer_id AND r.root=a.root) ORDER BY a.computer_id, a.root`)
	if err != nil {
		return rep, err
	}
	for _, k := range gone {
		if opts.DryRun {
			progress("dry-run would expire %s %s", k.computer, k.root)
			continue
		}
		if err := expireSnapshotRootArchive(ctx, db, store, k); err != nil {
			fail(k, err)
			continue
		}
		rep.Expired++
		progress("expired %s %s", k.computer, k.root)
	}

	eligible, err := eligibleSnapshotRoots(ctx, db, opts.Computers, time.Now().UTC().Add(-minAge))
	if err != nil {
		return rep, err
	}
	rep.Eligible = len(eligible)
	for _, k := range eligible {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		if opts.DryRun {
			progress("dry-run would archive %s %s", k.computer, k.root)
			continue
		}
		if spent() {
			rep.StoppedByBudget = true
			break
		}
		done, err := archiveSnapshotRoot(ctx, db, artifactsRoot, store, k, opts.packBytes, spent, &rep)
		switch {
		case errors.Is(err, errSnapshotRootGone):
			rep.Gone++ // the next pass removes what was uploaded
			progress("gone during the archive: %s %s", k.computer, k.root)
		case err != nil:
			fail(k, err)
		case !done:
			rep.StoppedByBudget = true
			progress("time budget spent in %s %s; the next pass continues it", k.computer, k.root)
		default:
			rep.Archived++
			progress("archived %s %s", k.computer, k.root)
		}
		if rep.StoppedByBudget {
			break
		}
	}
	if rep.Errors > 0 {
		return rep, fmt.Errorf("snapshot root archive: %d errors, first: %s", rep.Errors, rep.FirstError)
	}
	return rep, nil
}

func querySnapshotRootKeys(ctx context.Context, db *sql.DB, query string, args ...any) ([]snapshotRootKey, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("snapshot root archive: list: %w", err)
	}
	defer rows.Close()
	var out []snapshotRootKey
	for rows.Next() {
		var k snapshotRootKey
		if err := rows.Scan(&k.computer, &k.root); err != nil {
			return nil, fmt.Errorf("snapshot root archive: list: %w", err)
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// eligibleSnapshotRoots lists the roots older than the newest
// localSnapshotRoots the tape names (by naming event, as the prune and the
// boot restore order them), registered before cutoff and not archived yet. A
// computer whose tape is deleted has none.
func eligibleSnapshotRoots(ctx context.Context, db *sql.DB, computers []string, cutoff time.Time) ([]snapshotRootKey, error) {
	all, err := querySnapshotRootKeys(ctx, db, `SELECT computer_id, root FROM (
		SELECT n.computer_id, n.root, n.created_at, ROW_NUMBER() OVER (PARTITION BY n.computer_id ORDER BY n.named_seq DESC) AS place FROM (
			SELECT r.computer_id, r.root, r.created_at, `+snapshotRootNamedSeqSQL+` AS named_seq FROM computer_snapshot_roots r) n
		WHERE n.named_seq IS NOT NULL) p
		WHERE p.place > ? AND p.created_at < ?
		AND NOT EXISTS (SELECT 1 FROM computer_snapshot_root_archives a WHERE a.computer_id=p.computer_id AND a.root=p.root AND a.archived_at IS NOT NULL)
		AND NOT EXISTS (SELECT 1 FROM computer_tape_tombstones t WHERE t.computer_id=p.computer_id)
		ORDER BY p.computer_id, p.place`, localSnapshotRoots, cutoff)
	if err != nil || len(computers) == 0 {
		return all, err
	}
	want := map[string]bool{}
	for _, c := range computers {
		want[c] = true
	}
	var out []snapshotRootKey
	for _, k := range all {
		if want[k.computer] {
			out = append(out, k)
		}
	}
	return out, nil
}

// rootChunks returns the distinct chunks the root's row names, in order (the
// order a restore reads them). errSnapshotRootGone when there is no row.
func rootChunks(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, k snapshotRootKey) ([]string, error) {
	var encoded string
	err := q.QueryRowContext(ctx, `SELECT chunks FROM computer_snapshot_roots WHERE computer_id=? AND root=?`, k.computer, k.root).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errSnapshotRootGone
	}
	if err != nil {
		return nil, fmt.Errorf("snapshot root archive: read root: %w", err)
	}
	var chunks []string
	if err := json.Unmarshal([]byte(encoded), &chunks); err != nil {
		return nil, fmt.Errorf("snapshot root archive: chunk list of %s unreadable: %w", k.root, err)
	}
	seen := make(map[string]struct{}, len(chunks))
	out := chunks[:0]
	for _, c := range chunks {
		if _, dup := seen[c]; !dup {
			seen[c] = struct{}{}
			out = append(out, c)
		}
	}
	return out, nil
}

type snapshotRootPack struct {
	n      int
	key    string
	sha256 string
	size   int64
	chunks []string
}

func snapshotRootPacks(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, k snapshotRootKey) ([]snapshotRootPack, error) {
	rows, err := db.QueryContext(ctx, `SELECT pack, s3_key, sha256, size_bytes, chunks FROM computer_snapshot_root_packs WHERE computer_id=? AND root=? ORDER BY pack`, k.computer, k.root)
	if err != nil {
		return nil, fmt.Errorf("snapshot root archive: read packs: %w", err)
	}
	defer rows.Close()
	var out []snapshotRootPack
	for rows.Next() {
		var p snapshotRootPack
		var encoded string
		if err := rows.Scan(&p.n, &p.key, &p.sha256, &p.size, &encoded); err != nil {
			return nil, fmt.Errorf("snapshot root archive: read packs: %w", err)
		}
		if err := json.Unmarshal([]byte(encoded), &p.chunks); err != nil {
			return nil, fmt.Errorf("snapshot root archive: chunk list of pack %s unreadable: %w", p.key, err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func snapshotRootPackKey(prefix string, k snapshotRootKey, n int) string {
	return path.Join(strings.Trim(prefix, "/"), snapshotRootColdDir, k.computer, k.root, fmt.Sprintf("%05d.tar", n))
}

// archiveSnapshotRoot uploads the packs the root still lacks and marks it
// archived. done is false when the budget ended it.
func archiveSnapshotRoot(ctx context.Context, db *sql.DB, artifactsRoot string, store SnapshotRootColdStore, k snapshotRootKey, packBytes int64, spent func() bool, rep *SnapshotRootArchiveReport) (done bool, err error) {
	if !receiptArchiveSafeComputerID.MatchString(k.computer) || !validFileCASDigest(k.root) {
		return false, fmt.Errorf("snapshot root archive: %q %q is not safe for an object key", k.computer, k.root)
	}
	chunks, err := rootChunks(ctx, db, k)
	if err != nil {
		return false, err
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO computer_snapshot_root_archives (computer_id, root, started_at) VALUES (?,?,?) ON CONFLICT (computer_id, root) DO NOTHING`,
		k.computer, k.root, time.Now().UTC()); err != nil {
		return false, fmt.Errorf("snapshot root archive: begin %s: %w", k.root, err)
	}
	packs, err := snapshotRootPacks(ctx, db, k)
	if err != nil {
		return false, err
	}
	covered := map[string]struct{}{}
	next := 0
	for _, p := range packs {
		next = max(next, p.n+1)
		for _, c := range p.chunks {
			covered[c] = struct{}{}
		}
	}
	var left []string
	for _, c := range chunks {
		if _, ok := covered[c]; !ok {
			left = append(left, c)
		}
	}
	tempDir := snapshotRootColdTempDir(artifactsRoot)
	if err := os.MkdirAll(tempDir, 0o750); err != nil {
		return false, fmt.Errorf("snapshot root archive: %w", err)
	}
	for len(left) > 0 {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if spent() {
			return false, nil
		}
		p, err := uploadSnapshotRootPack(ctx, artifactsRoot, tempDir, store, k, next, left, packBytes)
		if errors.Is(err, fs.ErrNotExist) {
			// A chunk went: with its root, or the host lost it.
			if _, rerr := rootChunks(ctx, db, k); rerr != nil {
				return false, rerr
			}
		}
		if err != nil {
			return false, err
		}
		encoded, err := json.Marshal(p.chunks)
		if err != nil {
			return false, err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO computer_snapshot_root_packs (computer_id, root, pack, s3_key, sha256, size_bytes, chunks, verified_at) VALUES (?,?,?,?,?,?,?,?)`,
			k.computer, k.root, p.n, p.key, p.sha256, p.size, string(encoded), time.Now().UTC()); err != nil {
			return false, fmt.Errorf("snapshot root archive: record %s: %w", p.key, err)
		}
		rep.Packs++
		rep.Bytes += p.size
		left = left[len(p.chunks):]
		next++
	}
	return true, finishSnapshotRootArchive(ctx, db, k)
}

// finishSnapshotRootArchive marks the root archived if its row still exists
// and its packs hold every chunk the row names now. The archive row is locked
// first: recordSnapshotRoot takes the same lock when it changes the list.
func finishSnapshotRootArchive(ctx context.Context, db *sql.DB, k snapshotRootKey) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("snapshot root archive: finish %s: %w", k.root, err)
	}
	defer tx.Rollback()
	var one int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM computer_snapshot_root_archives WHERE computer_id=? AND root=? FOR UPDATE`, k.computer, k.root).Scan(&one); err != nil {
		return fmt.Errorf("snapshot root archive: finish %s: %w", k.root, err)
	}
	chunks, err := rootChunks(ctx, tx, k)
	if err != nil {
		return err
	}
	packs, err := snapshotRootPacks(ctx, tx, k)
	if err != nil {
		return err
	}
	held := map[string]struct{}{}
	for _, p := range packs {
		for _, c := range p.chunks {
			held[c] = struct{}{}
		}
	}
	for _, c := range chunks {
		if _, ok := held[c]; !ok {
			return fmt.Errorf("snapshot root archive: %s names chunk %s, which no pack holds; the next pass adds it", k.root, c)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE computer_snapshot_root_archives SET archived_at=? WHERE computer_id=? AND root=?`, time.Now().UTC(), k.computer, k.root); err != nil {
		return fmt.Errorf("snapshot root archive: finish %s: %w", k.root, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("snapshot root archive: finish %s: %w", k.root, err)
	}
	return nil
}

func snapshotRootColdTempDir(artifactsRoot string) string {
	return filepath.Join(artifactsRoot, "cold-cache", snapshotRootColdDir)
}

// sweepSnapshotRootTemp removes what a killed process left in the temp
// directory before cutoff. Everything in it is a copy.
func sweepSnapshotRootTemp(artifactsRoot string, cutoff time.Time) {
	dir := snapshotRootColdTempDir(artifactsRoot)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "upload-") && !strings.HasPrefix(e.Name(), "fetch-") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

// uploadSnapshotRootPack packs the leading chunks of left (at least one, up to
// packBytes), uploads the pack and verifies it on S3.
func uploadSnapshotRootPack(ctx context.Context, artifactsRoot, tempDir string, store SnapshotRootColdStore, k snapshotRootKey, n int, left []string, packBytes int64) (snapshotRootPack, error) {
	p := snapshotRootPack{n: n, key: snapshotRootPackKey(store.Prefix(), k, n)}
	tmp, err := os.CreateTemp(tempDir, "upload-*.tar")
	if err != nil {
		return p, fmt.Errorf("snapshot root archive: temp file: %w", err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	hasher := sha256.New()
	tw := tar.NewWriter(io.MultiWriter(tmp, hasher))
	var packed int64
	for _, digest := range left {
		if packed >= packBytes {
			break
		}
		ref, err := fileCASChunkRef(k.computer, digest)
		if err != nil {
			return p, err
		}
		data, err := os.ReadFile(filepath.Join(artifactsRoot, ref))
		if err != nil {
			return p, fmt.Errorf("snapshot root archive: read chunk: %w", err)
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != digest {
			return p, fmt.Errorf("snapshot root archive: local chunk %s fails its hash; nothing is archived from it", digest)
		}
		if err := tw.WriteHeader(&tar.Header{Name: digest, Mode: 0o640, Size: int64(len(data)), Format: tar.FormatUSTAR}); err != nil {
			return p, fmt.Errorf("snapshot root archive: pack: %w", err)
		}
		if _, err := tw.Write(data); err != nil {
			return p, fmt.Errorf("snapshot root archive: pack: %w", err)
		}
		packed += int64(len(data))
		p.chunks = append(p.chunks, digest)
	}
	if err := tw.Close(); err != nil {
		return p, fmt.Errorf("snapshot root archive: pack: %w", err)
	}
	info, err := tmp.Stat()
	if err != nil {
		return p, fmt.Errorf("snapshot root archive: pack: %w", err)
	}
	p.size, p.sha256 = info.Size(), hex.EncodeToString(hasher.Sum(nil))
	if err := store.PutFile(ctx, p.key, tmp.Name(), p.sha256, p.size); err != nil {
		return p, fmt.Errorf("snapshot root archive: upload %s: %w", p.key, err)
	}
	meta, err := store.HeadObject(ctx, p.key)
	if err != nil {
		return p, fmt.Errorf("snapshot root archive: verify %s: %w", p.key, err)
	}
	if !meta.Exists || meta.Size != p.size || meta.SHA256 != p.sha256 {
		return p, fmt.Errorf("snapshot root archive: object %s does not match the upload (exists=%t size=%d want %d)", p.key, meta.Exists, meta.Size, p.size)
	}
	return p, nil
}

// expireSnapshotRootArchive stops readers using a gone root's archive, removes
// its objects, then its rows. The bucket is versioned and the host's key can
// only hide an object: erasing it needs a lifecycle rule on the bucket for this
// prefix, which is set outside this repository.
func expireSnapshotRootArchive(ctx context.Context, db *sql.DB, store SnapshotRootColdStore, k snapshotRootKey) error {
	if _, err := db.ExecContext(ctx, `UPDATE computer_snapshot_root_archives SET archived_at=NULL WHERE computer_id=? AND root=?`, k.computer, k.root); err != nil {
		return fmt.Errorf("snapshot root archive: expire %s: %w", k.root, err)
	}
	packs, err := snapshotRootPacks(ctx, db, k)
	if err != nil {
		return err
	}
	// A pass that died between an upload and its row left one object the
	// table does not name: the next number. It goes first.
	next := 0
	for _, p := range packs {
		next = max(next, p.n+1)
	}
	if err := store.DeleteObject(ctx, snapshotRootPackKey(store.Prefix(), k, next)); err != nil {
		return fmt.Errorf("snapshot root archive: expire %s: %w", k.root, err)
	}
	// Then each pack from the last, its row before its object. An expiry that
	// stops anywhere leaves at most one unnamed object, and it is again the
	// next number; it never leaves a row that names no object, which a root
	// registered again would count as its archive.
	for i := len(packs) - 1; i >= 0; i-- {
		p := packs[i]
		if _, err := db.ExecContext(ctx, `DELETE FROM computer_snapshot_root_packs WHERE computer_id=? AND root=? AND pack=?`, k.computer, k.root, p.n); err != nil {
			return fmt.Errorf("snapshot root archive: expire %s: %w", p.key, err)
		}
		if err := store.DeleteObject(ctx, p.key); err != nil {
			return fmt.Errorf("snapshot root archive: expire %s: %w", p.key, err)
		}
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM computer_snapshot_root_archives WHERE computer_id=? AND root=?`, k.computer, k.root); err != nil {
		return fmt.Errorf("snapshot root archive: expire %s: %w", k.root, err)
	}
	return nil
}

// ---- the host's read side --------------------------------------------------

// snapshotRootCold is corpusd's reader of archived roots.
type snapshotRootCold struct {
	client  CaptureColdClient
	mu      sync.Mutex
	flights map[string]*snapshotRootFlight
}

type snapshotRootFlight struct {
	done chan struct{}
	err  error
}

// SetSnapshotRootColdStore attaches the S3 store archived roots are read from.
func (s *Service) SetSnapshotRootColdStore(client CaptureColdClient) {
	if client == nil {
		s.snapshotRootCold = nil
		return
	}
	s.snapshotRootCold = &snapshotRootCold{client: client, flights: map[string]*snapshotRootFlight{}}
}

// coldSnapshotChunks returns which of digests an archived root of the computer
// holds on S3.
func (s *Service) coldSnapshotChunks(ctx context.Context, computerID string, digests []string) (map[string]bool, error) {
	out := map[string]bool{}
	if s == nil || s.store == nil || s.store.db == nil || len(digests) == 0 {
		return out, nil
	}
	asked := make(map[string]struct{}, len(digests))
	for _, d := range digests {
		asked[d] = struct{}{}
	}
	rows, err := s.store.db.QueryContext(ctx, `SELECT p.chunks FROM computer_snapshot_root_packs p
		JOIN computer_snapshot_root_archives a ON a.computer_id=p.computer_id AND a.root=p.root
		JOIN computer_snapshot_roots r ON r.computer_id=p.computer_id AND r.root=p.root
		WHERE p.computer_id=? AND a.archived_at IS NOT NULL`, computerID)
	if err != nil {
		return nil, fmt.Errorf("snapshot root archive: list chunks: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var encoded string
		if err := rows.Scan(&encoded); err != nil {
			return nil, fmt.Errorf("snapshot root archive: list chunks: %w", err)
		}
		var chunks []string
		if err := json.Unmarshal([]byte(encoded), &chunks); err != nil {
			return nil, fmt.Errorf("snapshot root archive: a pack's chunk list is unreadable: %w", err)
		}
		for _, c := range chunks {
			if _, ok := asked[c]; ok {
				out[c] = true
			}
		}
	}
	return out, rows.Err()
}

// rehydrateSnapshotChunk brings back the pack that holds the chunk, so the
// chunk and its neighbours are local files again. fs.ErrNotExist when no
// archived root holds it; every other failure is another error.
func (s *Service) rehydrateSnapshotChunk(ctx context.Context, computerID, digest string) error {
	if s == nil || s.store == nil || s.store.db == nil {
		return fs.ErrNotExist
	}
	var key, sha string
	// A digest is 64 hex characters (the caller checked), so the quoted needle
	// has no pattern characters and matches only a whole JSON element.
	err := s.store.db.QueryRowContext(ctx, `SELECT p.s3_key, p.sha256 FROM computer_snapshot_root_packs p
		JOIN computer_snapshot_root_archives a ON a.computer_id=p.computer_id AND a.root=p.root
		JOIN computer_snapshot_roots r ON r.computer_id=p.computer_id AND r.root=p.root
		WHERE p.computer_id=? AND a.archived_at IS NOT NULL AND p.chunks LIKE ? ORDER BY a.archived_at DESC, p.pack LIMIT 1`,
		computerID, `%"`+digest+`"%`).Scan(&key, &sha)
	if errors.Is(err, sql.ErrNoRows) {
		return fs.ErrNotExist
	}
	if err != nil {
		return fmt.Errorf("snapshot root archive: find chunk: %w", err)
	}
	c := s.snapshotRootCold
	if c == nil {
		return fmt.Errorf("snapshot root archive: chunk %s is on S3 and this host has no S3 store attached", digest)
	}
	ref, err := fileCASChunkRef(computerID, digest)
	if err != nil {
		return err
	}
	c.mu.Lock()
	fl, running := c.flights[key]
	if !running {
		// A download that ended since the caller's look left the chunk here:
		// a flight leaves the map only after its chunks are files.
		if path, err := s.artifactPath(ref); err == nil {
			if _, err := os.Stat(path); err == nil {
				c.mu.Unlock()
				return nil
			}
		}
		fl = &snapshotRootFlight{done: make(chan struct{})}
		c.flights[key] = fl
		// Not the caller's context: a reader that gives up finds the pack
		// at its retry.
		go func() {
			fctx, cancel := context.WithTimeout(context.Background(), snapshotRootPackFetchTimeout)
			defer cancel()
			fl.err = s.unpackSnapshotRootPack(fctx, c.client, computerID, key, sha)
			if fl.err != nil {
				log.Printf("platform: snapshot root archive: bring back %s: %v", key, fl.err)
			}
			c.mu.Lock()
			delete(c.flights, key)
			c.mu.Unlock()
			close(fl.done)
		}()
	}
	c.mu.Unlock()
	select {
	case <-fl.done:
		return fl.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) unpackSnapshotRootPack(ctx context.Context, client CaptureColdClient, computerID, key, sha string) error {
	if why := s.fileCASSpaceRefusal(); why != "" {
		return errors.New(why)
	}
	// %v: a local "no such directory" must not read as a chunk nobody holds.
	base := snapshotRootColdTempDir(s.artifactsRoot)
	if err := os.MkdirAll(base, 0o750); err != nil {
		return fmt.Errorf("temp directory: %v", err)
	}
	dir, err := os.MkdirTemp(base, "fetch-*")
	if err != nil {
		return fmt.Errorf("temp directory: %v", err)
	}
	defer os.RemoveAll(dir)
	local := filepath.Join(dir, "pack.tar")
	if _, err := client.GetToFile(ctx, key, local, sha); err != nil {
		if errors.Is(err, s3cold.ErrNotFound) {
			return fmt.Errorf("S3 has no object the archive names: %v", err)
		}
		return fmt.Errorf("download: %v", err)
	}
	f, err := os.Open(local)
	if err != nil {
		return fmt.Errorf("open the download: %v", err)
	}
	defer f.Close()
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("unpack: %w", err)
		}
		if !validFileCASDigest(h.Name) || h.Size > maxFileCASChunkBytes {
			return fmt.Errorf("unpack: entry %q of %d bytes is not a chunk", h.Name, h.Size)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return fmt.Errorf("unpack: %w", err)
		}
		// PinFileChunk refuses bytes that do not hash to the name.
		if err := s.PinFileChunk(ctx, computerID, h.Name, data); err != nil {
			return fmt.Errorf("unpack: %v", err)
		}
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
