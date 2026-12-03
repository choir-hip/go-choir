package placement

import (
	"context"
	"errors"
	"testing"
)

func enrollment() SiteEnrollment {
	return SiteEnrollment{
		ID: "node-a", HostKeyID: "key-id-a", Endpoint: "http://10.66.0.2:8093",
		Arch: "x86_64", Backend: "firecracker", Capacity: `{"guests":8}`,
	}
}

func TestEnrollSiteCreatesAJoiningSiteRowWithItsEndpoint(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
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
	s := newStore(t)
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
	s := newStore(t)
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
	s := newStore(t)
	if _, _, err := s.EnrollSite(ctx, enrollment()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Ensure(ctx, "computer-on-a", "node-a"); err != nil {
		t.Fatal(err)
	}
	e := enrollment()
	e.Endpoint = "http://10.66.0.9:8093"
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
	s := newStore(t)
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
	s := newStore(t)
	for name, mut := range map[string]func(*SiteEnrollment){
		"no id":                func(e *SiteEnrollment) { e.ID = "" },
		"no key id":            func(e *SiteEnrollment) { e.HostKeyID = "" },
		"no endpoint":          func(e *SiteEnrollment) { e.Endpoint = "" },
		"credentials in url":   func(e *SiteEnrollment) { e.Endpoint = "http://u:p@10.66.0.2:8093" },
		"plain http to a name": func(e *SiteEnrollment) { e.Endpoint = "http://site.example.org:8093" },
		"not http":             func(e *SiteEnrollment) { e.Endpoint = "ftp://10.66.0.2" },
		"capacity not json":    func(e *SiteEnrollment) { e.Capacity = "eight" },
		"id with a space":      func(e *SiteEnrollment) { e.ID = "node a" },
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
	s := newStore(t)
	e := enrollment()
	e.Endpoint = "https://site.example.org:8093"
	if _, _, err := s.EnrollSite(context.Background(), e); err != nil {
		t.Fatal(err)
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
