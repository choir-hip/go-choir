package computerevent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Home's fence answers a relayed call from a site that is not the one the
// computer's placement serves with 403 and the code "placement_site_mismatch"
// (internal/placement.RefusalCodeSite). The guest client types it beside the
// stale epoch and the restricted route, so the host build client can tell a
// computer that is moving from a refusal of this guest (station SD1 of
// docs/design/self-development-on-a-site-2026-12-09.md; SD2b reads it as
// transient).
func TestHTTPClientPlacementSiteMismatchIsTyped(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"the fence's typed refusal", `{"error":"placement site mismatch","code":"placement_site_mismatch"}`, true},
		{"a plain 403", `{"error":"computer capability required"}`, false},
		{"another fence code", `{"error":"placement missing","code":"placement_missing"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client, err := NewHTTPClient(server.URL, server.Client(), func(context.Context) (string, error) { return "t", nil }, true)
			if err != nil {
				t.Fatal(err)
			}
			status, err := client.DoJSON(context.Background(), http.MethodPost, "/internal/computers/selfdev-builds", map[string]string{"x": "y"}, nil)
			if status != http.StatusForbidden || err == nil {
				t.Fatalf("status %d err %v, want a 403 error", status, err)
			}
			if got := errors.Is(err, ErrPlacementSiteMismatch); got != tc.want {
				t.Fatalf("errors.Is(ErrPlacementSiteMismatch) = %v, want %v (%v)", got, tc.want, err)
			}
			if errors.Is(err, ErrStalePlacementEpoch) || errors.Is(err, ErrServiceRestricted) {
				t.Fatalf("a site mismatch is neither a stale epoch nor a restricted route: %v", err)
			}
		})
	}
}
