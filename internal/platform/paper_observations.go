package platform

// Fixed-clock Paper publication availability, material-update timing, and
// backlog/queue-age observations (K27 N0 GAP-N0-6).
//
// Authority boundaries:
//   - Canonical publications and versions stay in corpusd Store B (og_objects:
//     choir.publication, choir.publication_version, choir.artifact_manifest).
//     This package adds no parallel canonical store.
//   - Front ranking uses internal/frontrank.RankScored unchanged over the
//     as-of score overlay snapshot, with zero UI or ranking modifications.
//   - Guest backlog and queue-age observations read the existing
//     GET /api/runtime/obligations endpoint on the Paper computer via vmctl's
//     non-waking LookupComputerByIDContext ONLY when state == "active" and
//     computer_url != "". Stopped/hibernated computers are never woken and
//     zero model calls are made (note: vmctl lookup still performs its
//     standard active-VM readiness/credential reconciliation).
//   - Missing observations, quiet intervals, and original revision identities
//     are preserved explicitly; values are never fabricated as 0.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/frontrank"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

const (
	PaperObservationSchema       = "choir.paper-observation.v1"
	PaperObservationWindowSchema = "choir.paper-observation-window.v1"

	PaperObservationKindEditionCutoff = "edition_cutoff"
	PaperObservationKindBacklogSample = "backlog_sample"

	DefaultPaperEditionInterval = time.Hour
	DefaultPaperBacklogInterval = 5 * time.Minute

	PaperObservationsDirName = "paper-observations"

	PaperBacklogObserved = "observed"
	PaperBacklogPartial  = "partial"
	PaperBacklogMissing  = "missing"

	PaperEditionObserved    = "observed"
	PaperEditionUnavailable = "unavailable"

	PaperEditionClockNoteExactSlot  = "exact_slot_snapshot"
	PaperEditionClockNoteLiveSample = "live_snapshot_at_sample_clock"

	PaperScoreOverlayPresent        = "present"
	PaperScoreOverlayMissing        = "missing"
	PaperScoreOverlayUnconfigured   = "unconfigured"
	PaperScoreOverlayStale          = "stale"
	PaperScoreOverlayUnreadable     = "unreadable"
	PaperScoreOverlayFutureExcluded = "future_excluded"

	PaperAvailabilityFirstPublish   = "first_publish"
	PaperAvailabilityMaterialUpdate = "material_update"
	PaperAvailabilityMinorUpdate    = "minor_update"

	// paperObsGuestObligationsScanCap mirrors obligationsScanCap in
	// internal/agentcore/obligations_surface.go (1000). When guest runs or
	// open_work_items reach this bound, counts/ages may be truncated and
	// exactness is withheld.
	paperObsGuestObligationsScanCap = 1000

	paperObsDefaultScanCap       = 2500
	paperObsDefaultEventsScanCap = 50000
	paperObsLiveWindow           = 60 * time.Second
	paperObsGuestHTTPTimeout     = 5 * time.Second
	paperObsMaxGuestBody         = 2 << 20
)

// ErrPaperObservationFutureClock is returned when a caller requests an
// observation at a slot_clock strictly after the service's current UTC clock.
var ErrPaperObservationFutureClock = errors.New("paper observations: slot_clock must not be in the future")

// PaperObservationScope pins which Paper computer and Autopaper owner
// allowlist produced an observation.
type PaperObservationScope struct {
	ComputerID     string `json:"computer_id,omitempty"`
	OwnerSetSHA256 string `json:"owner_set_sha256,omitempty"`
}

// PaperObservationRecord is one append-only, fixed-clock observation persisted
// in the per-UTC-day JSONL ledger. SlotClock is the planned fixed UTC cutoff;
// SampleClock is the honest actual UTC timestamp when the consistent snapshot
// or guest obligations sample was taken; RecordedAt is when it was finalized.
type PaperObservationRecord struct {
	Schema        string                   `json:"schema"`
	Kind          string                   `json:"kind"`
	ObservationID string                   `json:"observation_id"`
	SlotClock     string                   `json:"slot_clock"`
	SampleClock   string                   `json:"sample_clock,omitempty"`
	RecordedAt    string                   `json:"recorded_at"`
	SlotDriftMS   int64                    `json:"slot_drift_ms"`
	WindowStart   string                   `json:"window_start,omitempty"`
	EditionID     string                   `json:"edition_id,omitempty"`
	Scope         PaperObservationScope    `json:"scope"`
	Edition       *PaperEditionObservation `json:"edition,omitempty"`
	Backlog       *PaperBacklogObservation `json:"backlog,omitempty"`
	ContentSHA256 string                   `json:"content_sha256"`
}

// PaperEditionObservation is a consistent single-transaction snapshot of
// canonical Autopaper publication availability, front placement, original
// revision identities, and material-update timings at SampleClock. When Status
// is "unavailable", no incomplete or reconstructed unversioned edition is
// returned. ExactAsOfSlot is true ONLY when SampleClock == SlotClock.
type PaperEditionObservation struct {
	Status                    string                   `json:"status"`
	UnavailableReason         string                   `json:"unavailable_reason,omitempty"`
	SampleClock               string                   `json:"sample_clock,omitempty"`
	ExactAsOfSlot             bool                     `json:"exact_as_of_slot"`
	ClockNote                 string                   `json:"clock_note,omitempty"`
	CanonicalLimit            int                      `json:"canonical_limit"`
	CanonicalStoryCount       int                      `json:"canonical_story_count"`
	CanonicalDigest           string                   `json:"canonical_digest,omitempty"`
	RankRule                  string                   `json:"rank_rule,omitempty"`
	ScoreOverlayStatus        string                   `json:"score_overlay_status,omitempty"`
	ScoreOverlayAt            string                   `json:"score_overlay_at,omitempty"`
	QuietInterval             bool                     `json:"quiet_interval"`
	EditionUnchanged          *bool                    `json:"edition_unchanged,omitempty"`
	NewPublicationsInInterval int                      `json:"new_publications_in_interval"`
	MaterialUpdatesInInterval int                      `json:"material_updates_in_interval"`
	MinorUpdatesInInterval    int                      `json:"minor_updates_in_interval"`
	Stories                   []PaperStoryObservation  `json:"stories"`
	AvailabilityEvents        []PaperAvailabilityEvent `json:"availability_events"`
}

// PaperStoryObservation preserves one story's canonical rank, ranking inputs,
// original revision identities, and first/latest/material-update timings as of
// SlotClock with zero future leakage.
type PaperStoryObservation struct {
	Rank                      int      `json:"rank"`
	PublicationID             string   `json:"publication_id"`
	PublicationCanonicalID    string   `json:"publication_canonical_id"`
	SourceDocID               string   `json:"source_doc_id"`
	PublicationVersionID      string   `json:"publication_version_id"`
	LatestRevision            int      `json:"latest_revision"`
	SourceRevisionID          string   `json:"source_revision_id"`
	SourceRevisionHash        string   `json:"source_revision_hash,omitempty"`
	RevisionHash              string   `json:"revision_hash,omitempty"`
	ManifestHash              string   `json:"manifest_hash"`
	PreviousManifestHash      string   `json:"previous_manifest_hash,omitempty"`
	SupersedesVersionID       string   `json:"supersedes_version_id,omitempty"`
	PublishedByComputerID     string   `json:"published_by_computer_id,omitempty"`
	RouteBare                 string   `json:"route_bare"`
	RoutePermalink            string   `json:"route_permalink"`
	Title                     string   `json:"title"`
	FirstPublishedAt          string   `json:"first_published_at"`
	FirstPublicationVersionID string   `json:"first_publication_version_id"`
	FirstRevision             int      `json:"first_revision"`
	LatestPublishedAt         string   `json:"latest_published_at"`
	FrontUpdatedAt            string   `json:"front_updated_at"`
	LastMaterialUpdatedAt     string   `json:"last_material_updated_at"`
	LastMaterialVersionID     string   `json:"last_material_version_id"`
	LastMaterialRevision      int      `json:"last_material_revision"`
	LatestIsMinorUpdate       bool     `json:"latest_is_minor_update"`
	VersionCount              int      `json:"version_count"`
	MaterialVersionCount      int      `json:"material_version_count"`
	MinorVersionCount         int      `json:"minor_version_count"`
	FrontScore                *float64 `json:"front_score,omitempty"`
	Demoted                   bool     `json:"demoted,omitempty"`
	Prominence                *float64 `json:"prominence,omitempty"`
	Promo                     bool     `json:"promo,omitempty"`
	Section                   string   `json:"section,omitempty"`
	Sections                  []string `json:"sections,omitempty"`
	SectionFallback           bool     `json:"section_fallback,omitempty"`
	SourceCount               *int     `json:"source_count,omitempty"`
	Words                     *int     `json:"words,omitempty"`
	ScoreFutureExcluded       bool     `json:"score_future_excluded,omitempty"`
}

// PaperAvailabilityEvent records one immutable publication version becoming
// available in (window_start, slot_clock], distinguishing first_publish,
// material_update, and minor_update with inter-version timing deltas.
type PaperAvailabilityEvent struct {
	PublicationID           string `json:"publication_id"`
	PublicationVersionID    string `json:"publication_version_id"`
	Revision                int    `json:"revision"`
	SourceDocID             string `json:"source_doc_id"`
	SourceRevisionID        string `json:"source_revision_id"`
	ManifestHash            string `json:"manifest_hash"`
	SupersedesVersionID     string `json:"supersedes_version_id,omitempty"`
	PublishedAt             string `json:"published_at"`
	Kind                    string `json:"kind"`
	MinorUpdate             bool   `json:"minor_update"`
	PublicationState        string `json:"publication_state,omitempty"`
	SincePreviousVersionMS  *int64 `json:"since_previous_version_ms,omitempty"`
	SincePreviousMaterialMS *int64 `json:"since_previous_material_ms,omitempty"`
	SinceFirstPublishMS     *int64 `json:"since_first_publish_ms,omitempty"`
}

