package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/laneci"
)

// K9 Station WM3b: durable, crash-safe poll and settlement loop (wm_ci_due)
// for the Choir software (lane-CI) beat, modeled on source_schedule.go and
// strictly honoring Law L6 / AGENTS.md Restarts:
//   - Standing schedule survives restarts; in-flight ticks do not.
//   - A crash boot closes an in-flight tick as interrupted_by_restart, bumps
//     Generation (invalidating pre-boot wakes), increments the crash-loop
//     counter, and closes the schedule at 2 consecutive crash boots with a
//     tick in flight.
//   - A planned boot resumes at most once via the consumed marker.
//   - No invented pacing or rate limits: backs off only on real provider
//     rate-limit refusals (429/403 Retry-After).

const (
	// WMCIDueKind is the durable actor-wake kind for lane-CI poll & settlement ticks.
	WMCIDueKind = "wm_ci_due"

	defaultWMCIPollInterval    = 5 * time.Minute
	minWMCIPollInterval        = time.Minute
	maxWMCIPollInterval        = 24 * time.Hour
	maxWMCIProviderBackoff     = time.Hour
	wmCIScheduleOverdueGrace   = 15 * time.Minute
	wmCIScheduleRearmStagger   = 15 * time.Second
	wmCIScheduleSweepInterval  = 5 * time.Minute
	wmCIScheduleSweepMaxWait   = time.Hour
	wmCIPollInFlightAbandoned  = time.Hour
	wmCIScheduleInterruptedWhy = "interrupted by a restart"
	wmCIScheduleCrashLoopWhy   = "closed: its poll was in flight at 2 crash restarts in a row; an owner act restarts it"
	wmCIMaxFailedJobLogsPerRun = 12
	wmCIJobLogTailMaxBytes     = 32 << 10
	wmCILaneRunsPerPage        = 50
)

type wmCIScheduleState struct {
	mu        sync.Mutex
	clock     func() time.Time
	sourceAPI search.SourceAPIClient
	horizon   time.Duration
	grace     time.Duration
	sweepStop chan struct{}
}

type wmCIDuePayload struct {
	ScheduleID string `json:"schedule_id"`
	Generation int64  `json:"generation"`
	Due        int64  `json:"due_unix"`
}

func wmCIMailbox(scheduleID string) string {
	scheduleID = strings.TrimSpace(scheduleID)
	if scheduleID == "" {
		scheduleID = store.DefaultWMCIScheduleID
	}
	return "wm-ci:" + scheduleID
}

func (rt *Runtime) wmCINow() time.Time {
	if rt != nil && rt.wmCI.clock != nil {
		return rt.wmCI.clock().UTC()
	}
	return time.Now().UTC()
}

func (rt *Runtime) wmCIForecastParams() (horizon, grace time.Duration) {
	horizon = laneci.DefaultForecastHorizon
	grace = laneci.DefaultForecastGrace
	if rt != nil {
		if rt.wmCI.horizon > 0 {
			horizon = rt.wmCI.horizon
		}
		if rt.wmCI.grace > 0 {
			grace = rt.wmCI.grace
		}
	}
	return horizon, grace
}

func (rt *Runtime) wmCISourceAPIClient() search.SourceAPIClient {
	if rt != nil {
		if rt.wmCI.sourceAPI != nil {
			return rt.wmCI.sourceAPI
		}
		if rt.researchDeps != nil && rt.researchDeps.SourceAPI != nil {
			return rt.researchDeps.SourceAPI
		}
	}
	return search.NewGatewaySourceAPIClientFromEnv()
}

// SetWMCITestHooks installs optional deterministic clock, gateway SourceAPI
// client, and forecast horizon/grace overrides for tests.
func (rt *Runtime) SetWMCITestHooks(clock func() time.Time, client search.SourceAPIClient, horizon, grace time.Duration) {
	if rt == nil {
		return
	}
	rt.wmCI.mu.Lock()
	defer rt.wmCI.mu.Unlock()
	rt.wmCI.clock = clock
	rt.wmCI.sourceAPI = client
	rt.wmCI.horizon = horizon
	rt.wmCI.grace = grace
}

func wmCIScheduleCustodianRead(ctx context.Context) context.Context {
	return objectgraph.WithCustodianReader(ctx, "choir.wm_ci_schedule")
}

func (rt *Runtime) putWMCIScheduleAsCustodian(ctx context.Context, sched store.WMCISchedule) error {
	return rt.store.PutWMCISchedule(withKindCustodian(ctx, "choir.wm_ci_schedule"), sched)
}

