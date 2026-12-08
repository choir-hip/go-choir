package vmctl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
)

// Failure list (written before the code).
//
// Route table: a site route registered by RegisterSiteRoutes that the table
// does not list, a table row marked registered-today that is not registered, a
// pattern or op listed twice, a service route that is registered before its
// station lands, the forward being listed as an instruction.
//
// Signed body: changing the image, the name, the reach, the id or the epoch of
// a signed service start body must make the existing verifier refuse it (body
// hash, signed op, or id).
//
// The fake endpoint: every typed refusal code of I0.3 that a site can answer
// has a case that names it, and the fake answers it; a computer id to any
// service call is wrong_kind and changes nothing.
//
// The fake store: a reload never bumps an epoch; a tombstone revives at the
// next epoch; OperatorStart is the only bump; a stale expected epoch is
// refused; the fourth restart in an hour is held and the hold is durable
// across a second call; a computer id is wrong_kind everywhere.

// landedStations is the set of stations whose routes RegisterSiteRoutes
// registers now. S2a adds "S2a", S2b adds "S2b" (and S8 never in slice 1).
var landedStations = map[string]bool{}

// registeredStations is the set of stations whose ROUTES are registered. S2a
// registers all four service routes as typed refusals although the table marks
// three of them "S2b"; that does not make S2b landed (landedStations).
var registeredStations = map[string]bool{"S2a": true, "S2b": true}

type recordingMux struct{ patterns map[string]http.HandlerFunc }

func (m *recordingMux) HandleFunc(p string, h http.HandlerFunc) {
	if m.patterns == nil {
		m.patterns = map[string]http.HandlerFunc{}
	}
	if _, dup := m.patterns[p]; dup {
		panic("registered twice: " + p)
	}
	m.patterns[p] = h
}

func TestSiteRouteTableMatchesTheRegisteredRoutes(t *testing.T) {
	var ctl SiteController
	mux := &recordingMux{}
	ctl.RegisterSiteRoutes(mux)

	want := map[string]sc.SiteRoute{}
	for _, r := range sc.SiteRoutes {
		if r.Station == "" || registeredStations[r.Station] {
			want[r.Pattern] = r
		}
	}
	var got, missing, extra []string
	for p := range mux.patterns {
		if strings.HasPrefix(p, "/internal/site/") && p != siteforward.Prefix+"/" {
			got = append(got, p)
			if _, ok := want[p]; !ok {
				extra = append(extra, p)
			}
		}
	}
	for p := range want {
		if _, ok := mux.patterns[p]; !ok {
			missing = append(missing, p)
		}
	}
	sort.Strings(got)
	if len(extra) != 0 || len(missing) != 0 {
		t.Errorf("registered but not in the table: %v; in the table as registered but not registered: %v", extra, missing)
	}
	// Exactly the forward prefix is registered besides: not an instruction.
	for p := range mux.patterns {
		if !strings.HasPrefix(p, "/internal/site/") && !strings.HasSuffix(p, "/") {
			t.Errorf("unexpected pattern %q", p)
		}
	}
	// The four service routes are in the table once each, as the plan says.
	count := map[string]int{}
	for _, r := range sc.SiteRoutes {
		if strings.HasPrefix(r.Pattern, "/internal/site/service/") {
			count[r.Pattern]++
		}
	}
	for _, p := range []string{"start", "status", "stop", "restart"} {
		if count["/internal/site/service/"+p] != 1 {
			t.Errorf("service route %s appears %d times", p, count["/internal/site/service/"+p])
		}
	}
	// The method of every registered route is the table's: a wrong method is 405.
	for p, h := range mux.patterns {
		r, ok := want[p]
		if !ok {
			continue
		}
		wrong := http.MethodDelete
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(wrong, p, nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s (%s): DELETE answered %d", p, r.Method, rec.Code)
		}
	}
}

