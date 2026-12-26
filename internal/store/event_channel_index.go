package store

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
//     ran before (the newest eventChannelWindow rows by updated_at);
//   - every write of an event notes its id in the object graph's KindWatch
//     (SQLStore's write methods; finalizeBatch for the tape's projector);
//     a retire op or the vocabulary migration's own SQL notes all;
//   - a read first reads every noted row again by id, so the database, not
//     the note, says what the row is and which channel it is on; the reads use
//     the read pool, and each starts its own read transaction, so it sees
//     every write that was noted after its commit;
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
	// eventChannelHeaderChunk bounds the ids of one header query.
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
// StreamSeq (records written in one instant never swap), then the order the
// query returns rows in (updated_at descending, rowid descending), which the
// stable sort over it kept.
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
// as of the call. write is the store whose watch the writes note; graph and db
// read the same database.
func (x *eventChannelIndex) list(ctx context.Context, write, graph *objectgraph.SQLStore, db *sql.DB, ownerID, channelID string, limit int) ([]types.EventRecord, error) {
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
	if err := x.refresh(ctx, graph, db); err != nil {
		return nil, err
	}
	w := x.channels[channelID]
	if w == nil {
		loaded, err := x.load(ctx, graph, db, channelID)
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

// load reads a channel's window with the query the read ran before the index,
// one row past the window so a full one is known to be truncated.
func (x *eventChannelIndex) load(ctx context.Context, graph *objectgraph.SQLStore, db *sql.DB, channelID string) (*channelWindow, error) {
	window := x.windowSize()
	objs, err := graph.ListObjectsByMetadata(ctx, string(ogKindEvent), "$.channel_id", channelID, window+1)
	if err != nil {
		return nil, err
	}
	w := &channelWindow{}
	if len(objs) > window {
		objs, w.truncated = objs[:window], true
	}
	objIDs, err := eventChannelRowIDs(ctx, db, channelID, window)
	if err != nil {
		return nil, err
	}
	w.events = make([]*channelEvent, 0, len(objs))
	w.byID = make(map[string]*channelEvent, len(objs))
	for i := range objs {
		e, err := newChannelEvent(objs[i], objIDs[objs[i].CanonicalID])
		if err != nil {
			return nil, err
		}
		objs[i].Body, objs[i].Metadata = nil, nil // not needed once decoded
		w.events = append(w.events, e)
		w.byID[e.canonicalID] = e
	}
	slices.SortFunc(w.events, compareChannelEvents)
	x.loads.Add(1)
	return w, nil
}

func newChannelEvent(obj objectgraph.Object, objID int64) (*channelEvent, error) {
	e := &channelEvent{canonicalID: obj.CanonicalID, objID: objID, updatedAt: obj.UpdatedAt.UTC()}
	if err := ogDecode(obj, &e.rec); err != nil {
		return nil, err
	}
	return e, nil
}

// eventChannelRowIDs reads the rowids of a channel's window: the tie-break the
// loaded objects do not carry. A row written since they were listed is noted
// and read again, so one missing here is corrected by the next read.
func eventChannelRowIDs(ctx context.Context, db *sql.DB, channelID string, window int) (map[string]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT canonical_id, obj_id FROM og_objects WHERE object_kind = ? AND og_meta_channel_id = ? ORDER BY updated_at DESC LIMIT ?`,
		string(ogKindEvent), channelID, window)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var objID int64
		if err := rows.Scan(&id, &objID); err != nil {
			return nil, err
		}
		out[id] = objID
	}
	return out, rows.Err()
}

type eventChannelHeader struct {
	objID int64
	// channel is the generated column the channel query matches.
	channel sql.NullString
}

// eventChannelHeaders reads the rowid and channel of each id that exists, with
// no body.
func eventChannelHeaders(ctx context.Context, db *sql.DB, ids []string) (map[string]eventChannelHeader, error) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := db.QueryContext(ctx, `SELECT canonical_id, obj_id, og_meta_channel_id FROM og_objects WHERE canonical_id IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]eventChannelHeader, len(ids))
	for rows.Next() {
		var id string
		var head eventChannelHeader
		if err := rows.Scan(&id, &head.objID, &head.channel); err != nil {
			return nil, err
		}
		out[id] = head
	}
	return out, rows.Err()
}

// refresh reads again every row noted since the last read. A row on a channel
// not loaded is read by that channel's load.
func (x *eventChannelIndex) refresh(ctx context.Context, graph *objectgraph.SQLStore, db *sql.DB) error {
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
		heads, err := eventChannelHeaders(ctx, db, chunk)
		if err != nil {
			renote(ids[done:])
			return err
		}
		for _, id := range chunk {
			head, ok := heads[id]
			channel := head.channel.String
			var e *channelEvent
			if ok && head.channel.Valid && x.channels[channel] != nil {
				x.rereads.Add(1)
				obj, err := graph.GetObject(ctx, id)
				switch {
				case errors.Is(err, objectgraph.ErrNotFound):
				case err != nil:
					renote(ids[done:])
					return err
				default:
					// A body that does not decode drops the channel: its next
					// load fails as the query did, until the row is mended.
					if e, err = newChannelEvent(obj, head.objID); err != nil {
						delete(x.channels, channel)
					}
				}
			}
			for name, w := range x.channels {
				on := e
				if name != channel {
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
