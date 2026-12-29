package historyarchive

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

// Failure list, written before implementation:
//   - accept a tape record without verifying the signed event and payload pin receipts;
//   - return decrypted private payloads or store plaintext in the host index;
//   - accept a handle for another computer or a token naming a path/offset;
//   - silently return empty/unavailable for missing or corrupt tape;
//   - lose the opaque handle when a segment is sealed/rotated/cold-tiered;
//   - fail to rebuild a lost host index to identical handles.

type testKeys struct {
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
	kid  string
}

func newTestKeys(t *testing.T) testKeys {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return testKeys{pub: pub, priv: priv, kid: "test-key-1"}
}

func (k testKeys) signing() computerevent.SigningKey {
	return computerevent.SigningKey{
		SignerRef:  computerevent.SignerRef{SignerDomain: "platform-control", KeyID: k.kid},
		PrivateKey: k.priv,
	}
}

func (k testKeys) ResolveReceiptKey(domain, computerID, keyID string, sequence uint64, issuedAt time.Time) (ed25519.PublicKey, error) {
	if domain != "platform-control" || keyID != k.kid {
		return nil, errors.New("unknown key")
	}
	return k.pub, nil
}

func hex64s(c byte) string { return strings.Repeat(string(c), 64) }
func shaHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

const plaintextSecret = "PRIVATE-RUN-PAYLOAD-SECRET-MUST-STAY-ON-GUEST"

type builtRecord struct {
	Seed               Seed
	Entry              historycatalog.Entry
	EventJSON          []byte
	PayloadEnvelope    []byte
	EventReceiptJSON   []byte
	PayloadReceiptJSON []byte
	Token              string
	BatchPlaintext     []byte
	EventID            string
}

