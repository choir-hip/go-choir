package types

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
)

// EvidenceRecord is a durable piece of retrieved or generated material
// captured by an agent. It is intentionally generic so later citation,
// retrieval, and trace flows can interpret it without the schema trying to
// encode higher-level orchestration algorithms.
type EvidenceRecord struct {
	EvidenceID string          `json:"evidence_id"`
	OwnerID    string          `json:"owner_id"`
	AgentID    string          `json:"agent_id"`
	Kind       string          `json:"kind"`
	SourceURI  string          `json:"source_uri,omitempty"`
	Title      string          `json:"title,omitempty"`
	Content    string          `json:"content"`
	Metadata   json.RawMessage `json:"metadata,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
}

const CoagentSourcePacketSchemaV1 = "coagent_source_packet.v1"

const terminalRunOutcomeDigestDomain = "choir.terminal-run-outcome.v1"

// TerminalRunOutcomeSHA256 returns the canonical witness for one authoritative
// terminal RunRecord outcome. Length-prefixing each field makes the encoding
// unambiguous without normalizing or copying any outcome text.
func TerminalRunOutcomeSHA256(sourceRunID string, state RunState, result, runError string) string {
	digest := sha256.New()
	writeTerminalRunOutcomeDigestField(digest, terminalRunOutcomeDigestDomain)
	writeTerminalRunOutcomeDigestField(digest, sourceRunID)
	writeTerminalRunOutcomeDigestField(digest, string(state))
	writeTerminalRunOutcomeDigestField(digest, result)
	writeTerminalRunOutcomeDigestField(digest, runError)
	return hex.EncodeToString(digest.Sum(nil))
}

func writeTerminalRunOutcomeDigestField(digest hash.Hash, value string) {
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(value)))
	_, _ = digest.Write(size[:])
	_, _ = io.WriteString(digest, value)
}

// SourcePacket is the canonical update_coagent payload. It is a
// source packet, not a chat message: readable prose is a projection of this
// payload, while Texture may cite only Sources and Management may execute only
// execution_request Actions.
type SourcePacket struct {
	ReplyTo       string                `json:"reply_to,omitempty"` // Exact peer Cast record ID when several questions share a round.
	SchemaVersion string                `json:"schema_version"`
	Kind          string                `json:"kind"`
	Summary       string                `json:"summary,omitempty"`
	Claims        []CoagentPacketClaim  `json:"claims,omitempty"`
	Sources       []CoagentPacketSource `json:"sources,omitempty"`
	Actions       []CoagentPacketAction `json:"actions,omitempty"`
	Questions     []string              `json:"questions,omitempty"`
	Notes         []string              `json:"notes,omitempty"`
	// WorkDisposition settles the bound lifecycle work item (SMG 2026-10-06:
	// moved from the deleted report_to_texture typed tool onto the packet so
	// in-cell choir.ReportPacket can close work). open|completed|empty.
	WorkDisposition WorkItemStatus `json:"work_disposition,omitempty"`
	// PComplete is a final research Report's self-score: the desk's
	// probability that the Report answers every question the Cast asked,
	// stated before any settlement
	// (docs/archive/reports/icrl-calibration-experiment-2026-10-14.md).
	PComplete *float64 `json:"p_complete,omitempty"`
	// Recommendation is the typed final recommendation of a pre-story
	// subbeat Research reply (K27): new story, existing story or hold, matched
	// to its exact host assignment.
	CaptureLearningUpdate *CaptureLearningUpdate `json:"capture_learning_update,omitempty"`
	WorkingCast           *WorkingCast           `json:"working_cast,omitempty"`
	BeatDecision          *BeatDecision          `json:"beat_decision,omitempty"`
	FrontDecision         *FrontDecision         `json:"front_decision,omitempty"`
	SubbeatResearchReport `json:",omitempty"`
	Recommendation        *ResearchSubbeatRecommendation `json:"recommendation,omitempty"`
}

type CoagentPacketClaim struct {
	ClaimID            string   `json:"claim_id,omitempty"`
	Text               string   `json:"text"`
	SourceIDs          []string `json:"source_ids,omitempty"`
	Stance             string   `json:"stance,omitempty"`
	RecommendedSurface string   `json:"recommended_surface,omitempty"`
}

type CoagentPacketSource struct {
	SourceID       string                             `json:"source_id,omitempty"`
	Kind           string                             `json:"kind"`
	Target         CoagentPacketSourceTarget          `json:"target"`
	Selectors      []CoagentPacketSourceSelector      `json:"selectors,omitempty"`
	Excerpt        string                             `json:"excerpt,omitempty"`
	ReaderSnapshot *CoagentPacketSourceReaderSnapshot `json:"reader_snapshot,omitempty"`
	Evidence       CoagentPacketSourceEvidence        `json:"evidence,omitempty"`
}

type CoagentPacketSourceTarget struct {
	URI       string `json:"uri,omitempty"`
	Title     string `json:"title,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	// CaptureID names the capture the source's quotes were copied from
	// (choir.Read; Cut 2 unit 2a).
	CaptureID string `json:"capture_id,omitempty"`
}

