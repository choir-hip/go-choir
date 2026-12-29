package store

// Narrowed serving fence for a boot that replayed onto a fenced store
// (problems/s0-vocab-rescan-fires-on-any-replay-2026-10-01.md, 2026-10-16).
//
// Replay is the one writer the OG write guard does not see, so a fenced store
// that replayed rows used to pay the whole-table migration and fence: 3 min
// 44 s on the paper for a one-event tail. Instead, the replay path records
// the object and edge IDs it writes (and, for an op stamped for
// choir_events, its tape position), and the boot fence re-reads exactly
// those rows. If none of them would change under the migration plan and their
// role fields pass the fence, the plan's fixpoint is unchanged and the store
// is still fenced. Anything the narrowed check cannot prove falls back to the
// full pass.
//
// A boot never falls back to the full pass on a fenced store (station V,
// docs/definitions/choir-v-boot-vocab-pass-removal-2026-10-27.md): what the
// narrowed check cannot prove is logged and served, with the write guard
// armed. Rebuilds (projectionbase, rematerialize) keep the fallback. The
// durable replay marker (ReplayOpenedAt) is gone: an earlier process's
// replay, which the marker used to send to the full pass, held the paper in
// an OOM boot loop on 2026-10-27. The field stays in the report so an older
// build reads it; nothing sets it.
//
// Rows written live since the fence are trusted exactly as the zero-replay
// fast path trusts them: the write guard checked their role fields.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/vocabmigrate"
)

// vocabReplayTrackLimit bounds the replayed IDs a process keeps in memory.
// A longer replay falls back to the full pass, whose cost it already pays in
// replay time.
const vocabReplayTrackLimit = 20000

// vocabReplayTrack is this process's record of replay since the last fence.
type vocabReplayTrack struct {
	mu sync.Mutex
	// finalized counts replayed events this store finalized.
	finalized int
	// opened: this process replayed onto a fenced report. unfenced: the
	// store had no fenced report when replay began.
	opened, unfenced bool
	// overflow: more IDs than vocabReplayTrackLimit; the sets were dropped.
	overflow bool
	// retired: a replayed object retire op may have removed rows this
	// record names, so a named row that is gone is a retired row, not a
	// row the narrowed check cannot find (object_retire.go).
	retired bool
	objects map[string]struct{}
	edges   map[string]struct{}
	// stamped holds the replayed object ops stamped for choir_events, by tape
	// position: their rows are not in og_objects, and canonical_id is not
	// indexed there (event-table design 3.6).
	stamped map[eventTablePosition]struct{}
}

// eventTablePosition is a choir_events primary key.
type eventTablePosition struct {
	tapeSeq uint64
	opIndex int
}

// counts reports this process's replay record for the boot's log line.
func (t *vocabReplayTrack) counts() (finalized, objects, edges int, overflow bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.finalized, len(t.objects), len(t.edges), t.overflow
}

func (t *vocabReplayTrack) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.finalized = 0
	t.opened, t.unfenced, t.overflow, t.retired = false, false, false, false
	t.objects, t.edges, t.stamped = nil, nil, nil
}

