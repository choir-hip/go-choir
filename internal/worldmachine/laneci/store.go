package laneci

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// CompletedRunRecord summarizes the world-machine records written by
// RecordCompletedRun.
type CompletedRunRecord struct {
	Source                       worldmachine.Source
	Event                        worldmachine.Event
	Outcome                      OutcomeKind
	OutcomeMarker                string
	MechanicalMissingTrailerOnly bool
	Handles                      []string
}

func entityKindForID(id string) worldmachine.EntityKind {
	switch {
	case strings.HasPrefix(id, "desk:"):
		return worldmachine.EntityDesk
	case strings.HasPrefix(id, "corpus:"):
		return worldmachine.EntityCorpus
	default:
		return worldmachine.EntitySoftwareHandle
	}
}

// EnsureEntities registers each canonical entity ID append-once on st.
// Existing entities are treated as an idempotent no-op.
func EnsureEntities(ctx context.Context, st *worldmachine.Store, ids []string, at time.Time) error {
	if st == nil {
		return fmt.Errorf("%w: nil worldmachine store", worldmachine.ErrInvalidInput)
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		err := st.PutEntity(ctx, worldmachine.Entity{
			ID:        id,
			Kind:      entityKindForID(id),
			Label:     id,
			CreatedAt: at,
		})
		if err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) {
			return err
		}
	}
	return nil
}

func resolveRunTime(explicit time.Time, candidates ...string) (time.Time, error) {
	if !explicit.IsZero() {
		return explicit.UTC(), nil
	}
	for _, raw := range candidates {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("%w: run timestamp is required", worldmachine.ErrInvalidInput)
}

func runBodyRef(run WorkflowRun) string {
	if u := strings.TrimSpace(run.HTMLURL); u != "" {
		return u
	}
	return fmt.Sprintf("github://choir-hip/go-choir/actions/runs/%d", run.ID)
}

// RecordQueuedRun writes the pre-result Arrive source for a queued or
// in-progress lane/* CI run onto st. It mentions lane:<branch> plus any
// extraHandles, and intentionally omits ci_fail:/ci_pass:/ci_void: markers so
// no forecast for the run's outcome can falsely match the queued arrival.
func RecordQueuedRun(ctx context.Context, st *worldmachine.Store, run WorkflowRun, extraHandles []string, arrivedAt time.Time) (worldmachine.Source, error) {
	if st == nil {
		return worldmachine.Source{}, fmt.Errorf("%w: nil worldmachine store", worldmachine.ErrInvalidInput)
	}
	if run.ID <= 0 || !IsScoreableLaneBranch(run.HeadBranch) || strings.TrimSpace(run.HeadSHA) == "" {
		return worldmachine.Source{}, fmt.Errorf("%w: valid run_id, lane/* branch, and head_sha are required", worldmachine.ErrInvalidInput)
	}
	at, err := resolveRunTime(arrivedAt, run.CreatedAt, run.RunStartedAt)
	if err != nil {
		return worldmachine.Source{}, err
	}

	mentions := make([]string, 0, 1+len(extraHandles))
	if lid := LaneID(run.HeadBranch); lid != "" {
		mentions = append(mentions, lid)
	}
	for _, h := range extraHandles {
		h = strings.TrimSpace(h)
		if h != "" && !strings.HasPrefix(h, "ci_fail:") && !strings.HasPrefix(h, "ci_pass:") && !strings.HasPrefix(h, "ci_void:") {
			mentions = append(mentions, h)
		}
	}

	if err := EnsureEntities(ctx, st, mentions, at); err != nil {
		return worldmachine.Source{}, err
	}

	attempt := run.RunAttempt
	if attempt <= 0 {
		attempt = 1
	}
	status := strings.TrimSpace(run.Status)
	if status == "" {
		status = "queued"
	}

	src := worldmachine.Source{
		ID:              QueuedSourceID(run.ID),
		ArrivedAt:       at,
		BodyRef:         runBodyRef(run) + "#queued",
		OriginPublisher: OriginGitHubActions,
		SourceDeskID:    SourceDeskID,
		Mentions:        mentions,
		Metadata: map[string]string{
			"run_id":        strconv.FormatInt(run.ID, 10),
			"head_branch":   run.HeadBranch,
			"head_sha":      strings.TrimSpace(run.HeadSHA),
			"phase":         "queued",
			"status":        status,
			"run_attempt":   strconv.Itoa(attempt),
			"display_title": strings.TrimSpace(run.DisplayTitle),
		},
	}
	if err := st.Arrive(ctx, src); err != nil {
		return worldmachine.Source{}, err
	}
	return src, nil
}

// RecordCompletedRun writes the outcome Arrive source (mentioning the canonical
// outcome marker ci_fail:<id>, ci_pass:<id>, or ci_void:<id> plus extracted
// operational handles), opens the BackingSources outcome event, and attaches
// the source to the outcome event (idempotent on replay).
func RecordCompletedRun(ctx context.Context, st *worldmachine.Store, run WorkflowRun, jobs []Job, authorEntityID string, arrivedAt time.Time) (CompletedRunRecord, error) {
	if st == nil {
		return CompletedRunRecord{}, fmt.Errorf("%w: nil worldmachine store", worldmachine.ErrInvalidInput)
	}
	if run.ID <= 0 || !IsScoreableLaneBranch(run.HeadBranch) || strings.TrimSpace(run.HeadSHA) == "" {
		return CompletedRunRecord{}, fmt.Errorf("%w: valid run_id, lane/* branch, and head_sha are required", worldmachine.ErrInvalidInput)
	}
	authorEntityID = strings.TrimSpace(authorEntityID)
	if authorEntityID == "" {
		authorEntityID = DeskChoirSoftwareID
	}
	at, err := resolveRunTime(arrivedAt, run.UpdatedAt, run.CreatedAt)
	if err != nil {
		return CompletedRunRecord{}, err
	}

	outcome := ClassifyConclusion(run.Conclusion)
	marker := OutcomeMarkerID(run.ID, outcome)
	mechOnly := outcome == OutcomeFail && IsMechanicalMissingTrailerOnly(jobs)
	handles := ExtractRunHandles(run, jobs)

	mentions := make([]string, 0, 1+len(handles))
	mentions = append(mentions, marker)
	mentions = append(mentions, handles...)

	entitiesToEnsure := append(append([]string{}, mentions...), authorEntityID)
	if err := EnsureEntities(ctx, st, entitiesToEnsure, at); err != nil {
		return CompletedRunRecord{}, err
	}

	attempt := run.RunAttempt
	if attempt <= 0 {
		attempt = 1
	}

	src := worldmachine.Source{
		ID:              OutcomeSourceID(run.ID),
		ArrivedAt:       at,
		BodyRef:         runBodyRef(run) + "#outcome",
		OriginPublisher: OriginGitHubActions,
		SourceDeskID:    SourceDeskID,
		Mentions:        mentions,
		Metadata: map[string]string{
			"run_id":                          strconv.FormatInt(run.ID, 10),
			"head_branch":                     run.HeadBranch,
			"head_sha":                        strings.TrimSpace(run.HeadSHA),
			"phase":                           "completed",
			"conclusion":                      strings.ToLower(strings.TrimSpace(run.Conclusion)),
			"outcome":                         string(outcome),
			"outcome_marker":                  marker,
			"mechanical_missing_trailer_only": strconv.FormatBool(mechOnly),
			"run_attempt":                     strconv.Itoa(attempt),
			"display_title":                   strings.TrimSpace(run.DisplayTitle),
		},
	}
	if err := st.Arrive(ctx, src); err != nil {
		return CompletedRunRecord{}, err
	}

	ev := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               OutcomeEventID(run.ID),
			AuthorEntityID:   authorEntityID,
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TensePast,
			BackingKind:      worldmachine.BackingSources,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        at,
			JoinedEntities:   mentions,
			TopicTags:        []string{"lane-ci", LaneID(run.HeadBranch)},
		},
	}
	if err := st.OpenOutcomeEvent(ctx, ev); err != nil {
		return CompletedRunRecord{}, err
	}

	if err := st.Attach(ctx, src.ID, ev.Envelope.ID, authorEntityID, at); err != nil {
		if !errors.Is(err, worldmachine.ErrAlreadyAttached) {
			return CompletedRunRecord{}, err
		}
		// Verify idempotent attachment to the exact same outcome event.
		snap, release, snapErr := st.AcquireSharedSnapshot(ctx)
		if snapErr != nil {
			return CompletedRunRecord{}, snapErr
		}
		b, ok := snap.Backings[src.ID]
		release()
		if !ok || b.EventID != ev.Envelope.ID {
			return CompletedRunRecord{}, err
		}
	}

	return CompletedRunRecord{
		Source:                       src,
		Event:                        ev,
		Outcome:                      outcome,
		OutcomeMarker:                marker,
		MechanicalMissingTrailerOnly: mechOnly,
		Handles:                      handles,
	}, nil
}

