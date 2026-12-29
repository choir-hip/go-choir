package proxy

// Takes at the proxy (docs/reference/AUTORADIO-TAKES.md). Ways it can fail,
// written first:
//   1. an anonymous caller reads, publishes, deletes or reports;
//   2. the publisher or listener key comes from the request body instead of
//      the credential, so one account acts as another;
//   3. an outcome is accepted from a browser session (rule 1: it is the
//      listener's computer's act), or from a key that names no computer;
//   4. a drill take or a drill list is asked for by a caller that is not a
//      drill computer;
//   5. the multipart carries a field the route does not know, or audio over
//      the bound, and still reaches corpusd;
//   6. the audio route answers a body that is not audio/mp4;
//   7. an operator route answers a caller that is not the operator;
//   8. a report or block route accepts a publisher_key or caller key from the
//      body, or fails to name the caller from the credential;
//   9. a report or block reaches corpusd with a bad reason, an over-500-byte
//      note, or a malformed block id, or the block list forwards a
//      caller-supplied listener_key;
//  10. corpusd's 403 refusal of a self report or self block is not relayed.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

const takesDrillComputer = "computer-59c902c5d46caecc0a180a8557164e72"

// takesKeys is an API-key store with one key bound to a computer.
type takesKeys struct{ computer string }

func (k takesKeys) GetAPIKeyByHash(context.Context, string) (*auth.APIKey, error) {
	return &auth.APIKey{ID: "key-t", UserID: "user-key", Scopes: []string{"admin"}, ComputerID: k.computer}, nil
}
func (takesKeys) TouchAPIKeyLastUsed(context.Context, string) error { return nil }
func (takesKeys) GetUserByID(id string) (*auth.User, error) {
	if id != "user-key" {
		return nil, sql.ErrNoRows
	}
	return &auth.User{ID: id, Email: "k@example.com"}, nil
}

type takesCall struct {
	method, path, query, ctype string
	body                       []byte
}

// takesNotMine is a computer some other account owns: the fake vmctl names
// someone else as its owner.
const takesNotMine = "computer-00000000000000000000000000000001"

func takesHarness(t *testing.T, audioReply func(w http.ResponseWriter)) (func(string) func(*http.Request), func(*http.Request, ...func(*http.Request)) *httptest.ResponseRecorder, func() []takesCall) {
	t.Helper()
	return takesHarnessKeys(t, audioReply, takesKeys{computer: takesDrillComputer})
}

// takesHarnessKeys is takesHarness with the API-key store of the caller's
// choice (a computer-bound key, or an owner-wide one). An optional responder
// answers a corpusd call itself (true means handled) so a test can pin how a
// corpusd refusal is relayed.
func takesHarnessKeys(t *testing.T, audioReply func(w http.ResponseWriter), keys takesKeys, responders ...func(http.ResponseWriter, *http.Request, []byte) bool) (func(string) func(*http.Request), func(*http.Request, ...func(*http.Request)) *httptest.ResponseRecorder, func() []takesCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []takesCall
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Corpusd does not serve vmctl's routes, and nothing this test starts
		// asks it for one: a request for one is a read that was meant for another
		// server (a reader a finished test left running, on a reused port). It is
		// answered and not counted as a call a test must account for.
		if strings.HasPrefix(r.URL.Path, "/internal/vmctl/") {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, takesCall{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Content-Type"), raw})
		mu.Unlock()
		for _, respond := range responders {
			if respond(w, r, raw) {
				return
			}
		}
		if r.URL.Path == platform.TakesAudioPath && audioReply != nil {
			audioReply(w)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == platform.TakesPath && r.Method == http.MethodPost && r.URL.Query().Get("action") == "" {
			w.WriteHeader(http.StatusCreated) // as corpusd's publish answers
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(corpusd.Close)
	autoputer := httptest.NewServer(http.NewServeMux())
	t.Cleanup(autoputer.Close)
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/vmctl/touch" {
			_, _ = w.Write([]byte(`{"touched":true}`))
			return
		}
		c := r.URL.Query().Get("computer_id")
		owner := "user-key"
		if c == takesNotMine {
			owner = "someone-else"
		}
		_, _ = w.Write([]byte(`{"computer_id":"` + c + `","user_id":"` + owner + `","desktop_id":"primary","kind":"interactive","state":"active","epoch":1}`))
	}))
	t.Cleanup(vm.Close)
	h, priv := opinionTestHandler(t, autoputer.URL, corpusd.URL)
	h.vmctlClient = vmctl.NewClient(vm.URL)
	h.SetAPIKeyValidator(keys)
	send := func(req *http.Request, mutate ...func(*http.Request)) *httptest.ResponseRecorder {
		for _, m := range mutate {
			m(req)
		}
		w := httptest.NewRecorder()
		h.HandleAPI(w, req)
		return w
	}
	cookie := func(user string) func(*http.Request) {
		return func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWTWithEmail(priv, user, "reader@example.com")})
		}
	}
	return cookie, send, func() []takesCall { mu.Lock(); defer mu.Unlock(); return append([]takesCall(nil), calls...) }
}