func TestSignedServiceStartBodyIsBound(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer := NewInstructionSigner(priv)
	spec := sc.ServiceStartSpec{
		Launch:    sc.ServiceLaunch{Name: "probe", ImageID: caseImageProbe, VCPU: 1, MemMiB: 256, DiskGiB: 1, GuestPort: 8085},
		BootEpoch: 1,
	}
	body, _ := json.Marshal(spec)
	mk := func(op, id string, epoch int64, site string, b []byte) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/internal/site/service/start", bytes.NewReader(b))
		if err := signer.Sign(r, op, id, epoch, site, b); err != nil {
			t.Fatal(err)
		}
		return r
	}
	verify := func(r *http.Request, op string, b []byte) *InstructionError {
		_, err := NewInstructionVerifier(pub, "node-a").Verify(r, op, b)
		return err
	}
	if err := verify(mk("service_start", "service:probe", 2, "node-a", body), "service_start", body); err != nil {
		t.Fatalf("the good instruction: %v", err)
	}
	mutate := func(f func(*sc.ServiceStartSpec)) []byte {
		s := spec
		f(&s)
		b, _ := json.Marshal(s)
		return b
	}
	for why, other := range map[string][]byte{
		"image":   mutate(func(s *sc.ServiceStartSpec) { s.Launch.ImageID = caseImageSecond }),
		"name":    mutate(func(s *sc.ServiceStartSpec) { s.Launch.Name = "second" }),
		"reach":   mutate(func(s *sc.ServiceStartSpec) { s.Launch.Reach.DNS = true }),
		"boot":    mutate(func(s *sc.ServiceStartSpec) { s.BootEpoch = 2 }),
		"restart": mutate(func(s *sc.ServiceStartSpec) { s.Restart = true; s.ReplacesBootEpoch = 1 }),
		"vcpu":    mutate(func(s *sc.ServiceStartSpec) { s.Launch.VCPU = 2 }),
	} {
		// The signature covers the original body's hash; the changed body is refused.
		if err := verify(mk("service_start", "service:probe", 2, "node-a", body), "service_start", other); err == nil {
			t.Errorf("a changed %s was accepted under the old signature", why)
		}
	}
	// The placement epoch is the instruction's only: what the site reads is the
	// signed value, and a body cannot carry another.
	if in, err := NewInstructionVerifier(pub, "node-a").Verify(mk("service_start", "service:probe", 5, "node-a", body), "service_start", body); err != nil || in.PlacementEpoch != 5 {
		t.Errorf("the signed epoch: %+v %v", in, err)
	}
	// Op, id, site and a computer op replayed on the service route.
	if verify(mk("start", "service:probe", 2, "node-a", body), "service_start", body) == nil {
		t.Error("a computer op was accepted by the service route")
	}
	if verify(mk("service_start", "service:probe", 2, "node-b", body), "service_start", body) == nil {
		t.Error("another site's instruction was accepted")
	}
	// The id is signed but the verifier alone does not judge its form: the table
	// does (CheckOpKind), and it must refuse this pair.
	in, err := NewInstructionVerifier(pub, "node-a").Verify(mk("service_start", "computer-1", 2, "node-a", body), "service_start", body)
	if err != nil {
		t.Fatal(err)
	}
	if sc.CodeOf(sc.CheckOpKind("service_start", in.ComputerID)) != sc.CodeWrongKind {
		t.Error("a service op with a computer id must be wrong_kind")
	}
	if sc.CodeOf(spec.CheckInstruction(in.ComputerID)) != sc.CodeWrongKind {
		t.Error("the spec check must refuse a computer id")
	}
}

func TestFakeServiceEndpointAgainstTheSharedCases(t *testing.T) {
	for _, c := range ServiceEndpointCases() {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			cfg := ServiceCaseSite()
			if c.Tweak != nil {
				c.Tweak(&cfg)
			}
			ep := NewFakeServiceEndpoint(cfg)
			for _, msg := range RunServiceEndpointCase(context.Background(), ep, c) {
				t.Error(msg)
			}
		})
	}
}

