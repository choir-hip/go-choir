package vmctl

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// Station M5, site mode: a site's vmctl holds no authority and starts a VM only
// on home's signed instruction. See the failure list in cold_move_test.go (8).

type siteFixture struct {
	t      *testing.T
	host   *fakeSiteHost
	ctl    *SiteController
	srv    *httptest.Server
	signer *InstructionSigner
	pub    ed25519.PublicKey
}

func newSiteFixture(t *testing.T) *siteFixture {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	host := newFakeSiteHost()
	ctl, err := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: t.TempDir(), Verifier: NewInstructionVerifier(pub, "node-a"), Host: host,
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

func (f *siteFixture) call(method, path, body string, sign func(*http.Request)) (int, string) {
	f.t.Helper()
	req, _ := http.NewRequest(method, f.srv.URL+path, strings.NewReader(body))
	if sign != nil {
		sign(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func (f *siteFixture) signed(op, computer string, epoch int64, site, body string) func(*http.Request) {
	return func(r *http.Request) {
		if err := f.signer.Sign(r, op, computer, epoch, site, []byte(body)); err != nil {
			f.t.Fatal(err)
		}
	}
}

const startBody = `{"computer":{"computer_id":"c1","vm_id":"vm1"},"placement_epoch":2,"site":"node-a","boot_epoch":1,"realization_id":"vm1-epoch-1","gateway_token":"g","computer_credential_envelope":"e"}`

func TestASiteWithNoInstructionStartsNothing(t *testing.T) {
	f := newSiteFixture(t)
	routes := []struct{ method, path, body string }{
		{"GET", "/internal/site/status?vm_id=vm1", ""},
		{"POST", "/internal/site/preflight", `{}`},
		{"POST", "/internal/site/quiesce", `{"vm_id":"vm1"}`},
		{"POST", "/internal/site/checksum", `{"vm_id":"vm1"}`},
		{"GET", "/internal/site/image/read?vm_id=vm1&offset=0&length=10", ""},
		{"GET", "/internal/site/image/received?vm_id=vm1&size=10", ""},
		{"PUT", "/internal/site/image/write?vm_id=vm1&offset=0&size=1", "x"},
		{"POST", "/internal/site/image/finish", `{"vm_id":"vm1","size":1,"sha256":"x"}`},
		{"POST", "/internal/site/start", startBody},
		{"POST", "/internal/site/stop", `{"vm_id":"vm1"}`},
		{"POST", "/internal/site/supersede", `{"vm_id":"vm1"}`},
	}
	for _, r := range routes {
		if status, body := f.call(r.method, r.path, r.body, nil); status != http.StatusUnauthorized {
			t.Errorf("%s %s with no instruction = %d %s, want 401", r.method, r.path, status, body)
		}
	}
	if f.host.bootCount() != 0 {
		t.Fatal("a site with no instruction booted a VM")
	}
	// Nor does a host-internal credential or an internal-caller header stand in.
	if status, _ := f.call("POST", "/internal/site/start", startBody, func(r *http.Request) {
		r.Header.Set("X-Internal-Caller", "vmctl")
		r.Header.Set("X-Choir-Internal-Token", "anything")
	}); status != http.StatusUnauthorized || f.host.bootCount() != 0 {
		t.Fatalf("internal-caller headers stood in for an instruction: %d", status)
	}
	// A site with no key at all (not configured) refuses everything too.
	bare, _ := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: t.TempDir(), Host: f.host})
	s := server.NewServer("bare", "0")
	bare.RegisterSiteRoutes(s)
	srv := httptest.NewServer(s)
	defer srv.Close()
	req, _ := http.NewRequest("POST", srv.URL+"/internal/site/start", strings.NewReader(startBody))
	_ = f.signer.Sign(req, "start", "c1", 2, "node-a", []byte(startBody))
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusUnauthorized || f.host.bootCount() != 0 {
		t.Fatalf("a site with no key accepted a start: %d", resp.StatusCode)
	}
}

func TestASiteRefusesBadInstructions(t *testing.T) {
	f := newSiteFixture(t)
	good := f.signed("start", "c1", 2, "node-a", startBody)

	// Wrong site.
	if status, _ := f.call("POST", "/internal/site/start", startBody, f.signed("start", "c1", 2, "node-c", startBody)); status != http.StatusForbidden {
		t.Errorf("an instruction for another site = %d, want 403", status)
	}
	// The body of the start names another site than the instruction.
	other := strings.Replace(startBody, `"site":"node-a"`, `"site":"node-c"`, 1)
	if status, _ := f.call("POST", "/internal/site/start", other, f.signed("start", "c1", 2, "node-a", other)); status != http.StatusForbidden {
		t.Errorf("a start naming another site = %d, want 403", status)
	}
	// Another operation's instruction.
	if status, _ := f.call("POST", "/internal/site/start", startBody, f.signed("stop", "c1", 2, "node-a", startBody)); status != http.StatusForbidden {
		t.Errorf("an instruction for another operation = %d, want 403", status)
	}
	// Tampered body: the credentials are swapped after signing.
	if status, _ := f.call("POST", "/internal/site/start", strings.Replace(startBody, `"g"`, `"evil"`, 1), good); status != http.StatusUnauthorized {
		t.Errorf("a tampered body = %d, want 401", status)
	}
	// Signed by another key.
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	forger := NewInstructionSigner(otherPriv)
	if status, _ := f.call("POST", "/internal/site/start", startBody, func(r *http.Request) {
		_ = forger.Sign(r, "start", "c1", 2, "node-a", []byte(startBody))
	}); status != http.StatusUnauthorized {
		t.Errorf("a forged signature = %d, want 401", status)
	}
	// Expired.
	old := NewInstructionSigner(f.signer.key)
	old.now = func() time.Time { return time.Now().Add(-time.Hour) }
	if status, _ := f.call("POST", "/internal/site/start", startBody, func(r *http.Request) {
		_ = old.Sign(r, "start", "c1", 2, "node-a", []byte(startBody))
	}); status != http.StatusUnauthorized {
		t.Errorf("an expired instruction = %d, want 401", status)
	}
	// A different URI than the one signed (the VM id of an image chunk).
	req, _ := http.NewRequest("GET", f.srv.URL+"/internal/site/status?vm_id=vm1", nil)
	_ = f.signer.Sign(req, "status", "c1", 2, "node-a", nil)
	req.URL.RawQuery = "vm_id=vm2"
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("an instruction used for another URI = %d, want 401", resp.StatusCode)
	}
	if f.host.bootCount() != 0 {
		t.Fatal("a refused instruction booted a VM")
	}
}

func TestAReplayedInstructionIsRefused(t *testing.T) {
	f := newSiteFixture(t)
	req, _ := http.NewRequest("GET", f.srv.URL+"/internal/site/status?vm_id=vm1", nil)
	_ = f.signer.Sign(req, "status", "c1", 2, "node-a", nil)
	first, _ := http.DefaultClient.Do(req.Clone(req.Context()))
	second, _ := http.DefaultClient.Do(req.Clone(req.Context()))
	if first.StatusCode != http.StatusOK || second.StatusCode != http.StatusUnauthorized {
		t.Fatalf("first %d, replay %d; want 200 then 401", first.StatusCode, second.StatusCode)
	}
}

func TestAStaleEpochIsRefusedAfterTheSiteObeyedANewerOne(t *testing.T) {
	f := newSiteFixture(t)
	if status, body := f.call("POST", "/internal/site/stop", `{"vm_id":"vm1"}`, f.signed("stop", "c1", 5, "node-a", `{"vm_id":"vm1"}`)); status != http.StatusOK {
		t.Fatalf("stop = %d %s", status, body)
	}
	if status, _ := f.call("POST", "/internal/site/stop", `{"vm_id":"vm1"}`, f.signed("stop", "c1", 4, "node-a", `{"vm_id":"vm1"}`)); status != http.StatusConflict {
		t.Fatalf("an instruction behind the site's epoch = %d, want 409", status)
	}
	// The epoch survives a restart of the site's vmctl.
	state := filepath.Join(t.TempDir(), "s.json")
	a, _ := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: t.TempDir(), StateFile: state, Host: f.host, Verifier: NewInstructionVerifier(f.pub, "node-a")})
	if err := a.hc.raise("c1", 7); err != nil {
		t.Fatal(err)
	}
	b, _ := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: t.TempDir(), StateFile: state, Host: f.host})
	if b.hc.st.Epochs["c1"] != 7 {
		t.Fatalf("epochs after a restart = %v", b.hc.st.Epochs)
	}
}

