package platform

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

type computerEventPinRequest struct {
	ComputerID          string `json:"computer_id"`
	Payload             string `json:"payload_base64"`
	MediaType           string `json:"media_type"`
	PrivacyClass        string `json:"privacy_class"`
	PinNamespace        string `json:"pin_namespace"`
	RequestCommitment   string `json:"request_commitment"`
	PinIntentCommitment string `json:"pin_intent_commitment"`
}

type computerEventPinResponse struct {
	ArtifactDigest string                `json:"artifact_digest"`
	Receipt        computerevent.Receipt `json:"receipt"`
}

type computerCredentialIssueRequest struct {
	ComputerID     string `json:"computer_id"`
	RealizationID  string `json:"realization_id"`
	IdempotencyKey string `json:"idempotency_key"`
}

type computerCredentialIssueResponse struct {
	Envelope ComputerCredentialEnvelope `json:"envelope"`
	Receipt  computerevent.Receipt      `json:"lifecycle_receipt"`
}

func (h *Handler) HandleComputerCredentialIssue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	// Issuance also needs the issuer credential, which only vmctl holds: the
	// shared internal credential alone must not mint an envelope for any
	// computer (it leads to that computer's data key through exchange and
	// realization delivery).
	if !trustedInternalCaller(r) || placement.Relayed(r) || !hostauth.AuthorizeIssuer(r) || h == nil || h.service == nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: "credential issuance refused"})
		return
	}
	var request computerCredentialIssueRequest
	decoder := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid credential issuance request"})
		return
	}
	request.ComputerID = strings.TrimSpace(request.ComputerID)
	request.RealizationID = strings.TrimSpace(request.RealizationID)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	// The epoch and the site the issuer (home's vmctl, the placements' single
	// writer) admitted. The credential is bound to them and to nothing home
	// reads at mint time; home refuses a mismatch and mints nothing.
	admission, admissionErr := placement.AdmissionFromRequest(r)
	if admissionErr != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid credential issuance request"})
		return
	}
	envelope, receipt, err := h.service.IssueComputerCredentialEnvelope(r.Context(), request.ComputerID, request.RealizationID, request.IdempotencyKey, 10*time.Minute, admission)
	if err != nil {
		if isDatabaseError(err) {
			err = placement.Unavailable(err) // retriable: vmctl retries a 503, never a final refusal
		}
		if writeFenceRefusal(w, err) {
			return
		}
		writeJSON(w, http.StatusConflict, apiError{Error: "credential issuance refused"})
		return
	}
	writeJSON(w, http.StatusCreated, computerCredentialIssueResponse{Envelope: envelope, Receipt: receipt})
}