// PaperBacklogObservation records queue depth and queue-age timings from the
// Paper computer's read-only obligations surface without fabricating missing
// values.
type PaperBacklogObservation struct {
	Status                 string   `json:"status"`
	MissingReason          string   `json:"missing_reason,omitempty"`
	ComputerID             string   `json:"computer_id,omitempty"`
	ComputerState          string   `json:"computer_state,omitempty"`
	ObservedAt             string   `json:"observed_at"`
	GuestGeneratedAt       string   `json:"guest_generated_at,omitempty"`
	QueueDepth             *int     `json:"queue_depth,omitempty"`
	QueueWaitMS            *int64   `json:"queue_wait_ms,omitempty"`
	QueueWaitExact         bool     `json:"queue_wait_exact"`
	ActorDue               *int     `json:"actor_due,omitempty"`
	ActorDeferred          *int     `json:"actor_deferred,omitempty"`
	ActorInFlight          *int     `json:"actor_in_flight,omitempty"`
	ActorMaxInFlightAgeMS  *int64   `json:"actor_max_in_flight_age_ms,omitempty"`
	ActorOldestDueWaitMS   *int64   `json:"actor_oldest_due_wait_ms,omitempty"`
	ActorSamplesTruncated  bool     `json:"actor_samples_truncated,omitempty"`
	ActorTruncated         bool     `json:"actor_truncated,omitempty"`
	WakesUnprojected       *int     `json:"wakes_unprojected,omitempty"`
	WakesRetrying          *int     `json:"wakes_retrying,omitempty"`
	WakesExhausted         *int     `json:"wakes_exhausted,omitempty"`
	WakesOldestAgeMS       *int64   `json:"wakes_oldest_age_ms,omitempty"`
	RunsPending            *int     `json:"runs_pending,omitempty"`
	RunsRunning            *int     `json:"runs_running,omitempty"`
	RunsPassivated         *int     `json:"runs_passivated,omitempty"`
	RunsOldestPendingAgeMS *int64   `json:"runs_oldest_pending_age_ms,omitempty"`
	RunsTruncated          bool     `json:"runs_truncated,omitempty"`
	OpenWorkItems          *int     `json:"open_work_items,omitempty"`
	OpenWorkOldestAgeMS    *int64   `json:"open_work_oldest_age_ms,omitempty"`
	OpenWorkItemsTruncated bool     `json:"open_work_items_truncated,omitempty"`
	ProviderWaitCount      *int     `json:"provider_wait_count,omitempty"`
	RestartKind            string   `json:"restart_kind,omitempty"`
	GuestErrors            []string `json:"guest_errors,omitempty"`
}

// PaperGuestObligations is the decoded host view of GET /api/runtime/obligations.
type PaperGuestObligations struct {
	ComputerID       string
	ComputerState    string
	MissingReason    string
	GeneratedAt      time.Time
	RestartKind      string
	WakesMissing     bool
	Wakes            PaperGuestWakeObligations
	RunsMissing      bool
	Runs             map[string]int
	OldestRun        map[string]time.Time
	WorkItemsMissing bool
	OpenWorkItems    int
	OldestWorkItem   time.Time
	Actors           *PaperGuestActorObligations
	ProviderWaitCnt  int
	Errors           []string
}

type PaperGuestWakeObligations struct {
	Unprojected       int
	Retrying          int
	Exhausted         int
	OldestUnprojected time.Time
}

type PaperGuestActorObligations struct {
	Due           int
	Deferred      int
	OldestCreated time.Time
	Samples       []PaperGuestActorSample
	Truncated     bool
	InFlight      []PaperGuestInFlight
}

type PaperGuestActorSample struct {
	UpdateID   string
	ToAgentID  string
	Kind       string
	CreatedAt  time.Time
	NotBefore  time.Time
	DeferCount int
	Attempts   int
}

type PaperGuestInFlight struct {
	AgentID    string
	StartedAt  time.Time
	AgeSeconds int
}

// PaperObligationsReader reads the Paper computer's obligations read-only
// without waking a stopped or hibernated computer.
type PaperObligationsReader func(ctx context.Context) (PaperGuestObligations, error)

type paperObservationState struct {
	mu          sync.Mutex
	computerID  string
	obligations PaperObligationsReader
	fileMu      sync.RWMutex
}

// SetPaperObligationsReader installs the read-only Paper obligations reader
// and binds the observed computer ID for fixed-clock observations.
func (s *Service) SetPaperObligationsReader(computerID string, fn PaperObligationsReader) {
	if s == nil {
		return
	}
	s.paperObs.mu.Lock()
	defer s.paperObs.mu.Unlock()
	s.paperObs.computerID = strings.TrimSpace(computerID)
	s.paperObs.obligations = fn
}

