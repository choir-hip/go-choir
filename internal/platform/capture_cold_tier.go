package platform

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/s3cold"
)

// DefaultCaptureTierMinAge is how old a capture body is before it is tiered.
const DefaultCaptureTierMinAge = 30 * 24 * time.Hour

// CaptureColdStore is what tiering and rehydration need of S3; *s3cold.Client
// satisfies it.
type CaptureColdStore interface {
	CaptureColdClient
	PutFile(ctx context.Context, key, localPath, sha256Hex string, size int64) error
	HeadObject(ctx context.Context, key string) (s3cold.ObjectMeta, error)
}

// CaptureTierOptions configures TierCaptureBodies.
type CaptureTierOptions struct {
	// MinAge is the least age (by mtime) of a body to tier; zero is
	// DefaultCaptureTierMinAge unless AllowZeroAge.
	MinAge       time.Duration
	AllowZeroAge bool
	// MaxFiles bounds the bodies tiered (or planned, in a dry run); <= 0 is none.
	MaxFiles int
	// TimeBudget, when > 0, stops cleanly before starting another body once it
	// has elapsed (StoppedByBudget; not an error). Bodies already started
	// finish.
	TimeBudget time.Duration
	// Workers is how many bodies are tiered at once; <= 1 is one at a time, in
	// walk order. Each holds one hash, one upload and one connection, so it
	// bounds the pass's memory and connections. Above one, the order of
	// Results and Progress is the order bodies finish.
	Workers int
	// DryRun hashes and counts what would be tiered without any S3 call or
	// local change.
	DryRun bool
	// CollectResults keeps one result per tiered, planned or failed body. Off,
	// only the counts are kept: a pass may see a million bodies.
	CollectResults bool
	// Now overrides the clock for age checks.
	Now func() time.Time
	// Progress receives one line per tiered, planned or failed body. Calls are
	// serialized.
	Progress func(string)

	// beforeEvict, when set (tests), runs after the object is verified on S3
	// and before the final identity and age re-check.
	beforeEvict func(path string)
}

// CaptureTierResult is one body's outcome.
type CaptureTierResult struct {
	Hash   string `json:"hash"`
	S3Key  string `json:"s3_key,omitempty"`
	Size   int64  `json:"size,omitempty"`
	Action string `json:"action"` // tiered, would_tier, skipped, error
	Skip   string `json:"skip,omitempty"`
	Error  string `json:"error,omitempty"`
}

// CaptureTierReport summarizes one TierCaptureBodies run.
type CaptureTierReport struct {
	ArtifactsRoot string `json:"artifacts_root"`
	Prefix        string `json:"prefix"`
	MinAge        string `json:"min_age"`
	DryRun        bool   `json:"dry_run"`
	Scanned       int    `json:"scanned"`
	Tiered        int    `json:"tiered"`
	// AlreadyOnS3 counts bodies in Tiered whose object was already on S3 with
	// the right size and SHA-256, so no upload was made.
	AlreadyOnS3     int    `json:"already_on_s3"`
	WouldTier       int    `json:"would_tier"`
	SkippedYoung    int    `json:"skipped_young"`
	SkippedInvalid  int    `json:"skipped_invalid"`
	SkippedReplaced int    `json:"skipped_replaced"`
	Errors          int    `json:"errors"`
	BytesTiered     int64  `json:"bytes_tiered"`
	BytesWouldTier  int64  `json:"bytes_would_tier"`
	StoppedByBudget bool   `json:"stopped_by_budget,omitempty"`
	FirstError      string `json:"first_error,omitempty"`

	Results []CaptureTierResult `json:"results,omitempty"`
}

