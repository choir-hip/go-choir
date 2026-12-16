package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// Station S5a2, the wiring. Failure list:
//  1. With no catalog the supervisor loop runs and does nothing (no row, no
//     panic) and stops with its context.
//  2. With a catalog the loop places it once through the one placer, and a
//     site home cannot reach (no instruction key) leaves the row placed and
//     the loop alive: an unreachable site is never a reason to stop vmctl.

func serviceHomeStore(t *testing.T) *placement.Store {
	t.Helper()
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	s := placement.NewStore(db)
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a', 'platform-server', 'site', 'active', 1, now())`); err != nil {
		t.Fatal(err)
	}
	return s
}

func stopsWithin(t *testing.T, cancel context.CancelFunc, done <-chan struct{}) {
	t.Helper()
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the supervisor loop did not stop with its context")
	}
}

func TestServiceSupervisorWithNoCatalogDoesNothing(t *testing.T) {
	t.Setenv("VMCTL_SERVICE_CATALOG", "")
	s := serviceHomeStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	done, _ := startServiceSupervisor(ctx, setUpServiceHome(s, "node-b", nil), s, "node-b")
	select {
	case <-done:
		t.Fatal("the loop ended by itself")
	case <-time.After(100 * time.Millisecond):
	}
	rows, err := s.ListServices(context.Background(), true)
	if err != nil || len(rows) != 0 {
		t.Fatalf("%v %v", rows, err)
	}
	stopsWithin(t, cancel, done)
}

func TestServiceSupervisorPlacesTheCatalogOnceAndSurvivesAnUnreachableSite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	row := `{"name":"probe","image":"abcdfghijklmnpqrsvwxyz0123456789","site":"node-a","vcpu":1,"mem_mib":256,"disk_gib":1,"guest_port":8085,"persistence":"cache","reach":{},"desired":"running"}`
	if err := os.WriteFile(path, []byte(`{"schema":1,"services":[`+row+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VMCTL_SERVICE_CATALOG", path)
	t.Setenv("VMCTL_INSTRUCTION_KEY_FILE", "")
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	s := serviceHomeStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	done, _ := startServiceSupervisor(ctx, setUpServiceHome(s, "node-b", nil), s, "node-b")
	deadline := time.Now().Add(10 * time.Second)
	for {
		rows, _ := s.ListServices(context.Background(), false)
		if len(rows) == 1 && rows[0].SiteID == "node-a" && rows[0].Epoch == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the catalog was not placed: %v", rows)
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case <-done:
		t.Fatal("the loop ended by itself")
	case <-time.After(100 * time.Millisecond):
	}
	stopsWithin(t, cancel, done)
}

// Case 24 (S7a): the production server has the three operator routes on the home
// role and none on a site (which passes no operator).
func TestServiceOperatorRoutesAreOnHomeAndNotOnASite(t *testing.T) {
	t.Setenv("VMCTL_SERVICE_CATALOG", "")
	t.Setenv("PORT", "0")
	defer hostauth.SetForTesting(hostauth.ModeEnforce, "tok-0123456789abcdef0123456789abcdef")()
	s := serviceHomeStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	done, op := startServiceSupervisor(ctx, setUpServiceHome(s, "node-b", nil), s, "node-b")
	defer stopsWithin(t, cancel, done)
	call := func(srv *server.Server, method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:5000"
		req.Header.Set(hostauth.Header, "tok-0123456789abcdef0123456789abcdef")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code
	}
	home := server.NewServer("vmctl", "0")
	registerServiceOperator(home, op)
	site := server.NewServer("vmctl", "0")
	registerServiceOperator(site, nil)
	// A body no route accepts: the route answers 400, a mux with no route answers 404.
	for _, c := range []struct {
		method, path, body string
		home               int
	}{
		{"GET", "/internal/vmctl/services", "", http.StatusOK},
		{"POST", "/internal/vmctl/services/nope/stop", `[]`, http.StatusBadRequest},
		{"POST", "/internal/vmctl/services/nope/start", `[]`, http.StatusBadRequest},
	} {
		if got := call(home, c.method, c.path, c.body); got != c.home {
			t.Fatalf("home: %s %s: %d, want %d", c.method, c.path, got, c.home)
		}
		if got := call(site, c.method, c.path, c.body); got != http.StatusNotFound {
			t.Fatalf("a site answered %s %s with %d", c.method, c.path, got)
		}
	}
}
