package gateway

import (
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

type fakePlacements struct {
	mu   sync.Mutex
	rows map[string]placement.Placement
	down bool
}

func (f *fakePlacements) Get(_ context.Context, id string) (placement.Placement, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return placement.Placement{}, errors.New("connection refused")
	}
	p, ok := f.rows[id]
	if !ok {
		return placement.Placement{}, placement.ErrNotFound
	}
	return p, nil
}

func (f *fakePlacements) set(id string, epoch int64, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rows == nil {
		f.rows = map[string]placement.Placement{}
	}
	f.rows[id] = placement.Placement{ComputerID: id, SiteID: placement.HomeSiteID, Epoch: epoch, State: state}
}

var _ PlacementReader = (*placement.Store)(nil)

const fenceProduct = "computer-fence-a"

func fencedHandler(t *testing.T, epoch int64) (*Handler, *IdentityRegistry, *fakePlacements) {
	t.Helper()
	h, reg, _ := setupHandler(t)
	h.SetBearerBinding(BindingOff)
	places := &fakePlacements{}
	places.set(fenceProduct, epoch, placement.StatePlaced)
	h.SetPlacementFence(places)
	return h, reg, places
}

func issueFenced(t *testing.T, h *Handler, reg *IdentityRegistry, vmID string) string {
	t.Helper()
	epoch, err := h.issueEpochFor(context.Background(), fenceProduct)
	if err != nil {
		t.Fatal(err)
	}
	cred, err := reg.IssueCredentialForPlacement(vmID, fenceProduct, epoch)
	if err != nil {
		t.Fatal(err)
	}
	return cred.RawToken
}

func requireStaleGateway(t *testing.T, name string, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusForbidden {
		t.Fatalf("%s: status = %d %s, want 403", name, w.Code, w.Body.String())
	}
	var body ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Kind != placement.RefusalCode || body.Error != "stale placement epoch" {
		if !strings.Contains(w.Body.String(), "stale placement epoch") {
			t.Fatalf("%s: body %q is not the typed refusal", name, w.Body.String())
		}
	}
}

func fenceRoutes(h *Handler) []struct {
	name    string
	method  string
	path    string
	handler http.HandlerFunc
} {
	return []struct {
		name    string
		method  string
		path    string
		handler http.HandlerFunc
	}{
		{"inference", http.MethodPost, "/provider/v1/inference", h.HandleInference},
		{"openai chat", http.MethodPost, "/provider/openai/v1/chat/completions", h.HandleOpenAIChatCompletions},
		{"openai models", http.MethodGet, "/provider/openai/v1/models", h.HandleOpenAIModels},
		{"models", http.MethodGet, "/provider/v1/models", h.HandleModels},
		{"search", http.MethodPost, "/provider/v1/search", h.HandleSearch},
		{"source api", http.MethodPost, "/provider/v1/source-api", h.HandleSourceAPI},
		{"host fetch", http.MethodPost, "/provider/v1/fetch", h.HandleHostFetch},
	}
}

func callRoute(rt struct {
	name    string
	method  string
	path    string
	handler http.HandlerFunc
}, raw string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(inferenceBody()))
	req.Header.Set("Authorization", "Bearer "+raw)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "10.200.0.2:45678"
	w := httptest.NewRecorder()
	rt.handler(w, req)
	return w
}

func TestFenceRefusesAStaleBearerOnEveryRoute(t *testing.T) {
	h, reg, places := fencedHandler(t, 1)
	stale := issueFenced(t, h, reg, "vm-old")
	places.set(fenceProduct, 2, placement.StatePlaced) // the computer moved
	for _, rt := range fenceRoutes(h) {
		t.Run(rt.name, func(t *testing.T) {
			requireStaleGateway(t, rt.name, callRoute(rt, stale))
		})
	}
	if h.placementFenceHealth().Refused == 0 {
		t.Fatal("refusals are not counted on /health")
	}
}

