package proxy

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/platform"
)

// Podcast clips (docs/design/podcast-clips-2026-11-15.md section 4).
//
//	GET  /api/platform/podcast-clips                        public, no sign-in: clips of the paper's stories
//	GET  /api/platform/operator/podcasts/episodes           the operator's worker: episodes that need a transcript
//	POST /api/platform/operator/podcasts/episodes           the worker's feed items
//	PUT  /api/platform/operator/podcasts/transcripts        one episode's timed transcript
//	PUT  /api/platform/operator/podcasts/clips              clips for stories
//	POST /api/platform/operator/podcasts/clips/prune        retire clips whose enclosure returned 404/410
//
// The operator routes pass authorizePlatformOperator (a passkey session, or
// an API key not bound to a computer, whose account is on the platform
// operator roster) and then reach corpusd's internal routes, which take only
// the host credential.

const (
	podcastClipsPublicPath      = "/api/platform/podcast-clips"
	podcastFeedsPublicPath      = "/api/platform/podcast-feeds"
	podcastPopularPublicPath    = "/api/platform/podcast-popular"
	podcastTranscriptPublicPath = "/api/platform/podcast-transcript"
	podcastOperatorPrefix       = "/api/platform/operator/podcasts/"
	podcastOperatorMaxBody      = 6 << 20
	podcastAccountFeedsMaxBody  = 256 << 10 // 50 feeds x (2048-byte URL + 200-byte title) fits with room
	podcastPublicMaxRoutes      = 60
)

// podcastOperatorRoutes maps an operator path and method to corpusd's route.
var podcastOperatorRoutes = map[string]map[string]string{
	podcastOperatorPrefix + "episodes":      {http.MethodGet: platform.PodcastEpisodesPath, http.MethodPost: platform.PodcastEpisodesPath},
	podcastOperatorPrefix + "transcripts":   {http.MethodPut: platform.PodcastTranscriptsPath},
	podcastOperatorPrefix + "clips":         {http.MethodPut: platform.PodcastClipsWritePath},
	podcastOperatorPrefix + "clips/prune":   {http.MethodPost: platform.PodcastClipsPrunePath},
	podcastOperatorPrefix + "passage-hints": {http.MethodPost: platform.PodcastPassageHintsPath},
	podcastOperatorPrefix + "feeds":         {http.MethodGet: platform.PodcastOperatorFeedsPath},
	podcastOperatorPrefix + "feeds/listed":  {http.MethodPut: platform.PodcastFeedsListedPath},
}

func isPodcastOperatorPath(path string) bool {
	_, ok := podcastOperatorRoutes[path]
	return ok
}

// podcastWorkerKeyRoutes is the transcription worker's own list of what its key
// (scope operator:podcasts) may call: an exact path and method each. It is
// frozen here on purpose and is NOT derived from podcastOperatorRoutes: a
// route added to that table later is refused to this scope until someone adds
// it here (TestPodcastWorkerKeyListCoversTheOperatorTableByDecision fails
// until the new route is decided). The last entry is the signed-in transcript
// read the worker's matcher makes; its handler
// (HandlePlatformPodcastTranscript) asks no roster and forwards only feed and
// guid to corpusd, whose GetPodcastTranscriptFor reads a stored transcript of a
// featured feed and fetches nothing.
var podcastWorkerKeyRoutes = map[string]bool{
	http.MethodGet + " " + podcastOperatorPrefix + "episodes":       true,
	http.MethodPost + " " + podcastOperatorPrefix + "episodes":      true,
	http.MethodPut + " " + podcastOperatorPrefix + "transcripts":    true,
	http.MethodPut + " " + podcastOperatorPrefix + "clips":          true,
	http.MethodPost + " " + podcastOperatorPrefix + "clips/prune":   true,
	http.MethodPost + " " + podcastOperatorPrefix + "passage-hints": true,
	http.MethodGet + " " + podcastOperatorPrefix + "feeds":          true,
	http.MethodPut + " " + podcastOperatorPrefix + "feeds/listed":   true,
	http.MethodGet + " " + podcastTranscriptPublicPath:              true,
}