func takesKey(r *http.Request) { r.Header.Set("Authorization", "Bearer "+auth.APIKeyPrefix+"secret") }

func takePost(t *testing.T, audio []byte, fields map[string]string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("audio", "take.m4a")
	_, _ = fw.Write(audio)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/takes", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestTakesRoutesNeedSignIn(t *testing.T) {
	_, send, calls := takesHarness(t, nil)
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/api/platform/takes"}, {http.MethodGet, "/api/platform/takes"}, {http.MethodGet, "/api/platform/takes?mine=1"},
		{http.MethodGet, "/api/platform/takes/record?publisher=voice-abcdef"},
		{http.MethodGet, "/api/platform/takes/take-0123456789abcdef/audio"}, {http.MethodDelete, "/api/platform/takes/take-0123456789abcdef"},
		{http.MethodPost, "/api/platform/takes/take-0123456789abcdef/outcome"}, {http.MethodPost, "/api/platform/operator/takes/yank"},
		{http.MethodPost, "/api/platform/takes/take-0123456789abcdef/report"},
		{http.MethodPost, "/api/platform/takes/blocks"}, {http.MethodGet, "/api/platform/takes/blocks"},
		{http.MethodDelete, "/api/platform/takes/blocks/block-0000000000000000"},
	} {
		w := send(httptest.NewRequest(c.method, "https://choir.news"+c.path, strings.NewReader("{}")))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s = %d, want 401", c.method, c.path, w.Code)
		}
	}
	if got := calls(); len(got) != 0 {
		t.Fatalf("corpusd was reached by anonymous callers: %+v", got)
	}
}