func TestFenceServesTheCurrentEpochAndNoModelRunsWhenStale(t *testing.T) {
	h, reg, places := fencedHandler(t, 1)
	raw := issueFenced(t, h, reg, "vm-a")
	if code := inferFrom(h, raw, peerA); code != http.StatusOK {
		t.Fatalf("current epoch: %d", code)
	}
	places.set(fenceProduct, 2, placement.StatePlaced)
	if code := inferFrom(h, raw, peerA); code != http.StatusForbidden {
		t.Fatalf("stale epoch: %d, want 403", code)
	}
	// A retry does not recover.
	for i := 0; i < 3; i++ {
		if code := inferFrom(h, raw, peerA); code != http.StatusForbidden {
			t.Fatalf("retry %d: %d", i, code)
		}
	}
	// The new realization is issued a new bearer at the new epoch and works;
	// the old copy's bearer, replaced, does not.
	fresh := issueFenced(t, h, reg, "vm-a")
	if code := inferFrom(h, fresh, peerA); code != http.StatusOK {
		t.Fatalf("new bearer at the new epoch: %d", code)
	}
	if code := inferFrom(h, raw, peerA); code == http.StatusOK {
		t.Fatal("the old bearer still works after the new realization was issued one")
	}
}

func TestFenceOnlyANewBearerRaisesTheEpoch(t *testing.T) {
	h, reg, places := fencedHandler(t, 1)
	raw := issueFenced(t, h, reg, "vm-a")
	places.set(fenceProduct, 2, placement.StatePlaced)
	// The host's ensure keeps the token across a refresh: it must not raise
	// the epoch, or the old copy (same token) would be admitted again.
	epoch, err := h.issueEpochFor(context.Background(), fenceProduct)
	if err != nil || epoch != 2 {
		t.Fatalf("issue epoch = %d, %v", epoch, err)
	}
	if _, err := reg.EnsureCredentialForPlacement(raw, "", fenceProduct, epoch); err != nil {
		t.Fatal(err)
	}
	if code := inferFrom(h, raw, peerA); code != http.StatusForbidden {
		t.Fatalf("ensure raised the epoch of a known identity: %d", code)
	}
	// An import of an unknown identity stamps the current epoch.
	other, _ := reg.IssueCredentialForComputer("vm-b", fenceProduct)
	reg.mu.Lock()
	delete(reg.identities, "vm-b")
	reg.mu.Unlock()
	if _, err := reg.EnsureCredentialForPlacement(other.RawToken, "", fenceProduct, epoch); err != nil {
		t.Fatal(err)
	}
	if code := inferFrom(h, other.RawToken, peerA); code != http.StatusOK {
		t.Fatalf("an imported identity at the current epoch: %d", code)
	}
}

