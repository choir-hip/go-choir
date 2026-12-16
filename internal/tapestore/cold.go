package tapestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
)

const (
	// DefaultColdCacheBytes is the default bounded local cold-cache size (1 GiB).
	DefaultColdCacheBytes int64 = 1 << 30
	// DefaultTierMinAge is the default minimum age before a sealed segment is
	// eligible for S3 cold tiering (14 days).
	DefaultTierMinAge = 14 * 24 * time.Hour
	// TieredSidecarVersion is the current schema version of <seg>.tiered.json.
	TieredSidecarVersion = 1

	maxSidecarBytes = 64 << 10
)

var errColdFetch = errors.New("tapestore: cold segment fetch failed")

// ColdFetcher retrieves a cold-tiered segment file from cold storage to
// dstPath, verifying expectedSHA256 before installing atomically.
type ColdFetcher interface {
	Fetch(ctx context.Context, s3Key, dstPath, expectedSHA256 string) (int64, error)
}

// ColdObjectMeta describes a cold object returned by ColdSegmentStore.HeadObject.
type ColdObjectMeta struct {
	Exists bool
	Size   int64
	SHA256 string
	ETag   string
}

// ColdSegmentStore uploads and verifies sealed segments in cold storage.
type ColdSegmentStore interface {
	ColdFetcher
	Prefix() string
	PutFile(ctx context.Context, key, localPath, sha256Hex string, size int64) error
	HeadObject(ctx context.Context, key string) (ColdObjectMeta, error)
}

