// Package newsroomfreeze implements the offline, reproducible K27 N0 evidence
// freeze, edition-cutoff isolation, model-driven beat/front decision auditing,
// blind labeling isolation, and full usage accounting path.
//
// It performs no network or provider calls, writes no live state, contains no
// synthetic editorial scorer or importance formula, and stays separate from
// K23 guest storage recovery packages.
package newsroomfreeze

const (
	IntakeSchema           = "choir.k27-n0-intake.v1"
	ManifestSchema         = "choir.k27-n0-manifest.v1"
	DeskCutSchema          = "choir.k27-n0-desk-cut.v1"
	DecisionAuditSchema    = "choir.k27-n0-decision-audit.v1"
	BlindPacketSchema      = "choir.k27-n0-blind-packet.v1"
	UnblindKeySchema       = "choir.k27-n0-unblind-key.v1"
	BlindCommitmentSchema  = "choir.k27-n0-blind-commitment.v1"
	LabelCustodySchema     = "choir.k27-n0-label-custody.v1"
	LabelAuditSchema       = "choir.k27-n0-label-audit.v1"
	UsageLedgerSchema      = "choir.k27-n0-usage-ledger.v1"
	UsageReportSchema      = "choir.k27-n0-usage-report.v1"
	UsageDiagnosticSchema  = "choir.k27-n0-usage-diagnostic.v1"
	AcceptanceReportSchema = "choir.k27-n0-acceptance-report.v1"

	// External custody anchor subject kinds.
	AnchorSubjectBlindCommitment     = "blind_commitment"
	AnchorSubjectLabelCustodyReceipt = "label_custody_receipt"

	WindowHoldout7D   = "holdout_7d"
	WindowDevelopment = "development"

	PrivacySanitizedPublic = "sanitized_public_only"

	// Per-day monitoring states distinguishing quiet days from missing monitoring.
	MonitoringObserved = "observed"
	MonitoringMissing  = "missing"

	// Work stages required by K27 Decision Protocol.
	StageCaptureMatching = "capture_matching"
	StageBeatDecision    = "beat_decision"
	StageFrontDecision   = "front_decision"
	StageResearchWork    = "research_work"
	StageWriting         = "writing"
	StageScoring         = "scoring"
	StageEmbedding       = "embedding"
	StageOverhead        = "overhead"

	// Execution outcomes for usage records.
	StatusSucceeded   = "succeeded"
	StatusFailed      = "failed"
	StatusTimedOut    = "timed_out"
	StatusRateLimited = "rate_limited"
	StatusCancelled   = "cancelled"
	StatusRefused     = "refused"

	// Production telemetry coverage states.
	CoverageComplete = "complete"
	CoveragePartial  = "partial"
	CoverageMissing  = "missing"
)

// FreezeScope binds every offline hash and artifact to its environment,
// computer identity, and owner boundary without exposing raw capture content.
// OwnerScope reserves choir.readiness.* for a single host capture owner.
// Use ReadinessOwnerScope before freezing those streams. Descriptive scopes
// remain valid for general replay but cannot prove host readiness.
type FreezeScope struct {
	Environment string `json:"environment"`
	ComputerID  string `json:"computer_id"`
	OwnerScope  string `json:"owner_scope"`
}

// DayMonitoringStatus records whether intake or usage monitoring was healthy
// on one UTC day, separating quiet days (0 events while observed) from gaps.
type DayMonitoringStatus struct {
	Day    string `json:"day"`
	Status string `json:"status"`
	Notes  string `json:"notes,omitempty"`
}

// BeatSpec identifies a participating newsroom beat.
type BeatSpec struct {
	Slug  string `json:"slug"`
	Label string `json:"label"`
}

// ArrivalRecord is one ordered delivery of a verified public capture into the
// intake stream. ArrivedAt records intake delivery; AvailableAt records when
// the capture became readable/ready for editorial decisions (e.g., body +
// vector or refusal ready). PublishedAt is informational only and NEVER
// replaces ArrivedAt or AvailableAt. A capture is never exposed before
// max(ArrivedAt, AvailableAt).
type ArrivalRecord struct {
	DeliveryID            string   `json:"delivery_id"`
	CaptureID             string   `json:"capture_id"`
	SourceID              string   `json:"source_id"`
	PublisherKey          string   `json:"publisher_key"`
	URL                   string   `json:"url"`
	Title                 string   `json:"title"`
	Body                  string   `json:"body"`
	Entities              []string `json:"entities"`
	Labels                []string `json:"labels"`
	EvidenceVerified      bool     `json:"evidence_verified"`
	AttributionStatus     string   `json:"attribution_status,omitempty"`
	RelayKind             string   `json:"relay_kind,omitempty"`
	SourceStatus          string   `json:"source_status,omitempty"`
	SearchDiscovered      bool     `json:"search_discovered,omitempty"`
	SearchLineageID       string   `json:"search_lineage_id,omitempty"`
	SearchProvenanceKnown bool     `json:"search_provenance_known"`
	PublishedAt           string   `json:"published_at,omitempty"`
	ArrivedAt             string   `json:"arrived_at"`
	AvailableAt           string   `json:"available_at"`
}

