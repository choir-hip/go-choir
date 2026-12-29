// Package newsroom is the offline, deterministic K27 persistent newsroom
// replay: Sports and Geography beat desks plus a distinct persistent front
// editor over the existing world-machine and editorial projection machinery.
//
// It makes no network or provider calls, writes nothing outside the caller's
// local projection path, and owns no production boot wiring. See
// docs/changes/2026-12-28-offline-newsroom-replay.md.
package newsroom

import (
	"time"

	"github.com/yusefmosiah/go-choir/internal/editorial"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

const (
	ScenarioSchema = "choir.newsroom-offline-scenario.v2"
	ReceiptSchema  = "choir.newsroom-offline-replay-receipt.v2"
	ArchiveSchema  = "choir.newsroom-offline-replay-archive.v2"
	ReceiptVersion = 2
)

// Scenario is the sealed offline input: seeded beats, desk policies, fixture
// research answers and ordered batches of deliveries and edition clocks.
type Scenario struct {
	Schema                 string                          `json:"schema"`
	Name                   string                          `json:"name"`
	OwnerID                string                          `json:"owner_id"`
	ComputerID             string                          `json:"computer_id"`
	Epoch                  string                          `json:"epoch"`
	Start                  time.Time                       `json:"start"`
	ProminenceGraceSeconds int                             `json:"prominence_grace_seconds,omitempty"`
	Beats                  []worldmachine.NewsroomBeatSpec `json:"beats"`
	Policies               []BeatPolicy                    `json:"policies,omitempty"`
	Research               []ResearchFixture               `json:"inquiries"`
	Batches                []Batch                         `json:"batches"`
}

type BeatPolicy struct {
	Slug                 string `json:"slug"`
	CorroborationMinutes int    `json:"corroboration_minutes,omitempty"`
	FollowupMinutes      int    `json:"followup_minutes,omitempty"`
}

type ResearchFixture struct {
	QuestionKey        string   `json:"question_key"`
	Question           string   `json:"question"`
	Answer             string   `json:"answer"`
	Sufficient         bool     `json:"sufficient"`
	EvidenceCaptureIDs []string `json:"evidence_capture_ids,omitempty"`
	EvidenceSource     string   `json:"evidence_source,omitempty"`
}

type Batch struct {
	ID                      string          `json:"id"`
	At                      time.Time       `json:"at"`
	Deliveries              []Delivery      `json:"deliveries"`
	Tick                    bool            `json:"tick,omitempty"`
	Edition                 *EditionRequest `json:"edition,omitempty"`
	RedeliverLastNomination bool            `json:"redeliver_last_nomination,omitempty"`
}

type EditionRequest struct {
	ID    string    `json:"id"`
	Clock time.Time `json:"clock"`
}

type Delivery struct {
	BodyRef          string   `json:"body_ref,omitempty"`
	SourceFeedID     string   `json:"source_feed_id,omitempty"`
	DocHash          string   `json:"doc_hash,omitempty"`
	ProvenanceLabels []string `json:"provenance_labels,omitempty"`
	PublishedAt      string   `json:"published_at,omitempty"`

	DeliveryID  string    `json:"delivery_id"`
	CaptureID   string    `json:"capture_id"`
	Publisher   string    `json:"publisher"`
	URL         string    `json:"url"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	Entities    []string  `json:"entities,omitempty"`
	Kind        string    `json:"kind,omitempty"`
	AvailableAt time.Time `json:"available_at,omitempty"`
	DeliveredAt time.Time `json:"delivered_at,omitempty"`
	Questions   []string  `json:"questions,omitempty"`
}

// RunOptions controls where the local editorial projection SQLite file lives.
type RunOptions struct {
	ProjectionPath string
}

// Archive is the durable resume state: the scenario and how many batches were
// fully processed plus any open obligation at interruption.
type Archive struct {
	Schema           string       `json:"schema"`
	Scenario         Scenario     `json:"scenario"`
	ProcessedBatches int          `json:"processed_batches"`
	OpenObligations  []Obligation `json:"open_obligations,omitempty"`
	Digest           string       `json:"digest"`
}

type Obligation struct {
	ID            string    `json:"id"`
	Kind          string    `json:"kind"`
	DeskID        string    `json:"desk_id,omitempty"`
	QuestionKey   string    `json:"question_key,omitempty"`
	ResearchRunID string    `json:"research_run_id,omitempty"`
	OpenedAt      time.Time `json:"opened_at"`
}

type ClosedObligation struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	DeskID      string    `json:"desk_id,omitempty"`
	QuestionKey string    `json:"question_key,omitempty"`
	Reason      string    `json:"reason"`
	Resumed     bool      `json:"resumed"`
	ClosedAt    time.Time `json:"closed_at"`
}

type RestartRecord struct {
	ClosedObligations []ClosedObligation `json:"closed_obligations,omitempty"`
}

// InterruptedBatchRecord records an input batch accepted into a durable batch
// intent that crashed before its atomic guest checkpoint committed. The input
// intent commitment record stays canonical; reopen closes its open research
// obligations once and never resumes or repeats the crashed run.
type InterruptedBatchRecord struct {
	ID            string    `json:"id"`
	Digest        string    `json:"digest"`
	InputRecordID string    `json:"input_record_id,omitempty"`
	At            time.Time `json:"at,omitempty"`
	InterruptedAt time.Time `json:"interrupted_at,omitempty"`
	Reason        string    `json:"reason"`
}

// Receipt is the complete deterministic replay result. Digest is the SHA-256
// of the canonical JSON of Receipt with Digest empty.
type Receipt struct {
	Schema             string                   `json:"schema"`
	Version            int                      `json:"version"`
	Name               string                   `json:"name"`
	ScenarioDigest     string                   `json:"scenario_digest"`
	Digest             string                   `json:"digest"`
	Head               HeadState                `json:"head"`
	Trajectories       []DeskTrajectory         `json:"trajectories"`
	Front              FrontTrajectory          `json:"front"`
	Wakes              []WakeRecord             `json:"wakes"`
	ResearchRuns       []ResearchRun            `json:"research_runs"`
	Publications       []PublicationRecord      `json:"publications"`
	Predictions        []PredictionRecord       `json:"predictions"`
	Lessons            []LessonRecord           `json:"lessons"`
	Scores             []ScoreRecord            `json:"scores"`
	DeliveryOutcomes   []DeliveryOutcome        `json:"delivery_outcomes"`
	Conflicts          []ConflictRecord         `json:"conflicts,omitempty"`
	NoOps              []NoOpRecord             `json:"no_ops"`
	Editions           []EditionRecord          `json:"editions"`
	Costs              CostLedger               `json:"costs"`
	Restart            *RestartRecord           `json:"restart,omitempty"`
	InterruptedBatches []InterruptedBatchRecord `json:"interrupted_batches,omitempty"`
}

type HeadState struct {
	ProjectionHead       uint64 `json:"projection_head"`
	ProjectionHeadDigest string `json:"projection_head_digest"`
	ProjectionDigest     string `json:"projection_digest"`
	WorldMachineEvents   int    `json:"world_machine_events"`
	WorldMachineSources  int    `json:"world_machine_sources"`
	WorldMachineEntities int    `json:"world_machine_entities"`
	WorldMachineDigest   string `json:"world_machine_digest"`
}

type DeskTrajectory struct {
	DeskID        string                       `json:"desk_id"`
	BeatSlug      string                       `json:"beat_slug"`
	Incidents     []IncidentTrajectory         `json:"incidents"`
	OpenQuestions []OpenQuestion               `json:"open_questions,omitempty"`
	Lessons       []LessonRecord               `json:"lessons,omitempty"`
	Decisions     []DecisionRecord             `json:"decisions,omitempty"`
	Calibration   worldmachine.DeskCalibration `json:"calibration"`
	Trust         worldmachine.TrustEstimate   `json:"trust"`
	ForecastIDs   []string                     `json:"forecast_ids,omitempty"`
}

type IncidentTrajectory struct {
	IncidentID     string           `json:"incident_id"`
	OutcomeEventID string           `json:"outcome_event_id"`
	BeatID         string           `json:"beat_id"`
	Title          string           `json:"title"`
	Entities       []string         `json:"entities,omitempty"`
	CaptureIDs     []string         `json:"capture_ids,omitempty"`
	Publishers     []string         `json:"publishers,omitempty"`
	Corrections    []string         `json:"corrections,omitempty"`
	Beliefs        []BeliefRecord   `json:"beliefs,omitempty"`
	DisputedFacts  []DisputedFact   `json:"disputed_facts,omitempty"`
	OpenQuestions  []OpenQuestion   `json:"open_questions,omitempty"`
	PriorDecisions []DecisionRecord `json:"prior_decisions,omitempty"`
	RevisionIDs    []string         `json:"revision_ids,omitempty"`
	PublicationIDs []string         `json:"publication_ids,omitempty"`
	NominationIDs  []string         `json:"nomination_ids,omitempty"`
	ResearchRunIDs []string         `json:"research_run_ids,omitempty"`
}

type BeliefRecord struct {
	At           time.Time `json:"at"`
	Claim        string    `json:"claim"`
	Basis        []string  `json:"basis,omitempty"`
	Outlets      []string  `json:"outlets,omitempty"`
	Disputed     bool      `json:"disputed,omitempty"`
	DisputedWith []string  `json:"disputed_with,omitempty"`
}

type DisputedFact struct {
	At         time.Time `json:"at"`
	Claim      string    `json:"claim"`
	Against    string    `json:"against"`
	CaptureID  string    `json:"capture_id"`
	AgainstCap string    `json:"against_capture_id,omitempty"`
	Resolution string    `json:"resolution,omitempty"`
}

type OpenQuestion struct {
	QuestionKey   string    `json:"question_key"`
	Question      string    `json:"question"`
	DeskID        string    `json:"desk_id"`
	IncidentID    string    `json:"incident_id"`
	CaptureID     string    `json:"capture_id,omitempty"`
	OpenedAt      time.Time `json:"opened_at"`
	ResearchRunID string    `json:"research_run_id,omitempty"`
	Status        string    `json:"status,omitempty"`
}

type DecisionRecord struct {
	At         time.Time `json:"at"`
	DeskID     string    `json:"desk_id"`
	IncidentID string    `json:"incident_id,omitempty"`
	Action     string    `json:"action"`
	Reason     string    `json:"reason"`
	Refs       []string  `json:"refs,omitempty"`
}

type LessonRecord struct {
	EventID        string    `json:"event_id"`
	DeskID         string    `json:"desk_id"`
	ScopeDeskID    string    `json:"scope_desk_id"`
	Text           string    `json:"text"`
	Rule           string    `json:"rule,omitempty"`
	Probability    float64   `json:"probability"`
	Horizon        time.Time `json:"horizon"`
	CreatedAt      time.Time `json:"created_at"`
	TargetEntities []string  `json:"target_entities,omitempty"`
	CitedEvents    []string  `json:"cited_events,omitempty"`
}

type ScoreRecord struct {
	EventID         string    `json:"event_id"`
	ScorerID        string    `json:"scorer_id"`
	ForecastEventID string    `json:"forecast_event_id"`
	Direction       string    `json:"direction"`
	SubjectID       string    `json:"subject_id"`
	Value           float64   `json:"value"`
	Probability     *float64  `json:"probability,omitempty"`
	Observed        *float64  `json:"observed,omitempty"`
	Notes           string    `json:"notes,omitempty"`
	At              time.Time `json:"at"`
}

type WakeRecord struct {
	ID                   string    `json:"id"`
	BatchID              string    `json:"batch_id"`
	At                   time.Time `json:"at"`
	DeskID               string    `json:"desk_id"`
	Material             bool      `json:"material"`
	Deferred             bool      `json:"deferred,omitempty"`
	Reason               string    `json:"reason"`
	Evidence             []string  `json:"evidence,omitempty"`
	MatchedPredictionIDs []string  `json:"matched_prediction_ids,omitempty"`
	ChangedIncidents     []string  `json:"changed_incidents,omitempty"`
	Actions              []string  `json:"actions,omitempty"`
	NoOpReason           string    `json:"no_op_reason,omitempty"`
}

type DeliveryOutcome struct {
	DeliveryID   string    `json:"delivery_id"`
	CaptureID    string    `json:"capture_id"`
	BatchID      string    `json:"batch_id"`
	At           time.Time `json:"at"`
	Status       string    `json:"status"`
	BeatID       string    `json:"beat_id,omitempty"`
	IncidentID   string    `json:"incident_id,omitempty"`
	Material     bool      `json:"material"`
	DelaySeconds int64     `json:"delay_seconds,omitempty"`
	Reason       string    `json:"reason,omitempty"`
}

type ConflictRecord struct {
	DeliveryID     string `json:"delivery_id"`
	CaptureID      string `json:"capture_id"`
	Reason         string `json:"reason"`
	ExistingDigest string `json:"existing_digest"`
	NewDigest      string `json:"new_digest"`
}

type NoOpRecord struct {
	BatchID string    `json:"batch_id"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Ref     string    `json:"ref,omitempty"`
	Reason  string    `json:"reason"`
}

type ResearchRequest struct {
	ID            string    `json:"id"`
	DeskID        string    `json:"desk_id"`
	DeskEntityID  string    `json:"desk_entity_id"`
	IncidentID    string    `json:"incident_id,omitempty"`
	CaptureID     string    `json:"capture_id,omitempty"`
	QuestionKey   string    `json:"question_key"`
	Question      string    `json:"question"`
	At            time.Time `json:"at"`
	Reason        string    `json:"reason"`
	Justification string    `json:"justification"`
}

type ResearchAttribution struct {
	DeskID       string `json:"desk_id"`
	DeskEntityID string `json:"desk_entity_id"`
	IncidentID   string `json:"incident_id,omitempty"`
	CaptureID    string `json:"capture_id,omitempty"`
	RequestID    string `json:"request_id"`
	ResultID     string `json:"result_id"`
}

type ResearchReuse struct {
	At         time.Time `json:"at"`
	DeskID     string    `json:"desk_id"`
	IncidentID string    `json:"incident_id,omitempty"`
	CaptureID  string    `json:"capture_id,omitempty"`
	RequestID  string    `json:"request_id"`
	Reason     string    `json:"reason"`
	ResultID   string    `json:"result_id"`
}

type ResearchRun struct {
	ID                 string                   `json:"id"`
	QuestionKey        string                   `json:"question_key"`
	Question           string                   `json:"question"`
	RequestedBy        []string                 `json:"requested_by"`
	Requests           []ResearchRequest        `json:"requests"`
	Attributions       []ResearchAttribution    `json:"attributions,omitempty"`
	Status             string                   `json:"status"`
	StartedAt          time.Time                `json:"started_at"`
	CompletedAt        *time.Time               `json:"completed_at,omitempty"`
	ResultID           string                   `json:"result_id,omitempty"`
	Answer             string                   `json:"answer,omitempty"`
	Sufficient         bool                     `json:"sufficient,omitempty"`
	EvidenceCaptureIDs []string                 `json:"evidence_capture_ids,omitempty"`
	EvidenceSource     string                   `json:"evidence_source,omitempty"`
	Justification      string                   `json:"justification,omitempty"`
	Casts              []types.CommitmentRecord `json:"casts,omitempty"`
	Reports            []types.CommitmentRecord `json:"reports,omitempty"`
	Reuses             []ResearchReuse          `json:"reuses,omitempty"`
	ClosedReason       string                   `json:"closed_reason,omitempty"`
}

type CitationRemoval struct {
	CaptureID string `json:"capture_id"`
	Publisher string `json:"publisher,omitempty"`
	Reason    string `json:"reason"`
}

type RevisionRecord struct {
	RevisionID                       string            `json:"revision_id"`
	RevisionNumber                   int               `json:"revision_number"`
	Title                            string            `json:"title"`
	Body                             string            `json:"body"`
	PublishedAt                      time.Time         `json:"published_at"`
	SupersedesRevisionID             string            `json:"supersedes_revision_id,omitempty"`
	RevisionEventID                  string            `json:"revision_event_id,omitempty"`
	Citations                        []string          `json:"citations,omitempty"`
	CitationAdditions                []string          `json:"citation_additions,omitempty"`
	CitationRemovals                 []CitationRemoval `json:"citation_removals,omitempty"`
	WorldMachineCitationEventIDs     []string          `json:"world_machine_citation_event_ids,omitempty"`
	WorldMachineCiteSupports         bool              `json:"world_machine_cite_supports,omitempty"`
	WorldMachineCiteRemovalsRecorded bool              `json:"world_machine_cite_removals_recorded,omitempty"`
	PredictionCitationIDs            []string          `json:"prediction_citation_ids,omitempty"`
	TranscludedRevisionIDs           []string          `json:"transcluded_revision_ids,omitempty"`
	ManifestAnchorIDs                []string          `json:"manifest_anchor_ids,omitempty"`
	ProminenceForecastIDs            []string          `json:"prominence_forecast_ids,omitempty"`
	Prominence                       float64           `json:"prominence"`
	PublisherCount                   int               `json:"publisher_count"`
	Reason                           string            `json:"reason,omitempty"`
}

type PublicationRecord struct {
	PublicationID string           `json:"publication_id"`
	DocID         string           `json:"doc_id"`
	RoutePath     string           `json:"route_path"`
	Title         string           `json:"title"`
	BeatID        string           `json:"beat_id"`
	BeatSlug      string           `json:"beat_slug"`
	IncidentID    string           `json:"incident_id"`
	Angle         string           `json:"angle"`
	Relationship  string           `json:"relationship"`
	SiblingOf     string           `json:"sibling_of,omitempty"`
	Reason        string           `json:"reason"`
	Revisions     []RevisionRecord `json:"revisions"`
}

type NominationRecord struct {
	NominationID    string    `json:"nomination_id"`
	FromDeskID      string    `json:"from_desk_id"`
	Kind            string    `json:"kind"`
	IncidentID      string    `json:"incident_id"`
	PublicationID   string    `json:"publication_id,omitempty"`
	RevisionID      string    `json:"revision_id,omitempty"`
	RevisionNumber  int       `json:"revision_number,omitempty"`
	Title           string    `json:"title,omitempty"`
	Changes         []string  `json:"changes,omitempty"`
	Significance    float64   `json:"significance"`
	Uncertainty     float64   `json:"uncertainty"`
	SourceCount     int       `json:"source_count"`
	Publishers      []string  `json:"publishers,omitempty"`
	CompetesWith    []string  `json:"competes_with,omitempty"`
	HorizonForecast string    `json:"horizon_forecast,omitempty"`
	Entities        []string  `json:"entities,omitempty"`
	RecordedAt      time.Time `json:"recorded_at"`
}

type ReconciliationRecord struct {
	At            time.Time `json:"at"`
	IncidentID    string    `json:"incident_id"`
	Action        string    `json:"action"`
	PublicationID string    `json:"publication_id,omitempty"`
	RevisionID    string    `json:"revision_id,omitempty"`
	CompetesWith  []string  `json:"competes_with,omitempty"`
	Reason        string    `json:"reason"`
}

type ChallengeRecord struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	ToDeskID   string    `json:"to_desk_id"`
	IncidentID string    `json:"incident_id"`
	EditionID  string    `json:"edition_id,omitempty"`
	Request    string    `json:"request"`
	Reason     string    `json:"reason"`
	Resolved   bool      `json:"resolved,omitempty"`
	ResolvedBy string    `json:"resolved_by,omitempty"`
}

