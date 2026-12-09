package builderrunner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// BV3 failure list, the runner loop (design section 2 and 4):
//
//	R-1  one job at a time; the first heartbeat is sent before the unit starts
//	R-2  a heartbeat on each beat while the job runs, from its own goroutine
//	R-3  the result is posted exactly once, with the log and the unit's exit code
//	R-4  lease_gone on a beat stops the unit and posts nothing; lease_gone on the
//	     first beat starts nothing
//	R-5  cancel_requested stops the unit and posts outcome cancelled
//	R-6  the deadline stops the unit and posts timed_out with exit -1
//	R-7  the per-job directory (spec, log) is removed after the job, a failed
//	     start included, and the unit is stopped at the end of every job (the
//	     full kill)
//	R-8  a start failure posts start_failed once and nothing runs
//	R-9  an empty queue pauses; a claim error pauses and is never read as empty
//	R-10 a log over the bound posts its tail and says it was truncated
//	R-11 no successful heartbeat for the lease grace stops the unit and posts nothing
//	R-12 an unreadable unit state is not "stopped": it is retried, and after a
//	     bounded run of failures the job ends killed
//	R-13 the spec file the unit reads names the repository, commit, argv and
//	     deadline, and no key; no file under the jobs directory holds the key
//	R-15 at its start the runner stops every job unit it finds (Startup); a unit
//	     that cannot be listed or stopped is an error, not "none"
//	R-16 nothing is claimed while a job unit of this guest is live, or when the
//	     live units cannot be listed
//	R-17 nothing is claimed when the data disk cannot hold the job's image plus the
//	     reserve, or when its free space cannot be read; the queue is not touched
//	R-18 a unit that failed before its command ran is killed, never exit 0
//	R-14 when the disk's free space is under the floor the runner collects
//	     garbage after the job; above it, it does not
type fakeAPI struct {
	mu       sync.Mutex
	events   []string
	jobs     []*Job
	claimErr error
	hb       func(n int) (HeartbeatAnswer, error)
	hbN      int
	results  []Result
	resErr   error
}

func (f *fakeAPI) log(e string) { f.mu.Lock(); f.events = append(f.events, e); f.mu.Unlock() }
func (f *fakeAPI) Claim(ctx context.Context) (*Job, error) {
	f.log("claim")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.claimErr != nil {
		return nil, f.claimErr
	}
	if len(f.jobs) == 0 {
		return nil, nil
	}
	j := f.jobs[0]
	f.jobs = f.jobs[1:]
	return j, nil
}
func (f *fakeAPI) Heartbeat(ctx context.Context, id, token string) (HeartbeatAnswer, error) {
	f.mu.Lock()
	f.hbN++
	n := f.hbN
	f.events = append(f.events, "heartbeat")
	f.mu.Unlock()
	if f.hb != nil {
		return f.hb(n)
	}
	return HeartbeatAnswer{}, nil
}
func (f *fakeAPI) PostResult(ctx context.Context, r Result) error {
	f.log("result")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results = append(f.results, r)
	return f.resErr
}
func (f *fakeAPI) snapshot() ([]string, []Result) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.events...), append([]Result{}, f.results...)
}

type fakeUnits struct {
	mu       sync.Mutex
	events   []string
	startErr error
	state    func(n int) (UnitState, error)
	stateN   int
	logText  string
	logDir   string
	specSeen []byte
	live     []string
	liveErr  error
	stopErr  error
}

func (u *fakeUnits) Live(ctx context.Context) ([]string, error) {
	u.log("live")
	return u.live, u.liveErr
}

