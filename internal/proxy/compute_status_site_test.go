package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/auth"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

type proxyCSFake struct {
	mu           sync.Mutex
	rows         []map[string]any
	statuses     map[string]vmctl.ComputerStatus
	listStatuses []vmctl.ComputerStatus
	notFoundOne  bool
	notFoundList bool
	statusCalls  int
	listCalls    int
	wakeCalls    int
}

func (f *proxyCSFake) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = nil
	f.statuses = map[string]vmctl.ComputerStatus{}
	f.listStatuses = nil
	f.notFoundOne = false
	f.notFoundList = false
	f.statusCalls = 0
	f.listCalls = 0
	f.wakeCalls = 0
}

func (f *proxyCSFake) addRow(row map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = append(f.rows, row)
}

func (f *proxyCSFake) setStatusFor(requestedCID string, st vmctl.ComputerStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statuses == nil {
		f.statuses = map[string]vmctl.ComputerStatus{}
	}
	f.statuses[requestedCID] = st
	for i := range f.listStatuses {
		if f.listStatuses[i].ComputerID == st.ComputerID {
			f.listStatuses[i] = st
			return
		}
	}
	f.listStatuses = append(f.listStatuses, st)
}

func (f *proxyCSFake) stats() (statusCalls, listCalls, wakeCalls int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.statusCalls, f.listCalls, f.wakeCalls
}

func (f *proxyCSFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/internal/vmctl/touch":
		_, _ = w.Write([]byte(`{"touched":true}`))
	case path == "/internal/vmctl/lookup":
		userID := r.URL.Query().Get("user_id")
		computerID := r.URL.Query().Get("computer_id")
		desktopID := r.URL.Query().Get("desktop_id")
		if desktopID == "" {
			desktopID = "primary"
		}
		f.mu.Lock()
		var found map[string]any
		for _, row := range f.rows {
			if row["user_id"] != userID {
				continue
			}
			if computerID != "" && row["computer_id"] != computerID {
				continue
			}
			if computerID == "" && row["desktop_id"] != desktopID {
				continue
			}
			found = row
			break
		}
		f.mu.Unlock()
		if found == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(found)
	case path == "/internal/vmctl/list":
		f.mu.Lock()
		rows := append([]map[string]any(nil), f.rows...)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ownerships": rows, "count": len(rows)})
	case path == "/internal/vmctl/computers/status":
		f.mu.Lock()
		f.listCalls++
		notFound := f.notFoundList
		list := append([]vmctl.ComputerStatus(nil), f.listStatuses...)
		f.mu.Unlock()
		if notFound {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(vmctl.ComputerStatuses{Computers: list, Count: len(list)})
	case strings.HasPrefix(path, "/internal/vmctl/computers/") && strings.HasSuffix(path, "/status"):
		raw := strings.TrimSuffix(strings.TrimPrefix(path, "/internal/vmctl/computers/"), "/status")
		id, _ := url.PathUnescape(raw)
		f.mu.Lock()
		f.statusCalls++
		notFound := f.notFoundOne
		st, ok := f.statuses[id]
		f.mu.Unlock()
		if notFound || !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(st)
	case path == "/internal/vmctl/resolve" || path == "/internal/vmctl/stop" || path == "/internal/vmctl/refresh" || path == "/internal/vmctl/cold-recover":
		f.mu.Lock()
		f.wakeCalls++
		f.mu.Unlock()
		http.Error(w, "a status read must not wake a computer", http.StatusInternalServerError)
	default:
		http.NotFound(w, r)
	}
}

type proxyCSEnv struct {
	t         *testing.T
	h         *Handler
	store     *auth.Store
	userID    string
	adminKey  string
	cookie    string
	fake      *proxyCSFake
	srv       *httptest.Server
	probe     *httptest.Server
	probeHits *atomic.Int64
}

