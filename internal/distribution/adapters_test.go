package distribution

import (
	"net/http"
	"testing"
	"time"
)

func TestBoundedHTTPClientDisablesProxy(t *testing.T) {
	client := BoundedHTTPClient(time.Second)
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T, want *http.Transport", client.Transport)
	}
	if tr.Proxy != nil {
		t.Fatal("BoundedHTTPClient transport uses a proxy; no proxy from the environment is required")
	}
}
