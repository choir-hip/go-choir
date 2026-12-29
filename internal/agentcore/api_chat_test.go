package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/appdesk"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// POST /api/chat/turns, GET /api/chat/targets, GET /api/chat/threads and
// GET /api/chat/threads/{thread_id} (K18 G3, design 5.3). The failure list,
// written before the code:
//
//  1. no signed-in owner is 401 on all four routes; a wrong method is 405; an
//     in-process caller (a desk's ProductAPI) is 403 on all four;
//  2. targets come from the registered desks: a desk registered later is
//     listed, a retired one is not, engineering and the conductor are never
//     listed, no room is listed, and the default is autoradio when registered;
//  3. a room target is 400 "rooms are sent to the Matrix homeserver, not the
//     computer"; an unregistered or unaddressable desk is 400;
//  4. a body over 256 KiB, more than 8 attachments, a bad turn_id, thread_id or
//     parent_turn_id, no words and no macro, words over 2000 bytes, a bad mode,
//     a bad attachment, an unknown macro and an unknown field are refused and
//     reach no desk and write no record;
//  5. the Autoradio target answers with exactly the events POST
//     /api/autoradio/turns gives for the same stream, and `done` adds
//     thread_id and reply_turn_id; one model call;
//  6. the document custodian is reached through SubmitPromptBar, addressed
//     directly, with the turn_id as its command id, and the turn streams
//     status, artifact and done; a retry does not submit twice; a failed submit
//     is an error event, a failed record and a done;
//  7. any other registered desk gets one request record in its inbox and a
//     queued done, and no model call;
//  8. a turn_id names one prompt: other words or another thread is 409;
//  9. threads read back across the families, oldest first, with parents and
//     sibling branches, attachments as references only, titles of at most 120
//     characters, bounded pages;
// 10. another owner's thread is a 404 and their list is empty.

type fakePromptBar struct {
	mu    sync.Mutex
	calls []PromptBarSubmission
	err   error
}

func (f *fakePromptBar) SubmitPromptBar(_ context.Context, in PromptBarSubmission) (PromptBarReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, in)
	if f.err != nil {
		return PromptBarReceipt{}, f.err
	}
	id := "sub-" + in.CommandID
	return PromptBarReceipt{
		SubmissionID: id, State: types.RunCompleted, CreatedAt: time.Now(), StatusURL: "/api/prompt-bar/submissions/" + id,
		CommandID: in.CommandID, TrajectoryID: "traj-" + in.CommandID, DocID: "doc-" + in.CommandID, RevisionID: "rev-" + in.CommandID,
	}, nil
}

func (f *fakePromptBar) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// registerChatAutoradio installs the image's first-party Autoradio desk.
func registerChatAutoradio(t *testing.T) {
	t.Helper()
	fp, ok := appdesk.FirstPartyDesk("autoradio")
	if !ok {
		t.Fatal("the image ships no autoradio desk")
	}
	m := fp.Manifest
	set, refusals := appdesk.Derive([]appdesk.Event{{Seq: 1, Action: appdesk.ActionInstall, Package: m.Package, ManifestDigest: appdesk.Digest(m), Manifest: &m}})
	if len(refusals) != 0 {
		t.Fatalf("installing autoradio: %+v", refusals)
	}
	if err := appdesk.Reconcile(set); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = deskmanifest.RetireApp("app:autoradio") })
}

func registerChatAppDesk(t *testing.T, slug string, uid uint32) {
	t.Helper()
	d, err := deskmanifest.NewAppDesk(deskmanifest.AppDeskSpec{Name: "app:" + slug, Verbs: []string{"Cast"}, Taint: deskmanifest.TaintUntrustedInput, UID: uid, WorkerMaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if err := deskmanifest.RegisterApp(d); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = deskmanifest.RetireApp("app:" + slug) })
}

type chatEnv struct {
	rt   *Runtime
	h    *APIHandler
	fake *fakeRadio
	bar  *fakePromptBar
}

func newChatEnv(t *testing.T, script radioScript) *chatEnv {
	t.Helper()
	rt, fake := radioRuntime(t, script)
	h := NewAPIHandler(rt)
	bar := &fakePromptBar{}
	h.SetPromptBar(bar)
	return &chatEnv{rt: rt, h: h, fake: fake, bar: bar}
}

func (e *chatEnv) do(method, path, body, owner string, mutate ...func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if owner != "" {
		req.Header.Set("X-Authenticated-User", owner)
	}
	for _, m := range mutate {
		m(req)
	}
	rec := httptest.NewRecorder()
	switch {
	case path == "/api/chat/targets":
		e.h.HandleChatTargets(rec, req)
	case path == "/api/chat/turns":
		e.h.HandleChatTurns(rec, req)
	case path == "/api/chat/threads" || strings.HasPrefix(path, "/api/chat/threads?"):
		e.h.HandleChatThreads(rec, req)
	default:
		e.h.HandleChatThreadRouter(rec, req)
	}
	return rec
}

func (e *chatEnv) post(m map[string]any, owner string, mutate ...func(*http.Request)) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(m)
	return e.do(http.MethodPost, "/api/chat/turns", string(raw), owner, mutate...)
}

func deskTarget(slug string) map[string]any { return map[string]any{"kind": "desk", "slug": slug} }

func turn(turnID, thread, slug, words string) map[string]any {
	return map[string]any{"turn_id": turnID, "thread_id": thread, "target": deskTarget(slug), "words": words}
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
}

func errorOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var e apiError
	decodeJSON(t, rec, &e)
	return e.Error
}

