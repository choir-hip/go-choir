package types

import "encoding/json"

// LearningRecord is the compact, versioned four-stroke learning record the
// Capture Router and story desks append to existing commitment record storage
// (no new database). One record joins an event lineage to a routing decision,
// a story trajectory, Research/Texture work and publication.
type LearningRecord struct {
	Version      int      `json:"version"`
	DecisionID   string   `json:"decision_id"`
	ParentID     string   `json:"parent_id,omitempty"`
	Stroke       string   `json:"stroke"`
	Desk         string   `json:"desk,omitempty"`
	SubjectRef   string   `json:"subject_ref,omitempty"`
	Action       string   `json:"action,omitempty"`
	PolicyRev    string   `json:"policy_rev,omitempty"`
	EvidenceRefs []string `json:"evidence_refs,omitempty"`
	// MembershipFingerprint names the event membership generation a router
	// forecast/outcome was made for, so a terminal disposition settles that
	// generation and a crash between membership write and routing is
	// reconciled without redoing a settled generation.
	MembershipFingerprint string            `json:"membership_fingerprint,omitempty"`
	Forecast              *LearningForecast `json:"forecast,omitempty"`
	Outcome               *LearningOutcome  `json:"outcome,omitempty"`
	CreatedAt             string            `json:"created_at,omitempty"`

	// DeskTrajectory is the optional K27 durable desk-trajectory snapshot payload
	// carried on ordinary learning records in the existing commitment-record
	// store. It is opaque to other readers; older readers ignore unknown fields
	// and omitempty keeps legacy records byte-compatible.
	DeskTrajectory *DeskTrajectorySnapshot `json:"desk_trajectory,omitempty"`

	// Optional, forward-compatible telemetry. Older readers ignore unknown
	// fields and omitempty keeps legacy records byte-compatible. Capture
	// routing fills SourceID (leading capture's source), OriginRank (count of
	// independent counted Law L9 origins at routing; 1 = only origin) and
	// LeadSeconds (seconds the leading counted capture arrived before the
	// first capture from another counted origin, when there was one).
	// Provider, Model, InputTokens, CachedTokens and CallMs are filled where
	// the call path records them (e.g. model.served / loop.progress run
	// events for a research run, or the host search call elapsed ms).
	SourceID     string  `json:"source_id,omitempty"`
	LeadSeconds  float64 `json:"lead_seconds,omitempty"`
	OriginRank   int     `json:"origin_rank,omitempty"`
	Provider     string  `json:"provider,omitempty"`
	Model        string  `json:"model,omitempty"`
	InputTokens  int64   `json:"input_tokens,omitempty"`
	CachedTokens int64   `json:"cached_tokens,omitempty"`
	CallMs       int64   `json:"call_ms,omitempty"`
}

const (
	LearningVersion = 1

	LearningStrokeForecast = "forecast"
	LearningStrokeOutcome  = "outcome"
	LearningStrokeLesson   = "lesson"
	LearningStrokeTrust    = "trust"
)

// LearningForecast is the pre-action forecast payload of a LearningRecord.
type LearningForecast struct {
	Action              string  `json:"action,omitempty"`
	Probability         float64 `json:"probability"`
	ExpectedUplift      float64 `json:"expected_uplift,omitempty"`
	ExpectedQuality     float64 `json:"expected_quality,omitempty"`
	ExpectedQualityGain float64 `json:"expected_quality_gain,omitempty"`
	Gap                 string  `json:"gap,omitempty"`
	Summary             string  `json:"summary,omitempty"`
	P0                  float64 `json:"p0,omitempty"`
	Ps                  float64 `json:"ps,omitempty"`
	Pm                  float64 `json:"pm,omitempty"`
	Pd                  float64 `json:"pd,omitempty"`
	Pp                  float64 `json:"pp,omitempty"`
}

// LearningOutcome is the outcome payload of a LearningRecord.
type LearningOutcome struct {
	Verdict                 string   `json:"verdict,omitempty"`
	Success                 bool     `json:"success,omitempty"`
	Summary                 string   `json:"summary,omitempty"`
	NewClaims               int      `json:"new_claims,omitempty"`
	NewOrigins              int      `json:"new_origins,omitempty"`
	SearchDiscovered        bool     `json:"search_discovered,omitempty"`
	SearchDiscoveredOrigins int      `json:"search_discovered_origins,omitempty"`
	NaturalOrigins          int      `json:"natural_origins,omitempty"`
	ResultCaptureIDs        []string `json:"result_capture_ids,omitempty"`
	StoryDoc                string   `json:"story_doc,omitempty"`
	// Final is set on a Research use outcome: the consumed Report closed its
	// round.
	Final bool   `json:"final,omitempty"`
	Error string `json:"error,omitempty"`
}

// ConsumedReport is one Research Report a Texture turn consumed: its frame
// showed the record and the turn's commit advanced the read cursor past it.
// Used says whether the turn's Write newly cited a source the record brought.
type ConsumedReport struct {
	RecordID string `json:"record_id"`
	Final    bool   `json:"final,omitempty"`
	Used     bool   `json:"used"`
}

// CorroborationAttempt is the durable at-most-once entitlement for one host
// corroboration search keyed by canonical event lineage and purpose. It is
// written BEFORE dispatch; a claim with no receipt is indeterminate and is
// never blindly re-dispatched after a crash (Law L6).
type CorroborationAttempt struct {
	AttemptID        string   `json:"attempt_id"`
	EventID          string   `json:"event_id,omitempty"`
	Lineage          string   `json:"lineage"`
	Purpose          string   `json:"purpose"`
	State            string   `json:"state"`
	SearchLineageID  string   `json:"search_lineage_id,omitempty"`
	Query            string   `json:"query,omitempty"`
	ResultCaptureIDs []string `json:"result_capture_ids,omitempty"`
	Error            string   `json:"error,omitempty"`
	CreatedAt        string   `json:"created_at,omitempty"`
	CompletedAt      string   `json:"completed_at,omitempty"`
}

const (
	CorroborationStateClaimed       = "claimed"
	CorroborationStateCompleted     = "completed"
	CorroborationStateIndeterminate = "indeterminate"
)

// DeskTrajectorySnapshot is one durable desk trajectory checkpoint persisted
// through the existing learning/commitment-record machinery. State holds the
// domain package's JSON checkpoint; DeskID/BeatSlug/Role identify the desk.
type DeskTrajectorySnapshot struct {
	Schema           string          `json:"schema"`
	DeskID           string          `json:"desk_id"`
	BeatSlug         string          `json:"beat_slug,omitempty"`
	Role             string          `json:"role,omitempty"`
	StateVersion     uint64          `json:"state_version,omitempty"`
	ProcessedBatches int             `json:"processed_batches,omitempty"`
	LastBatchID      string          `json:"last_batch_id,omitempty"`
	State            json.RawMessage `json:"state,omitempty"`
}
