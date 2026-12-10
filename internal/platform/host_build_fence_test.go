package platform

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/builder"
	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostbuild"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/selfdevprotocol"
)

// Station SD1 of docs/design/self-development-on-a-site-2026-12-09.md, "The
// fence's refusals on this route". The failure list, written before the code:
//
//  1. HandleHostBuilds answers the capability verifier's typed refusals, on the
//     submit and on the read: a placement that could not be read is a 503 with
//     Retry-After: 1 and code placement_unavailable (never a 403: a database
//     blip is not a verdict); a site mismatch and a stale epoch are 403 with
//     their typed codes and X-Choir-Refusal;
//  2. any other capability failure stays the bare 403 "computer capability
//     required", so the existing doubles (hostBuildAuth) pass unchanged;
//  3. through the real verifier: a relayed call from the site the placement
//     serves builds; from another site, or while the computer moves with
//     another target, it is the typed 403; with the placements table
//     unreadable it is the 503 and no job is recorded.

// fenceAuth is an authorizer that returns a configured error.
type fenceAuth struct{ err error }

func (a fenceAuth) Authorize(*http.Request, string, string) error { return a.err }
func (a fenceAuth) AuthorizeRenewal(*http.Request, string) error  { return fmt.Errorf("no") }

func hostBuildTestRequest(t *testing.T, dir, computerID string) (hostbuild.Request, string) {
	t.Helper()
	manifest := "contract=choir-guest-image-v1\nbuild_commit=0123456789abcdef0123456789abcdef01234567\n"
	manifestPath := filepath.Join(dir, "m")
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "d"), []byte("d"), 0o644); err != nil {
		t.Fatal(err)
	}
	patch := "--- a/internal/x/x.go\n+++ b/internal/x/x.go\n@@ -1 +1 @@\n-a\n+b\n"
	return hostbuild.Request{
		ComputerID: computerID, OperationID: "op", BundleDigest: strings.Repeat("b", 64),
		BaseCommit: "0123456789abcdef0123456789abcdef01234567", SourcePatchSHA256: sha256HexForTest(patch),
		BaseImageManifestDigest: sha256HexForTest(manifest), PatchBase64: base64.StdEncoding.EncodeToString([]byte(patch)),
	}, manifestPath
}

func newTestHostBuildService(t *testing.T, h *Handler, dir, manifestPath string, mutate func(*hostbuild.Config)) *hostbuild.Service {
	t.Helper()
	cfg := hostbuild.Config{
		StateDir: filepath.Join(dir, "state"), SourceDir: dir, BaseManifestPath: manifestPath, BaseStoreDiskPath: filepath.Join(dir, "d"),
		Build: func(ctx context.Context, r builder.Request) (*builder.ClosureResult, error) {
			return nil, fmt.Errorf("no nix here")
		},
		Sample: func() (hostbuild.Pressure, error) { return hostbuild.Pressure{MemAvailableBytes: 64 << 30}, nil },
		Sign: func(string, string, string, time.Time) (selfdevprotocol.AuthorityReceipt, error) {
			return selfdevprotocol.AuthorityReceipt{}, nil
		},
		Store: h.storePlatformUpdateBlobFile,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	svc, err := hostbuild.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestHostBuildRoutesAnswerTheFencesTypedRefusals(t *testing.T) {
	dir := t.TempDir()
	req, manifestPath := hostBuildTestRequest(t, dir, "computer-a")
	for _, tc := range []struct {
		name        string
		err         error
		status      int
		code        string
		retryAfter  string
		refusalHead string
	}{
		{"an unreadable placement is a retriable 503", placement.Unavailable(fmt.Errorf("connection refused")), http.StatusServiceUnavailable, placement.RefusalCodeUnavailable, "1", ""},
		{"a site mismatch is the typed 403", &placement.SiteMismatchError{ComputerID: "computer-a"}, http.StatusForbidden, placement.RefusalCodeSite, "", placement.RefusalCodeSite},
		{"a stale epoch is the typed 403", &placement.StaleEpochError{ComputerID: "computer-a", Presented: 1, Current: 2}, http.StatusForbidden, placement.RefusalCode, "", placement.RefusalCode},
		{"a missing placement is the typed 403", &placement.MissingError{ComputerID: "computer-a"}, http.StatusForbidden, placement.RefusalCodeMissing, "", placement.RefusalCodeMissing},
		{"any other failure is the bare 403", fmt.Errorf("computer capability: scope refused"), http.StatusForbidden, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{service: &Service{artifactsRoot: filepath.Join(dir, "artifacts")}, eventAuth: fenceAuth{err: tc.err}}
			h.hostBuild = newTestHostBuildService(t, h, filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "-")), manifestPath, nil)
			for _, call := range []struct {
				method, path string
				body         any
			}{
				{http.MethodPost, hostbuild.Route, req},
				{http.MethodGet, hostbuild.Route + "/" + strings.Repeat("c", 64) + "?computer_id=computer-a", nil},
			} {
				var buf bytes.Buffer
				if call.body != nil {
					_ = json.NewEncoder(&buf).Encode(call.body)
				}
				r := httptest.NewRequest(call.method, call.path, &buf)
				w := httptest.NewRecorder()
				h.HandleHostBuilds(w, r)
				if w.Code != tc.status {
					t.Fatalf("%s: status %d %s, want %d", call.method, w.Code, w.Body.String(), tc.status)
				}
				var body struct{ Error, Code string }
				_ = json.Unmarshal(w.Body.Bytes(), &body)
				if tc.code != "" && body.Code != tc.code {
					t.Fatalf("%s: code %q (%s), want %q", call.method, body.Code, w.Body.String(), tc.code)
				}
				if tc.code == "" && (body.Code != "" || body.Error != "computer capability required") {
					t.Fatalf("%s: want the bare capability refusal, got %s", call.method, w.Body.String())
				}
				if got := w.Header().Get("Retry-After"); got != tc.retryAfter {
					t.Fatalf("%s: Retry-After %q, want %q", call.method, got, tc.retryAfter)
				}
				if got := w.Header().Get("X-Choir-Refusal"); got != tc.refusalHead {
					t.Fatalf("%s: X-Choir-Refusal %q, want %q", call.method, got, tc.refusalHead)
				}
			}
			if _, ok := h.hostBuild.Get("computer-a", mustJobID(t, req)); ok {
				t.Fatal("a refused submit recorded a job")
			}
		})
	}
}

