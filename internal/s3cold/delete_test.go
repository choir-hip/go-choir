package s3cold

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Ways a delete could fail: it is not signed or goes to another key; an absent
// object is an error, so an interrupted clean-up can never finish; a refusal
// is reported as done; a passing 503 ends it.
func TestDeleteObject(t *testing.T) {
	var codes []int
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/bucket/choir-cold/x/1.tar" || r.URL.RawQuery != "" || !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") {
			t.Errorf("%s %s auth=%t", r.Method, r.URL, r.Header.Get("Authorization") != "")
		}
		w.WriteHeader(codes[min(calls, len(codes)-1)])
		calls++
	}))
	defer srv.Close()
	c := newTestS3Client(t, srv, "bucket", "key", "secret", "")
	for _, tc := range []struct {
		codes []int
		ok    bool
		calls int
	}{{[]int{204}, true, 1}, {[]int{404}, true, 1}, {[]int{503, 204}, true, 2}, {[]int{403}, false, 1}} {
		codes, calls = tc.codes, 0
		if err := c.DeleteObject(context.Background(), "choir-cold/x/1.tar"); (err == nil) != tc.ok || calls != tc.calls {
			t.Errorf("%v: err=%v calls=%d", tc.codes, err, calls)
		}
	}
}
