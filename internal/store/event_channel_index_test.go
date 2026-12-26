package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// ListAcknowledgedEventsByChannel read up to 10,000 choir.event rows, decoded
// and sorted them on every System1 ask, story record read, act gate and
// disclosure tap (74.87 MB of live heap, 6.75%, on the boot+49m Paper,
// 2026-12-26). It is now answered from an in-memory index of each channel's
// window (event_channel_index.go). Ways the index can fail, written before the
// code:
//
//	C1  an event written on a channel is not seen, by any write path (direct
//	    PutObject or batch, the tape's interceptor and finalize, a projected
//	    op, a telemetry seal);
//	C2  a replaced event shows its old value, or one moved off the channel
//	    stays;
//	C3  a tombstoned event differs from the query (which lists it);
//	C4  a hard-deleted event stays;
//	C5  a retired event stays;
//	C6  a note is lost: the watch overflows, the vocabulary migration writes
//	    with its own SQL, a restore/Reopen swaps the state file;
//	C7  the order differs: ties break by StreamSeq, then by the query's own
//	    order (updated_at DESC, rowid DESC);
//	C8  the window differs past its size: a new event must evict the oldest by
//	    updated_at, a removal in a full window must backfill, an older write
//	    must not enter;
//	C9  the limit differs (the oldest limit events);
//	C10 another owner's event is returned, or the owner filter runs before the
//	    window (the window is over all owners);
//	C11 a caller that changes what it got changes a later read;
//	C12 a cached answer skips the object graph's read gate;
//	C13 a canceled context or a closed store is answered from memory;
//	C14 a read with no write since the last one reads the channel again;
//	C15 concurrent writers and readers race, or a read misses a write that
//	    returned before it began;
//	C16 an undecodable row no longer fails the read, or poisons it for good;
//	C17 a new writer of og_objects appears and nobody decides what the index
//	    does about it;
//	C18 EventRecord gains a reference field that the copy would alias.

// listChannelScan is ListAcknowledgedEventsByChannel as it was before the
// index, over the explicit recency order (updated_at DESC, obj_id DESC): the
// oracle. The scoped read itself is tested in internal/objectgraph.
func (s *Store) listChannelScan(ctx context.Context, ownerID, channelID string, limit int) ([]types.EventRecord, error) {
	s.beforeEventRead(ctx)
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.ogReader().ListObjectsByMetadataNewestWithRowID(ctx, string(ogKindEvent), "$.channel_id", channelID, s.eventChannels.windowSize())
	if err != nil {
		return nil, fmt.Errorf("query events by channel: %w", err)
	}
	var events []types.EventRecord
	for _, row := range rows {
		var rec types.EventRecord
		if err := ogDecode(row.Object, &rec); err != nil {
			return nil, err
		}
		if rec.OwnerID != ownerID {
			continue
		}
		events = append(events, rec)
	}
	sort.SliceStable(events, func(i, j int) bool {
		if !events[i].Timestamp.Equal(events[j].Timestamp) {
			return events[i].Timestamp.Before(events[j].Timestamp)
		}
		return events[i].StreamSeq < events[j].StreamSeq
	})
	if len(events) > limit {
		events = events[:limit]
	}
	return events, nil
}

var channelTestBase = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

type channelEventSpec struct {
	owner, channel string
	at             time.Time // the record's timestamp
	updated        time.Time // the row's updated_at (zero: at)
	stream         int64
	note           string
	tomb           bool
}

// channelEventObject builds the choir.event row of spec; id, when set, is
// the canonical id it replaces.
func channelEventObject(t testing.TB, id string, spec channelEventSpec) objectgraph.Object {
	t.Helper()
	rec := &types.EventRecord{
		EventID: "ev-" + spec.note, OwnerID: spec.owner, ChannelID: spec.channel, Kind: types.EventSystem1Judgment,
		Seq: spec.stream, StreamSeq: spec.stream, Timestamp: spec.at,
		Payload: json.RawMessage(fmt.Sprintf(`{"note":%q}`, spec.note)),
	}
	updated := spec.updated
	if updated.IsZero() {
		updated = spec.at
	}
	obj, err := buildEventObject(rec, updated)
	if err != nil {
		t.Fatal(err)
	}
	if id != "" {
		obj.CanonicalID = id
	}
	obj.Tombstone = spec.tomb
	return obj
}