type CommissionRecord struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	ToDeskID   string    `json:"to_desk_id"`
	IncidentID string    `json:"incident_id"`
	EditionID  string    `json:"edition_id,omitempty"`
	Missing    string    `json:"missing"`
	Reason     string    `json:"reason"`
	Resolved   bool      `json:"resolved,omitempty"`
}

type FrontTrajectory struct {
	DeskID           string                 `json:"desk_id"`
	Nominations      []NominationRecord     `json:"nominations"`
	Reconciliations  []ReconciliationRecord `json:"reconciliations"`
	Challenges       []ChallengeRecord      `json:"challenges,omitempty"`
	Commissions      []CommissionRecord     `json:"commissions,omitempty"`
	Editions         []string               `json:"editions"`
	Predictions      []string               `json:"predictions"`
	Lessons          []LessonRecord         `json:"lessons,omitempty"`
	Decisions        []DecisionRecord       `json:"decisions,omitempty"`
	NoOpNominations  int                    `json:"no_op_nominations"`
	NominationDedupe map[string]string      `json:"nomination_dedupe,omitempty"`
}

type EditionOmission struct {
	Kind          string `json:"kind"`
	ID            string `json:"id"`
	IncidentID    string `json:"incident_id,omitempty"`
	PublicationID string `json:"publication_id,omitempty"`
	Reason        string `json:"reason"`
	Detail        string `json:"detail,omitempty"`
}

