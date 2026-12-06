package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station P2, the epoch fence in the gateway. The failure list, written before
// the code:
//
//  1. a bearer issued under a placement epoch below the computer's placement
//     is refused on every route that authenticates a computer, typed (403,
//     error "stale placement epoch", kind stale_placement_epoch), and no model
//     is called; the current epoch is served;
//  2. an identity stored before epochs has no epoch: it is epoch 1, works
//     while the placement is at 1, is fenced when it moves, and a load writes
//     the 1 forward;
//  3. only a new bearer raises an identity's epoch: issuing stamps the
//     placement's epoch, the host's ensure of a known identity never does, so
//     a copy holding the old bearer stays fenced after the new realization
//     takes a new one;
//  4. a computer with no placement row, and an identity that names no product
//     computer, are not fenced; a removed computer admits no bearer and is
//     issued none;
//  5. a control database that does not answer: the last placement read stands
//     for a bounded time, then the call is a retriable 503, never a 401 and
//     never silently allowed;
//  6. the identity store a previous release wrote loads, and the one this
//     release writes is read by a previous release that does not know the
//     field;
//  7. a gateway restart (the identity store reloaded) keeps every epoch.

func TestMain(m *testing.M) { os.Exit(dbxtest.Main(m)) }

// Review round 1: the gateway holds each computer's epoch in memory (loaded at
// start, read at an issue, pushed by the mover) and reads no database per model
// call; a bearer is issued only for the epoch and site the controller admitted;
// no route issues a bearer for no computer; no row is a refusal.

type fakePlacements struct {
	mu    sync.Mutex
	rows  map[string]placement.Placement
	down  bool
	reads int
}

func (f *fakePlacements) List(context.Context) ([]placement.Placement, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.down {
		return nil, errors.New("connection refused")
	}
	var out []placement.Placement
	for _, p := range f.rows {
		out = append(out, p)
	}
	return out, nil
}

func (f *fakePlacements) Get(_ context.Context, id string) (placement.Placement, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.down {
		return placement.Placement{}, errors.New("connection refused")
	}
	p, ok := f.rows[id]
	if !ok {
		return placement.Placement{}, placement.ErrNotFound
	}
	return p, nil
}

func (f *fakePlacements) set(id string, epoch int64, site, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rows == nil {
		f.rows = map[string]placement.Placement{}
	}
	f.rows[id] = placement.Placement{ComputerID: id, SiteID: site, Epoch: epoch, State: state}
}

func (f *fakePlacements) readCount() int { f.mu.Lock(); defer f.mu.Unlock(); return f.reads }

var _ PlacementSource = (*placement.Store)(nil)

const fenceProduct = "computer-fence-a"

func fencedHandler(t *testing.T, epoch int64) (*Handler, *IdentityRegistry, *fakePlacements) {
	t.Helper()
	h, reg, _ := setupHandler(t)
	h.SetBearerBinding(BindingOff)
	places := &fakePlacements{}
	places.set(fenceProduct, epoch, placement.DefaultHomeSiteID, placement.StatePlaced)
	if err := h.SetPlacementFence(places); err != nil {
		t.Fatal(err)
	}
	return h, reg, places
}

// issue is what vmctl does: the credential route with the admission headers.
func issueVia(t *testing.T, h *Handler, vmID, product string, adm placement.Admission) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"computer_id": vmID, "product_computer_id": product})
	req := httptest.NewRequest(http.MethodPost, "/provider/v1/credentials/issue", bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set(internalCallerHeader, "true")
	adm.Mark(req)
	w := httptest.NewRecorder()
	h.HandleIssueCredential(w, req)
	return w
}

func rawTokenOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		RawToken       string `json:"raw_token"`
		RawTokenCompat string `json:"RawToken"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("issue body %q: %v", w.Body.String(), err)
	}
	if out.RawToken == "" {
		out.RawToken = out.RawTokenCompat
	}
	if w.Code != http.StatusCreated || out.RawToken == "" {
		t.Fatalf("issue: %d %s", w.Code, w.Body.String())
	}
	return out.RawToken
}

func admitted(epoch int64, site string) placement.Admission {
	return placement.Admission{Present: true, Epoch: epoch, Site: site}
}

// push is the mover's call.
func push(t *testing.T, h *Handler, computerID string, epoch int64, state string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"computer_id": computerID, "epoch": epoch, "state": state})
	req := httptest.NewRequest(http.MethodPost, "/provider/v1/placement/fence", bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set(internalCallerHeader, "true")
	w := httptest.NewRecorder()
	h.HandlePlacementFence(w, req)
	return w
}

func requireStaleGateway(t *testing.T, name string, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusForbidden {
		t.Fatalf("%s: status = %d %s, want 403", name, w.Code, w.Body.String())
	}
	// The gateway's envelope carries the code and the re-issue reason; the
	// OpenAI-compatible envelope carries the message and the code as its type.
	if !strings.Contains(w.Body.String(), "stale placement epoch") || !strings.Contains(w.Body.String(), placement.RefusalCode) {
		t.Fatalf("%s: body %q is not the typed refusal", name, w.Body.String())
	}
	var body ErrorResponse
	if json.Unmarshal(w.Body.Bytes(), &body) == nil && body.Kind != "" && body.Reason != placement.ReasonCredentialBehind {
		t.Fatalf("%s: reason %q, want %q", name, body.Reason, placement.ReasonCredentialBehind)
	}
	if strings.Contains(w.Body.String(), fenceProduct) {
		t.Fatalf("%s: the refusal names the computer: %s", name, w.Body.String())
	}
}

type fenceRoute struct {
	name    string
	method  string
	path    string
	handler http.HandlerFunc
}

func fenceRoutes(h *Handler) []fenceRoute {
	return []fenceRoute{
		{"inference", http.MethodPost, "/provider/v1/inference", h.HandleInference},
		{"openai chat", http.MethodPost, "/provider/openai/v1/chat/completions", h.HandleOpenAIChatCompletions},
		{"openai models", http.MethodGet, "/provider/openai/v1/models", h.HandleOpenAIModels},
		{"models", http.MethodGet, "/provider/v1/models", h.HandleModels},
		{"search", http.MethodPost, "/provider/v1/search", h.HandleSearch},
		{"source api", http.MethodPost, "/provider/v1/source-api", h.HandleSourceAPI},
		{"host fetch", http.MethodPost, "/provider/v1/fetch", h.HandleHostFetch},
	}
}

func callRoute(rt fenceRoute, raw string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(inferenceBody()))
	req.Header.Set("Authorization", "Bearer "+raw)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "10.200.0.2:45678"
	w := httptest.NewRecorder()
	rt.handler(w, req)
	return w
}

func TestFenceRefusesAStaleBearerOnEveryRouteAfterThePush(t *testing.T) {
	h, _, places := fencedHandler(t, 1)
	stale := rawTokenOf(t, issueVia(t, h, "vm-old", fenceProduct, admitted(1, placement.DefaultHomeSiteID)))
	// The placer bumps the row and the mover pushes it, and waits for the ack.
	places.set(fenceProduct, 2, "node-a", placement.StatePlaced)
	if w := push(t, h, fenceProduct, 2, placement.StatePlaced); w.Code != http.StatusOK {
		t.Fatalf("push: %d %s", w.Code, w.Body.String())
	}
	for _, rt := range fenceRoutes(h) {
		t.Run(rt.name, func(t *testing.T) { requireStaleGateway(t, rt.name, callRoute(rt, stale)) })
	}
	if h.placementFenceHealth().Refused == 0 {
		t.Fatal("refusals are not counted on /health")
	}
}

// After an acknowledged push the old copy is refused with no database read,
// and a database outage does not touch a healthy computer's model calls.
func TestFenceReadsNoDatabasePerCallAndAnOutageDoesNotTouchHealthyComputers(t *testing.T) {
	h, _, places := fencedHandler(t, 1)
	raw := rawTokenOf(t, issueVia(t, h, "vm-a", fenceProduct, admitted(1, placement.DefaultHomeSiteID)))
	other := rawTokenOf(t, issueVia(t, h, "vm-b", fenceProduct, admitted(1, placement.DefaultHomeSiteID)))
	places.mu.Lock()
	places.down = true
	places.mu.Unlock()
	reads := places.readCount()
	for i := 0; i < 5; i++ {
		if code := inferFrom(h, raw, peerA); code != http.StatusOK {
			t.Fatalf("model call %d during an outage: %d", i, code)
		}
	}
	// The push still fences the old copy while the database is down.
	push(t, h, fenceProduct, 2, placement.StatePlaced)
	requireStaleGateway(t, "old copy during an outage", callRoute(fenceRoutes(h)[0], other))
	if places.readCount() != reads {
		t.Fatalf("the gateway read the database %d times for model calls", places.readCount()-reads)
	}
}

func TestFenceColdStartAnswersTheTyped503UntilTheFirstLoad(t *testing.T) {
	h, reg, _ := setupHandler(t)
	h.SetBearerBinding(BindingOff)
	places := &fakePlacements{down: true}
	places.set(fenceProduct, 1, placement.DefaultHomeSiteID, placement.StatePlaced)
	h.EnablePlacementFence()
	h.SetPlacementSource(places)
	if err := h.LoadPlacements(context.Background()); !errors.Is(err, placement.ErrUnavailable) {
		t.Fatalf("load with the database down: %v", err)
	}
	cred, _ := reg.IssueCredentialForPlacement("vm-a", fenceProduct, 1)
	w := callRoute(fenceRoutes(h)[0], cred.RawToken)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("not loaded: %d retry-after=%q %s, want the retriable 503", w.Code, w.Header().Get("Retry-After"), w.Body.String())
	}
	var body ErrorResponse
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Kind != placement.RefusalCodeUnavailable {
		t.Fatalf("503 body = %+v", body)
	}
	if hl := h.placementFenceHealth(); !hl.Active || hl.Loaded {
		t.Fatalf("health = %+v, want active and not loaded", hl)
	}
	places.mu.Lock()
	places.down = false
	places.mu.Unlock()
	if err := h.LoadPlacements(context.Background()); err != nil {
		t.Fatal(err)
	}
	if code := inferFrom(h, cred.RawToken, peerA); code != http.StatusOK {
		t.Fatalf("after the load: %d", code)
	}
	if hl := h.placementFenceHealth(); !hl.Loaded || hl.LoadedAt == nil || hl.EpochsKnown != 1 {
		t.Fatalf("health = %+v", hl)
	}
}

// The periodic reload is the net under a missed push: it only raises epochs.
func TestFenceReloadCatchesAMissedPushAndNeverLowersAnEpoch(t *testing.T) {
	h, _, places := fencedHandler(t, 1)
	raw := rawTokenOf(t, issueVia(t, h, "vm-a", fenceProduct, admitted(1, placement.DefaultHomeSiteID)))
	places.set(fenceProduct, 2, "node-a", placement.StatePlaced) // moved; the push was lost
	if code := inferFrom(h, raw, peerA); code != http.StatusOK {
		t.Fatalf("before any push or reload the gateway holds epoch 1: %d", code)
	}
	if err := h.LoadPlacements(context.Background()); err != nil {
		t.Fatal(err)
	}
	if code := inferFrom(h, raw, peerA); code != http.StatusForbidden {
		t.Fatalf("after the reload: %d, want 403", code)
	}
	places.set(fenceProduct, 1, placement.DefaultHomeSiteID, placement.StatePlaced) // a stale read
	_ = h.LoadPlacements(context.Background())
	if w := push(t, h, fenceProduct, 1, placement.StatePlaced); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"epoch":2`) {
		t.Fatalf("a lower push must acknowledge the epoch the gateway holds: %d %s", w.Code, w.Body.String())
	}
	if code := inferFrom(h, raw, peerA); code != http.StatusForbidden {
		t.Fatal("an epoch was lowered")
	}
}