func putChannelEvents(t testing.TB, s *Store, objs ...objectgraph.Object) {
	t.Helper()
	if err := s.ogStore.PutBatch(context.Background(), objectgraph.Batch{Objects: objs}); err != nil {
		t.Fatal(err)
	}
}

// checkChannelMatchesScan compares the index with the scan for every owner,
// channel and limit given, and returns the unlimited read of the first pair.
func checkChannelMatchesScan(t testing.TB, s *Store, owners, channels []string, limits ...int) []types.EventRecord {
	t.Helper()
	ctx := context.Background()
	if len(limits) == 0 {
		limits = []int{1, 3, 100000, 0}
	}
	var first []types.EventRecord
	for _, owner := range owners {
		for _, channel := range channels {
			for _, limit := range limits {
				want, wantErr := s.listChannelScan(ctx, owner, channel, limit)
				got, gotErr := s.ListAcknowledgedEventsByChannel(ctx, owner, channel, limit)
				if (wantErr == nil) != (gotErr == nil) {
					t.Fatalf("%s %s limit %d: scan err %v, index err %v", owner, channel, limit, wantErr, gotErr)
				}
				if (want == nil) != (got == nil) {
					t.Fatalf("%s %s limit %d: scan nil %v, index nil %v", owner, channel, limit, want == nil, got == nil)
				}
				wantJSON, _ := json.Marshal(want)
				gotJSON, _ := json.Marshal(got)
				if string(wantJSON) != string(gotJSON) {
					t.Fatalf("%s %s limit %d:\n index %s\n  scan %s", owner, channel, limit, notes(got), notes(want))
				}
				if first == nil && owner == owners[0] && channel == channels[0] && limit >= 100000 {
					first = got
				}
			}
		}
	}
	return first
}

func notes(events []types.EventRecord) string {
	var b strings.Builder
	for _, e := range events {
		fmt.Fprintf(&b, "%s@%s/%d ", e.EventID, e.Timestamp.Format("05.000"), e.StreamSeq)
	}
	return b.String()
}

var (
	channelOwners = []string{"owner-a", "owner-b"}
	channelNames  = []string{"system1:c1", "disclosure:c1", "trust-breaker:c1", "system1:other"}
)

// C1-C4, C7-C10: random writes, replacements, moves, tombstones and deletes
// against a small window, compared with the scan after every step.
func TestEventChannelIndexParityUnderRandomWrites(t *testing.T) {
	ctx := context.Background()
	for _, window := range []int{7, 13, 10000} {
		t.Run(fmt.Sprintf("window%d", window), func(t *testing.T) {
			s := openTestStore(t)
			s.eventChannels.window = window
			rng := rand.New(rand.NewSource(int64(window)))
			var ids []string
			channel := func() string {
				if rng.Intn(10) == 0 {
					return ""
				}
				return channelNames[rng.Intn(len(channelNames))]
			}
			spec := func(step, i int) channelEventSpec {
				// Few distinct instants and stream numbers, so ties are common.
				at := channelTestBase.Add(time.Duration(rng.Intn(12)) * 500 * time.Millisecond)
				sp := channelEventSpec{owner: channelOwners[rng.Intn(2)], channel: channel(), at: at, stream: int64(rng.Intn(4)), note: fmt.Sprintf("s%d-%d", step, i)}
				if rng.Intn(4) == 0 {
					sp.updated = channelTestBase.Add(time.Duration(rng.Intn(12)) * time.Second)
				}
				return sp
			}
			checkChannelMatchesScan(t, s, channelOwners, channelNames)
			for step := 0; step < 220; step++ {
				switch op := rng.Intn(10); {
				case op < 5 || len(ids) == 0:
					var batch []objectgraph.Object
					for i := 0; i <= rng.Intn(3); i++ {
						obj := channelEventObject(t, "", spec(step, i))
						batch = append(batch, obj)
						ids = append(ids, obj.CanonicalID)
					}
					putChannelEvents(t, s, batch...)
				case op < 7:
					sp := spec(step, 0)
					sp.tomb = rng.Intn(4) == 0
					if err := s.ogStore.PutObject(ctx, channelEventObject(t, ids[rng.Intn(len(ids))], sp)); err != nil {
						t.Fatal(err)
					}
				case op < 9:
					n := rng.Intn(len(ids))
					if err := s.ogStore.DeleteObject(ctx, ids[n]); err != nil {
						t.Fatal(err)
					}
					ids = append(ids[:n], ids[n+1:]...)
				default: // several writes between two reads
					var batch []objectgraph.Object
					for i := 0; i < 5; i++ {
						obj := channelEventObject(t, "", spec(step, 100+i))
						batch = append(batch, obj)
						ids = append(ids, obj.CanonicalID)
					}
					putChannelEvents(t, s, batch...)
				}
				if rng.Intn(3) == 0 {
					continue // leave the notes to pile up
				}
				checkChannelMatchesScan(t, s, channelOwners, channelNames)
			}
			checkChannelMatchesScan(t, s, channelOwners, channelNames)
		})
	}
}

