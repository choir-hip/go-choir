package store

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// eventChannelIndex holds, for each coordination channel read so far, the
// channel's window of choir.event records, so ListAcknowledgedEventsByChannel
// does not read, decode and sort up to 10,000 rows on every System1 ask (the
// boot+49m Paper held 74.87 MB there, 2026-12-26;
// docs/changes/2026-12-26-store-search-index-and-channel-window.md). It is a
// cache of og_objects, never state:
//
//   - a channel is loaded once, on its first read, with the query the read
//     ran before (the newest eventChannelWindow rows by updated_at, ties by
//     obj_id descending);
//   - every write of an event notes its id in the object graph's KindWatch
//     (SQLStore's write methods; finalizeBatch for the tape's projector);
//     a retire op or the vocabulary migration's own SQL notes all;
//   - the load reads the channel's window and a refresh reads each noted row
//     through objectgraph's scoped row reads: one query returns the object,
//     its body, its row id and (on refresh) its channel metadata from the same
//     row, so a move, replacement or deletion cannot pair one snapshot's
//     header with another's body or produce a silent zero row id; the reads
//     use the read pool and apply the object graph's read gate;
//   - the window order is explicit: updated_at DESC, then obj_id DESC, the
//     order the recency index is walked backwards and the rule the eviction
//     and backfill use for equal updated_at rows;
//   - a channel is kept from its first read until a whole-index drop (Close,
//     Reopen, a retire op, the vocabulary migration). The window bounds rows
//     per channel, not the number of channels: cardinality is a documented
//     residual, not capped (docs/changes/2026-12-26-store-search-index-and-channel-window.md);
//   - a new object-graph store (Reopen: a restore, a base install, a compact
//     copy) has a new watch, which drops the index, as Close does.
//
// TestEventChannelIndexCoversEveryOgWriter holds the list of og_objects
// writers and what each means here.
type eventChannelIndex struct {
	// mu is held across a load or a refresh, so a later read never applies
	// an older row over a newer one. Writers never take it.
	mu sync.Mutex
	// window is how many of a channel's newest rows it keeps; 0 is
	// eventChannelWindow. Tests shrink it.
	window   int
	watch    *objectgraph.KindWatch
	channels map[string]*channelWindow
	// loads counts whole-channel reads; rereads counts single rows read
	// again after a note.
	loads, rereads atomic.Uint64
}

const (
	// eventChannelWindow bounds one channel read to its newest rows by
	// updated_at, over all owners.
	eventChannelWindow = 10000
	// eventChannelHeaderChunk bounds the ids of one refresh row read.
	eventChannelHeaderChunk = 500
)

// channelEvent is one cached row. It is immutable once stored; every read
// copies the record.
type channelEvent struct {
	canonicalID string
	// objID is the row's rowid, the query's tie-break among equal
	// updated_at.
	objID     int64
	updatedAt time.Time
	rec       types.EventRecord
}

// channelWindow is one channel's cached rows in read order.
type channelWindow struct {
	events []*channelEvent
	byID   map[string]*channelEvent
	// truncated says older rows may exist outside the window, so a row that
	// leaves it must be backfilled from the database.
	truncated bool
}

// compareChannelEvents is the read order: the record's timestamp, then
// StreamSeq (records written in one instant never swap), then the window's
// explicit query order (updated_at descending, obj_id descending).
func compareChannelEvents(a, b *channelEvent) int {
	if c := a.rec.Timestamp.Compare(b.rec.Timestamp); c != 0 {
		return c
	}
	if c := cmp.Compare(a.rec.StreamSeq, b.rec.StreamSeq); c != 0 {
		return c
	}
	if c := b.updatedAt.Compare(a.updatedAt); c != 0 {
		return c
	}
	return cmp.Compare(b.objID, a.objID)
}

// olderInWindow says a leaves the window before b: the query keeps the newest
// updated_at, then the highest rowid.
func olderInWindow(a, b *channelEvent) bool {
	if c := a.updatedAt.Compare(b.updatedAt); c != 0 {
		return c < 0
	}
	return a.objID < b.objID
}

func (w *channelWindow) remove(e *channelEvent) {
	if i := slices.Index(w.events, e); i >= 0 {
		w.events = slices.Delete(w.events, i, i+1)
	}
	delete(w.byID, e.canonicalID)
}

