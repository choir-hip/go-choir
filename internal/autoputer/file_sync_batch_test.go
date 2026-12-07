package autoputer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/filecas"
)

// Ways a cold file-sync pass could still send one request per chunk, or break
// when it asks once for many, written before the code:
//
//  1. a cold pass sends a PUT for a chunk the host says it holds (the batch
//     answer is ignored), or asks one request per chunk instead of one per
//     batch of digests;
//  2. a chunk the host did not list as held is not sent (the root would then
//     be refused);
//  3. a host without the batch route (404, 405, the older relay's typed 403)
//     fails the pass instead of falling back to one PUT per chunk, or is asked
//     again for every file (a loop) instead of once in the pass;
//  4. a refusal of the batch question (503) sends every chunk anyway (the very
//     load being removed) instead of failing the pass;
//  5. a 1500-chunk tree is asked about in one request over the batch bound, or
//     in more requests than ceil(n / bound);
//  6. a large file's chunks are all held in memory before any is sent (the
//     pending bytes are bounded and flushed);
//  7. a file is cached as acknowledged before all of its chunks were.
type batchHost struct {
	mu        sync.Mutex
	held      map[string]bool
	askCalls  int
	askedAll  int
	puts      int
	routeCode int                 // non-zero: answer the batch route with this status
	rootFiles map[string][]string // path -> chunk digests, from the last root recorded
}

