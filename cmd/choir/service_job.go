package main

// `choir service job submit|list|result|cancel`: the builder service VM's job
// queue (docs/design/builder-service-vm-2026-12-08.md section 3). A job runs
// an argv on a commit already pushed to lane/<branch>; there is no bundle and
// no uncommitted change. The key holds service:jobs (or the broad runtime
// scopes) on a platform operator account; the server decides admission.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	serviceJobsRoute = "/api/platform/operator/jobs"
	serviceJobRoute  = "/api/platform/operator/job"
	serviceJobCLI    = "the platform operator path: it runs on a platform operator's key and names a lane of the local checkout, and a hosted MCP server must not hold platform authority"
	// jobDidNotRun is the exit code of --follow when the job did not run to
	// the end (cancelled, timed_out, lost); the state is the last stderr line.
	jobDidNotRun = 255
)

// jobPollInterval is how often --follow reads the job (replaced in tests).
var jobPollInterval = 5 * time.Second

var serviceJobID = regexp.MustCompile(`^[0-9a-f]{32}$`)

var serviceJobScopes = []string{"service:jobs"}

type serviceJobView struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	ExitCode *int   `json:"exit_code"`
}

// serviceJobOutcome is a handler's result for the commands that print more
// than the server's JSON: the raw answer, a log to print and an exit code.
type serviceJobOutcome struct {
	raw  json.RawMessage
	log  []byte // printed to stdout when printLog
	code int
	// stateLine is the last stderr line, set when a followed job did not run
	// to the end.
	stateLine string
	printLog  bool
	jsonOut   bool // print raw as JSON (the commands that do not print the log)
}

func serviceJobCommands() []*command {
	return []*command{
		{
			path: []string{"service", "job", "submit"}, summary: "Run an argv on the builder service VM, on a commit already pushed to lane/<branch>; --follow waits and exits with the job's exit code (255 if it did not run to the end, the state on stderr)",
			params: []param{
				pStr("lane", "The lane's branch: lane/<name> on origin (a name or lane/<name>)").req().orSay("choir service job submit --lane <branch> [--deadline 2h] [--follow] -- <argv...>"),
				pDuration("deadline", "Time the job may run once claimed (default 2h, at most 6h)"),
				pBool("follow", "Poll until the job ends, print its log, exit with its exit code"),
				pList("argv", "The command and its arguments, after --").rest().req().orSay("choir service job submit --lane <branch> -- <argv...>"),
			},
			scopes: serviceJobScopes, cliOnly: serviceJobCLI, afterDash: true,
			handler: serviceJobSubmit, render: serviceJobRender,
		},
		{
			path: []string{"service", "job", "list"}, summary: "The builder queue's newest jobs (no logs)",
			params: []param{pInt("limit", "How many jobs (at most 200)")},
			scopes: serviceJobScopes, readOnly: true, cliOnly: serviceJobCLI,
			handler: func(x *call) (any, error) {
				path := serviceJobsRoute
				if n := x.num("limit"); n > 0 {
					path += fmt.Sprintf("?limit=%d", n)
				}
				return serviceJobJSON(getRaw(x, path))
			},
			render: serviceJobRender,
		},
		{
			path: []string{"service", "job", "result"}, summary: "One job's state and exit code; --log prints its log (posted once, with the result) instead",
			params: []param{
				pStr("id", "The job id").one().req().orSay("choir service job result <id> [--log]"),
				pBool("log", "Print the job's log to stdout"),
			},
			scopes: serviceJobScopes, readOnly: true, cliOnly: serviceJobCLI,
			handler: func(x *call) (any, error) {
				id, err := serviceJobIDArg(x)
				if err != nil {
					return nil, err
				}
				raw, err := getRaw(x, serviceJobRoute+"?id="+id)
				if err != nil {
					return nil, err
				}
				out := &serviceJobOutcome{raw: raw.(json.RawMessage), jsonOut: true}
				if x.flag("log") {
					logBytes, err := serviceJobLog(x, id)
					if err != nil {
						return nil, err
					}
					out.log, out.printLog, out.jsonOut = logBytes, true, false
				}
				return out, nil
			},
			render: serviceJobRender,
		},
		{
			path: []string{"service", "job", "cancel"}, summary: "Cancel a job: a queued one ends at once, a running one is stopped by the builder at its next heartbeat, an ended one is left as it is",
			params: []param{pStr("id", "The job id").one().req().orSay("choir service job cancel <id>")},
			scopes: serviceJobScopes, destructive: true, idempotent: true, cliOnly: serviceJobCLI,
			handler: func(x *call) (any, error) {
				id, err := serviceJobIDArg(x)
				if err != nil {
					return nil, err
				}
				return serviceJobJSON(sendRaw(x, http.MethodPost, serviceJobRoute+"?id="+id, nil))
			},
			render: serviceJobRender,
		},
	}
}

