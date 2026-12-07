package platform

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/server"
)

// The handler tests call the handler function, so a route that is never
// registered on the mux passes them all and answers 404 in production (a
// review found the registration dropped by an amend). These tests go through
// the registered routes:
//
//  1. a POST to held-chunks on the real mux reaches the handler, and an
//     unauthenticated one is refused as the chunk route refuses it (403);
//  2. every /internal/computers/ route a client in internal/filecas names is
//     registered on the mux: a client route with no server registration fails.
func registeredMux(t *testing.T) *server.Server {
	store, root := openTestPlatformStore(t)
	handler := NewHandler(NewService(store, filepath.Join(root, "artifacts"), ""))
	srv := server.NewServer("platform-test", "0")
	RegisterRoutes(srv, handler)
	return srv
}

func TestHeldChunksIsRegisteredOnTheRealMuxUnderTheChunkRoutesAuthority(t *testing.T) {
	srv := registeredMux(t)
	digest := strings.Repeat("a", 64)
	body := `{"computer_id":"computer-a","digests":["` + digest + `"]}`
	send := func(method, path string, trusted bool) int {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if trusted {
			req.Header.Set("X-Internal-Caller", "true")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := send(http.MethodPost, "/internal/computers/files/held-chunks", true); code != http.StatusOK {
		t.Fatalf("trusted POST through the mux = %d, want 200", code)
	}
	unauth, chunk := send(http.MethodPost, "/internal/computers/files/held-chunks", false), send(http.MethodHead, "/internal/computers/files/chunks/"+digest+"?computer_id=computer-a", false)
	if unauth != http.StatusForbidden || unauth != chunk {
		t.Fatalf("unauthenticated held-chunks = %d, the chunk route = %d; want both 403", unauth, chunk)
	}
}

func TestEveryRouteTheFilecasClientCallsIsRegistered(t *testing.T) {
	srv := registeredMux(t)
	files, err := filepath.Glob("../filecas/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no filecas sources: %v", err)
	}
	lit := regexp.MustCompile(`"(/internal/computers/[a-z/-]+)"`)
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range lit.FindAllStringSubmatch(string(src), -1) {
			seen++
			req := httptest.NewRequest(http.MethodPost, m[1], bytes.NewBufferString("{}"))
			req.Header.Set("X-Internal-Caller", "true")
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code == http.StatusNotFound {
				t.Errorf("filecas calls %s, which no handler is registered for (404)", m[1])
			}
		}
	}
	if seen == 0 {
		t.Fatal("the guard found no client route: its pattern is stale")
	}
}
