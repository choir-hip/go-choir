package historyarchive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

// TapeReader is the read surface of the sealed tape store. *tapestore.Reader
// satisfies it (including cold-tier fetch when configured).
type TapeReader interface {
	Read(computerID string, ns tapestore.NS, digest string) ([]byte, tapestore.Source, error)
}

// VerifiedRecord is one tape record whose artifacts, digests and signed pin
// receipts the host verified. Private payloads stay encrypted: the host
// never decrypts them.
type VerifiedRecord struct {
	Locator            Locator          `json:"locator"`
	EventJSON          []byte           `json:"event_json"`
	EventReceiptJSON   []byte           `json:"event_receipt_json"`
	PayloadEnvelope    []byte           `json:"payload_envelope"`
	PayloadReceiptJSON []byte           `json:"payload_receipt_json"`
	PrivacyClass       string           `json:"privacy_class"`
	ReadSource         tapestore.Source `json:"read_source,omitempty"`
}

// Archive is the host lookup path. It has no logical-identity lookup and no
// private key: it resolves only an opaque handle to a verified tape record.
type Archive struct {
	tape  TapeReader
	index *Index
	keys  computerevent.KeyResolver
}

func NewArchive(tape TapeReader, index *Index, keys computerevent.KeyResolver) (*Archive, error) {
	if tape == nil || index == nil || keys == nil {
		return nil, errors.New("history archive: tape reader, index and key resolver are required")
	}
	return &Archive{tape: tape, index: index, keys: keys}, nil
}

