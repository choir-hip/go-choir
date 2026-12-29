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
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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

	PaperScoreOverlayPresent        = "present"
	PaperScoreOverlayMissing        = "missing"
	PaperScoreOverlayUnconfigured   = "unconfigured"
	PaperScoreOverlayStale          = "stale"
	PaperScoreOverlayUnreadable     = "unreadable"
	PaperScoreOverlayFutureExcluded = "future_excluded"

	PaperAvailabilityFirstPublish   = "first_publish"
	PaperAvailabilityMaterialUpdate = "material_update"
	PaperAvailabilityMinorUpdate    = "minor_update"

	paperObsDefaultScanCap   = 2500
	paperObsLiveWindow       = 60 * time.Second
	paperObsGuestHTTPTimeout = 5 * time.Second
	paperObsMaxGuestBody     = 2 << 20
)

// ErrPaperObservationFutureClock is returned when a caller requests an
// observation at a slot_clock strictly after the service's current UTC clock.
var ErrPaperObservationFutureClock = errors.New("paper observations: slot_clock must not be in the future")

// PaperObservationScope pins which Paper computer and Autopaper owner
// allowlist produced an observation.
type PaperObservationScope struct {
	ComputerID string   `json:"computer_id,omitempty"`
	OwnerIDs   []string `json:"owner_ids,omitempty"`
}

// PaperObservationRecord is one append-only, fixed-clock observation persisted
// in the per-UTC-day JSONL ledger.
type PaperObservationRecord struct {
	Schema        string                   `json:"schema"`
	Kind          string                   `json:"kind"`
	ObservationID string                   `json:"observation_id"`
	SlotClock     string                   `json:"slot_clock"`
	RecordedAt    string                   `json:"recorded_at"`
	SlotDriftMS   int64                    `json:"slot_drift_ms"`
	WindowStart   string                   `json:"window_start,omitempty"`
	EditionID     string                   `json:"edition_id,omitempty"`
	Scope         PaperObservationScope    `json:"scope"`
	Edition       *PaperEditionObservation `json:"edition,omitempty"`
	Backlog       *PaperBacklogObservation `json:"backlog,omitempty"`
	ContentSHA256 string                   `json:"content_sha256"`
}

// PaperEditionObservation is the reproducible as-of snapshot of canonical
// Autopaper publication availability, front placement, original revision
// identities, and material-update timings at SlotClock. When Status is
// "unavailable", no incomplete or reconstructed unversioned edition is returned.
type PaperEditionObservation struct {
	Status                    string                   `json:"status"`
	UnavailableReason         string                   `json:"unavailable_reason,omitempty"`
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
	OpenWorkItems          *int     `json:"open_work_items,omitempty"`
	OpenWorkOldestAgeMS    *int64   `json:"open_work_oldest_age_ms,omitempty"`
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

	s.frontMu.RLock()
	for owner := range s.autopaperOwners {
		scope.OwnerIDs = append(scope.OwnerIDs, owner)
	}
	s.frontMu.RUnlock()
	sort.Strings(scope.OwnerIDs)
	return scope
}

