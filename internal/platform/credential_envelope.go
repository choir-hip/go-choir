package platform

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"strconv"
)

var credentialEnvelopeDomain = []byte("choir-computer-credential-envelope-v1\x00")

const maximumCredentialEnvelopeTTL = 15 * time.Minute

// ErrCredentialEnvelopeLifetime: the envelope is expired or its lifetime is
// malformed. Its lifetime is fixed when it is signed, so the realization that
// holds it can never use it; the guest ends that boot instead of restarting
// into the same refusal (docs/problems/offline-maintenance-outlives-the-boot-
// credential-2026-10-24.md, item 2).
var ErrCredentialEnvelopeLifetime = errors.New("credential envelope: invalid bootstrap lifetime")

type ComputerCredentialEnvelope struct {
	Version                int    `json:"version"`
	ComputerID             string `json:"computer_id"`
	RealizationID          string `json:"realization_id"`
	Bearer                 string `json:"bearer"`
	IssuedAt               string `json:"issued_at"`
	ExpiresAt              string `json:"expires_at"`
	RevocationEpoch        uint64 `json:"revocation_epoch"`
	Nonce                  string `json:"nonce"`
	IssuanceIdempotencyKey string `json:"issuance_idempotency_key"`
	RequestCommitment      string `json:"request_commitment"`
	SigningKeyID           string `json:"signing_key_id"`
	SigningPublicKey       string `json:"signing_public_key"`
	Signature              string `json:"signature,omitempty"`
}

type CredentialExchangeResult struct {
	Capability               string                `json:"capability"`
	Receipt                  computerevent.Receipt `json:"lifecycle_receipt"`
	PostRevocationCapability string                `json:"post_revocation_capability,omitempty"`
	ExpiresAt                string                `json:"expires_at"`

	PendingLifecycleReceipts []computerevent.Receipt `json:"pending_lifecycle_receipts,omitempty"`
}

type CredentialConsumptionRequest struct {
	ComputerID        string `json:"computer_id"`
	Nonce             string `json:"nonce"`
	RequestCommitment string `json:"request_commitment"`
}

// credentialLifecycleKeyResolver verifies short-lived lifecycle receipts against
// the exact signer held by this service. Event receipts continue to use
// bootstrapControlKeyResolver and control-key history; this resolver must not be
// used for event-chain authority.
type credentialLifecycleKeyResolver struct {
	keyID     string
	publicKey ed25519.PublicKey
}

func (r credentialLifecycleKeyResolver) ResolveReceiptKey(domain, computerID, keyID string, _ uint64, _ time.Time) (ed25519.PublicKey, error) {
	if domain != "platform-control" || computerID == "" || keyID == "" || keyID != r.keyID || len(r.publicKey) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("credential envelope: lifecycle receipt signer mismatch")
	}
	return append(ed25519.PublicKey(nil), r.publicKey...), nil
}

func (e ComputerCredentialEnvelope) VerifyBootstrap(computerID, realizationID string, now time.Time) (ed25519.PublicKey, error) {
	publicKey, err := base64.RawStdEncoding.DecodeString(e.SigningPublicKey)
	if err != nil || len(publicKey) != ed25519.PublicKeySize || e.Version != 1 || e.ComputerID != computerID || e.RealizationID != realizationID || e.Bearer == "" || e.Nonce == "" || e.RequestCommitment == "" || e.SigningKeyID == "" {
		return nil, fmt.Errorf("credential envelope: invalid bootstrap binding")
	}
	issuedAt, issuedErr := time.Parse(time.RFC3339Nano, e.IssuedAt)
	expiresAt, expiresErr := time.Parse(time.RFC3339Nano, e.ExpiresAt)
	if issuedErr != nil || expiresErr != nil || issuedAt.Location() != time.UTC || expiresAt.Location() != time.UTC || !now.UTC().Before(expiresAt) || expiresAt.Sub(issuedAt) > maximumCredentialEnvelopeTTL {
		return nil, ErrCredentialEnvelopeLifetime
	}
	signature, err := base64.RawStdEncoding.DecodeString(e.Signature)
	if err != nil {
		return nil, fmt.Errorf("credential envelope: invalid bootstrap signature")
	}
	payload, err := credentialEnvelopePayload(e)
	if err != nil || !ed25519.Verify(ed25519.PublicKey(publicKey), credentialEnvelopePreimage(payload), signature) {
		return nil, fmt.Errorf("credential envelope: invalid bootstrap signature")
	}
	return ed25519.PublicKey(publicKey), nil
}