// TieredMeta is the JSON schema written to <segFile>.tiered.json beside the
// local .idx when a sealed segment has been verified in S3 and evicted locally.
type TieredMeta struct {
	Version  int    `json:"version"`
	S3Key    string `json:"s3_key"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	TieredAt string `json:"tiered_at"`
}

func (m *TieredMeta) validate() error {
	if m == nil {
		return errors.New("nil tiered metadata")
	}
	if m.Version != TieredSidecarVersion {
		return fmt.Errorf("unsupported tiered sidecar version %d", m.Version)
	}
	if strings.TrimSpace(m.S3Key) == "" {
		return errors.New("empty s3_key in tiered sidecar")
	}
	if !ValidDigest(m.SHA256) {
		return fmt.Errorf("invalid sha256 %q in tiered sidecar", m.SHA256)
	}
	if m.Size <= 0 || m.Size > maxSegmentSize {
		return fmt.Errorf("invalid size %d in tiered sidecar", m.Size)
	}
	if m.TieredAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, m.TieredAt); err != nil {
			return fmt.Errorf("invalid tiered_at %q in tiered sidecar: %w", m.TieredAt, err)
		}
	}
	return nil
}

func readTieredSidecar(path string) (*TieredMeta, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > maxSidecarBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, maxSidecarBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m TieredMeta
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := m.validate(); err != nil {
		return nil, fmt.Errorf("validate %s: %w", path, err)
	}
	return &m, nil
}

func writeTieredSidecar(path string, meta TieredMeta) error {
	if err := meta.validate(); err != nil {
		return err
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("tapestore: create tiered sidecar temp: %w", err)
	}
	tmpPath := tmp.Name()
	installed := false
	defer func() {
		_ = tmp.Close()
		if !installed {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("tapestore: write tiered sidecar: %w", err)
	}
	if err := tmp.Chmod(0o640); err != nil {
		return fmt.Errorf("tapestore: chmod tiered sidecar: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("tapestore: fsync tiered sidecar: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("tapestore: close tiered sidecar: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("tapestore: rename tiered sidecar: %w", err)
	}
	installed = true
	if err := realSyncDir(dir); err != nil {
		return fmt.Errorf("tapestore: fsync directory after tiered sidecar: %w", err)
	}
	return nil
}

// SetColdFetcher attaches a ColdFetcher and bounded local cache for reading
// tiered sealed segments whose local .seg has been evicted. If cacheDir is
// empty, it defaults to <artifactsRoot>/cold-cache/tape-seg. If maxCacheBytes
// <= 0, it defaults to DefaultColdCacheBytes (1 GiB).
func (r *Reader) SetColdFetcher(fetcher ColdFetcher, cacheDir string, maxCacheBytes int64) {
	if r == nil {
		return
	}
	if strings.TrimSpace(cacheDir) == "" {
		cacheDir = filepath.Join(r.root, "cold-cache", SegDirName)
	}
	if maxCacheBytes <= 0 {
		maxCacheBytes = DefaultColdCacheBytes
	}
	r.coldMu.Lock()
	r.coldFetcher = fetcher
	r.coldCacheDir = filepath.Clean(cacheDir)
	r.coldMaxBytes = maxCacheBytes
	r.coldMu.Unlock()
}

type coldFlight struct {
	wg        sync.WaitGroup
	fromCache bool
	err       error
}

func (r *Reader) doColdFlight(key string, fn func() (bool, error)) (bool, error) {
	r.coldFlightMu.Lock()
	if r.coldFlights == nil {
		r.coldFlights = map[string]*coldFlight{}
	}
	if call, ok := r.coldFlights[key]; ok {
		r.coldFlightMu.Unlock()
		call.wg.Wait()
		return call.fromCache, call.err
	}
	call := &coldFlight{}
	call.wg.Add(1)
	r.coldFlights[key] = call
	r.coldFlightMu.Unlock()

	call.fromCache, call.err = fn()

	r.coldFlightMu.Lock()
	delete(r.coldFlights, key)
	r.coldFlightMu.Unlock()
	call.wg.Done()
	return call.fromCache, call.err
}

// openSealedSegFile opens the sealed segment's .seg file, resolving through the
// bounded cold-cache and ColdFetcher when the segment has been tiered locally.
func (r *Reader) openSealedSegFile(s *sealedSeg) (*os.File, error) {
	f, err := openRegular(s.segPath, os.O_RDONLY, 0)
	if err == nil {
		return f, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("tapestore: open segment %s: %w", s.segPath, err)
	}

	tiered := s.getTiered()
	if tiered == nil {
		sidecar, serr := readTieredSidecar(TieredSidecarPath(s.segPath))
		if serr != nil {
			return nil, corruptf("computer %s segment %d: segment file absent and tiered sidecar invalid: %v", s.computer, s.segno, serr)
		}
		if sidecar.Size != s.segSize {
			return nil, corruptf("computer %s segment %d: tiered sidecar size %d disagrees with index sealed %d", s.computer, s.segno, sidecar.Size, s.segSize)
		}
		s.setTiered(sidecar)
		tiered = sidecar
	}

	if r == nil {
		return nil, fmt.Errorf("%w: computer %s segment %d", ErrColdStoreUnavailable, s.computer, s.segno)
	}
	return r.openTieredCacheFile(s, tiered)
}

func (r *Reader) openTieredCacheFile(s *sealedSeg, tiered *TieredMeta) (*os.File, error) {
	r.coldMu.RLock()
	fetcher := r.coldFetcher
	cacheDir := r.coldCacheDir
	maxBytes := r.coldMaxBytes
	r.coldMu.RUnlock()

	if fetcher == nil {
		r.coldFetchErrors.Add(1)
		return nil, fmt.Errorf("%w: computer %s segment %d (%s)", ErrColdStoreUnavailable, s.computer, s.segno, tiered.S3Key)
	}
	if cacheDir == "" {
		cacheDir = filepath.Join(r.root, "cold-cache", SegDirName)
	}
	if maxBytes <= 0 {
		maxBytes = DefaultColdCacheBytes
	}

	cachePath := filepath.Join(cacheDir, s.computer, SegmentFileName(s.segno))
	flightKey := s.computer + "/" + SegmentFileName(s.segno)

	for attempt := 0; attempt < 2; attempt++ {
		if f, ok := r.tryOpenCached(cachePath, tiered.Size); ok {
			r.coldCacheHits.Add(1)
			return f, nil
		}

		fromCache, err := r.doColdFlight(flightKey, func() (bool, error) {
			r.coldCacheMu.Lock()
			if f, ok := tryOpenValidCachedLocked(cachePath, tiered.Size); ok {
				_ = f.Close()
				r.coldCacheMu.Unlock()
				return true, nil
			}
			r.coldCacheMu.Unlock()

			if err := os.MkdirAll(filepath.Dir(cachePath), 0o750); err != nil {
				r.coldFetchErrors.Add(1)
				return false, fmt.Errorf("%w: create cache dir: %v", errColdFetch, err)
			}
			fetchCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			_, err := fetcher.Fetch(fetchCtx, tiered.S3Key, cachePath, tiered.SHA256)
			cancel()
			if err != nil {
				_ = os.Remove(cachePath)
				r.coldFetchErrors.Add(1)
				return false, fmt.Errorf("%w: %v", errColdFetch, err)
			}
			if err := verifyCachedSegment(cachePath, tiered.Size, tiered.SHA256, s.segno, s.computer); err != nil {
				_ = os.Remove(cachePath)
				r.coldFetchErrors.Add(1)
				return false, fmt.Errorf("%w: %w", errColdFetch, err)
			}

			r.coldCacheMu.Lock()
			now := time.Now()
			_ = os.Chtimes(cachePath, now, now)
			r.evictColdCacheLocked(cacheDir, maxBytes, cachePath)
			r.coldCacheMu.Unlock()

			r.coldHits.Add(1)
			return false, nil
		})
		if err != nil {
			return nil, err
		}
		if fromCache {
			// Another goroutine populated the cache right as we entered.
			if f, ok := r.tryOpenCached(cachePath, tiered.Size); ok {
				r.coldCacheHits.Add(1)
				return f, nil
			}
		}
		r.coldCacheMu.Lock()
		f, ok := tryOpenValidCachedLocked(cachePath, tiered.Size)
		r.coldCacheMu.Unlock()
		if ok {
			return f, nil
		}
	}
	r.coldFetchErrors.Add(1)
	return nil, fmt.Errorf("%w: cached segment %s disappeared before open", errColdFetch, cachePath)
}

func (r *Reader) tryOpenCached(cachePath string, expectedSize int64) (*os.File, bool) {
	r.coldCacheMu.Lock()
	defer r.coldCacheMu.Unlock()
	return tryOpenValidCachedLocked(cachePath, expectedSize)
}

func tryOpenValidCachedLocked(cachePath string, expectedSize int64) (*os.File, bool) {
	f, err := openRegular(cachePath, os.O_RDONLY, 0)
	if err != nil {
		return nil, false
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != expectedSize {
		_ = f.Close()
		_ = os.Remove(cachePath)
		return nil, false
	}
	now := time.Now()
	_ = os.Chtimes(cachePath, now, now)
	return f, true
}

func verifyCachedSegment(path string, expectedSize int64, expectedSHA256 string, segno uint64, computerID string) error {
	f, err := openRegular(path, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() != expectedSize {
		return fmt.Errorf("%w: cached segment size %d != expected %d", ErrDigestMismatch, info.Size(), expectedSize)
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if n != expectedSize {
		return fmt.Errorf("%w: read %d of %d bytes", ErrDigestMismatch, n, expectedSize)
	}
	gotHex := hex.EncodeToString(h.Sum(nil))
	if gotHex != expectedSHA256 {
		return fmt.Errorf("%w: cached segment sha256 %s != expected %s", ErrDigestMismatch, gotHex, expectedSHA256)
	}
	head := make([]byte, segHeaderSize)
	if err := readFull(f, head, 0); err != nil {
		return err
	}
	return checkSegHeader(head, segno, computerID)
}

type cachedEntry struct {
	path    string
	size    int64
	modTime time.Time
}

func (r *Reader) evictColdCacheLocked(cacheDir string, maxBytes int64, keepPath string) {
	var entries []cachedEntry
	var total int64
	_ = filepath.WalkDir(cacheDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			return nil
		}
		total += info.Size()
		entries = append(entries, cachedEntry{
			path:    path,
			size:    info.Size(),
			modTime: info.ModTime(),
		})
		return nil
	})
	if total <= maxBytes {
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].modTime.Equal(entries[j].modTime) {
			return entries[i].modTime.Before(entries[j].modTime)
		}
		return entries[i].path < entries[j].path
	})
	cleanKeep := filepath.Clean(keepPath)
	for _, e := range entries {
		if total <= maxBytes {
			break
		}
		if filepath.Clean(e.path) == cleanKeep {
			continue
		}
		if err := os.Remove(e.path); err == nil {
			total -= e.size
		}
	}
}
