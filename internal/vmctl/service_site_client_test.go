package vmctl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	mrand "math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Failure list (S5a1 site client, written before the code).
//
//  1. Each of the four calls is a signed instruction the REAL verifier accepts:
//     the signed op is the kind (service_start, service_status, service_stop,
//     service_restart), the principal is service:<name>, the epoch and the site
//     are the call's, the method and path are the contract's route table's, and
//     the body hash covers the body.
//  2. The bodies are the contract's: a start body decodes strictly into
//     ServiceStartSpec and its launch has the same Digest as the launch sent
//     (property over random launches); stop and restart carry the name (and the
//     boot epoch); status has no body and one query parameter, name.
//  3. Every typed refusal of I0.3 the site can answer arrives as a
//     *ServiceRefusal with its code and status (errors.As, CodeOf); an
//     unknown code, a code with another status, an untyped 4xx or 5xx, a
//     redirect and a bad signature are plain errors that are NOT a refusal.
//  4. What home refuses to sign: a computer id on a service call, a name that
//     does not match the id, an invalid launch, a non-zero reach, a restart
//     flag without ReplacesBootEpoch, an epoch below 1. Nothing reaches the
//     site (no request at all).
//  5. A status answer that is not a service's (Kind other than service) is an
//     error, not a status.
//  6. The shared case table of the contract, run through the client against a
//     site that wraps FakeServiceEndpoint behind the real verifier, gives the
//     same answers as the fake called directly.
//  7. A key the site does not trust gets no service started.

type seenInstruction struct {
	in   SiteInstruction
	body []byte
}

type fakeSite struct {
	srv  *httptest.Server
	fake *FakeServiceEndpoint

	mu   sync.Mutex
	seen []seenInstruction
	// answer, if set, replaces the handler's work for an op with a refusal.
	answer func(op string) (status int, body string, ok bool)
}

