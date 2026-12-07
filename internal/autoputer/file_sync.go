package autoputer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/filecas"
	"github.com/yusefmosiah/go-choir/internal/ownerfiles"
)

const (
	fileSyncChunkSize         = 4 << 20
	defaultFileSyncInterval   = 15 * time.Minute
	fileSyncScanInterval      = 2 * time.Minute
	fileRootManifestMediaType = "application/vnd.choir.file-root-manifest+json"

	// fileSyncMaxPendingBytes bounds the sealed chunks one question and its
	// uploads hold in memory (the guest has about 4 GiB, the runtime a 2 GiB
	// soft limit).
	fileSyncMaxPendingBytes = 64 << 20

	// fileSyncUnrootedTrust is how long the guest believes the host still
	// holds a chunk it uploaded and no recorded root names yet: half of the
	// host's upload grace (filecas.ChunkUploadGrace, which the host's sweep
	// uses too), so a clock that runs slow or a pause still leaves a margin.
	// Age is read from wall time. A belief past it is not used: the file is
	// sent again. The host's refusal of a root that names a chunk it lacks
	// (409) is the backstop for a belief that is wrong sooner.
	fileSyncUnrootedTrust = filecas.UnrootedTrust
)

// errFileSyncHostLacksChunk: the host refused a root because it does not hold
// a chunk the guest believed it held.
var errFileSyncHostLacksChunk = errors.New("file sync: the host does not hold a chunk the root names")

type cachedSyncedFile struct {
	size    int64
	modTime time.Time
	entry   filecas.FileEntry
	// ackedAt is when the host acknowledged this file's chunks in a pass
	// that has not (yet) recorded a root; zero once a recorded root names
	// them. Only the unrooted are subject to fileSyncUnrootedTrust.
	ackedAt time.Time
}

type fileSyncResult struct {
	root           string
	files          int
	chunksUploaded int
}

type pendingChunk struct {
	digest string
	sealed []byte
}

type pendingFile struct {
	rel    string
	cached cachedSyncedFile
	chunks map[string]bool
}

type pendingFileRootCitation struct {
	root     string
	manifest []byte
}

// fileSync uploads encrypted, content-addressed snapshots of the guest Files
// root. Its cache is deliberately in-memory: the platform's immutable chunk PUT
// makes a reboot safe, while a live guest avoids re-uploading unchanged files.
type fileSync struct {
	filesRoot   string
	platformURL string
	capability  func(context.Context) (string, error)
	computerID  string
	chunkSize   int
	cipher      *computerevent.PrivateArtifactCipher
	head        func(context.Context) (uint64, error)
	appender    *computerevent.ComputerEventAppender
	httpClient  *http.Client
	// now is the clock; tests set it.
	now func() time.Time
	// maxPendingBytes bounds the sealed chunks held in memory between the
	// held-chunks question and their upload.
	maxPendingBytes int

	// Per pass (mu held): chunks sealed and not yet confirmed on the host,
	// the files whose chunks are all in this list or already confirmed, and
	// whether the host answered the batch question as an unknown route.
	pending      []pendingChunk
	pendingBytes int
	pendingFiles []pendingFile
	noBatch      bool
	// confirmed: every digest the host held or acknowledged this pass,
	// across all flushes; a file is cached once all its chunks are in it.
	confirmed map[string]bool

	mu         sync.Mutex
	fileCache  map[string]cachedSyncedFile
	chunkCache map[string]map[string]bool
	// cacheIsTree: fileCache is the whole tree a root recorded or hydration
	// restored this boot, so a scan can compare against it.
	cacheIsTree     bool
	pendingCitation *pendingFileRootCitation

	lastHydratedRoot string
	// freshVolume: this realization's persistent volume is new (its privacy
	// key had to be delivered over an existing chain). The image-seeded
	// files root is then not the owner's tree: hydration must restore the
	// latest durable root over it, and sync must refuse until it has (O21;
	// docs/problems/fresh-realization-skips-file-hydration-2026-10-09.md).
	// It mirrors the durable marker beside the files root, so a restart
	// before hydration keeps the protection.
	freshVolume bool
	// hydrationSettled: a HydrateIfNeeded call has returned without error.
	hydrationSettled atomic.Bool
}

// freshVolumeMarkerPath is beside the files root, never inside it, so sync
// never publishes it and hydration never replaces it.
func freshVolumeMarkerPath(filesRoot string) string {
	return filepath.Clean(filesRoot) + ".fresh-volume"
}

