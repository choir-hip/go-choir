package vmctl

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/server"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
)

// Station S2a, the fence on the site (build plan I0.1, I0.4, I0.7.7, S2a
// failure cases 1-14). Nothing here boots a service: the four service routes
// answer a typed refusal in this build.

func fenceSnapshot(t *testing.T, f *siteFixture) string {
	t.Helper()
	f.ctl.hc.mu.Lock()
	raw, err := json.Marshal(f.ctl.hc.st)
	f.ctl.hc.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	_ = filepath.Walk(f.ctl.cfg.StateDir, func(p string, _ os.FileInfo, _ error) error {
		names = append(names, p)
		return nil
	})
	sort.Strings(names)
	return string(raw) + "|" + strings.Join(names, ",") + fmt.Sprintf("|boots=%d|reattach=%v", f.host.bootCount(), f.host.reattach)
}

// refusalCode reads the typed code of a site answer.
func refusalCode(body string) string {
	var r vmctlErrorResponse
	_ = json.Unmarshal([]byte(body), &r)
	return r.Code
}

const goodServiceStart = `{"launch":{"name":"probe","image_id":"abcdfghijklmnpqrsvwxyz0123456789","vcpu":1,"mem_mib":256,"disk_gib":1,"guest_port":8085,"reach":{}},"boot_epoch":1}`

// routeRequest builds a request for a table row naming vmID.
func routeRequest(r sc.SiteRoute, vmID string) (path, body string) {
	path = r.Pattern
	if r.Kind == sc.KindService {
		// A well-formed service request: the body names the service of the signed id.
		switch r.Op {
		case "service_status":
			return path + "?name=probe", ""
		case "service_start":
			return path, goodServiceStart
		case "service_restart":
			return path, `{"name":"probe","boot_epoch":1}`
		}
		return path, `{"name":"probe"}`
	}
	if r.Method == http.MethodGet || r.Method == http.MethodPut {
		path += "?vm_id=" + url.QueryEscape(vmID) + "&offset=0&length=10&size=10&image_epoch=1"
	}
	jid, _ := json.Marshal(vmID)
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		body = fmt.Sprintf(`{"vm_id":%s}`, jid)
	}
	if r.Op == "start" {
		body = fmt.Sprintf(`{"computer":{"computer_id":"c1","vm_id":%s},"placement_epoch":2,"site":"node-a","boot_epoch":1,"realization_id":"r","gateway_token":"g","computer_credential_envelope":"e"}`, jid)
	}
	if r.Op == "image_finish" {
		body = fmt.Sprintf(`{"vm_id":%s,"size":1,"sha256":"x"}`, jid)
	}
	switch r.Op {
	case "image_write_blocks":
		body = "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01x" // one record: offset 0, length 1
	case "quiesce":
		body = fmt.Sprintf(`{"vm_id":%s,"move_epoch":9}`, jid)
	case "stop_for_restart":
		body = fmt.Sprintf(`{"vm_id":%s,"boot_epoch":1}`, jid)
	case "reap_superseded":
		body = fmt.Sprintf(`{"vm_id":%s,"placement_site":"node-b","placement_epoch":2,"target_verified":true}`, jid)
	}
	return
}

// S2a 1: the table and the registered routes are the same set, both ways, and
// every row's operation is the operation its route verifies.
func TestFenceRouteTableIsTheRegisteredSet(t *testing.T) {
	f := newSiteFixture(t)
	var patterns []string
	m := &patternCollector{}
	f.ctl.RegisterSiteRoutes(m)
	patterns = m.patterns
	want := map[string]bool{siteforward.Prefix + "/": true}
	for _, r := range sc.SiteRoutes {
		want[r.Pattern] = true
	}
	got := map[string]bool{}
	for _, p := range patterns {
		got[p] = true
		if !want[p] {
			t.Errorf("registered pattern %s is not in the route table (a route without a kind)", p)
		}
	}
	for p := range want {
		if !got[p] {
			t.Errorf("route table row %s is not registered", p)
		}
	}
	if len(sc.SiteRoutes) != 21 {
		t.Fatalf("the table has %d rows, the contract has 21", len(sc.SiteRoutes))
	}
	// Each row: its own operation and a principal of its kind passes the
	// fence (it is not wrong_kind for the fence's reasons) and reaches the route.
	for _, r := range sc.SiteRoutes {
		id := "c1"
		if r.Kind == sc.KindService {
			id = "service:probe"
		}
		path, body := routeRequest(r, "vm1")
		if r.Kind == sc.KindService {
			path, body = routeRequest(r, "service-probe")
		}
		status, ans := f.call(r.Method, path, body, f.signed(r.Op, id, 2, "node-a", body))
		if strings.HasPrefix(ans, "404 page not found") || status == http.StatusMethodNotAllowed || status == http.StatusUnauthorized {
			t.Errorf("%s (%s %s) = %d %s: the route does not verify its own operation", r.Op, r.Method, r.Pattern, status, ans)
		}
		if r.Kind == sc.KindComputer && refusalCode(ans) == sc.CodeWrongKind {
			t.Errorf("computer route %s answered wrong_kind to a computer principal: %d %s", r.Op, status, ans)
		}
		if r.Kind == sc.KindService {
			// S2b: the route is real. This fixture's host has no service launch
			// path, so every service call is the typed 403 wrong_kind.
			if status != http.StatusForbidden || refusalCode(ans) != sc.CodeWrongKind || !strings.Contains(ans, "no service launch path") {
				t.Errorf("service route %s = %d %s, want the typed 403 wrong_kind \"no service launch path\"", r.Op, status, ans)
			}
		}
	}
}

type patternCollector struct{ patterns []string }

func (c *patternCollector) HandleFunc(p string, _ http.HandlerFunc) {
	c.patterns = append(c.patterns, p)
}

