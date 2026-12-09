package jobqueue

// Station BV2: the builder's job queue (docs/design/builder-service-vm-2026-12-08.md
// section 0 and 1). Ways it could fail, written before the code; each has the
// test named after it:
//
//	Q1  a submit with a bad lane, a bad commit, no argv, an oversize argv or a
//	    deadline over 6 h is accepted; the default deadline is not 2 h
//	    (TestSubmitValidatesAndDefaults)
//	Q2  a submit is accepted when the jobs database is over its 20 GiB bound
//	    (TestSubmitRefusedWhenStoreFull)
//	Q3  a claim hands out the youngest job, two claims hand out one job, an
//	    empty queue claims something (TestClaimOldestFirstAndOnce,
//	    TestConcurrentClaimsNeverShareAJob)
//	Q4  a heartbeat with the wrong token changes a row; the first heartbeat
//	    does not move claimed to running; a heartbeat does not extend the lease
//	    on the database clock; cancel_requested is not answered
//	    (TestHeartbeat)
//	Q5  a result with the wrong token or a second result lands; exit 0 is not
//	    succeeded, nonzero not failed, a cancel request not cancelled; a log
//	    over 64 MiB is stored (TestResult, TestResultLogBound)
//	Q6  cancel of a queued job leaves it claimable, of a leased job ends it
//	    early, of a terminal job changes it (TestCancel)
//	Q7  the ticker misses an expired lease or a past deadline, touches a live
//	    job, or a result and the ticker both win (TestTicker,
//	    TestResultAndTickerRace)
//	Q8  a lost job is claimed again (TestLostJobIsNotRerun)
//	Q9  retention deletes a live job or keeps an old terminal one, or leaves
//	    its log behind (TestRetention)
//	Q10 a list shows a log, or not newest first (TestList)
//	Q12 a result is refused or dropped when the store is over its bound: the
//	    bound must hold where the store grows (the result's log), the exit
//	    code kept and the log replaced by a marker (TestResultWhenStoreFull)
//	Q13 the host disk's free space under its floor does not refuse a submit
//	    or truncate a log, so jobs could starve control and graph
//	    (TestDiskFloor)
//	Q14 a heartbeat or a result after lease_expires or deadline_at revives
//	    the job before the ticker has moved it (TestExpiredLeaseCannotBeRevived)
//	Q15 concurrent submits at the bound overshoot it by more than one row
//	    (TestSubmitBoundIsAtomic)
//	Q16 the lock and the write run on different pool connections: with a
//	    pool of 8 (corpusd's) and 16 concurrent writers, or a pool of one, a
//	    submit or a result hangs (TestGrowthLockUsesOneConnection)
//	Q17 a disk reading that fails refuses a finished job's result
//	    (TestDiskFloor)
//	Q11 the database accepts a state outside the eight (TestStateConstraint)

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
)

func TestMain(m *testing.M) { os.Exit(dbxtest.Main(m)) }

const commitA = "0123456789abcdef0123456789abcdef01234567"

func newQueue(t *testing.T) *Queue {
	t.Helper()
	q := New(dbxtest.Postgres(t))
	if err := q.Bootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	return q
}