func mustJobID(t *testing.T, req hostbuild.Request) string {
	t.Helper()
	id, err := req.JobID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// The same answers through the real verifier, a relayed caller and a real
// placements table.
func TestHostBuildRouteFenceThroughTheRealVerifier(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	f.addSites(t, "site-a", "site-b")
	f.moveSite(t, "site-a", placement.StatePlaced, "")
	token := f.tokenFor(t, "r-1")
	dir := t.TempDir()
	req, manifestPath := hostBuildTestRequest(t, dir, f.computerID)
	f.handler.hostBuild = newTestHostBuildService(t, f.handler, dir, manifestPath, nil)

	submit := func(token, site string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(req)
		r := httptest.NewRequest(http.MethodPost, hostbuild.Route, bytes.NewReader(body))
		r.RemoteAddr = "172.16.0.2:40000"
		r.Header.Set("Authorization", "Bearer "+token)
		if site != "" {
			r = r.WithContext(guestident.WithIdentity(r.Context(), guestident.Identity{Site: site, Address: "10.200.0.2"}))
		}
		w := httptest.NewRecorder()
		f.handler.HandleHostBuilds(w, r)
		return w
	}
	read := func(token, site string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, hostbuild.Route+"/"+mustJobID(t, req)+"?computer_id="+f.computerID, nil)
		r.RemoteAddr = "172.16.0.2:40000"
		r.Header.Set("Authorization", "Bearer "+token)
		if site != "" {
			r = r.WithContext(guestident.WithIdentity(r.Context(), guestident.Identity{Site: site, Address: "10.200.0.2"}))
		}
		w := httptest.NewRecorder()
		f.handler.HandleHostBuilds(w, r)
		return w
	}

	if w := submit(token, "site-a"); w.Code != http.StatusOK {
		t.Fatalf("relayed from the placed site: %d %s", w.Code, w.Body.String())
	}
	if w := read(token, "site-a"); w.Code != http.StatusOK {
		t.Fatalf("relayed read from the placed site: %d %s", w.Code, w.Body.String())
	}
	// A site claiming a computer placed elsewhere.
	requireSiteMismatch(t, submit(token, "site-b"))
	requireSiteMismatch(t, read(token, "site-b"))
	// A computer moving with another target: the source site is not served
	// (placement.ServesRelayed), and the typed 403 is the answer.
	f.moveSite(t, "site-a", placement.StateMoving, "site-b")
	// The move raised the epoch, so the old token is behind it (typed 403).
	for _, w := range []*httptest.ResponseRecorder{submit(token, "site-a"), read(token, "site-a")} {
		var body placement.RefusalBody
		if w.Code != http.StatusForbidden || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Code != placement.RefusalCode {
			t.Fatalf("stale token during a move: %d %s, want the typed stale epoch 403", w.Code, w.Body.String())
		}
	}
	// A token at the new epoch: the target is served, the source is not.
	p, err := f.places.Get(f.ctx, f.computerID)
	if err != nil {
		t.Fatal(err)
	}
	envelope, _, err := f.service.mintEnvelope(f.ctx, f.computerID, "r-2", "issue-r-2", time.Time{}, time.Now().UTC().Add(4*time.Minute), placement.Admission{Present: true, Epoch: p.Epoch, Site: p.TargetSiteID})
	if err != nil {
		t.Fatal(err)
	}
	rawEnvelope, _ := computerevent.CanonicalJSON(envelope)
	exchanged, err := f.service.exchangeComputerCredentialEnvelope(f.ctx, rawEnvelope)
	if err != nil {
		t.Fatal(err)
	}
	moving := exchanged.Capability
	requireSiteMismatch(t, submit(moving, "site-a"))
	requireSiteMismatch(t, read(moving, "site-a"))
	if w := read(moving, "site-b"); w.Code != http.StatusNotFound && w.Code != http.StatusOK {
		t.Fatalf("the target of a move is served: %d %s", w.Code, w.Body.String())
	}
}

