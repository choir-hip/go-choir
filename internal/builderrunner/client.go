// Package builderrunner is the builder service VM's job runner (station BV3 of
// docs/design/builder-service-vm-2026-12-08.md): it claims one queued job at a
// time through the platform's public name, runs it in a transient systemd unit
// of its own, and posts the result with the log once.
//
// It imports nothing of this repository and only the standard library, so the
// service image's source set is this directory alone
// (nix/services/builder-go-dirs.txt; TestPackageImportsOnlyTheStandardLibrary).
//
// THE ROUTE SHAPES are BV2's as built (lane bv2-queue, internal/proxy/jobs.go and
// internal/platform/jobs_handlers.go at its commit f48b5cec7; read 2026-12-09), all POST under
// /api/platform/operator/builder/, the lease token in the X-Choir-Lease header:
//
//	claim                         -> 200 {"job": null} | {"job": {id, lane, commit, argv, deadline_seconds, ...}, "lease_token", "lease_seconds"}
//	heartbeat?id=ID               -> 200 {"state", "cancel_requested", "lease_seconds"}
//	result?id=ID&exit_code=N      body: the whole log as text/plain (at most 64 MiB) -> 200 job
//	any lease call                -> 409 {"error":"lease_gone"} when the lease is no longer this runner's
//
// The result carries an exit code and a log and nothing else: the server decides the state (a cancel
// asked for becomes cancelled, a deadline or an expired lease is the ticker's). A job the runner could
// not run to its end is posted with exit code -1 and a line in the log that says why.
//
// The three-day version has no bundle and no log streaming (design section 0):
// the job names a commit already pushed to lane/<branch>.
package builderrunner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// RoutePrefix is the operator route group the builder key's scope opens.
const RoutePrefix = "/api/platform/operator/builder/"

// MaxDeadline is the server's maximum job deadline (design section 1).
const MaxDeadline = 6 * time.Hour

// ErrLeaseGone is the platform's typed answer that this runner's lease on the
// job is over (expired, cancelled or finished by the ticker). Nothing about the
// job may be posted after it.
var ErrLeaseGone = errors.New("builder: lease_gone")

var (
	idPattern     = regexp.MustCompile(`^[0-9a-f]{32}$`)
	commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Job is a claimed job.
type Job struct {
	ID              string   `json:"id"`
	LeaseToken      string   `json:"-"` // the claim's, beside the job in the answer
	Lane            string   `json:"lane"`
	HeadCommit      string   `json:"commit"`
	Argv            []string `json:"argv"`
	DeadlineSeconds int      `json:"deadline_seconds"`
}

// Deadline is the job's run time bound.
func (j Job) Deadline() time.Duration { return time.Duration(j.DeadlineSeconds) * time.Second }

// Validate refuses a malformed claim before anything of it is used: the id
// becomes a unit instance name and a directory name, the commit an argument of
// git, the argv a command.
func (j Job) Validate() error {
	switch {
	case !idPattern.MatchString(j.ID):
		return errors.New("job id is not 32 lower-case hex digits")
	case j.LeaseToken == "":
		return errors.New("job has no lease token")
	case !commitPattern.MatchString(j.HeadCommit):
		return errors.New("job head commit is not a 40 digit commit id")
	case len(j.Argv) == 0 || j.Argv[0] == "":
		return errors.New("job has no command")
	case j.DeadlineSeconds <= 0 || j.Deadline() > MaxDeadline:
		return fmt.Errorf("job deadline %d s is outside (0, %d]", j.DeadlineSeconds, int(MaxDeadline/time.Second))
	}
	return nil
}

// Outcome is how the job's unit ended, as far as the runner saw.
type Outcome string

const (
	// OutcomeExited: the command ran to the end; ExitCode is its status.
	OutcomeExited Outcome = "exited"
	// OutcomeTimedOut: the deadline passed and the unit was killed; ExitCode is -1.
	OutcomeTimedOut Outcome = "timed_out"
	// OutcomeCancelled: the platform asked for a stop in a heartbeat answer.
	OutcomeCancelled Outcome = "cancelled"
	// OutcomeKilled: the unit ended by a signal (out of memory, a stop from outside); ExitCode is -1.
	OutcomeKilled Outcome = "killed"
	// OutcomeStartFailed: the unit never ran; ExitCode is -1.
	OutcomeStartFailed Outcome = "start_failed"
)

// Result is what is posted once when a job ends.
type Result struct {
	JobID        string
	LeaseToken   string
	ExitCode     int
	Outcome      Outcome
	Log          string
	LogTruncated bool
}

// HeartbeatAnswer is the platform's answer to a beat.
type HeartbeatAnswer struct {
	CancelRequested bool `json:"cancel_requested"`
}

// API is what the runner needs of the platform; Client is the real one.
type API interface {
	Claim(ctx context.Context) (*Job, error)
	Heartbeat(ctx context.Context, id, token string) (HeartbeatAnswer, error)
	PostResult(ctx context.Context, r Result) error
}

// Client talks to the platform with the builder's API key, held in memory and
// never logged, never written to a file and never given to a job.
type Client struct {
	base string
	key  string
	HTTP *http.Client
}

// NewClient builds a client for the site at base (https, or http to this machine).
func NewClient(base, apiKey string) (*Client, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("server %q is not an http(s) URL", base)
	}
	if u.Scheme == "http" {
		if ip := net.ParseIP(u.Hostname()); (ip == nil || !ip.IsLoopback()) && u.Hostname() != "localhost" {
			return nil, fmt.Errorf("server %q: the builder key is never sent over cleartext to a host that is not this machine", base)
		}
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return nil, errors.New("the API key file is empty")
	}
	return &Client{base: base, key: apiKey, HTTP: &http.Client{Timeout: 5 * time.Minute}}, nil
}