func TestTakePublishNamesPublisherFromCredentialOnly(t *testing.T) {
	cookie, send, calls := takesHarness(t, nil)
	audio := []byte("fake-m4a-bytes")
	// A field that names a publisher is refused whole.
	w := send(takePost(t, audio, map[string]string{"transcript": "hi", "duration_seconds": "10", "publisher": "voice-aaaaaa"}), cookie("user-1"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("publisher field = %d %s", w.Code, w.Body)
	}
	if w = send(takePost(t, audio, map[string]string{"transcript": "hi", "duration_seconds": "10", "sha256": strings.Repeat("0", 64)}), cookie("user-1")); w.Code != http.StatusBadRequest {
		t.Fatalf("a wrong sha256 = %d", w.Code)
	}
	if w = send(takePost(t, bytes.Repeat([]byte("a"), platform.TakeMaxBytes+1), map[string]string{"transcript": "hi", "duration_seconds": "10"}), cookie("user-1")); w.Code != http.StatusBadRequest {
		t.Fatalf("over-size audio = %d", w.Code)
	}
	if got := calls(); len(got) != 0 {
		t.Fatalf("a refused publish reached corpusd: %+v", got)
	}
	w = send(takePost(t, audio, map[string]string{"transcript": "hi there", "duration_seconds": "10", "responds_to": `{"route":"/pub/texture/a","title":"A"}`}), cookie("user-1"))
	if w.Code != http.StatusCreated {
		t.Fatalf("publish = %d %s", w.Code, w.Body)
	}
	got := calls()
	if len(got) != 1 || got[0].path != platform.TakesPath || got[0].method != http.MethodPost {
		t.Fatalf("corpusd calls = %+v", got)
	}
	var in platform.TakeIn
	if err := json.Unmarshal(got[0].body, &in); err != nil {
		t.Fatal(err)
	}
	if in.PublisherKey != types.TakePublisherKey("user-1") || in.Publisher != types.TakePublisherHandle("user-1") || in.Drill || in.Transcript != "hi there" || in.RespondsTo == nil || in.RespondsTo.Title != "A" {
		t.Fatalf("corpusd saw %+v", in)
	}
	if strings.Contains(string(got[0].body), "user-1") || strings.Contains(string(got[0].body), "reader@example.com") {
		t.Fatal("the user id or the email reached corpusd's take body")
	}
	// A key bound to the drill computer publishes drill data.
	w = send(takePost(t, audio, map[string]string{"transcript": "proof", "duration_seconds": "10"}), takesKey)
	if w.Code != http.StatusCreated {
		t.Fatalf("drill publish = %d %s", w.Code, w.Body)
	}
	_ = json.Unmarshal(calls()[1].body, &in)
	if !in.Drill {
		t.Fatal("a take published by the drill computer's key is not drill data")
	}
}

func TestTakeListMineRecordDeleteUseTheCallerNotTheQuery(t *testing.T) {
	cookie, send, calls := takesHarness(t, nil)
	get := func(path string, m ...func(*http.Request)) *httptest.ResponseRecorder {
		return send(httptest.NewRequest(http.MethodGet, "https://choir.news"+path, nil), m...)
	}
	if w := get("/api/platform/takes?limit=x", cookie("user-1")); w.Code != http.StatusBadRequest {
		t.Fatalf("bad limit = %d", w.Code)
	}
	get("/api/platform/takes?limit=7&publisher_key=evil&include_drill=1", cookie("user-1"))
	get("/api/platform/takes?mine=1&publisher_key=evil", cookie("user-1"))
	get("/api/platform/takes?limit=5", takesKey)
	get("/api/platform/takes/record?publisher=voice-abcdef&as=evil", cookie("user-1"))
	if w := get("/api/platform/takes/record?publisher=bob@example.com", cookie("user-1")); w.Code != http.StatusBadRequest {
		t.Fatalf("a non-handle publisher = %d", w.Code)
	}
	send(httptest.NewRequest(http.MethodDelete, "https://choir.news/api/platform/takes/take-0123456789abcdef", nil), cookie("user-1"))
	if w := send(httptest.NewRequest(http.MethodDelete, "https://choir.news/api/platform/takes/not-a-take", nil), cookie("user-1")); w.Code != http.StatusNotFound {
		t.Fatalf("a malformed id = %d", w.Code)
	}
	got := calls()
	if len(got) != 5 {
		t.Fatalf("%d corpusd calls, want 5: %+v", len(got), got)
	}
	if q, _ := url.ParseQuery(got[0].query); q.Get("limit") != "7" || q.Get("listener_key") != types.TakePublisherKey("user-1") || q.Get("publisher_key") != "" || q.Get("include_drill") != "" {
		t.Errorf("list query = %q: a caller's include_drill or publisher_key was forwarded", got[0].query)
	}
	q, _ := url.ParseQuery(got[1].query)
	if q.Get("publisher_key") != types.TakePublisherKey("user-1") || len(q) != 1 {
		t.Errorf("mine query = %q", got[1].query)
	}
	if q, _ = url.ParseQuery(got[2].query); q.Get("include_drill") != "1" || q.Get("limit") != "5" || q.Get("listener_key") != types.TakePublisherKey("user-key") {
		t.Errorf("a drill computer's list query = %q", got[2].query)
	}
	if q, _ = url.ParseQuery(got[3].query); q.Get("as") != types.TakePublisherKey("user-1") || q.Get("publisher") != "voice-abcdef" {
		t.Errorf("record query = %q", got[3].query)
	}
	var del map[string]string
	_ = json.Unmarshal(got[4].body, &del)
	if got[4].path != platform.TakesDeletePath || del["take_id"] != "take-0123456789abcdef" || del["publisher_key"] != types.TakePublisherKey("user-1") {
		t.Errorf("delete = %+v %s", got[4], got[4].body)
	}
}

func TestTakeOutcomeIsAComputersAct(t *testing.T) {
	cookie, send, calls := takesHarness(t, nil)
	post := func(m ...func(*http.Request)) *httptest.ResponseRecorder {
		return send(httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/takes/take-0123456789abcdef/outcome",
			strings.NewReader(`{"outcome":"heard","claim_id":"claim-aaaaaaaaaaaa"}`)), m...)
	}
	if w := post(cookie("user-1")); w.Code != http.StatusForbidden {
		t.Fatalf("a browser session reported an outcome: %d", w.Code)
	}
	if got := calls(); len(got) != 0 {
		t.Fatalf("corpusd reached: %+v", got)
	}
	if w := post(takesKey); w.Code != http.StatusOK {
		t.Fatalf("a computer's key = %d %s", w.Code, w.Body)
	}
	var in platform.TakeOutcomeIn
	_ = json.Unmarshal(calls()[0].body, &in)
	if in.ListenerComputer != takesDrillComputer || in.ListenerUserKey != types.TakePublisherKey("user-key") || in.Outcome != "heard" || in.TakeID != "take-0123456789abcdef" {
		t.Fatalf("corpusd saw %+v", in)
	}
	if w := send(httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/takes/take-0123456789abcdef/outcome",
		strings.NewReader(`{"outcome":"heard","claim_id":"c","listener_computer_id":"x"}`)), takesKey); w.Code != http.StatusBadRequest {
		t.Fatalf("a body naming the listener = %d", w.Code)
	}
}