func newProxyCSEnv(t *testing.T) *proxyCSEnv {
	t.Helper()
	h, priv, _, store := testProxyEnvWithAuthStore(t)
	user, err := store.CreateUser("cs-owner", "cs-owner@example.com")
	if err != nil {
		t.Fatal(err)
	}
	_, adminKey, err := store.CreateAPIKey(context.Background(), user.ID, "cs admin", []string{"admin"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	fake := &proxyCSFake{}
	fake.reset()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	h.vmctlClient = vmctl.NewClient(srv.URL)
	h.cfg.VmctlURL = srv.URL

	var hits atomic.Int64
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "ready", "service": "autoputer", "runtime_health": "ready",
			"persistent_disk": map[string]any{
				"source": "guest", "used_bytes": 1 << 30, "total_bytes": 8 << 30, "avail_bytes": 7 << 30,
				"cap_bytes": 8 << 30, "used_percent": 12, "warning": false, "critical": false,
			},
		})
	}))
	t.Cleanup(probe.Close)
	return &proxyCSEnv{
		t: t, h: h, store: store, userID: user.ID, adminKey: adminKey,
		cookie: issueTestAccessJWT(priv, user.ID), fake: fake, srv: srv,
		probe: probe, probeHits: &hits,
	}
}

func csRow(cid, userID, desktopID, state string, epoch int64, computerURL string) map[string]any {
	return map[string]any{
		"vm_id": "vm-" + cid, "computer_id": cid, "user_id": userID, "desktop_id": desktopID,
		"kind": "interactive", "warmness_class": "primary", "computer_url": computerURL,
		"state": state, "epoch": epoch,
		"created_at": "2026-01-01T00:00:00.000Z", "last_active_at": "2026-01-01T00:00:00.000Z",
	}
}

func csBaseStatus(cid, userID, desktopID string) vmctl.ComputerStatus {
	return vmctl.ComputerStatus{
		ComputerID: cid, UserID: userID, DesktopID: desktopID, VMID: "vm-" + cid,
		Kind: vmctl.VMKindInteractive, WarmnessClass: "primary",
	}
}

func (e *proxyCSEnv) cookieDo(method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.AddCookie(&http.Cookie{Name: "choir_access", Value: e.cookie})
	rec := httptest.NewRecorder()
	e.h.HandleAPI(rec, req)
	return rec
}

func (e *proxyCSEnv) keyDo(method, path, body, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.h.HandleAPI(rec, req)
	return rec
}

func (e *proxyCSEnv) computeStatus() (computeStatusResponse, string) {
	e.t.Helper()
	rec := e.cookieDo(http.MethodGet, "/api/compute/status")
	if rec.Code != http.StatusOK {
		e.t.Fatalf("compute status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out computeStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatalf("decode compute status: %v body=%s", err, rec.Body.String())
	}
	return out, rec.Body.String()
}

func (e *proxyCSEnv) lifecycleStatus(cid string) (map[string]any, string) {
	e.t.Helper()
	rec := e.cookieDo(http.MethodGet, "/api/computers/"+url.PathEscape(cid)+"/lifecycle/status")
	if rec.Code != http.StatusOK {
		e.t.Fatalf("lifecycle status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatalf("decode lifecycle status: %v body=%s", err, rec.Body.String())
	}
	return out, rec.Body.String()
}

func numberField(t *testing.T, m map[string]any, key string) float64 {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing %s in %v", key, m)
	}
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("%s = %T %v, want number", key, v, v)
	}
	return f
}

func remoteStatus(cid, userID, desktopID string, ep vmctl.EndpointStatus) vmctl.ComputerStatus {
	st := csBaseStatus(cid, userID, desktopID)
	st.SiteID = "node-a"
	st.PlacementState = placement.StatePlaced
	st.PlacementEpoch = 7
	st.Observed = true
	st.SiteStatus = &ep
	return st
}

