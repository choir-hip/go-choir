package platform

// Failure list for EventsPage over archived receipts (receipt_archive.go),
// written before the code:
//
//	V1  snapshot.Scan / snapshot.ScanAll (the boot restore's candidate scan,
//	    planRestoreTarget, replay completeness, projection base) read from
//	    sequence 0; a hole that an archive row covers is read as damage and
//	    the scan fails, though every row it needs is in the table;
//	V2  the rows the page does return differ from the ones the unarchived
//	    chain gave (the credential epoch is the one most likely to drift);
//	V3  a sequence absent from the table and covered by no archive row (before
//	    a row, or between the last row and the head) is read as covered;
//	V4  coverage is decided one sequence at a time: a hole of 16.8 million
//	    sequences takes minutes, or the page query carries a placeholder each;
//	V5  an archive that leaves the hole a few sequences short passes.

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
)

// drillSnapshotSource is the snapshot.Source over the platform's own event
// service (the guest reads the same pages over HTTP).
type drillSnapshotSource struct{ d *drillComputer }

func (s drillSnapshotSource) EventsPage(ctx context.Context, id string, after uint64, size int) ([]computerevent.DurableEvent, error) {
	return s.d.artifacts.EventsPage(ctx, id, after, size)
}

func (s drillSnapshotSource) FetchPayload(_ context.Context, id, digest string) ([]byte, error) {
	return s.d.artifacts.FetchPayload(id, digest)
}

// replayArchiveDrill is a computer with two named snapshots and batches below,
// between and above them:
//
//	1 genesis, 2..7 mixed (batches 3, 6), snapshot A at 7, 8 snapshot_recorded
//	A, 9..14 mixed (batches 10, 13), snapshot B at 14, 15 snapshot_recorded B,
//	16..18 mixed.
func replayArchiveDrill(t *testing.T, id string) *drillComputer {
	t.Helper()
	d := newDrillComputer(t, id)
	d.appendEvent(computerevent.EventGenesisImported, "", nil)
	d.appendMixed(6, "pre")
	a := d.snapshot(2)
	d.appendSnapshotRecorded(a.Root)
	d.appendMixed(6, "mid")
	b := d.snapshot(2)
	d.appendSnapshotRecorded(b.Root)
	d.appendMixed(3, "post")
	if got := d.head().Sequence; got != 18 {
		t.Fatalf("drill head = %d, want 18", got)
	}
	return d
}

func replayArchiveOpts() ReceiptArchiveOptions {
	later := time.Now().Add(48 * time.Hour)
	return ReceiptArchiveOptions{MinAge: time.Hour, ChunkRows: 2, Now: func() time.Time { return later }}
}

func pageAll(t *testing.T, d *drillComputer, size int) []computerevent.DurableEvent {
	t.Helper()
	var out []computerevent.DurableEvent
	after := uint64(0)
	for {
		page, err := d.artifacts.EventsPage(context.Background(), d.id, after, size)
		if err != nil {
			t.Fatalf("page after %d: %v", after, err)
		}
		if len(page) == 0 {
			return out
		}
		out = append(out, page...)
		after = page[len(page)-1].Request.Event.Sequence
	}
}

