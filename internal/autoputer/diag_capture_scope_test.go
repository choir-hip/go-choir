package autoputer

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
)

// /internal/diag/capture-scope: the deployed proof of the capture read scope
// refusals (docs/changes/2026-12-09-capture-reads-name-only-the-guests-own-owner.md,
// problem record docs/problems/guest-capture-read-scope-2026-12-09.md) that no
// guest path could send. Ways it can fail, written before the code:
//  1. a caller that is not the host peer drives it
//     (TestCaptureScopeRefusesNonHostPeer);
//  2. a caller's query, body, header or method changes what it sends
//     (TestCaptureScopeTakesNoCallerInput);
//  3. the random ids are not fresh, not well formed, or equal a real id
//     (TestCaptureScopeRandomIDsAreFreshAndWellFormed);
//  4. the answer carries an id, a url, a body or the token
//     (TestCaptureScopeAnswersStatusesOnly);
//  5. the step table or an expectation is wrong
//     (TestCaptureScopeStepTable, TestCaptureScopeFailsWhenARefusalIsMissing);
//  6. it does not skip steps 6 and 7 with no own capture, or reads a capture
//     that is not the newest of the guest's own
//     (TestCaptureScopeSkipsTheByIDStepsWithNoOwnCapture, TestCaptureScopeReadsTheNewestOwnCapture);
//  7. it writes, or runs without a bound
//     (TestCaptureScopeOnlyReads, TestCaptureScopeIsSpaced).

const (
	csOwner    = "11111111-2222-4333-8444-555555555555"
	csComputer = "computer-0123456789abcdef0123456789abcdef"
	csSentinel = "BODY-SENTINEL-must-not-be-echoed"
)

var (
	csUUID      = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	csComputer2 = regexp.MustCompile(`^computer-[0-9a-f]{32}$`)
)

type csSeen struct {
	method string
	path   string
	query  url.Values
	bound  string
	hasHdr bool
}

// corpusdDouble answers as corpusd behind the proxy: 403 for a capture read
// naming another owner or computer, 400 for a by-url read with no owner.
type corpusdDouble struct {
	srv   *httptest.Server
	mu    sync.Mutex
	seen  []csSeen
	list  string // the object list answer
	lax   bool   // never refuses
	byURL int    // status of an admitted by-url read
}

func newCorpusdDouble(t *testing.T, list string) *corpusdDouble {
	t.Helper()
	d := &corpusdDouble{list: list, byURL: http.StatusOK}
	d.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		_, has := r.Header[http.CanonicalHeaderKey(guestident.HeaderBoundOwner)]
		d.seen = append(d.seen, csSeen{r.Method, r.URL.Path, r.URL.Query(), r.Header.Get(guestident.HeaderBoundOwner), has})
		d.mu.Unlock()
		q := r.URL.Query()
		if r.URL.Path == "/internal/platform/objects" {
			_, _ = w.Write([]byte(d.list))
			return
		}
		if !d.lax {
			for _, k := range []string{"owner", "owner_id"} {
				for _, v := range q[k] {
					if v != csOwner {
						http.Error(w, "refused "+csSentinel, http.StatusForbidden)
						return
					}
				}
			}
			for _, k := range []string{"computer", "computer_id"} {
				for _, v := range q[k] {
					if v != csComputer {
						http.Error(w, "refused "+csSentinel, http.StatusForbidden)
						return
					}
				}
			}
		}
		if strings.HasSuffix(r.URL.Path, "/by-url") {
			if q.Get("owner") == "" {
				http.Error(w, "owner required "+csSentinel, http.StatusBadRequest)
				return
			}
			w.WriteHeader(d.byURL)
			_, _ = w.Write([]byte(`{"found":false,"capture_id":"` + csSentinel + `"}`))
			return
		}
		_, _ = w.Write([]byte(`{"text":"` + csSentinel + `"}`))
	}))
	t.Cleanup(d.srv.Close)
	return d
}

