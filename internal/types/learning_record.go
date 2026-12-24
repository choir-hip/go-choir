package types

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
	Error                   string   `json:"error,omitempty"`
	// SelfVerdict is Research's self verdict carried by a terminal external
	// Research outcome record, computed from the Cast's Report packets: "supported"
	// when any parsed packet has claims, "unsupported" when all packets parsed
	// and none has claims, and empty when an unparseable packet leaves it
	// undecided. Never read from the self-score record, so ordering cannot lose it.
	SelfVerdict string `json:"self_verdict,omitempty"`
	// ForecastMissing records that no gap forecast record existed when a
	// terminal external Research outcome was written: the record's Forecast is
	// nil (no probability is invented) and the Cast is left out of Brier while
	// still counting used/unused.
	ForecastMissing bool `json:"forecast_missing,omitempty"`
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
