package proxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

func (h *Handler) HandlePlatformImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	id, variant, ok := imagecorpus.ParsePath(strings.TrimPrefix(r.URL.Path, platform.PublicImageCorpusPrefix))
	if !ok {
		http.NotFound(w, r)
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, platform.ImageCorpusPath+"/"+id+"/"+variant)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	hostauth.MarkInternal(req)
	client := *h.corpusd
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		http.NotFound(w, r)
		return
	}
	if resp.StatusCode != http.StatusOK {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, provider.MaxImageInputBytes+1))
	if err != nil || len(data) > provider.MaxImageInputBytes {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	sum := sha256.Sum256(data)
	tag := `"` + hex.EncodeToString(sum[:]) + `"`
	mime := provider.SniffImageType(data)
	if resp.Header.Get("ETag") != tag || mime != "image/jpeg" || resp.Header.Get("Content-Type") != mime {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("ETag", tag)
	http.ServeContent(w, r, variant+".jpg", time.Time{}, bytes.NewReader(data))
}
