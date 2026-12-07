package platform

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/keyescrow"
	"golang.org/x/crypto/curve25519"
)

type keyEscrowRuntime struct {
	privateKey keyescrow.PrivateKey
	publicKey  keyescrow.PublicKey
	operators  map[string][sha256.Size]byte
	gateOpen   bool
}

type keyEscrowPutRequest struct {
	ComputerID string `json:"computer_id"`
	Protector  string `json:"protector"`
	WrappedKey string `json:"wrapped_key"`
	KeyDigest  string `json:"key_digest"`
}

type keyUnwrapRequestInput struct {
	ComputerID     string `json:"computer_id"`
	RequestedBy    string `json:"requested_by"`
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

type keyUnwrapApprovalInput struct {
	Approver string `json:"approver"`
}

func (h *Handler) ConfigureKeyEscrow(privateKey keyescrow.PrivateKey, operatorsRaw string) error {
	if h == nil || h.service == nil || h.service.store == nil {
		return fmt.Errorf("corpusd handler: key escrow store is required")
	}
	publicBytes, err := curve25519.X25519(privateKey[:], curve25519.Basepoint)
	if err != nil {
		return fmt.Errorf("corpusd handler: derive key escrow public key: %w", err)
	}
	var publicKey keyescrow.PublicKey
	copy(publicKey[:], publicBytes)
	operators, gateOpen := parseKeyEscrowOperators(operatorsRaw)
	h.keyEscrow = &keyEscrowRuntime{privateKey: privateKey, publicKey: publicKey, operators: operators, gateOpen: gateOpen}
	return nil
}

func (h *Handler) HandleKeyEscrowPublicKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	// The escrow public key is not secret; guests present any valid computer
	// capability (read scope) and internal callers use X-Internal-Caller.
	if !internalKeyEscrowCaller(r) {
		computerID := strings.TrimSpace(r.URL.Query().Get("computer_id"))
		if computerID == "" {
			writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
			return
		}
		if err := h.authorizeKeyEscrowGuest(r, computerID, "event:read"); err != nil {
			refuseKeyEscrowGuest(w, err, "internal caller required")
			return
		}
	}
	if h == nil || h.keyEscrow == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "key escrow unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"public_key": base64.RawStdEncoding.EncodeToString(h.keyEscrow.publicKey[:])})
}

func (h *Handler) HandleKeyEscrow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if h == nil || h.service == nil || h.service.store == nil || h.keyEscrow == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "key escrow unavailable"})
		return
	}
	var input keyEscrowPutRequest
	ok, refused := decodeKeyEscrowJSONCapped(w, r, &input, maxKeyEscrowBody)
	if refused {
		return
	}
	if !ok {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid escrow record"})
		return
	}
	// Guest-facing: the computer authorizes with its signed capability
	// (write scope); host-internal callers use X-Internal-Caller.
	if !internalKeyEscrowCaller(r) {
		if err := h.authorizeKeyEscrowGuest(r, input.ComputerID, "event:append"); err != nil {
			refuseKeyEscrowGuest(w, err, "internal caller required")
			return
		}
	}
	if input.Protector != keyescrow.ProtectorCustodian || strings.TrimSpace(input.ComputerID) == "" || strings.TrimSpace(input.KeyDigest) == "" || input.WrappedKey == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid escrow record"})
		return
	}
	record, err := keyescrow.ParseWrappedKey([]byte(input.WrappedKey))
	if err != nil || record.Protector != input.Protector || record.ComputerID != input.ComputerID || record.KeyDigest != input.KeyDigest {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid escrow record"})
		return
	}
	if err := h.service.store.UpsertKeyEscrow(r.Context(), input.ComputerID, input.Protector, []byte(input.WrappedKey), input.KeyDigest); errors.Is(err, ErrKeyEscrowDigestConflict) {
		log.Printf("key escrow: refused replacing escrowed key for %s with digest %s", input.ComputerID, input.KeyDigest)
		writeJSON(w, http.StatusConflict, apiError{Error: "escrow holds a different key"})
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to store escrow record"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "escrowed"})
}

func (h *Handler) HandleKeyEscrowStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if h == nil || h.service == nil || h.service.store == nil || h.keyEscrow == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "key escrow unavailable"})
		return
	}
	computerID := strings.TrimSpace(r.URL.Query().Get("computer_id"))
	if computerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "computer_id is required"})
		return
	}
	// Guest-facing: the computer reads its own escrow status with its signed
	// capability (read scope); host-internal callers use X-Internal-Caller.
	if !internalKeyEscrowCaller(r) {
		if err := h.authorizeKeyEscrowGuest(r, computerID, "event:read"); err != nil {
			refuseKeyEscrowGuest(w, err, "internal caller required")
			return
		}
	}
	statuses, err := h.service.store.ListKeyEscrowStatus(r.Context(), computerID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list escrow status"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"escrows": statuses})
}

