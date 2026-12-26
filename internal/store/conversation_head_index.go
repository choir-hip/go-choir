package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// conversationHeadIndex holds the open conversation heads of each owner read
// so far, so the run-end check does not scan every head the owner ever had
// (21.78% of the paper's CPU; docs/changes/2026-12-26-store-inbox-and-run-
// lookup-cpu.md). It is a cache of og_objects, never state:
//
//   - an owner's heads are loaded once, on the first read;
//   - every write of a head notes its id in the object graph's KindWatch
//     (SQLStore's write methods, finalizeBatch for the tape's projector, the
//     vocabulary migration's own SQL, which notes all);
//   - a read first reads every noted head again by id, so the database, not
//     the note, says what the head is;
//     the loads and re-reads use the read pool as the scan did: a write is
//     noted after its commit returns and each read starts its own read
//     transaction, so it sees that commit (were it not so, the stale row
//     would stay until the head's next write);
//   - a new object-graph store (Reopen: a restore, a base install, a compact
//     copy) has a new watch, which drops the index, as Close does.
//
// TestConversationHeadIndexCoversEveryOgWriter holds the list of og_objects
// writers and what each means here.
type conversationHeadIndex struct {
	// mu is held across a load or a refresh, so a later read never applies
	// an older row over a newer one. Writers never take it.
	mu     sync.Mutex
	watch  *objectgraph.KindWatch
	owners map[string]map[string]conversationHeadEntry
}

// conversationHeadEntry is one head kept by the index: open, or with a body
// that does not decode (which fails the reads that reach it, as the scan
// did). It is immutable once stored; every read decodes its own copy.
type conversationHeadEntry struct {
	canonicalID string
	computerID  string
	// conversationID is the metadata's, "" when the metadata does not name
	// one (the head is then read whatever the filter wants).
	conversationID string
	body           []byte
}

func (x *conversationHeadIndex) reset() {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.watch, x.owners = nil, nil
}

// remove drops canonical id from every owner's heads.
func (x *conversationHeadIndex) remove(id string) {
	for _, heads := range x.owners {
		delete(heads, id)
	}
}

// put records what obj, the stored row of a head, contributes to the index.
func (x *conversationHeadIndex) put(obj objectgraph.Object) {
	x.remove(obj.CanonicalID)
	heads := x.owners[obj.OwnerID]
	if heads == nil || obj.Tombstone || obj.ObjectKind != ogKindConversationHead {
		return // an owner not loaded yet is read by its load
	}
	if head, err := decodeLifecycleObject[types.ConversationHead](obj); err == nil && !head.Open {
		return
	}
	var meta struct {
		ConversationID string `json:"conversation_id"`
	}
	if json.Unmarshal(obj.Metadata, &meta) != nil {
		meta.ConversationID = ""
	}
	heads[obj.CanonicalID] = conversationHeadEntry{canonicalID: obj.CanonicalID, computerID: obj.ComputerID, conversationID: meta.ConversationID, body: obj.Body}
}

// refresh reads again every head noted since the last read.
func (x *conversationHeadIndex) refresh(ctx context.Context, graph *objectgraph.SQLStore) error {
	ids, all := x.watch.Take()
	if all {
		x.owners = nil
		return nil
	}
	if len(x.owners) == 0 {
		return nil
	}
	slices.Sort(ids)
	for i, id := range ids {
		obj, err := graph.GetObject(ctx, id)
		switch {
		case errors.Is(err, objectgraph.ErrNotFound):
			x.remove(id)
		case err != nil:
			for _, rest := range ids[i:] {
				x.watch.Note(rest)
			}
			return err
		default:
			x.put(obj)
		}
	}
	return nil
}

func (x *conversationHeadIndex) load(ctx context.Context, graph *objectgraph.SQLStore, ownerID string) error {
	objs, err := graph.ListObjectsByKindOwnerWhere(ctx, string(ogKindConversationHead), ownerID, -1, func(ref objectgraph.HeaderRow) (bool, error) {
		return !ref.Tombstone, nil
	})
	if err != nil {
		return err
	}
	if x.owners == nil {
		x.owners = map[string]map[string]conversationHeadEntry{}
	}
	x.owners[ownerID] = map[string]conversationHeadEntry{}
	for _, obj := range objs {
		x.put(obj)
	}
	return nil
}

// entries returns the heads of one owner and computer that wanted keeps, in
// canonical-id order, current as of the call.
func (x *conversationHeadIndex) entries(ctx context.Context, write, read *objectgraph.SQLStore, ownerID, computerID string, wanted func(string) bool) ([]conversationHeadEntry, error) {
	// The index answers from memory, so the read gate is applied here.
	if err := objectgraph.CheckReadKind(ctx, ogKindConversationHead); err != nil {
		return nil, err
	}
	if ownerID == "" {
		return nil, fmt.Errorf("objectgraph sql: owner_id is required")
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if watch := write.Watch(ogKindConversationHead); watch != x.watch {
		x.watch, x.owners = watch, nil
	}
	if err := x.refresh(ctx, read); err != nil {
		return nil, err
	}
	if x.owners[ownerID] == nil {
		if err := x.load(ctx, read, ownerID); err != nil {
			return nil, err
		}
	}
	var out []conversationHeadEntry
	for _, id := range slices.Sorted(maps.Keys(x.owners[ownerID])) {
		entry := x.owners[ownerID][id]
		if entry.computerID != computerID || (wanted != nil && entry.conversationID != "" && !wanted(entry.conversationID)) {
			continue
		}
		out = append(out, entry)
	}
	return out, nil
}

// noteConversationHeadWrites notes the heads a projection batch wrote. The
// projector writes its rows itself, past the SQLStore's write methods, so
// finalizeBatch calls this once its commit has returned. No retire op deletes
// a head: object retire is choir.event only, and the others name their own
// kinds.
func (s *Store) noteConversationHeadWrites(batch *computerevent.ProjectionBatch) {
	if s.ogStore == nil {
		return
	}
	for _, op := range batch.Ops {
		if strings.TrimSpace(op.Kind) != computerevent.ProjectionOpObject || !bytes.Contains(op.Body, []byte(ogKindConversationHead)) {
			continue
		}
		var obj struct {
			CanonicalID string `json:"canonical_id"`
			ObjectKind  string `json:"object_kind"`
		}
		if err := json.Unmarshal(op.Body, &obj); err != nil {
			s.invalidateConversationHeads()
			return
		}
		s.ogStore.NoteWritten(objectgraph.ObjectKind(obj.ObjectKind), obj.CanonicalID)
	}
}

// invalidateConversationHeads makes the next read load the heads again, for a
// writer that runs its own SQL.
func (s *Store) invalidateConversationHeads() {
	if s.ogStore != nil {
		s.ogStore.Watch(ogKindConversationHead).NoteAll()
	}
}
