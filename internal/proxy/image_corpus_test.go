package proxy

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicImageChecksDigestAndCaches(t *testing.T) {
	data := []byte{0xff, 0xd8, 0xff, 1}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	for _, corrupt := range []bool{false, true} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/web") {
				t.Errorf("expected default web variant, got %s", r.URL.Path)
			}
			w.Header().Set("ETag", `"`+digest+`"`)
			w.Header().Set("Content-Type", "image/jpeg")
			if corrupt {
				_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 2})
				return
			}
			_, _ = w.Write(data)
		}))
		h := &Handler{cfg: &Config{CorpusdURL: upstream.URL}, corpusd: upstream.Client()}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/platform/images/img-"+digest, nil)
		h.HandlePlatformImage(w, r)
		upstream.Close()
		if corrupt {
			if w.Code != http.StatusBadGateway || w.Header().Get("Cache-Control") != "" {
				t.Fatalf("corrupt response: %d %v", w.Code, w.Header())
			}
			continue
		}
		if w.Code != http.StatusOK || w.Body.String() != string(data) || w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
			w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" ||
			w.Header().Get("ETag") != `"`+digest+`"` {
			t.Fatalf("image response: %d %v", w.Code, w.Header())
		}
	}
}
