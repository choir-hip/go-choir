package platform

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

const defaultComputerCapabilityTTL = 30 * time.Minute
const capabilityRenewalGrace = 15 * time.Minute

var capabilityDomain = []byte("choir-computer-capability-v1\x00")

type ComputerCapability struct {
	Version         int      `json:"version"`
	ComputerID      string   `json:"computer_id"`
	Scopes          []string `json:"scopes"`
	ExpiresAt       string   `json:"expires_at"`
	RevocationEpoch uint64   `json:"revocation_epoch"`
	Nonce           string   `json:"nonce"`
}

type SignedCapabilityVerifier struct {
	Store     *Store
	PublicKey ed25519.PublicKey
	Now       func() time.Time
	MaxTTL    time.Duration
}

func MintComputerCapability(capability ComputerCapability, privateKey ed25519.PrivateKey) (string, error) {
	if capability.Version != 1 || capability.ComputerID == "" || len(capability.Scopes) == 0 || capability.ExpiresAt == "" || capability.Nonce == "" || len(privateKey) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("computer capability: incomplete capability")
	}
	if !validCapabilityScopes(capability.Scopes) {
		return "", fmt.Errorf("computer capability: invalid scope set")
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, capability.ExpiresAt)
	if err != nil || expiresAt.Location() != time.UTC || expiresAt.Format(time.RFC3339Nano) != capability.ExpiresAt {
		return "", fmt.Errorf("computer capability: expiry must be canonical UTC RFC3339")
	}
	payload, err := computerevent.CanonicalJSON(capability)
	if err != nil {
		return "", err
	}
	signature := ed25519.Sign(privateKey, computerCapabilityPreimage(payload))
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func (v SignedCapabilityVerifier) Authorize(r *http.Request, computerID, requiredScope string) error {
	_, err := v.authorize(r, computerID, requiredScope, 0)
	return err
}

func (v SignedCapabilityVerifier) AuthorizeRenewal(r *http.Request, computerID string) error {
	_, err := v.authorize(r, computerID, "event:append", capabilityRenewalGrace)
	return err
}

// AuthorizeEpoch is Authorize that also returns the placement epoch the
// token was issued under (placement_fence.go). A token whose epoch is below
// the computer's placement is refused with a *placement.StaleEpochError.
func (v SignedCapabilityVerifier) AuthorizeEpoch(r *http.Request, computerID, requiredScope string) (int64, error) {
	return v.authorize(r, computerID, requiredScope, 0)
}

// AuthorizeRenewalEpoch is AuthorizeRenewal that also returns the token's
// placement epoch; a renewed token inherits it and never a newer one.
func (v SignedCapabilityVerifier) AuthorizeRenewalEpoch(r *http.Request, computerID string) (int64, error) {
	return v.authorize(r, computerID, "event:append", capabilityRenewalGrace)
}

func (v SignedCapabilityVerifier) authorize(r *http.Request, computerID, requiredScope string, expiryGrace time.Duration) (int64, error) {
	if v.Store == nil || len(v.PublicKey) != ed25519.PublicKeySize {
		return 0, fmt.Errorf("computer capability: verifier unavailable")
	}
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(header, "Bearer ") {
		return 0, fmt.Errorf("computer capability: bearer required")
	}
	parts := strings.Split(strings.TrimPrefix(header, "Bearer "), ".")
	if len(parts) != 2 {
		return 0, fmt.Errorf("computer capability: malformed token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return 0, fmt.Errorf("computer capability: malformed payload")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(signature) != ed25519.SignatureSize {
		return 0, fmt.Errorf("computer capability: malformed signature")
	}
	if !ed25519.Verify(v.PublicKey, computerCapabilityPreimage(payload), signature) {
		return 0, fmt.Errorf("computer capability: invalid signature")
	}
	var capability ComputerCapability
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&capability); err != nil {
		return 0, fmt.Errorf("computer capability: invalid payload")
	}
	canonical, err := computerevent.CanonicalJSON(capability)
	if err != nil || !bytes.Equal(canonical, payload) {
		return 0, fmt.Errorf("computer capability: non-canonical payload")
	}
	if capability.Version != 1 || capability.ComputerID != computerID {
		return 0, fmt.Errorf("computer capability: computer scope mismatch")
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, capability.ExpiresAt)
	if err != nil {
		return 0, fmt.Errorf("computer capability: invalid expiry")
	}
	if expiresAt.Location() != time.UTC || expiresAt.Format(time.RFC3339Nano) != capability.ExpiresAt {
		return 0, fmt.Errorf("computer capability: expiry must be canonical UTC RFC3339")
	}
	now := time.Now().UTC()
	if v.Now != nil {
		now = v.Now().UTC()
	}
	if expiryGrace < 0 {
		expiryGrace = 0
	}
	if !now.Before(expiresAt.Add(expiryGrace)) {
		return 0, fmt.Errorf("computer capability: expired")
	}
	maxTTL := v.MaxTTL
	if maxTTL <= 0 {
		maxTTL = defaultComputerCapabilityTTL
	}
	if expiresAt.After(now) && expiresAt.Sub(now) > maxTTL {
		return 0, fmt.Errorf("computer capability: expiry exceeds maximum lifetime")
	}
	if !validCapabilityScopes(capability.Scopes) {
		return 0, fmt.Errorf("computer capability: invalid scope set")
	}
	if !containsCapabilityScope(capability.Scopes, requiredScope) {
		return 0, fmt.Errorf("computer capability: scope refused")
	}
	head, err := readComputerEventHead(guestident.RequestContext(r), v.Store.db, computerID, false)
	if err != nil {
		return 0, placement.Unavailable(err)
	}
	if head != nil && head.CredentialRevocationEpoch != capability.RevocationEpoch {
		return 0, fmt.Errorf("computer capability: revoked")
	}
	if head == nil && capability.RevocationEpoch != 0 {
		return 0, fmt.Errorf("computer capability: invalid pre-genesis epoch")
	}
	// The epoch fence: the token's placement epoch against the placement's.
	epoch, err := boundPlacementEpoch(guestident.RequestContext(r), v.Store.db, computerID, capability.Nonce)
	if err != nil {
		return 0, err
	}
	if _, _, err := fencePlacement(guestident.RequestContext(r), v.Store.db, computerID, epoch, false); err != nil {
		return 0, err
	}
	return epoch, nil
}

func computerCapabilityPreimage(payload []byte) []byte {
	preimage := make([]byte, 0, len(capabilityDomain)+len(payload))
	preimage = append(preimage, capabilityDomain...)
	return append(preimage, payload...)
}

func validCapabilityScopes(scopes []string) bool {
	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		switch scope {
		case "event:read", "event:pin", "event:append":
		default:
			return false
		}
		if _, exists := seen[scope]; exists {
			return false
		}
		seen[scope] = struct{}{}
	}
	return len(scopes) > 0
}

func containsCapabilityScope(scopes []string, required string) bool {
	for _, scope := range scopes {
		if scope == required {
			return true
		}
	}
	return false
}