// C7: equal timestamps and stream numbers keep the query's order.
func TestEventChannelIndexTiesKeepTheQueryOrder(t *testing.T) {
	s := openTestStore(t)
	var objs []objectgraph.Object
	for i := 0; i < 8; i++ {
		objs = append(objs, channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase, stream: 1, note: fmt.Sprintf("t%d", i)}))
	}
	putChannelEvents(t, s, objs...)
	checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1])
	// A later insert into the same tie group, and one updated later.
	putChannelEvents(t, s, channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase, stream: 1, note: "late"}),
		channelEventObject(t, objs[2].CanonicalID, channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase, updated: channelTestBase.Add(time.Second), stream: 1, note: "t2-bumped"}))
	checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1])
}

// C8 at its edges, with no read between the writes and with one.
func TestEventChannelIndexWindowTruncation(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	s.eventChannels.window = 5
	owners, chans := []string{"owner-a"}, []string{"system1:c1"}
	mk := func(i int, note string) objectgraph.Object {
		return channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase.Add(time.Duration(i) * time.Second), stream: int64(i), note: note})
	}
	var objs []objectgraph.Object
	for i := 10; i < 15; i++ {
		objs = append(objs, mk(i, fmt.Sprintf("o%d", i)))
	}
	putChannelEvents(t, s, objs...)
	checkChannelMatchesScan(t, s, owners, chans) // exactly full, not truncated
	// An older write into a full window stays out.
	older := mk(1, "older")
	putChannelEvents(t, s, older)
	if got := checkChannelMatchesScan(t, s, owners, chans); len(got) != 5 || got[0].EventID != "ev-o10" {
		t.Fatalf("older write entered the window: %s", notes(got))
	}
	// A newer write evicts the oldest.
	putChannelEvents(t, s, mk(20, "newer"))
	if got := checkChannelMatchesScan(t, s, owners, chans); got[0].EventID != "ev-o11" || got[len(got)-1].EventID != "ev-newer" {
		t.Fatalf("newer write did not evict the oldest: %s", notes(got))
	}
	// Deleting inside the full window backfills the next older row.
	if err := s.ogStore.DeleteObject(ctx, objs[3].CanonicalID); err != nil {
		t.Fatal(err)
	}
	if got := checkChannelMatchesScan(t, s, owners, chans); len(got) != 5 || got[0].EventID != "ev-o10" {
		t.Fatalf("no backfill after a delete: %s", notes(got))
	}
	// A row whose updated_at falls below the window leaves it.
	bumped := channelEventObject(t, objs[4].CanonicalID, channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase, stream: 0, note: "o14-old"})
	putChannelEvents(t, s, bumped)
	checkChannelMatchesScan(t, s, owners, chans)
	// A row moving to another channel backfills too.
	moved := channelEventObject(t, objs[2].CanonicalID, channelEventSpec{owner: "owner-a", channel: "system1:elsewhere", at: channelTestBase.Add(12 * time.Second), stream: 12, note: "o12-moved"})
	putChannelEvents(t, s, moved)
	checkChannelMatchesScan(t, s, owners, []string{"system1:c1", "system1:elsewhere"})
}

