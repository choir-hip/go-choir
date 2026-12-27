// Package historyread moves historical readers onto the guest history catalog
// and verified sealed tape, starting with run events. The guest verifies every
// returned record, receipt and decrypted payload itself; the host lookup is
// not trusted. The archive read path preserves the legacy pagination and
// duplicate semantics of Store.ListEventsAfter.
package historyread

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historyarchive"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	RunEventsKind   = "run_events"
	RunEventsSchema = "choir.run_events.v1"
	// RunRecordsKind/Schema name the verified historical choir.run object
	// stream used by passivated carry selection.
	RunRecordsKind   = "run_records"
	RunRecordsSchema = "choir.run_records.v1"
	// RunEventsDefaultLimit and RunEventsMaxLimit are the legacy API bounds.
	RunEventsDefaultLimit = 200
	RunEventsMaxLimit     = 1000
)

// GuestReceiptVerifier verifies pin receipts against the platform key
// resolver for one guest computer. It implements
// historycatalog.ReceiptVerifier and is bound to the guest computer so a host
// or catalog cannot record another computer's receipt.
type GuestReceiptVerifier struct {
	ComputerID string
	Keys       computerevent.KeyResolver
}

func (v GuestReceiptVerifier) VerifyHistoryReceipt(ctx context.Context, entry historycatalog.Entry, receiptBytes []byte) error {
	if strings.TrimSpace(v.ComputerID) == "" || v.Keys == nil {
		return errors.New("history read: receipt verifier needs computer id and key resolver")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	digest := shaHex(receiptBytes)
	receipt, err := decodeReceiptStrict(receiptBytes)
	if err != nil {
		return err
	}
	if receipt.ReceiptKind != "PinReceipt" || receipt.Issuer != "corpusd" {
		return errors.New("history read: receipt is not a corpusd PinReceipt")
	}
	if receipt.KindFields["computer_id"] != v.ComputerID {
		return errors.New("history read: receipt computer mismatch")
	}
	switch digest {
	case entry.EventReceiptDigest:
		if err := receipt.RequireKindFields("computer_id", "artifact_digest", "media_type", "length", "privacy_class", "pin_namespace", "request_commitment"); err != nil {
			return err
		}
		rc, _ := receipt.KindFields["request_commitment"].(string)
		if receipt.KindFields["artifact_digest"] != entry.EventDigest ||
			receipt.KindFields["media_type"] != "application/vnd.choir.computer-event+json" ||
			receipt.KindFields["privacy_class"] != "private" ||
			receipt.KindFields["pin_namespace"] != computerevent.PinNamespaceEvent ||
			!computerevent.IsSHA256(rc) {
			return errors.New("history read: event receipt scope mismatch")
		}
	case entry.PayloadReceiptDigest:
		if err := receipt.RequireKindFields("computer_id", "artifact_digest", "media_type", "length", "privacy_class", "pin_namespace", "pin_intent_commitment"); err != nil {
			return err
		}
		commitment, _ := receipt.KindFields["pin_intent_commitment"].(string)
		media, _ := receipt.KindFields["media_type"].(string)
		wantMedia := media
		if entry.PrivacyClass == "private" {
			wantMedia = computerevent.PrivateArtifactMediaType
		}
		if receipt.KindFields["artifact_digest"] != entry.PayloadDigest ||
			media != wantMedia ||
			strings.TrimSpace(media) == "" ||
			receipt.KindFields["privacy_class"] != entry.PrivacyClass ||
			receipt.KindFields["pin_namespace"] != computerevent.PinNamespacePayload ||
			!computerevent.IsSHA256(commitment) {
			return errors.New("history read: payload receipt scope mismatch")
		}
	default:
		return errors.New("history read: receipt digest is not named by the entry")
	}
	if err := receipt.Verify(v.Keys); err != nil {
		return fmt.Errorf("history read: receipt signature: %w", err)
	}
	return nil
}

func decodeReceiptStrict(raw []byte) (computerevent.Receipt, error) {
	var receipt computerevent.Receipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		return computerevent.Receipt{}, fmt.Errorf("history read: decode receipt: %w", err)
	}
	return receipt, nil
}

func shaHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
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

