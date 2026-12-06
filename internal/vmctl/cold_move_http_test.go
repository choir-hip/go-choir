package vmctl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The operator route: internal callers only, never a relayed request, only a
// home's vmctl; and the gate's reading of a moving row (the source refused,
// the target admitted).

func moveHandler(t *testing.T, w *moveWorld) *Handler {
	t.Helper()
	h := NewHandler(NewOwnershipRegistry("http://127.0.0.1:8085"))
	h.SetPlacements(w.store, placement.DefaultHomeSiteID)
	h.SetMover(w.mover)
	return h
}

const opToken = "operator-token-0123456789abcdef0123456789abcdef"

// serve runs one request through the credential middleware and the route, as
// the vmctl server does.
func serve(h *Handler, method, path, body, remote string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/vmctl/computers/{computerID}/move", h.HandleMove)
	mux.HandleFunc("/internal/vmctl/computers/{computerID}/move/{act}", h.HandleMoveAct)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = remote
	if mutate != nil {
		mutate(req)
	}
	rec := httptest.NewRecorder()
	hostauth.Middleware(mux).ServeHTTP(rec, req)
	return rec
}

func TestMoveRouteIsOperatorOnly(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := moveHandler(t, w)
	path := "/internal/vmctl/computers/" + testComputer + "/move"
	const body = `{"target_site":"node-a","expected_epoch":1}`
	token := func(r *http.Request) { r.Header.Set(hostauth.Header, opToken) }
	if rec := serve(h, "POST", path, body, "127.0.0.1:5000", nil); rec.Code != http.StatusForbidden {
		t.Errorf("loopback with no credential = %d, want 403", rec.Code)
	}
	if rec := serve(h, "POST", path, body, "10.200.0.2:4000", token); rec.Code != http.StatusForbidden {
		t.Errorf("a guest address with the credential = %d, want 403", rec.Code)
	}
	if rec := serve(h, "POST", path, body, "127.0.0.1:5000", func(r *http.Request) {
		token(r)
		r.Header.Set("X-Choir-Relayed-Site", "node-a")
	}); rec.Code != http.StatusForbidden {
		t.Errorf("a relayed request = %d, want 403", rec.Code)
	}
	if w.row().State != placement.StatePlaced || w.row().Epoch != 1 {
		t.Fatal("a refused request changed the row")
	}
	rec := serve(h, "POST", path+"?wait=1", body, "127.0.0.1:5000", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator move = %d %s", rec.Code, rec.Body)
	}
	var rc MoveReceipt
	if err := json.Unmarshal(rec.Body.Bytes(), &rc); err != nil || rc.Outcome != "moved" {
		t.Fatalf("receipt = %s", rec.Body)
	}
	rec = serve(h, "GET", path, "", "127.0.0.1:5000", token)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"outcome":"moved"`) {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	// A move requested while one is recorded in flight is a 409.
	w.mover.mu.Lock()
	w.mover.inflight = map[string]bool{testComputer: true}
	w.mover.mu.Unlock()
	if rec := serve(h, "POST", path, `{"target_site":"node-b","expected_epoch":1}`, "127.0.0.1:5000", token); rec.Code != http.StatusConflict {
		t.Fatalf("a move while one runs = %d, want 409", rec.Code)
	}
}

func TestMoveRouteRefusesAVmctlThatIsNotHome(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	h := NewHandler(NewOwnershipRegistry("http://127.0.0.1:8085"))
	h.SetPlacements(w.store, "node-a") // this host's site row lacks the home role
	h.SetMover(w.mover)
	rec := serve(h, "POST", "/internal/vmctl/computers/"+testComputer+"/move", `{"target_site":"node-a","expected_epoch":1}`, "127.0.0.1:5000",
		func(r *http.Request) { r.Header.Set(hostauth.Header, opToken) })
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a non-home vmctl moved a computer: %d %s", rec.Code, rec.Body)
	}
	if w.row().Epoch != 1 {
		t.Fatal("the row changed")
	}
}

func TestTheGateReadsAMovingRowAsTheSourceRefusedAndTheTargetAdmitted(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	if _, err := w.store.Move(ctx, testComputer, 1, placement.DefaultHomeSiteID, placement.StateMoving, "node-a", "move:x"); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStorePlacementGate(w.store, placement.DefaultHomeSiteID).Admit(ctx, testComputer); err == nil {
		t.Fatal("the source's gate admits a start while the row says moving")
	}
	p, err := NewStorePlacementGate(w.store, "node-a").Admit(ctx, testComputer)
	if err != nil || p.Epoch != 2 {
		t.Fatalf("the target's gate = %+v %v", p, err)
	}
}