func TestFencePushIsHostOnlyAndValidated(t *testing.T) {
	h, _, _ := fencedHandler(t, 1)
	body := `{"computer_id":"` + fenceProduct + `","epoch":2}`
	req := httptest.NewRequest(http.MethodPost, "/provider/v1/placement/fence", strings.NewReader(body))
	req.RemoteAddr = "10.200.0.2:4000" // a guest
	w := httptest.NewRecorder()
	h.HandlePlacementFence(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("a push from a guest: %d", w.Code)
	}
	for _, bad := range []string{`{"computer_id":"","epoch":2}`, `{"computer_id":"` + fenceProduct + `","epoch":0}`, `{"computer_id":"a b","epoch":2}`, `not json`} {
		req := httptest.NewRequest(http.MethodPost, "/provider/v1/placement/fence", strings.NewReader(bad))
		req.RemoteAddr = "127.0.0.1:1"
		req.Header.Set(internalCallerHeader, "true")
		w := httptest.NewRecorder()
		h.HandlePlacementFence(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("push %q: %d, want 400", bad, w.Code)
		}
	}
	// Without a fence the push is not acknowledged.
	plain, _, _ := setupHandler(t)
	if w := push(t, plain, fenceProduct, 2, ""); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("a push to a gateway with no fence: %d, want 503", w.Code)
	}
	if hl := h.placementFenceHealth(); hl.LastPush != nil {
		t.Fatalf("a refused push was recorded: %+v", hl)
	}
	push(t, h, fenceProduct, 2, placement.StatePlaced)
	if hl := h.placementFenceHealth(); hl.LastPush == nil || hl.Pushes != 1 {
		t.Fatalf("health = %+v, want the push recorded", hl)
	}
}