func serviceJobJSON(v any, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return &serviceJobOutcome{raw: v.(json.RawMessage), jsonOut: true}, nil
}

func serviceJobIDArg(x *call) (string, error) {
	id := x.trim("id")
	if !serviceJobID.MatchString(id) {
		return "", usagef("job id must be 32 lowercase hex digits")
	}
	return id, nil
}

func serviceJobLog(x *call, id string) ([]byte, error) {
	return x.c.doRawBytes(http.MethodGet, serviceJobRoute+"/log?id="+id, nil)
}

func serviceJobRender(w io.Writer, result any, x *call) int {
	out, ok := result.(*serviceJobOutcome)
	if !ok {
		return writeJSON(w, result)
	}
	code := out.code
	if out.jsonOut {
		var buf bytes.Buffer
		if err := json.Indent(&buf, out.raw, "", "  "); err != nil {
			buf.Write(out.raw)
		}
		buf.WriteByte('\n')
		_, _ = w.Write(buf.Bytes())
	}
	if out.printLog {
		_, _ = w.Write(out.log)
	}
	if out.stateLine != "" {
		fmt.Fprintln(x.c.stderr, out.stateLine)
	}
	return code
}

func gitOutput(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// serviceJobCommit is the commit to run: HEAD of a clean tree, which
// origin/lane/<lane> already holds.
func serviceJobCommit(lane string) (string, error) {
	if status, err := gitOutput("status", "--porcelain"); err != nil {
		return "", err
	} else if status != "" {
		return "", usagef("the tree has uncommitted changes; commit and push them to lane/%s first (a job runs a pushed commit, never a working tree)", lane)
	}
	head, err := gitOutput("rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	ref := "refs/remotes/origin/lane/" + lane
	if _, err := gitOutput("rev-parse", "--verify", "--quiet", ref); err != nil {
		return "", usagef("lane/%s is not pushed to origin (no %s); push it first", lane, ref)
	}
	if _, err := gitOutput("merge-base", "--is-ancestor", head, ref); err != nil {
		return "", usagef("HEAD %s is not pushed to lane/%s; push it first (after a fetch, if another checkout pushed)", head[:12], lane)
	}
	return head, nil
}

func serviceJobSubmit(x *call) (any, error) {
	lane := strings.TrimPrefix(x.trim("lane"), "lane/")
	argv := x.list("argv")
	if lane == "" || len(argv) == 0 {
		return nil, usagef("--lane and the argv after -- are required")
	}
	commit, err := serviceJobCommit(lane)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"lane": lane, "commit": commit, "argv": argv}
	if d := x.dur("deadline"); d > 0 {
		body["deadline_seconds"] = int(d / time.Second)
	}
	raw, err := sendRaw(x, http.MethodPost, serviceJobsRoute, body)
	if err != nil {
		return nil, err
	}
	out := &serviceJobOutcome{raw: raw.(json.RawMessage), jsonOut: true}
	if !x.flag("follow") {
		return out, nil
	}
	var job serviceJobView
	if err := json.Unmarshal(out.raw, &job); err != nil || !serviceJobID.MatchString(job.ID) {
		return nil, fmt.Errorf("the server's answer names no job: %s", truncate(string(out.raw), 200))
	}
	fmt.Fprintf(x.c.stderr, "job %s queued\n", job.ID)
	// From here the job exists: whatever goes wrong, the answer is "did not
	// run to the end known" (255 and the state unknown), never a code that
	// could be a job's own.
	unknown := func(err error) (any, error) {
		return &serviceJobOutcome{code: jobDidNotRun,
			stateLine: fmt.Sprintf("job %s state: unknown (%v); `choir service job result %s` is the authority", job.ID, err, job.ID)}, nil
	}
	for {
		raw, err := getRaw(x, serviceJobRoute+"?id="+job.ID)
		if err != nil {
			return unknown(err)
		}
		if err := json.Unmarshal(raw.(json.RawMessage), &job); err != nil {
			return unknown(err)
		}
		switch job.State {
		case "queued", "claimed", "running":
			time.Sleep(jobPollInterval)
			continue
		}
		break
	}
	logBytes, err := serviceJobLog(x, job.ID)
	if err != nil {
		fmt.Fprintf(x.c.stderr, "the log could not be read: %v\n", err)
	}
	out = &serviceJobOutcome{log: logBytes, printLog: true}
	switch {
	case job.State == "succeeded" || job.State == "failed":
		// A failed job with no exit code, and a code of 255 or more (255 is
		// "did not run to the end"), are 254.
		code := 254
		if job.ExitCode != nil {
			code = *job.ExitCode
		}
		if code < 0 || code > 254 || (job.State == "failed" && code == 0) {
			code = 254
		}
		out.code = code
	default:
		out.code = jobDidNotRun
		out.stateLine = fmt.Sprintf("job %s state: %s", job.ID, job.State)
	}
	return out, nil
}