func buildTapeRecord(t *testing.T, root, computerID, ownerID string, seq int, keys testKeys, badSignature bool) builtRecord {
	t.Helper()
	ctx := context.Background()
	eventID, err := computerevent.NewEventID()
	if err != nil {
		t.Fatal(err)
	}
	batch := computerevent.ProjectionBatch{
		Version:          computerevent.ProjectionBatchV2,
		ProjectorVersion: computerevent.ProjectorVersionV2,
		ComputerID:       computerID,
		EventID:          eventID,
	}
	batch.Ops = []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpRunMemoryEntry,
		Body: json.RawMessage(`{"run_memory_entry_recorded":{"value":"` + plaintextSecret + `"}}`),
	}}
	plaintext, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := computerevent.NewPrivateArtifactCipher(computerID, bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	envelope, md, err := cipher.Encrypt(ctx, computerID, eventID, computerevent.ProjectionBatchMediaType, "private", plaintext)
	if err != nil {
		t.Fatal(err)
	}
	if md.ComputerID != computerID || md.EventID != eventID {
		t.Fatalf("metadata = %+v", md)
	}
	due := "2026-12-27T12:00:00Z"
	event := computerevent.Event{
		SchemaVersion:                    computerevent.SchemaVersionV1,
		EventID:                          eventID,
		ComputerID:                       computerID,
		Sequence:                         uint64(seq),
		PreviousHead:                     computerevent.ZeroHead,
		EventKind:                        computerevent.EventProjectionBatchRecorded,
		OccurredAt:                       due,
		IdempotencyKey:                   "idem-" + eventID,
		RequestCommitment:                hex64s('a'),
		TrajectoryID:                     "traj-1",
		ActorProfile:                     "test-actor",
		AuthorityRef:                     "authority:test",
		ModelPolicyRefs:                  []string{},
		InputArtifactRefs:                []string{},
		OutputArtifactRefs:               []string{},
		PayloadCommitment:                shaHex(envelope),
		PrivacyClass:                     "private",
		ProposedEffectRef:                "",
		DecisionRef:                      "",
		VerifierRefs:                     []string{},
		ReducerVersion:                   computerevent.ReducerVersionV1,
		ExpectedDesiredEventHead:         hex64s('b'),
		ExpectedEffectiveEventHead:       hex64s('c'),
		ExpectedPendingTransitionRef:     "",
		ExpectedDesiredStateCommitment:   hex64s('d'),
		ExpectedEffectiveStateCommitment: hex64s('e'),
	}
	eventJSON, err := event.CanonicalBytes()
	if err != nil {
		t.Fatal(err)
	}
	eventDigest := shaHex(eventJSON)
	payloadDigest := shaHex(envelope)
	pinCommitment := shaHex([]byte("pin-intent-" + eventID))
	pinKey := keys.signing()
	if badSignature {
		pinKey.PrivateKey = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{3}, ed25519.SeedSize))
	}
	eventReceipt, err := computerevent.NewSignedReceipt("PinReceipt", "corpusd", map[string]any{
		"computer_id":        computerID,
		"artifact_digest":    eventDigest,
		"media_type":         "application/vnd.choir.computer-event+json",
		"length":             len(eventJSON),
		"privacy_class":      "private",
		"pin_namespace":      computerevent.PinNamespaceEvent,
		"request_commitment": event.RequestCommitment,
	}, []computerevent.SigningKey{pinKey}, time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	eventReceiptJSON, err := eventReceipt.CanonicalBytes()
	if err != nil {
		t.Fatal(err)
	}
	payloadReceipt, err := computerevent.NewSignedReceipt("PinReceipt", "corpusd", map[string]any{
		"computer_id":           computerID,
		"artifact_digest":       payloadDigest,
		"media_type":            computerevent.PrivateArtifactMediaType,
		"length":                len(envelope),
		"privacy_class":         "private",
		"pin_namespace":         computerevent.PinNamespacePayload,
		"pin_intent_commitment": pinCommitment,
	}, []computerevent.SigningKey{pinKey}, time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	payloadReceiptJSON, err := payloadReceipt.CanonicalBytes()
	if err != nil {
		t.Fatal(err)
	}
	app := tapestore.NewAppender(root)
	if err := app.Append(computerID,
		tapestore.Item{NS: tapestore.NSEvent, Body: eventJSON},
		tapestore.Item{NS: tapestore.NSPayload, Body: envelope},
		tapestore.Item{NS: tapestore.NSReceipt, Body: eventReceiptJSON},
		tapestore.Item{NS: tapestore.NSReceipt, Body: payloadReceiptJSON},
	); err != nil {
		t.Fatal(err)
	}
	loc := Locator{
		ComputerID: computerID, TapeSeq: uint64(seq), OpIndex: 0, EventID: eventID, EventKind: string(event.EventKind),
		EventDigest: eventDigest, PayloadDigest: payloadDigest,
		EventReceiptDigest: shaHex(eventReceiptJSON), PayloadReceiptDigest: shaHex(payloadReceiptJSON),
		MediaType: computerevent.PrivateArtifactMediaType, PlaintextMediaType: computerevent.ProjectionBatchMediaType, PrivacyClass: "private",
	}
	identity := historycatalog.LogicalIdentity{Kind: "run_events", Schema: "choir.run_events.v1", ComputerID: computerID, OwnerID: ownerID, StreamKey: "run-1"}
	entry := historycatalog.Entry{
		Ordinal:    historycatalog.OpOrdinal{TapeSeq: uint64(seq), OpIndex: 0},
		LogicalSeq: int64(seq), CanonicalID: "obj:choir.event:o:" + eventID, EventID: eventID, EventKind: string(event.EventKind),
		EventDigest: eventDigest, PayloadDigest: payloadDigest,
		EventReceiptDigest: shaHex(eventReceiptJSON), PayloadReceiptDigest: shaHex(payloadReceiptJSON),
		ContentSHA256: shaHex([]byte("content-" + eventID)), PrivacyClass: "private",
		OpaqueHandle: "pending",
	}
	return builtRecord{
		Seed:  Seed{ComputerID: computerID, IdentityKey: identity.Key(), Ordinal: entry.Ordinal, Locator: loc},
		Entry: entry, EventJSON: eventJSON, PayloadEnvelope: envelope,
		EventReceiptJSON: eventReceiptJSON, PayloadReceiptJSON: payloadReceiptJSON,
		BatchPlaintext: plaintext, EventID: eventID,
	}
}

func TestHostLookupVerifiesReceiptsAndReturnsEncryptedPayloadOnly(t *testing.T) {
	ctx := context.Background()
	keys := newTestKeys(t)
	root := t.TempDir()
	rec := buildTapeRecord(t, root, "computer-1", "owner-1", 4, keys, false)
	secret := bytes.Repeat([]byte{4}, 32)
	ix, err := NewIndex(secret)
	if err != nil {
		t.Fatal(err)
	}
	token, err := ix.AddSeed(rec.Seed)
	if err != nil {
		t.Fatal(err)
	}
	rec.Entry.OpaqueHandle = token
	if err := rec.Entry.Validate(); err != nil {
		t.Fatal(err)
	}
	reader := tapestore.NewReader(root)
	arch, err := NewArchive(reader, ix, keys)
	if err != nil {
		t.Fatal(err)
	}
	got, err := arch.Lookup(ctx, "computer-1", token)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if !bytes.Equal(got.EventJSON, rec.EventJSON) || !bytes.Equal(got.PayloadEnvelope, rec.PayloadEnvelope) {
		t.Fatal("lookup returned different bytes")
	}
	if bytes.Contains(got.PayloadEnvelope, []byte(plaintextSecret)) {
		t.Fatal("host lookup decrypted or leaked private plaintext")
	}
	if got.Locator.EventDigest != shaHex(rec.EventJSON) || got.PrivacyClass != "private" {
		t.Fatalf("record = %+v", got)
	}
	// Cross-computer lookup is forbidden; unknown token is opaque not-found.
	if _, err := arch.Lookup(ctx, "computer-2", token); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-computer lookup = %v", err)
	}
	if _, err := arch.Lookup(ctx, "computer-1", strings.Repeat("A", 43)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown token = %v", err)
	}
	// Host index file stores only handles and host locators; no identity key
	// and no plaintext.
	indexPath := filepath.Join(t.TempDir(), "host-index.json")
	if err := ix.Save(indexPath); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), plaintextSecret) {
		t.Fatal("host index contains plaintext")
	}
	if strings.Contains(string(raw), "run_events") || strings.Contains(string(raw), "owner-1") {
		t.Fatal("host index retained logical identity/owner")
	}
}