// Lookup resolves one opaque handle for computerID, reads the named sealed
// tape artifacts, verifies their digests and signed pin receipts, and returns
// the encrypted payload unchanged. Missing/cold/unreadable tape is
// ErrUnavailable; corruption or a bad receipt is ErrCorrupt; an unknown handle
// is ErrNotFound; a handle for another computer is ErrForbidden.
func (a *Archive) Lookup(ctx context.Context, computerID, token string) (*VerifiedRecord, error) {
	if a == nil || a.tape == nil || a.index == nil || a.keys == nil {
		return nil, errors.New("history archive: archive is not configured")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if strings.TrimSpace(computerID) == "" {
		return nil, ErrForbidden
	}
	loc, err := a.index.LookupLocator(token, computerID)
	if err != nil {
		return nil, err
	}
	eventJSON, eventSource, err := a.readTape(computerID, tapestore.NSEvent, loc.EventDigest)
	if err != nil {
		return nil, err
	}
	payloadEnvelope, _, err := a.readTape(computerID, tapestore.NSPayload, loc.PayloadDigest)
	if err != nil {
		return nil, err
	}
	eventReceiptJSON, _, err := a.readTape(computerID, tapestore.NSReceipt, loc.EventReceiptDigest)
	if err != nil {
		return nil, err
	}
	payloadReceiptJSON, _, err := a.readTape(computerID, tapestore.NSReceipt, loc.PayloadReceiptDigest)
	if err != nil {
		return nil, err
	}
	event, err := computerevent.DecodeHistoricEvent(eventJSON)
	if err != nil {
		return nil, fmt.Errorf("%w: decode event: %v", ErrCorrupt, err)
	}
	if event.ComputerID != computerID || event.EventID != loc.EventID || string(event.EventKind) != loc.EventKind {
		return nil, fmt.Errorf("%w: event scope does not match locator", ErrCorrupt)
	}
	if event.PrivacyClass != loc.PrivacyClass {
		return nil, fmt.Errorf("%w: event privacy class does not match locator", ErrCorrupt)
	}
	if event.PayloadCommitment != loc.PayloadDigest {
		return nil, fmt.Errorf("%w: event payload commitment does not match locator", ErrCorrupt)
	}
	if err := verifyEventPinReceipt(a.keys, event, loc, eventJSON, eventReceiptJSON); err != nil {
		return nil, err
	}
	if err := verifyPayloadPinReceipt(a.keys, event, loc, payloadEnvelope, payloadReceiptJSON); err != nil {
		return nil, err
	}
	if loc.PrivacyClass == "private" {
		md, err := computerevent.InspectPrivateArtifactEnvelope(payloadEnvelope)
		if err != nil {
			return nil, fmt.Errorf("%w: private envelope: %v", ErrCorrupt, err)
		}
		if md.ComputerID != computerID || md.EventID != event.EventID || md.MediaType != loc.PlaintextMediaType {
			return nil, fmt.Errorf("%w: private envelope scope does not match", ErrCorrupt)
		}
	}
	return &VerifiedRecord{
		Locator:            loc,
		EventJSON:          eventJSON,
		EventReceiptJSON:   eventReceiptJSON,
		PayloadEnvelope:    payloadEnvelope,
		PayloadReceiptJSON: payloadReceiptJSON,
		PrivacyClass:       event.PrivacyClass,
		ReadSource:         eventSource,
	}, nil
}

func (a *Archive) readTape(computerID string, ns tapestore.NS, digest string) ([]byte, tapestore.Source, error) {
	raw, source, err := a.tape.Read(computerID, ns, digest)
	if err != nil {
		switch {
		case errors.Is(err, tapestore.ErrNotFound), errors.Is(err, tapestore.ErrColdStoreUnavailable):
			return nil, 0, fmt.Errorf("%w: %s %s: %v", ErrUnavailable, ns, digest, err)
		case errors.Is(err, tapestore.ErrCorrupt), errors.Is(err, tapestore.ErrDigestMismatch), errors.Is(err, tapestore.ErrUnsupportedVersion):
			return nil, 0, fmt.Errorf("%w: %s %s: %v", ErrCorrupt, ns, digest, err)
		default:
			return nil, 0, fmt.Errorf("%w: %s %s: %v", ErrUnavailable, ns, digest, err)
		}
	}
	if digestBytes(raw) != digest {
		return nil, 0, fmt.Errorf("%w: %s digest mismatch", ErrCorrupt, ns)
	}
	return raw, source, nil
}

func verifyEventPinReceipt(keys computerevent.KeyResolver, event computerevent.Event, loc Locator, eventJSON, receiptJSON []byte) error {
	receipt, err := decodeReceipt(receiptJSON)
	if err != nil {
		return err
	}
	if err := receipt.RequireKindFields("computer_id", "artifact_digest", "media_type", "length", "privacy_class", "pin_namespace", "request_commitment"); err != nil {
		return fmt.Errorf("%w: event pin receipt fields: %v", ErrCorrupt, err)
	}
	if receipt.ReceiptKind != "PinReceipt" || receipt.Issuer != "corpusd" {
		return fmt.Errorf("%w: event pin receipt kind/issuer", ErrCorrupt)
	}
	if receipt.KindFields["computer_id"] != loc.ComputerID ||
		receipt.KindFields["artifact_digest"] != loc.EventDigest ||
		receipt.KindFields["media_type"] != "application/vnd.choir.computer-event+json" ||
		receipt.KindFields["privacy_class"] != "private" ||
		receipt.KindFields["pin_namespace"] != computerevent.PinNamespaceEvent ||
		receipt.KindFields["request_commitment"] != event.RequestCommitment {
		return fmt.Errorf("%w: event pin receipt scope mismatch", ErrCorrupt)
	}
	if !receiptLengthMatches(receipt.KindFields["length"], len(eventJSON)) {
		return fmt.Errorf("%w: event pin receipt length mismatch", ErrCorrupt)
	}
	if err := receipt.Verify(keys); err != nil {
		return fmt.Errorf("%w: event pin receipt: %v", ErrCorrupt, err)
	}
	return nil
}

func verifyPayloadPinReceipt(keys computerevent.KeyResolver, event computerevent.Event, loc Locator, payloadEnvelope, receiptJSON []byte) error {
	receipt, err := decodeReceipt(receiptJSON)
	if err != nil {
		return err
	}
	if err := receipt.RequireKindFields("computer_id", "artifact_digest", "media_type", "length", "privacy_class", "pin_namespace", "pin_intent_commitment"); err != nil {
		return fmt.Errorf("%w: payload pin receipt fields: %v", ErrCorrupt, err)
	}
	if receipt.ReceiptKind != "PinReceipt" || receipt.Issuer != "corpusd" {
		return fmt.Errorf("%w: payload pin receipt kind/issuer", ErrCorrupt)
	}
	commitment, _ := receipt.KindFields["pin_intent_commitment"].(string)
	if receipt.KindFields["computer_id"] != loc.ComputerID ||
		receipt.KindFields["artifact_digest"] != loc.PayloadDigest ||
		receipt.KindFields["media_type"] != loc.MediaType ||
		receipt.KindFields["privacy_class"] != event.PrivacyClass ||
		receipt.KindFields["pin_namespace"] != computerevent.PinNamespacePayload ||
		!computerevent.IsSHA256(commitment) {
		return fmt.Errorf("%w: payload pin receipt scope mismatch", ErrCorrupt)
	}
	if !receiptLengthMatches(receipt.KindFields["length"], len(payloadEnvelope)) {
		return fmt.Errorf("%w: payload pin receipt length mismatch", ErrCorrupt)
	}
	if err := receipt.Verify(keys); err != nil {
		return fmt.Errorf("%w: payload pin receipt: %v", ErrCorrupt, err)
	}
	return nil
}

func decodeReceipt(raw []byte) (computerevent.Receipt, error) {
	var receipt computerevent.Receipt
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&receipt); err != nil {
		return computerevent.Receipt{}, fmt.Errorf("%w: decode receipt: %v", ErrCorrupt, err)
	}
	return receipt, nil
}

func receiptLengthMatches(value any, want int) bool {
	switch v := value.(type) {
	case json.Number:
		n, err := v.Int64()
		return err == nil && n == int64(want)
	case float64:
		return int64(v) == int64(want) && float64(int64(v)) == v
	case int:
		return v == want
	case int64:
		return v == int64(want)
	case string:
		return v == fmt.Sprintf("%d", want)
	default:
		return false
	}
}

// sha256Hex is kept local for tests and checks; digestBytes is the single
// implementation.
func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
