package computerevent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// ProjectorVersionV1 is the first complete-tape projector. It is distinct
	// from ReducerVersion (head algebra). Replay must bind this version so
	// restored rows do not depend on whichever binary happens to run.
	ProjectorVersionV1 = 1
	ProjectionBatchV1  = 1

	// ProjectorVersionV2 adds reducer-backed snapshots for runtime/control
	// tables that were historically written outside the event tape. V1 remains
	// readable so existing desktop/OG events stay replayable.
	ProjectorVersionV2 = 2
	ProjectionBatchV2  = 2

	// ProjectionBatchV3 is a batch in which an object op may carry its body as
	// raw JSON in "body_json" instead of base64 in "body"
	// (docs/design/object-bodies-inline-on-the-tape-2026-11-15.md). The projector
	// did not change, so it pairs with ProjectorVersionV2. A binary that
	// predates the reader refuses this version at Validate, which is the fence:
	// without it such a binary would read an inline op as a bodyless object.
	// Nothing writes this version yet; the reader ships first.
	ProjectionBatchV3 = 3

	ProjectionOpDesktopState   = "desktop_state_recorded"
	ProjectionOpObject         = "object_recorded"
	ProjectionOpObjectEdge     = "object_edge_recorded"
	ProjectionOpRunMemoryEntry = "run_memory_entry_recorded"
	// ProjectionOpRunMemoryEntries is several entries of one run in one op: a
	// turn's messages written together (K7 W1, run memory written once a
	// turn). Its body is a RunMemoryEntriesProjection; every entry projects
	// exactly as a ProjectionOpRunMemoryEntry op would. A binary that predates
	// it refuses the batch at Validate (unknown kind), which is the fence: it
	// cannot replay a tape that holds the form. Tapes written before it hold
	// only the single-entry kind, which every binary still reads.
	ProjectionOpRunMemoryEntries           = "run_memory_entries_recorded"
	ProjectionOpSelfDevelopmentStartIntent = "self_development_start_intent_recorded"
	ProjectionOpSelfDevelopmentOperation   = "self_development_operation_recorded"
	ProjectionOpTextureAgentMutation       = "texture_agent_mutation_recorded"
	ProjectionOpTextureDocumentAlias       = "texture_document_alias_recorded"
	ProjectionOpTextureDocumentAliasDelete = "texture_document_alias_delete_recorded"
	ProjectionOpMediaProgress              = "media_progress_recorded"
	ProjectionOpMediaRecent                = "media_recent_recorded"
	ProjectionOpMediaRecentDelete          = "media_recent_delete_recorded"
	ProjectionOpUserPreference             = "user_preference_recorded"
	// ProjectionOpObjectRetire removes aged rows of named event kinds from the
	// working store; the rows stay on the sealed tape where they were recorded
	// (docs/design/object-graph-redesign-2026-10-30.md section 11.3).
	ProjectionOpObjectRetire = "object_retire_recorded"
	// ProjectionOpRunMemoryRetire removes the run_memory_entries of named,
	// finished runs from the working store; the entries stay on the sealed
	// tape in the batches that recorded them.
	ProjectionOpRunMemoryRetire = "run_memory_retire_recorded"
	// ProjectionOpActorWakeRetire removes aged, delivered (projected), no-fate
	// choir.actor_wake_outbox rows from the working store; the rows stay on
	// the sealed tape in the batches that recorded them.
	ProjectionOpActorWakeRetire = "actor_wake_outbox_retire_recorded"
	// ProjectionOpTextureSourceSetRetire stamps the authoritative version 2
	// source_set marker on verified computer-scoped choir.texture_revision
	// objects and removes their verified choir.source_ref
	// rows from the working store; the rows stay on the
	// sealed tape in the batches that recorded them.
	ProjectionOpTextureSourceSetRetire = "texture_source_set_retire_recorded"
	ProjectionOpColdEdgeRetire         = "cold_edge_retire"
	// ProjectionOpColdPackRetire compares archived versions before removal.
	ProjectionOpColdPackRetire = "cold_pack_retire_recorded"
	// ProjectionOpTextureSourceEntityRetire removes verified orphan versions.
	ProjectionOpTextureSourceEntityRetire = "texture_source_entity_retire_recorded"
	ProjectionBatchMediaType              = "application/vnd.choir.projection-batch+json"
)

var (
	ErrProjectionBatchInvalid = errors.New("computer event projection batch: invalid")
	ErrProjectionPoison       = errors.New("computer event projection: poison event cannot wedge the computer")
	// ErrProjectionBatchUnreadable: a sealed batch on the tape does not parse
	// (the redaction splice, redaction.go). Its event advanced the head with
	// no state change; replay and recovery go on, a live writer is told.
	ErrProjectionBatchUnreadable = errors.New("computer event projection batch: sealed payload does not parse; applied as no change")
	ErrSQLDuringResolve          = errors.New("computer event projection: SQL executor used during payload resolve")
	ErrProjectionPresence        = errors.New("computer event projection: session presence is not a tape payload")
)

var projectionOpKinds = map[string]struct{}{
	ProjectionOpDesktopState:               {},
	ProjectionOpObject:                     {},
	ProjectionOpObjectEdge:                 {},
	ProjectionOpRunMemoryEntry:             {},
	ProjectionOpRunMemoryEntries:           {},
	ProjectionOpSelfDevelopmentStartIntent: {},
	ProjectionOpSelfDevelopmentOperation:   {},
	ProjectionOpTextureAgentMutation:       {},
	ProjectionOpTextureDocumentAlias:       {},
	ProjectionOpTextureDocumentAliasDelete: {},
	ProjectionOpMediaProgress:              {},
	ProjectionOpMediaRecent:                {},
	ProjectionOpMediaRecentDelete:          {},
	ProjectionOpUserPreference:             {},
	ProjectionOpObjectRetire:               {},
	ProjectionOpRunMemoryRetire:            {},
	ProjectionOpActorWakeRetire:            {},
	ProjectionOpTextureSourceSetRetire:     {},
	ProjectionOpTextureSourceEntityRetire:  {},
	ProjectionOpColdPackRetire:             {},
	ProjectionOpColdEdgeRetire:             {},
}