// mintComputerCredentialEnvelope issues (or replays) the envelope. A non-zero
// issuedAt is the issue time to record for a fresh issuance; zero means now.
func (s *Service) mintComputerCredentialEnvelope(ctx context.Context, computerID, realizationID, idempotencyKey string, issuedAt, expiresAt time.Time) (ComputerCredentialEnvelope, computerevent.Receipt, error) {
	return s.mintAdmittedEnvelope(ctx, computerID, realizationID, idempotencyKey, issuedAt, expiresAt, mintAdmission{})
}

// mintAdmission says what a mint is checked against. enforce is true for the
// issuance route: the placement must exist and match what the issuer admitted
// (placement.CheckAdmission), and the token is bound to the ADMITTED epoch.
// Without it (callers inside corpusd that predate the route, and tests) the
// placement's own epoch is used and only a removed computer is refused.
type mintAdmission struct {
	enforce   bool
	admission placement.Admission
}

// IssueComputerCredentialEnvelopeAdmitted is IssueComputerCredentialEnvelope
// for the issuance route: the credential is bound to the epoch and site the
// issuer admitted, which home checks against the placement first (a mismatch
// is a typed refusal and nothing is minted, replays included).
func (s *Service) IssueComputerCredentialEnvelopeAdmitted(ctx context.Context, computerID, realizationID, idempotencyKey string, ttl time.Duration, admission placement.Admission) (ComputerCredentialEnvelope, computerevent.Receipt, error) {
	return s.issueEnvelope(ctx, computerID, realizationID, idempotencyKey, ttl, mintAdmission{enforce: true, admission: admission})
}

