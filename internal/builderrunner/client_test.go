package builderrunner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// BV3 failure list, the runner's client (design section 2; the route shapes
// are ASSUMED, BV2's routes are being built in parallel, see client.go):
//
//	C-1  every call carries the key as a bearer token and goes to a path under
//	     /api/platform/operator/builder/ with the job id in the query, never the path
//	C-2  an empty queue is the answer {"job":null} and nothing else; a 5xx, a
//	     transport error and a malformed body are errors, never an empty queue
//	C-3  a claimed job that is malformed (id, commit, argv, deadline) is refused,
//	     not run
//	C-4  409 lease_gone is the typed ErrLeaseGone, on a heartbeat and on a result
//	C-5  the key is refused over cleartext to a host that is not this machine,
//	     and an empty key file is refused
//	C-6  the result is one request: the exit code in the query, the log as the
//	     text body, the lease token in X-Choir-Lease (BV2's shapes as built)
func testServer(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, "  key-sentinel \n")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const goodJob = `{"job":{"id":"0123456789abcdef0123456789abcdef","lane":"x","commit":"0123456789abcdef0123456789abcdef01234567","argv":["scripts/gates","--ci"],"deadline_seconds":7200},"lease_token":"tok","lease_seconds":300}`

func TestClaimSendsTheKeyAndReadsAJob(t *testing.T) {
	var gotPath, gotAuth, gotMethod string
	c := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth, gotMethod = r.URL.Path, r.Header.Get("Authorization"), r.Method
		io.WriteString(w, goodJob)
	})
	job, err := c.Claim(context.Background())
	if err != nil || job == nil {
		t.Fatalf("claim = %v, %v", job, err)
	}
	if gotPath != "/api/platform/operator/builder/claim" || gotMethod != http.MethodPost || gotAuth != "Bearer key-sentinel" {
		t.Fatalf("path %q method %q auth %q", gotPath, gotMethod, gotAuth) // C-1
	}
	if job.ID != "0123456789abcdef0123456789abcdef" || job.LeaseToken != "tok" || job.DeadlineSeconds != 7200 {
		t.Fatalf("job = %+v", job)
	}
}

