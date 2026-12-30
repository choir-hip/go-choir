package types

import (
	"fmt"
	"strings"
	"unicode"
)

// K27 pre-story subbeat Research. Capture supplies verified evidence to a
// persistent Research desk keyed by subbeat before any Texture story exists.
// The host assignment and the research final recommendation are explicit typed
// bodies carried on the inbox Cast and Report; neither grants the guest any
// story-write or management authority.
const (
	ResearchSubbeatAssignmentSchemaV1     = "choir.research_subbeat_assignment.v1"
	ResearchSubbeatRecommendationSchemaV1 = "choir.research_subbeat_recommendation.v1"
	// ResearchSubbeatHostAgentID is the provenance agent of a host-authored
	// subbeat assignment record. It is not a desk and holds no authority.
	ResearchSubbeatHostAgentID = "host:research-subbeat"
	// ResearchSubbeatWeightZero explains why the host Cast states no probability.
	ResearchSubbeatWeightZero = "host-originated subbeat research Cast: no deciding model stated a probability"
)

// ResearchSubbeatAction is the closed set of recommendations a subbeat
// Research desk may return before any story is opened or fed.
type ResearchSubbeatAction string

const (
	ResearchSubbeatActionNew      ResearchSubbeatAction = "new"
	ResearchSubbeatActionExisting ResearchSubbeatAction = "existing"
	ResearchSubbeatActionHold     ResearchSubbeatAction = "hold"
)

// ResearchSubbeatAssignment is the host's explicit typed assignment to one
// persistent subbeat Research desk. CaptureIDs are verified captures the
// research desk must start from; Questions are additional threads.
type ResearchSubbeatAssignment struct {
	SchemaVersion    string   `json:"schema_version"`
	AssignmentID     string   `json:"assignment_id"`
	Subbeat          string   `json:"subbeat"`
	Question         string   `json:"question"`
	EventID          string   `json:"event_id,omitempty"`
	CandidateStoryID string   `json:"candidate_story_id,omitempty"`
	CaptureIDs       []string `json:"capture_ids"`
	Questions        []string `json:"questions,omitempty"`
}

// ResearchSubbeatRecommendation is the typed final recommendation a subbeat
// Research desk returns to its matching host assignment. It recommends, never
// opens or feeds a story.
type ResearchSubbeatRecommendation struct {
	SchemaVersion string                `json:"schema_version"`
	AssignmentID  string                `json:"assignment_id"`
	Subbeat       string                `json:"subbeat"`
	Action        ResearchSubbeatAction `json:"action"`
	StoryID       string                `json:"story_id,omitempty"`
	Title         string                `json:"title,omitempty"`
	MainPoint     string                `json:"main_point,omitempty"`
	Reason        string                `json:"reason,omitempty"`
	Summary       string                `json:"summary,omitempty"`
	ThreeCast     *ThreeCast            `json:"three_cast,omitempty"`
}

// SubbeatResearchAssignmentRecordID is the deterministic inbox record id of
// one host assignment, so a retry replays and a reply can be matched exactly.
func SubbeatResearchAssignmentRecordID(subbeat, assignmentID string) string {
	return "research-subbeat-assignment:" + strings.TrimSpace(subbeat) + ":" + strings.TrimSpace(assignmentID)
}

func cleanSubbeatField(value string, max int) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("is required")
	}
	if strings.IndexFunc(value, func(r rune) bool { return unicode.IsControl(r) }) >= 0 {
		return "", fmt.Errorf("must not contain control characters")
	}
	if len([]rune(value)) > max {
		return "", fmt.Errorf("is too long (at most %d characters)", max)
	}
	return value, nil
}

// NormalizeResearchSubbeatAssignment trims an assignment and defaults its
// schema when empty. Capture IDs and questions are trimmed and deduplicated.
func NormalizeResearchSubbeatAssignment(in ResearchSubbeatAssignment) (ResearchSubbeatAssignment, error) {
	if strings.TrimSpace(in.SchemaVersion) == "" {
		in.SchemaVersion = ResearchSubbeatAssignmentSchemaV1
	}
	in.SchemaVersion = strings.TrimSpace(in.SchemaVersion)
	in.AssignmentID = strings.TrimSpace(in.AssignmentID)
	in.Subbeat = strings.TrimSpace(in.Subbeat)
	in.Question = strings.TrimSpace(in.Question)
	in.EventID = strings.TrimSpace(in.EventID)
	in.CandidateStoryID = strings.TrimSpace(in.CandidateStoryID)
	seen := map[string]bool{}
	captures := make([]string, 0, len(in.CaptureIDs))
	for _, id := range in.CaptureIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		captures = append(captures, id)
	}
	in.CaptureIDs = captures
	seenQ := map[string]bool{}
	var questions []string
	for _, q := range in.Questions {
		q = strings.TrimSpace(q)
		if q == "" || seenQ[q] {
			continue
		}
		seenQ[q] = true
		questions = append(questions, q)
	}
	in.Questions = questions
	if err := ValidateResearchSubbeatAssignment(in); err != nil {
		return ResearchSubbeatAssignment{}, err
	}
	return in, nil
}

