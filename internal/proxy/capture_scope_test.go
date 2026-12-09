package proxy

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// A guest's GET under /internal/platform/captures/ that names an owner or a
// computer names only its own. corpusd sees the proxy as an internal caller
// and takes those names at face value, so the proxy compares them with the
// binding. A request that names neither (the shared by-id and by-hash reads)
// passes as before. A by-url request that names neither passes the proxy and
// corpusd answers 400 (its own required-parameter check), so the proxy needs
// no rule for omission.
func TestGuestCaptureReadsNameOnlyTheGuestsOwnOwnerAndComputer(t *testing.T) {
	var reached atomic.Int32
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		// corpusd's by-url route requires both names.
		if strings.HasSuffix(r.URL.Path, "/by-url") && (r.URL.Query().Get("owner") == "" || r.URL.Query().Get("computer") == "") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer corpusd.Close()
	guests := map[string]vmctl.GuestOwnership{
		"10.200.1.2": {Found: true, UserID: "paper-owner", ComputerID: "computer-paper"},
		"10.200.9.2": {Found: true, UserID: "reader-owner", ComputerID: "computer-reader"},
	}
	vmctlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RemoteAddr string `json:"remote_addr"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(guests[strings.Split(req.RemoteAddr, ":")[0]])
	}))
	defer vmctlServer.Close()
	handler, _, _ := testProxyEnv(t)
	handler.cfg.CorpusdURL = corpusd.URL
	handler.vmctlClient = vmctl.NewClient(vmctlServer.URL)
	srv := server.NewServer("proxy-test", "0")
	RegisterRoutes(srv, handler)

	const u = "url=https%3A%2F%2Fexample.com%2Fa"
	const p = "/internal/platform/captures/"
	cases := []struct {
		name   string
		method string
		path   string
		from   string
		want   int // 403 refused (corpusd not reached); otherwise corpusd answered this
	}{
		{"1 by-url other owner and computer", "GET", p + "by-url?owner=reader-owner&computer=computer-reader&" + u, "10.200.1.2", 403},
		{"2 by-url own owner, other computer", "GET", p + "by-url?owner=paper-owner&computer=computer-reader&" + u, "10.200.1.2", 403},
		{"3 by-url other owner, own computer", "GET", p + "by-url?owner=reader-owner&computer=computer-paper&" + u, "10.200.1.2", 403},
		{"4 by-url naming neither passes; corpusd answers 400", "GET", p + "by-url?" + u, "10.200.1.2", 400},
		{"5 by-url own values first, other values after", "GET", p + "by-url?owner=paper-owner&computer=computer-paper&owner=reader-owner&computer=computer-reader&" + u, "10.200.1.2", 403},
		{"5b by-url other values first, own after", "GET", p + "by-url?owner=reader-owner&owner=paper-owner&computer=computer-paper&" + u, "10.200.1.2", 403},
		{"6 by-url trimmed own values", "GET", p + "by-url?owner=%20paper-owner%20&computer=%20computer-paper&" + u, "10.200.1.2", 200},
		{"6b by-url other owner after an empty own value", "GET", p + "by-url?owner=&owner=reader-owner&computer=computer-paper&" + u, "10.200.1.2", 403},
		{"6c by-url body-style names, other owner", "GET", p + "by-url?owner_id=reader-owner&" + u, "10.200.1.2", 403},
		{"6d by-url body-style names, other computer", "GET", p + "by-url?computer_id=computer-reader&" + u, "10.200.1.2", 403},
		{"6e by-url body-style names, own", "GET", p + "by-url?owner_id=paper-owner&computer_id=computer-paper&owner=paper-owner&computer=computer-paper&" + u, "10.200.1.2", 200},
		{"6f by-url case-variant key is not the key corpusd reads", "GET", p + "by-url?Owner=reader-owner&owner=paper-owner&computer=computer-paper&" + u, "10.200.1.2", 200},
		{"7 by-id with a stray other owner", "GET", p + "obj:choir.web_capture:x:y?owner=reader-owner", "10.200.1.2", 403},
		{"8 body by hash with a stray other computer", "GET", p + "bodies/abc?computer=computer-reader", "10.200.1.2", 403},
		{"9a search GET other owner", "GET", p + "search?owner=reader-owner&computer=computer-paper", "10.200.1.2", 403},
		{"9b neighbours GET other computer", "GET", p + "neighbours?owner=paper-owner&computer=computer-reader", "10.200.1.2", 403},
		{"9c page GET other owner", "GET", p + "page?owner=reader-owner", "10.200.1.2", 403},
		{"9d near GET other owner", "GET", p + "near?owner_id=reader-owner", "10.200.1.2", 403},
		{"9e edges GET other computer", "GET", p + "edges?computer_id=computer-reader", "10.200.1.2", 403},
		{"9f texts GET other owner", "GET", p + "texts?owner=reader-owner", "10.200.1.2", 403},
		// The POST routes under the prefix are not in the proxy's guest write
		// allowlist (the exact captures path and a few story paths are), so the
		// generic write refusal answers 403 whatever they carry; these rows pin
		// that corpusd is not reached, not the capture read rule.
		{"9g search POST", "POST", p + "search", "10.200.1.2", 403},
		{"9h neighbours POST", "POST", p + "neighbours", "10.200.1.2", 403},
		{"9i page POST", "POST", p + "page", "10.200.1.2", 403},
		{"9j near POST", "POST", p + "near", "10.200.1.2", 403},
		{"9k edges POST", "POST", p + "edges", "10.200.1.2", 403},
		{"9l texts POST", "POST", p + "texts", "10.200.1.2", 403},
		{"10 by-url own owner and computer", "GET", p + "by-url?owner=paper-owner&computer=computer-paper&" + u, "10.200.1.2", 200},
		{"10b by-url, second guest, its own values", "GET", p + "by-url?owner=reader-owner&computer=computer-reader&" + u, "10.200.9.2", 200},
		{"11 by-id, no names, second computer", "GET", p + "obj:choir.web_capture:x:y", "10.200.9.2", 200},
		{"12 body by hash, no names, second computer", "GET", p + "bodies/abc", "10.200.9.2", 200},
		{"14 unbound address, own values", "GET", p + "by-url?owner=paper-owner&computer=computer-paper&" + u, "10.200.5.5", 403},
	}
	for _, c := range cases {
		before := reached.Load()
		req := httptest.NewRequest(c.method, c.path, nil)
		req.RemoteAddr = c.from + ":40000"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		hit := reached.Load() != before
		if rec.Code != c.want {
			t.Errorf("%s: %s %s = %d, want %d", c.name, c.method, c.path, rec.Code, c.want)
		}
		if (c.want == 403) == hit {
			t.Errorf("%s: corpusd reached = %v, want %v", c.name, hit, c.want != 403)
		}
	}
}

// A host-internal caller (loopback, host marker, credential) may name any
// owner and computer on the capture routes.
func TestHostInternalCaptureReadMayNameAnyOwner(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, objectGraphTestToken)()
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, Port: "0", ComputerURL: "http://127.0.0.1:1",
		AuthPublicKeyPath: "/unused/in/test", CorpusdURL: "http://127.0.0.1:1", ObjectGraphInternalAuth: hostauth.ModeEnforce}, pub)
	if err != nil {
		t.Fatal(err)
	}
	var passed bool
	req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/by-url?owner=anyone&computer=any-computer&url=u", nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set(hostauth.MarkerHeader, "true")
	req.Header.Set(hostauth.Header, objectGraphTestToken)
	hostauth.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		passed = h.requirePlatformObjectGraphCaller(r) == nil
	})).ServeHTTP(httptest.NewRecorder(), req)
	if !passed {
		t.Fatal("host-internal caller naming another owner was refused")
	}
}

// Through the proxy corpusd sees every guest as host-internal, so the proxy
// names the owner it bound: an owner-private capture reads as not found to
// another owner's guest and stays readable by its own owner's guest.
func TestGuestPrivateCaptureReadThroughProxyFollowsTheBoundOwner(t *testing.T) {
	mem := objectgraph.NewMemoryStore()
	svc := objectgraph.NewService(objectgraph.Config{Memory: mem, Durable: mem})
	defer svc.Close()
	og := platform.NewObjectGraphHandler(svc, mem)
	og.ConfigureCaptureBodies(t.TempDir())
	corpusMux := http.NewServeMux()
	corpusMux.HandleFunc("/internal/platform/captures", og.HandleCaptures)
	corpusMux.HandleFunc("/internal/platform/captures/", og.HandleCaptureRead)
	corpusd := httptest.NewServer(corpusMux)
	defer corpusd.Close()
	guests := map[string]vmctl.GuestOwnership{
		"10.200.1.2": {Found: true, UserID: "paper-owner", ComputerID: "computer-paper"},
		"10.200.9.2": {Found: true, UserID: "reader-owner", ComputerID: "computer-reader"},
	}
	vmctlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RemoteAddr string `json:"remote_addr"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(guests[strings.Split(req.RemoteAddr, ":")[0]])
	}))
	defer vmctlServer.Close()
	handler, _, _ := testProxyEnv(t)
	handler.cfg.CorpusdURL = corpusd.URL
	handler.vmctlClient = vmctl.NewClient(vmctlServer.URL)
	srv := server.NewServer("proxy-test", "0")
	RegisterRoutes(srv, handler)
	send := func(method, path, from string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.RemoteAddr = from + ":40000"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	raw, _ := json.Marshal(platform.CaptureWriteRequest{OwnerID: "paper-owner", ComputerID: "computer-paper", Items: []sourcegraph.CaptureItem{{Item: sources.Item{
		ID: "i", SourceID: "rss:example", SourceType: sources.SourceTypeRSS, Title: "T", Body: "Body", URL: "https://example.com/p",
		FetchedAt: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)}}}})
	rec := send(http.MethodPost, "/internal/platform/captures", "10.200.1.2", raw)
	var wrote platform.CaptureWriteResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &wrote); rec.Code != http.StatusOK || err != nil || wrote.New != 1 {
		t.Fatalf("write = %d %s", rec.Code, rec.Body)
	}
	id := wrote.Captured[0].CaptureID
	path := "/internal/platform/captures/" + id
	if rec := send(http.MethodGet, path, "10.200.9.2", nil); rec.Code != http.StatusOK {
		t.Fatalf("public capture, other owner's guest = %d, want 200", rec.Code)
	}
	obj, err := svc.GetObject(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	obj.Metadata = types.StampMetadataLabels(obj.Metadata, types.NewLabelSet(types.OwnerPrivateLabel("capture")))
	if err := mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
	if rec := send(http.MethodGet, path, "10.200.9.2", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("private capture, other owner's guest through the proxy = %d %s, want 404", rec.Code, rec.Body)
	}
	if rec := send(http.MethodGet, path, "10.200.1.2", nil); rec.Code != http.StatusOK {
		t.Fatalf("private capture, its owner's guest through the proxy = %d %s, want 200", rec.Code, rec.Body)
	}
}

