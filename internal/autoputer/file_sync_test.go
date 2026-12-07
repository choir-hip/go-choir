package autoputer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/filecas"
)

func TestFileSyncUploadsVerifiedManifestAndSkipsUnchangedFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nested", "note.txt"), []byte("sealed file contents"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "empty.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	chunks := make(map[string][]byte)
	var manifests [][]byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer file-sync-token" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch {
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/internal/computers/files/chunks/"):
			digest := strings.TrimPrefix(r.URL.Path, "/internal/computers/files/chunks/")
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read chunk: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			sum := sha256.Sum256(data)
			if digest != hex.EncodeToString(sum[:]) {
				t.Errorf("chunk route digest %q does not match body", digest)
			}
			mu.Lock()
			chunks[digest] = data
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && r.URL.Path == "/internal/computers/files/root":
			var request struct {
				ComputerID   string `json:"computer_id"`
				Manifest     string `json:"manifest"`
				HeadSequence int64  `json:"head_sequence"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatal(err)
			}
			if request.ComputerID != "computer-test" || request.HeadSequence != 7 {
				t.Errorf("root request = %#v", request)
			}
			mu.Lock()
			manifests = append(manifests, []byte(request.Manifest))
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && r.URL.Path == "/internal/computers/files/held-chunks":
			w.WriteHeader(http.StatusNotFound) // an older host: the sync falls back to one PUT per chunk
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", key)
	if err != nil {
		t.Fatal(err)
	}
	service := newFileSync(root, server.URL, func(context.Context) (string, error) { return "file-sync-token", nil }, "computer-test", cipher, func(context.Context) (uint64, error) { return 7, nil }, nil)
	first, err := service.syncOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.files != 2 || first.chunksUploaded != 1 || first.root == "" {
		t.Fatalf("first sync = %#v", first)
	}

	mu.Lock()
	if len(manifests) != 1 || len(chunks) != 1 {
		mu.Unlock()
		t.Fatalf("uploads manifests=%d chunks=%d", len(manifests), len(chunks))
	}
	manifest, parseErr := filecas.ParseManifest(manifests[0])
	chunkCopy := make(map[string][]byte, len(chunks))
	for digest, data := range chunks {
		chunkCopy[digest] = append([]byte(nil), data...)
	}
	mu.Unlock()
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	if err := manifest.VerifyRoot(); err != nil {
		t.Fatal(err)
	}
	if manifest.Root != first.root || len(manifest.Files) != 2 {
		t.Fatalf("manifest = %#v", manifest)
	}
	for _, entry := range manifest.Files {
		for _, digest := range entry.Chunks {
			sealed := chunkCopy[digest]
			if sealed == nil {
				t.Fatalf("manifest chunk %s was not uploaded", digest)
			}
			if _, err := filecas.OpenChunk(key, "computer-test", digest, sealed); err != nil {
				t.Fatalf("chunk %s does not open: %v", digest, err)
			}
		}
	}

	second, err := service.syncOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if second.chunksUploaded != 0 {
		t.Fatalf("second sync uploaded %d chunks", second.chunksUploaded)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(chunks) != 1 {
		t.Fatalf("second sync changed chunk uploads: %d", len(chunks))
	}
}

func TestFileSyncHandlerRequiresAuthAndReturnsBarrierResult(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("note"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/computers/files/held-chunks" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	service := newFileSync(root, server.URL, nil, "computer-test", cipher, nil, nil)

	unauthorized := httptest.NewRecorder()
	service.HandleSync(unauthorized, httptest.NewRequest(http.MethodPost, "/api/files/sync", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", unauthorized.Code)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/files/sync", nil)
	request.Header.Set("X-Authenticated-User", "user@example.com")
	response := httptest.NewRecorder()
	service.HandleSync(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", response.Code, response.Body.String())
	}
	var result struct {
		Root           string `json:"root"`
		Files          int    `json:"files"`
		ChunksUploaded int    `json:"chunks_uploaded"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Root == "" || result.Files != 1 || result.ChunksUploaded != 1 {
		t.Fatalf("response = %#v", result)
	}
}

