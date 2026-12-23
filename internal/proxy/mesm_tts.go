package proxy

// The allowlisted Apache-2.0 mesm-tts voice assets, served read-only at
// /mesm-tts/ from host disk. Only the 27 pinned paths in
// mobile/AutoradioLab/mesm-tts.ts MESM_ASSETS are served; the GPL eSpeak NG
// files (espeak.mjs, kokoro-phonemize.mjs) and every other path are refused.
// This route never reaches a computer. Failure list: mesm_tts_test.go.

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const mesmTTSPrefix = "/mesm-tts/"

// mesmTTSAssets is the strict fail-closed allowlist: path -> Content-Type.
// mesm_tts_test.go checks it equals MESM_ASSETS parsed from mesm-tts.ts.
var mesmTTSAssets = map[string]string{
	"LICENSE":                      "text/plain; charset=utf-8",
	"NOTICE":                       "text/plain; charset=utf-8",
	"v3/paradee.mjs":               "text/javascript; charset=utf-8",
	"v3/engine/pdn.mjs":            "text/javascript; charset=utf-8",
	"v3/engine/pdn.wasm":           "application/wasm",
	"v3/engine/pdn_r.wasm":         "application/wasm",
	"v3/frontend/plx2.mjs":         "text/javascript; charset=utf-8",
	"v3/frontend/plx2_nn.wasm":     "application/wasm",
	"v3/frontend/us.plx2":          "application/octet-stream",
	"v3/frontend/misaki_lite.mjs":  "text/javascript; charset=utf-8",
	"v3/frontend/misaki.js":        "text/javascript; charset=utf-8",
	"v3/frontend/espeak_chain.mjs": "text/javascript; charset=utf-8",
	"v3/frontend/tokenizer.mjs":    "text/javascript; charset=utf-8",
	"v3/frontend/tokenizer.json":   "application/json",
	"v3/models/v3.pdn":             "application/octet-stream",
	"pv/engine/pdn.mjs":            "text/javascript; charset=utf-8",
	"pv/engine/pdn.wasm":           "application/wasm",
	"pv/engine/pdn_r.wasm":         "application/wasm",
	"voices/wren.pdn":              "application/octet-stream",
	"voices/everly.pdn":            "application/octet-stream",
	"voices/hadley.pdn":            "application/octet-stream",
	"voices/miles.pdn":             "application/octet-stream",
	"voices/trevor.pdn":            "application/octet-stream",
	"voices/bryony.pdn":            "application/octet-stream",
	"voices/maeve.pdn":             "application/octet-stream",
	"voices/edwin.pdn":             "application/octet-stream",
	"voices/hugh.pdn":              "application/octet-stream",
}

// HandleMesmTTS serves /mesm-tts/<path> for the 27 allowlisted assets only.
// Every other path is 404 JSON with no-store; only GET and HEAD are accepted.
// The ETag is a strong hash of the bytes so browsers cache the ~6 MB voice
// weights and revalidate them; no Last-Modified is sent.
func (h *Handler) HandleMesmTTS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	name, ok := strings.CutPrefix(r.URL.Path, mesmTTSPrefix)
	contentType, allowed := mesmTTSAssets[name]
	if !ok || !allowed || name == "" || strings.ContainsAny(name, "\\\x00") ||
		hasSegment(name, func(s string) bool { return s == "" || s == "." || s == ".." }) {
		mesmTTSNotFound(w)
		return
	}
	if h == nil || h.cfg == nil || strings.TrimSpace(h.cfg.MesmTTSRoot) == "" {
		mesmTTSNotFound(w)
		return
	}
	root, err := os.OpenRoot(strings.TrimSpace(h.cfg.MesmTTSRoot))
	if err != nil {
		mesmTTSNotFound(w)
		return
	}
	defer func() { _ = root.Close() }()

	// Lstat rejects a symlinked leaf (even one that stays inside the root);
	// os.OpenRoot confines traversal inside the root.
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		mesmTTSNotFound(w)
		return
	}
	file, err := root.Open(name)
	if err != nil {
		mesmTTSNotFound(w)
		return
	}
	defer func() { _ = file.Close() }()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		mesmTTSNotFound(w)
		return
	}
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		mesmTTSNotFound(w)
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		mesmTTSNotFound(w)
		return
	}
	sum := hasher.Sum(nil)
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:16])+`"`)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("Content-Type", contentType)
	http.ServeContent(w, r, name, time.Time{}, file)
}

func mesmTTSNotFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
}