// C10: the window is over every owner, then the owner filter applies.
func TestEventChannelIndexWindowIsOverAllOwners(t *testing.T) {
	s := openTestStore(t)
	s.eventChannels.window = 4
	var objs []objectgraph.Object
	for i := 0; i < 8; i++ {
		owner := "owner-a"
		if i >= 4 {
			owner = "owner-b"
		}
		objs = append(objs, channelEventObject(t, "", channelEventSpec{owner: owner, channel: "system1:c1", at: channelTestBase.Add(time.Duration(i) * time.Second), stream: int64(i), note: fmt.Sprint(i)}))
	}
	putChannelEvents(t, s, objs...)
	checkChannelMatchesScan(t, s, channelOwners, []string{"system1:c1"})
	got, err := s.ListAcknowledgedEventsByChannel(context.Background(), "owner-a", "system1:c1", 10)
	if err != nil || got != nil {
		t.Fatalf("owner-a is outside the window: %s %v", notes(got), err)
	}
}

// C6: more notes than the watch holds.
func TestEventChannelIndexAfterWatchOverflow(t *testing.T) {
	s := openTestStore(t)
	putChannelEvents(t, s, channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase, stream: 1, note: "first"}))
	checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1], 100000)
	var batch []objectgraph.Object
	for i := 0; i < 4500; i++ {
		ch := "system1:c1"
		if i%3 != 0 {
			ch = "other:c1"
		}
		batch = append(batch, channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: ch, at: channelTestBase.Add(time.Duration(i) * time.Millisecond), stream: int64(i + 2), note: fmt.Sprintf("o%d", i)}))
	}
	putChannelEvents(t, s, batch...)
	checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1], 100000)
}

// C14: a read with no write since the last reads nothing again, and a write
// of one event reads only that row.
func TestEventChannelIndexReadsOnlyWhatChanged(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	var batch []objectgraph.Object
	for i := 0; i < 50; i++ {
		batch = append(batch, channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase.Add(time.Duration(i) * time.Second), stream: int64(i), note: fmt.Sprint(i)}))
	}
	putChannelEvents(t, s, batch...)
	read := func() {
		if got, err := s.ListAcknowledgedEventsByChannel(ctx, "owner-a", "system1:c1", 100000); err != nil || len(got) < 50 {
			t.Fatalf("read %d, %v", len(got), err)
		}
	}
	read()
	read()
	read()
	if loads := s.eventChannels.loads.Load(); loads != 1 {
		t.Fatalf("loads = %d, want 1", loads)
	}
	// One new event on the channel and many elsewhere: one row read.
	more := []objectgraph.Object{channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase.Add(time.Hour), stream: 100, note: "new"})}
	for i := 0; i < 30; i++ {
		more = append(more, channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "noise", at: channelTestBase.Add(time.Duration(i) * time.Second), stream: int64(200 + i), note: fmt.Sprintf("n%d", i)}))
	}
	putChannelEvents(t, s, more...)
	before := s.eventChannels.rereads.Load()
	read()
	if loads, rereads := s.eventChannels.loads.Load(), s.eventChannels.rereads.Load()-before; loads != 1 || rereads != 1 {
		t.Fatalf("loads %d rows read %d, want 1 and 1", loads, rereads)
	}
}