type CoagentPacketSourceSelector struct {
	Kind   string  `json:"kind"`
	Quote  string  `json:"quote,omitempty"`
	Start  int     `json:"start,omitempty"`
	End    int     `json:"end,omitempty"`
	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
	Width  float64 `json:"width,omitempty"`
	Height float64 `json:"height,omitempty"`
}

type CoagentPacketSourceEvidence struct {
	State       string `json:"state,omitempty"`
	Confidence  string `json:"confidence,omitempty"`
	RightsScope string `json:"rights_scope,omitempty"`
}

type CoagentPacketSourceReaderSnapshot struct {
	TextContent       string `json:"text_content,omitempty"`
	SnapshotKind      string `json:"snapshot_kind,omitempty"`
	MediaType         string `json:"media_type,omitempty"`
	OriginalMediaType string `json:"original_media_type,omitempty"`
	SourceURL         string `json:"source_url,omitempty"`
	AccessScope       string `json:"access_scope,omitempty"`
	Truncated         bool   `json:"truncated,omitempty"`
}

type CoagentPacketAction struct {
	ActionID        string                        `json:"action_id,omitempty"`
	Type            string                        `json:"type"`
	Objective       string                        `json:"objective"`
	Inputs          map[string]any                `json:"inputs,omitempty"`
	ExpectedSources []CoagentPacketExpectedSource `json:"expected_sources,omitempty"`
	Safety          CoagentPacketActionSafety     `json:"safety,omitempty"`
}

type CoagentPacketExpectedSource struct {
	Kind     string `json:"kind"`
	Required bool   `json:"required,omitempty"`
}

type CoagentPacketActionSafety struct {
	MutationClass string `json:"mutation_class,omitempty"`
	Network       string `json:"network,omitempty"`
	FileMutation  string `json:"file_mutation,omitempty"`
}

type UpdateDisposition string

const (
	UpdatePending      UpdateDisposition = "pending"
	UpdateIncorporated UpdateDisposition = "incorporated"
	UpdateRejected     UpdateDisposition = "rejected"
	UpdateCancelled    UpdateDisposition = "cancelled"
	UpdateLate         UpdateDisposition = "late"
	// UpdateDelivered is the consume-at-commit terminal: the packet reached its
	// addressed activation and was folded into that activation's committed turn
	// without a semantic verdict. delivered never claims incorporation —
	// incorporated requires an explicit desk disposition carrying work refs.
	UpdateDelivered UpdateDisposition = "delivered"
)

// LifecyclePacketDirection distinguishes a producer's upward report from a
// controller's downward instruction. Direction is runtime-derived; model
// payloads never author it.
type LifecyclePacketDirection string

const (
	LifecyclePacketDirectionProducerReport LifecyclePacketDirection = "producer_report"
	LifecyclePacketDirectionControl        LifecyclePacketDirection = "control"
	// LifecyclePacketDirectionDirective is a record-derived desk-to-desk act
	// (directive{note, escalate, cast, retract}): agent+trajectory bound with
	// no work-item obligation. It follows the producer-report delivery shape
	// — pending → wake → ReconcileUpdateDelivery bind → consumed at the
	// recipient's next committed turn — minus control's work-item fingerprint.
	// Direction is runtime-derived; model payloads never author it.
	LifecyclePacketDirectionDirective LifecyclePacketDirection = "directive"
)

// WithinTextureTurnBoundary reports whether a Texture turn scheduled at
// scheduledSeq for runID consumes this report: it was dispatched to the
// activation (seq <= scheduledSeq) and is unclaimed or claimed by this run.
// The turn's commit and its cells' choir.Updates() both use this rule, so a
// cell never sees a report its turn cannot disposition.
func (p CoagentSourcePacket) WithinTextureTurnBoundary(runID string, scheduledSeq int64) bool {
	if scheduledSeq <= 0 || p.MessageSeq > scheduledSeq {
		return false
	}
	bound := strings.TrimSpace(p.DeliveredToRunID)
	return bound == "" || bound == strings.TrimSpace(runID)
}