func (rt *Runtime) scheduleActorHook() func(ctx context.Context, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID string, notBefore time.Time) error {
	if rt == nil {
		return nil
	}
	rt.deliveryHooksMu.RLock()
	fn := rt.scheduleActor
	rt.deliveryHooksMu.RUnlock()
	return fn
}

func (rt *Runtime) armWMCIDue(ctx context.Context, sched store.WMCISchedule) error {
	scheduleActor := rt.scheduleActorHook()
	if scheduleActor == nil {
		return fmt.Errorf("wm ci schedule: durable wakes are unavailable")
	}
	content, err := json.Marshal(wmCIDuePayload{
		ScheduleID: sched.ScheduleID,
		Generation: sched.Generation,
		Due:        sched.NextDue.Unix(),
	})
	if err != nil {
		return err
	}
	return scheduleActor(ctx, sched.OwnerID, sched.ComputerID, wmCIMailbox(sched.ScheduleID),
		WMCIDueKind, string(content), "", "", sched.NextDue)
}

// StartWMCISchedule starts (or restarts) the durable lane-CI poll & settlement
// schedule for (ownerID, computerID). The first tick is armed immediately.
func (rt *Runtime) StartWMCISchedule(ctx context.Context, ownerID, computerID string, interval time.Duration) (store.WMCISchedule, error) {
	if rt == nil || rt.store == nil {
		return store.WMCISchedule{}, fmt.Errorf("wm ci schedule: store unavailable")
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return store.WMCISchedule{}, fmt.Errorf("wm ci schedule: owner_id and computer_id are required")
	}
	if interval <= 0 {
		interval = defaultWMCIPollInterval
	}
	if interval < minWMCIPollInterval {
		interval = minWMCIPollInterval
	}
	if interval > maxWMCIPollInterval {
		interval = maxWMCIPollInterval
	}

	rt.wmCI.mu.Lock()
	defer rt.wmCI.mu.Unlock()

	sched, err := rt.store.GetWMCISchedule(wmCIScheduleCustodianRead(ctx), ownerID, store.DefaultWMCIScheduleID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return store.WMCISchedule{}, err
	}
	now := rt.wmCINow()
	sched.OwnerID = ownerID
	sched.ComputerID = computerID
	sched.ScheduleID = store.DefaultWMCIScheduleID
	sched.IntervalSeconds = int64(interval / time.Second)
	sched.State = store.WMCIScheduleActive
	sched.StateReason = ""
	sched.Generation++
	sched.NextDue = now
	sched.BackoffUntil = time.Time{}
	sched.ConsecutiveFailures = 0
	sched.PollInFlightSince = time.Time{}
	sched.CrashesWithPollInFlight = 0
	sched.UpdatedAt = now

	if err := rt.putWMCIScheduleAsCustodian(ctx, sched); err != nil {
		return store.WMCISchedule{}, err
	}
	if err := rt.armWMCIDue(ctx, sched); err != nil {
		sched.State = store.WMCIScheduleStopped
		sched.StateReason = "could not arm first tick: " + err.Error()
		_ = rt.putWMCIScheduleAsCustodian(ctx, sched)
		return sched, err
	}
	return sched, nil
}

// StopWMCISchedule stops the lane-CI beat schedule; any pending wake goes stale.
func (rt *Runtime) StopWMCISchedule(ctx context.Context, ownerID, reason string) (store.WMCISchedule, error) {
	if rt == nil || rt.store == nil {
		return store.WMCISchedule{}, fmt.Errorf("wm ci schedule: store unavailable")
	}
	rt.wmCI.mu.Lock()
	defer rt.wmCI.mu.Unlock()

	sched, err := rt.store.GetWMCISchedule(wmCIScheduleCustodianRead(ctx), ownerID, store.DefaultWMCIScheduleID)
	if err != nil {
		return store.WMCISchedule{}, err
	}
	sched.State = store.WMCIScheduleStopped
	sched.StateReason = strings.TrimSpace(reason)
	sched.Generation++
	sched.NextDue = time.Time{}
	sched.PollInFlightSince = time.Time{}
	sched.UpdatedAt = rt.wmCINow()
	return sched, rt.putWMCIScheduleAsCustodian(ctx, sched)
}