func TestHostLookupRefusesBadSignatureMissingAndCorruptTape(t *testing.T) {
	ctx := context.Background()
	keys := newTestKeys(t)
	root := t.TempDir()
	bad := buildTapeRecord(t, root, "computer-bad", "owner-1", 1, keys, true)
	secret := bytes.Repeat([]byte{5}, 32)
	ix, err := NewIndex(secret)
	if err != nil {
		t.Fatal(err)
	}
	token, err := ix.AddSeed(bad.Seed)
	if err != nil {
		t.Fatal(err)
	}
	arch, err := NewArchive(tapestore.NewReader(root), ix, keys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := arch.Lookup(ctx, "computer-bad", token); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("bad signature lookup = %v", err)
	}
	// Missing tape: another computer with a locator but no files is unavailable.
	loc := bad.Seed.Locator
	loc.ComputerID = "computer-missing"
	seed := Seed{ComputerID: "computer-missing", IdentityKey: "run_events\x00x", Ordinal: bad.Seed.Ordinal, Locator: Locator{
		ComputerID: "computer-missing", TapeSeq: 1, OpIndex: 0, EventID: loc.EventID, EventKind: loc.EventKind,
		EventDigest: loc.EventDigest, PayloadDigest: loc.PayloadDigest,
		EventReceiptDigest: loc.EventReceiptDigest, PayloadReceiptDigest: loc.PayloadReceiptDigest,
		MediaType: loc.MediaType, PlaintextMediaType: loc.PlaintextMediaType, PrivacyClass: "private",
	}}
	missingToken, err := ix.AddSeed(seed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := arch.Lookup(ctx, "computer-missing", missingToken); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing tape lookup = %v", err)
	}
	// Cold store unavailable is a visible unavailable refusal.
	fake := fakeTape{err: tapestore.ErrColdStoreUnavailable}
	archCold, err := NewArchive(fake, ix, keys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := archCold.Lookup(ctx, "computer-bad", token); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("cold unavailable lookup = %v", err)
	}
}

