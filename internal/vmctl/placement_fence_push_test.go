package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station P2 review round 1, vmctl's side. Failure list, before the code:
//  1. every credential vmctl mints for a start carries the epoch and the site
//     of the placement it admitted, from the same gate that guards the spawn;
//     a placement that does not admit a start here (another site, removed,
//     recovering, no row, an unreadable database) mints and requests nothing;
//  2. the mover's function refuses to bump an epoch unless every home service
//     reports the fence active, then bumps, pushes the new epoch to the
//     gateway and waits for its acknowledgement; a missing or short
//     acknowledgement is an error the move must not continue past, and the
//     push is idempotent and monotonic.

type mintRecorder struct {
	mu    sync.Mutex
	calls []http.Header
}

func (m *mintRecorder) handler(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.calls = append(m.calls, r.Header.Clone())
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func (m *mintRecorder) count() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.calls) }
func (m *mintRecorder) last() http.Header {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls[len(m.calls)-1]
}

func TestMintedCredentialsCarryTheAdmittedEpochAndSite(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	const computerID = "computer-mint-a"
	if _, _, err := f.store.Ensure(ctx, computerID, placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	gw, corpusd := &mintRecorder{}, &mintRecorder{}
	gwSrv := httptest.NewServer(gw.handler(http.StatusCreated, `{"raw_token":"vm-a:tok"}`))
	defer gwSrv.Close()
	cdSrv := httptest.NewServer(corpusd.handler(http.StatusCreated, `{"envelope":{"version":1}}`))
	defer cdSrv.Close()
	f.reg.SetGatewayURL(gwSrv.URL)
	f.reg.SetCorpusdURL(cdSrv.URL)

	if token := f.reg.issueGatewayTokenForComputer("vm-a", computerID); token == "" {
		t.Fatal("no gateway token for an admitted computer")
	}
	if env := f.reg.issueComputerCredentialEnvelope(computerID, "vm-a-epoch-1", 1); env == "" {
		t.Fatal("no envelope for an admitted computer")
	}
	for name, h := range map[string]http.Header{"gateway": gw.last(), "corpusd": corpusd.last()} {
		if h.Get(placement.HeaderAdmittedEpoch) != "1" || h.Get(placement.HeaderAdmittedSite) != placement.DefaultHomeSiteID {
			t.Fatalf("%s request admission = %q %q, want 1 node-b", name, h.Get(placement.HeaderAdmittedEpoch), h.Get(placement.HeaderAdmittedSite))
		}
	}

	// The placer moves it: epoch 2 on node-a. This host (node-b) no longer
	// admits a start, so it mints nothing and asks for nothing.
	if _, err := f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Move(ctx, computerID, 1, "node-a", placement.StatePlaced, "", "test"); err != nil {
		t.Fatal(err)
	}
	g0, c0 := gw.count(), corpusd.count()
	if token := f.reg.issueGatewayTokenForComputer("vm-a", computerID); token != "" {
		t.Fatalf("the old host minted a gateway token: %q", token)
	}
	if env := f.reg.issueComputerCredentialEnvelope(computerID, "vm-a-epoch-2", 2); env != "" {
		t.Fatalf("the old host minted an envelope")
	}
	if gw.count() != g0 || corpusd.count() != c0 {
		t.Fatal("the old host sent a mint request for a computer placed elsewhere")
	}
}

func TestMintsRefusedForRemovedRecoveringNoRowAndAnUnreadableDatabase(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	rec := &mintRecorder{}
	srv := httptest.NewServer(rec.handler(http.StatusCreated, `{"raw_token":"x:y","envelope":{"version":1}}`))
	defer srv.Close()
	f.reg.SetGatewayURL(srv.URL)
	f.reg.SetCorpusdURL(srv.URL)
	if token := f.reg.issueGatewayTokenForComputer("vm-x", "computer-no-row"); token != "" {
		t.Fatalf("minted for a computer with no placement row")
	}
	if _, _, err := f.store.Ensure(ctx, "computer-rec", placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	// Only the mover writes recovering (Rollback, Reclaim); the test makes the row by hand.
	if _, err := f.db.ExecContext(ctx, `UPDATE placements SET state='recovering', stuck='abandoning@test', epoch=epoch+1 WHERE computer_id='computer-rec'`); err != nil {
		t.Fatal(err)
	}
	if token := f.reg.issueGatewayTokenForComputer("vm-x", "computer-rec"); token != "" {
		t.Fatal("minted for a recovering placement")
	}
	if _, _, err := f.store.Ensure(ctx, "computer-gone", placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Remove(ctx, "computer-gone"); err != nil {
		t.Fatal(err)
	}
	if env := f.reg.issueComputerCredentialEnvelope("computer-gone", "r", 1); env != "" {
		t.Fatal("minted for a removed computer")
	}
	setPlacementRetryWindow(t, 50*1000*1000)
	_ = f.db.Close()
	if token := f.reg.issueGatewayTokenForComputer("vm-x", "computer-rec"); token != "" {
		t.Fatal("minted with the control database unreadable")
	}
	if rec.count() != 0 {
		t.Fatalf("%d mint requests were sent for computers that do not admit a start here", rec.count())
	}
}

// With no gate (development) nothing is admitted and the request carries none.
func TestMintWithNoGateCarriesNoAdmission(t *testing.T) {
	rec := &mintRecorder{}
	srv := httptest.NewServer(rec.handler(http.StatusCreated, `{"raw_token":"x:y"}`))
	defer srv.Close()
	reg := NewOwnershipRegistry("http://127.0.0.1:8085")
	reg.SetGatewayURL(srv.URL)
	if reg.issueGatewayTokenForComputer("vm", "computer-dev") == "" {
		t.Fatal("no token")
	}
	if rec.last().Get(placement.HeaderAdmittedEpoch) != "" {
		t.Fatal("an admission without a gate")
	}
}

// --- the mover's side ---

type fakeHome struct {
	mu          sync.Mutex
	gatewayFlag bool
	corpusdFlag bool
	pushes      []map[string]any
	unbound     int
	ackEpoch    int64 // what the gateway acknowledges; 0 echoes the pushed epoch
	pushStatus  int
}

func (h *fakeHome) gatewayHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"placement_fence": map[string]any{"active": h.gatewayFlag, "loaded": h.gatewayFlag, "unbound_identities": h.unbound}})
	})
	mux.HandleFunc("/provider/v1/placement/fence", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		h.pushes = append(h.pushes, body)
		if h.pushStatus != 0 {
			w.WriteHeader(h.pushStatus)
			return
		}
		ack := h.ackEpoch
		if ack == 0 {
			ack = int64(body["epoch"].(float64))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"computer_id": body["computer_id"], "epoch": ack})
	})
	return mux
}