func TestComputeStatusSiteRemotePlacementMapsObservedStateAndEpoch(t *testing.T) {
	cases := []struct {
		name       string
		ep         vmctl.EndpointStatus
		wantState  string
		wantEpoch  int64
		wantReach  bool
		wantHeld   bool
		holdReason string
		heldBy     string
	}{
		{name: "active", ep: vmctl.EndpointStatus{Site: "node-a", Running: true, Healthy: true, BootEpoch: 2144, RecordPhase: "running"}, wantState: "active", wantEpoch: 2144, wantReach: true},
		{name: "degraded", ep: vmctl.EndpointStatus{Site: "node-a", Running: true, Healthy: false, BootEpoch: 2144, RecordPhase: "running"}, wantState: "degraded", wantEpoch: 2144},
		{name: "stopped", ep: vmctl.EndpointStatus{Site: "node-a", Running: false, Healthy: false, BootEpoch: 2144, RecordPhase: "stopped"}, wantState: "stopped", wantEpoch: 2144},
		{name: "starting", ep: vmctl.EndpointStatus{Site: "node-a", Running: false, Healthy: false, BootEpoch: 2144, RecordPhase: "starting"}, wantState: "starting", wantEpoch: 2144},
		{name: "booting", ep: vmctl.EndpointStatus{Site: "node-a", Running: false, Healthy: false, BootEpoch: 2144, RecordPhase: "booting"}, wantState: "starting", wantEpoch: 2144},
		{name: "held", ep: vmctl.EndpointStatus{Site: "node-a", Running: true, Healthy: true, BootEpoch: 2144, RecordPhase: "running"}, wantState: "active", wantEpoch: 2144, wantReach: true, wantHeld: true, holdReason: "crash loop: 3 crashes in 30m", heldBy: vmctl.CrashLoopHeldBy},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newProxyCSEnv(t)
			cid := "computer-remote-" + tc.name
			row := csRow(cid, e.userID, "primary", "stopped", 2065, e.probe.URL)
			row["data_image"] = map[string]any{"file_bytes": 1 << 30, "cap_bytes": 8 << 30, "state_dir_bytes": 1 << 30}
			e.fake.addRow(row)
			st := remoteStatus(cid, e.userID, "primary", tc.ep)
			if tc.wantHeld {
				st.Held, st.HoldReason, st.HeldBy = true, tc.holdReason, tc.heldBy
			}
			e.fake.setStatusFor(cid, st)

			resp, body := e.computeStatus()
			cur := resp.CurrentComputer
			if cur.State != tc.wantState || cur.Epoch != tc.wantEpoch {
				t.Fatalf("remote %s current = state %q epoch %d, want %q/%d", tc.name, cur.State, cur.Epoch, tc.wantState, tc.wantEpoch)
			}
			if cur.ComputerID != cid || cur.DesktopID != "primary" || cur.LookupStatus != "ok" {
				t.Fatalf("identity changed: %+v", cur)
			}
			if cur.SiteID != "node-a" || cur.PlacementState != placement.StatePlaced || cur.PlacementEpoch != 7 || !cur.SiteObserved || cur.ObservationError != "" {
				t.Fatalf("placement fields = %+v", cur)
			}
			if cur.Held != tc.wantHeld || (tc.wantHeld && (cur.HoldReason != tc.holdReason || cur.HeldBy != tc.heldBy)) {
				t.Fatalf("hold fields = held %v reason %q by %q", cur.Held, cur.HoldReason, cur.HeldBy)
			}
			if len(resp.Computers) != 1 {
				t.Fatalf("computers = %d, want 1: %+v", len(resp.Computers), resp.Computers)
			}
			listed := resp.Computers[0]
			if listed.ComputerID != cid || listed.State != tc.wantState || listed.Epoch != tc.wantEpoch || listed.SiteID != "node-a" || listed.PlacementState != placement.StatePlaced || !listed.SiteObserved {
				t.Fatalf("computers[] = %+v", listed)
			}
			if tc.wantReach {
				if resp.Runtime == nil || !resp.Runtime.Reachable {
					t.Fatalf("remote active runtime = %+v, want reachable from site status", resp.Runtime)
				}
			} else if resp.Runtime != nil && resp.Runtime.Reachable {
				t.Fatalf("remote %s runtime falsly reachable: %+v", tc.name, resp.Runtime)
			}
			if resp.PersistentDisk != nil {
				t.Fatalf("remote %s reported stale home persistent_disk: %+v", tc.name, resp.PersistentDisk)
			}
			if e.probeHits.Load() != 0 {
				t.Fatalf("remote %s probed stale home ComputerURL %d times", tc.name, e.probeHits.Load())
			}
			if strings.Contains(body, "2065") {
				t.Fatalf("remote %s body leaked stale home epoch: %s", tc.name, body)
			}
			if tc.wantHeld && strings.Contains(body, "http") {
				t.Fatalf("compute status leaked URL: %s", body)
			}

			life, lifeBody := e.lifecycleStatus(cid)
			if life["state"] != tc.wantState || numberField(t, life, "realization_epoch") != float64(tc.wantEpoch) {
				t.Fatalf("lifecycle %s = %v", tc.name, life)
			}
			if life["site_id"] != "node-a" || life["placement_state"] != placement.StatePlaced || numberField(t, life, "placement_epoch") != 7 || life["site_observed"] != true {
				t.Fatalf("lifecycle placement %s = %v", tc.name, life)
			}
			if tc.wantHeld {
				if life["held"] != true || life["hold_reason"] != tc.holdReason || life["held_by"] != tc.heldBy {
					t.Fatalf("lifecycle held %s = %v", tc.name, life)
				}
			}
			statusCalls, _, wakeCalls := e.fake.stats()
			if statusCalls == 0 {
				t.Fatalf("combined status endpoint was not called")
			}
			if wakeCalls != 0 {
				t.Fatalf("status read woke a computer: wakeCalls=%d", wakeCalls)
			}
			for _, forbidden := range []string{e.userID, "vm-", "computer_url", "guest_address", "10.200", "dial tcp", "8443", "vmctl_url"} {
				if strings.Contains(body, forbidden) {
					t.Fatalf("compute status leaked %q in %s", forbidden, body)
				}
				if strings.Contains(lifeBody, forbidden) {
					t.Fatalf("lifecycle status leaked %q in %s", forbidden, lifeBody)
				}
			}
		})
	}
}