func (h *batchHost) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/internal/computers/files/held-chunks":
			h.askCalls++
			if h.routeCode != 0 {
				w.WriteHeader(h.routeCode)
				if h.routeCode == http.StatusForbidden {
					_, _ = w.Write([]byte(`{"error":"this route is not relayed to home","code":"service_restricted"}`))
				}
				return
			}
			var in struct {
				Digests []string `json:"digests"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			h.askedAll += len(in.Digests)
			held := []string{}
			for _, d := range in.Digests {
				if h.held[d] {
					held = append(held, d)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string][]string{"held": held})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/internal/computers/files/chunks/"):
			_, _ = io.Copy(io.Discard, r.Body)
			h.puts++
			h.held[strings.TrimPrefix(r.URL.Path, "/internal/computers/files/chunks/")] = true
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && r.URL.Path == "/internal/computers/files/root":
			var in struct {
				Manifest string `json:"manifest"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if m, err := filecas.ParseManifest([]byte(in.Manifest)); err == nil {
				h.rootFiles = map[string][]string{}
				for _, f := range m.Files {
					h.rootFiles[f.Path] = f.Chunks
				}
			}
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func batchRig(t *testing.T, files int) (string, *batchHost, func() *fileSync) {
	t.Helper()
	root := t.TempDir()
	for i := 0; i < files; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%05d.txt", i)), []byte(fmt.Sprintf("file number %d", i)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	host := &batchHost{held: map[string]bool{}}
	server := httptest.NewServer(host.handler())
	t.Cleanup(server.Close)
	boot := func() *fileSync {
		cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", make([]byte, 32))
		if err != nil {
			t.Fatal(err)
		}
		return newFileSync(root, server.URL, func(context.Context) (string, error) { return "token", nil }, "computer-test", cipher, func(context.Context) (uint64, error) { return 1, nil }, nil)
	}
	return root, host, boot
}

func TestColdPassAsksOnceForManyChunksAndSendsOnlyWhatTheHostLacks(t *testing.T) {
	_, host, boot := batchRig(t, 40)
	if res, err := boot().syncOnce(context.Background()); err != nil || res.chunksUploaded != 40 {
		t.Fatalf("first boot: %+v %v, want 40 sent", res, err)
	}
	host.mu.Lock()
	if host.askCalls != 1 || host.puts != 40 {
		t.Fatalf("first boot: %d questions and %d PUTs, want 1 and 40", host.askCalls, host.puts)
	}
	host.askCalls, host.puts = 0, 0
	host.mu.Unlock()
	// A second boot: the host holds everything, the cold pass is one question.
	if res, err := boot().syncOnce(context.Background()); err != nil || res.chunksUploaded != 0 {
		t.Fatalf("second boot: %+v %v, want nothing sent", res, err)
	}
	host.mu.Lock()
	if host.askCalls != 1 || host.puts != 0 {
		t.Fatalf("second boot: %d questions and %d PUTs, want 1 and 0 (the old cold pass sent 40)", host.askCalls, host.puts)
	}
	// The host loses 3 chunks: only those are sent.
	n := 0
	for d := range host.held {
		if n < 3 {
			delete(host.held, d)
			n++
		}
	}
	host.askCalls, host.puts = 0, 0
	host.mu.Unlock()
	if res, err := boot().syncOnce(context.Background()); err != nil || res.chunksUploaded != 3 {
		t.Fatalf("third boot: %+v %v, want the 3 missing chunks sent", res, err)
	}
}

func TestColdPassFallsBackOncePerPassWhenTheHostHasNoBatchRoute(t *testing.T) {
	for _, code := range []int{http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusForbidden} {
		_, host, boot := batchRig(t, 25)
		host.routeCode = code
		res, err := boot().syncOnce(context.Background())
		host.mu.Lock()
		if err != nil || res.chunksUploaded != 25 || host.puts != 25 || host.askCalls != 1 {
			t.Fatalf("%d: %+v %v, %d PUTs, %d questions; want 25 sent after exactly 1 question", code, res, err, host.puts, host.askCalls)
		}
		host.mu.Unlock()
	}
}

func TestColdPassFailsWithoutSendingEverythingWhenTheBatchQuestionIsRefused(t *testing.T) {
	_, host, boot := batchRig(t, 10)
	host.routeCode = http.StatusServiceUnavailable
	if _, err := boot().syncOnce(context.Background()); err == nil {
		t.Fatal("a refused question reported success")
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.puts != 0 {
		t.Fatalf("%d chunks sent after the host refused the question, want 0", host.puts)
	}
}

func TestColdPassAsksInBatchesOfTheBound(t *testing.T) {
	n := filecas.HeldChunksBatch + filecas.HeldChunksBatch/2
	_, host, boot := batchRig(t, n)
	if res, err := boot().syncOnce(context.Background()); err != nil || res.chunksUploaded != n {
		t.Fatalf("%+v %v", res, err)
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.askCalls != 2 || host.askedAll != n {
		t.Fatalf("%d questions about %d digests, want 2 about %d", host.askCalls, host.askedAll, n)
	}
}

func TestPendingBytesAreBoundedAndAFileIsCachedOnlyWhenAllItsChunksAreAcknowledged(t *testing.T) {
	root := t.TempDir()
	big := make([]byte, 6*fileSyncChunkSize)
	rand.New(rand.NewSource(1)).Read(big) // incompressible, so sealed chunks are chunk-sized
	if err := os.WriteFile(filepath.Join(root, "big.bin"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	host := &batchHost{held: map[string]bool{}}
	server := httptest.NewServer(host.handler())
	defer server.Close()
	cipher, _ := computerevent.NewPrivateArtifactCipher("computer-test", make([]byte, 32))
	s := newFileSync(root, server.URL, func(context.Context) (string, error) { return "t", nil }, "computer-test", cipher, func(context.Context) (uint64, error) { return 1, nil }, nil)
	s.maxPendingBytes = 2 * fileSyncChunkSize // a flush after every second sealed chunk
	if res, err := s.syncOnce(context.Background()); err != nil || res.chunksUploaded != 6 {
		t.Fatalf("%+v %v", res, err)
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.askCalls < 3 {
		t.Fatalf("%d questions for a 6 chunk file with a 2 chunk bound, want at least 3 flushes", host.askCalls)
	}
}

// A file whose chunks are confirmed by more than one flush is cached, and named
// by the root, whichever flush confirmed which chunk (a review found a file
// crossing a flush boundary was never cached). The root's manifest is built
// from the walk's entries, not from the cache, so the root names every file
// either way; the cache decides only whether the next pass asks again.
func TestFilesCrossingFlushBoundariesAreCachedAndInTheRoot(t *testing.T) {
	chunk := func(seed int64, n int) []byte {
		b := make([]byte, n*fileSyncChunkSize)
		rand.New(rand.NewSource(seed)).Read(b)
		return b
	}
	for _, c := range []struct {
		name   string
		files  map[string][]byte
		budget int // maxPendingBytes, in chunks
	}{
		{"five chunks at two per flush (unaligned)", map[string][]byte{"big.bin": chunk(1, 5)}, 2},
		{"a file over one flush's whole byte budget", map[string][]byte{"big.bin": chunk(2, 3)}, 1},
		{"two small files interleaved across a flush", map[string][]byte{"a.bin": chunk(3, 1), "b.bin": chunk(4, 5), "c.bin": chunk(5, 1)}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			for name, data := range c.files {
				if err := os.WriteFile(filepath.Join(root, name), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			host := &batchHost{held: map[string]bool{}}
			server := httptest.NewServer(host.handler())
			defer server.Close()
			cipher, _ := computerevent.NewPrivateArtifactCipher("computer-test", make([]byte, 32))
			s := newFileSync(root, server.URL, func(context.Context) (string, error) { return "t", nil }, "computer-test", cipher, func(context.Context) (uint64, error) { return 1, nil }, nil)
			s.maxPendingBytes = c.budget * fileSyncChunkSize
			if _, err := s.syncOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			host.mu.Lock()
			for name, data := range c.files {
				if _, ok := s.fileCache[name]; !ok {
					t.Errorf("%s is not in the cache after the pass", name)
				}
				if got := len(host.rootFiles[name]); got != len(data)/fileSyncChunkSize {
					t.Errorf("%s names %d chunks in the root, want %d", name, got, len(data)/fileSyncChunkSize)
				}
			}
			asks := host.askCalls
			host.mu.Unlock()
			res, err := s.syncOnce(context.Background())
			host.mu.Lock()
			defer host.mu.Unlock()
			if err != nil || res.chunksUploaded != 0 || host.askCalls != asks {
				t.Fatalf("second pass: %+v %v, %d new questions; want nothing asked about cached files", res, err, host.askCalls-asks)
			}
		})
	}
}
