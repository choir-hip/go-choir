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
//   - Guest backlog and queue-age observations read the existing read-only
//     GET /api/runtime/obligations endpoint on the Paper computer via vmctl's
//     non-waking LookupComputerByIDContext ONLY when state == "active" and
//     computer_url != "". Stopped/hibernated computers are never woken and
//     zero model calls are made.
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
	paperObsGuestHTTPTimeout = 5 * time.Second
	paperObsMaxGuestBody     = 2 << 20
)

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
// identities, and material-update timings at SlotClock.
type PaperEditionObservation struct {
	CanonicalLimit            int                      `json:"canonical_limit"`
	CanonicalStoryCount       int                      `json:"canonical_story_count"`
	CanonicalDigest           string                   `json:"canonical_digest"`
	RankRule                  string                   `json:"rank_rule"`
	ScoreOverlayStatus        string                   `json:"score_overlay_status"`
	ScoreOverlayAt            string                   `json:"score_overlay_at,omitempty"`
	QuietInterval             bool                     `json:"quiet_interval"`
	EditionUnchanged          *bool                    `json:"edition_unchanged,omitempty"`
	NewPublicationsInInterval int                      `json:"new_publications_in_interval"`
	MaterialUpdatesInInterval int                      `json:"material_updates_in_interval"`
	MinorUpdatesInInterval    int                      `json:"minor_updates_in_interval"`
	ScanTruncated             bool                     `json:"scan_truncated,omitempty"`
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
	ComputerID      string
	ComputerState   string
	MissingReason   string
	GeneratedAt     time.Time
	RestartKind     string
	Wakes           PaperGuestWakeObligations
	Runs            map[string]int
	OldestRun       map[string]time.Time
	OpenWorkItems   int
	OldestWorkItem  time.Time
	Actors          *PaperGuestActorObligations
	ProviderWaitCnt int
	Errors          []string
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
	fileMu      sync.Mutex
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
	if len(got.Errors) > 0 {
		obs.GuestErrors = append([]string(nil), got.Errors...)
	}

	wakesUnproj := got.Wakes.Unprojected
	wakesRetry := got.Wakes.Retrying
	wakesExh := got.Wakes.Exhausted
	obs.WakesUnprojected = &wakesUnproj
	obs.WakesRetrying = &wakesRetry
	obs.WakesExhausted = &wakesExh

	runsPending := got.Runs["pending"]
	runsRunning := got.Runs["running"]
	runsPassivated := got.Runs["passivated"]
	obs.RunsPending = &runsPending
	obs.RunsRunning = &runsRunning
	obs.RunsPassivated = &runsPassivated

	openWork := got.OpenWorkItems
	obs.OpenWorkItems = &openWork
	provWaits := got.ProviderWaitCnt
	obs.ProviderWaitCount = &provWaits

	var partialReasons []string
	var maxWaitMS int64
	hasWait := false
	waitExact := true

	if wakesUnproj == 0 {
		z := int64(0)
		obs.WakesOldestAgeMS = &z
		hasWait = true
	} else if !got.Wakes.OldestUnprojected.IsZero() {
		w := clampNonNegMS(refTime.Sub(got.Wakes.OldestUnprojected.UTC()))
		obs.WakesOldestAgeMS = &w
		if !hasWait || w > maxWaitMS {
			maxWaitMS = w
			hasWait = true
		}
	} else {
		waitExact = false
		partialReasons = append(partialReasons, "wakes_oldest_timestamp_missing")
	}

	if runsPending == 0 {
		z := int64(0)
		obs.RunsOldestPendingAgeMS = &z
		hasWait = true
	} else if oldest, ok := got.OldestRun["pending"]; ok && !oldest.IsZero() {
		w := clampNonNegMS(refTime.Sub(oldest.UTC()))
		obs.RunsOldestPendingAgeMS = &w
		if !hasWait || w > maxWaitMS {
			maxWaitMS = w
			hasWait = true
		}
	} else {
		waitExact = false
		partialReasons = append(partialReasons, "runs_oldest_pending_missing")
	}

	if openWork == 0 {
		z := int64(0)
		obs.OpenWorkOldestAgeMS = &z
	} else if !got.OldestWorkItem.IsZero() {
		w := clampNonNegMS(refTime.Sub(got.OldestWorkItem.UTC()))
		obs.OpenWorkOldestAgeMS = &w
	}

	actorDue := 0
	actorWaitMasked := false
	if got.Actors == nil {
		waitExact = false
		actorWaitMasked = true
		partialReasons = append(partialReasons, "actors_section_missing")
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
			for _, inf := range a.InFlight {
				var age int64
				if !inf.StartedAt.IsZero() {
					age = clampNonNegMS(refTime.Sub(inf.StartedAt.UTC()))
				} else if inf.AgeSeconds > 0 {
					age = int64(inf.AgeSeconds) * 1000
				}
				if age > maxInFlight {
					maxInFlight = age
				}
			}
			obs.ActorMaxInFlightAgeMS = &maxInFlight
		}

		if a.Due == 0 {
			z := int64(0)
			obs.ActorOldestDueWaitMS = &z
			hasWait = true
		} else {
			foundDue := false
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
				actorWaitMasked = true
				obs.ActorSamplesTruncated = true
				waitExact = false
				partialReasons = append(partialReasons, "actor_due_wait_masked_by_deferred_samples")
			} else {
				obs.ActorOldestDueWaitMS = &oldestDueMS
				if !hasWait || oldestDueMS > maxWaitMS {
					maxWaitMS = oldestDueMS
					hasWait = true
				}
				if !samplesComplete {
					partialReasons = append(partialReasons, "actor_samples_truncated")
				}
			}
		}
	}

	if got.Actors != nil {
		depth := actorDue + wakesUnproj + runsPending
		obs.QueueDepth = &depth
	}
	if len(got.Errors) > 0 {
		waitExact = false
		partialReasons = append(partialReasons, "guest_obligations_errors")
	}
	if !actorWaitMasked && hasWait {
		w := maxWaitMS
		obs.QueueWaitMS = &w
	}
	obs.QueueWaitExact = waitExact && !actorWaitMasked

	switch {
	case obs.QueueDepth == nil && obs.QueueWaitMS == nil:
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

// NewHostPaperObligationsReader constructs a read-only host obligations reader
// backed by vmctl's non-waking LookupComputerByIDContext and the Paper guest's
// GET /api/runtime/obligations endpoint. It never calls vmctl.Resolve and never
// wakes a stopped or hibernated computer.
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
			Wakes struct {
				Unprojected       int    `json:"unprojected"`
				Retrying          int    `json:"retrying"`
				Exhausted         int    `json:"exhausted"`
				OldestUnprojected string `json:"oldest_unprojected_at"`
			} `json:"wakes"`
			Runs      map[string]int    `json:"runs"`
			OldestRun map[string]string `json:"oldest_run_at"`
			WorkItems struct {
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
			ComputerID:      firstNonEmpty(strings.TrimSpace(wire.ComputerID), computerID),
			ComputerState:   state,
			GeneratedAt:     wire.GeneratedAt.UTC(),
			RestartKind:     wire.Restart.Kind,
			Runs:            wire.Runs,
			OldestRun:       map[string]time.Time{},
			OpenWorkItems:   wire.WorkItems.Count,
			ProviderWaitCnt: len(wire.ProviderWaits),
			Errors:          wire.Errors,
			Wakes: PaperGuestWakeObligations{
				Unprojected: wire.Wakes.Unprojected,
				Retrying:    wire.Wakes.Retrying,
				Exhausted:   wire.Wakes.Exhausted,
			},
		}
		if t, err := parsePaperTimestamp(wire.Wakes.OldestUnprojected); err == nil {
			out.Wakes.OldestUnprojected = t
		}
		for st, raw := range wire.OldestRun {
			if t, err := parsePaperTimestamp(raw); err == nil {
				out.OldestRun[st] = t
			}
		}
		if t, err := parsePaperTimestamp(wire.WorkItems.Oldest); err == nil {
			out.OldestWorkItem = t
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
func (s *Service) ObservePaperBacklogSample(ctx context.Context, slotClock time.Time) (PaperObservationRecord, error) {
	if s == nil {
		return PaperObservationRecord{}, fmt.Errorf("platform service unavailable")
	}
	slotClock = slotClock.UTC()
	recordedAt := s.paperObsNow()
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
// observation strictly as of slotClock (no future leakage). When
// includeLiveBacklog is false (historical/point-in-time reads), backlog is
// recorded explicitly as missing ("historical_clock_no_live_backlog") rather
// than fabricated.
func (s *Service) ObservePaperEditionCutoff(ctx context.Context, slotClock, windowStart time.Time, prevCanonicalDigest string, includeLiveBacklog bool) (PaperObservationRecord, error) {
	var backlog *PaperBacklogObservation
	if includeLiveBacklog {
		backlog = s.readPaperBacklog(ctx, slotClock.UTC())
	} else {
		backlog = &PaperBacklogObservation{
			Status:        PaperBacklogMissing,
			MissingReason: "historical_clock_no_live_backlog",
			ComputerID:    s.paperObsScope().ComputerID,
			ObservedAt:    slotClock.UTC().Format(time.RFC3339Nano),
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

	edition, err := s.buildPaperEditionAsOf(ctx, og, slotClock, windowStart, prevCanonicalDigest, frontRenderCanonicalLimit)
	if err != nil {
		return PaperObservationRecord{}, err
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

type paperStoryCandidate struct {
	obs                PaperStoryObservation
	lastMaterialAt     time.Time
	latestManifestProm *float64
	availabilityEvents []PaperAvailabilityEvent
}

type versionWithTime struct {
	canonicalID string
	revision    int
	meta        versionMetadata
	publishedAt time.Time
}

func (s *Service) buildPaperEditionAsOf(ctx context.Context, og *ObjectGraphStore, slotClock, windowStart time.Time, prevCanonicalDigest string, limit int) (*PaperEditionObservation, error) {
	if limit <= 0 || limit > frontMaxLimit {
		limit = frontRenderCanonicalLimit
	}
	scoreSnap := s.frontImportance.snapshotAt(slotClock)

	var candidates []paperStoryCandidate
	var after *frontCursor
	scanned := 0
	scanTruncated := false
	const batchSize = 100

	for scanned < paperObsDefaultScanCap {
		want := batchSize
		if left := paperObsDefaultScanCap - scanned; want > left {
			want = left
		}
		batch, err := s.frontPublicationBatch(ctx, after, want)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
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
		// versions (minor updates hold it, material updates raise it), once we
		// hold at least `limit` valid candidates whose limit-th newest
		// last_material_updated_at is strictly newer than the last scanned
		// row's updated_at, no older row can enter the top `limit` at slotClock.
		if len(candidates) >= limit && after != nil {
			sortPaperCandidates(candidates)
			cutoffTime := candidates[limit-1].lastMaterialAt
			cursorTime := time.Unix(after.UpdatedAt, int64(after.Nanos)).UTC()
			if cursorTime.Before(cutoffTime) {
				break
			}
		}
		if len(batch) < want {
			break
		}
	}
	if scanned >= paperObsDefaultScanCap {
		scanTruncated = true
	}

	sortPaperCandidates(candidates)
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}

	// Rank with the exact canonical front ranker (frontrank.RankScored).
	rankRows := make([]frontrank.Row, len(candidates))
	byPubID := make(map[string]paperStoryCandidate, len(candidates))
	for i, c := range candidates {
		byPubID[c.obs.PublicationID] = c
		r := frontrank.Row{
			PublicationID:  c.obs.PublicationID,
			Title:          c.obs.Title,
			UpdatedAt:      c.obs.LastMaterialUpdatedAt,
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
	events := make([]PaperAvailabilityEvent, 0)
	newCount, matCount, minorCount := 0, 0, 0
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
		for _, ev := range c.availabilityEvents {
			events = append(events, ev)
			switch ev.Kind {
			case PaperAvailabilityFirstPublish:
				newCount++
			case PaperAvailabilityMaterialUpdate:
				matCount++
			case PaperAvailabilityMinorUpdate:
				minorCount++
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

	canonDigest := paperCanonicalDigest(stories)
	var unchanged *bool
	if strings.TrimSpace(prevCanonicalDigest) != "" {
		v := canonDigest == strings.TrimSpace(prevCanonicalDigest)
		unchanged = &v
	}

	return &PaperEditionObservation{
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
		ScanTruncated:             scanTruncated,
		Stories:                   stories,
		AvailabilityEvents:        events,
	}, nil
}

func sortPaperCandidates(candidates []paperStoryCandidate) {
	sort.SliceStable(candidates, func(i, j int) bool {
		if !candidates[i].lastMaterialAt.Equal(candidates[j].lastMaterialAt) {
			return candidates[i].lastMaterialAt.After(candidates[j].lastMaterialAt)
		}
		return candidates[i].obs.PublicationCanonicalID > candidates[j].obs.PublicationCanonicalID
	})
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
	switch meta.State {
	case "published":
		// active at live state; version clock check below enforces slotClock.
	case "merged":
		// Fail closed unless prior_state was published and merged_at is a valid
		// timestamp strictly after slotClock.
		if meta.PriorState != "published" || strings.TrimSpace(meta.MergedAt) == "" {
			return paperStoryCandidate{}, false, nil
		}
		mergedAt, err := parsePaperTimestamp(meta.MergedAt)
		if err != nil || !mergedAt.After(slotClock) {
			return paperStoryCandidate{}, false, nil
		}
	default:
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
	var events []PaperAvailabilityEvent
	var prevMaterialAt time.Time
	for i, v := range avail {
		isMinor := i > 0 && v.meta.MinorUpdate
		var kind string
		if i == 0 {
			kind = PaperAvailabilityFirstPublish
			materialCount++
			lastMaterial = v
		} else if isMinor {
			kind = PaperAvailabilityMinorUpdate
			minorCount++
		} else {
			kind = PaperAvailabilityMaterialUpdate
			materialCount++
			lastMaterial = v
		}
		if !windowStart.IsZero() && v.publishedAt.After(windowStart) {
			ev := PaperAvailabilityEvent{
				PublicationID:        firstNonEmpty(meta.PublicationID, v.meta.PublicationID),
				PublicationVersionID: v.meta.PublicationVersionID,
				Revision:             v.revision,
				SourceDocID:          v.meta.SourceDocID,
				SourceRevisionID:     v.meta.SourceRevisionID,
				ManifestHash:         v.meta.ManifestHash,
				SupersedesVersionID:  v.meta.SupersedesVersionID,
				PublishedAt:          v.publishedAt.Format(time.RFC3339Nano),
				Kind:                 kind,
				MinorUpdate:          isMinor,
			}
			if i > 0 {
				dPrev := clampNonNegMS(v.publishedAt.Sub(avail[i-1].publishedAt))
				dMat := clampNonNegMS(v.publishedAt.Sub(prevMaterialAt))
				dFirst := clampNonNegMS(v.publishedAt.Sub(first.publishedAt))
				ev.SincePreviousVersionMS = &dPrev
				ev.SincePreviousMaterialMS = &dMat
				ev.SinceFirstPublishMS = &dFirst
			}
			events = append(events, ev)
		}
		if i == 0 || !isMinor {
			prevMaterialAt = v.publishedAt
		}
	}

	// Title comes from the version's immutable manifest so later headline edits
	// never leak backwards into earlier cutoffs.
	title := strings.TrimSpace(manifest.Title)
	if title == "" {
		title = strings.TrimSpace(meta.Title)
	}
	bare := normalizePublicationRoutePath(meta.RoutePath)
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
		obs:                obs,
		lastMaterialAt:     lastMaterial.publishedAt,
		availabilityEvents: events,
	}, true, nil
}

func (s *Service) finalizePaperObservation(rec PaperObservationRecord) (PaperObservationRecord, error) {
	// Hash canonical content independent of wall-clock recorded_at / slot_drift_ms
	// so two observations at the same fixed slot_clock over identical state yield
	// the exact same content_sha256.
	canonical := rec
	canonical.RecordedAt = ""
	canonical.SlotDriftMS = 0
	canonical.ContentSHA256 = ""
	raw, err := json.Marshal(canonical)
	if err != nil {
		return PaperObservationRecord{}, fmt.Errorf("paper observations: marshal canonical record: %w", err)
	}
	sum := sha256.Sum256(raw)
	rec.ContentSHA256 = hex.EncodeToString(sum[:])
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