func (u *fakeUnits) log(e string) { u.mu.Lock(); u.events = append(u.events, e); u.mu.Unlock() }
func (u *fakeUnits) Start(ctx context.Context, id string) error {
	u.log("start")
	if u.startErr != nil {
		return u.startErr
	}
	// what pid 1 does: the unit reads the spec credential and writes the log
	spec, _ := os.ReadFile(filepath.Join(u.logDir, id, "spec.json"))
	u.mu.Lock()
	u.specSeen = spec
	u.mu.Unlock()
	return os.WriteFile(filepath.Join(u.logDir, id, "log"), []byte(u.logText), 0o644)
}
func (u *fakeUnits) Stop(ctx context.Context, id string) error { u.log("stop:" + id); return u.stopErr }
func (u *fakeUnits) State(ctx context.Context, id string) (UnitState, error) {
	u.mu.Lock()
	u.stateN++
	n := u.stateN
	u.mu.Unlock()
	return u.state(n)
}
func (u *fakeUnits) snapshot() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string{}, u.events...)
}

const jobID = "0123456789abcdef0123456789abcdef"

func newJob() *Job {
	return &Job{ID: jobID, LeaseToken: "tok", Lane: "x", HeadCommit: strings.Repeat("c", 40), Argv: []string{"scripts/gates", "--ci"}, DeadlineSeconds: 3600}
}

func rig(t *testing.T) (*Runner, *fakeAPI, *fakeUnits) {
	t.Helper()
	dir := t.TempDir()
	api := &fakeAPI{jobs: []*Job{newJob()}}
	units := &fakeUnits{logDir: dir, logText: "hello\n", state: func(n int) (UnitState, error) { return UnitState{ExitCode: 0}, nil }}
	r := &Runner{
		API: api, Units: units, JobsDir: dir, Repo: "https://github.com/example/repo.git",
		HeartbeatEvery: 20 * time.Millisecond, PollEvery: 5 * time.Millisecond,
		EmptyPause: 5 * time.Millisecond, ErrorPause: 5 * time.Millisecond, LeaseGrace: time.Second,
		MaxLog: 1 << 20, JobImageBytes: 40 << 30, ReserveBytes: 20 << 30, StateFailures: 3, ResultTries: 3, ResultPause: time.Millisecond,
		Logf: func(string, ...any) {},
	}
	return r, api, units
}