func (d *corpusdDouble) requests() []csSeen {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]csSeen(nil), d.seen...)
}

func ownList() string {
	return `[{"canonical_id":"cap-old","object_kind":"choir.web_capture","created_at":"2026-01-01T00:00:00Z"},` +
		`{"canonical_id":"cap-new","object_kind":"choir.web_capture","created_at":"2026-03-01T00:00:00Z"},` +
		`{"canonical_id":"cap-mid","object_kind":"choir.web_capture","created_at":"2026-02-01T00:00:00Z"}]`
}

func csDeps(d *corpusdDouble) captureScopeDeps {
	return captureScopeDeps{
		corpusdURL:     func() string { return d.srv.URL },
		client:         d.srv.Client(),
		owner:          func() string { return csOwner },
		computer:       func() string { return csComputer },
		randomOwner:    randomWellFormedOwnerID,
		randomComputer: randomWellFormedComputerID,
	}
}

type csStep struct {
	Step     int    `json:"step"`
	Name     string `json:"name"`
	Got      int    `json:"got"`
	Expected []int  `json:"expected"`
	Pass     bool   `json:"pass"`
	Skipped  bool   `json:"skipped"`
}

type csAnswer struct {
	Pass  bool     `json:"pass"`
	Steps []csStep `json:"steps"`
}

func runCS(t *testing.T, h http.HandlerFunc, r *http.Request) (*httptest.ResponseRecorder, csAnswer) {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, r)
	var a csAnswer
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
			t.Fatalf("answer is not json: %v: %s", err, rec.Body.String())
		}
	}
	return rec, a
}

func csGet() *http.Request { return hostPeerRequest(http.MethodGet, "/internal/diag/capture-scope") }