// SupersedeLaneCIForecast issues an R92 superseding pre-completion forecast
// authored by desk:choir-software chaining onto the latest unsuperseded
// forecast for runID (so an LLM desk turn can refine the initial mechanical
// forecast before the run completes).
func (rt *Runtime) SupersedeLaneCIForecast(ctx context.Context, ownerID, computerID string, runID int64, prob float64, summary string) (worldmachine.Event, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.Event{}, fmt.Errorf("wm ci: store unavailable")
	}
	if runID <= 0 {
		return worldmachine.Event{}, fmt.Errorf("%w: valid run_id is required", worldmachine.ErrInvalidInput)
	}
	wm := rt.store.WorldMachine(ownerID, computerID)
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return worldmachine.Event{}, err
	}
	defer release()

	// Guard against post-outcome supersession (Law L4 / R92): once any outcome
	// source or outcome event for runID has arrived, refusing supersession
	// prevents dropping a bad pre-completion forecast out of N.
	if wmCIRunHasOutcome(snap, runID) {
		return worldmachine.Event{}, fmt.Errorf("%w: outcome for run %d has already arrived; cannot supersede post-outcome", worldmachine.ErrInvalidInput, runID)
	}

	// Find the latest unsuperseded forecast by desk:choir-software for runID.
	var head *worldmachine.Event
	var headID string
	chainLen := 0
	for id, ev := range snap.Events {
		if ev.Envelope.Stroke != worldmachine.StrokeForecast || ev.Envelope.AuthorEntityID != laneci.DeskChoirSoftwareID {
			continue
		}
		if laneci.ExtractRunIDFromEntities(ev.Envelope.JoinedEntities) != runID {
			continue
		}
		chainLen++
		if _, sup := snap.Supersessions[id]; sup {
			continue
		}
		evCopy := ev
		if head == nil || evCopy.Envelope.CreatedAt.After(head.Envelope.CreatedAt) || (evCopy.Envelope.CreatedAt.Equal(head.Envelope.CreatedAt) && id > headID) {
			head = &evCopy
			headID = id
		}
	}
	if head == nil {
		return worldmachine.Event{}, fmt.Errorf("%w: no active forecast for run %d", worldmachine.ErrNotFound, runID)
	}
	if _, settled := snap.Settlements[headID]; settled {
		return worldmachine.Event{}, fmt.Errorf("%w: forecast %s for run %d is already settled; cannot supersede", worldmachine.ErrInvalidInput, headID, runID)
	}
	now := rt.wmCINow()
	if now.Before(head.Envelope.CreatedAt) {
		now = head.Envelope.CreatedAt
	}
	branch := ""
	for _, tag := range head.Envelope.TopicTags {
		if strings.HasPrefix(tag, "lane:") {
			branch = "lane/" + strings.TrimPrefix(tag, "lane:")
			break
		}
	}
	newID := fmt.Sprintf("%s:sup%d", laneci.ForecastEventID(runID), chainLen+1)
	ev := laneci.NewRunFailureForecast(
		newID,
		laneci.DeskChoirSoftwareID,
		runID,
		branch,
		wmClampUnit(prob),
		now,
		head.EffectiveHorizon(),
		head.EffectiveGrace(),
		summary,
	)
	ev.Envelope.SupersedesEventID = headID
	release()
	if err := wm.Call(ctx, ev); err != nil {
		return worldmachine.Event{}, err
	}
	return ev, nil
}

