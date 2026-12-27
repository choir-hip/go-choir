package historyread

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historyarchive"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list, written before implementation for historyread corruption
// refusal (docs/problems/historyread-corruption-refusal-2026-12-27.md):
//   - malformed source records, canonicalization, digest, scope and stream
//     failures in the producer and backfill return plain errors and the
//     catch-up worker retries them forever as transient;
//   - a catalog known to contain an unreadable projection step returns
//     ErrIncomplete to readers and runtime paths silently fall back to the hot
//     store instead of visibly refusing;
//   - backfill with Batch nil does not classify a genuine private sealed
//     JSON-syntax-unreadable batch like computerevent replay authority and
//     either fails permanently or could fabricate coverage;
//   - a claimed unreadable record that replay authority would refuse (public
//     broken payload or valid parsed batch) is accepted from digest-only
//     checks and records an unreadable step;
//   - ordinary incomplete coverage and recovery after a restored host
//     index/tape stop working correctly.

type corruptionLookup struct {
	records map[string]*historyarchive.VerifiedRecord
	err     error
	empty   bool
}

func (l *corruptionLookup) Lookup(ctx context.Context, computerID, token string) (*historyarchive.VerifiedRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if l.err != nil {
		return nil, l.err
	}
	if l.empty {
		return nil, nil
	}
	rec, ok := l.records[token]
	if !ok {
		return nil, historyarchive.ErrNotFound
	}
	cp := *rec
	cp.EventJSON = append([]byte(nil), rec.EventJSON...)
	cp.PayloadEnvelope = append([]byte(nil), rec.PayloadEnvelope...)
	cp.EventReceiptJSON = append([]byte(nil), rec.EventReceiptJSON...)
	cp.PayloadReceiptJSON = append([]byte(nil), rec.PayloadReceiptJSON...)
	return &cp, nil
}

type corruptionFixture struct {
	t          *testing.T
	computerID string
	ownerID    string
	runID      string
	trajectory string
	agentID    string
	keys       runTestKeys
	cipher     *computerevent.PrivateArtifactCipher
	catalog    *historycatalog.Catalog
	lookup     *corruptionLookup
	recorder   *ProjectionRecorder
}

