package proxy

import (
	"net/http/httptest"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// A public request cannot carry the admission vmctl sets on its loopback calls
// to the credential routes, nor a relayed-site marker.
func TestIngressStripsAdmissionAndRelayHeaders(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/x", nil)
	for _, h := range []string{placement.HeaderAdmittedEpoch, placement.HeaderAdmittedSite, "X-Choir-Relayed-Site", "X-Choir-Relayed-Guest"} {
		r.Header.Set(h, "forged")
	}
	stripClientSuppliedHeaders(r)
	for _, h := range []string{placement.HeaderAdmittedEpoch, placement.HeaderAdmittedSite, "X-Choir-Relayed-Site", "X-Choir-Relayed-Guest"} {
		if v := r.Header.Get(h); v != "" {
			t.Errorf("%s survived the ingress strip: %q", h, v)
		}
	}
}