// HandleWMCIDue runs one durable lane-CI poll & settlement tick. A wake for an
// inactive schedule or stale generation is an idempotent no-op.
func (rt *Runtime) HandleWMCIDue(ctx context.Context, ownerID, computerID, content string) error {
	if rt == nil || rt.store == nil {
		return fmt.Errorf("wm ci schedule: store unavailable")
	}
	var due wmCIDuePayload
	if err := json.Unmarshal([]byte(content), &due); err != nil {
		return fmt.Errorf("wm ci schedule: decode wake: %w", err)
	}
	scheduleID := strings.TrimSpace(due.ScheduleID)
	if scheduleID == "" {
		scheduleID = store.DefaultWMCIScheduleID
	}

	current := func() (store.WMCISchedule, bool, error) {
		sched, err := rt.store.GetWMCISchedule(wmCIScheduleCustodianRead(ctx), ownerID, scheduleID)
		if errors.Is(err, store.ErrNotFound) {
			return sched, false, nil
		}
		if err != nil {
			return sched, false, err
		}
		return sched, sched.State == store.WMCIScheduleActive && sched.Generation == due.Generation, nil
	}

	started := rt.wmCINow()
	rt.wmCI.mu.Lock()
	sched, live, err := current()
	if err == nil && live && sched.NextDue.Unix() == due.Due {
		sched.PollInFlightSince = started
		sched.UpdatedAt = started
		err = rt.putWMCIScheduleAsCustodian(ctx, sched)
	}
	rt.wmCI.mu.Unlock()
	if err != nil || !live {
		return err
	}
	if sched.NextDue.Unix() != due.Due {
		// Replay of an already-completed slot: never poll twice; re-arm saved NextDue.
		return rt.armWMCIDue(ctx, sched)
	}

	usage, providerRetryAfter := rt.runWMCIPollTick(ctx, ownerID, computerID, started)
	usage.DurationMS = rt.wmCINow().Sub(started).Milliseconds()

	rt.wmCI.mu.Lock()
	defer rt.wmCI.mu.Unlock()

	sched, live, err = current()
	if err != nil {
		return err
	}
	live = live && sched.NextDue.Unix() == due.Due
	sched.RecordPoll(usage)
	sched.PollInFlightSince = time.Time{}
	sched.CrashesWithPollInFlight = 0
	if usage.Error != "" {
		sched.ConsecutiveFailures++
	} else {
		sched.ConsecutiveFailures = 0
	}

	now := rt.wmCINow()
	sched.UpdatedAt = now
	if !live {
		return rt.putWMCIScheduleAsCustodian(ctx, sched)
	}

	wait := wmCIScheduleInterval(sched)
	if providerRetryAfter > 0 {
		if providerRetryAfter > maxWMCIProviderBackoff {
			providerRetryAfter = maxWMCIProviderBackoff
		}
		sched.BackoffUntil = now.Add(providerRetryAfter)
		if providerRetryAfter > wait {
			wait = providerRetryAfter
		}
	} else {
		sched.BackoffUntil = time.Time{}
	}
	sched.NextDue = now.Add(wait)
	if err := rt.putWMCIScheduleAsCustodian(ctx, sched); err != nil {
		return err
	}
	return rt.armWMCIDue(ctx, sched)
}

func wmCIScheduleInterval(sched store.WMCISchedule) time.Duration {
	interval := time.Duration(sched.IntervalSeconds) * time.Second
	if interval < minWMCIPollInterval {
		return defaultWMCIPollInterval
	}
	return interval
}

type gatewaySourceAPIEnvelope struct {
	Provider          string          `json:"provider"`
	Endpoint          string          `json:"endpoint"`
	UpstreamStatus    int             `json:"upstream_status"`
	Body              json.RawMessage `json:"body,omitempty"`
	Text              string          `json:"text,omitempty"`
	Truncated         bool            `json:"truncated,omitempty"`
	RetryAfterSeconds int             `json:"retry_after_seconds,omitempty"`
	Error             string          `json:"error,omitempty"`
}

func decodeSourceAPIEnvelope(raw json.RawMessage) (gatewaySourceAPIEnvelope, time.Duration, error) {
	var env gatewaySourceAPIEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return env, 0, fmt.Errorf("decode source_api envelope: %w", err)
	}
	var retryAfter time.Duration
	if env.RetryAfterSeconds > 0 {
		retryAfter = time.Duration(env.RetryAfterSeconds) * time.Second
	}
	if env.Error != "" {
		return env, retryAfter, errors.New(env.Error)
	}
	if env.UpstreamStatus >= 400 {
		if retryAfter == 0 && (env.UpstreamStatus == 429 || env.UpstreamStatus == 403) {
			retryAfter = time.Minute
		}
		return env, retryAfter, fmt.Errorf("github_actions upstream status %d", env.UpstreamStatus)
	}
	return env, retryAfter, nil
}