func TestClaimEmptyIsOnlyANullJob(t *testing.T) {
	c := testServer(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"job":null}`) })
	if job, err := c.Claim(context.Background()); job != nil || err != nil {
		t.Fatalf("empty queue = %v, %v", job, err)
	}
	for name, h := range map[string]http.HandlerFunc{
		"500":        func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) },
		"401":        func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", 401) },
		"malformed":  func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"job":`) },
		"no job key": func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{}`) },
		"204":        func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) },
	} {
		c := testServer(t, h)
		if job, err := c.Claim(context.Background()); err == nil {
			t.Errorf("%s: read as an answer: %v", name, job) // C-2
		}
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	c2, _ := NewClient(srv.URL, "k")
	srv.Close()
	if job, err := c2.Claim(context.Background()); err == nil {
		t.Fatalf("transport error read as an empty queue: %v", job) // C-2
	}
}

func TestClaimRefusesAMalformedJob(t *testing.T) {
	var base map[string]any
	if err := json.Unmarshal([]byte(goodJob), &base); err != nil {
		t.Fatal(err)
	}
	mutate := map[string]func(j map[string]any){
		"short id":      func(j map[string]any) { j["id"] = "abc" },
		"path-like id":  func(j map[string]any) { j["id"] = "../../etc/passwd0000000000000000" },
		"upper id":      func(j map[string]any) { j["id"] = "0123456789ABCDEF0123456789ABCDEF" },
		"short commit":  func(j map[string]any) { j["commit"] = "main" },
		"option commit": func(j map[string]any) { j["commit"] = "--upload-pack=x0000000000000000000000000000" },
		"no argv":       func(j map[string]any) { j["argv"] = []string{} },
		"no deadline":   func(j map[string]any) { j["deadline_seconds"] = 0 },
		"over 6h":       func(j map[string]any) { j["deadline_seconds"] = 6*3600 + 1 },
	}
	for name, m := range mutate {
		job := map[string]any{}
		for k, v := range base["job"].(map[string]any) {
			job[k] = v
		}
		m(job)
		body, _ := json.Marshal(map[string]any{"job": job, "lease_token": "tok"})
		c := testServer(t, func(w http.ResponseWriter, r *http.Request) { w.Write(body) })
		if got, err := c.Claim(context.Background()); err == nil {
			t.Errorf("%s: accepted %+v", name, got) // C-3
		}
	}
	// a claim with no lease token is not a lease
	c := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, strings.Replace(goodJob, `"lease_token":"tok"`, `"lease_token":""`, 1))
	})
	if got, err := c.Claim(context.Background()); err == nil {
		t.Errorf("no token: accepted %+v", got)
	}
}

func TestLeaseGoneIsTyped(t *testing.T) {
	c := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(409)
		io.WriteString(w, `{"error":"lease_gone"}`)
	})
	if _, err := c.Heartbeat(context.Background(), "0123456789abcdef0123456789abcdef", "tok"); !errors.Is(err, ErrLeaseGone) {
		t.Fatalf("heartbeat err = %v", err)
	}
	if err := c.PostResult(context.Background(), Result{JobID: "0123456789abcdef0123456789abcdef", LeaseToken: "tok"}); !errors.Is(err, ErrLeaseGone) {
		t.Fatalf("result err = %v", err) // C-4
	}
	c = testServer(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "other", 409) })
	if _, err := c.Heartbeat(context.Background(), "0123456789abcdef0123456789abcdef", "tok"); err == nil || errors.Is(err, ErrLeaseGone) {
		t.Fatalf("an unrelated 409 became lease_gone: %v", err)
	}
}

func TestHeartbeatAndResultShapes(t *testing.T) {
	var hbQuery, hbLease, resQuery, resLease, resBody, resType string
	c := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/platform/operator/builder/heartbeat":
			hbQuery, hbLease = r.URL.RawQuery, r.Header.Get("X-Choir-Lease")
			io.WriteString(w, `{"state":"running","cancel_requested":true,"lease_seconds":300}`)
		case "/api/platform/operator/builder/result":
			resQuery, resLease, resBody, resType = r.URL.RawQuery, r.Header.Get("X-Choir-Lease"), string(raw), r.Header.Get("Content-Type")
			io.WriteString(w, `{}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	id := "0123456789abcdef0123456789abcdef"
	ans, err := c.Heartbeat(context.Background(), id, "tok")
	if err != nil || !ans.CancelRequested {
		t.Fatalf("heartbeat = %+v, %v", ans, err)
	}
	if hbQuery != "id="+id || hbLease != "tok" {
		t.Fatalf("heartbeat query %q lease %q", hbQuery, hbLease) // C-1
	}
	err = c.PostResult(context.Background(), Result{JobID: id, LeaseToken: "tok", ExitCode: 3, Outcome: OutcomeExited, Log: "line\n"})
	if err != nil {
		t.Fatal(err)
	}
	if resQuery != "exit_code=3&id="+id || resLease != "tok" || resBody != "line\n" || !strings.HasPrefix(resType, "text/plain") {
		t.Fatalf("result query %q lease %q type %q body %q", resQuery, resLease, resType, resBody) // C-6
	}
	// a negative exit code (the job did not run to its end) and a cut log say so
	if err := c.PostResult(context.Background(), Result{JobID: id, LeaseToken: "tok", ExitCode: -1, Log: "tail", LogTruncated: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resQuery, "exit_code=-1") || !strings.HasPrefix(resBody, "builder: the log was cut") || !strings.HasSuffix(resBody, "tail") {
		t.Fatalf("cut result query %q body %q", resQuery, resBody)
	}
	if strings.Contains(resBody, "key-sentinel") {
		t.Fatal("the key is in a request body")
	}
}

func TestClientRefusesCleartextAndAnEmptyKey(t *testing.T) {
	if _, err := NewClient("http://example.invalid", "k"); err == nil {
		t.Fatal("cleartext to a remote host accepted") // C-5
	}
	if _, err := NewClient("http://127.0.0.1:1", "k"); err != nil {
		t.Fatalf("loopback cleartext refused: %v", err)
	}
	if _, err := NewClient("https://example.invalid", " \n"); err == nil {
		t.Fatal("an empty key accepted")
	}
	if _, err := NewClient("ftp://example.invalid", "k"); err == nil {
		t.Fatal("a non-http scheme accepted")
	}
	_ = time.Second
}