// S2a 2: a computer operation with a service principal, and a service
// operation with a computer principal, are wrong_kind on all 20 routes, in
// both directions, and change nothing.
func TestFenceWrongKindOnAllTwentyRoutesBothDirections(t *testing.T) {
	f := newSiteFixture(t)
	before := fenceSnapshot(t, f)
	for _, r := range sc.SiteRoutes {
		id := "service:probe"
		if r.Kind == sc.KindService {
			id = "c1"
		}
		for _, vm := range []string{"vm1", "service-probe"} {
			path, body := routeRequest(r, vm)
			status, ans := f.call(r.Method, path, body, f.signed(r.Op, id, 2, "node-a", body))
			if status != http.StatusForbidden || refusalCode(ans) != sc.CodeWrongKind {
				t.Errorf("%s with principal %q, vm %q = %d %s, want 403 wrong_kind", r.Op, id, vm, status, ans)
			}
		}
	}
	if after := fenceSnapshot(t, f); after != before {
		t.Fatalf("a wrong-kind refusal changed state:\nbefore %s\nafter  %s", before, after)
	}
	// Confusable forms of the service principal are not computers either:
	// "service:" is the form test, case-sensitive; the stricter id check
	// refuses the case variants where an id is consumed (CheckPrincipalVM).
	if err := sc.CheckPrincipalVM("Service:probe", "vm1"); err == nil {
		t.Fatal("a case variant of the service form passed as a computer id")
	}
}

// S2a 3 and 4: a mismatched (id, VM id) pair is principal_vm_mismatch on every
// computer route that carries a VM id and on every HostController method that
// reaches a VM directory, in both directions, and creates nothing.
func TestFenceMismatchedPairOnEveryRouteAndMethod(t *testing.T) {
	f := newSiteFixture(t)
	before := fenceSnapshot(t, f)
	for _, r := range sc.SiteRoutes {
		if r.Kind != sc.KindComputer || r.Op == "preflight" { // preflight reads no VM id: it binds and touches nothing
			continue
		}
		path, body := routeRequest(r, "service-probe")
		status, ans := f.call(r.Method, path, body, f.signed(r.Op, "c1", 2, "node-a", body))
		if status != http.StatusForbidden || refusalCode(ans) != sc.CodePrincipalVMMismatch {
			t.Errorf("%s with computer c1 and VM id service-probe = %d %s, want 403 principal_vm_mismatch", r.Op, status, ans)
		}
	}
	if after := fenceSnapshot(t, f); after != before {
		t.Fatalf("a mismatched pair changed state:\nbefore %s\nafter  %s", before, after)
	}

	hc := f.ctl.hc
	pairs := []struct{ vm, id string }{
		{"service-probe", "c1"}, {"vm1", "service:probe"}, {"service-other", "service:probe"},
		{"service-probe", "service:other"}, {"", "c1"}, {"vm1", ""}, {"vm1", "service:"}, {"service-a", "service:a"}, // the last is a bad name (one character)
	}
	calls := map[string]func(vm, id string) error{
		"Touch":   func(vm, id string) error { return hc.Touch(vm, id) },
		"Stop":    func(vm, id string) error { return hc.Stop(vm, id, 1) },
		"StopFor": func(vm, id string) error { return hc.StopForRestart(nil, vm, id, 1, 1, "", false) },
		"Quiesce": func(vm, id string) error { _, err := hc.QuiesceAndHold(nil, vm, id, 1, 2, false); return err },
		"Checksum": func(vm, id string) error {
			_, err := hc.Checksum(vm, id, 1)
			return err
		},
		"ReadChunk":   func(vm, id string) error { _, _, _, err := hc.ReadChunk(vm, id, 1, 0, 1); return err },
		"ReadLive":    func(vm, id string) error { _, _, _, err := hc.ReadChunkLive(vm, id, 1, 0, 1); return err },
		"Digests":     func(vm, id string) error { _, err := hc.BlockDigests(vm, id, 1, false, 1, 1, 0, 1, true); return err },
		"WriteBlocks": func(vm, id string) error { return hc.WriteBlocks(vm, id, 1, 1, nil) },
		"Received":    func(vm, id string) error { _, err := hc.Received(vm, id, 1, 1); return err },
		"WriteChunk":  func(vm, id string) error { return hc.WriteChunk(vm, id, 1, 1, 0, []byte("x"), false, 0) },
		"Finish":      func(vm, id string) error { return hc.Finish(vm, id, 1, 1, "x") },
		"Restore":     func(vm, id string) error { return hc.Restore(vm, id, 1, 1) },
		"Supersede":   func(vm, id string) error { return hc.Supersede(vm, id, 1) },
		"Start": func(vm, id string) error {
			return hc.Start(StartSpec{Computer: MoveComputer{ComputerID: id, VMID: vm}, PlacementEpoch: 1, BootEpoch: 1, Site: "node-a"}, func() (*VMInstanceInfo, error) {
				t.Errorf("a mismatched pair booted")
				return nil, nil
			})
		},
	}
	for name, call := range calls {
		for _, p := range pairs {
			err := call(p.vm, p.id)
			if err == nil {
				t.Errorf("%s(%q, %q) succeeded", name, p.vm, p.id)
				continue
			}
			if p.vm == "" || p.id == "" { // refused earlier, by the VM id check or by the principal check; any refusal is right
				continue
			}
			var he *hostError
			if !asHostError(err, &he) || he.Code != sc.CodePrincipalVMMismatch {
				t.Errorf("%s(%q, %q) = %v, want principal_vm_mismatch", name, p.vm, p.id, err)
			}
		}
	}
	if after := fenceSnapshot(t, f); after != before {
		t.Fatalf("a mismatched pair changed state:\nbefore %s\nafter  %s", before, after)
	}
}