func TestComputeStatusSiteLocalHomeMappingUnchanged(t *testing.T) {
	t.Run("active", func(t *testing.T) {
		e := newProxyCSEnv(t)
		cid := "computer-local-active"
		e.fake.addRow(csRow(cid, e.userID, "primary", "active", 7, e.probe.URL))
		st := csBaseStatus(cid, e.userID, "primary")
		st.State, st.Epoch, st.OnHome, st.PlacementState, st.SiteID = "active", 7, true, placement.StatePlaced, "node-b"
		st.Observed = true
		e.fake.setStatusFor(cid, st)

		resp, body := e.computeStatus()
		if resp.CurrentComputer.State != "active" || resp.CurrentComputer.Epoch != 7 {
			t.Fatalf("local active = %+v, want active/7", resp.CurrentComputer)
		}
		if resp.CurrentComputer.SiteID != "" || resp.CurrentComputer.PlacementState != "" || resp.CurrentComputer.SiteObserved {
			t.Fatalf("home mapping gained placement fields: %+v", resp.CurrentComputer)
		}
		if e.probeHits.Load() == 0 || resp.Runtime == nil || !resp.Runtime.Reachable {
			t.Fatalf("local active did not probe runtime: hits=%d runtime=%+v", e.probeHits.Load(), resp.Runtime)
		}
		if strings.Contains(body, `"site_id"`) {
			t.Fatalf("home compute status added site_id: %s", body)
		}
		life, _ := e.lifecycleStatus(cid)
		if life["state"] != "active" || numberField(t, life, "realization_epoch") != 7 {
			t.Fatalf("local active lifecycle = %v", life)
		}
		if _, ok := life["site_id"]; ok {
			t.Fatalf("home lifecycle status added site_id: %v", life)
		}
	})
	t.Run("stopped", func(t *testing.T) {
		e := newProxyCSEnv(t)
		cid := "computer-local-stopped"
		e.fake.addRow(csRow(cid, e.userID, "primary", "stopped", 5, e.probe.URL))
		st := csBaseStatus(cid, e.userID, "primary")
		st.State, st.Epoch, st.OnHome, st.PlacementState, st.SiteID = "stopped", 5, true, placement.StatePlaced, "node-b"
		st.Observed = true
		e.fake.setStatusFor(cid, st)

		resp, _ := e.computeStatus()
		if resp.CurrentComputer.State != "stopped" || resp.CurrentComputer.Epoch != 5 {
			t.Fatalf("local stopped = %+v, want stopped/5", resp.CurrentComputer)
		}
		if resp.Runtime != nil {
			t.Fatalf("local stopped runtime = %+v, want nil", resp.Runtime)
		}
		if e.probeHits.Load() != 0 {
			t.Fatalf("local stopped probed runtime %d times", e.probeHits.Load())
		}
		life, _ := e.lifecycleStatus(cid)
		if life["state"] != "stopped" || numberField(t, life, "realization_epoch") != 5 {
			t.Fatalf("local stopped lifecycle = %v", life)
		}
	})
}