// VerifiedRunEvent is one run event recovered from the sealed tape and
// verified against its catalog entry.
type VerifiedRunEvent struct {
	Event   types.EventRecord
	Entry   historycatalog.Entry
	Ordinal historycatalog.OpOrdinal
}

// VerifyRecord independently verifies a host-returned record against the
// guest catalog entry, its two pin receipts, the computer's key resolver, and
// decrypts the private projection batch with the guest key. It returns the
// matching logical event record for one run.
func VerifyRecord(ctx context.Context, keys computerevent.KeyResolver, cipher *computerevent.PrivateArtifactCipher, computerID string, entry historycatalog.Entry, rec *historyarchive.VerifiedRecord) (VerifiedRunEvent, error) {
	if keys == nil || cipher == nil || rec == nil {
		return VerifiedRunEvent{}, fmt.Errorf("%w: keys, cipher and record are required", historycatalog.ErrCorrupt)
	}
	if computerID == "" {
		return VerifiedRunEvent{}, fmt.Errorf("%w: computer id required", historycatalog.ErrForbidden)
	}
	if shaHex(rec.EventJSON) != entry.EventDigest || shaHex(rec.PayloadEnvelope) != entry.PayloadDigest ||
		shaHex(rec.EventReceiptJSON) != entry.EventReceiptDigest || shaHex(rec.PayloadReceiptJSON) != entry.PayloadReceiptDigest {
		return VerifiedRunEvent{}, fmt.Errorf("%w: returned record digest does not match catalog entry", historycatalog.ErrCorrupt)
	}
	loc := rec.Locator
	if loc.ComputerID != computerID || loc.TapeSeq != entry.Ordinal.TapeSeq ||
		(loc.OpIndex != entry.Ordinal.OpIndex && loc.OpIndex != 0) ||
		loc.EventID != entry.EventID || loc.EventKind != entry.EventKind ||
		loc.EventDigest != entry.EventDigest || loc.PayloadDigest != entry.PayloadDigest ||
		loc.EventReceiptDigest != entry.EventReceiptDigest || loc.PayloadReceiptDigest != entry.PayloadReceiptDigest ||
		loc.PrivacyClass != entry.PrivacyClass {
		return VerifiedRunEvent{}, fmt.Errorf("%w: returned locator does not match catalog entry", historycatalog.ErrCorrupt)
	}
	event, err := computerevent.DecodeHistoricEvent(rec.EventJSON)
	if err != nil {
		return VerifiedRunEvent{}, fmt.Errorf("%w: decode event: %v", historycatalog.ErrCorrupt, err)
	}
	eventDigest, err := event.Digest()
	if err != nil || eventDigest != entry.EventDigest {
		return VerifiedRunEvent{}, fmt.Errorf("%w: event canonical digest mismatch", historycatalog.ErrCorrupt)
	}
	if event.ComputerID != computerID || event.EventID != entry.EventID || string(event.EventKind) != entry.EventKind ||
		event.PrivacyClass != entry.PrivacyClass || event.PayloadCommitment != entry.PayloadDigest {
		return VerifiedRunEvent{}, fmt.Errorf("%w: event scope mismatch", historycatalog.ErrCorrupt)
	}
	verifier := GuestReceiptVerifier{ComputerID: computerID, Keys: keys}
	if err := verifier.VerifyHistoryReceipt(ctx, entry, rec.EventReceiptJSON); err != nil {
		return VerifiedRunEvent{}, fmt.Errorf("%w: event receipt: %v", historycatalog.ErrCorrupt, err)
	}
	if err := verifier.VerifyHistoryReceipt(ctx, entry, rec.PayloadReceiptJSON); err != nil {
		return VerifiedRunEvent{}, fmt.Errorf("%w: payload receipt: %v", historycatalog.ErrCorrupt, err)
	}
	// Length and commitment checked against the actual returned bytes too.
	for _, check := range []struct {
		name string
		raw  []byte
		kind string
	}{
		{"event", rec.EventJSON, "event"},
		{"payload", rec.PayloadEnvelope, "payload"},
	} {
		var receipt computerevent.Receipt
		raw := rec.EventReceiptJSON
		if check.kind == "payload" {
			raw = rec.PayloadReceiptJSON
		}
		if err := json.Unmarshal(raw, &receipt); err != nil {
			return VerifiedRunEvent{}, fmt.Errorf("%w: %s receipt: %v", historycatalog.ErrCorrupt, check.name, err)
		}
		if !receiptLengthMatches(receipt.KindFields["length"], len(check.raw)) {
			return VerifiedRunEvent{}, fmt.Errorf("%w: %s receipt length does not match returned bytes", historycatalog.ErrCorrupt, check.name)
		}
	}
	var eventReceipt computerevent.Receipt
	if err := json.Unmarshal(rec.EventReceiptJSON, &eventReceipt); err != nil {
		return VerifiedRunEvent{}, fmt.Errorf("%w: event receipt: %v", historycatalog.ErrCorrupt, err)
	}
	if eventReceipt.KindFields["request_commitment"] != event.RequestCommitment {
		return VerifiedRunEvent{}, fmt.Errorf("%w: event receipt commitment mismatch", historycatalog.ErrCorrupt)
	}
	plaintext := rec.PayloadEnvelope
	if event.PrivacyClass == "private" {
		md, err := computerevent.InspectPrivateArtifactEnvelope(rec.PayloadEnvelope)
		if err != nil {
			return VerifiedRunEvent{}, fmt.Errorf("%w: private envelope: %v", historycatalog.ErrCorrupt, err)
		}
		if md.ComputerID != computerID || md.EventID != event.EventID || md.MediaType != computerevent.ProjectionBatchMediaType {
			return VerifiedRunEvent{}, fmt.Errorf("%w: private envelope scope mismatch", historycatalog.ErrCorrupt)
		}
		plaintext, _, err = cipher.Decrypt(ctx, rec.PayloadEnvelope, computerID, event.EventID)
		if err != nil {
			return VerifiedRunEvent{}, fmt.Errorf("%w: decrypt private payload: %v", historycatalog.ErrCorrupt, err)
		}
	}
	batch, err := computerevent.DecodeProjectionBatch(plaintext)
	if err != nil {
		return VerifiedRunEvent{}, fmt.Errorf("%w: decode projection batch: %v", historycatalog.ErrCorrupt, err)
	}
	if batch.ComputerID != computerID || batch.EventID != event.EventID {
		return VerifiedRunEvent{}, fmt.Errorf("%w: projection batch scope mismatch", historycatalog.ErrCorrupt)
	}
	if batch.EventDigest != "" && batch.EventDigest != entry.EventDigest {
		return VerifiedRunEvent{}, fmt.Errorf("%w: projection batch event digest mismatch", historycatalog.ErrCorrupt)
	}
	var matched *types.EventRecord
	for _, op := range batch.Ops {
		if op.Kind != computerevent.ProjectionOpObject {
			continue
		}
		var obj objectgraph.Object
		if err := json.Unmarshal(op.Body, &obj); err != nil {
			continue
		}
		if obj.CanonicalID != entry.CanonicalID {
			continue
		}
		if shaHex(obj.Body) != entry.ContentSHA256 {
			return VerifiedRunEvent{}, fmt.Errorf("%w: object body digest does not match catalog entry", historycatalog.ErrCorrupt)
		}
		var record types.EventRecord
		if err := json.Unmarshal(obj.Body, &record); err != nil {
			return VerifiedRunEvent{}, fmt.Errorf("%w: decode run event: %v", historycatalog.ErrCorrupt, err)
		}
		if matched != nil && !sameRecord(*matched, record) {
			return VerifiedRunEvent{}, fmt.Errorf("%w: duplicate projection ops disagree for %s", historycatalog.ErrCorrupt, entry.CanonicalID)
		}
		cp := record
		matched = &cp
	}
	if matched == nil {
		return VerifiedRunEvent{}, fmt.Errorf("%w: projection batch has no object op for %s", historycatalog.ErrCorrupt, entry.CanonicalID)
	}
	if matched.Seq != entry.LogicalSeq || matched.StreamSeq != entry.StreamSeq {
		return VerifiedRunEvent{}, fmt.Errorf("%w: run event seq %d/%d does not match catalog %d/%d", historycatalog.ErrCorrupt, matched.Seq, matched.StreamSeq, entry.LogicalSeq, entry.StreamSeq)
	}
	if matched.OwnerID == "" {
		return VerifiedRunEvent{}, fmt.Errorf("%w: event lacks owner identity", historycatalog.ErrCorrupt)
	}
	if entry.LogicalEventID != "" && entry.LogicalEventID != matched.EventID {
		return VerifiedRunEvent{}, fmt.Errorf("%w: logical event id does not match catalog entry", historycatalog.ErrCorrupt)
	}
	if entry.LogicalKind != "" && entry.LogicalKind != string(matched.Kind) {
		return VerifiedRunEvent{}, fmt.Errorf("%w: logical event kind does not match catalog entry", historycatalog.ErrCorrupt)
	}
	if entry.LogicalEventID != "" && entry.TrajectoryID != matched.TrajectoryID {
		return VerifiedRunEvent{}, fmt.Errorf("%w: trajectory does not match catalog entry", historycatalog.ErrCorrupt)
	}
	if !entry.EventTimestamp.IsZero() && !entry.EventTimestamp.Equal(matched.Timestamp) {
		return VerifiedRunEvent{}, fmt.Errorf("%w: event timestamp does not match catalog entry", historycatalog.ErrCorrupt)
	}
	return VerifiedRunEvent{Event: *matched, Entry: entry, Ordinal: entry.Ordinal}, nil
}