func (c *Client) post(ctx context.Context, route, query, lease, contentType string, body []byte, out any) error {
	target := c.base + RoutePrefix + route
	if query != "" {
		target += "?" + query
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if lease != "" {
		req.Header.Set("X-Choir-Lease", lease)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("POST %s: %w", route, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("POST %s: read answer: %w", route, err)
	}
	if resp.StatusCode == http.StatusConflict {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error == "lease_gone" {
			return ErrLeaseGone
		}
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return fmt.Errorf("POST %s: %d %s", route, resp.StatusCode, msg)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("POST %s: decode answer: %w", route, err)
		}
	}
	return nil
}

// Claim asks for the oldest queued job. (nil, nil) means the queue is empty and
// nothing else does: the answer must carry a "job" member, null or a job.
func (c *Client) Claim(ctx context.Context) (*Job, error) {
	var ans struct {
		Job        json.RawMessage `json:"job"`
		LeaseToken string          `json:"lease_token"`
	}
	if err := c.post(ctx, "claim", "", "", "", nil, &ans); err != nil {
		return nil, err
	}
	if ans.Job == nil {
		return nil, errors.New("POST claim: the answer has no job member")
	}
	if string(bytes.TrimSpace(ans.Job)) == "null" {
		return nil, nil
	}
	var job Job
	if err := json.Unmarshal(ans.Job, &job); err != nil {
		return nil, fmt.Errorf("POST claim: decode job: %w", err)
	}
	job.LeaseToken = ans.LeaseToken
	if err := job.Validate(); err != nil {
		return nil, fmt.Errorf("POST claim: refused a malformed job: %w", err)
	}
	return &job, nil
}

// Heartbeat extends the lease; the answer may ask for a cancel.
func (c *Client) Heartbeat(ctx context.Context, id, token string) (HeartbeatAnswer, error) {
	var ans HeartbeatAnswer
	err := c.post(ctx, "heartbeat", url.Values{"id": {id}}.Encode(), token, "", nil, &ans)
	return ans, err
}

// PostResult posts the end of a job, with its log, once: the exit code in the
// query, the whole log as the body. A log that was cut to its tail says so in
// its first line.
func (c *Client) PostResult(ctx context.Context, r Result) error {
	log := r.Log
	if r.LogTruncated {
		log = "builder: the log was cut to its last " + strconv.Itoa(len(r.Log)) + " bytes\n" + log
	}
	q := url.Values{"id": {r.JobID}, "exit_code": {strconv.Itoa(r.ExitCode)}}
	return c.post(ctx, "result", q.Encode(), r.LeaseToken, "text/plain; charset=utf-8", []byte(log), nil)
}
