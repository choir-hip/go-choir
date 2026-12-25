package platform

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The podcast service's internal routes. The proxy answers the public read
// and gates every operator route (a platform operator's account); corpusd
// accepts only the proxy's host-internal credential here. The account feeds
// route also requires the proxy's trusted X-Authenticated-User header.
const (
	PodcastClipsPath = "/internal/platform/podcast-clips"
	// PublishedPodcastClipsPath is the guest-readable copy of the same read.
	PublishedPodcastClipsPath = "/internal/platform/published/podcast-clips"
	PodcastEpisodesPath       = "/internal/platform/operator/podcasts/episodes"
	PodcastTranscriptsPath    = "/internal/platform/operator/podcasts/transcripts"
	PodcastClipsWritePath     = "/internal/platform/operator/podcasts/clips"
	PodcastClipsPrunePath     = "/internal/platform/operator/podcasts/clips/prune"
	PodcastPassageHintsPath   = "/internal/platform/operator/podcasts/passage-hints"
	PodcastFeedsListedPath    = "/internal/platform/operator/podcasts/feeds/listed"
	// PodcastAccountFeedsPath takes the phone's subscription snapshot report
	// (POST, trusted proxy caller and X-Authenticated-User required).
	PodcastAccountFeedsPath = "/internal/platform/podcast-feeds"
	// PodcastOperatorFeedsPath is the worker's feed roster (GET): operator
	// featured feeds plus active account-subscribed feeds, no account identity.
	PodcastOperatorFeedsPath = "/internal/platform/operator/podcasts/feeds"
	PodcastPopularPath       = "/internal/platform/podcast-popular"
	PodcastTranscriptPath    = "/internal/platform/podcast-transcript"

	podcastMaxBody = 6 << 20
	// podcastAccountFeedsMaxBody admits the largest valid 50-feed snapshot with
	// maximum-length (2 KiB) feed URLs (>100 KiB) plus an optional now_playing.
	podcastAccountFeedsMaxBody = 256 << 10
	podcastMaxAccountBody      = podcastAccountFeedsMaxBody
	podcastMaxEpisodeListing   = 500
)

func (h *Handler) podcastRefuse(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return true
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return true
	}
	return false
}

func podcastFail(w http.ResponseWriter, what string, err error) {
	if errors.Is(err, ErrPodcastInvalid) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	if errors.Is(err, ErrPodcastSignInRequired) {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: err.Error()})
		return
	}
	if errors.Is(err, ErrPodcastAccountFeedLimit) {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: err.Error()})
		return
	}

	log.Printf("corpusd: podcast %s: %v", what, err)
	writeJSON(w, http.StatusInternalServerError, apiError{Error: "podcast service failed"})
}

func decodePodcastBodyLimit(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return false
	}
	return true
}

func decodePodcastBody(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodePodcastBodyLimit(w, r, podcastMaxBody, v)
}

// HandlePodcastClips serves GET PodcastClipsPath: the public bulk read.
func (h *Handler) HandlePodcastClips(w http.ResponseWriter, r *http.Request) {
	if h.podcastRefuse(w, r, http.MethodGet) {
		return
	}
	h.servePodcastClips(w, r)
}

// HandleInternalPublishedPodcastClips serves GET PublishedPodcastClipsPath: the
// same bulk read for a computer's programme route, under the published family
// a guest reaches through the site relay (the relay carries /internal/platform/
// published and nothing of PodcastClipsPath). The admission is the published
// reads' (admitPublishedRead); the parameters, caps and answer are the public
// route's.
func (h *Handler) HandleInternalPublishedPodcastClips(w http.ResponseWriter, r *http.Request) {
	if !h.admitPublishedRead(w, r) {
		return
	}
	h.servePodcastClips(w, r)
}