func submit(t *testing.T, q *Queue, argv ...string) *Job {
	t.Helper()
	if len(argv) == 0 {
		argv = []string{"scripts/gates", "--ci"}
	}
	j, err := q.Submit(context.Background(), SubmitRequest{Submitter: "user-1", Lane: "bv2", Commit: commitA, Argv: argv})
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func get(t *testing.T, q *Queue, id string) *Job {
	t.Helper()
	j, err := q.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// sql runs a statement against the queue's database (test-only clock moves).
func exec(t *testing.T, q *Queue, stmt string, args ...any) {
	t.Helper()
	if _, err := q.db.Exec(stmt, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSubmitValidatesAndDefaults(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	ok := SubmitRequest{Submitter: "u", Lane: "bv2", Commit: commitA, Argv: []string{"true"}}
	bad := map[string]func(*SubmitRequest){
		"empty lane":         func(r *SubmitRequest) { r.Lane = "" },
		"dotdot lane":        func(r *SubmitRequest) { r.Lane = "a/../b" },
		"dash lane":          func(r *SubmitRequest) { r.Lane = "-x" },
		"space lane":         func(r *SubmitRequest) { r.Lane = "a b" },
		"short commit":       func(r *SubmitRequest) { r.Commit = "abc" },
		"upper commit":       func(r *SubmitRequest) { r.Commit = strings.ToUpper(commitA) },
		"no argv":            func(r *SubmitRequest) { r.Argv = nil },
		"empty arg0":         func(r *SubmitRequest) { r.Argv = []string{""} },
		"nul in arg":         func(r *SubmitRequest) { r.Argv = []string{"a\x00b"} },
		"too many args":      func(r *SubmitRequest) { r.Argv = make([]string, MaxArgs+1); fill(r.Argv) },
		"huge arg":           func(r *SubmitRequest) { r.Argv = []string{strings.Repeat("x", MaxArgBytes+1)} },
		"deadline over 6 h":  func(r *SubmitRequest) { r.DeadlineSeconds = 6*3600 + 1 },
		"negative deadline":  func(r *SubmitRequest) { r.DeadlineSeconds = -1 },
		"no submitter":       func(r *SubmitRequest) { r.Submitter = "" },
		"argv total too big": func(r *SubmitRequest) { r.Argv = bigArgv() },
	}
	for name, mutate := range bad {
		r := ok
		mutate(&r)
		if _, err := q.Submit(ctx, r); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	j, err := q.Submit(ctx, ok)
	if err != nil {
		t.Fatal(err)
	}
	if j.State != StateQueued || j.DeadlineSeconds != 2*3600 || len(j.ID) != 32 {
		t.Fatalf("job = %+v, want queued, 7200 s, a 128-bit id", j)
	}
	r := ok
	r.DeadlineSeconds = 6 * 3600
	if j, err := q.Submit(ctx, r); err != nil || j.DeadlineSeconds != 6*3600 {
		t.Fatalf("6 h deadline: %v %+v", err, j)
	}
}

func fill(a []string) {
	for i := range a {
		a[i] = "x"
	}
}

func bigArgv() []string {
	a := make([]string, MaxArgs)
	for i := range a {
		a[i] = strings.Repeat("y", MaxArgBytes)
	}
	return a
}

func TestSubmitRefusedWhenStoreFull(t *testing.T) {
	q := newQueue(t)
	q.storeBytes = func(context.Context, *sql.Tx) (int64, error) { return MaxStoreBytes, nil }
	_, err := q.Submit(context.Background(), SubmitRequest{Submitter: "u", Lane: "bv2", Commit: commitA, Argv: []string{"true"}})
	if !errors.Is(err, ErrStoreFull) {
		t.Fatalf("err = %v, want ErrStoreFull", err)
	}
	q.storeBytes = func(context.Context, *sql.Tx) (int64, error) { return MaxStoreBytes - 1, nil }
	if _, err := q.Submit(context.Background(), SubmitRequest{Submitter: "u", Lane: "bv2", Commit: commitA, Argv: []string{"true"}}); err != nil {
		t.Fatalf("under the bound: %v", err)
	}
}

func TestClaimOldestFirstAndOnce(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	if c, err := q.Claim(ctx); err != nil || c != nil {
		t.Fatalf("empty queue claim = %+v, %v; want nil, nil", c, err)
	}
	a, b := submit(t, q, "a"), submit(t, q, "b")
	c1, err := q.Claim(ctx)
	if err != nil || c1 == nil || c1.Job.ID != a.ID {
		t.Fatalf("first claim = %+v, %v; want the oldest job %s", c1, err, a.ID)
	}
	if c1.LeaseToken == "" || c1.LeaseSeconds != 300 {
		t.Fatalf("claim = %+v, want a token and a 300 s lease", c1)
	}
	if c1.Job.State != StateClaimed {
		t.Fatalf("claimed job state = %s", c1.Job.State)
	}
	c2, _ := q.Claim(ctx)
	if c2 == nil || c2.Job.ID != b.ID {
		t.Fatalf("second claim = %+v, want %s", c2, b.ID)
	}
	if c3, _ := q.Claim(ctx); c3 != nil {
		t.Fatalf("third claim = %+v, want none", c3)
	}
	got := get(t, q, a.ID)
	if got.DeadlineAt == nil || got.DeadlineAt.Sub(*got.ClaimedAt) < 7199*time.Second {
		t.Fatalf("deadline_at not set from the claim: %+v", got)
	}
}

func TestConcurrentClaimsNeverShareAJob(t *testing.T) {
	q := newQueue(t)
	const n = 12
	for i := 0; i < n; i++ {
		submit(t, q, fmt.Sprint(i))
	}
	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := q.Claim(context.Background())
			if err != nil {
				t.Error(err)
				return
			}
			if c != nil {
				mu.Lock()
				seen[c.Job.ID]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != n {
		t.Fatalf("claimed %d distinct jobs, want %d", len(seen), n)
	}
	for id, k := range seen {
		if k != 1 {
			t.Fatalf("job %s claimed %d times", id, k)
		}
	}
}

func TestHeartbeat(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	submit(t, q)
	c, _ := q.Claim(ctx)
	if _, err := q.Heartbeat(ctx, c.Job.ID, "wrong"); !errors.Is(err, ErrLeaseGone) {
		t.Fatalf("wrong token: %v, want ErrLeaseGone", err)
	}
	if get(t, q, c.Job.ID).State != StateClaimed {
		t.Fatal("a refused heartbeat changed the job")
	}
	// Shorten the lease so a database-clock extension is visible.
	exec(t, q, `UPDATE jobs SET lease_expires = now() + interval '5 seconds' WHERE id = $1`, c.Job.ID)
	hb, err := q.Heartbeat(ctx, c.Job.ID, c.LeaseToken)
	if err != nil {
		t.Fatal(err)
	}
	if hb.CancelRequested {
		t.Fatal("cancel reported before it was asked")
	}
	var secs float64
	if err := q.db.QueryRow(`SELECT extract(epoch FROM lease_expires - now()) FROM jobs WHERE id = $1`, c.Job.ID).Scan(&secs); err != nil {
		t.Fatal(err)
	}
	if secs < 290 || secs > 301 {
		t.Fatalf("lease has %.0f s left after a heartbeat, want about 300", secs)
	}
	j := get(t, q, c.Job.ID)
	if j.State != StateRunning || j.StartedAt == nil {
		t.Fatalf("first heartbeat: %+v, want running with started_at", j)
	}
	if _, err := q.Cancel(ctx, c.Job.ID); err != nil {
		t.Fatal(err)
	}
	hb, err = q.Heartbeat(ctx, c.Job.ID, c.LeaseToken)
	if err != nil || !hb.CancelRequested {
		t.Fatalf("heartbeat after cancel = %+v, %v; want cancel_requested", hb, err)
	}
}

func TestResult(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		code   int
		cancel bool
		want   State
	}{{"ok", 0, false, StateSucceeded}, {"fail", 3, false, StateFailed}, {"cancelled", 137, true, StateCancelled}} {
		submit(t, q)
		c, _ := q.Claim(ctx)
		if _, err := q.Heartbeat(ctx, c.Job.ID, c.LeaseToken); err != nil {
			t.Fatal(err)
		}
		if tc.cancel {
			if _, err := q.Cancel(ctx, c.Job.ID); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := q.Result(ctx, c.Job.ID, "wrong", tc.code, []byte("x")); !errors.Is(err, ErrLeaseGone) {
			t.Fatalf("%s: wrong token: %v", tc.name, err)
		}
		if get(t, q, c.Job.ID).State.Terminal() {
			t.Fatalf("%s: a refused result ended the job", tc.name)
		}
		j, err := q.Result(ctx, c.Job.ID, c.LeaseToken, tc.code, []byte("line one\nline two\n"))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if j.State != tc.want || j.ExitCode == nil || *j.ExitCode != tc.code || j.FinishedAt == nil {
			t.Fatalf("%s: job = %+v, want %s exit %d", tc.name, j, tc.want, tc.code)
		}
		log, err := q.Log(ctx, c.Job.ID)
		if err != nil || string(log) != "line one\nline two\n" {
			t.Fatalf("%s: log = %q, %v", tc.name, log, err)
		}
		// The log is posted once: a second result is lease_gone and changes nothing.
		if _, err := q.Result(ctx, c.Job.ID, c.LeaseToken, 0, []byte("again")); !errors.Is(err, ErrLeaseGone) {
			t.Fatalf("%s: second result: %v, want ErrLeaseGone", tc.name, err)
		}
		if again, _ := q.Log(ctx, c.Job.ID); string(again) != string(log) {
			t.Fatalf("%s: a second result replaced the log", tc.name)
		}
		if _, err := q.Heartbeat(ctx, c.Job.ID, c.LeaseToken); !errors.Is(err, ErrLeaseGone) {
			t.Fatalf("%s: heartbeat after the result: %v", tc.name, err)
		}
	}
}

func TestResultLogBound(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	submit(t, q)
	c, _ := q.Claim(ctx)
	_, err := q.Result(ctx, c.Job.ID, c.LeaseToken, 0, make([]byte, MaxLogBytes+1))
	if !errors.Is(err, ErrLogTooLarge) {
		t.Fatalf("err = %v, want ErrLogTooLarge", err)
	}
	if get(t, q, c.Job.ID).State.Terminal() {
		t.Fatal("a refused log ended the job")
	}
	if _, err := q.Result(ctx, c.Job.ID, c.LeaseToken, 0, make([]byte, MaxLogBytes)); err != nil {
		t.Fatalf("a log of exactly the bound: %v", err)
	}
}

func TestCancel(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	a := submit(t, q)
	j, err := q.Cancel(ctx, a.ID)
	if err != nil || j.State != StateCancelled || j.FinishedAt == nil {
		t.Fatalf("cancel queued = %+v, %v", j, err)
	}
	if c, _ := q.Claim(ctx); c != nil {
		t.Fatalf("a cancelled job was claimed: %+v", c)
	}
	b := submit(t, q)
	c, _ := q.Claim(ctx)
	j, err = q.Cancel(ctx, b.ID)
	if err != nil || j.State != StateClaimed || !j.CancelRequested {
		t.Fatalf("cancel leased = %+v, %v; want claimed with cancel_requested", j, err)
	}
	if _, err := q.Result(ctx, b.ID, c.LeaseToken, 1, nil); err != nil {
		t.Fatal(err)
	}
	j, err = q.Cancel(ctx, b.ID)
	if err != nil || j.State != StateCancelled {
		t.Fatalf("cancel terminal = %+v, %v; want a no-op returning the state", j, err)
	}
	if _, err := q.Cancel(ctx, strings.Repeat("0", 32)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cancel unknown: %v, want ErrNotFound", err)
	}
	if _, err := q.Cancel(ctx, "not an id"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cancel malformed id: %v, want ErrNotFound", err)
	}
}

func TestTicker(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	live := submit(t, q)
	expired := submit(t, q)
	late := submit(t, q)
	queued := submit(t, q)
	cl, _ := q.Claim(ctx)
	ce, _ := q.Claim(ctx)
	cd, _ := q.Claim(ctx)
	if cl.Job.ID != live.ID || ce.Job.ID != expired.ID || cd.Job.ID != late.ID {
		t.Fatal("claim order is not the submit order")
	}
	exec(t, q, `UPDATE jobs SET lease_expires = now() - interval '1 second' WHERE id = $1`, expired.ID)
	exec(t, q, `UPDATE jobs SET deadline_at = now() - interval '1 second' WHERE id = $1`, late.ID)
	lost, timedOut, err := q.Sweep(ctx)
	if err != nil || lost != 1 || timedOut != 1 {
		t.Fatalf("sweep = %d lost, %d timed out, %v; want 1 and 1", lost, timedOut, err)
	}
	for id, want := range map[string]State{live.ID: StateClaimed, expired.ID: StateLost, late.ID: StateTimedOut, queued.ID: StateQueued} {
		j := get(t, q, id)
		if j.State != want {
			t.Fatalf("job %s = %s, want %s", id, j.State, want)
		}
		if want.Terminal() && j.FinishedAt == nil {
			t.Fatalf("job %s is %s without finished_at", id, want)
		}
	}
	// After the ticker, the builder's calls are lease_gone.
	if _, err := q.Heartbeat(ctx, expired.ID, ce.LeaseToken); !errors.Is(err, ErrLeaseGone) {
		t.Fatalf("heartbeat on a lost job: %v", err)
	}
	if _, err := q.Result(ctx, late.ID, cd.LeaseToken, 0, nil); !errors.Is(err, ErrLeaseGone) {
		t.Fatalf("result on a timed-out job: %v", err)
	}
	// A running job past its deadline is also timed out, and one that is both
	// expired and late is timed out (the deadline is the cause).
	exec(t, q, `UPDATE jobs SET lease_expires = now() - interval '1 second', deadline_at = now() - interval '1 second' WHERE id = $1`, live.ID)
	if lost, timedOut, _ := q.Sweep(ctx); lost != 0 || timedOut != 1 {
		t.Fatalf("sweep both = %d lost, %d timed out; want 0 and 1", lost, timedOut)
	}
	if get(t, q, live.ID).State != StateTimedOut {
		t.Fatal("expired and late job is not timed_out")
	}
}

func TestResultAndTickerRace(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		submit(t, q)
		c, _ := q.Claim(ctx)
		exec(t, q, `UPDATE jobs SET lease_expires = now() - interval '1 second' WHERE id = $1`, c.Job.ID)
		var wg sync.WaitGroup
		var resErr error
		wg.Add(2)
		go func() { defer wg.Done(); _, resErr = q.Result(ctx, c.Job.ID, c.LeaseToken, 0, []byte("log")) }()
		go func() { defer wg.Done(); _, _, _ = q.Sweep(ctx) }()
		wg.Wait()
		j := get(t, q, c.Job.ID)
		log, _ := q.Log(ctx, c.Job.ID)
		switch {
		case resErr == nil && j.State == StateSucceeded && string(log) == "log":
		case errors.Is(resErr, ErrLeaseGone) && j.State == StateLost && len(log) == 0:
		default:
			t.Fatalf("round %d: result err %v, state %s, log %q: not one winner", i, resErr, j.State, log)
		}
	}
}

func TestLostJobIsNotRerun(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	j := submit(t, q)
	q.Claim(ctx)
	exec(t, q, `UPDATE jobs SET lease_expires = now() - interval '1 second' WHERE id = $1`, j.ID)
	q.Sweep(ctx)
	if c, _ := q.Claim(ctx); c != nil {
		t.Fatalf("a lost job was claimed again: %+v", c)
	}
	if get(t, q, j.ID).State != StateLost {
		t.Fatal("not lost")
	}
}

func TestRetention(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	old, fresh, live := submit(t, q), submit(t, q), submit(t, q)
	c1, _ := q.Claim(ctx)
	q.Result(ctx, c1.Job.ID, c1.LeaseToken, 0, []byte("old log"))
	c2, _ := q.Claim(ctx)
	q.Result(ctx, c2.Job.ID, c2.LeaseToken, 0, []byte("fresh log"))
	exec(t, q, `UPDATE jobs SET finished_at = now() - interval '15 days' WHERE id = $1`, old.ID)
	exec(t, q, `UPDATE jobs SET created_at = now() - interval '30 days' WHERE id = $1`, live.ID)
	n, err := q.Expire(ctx)
	if err != nil || n != 1 {
		t.Fatalf("expire = %d, %v; want 1", n, err)
	}
	if _, err := q.Get(ctx, old.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old terminal job: %v, want gone", err)
	}
	var logs int
	if err := q.db.QueryRow(`SELECT count(*) FROM job_logs WHERE job_id = $1`, old.ID).Scan(&logs); err != nil || logs != 0 {
		t.Fatalf("old log rows = %d, %v", logs, err)
	}
	for _, id := range []string{fresh.ID, live.ID} {
		if _, err := q.Get(ctx, id); err != nil {
			t.Fatalf("job %s was expired: %v", id, err)
		}
	}
}

func TestList(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	a, b := submit(t, q), submit(t, q)
	c, _ := q.Claim(ctx)
	q.Result(ctx, c.Job.ID, c.LeaseToken, 0, []byte("big log"))
	jobs, err := q.List(ctx, 0)
	if err != nil || len(jobs) != 2 || jobs[0].ID != b.ID || jobs[1].ID != a.ID {
		t.Fatalf("list = %+v, %v; want newest first", jobs, err)
	}
	if jobs[1].LogBytes != 7 {
		t.Fatalf("log_bytes = %d, want 7", jobs[1].LogBytes)
	}
	if got, _ := q.List(ctx, 1); len(got) != 1 {
		t.Fatalf("limit 1 = %d rows", len(got))
	}
}

func TestStateConstraint(t *testing.T) {
	q := newQueue(t)
	j := submit(t, q)
	if _, err := q.db.Exec(`UPDATE jobs SET state = 'weird' WHERE id = $1`, j.ID); err == nil {
		t.Fatal("the database accepted a ninth state")
	}
	for _, s := range []State{StateQueued, StateClaimed, StateRunning, StateSucceeded, StateFailed, StateCancelled, StateTimedOut, StateLost} {
		if _, err := q.db.Exec(`UPDATE jobs SET state = $2 WHERE id = $1`, j.ID, string(s)); err != nil {
			t.Fatalf("state %s refused: %v", s, err)
		}
	}
}

func TestResultWhenStoreFull(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	submit(t, q)
	c, _ := q.Claim(ctx)
	q.storeBytes = func(context.Context, *sql.Tx) (int64, error) { return MaxStoreBytes, nil }
	j, err := q.Result(ctx, c.Job.ID, c.LeaseToken, 5, []byte("a long log that does not fit"))
	if err != nil {
		t.Fatalf("a full store refused a finished job's result: %v", err)
	}
	if j.State != StateFailed || j.ExitCode == nil || *j.ExitCode != 5 {
		t.Fatalf("job = %+v, want failed with exit 5 kept", j)
	}
	log, _ := q.Log(ctx, c.Job.ID)
	if !strings.Contains(string(log), "store_full") || len(log) > 256 || j.LogBytes != int64(len(log)) {
		t.Fatalf("log = %q (log_bytes %d), want a short store_full marker", log, j.LogBytes)
	}
}

func TestDiskFloor(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	q.diskFree = func() (int64, error) { return MinFreeDiskBytes - 1, nil }
	if _, err := q.Submit(ctx, SubmitRequest{Submitter: "u", Lane: "bv2", Commit: commitA, Argv: []string{"x"}}); !errors.Is(err, ErrStoreFull) {
		t.Fatalf("submit under the disk floor: %v, want ErrStoreFull", err)
	}
	q.diskFree = func() (int64, error) { return MinFreeDiskBytes, nil }
	submit(t, q)
	c, _ := q.Claim(ctx)
	q.diskFree = func() (int64, error) { return 0, nil }
	j, err := q.Result(ctx, c.Job.ID, c.LeaseToken, 0, []byte("log"))
	if err != nil || j.State != StateSucceeded {
		t.Fatalf("result under the disk floor = %+v, %v; want accepted", j, err)
	}
	if log, _ := q.Log(ctx, c.Job.ID); !strings.Contains(string(log), "store_full") {
		t.Fatalf("log under the disk floor = %q, want the marker", log)
	}
	q.diskFree = func() (int64, error) { return 0, errors.New("statfs failed") }
	if _, err := q.Submit(ctx, SubmitRequest{Submitter: "u", Lane: "bv2", Commit: commitA, Argv: []string{"x"}}); err == nil {
		t.Fatal("a disk that cannot be read admitted a submit")
	}
	q.diskFree = func() (int64, error) { return MinFreeDiskBytes, nil }
	submit(t, q)
	c2, _ := q.Claim(ctx)
	q.diskFree = func() (int64, error) { return 0, errors.New("statfs failed") }
	j2, err := q.Result(ctx, c2.Job.ID, c2.LeaseToken, 0, []byte("log"))
	if err != nil || j2.State != StateSucceeded {
		t.Fatalf("a disk that cannot be read refused a finished job's result: %+v, %v", j2, err)
	}
}

func TestExpiredLeaseCannotBeRevived(t *testing.T) {
	q := newQueue(t)
	ctx := context.Background()
	for _, col := range []string{"lease_expires", "deadline_at"} {
		submit(t, q)
		c, _ := q.Claim(ctx)
		exec(t, q, `UPDATE jobs SET `+col+` = now() - interval '1 second' WHERE id = $1`, c.Job.ID)
		if _, err := q.Heartbeat(ctx, c.Job.ID, c.LeaseToken); !errors.Is(err, ErrLeaseGone) {
			t.Fatalf("%s: heartbeat after expiry: %v, want ErrLeaseGone", col, err)
		}
		if _, err := q.Result(ctx, c.Job.ID, c.LeaseToken, 0, []byte("x")); !errors.Is(err, ErrLeaseGone) {
			t.Fatalf("%s: result after expiry: %v, want ErrLeaseGone", col, err)
		}
		if s := get(t, q, c.Job.ID).State; s != StateClaimed {
			t.Fatalf("%s: a refused call moved the job to %s", col, s)
		}
		q.Sweep(ctx)
		if s := get(t, q, c.Job.ID).State; !s.Terminal() {
			t.Fatalf("%s: the ticker left it %s", col, s)
		}
	}
}

func TestSubmitBoundIsAtomic(t *testing.T) {
	q := newQueue(t)
	// The store reports room for exactly one more row: the count of rows the
	// bound lets in is read under the same lock as the insert.
	q.storeBytes = func(ctx context.Context, tx *sql.Tx) (int64, error) {
		var n int64
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM jobs`).Scan(&n); err != nil {
			return 0, err
		}
		return MaxStoreBytes - 1 + n*MaxStoreBytes, nil // full once one row exists
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := q.Submit(context.Background(), SubmitRequest{Submitter: "u", Lane: "bv2", Commit: commitA, Argv: []string{"x"}}); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("%d submits got in past a bound with room for one", ok)
	}
}

// The growth lock and the write must be one connection. With the size read
// on another pool connection, N writers holding all N connections wait for
// the lock while its holder waits for an (N+1)th.
func TestGrowthLockUsesOneConnection(t *testing.T) {
	for _, pool := range []int{1, 8} {
		q := newQueue(t)
		q.db.SetMaxOpenConns(pool)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var wg sync.WaitGroup
		errs := make(chan error, 32)
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := q.Submit(ctx, SubmitRequest{Submitter: "u", Lane: "bv2", Commit: commitA, Argv: []string{"x"}})
				errs <- err
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("pool %d: submit: %v (a hang shows as the deadline)", pool, err)
			}
		}
		// And the results, 16 at once, on leases claimed one by one.
		var claims []*Claimed
		for i := 0; i < 16; i++ {
			c, err := q.Claim(ctx)
			if err != nil || c == nil {
				t.Fatalf("pool %d: claim %d: %v", pool, i, err)
			}
			claims = append(claims, c)
		}
		errs = make(chan error, 32)
		for _, c := range claims {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := q.Result(ctx, c.Job.ID, c.LeaseToken, 0, []byte("log"))
				errs <- err
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("pool %d: result: %v (a hang shows as the deadline)", pool, err)
			}
		}
		cancel()
	}
}