// The issue route: the bearer is bound to the epoch the controller admitted.
func TestFenceIssueChecksTheAdmissionAgainstThePlacement(t *testing.T) {
	h, _, places := fencedHandler(t, 1)
	// Home's own site at epoch 1.
	raw := rawTokenOf(t, issueVia(t, h, "vm-a", fenceProduct, admitted(1, placement.DefaultHomeSiteID)))
	if _, _, epoch, err := h.registry.ValidateCredentialPlacement(raw); err != nil || epoch != 1 {
		t.Fatalf("stamped epoch = %d, %v", epoch, err)
	}
	// The computer moves to node-a at epoch 2.
	places.set(fenceProduct, 2, "node-a", placement.StatePlaced)
	push(t, h, fenceProduct, 2, placement.StatePlaced)
	issued := h.registry.ActiveCount()
	for name, tc := range map[string]struct {
		adm  placement.Admission
		code string
	}{
		"the old host, epoch 1 on node-b":   {admitted(1, placement.DefaultHomeSiteID), placement.RefusalCode},
		"the new epoch claimed from node-b": {admitted(2, placement.DefaultHomeSiteID), placement.RefusalCodeSite},
		"the new site at the old epoch":     {admitted(1, "node-a"), placement.RefusalCode},
		"an epoch that has not happened":    {admitted(3, "node-a"), placement.RefusalCode},
		"no admission after a move":         {placement.Admission{}, placement.RefusalCode},
	} {
		w := issueVia(t, h, "vm-old", fenceProduct, tc.adm)
		var body ErrorResponse
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != http.StatusForbidden || body.Kind != tc.code {
			t.Fatalf("%s: %d %s, want 403 %s", name, w.Code, w.Body.String(), tc.code)
		}
	}
	if h.registry.ActiveCount() != issued {
		t.Fatal("a refused issue created an identity")
	}
	fresh := rawTokenOf(t, issueVia(t, h, "vm-new", fenceProduct, admitted(2, "node-a")))
	if _, _, epoch, _ := h.registry.ValidateCredentialPlacement(fresh); epoch != 2 {
		t.Fatalf("a bearer for the admitted epoch 2 was stamped %d", epoch)
	}
	// An issuer from before the fence sends no admission: served only at epoch 1.
	places.set("computer-never-moved", 1, placement.DefaultHomeSiteID, placement.StatePlaced)
	_ = h.LoadPlacements(context.Background())
	if w := issueVia(t, h, "vm-c", "computer-never-moved", placement.Admission{}); w.Code != http.StatusCreated {
		t.Fatalf("no admission at epoch 1: %d %s", w.Code, w.Body.String())
	}
	// Removed, recovering, no row, an empty id, a database that does not answer.
	places.set("computer-removed", 2, placement.DefaultHomeSiteID, placement.StateRemoved)
	places.set("computer-recovering", 2, placement.DefaultHomeSiteID, placement.StateRecovering)
	for name, tc := range map[string]struct {
		product string
		code    string
		status  int
	}{
		"removed":    {"computer-removed", placement.RefusalCode, 403},
		"recovering": {"computer-recovering", placement.RefusalCodeStart, 403},
		"no row":     {"computer-nowhere", placement.RefusalCodeMissing, 403},
	} {
		adm := admitted(2, placement.DefaultHomeSiteID)
		w := issueVia(t, h, "vm-x", tc.product, adm)
		var body ErrorResponse
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != tc.status || body.Kind != tc.code {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if w := issueVia(t, h, "vm-x", "", admitted(1, placement.DefaultHomeSiteID)); w.Code != http.StatusBadRequest {
		t.Fatalf("an empty product computer id: %d, want 400", w.Code)
	}
	places.mu.Lock()
	places.down = true
	places.mu.Unlock()
	w := issueVia(t, h, "vm-y", fenceProduct, admitted(2, "node-a"))
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("issue with the database down: %d, want the retriable 503", w.Code)
	}
}

func TestFenceEnsureKeepsAKnownEpochAndNeedsAComputerToImport(t *testing.T) {
	h, reg, places := fencedHandler(t, 1)
	raw := rawTokenOf(t, issueVia(t, h, "vm-a", fenceProduct, admitted(1, placement.DefaultHomeSiteID)))
	places.set(fenceProduct, 2, "node-a", placement.StatePlaced)
	push(t, h, fenceProduct, 2, placement.StatePlaced)
	ensure := func(raw, product string, adm placement.Admission) *httptest.ResponseRecorder {
		body := map[string]string{"raw_token": raw}
		if product != "" {
			body["product_computer_id"] = product
		}
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/provider/v1/credentials/ensure", bytes.NewReader(b))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set(internalCallerHeader, "true")
		adm.Mark(req)
		w := httptest.NewRecorder()
		h.HandleEnsureCredential(w, req)
		return w
	}
	// The ensure of a known bearer (a refresh keeps the token) never raises it.
	if w := ensure(raw, fenceProduct, admitted(2, "node-a")); w.Code != http.StatusOK {
		t.Fatalf("ensure of a known identity: %d %s", w.Code, w.Body.String())
	}
	if code := inferFrom(h, raw, peerA); code != http.StatusForbidden {
		t.Fatalf("ensure raised the epoch of a known bearer: %d", code)
	}
	// An unknown bearer (the gateway lost its store) is imported only for a
	// computer, at the admitted epoch checked against the placement.
	lost, _ := reg.IssueCredentialForComputer("vm-lost", fenceProduct)
	reg.mu.Lock()
	delete(reg.identities, "vm-lost")
	reg.mu.Unlock()
	if w := ensure(lost.RawToken, "", admitted(2, "node-a")); w.Code != http.StatusBadRequest {
		t.Fatalf("an import with no computer id: %d, want 400", w.Code)
	}
	if w := ensure(lost.RawToken, fenceProduct, admitted(1, placement.DefaultHomeSiteID)); w.Code != http.StatusForbidden {
		t.Fatalf("an import under the old host's admission: %d %s", w.Code, w.Body.String())
	}
	if reg.KnownIdentity(lost.RawToken) {
		t.Fatal("a refused import created an identity")
	}
	if w := ensure(lost.RawToken, fenceProduct, admitted(2, "node-a")); w.Code != http.StatusOK {
		t.Fatalf("an admitted import: %d %s", w.Code, w.Body.String())
	}
	if code := inferFrom(h, lost.RawToken, peerA); code != http.StatusOK {
		t.Fatalf("the imported bearer at the current epoch: %d", code)
	}
}

func TestFenceUnboundIdentitiesAreCountedAndCannotBeCreated(t *testing.T) {
	h, reg, _ := fencedHandler(t, 1)
	legacy, _ := reg.IssueCredentialForComputer("vm-legacy", "") // a store from before the field
	if code := inferFrom(h, legacy.RawToken, peerA); code != http.StatusOK {
		t.Fatalf("a legacy unbound identity is served until it expires: %d", code)
	}
	if hl := h.placementFenceHealth(); hl.UnboundIdentities != 1 {
		t.Fatalf("unbound identities = %d, want 1", hl.UnboundIdentities)
	}
	// It cannot be created again: neither route makes one.
	if w := issueVia(t, h, "vm-new", "", admitted(1, placement.DefaultHomeSiteID)); w.Code != http.StatusBadRequest {
		t.Fatalf("issue with no computer: %d", w.Code)
	}
	b, _ := json.Marshal(map[string]string{"raw_token": "vm-ghost:abc"})
	req := httptest.NewRequest(http.MethodPost, "/provider/v1/credentials/ensure", bytes.NewReader(b))
	req.RemoteAddr = "127.0.0.1:1"
	req.Header.Set(internalCallerHeader, "true")
	w := httptest.NewRecorder()
	h.HandleEnsureCredential(w, req)
	if w.Code != http.StatusBadRequest || h.registry.KnownIdentity("vm-ghost:abc") {
		t.Fatalf("ensure import with no computer: %d", w.Code)
	}
}

// Against the real placement store: no row and a removed row are refusals.
func TestFenceAgainstTheRealPlacementStore(t *testing.T) {
	ctx := context.Background()
	store := placement.NewStore(dbxtest.Postgres(t))
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Ensure(ctx, "computer-live", placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Ensure(ctx, "computer-gone", placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	h, reg, _ := setupHandler(t)
	h.SetBearerBinding(BindingOff)
	if err := h.SetPlacementFence(store); err != nil {
		t.Fatal(err)
	}
	live, _ := reg.IssueCredentialForPlacement("vm-live", "computer-live", 1)
	gone, _ := reg.IssueCredentialForPlacement("vm-gone", "computer-gone", 1)
	nowhere, _ := reg.IssueCredentialForPlacement("vm-nowhere", "computer-nowhere", 1)
	if code := inferFrom(h, live.RawToken, peerA); code != http.StatusOK {
		t.Fatalf("a placed computer: %d", code)
	}
	// A computer placed after the load is found by one read, not refused.
	if _, _, err := store.Ensure(ctx, "computer-late", placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	late, _ := reg.IssueCredentialForPlacement("vm-late", "computer-late", 1)
	if code := inferFrom(h, late.RawToken, peerA); code != http.StatusOK {
		t.Fatalf("a computer placed since the load: %d", code)
	}
	if err := store.Remove(ctx, "computer-gone"); err != nil {
		t.Fatal(err)
	}
	if err := h.LoadPlacements(ctx); err != nil {
		t.Fatal(err)
	}
	requireStaleReason := func(raw, reason string) {
		t.Helper()
		w := callRoute(fenceRoutes(h)[0], raw)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), reason) {
			t.Fatalf("%d %s, want 403 %s", w.Code, w.Body.String(), reason)
		}
	}
	requireStaleReason(gone.RawToken, placement.ReasonRemoved)
	requireStaleReason(nowhere.RawToken, placement.RefusalCodeMissing)
	// The real store's refusals on the issue route too.
	if w := issueVia(t, h, "vm-g2", "computer-gone", admitted(1, placement.DefaultHomeSiteID)); w.Code != http.StatusForbidden {
		t.Fatalf("issue for a removed computer: %d %s", w.Code, w.Body.String())
	}
	if w := issueVia(t, h, "vm-n2", "computer-nowhere", admitted(1, placement.DefaultHomeSiteID)); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), placement.RefusalCodeMissing) {
		t.Fatalf("issue with no row: %d %s", w.Code, w.Body.String())
	}
	// A move, the push and the reload through the real store.
	if _, err := store.Move(ctx, "computer-live", 1, placement.DefaultHomeSiteID, placement.StatePlaced, "", "t"); err != nil {
		t.Fatal(err)
	}
	if err := h.LoadPlacements(ctx); err != nil {
		t.Fatal(err)
	}
	if code := inferFrom(h, live.RawToken, peerA); code != http.StatusForbidden {
		t.Fatalf("the old bearer after the move: %d", code)
	}
}