// podcastKeyRoute reports whether a request is one the transcription worker's
// key may make: an exact method and path of podcastWorkerKeyRoutes. A prefix,
// a trailing slash or another method is not admitted. The roster and
// computer-binding checks still run on the operator routes
// (authorizePlatformOperator).
func podcastKeyRoute(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	return podcastWorkerKeyRoutes[r.Method+" "+r.URL.Path]
}

// HandlePlatformPodcastClips serves the public bulk read.
func (h *Handler) HandlePlatformPodcastClips(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	q := url.Values{}
	routes := r.URL.Query()["route"]
	if len(routes) > podcastPublicMaxRoutes {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "too many routes"})
		return
	}
	for _, route := range routes {
		if len(route) > 512 {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid route"})
			return
		}
		q.Add("route", route)
	}
	feeds := r.URL.Query()["feed"]
	if len(feeds) > podcastPublicMaxRoutes {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "too many feeds"})
		return
	}
	for _, feed := range feeds {
		if len(feed) > 2048 {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid feed"})
			return
		}
		q.Add("feed", feed)
	}
	if limit := strings.TrimSpace(r.URL.Query().Get("limit")); limit != "" {
		if n, err := strconv.Atoi(limit); err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid limit"})
			return
		}
		q.Set("limit", limit)
	}
	path := platform.PodcastClipsPath
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	status, raw, err := h.corpusdCall(r.Context(), http.MethodGet, path, "", nil)
	if err != nil {
		log.Printf("proxy: podcast clips: %v", err)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to list clips"})
		h.lifecycle.record("platform_podcast_clips.list", "platform_error", time.Since(started))
		return
	}
	if status != http.StatusOK {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		// A clip is revocable with its story, so a clip-bearing bulk answer
		// must not be stored by an HTTP cache; clip-free complete answers keep
		// their short cache. An unreadable 200 cannot be proven clip-free.
		cacheControl := "public, max-age=60"
		var out struct {
			Clips []json.RawMessage `json:"clips"`
		}
		if err := json.Unmarshal(raw, &out); err != nil || len(out.Clips) > 0 {
			cacheControl = "no-store"
		}
		w.Header().Set("Cache-Control", cacheControl)
	}
	relayJSON(w, status, raw)
	h.lifecycle.record("platform_podcast_clips.list", lifecycleHTTPStatus(status), time.Since(started))
}

// HandlePlatformPodcastPopular serves the popular list to anyone.
func (h *Handler) HandlePlatformPodcastPopular(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	path := platform.PodcastPopularPath
	if limit := strings.TrimSpace(r.URL.Query().Get("limit")); limit != "" {
		if n, err := strconv.Atoi(limit); err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid limit"})
			return
		}
		path += "?limit=" + url.QueryEscape(limit)
	}
	status, raw, err := h.corpusdCall(r.Context(), http.MethodGet, path, "", nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "podcast service unavailable"})
		return
	}
	if status == http.StatusOK {
		w.Header().Set("Cache-Control", "public, max-age=60")
	}
	relayJSON(w, status, raw)
}

// HandlePlatformPodcastFeeds records an authenticated account's subscribed
// podcast feed snapshot for the platform worker roster
// (docs/design/podcast-feeds-intake-2026-12-17.md).
func (h *Handler) HandlePlatformPodcastFeeds(w http.ResponseWriter, r *http.Request) {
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
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, podcastAccountFeedsMaxBody))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "request body too large"})
		return
	}
	headers := map[string]string{
		"X-Authenticated-User": authResult.UserID,
	}
	status, raw, err := h.corpusdCallHeaders(r.Context(), http.MethodPost, platform.PodcastAccountFeedsPath, "application/json", headers, body)
	if err != nil {
		log.Printf("proxy: podcast feeds report: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "podcast service unavailable"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	relayJSON(w, status, raw)
}

// HandlePlatformPodcastTranscript serves one episode's transcript to a
// signed-in account: it is third-party text, so it is not public.
func (h *Handler) HandlePlatformPodcastTranscript(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, err := h.authenticate(r)
	if err != nil || authResult == nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if !h.authorizeAPIKeyScope(w, r, authResult) {
		return
	}
	feed, guid := r.URL.Query().Get("feed"), r.URL.Query().Get("guid")
	if feed == "" || guid == "" || len(feed) > 2048 || len(guid) > 2048 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "feed and guid are required"})
		return
	}
	path := platform.PodcastTranscriptPath + "?" + url.Values{"feed": {feed}, "guid": {guid}}.Encode()
	headers := map[string]string{
		"X-Authenticated-User": authResult.UserID,
	}
	status, raw, err := h.corpusdCallHeaders(r.Context(), http.MethodGet, path, "", headers, nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "podcast service unavailable"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	relayJSON(w, status, raw)
}