// C11: what a caller does to its answer never reaches the index, not even by
// appending to a payload.
func TestEventChannelIndexReturnsCopies(t *testing.T) {
	s := openTestStore(t)
	putChannelEvents(t, s,
		channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase, stream: 1, note: "one"}),
		channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase.Add(time.Second), stream: 2, note: "two"}))
	got := checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1], 100000)
	next := got[1].Payload
	want := string(next)
	// An append to one payload must not reach its neighbour in the buffer.
	_ = append(got[0].Payload, []byte("overrun")...)
	if string(next) != want {
		t.Fatalf("an append to one payload changed the next: %s", next)
	}
	for i := range got {
		for j := range got[i].Payload {
			got[i].Payload[j] = 'x'
		}
		got[i].OwnerID, got[i].EventID = "changed", "changed"
	}
	got[0], got[1] = got[1], got[0]
	checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1], 100000)
}

// C18.
func TestEventRecordHasNoOtherReferenceFields(t *testing.T) {
	typ := reflect.TypeOf(types.EventRecord{})
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		switch f.Type.Kind() {
		case reflect.String, reflect.Int64:
		case reflect.Struct: // time.Time: an immutable *Location
			if f.Type != reflect.TypeOf(time.Time{}) {
				t.Errorf("field %s: struct %s: does the channel index copy it?", f.Name, f.Type)
			}
		case reflect.Slice:
			if f.Name != "Payload" {
				t.Errorf("field %s is a slice: the channel index must copy it", f.Name)
			}
		default:
			t.Errorf("field %s has kind %s: the channel index must copy it", f.Name, f.Type.Kind())
		}
	}
}

// C12, C13.
func TestEventChannelIndexReadGateCancelAndClose(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	putChannelEvents(t, s, channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase, stream: 1, note: "one"}))
	checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1], 10) // hydrate
	for _, reader := range []objectgraph.Writer{objectgraph.Writer("desk:research"), objectgraph.Writer("desk:texture"), objectgraph.WriterStore, objectgraph.WriterOwner} {
		rctx := objectgraph.WithReader(ctx, reader)
		_, wantErr := s.listChannelScan(rctx, "owner-a", "system1:c1", 10)
		_, gotErr := s.ListAcknowledgedEventsByChannel(rctx, "owner-a", "system1:c1", 10)
		if (wantErr == nil) != (gotErr == nil) {
			t.Fatalf("read gate as %s: scan %v, index %v", reader, wantErr, gotErr)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.ListAcknowledgedEventsByChannel(canceled, "owner-a", "system1:c1", 10); err == nil {
		t.Fatal("a canceled context was answered from the index")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ListAcknowledgedEventsByChannel(ctx, "owner-a", "system1:c1", 10); err == nil {
		t.Fatalf("a closed store answered from its index: %s", notes(got))
	}
}

// C6: a restore or base install swaps the state file under the Store.
func TestEventChannelIndexFollowsReopenOntoAnotherFile(t *testing.T) {
	s := openTestStore(t)
	ev := func(note string, i int) objectgraph.Object {
		return channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase.Add(time.Duration(i) * time.Second), stream: int64(i), note: note})
	}
	putChannelEvents(t, s, ev("old", 1))
	checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1])
	otherPath := filepath.Join(t.TempDir(), "runtime.db")
	other, err := Open(otherPath)
	if err != nil {
		t.Fatal(err)
	}
	putChannelEvents(t, other, ev("b", 2), ev("c", 3))
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Reopen(otherPath); err != nil {
		t.Fatal(err)
	}
	if got := checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1]); len(got) != 2 || got[0].EventID != "ev-b" {
		t.Fatalf("after reopen: %s", notes(got))
	}
	putChannelEvents(t, s, ev("d", 4))
	if got := checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1]); len(got) != 3 {
		t.Fatalf("write after reopen: %s", notes(got))
	}
}

