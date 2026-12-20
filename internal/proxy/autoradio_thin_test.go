package proxy

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// K17 S2: the thin-client Autoradio routes ride the generic /api/ forward
// (HandleProtectedAPI): signed-in only, scoped read:runtime, and the audio's
// validators and byte ranges pass through untouched, so a thin player can seek
// and revalidate through the proxy exactly as against the guest.
//
// Failure list: an unauthenticated call reaches the guest (T1); a key without
// read:runtime reaches it (T2); Range or If-None-Match is dropped, or the
// guest's 206, 304, Content-Range, ETag, Accept-Ranges, Cache-Control or
// Content-Type are rewritten (T3); a write method is forwarded as a read (T4).
func TestProxyThinAutoradioRoutesAuthAndPassThrough(t *testing.T) {
	handler, _, autoputer, store := testProxyEnvWithAuthStore(t)
	var hits atomic.Int32
	var gotRange, gotINM, gotUser atomic.Value
	setUpstream(autoputer, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotRange.Store(r.Header.Get("Range"))
		gotINM.Store(r.Header.Get("If-None-Match"))
		gotUser.Store(r.Header.Get("X-Authenticated-User"))
		w.Header().Set("ETag", `"abc"`)
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Header().Set("Content-Type", "audio/wav")
		if r.Header.Get("If-None-Match") == `"abc"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Range", "bytes 0-3/100")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("RIFF"))
			return
		}
		_, _ = w.Write([]byte("RIFFWAVE"))
	}))

	paths := []string{"/api/autoradio/thin/programme", "/api/autoradio/thin/queue", "/api/autoradio/thin/speech/entry-1"}

	// T1: no credential, no guest.
	for _, p := range paths {
		rec := httptest.NewRecorder()
		handler.HandleAPI(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("T1 %s unauthenticated = %d, want 401", p, rec.Code)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("T1: %d unauthenticated requests reached the guest", hits.Load())
	}

	// T2: a key that cannot read the runtime is refused before the guest.
	_, narrow := createTestAPIKey(t, handler, store, "thin-narrow", []string{"read:texture"}, nil)
	for _, p := range paths {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.Header.Set("Authorization", "Bearer "+narrow)
		rec := httptest.NewRecorder()
		handler.HandleAPI(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("T2 %s with read:texture = %d, want 403", p, rec.Code)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("T2: %d unscoped requests reached the guest", hits.Load())
	}

	// T3: a reader passes through, with the headers a thin player needs.
	user, secret := createTestAPIKey(t, handler, store, "thin-reader", []string{"read:runtime"}, nil)
	do := func(method, path string, hdr ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		rec := httptest.NewRecorder()
		handler.HandleAPI(rec, req)
		return rec
	}
	full := do(http.MethodGet, paths[2])
	if full.Code != http.StatusOK || full.Header().Get("ETag") != `"abc"` || full.Header().Get("Accept-Ranges") != "bytes" ||
		full.Header().Get("Cache-Control") != "private, max-age=3600" || full.Header().Get("Content-Type") != "audio/wav" {
		t.Fatalf("T3 full: %d %v", full.Code, full.Header())
	}
	if got, _ := gotUser.Load().(string); got != user.ID {
		t.Fatalf("the guest saw owner %q, want the key's %q", got, user.ID)
	}
	part := do(http.MethodGet, paths[2], "Range", "bytes=0-3")
	if part.Code != http.StatusPartialContent || part.Header().Get("Content-Range") != "bytes 0-3/100" || part.Body.String() != "RIFF" {
		t.Fatalf("T3 range: %d %v %q", part.Code, part.Header(), part.Body.String())
	}
	if got, _ := gotRange.Load().(string); got != "bytes=0-3" {
		t.Fatalf("Range reached the guest as %q", got)
	}
	nm := do(http.MethodGet, paths[2], "If-None-Match", `"abc"`)
	if nm.Code != http.StatusNotModified || nm.Body.Len() != 0 {
		t.Fatalf("T3 conditional: %d with %d bytes", nm.Code, nm.Body.Len())
	}
	if got, _ := gotINM.Load().(string); got != `"abc"` {
		t.Fatalf("If-None-Match reached the guest as %q", got)
	}
	for _, p := range paths[:2] {
		if rec := do(http.MethodGet, p); rec.Code != http.StatusOK {
			t.Errorf("T3 %s = %d", p, rec.Code)
		}
	}

	// T4: a reader's key cannot write; the thin routes are reads.
	if rec := do(http.MethodPost, paths[0]); rec.Code != http.StatusForbidden {
		t.Errorf("T4 POST with read:runtime = %d, want 403", rec.Code)
	}
}
