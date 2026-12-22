package apihandler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/content"
	"github.com/yusefmosiah/go-choir/internal/desktopstate"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/mediastate"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/routekinds"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/textureowner"
)

func TestRegisterRoutesPreservesCanonicalTable(t *testing.T) {
	t.Parallel()

	srv := server.NewServer("apihandler-routes-test", "0")
	registerRoutesForTest(t, srv, false)

	for _, path := range []string{
		"/health",
		"/api/prompt-bar",
		"/api/runs",
		"/api/runs/run-1",
		"/api/model-policy/resolve",
		"/api/costs",
		"/api/plugins/state",
		"/api/podcast/subscriptions/refresh",
		"/api/podcast/subscriptions",
		"/api/podcast/search",
		"/api/content/items",
		"/api/content/import-url",
		"/api/ws",
		"/api/desktop/state",
		"/api/media/progress",
		"/api/media/recents",
		"/api/preferences/theme",
		"/api/computers/computer-1",
		"/api/runtime/observability",
		"/api/trajectories",
		"/api/trajectories/trajectory-1",
		"/api/run-acceptances",
		"/api/run-acceptances/synthesize",
		"/api/run-acceptances/acceptance-1",
		"/api/evals/texture-prompt",
		"/internal/runtime/runs/run-1/events",
		"/internal/texture/documents/document-1",
		"/internal/texture/revisions/revision-1",
		"/api/texture/documents",
		"/api/texture/documents/document-1",
		"/api/precommit/claims",
		"/api/precommit/calibration",
		"/api/subcalls",
		"/api/system1/judgments",
		"/api/autoradio/turns",
		"/api/skills",
		"/api/skills/import",
		"/api/autoradio/programme",
		"/api/autoradio/sheet",
		"/api/autoradio/sheet/ops",
		"/api/autoradio/sheet/stream",
		"/api/autoradio/thin/programme",
		"/api/autoradio/thin/queue",
		"/api/autoradio/thin/speech/entry-1",
		"/api/autoradio/learning",
		"/api/autoradio/steer",
		"/api/autoradio/feedback",
		"/api/trust",
		"/api/worldmachine/replay",
		"/api/worldmachine/ci-schedule",
	} {
		path := path
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			if !registeredRouteResponds(srv, path) {
				t.Fatalf("canonical route %q returned the server's unregistered 404", path)
			}
		})
	}

	for _, path := range []string{
		// The story ask, deleted 2026-11-16 (owner: one way to open a Texture:
		// the prompt bar).
		"/api/autopaper/ask",
		"/api/agent/spawn",
		"/api/agent/status",
		"/api/events",
		"/api/agent/loops",
		"/api/agent/cancel",
		"/api/universal-wire/stories",
		"/internal/runtime/objectgraph/web-captures",
		"/internal/self-development/restart-handoff",
		"/internal/runtime/channel-casts",
		"/internal/runtime/runs/run-1",
		"/internal/runtime/runs/run-1/cancel",
		// Web Lens is a launcher: the guest runs no browser for the owner
		// (docs/problems/obscura-untrusted-javascript-as-guest-root-2026-10-21.md).
		"/api/browser/capabilities",
		"/api/browser/sessions",
		"/api/browser/sessions/session-1",
		"/api/browser/sessions/session-1/navigate",
		"/api/browser/sessions/session-1/control",
		"/api/browser/sessions/session-1/close",
	} {
		if registeredRouteResponds(srv, path) {
			t.Fatalf("non-canonical route %q is registered", path)
		}
	}
}