func (h *Handler) HandleComputerCredentialRenew(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	var request struct {
		ComputerID string `json:"computer_id"`
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid credential renewal request"})
		return
	}
	request.ComputerID = strings.TrimSpace(request.ComputerID)
	if h == nil || h.eventAuth == nil || h.service == nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: "credential renewal refused"})
		return
	}
	// A renewed token inherits the placement epoch of the token that asked,
	// so a writer the placement has moved past cannot renew into the new epoch.
	// An authorizer that cannot say which epoch it verified is refused: there
	// is no unfenced default for a guest's token.
	authorizer, ok := h.eventAuth.(EpochCapabilityAuthorizer)
	if !ok {
		writeJSON(w, http.StatusForbidden, apiError{Error: "credential renewal refused"})
		return
	}
	epoch, authErr := authorizer.AuthorizeRenewalEpoch(r, request.ComputerID)
	if authErr != nil {
		if writeFenceRefusal(w, authErr) {
			return
		}
		writeJSON(w, http.StatusForbidden, apiError{Error: "credential renewal refused"})
		return
	}
	result, err := h.service.RenewComputerCapabilityAt(guestident.RequestContext(r), request.ComputerID, epoch)
	if err != nil {
		if writeFenceRefusal(w, err) {
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "credential renewal unavailable"})
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (h *Handler) HandleComputerCredentialExchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "credential exchange unavailable"})
		return
	}
	encoded, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil || len(encoded) == 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid credential envelope"})
		return
	}
	result, err := h.service.exchangeComputerCredentialEnvelope(guestident.RequestContext(r), encoded)
	if err != nil {
		if writeFenceRefusal(w, err) {
			return
		}
		writeJSON(w, http.StatusForbidden, apiError{Error: "credential envelope refused"})
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (h *Handler) HandleComputerCredentialConsume(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	var request CredentialConsumptionRequest
	decoder := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || h == nil || h.eventAuth == nil || h.service == nil ||
		h.eventAuth.Authorize(r, strings.TrimSpace(request.ComputerID), "event:read") != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: "credential consumption refused"})
		return
	}
	request.ComputerID = strings.TrimSpace(request.ComputerID)
	request.Nonce = strings.TrimSpace(request.Nonce)
	request.RequestCommitment = strings.TrimSpace(request.RequestCommitment)
	result, err := h.service.ConsumeComputerCredentialEnvelope(r.Context(), request)
	if err != nil {
		writeJSON(w, http.StatusConflict, apiError{Error: "credential consumption refused"})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) HandleComputerLifecycleControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) || strings.TrimSpace(r.Header.Get("X-Authenticated-User")) == "" || h == nil || h.service == nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: "lifecycle control receipt refused"})
		return
	}
	var request LifecycleControlRequest
	decoder := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid lifecycle control result"})
		return
	}
	switch request.Phase {
	case "prepare":
		result, err := h.service.PrepareLifecycleControl(r.Context(), request)
		if err != nil {
			writeJSON(w, http.StatusConflict, apiError{Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, result)
	case "complete":
		receipt, err := h.service.RecordLifecycleControl(r.Context(), request)
		if err != nil {
			writeJSON(w, http.StatusConflict, apiError{Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusCreated, LifecycleControlResult{Status: "completed", Action: request.Action, Receipt: &receipt})
	default:
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid lifecycle control phase"})
	}
}

func (h *Handler) HandleComputerEventHead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	computerID := strings.TrimSpace(r.URL.Query().Get("computer_id"))
	if !h.authorizeComputerEvent(w, r, computerID, "event:read") {
		return
	}
	head, err := h.eventCAS.Head(r.Context(), computerID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "event head unavailable"})
		return
	}
	if head == nil {
		writeJSON(w, http.StatusNotFound, apiError{Error: "computer event head not initialized"})
		return
	}
	writeJSON(w, http.StatusOK, head)
}

func (h *Handler) HandleComputerEventPin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	var request computerEventPinRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	request.ComputerID = strings.TrimSpace(request.ComputerID)
	if !h.authorizeComputerEvent(w, r, request.ComputerID, "event:pin") {
		return
	}
	payload, err := base64.RawStdEncoding.DecodeString(request.Payload)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid payload encoding"})
		return
	}
	var pin computerevent.PinResult
	switch request.PinNamespace {
	case "computer-event":
		pin, err = h.eventArtifacts.PinEvent(r.Context(), request.ComputerID, payload, request.RequestCommitment)
	case "computer-event-payload":
		pin, err = h.eventArtifacts.pinPayload(r.Context(), request.ComputerID, payload, request.MediaType, request.PrivacyClass, request.PinIntentCommitment)
	default:
		err = errors.New("unsupported pin namespace")
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, computerEventPinResponse{ArtifactDigest: pin.ArtifactDigest, Receipt: pin.Receipt})
}

func (h *Handler) HandleComputerEventAppend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	request, err := computerevent.DecodeAdmissionCASRequest(r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	epoch, ok := h.authorizeComputerEventEpoch(w, r, request.Event.ComputerID, "event:append")
	if !ok {
		return
	}
	receipt, err := h.eventCAS.CompareAndSwapAtEpoch(guestident.RequestContext(r), request, epoch)
	if err != nil {
		if writeFenceRefusal(w, err) {
			return
		}
		status, message := computerEventAppendError(err)
		if status == http.StatusServiceUnavailable {
			w.Header().Set("Retry-After", "1")
		}
		writeJSON(w, status, apiError{Error: message})
		return
	}
	writeJSON(w, http.StatusCreated, receipt)
}