func (s *Service) paperObsNow() time.Time {
	if s != nil && s.paperObsClock != nil {
		return s.paperObsClock().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) paperObsScope() PaperObservationScope {
	scope := PaperObservationScope{}
	if s == nil {
		return scope
	}
	s.paperObs.mu.Lock()
	scope.ComputerID = s.paperObs.computerID
	s.paperObs.mu.Unlock()

	// Bind the configured set without retaining a separate owner directory
	// in daily artifacts. The digest is for equality, not anonymization.
	raw, _ := json.Marshal(s.paperAutopaperOwnersSorted())
	sum := sha256.Sum256(raw)
	scope.OwnerSetSHA256 = hex.EncodeToString(sum[:])
	return scope
}

func (s *Service) readPaperBacklogSample(ctx context.Context, slotClock time.Time) (*PaperBacklogObservation, time.Time, error) {
	s.paperObs.mu.Lock()
	computerID := s.paperObs.computerID
	reader := s.paperObs.obligations
	s.paperObs.mu.Unlock()

	before := s.paperObsNow()
	if !slotClock.IsZero() && slotClock.UTC().After(before) {
		return nil, time.Time{}, fmt.Errorf("%w: slot_clock %s > now %s", ErrPaperObservationFutureClock, slotClock.UTC().Format(time.RFC3339Nano), before.Format(time.RFC3339Nano))
	}
	if reader == nil {
		return &PaperBacklogObservation{
			Status:        PaperBacklogMissing,
			MissingReason: "obligations_reader_unconfigured",
			ComputerID:    computerID,
			ObservedAt:    before.Format(time.RFC3339Nano),
		}, before, nil
	}
	got, err := reader(ctx)
	sampleClock := s.paperObsNow()
	if err != nil {
		return &PaperBacklogObservation{
			Status:        PaperBacklogMissing,
			MissingReason: "obligations_fetch_failed: " + err.Error(),
			ComputerID:    computerID,
			ObservedAt:    sampleClock.Format(time.RFC3339Nano),
		}, sampleClock, nil
	}
	return derivePaperBacklogObservation(sampleClock, computerID, got), sampleClock, nil
}

func derivePaperBacklogObservation(observedAt time.Time, defaultComputerID string, got PaperGuestObligations) *PaperBacklogObservation {
	observedAt = observedAt.UTC()
	computerID := firstNonEmpty(strings.TrimSpace(got.ComputerID), strings.TrimSpace(defaultComputerID))
	obs := &PaperBacklogObservation{
		ComputerID:    computerID,
		ComputerState: strings.TrimSpace(got.ComputerState),
		ObservedAt:    observedAt.Format(time.RFC3339Nano),
		RestartKind:   strings.TrimSpace(got.RestartKind),
	}
	if strings.TrimSpace(got.MissingReason) != "" {
		obs.Status = PaperBacklogMissing
		obs.MissingReason = strings.TrimSpace(got.MissingReason)
		return obs
	}
	if obs.ComputerState != "" && obs.ComputerState != "active" {
		obs.Status = PaperBacklogMissing
		obs.MissingReason = "computer_not_active:" + obs.ComputerState
		return obs
	}

	refTime := observedAt
	if !got.GeneratedAt.IsZero() {
		refTime = got.GeneratedAt.UTC()
		obs.GuestGeneratedAt = refTime.Format(time.RFC3339Nano)
	}

	var (
		wakesErr          bool
		exhaustedWakesErr bool
		runsErr           bool
		workItemsErr      bool
		actorsErr         bool
		selfdevErr        bool
		unknownGuestErr   bool
	)
	if len(got.Errors) > 0 {
		obs.GuestErrors = append([]string(nil), got.Errors...)
		for _, e := range got.Errors {
			trimmed := strings.TrimSpace(e)
			switch {
			case strings.HasPrefix(trimmed, "wakes:"):
				wakesErr = true
			case strings.HasPrefix(trimmed, "exhausted wakes:"):
				exhaustedWakesErr = true
			case strings.HasPrefix(trimmed, "runs:"):
				runsErr = true
			case strings.HasPrefix(trimmed, "work items:"):
				workItemsErr = true
			case strings.HasPrefix(trimmed, "actors:"):
				actorsErr = true
			case strings.HasPrefix(trimmed, "selfdev:"):
				selfdevErr = true
			default:
				unknownGuestErr = true
			}
		}
	}

	var partialReasons []string
	var maxWaitMS int64
	hasWait := false
	waitExact := true

	// Wakes subsection: never fabricate 0 when missing or errored.
	wakesKnown := !got.WakesMissing && !wakesErr
	wakesUnproj := 0
	wakesWaitKnown := false
	if wakesKnown {
		wakesUnproj = got.Wakes.Unprojected
		wakesRetry := got.Wakes.Retrying
		obs.WakesUnprojected = &wakesUnproj
		obs.WakesRetrying = &wakesRetry
		if wakesUnproj == 0 {
			z := int64(0)
			obs.WakesOldestAgeMS = &z
			wakesWaitKnown = true
			hasWait = true
		} else if !got.Wakes.OldestUnprojected.IsZero() {
			w := clampNonNegMS(refTime.Sub(got.Wakes.OldestUnprojected.UTC()))
			obs.WakesOldestAgeMS = &w
			wakesWaitKnown = true
			if !hasWait || w > maxWaitMS {
				maxWaitMS = w
				hasWait = true
			}
		} else {
			waitExact = false
			partialReasons = append(partialReasons, "wakes_oldest_timestamp_missing")
		}
	} else {
		waitExact = false
		if wakesErr {
			partialReasons = append(partialReasons, "wakes_query_failed")
		} else {
			partialReasons = append(partialReasons, "wakes_section_missing")
		}
	}
	if !got.WakesMissing && !exhaustedWakesErr {
		wakesExh := got.Wakes.Exhausted
		obs.WakesExhausted = &wakesExh
	} else if exhaustedWakesErr {
		partialReasons = append(partialReasons, "exhausted_wakes_query_failed")
	}

	// Runs subsection: never fabricate 0 when missing, errored, or capped at
	// the guest's obligationsScanCap (1000).
	runsKnown := !got.RunsMissing && !runsErr && got.Runs != nil
	runsDepthKnown := false
	runsPending := 0
	runsWaitKnown := false
	if runsKnown {
		totalRuns := 0
		for _, count := range got.Runs {
			if count > 0 {
				totalRuns += count
			}
		}
		if totalRuns >= paperObsGuestObligationsScanCap {
			obs.RunsTruncated = true
			waitExact = false
			partialReasons = append(partialReasons, "runs_scan_cap_reached")
		} else {
			runsDepthKnown = true
			runsPending = got.Runs["pending"]
			runsRunning := got.Runs["running"]
			runsPassivated := got.Runs["passivated"]
			obs.RunsPending = &runsPending
			obs.RunsRunning = &runsRunning
			obs.RunsPassivated = &runsPassivated
			if runsPending == 0 {
				z := int64(0)
				obs.RunsOldestPendingAgeMS = &z
				runsWaitKnown = true
				hasWait = true
			} else if oldest, ok := got.OldestRun["pending"]; ok && !oldest.IsZero() {
				w := clampNonNegMS(refTime.Sub(oldest.UTC()))
				obs.RunsOldestPendingAgeMS = &w
				runsWaitKnown = true
				if !hasWait || w > maxWaitMS {
					maxWaitMS = w
					hasWait = true
				}
			} else {
				waitExact = false
				partialReasons = append(partialReasons, "runs_oldest_pending_missing")
			}
		}
	} else {
		waitExact = false
		if runsErr {
			partialReasons = append(partialReasons, "runs_query_failed")
		} else {
			partialReasons = append(partialReasons, "runs_section_missing")
		}
	}

	// Open work items subsection: never fabricate 0 when missing, errored, or
	// capped at the guest's obligationsScanCap (1000).
	if !got.WorkItemsMissing && !workItemsErr {
		if got.OpenWorkItems >= paperObsGuestObligationsScanCap {
			obs.OpenWorkItemsTruncated = true
			waitExact = false
			partialReasons = append(partialReasons, "open_work_items_scan_cap_reached")
		} else {
			openWork := got.OpenWorkItems
			obs.OpenWorkItems = &openWork
			if openWork == 0 {
				z := int64(0)
				obs.OpenWorkOldestAgeMS = &z
			} else if !got.OldestWorkItem.IsZero() {
				w := clampNonNegMS(refTime.Sub(got.OldestWorkItem.UTC()))
				obs.OpenWorkOldestAgeMS = &w
			} else {
				waitExact = false
				partialReasons = append(partialReasons, "open_work_oldest_timestamp_missing")
			}
		}
	} else if workItemsErr {
		waitExact = false
		partialReasons = append(partialReasons, "work_items_query_failed")
	} else {
		waitExact = false
		partialReasons = append(partialReasons, "work_items_section_missing")
	}

	if !got.WakesMissing || !got.RunsMissing || !got.WorkItemsMissing || got.Actors != nil {
		if !unknownGuestErr {
			provWaits := got.ProviderWaitCnt
			obs.ProviderWaitCount = &provWaits
		}
	}

	// Actors subsection: never fabricate 0 or publish lower bounds as exact
	// counts/ages when missing, errored, sample-truncated, or truncated at the
	// guest's LIMIT 1000 scan (whether due == 0 OR due > 0).
	actorsKnown := got.Actors != nil && !actorsErr
	actorsDepthKnown := false
	actorDue := 0
	actorWaitKnown := false
	if !actorsKnown {
		waitExact = false
		if actorsErr {
			partialReasons = append(partialReasons, "actors_query_failed")
		} else {
			partialReasons = append(partialReasons, "actors_section_missing")
		}
	} else {
		a := got.Actors
		// InFlight comes from the live in-memory map, not the 1,000-row SQL cap.
		inFlightCount := len(a.InFlight)
		obs.ActorInFlight = &inFlightCount
		obs.ActorTruncated = a.Truncated

		if inFlightCount > 0 {
			var maxInFlight int64
			hasInFlightAge := false
			for _, inf := range a.InFlight {
				if !inf.StartedAt.IsZero() {
					age := clampNonNegMS(refTime.Sub(inf.StartedAt.UTC()))
					if !hasInFlightAge || age > maxInFlight {
						maxInFlight = age
						hasInFlightAge = true
					}
				} else if inf.AgeSeconds > 0 {
					age := int64(inf.AgeSeconds) * 1000
					if !hasInFlightAge || age > maxInFlight {
						maxInFlight = age
						hasInFlightAge = true
					}
				}
			}
			if hasInFlightAge {
				obs.ActorMaxInFlightAgeMS = &maxInFlight
			} else {
				waitExact = false
				partialReasons = append(partialReasons, "actor_in_flight_age_missing")
			}
		}

		if a.Truncated {
			// Null ALL truncated actor counts and due waits (even when due > 0):
			// a.Due and a.Deferred are lower bounds from the first 1,000 rows,
			// and samples cannot guarantee the oldest effective due time.
			obs.ActorSamplesTruncated = true
			waitExact = false
			partialReasons = append(partialReasons, "actors_unprocessed_truncated")
		} else {
			actorsDepthKnown = true
			actorDue = a.Due
			actorDef := a.Deferred
			obs.ActorDue = &actorDue
			obs.ActorDeferred = &actorDef

			if a.Due == 0 {
				z := int64(0)
				obs.ActorOldestDueWaitMS = &z
				actorWaitKnown = true
				hasWait = true
			} else {
				foundDue := false
				sawDueSampleMissingTime := false
				var oldestDueMS int64
				for _, sm := range a.Samples {
					if !sm.NotBefore.IsZero() && sm.NotBefore.UTC().After(refTime) {
						continue
					}
					dueAt := sm.CreatedAt.UTC()
					if !sm.NotBefore.IsZero() && sm.NotBefore.UTC().After(dueAt) {
						dueAt = sm.NotBefore.UTC()
					}
					if dueAt.IsZero() {
						sawDueSampleMissingTime = true
						continue
					}
					w := clampNonNegMS(refTime.Sub(dueAt))
					if !foundDue || w > oldestDueMS {
						oldestDueMS = w
						foundDue = true
					}
				}
				totalUnprocessed := a.Due + a.Deferred
				samplesComplete := totalUnprocessed <= len(a.Samples)
				if !samplesComplete {
					obs.ActorSamplesTruncated = true
					waitExact = false
				}
				switch {
				case !foundDue:
					obs.ActorSamplesTruncated = obs.ActorSamplesTruncated || len(a.Samples) < totalUnprocessed
					waitExact = false
					switch {
					case len(a.Samples) == 0:
						partialReasons = append(partialReasons, "actor_due_samples_empty")
					case sawDueSampleMissingTime:
						partialReasons = append(partialReasons, "actor_due_sample_timestamp_missing")
					default:
						partialReasons = append(partialReasons, "actor_due_wait_masked_by_deferred_samples")
					}
				case !samplesComplete:
					// Samples are ordered by created_at (max 20), not effective
					// due time max(created_at, not_before): an omitted row #21+
					// can have an older due wait than any of the first 20.
					partialReasons = append(partialReasons, "actor_samples_truncated")
				case sawDueSampleMissingTime:
					waitExact = false
					partialReasons = append(partialReasons, "actor_due_sample_timestamp_missing")
				default:
					obs.ActorOldestDueWaitMS = &oldestDueMS
					actorWaitKnown = true
					if !hasWait || oldestDueMS > maxWaitMS {
						maxWaitMS = oldestDueMS
						hasWait = true
					}
				}
			}
		}
	}

	if selfdevErr {
		partialReasons = append(partialReasons, "selfdev_query_failed")
	}
	if unknownGuestErr {
		waitExact = false
		partialReasons = append(partialReasons, "guest_obligations_errors")
	}

	allDepthKnown := actorsDepthKnown && wakesKnown && runsDepthKnown && !unknownGuestErr
	if allDepthKnown {
		depth := actorDue + wakesUnproj + runsPending
		obs.QueueDepth = &depth
	}
	allWaitKnown := allDepthKnown && actorWaitKnown && wakesWaitKnown && runsWaitKnown && hasWait
	if allWaitKnown {
		w := maxWaitMS
		obs.QueueWaitMS = &w
	}
	obs.QueueWaitExact = allWaitKnown && waitExact

	anyComponentObserved := obs.ActorDue != nil || obs.ActorInFlight != nil || obs.WakesUnprojected != nil || obs.RunsPending != nil || obs.OpenWorkItems != nil || obs.ActorTruncated || obs.RunsTruncated || obs.OpenWorkItemsTruncated
	switch {
	case !anyComponentObserved:
		obs.Status = PaperBacklogMissing
		obs.MissingReason = strings.Join(partialReasons, "; ")
	case len(partialReasons) > 0:
		obs.Status = PaperBacklogPartial
		obs.MissingReason = strings.Join(partialReasons, "; ")
	default:
		obs.Status = PaperBacklogObserved
	}
	return obs
}

// NewHostPaperObligationsReader constructs a non-waking host obligations reader
// backed by vmctl's LookupComputerByIDContext and the Paper guest's
// GET /api/runtime/obligations endpoint. It never calls vmctl.Resolve, never
// starts or wakes a stopped/hibernated computer, and triggers zero model calls
// (note: vmctl lookup still performs its standard active-VM readiness and
// gateway-credential reconciliation).
func NewHostPaperObligationsReader(vmClient *vmctl.Client, computerID string) PaperObligationsReader {
	computerID = strings.TrimSpace(computerID)
	httpClient := &http.Client{Timeout: paperObsGuestHTTPTimeout}
	return func(ctx context.Context) (PaperGuestObligations, error) {
		if vmClient == nil {
			return PaperGuestObligations{
				ComputerID:    computerID,
				MissingReason: "vmctl_unconfigured",
			}, nil
		}
		if computerID == "" {
			return PaperGuestObligations{
				MissingReason: "paper_computer_id_unconfigured",
			}, nil
		}
		own, err := vmClient.LookupComputerByIDContext(ctx, computerID)
		if err != nil {
			return PaperGuestObligations{ComputerID: computerID}, fmt.Errorf("vmctl lookup: %w", err)
		}
		if own == nil {
			return PaperGuestObligations{
				ComputerID:    computerID,
				MissingReason: "computer_not_found",
			}, nil
		}
		state := strings.TrimSpace(own.State)
		if state != "active" {
			return PaperGuestObligations{
				ComputerID:    computerID,
				ComputerState: state,
				MissingReason: "computer_not_active:" + state,
			}, nil
		}
		guestURL := strings.TrimRight(strings.TrimSpace(own.ComputerURL), "/")
		if guestURL == "" {
			return PaperGuestObligations{
				ComputerID:    computerID,
				ComputerState: state,
				MissingReason: "computer_url_empty",
			}, nil
		}
		ownerID := strings.TrimSpace(own.UserID)
		if ownerID == "" {
			return PaperGuestObligations{
				ComputerID:    computerID,
				ComputerState: state,
				MissingReason: "computer_owner_empty",
			}, nil
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, guestURL+"/api/runtime/obligations", nil)
		if err != nil {
			return PaperGuestObligations{ComputerID: computerID, ComputerState: state}, err
		}
		req.Header.Set("X-Authenticated-User", ownerID)
		req.Header.Set("X-Authenticated-Computer", computerID)
		resp, err := httpClient.Do(req)
		if err != nil {
			return PaperGuestObligations{ComputerID: computerID, ComputerState: state}, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return PaperGuestObligations{ComputerID: computerID, ComputerState: state}, fmt.Errorf("guest obligations HTTP %d", resp.StatusCode)
		}
		var wire struct {
			ComputerID  string    `json:"computer_id"`
			GeneratedAt time.Time `json:"generated_at"`
			Restart     struct {
				Kind string `json:"kind"`
			} `json:"restart"`
			Wakes *struct {
				Unprojected       int    `json:"unprojected"`
				Retrying          int    `json:"retrying"`
				Exhausted         int    `json:"exhausted"`
				OldestUnprojected string `json:"oldest_unprojected_at"`
			} `json:"wakes"`
			Runs      map[string]int    `json:"runs"`
			OldestRun map[string]string `json:"oldest_run_at"`
			WorkItems *struct {
				Count  int    `json:"count"`
				Oldest string `json:"oldest_at"`
			} `json:"open_work_items"`
			Actors *struct {
				Due           int    `json:"due"`
				Deferred      int    `json:"deferred"`
				OldestCreated string `json:"oldest_unprocessed_at"`
				Truncated     bool   `json:"truncated"`
				Samples       []struct {
					UpdateID   string `json:"update_id"`
					ToAgentID  string `json:"to_agent_id"`
					Kind       string `json:"kind"`
					CreatedAt  string `json:"created_at"`
					NotBefore  string `json:"not_before"`
					DeferCount int    `json:"defer_count"`
					Attempts   int    `json:"attempts"`
				} `json:"samples"`
				InFlight []struct {
					AgentID    string `json:"agent_id"`
					StartedAt  string `json:"started_at"`
					AgeSeconds int    `json:"age_seconds"`
				} `json:"in_flight"`
			} `json:"actors"`
			ProviderWaits []json.RawMessage `json:"provider_waits"`
			Errors        []string          `json:"errors"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, paperObsMaxGuestBody)).Decode(&wire); err != nil {
			return PaperGuestObligations{ComputerID: computerID, ComputerState: state}, fmt.Errorf("decode guest obligations: %w", err)
		}
		out := PaperGuestObligations{
			ComputerID:       firstNonEmpty(strings.TrimSpace(wire.ComputerID), computerID),
			ComputerState:    state,
			GeneratedAt:      wire.GeneratedAt.UTC(),
			RestartKind:      wire.Restart.Kind,
			WakesMissing:     wire.Wakes == nil,
			RunsMissing:      wire.Runs == nil,
			Runs:             wire.Runs,
			OldestRun:        map[string]time.Time{},
			WorkItemsMissing: wire.WorkItems == nil,
			ProviderWaitCnt:  len(wire.ProviderWaits),
			Errors:           wire.Errors,
		}
		if wire.Wakes != nil {
			out.Wakes = PaperGuestWakeObligations{
				Unprojected: wire.Wakes.Unprojected,
				Retrying:    wire.Wakes.Retrying,
				Exhausted:   wire.Wakes.Exhausted,
			}
			if t, err := parsePaperTimestamp(wire.Wakes.OldestUnprojected); err == nil {
				out.Wakes.OldestUnprojected = t
			}
		}
		for st, raw := range wire.OldestRun {
			if t, err := parsePaperTimestamp(raw); err == nil {
				out.OldestRun[st] = t
			}
		}
		if wire.WorkItems != nil {
			out.OpenWorkItems = wire.WorkItems.Count
			if t, err := parsePaperTimestamp(wire.WorkItems.Oldest); err == nil {
				out.OldestWorkItem = t
			}
		}
		if wire.Actors != nil {
			act := &PaperGuestActorObligations{
				Due:       wire.Actors.Due,
				Deferred:  wire.Actors.Deferred,
				Truncated: wire.Actors.Truncated,
			}
			if t, err := parsePaperTimestamp(wire.Actors.OldestCreated); err == nil {
				act.OldestCreated = t
			}
			for _, sm := range wire.Actors.Samples {
				sample := PaperGuestActorSample{
					UpdateID: sm.UpdateID, ToAgentID: sm.ToAgentID, Kind: sm.Kind,
					DeferCount: sm.DeferCount, Attempts: sm.Attempts,
				}
				if t, err := parsePaperTimestamp(sm.CreatedAt); err == nil {
					sample.CreatedAt = t
				}
				if t, err := parsePaperTimestamp(sm.NotBefore); err == nil {
					sample.NotBefore = t
				}
				act.Samples = append(act.Samples, sample)
			}
			for _, inf := range wire.Actors.InFlight {
				item := PaperGuestInFlight{AgentID: inf.AgentID, AgeSeconds: inf.AgeSeconds}
				if t, err := parsePaperTimestamp(inf.StartedAt); err == nil {
					item.StartedAt = t
				}
				act.InFlight = append(act.InFlight, item)
			}
			out.Actors = act
		}
		return out, nil
	}
}

// ObservePaperBacklogSample builds a fixed-clock backlog_sample record for
// planned slotClock, measuring the actual backlog sample clock after the guest
// obligations call completes. Future slotClocks are refused.
func (s *Service) ObservePaperBacklogSample(ctx context.Context, slotClock time.Time) (PaperObservationRecord, error) {
	if s == nil {
		return PaperObservationRecord{}, fmt.Errorf("platform service unavailable")
	}
	slotClock = slotClock.UTC()
	backlog, sampleClock, err := s.readPaperBacklogSample(ctx, slotClock)
	if err != nil {
		return PaperObservationRecord{}, err
	}
	recordedAt := s.paperObsNow()
	return s.finalizePaperObservation(PaperObservationRecord{
		Schema:        PaperObservationSchema,
		Kind:          PaperObservationKindBacklogSample,
		ObservationID: paperObservationID(PaperObservationKindBacklogSample, slotClock),
		SlotClock:     slotClock.Format(time.RFC3339Nano),
		SampleClock:   sampleClock.Format(time.RFC3339Nano),
		RecordedAt:    recordedAt.Format(time.RFC3339Nano),
		SlotDriftMS:   sampleClock.Sub(slotClock).Milliseconds(),
		Scope:         s.paperObsScope(),
		Backlog:       backlog,
	})
}

// ObservePaperEditionNow acquires a single consistent REPEATABLE READ READ ONLY
// PostgreSQL snapshot after optional backlog sampling, brackets its clock, and returns
// a live current edition observation without inferring any historical slot.
func (s *Service) ObservePaperEditionNow(ctx context.Context, windowStart time.Time, prevCanonicalDigest string, includeLiveBacklog bool) (PaperObservationRecord, error) {
	if s == nil || s.store == nil || s.store.db == nil {
		return PaperObservationRecord{}, fmt.Errorf("platform service unavailable")
	}
	og := s.ogStore()
	if og == nil {
		return PaperObservationRecord{}, fmt.Errorf("platform service: object graph store unavailable")
	}
	var backlog *PaperBacklogObservation
	if includeLiveBacklog {
		var err error
		backlog, _, err = s.readPaperBacklogSample(ctx, time.Time{})
		if err != nil {
			return PaperObservationRecord{}, err
		}
	}
	txOG, snapBefore, snapAfter, err := s.acquirePaperObsSnapshotTx(ctx, og)
	if err != nil {
		return PaperObservationRecord{}, err
	}
	defer func() { _ = txOG.tx.Rollback() }()

	editionSampleClock := snapAfter
	if backlog == nil {
		backlog = &PaperBacklogObservation{
			Status:        PaperBacklogMissing,
			MissingReason: "live_backlog_not_requested",
			ComputerID:    s.paperObsScope().ComputerID,
			ObservedAt:    editionSampleClock.Format(time.RFC3339Nano),
		}
	}
	if windowStart.IsZero() {
		windowStart = editionSampleClock.Add(-DefaultPaperEditionInterval)
	} else {
		windowStart = windowStart.UTC()
		if !editionSampleClock.After(windowStart) {
			return PaperObservationRecord{}, fmt.Errorf("paper observations: window_start %s must be before sample_clock %s", windowStart.Format(time.RFC3339Nano), editionSampleClock.Format(time.RFC3339Nano))
		}
	}
	edition, err := s.buildPaperEditionOnTx(ctx, txOG, editionSampleClock, snapBefore, snapAfter, windowStart, prevCanonicalDigest, frontRenderCanonicalLimit)
	if err != nil {
		return PaperObservationRecord{}, err
	}
	recordedAt := s.paperObsNow()
	return s.finalizePaperObservation(PaperObservationRecord{
		Schema:        PaperObservationSchema,
		Kind:          PaperObservationKindEditionCutoff,
		ObservationID: paperObservationID(PaperObservationKindEditionCutoff, editionSampleClock),
		SlotClock:     editionSampleClock.Format(time.RFC3339Nano),
		SampleClock:   editionSampleClock.Format(time.RFC3339Nano),
		RecordedAt:    recordedAt.Format(time.RFC3339Nano),
		SlotDriftMS:   0,
		WindowStart:   windowStart.Format(time.RFC3339Nano),
		EditionID:     "edition-" + editionSampleClock.Format("20060102T1504Z"),
		Scope:         s.paperObsScope(),
		Edition:       edition,
		Backlog:       backlog,
	})
}

// ObservePaperEditionCutoff builds an exact point-in-time edition_cutoff
// observation at slotClock. It establishes the REPEATABLE READ READ ONLY
// PostgreSQL snapshot first and brackets [snapBefore, snapAfter]: future clocks
// are refused, and any snapshot acquired strictly after slotClock (even by 1ms)
// fails closed as unavailable instead of inferring historical state.
func (s *Service) ObservePaperEditionCutoff(ctx context.Context, slotClock, windowStart time.Time, prevCanonicalDigest string, includeLiveBacklog bool) (PaperObservationRecord, error) {
	if s == nil || s.store == nil || s.store.db == nil {
		return PaperObservationRecord{}, fmt.Errorf("platform service unavailable")
	}
	og := s.ogStore()
	if og == nil {
		return PaperObservationRecord{}, fmt.Errorf("platform service: object graph store unavailable")
	}
	slotClock = slotClock.UTC()
	if !windowStart.IsZero() {
		windowStart = windowStart.UTC()
	}
	if slotClock.After(s.paperObsNow()) {
		return PaperObservationRecord{}, fmt.Errorf("%w: slot_clock %s > now %s", ErrPaperObservationFutureClock, slotClock.Format(time.RFC3339Nano), s.paperObsNow().Format(time.RFC3339Nano))
	}
	var backlog *PaperBacklogObservation
	if includeLiveBacklog && s.paperObsNow().Equal(slotClock) {
		var err error
		backlog, _, err = s.readPaperBacklogSample(ctx, slotClock)
		if err != nil {
			return PaperObservationRecord{}, err
		}
	}

	txOG, snapBefore, snapAfter, err := s.acquirePaperObsSnapshotTx(ctx, og)
	if err != nil {
		return PaperObservationRecord{}, err
	}
	defer func() { _ = txOG.tx.Rollback() }()

	if slotClock.After(snapBefore) {
		return PaperObservationRecord{}, fmt.Errorf("%w: slot_clock %s > snap_before %s", ErrPaperObservationFutureClock, slotClock.Format(time.RFC3339Nano), snapBefore.Format(time.RFC3339Nano))
	}
	// A delayed guest sample cannot accompany an earlier, missed cutoff.
	if !snapBefore.Equal(slotClock) || !snapAfter.Equal(slotClock) {
		backlog = nil
	}
	if backlog == nil {
		backlog = &PaperBacklogObservation{
			Status:        PaperBacklogMissing,
			MissingReason: "historical_clock_no_live_backlog",
			ComputerID:    s.paperObsScope().ComputerID,
			ObservedAt:    snapAfter.Format(time.RFC3339Nano),
		}
	}
	if !snapBefore.Equal(slotClock) || !snapAfter.Equal(slotClock) {
		return s.finalizeUnavailableEditionRecord(slotClock, snapAfter, windowStart, "historical_unversioned_history_unavailable", backlog)
	}

	edition, err := s.buildPaperEditionOnTx(ctx, txOG, slotClock, snapBefore, snapAfter, windowStart, prevCanonicalDigest, frontRenderCanonicalLimit)
	if err != nil {
		return PaperObservationRecord{}, err
	}
	if edition != nil && edition.Status != PaperEditionObserved {
		backlog = nil
	}
	recordedAt := s.paperObsNow()
	rec := PaperObservationRecord{
		Schema:        PaperObservationSchema,
		Kind:          PaperObservationKindEditionCutoff,
		ObservationID: paperObservationID(PaperObservationKindEditionCutoff, slotClock),
		SlotClock:     slotClock.Format(time.RFC3339Nano),
		SampleClock:   snapAfter.Format(time.RFC3339Nano),
		RecordedAt:    recordedAt.Format(time.RFC3339Nano),
		SlotDriftMS:   snapAfter.Sub(slotClock).Milliseconds(),
		EditionID:     "edition-" + slotClock.Format("20060102T1504Z"),
		Scope:         s.paperObsScope(),
		Edition:       edition,
		Backlog:       backlog,
	}
	if !windowStart.IsZero() {
		rec.WindowStart = windowStart.Format(time.RFC3339Nano)
	}
	return s.finalizePaperObservation(rec)
}

// observePaperEditionLiveSlot captures a live scheduled edition cutoff for
// planned slotClock. It takes NO caller-supplied sample clock: it acquires and
// pins the REPEATABLE READ READ ONLY PostgreSQL snapshot first, brackets
// [snapBefore, snapAfter], checks drift against editionSampleClock = snapAfter,
// and uses that single acquisition clock for data, event bounds, score overlay,
// drift, and the persisted record.
func (s *Service) observePaperEditionLiveSlot(ctx context.Context, slotClock, windowStart time.Time, prevCanonicalDigest string, backlog *PaperBacklogObservation) (PaperObservationRecord, error) {
	if s == nil || s.store == nil || s.store.db == nil {
		return PaperObservationRecord{}, fmt.Errorf("platform service unavailable")
	}
	og := s.ogStore()
	if og == nil {
		return PaperObservationRecord{}, fmt.Errorf("platform service: object graph store unavailable")
	}
	slotClock = slotClock.UTC()
	if !windowStart.IsZero() {
		windowStart = windowStart.UTC()
	}

	txOG, snapBefore, snapAfter, err := s.acquirePaperObsSnapshotTx(ctx, og)
	if err != nil {
		return PaperObservationRecord{}, err
	}
	defer func() { _ = txOG.tx.Rollback() }()

	editionSampleClock := snapAfter
	if slotClock.After(snapBefore) {
		return PaperObservationRecord{}, fmt.Errorf("%w: slot_clock %s > snap_before %s", ErrPaperObservationFutureClock, slotClock.Format(time.RFC3339Nano), snapBefore.Format(time.RFC3339Nano))
	}
	if editionSampleClock.Sub(slotClock) > paperObsLiveWindow {
		return s.finalizeUnavailableEditionRecord(slotClock, editionSampleClock, windowStart, "slot_drift_exceeds_live_window", nil)
	}
	if !windowStart.IsZero() && !windowStart.Before(editionSampleClock) {
		windowStart = slotClock.Add(-DefaultPaperEditionInterval)
	}

	edition, err := s.buildPaperEditionOnTx(ctx, txOG, slotClock, snapBefore, snapAfter, windowStart, prevCanonicalDigest, frontRenderCanonicalLimit)
	if err != nil {
		return PaperObservationRecord{}, err
	}
	if edition != nil && edition.Status != PaperEditionObserved {
		backlog = nil
	}
	recordedAt := s.paperObsNow()
	rec := PaperObservationRecord{
		Schema:        PaperObservationSchema,
		Kind:          PaperObservationKindEditionCutoff,
		ObservationID: paperObservationID(PaperObservationKindEditionCutoff, slotClock),
		SlotClock:     slotClock.Format(time.RFC3339Nano),
		SampleClock:   editionSampleClock.Format(time.RFC3339Nano),
		RecordedAt:    recordedAt.Format(time.RFC3339Nano),
		SlotDriftMS:   editionSampleClock.Sub(slotClock).Milliseconds(),
		EditionID:     "edition-" + slotClock.Format("20060102T1504Z"),
		Scope:         s.paperObsScope(),
		Edition:       edition,
		Backlog:       backlog,
	}
	if !windowStart.IsZero() {
		rec.WindowStart = windowStart.Format(time.RFC3339Nano)
	}
	return s.finalizePaperObservation(rec)
}

func (s *Service) acquirePaperObsSnapshotTx(ctx context.Context, og *ObjectGraphStore) (*paperObsTxReader, time.Time, time.Time, error) {
	if s.paperObsBeforeSnapshotPin != nil {
		s.paperObsBeforeSnapshotPin()
	}
	tx, err := s.store.corpus().BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelRepeatableRead,
		ReadOnly:  true,
	})
	if err != nil {
		return nil, time.Time{}, time.Time{}, fmt.Errorf("paper observations: begin read-only snapshot tx: %w", err)
	}
	snapBefore := s.paperObsNow()
	// Execute a real table query on og_objects so PostgreSQL establishes the
	// REPEATABLE READ MVCC snapshot before snapAfter is read.
	var pin int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM og_objects LIMIT 1`).Scan(&pin); err != nil && !errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return nil, time.Time{}, time.Time{}, fmt.Errorf("paper observations: pin snapshot tx: %w", err)
	}
	snapAfter := s.paperObsNow()
	if s.paperObsAfterSnapshotPin != nil {
		s.paperObsAfterSnapshotPin()
	}
	return &paperObsTxReader{tx: tx, og: og}, snapBefore, snapAfter, nil
}

func (s *Service) finalizeUnavailableEditionRecord(slotClock, sampleClock, windowStart time.Time, reason string, backlog *PaperBacklogObservation) (PaperObservationRecord, error) {
	recordedAt := s.paperObsNow()
	rec := PaperObservationRecord{
		Schema:        PaperObservationSchema,
		Kind:          PaperObservationKindEditionCutoff,
		ObservationID: paperObservationID(PaperObservationKindEditionCutoff, slotClock),
		SlotClock:     slotClock.UTC().Format(time.RFC3339Nano),
		SampleClock:   sampleClock.UTC().Format(time.RFC3339Nano),
		RecordedAt:    recordedAt.Format(time.RFC3339Nano),
		SlotDriftMS:   sampleClock.Sub(slotClock).Milliseconds(),
		EditionID:     "edition-" + slotClock.UTC().Format("20060102T1504Z"),
		Scope:         s.paperObsScope(),
		Edition:       unavailablePaperEdition(frontRenderCanonicalLimit, reason),
		Backlog:       backlog,
	}
	if !windowStart.IsZero() {
		rec.WindowStart = windowStart.UTC().Format(time.RFC3339Nano)
	}
	return s.finalizePaperObservation(rec)
}

func unavailablePaperEdition(limit int, reason string) *PaperEditionObservation {
	return &PaperEditionObservation{
		Status:             PaperEditionUnavailable,
		UnavailableReason:  reason,
		ExactAsOfSlot:      false,
		CanonicalLimit:     limit,
		Stories:            []PaperStoryObservation{},
		AvailabilityEvents: []PaperAvailabilityEvent{},
	}
}

// paperObsTxReader binds every Store B read in one observation to a single
// REPEATABLE READ READ ONLY PostgreSQL transaction so publications, edges,
// versions, manifests, and interval availability events share one consistent
// MVCC snapshot.
type paperObsTxReader struct {
	tx *sql.Tx
	og *ObjectGraphStore
}

func (r *paperObsTxReader) getObject(ctx context.Context, id string) (objectgraph.Object, error) {
	obj, bodyRef, err := scanObjectGraphObject(r.tx.QueryRowContext(ctx,
		`SELECT canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by FROM og_objects WHERE canonical_id = ?`, id))
	if err != nil {
		return objectgraph.Object{}, err
	}
	if err := r.og.hydrateBody(&obj, bodyRef); err != nil {
		return objectgraph.Object{}, err
	}
	return obj, nil
}

func (r *paperObsTxReader) listEdgesByKind(ctx context.Context, fromID string, kind objectgraph.EdgeKind) ([]objectgraph.Edge, error) {
	rows, err := r.tx.QueryContext(ctx,
		`SELECT edge_id, from_id, to_id, kind, metadata, created_at, tombstone
		 FROM og_edges WHERE from_id = ? AND kind = ? ORDER BY created_at`,
		fromID, string(kind))
	if err != nil {
		return nil, fmt.Errorf("paper observations: list edges %s of %s: %w", kind, fromID, err)
	}
	defer rows.Close()
	var out []objectgraph.Edge
	for rows.Next() {
		edge, err := scanObjectGraphEdge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, edge)
	}
	return out, rows.Err()
}