// MarkFreshVolume durably records that this volume's files root is the image
// seed, not the owner's tree. Boot writes it before the privacy key is
// delivered: a crash between the two must leave the volume marked, never a
// key without the mark. Only a completed hydration (or a computer with no
// recorded root) removes it.
func MarkFreshVolume(filesRoot string) error {
	path := freshVolumeMarkerPath(filesRoot)
	if err := ownerfiles.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("file sync: fresh-volume marker directory: %w", err)
	}
	if err := ownerfiles.WriteFile(path, []byte("fresh volume: hydrate the latest root before publishing\n"), 0o600); err != nil {
		return fmt.Errorf("file sync: write fresh-volume marker: %w", err)
	}
	return nil
}

func freshVolumeMarked(filesRoot string) bool {
	_, err := os.Stat(freshVolumeMarkerPath(filesRoot))
	return err == nil
}

// clearFreshVolumeMarker runs only after the hydrated tree is installed.
func clearFreshVolumeMarker(filesRoot string) error {
	path := freshVolumeMarkerPath(filesRoot)
	if err := ownerfiles.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("file sync: clear fresh-volume marker: %w", err)
	}
	return syncDir(filepath.Dir(path))
}

func syncDir(dir string) error {
	handle, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("file sync: open %s for sync: %w", dir, err)
	}
	err = handle.Sync()
	if closeErr := handle.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("file sync: sync %s: %w", dir, err)
	}
	return nil
}

// errFileSyncHydrationPending: a fresh volume has not restored the owner's
// latest root yet; publishing now would replace it with the image seed.
var errFileSyncHydrationPending = errors.New("file sync: fresh volume not yet hydrated from the latest root")

func newFileSync(filesRoot, platformURL string, capability func(context.Context) (string, error), computerID string, cipher *computerevent.PrivateArtifactCipher, head func(context.Context) (uint64, error), appender *computerevent.ComputerEventAppender) *fileSync {
	return &fileSync{
		filesRoot:   filesRoot,
		platformURL: strings.TrimRight(platformURL, "/"),
		capability:  capability,
		computerID:  computerID,
		chunkSize:   fileSyncChunkSize,
		cipher:      cipher,
		head:        head,
		appender:    appender,
		httpClient:  &http.Client{Timeout: 30 * time.Second},
		now:         func() time.Time { return time.Now().Round(0) }, // wall time: no monotonic reading, which a paused VM does not advance

		maxPendingBytes: fileSyncMaxPendingBytes,
		fileCache:       make(map[string]cachedSyncedFile),
		chunkCache:      make(map[string]map[string]bool),
		freshVolume:     strings.TrimSpace(filesRoot) != "" && freshVolumeMarked(filesRoot),
	}
}

// changedSinceSync says the files tree differs from what the last recorded
// root synced: a file added, removed, or with a new size or mtime. It only
// stats, so the loop can ask often. Before the first sync of a boot every
// tree counts as changed.
func (s *fileSync) changedSinceSync() bool {
	if s == nil || strings.TrimSpace(s.filesRoot) == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.cacheIsTree {
		return true
	}
	seen := 0
	changed := false
	err := filepath.WalkDir(s.filesRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == s.filesRoot {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(s.filesRoot, path)
		if err != nil {
			return err
		}
		cached, ok := s.fileCache[filepath.ToSlash(rel)]
		if !ok || cached.size != info.Size() || !cached.modTime.Equal(info.ModTime()) {
			changed = true
			return filepath.SkipAll
		}
		seen++
		return nil
	})
	return err != nil || changed || seen != len(s.fileCache)
}

// SyncOnce commits the current files root and returns its content root.
func (s *fileSync) SyncOnce(ctx context.Context) (string, error) {
	result, err := s.syncOnce(ctx)
	return result.root, err
}

// HydrateIfNeeded restores the latest CAS root when the local Files tree has
// no regular files, or when the volume is fresh (the image seed is not the
// owner's tree). Otherwise a local file always wins over a remote snapshot.
func (s *fileSync) HydrateIfNeeded(ctx context.Context) (int, error) {
	n, err := s.hydrateIfNeeded(ctx)
	if s != nil && err == nil {
		s.hydrationSettled.Store(true)
	}
	return n, err
}

