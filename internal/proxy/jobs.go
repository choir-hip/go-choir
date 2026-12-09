package proxy

import (
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/jobqueue"
	"github.com/yusefmosiah/go-choir/internal/platform"
)

// The builder queue's platform routes (docs/design/builder-service-vm-2026-12-08.md
// sections 2 and 3). Two key scopes, each with its own exact table, as K1's
// operator:podcasts has (podcast_clips.go):
//
//	service:jobs     submitters   POST jobs, GET jobs, GET job, POST job (cancel), GET job/log
//	service:builder  the runner   POST builder/claim, builder/heartbeat, builder/result
//
// Every route passes authorizePlatformOperator (a passkey session, or an API
// key not bound to a computer, on the operator roster). The builder routes
// also need the service:builder scope itself: the broad runtime scopes, which
// pass the submitter routes, do not make a caller the builder. corpusd takes
// the account id from X-Choir-Submitter, which this handler sets from the
// authenticated account and never copies from the caller.

const (
	jobsOperatorPrefix = "/api/platform/operator/"
	jobsMaxBody        = 128 << 10
	jobsMaxLogBody     = jobqueue.MaxLogBytes + 1 // the reader errors only past the limit; the queue refuses a log over the bound
)

var jobIDParam = regexp.MustCompile(`^[0-9a-f]{32}$`)
var leaseParam = regexp.MustCompile(`^[0-9a-f]{1,128}$`)

// jobsRoutes maps an operator path and method to corpusd's route. builder is
// true for the runner's routes.
var jobsRoutes = map[string]struct {
	methods map[string]string
	builder bool
}{
	jobsOperatorPrefix + "jobs":              {methods: map[string]string{http.MethodGet: platform.JobsPath, http.MethodPost: platform.JobsPath}},
	jobsOperatorPrefix + "job":               {methods: map[string]string{http.MethodGet: platform.JobPath, http.MethodPost: platform.JobPath}},
	jobsOperatorPrefix + "job/log":           {methods: map[string]string{http.MethodGet: platform.JobLogPath}},
	jobsOperatorPrefix + "builder/claim":     {methods: map[string]string{http.MethodPost: platform.BuilderClaimPath}, builder: true},
	jobsOperatorPrefix + "builder/heartbeat": {methods: map[string]string{http.MethodPost: platform.BuilderHeartbeatPath}, builder: true},
	jobsOperatorPrefix + "builder/result":    {methods: map[string]string{http.MethodPost: platform.BuilderResultPath}, builder: true},
}

// The two frozen lists the gate reads: exact method and path pairs, not
// derived from jobsRoutes, so a route added there is refused to both scopes
// until someone adds it here.
var jobsSubmitterKeyRoutes = map[string]bool{
	http.MethodPost + " " + jobsOperatorPrefix + "jobs":   true,
	http.MethodGet + " " + jobsOperatorPrefix + "jobs":    true,
	http.MethodGet + " " + jobsOperatorPrefix + "job":     true,
	http.MethodPost + " " + jobsOperatorPrefix + "job":    true,
	http.MethodGet + " " + jobsOperatorPrefix + "job/log": true,
}

var jobsBuilderKeyRoutes = map[string]bool{
	http.MethodPost + " " + jobsOperatorPrefix + "builder/claim":     true,
	http.MethodPost + " " + jobsOperatorPrefix + "builder/heartbeat": true,
	http.MethodPost + " " + jobsOperatorPrefix + "builder/result":    true,
}

// jobsQueryParams are the query parameters each route forwards.
var jobsQueryParams = map[string][]string{
	jobsOperatorPrefix + "jobs":              {"limit"},
	jobsOperatorPrefix + "job":               {"id"},
	jobsOperatorPrefix + "job/log":           {"id"},
	jobsOperatorPrefix + "builder/heartbeat": {"id"},
	jobsOperatorPrefix + "builder/result":    {"id", "exit_code"},
}

func isJobsOperatorPath(path string) bool {
	_, ok := jobsRoutes[path]
	return ok
}

