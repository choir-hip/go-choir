package tapestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// TierOptions configures TierSealedSegments.
type TierOptions struct {
	// Computers limits tiering to these computer IDs when non-empty.
	Computers []string
	// MinAge is the minimum ModTime age for a sealed .seg file to be tiered.
	// Zero defaults to DefaultTierMinAge (14 days) unless AllowZeroAge is true.
	MinAge       time.Duration
	AllowZeroAge bool
	// MaxFiles bounds how many eligible sealed segments are tiered (or planned
	// in DryRun) in one call; <= 0 means unlimited.
	MaxFiles int
	// TimeBudget, when > 0, stops cleanly (exit 0, StoppedByBudget=true) before
	// starting another segment once this wall-clock duration has elapsed.
	TimeBudget time.Duration
	// DryRun validates candidates and computes digests without uploading,
	// writing sidecars, or deleting local .seg files.
	DryRun bool
	// Now overrides time.Now for age checks and tiered_at timestamps.
	Now func() time.Time
	// Progress receives optional status lines as segments are processed.
	Progress func(string)
}

// TieredSegmentResult describes one segment examined during TierSealedSegments.
type TieredSegmentResult struct {
	Computer string `json:"computer"`
	Segno    uint64 `json:"segno"`
	S3Key    string `json:"s3_key,omitempty"`
	Size     int64  `json:"size,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	Action   string `json:"action"` // "tiered", "would_tier", "skipped", "error"
	Skip     string `json:"skip,omitempty"`
	Error    string `json:"error,omitempty"`
}

// TierReport summarizes one TierSealedSegments run.
type TierReport struct {
	ArtifactsRoot    string                `json:"artifacts_root"`
	Prefix           string                `json:"prefix"`
	MinAge           string                `json:"min_age"`
	DryRun           bool                  `json:"dry_run"`
	ComputersScanned int                   `json:"computers_scanned"`
	SegmentsScanned  int                   `json:"segments_scanned"`
	Tiered           int                   `json:"tiered"`
	WouldTier        int                   `json:"would_tier"`
	SkippedYoung     int                   `json:"skipped_young"`
	SkippedUnsealed  int                   `json:"skipped_unsealed"`
	SkippedAlready   int                   `json:"skipped_already"`
	Errors           int                   `json:"errors"`
	BytesTiered      int64                 `json:"bytes_tiered"`
	BytesWouldTier   int64                 `json:"bytes_would_tier"`
	StoppedByBudget  bool                  `json:"stopped_by_budget,omitempty"`
	Results          []TieredSegmentResult `json:"results,omitempty"`
}

// TierSealedSegments walks tape-seg/<computerID>/ under artifactsRoot, selects
// sealed segments older than MinAge, uploads raw .seg bytes to S3, verifies
// HEAD metadata (existence, size, SHA-256), writes <seg>.tiered.json atomically,
// and ONLY then deletes the local .seg file while keeping .idx locally.
func TierSealedSegments(ctx context.Context, artifactsRoot string, store ColdSegmentStore, opts TierOptions) (TierReport, error) {
	root := filepath.Clean(artifactsRoot)
	minAge := opts.MinAge
	if minAge <= 0 && !opts.AllowZeroAge {
		minAge = DefaultTierMinAge
	}
	if minAge < 0 {
		minAge = 0
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	now := nowFn().UTC()
	startedWall := time.Now()

	prefix := ""
	if store != nil {
		prefix = strings.Trim(store.Prefix(), "/")
	}
	rep := TierReport{
		ArtifactsRoot: root,
		Prefix:        prefix,
		MinAge:        minAge.String(),
		DryRun:        opts.DryRun,
	}
	if !opts.DryRun && store == nil {
		return rep, errors.New("tapestore: cold segment store is required when DryRun is false")
	}

	segRoot := filepath.Join(root, SegDirName)
	if err := requirePlainDir(segRoot); err != nil {
		return rep, err
	}
	computers, err := selectTierComputers(segRoot, opts.Computers)
	if err != nil {
		return rep, err
	}

	processed := 0
	var firstErr error
	recordErr := func(err error) {
		rep.Errors++
		if firstErr == nil {
			firstErr = err
		}
	}

	for _, computerID := range computers {
		if ctx.Err() != nil {
			recordErr(ctx.Err())
			break
		}
		if opts.MaxFiles > 0 && processed >= opts.MaxFiles {
			break
		}
		dir := filepath.Join(segRoot, computerID)
		if err := requirePlainDir(dir); err != nil {
			recordErr(err)
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			recordErr(fmt.Errorf("tapestore: read %s: %w", dir, err))
			continue
		}
		rep.ComputersScanned++

		byNo := map[uint64]*segFiles{}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			segno, ext, ok := parseSegName(entry.Name())
			if !ok {
				continue
			}
			f := byNo[segno]
			if f == nil {
				f = &segFiles{segno: segno}
				byNo[segno] = f
			}
			if ext == "seg" {
				f.hasSeg = true
			} else {
				f.hasIdx = true
			}
		}
		segnos := make([]uint64, 0, len(byNo))
		for segno := range byNo {
			segnos = append(segnos, segno)
		}
		sort.Slice(segnos, func(i, j int) bool { return segnos[i] < segnos[j] })

		for _, segno := range segnos {
			if ctx.Err() != nil {
				recordErr(ctx.Err())
				break
			}
			if opts.MaxFiles > 0 && processed >= opts.MaxFiles {
				break
			}
			if opts.TimeBudget > 0 && time.Since(startedWall) >= opts.TimeBudget {
				rep.StoppedByBudget = true
				break
			}
			f := byNo[segno]
			rep.SegmentsScanned++

			if !f.hasIdx {
				rep.SkippedUnsealed++
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID,
					Segno:    segno,
					Action:   "skipped",
					Skip:     "unsealed",
				})
				continue
			}

			segPath := filepath.Join(dir, SegmentFileName(segno))
			idxPath := filepath.Join(dir, IndexFileName(segno))
			sidecarPath := TieredSidecarPath(segPath)

			if !f.hasSeg {
				if _, serr := readTieredSidecar(sidecarPath); serr == nil {
					rep.SkippedAlready++
					rep.Results = append(rep.Results, TieredSegmentResult{
						Computer: computerID,
						Segno:    segno,
						Action:   "skipped",
						Skip:     "already_tiered",
					})
				} else {
					err := fmt.Errorf("tapestore: computer %s segment %d: missing local .seg and invalid sidecar: %w", computerID, segno, serr)
					recordErr(err)
					rep.Results = append(rep.Results, TieredSegmentResult{
						Computer: computerID,
						Segno:    segno,
						Action:   "error",
						Error:    err.Error(),
					})
				}
				continue
			}

			origInfo, err := os.Lstat(segPath)
			if err != nil {
				recordErr(fmt.Errorf("tapestore: stat %s: %w", segPath, err))
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, Action: "error", Error: err.Error(),
				})
				continue
			}
			if !origInfo.Mode().IsRegular() {
				err := fmt.Errorf("tapestore: %s is not a regular file", segPath)
				recordErr(err)
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, Action: "error", Error: err.Error(),
				})
				continue
			}
			if now.Sub(origInfo.ModTime()) < minAge {
				rep.SkippedYoung++
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID,
					Segno:    segno,
					Size:     origInfo.Size(),
					Action:   "skipped",
					Skip:     "young",
				})
				continue
			}

			if _, err := openSealed(dir, computerID, segno); err != nil {
				recordErr(err)
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, Action: "error", Error: err.Error(),
				})
				continue
			}

			shaHex, size, err := hashFileAndSize(segPath, origInfo.Size())
			if err != nil {
				recordErr(err)
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, Action: "error", Error: err.Error(),
				})
				continue
			}

			s3Key := path.Join(prefix, SegDirName, computerID, SegmentFileName(segno))
			if opts.DryRun {
				rep.WouldTier++
				rep.BytesWouldTier += size
				processed++
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID,
					Segno:    segno,
					S3Key:    s3Key,
					Size:     size,
					SHA256:   shaHex,
					Action:   "would_tier",
				})
				if opts.Progress != nil {
					opts.Progress(fmt.Sprintf("dry-run would tier %s/%s (%d bytes, sha256=%s) -> %s",
						computerID, SegmentFileName(segno), size, shaHex, s3Key))
				}
				continue
			}

			if err := store.PutFile(ctx, s3Key, segPath, shaHex, size); err != nil {
				recordErr(fmt.Errorf("tapestore: upload %s: %w", s3Key, err))
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: s3Key, Size: size, SHA256: shaHex, Action: "error", Error: err.Error(),
				})
				continue
			}

			head, err := store.HeadObject(ctx, s3Key)
			if err != nil {
				recordErr(fmt.Errorf("tapestore: head %s: %w", s3Key, err))
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: s3Key, Size: size, SHA256: shaHex, Action: "error", Error: err.Error(),
				})
				continue
			}
			if !head.Exists || head.Size != size || head.SHA256 != shaHex {
				err := fmt.Errorf("tapestore: head verification mismatch for %s (exists=%v size=%d/%d sha=%s/%s)",
					s3Key, head.Exists, head.Size, size, head.SHA256, shaHex)
				recordErr(err)
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: s3Key, Size: size, SHA256: shaHex, Action: "error", Error: err.Error(),
				})
				continue
			}

			meta := TieredMeta{
				Version:  TieredSidecarVersion,
				S3Key:    s3Key,
				SHA256:   shaHex,
				Size:     size,
				TieredAt: nowFn().UTC().Format(time.RFC3339),
			}
			if err := writeTieredSidecar(sidecarPath, meta); err != nil {
				recordErr(err)
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: s3Key, Size: size, SHA256: shaHex, Action: "error", Error: err.Error(),
				})
				continue
			}

			// Final safety gate before deleting local .seg: .idx and .tiered.json
			// exist and .seg still names the exact file we hashed and uploaded.
			if _, err := os.Lstat(idxPath); err != nil {
				err = fmt.Errorf("tapestore: index disappeared before eviction of %s: %w", segPath, err)
				recordErr(err)
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: s3Key, Size: size, SHA256: shaHex, Action: "error", Error: err.Error(),
				})
				continue
			}
			if _, err := readTieredSidecar(sidecarPath); err != nil {
				err = fmt.Errorf("tapestore: sidecar check failed before eviction of %s: %w", segPath, err)
				recordErr(err)
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: s3Key, Size: size, SHA256: shaHex, Action: "error", Error: err.Error(),
				})
				continue
			}
			curInfo, err := os.Lstat(segPath)
			if err != nil || !os.SameFile(curInfo, origInfo) {
				rep.SkippedAlready++
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, Action: "skipped", Skip: "replaced_during_tier",
				})
				continue
			}
			if err := os.Remove(segPath); err != nil {
				recordErr(fmt.Errorf("tapestore: remove local segment %s: %w", segPath, err))
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: s3Key, Size: size, SHA256: shaHex, Action: "error", Error: err.Error(),
				})
				continue
			}
			_ = realSyncDir(dir)

			rep.Tiered++
			rep.BytesTiered += size
			processed++
			rep.Results = append(rep.Results, TieredSegmentResult{
				Computer: computerID,
				Segno:    segno,
				S3Key:    s3Key,
				Size:     size,
				SHA256:   shaHex,
				Action:   "tiered",
			})
			if opts.Progress != nil {
				opts.Progress(fmt.Sprintf("tiered %s/%s (%d bytes, sha256=%s) -> %s",
					computerID, SegmentFileName(segno), size, shaHex, s3Key))
			}
		}
	}

	return rep, firstErr
}

// RehydrateOptions configures RehydrateTieredSegments.
type RehydrateOptions struct {
	// Computers limits rehydration to these computer IDs when non-empty.
	Computers []string
	// MaxFiles bounds how many tiered segments are restored in one call; <= 0 means unlimited.
	MaxFiles int
	// DryRun lists eligible tiered segments without downloading or modifying disk.
	DryRun bool
	// Progress receives optional status lines as segments are processed.
	Progress func(string)
}

// RehydrateReport summarizes one RehydrateTieredSegments run.
type RehydrateReport struct {
	ArtifactsRoot    string                `json:"artifacts_root"`
	DryRun           bool                  `json:"dry_run"`
	ComputersScanned int                   `json:"computers_scanned"`
	SidecarsScanned  int                   `json:"sidecars_scanned"`
	Rehydrated       int                   `json:"rehydrated"`
	WouldRehydrate   int                   `json:"would_rehydrate"`
	SkippedLocal     int                   `json:"skipped_local"`
	Errors           int                   `json:"errors"`
	BytesRehydrated  int64                 `json:"bytes_rehydrated"`
	Results          []TieredSegmentResult `json:"results,omitempty"`
}

// RehydrateTieredSegments downloads tiered segments from S3 back to local
// tape-seg/<computerID>/seg-NNNNNN.seg, verifying exact SHA-256, byte size, and
// sealed header against <seg>.tiered.json and .idx before atomically installing
// the local .seg (0640) and removing the .tiered.json sidecar. S3 objects are
// left intact. This is the documented rollback/untier path prior to reverting
// cold-tiering support.
func RehydrateTieredSegments(ctx context.Context, artifactsRoot string, fetcher ColdFetcher, opts RehydrateOptions) (RehydrateReport, error) {
	root := filepath.Clean(artifactsRoot)
	rep := RehydrateReport{
		ArtifactsRoot: root,
		DryRun:        opts.DryRun,
	}
	if !opts.DryRun && fetcher == nil {
		return rep, errors.New("tapestore: cold fetcher is required for rehydration")
	}

	segRoot := filepath.Join(root, SegDirName)
	computers, err := selectTierComputers(segRoot, opts.Computers)
	if err != nil {
		return rep, err
	}

	var firstErr error
	recordErr := func(err error) {
		rep.Errors++
		if firstErr == nil {
			firstErr = err
		}
	}

	processed := 0
	for _, computerID := range computers {
		if ctx.Err() != nil {
			recordErr(ctx.Err())
			break
		}
		if opts.MaxFiles > 0 && processed >= opts.MaxFiles {
			break
		}
		dir := filepath.Join(segRoot, computerID)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			recordErr(fmt.Errorf("tapestore: list %s: %w", dir, err))
			continue
		}
		rep.ComputersScanned++

		var segnos []uint64
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if !strings.HasSuffix(name, ".tiered.json") {
				continue
			}
			base := strings.TrimSuffix(name, ".tiered.json")
			segno, ext, ok := parseSegName(base)
			if !ok || ext != "seg" {
				continue
			}
			segnos = append(segnos, segno)
		}
		sort.Slice(segnos, func(i, j int) bool { return segnos[i] < segnos[j] })

		for _, segno := range segnos {
			if ctx.Err() != nil {
				recordErr(ctx.Err())
				break
			}
			if opts.MaxFiles > 0 && processed >= opts.MaxFiles {
				break
			}
			rep.SidecarsScanned++

			segPath := filepath.Join(dir, SegmentFileName(segno))
			idxPath := filepath.Join(dir, IndexFileName(segno))
			sidecarPath := TieredSidecarPath(segPath)

			meta, err := readTieredSidecar(sidecarPath)
			if err != nil {
				recordErr(err)
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, Action: "error", Error: err.Error(),
				})
				continue
			}

			// Verify sealed index exists and agrees on size.
			if _, err := os.Lstat(idxPath); err != nil {
				err = fmt.Errorf("tapestore: index missing for tiered segment %s/%s: %w", computerID, SegmentFileName(segno), err)
				recordErr(err)
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: err.Error(),
				})
				continue
			}

			// If local .seg already exists and matches expected size + hash, remove stale sidecar cleanly.
			if fi, serr := os.Lstat(segPath); serr == nil {
				if !fi.Mode().IsRegular() || fi.Size() != meta.Size {
					err := fmt.Errorf("tapestore: existing local %s disagrees with sidecar (size=%d expected=%d)", segPath, fi.Size(), meta.Size)
					recordErr(err)
					rep.Results = append(rep.Results, TieredSegmentResult{
						Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: err.Error(),
					})
					continue
				}
				if err := verifyCachedSegment(segPath, meta.Size, meta.SHA256, segno, computerID); err != nil {
					recordErr(err)
					rep.Results = append(rep.Results, TieredSegmentResult{
						Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: err.Error(),
					})
					continue
				}
				if !opts.DryRun {
					_ = os.Remove(sidecarPath)
					_ = realSyncDir(dir)
				}
				rep.SkippedLocal++
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "skipped", Skip: "already_local",
				})
				continue
			} else if !errors.Is(serr, fs.ErrNotExist) {
				recordErr(fmt.Errorf("tapestore: stat %s: %w", segPath, serr))
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: serr.Error(),
				})
				continue
			}

			if opts.DryRun {
				rep.WouldRehydrate++
				rep.BytesRehydrated += meta.Size
				processed++
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "would_rehydrate",
				})
				if opts.Progress != nil {
					opts.Progress(fmt.Sprintf("dry-run would rehydrate %s/%s (%d bytes) <- %s",
						computerID, SegmentFileName(segno), meta.Size, meta.S3Key))
				}
				continue
			}

			tmpFile, err := os.CreateTemp(dir, ".rehydrate-*.tmp")
			if err != nil {
				recordErr(fmt.Errorf("tapestore: create rehydrate temp in %s: %w", dir, err))
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: err.Error(),
				})
				continue
			}
			tmpPath := tmpFile.Name()
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)

			n, err := fetcher.Fetch(ctx, meta.S3Key, tmpPath, meta.SHA256)
			if err != nil {
				_ = os.Remove(tmpPath)
				recordErr(fmt.Errorf("tapestore: fetch %s: %w", meta.S3Key, err))
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: err.Error(),
				})
				continue
			}
			if n != meta.Size {
				_ = os.Remove(tmpPath)
				err := fmt.Errorf("tapestore: fetched %s size %d != sidecar %d", meta.S3Key, n, meta.Size)
				recordErr(err)
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: err.Error(),
				})
				continue
			}
			if err := verifyCachedSegment(tmpPath, meta.Size, meta.SHA256, segno, computerID); err != nil {
				_ = os.Remove(tmpPath)
				recordErr(err)
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: err.Error(),
				})
				continue
			}
			if err := os.Chmod(tmpPath, 0o640); err != nil {
				_ = os.Remove(tmpPath)
				recordErr(fmt.Errorf("tapestore: chmod %s: %w", tmpPath, err))
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: err.Error(),
				})
				continue
			}
			if f, ferr := os.OpenFile(tmpPath, os.O_RDONLY, 0); ferr == nil {
				_ = f.Sync()
				_ = f.Close()
			}
			if err := os.Rename(tmpPath, segPath); err != nil {
				_ = os.Remove(tmpPath)
				recordErr(fmt.Errorf("tapestore: install rehydrated %s: %w", segPath, err))
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: err.Error(),
				})
				continue
			}
			_ = realSyncDir(dir)
			// Verify openSealed succeeds on the restored local file before removing sidecar.
			if _, err := openSealed(dir, computerID, segno); err != nil {
				recordErr(fmt.Errorf("tapestore: verify rehydrated %s: %w", segPath, err))
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: err.Error(),
				})
				continue
			}
			if err := os.Remove(sidecarPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				recordErr(fmt.Errorf("tapestore: remove sidecar %s: %w", sidecarPath, err))
				rep.Results = append(rep.Results, TieredSegmentResult{
					Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "error", Error: err.Error(),
				})
				continue
			}
			_ = realSyncDir(dir)

			rep.Rehydrated++
			rep.BytesRehydrated += meta.Size
			processed++
			rep.Results = append(rep.Results, TieredSegmentResult{
				Computer: computerID, Segno: segno, S3Key: meta.S3Key, Size: meta.Size, SHA256: meta.SHA256, Action: "rehydrated",
			})
			if opts.Progress != nil {
				opts.Progress(fmt.Sprintf("rehydrated %s/%s (%d bytes, sha256=%s) <- %s",
					computerID, SegmentFileName(segno), meta.Size, meta.SHA256, meta.S3Key))
			}
		}
	}

	return rep, firstErr
}

func selectTierComputers(segRoot string, filter []string) ([]string, error) {
	if len(filter) > 0 {
		out := make([]string, 0, len(filter))
		seen := map[string]bool{}
		for _, raw := range filter {
			id := strings.TrimSpace(raw)
			if id == "" {
				continue
			}
			if !ValidComputerID(id) {
				return nil, fmt.Errorf("tapestore: invalid computer id %q", id)
			}
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
		sort.Strings(out)
		return out, nil
	}
	entries, err := os.ReadDir(segRoot)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("tapestore: list %s: %w", segRoot, err)
	}
	var out []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if ValidComputerID(entry.Name()) {
			out = append(out, entry.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

func hashFileAndSize(path string, expectedSize int64) (string, int64, error) {
	f, err := openRegular(path, os.O_RDONLY, 0)
	if err != nil {
		return "", 0, fmt.Errorf("tapestore: open %s: %w", path, err)
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, fmt.Errorf("tapestore: hash %s: %w", path, err)
	}
	if n != expectedSize {
		return "", 0, fmt.Errorf("tapestore: %s size changed during read (%d != %d)", path, n, expectedSize)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