func asHostError(err error, he **hostError) bool {
	h, ok := err.(*hostError)
	if ok {
		*he = h
	}
	return ok
}

// S2a 4, C30: a service cannot start a computer's VM id and the reverse, in
// both orders of first use; and only home's signature authorises a (computer,
// VM id) pair, bind's first binder wins.
func TestFenceBothOrdersOfFirstUseAndFirstBinderWins(t *testing.T) {
	// Order 1: the service principal uses its VM id first.
	f := newSiteFixture(t)
	if err := f.ctl.hc.Touch("service-probe", "service:probe"); err != nil {
		t.Fatalf("a service's own VM id was refused: %v", err)
	}
	for _, id := range []string{"c1", "service:other"} {
		if err := f.ctl.hc.Touch("service-probe", id); err == nil {
			t.Errorf("%q used the service VM id after the service", id)
		}
	}
	// A service principal on a computer VM id is a mismatch whoever used it.
	if err := f.ctl.hc.Touch("vm1", "c1"); err != nil {
		t.Fatal(err)
	}
	if err := f.ctl.hc.Touch("vm1", "service:probe"); err == nil {
		t.Error("a service principal used a computer VM id")
	}
	// Order 2: the computer tries the service VM id first, then the service.
	g := newSiteFixture(t)
	if err := g.ctl.hc.Touch("service-probe", "c1"); err == nil {
		t.Fatal("a computer used the service VM id")
	}
	if err := g.ctl.hc.Touch("service-probe", "service:probe"); err != nil {
		t.Fatalf("the refused computer left the service VM id unusable: %v", err)
	}
	// C30, documented narrowly: a computer instruction pairing id A with
	// computer VM id B is accepted because home signed it, and bind's first
	// binder wins for a second computer, in both orders.
	h := newSiteFixture(t)
	if err := h.ctl.hc.Touch("vm-b", "A"); err != nil {
		t.Fatalf("home-signed pair (A, vm-b) refused: %v", err)
	}
	if err := h.ctl.hc.Touch("vm-b", "B"); err == nil {
		t.Fatal("a second principal bound the same VM id")
	}
	if err := h.ctl.hc.Touch("vm-b", "A"); err != nil {
		t.Fatalf("the first binder was refused its own VM id: %v", err)
	}
	// Over HTTP: the pair is in the signed URI and the signed body hash. A VM id
	// altered after signing is refused as an unsigned request; a request signed
	// by any other key is refused; the pair signed by home is the only way.
	s := newSiteFixture(t)
	path := "/internal/site/status?vm_id=vm-b"
	if status, _ := s.call("GET", path, "", s.signed("status", "A", 1, "node-a", "")); status != http.StatusOK {
		t.Fatalf("the signed pair was refused: %d", status)
	}
	signedReq, _ := http.NewRequest("GET", s.srv.URL+path, nil)
	s.signed("status", "A", 1, "node-a", "")(signedReq)
	signedForB := func(r *http.Request) { r.Header = signedReq.Header.Clone() }
	if status, _ := s.call("GET", "/internal/site/status?vm_id=vm-other", "", signedForB); status != http.StatusUnauthorized {
		t.Errorf("a VM id changed after signing = %d, want 401", status)
	}
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	forger := NewInstructionSigner(otherPriv)
	if status, _ := s.call("GET", "/internal/site/status?vm_id=vm-x", "", func(r *http.Request) { _ = forger.Sign(r, "status", "A", 1, "node-a", nil) }); status != http.StatusUnauthorized {
		t.Errorf("a pair signed by another key = %d, want 401", status)
	}
	// A status read is read-only and does not bind the VM id. A signed
	// mutating operation binds it; after that a second computer's status is
	// refused.
	if status, _ := s.call("POST", "/internal/site/stop", `{"vm_id":"vm-b"}`, s.signed("stop", "A", 1, "node-a", `{"vm_id":"vm-b"}`)); status != http.StatusOK {
		t.Fatalf("the signed pair's first binding operation was refused: %d", status)
	}
	if status, _ := s.call("GET", path, "", s.signed("status", "B", 1, "node-a", "")); status != http.StatusForbidden {
		t.Errorf("a second computer on a bound VM id = %d, want 403", status)
	}
}

