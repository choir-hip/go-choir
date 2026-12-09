package builderrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// UnitState is what the runner reads of a job's unit.
type UnitState struct {
	Running  bool
	ExitCode int  // the command's status when it exited
	Signaled bool // the unit ended by a signal, the kernel's out-of-memory killer or a stop: no status
}

// Units starts, stops and reads the transient unit builder-job@<id>.service.
// The unit's environment is its own: nothing of the runner's goes into it.
type Units interface {
	// Start starts the unit for the job whose spec is JobsDir/<id>/spec.json.
	Start(ctx context.Context, id string) error
	// Live lists the job units of this guest that exist (any state but gone). An
	// error is "unknown", never "none".
	Live(ctx context.Context) ([]string, error)
	// Stop kills the unit's whole cgroup and clears it; stopping a unit that is
	// not there is not an error.
	Stop(ctx context.Context, id string) error
	// State reads the unit. An error is "unknown", never "stopped".
	State(ctx context.Context, id string) (UnitState, error)
}

// Runner claims one job at a time and runs each in its own unit.
type Runner struct {
	API     API
	Units   Units
	JobsDir string // per-job directories: spec.json (the unit's credential) and log (its stdout)
	Repo    string // the public repository the commit is fetched from

	HeartbeatEvery time.Duration // 15 s
	PollEvery      time.Duration // how often the unit is read
	EmptyPause     time.Duration // 5 s with nothing queued
	ErrorPause     time.Duration // after a claim error
	LeaseGrace     time.Duration // 300 s: no beat accepted for this long and the lease is gone
	DeadlineSlack  time.Duration // the unit's own deadline fires first; the runner's follows by this
	MaxLog         int64         // 64 MiB
	StateFailures  int           // consecutive unreadable states that end the job
	ResultTries    int
	ResultPause    time.Duration

	// Free-space guard: after a job, when FreeBytes is under MinFree (or cannot
	// be read), GC runs. Both nil leaves it out.
	// Admission: a job is claimed only when FreeBytes holds JobImageBytes (the
	// job's workspace image) plus ReserveBytes, and when no job unit is live.
	JobImageBytes uint64
	ReserveBytes  uint64

	MinFree   uint64
	FreeBytes func() (uint64, error)
	GC        func(ctx context.Context) error

	Logf func(format string, args ...any)
}

func (r *Runner) logf(format string, args ...any) {
	if r.Logf != nil {
		r.Logf(format, args...)
	}
}

// Run claims and runs jobs, one at a time, until ctx ends.
func (r *Runner) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		ran, err := r.RunOne(ctx)
		pause := time.Duration(0)
		switch {
		case err != nil:
			r.logf("builder-runner: %v", err)
			pause = r.ErrorPause
		case !ran:
			pause = r.EmptyPause
		}
		if pause > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(pause):
			}
		}
	}
	return ctx.Err()
}

type beatEvent struct {
	leaseGone bool
	cancel    bool
}