// What the relay hands corpusd: for a guest, one vmctl lookup and exactly one
// X-Choir-Bound-Owner value, the bound owner's, whatever the guest sent (and
// present, though empty, when the bound owner id is empty); for a host-internal
// caller, no such header and no lookup at all.
func TestRelayNamesTheBoundOwnerToCorpusdOnlyForGuests(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, objectGraphTestToken)()
	var seen [][]string
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Values("X-Choir-Bound-Owner"))
		w.WriteHeader(http.StatusOK)
	}))
	defer corpusd.Close()
	var lookups atomic.Int32
	guests := map[string]vmctl.GuestOwnership{
		"10.200.1.2": {Found: true, UserID: " paper-owner ", ComputerID: "computer-paper"},
		"10.200.7.7": {Found: true, UserID: "", ComputerID: "computer-nameless"},
	}
	vmctlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		var req struct {
			RemoteAddr string `json:"remote_addr"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(guests[strings.Split(req.RemoteAddr, ":")[0]])
	}))
	defer vmctlServer.Close()
	handler, _, _ := testProxyEnv(t)
	handler.cfg.CorpusdURL = corpusd.URL
	handler.cfg.ObjectGraphInternalAuth = hostauth.ModeEnforce
	handler.vmctlClient = vmctl.NewClient(vmctlServer.URL)
	relay := hostauth.Middleware(http.HandlerFunc(handler.HandlePlatformObjectGraph))
	do := func(from string, headers map[string][]string) int {
		req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/obj:choir.web_capture:x:y", nil)
		req.RemoteAddr = from + ":40000"
		for k, vs := range headers {
			for _, v := range vs {
				req.Header.Add(k, v)
			}
		}
		rec := httptest.NewRecorder()
		relay.ServeHTTP(rec, req)
		return rec.Code
	}

	// (f) a client-supplied header never reaches corpusd as given; one lookup.
	seen, lookups = nil, atomic.Int32{}
	if code := do("10.200.1.2", map[string][]string{"X-Choir-Bound-Owner": {"reader-owner", "other"}}); code != http.StatusOK {
		t.Fatalf("guest relay = %d", code)
	}
	if len(seen) != 1 || len(seen[0]) != 1 || seen[0][0] != "paper-owner" {
		t.Fatalf("(f) corpusd saw bound-owner values %v, want the one bound owner", seen)
	}
	if lookups.Load() != 1 {
		t.Fatalf("a guest relay made %d vmctl lookups, want 1", lookups.Load())
	}
	// (e) a bound guest with an empty owner id: the header is there, empty.
	seen = nil
	if code := do("10.200.7.7", nil); code != http.StatusOK {
		t.Fatalf("nameless guest relay = %d", code)
	}
	if len(seen) != 1 || len(seen[0]) != 1 || seen[0][0] != "" {
		t.Fatalf("(e) corpusd saw bound-owner values %v, want one empty value", seen)
	}
	// (d) a host-internal caller: passes, no header, no lookup.
	seen, lookups = nil, atomic.Int32{}
	code := do("127.0.0.1", map[string][]string{hostauth.MarkerHeader: {"true"}, hostauth.Header: {objectGraphTestToken}, "X-Choir-Bound-Owner": {"reader-owner"}})
	if code != http.StatusOK || len(seen) != 1 {
		t.Fatalf("(d) host-internal relay = %d, reached corpusd %d times, want 200 and once", code, len(seen))
	}
	if len(seen[0]) != 0 {
		t.Fatalf("(d) corpusd saw bound-owner values %v from a host-internal caller, want none", seen[0])
	}
	if lookups.Load() != 0 {
		t.Fatalf("(d) a host-internal relay made %d vmctl lookups, want 0", lookups.Load())
	}
}

// A guest vmctl binds with padded owner and computer ids names them unpadded
// in a by-url read, and no other owner.
func TestGuestCaptureReadComparesTheBoundIdsTrimmed(t *testing.T) {
	var reached atomic.Int32
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
	}))
	defer corpusd.Close()
	vmctlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(vmctl.GuestOwnership{Found: true, UserID: " paper-owner ", ComputerID: " computer-paper\t"})
	}))
	defer vmctlServer.Close()
	handler, _, _ := testProxyEnv(t)
	handler.cfg.CorpusdURL = corpusd.URL
	handler.vmctlClient = vmctl.NewClient(vmctlServer.URL)
	srv := server.NewServer("proxy-test", "0")
	RegisterRoutes(srv, handler)
	get := func(query string) (int, bool) {
		before := reached.Load()
		req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/by-url?url=u&"+query, nil)
		req.RemoteAddr = "10.200.1.2:40000"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code, reached.Load() != before
	}
	if code, hit := get("owner=paper-owner&computer=computer-paper"); code != http.StatusOK || !hit {
		t.Fatalf("a padded binding naming its own ids = %d (reached %v), want 200 reached", code, hit)
	}
	if code, hit := get("owner=reader-owner&computer=computer-paper"); code != http.StatusForbidden || hit {
		t.Fatalf("a padded binding naming another owner = %d (reached %v), want 403 not reached", code, hit)
	}
}
