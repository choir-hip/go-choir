package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/s3cold"
)

// Cold-tiered capture bodies (K11 D3b). A capture body is content-addressed at
// <artifactsRoot>/capture-bodies/<hash[:2]>/<hash>; once it is older than 30
// days choir-cold-tier moves it to S3 at
// <coldPrefix>/capture-bodies/<hash[:2]>/<hash>, the same relative name, and
// removes the local file. There is no sidecar: the name is the hash, so the
// object's key and its expected SHA-256 are both derived from the hash a row
// already carries (a million tiny sidecars would cost a million inodes).
//
// CaptureBodyStore reads such a body back through a bounded local cache at
// <artifactsRoot>/cold-cache/capture-bodies. Every byte returned from the cache
// or from S3 is checked against its hash; an object S3 does not have is
// os.ErrNotExist (HTTP 404 upstream), while a failed or corrupt fetch is an
// error, never a 404.

// DefaultCaptureColdCacheBytes bounds the capture-body read-through cache.
const DefaultCaptureColdCacheBytes int64 = 512 << 20

// captureColdFetchTimeout bounds one S3 download of one body (bodies are at
// most a few MiB; this is a deadline, not a pacer).
const captureColdFetchTimeout = 60 * time.Second

// captureBodiesColdDir is the capture-bodies directory name under the
// artifacts root and under the cold prefix.
const captureBodiesColdDir = "capture-bodies"

// CaptureColdClient is what the read-through needs of S3; *s3cold.Client
// satisfies it.
type CaptureColdClient interface {
	Prefix() string
	GetToFile(ctx context.Context, key, dstPath, expectedSHA256 string) (int64, error)
}

// CaptureColdStats counts the read-through's work since start.
type CaptureColdStats struct {
	// ColdHits counts bodies downloaded from S3 on a cache miss.
	ColdHits uint64 `json:"cold_hits"`
	// ColdCacheHits counts bodies served from the bounded local cache.
	ColdCacheHits uint64 `json:"cold_cache_hits"`
	// ColdFetchErrors counts failed fetches (transport, 5xx, digest mismatch,
	// an unreadable cache). A genuine S3 404 is not one.
	ColdFetchErrors uint64 `json:"cold_fetch_errors"`
}

// CaptureBodiesHealth is the corpusd /health "capture_bodies" block.
type CaptureBodiesHealth struct {
	// ColdEnabled says whether a cold store is attached.
	ColdEnabled bool `json:"cold_enabled"`
	CaptureColdStats
}

type captureColdFlight struct {
	done chan struct{}
	body []byte
	err  error
}

// captureCold is the read-through state; the two stores of one host process
// (the service's and the object-graph handler's) share one, so the counters and
// the cache bound are the process's.
type captureCold struct {
	client   CaptureColdClient
	cacheDir string
	maxBytes int64

	// cacheMu serializes cache reads, writes and eviction. inFlight counts,
	// per cache path, the fetches that have begun (GetToFile renames the file
	// into place outside cacheMu) and not yet read their body back; eviction
	// never removes such a path, so one fetch cannot evict another's file
	// between its rename and its verified read.
	cacheMu  sync.Mutex
	inFlight map[string]int

	// afterGet, when set (tests only), runs after a successful download and
	// before the fetch takes cacheMu.
	afterGet func(hash string)

	flightMu sync.Mutex
	flights  map[string]*captureColdFlight

	hits, cacheHits, fetchErrors atomic.Uint64
}

// SetColdStore attaches the S3 cold store: a body absent from local disk is
// read through client, kept in a bounded LRU cache at cacheDir. An empty
// cacheDir is <artifactsRoot>/cold-cache/capture-bodies; maxCacheBytes <= 0 is
// DefaultCaptureColdCacheBytes. A nil client detaches it.
func (s *CaptureBodyStore) SetColdStore(client CaptureColdClient, cacheDir string, maxCacheBytes int64) {
	if s == nil {
		return
	}
	s.coldMu.Lock()
	defer s.coldMu.Unlock()
	if client == nil {
		s.cold = nil
		return
	}
	if strings.TrimSpace(cacheDir) == "" {
		cacheDir = filepath.Join(filepath.Dir(s.root), "cold-cache", captureBodiesColdDir)
	}
	if maxCacheBytes <= 0 {
		maxCacheBytes = DefaultCaptureColdCacheBytes
	}
	s.cold = &captureCold{
		client:   client,
		cacheDir: filepath.Clean(cacheDir),
		maxBytes: maxCacheBytes,
		flights:  map[string]*captureColdFlight{},
		inFlight: map[string]int{},
	}
}

// ShareColdStore makes s read through the same cold store, cache and counters
// as from.
func (s *CaptureBodyStore) ShareColdStore(from *CaptureBodyStore) {
	if s == nil || from == nil || s == from {
		return
	}
	from.coldMu.RLock()
	c := from.cold
	from.coldMu.RUnlock()
	s.coldMu.Lock()
	s.cold = c
	s.coldMu.Unlock()
}

func (s *CaptureBodyStore) coldStore() *captureCold {
	if s == nil {
		return nil
	}
	s.coldMu.RLock()
	defer s.coldMu.RUnlock()
	return s.cold
}

// ColdStats returns the read-through counters (zero with no cold store).
func (s *CaptureBodyStore) ColdStats() CaptureColdStats {
	c := s.coldStore()
	if c == nil {
		return CaptureColdStats{}
	}
	return CaptureColdStats{
		ColdHits:        c.hits.Load(),
		ColdCacheHits:   c.cacheHits.Load(),
		ColdFetchErrors: c.fetchErrors.Load(),
	}
}