func TestHostBuildRouteAnUnreadablePlacementStoreIsA503(t *testing.T) {
	f := newFenceFixture(t)
	f.seedHead(t, f.computerID)
	f.place(t)
	f.addSites(t, "site-a")
	f.moveSite(t, "site-a", placement.StatePlaced, "")
	token := f.tokenFor(t, "r-1")
	dir := t.TempDir()
	req, manifestPath := hostBuildTestRequest(t, dir, f.computerID)
	f.handler.hostBuild = newTestHostBuildService(t, f.handler, dir, manifestPath, nil)
	if _, err := f.store.db.Exec(`ALTER TABLE placements RENAME TO placements_unreadable`); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(req)
	r := httptest.NewRequest(http.MethodPost, hostbuild.Route, bytes.NewReader(body))
	r.RemoteAddr = "172.16.0.2:40000"
	r.Header.Set("Authorization", "Bearer "+token)
	r = r.WithContext(guestident.WithIdentity(r.Context(), guestident.Identity{Site: "site-a", Address: "10.200.0.2"}))
	w := httptest.NewRecorder()
	f.handler.HandleHostBuilds(w, r)
	var refusal placement.RefusalBody
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "1" ||
		json.Unmarshal(w.Body.Bytes(), &refusal) != nil || refusal.Code != placement.RefusalCodeUnavailable {
		t.Fatalf("got %d %q %s, want 503, Retry-After 1 and %s", w.Code, w.Header().Get("Retry-After"), w.Body.String(), placement.RefusalCodeUnavailable)
	}
	if _, ok := f.handler.hostBuild.Get(f.computerID, mustJobID(t, req)); ok {
		t.Fatal("an unreadable placement recorded a job")
	}
}

// Station SD1, the manifest-mismatch counter (section 1, "Is the base Node A
// boots the base home builds on?"): a site computer whose booted manifest
// digest home does not hold is refused base_moved on every build, which SD2b
// holds as transient. The counter makes a lasting mismatch seen and not
// silently held: corpusd's /health counts the site computers whose last
// build was refused for it, and a later build that is not refused for it
// clears the computer.
func TestHostBuildHealthCountsSiteComputersWhoseBootedBaseHomeDoesNotHold(t *testing.T) {
	dir := t.TempDir()
	req, manifestPath := hostBuildTestRequest(t, dir, "computer-a")
	h := &Handler{service: &Service{artifactsRoot: filepath.Join(dir, "artifacts")}, eventAuth: hostBuildAuth{computer: "computer-a"}}
	h.hostBuild = newTestHostBuildService(t, h, dir, manifestPath, nil)
	post := func(r hostbuild.Request, site string) map[string]any {
		body, _ := json.Marshal(r)
		httpReq := httptest.NewRequest(http.MethodPost, hostbuild.Route, bytes.NewReader(body))
		httpReq.Header.Set("Authorization", "Bearer computer-a")
		if site != "" {
			httpReq = httpReq.WithContext(guestident.WithIdentity(httpReq.Context(), guestident.Identity{Site: site, Address: "10.200.0.2"}))
		}
		w := httptest.NewRecorder()
		h.HandleHostBuilds(w, httpReq)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	unheld := func() float64 {
		w := httptest.NewRecorder()
		h.HandleHealth(w, httptest.NewRequest(http.MethodGet, "/health", nil))
		var out struct {
			HostBuild *struct {
				SiteBaseUnheld float64 `json:"site_base_unheld"`
			} `json:"host_build"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if out.HostBuild == nil {
			t.Fatalf("health carries no host_build block: %s", w.Body.String())
		}
		return out.HostBuild.SiteBaseUnheld
	}
	if got := unheld(); got != 0 {
		t.Fatalf("a fresh host counts %v", got)
	}
	// A site computer on a base home does not hold: base_moved.
	moved := req
	moved.BaseImageManifestDigest = strings.Repeat("9", 64)
	if out := post(moved, "site-a"); out["reason"] != hostbuild.ReasonBaseMoved {
		t.Fatalf("a base home does not hold = %v", out)
	}
	if got := unheld(); got != 1 {
		t.Fatalf("one site computer on an unheld base counts %v, want 1", got)
	}
	// A retry is the same computer, still one.
	moved.OperationID = "op-retry"
	post(moved, "site-a")
	if got := unheld(); got != 1 {
		t.Fatalf("a second refusal of the same computer counts %v, want 1", got)
	}
	// A home computer's refusal is not a site's.
	other := moved
	other.ComputerID = "computer-home"
	post(other, "")
	if got := unheld(); got != 1 {
		t.Fatalf("a home computer's refusal counts %v, want 1", got)
	}
	// A later build from the site that home holds the base for clears it.
	if out := post(req, "site-a"); out["state"] != hostbuild.StateQueued {
		t.Fatalf("a base home holds = %v", out)
	}
	if got := unheld(); got != 0 {
		t.Fatalf("after the base is held the count is %v, want 0", got)
	}
}
