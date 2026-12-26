package worldmachine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Object and edge kinds registered in objectgraph.DefaultRegistry and owned by
// kernelservice.Kernel (shared commons across desks).
const (
	KindEntity     objectgraph.ObjectKind = "choir.wm_entity"
	KindSource     objectgraph.ObjectKind = "choir.wm_source"
	KindEvent      objectgraph.ObjectKind = "choir.wm_event"
	KindBacking    objectgraph.ObjectKind = "choir.wm_backing"
	KindCitation   objectgraph.ObjectKind = "choir.wm_citation"
	KindSettlement objectgraph.ObjectKind = "choir.wm_settlement"

	EdgeMentions objectgraph.EdgeKind = "wm_mentions"
	EdgeJoins    objectgraph.EdgeKind = "wm_joins"
	EdgeBacks    objectgraph.EdgeKind = "wm_backs"
	EdgeCites    objectgraph.EdgeKind = "wm_cites"
)

// CorpusEntityID is the canonical entity ID of the Choir corpus itself
// (R95-R96: reputation is trust from the perspective of the Choir corpus).
const CorpusEntityID = "corpus:choir"

// CorroborationMinOutlets is the Law L9 minimum number of independent original
// external publishers required for publication corroboration (R20, R46, R90).
const CorroborationMinOutlets = 2

// MinTrustSamples is the minimum number of verifiable external observations
// required before SourceTrust / CorpusReputation marks NTooSmall == false.
const MinTrustSamples = 3

// Typed citation kinds on Citation.Kind (cites(event, event)).
// Only corroborating kinds (CiteDefault, CiteTranscludes, CiteSupports) are
// traversed by UnderlyingOutlets under Law L9; structural/meta links
// (supersedes, score_of, lesson_evidence, retracts_lesson, collision_*) never
// propagate external publisher corroboration.
const (
	CiteDefault         = "cites"
	CiteTranscludes     = "transcludes"
	CiteSupports        = "supports"
	CitePrediction      = "prediction"
	CiteSupersedes      = "supersedes"
	CiteLessonEvidence  = "lesson_evidence"
	CiteRetractsLesson  = "retracts_lesson"
	CiteScoreOf         = "score_of"
	CiteCollisionPrefix = "collision_"
)

// isExplicitCiteKind reports whether kind is permitted on direct Store.Cite
// calls (content transclusions, capture supports, default citations, and
// prediction citations). Structural kinds (supersedes, score_of,
// lesson_evidence, retracts_lesson, collision_*) are written only by their
// dedicated Store instructions.
func isExplicitCiteKind(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "", CiteDefault, CiteTranscludes, CiteSupports, CitePrediction:
		return true
	default:
		return false
	}
}

// isCorroboratingCitation reports whether kind propagates underlying external
// outlet corroboration under Law L9.
func isCorroboratingCitation(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "", CiteDefault, CiteTranscludes, CiteSupports:
		return true
	default:
		return false
	}
}

// Stroke names the four explicit strokes of the learning engine protocol
// (R30-R32, R39-R41).
type Stroke string

const (
	StrokeForecast Stroke = "forecast"
	StrokeOutcome  Stroke = "outcome"
	StrokeLesson   Stroke = "lesson"
	StrokeTrust    Stroke = "trust"
)

// Tense names the temporal stance of an event (R23, R71, R77).
type Tense string

const (
	TensePast     Tense = "past"
	TenseNowcast  Tense = "nowcast"
	TenseForecast Tense = "forecast"
)

// BackingKind names what backs an event in the hypergraph (spec section 4.2).
type BackingKind string

const (
	BackingSources BackingKind = "sources"
	BackingClaim   BackingKind = "claim"
	BackingEvents  BackingKind = "events"
)

// InterventionMode tags whether a forecast is on the baseline trajectory or
// post-intervention (ratified 2026-12-16 seam for future reflexive scoring).
type InterventionMode string

const (
	InterventionBaseline InterventionMode = "baseline_trajectory"
	InterventionPost     InterventionMode = "post_intervention"
)

// CollisionRelation classifies how an arriving capture collides with a local
// region of committed nowcasts/forecasts (ratified 2026-12-16 capture scope).
type CollisionRelation string

const (
	CollisionConfirms    CollisionRelation = "confirms"
	CollisionAdds        CollisionRelation = "adds"
	CollisionRepeats     CollisionRelation = "repeats"
	CollisionContradicts CollisionRelation = "contradicts"
)

// ScoreDirection names the direction of an authored score event (R35-R38).
type ScoreDirection string