func TestRegisterRoutesGatesTestAPIs(t *testing.T) {
	t.Parallel()

	// SR (2026-10-05): /api/prompts GET is a deployed introspection surface —
	// it registers regardless of the test-API flag. Writes stay gated.
	for _, path := range []string{
		"/api/prompts",
		"/api/prompts/research",
	} {
		disabled := server.NewServer("apihandler-routes-test-disabled", "0")
		registerRoutesForTest(t, disabled, false)
		if !registeredRouteRespondsGET(t, disabled, path) {
			t.Fatalf("GET prompt route %q not registered while test APIs disabled", path)
		}

		enabled := server.NewServer("apihandler-routes-test-enabled", "0")
		registerRoutesForTest(t, enabled, true)
		if !registeredRouteResponds(enabled, path) {
			t.Fatalf("test route %q not registered while enabled", path)
		}
	}

	// Writes to /api/prompts/{role} (PUT/DELETE) remain test-gated.
	disabled := server.NewServer("apihandler-routes-test-write-disabled", "0")
	registerRoutesForTest(t, disabled, false)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/prompts/research", strings.NewReader("{}"))
	disabled.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT /api/prompts/* while test APIs disabled = %d, want 404", rec.Code)
	}
}

// K17 S2: the thin-client Autoradio routes are signed-in only. A stranger's
// request is a 401 whether or not the entry exists, and nothing is written.
func TestThinAutoradioRoutesRequireSignIn(t *testing.T) {
	t.Parallel()
	srv := server.NewServer("apihandler-thin-autoradio-test", "0")
	registerRoutesForTest(t, srv, false)
	for _, path := range []string{
		"/api/autoradio/thin/programme",
		"/api/autoradio/thin/queue",
		"/api/autoradio/thin/speech/entry-1",
		"/api/autoradio/thin/speech/anything-else",
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s unauthenticated = %d, want 401 (%s)", path, rec.Code, rec.Body.String())
		}
	}
	// Signed in (host-sourced identity) and with nothing placed: an empty programme,
	// and speech for an entry that does not exist is a 404, never audio.
	req := httptest.NewRequest(http.MethodGet, "/api/autoradio/thin/programme", nil)
	req.Header.Set("X-Authenticated-User", "owner-1")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"queue":[]`) {
		t.Fatalf("signed-in programme = %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/autoradio/thin/speech/entry-1", nil)
	req.Header.Set("X-Authenticated-User", "owner-1")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("signed-in speech for nothing = %d, want 404", rec.Code)
	}
}

// K18 G3: the four chat routes are the owner's own acts. A stranger's request
// is a 401 on each, and a room is never carried: the turn route answers it 400
// with the homeserver's name and nothing else.
func TestChatRoutesAreRegisteredAndRequireSignIn(t *testing.T) {
	t.Parallel()
	srv := server.NewServer("apihandler-chat-routes-test", "0")
	registerRoutesForTest(t, srv, false)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/chat/targets"},
		{http.MethodPost, "/api/chat/turns"},
		{http.MethodGet, "/api/chat/threads"},
		{http.MethodGet, "/api/chat/threads/thread-1"},
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, strings.NewReader(`{}`)))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s unauthenticated = %d, want 401 (%s)", c.method, c.path, rec.Code, rec.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/chat/turns", strings.NewReader(`{"turn_id":"t1","thread_id":"th1","target":{"kind":"room","room_id":"!r:matrix-a"},"words":"hi"}`))
	req.Header.Set("X-Authenticated-User", "owner-1")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "rooms are sent to the Matrix homeserver, not the computer") {
		t.Errorf("a room target = %d %s, want 400 naming the homeserver", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/chat/targets", nil)
	req.Header.Set("X-Authenticated-User", "owner-1")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"desks"`) {
		t.Errorf("signed-in targets = %d %s", rec.Code, rec.Body.String())
	}
}

func registerRoutesForTest(t *testing.T, srv *server.Server, enableTestAPIs bool) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "routes.db"))
	if err != nil {
		t.Fatalf("open route test store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	core := agentcore.New(provideriface.Config{ComputerID: "routes-test", EnableTestAPIs: enableTestAPIs}, s, events.NewEventBus(), provider.NewStubProvider(0))
	RegisterRoutes(
		srv,
		agentcore.NewAPIHandler(core),
		textureowner.NewHandler(core),
		NewHandler(nil),
		desktopstate.NewHandler(nil, events.NewEventBus()),
		content.NewService(nil, events.NewEventBus()),
		mediastate.NewHandler(nil, events.NewEventBus()),
		enableTestAPIs,
	)
}

func registeredRouteResponds(srv *server.Server, path string) (registered bool) {
	defer func() {
		if recover() != nil {
			registered = true
		}
	}()

	req := httptest.NewRequest(http.MethodPost, path, nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	return w.Code != http.StatusNotFound
}

// registeredRouteRespondsGET probes registration with a GET request — needed
// for the read-only /api/prompts surface, whose POST would 404 even when the
// GET handler is registered.
func registeredRouteRespondsGET(t *testing.T, srv *server.Server, path string) (registered bool) {
	t.Helper()
	defer func() {
		if recover() != nil {
			registered = true
		}
	}()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	return w.Code != http.StatusNotFound
}

// MA3.10: a route test per app. Every row of the route-to-kind table is a
// registered route, a foreign call to it is counted (advisory for built-in
// kinds) and served, and the owning app's call is not counted.
func TestRouteTableAppsAreRegisteredAndGated(t *testing.T) {
	srv := server.NewServer("apihandler-routekinds-test", "0")
	registerRoutesForTest(t, srv, false)

	type app struct{ owner, pattern, path string }
	var apps []app
	for _, row := range routekinds.Table {
		if row.PackageSegment {
			continue // registered by the autoputer with the package objects
		}
		for _, p := range row.Patterns {
			path := p
			if strings.HasSuffix(p, "/") {
				path = p + "probe"
			}
			apps = append(apps, app{row.Owner, p, path})
		}
	}
	for _, a := range apps {
		routekinds.ResetCounts()
		for _, who := range []string{a.owner, "stranger", ""} {
			req := httptest.NewRequest(http.MethodGet, a.path, nil)
			if who != "" {
				req.Header.Set(routekinds.AppHeader, who)
			}
			rec := httptest.NewRecorder()
			func() {
				defer func() { _ = recover() }()
				srv.ServeHTTP(rec, req)
			}()
			if rec.Code == http.StatusForbidden && who != a.owner {
				t.Errorf("%s (%s): built-in route refused %q in the advisory phase", a.pattern, a.owner, who)
			}
		}
		got := routekinds.Counts()
		if got[a.pattern+"|stranger|wrong_app"] != 1 || got[a.pattern+"|undeclared|undeclared_app"] != 1 || len(got) != 2 {
			t.Errorf("%s (%s): counts = %v, want exactly one wrong_app and one undeclared_app", a.pattern, a.owner, got)
		}
	}
}

// The Texture lifecycle projections answer under /api/texture/lifecycle/ and
// share the owner root's authentication.
func TestTextureLifecycleProjectionRoutes(t *testing.T) {
	srv := server.NewServer("apihandler-texture-lifecycle-test", "0")
	registerRoutesForTest(t, srv, false)
	for _, path := range []string{
		"/api/texture/lifecycle/t1",
		"/api/texture/lifecycle/t1?view=summary",
		"/api/texture/lifecycle/t1/events",
		"/api/texture/lifecycle/t1/capsule-evidence/a1?attempt=1",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set(routekinds.AppHeader, "texture")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s unauthenticated = %d, want 401 from the lifecycle handler (not 404)", path, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/texture/lifecycle/", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("empty trajectory = %d, want 404", rec.Code)
	}
}

// The Texture UI reads lifecycle and engineering evidence only through the
// Texture projection endpoints, and names itself on those calls.
func TestTextureUIUsesProjectionEndpoints(t *testing.T) {
	for _, f := range []string{"texture.js", "lifecycle.js", "App.svelte", "texture-embeds.ts"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "packages", "texture", f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "/api/trajectories") {
			t.Errorf("%s still calls the owner root /api/trajectories; use /api/texture/lifecycle/ (MA3.10)", f)
		}
	}
	for _, f := range []string{"texture.js", "lifecycle.js"} {
		raw, _ := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "packages", "texture", f))
		if !strings.Contains(string(raw), "app-identity") {
			t.Errorf("%s does not name its app on its calls", f)
		}
	}
}