func jobsSubmitterKeyRoute(r *http.Request) bool {
	return r != nil && r.URL != nil && jobsSubmitterKeyRoutes[r.Method+" "+r.URL.Path]
}

func jobsBuilderKeyRoute(r *http.Request) bool {
	return r != nil && r.URL != nil && jobsBuilderKeyRoutes[r.Method+" "+r.URL.Path]
}

// HandlePlatformOperatorJobs serves the queue's routes.
func (h *Handler) HandlePlatformOperatorJobs(w http.ResponseWriter, r *http.Request) {
	route := jobsRoutes[r.URL.Path]
	target, ok := route.methods[r.Method]
	if !ok {
		if _, err := h.authenticate(r); err != nil {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
			return
		}
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, ok := h.authorizePlatformOperator(w, r)
	if !ok {
		return
	}
	// The submitter routes: the owner's session, or a key that holds the
	// queue's own scope. A roster key with only the broad runtime scopes
	// passed the gate above for other routes; it does not become a submitter.
	if !route.builder && authResult.AuthMethod == "api_key" && !hasAPIKeyScope(authResult.Scopes, auth.JobsScope) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "missing required scope: " + auth.JobsScope})
		return
	}
	if route.builder && (authResult.AuthMethod != "api_key" || !hasAPIKeyScope(authResult.Scopes, auth.BuilderScope)) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "missing required scope: " + auth.BuilderScope})
		return
	}

	// Only the parameters of the route reach corpusd, and the id is checked.
	q := url.Values{}
	for _, k := range jobsQueryParams[r.URL.Path] {
		if v := strings.TrimSpace(r.URL.Query().Get(k)); v != "" {
			q.Set(k, v)
		}
	}
	if r.URL.Path == jobsOperatorPrefix+"builder/result" {
		if _, err := strconv.ParseInt(q.Get("exit_code"), 10, 32); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "exit_code must be a 32-bit integer"})
			return
		}
	}
	if id := q.Get("id"); id != "" && !jobIDParam.MatchString(id) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid job id"})
		return
	}
	headers := map[string]string{}
	if route.builder {
		lease := strings.TrimSpace(r.Header.Get("X-Choir-Lease"))
		if lease != "" && !leaseParam.MatchString(lease) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid lease"})
			return
		}
		if lease != "" {
			headers["X-Choir-Lease"] = lease
		}
	} else {
		headers["X-Choir-Submitter"] = authResult.UserID
	}
	if enc := q.Encode(); enc != "" {
		target += "?" + enc
	}

	var body []byte
	if r.Method != http.MethodGet {
		limit := int64(jobsMaxBody)
		if r.URL.Path == jobsOperatorPrefix+"builder/result" {
			limit = jobsMaxLogBody
		}
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		if err != nil {
			writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "request body too large"})
			return
		}
	}
	// The builder's calls are frequent and quiet; submitters' are logged.
	if !route.builder {
		log.Printf("proxy: builder queue %s %s by account %s via %s", r.Method, r.URL.Path, authResult.UserID, authResult.AuthMethod)
	}

	if r.URL.Path == jobsOperatorPrefix+"job/log" {
		status, contentType, raw, err := h.corpusdFetch(r.Context(), target, int64(jobsMaxLogBody)+1<<20)
		if err != nil {
			log.Printf("proxy: builder queue log: %v", err)
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "job queue unavailable"})
			return
		}
		if contentType == "" {
			contentType = "application/json"
		}
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = w.Write(raw)
		return
	}
	contentType := ""
	if r.Method != http.MethodGet && r.URL.Path != jobsOperatorPrefix+"builder/result" {
		contentType = "application/json"
	}
	if r.URL.Path == jobsOperatorPrefix+"builder/result" {
		contentType = "text/plain; charset=utf-8"
	}
	status, raw, err := h.corpusdCallHeaders(r.Context(), r.Method, target, contentType, headers, body)
	if err != nil {
		log.Printf("proxy: builder queue call: %v", err)
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "job queue unavailable"})
		return
	}
	relayJSON(w, status, raw)
}