func (rt *Runtime) runWMCIPollTick(ctx context.Context, ownerID, computerID string, now time.Time) (store.WMCIPollUsage, time.Duration) {
	usage := store.WMCIPollUsage{At: now, Status: "ok"}

	client := rt.wmCISourceAPIClient()
	if client == nil {
		usage.Status = "error"
		usage.Error = "github_actions gateway client unavailable"
		return usage, 0
	}

	wm := rt.store.WorldMachine(ownerID, computerID)
	horizonDur, graceDur := rt.wmCIForecastParams()

	// 1. Poll github_actions lane_runs.
	rawRuns, err := client.SourceAPI(ctx, "github_actions", "lane_runs", map[string]any{
		"per_page": wmCILaneRunsPerPage,
	})
	if err != nil {
		usage.Status = "error"
		usage.Error = err.Error()
		return usage, extractRetryAfterFromErr(err)
	}
	env, retryAfter, envErr := decodeSourceAPIEnvelope(rawRuns)
	if envErr != nil {
		usage.Status = "error"
		usage.Error = envErr.Error()
		return usage, retryAfter
	}

	var runsBody struct {
		WorkflowRuns []laneci.WorkflowRun `json:"workflow_runs"`
	}
	if err := json.Unmarshal(env.Body, &runsBody); err != nil {
		usage.Status = "error"
		usage.Error = fmt.Sprintf("decode lane_runs body: %v", err)
		return usage, 0
	}

	// Held across the loop's writes: the loop keeps reading this one view.
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	defer release()
	if err != nil {
		usage.Status = "error"
		usage.Error = fmt.Sprintf("worldmachine snapshot: %v", err)
		return usage, 0
	}

	if err := laneci.EnsureEntities(ctx, wm, []string{laneci.DeskChoirSoftwareID, laneci.HostRuleScorerID}, now); err != nil {
		usage.Status = "error"
		usage.Error = fmt.Sprintf("ensure desk entities: %v", err)
		return usage, 0
	}
	_ = wmEnsureEntity(ctx, wm, worldmachine.Entity{
		ID:             laneci.DeskLaneCIID,
		Kind:           worldmachine.EntityDesk,
		ParentEntityID: laneci.DeskChoirSoftwareID,
		CreatedAt:      now,
	})

	for _, run := range runsBody.WorkflowRuns {
		if run.ID <= 0 || !laneci.IsScoreableLaneBranch(run.HeadBranch) || strings.TrimSpace(run.HeadSHA) == "" {
			continue
		}
		usage.RunsObserved++

		completed := strings.EqualFold(strings.TrimSpace(run.Status), "completed") || strings.TrimSpace(run.Conclusion) != ""
		if !completed {
			// Newly observed queued or in-progress run: record queued source +
			// initial strictly pre-completion forecast (idempotent).
			qID := laneci.QueuedSourceID(run.ID)
			if _, exists := snap.Sources[qID]; !exists {
				if _, err := laneci.RecordQueuedRun(ctx, wm, run, nil, now); err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) {
					log.Printf("wm ci: record queued run %d: %v", run.ID, err)
					continue
				}
				usage.QueuedRecorded++
			}
			fcID := laneci.ForecastEventID(run.ID)
			if _, exists := snap.Events[fcID]; !exists {
				prob, summary := laneci.PredictRunFailureProb(snap, laneci.DeskChoirSoftwareID, run, nil)
				if err := laneci.EnsureEntities(ctx, wm, []string{laneci.DeskChoirSoftwareID, laneci.CIFailID(run.ID)}, now); err != nil {
					log.Printf("wm ci: ensure forecast entities for run %d: %v", run.ID, err)
					continue
				}
				fcEv := laneci.NewRunFailureForecast(
					fcID,
					laneci.DeskChoirSoftwareID,
					run.ID,
					run.HeadBranch,
					prob,
					now,
					now.Add(horizonDur),
					graceDur,
					summary,
				)
				if err := wm.Call(ctx, fcEv); err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) {
					log.Printf("wm ci: call forecast for run %d: %v", run.ID, err)
					continue
				}
				usage.ForecastsIssued++
			}
			continue
		}

		// Completed run: fetch run_jobs and failed job_log_tail, then record
		// completed outcome source + event + attachment (idempotent).
		outSrcID := laneci.OutcomeSourceID(run.ID)
		if _, exists := snap.Sources[outSrcID]; !exists {
			jobs, jobRetryAfter, jobErr := rt.fetchCompletedRunJobs(ctx, client, run)
			if jobErr != nil {
				usage.Status = "error"
				usage.Error = jobErr.Error()
				if jobRetryAfter > 0 {
					return usage, jobRetryAfter
				}
				continue
			}
			// Pass zero arrivedAt when run.UpdatedAt is present so Law L4 uses
			// GitHub's true completion timestamp (fallback to now only when absent).
			var arrivedAt time.Time
			if strings.TrimSpace(run.UpdatedAt) == "" && strings.TrimSpace(run.CreatedAt) == "" {
				arrivedAt = now
			}
			if _, err := laneci.RecordCompletedRun(ctx, wm, run, jobs, laneci.DeskChoirSoftwareID, arrivedAt); err != nil {
				log.Printf("wm ci: record completed run %d: %v", run.ID, err)
				continue
			}
			usage.CompletedSaved++
		}
	}

	// Settle any forecast past Law L3 horizon + grace, score via ScoreHostRule,
	// and write world-model lessons for recurring failure handles.
	settleRep, err := laneci.SettleCompletedRuns(ctx, wm, laneci.DeskChoirSoftwareID, now)
	if err != nil {
		usage.Status = "error"
		usage.Error = fmt.Sprintf("settle completed runs: %v", err)
		return usage, 0
	}
	usage.Settled = len(settleRep.Settled)
	usage.ScoresRecorded = settleRep.ScoresRecorded
	usage.LessonsWritten = settleRep.LessonsWritten
	return usage, 0
}