func (h *fakeHome) corpusdHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"placement_fence": map[string]any{"active": h.corpusdFlag, "cache": "none"}})
	})
}

func newFenceClient(t *testing.T) (*FenceClient, *fakeHome) {
	t.Helper()
	home := &fakeHome{gatewayFlag: true, corpusdFlag: true}
	gw := httptest.NewServer(home.gatewayHandler())
	cd := httptest.NewServer(home.corpusdHandler())
	t.Cleanup(func() { gw.Close(); cd.Close() })
	return &FenceClient{GatewayURL: gw.URL, CorpusdURL: cd.URL}, home
}

func TestBumpEpochFencedBumpsPushesAndWaitsForTheAck(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	client, home := newFenceClient(t)
	if _, _, err := f.store.Ensure(ctx, "computer-m", placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)
	p, err := BumpEpochFenced(ctx, f.store, client, "computer-m", 1, "node-a", placement.StateMoving, "node-a", "test")
	if err != nil || p.Epoch != 2 {
		t.Fatalf("bump = %+v, %v", p, err)
	}
	if len(home.pushes) != 1 || home.pushes[0]["computer_id"] != "computer-m" || home.pushes[0]["epoch"] != float64(2) {
		t.Fatalf("pushes = %v, want one push of epoch 2", home.pushes)
	}
}

