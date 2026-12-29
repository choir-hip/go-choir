package proxy

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/platform"
)

// Shows "Connect YouTube" (docs/changes/2026-12-19-shows-youtube-oauth-server.md).
//
//	POST /api/platform/youtube/connect/start     signed-in Choir session: begin a Google youtube.readonly transaction
//	GET  /api/platform/youtube/connect/callback  Google's redirect (no session; the one-use state authenticates it)
//	POST /api/platform/youtube/connect/inspect   same session: which channel a staged handle would attach
//	POST /api/platform/youtube/connect/redeem    same session: attach it
//	POST /api/platform/youtube/disconnect        revoke, bump the epoch, purge
//	GET  /api/platform/youtube/{status,subscriptions,playlists,playlist-items,videos}
//
// Only cookie sessions and unbound app sessions may hold a YouTube grant.
// The proxy sends corpusd the account in X-Authenticated-User
// and nothing from Google ever comes back to the client except typed data and
// a redirect. Every answer is no-store.

const (
	youtubePublicPrefix = "/api/platform/youtube/"
	youtubeMaxBody      = 4096
)

var youtubeRoutes = map[string]string{
	"status": http.MethodGet, "connect/start": http.MethodPost, "connect/callback": http.MethodGet,
	"connect/inspect": http.MethodPost, "connect/redeem": http.MethodPost, "disconnect": http.MethodPost,
	"subscriptions": http.MethodGet, "playlists": http.MethodGet, "playlist-items": http.MethodGet, "videos": http.MethodGet,
	"latest": http.MethodGet, "search": http.MethodGet,
}

// youtubeQueryParams are the only query parameters forwarded to a read.
var youtubeQueryParams = []string{"page_token", "playlist_id", "ids", "q", "refresh"}

func isYouTubePath(path string) bool { return strings.HasPrefix(path, youtubePublicPrefix) }

func youtubeNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func canHoldYouTubeGrant(a *AuthResult) bool {
	if a == nil || strings.TrimSpace(a.UserID) == "" {
		return false
	}
	return a.AuthMethod == "cookie" || (a.AuthMethod == "api_key" && strings.TrimSpace(a.ComputerID) == "" && hasAPIKeyScope(a.Scopes, auth.AppSessionScope))
}

// HandlePlatformYouTube serves every /api/platform/youtube/ route.
func (h *Handler) HandlePlatformYouTube(w http.ResponseWriter, r *http.Request) {
	youtubeNoStore(w)
	route := strings.TrimPrefix(r.URL.Path, youtubePublicPrefix)
	route, scoped := strings.CutPrefix(route, "scoped/")
	method, ok := youtubeRoutes[route]
	if !ok || (scoped && method != http.MethodPost) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
		return
	}
	if r.Method != method {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	if route == "connect/callback" {
		h.handleYouTubeCallback(w, r)
		return
	}
	authResult, err := h.authenticate(r)
	if err != nil || authResult == nil || strings.TrimSpace(authResult.UserID) == "" {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if !canHoldYouTubeGrant(authResult) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "a signed-in session is required"})
		return
	}
	// A cookie change must not retarget a confirmation made in another account.
	if (scoped || route == "disconnect" && authResult.AuthMethod == "cookie") && r.Header.Get("X-Choir-Expected-Owner") != authResult.UserID {
		writeJSON(w, http.StatusConflict, errorResponse{Error: "account changed"})
		return
	}
	var body []byte
	if method == http.MethodPost {
		// JSON only: a cross-site form cannot send it.
		if mt := strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0])); mt != "application/json" {
			writeJSON(w, http.StatusUnsupportedMediaType, errorResponse{Error: "application/json required"})
			return
		}
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, youtubeMaxBody))
		if err != nil {
			writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "request body too large"})
			return
		}
	}
	path := platform.YouTubePathPrefix + route
	if method == http.MethodGet {
		q := url.Values{}
		for _, k := range youtubeQueryParams {
			if v := r.URL.Query().Get(k); v != "" {
				if len(v) > 1024 {
					writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request"})
					return
				}
				q.Set(k, v)
			}
		}
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
	}
	headers := map[string]string{"X-Authenticated-User": authResult.UserID}
	status, raw, err := h.corpusdCallHeaders(r.Context(), method, path, "application/json", headers, body)
	if err != nil {
		log.Printf("proxy: youtube %s: corpusd unavailable", route)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "youtube service unavailable"})
		return
	}
	if route == "status" && status == http.StatusOK && authResult.AuthMethod == "cookie" {
		w.Header().Set("X-Choir-YouTube-Owner", authResult.UserID)
	}
	relayJSON(w, status, raw)
}

// handleYouTubeCallback relays Google's redirect: only code, state and error
// reach corpusd, and the answer is a 302 to a return target corpusd chose from
// its allowlist. Nothing about the query is logged.
func (h *Handler) handleYouTubeCallback(w http.ResponseWriter, r *http.Request) {
	q := url.Values{}
	for _, k := range []string{"code", "state", "error"} {
		if v := r.URL.Query().Get(k); v != "" {
			if len(v) > 2048 {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request"})
				return
			}
			q.Set(k, v)
		}
	}
	path := platform.YouTubePathPrefix + "connect/callback"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	status, raw, err := h.corpusdCallHeaders(r.Context(), http.MethodGet, path, "", nil, nil)
	if err != nil {
		log.Printf("proxy: youtube callback: corpusd unavailable")
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "youtube service unavailable"})
		return
	}
	if status != http.StatusOK {
		relayJSON(w, status, raw)
		return
	}
	var resp platform.YouTubeCallbackResponse
	if json.Unmarshal(raw, &resp) != nil || !strings.HasPrefix(resp.RedirectTo, "https://") {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "youtube service unavailable"})
		return
	}
	w.Header().Set("Location", resp.RedirectTo)
	w.WriteHeader(http.StatusFound)
}