func TestAStartNeedsAVerifiedImageForItsEpochAndTheRelease(t *testing.T) {
	f := newSiteFixture(t)
	// No image on this site.
	if status, _ := f.call("POST", "/internal/site/start", startBody, f.signed("start", "c1", 2, "node-a", startBody)); status != http.StatusConflict {
		t.Fatalf("a start with no image = %d, want 409", status)
	}
	// An image verified for another epoch.
	if err := f.ctl.images.WriteChunk("vm1", 1, 4, 0, []byte("abcd"), false, 0); err != nil {
		t.Fatal(err)
	}
	sum := "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8" // the image checksum of "abcd"
	if err := f.ctl.images.Finish("vm1", 1, 4, sum); err != nil {
		t.Fatal(err)
	}
	if status, _ := f.call("POST", "/internal/site/start", startBody, f.signed("start", "c1", 2, "node-a", startBody)); status != http.StatusConflict {
		t.Fatalf("a start whose image was verified for epoch 1, not 2 = %d, want 409", status)
	}
	// Right epoch, but no credentials from home.
	f.ctl.images.WriteChunk("vm1", 2, 4, 0, []byte("abcd"), false, 0)
	f.ctl.images.Finish("vm1", 2, 4, sum)
	bare := strings.Replace(strings.Replace(startBody, `"gateway_token":"g",`, "", 1), `,"computer_credential_envelope":"e"`, "", 1)
	if status, _ := f.call("POST", "/internal/site/start", bare, f.signed("start", "c1", 2, "node-a", bare)); status != http.StatusBadRequest {
		t.Fatalf("a start with no credentials = %d, want 400", status)
	}
	// An unavailable release.
	f.ctl.cfg.HasRelease = func(string) bool { return false }
	rel := strings.Replace(startBody, `"boot_epoch":1`, `"boot_epoch":1,"guest_release":"rel-x"`, 1)
	if status, _ := f.call("POST", "/internal/site/start", rel, f.signed("start", "c1", 2, "node-a", rel)); status != http.StatusConflict {
		t.Fatalf("a start of a release this site lacks = %d, want 409", status)
	}
	if f.host.bootCount() != 0 {
		t.Fatal("a refused start booted")
	}
	// All present: it boots, once, with home's credentials and the cold kind.
	f.ctl.cfg.HasRelease = func(string) bool { return true }
	if status, body := f.call("POST", "/internal/site/start", startBody, f.signed("start", "c1", 2, "node-a", startBody)); status != http.StatusOK {
		t.Fatalf("start = %d %s", status, body)
	}
	if f.host.bootCount() != 1 || f.host.boots[0].GatewayToken != "g" || f.host.boots[0].BootKind != "cold" {
		t.Fatalf("boots = %+v", f.host.boots)
	}
}

func TestTheRoleFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		role, site string
		dsn        bool
		want, id   string
	}{
		{"home", "", true, SiteRoleHome, "node-b"},     // Node B: its unit sets the role (nix/choir-site.nix), never read from the database
		{"", "node-b", false, SiteRoleHome, "node-b"},  // the home's own id
		{"home", "", false, SiteRoleHome, "node-b"},    // the explicit marker, a development host
		{"", "", true, SiteRoleSite, ""},               // a database is not a role: NOT home
		{"", "node-bb", true, SiteRoleSite, "node-bb"}, // a typo of the home's id
		{"", "Node-B", true, SiteRoleSite, "Node-B"},
		{"", "node-a", false, SiteRoleSite, "node-a"},
		{"", "node-a", true, SiteRoleSite, "node-a"}, // a named site never becomes home by holding a DSN
		{"site", "node-b", true, SiteRoleSite, "node-b"},
		{"HOME ", "node-a", false, SiteRoleHome, "node-a"},
	} {
		role, id := ResolveRole(tc.role, tc.site, tc.dsn)
		if role != tc.want || (tc.want == SiteRoleSite && id != tc.id) {
			t.Errorf("ResolveRole(%q, %q, dsn=%v) = %s, %q; want %s, %q", tc.role, tc.site, tc.dsn, role, id, tc.want, tc.id)
		}
	}
	// A site role with no usable id builds no controller: it fails to start
	// rather than run unnamed.
	if _, err := NewSiteController(SiteConfig{SiteID: "", StateDir: t.TempDir(), Host: newFakeSiteHost()}); err == nil {
		t.Fatal("a site controller was built with no site id")
	}
	// A site is told no home and has no database: it cannot tell that its own
	// id is home's, so it does not try (home's vmctl refuses to start on a site
	// the database does not name: TestInitPlacements...).
	if _, err := NewSiteController(SiteConfig{SiteID: placement.DefaultHomeSiteID, StateDir: t.TempDir(), Host: newFakeSiteHost()}); err != nil {
		t.Fatalf("a site controller needs no home id: %v", err)
	}
}

