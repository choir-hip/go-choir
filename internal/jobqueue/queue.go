// Package jobqueue is the builder's job queue: the `jobs` database, with
// corpusd its only reader and writer (docs/design/builder-service-vm-2026-12-08.md
// sections 0 and 1).
//
// Every transition has one writer and is one conditional UPDATE. The builder's
// calls (heartbeat, result) match on state and lease token; zero rows is
// ErrLeaseGone and changes nothing. The corpusd ticker (Sweep) is the only
// writer of lost and timed_out. Whichever UPDATE commits first wins; the other
// matches zero rows. A lost job is never re-run. The lease is on the database
// clock: no timestamp here comes from a Go clock.
package jobqueue

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type State string

const (
	StateQueued    State = "queued"
	StateClaimed   State = "claimed"
	StateRunning   State = "running"
	StateSucceeded State = "succeeded"
	StateFailed    State = "failed"
	StateCancelled State = "cancelled"
	StateTimedOut  State = "timed_out"
	StateLost      State = "lost"
)

// Terminal reports whether a job in this state never changes again.
func (s State) Terminal() bool {
	switch s {
	case StateSucceeded, StateFailed, StateCancelled, StateTimedOut, StateLost:
		return true
	}
	return false
}

// Bounds on stored bytes and time (not on calls).
const (
	LeaseSeconds           = 300
	DefaultDeadlineSeconds = 2 * 3600
	MaxDeadlineSeconds     = 6 * 3600
	MaxLogBytes            = 64 << 20
	MaxStoreBytes          = 20 << 30
	// MinFreeDiskBytes is the free space the host's database volume keeps:
	// below it a submit is refused and a result keeps its exit code but drops
	// its log, so the jobs database can never starve control and graph, which
	// share that volume.
	MinFreeDiskBytes = 20 << 30
	storeFullMarker  = "[log dropped: store_full]\n"
	Retention        = 14 * 24 * time.Hour
	MaxArgs          = 64
	MaxArgBytes      = 4096
	MaxArgvBytes     = 64 << 10
	MaxListRows      = 200
)

var (
	ErrInvalid     = errors.New("invalid job")
	ErrStoreFull   = errors.New("store_full")
	ErrLeaseGone   = errors.New("lease_gone")
	ErrNotFound    = errors.New("job not found")
	ErrLogTooLarge = errors.New("log_too_large")
)

type invalidError string

func (e invalidError) Error() string        { return string(e) }
func (e invalidError) Is(target error) bool { return target == ErrInvalid }

func invalid(format string, args ...any) error { return invalidError(fmt.Sprintf(format, args...)) }

var (
	laneRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
	commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)
	idRE     = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// Job is what a submitter sees. It never carries the lease token or the log.
type Job struct {
	ID              string     `json:"id"`
	Submitter       string     `json:"submitter"`
	Lane            string     `json:"lane"`
	Commit          string     `json:"commit"`
	Argv            []string   `json:"argv"`
	State           State      `json:"state"`
	DeadlineSeconds int        `json:"deadline_seconds"`
	CancelRequested bool       `json:"cancel_requested"`
	ExitCode        *int       `json:"exit_code,omitempty"`
	LogBytes        int64      `json:"log_bytes"`
	CreatedAt       time.Time  `json:"created_at"`
	ClaimedAt       *time.Time `json:"claimed_at,omitempty"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
	DeadlineAt      *time.Time `json:"deadline_at,omitempty"`
}

type SubmitRequest struct {
	Submitter       string
	Lane            string
	Commit          string
	Argv            []string
	DeadlineSeconds int
}

// Claimed is the builder's view of a job it holds.
type Claimed struct {
	Job          *Job   `json:"job"`
	LeaseToken   string `json:"lease_token"`
	LeaseSeconds int    `json:"lease_seconds"`
}

type Beat struct {
	State           State `json:"state"`
	CancelRequested bool  `json:"cancel_requested"`
	LeaseSeconds    int   `json:"lease_seconds"`
}

type Queue struct {
	db *sql.DB
	// storeBytes reads the size of the jobs database (replaced in tests).
	// It runs on the transaction that holds the growth lock: a read on another
	// pool connection could wait for a connection the waiting writers hold.
	storeBytes func(context.Context, *sql.Tx) (int64, error)
	// diskFree is the free bytes of the volume the databases live on; nil
	// means the floor is not checked (a caller that never set one).
	diskFree func() (int64, error)
}

// SetDiskFloor makes submits and logs obey MinFreeDiskBytes on the volume
// that holds path (the host's PostgreSQL data directory).
func (q *Queue) SetDiskFloor(path string) {
	q.diskFree = func() (int64, error) { return freeBytes(path) }
}

// room reports whether the store may grow: under its own bound and with the
// disk's floor kept. A reading that fails is an error, not room.
func (q *Queue) room(ctx context.Context, tx *sql.Tx) (bool, error) {
	size, err := q.storeBytes(ctx, tx)
	if err != nil {
		return false, err
	}
	if size >= MaxStoreBytes {
		return false, nil
	}
	if q.diskFree != nil {
		free, err := q.diskFree()
		if err != nil {
			return false, err
		}
		if free < MinFreeDiskBytes {
			return false, nil
		}
	}
	return true, nil
}

// lockGrowth serializes the writers that grow the store, so the check in
// room and the insert that follows are one step: the bound is then
// overshot by at most the one row (or one log, at most MaxLogBytes) that
// passed it, not by the number of concurrent writers.
func lockGrowth(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7203002)`)
	return err
}