const (
	ScoreSelf             ScoreDirection = "self"
	ScoreSupervisory      ScoreDirection = "supervisory"
	ScoreInverse          ScoreDirection = "inverse"
	ScoreCrossDesk        ScoreDirection = "cross_desk"
	ScoreWorld            ScoreDirection = "world"
	ScoreHostRule         ScoreDirection = "host_rule"
	ScoreTextureVsCapture ScoreDirection = "texture_vs_capture"
)

// IsExternal reports whether d is an external (non-self) scoring direction.
func (d ScoreDirection) IsExternal() bool {
	switch d {
	case ScoreSupervisory, ScoreInverse, ScoreCrossDesk, ScoreWorld, ScoreHostRule, ScoreTextureVsCapture:
		return true
	default:
		return false
	}
}

// SettlementVerdict is the immutable once-stamped Law L3 verdict of a forecast.
type SettlementVerdict string

const (
	VerdictMet    SettlementVerdict = "met"
	VerdictLapsed SettlementVerdict = "lapsed"
)

// EntityKind classifies hypergraph nodes (spec section 4.1: people, orgs,
// places, outlets, software handles, desks, the corpus).
type EntityKind string

const (
	EntityPerson         EntityKind = "person"
	EntityOrg            EntityKind = "org"
	EntityPlace          EntityKind = "place"
	EntityOutlet         EntityKind = "outlet"
	EntitySoftwareHandle EntityKind = "software_handle"
	EntityDesk           EntityKind = "desk"
	EntityCorpus         EntityKind = "corpus"
	EntityTopic          EntityKind = "topic"
	EntityOther          EntityKind = "other"
)

// Sentinel errors returned by Store instructions and derived views.
var (
	ErrInvalidInput    = errors.New("worldmachine: invalid input")
	ErrNotFound        = errors.New("worldmachine: not found")
	ErrAlreadyExists   = errors.New("worldmachine: already exists")
	ErrAlreadyAttached = errors.New("worldmachine: source already attached to an event")
	ErrBeforeGrace     = errors.New("worldmachine: horizon grace buffer has not elapsed")
	ErrConflict        = errors.New("worldmachine: concurrent write conflict")
)

// TimeSpan is a closed UTC interval [Start, End] for an event.
type TimeSpan struct {
	Start time.Time `json:"start,omitempty"`
	End   time.Time `json:"end,omitempty"`
}