func TestBumpEpochFencedRefusesWhileAnyHomeServiceIsNotFenced(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.Ensure(ctx, "computer-m", placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*fakeHome){
		"the gateway has not loaded":        func(h *fakeHome) { h.gatewayFlag = false },
		"corpusd reports no fence":          func(h *fakeHome) { h.corpusdFlag = false },
		"a live identity names no computer": func(h *fakeHome) { h.unbound = 1 },
	} {
		client, home := newFenceClient(t)
		mutate(home)
		_, err := BumpEpochFenced(ctx, f.store, client, "computer-m", 1, placement.DefaultHomeSiteID, placement.StateMoving, "", "t")
		if !errors.Is(err, ErrFenceNotReady) {
			t.Fatalf("%s: %v, want ErrFenceNotReady", name, err)
		}
		if p, _ := f.store.Get(ctx, "computer-m"); p.Epoch != 1 {
			t.Fatalf("%s: the epoch moved to %d although the fence is not active", name, p.Epoch)
		}
		if len(home.pushes) != 0 {
			t.Fatalf("%s: pushed", name)
		}
	}
	// An unreachable service is not ready either.
	client := &FenceClient{GatewayURL: "http://127.0.0.1:1", CorpusdURL: "http://127.0.0.1:1"}
	if _, err := BumpEpochFenced(ctx, f.store, client, "computer-m", 1, placement.DefaultHomeSiteID, placement.StateMoving, "", "t"); !errors.Is(err, ErrFenceNotReady) {
		t.Fatalf("unreachable: %v", err)
	}
}

func TestFenceAndAwaitAckErrors(t *testing.T) {
	ctx := context.Background()
	client, home := newFenceClient(t)
	p := placement.Placement{ComputerID: "c", SiteID: "node-a", Epoch: 3, State: placement.StateMoving}
	home.pushStatus = http.StatusServiceUnavailable
	if err := client.FenceAndAwaitAck(ctx, p); !errors.Is(err, ErrFenceNotAcknowledged) {
		t.Fatalf("a 503 from the gateway: %v", err)
	}
	home.pushStatus = 0
	home.ackEpoch = 2 // acknowledges an older epoch
	if err := client.FenceAndAwaitAck(ctx, p); !errors.Is(err, ErrFenceNotAcknowledged) {
		t.Fatalf("a short acknowledgement: %v", err)
	}
	home.ackEpoch = 0
	if err := client.FenceAndAwaitAck(ctx, p); err != nil {
		t.Fatalf("an acknowledged push: %v", err)
	}
	// Idempotent: the same push again acknowledges again.
	if err := client.FenceAndAwaitAck(ctx, p); err != nil {
		t.Fatal(err)
	}
	dead := &FenceClient{GatewayURL: "http://127.0.0.1:1"}
	if err := dead.FenceAndAwaitAck(ctx, p); !errors.Is(err, ErrFenceNotAcknowledged) {
		t.Fatalf("an unreachable gateway: %v", err)
	}
	if !strings.Contains(ErrFenceNotAcknowledged.Error(), "must not continue") {
		t.Fatal("the error does not tell the mover to stop")
	}
}

// One predicate everywhere: the gate (every cold boot, deploy refresh,
// recover and wake, through spawnClaimed), vmctl's credential admission and
// home's mint check say the same thing for every state and site, and a
// computer that is simply placed at epoch 1 on this host is never refused by
// any of them (TestPlacementDeployRefreshChangesNoPlacement,
// TestPlacementNamingAnotherSiteRefusesBootWakeAndRefresh and
// TestPlacementEveryVMStartIsGatedOrPlacedFirst hold the operations).
func TestStartPredicateIsTheSameForTheGateTheAdmissionAndHome(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)
	for i, tc := range []struct{ site, state string }{
		{placement.DefaultHomeSiteID, placement.StatePlaced},
		{placement.DefaultHomeSiteID, placement.StateMoving},
		{placement.DefaultHomeSiteID, placement.StateRecovering},
		{"node-a", placement.StatePlaced},
		{"node-a", placement.StateMoving},
		{"node-a", placement.StateRecovering},
	} {
		id := fmt.Sprintf("computer-pred-%d", i)
		if _, _, err := f.store.Ensure(ctx, id, placement.DefaultHomeSiteID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.ExecContext(ctx, `UPDATE placements SET site_id=$2, state=$3, stuck=$4 WHERE computer_id=$1`, id, tc.site, tc.state, map[bool]string{true: "abandoning@test"}[tc.state == placement.StateRecovering]); err != nil {
			t.Fatal(err)
		}
		p, _ := f.store.Get(ctx, id)
		want := placement.CheckStart(p, placement.DefaultHomeSiteID)
		_, gateErr := f.gate.Admit(ctx, id)
		adm, admErr := f.reg.admissionFor(id)
		if (want == nil) != (gateErr == nil) || (want == nil) != (admErr == nil) {
			t.Fatalf("%s on %s: CheckStart=%v gate=%v admissionFor=%v", tc.state, tc.site, want, gateErr, admErr)
		}
		if want == nil {
			if !adm.Present || adm.Epoch != p.Epoch || adm.Site != placement.DefaultHomeSiteID {
				t.Fatalf("admission = %+v for %+v", adm, p)
			}
			if err := placement.CheckAdmission(p, true, adm); err != nil {
				t.Fatalf("home refuses what vmctl admitted: %v", err)
			}
			// An old vmctl, with no admission, is served at epoch 1 when placed.
			if tc.state == placement.StatePlaced {
				if err := placement.CheckAdmission(p, true, placement.Admission{}); err != nil {
					t.Fatalf("a placed epoch-1 computer refused with no admission: %v", err)
				}
			}
		}
	}
}