func (h *Handler) HandleKeyUnwrapRequests(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !h.authorizeKeyEscrowOperator(w, r) {
		return
	}
	var input keyUnwrapRequestInput
	if !decodeKeyEscrowJSON(r, &input) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	request, err := h.service.store.CreateKeyUnwrapRequest(r.Context(), input.ComputerID, r.Header.Get("X-Choir-Operator"), input.Reason, input.IdempotencyKey)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid unwrap request"})
		return
	}
	writeJSON(w, http.StatusCreated, request)
}

func (h *Handler) HandleKeyUnwrapRequestAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !h.authorizeKeyEscrowOperator(w, r) {
		return
	}
	requestID, action := keyUnwrapActionFromPath(r.URL.Path)
	if requestID == "" || (action != "approvals" && action != "reveal") {
		http.NotFound(w, r)
		return
	}
	if action == "approvals" {
		h.handleKeyUnwrapApproval(w, r, requestID)
		return
	}
	h.handleKeyUnwrapReveal(w, r, requestID)
}

func (h *Handler) handleKeyUnwrapApproval(w http.ResponseWriter, r *http.Request, requestID string) {
	var input keyUnwrapApprovalInput
	if !decodeKeyEscrowJSON(r, &input) || strings.TrimSpace(input.Approver) == "" || input.Approver != r.Header.Get("X-Choir-Operator") {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid approval"})
		return
	}
	request, err := h.service.store.ApproveKeyUnwrapRequest(r.Context(), requestID, input.Approver)
	if errors.Is(err, ErrSelfApproval) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "self approval is not allowed"})
		return
	}
	if errors.Is(err, ErrKeyUnwrapNotPending) || errors.Is(err, ErrDuplicateApproval) {
		writeJSON(w, http.StatusConflict, apiError{Error: "unwrap request cannot be approved"})
		return
	}
	if errors.Is(err, ErrKeyEscrowNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to approve unwrap request"})
		return
	}
	writeJSON(w, http.StatusOK, request)
}

func (h *Handler) handleKeyUnwrapReveal(w http.ResponseWriter, r *http.Request, requestID string) {
	request, approvers, err := h.service.store.GetKeyUnwrapRequest(r.Context(), requestID)
	if errors.Is(err, ErrKeyEscrowNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to get unwrap request"})
		return
	}
	if request.Status != "approved" || !twoIndependentApprovals(approvers, request.RequestedBy) {
		writeJSON(w, http.StatusConflict, apiError{Error: "unwrap request is not approved"})
		return
	}
	wrappedJSON, keyDigest, err := h.service.store.GetKeyEscrow(r.Context(), request.ComputerID, keyescrow.ProtectorCustodian)
	if errors.Is(err, ErrKeyEscrowNotFound) {
		writeJSON(w, http.StatusNotFound, apiError{Error: "escrow record not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to get escrow record"})
		return
	}
	record, err := keyescrow.ParseWrappedKey(wrappedJSON)
	if err != nil || record.KeyDigest != keyDigest {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "invalid escrow record"})
		return
	}
	// The reveal and its transparency entry commit together, before the key
	// is opened: a reveal is audited or it does not happen. A key that then
	// fails to open leaves an entry for a reveal that delivered nothing,
	// which over-reports and never hides one.
	err = h.service.store.RevealKeyUnwrap(r.Context(), requestID, func(revealedAt time.Time) ([]byte, error) {
		return json.Marshal(map[string]any{
			"type": "dek_reveal", "request_id": requestID, "computer_id": request.ComputerID,
			"key_digest": keyDigest, "approvals": approvers, "revealed_at": revealedAt.Format(time.RFC3339Nano),
		})
	})
	if errors.Is(err, ErrKeyUnwrapNotApproved) || errors.Is(err, ErrKeyEscrowNotFound) {
		writeJSON(w, http.StatusConflict, apiError{Error: "unwrap request is not approved"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to record escrow transparency"})
		return
	}
	dek, err := keyescrow.OpenDEK(h.keyEscrow.privateKey, record, request.ComputerID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to open escrow record"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"dek": base64.RawStdEncoding.EncodeToString(dek), "key_digest": keyDigest})
}

func (h *Handler) HandleKeyEscrowTransparencyHead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !internalKeyEscrowCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if h == nil || h.service == nil || h.service.store == nil || h.keyEscrow == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "key escrow unavailable"})
		return
	}
	seq, headHash, err := h.service.store.KeyEscrowTransparencyHead(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to get transparency head"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"seq": seq, "head_hash": headHash})
}