func ctx5(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestFirstHeartbeatPrecedesTheStartAndResultIsPostedOnce(t *testing.T) {
	r, api, units := rig(t)
	// running for a few polls, then exited 7
	units.state = func(n int) (UnitState, error) {
		if n < 4 {
			return UnitState{Running: true}, nil
		}
		return UnitState{ExitCode: 7}, nil
	}
	ran, err := r.RunOne(ctx5(t))
	if err != nil || !ran {
		t.Fatalf("RunOne = %v, %v", ran, err)
	}
	events, results := api.snapshot()
	if len(events) < 3 || events[0] != "claim" || events[1] != "heartbeat" {
		t.Fatalf("events = %v: the first beat must follow the claim at once", events) // R-1
	}
	if got := units.snapshot(); got[1] != "start" || !strings.HasPrefix(got[len(got)-1], "stop") {
		t.Fatalf("unit events = %v", got) // R-7
	}
	if len(results) != 1 {
		t.Fatalf("%d results posted", len(results)) // R-3
	}
	res := results[0]
	if res.JobID != jobID || res.LeaseToken != "tok" || res.ExitCode != 7 || res.Outcome != OutcomeExited || res.Log != "hello\n" || res.LogTruncated {
		t.Fatalf("result = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(r.JobsDir, jobID)); !os.IsNotExist(err) {
		t.Fatalf("the job directory is left: %v", err) // R-7
	}
}

func TestHeartbeatEachBeatWhileRunning(t *testing.T) {
	r, api, units := rig(t)
	units.state = func(n int) (UnitState, error) {
		if n < 40 { // 40 polls of 5 ms: 200 ms, 10 beats of 20 ms
			return UnitState{Running: true}, nil
		}
		return UnitState{}, nil
	}
	if _, err := r.RunOne(ctx5(t)); err != nil {
		t.Fatal(err)
	}
	events, _ := api.snapshot()
	beats := 0
	for _, e := range events {
		if e == "heartbeat" {
			beats++
		}
	}
	if beats < 4 {
		t.Fatalf("%d heartbeats in about 200 ms at a 20 ms beat", beats) // R-2
	}
}

func TestLeaseGoneOnABeatStopsTheUnitAndPostsNothing(t *testing.T) {
	r, api, units := rig(t)
	units.state = func(n int) (UnitState, error) { return UnitState{Running: true}, nil }
	api.hb = func(n int) (HeartbeatAnswer, error) {
		if n >= 3 {
			return HeartbeatAnswer{}, ErrLeaseGone
		}
		return HeartbeatAnswer{}, nil
	}
	if _, err := r.RunOne(ctx5(t)); err != nil {
		t.Fatal(err)
	}
	if _, results := api.snapshot(); len(results) != 0 {
		t.Fatalf("posted after lease_gone: %+v", results) // R-4
	}
	if got := units.snapshot(); !strings.HasPrefix(got[len(got)-1], "stop") {
		t.Fatalf("unit events = %v", got)
	}
}

func TestLeaseGoneOnTheFirstBeatStartsNothing(t *testing.T) {
	r, api, units := rig(t)
	api.hb = func(n int) (HeartbeatAnswer, error) { return HeartbeatAnswer{}, ErrLeaseGone }
	if _, err := r.RunOne(ctx5(t)); err != nil {
		t.Fatal(err)
	}
	for _, e := range units.snapshot() {
		if e == "start" {
			t.Fatal("a unit was started on a lease that was already gone") // R-4
		}
	}
	if _, results := api.snapshot(); len(results) != 0 {
		t.Fatal("a result was posted")
	}
	if _, err := os.Stat(filepath.Join(r.JobsDir, jobID)); !os.IsNotExist(err) {
		t.Fatal("job directory left")
	}
}

func TestCancelRequestedStopsAndPostsCancelled(t *testing.T) {
	r, api, units := rig(t)
	units.state = func(n int) (UnitState, error) { return UnitState{Running: true}, nil }
	api.hb = func(n int) (HeartbeatAnswer, error) { return HeartbeatAnswer{CancelRequested: n >= 3}, nil }
	if _, err := r.RunOne(ctx5(t)); err != nil {
		t.Fatal(err)
	}
	_, results := api.snapshot()
	if len(results) != 1 || results[0].Outcome != OutcomeCancelled || results[0].ExitCode != -1 {
		t.Fatalf("results = %+v", results) // R-5
	}
}

func TestDeadlineStopsAndPostsTimedOut(t *testing.T) {
	r, api, units := rig(t)
	r.DeadlineSlack = 0
	units.state = func(n int) (UnitState, error) { return UnitState{Running: true}, nil }
	j := newJob()
	j.DeadlineSeconds = 1
	api.jobs = []*Job{j}
	start := time.Now()
	if _, err := r.RunOne(ctx5(t)); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("the deadline did not stop the job")
	}
	_, results := api.snapshot()
	if len(results) != 1 || results[0].Outcome != OutcomeTimedOut || results[0].ExitCode != -1 {
		t.Fatalf("results = %+v", results) // R-6
	}
}

func TestStartFailurePostsOnce(t *testing.T) {
	r, api, units := rig(t)
	units.startErr = errors.New("polkit said no")
	if _, err := r.RunOne(ctx5(t)); err != nil {
		t.Fatal(err)
	}
	_, results := api.snapshot()
	if len(results) != 1 || results[0].Outcome != OutcomeStartFailed || results[0].ExitCode != -1 || !strings.Contains(results[0].Log, "polkit said no") {
		t.Fatalf("results = %+v", results) // R-8
	}
	if got := units.snapshot(); !strings.HasPrefix(got[len(got)-1], "stop") {
		t.Fatalf("a failed start left no stop: %v", got) // R-7
	}
	if _, err := os.Stat(filepath.Join(r.JobsDir, jobID)); !os.IsNotExist(err) {
		t.Fatal("job directory left")
	}
}

func TestEmptyQueuePausesAndAClaimErrorIsNotEmpty(t *testing.T) {
	r, api, _ := rig(t)
	api.jobs = nil
	ran, err := r.RunOne(ctx5(t))
	if ran || err != nil {
		t.Fatalf("empty queue: %v, %v", ran, err)
	}
	api.claimErr = errors.New("502")
	ran, err = r.RunOne(ctx5(t))
	if ran || err == nil {
		t.Fatalf("claim error read as an empty queue: %v, %v", ran, err) // R-9
	}
	// the loop survives both, pausing, and ends on cancel
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not end on cancel")
	}
}