func TestComputeStatusSiteMovingRecoveringRemoved(t *testing.T) {
	for _, state := range []string{placement.StateMoving, placement.StateRecovering, placement.StateRemoved} {
		t.Run(state, func(t *testing.T) {
			e := newProxyCSEnv(t)
			cid := "computer-" + state
			e.fake.addRow(csRow(cid, e.userID, "primary", "stopped", 2065, e.probe.URL))
			st := csBaseStatus(cid, e.userID, "primary")
			st.State, st.Epoch = state, 0
			st.SiteID, st.PlacementState, st.PlacementEpoch = "node-a", state, 8
			e.fake.setStatusFor(cid, st)

			resp, body := e.computeStatus()
			cur := resp.CurrentComputer
			if cur.State != state || cur.Epoch != 0 || cur.SiteID != "node-a" || cur.PlacementState != state || cur.PlacementEpoch != 8 || cur.SiteObserved || cur.ObservationError != "" {
				t.Fatalf("%s compute current = %+v", state, cur)
			}
			if len(resp.Computers) != 1 || resp.Computers[0].State != state || resp.Computers[0].Epoch != 0 {
				t.Fatalf("%s computers[] = %+v", state, resp.Computers)
			}
			if e.probeHits.Load() != 0 || resp.PersistentDisk != nil || strings.Contains(body, "2065") {
				t.Fatalf("%s stale home fields/probe: hits=%d disk=%+v body=%s", state, e.probeHits.Load(), resp.PersistentDisk, body)
			}
			life, _ := e.lifecycleStatus(cid)
			if life["state"] != state || numberField(t, life, "realization_epoch") != 0 || life["placement_state"] != state || life["site_observed"] != false {
				t.Fatalf("%s lifecycle = %v", state, life)
			}
			if _, _, wakeCalls := e.fake.stats(); wakeCalls != 0 {
				t.Fatalf("%s status woke a computer: %d", state, wakeCalls)
			}
		})
	}
}