func (r *paperObsTxReader) publishedVersions(ctx context.Context, publicationCanonicalID string) ([]publishedVersion, string, error) {
	edges, err := r.listEdgesByKind(ctx, publicationCanonicalID, "has_version")
	if err != nil {
		return nil, "", err
	}
	out := make([]publishedVersion, 0, len(edges))
	seen := map[int]bool{}
	for _, edge := range edges {
		if edge.Tombstone {
			return nil, "broken_version_chain", nil
		}
		if strings.TrimSpace(edge.ToID) == "" {
			return nil, "corrupt_version_edge", nil
		}
		var meta struct {
			Revision int `json:"revision"`
		}
		if err := json.Unmarshal(edge.Metadata, &meta); err != nil || meta.Revision <= 0 {
			return nil, "corrupt_version_edge", nil
		}
		if seen[meta.Revision] {
			return nil, "duplicate_version_edge", nil
		}
		seen[meta.Revision] = true
		out = append(out, publishedVersion{Revision: meta.Revision, CanonicalID: edge.ToID})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Revision < out[j].Revision })
	return out, "", nil
}

// Each supplied policy field must be one string. A map would discard
// earlier duplicate keys before we could verify them.
type observedPolicyField struct{ seen bool }

func (f *observedPolicyField) UnmarshalJSON(raw []byte) error {
	if f.seen || len(raw) == 0 || raw[0] != '"' {
		return errors.New("ambiguous observation policy field")
	}
	f.seen = true
	return nil
}