// EditionCutoff is one original editorial cutoff clock inside the frozen window.
type EditionCutoff struct {
	EditionID string `json:"edition_id"`
	Clock     string `json:"clock"`
}

// PriceEntry is one comparable authorized price row in a frozen CostSchedule.
type PriceEntry struct {
	Provider               string  `json:"provider"`
	Model                  string  `json:"model"`
	InputPerMillion        float64 `json:"input_per_million"`
	CachedInputPerMillion  float64 `json:"cached_input_per_million"`
	CacheWrite5mPerMillion float64 `json:"cache_write_5m_per_million"`
	CacheWrite1hPerMillion float64 `json:"cache_write_1h_per_million"`
	OutputPerMillion       float64 `json:"output_per_million"`
	BillingBasis           string  `json:"billing_basis"`
}

// UnresolvedCatalogModel records an active model in internal/modelcatalog that
// has no approved pricing row in internal/llmcost. No rate is invented; calls
// to these models fail closed until internal/llmcost adds an approved row.
type UnresolvedCatalogModel struct {
	Provider    string `json:"provider"`
	ModelID     string `json:"model_id"`
	DisplayName string `json:"display_name,omitempty"`
	Reason      string `json:"reason"`
}

// CostSchedule freezes comparable authorized provider/model rates for a K27
// evaluation so both arms are priced on an identical schedule, while keeping an
// explicit inventory of active catalog models that lack approved rates.
type CostSchedule struct {
	ScheduleID             string                   `json:"schedule_id"`
	Entries                []PriceEntry             `json:"entries"`
	UnresolvedActiveModels []UnresolvedCatalogModel `json:"unresolved_active_models,omitempty"`
}

// LabelRubric pins the development-window rubric parameters, minimum
// informative sample, minimum independent labelers per item, allowed sections,
// and uncertainty method BEFORE either arm sees the holdout.
type LabelRubric struct {
	RubricVersion        string   `json:"rubric_version"`
	MinInformativeSample int      `json:"min_informative_sample"`
	MinLabelersPerItem   int      `json:"min_labelers_per_item"`
	AllowedSections      []string `json:"allowed_sections"`
	UncertaintyMethod    string   `json:"uncertainty_method,omitempty"`
}

// IntakeStream is the canonical, sanitized intake input to FreezeIntake.
type IntakeStream struct {
	Schema        string                `json:"schema"`
	Scope         FreezeScope           `json:"scope"`
	WindowClass   string                `json:"window_class"`
	WindowStart   string                `json:"window_start"`
	WindowEnd     string                `json:"window_end"`
	BaselineSHA   string                `json:"baseline_sha,omitempty"`
	PrivacyStatus string                `json:"privacy_status"`
	JudgeVersions map[string]string     `json:"judge_versions"`
	ModelVersions map[string]string     `json:"model_versions"`
	Beats         []BeatSpec            `json:"beats"`
	CostSchedule  CostSchedule          `json:"cost_schedule"`
	Rubric        LabelRubric           `json:"rubric"`
	DayMonitoring []DayMonitoringStatus `json:"day_monitoring"`
	Arrivals      []ArrivalRecord       `json:"arrivals"`
	Editions      []EditionCutoff       `json:"editions"`
}

// DayCoverage summarizes arrivals, cutoff visibility, monitoring state, and
// editions on one UTC day in the window.
type DayCoverage struct {
	Day                 string `json:"day"`
	MonitoringStatus    string `json:"monitoring_status"`
	QuietDay            bool   `json:"quiet_day"`
	ArrivalCount        int    `json:"arrival_count"`
	VisibleArrivalCount int    `json:"visible_arrival_count"`
	EditionCount        int    `json:"edition_count"`
}

// ManifestEdition records evaluator-only metadata for one frozen edition cutoff.
// It preserves original Clock and scope-bound digests without exposing capture
// bodies, titles, URLs, or raw capture IDs. Keep the manifest with the
// evaluator; only DeskCut goes to a desk.
type ManifestEdition struct {
	Index                    int      `json:"index"`
	EditionID                string   `json:"edition_id"`
	Clock                    string   `json:"clock"`
	VisibleCaptureCount      int      `json:"visible_capture_count"`
	RedeliveryCount          int      `json:"redelivery_count"`
	NewVisibleCaptureDigests []string `json:"new_visible_capture_digests"`
	CutSHA256                string   `json:"cut_sha256"`
}