func TestFenceLegacyIdentityIsEpochOneAndIsWrittenForward(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "identities.json")
	reg := NewIdentityRegistry(time.Hour)
	cred, err := reg.IssueCredentialForComputer("vm-legacy", fenceProduct)
	if err != nil {
		t.Fatal(err)
	}
	data := map[string]map[string]any{"vm-legacy": {
		"ComputerID": "vm-legacy", "TokenHash": hashOf(cred.RawToken), "IssuedAt": time.Now(), "ExpiresAt": time.Now().Add(time.Hour),
		"Active": true, "JevPeerIP": "", "ProductComputerID": fenceProduct,
	}}
	encoded, _ := json.Marshal(data)
	if err := os.WriteFile(store, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := NewIdentityRegistry(time.Hour)
	if err := loaded.SetPersistencePath(store); err != nil {
		t.Fatal(err)
	}
	h := NewHandlerWithRateLimit(loaded, &mockProvider{name: "bedrock", real: true, response: nil}, nil)
	places := &fakePlacements{}
	places.set(fenceProduct, 1, placement.DefaultHomeSiteID, placement.StatePlaced)
	if err := h.SetPlacementFence(places); err != nil {
		t.Fatal(err)
	}
	if _, _, epoch, err := loaded.ValidateCredentialPlacement(cred.RawToken); err != nil || epoch != 1 {
		t.Fatalf("legacy epoch = %d, %v, want 1", epoch, err)
	}
	if err := h.checkPlacementFence(context.Background(), fenceProduct, 1); err != nil {
		t.Fatalf("legacy identity at epoch 1: %v", err)
	}
	push(t, h, fenceProduct, 2, placement.StatePlaced)
	if err := h.checkPlacementFence(context.Background(), fenceProduct, 1); !errors.Is(err, placement.ErrStalePlacementEpoch) {
		t.Fatalf("legacy identity after a move: %v", err)
	}
	if _, err := loaded.IssueCredentialForPlacement("vm-other", fenceProduct, 2); err != nil {
		t.Fatal(err)
	}
	restarted := NewIdentityRegistry(time.Hour)
	if err := restarted.SetPersistencePath(store); err != nil {
		t.Fatal(err)
	}
	if _, _, epoch, err := restarted.ValidateCredentialPlacement(cred.RawToken); err != nil || epoch != 1 {
		t.Fatalf("after a restart: epoch %d, %v", epoch, err)
	}
	raw, _ := os.ReadFile(store)
	if !strings.Contains(string(raw), `"PlacementEpoch": 1`) {
		t.Fatalf("the legacy epoch was not written forward: %s", raw)
	}
}