func TestTakeAudioRelaysOnlyAudio(t *testing.T) {
	reply := "audio"
	cookie, send, _ := takesHarness(t, func(w http.ResponseWriter) {
		if reply == "audio" {
			w.Header().Set("Content-Type", "audio/mp4")
			_, _ = w.Write([]byte("bytes"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<script>"))
	})
	get := func() *httptest.ResponseRecorder {
		return send(httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/takes/take-0123456789abcdef/audio", nil), cookie("user-1"))
	}
	if w := get(); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "audio/mp4" || w.Body.String() != "bytes" || !strings.Contains(w.Header().Get("Cache-Control"), "private") {
		t.Fatalf("audio = %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	reply = "html"
	if w := get(); w.Code != http.StatusBadGateway {
		t.Fatalf("a non-audio body = %d, want 502", w.Code)
	}
}

func TestTakeYankIsTheOperatorsAct(t *testing.T) {
	cookie, send, calls := takesHarness(t, nil)
	w := send(httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/operator/takes/yank", strings.NewReader(`{"take_id":"take-0123456789abcdef"}`)), cookie("user-1"))
	if w.Code != http.StatusForbidden {
		t.Fatalf("a non-passkey session yanked: %d", w.Code)
	}
	for _, c := range calls() {
		if c.path == platform.TakesYankPath {
			t.Fatalf("the yank reached corpusd: %+v", c)
		}
	}
}

// An owner-wide key (a device login: no computer bound) must name a computer on
// every takes route, by X-Choir-Computer: unnamed is 400, named and owned is
// served, named and not owned is refused.
func TestTakesRoutesNeedANamedComputerForAnOwnerWideKey(t *testing.T) {
	_, send, calls := takesHarnessKeys(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "audio/mp4")
		_, _ = w.Write([]byte("bytes"))
	}, takesKeys{})
	named := func(id string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set("X-Choir-Computer", id) }
	}
	routes := []struct {
		name string
		req  func() *http.Request
	}{
		{"publish", func() *http.Request {
			return takePost(t, []byte("fake-m4a-bytes"), map[string]string{"transcript": "hi", "duration_seconds": "10"})
		}},
		{"list", func() *http.Request {
			return httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/takes", nil)
		}},
		{"mine", func() *http.Request {
			return httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/takes?mine=1", nil)
		}},
		{"record", func() *http.Request {
			return httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/takes/record?publisher=voice-abcdef", nil)
		}},
		{"audio", func() *http.Request {
			return httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/takes/take-0123456789abcdef/audio", nil)
		}},
		{"delete", func() *http.Request {
			return httptest.NewRequest(http.MethodDelete, "https://choir.news/api/platform/takes/take-0123456789abcdef", nil)
		}},
		{"outcome", func() *http.Request {
			return httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/takes/take-0123456789abcdef/outcome", strings.NewReader(`{"outcome":"heard","claim_id":"claim-aaaaaaaaaaaa"}`))
		}},
		{"report", func() *http.Request {
			return httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/takes/take-0123456789abcdef/report", strings.NewReader(`{"reason":"spam"}`))
		}},
		{"block create", func() *http.Request {
			return httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/takes/blocks", strings.NewReader(`{"take_id":"take-0123456789abcdef"}`))
		}},
		{"block list", func() *http.Request {
			return httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/takes/blocks", nil)
		}},
		{"block delete", func() *http.Request {
			return httptest.NewRequest(http.MethodDelete, "https://choir.news/api/platform/takes/blocks/block-0000000000000000", nil)
		}},
	}
	for _, rt := range routes {
		if w := send(rt.req(), takesKey); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "named computer") {
			t.Errorf("%s: an unnamed owner-wide key = %d %s, want 400 naming a computer", rt.name, w.Code, w.Body)
		}
	}
	if got := calls(); len(got) != 0 {
		t.Fatalf("an unnamed request reached corpusd: %+v", got)
	}
	for _, rt := range routes {
		before := len(calls())
		if w := send(rt.req(), takesKey, named(takesNotMine)); w.Code != http.StatusForbidden {
			t.Errorf("%s: a computer another account owns = %d %s, want 403", rt.name, w.Code, w.Body)
		}
		if len(calls()) != before {
			t.Errorf("%s: a computer another account owns reached corpusd", rt.name)
		}
	}
	for _, rt := range routes {
		before := len(calls())
		w := send(rt.req(), takesKey, named(takesDrillComputer))
		if (w.Code != http.StatusOK && !(rt.name == "publish" && w.Code == http.StatusCreated)) || len(calls()) != before+1 {
			t.Errorf("%s: a named, owned computer = %d %s", rt.name, w.Code, w.Body)
		}
	}
}

// The audio route says what it serves cannot be sniffed into something else.
func TestTakeAudioIsNosniff(t *testing.T) {
	cookie, send, _ := takesHarness(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "audio/mp4")
		_, _ = w.Write([]byte("bytes"))
	})
	w := send(httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/takes/take-0123456789abcdef/audio", nil), cookie("user-1"))
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers = %v", w.Header())
	}
}

// A body past the relay's limit is an error, never a truncated 200.
func TestTakeAudioOverTheRelayLimitIsAnErrorNotATruncation(t *testing.T) {
	cookie, send, _ := takesHarness(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "audio/mp4")
		_, _ = w.Write(bytes.Repeat([]byte("a"), takesAudioMaxOut+1))
	})
	w := send(httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/takes/take-0123456789abcdef/audio", nil), cookie("user-1"))
	if w.Code != http.StatusBadGateway {
		t.Fatalf("an over-limit body = %d (%d bytes), want 502", w.Code, w.Body.Len())
	}
}