func isProjectionV2OnlyKind(kind string) bool {
	switch kind {
	case ProjectionOpRunMemoryEntry, ProjectionOpRunMemoryEntries, ProjectionOpSelfDevelopmentStartIntent, ProjectionOpSelfDevelopmentOperation, ProjectionOpTextureAgentMutation, ProjectionOpTextureDocumentAlias, ProjectionOpTextureDocumentAliasDelete,
		ProjectionOpMediaProgress, ProjectionOpMediaRecent, ProjectionOpMediaRecentDelete, ProjectionOpUserPreference, ProjectionOpObjectRetire, ProjectionOpRunMemoryRetire, ProjectionOpActorWakeRetire, ProjectionOpTextureSourceSetRetire, ProjectionOpTextureSourceEntityRetire, ProjectionOpColdPackRetire, ProjectionOpColdEdgeRetire:
		return true
	default:
		return false
	}
}

// ProjectionOp is one mutation inside an atomic batch. Intermediate heads
// between ops in the same batch are not restore targets; the whole batch is.
type ProjectionOp struct {
	Kind        string          `json:"kind"`
	CanonicalID string          `json:"canonical_id,omitempty"`
	Table       string          `json:"table,omitempty"`
	Body        json.RawMessage `json:"body,omitempty"`
}

// RunMemoryEntryProjection is the canonical row snapshot for a run memory
// entry. JSON strings mirror the SQL LONGTEXT columns exactly; the projector
// never reconstructs provider-facing content from an alternate representation.
type RunMemoryEntryProjection struct {
	EntryID          string `json:"entry_id"`
	RunID            string `json:"loop_id"`
	OwnerID          string `json:"owner_id"`
	AgentID          string `json:"agent_id"`
	ParentEntryID    string `json:"parent_entry_id"`
	Seq              int64  `json:"seq"`
	Kind             string `json:"kind"`
	Role             string `json:"role"`
	MessageJSON      string `json:"message_json"`
	Summary          string `json:"summary"`
	FirstKeptEntryID string `json:"first_kept_entry_id"`
	TokensBefore     int    `json:"tokens_before"`
	Reason           string `json:"reason"`
	Model            string `json:"model"`
	DetailsJSON      string `json:"details_json"`
	CreatedAt        string `json:"created_at"`
}

// RunMemoryEntriesMax is the most entries one ProjectionOpRunMemoryEntries op
// holds. The writer splits a longer list into several ops in order; a reader
// refuses a longer one. It bounds what one op can ask a projector to do.
const RunMemoryEntriesMax = 32

// RunMemoryEntriesProjection is the body of a ProjectionOpRunMemoryEntries op:
// the entries in write order, which is seq order for one run.
type RunMemoryEntriesProjection struct {
	Entries []RunMemoryEntryProjection `json:"entries"`
}

// DecodeRunMemoryEntries parses and bounds the body of a
// ProjectionOpRunMemoryEntries op: between one and RunMemoryEntriesMax entries.
func DecodeRunMemoryEntries(body json.RawMessage) (RunMemoryEntriesProjection, error) {
	var p RunMemoryEntriesProjection
	if err := json.Unmarshal(body, &p); err != nil {
		return RunMemoryEntriesProjection{}, fmt.Errorf("decode run memory entries: %w", err)
	}
	if len(p.Entries) == 0 {
		return RunMemoryEntriesProjection{}, fmt.Errorf("run memory entries op holds no entries")
	}
	if len(p.Entries) > RunMemoryEntriesMax {
		return RunMemoryEntriesProjection{}, fmt.Errorf("run memory entries op holds %d entries, the most is %d", len(p.Entries), RunMemoryEntriesMax)
	}
	return p, nil
}

// SelfDevelopmentStartIntentProjection is the canonical row snapshot for a
// start-intent idempotency binding.
type SelfDevelopmentStartIntentProjection struct {
	ComputerID        string `json:"computer_id"`
	IdempotencyKey    string `json:"idempotency_key"`
	RequestCommitment string `json:"request_commitment"`
	CreatedAt         string `json:"created_at"`
}