func TestFakeServiceEndpointStatusAndBudgetView(t *testing.T) {
	ctx := context.Background()
	ep := NewFakeServiceEndpoint(ServiceCaseSite())
	spec := sc.ServiceStartSpec{Launch: sc.ServiceLaunch{Name: "probe", ImageID: caseImageProbe, VCPU: 1, MemMiB: 256, DiskGiB: 1, GuestPort: 8085}, BootEpoch: 1}
	if err := ep.Start(ctx, 1, spec); err != nil {
		t.Fatal(err)
	}
	st, err := ep.Status(ctx, "service:probe", 1)
	if err != nil || !st.Running || !st.Healthy || st.Kind != sc.KindService || st.RunningImage != caseImageProbe ||
		st.LaunchDigest != spec.Launch.Digest() || st.ObeyedEpoch != 1 || st.BootEpoch != 1 || st.StartedAtMove != 1 || st.CeilingImage != caseImageProbe {
		t.Fatalf("%+v %v", st, err)
	}
	if st.RunningRelease != "" || st.LaunchRelease != "" || st.GuestRelease != "" {
		t.Error("a service never reports the computer ring's release fields")
	}
	if st.Budget.MemMiBUsed != 256+sc.ServiceVMMOverheadMiB || st.Budget.DiskGiBUsed != 1 || st.Budget.MemMiBTotal != 1024 || st.Budget.DiskGiBTotal != 10 {
		t.Errorf("budget view %+v", st.Budget)
	}
	raw, _ := json.Marshal(st)
	var flat map[string]any
	_ = json.Unmarshal(raw, &flat)
	if flat["kind"] != "service" || flat["running_image"] != caseImageProbe || flat["budget"] == nil || flat["boot_epoch"] != float64(1) {
		t.Errorf("the status is not one flat object: %s", raw)
	}
	ep.Crash("probe")
	st, _ = ep.Status(ctx, "service:probe", 1)
	if st.Running || st.StoppedAt != 0 || st.BootEpoch != 1 || st.RunningImage != "" || st.LaunchDigest != "" {
		t.Errorf("after a crash: %+v (down, no floor, same boot epoch, no running image)", st)
	}
	if got := ep.Calls(); len(got) < 3 || !strings.HasPrefix(got[0], "start ") {
		t.Errorf("calls %v", got)
	}
}

// Every refusal the plan's state machine can answer is reachable through the
// shared cases at least once, and each Code* of I0.3 has an owner: a case or
// the home-side store.
func TestEveryI03CodeHasACase(t *testing.T) {
	covered := map[string]bool{sc.CodeSiteChangeRefused: true /* the store test */, sc.CodeKeptNotSupported: true /* the catalog test */, sc.CodeStoppedNotSupported: true /* the catalog test */, sc.CodePrincipalVMMismatch: true, /* the ids test */
		sc.CodeSecretMissing: true /* service_reach_r7_test.go: the fake site and the supervisor; the real host produces it in station W2, which adds its shared case */}
	for _, c := range ServiceEndpointCases() {
		for _, s := range c.Steps {
			if s.WantCode != "" {
				covered[s.WantCode] = true
			}
		}
	}
	for _, r := range sc.RefusalTable {
		if !covered[r.Code] {
			t.Errorf("no shared case, and no named owner, produces %s", r.Code)
		}
	}
}