// NewRunFailureForecast constructs a Law-L4-safe forecast Event predicting
// P(run fails) = prob. JoinedEntities holds ONLY ci_fail:<run_id> so a passing
// or voided outcome on the same lane:<branch> can never falsely satisfy the
// failure forecast via shared-entity intersection; lane:<branch> is placed in
// TopicTags for Neighborhood retrieval.
func NewRunFailureForecast(
	forecastID, authorEntityID string,
	runID int64,
	branch string,
	prob float64,
	createdAt, horizon time.Time,
	grace time.Duration,
	summary string,
) worldmachine.Event {
	tags := []string{"lane-ci"}
	if lid := LaneID(branch); lid != "" {
		tags = append(tags, lid)
	}
	return worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               strings.TrimSpace(forecastID),
			AuthorEntityID:   strings.TrimSpace(authorEntityID),
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        createdAt.UTC(),
			Horizon:          horizon.UTC(),
			GraceBuffer:      grace,
			JoinedEntities:   []string{CIFailID(runID)},
			TopicTags:        tags,
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: prob,
				Horizon:     horizon.UTC(),
				GraceBuffer: grace,
				TargetKind:  "lane_ci_failure",
				Summary:     strings.TrimSpace(summary),
			},
		},
	}
}

// IsRunVoided reports whether snap contains a ci_void:<run_id> outcome source
// for runID, indicating a cancelled/skipped run that must be excluded from
// binary pass/fail Brier scoring.
func IsRunVoided(snap *worldmachine.Snapshot, runID int64) bool {
	if snap == nil || runID <= 0 {
		return false
	}
	src, ok := snap.Sources[OutcomeSourceID(runID)]
	if !ok {
		return false
	}
	if src.Metadata["outcome"] == string(OutcomeVoid) {
		return true
	}
	marker := CIVoidID(runID)
	for _, m := range src.Mentions {
		if m == marker {
			return true
		}
	}
	return false
}

// IsRunMechanicalMissingTrailer reports whether snap records runID's outcome
// source as a mechanical pre-review missing-trailer check-guest-security-epoch
// refusal only (excluded from claim 20261216T0746Z Brier scoring).
func IsRunMechanicalMissingTrailer(snap *worldmachine.Snapshot, runID int64) bool {
	if snap == nil || runID <= 0 {
		return false
	}
	src, ok := snap.Sources[OutcomeSourceID(runID)]
	if !ok {
		return false
	}
	return src.Metadata["mechanical_missing_trailer_only"] == "true"
}