// S2a 5, 6, 7: signature, site, replay, window, unknown operation, on the
// service routes as on any.
func TestFenceServiceRoutesAreVerifiedLikeAnyInstruction(t *testing.T) {
	f := newSiteFixture(t)
	path, body := "/internal/site/service/start", goodServiceStart
	good := f.signed("service_start", "service:probe", 2, "node-a", body)
	if status, ans := f.call("POST", path, body, good); status != http.StatusForbidden || refusalCode(ans) != sc.CodeWrongKind {
		t.Fatalf("a signed service start = %d %s, want the typed refusal", status, ans)
	}
	// A replayed nonce.
	req, _ := http.NewRequest("POST", f.srv.URL+path, strings.NewReader(body))
	f.signed("service_start", "service:probe", 2, "node-a", body)(req)
	first, _ := http.DefaultClient.Do(req)
	first.Body.Close()
	replay, _ := http.NewRequest("POST", f.srv.URL+path, strings.NewReader(body))
	replay.Header = req.Header.Clone()
	if resp, _ := http.DefaultClient.Do(replay); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a replayed service instruction = %d, want 401", resp.StatusCode)
	}
	// Re-targeted to another site.
	if status, _ := f.call("POST", path, body, f.signed("service_start", "service:probe", 2, "node-c", body)); status != http.StatusForbidden {
		t.Errorf("a service instruction for another site = %d, want 403", status)
	}
	// Another operation's signature on a service route; the op, the id and the
	// body are each covered by the signature.
	if status, ans := f.call("POST", path, body, f.signed("service_stop", "service:probe", 2, "node-a", body)); status != http.StatusForbidden || !strings.Contains(ans, "another operation") || strings.Contains(ans, "not implemented") {
		t.Errorf("another service operation's signature = %d %s, want the op binding's 403 (not the handler's)", status, ans)
	}
	if status, _ := f.call("POST", path, `{"name":"evil"}`, f.signed("service_start", "service:probe", 2, "node-a", body)); status != http.StatusUnauthorized {
		t.Errorf("a tampered service body = %d, want 401", status)
	}
	// The id is inside the signature: a signed instruction cannot be altered
	// to another principal (it is one signed JSON); an unsigned id is no id.
	if status, _ := f.call("POST", path, body, nil); status != http.StatusUnauthorized {
		t.Errorf("an unsigned service request = %d, want 401", status)
	}
	// The window: an instruction issued before this site started (NotBefore)
	// and one outside its lifetime are refused on a service route as on any.
	f.ctl.cfg.Verifier.NotBefore = time.Now().Add(time.Hour)
	if status, ans := f.call("POST", path, body, f.signed("service_start", "service:probe", 2, "node-a", body)); status != http.StatusUnauthorized || refusalCode(ans) != CodeIssuedBeforeStart {
		t.Errorf("a service instruction issued before the site started = %d %s, want 401 issued_before_start", status, ans)
	}
	f.ctl.cfg.Verifier.NotBefore = time.Time{}
	f.ctl.cfg.Verifier.now = func() time.Time { return time.Now().Add(time.Hour) }
	if status, _ := f.call("POST", path, body, f.signed("service_start", "service:probe", 2, "node-a", body)); status != http.StatusUnauthorized {
		t.Errorf("an expired service instruction = %d, want 401", status)
	}
}