// validCaptureBodyName reports whether name is a lowercase 64-hex SHA-256 whose
// first two characters are shard.
func validCaptureBodyName(shard, name string) bool {
	if len(shard) != 2 || len(name) != 64 || !strings.HasPrefix(name, shard) {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func validCaptureShard(name string) bool {
	if len(name) != 2 {
		return false
	}
	for i := 0; i < 2; i++ {
		c := name[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// TierCaptureBodies moves capture bodies older than MinAge to S3, fail closed,
// Workers bodies at a time. No worker outlives the call.
// It walks <artifactsRoot>/capture-bodies/<2 hex>/<64 hex> in sorted order and
// leaves alone every symlink, non-regular file, and name that is not the
// 64-hex digest under its own shard. For each old body it:
//
//  1. hashes the local file and refuses (an error, nothing uploaded, nothing
//     removed) unless the digest is the file's name;
//  2. HEADs the object, and uploads only when the object is not already there
//     with the same size and SHA-256;
//  3. HEADs again and requires it to exist with the same size and SHA-256;
//  4. re-checks that the path is still the same file and still old enough,
//     and only then unlinks it. A writer that reuses the body (CaptureBodyStore
//     PutBody refreshes its mtime) between the hash and the unlink makes it
//     young again, and it is kept. A reuse after the last check, before the
//     unlink, is still safe: the body is on S3 and reads through.
func TierCaptureBodies(ctx context.Context, artifactsRoot string, store CaptureColdStore, opts CaptureTierOptions) (CaptureTierReport, error) {
	root := CaptureBodiesRoot(artifactsRoot)
	minAge := opts.MinAge
	if minAge <= 0 && !opts.AllowZeroAge {
		minAge = DefaultCaptureTierMinAge
	}
	if minAge < 0 {
		minAge = 0
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	started := time.Now()
	rep := CaptureTierReport{ArtifactsRoot: filepath.Clean(artifactsRoot), MinAge: minAge.String(), DryRun: opts.DryRun}
	prefix := ""
	if store != nil {
		prefix = strings.Trim(store.Prefix(), "/")
	}
	rep.Prefix = prefix
	if !opts.DryRun && store == nil {
		return rep, errors.New("capture cold tier: an S3 store is required unless this is a dry run")
	}

	rootInfo, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return rep, nil
	}
	if err != nil {
		return rep, fmt.Errorf("capture cold tier: %w", err)
	}
	if !rootInfo.IsDir() {
		return rep, fmt.Errorf("capture cold tier: %s is not a plain directory", root)
	}
	shards, err := os.ReadDir(root)
	if err != nil {
		return rep, fmt.Errorf("capture cold tier: list %s: %w", root, err)
	}

	workers := max(opts.Workers, 1)
	var (
		mu       sync.Mutex // guards rep, firstErr, inFlight, processed and Progress
		freed    = sync.NewCond(&mu)
		wg       sync.WaitGroup
		firstErr error
		inFlight int // bodies being tiered
		// processed counts the bodies tiered or planned, which MaxFiles bounds.
		processed int
	)
	// record applies one outcome to the report and emits its progress line.
	record := func(line string, result *CaptureTierResult, count func()) {
		mu.Lock()
		defer mu.Unlock()
		count()
		if result != nil && opts.CollectResults {
			rep.Results = append(rep.Results, *result)
		}
		if line != "" && opts.Progress != nil {
			opts.Progress(line)
		}
	}
	fail := func(hash, key string, size int64, err error) {
		record(fmt.Sprintf("error %s: %v", hash, err),
			&CaptureTierResult{Hash: hash, S3Key: key, Size: size, Action: "error", Error: err.Error()},
			func() {
				rep.Errors++
				if firstErr == nil {
					firstErr = err
					rep.FirstError = err.Error()
				}
			})
	}
	// tierOne takes one old body through hash, upload, verification and unlink.
	tierOne := func(p, name string, orig os.FileInfo) {
		size, err := verifyCaptureBodyFile(p, name, orig)
		if err != nil {
			fail(name, "", orig.Size(), err)
			return
		}
		key := captureColdKey(prefix, name)
		if opts.DryRun {
			record(fmt.Sprintf("dry-run would tier %s (%d bytes) -> %s", name, size, key),
				&CaptureTierResult{Hash: name, S3Key: key, Size: size, Action: "would_tier"},
				func() {
					rep.WouldTier++
					rep.BytesWouldTier += size
					processed++
				})
			return
		}

		head, err := store.HeadObject(ctx, key)
		if err != nil {
			fail(name, key, size, fmt.Errorf("capture cold tier: head %s: %w", key, err))
			return
		}
		already := head.Exists && head.Size == size && head.SHA256 == name
		if !already {
			if err := store.PutFile(ctx, key, p, name, size); err != nil {
				fail(name, key, size, fmt.Errorf("capture cold tier: upload %s: %w", key, err))
				return
			}
			head, err = store.HeadObject(ctx, key)
			if err != nil {
				fail(name, key, size, fmt.Errorf("capture cold tier: head %s after upload: %w", key, err))
				return
			}
			if !head.Exists || head.Size != size || head.SHA256 != name {
				fail(name, key, size, fmt.Errorf("capture cold tier: head verification mismatch for %s (exists=%v size=%d/%d sha=%s)",
					key, head.Exists, head.Size, size, head.SHA256))
				return
			}
		}

		if opts.beforeEvict != nil {
			opts.beforeEvict(p)
		}
		cur, err := os.Lstat(p)
		if err != nil || !os.SameFile(cur, orig) || cur.Size() != size {
			record("", &CaptureTierResult{Hash: name, Action: "skipped", Skip: "replaced_during_tier"},
				func() { rep.SkippedReplaced++ })
			return
		}
		if nowFn().UTC().Sub(cur.ModTime()) < minAge {
			record("", &CaptureTierResult{Hash: name, Action: "skipped", Skip: "refreshed_during_tier"},
				func() { rep.SkippedYoung++ })
			return
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			fail(name, key, size, fmt.Errorf("capture cold tier: remove %s: %w", p, err))
			return
		}
		record(fmt.Sprintf("tiered %s (%d bytes) -> %s", name, size, key),
			&CaptureTierResult{Hash: name, S3Key: key, Size: size, Action: "tiered"},
			func() {
				rep.Tiered++
				if already {
					rep.AlreadyOnS3++
				}
				rep.BytesTiered += size
				processed++
			})
	}
	// stop reports whether the pass must start no further body.
	stop := func() bool {
		if err := ctx.Err(); err != nil {
			fail("", "", 0, err)
			return true
		}
		mu.Lock()
		defer mu.Unlock()
		if opts.MaxFiles > 0 && processed >= opts.MaxFiles {
			return true
		}
		if opts.TimeBudget > 0 && time.Since(started) >= opts.TimeBudget {
			rep.StoppedByBudget = true
			return true
		}
		return false
	}
	// claim waits for a free worker and, under MaxFiles, for a slot: a body in
	// flight holds one until it ends, and keeps it only if it was tiered.
	claim := func() {
		mu.Lock()
		defer mu.Unlock()
		for inFlight > 0 && (inFlight >= workers || (opts.MaxFiles > 0 && processed+inFlight >= opts.MaxFiles)) {
			freed.Wait()
		}
	}
	start := func(p, name string, orig os.FileInfo) {
		mu.Lock()
		inFlight++
		mu.Unlock()
		wg.Add(1)
		run := func() {
			defer wg.Done()
			defer func() {
				mu.Lock()
				inFlight--
				mu.Unlock()
				freed.Signal()
			}()
			tierOne(p, name, orig)
		}
		if workers == 1 {
			run()
			return
		}
		go run()
	}
	count := func(n *int) { record("", nil, func() { *n++ }) }

shardLoop:
	for _, shard := range shards {
		if !shard.IsDir() || !validCaptureShard(shard.Name()) {
			continue
		}
		dir := filepath.Join(root, shard.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			fail("", "", 0, fmt.Errorf("capture cold tier: list %s: %w", dir, err))
			continue
		}
		for _, entry := range entries {
			if stop() {
				break shardLoop
			}
			name := entry.Name()
			if !entry.Type().IsRegular() || !validCaptureBodyName(shard.Name(), name) {
				count(&rep.SkippedInvalid)
				continue
			}
			count(&rep.Scanned)
			p := filepath.Join(dir, name)
			orig, err := os.Lstat(p)
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					fail(name, "", 0, fmt.Errorf("capture cold tier: stat %s: %w", p, err))
				}
				continue
			}
			if !orig.Mode().IsRegular() {
				count(&rep.SkippedInvalid)
				continue
			}
			if nowFn().UTC().Sub(orig.ModTime()) < minAge {
				count(&rep.SkippedYoung)
				continue
			}
			claim()
			// The wait may have outlasted the budget, the context or the bound.
			if stop() {
				break shardLoop
			}
			start(p, name, orig)
		}
	}
	wg.Wait()
	return rep, firstErr
}

// verifyCaptureBodyFile hashes the file at p, which must still be the file
// orig describes, and requires its digest to be name. It returns the size read.
func verifyCaptureBodyFile(p, name string, orig os.FileInfo) (int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return 0, fmt.Errorf("capture cold tier: open %s: %w", p, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !os.SameFile(fi, orig) {
		return 0, fmt.Errorf("capture cold tier: %s changed while opening", p)
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return 0, fmt.Errorf("capture cold tier: hash %s: %w", p, err)
	}
	if n != orig.Size() {
		return 0, fmt.Errorf("capture cold tier: %s changed size while hashing (%d != %d)", p, n, orig.Size())
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != name {
		return 0, fmt.Errorf("capture cold tier: %s is corrupt: its bytes hash to %s (not tiered)", p, got)
	}
	return n, nil
}

// captureFileHasHash reports whether the regular file at p hashes to hash.
func captureFileHasHash(p, hash string) (bool, error) {
	f, err := os.Open(p)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == hash, nil
}

// CaptureRehydrateOptions configures RehydrateCaptureBodies.
type CaptureRehydrateOptions struct {
	// Hashes names the bodies to restore (64 hex, or sha256:<64 hex>). Empty:
	// every body a choir.web_capture row names that is not on local disk.
	Hashes []string
	// MaxFiles bounds the bodies restored (or planned); <= 0 is none.
	MaxFiles int
	// DryRun lists what would be restored, with no S3 call and no local change.
	DryRun bool
	// CollectResults keeps one result per restored, planned or failed body.
	CollectResults bool
	// Progress receives one line per restored, planned or failed body.
	Progress func(string)
}

// CaptureRehydrateResult is one body's outcome.
type CaptureRehydrateResult struct {
	Hash   string `json:"hash"`
	S3Key  string `json:"s3_key,omitempty"`
	Size   int64  `json:"size,omitempty"`
	Action string `json:"action"` // rehydrated, would_rehydrate, not_in_cold, error
	Error  string `json:"error,omitempty"`
}

// CaptureRehydrateReport summarizes one RehydrateCaptureBodies run.
type CaptureRehydrateReport struct {
	ArtifactsRoot string `json:"artifacts_root"`
	Prefix        string `json:"prefix"`
	DryRun        bool   `json:"dry_run"`
	Considered    int    `json:"considered"`
	AlreadyLocal  int    `json:"already_local"`
	Rehydrated    int    `json:"rehydrated"`
	// ReplacedCorrupt counts Rehydrated bodies that replaced a local regular
	// file whose bytes did not hash to its name.
	ReplacedCorrupt int    `json:"replaced_corrupt,omitempty"`
	WouldRehydrate  int    `json:"would_rehydrate"`
	NotInCold       int    `json:"not_in_cold"`
	Errors          int    `json:"errors"`
	BytesRehydrated int64  `json:"bytes_rehydrated"`
	FirstError      string `json:"first_error,omitempty"`

	Results []CaptureRehydrateResult `json:"results,omitempty"`
}

// RehydrateCaptureBodies is the rollback of TierCaptureBodies: it downloads
// each wanted body back to <artifactsRoot>/capture-bodies/<2 hex>/<64 hex>
// (SHA-256 checked, 0640, atomically installed) and leaves the S3 object in
// place. The wanted set is opts.Hashes, or, from db (the graph database), every
// body a choir.web_capture row names that is absent locally. A body S3 does not
// have is counted NotInCold and is not an error: it was never tiered (or was
// collected), and a row can name such a body.
func RehydrateCaptureBodies(ctx context.Context, artifactsRoot string, db *sql.DB, client CaptureColdClient, opts CaptureRehydrateOptions) (CaptureRehydrateReport, error) {
	rep := CaptureRehydrateReport{ArtifactsRoot: filepath.Clean(artifactsRoot), DryRun: opts.DryRun}
	if client != nil {
		rep.Prefix = strings.Trim(client.Prefix(), "/")
	}
	if !opts.DryRun && client == nil {
		return rep, errors.New("capture rehydrate: an S3 store is required unless this is a dry run")
	}

	var hashes []string
	if len(opts.Hashes) > 0 {
		seen := map[string]struct{}{}
		for _, raw := range opts.Hashes {
			h := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "sha256:"))
			if !validCaptureBodyName(h[:min(2, len(h))], h) {
				return rep, fmt.Errorf("capture rehydrate: %q is not a sha256 digest", raw)
			}
			if _, dup := seen[h]; !dup {
				seen[h] = struct{}{}
				hashes = append(hashes, h)
			}
		}
	} else {
		if db == nil {
			return rep, errors.New("capture rehydrate: a graph database or explicit hashes are required")
		}
		live := map[string]struct{}{}
		if err := captureBodyLiveSetFromDB(ctx, db, live); err != nil {
			return rep, fmt.Errorf("capture rehydrate: live set: %w", err)
		}
		for h := range live {
			if validCaptureBodyName(h[:min(2, len(h))], h) {
				hashes = append(hashes, h)
			}
		}
	}
	sort.Strings(hashes)

	var firstErr error
	fail := func(hash, key string, err error) {
		rep.Errors++
		if firstErr == nil {
			firstErr = err
			rep.FirstError = err.Error()
		}
		if opts.CollectResults {
			rep.Results = append(rep.Results, CaptureRehydrateResult{Hash: hash, S3Key: key, Action: "error", Error: err.Error()})
		}
		if opts.Progress != nil {
			opts.Progress(fmt.Sprintf("error %s: %v", hash, err))
		}
	}
	processed := 0
	for _, hash := range hashes {
		if err := ctx.Err(); err != nil {
			fail("", "", err)
			break
		}
		if opts.MaxFiles > 0 && processed >= opts.MaxFiles {
			break
		}
		local := filepath.Join(CaptureBodiesRoot(artifactsRoot), hash[:2], hash)
		rep.Considered++
		replaceCorrupt := false
		if fi, err := os.Lstat(local); err == nil {
			// A local path that is there counts as local only when it is a
			// regular file whose bytes are the hash. A symlink or directory
			// fails closed (never followed, never replaced); a corrupt or
			// truncated regular file is replaced below by a verified download.
			if !fi.Mode().IsRegular() {
				fail(hash, "", fmt.Errorf("capture rehydrate: %s exists and is not a regular file (%s); not replaced", local, fi.Mode().Type()))
				continue
			}
			ok, herr := captureFileHasHash(local, hash)
			if herr != nil {
				fail(hash, "", fmt.Errorf("capture rehydrate: verify %s: %w", local, herr))
				continue
			}
			if ok {
				rep.AlreadyLocal++
				continue
			}
			replaceCorrupt = true
			if opts.Progress != nil {
				opts.Progress(fmt.Sprintf("local %s fails its hash; will replace it from S3", local))
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			fail(hash, "", fmt.Errorf("capture rehydrate: stat %s: %w", local, err))
			continue
		}
		key := captureColdKey(rep.Prefix, hash)
		if opts.DryRun {
			rep.WouldRehydrate++
			processed++
			if opts.CollectResults {
				rep.Results = append(rep.Results, CaptureRehydrateResult{Hash: hash, S3Key: key, Action: "would_rehydrate"})
			}
			if opts.Progress != nil {
				opts.Progress(fmt.Sprintf("dry-run would rehydrate %s <- %s", hash, key))
			}
			continue
		}
		n, err := client.GetToFile(ctx, key, local, hash)
		if errors.Is(err, s3cold.ErrNotFound) {
			if replaceCorrupt {
				// Nothing to replace it with: the corrupt local file stays and
				// the run reports it.
				fail(hash, key, fmt.Errorf("capture rehydrate: local %s fails its hash and S3 has no copy at %s", local, key))
				continue
			}
			rep.NotInCold++
			if opts.CollectResults {
				rep.Results = append(rep.Results, CaptureRehydrateResult{Hash: hash, S3Key: key, Action: "not_in_cold"})
			}
			continue
		}
		if err != nil {
			fail(hash, key, fmt.Errorf("capture rehydrate: fetch %s: %w", key, err))
			continue
		}
		rep.Rehydrated++
		if replaceCorrupt {
			rep.ReplacedCorrupt++
		}
		rep.BytesRehydrated += n
		processed++
		if opts.CollectResults {
			rep.Results = append(rep.Results, CaptureRehydrateResult{Hash: hash, S3Key: key, Size: n, Action: "rehydrated"})
		}
		if opts.Progress != nil {
			opts.Progress(fmt.Sprintf("rehydrated %s (%d bytes) <- %s", hash, n, key))
		}
	}
	return rep, firstErr
}
