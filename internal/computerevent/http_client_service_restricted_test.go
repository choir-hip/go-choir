package computerevent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The site relay answers a route it does not carry with 403 and the code
// "service_restricted" (siterelay.RefusalFor). The guest client types it, so a
// caller can tell that the placement does not carry the route from a refusal
// of this guest (a capability, a scope), which is a plain 403.
func TestHTTPClientServiceRestrictedIsTyped(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"the relay's typed refusal", `{"error":"this route is not relayed to home","code":"service_restricted"}`, true},
		{"a plain 403", `{"error":"forbidden"}`, false},
		{"another code", `{"error":"stale","code":"site_not_active"}`, false},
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
			status, err := client.DoJSON(context.Background(), http.MethodGet, "/internal/computers/selfdev-builds/x", nil, nil)
			if status != http.StatusForbidden || err == nil {
				t.Fatalf("status %d err %v, want a 403 error", status, err)
			}
			if got := errors.Is(err, ErrServiceRestricted); got != tc.want {
				t.Fatalf("errors.Is(ErrServiceRestricted) = %v, want %v (%v)", got, tc.want, err)
			}
		})
	}
}