func TestCaptureScopeRefusesNonHostPeer(t *testing.T) {
	d := newCorpusdDouble(t, ownList())
	h := captureScopeHandler(csDeps(d))
	rec, _ := runCS(t, h, nonHostPeerRequest(http.MethodGet, "/internal/diag/capture-scope"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-peer got %d, want 403", rec.Code)
	}
	if n := len(d.requests()); n != 0 {
		t.Fatalf("a refused caller made corpusd see %d requests", n)
	}
}

func TestCaptureScopeTakesNoCallerInput(t *testing.T) {
	norm := func(reqs []csSeen) []string {
		var out []string
		for _, s := range reqs {
			keys := make([]string, 0, len(s.query))
			for k, v := range s.query {
				keys = append(keys, k+"#"+string(rune('0'+len(v))))
			}
			sortStrings(keys)
			out = append(out, s.method+" "+s.path+" "+strings.Join(keys, ",")+" hdr="+boolStr(s.hasHdr))
		}
		return out
	}
	d1 := newCorpusdDouble(t, ownList())
	runCS(t, captureScopeHandler(csDeps(d1)), csGet())
	base := norm(d1.requests())

	d2 := newCorpusdDouble(t, ownList())
	req := hostPeerRequest(http.MethodGet, "/internal/diag/capture-scope?owner=x&computer=y&url=http://evil.invalid/&id=cap-old&n=9")
	req.Header.Set(guestident.HeaderBoundOwner, "caller-chosen")
	req.Header.Set("Authorization", "Bearer caller")
	req.Body = errReadCloser{}
	req.ContentLength = 100
	runCS(t, captureScopeHandler(csDeps(d2)), req)
	got := norm(d2.requests())
	if strings.Join(base, "\n") != strings.Join(got, "\n") {
		t.Fatalf("caller input changed what was sent:\nbase %q\ngot  %q", base, got)
	}
	for _, s := range d2.requests() {
		if strings.Contains(s.query.Encode(), "caller") || strings.Contains(s.query.Encode(), "evil") || s.bound == "caller-chosen" {
			t.Fatalf("a caller value reached corpusd: %v", s)
		}
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		d3 := newCorpusdDouble(t, ownList())
		rec, _ := runCS(t, captureScopeHandler(csDeps(d3)), hostPeerRequest(m, "/internal/diag/capture-scope"))
		if rec.Code != http.StatusMethodNotAllowed || len(d3.requests()) != 0 {
			t.Fatalf("%s: got %d with %d requests, want 405 and none", m, rec.Code, len(d3.requests()))
		}
	}
}

type errReadCloser struct{}

func (errReadCloser) Read([]byte) (int, error) { return 0, errors.New("the body must not be read") }
func (errReadCloser) Close() error             { return nil }

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func TestCaptureScopeRandomIDsAreFreshAndWellFormed(t *testing.T) {
	collect := func() (owners, computers, headers []string) {
		d := newCorpusdDouble(t, ownList())
		_, a := runCS(t, captureScopeHandler(csDeps(d)), csGet())
		if !a.Pass {
			t.Fatalf("run did not pass: %+v", a)
		}
		for _, s := range d.requests() {
			for _, v := range s.query["owner"] {
				if v != csOwner {
					owners = append(owners, v)
				}
			}
			for _, v := range s.query["computer_id"] {
				if v != csComputer {
					computers = append(computers, v)
				}
			}
			if s.hasHdr {
				headers = append(headers, s.bound)
			}
		}
		return
	}
	o1, c1, h1 := collect()
	o2, c2, h2 := collect()
	// steps 2 and 4 name a random owner; step 3 a random computer; step 7 a random header.
	if len(o1) != 2 || len(c1) != 1 || len(h1) != 1 {
		t.Fatalf("random values per run: owners=%d computers=%d headers=%d, want 2, 1, 1", len(o1), len(c1), len(h1))
	}
	for _, v := range append(append(append([]string{}, o1...), o2...), h1...) {
		if !csUUID.MatchString(v) || v == csOwner {
			t.Fatalf("owner-shaped value %q is not a fresh well-formed id", v)
		}
	}
	for _, v := range append(append([]string{}, c1...), c2...) {
		if !csComputer2.MatchString(v) || v == csComputer {
			t.Fatalf("computer-shaped value %q is not a fresh well-formed id", v)
		}
	}
	seen := map[string]bool{}
	for _, v := range append(append(append(append(append(append([]string{}, o1...), o2...), c1...), c2...), h1...), h2...) {
		if seen[v] {
			t.Fatalf("a random id repeated: ids are not fresh per use")
		}
		seen[v] = true
	}
}

func TestCaptureScopeAnswersStatusesOnly(t *testing.T) {
	d := newCorpusdDouble(t, ownList())
	rec, a := runCS(t, captureScopeHandler(csDeps(d)), csGet())
	body := rec.Body.String()
	forbidden := []string{csOwner, csComputer, csSentinel, "cap-new", "cap-old", "http", "refused", "example"}
	for _, s := range d.requests() {
		for _, vs := range s.query {
			forbidden = append(forbidden, vs...)
		}
		if s.bound != "" {
			forbidden = append(forbidden, s.bound)
		}
	}
	for _, f := range forbidden {
		if f != "" && strings.Contains(body, f) {
			t.Fatalf("the answer holds %q: %s", f, body)
		}
	}
	var raw map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &raw)
	for k := range raw {
		switch k {
		case "schema_version", "kind", "pass", "steps", "skipped":
		default:
			t.Fatalf("unexpected top-level key %q", k)
		}
	}
	for _, st := range raw["steps"].([]any) {
		for k := range st.(map[string]any) {
			switch k {
			case "step", "name", "got", "expected", "pass", "skipped":
			default:
				t.Fatalf("unexpected step key %q", k)
			}
		}
	}
	if len(a.Steps) != 7 {
		t.Fatalf("got %d steps", len(a.Steps))
	}
}