// C6: the vocabulary migration writes og_objects with its own SQL.
func TestEventChannelIndexAfterVocabularyMigrationSQL(t *testing.T) {
	s := openTestStore(t)
	a := channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase, stream: 1, note: "a"})
	putChannelEvents(t, s, a, channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase, stream: 2, note: "b"}))
	checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1])
	row := &ogObjectRow{canonicalID: a.CanonicalID, kind: string(ogKindEvent), dropped: true}
	if err := s.applyOGMigration(context.Background(), []*ogObjectRow{row}, nil); err != nil {
		t.Fatal(err)
	}
	if got := checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1]); len(got) != 1 {
		t.Fatalf("after the migration dropped an event: %s", notes(got))
	}
}

// C16.
func TestEventChannelIndexUndecodableRow(t *testing.T) {
	s := openTestStore(t)
	good := channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase, stream: 1, note: "good"})
	putChannelEvents(t, s, good)
	checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1])
	bad := channelEventObject(t, "", channelEventSpec{owner: "owner-b", channel: "system1:c1", at: channelTestBase, stream: 2, note: "bad"})
	bad.Body = []byte(`{"seq":"not a number"}`)
	putChannelEvents(t, s, bad)
	checkChannelMatchesScan(t, s, channelOwners, channelNames[:1]) // both fail
	checkChannelMatchesScan(t, s, channelOwners, channelNames[:1]) // and again
	putChannelEvents(t, s, channelEventObject(t, bad.CanonicalID, channelEventSpec{owner: "owner-b", channel: "system1:c1", at: channelTestBase, stream: 2, note: "fixed"}))
	checkChannelMatchesScan(t, s, channelOwners, channelNames[:1])
}

func appendChannelEvent(t testing.TB, s *Store, kind types.EventKind, owner, channel, note string, at time.Time) {
	t.Helper()
	rec := &types.EventRecord{EventID: note, RunID: "run-ch", OwnerID: owner, ChannelID: channel, Kind: kind, Timestamp: at,
		Payload: json.RawMessage(fmt.Sprintf(`{"note":%q}`, note))}
	if err := s.AppendEvent(context.Background(), rec); err != nil {
		t.Fatalf("append %s: %v", note, err)
	}
}

// C1: the tape-bound writer, a projection appended past the SQL store, a
// telemetry seal, and a stamped (choir_events) op, which the query never
// lists.
func TestEventChannelIndexSeesTapeWrites(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	s := h.store
	owners, chans := []string{"owner-1"}, []string{"system1:c1"}
	checkChannelMatchesScan(t, s, owners, chans) // hydrate while empty

	appendChannelEvent(t, s, types.EventSystem1Judgment, "owner-1", "system1:c1", "bound", channelTestBase)
	if got := checkChannelMatchesScan(t, s, owners, chans); len(got) != 1 {
		t.Fatalf("after a bound write: %s", notes(got))
	}
	rec := eventTableRecord("projected", "run-p", "owner-1", "traj-p", types.EventSystem1Judgment, 1, 7, channelTestBase.Add(time.Second))
	rec.ChannelID = "system1:c1"
	obj, err := buildEventObject(rec, rec.Timestamp)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: body}}); err != nil {
		t.Fatal(err)
	}
	if got := checkChannelMatchesScan(t, s, owners, chans); len(got) != 2 {
		t.Fatalf("after a projected op: %s", notes(got))
	}
	s.SetEventTableWrites(true)
	appendChannelEvent(t, s, types.EventToolResult, "owner-1", "system1:c1", "stamped", channelTestBase.Add(2*time.Second))
	s.SetEventTableWrites(false)
	if got := checkChannelMatchesScan(t, s, owners, chans); len(got) != 2 {
		t.Fatalf("a stamped event appeared: %s", notes(got))
	}
	h.enableBatching(time.Hour)
	appendChannelEvent(t, s, types.EventToolResult, "owner-1", "system1:c1", "sealed", channelTestBase.Add(3*time.Second))
	if got := checkChannelMatchesScan(t, s, owners, chans); len(got) != 3 {
		t.Fatalf("after a telemetry seal: %s", notes(got))
	}
}