func (w *channelWindow) insert(e *channelEvent, window int) {
	if len(w.events) >= window {
		w.truncated = true
		oldest := w.events[0]
		for _, other := range w.events[1:] {
			if olderInWindow(other, oldest) {
				oldest = other
			}
		}
		if olderInWindow(e, oldest) {
			return
		}
		w.remove(oldest)
	}
	i, _ := slices.BinarySearchFunc(w.events, e, compareChannelEvents)
	w.events = slices.Insert(w.events, i, e)
	w.byID[e.canonicalID] = e
}

// apply records what row id is now: e when it is on this channel, nil when it
// is not (moved, or gone). It reports false when the window can no longer be
// answered from memory, because a row left or aged inside a full window.
func (w *channelWindow) apply(id string, e *channelEvent, window int) bool {
	if old := w.byID[id]; old != nil {
		if w.truncated && (e == nil || olderInWindow(e, old)) {
			return false
		}
		w.remove(old)
	}
	if e != nil {
		w.insert(e, window)
	}
	return true
}

// oldest copies the owner's first limit records in read order. The answer
// shares nothing a caller can change with the index: the payloads are copied
// into one new buffer, each capped so an append cannot reach the next.
func (w *channelWindow) oldest(ownerID string, limit int) []types.EventRecord {
	n, size := 0, 0
	for _, e := range w.events {
		if e.rec.OwnerID != ownerID {
			continue
		}
		n++
		size += len(e.rec.Payload)
		if n == limit {
			break
		}
	}
	if n == 0 {
		return nil
	}
	out := make([]types.EventRecord, 0, n)
	payloads := make([]byte, 0, size)
	for _, e := range w.events {
		if e.rec.OwnerID != ownerID {
			continue
		}
		rec := e.rec
		if rec.Payload != nil {
			at := len(payloads)
			payloads = append(payloads, rec.Payload...)
			rec.Payload = payloads[at:len(payloads):len(payloads)]
		}
		if out = append(out, rec); len(out) == n {
			break
		}
	}
	return out
}

func (x *eventChannelIndex) windowSize() int {
	if x.window > 0 {
		return x.window
	}
	return eventChannelWindow
}

func (x *eventChannelIndex) reset() {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.watch, x.channels = nil, nil
}

// list returns the owner's oldest limit events of channelID's window, current
// as of the call. write is the store whose watch the writes note; graph reads
// the same database.
func (x *eventChannelIndex) list(ctx context.Context, write, graph *objectgraph.SQLStore, ownerID, channelID string, limit int) ([]types.EventRecord, error) {
	// The index answers from memory, so the read gate and a dead context,
	// which the query checked, are checked here.
	if err := objectgraph.CheckReadKind(ctx, ogKindEvent); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if watch := write.Watch(ogKindEvent); watch != x.watch {
		x.watch, x.channels = watch, nil
	}
	if err := x.refreshRows(ctx, graph); err != nil {
		return nil, err
	}
	w := x.channels[channelID]
	if w == nil {
		loaded, err := x.load(ctx, graph, channelID)
		if err != nil {
			return nil, err
		}
		if x.channels == nil {
			x.channels = map[string]*channelWindow{}
		}
		x.channels[channelID], w = loaded, loaded
	}
	return w.oldest(ownerID, limit), nil
}

// load reads a channel's window with the explicit recency order (updated_at
// DESC, obj_id DESC), one row past the window so a full one is known to be
// truncated. Each row's object, body and row id come from one scoped read.
func (x *eventChannelIndex) load(ctx context.Context, graph *objectgraph.SQLStore, channelID string) (*channelWindow, error) {
	window := x.windowSize()
	rows, err := graph.ListObjectsByMetadataNewestWithRowID(ctx, string(ogKindEvent), "$.channel_id", channelID, window+1)
	if err != nil {
		return nil, err
	}
	w := &channelWindow{}
	if len(rows) > window {
		rows, w.truncated = rows[:window], true
	}
	w.events = make([]*channelEvent, 0, len(rows))
	w.byID = make(map[string]*channelEvent, len(rows))
	for i := range rows {
		e, err := newChannelEvent(rows[i].Object, rows[i].ObjID)
		if err != nil {
			return nil, err
		}
		rows[i].Object.Body, rows[i].Object.Metadata = nil, nil // not needed once decoded
		w.events = append(w.events, e)
		w.byID[e.canonicalID] = e
	}
	slices.SortFunc(w.events, compareChannelEvents)
	x.loads.Add(1)
	return w, nil
}