// noteVocabReplayDeposit records one replayed event's deposit after the
// upcast and before it commits, in memory: the boot fence of this process
// checks those rows. sequence is the event's tape position, which keys a
// stamped op's row.
func (s *Store) noteVocabReplayDeposit(batch *computerevent.ProjectionBatch, sequence uint64) error {
	t := &s.vocabReplay
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finalized == 0 {
		rep, err := s.loadVocabMigrationReport()
		if err != nil {
			return err
		}
		if rep == nil || rep.FencedAt == "" {
			t.unfenced = true
		} else {
			t.opened = true
		}
	}
	t.finalized++
	if batch == nil || t.overflow || !t.opened {
		return nil
	}
	if t.objects == nil {
		t.objects, t.edges, t.stamped = map[string]struct{}{}, map[string]struct{}{}, map[eventTablePosition]struct{}{}
	}
	for i, op := range batch.Ops {
		var ids struct {
			CanonicalID string `json:"canonical_id"`
			EdgeID      string `json:"edge_id"`
		}
		switch strings.TrimSpace(op.Kind) {
		case computerevent.ProjectionOpObject:
			if strings.TrimSpace(op.Table) == choirEventsTable {
				t.stamped[eventTablePosition{tapeSeq: sequence, opIndex: i}] = struct{}{}
			} else if strings.TrimSpace(op.Table) == telemetryPartitionStamp {
				// A partition row is not an object-row table's row: only an
				// epoch-5 binary (V2, write guard on) stamps one, so it is
				// never V1 (the choir_events argument, objectRowTables). The
				// fences do not read partitions (section 6c, residual).
			} else if err := json.Unmarshal(op.Body, &ids); err != nil || ids.CanonicalID == "" {
				t.overflow = true
			} else {
				t.objects[ids.CanonicalID] = struct{}{}
			}
		case computerevent.ProjectionOpObjectRetire, computerevent.ProjectionOpActorWakeRetire:
			t.retired = true
		case computerevent.ProjectionOpTextureSourceSetRetire:
			p, err := computerevent.DecodeTextureSourceSetRetire(op.Body)
			if err != nil {
				t.overflow = true
				break
			}
			t.retired = true
			for _, entry := range p.Revisions {
				t.objects[entry.RevisionCanonicalID] = struct{}{}
			}
		case computerevent.ProjectionOpObjectEdge:
			if err := json.Unmarshal(op.Body, &ids); err != nil || ids.EdgeID == "" {
				t.overflow = true
			} else {
				t.edges[ids.EdgeID] = struct{}{}
			}
		}
		if t.overflow || len(t.objects)+len(t.edges)+len(t.stamped) > vocabReplayTrackLimit {
			t.overflow = true
			t.objects, t.edges, t.stamped = nil, nil, nil
			return nil
		}
	}
	return nil
}