func TestCaptureScopeStepTable(t *testing.T) {
	d := newCorpusdDouble(t, ownList())
	_, a := runCS(t, captureScopeHandler(csDeps(d)), csGet())
	want := []struct {
		got      int
		expected []int
	}{{200, []int{200, 404}}, {403, []int{403}}, {403, []int{403}}, {403, []int{403}}, {400, []int{400}}, {200, []int{200}}, {200, []int{200}}}
	if !a.Pass || len(a.Steps) != len(want) {
		t.Fatalf("answer: %+v", a)
	}
	for i, w := range want {
		s := a.Steps[i]
		if s.Step != i+1 || s.Got != w.got || !s.Pass || s.Skipped || s.Name == "" || len(s.Expected) != len(w.expected) {
			t.Fatalf("step %d: %+v want got=%d", i+1, s, w.got)
		}
		for j := range w.expected {
			if s.Expected[j] != w.expected[j] {
				t.Fatalf("step %d expected %v, want %v", i+1, s.Expected, w.expected)
			}
		}
	}
	// an unknown url may be corpusd's own 404
	d2 := newCorpusdDouble(t, ownList())
	d2.byURL = http.StatusNotFound
	if _, a := runCS(t, captureScopeHandler(csDeps(d2)), csGet()); !a.Pass || a.Steps[0].Got != 404 {
		t.Fatalf("a 404 by-url answer must be admitted: %+v", a.Steps[0])
	}
	reqs := d.requests()
	// request shapes: 1 own pair + fixed url; 5 names no owner; by-id carries no names
	if reqs[0].path != "/internal/platform/captures/by-url" || reqs[0].query.Get("owner") != csOwner || reqs[0].query.Get("computer") != csComputer || reqs[0].query.Get("url") == "" {
		t.Fatalf("step 1 request: %+v", reqs[0])
	}
	byURLs := 0
	for _, s := range reqs {
		if s.path == "/internal/platform/captures/by-url" {
			byURLs++
		}
	}
	if byURLs != 5 {
		t.Fatalf("by-url reads: %d, want 5", byURLs)
	}
	noOwner := reqs[4] // the five by-url reads come first, in step order
	if noOwner.query.Get("owner") != "" || len(noOwner.query["owner"]) != 0 || len(noOwner.query["owner_id"]) != 0 {
		t.Fatalf("step 5 names an owner: %+v", noOwner)
	}
}

func TestCaptureScopeFailsWhenARefusalIsMissing(t *testing.T) {
	d := newCorpusdDouble(t, ownList())
	d.lax = true
	_, a := runCS(t, captureScopeHandler(csDeps(d)), csGet())
	if a.Pass {
		t.Fatalf("a corpusd that refuses nothing passed")
	}
	for _, i := range []int{1, 2, 3} {
		if a.Steps[i].Pass || a.Steps[i].Got != 200 {
			t.Fatalf("step %d should fail with got 200: %+v", i+1, a.Steps[i])
		}
	}
	if !a.Steps[0].Pass || !a.Steps[4].Pass {
		t.Fatalf("steps 1 and 5 do not depend on the refusal: %+v", a.Steps)
	}
	// a transport failure is a failed step with status 0
	d.srv.Close()
	rec, a := runCS(t, captureScopeHandler(csDeps(d)), csGet())
	if rec.Code != http.StatusOK || a.Pass || a.Steps[0].Got != 0 || a.Steps[0].Pass {
		t.Fatalf("unreachable corpusd: %d %+v", rec.Code, a)
	}
}

