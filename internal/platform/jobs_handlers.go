package platform

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/jobqueue"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// The builder queue's internal routes (docs/design/builder-service-vm-2026-12-08.md).
// The proxy gates every one (an operator-roster account; the submitter routes
// by the service:jobs scope or the owner's session, the builder routes by
// service:builder) and corpusd takes only the host-internal credential. The
// submitter's id arrives in X-Choir-Submitter, set by the proxy, never read
// from a body; the builder's lease token in X-Choir-Lease.
const (
	JobsPath             = "/internal/platform/operator/jobs"
	JobPath              = "/internal/platform/operator/job"
	JobLogPath           = "/internal/platform/operator/job/log"
	BuilderClaimPath     = "/internal/platform/operator/builder/claim"
	BuilderHeartbeatPath = "/internal/platform/operator/builder/heartbeat"
	BuilderResultPath    = "/internal/platform/operator/builder/result"

	jobsMaxBody = 128 << 10
)

// ConfigureJobs gives the handler its queue (the `jobs` database).
// It may be called after corpusd is serving (the database is opened in the
// background until it opens).
func (h *Handler) ConfigureJobs(q *jobqueue.Queue) { h.jobs.Store(q) }

// RegisterJobRoutes registers the queue's routes on corpusd's server.
func RegisterJobRoutes(s *server.Server, h *Handler) {
	s.HandleFunc(JobsPath, h.HandleJobs)
	s.HandleFunc(JobPath, h.HandleJob)
	s.HandleFunc(JobLogPath, h.HandleJobLog)
	s.HandleFunc(BuilderClaimPath, h.HandleBuilderClaim)
	s.HandleFunc(BuilderHeartbeatPath, h.HandleBuilderHeartbeat)
	s.HandleFunc(BuilderResultPath, h.HandleBuilderResult)
}

// jobsGate answers the method, host and configuration refusals; true means
// the request was refused.
func (h *Handler) jobsGate(w http.ResponseWriter, r *http.Request, methods ...string) (*jobqueue.Queue, bool) {
	ok := false
	for _, m := range methods {
		ok = ok || r.Method == m
	}
	if !ok {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return nil, true
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return nil, true
	}
	q := h.jobs.Load()
	if q == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "jobs_unavailable"})
		return nil, true
	}
	return q, false
}

func jobsFail(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, jobqueue.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
	case errors.Is(err, jobqueue.ErrNotFound):
		writeJSON(w, http.StatusNotFound, apiError{Error: "job not found"})
	case errors.Is(err, jobqueue.ErrLeaseGone):
		writeJSON(w, http.StatusConflict, apiError{Error: "lease_gone"})
	case errors.Is(err, jobqueue.ErrStoreFull):
		writeJSON(w, http.StatusInsufficientStorage, apiError{Error: "store_full"})
	case errors.Is(err, jobqueue.ErrLogTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "log_too_large"})
	default:
		log.Printf("corpusd: jobs %s: %v", what, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "job queue failed"})
	}
}

// HandleJobs serves POST (submit) and GET (list).
func (h *Handler) HandleJobs(w http.ResponseWriter, r *http.Request) {
	q, refused := h.jobsGate(w, r, http.MethodGet, http.MethodPost)
	if refused {
		return
	}
	if r.Method == http.MethodGet {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		jobs, err := q.List(r.Context(), limit)
		if err != nil {
			jobsFail(w, "list", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
		return
	}
	var req struct {
		Lane            string   `json:"lane"`
		Commit          string   `json:"commit"`
		Argv            []string `json:"argv"`
		DeadlineSeconds int      `json:"deadline_seconds"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, jobsMaxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.More() {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	job, err := q.Submit(r.Context(), jobqueue.SubmitRequest{
		Submitter: strings.TrimSpace(r.Header.Get("X-Choir-Submitter")),
		Lane:      req.Lane, Commit: req.Commit, Argv: req.Argv, DeadlineSeconds: req.DeadlineSeconds,
	})
	if err != nil {
		jobsFail(w, "submit", err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// HandleJob serves GET (result) and POST (cancel), the id in the query.
func (h *Handler) HandleJob(w http.ResponseWriter, r *http.Request) {
	q, refused := h.jobsGate(w, r, http.MethodGet, http.MethodPost)
	if refused {
		return
	}
	id := r.URL.Query().Get("id")
	var job *jobqueue.Job
	var err error
	if r.Method == http.MethodGet {
		job, err = q.Get(r.Context(), id)
	} else {
		job, err = q.Cancel(r.Context(), id)
	}
	if err != nil {
		jobsFail(w, "job", err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// HandleJobLog serves the whole log posted with the result, as text.
func (h *Handler) HandleJobLog(w http.ResponseWriter, r *http.Request) {
	q, refused := h.jobsGate(w, r, http.MethodGet)
	if refused {
		return
	}
	logBytes, err := q.Log(r.Context(), r.URL.Query().Get("id"))
	if err != nil {
		jobsFail(w, "log", err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(logBytes)
}

// HandleBuilderClaim serves POST: the oldest queued job under a new lease, or {"job":null}.
func (h *Handler) HandleBuilderClaim(w http.ResponseWriter, r *http.Request) {
	q, refused := h.jobsGate(w, r, http.MethodPost)
	if refused {
		return
	}
	c, err := q.Claim(r.Context())
	if err != nil {
		jobsFail(w, "claim", err)
		return
	}
	if c == nil {
		writeJSON(w, http.StatusOK, map[string]any{"job": nil})
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// HandleBuilderHeartbeat serves POST: extends the lease, answers cancel_requested.
func (h *Handler) HandleBuilderHeartbeat(w http.ResponseWriter, r *http.Request) {
	q, refused := h.jobsGate(w, r, http.MethodPost)
	if refused {
		return
	}
	beat, err := q.Heartbeat(r.Context(), r.URL.Query().Get("id"), r.Header.Get("X-Choir-Lease"))
	if err != nil {
		jobsFail(w, "heartbeat", err)
		return
	}
	writeJSON(w, http.StatusOK, beat)
}

// HandleBuilderResult serves POST: the exit code in the query, the whole log
// as the body (at most 64 MiB).
func (h *Handler) HandleBuilderResult(w http.ResponseWriter, r *http.Request) {
	q, refused := h.jobsGate(w, r, http.MethodPost)
	if refused {
		return
	}
	code64, err := strconv.ParseInt(r.URL.Query().Get("exit_code"), 10, 32)
	code := int(code64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "exit_code must be a 32-bit integer"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, jobqueue.MaxLogBytes+1))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "log_too_large"})
		return
	}
	job, err := q.Result(r.Context(), r.URL.Query().Get("id"), r.Header.Get("X-Choir-Lease"), code, body)
	if err != nil {
		jobsFail(w, "result", err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}