func (s *Service) readPaperBacklog(ctx context.Context, observedAt time.Time) *PaperBacklogObservation {
	s.paperObs.mu.Lock()
	computerID := s.paperObs.computerID
	reader := s.paperObs.obligations
	s.paperObs.mu.Unlock()

	obs := &PaperBacklogObservation{
		ComputerID: computerID,
		ObservedAt: observedAt.UTC().Format(time.RFC3339Nano),
	}
	if reader == nil {
		obs.Status = PaperBacklogMissing
		obs.MissingReason = "obligations_reader_unconfigured"
		return obs
	}
	got, err := reader(ctx)
	if err != nil {
		obs.Status = PaperBacklogMissing
		obs.MissingReason = "obligations_fetch_failed: " + err.Error()
		return obs
	}
	return derivePaperBacklogObservation(observedAt, computerID, got)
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

	// Runs subsection: never fabricate 0 when missing or errored.
	runsKnown := !got.RunsMissing && !runsErr && got.Runs != nil
	runsPending := 0
	runsWaitKnown := false
	if runsKnown {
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
	} else {
		waitExact = false
		if runsErr {
			partialReasons = append(partialReasons, "runs_query_failed")
		} else {
			partialReasons = append(partialReasons, "runs_section_missing")
		}
	}

	// Open work items subsection: never fabricate 0 when missing or errored.
	if !got.WorkItemsMissing && !workItemsErr {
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

	// Actors subsection: never fabricate 0 when missing, errored, masked, or
	// truncated (even when a.Due == 0, because 1,000 older deferred rows can
	// hide due rows beyond the guest's LIMIT 1000 scan).
	actorsKnown := got.Actors != nil && !actorsErr
	actorsDepthKnown := actorsKnown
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
		actorDue = a.Due
		actorDef := a.Deferred
		inFlightCount := len(a.InFlight)
		obs.ActorDue = &actorDue
		obs.ActorDeferred = &actorDef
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
			actorsDepthKnown = false
			obs.ActorSamplesTruncated = true
			waitExact = false
			partialReasons = append(partialReasons, "actors_unprocessed_truncated")
		}

		if a.Due == 0 {
			if !a.Truncated {
				z := int64(0)
				obs.ActorOldestDueWaitMS = &z
				actorWaitKnown = true
				hasWait = true
			}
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
			samplesComplete := !a.Truncated && totalUnprocessed <= len(a.Samples)
			if !samplesComplete {
				obs.ActorSamplesTruncated = true
				waitExact = false
			}
			if !foundDue {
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
			} else {
				obs.ActorOldestDueWaitMS = &oldestDueMS
				if !a.Truncated {
					actorWaitKnown = true
					if !hasWait || oldestDueMS > maxWaitMS {
						maxWaitMS = oldestDueMS
						hasWait = true
					}
				}
				if !samplesComplete && !a.Truncated {
					partialReasons = append(partialReasons, "actor_samples_truncated")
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

	allDepthKnown := actorsDepthKnown && wakesKnown && runsKnown && !unknownGuestErr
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

	anyComponentObserved := obs.ActorDue != nil || obs.WakesUnprojected != nil || obs.RunsPending != nil || obs.OpenWorkItems != nil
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

// ObservePaperBacklogSample builds a fixed-clock backlog_sample record at
// slotClock without touching publications or triggering any model calls.
// Future slotClocks are refused.
func (s *Service) ObservePaperBacklogSample(ctx context.Context, slotClock time.Time) (PaperObservationRecord, error) {
	if s == nil {
		return PaperObservationRecord{}, fmt.Errorf("platform service unavailable")
	}
	slotClock = slotClock.UTC()
	recordedAt := s.paperObsNow()
	if slotClock.After(recordedAt) {
		return PaperObservationRecord{}, fmt.Errorf("%w: slot_clock %s > now %s", ErrPaperObservationFutureClock, slotClock.Format(time.RFC3339), recordedAt.Format(time.RFC3339Nano))
	}
	backlog := s.readPaperBacklog(ctx, slotClock)
	return s.finalizePaperObservation(PaperObservationRecord{
		Schema:        PaperObservationSchema,
		Kind:          PaperObservationKindBacklogSample,
		ObservationID: paperObservationID(PaperObservationKindBacklogSample, slotClock),
		SlotClock:     slotClock.Format(time.RFC3339),
		RecordedAt:    recordedAt.Format(time.RFC3339Nano),
		SlotDriftMS:   recordedAt.Sub(slotClock).Milliseconds(),
		Scope:         s.paperObsScope(),
		Backlog:       backlog,
	})
}

// ObservePaperEditionCutoff builds a reproducible fixed-clock edition_cutoff
// observation strictly as of slotClock (no future leakage). Future clocks are
// refused; historical clocks older than paperObsLiveWindow explicitly return
// edition.status="unavailable" instead of reconstructing unversioned live
// choir.publication history.
func (s *Service) ObservePaperEditionCutoff(ctx context.Context, slotClock, windowStart time.Time, prevCanonicalDigest string, includeLiveBacklog bool) (PaperObservationRecord, error) {
	if s == nil {
		return PaperObservationRecord{}, fmt.Errorf("platform service unavailable")
	}
	slotClock = slotClock.UTC()
	recordedAt := s.paperObsNow()
	if slotClock.After(recordedAt) {
		return PaperObservationRecord{}, fmt.Errorf("%w: slot_clock %s > now %s", ErrPaperObservationFutureClock, slotClock.Format(time.RFC3339), recordedAt.Format(time.RFC3339Nano))
	}
	var backlog *PaperBacklogObservation
	if includeLiveBacklog {
		backlog = s.readPaperBacklog(ctx, slotClock)
	} else {
		backlog = &PaperBacklogObservation{
			Status:        PaperBacklogMissing,
			MissingReason: "historical_clock_no_live_backlog",
			ComputerID:    s.paperObsScope().ComputerID,
			ObservedAt:    slotClock.Format(time.RFC3339Nano),
		}
	}
	return s.observePaperEditionCutoffWithBacklog(ctx, slotClock, windowStart, prevCanonicalDigest, backlog)
}

func (s *Service) observePaperEditionCutoffWithBacklog(ctx context.Context, slotClock, windowStart time.Time, prevCanonicalDigest string, backlog *PaperBacklogObservation) (PaperObservationRecord, error) {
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
	recordedAt := s.paperObsNow()
	if slotClock.After(recordedAt) {
		return PaperObservationRecord{}, fmt.Errorf("%w: slot_clock %s > now %s", ErrPaperObservationFutureClock, slotClock.Format(time.RFC3339), recordedAt.Format(time.RFC3339Nano))
	}

	var edition *PaperEditionObservation
	var err error
	if recordedAt.Sub(slotClock) > paperObsLiveWindow {
		// Prefer explicit unavailable over reconstructing unversioned live
		// choir.publication metadata (state, tombstone, route, owner, mode) and
		// overwritten scores.json history.
		edition = unavailablePaperEdition(frontRenderCanonicalLimit, "historical_unversioned_history_unavailable")
	} else {
		edition, err = s.buildPaperEditionAsOf(ctx, og, slotClock, windowStart, prevCanonicalDigest, frontRenderCanonicalLimit)
		if err != nil {
			return PaperObservationRecord{}, err
		}
	}

	rec := PaperObservationRecord{
		Schema:        PaperObservationSchema,
		Kind:          PaperObservationKindEditionCutoff,
		ObservationID: paperObservationID(PaperObservationKindEditionCutoff, slotClock),
		SlotClock:     slotClock.Format(time.RFC3339),
		RecordedAt:    recordedAt.Format(time.RFC3339Nano),
		SlotDriftMS:   recordedAt.Sub(slotClock).Milliseconds(),
		EditionID:     "edition-" + slotClock.Format("20060102T1504Z"),
		Scope:         s.paperObsScope(),
		Edition:       edition,
		Backlog:       backlog,
	}
	if !windowStart.IsZero() {
		rec.WindowStart = windowStart.Format(time.RFC3339)
	}
	return s.finalizePaperObservation(rec)
}

func unavailablePaperEdition(limit int, reason string) *PaperEditionObservation {
	return &PaperEditionObservation{
		Status:             PaperEditionUnavailable,
		UnavailableReason:  reason,
		CanonicalLimit:     limit,
		Stories:            []PaperStoryObservation{},
		AvailabilityEvents: []PaperAvailabilityEvent{},
	}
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

func (s *Service) paperPublicationBatchAt(ctx context.Context, slotClock time.Time, after *frontCursor, n int) (out []frontPublicationRow, err error) {
	done := s.store.retrievalTimer(retrievalFrontPublication)
	shape := ""
	defer func() { done(shape, len(out), err) }()

	anchor := slotClock.UTC()
	if after != nil {
		anchor = time.Unix(after.UpdatedAt, 0).UTC()
	}
	var owners []string
	s.frontMu.RLock()
	for owner := range s.autopaperOwners {
		owners = append(owners, owner)
	}
	s.frontMu.RUnlock()
	sort.Strings(owners)

	shape, err = readNewestWindows(ctx, anchor, n, func(w newestWindow, want int) (int, error) {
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

		rows, err := s.store.corpus().QueryContext(ctx, query, args...)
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

func (s *Service) buildPaperEditionAsOf(ctx context.Context, og *ObjectGraphStore, slotClock, windowStart time.Time, prevCanonicalDigest string, limit int) (*PaperEditionObservation, error) {
	if limit <= 0 || limit > frontMaxLimit {
		limit = frontRenderCanonicalLimit
	}
	scanCap := s.paperObsScanCap
	if scanCap <= 0 {
		scanCap = paperObsDefaultScanCap
	}
	scoreSnap := s.frontImportance.snapshotAt(slotClock)

	var candidates []paperStoryCandidate
	var after *frontCursor
	scanned := 0
	complete := false
	const batchSize = 100

	for scanned < scanCap {
		want := batchSize
		if left := scanCap - scanned; want > left {
			want = left
		}
		batch, err := s.paperPublicationBatchAt(ctx, slotClock, after, want)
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
			cand, ok, err := s.observePublicationAsOf(ctx, og, pub, slotClock, windowStart, scoreSnap)
			if err != nil {
				return nil, err
			}
			if ok {
				candidates = append(candidates, cand)
			}
		}
		// Because og_objects.updated_at is monotonically non-decreasing across
		// versions (minor updates hold it when front_updated_at is set, material
		// updates and legacy updates raise it), once we hold at least `limit`
		// valid candidates whose limit-th newest frontUpdatedAt is strictly
		// newer than the last scanned row's updated_at, no older row can enter
		// the top `limit` at slotClock.
		if len(candidates) >= limit && after != nil {
			sortPaperCandidates(candidates)
			cutoffTime := candidates[limit-1].frontUpdatedAt
			cursorTime := time.Unix(after.UpdatedAt, int64(after.Nanos)).UTC()
			if cursorTime.Before(cutoffTime) {
				complete = true
				break
			}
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

	// Collect ALL Autopaper availability events in (windowStart, slotClock]
	// across the entire corpus (including off-top-60 minor updates and >60
	// publications) BEFORE truncating candidates to the top-60 front page.
	events, eventsComplete, err := s.collectPaperAvailabilityEvents(ctx, og, slotClock, windowStart, scanCap)
	if err != nil {
		return nil, err
	}
	if !eventsComplete {
		return unavailablePaperEdition(limit, "edition_events_scan_incomplete"), nil
	}

	sortPaperCandidates(candidates)
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}

	// Rank with the exact canonical front ranker (frontrank.RankScored), using
	// FrontUpdatedAt (which matches ListFrontStories' front_updated_at / legacy
	// published_at fallback parity).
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

	return &PaperEditionObservation{
		Status:                    PaperEditionObserved,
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

func sortPaperCandidates(candidates []paperStoryCandidate) {
	sort.SliceStable(candidates, func(i, j int) bool {
		if !candidates[i].frontUpdatedAt.Equal(candidates[j].frontUpdatedAt) {
			return candidates[i].frontUpdatedAt.After(candidates[j].frontUpdatedAt)
		}
		return candidates[i].obs.PublicationCanonicalID > candidates[j].obs.PublicationCanonicalID
	})
}

// collectPaperAvailabilityEvents queries immutable choir.publication_version
// rows published in (windowStart, slotClock] directly so off-top-60 minor
// updates and >60 publications in an interval are never dropped by top-60 front
// truncation. Fails closed (complete=false) if the scan hits scanCap.
func (s *Service) collectPaperAvailabilityEvents(ctx context.Context, og *ObjectGraphStore, slotClock, windowStart time.Time, scanCap int) ([]PaperAvailabilityEvent, bool, error) {
	if windowStart.IsZero() || !slotClock.After(windowStart) {
		return []PaperAvailabilityEvent{}, true, nil
	}
	var owners []string
	s.frontMu.RLock()
	for owner := range s.autopaperOwners {
		owners = append(owners, owner)
	}
	s.frontMu.RUnlock()
	sort.Strings(owners)

	query := `SELECT canonical_id, owner_id, metadata, created_at FROM og_objects
		WHERE object_kind = 'choir.publication_version' AND tombstone = FALSE`
	var args []any
	if len(owners) > 0 {
		placeholders := make([]string, len(owners))
		for i, o := range owners {
			placeholders[i] = "?"
			args = append(args, o)
		}
		query += ` AND owner_id IN (` + strings.Join(placeholders, ",") + `)`
	}
	// Pad SQL bounds by 1s to tolerate sub-second DATETIME truncation, then
	// enforce strict (windowStart, slotClock] on metadata.published_at below.
	query += ` AND updated_at > ? AND updated_at <= ? ORDER BY updated_at ASC, canonical_id ASC LIMIT ?`
	args = append(args, windowStart.UTC().Add(-time.Second), slotClock.UTC().Add(time.Second), scanCap+1)

	rows, err := s.store.corpus().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("paper observations: query interval versions: %w", err)
	}
	defer rows.Close()

	type rawVersionRow struct {
		canonicalID string
		ownerID     string
		metadata    json.RawMessage
		createdAt   time.Time
	}
	var rawRows []rawVersionRow
	for rows.Next() {
		var r rawVersionRow
		var metaStr string
		if err := rows.Scan(&r.canonicalID, &r.ownerID, &metaStr, &r.createdAt); err != nil {
			return nil, false, fmt.Errorf("paper observations: scan interval version: %w", err)
		}
		r.metadata = json.RawMessage(metaStr)
		r.createdAt = r.createdAt.UTC()
		rawRows = append(rawRows, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("paper observations: iterate interval versions: %w", err)
	}
	if len(rawRows) > scanCap {
		return nil, false, nil
	}

	type pubStateCache struct {
		ok      bool
		pubID   string
		avail   []versionWithTime
		checked bool
	}
	pubCache := map[string]*pubStateCache{}
	seenVer := map[string]bool{}
	events := make([]PaperAvailabilityEvent, 0)

	for _, rv := range rawRows {
		var vMeta versionMetadata
		if err := json.Unmarshal(rv.metadata, &vMeta); err != nil {
			continue
		}
		pubAt, perr := parsePaperTimestamp(vMeta.PublishedAt)
		if perr != nil {
			pubAt = rv.createdAt
		}
		if !pubAt.After(windowStart) || pubAt.After(slotClock) {
			continue
		}
		if strings.TrimSpace(vMeta.PublicationVersionID) == "" || seenVer[vMeta.PublicationVersionID] {
			continue
		}
		ident, err := publicationIdentityFor(rv.ownerID, vMeta.SourceDocID)
		if err != nil {
			continue
		}
		cached, exists := pubCache[ident.CanonicalID]
		if !exists {
			cached = &pubStateCache{}
			pubCache[ident.CanonicalID] = cached
			pubObj, gerr := og.GetObject(ctx, ident.CanonicalID)
			if gerr != nil || pubObj.Tombstone {
				continue
			}
			var pMeta frontPublicationMeta
			if uerr := json.Unmarshal(pubObj.Metadata, &pMeta); uerr != nil || pMeta.State != "published" || !s.isAutopaperStory(pMeta) {
				continue
			}
			versions, verr := publishedVersions(ctx, og, ident.CanonicalID)
			if verr != nil || len(versions) == 0 {
				continue
			}
			avail := make([]versionWithTime, 0, len(versions))
			for _, v := range versions {
				vo, oerr := og.GetObject(ctx, v.CanonicalID)
				if oerr != nil {
					continue
				}
				vm, derr := decodeVersionMetadata(vo)
				if derr != nil {
					continue
				}
				vpAt, terr := parsePaperTimestamp(vm.PublishedAt)
				if terr != nil {
					vpAt = vo.CreatedAt.UTC()
				}
				if vpAt.After(slotClock) {
					continue
				}
				avail = append(avail, versionWithTime{canonicalID: v.CanonicalID, revision: v.Revision, meta: vm, publishedAt: vpAt})
			}
			if len(avail) == 0 {
				continue
			}
			cached.ok = true
			cached.pubID = firstNonEmpty(pMeta.PublicationID, vMeta.PublicationID)
			cached.avail = avail
		}
		if !cached.ok {
			continue
		}
		// Check public access policy on this version's manifest.
		manifest, merr := s.frontManifest(ctx, og, rv.canonicalID)
		if merr != nil || !publicationAccessPolicyAllowsPublicRoute(manifest.AccessPolicy) {
			continue
		}
		// Locate this version inside cached.avail to compute exact kind and deltas.
		var prevMaterialAt time.Time
		first := cached.avail[0]
		for i, av := range cached.avail {
			isMinor := i > 0 && av.meta.MinorUpdate
			if av.meta.PublicationVersionID == vMeta.PublicationVersionID {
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
				}
				if i > 0 {
					dPrev := clampNonNegMS(av.publishedAt.Sub(cached.avail[i-1].publishedAt))
					dMat := clampNonNegMS(av.publishedAt.Sub(prevMaterialAt))
					dFirst := clampNonNegMS(av.publishedAt.Sub(first.publishedAt))
					ev.SincePreviousVersionMS = &dPrev
					ev.SincePreviousMaterialMS = &dMat
					ev.SinceFirstPublishMS = &dFirst
				}
				events = append(events, ev)
				seenVer[av.meta.PublicationVersionID] = true
				break
			}
			if i == 0 || !isMinor {
				prevMaterialAt = av.publishedAt
			}
		}
	}

	sort.Slice(events, func(i, j int) bool {
		if events[i].PublishedAt != events[j].PublishedAt {
			return events[i].PublishedAt < events[j].PublishedAt
		}
		if events[i].PublicationID != events[j].PublicationID {
			return events[i].PublicationID < events[j].PublicationID
		}
		return events[i].Revision < events[j].Revision
	})
	return events, true, nil
}

func (s *Service) observePublicationAsOf(ctx context.Context, og *ObjectGraphStore, pub frontPublicationRow, slotClock, windowStart time.Time, scoreSnap frontImportanceSnapshot) (paperStoryCandidate, bool, error) {
	var meta frontPublicationMeta
	if err := json.Unmarshal(pub.Metadata, &meta); err != nil {
		return paperStoryCandidate{}, false, nil
	}
	if strings.TrimSpace(meta.RoutePath) == "" {
		return paperStoryCandidate{}, false, nil
	}
	if !s.isAutopaperStory(meta) {
		return paperStoryCandidate{}, false, nil
	}
	if meta.State != "published" {
		// Fail closed: do not reconstruct unversioned publication state
		// (merges, yanks, tombstones) from mutable choir.publication metadata.
		return paperStoryCandidate{}, false, nil
	}

	versions, err := publishedVersions(ctx, og, pub.CanonicalID)
	if err != nil {
		return paperStoryCandidate{}, false, fmt.Errorf("paper observations: list versions of %s: %w", pub.CanonicalID, err)
	}
	if len(versions) == 0 {
		return paperStoryCandidate{}, false, nil
	}

	avail := make([]versionWithTime, 0, len(versions))
	for _, v := range versions {
		vObj, err := og.GetObject(ctx, v.CanonicalID)
		if err != nil {
			if errors.Is(err, objectgraph.ErrNotFound) {
				continue
			}
			return paperStoryCandidate{}, false, fmt.Errorf("paper observations: get v%d of %s: %w", v.Revision, pub.CanonicalID, err)
		}
		vMeta, err := decodeVersionMetadata(vObj)
		if err != nil {
			return paperStoryCandidate{}, false, fmt.Errorf("paper observations: %w", err)
		}
		pubAt, perr := parsePaperTimestamp(vMeta.PublishedAt)
		if perr != nil {
			pubAt = vObj.CreatedAt.UTC()
		}
		if pubAt.After(slotClock) {
			// Strict no future leakage: skip versions published after slotClock.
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
		return paperStoryCandidate{}, false, nil
	}

	latest := avail[len(avail)-1]
	manifest, err := s.frontManifest(ctx, og, latest.canonicalID)
	if err != nil {
		return paperStoryCandidate{}, false, err
	}
	if !publicationAccessPolicyAllowsPublicRoute(manifest.AccessPolicy) {
		return paperStoryCandidate{}, false, nil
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

	// FrontUpdatedAt preserves exact parity with publication_front.go:frontRow:
	// modern publications with front_updated_at hold lastMaterial across minor
	// updates; legacy publications without front_updated_at fall back to the
	// latest version's published_at (then pub.UpdatedAt if unparsable).
	frontUpdatedAt := lastMaterial.publishedAt
	if strings.TrimSpace(meta.FrontUpdatedAt) == "" {
		frontUpdatedAt = latest.publishedAt
		if frontUpdatedAt.IsZero() {
			frontUpdatedAt = pub.UpdatedAt.UTC()
		}
	}

	// Title and route come from the version's immutable manifest/metadata so
	// later mutations do not leak into the observed version.
	title := strings.TrimSpace(manifest.Title)
	if title == "" {
		title = strings.TrimSpace(meta.Title)
	}
	bare := normalizePublicationRoutePath(firstNonEmpty(latest.meta.RoutePath, meta.RoutePath))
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
				if perr != nil || rowAt.After(slotClock) {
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
	}, true, nil
}

func computePaperObservationSHA256(rec PaperObservationRecord) (string, error) {
	// Hash canonical content independent of wall-clock recorded_at / slot_drift_ms
	// so two observations at the same fixed slot_clock over identical state yield
	// the exact same content_sha256.
	canonical := rec
	canonical.RecordedAt = ""
	canonical.SlotDriftMS = 0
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
	return kind + ":" + slotClock.UTC().Format(time.RFC3339)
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