func newFakeSite(t *testing.T, siteID string, pub ed25519.PublicKey, fake *FakeServiceEndpoint) *fakeSite {
	t.Helper()
	fs := &fakeSite{fake: fake}
	verifier := NewInstructionVerifier(pub, siteID)
	mux := http.NewServeMux()
	for _, rt := range sc.SiteRoutes {
		if rt.Kind != sc.KindService {
			continue
		}
		rt := rt
		mux.HandleFunc(rt.Method+" "+rt.Pattern, func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			in, ierr := verifier.Verify(r, rt.Op, body)
			if ierr != nil {
				writeJSON(w, ierr.Status, vmctlErrorResponse{Error: ierr.Reason, Code: ierr.Code})
				return
			}
			fs.mu.Lock()
			fs.seen = append(fs.seen, seenInstruction{in: in, body: body})
			fs.mu.Unlock()
			if fs.answer != nil {
				if status, b, ok := fs.answer(rt.Op); ok {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					_, _ = w.Write([]byte(b))
					return
				}
			}
			if err := sc.CheckOpKind(rt.Op, in.ComputerID); err != nil {
				writeRefusal(w, err)
				return
			}
			var err error
			ctx := r.Context()
			switch rt.Op {
			case "service_start":
				var spec sc.ServiceStartSpec
				if err = sc.DecodeStrict(body, &spec); err == nil {
					err = fake.StartWithID(ctx, in.ComputerID, in.PlacementEpoch, spec)
				}
			case "service_stop":
				var req sc.ServiceStopRequest
				if err = sc.DecodeStrict(body, &req); err == nil {
					err = fake.StopWithBody(ctx, in.ComputerID, req.Name, in.PlacementEpoch)
				}
			case "service_restart":
				var req sc.ServiceRestartRequest
				if err = sc.DecodeStrict(body, &req); err == nil {
					err = fake.RestartWithBody(ctx, in.ComputerID, req.Name, in.PlacementEpoch, req.BootEpoch)
				}
			case "service_status":
				var name string
				if name, err = sc.ServiceStatusQuery(r.URL.RawQuery); err == nil {
					if id, _ := sc.ServiceID(name); id != in.ComputerID {
						err = sc.Refuse(sc.CodePrincipalVMMismatch, "name %q is not %q", name, in.ComputerID)
					} else {
						var st ServiceStatus
						if st, err = fake.Status(ctx, in.ComputerID, in.PlacementEpoch); err == nil {
							writeJSON(w, http.StatusOK, st)
							return
						}
					}
				}
			}
			if err != nil {
				writeRefusal(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		})
	}
	fs.srv = httptest.NewServer(mux)
	t.Cleanup(fs.srv.Close)
	return fs
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (fs *fakeSite) instructions() []seenInstruction {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return append([]seenInstruction(nil), fs.seen...)
}

func clientFor(t *testing.T, siteID string) (*SiteServiceClient, *fakeSite, *FakeServiceEndpoint) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	cfg := ServiceCaseSite()
	cfg.ID = siteID
	fake := NewFakeServiceEndpoint(cfg)
	fs := newFakeSite(t, siteID, pub, fake)
	return &SiteServiceClient{C: &SiteClient{Site: siteID, BaseURL: fs.srv.URL, Signer: NewInstructionSigner(priv)}}, fs, fake
}

func TestServiceClientSignsEveryCallForTheRealVerifier(t *testing.T) {
	cl, fs, _ := clientFor(t, "node-a")
	ctx := context.Background()
	launch := caseLaunch("probe", caseImageProbe, 1, 256, 1)
	if err := cl.Start(ctx, 3, sc.ServiceStartSpec{Launch: launch, BootEpoch: 1}); err != nil {
		t.Fatal(err)
	}
	st, err := cl.Status(ctx, "service:probe", 3)
	if err != nil || !st.Running || st.Kind != sc.KindService || st.RunningImage != caseImageProbe {
		t.Fatalf("%+v %v", st, err)
	}
	if err := cl.Restart(ctx, "service:probe", 3, 1); err != nil {
		t.Fatal(err)
	}
	if err := cl.Start(ctx, 3, sc.ServiceStartSpec{Launch: launch, BootEpoch: 2, Restart: true, ReplacesBootEpoch: 1}); err != nil {
		t.Fatal(err)
	}
	if err := cl.Stop(ctx, "service:probe", 4); err != nil {
		t.Fatal(err)
	}
	wantOps := []string{"service_start", "service_status", "service_restart", "service_start", "service_stop"}
	wantEpochs := []int64{3, 3, 3, 3, 4}
	seen := fs.instructions()
	if len(seen) != len(wantOps) {
		t.Fatalf("saw %d instructions", len(seen))
	}
	for i, s := range seen {
		if s.in.Op != wantOps[i] || s.in.ComputerID != "service:probe" || s.in.PlacementEpoch != wantEpochs[i] || s.in.Site != "node-a" {
			t.Errorf("instruction %d: %+v", i, s.in)
		}
		route := ""
		for _, rt := range sc.SiteRoutes {
			if rt.Op == s.in.Op {
				route = rt.Method + " " + rt.Pattern
			}
		}
		if got := s.in.Method + " " + strings.SplitN(s.in.URI, "?", 2)[0]; got != route {
			t.Errorf("instruction %d: %q, the table says %q", i, got, route)
		}
	}
	if seen[1].in.URI != "/internal/site/service/status?name=probe" || len(seen[1].body) != 0 {
		t.Errorf("status: uri %q body %q", seen[1].in.URI, seen[1].body)
	}
	if string(seen[2].body) != `{"name":"probe","boot_epoch":1}` || string(seen[4].body) != `{"name":"probe"}` {
		t.Errorf("bodies: %s | %s", seen[2].body, seen[4].body)
	}
}

func randomLaunch(r *mrand.Rand) sc.ServiceLaunch {
	l := sc.ServiceLaunch{
		Name: "svc" + string(rune('a'+r.IntN(26))) + strings.Repeat("x", r.IntN(20)), ImageID: strings.Repeat(string(rune("abcdfghijk"[r.IntN(10)])), 32),
		VCPU: 1 + r.IntN(sc.MaxServiceVCPU), MemMiB: sc.MinServiceMemMiB + r.IntN(sc.MaxServiceMemMiB-sc.MinServiceMemMiB),
		DiskGiB: 1 + r.IntN(sc.MaxServiceDiskGiB), GuestPort: sc.MinServiceGuestPort + r.IntN(sc.MaxServiceGuestPort-sc.MinServiceGuestPort),
	}
	return l
}

func TestServiceClientStartBodyRoundTripsToTheSameDigest(t *testing.T) {
	r := mrand.New(mrand.NewPCG(7, 11))
	for i := 0; i < 300; i++ {
		l := randomLaunch(r)
		if l.Validate() != nil {
			t.Fatalf("generator made an invalid launch: %+v", l)
		}
		spec := sc.ServiceStartSpec{Launch: l, BootEpoch: 1 + r.Int64N(1000)}
		if r.IntN(2) == 0 {
			spec.Restart, spec.ReplacesBootEpoch, spec.BootEpoch = true, spec.BootEpoch, spec.BootEpoch+1
		}
		body, err := encodeServiceStart(spec)
		if err != nil {
			t.Fatal(err)
		}
		var back sc.ServiceStartSpec
		if err := sc.DecodeStrict(body, &back); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if back.Launch.Digest() != l.Digest() || back.BootEpoch != spec.BootEpoch || back.Restart != spec.Restart || back.ReplacesBootEpoch != spec.ReplacesBootEpoch {
			t.Fatalf("round trip differs: %s", body)
		}
		again, _ := encodeServiceStart(back)
		if !bytes.Equal(body, again) {
			t.Fatalf("the encoding is not canonical: %s vs %s", body, again)
		}
	}
	// A start that reached the real verifier is the digest the status then reports.
	cl, _, _ := clientFor(t, "node-a")
	l := caseLaunch("probe", caseImageProbe, 1, 256, 1)
	if err := cl.Start(context.Background(), 1, sc.ServiceStartSpec{Launch: l, BootEpoch: 1}); err != nil {
		t.Fatal(err)
	}
	st, err := cl.Status(context.Background(), "service:probe", 1)
	if err != nil || st.LaunchDigest != l.Digest() {
		t.Fatalf("digest %q want %q (%v)", st.LaunchDigest, l.Digest(), err)
	}
}

func TestServiceClientMapsEveryTypedRefusal(t *testing.T) {
	cl, fs, _ := clientFor(t, "node-a")
	ctx := context.Background()
	l := caseLaunch("probe", caseImageProbe, 1, 256, 1)
	for _, row := range sc.RefusalTable {
		row := row
		fs.answer = func(string) (int, string, bool) {
			return row.Status, `{"error":"the site said so","code":"` + row.Code + `"}`, true
		}
		calls := map[string]func() error{
			"start":   func() error { return cl.Start(ctx, 1, sc.ServiceStartSpec{Launch: l, BootEpoch: 1}) },
			"stop":    func() error { return cl.Stop(ctx, "service:probe", 1) },
			"restart": func() error { return cl.Restart(ctx, "service:probe", 1, 1) },
			"status": func() error {
				_, err := cl.Status(ctx, "service:probe", 1)
				return err
			},
		}
		for name, call := range calls {
			err := call()
			var ref *ServiceRefusal
			if !errors.As(err, &ref) || ref.Code != row.Code || ref.Status != row.Status || sc.CodeOf(err) != row.Code {
				t.Errorf("%s %s: %v", name, row.Code, err)
			}
		}
	}
}

func TestServiceClientDoesNotTrustWhatIsNotATypedRefusal(t *testing.T) {
	cl, fs, _ := clientFor(t, "node-a")
	ctx := context.Background()
	l := caseLaunch("probe", caseImageProbe, 1, 256, 1)
	cases := map[string]struct {
		status int
		body   string
	}{
		"unknown code":         {409, `{"error":"x","code":"made_up"}`},
		"known code, wrong st": {500, `{"error":"x","code":"below_stop_floor"}`},
		"known code, 200":      {200, `{"error":"x","code":"below_stop_floor"}`},
		"no code":              {409, `{"error":"x"}`},
		"5xx":                  {503, `plain text`},
		"redirect":             {302, ``},
		"not found":            {404, `{"error":"no such route"}`},
	}
	for name, c := range cases {
		c := c
		fs.answer = func(string) (int, string, bool) { return c.status, c.body, true }
		err := cl.Start(ctx, 1, sc.ServiceStartSpec{Launch: l, BootEpoch: 1})
		if name == "known code, 200" {
			if err != nil { // a 200 is success: the code is never read
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		var ref *ServiceRefusal
		if err == nil || errors.As(err, &ref) || sc.CodeOf(err) != "" || NeedsStatusRead(err) {
			t.Errorf("%s: want a plain error with no code, got %v (code %q)", name, err, sc.CodeOf(err))
		}
	}
	// A status that is not a service's.
	fs.answer = func(string) (int, string, bool) { return 200, `{"site":"node-a","running":true}`, true }
	if _, err := cl.Status(ctx, "service:probe", 1); err == nil {
		t.Error("a status with no Kind service must be an error")
	}
	fs.answer = func(string) (int, string, bool) { return 200, `{"kind":"computer","running":true}`, true }
	if _, err := cl.Status(ctx, "service:probe", 1); err == nil {
		t.Error("a computer's status must be an error")
	}
	// The answer is held to what was asked.
	wrong := map[string]string{
		"another site":         `{"kind":"service","site":"node-z","phase":"none"}`,
		"obeyed above asked":   `{"kind":"service","site":"node-a","phase":"none","obeyed_epoch":9}`,
		"a phase not in table": `{"kind":"service","site":"node-a","phase":"zombie"}`,
	}
	for name, body := range wrong {
		body := body
		fs.answer = func(string) (int, string, bool) { return 200, body, true }
		if _, err := cl.Status(ctx, "service:probe", 1); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	fs.answer = func(string) (int, string, bool) { return 200, `not json`, true }
	if _, err := cl.Status(ctx, "service:probe", 1); err == nil {
		t.Error("garbage must be an error")
	}
}

func TestServiceClientRefusesToSignWhatIsWrong(t *testing.T) {
	cl, fs, _ := clientFor(t, "node-a")
	ctx := context.Background()
	good := caseLaunch("probe", caseImageProbe, 1, 256, 1)
	bad := good
	bad.Reach = sc.ServiceReach{PublicUDP: []int{123}}
	over := good
	over.VCPU = 99
	bads := map[string]error{
		"computer id to stop":    cl.Stop(ctx, "comp-123", 1),
		"computer id to restart": cl.Restart(ctx, "comp-123", 1, 1),
		"computer id to status":  func() error { _, err := cl.Status(ctx, "comp-123", 1); return err }(),
		"bad service id":         cl.Stop(ctx, "service:Bad Name", 1),
		"epoch 0":                cl.Stop(ctx, "service:probe", 0),
		"epoch 0 start":          cl.Start(ctx, 0, sc.ServiceStartSpec{Launch: good, BootEpoch: 1}),
		"reach":                  cl.Start(ctx, 1, sc.ServiceStartSpec{Launch: bad, BootEpoch: 1}),
		"over bounds":            cl.Start(ctx, 1, sc.ServiceStartSpec{Launch: over, BootEpoch: 1}),
		"boot epoch 0":           cl.Start(ctx, 1, sc.ServiceStartSpec{Launch: good}),
		"restart no replaces":    cl.Start(ctx, 1, sc.ServiceStartSpec{Launch: good, BootEpoch: 2, Restart: true}),
		"replaces without flag":  cl.Start(ctx, 1, sc.ServiceStartSpec{Launch: good, BootEpoch: 2, ReplacesBootEpoch: 1}),
		"restart boot 0":         cl.Restart(ctx, "service:probe", 1, 0),
	}
	for name, err := range bads {
		if err == nil {
			t.Errorf("%s: signed and sent", name)
		}
	}
	if code := sc.CodeOf(bads["computer id to stop"]); code != sc.CodeWrongKind {
		t.Errorf("a computer id is wrong_kind, got %q", code)
	}
	if n := len(fs.instructions()); n != 0 {
		t.Fatalf("%d requests reached the site; none should", n)
	}
	// And a client with no instruction key signs and sends nothing.
	empty := &SiteServiceClient{C: &SiteClient{Site: "node-a", BaseURL: fs.srv.URL}}
	if err := empty.Stop(ctx, "service:probe", 1); err == nil {
		t.Error("no key: nothing may be sent")
	}
	if n := len(fs.instructions()); n != 0 {
		t.Fatalf("%d requests with no key", n)
	}
}

func TestServiceClientAKeyTheSiteDoesNotTrustStartsNothing(t *testing.T) {
	cl, fs, fake := clientFor(t, "node-a")
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	cl.C.Signer = NewInstructionSigner(other)
	err := cl.Start(context.Background(), 1, sc.ServiceStartSpec{Launch: caseLaunch("probe", caseImageProbe, 1, 256, 1), BootEpoch: 1})
	var ref *ServiceRefusal
	if err == nil || errors.As(err, &ref) {
		t.Fatalf("want a plain error: %v", err)
	}
	if len(fs.instructions()) != 0 || len(fake.Calls()) != 0 {
		t.Fatal("an unsigned instruction reached the fake")
	}
	if cl.SiteID() != "node-a" {
		t.Fatal(cl.SiteID())
	}
}

func TestServiceClientAnInstructionForAnotherSiteIsRefused(t *testing.T) {
	cl, fs, fake := clientFor(t, "node-a")
	cl.C.Site = "node-b" // home signs for the wrong site
	if err := cl.Stop(context.Background(), "service:probe", 1); err == nil {
		t.Fatal("a site must refuse an instruction for another site")
	}
	if len(fs.instructions()) != 0 || len(fake.Calls()) != 0 {
		t.Fatal("the site obeyed")
	}
}

// clientHarness is the shared-case harness: the four calls over the client, the
// world-changing steps on the fake behind the site. The three *With methods send
// what the real client refuses to build (an id and a body that disagree), signed
// by the same signer, so the site's own check is what answers.
type clientHarness struct {
	*SiteServiceClient
	fake *FakeServiceEndpoint
}

func (h clientHarness) Crash(name string) { h.fake.Crash(name) }
func (h clientHarness) DieMidStart(ctx context.Context, e int64, spec sc.ServiceStartSpec) {
	h.fake.DieMidStart(ctx, e, spec)
}
func (h clientHarness) SetCeilingImage(name, image string) { h.fake.SetCeilingImage(name, image) }
func (h clientHarness) SetLive(name, live string)          { h.fake.SetLive(name, live) }
func (h clientHarness) FailNextBoot(name string)           { h.fake.FailNextBoot(name) }
func (h clientHarness) FailNextStop(name string)           { h.fake.FailNextStop(name) }
func (h clientHarness) FailNextImageCreate(name string)    { h.fake.FailNextImageCreate(name) }
func (h clientHarness) SetSecret(s, n string, held bool)   { h.fake.SetSecret(s, n, held) }
func (h clientHarness) HoldNextBoot(name string) BootHold  { return h.fake.HoldNextBoot(name) }

func (h clientHarness) raw(ctx context.Context, op, id string, epoch int64, body []byte) error {
	method, pattern, err := serviceRoute(op)
	if err != nil {
		return err
	}
	status, _, raw, err := h.C.do(ctx, op, method, pattern, nil, MoveComputer{ComputerID: id}, epoch, body)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return serviceAnswerError(status, raw)
	}
	return nil
}

func (h clientHarness) StartWithID(ctx context.Context, id string, e int64, spec sc.ServiceStartSpec) error {
	body, _ := encodeServiceStart(spec)
	return h.raw(ctx, "service_start", id, e, body)
}
func (h clientHarness) StopWithBody(ctx context.Context, id, bodyName string, e int64) error {
	body, _ := json.Marshal(sc.ServiceStopRequest{Name: bodyName})
	return h.raw(ctx, "service_stop", id, e, body)
}
func (h clientHarness) RestartWithBody(ctx context.Context, id, bodyName string, e, boot int64) error {
	body, _ := json.Marshal(sc.ServiceRestartRequest{Name: bodyName, BootEpoch: boot})
	return h.raw(ctx, "service_restart", id, e, body)
}

func TestServiceClientGivesTheFakesAnswersOnTheSharedCases(t *testing.T) {
	for _, c := range ServiceEndpointCases() {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			pub, priv, _ := ed25519.GenerateKey(rand.Reader)
			cfg := ServiceCaseSite()
			if c.Tweak != nil {
				c.Tweak(&cfg)
			}
			fake := NewFakeServiceEndpoint(cfg)
			fs := newFakeSite(t, cfg.ID, pub, fake)
			h := clientHarness{&SiteServiceClient{C: &SiteClient{Site: cfg.ID, BaseURL: fs.srv.URL, Signer: NewInstructionSigner(priv)}}, fake}
			if bad := RunServiceEndpointCase(context.Background(), h, c); len(bad) != 0 {
				t.Fatalf("%s", strings.Join(bad, "\n"))
			}
		})
	}
}

func TestServiceClientStartingAndAppliedFailuresSayReadStatusFirst(t *testing.T) {
	cl, _, fake := clientFor(t, "node-a")
	ctx := context.Background()
	l := caseLaunch("probe", caseImageProbe, 1, 256, 1)
	// A boot in flight outlives the caller's timeout; the retry gets `starting`.
	hold := fake.HoldNextBoot("probe")
	slow := &SiteServiceClient{C: &SiteClient{Site: "node-a", BaseURL: cl.C.BaseURL, Signer: cl.C.Signer, Timeout: 300 * time.Millisecond}}
	done := make(chan error, 1)
	go func() { done <- slow.Start(ctx, 1, sc.ServiceStartSpec{Launch: l, BootEpoch: 1}) }()
	<-hold.InFlight()
	err := <-done
	if err == nil || NeedsStatusRead(err) {
		t.Fatalf("a caller's timeout is a plain error, not a refusal: %v", err)
	}
	err = cl.Start(ctx, 1, sc.ServiceStartSpec{Launch: l, BootEpoch: 1})
	if sc.CodeOf(err) != sc.CodeStarting || !NeedsStatusRead(err) {
		t.Fatalf("a retry during a boot must be `starting`: %v", err)
	}
	st, err := cl.Status(ctx, "service:probe", 1)
	if err != nil || st.Phase != sc.PhaseStarting || st.Running {
		t.Fatalf("%+v %v", st, err)
	}
	hold.Release()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if st, err = cl.Status(ctx, "service:probe", 1); err == nil && st.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the boot never finished: %+v %v", st, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// boot_failed is applied: status first.
	fake.FailNextBoot("second")
	l2 := caseLaunch("second", caseImageSecond, 1, 256, 1)
	err = cl.Start(ctx, 1, sc.ServiceStartSpec{Launch: l2, BootEpoch: 1})
	if sc.CodeOf(err) != sc.CodeBootFailed || !NeedsStatusRead(err) {
		t.Fatalf("%v", err)
	}
	st, err = cl.Status(ctx, "service:second", 1)
	if err != nil || st.Phase != sc.PhaseStopped || st.Running || st.ObeyedEpoch != 1 {
		t.Fatalf("a failed boot leaves a stopped record at the raised epoch: %+v %v", st, err)
	}
	// An ordinary refusal does not say it.
	if NeedsStatusRead(sc.Refuse(sc.CodeBelowStopFloor, "x")) || NeedsStatusRead(errors.New("x")) || NeedsStatusRead(nil) {
		t.Fatal("only starting and an applied failure")
	}
}

type fakeSiteLookup struct {
	sites    map[string]placement.Site
	checkErr error
}

func (f fakeSiteLookup) Site(_ context.Context, id string) (placement.Site, error) {
	if s, ok := f.sites[id]; ok {
		return s, nil
	}
	return placement.Site{}, errors.New("not found")
}
func (f fakeSiteLookup) CheckEndpoint(string) error { return f.checkErr }

func TestNewServiceSiteEndpointsWithARealSigner(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	cfg := ServiceCaseSite()
	fake := NewFakeServiceEndpoint(cfg)
	fs := newFakeSite(t, "node-a", pub, fake)
	lookup := fakeSiteLookup{sites: map[string]placement.Site{
		"node-a": {ID: "node-a", Endpoint: fs.srv.URL},
		"bare":   {ID: "bare"},
	}}
	mk := NewServiceSiteEndpoints(lookup, "node-h", NewInstructionSigner(priv))
	ep, err := mk("node-a")
	if err != nil {
		t.Fatal(err)
	}
	if ep.SiteID() != "node-a" {
		t.Fatal(ep.SiteID())
	}
	if err := ep.Start(context.Background(), 1, sc.ServiceStartSpec{Launch: caseLaunch("probe", caseImageProbe, 1, 256, 1), BootEpoch: 1}); err != nil {
		t.Fatalf("a start through the factory's client, verified by the real verifier: %v", err)
	}
	if st, err := ep.Status(context.Background(), "service:probe", 1); err != nil || !st.Running {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := mk("node-h"); sc.CodeOf(err) != sc.CodeWrongKind {
		t.Errorf("home's own host: %v", err)
	}
	if _, err := mk("missing"); err == nil {
		t.Error("an unenrolled site")
	}
	if _, err := mk("bare"); err == nil {
		t.Error("a site with no endpoint")
	}
	refused := NewServiceSiteEndpoints(fakeSiteLookup{sites: lookup.sites, checkErr: errors.New("outside the tunnel")}, "node-h", NewInstructionSigner(priv))
	if _, err := refused("node-a"); err == nil {
		t.Error("an endpoint home will not send instructions to")
	}
	if _, err := NewServiceSiteEndpoints(lookup, "node-h", nil)("node-a"); err == nil {
		t.Error("no key")
	}
}

func TestNewServiceSiteEndpointsBoundsEveryCall(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	lookup := fakeSiteLookup{sites: map[string]placement.Site{"node-a": {ID: "node-a", Endpoint: "http://192.0.2.1:1"}}}
	ep, err := NewServiceSiteEndpoints(lookup, "node-h", NewInstructionSigner(priv))("node-a")
	if err != nil {
		t.Fatal(err)
	}
	if c := ep.(*SiteServiceClient).C; c.Timeout != serviceCallTimeout || serviceCallTimeout <= 0 {
		t.Fatalf("timeout %v", c.Timeout)
	}
}
