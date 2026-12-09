package platform

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The by-id capture read serves public captures to any bound guest, as
// before. A capture whose labels are owner-private is served only to a
// host-internal caller or to a guest of the capture's own owner; to anyone
// else the answer is the one for an id that does not exist, so the route does
// not confirm that a private capture exists.
func TestCaptureReadRefusesAnOwnerPrivateCaptureToOtherOwners(t *testing.T) {
	mem := objectgraph.NewMemoryStore()
	svc := objectgraph.NewService(objectgraph.Config{Memory: mem, Durable: mem})
	defer svc.Close()
	h := NewObjectGraphHandler(svc, mem)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{
		"10.200.1.2": {Found: true, UserID: "paper-owner", ComputerID: "computer-paper"},
		"10.200.1.3": {Found: true, UserID: "paper-owner", ComputerID: "computer-paper-2"},
		"10.200.9.9": {Found: true, UserID: "reader-owner", ComputerID: "computer-reader"},
	}); err != nil {
		t.Fatal(err)
	}
	h.ConfigureCaptureBodies(t.TempDir())
	write := func(url string) string {
		items := []sourcegraph.CaptureItem{{Item: sources.Item{ID: url, SourceID: "rss:example", SourceType: sources.SourceTypeRSS,
			Title: "T", Body: "Body text", URL: url, FetchedAt: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)}}}
		raw, _ := json.Marshal(CaptureWriteRequest{OwnerID: "paper-owner", ComputerID: "computer-paper", Items: items})
		req := httptest.NewRequest(http.MethodPost, "/internal/platform/captures", bytes.NewReader(raw))
		req.RemoteAddr = "10.200.1.2:40000"
		rec := httptest.NewRecorder()
		h.HandleCaptures(rec, req)
		var wrote CaptureWriteResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &wrote); rec.Code != http.StatusOK || err != nil || wrote.New != 1 {
			t.Fatalf("write = %d %s", rec.Code, rec.Body)
		}
		return wrote.Captured[0].CaptureID
	}
	publicID := write("https://example.com/public")
	privateID := write("https://example.com/private")
	obj, err := svc.GetObject(t.Context(), privateID)
	if err != nil {
		t.Fatal(err)
	}
	obj.Metadata = types.StampMetadataLabels(obj.Metadata, types.NewLabelSet(types.OwnerPrivateLabel("capture")))
	if err := mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
	missingID := privateID[:len(privateID)-1] + "0"
	if missingID == privateID {
		missingID = privateID[:len(privateID)-1] + "1"
	}

	read := func(id, from string, mutate func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/"+id, nil)
		req.RemoteAddr = from + ":40000"
		if mutate != nil {
			mutate(req)
		}
		rec := httptest.NewRecorder()
		h.HandleCaptureRead(rec, req)
		return rec
	}
	missing := read(missingID, "10.200.9.9", nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("setup: a missing id = %d %s, want 404", missing.Code, missing.Body)
	}
	internal := func(r *http.Request) { r.RemoteAddr = "127.0.0.1:40000"; r.Header.Set("X-Internal-Caller", "true") }
	viaProxy := func(owner string) func(*http.Request) {
		return func(r *http.Request) { internal(r); r.Header.Set(guestident.HeaderBoundOwner, owner) }
	}

	// (a) another owner's guest: the answer of a missing id, body for body.
	other := read(privateID, "10.200.9.9", nil)
	if other.Code != http.StatusNotFound || other.Body.String() != missing.Body.String() {
		t.Fatalf("(a) other owner's guest read a private capture: %d %s (missing id answers %d %s)", other.Code, other.Body, missing.Code, missing.Body)
	}
	// (a') the same through the proxy, which relays a guest as host-internal and names the guest's owner.
	if rec := read(privateID, "", viaProxy("reader-owner")); rec.Code != http.StatusNotFound || rec.Body.String() != missing.Body.String() {
		t.Fatalf("(a') other owner's guest through the proxy read a private capture: %d %s", rec.Code, rec.Body)
	}
	// (b) its own owner's guests, either computer, direct or through the proxy.
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"own computer":      read(privateID, "10.200.1.2", nil),
		"owner's other one": read(privateID, "10.200.1.3", nil),
		"through the proxy": read(privateID, "", viaProxy("paper-owner")),
	} {
		if rec.Code != http.StatusOK {
			t.Fatalf("(b) %s: %d %s, want 200", name, rec.Code, rec.Body)
		}
	}
	// (c) a host-internal caller.
	if rec := read(privateID, "", internal); rec.Code != http.StatusOK {
		t.Fatalf("(c) host-internal read = %d %s, want 200", rec.Code, rec.Body)
	}
	// (d) a public capture stays readable by another owner's guest.
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"direct":            read(publicID, "10.200.9.9", nil),
		"through the proxy": read(publicID, "", viaProxy("reader-owner")),
	} {
		if rec.Code != http.StatusOK {
			t.Fatalf("(d) public capture, other owner's guest, %s: %d %s, want 200", name, rec.Code, rec.Body)
		}
	}
	// An unbound caller still gets 403, not a capture.
	if rec := read(privateID, "10.200.5.5", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("unbound caller = %d, want 403", rec.Code)
	}
}