func newChannelEvent(obj objectgraph.Object, objID int64) (*channelEvent, error) {
	if objID <= 0 {
		return nil, fmt.Errorf("channel event %s: invalid row id %d", obj.CanonicalID, objID)
	}
	e := &channelEvent{canonicalID: obj.CanonicalID, objID: objID, updatedAt: obj.UpdatedAt.UTC()}
	if err := ogDecode(obj, &e.rec); err != nil {
		return nil, err
	}
	return e, nil
}

// refreshRows reads again every row noted since the last read. A row on a
// channel not loaded is read by that channel's load. Each chunk's object, body,
// row id and channel metadata come from one scoped row read.
func (x *eventChannelIndex) refreshRows(ctx context.Context, graph *objectgraph.SQLStore) error {
	ids, all := x.watch.Take()
	if all {
		x.channels = nil
		return nil
	}
	if len(x.channels) == 0 {
		return nil
	}
	slices.Sort(ids)
	renote := func(rest []string) {
		for _, id := range rest {
			x.watch.Note(id)
		}
	}
	done := 0
	for chunk := range slices.Chunk(ids, eventChannelHeaderChunk) {
		rows, err := graph.GetObjectsByIDsWithMetadataField(ctx, string(ogKindEvent), "$.channel_id", chunk)
		if err != nil {
			renote(ids[done:])
			return err
		}
		byID := make(map[string]objectgraph.MetadataFieldRow, len(rows))
		for _, row := range rows {
			byID[row.CanonicalID] = row
		}
		for _, id := range chunk {
			row, ok := byID[id]
			channel := row.Field
			var e *channelEvent
			if ok && row.HasField && x.channels[channel] != nil {
				x.rereads.Add(1)
				// A body that does not decode drops the channel: its next
				// load fails as the query did, until the row is mended.
				if e, err = newChannelEvent(row.Object, row.ObjID); err != nil {
					delete(x.channels, channel)
				}
			}
			for name, w := range x.channels {
				on := e
				// A row that is missing, has no channel field, or names
				// another channel is not on this one.
				if !ok || !row.HasField || name != channel {
					on = nil
				}
				if !w.apply(id, on, x.windowSize()) {
					delete(x.channels, name)
				}
			}
			done++
		}
	}
	return nil
}

// noteEventChannelWrites notes the event rows a projection batch wrote. The
// projector writes og_objects itself, past the SQLStore's write methods, so
// finalizeBatch calls this once its commit has returned. A retire op deletes
// rows it does not name, so it notes all. Ops stamped for choir_events or a
// telemetry partition do not touch og_objects (projectOp).
func (s *Store) noteEventChannelWrites(batch *computerevent.ProjectionBatch) {
	if s.ogStore == nil {
		return
	}
	for _, op := range batch.Ops {
		switch strings.TrimSpace(op.Kind) {
		case computerevent.ProjectionOpObjectRetire:
			s.invalidateEventChannels()
			return
		case computerevent.ProjectionOpObject:
		default:
			continue
		}
		switch strings.TrimSpace(op.Table) {
		case choirEventsTable, telemetryPartitionStamp:
			continue
		}
		if !bytes.Contains(op.Body, []byte(ogKindEvent)) {
			continue
		}
		var obj struct {
			CanonicalID string `json:"canonical_id"`
			ObjectKind  string `json:"object_kind"`
		}
		if err := json.Unmarshal(op.Body, &obj); err != nil {
			s.invalidateEventChannels()
			return
		}
		if objectgraph.ObjectKind(obj.ObjectKind) == ogKindEvent {
			s.ogStore.NoteWritten(ogKindEvent, obj.CanonicalID)
		}
	}
}

// invalidateEventChannels makes the next read load the channels again, for a
// writer that runs its own SQL.
func (s *Store) invalidateEventChannels() {
	if s.ogStore != nil {
		s.ogStore.Watch(ogKindEvent).NoteAll()
	}
}
