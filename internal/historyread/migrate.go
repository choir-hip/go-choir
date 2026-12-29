package historyread

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// ErrMigrationConflict means duplicate legacy rows for one canonical event
// disagree, or two events claim one op ordinal. Migration refuses rather than
// dropping or rewriting either copy.
var ErrMigrationConflict = errors.New("history read: migration conflict")

const (
	SourceObjectGraph = "og_objects"
	SourceEventTable  = "choir_events"
)

// StoreEventRow is one event row as read from the legacy guest store (the
// og_objects half or the choir_events half). Source is the legacy table label,
// not a physical authority. ObjectBody is the stored object body bytes; Ordinal
// is the tape position proved for that row.
type StoreEventRow struct {
	Source      string
	CanonicalID string
	Ordinal     historycatalog.OpOrdinal
	Event       types.EventRecord
	ObjectBody  []byte
}

// PlannedRunEvent is one deduplicated event to migrate.
type PlannedRunEvent struct {
	CanonicalID   string
	Source        string
	Ordinal       historycatalog.OpOrdinal
	Event         types.EventRecord
	ContentSHA256 string
	ObjectBody    []byte
}

// RunMigrationPlan is the deterministic result of planning run-event
// migration. It never deletes or changes store rows. Duplicates are kept once
// (the og_objects copy wins, matching unionEvents) and counted by source.
type RunMigrationPlan struct {
	Identity           historycatalog.LogicalIdentity
	Events             []PlannedRunEvent
	Duplicates         int
	KeptBySource       map[string]int
	DuplicatesBySource map[string]int
}

// PlanRunEventMigration validates and deduplicates legacy run-event rows for
// one run. Identical duplicate rows across og_objects and choir_events are
// migrated once; conflicting duplicates are refused. The plan is sorted in
// the legacy reader order (seq, stream_seq, ordinal).
func PlanRunEventMigration(computerID, ownerID, runID string, rows []StoreEventRow) (RunMigrationPlan, error) {
	identity := historycatalog.LogicalIdentity{
		Kind: RunEventsKind, Schema: RunEventsSchema,
		ComputerID: computerID, OwnerID: ownerID, StreamKey: runID,
	}
	if err := identity.Validate(); err != nil {
		return RunMigrationPlan{}, err
	}
	plan := RunMigrationPlan{Identity: identity, KeptBySource: map[string]int{}, DuplicatesBySource: map[string]int{}}
	sourceRank := func(source string) (int, bool) {
		switch source {
		case SourceObjectGraph:
			return 0, true
		case SourceEventTable:
			return 1, true
		default:
			return 0, false
		}
	}
	type candidate struct {
		row  StoreEventRow
		body []byte
		hash string
		rank int
	}
	cands := make([]candidate, 0, len(rows))
	for i, row := range rows {
		rank, ok := sourceRank(row.Source)
		if !ok {
			return RunMigrationPlan{}, fmt.Errorf("%w: row %d has unknown source %q", ErrMigrationConflict, i, row.Source)
		}
		if strings.TrimSpace(row.CanonicalID) == "" {
			return RunMigrationPlan{}, fmt.Errorf("%w: row %d has no canonical id", ErrMigrationConflict, i)
		}
		if err := row.Ordinal.Validate(); err != nil {
			return RunMigrationPlan{}, fmt.Errorf("%w: row %d: %v", ErrMigrationConflict, i, err)
		}
		if row.Event.RunID != runID || row.Event.OwnerID != ownerID {
			return RunMigrationPlan{}, fmt.Errorf("%w: row %d scope does not match run/owner", ErrMigrationConflict, i)
		}
		if row.Event.Seq < 0 || row.Event.StreamSeq < 0 {
			return RunMigrationPlan{}, fmt.Errorf("%w: row %d has negative seq", ErrMigrationConflict, i)
		}
		body := append([]byte(nil), row.ObjectBody...)
		if len(body) == 0 {
			var err error
			body, err = json.Marshal(row.Event)
			if err != nil {
				return RunMigrationPlan{}, err
			}
		}
		var decoded types.EventRecord
		if err := json.Unmarshal(body, &decoded); err != nil {
			return RunMigrationPlan{}, fmt.Errorf("%w: row %d body: %v", ErrMigrationConflict, i, err)
		}
		if !sameRecord(decoded, row.Event) {
			return RunMigrationPlan{}, fmt.Errorf("%w: row %d body disagrees with decoded event", ErrMigrationConflict, i)
		}
		cands = append(cands, candidate{row: row, body: body, hash: shaHex(body), rank: rank})
	}
	// Stable sort puts og_objects before choir_events and preserves input
	// order inside a source, matching unionEvents' precedence.
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].rank != cands[j].rank {
			return cands[i].rank < cands[j].rank
		}
		return false
	})
	seenCanonical := map[string]PlannedRunEvent{}
	seenOrdinal := map[historycatalog.OpOrdinal]string{}
	for _, c := range cands {
		if prev, dup := seenCanonical[c.row.CanonicalID]; dup {
			if prev.Ordinal != c.row.Ordinal || prev.ContentSHA256 != c.hash || !sameRecord(prev.Event, c.row.Event) {
				return RunMigrationPlan{}, fmt.Errorf("%w: duplicate %s differs between %q and %q", ErrMigrationConflict, c.row.CanonicalID, prev.Source, c.row.Source)
			}
			plan.Duplicates++
			plan.DuplicatesBySource[c.row.Source]++
			continue
		}
		if owner, ok := seenOrdinal[c.row.Ordinal]; ok && owner != c.row.CanonicalID {
			return RunMigrationPlan{}, fmt.Errorf("%w: canonical ids %s and %s share ordinal %d:%d", ErrMigrationConflict, owner, c.row.CanonicalID, c.row.Ordinal.TapeSeq, c.row.Ordinal.OpIndex)
		}
		seenOrdinal[c.row.Ordinal] = c.row.CanonicalID
		ev := PlannedRunEvent{
			CanonicalID: c.row.CanonicalID, Source: c.row.Source, Ordinal: c.row.Ordinal,
			Event: c.row.Event, ContentSHA256: c.hash, ObjectBody: c.body,
		}
		seenCanonical[c.row.CanonicalID] = ev
		plan.KeptBySource[c.row.Source]++
	}
	for _, ev := range seenCanonical {
		plan.Events = append(plan.Events, ev)
	}
	sort.Slice(plan.Events, func(i, j int) bool {
		a, b := plan.Events[i], plan.Events[j]
		if a.Event.Seq != b.Event.Seq {
			return a.Event.Seq < b.Event.Seq
		}
		if a.Event.StreamSeq != b.Event.StreamSeq {
			return a.Event.StreamSeq < b.Event.StreamSeq
		}
		return historycatalog.CompareOrdinal(a.Ordinal, b.Ordinal) < 0
	})
	return plan, nil
}