func hashOf(raw string) string {
	_, token, _ := splitCredential(raw)
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// The previous release reads the identity store this one writes.
func TestFenceRollbackIdentityStoreStaysReadable(t *testing.T) {
	store := filepath.Join(t.TempDir(), "identities.json")
	reg := NewIdentityRegistry(time.Hour)
	if err := reg.SetPersistencePath(store); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.IssueCredentialForPlacement("vm-a", fenceProduct, 3); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(store)
	if err != nil {
		t.Fatal(err)
	}
	type previousIdentity struct {
		ComputerID        string
		TokenHash         string
		IssuedAt          time.Time
		ExpiresAt         time.Time
		Active            bool
		PeerIP            string `json:"JevPeerIP"`
		ProductComputerID string `json:",omitempty"`
	}
	var previous map[string]*previousIdentity
	if err := json.Unmarshal(raw, &previous); err != nil {
		t.Fatalf("the previous release cannot decode the store: %v", err)
	}
	if got := previous["vm-a"]; got == nil || !got.Active || got.ProductComputerID != fenceProduct || got.TokenHash == "" {
		t.Fatalf("previous release reads %+v", got)
	}
}

func TestFenceNoFenceWithoutADatabaseIsVisibleOnHealth(t *testing.T) {
	plain, preg, _ := setupHandler(t)
	plain.SetBearerBinding(BindingOff)
	cred, _ := preg.IssueCredentialForPlacement("vm-p", fenceProduct, 1)
	if code := inferFrom(plain, cred.RawToken, peerA); code != http.StatusOK {
		t.Fatalf("no fence: %d", code)
	}
	if plain.placementFenceHealth().Active {
		t.Fatal("/health claims an active fence on a handler with none")
	}
	h, _, _ := fencedHandler(t, 1)
	if !h.placementFenceHealth().Active {
		t.Fatal("a fenced handler reports no fence")
	}
}

// The gateway starts with the database down, retries the load with backoff,
// and serves from memory when the database goes away later.
func TestFenceRunLoadsAfterTheDatabaseComesUpAndKeepsServingWhenItGoesAway(t *testing.T) {
	oldFirst, oldMax, oldEvery := placementRetryFirst, placementRetryMax, placementReloadEvery
	placementRetryFirst, placementRetryMax, placementReloadEvery = 10*time.Millisecond, 20*time.Millisecond, 20*time.Millisecond
	defer func() { placementRetryFirst, placementRetryMax, placementReloadEvery = oldFirst, oldMax, oldEvery }()

	h, reg, _ := setupHandler(t)
	h.SetBearerBinding(BindingOff)
	places := &fakePlacements{down: true}
	places.set(fenceProduct, 1, placement.DefaultHomeSiteID, placement.StatePlaced)
	h.EnablePlacementFence()
	h.SetPlacementSource(places)
	cred, _ := reg.IssueCredentialForPlacement("vm-a", fenceProduct, 1)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.RunPlacementFence(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	// Database down at start: the typed 503, the gateway is up.
	time.Sleep(60 * time.Millisecond)
	w := callRoute(fenceRoutes(h)[0], cred.RawToken)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("database down at start: %d %s", w.Code, w.Body.String())
	}
	if places.readCount() < 2 {
		t.Fatalf("the load was not retried (%d reads)", places.readCount())
	}
	// It comes up: the load succeeds with no restart.
	places.mu.Lock()
	places.down = false
	places.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for !h.placementFenceHealth().Loaded && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if code := inferFrom(h, cred.RawToken, peerA); code != http.StatusOK {
		t.Fatalf("after the first load: %d", code)
	}
	// It goes away again after the load: reloads fail, nothing is unloaded.
	places.mu.Lock()
	places.down = true
	places.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	if hl := h.placementFenceHealth(); !hl.Loaded {
		t.Fatalf("a failed reload unloaded the fence: %+v", hl)
	}
	for i := 0; i < 3; i++ {
		if code := inferFrom(h, cred.RawToken, peerA); code != http.StatusOK {
			t.Fatalf("database down after the load, call %d: %d", i, code)
		}
	}
}

// The three routes that carry the admission or move an epoch are for home's
// own vmctl: loopback, the internal marker and credential, and no relayed-site
// header. Each is refused otherwise.
func TestFenceCredentialRoutesRefuseGuestsRelayedRequestsAndForgedAdmissions(t *testing.T) {
	h, _, _ := fencedHandler(t, 1)
	routes := map[string]struct {
		handler http.HandlerFunc
		body    string
	}{
		"issue":  {h.HandleIssueCredential, `{"computer_id":"vm-x","product_computer_id":"` + fenceProduct + `"}`},
		"ensure": {h.HandleEnsureCredential, `{"raw_token":"vm-x:abc","product_computer_id":"` + fenceProduct + `"}`},
		"fence":  {h.HandlePlacementFence, `{"computer_id":"` + fenceProduct + `","epoch":2}`},
	}
	for name, rt := range routes {
		call := func(mutate func(*http.Request)) int {
			req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(rt.body))
			req.RemoteAddr = "127.0.0.1:1234"
			req.Header.Set(internalCallerHeader, "true")
			admitted(1, placement.DefaultHomeSiteID).Mark(req)
			mutate(req)
			w := httptest.NewRecorder()
			rt.handler(w, req)
			return w.Code
		}
		if code := call(func(r *http.Request) {}); code == http.StatusForbidden {
			t.Fatalf("%s: the host's own call was refused", name)
		}
		for what, mutate := range map[string]func(*http.Request){
			"a guest address":        func(r *http.Request) { r.RemoteAddr = "10.200.0.2:4000" },
			"the tunnel address":     func(r *http.Request) { r.RemoteAddr = "10.99.0.2:4000" },
			"a relayed-site marker":  func(r *http.Request) { r.Header.Set("X-Choir-Relayed-Site", "node-a") },
			"a relayed-guest marker": func(r *http.Request) { r.Header.Set("X-Choir-Relayed-Guest", "10.1.2.3") },
			"no internal marker":     func(r *http.Request) { r.Header.Del(internalCallerHeader) },
		} {
			if code := call(mutate); code != http.StatusForbidden {
				t.Errorf("%s from %s: %d, want 403", name, what, code)
			}
		}
	}
}

