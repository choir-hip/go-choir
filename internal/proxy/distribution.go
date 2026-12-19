package proxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/distribution"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/owneract"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Automated Media Team distribution routes (K16 Track 4b, Seam 3):
//
//	POST/GET /api/distribution/takes
//	GET      /api/distribution/takes/:id
//	GET      /api/distribution/takes/:id/audio
//	GET/POST /api/distribution/drafts
//	GET/PUT  /api/distribution/drafts/:id
//	POST     /api/distribution/drafts/:id/submit
//	POST     /api/distribution/drafts/:id/approve   (owner act)
//	POST     /api/distribution/drafts/:id/reject
//	GET      /api/distribution/drafts/:id/metrics
//	GET      /api/distribution/calibration
//
// The proxy authenticates the owner, names the publisher from the credential,
// and mints the single-use owneract.ActDistributionPublish receipt for
// approval; corpusd verifies the receipt before any approval or post.

const (
	distributionPublicPath = "/api/distribution"
	distributionMaxJSON    = 256 << 10
	distributionMaxTake    = 700 << 10
	distributionTakeAudio  = 1 << 20
)

func isDistributionPath(path string) bool {
	return path == distributionPublicPath || strings.HasPrefix(path, distributionPublicPath+"/")
}

func appendOwnerQuery(path, ownerID string) string {
	if strings.Contains(path, "?") {
		return path + "&owner_id=" + url.QueryEscape(ownerID)
	}
	return path + "?owner_id=" + url.QueryEscape(ownerID)
}

func (h *Handler) distributionForward(w http.ResponseWriter, r *http.Request, method, internalPath string, headers map[string]string, body []byte) (int, []byte, error) {
	contentType := ""
	if body != nil {
		contentType = "application/json"
	}
	status, resp, err := h.corpusdCallHeaders(r.Context(), method, internalPath, contentType, headers, body)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "distribution service unavailable"})
		return 0, nil, err
	}
	return status, resp, nil
}