// C5: a retire op deletes rows from og_objects with its own SQL.
func TestEventChannelIndexForgetsRetiredEvents(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	s := h.store
	owners, chans := []string{"owner-1"}, []string{"system1:c1"}
	appendChannelEvent(t, s, types.EventToolResult, "owner-1", "system1:c1", "old", retireBase)
	appendChannelEvent(t, s, types.EventSystem1Judgment, "owner-1", "system1:c1", "keep", retireBase.Add(time.Minute))
	appendChannelEvent(t, s, types.EventToolResult, "owner-1", "system1:c1", "fresh", retireBase.Add(48*time.Hour))
	if got := checkChannelMatchesScan(t, s, owners, chans); len(got) != 3 {
		t.Fatalf("seed: %s", notes(got))
	}
	if err := s.AppendProjectionOps(ctx, retireOps(t, []string{"tool.result"}, retireBase.Add(-time.Hour), retireBase.Add(2*time.Hour), "")); err != nil {
		t.Fatal(err)
	}
	if got := checkChannelMatchesScan(t, s, owners, chans); len(got) != 2 {
		t.Fatalf("after retire: %s", notes(got))
	}
}

// C15: readers never miss a write that returned before they started (run with
// -race).
func TestEventChannelIndexConcurrentReadersAndWriters(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	const writers, perWriter = 3, 60
	var committed [writers]atomic.Int64
	done := make(chan struct{})
	var readers, writing sync.WaitGroup
	for r := 0; r < 4; r++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				var before [writers]int64
				for w := range before {
					before[w] = committed[w].Load()
				}
				got, err := s.ListAcknowledgedEventsByChannel(ctx, "owner-a", "system1:c1", 100000)
				if err != nil {
					t.Error(err)
					return
				}
				var seen [writers]int64
				for _, e := range got {
					var w int
					var n int64
					if _, err := fmt.Sscanf(e.EventID, "ev-w%d-%d", &w, &n); err != nil {
						t.Error(err)
						return
					}
					seen[w]++
					e.Payload[0] = 'x' // the copy is the caller's
				}
				for w := range before {
					if seen[w] < before[w] {
						t.Errorf("writer %d: saw %d events, %d had been committed", w, seen[w], before[w])
						return
					}
				}
			}
		}()
	}
	for w := 0; w < writers; w++ {
		writing.Add(1)
		go func(w int) {
			defer writing.Done()
			for n := 0; n < perWriter; n++ {
				obj := channelEventObject(t, "", channelEventSpec{owner: "owner-a", channel: "system1:c1", at: channelTestBase.Add(time.Duration(n) * time.Second), stream: int64(w*1000 + n), note: fmt.Sprintf("w%d-%d", w, n)})
				if err := s.ogStore.PutObject(ctx, obj); err != nil {
					t.Error(err)
					return
				}
				committed[w].Add(1)
			}
		}(w)
	}
	writing.Wait()
	close(done)
	readers.Wait()
	if got := checkChannelMatchesScan(t, s, channelOwners[:1], channelNames[:1]); len(got) != writers*perWriter {
		t.Fatalf("after the writers: %d events", len(got))
	}
}

// C17: every writer of og_objects (TestOnlyMaintainedWritersTouchOgObjects
// lists them) says here what the channel index does about it.
func TestEventChannelIndexCoversEveryOgWriter(t *testing.T) {
	covered := map[string]string{
		"objectgraph/sql_store.go|<package>":                               "SQLStore.PutObject and putBatch note their objects",
		"objectgraph/sql_store.go|DeleteObject":                            "DeleteObject notes its id",
		"store/project.go|projectObject":                                   "finalizeBatch notes the batch's event ops after commit",
		"store/object_retire.go|projectObjectRetire":                       "finalizeBatch drops the whole index after a retire op",
		"store/actor_wake_retire.go|projectActorWakeRetire":                "actor wake outbox rows only",
		"store/texture_source_set_retire.go|projectTextureSourceSetRetire": "texture source graph rows only",
		"store/vocab_migrate_og.go|applyOGMigration":                       "invalidates the whole index",
		"store/vocab_migrate_og.go|revertOGMigration":                      "invalidates the whole index",
	}
	have := map[string]bool{}
	for file, fns := range maintainedOGWriters {
		for _, fn := range fns {
			have[file+"|"+fn] = true
			if covered[file+"|"+fn] == "" {
				t.Errorf("%s %s writes og_objects: decide what the channel event index does about it", file, fn)
			}
		}
	}
	for key := range covered {
		if !have[key] {
			t.Errorf("%s is no longer a listed writer", key)
		}
	}
}

