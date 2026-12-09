package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// countingLookup counts the vmctl lookups a request makes.
type countingLookup struct {
	inner siteAddrLookup
	n     atomic.Int32
}

func (c *countingLookup) LookupGuestContext(ctx context.Context, id guestident.Identity) (*vmctl.GuestOwnership, error) {
	c.n.Add(1)
	return c.inner.LookupGuestContext(ctx, id)
}

type captureReadFixture struct {
	h      *ObjectGraphHandler
	mem    *objectgraph.MemoryStore
	svc    *objectgraph.Service
	lookup *countingLookup
	id     string // a capture of paper-owner
}

func newCaptureReadFixture(t *testing.T) *captureReadFixture {
	t.Helper()
	mem := objectgraph.NewMemoryStore()
	svc := objectgraph.NewService(objectgraph.Config{Memory: mem, Durable: mem})
	t.Cleanup(func() { _ = svc.Close() })
	h := NewObjectGraphHandler(svc, mem)
	lookup := &countingLookup{inner: siteAddrLookup{
		"10.200.1.2":        ownedBy("paper-owner", "computer-paper"),
		"10.200.9.9":        ownedBy("reader-owner", "computer-reader"),
		"site-a/10.200.0.2": ownedBy("paper-owner", "computer-paper"),
		"site-b/10.200.0.2": ownedBy("reader-owner", "computer-reader"),
	}}
	if err := h.ConfigureGuestBinding(lookup); err != nil {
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
	return &captureReadFixture{h: h, mem: mem, svc: svc, lookup: lookup, id: wrote.Captured[0].CaptureID}
}

// setLabels replaces the capture record's "labels" field with raw JSON.
func (f *captureReadFixture) setLabels(t *testing.T, rawLabels string) {
	t.Helper()
	obj, err := f.svc.GetObject(t.Context(), f.id)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(obj.Metadata, &m); err != nil {
		t.Fatal(err)
	}
	m["labels"] = json.RawMessage(rawLabels)
	obj.Metadata, _ = json.Marshal(m)
	if err := f.mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
}

func (f *captureReadFixture) read(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.h.HandleCaptureRead(rec, req)
	return rec
}

func (f *captureReadFixture) direct(id, from string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/"+id, nil)
	req.RemoteAddr = from + ":40000"
	return req
}

// A read binds its caller once, on the refused path as on the missing-id path,
// so the refusal costs what a missing id costs.
func TestCaptureReadBindsTheCallerOnce(t *testing.T) {
	f := newCaptureReadFixture(t)
	f.setLabels(t, `["owner_private:capture"]`)
	missing := f.id[:len(f.id)-1] + "0"
	if missing == f.id {
		missing = f.id[:len(f.id)-1] + "1"
	}
	f.lookup.n.Store(0)
	miss := f.read(f.direct(missing, "10.200.9.9"))
	if miss.Code != http.StatusNotFound || f.lookup.n.Load() != 1 {
		t.Fatalf("a missing id: %d after %d lookups, want 404 after 1", miss.Code, f.lookup.n.Load())
	}
	f.lookup.n.Store(0)
	refused := f.read(f.direct(f.id, "10.200.9.9"))
	if refused.Code != http.StatusNotFound || refused.Body.String() != miss.Body.String() || f.lookup.n.Load() != 1 {
		t.Fatalf("a refused private capture: %d %s after %d lookups, want the missing id's answer after 1", refused.Code, refused.Body, f.lookup.n.Load())
	}
	f.lookup.n.Store(0)
	if own := f.read(f.direct(f.id, "10.200.1.2")); own.Code != http.StatusOK || f.lookup.n.Load() != 1 {
		t.Fatalf("the owner's own read: %d after %d lookups, want 200 after 1", own.Code, f.lookup.n.Load())
	}
}

// The private test is the union of the parsed labels and the substring the
// corpus list and text routes use, so a label the parser drops still hides the
// capture from another owner.
func TestCaptureReadPrivatePredicateIsTheUnionWithTheCorpusSubstring(t *testing.T) {
	for name, labels := range map[string]string{
		"malformed label":   `["owner_private:"]`,
		"trailing space":    `["owner_private:capture "]`,
		"non-array labels":  `"owner_private:capture"`,
		"object labels":     `{"x":"owner_private:capture"}`,
		"a valid label":     `["owner_private:capture"]`,
		"after a public id": `["world_untrusted","owner_private:capture"]`,
	} {
		f := newCaptureReadFixture(t)
		f.setLabels(t, labels)
		if rec := f.read(f.direct(f.id, "10.200.9.9")); rec.Code != http.StatusNotFound {
			t.Errorf("%s: another owner's guest read it: %d, want 404", name, rec.Code)
		}
		if rec := f.read(f.direct(f.id, "10.200.1.2")); rec.Code != http.StatusOK {
			t.Errorf("%s: its owner's guest: %d, want 200", name, rec.Code)
		}
	}
	// A public capture stays readable.
	f := newCaptureReadFixture(t)
	f.setLabels(t, `["world_untrusted"]`)
	if rec := f.read(f.direct(f.id, "10.200.9.9")); rec.Code != http.StatusOK {
		t.Errorf("a public capture: %d, want 200", rec.Code)
	}
}

// A guest relayed from a site reaches corpusd directly and is bound by its
// (site, address) pair.
func TestCaptureReadOfAPrivateCaptureByARelayedGuest(t *testing.T) {
	f := newCaptureReadFixture(t)
	f.setLabels(t, `["owner_private:capture"]`)
	path := "/internal/platform/captures/" + f.id
	if rec := f.read(relayedRequest(http.MethodGet, path, "site-b", "10.200.0.2")); rec.Code != http.StatusNotFound {
		t.Fatalf("another owner's relayed guest: %d, want 404", rec.Code)
	}
	if rec := f.read(relayedRequest(http.MethodGet, path, "site-a", "10.200.0.2")); rec.Code != http.StatusOK {
		t.Fatalf("the owner's relayed guest: %d, want 200", rec.Code)
	}
}

// editMetadata changes the capture record's metadata fields.
func (f *captureReadFixture) editMetadata(t *testing.T, edit func(m map[string]json.RawMessage)) {
	t.Helper()
	obj, err := f.svc.GetObject(t.Context(), f.id)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(obj.Metadata, &m); err != nil {
		t.Fatal(err)
	}
	edit(m)
	obj.Metadata, _ = json.Marshal(m)
	if err := f.mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
}

// A header only the proxy sets is ignored from every caller that is not the
// host: a guest at the tap, or a guest relayed from a site, that sends it
// (naming the capture's owner) reads as its own bound owner, and does not
// become the host by sending it with the internal marker either.
func TestCaptureReadIgnoresTheBoundOwnerHeaderFromAGuest(t *testing.T) {
	f := newCaptureReadFixture(t)
	f.setLabels(t, `["owner_private:capture"]`)
	path := "/internal/platform/captures/" + f.id
	withHeader := func(r *http.Request, marker bool) *http.Request {
		r.Header.Set(guestident.HeaderBoundOwner, "paper-owner")
		if marker {
			r.Header.Set("X-Internal-Caller", "true")
		}
		return r
	}
	for name, req := range map[string]*http.Request{
		"direct guest":                  withHeader(f.direct(f.id, "10.200.9.9"), false),
		"direct guest, internal marker": withHeader(f.direct(f.id, "10.200.9.9"), true),
		"relayed guest":                 withHeader(relayedRequest(http.MethodGet, path, "site-b", "10.200.0.2"), false),
		"relayed guest, marker":         withHeader(relayedRequest(http.MethodGet, path, "site-b", "10.200.0.2"), true),
	} {
		if rec := f.read(req); rec.Code != http.StatusNotFound {
			t.Errorf("%s sending the bound-owner header read a private capture: %d, want 404", name, rec.Code)
		}
	}
	// The same guests still read their own owner's capture.
	if rec := f.read(withHeader(f.direct(f.id, "10.200.1.2"), false)); rec.Code != http.StatusOK {
		t.Errorf("the owner's own guest with the header: %d, want 200", rec.Code)
	}
}

// The private check comes before anything that could fail differently: a
// private capture whose record or body cannot be read still reads as not found
// to another owner, and a label the raw-text test cannot see (an escaped
// colon) still counts.
func TestCaptureReadPrivateCheckPrecedesTheRecordAndBodyReads(t *testing.T) {
	cases := map[string]func(t *testing.T, f *captureReadFixture){
		"escaped label": func(t *testing.T, f *captureReadFixture) {
			f.setLabels(t, `["owner_private`+"\\"+`u003acapture"]`)
		},
		"malformed record": func(t *testing.T, f *captureReadFixture) {
			f.setLabels(t, `["owner_private:capture"]`)
			f.editMetadata(t, func(m map[string]json.RawMessage) {
				delete(m, "extracted_text_blob_id")
				delete(m, "url")
				delete(m, "fetched_at")
			})
		},
		"missing body": func(t *testing.T, f *captureReadFixture) {
			f.setLabels(t, `["owner_private:capture"]`)
			missing := json.RawMessage(`"sha256:` + "00000000000000000000000000000000000000000000000000000000000000ab" + `"`)
			f.editMetadata(t, func(m map[string]json.RawMessage) {
				m["extracted_text_blob_id"] = missing
				m["blocks_blob_id"] = missing
			})
		},
	}
	for name, setup := range cases {
		f := newCaptureReadFixture(t)
		setup(t, f)
		if rec := f.read(f.direct(f.id, "10.200.9.9")); rec.Code != http.StatusNotFound {
			t.Errorf("%s: another owner's guest got %d %s, want 404", name, rec.Code, rec.Body)
		}
	}
}

// With hostauth enforcing, a loopback request that carries the internal marker
// but not the host credential is not the host: the bound-owner header it sends
// is not read, and it is refused; with the credential, the header it names is
// the owner it reads as.
func TestCaptureReadTrustsTheBoundOwnerHeaderOnlyWithTheHostCredential(t *testing.T) {
	const token = "capture-read-test-token-0123456789abcdef0123456789"
	defer hostauth.SetForTesting(hostauth.ModeEnforce, token)()
	f := newCaptureReadFixture(t)
	f.setLabels(t, `["owner_private:capture"]`)
	readHost := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		hostauth.Middleware(http.HandlerFunc(f.h.HandleCaptureRead)).ServeHTTP(rec, req)
		return rec
	}
	loopback := func(owner string, credential bool) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/"+f.id, nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("X-Internal-Caller", "true")
		if credential {
			req.Header.Set(hostauth.Header, token)
		}
		req.Header.Set(guestident.HeaderBoundOwner, owner)
		return req
	}
	// The marker without the credential: not the host, and not a guest; the
	// header, which here names the capture's owner, buys nothing.
	if rec := readHost(loopback("paper-owner", false)); rec.Code == http.StatusOK {
		t.Fatalf("a loopback request with the marker and no credential read a private capture: %d", rec.Code)
	}
	// With the credential the header is the proxy's, and names the reader.
	if rec := readHost(loopback("reader-owner", true)); rec.Code != http.StatusNotFound {
		t.Fatalf("the proxy naming another owner: %d, want 404", rec.Code)
	}
	if rec := readHost(loopback("paper-owner", true)); rec.Code != http.StatusOK {
		t.Fatalf("the proxy naming the owner: %d, want 200", rec.Code)
	}
}

// A refused private read and a missing id answer with the same headers as
// well as the same status and body.
func TestCaptureReadRefusalHasTheHeadersOfAMissingID(t *testing.T) {
	f := newCaptureReadFixture(t)
	f.setLabels(t, `["owner_private:capture"]`)
	missing := f.id[:len(f.id)-1] + "0"
	if missing == f.id {
		missing = f.id[:len(f.id)-1] + "1"
	}
	a, b := f.read(f.direct(missing, "10.200.9.9")), f.read(f.direct(f.id, "10.200.9.9"))
	if a.Code != http.StatusNotFound || b.Code != http.StatusNotFound {
		t.Fatalf("statuses %d, %d, want 404 for both", a.Code, b.Code)
	}
	if !reflect.DeepEqual(a.Header(), b.Header()) || a.Body.String() != b.Body.String() {
		t.Fatalf("a refused private read differs from a missing id: headers %v vs %v, bodies %q vs %q", b.Header(), a.Header(), b.Body, a.Body)
	}
}
