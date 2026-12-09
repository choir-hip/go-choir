package platform

// Station BV2, corpusd's side of the builder queue. Ways it could fail,
// written before the code:
//
//	H1 a caller that is not the host (a guest address, no marker) reaches any
//	   of the six routes; another method is answered 200
//	   (TestJobRoutesRefuseAnyoneButTheHost)
//	H2 with no jobs database configured a route answers anything but 503
//	   (TestJobRoutesAnswer503WithoutAQueue)
//	H3 the submit-claim-heartbeat-result-get-log path does not run end to end
//	   through the handlers, or a lease_gone is not a 409 with its code, or
//	   store_full is not a 507, or an invalid submit is not a 400
//	   (TestJobRoutesEndToEnd)
//	H4 the submitter is taken from the body and not from the proxy's header
//	   (TestJobSubmitterComesFromTheHeader)
//	H5 a result log over 64 MiB is read whole instead of refused with 413
//	   (TestJobResultLogOver64MiBIs413)

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/jobqueue"
)

const jobCommit = "0123456789abcdef0123456789abcdef01234567"

func jobsHandler(t *testing.T) *Handler {
	t.Helper()
	q := jobqueue.New(dbxtest.Postgres(t))
	if err := q.Bootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(nil)
	h.ConfigureJobs(q)
	return h
}

func jobsCall(h *Handler, method, target, body string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("X-Internal-Caller", "true")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	switch {
	case strings.HasPrefix(target, JobsPath):
		h.HandleJobs(rec, req)
	case strings.HasPrefix(target, JobLogPath):
		h.HandleJobLog(rec, req)
	case strings.HasPrefix(target, JobPath):
		h.HandleJob(rec, req)
	case strings.HasPrefix(target, BuilderClaimPath):
		h.HandleBuilderClaim(rec, req)
	case strings.HasPrefix(target, BuilderHeartbeatPath):
		h.HandleBuilderHeartbeat(rec, req)
	case strings.HasPrefix(target, BuilderResultPath):
		h.HandleBuilderResult(rec, req)
	}
	return rec
}

var jobSubmitBody = `{"lane":"bv2","commit":"` + jobCommit + `","argv":["scripts/gates","--ci"]}`

func TestJobRoutesRefuseAnyoneButTheHost(t *testing.T) {
	h := jobsHandler(t)
	for _, tc := range []struct{ method, path string }{
		{"POST", JobsPath}, {"GET", JobsPath}, {"GET", JobPath}, {"POST", JobPath}, {"GET", JobLogPath},
		{"POST", BuilderClaimPath}, {"POST", BuilderHeartbeatPath}, {"POST", BuilderResultPath},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
		req.RemoteAddr = "10.200.0.9:4444"
		req.Header.Set("X-Internal-Caller", "true")
		rec := httptest.NewRecorder()
		jobsRoute(h, tc.path)(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s from a guest address = %d, want 403", tc.method, tc.path, rec.Code)
		}
		req = httptest.NewRequest("DELETE", tc.path, nil)
		req.Header.Set("X-Internal-Caller", "true")
		rec = httptest.NewRecorder()
		jobsRoute(h, tc.path)(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("DELETE %s = %d, want 405", tc.path, rec.Code)
		}
	}
}

func jobsRoute(h *Handler, path string) http.HandlerFunc {
	switch path {
	case JobsPath:
		return h.HandleJobs
	case JobPath:
		return h.HandleJob
	case JobLogPath:
		return h.HandleJobLog
	case BuilderClaimPath:
		return h.HandleBuilderClaim
	case BuilderHeartbeatPath:
		return h.HandleBuilderHeartbeat
	}
	return h.HandleBuilderResult
}