// CoagentSourcePacket is the persisted delivery envelope for one addressed
// source packet. The Packet field is the canonical update_coagent payload; the
// surrounding fields are runtime-owned delivery/idempotency metadata.
type CoagentSourcePacket struct {
	UpdateID         string                   `json:"update_id"`
	ProducerUpdateID string                   `json:"producer_update_id,omitempty"`
	OwnerID          string                   `json:"owner_id"`
	ComputerID       string                   `json:"computer_id"`
	AgentID          string                   `json:"agent_id"`
	TargetAgentID    string                   `json:"target_agent_id"`
	ChannelID        string                   `json:"channel_id"`
	MessageSeq       int64                    `json:"message_seq"`
	TrajectoryID     string                   `json:"trajectory_id,omitempty"`
	Direction        LifecyclePacketDirection `json:"direction,omitempty"`
	// ControlBindingID authenticates the exact downward control occurrence that
	// authorizes a direction-specific upward report. It is runtime-derived.
	ControlBindingID    string         `json:"control_binding_id,omitempty"`
	ProducerWorkItemID  string         `json:"producer_work_item_id,omitempty"`
	TargetWorkItemID    string         `json:"target_work_item_id,omitempty"`
	WorkItemID          string         `json:"work_item_id,omitempty"` // legacy producer-work alias
	WorkDisposition     WorkItemStatus `json:"work_disposition,omitempty"`
	Role                string         `json:"role,omitempty"`
	SourceRunID         string         `json:"source_run_id,omitempty"`
	SourceOutcomeSHA256 string         `json:"source_outcome_sha256,omitempty"`
	PayloadDigest       string         `json:"payload_digest,omitempty"`
	// SourceRecordID links a record-derived packet to the commitment record
	// it was minted from (record-native RN3). Empty on producer/control
	// packets minted before the record-native cutover; the derived UpdateID
	// (recordID + ":packet") remains the dedupe identity either way.
	SourceRecordID    string            `json:"source_record_id,omitempty"`
	Disposition       UpdateDisposition `json:"disposition,omitempty"`
	DispositionRef    string            `json:"disposition_ref,omitempty"`
	DispositionReason string            `json:"disposition_reason,omitempty"`
	LifecycleVersion  int64             `json:"lifecycle_version,omitempty"`
	ReducerSeq        int64             `json:"reducer_seq,omitempty"`
	// ArrivalOrdinal is the durable computer-scoped FIFO position assigned when
	// this control entered the scheduling mailbox. Zero means unassigned
	// (pre-ordinal legacy row); the scheduler treats those as oldest-first.
	ArrivalOrdinal   int64        `json:"arrival_ordinal,omitempty"`
	Packet           SourcePacket `json:"packet"`
	Content          string       `json:"content"`
	CreatedAt        time.Time    `json:"created_at"`
	DeliveredToRunID string       `json:"delivered_to_loop_id,omitempty"`
	DeliveredAt      *time.Time   `json:"delivered_at,omitempty"`
	// DeliveryAttempts counts activation bindings under consume-at-commit
	// redelivery. Each stranded bind retry increments it; at the cap the packet
	// terminalizes as delivered with reason delivery_attempts_exhausted so a
	// poison packet cannot respawn the desk forever.
	DeliveryAttempts int `json:"delivery_attempts,omitempty"`
}

// LifecycleControlActorOccurrenceContent derives the canonical actor occurrence
// content for one persisted lifecycle update.
func LifecycleControlActorOccurrenceContent(update CoagentSourcePacket) string {
	updateID := strings.TrimSpace(update.UpdateID)
	if updateID == "" {
		return ""
	}
	identity := make([]byte, 0, len(updateID)+len(update.ProducerUpdateID)+64)
	for _, field := range []string{
		"choir:lifecycle-control-actor-occurrence:v2",
		updateID,
		strings.TrimSpace(update.ProducerUpdateID),
	} {
		identity = binary.AppendUvarint(identity, uint64(len(field)))
		identity = append(identity, field...)
	}
	digest := sha256.Sum256(identity)
	return "sha256:" + hex.EncodeToString(digest[:])
}

// LifecycleControlActorOccurrenceContentForIDs is the same identity hash at
// the field level, for callers that have only the packet's identity fields
// (e.g. an index-scan row) rather than a hydrated packet.
func LifecycleControlActorOccurrenceContentForIDs(updateID, producerUpdateID string) string {
	updateID = strings.TrimSpace(updateID)
	if updateID == "" {
		return ""
	}
	identity := make([]byte, 0, len(updateID)+len(producerUpdateID)+64)
	for _, field := range []string{
		"choir:lifecycle-control-actor-occurrence:v2",
		updateID,
		strings.TrimSpace(producerUpdateID),
	} {
		identity = binary.AppendUvarint(identity, uint64(len(field)))
		identity = append(identity, field...)
	}
	digest := sha256.Sum256(identity)
	return "sha256:" + hex.EncodeToString(digest[:])
}

// ActorWakeUpdateID derives the exact durable actor-log key for a canonical
// coagent wake. Empty or incomplete occurrences intentionally retain the
// adapter's one-shot UUID behavior.
func ActorWakeUpdateID(ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID string) string {
	canonicalKind := strings.TrimSpace(kind)
	canonicalContent := strings.TrimSpace(content)
	canonicalTrajectoryID := strings.TrimSpace(trajectoryID)
	canonicalFromAgentID := strings.TrimSpace(fromAgentID)
	if canonicalContent == "" || canonicalKind != "coagent_result" || canonicalTrajectoryID == "" || canonicalFromAgentID == "" {
		return uuid.New().String()
	}
	identity := make([]byte, 0, 256)
	for _, field := range []string{
		"choir:actor-dispatch:v2",
		strings.TrimSpace(ownerID),
		strings.TrimSpace(computerID),
		strings.TrimSpace(toAgentID),
		canonicalKind,
		canonicalContent,
		canonicalTrajectoryID,
		canonicalFromAgentID,
	} {
		identity = binary.AppendUvarint(identity, uint64(len(field)))
		identity = append(identity, field...)
	}
	return uuid.NewSHA1(uuid.NameSpaceOID, identity).String()
}