// HandlePlatformOperatorPodcasts serves the operator's podcast routes.
func (h *Handler) HandlePlatformOperatorPodcasts(w http.ResponseWriter, r *http.Request) {
	methods := podcastOperatorRoutes[r.URL.Path]
	target, ok := methods[r.Method]
	if !ok {
		if _, err := h.authenticate(r); err != nil {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
			return
		}
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, ok := h.authorizePlatformOperator(w, r)
	if !ok {
		return
	}
	var body []byte
	if r.Method != http.MethodGet {
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, podcastOperatorMaxBody))
		if err != nil {
			writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "request body too large"})
			return
		}
	} else {
		q := url.Values{}
		query := r.URL.Query()
		switch r.URL.Path {
		case podcastOperatorPrefix + "episodes":
			// Only the episode listing's own parameters reach corpusd.
			for _, k := range []string{"need", "since", "limit"} {
				if v := strings.TrimSpace(query.Get(k)); v != "" {
					q.Set(k, v)
				}
			}
			// scope is an allowlist: only "featured" is forwarded.
			if scope := strings.TrimSpace(query.Get("scope")); scope == "featured" {
				q.Set("scope", scope)
			}
			// Multi-worker episode lease parameters (worker id + claim count):
			// validate shape at the edge before forwarding to corpusd.
			if worker := strings.TrimSpace(query.Get("worker")); worker != "" {
				if len(worker) > 64 {
					writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid worker"})
					return
				}
				for i := 0; i < len(worker); i++ {
					c := worker[i]
					if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
						writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid worker"})
						return
					}
				}
				q.Set("worker", worker)
			}
			if rawClaim := strings.TrimSpace(query.Get("claim")); rawClaim != "" {
				n, err := strconv.Atoi(rawClaim)
				if err != nil || n < 0 || n > 50 {
					writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid claim"})
					return
				}
				q.Set("claim", rawClaim)
			}
			if rawRenew := strings.TrimSpace(query.Get("renew")); rawRenew != "" {
				parts := strings.Split(rawRenew, ",")
				if len(parts) > 50 {
					writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid renew"})
					return
				}
				clean := make([]string, 0, len(parts))
				for _, p := range parts {
					id := strings.TrimSpace(p)
					if id == "" || len(id) > 128 {
						writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid renew"})
						return
					}
					for i := 0; i < len(id); i++ {
						c := id[i]
						if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == ':' || c == '-') {
							writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid renew"})
							return
						}
					}
					clean = append(clean, id)
				}
				q.Set("renew", strings.Join(clean, ","))
			}
		case podcastOperatorPrefix + "feeds":
			// Feeds paging is numeric; refuse a malformed value before corpusd.
			for _, k := range []string{"limit", "offset"} {
				if raw := strings.TrimSpace(query.Get(k)); raw != "" {
					n, err := strconv.Atoi(raw)
					if err != nil || n < 0 || (k == "limit" && n < 1) {
						writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid " + k})
						return
					}
					q.Set(k, raw)
				}
			}
		}
		if enc := q.Encode(); enc != "" {
			target += "?" + enc
		}
	}
	log.Printf("proxy: platform operator podcast act %s %s by account %s via %s", r.Method, r.URL.Path, authResult.UserID, authResult.AuthMethod)
	contentType := ""
	if body != nil {
		contentType = "application/json"
	}
	status, raw, err := h.corpusdCall(r.Context(), r.Method, target, contentType, body)
	if err != nil {
		log.Printf("proxy: podcast operator call: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "podcast service unavailable"})
		return
	}
	relayJSON(w, status, raw)
}
