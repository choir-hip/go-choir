package historyread

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historyarchive"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list, written before implementation:
//   - miss events from either legacy table or fail legacy after/limit pagination;
//   - migrate a duplicate event twice or drop/rewrite conflicting duplicates;
//   - trust host bytes without re-verifying digests, receipts and decryption;
//   - return empty instead of refusing incomplete coverage, unavailable tape or corruption;
//   - serve another owner/computer or expose opaque handles/plaintext to the host index.

type runTestKeys struct {
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
	kid  string
}

func newRunTestKeys(t *testing.T) runTestKeys {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return runTestKeys{pub: pub, priv: priv, kid: "run-test-key"}
}

func (k runTestKeys) signing() computerevent.SigningKey {
	return computerevent.SigningKey{
		SignerRef:  computerevent.SignerRef{SignerDomain: "platform-control", KeyID: k.kid},
		PrivateKey: k.priv,
	}
}

func (k runTestKeys) ResolveReceiptKey(domain, computerID, keyID string, sequence uint64, issuedAt time.Time) (ed25519.PublicKey, error) {
	if domain != "platform-control" || keyID != k.kid {
		return nil, errors.New("unknown key")
	}
	return k.pub, nil
}

func testHex(c byte) string { return strings.Repeat(string(c), 64) }
func testSHA(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func runTestEvent(id, runID, ownerID string, seq, streamSeq int64, kind types.EventKind) types.EventRecord {
	return types.EventRecord{
		EventID: id, RunID: runID, OwnerID: ownerID, AgentID: "agent-1", TrajectoryID: "traj-1",
		Kind: kind, Seq: seq, StreamSeq: streamSeq,
		Timestamp: time.Date(2026, 12, 27, 12, 0, int(seq), 0, time.UTC),
		Payload:   json.RawMessage(`{"n":` + strconv.FormatInt(seq, 10) + `,"id":"` + id + `"}`),
	}
}

type runFixture struct {
	dir        string
	storePath  string
	root       string
	computerID string
	ownerID    string
	runID      string
	events     []types.EventRecord
	rows       []StoreEventRow
	keys       runTestKeys
	secret     []byte
	cipher     *computerevent.PrivateArtifactCipher
	index      *historyarchive.Index
	catalog    *historycatalog.Catalog
	archive    *historyarchive.Archive
	reader     *RunHistoryReader
	headSeq    uint64
	headDigest string
	recorded   []BoundRunEvent
}

// buildRunFixture builds a real production-schema store with events split
// across og_objects and choir_events plus one duplicate legacy row, then
// builds the corresponding sealed tape records (two ops in one batch for seq
// 3/4), host index, guest catalog and reader.
func buildRunFixture(t *testing.T) *runFixture {
	t.Helper()
	ctx := context.Background()
	_ = objectgraph.SetModeForTest(objectgraph.WriterGateObserve)
	dir := t.TempDir()
	storePath := filepath.Join(dir, "state.db")
	st, err := store.OpenFresh(storePath)
	if err != nil {
		t.Fatalf("open fresh store: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	events := []types.EventRecord{
		runTestEvent("ev-1", "run-1", "owner-1", 1, 10, types.EventRunStarted),
		runTestEvent("ev-2", "run-1", "owner-1", 2, 11, types.EventRunProgress),
		runTestEvent("ev-3", "run-1", "owner-1", 3, 12, types.EventRunProgress),
		runTestEvent("ev-4", "run-1", "owner-1", 4, 13, types.EventRunProgress),
		runTestEvent("ev-5", "run-1", "owner-1", 5, 14, types.EventRunCompleted),
	}
	now := "2026-12-27T12:00:00Z"
	db, err := sql.Open("sqlite", storePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO computer_event_projection_heads
		(computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, pending_transition_ref,
		 desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at)
		VALUES (?,?,?,?,?,NULL,?,?,?,?,?)`,
		"computer-1", 4, testHex('a'), testHex('a'), testHex('a'), testHex('b'), testHex('b'), 7, 129, now); err != nil {
		db.Close()
		t.Fatal(err)
	}
	bodyJSON := func(rec types.EventRecord) []byte {
		b, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	metaJSON := func(rec types.EventRecord) string {
		return `{"event_id":"` + rec.EventID + `","seq":` + strconv.FormatInt(rec.Seq, 10) + `,"stream_seq":` + strconv.FormatInt(rec.StreamSeq, 10) + `,"run_id":"` + rec.RunID + `","agent_id":"` + rec.AgentID + `","channel_id":"","trajectory_id":"` + rec.TrajectoryID + `","kind":"` + string(rec.Kind) + `","phase":"","timestamp":"` + rec.Timestamp.Format(time.RFC3339Nano) + `"}`
	}
	// og_objects legacy half: ev-1 and ev-2.
	for _, rec := range events[:2] {
		body := bodyJSON(rec)
		if _, err := db.Exec(`INSERT INTO og_objects
			(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, metadata, created_at, updated_at, tombstone, superseded_by)
			VALUES (?,?,?,?,?,?,?,?,?,0,'')`,
			"obj:choir.event:o:"+rec.EventID, "choir.event", "owner-1", "computer-1", "v1", testSHA(body), metaJSON(rec), now, now); err != nil {
			db.Close()
			t.Fatal(err)
		}
		var objID int64
		if err := db.QueryRow(`SELECT obj_id FROM og_objects WHERE canonical_id=?`, "obj:choir.event:o:"+rec.EventID).Scan(&objID); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO og_bodies(obj_id, body) VALUES (?,?)`, objID, body); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	insertChoir := func(rec types.EventRecord, tapeSeq, opIndex int64) {
		body := bodyJSON(rec)
		res, err := db.Exec(`INSERT INTO choir_events
			(tape_seq, op_index, canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, metadata, created_at, updated_at, tombstone, superseded_by, run_id, seq, stream_seq, trajectory_id, event_kind, event_phase)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,0,'',?,?,?,?,?,?)`,
			tapeSeq, opIndex, "obj:choir.event:o:"+rec.EventID, "choir.event", "owner-1", "computer-1", "v1", testSHA(body), metaJSON(rec), now, now, rec.RunID, rec.Seq, rec.StreamSeq, rec.TrajectoryID, string(rec.Kind), "execution")
		if err != nil {
			db.Close()
			t.Fatalf("insert choir_events: %v", err)
		}
		evID, _ := res.LastInsertId()
		if _, err := db.Exec(`INSERT INTO choir_event_bodies(ev_id, body) VALUES (?,?)`, evID, body); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	// choir_events half: ev-3 and ev-4 in one projection batch (tape seq 3,
	// op 0 and 1), ev-5 at tape seq 4, plus duplicate legacy ev-2 at a
	// different row in choir_events.
	insertChoir(events[2], 3, 0)
	insertChoir(events[3], 3, 1)
	insertChoir(events[4], 4, 0)
	insertChoir(events[1], 2, 0) // Same tape ordinal as the legacy copy of ev-2.
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(storePath + s)
	}
	keys := newRunTestKeys(t)
	root := filepath.Join(dir, "artifacts")
	secret := bytes.Repeat([]byte{8}, 32)
	ix, err := historyarchive.NewIndex(secret)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-1", bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	// Build legacy rows from the store's raw tables (not from events slice):
	// og rows assigned ordinals 1:0 and 2:0; choir rows use their stored tape
	// position.
	rawDB, err := sql.Open("sqlite", storePath)
	if err != nil {
		t.Fatal(err)
	}
	var legacyRows []StoreEventRow
	// og_objects rows.
	ogRows, err := rawDB.Query(`SELECT h.canonical_id, b.body FROM og_objects h JOIN og_bodies b ON b.obj_id=h.obj_id WHERE h.object_kind='choir.event' ORDER BY h.canonical_id`)
	if err != nil {
		t.Fatal(err)
	}
	var ogCanon []string
	var ogBodies [][]byte
	for ogRows.Next() {
		var cid string
		var body []byte
		if err := ogRows.Scan(&cid, &body); err != nil {
			t.Fatal(err)
		}
		ogCanon = append(ogCanon, cid)
		ogBodies = append(ogBodies, body)
	}
	ogRows.Close()
	for i := range ogCanon {
		var rec types.EventRecord
		if err := json.Unmarshal(ogBodies[i], &rec); err != nil {
			t.Fatal(err)
		}
		ordinal := historycatalog.OpOrdinal{TapeSeq: uint64(rec.Seq), OpIndex: 0}
		legacyRows = append(legacyRows, StoreEventRow{Source: SourceObjectGraph, CanonicalID: ogCanon[i], Ordinal: ordinal, Event: rec, ObjectBody: ogBodies[i]})
	}
	// choir_events rows.
	chRows, err := rawDB.Query(`SELECT h.canonical_id, h.tape_seq, h.op_index, b.body FROM choir_events h JOIN choir_event_bodies b ON b.ev_id=h.ev_id ORDER BY h.tape_seq, h.op_index`)
	if err != nil {
		t.Fatal(err)
	}
	for chRows.Next() {
		var cid string
		var tapeSeq, opIndex int64
		var body []byte
		if err := chRows.Scan(&cid, &tapeSeq, &opIndex, &body); err != nil {
			t.Fatal(err)
		}
		var rec types.EventRecord
		if err := json.Unmarshal(body, &rec); err != nil {
			t.Fatal(err)
		}
		legacyRows = append(legacyRows, StoreEventRow{Source: SourceEventTable, CanonicalID: cid, Ordinal: historycatalog.OpOrdinal{TapeSeq: uint64(tapeSeq), OpIndex: int(opIndex)}, Event: rec, ObjectBody: body})
	}
	chRows.Close()
	rawDB.Close()
	plan, err := PlanRunEventMigration("computer-1", "owner-1", "run-1", legacyRows)
	if err != nil {
		t.Fatalf("plan migration: %v", err)
	}
	if len(plan.Events) != 5 || plan.Duplicates != 1 || plan.DuplicatesBySource[SourceEventTable] != 1 || plan.KeptBySource[SourceObjectGraph] != 2 {
		t.Fatalf("plan = %+v", plan)
	}
	// Group planned events by tape sequence into projection batches.
	bySeq := map[uint64][]PlannedRunEvent{}
	for _, ev := range plan.Events {
		bySeq[ev.Ordinal.TapeSeq] = append(bySeq[ev.Ordinal.TapeSeq], ev)
	}
	seqs := []uint64{1, 2, 3, 4}
	bindings := map[string]TapeBinding{}
	var headDigest string
	app := tapestore.NewAppender(root)
	for _, seq := range seqs {
		group := bySeq[seq]
		eventID, err := computerevent.NewEventID()
		if err != nil {
			t.Fatal(err)
		}
		batch := computerevent.ProjectionBatch{
			Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
			ComputerID: "computer-1", EventID: eventID,
		}
		for _, ev := range group {
			obj := objectgraph.Object{
				CanonicalID: ev.CanonicalID, ObjectKind: "choir.event", OwnerID: "owner-1", ComputerID: "computer-1",
				ContentHash: testSHA(ev.ObjectBody), Body: ev.ObjectBody, Metadata: json.RawMessage(`{"run_id":"run-1"}`),
				CreatedAt: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC),
			}
			rawObj, err := json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
			batch.Ops = append(batch.Ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: ev.CanonicalID, Body: rawObj})
		}
		plaintext, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		envelope, _, err := cipher.Encrypt(ctx, "computer-1", eventID, computerevent.ProjectionBatchMediaType, "private", plaintext)
		if err != nil {
			t.Fatal(err)
		}
		event := computerevent.Event{
			SchemaVersion: computerevent.SchemaVersionV1, EventID: eventID, ComputerID: "computer-1",
			Sequence: seq, PreviousHead: computerevent.ZeroHead, EventKind: computerevent.EventProjectionBatchRecorded,
			OccurredAt: "2026-12-27T12:00:00Z", IdempotencyKey: "idem-" + eventID, RequestCommitment: testHex('a'),
			TrajectoryID: "traj-1", ActorProfile: "test-actor", AuthorityRef: "authority:test",
			ModelPolicyRefs: []string{}, InputArtifactRefs: []string{}, OutputArtifactRefs: []string{},
			PayloadCommitment: testSHA(envelope), PrivacyClass: "private",
			VerifierRefs: []string{}, ReducerVersion: computerevent.ReducerVersionV1,
			ExpectedDesiredEventHead: testHex('b'), ExpectedEffectiveEventHead: testHex('c'),
			ExpectedDesiredStateCommitment: testHex('d'), ExpectedEffectiveStateCommitment: testHex('e'),
		}
		eventJSON, err := event.CanonicalBytes()
		if err != nil {
			t.Fatal(err)
		}
		eventDigest := testSHA(eventJSON)
		payloadDigest := testSHA(envelope)
		eventReceipt, err := computerevent.NewSignedReceipt("PinReceipt", "corpusd", map[string]any{
			"computer_id": "computer-1", "artifact_digest": eventDigest,
			"media_type": "application/vnd.choir.computer-event+json", "length": len(eventJSON),
			"privacy_class": "private", "pin_namespace": computerevent.PinNamespaceEvent,
			"request_commitment": event.RequestCommitment,
		}, []computerevent.SigningKey{keys.signing()}, time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		eventReceiptJSON, err := eventReceipt.CanonicalBytes()
		if err != nil {
			t.Fatal(err)
		}
		payloadReceipt, err := computerevent.NewSignedReceipt("PinReceipt", "corpusd", map[string]any{
			"computer_id": "computer-1", "artifact_digest": payloadDigest,
			"media_type": computerevent.PrivateArtifactMediaType, "length": len(envelope),
			"privacy_class": "private", "pin_namespace": computerevent.PinNamespacePayload,
			"pin_intent_commitment": testHex('f'),
		}, []computerevent.SigningKey{keys.signing()}, time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		payloadReceiptJSON, err := payloadReceipt.CanonicalBytes()
		if err != nil {
			t.Fatal(err)
		}
		if err := app.Append("computer-1",
			tapestore.Item{NS: tapestore.NSEvent, Body: eventJSON},
			tapestore.Item{NS: tapestore.NSPayload, Body: envelope},
			tapestore.Item{NS: tapestore.NSReceipt, Body: eventReceiptJSON},
			tapestore.Item{NS: tapestore.NSReceipt, Body: payloadReceiptJSON},
		); err != nil {
			t.Fatal(err)
		}
		headDigest = eventDigest
		for i, ev := range group {
			loc := historyarchive.Locator{
				ComputerID: "computer-1", TapeSeq: seq, OpIndex: ev.Ordinal.OpIndex, EventID: eventID,
				EventKind: string(event.EventKind), EventDigest: eventDigest, PayloadDigest: payloadDigest,
				EventReceiptDigest: testSHA(eventReceiptJSON), PayloadReceiptDigest: testSHA(payloadReceiptJSON),
				MediaType: computerevent.PrivateArtifactMediaType, PlaintextMediaType: computerevent.ProjectionBatchMediaType,
				PrivacyClass: "private",
			}
			seed := historyarchive.Seed{
				ComputerID: "computer-1", IdentityKey: plan.Identity.Key(),
				Ordinal: historycatalog.OpOrdinal{TapeSeq: seq, OpIndex: ev.Ordinal.OpIndex}, Locator: loc,
			}
			token, err := ix.AddSeed(seed)
			if err != nil {
				t.Fatal(err)
			}
			bindings[ev.CanonicalID] = TapeBinding{
				Ordinal: ev.Ordinal, EventID: eventID, EventKind: string(event.EventKind),
				EventDigest: eventDigest, PayloadDigest: payloadDigest,
				EventReceiptDigest: testSHA(eventReceiptJSON), PayloadReceiptDigest: testSHA(payloadReceiptJSON),
				ContentSHA256: ev.ContentSHA256, PrivacyClass: "private", OpaqueHandle: token,
				EventReceiptJSON: eventReceiptJSON, PayloadReceiptJSON: payloadReceiptJSON,
			}
			_ = i
		}
	}
	if err := app.Seal("computer-1"); err != nil {
		t.Fatal(err)
	}
	bound, err := plan.Bind(bindings)
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	cat, err := historycatalog.Open(filepath.Join(dir, "guest-catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cat.Close() })
	auth := historycatalog.Authz{ComputerID: "computer-1", OwnerID: "owner-1", Capability: historycatalog.CapabilityRead}
	verifier := GuestReceiptVerifier{ComputerID: "computer-1", Keys: keys}
	for _, b := range bound {
		if err := cat.RecordEntryWithReceipts(ctx, auth, verifier, plan.Identity, b.Entry, b.EventReceiptJSON, b.PayloadReceiptJSON); err != nil {
			t.Fatalf("record entry %s: %v", b.Entry.CanonicalID, err)
		}
	}
	var firstReceipt, lastReceipt string
	for _, b := range bound {
		if firstReceipt == "" || b.Entry.LogicalSeq == 1 {
			firstReceipt = b.Entry.EventReceiptDigest
		}
		if b.Entry.LogicalSeq == 5 {
			lastReceipt = b.Entry.EventReceiptDigest
		}
	}
	if err := cat.RecordCoverage(ctx, auth, historycatalog.Coverage{
		Identity: plan.Identity, FromTapeSeq: 1, ToTapeSeq: 4, ThroughHeadSequence: 4, ThroughHeadDigest: headDigest,
		StartReceiptDigest: firstReceipt, EndReceiptDigest: lastReceipt, Verified: true,
	}); err != nil {
		t.Fatalf("record coverage: %v", err)
	}
	arch, err := historyarchive.NewArchive(tapestore.NewReader(root), ix, keys)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := NewRunHistoryReader(cat, arch, cipher, keys)
	if err != nil {
		t.Fatal(err)
	}
	return &runFixture{
		dir: dir, storePath: storePath, root: root, computerID: "computer-1", ownerID: "owner-1", runID: "run-1",
		events: events, rows: legacyRows, keys: keys, secret: secret, cipher: cipher, index: ix, catalog: cat,
		archive: arch, reader: reader, headSeq: 4, headDigest: headDigest, recorded: bound,
	}
}

func openFixtureStore(t *testing.T, f *runFixture) *store.Store {
	t.Helper()
	st, err := store.Open(f.storePath)
	if err != nil {
		t.Fatalf("open store for baseline: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestRunEventsArchiveReaderMatchesStorePaginationAndDuplicateMigration(t *testing.T) {
	ctx := context.Background()
	f := buildRunFixture(t)
	st := openFixtureStore(t, f)
	auth := historycatalog.Authz{ComputerID: f.computerID, OwnerID: f.ownerID, Capability: historycatalog.CapabilityRead}
	// Source store rows are unchanged by planning/building the archive.
	if got := len(f.rows); got != 6 {
		t.Fatalf("raw rows = %d, want 6 (two og, three choir, one duplicate)", got)
	}
	cases := []struct {
		after int64
		limit int
	}{
		{0, 100}, {0, 2}, {2, 2}, {4, 2}, {0, 1}, {1, 1}, {3, 10}, {5, 10}, {0, 1000}, {0, RunEventsDefaultLimit},
	}
	for _, tc := range cases {
		want, err := st.ListEventsAfter(ctx, f.runID, tc.after, tc.limit)
		if err != nil {
			t.Fatalf("store after=%d limit=%d: %v", tc.after, tc.limit, err)
		}
		got, err := f.reader.ReadRunEvents(ctx, auth, f.runID, tc.after, tc.limit, f.headSeq, f.headDigest)
		if err != nil {
			t.Fatalf("archive after=%d limit=%d: %v", tc.after, tc.limit, err)
		}
		if !reflect.DeepEqual(got.Events, want) {
			t.Fatalf("after=%d limit=%d mismatch:\narchive=%s\nstore  =%s", tc.after, tc.limit, mustJSON(got.Events), mustJSON(want))
		}
		// Handler next_after semantics: read one past limit to learn more.
		look, err := st.ListEventsAfter(ctx, f.runID, tc.after, tc.limit+1)
		if err != nil {
			t.Fatal(err)
		}
		wantNext := int64(0)
		if len(look) > tc.limit {
			wantNext = look[tc.limit-1].Seq
		}
		if got.NextAfter != wantNext {
			t.Fatalf("after=%d limit=%d next_after=%d want %d", tc.after, tc.limit, got.NextAfter, wantNext)
		}
	}
	// Paging like the trace export yields every event once in order.
	var paged []types.EventRecord
	var after int64
	for steps := 0; steps < 20; steps++ {
		page, err := f.reader.ReadRunEvents(ctx, auth, f.runID, after, 2, f.headSeq, f.headDigest)
		if err != nil {
			t.Fatal(err)
		}
		paged = append(paged, page.Events...)
		if page.NextAfter == 0 {
			break
		}
		after = page.NextAfter
	}
	if !reflect.DeepEqual(paged, f.events) {
		t.Fatalf("paged events = %s, want %s", mustJSON(paged), mustJSON(f.events))
	}
	// Wrong owner/computer is forbidden before any host lookup.
	for _, bad := range []historycatalog.Authz{
		{ComputerID: f.computerID, OwnerID: "owner-2", Capability: historycatalog.CapabilityRead},
		{ComputerID: "computer-2", OwnerID: f.ownerID, Capability: historycatalog.CapabilityRead},
		{ComputerID: f.computerID, OwnerID: f.ownerID, Capability: "history.write"},
	} {
		if _, err := f.reader.ReadRunEvents(ctx, bad, f.runID, 0, 10, f.headSeq, f.headDigest); !errors.Is(err, historycatalog.ErrForbidden) {
			t.Fatalf("auth %+v = %v", bad, err)
		}
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestRunEventsArchiveReaderRefusesIncompleteUnavailableAndCorrupt(t *testing.T) {
	ctx := context.Background()
	f := buildRunFixture(t)
	auth := historycatalog.Authz{ComputerID: f.computerID, OwnerID: f.ownerID, Capability: historycatalog.CapabilityRead}
	// Wrong head/lower head is an incomplete coverage refusal, never empty.
	if _, err := f.reader.ReadRunEvents(ctx, auth, f.runID, 0, 10, f.headSeq+1, f.headDigest); !errors.Is(err, historycatalog.ErrIncomplete) {
		t.Fatalf("head beyond coverage = %v", err)
	}
	if _, err := f.reader.ReadRunEvents(ctx, auth, f.runID, 0, 10, f.headSeq, testHex('9')); !errors.Is(err, historycatalog.ErrIncomplete) {
		t.Fatalf("wrong head digest = %v", err)
	}
	// Wrong cipher key cannot decrypt private payload.
	wrongCipher, err := computerevent.NewPrivateArtifactCipher("computer-1", bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	badReader, err := NewRunHistoryReader(f.catalog, f.archive, wrongCipher, f.keys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := badReader.ReadRunEvents(ctx, auth, f.runID, 0, 10, f.headSeq, f.headDigest); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("wrong cipher = %v", err)
	}
	// A host that returns a mutated record is refused.
	mutated := &mutatingLookup{inner: f.archive, mutate: func(r *historyarchive.VerifiedRecord) {
		r.EventJSON = append([]byte(nil), r.EventJSON...)
		r.EventJSON = bytes.Replace(r.EventJSON, []byte("private"), []byte("private"), 1)
		r.EventJSON[0] ^= 1
	}}
	badMutated, err := NewRunHistoryReader(f.catalog, mutated, f.cipher, f.keys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := badMutated.ReadRunEvents(ctx, auth, f.runID, 0, 10, f.headSeq, f.headDigest); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("mutated host record = %v", err)
	}
	// Missing tape directory is unavailable, not an empty page.
	missingRoot := t.TempDir()
	missingArch, err := historyarchive.NewArchive(tapestore.NewReader(missingRoot), f.index, f.keys)
	if err != nil {
		t.Fatal(err)
	}
	missingReader, err := NewRunHistoryReader(f.catalog, missingArch, f.cipher, f.keys)
	if err != nil {
		t.Fatal(err)
	}
	if page, err := missingReader.ReadRunEvents(ctx, auth, f.runID, 0, 10, f.headSeq, f.headDigest); err == nil || !errors.Is(err, historycatalog.ErrUnavailable) || len(page.Events) != 0 {
		t.Fatalf("missing tape = page %+v err %v", page, err)
	}
	// Verified coverage with no matching events past the end is a proven
	// empty page (absent), distinct from incomplete.
	empty, err := f.reader.ReadRunEvents(ctx, auth, f.runID, 100, 10, f.headSeq, f.headDigest)
	if err != nil || len(empty.Events) != 0 || empty.NextAfter != 0 {
		t.Fatalf("absent window = %+v err=%v", empty, err)
	}
}

type mutatingLookup struct {
	inner  HostLookup
	mutate func(*historyarchive.VerifiedRecord)
}

func (m *mutatingLookup) Lookup(ctx context.Context, computerID, token string) (*historyarchive.VerifiedRecord, error) {
	rec, err := m.inner.Lookup(ctx, computerID, token)
	if err != nil {
		return nil, err
	}
	cp := *rec
	m.mutate(&cp)
	return &cp, nil
}

func TestRunEventMigrationRefusesConflictingDuplicatesAndMissingBindings(t *testing.T) {
	ev := runTestEvent("ev-x", "run-x", "owner-x", 1, 5, types.EventRunStarted)
	body, _ := json.Marshal(ev)
	ord := historycatalog.OpOrdinal{TapeSeq: 1, OpIndex: 0}
	rows := []StoreEventRow{
		{Source: SourceEventTable, CanonicalID: "obj:choir.event:o:ev-x", Ordinal: ord, Event: ev, ObjectBody: body},
		{Source: SourceObjectGraph, CanonicalID: "obj:choir.event:o:ev-x", Ordinal: ord, Event: ev, ObjectBody: body},
	}
	plan, err := PlanRunEventMigration("computer-x", "owner-x", "run-x", rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Events) != 1 || plan.Duplicates != 1 || plan.KeptBySource[SourceObjectGraph] != 1 {
		t.Fatalf("plan = %+v", plan)
	}
	for _, otherOrd := range []historycatalog.OpOrdinal{{TapeSeq: 2}, {TapeSeq: 1, OpIndex: 1}} {
		dup := rows[0]
		dup.Ordinal = otherOrd
		if _, err := PlanRunEventMigration("computer-x", "owner-x", "run-x", append(rows, dup)); !errors.Is(err, ErrMigrationConflict) {
			t.Errorf("accepted contradictory ordinal %+v", otherOrd)
		}
	}
	// Conflicting duplicate body is refused, never dropped or rewritten.
	other := ev
	other.Payload = json.RawMessage(`{"n":99}`)
	otherBody, _ := json.Marshal(other)
	conflictRows := append(append([]StoreEventRow(nil), rows...), StoreEventRow{Source: SourceEventTable, CanonicalID: "obj:choir.event:o:ev-x", Ordinal: ord, Event: other, ObjectBody: otherBody})
	if _, err := PlanRunEventMigration("computer-x", "owner-x", "run-x", conflictRows); !errors.Is(err, ErrMigrationConflict) {
		t.Fatalf("conflicting duplicate = %v", err)
	}
	// Missing binding refuses migration.
	if _, err := plan.Bind(map[string]TapeBinding{}); !errors.Is(err, ErrMigrationConflict) {
		t.Fatalf("missing binding = %v", err)
	}
	// A binding whose receipt does not hash to its named digest is refused.
	bads := make([]historycatalog.OpOrdinal, 0)
	_ = bads
	_, err = plan.Bind(map[string]TapeBinding{
		"obj:choir.event:o:ev-x": {
			Ordinal: ord, EventID: "event-x", EventKind: "projection_batch_recorded",
			EventDigest: testHex('1'), PayloadDigest: testHex('2'), EventReceiptDigest: testHex('3'), PayloadReceiptDigest: testHex('4'),
			ContentSHA256: plan.Events[0].ContentSHA256, PrivacyClass: "private", OpaqueHandle: "opaqueHandleTokenValid0001",
			EventReceiptJSON: []byte("wrong"), PayloadReceiptJSON: []byte("wrong"),
		},
	})
	if !errors.Is(err, ErrMigrationConflict) {
		t.Fatalf("bad receipt binding = %v", err)
	}
}