func (rt *Runtime) fetchCompletedRunJobs(ctx context.Context, client search.SourceAPIClient, run laneci.WorkflowRun) ([]laneci.Job, time.Duration, error) {
	params := map[string]any{
		"run_id":   run.ID,
		"per_page": 100,
	}
	if run.RunAttempt > 0 {
		params["attempt"] = run.RunAttempt
	}
	rawJobs, err := client.SourceAPI(ctx, "github_actions", "run_jobs", params)
	if err != nil {
		return nil, extractRetryAfterFromErr(err), fmt.Errorf("run_jobs %d: %w", run.ID, err)
	}
	env, retryAfter, envErr := decodeSourceAPIEnvelope(rawJobs)
	if envErr != nil {
		return nil, retryAfter, fmt.Errorf("run_jobs %d: %w", run.ID, envErr)
	}
	var jobsBody struct {
		Jobs []laneci.Job `json:"jobs"`
	}
	if err := json.Unmarshal(env.Body, &jobsBody); err != nil {
		return nil, 0, fmt.Errorf("decode run_jobs %d: %w", run.ID, err)
	}

	// Fetch bounded job_log_tail for failed jobs so mechanical missing-trailer
	// detection and gate:/test: handle extraction have complete log evidence.
	logsFetched := 0
	for i := range jobsBody.Jobs {
		if logsFetched >= wmCIMaxFailedJobLogsPerRun {
			break
		}
		j := &jobsBody.Jobs[i]
		if !strings.EqualFold(strings.TrimSpace(j.Conclusion), "failure") || j.ID <= 0 {
			continue
		}
		rawLog, err := client.SourceAPI(ctx, "github_actions", "job_log_tail", map[string]any{
			"job_id":    j.ID,
			"max_bytes": wmCIJobLogTailMaxBytes,
		})
		if err != nil {
			if ra := extractRetryAfterFromErr(err); ra > 0 {
				return nil, ra, fmt.Errorf("job_log_tail %d: %w", j.ID, err)
			}
			// Keep going with partial job metadata if one log fetch fails transiently.
			continue
		}
		logEnv, logRA, logErr := decodeSourceAPIEnvelope(rawLog)
		if logErr != nil {
			if logRA > 0 {
				return nil, logRA, fmt.Errorf("job_log_tail %d: %w", j.ID, logErr)
			}
			continue
		}
		j.LogTail = extractJobLogTail(logEnv)
		logsFetched++
	}
	return jobsBody.Jobs, 0, nil
}

func extractRetryAfterFromErr(err error) time.Duration {
	if err == nil {
		return 0
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "rate limit") || strings.Contains(msg, "429") || strings.Contains(msg, "daily budget") {
		return time.Minute
	}
	return 0
}

// recoverWMCISchedulesAtBoot carries every lane-CI schedule across boot,
// strictly honoring Law L6 / AGENTS.md Restarts (identical discipline to
// recoverSourceSchedulesAtBoot):
//   - Planned restart: clears in-flight mark without counting a crash, and
//     re-arms the saved tick once (or bumps generation if overdue).
//   - Crash restart: closes any in-flight tick as interrupted_by_restart,
//     increments CrashesWithPollInFlight (closing the schedule at 2 crashes in
//     a row), bumps Generation so pre-boot wakes are rejected, and arms the
//     next tick one interval after boot (never immediately resuming).
func (rt *Runtime) recoverWMCISchedulesAtBoot(ctx context.Context) {
	if rt == nil || rt.store == nil {
		return
	}
	_, planned := rt.BootWasPlannedRestart()
	rt.wmCI.mu.Lock()
	defer rt.wmCI.mu.Unlock()

	schedules, err := rt.store.ListWMCISchedules(wmCIScheduleCustodianRead(ctx), "")
	if err != nil {
		log.Printf("wm ci schedule: boot: list schedules: %v", err)
		return
	}
	now := rt.wmCINow()
	repaired := 0
	for _, sched := range schedules {
		if planned {
			rt.recoverWMCIScheduleAfterPlannedBoot(ctx, sched, now, &repaired)
		} else {
			rt.recoverWMCIScheduleAfterCrash(ctx, sched, now)
		}
	}
}