// Capture the outer field before RawMessage can overwrite a prior policy.
type observedManifestPolicy struct {
	raw      json.RawMessage
	repeated bool
}

func (p *observedManifestPolicy) UnmarshalJSON(raw []byte) error {
	if p.raw != nil {
		p.repeated = true
		return nil
	}
	return p.raw.UnmarshalJSON(raw)
}

func (r *paperObsTxReader) frontManifest(ctx context.Context, versionCanonicalID string) (frontManifestFields, string, error) {
	var out frontManifestFields
	edges, err := r.listEdgesByKind(ctx, versionCanonicalID, "has_manifest")
	if err != nil {
		return out, "", fmt.Errorf("paper observations: manifest edges of %s: %w", versionCanonicalID, err)
	}
	if len(edges) == 0 {
		return out, "missing_manifest", nil
	}
	for _, edge := range edges {
		if edge.Tombstone {
			return out, "tombstoned_manifest_edge", nil
		}
	}
	if len(edges) > 1 {
		return out, "duplicate_manifest_edge", nil
	}
	if strings.TrimSpace(edges[0].ToID) == "" {
		return out, "corrupt_manifest_edge", nil
	}
	obj, err := r.getObject(ctx, edges[0].ToID)
	if err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return out, "missing_manifest", nil
		}
		return out, "", fmt.Errorf("paper observations: get manifest of %s: %w", versionCanonicalID, err)
	}
	if obj.Tombstone {
		return out, "tombstoned_manifest", nil
	}
	wire := struct {
		*frontManifestFields
		Policy observedManifestPolicy `json:"access_policy"`
	}{frontManifestFields: &out}
	if err := json.Unmarshal(obj.Body, &wire); err != nil {
		return out, "corrupt_manifest", nil
	}
	if wire.Policy.repeated {
		return out, "corrupt_manifest_policy", nil
	}
	out.AccessPolicy = wire.Policy.raw
	// A route refusal only establishes exclusion for a readable policy.
	// Keep the actual routing decision with the public front predicate.
	var policy *struct {
		Visibility observedPolicyField `json:"visibility"`
		Route      observedPolicyField `json:"route"`
	}
	if err := json.Unmarshal(out.AccessPolicy, &policy); err != nil || policy == nil {
		return out, "corrupt_manifest_policy", nil
	}
	return out, "", nil
}