// computerEventAppendError maps an append failure to its status. A conflict
// the host's retries did not clear is a retryable 503 with no database text;
// a refusal stays a 400.
func computerEventAppendError(err error) (int, string) {
	switch {
	case errors.Is(err, ErrComputerEventCASConflict):
		return http.StatusConflict, err.Error()
	case errors.Is(err, ErrEffectAdmissionRefused):
		return http.StatusForbidden, err.Error()
	case dbx.IsRetryable(err):
		return http.StatusServiceUnavailable, "computer event append conflicted with a concurrent write; retry"
	}
	return http.StatusBadRequest, err.Error()
}

func (h *Handler) HandleComputerEventPayload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	computerID := strings.TrimSpace(r.URL.Query().Get("computer_id"))
	artifactDigest := strings.TrimSpace(r.URL.Query().Get("artifact_digest"))
	if !h.authorizeComputerEvent(w, r, computerID, "event:read") {
		return
	}
	payload, err := h.eventArtifacts.FetchPayload(computerID, artifactDigest)
	if err != nil {
		writeJSON(w, http.StatusNotFound, apiError{Error: "computer event payload unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"payload_base64": base64.RawStdEncoding.EncodeToString(payload),
	})
}

func (h *Handler) HandleComputerEventReplay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	computerID := strings.TrimSpace(r.URL.Query().Get("computer_id"))
	if !h.authorizeComputerEvent(w, r, computerID, "event:read") {
		return
	}
	var after uint64
	if raw := strings.TrimSpace(r.URL.Query().Get("after_sequence")); raw != "" {
		value, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "after_sequence must be an unsigned integer"})
			return
		}
		after = value
	}
	pageSize := computerevent.EventReplayPageSize
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 || value > computerevent.EventReplayMaxPageSize {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "limit must be a positive integer within the replay page maximum"})
			return
		}
		pageSize = value
	}
	records, err := h.eventArtifacts.EventsPage(r.Context(), computerID, after, pageSize)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "computer event replay unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, records)
}

func (h *Handler) authorizeComputerEvent(w http.ResponseWriter, r *http.Request, computerID, scope string) bool {
	_, ok := h.authorizeComputerEventEpoch(w, r, computerID, scope)
	return ok
}

// authorizeComputerEventEpoch is authorizeComputerEvent that also returns the
// placement epoch the caller's token was issued under (unfencedEpoch for a
// host-internal read). A stale epoch is answered here with its typed 403.
func (h *Handler) authorizeComputerEventEpoch(w http.ResponseWriter, r *http.Request, computerID, scope string) (int64, bool) {
	if h == nil || h.eventCAS == nil || h.eventArtifacts == nil || h.eventAuth == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "computer event service disabled"})
		return unfencedEpoch, false
	}
	if computerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "computer_id is required"})
		return unfencedEpoch, false
	}
	// Host-orchestrated recover_current: allow internal caller with owner attestation
	// to read the canonical head without a per-computer capability, so that
	// vmctl/proxy can derive expected_head without a guest. The caller is still
	// authenticated as internal (X-Internal-Caller) and asserts the owner via
	// X-Authenticated-User; cross-tenant is prevented by the subsequent
	// ownership/route check in vmctl which re-derives owner from the registry.
	// Only event:read is allowlisted; append/pin still require capabilities.
	if scope == "event:read" && trustedInternalCaller(r) && strings.TrimSpace(r.Header.Get("X-Authenticated-User")) != "" {
		return unfencedEpoch, true
	}
	authorizer, ok := h.eventAuth.(EpochCapabilityAuthorizer)
	if !ok {
		writeJSON(w, http.StatusForbidden, apiError{Error: "computer event capability refused"})
		return unfencedEpoch, false
	}
	epoch, err := authorizer.AuthorizeEpoch(r, computerID, scope)
	if err != nil {
		if writeFenceRefusal(w, err) {
			return unfencedEpoch, false
		}
		writeJSON(w, http.StatusForbidden, apiError{Error: "computer event capability refused"})
		return unfencedEpoch, false
	}
	return epoch, true
}
