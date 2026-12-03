package placement

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"
)

// tunnelStore is a store whose tunnel is home's: 10.66.0.0/30, home 10.66.0.1.
func tunnelStore(t *testing.T) *Store {
	t.Helper()
	s := newStore(t)
	s.SetTunnel(Tunnel{Net: netip.MustParsePrefix("10.66.0.0/30"), Home: netip.MustParseAddr("10.66.0.1")})
	return s
}

func enrollment() SiteEnrollment {
	return SiteEnrollment{
		ID: "node-a", HostKeyID: "key-id-a", Endpoint: "http://10.66.0.2:8093",
		Arch: "x86_64", Backend: "firecracker", Capacity: `{"guests":8}`,
	}
}

func TestEnrollSiteCreatesAJoiningSiteRowWithItsEndpoint(t *testing.T) {
	ctx := context.Background()
	s := tunnelStore(t)
	site, created, err := s.EnrollSite(ctx, enrollment())
	if err != nil || !created {
		t.Fatalf("EnrollSite = %+v created=%v err=%v", site, created, err)
	}
	if site.State != SiteJoining || site.Epoch != 1 || site.HostKeyID != "key-id-a" || site.Endpoint != "http://10.66.0.2:8093" || site.HasRole(RoleHome) || !site.HasRole(RoleSite) {
		t.Fatalf("row = %+v", site)
	}
	got, err := s.Site(ctx, "node-a")
	if err != nil || got.Endpoint != site.Endpoint || got.Capacity != `{"guests":8}` {
		t.Fatalf("read back = %+v %v", got, err)
	}
}

func TestEnrollSiteTwiceWithTheSameFieldsChangesNothing(t *testing.T) {
	ctx := context.Background()
	s := tunnelStore(t)
	first, _, err := s.EnrollSite(ctx, enrollment())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSiteState(ctx, "node-a", 1, SiteActive); err != nil {
		t.Fatal(err)
	}
	again, created, err := s.EnrollSite(ctx, enrollment())
	if err != nil || created {
		t.Fatalf("second enrol = %+v created=%v err=%v", again, created, err)
	}
	if again.State != SiteActive || again.Epoch != first.Epoch+1 {
		t.Fatalf("an identical enrolment rewrote the row: %+v", again)
	}
}

func TestEnrollSiteChangesFieldsOfAnEmptySiteAndBumpsItsEpoch(t *testing.T) {
	ctx := context.Background()
	s := tunnelStore(t)
	if _, _, err := s.EnrollSite(ctx, enrollment()); err != nil {
		t.Fatal(err)
	}
	e := enrollment()
	e.Endpoint = "http://10.66.0.2:8094"
	e.HostKeyID = "key-id-b"
	site, created, err := s.EnrollSite(ctx, e)
	if err != nil || created || site.Endpoint != e.Endpoint || site.HostKeyID != "key-id-b" || site.Epoch != 2 {
		t.Fatalf("changed enrolment = %+v created=%v err=%v", site, created, err)
	}
}