// S2a 6, 8: an operation not in the table is wrong_kind, and no handler ran;
// an operation deferred to a later station is neither in the table nor
// registered.
func TestFenceUnknownOperationIsRefusedBeforeAnyHandler(t *testing.T) {
	f := newSiteFixture(t)
	ran := false
	mux := http.NewServeMux()
	mux.HandleFunc("/x", f.ctl.handle("bogus_op", http.MethodPost, func(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) { ran = true }))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, id := range []string{"c1", "service:probe"} {
		req, _ := http.NewRequest("POST", srv.URL+"/x", strings.NewReader("{}"))
		_ = f.signer.Sign(req, "bogus_op", id, 1, "node-a", []byte("{}"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("an operation outside the table (%s) = %d, want 403", id, resp.StatusCode)
		}
		resp.Body.Close()
	}
	if ran {
		t.Fatal("a handler ran for an operation outside the table")
	}
	registered := map[string]bool{}
	for _, r := range sc.SiteRoutes {
		registered[r.Op] = true
	}
	for _, op := range []string{"service_quiesce", "service_checksum", "service_image_read", "service_image_write", "service_image_finish", "service_supersede", "service_restore"} {
		if registered[op] {
			t.Errorf("deferred operation %s is in the table", op)
		}
		if err := sc.CheckOpKind(op, "service:probe"); sc.CodeOf(err) != sc.CodeWrongKind {
			t.Errorf("deferred operation %s is not denied by default: %v", op, err)
		}
	}
	for _, p := range []string{"/internal/site/service/quiesce", "/internal/site/service/checksum", "/internal/site/service/image/read", "/internal/site/service/supersede"} {
		if status, _ := f.call("POST", p, "{}", f.signed("service_quiesce", "service:probe", 1, "node-a", "{}")); status != http.StatusNotFound {
			t.Errorf("%s = %d, want 404 (not registered)", p, status)
		}
	}
}

// S2a 8: the fence runs on a verified instruction, before the epoch rule and
// before any handler reads the computer or a VM id: a wrong-kind instruction
// at a stale epoch is wrong_kind, and it neither reads nor raises an epoch.
func TestFenceRunsBeforeTheEpochRuleAndRaisesNothing(t *testing.T) {
	f := newSiteFixture(t)
	if err := f.ctl.hc.raise("c1", 5); err != nil {
		t.Fatal(err)
	}
	before := fenceSnapshot(t, f)
	status, ans := f.call("POST", "/internal/site/service/stop", `{}`, f.signed("service_stop", "c1", 1, "node-a", `{}`))
	if status != http.StatusForbidden || refusalCode(ans) != sc.CodeWrongKind {
		t.Fatalf("= %d %s, want wrong_kind", status, ans)
	}
	status, ans = f.call("POST", "/internal/site/stop", `{"vm_id":"vm1"}`, f.signed("stop", "service:probe", 99, "node-a", `{"vm_id":"vm1"}`))
	if status != http.StatusForbidden || refusalCode(ans) != sc.CodeWrongKind {
		t.Fatalf("= %d %s, want wrong_kind", status, ans)
	}
	if fenceSnapshot(t, f) != before {
		t.Fatal("a refused instruction changed state (an epoch was raised or a VM id bound)")
	}
}

// S2a 9, 14: the kind of a record; an empty kind is a computer; an
// inconsistent record fails closed for that VM only.
func TestFenceRecordKind(t *testing.T) {
	cases := []struct {
		name    string
		id      string
		rec     siteVMRecord
		kind    string
		wantErr bool
	}{
		{"empty kind is a computer", "vm1", siteVMRecord{ComputerID: "c1", VMID: "vm1"}, sc.KindComputer, false},
		{"explicit computer", "vm1", siteVMRecord{ComputerID: "c1", VMID: "vm1", Kind: "computer"}, sc.KindComputer, false},
		{"service", "service-probe", siteVMRecord{ComputerID: "service:probe", VMID: "service-probe", Kind: "service"}, sc.KindService, false},
		{"empty kind under a service VM id", "service-probe", siteVMRecord{ComputerID: "service:probe", VMID: "service-probe"}, "", true},
		{"empty kind, computer id, service VM id", "service-probe", siteVMRecord{ComputerID: "c1", VMID: "service-probe"}, "", true},
		{"empty kind, service principal, computer VM id", "vm1", siteVMRecord{ComputerID: "service:probe", VMID: "vm1"}, "", true},
		{"computer kind under a service VM id", "service-probe", siteVMRecord{ComputerID: "c1", VMID: "service-probe", Kind: "computer"}, "", true},
		{"service kind, computer VM id", "vm1", siteVMRecord{ComputerID: "service:probe", VMID: "vm1", Kind: "service"}, "", true},
		{"service kind, other VM id", "service-other", siteVMRecord{ComputerID: "service:probe", VMID: "service-other", Kind: "service"}, "", true},
		{"service kind, computer principal", "service-probe", siteVMRecord{ComputerID: "c1", VMID: "service-probe", Kind: "service"}, "", true},
		{"record names another VM than its key", "vm1", siteVMRecord{ComputerID: "c1", VMID: "vm2"}, "", true},
		{"empty kind under an upper-case service VM id", "SERVICE-probe", siteVMRecord{ComputerID: "c1", VMID: "SERVICE-probe"}, "", true},
		{"unknown kind", "vm1", siteVMRecord{ComputerID: "c1", VMID: "vm1", Kind: "robot"}, "", true},
		{"case variant of the kind", "vm1", siteVMRecord{ComputerID: "c1", VMID: "vm1", Kind: "Service"}, "", true},
	}
	for _, c := range cases {
		kind, err := recordKind(c.id, &c.rec)
		if (err != nil) != c.wantErr || kind != c.kind {
			t.Errorf("%s: kind %q err %v", c.name, kind, err)
		}
	}
}

// S2a 9, 14 and the restart: the controller restarts with a service record and
// an inconsistent record on disk; it starts, computers are unaffected, the
// inconsistent VM fails closed alone, the service VM is adopted by nothing in
// this build and no computer route reaches either.
func TestFenceControllerRestartsWithServiceRecordsOnDisk(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	dir := t.TempDir()
	sf := filepath.Join(dir, ".site-instructions.json")
	state := siteState{
		Epochs:    map[string]int64{"c1": 1, "service:probe": 3},
		StopFloor: map[string]int64{},
		Bound:     map[string]string{"vm1": "c1", "service-probe": "service:probe", "service-bad": "c9"},
		VMs: map[string]*siteVMRecord{
			"vm1":           {ComputerID: "c1", VMID: "vm1", PlacementEpoch: 1, BootEpoch: 1, Phase: "running", HostURL: "http://10.0.0.2:8085"},
			"service-probe": {ComputerID: "service:probe", VMID: "service-probe", Kind: "service", PlacementEpoch: 3, BootEpoch: 1, Phase: "running", HostURL: "http://10.0.0.3:8080"},
			"service-bad":   {ComputerID: "c9", VMID: "service-bad", PlacementEpoch: 1, BootEpoch: 1, Phase: "running", HostURL: "http://10.0.0.4:8085"}, // empty kind, service VM id
		},
	}
	raw, _ := json.Marshal(state)
	if err := os.WriteFile(sf, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	host := newFakeSiteHost()
	host.orphans = map[string]bool{"vm1": true, "service-probe": true, "service-bad": true}
	ctl, err := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: dir, StateFile: sf, Verifier: NewInstructionVerifier(pub, "node-a"), Host: host,
		FreeDisk: func(string) (uint64, error) { return 1 << 40, nil }, FreeMemMiB: func() (int, error) { return 1 << 20, nil }})
	if err != nil {
		t.Fatalf("a service record on disk stopped the controller: %v", err)
	}
	lines := ctl.Reconcile()
	for _, id := range host.reattach {
		// S2b: the service record has no launch in it, so it is not adopted either.
		if id != "vm1" {
			t.Errorf("Reconcile re-adopted %q: only the computer may be", id)
		}
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "service-bad") || !strings.Contains(joined, "inconsistent") || !strings.Contains(joined, "service-probe") {
		t.Errorf("Reconcile did not say what it left alone: %q", joined)
	}
	// Computers are unaffected; the inconsistent VM fails closed alone.
	if err := ctl.hc.Touch("vm1", "c1"); err != nil {
		t.Errorf("the computer's VM id was refused after the restart: %v", err)
	}
	for _, id := range []string{"c9", "service:bad", "c1"} {
		err := ctl.hc.Touch("service-bad", id)
		if err == nil {
			t.Errorf("%q operated on a VM whose record is inconsistent", id)
		}
	}
	if err := ctl.hc.Touch("service-probe", "c1"); err == nil {
		t.Error("a computer reached a service's VM id")
	}
	// A consistent service record: a computer-kind caller is refused by the
	// record's kind even where the id form is the only thing checked.
	if err := ctl.hc.bind("service-probe", "service:probe"); err != nil {
		t.Errorf("the service principal was refused its own record: %v", err)
	}
	// The status of the service's VM id through a computer's principal says
	// nothing: the forward does not proxy to a service.
	// (the manager tracks both guests as running, so only the fence refuses)
	host.vms["service-probe"] = &VMInstanceInfo{State: "running", HostURL: "http://10.0.0.3:8080"}
	host.vms["service-bad"] = &VMInstanceInfo{State: "running", HostURL: "http://10.0.0.4:8085"}
	if _, err := ctl.hc.GuestFor("service:probe", 3); err == nil {
		t.Error("a forward reached a service principal")
	}
	if _, err := ctl.hc.GuestFor("c9", 1); err == nil {
		t.Error("a forward reached an inconsistent record")
	}
	// The record of the service survives a save by the controller.
	if err := ctl.hc.raise("c1", 2); err != nil {
		t.Fatal(err)
	}
	var saved siteState
	if err := readJSON(sf, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.VMs["service-probe"] == nil || saved.VMs["service-probe"].Kind != "service" {
		t.Errorf("the saved state lost the service record's kind: %+v", saved.VMs["service-probe"])
	}
	_ = priv
}

// The ordinary start of a computer (the registry's spawn) never reaches a
// service's VM id or principal, whatever the pair; Start never writes over a
// service's record; the image holds skip a service directory in any case.
func TestFenceOrdinaryStartRefusesEveryServicePair(t *testing.T) {
	f := newSiteFixture(t)
	hc := f.ctl.hc
	if end, err := hc.BeginOrdinaryStart("vm1", func() (string, int64, error) { return "c1", 1, nil }); err != nil {
		t.Fatalf("an ordinary computer start was refused: %v", err)
	} else {
		end()
	}
	// A service's own record is on disk; no ordinary start may touch it.
	hc.mu.Lock()
	hc.st.VMs["service-probe"] = &siteVMRecord{ComputerID: "service:probe", VMID: "service-probe", Kind: "service", PlacementEpoch: 1, BootEpoch: 1, Phase: "running"}
	hc.mu.Unlock()
	before := fenceSnapshot(t, f)
	for _, c := range []struct{ vm, id string }{
		{"service-probe", "service:probe"}, // the matching pair: refused whatever the pair
		{"service-probe", "c1"}, {"vm1", "service:probe"}, {"service-probe", ""},
		{"vm1", "Service:probe"}, {"SERVICE-probe", "c1"}, {"vm1", "service:"},
	} {
		end, err := hc.BeginOrdinaryStart(c.vm, func() (string, int64, error) { return c.id, 1, nil })
		if err == nil {
			end()
			t.Errorf("an ordinary start of (%q, %q) was admitted", c.vm, c.id)
		}
	}
	// Start itself: a service principal or VM id is refused outright and the
	// service's record is not rewritten as a computer's.
	for _, c := range []struct{ vm, id string }{{"service-probe", "service:probe"}, {"service-probe", "c1"}, {"vm1", "service:probe"}} {
		err := hc.Start(StartSpec{Computer: MoveComputer{ComputerID: c.id, VMID: c.vm}, PlacementEpoch: 2, BootEpoch: 2, Site: "node-a"}, func() (*VMInstanceInfo, error) {
			t.Errorf("a service pair booted through the computer start")
			return nil, nil
		})
		if err == nil {
			t.Errorf("Start(%q, %q) succeeded", c.vm, c.id)
		}
	}
	if after := fenceSnapshot(t, f); after != before {
		t.Fatalf("a refused ordinary start changed state:\nbefore %s\nafter  %s", before, after)
	}
	if rec := hc.st.VMs["service-probe"]; rec == nil || rec.Kind != "service" {
		t.Fatalf("the service's record was rewritten: %+v", rec)
	}
}

// HoldAll holds a computer's moved image and leaves a service's directory
// exactly as it found it, in any ASCII case of the prefix.
func TestFenceHoldAllSkipsServiceDirectories(t *testing.T) {
	f := newSiteFixture(t)
	root := f.ctl.cfg.StateDir
	mk := func(name string) string {
		d := filepath.Join(root, name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "data.img.moved-1"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return d
	}
	ctl, svc, svcUpper := mk("vm-control"), mk("service-probe"), mk("SERVICE-other")
	if err := f.ctl.hc.images.HoldAll(); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(ctl, "data.img")); err != nil || !st.IsDir() {
		t.Fatalf("HoldAll did not hold the control computer's name (the test would pass without a skip): %v", err)
	}
	for _, d := range []string{svc, svcUpper} {
		if _, err := os.Stat(filepath.Join(d, "data.img.moved-1")); err != nil {
			t.Errorf("HoldAll disturbed %s: %v", filepath.Base(d), err)
		}
		if _, err := os.Stat(filepath.Join(d, "data.img")); !os.IsNotExist(err) {
			t.Errorf("HoldAll created data.img in %s: %v", filepath.Base(d), err)
		}
		ents, _ := os.ReadDir(d)
		if len(ents) != 1 {
			t.Errorf("HoldAll changed the contents of %s: %d entries", filepath.Base(d), len(ents))
		}
	}
}

// vmDir is the one path resolver: any separator, an empty id, "." and ".."
// are refused in vmDir itself (filepath.Base("/") is "/", so "/" used to
// resolve to the state root).
func TestFenceVMDirRefusesSeparatorsAndDots(t *testing.T) {
	s := newImageStore(t.TempDir())
	for _, id := range []string{"/", "//", ".", "..", "", "a/b", "/abs", "../x", "vm1/", "vm1/..", "a/../b", "x/"} {
		if d, err := s.vmDir(id); err == nil {
			t.Errorf("vmDir(%q) = %q, want a refusal", id, d)
		}
	}
	for _, id := range []string{"vm1", "vm-abc", "a.b", "a\\b"} {
		if _, err := s.vmDir(id); err != nil {
			t.Errorf("vmDir(%q) refused: %v", id, err)
		}
	}
}

// S2a failure case: a hostile VM id is refused on every computer route that
// takes one, with the REAL request of that route (every required field kept),
// and the answer is vmDir's own refusal (400 "invalid VM id"), not a missing
// field or a fence code; nothing is created.
func TestFenceHostileVMIDs(t *testing.T) {
	f := newSiteFixture(t)
	before := fenceSnapshot(t, f)
	hostile := []string{
		"/", "//", ".", "..", "../x", "a/b", "/abs", ".hidden", "a\x00b", "a\nb", "a b", "\t",
		"service-../x", "service-a/b", "vm-" + strings.Repeat("a", 300), strings.Repeat("a", 129), "vm1/..", "vm1/",
	}
	for _, vm := range hostile {
		for _, r := range sc.SiteRoutes {
			if r.Kind != sc.KindComputer || r.Op == "preflight" { // preflight reads no VM id
				continue
			}
			path, body := routeRequest(r, vm)
			status, ans := f.call(r.Method, path, body, f.signed(r.Op, "c1", 2, "node-a", body))
			if status != http.StatusBadRequest || !strings.Contains(ans, "invalid VM id") {
				t.Errorf("%s with VM id %q = %d %s, want vmDir's 400 \"invalid VM id\"", r.Op, clipID(vm), status, ans)
			}
		}
		if err := f.ctl.hc.Touch(vm, "c1"); err == nil {
			t.Errorf("Touch(%q) succeeded", clipID(vm))
		}
		if err := f.ctl.hc.Touch(vm, "service:probe"); err == nil {
			t.Errorf("Touch(%q, service) succeeded", clipID(vm))
		}
	}
	if fenceSnapshot(t, f) != before {
		t.Fatalf("a hostile VM id changed state or created a path:\nbefore %s\nafter  %s", before, fenceSnapshot(t, f))
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(f.ctl.cfg.StateDir), "x")); err == nil {
		t.Fatal("a path outside the state directory was created")
	}
}