func (h *Handler) HandleDistributionAPI(w http.ResponseWriter, r *http.Request) {
	authResult, err := h.authenticate(r)
	if err != nil || authResult == nil || strings.TrimSpace(authResult.UserID) == "" {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if !h.authorizeAPIKeyScope(w, r, authResult) {
		return
	}
	ownerID := strings.TrimSpace(authResult.UserID)
	path := r.URL.Path
	switch {
	case path == "/api/distribution/takes" && r.Method == http.MethodGet:
		h.distributionTakesList(w, r, ownerID)
	case path == "/api/distribution/takes" && r.Method == http.MethodPost:
		h.distributionTakeCreate(w, r, authResult)
	case strings.HasPrefix(path, "/api/distribution/takes/"):
		h.distributionTakeAction(w, r, ownerID)
	case path == "/api/distribution/drafts" && r.Method == http.MethodGet:
		h.distributionDraftsList(w, r, ownerID)
	case path == "/api/distribution/drafts" && r.Method == http.MethodPost:
		h.distributionDraftCreate(w, r, ownerID)
	case strings.HasPrefix(path, "/api/distribution/drafts/"):
		h.distributionDraftAction(w, r, authResult)
	case path == "/api/distribution/calibration" && r.Method == http.MethodGet:
		status, resp, err := h.distributionForward(w, r, http.MethodGet, appendOwnerQuery(platform.DistributionPath+"/calibration", ownerID), nil, nil)
		if err == nil {
			relayJSON(w, status, resp)
		}
	default:
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
	}
}

func (h *Handler) distributionTakesList(w http.ResponseWriter, r *http.Request, ownerID string) {
	internal := appendOwnerQuery(platform.DistributionPath+"/takes", ownerID)
	if limit := strings.TrimSpace(r.URL.Query().Get("limit")); limit != "" {
		internal += "&limit=" + url.QueryEscape(limit)
	}
	status, resp, err := h.distributionForward(w, r, http.MethodGet, internal, nil, nil)
	if err == nil {
		relayJSON(w, status, resp)
	}
}

type distributionTakeProxyInput struct {
	TakeRecordID    string                       `json:"take_record_id,omitempty"`
	SourceTakeID    *string                      `json:"source_take_id,omitempty"`
	PublisherHandle *string                      `json:"publisher_handle,omitempty"`
	RecordedAt      string                       `json:"recorded_at,omitempty"`
	DurationSeconds float64                      `json:"duration_seconds,omitempty"`
	AudioURL        string                       `json:"audio_url,omitempty"`
	MimeType        string                       `json:"mime_type,omitempty"`
	SHA256          string                       `json:"sha256,omitempty"`
	Transcript      string                       `json:"transcript,omitempty"`
	Title           string                       `json:"title,omitempty"`
	RespondsTo      *distribution.TakeRespondsTo `json:"responds_to,omitempty"`
	Rights          distribution.TakeRights      `json:"rights,omitempty"`
	State           string                       `json:"state,omitempty"`
	Image           *distribution.ImageFields    `json:"image,omitempty"`
	AudioBase64     string                       `json:"audio_base64,omitempty"`
}

func (h *Handler) distributionTakeCreate(w http.ResponseWriter, r *http.Request, authResult *AuthResult) {
	ownerID := strings.TrimSpace(authResult.UserID)
	handle := types.TakePublisherHandle(ownerID)
	var in distributionTakeProxyInput
	contentType := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(contentType, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, distributionMaxTake)
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "a take is multipart: audio, transcript, duration_seconds, sha256, title and optional responds_to"})
			return
		}
		defer func() { _ = r.MultipartForm.RemoveAll() }()
		if sourceTake := strings.TrimSpace(r.FormValue("source_take_id")); sourceTake != "" {
			in.SourceTakeID = &sourceTake
		} else {
			file, _, err := r.FormFile("audio")
			if err != nil {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "audio or source_take_id is required"})
				return
			}
			defer func() { _ = file.Close() }()
			audio, err := io.ReadAll(io.LimitReader(file, platform.TakeMaxBytes+1))
			if err != nil || len(audio) == 0 || len(audio) > platform.TakeMaxBytes {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "audio must be 1 to 524288 bytes"})
				return
			}
			duration, err := strconv.ParseFloat(strings.TrimSpace(r.FormValue("duration_seconds")), 64)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "duration_seconds is required"})
				return
			}
			sum := sha256.Sum256(audio)
			sha := hex.EncodeToString(sum[:])
			if claimed := strings.TrimSpace(r.FormValue("sha256")); claimed != "" && claimed != sha {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "the audio does not match its sha256"})
				return
			}
			in.DurationSeconds = duration
			in.SHA256 = sha
			in.AudioBase64 = base64.StdEncoding.EncodeToString(audio)
			in.Transcript = r.FormValue("transcript")
			in.Title = r.FormValue("title")
			in.MimeType = "audio/mp4"
			in.RecordedAt = time.Now().UTC().Format(time.RFC3339)
			in.Rights = distribution.TakeRights{Basis: "owner-recorded", Attribution: "Owner recording"}
		}
		if raw := strings.TrimSpace(r.FormValue("responds_to")); raw != "" {
			var resp distribution.TakeRespondsTo
			dec := json.NewDecoder(strings.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&resp); err != nil {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "responds_to is {route, title}"})
				return
			}
			in.RespondsTo = &resp
		}
		if raw := strings.TrimSpace(r.FormValue("title")); raw != "" {
			in.Title = raw
		}
		if raw := strings.TrimSpace(r.FormValue("transcript")); raw != "" {
			in.Transcript = raw
		}
	} else {
		raw, err := io.ReadAll(io.LimitReader(r.Body, distributionMaxJSON+1))
		if err != nil || len(raw) > distributionMaxJSON {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid distribution take request"})
			return
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid distribution take request"})
			return
		}
	}
	in.PublisherHandle = &handle
	body, err := json.Marshal(in)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid distribution take request"})
		return
	}
	internal := appendOwnerQuery(platform.DistributionPath+"/takes", ownerID)
	status, resp, err := h.distributionForward(w, r, http.MethodPost, internal, nil, body)
	if err == nil {
		relayJSON(w, status, resp)
	}
}