// Report and block routes name the caller from the credential only: a body
// naming a publisher, reporter or listener key is refused whole, invalid
// reasons/notes are 400, and the block list ignores a caller-supplied key.
func TestTakeReportAndBlockNameCallerFromCredential(t *testing.T) {
	cookie, send, calls := takesHarness(t, nil)
	post := func(path, body string, m ...func(*http.Request)) *httptest.ResponseRecorder {
		return send(httptest.NewRequest(http.MethodPost, "https://choir.news"+path, strings.NewReader(body)), m...)
	}
	reportPath := "/api/platform/takes/take-0123456789abcdef/report"
	for name, body := range map[string]string{
		"unknown field":  `{"reason":"spam","publisher_key":"x"}`,
		"reporter field": `{"reason":"spam","reporter_key":"x"}`,
		"bad reason":     `{"reason":"rude"}`,
		"empty reason":   `{"reason":""}`,
		"oversized note": `{"reason":"other","note":"` + strings.Repeat("a", platform.TakeReportNoteMax+1) + `"}`,
		"bad body":       `{`,
	} {
		if w := post(reportPath, body, cookie("user-1")); w.Code != http.StatusBadRequest {
			t.Errorf("report %s = %d %s, want 400", name, w.Code, w.Body)
		}
	}
	if got := calls(); len(got) != 0 {
		t.Fatalf("a refused report reached corpusd: %+v", got)
	}
	w := post(reportPath, `{"reason":"spam","note":"rude"}`, cookie("user-1"))
	if w.Code != http.StatusOK {
		t.Fatalf("report = %d %s", w.Code, w.Body)
	}
	got := calls()
	if len(got) != 1 || got[0].path != platform.TakesPath || got[0].method != http.MethodPost || got[0].query != "action=report" {
		t.Fatalf("report corpusd call = %+v", got)
	}
	var rin platform.TakeReportIn
	if err := json.Unmarshal(got[0].body, &rin); err != nil {
		t.Fatal(err)
	}
	if rin.TakeID != "take-0123456789abcdef" || rin.ReporterKey != types.TakePublisherKey("user-1") || rin.Reason != "spam" || rin.Note != "rude" {
		t.Fatalf("corpusd saw report %+v", rin)
	}
	if strings.Contains(string(got[0].body), "user-1") || strings.Contains(string(got[0].body), "reader@example.com") {
		t.Fatal("the user id or the email reached corpusd's report body")
	}
	// Block creation takes only a take_id; a publisher key is refused whole.
	for name, body := range map[string]string{
		"publisher field": `{"take_id":"take-0123456789abcdef","publisher_key":"x"}`,
		"caller field":    `{"take_id":"take-0123456789abcdef","caller_key":"x"}`,
		"missing take":    `{}`,
		"bad take id":     `{"take_id":"not-a-take"}`,
		"bad body":        `{`,
	} {
		if w := post("/api/platform/takes/blocks", body, cookie("user-1")); w.Code != http.StatusBadRequest {
			t.Errorf("block %s = %d %s, want 400", name, w.Code, w.Body)
		}
	}
	if got := calls(); len(got) != 1 {
		t.Fatalf("a refused block reached corpusd: %+v", got[1:])
	}
	w = post("/api/platform/takes/blocks", `{"take_id":"take-0123456789abcdef"}`, cookie("user-1"))
	if w.Code != http.StatusOK {
		t.Fatalf("block = %d %s", w.Code, w.Body)
	}
	got = calls()
	if len(got) != 2 || got[1].path != platform.TakesPath || got[1].method != http.MethodPost || got[1].query != "action=block" {
		t.Fatalf("block corpusd call = %+v", got[1:])
	}
	var bin platform.TakeBlockIn
	if err := json.Unmarshal(got[1].body, &bin); err != nil {
		t.Fatal(err)
	}
	if bin.TakeID != "take-0123456789abcdef" || bin.CallerKey != types.TakePublisherKey("user-1") || strings.Contains(string(got[1].body), "user-1") {
		t.Fatalf("corpusd saw block %+v (%s)", bin, got[1].body)
	}
	// The block list is the caller's own, ignoring a caller-supplied key.
	w = send(httptest.NewRequest(http.MethodGet, "https://choir.news/api/platform/takes/blocks?listener_key=evil&publisher_key=evil", nil), cookie("user-1"))
	if w.Code != http.StatusOK {
		t.Fatalf("blocks = %d %s", w.Code, w.Body)
	}
	got = calls()
	if len(got) != 3 || got[2].path != platform.TakesPath || got[2].method != http.MethodGet {
		t.Fatalf("blocks corpusd call = %+v", got[2:])
	}
	q, _ := url.ParseQuery(got[2].query)
	if q.Get("action") != "blocks" || q.Get("listener_key") != types.TakePublisherKey("user-1") || q.Get("publisher_key") != "" || len(q) != 2 {
		t.Fatalf("blocks query = %q", got[2].query)
	}
	if strings.Contains(string(got[2].body), "user-1") || strings.Contains(string(got[2].body), "evil") {
		t.Fatal("a caller-supplied key reached corpusd's blocks body")
	}
	// Unblock names the caller from the credential and checks the block id.
	if w := send(httptest.NewRequest(http.MethodDelete, "https://choir.news/api/platform/takes/blocks/not-a-block", nil), cookie("user-1")); w.Code != http.StatusNotFound {
		t.Fatalf("malformed block id = %d %s, want 404", w.Code, w.Body)
	}
	if got := calls(); len(got) != 3 {
		t.Fatalf("a malformed block id reached corpusd: %+v", got[3:])
	}
	w = send(httptest.NewRequest(http.MethodDelete, "https://choir.news/api/platform/takes/blocks/block-0123456789abcdef", nil), cookie("user-1"))
	if w.Code != http.StatusOK {
		t.Fatalf("unblock = %d %s", w.Code, w.Body)
	}
	got = calls()
	if len(got) != 4 || got[3].path != platform.TakesPath || got[3].method != http.MethodPost || got[3].query != "action=unblock" {
		t.Fatalf("unblock corpusd call = %+v", got[3:])
	}
	var uin platform.TakeUnblockIn
	if err := json.Unmarshal(got[3].body, &uin); err != nil {
		t.Fatal(err)
	}
	if uin.BlockID != "block-0123456789abcdef" || uin.CallerKey != types.TakePublisherKey("user-1") || strings.Contains(string(got[3].body), "user-1") {
		t.Fatalf("corpusd saw unblock %+v (%s)", uin, got[3].body)
	}
}