// Entity is a node in the hypergraph (entity(id)). Desks and the corpus itself
// are first-class entities (R74, R95).
type Entity struct {
	ID              string            `json:"id"`
	Kind            EntityKind        `json:"kind"`
	Label           string            `json:"label,omitempty"`
	OriginPublisher string            `json:"origin_publisher,omitempty"`
	ParentEntityID  string            `json:"parent_entity_id,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

// Source is immutable raw material from the world (source(id, arrived_at, body_ref))
// together with its entity mentions (mentions(source, entity)).
type Source struct {
	ID              string    `json:"id"`
	ArrivedAt       time.Time `json:"arrived_at"`
	BodyRef         string    `json:"body_ref"`
	OriginPublisher string    `json:"origin_publisher,omitempty"`
	// SourceDeskID is non-empty when this source was emitted by an internal
	// Choir desk rather than an independent external publisher (Law L9).
	SourceDeskID string            `json:"source_desk_id,omitempty"`
	Mentions     []string          `json:"mentions,omitempty"`
	Vector       []float64         `json:"vector,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

// EventEnvelope holds routing, identity, temporal, and seam metadata separable
// from EventPayload so a sealed forecast can still match subscriptions and
// settle at horizon without revealing its claim payload (ratified 2026-12-16).
type EventEnvelope struct {
	ID                string           `json:"id"`
	AuthorEntityID    string           `json:"author_entity_id"`
	Stroke            Stroke           `json:"stroke"`
	Tense             Tense            `json:"tense"`
	Span              TimeSpan         `json:"span,omitempty"`
	BackingKind       BackingKind      `json:"backing_kind"`
	InterventionMode  InterventionMode `json:"intervention_mode"`
	CreatedAt         time.Time        `json:"created_at"`
	Horizon           time.Time        `json:"horizon,omitempty"`
	GraceBuffer       time.Duration    `json:"grace_buffer,omitempty"`
	JoinedEntities    []string         `json:"joined_entities,omitempty"`
	SupersedesEventID string           `json:"supersedes_event_id,omitempty"`
	ParentLessonIDs   []string         `json:"parent_lesson_ids,omitempty"`
	Sealed            bool             `json:"sealed,omitempty"`
	PayloadDigest     string           `json:"payload_digest,omitempty"`
	TopicTags         []string         `json:"topic_tags,omitempty"`
	ProvenanceLabels  []string         `json:"provenance_labels,omitempty"`
	Vector            []float64        `json:"vector,omitempty"`
}

// ClaimSpec is the author's probabilistic commitment on a forecast or lesson
// event (claim(event, distribution, horizon)).
type ClaimSpec struct {
	Probability  float64            `json:"probability"`
	Distribution map[string]float64 `json:"distribution,omitempty"`
	Horizon      time.Time          `json:"horizon"`
	GraceBuffer  time.Duration      `json:"grace_buffer,omitempty"`
	RangeMin     *float64           `json:"range_min,omitempty"`
	RangeMax     *float64           `json:"range_max,omitempty"`
	TargetKind   string             `json:"target_kind,omitempty"`
	Summary      string             `json:"summary,omitempty"`
}

// LessonSpec is a world-modeling lesson written by a desk (ratified 2026-12-16:
// lessons are about world modeling, not source trust). Every lesson carries its
// own ClaimSpec so it is kept or retired by its forecast record (R55), and
// ProvenanceLabels records the emitting run's IFC label set at write time (B5).
type LessonSpec struct {
	Text             string   `json:"text"`
	ScopeDeskID      string   `json:"scope_desk_id"`
	TargetEntities   []string `json:"target_entities,omitempty"`
	RetractsLessonID string   `json:"retracts_lesson_id,omitempty"`
	Rule             string   `json:"rule,omitempty"`
	ProvenanceLabels []string `json:"provenance_labels,omitempty"`
}

// ScoreSpec is an authored score event (self or external) about a forecast or
// desk/source subject (R35-R38). Value is normalized accuracy/calibration in [0,1].
type ScoreSpec struct {
	ForecastEventID string         `json:"forecast_event_id"`
	Direction       ScoreDirection `json:"direction"`
	ScorerEntityID  string         `json:"scorer_entity_id"`
	SubjectEntityID string         `json:"subject_entity_id"`
	Value           float64        `json:"value"`
	ExpectedProb    *float64       `json:"expected_prob,omitempty"`
	ObservedOutcome *float64       `json:"observed_outcome,omitempty"`
	Weight          float64        `json:"weight,omitempty"`
	Notes           string         `json:"notes,omitempty"`
}

// CollisionSpec is a capture desk's structured collision record describing how
// an arriving source collides with a local-region event (ratified 2026-12-16).
type CollisionSpec struct {
	CaptureSourceID string            `json:"capture_source_id"`
	TargetEventID   string            `json:"target_event_id"`
	Relation        CollisionRelation `json:"relation"`
	Uncertainty     float64           `json:"uncertainty"`
	Summary         string            `json:"summary,omitempty"`
}

// EventPayload holds the separable body of an Event. It may be nil only when
// EventEnvelope.Sealed is true and PayloadDigest is non-empty.
type EventPayload struct {
	Claim     *ClaimSpec     `json:"claim,omitempty"`
	Lesson    *LessonSpec    `json:"lesson,omitempty"`
	Score     *ScoreSpec     `json:"score,omitempty"`
	Collision *CollisionSpec `json:"collision,omitempty"`
}

// Event is a hyperedge in the world machine (forecasts, outcomes, lessons,
// authored scores, and capture collisions are all events; R66-R67, R72).
type Event struct {
	Envelope EventEnvelope `json:"envelope"`
	Payload  *EventPayload `json:"payload,omitempty"`
}

// Backing records backs(event, source), keyed by SourceID so each attached
// source backs at most one event (Law L2).
type Backing struct {
	SourceID   string    `json:"source_id"`
	EventID    string    `json:"event_id"`
	AttachedAt time.Time `json:"attached_at"`
	AttachedBy string    `json:"attached_by,omitempty"`
}

// Citation records cites(from_event, to_event), the single stored event-to-event
// link (Texture transclusions, prediction citations, lesson abstractions,
// supersessions, score references, and collision targets).
type Citation struct {
	FromEventID    string    `json:"from_event_id"`
	ToEventID      string    `json:"to_event_id"`
	Kind           string    `json:"kind"`
	CreatedAt      time.Time `json:"created_at"`
	AuthorEntityID string    `json:"author_entity_id,omitempty"`
}

// HorizonSettlement records horizon_settlement(forecast_event, settled_at, verdict),
// stamped once strictly after horizon + grace_buffer and never overwritten (Law L3).
type HorizonSettlement struct {
	ForecastEventID string            `json:"forecast_event_id"`
	Horizon         time.Time         `json:"horizon"`
	GraceBuffer     time.Duration     `json:"grace_buffer"`
	SettledAt       time.Time         `json:"settled_at"`
	Verdict         SettlementVerdict `json:"verdict"`
	WitnessSourceID string            `json:"witness_source_id,omitempty"`
	WitnessEventID  string            `json:"witness_event_id,omitempty"`
	Superseded      bool              `json:"superseded,omitempty"`
	ShouldWake      bool              `json:"should_wake"`
}

// Snapshot is an immutable point-in-time copy of all stored world-machine
// relations for one (OwnerID, ComputerID) scope. Every derived view in views.go
// and scoring.go is a pure function of Snapshot (Law L1 & Law L5).
type Snapshot struct {
	Entities      map[string]Entity
	Sources       map[string]Source
	Events        map[string]Event
	Backings      map[string]Backing           // keyed by SourceID
	Citations     map[string]Citation          // keyed by citationKey(FromEventID, ToEventID) (non-supersession citations)
	Supersessions map[string]string            // targetForecastID -> supersederEventID (from single-slot CiteSupersedes records)
	Settlements   map[string]HorizonSettlement // keyed by ForecastEventID

	// backingHashes holds the exact objectgraph.Object.ContentHash observed
	// for each Backing inside the Snapshot read so Split and Merge condition
	// on the exact snapshot state they decided on (no stale re-read TOCTOU).
	backingHashes map[string]string

	// derived holds lazily computed, immutable derived views for snapshots
	// managed by SnapshotCache. Nil on ad-hoc snapshots and mutable clones.
	derived *snapshotDerived
}

// EffectiveHorizon returns the forecast's horizon from Envelope or Payload.Claim.
func (e Event) EffectiveHorizon() time.Time {
	if !e.Envelope.Horizon.IsZero() {
		return e.Envelope.Horizon.UTC()
	}
	if e.Payload != nil && e.Payload.Claim != nil && !e.Payload.Claim.Horizon.IsZero() {
		return e.Payload.Claim.Horizon.UTC()
	}
	return time.Time{}
}

// EffectiveGrace returns the forecast's grace buffer from Envelope or Payload.Claim.
func (e Event) EffectiveGrace() time.Duration {
	if e.Envelope.GraceBuffer > 0 {
		return e.Envelope.GraceBuffer
	}
	if e.Payload != nil && e.Payload.Claim != nil && e.Payload.Claim.GraceBuffer > 0 {
		return e.Payload.Claim.GraceBuffer
	}
	return 0
}

func citationKey(fromID, toID string) string {
	var lenBuf [20]byte
	prefix := strconv.AppendInt(lenBuf[:0], int64(len(fromID)), 10)
	total := len(prefix) + 1 + len(fromID) + 2 + len(toID)
	var stack [256]byte
	var buf []byte
	if total <= len(stack) {
		buf = stack[:0]
	} else {
		buf = make([]byte, 0, total)
	}
	buf = append(buf, prefix...)
	buf = append(buf, ':')
	buf = append(buf, fromID...)
	buf = append(buf, '-', '>')
	buf = append(buf, toID...)
	return string(buf)
}

// supersessionSlotKey returns the single-slot logical key for the unique
// CiteSupersedes citation pointing to targetForecastID so PutBatchConditional
// enforces single-superseder exclusivity atomically across Store handles.
func supersessionSlotKey(targetForecastID string) string {
	return "supersedes:" + targetForecastID
}

func computePayloadDigest(p *EventPayload) (string, error) {
	if p == nil {
		return "", nil
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("marshal payload: %w", err)
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func normalizeIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func validStroke(s Stroke) bool {
	switch s {
	case StrokeForecast, StrokeOutcome, StrokeLesson, StrokeTrust:
		return true
	default:
		return false
	}
}

func validTense(t Tense) bool {
	switch t {
	case TensePast, TenseNowcast, TenseForecast:
		return true
	default:
		return false
	}
}

func validBackingKind(b BackingKind) bool {
	switch b {
	case BackingSources, BackingClaim, BackingEvents:
		return true
	default:
		return false
	}
}

func validInterventionMode(m InterventionMode) bool {
	switch m {
	case InterventionBaseline, InterventionPost:
		return true
	default:
		return false
	}
}

func validCollisionRelation(r CollisionRelation) bool {
	switch r {
	case CollisionConfirms, CollisionAdds, CollisionRepeats, CollisionContradicts:
		return true
	default:
		return false
	}
}

func validScoreDirection(d ScoreDirection) bool {
	return d == ScoreSelf || d.IsExternal()
}

func validProb(p float64) bool {
	return !math.IsNaN(p) && !math.IsInf(p, 0) && p >= 0 && p <= 1
}

func validWeight(w float64) bool {
	return !math.IsNaN(w) && !math.IsInf(w, 0) && w >= 0 && w <= 1000
}

func validVector(v []float64) bool {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}