func TestComputeStatusSiteUnobservedAndUnknownAreUnknownWithSanitizedWarning(t *testing.T) {
	t.Run("unobserved timeout error sanitized", func(t *testing.T) {
		e := newProxyCSEnv(t)
		cid := "computer-unobserved"
		e.fake.addRow(csRow(cid, e.userID, "primary", "stopped", 2065, e.probe.URL))
		st := csBaseStatus(cid, e.userID, "primary")
		st.SiteID, st.PlacementState, st.PlacementEpoch = "node-a", placement.StatePlaced, 5
		st.Observed = false
		st.ObservationError = "dial tcp 10.200.0.9:8443: connect: connection refused"
		e.fake.setStatusFor(cid, st)

		resp, body := e.computeStatus()
		cur := resp.CurrentComputer
		if cur.State != "unknown" || cur.Epoch != 0 || cur.SiteObserved {
			t.Fatalf("unobserved current = %+v, want unknown/0", cur)
		}
		if cur.ObservationError != "site status observation unavailable" {
			t.Fatalf("observation_error = %q, want sanitized", cur.ObservationError)
		}
		if len(resp.Warnings) == 0 {
			t.Fatal("unobserved status had no sanitized warning")
		}
		if resp.Runtime != nil || resp.PersistentDisk != nil || e.probeHits.Load() != 0 {
			t.Fatalf("unobserved remote used stale home fields: runtime=%+v disk=%+v hits=%d", resp.Runtime, resp.PersistentDisk, e.probeHits.Load())
		}
		if len(resp.Computers) != 1 || resp.Computers[0].State != "unknown" || resp.Computers[0].Epoch != 0 || resp.Computers[0].ObservationError != cur.ObservationError {
			t.Fatalf("unobserved computers[] = %+v", resp.Computers)
		}
		life, lifeBody := e.lifecycleStatus(cid)
		if life["state"] != "unknown" || numberField(t, life, "realization_epoch") != 0 || life["site_observed"] != false || life["observation_error"] != cur.ObservationError {
			t.Fatalf("unobserved lifecycle = %v", life)
		}
		for _, forbidden := range []string{"10.200", "8443", "dial tcp", "2065", "connection refused"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("compute body leaked %q in %s", forbidden, body)
			}
			if strings.Contains(lifeBody, forbidden) {
				t.Fatalf("lifecycle body leaked %q in %s", forbidden, lifeBody)
			}
		}
	})
	t.Run("site cannot say", func(t *testing.T) {
		e := newProxyCSEnv(t)
		cid := "computer-unknown"
		e.fake.addRow(csRow(cid, e.userID, "primary", "stopped", 2065, e.probe.URL))
		st := remoteStatus(cid, e.userID, "primary", vmctl.EndpointStatus{
			Site: "node-a", Running: true, Unknown: true, UnknownWhy: "process table unreadable", BootEpoch: 2144,
		})
		e.fake.setStatusFor(cid, st)

		resp, _ := e.computeStatus()
		cur := resp.CurrentComputer
		if cur.State != "unknown" || cur.Epoch != 0 || !cur.SiteObserved || cur.ObservationError != "site cannot determine computer state" {
			t.Fatalf("unknown site status = %+v", cur)
		}
		if len(resp.Warnings) == 0 || resp.Runtime == nil || resp.Runtime.Reachable {
			t.Fatalf("unknown warning/runtime = warnings=%v runtime=%+v", resp.Warnings, resp.Runtime)
		}
		life, _ := e.lifecycleStatus(cid)
		if life["state"] != "unknown" || numberField(t, life, "realization_epoch") != 0 || life["observation_error"] != "site cannot determine computer state" {
			t.Fatalf("unknown lifecycle = %v", life)
		}
	})
}

func TestComputeStatusPlacementReadFailureIsUnknownNotHomeRow(t *testing.T) {
	e := newProxyCSEnv(t)
	cid := "computer-placement-unavailable"
	row := csRow(cid, e.userID, "primary", "active", 2065, e.probe.URL)
	row["data_image"] = map[string]any{"file_bytes": 1 << 30, "cap_bytes": 8 << 30, "state_dir_bytes": 1 << 30}
	e.fake.addRow(row)
	st := csBaseStatus(cid, e.userID, "primary")
	st.OnHome = false
	st.Observed = false
	st.State, st.Epoch = "", 0
	st.PlacementState, st.SiteID = "", ""
	st.ObservationError = "placement unavailable"
	e.fake.setStatusFor(cid, st)

	resp, body := e.computeStatus()
	cur := resp.CurrentComputer
	if cur.State != "unknown" || cur.Epoch != 0 || cur.SiteObserved {
		t.Fatalf("placement failure current = %+v, want unknown/0 unobserved", cur)
	}
	if cur.ObservationError != "placement unavailable" {
		t.Fatalf("observation_error = %q, want placement unavailable", cur.ObservationError)
	}
	warningFound := false
	for _, w := range resp.Warnings {
		if w == "placement unavailable" {
			warningFound = true
		}
	}
	if !warningFound {
		t.Fatalf("warnings = %v, want placement unavailable warning", resp.Warnings)
	}
	if resp.Runtime != nil || resp.PersistentDisk != nil || e.probeHits.Load() != 0 {
		t.Fatalf("placement failure used stale home fields: runtime=%+v disk=%+v hits=%d", resp.Runtime, resp.PersistentDisk, e.probeHits.Load())
	}
	if len(resp.Computers) != 1 || resp.Computers[0].State != "unknown" || resp.Computers[0].Epoch != 0 || resp.Computers[0].SiteObserved || resp.Computers[0].ObservationError != "placement unavailable" {
		t.Fatalf("placement failure computers[] = %+v", resp.Computers)
	}
	if strings.Contains(body, "2065") {
		t.Fatalf("placement failure body leaked stale home epoch: %s", body)
	}
	statusCalls, listCalls, wakeCalls := e.fake.stats()
	if statusCalls != 1 || listCalls != 0 || wakeCalls != 0 {
		t.Fatalf("combined status calls = status %d list %d wake %d, want 1/0/0 (no duplicate dial)", statusCalls, listCalls, wakeCalls)
	}

	life, lifeBody := e.lifecycleStatus(cid)
	if life["state"] != "unknown" || numberField(t, life, "realization_epoch") != 0 || life["site_observed"] != false || life["observation_error"] != "placement unavailable" {
		t.Fatalf("placement failure lifecycle = %v body=%s", life, lifeBody)
	}
	if strings.Contains(lifeBody, "2065") {
		t.Fatalf("placement failure lifecycle leaked stale home epoch: %s", lifeBody)
	}
	if e.probeHits.Load() != 0 {
		t.Fatalf("placement failure probed stale home URL %d times", e.probeHits.Load())
	}
}