// newFileCASFake serves the platform file-CAS endpoints (chunks, roots) in
// memory for sync/hydration tests.
func newFileCASFake(t *testing.T) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	chunks := make(map[string][]byte)
	manifests := make(map[string][]byte)
	var roots []string
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer file-sync-token" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch {
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/internal/computers/files/chunks/"):
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			chunks[strings.TrimPrefix(r.URL.Path, "/internal/computers/files/chunks/")] = data
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && r.URL.Path == "/internal/computers/files/root":
			var request struct {
				Manifest string `json:"manifest"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			manifest, err := filecas.ParseManifest([]byte(request.Manifest))
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			manifests[manifest.Root] = []byte(request.Manifest)
			roots = append([]string{manifest.Root}, roots...)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/internal/computers/files/roots":
			mu.Lock()
			response := struct {
				Roots []struct {
					Root string `json:"root"`
				} `json:"roots"`
			}{}
			for _, root := range roots {
				response.Roots = append(response.Roots, struct {
					Root string `json:"root"`
				}{Root: root})
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(response)
		case r.Method == http.MethodGet && r.URL.Path == "/internal/computers/files/root":
			mu.Lock()
			manifest := append([]byte(nil), manifests[r.URL.Query().Get("root")]...)
			mu.Unlock()
			if manifest == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(manifest)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/internal/computers/files/chunks/"):
			mu.Lock()
			chunk := append([]byte(nil), chunks[strings.TrimPrefix(r.URL.Path, "/internal/computers/files/chunks/")]...)
			mu.Unlock()
			if chunk == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(chunk)
		case r.Method == http.MethodPost && r.URL.Path == "/internal/computers/files/held-chunks":
			w.WriteHeader(http.StatusNotFound) // an older host: the sync falls back to one PUT per chunk
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestFileSyncHydrateIfNeededRestoresLatestRoot(t *testing.T) {
	source := t.TempDir()
	if err := os.Mkdir(filepath.Join(source, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "nested", "note.txt"), []byte("sealed file contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(source, "nested", "note.txt"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "empty.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	server := newFileCASFake(t)
	defer server.Close()

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", key)
	if err != nil {
		t.Fatal(err)
	}
	capability := func(context.Context) (string, error) { return "file-sync-token", nil }
	seeder := newFileSync(source, server.URL, capability, "computer-test", cipher, func(context.Context) (uint64, error) { return 7, nil }, nil)
	if _, err := seeder.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	destination := t.TempDir()
	restorer := newFileSync(destination, server.URL, capability, "computer-test", cipher, nil, nil)
	restored, err := restorer.HydrateIfNeeded(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if restored != 2 {
		t.Fatalf("restored = %d, want 2", restored)
	}
	for path, want := range map[string][]byte{
		"nested/note.txt": []byte("sealed file contents"),
		"empty.txt":       nil,
	} {
		got, err := os.ReadFile(filepath.Join(destination, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("%s = %q, want %q", path, got, want)
		}
	}
	info, err := os.Stat(filepath.Join(destination, "nested", "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %o, want 640", info.Mode().Perm())
	}
}

func TestFileSyncHydrateIfNeededRejectsTraversalPath(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", key)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := filecas.BuildManifest("computer-test", []filecas.FileEntry{{
		Path: "../escaped.txt",
		Mode: 0o600,
		Size: 0,
	}}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/computers/files/roots":
			_ = json.NewEncoder(w).Encode(map[string]any{"roots": []map[string]string{{"root": manifest.Root}}})
		case "/internal/computers/files/root":
			_, _ = w.Write(manifestJSON)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	destination := t.TempDir()
	service := newFileSync(destination, server.URL, nil, "computer-test", cipher, nil, nil)
	if _, err := service.HydrateIfNeeded(context.Background()); err == nil {
		t.Fatal("HydrateIfNeeded accepted traversal path")
	}
	if _, err := os.Stat(filepath.Join(destination, "..", "escaped.txt")); !os.IsNotExist(err) {
		t.Fatalf("escaped path stat error = %v, want not exist", err)
	}
}

func TestFileSyncHydrateIfNeededSkipsNonEmptyLocalTree(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "local.txt"), []byte("local wins"), 0o600); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", key)
	if err != nil {
		t.Fatal(err)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	service := newFileSync(root, server.URL, nil, "computer-test", cipher, nil, nil)
	restored, err := service.HydrateIfNeeded(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if restored != 0 {
		t.Fatalf("restored = %d, want 0", restored)
	}
	if requests != 0 {
		t.Fatalf("hydration made %d platform requests for non-empty local tree", requests)
	}
}
func TestFileSyncIncrementalAndRestoreCycle(t *testing.T) {
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "file-a.txt"), []byte("content A v1"), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	chunks := make(map[string][]byte)
	manifests := make(map[string][]byte)
	var roots []string
	uploadedChunksCount := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/internal/computers/files/chunks/"):
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			digest := strings.TrimPrefix(r.URL.Path, "/internal/computers/files/chunks/")
			chunks[digest] = data
			uploadedChunksCount++
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && r.URL.Path == "/internal/computers/files/root":
			var request struct {
				Manifest string `json:"manifest"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			manifest, err := filecas.ParseManifest([]byte(request.Manifest))
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			manifests[manifest.Root] = []byte(request.Manifest)
			roots = append([]string{manifest.Root}, roots...)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/internal/computers/files/roots":
			mu.Lock()
			response := struct {
				Roots []struct {
					Root string `json:"root"`
				} `json:"roots"`
			}{}
			for _, root := range roots {
				response.Roots = append(response.Roots, struct {
					Root string `json:"root"`
				}{Root: root})
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(response)
		case r.Method == http.MethodGet && r.URL.Path == "/internal/computers/files/root":
			mu.Lock()
			manifest := append([]byte(nil), manifests[r.URL.Query().Get("root")]...)
			mu.Unlock()
			if manifest == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(manifest)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/internal/computers/files/chunks/"):
			mu.Lock()
			chunk := append([]byte(nil), chunks[strings.TrimPrefix(r.URL.Path, "/internal/computers/files/chunks/")]...)
			mu.Unlock()
			if chunk == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(chunk)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", key)
	if err != nil {
		t.Fatal(err)
	}
	capability := func(context.Context) (string, error) { return "token", nil }

	syncer := newFileSync(source, server.URL, capability, "computer-test", cipher, func(context.Context) (uint64, error) { return 1, nil }, nil)

	// Cycle 1: initial sync
	res1, err := syncer.syncOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res1.files != 1 || res1.chunksUploaded != 1 {
		t.Fatalf("cycle 1: expected 1 file, 1 chunk, got %+v", res1)
	}

	// Cycle 2: add file B, modify file A
	if err := os.WriteFile(filepath.Join(source, "file-b.txt"), []byte("content B v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "file-a.txt"), []byte("content A v2 (modified)"), 0o644); err != nil {
		t.Fatal(err)
	}
	res2, err := syncer.syncOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res2.files != 2 || res2.chunksUploaded != 2 {
		t.Fatalf("cycle 2: expected 2 files, 2 uploaded chunks, got %+v", res2)
	}

	// Cycle 3: simulate disk loss and restore to empty destination
	destination := t.TempDir()
	restorer := newFileSync(destination, server.URL, capability, "computer-test", cipher, nil, nil)
	restored, err := restorer.HydrateIfNeeded(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if restored != 2 {
		t.Fatalf("expected 2 restored files, got %d", restored)
	}

	// Verify restored contents
	dataA, err := os.ReadFile(filepath.Join(destination, "file-a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(dataA) != "content A v2 (modified)" {
		t.Fatalf("restored file A mismatch: %q", string(dataA))
	}
	dataB, err := os.ReadFile(filepath.Join(destination, "file-b.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(dataB) != "content B v1" {
		t.Fatalf("restored file B mismatch: %q", string(dataB))
	}

	// Cycle 4: sync from restored destination uploads 0 new chunks
	mu.Lock()
	uploadedBefore := uploadedChunksCount
	mu.Unlock()

	res4, err := restorer.syncOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res4.files != 2 {
		t.Fatalf("cycle 4: expected 2 files, got %+v", res4)
	}
	if res4.chunksUploaded != 0 {
		t.Fatalf("cycle 4: expected 0 uploaded chunks, got %d", res4.chunksUploaded)
	}
	mu.Lock()
	uploadedAfter := uploadedChunksCount
	mu.Unlock()
	if uploadedAfter != uploadedBefore {
		t.Fatalf("expected 0 new chunk uploads from restored tree, got %d", uploadedAfter-uploadedBefore)
	}
}

// TestFileSyncFreshVolumeHydratesOverSeedAndBlocksSyncUntilDone: a fresh
// realization's files root is pre-seeded by the image, so a fresh volume
// must hydrate the latest durable root over the seed, and sync must refuse to
// publish until that hydration succeeds — a seed-only tree must never become
// the latest root (docs/problems/fresh-realization-skips-file-hydration-2026-10-09.md).
func TestFileSyncFreshVolumeHydratesOverSeedAndBlocksSyncUntilDone(t *testing.T) {
	server := newFileCASFake(t)
	defer server.Close()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", key)
	if err != nil {
		t.Fatal(err)
	}
	capability := func(context.Context) (string, error) { return "file-sync-token", nil }
	head := func(context.Context) (uint64, error) { return 7, nil }

	owner := t.TempDir()
	if err := os.WriteFile(filepath.Join(owner, "owner.txt"), []byte("owner data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(owner, "seed.txt"), []byte("seed v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	ownerRoot, err := newFileSync(owner, server.URL, capability, "computer-test", cipher, head, nil).SyncOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	fresh := t.TempDir()
	if err := os.WriteFile(filepath.Join(fresh, "seed.txt"), []byte("image seed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MarkFreshVolume(fresh); err != nil {
		t.Fatal(err)
	}
	service := newFileSync(fresh, server.URL, capability, "computer-test", cipher, head, nil)
	if _, err := service.SyncOnce(context.Background()); !errors.Is(err, errFileSyncHydrationPending) {
		t.Fatalf("sync before fresh-volume hydration must refuse, got %v", err)
	}
	restored, err := service.HydrateIfNeeded(context.Background())
	if err != nil || restored != 2 {
		t.Fatalf("fresh volume hydration = %d, %v; want 2 files", restored, err)
	}
	for name, want := range map[string]string{"owner.txt": "owner data", "seed.txt": "seed v1"} {
		got, err := os.ReadFile(filepath.Join(fresh, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
	root, err := service.SyncOnce(context.Background())
	if err != nil {
		t.Fatalf("sync after hydration: %v", err)
	}
	if root == "" || ownerRoot == "" {
		t.Fatal("empty root")
	}
	request, _ := http.NewRequest(http.MethodGet, server.URL+"/internal/computers/files/root?root="+root, nil)
	request.Header.Set("Authorization", "Bearer file-sync-token")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	manifest, err := filecas.ParseManifest(body)
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, entry := range manifest.Files {
		paths[entry.Path] = true
	}
	if !paths["owner.txt"] || !paths["seed.txt"] || len(paths) != 2 {
		t.Fatalf("post-hydration published root must keep the owner's files, got %v", paths)
	}
}

// A fresh volume's protection must survive a restart before hydration: the
// app-layer push that restarts the guest after key delivery must not turn the
// image seed into the owner's latest root
// (docs/problems/fresh-realization-skips-file-hydration-2026-10-09.md, cause 2).
func TestFileSyncFreshVolumeMarkerSurvivesRestartUntilHydrated(t *testing.T) {
	server := newFileCASFake(t)
	defer server.Close()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", key)
	if err != nil {
		t.Fatal(err)
	}
	capability := func(context.Context) (string, error) { return "file-sync-token", nil }
	head := func(context.Context) (uint64, error) { return 9, nil }

	owner := t.TempDir()
	if err := os.WriteFile(filepath.Join(owner, "owner.txt"), []byte("owner data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newFileSync(owner, server.URL, capability, "computer-test", cipher, head, nil).SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	fresh := filepath.Join(t.TempDir(), "files")
	if err := os.MkdirAll(fresh, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fresh, "seed.txt"), []byte("image seed"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Boot that delivers the key: the marker is durable before delivery.
	if err := MarkFreshVolume(fresh); err != nil {
		t.Fatal(err)
	}
	// The restart: a new service instance, no in-memory state carried over.
	restarted := newFileSync(fresh, server.URL, capability, "computer-test", cipher, head, nil)
	if _, err := restarted.SyncOnce(context.Background()); !errors.Is(err, errFileSyncHydrationPending) {
		t.Fatalf("sync after restart on an unhydrated fresh volume must refuse, got %v", err)
	}
	if _, err := restarted.HydrateIfNeeded(context.Background()); err != nil {
		t.Fatalf("hydrate: %v", err)
	}
	if _, err := os.Stat(freshVolumeMarkerPath(fresh)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("marker must be removed after hydration, stat err = %v", err)
	}
	got, err := os.ReadFile(filepath.Join(fresh, "owner.txt"))
	if err != nil || string(got) != "owner data" {
		t.Fatalf("owner.txt after hydration = %q, %v", got, err)
	}
	// A later restart is an ordinary boot: no marker, local tree wins, sync works.
	again := newFileSync(fresh, server.URL, capability, "computer-test", cipher, head, nil)
	if _, err := again.SyncOnce(context.Background()); err != nil {
		t.Fatalf("sync after hydration and restart: %v", err)
	}
}

// The marker lives beside the files root, never inside it, and a computer
// with no recorded root clears it so sync can publish the first root.
func TestFileSyncFreshVolumeMarkerOutsideTreeAndClearedWithoutRoot(t *testing.T) {
	server := newFileCASFake(t)
	defer server.Close()
	key := make([]byte, 32)
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-new", key)
	if err != nil {
		t.Fatal(err)
	}
	capability := func(context.Context) (string, error) { return "file-sync-token", nil }
	head := func(context.Context) (uint64, error) { return 1, nil }

	fresh := filepath.Join(t.TempDir(), "files")
	if err := os.MkdirAll(fresh, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fresh, "seed.txt"), []byte("image seed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MarkFreshVolume(fresh); err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(freshVolumeMarkerPath(fresh), filepath.Clean(fresh)+string(filepath.Separator)) {
		t.Fatalf("marker %s must not be inside the files root", freshVolumeMarkerPath(fresh))
	}
	service := newFileSync(fresh, server.URL, capability, "computer-new", cipher, head, nil)
	if restored, err := service.HydrateIfNeeded(context.Background()); err != nil || restored != 0 {
		t.Fatalf("hydrate with no recorded root = %d, %v; want 0, nil", restored, err)
	}
	if _, err := os.Stat(freshVolumeMarkerPath(fresh)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("marker must be cleared when the computer has no root, stat err = %v", err)
	}
	if _, err := service.SyncOnce(context.Background()); err != nil {
		t.Fatalf("first sync of a computer with no root: %v", err)
	}
}

// Failure mode (artifact-store-grows-12gb-a-day-2026-10-14): the sync cache
// is in memory, so the first sync after every boot re-sealed the whole Files
// tree. With random nonces each re-seal was a new CAS object: one computer
// stored its 167 MB tree 19 times a day. A rebooted guest (a fresh fileSync
// over the same tree and key) must name the same chunk digests, so the
// platform's immutable PUT stores nothing new.
func TestFileSyncRebootReusesChunkDigests(t *testing.T) {
	root := t.TempDir()
	// Non-periodic bytes: identical chunks would (correctly) share a digest.
	big := make([]byte, 2*fileSyncChunkSize+17)
	for i := range big {
		big[i] = byte(i * 31)
	}
	for i := 0; i < len(big); i += fileSyncChunkSize {
		big[i] = byte(i / fileSyncChunkSize)
	}
	if err := os.WriteFile(filepath.Join(root, "big.bin"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("unchanged across boots"), 0o600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	stored := make(map[string]int)
	manifests := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/internal/computers/files/chunks/"):
			_, _ = io.Copy(io.Discard, r.Body)
			mu.Lock()
			stored[strings.TrimPrefix(r.URL.Path, "/internal/computers/files/chunks/")]++
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && r.URL.Path == "/internal/computers/files/root":
			var request struct {
				Manifest string `json:"manifest"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			manifest, err := filecas.ParseManifest([]byte(request.Manifest))
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			manifests[manifest.Root] = []byte(request.Manifest)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	boot := func() fileSyncResult {
		cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", key)
		if err != nil {
			t.Fatal(err)
		}
		sync := newFileSync(root, server.URL, func(context.Context) (string, error) { return "file-sync-token", nil }, "computer-test", cipher, nil, nil)
		result, err := sync.syncOnce(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := boot()
	mu.Lock()
	distinctAfterFirst := len(stored)
	mu.Unlock()
	if distinctAfterFirst != 4 {
		t.Fatalf("first boot stored %d distinct chunks, want 4", distinctAfterFirst)
	}
	second := boot()
	third := boot()
	mu.Lock()
	defer mu.Unlock()
	if len(stored) != distinctAfterFirst {
		t.Fatalf("reboots created %d new chunk digests", len(stored)-distinctAfterFirst)
	}
	firstManifest, _ := filecas.ParseManifest(manifests[first.root])
	for _, result := range []fileSyncResult{second, third} {
		manifest, err := filecas.ParseManifest(manifests[result.root])
		if err != nil {
			t.Fatal(err)
		}
		for i := range manifest.Files {
			if strings.Join(manifest.Files[i].Chunks, ",") != strings.Join(firstManifest.Files[i].Chunks, ",") {
				t.Fatalf("file %s re-sealed under new digests after reboot", manifest.Files[i].Path)
			}
		}
	}
}

// A sync whose root is refused has sent chunks no root names; the host
// collects those after its upload grace. The cache must not vouch for them:
// the next sync sends them again, and an unchanged tree is skipped only once
// a root has been recorded.
func TestFileSyncResendsChunksAfterARefusedRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("contents"), 0o640); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	chunkPuts, refuseRoot := 0, true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/internal/computers/files/chunks/"):
			chunkPuts++
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && r.URL.Path == "/internal/computers/files/root":
			if refuseRoot {
				w.WriteHeader(http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	key := make([]byte, 32)
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", key)
	if err != nil {
		t.Fatal(err)
	}
	service := newFileSync(root, server.URL, func(context.Context) (string, error) { return "token", nil }, "computer-test", cipher, func(context.Context) (uint64, error) { return 1, nil }, nil)

	if _, err := service.syncOnce(context.Background()); err == nil {
		t.Fatal("a refused root reported success")
	}
	mu.Lock()
	refuseRoot = false
	mu.Unlock()
	if result, err := service.syncOnce(context.Background()); err != nil || result.chunksUploaded != 1 {
		t.Fatalf("sync after a refused root = %+v %v, want the chunk sent again", result, err)
	}
	if result, err := service.syncOnce(context.Background()); err != nil || result.chunksUploaded != 0 {
		t.Fatalf("sync after a recorded root = %+v %v, want the unchanged tree skipped", result, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if chunkPuts != 2 {
		t.Fatalf("%d chunk uploads, want 2", chunkPuts)
	}
}