// I0.5: a computer's status carries its kind and the epoch the site obeys.
func TestFenceComputerStatusCarriesKindAndObeyedEpoch(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	body := startBody
	if status, ans := f.call("POST", "/internal/site/start", body, f.signed("start", "c1", 2, "node-a", body)); status != http.StatusOK {
		t.Fatalf("start = %d %s", status, ans)
	}
	var recs siteState
	f.ctl.hc.mu.Lock()
	recs = f.ctl.hc.st
	rec := recs.VMs["vm1"]
	f.ctl.hc.mu.Unlock()
	if rec == nil || rec.Kind != "computer" {
		t.Fatalf("the started record does not carry its kind: %+v", rec)
	}
	status, ans := f.call("GET", "/internal/site/status?vm_id=vm1", "", f.signed("status", "c1", 2, "node-a", ""))
	if status != http.StatusOK {
		t.Fatalf("status = %d %s", status, ans)
	}
	var st EndpointStatus
	if err := json.Unmarshal([]byte(ans), &st); err != nil {
		t.Fatal(err)
	}
	if st.Kind != "computer" || st.ObeyedEpoch != 2 || st.RunningImage != "" || st.LaunchDigest != "" {
		t.Errorf("status = kind %q obeyed %d running_image %q digest %q", st.Kind, st.ObeyedEpoch, st.RunningImage, st.LaunchDigest)
	}
}