func TestEnrollSiteRefusesToChangeASiteThatHoldsAComputer(t *testing.T) {
	ctx := context.Background()
	s := tunnelStore(t)
	if _, _, err := s.EnrollSite(ctx, enrollment()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Ensure(ctx, "computer-on-a", "node-a"); err != nil {
		t.Fatal(err)
	}
	e := enrollment()
	e.Endpoint = "http://10.66.0.2:8094"
	if _, _, err := s.EnrollSite(ctx, e); !errors.Is(err, ErrSiteInUse) {
		t.Fatalf("a changed enrolment of a site with a computer = %v, want ErrSiteInUse", err)
	}
	got, _ := s.Site(ctx, "node-a")
	if got.Endpoint != "http://10.66.0.2:8093" {
		t.Fatalf("the row changed: %+v", got)
	}
	// The same fields are not a change.
	if _, _, err := s.EnrollSite(ctx, enrollment()); err != nil {
		t.Fatalf("an unchanged enrolment of a site with a computer = %v", err)
	}
}

func TestEnrollSiteNeverTouchesTheHomeRow(t *testing.T) {
	ctx := context.Background()
	s := tunnelStore(t)
	e := enrollment()
	e.ID = HomeSiteID
	if _, _, err := s.EnrollSite(ctx, e); !errors.Is(err, ErrInvalid) {
		t.Fatalf("enrolling the home = %v, want ErrInvalid", err)
	}
	home, _ := s.Site(ctx, HomeSiteID)
	if home.Endpoint != "" || home.HostKeyID != "" || home.Epoch != 1 {
		t.Fatalf("the home row changed: %+v", home)
	}
}

func TestEnrollSiteRefusesBadFields(t *testing.T) {
	ctx := context.Background()
	s := tunnelStore(t)
	for name, mut := range map[string]func(*SiteEnrollment){
		"no id":                  func(e *SiteEnrollment) { e.ID = "" },
		"no key id":              func(e *SiteEnrollment) { e.HostKeyID = "" },
		"no endpoint":            func(e *SiteEnrollment) { e.Endpoint = "" },
		"credentials in url":     func(e *SiteEnrollment) { e.Endpoint = "http://u:p@10.66.0.2:8093" },
		"a hostname":             func(e *SiteEnrollment) { e.Endpoint = "http://site.example.org:8093" },
		"https":                  func(e *SiteEnrollment) { e.Endpoint = "https://10.66.0.2:8093" },
		"https to a name":        func(e *SiteEnrollment) { e.Endpoint = "https://site.example.org:8093" },
		"localhost":              func(e *SiteEnrollment) { e.Endpoint = "http://localhost:8093" },
		"loopback":               func(e *SiteEnrollment) { e.Endpoint = "http://127.0.0.1:8093" },
		"outside the tunnel":     func(e *SiteEnrollment) { e.Endpoint = "http://10.67.0.2:8093" },
		"a private lan address":  func(e *SiteEnrollment) { e.Endpoint = "http://192.168.1.5:8093" },
		"home's own address":     func(e *SiteEnrollment) { e.Endpoint = "http://10.66.0.1:8093" },
		"the network address":    func(e *SiteEnrollment) { e.Endpoint = "http://10.66.0.0:8093" },
		"the broadcast":          func(e *SiteEnrollment) { e.Endpoint = "http://10.66.0.3:8093" },
		"a guest pool address":   func(e *SiteEnrollment) { e.Endpoint = "http://10.200.0.2:8093" },
		"no port":                func(e *SiteEnrollment) { e.Endpoint = "http://10.66.0.2" },
		"port zero":              func(e *SiteEnrollment) { e.Endpoint = "http://10.66.0.2:0" },
		"port too big":           func(e *SiteEnrollment) { e.Endpoint = "http://10.66.0.2:70000" },
		"port not a number":      func(e *SiteEnrollment) { e.Endpoint = "http://10.66.0.2:http" },
		"a path":                 func(e *SiteEnrollment) { e.Endpoint = "http://10.66.0.2:8093/x" },
		"ipv6":                   func(e *SiteEnrollment) { e.Endpoint = "http://[::1]:8093" },
		"an ipv4-mapped address": func(e *SiteEnrollment) { e.Endpoint = "http://[::ffff:10.66.0.2]:8093" },
		"not http":               func(e *SiteEnrollment) { e.Endpoint = "ftp://10.66.0.2" },
		"capacity not json":      func(e *SiteEnrollment) { e.Capacity = "eight" },
		"id with a space":        func(e *SiteEnrollment) { e.ID = "node a" },
	} {
		e := enrollment()
		mut(&e)
		if _, _, err := s.EnrollSite(ctx, e); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if sites, _ := s.Sites(ctx); len(sites) != 1 {
		t.Fatalf("a refused enrolment wrote a row: %+v", sites)
	}
}

func TestEnrollSiteAcceptsHTTPSToAName(t *testing.T) {
	s := tunnelStore(t)
	e := enrollment()
	e.Endpoint = "https://site.example.org:8093"
	if _, _, err := s.EnrollSite(context.Background(), e); err != nil {
		t.Fatal(err)
	}
}

func TestWithNoTunnelNoEndpointIsValidAndEnrolmentIsRefusedTyped(t *testing.T) {
	s := newStore(t) // no SetTunnel: no seam configured
	_, _, err := s.EnrollSite(context.Background(), enrollment())
	if !errors.Is(err, ErrNoTunnel) {
		t.Fatalf("err = %v, want ErrNoTunnel", err)
	}
	if sites, _ := s.Sites(context.Background()); len(sites) != 1 {
		t.Fatalf("a refused enrolment wrote a row: %+v", sites)
	}
}

func TestTunnelFromEnvReadsTheNetAndHomesAddressAndNothingElseIsATunnel(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	tn := TunnelFromEnv(get(map[string]string{"VMCTL_TUNNEL_NET": "10.66.0.0/30", "CHOIR_RELAY_INGRESS_IP": "10.66.0.1"}))
	if !tn.Configured() || tn.Home.String() != "10.66.0.1" || tn.Net.String() != "10.66.0.0/30" {
		t.Fatalf("tunnel = %+v", tn)
	}
	for _, m := range []map[string]string{
		nil,
		{"VMCTL_TUNNEL_NET": "10.66.0.0/30"},
		{"CHOIR_RELAY_INGRESS_IP": "10.66.0.1"},
		{"VMCTL_TUNNEL_NET": "garbage", "CHOIR_RELAY_INGRESS_IP": "10.66.0.1"},
		{"VMCTL_TUNNEL_NET": "10.66.0.0/30", "CHOIR_RELAY_INGRESS_IP": "10.99.0.1"}, // home outside its own net
	} {
		if TunnelFromEnv(get(m)).Configured() {
			t.Errorf("%v is a tunnel", m)
		}
	}
}

func TestACheckOfTheStoredEndpointRefusesARowWrittenByHand(t *testing.T) {
	ctx := context.Background()
	s := tunnelStore(t)
	if _, _, err := s.EnrollSite(ctx, enrollment()); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckEndpoint("http://10.66.0.2:8093"); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckEndpoint("https://evil.example:443"); err == nil {
		t.Fatal("a hand-written endpoint passed")
	}
}

// An enrolment and a placement onto the site must serialize: the placement's
// foreign-key check and the enrolment's row lock are the same row.
func TestEnrollSiteWaitsForAPlacementBeingWrittenOntoTheSite(t *testing.T) {
	ctx := context.Background()
	s := tunnelStore(t)
	if _, _, err := s.EnrollSite(ctx, enrollment()); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO placements (computer_id, site_id, epoch, state, updated_at) VALUES ('computer-race', 'node-a', 1, 'placed', now())`); err != nil {
		t.Fatal(err)
	}
	e := enrollment()
	e.Endpoint = "http://10.66.0.2:8094"
	var wg sync.WaitGroup
	var enrollErr error
	done := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _, enrollErr = s.EnrollSite(ctx, e)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("the enrolment did not wait for the uncommitted placement")
	case <-time.After(500 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if !errors.Is(enrollErr, ErrSiteInUse) {
		t.Fatalf("enrol after the placement committed = %v, want ErrSiteInUse", enrollErr)
	}
}

func TestSchemaAddsTheEndpointColumnToAnOlderSitesTable(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE sites DROP COLUMN endpoint`); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	home, err := s.Site(ctx, HomeSiteID)
	if err != nil || home.Endpoint != "" {
		t.Fatalf("home after the column was re-added = %+v %v", home, err)
	}
}