func newCorruptionFixture(t *testing.T) *corruptionFixture {
	t.Helper()
	keys := newRunTestKeys(t)
	cipher, err := computerevent.NewPrivateArtifactCipher("computer-1", bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := historycatalog.Open(filepath.Join(t.TempDir(), "history-catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = catalog.Close() })
	lookup := &corruptionLookup{records: map[string]*historyarchive.VerifiedRecord{}}
	recorder, err := NewProjectionRecorder(catalog, lookup, cipher, keys, "computer-1")
	if err != nil {
		t.Fatal(err)
	}
	return &corruptionFixture{
		t: t, computerID: "computer-1", ownerID: "owner-1", runID: "run-1",
		trajectory: "traj-1", agentID: "agent-1", keys: keys, cipher: cipher,
		catalog: catalog, lookup: lookup, recorder: recorder,
	}
}

func (f *corruptionFixture) reader() *RunHistoryReader {
	f.t.Helper()
	reader, err := NewRunHistoryReader(f.catalog, f.lookup, f.cipher, f.keys)
	if err != nil {
		f.t.Fatal(err)
	}
	return reader
}

func (f *corruptionFixture) auth() historycatalog.Authz {
	return historycatalog.Authz{ComputerID: f.computerID, OwnerID: f.ownerID, Capability: historycatalog.CapabilityRead}
}

type corruptionProjectionEvent struct {
	event     computerevent.Event
	eventJSON []byte
	digest    string
	host      *historyarchive.VerifiedRecord
	durable   computerevent.DurableEvent
	record    store.ProjectionHistoryRecord
	handle    string
}

func choirEventTestOp(t *testing.T, computerID, ownerID string, rec types.EventRecord) computerevent.ProjectionOp {
	t.Helper()
	body, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	obj := objectgraph.Object{
		CanonicalID: "obj:choir.event:o:" + rec.EventID,
		ObjectKind:  "choir.event",
		OwnerID:     ownerID,
		ComputerID:  computerID,
		ContentHash: testSHA(body),
		Body:        body,
		UpdatedAt:   rec.Timestamp,
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	return computerevent.ProjectionOp{
		Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: raw,
	}
}

// buildProjectionEvent builds one production-shaped projection_batch_recorded
// event with signed event-head and pin receipts. rawPlaintext, when non-nil,
// is sealed/used verbatim instead of a JSON projection batch.
func (f *corruptionFixture) buildProjectionEvent(seq uint64, prevHead, privacy string, ops []computerevent.ProjectionOp, rawPlaintext []byte) corruptionProjectionEvent {
	f.t.Helper()
	ctx := context.Background()
	eventID, err := computerevent.NewEventID()
	if err != nil {
		f.t.Fatal(err)
	}
	plaintext := rawPlaintext
	if plaintext == nil {
		batch := computerevent.ProjectionBatch{
			Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
			ComputerID: f.computerID, EventID: eventID, Ops: ops,
		}
		plaintext, err = json.Marshal(batch)
		if err != nil {
			f.t.Fatal(err)
		}
	}
	var envelope []byte
	if strings.TrimSpace(privacy) == "private" {
		envelope, _, err = f.cipher.Encrypt(ctx, f.computerID, eventID, computerevent.ProjectionBatchMediaType, "private", plaintext)
		if err != nil {
			f.t.Fatal(err)
		}
	} else {
		envelope = append([]byte(nil), plaintext...)
	}
	payloadDigest := testSHA(envelope)
	event := computerevent.Event{
		SchemaVersion: computerevent.SchemaVersionV1, EventID: eventID, ComputerID: f.computerID,
		Sequence: seq, PreviousHead: prevHead, EventKind: computerevent.EventProjectionBatchRecorded,
		OccurredAt: "2026-12-27T12:00:00Z", IdempotencyKey: "idem-" + eventID,
		RequestCommitment: testHex('a'), ActorProfile: "test-actor", AuthorityRef: "authority:test",
		ModelPolicyRefs: []string{}, InputArtifactRefs: []string{}, OutputArtifactRefs: []string{},
		PayloadCommitment: payloadDigest, PrivacyClass: privacy, VerifierRefs: []string{},
		ReducerVersion:           computerevent.ReducerVersionV1,
		ExpectedDesiredEventHead: testHex('b'), ExpectedEffectiveEventHead: testHex('c'),
		ExpectedDesiredStateCommitment: testHex('d'), ExpectedEffectiveStateCommitment: testHex('e'),
	}
	eventJSON, err := event.CanonicalBytes()
	if err != nil {
		f.t.Fatal(err)
	}
	digest := testSHA(eventJSON)
	issuedAt := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	eventReceipt, err := computerevent.NewSignedReceipt("PinReceipt", "corpusd", map[string]any{
		"computer_id": f.computerID, "artifact_digest": digest,
		"media_type": "application/vnd.choir.computer-event+json", "length": len(eventJSON),
		"privacy_class": "private", "pin_namespace": computerevent.PinNamespaceEvent,
		"request_commitment": event.RequestCommitment,
	}, []computerevent.SigningKey{f.keys.signing()}, issuedAt)
	if err != nil {
		f.t.Fatal(err)
	}
	eventReceiptJSON, err := eventReceipt.CanonicalBytes()
	if err != nil {
		f.t.Fatal(err)
	}
	payloadMedia := computerevent.ProjectionBatchMediaType
	if strings.TrimSpace(privacy) == "private" {
		payloadMedia = computerevent.PrivateArtifactMediaType
	}
	payloadReceipt, err := computerevent.NewSignedReceipt("PinReceipt", "corpusd", map[string]any{
		"computer_id": f.computerID, "artifact_digest": payloadDigest,
		"media_type": payloadMedia, "length": len(envelope),
		"privacy_class": privacy, "pin_namespace": computerevent.PinNamespacePayload,
		"pin_intent_commitment": testHex('f'),
	}, []computerevent.SigningKey{f.keys.signing()}, issuedAt)
	if err != nil {
		f.t.Fatal(err)
	}
	payloadReceiptJSON, err := payloadReceipt.CanonicalBytes()
	if err != nil {
		f.t.Fatal(err)
	}
	headReceipt, err := computerevent.NewSignedReceipt("EventHeadReceipt", "corpusd", map[string]any{
		"computer_id": f.computerID, "previous_head": prevHead, "event_digest": digest,
		"sequence": seq, "event_kind": string(event.EventKind),
		"request_commitment":  event.RequestCommitment,
		"pin_receipt_digests": []string{testSHA(eventReceiptJSON), testSHA(payloadReceiptJSON)},
		"desired_event_head":  event.ExpectedDesiredEventHead, "effective_event_head": event.ExpectedEffectiveEventHead,
		"pending_transition_ref":     "",
		"desired_state_commitment":   event.ExpectedDesiredStateCommitment,
		"effective_state_commitment": event.ExpectedEffectiveStateCommitment,
	}, []computerevent.SigningKey{f.keys.signing()}, issuedAt)
	if err != nil {
		f.t.Fatal(err)
	}
	headReceiptJSON, err := headReceipt.CanonicalBytes()
	if err != nil {
		f.t.Fatal(err)
	}
	loc := historyarchive.Locator{
		ComputerID: f.computerID, TapeSeq: seq, OpIndex: 0, EventID: eventID,
		EventKind: string(event.EventKind), EventDigest: digest, PayloadDigest: payloadDigest,
		EventReceiptDigest: testSHA(eventReceiptJSON), PayloadReceiptDigest: testSHA(payloadReceiptJSON),
		MediaType: payloadMedia, PlaintextMediaType: computerevent.ProjectionBatchMediaType,
		PrivacyClass: privacy,
	}
	handle, err := historyarchive.RecordHandle(digest)
	if err != nil {
		f.t.Fatal(err)
	}
	return corruptionProjectionEvent{
		event: event, eventJSON: eventJSON, digest: digest,
		host: &historyarchive.VerifiedRecord{
			Locator: loc, EventJSON: eventJSON, EventReceiptJSON: eventReceiptJSON,
			PayloadEnvelope: envelope, PayloadReceiptJSON: payloadReceiptJSON, PrivacyClass: privacy,
		},
		durable: computerevent.DurableEvent{
			Request: computerevent.CASRequest{Event: event, EventDigest: digest},
			Receipt: headReceipt,
		},
		record: store.ProjectionHistoryRecord{
			ComputerID: f.computerID, Sequence: seq, EventID: eventID, EventDigest: digest,
			EventKind: string(event.EventKind), PreviousHead: prevHead, PrivacyClass: privacy,
			PayloadCommitment: event.PayloadCommitment, EventJSON: eventJSON,
			EventHeadReceiptJSON: headReceiptJSON, Batch: nil,
		},
		handle: handle,
	}
}

func (f *corruptionFixture) pageSource(events ...corruptionProjectionEvent) BackfillSource {
	return funcBackfillSource(func(ctx context.Context, computerID string, after uint64, pageSize int) ([]computerevent.DurableEvent, error) {
		var out []computerevent.DurableEvent
		for _, ev := range events {
			if ev.event.Sequence > after {
				out = append(out, ev.durable)
			}
		}
		return out, nil
	})
}

type funcBackfillSource func(ctx context.Context, computerID string, afterSequence uint64, pageSize int) ([]computerevent.DurableEvent, error)

func (f funcBackfillSource) EventsPage(ctx context.Context, computerID string, afterSequence uint64, pageSize int) ([]computerevent.DurableEvent, error) {
	return f(ctx, computerID, afterSequence, pageSize)
}

func TestProjectionRecorderMalformedSourceErrorsArePermanent(t *testing.T) {
	ctx := context.Background()
	op := func(rec types.EventRecord) computerevent.ProjectionOp {
		return choirEventTestOp(t, "computer-1", "owner-1", rec)
	}
	validRec := runTestEvent("ev-1", "run-1", "owner-1", 1, 10, types.EventRunStarted)

	cases := []struct {
		name   string
		mutate func(*corruptionFixture, *corruptionProjectionEvent, *store.ProjectionHistoryRecord)
	}{
		{"computer mismatch", func(_ *corruptionFixture, _ *corruptionProjectionEvent, rec *store.ProjectionHistoryRecord) {
			rec.ComputerID = "computer-other"
		}},
		{"zero sequence", func(_ *corruptionFixture, _ *corruptionProjectionEvent, rec *store.ProjectionHistoryRecord) {
			rec.Sequence = 0
		}},
		{"invalid digest", func(_ *corruptionFixture, _ *corruptionProjectionEvent, rec *store.ProjectionHistoryRecord) {
			rec.EventDigest = "not-a-sha"
		}},
		{"decode event", func(_ *corruptionFixture, _ *corruptionProjectionEvent, rec *store.ProjectionHistoryRecord) {
			rec.EventJSON = []byte("{")
		}},
		{"digest mismatch", func(_ *corruptionFixture, _ *corruptionProjectionEvent, rec *store.ProjectionHistoryRecord) {
			rec.EventDigest = testHex('9')
		}},
		{"scope mismatch", func(_ *corruptionFixture, _ *corruptionProjectionEvent, rec *store.ProjectionHistoryRecord) {
			rec.EventID = "different-event-id"
		}},
		{"noncanonical event bytes", func(_ *corruptionFixture, _ *corruptionProjectionEvent, rec *store.ProjectionHistoryRecord) {
			rec.EventJSON = append([]byte(" "), rec.EventJSON...)
		}},
		{"malformed head receipt", func(_ *corruptionFixture, _ *corruptionProjectionEvent, rec *store.ProjectionHistoryRecord) {
			rec.EventHeadReceiptJSON = []byte("{")
		}},
		{"host lookup corrupt", func(fx *corruptionFixture, _ *corruptionProjectionEvent, _ *store.ProjectionHistoryRecord) {
			fx.lookup.err = fmt.Errorf("%w: host record damaged", historyarchive.ErrCorrupt)
		}},
		{"host lookup empty", func(fx *corruptionFixture, _ *corruptionProjectionEvent, _ *store.ProjectionHistoryRecord) {
			fx.lookup.empty = true
		}},
		{"host bytes mutated", func(_ *corruptionFixture, ev *corruptionProjectionEvent, _ *store.ProjectionHistoryRecord) {
			ev.host.EventJSON[0] ^= 1
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newCorruptionFixture(t)
			ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", []computerevent.ProjectionOp{op(validRec)}, nil)
			fx.lookup.records[ev.handle] = ev.host
			rec := ev.record
			tc.mutate(fx, &ev, &rec)
			err := fx.recorder.RecordProjectionHistory(ctx, rec)
			if err == nil || !errors.Is(err, historycatalog.ErrCorrupt) || !catchUpPermanent(err) {
				t.Fatalf("RecordProjectionHistory = %v, want permanent ErrCorrupt", err)
			}
			if _, found, lerr := fx.catalog.LastTapeStep(ctx, fx.computerID); lerr != nil || found {
				t.Fatalf("malformed record wrote catalog step: found=%v err=%v", found, lerr)
			}
		})
	}

	t.Run("invalid event canonicalization", func(t *testing.T) {
		fx := newCorruptionFixture(t)
		ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", []computerevent.ProjectionOp{op(validRec)}, nil)
		fx.lookup.records[ev.handle] = ev.host
		var bad computerevent.Event
		if err := json.Unmarshal(ev.eventJSON, &bad); err != nil {
			t.Fatal(err)
		}
		bad.SchemaVersion = 0
		raw, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		rec := ev.record
		rec.EventJSON = raw
		rec.EventDigest = testHex('1')
		err = fx.recorder.RecordProjectionHistory(ctx, rec)
		if err == nil || !errors.Is(err, historycatalog.ErrCorrupt) || !catchUpPermanent(err) {
			t.Fatalf("invalid event canonicalization = %v, want permanent ErrCorrupt", err)
		}
	})

	t.Run("invalid projection stream identity", func(t *testing.T) {
		fx := newCorruptionFixture(t)
		badRec := runTestEvent("ev-bad-stream", "-bad-run", "owner-1", 1, 10, types.EventRunStarted)
		ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", []computerevent.ProjectionOp{op(badRec)}, nil)
		fx.lookup.records[ev.handle] = ev.host
		err := fx.recorder.RecordProjectionHistory(ctx, ev.record)
		if err == nil || !errors.Is(err, historycatalog.ErrCorrupt) || !catchUpPermanent(err) {
			t.Fatalf("invalid stream identity = %v, want permanent ErrCorrupt", err)
		}
		if _, found, lerr := fx.catalog.LastTapeStep(ctx, fx.computerID); lerr != nil || found {
			t.Fatalf("invalid stream wrote catalog step: found=%v err=%v", found, lerr)
		}
	})

	t.Run("invalid catalog entry fields", func(t *testing.T) {
		fx := newCorruptionFixture(t)
		badRec := runTestEvent("ev-bad-seq", "run-1", "owner-1", -1, 10, types.EventRunStarted)
		ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", []computerevent.ProjectionOp{op(badRec)}, nil)
		fx.lookup.records[ev.handle] = ev.host
		err := fx.recorder.RecordProjectionHistory(ctx, ev.record)
		if err == nil || !errors.Is(err, historycatalog.ErrCorrupt) || !catchUpPermanent(err) {
			t.Fatalf("invalid entry fields = %v, want permanent ErrCorrupt", err)
		}
		if _, found, lerr := fx.catalog.LastTapeStep(ctx, fx.computerID); lerr != nil || found {
			t.Fatalf("invalid entry wrote catalog step: found=%v err=%v", found, lerr)
		}
	})
}

func TestBackfillMalformedSourceErrorsArePermanent(t *testing.T) {
	ctx := context.Background()
	validOp := func(t *testing.T) computerevent.ProjectionOp {
		return choirEventTestOp(t, "computer-1", "owner-1", runTestEvent("ev-1", "run-1", "owner-1", 1, 10, types.EventRunStarted))
	}

	cases := []struct {
		name   string
		target func(*corruptionFixture) (uint64, string, BackfillSource)
		want   error
	}{
		{
			name: "replay computer mismatch",
			target: func(fx *corruptionFixture) (uint64, string, BackfillSource) {
				ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", []computerevent.ProjectionOp{validOp(t)}, nil)
				ev.durable.Request.Event.ComputerID = "computer-other"
				return 1, ev.digest, fx.pageSource(ev)
			},
			want: historycatalog.ErrCorrupt,
		},
		{
			name: "replay sequence gap",
			target: func(fx *corruptionFixture) (uint64, string, BackfillSource) {
				ev := fx.buildProjectionEvent(2, computerevent.ZeroHead, "private", []computerevent.ProjectionOp{validOp(t)}, nil)
				return 2, testHex('e'), fx.pageSource(ev)
			},
			want: historycatalog.ErrCorrupt,
		},
		{
			name: "replay lineage mismatch",
			target: func(fx *corruptionFixture) (uint64, string, BackfillSource) {
				ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", []computerevent.ProjectionOp{validOp(t)}, nil)
				ev.durable.Request.Event.PreviousHead = testHex('9')
				return 1, ev.digest, fx.pageSource(ev)
			},
			want: historycatalog.ErrCorrupt,
		},
		{
			name: "replay canonicalization failure",
			target: func(fx *corruptionFixture) (uint64, string, BackfillSource) {
				return 1, testHex('e'), fx.pageSource(corruptionProjectionEvent{
					event: computerevent.Event{EventID: "not-a-uuid", ComputerID: "computer-1", Sequence: 1, PreviousHead: computerevent.ZeroHead},
					durable: computerevent.DurableEvent{Request: computerevent.CASRequest{
						Event: computerevent.Event{EventID: "not-a-uuid", ComputerID: "computer-1", Sequence: 1, PreviousHead: computerevent.ZeroHead},
					}},
				})
			},
			want: historycatalog.ErrCorrupt,
		},
		{
			name: "replay digest mismatch",
			target: func(fx *corruptionFixture) (uint64, string, BackfillSource) {
				ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", []computerevent.ProjectionOp{validOp(t)}, nil)
				ev.durable.Request.EventDigest = testHex('9')
				return 1, ev.digest, fx.pageSource(ev)
			},
			want: historycatalog.ErrCorrupt,
		},
		{
			name: "replay receipt canonicalization failure",
			target: func(fx *corruptionFixture) (uint64, string, BackfillSource) {
				ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", []computerevent.ProjectionOp{validOp(t)}, nil)
				ev.durable.Receipt = computerevent.Receipt{KindFields: map[string]any{"receipt_version": "reserved"}}
				return 1, ev.digest, fx.pageSource(ev)
			},
			want: historycatalog.ErrCorrupt,
		},
		{
			name: "empty replay page before target",
			target: func(fx *corruptionFixture) (uint64, string, BackfillSource) {
				return 1, testHex('e'), funcBackfillSource(func(context.Context, string, uint64, int) ([]computerevent.DurableEvent, error) {
					return nil, nil
				})
			},
			want: historycatalog.ErrCorrupt,
		},
		{
			name: "malformed replay page json",
			target: func(fx *corruptionFixture) (uint64, string, BackfillSource) {
				var page map[string]any
				syntaxErr := json.Unmarshal([]byte("{"), &page)
				if syntaxErr == nil {
					t.Fatal("expected json syntax error")
				}
				return 1, testHex('e'), funcBackfillSource(func(context.Context, string, uint64, int) ([]computerevent.DurableEvent, error) {
					return nil, fmt.Errorf("decode replay page: %w", syntaxErr)
				})
			},
			want: historycatalog.ErrCorrupt,
		},
		{
			name: "invalid target head digest",
			target: func(fx *corruptionFixture) (uint64, string, BackfillSource) {
				return 1, "not-a-sha", fx.pageSource()
			},
			want: historycatalog.ErrConflict,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newCorruptionFixture(t)
			targetSeq, targetHead, source := tc.target(fx)
			err := BackfillProjectionHistory(ctx, fx.catalog, fx.recorder, fx.computerID, source, targetSeq, targetHead)
			if err == nil || !errors.Is(err, tc.want) || !catchUpPermanent(err) {
				t.Fatalf("backfill = %v, want permanent %v", err, tc.want)
			}
			if _, found, lerr := fx.catalog.LastTapeStep(ctx, fx.computerID); lerr != nil || found {
				t.Fatalf("malformed backfill wrote catalog step: found=%v err=%v", found, lerr)
			}
		})
	}
}

func TestBackfillNilBatchUnreadableSealedBatchFailsClosedWithoutFabricatingCoverage(t *testing.T) {
	ctx := context.Background()
	fx := newCorruptionFixture(t)
	// Same shape as the paper's redaction-broken sealed projection batch:
	// private, authenticated envelope whose plaintext is not JSON syntax.
	ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", nil, []byte(`{"version":2,"ops":[)`))
	fx.lookup.records[ev.handle] = ev.host
	if err := BackfillProjectionHistory(ctx, fx.catalog, fx.recorder, fx.computerID, fx.pageSource(ev), 1, ev.digest); err != nil {
		t.Fatalf("backfill unreadable sealed batch with Batch nil: %v", err)
	}
	last, found, err := fx.catalog.LastTapeStep(ctx, fx.computerID)
	if err != nil || !found || last.Sequence != 1 || last.EventDigest != ev.digest || !last.Unreadable || last.OpCount != 0 {
		t.Fatalf("unreadable catalog step = %+v found=%v err=%v", last, found, err)
	}
	identity := historycatalog.LogicalIdentity{
		Kind: RunEventsKind, Schema: RunEventsSchema, ComputerID: fx.computerID,
		OwnerID: fx.ownerID, StreamKey: fx.runID,
	}
	if count, err := fx.catalog.EntryCount(ctx, identity); err != nil || count != 0 {
		t.Fatalf("unreadable batch fabricated entries: count=%d err=%v", count, err)
	}
	if err := fx.catalog.TapeCoverageStatus(ctx, fx.computerID, 1, ev.digest); !errors.Is(err, historycatalog.ErrIncomplete) {
		t.Fatalf("unreadable batch coverage = %v, want ErrIncomplete refusal", err)
	}
	reader := fx.reader()
	auth := fx.auth()
	calls := []struct {
		name string
		call func() error
	}{
		{"ReadRunEvents", func() error {
			_, err := reader.ReadRunEvents(ctx, auth, fx.runID, 0, 10, 1, ev.digest)
			return err
		}},
		{"ReadRunEventsOfKind", func() error {
			_, err := reader.ReadRunEventsOfKind(ctx, auth, fx.runID, string(types.EventRunStarted), 1, ev.digest)
			return err
		}},
		{"ReadTrajectoryEvents", func() error {
			_, err := reader.ReadTrajectoryEvents(ctx, auth, fx.trajectory, 10, 1, ev.digest)
			return err
		}},
		{"ReadOwnerEventsAfter", func() error {
			_, err := reader.ReadOwnerEventsAfter(ctx, auth, fx.ownerID, 0, 10, 1, ev.digest)
			return err
		}},
		{"ReadOwnerEventsNewest", func() error {
			_, err := reader.ReadOwnerEventsNewest(ctx, auth, fx.ownerID, 10, 1, ev.digest)
			return err
		}},
		{"ReadRunMemoryEntries", func() error {
			_, err := reader.ReadRunMemoryEntries(ctx, auth, fx.ownerID, fx.runID, 1, ev.digest)
			return err
		}},
		{"ReadRunMemoryEntriesForAgent", func() error {
			_, err := reader.ReadRunMemoryEntriesForAgent(ctx, auth, fx.ownerID, fx.agentID, nil, 1, ev.digest)
			return err
		}},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			if err == nil || !errors.Is(err, historycatalog.ErrCorrupt) || errors.Is(err, historycatalog.ErrIncomplete) {
				t.Fatalf("%s on known unreadable step = %v, want visible ErrCorrupt refusal", tc.name, err)
			}
		})
	}
}

func TestBackfillNilBatchRefusesPayloadsReplayAuthorityWouldNotTreatAsUnreadable(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		privacy   string
		plaintext []byte
	}{
		{"public broken payload", "public", []byte(`{"broken":)`)},
		{"private payload fails validation", "private", []byte(`{"version":2,"projector_version":2,"ops":[]}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newCorruptionFixture(t)
			ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, tc.privacy, nil, tc.plaintext)
			fx.lookup.records[ev.handle] = ev.host
			err := BackfillProjectionHistory(ctx, fx.catalog, fx.recorder, fx.computerID, fx.pageSource(ev), 1, ev.digest)
			if err == nil || !errors.Is(err, historycatalog.ErrCorrupt) || !catchUpPermanent(err) {
				t.Fatalf("backfill = %v, want permanent ErrCorrupt", err)
			}
			if _, found, lerr := fx.catalog.LastTapeStep(ctx, fx.computerID); lerr != nil || found {
				t.Fatalf("refused payload wrote catalog step: found=%v err=%v", found, lerr)
			}
		})
	}
}

func TestProjectionRecorderVerifiesClaimedUnreadableAgainstReplayAuthority(t *testing.T) {
	ctx := context.Background()
	validOp := choirEventTestOp(t, "computer-1", "owner-1", runTestEvent("ev-1", "run-1", "owner-1", 1, 10, types.EventRunStarted))

	t.Run("valid batch claimed unreadable is refused", func(t *testing.T) {
		fx := newCorruptionFixture(t)
		ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", []computerevent.ProjectionOp{validOp}, nil)
		fx.lookup.records[ev.handle] = ev.host
		rec := ev.record
		rec.Batch = &computerevent.ProjectionBatch{
			Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
			ComputerID: fx.computerID, EventID: ev.event.EventID, EventDigest: ev.digest, Unreadable: true,
		}
		err := fx.recorder.RecordProjectionHistory(ctx, rec)
		if err == nil || !errors.Is(err, historycatalog.ErrCorrupt) || !catchUpPermanent(err) {
			t.Fatalf("valid batch claimed unreadable = %v, want permanent ErrCorrupt", err)
		}
		if _, found, lerr := fx.catalog.LastTapeStep(ctx, fx.computerID); lerr != nil || found {
			t.Fatalf("claimed unreadable valid batch wrote catalog step: found=%v err=%v", found, lerr)
		}
	})

	t.Run("public broken payload claimed unreadable is refused", func(t *testing.T) {
		fx := newCorruptionFixture(t)
		ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "public", nil, []byte(`{"broken":)`))
		fx.lookup.records[ev.handle] = ev.host
		rec := ev.record
		rec.Batch = &computerevent.ProjectionBatch{
			Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
			ComputerID: fx.computerID, EventID: ev.event.EventID, EventDigest: ev.digest, Unreadable: true,
		}
		err := fx.recorder.RecordProjectionHistory(ctx, rec)
		if err == nil || !errors.Is(err, historycatalog.ErrCorrupt) || !catchUpPermanent(err) {
			t.Fatalf("public broken payload claimed unreadable = %v, want permanent ErrCorrupt", err)
		}
		if _, found, lerr := fx.catalog.LastTapeStep(ctx, fx.computerID); lerr != nil || found {
			t.Fatalf("public broken payload wrote catalog step: found=%v err=%v", found, lerr)
		}
	})

	t.Run("genuine private broken payload unreadable is recorded", func(t *testing.T) {
		fx := newCorruptionFixture(t)
		ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", nil, []byte(`{"version":2,"ops":[)`))
		fx.lookup.records[ev.handle] = ev.host
		rec := ev.record
		rec.Batch = &computerevent.ProjectionBatch{
			Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
			ComputerID: fx.computerID, EventID: ev.event.EventID, EventDigest: ev.digest, Unreadable: true,
		}
		if err := fx.recorder.RecordProjectionHistory(ctx, rec); err != nil {
			t.Fatalf("genuine unreadable batch with stand-in Batch: %v", err)
		}
		last, found, err := fx.catalog.LastTapeStep(ctx, fx.computerID)
		if err != nil || !found || !last.Unreadable || last.OpCount != 0 {
			t.Fatalf("genuine unreadable step = %+v found=%v err=%v", last, found, err)
		}
	})
}

func TestReaderKeepsOrdinaryIncompleteFallbackDistinctFromKnownCorruption(t *testing.T) {
	ctx := context.Background()
	fx := newCorruptionFixture(t)
	op := choirEventTestOp(t, "computer-1", "owner-1", runTestEvent("ev-1", "run-1", "owner-1", 1, 10, types.EventRunStarted))
	ev := fx.buildProjectionEvent(1, computerevent.ZeroHead, "private", []computerevent.ProjectionOp{op}, nil)
	fx.lookup.records[ev.handle] = ev.host
	if err := BackfillProjectionHistory(ctx, fx.catalog, fx.recorder, fx.computerID, fx.pageSource(ev), 1, ev.digest); err != nil {
		t.Fatalf("valid backfill: %v", err)
	}
	reader := fx.reader()
	auth := fx.auth()
	// Catalog behind the requested head remains ordinary incomplete coverage.
	if _, err := reader.ReadRunEvents(ctx, auth, fx.runID, 0, 10, 2, testHex('f')); !errors.Is(err, historycatalog.ErrIncomplete) || errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("behind-head read = %v, want ErrIncomplete only", err)
	}
	// A pre-run-memory catalog marker absence remains incomplete, not corrupt.
	raw, err := sql.Open("sqlite", fx.catalog.Path())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA busy_timeout=5000`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DELETE FROM history_catalog_meta WHERE key='run_memory_schema'`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadRunMemoryEntries(ctx, auth, fx.ownerID, fx.runID, 1, ev.digest); !errors.Is(err, historycatalog.ErrIncomplete) || errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("legacy run-memory read = %v, want ErrIncomplete only", err)
	}
}

func TestCatchUpWorkerPermanentErrorWaitsForWakeAndRecovers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		var permanent atomic.Bool
		permanent.Store(true)
		w := &CatchUpWorker{
			wake: make(chan struct{}, 1),
			logf: func(string, ...any) {},
			head: func(context.Context) (*computerevent.Head, error) {
				calls.Add(1)
				if permanent.Load() {
					return nil, fmt.Errorf("%w: malformed source record", historycatalog.ErrCorrupt)
				}
				return nil, nil
			},
		}
		if err := w.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		synctest.Wait()
		if got := calls.Load(); got != 1 {
			t.Fatalf("initial drain calls = %d, want 1", got)
		}
		time.Sleep(catchUpMaxBackoff * 4)
		synctest.Wait()
		if got := calls.Load(); got != 1 {
			t.Fatalf("permanent error retried as transient: calls=%d", got)
		}
		permanent.Store(false)
		w.NotifyProjectionHistory(store.ProjectionHistoryRecord{})
		synctest.Wait()
		if got := calls.Load(); got != 2 {
			t.Fatalf("new wake did not run recovery drain: calls=%d", got)
		}
	})
}

func TestPermanentFailureBeforeFirstStepRefusesFallback(t *testing.T) {
	fx := newCorruptionFixture(t)
	reader := fx.reader()
	w := &CatchUpWorker{catalog: fx.catalog, computerID: fx.computerID, wake: make(chan struct{}, 1), logf: func(string, ...any) {}}
	reader = reader.WithWorker(w)
	read := func() error {
		_, err := reader.ReadRunEvents(t.Context(), fx.auth(), fx.runID, 0, 10, 1, testHex('f'))
		return err
	}
	if err := read(); !errors.Is(err, historycatalog.ErrIncomplete) {
		t.Fatal(err)
	}
	fail := true
	w.head = func(context.Context) (*computerevent.Head, error) {
		if fail {
			return nil, historycatalog.ErrCorrupt
		}
		return nil, nil
	}
	drain := func() {
		synctest.Test(t, func(t *testing.T) {
			w.wake = make(chan struct{}, 1)
			if err := w.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			synctest.Wait()
		})
	}
	drain()
	if err := read(); !errors.Is(err, historycatalog.ErrCorrupt) || errors.Is(err, historycatalog.ErrIncomplete) {
		t.Fatalf("known bad source allowed fallback: %v", err)
	}
	if _, _, err := reader.ReadLatestActorRunMemoryEntries(t.Context(), fx.auth(), fx.ownerID, fx.computerID, "desk", "", 1, testHex('f')); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("carry masked failure: %v", err)
	}
	fail = false
	drain()
	if err := read(); !errors.Is(err, historycatalog.ErrIncomplete) {
		t.Fatalf("recovered source: %v", err)
	}
}