func TestLogOverTheBoundPostsItsTail(t *testing.T) {
	r, api, units := rig(t)
	r.MaxLog = 16
	units.logText = strings.Repeat("a", 100) + "TAIL-END\n"
	if _, err := r.RunOne(ctx5(t)); err != nil {
		t.Fatal(err)
	}
	_, results := api.snapshot()
	if len(results) != 1 || !results[0].LogTruncated || len(results[0].Log) != 16 || !strings.HasSuffix(results[0].Log, "TAIL-END\n") {
		t.Fatalf("results = %+v", results) // R-10
	}
}

func TestNoBeatForTheGraceStopsWithoutAResult(t *testing.T) {
	r, api, units := rig(t)
	r.LeaseGrace = 100 * time.Millisecond
	units.state = func(n int) (UnitState, error) { return UnitState{Running: true}, nil }
	api.hb = func(n int) (HeartbeatAnswer, error) {
		if n == 1 {
			return HeartbeatAnswer{}, nil
		}
		return HeartbeatAnswer{}, errors.New("platform unreachable")
	}
	if _, err := r.RunOne(ctx5(t)); err != nil {
		t.Fatal(err)
	}
	if _, results := api.snapshot(); len(results) != 0 {
		t.Fatalf("posted after the lease must have lapsed: %+v", results) // R-11
	}
	if got := units.snapshot(); !strings.HasPrefix(got[len(got)-1], "stop") {
		t.Fatalf("unit events %v", got)
	}
}

func TestUnreadableUnitStateIsRetriedThenKilled(t *testing.T) {
	r, api, units := rig(t)
	units.state = func(n int) (UnitState, error) {
		if n == 2 {
			return UnitState{Running: true}, nil // one good read between failures resets the run
		}
		return UnitState{}, errors.New("bus down")
	}
	// the unit is never read as stopped from errors; after 3 in a row the job ends killed
	if _, err := r.RunOne(ctx5(t)); err != nil {
		t.Fatal(err)
	}
	_, results := api.snapshot()
	if len(results) != 1 || results[0].Outcome != OutcomeKilled || results[0].ExitCode != -1 {
		t.Fatalf("results = %+v", results) // R-12
	}
	if units.stateN < 5 {
		t.Fatalf("state read %d times: the failures were not retried", units.stateN)
	}
}