// SelfDevelopmentOperationProjection is the canonical row snapshot for one
// self-development operation. ExpectedState is a live CAS precondition and is
// omitted from imported snapshots; it is not a persisted table column.
type SelfDevelopmentOperationProjection struct {
	OperationID            string  `json:"operation_id"`
	IdempotencyKey         string  `json:"idempotency_key"`
	RequestCommitment      string  `json:"request_commitment"`
	ComputerID             string  `json:"computer_id"`
	TrajectoryID           string  `json:"trajectory_id"`
	CapsuleID              string  `json:"capsule_id"`
	BaseHead               string  `json:"base_head"`
	PromptArtifactRef      string  `json:"prompt_artifact_ref"`
	BundleDigest           string  `json:"bundle_digest"`
	ReleaseDigest          string  `json:"release_digest"`
	CodeRef                string  `json:"code_ref"`
	ArtifactProgramRef     string  `json:"artifact_program_ref"`
	VerifierRefsJSON       string  `json:"verifier_refs_json"`
	DecisionActor          string  `json:"decision_actor"`
	DecisionEvent          string  `json:"decision_event"`
	DecisionReceipt        string  `json:"decision_receipt"`
	DesiredHead            string  `json:"desired_head"`
	EffectiveHead          string  `json:"effective_head"`
	MaterializationReceipt string  `json:"materialization_receipt"`
	CheckpointRef          string  `json:"checkpoint_ref"`
	RouteCertificate       string  `json:"route_certificate"`
	RouteGeneration        *uint64 `json:"route_generation,omitempty"`
	RouteReceipt           string  `json:"route_receipt"`
	ModeReceipt            string  `json:"mode_receipt"`
	LifecycleReceipt       string  `json:"lifecycle_receipt"`
	State                  string  `json:"state"`
	TerminalError          string  `json:"terminal_error"`
	// LastIntentError is the most recent non-terminal intent refusal. It is
	// omitted while empty, so an event written before the field existed and
	// an event with no stamp are the same bytes and both project an empty
	// column (docs/problems/selfdev-operations-replay-not-equivalent-2026-10-23.md).
	LastIntentError string `json:"last_intent_error,omitempty"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
	// Kind, PackageReleaseID and PackageInstallID are omitted while empty,
	// like LastIntentError: an event written before they existed and an
	// event without them are the same bytes (a platform operation).
	Kind             string `json:"kind,omitempty"`
	PackageReleaseID string `json:"package_release_id,omitempty"`
	PackageInstallID string `json:"package_install_id,omitempty"`
	ExpectedState    string `json:"expected_state,omitempty"`
}

// TextureAgentMutationProjection is the canonical row snapshot for Texture's
// lifecycle/idempotency row. Expected* fields are live transition guards and
// are not table columns.
type TextureAgentMutationProjection struct {
	DocID               string   `json:"doc_id"`
	RunID               string   `json:"loop_id"`
	OwnerID             string   `json:"owner_id"`
	ComputerID          string   `json:"computer_id"`
	State               string   `json:"state"`
	ScheduledMessageSeq int64    `json:"scheduled_message_seq"`
	RevisionID          string   `json:"revision_id"`
	CreatedAt           string   `json:"created_at"`
	CompletedAt         *string  `json:"completed_at,omitempty"`
	ExpectedStates      []string `json:"expected_states,omitempty"`
	RequireRevision     *bool    `json:"require_revision,omitempty"`
	CreateOnly          bool     `json:"create_only,omitempty"`
}

// ProjectionBatch is the durable unit Project applies inside Finalize's SQL
// transaction. Payload bytes are already resolved; this value is SQL-only.
type ProjectionBatch struct {
	Version          int            `json:"version"`
	ProjectorVersion int            `json:"projector_version"`
	ComputerID       string         `json:"computer_id"`
	EventID          string         `json:"event_id"`
	EventDigest      string         `json:"event_digest"`
	Ops              []ProjectionOp `json:"ops"`
	// Unreadable marks the stand-in for a sealed payload that does not
	// parse: no ops, never encoded, never on the tape.
	Unreadable bool `json:"-"`
}

// ObjectRetireKindEvent is the only object kind a retirement may name for
// now: a retirement of any other class needs its own design (it can drop
// state a reader needs, where an aged event line is a trace). In particular a
// Texture revision named by a choir.lifecycle_command (stored_result
// revision_id) must never be retired: the command's replay rebuilds it by id.
const ObjectRetireKindEvent = "choir.event"

// Phase filters of an ObjectRetireProjection, on the event payload's phase
// (the store keeps the phase in the payload, not in EventRecord.Phase).
const (
	// ObjectRetirePhaseAny retires a matching event whatever its phase.
	ObjectRetirePhaseAny = ""
	// ObjectRetirePhaseNone retires only an event with no phase.
	ObjectRetirePhaseNone = "none"
	// ObjectRetirePhaseSome retires only an event with a phase.
	ObjectRetirePhaseSome = "some"
)

// ObjectRetireKeepRunAcceptance keeps the events a stored run acceptance
// cites in its evidence (owner, 2026-10-31: tool results go after seven days,
// except those accepted evidence cites).
const ObjectRetireKeepRunAcceptance = "run_acceptance"

// ObjectRetireMaxSlice is the longest time slice one retire op may name. The
// slice bounds the rows an op reads and removes (the apply holds the event
// lock), and the op is as deterministic as the slice is exact.
const ObjectRetireMaxSlice = 24 * time.Hour

// ObjectRetireProjection is the body of a ProjectionOpObjectRetire op: remove
// every row of ObjectKind, from the working store, whose event kind is in
// EventKinds, whose updated_at is in the half-open slice
// [UpdatedFrom, UpdatedBefore), and whose payload phase matches Phase. The
// slice is in the body, never the wall clock at apply, so live apply and
// replay remove the same rows at the same tape position.
type ObjectRetireProjection struct {
	ObjectKind    string   `json:"object_kind"`
	EventKinds    []string `json:"event_kinds"`
	UpdatedFrom   string   `json:"updated_from"`
	UpdatedBefore string   `json:"updated_before"`
	Phase         string   `json:"phase,omitempty"`
	// KeepCited, when ObjectRetireKeepRunAcceptance, keeps every matching
	// row whose event a stored run acceptance cites. An op without it (every
	// op recorded before 2026-10-31) applies as it always did.
	KeepCited string `json:"keep_cited,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// ObjectRetirableEventKinds are the only event kinds a retire op may name:
// the kinds the daily job has emitted since the op existed (tool.invoked,
// texture.agent_revision.progress, loop.progress, desk.cell, desk.egress,
// tool.result: every group of telemetryRetireGroups in each version of
// internal/store/telemetry_retire.go, read from git history; K7 R1 added none). A retire op naming any other kind is refused at
// validation, on the live apply and on replay alike, so a kind that holds, or
// could become, evidence for a score (a forecast outcome, a lesson, a model or
// search provenance line, a trust or disclosure record) cannot be retired by
// any op, whatever wrote it. Widening this list is the retention decision of
// types.RetentionOf together with its reader audit; a store test fails when
// the two lists differ. An op already on a tape names only kinds of this list.
var ObjectRetirableEventKinds = []string{
	"tool.invoked", "texture.agent_revision.progress", "loop.progress",
	"desk.cell", "desk.egress", "tool.result",
}

// DecodeObjectRetire parses and validates a retire body.
func DecodeObjectRetire(body json.RawMessage) (ObjectRetireProjection, error) {
	var p ObjectRetireProjection
	if err := json.Unmarshal(body, &p); err != nil {
		return ObjectRetireProjection{}, fmt.Errorf("decode object retire: %w", err)
	}
	if err := p.Validate(); err != nil {
		return ObjectRetireProjection{}, err
	}
	return p, nil
}

// Validate refuses an empty kind list, a missing, zero or unparseable bound,
// a slice that is empty, reversed or longer than ObjectRetireMaxSlice, an
// unknown phase filter and any object kind but choir.event.
func (p ObjectRetireProjection) Validate() error {
	if p.ObjectKind != ObjectRetireKindEvent {
		return fmt.Errorf("object retire: object_kind %q is not %q", p.ObjectKind, ObjectRetireKindEvent)
	}
	if len(p.EventKinds) == 0 {
		return fmt.Errorf("object retire: event_kinds is empty")
	}
	for _, k := range p.EventKinds {
		if strings.TrimSpace(k) == "" || k != strings.TrimSpace(k) {
			return fmt.Errorf("object retire: event kind %q is blank or padded", k)
		}
		if !slices.Contains(ObjectRetirableEventKinds, k) {
			return fmt.Errorf("object retire: event kind %q is not retirable", k)
		}
	}
	if _, _, err := p.Slice(); err != nil {
		return err
	}
	if p.KeepCited != "" && p.KeepCited != ObjectRetireKeepRunAcceptance {
		return fmt.Errorf("object retire: unknown keep_cited %q", p.KeepCited)
	}
	switch p.Phase {
	case ObjectRetirePhaseAny, ObjectRetirePhaseNone, ObjectRetirePhaseSome:
	default:
		return fmt.Errorf("object retire: unknown phase filter %q", p.Phase)
	}
	return nil
}

// Slice is the half-open [from, before) slice as UTC times; neither is zero,
// from is before before, and the slice is at most ObjectRetireMaxSlice.
func (p ObjectRetireProjection) Slice() (from, before time.Time, err error) {
	parse := func(name, raw string) (time.Time, error) {
		t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
		if err != nil {
			return time.Time{}, fmt.Errorf("object retire: %s: %w", name, err)
		}
		if t.IsZero() || t.Year() < 2000 {
			return time.Time{}, fmt.Errorf("object retire: %s is the zero time", name)
		}
		return t.UTC(), nil
	}
	if from, err = parse("updated_from", p.UpdatedFrom); err != nil {
		return time.Time{}, time.Time{}, err
	}
	if before, err = parse("updated_before", p.UpdatedBefore); err != nil {
		return time.Time{}, time.Time{}, err
	}
	if !from.Before(before) {
		return time.Time{}, time.Time{}, fmt.Errorf("object retire: updated_from is not before updated_before")
	}
	if before.Sub(from) > ObjectRetireMaxSlice {
		return time.Time{}, time.Time{}, fmt.Errorf("object retire: the slice is longer than %s", ObjectRetireMaxSlice)
	}
	return from, before, nil
}

// ActorWakeRetireKindOutbox is the only object kind an actor wake outbox
// retirement may name. A retire op for any other kind is refused at validation,
// live and on replay alike.
const ActorWakeRetireKindOutbox = "choir.actor_wake_outbox"

// ActorWakeRetireMaxSlice is the longest time slice one actor wake outbox
// retire op may name. The slice bounds the rows an op reads and removes and is
// recorded in the body, never read from the wall clock at apply, so live apply
// and replay remove the same rows.
const ActorWakeRetireMaxSlice = 24 * time.Hour

// ActorWakeRetireMaxRows is the most rows one actor wake outbox retire op
// deletes in one transaction, and the largest MaxRows an op body may name. A
// dense slice is split across several bounded ops: the select orders matching
// rows by (updated_at, canonical_id) and stops at EffectiveMaxRows, a strict
// total order, so live apply and replay delete the same rows even when more
// rows share one updated_at.
const ActorWakeRetireMaxRows = 5000

// ActorWakeRetireWindow is how long a delivered actor wake outbox row stays
// before retirement. A retire op's UpdatedBefore must be at or before the
// recording event's occurred_at minus this window: validated before the CAS
// and again at apply, so a slice inside the window is refused before it can
// become canonical and poison the tape.
const ActorWakeRetireWindow = 7 * 24 * time.Hour

// ActorWakeRetireProjection is the body of a ProjectionOpActorWakeRetire op:
// remove from the working store the first MaxRows (ordered by updated_at,
// canonical_id) choir.actor_wake_outbox rows whose updated_at is in the
// half-open slice [UpdatedFrom, UpdatedBefore), that are not tombstoned, carry
// valid JSON metadata with projected = true (the delivered form) and have no
// fate (json_extract(metadata, '$.fate') IS NULL). Rows with a fate
// (dispatch_exhausted, interrupted_by_restart), unprojected rows and tombstones
// stay. MaxRows omitted or zero means ActorWakeRetireMaxRows.
type ActorWakeRetireProjection struct {
	ObjectKind    string `json:"object_kind"`
	UpdatedFrom   string `json:"updated_from"`
	UpdatedBefore string `json:"updated_before"`
	MaxRows       int    `json:"max_rows,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// EffectiveMaxRows is the bound the op applies: MaxRows when set, else
// ActorWakeRetireMaxRows.
func (p ActorWakeRetireProjection) EffectiveMaxRows() int {
	if p.MaxRows == 0 {
		return ActorWakeRetireMaxRows
	}
	return p.MaxRows
}

// DecodeActorWakeRetire parses and validates an actor wake outbox retire body.
func DecodeActorWakeRetire(body json.RawMessage) (ActorWakeRetireProjection, error) {
	var p ActorWakeRetireProjection
	if err := json.Unmarshal(body, &p); err != nil {
		return ActorWakeRetireProjection{}, fmt.Errorf("decode actor wake outbox retire: %w", err)
	}
	if err := p.Validate(); err != nil {
		return ActorWakeRetireProjection{}, err
	}
	return p, nil
}

// Validate refuses any object kind but choir.actor_wake_outbox, a missing,
// zero or unparseable bound, and an empty, reversed or over-a-day slice.
func (p ActorWakeRetireProjection) Validate() error {
	if p.ObjectKind != ActorWakeRetireKindOutbox {
		return fmt.Errorf("actor wake outbox retire: object_kind %q is not %q", p.ObjectKind, ActorWakeRetireKindOutbox)
	}
	if _, _, err := p.Slice(); err != nil {
		return err
	}
	if p.MaxRows < 0 || p.MaxRows > ActorWakeRetireMaxRows {
		return fmt.Errorf("actor wake outbox retire: max_rows %d is outside 0..%d", p.MaxRows, ActorWakeRetireMaxRows)
	}
	return nil
}

// Slice is the half-open [from, before) slice as UTC times; neither is zero,
// from is before before, and the slice is at most ActorWakeRetireMaxSlice.
func (p ActorWakeRetireProjection) Slice() (from, before time.Time, err error) {
	parse := func(name, raw string) (time.Time, error) {
		t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
		if err != nil {
			return time.Time{}, fmt.Errorf("actor wake outbox retire: %s: %w", name, err)
		}
		if t.IsZero() || t.Year() < 2000 {
			return time.Time{}, fmt.Errorf("actor wake outbox retire: %s is the zero time", name)
		}
		return t.UTC(), nil
	}
	if from, err = parse("updated_from", p.UpdatedFrom); err != nil {
		return time.Time{}, time.Time{}, err
	}
	if before, err = parse("updated_before", p.UpdatedBefore); err != nil {
		return time.Time{}, time.Time{}, err
	}
	if !from.Before(before) {
		return time.Time{}, time.Time{}, fmt.Errorf("actor wake outbox retire: updated_from is not before updated_before")
	}
	if before.Sub(from) > ActorWakeRetireMaxSlice {
		return time.Time{}, time.Time{}, fmt.Errorf("actor wake outbox retire: the slice is longer than %s", ActorWakeRetireMaxSlice)
	}
	return from, before, nil
}

// ValidateRecordedAt enforces the 7-day retention age against the recording
// event's occurred_at: a missing/zero timestamp is refused rather than
// bypassing the check, and UpdatedBefore must be at or before recordedAt minus
// ActorWakeRetireWindow. This is the shared rule the pre-CAS/dry-run
// validation and projectActorWakeRetire both enforce.
func (p ActorWakeRetireProjection) ValidateRecordedAt(recordedAt time.Time) error {
	_, before, err := p.Slice()
	if err != nil {
		return err
	}
	if recordedAt.IsZero() {
		return fmt.Errorf("actor wake outbox retire: recorded_at is required")
	}
	if before.After(recordedAt.UTC().Add(-ActorWakeRetireWindow)) {
		return fmt.Errorf("actor wake outbox retire: updated_before %s is within retention window of %s", p.UpdatedBefore, recordedAt.UTC().Format(time.RFC3339Nano))
	}
	return nil
}

// ValidateProjectionBatchRecordedAt validates every ProjectionOpActorWakeRetire
// op in batch against the event's recorded time before the batch can reach the
// canonical CAS. Refusals wrap ErrProjectionBatchInvalid.
func ValidateProjectionBatchRecordedAt(batch *ProjectionBatch, recordedAt time.Time) error {
	if batch == nil {
		return nil
	}
	for i, op := range batch.Ops {
		if strings.TrimSpace(op.Kind) != ProjectionOpActorWakeRetire {
			continue
		}
		p, err := DecodeActorWakeRetire(op.Body)
		if err != nil {
			return fmt.Errorf("%w: op %d: %v", ErrProjectionBatchInvalid, i, err)
		}
		if err := p.ValidateRecordedAt(recordedAt); err != nil {
			return fmt.Errorf("%w: op %d: %v", ErrProjectionBatchInvalid, i, err)
		}
	}
	return nil
}

type eventOccurredAtKey struct{}

// WithEventOccurredAt attaches a prepared event's occurred_at to ctx so the
// store's dry run validates timestamp-guarded ops against the same time
// finalize and replay use. A missing value is the zero time, which those ops
// refuse closed.
func WithEventOccurredAt(ctx context.Context, occurredAt time.Time) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, eventOccurredAtKey{}, occurredAt)
}

// EventOccurredAtFromContext returns the occurred_at attached by
// WithEventOccurredAt, or the zero time when none was provided.
func EventOccurredAtFromContext(ctx context.Context) time.Time {
	if ctx == nil {
		return time.Time{}
	}
	at, _ := ctx.Value(eventOccurredAtKey{}).(time.Time)
	return at
}

// RunMemoryRetireMaxRuns bounds the runs one run-memory retire op names.
const RunMemoryRetireMaxRuns = 100

// RunMemoryRetireProjection is the body of a ProjectionOpRunMemoryRetire op:
// remove from the working store every run_memory_entries row whose loop_id is
// in RunIDs and whose kind is not in KeepKinds. The decision that a run is
// finished, old enough and not an actor's latest is made by the emitter and
// recorded here as the explicit run list, so live apply and replay remove the
// same rows whatever state a replay holds at that tape position.
type RunMemoryRetireProjection struct {
	RunIDs    []string `json:"run_ids"`
	KeepKinds []string `json:"keep_kinds,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

// DecodeRunMemoryRetire parses and validates a run-memory retire body.
func DecodeRunMemoryRetire(body json.RawMessage) (RunMemoryRetireProjection, error) {
	var p RunMemoryRetireProjection
	if err := json.Unmarshal(body, &p); err != nil {
		return RunMemoryRetireProjection{}, fmt.Errorf("decode run memory retire: %w", err)
	}
	if err := p.Validate(); err != nil {
		return RunMemoryRetireProjection{}, err
	}
	return p, nil
}

// Validate refuses an empty run list, one over RunMemoryRetireMaxRuns, and a
// blank or padded run id or kind.
func (p RunMemoryRetireProjection) Validate() error {
	if len(p.RunIDs) == 0 || len(p.RunIDs) > RunMemoryRetireMaxRuns {
		return fmt.Errorf("run memory retire: %d run ids, want 1 to %d", len(p.RunIDs), RunMemoryRetireMaxRuns)
	}
	for _, list := range [][]string{p.RunIDs, p.KeepKinds} {
		for _, v := range list {
			if strings.TrimSpace(v) == "" || v != strings.TrimSpace(v) {
				return fmt.Errorf("run memory retire: %q is blank or padded", v)
			}
		}
	}
	return nil
}

// TextureSourceSetRetireMaxRevisions is the most revisions one
// ProjectionOpTextureSourceSetRetire op may name.
const TextureSourceSetRetireMaxRevisions = 128

// TextureSourceSetRetireEntry names one computer-scoped Texture revision whose
// verified source rows are retired, with the caller run id its version 2
// derivation uses (empty when the historical rows carried no created_run_id).
type TextureSourceSetRetireEntry struct {
	RevisionCanonicalID string `json:"revision_canonical_id"`
	RunID               string `json:"run_id"`
}

// TextureSourceSetRetireProjection is the body of a
// ProjectionOpTextureSourceSetRetire op. Revisions is strictly ascending by
// RevisionCanonicalID (unique choir.texture_revision canonical ids), non-empty
// and at most TextureSourceSetRetireMaxRevisions. The apply verifies each
// revision's surviving rows against its own projection with the recorded run
// id and spares any revision that cannot be independently verified.
//
// AcceptEarlierRowTimes says that a row may carry a created_at earlier than its
// revision's and still be verified; everything else must be equal. A turn's rows
// were stamped by the caller before the store stamped the revision. It is on the
// op, so an op recorded without it replays under the exact comparison it was
// planned with.
type TextureSourceSetRetireProjection struct {
	Revisions             []TextureSourceSetRetireEntry `json:"revisions"`
	Reason                string                        `json:"reason,omitempty"`
	AcceptEarlierRowTimes bool                          `json:"accept_earlier_row_times,omitempty"`
}

// DecodeTextureSourceSetRetire parses and validates a source-set retirement
// body.
func DecodeTextureSourceSetRetire(body json.RawMessage) (TextureSourceSetRetireProjection, error) {
	var p TextureSourceSetRetireProjection
	if err := json.Unmarshal(body, &p); err != nil {
		return TextureSourceSetRetireProjection{}, fmt.Errorf("decode texture source set retire: %w", err)
	}
	if err := p.Validate(); err != nil {
		return TextureSourceSetRetireProjection{}, err
	}
	return p, nil
}

// Validate refuses an empty or oversized revision list, a revision id that is
// not a valid choir.texture_revision canonical id, list order that is not
// strictly ascending (a duplicate or out of order), and a padded run id.
func (p TextureSourceSetRetireProjection) Validate() error {
	if len(p.Revisions) == 0 || len(p.Revisions) > TextureSourceSetRetireMaxRevisions {
		return fmt.Errorf("texture source set retire: %d revisions, want 1 to %d", len(p.Revisions), TextureSourceSetRetireMaxRevisions)
	}
	prev := ""
	for i, entry := range p.Revisions {
		id := entry.RevisionCanonicalID
		if id == "" || id != strings.TrimSpace(id) {
			return fmt.Errorf("texture source set retire: revisions[%d] canonical id is blank or padded", i)
		}
		if !isValidTextureRevisionCanonicalID(id) {
			return fmt.Errorf("texture source set retire: revisions[%d] %q is not a valid choir.texture_revision canonical id", i, id)
		}
		if entry.RunID != strings.TrimSpace(entry.RunID) {
			return fmt.Errorf("texture source set retire: revisions[%d] run_id %q is padded", i, entry.RunID)
		}
		if i > 0 && id <= prev {
			return fmt.Errorf("texture source set retire: revisions[%d] %q is not strictly after %q", i, id, prev)
		}
		prev = id
	}
	return nil
}

// isValidTextureRevisionCanonicalID mirrors objectgraph.ParseCanonicalID for
// choir.texture_revision without importing internal/objectgraph into the
// guest-floor computerevent package.
func isValidTextureRevisionCanonicalID(id string) bool {
	parts := strings.Split(id, ":")
	if len(parts) != 4 || parts[0] != "obj" || parts[1] != "choir.texture_revision" || parts[3] == "" {
		return false
	}
	rawOwner, err := base64.RawURLEncoding.DecodeString(parts[2])
	return err == nil && strings.TrimSpace(string(rawOwner)) != ""
}

const TextureSourceEntityRetireMaxIDs = 256

// ProofVersion fixes the interpretation of dependencies for replay.
type TextureSourceEntityRetireProjection struct {
	OwnerID      string   `json:"owner_id"`
	ComputerID   string   `json:"computer_id"`
	ProofVersion int      `json:"proof_version"`
	CanonicalIDs []string `json:"canonical_ids"`
}

func (p TextureSourceEntityRetireProjection) Validate() error {
	if p.ProofVersion != 1 || p.OwnerID == "" || p.ComputerID == "" ||
		strings.TrimSpace(p.OwnerID) != p.OwnerID || strings.TrimSpace(p.ComputerID) != p.ComputerID ||
		len(p.CanonicalIDs) == 0 || len(p.CanonicalIDs) > TextureSourceEntityRetireMaxIDs {
		return fmt.Errorf("texture entity retirement: invalid proof, scope or count")
	}
	prefix := "obj:choir.source_entity:" + base64.RawURLEncoding.EncodeToString([]byte(p.OwnerID)) + ":key-"
	prev := ""
	for _, id := range p.CanonicalIDs {
		suffix, ok := strings.CutPrefix(id, prefix)
		if !ok || len(suffix) != 64 || strings.Trim(suffix, "0123456789abcdef") != "" || id <= prev {
			return fmt.Errorf("texture entity retirement: invalid or unordered entity id")
		}
		prev = id
	}
	return nil
}

func DecodeTextureSourceEntityRetire(body json.RawMessage) (TextureSourceEntityRetireProjection, error) {
	var p TextureSourceEntityRetireProjection
	if err := json.Unmarshal(body, &p); err != nil {
		return p, err
	}
	return p, p.Validate()
}

func (b ProjectionBatch) Validate() error {
	validVersion := (b.Version == ProjectionBatchV1 && b.ProjectorVersion == ProjectorVersionV1) ||
		(b.Version == ProjectionBatchV2 && b.ProjectorVersion == ProjectorVersionV2) ||
		(b.Version == ProjectionBatchV3 && b.ProjectorVersion == ProjectorVersionV2)
	if !validVersion {
		return fmt.Errorf("%w: unsupported version", ErrProjectionBatchInvalid)
	}
	if strings.TrimSpace(b.ComputerID) == "" || strings.TrimSpace(b.EventID) == "" {
		return fmt.Errorf("%w: computer/event identity required", ErrProjectionBatchInvalid)
	}
	if digest := strings.TrimSpace(b.EventDigest); digest != "" && !IsSHA256(digest) {
		return fmt.Errorf("%w: event digest", ErrProjectionBatchInvalid)
	}
	if len(b.Ops) == 0 && !b.Unreadable {
		return fmt.Errorf("%w: empty batch", ErrProjectionBatchInvalid)
	}
	for i, op := range b.Ops {
		kind := strings.TrimSpace(op.Kind)
		if kind == "" {
			return fmt.Errorf("%w: op %d missing kind", ErrProjectionBatchInvalid, i)
		}
		if _, ok := projectionOpKinds[kind]; !ok {
			return fmt.Errorf("%w: op %d unknown kind %q", ErrProjectionBatchInvalid, i, kind)
		}
		if b.Version == ProjectionBatchV1 && isProjectionV2OnlyKind(kind) {
			return fmt.Errorf("%w: op %d kind %q requires projection batch v2", ErrProjectionBatchInvalid, i, kind)
		}
		table := strings.TrimSpace(op.Table)
		if table == "desktop_sessions" || table == "desktop_session_presence" {
			return fmt.Errorf("%w: %s", ErrProjectionPresence, table)
		}
		if err := rejectProjectionPresence(op.Body); err != nil {
			return err
		}
		if kind == ProjectionOpObjectRetire {
			if _, err := DecodeObjectRetire(op.Body); err != nil {
				return fmt.Errorf("%w: op %d: %v", ErrProjectionBatchInvalid, i, err)
			}
		}
		if kind == ProjectionOpRunMemoryEntries {
			if _, err := DecodeRunMemoryEntries(op.Body); err != nil {
				return fmt.Errorf("%w: op %d: %v", ErrProjectionBatchInvalid, i, err)
			}
		}
		if kind == ProjectionOpRunMemoryRetire {
			if _, err := DecodeRunMemoryRetire(op.Body); err != nil {
				return fmt.Errorf("%w: op %d: %v", ErrProjectionBatchInvalid, i, err)
			}
		}
		if kind == ProjectionOpActorWakeRetire {
			if _, err := DecodeActorWakeRetire(op.Body); err != nil {
				return fmt.Errorf("%w: op %d: %v", ErrProjectionBatchInvalid, i, err)
			}
		}
		if kind == ProjectionOpColdEdgeRetire {
			p, err := DecodeColdEdgeRetire(op.Body)
			if err != nil {
				return fmt.Errorf("%w: op %d: %v", ErrProjectionBatchInvalid, i, err)
			}
			if p.ComputerID != b.ComputerID {
				return fmt.Errorf("%w: op %d: cold edge retirement computer mismatch", ErrProjectionBatchInvalid, i)
			}
		}
		if kind == ProjectionOpColdPackRetire {
			p, err := DecodeColdPackRetire(op.Body)
			if err != nil {
				return fmt.Errorf("%w: op %d: %v", ErrProjectionBatchInvalid, i, err)
			}
			if p.ComputerID != b.ComputerID {
				return fmt.Errorf("%w: op %d: cold pack retirement computer mismatch", ErrProjectionBatchInvalid, i)
			}
		}
		if kind == ProjectionOpTextureSourceEntityRetire {
			p, err := DecodeTextureSourceEntityRetire(op.Body)
			if err == nil && p.ComputerID != b.ComputerID {
				return fmt.Errorf("%w: op %d: entity retirement computer mismatch", ErrProjectionBatchInvalid, i)
			}
			if err != nil {
				return fmt.Errorf("%w: op %d: %v", ErrProjectionBatchInvalid, i, err)
			}
		}
		if kind == ProjectionOpTextureSourceSetRetire {
			if _, err := DecodeTextureSourceSetRetire(op.Body); err != nil {
				return fmt.Errorf("%w: op %d: %v", ErrProjectionBatchInvalid, i, err)
			}
		}
	}
	return nil
}

// DecodeProjectionBatch parses already-resolved plaintext. Callers must
// ResolvePayloads before this and before BeginTx.
func DecodeProjectionBatch(plaintext []byte) (ProjectionBatch, error) {
	var batch ProjectionBatch
	if err := json.Unmarshal(plaintext, &batch); err != nil {
		return ProjectionBatch{}, fmt.Errorf("%w: decode: %w", ErrProjectionBatchInvalid, err)
	}
	if err := batch.Validate(); err != nil {
		return ProjectionBatch{}, err
	}
	return batch, nil
}

func rejectProjectionPresence(body json.RawMessage) error {
	if len(body) == 0 {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil
	}
	for _, key := range []string{"last_input_at", "driver_until", "visibility_state", "is_driver"} {
		if _, ok := obj[key]; ok {
			return fmt.Errorf("%w: field %s", ErrProjectionPresence, key)
		}
	}
	return nil
}

// SQLExecutor is the transaction-scoped writer Project uses. ResolvePayloads
// must never receive one.
type SQLExecutor interface {
	Exec(query string, args ...any) error
}

// GuardNoSQL is a resolver-phase executor that fails closed if SQL is attempted.
type GuardNoSQL struct{}

func (GuardNoSQL) Exec(string, ...any) error { return ErrSQLDuringResolve }

// ClassifyProjectionFailure distinguishes decrypt/resolve failures (must happen
// before CAS) from post-CAS Project failures that would otherwise wedge the
// computer via ErrNeedsProjectionRepair retrying the same crash.
func ClassifyProjectionFailure(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrPayloadResolverRequired) || errors.Is(err, ErrPayloadDigestMismatch) ||
		errors.Is(err, ErrPayloadPrivacyMismatch) || errors.Is(err, ErrPayloadSQLBeforeResolve) ||
		errors.Is(err, ErrSQLDuringResolve) {
		return fmt.Errorf("%w: %w", ErrPayloadSQLBeforeResolve, err)
	}
	return fmt.Errorf("%w: %w", ErrProjectionPoison, err)
}

// TextureDocumentAliasProjection is the canonical row snapshot for a Texture
// document file-path alias.
type TextureDocumentAliasProjection struct {
	OwnerID    string `json:"owner_id"`
	ComputerID string `json:"computer_id"`
	SourcePath string `json:"source_path"`
	DocID      string `json:"doc_id"`
	CreatedAt  string `json:"created_at,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

// MediaProgressProjection is the canonical row snapshot for one media_progress
// row. Every field mirrors its SQL column verbatim (UpdatedAt is the DATETIME
// text, MediaIdentityHash the stored key), so the projector never derives a
// value and a seeded legacy row replays byte-for-byte
// (docs/problems/stock-ui-writes-make-a-computer-checkpoint-ineligible-2026-10-24.md).
type MediaProgressProjection struct {
	OwnerID           string  `json:"owner_id"`
	MediaKind         string  `json:"media_kind"`
	MediaIdentityHash string  `json:"media_identity_hash"`
	MediaIdentity     string  `json:"media_identity"`
	PositionSeconds   float64 `json:"position_seconds"`
	DurationSeconds   float64 `json:"duration_seconds"`
	PlaybackRate      float64 `json:"playback_rate"`
	UpdatedByDevice   string  `json:"updated_by_device"`
	UpdatedAt         string  `json:"updated_at"`
}

// MediaRecentProjection is the canonical row snapshot for one media_recents
// row, columns verbatim.
type MediaRecentProjection struct {
	OwnerID           string `json:"owner_id"`
	MediaKind         string `json:"media_kind"`
	MediaIdentityHash string `json:"media_identity_hash"`
	MediaIdentity     string `json:"media_identity"`
	Title             string `json:"title"`
	FileName          string `json:"file_name"`
	FilePath          string `json:"file_path"`
	SourceURL         string `json:"source_url"`
	MediaType         string `json:"media_type"`
	ContentID         string `json:"content_id"`
	OpenedAt          string `json:"opened_at"`
}

// MediaRecentDeleteProjection names one media_recents row by its primary
// key. The prune that keeps the newest recents per (owner, media_kind) is
// this op, so a replay removes exactly the rows the live store removed.
type MediaRecentDeleteProjection struct {
	OwnerID           string `json:"owner_id"`
	MediaKind         string `json:"media_kind"`
	MediaIdentityHash string `json:"media_identity_hash"`
}

// UserPreferenceProjection is the canonical row snapshot for one
// user_preferences row. ValueJSON is the stored LONGTEXT, not a re-encoding.
type UserPreferenceProjection struct {
	OwnerID       string `json:"owner_id"`
	PreferenceKey string `json:"preference_key"`
	ValueJSON     string `json:"value_json"`
	UpdatedAt     string `json:"updated_at"`
}