type fakeTape struct{ err error }

func (f fakeTape) Read(string, tapestore.NS, string) ([]byte, tapestore.Source, error) {
	return nil, 0, f.err
}

func TestOpaqueHandleSurvivesSealingRotationAndLostIndexRebuild(t *testing.T) {
	ctx := context.Background()
	keys := newTestKeys(t)
	root := t.TempDir()
	rec1 := buildTapeRecord(t, root, "computer-1", "owner-1", 1, keys, false)
	// Seal segment 0 and append another record so a new segment is created.
	app := tapestore.NewAppender(root)
	if err := app.Append("computer-1", tapestore.Item{NS: tapestore.NSEvent, Body: rec1.EventJSON}); err != nil {
		t.Fatal(err)
	}
	if err := app.Seal("computer-1"); err != nil {
		t.Fatal(err)
	}
	rec2 := buildTapeRecord(t, root, "computer-1", "owner-1", 2, keys, false)
	secret := bytes.Repeat([]byte{6}, 32)
	seeds := []Seed{rec1.Seed, rec2.Seed}
	ix, err := RebuildIndex(secret, seeds)
	if err != nil {
		t.Fatal(err)
	}
	token1, err := DeriveOpaqueHandle(secret, "computer-1", rec1.Seed.IdentityKey, rec1.Seed.Ordinal)
	if err != nil {
		t.Fatal(err)
	}
	arch, err := NewArchive(tapestore.NewReader(root), ix, keys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := arch.Lookup(ctx, "computer-1", token1); err != nil {
		t.Fatalf("lookup after segment seal/rotation: %v", err)
	}
	// Save, lose, rebuild: same opaque handle and lookup.
	indexPath := filepath.Join(t.TempDir(), "index.json")
	if err := ix.Save(indexPath); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadIndex(indexPath, secret)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Len() != 2 {
		t.Fatalf("loaded len = %d", loaded.Len())
	}
	_ = os.Remove(indexPath)
	rebuilt, err := RebuildIndex(secret, seeds)
	if err != nil {
		t.Fatal(err)
	}
	token1Again, err := DeriveOpaqueHandle(secret, "computer-1", rec1.Seed.IdentityKey, rec1.Seed.Ordinal)
	if err != nil {
		t.Fatal(err)
	}
	if token1Again != token1 {
		t.Fatal("opaque handle changed across rebuild")
	}
	arch2, err := NewArchive(tapestore.NewReader(root), rebuilt, keys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := arch2.Lookup(ctx, "computer-1", token1Again); err != nil {
		t.Fatalf("lookup after index rebuild: %v", err)
	}
	if historycatalog.ValidOpaqueHandle(token1) == false {
		t.Fatal("token not opaque shape")
	}
	if strings.Contains(token1, "tape-seg") || strings.Contains(token1, "seg-") || strings.Contains(token1, "/") {
		t.Fatal("token leaks host vocabulary")
	}
}

func TestRecordHandleWithIncidentalSegmentText(t *testing.T) {
	const digest = "cfae45b07b37d6660818441b17ebaff00f8218ba3799b0b1e83e102ad1534987"
	token, err := RecordHandle(digest)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := RecordDigestFromHandle(token); !ok || got != digest {
		t.Fatal("record did not round trip")
	}
}