type EditionRecord struct {
	ID                 string            `json:"id"`
	Clock              time.Time         `json:"clock"`
	Head               uint64            `json:"head"`
	HeadDigest         string            `json:"head_digest"`
	Epoch              string            `json:"epoch"`
	Witness            editorial.Witness `json:"witness"`
	ScoreOverlaySHA256 string            `json:"score_overlay_sha256"`
	LeadPublicationID  string            `json:"lead_publication_id"`
	Stories            []string          `json:"stories"`
	Omissions          []EditionOmission `json:"omissions,omitempty"`
	Predictions        []string          `json:"predictions,omitempty"`
	SectionEmphasis    []string          `json:"section_emphasis,omitempty"`
	Challenges         []string          `json:"challenges,omitempty"`
	Commissions        []string          `json:"commissions,omitempty"`
}

type PredictionMatch struct {
	SourceID        string    `json:"source_id"`
	CaptureID       string    `json:"capture_id"`
	BatchID         string    `json:"batch_id"`
	At              time.Time `json:"at"`
	MatchedEntities []string  `json:"matched_entities,omitempty"`
	Suppressed      bool      `json:"suppressed,omitempty"`
	Subscription    bool      `json:"subscription"`
}

type PredictionRecord struct {
	EventID      string            `json:"event_id"`
	AuthorDeskID string            `json:"author_desk_id"`
	IncidentID   string            `json:"incident_id,omitempty"`
	EditionID    string            `json:"edition_id,omitempty"`
	Kind         string            `json:"kind"`
	Probability  float64           `json:"probability"`
	Horizon      time.Time         `json:"horizon"`
	Grace        time.Duration     `json:"grace,omitempty"`
	CreatedAt    time.Time         `json:"created_at"`
	Status       string            `json:"status"`
	Matches      []PredictionMatch `json:"matches,omitempty"`
	SettledAt    *time.Time        `json:"settled_at,omitempty"`
	Verdict      string            `json:"verdict,omitempty"`
	HostScore    *float64          `json:"host_score,omitempty"`
	HostRule     string            `json:"host_rule,omitempty"`
	OutcomeRef   string            `json:"outcome_ref,omitempty"`
	OutcomeClass string            `json:"outcome_class,omitempty"`
	ChoiceRef    string            `json:"choice_ref,omitempty"`
}

