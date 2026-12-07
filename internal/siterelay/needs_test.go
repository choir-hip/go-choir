package siterelay

import (
	"net/http"
	"strings"
	"testing"
)

// Failure list of the need table (G1):
//  1. a need naming a service the allowlist does not know (a typo, a port the
//     relay never carries) fails here, so the table cannot name a route nobody
//     can check;
//  2. a need with no method or reason, or a path that is not absolute;
//  3. the platform classes need the publication route; an ordinary class none;
//  4. Closed reads Allowed: a need that the allowlist carries is not closed.
func TestNeedTablesNameKnownServicesAndSayWhy(t *testing.T) {
	for _, tbl := range [][]Need{platformNeeds, limits} {
		for _, n := range tbl {
			if _, ok := relayedRoutes[n.Service]; !ok {
				t.Errorf("%s: service %d is not one the allowlist knows", n, n.Service)
			}
			if n.Method == "" || n.Why == "" || !strings.HasPrefix(n.Path, "/") {
				t.Errorf("need %+v is malformed", n)
			}
		}
	}
}

func TestPlatformClassesNeedPublicationAndOthersNone(t *testing.T) {
	for _, class := range []string{"critical_protected", "public_platform"} {
		found := false
		needs, known := NeedsOf(class)
		if !known {
			t.Errorf("%s is not a known class", class)
		}
		for _, n := range needs {
			if n.Method == http.MethodPost && n.Path == "/internal/platform/texture/publications" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s does not need the publication route", class)
		}
	}
	for _, class := range []string{"primary", "premium_always_on", "test"} {
		if n, known := NeedsOf(class); !known || len(n) != 0 {
			t.Errorf("%q needs %v (known %v), want a known class that needs nothing", class, n, known)
		}
	}
	for _, class := range []string{"", "  ", "unknown-class", "Critical_Protected"} {
		if _, known := NeedsOf(class); known {
			t.Errorf("%q is admitted as a known class", class)
		}
	}
}

func TestClosedAgreesWithAllowed(t *testing.T) {
	// A route the allowlist carries is never closed; one it does not is.
	open := Need{8086, http.MethodPost, "/internal/computers/events/append", "x"}
	shut := Need{8086, http.MethodPost, "/internal/computers/this-route-does-not-exist", "x"}
	got := Closed([]Need{open, shut})
	if len(got) != 1 || got[0] != shut {
		t.Fatalf("Closed = %v, want only %v", got, shut)
	}
	for _, n := range Limits() {
		if Allowed(n.Service, n.Method, n.Path) {
			t.Errorf("limit %s is relayed yet still said", n)
		}
	}
}