// Health is the /health block for the store.
func (s *CaptureBodyStore) Health() *CaptureBodiesHealth {
	if s == nil {
		return nil
	}
	return &CaptureBodiesHealth{ColdEnabled: s.coldStore() != nil, CaptureColdStats: s.ColdStats()}
}

// captureColdKey is a body's S3 object key under prefix.
func captureColdKey(prefix, hash string) string {
	return path.Join(strings.Trim(prefix, "/"), captureBodiesColdDir, hash[:2], hash)
}

// coldBody returns the verified bytes of a cold-tiered body: from the cache
// when it holds it, else downloaded once (concurrent callers for one hash share
// the download). os.ErrNotExist when no cold store is set or S3 has no such
// object; any other failure is an error.
func (s *CaptureBodyStore) coldBody(hash string) ([]byte, error) {
	c := s.coldStore()
	if c == nil {
		return nil, os.ErrNotExist
	}
	hash = strings.ToLower(hash)
	cachePath := filepath.Join(c.cacheDir, hash[:2], hash)

	c.cacheMu.Lock()
	body, ok := readVerifiedCaptureBody(cachePath, hash)
	if ok {
		now := time.Now()
		_ = os.Chtimes(cachePath, now, now)
	}
	c.cacheMu.Unlock()
	if ok {
		c.cacheHits.Add(1)
		return body, nil
	}

	c.flightMu.Lock()
	if fl, running := c.flights[hash]; running {
		c.flightMu.Unlock()
		<-fl.done
		return fl.body, fl.err
	}
	fl := &captureColdFlight{done: make(chan struct{})}
	c.flights[hash] = fl
	c.flightMu.Unlock()

	fl.body, fl.err = c.fetch(hash, cachePath)
	c.flightMu.Lock()
	delete(c.flights, hash)
	c.flightMu.Unlock()
	close(fl.done)
	return fl.body, fl.err
}

// fetch downloads hash into the cache (GetToFile streams it, checks its
// SHA-256 and renames it into place), reads it back verified, then evicts the
// least recently used entries past the bound.
func (c *captureCold) fetch(hash, cachePath string) ([]byte, error) {
	hash = strings.ToLower(hash)
	ctx, cancel := context.WithTimeout(context.Background(), captureColdFetchTimeout)
	defer cancel()
	key := captureColdKey(c.client.Prefix(), hash)

	// The path is in flight from before GetToFile renames the file into place
	// until the body is read back and eviction has run, so a concurrent fetch
	// of another hash cannot evict it in between.
	c.cacheMu.Lock()
	if c.inFlight == nil {
		c.inFlight = map[string]int{}
	}
	c.inFlight[cachePath]++
	c.cacheMu.Unlock()
	release := func() { // callers hold cacheMu
		if c.inFlight[cachePath]--; c.inFlight[cachePath] <= 0 {
			delete(c.inFlight, cachePath)
		}
	}

	if _, err := c.client.GetToFile(ctx, key, cachePath, hash); err != nil {
		c.cacheMu.Lock()
		defer c.cacheMu.Unlock()
		defer release()
		if errors.Is(err, s3cold.ErrNotFound) {
			// Bare, so os.IsNotExist and errors.Is both see an absent body.
			return nil, os.ErrNotExist
		}
		_ = os.Remove(cachePath)
		c.fetchErrors.Add(1)
		return nil, fmt.Errorf("capture body %s: cold fetch: %w", hash, err)
	}
	if c.afterGet != nil {
		c.afterGet(hash)
	}
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	defer release()
	body, ok := readVerifiedCaptureBody(cachePath, hash)
	if !ok {
		c.fetchErrors.Add(1)
		return nil, fmt.Errorf("capture body %s: cold copy fails its hash", hash)
	}
	now := time.Now()
	_ = os.Chtimes(cachePath, now, now)
	evictCaptureColdCache(c.cacheDir, c.maxBytes, cachePath, c.inFlight)
	c.hits.Add(1)
	return body, nil
}

// readVerifiedCaptureBody reads a regular file and reports whether its bytes
// hash to hash. A file that does not (or is no regular file) is removed: it is
// a cache entry, and the next read fetches it again.
func readVerifiedCaptureBody(p, hash string) ([]byte, bool) {
	info, err := os.Lstat(p)
	if err != nil {
		return nil, false
	}
	if !info.Mode().IsRegular() {
		_ = os.Remove(p)
		return nil, false
	}
	body, err := os.ReadFile(p)
	if err != nil {
		return nil, false
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != hash {
		_ = os.Remove(p)
		return nil, false
	}
	return body, true
}

// evictCaptureColdCache removes the least recently used entries (oldest mtime
// first, name as tie-break) until the cache fits maxBytes, never keepPath and
// never a path with a fetch in flight (inFlight, guarded by the caller's
// cacheMu): one body larger than the bound is still served, and the cache may
// exceed the bound by the bodies being fetched until they finish.
func evictCaptureColdCache(cacheDir string, maxBytes int64, keepPath string, inFlight map[string]int) {
	type entry struct {
		path string
		size int64
		mod  time.Time
	}
	var entries []entry
	var total int64
	_ = filepath.WalkDir(cacheDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			return nil
		}
		total += info.Size()
		entries = append(entries, entry{p, info.Size(), info.ModTime()})
		return nil
	})
	if total <= maxBytes {
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].mod.Equal(entries[j].mod) {
			return entries[i].mod.Before(entries[j].mod)
		}
		return entries[i].path < entries[j].path
	})
	keep := filepath.Clean(keepPath)
	for _, e := range entries {
		if total <= maxBytes {
			break
		}
		if filepath.Clean(e.path) == keep || inFlight[filepath.Clean(e.path)] > 0 || inFlight[e.path] > 0 {
			continue
		}
		if err := os.Remove(e.path); err == nil {
			total -= e.size
		}
	}
}