// seedChannelBench writes n System1-shaped records of about payload bytes.
func seedChannelBench(b *testing.B, s *Store, n, payload int) {
	b.Helper()
	filler := strings.Repeat("p", payload)
	var batch []objectgraph.Object
	for i := 0; i < n; i++ {
		rec := &types.EventRecord{
			EventID: fmt.Sprintf("event-%06d", i), OwnerID: "owner-a", ChannelID: "system1:c1", RunID: "run-bench", AgentID: "research:bench",
			Kind: types.EventSystem1Judgment, Phase: "answered", Seq: int64(i + 1), StreamSeq: int64(i + 1),
			Timestamp: channelTestBase.Add(time.Duration(i) * time.Second),
			Payload:   json.RawMessage(fmt.Sprintf(`{"digest":"%064d","answers":%q}`, i, filler)),
		}
		obj, err := buildEventObject(rec, rec.Timestamp)
		if err != nil {
			b.Fatal(err)
		}
		batch = append(batch, obj)
		if len(batch) == 500 || i == n-1 {
			putChannelEvents(b, s, batch...)
			batch = batch[:0]
		}
	}
}

var channelBenchSink []types.EventRecord

// BenchmarkAcknowledgedChannelRead compares the old query with the index on a
// channel of 5,000 and 10,000 events of about 1 KiB: steady state (no write
// between reads), one new event per read, and the first load.
func BenchmarkAcknowledgedChannelRead(b *testing.B) {
	for _, n := range []int{5000, 10000} {
		s := func() *Store {
			path := filepath.Join(b.TempDir(), "runtime.db")
			s, err := Open(path)
			if err != nil {
				b.Fatal(err)
			}
			seedChannelBench(b, s, n, 1000)
			return s
		}()
		ctx := context.Background()
		read := func(b *testing.B, fn func(context.Context, string, string, int) ([]types.EventRecord, error)) {
			got, err := fn(ctx, "owner-a", "system1:c1", 10000)
			if err != nil || len(got) == 0 {
				b.Fatal(len(got), err)
			}
			channelBenchSink = got
		}
		b.Run(fmt.Sprintf("events%d/before", n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				read(b, s.listChannelScan)
			}
		})
		b.Run(fmt.Sprintf("events%d/after", n), func(b *testing.B) {
			read(b, s.ListAcknowledgedEventsByChannel)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				read(b, s.ListAcknowledgedEventsByChannel)
			}
		})
		b.Run(fmt.Sprintf("events%d/after-one-new-event", n), func(b *testing.B) {
			read(b, s.ListAcknowledgedEventsByChannel)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				putChannelEvents(b, s, channelEventObject(b, "", channelEventSpec{owner: "owner-b", channel: "system1:c1", at: channelTestBase.Add(-time.Hour), stream: int64(1000000 + i), note: fmt.Sprint(n, "-", b.N, "-", i)}))
				b.StartTimer()
				read(b, s.ListAcknowledgedEventsByChannel)
			}
		})
		b.Run(fmt.Sprintf("events%d/after-first-load", n), func(b *testing.B) {
			var retained uint64
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				s.eventChannels.reset()
				channelBenchSink = nil
				base := heapAfterGC()
				b.StartTimer()
				read(b, s.ListAcknowledgedEventsByChannel)
				b.StopTimer()
				channelBenchSink = nil
				if after := heapAfterGC(); after > base {
					retained += after - base
				}
				b.StartTimer()
			}
			b.ReportMetric(float64(retained)/float64(b.N)/1e6, "index-live-MB")
		})
		runtime.KeepAlive(s)
		_ = s.Close()
	}
}