func TestFenceVMIDLengthAndControlBytes(t *testing.T) {
	s := newImageStore(t.TempDir())
	for _, id := range []string{strings.Repeat("a", MaxVMIDBytes+1), "a\x00b", "a\x7fb", "a\x01"} {
		if _, err := s.vmDir(id); err == nil {
			t.Errorf("vmDir(%q) accepted", id)
		}
	}
	if _, err := s.vmDir(strings.Repeat("a", MaxVMIDBytes)); err != nil {
		t.Errorf("vmDir refused an id at the bound: %v", err)
	}
}

// Seat 2's four real-handler cases (round one of S2a), through the real routes
// and signatures, plus the typed order of a service request's checks.
func TestFenceRealHandlerCases(t *testing.T) {
	f := newSiteFixture(t)
	before := fenceSnapshot(t, f)
	type c struct {
		name, method, path, body, op, id, code string
		status                                 int
	}
	cases := []c{
		{"computer op with a service principal", "POST", "/internal/site/stop", `{"vm_id":"vm1"}`, "stop", "service:probe", sc.CodeWrongKind, 403},
		{"service op with a computer id", "POST", "/internal/site/service/stop", `{"name":"probe"}`, "service_stop", "computer-1", sc.CodeWrongKind, 403},
		{"start, id u_1, VM service-probe", "POST", "/internal/site/start", strings.NewReplacer(`"vm_id":"vm1"`, `"vm_id":"service-probe"`, `"c1"`, `"u_1"`).Replace(startBody), "start", "u_1", sc.CodePrincipalVMMismatch, 403},
		{"start, id u_1, VM SERVICE-probe (a lookalike)", "POST", "/internal/site/start", strings.NewReplacer(`"vm_id":"vm1"`, `"vm_id":"SERVICE-probe"`, `"c1"`, `"u_1"`).Replace(startBody), "start", "u_1", sc.CodePrincipalVMMismatch, 403},
		{"service_start, id service:probe, body name other", "POST", "/internal/site/service/start", strings.Replace(goodServiceStart, `"name":"probe"`, `"name":"other"`, 1), "service_start", "service:probe", sc.CodePrincipalVMMismatch, 403},
		{"service_stop, body name other", "POST", "/internal/site/service/stop", `{"name":"other"}`, "service_stop", "service:probe", sc.CodePrincipalVMMismatch, 403},
		{"service_restart, body name other", "POST", "/internal/site/service/restart", `{"name":"other","boot_epoch":1}`, "service_restart", "service:probe", sc.CodePrincipalVMMismatch, 403},
		{"service_status, name other", "GET", "/internal/site/service/status?name=other", "", "service_status", "service:probe", sc.CodePrincipalVMMismatch, 403},
		{"service_status, two names", "GET", "/internal/site/service/status?name=probe&name=probe", "", "service_status", "service:probe", sc.CodeInvalidLaunch, 400},
		{"service_status, a vm_id parameter", "GET", "/internal/site/service/status?name=probe&vm_id=vm1", "", "service_status", "service:probe", sc.CodeInvalidLaunch, 400},
		{"service_start, an unknown field", "POST", "/internal/site/service/start", `{"launch":{},"boot_epoch":1,"vm_id":"vm1"}`, "service_start", "service:probe", sc.CodeInvalidLaunch, 400},
		{"service_start, an invalid launch", "POST", "/internal/site/service/start", strings.Replace(goodServiceStart, `"vcpu":1`, `"vcpu":99`, 1), "service_start", "service:probe", sc.CodeInvalidLaunch, 400},
		{"service_start, well formed: no service launch path on this fixture's host", "POST", "/internal/site/service/start", goodServiceStart, "service_start", "service:probe", sc.CodeWrongKind, 403},
		{"a lookalike service principal on a computer route", "POST", "/internal/site/stop", `{"vm_id":"vm1"}`, "stop", "Service:probe", sc.CodeWrongKind, 403},
		{"a lookalike service principal on a service route", "POST", "/internal/site/service/stop", `{"name":"probe"}`, "service_stop", "Service:probe", sc.CodeWrongKind, 403},
	}
	for _, k := range cases {
		status, ans := f.call(k.method, k.path, k.body, f.signed(k.op, k.id, 2, "node-a", k.body))
		if status != k.status || refusalCode(ans) != k.code {
			t.Errorf("%s = %d %s, want %d %s", k.name, status, ans, k.status, k.code)
		}
	}
	if fenceSnapshot(t, f) != before {
		t.Fatal("a refused request changed state")
	}
}