func (h *Handler) servePodcastClips(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 0
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "limit must be a non-negative integer"})
			return
		}
		limit = n
	}
	var routes []string
	for _, route := range q["route"] {
		if route = strings.TrimSpace(route); route != "" {
			routes = append(routes, route)
		}
	}
	var feeds []string
	for _, feed := range q["feed"] {
		if feed = strings.TrimSpace(feed); feed != "" {
			feeds = append(feeds, feed)
		}
	}
	resp, err := h.service.ListPodcastClips(r.Context(), routes, feeds, limit)
	if err != nil {
		podcastFail(w, "clips read", err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandlePodcastEpisodes serves POST (record) and GET (list) of episodes.
func (h *Handler) HandlePodcastEpisodes(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if h.podcastRefuse(w, r, http.MethodGet) {
			return
		}
		q := r.URL.Query()
		var since time.Time
		if raw := strings.TrimSpace(q.Get("since")); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "since is not RFC 3339"})
				return
			}
			since = t
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		if q.Get("need") == "transcribed" {
			// The clip matcher's read (podcast_transcribed.go), with its own bound.
			list, err := h.service.ListTranscribedPodcastEpisodes(r.Context(), since, limit)
			if err != nil {
				podcastFail(w, "transcribed episode list", err)
				return
			}
			for i := range list {
				list[i].Notes = ""
			}
			writeJSON(w, http.StatusOK, map[string]any{"episodes": list})
			return
		}
		if limit > podcastMaxEpisodeListing {
			limit = podcastMaxEpisodeListing
		}
		featuredOnly := strings.TrimSpace(q.Get("scope")) == "featured"
		workerID := strings.TrimSpace(q.Get("worker"))
		claimCount := 0
		if rawClaim := strings.TrimSpace(q.Get("claim")); rawClaim != "" {
			n, err := strconv.Atoi(rawClaim)
			if err != nil || n < 0 {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "claim must be a non-negative integer"})
				return
			}
			claimCount = n
		}
		var renewIDs []string
		if rawRenew := strings.TrimSpace(q.Get("renew")); rawRenew != "" {
			for _, part := range strings.Split(rawRenew, ",") {
				if id := strings.TrimSpace(part); id != "" {
					renewIDs = append(renewIDs, id)
				}
			}
		}
		list, err := h.service.ListPodcastEpisodesForWorker(r.Context(), q.Get("need") == "transcript", since, limit, featuredOnly, workerID, claimCount, renewIDs...)
		if err != nil {
			podcastFail(w, "episode list", err)
			return
		}
		// The enclosure URL and the rest are the listing's; notes stay home.
		for i := range list {
			list[i].Notes = ""
		}
		writeJSON(w, http.StatusOK, map[string]any{"episodes": list})
		return
	}
	if h.podcastRefuse(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Episodes []PodcastEpisodeIn `json:"episodes"`
	}
	if !decodePodcastBody(w, r, &req) {
		return
	}
	recorded, fresh, skipped, err := h.service.RecordPodcastEpisodes(r.Context(), req.Episodes)
	if err != nil {
		podcastFail(w, "episode record", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"recorded": recorded, "new": fresh, "skipped": skipped})
}

// HandlePodcastTranscripts serves PUT of one episode's transcript.
func (h *Handler) HandlePodcastTranscripts(w http.ResponseWriter, r *http.Request) {
	if h.podcastRefuse(w, r, http.MethodPut) {
		return
	}
	var t PodcastTranscript
	if !decodePodcastBody(w, r, &t) {
		return
	}
	n, kept, err := h.service.PutPodcastTranscript(r.Context(), t)
	if err != nil {
		podcastFail(w, "transcript put", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"segments": n, "kept": kept})
}

// HandlePodcastClipsWrite serves PUT of clips.
func (h *Handler) HandlePodcastClipsWrite(w http.ResponseWriter, r *http.Request) {
	if h.podcastRefuse(w, r, http.MethodPut) {
		return
	}
	var req struct {
		Clips []PodcastClipIn `json:"clips"`
	}
	if !decodePodcastBody(w, r, &req) {
		return
	}
	n, err := h.service.PutPodcastClips(r.Context(), req.Clips)
	if err != nil {
		podcastFail(w, "clips put", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"clips": n})
}

// HandlePodcastClipsPrune serves POST of permanent dead-clip prunes.
func (h *Handler) HandlePodcastClipsPrune(w http.ResponseWriter, r *http.Request) {
	if h.podcastRefuse(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Clips []PodcastClipPruneIn `json:"clips"`
	}
	if !decodePodcastBody(w, r, &req) {
		return
	}
	n, err := h.service.PrunePodcastClips(r.Context(), req.Clips)
	if err != nil {
		podcastFail(w, "clips prune", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"pruned": n})
}