// (1) Authentication.
func TestChatRoutesRequireTheOwner(t *testing.T) {
	e := newChatEnv(t, okAnswer("Fine."))
	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/chat/targets"}, {http.MethodPost, "/api/chat/turns"},
		{http.MethodGet, "/api/chat/threads"}, {http.MethodGet, "/api/chat/threads/t1"},
	}
	for _, r := range routes {
		if rec := e.do(r.method, r.path, `{}`, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s unauthenticated = %d, want 401 (%s)", r.method, r.path, rec.Code, rec.Body.String())
		}
		wrong := http.MethodDelete
		if rec := e.do(wrong, r.path, `{}`, "owner-1"); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s = %d, want 405", wrong, r.path, rec.Code)
		}
		inProcess := func(req *http.Request) { req.RemoteAddr = "" }
		if rec := e.do(r.method, r.path, `{}`, "owner-1", inProcess); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s from an in-process caller = %d, want 403 (a desk is not the owner)", r.method, r.path, rec.Code)
		}
	}
	if e.fake.callCount() != 0 || e.bar.count() != 0 {
		t.Fatal("a refused request reached a desk")
	}
}

// (2) Targets come from the registry.
func TestChatTargetsComeFromTheRegisteredDesks(t *testing.T) {
	e := newChatEnv(t, okAnswer("Fine."))
	type resp struct {
		Default string `json:"default"`
		Desks   []struct {
			Slug    string   `json:"slug"`
			Label   string   `json:"label"`
			Accepts []string `json:"accepts"`
		} `json:"desks"`
	}
	list := func() resp {
		t.Helper()
		rec := e.do(http.MethodGet, "/api/chat/targets", "", "owner-1")
		if rec.Code != http.StatusOK {
			t.Fatalf("targets = %d %s", rec.Code, rec.Body.String())
		}
		var r resp
		decodeJSON(t, rec, &r)
		return r
	}
	slugs := func(r resp) string {
		var s []string
		for _, d := range r.Desks {
			s = append(s, d.Slug)
		}
		return strings.Join(s, ",")
	}

	before := list()
	for _, want := range []string{"management", deskmanifest.DocumentCustodianName()} {
		if !strings.Contains(","+slugs(before)+",", ","+want+",") {
			t.Errorf("registered desk %q is not a target: %s", want, slugs(before))
		}
	}
	for _, never := range []string{"research", "engineering", "conductor", "front", "beat", "research_web", "management_task"} {
		if strings.Contains(","+slugs(before)+",", ","+never+",") {
			t.Errorf("%q must not be a chat target: %s", never, slugs(before))
		}
	}
	if strings.Contains(slugs(before), "autoradio") {
		t.Fatalf("autoradio is listed before its desk is registered: %s", slugs(before))
	}
	if before.Default != before.Desks[0].Slug {
		t.Errorf("with no autoradio desk the default is the first target %q, got %q", before.Desks[0].Slug, before.Default)
	}

	registerChatAutoradio(t)
	registerChatAppDesk(t, "chatnotes", 62801)
	after := list()
	if after.Default != "autoradio" {
		t.Errorf("default = %q, want autoradio", after.Default)
	}
	for _, want := range []string{"autoradio", "chatnotes"} {
		if !strings.Contains(","+slugs(after)+",", ","+want+",") {
			t.Errorf("desk registered later is not a target: %s", slugs(after))
		}
	}
	for _, d := range after.Desks {
		if d.Label == "" || strings.Join(d.Accepts, ",") != "manual,voice" {
			t.Errorf("target %+v needs a label and the modes it takes", d)
		}
		if strings.Contains(d.Slug, "room") || strings.HasPrefix(d.Slug, "app:") {
			t.Errorf("target slug %q", d.Slug)
		}
	}

	if err := deskmanifest.RetireApp("app:chatnotes"); err != nil {
		t.Fatal(err)
	}
	if got := slugs(list()); strings.Contains(got, "chatnotes") {
		t.Fatalf("a retired desk is still a target: %s", got)
	}
}

