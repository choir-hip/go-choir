package platform

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/filecas"
)

// Ways the batch held-chunk check (POST files/held-chunks) could fail, written
// before the code. It replaces one HEAD per chunk, so it must answer exactly
// what HEAD answers, for many digests in one request:
//
//  1. it reports a chunk the host does not hold, or omits one it holds;
//  2. it finds another computer's chunk (the check stays in the caller's own
//     namespace);
//  3. a held chunk is not claimed (its mtime is not refreshed), so the GC
//     grace window lapses before the root that names it commits;
//  4. an unauthenticated caller, or one whose capability is another
//     computer's, can ask;
//  5. a malformed digest, an empty list, an unknown field or a list over the
//     bound is accepted instead of refused (400);
//  6. the bound is not derived from the body limit: a full list must fit the
//     relayed-body cap (1 MiB) with room to spare;
//  7. a method other than POST is answered.
func heldChunkDigest(i int) (string, []byte) {
	data := []byte(fmt.Sprintf("sealed chunk %d", i))
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), data
}

func TestFileCASHeldChunksAnswersExactlyWhatHeadAnswersAndClaims(t *testing.T) {
	store, root := openTestPlatformStore(t)
	service := NewService(store, filepath.Join(root, "artifacts"), "")
	handler := NewHandler(service)
	var held, missing []string
	for i := 0; i < 6; i++ {
		digest, data := heldChunkDigest(i)
		if i%2 == 0 {
			if err := service.PinFileChunk(t.Context(), "computer-a", digest, data); err != nil {
				t.Fatal(err)
			}
			held = append(held, digest)
		} else {
			missing = append(missing, digest)
		}
	}
	// A chunk only computer-b holds.
	otherDigest, otherData := heldChunkDigest(100)
	if err := service.PinFileChunk(t.Context(), "computer-b", otherDigest, otherData); err != nil {
		t.Fatal(err)
	}
	ask := func(method, body string, trusted bool) (int, []string) {
		req := httptest.NewRequest(method, "/internal/computers/files/held-chunks", bytes.NewBufferString(body))
		if trusted {
			req.Header.Set("X-Internal-Caller", "true")
		}
		rec := httptest.NewRecorder()
		handler.HandleFileCASHeldChunks(rec, req)
		var out struct {
			Held []string `json:"held"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out.Held
	}
	list := func(computer string, digests ...string) string {
		b, _ := json.Marshal(map[string]any{"computer_id": computer, "digests": digests})
		return string(b)
	}
	all := append(append([]string{}, held...), missing...)
	all = append(all, otherDigest)
	code, got := ask(http.MethodPost, list("computer-a", all...), true)
	if code != http.StatusOK || len(got) != len(held) {
		t.Fatalf("held = %d %v, want 200 and %v", code, got, held)
	}
	for i := range held {
		if got[i] != held[i] {
			t.Fatalf("held[%d] = %s, want %s", i, got[i], held[i])
		}
	}
	// (2) the other computer's chunk is not found from computer-a, and is from b.
	if _, got := ask(http.MethodPost, list("computer-b", all...), true); len(got) != 1 || got[0] != otherDigest {
		t.Fatalf("computer-b held %v, want only its own chunk", got)
	}
	// (3) a held chunk is claimed.
	path, err := service.artifactPath(filepath.Join("sha256", "file-cas-chunks", "computer-a", held[0]))
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	ask(http.MethodPost, list("computer-a", held[0]), true)
	if info, err := os.Stat(path); err != nil || time.Since(info.ModTime()) > time.Hour {
		t.Fatalf("a held chunk was not claimed: %v %v", info, err)
	}
	// (4) no capability.
	if code, _ := ask(http.MethodPost, list("computer-a", held[0]), false); code != http.StatusForbidden {
		t.Fatalf("unauthenticated = %d, want 403", code)
	}
	// (5) refusals.
	for name, body := range map[string]string{
		"empty list":     list("computer-a"),
		"bad digest":     list("computer-a", "zz"),
		"no computer":    list("", held[0]),
		"unknown field":  `{"computer_id":"computer-a","digests":["` + held[0] + `"],"x":1}`,
		"not json":       `nope`,
		"over the bound": list("computer-a", repeatDigest(held[0], maxHeldChunkDigests+1)...),
	} {
		if code, _ := ask(http.MethodPost, body, true); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, code)
		}
	}
	// (6) a full list fits well inside the relayed body cap.
	full := list("computer-a", repeatDigest(held[0], maxHeldChunkDigests)...)
	if len(full) > defaultRelayedBodyCap/2 {
		t.Fatalf("a full list is %d bytes; the bound must leave room under the %d byte cap", len(full), defaultRelayedBodyCap)
	}
	if code, _ := ask(http.MethodPost, full, true); code != http.StatusOK {
		t.Fatalf("a full list = %d, want 200", code)
	}
	// (7) methods.
	if code, _ := ask(http.MethodGet, "", true); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET = %d, want 405", code)
	}
}

func repeatDigest(d string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = d
	}
	return out
}

// Namespace (a review's blocking finding, refuted by reading and pinned here):
// a chunk is stored under the uploading computer's own id, so another
// computer's asking for its digest gets not-held, touches no file, and a root
// of its own naming it is refused 409 by the root's missing-chunk check, which
// reads the same namespace.
func TestHeldChunksNeverReachesAnotherComputersChunkAndTheRootRefusesIt(t *testing.T) {
	store, root := openTestPlatformStore(t)
	service := NewService(store, filepath.Join(root, "artifacts"), "")
	handler := NewHandler(service)
	digest, data := heldChunkDigest(7)
	if err := service.PinFileChunk(t.Context(), "computer-a", digest, data); err != nil {
		t.Fatal(err)
	}
	path, err := service.artifactPath(filepath.Join("sha256", "file-cas-chunks", "computer-a", digest))
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"computer_id": "computer-b", "digests": []string{digest, digest}})
	req := httptest.NewRequest(http.MethodPost, "/internal/computers/files/held-chunks", bytes.NewReader(body))
	req.Header.Set("X-Internal-Caller", "true")
	rec := httptest.NewRecorder()
	handler.HandleFileCASHeldChunks(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"held\":[]}\n" {
		t.Fatalf("computer-b asking for computer-a's chunk: %d %s, want 200 and nothing held", rec.Code, rec.Body.String())
	}
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(old) {
		t.Fatalf("computer-a's chunk was touched by computer-b's question: %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(path)), "computer-b", digest)); err == nil {
		t.Fatal("a chunk appeared in computer-b's namespace")
	}
	// A root of computer-b naming it is refused.
	manifest, err := filecas.BuildManifest("computer-b", []filecas.FileEntry{{Path: "f", Mode: 0o600, Size: int64(len(data)), Chunks: []string{digest}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	manifestJSON, _ := json.Marshal(manifest)
	rootBody, _ := json.Marshal(map[string]any{"computer_id": "computer-b", "manifest": string(manifestJSON), "head_sequence": 1})
	req = httptest.NewRequest(http.MethodPut, "/internal/computers/files/root", bytes.NewReader(rootBody))
	req.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	handler.HandleFileCASRoot(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("computer-b's root naming computer-a's chunk: %d %s, want 409", rec.Code, rec.Body.String())
	}
	// The padded computer id is trimmed as the HEAD route trims it; duplicates answer once.
	body, _ = json.Marshal(map[string]any{"computer_id": " computer-a ", "digests": []string{digest, digest}})
	req = httptest.NewRequest(http.MethodPost, "/internal/computers/files/held-chunks", bytes.NewReader(body))
	req.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	handler.HandleFileCASHeldChunks(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"held\":[\""+digest+"\"]}\n" {
		t.Fatalf("padded id with a duplicate: %d %s, want the digest once", rec.Code, rec.Body.String())
	}
}
