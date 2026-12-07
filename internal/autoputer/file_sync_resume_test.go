package autoputer

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
)

// Ways a file sync could start from zero after a failed pass, or trust what
// it should not, written before the code (2026-12-07, the relay's replay
// memory: docs/problems/the-relay-replay-memory-refuses-a-sites-snapshot-2026-12-07.md):
//
//  1. a pass that fails at file k (a 503 from the host) drops the chunks the
//     host acknowledged for files 1..k-1, so the next pass sends them again:
//     the next pass must send only what was not acknowledged;
//  2. the knowledge outlives the host's upload grace: a chunk no root names is
//     collected 24 hours after its upload, so an acknowledgment older than half
//     of that is not trusted and the chunk is sent again;
//  3. the host refuses the root because it does not hold a chunk the guest
//     believed held (409): the belief is known wrong, so nothing acknowledged
//     before it is trusted any longer;
//  4. once a root is recorded the files it names are trusted without the age
//     bound (the root protects them), so an unchanged tree stays skipped;
//  5. a failed pass leaves the next scan reporting the tree changed (the retry
//     must still happen).
type resumeHost struct {
	mu          sync.Mutex
	puts        map[string]int // digest -> PUT attempts
	putOrder    []string
	failPutNth  int // the nth PUT overall (1-based) answers 503 once; 0 never
	putCount    int
	rootStatus  int // 0 = 201
	rootRefused int
}

func (h *resumeHost) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		switch {
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/internal/computers/files/chunks/"):
			h.putCount++
			digest := strings.TrimPrefix(r.URL.Path, "/internal/computers/files/chunks/")
			h.puts[digest]++
			h.putOrder = append(h.putOrder, digest)
			if h.failPutNth != 0 && h.putCount == h.failPutNth {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && r.URL.Path == "/internal/computers/files/root":
			if h.rootStatus != 0 {
				h.rootRefused++
				w.WriteHeader(h.rootStatus)
				return
			}
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func resumeRig(t *testing.T, files int) (*fileSync, *resumeHost) {
	t.Helper()
	root := t.TempDir()
	for i := 0; i < files; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%02d.txt", i)), []byte(fmt.Sprintf("file number %d", i)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	host := &resumeHost{puts: map[string]int{}}
	server := httptest.NewServer(host.handler())
	t.Cleanup(server.Close)
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-test", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := newFileSync(root, server.URL, func(context.Context) (string, error) { return "token", nil }, "computer-test", cipher, func(context.Context) (uint64, error) { return 1, nil }, nil)
	return s, host
}

func TestFileSyncResumesAfterAFailedPassWithoutSendingAcknowledgedChunksAgain(t *testing.T) {
	s, host := resumeRig(t, 5)
	host.failPutNth = 3 // files 0 and 1 acknowledged, file 2 refused
	if _, err := s.syncOnce(context.Background()); err == nil {
		t.Fatal("a refused chunk reported success")
	}
	if !s.changedSinceSync() { // (5)
		t.Fatal("a failed pass left the tree reported unchanged: no retry would run")
	}
	result, err := s.syncOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if result.chunksUploaded != 3 {
		t.Fatalf("the pass after a failure uploaded %d chunks, want the 3 not yet acknowledged", result.chunksUploaded)
	}
	if host.putCount != 6 {
		t.Fatalf("%d chunk PUTs over both passes, want 6 (5 files and the one refused); the old behaviour sends 8", host.putCount)
	}
	for digest, n := range host.puts {
		if n > 2 {
			t.Fatalf("chunk %s sent %d times", digest, n)
		}
	}
}

func TestFileSyncDoesNotTrustAnAcknowledgmentOlderThanHalfTheUploadGrace(t *testing.T) {
	s, host := resumeRig(t, 3)
	now := time.Now()
	s.now = func() time.Time { return now }
	host.failPutNth = 3
	if _, err := s.syncOnce(context.Background()); err == nil {
		t.Fatal("a refused chunk reported success")
	}
	now = now.Add(fileSyncUnrootedTrust + time.Minute)
	result, err := s.syncOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.chunksUploaded != 3 {
		t.Fatalf("uploaded %d chunks after the trust lapsed, want all 3 sent again", result.chunksUploaded)
	}
}

func TestFileSyncDistrustsEverythingWhenTheHostRefusesARootForAMissingChunk(t *testing.T) {
	s, host := resumeRig(t, 3)
	host.rootStatus = http.StatusConflict
	if _, err := s.syncOnce(context.Background()); err == nil {
		t.Fatal("a refused root reported success")
	}
	host.mu.Lock()
	host.rootStatus = 0
	host.mu.Unlock()
	result, err := s.syncOnce(context.Background())
	if err != nil || result.chunksUploaded != 3 {
		t.Fatalf("after a 409 root: %+v %v, want all 3 chunks sent again", result, err)
	}
}

func TestFileSyncTrustsARootedTreeWithoutTheAgeBound(t *testing.T) {
	s, _ := resumeRig(t, 3)
	now := time.Now()
	s.now = func() time.Time { return now }
	if _, err := s.syncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * fileSyncUnrootedTrust)
	result, err := s.syncOnce(context.Background())
	if err != nil || result.chunksUploaded != 0 {
		t.Fatalf("an unchanged rooted tree sent %+v %v after a long time, want nothing", result, err)
	}
}
