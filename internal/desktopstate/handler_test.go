package desktopstate

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/store"
)

func testDesktopStateSetup(t *testing.T) (*store.Store, *events.EventBus, *Handler) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "desktop-state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	bus := events.NewEventBus()
	return s, bus, NewHandler(s, bus)
}

func desktopRequest(h http.HandlerFunc, method, path, body, ownerID string, headers map[string]string) *httptest.ResponseRecorder {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	if ownerID != "" {
		req.Header.Set("X-Authenticated-User", ownerID)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func drainBus(ch chan events.RuntimeEvent) []events.RuntimeEvent {
	var out []events.RuntimeEvent
	for {
		select {
		case ev := <-ch:
			out = append(out, ev)
		default:
			return out
		}
	}
}

type desktopGetBody struct {
	OwnerID  string `json:"owner_id"`
	Revision string `json:"revision"`
	Windows  []struct {
		WindowID string `json:"window_id"`
	} `json:"windows"`
}

type desktopSaveBody struct {
	OK       bool   `json:"ok"`
	Revision string `json:"revision"`
}

func desktopGET(t *testing.T, h *Handler, ownerID string) desktopGetBody {
	t.Helper()
	rec := desktopRequest(h.HandleDesktopState, http.MethodGet, "/api/desktop/state", "", ownerID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body desktopGetBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestDesktopHandlerGETAndConditionalPUTToken(t *testing.T) {
	_, bus, h := testDesktopStateSetup(t)
	ch := bus.SubscribeWithBuffer(32)
	defer bus.Unsubscribe(ch)

	if rec := desktopRequest(h.HandleDesktopState, http.MethodGet, "/api/desktop/state", "", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET = %d, want 401", rec.Code)
	}
	initial := desktopGET(t, h, "owner-1")
	if !strings.HasPrefix(initial.Revision, "sha256:") || len(initial.Revision) != 71 || initial.OwnerID != "owner-1" {
		t.Fatalf("initial GET = %+v, want owner-1 and sha256 token", initial)
	}
	emptyToken := initial.Revision

	// Missing expected_revision => 428, no state write, no product event.
	missing := `{"windows":[{"window_id":"win-early","app_id":"texture","title":"Early","geometry":{"x":10,"y":10,"width":400,"height":300},"mode":"normal","z_index":1}],"active_window_id":"win-early","driver":true}`
	rec := desktopRequest(h.HandleDesktopState, http.MethodPut, "/api/desktop/state", missing, "owner-1", nil)
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("missing expected_revision = %d %s, want 428", rec.Code, rec.Body.String())
	}
	if len(drainBus(ch)) != 0 {
		t.Fatal("missing expected_revision emitted a product event")
	}
	if after := desktopGET(t, h, "owner-1"); after.Revision != emptyToken || len(after.Windows) != 0 {
		t.Fatalf("state after 428 = %+v, want unchanged empty token", after)
	}

	// Malformed/empty expected_revision => 400.
	for _, body := range []string{
		`{"windows":[],"expected_revision":""}`,
		`{"windows":[],"expected_revision":"   "}`,
		`{"windows":[],"expected_revision":"not-a-token"}`,
		`{"windows":[],"expected_revision":-1}`,
		`{"windows":[],"expected_revision":7}`,
		`{"windows":[],"expected_revision":1.5}`,
		`{not-json`,
	} {
		if rec := desktopRequest(h.HandleDesktopState, http.MethodPut, "/api/desktop/state", body, "owner-1", nil); rec.Code != http.StatusBadRequest {
			t.Fatalf("malformed body %q = %d, want 400", body, rec.Code)
		}
	}

	// Expected empty-state token => accepted canonical write with a new token; driver product events emitted only after success.
	okBody := `{"windows":[{"window_id":"win-1","app_id":"texture","title":"One","geometry":{"x":10,"y":10,"width":400,"height":300},"mode":"normal","z_index":1}],"active_window_id":"win-1","driver":true,"expected_revision":"` + emptyToken + `"}`
	rec = desktopRequest(h.HandleDesktopState, http.MethodPut, "/api/desktop/state", okBody, "owner-1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT expected empty token = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var saveBody desktopSaveBody
	if err := json.Unmarshal(rec.Body.Bytes(), &saveBody); err != nil {
		t.Fatal(err)
	}
	if !saveBody.OK || !strings.HasPrefix(saveBody.Revision, "sha256:") || saveBody.Revision == emptyToken {
		t.Fatalf("PUT response = %+v, want changed sha256 token", saveBody)
	}
	token1 := saveBody.Revision
	if got := len(drainBus(ch)); got != 3 {
		t.Fatalf("successful driver save emitted %d product events, want 3", got)
	}
	if after := desktopGET(t, h, "owner-1"); after.Revision != token1 || len(after.Windows) != 1 || after.Windows[0].WindowID != "win-1" {
		t.Fatalf("GET after save = %+v, want token %s win-1", after, token1)
	}

	// No-op visible content still changes the token/timestamp; second writer with old token conflicts with no side effect.
	rec = desktopRequest(h.HandleDesktopState, http.MethodPut, "/api/desktop/state", okBody, "owner-1", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale PUT with old empty token = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if len(drainBus(ch)) != 0 {
		t.Fatal("conflicting PUT emitted a product event")
	}
	noopBody := `{"windows":[{"window_id":"win-1","app_id":"texture","title":"One","geometry":{"x":10,"y":10,"width":400,"height":300},"mode":"normal","z_index":1}],"active_window_id":"win-1","driver":true,"expected_revision":"` + token1 + `"}`
	rec = desktopRequest(h.HandleDesktopState, http.MethodPut, "/api/desktop/state", noopBody, "owner-1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("no-op visible content PUT = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saveBody); err != nil || saveBody.Revision == token1 {
		t.Fatalf("no-op PUT response = %+v err=%v, want changed token", saveBody, err)
	}
	token2 := saveBody.Revision
	drainBus(ch)
	staleBody := `{"windows":[{"window_id":"win-stale","app_id":"texture","title":"Stale","geometry":{"x":20,"y":20,"width":420,"height":320},"mode":"normal","z_index":1}],"active_window_id":"win-stale","driver":true,"expected_revision":"` + token1 + `"}`
	rec = desktopRequest(h.HandleDesktopState, http.MethodPut, "/api/desktop/state", staleBody, "owner-1", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale PUT = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if len(drainBus(ch)) != 0 {
		t.Fatal("conflicting PUT emitted a product event")
	}
	if after := desktopGET(t, h, "owner-1"); after.Revision != token2 || len(after.Windows) != 1 || after.Windows[0].WindowID != "win-1" {
		t.Fatalf("state after 409 = %+v, want token %s with win-1 only", after, token2)
	}

	// Legacy request without X-Choir-Session is a driver request and still requires expected_revision.
	legacyMissing := `{"windows":[{"window_id":"win-legacy","app_id":"texture","title":"Legacy","geometry":{"x":30,"y":30,"width":440,"height":340},"mode":"normal","z_index":1}],"active_window_id":"win-legacy"}`
	rec = desktopRequest(h.HandleDesktopState, http.MethodPut, "/api/desktop/state", legacyMissing, "owner-1", nil)
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("legacy missing expected_revision = %d, want 428", rec.Code)
	}
	legacyOK := `{"windows":[{"window_id":"win-legacy","app_id":"texture","title":"Legacy","geometry":{"x":30,"y":30,"width":440,"height":340},"mode":"normal","z_index":1}],"active_window_id":"win-legacy","expected_revision":"` + token2 + `"}`
	rec = desktopRequest(h.HandleDesktopState, http.MethodPut, "/api/desktop/state", legacyOK, "owner-1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy PUT expected token = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saveBody); err != nil || saveBody.Revision == token2 {
		t.Fatalf("legacy PUT response = %+v err=%v, want changed token", saveBody, err)
	}
	token3 := saveBody.Revision
	drainBus(ch)

	// Passive session: verifies token, returns current token with no state change/bump, no product events.
	passiveBody := `{"windows":[{"window_id":"win-passive","app_id":"texture","title":"Passive","geometry":{"x":40,"y":40,"width":460,"height":360},"mode":"normal","z_index":1}],"active_window_id":"win-passive","driver":false,"expected_revision":"` + token3 + `"}`
	rec = desktopRequest(h.HandleDesktopState, http.MethodPut, "/api/desktop/state", passiveBody, "owner-1", map[string]string{"X-Choir-Session": "passive-tab"})
	if rec.Code != http.StatusOK {
		t.Fatalf("passive PUT = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saveBody); err != nil || saveBody.Revision != token3 {
		t.Fatalf("passive PUT response = %+v err=%v, want unchanged token %s", saveBody, err, token3)
	}
	if len(drainBus(ch)) != 0 {
		t.Fatal("passive PUT emitted product events")
	}
	if after := desktopGET(t, h, "owner-1"); after.Revision != token3 || len(after.Windows) != 1 || after.Windows[0].WindowID != "win-legacy" {
		t.Fatalf("state after passive = %+v, want token %s with win-legacy only", after, token3)
	}
	passiveStale := `{"windows":[],"active_window_id":"","driver":false,"expected_revision":"` + token1 + `"}`
	rec = desktopRequest(h.HandleDesktopState, http.MethodPut, "/api/desktop/state", passiveStale, "owner-1", map[string]string{"X-Choir-Session": "passive-stale"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale passive PUT = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if len(drainBus(ch)) != 0 {
		t.Fatal("stale passive PUT emitted product events")
	}
}