func (r *paperObsTxReader) publicationBatchAt(ctx context.Context, sampleClock time.Time, owners []string, after *frontCursor, n int) ([]frontPublicationRow, error) {
	anchor := sampleClock.UTC()
	if after != nil {
		anchor = time.Unix(after.UpdatedAt, 0).UTC()
	}
	var out []frontPublicationRow
	_, err := readNewestWindows(ctx, anchor, n, func(w newestWindow, want int) (int, error) {
		query := `SELECT canonical_id, metadata, updated_at FROM og_objects
		WHERE object_kind = 'choir.publication' AND tombstone = FALSE`
		var args []any
		if len(owners) > 0 {
			placeholders := make([]string, len(owners))
			for i, o := range owners {
				placeholders[i] = "?"
				args = append(args, o)
			}
			query += ` AND owner_id IN (` + strings.Join(placeholders, ",") + `)`
		}
		if after != nil {
			at := time.Unix(after.UpdatedAt, int64(after.Nanos)).UTC()
			query += ` AND (updated_at < ? OR (updated_at = ? AND canonical_id < ?))`
			args = append(args, at, at, after.CanonicalID)
		}
		cond, condArgs := w.windowSQL("updated_at")
		query += cond + ` ORDER BY updated_at DESC, canonical_id DESC LIMIT ?`
		args = append(append(args, condArgs...), want)

		rows, err := r.tx.QueryContext(ctx, query, args...)
		if err != nil {
			return 0, fmt.Errorf("paper observations: list publications: %w", err)
		}
		defer rows.Close()
		got := 0
		for rows.Next() {
			var row frontPublicationRow
			var metadata string
			if err := rows.Scan(&row.CanonicalID, &metadata, &row.UpdatedAt); err != nil {
				return got, fmt.Errorf("paper observations: scan publication: %w", err)
			}
			row.Metadata = json.RawMessage(metadata)
			row.UpdatedAt = row.UpdatedAt.UTC()
			out = append(out, row)
			got++
		}
		if err := rows.Err(); err != nil {
			return got, fmt.Errorf("paper observations: iterate publications: %w", err)
		}
		return got, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

type paperStoryCandidate struct {
	obs                PaperStoryObservation
	frontUpdatedAt     time.Time
	lastMaterialAt     time.Time
	latestManifestProm *float64
}

type versionWithTime struct {
	canonicalID string
	revision    int
	meta        versionMetadata
	publishedAt time.Time
}

func (s *Service) paperAutopaperOwnersSorted() []string {
	var owners []string
	s.frontMu.RLock()
	for owner := range s.autopaperOwners {
		owners = append(owners, owner)
	}
	s.frontMu.RUnlock()
	sort.Strings(owners)
	return owners
}

func (s *Service) buildPaperEditionOnTx(ctx context.Context, txOG *paperObsTxReader, slotClock, snapBefore, snapAfter, windowStart time.Time, prevCanonicalDigest string, limit int) (*PaperEditionObservation, error) {
	if limit <= 0 || limit > frontMaxLimit {
		limit = frontRenderCanonicalLimit
	}
	scanCap := s.paperObsScanCap
	if scanCap <= 0 {
		scanCap = paperObsDefaultScanCap
	}
	owners := s.paperAutopaperOwnersSorted()
	sampleClock := snapAfter.UTC()

	scoreSnap := s.frontImportance.snapshotAt(sampleClock)

	// Pool selection mirrors ListFrontStories (publication_front.go:303-350):
	// scan publications newest-first by (og_objects.updated_at DESC, canonical_id DESC)
	// until `limit` valid Autopaper stories are collected or the table ends,
	// failing closed as unavailable if scanCap is exhausted before completion.
	var candidates []paperStoryCandidate
	var after *frontCursor
	scanned := 0
	complete := false
	const batchSize = 100

	for scanned < scanCap && len(candidates) < limit {
		want := batchSize
		if left := scanCap - scanned; want > left {
			want = left
		}
		batch, err := txOG.publicationBatchAt(ctx, sampleClock, owners, after, want)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			complete = true
			break
		}
		for _, pub := range batch {
			scanned++
			after = frontCursorAt(pub)
			cand, ok, unavailReason, err := s.observePublicationSnapshotTx(ctx, txOG, pub, sampleClock, scoreSnap)
			if err != nil {
				return nil, err
			}
			if unavailReason != "" {
				return unavailablePaperEdition(limit, unavailReason), nil
			}
			if ok {
				candidates = append(candidates, cand)
				if len(candidates) == limit {
					complete = true
					break
				}
			}
		}
		if complete {
			break
		}
		if len(batch) < want {
			complete = true
			break
		}
	}
	if !complete {
		// Fail closed: never emit a truncated or incomplete observed edition.
		return unavailablePaperEdition(limit, "edition_scan_incomplete"), nil
	}

	// Collect ALL Autopaper availability events in (windowStart, sampleClock]
	// inside the EXACT SAME read-only transaction before ranking/truncation.
	// Scans owner-scoped choir.publication_version without an updated_at ±1s
	// prefilter so updated_at/published_at skew never drops events, and never
	// silently skips corrupt metadata, missing manifests, or unestablished
	// tombstoned/non-published parents.
	eventsScanCap := s.paperObsScanCap
	if eventsScanCap <= 0 {
		eventsScanCap = paperObsDefaultEventsScanCap
	}
	events, eventsUnavailableReason, err := s.collectPaperAvailabilityEventsTx(ctx, txOG, sampleClock, windowStart, owners, eventsScanCap)
	if err != nil {
		return nil, err
	}
	if eventsUnavailableReason != "" {
		return unavailablePaperEdition(limit, eventsUnavailableReason), nil
	}

	// Match ListFrontStories post-pool stable sort by FrontUpdatedAt DESC
	// (publication_front.go:348-350) before passing to frontrank.RankScored.
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].frontUpdatedAt.After(candidates[j].frontUpdatedAt)
	})

	rankRows := make([]frontrank.Row, len(candidates))
	byPubID := make(map[string]paperStoryCandidate, len(candidates))
	for i, c := range candidates {
		byPubID[c.obs.PublicationID] = c
		r := frontrank.Row{
			PublicationID:  c.obs.PublicationID,
			Title:          c.obs.Title,
			UpdatedAt:      c.obs.FrontUpdatedAt,
			VersionCount:   float64(c.obs.VersionCount),
			LatestRevision: c.obs.LatestRevision,
			Promo:          c.obs.Promo,
			Section:        c.obs.Section,
		}
		if c.obs.Prominence != nil {
			v := *c.obs.Prominence
			r.Prominence = &v
		}
		if c.obs.SourceCount != nil {
			v := float64(*c.obs.SourceCount)
			r.SourceCount = &v
		}
		if c.obs.Words != nil {
			v := float64(*c.obs.Words)
			r.Words = &v
		}
		r.Route.Bare = c.obs.RouteBare
		r.Route.Permalink = c.obs.RoutePermalink
		rankRows[i] = r
	}
	scored := frontrank.RankScored(rankRows)

	stories := make([]PaperStoryObservation, 0, len(scored))
	for i, sc := range scored {
		c := byPubID[sc.Row.PublicationID]
		st := c.obs
		st.Rank = i + 1
		st.Demoted = sc.Demoted
		if sc.Known {
			v := sc.Score
			st.FrontScore = &v
		}
		stories = append(stories, st)
	}
	newCount, matCount, minorCount := 0, 0, 0
	for _, ev := range events {
		switch ev.Kind {
		case PaperAvailabilityFirstPublish:
			newCount++
		case PaperAvailabilityMaterialUpdate:
			matCount++
		case PaperAvailabilityMinorUpdate:
			minorCount++
		}
	}

	canonDigest := paperCanonicalDigest(stories)
	var unchanged *bool
	if strings.TrimSpace(prevCanonicalDigest) != "" {
		v := canonDigest == strings.TrimSpace(prevCanonicalDigest)
		unchanged = &v
	}

	exactAsOfSlot := snapBefore.Equal(slotClock) && snapAfter.Equal(slotClock)
	clockNote := PaperEditionClockNoteLiveSample
	if exactAsOfSlot {
		clockNote = PaperEditionClockNoteExactSlot
	}

	return &PaperEditionObservation{
		Status:                    PaperEditionObserved,
		SampleClock:               sampleClock.Format(time.RFC3339Nano),
		ExactAsOfSlot:             exactAsOfSlot,
		ClockNote:                 clockNote,
		CanonicalLimit:            limit,
		CanonicalStoryCount:       len(stories),
		CanonicalDigest:           canonDigest,
		RankRule:                  frontRenderRule,
		ScoreOverlayStatus:        scoreSnap.status,
		ScoreOverlayAt:            scoreSnap.scoredAt,
		QuietInterval:             len(events) == 0,
		EditionUnchanged:          unchanged,
		NewPublicationsInInterval: newCount,
		MaterialUpdatesInInterval: matCount,
		MinorUpdatesInInterval:    minorCount,
		Stories:                   stories,
		AvailabilityEvents:        events,
	}, nil
}