func TestFakeServiceStore(t *testing.T) {
	ctx := context.Background()
	s := NewFakeServiceStore()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }

	p, created, err := s.EnsureService(ctx, "probe", "node-a")
	if err != nil || !created || p.Epoch != 1 || p.ComputerID != "service:probe" || p.State != "placed" || p.SiteID != "node-a" {
		t.Fatalf("%+v %v %v", p, created, err)
	}
	// A reload never bumps. Another site is refused, never a move.
	p2, created, err := s.EnsureService(ctx, "probe", "node-a")
	if err != nil || created || p2.Epoch != 1 {
		t.Fatalf("reload: %+v %v %v", p2, created, err)
	}
	if _, _, err := s.EnsureService(ctx, "probe", "node-b"); sc.CodeOf(err) != sc.CodeSiteChangeRefused {
		t.Errorf("a placed service at another site: %v", err)
	}
	// Removal tombstones and keeps the epoch; it reports whether it changed a row.
	if ch, err := s.RemoveService(ctx, "probe", 1); err != nil || !ch {
		t.Fatal(ch, err)
	}
	if ch, err := s.RemoveService(ctx, "probe", 1); err != nil || ch {
		t.Error("removing a tombstone changes nothing")
	}
	if ch, err := s.RemoveService(ctx, "never", 1); err != nil || ch {
		t.Error("removing an absent row changes nothing")
	}
	if list, _ := s.ListServices(ctx, false); len(list) != 0 {
		t.Errorf("the supervisor's list holds a tombstone: %+v", list)
	}
	all, _ := s.ListServices(ctx, true)
	if len(all) != 1 || all[0].State != "removed" || all[0].Epoch != 1 {
		t.Fatalf("tombstone: %+v", all)
	}
	// Revive only at the tombstone's own site, at the next epoch.
	if _, _, err := s.EnsureService(ctx, "probe", "node-b"); sc.CodeOf(err) != sc.CodeSiteChangeRefused {
		t.Errorf("a tombstone at another site: %v", err)
	}
	p4, created, err := s.EnsureService(ctx, "probe", "node-a")
	if err != nil || !created || p4.Epoch != 2 || p4.State != "placed" {
		t.Fatalf("revive: %+v %v %v", p4, created, err)
	}
	for bad, code := range map[string]string{"": sc.CodeInvalidLaunch, "Probe": sc.CodeInvalidLaunch, "service:probe": sc.CodeWrongKind, "service:": sc.CodeWrongKind, "../x": sc.CodeInvalidLaunch, "a/b": sc.CodeInvalidLaunch} {
		_, _, err := s.EnsureService(ctx, bad, "node-a")
		if sc.CodeOf(err) != code {
			t.Errorf("EnsureService(%q): %v, want %s", bad, err, code)
		}
		if _, err := s.RemoveService(ctx, bad, 1); sc.CodeOf(err) != code {
			t.Errorf("RemoveService(%q): %v, want %s", bad, err, code)
		}
		if _, err := s.ServiceState(ctx, bad); sc.CodeOf(err) != code {
			t.Errorf("ServiceState(%q): %v, want %s", bad, err, code)
		}
		if _, err := s.RecordServiceRestart(ctx, bad, now, time.Hour, 3); sc.CodeOf(err) != code {
			t.Errorf("RecordServiceRestart(%q): %v, want %s", bad, err, code)
		}
	}
	// The shared table holds a computer row too: no service method returns or
	// changes it, whatever its id looks like.
	s.AddComputerRowForTest(placement.Placement{ComputerID: "computer-1", SiteID: "node-a", Epoch: 4, State: placement.StatePlaced})
	s.AddComputerRowForTest(placement.Placement{ComputerID: "probe", SiteID: "node-a", Epoch: 9, State: placement.StatePlaced}) // a computer whose id is a service's NAME
	for _, includeRemoved := range []bool{false, true} {
		list, _ := s.ListServices(ctx, includeRemoved)
		for _, p := range list {
			if !sc.IsServiceID(p.ComputerID) {
				t.Errorf("ListServices returned a non-service row %+v", p)
			}
		}
	}
	if p5, _, err := s.EnsureService(ctx, "probe", "node-a"); err != nil || p5.ComputerID != "service:probe" || p5.Epoch != 2 {
		t.Errorf("a computer named like the service must not be the service: %+v %v", p5, err)
	}
	if _, err := s.RemoveService(ctx, "computer-1", 1); err != nil {
		t.Error(err)
	}
	if rows := s.ComputerRows(); len(rows) != 2 || rows[0].Epoch != 4 || rows[0].State != placement.StatePlaced || rows[1].Epoch != 9 {
		t.Errorf("a service call changed a computer row: %+v", rows)
	}

	// State: a missing row is zero; the bound; the hold derived and alarm-only fields.
	st, err := s.ServiceState(ctx, "probe")
	if err != nil || st.Name != "probe" || st.HeldAt != nil || len(st.Restarts) != 0 {
		t.Fatalf("%+v %v", st, err)
	}
	for i := 0; i < 3; i++ {
		held, err := s.RecordServiceRestart(ctx, "probe", now.Add(time.Duration(i)*time.Minute), time.Hour, 3)
		if err != nil || held {
			t.Fatalf("restart %d: held=%v %v", i+1, held, err)
		}
	}
	if held, _ := s.RecordServiceRestart(ctx, "probe", now.Add(10*time.Minute), time.Hour, 3); !held {
		t.Fatal("the fourth restart in the hour must be held")
	}
	st, _ = s.ServiceState(ctx, "probe")
	if st.HeldAt == nil || st.HeldReason == "" || len(st.Restarts) != 3 {
		t.Errorf("hold not recorded (and the refused restart must not be appended): %+v", st)
	}
	// The hold is derived: it lifts by itself once fewer than 3 are in the window,
	// and the next successful append clears the alarm fields.
	if !sc.HeldNow(st.Restarts, now.Add(10*time.Minute), time.Hour, 3) || sc.HeldNow(st.Restarts, now.Add(2*time.Hour), time.Hour, 3) {
		t.Error("HeldNow")
	}
	if held, _ := s.RecordServiceRestart(ctx, "probe", now.Add(2*time.Hour), time.Hour, 3); held {
		t.Error("after the window passed a restart is allowed again")
	}
	if st, _ = s.ServiceState(ctx, "probe"); st.HeldAt != nil || st.HeldReason != "" || len(st.Restarts) != 1 {
		t.Errorf("alarm fields not cleared by the append: %+v", st)
	}
	// A tombstone and a re-add keep the state: it is keyed by name.
	// (the row is at epoch 2 here: the revive above)
	if ch, err := s.RemoveService(ctx, "probe", 2); err != nil || !ch {
		t.Fatal(ch, err)
	}
	if _, _, err := s.EnsureService(ctx, "probe", "node-a"); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
		t.Errorf("the restart state must survive a tombstone and a re-add: %+v", st)
	}
}