// Manifest is the sealed, hash-verified K27 N0 freeze record. It preserves
// original clocks, scope, frozen rubric, and cost schedule in offline hashes
// without exposing capture content.
type Manifest struct {
	Schema                      string            `json:"schema"`
	Scope                       FreezeScope       `json:"scope"`
	WindowClass                 string            `json:"window_class"`
	WindowStart                 string            `json:"window_start"`
	WindowEnd                   string            `json:"window_end"`
	BaselineSHA                 string            `json:"baseline_sha,omitempty"`
	PrivacyStatus               string            `json:"privacy_status"`
	JudgeVersions               map[string]string `json:"judge_versions"`
	ModelVersions               map[string]string `json:"model_versions"`
	Beats                       []BeatSpec        `json:"beats"`
	CostSchedule                CostSchedule      `json:"cost_schedule"`
	CostScheduleSHA256          string            `json:"cost_schedule_sha256"`
	Rubric                      LabelRubric       `json:"rubric"`
	RubricSHA256                string            `json:"rubric_sha256"`
	InputSHA256                 string            `json:"input_sha256"`
	TotalDeliveries             int               `json:"total_deliveries"`
	DistinctCaptures            int               `json:"distinct_captures"`
	TotalVisibleCaptures        int               `json:"total_visible_captures"`
	AvailableAfterLastEdition   int               `json:"available_after_last_edition"`
	LateAvailableAfterWindowEnd int               `json:"late_available_after_window_end"`
	DayCoverage                 []DayCoverage     `json:"day_coverage"`
	Editions                    []ManifestEdition `json:"editions"`
	ManifestSHA256              string            `json:"manifest_sha256"`
}

// CutCapture is one capture exposed to a model-driven desk at a frozen cutoff.
type CutCapture struct {
	CaptureID         string   `json:"capture_id"`
	SourceID          string   `json:"source_id"`
	PublisherKey      string   `json:"publisher_key"`
	URL               string   `json:"url"`
	Title             string   `json:"title"`
	Body              string   `json:"body"`
	Entities          []string `json:"entities"`
	AttributionStatus string   `json:"attribution_status,omitempty"`
	RelayKind         string   `json:"relay_kind,omitempty"`
	PublishedAt       string   `json:"published_at,omitempty"`
	ArrivedAt         string   `json:"arrived_at"`
	AvailableAt       string   `json:"available_at"`
}

// DeskCut is the isolated evidence slice handed to a model-driven desk at one
// original edition cutoff. It contains no future captures, no future hashes,
// no blind labels, and no rubric answers.
type DeskCut struct {
	Schema       string       `json:"schema"`
	Scope        FreezeScope  `json:"scope"`
	EditionIndex int          `json:"edition_index"`
	EditionID    string       `json:"edition_id"`
	Clock        string       `json:"clock"`
	Redeliveries int          `json:"redeliveries"`
	Captures     []CutCapture `json:"captures"`
}

// Settlement records a desk's settlement of one of its own prior predictions.
type Settlement struct {
	Outcome string `json:"outcome"`
	Witness string `json:"witness"`
}

// ModelDecision is one recorded continuing beat or front decision turn.
// Unknown fields (e.g., private reader preferences) are rejected by the parser.
type ModelDecision struct {
	ID           string                `json:"id"`
	Desk         string                `json:"desk"`
	Edition      int                   `json:"edition"`
	Previous     string                `json:"previous"`
	Basis        []string              `json:"basis"`
	Change       string                `json:"change"`
	Significance string                `json:"significance"`
	Prediction   string                `json:"prediction"`
	P            float64               `json:"p"`
	Due          string                `json:"due"`
	Response     string                `json:"response"`
	Settle       map[string]Settlement `json:"settle"`
	Nominate     []string              `json:"nominate,omitempty"`
	Nominations  []string              `json:"nominations,omitempty"`
	Order        []string              `json:"order,omitempty"`
	Omitted      map[string]string     `json:"omitted,omitempty"`
	UsageIDs     []string              `json:"usage_record_ids,omitempty"`
}

// DecisionAudit summarizes structural and temporal verification of recorded
// beat and front decisions without scoring editorial importance.
type DecisionAudit struct {
	Schema             string            `json:"schema"`
	Scope              FreezeScope       `json:"scope"`
	ManifestSHA256     string            `json:"manifest_sha256"`
	DecisionCount      int               `json:"decision_count"`
	Heads              map[string]string `json:"heads"`
	Agenda             []string          `json:"agenda"`
	Settled            map[string]string `json:"settled"`
	Open               []string          `json:"open"`
	LinkedUsageRecords int               `json:"linked_usage_records"`
	AuditSHA256        string            `json:"audit_sha256"`
}

// ArmStoryItem is one arm's output item at an edition cutoff before blinding.
// StoryID carries continuing publication identity across editions (defaults to
// ItemKey when omitted) so cross-edition revisions are distinguished from
// redundant duplicate story openings.
type ArmStoryItem struct {
	ItemKey        string   `json:"item_key"`
	StoryID        string   `json:"story_id,omitempty"`
	PlacementRank  int      `json:"placement_rank"`
	IsLead         bool     `json:"is_lead"`
	PrimarySection string   `json:"primary_section"`
	Title          string   `json:"title"`
	Body           string   `json:"body"`
	CitedCaptures  []string `json:"cited_captures"`
	ModelVersion   string   `json:"model_version,omitempty"`
	DeskID         string   `json:"desk_id,omitempty"`
	TrajectoryID   string   `json:"trajectory_id,omitempty"`
}