func ValidateResearchSubbeatAssignment(in ResearchSubbeatAssignment) error {
	if strings.TrimSpace(in.SchemaVersion) != ResearchSubbeatAssignmentSchemaV1 {
		return fmt.Errorf("schema_version must be %q", ResearchSubbeatAssignmentSchemaV1)
	}
	if _, err := cleanSubbeatField(in.AssignmentID, 200); err != nil {
		return fmt.Errorf("assignment_id %w", err)
	}
	if _, err := cleanSubbeatField(in.Subbeat, 200); err != nil {
		return fmt.Errorf("subbeat %w", err)
	}
	if _, err := cleanSubbeatField(in.Question, 2000); err != nil {
		return fmt.Errorf("question %w", err)
	}
	if strings.TrimSpace(in.EventID) != "" {
		if _, err := cleanSubbeatField(in.EventID, 200); err != nil {
			return fmt.Errorf("event_id %w", err)
		}
	}
	if strings.TrimSpace(in.CandidateStoryID) != "" {
		if _, err := cleanSubbeatField(in.CandidateStoryID, 300); err != nil {
			return fmt.Errorf("candidate_story_id %w", err)
		}
	}
	if len(in.CaptureIDs) == 0 {
		return fmt.Errorf("capture_ids must name at least one verified capture")
	}
	seen := map[string]bool{}
	for i, id := range in.CaptureIDs {
		id = strings.TrimSpace(id)
		if _, err := cleanSubbeatField(id, 200); err != nil {
			return fmt.Errorf("capture_ids[%d] %w", i, err)
		}
		if seen[id] {
			return fmt.Errorf("capture_ids[%d] %q is duplicated", i, id)
		}
		seen[id] = true
	}
	for i, q := range in.Questions {
		if _, err := cleanSubbeatField(q, 2000); err != nil {
			return fmt.Errorf("questions[%d] %w", i, err)
		}
	}
	return nil
}

// NormalizeResearchSubbeatRecommendation trims a recommendation and defaults
// its schema when empty.
func NormalizeResearchSubbeatRecommendation(in ResearchSubbeatRecommendation) ResearchSubbeatRecommendation {
	if strings.TrimSpace(in.SchemaVersion) == "" {
		in.SchemaVersion = ResearchSubbeatRecommendationSchemaV1
	}
	in.SchemaVersion = strings.TrimSpace(in.SchemaVersion)
	in.AssignmentID = strings.TrimSpace(in.AssignmentID)
	in.Subbeat = strings.TrimSpace(in.Subbeat)
	in.Action = ResearchSubbeatAction(strings.TrimSpace(string(in.Action)))
	in.StoryID = strings.TrimSpace(in.StoryID)
	in.Title = strings.TrimSpace(in.Title)
	in.MainPoint = strings.TrimSpace(in.MainPoint)
	in.Reason = strings.TrimSpace(in.Reason)
	in.Summary = strings.TrimSpace(in.Summary)
	if in.ThreeCast != nil {
		tc := NormalizeThreeCast(in.ThreeCast)
		if tc != nil {
			if tc.Scale == "" {
				tc.Scale = ThreeCastScaleResearch
			}
		}
		in.ThreeCast = tc
	}
	return in
}

func ValidateResearchSubbeatRecommendation(in ResearchSubbeatRecommendation) error {
	if strings.TrimSpace(in.SchemaVersion) != ResearchSubbeatRecommendationSchemaV1 {
		return fmt.Errorf("recommendation schema_version must be %q", ResearchSubbeatRecommendationSchemaV1)
	}
	if _, err := cleanSubbeatField(in.AssignmentID, 200); err != nil {
		return fmt.Errorf("recommendation assignment_id %w", err)
	}
	if _, err := cleanSubbeatField(in.Subbeat, 200); err != nil {
		return fmt.Errorf("recommendation subbeat %w", err)
	}
	if strings.TrimSpace(in.Summary) != "" {
		if _, err := cleanSubbeatField(in.Summary, 2000); err != nil {
			return fmt.Errorf("recommendation summary %w", err)
		}
	}
	if in.ThreeCast != nil {
		if err := ValidateThreeCast(in.ThreeCast); err != nil {
			return fmt.Errorf("recommendation %w", err)
		}
	}
	switch ResearchSubbeatAction(strings.TrimSpace(string(in.Action))) {
	case ResearchSubbeatActionNew:
		if _, err := cleanSubbeatField(in.Title, 300); err != nil {
			return fmt.Errorf("new recommendation title %w", err)
		}
		if _, err := cleanSubbeatField(in.MainPoint, 2000); err != nil {
			return fmt.Errorf("new recommendation main_point %w", err)
		}
	case ResearchSubbeatActionExisting:
		if _, err := cleanSubbeatField(in.StoryID, 300); err != nil {
			return fmt.Errorf("existing recommendation story_id %w", err)
		}
	case ResearchSubbeatActionHold:
		if _, err := cleanSubbeatField(in.Reason, 2000); err != nil {
			return fmt.Errorf("hold recommendation reason %w", err)
		}
	default:
		return fmt.Errorf("recommendation action %q must be %q, %q or %q", in.Action,
			ResearchSubbeatActionNew, ResearchSubbeatActionExisting, ResearchSubbeatActionHold)
	}
	return nil
}

// SubbeatResearchReport carries optional proposals on the final sourced packet.
// A bad proposal must never veto an otherwise valid recommendation.
type SubbeatResearchReport struct {
	AttributedClaims []SubbeatAttributedClaim `json:"attributed_claims,omitempty"`
	ClaimSettlements []SubbeatClaimSettlement `json:"claim_settlements,omitempty"`
}