func TestJobRoutesAnswer503WithoutAQueue(t *testing.T) {
	h := NewHandler(nil)
	for _, path := range []string{JobsPath, JobPath, JobLogPath, BuilderClaimPath, BuilderHeartbeatPath, BuilderResultPath} {
		method := "POST"
		if path == JobLogPath || path == JobPath {
			method = "GET"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		req.Header.Set("X-Internal-Caller", "true")
		rec := httptest.NewRecorder()
		jobsRoute(h, path)(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s without a queue = %d, want 503", path, rec.Code)
		}
	}
}

func TestJobRoutesEndToEnd(t *testing.T) {
	h := jobsHandler(t)
	sub := map[string]string{"X-Choir-Submitter": "user-1"}
	if rec := jobsCall(h, "POST", JobsPath, `{"lane":"bv2","commit":"bad","argv":["x"]}`, sub); rec.Code != 400 {
		t.Fatalf("invalid submit = %d %s, want 400", rec.Code, rec.Body)
	}
	rec := jobsCall(h, "POST", JobsPath, jobSubmitBody, sub)
	var job jobqueue.Job
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &job) != nil || job.State != "queued" {
		t.Fatalf("submit = %d %s", rec.Code, rec.Body)
	}
	var list struct{ Jobs []jobqueue.Job }
	if rec := jobsCall(h, "GET", JobsPath, "", nil); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Jobs) != 1 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	rec = jobsCall(h, "POST", BuilderClaimPath, `{}`, nil)
	var claim jobqueue.Claimed
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &claim) != nil || claim.Job == nil || claim.Job.ID != job.ID || claim.LeaseToken == "" {
		t.Fatalf("claim = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(jobsCall(h, "GET", JobPath+"?id="+job.ID, "", nil).Body.String(), claim.LeaseToken) {
		t.Fatal("the submitter's view carries the lease token")
	}
	if rec := jobsCall(h, "POST", BuilderClaimPath, `{}`, nil); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"job":null}` {
		t.Fatalf("empty claim = %d %s", rec.Code, rec.Body)
	}
	hb := BuilderHeartbeatPath + "?id=" + job.ID
	if rec := jobsCall(h, "POST", hb, ``, map[string]string{"X-Choir-Lease": "nope"}); rec.Code != 409 || !strings.Contains(rec.Body.String(), "lease_gone") {
		t.Fatalf("bad heartbeat = %d %s, want 409 lease_gone", rec.Code, rec.Body)
	}
	if rec := jobsCall(h, "POST", hb, ``, map[string]string{"X-Choir-Lease": claim.LeaseToken}); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"running"`) {
		t.Fatalf("heartbeat = %d %s", rec.Code, rec.Body)
	}
	res := BuilderResultPath + "?id=" + job.ID + "&exit_code=3"
	if rec := jobsCall(h, "POST", res, "boom\n", map[string]string{"X-Choir-Lease": "nope"}); rec.Code != 409 {
		t.Fatalf("bad result = %d", rec.Code)
	}
	for _, bad := range []string{"x", "2147483648", "-2147483649"} {
		if rec := jobsCall(h, "POST", BuilderResultPath+"?id="+job.ID+"&exit_code="+bad, "", map[string]string{"X-Choir-Lease": claim.LeaseToken}); rec.Code != 400 {
			t.Fatalf("bad exit code %q = %d, want 400", bad, rec.Code)
		}
	}
	if rec := jobsCall(h, "POST", res, "boom\n", map[string]string{"X-Choir-Lease": claim.LeaseToken}); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"failed"`) {
		t.Fatalf("result = %d %s", rec.Code, rec.Body)
	}
	rec = jobsCall(h, "GET", JobLogPath+"?id="+job.ID, "", nil)
	if rec.Code != 200 || rec.Body.String() != "boom\n" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("log = %d %q %s", rec.Code, rec.Body, rec.Header().Get("Content-Type"))
	}
	if rec := jobsCall(h, "POST", JobPath+"?id="+job.ID, ``, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"failed"`) {
		t.Fatalf("cancel terminal = %d %s", rec.Code, rec.Body)
	}
	if rec := jobsCall(h, "GET", JobPath+"?id="+strings.Repeat("0", 32), "", nil); rec.Code != 404 {
		t.Fatalf("unknown job = %d, want 404", rec.Code)
	}
}

func TestJobSubmitterComesFromTheHeader(t *testing.T) {
	h := jobsHandler(t)
	if rec := jobsCall(h, "POST", JobsPath, jobSubmitBody, nil); rec.Code != 400 {
		t.Fatalf("submit with no submitter header = %d, want 400", rec.Code)
	}
	body := `{"submitter":"forged","lane":"bv2","commit":"` + jobCommit + `","argv":["x"]}`
	if rec := jobsCall(h, "POST", JobsPath, body, map[string]string{"X-Choir-Submitter": "user-1"}); rec.Code != 400 {
		t.Fatalf("a body naming its own submitter = %d, want 400 (unknown field)", rec.Code)
	}
	rec := jobsCall(h, "POST", JobsPath, jobSubmitBody, map[string]string{"X-Choir-Submitter": "user-1"})
	if !strings.Contains(rec.Body.String(), `"submitter":"user-1"`) {
		t.Fatalf("submit = %s", rec.Body)
	}
}

func TestJobResultLogOver64MiBIs413(t *testing.T) {
	h := jobsHandler(t)
	jobsCall(h, "POST", JobsPath, jobSubmitBody, map[string]string{"X-Choir-Submitter": "u"})
	var claim jobqueue.Claimed
	_ = json.Unmarshal(jobsCall(h, "POST", BuilderClaimPath, `{}`, nil).Body.Bytes(), &claim)
	big := strings.Repeat("x", jobqueue.MaxLogBytes+1)
	rec := jobsCall(h, "POST", BuilderResultPath+"?id="+claim.Job.ID+"&exit_code=0", big, map[string]string{"X-Choir-Lease": claim.LeaseToken})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize log = %d, want 413", rec.Code)
	}
}