func (h *Handler) distributionTakeAction(w http.ResponseWriter, r *http.Request, ownerID string) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/distribution/takes/")
	id, sub, _ := strings.Cut(rest, "/")
	if !distribution.ValidTakeRecordID(id) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
		return
	}
	switch {
	case sub == "" && r.Method == http.MethodGet:
		internal := appendOwnerQuery(platform.DistributionPath+"/takes/"+id, ownerID)
		status, resp, err := h.distributionForward(w, r, http.MethodGet, internal, nil, nil)
		if err == nil {
			relayJSON(w, status, resp)
		}
	case sub == "audio" && r.Method == http.MethodGet:
		internal := appendOwnerQuery(platform.DistributionPath+"/takes/audio", ownerID) + "&take_record_id=" + url.QueryEscape(id)
		status, ctype, raw, err := h.corpusdFetch(r.Context(), internal, distributionTakeAudio)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "distribution service unavailable"})
			return
		}
		if status != http.StatusOK {
			relayJSON(w, status, raw)
			return
		}
		if !strings.HasPrefix(ctype, "audio/mp4") {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "distribution service answered something that is not audio"})
			return
		}
		w.Header().Set("Content-Type", "audio/mp4")
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
	}
}

func (h *Handler) distributionDraftsList(w http.ResponseWriter, r *http.Request, ownerID string) {
	internal := appendOwnerQuery(platform.DistributionPath+"/drafts", ownerID)
	q := r.URL.Query()
	if state := strings.TrimSpace(q.Get("state")); state != "" {
		internal += "&state=" + url.QueryEscape(state)
	}
	if limit := strings.TrimSpace(q.Get("limit")); limit != "" {
		internal += "&limit=" + url.QueryEscape(limit)
	}
	status, resp, err := h.distributionForward(w, r, http.MethodGet, internal, nil, nil)
	if err == nil {
		relayJSON(w, status, resp)
	}
}

func (h *Handler) distributionDraftCreate(w http.ResponseWriter, r *http.Request, ownerID string) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, distributionMaxJSON+1))
	if err != nil || len(raw) > distributionMaxJSON {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid distribution draft request"})
		return
	}
	if !json.Valid(raw) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid distribution draft request"})
		return
	}
	internal := appendOwnerQuery(platform.DistributionPath+"/drafts", ownerID)
	status, resp, err := h.distributionForward(w, r, http.MethodPost, internal, nil, raw)
	if err == nil {
		relayJSON(w, status, resp)
	}
}

func (h *Handler) distributionDraftAction(w http.ResponseWriter, r *http.Request, authResult *AuthResult) {
	ownerID := strings.TrimSpace(authResult.UserID)
	rest := strings.TrimPrefix(r.URL.Path, "/api/distribution/drafts/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || !distribution.ValidDraftID(parts[0]) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
		return
	}
	draftID := parts[0]
	if len(parts) == 1 {
		internal := appendOwnerQuery(platform.DistributionPath+"/drafts/"+draftID, ownerID)
		switch r.Method {
		case http.MethodGet:
			status, resp, err := h.distributionForward(w, r, http.MethodGet, internal, nil, nil)
			if err == nil {
				relayJSON(w, status, resp)
			}
		case http.MethodPut:
			raw, err := io.ReadAll(io.LimitReader(r.Body, distributionMaxJSON+1))
			if err != nil || len(raw) > distributionMaxJSON || !json.Valid(raw) {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid distribution draft edit"})
				return
			}
			status, resp, err := h.distributionForward(w, r, http.MethodPut, internal, nil, raw)
			if err == nil {
				relayJSON(w, status, resp)
			}
		default:
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		}
		return
	}
	if len(parts) != 2 {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
		return
	}
	action := parts[1]
	internal := appendOwnerQuery(platform.DistributionPath+"/drafts/"+draftID+"/"+action, ownerID)
	switch action {
	case "submit":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		status, resp, err := h.distributionForward(w, r, http.MethodPost, internal, nil, nil)
		if err == nil {
			relayJSON(w, status, resp)
		}
	case "reject":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 16<<10))
		if err != nil || !json.Valid(raw) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid reject request"})
			return
		}
		status, resp, err := h.distributionForward(w, r, http.MethodPost, internal, nil, raw)
		if err == nil {
			relayJSON(w, status, resp)
		}
	case "metrics":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		status, resp, err := h.distributionForward(w, r, http.MethodGet, internal, nil, nil)
		if err == nil {
			relayJSON(w, status, resp)
		}
	case "approve":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		h.distributionApprove(w, r, authResult, draftID)
	default:
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
	}
}