// ArmEditionOutput groups one arm's items at one edition cutoff.
type ArmEditionOutput struct {
	ArmID     string         `json:"arm_id"`
	EditionID string         `json:"edition_id"`
	Items     []ArmStoryItem `json:"items"`
}

// BlindItem is what an independent labeler sees: zero arm, placement, score,
// model, desk, story_id, or trajectory metadata.
type BlindItem struct {
	BlindItemID   string   `json:"blind_item_id"`
	EditionID     string   `json:"edition_id"`
	EditionClock  string   `json:"edition_clock"`
	Title         string   `json:"title"`
	Body          string   `json:"body"`
	CitedCaptures []string `json:"cited_captures"`
}

// BlindPacket is handed to independent labelers. It carries no arm or
// placement data, binds the pre-frozen rubric, and is ordered solely by salted
// blind_item_id.
type BlindPacket struct {
	Schema         string      `json:"schema"`
	Scope          FreezeScope `json:"scope"`
	ManifestSHA256 string      `json:"manifest_sha256"`
	Rubric         LabelRubric `json:"rubric"`
	RubricSHA256   string      `json:"rubric_sha256"`
	Items          []BlindItem `json:"items"`
	PacketSHA256   string      `json:"packet_sha256"`
}

// UnblindKeyEntry maps one blind_item_id back to its arm, continuing story
// identity, and placement. Kept sealed apart from BlindPacket (0600) until all
// disputes are resolved.
type UnblindKeyEntry struct {
	BlindItemID    string `json:"blind_item_id"`
	ArmID          string `json:"arm_id"`
	EditionID      string `json:"edition_id"`
	ItemKey        string `json:"item_key"`
	StoryID        string `json:"story_id"`
	PlacementRank  int    `json:"placement_rank"`
	IsLead         bool   `json:"is_lead"`
	PrimarySection string `json:"primary_section"`
}

// UnblindKey is the sealed mapping from blind items back to arms/placements.
type UnblindKey struct {
	Schema         string            `json:"schema"`
	Scope          FreezeScope       `json:"scope"`
	ManifestSHA256 string            `json:"manifest_sha256"`
	PacketSHA256   string            `json:"packet_sha256"`
	SaltSHA256     string            `json:"salt_sha256"`
	Entries        []UnblindKeyEntry `json:"entries"`
	KeySHA256      string            `json:"key_sha256"`
}

// BlindCustodyCommitment is the external pre-labeling commitment emitted by
// BuildBlindPacket alongside the sealed UnblindKey. It carries zero arm or
// placement data and pins KeySHA256 and PacketSHA256 before labeling starts so
// the UnblindKey cannot be altered and re-hashed after seeing labels.
type BlindCustodyCommitment struct {
	Schema           string      `json:"schema"`
	Scope            FreezeScope `json:"scope"`
	ManifestSHA256   string      `json:"manifest_sha256"`
	RubricSHA256     string      `json:"rubric_sha256"`
	PacketSHA256     string      `json:"packet_sha256"`
	KeySHA256        string      `json:"key_sha256"`
	ItemCount        int         `json:"item_count"`
	CommitmentSHA256 string      `json:"commitment_sha256"`
}

// BlindLabelCustodyReceipt is the external pre-unblinding commitment emitted
// by SealBlindLabels (without access to UnblindKey). It pins the exact blind
// label and dispute-resolution submission digest and SealedAt timestamp
// strictly before unblinding.
type BlindLabelCustodyReceipt struct {
	Schema           string      `json:"schema"`
	Scope            FreezeScope `json:"scope"`
	ManifestSHA256   string      `json:"manifest_sha256"`
	PacketSHA256     string      `json:"packet_sha256"`
	KeySHA256        string      `json:"key_sha256"`
	CommitmentSHA256 string      `json:"commitment_sha256"`
	SubmissionSHA256 string      `json:"submission_sha256"`
	SealedAt         string      `json:"sealed_at"`
	LabelCount       int         `json:"label_count"`
	ResolutionCount  int         `json:"resolution_count"`
	ReceiptSHA256    string      `json:"receipt_sha256"`
}

// BlindLabel is one independent annotator's blind judgment of one BlindItem.
type BlindLabel struct {
	BlindItemID        string   `json:"blind_item_id"`
	LabelerID          string   `json:"labeler_id"`
	MissingObservation bool     `json:"missing_observation,omitempty"`
	MissingReason      string   `json:"missing_reason,omitempty"`
	IncidentID         string   `json:"incident_id,omitempty"`
	SeparateAngleValid *bool    `json:"separate_angle_valid,omitempty"`
	LeadWorthy         *bool    `json:"lead_worthy,omitempty"`
	PrimarySection     string   `json:"primary_section,omitempty"`
	SecondarySections  []string `json:"secondary_sections,omitempty"`
	CitationSupported  *bool    `json:"citation_supported,omitempty"`
	FalseMerge         *bool    `json:"false_merge,omitempty"`
}