func New(db *sql.DB) *Queue {
	q := &Queue{db: db}
	q.storeBytes = func(ctx context.Context, tx *sql.Tx) (int64, error) {
		var n int64
		err := tx.QueryRowContext(ctx, `SELECT pg_database_size(current_database())`).Scan(&n)
		return n, err
	}
	return q
}

func (q *Queue) Close() error { return q.db.Close() }

const schema = `
CREATE TABLE IF NOT EXISTS jobs (
	id               text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
	submitter        text NOT NULL,
	lane             text NOT NULL,
	commit_sha       text NOT NULL,
	argv             jsonb NOT NULL,
	state            text NOT NULL CHECK (state IN ('queued','claimed','running','succeeded','failed','cancelled','timed_out','lost')),
	deadline_seconds integer NOT NULL CHECK (deadline_seconds BETWEEN 1 AND 21600),
	lease_token      text,
	lease_expires    timestamptz,
	deadline_at      timestamptz,
	cancel_requested boolean NOT NULL DEFAULT false,
	exit_code        integer,
	log_bytes        bigint NOT NULL DEFAULT 0,
	created_at       timestamptz NOT NULL DEFAULT now(),
	claimed_at       timestamptz,
	started_at       timestamptz,
	finished_at      timestamptz
);
CREATE INDEX IF NOT EXISTS jobs_queued ON jobs (created_at, id) WHERE state = 'queued';
CREATE INDEX IF NOT EXISTS jobs_leased ON jobs (lease_expires) WHERE state IN ('claimed','running');
CREATE INDEX IF NOT EXISTS jobs_finished ON jobs (finished_at) WHERE finished_at IS NOT NULL;
CREATE TABLE IF NOT EXISTS job_logs (
	job_id text PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
	log    bytea NOT NULL
);`

func (q *Queue) Bootstrap(ctx context.Context) error {
	// One advisory lock so two starting processes do not race the DDL.
	conn, err := q.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock(7203001)`); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(7203001)`)
	_, err = conn.ExecContext(ctx, schema)
	return err
}

const cols = `id, submitter, lane, commit_sha, argv, state, deadline_seconds, cancel_requested,
	exit_code, log_bytes, created_at, claimed_at, started_at, finished_at, deadline_at`

type scanner interface{ Scan(...any) error }