type OutcomeCost struct {
	OutcomeID           string   `json:"outcome_id"`
	Unit                string   `json:"unit"`
	DeskID              string   `json:"desk_id,omitempty"`
	Captures            int      `json:"captures"`
	DuplicateDeliveries int      `json:"duplicate_deliveries"`
	Wakes               int      `json:"wakes"`
	PredictionMatches   int      `json:"prediction_matches"`
	ResearchRuns        int      `json:"research_runs"`
	ResearchReuses      int      `json:"research_reuses"`
	PublicationsOpened  int      `json:"publications_opened"`
	Revisions           int      `json:"revisions"`
	Siblings            int      `json:"siblings"`
	Editions            int      `json:"editions"`
	EditionStories      int      `json:"edition_stories"`
	SharedResearchIDs   []string `json:"shared_research_ids,omitempty"`
	ProviderCalls       int      `json:"provider_calls"`
	ModelTokens         *int64   `json:"model_tokens"`
	ProviderSpendUSD    *float64 `json:"provider_spend_usd"`
	Unknowns            []string `json:"unknowns"`
}

type CostLedger struct {
	PerOutcome []OutcomeCost `json:"per_outcome"`
	Totals     OutcomeCost   `json:"totals"`
	Unknowns   []string      `json:"unknowns"`
}