func sameRecord(a, b types.EventRecord) bool {
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	return string(ab) == string(bb)
}

// VerifiedProjectionRecord is one host-verified projection-batch event whose
// signed pin receipts, encrypted payload and decrypted projection batch the
// guest has independently verified. The producer uses it to record catalog
// entries only from verified tape records; the reader uses VerifyRecord for a
// specific catalog entry.
type VerifiedProjectionRecord struct {
	Event              computerevent.Event
	Batch              computerevent.ProjectionBatch
	EventJSON          []byte
	PayloadEnvelope    []byte
	EventReceiptJSON   []byte
	PayloadReceiptJSON []byte
	Locator            historyarchive.Locator
}

// VerifyProjectionRecord verifies one opaque host record against its
// expected event digest and computer, both signed pin receipts, the private
// envelope, and the decrypted projection batch. It does not trust the host
// and never returns bytes that failed any digest, scope or signature check.
// A private sealed batch whose authenticated plaintext fails JSON syntax is
// returned as the zero-op unreadable stand-in, matching
// computerevent.resolveProjectionBatch's replay authority; a public broken
// payload or a parsed batch that fails validation remains ErrCorrupt.
func VerifyProjectionRecord(ctx context.Context, keys computerevent.KeyResolver, cipher *computerevent.PrivateArtifactCipher, computerID, wantEventDigest string, rec *historyarchive.VerifiedRecord) (VerifiedProjectionRecord, error) {
	if keys == nil || cipher == nil || rec == nil {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: keys, cipher and record are required", historycatalog.ErrCorrupt)
	}
	if computerID == "" || !computerevent.IsSHA256(wantEventDigest) {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: computer and event digest are required", historycatalog.ErrForbidden)
	}
	loc := rec.Locator
	if loc.ComputerID != computerID || loc.EventDigest != wantEventDigest || loc.TapeSeq == 0 || loc.OpIndex < 0 {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: returned locator does not match requested event", historycatalog.ErrCorrupt)
	}
	if shaHex(rec.EventJSON) != loc.EventDigest || shaHex(rec.PayloadEnvelope) != loc.PayloadDigest ||
		shaHex(rec.EventReceiptJSON) != loc.EventReceiptDigest || shaHex(rec.PayloadReceiptJSON) != loc.PayloadReceiptDigest {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: returned record digest does not match locator", historycatalog.ErrCorrupt)
	}
	event, err := computerevent.DecodeHistoricEvent(rec.EventJSON)
	if err != nil {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: decode event: %v", historycatalog.ErrCorrupt, err)
	}
	eventDigest, err := event.Digest()
	if err != nil || eventDigest != wantEventDigest {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: event canonical digest mismatch", historycatalog.ErrCorrupt)
	}
	if event.ComputerID != computerID || event.EventID != loc.EventID || string(event.EventKind) != loc.EventKind ||
		event.PrivacyClass != loc.PrivacyClass || event.PayloadCommitment != loc.PayloadDigest {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: event scope mismatch", historycatalog.ErrCorrupt)
	}
	proof := historycatalog.Entry{
		Ordinal:    historycatalog.OpOrdinal{TapeSeq: loc.TapeSeq, OpIndex: loc.OpIndex},
		LogicalSeq: int64(loc.TapeSeq), StreamSeq: int64(loc.TapeSeq), CanonicalID: loc.EventID,
		EventID: event.EventID, EventKind: string(event.EventKind),
		EventDigest: loc.EventDigest, PayloadDigest: loc.PayloadDigest,
		EventReceiptDigest: loc.EventReceiptDigest, PayloadReceiptDigest: loc.PayloadReceiptDigest,
		ContentSHA256: loc.EventDigest, PrivacyClass: event.PrivacyClass, OpaqueHandle: "opaqueHandleVerify0001",
	}
	verifier := GuestReceiptVerifier{ComputerID: computerID, Keys: keys}
	if err := verifier.VerifyHistoryReceipt(ctx, proof, rec.EventReceiptJSON); err != nil {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: event receipt: %v", historycatalog.ErrCorrupt, err)
	}
	if err := verifier.VerifyHistoryReceipt(ctx, proof, rec.PayloadReceiptJSON); err != nil {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: payload receipt: %v", historycatalog.ErrCorrupt, err)
	}
	var eventReceipt computerevent.Receipt
	if err := json.Unmarshal(rec.EventReceiptJSON, &eventReceipt); err != nil {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: decode event receipt: %v", historycatalog.ErrCorrupt, err)
	}
	if eventReceipt.KindFields["request_commitment"] != event.RequestCommitment {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: event receipt commitment mismatch", historycatalog.ErrCorrupt)
	}
	var payloadReceipt computerevent.Receipt
	if err := json.Unmarshal(rec.PayloadReceiptJSON, &payloadReceipt); err != nil {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: decode payload receipt: %v", historycatalog.ErrCorrupt, err)
	}
	if !receiptLengthMatches(eventReceipt.KindFields["length"], len(rec.EventJSON)) ||
		!receiptLengthMatches(payloadReceipt.KindFields["length"], len(rec.PayloadEnvelope)) {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: pin receipt length does not match returned bytes", historycatalog.ErrCorrupt)
	}
	plaintext := rec.PayloadEnvelope
	sealed := projectionPayloadSealed(event.PrivacyClass)
	if sealed {
		md, err := computerevent.InspectPrivateArtifactEnvelope(rec.PayloadEnvelope)
		if err != nil {
			return VerifiedProjectionRecord{}, fmt.Errorf("%w: private envelope: %v", historycatalog.ErrCorrupt, err)
		}
		if md.ComputerID != computerID || md.EventID != event.EventID || md.MediaType != computerevent.ProjectionBatchMediaType {
			return VerifiedProjectionRecord{}, fmt.Errorf("%w: private envelope scope mismatch", historycatalog.ErrCorrupt)
		}
		plaintext, _, err = cipher.Decrypt(ctx, rec.PayloadEnvelope, computerID, event.EventID)
		if err != nil {
			return VerifiedProjectionRecord{}, fmt.Errorf("%w: decrypt private payload: %v", historycatalog.ErrCorrupt, err)
		}
	}
	batch, err := computerevent.DecodeProjectionBatch(plaintext)
	if err != nil {
		var syntax *json.SyntaxError
		if sealed && errors.As(err, &syntax) {
			// Match computerevent resolveProjectionBatch's real replay
			// authority: only an authenticated private sealed projection
			// batch whose plaintext fails JSON syntax is the no-change
			// unreadable stand-in. A public payload or a batch that parses and
			// fails validation still fails closed below.
			return VerifiedProjectionRecord{
				Event: event,
				Batch: computerevent.ProjectionBatch{
					Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
					ComputerID: event.ComputerID, EventID: event.EventID,
					EventDigest: wantEventDigest, Unreadable: true,
				},
				EventJSON: rec.EventJSON, PayloadEnvelope: rec.PayloadEnvelope,
				EventReceiptJSON: rec.EventReceiptJSON, PayloadReceiptJSON: rec.PayloadReceiptJSON, Locator: loc,
			}, nil
		}
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: decode projection batch: %v", historycatalog.ErrCorrupt, err)
	}
	if batch.ComputerID != computerID || batch.EventID != event.EventID {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: projection batch scope mismatch", historycatalog.ErrCorrupt)
	}
	if batch.EventDigest == "" {
		batch.EventDigest = wantEventDigest
	} else if batch.EventDigest != wantEventDigest {
		return VerifiedProjectionRecord{}, fmt.Errorf("%w: projection batch event digest mismatch", historycatalog.ErrCorrupt)
	}
	return VerifiedProjectionRecord{
		Event: event, Batch: batch, EventJSON: rec.EventJSON, PayloadEnvelope: rec.PayloadEnvelope,
		EventReceiptJSON: rec.EventReceiptJSON, PayloadReceiptJSON: rec.PayloadReceiptJSON, Locator: loc,
	}, nil
}