// (3) and (4) What is refused, and that nothing was written or called.
func TestChatTurnRefusals(t *testing.T) {
	e := newChatEnv(t, okAnswer("Fine."))
	registerChatAutoradio(t)

	filesRoot, repoRoot := t.TempDir(), t.TempDir()
	t.Setenv("AUTOPUTER_FILES_ROOT", filesRoot)
	e.rt.cfg.SkillsRoot = repoRoot

	with := func(base map[string]any, k string, v any) map[string]any {
		out := map[string]any{}
		for kk, vv := range base {
			out[kk] = vv
		}
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
		return out
	}
	good := turn("t1", "th1", "autoradio", "What is on?")
	longID := strings.Repeat("a", 65)
	nine := make([]map[string]any, 9)
	for i := range nine {
		nine[i] = map[string]any{"kind": "file", "path": fmt.Sprintf("/docs/%d.txt", i), "title": "x"}
	}
	cases := []struct {
		name   string
		body   map[string]any
		status int
		msg    string
	}{
		{"room target", with(good, "target", map[string]any{"kind": "room", "home": "matrix-a", "room_id": "!r:matrix-a", "name": "Family"}), 400, "rooms are sent to the Matrix homeserver, not the computer"},
		{"bare room target", with(good, "target", map[string]any{"kind": "room"}), 400, "rooms are sent to the Matrix homeserver, not the computer"},
		{"unknown desk", with(good, "target", deskTarget("nosuchdesk")), 400, "registered desk"},
		{"engineering is not addressable", with(good, "target", deskTarget("engineering")), 400, "registered desk"},
		{"app prefix is not a slug", with(good, "target", deskTarget("app:autoradio")), 400, "registered desk"},
		{"no target", with(good, "target", nil), 400, "target"},
		{"target kind", with(good, "target", map[string]any{"kind": "person", "slug": "x"}), 400, "target.kind"},
		{"turn_id missing", with(good, "turn_id", nil), 400, "turn_id"},
		{"turn_id bad", with(good, "turn_id", "bad id!"), 400, "turn_id"},
		{"turn_id colon", with(good, "turn_id", "a:b"), 400, "turn_id"},
		{"turn_id too long", with(good, "turn_id", longID), 400, "turn_id"},
		{"thread_id missing", with(good, "thread_id", nil), 400, "thread_id"},
		{"thread_id bad", with(good, "thread_id", "../x"), 400, "thread_id"},
		{"parent bad", with(good, "parent_turn_id", "no way"), 400, "parent_turn_id"},
		{"parent is the turn", with(good, "parent_turn_id", "t1"), 400, "parent_turn_id"},
		{"no words and no macro", with(good, "words", nil), 400, "words"},
		{"blank words", with(good, "words", "   "), 400, "words"},
		{"words over 2000 bytes", with(good, "words", strings.Repeat("x", 2001)), 400, "words"},
		{"bad mode", with(good, "mode", "shout"), 400, "mode"},
		{"unknown field", with(good, "nonsense", 1), 400, "decode"},
		{"nine attachments", with(good, "attachments", nine), 400, "at most 8"},
		{"attachment kind", with(good, "attachments", []map[string]any{{"kind": "video", "path": "/a", "title": "x"}}), 400, "kind"},
		{"file with no path", with(good, "attachments", []map[string]any{{"kind": "file", "title": "x"}}), 400, "path"},
		{"file path climbs", with(good, "attachments", []map[string]any{{"kind": "file", "path": "/a/../../etc/passwd", "title": "x"}}), 400, "path"},
		{"file path with bytes", with(good, "attachments", []map[string]any{{"kind": "file", "path": "/a\u0000b", "title": "x"}}), 400, "path"},
		{"texture with a path", with(good, "attachments", []map[string]any{{"kind": "texture", "path": "/a", "title": "x"}}), 400, "texture"},
		{"texture bad doc id", with(good, "attachments", []map[string]any{{"kind": "texture", "doc_id": "../x", "title": "x"}}), 400, "texture"},
		{"story with both", with(good, "attachments", []map[string]any{{"kind": "story", "doc_id": "d1", "address": "pub:a", "title": "x"}}), 400, "story"},
		{"mail with no address", with(good, "attachments", []map[string]any{{"kind": "mail", "title": "x"}}), 400, "mail"},
		{"attachment title too long", with(good, "attachments", []map[string]any{{"kind": "mail", "address": "a@b", "title": strings.Repeat("t", 201)}}), 400, "title"},
		{"unknown macro", with(good, "macro", map[string]any{"slug": "no-such-macro"}), 404, "macro"},
		{"bad macro slug", with(good, "macro", map[string]any{"slug": "Bad Slug"}), 400, "macro"},
		{"page text too large", with(good, "page", map[string]any{"text": strings.Repeat("p", autoradioMaxPage+1)}), 413, "page.text"},
	}
	for _, c := range cases {
		rec := e.post(c.body, "owner-1")
		if rec.Code != c.status || !strings.Contains(errorOf(t, rec), c.msg) {
			t.Errorf("%s: got %d %q, want %d containing %q", c.name, rec.Code, rec.Body.String(), c.status, c.msg)
		}
	}
	// The room message is exact.
	if got := errorOf(t, e.post(with(good, "target", map[string]any{"kind": "room"}), "owner-1")); got != "rooms are sent to the Matrix homeserver, not the computer" {
		t.Errorf("room refusal = %q", got)
	}
	// Body over the bound, and malformed bodies.
	big := `{"turn_id":"t1","thread_id":"th1","target":{"kind":"desk","slug":"autoradio"},"words":"` + strings.Repeat("x", chatMaxBody) + `"}`
	if rec := e.do(http.MethodPost, "/api/chat/turns", big, "owner-1"); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("body over 256 KiB = %d, want 413", rec.Code)
	}
	for _, body := range []string{``, `{`, `[]`, `{"turn_id":"t1"} {}`} {
		if rec := e.do(http.MethodPost, "/api/chat/turns", body, "owner-1"); rec.Code != http.StatusBadRequest {
			t.Errorf("body %q = %d, want 400", body, rec.Code)
		}
	}
	if e.fake.callCount() != 0 || e.bar.count() != 0 {
		t.Fatalf("a refused turn reached a desk: model calls %d, submits %d", e.fake.callCount(), e.bar.count())
	}
	recs, _, _, err := e.rt.store.ListCommitmentRecordsBySubjectRefOfComputer(context.Background(), "owner-1", e.rt.cfg.ComputerID, "chat_role", "prompt", 50)
	if err != nil || len(recs) != 0 {
		t.Fatalf("refused turns left %d records (%v)", len(recs), err)
	}
}