// HydrationSettled says a HydrateIfNeeded call has completed without error:
// the files tree is the owner's, or there was nothing to restore. A tree that
// is merely empty because hydration failed or is pending is not settled.
func (s *fileSync) HydrationSettled() bool { return s != nil && s.hydrationSettled.Load() }

func (s *fileSync) hydrateIfNeeded(ctx context.Context) (int, error) {
	if s == nil || s.cipher == nil || strings.TrimSpace(s.filesRoot) == "" || strings.TrimSpace(s.platformURL) == "" || strings.TrimSpace(s.computerID) == "" {
		return 0, fmt.Errorf("file sync: incomplete configuration")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastHydratedRoot = ""

	hasFiles, err := hasRegularFiles(s.filesRoot)
	if err != nil {
		return 0, fmt.Errorf("file sync: inspect files root: %w", err)
	}
	if hasFiles && !s.freshVolume {
		return 0, nil
	}

	root, err := s.latestRoot(ctx)
	if err != nil {
		return 0, err
	}
	if root == "" {
		if s.freshVolume {
			if err := clearFreshVolumeMarker(s.filesRoot); err != nil {
				return 0, err
			}
		}
		s.freshVolume = false
		return 0, nil
	}
	manifestJSON, err := s.get(ctx, "/internal/computers/files/root?computer_id="+url.QueryEscape(s.computerID)+"&root="+url.QueryEscape(root))
	if err != nil {
		return 0, fmt.Errorf("file sync: fetch root %s: %w", root, err)
	}
	manifest, err := filecas.ParseManifest(manifestJSON)
	if err != nil {
		return 0, fmt.Errorf("file sync: parse root %s: %w", root, err)
	}
	if err := manifest.VerifyRoot(); err != nil {
		return 0, fmt.Errorf("file sync: verify root %s: %w", root, err)
	}
	if manifest.Root != root || manifest.ComputerID != s.computerID {
		return 0, fmt.Errorf("file sync: root %s does not belong to computer", root)
	}

	dek, err := s.cipher.ExportKeyForEscrow(ctx, s.computerID)
	if err != nil {
		return 0, fmt.Errorf("file sync: export DEK: %w", err)
	}
	defer clearBytes(dek)

	stagingDir := filepath.Clean(s.filesRoot) + ".hydrate-staging"
	_ = ownerfiles.RemoveAll(stagingDir)
	if err := ownerfiles.MkdirAll(stagingDir, 0o700); err != nil {
		return 0, fmt.Errorf("file sync: create staging directory: %w", err)
	}
	defer func() {
		_ = ownerfiles.RemoveAll(stagingDir)
	}()

	restored := 0
	for _, entry := range manifest.Files {
		rel, err := safeHydrationPath(entry.Path)
		if err != nil {
			return 0, fmt.Errorf("file sync: invalid manifest path %q: %w", entry.Path, err)
		}
		if err := s.hydrateFile(ctx, dek, stagingDir, rel, entry); err != nil {
			return 0, err
		}
		restored++
	}

	if err := swapHydrationTree(stagingDir, s.filesRoot); err != nil {
		return 0, fmt.Errorf("file sync: install hydrated tree: %w", err)
	}

	// Seed in-memory cache so subsequent syncs do not re-upload restored chunks
	for _, entry := range manifest.Files {
		rel, err := safeHydrationPath(entry.Path)
		if err != nil {
			continue
		}
		info, err := os.Stat(filepath.Join(s.filesRoot, filepath.FromSlash(rel)))
		if err == nil {
			pathChunks := make(map[string]bool)
			for _, ch := range entry.Chunks {
				pathChunks[ch] = true
			}
			s.fileCache[rel] = cachedSyncedFile{size: info.Size(), modTime: info.ModTime(), entry: entry}
			s.chunkCache[rel] = pathChunks
		}
	}

	if s.freshVolume {
		if err := clearFreshVolumeMarker(s.filesRoot); err != nil {
			return restored, err
		}
	}
	s.lastHydratedRoot = root
	s.freshVolume = false
	s.cacheIsTree = true
	return restored, nil
}

func (s *fileSync) hydratedRoot() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastHydratedRoot
}

func hasRegularFiles(root string) (bool, error) {
	info, err := os.Stat(root)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("files root is not a directory")
	}
	found := false
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path != root && entry.Type().IsRegular() {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found, err
}