func (s *Service) mintAdmittedEnvelope(ctx context.Context, computerID, realizationID, idempotencyKey string, issuedAt, expiresAt time.Time, adm mintAdmission) (ComputerCredentialEnvelope, computerevent.Receipt, error) {
	if s == nil || s.store == nil || s.signingKey == nil || computerID == "" || realizationID == "" || idempotencyKey == "" {
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, fmt.Errorf("credential envelope: complete issuance input is required")
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if issuedAt.IsZero() {
		issuedAt = now
	}
	issuedAt = issuedAt.UTC().Truncate(time.Microsecond)
	expiresAt = expiresAt.UTC().Truncate(time.Microsecond)
	if !expiresAt.After(now) || expiresAt.Sub(now) > maximumCredentialEnvelopeTTL {
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, fmt.Errorf("credential envelope: expiry exceeds the five-minute issuance window")
	}
	head, err := readComputerEventHead(ctx, s.store.db, computerID, false)
	if err != nil {
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, err
	}
	// The admission is checked before anything is read or written, replays
	// included: an old host retrying an issuance after a move gets nothing.
	bindEpoch, bindFound, err := s.admitMint(ctx, computerID, adm)
	if err != nil {
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, err
	}
	var epoch uint64
	if head != nil {
		epoch = head.CredentialRevocationEpoch
	}
	intent := map[string]any{
		"version": 1, "computer_id": computerID, "realization_id": realizationID,
		"expires_at": expiresAt.Format(time.RFC3339Nano), "revocation_epoch": epoch,
		"issuance_idempotency_key": idempotencyKey,
	}
	intentJSON, err := computerevent.CanonicalJSON(intent)
	if err != nil {
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, err
	}
	requestCommitment := computerevent.DigestBytes(intentJSON)

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if existing, completedAt, found, err := s.credentialLifecycleReceipt(ctx, computerID, idempotencyKey, requestCommitment, "credential_envelope_issued"); err != nil {
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, err
	} else if found {
		envelope, err := s.buildCredentialEnvelope(computerID, realizationID, idempotencyKey, requestCommitment, epoch, completedAt, expiresAt)
		if err == nil && bindFound {
			err = bindPlacementEpoch(ctx, s.store.db, envelope.Nonce, computerID, bindEpoch, expiresAt)
		}
		return envelope, existing, err
	}
	envelope, err := s.buildCredentialEnvelope(computerID, realizationID, idempotencyKey, requestCommitment, epoch, issuedAt, expiresAt)
	if err != nil {
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, err
	}
	// The envelope's tokens are bound to the placement epoch they were issued
	// under (placement_fence.go); the first binding of a nonce stands.
	if bindFound {
		if err := bindPlacementEpoch(ctx, s.store.db, envelope.Nonce, computerID, bindEpoch, expiresAt); err != nil {
			return ComputerCredentialEnvelope{}, computerevent.Receipt{}, err
		}
	}
	receipt, err := computerevent.NewSignedReceipt("LifecycleReceipt", "corpusd", map[string]any{
		"computer_id": computerID, "action": "credential_envelope_issued",
		"prior_lifecycle_state": "absent", "resulting_lifecycle_state": "issued",
		"generation": epoch, "idempotency_key": idempotencyKey,
		"request_commitment": requestCommitment, "completed_at": issuedAt.Format(time.RFC3339Nano),
	}, []computerevent.SigningKey{s.computerEventSigningKey()}, issuedAt)
	if err != nil {
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, err
	}
	if err := s.insertCredentialLifecycleReceipt(ctx, computerID, idempotencyKey, requestCommitment, "credential_envelope_issued", "absent", "issued", epoch, issuedAt, receipt); err != nil {
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, err
	}
	return envelope, receipt, nil
}

// IssueComputerCredentialEnvelope issues an envelope valid for ttl from its
// issue time. A retry with the same idempotency key replays the stored
// issuance: expiry derives from the recorded issue time, so the request
// commitment matches instead of conflicting on the issuer's clock. vmctl
// retries a timed-out issuance this way rather than failing the computer.
func (s *Service) IssueComputerCredentialEnvelope(ctx context.Context, computerID, realizationID, idempotencyKey string, ttl time.Duration) (ComputerCredentialEnvelope, computerevent.Receipt, error) {
	return s.issueEnvelope(ctx, computerID, realizationID, idempotencyKey, ttl, mintAdmission{})
}

func (s *Service) issueEnvelope(ctx context.Context, computerID, realizationID, idempotencyKey string, ttl time.Duration, adm mintAdmission) (ComputerCredentialEnvelope, computerevent.Receipt, error) {
	if s == nil || s.store == nil {
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, fmt.Errorf("credential envelope: service unavailable")
	}
	var issuedAt time.Time
	err := s.store.db.QueryRowContext(ctx, `SELECT completed_at FROM computer_lifecycle_receipts WHERE computer_id=? AND idempotency_key=? AND action='credential_envelope_issued'`, computerID, idempotencyKey).Scan(&issuedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		issuedAt = time.Now().UTC().Truncate(time.Microsecond)
	case err != nil:
		return ComputerCredentialEnvelope{}, computerevent.Receipt{}, err
	}
	return s.mintAdmittedEnvelope(ctx, computerID, realizationID, idempotencyKey, issuedAt, issuedAt.UTC().Add(ttl), adm)
}

// MintComputerCredentialEnvelope issues the short-lived signed bootstrap
// envelope consumed once by the exact guest realization.
func (s *Service) MintComputerCredentialEnvelope(ctx context.Context, computerID, realizationID, idempotencyKey string, expiresAt time.Time) (ComputerCredentialEnvelope, computerevent.Receipt, error) {
	return s.mintComputerCredentialEnvelope(ctx, computerID, realizationID, idempotencyKey, time.Time{}, expiresAt)
}

func (s *Service) exchangeComputerCredentialEnvelope(ctx context.Context, encoded []byte) (CredentialExchangeResult, error) {
	if s == nil || s.store == nil || s.signingKey == nil {
		return CredentialExchangeResult{}, fmt.Errorf("credential envelope: service unavailable")
	}
	envelope, err := s.verifyCredentialEnvelope(encoded)
	if err != nil {
		return CredentialExchangeResult{}, err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	expiresAt, _ := time.Parse(time.RFC3339Nano, envelope.ExpiresAt)
	if !now.Before(expiresAt) {
		return CredentialExchangeResult{}, fmt.Errorf("credential envelope: expired")
	}
	head, err := readComputerEventHead(ctx, s.store.db, envelope.ComputerID, false)
	if err != nil {
		return CredentialExchangeResult{}, err
	}
	if (head == nil && envelope.RevocationEpoch != 0) || (head != nil && head.CredentialRevocationEpoch != envelope.RevocationEpoch) {
		return CredentialExchangeResult{}, fmt.Errorf("credential envelope: revoked")
	}
	if _, _, found, err := s.credentialLifecycleReceipt(ctx, envelope.ComputerID, envelope.IssuanceIdempotencyKey, envelope.RequestCommitment, "credential_envelope_issued"); err != nil {
		return CredentialExchangeResult{}, err
	} else if !found {
		return CredentialExchangeResult{}, fmt.Errorf("credential envelope: issuance record absent")
	}
	// The envelope was issued under a placement epoch; the placement must
	// still be at it. An envelope issued before a move cannot be exchanged
	// after it, so a copy that was never told cannot mint itself a token.
	issuedEpoch, err := boundPlacementEpoch(ctx, s.store.db, envelope.ComputerID, envelope.Nonce)
	if err != nil {
		return CredentialExchangeResult{}, err
	}
	if _, _, err := fencePlacement(ctx, s.store.db, envelope.ComputerID, issuedEpoch, false); err != nil {
		return CredentialExchangeResult{}, err
	}
	consumeKey := "credential-envelope-consume:" + envelope.Nonce

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	capability := ComputerCapability{
		Version: 1, ComputerID: envelope.ComputerID,
		Scopes: []string{"event:read", "event:pin", "event:append"}, ExpiresAt: envelope.ExpiresAt,
		RevocationEpoch: envelope.RevocationEpoch, Nonce: envelope.Nonce,
	}
	token, err := MintComputerCapability(capability, s.signingKey.Private)
	if err != nil {
		return CredentialExchangeResult{}, err
	}
	if _, _, found, err := s.credentialLifecycleReceipt(ctx, envelope.ComputerID, consumeKey, envelope.RequestCommitment, "credential_envelope_consumed"); err != nil {
		return CredentialExchangeResult{}, err
	} else if found {
		return CredentialExchangeResult{}, fmt.Errorf("credential envelope: already consumed")
	}
	postRevocationCapability := ""
	if head != nil {
		postRevocationCapability, err = MintComputerCapability(ComputerCapability{
			Version: 1, ComputerID: envelope.ComputerID,
			Scopes: []string{"event:read", "event:pin", "event:append"}, ExpiresAt: envelope.ExpiresAt,
			RevocationEpoch: envelope.RevocationEpoch + 1, Nonce: envelope.Nonce + ":revoked",
		}, s.signingKey.Private)
		if err != nil {
			return CredentialExchangeResult{}, err
		}
		if err := s.bindEpochTo(ctx, envelope.ComputerID, envelope.Nonce+":revoked", issuedEpoch, expiresAt); err != nil {
			return CredentialExchangeResult{}, err
		}
	}
	return CredentialExchangeResult{Capability: token, PostRevocationCapability: postRevocationCapability, ExpiresAt: envelope.ExpiresAt}, nil
}

func (s *Service) ConsumeComputerCredentialEnvelope(ctx context.Context, request CredentialConsumptionRequest) (CredentialExchangeResult, error) {
	if s == nil || s.store == nil || s.signingKey == nil || request.ComputerID == "" || request.Nonce == "" ||
		!computerevent.IsSHA256(request.RequestCommitment) {
		return CredentialExchangeResult{}, fmt.Errorf("credential envelope: invalid consumption request")
	}
	consumeKey := "credential-envelope-consume:" + request.Nonce
	if request.Nonce != credentialPRF(s.signingKey.Private.Seed(), "nonce", request.RequestCommitment) {
		return CredentialExchangeResult{}, fmt.Errorf("credential envelope: consumption nonce mismatch")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if receipt, _, found, err := s.credentialLifecycleReceipt(ctx, request.ComputerID, consumeKey, request.RequestCommitment, "credential_envelope_consumed"); err != nil {
		return CredentialExchangeResult{}, err
	} else if found {
		pending := []computerevent.Receipt(nil)
		if receipt.KindFields["prior_lifecycle_state"] != "issued_pre_genesis" {
			pending = append(pending, receipt)
		}
		return CredentialExchangeResult{Receipt: receipt, PendingLifecycleReceipts: pending}, nil
	}
	var issuedCount int
	if err := s.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM computer_lifecycle_receipts WHERE computer_id=? AND request_commitment=? AND action='credential_envelope_issued'`, request.ComputerID, request.RequestCommitment).Scan(&issuedCount); err != nil || issuedCount != 1 {
		return CredentialExchangeResult{}, fmt.Errorf("credential envelope: issuance record absent")
	}
	head, err := readComputerEventHead(ctx, s.store.db, request.ComputerID, false)
	if err != nil {
		return CredentialExchangeResult{}, err
	}
	var epoch uint64
	if head != nil {
		epoch = head.CredentialRevocationEpoch
	}
	priorState := "issued_pre_genesis"
	if head != nil {
		priorState = "issued"
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	receipt, err := computerevent.NewSignedReceipt("LifecycleReceipt", "corpusd", map[string]any{
		"computer_id": request.ComputerID, "action": "credential_envelope_consumed",
		"prior_lifecycle_state": priorState, "resulting_lifecycle_state": "consumed",
		"generation": epoch, "idempotency_key": consumeKey,
		"request_commitment": request.RequestCommitment, "completed_at": now.Format(time.RFC3339Nano),
	}, []computerevent.SigningKey{s.computerEventSigningKey()}, now)
	if err != nil {
		return CredentialExchangeResult{}, err
	}
	if err := s.insertCredentialLifecycleReceipt(ctx, request.ComputerID, consumeKey, request.RequestCommitment, "credential_envelope_consumed", priorState, "consumed", epoch, now, receipt); err != nil {
		return CredentialExchangeResult{}, err
	}
	pending := []computerevent.Receipt(nil)
	if head != nil {
		pending = append(pending, receipt)
	}
	return CredentialExchangeResult{Receipt: receipt, PendingLifecycleReceipts: pending}, nil
}

// RenewComputerCapability renews under the computer's current placement epoch:
// the caller is host-side and holds no token. A guest's renewal goes through
// RenewComputerCapabilityAt with the epoch of the token that asked.
func (s *Service) RenewComputerCapability(ctx context.Context, computerID string) (CredentialExchangeResult, error) {
	return s.RenewComputerCapabilityAt(ctx, computerID, unfencedEpoch)
}

// RenewComputerCapabilityAt renews a capability for a writer that holds the
// placement epoch presented. The renewed tokens are bound to that epoch, never
// a newer one, and a placement above it refuses the renewal.
func (s *Service) RenewComputerCapabilityAt(ctx context.Context, computerID string, presentedEpoch int64) (CredentialExchangeResult, error) {
	if s == nil || s.store == nil || s.signingKey == nil || computerID == "" {
		return CredentialExchangeResult{}, fmt.Errorf("computer capability renewal unavailable")
	}
	head, err := readComputerEventHead(ctx, s.store.db, computerID, false)
	if err != nil {
		return CredentialExchangeResult{}, err
	}
	var epoch uint64
	if head != nil {
		epoch = head.CredentialRevocationEpoch
	}
	expiresAt := time.Now().UTC().Truncate(time.Microsecond).Add(defaultComputerCapabilityTTL)
	placed, placedFound, err := readPlacement(ctx, s.store.db, computerID, false)
	if err != nil {
		return CredentialExchangeResult{}, err
	}
	boundEpoch := presentedEpoch
	if presentedEpoch == unfencedEpoch {
		boundEpoch = placed.Epoch // a host-side renewal is at the placement's own epoch
	}
	if placedFound {
		if err := placement.CheckEpoch(placed, boundEpoch); err != nil {
			return CredentialExchangeResult{}, err
		}
	}
	prunePlacementBindings(ctx, s.store.db, time.Now())
	mint := func(revocationEpoch uint64) (string, error) {
		var nonceBytes [32]byte
		if _, err := rand.Read(nonceBytes[:]); err != nil {
			return "", err
		}
		nonce := base64.RawURLEncoding.EncodeToString(nonceBytes[:])
		if placedFound {
			if err := bindPlacementEpoch(ctx, s.store.db, nonce, computerID, boundEpoch, expiresAt); err != nil {
				return "", err
			}
		}
		return MintComputerCapability(ComputerCapability{
			Version: 1, ComputerID: computerID,
			Scopes:    []string{"event:read", "event:pin", "event:append"},
			ExpiresAt: expiresAt.Format(time.RFC3339Nano), RevocationEpoch: revocationEpoch,
			Nonce: nonce,
		}, s.signingKey.Private)
	}
	token, err := mint(epoch)
	if err != nil {
		return CredentialExchangeResult{}, err
	}
	postRevocationCapability, err := mint(epoch + 1)
	if err != nil {
		return CredentialExchangeResult{}, err
	}
	return CredentialExchangeResult{
		Capability: token, PostRevocationCapability: postRevocationCapability,
		ExpiresAt: expiresAt.Format(time.RFC3339Nano),
	}, nil
}

func (s *Service) buildCredentialEnvelope(computerID, realizationID, idempotencyKey, requestCommitment string, epoch uint64, issuedAt, expiresAt time.Time) (ComputerCredentialEnvelope, error) {
	seed := s.signingKey.Private.Seed()
	bearer := credentialPRF(seed, "bearer", requestCommitment)
	nonce := credentialPRF(seed, "nonce", requestCommitment)
	envelope := ComputerCredentialEnvelope{
		Version: 1, ComputerID: computerID, RealizationID: realizationID,
		Bearer: bearer, IssuedAt: issuedAt.UTC().Format(time.RFC3339Nano), ExpiresAt: expiresAt.UTC().Format(time.RFC3339Nano),
		RevocationEpoch: epoch, Nonce: nonce, IssuanceIdempotencyKey: idempotencyKey,
		RequestCommitment: requestCommitment, SigningKeyID: s.signingKey.KeyID,
		SigningPublicKey: base64.RawStdEncoding.EncodeToString(s.signingKey.Public),
	}
	payload, err := credentialEnvelopePayload(envelope)
	if err != nil {
		return ComputerCredentialEnvelope{}, err
	}
	envelope.Signature = base64.RawStdEncoding.EncodeToString(ed25519.Sign(s.signingKey.Private, credentialEnvelopePreimage(payload)))
	return envelope, nil
}

func (s *Service) verifyCredentialEnvelope(encoded []byte) (ComputerCredentialEnvelope, error) {
	var envelope ComputerCredentialEnvelope
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		return ComputerCredentialEnvelope{}, fmt.Errorf("credential envelope: decode: %w", err)
	}
	canonical, err := computerevent.CanonicalJSON(envelope)
	if err != nil || !bytes.Equal(canonical, encoded) {
		return ComputerCredentialEnvelope{}, fmt.Errorf("credential envelope: non-canonical encoding")
	}
	issuedAt, issuedErr := time.Parse(time.RFC3339Nano, envelope.IssuedAt)
	expiresAt, expiresErr := time.Parse(time.RFC3339Nano, envelope.ExpiresAt)
	if envelope.Version != 1 || envelope.ComputerID == "" || envelope.RealizationID == "" || envelope.IssuanceIdempotencyKey == "" || envelope.RequestCommitment == "" || envelope.Nonce == "" || envelope.Bearer == "" || envelope.SigningKeyID != s.signingKey.KeyID || envelope.SigningPublicKey != base64.RawStdEncoding.EncodeToString(s.signingKey.Public) || issuedErr != nil || expiresErr != nil || issuedAt.Location() != time.UTC || expiresAt.Location() != time.UTC || issuedAt.Format(time.RFC3339Nano) != envelope.IssuedAt || expiresAt.Format(time.RFC3339Nano) != envelope.ExpiresAt || !expiresAt.After(issuedAt) || expiresAt.Sub(issuedAt) > maximumCredentialEnvelopeTTL {
		return ComputerCredentialEnvelope{}, fmt.Errorf("credential envelope: invalid fields")
	}
	payload, err := credentialEnvelopePayload(envelope)
	if err != nil {
		return ComputerCredentialEnvelope{}, err
	}
	signature, err := base64.RawStdEncoding.DecodeString(envelope.Signature)
	if err != nil || !ed25519.Verify(s.signingKey.Public, credentialEnvelopePreimage(payload), signature) {
		return ComputerCredentialEnvelope{}, fmt.Errorf("credential envelope: invalid signature")
	}
	if envelope.Bearer != credentialPRF(s.signingKey.Private.Seed(), "bearer", envelope.RequestCommitment) || envelope.Nonce != credentialPRF(s.signingKey.Private.Seed(), "nonce", envelope.RequestCommitment) {
		return ComputerCredentialEnvelope{}, fmt.Errorf("credential envelope: invalid credential material")
	}
	return envelope, nil
}

func credentialEnvelopePayload(envelope ComputerCredentialEnvelope) ([]byte, error) {
	envelope.Signature = ""
	return computerevent.CanonicalJSON(envelope)
}

func credentialEnvelopePreimage(payload []byte) []byte {
	preimage := make([]byte, 0, len(credentialEnvelopeDomain)+len(payload))
	preimage = append(preimage, credentialEnvelopeDomain...)
	return append(preimage, payload...)
}

func credentialPRF(seed []byte, purpose, commitment string) string {
	mac := hmac.New(sha256.New, seed)
	_, _ = mac.Write([]byte("choir-computer-credential-v1\x00"))
	_, _ = mac.Write([]byte(purpose))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(commitment))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Service) credentialLifecycleReceipt(ctx context.Context, computerID, idempotencyKey, requestCommitment, action string) (computerevent.Receipt, time.Time, bool, error) {
	var storedCommitment, storedAction, storedPrior, storedResult, rawReceipt, receiptDigest string
	var storedGeneration uint64
	var completedAt time.Time
	err := s.store.db.QueryRowContext(ctx, `SELECT request_commitment, action, prior_lifecycle_state, resulting_lifecycle_state, generation, receipt_json, receipt_digest, completed_at FROM computer_lifecycle_receipts WHERE computer_id=? AND idempotency_key=?`, computerID, idempotencyKey).Scan(&storedCommitment, &storedAction, &storedPrior, &storedResult, &storedGeneration, &rawReceipt, &receiptDigest, &completedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return computerevent.Receipt{}, time.Time{}, false, nil
	}
	if err != nil {
		return computerevent.Receipt{}, time.Time{}, false, err
	}
	if storedCommitment != requestCommitment || storedAction != action {
		return computerevent.Receipt{}, time.Time{}, true, fmt.Errorf("credential envelope: idempotency conflict")
	}
	var receipt computerevent.Receipt
	if err := json.Unmarshal([]byte(rawReceipt), &receipt); err != nil {
		return computerevent.Receipt{}, time.Time{}, true, err
	}
	canonicalReceipt, err := receipt.CanonicalBytes()
	if err != nil || computerevent.DigestBytes(canonicalReceipt) != receiptDigest {
		return computerevent.Receipt{}, time.Time{}, true, fmt.Errorf("credential envelope: lifecycle receipt digest mismatch")
	}
	if receipt.ReceiptKind != "LifecycleReceipt" || receipt.Issuer != "corpusd" {
		return computerevent.Receipt{}, time.Time{}, true, fmt.Errorf("credential envelope: invalid lifecycle receipt kind")
	}
	requiredFields := []string{"computer_id", "action", "prior_lifecycle_state", "resulting_lifecycle_state", "generation", "idempotency_key", "request_commitment", "completed_at"}
	if action == "start" || action == "stop" || action == "restart" {
		requiredFields = append(requiredFields, "prior_realization_epoch", "resulting_realization_epoch")
	}
	if err := receipt.RequireKindFields(requiredFields...); err != nil {
		return computerevent.Receipt{}, time.Time{}, true, err
	}
	if receipt.KindFields["computer_id"] != computerID || receipt.KindFields["action"] != action || receipt.KindFields["prior_lifecycle_state"] != storedPrior || receipt.KindFields["resulting_lifecycle_state"] != storedResult || receipt.KindFields["idempotency_key"] != idempotencyKey || receipt.KindFields["request_commitment"] != requestCommitment || fmt.Sprint(receipt.KindFields["generation"]) != strconv.FormatUint(storedGeneration, 10) || receipt.KindFields["completed_at"] != completedAt.UTC().Format(time.RFC3339Nano) {
		return computerevent.Receipt{}, time.Time{}, true, fmt.Errorf("credential envelope: lifecycle receipt binding mismatch")
	}
	resolver := credentialLifecycleKeyResolver{keyID: s.signingKey.KeyID, publicKey: s.signingKey.Public}
	if err := receipt.Verify(resolver); err != nil {
		return computerevent.Receipt{}, time.Time{}, true, err
	}
	return receipt, completedAt.UTC(), true, nil
}

func (s *Service) insertCredentialLifecycleReceipt(ctx context.Context, computerID, idempotencyKey, requestCommitment, action, priorState, resultingState string, generation uint64, completedAt time.Time, receipt computerevent.Receipt) error {
	receiptJSON, err := receipt.CanonicalBytes()
	if err != nil {
		return err
	}
	_, err = s.store.db.ExecContext(ctx, `INSERT INTO computer_lifecycle_receipts (computer_id, idempotency_key, receipt_id, request_commitment, action, prior_lifecycle_state, resulting_lifecycle_state, generation, receipt_json, receipt_digest, completed_at, joined_event_digest) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)`, computerID, idempotencyKey, receipt.ReceiptID, requestCommitment, action, priorState, resultingState, generation, string(receiptJSON), computerevent.DigestBytes(receiptJSON), completedAt.UTC())
	if err != nil {
		return fmt.Errorf("credential envelope: persist lifecycle receipt: %w", err)
	}
	return nil
}

// admitMint decides what a mint binds. With an enforced admission the
// placement must exist and match what the issuer admitted, and the token is
// bound to the admitted epoch. Without one, the computer's own placement
// supplies the epoch (none when it has no row), and a removed computer is
// refused.
func (s *Service) admitMint(ctx context.Context, computerID string, adm mintAdmission) (epoch int64, bind bool, err error) {
	placed, found, err := readPlacement(ctx, s.store.db, computerID, false)
	if err != nil {
		return 0, false, err
	}
	placed.ComputerID = computerID
	if adm.enforce {
		if err := placement.CheckAdmission(placed, found, adm.admission); err != nil {
			return 0, false, err
		}
		if adm.admission.Present {
			return adm.admission.Epoch, true, nil
		}
		return placed.Epoch, true, nil
	}
	if !found {
		return 0, false, nil
	}
	if placed.State == placement.StateRemoved {
		return 0, false, placement.CheckEpoch(placed, placed.Epoch)
	}
	return placed.Epoch, true, nil
}

func (s *Service) bindEpochTo(ctx context.Context, computerID, nonce string, epoch int64, expiresAt time.Time) error {
	if _, found, err := readPlacement(ctx, s.store.db, computerID, false); err != nil || !found {
		return err
	}
	return bindPlacementEpoch(ctx, s.store.db, nonce, computerID, epoch, expiresAt)
}