func TestComputeStatusSiteIdentityMismatchFallsBackWithoutLeakingForeignState(t *testing.T) {
	for _, field := range []string{"computer_id", "desktop_id", "user_id"} {
		t.Run(field, func(t *testing.T) {
			e := newProxyCSEnv(t)
			cid := "computer-identity"
			e.fake.addRow(csRow(cid, e.userID, "primary", "stopped", 2065, e.probe.URL))
			ep := vmctl.EndpointStatus{Site: "node-a", Running: true, Healthy: true, BootEpoch: 99, RecordPhase: "running"}
			st := remoteStatus(cid, e.userID, "primary", ep)
			switch field {
			case "computer_id":
				st.ComputerID = "computer-foreign"
			case "desktop_id":
				st.DesktopID = "branch"
			case "user_id":
				st.UserID = "foreign-user"
			}
			e.fake.setStatusFor(cid, st)

			resp, body := e.computeStatus()
			cur := resp.CurrentComputer
			if cur.State != "stopped" || cur.Epoch != 2065 || cur.SiteID != "" || cur.PlacementState != "" {
				t.Fatalf("mismatched %s combined status was applied: %+v", field, cur)
			}
			if len(resp.Computers) != 1 || resp.Computers[0].State != "stopped" || resp.Computers[0].Epoch != 2065 {
				t.Fatalf("mismatched %s computers[] = %+v", field, resp.Computers)
			}
			if strings.Contains(body, "node-a") || strings.Contains(body, "computer-foreign") || strings.Contains(body, "foreign-user") || strings.Contains(body, "99") {
				t.Fatalf("mismatched %s leaked foreign data: %s", field, body)
			}
			life, lifeBody := e.lifecycleStatus(cid)
			if life["state"] != "stopped" || numberField(t, life, "realization_epoch") != 2065 {
				t.Fatalf("mismatched %s lifecycle = %v", field, life)
			}
			if strings.Contains(lifeBody, "node-a") || strings.Contains(lifeBody, "foreign-user") || strings.Contains(lifeBody, "computer-foreign") {
				t.Fatalf("mismatched %s lifecycle leaked foreign data: %s", field, lifeBody)
			}
		})
	}
}