func chatRecord(t *testing.T, e *chatEnv, owner, id string) *types.CommitmentRecord {
	t.Helper()
	rec, err := e.rt.store.GetCommitmentRecord(context.Background(), owner, e.rt.cfg.ComputerID, id)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// (5) The Autoradio desk through chat gives the Autoradio route's events.
func TestChatTurnToAutoradioIsTheAutoradioTurn(t *testing.T) {
	script := okAnswer("The top story is a strike in ", "Nancy. It ended after ", "3.5 weeks. Talks resume Monday.")
	e := newChatEnv(t, script)
	registerChatAutoradio(t)

	// The Autoradio route's events for the same words and page.
	direct := radioPost(e.rt, `{"turn_id":"d-1","words":"What is the top story?","page":{"address":"pub:front@3","title":"Front page","text":"A strike ended in Nancy."}}`)
	directEvents := parseSSE(t, direct.Body.String())

	body := turn("c-1", "th-1", "autoradio", "What is the top story?")
	body["page"] = map[string]any{"address": "pub:front@3", "title": "Front page", "text": "A strike ended in Nancy."}
	body["mode"] = "voice"
	rec := e.post(body, "owner-1")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("status %d type %q: %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	evs := parseSSE(t, rec.Body.String())
	if strings.Join(speechOf(evs), "|") != strings.Join(speechOf(directEvents), "|") || len(speechOf(evs)) != 3 {
		t.Fatalf("speech %q differs from the Autoradio route's %q", speechOf(evs), speechOf(directEvents))
	}
	if len(eventsNamed(directEvents, "done")) != 1 || directEvents[len(directEvents)-1].Name != "done" {
		t.Fatalf("the Autoradio route's own events changed: %v", directEvents)
	}
	if _, has := directEvents[len(directEvents)-1].Data["thread_id"]; has {
		t.Fatal("POST /api/autoradio/turns must not carry thread fields")
	}
	done := eventsNamed(evs, "done")[0].Data
	if done["status"] != "completed" || done["thread_id"] != "th-1" || done["reply_turn_id"] != "c-1.r" || done["turn_id"] != "c-1" {
		t.Fatalf("done %v", done)
	}
	if e.fake.callCount() != 2 {
		t.Fatalf("model calls %d, want one per turn", e.fake.callCount())
	}

	req := chatRecord(t, e, "owner-1", "autoradio-turn-req:c-1")
	if req == nil {
		t.Fatal("no autoradio request record: the record ids stay autoradio-turn-*")
	}
	for k, want := range map[string]string{
		"desk": "app:autoradio", "record_kind": "autoradio.turn", "chat_role": "prompt", "chat_thread": "th-1",
		"target": "desk:autoradio", "mode": "voice", "attachment_count": "0", "status": "sent",
		"words_sha256": sha256Hex("What is the top story?"),
	} {
		if req.SubjectRefs[k] != want {
			t.Errorf("request ref %s = %q, want %q", k, req.SubjectRefs[k], want)
		}
	}
	rep := chatRecord(t, e, "owner-1", "autoradio-turn-rep:c-1")
	if rep == nil || rep.SubjectRefs["chat_role"] != "reply" || rep.SubjectRefs["chat_thread"] != "th-1" || rep.SubjectRefs["status"] != "completed" {
		t.Fatalf("report record %+v", rep)
	}
	// The direct route's records carry no thread.
	if d := chatRecord(t, e, "owner-1", "autoradio-turn-req:d-1"); d == nil || d.SubjectRefs["chat_thread"] != "" {
		t.Fatalf("the Autoradio route's record carries a thread: %+v", d)
	}

	// A retry replays with no second call.
	again := e.post(body, "owner-1")
	if got := eventsNamed(parseSSE(t, again.Body.String()), "done")[0].Data; got["replayed"] != true || got["thread_id"] != "th-1" {
		t.Fatalf("replay done %v", got)
	}
	if e.fake.callCount() != 2 {
		t.Fatal("a replay called the model")
	}
	// The same id with other words, or in another thread, is a conflict.
	other := turn("c-1", "th-1", "autoradio", "Something else entirely")
	if rec := e.post(other, "owner-1"); rec.Code != http.StatusConflict {
		t.Errorf("same turn_id, other words = %d, want 409", rec.Code)
	}
	moved := turn("c-1", "th-2", "autoradio", "What is the top story?")
	moved["page"] = body["page"]
	if rec := e.post(moved, "owner-1"); rec.Code != http.StatusConflict {
		t.Errorf("same turn_id, other thread = %d, want 409", rec.Code)
	}
}

func TestChatTurnToAutoradioNeedsAStreamingModel(t *testing.T) {
	rt, _ := testRuntime(t) // the stub provider cannot stream
	h := NewAPIHandler(rt)
	registerChatAutoradio(t)
	raw, _ := json.Marshal(turn("t1", "th1", "autoradio", "Hello"))
	req := httptest.NewRequest(http.MethodPost, "/api/chat/turns", strings.NewReader(string(raw)))
	req.Header.Set("X-Authenticated-User", "owner-1")
	rec := httptest.NewRecorder()
	h.HandleChatTurns(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("a provider that cannot stream = %d, want 503", rec.Code)
	}
}

// (6) The document custodian.
func TestChatTurnToTheDocumentDeskSubmitsThePromptBar(t *testing.T) {
	e := newChatEnv(t, okAnswer("Never called."))
	custodian := deskmanifest.DocumentCustodianName()
	body := turn("x-1", "th-doc", custodian, "Draft a note about the strike.")
	body["attachments"] = []map[string]any{{"kind": "texture", "doc_id": "doc-9", "title": "Earlier note"}}
	rec := e.post(body, "owner-1", func(r *http.Request) { r.Header.Set("X-Authenticated-Email", "Owner <Owner@Example.com>") })
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	if e.bar.count() != 1 {
		t.Fatalf("submits %d, want 1", e.bar.count())
	}
	in := e.bar.calls[0]
	if in.OwnerID != "owner-1" || in.CommandID != "x-1" || in.Text != "Draft a note about the strike." || !in.Direct || in.InProcess || in.OwnerEmail != "owner@example.com" {
		t.Fatalf("submission %+v: the turn_id is the command id and the desk is addressed directly", in)
	}
	evs := parseSSE(t, rec.Body.String())
	var names []string
	for _, ev := range evs {
		names = append(names, ev.Name)
	}
	if strings.Join(names, ",") != "status,artifact,done" {
		t.Fatalf("events %v", names)
	}
	art := eventsNamed(evs, "artifact")[0].Data
	if art["kind"] != "texture" || art["doc_id"] != "doc-x-1" || art["revision_id"] != "rev-x-1" || art["submission_id"] != "sub-x-1" {
		t.Fatalf("artifact %v", art)
	}
	done := eventsNamed(evs, "done")[0].Data
	if done["status"] != "accepted" || done["thread_id"] != "th-doc" || done["reply_turn_id"] != "x-1.r" || done["doc_id"] != "doc-x-1" || done["replayed"] != false {
		t.Fatalf("done %v", done)
	}
	if e.fake.callCount() != 0 {
		t.Fatal("the document desk's turn called the Autoradio model")
	}
	req := chatRecord(t, e, "owner-1", "chat-turn-req:x-1")
	rep := chatRecord(t, e, "owner-1", "chat-turn-rep:x-1")
	if req == nil || rep == nil {
		t.Fatalf("records req=%v rep=%v", req, rep)
	}
	if req.SubjectRefs["record_kind"] != "chat.prompt" || rep.SubjectRefs["record_kind"] != "chat.reply" ||
		req.SubjectRefs["desk"] != custodian || req.SubjectRefs["target"] != "desk:"+custodian ||
		req.SubjectRefs["status"] != "submitted" || rep.SubjectRefs["status"] != "accepted" ||
		req.SubjectRefs["attachment_count"] != "1" || req.SubjectRefs["words_sha256"] != sha256Hex("Draft a note about the strike.") {
		t.Fatalf("refs req=%v rep=%v", req.SubjectRefs, rep.SubjectRefs)
	}
	if req.Inbox != "" {
		t.Fatalf("the document turn must not also wake an inbox: %q", req.Inbox)
	}
	if !strings.Contains(strings.Join(req.Provenance.Labels, " "), "chat_prompt") || !strings.Contains(strings.Join(rep.Provenance.Labels, " "), "chat_reply") {
		t.Fatalf("labels req=%v rep=%v", req.Provenance.Labels, rep.Provenance.Labels)
	}

	// A retry replays the settled turn: no second submit.
	again := e.post(body, "owner-1")
	adone := eventsNamed(parseSSE(t, again.Body.String()), "done")[0].Data
	if again.Code != http.StatusOK || adone["replayed"] != true || adone["status"] != "accepted" || e.bar.count() != 1 {
		t.Fatalf("retry: %d done %v submits %d", again.Code, adone, e.bar.count())
	}
	if rec := e.post(turn("x-1", "th-doc", custodian, "other words"), "owner-1"); rec.Code != http.StatusConflict {
		t.Errorf("same turn_id, other words = %d, want 409", rec.Code)
	}
	if rec := e.post(turn("x-1", "th-other", custodian, "Draft a note about the strike."), "owner-1"); rec.Code != http.StatusConflict {
		t.Errorf("same turn_id, other thread = %d, want 409", rec.Code)
	}
	if e.bar.count() != 1 {
		t.Fatalf("a refused retry submitted: %d", e.bar.count())
	}
}

func TestChatTurnToTheDocumentDeskReportsAFailedSubmit(t *testing.T) {
	e := newChatEnv(t, okAnswer("Never called."))
	custodian := deskmanifest.DocumentCustodianName()
	e.bar.err = &PromptBarError{Status: http.StatusBadRequest, Message: "prompt refused: nope", Err: errors.New("cause")}
	rec := e.post(turn("f-1", "th-f", custodian, "Draft this."), "owner-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("a stream that fails is still a stream: %d %s", rec.Code, rec.Body.String())
	}
	evs := parseSSE(t, rec.Body.String())
	if errs := eventsNamed(evs, "error"); len(errs) != 1 || errs[0].Data["reason"] != "prompt refused: nope" {
		t.Fatalf("events %v", evs)
	}
	if d := eventsNamed(evs, "done")[0].Data; d["status"] != "failed" {
		t.Fatalf("done %v", d)
	}
	if rep := chatRecord(t, e, "owner-1", "chat-turn-rep:f-1"); rep != nil {
		t.Fatal("a failed turn took the deterministic reply id: a retry could never succeed")
	}
	recs, _, _, _ := e.rt.store.ListCommitmentRecordsBySubjectRefOfComputer(context.Background(), "owner-1", e.rt.cfg.ComputerID, "chat_thread", "th-f", 10)
	statuses := map[string]bool{}
	for _, r := range recs {
		statuses[r.SubjectRefs["chat_role"]+":"+r.SubjectRefs["status"]] = true
	}
	if !statuses["prompt:submitted"] || !statuses["reply:failed"] || len(recs) != 2 {
		t.Fatalf("records %v", statuses)
	}
	// The retry succeeds and settles the turn.
	e.bar.err = nil
	if rec := e.post(turn("f-1", "th-f", custodian, "Draft this."), "owner-1"); rec.Code != http.StatusOK || chatRecord(t, e, "owner-1", "chat-turn-rep:f-1") == nil {
		t.Fatalf("retry %d, reply %v", rec.Code, chatRecord(t, e, "owner-1", "chat-turn-rep:f-1"))
	}
}

func TestChatTurnToTheDocumentDeskWithNoServiceIs503(t *testing.T) {
	rt, _ := radioRuntime(t, okAnswer("x"))
	h := NewAPIHandler(rt) // no SetPromptBar
	raw, _ := json.Marshal(turn("n-1", "th1", deskmanifest.DocumentCustodianName(), "Hi"))
	req := httptest.NewRequest(http.MethodPost, "/api/chat/turns", strings.NewReader(string(raw)))
	req.Header.Set("X-Authenticated-User", "owner-1")
	rec := httptest.NewRecorder()
	h.HandleChatTurns(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", rec.Code)
	}
}

// (7) Any other registered desk with a standing per-owner inbox.
func TestChatTurnToAnotherDeskWritesOneRequestInItsInbox(t *testing.T) {
	e := newChatEnv(t, okAnswer("Never called."))
	registerChatAppDesk(t, "chatnotes", 62802)
	owner := "owner-1"
	// Per-subject system desks without a standing chat agent (such as research)
	// are refused 400 rather than writing dead-letter records.
	if rec := e.post(turn("g-research", "th-r", "research", "Find the strike coverage."), owner); rec.Code != http.StatusBadRequest {
		t.Fatalf("research turn = %d %s, want 400", rec.Code, rec.Body.String())
	}
	for _, c := range []struct{ slug, inbox string }{
		{"management", "management:owner-1"},
		{"chatnotes", "app:chatnotes:owner-1"},
	} {
		turnID := "g-" + c.slug
		body := turn(turnID, "th-r", c.slug, "Find the strike coverage.")
		body["mode"] = "voice"
		rec := e.post(body, owner)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", c.slug, rec.Code, rec.Body.String())
		}
		evs := parseSSE(t, rec.Body.String())
		st := eventsNamed(evs, "status")
		if len(st) != 1 || !strings.HasPrefix(st[0].Data["text"].(string), "Handed to ") {
			t.Fatalf("%s status events %v", c.slug, evs)
		}
		done := eventsNamed(evs, "done")[0].Data
		if done["status"] != "queued" || done["thread_id"] != "th-r" || done["turn_id"] != turnID || done["replayed"] != false {
			t.Fatalf("%s done %v", c.slug, done)
		}
		req := chatRecord(t, e, owner, "chat-turn-req:"+turnID)
		if req == nil {
			t.Fatalf("%s: no request record", c.slug)
		}
		if req.Inbox != c.inbox || req.Addressee != c.inbox || req.Directive == nil || req.Directive.Objective != "Find the strike coverage." ||
			req.Provenance.Origin != types.OriginOwner {
			t.Fatalf("%s request %+v inbox %q", c.slug, req, req.Inbox)
		}
		for k, want := range map[string]string{
			"record_kind": "chat.prompt", "chat_role": "prompt", "chat_thread": "th-r", "turn_id": turnID,
			"status": "queued", "mode": "voice", "attachment_count": "0",
			"words_sha256": sha256Hex("Find the strike coverage."),
		} {
			if req.SubjectRefs[k] != want {
				t.Errorf("%s ref %s = %q, want %q", c.slug, k, req.SubjectRefs[k], want)
			}
		}
		// The desk is woken: its inbox holds the record, and for management
		// WakeRecordsInbox resolves its standing agent and starts a real run.
		recs, err := e.rt.store.ListInboxRecords(context.Background(), owner, e.rt.cfg.ComputerID, c.inbox, 0, 0)
		if err != nil || len(recs) != 1 || recs[0].RecordID != "chat-turn-req:"+turnID {
			t.Fatalf("%s inbox %s holds %d records (%v)", c.slug, c.inbox, len(recs), err)
		}
		if c.slug == "management" {
			run, err := e.rt.WakeRecordsInbox(context.Background(), owner, e.rt.cfg.ComputerID, c.inbox)
			if err != nil || run == nil {
				t.Fatalf("management WakeRecordsInbox(%s) = (%v, %v), want a started run", c.inbox, run, err)
			}
		}
		// A retry commits nothing more.
		again := e.post(body, owner)
		if got := eventsNamed(parseSSE(t, again.Body.String()), "done")[0].Data; again.Code != http.StatusOK || got["replayed"] != true {
			t.Fatalf("%s retry %d %v", c.slug, again.Code, got)
		}
		if recs, _ := e.rt.store.ListInboxRecords(context.Background(), owner, e.rt.cfg.ComputerID, c.inbox, 0, 0); len(recs) != 1 {
			t.Fatalf("%s retry committed again: %d", c.slug, len(recs))
		}
		if rec := e.post(turn(turnID, "th-r", c.slug, "different"), owner); rec.Code != http.StatusConflict {
			t.Errorf("%s: other words = %d, want 409", c.slug, rec.Code)
		}
	}
	if e.fake.callCount() != 0 || e.bar.count() != 0 {
		t.Fatal("a desk request called a model or the prompt bar")
	}
}

func TestChatTurnWithAMacroSendsItsBodyAndRecordsOnlyItsSlug(t *testing.T) {
	e := newChatEnv(t, okAnswer("Done."))
	registerChatAutoradio(t)
	repoRoot := t.TempDir()
	e.rt.cfg.SkillsRoot = repoRoot
	t.Setenv("AUTOPUTER_FILES_ROOT", t.TempDir())
	if err := os.MkdirAll(filepath.Join(repoRoot, "weekly-brief"), 0o755); err != nil {
		t.Fatal(err)
	}
	skill := "---\nname: Weekly brief\ndescription: Summarise the week.\ntarget: desk:autoradio\nargs: required\n---\nSummarise the week in three lines.\n"
	if err := os.WriteFile(filepath.Join(repoRoot, "weekly-brief", "SKILL.md"), []byte(skill), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ desk, args, reason string }{
		{"management", "sports", "target"},
		{"autoradio", "  ", "arguments"},
	} {
		bad := turn("bad-"+tc.reason, "th-bad", tc.desk, "/weekly-brief")
		bad["macro"] = map[string]any{"slug": "weekly-brief", "args": tc.args}
		if r := e.post(bad, "owner-1"); r.Code != 400 || !strings.Contains(r.Body.String(), tc.reason) {
			t.Fatalf("macro %s = %d %s", tc.reason, r.Code, r.Body.String())
		}
	}
	body := turn("m-1", "th-m", "autoradio", "")
	delete(body, "words")
	body["macro"] = map[string]any{"slug": "weekly-brief", "args": "focus on sports"}
	rec := e.post(body, "owner-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("macro alone = %d %s", rec.Code, rec.Body.String())
	}
	if e.fake.callCount() != 1 {
		t.Fatalf("calls %d", e.fake.callCount())
	}
	user := fullUser(e.fake.calls[0].req)
	if !strings.Contains(user, "Summarise the week in three lines.") || !strings.Contains(user, "focus on sports") {
		t.Fatalf("the model was not shown the macro and its arguments: %q", user)
	}
	req := chatRecord(t, e, "owner-1", "autoradio-turn-req:m-1")
	if req.SubjectRefs["macro_slug"] != "weekly-brief" || req.SubjectRefs["chat_text"] != "/weekly-brief focus on sports" {
		t.Fatalf("refs %v", req.SubjectRefs)
	}
	var threadRows struct {
		Rows []ChatRow `json:"rows"`
	}
	decodeJSON(t, e.do(http.MethodGet, "/api/chat/threads/th-m", "", "owner-1"), &threadRows)
	if len(threadRows.Rows) < 1 || threadRows.Rows[0].MacroSlug != "weekly-brief" || threadRows.Rows[0].Text != "/weekly-brief focus on sports" {
		t.Fatalf("rows %+v", threadRows.Rows)
	}
	if strings.Contains(rec.Body.String(), "Summarise the week") {
		t.Fatal("the macro's text came back in the stream")
	}
}

// (9) and (10) Threads read back across the families.
func TestChatThreadsRoundTripBranchesAttachmentsAndOwners(t *testing.T) {
	e := newChatEnv(t, okAnswer("One answer."))
	registerChatAutoradio(t)
	owner, stranger := "owner-1", "owner-2"

	long := "Tell me about the long running strike in Nancy " + strings.Repeat("and its many consequences ", 10)
	mk := func(id, parent, words string) map[string]any {
		b := turn(id, "th-a", "autoradio", words)
		if parent != "" {
			b["parent_turn_id"] = parent
		}
		return b
	}
	first := mk("a1", "", long)
	first["attachments"] = []map[string]any{{"kind": "file", "path": "/docs/strike.pdf", "title": "strike.pdf"}, {"kind": "story", "address": "pub:front@3", "title": "Front"}}
	steps := []map[string]any{first, mk("a2", "a1", "And then?"), mk("a3", "a1", "Or tell me about sports instead")}
	for _, s := range steps {
		if rec := e.post(s, owner); rec.Code != http.StatusOK {
			t.Fatalf("%v = %d %s", s["turn_id"], rec.Code, rec.Body.String())
		}
		time.Sleep(2 * time.Millisecond) // distinct commit times
	}
	// A second thread to another desk.
	if rec := e.post(turn("r1", "th-b", "management", "Find strike coverage."), owner); rec.Code != http.StatusOK {
		t.Fatalf("management turn = %d", rec.Code)
	}

	var list struct {
		Threads []chatThreadSummary `json:"threads"`
		Next    string              `json:"next"`
	}
	decodeJSON(t, e.do(http.MethodGet, "/api/chat/threads", "", owner), &list)
	if len(list.Threads) != 2 || list.Threads[0].ThreadID != "th-b" || list.Threads[1].ThreadID != "th-a" {
		t.Fatalf("threads %+v (newest first)", list.Threads)
	}
	a := list.Threads[1]
	if a.TurnCount != 3 || a.Target.Kind != "desk" || a.Target.Slug != "autoradio" || a.UpdatedAt == "" {
		t.Fatalf("summary %+v", a)
	}
	if n := len([]rune(a.Title)); n == 0 || n > 120 || !strings.HasPrefix(a.Title, "Tell me about the long running strike") {
		t.Fatalf("title %q (%d runes): the first prompt's, at most 120", a.Title, n)
	}
	if list.Threads[0].Target.Slug != "management" || list.Threads[0].TurnCount != 1 {
		t.Fatalf("management summary %+v", list.Threads[0])
	}

	rec := e.do(http.MethodGet, "/api/chat/threads/th-a", "", owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("thread = %d %s", rec.Code, rec.Body.String())
	}
	var thread chatThreadResponse
	decodeJSON(t, rec, &thread)
	if thread.ThreadID != "th-a" || thread.Truncated || thread.Target.Slug != "autoradio" {
		t.Fatalf("thread %+v", thread)
	}
	var got []string
	for _, r := range thread.Rows {
		got = append(got, fmt.Sprintf("%s/%s<%s", r.Role, r.TurnID, r.ParentTurnID))
	}
	want := "user/a1<,desk/a1.r<a1,user/a2<a1,desk/a2.r<a2,user/a3<a1,desk/a3.r<a3"
	if strings.Join(got, ",") != want {
		t.Fatalf("rows %s\nwant %s", strings.Join(got, ","), want)
	}
	for i, r := range thread.Rows {
		if r.ThreadID != "th-a" || r.Target.Slug != "autoradio" || r.CreatedAt == "" || r.Status == "" || r.Attachments == nil || r.Artifacts == nil {
			t.Errorf("row %d %+v", i, r)
		}
		if i > 0 && r.CreatedAt < thread.Rows[i-1].CreatedAt {
			t.Errorf("row %d is older than the row before it", i)
		}
	}
	if thread.Rows[0].Text != strings.TrimSpace(long) || thread.Rows[0].Status != "sent" || thread.Rows[1].Text != "One answer." || thread.Rows[1].Status != "completed" {
		t.Fatalf("texts %+v / %+v", thread.Rows[0], thread.Rows[1])
	}
	atts := thread.Rows[0].Attachments
	if len(atts) != 2 || atts[0] != (chatAttachment{Kind: "file", Path: "/docs/strike.pdf", Title: "strike.pdf"}) || atts[1] != (chatAttachment{Kind: "story", Address: "pub:front@3", Title: "Front"}) {
		t.Fatalf("attachments %+v: references only", atts)
	}
	if strings.Contains(rec.Body.String(), "sha256") || strings.Contains(rec.Body.String(), "words_sha") {
		t.Fatal("hashes are the tape's, not the thread's")
	}

	rd := e.do(http.MethodGet, "/api/chat/threads/th-b", "", owner)
	var rthread chatThreadResponse
	decodeJSON(t, rd, &rthread)
	if len(rthread.Rows) != 1 || rthread.Rows[0].Role != "user" || rthread.Rows[0].Status != "queued" || rthread.Rows[0].Target.Slug != "management" {
		t.Fatalf("management thread %+v", rthread.Rows)
	}

	// Pages are bounded and chain by their cursor.
	var page1, page2 struct {
		Threads []chatThreadSummary `json:"threads"`
		Next    string              `json:"next"`
	}
	decodeJSON(t, e.do(http.MethodGet, "/api/chat/threads?limit=1", "", owner), &page1)
	if len(page1.Threads) != 1 || page1.Threads[0].ThreadID != "th-b" || page1.Next == "" {
		t.Fatalf("page 1 %+v", page1)
	}
	decodeJSON(t, e.do(http.MethodGet, "/api/chat/threads?limit=1&after="+page1.Next, "", owner), &page2)
	if len(page2.Threads) != 1 || page2.Threads[0].ThreadID != "th-a" || page2.Next != "" {
		t.Fatalf("page 2 %+v", page2)
	}
	for _, bad := range []string{"limit=0", "limit=101", "limit=x", "after=nonsense"} {
		if rec := e.do(http.MethodGet, "/api/chat/threads?"+bad, "", owner); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", bad, rec.Code)
		}
	}

	// (10) Another owner sees none of it, and may use the same ids.
	if rec := e.do(http.MethodGet, "/api/chat/threads/th-a", "", stranger); rec.Code != http.StatusNotFound {
		t.Errorf("another owner's thread = %d, want 404", rec.Code)
	}
	var theirs struct {
		Threads []chatThreadSummary `json:"threads"`
	}
	decodeJSON(t, e.do(http.MethodGet, "/api/chat/threads", "", stranger), &theirs)
	if theirs.Threads == nil || len(theirs.Threads) != 0 {
		t.Fatalf("another owner's list %+v", theirs.Threads)
	}
	if rec := e.post(mk("a1", "", "Mine, not theirs"), stranger); rec.Code != http.StatusOK {
		t.Fatalf("the same ids under another owner = %d %s", rec.Code, rec.Body.String())
	}
	var mine chatThreadResponse
	decodeJSON(t, e.do(http.MethodGet, "/api/chat/threads/th-a", "", stranger), &mine)
	if len(mine.Rows) != 2 || mine.Rows[0].Text != "Mine, not theirs" {
		t.Fatalf("their thread %+v", mine.Rows)
	}
	var still chatThreadResponse
	decodeJSON(t, e.do(http.MethodGet, "/api/chat/threads/th-a", "", owner), &still)
	if len(still.Rows) != 6 {
		t.Fatalf("the first owner's thread changed: %d rows", len(still.Rows))
	}

	// Unknown and malformed ids are a 404.
	for _, id := range []string{"nope", "th-a%2Fx", "a%20b", strings.Repeat("z", 65)} {
		if rec := e.do(http.MethodGet, "/api/chat/threads/"+id, "", owner); rec.Code != http.StatusNotFound {
			t.Errorf("thread %q = %d, want 404", id, rec.Code)
		}
	}
}