func (s *fileSync) latestRoot(ctx context.Context) (string, error) {
	body, err := s.get(ctx, "/internal/computers/files/roots?computer_id="+url.QueryEscape(s.computerID)+"&limit=1")
	if err != nil {
		return "", fmt.Errorf("file sync: list roots: %w", err)
	}
	var response struct {
		Roots []struct {
			Root string `json:"root"`
		} `json:"roots"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return "", fmt.Errorf("file sync: decode roots: %w", err)
	}
	if len(response.Roots) == 0 {
		return "", nil
	}
	if strings.TrimSpace(response.Roots[0].Root) == "" {
		return "", fmt.Errorf("file sync: latest root is empty")
	}
	return response.Roots[0].Root, nil
}

func (s *fileSync) get(ctx context.Context, path string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.platformURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if err := s.authorize(request); err != nil {
		return nil, err
	}
	response, err := s.httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("status %d", response.StatusCode)
	}
	return io.ReadAll(response.Body)
}

func safeHydrationPath(path string) (string, error) {
	if path == "" || filepath.IsAbs(path) {
		return "", fmt.Errorf("path must be relative")
	}
	for _, component := range strings.Split(filepath.ToSlash(path), "/") {
		if component == ".." {
			return "", fmt.Errorf("path traversal")
		}
	}
	clean := filepath.Clean(filepath.FromSlash(path))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || filepath.IsAbs(clean) {
		return "", fmt.Errorf("path traversal")
	}
	return clean, nil
}

func (s *fileSync) hydrateFile(ctx context.Context, dek []byte, targetRoot, rel string, entry filecas.FileEntry) error {
	parent, err := ensureHydrationParent(targetRoot, filepath.Dir(rel))
	if err != nil {
		return fmt.Errorf("file sync: create parent for %s: %w", entry.Path, err)
	}
	// The write lands in the staging tree, outside the files root; the root
	// swap is the one step the files root sees.
	return ownerfiles.WriteFrom(filepath.Join(parent, filepath.Base(rel)), fs.FileMode(entry.Mode).Perm(), func(file io.Writer) error {
		var written int64
		for _, digest := range entry.Chunks {
			sealed, err := s.get(ctx, "/internal/computers/files/chunks/"+digest+"?computer_id="+url.QueryEscape(s.computerID))
			if err != nil {
				return fmt.Errorf("file sync: fetch chunk %s for %s: %w", digest, entry.Path, err)
			}
			if len(sealed) == 0 {
				return fmt.Errorf("file sync: empty chunk %s for %s", digest, entry.Path)
			}
			plain, err := filecas.OpenChunk(dek, s.computerID, digest, sealed)
			if err != nil {
				return fmt.Errorf("file sync: open chunk %s for %s: %w", digest, entry.Path, err)
			}
			n, err := file.Write(plain)
			written += int64(n)
			if err != nil {
				return fmt.Errorf("file sync: write %s: %w", entry.Path, err)
			}
			if n != len(plain) {
				return fmt.Errorf("file sync: short write %s", entry.Path)
			}
		}
		if written != entry.Size {
			return fmt.Errorf("file sync: size mismatch for %s: got %d, want %d", entry.Path, written, entry.Size)
		}
		return nil
	})
}

func ensureHydrationParent(root, relativeParent string) (string, error) {
	if err := ownerfiles.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("files root is not a directory")
	}
	parent := root
	if relativeParent == "." {
		return parent, nil
	}
	for _, component := range strings.Split(relativeParent, string(filepath.Separator)) {
		parent = filepath.Join(parent, component)
		info, err := os.Lstat(parent)
		if os.IsNotExist(err) {
			if err := ownerfiles.Mkdir(parent, 0o700); err != nil {
				return "", err
			}
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("parent %q is not a directory", component)
		}
	}
	return parent, nil
}
func swapHydrationTree(stagingDir, targetRoot string) error {
	parent := filepath.Dir(targetRoot)
	if err := ownerfiles.MkdirAll(parent, 0o700); err != nil {
		return err
	}

	backupDir := filepath.Clean(targetRoot) + ".old"
	_ = ownerfiles.RemoveAll(backupDir)

	// The two renames are the one step the files root sees: one read side of
	// the files lock covers both, so a snapshot sees the old tree or the new.
	tx := ownerfiles.Begin()
	if _, err := os.Stat(targetRoot); err == nil {
		if err := tx.Rename(targetRoot, backupDir); err != nil {
			tx.End()
			return fmt.Errorf("backup existing empty root: %w", err)
		}
	}
	if err := tx.Rename(stagingDir, targetRoot); err != nil {
		// Roll back backup if rename fails
		if _, statErr := os.Stat(backupDir); statErr == nil {
			_ = tx.Rename(backupDir, targetRoot)
		}
		tx.End()
		return fmt.Errorf("install staged root: %w", err)
	}
	_ = tx.SyncDirs(targetRoot, parent)
	tx.End()
	// Outside the lock (the backup is beside the root, not in it), then the
	// parent again, so a kill after the swap cannot bring the old tree back.
	_ = ownerfiles.RemoveAll(backupDir)
	_ = ownerfiles.SyncDirs(parent)
	return nil
}

func (s *fileSync) syncOnce(ctx context.Context) (fileSyncResult, error) {
	if s == nil || s.cipher == nil || strings.TrimSpace(s.filesRoot) == "" || strings.TrimSpace(s.platformURL) == "" || strings.TrimSpace(s.computerID) == "" {
		return fileSyncResult{}, fmt.Errorf("file sync: incomplete configuration")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.freshVolume {
		return fileSyncResult{}, errFileSyncHydrationPending
	}

	// ExportKeyForEscrow is the sole guest accessor for the DEK. File CAS uses
	// it only transiently to seal chunks; it is never logged or persisted.
	dek, err := s.cipher.ExportKeyForEscrow(ctx, s.computerID)
	if err != nil {
		return fileSyncResult{}, fmt.Errorf("file sync: export DEK: %w", err)
	}
	defer clearBytes(dek)
	// The cache vouches that the host holds a file's chunks. A pass that
	// fails after the host acknowledged some has chunks no root names, which
	// the host collects after its upload grace. Those acknowledgments are
	// kept, not dropped, so the next pass sends only what the host did not
	// acknowledge (a pass that restarts from zero after every refusal is how
	// a site's computers filled the relay's replay memory, 2026-12-07); they
	// are trusted for fileSyncUnrootedTrust and no longer, and a root the
	// host refuses for a missing chunk ends the trust in all of them.
	s.dropExpiredAcknowledgments()
	s.pending, s.pendingBytes, s.pendingFiles, s.noBatch = nil, 0, nil, false
	s.confirmed = make(map[string]bool)
	defer func() { s.pending, s.pendingBytes, s.pendingFiles, s.confirmed = nil, 0, nil, nil }()
	rootRecorded, hostLacksChunk := false, false
	defer func() {
		if hostLacksChunk {
			s.fileCache = make(map[string]cachedSyncedFile)
			s.chunkCache = make(map[string]map[string]bool)
		}
		s.cacheIsTree = rootRecorded
	}()

	s.retryPendingCitation(ctx)
	entries := make([]filecas.FileEntry, 0)
	seen := make(map[string]struct{})
	result := fileSyncResult{}
	err = filepath.WalkDir(s.filesRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == s.filesRoot {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.IsDir() || !info.Mode().IsRegular() || info.Mode()&os.ModeSocket != 0 {
			return nil
		}
		rel, err := filepath.Rel(s.filesRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		seen[rel] = struct{}{}
		entry, uploaded, err := s.syncFile(ctx, dek, rel, path, info)
		if err != nil {
			return err
		}
		entries = append(entries, entry)
		result.files++
		result.chunksUploaded += uploaded
		return nil
	})
	if err == nil {
		var uploaded int
		uploaded, err = s.flushPending(ctx)
		result.chunksUploaded += uploaded
	}
	if err != nil {
		return fileSyncResult{}, fmt.Errorf("file sync: walk files root: %w", err)
	}
	for path := range s.fileCache {
		if _, ok := seen[path]; !ok {
			delete(s.fileCache, path)
			delete(s.chunkCache, path)
		}
	}
	manifest, err := filecas.BuildManifest(s.computerID, entries, time.Now())
	if err != nil {
		return fileSyncResult{}, fmt.Errorf("file sync: build manifest: %w", err)
	}
	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		return fileSyncResult{}, fmt.Errorf("file sync: marshal manifest: %w", err)
	}
	headSequence := uint64(0)
	if s.head != nil {
		headSequence, err = s.head(ctx)
		if err != nil {
			return fileSyncResult{}, fmt.Errorf("file sync: event head: %w", err)
		}
	}
	if err := s.putRoot(ctx, manifestJSON, headSequence); err != nil {
		hostLacksChunk = errors.Is(err, errFileSyncHostLacksChunk)
		return fileSyncResult{}, err
	}
	rootRecorded = true
	for rel, cached := range s.fileCache {
		if !cached.ackedAt.IsZero() {
			cached.ackedAt = time.Time{}
			s.fileCache[rel] = cached
		}
	}
	result.root = manifest.Root
	if err := s.appendRootCommitted(ctx, manifest.Root, manifestJSON); err != nil {
		s.pendingCitation = &pendingFileRootCitation{root: manifest.Root, manifest: append([]byte(nil), manifestJSON...)}
		log.Printf("autoputer: file root citation deferred for %s: %v", manifest.Root, err)
	}
	return result, nil
}

func (s *fileSync) syncFile(ctx context.Context, dek []byte, rel, path string, info fs.FileInfo) (filecas.FileEntry, int, error) {
	if cached, ok := s.fileCache[rel]; ok && s.chunkCache[rel] != nil && cached.size == info.Size() && cached.modTime.Equal(info.ModTime()) {
		return cached.entry, 0, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return filecas.FileEntry{}, 0, fmt.Errorf("read %s: %w", rel, err)
	}
	entry := filecas.FileEntry{Path: rel, Mode: uint32(info.Mode().Perm()), Size: info.Size()}
	uploaded := 0
	pathChunks := make(map[string]bool)
	for _, chunk := range filecas.ChunkBytes(data, s.chunkSize) {
		sealed, digest, err := filecas.SealChunk(dek, s.computerID, chunk)
		if err != nil {
			return filecas.FileEntry{}, 0, fmt.Errorf("seal %s: %w", rel, err)
		}
		entry.Chunks = append(entry.Chunks, digest)
		pathChunks[digest] = true
		s.pending = append(s.pending, pendingChunk{digest: digest, sealed: sealed})
		s.pendingBytes += len(sealed)
		// A full list or too many sealed bytes: ask and send now, so a big
		// file does not sit in memory. This file is not yet complete, so it
		// is not in pendingFiles and is not cached by this flush.
		if len(s.pending) >= filecas.HeldChunksBatch || s.pendingBytes >= s.maxPendingBytes {
			n, err := s.flushPending(ctx)
			uploaded += n
			if err != nil {
				return filecas.FileEntry{}, 0, err
			}
		}
	}
	s.pendingFiles = append(s.pendingFiles, pendingFile{
		rel:    rel,
		cached: cachedSyncedFile{size: info.Size(), modTime: info.ModTime(), entry: entry, ackedAt: s.now()},
		chunks: pathChunks,
	})
	return entry, uploaded, nil
}

// flushPending asks the host once (per batch of digests) which pending chunks
// it holds, sends the others, and only then caches the files all of whose
// chunks the host now holds. Where the host has no batch route it sends every
// pending chunk, as before, and asks no more in this pass. A refusal of the
// question fails the pass: sending everything blind is the load this avoids.
func (s *fileSync) flushPending(ctx context.Context) (int, error) {
	if len(s.pending) == 0 {
		s.commitPendingFiles()
		return 0, nil
	}
	var held map[string]bool
	if !s.noBatch {
		digests := make([]string, 0, len(s.pending))
		seen := make(map[string]struct{}, len(s.pending))
		for _, chunk := range s.pending {
			if _, dup := seen[chunk.digest]; !dup {
				seen[chunk.digest] = struct{}{}
				digests = append(digests, chunk.digest)
			}
		}
		token := ""
		if s.capability != nil {
			var err error
			if token, err = s.capability(ctx); err != nil {
				return 0, fmt.Errorf("file sync: capability: %w", err)
			}
		}
		var err error
		held, err = filecas.HeldChunks(ctx, s.httpClient, s.platformURL, s.computerID, token, digests)
		if errors.Is(err, filecas.ErrHeldChunksUnsupported) {
			s.noBatch, held = true, nil
		} else if err != nil {
			return 0, fmt.Errorf("file sync: ask which chunks the host holds: %w", err)
		}
	}
	for digest := range held {
		s.confirmed[digest] = true
	}
	uploaded := 0
	var putErr error
	for _, chunk := range s.pending {
		if s.confirmed[chunk.digest] {
			continue
		}
		if putErr = s.putChunk(ctx, chunk.digest, chunk.sealed); putErr != nil {
			break
		}
		s.confirmed[chunk.digest] = true
		uploaded++
	}
	s.pending, s.pendingBytes = nil, 0
	// On a refusal the files whose chunks were all confirmed (by this flush
	// or an earlier one) are still cached: the next pass starts after them.
	s.commitPendingFiles()
	return uploaded, putErr
}

// commitPendingFiles caches the pending files all of whose chunks the host
// has confirmed in this pass, whichever flush confirmed them. Caller holds mu.
func (s *fileSync) commitPendingFiles() {
	kept := s.pendingFiles[:0]
	for _, f := range s.pendingFiles {
		all := true
		for digest := range f.chunks {
			if !s.confirmed[digest] {
				all = false
				break
			}
		}
		if all {
			s.fileCache[f.rel] = f.cached
			s.chunkCache[f.rel] = f.chunks
		} else {
			kept = append(kept, f)
		}
	}
	s.pendingFiles = kept
}

func (s *fileSync) putChunk(ctx context.Context, digest string, sealed []byte) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, s.platformURL+"/internal/computers/files/chunks/"+digest+"?computer_id="+url.QueryEscape(s.computerID), bytes.NewReader(sealed))
	if err != nil {
		return fmt.Errorf("file sync: build chunk request: %w", err)
	}
	request.Header.Set("Content-Type", "application/octet-stream")
	if err := s.authorize(request); err != nil {
		return err
	}
	if err := s.do(request); err != nil {
		return fmt.Errorf("file sync: upload chunk %s: %w", digest, err)
	}
	return nil
}

func (s *fileSync) putRoot(ctx context.Context, manifest []byte, headSequence uint64) error {
	if headSequence > uint64(^uint64(0)>>1) {
		return fmt.Errorf("file sync: event head sequence exceeds platform range")
	}
	body, err := json.Marshal(struct {
		ComputerID   string `json:"computer_id"`
		Manifest     string `json:"manifest"`
		HeadSequence int64  `json:"head_sequence"`
	}{ComputerID: s.computerID, Manifest: string(manifest), HeadSequence: int64(headSequence)})
	if err != nil {
		return fmt.Errorf("file sync: marshal root request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, s.platformURL+"/internal/computers/files/root", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("file sync: build root request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	if err := s.authorize(request); err != nil {
		return err
	}
	if err := s.do(request); err != nil {
		var status fileSyncStatusError
		if errors.As(err, &status) && status.code == http.StatusConflict {
			return fmt.Errorf("file sync: commit root: %w: %v", errFileSyncHostLacksChunk, err)
		}
		return fmt.Errorf("file sync: commit root: %w", err)
	}
	return nil
}

func (s *fileSync) authorize(request *http.Request) error {
	if s.capability == nil {
		return nil
	}
	token, err := s.capability(request.Context())
	if err != nil {
		return fmt.Errorf("file sync: capability: %w", err)
	}
	if strings.TrimSpace(token) != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return nil
}

func (s *fileSync) do(request *http.Request) error {
	response, err := s.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fileSyncStatusError{code: response.StatusCode}
	}
	return nil
}

// fileSyncStatusError is a non-2xx answer from the host.
type fileSyncStatusError struct{ code int }

func (e fileSyncStatusError) Error() string { return fmt.Sprintf("status %d", e.code) }

// dropExpiredAcknowledgments forgets files whose chunks the host acknowledged
// in a pass that recorded no root, once the acknowledgment is older than
// fileSyncUnrootedTrust: the host may have collected the chunks. Caller holds mu.
func (s *fileSync) dropExpiredAcknowledgments() {
	for rel, cached := range s.fileCache {
		if !cached.ackedAt.IsZero() && s.now().Sub(cached.ackedAt) > fileSyncUnrootedTrust {
			delete(s.fileCache, rel)
			delete(s.chunkCache, rel)
		}
	}
}

func (s *fileSync) retryPendingCitation(ctx context.Context) {
	if s.pendingCitation == nil {
		return
	}
	if err := s.appendRootCommitted(ctx, s.pendingCitation.root, s.pendingCitation.manifest); err != nil {
		log.Printf("autoputer: file root citation retry deferred for %s: %v", s.pendingCitation.root, err)
		return
	}
	s.pendingCitation = nil
}

func (s *fileSync) appendRootCommitted(ctx context.Context, root string, manifest []byte) error {
	if s.appender == nil {
		return nil
	}
	eventID, err := computerevent.NewEventID()
	if err != nil {
		return err
	}
	event := computerevent.Event{
		SchemaVersion:      computerevent.SchemaVersionV1,
		EventID:            eventID,
		ComputerID:         s.computerID,
		EventKind:          computerevent.EventFileRootCommitted,
		OccurredAt:         time.Now().UTC().Format(time.RFC3339Nano),
		IdempotencyKey:     "file-root:" + root,
		ActorProfile:       deskmanifest.AdmitterName(),
		AuthorityRef:       "authority:guest-file-sync",
		PrivacyClass:       "owner",
		ReducerVersion:     computerevent.ReducerVersionV1,
		OutputArtifactRefs: []string{},
	}
	_, _, err = s.appender.AppendNewPayload(ctx, event, computerevent.TransitionInput{}, manifest, fileRootManifestMediaType, "owner")
	return err
}

func clearBytes(data []byte) {
	for i := range data {
		data[i] = 0
	}
}

// StartPeriodicFileSync schedules best-effort checkpoints. A zero interval
// disables periodic syncing; explicit API sync remains available.
func StartPeriodicFileSync(ctx context.Context, service *fileSync, interval time.Duration) {
	if service == nil || interval <= 0 {
		return
	}
	// An idle computer is hibernated about ten minutes after it boots and
	// wakes cold, which restarts this loop, so the interval tick alone may
	// never come and a save never reaches the host: also sync whenever a
	// scan finds the tree changed (the lost-disk drill on d@e, 2026-10-30,
	// in docs/definitions/choir-data-system-build-2026-10-30.ledger.md).
	go runFileSyncLoop(ctx, interval, min(fileSyncScanInterval, interval), service.changedSinceSync, func() {
		if _, err := service.SyncOnce(ctx); errors.Is(err, errFileSyncHydrationPending) {
			// Boot hydration of a fresh volume failed: retry it
			// instead of publishing the image seed.
			if restored, hydrateErr := service.HydrateIfNeeded(ctx); hydrateErr != nil {
				log.Printf("autoputer: fresh-volume file hydration still pending: %v", hydrateErr)
			} else {
				log.Printf("autoputer: fresh-volume file tree hydrated %d files", restored)
			}
		} else if err != nil {
			log.Printf("autoputer: periodic file sync failed: %v", err)
		}
	})
}

// runFileSyncLoop runs run every interval, and at each scan when changed
// reports the tree differs from the last sync.
func runFileSyncLoop(ctx context.Context, interval, scan time.Duration, changed func() bool, run func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	scanner := time.NewTicker(scan)
	defer scanner.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-scanner.C:
			if changed() {
				run()
			}
		case <-ticker.C:
			run()
		}
	}
}

func fileSyncIntervalFromEnv() time.Duration {
	raw := strings.TrimSpace(os.Getenv("AUTOPUTER_FILE_SYNC_INTERVAL"))
	if raw == "" {
		return defaultFileSyncInterval
	}
	if raw == "0" {
		return 0
	}
	interval, err := time.ParseDuration(raw)
	if err != nil || interval <= 0 {
		log.Printf("autoputer: invalid AUTOPUTER_FILE_SYNC_INTERVAL=%q; using %s", raw, defaultFileSyncInterval)
		return defaultFileSyncInterval
	}
	return interval
}

// HandleSync handles POST /api/files/sync, the synchronous sync_computer_files
// barrier used by the guest runtime surface.
func (s *fileSync) HandleSync(w http.ResponseWriter, r *http.Request) {
	if err := requireAuth(r); err != nil {
		writeFileError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if r.Method != http.MethodPost {
		writeFileError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	result, err := s.syncOnce(r.Context())
	if err != nil {
		writeFileError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Root           string `json:"root"`
		Files          int    `json:"files"`
		ChunksUploaded int    `json:"chunks_uploaded"`
	}{Root: result.root, Files: result.files, ChunksUploaded: result.chunksUploaded})
}

func RegisterFileSyncRoute(s interface {
	HandleFunc(string, http.HandlerFunc)
}, service *fileSync) {
	if service != nil {
		s.HandleFunc("/api/files/sync", service.HandleSync)
	}
}