// The case-variant VM id: the contract's computer rule is case-sensitive, so
// this layer refuses a computer VM id that begins "service-" in any ASCII case.
func TestFenceLookalikeServiceVMID(t *testing.T) {
	f := newSiteFixture(t)
	for _, vm := range []string{"SERVICE-x", "Service-probe", "sErViCe-a"} {
		if sc.CheckPrincipalVM("c1", vm) == nil {
			t.Logf("the contract passes %q for a computer; the site's fence must refuse it", vm)
		}
		for _, id := range []string{"c1", "u_1"} {
			err := f.ctl.hc.Touch(vm, id)
			var he *hostError
			if err == nil || !asHostError(err, &he) || he.Code != sc.CodePrincipalVMMismatch {
				t.Errorf("Touch(%q, %q) = %v, want principal_vm_mismatch", vm, id, err)
			}
		}
		if end, err := f.ctl.hc.BeginOrdinaryStart(vm, func() (string, int64, error) { return "c1", 1, nil }); err == nil {
			end()
			t.Errorf("an ordinary start of %q was admitted", vm)
		}
	}
	if err := f.ctl.hc.Touch("services-1", "c1"); err != nil {
		t.Errorf("an ordinary id that merely starts with 'services' was refused: %v", err)
	}
}

// newSiteFixtureWithState is newSiteFixture over a controller whose state file
// holds raw (loaded at construction).
func newSiteFixtureWithState(t *testing.T, raw []byte) *siteFixture {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	host := newFakeSiteHost()
	dir := t.TempDir()
	sf := filepath.Join(dir, ".site-instructions.json")
	if err := os.WriteFile(sf, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	ctl, err := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: dir, StateFile: sf, Verifier: NewInstructionVerifier(pub, "node-a"), Host: host,
		FreeDisk: func(string) (uint64, error) { return 1 << 40, nil }, FreeMemMiB: func() (int, error) { return 1 << 20, nil }})
	if err != nil {
		t.Fatal(err)
	}
	s := server.NewServer("site-test", "0")
	ctl.RegisterSiteRoutes(s)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return &siteFixture{t: t, host: host, ctl: ctl, srv: srv, signer: NewInstructionSigner(priv), pub: pub}
}

// A refused ordinary start changes nothing: a bad VM name is refused before the
// admission is even asked, so no admission is spent and no epoch is raised.
func TestFenceRefusedOrdinaryStartSpendsNothing(t *testing.T) {
	f := newSiteFixture(t)
	hc := f.ctl.hc
	before := fenceSnapshot(t, f)
	admitted := 0
	admit := func() (string, int64, error) { admitted++; return "c1", 7, nil }
	for _, vm := range []string{"a/b", "/", "..", ".h", "a b", "vm-\x01", strings.Repeat("a", 129), "service-probe", "SERVICE-x"} {
		if end, err := hc.BeginOrdinaryStart(vm, admit); err == nil {
			end()
			t.Errorf("an ordinary start of %q was admitted", clipID(vm))
		}
	}
	if admitted != 0 {
		t.Errorf("a refused name still asked the admission %d times", admitted)
	}
	// a service principal is learned from the admission and refused before any epoch is raised
	if end, err := hc.BeginOrdinaryStart("vm1", func() (string, int64, error) { return "service:probe", 9, nil }); err == nil {
		end()
		t.Error("a service principal was admitted")
	}
	if after := fenceSnapshot(t, f); after != before {
		t.Fatalf("a refused ordinary start changed state:\nbefore %s\nafter  %s", before, after)
	}
	if hc.StatusFor("vm1", "c1").ObeyedEpoch != 0 {
		t.Error("a refused ordinary start raised an epoch")
	}
	// the gate was released by the refusal: a legitimate start of the same VM
	// id still succeeds (a leaked registered start would wedge it)
	end, err := hc.BeginOrdinaryStart("vm1", func() (string, int64, error) { return "c1", 1, nil })
	if err != nil {
		t.Fatalf("a legitimate start after a refused one: %v", err)
	}
	end()
}