// Startup stops every job unit it finds, before the first claim: a runner that
// crashed or was restarted leaves nothing of an earlier job running (the unit
// template removes its image when it stops).
func (r *Runner) Startup(ctx context.Context) error {
	ids, err := r.Units.Live(ctx)
	if err != nil {
		return fmt.Errorf("list leftover job units: %w", err)
	}
	var errs []error
	for _, id := range ids {
		if err := r.Units.Stop(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("stop leftover unit %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// admit reports whether a job may be claimed now: no job unit of this guest is
// live and the disk holds a job's image plus the reserve. Anything unreadable
// is no.
func (r *Runner) admit(ctx context.Context) (bool, error) {
	live, err := r.Units.Live(ctx)
	if err != nil {
		return false, fmt.Errorf("list job units: %w", err)
	}
	if len(live) > 0 {
		r.logf("a job unit is live (%d): claiming nothing", len(live))
		return false, nil
	}
	if r.FreeBytes != nil {
		free, err := r.FreeBytes()
		if err != nil {
			r.logf("free space unreadable (%v): claiming nothing", err)
			return false, nil
		}
		need := r.JobImageBytes + r.ReserveBytes
		if free < need && r.GC != nil {
			// between the collection floor and the admission floor nothing else would ever free the disk:
			// collect, then read again
			r.logf("free space %d GiB is under a job's image plus the reserve: collecting garbage", free>>30)
			if err := r.GC(ctx); err != nil {
				r.logf("garbage collection: %v", err)
			}
			if free, err = r.FreeBytes(); err != nil {
				r.logf("free space unreadable after collection (%v): claiming nothing", err)
				return false, nil
			}
		}
		if free < need {
			r.logf("free space %d GiB is under a job's image plus the reserve: claiming nothing", free>>30)
			return false, nil
		}
	}
	return true, nil
}

// RunOne claims one job and runs it to its end. ran is false when nothing was
// claimed; an error is a claim that failed (never read as an empty queue).
func (r *Runner) RunOne(ctx context.Context) (ran bool, err error) {
	if ok, err := r.admit(ctx); err != nil || !ok {
		return false, err
	}
	job, err := r.API.Claim(ctx)
	if err != nil {
		return false, fmt.Errorf("claim: %w", err)
	}
	if job == nil {
		return false, nil
	}
	r.runJob(ctx, job)
	return true, nil
}

func (r *Runner) runJob(ctx context.Context, job *Job) {
	dir := filepath.Join(r.JobsDir, job.ID)
	// a context that outlives a shutdown signal: the unit is always stopped and
	// the directory always removed
	cleanCtx, cancelClean := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancelClean()
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			r.logf("job %s: remove %s: %v", job.ID, dir, err)
		}
	}()
	defer r.afterJobGC(cleanCtx)

	// the first beat, at once: the lease moves to running before anything starts
	if _, err := r.API.Heartbeat(ctx, job.ID, job.LeaseToken); errors.Is(err, ErrLeaseGone) {
		r.logf("job %s: lease gone at the first beat; nothing started", job.ID)
		return
	} else if err != nil {
		r.logf("job %s: first beat: %v (the next beat retries)", job.ID, err)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.postOnce(cleanCtx, job, Result{ExitCode: -1, Outcome: OutcomeStartFailed, Log: fmt.Sprintf("builder: make the job directory: %v\n", err)})
		return
	}
	spec := Spec{JobID: job.ID, Repo: r.Repo, Commit: job.HeadCommit, Argv: job.Argv, DeadlineSeconds: job.DeadlineSeconds}
	if err := spec.Validate(); err != nil {
		r.postOnce(cleanCtx, job, Result{ExitCode: -1, Outcome: OutcomeStartFailed, Log: fmt.Sprintf("builder: %v\n", err)})
		return
	}
	raw, _ := json.Marshal(spec)
	if err := os.WriteFile(filepath.Join(dir, "spec.json"), raw, 0o644); err != nil {
		r.postOnce(cleanCtx, job, Result{ExitCode: -1, Outcome: OutcomeStartFailed, Log: fmt.Sprintf("builder: write the spec: %v\n", err)})
		return
	}

	// whatever happens next, the unit's whole cgroup is stopped at the end
	defer func() {
		if err := r.Units.Stop(cleanCtx, job.ID); err != nil {
			r.logf("job %s: stop: %v", job.ID, err)
		}
	}()
	if err := r.Units.Start(ctx, job.ID); err != nil {
		r.postOnce(cleanCtx, job, Result{ExitCode: -1, Outcome: OutcomeStartFailed, Log: fmt.Sprintf("builder: start the job unit: %v\n", err)})
		return
	}

	res, post := r.watch(ctx, job)
	if !post {
		return
	}
	// the unit is stopped (the cgroup killed) before the log is read to its end
	if err := r.Units.Stop(cleanCtx, job.ID); err != nil {
		r.logf("job %s: stop: %v", job.ID, err)
	}
	res.Log, res.LogTruncated = readTail(filepath.Join(dir, "log"), r.MaxLog)
	r.postOnce(cleanCtx, job, res)
}

// watch follows the unit until it ends, the deadline passes, a cancel is asked
// for, the lease is gone, or no beat has been accepted for the grace. post is
// false when nothing may be posted (the lease is gone or must be presumed so).
func (r *Runner) watch(ctx context.Context, job *Job) (res Result, post bool) {
	res = Result{JobID: job.ID, LeaseToken: job.LeaseToken}
	beats := make(chan beatEvent, 1)
	hbCtx, stopBeats := context.WithCancel(ctx)
	defer stopBeats()
	go r.beat(hbCtx, job, beats)

	deadline := time.NewTimer(job.Deadline() + r.DeadlineSlack)
	defer deadline.Stop()
	poll := time.NewTicker(r.PollEvery)
	defer poll.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			// shutdown: the unit is stopped by the caller and the job is lost to the lease
			return res, false
		case ev := <-beats:
			if ev.leaseGone {
				r.logf("job %s: lease gone; stopping the unit", job.ID)
				return res, false
			}
			if ev.cancel {
				res.ExitCode, res.Outcome = -1, OutcomeCancelled
				return res, true
			}
		case <-deadline.C:
			res.ExitCode, res.Outcome = -1, OutcomeTimedOut
			return res, true
		case <-poll.C:
			st, err := r.Units.State(ctx, job.ID)
			if err != nil {
				failures++
				r.logf("job %s: read the unit: %v (%d)", job.ID, err, failures)
				if failures >= r.StateFailures {
					res.ExitCode, res.Outcome = -1, OutcomeKilled
					return res, true
				}
				continue
			}
			failures = 0
			if st.Running {
				continue
			}
			if st.Signaled {
				res.ExitCode, res.Outcome = -1, OutcomeKilled
				return res, true
			}
			res.ExitCode, res.Outcome = st.ExitCode, OutcomeExited
			if st.ExitCode == ExitTimedOut {
				res.Outcome = OutcomeTimedOut
			}
			return res, true
		}
	}
}