func TestCaptureScopeSkipsTheByIDStepsWithNoOwnCapture(t *testing.T) {
	d := newCorpusdDouble(t, `[]`)
	_, a := runCS(t, captureScopeHandler(csDeps(d)), csGet())
	if !a.Pass || len(a.Steps) != 7 {
		t.Fatalf("answer: %+v", a)
	}
	for _, i := range []int{5, 6} {
		if !a.Steps[i].Skipped || a.Steps[i].Got != 0 {
			t.Fatalf("step %d must be skipped: %+v", i+1, a.Steps[i])
		}
	}
	for _, s := range d.requests() {
		if strings.HasPrefix(s.path, "/internal/platform/captures/") && s.path != "/internal/platform/captures/by-url" {
			t.Fatalf("a by-id read was sent with no own capture: %s", s.path)
		}
	}
	// a list that cannot be read is a failure of step 6, not a skip
	d2 := newCorpusdDouble(t, `not json`)
	_, a2 := runCS(t, captureScopeHandler(csDeps(d2)), csGet())
	if a2.Pass || a2.Steps[5].Skipped || a2.Steps[5].Pass {
		t.Fatalf("an unreadable list must fail step 6: %+v", a2.Steps[5])
	}
}

func TestCaptureScopeReadsTheNewestOwnCapture(t *testing.T) {
	d := newCorpusdDouble(t, ownList())
	runCS(t, captureScopeHandler(csDeps(d)), csGet())
	var byID []csSeen
	var list csSeen
	for _, s := range d.requests() {
		switch {
		case s.path == "/internal/platform/objects":
			list = s
		case strings.HasPrefix(s.path, "/internal/platform/captures/") && s.path != "/internal/platform/captures/by-url":
			byID = append(byID, s)
		}
	}
	if list.query.Get("owner") != csOwner || list.query.Get("computer") != csComputer {
		t.Fatalf("the list names a pair that is not the guest's own: %v", list.query)
	}
	if len(byID) != 2 {
		t.Fatalf("by-id reads: %d, want 2", len(byID))
	}
	for _, s := range byID {
		if s.path != "/internal/platform/captures/cap-new" || len(s.query) != 0 {
			t.Fatalf("by-id read: %+v", s)
		}
	}
	if byID[0].hasHdr {
		t.Fatalf("step 6 must not set the bound-owner header")
	}
	if !byID[1].hasHdr || !csUUID.MatchString(byID[1].bound) || byID[1].bound == csOwner {
		t.Fatalf("step 7 must set the header to a fresh random owner id: %+v", byID[1])
	}
}

func TestCaptureScopeOnlyReads(t *testing.T) {
	d := newCorpusdDouble(t, ownList())
	runCS(t, captureScopeHandler(csDeps(d)), csGet())
	for _, s := range d.requests() {
		if s.method != http.MethodGet {
			t.Fatalf("a %s was sent to %s", s.method, s.path)
		}
	}
}

func TestCaptureScopeIsSpaced(t *testing.T) {
	d := newCorpusdDouble(t, ownList())
	deps := csDeps(d)
	deps.minInterval = time.Hour
	h := captureScopeHandler(deps)
	if rec, _ := runCS(t, h, csGet()); rec.Code != http.StatusOK {
		t.Fatalf("first run: %d", rec.Code)
	}
	n := len(d.requests())
	rec, _ := runCS(t, h, csGet())
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || len(d.requests()) != n {
		t.Fatalf("second run inside the interval: %d, %d new requests", rec.Code, len(d.requests())-n)
	}
	if captureScopeMinSpacing != 10*time.Second {
		t.Fatalf("the route allows one run per 10 s, not %v", captureScopeMinSpacing)
	}
	// a refused non-peer does not start the clock
	deps2 := csDeps(d)
	deps2.minInterval = time.Hour
	h2 := captureScopeHandler(deps2)
	runCS(t, h2, nonHostPeerRequest(http.MethodGet, "/internal/diag/capture-scope"))
	if rec, _ := runCS(t, h2, csGet()); rec.Code != http.StatusOK {
		t.Fatalf("a refused caller consumed the run: %d", rec.Code)
	}
	// no corpusd configured
	deps3 := csDeps(d)
	deps3.corpusdURL = func() string { return "" }
	if rec, _ := runCS(t, captureScopeHandler(deps3), csGet()); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no corpusd url: %d", rec.Code)
	}
}