// TapeBinding is the tape-proven data for one planned row: the computer event
// identity and digests, the two pin receipts on the tape, and the opaque host
// handle. It contains no host path or offset.
type TapeBinding struct {
	Ordinal              historycatalog.OpOrdinal
	EventID              string
	EventKind            string
	EventDigest          string
	PayloadDigest        string
	EventReceiptDigest   string
	PayloadReceiptDigest string
	ContentSHA256        string
	PrivacyClass         string
	OpaqueHandle         string
	EventReceiptJSON     []byte
	PayloadReceiptJSON   []byte
}

// BoundRunEvent is one catalog entry ready to record with both receipts.
type BoundRunEvent struct {
	Entry              historycatalog.Entry
	EventReceiptJSON   []byte
	PayloadReceiptJSON []byte
}

// Bind pairs every planned event with its tape binding. Every binding must
// match the planned ordinal and content hash, both receipt bytes must hash to
// their named digests, and the opaque handle must be opaque. A missing or
// extra binding is refused so a partially migrated stream cannot exist.
func (p RunMigrationPlan) Bind(bindings map[string]TapeBinding) ([]BoundRunEvent, error) {
	if len(bindings) != len(p.Events) {
		return nil, fmt.Errorf("%w: %d bindings for %d planned events", ErrMigrationConflict, len(bindings), len(p.Events))
	}
	out := make([]BoundRunEvent, 0, len(p.Events))
	for _, ev := range p.Events {
		b, ok := bindings[ev.CanonicalID]
		if !ok {
			return nil, fmt.Errorf("%w: no tape binding for %s", ErrMigrationConflict, ev.CanonicalID)
		}
		if b.Ordinal != ev.Ordinal {
			return nil, fmt.Errorf("%w: binding ordinal for %s differs from plan", ErrMigrationConflict, ev.CanonicalID)
		}
		if b.ContentSHA256 != ev.ContentSHA256 {
			return nil, fmt.Errorf("%w: binding content hash for %s differs from stored body", ErrMigrationConflict, ev.CanonicalID)
		}
		if len(b.EventReceiptJSON) == 0 || len(b.PayloadReceiptJSON) == 0 {
			return nil, fmt.Errorf("%w: binding for %s is missing pin receipts", ErrMigrationConflict, ev.CanonicalID)
		}
		if shaHex(b.EventReceiptJSON) != b.EventReceiptDigest || shaHex(b.PayloadReceiptJSON) != b.PayloadReceiptDigest {
			return nil, fmt.Errorf("%w: binding receipts for %s do not hash to named digests", ErrMigrationConflict, ev.CanonicalID)
		}
		entry := historycatalog.Entry{
			Ordinal: ev.Ordinal, LogicalSeq: ev.Event.Seq, StreamSeq: ev.Event.StreamSeq,
			CanonicalID: ev.CanonicalID, EventID: b.EventID, EventKind: b.EventKind,
			EventDigest: b.EventDigest, PayloadDigest: b.PayloadDigest,
			EventReceiptDigest: b.EventReceiptDigest, PayloadReceiptDigest: b.PayloadReceiptDigest,
			ContentSHA256: b.ContentSHA256, PrivacyClass: b.PrivacyClass, OpaqueHandle: b.OpaqueHandle,
		}
		if err := entry.Validate(); err != nil {
			return nil, fmt.Errorf("%w: entry for %s: %v", ErrMigrationConflict, ev.CanonicalID, err)
		}
		out = append(out, BoundRunEvent{Entry: entry, EventReceiptJSON: b.EventReceiptJSON, PayloadReceiptJSON: b.PayloadReceiptJSON})
	}
	return out, nil
}
