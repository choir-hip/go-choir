package siterelay

import "testing"

// The batch held-chunks route is on the door's allowlist for POST only. A
// client route with no row here is refused as service_restricted and every
// guest on a site silently falls back (a review found the row dropped by an
// amend while every handler-level test still passed).
func TestTheHeldChunksRouteIsRelayedForPostOnly(t *testing.T) {
	const path = "/internal/computers/files/held-chunks"
	if !Allowed(8086, "POST", path+"?x=1") && !Allowed(8086, "POST", path) {
		t.Fatal("POST files/held-chunks is not relayed")
	}
	for _, m := range []string{"GET", "HEAD", "PUT", "DELETE"} {
		if Allowed(8086, m, path) {
			t.Errorf("%s files/held-chunks is relayed", m)
		}
	}
	if Allowed(8083, "POST", path) || Allowed(8084, "POST", path) {
		t.Error("the route is relayed to a service other than corpusd")
	}
}