func TestSpecCarriesNoKey(t *testing.T) {
	r, _, units := rig(t)
	if _, err := r.RunOne(ctx5(t)); err != nil {
		t.Fatal(err)
	}
	var s Spec
	if err := json.Unmarshal(units.specSeen, &s); err != nil {
		t.Fatalf("spec = %q: %v", units.specSeen, err)
	}
	want := Spec{JobID: jobID, Repo: "https://github.com/example/repo.git", Commit: strings.Repeat("c", 40), Argv: []string{"scripts/gates", "--ci"}, DeadlineSeconds: 3600}
	if s.JobID != want.JobID || s.Repo != want.Repo || s.Commit != want.Commit || strings.Join(s.Argv, " ") != "scripts/gates --ci" || s.DeadlineSeconds != 3600 {
		t.Fatalf("spec = %+v", s) // R-13
	}
	if strings.Contains(string(units.specSeen), "tok") {
		t.Fatalf("the lease token is in the spec: %s", units.specSeen)
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestGarbageCollectionOnlyUnderTheFloor(t *testing.T) {
	for _, tc := range []struct {
		free uint64
		want int
	}{{5 << 30, 1}, {50 << 30, 0}} {
		r, _, _ := rig(t)
		gcs := 0
		r.MinFree = 20 << 30
		r.JobImageBytes, r.ReserveBytes = 0, 0 // admission is R-17's; this is the collection's floor
		r.FreeBytes = func() (uint64, error) { return tc.free, nil }
		r.GC = func(ctx context.Context) error { gcs++; return nil }
		api := r.API.(*fakeAPI)
		api.jobs = []*Job{newJob()}
		if _, err := r.RunOne(ctx5(t)); err != nil {
			t.Fatal(err)
		}
		if gcs != tc.want {
			t.Errorf("free %d GiB: %d collections, want %d", tc.free>>30, gcs, tc.want) // R-14
		}
	}
}

func TestParseUnitShow(t *testing.T) {
	cases := []struct {
		name, text string
		want       UnitState
		err        bool
	}{
		{"running", "ActiveState=active\nSubState=running\nResult=success\nExecMainStatus=0\n", UnitState{Running: true}, false},
		{"starting", "ActiveState=activating\nSubState=start\nResult=success\nExecMainStatus=0\n", UnitState{Running: true}, false},
		{"exited ok", "ActiveState=active\nSubState=exited\nResult=success\nExecMainStatus=0\n", UnitState{}, false},
		{"exit code", "ActiveState=failed\nSubState=failed\nResult=exit-code\nExecMainStatus=3\n", UnitState{ExitCode: 3}, false},
		{"signal", "ActiveState=failed\nSubState=failed\nResult=signal\nExecMainStatus=9\n", UnitState{Signaled: true}, false},
		{"oom", "ActiveState=failed\nSubState=failed\nResult=oom-kill\nExecMainStatus=9\n", UnitState{Signaled: true}, false},
		{"failed before the command ran", "ActiveState=failed\nSubState=failed\nResult=exit-code\nExecMainStatus=0\n", UnitState{Signaled: true}, false},
		{"gone", "ActiveState=inactive\nSubState=dead\nResult=success\nExecMainStatus=0\n", UnitState{}, true},
		{"empty", "", UnitState{}, true},
		{"garbage status", "ActiveState=failed\nSubState=failed\nResult=exit-code\nExecMainStatus=x\n", UnitState{}, true},
	}
	for _, c := range cases {
		got, err := parseUnitShow(c.text)
		if (err != nil) != c.err || (err == nil && got != c.want) {
			t.Errorf("%s: %+v, %v", c.name, got, err)
		}
	}
}

func TestStartupStopsEveryLeftoverUnit(t *testing.T) {
	r, _, units := rig(t)
	units.live = []string{"aaaa", "bbbb"}
	if err := r.Startup(ctx5(t)); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(units.snapshot(), ",")
	if !strings.Contains(got, "stop:aaaa") || !strings.Contains(got, "stop:bbbb") {
		t.Fatalf("events = %s", got) // R-15
	}
	units.liveErr = errors.New("bus down")
	if err := r.Startup(ctx5(t)); err == nil {
		t.Fatal("an unlistable set of units was read as none")
	}
	units.liveErr, units.stopErr = nil, errors.New("refused")
	if err := r.Startup(ctx5(t)); err == nil {
		t.Fatal("a refused stop was ignored")
	}
}

func TestNothingIsClaimedWhileAUnitIsLiveOrTheDiskIsTooFull(t *testing.T) {
	claims := func(api *fakeAPI) int {
		ev, _ := api.snapshot()
		n := 0
		for _, e := range ev {
			if e == "claim" {
				n++
			}
		}
		return n
	}
	r, api, units := rig(t)
	units.live = []string{"leftover"}
	if ran, err := r.RunOne(ctx5(t)); ran || err != nil || claims(api) != 0 {
		t.Fatalf("a live unit: ran %v err %v claims %d", ran, err, claims(api)) // R-16
	}
	units.live, units.liveErr = nil, errors.New("bus down")
	if ran, err := r.RunOne(ctx5(t)); ran || err == nil || claims(api) != 0 {
		t.Fatalf("an unlistable set: ran %v err %v claims %d", ran, err, claims(api)) // R-16
	}
	units.liveErr = nil
	for name, free := range map[string]func() (uint64, error){
		"short":      func() (uint64, error) { return 59 << 30, nil },
		"unreadable": func() (uint64, error) { return 0, errors.New("statfs") },
	} {
		r.FreeBytes = free
		if ran, _ := r.RunOne(ctx5(t)); ran || claims(api) != 0 {
			t.Fatalf("%s disk: ran %v claims %d", name, ran, claims(api)) // R-17
		}
	}
	r.FreeBytes = func() (uint64, error) { return 60 << 30, nil }
	if ran, err := r.RunOne(ctx5(t)); !ran || err != nil || claims(api) != 1 {
		t.Fatalf("room for image plus reserve: ran %v err %v claims %d", ran, err, claims(api))
	}
}

func TestParseUnitListKeepsOnlyActiveUnits(t *testing.T) {
	id1, id2, id3 := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	out := "builder-job@" + id1 + ".service loaded active running Builder job\n" +
		"builder-job@" + id2 + ".service loaded failed failed Builder job\n" +
		"builder-job@" + id3 + ".service loaded activating start Builder job\n"
	ids, err := parseUnitList(out)
	if err != nil || len(ids) != 2 || ids[0] != id1 || ids[1] != id3 {
		t.Fatalf("ids = %v, %v", ids, err) // N-3: a failed leftover does not hold the queue
	}
	for _, bad := range []string{"builder-job@x.service loaded active running\n", "other.service loaded active running\n", "builder-job@" + id1 + ".service loaded wedged running\n"} {
		if _, err := parseUnitList(bad); err == nil {
			t.Errorf("%q was read as a list", bad)
		}
	}
	if ids, err := parseUnitList(""); err != nil || len(ids) != 0 {
		t.Errorf("empty list = %v, %v", ids, err)
	}
}

func TestAdmissionCollectsGarbageBetweenTheFloors(t *testing.T) {
	// free space between a collection floor (20 GiB) and an image plus the reserve (60 GiB): the runner
	// collects instead of wedging
	r, api, _ := rig(t)
	free := uint64(30 << 30)
	r.FreeBytes = func() (uint64, error) { return free, nil }
	gcs := 0
	r.GC = func(ctx context.Context) error { gcs++; free = 70 << 30; return nil }
	if ran, err := r.RunOne(ctx5(t)); !ran || err != nil || gcs != 1 {
		t.Fatalf("collect then claim: ran %v err %v gcs %d", ran, err, gcs)
	}
	// a collection that does not free enough claims nothing
	r2, api2, _ := rig(t)
	free2 := uint64(30 << 30)
	r2.FreeBytes = func() (uint64, error) { return free2, nil }
	r2.GC = func(ctx context.Context) error { return nil }
	if ran, _ := r2.RunOne(ctx5(t)); ran {
		t.Fatal("claimed with the disk still short")
	}
	for _, e := range func() []string { ev, _ := api2.snapshot(); return ev }() {
		if e == "claim" {
			t.Fatal("the queue was touched")
		}
	}
	_ = api
}

func TestBoundedLogKeepsHeadAndTailAndSaysWhatWasCut(t *testing.T) {
	var out strings.Builder
	b := &BoundedLog{W: &out, Head: 4, Tail: 6}
	b.Write([]byte("HEAD"))
	b.Write([]byte("0123456789"))
	b.Write([]byte("ABCDEF"))
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.HasPrefix(got, "HEAD") || !strings.HasSuffix(got, "ABCDEF") || !strings.Contains(got, "10 bytes of the log were cut here; the last 6 bytes follow") || strings.Contains(got, "0123456789") {
		t.Fatalf("log = %q", got) // N2
	}
	var small strings.Builder
	s := &BoundedLog{W: &small, Head: 4, Tail: 6}
	s.Write([]byte("abcdefgh"))
	s.Close()
	if small.String() != "abcdefgh" {
		t.Fatalf("an uncut log changed: %q", small.String())
	}
}
