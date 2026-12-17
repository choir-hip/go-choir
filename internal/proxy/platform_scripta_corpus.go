package proxy

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/platform"
)

// HandleScriptaCorpusPublication is the public Choir.news endpoint for
// Scripta's consent-gated corpus handoff (Mission 22 E4). It authenticates the
// Choir session/API key, names the linked Choir owner from that credential,
// and forwards the handoff to corpusd's internal receiver. The caller can
// never choose the owner in the body.
func (h *Handler) HandleScriptaCorpusPublication(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, err := h.authenticate(r)
	if err != nil || authResult == nil || strings.TrimSpace(authResult.UserID) == "" {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if !h.authorizeAPIKeyScope(w, r, authResult) {
		h.lifecycle.record("scripta_corpus.authz", "forbidden", time.Since(started))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, (3<<20)+1))
	if err != nil || len(body) > 3<<20 {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "corpus handoff body is too large"})
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/platform/publications/scripta-corpus")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	u, err := url.Parse(target)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	q := u.Query()
	q.Set("owner_id", strings.TrimSpace(authResult.UserID))
	u.RawQuery = q.Encode()
	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build platform request"})
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(httpReq)
	resp, err := h.corpusd.Do(httpReq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to reach corpus publication service"})
		return
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := readPlatformBody(resp.Body, resp.ContentLength)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to read corpus publication response"})
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusForbidden ||
			resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusTooManyRequests {
			writeJSON(w, resp.StatusCode, errorResponse{Error: strings.TrimSpace(string(respBody))})
			return
		}
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "corpus publication failed"})
		return
	}
	var out platform.PublishTextureResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to decode corpus publication response"})
		return
	}
	writeJSON(w, http.StatusCreated, out)
	h.lifecycle.record("scripta_corpus.publish", lifecycleHTTPStatus(http.StatusCreated), time.Since(started))
}