// corpusd's 403 refusal of a self report or self block is relayed unchanged.
func TestTakeReportAndBlockRelayCorpusdRefusals(t *testing.T) {
	cookie, send, calls := takesHarnessKeys(t, nil, takesKeys{}, func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		if r.URL.Path != platform.TakesPath || r.Method != http.MethodPost {
			return false
		}
		action := r.URL.Query().Get("action")
		if action == "report" || action == "block" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"a publisher cannot report or block their own take"}`))
			return true
		}
		return false
	})
	if w := send(httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/takes/take-0123456789abcdef/report", strings.NewReader(`{"reason":"spam"}`)), cookie("user-1")); w.Code != http.StatusForbidden {
		t.Fatalf("self report = %d %s, want 403", w.Code, w.Body)
	}
	if w := send(httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/takes/blocks", strings.NewReader(`{"take_id":"take-0123456789abcdef"}`)), cookie("user-1")); w.Code != http.StatusForbidden {
		t.Fatalf("self block = %d %s, want 403", w.Code, w.Body)
	}
	if got := calls(); len(got) != 2 || got[0].query != "action=report" || got[1].query != "action=block" {
		t.Fatalf("corpusd calls = %+v", got)
	}
}

// mobile/fixtures/takes/routes.json is the route table both sides read: each
// row is a registered proxy route that accepts its own example.
func TestTakesRouteTableFixtureIsTheRegisteredRoutes(t *testing.T) {
	raw, err := os.ReadFile("../../mobile/fixtures/takes/routes.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Routes []struct {
			Name     string            `json:"name"`
			Method   string            `json:"method"`
			Path     string            `json:"path"`
			Auth     string            `json:"auth"`
			Headers  []string          `json:"headers"`
			Encoding string            `json:"encoding"`
			Fields   map[string]string `json:"fields"`
			Body     string            `json:"body"`
			Response string            `json:"response"`
			Status   int               `json:"status"`
		} `json:"routes"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	if len(table.Routes) != 8 {
		t.Fatalf("%d rows, want one per route (8)", len(table.Routes))
	}
	_, send, calls := takesHarnessKeys(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "audio/mp4")
		_, _ = w.Write([]byte("bytes"))
	}, takesKeys{})
	for _, row := range table.Routes {
		var req *http.Request
		switch row.Encoding {
		case "multipart":
			req = takePost(t, []byte("fake-m4a-bytes"), row.Fields)
			req.URL.Path = row.Path
		case "json":
			req = httptest.NewRequest(row.Method, "https://choir.news"+row.Path, strings.NewReader(row.Body))
		case "none":
			req = httptest.NewRequest(row.Method, "https://choir.news"+row.Path, nil)
		default:
			t.Fatalf("%s: encoding %q", row.Name, row.Encoding)
		}
		if req.Method != row.Method {
			t.Fatalf("%s: method %s, row says %s", row.Name, req.Method, row.Method)
		}
		hasComputer := false
		for _, h := range row.Headers {
			if h == "X-Choir-Computer" {
				hasComputer = true
			}
		}
		if !hasComputer && row.Auth != "operator" {
			t.Errorf("%s: a takes route row must list X-Choir-Computer", row.Name)
		}
		before := len(calls())
		w := send(req, takesKey, func(r *http.Request) { r.Header.Set("X-Choir-Computer", takesDrillComputer) })
		if row.Auth == "operator" {
			// Registered and gated: an ordinary key is refused by the operator check, not routed away.
			if w.Code != http.StatusForbidden {
				t.Errorf("%s: %d %s, want the operator gate (403)", row.Name, w.Code, w.Body)
			}
			for _, c := range calls()[before:] {
				if c.path == platform.TakesYankPath {
					t.Errorf("%s: a non-operator's yank reached corpusd", row.Name)
				}
			}
			continue
		}
		if w.Code != row.Status || len(calls()) != before+1 {
			t.Errorf("%s %s %s: %d %s, want %d and one corpusd call", row.Name, row.Method, row.Path, w.Code, w.Body, row.Status)
		}
		if _, err := os.Stat("../../mobile/fixtures/takes/" + row.Response); row.Response != "" && err != nil {
			t.Errorf("%s: response fixture %s: %v", row.Name, row.Response, err)
		}
	}
}

func TestTakeScopedReportRequiresMatchingBrowserOwner(t *testing.T) {
	cookie, send, calls := takesHarness(t, nil)
	for _, tc := range []struct {
		owner string
		want  int
	}{{"", 409}, {"other", 409}, {"user-1", 200}} {
		req := httptest.NewRequest(http.MethodPost, "https://choir.news/api/platform/takes/scoped/take-0123456789abcdef/report", strings.NewReader(`{"reason":"spam"}`))
		req.Header.Set("X-Choir-Expected-Owner", tc.owner)
		if w := send(req, cookie("user-1")); w.Code != tc.want {
			t.Fatalf("scoped report status %d want %d", w.Code, tc.want)
		}
	}
	if len(calls()) != 1 {
		t.Fatal("refused report reached corpusd")
	}
}