func scanJob(s scanner) (*Job, error) {
	var j Job
	var argv []byte
	var exit sql.NullInt32
	var claimed, started, finished, deadline sql.NullTime
	if err := s.Scan(&j.ID, &j.Submitter, &j.Lane, &j.Commit, &argv, &j.State, &j.DeadlineSeconds, &j.CancelRequested,
		&exit, &j.LogBytes, &j.CreatedAt, &claimed, &started, &finished, &deadline); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(argv, &j.Argv); err != nil {
		return nil, err
	}
	if exit.Valid {
		v := int(exit.Int32)
		j.ExitCode = &v
	}
	for _, p := range []struct {
		n sql.NullTime
		t **time.Time
	}{{claimed, &j.ClaimedAt}, {started, &j.StartedAt}, {finished, &j.FinishedAt}, {deadline, &j.DeadlineAt}} {
		if p.n.Valid {
			v := p.n.Time
			*p.t = &v
		}
	}
	return &j, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (r SubmitRequest) check() error {
	if strings.TrimSpace(r.Submitter) == "" {
		return invalid("submitter is required")
	}
	if !laneRE.MatchString(r.Lane) || strings.Contains(r.Lane, "..") || strings.HasSuffix(r.Lane, "/") || strings.HasSuffix(r.Lane, ".lock") {
		return invalid("lane is not a branch name")
	}
	if !commitRE.MatchString(r.Commit) {
		return invalid("commit must be 40 lowercase hex digits")
	}
	if len(r.Argv) == 0 || len(r.Argv) > MaxArgs {
		return invalid("argv takes 1 to %d arguments", MaxArgs)
	}
	total := 0
	for i, a := range r.Argv {
		if (i == 0 && a == "") || len(a) > MaxArgBytes || strings.ContainsRune(a, 0) {
			return invalid("argv[%d] is empty, over %d bytes or holds a NUL", i, MaxArgBytes)
		}
		total += len(a)
	}
	if total > MaxArgvBytes {
		return invalid("argv is over %d bytes", MaxArgvBytes)
	}
	if r.DeadlineSeconds < 0 || r.DeadlineSeconds > MaxDeadlineSeconds {
		return invalid("deadline must be 0 (default) to %d seconds", MaxDeadlineSeconds)
	}
	return nil
}

// Submit queues a job that names a commit already pushed to lane/<Lane>.
func (q *Queue) Submit(ctx context.Context, r SubmitRequest) (*Job, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	if r.DeadlineSeconds == 0 {
		r.DeadlineSeconds = DefaultDeadlineSeconds
	}
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := lockGrowth(ctx, tx); err != nil {
		return nil, err
	}
	if ok, err := q.room(ctx, tx); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrStoreFull
	}
	argv, _ := json.Marshal(r.Argv)
	j, err := scanJob(tx.QueryRowContext(ctx, `INSERT INTO jobs (id, submitter, lane, commit_sha, argv, state, deadline_seconds)
		VALUES ($1,$2,$3,$4,$5,'queued',$6) RETURNING `+cols, randomHex(16), r.Submitter, r.Lane, r.Commit, argv, r.DeadlineSeconds))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return j, nil
}