func (rt *Runtime) recoverWMCIScheduleAfterPlannedBoot(ctx context.Context, sched store.WMCISchedule, now time.Time, repaired *int) {
	if !sched.PollInFlightSince.IsZero() {
		sched.PollInFlightSince = time.Time{}
		sched.UpdatedAt = now
		if err := rt.putWMCIScheduleAsCustodian(ctx, sched); err != nil {
			log.Printf("wm ci schedule: planned boot: %s: %v", sched.ScheduleID, err)
			return
		}
	}
	if sched.State != store.WMCIScheduleActive || sched.NextDue.IsZero() {
		return
	}
	if wmCIScheduleOverdue(sched, now) {
		if err := rt.rearmOverdueWMCISchedule(ctx, sched, now, *repaired, "planned boot"); err != nil {
			log.Printf("wm ci schedule: planned boot overdue rearm %s: %v", sched.ScheduleID, err)
			return
		}
		*repaired++
		return
	}
	if err := rt.armWMCIDue(ctx, sched); err != nil {
		log.Printf("wm ci schedule: planned boot arm %s: %v", sched.ScheduleID, err)
	}
}

func (rt *Runtime) recoverWMCIScheduleAfterCrash(ctx context.Context, sched store.WMCISchedule, now time.Time) {
	active := sched.State == store.WMCIScheduleActive
	inFlight := sched.PollInFlightSince
	if !active && inFlight.IsZero() {
		return
	}
	if !inFlight.IsZero() {
		sched.RecordPoll(store.WMCIPollUsage{
			At:     inFlight,
			Status: store.WMCIPollInterruptedByRestart,
			Error:  wmCIScheduleInterruptedWhy,
		})
		sched.PollInFlightSince = time.Time{}
	}
	closed := false
	if active {
		if inFlight.IsZero() {
			sched.CrashesWithPollInFlight = 0
		} else {
			sched.CrashesWithPollInFlight++
		}
		sched.Generation++
		if sched.CrashesWithPollInFlight >= store.WMCIScheduleCrashLoopLimit {
			sched.State = store.WMCIScheduleInterruptedByRestart
			sched.StateReason = wmCIScheduleCrashLoopWhy
			sched.NextDue = time.Time{}
			closed = true
		} else {
			sched.NextDue = now.Add(wmCIScheduleInterval(sched))
		}
	}
	sched.UpdatedAt = now
	if err := rt.putWMCIScheduleAsCustodian(ctx, sched); err != nil {
		log.Printf("wm ci schedule: crash boot %s: %v", sched.ScheduleID, err)
		return
	}
	if active && !closed {
		if err := rt.armWMCIDue(ctx, sched); err != nil {
			log.Printf("wm ci schedule: crash boot arm %s: %v", sched.ScheduleID, err)
		}
	}
}

func wmCIRunHasOutcome(snap *worldmachine.Snapshot, runID int64) bool {
	if snap == nil || runID <= 0 {
		return false
	}
	if _, ok := snap.Sources[laneci.OutcomeSourceID(runID)]; ok {
		return true
	}
	if _, ok := snap.Events[laneci.OutcomeEventID(runID)]; ok {
		return true
	}
	failMarker := laneci.CIFailID(runID)
	passMarker := laneci.CIPassID(runID)
	voidMarker := laneci.CIVoidID(runID)
	for _, src := range snap.Sources {
		for _, m := range src.Mentions {
			if m == failMarker || m == passMarker || m == voidMarker {
				return true
			}
		}
	}
	for _, ev := range snap.Events {
		if ev.Envelope.Stroke != worldmachine.StrokeOutcome {
			continue
		}
		for _, ent := range ev.Envelope.JoinedEntities {
			if ent == failMarker || ent == passMarker || ent == voidMarker {
				return true
			}
		}
	}
	return false
}

// extractJobLogTail decodes the bounded log text returned by the host gateway's
// github_actions.job_log_tail endpoint. Real gateway responses project the tail
// into Body as {"tail": "...", "truncated": ..., "bytes_read": ...} with an
// empty Text field (internal/gateway/source_api.go:projectGitHubJobLogTail).
func extractJobLogTail(logEnv gatewaySourceAPIEnvelope) string {
	if len(logEnv.Body) > 0 {
		var tailObj struct {
			Tail *string `json:"tail"`
		}
		if json.Unmarshal(logEnv.Body, &tailObj) == nil && tailObj.Tail != nil {
			return *tailObj.Tail
		}
		var s string
		if json.Unmarshal(logEnv.Body, &s) == nil {
			return s
		}
		if logEnv.Text != "" {
			return logEnv.Text
		}
		return string(logEnv.Body)
	}
	return logEnv.Text
}

func wmCIScheduleOverdue(sched store.WMCISchedule, now time.Time) bool {
	return sched.State == store.WMCIScheduleActive && !sched.NextDue.IsZero() &&
		now.After(sched.NextDue.Add(wmCIScheduleOverdueGrace))
}