// V1, V2, V4.
func TestEventsPageAndSnapshotScanWorkAcrossArchivedReceipts(t *testing.T) {
	d := replayArchiveDrill(t, "computer-replay-archived")
	ctx := context.Background()
	src := drillSnapshotSource{d}
	before := pageAll(t, d, 1024)
	if len(before) != 18 {
		t.Fatalf("%d events before the archive, want 18", len(before))
	}
	candBefore, err := snapshot.ScanAll(ctx, src, d.id, nil)
	if err != nil || len(candBefore) != 2 {
		t.Fatalf("scan before = %v, %v; want the two snapshots", candBefore, err)
	}

	cold := newFakeColdStore()
	rep, err := ArchiveAppendReceipts(ctx, d.store.db, cold, replayArchiveOpts())
	if err != nil || rep.Rows != 2 || rep.Chunks != 1 {
		t.Fatalf("archive = %+v, %v; want the batches 3 and 6 in one chunk", rep, err)
	}
	var kept []computerevent.DurableEvent
	for _, r := range before {
		if s := r.Request.Event.Sequence; s != 3 && s != 6 {
			kept = append(kept, r)
		}
	}
	// V2: one big page, small pages and a page that ends inside the hole give
	// the rows the unarchived chain gave, .
	for _, size := range []int{1024, 3, 1} {
		got := pageAll(t, d, size)
		if !reflect.DeepEqual(got, kept) {
			t.Fatalf("page size %d: %d events, want the %d kept ones (equal)", size, len(got), len(kept))
		}
	}
	// V1: the scan the boot restore runs reaches the same snapshots.
	for name, scan := range map[string]func(context.Context, snapshot.Source, string, func(computerevent.DurableEvent) bool) ([]snapshot.Candidate, error){"Scan": snapshot.Scan, "ScanAll": snapshot.ScanAll} {
		var visited []uint64
		got, err := scan(ctx, src, d.id, func(e computerevent.DurableEvent) bool {
			visited = append(visited, e.Request.Event.Sequence)
			return false
		})
		if err != nil || !reflect.DeepEqual(got, candBefore) {
			t.Fatalf("%s after the archive = %v, %v; want %v", name, got, err, candBefore)
		}
		if len(visited) != 16 || visited[0] != 1 || visited[len(visited)-1] != 18 {
			t.Fatalf("%s visited %v", name, visited)
		}
	}
	// The scan that stops at a target at or above the oldest root.
	var target uint64
	if _, err := snapshot.ScanAll(ctx, src, d.id, func(e computerevent.DurableEvent) bool {
		if e.Request.Event.Sequence == 14 {
			target = e.Request.Event.Sequence
			return true
		}
		return false
	}); err != nil || target != 14 {
		t.Fatalf("scan to the target = %d, %v", target, err)
	}
	// A page that starts at or above the oldest root does not read the archive.
	if page, err := d.artifacts.EventsPage(ctx, d.id, 7, 1024); err != nil || len(page) != 11 {
		t.Fatalf("tail page = %d events, %v", len(page), err)
	}
	// Rehydrating puts every row back; the pages are the original ones again.
	if _, err := RehydrateAppendReceipts(ctx, d.store.db, cold, ReceiptRehydrateOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := pageAll(t, d, 1024); !reflect.DeepEqual(got, before) {
		t.Fatalf("after the rehydrate %d events, want the original %d", len(got), len(before))
	}
}

// V3, V5.
func TestEventsPageStillRefusesAGapNoArchiveCovers(t *testing.T) {
	ctx := context.Background()
	t.Run("a row the archive does not cover, deleted", func(t *testing.T) {
		d := replayArchiveDrill(t, "computer-replay-gap-a")
		if _, err := ArchiveAppendReceipts(ctx, d.store.db, newFakeColdStore(), replayArchiveOpts()); err != nil {
			t.Fatal(err)
		}
		if _, err := d.store.db.Exec(`DELETE FROM computer_event_append_receipts WHERE computer_id=? AND sequence=2`, d.id); err != nil {
			t.Fatal(err)
		}
		if _, err := d.artifacts.EventsPage(ctx, d.id, 0, 1024); err == nil || !strings.Contains(err.Error(), "chain gap at sequence 2 ") {
			t.Fatalf("page over a deleted row below the archive = %v", err)
		}
		if _, err := snapshot.ScanAll(ctx, drillSnapshotSource{d}, d.id, nil); err == nil {
			t.Fatal("the scan passed over a deleted row")
		}
	})
	t.Run("a row just after the archive, deleted", func(t *testing.T) {
		d := replayArchiveDrill(t, "computer-replay-gap-b")
		if _, err := ArchiveAppendReceipts(ctx, d.store.db, newFakeColdStore(), replayArchiveOpts()); err != nil {
			t.Fatal(err)
		}
		if _, err := d.store.db.Exec(`DELETE FROM computer_event_append_receipts WHERE computer_id=? AND sequence=7`, d.id); err != nil {
			t.Fatal(err)
		}
		if _, err := d.artifacts.EventsPage(ctx, d.id, 0, 1024); err == nil || !strings.Contains(err.Error(), "chain gap at sequence 7 ") {
			t.Fatalf("page over a deleted row above the archive = %v", err)
		}
	})
	t.Run("the head row deleted", func(t *testing.T) {
		d := replayArchiveDrill(t, "computer-replay-gap-c")
		if _, err := ArchiveAppendReceipts(ctx, d.store.db, newFakeColdStore(), replayArchiveOpts()); err != nil {
			t.Fatal(err)
		}
		if _, err := d.store.db.Exec(`DELETE FROM computer_event_append_receipts WHERE computer_id=? AND sequence=18`, d.id); err != nil {
			t.Fatal(err)
		}
		if _, err := d.artifacts.EventsPage(ctx, d.id, 0, 1024); err == nil || !strings.Contains(err.Error(), "chain gap at sequence 18 ") {
			t.Fatalf("page over a deleted head row = %v", err)
		}
	})
}

// V4, V5: a hole of 16.8 million sequences is checked as an interval.
func TestEventsPageChecksAHugeArchivedHoleAsAnInterval(t *testing.T) {
	ctx := context.Background()
	const tail = 16_800_000
	setup := func(t *testing.T, id string, archives ...[2]int64) *EventArtifactService {
		store, root := openTestPlatformStore(t)
		service := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "platform-signing.key"))
		artifacts, err := NewEventArtifactService(service, platformTestKeyResolver{key: service.signingKey.Public})
		if err != nil {
			t.Fatal(err)
		}
		insertReplayTestChain(t, store, service, id, []uint64{1, tail - 1, tail}, tail)
		for _, a := range archives {
			if _, err := store.db.Exec(`INSERT INTO computer_event_receipt_archives (computer_id, min_seq, max_seq, row_count, s3_key, sha256, size_bytes, archived_at) VALUES (?,?,?,?,?,?,?,?)`,
				id, a[0], a[1], a[1]-a[0]+1, "k/"+id, strings.Repeat("a", 64), 1, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
		}
		return artifacts
	}
	t.Run("two touching archive rows cover it", func(t *testing.T) {
		a := setup(t, "computer-huge-ok", [2]int64{2, 9_000_000}, [2]int64{9_000_001, tail - 2})
		start := time.Now()
		page, err := a.EventsPage(ctx, "computer-huge-ok", 0, 100)
		if err != nil || !reflect.DeepEqual(replayPageSequences(page), []uint64{1, tail - 1, tail}) {
			t.Fatalf("page = %v, %v", replayPageSequences(page), err)
		}
		if d := time.Since(start); d > 20*time.Second {
			t.Fatalf("the page took %s", d)
		}
	})
	t.Run("a hole one short of the row", func(t *testing.T) {
		a := setup(t, "computer-huge-short", [2]int64{2, tail - 3})
		if _, err := a.EventsPage(ctx, "computer-huge-short", 0, 100); err == nil || !strings.Contains(err.Error(), "chain gap at sequence 16799998 ") {
			t.Fatalf("page = %v; want the first uncovered sequence", err)
		}
	})
	t.Run("an interval that starts late leaves the first sequences open", func(t *testing.T) {
		a := setup(t, "computer-huge-late", [2]int64{3, tail - 2})
		if _, err := a.EventsPage(ctx, "computer-huge-late", 0, 100); err == nil || !strings.Contains(err.Error(), "chain gap at sequence 2 ") {
			t.Fatalf("page = %v; want a gap at 2", err)
		}
	})
	t.Run("two rows with a seam between", func(t *testing.T) {
		a := setup(t, "computer-huge-seam", [2]int64{2, 9_000_000}, [2]int64{9_000_002, tail - 2})
		if _, err := a.EventsPage(ctx, "computer-huge-seam", 0, 100); err == nil || !strings.Contains(err.Error(), "chain gap at sequence 9000001 ") {
			t.Fatalf("page = %v; want a gap at 9000001", err)
		}
	})
}