// The table's operation names, methods and patterns are the controller's own:
// read from the source of RegisterSiteRoutes (mux.HandleFunc(pattern,
// s.handle(op, method, fn))), so a typo or a drift on either side fails here.
// S2a, which edits that function, keeps this test passing (registeredStations).
func TestSiteRoutesAreTheControllersOwnOperations(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "site_mode.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	methods := map[string]string{"MethodGet": http.MethodGet, "MethodPost": http.MethodPost, "MethodPut": http.MethodPut}
	lit := func(e ast.Expr) string {
		if b, ok := e.(*ast.BasicLit); ok {
			s, _ := strconv.Unquote(b.Value)
			return s
		}
		return ""
	}
	type triple struct{ op, method string }
	found := map[string]triple{}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "HandleFunc" {
			return true
		}
		inner, ok := call.Args[1].(*ast.CallExpr)
		if !ok || len(inner.Args) < 2 {
			return true
		}
		if is, ok := inner.Fun.(*ast.SelectorExpr); !ok || is.Sel.Name != "handle" {
			return true
		}
		m := ""
		if ms, ok := inner.Args[1].(*ast.SelectorExpr); ok {
			m = methods[ms.Sel.Name]
		}
		found[lit(call.Args[0])] = triple{lit(inner.Args[0]), m}
		return true
	})
	want := 0
	for _, r := range sc.SiteRoutes {
		if r.Station != "" && !registeredStations[r.Station] {
			continue
		}
		want++
		got, ok := found[r.Pattern]
		if !ok || got.op != r.Op || got.method != r.Method {
			t.Errorf("route %s: the table says op %q %s, the controller registers %+v (found=%v)", r.Pattern, r.Op, r.Method, got, ok)
		}
	}
	if len(found) != want {
		t.Errorf("the controller registers %d instructed routes, the table lists %d", len(found), want)
	}
}

// RemoveService is a compare and swap on the epoch the caller observed: a stale
// read of a row that was since revived tombstones nothing.
func TestFakeStoreRemoveServiceIsConditionalOnTheObservedEpoch(t *testing.T) {
	s := NewFakeServiceStore()
	ctx := context.Background()
	s.EnsureService(ctx, "probe", "node-a")
	if ch, _ := s.RemoveService(ctx, "probe", 7); ch {
		t.Fatal("another epoch must not tombstone")
	}
	if ch, _ := s.RemoveService(ctx, "probe", 1); !ch {
		t.Fatal("the observed epoch tombstones")
	}
	p, _, _ := s.EnsureService(ctx, "probe", "node-a") // revived at 2
	if ch, _ := s.RemoveService(ctx, "probe", 1); ch {
		t.Fatal("a stale epoch must not tombstone the revived row")
	}
	if rows, _ := s.ListServices(ctx, false); len(rows) != 1 || rows[0].Epoch != p.Epoch || p.Epoch != 2 {
		t.Fatalf("%+v", rows)
	}
}