// HandlePodcastPassageHints serves POST of host-internal semantic podcast
// passage hints built from stored story vectors (zero embedder calls).
func (h *Handler) HandlePodcastPassageHints(w http.ResponseWriter, r *http.Request) {
	if h.podcastRefuse(w, r, http.MethodPost) {
		return
	}
	var req PodcastPassageHintsRequest
	if !decodePodcastBody(w, r, &req) {
		return
	}
	resp, err := h.service.PodcastPassageHints(r.Context(), req)
	if err != nil {
		podcastFail(w, "passage hints", err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandlePodcastPopular serves GET of the popular list.
func (h *Handler) HandlePodcastPopular(w http.ResponseWriter, r *http.Request) {
	if h.podcastRefuse(w, r, http.MethodGet) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := h.service.ListPodcastPopular(r.Context(), limit)
	if err != nil {
		podcastFail(w, "popular", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"feeds": list})
}

// HandlePodcastTranscript serves GET of one episode's transcript. The proxy's
// trusted X-Authenticated-User header identifies the signed-in account, so a
// non-featured feed's transcript is served only to its subscriber.
func (h *Handler) HandlePodcastTranscript(w http.ResponseWriter, r *http.Request) {
	if h.podcastRefuse(w, r, http.MethodGet) {
		return
	}
	q := r.URL.Query()
	userID := strings.TrimSpace(r.Header.Get("X-Authenticated-User"))
	resp, err := h.service.GetPodcastTranscriptFor(r.Context(), q.Get("feed"), q.Get("guid"), userID)
	if err != nil {
		podcastFail(w, "transcript read", err)
		return
	}
	if resp == nil {
		writeJSON(w, http.StatusNotFound, apiError{Error: "no transcript for that episode yet"})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandlePodcastAccountFeeds serves POST PodcastAccountFeedsPath: a signed-in
// account's snapshot report of its subscriptions and optional now-playing hint.
func (h *Handler) HandlePodcastAccountFeeds(w http.ResponseWriter, r *http.Request) {
	if h.podcastRefuse(w, r, http.MethodPost) {
		return
	}
	userID := strings.TrimSpace(r.Header.Get("X-Authenticated-User"))
	if userID == "" || len(userID) > podcastMaxUserIDBytes {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: ErrPodcastSignInRequired.Error()})
		return
	}
	var req PodcastFeedsRequest
	if !decodePodcastBodyLimit(w, r, podcastAccountFeedsMaxBody, &req) {
		return
	}
	resp, err := h.service.ReportPodcastFeeds(r.Context(), userID, req)
	if err != nil {
		podcastFail(w, "feeds report", err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandlePodcastOperatorFeeds serves GET PodcastOperatorFeedsPath: the worker's
// roster of operator-featured feeds and active account-subscribed feeds, paged
// with limit (default 500, max 1000) and offset (default 0).
func (h *Handler) HandlePodcastOperatorFeeds(w http.ResponseWriter, r *http.Request) {
	if h.podcastRefuse(w, r, http.MethodGet) {
		return
	}
	q := r.URL.Query()
	limit := podcastOperatorFeedsDefaultLimit
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "limit must be a positive integer"})
			return
		}
		limit = n
	}
	if limit > podcastOperatorFeedsMaxLimit {
		limit = podcastOperatorFeedsMaxLimit
	}
	offset := 0
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "offset must be a non-negative integer"})
			return
		}
		offset = n
	}
	list, next, hasMore, err := h.service.ListPodcastOperatorFeedsPage(r.Context(), limit, offset)
	if err != nil {
		podcastFail(w, "operator feeds", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"feeds": list, "next_offset": next, "has_more": hasMore})
}

// HandlePodcastFeedsListed serves PUT of the operator's list of public feeds.
func (h *Handler) HandlePodcastFeedsListed(w http.ResponseWriter, r *http.Request) {
	if h.podcastRefuse(w, r, http.MethodPut) {
		return
	}
	var req struct {
		Feeds  []PodcastFeedListing `json:"feeds"`
		Listed *bool                `json:"listed"`
	}
	if !decodePodcastBody(w, r, &req) {
		return
	}
	listed := req.Listed == nil || *req.Listed
	n, err := h.service.SetPodcastFeedsListed(r.Context(), req.Feeds, listed)
	if err != nil {
		podcastFail(w, "feeds listed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"feeds": n})
}