// The edges of the owner predicate: what a trusted caller's header may hold,
// an empty owner on either side, and whitespace.
func TestCaptureReadPrivateOwnerPredicateEdges(t *testing.T) {
	mem := objectgraph.NewMemoryStore()
	svc := objectgraph.NewService(objectgraph.Config{Memory: mem, Durable: mem})
	defer svc.Close()
	h := NewObjectGraphHandler(svc, mem)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{
		"10.200.1.2": {Found: true, UserID: "paper-owner", ComputerID: "computer-paper"},
		"10.200.7.7": {Found: true, UserID: "", ComputerID: "computer-nameless"},
		"10.200.8.8": {Found: true, UserID: " paper-owner ", ComputerID: "computer-spaced"},
	}); err != nil {
		t.Fatal(err)
	}
	h.ConfigureCaptureBodies(t.TempDir())
	items := []sourcegraph.CaptureItem{{Item: sources.Item{ID: "i", SourceID: "rss:example", SourceType: sources.SourceTypeRSS,
		Title: "T", Body: "Body text", URL: "https://example.com/p", FetchedAt: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)}}}
	raw, _ := json.Marshal(CaptureWriteRequest{OwnerID: "paper-owner", ComputerID: "computer-paper", Items: items})
	req := httptest.NewRequest(http.MethodPost, "/internal/platform/captures", bytes.NewReader(raw))
	req.RemoteAddr = "10.200.1.2:40000"
	rec := httptest.NewRecorder()
	h.HandleCaptures(rec, req)
	var wrote CaptureWriteResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &wrote); rec.Code != http.StatusOK || err != nil || wrote.New != 1 {
		t.Fatalf("write = %d %s", rec.Code, rec.Body)
	}
	id := wrote.Captured[0].CaptureID
	obj, err := svc.GetObject(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	obj.Metadata = types.StampMetadataLabels(obj.Metadata, types.NewLabelSet(types.OwnerPrivateLabel("capture")))
	if err := mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
	read := func(from string, headers ...string) int {
		req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/"+id, nil)
		req.RemoteAddr = from + ":40000"
		if len(headers) > 0 || from == "" {
			req.RemoteAddr = "127.0.0.1:40000"
			req.Header.Set("X-Internal-Caller", "true")
		}
		for _, v := range headers {
			req.Header.Add(guestident.HeaderBoundOwner, v)
		}
		rec := httptest.NewRecorder()
		h.HandleCaptureRead(rec, req)
		return rec.Code
	}
	// (a) two header values, even when both are the owner's, are refused.
	if code := read("", "paper-owner", "paper-owner"); code != http.StatusNotFound {
		t.Fatalf("(a) two header values = %d, want 404", code)
	}
	if code := read("", ""); code != http.StatusNotFound {
		t.Fatalf("an empty header value = %d, want 404", code)
	}
	// (c) whitespace around the header value and around the bound owner.
	if code := read("", "  paper-owner \t"); code != http.StatusOK {
		t.Fatalf("(c) a padded header value = %d, want 200", code)
	}
	if code := read("10.200.8.8"); code != http.StatusOK {
		t.Fatalf("(c) a guest bound to a padded owner id = %d, want 200", code)
	}

	obj.OwnerID = " paper-owner "
	if err := mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
	if code := read("", "paper-owner"); code != http.StatusOK {
		t.Fatalf("(c) a capture whose stored owner id is padded = %d, want 200", code)
	}

	// (b) a capture with an empty owner id is read by no guest and no header.
	obj.OwnerID = " "
	if err := mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
	if code := read("", ""); code != http.StatusNotFound {
		t.Fatalf("(b) empty owner, empty header = %d, want 404", code)
	}
	if code := read("", " "); code != http.StatusNotFound {
		t.Fatalf("(b) empty owner, blank header = %d, want 404", code)
	}
	if code := read("10.200.7.7"); code != http.StatusNotFound {
		t.Fatalf("(b) empty owner, a guest with an empty owner id = %d, want 404", code)
	}
	if code := read("10.200.1.2"); code != http.StatusNotFound {
		t.Fatalf("(b) empty owner, another owner's guest = %d, want 404", code)
	}
}