// DisputeResolution records adjudication of an inter-labeler disagreement
// completed strictly before unblinding.
type DisputeResolution struct {
	BlindItemID              string   `json:"blind_item_id"`
	ResolvedBy               string   `json:"resolved_by"`
	ResolvedAt               string   `json:"resolved_at"`
	ResolvedBeforeUnblinding bool     `json:"resolved_before_unblinding"`
	Rationale                string   `json:"rationale"`
	MissingObservation       bool     `json:"missing_observation,omitempty"`
	MissingReason            string   `json:"missing_reason,omitempty"`
	IncidentID               string   `json:"incident_id,omitempty"`
	SeparateAngleValid       *bool    `json:"separate_angle_valid,omitempty"`
	LeadWorthy               *bool    `json:"lead_worthy,omitempty"`
	PrimarySection           string   `json:"primary_section,omitempty"`
	SecondarySections        []string `json:"secondary_sections,omitempty"`
	CitationSupported        *bool    `json:"citation_supported,omitempty"`
	FalseMerge               *bool    `json:"false_merge,omitempty"`
}

// BlindLabelSubmission bundles the pre-frozen rubric, blind labels, and
// pre-unblinding dispute resolutions.
type BlindLabelSubmission struct {
	PacketSHA256 string              `json:"packet_sha256"`
	UnblindedAt  string              `json:"unblinded_at"`
	Rubric       LabelRubric         `json:"rubric"`
	Labels       []BlindLabel        `json:"labels"`
	Resolutions  []DisputeResolution `json:"resolutions,omitempty"`
}

// BlindLabelInputs groups the raw verified blinding and external custody
// artifacts passed into AccountUsage so per-incident denominators are
// reconstructed directly via AuditBlindLabels rather than trusting a
// pre-computed report JSON.
type BlindLabelInputs struct {
	Packet     BlindPacket
	Key        UnblindKey
	Commitment BlindCustodyCommitment
	Receipt    BlindLabelCustodyReceipt
	Submission BlindLabelSubmission
}

// ArmLabelMetrics aggregates purely factual counts derived from independent
// blind labels after valid unblinding. No synthetic importance formula is used.
type ArmLabelMetrics struct {
	ArmID                             string `json:"arm_id"`
	PublicationsCount                 int    `json:"publications_count"`
	DistinctIncidentsPublished        int    `json:"distinct_incidents_published"`
	DistinctCorrectlyCoveredIncidents int    `json:"distinct_correctly_covered_incidents"`
	DistinctEverCleanIncidents        int    `json:"distinct_ever_clean_incidents"`
	RedundantOpenings                 int    `json:"redundant_openings"`
	SameEditionDuplicateOpenings      int    `json:"same_edition_duplicate_openings"`
	FalseMergeFlags                   int    `json:"false_merge_flags"`
	LeadChoicesCount                  int    `json:"lead_choices_count"`
	LeadChoicesWorthyCount            int    `json:"lead_choices_worthy_count"`
	LeadChoicesUnworthyCount          int    `json:"lead_choices_unworthy_count"`
	LeadWorthyIncidentsCovered        int    `json:"lead_worthy_incidents_covered"`
	LeadWorthyIncidentsInTop10        int    `json:"lead_worthy_incidents_in_top_10"`
	LeadWorthyCorrectlyCoveredInTop10 int    `json:"lead_worthy_correctly_covered_in_top_10"`
	PrimarySectionMatches             int    `json:"primary_section_matches"`
	PrimarySectionErrors              int    `json:"primary_section_errors"`
	CitationSupportedCount            int    `json:"citation_supported_count"`
	CitationUnsupportedCount          int    `json:"citation_unsupported_count"`
	MissingObservations               int    `json:"missing_observations"`
}

// LabelAuditReport is the sealed output of AuditBlindLabels.
type LabelAuditReport struct {
	Schema                     string                     `json:"schema"`
	Scope                      FreezeScope                `json:"scope"`
	ManifestSHA256             string                     `json:"manifest_sha256"`
	PacketSHA256               string                     `json:"packet_sha256"`
	KeySHA256                  string                     `json:"key_sha256"`
	CommitmentSHA256           string                     `json:"commitment_sha256"`
	LabelReceiptSHA256         string                     `json:"label_receipt_sha256"`
	RubricSHA256               string                     `json:"rubric_sha256"`
	RubricVersion              string                     `json:"rubric_version"`
	InformativeSample          int                        `json:"informative_sample"`
	MinRequiredSample          int                        `json:"min_required_sample"`
	MinLabelersRequired        int                        `json:"min_labelers_required"`
	MinLabelersPerItemObserved int                        `json:"min_labelers_per_item_observed"`
	TotalLeadWorthyIncidents   int                        `json:"total_lead_worthy_incidents"`
	SampleAdequate             bool                       `json:"sample_adequate"`
	DisputesTotal              int                        `json:"disputes_total"`
	DisputesResolved           int                        `json:"disputes_resolved"`
	UnresolvedDisputes         int                        `json:"unresolved_disputes"`
	MissingObservations        int                        `json:"missing_observations"`
	Arms                       map[string]ArmLabelMetrics `json:"arms"`
	ReportSHA256               string                     `json:"report_sha256"`
}