// beat sends a heartbeat every HeartbeatEvery, from its own goroutine, whatever
// the unit and the log are doing. It reports a cancel or a lost lease once, and
// a lost lease also when no beat has been accepted for LeaseGrace.
func (r *Runner) beat(ctx context.Context, job *Job, out chan<- beatEvent) {
	send := func(ev beatEvent) {
		select {
		case out <- ev:
		case <-ctx.Done():
		}
	}
	lastOK := time.Now()
	t := time.NewTicker(r.HeartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		ans, err := r.API.Heartbeat(ctx, job.ID, job.LeaseToken)
		switch {
		case errors.Is(err, ErrLeaseGone):
			send(beatEvent{leaseGone: true})
			return
		case err != nil:
			if ctx.Err() != nil {
				return
			}
			r.logf("job %s: heartbeat: %v", job.ID, err)
			if time.Since(lastOK) >= r.LeaseGrace {
				send(beatEvent{leaseGone: true})
				return
			}
		default:
			lastOK = time.Now()
			if ans.CancelRequested {
				send(beatEvent{cancel: true})
				return
			}
		}
	}
}

// postOnce posts the result: one request, tried again only when it did not get
// an answer, a bounded number of times. lease_gone ends it with nothing sent.
func (r *Runner) postOnce(ctx context.Context, job *Job, res Result) {
	res.JobID, res.LeaseToken = job.ID, job.LeaseToken
	for try := 1; ; try++ {
		err := r.API.PostResult(ctx, res)
		if err == nil || errors.Is(err, ErrLeaseGone) {
			if err != nil {
				r.logf("job %s: result refused, lease gone", job.ID)
			}
			return
		}
		r.logf("job %s: post result (try %d): %v", job.ID, try, err)
		if try >= r.ResultTries {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(r.ResultPause):
		}
	}
}

func (r *Runner) afterJobGC(ctx context.Context) {
	if r.GC == nil || r.FreeBytes == nil {
		return
	}
	free, err := r.FreeBytes()
	if err == nil && free >= r.MinFree {
		return
	}
	if err != nil {
		r.logf("free space unreadable (%v): collecting garbage", err)
	}
	if err := r.GC(ctx); err != nil {
		r.logf("garbage collection: %v", err)
	}
}

// readTail reads at most max bytes from the end of the file. A missing file is
// an empty log; any other error is said in the log, never swallowed.
func readTail(path string, max int64) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false
		}
		return fmt.Sprintf("builder: read the log: %v\n", err), false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return fmt.Sprintf("builder: stat the log: %v\n", err), false
	}
	truncated := false
	if st.Size() > max {
		truncated = true
		if _, err := f.Seek(st.Size()-max, io.SeekStart); err != nil {
			return fmt.Sprintf("builder: seek the log: %v\n", err), true
		}
	}
	buf, err := io.ReadAll(io.LimitReader(f, max))
	if err != nil {
		return fmt.Sprintf("builder: read the log: %v\n", err), truncated
	}
	return string(buf), truncated
}