// insertReplayTestChainKinds is insertReplayTestChain with the event kind of
// some sequences chosen.
func insertReplayTestChainKinds(t *testing.T, platformStore *Store, service *Service, computerID string, sequences []uint64, headSequence uint64, kinds map[uint64]computerevent.EventKind) {
	t.Helper()
	now := time.Date(2026, 10, 9, 2, 0, 0, 0, time.UTC)
	for _, sequence := range sequences {
		eventID, err := computerevent.NewEventID()
		if err != nil {
			t.Fatal(err)
		}
		kind := computerevent.EventVerificationRecorded
		if k, ok := kinds[sequence]; ok {
			kind = k
		}
		event := computerevent.Event{
			SchemaVersion: computerevent.SchemaVersionV1, EventID: eventID, ComputerID: computerID,
			Sequence: sequence, PreviousHead: platformTestDigest('b'), EventKind: kind,
			OccurredAt: now.Format(time.RFC3339Nano), IdempotencyKey: fmt.Sprintf("replay-%d", sequence), RequestCommitment: platformTestDigest('c'),
			TrajectoryID: "trajectory-replay", CapsuleID: "capsule-replay", ActorProfile: "engineering",
			AuthorityRef: "guest-core:self-development-verifier", OutputArtifactRefs: []string{"artifact:sha256:" + platformTestDigest('a')},
			PayloadCommitment: platformTestDigest('a'), PrivacyClass: "public", ReducerVersion: computerevent.ReducerVersionV1,
			ExpectedDesiredEventHead: platformTestDigest('b'), ExpectedEffectiveEventHead: platformTestDigest('b'),
			ExpectedDesiredStateCommitment: platformTestDigest('f'), ExpectedEffectiveStateCommitment: platformTestDigest('f'),
		}
		rawEvent, err := event.CanonicalBytes()
		if err != nil {
			t.Fatal(err)
		}
		eventDigest := computerevent.DigestBytes(rawEvent)
		if err := service.writeBlob(filepath.Join("sha256", "computer-event", eventDigest), rawEvent); err != nil {
			t.Fatal(err)
		}
		insertTestAppendReceipt(t, platformStore.db, computerID, event.IdempotencyKey, platformTestDigest('c'), sequence, string(event.EventKind), eventDigest, platformTestDigest('d'), nil, now)
	}
	if _, err := platformStore.db.Exec(`INSERT INTO computer_event_heads (computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, desired_state_commitment, effective_state_commitment, pending_transition_ref, reducer_version, credential_revocation_epoch, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		computerID, headSequence, platformTestDigest('1'), platformTestDigest('1'), platformTestDigest('1'), platformTestDigest('f'), platformTestDigest('f'), nil, computerevent.ReducerVersionV1, 0, now, now); err != nil {
		t.Fatal(err)
	}
}

// V2: the credential epoch counts the key_revoked rows at or below the page's
// start (the table keeps every one: they are never archived), so a page that
// starts after an archived hole, and the pages across it, carry the epoch the
// unarchived chain carried.
func TestEventsPageCredentialEpochIsExactAcrossAnArchivedHole(t *testing.T) {
	store, root := openTestPlatformStore(t)
	service := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "platform-signing.key"))
	artifacts, err := NewEventArtifactService(service, platformTestKeyResolver{key: service.signingKey.Public})
	if err != nil {
		t.Fatal(err)
	}
	const id = "computer-replay-epoch"
	insertReplayTestChainKinds(t, store, service, id, []uint64{1, 2, 3, 10, 11}, 11, map[uint64]computerevent.EventKind{2: computerevent.EventKeyRevoked, 11: computerevent.EventKeyRevoked})
	if _, err := store.db.Exec(`INSERT INTO computer_event_receipt_archives (computer_id, min_seq, max_seq, row_count, s3_key, sha256, size_bytes, archived_at) VALUES (?,?,?,?,?,?,?,?)`,
		id, 4, 9, 6, "k/"+id, strings.Repeat("a", 64), 1, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	epochs := func(after uint64, size int) map[uint64]uint64 {
		page, err := artifacts.EventsPage(context.Background(), id, after, size)
		if err != nil {
			t.Fatalf("page after %d: %v", after, err)
		}
		out := map[uint64]uint64{}
		for _, r := range page {
			out[r.Request.Event.Sequence] = r.Request.Next.CredentialRevocationEpoch
		}
		return out
	}
	for _, tc := range []struct {
		after uint64
		size  int
		want  map[uint64]uint64
	}{
		{0, 100, map[uint64]uint64{1: 0, 2: 1, 3: 1, 10: 1, 11: 2}},
		{3, 100, map[uint64]uint64{10: 1, 11: 2}},
		{5, 1, map[uint64]uint64{10: 1}},
		{9, 100, map[uint64]uint64{10: 1, 11: 2}},
	} {
		if got := epochs(tc.after, tc.size); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("epochs after %d (page %d) = %v, want %v", tc.after, tc.size, got, tc.want)
		}
	}
}