// collectPaperAvailabilityEventsTx queries immutable choir.publication_version
// rows published in (windowStart, sampleClock] inside the observation's single
// read-only transaction via idx_paper_event_clock_v3 without an updated_at
// prefilter (so updated_at vs published_at skew cannot drop interval events).
// Off-top-60 minor updates, >60-story intervals, and immutable public versions
// whose parent was later merged are all preserved; tombstoned or unestablished
// parents, corrupt metadata, missing manifests, or scan-cap overflow fail
// closed with a non-empty unavailableReason (never silently calling an
// interval quiet).
func (s *Service) collectPaperAvailabilityEventsTx(ctx context.Context, txOG *paperObsTxReader, sampleClock, windowStart time.Time, owners []string, scanCap int) ([]PaperAvailabilityEvent, string, error) {
	if windowStart.IsZero() || !sampleClock.After(windowStart) {
		return []PaperAvailabilityEvent{}, "", nil
	}
	query := `SELECT canonical_id, owner_id, metadata, created_at, tombstone FROM og_objects
		WHERE object_kind = 'choir.publication_version'
		AND paper_publication_epoch_v3(metadata, created_at) > (?::bigint + ?::bigint * 0.000000001)
		AND paper_publication_epoch_v3(metadata, created_at) <= (?::bigint + ?::bigint * 0.000000001)`
	args := []any{windowStart.Unix(), windowStart.Nanosecond(), sampleClock.Unix(), sampleClock.Nanosecond()}
	if len(owners) > 0 {
		placeholders := make([]string, len(owners))
		for i, o := range owners {
			placeholders[i] = "?"
			args = append(args, o)
		}
		query += ` AND owner_id IN (` + strings.Join(placeholders, ",") + `)`
	}
	query += ` LIMIT ?`
	args = append(args, scanCap+1)

	rows, err := txOG.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", fmt.Errorf("paper observations: query interval versions: %w", err)
	}
	defer rows.Close()

	type rawVersionRow struct {
		canonicalID string
		ownerID     string
		metadata    json.RawMessage
		createdAt   time.Time
		tombstone   bool
	}
	var rawRows []rawVersionRow
	for rows.Next() {
		var r rawVersionRow
		var metaStr string
		if err := rows.Scan(&r.canonicalID, &r.ownerID, &metaStr, &r.createdAt, &r.tombstone); err != nil {
			return nil, "", fmt.Errorf("paper observations: scan interval version: %w", err)
		}
		r.metadata = json.RawMessage(metaStr)
		r.createdAt = r.createdAt.UTC()
		rawRows = append(rawRows, r)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("paper observations: iterate interval versions: %w", err)
	}
	if len(rawRows) > scanCap {
		return nil, "edition_events_scan_incomplete", nil
	}

	type pubStateCache struct {
		ok               bool
		pubID            string
		publicationState string
		avail            []versionWithTime
	}
	type timedEvent struct {
		ev          PaperAvailabilityEvent
		publishedAt time.Time
	}
	pubCache := map[string]*pubStateCache{}
	seenVer := map[string]bool{}
	timedEvents := make([]timedEvent, 0)

	for _, rv := range rawRows {
		if rv.tombstone {
			return nil, "edition_events_version_tombstoned", nil
		}
		var vMeta versionMetadata
		if err := json.Unmarshal(rv.metadata, &vMeta); err != nil {
			return nil, "edition_events_corrupt_version_metadata", nil
		}
		if strings.TrimSpace(vMeta.PublicationVersionID) == "" {
			return nil, "edition_events_corrupt_version_metadata", nil
		}
		var pubAt time.Time
		if strings.TrimSpace(vMeta.PublishedAt) != "" {
			parsed, perr := parsePaperTimestamp(vMeta.PublishedAt)
			if perr != nil {
				return nil, "edition_events_corrupt_version_timestamp", nil
			}
			pubAt = parsed
		} else {
			pubAt = rv.createdAt
		}
		if !pubAt.After(windowStart) || pubAt.After(sampleClock) {
			continue
		}
		if seenVer[vMeta.PublicationVersionID] {
			continue
		}
		ident, err := publicationIdentityFor(rv.ownerID, vMeta.SourceDocID)
		if err != nil {
			return nil, "edition_events_corrupt_version_identity", nil
		}
		cached, exists := pubCache[ident.CanonicalID]
		if !exists {
			cached = &pubStateCache{}
			pubCache[ident.CanonicalID] = cached
			pubObj, gerr := txOG.getObject(ctx, ident.CanonicalID)
			if gerr != nil {
				if errors.Is(gerr, objectgraph.ErrNotFound) {
					return nil, "edition_events_missing_publication", nil
				}
				return nil, "", fmt.Errorf("paper observations: get interval publication %s: %w", ident.CanonicalID, gerr)
			}
			var pMeta frontPublicationMeta
			if uerr := json.Unmarshal(pubObj.Metadata, &pMeta); uerr != nil {
				if pubObj.Tombstone {
					return nil, "edition_events_parent_tombstoned", nil
				}
				return nil, "edition_events_corrupt_publication_metadata", nil
			}
			if !s.isAutopaperStory(pMeta) {
				// Cleanly proven non-Autopaper (e.g. owner/opinion mode or non-allowed owner).
				continue
			}
			if pubObj.Tombstone {
				// Tombstoned Autopaper parent: og_objects has no tombstoned_at, so
				// interval eligibility cannot be established; never turn quiet.
				return nil, "edition_events_parent_tombstoned", nil
			}
			switch pMeta.State {
			case "published":
			case "merged":
				// Merged duplicate keeps all immutable versions and public manifest:
				// preserve its interval availability event so it cannot vanish or
				// falsely turn the interval quiet, while tagging publication_state.
				cached.publicationState = "merged"
			default:
				// Non-published, non-merged state (e.g. yanked/draft/unknown):
				// cannot establish whether this version was publicly available.
				return nil, "edition_events_parent_state_unestablished", nil
			}
			versions, verDamage, verr := txOG.publishedVersions(ctx, ident.CanonicalID)
			if verr != nil {
				return nil, "", fmt.Errorf("paper observations: list interval versions of %s: %w", ident.CanonicalID, verr)
			}
			if verDamage != "" {
				return nil, "edition_events_" + verDamage, nil
			}
			if len(versions) == 0 {
				return nil, "edition_events_broken_version_chain", nil
			}
			avail := make([]versionWithTime, 0, len(versions))
			for _, v := range versions {
				vo, oerr := txOG.getObject(ctx, v.CanonicalID)
				if oerr != nil {
					if errors.Is(oerr, objectgraph.ErrNotFound) {
						return nil, "edition_events_missing_version", nil
					}
					return nil, "", fmt.Errorf("paper observations: get interval version %s: %w", v.CanonicalID, oerr)
				}
				if vo.Tombstone {
					return nil, "edition_events_version_tombstoned", nil
				}
				vm, derr := decodeVersionMetadata(vo)
				if derr != nil || strings.TrimSpace(vm.PublicationVersionID) == "" {
					return nil, "edition_events_corrupt_version_metadata", nil
				}
				var vpAt time.Time
				if strings.TrimSpace(vm.PublishedAt) != "" {
					parsed, terr := parsePaperTimestamp(vm.PublishedAt)
					if terr != nil {
						return nil, "edition_events_corrupt_version_timestamp", nil
					}
					vpAt = parsed
				} else {
					vpAt = vo.CreatedAt.UTC()
				}
				if vpAt.After(sampleClock) {
					continue
				}
				avail = append(avail, versionWithTime{canonicalID: v.CanonicalID, revision: v.Revision, meta: vm, publishedAt: vpAt})
			}
			if len(avail) == 0 {
				return nil, "edition_events_broken_version_chain", nil
			}
			cached.ok = true
			cached.pubID = firstNonEmpty(pMeta.PublicationID, vMeta.PublicationID)
			cached.avail = avail
		}
		if !cached.ok {
			continue
		}
		// Check public access policy on this version's manifest; missing or
		// unreadable manifests fail closed instead of being silently skipped.
		manifest, manDamage, merr := txOG.frontManifest(ctx, rv.canonicalID)
		if merr != nil {
			return nil, "", merr
		}
		if manDamage != "" {
			return nil, "edition_events_" + manDamage, nil
		}
		if !publicationAccessPolicyAllowsPublicRoute(manifest.AccessPolicy) {
			continue
		}
		// Locate this version inside cached.avail to compute exact kind and deltas.
		var prevMaterialAt time.Time
		first := cached.avail[0]
		matched := false
		for i, av := range cached.avail {
			isMinor := i > 0 && av.meta.MinorUpdate
			if av.meta.PublicationVersionID == vMeta.PublicationVersionID {
				matched = true
				kind := PaperAvailabilityMaterialUpdate
				if i == 0 {
					kind = PaperAvailabilityFirstPublish
				} else if isMinor {
					kind = PaperAvailabilityMinorUpdate
				}
				ev := PaperAvailabilityEvent{
					PublicationID:        cached.pubID,
					PublicationVersionID: av.meta.PublicationVersionID,
					Revision:             av.revision,
					SourceDocID:          av.meta.SourceDocID,
					SourceRevisionID:     av.meta.SourceRevisionID,
					ManifestHash:         av.meta.ManifestHash,
					SupersedesVersionID:  av.meta.SupersedesVersionID,
					PublishedAt:          av.publishedAt.Format(time.RFC3339Nano),
					Kind:                 kind,
					MinorUpdate:          isMinor,
					PublicationState:     cached.publicationState,
				}
				if i > 0 {
					dPrev := clampNonNegMS(av.publishedAt.Sub(cached.avail[i-1].publishedAt))
					dMat := clampNonNegMS(av.publishedAt.Sub(prevMaterialAt))
					dFirst := clampNonNegMS(av.publishedAt.Sub(first.publishedAt))
					ev.SincePreviousVersionMS = &dPrev
					ev.SincePreviousMaterialMS = &dMat
					ev.SinceFirstPublishMS = &dFirst
				}
				timedEvents = append(timedEvents, timedEvent{ev: ev, publishedAt: av.publishedAt})
				seenVer[av.meta.PublicationVersionID] = true
				break
			}
			if i == 0 || !isMinor {
				prevMaterialAt = av.publishedAt
			}
		}
		if !matched {
			return nil, "edition_events_broken_version_chain", nil
		}
	}

	sort.Slice(timedEvents, func(i, j int) bool {
		if !timedEvents[i].publishedAt.Equal(timedEvents[j].publishedAt) {
			return timedEvents[i].publishedAt.Before(timedEvents[j].publishedAt)
		}
		if timedEvents[i].ev.PublicationID != timedEvents[j].ev.PublicationID {
			return timedEvents[i].ev.PublicationID < timedEvents[j].ev.PublicationID
		}
		return timedEvents[i].ev.Revision < timedEvents[j].ev.Revision
	})
	events := make([]PaperAvailabilityEvent, len(timedEvents))
	for i, te := range timedEvents {
		events[i] = te.ev
	}
	return events, "", nil
}