// projectionPayloadSealed mirrors computerevent.resolveProjectionBatch's
// privacy normalization: empty and owner privacy are public; only private is
// sealed with the guest cipher.
func projectionPayloadSealed(privacy string) bool {
	privacy = strings.TrimSpace(privacy)
	if privacy == "" || privacy == "owner" {
		return false
	}
	return privacy == "private"
}

// VerifyProjectionRecordDigestsOnly verifies the event, both signed pin
// receipts and artifact digests of an unreadable sealed projection batch
// without requiring the envelope plaintext to parse. The producer records the
// step as unreadable so coverage refuses to claim absence through it.
func VerifyProjectionRecordDigestsOnly(ctx context.Context, keys computerevent.KeyResolver, computerID string, rec *historyarchive.VerifiedRecord) error {
	if keys == nil || rec == nil || computerID == "" {
		return fmt.Errorf("%w: keys, computer and record are required", historycatalog.ErrCorrupt)
	}
	loc := rec.Locator
	if loc.ComputerID != computerID || shaHex(rec.EventJSON) != loc.EventDigest || shaHex(rec.PayloadEnvelope) != loc.PayloadDigest ||
		shaHex(rec.EventReceiptJSON) != loc.EventReceiptDigest || shaHex(rec.PayloadReceiptJSON) != loc.PayloadReceiptDigest {
		return fmt.Errorf("%w: returned record digest does not match locator", historycatalog.ErrCorrupt)
	}
	event, err := computerevent.DecodeHistoricEvent(rec.EventJSON)
	if err != nil || event.ComputerID != computerID || event.EventID != loc.EventID {
		return fmt.Errorf("%w: event scope mismatch", historycatalog.ErrCorrupt)
	}
	proof := historycatalog.Entry{
		Ordinal:    historycatalog.OpOrdinal{TapeSeq: loc.TapeSeq, OpIndex: loc.OpIndex},
		LogicalSeq: int64(loc.TapeSeq), StreamSeq: int64(loc.TapeSeq), CanonicalID: loc.EventID,
		EventID: event.EventID, EventKind: string(event.EventKind),
		EventDigest: loc.EventDigest, PayloadDigest: loc.PayloadDigest,
		EventReceiptDigest: loc.EventReceiptDigest, PayloadReceiptDigest: loc.PayloadReceiptDigest,
		ContentSHA256: loc.EventDigest, PrivacyClass: event.PrivacyClass, OpaqueHandle: "opaqueHandleVerify0001",
	}
	verifier := GuestReceiptVerifier{ComputerID: computerID, Keys: keys}
	if err := verifier.VerifyHistoryReceipt(ctx, proof, rec.EventReceiptJSON); err != nil {
		return fmt.Errorf("%w: event receipt: %v", historycatalog.ErrCorrupt, err)
	}
	if err := verifier.VerifyHistoryReceipt(ctx, proof, rec.PayloadReceiptJSON); err != nil {
		return fmt.Errorf("%w: payload receipt: %v", historycatalog.ErrCorrupt, err)
	}
	return nil
}