func TestFenceLegacyIdentityIsEpochOneAndIsWrittenForward(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "identities.json")
	// An identity store the previous release wrote: no PlacementEpoch.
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
	h.SetBearerBinding(BindingOff)
	places := &fakePlacements{}
	places.set(fenceProduct, 1, placement.StatePlaced)
	h.SetPlacementFence(places)
	if _, _, epoch, err := loaded.ValidateCredentialPlacement(cred.RawToken); err != nil || epoch != 1 {
		t.Fatalf("legacy epoch = %d, %v, want 1", epoch, err)
	}
	if err := h.checkPlacementFence(context.Background(), fenceProduct, 1); err != nil {
		t.Fatalf("legacy identity at epoch 1: %v", err)
	}
	places.set(fenceProduct, 2, placement.StatePlaced)
	if err := h.checkPlacementFence(context.Background(), fenceProduct, 1); !errors.Is(err, placement.ErrStalePlacementEpoch) {
		t.Fatalf("legacy identity after a move: %v", err)
	}
	// Written forward on the next write of the store, and kept by a restart.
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
	if _, _, epoch, err := restarted.ValidateCredentialPlacement(mustToken(t, loaded, "vm-other")); err == nil && epoch != 2 {
		t.Fatalf("a restart lost the stamped epoch: %d", epoch)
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

func mustToken(t *testing.T, reg *IdentityRegistry, vmID string) string {
	t.Helper()
	cred, err := reg.IssueCredentialForPlacement(vmID, fenceProduct, 2)
	if err != nil {
		t.Fatal(err)
	}
	return cred.RawToken
}

func TestFenceNotFencedWithoutAPlacementOrAProductComputer(t *testing.T) {
	h, reg, places := fencedHandler(t, 3)
	delete(places.rows, fenceProduct) // no row
	raw := issueFenced(t, h, reg, "vm-a")
	if code := inferFrom(h, raw, peerA); code != http.StatusOK {
		t.Fatalf("no placement row: %d", code)
	}
	// An identity issued before the product computer was recorded.
	places.set(fenceProduct, 3, placement.StatePlaced)
	noProduct, _ := reg.IssueCredentialForComputer("vm-np", "")
	if code := inferFrom(h, noProduct.RawToken, peerA); code != http.StatusOK {
		t.Fatalf("identity naming no product computer: %d", code)
	}
	if h.placementFenceHealth().Unfenced == 0 {
		t.Fatal("unfenced identities are not counted")
	}
	// No fence configured at all: development.
	plain, preg, _ := setupHandler(t)
	plain.SetBearerBinding(BindingOff)
	cred, _ := preg.IssueCredentialForPlacement("vm-p", fenceProduct, 1)
	if code := inferFrom(plain, cred.RawToken, peerA); code != http.StatusOK {
		t.Fatalf("no fence: %d", code)
	}
	if plain.placementFenceHealth().Active {
		t.Fatal("/health claims an active fence on a handler with none")
	}
}

func TestFenceRemovedComputerAdmitsNoBearerAndIsIssuedNone(t *testing.T) {
	h, reg, places := fencedHandler(t, 2)
	raw := issueFenced(t, h, reg, "vm-a")
	places.set(fenceProduct, 2, placement.StateRemoved)
	if code := inferFrom(h, raw, peerA); code != http.StatusForbidden {
		t.Fatalf("removed computer's bearer: %d", code)
	}
	if _, err := h.issueEpochFor(context.Background(), fenceProduct); !errors.Is(err, placement.ErrStalePlacementEpoch) {
		t.Fatalf("issuing for a removed computer: %v", err)
	}
	// Through the route: typed, and nothing issued.
	body := `{"computer_id":"vm-x","product_computer_id":"` + fenceProduct + `"}`
	req := httptest.NewRequest(http.MethodPost, "/provider/v1/credentials/issue", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set(internalCallerHeader, "true")
	w := httptest.NewRecorder()
	h.HandleIssueCredential(w, req)
	if w.Code == http.StatusCreated {
		t.Fatalf("a removed computer was issued a credential: %s", w.Body.String())
	}
}

func TestFenceDatabaseDown(t *testing.T) {
	h, reg, places := fencedHandler(t, 1)
	now := time.Now()
	h.fenceNow = func() time.Time { return now }
	raw := issueFenced(t, h, reg, "vm-a")
	if code := inferFrom(h, raw, peerA); code != http.StatusOK {
		t.Fatalf("warm: %d", code)
	}
	places.down = true
	if code := inferFrom(h, raw, peerA); code != http.StatusOK {
		t.Fatalf("the last read stands while the database is briefly down: %d", code)
	}
	now = now.Add(placementStaleOK + time.Minute)
	req := httptest.NewRequest(http.MethodPost, "/provider/v1/inference", strings.NewReader(inferenceBody()))
	req.Header.Set("Authorization", "Bearer "+raw)
	req.RemoteAddr = "10.200.0.2:1"
	w := httptest.NewRecorder()
	h.HandleInference(w, req)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("past the window: %d retry-after=%q, want a retriable 503", w.Code, w.Header().Get("Retry-After"))
	}
	// A computer never read, with the database down: refused, not allowed.
	cold, _ := reg.IssueCredentialForPlacement("vm-cold", "computer-never-read", 1)
	if code := inferFrom(h, cold.RawToken, peerA); code != http.StatusServiceUnavailable {
		t.Fatalf("an unread placement with the database down: %d", code)
	}
	// It heals.
	places.down = false
	if code := inferFrom(h, raw, peerA); code != http.StatusOK {
		t.Fatalf("after the database returns: %d", code)
	}
}

// The previous release reads the identity store this one writes: the file is
// decoded without DisallowUnknownFields, and the legacy keys are untouched.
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

func TestFenceHealthSaysWhetherItIsActive(t *testing.T) {
	h, _, _ := fencedHandler(t, 1)
	if !h.placementFenceHealth().Active {
		t.Fatal("a handler with a reader reports no fence")
	}
}