// The way back of a move: the row still names the site the computer leaves
// (site_id), says moving, and names home as the target. Home's start inside the
// mover's window is admitted, and the admission it sends to the gateway and to
// corpusd must name HOME, the site the start happens on: they check it with the
// same predicate (CheckAdmission), which refuses the source's name. It named
// the source on the first real move back (2026-12-05) and both refused, so home
// could not start a computer that had come home.
func TestTheAdmissionOfAStartOfAComputerMovingHomeNamesHome(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	if _, err := f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	const id = "computer-coming-home"
	if _, _, err := f.store.Ensure(ctx, id, placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(ctx, `UPDATE placements SET site_id='node-a', state='moving', target_site_id=$2, epoch=4 WHERE computer_id=$1`, id, placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	p, err := f.store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := placement.CheckStart(p, placement.DefaultHomeSiteID); err != nil {
		t.Fatalf("the predicate itself refuses a start on the target: %v", err)
	}
	// Outside the mover's window nothing starts it here, with the image rule
	// installed (so the refusal is the window's) ...
	f.reg.SetMoveStartVerifier(func(string, int64, string) error { return nil })
	if _, err := f.reg.admissionFor(id); err == nil || !strings.Contains(err.Error(), "only the move starts it here") {
		t.Fatalf("outside the mover's window: %v", err)
	}
	// ... and a window for another epoch is not this move's.
	stale := f.reg.AllowMoveStart(id, 3, "sha", 0)
	if _, err := f.reg.admissionFor(id); err == nil {
		t.Fatal("a window for epoch 3 admitted a start at epoch 4")
	}
	stale()
	release := f.reg.AllowMoveStart(id, 4, "sha", 0)
	defer func() {
		release()
		if _, err := f.reg.admissionFor(id); err == nil {
			t.Fatal("the start is still admitted after the window closed")
		}
	}()
	adm, err := f.reg.admissionFor(id)
	if err != nil {
		t.Fatalf("admissionFor inside the mover's window: %v", err)
	}
	if !adm.Present || adm.Epoch != 4 || adm.Site != placement.DefaultHomeSiteID {
		t.Fatalf("admission = %+v, want epoch 4 on %s (the row: site %s, target %s)", adm, placement.DefaultHomeSiteID, p.SiteID, p.TargetSiteID)
	}
	if err := placement.CheckAdmission(p, true, adm); err != nil {
		t.Fatalf("home's issuers refuse what vmctl admitted: %v", err)
	}
	// The issuers still refuse the source's name for the same row, and home
	// admits nothing for a computer moving away from it.
	if err := placement.CheckAdmission(p, true, placement.Admission{Present: true, Epoch: 4, Site: "node-a"}); err == nil {
		t.Fatal("the issuers accept an admission naming the source of a moving row")
	}
	const away = "computer-going-away"
	if _, _, err := f.store.Ensure(ctx, away, placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(ctx, `UPDATE placements SET state='moving', target_site_id='node-a', epoch=2 WHERE computer_id=$1`, away); err != nil {
		t.Fatal(err)
	}
	leave := f.reg.AllowMoveStart(away, 2, "sha", 0)
	defer leave()
	if adm, err := f.reg.admissionFor(away); err == nil {
		t.Fatalf("home admitted a start of a computer moving away from it: %+v", adm)
	}
}