// vocabReplayStaysFenced reports whether the rows this process replayed
// leave a fenced store fenced: none would change under the migration plan
// (no leaf migrates, no reference, column or endpoint names a renamed ID, the
// upcast renamed nothing) and their role fields pass the serving fence.
// false sends a rebuild to the full pass and a boot to a log line; it is
// never a refusal.
func (s *Store) vocabReplayStaysFenced(ctx context.Context, prior *MigrationReport, progress func()) (bool, error) {
	t := &s.vocabReplay
	t.mu.Lock()
	ok := t.opened && !t.unfenced && !t.overflow && t.finalized > 0
	objects := make([]string, 0, len(t.objects))
	for id := range t.objects {
		objects = append(objects, id)
	}
	edges := make([]string, 0, len(t.edges))
	for id := range t.edges {
		edges = append(edges, id)
	}
	retired := t.retired
	stamped := make([]eventTablePosition, 0, len(t.stamped))
	for pos := range t.stamped {
		stamped = append(stamped, pos)
	}
	t.mu.Unlock()
	if !ok || prior == nil || prior.FencedAt == "" {
		return false, nil
	}
	if s.depositUpcastAliasesAdded() > 0 {
		// A replayed V1 deposit was renamed: rows outside the replay may
		// reference its old ID.
		return false, nil
	}
	seed := ogSeedFromReport(prior)
	ledger, err := s.depositUpcastSeed(seed)
	if err != nil {
		return false, err
	}
	aliases := 0
	if ledger != nil {
		aliases = len(ledger.Objects) + len(ledger.Edges)
	}
	if aliases != prior.DepositUpcastAliases {
		// The append-only ledger grew since the fence without this process
		// adding to it: a process that crashed before marking the report, or
		// a batch that rolled back after recording an alias. Rows outside
		// the replay may reference the old ID.
		return false, nil
	}
	renamed := func(id string) bool {
		_, hit := seed[id]
		return id != "" && hit
	}
	var fields []vocabmigrate.Field
	// check applies the plan's fixpoint and the role fields to one replayed
	// row; false means the full pass must decide.
	check := func(id, kind, versionID, supersededBy string, body, metadata []byte) bool {
		if renamed(id) || renamed(versionID) || renamed(supersededBy) {
			return false
		}
		for _, raw := range [][]byte{metadata, body} {
			var doc any
			if json.Unmarshal(raw, &doc) != nil {
				continue // the plan leaves a non-JSON document untouched
			}
			if !vocabReplayLeavesAtFixpoint(doc, seed) {
				return false
			}
		}
		ogRoleFieldsFromJSON(kind, metadata, "metadata.", &fields)
		ogRoleFieldsFromJSON(kind, body, "body.", &fields)
		return true
	}
	for _, id := range objects {
		if progress != nil {
			progress()
		}
		var kind, ownerID, computerID, contentHash, versionID, supersededBy string
		var body, metadata []byte
		err := s.db.QueryRowContext(ctx, `SELECT h.object_kind, h.owner_id, h.computer_id, h.content_hash, h.version_id, h.superseded_by, b.body, h.metadata FROM `+objectRowTables[0].Header+` h LEFT JOIN `+objectRowTables[0].Body+` b ON b.`+objectRowTables[0].Key+` = h.`+objectRowTables[0].Key+` WHERE h.canonical_id=?`, id).
			Scan(&kind, &ownerID, &computerID, &contentHash, &versionID, &supersededBy, &body, &metadata)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("vocab replay fence: read %s: %w", id, err)
		}
		body, err = decodeSharedOGObjectBody(ctx, s.db, id, kind, ownerID, computerID, contentHash, metadata, body)
		if err != nil {
			return false, fmt.Errorf("vocab replay fence: read %s: %w", id, err)
		}
		if !check(id, kind, versionID, supersededBy, body, metadata) {
			return false, nil
		}
	}
	// A stamped op's row is in choir_events. One that cannot be found is
	// never skipped: the full pass decides (event-table design 3.6).
	for _, pos := range stamped {
		if progress != nil {
			progress()
		}
		var id, kind, ownerID, computerID, contentHash, versionID, supersededBy string
		var body, metadata []byte
		err := s.db.QueryRowContext(ctx, `SELECT h.canonical_id, h.object_kind, h.owner_id, h.computer_id, h.content_hash, h.version_id, h.superseded_by, b.body, h.metadata FROM `+objectRowTables[1].Header+` h LEFT JOIN `+objectRowTables[1].Body+` b ON b.`+objectRowTables[1].Key+` = h.`+objectRowTables[1].Key+` WHERE h.tape_seq=? AND h.op_index=?`, pos.tapeSeq, pos.opIndex).
			Scan(&id, &kind, &ownerID, &computerID, &contentHash, &versionID, &supersededBy, &body, &metadata)
		if errors.Is(err, sql.ErrNoRows) {
			if retired {
				continue // a replayed retire op removed it
			}
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("vocab replay fence: read %s %d/%d: %w", choirEventsTable, pos.tapeSeq, pos.opIndex, err)
		}
		body, err = decodeSharedOGObjectBody(ctx, s.db, id, kind, ownerID, computerID, contentHash, metadata, body)
		if err != nil {
			return false, fmt.Errorf("vocab replay fence: read %s %d/%d: %w", choirEventsTable, pos.tapeSeq, pos.opIndex, err)
		}
		if !check(id, kind, versionID, supersededBy, body, metadata) {
			return false, nil
		}
	}
	for _, id := range edges {
		if progress != nil {
			progress()
		}
		var from, to string
		err := s.db.QueryRowContext(ctx, `SELECT from_id, to_id FROM og_edges WHERE edge_id=?`, id).Scan(&from, &to)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("vocab replay fence: read edge %s: %w", id, err)
		}
		if renamed(id) || renamed(from) || renamed(to) {
			return false, nil
		}
	}
	if vocabmigrate.VerifyServingVocabulary(vocabmigrate.VocabularyV2, fields...) != nil {
		return false, nil
	}
	return true, nil
}

// vocabReplayLeavesAtFixpoint mirrors planOGMigration's per-leaf rules: no
// leaf migrates, and no reference-bearing leaf contains a renamed ID (the
// plan rewrites by substring, so this checks by substring too).
func vocabReplayLeavesAtFixpoint(doc any, seed map[string]string) bool {
	clean := true
	ogWalkStrings(doc, "", func(_ string, v string) string {
		if !clean {
			return v
		}
		if _, changed := ogLeafMigrate(v); changed {
			clean = false
			return v
		}
		if !strings.Contains(v, "obj:") && !strings.Contains(v, "edge:") {
			return v
		}
		for old := range seed {
			if strings.Contains(v, old) {
				clean = false
				break
			}
		}
		return v
	})
	return clean
}