// A zero-value admission stamps nothing at a moved epoch, on issue and import.
func TestFenceAZeroValueAdmissionIsRefusedAtAMovedEpoch(t *testing.T) {
	h, reg, places := fencedHandler(t, 1)
	if epoch, err := h.issueEpochFor(context.Background(), fenceProduct, placement.Admission{}); err != nil || epoch != placement.LegacyEpoch {
		t.Fatalf("zero admission at epoch 1 = %d, %v", epoch, err)
	}
	places.set(fenceProduct, 2, placement.DefaultHomeSiteID, placement.StatePlaced)
	push(t, h, fenceProduct, 2, placement.StatePlaced)
	if _, err := h.issueEpochFor(context.Background(), fenceProduct, placement.Admission{}); !errors.Is(err, placement.ErrStalePlacementEpoch) {
		t.Fatalf("zero admission at epoch 2: %v", err)
	}
	n := reg.ActiveCount()
	if w := issueVia(t, h, "vm-z", fenceProduct, placement.Admission{}); w.Code != http.StatusForbidden || reg.ActiveCount() != n {
		t.Fatalf("issue with a zero admission at epoch 2: %d", w.Code)
	}
	b, _ := json.Marshal(map[string]string{"raw_token": "vm-lost:abc", "product_computer_id": fenceProduct})
	req := httptest.NewRequest(http.MethodPost, "/provider/v1/credentials/ensure", bytes.NewReader(b))
	req.RemoteAddr = "127.0.0.1:1"
	req.Header.Set(internalCallerHeader, "true")
	w := httptest.NewRecorder()
	h.HandleEnsureCredential(w, req)
	if w.Code != http.StatusForbidden || reg.KnownIdentity("vm-lost:abc") {
		t.Fatalf("import with a zero admission at epoch 2: %d", w.Code)
	}
}