func TestSiteHasNoPlacementOrCredentialRoutes(t *testing.T) {
	f := newSiteFixture(t)
	for _, p := range []string{"/internal/vmctl/placements", "/internal/vmctl/resolve", "/internal/vmctl/computers/c1/move", "/internal/vmctl/sites/node-a/state", "/internal/vmctl/sites", "/provider/v1/credentials/issue"} {
		if status, _ := f.call("POST", p, `{}`, f.signed("start", "c1", 2, "node-a", `{}`)); status != http.StatusNotFound {
			t.Errorf("%s on a site = %d, want 404", p, status)
		}
	}
}

// ---- the image store ---------------------------------------------------------

func TestImageStoreResumesSkipsHolesAndKeepsSupersededImages(t *testing.T) {
	s := newImageStore(t.TempDir())
	data := bytes.Repeat([]byte{7}, 100)
	zeros := make([]byte, 50)
	if err := s.WriteChunk("v", 3, 150, 0, data, false, 0); err != nil {
		t.Fatal(err)
	}
	// A restart of the copy resumes where it was; a gap is refused.
	if got, _ := s.Received("v", 3, 150); got != 100 {
		t.Fatalf("received = %d", got)
	}
	if err := s.WriteChunk("v", 3, 150, 120, zeros, false, 0); err == nil {
		t.Fatal("a chunk that leaves a gap was accepted")
	}
	if err := s.WriteChunk("v", 3, 150, 100, nil, true, 50); err != nil {
		t.Fatal(err)
	}
	want := fileSumOf(append(append([]byte{}, data...), zeros...))
	if err := s.Finish("v", 3, 150, "wrong"); err != ErrChecksumMismatch {
		t.Fatalf("finish with a wrong sum = %v", err)
	}
	if got, _ := s.Received("v", 3, 150); got != 0 {
		t.Fatal("a mismatched image was kept")
	}
	s.WriteChunk("v", 3, 150, 0, data, false, 0)
	s.WriteChunk("v", 3, 150, 100, nil, true, 50)
	if err := s.Finish("v", 3, 150, want); err != nil {
		t.Fatal(err)
	}
	// A later image supersedes: the old one is renamed, never deleted.
	if err := s.Supersede("v", 3); err != nil {
		t.Fatal(err)
	}
	s.WriteChunk("v", 5, 4, 0, []byte("abcd"), false, 0)
	if err := s.Finish("v", 5, 4, "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8"); err != nil {
		t.Fatal(err)
	}
	if info, _ := s.Info("v"); info.Epoch != 5 || info.Superseded || info.Size != 4 {
		t.Fatalf("live image = %+v", info)
	}
	if _, err := s.vmDir("../x"); err == nil {
		t.Fatal("a path-like VM id was accepted")
	}
}

func fileSumOf(b []byte) string {
	sum, err := imageChecksumOf(bytes.NewReader(b), int64(len(b)), 2)
	if err != nil {
		panic(err)
	}
	return sum
}