func (s *Service) observePublicationSnapshotTx(ctx context.Context, txOG *paperObsTxReader, pub frontPublicationRow, sampleClock time.Time, scoreSnap frontImportanceSnapshot) (paperStoryCandidate, bool, string, error) {
	var meta frontPublicationMeta
	if err := json.Unmarshal(pub.Metadata, &meta); err != nil {
		return paperStoryCandidate{}, false, "edition_corrupt_publication_metadata", nil
	}
	if !s.isAutopaperStory(meta) {
		return paperStoryCandidate{}, false, "", nil
	}
	switch meta.State {
	case "published":
	case "merged":
		return paperStoryCandidate{}, false, "", nil
	default:
		return paperStoryCandidate{}, false, "edition_parent_state_unestablished", nil
	}
	if strings.TrimSpace(meta.RoutePath) == "" {
		return paperStoryCandidate{}, false, "edition_corrupt_publication_metadata", nil
	}

	versions, verDamage, err := txOG.publishedVersions(ctx, pub.CanonicalID)
	if err != nil {
		return paperStoryCandidate{}, false, "", fmt.Errorf("paper observations: list versions of %s: %w", pub.CanonicalID, err)
	}
	if verDamage != "" {
		return paperStoryCandidate{}, false, "edition_" + verDamage, nil
	}
	if len(versions) == 0 {
		return paperStoryCandidate{}, false, "edition_broken_version_chain", nil
	}

	avail := make([]versionWithTime, 0, len(versions))
	futureVersionExcluded := false
	for _, v := range versions {
		vObj, err := txOG.getObject(ctx, v.CanonicalID)
		if err != nil {
			if errors.Is(err, objectgraph.ErrNotFound) {
				return paperStoryCandidate{}, false, "edition_missing_version", nil
			}
			return paperStoryCandidate{}, false, "", fmt.Errorf("paper observations: get v%d of %s: %w", v.Revision, pub.CanonicalID, err)
		}
		if vObj.Tombstone {
			return paperStoryCandidate{}, false, "edition_version_tombstoned", nil
		}
		vMeta, err := decodeVersionMetadata(vObj)
		if err != nil || strings.TrimSpace(vMeta.PublicationVersionID) == "" {
			return paperStoryCandidate{}, false, "edition_corrupt_version_metadata", nil
		}
		var pubAt time.Time
		if strings.TrimSpace(vMeta.PublishedAt) != "" {
			parsed, perr := parsePaperTimestamp(vMeta.PublishedAt)
			if perr != nil {
				return paperStoryCandidate{}, false, "edition_corrupt_version_timestamp", nil
			}
			pubAt = parsed
		} else {
			pubAt = vObj.CreatedAt.UTC()
		}
		if pubAt.After(sampleClock) {
			// Strict no future leakage: skip versions published after sampleClock.
			futureVersionExcluded = true
			continue
		}
		avail = append(avail, versionWithTime{
			canonicalID: v.CanonicalID,
			revision:    v.Revision,
			meta:        vMeta,
			publishedAt: pubAt,
		})
	}
	if len(avail) == 0 {
		return paperStoryCandidate{}, false, "", nil
	}

	latest := avail[len(avail)-1]
	manifest, manDamage, err := txOG.frontManifest(ctx, latest.canonicalID)
	if err != nil {
		return paperStoryCandidate{}, false, "", err
	}
	if manDamage != "" {
		return paperStoryCandidate{}, false, "edition_" + manDamage, nil
	}
	if !publicationAccessPolicyAllowsPublicRoute(manifest.AccessPolicy) {
		return paperStoryCandidate{}, false, "", nil
	}

	first := avail[0]
	lastMaterial := first
	materialCount := 0
	minorCount := 0
	for i, v := range avail {
		isMinor := i > 0 && v.meta.MinorUpdate
		if i == 0 || !isMinor {
			materialCount++
			lastMaterial = v
		} else {
			minorCount++
		}
	}

	// Selector parity vs future-exclusion boundary:
	//   - Normal live snapshots (!futureVersionExcluded): FrontUpdatedAt, Title,
	//     and RouteBare match publication_front.go:frontRow (672-688) verbatim,
	//     including falling back directly from meta.FrontUpdatedAt ->
	//     latest.meta.PublishedAt -> pub.UpdatedAt (NOT version created_at).
	//   - Clock-skew / synthetic future-version exclusion (futureVersionExcluded):
	//     deliberately diverges from live ListFrontStories so post-sampleClock
	//     mutable metadata on choir.publication (front_updated_at, title, route)
	//     cannot leak into the observed non-future version.
	var frontUpdatedAt time.Time
	var title, bare string
	if !futureVersionExcluded {
		if parsed, perr := time.Parse(time.RFC3339Nano, meta.FrontUpdatedAt); perr == nil {
			frontUpdatedAt = parsed.UTC()
		} else if parsed, perr := time.Parse(time.RFC3339Nano, latest.meta.PublishedAt); perr == nil {
			frontUpdatedAt = parsed.UTC()
		} else {
			frontUpdatedAt = pub.UpdatedAt.UTC()
		}
		title = strings.TrimSpace(meta.Title)
		if title == "" {
			title = strings.TrimSpace(manifest.Title)
		}
		bare = normalizePublicationRoutePath(firstNonEmpty(meta.RoutePath, latest.meta.RoutePath))
	} else {
		frontUpdatedAt = lastMaterial.publishedAt
		if strings.TrimSpace(meta.FrontUpdatedAt) == "" {
			if parsed, perr := time.Parse(time.RFC3339Nano, latest.meta.PublishedAt); perr == nil {
				frontUpdatedAt = parsed.UTC()
			} else if !pub.UpdatedAt.After(sampleClock) {
				frontUpdatedAt = pub.UpdatedAt.UTC()
			} else {
				frontUpdatedAt = latest.publishedAt
			}
		}
		title = strings.TrimSpace(manifest.Title)
		if title == "" {
			title = strings.TrimSpace(meta.Title)
		}
		bare = normalizePublicationRoutePath(firstNonEmpty(latest.meta.RoutePath, meta.RoutePath))
	}

	sourceCount, words := frontDepth(manifest.BodyDoc, manifest.Anchors)
	pubID := firstNonEmpty(meta.PublicationID, latest.meta.PublicationID)

	obs := PaperStoryObservation{
		PublicationID:             pubID,
		PublicationCanonicalID:    pub.CanonicalID,
		SourceDocID:               latest.meta.SourceDocID,
		PublicationVersionID:      latest.meta.PublicationVersionID,
		LatestRevision:            latest.revision,
		SourceRevisionID:          latest.meta.SourceRevisionID,
		SourceRevisionHash:        latest.meta.SourceRevisionHash,
		RevisionHash:              latest.meta.RevisionHash,
		ManifestHash:              latest.meta.ManifestHash,
		PreviousManifestHash:      latest.meta.PreviousManifestHash,
		SupersedesVersionID:       latest.meta.SupersedesVersionID,
		PublishedByComputerID:     latest.meta.PublishedByComputerID,
		RouteBare:                 bare,
		RoutePermalink:            versionPermalink(bare, latest.revision),
		Title:                     title,
		FirstPublishedAt:          first.publishedAt.Format(time.RFC3339Nano),
		FirstPublicationVersionID: first.meta.PublicationVersionID,
		FirstRevision:             first.revision,
		LatestPublishedAt:         latest.publishedAt.Format(time.RFC3339Nano),
		FrontUpdatedAt:            frontUpdatedAt.Format(time.RFC3339Nano),
		LastMaterialUpdatedAt:     lastMaterial.publishedAt.Format(time.RFC3339Nano),
		LastMaterialVersionID:     lastMaterial.meta.PublicationVersionID,
		LastMaterialRevision:      lastMaterial.revision,
		LatestIsMinorUpdate:       len(avail) > 1 && latest.meta.MinorUpdate,
		VersionCount:              len(avail),
		MaterialVersionCount:      materialCount,
		MinorVersionCount:         minorCount,
		SourceCount:               sourceCount,
		Words:                     words,
	}
	if manifest.Prominence != nil {
		v := *manifest.Prominence
		obs.Prominence = &v
	}

	// Attach as-of score overlay with per-story future-leakage guards.
	if scoreSnap.status == PaperScoreOverlayPresent {
		if row, ok := scoreSnap.scores[pubID]; ok {
			futureRow := row.Revision > latest.revision
			if !futureRow && strings.TrimSpace(row.ScoredAt) != "" {
				rowAt, perr := parsePaperTimestamp(row.ScoredAt)
				if perr != nil || rowAt.After(sampleClock) {
					futureRow = true
				}
			}
			if futureRow {
				obs.ScoreFutureExcluded = true
			} else {
				if row.Prominence != nil {
					v := *row.Prominence
					obs.Prominence = &v
				}
				obs.Promo = row.Promo
				obs.Section = row.Section
				if len(row.Sections) > 0 {
					obs.Sections = append([]string(nil), row.Sections...)
				}
				obs.SectionFallback = row.SectionFallback
			}
		}
	}

	return paperStoryCandidate{
		obs:            obs,
		frontUpdatedAt: frontUpdatedAt,
		lastMaterialAt: lastMaterial.publishedAt,
	}, true, "", nil
}

func computePaperObservationSHA256(rec PaperObservationRecord) (string, error) {
	// Hash canonical content independent of finalization time. Bind sample drift
	// so two observations at the same fixed slot_clock over identical state yield
	// the exact same content_sha256.
	canonical := rec
	canonical.RecordedAt = ""
	canonical.ContentSHA256 = ""
	raw, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("paper observations: marshal canonical record: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (s *Service) finalizePaperObservation(rec PaperObservationRecord) (PaperObservationRecord, error) {
	digest, err := computePaperObservationSHA256(rec)
	if err != nil {
		return PaperObservationRecord{}, err
	}
	rec.ContentSHA256 = digest
	return rec, nil
}

func paperCanonicalDigest(stories []PaperStoryObservation) string {
	raw, _ := json.Marshal(stories)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func paperObservationID(kind string, slotClock time.Time) string {
	return kind + ":" + slotClock.UTC().Format(time.RFC3339Nano)
}

func parsePaperTimestamp(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid RFC3339 timestamp %q", raw)
}

func clampNonNegMS(d time.Duration) int64 {
	if d < 0 {
		return 0
	}
	return d.Milliseconds()
}