// SourceCoverage declares whether each required production telemetry source
// is complete, partial, or missing for a usage ledger.
type SourceCoverage struct {
	CaptureAvailability string `json:"capture_availability"`
	GatewayServedCalls  string `json:"gateway_served_calls"`
	GatewayFailedCalls  string `json:"gateway_failed_calls"`
	JevReceiptsAndFails string `json:"jev_receipts_and_fails"`
	EmbeddingLedger     string `json:"embedding_ledger"`
	GuestTapeUsage      string `json:"guest_tape_usage"`
	EditionBacklog      string `json:"edition_backlog"`
}

// BacklogSample records observed queue depth and wait time inside the window.
type BacklogSample struct {
	At          string `json:"at"`
	QueueDepth  int    `json:"queue_depth"`
	QueueWaitMS int64  `json:"queue_wait_ms"`
}

// UsageRecord is one model, Jev, or embedding invocation (succeeded or failed).
type UsageRecord struct {
	RecordID            string   `json:"record_id"`
	SharedWorkID        string   `json:"shared_work_id,omitempty"`
	ArmID               string   `json:"arm_id"`
	OccurredAt          string   `json:"occurred_at"`
	Stage               string   `json:"stage"`
	Provider            string   `json:"provider"`
	RequestedModel      string   `json:"requested_model"`
	ServedModel         string   `json:"served_model"`
	Status              string   `json:"status"`
	Attempt             int      `json:"attempt"`
	ErrorClass          string   `json:"error_class,omitempty"`
	InputTokens         int64    `json:"input_tokens"`
	CachedInput         int64    `json:"cached_input_tokens,omitempty"`
	CacheWrite5mTokens  int64    `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens  int64    `json:"cache_write_1h_tokens,omitempty"`
	OutputTokens        int64    `json:"output_tokens"`
	LatencyMS           int64    `json:"latency_ms"`
	IncidentID          string   `json:"incident_id,omitempty"`
	ReferencedIncidents []string `json:"referenced_incidents,omitempty"`
	DecisionID          string   `json:"decision_id,omitempty"`
	EditionID           string   `json:"edition_id,omitempty"`
}

// UsageLedger is the complete usage input for one arm over a frozen manifest.
type UsageLedger struct {
	Schema         string                `json:"schema"`
	ManifestSHA256 string                `json:"manifest_sha256"`
	ArmID          string                `json:"arm_id"`
	SourceCoverage SourceCoverage        `json:"source_coverage"`
	DayMonitoring  []DayMonitoringStatus `json:"day_monitoring"`
	BacklogSamples []BacklogSample       `json:"backlog_samples"`
	Records        []UsageRecord         `json:"records"`
}

// UsageTotals holds aggregated call, token, spend, retry, failure, and latency stats.
type UsageTotals struct {
	Calls                  int     `json:"calls"`
	SucceededCalls         int     `json:"succeeded_calls"`
	FailedCalls            int     `json:"failed_calls"`
	RetryCalls             int     `json:"retry_calls"`
	SharedWorkDeduplicated int     `json:"shared_work_deduplicated"`
	InputTokens            int64   `json:"input_tokens"`
	CachedInputTokens      int64   `json:"cached_input_tokens"`
	CacheWrite5mTokens     int64   `json:"cache_write_5m_tokens"`
	CacheWrite1hTokens     int64   `json:"cache_write_1h_tokens"`
	OutputTokens           int64   `json:"output_tokens"`
	TotalTokens            int64   `json:"total_tokens"`
	SpendUSD               float64 `json:"spend_usd"`
	TotalLatencyMS         int64   `json:"total_latency_ms"`
	FailedTokens           int64   `json:"failed_tokens"`
	FailedSpendUSD         float64 `json:"failed_spend_usd"`
	UnattributedCalls      int     `json:"unattributed_calls"`
	UnattributedTokens     int64   `json:"unattributed_tokens"`
	UnattributedSpendUSD   float64 `json:"unattributed_spend_usd"`
	LatencyP50MS           int64   `json:"latency_p50_ms"`
	LatencyP95MS           int64   `json:"latency_p95_ms"`
	LatencyMaxMS           int64   `json:"latency_max_ms"`
}

// DayUsage reports all usage, overhead, monitoring status, latency, and backlog
// on one UTC day, including quiet or zero-publication days.
type DayUsage struct {
	Day                string                `json:"day"`
	MonitoringStatus   string                `json:"monitoring_status"`
	ZeroUsageObserved  bool                  `json:"zero_usage_observed"`
	Calls              int                   `json:"calls"`
	SucceededCalls     int                   `json:"succeeded_calls"`
	FailedCalls        int                   `json:"failed_calls"`
	RetryCalls         int                   `json:"retry_calls"`
	InputTokens        int64                 `json:"input_tokens"`
	CachedInputTokens  int64                 `json:"cached_input_tokens"`
	OutputTokens       int64                 `json:"output_tokens"`
	TotalTokens        int64                 `json:"total_tokens"`
	SpendUSD           float64               `json:"spend_usd"`
	TotalLatencyMS     int64                 `json:"total_latency_ms"`
	LatencyP50MS       int64                 `json:"latency_p50_ms"`
	LatencyP95MS       int64                 `json:"latency_p95_ms"`
	LatencyMaxMS       int64                 `json:"latency_max_ms"`
	BacklogSampleCount int                   `json:"backlog_sample_count"`
	MaxBacklogDepth    int                   `json:"max_backlog_depth"`
	QueueWaitP95MS     int64                 `json:"queue_wait_p95_ms"`
	ByStage            map[string]StageUsage `json:"by_stage"`
}

// StageUsage aggregates calls, tokens, spend, retries, failures, and latency for one stage.
type StageUsage struct {
	Stage          string  `json:"stage"`
	Calls          int     `json:"calls"`
	SucceededCalls int     `json:"succeeded_calls"`
	FailedCalls    int     `json:"failed_calls"`
	RetryCalls     int     `json:"retry_calls"`
	InputTokens    int64   `json:"input_tokens"`
	OutputTokens   int64   `json:"output_tokens"`
	TotalTokens    int64   `json:"total_tokens"`
	SpendUSD       float64 `json:"spend_usd"`
	TotalLatencyMS int64   `json:"total_latency_ms"`
	LatencyP50MS   int64   `json:"latency_p50_ms"`
	LatencyP95MS   int64   `json:"latency_p95_ms"`
}

// SharedWorkUsage represents one deduplicated shared work item counted once
// across all referencing incidents in order-independent fashion.
type SharedWorkUsage struct {
	SharedWorkID        string   `json:"shared_work_id"`
	Stage               string   `json:"stage"`
	Calls               int      `json:"calls"`
	FailedCalls         int      `json:"failed_calls"`
	RetryCalls          int      `json:"retry_calls"`
	TotalTokens         int64    `json:"total_tokens"`
	SpendUSD            float64  `json:"spend_usd"`
	TotalLatencyMS      int64    `json:"total_latency_ms"`
	ReferencedIncidents []string `json:"referenced_incidents,omitempty"`
}

// IncidentUsage aggregates unshared direct work (including latency) attributed
// exclusively to one incident, plus sorted references to shared work counted
// once in UsageReport.SharedWork.
type IncidentUsage struct {
	IncidentID           string   `json:"incident_id"`
	DirectCalls          int      `json:"direct_calls"`
	DirectTokens         int64    `json:"direct_tokens"`
	DirectSpendUSD       float64  `json:"direct_spend_usd"`
	DirectLatencyTotalMS int64    `json:"direct_latency_total_ms"`
	DirectLatencyP50MS   int64    `json:"direct_latency_p50_ms"`
	DirectLatencyP95MS   int64    `json:"direct_latency_p95_ms"`
	DirectLatencyMaxMS   int64    `json:"direct_latency_max_ms"`
	SharedWorkIDs        []string `json:"shared_work_ids,omitempty"`
}

// PerIncidentSummary divides FULL totals (including overhead, shared work
// counted once, retries, failed work, and latency) by the blind-verified count
// of distinct correctly covered incidents.
type PerIncidentSummary struct {
	DistinctCorrectlyCoveredIncidents int     `json:"distinct_correctly_covered_incidents"`
	Calls                             float64 `json:"calls"`
	FailedCalls                       float64 `json:"failed_calls"`
	RetryCalls                        float64 `json:"retry_calls"`
	InputTokens                       float64 `json:"input_tokens"`
	OutputTokens                      float64 `json:"output_tokens"`
	TotalTokens                       float64 `json:"total_tokens"`
	SpendUSD                          float64 `json:"spend_usd"`
	TotalLatencyMS                    float64 `json:"total_latency_ms"`
	CallLatencyP50MS                  int64   `json:"call_latency_p50_ms"`
	CallLatencyP95MS                  int64   `json:"call_latency_p95_ms"`
	CallLatencyMaxMS                  int64   `json:"call_latency_max_ms"`
	MaxBacklogDepth                   int     `json:"max_backlog_depth"`
	QueueWaitP95MS                    int64   `json:"queue_wait_p95_ms"`
}

// UsageReport is the complete, auditable output of AccountUsage (acceptance
// eligible, with blind-verified denominator) or AccountUsageDiagnostic
// (explicitly non-acceptance eligible, distinct UsageDiagnosticSchema).
type UsageReport struct {
	Schema                      string                `json:"schema"`
	AcceptanceEligible          bool                  `json:"acceptance_eligible"`
	NonAcceptanceReason         string                `json:"non_acceptance_reason,omitempty"`
	Scope                       FreezeScope           `json:"scope"`
	ManifestSHA256              string                `json:"manifest_sha256"`
	CostScheduleSHA256          string                `json:"cost_schedule_sha256"`
	LabelAuditSHA256            string                `json:"label_audit_sha256,omitempty"`
	CommitmentSHA256            string                `json:"commitment_sha256,omitempty"`
	LabelReceiptSHA256          string                `json:"label_receipt_sha256,omitempty"`
	ArmID                       string                `json:"arm_id"`
	Days                        []DayUsage            `json:"days"`
	ByStage                     map[string]StageUsage `json:"by_stage"`
	Totals                      UsageTotals           `json:"totals"`
	SharedWork                  []SharedWorkUsage     `json:"shared_work,omitempty"`
	PerIncident                 []IncidentUsage       `json:"per_incident,omitempty"`
	PerCorrectlyCoveredIncident *PerIncidentSummary   `json:"per_correctly_covered_incident,omitempty"`
}

// ExternalCustodyAnchor is an opaque proof record issued by an independent
// external append-only custody authority (such as a transparency log, TSA, or
// isolated evaluator store) binding a commitment or label-custody digest to an
// authority-attested timestamp and monotonic log index.
type ExternalCustodyAnchor struct {
	AnchorID      string `json:"anchor_id"`
	AuthorityID   string `json:"authority_id"`
	SubjectKind   string `json:"subject_kind"`
	SubjectSHA256 string `json:"subject_sha256"`
	AnchoredAt    string `json:"anchored_at"`
	LogIndex      int64  `json:"log_index"`
	Proof         string `json:"proof"`
}

// AcceptanceAnchorAttestation records the authority-verified fields of an
// ExternalCustodyAnchor inside a sealed AcceptanceReport.
type AcceptanceAnchorAttestation struct {
	AuthorityID   string `json:"authority_id"`
	AnchorID      string `json:"anchor_id"`
	SubjectKind   string `json:"subject_kind"`
	SubjectSHA256 string `json:"subject_sha256"`
	AnchoredAt    string `json:"anchored_at"`
	LogIndex      int64  `json:"log_index"`
}

// AcceptanceInputs bundles every verified artifact required by the single K27
// N0 acceptance boundary (EvaluateAcceptance).
type AcceptanceInputs struct {
	Manifest           Manifest
	CanonicalIntake    []byte
	Decisions          []ModelDecision
	UsageLedger        UsageLedger
	BlindInputs        *BlindLabelInputs
	CommitmentAnchor   *ExternalCustodyAnchor
	LabelReceiptAnchor *ExternalCustodyAnchor
}

// AcceptanceReport is the sole K27 N0 artifact capable of attesting
// acceptance_eligible=true, emitted only by EvaluateAcceptance after verifying
// a certified 7-day holdout, exact-provider authorized catalog (including
// judges and unresolved inventory), audited decisions on the same ledger,
// blind labeling isolation with clean-only denominator, and independent
// external custody anchors with verified chronology.
type AcceptanceReport struct {
	DecisionTranscriptSHA256 string                       `json:"decision_transcript_sha256,omitempty"`
	UsageLedgerSHA256        string                       `json:"usage_ledger_sha256,omitempty"`
	Schema                   string                       `json:"schema"`
	AcceptanceEligible       bool                         `json:"acceptance_eligible"`
	NonAcceptanceReason      string                       `json:"non_acceptance_reason,omitempty"`
	Scope                    FreezeScope                  `json:"scope"`
	ArmID                    string                       `json:"arm_id"`
	ManifestSHA256           string                       `json:"manifest_sha256"`
	CostScheduleSHA256       string                       `json:"cost_schedule_sha256"`
	DecisionAuditSHA256      string                       `json:"decision_audit_sha256,omitempty"`
	LabelAuditSHA256         string                       `json:"label_audit_sha256,omitempty"`
	CommitmentSHA256         string                       `json:"commitment_sha256,omitempty"`
	LabelReceiptSHA256       string                       `json:"label_receipt_sha256,omitempty"`
	CommitmentAnchor         *AcceptanceAnchorAttestation `json:"commitment_anchor,omitempty"`
	LabelReceiptAnchor       *AcceptanceAnchorAttestation `json:"label_receipt_anchor,omitempty"`
	DecisionAudit            *DecisionAudit               `json:"decision_audit,omitempty"`
	LabelAudit               *LabelAuditReport            `json:"label_audit,omitempty"`
	UsageReport              *UsageReport                 `json:"usage_report,omitempty"`
	AcceptanceSHA256         string                       `json:"acceptance_sha256,omitempty"`
}

// ProductionSourceGap documents one concrete missing production source found
// by inspecting the repository, blocking a real 7-day N0 freeze.
type ProductionSourceGap struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	CodeRefs      []string `json:"code_refs"`
	MissingFact   string   `json:"missing_fact"`
	ImpactOnN0    string   `json:"impact_on_n0"`
	RequiredSeam  string   `json:"required_seam"`
	CoverageField string   `json:"coverage_field"`
}