func wmCIScheduleNeedsRepair(sched store.WMCISchedule, now time.Time) bool {
	if !wmCIScheduleOverdue(sched, now) {
		return false
	}
	return sched.PollInFlightSince.IsZero() || now.Sub(sched.PollInFlightSince) > wmCIPollInFlightAbandoned
}

// rearmOverdueWMCISchedule restarts an overdue active schedule's chain as a new
// tick (caller holds rt.wmCI.mu). Bumping Generation rejects any stale or
// poisoned wake from the previous chain.
func (rt *Runtime) rearmOverdueWMCISchedule(ctx context.Context, sched store.WMCISchedule, now time.Time, index int, cause string) error {
	was := sched.NextDue
	sched.Generation++
	sched.NextDue = now.Add(time.Duration(index) * wmCIScheduleRearmStagger)
	sched.PollInFlightSince = time.Time{}
	sched.UpdatedAt = now
	if err := rt.putWMCIScheduleAsCustodian(ctx, sched); err != nil {
		return err
	}
	log.Printf("wm ci schedule: %s: %s: overdue since %s with no wake; re-armed as generation %d, next tick %s",
		sched.ScheduleID, cause, was.Format(time.RFC3339), sched.Generation, sched.NextDue.Format(time.RFC3339))
	return rt.armWMCIDue(ctx, sched)
}

// sweepOverdueWMCISchedules re-arms every active lane-CI schedule whose wake
// was lost or dead-lettered past wmCIScheduleOverdueGrace, mirroring
// sweepOverdueSourceSchedules in source_schedule.go.
func (rt *Runtime) sweepOverdueWMCISchedules(ctx context.Context, now time.Time) (int, error) {
	if rt == nil || rt.store == nil || rt.scheduleActorHook() == nil {
		return 0, nil
	}
	rt.wmCI.mu.Lock()
	defer rt.wmCI.mu.Unlock()
	schedules, err := rt.store.ListWMCISchedules(wmCIScheduleCustodianRead(ctx), "")
	if err != nil {
		return 0, fmt.Errorf("list wm ci schedules: %w", err)
	}
	repaired := 0
	for _, sched := range schedules {
		if !wmCIScheduleNeedsRepair(sched, now) {
			continue
		}
		if err := rt.rearmOverdueWMCISchedule(ctx, sched, now, repaired, "sweep"); err != nil {
			return repaired, fmt.Errorf("re-arm %s: %w", sched.ScheduleID, err)
		}
		repaired++
	}
	return repaired, nil
}

func wmCIScheduleSweepWait(base time.Duration, failures int) time.Duration {
	wait := base
	for i := 0; i < failures && wait < wmCIScheduleSweepMaxWait; i++ {
		wait *= 2
	}
	if wait > wmCIScheduleSweepMaxWait {
		wait = wmCIScheduleSweepMaxWait
	}
	return wait
}

func wmCIScheduleSweepLoop(ctx context.Context, stop <-chan struct{}, base time.Duration, sweep func() (int, error), after func(time.Duration) <-chan time.Time) {
	failures := 0
	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		default:
		}
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case <-after(wmCIScheduleSweepWait(base, failures)):
		}
		_, err := func() (n int, err error) {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("sweep panicked: %v", r)
				}
			}()
			return sweep()
		}()
		if err != nil {
			failures++
			log.Printf("wm ci schedule: sweep failed (%d in a row): %v; next pass in %s", failures, err, wmCIScheduleSweepWait(base, failures))
			continue
		}
		if failures > 0 {
			log.Printf("wm ci schedule: sweep recovered after %d failed passes", failures)
		}
		failures = 0
	}
}

func (rt *Runtime) startWMCIScheduleSweep(ctx context.Context) {
	if rt == nil || rt.store == nil || rt.scheduleActorHook() == nil {
		return
	}
	rt.wmCI.mu.Lock()
	if rt.wmCI.sweepStop != nil {
		rt.wmCI.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	rt.wmCI.sweepStop = stop
	rt.wmCI.mu.Unlock()

	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		wmCIScheduleSweepLoop(ctx, stop, wmCIScheduleSweepInterval, func() (int, error) {
			return rt.sweepOverdueWMCISchedules(ctx, rt.wmCINow())
		}, time.After)
	}()
}

func (rt *Runtime) stopWMCIScheduleSweep() {
	if rt == nil {
		return
	}
	rt.wmCI.mu.Lock()
	stop := rt.wmCI.sweepStop
	rt.wmCI.sweepStop = nil
	rt.wmCI.mu.Unlock()
	if stop != nil {
		close(stop)
	}
}