// A failed reply never hides a completed one, and a thread with a failed turn
// still lists it.
func TestChatThreadShowsTheBestSettlementOfATurn(t *testing.T) {
	e := newChatEnv(t, func(_ int, _ context.Context, _ provideriface.TextStreamRequest, _ func(string)) (*provideriface.TextStreamResponse, error) {
		return nil, errors.New("refused")
	})
	registerChatAutoradio(t)
	if rec := e.post(turn("z1", "th-z", "autoradio", "Hello?"), "owner-1"); rec.Code != http.StatusOK {
		t.Fatalf("%d", rec.Code)
	}
	var thread chatThreadResponse
	decodeJSON(t, e.do(http.MethodGet, "/api/chat/threads/th-z", "", "owner-1"), &thread)
	if len(thread.Rows) != 2 || thread.Rows[1].Role != "desk" || thread.Rows[1].Status != "failed" {
		t.Fatalf("rows %+v", thread.Rows)
	}
}

// A turn_id belongs either to one chat thread or to the direct /api/autoradio/turns
// route, never both — collisions are refused 409 in both directions (Seat 1 B3).
func TestChatAndDirectAutoradioTurnIDCollisionRefusedInBothDirections(t *testing.T) {
	e := newChatEnv(t, okAnswer("One answer."))
	registerChatAutoradio(t)
	owner := "owner-1"

	direct := func(turnID, words string) *httptest.ResponseRecorder {
		raw, err := json.Marshal(map[string]any{"turn_id": turnID, "words": words})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/autoradio/turns", strings.NewReader(string(raw)))
		req.Header.Set("X-Authenticated-User", owner)
		rec := httptest.NewRecorder()
		e.h.HandleAutoradioTurns(rec, req)
		return rec
	}

	// 1. Chat turn first -> direct /api/autoradio/turns with same turn_id and words is 409.
	if rec := e.post(turn("col-chat-first", "th-col", "autoradio", "Same words"), owner); rec.Code != http.StatusOK {
		t.Fatalf("chat turn = %d %s", rec.Code, rec.Body.String())
	}
	if rec := direct("col-chat-first", "Same words"); rec.Code != http.StatusConflict {
		t.Fatalf("direct after chat same turn_id = %d %s, want 409", rec.Code, rec.Body.String())
	}

	// 2. Direct /api/autoradio/turns first -> chat turn with same turn_id and words is 409.
	if rec := direct("col-direct-first", "Same words"); rec.Code != http.StatusOK {
		t.Fatalf("direct turn = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.post(turn("col-direct-first", "th-col", "autoradio", "Same words"), owner); rec.Code != http.StatusConflict {
		t.Fatalf("chat after direct same turn_id = %d %s, want 409", rec.Code, rec.Body.String())
	}
}
