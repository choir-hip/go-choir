package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// ogKindWMCISchedule is the durable crash-safe poll & settlement schedule for
// the Choir software (lane-CI) beat (K9 Station WM3b). It follows the same
// Law L6 / AGENTS.md Restarts discipline as choir.source_schedule:
//   - Standing schedule survives restarts; in-flight occurrence does not.
//   - A crash boot closes an in-flight tick as interrupted_by_restart, bumps
//     Generation, and closes the schedule after WMCIScheduleCrashLoopLimit (2)
//     consecutive crash boots with a tick in flight.
//   - A planned restart resumes at most once via durable marker.
const ogKindWMCISchedule = objectgraph.ObjectKind("choir.wm_ci_schedule")

const (
	WMCIScheduleActive               = "active"
	WMCIScheduleStopped              = "stopped"
	WMCIScheduleInterruptedByRestart = "interrupted_by_restart"

	WMCIPollInterruptedByRestart = "interrupted_by_restart"
	WMCIScheduleCrashLoopLimit   = 2
	WMCIPollUsageLimit           = 24
	DefaultWMCIScheduleID        = "lane-ci"
)

// WMCIPollUsage records one wm_ci_due tick's outcome and counts.
type WMCIPollUsage struct {
	At              time.Time `json:"at"`
	Status          string    `json:"status"`
	RunsObserved    int       `json:"runs_observed"`
	QueuedRecorded  int       `json:"queued_recorded"`
	ForecastsIssued int       `json:"forecasts_issued"`
	CompletedSaved  int       `json:"completed_saved"`
	Settled         int       `json:"settled"`
	ScoresRecorded  int       `json:"scores_recorded"`
	LessonsWritten  int       `json:"lessons_written"`
	DurationMS      int64     `json:"duration_ms"`
	Error           string    `json:"error,omitempty"`
}

// WMCIPollTotals tracks cumulative counters for a lane-CI beat schedule.
type WMCIPollTotals struct {
	Polls           int `json:"polls"`
	Errors          int `json:"errors"`
	QueuedRecorded  int `json:"queued_recorded"`
	ForecastsIssued int `json:"forecasts_issued"`
	CompletedSaved  int `json:"completed_saved"`
	Settled         int `json:"settled"`
	ScoresRecorded  int `json:"scores_recorded"`
	LessonsWritten  int `json:"lessons_written"`
}

// WMCISchedule is the persisted durable schedule state for one computer's
// lane-CI poll and settlement loop.
type WMCISchedule struct {
	OwnerID                 string          `json:"owner_id"`
	ComputerID              string          `json:"computer_id"`
	ScheduleID              string          `json:"schedule_id"`
	IntervalSeconds         int64           `json:"interval_seconds"`
	State                   string          `json:"state"`
	StateReason             string          `json:"state_reason,omitempty"`
	Generation              int64           `json:"generation"`
	NextDue                 time.Time       `json:"next_due,omitempty"`
	BackoffUntil            time.Time       `json:"backoff_until,omitempty"`
	ConsecutiveFailures     int             `json:"consecutive_failures"`
	PollInFlightSince       time.Time       `json:"poll_in_flight_since,omitempty"`
	CrashesWithPollInFlight int             `json:"crashes_with_poll_in_flight,omitempty"`
	Totals                  WMCIPollTotals  `json:"totals"`
	Recent                  []WMCIPollUsage `json:"recent,omitempty"`
	UpdatedAt               time.Time       `json:"updated_at"`
}

// RecordPoll folds one tick usage onto s, bounding Recent to WMCIPollUsageLimit.
func (s *WMCISchedule) RecordPoll(u WMCIPollUsage) {
	s.Totals.Polls++
	if u.Error != "" || u.Status == "error" || u.Status == WMCIPollInterruptedByRestart {
		s.Totals.Errors++
	}
	s.Totals.QueuedRecorded += u.QueuedRecorded
	s.Totals.ForecastsIssued += u.ForecastsIssued
	s.Totals.CompletedSaved += u.CompletedSaved
	s.Totals.Settled += u.Settled
	s.Totals.ScoresRecorded += u.ScoresRecorded
	s.Totals.LessonsWritten += u.LessonsWritten
	s.Recent = append(s.Recent, u)
	if len(s.Recent) > WMCIPollUsageLimit {
		s.Recent = s.Recent[len(s.Recent)-WMCIPollUsageLimit:]
	}
}

func wmCIScheduleKey(scheduleID string) string {
	scheduleID = strings.TrimSpace(scheduleID)
	if scheduleID == "" {
		return DefaultWMCIScheduleID
	}
	return scheduleID
}

// PutWMCISchedule persists sched under its canonical key.
func (s *Store) PutWMCISchedule(ctx context.Context, sched WMCISchedule) error {
	sched.OwnerID = strings.TrimSpace(sched.OwnerID)
	sched.ScheduleID = wmCIScheduleKey(sched.ScheduleID)
	if sched.OwnerID == "" {
		return fmt.Errorf("wm ci schedule: owner_id is required")
	}
	if sched.UpdatedAt.IsZero() {
		sched.UpdatedAt = time.Now().UTC()
	}
	meta := map[string]any{
		"schedule_id": sched.ScheduleID,
		"state":       sched.State,
		"updated_at":  sched.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	_, err := s.ogPut(ctx, ogKindWMCISchedule, sched.OwnerID, sched.ScheduleID, sched, meta, sched.UpdatedAt)
	return err
}

// GetWMCISchedule reads the schedule for (ownerID, scheduleID) or returns ErrNotFound.
func (s *Store) GetWMCISchedule(ctx context.Context, ownerID, scheduleID string) (WMCISchedule, error) {
	if s.og == nil {
		return WMCISchedule{}, fmt.Errorf("store: object graph not initialized")
	}
	id, err := objectgraph.BuildCanonicalID(ogKindWMCISchedule, strings.TrimSpace(ownerID), objectgraph.StableSuffixFromKey(wmCIScheduleKey(scheduleID)))
	if err != nil {
		return WMCISchedule{}, err
	}
	obj, err := s.og.GetObject(ctx, id)
	if errors.Is(err, objectgraph.ErrNotFound) {
		return WMCISchedule{}, ErrNotFound
	}
	if err != nil {
		return WMCISchedule{}, err
	}
	var sched WMCISchedule
	if err := ogDecode(obj, &sched); err != nil {
		return WMCISchedule{}, err
	}
	return sched, nil
}

// ListWMCISchedules lists all schedules for ownerID (or all owners when ownerID is empty).
func (s *Store) ListWMCISchedules(ctx context.Context, ownerID string) ([]WMCISchedule, error) {
	if s.og == nil {
		return nil, fmt.Errorf("store: object graph not initialized")
	}
	objs, err := s.ogListObjectsRead(ctx, objectgraph.ListFilter{Kind: ogKindWMCISchedule, OwnerID: strings.TrimSpace(ownerID), Limit: 100})
	if err != nil {
		return nil, err
	}
	out := make([]WMCISchedule, 0, len(objs))
	for _, obj := range objs {
		var sched WMCISchedule
		if err := ogDecode(obj, &sched); err != nil {
			return nil, fmt.Errorf("wm ci schedule %s: %w", obj.CanonicalID, err)
		}
		out = append(out, sched)
	}
	return out, nil
}