func TestComputeStatusSiteAuthBoundariesRunBeforeCombinedStatus(t *testing.T) {
	e := newProxyCSEnv(t)
	e.fake.addRow(csRow("computer-a", e.userID, "primary", "active", 7, e.probe.URL))
	e.fake.addRow(csRow("computer-b", e.userID, "branch", "active", 8, e.probe.URL))
	// A key bound to computer-a cannot read computer-b's lifecycle status.
	_, boundKey, err := e.store.CreateComputerScopedAPIKey(context.Background(), e.userID, "bound a", []string{"admin"}, "computer-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := e.keyDo(http.MethodGet, "/api/computers/computer-b/lifecycle/status", "", boundKey)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bound key on another computer = %d body=%s", rec.Code, rec.Body.String())
	}
	if statusCalls, listCalls, wakeCalls := e.fake.stats(); statusCalls != 0 || listCalls != 0 || wakeCalls != 0 {
		t.Fatalf("denied request reached combined status before authority: status=%d list=%d wake=%d", statusCalls, listCalls, wakeCalls)
	}

	// Owner-wide key naming a foreign computer is denied by ownership authority
	// before the combined status route is called.
	e.fake.addRow(csRow("computer-foreign", "foreign-user", "primary", "active", 9, e.probe.URL))
	rec = e.keyDo(http.MethodGet, "/api/compute/status?computer_id=computer-foreign", "", e.adminKey)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign named compute status = %d body=%s", rec.Code, rec.Body.String())
	}
	if statusCalls, listCalls, _ := e.fake.stats(); statusCalls != 0 || listCalls != 0 {
		t.Fatalf("foreign compute status carried combined status call: status=%d list=%d", statusCalls, listCalls)
	}

	// Unauthenticated status reads are rejected before any lookup/status call.
	req := httptest.NewRequest(http.MethodGet, "/api/compute/status", nil)
	unauth := httptest.NewRecorder()
	e.h.HandleAPI(unauth, req)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated compute status = %d, want 401", unauth.Code)
	}
	if statusCalls, _, _ := e.fake.stats(); statusCalls != 0 {
		t.Fatalf("unauthenticated compute status called combined status %d times", statusCalls)
	}
}

func TestComputerLifecycleStatusSiteUsesRemoteObservedState(t *testing.T) {
	e := newProxyCSEnv(t)
	cid := "computer-lifecycle-remote"
	e.fake.addRow(csRow(cid, e.userID, "primary", "stopped", 2065, e.probe.URL))
	st := remoteStatus(cid, e.userID, "primary", vmctl.EndpointStatus{Site: "node-a", Running: true, Healthy: true, BootEpoch: 2144})
	st.Observed = true
	e.fake.setStatusFor(cid, st)

	life, body := e.lifecycleStatus(cid)
	if life["state"] != "active" || numberField(t, life, "realization_epoch") != 2144 {
		t.Fatalf("lifecycle remote status = %v body=%s", life, body)
	}
	if life["site_id"] != "node-a" || life["placement_state"] != placement.StatePlaced || numberField(t, life, "placement_epoch") != 7 || life["site_observed"] != true {
		t.Fatalf("lifecycle remote placement = %v", life)
	}
	if strings.Contains(body, "2065") {
		t.Fatalf("lifecycle remote status leaked stale home epoch: %s", body)
	}
	if e.probeHits.Load() != 0 {
		t.Fatalf("lifecycle status probed stale home URL %d times", e.probeHits.Load())
	}
	if _, _, wakeCalls := e.fake.stats(); wakeCalls != 0 {
		t.Fatalf("lifecycle status woke a computer: %d", wakeCalls)
	}
}

func TestComputeStatusSiteLegacy404DegradesToOwnershipRow(t *testing.T) {
	e := newProxyCSEnv(t)
	cid := "computer-legacy"
	e.fake.addRow(csRow(cid, e.userID, "primary", "active", 12, e.probe.URL))
	e.fake.notFoundOne = true
	e.fake.notFoundList = true

	resp, body := e.computeStatus()
	if resp.CurrentComputer.State != "active" || resp.CurrentComputer.Epoch != 12 || resp.CurrentComputer.SiteID != "" {
		t.Fatalf("legacy fallback current = %+v body=%s", resp.CurrentComputer, body)
	}
	life, _ := e.lifecycleStatus(cid)
	if life["state"] != "active" || numberField(t, life, "realization_epoch") != 12 {
		t.Fatalf("legacy fallback lifecycle = %v", life)
	}
}