// Claim hands the oldest queued job to the builder under a fresh lease, or
// returns nil when none waits. FOR UPDATE SKIP LOCKED: two builders never
// receive one job.
func (q *Queue) Claim(ctx context.Context) (*Claimed, error) {
	token := randomHex(32)
	j, err := scanJob(q.db.QueryRowContext(ctx, `UPDATE jobs SET state='claimed', lease_token=$1,
			lease_expires = now() + make_interval(secs => $2), claimed_at = now(),
			deadline_at = now() + make_interval(secs => deadline_seconds)
		WHERE id = (SELECT id FROM jobs WHERE state='queued' ORDER BY created_at, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+cols, token, LeaseSeconds))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Claimed{Job: j, LeaseToken: token, LeaseSeconds: LeaseSeconds}, nil
}

// Heartbeat extends the lease; the first one moves claimed to running. A
// lease or deadline already past on the database clock is refused: only the
// ticker moves such a job (to lost or timed_out), and nothing revives it.
func (q *Queue) Heartbeat(ctx context.Context, id, token string) (*Beat, error) {
	var b Beat
	err := q.db.QueryRowContext(ctx, `UPDATE jobs SET state='running',
			started_at = COALESCE(started_at, now()),
			lease_expires = now() + make_interval(secs => $3)
		WHERE id=$1 AND lease_token=$2 AND state IN ('claimed','running')
			AND lease_expires > now() AND deadline_at > now()
		RETURNING state, cancel_requested`, id, token, LeaseSeconds).Scan(&b.State, &b.CancelRequested)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrLeaseGone
	}
	if err != nil {
		return nil, err
	}
	b.LeaseSeconds = LeaseSeconds
	return &b, nil
}

// Result ends a leased job with the builder's exit code and its whole log.
func (q *Queue) Result(ctx context.Context, id, token string, exitCode int, log []byte) (*Job, error) {
	if len(log) > MaxLogBytes {
		return nil, ErrLogTooLarge
	}
	if log == nil {
		log = []byte{}
	}
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := lockGrowth(ctx, tx); err != nil {
		return nil, err
	}
	// The bound holds where the store grows: a result that finds no room
	// keeps its exit code (the job ran) and drops its log for a marker.
	// A reading that fails is no room either: the outcome is never refused
	// for want of a reading, or every job would end lost.
	if ok, err := q.room(ctx, tx); err != nil || !ok {
		log = []byte(storeFullMarker)
	}
	j, err := scanJob(tx.QueryRowContext(ctx, `UPDATE jobs SET exit_code=$3, finished_at=now(), log_bytes=$4,
			state = CASE WHEN cancel_requested THEN 'cancelled' WHEN $3 = 0 THEN 'succeeded' ELSE 'failed' END
		WHERE id=$1 AND lease_token=$2 AND state IN ('claimed','running')
			AND lease_expires > now() AND deadline_at > now()
		RETURNING `+cols, id, token, exitCode, len(log)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrLeaseGone
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO job_logs (job_id, log) VALUES ($1,$2)`, id, log); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return j, nil
}

// Cancel ends a queued job, asks a leased job to stop (answered in its next
// heartbeat) and leaves a terminal job as it is.
func (q *Queue) Cancel(ctx context.Context, id string) (*Job, error) {
	if !idRE.MatchString(id) {
		return nil, ErrNotFound
	}
	j, err := scanJob(q.db.QueryRowContext(ctx, `UPDATE jobs SET state='cancelled', finished_at=now()
		WHERE id=$1 AND state='queued' RETURNING `+cols, id))
	if err == nil {
		return j, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	j, err = scanJob(q.db.QueryRowContext(ctx, `UPDATE jobs SET cancel_requested=true
		WHERE id=$1 AND state IN ('claimed','running') RETURNING `+cols, id))
	if err == nil {
		return j, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return q.Get(ctx, id) // terminal (or gone): a no-op
}

func (q *Queue) Get(ctx context.Context, id string) (*Job, error) {
	if !idRE.MatchString(id) {
		return nil, ErrNotFound
	}
	j, err := scanJob(q.db.QueryRowContext(ctx, `SELECT `+cols+` FROM jobs WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

// Log returns the log posted with the result (empty before it).
func (q *Queue) Log(ctx context.Context, id string) ([]byte, error) {
	if _, err := q.Get(ctx, id); err != nil {
		return nil, err
	}
	var log []byte
	err := q.db.QueryRowContext(ctx, `SELECT log FROM job_logs WHERE job_id=$1`, id).Scan(&log)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return log, err
}

// List returns the newest jobs first, without logs.
func (q *Queue) List(ctx context.Context, limit int) ([]*Job, error) {
	if limit <= 0 || limit > MaxListRows {
		limit = MaxListRows
	}
	rows, err := q.db.QueryContext(ctx, `SELECT `+cols+` FROM jobs ORDER BY created_at DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// Sweep is the ticker's pass, the only writer of timed_out and lost. A job
// past its deadline is timed_out whatever its lease; one with an expired
// lease and time left is lost.
func (q *Queue) Sweep(ctx context.Context) (lost, timedOut int, err error) {
	res, err := q.db.ExecContext(ctx, `UPDATE jobs SET state='timed_out', finished_at=now()
		WHERE state IN ('claimed','running') AND deadline_at < now()`)
	if err != nil {
		return 0, 0, err
	}
	n, _ := res.RowsAffected()
	timedOut = int(n)
	res, err = q.db.ExecContext(ctx, `UPDATE jobs SET state='lost', finished_at=now()
		WHERE state IN ('claimed','running') AND lease_expires < now()`)
	if err != nil {
		return 0, timedOut, err
	}
	n, _ = res.RowsAffected()
	return int(n), timedOut, nil
}

// Expire deletes terminal jobs (and their logs) past the retention.
func (q *Queue) Expire(ctx context.Context) (int, error) {
	res, err := q.db.ExecContext(ctx, `DELETE FROM jobs WHERE finished_at < now() - make_interval(secs => $1)`, Retention.Seconds())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// Run is the corpusd ticker: every 15 s, one statement each, until ctx ends.
func (q *Queue) Run(ctx context.Context, logf func(string, ...any)) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	expired := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if lost, timedOut, err := q.Sweep(ctx); err != nil {
			logf("jobs ticker: %v", err)
		} else if lost+timedOut > 0 {
			logf("jobs ticker: %d lost, %d timed out", lost, timedOut)
		}
		if time.Since(expired) > time.Hour {
			expired = time.Now()
			if n, err := q.Expire(ctx); err != nil {
				logf("jobs retention: %v", err)
			} else if n > 0 {
				logf("jobs retention: %d expired", n)
			}
		}
	}
}