func (h *Handler) authorizeKeyEscrowOperator(w http.ResponseWriter, r *http.Request) bool {
	if h == nil || h.keyEscrow == nil || !h.keyEscrow.gateOpen {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "key escrow operator gate is closed"})
		return false
	}
	// Break-glass unwrap is a host-side operator act: corpusd listens on
	// every interface and guests reach it through their tap, so the operator
	// token alone must not be enough. Require a host transport and the host
	// credential, as every other internal route does
	// (docs/problems/auth-boundary-gaps-from-surface-audit-2026-10-14.md F5).
	if !trustedInternalTransport(r) || !hostauth.Authorize(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return false
	}
	name := r.Header.Get("X-Choir-Operator")
	expected, ok := h.keyEscrow.operators[name]
	provided := sha256.Sum256([]byte(r.Header.Get("X-Choir-Operator-Token")))
	if !ok || !hmac.Equal(expected[:], provided[:]) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "operator authorization required"})
		return false
	}
	return true
}

func parseKeyEscrowOperators(raw string) (map[string][sha256.Size]byte, bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}
	operators := make(map[string][sha256.Size]byte)
	for _, part := range strings.Split(raw, ",") {
		name, token, ok := strings.Cut(strings.TrimSpace(part), ":")
		name = strings.TrimSpace(name)
		if !ok || name == "" || token == "" {
			return nil, false
		}
		if _, duplicate := operators[name]; duplicate {
			return nil, false
		}
		operators[name] = sha256.Sum256([]byte(token))
	}
	return operators, len(operators) > 0
}

// authorizeKeyEscrowGuest authorizes a computer-identity request with its
// signed platform capability. Returns nil when the capability is valid for
// the named computer and carries the required scope.
func (h *Handler) authorizeKeyEscrowGuest(r *http.Request, computerID, requiredScope string) error {
	_, err := h.authorizeKeyEscrowGuestEpoch(r, computerID, requiredScope)
	return err
}

// authorizeKeyEscrowGuestEpoch is authorizeKeyEscrowGuest that also returns
// the placement epoch the capability was issued under (unfencedEpoch when the
// verifier does not say).
func (h *Handler) authorizeKeyEscrowGuestEpoch(r *http.Request, computerID, requiredScope string) (int64, error) {
	if h == nil || h.eventAuth == nil {
		return unfencedEpoch, fmt.Errorf("key escrow: capability verifier unavailable")
	}
	authorizer, ok := h.eventAuth.(EpochCapabilityAuthorizer)
	if !ok {
		return unfencedEpoch, fmt.Errorf("key escrow: the capability verifier does not report an epoch")
	}
	return authorizer.AuthorizeEpoch(r, computerID, requiredScope)
}

// refuseKeyEscrowGuest answers a failed guest authorization: the typed
// stale-epoch 403 when the writer's placement epoch is behind, else the
// handler's own 403.
func refuseKeyEscrowGuest(w http.ResponseWriter, err error, message string) {
	if writeFenceRefusal(w, err) {
		return
	}
	writeJSON(w, http.StatusForbidden, apiError{Error: message})
}

func internalKeyEscrowCaller(r *http.Request) bool {
	return trustedInternalCaller(r)
}

// maxKeyEscrowBody bounds what the escrow upload and the key delivery read
// before they authorize (the computer a capability is for is named in the
// body). The bound is the record's size, fixed by its sender: the escrow upload
// is one keyescrow.SealDEK wrap, and SealDEK refuses any DEK but 32 bytes
// (keyescrow/keyescrow.go:83-86), so the record is well under a KiB; the
// delivery request is a computer id, a commitment and a 32-byte recipient key.
const maxKeyEscrowBody = 64 << 10

// decodeKeyEscrowJSON reads a JSON body without a bound of its own (the
// operator's unwrap routes, unchanged; a relayed call is bounded by the door).
func decodeKeyEscrowJSON(r *http.Request, target any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil && decoder.Decode(&struct{}{}) == io.EOF
}

// decodeKeyEscrowJSONCapped is decodeKeyEscrowJSON bounded to n bytes. A body
// over n is refused with a typed 413 naming the cap (refused is true and the
// answer is written); any other failure is ok == false for the caller's 400.
func decodeKeyEscrowJSONCapped(w http.ResponseWriter, r *http.Request, target any, n int64) (ok, refused bool) {
	r.Body = http.MaxBytesReader(w, r.Body, n)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(target)
	if err == nil {
		err = decoder.Decode(&struct{}{})
		if err == io.EOF {
			return true, false
		}
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: fmt.Sprintf("request body is over %d bytes", n)})
		return false, true
	}
	return false, false
}

func keyUnwrapActionFromPath(path string) (requestID, action string) {
	const prefix = "/internal/computers/keys/unwrap-requests/"
	if !strings.HasPrefix(path, prefix) {
		return "", ""
	}
	parts := strings.Split(strings.TrimPrefix(path, prefix), "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
		return "", ""
	}
	return parts[0], parts[1]
}

func twoIndependentApprovals(approvers []string, requestedBy string) bool {
	seen := make(map[string]struct{}, len(approvers))
	for _, approver := range approvers {
		if approver == requestedBy {
			continue
		}
		seen[approver] = struct{}{}
	}
	return len(seen) >= 2
}