type distributionApproveBody struct {
	VersionHash string   `json:"version_hash"`
	Platforms   []string `json:"platforms,omitempty"`
	ScheduleAt  string   `json:"schedule_at,omitempty"`
}

func (h *Handler) distributionApprove(w http.ResponseWriter, r *http.Request, authResult *AuthResult, draftID string) {
	w.Header().Set("Cache-Control", "no-store")
	if !authorizeOwnerAct(w, authResult, owneract.ActDistributionPublish) {
		return
	}
	if h.ownerActSigner == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "owner-act signer unavailable"})
		return
	}
	var body distributionApproveBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid approve request"})
		return
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid approve request"})
		return
	}
	body.VersionHash = strings.TrimSpace(body.VersionHash)
	if !distribution.ValidSHA256(body.VersionHash) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "version_hash is required"})
		return
	}
	if body.ScheduleAt != "" {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(body.ScheduleAt))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "schedule_at must be RFC3339"})
			return
		}
		body.ScheduleAt = t.UTC().Format(time.RFC3339)
	}
	ownerID := strings.TrimSpace(authResult.UserID)
	draftStatus, rawDraft, err := h.corpusdCallHeaders(r.Context(), http.MethodGet,
		appendOwnerQuery(platform.DistributionPath+"/drafts/"+draftID, ownerID), "", nil, nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "distribution service unavailable"})
		return
	}
	if draftStatus != http.StatusOK {
		relayJSON(w, draftStatus, rawDraft)
		return
	}
	var draft distribution.DistributionDraft
	if err := json.Unmarshal(rawDraft, &draft); err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "distribution service returned an invalid draft"})
		return
	}
	if strings.TrimSpace(draft.OwnerID) != ownerID {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "draft belongs to another owner"})
		return
	}
	if draft.VersionHash != body.VersionHash {
		writeJSON(w, http.StatusConflict, errorResponse{Error: "version_hash is stale"})
		return
	}
	platforms, err := distribution.ResolveApprovalPlatforms(draft, body.Platforms)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	method, credRef := ownerActAuthMethod(authResult)
	receipt, err := h.ownerActSigner.Mint(owneract.Act{
		Kind: owneract.ActDistributionPublish, OwnerUserID: ownerID, AuthMethod: method, CredentialRef: credRef,
		ComputerID: owneract.PlatformComputerID,
		Subject:    owneract.DistributionPublishSubject(draftID, body.VersionHash, platforms),
	}, h.ownerActClock())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to mint distribution publish owner act"})
		return
	}
	encoded, err := owneract.Encode(receipt)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to encode distribution publish owner act"})
		return
	}
	forward, err := json.Marshal(distributionApproveBody{VersionHash: body.VersionHash, Platforms: platforms, ScheduleAt: body.ScheduleAt})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to build approve request"})
		return
	}
	internal := appendOwnerQuery(platform.DistributionPath+"/drafts/"+draftID+"/approve", ownerID)
	status, resp, err := h.distributionForward(w, r, http.MethodPost, internal, map[string]string{owneract.Header: encoded}, forward)
	if err == nil {
		relayJSON(w, status, resp)
	}
}

// HandlePlatformDistributionCard serves GET /api/platform/distribution/cards/<digest>.png
// publicly with immutable caching after the proxy re-verifies the digest.
func (h *Handler) HandlePlatformDistributionCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	digest := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, platform.PublicDistributionCardsPrefix), ".png")
	if !distribution.ValidSHA256(digest) || !strings.HasSuffix(r.URL.Path, ".png") {
		http.NotFound(w, r)
		return
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, platform.DistributionPath+"/cards/"+digest+".png")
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
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20+1))
	if err != nil || len(data) > 8<<20 {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != digest || resp.Header.Get("Content-Type") != "image/png" {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("ETag", `"`+digest+`"`)
	http.ServeContent(w, r, digest+".png", time.Time{}, bytes.NewReader(data))
}
