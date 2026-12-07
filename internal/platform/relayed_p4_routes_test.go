package platform

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/keyescrow"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Stations P4 and P5 of docs/design/the-paper-on-a-site-2026-12-07.md: the
// bearer routes a computer on a site needs and the door did not relay. Each is
// tested through a REAL relay and ingress in front of the real handlers, for a
// computer placed on site-a. Failure list common to the bearer routes:
//
//  1. the route is relayed for the method the guest sends (not refused at the
//     door as service_restricted), and the handler's own answer comes back;
//  2. a caller with no capability is refused by the handler (403), whatever
//     X-Internal-Caller and pair headers it sets (the rig sends both);
//  3. a capability issued for site-a presented from site-b is refused with the
//     typed placement_site_mismatch (the site fence runs before any write);
//  4. a capability for this computer does not write for another computer
//     (403);
//  5. the methods the handler does not answer stay closed at the door.

type siteARig struct {
	*bootRig
	token string
}

func newSiteARig(t *testing.T) *siteARig {
	t.Helper()
	r := newBootRig(t, "site-a", "site-b")
	r.f.seedHead(t, r.f.computerID)
	r.f.place(t)
	r.f.moveSite(t, "site-a", placement.StatePlaced, "")
	return &siteARig{bootRig: r, token: r.f.tokenFor(t, "p4-1")}
}

func doorRefused(body []byte) bool { return strings.Contains(string(body), "service_restricted") }

func (r *siteARig) requireSiteMismatch(t *testing.T, what string, code int, body []byte) {
	t.Helper()
	var refusal placement.RefusalBody
	if code != http.StatusForbidden || json.Unmarshal(body, &refusal) != nil || refusal.Code != placement.RefusalCodeSite {
		t.Errorf("%s from site-b with site-a's capability: %d %s, want the typed %s", what, code, body, placement.RefusalCodeSite)
	}
}

func TestTheSnapshotRootRouteIsRelayedUnderTheBearerAndTheSiteFence(t *testing.T) {
	r := newSiteARig(t)
	const path = "/internal/computers/files/snapshot-root"
	chunk := []byte("a chunk of a snapshot")
	sum := sha256.Sum256(chunk)
	held := hex.EncodeToString(sum[:])
	root := strings.Repeat("a", 64)
	req := func(computer string, chunks ...string) []byte {
		b, _ := json.Marshal(snapshotRootRequest{ComputerID: computer, Root: root, HeadSequence: 1, Chunks: chunks})
		return b
	}
	roots := func() int {
		got, err := r.f.store.LiveSnapshotRoots(r.f.ctx, r.f.computerID)
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	// authorizeFileCAS answers a bool, so a refusal is the handler's plain 403
	// "computer capability required" and not the fence's typed code; what is
	// proved is that the service was not reached (no 409, no 201, no row).
	const refusal = "computer capability required"

	// 1. past the door and the capability, a root naming a chunk the host does
	// not hold is the service's 409.
	code, body := r.call(t, "site-a", "PUT", path, r.token, req(r.f.computerID, held))
	if doorRefused(body) || code != http.StatusConflict {
		t.Errorf("PUT naming a chunk the host lacks: %d %s, want the service's 409", code, body)
	}
	// 2. the refusals write nothing: no capability, the wrong site, a body
	// naming another computer.
	for _, c := range []struct {
		what, site, token string
		body              []byte
	}{
		{"no capability", "site-a", "", req(r.f.computerID, held)},
		{"site-b with site-a's capability", "site-b", r.token, req(r.f.computerID, held)},
		{"a body naming another computer", "site-a", r.token, req("computer-other", held)},
	} {
		if code, body := r.call(t, c.site, "PUT", path, c.token, c.body); code != http.StatusForbidden || doorRefused(body) || !strings.Contains(string(body), refusal) {
			t.Errorf("%s: %d %s, want the handler's 403 %q", c.what, code, body, refusal)
		}
	}
	if roots() != 0 {
		t.Fatal("a refused call recorded a root")
	}
	// 3. the real effect: the chunk is uploaded, then the root is recorded.
	chunkPath := "/internal/computers/files/chunks/" + held + "?computer_id=" + r.f.computerID
	if code, body := r.call(t, "site-a", "PUT", chunkPath, r.token, chunk); code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("PUT chunk: %d %s", code, body)
	}
	if code, body := r.call(t, "site-a", "PUT", path, r.token, req(r.f.computerID, held)); code != http.StatusCreated {
		t.Fatalf("PUT root: %d %s", code, body)
	}
	if roots() != 1 {
		t.Fatalf("%d roots recorded, want 1", roots())
	}
	// 4. other methods stay closed at the door.
	for _, m := range []string{"GET", "POST", "DELETE"} {
		if code, body := r.call(t, "site-a", m, path, r.token, nil); code != http.StatusForbidden || !doorRefused(body) {
			t.Errorf("%s: %d %s, want the door's refusal", m, code, body)
		}
	}
}

// keys/escrow: the allowlist said GET POST and the handler answers PUT only
// (platform/key_escrow_http.go:87), which is also the method the guest sends
// (autoputer/key_escrow.go:102), so a computer on a site could never escrow its
// disk key. Beyond the common list: the escrow lands under the capability's
// computer and under no other.
func TestTheKeyEscrowUploadIsRelayedForPutUnderTheBearerAndTheSiteFence(t *testing.T) {
	r := newSiteARig(t)
	f := r.f
	const path = "/internal/computers/keys/escrow"
	escrowPrivate, escrowPublic, err := keyescrow.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.handler.ConfigureKeyEscrow(escrowPrivate, ""); err != nil {
		t.Fatal(err)
	}
	put := func(computerID string) []byte {
		wrapped, err := keyescrow.SealDEK(escrowPublic, computerID, bytes.Repeat([]byte{0x5a}, 32))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(wrapped)
		body, _ := json.Marshal(keyEscrowPutRequest{ComputerID: computerID, Protector: keyescrow.ProtectorCustodian, WrappedKey: string(raw), KeyDigest: wrapped.KeyDigest})
		return body
	}
	own, other := put(f.computerID), put("computer-other")

	// A stranger and the wrong site write nothing.
	if code, body := r.call(t, "site-a", "PUT", path, "", own); code != http.StatusForbidden || doorRefused(body) {
		t.Errorf("no capability: %d %s, want the handler's 403", code, body)
	}
	code, body := r.call(t, "site-b", "PUT", path, r.token, own)
	r.requireSiteMismatch(t, "key escrow", code, body)
	if code, body := r.call(t, "site-a", "PUT", path, r.token, other); code != http.StatusForbidden || doorRefused(body) || !strings.Contains(string(body), "internal caller required") {
		t.Errorf("a record for another computer: %d %s, want the handler's typed 403", code, body)
	}
	if _, _, err := f.store.GetKeyEscrow(f.ctx, f.computerID, keyescrow.ProtectorCustodian); err == nil {
		t.Fatal("a refused call stored an escrow record")
	}
	// The placed computer escrows its own key.
	if code, body := r.call(t, "site-a", "PUT", path, r.token, own); code != http.StatusOK || !strings.Contains(string(body), "escrowed") {
		t.Fatalf("PUT by the placed computer: %d %s", code, body)
	}
	if _, digest, err := f.store.GetKeyEscrow(f.ctx, f.computerID, keyescrow.ProtectorCustodian); err != nil || digest == "" {
		t.Fatalf("the escrow was not stored: %v", err)
	}
	// The handler answers no other method, so the door no longer lists them.
	for _, m := range []string{"GET", "POST", "DELETE"} {
		if code, body := r.call(t, "site-a", m, path, r.token, nil); code != http.StatusForbidden || !doorRefused(body) {
			t.Errorf("%s: %d %s, want the door's refusal", m, code, body)
		}
	}
}

// HEAD on a chunk is "is this chunk already held" (snapshot/http_chunks.go:78).
// It refreshes the chunk's mtime (the GC's grace window), so the handler asks
// the append scope (file_cas_http.go:34-39): a claim is a write.
func TestTheChunkProbeIsRelayedForHeadUnderTheBearerAndTheSiteFence(t *testing.T) {
	r := newSiteARig(t)
	digest := strings.Repeat("c", 64)
	path := "/internal/computers/files/chunks/" + digest + "?computer_id=" + r.f.computerID
	otherPath := "/internal/computers/files/chunks/" + digest + "?computer_id=computer-other"

	// The placed computer: the service answers, the chunk is not held (404),
	// then it is uploaded and the same probe says 200 (the real effect).
	if code, body := r.call(t, "site-a", "HEAD", path, r.token, nil); code != http.StatusNotFound || doorRefused(body) {
		t.Errorf("HEAD by the placed computer: %d %s, want the service's 404", code, body)
	}
	data := []byte("a held chunk")
	sum := sha256.Sum256(data)
	heldDigest := hex.EncodeToString(sum[:])
	heldPath := "/internal/computers/files/chunks/" + heldDigest + "?computer_id=" + r.f.computerID
	if code, body := r.call(t, "site-a", "PUT", heldPath, r.token, data); code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("PUT chunk: %d %s", code, body)
	}
	if code, body := r.call(t, "site-a", "HEAD", heldPath, r.token, nil); code != http.StatusOK {
		t.Errorf("HEAD of a held chunk: %d %s, want 200", code, body)
	}
	// Another computer's namespace does not hold it: its capability is not
	// this one's, so the probe naming it is refused, not answered.
	if code, body := r.call(t, "site-a", "HEAD", "/internal/computers/files/chunks/"+heldDigest+"?computer_id=computer-other", r.token, nil); code != http.StatusForbidden {
		t.Errorf("HEAD naming another computer: %d %s, want 403", code, body)
	}
	// A path that climbs out of the chunk prefix never reaches a handler, raw
	// or encoded: the door refuses it as service_restricted.
	for _, p := range []string{
		"/internal/computers/files/chunks/../keys/escrow",
		"/internal/computers/files/chunks/../../events/append",
		"/internal/computers/files/chunks/%2e%2e/keys/escrow",
		"/internal/computers/files/chunks/..%2fkeys%2fescrow",
		"/internal/computers/files/chunks/a%2f..%2f..%2fkeys%2fescrow",
	} {
		for _, m := range []string{"HEAD", "PUT", "GET"} {
			code, body := r.call(t, "site-a", m, p, r.token, nil)
			// A HEAD answer has no body to read; the others carry the door's code.
			if code != http.StatusForbidden || (m != "HEAD" && !doorRefused(body)) {
				t.Errorf("%s %s: %d %s, want the door's refusal before any handler", m, p, code, body)
			}
		}
	}
	if code, body := r.call(t, "site-a", "HEAD", path, "", nil); code != http.StatusForbidden || doorRefused(body) {
		t.Errorf("no capability: %d %s, want the handler's 403", code, body)
	}
	if code, _ := r.call(t, "site-b", "HEAD", path, r.token, nil); code != http.StatusForbidden {
		t.Errorf("site-b with site-a's capability: %d, want 403", code)
	}
	if code, body := r.call(t, "site-a", "HEAD", otherPath, r.token, nil); code != http.StatusForbidden || doorRefused(body) {
		t.Errorf("a probe naming another computer: %d %s, want the handler's 403", code, body)
	}
	// Writes of a chunk, as before.
	if code, body := r.call(t, "site-a", "PUT", path, "", []byte("x")); code != http.StatusForbidden || doorRefused(body) {
		t.Errorf("PUT without a capability: %d %s, want the handler's 403", code, body)
	}
	for _, m := range []string{"POST", "DELETE"} {
		if code, body := r.call(t, "site-a", m, path, r.token, nil); code != http.StatusForbidden || !doorRefused(body) {
			t.Errorf("%s: %d %s, want the door's refusal", m, code, body)
		}
	}
}

// The escrow body is bounded by the handler (maxKeyEscrowBody), not by the
// relay's cap (hundreds of MiB), before anything is authorized: an oversize
// body from a bound guest and from an unbound one is read no further than the
// cap and refused.
type countingReader struct{ n *int }

func (c countingReader) Read(p []byte) (int, error) {
	if *c.n >= 8<<20 {
		return 0, io.EOF
	}
	*c.n += len(p)
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

func TestTheKeyEscrowBodyIsBoundedBeforeAnyAuthorization(t *testing.T) {
	r := newSiteARig(t)
	f := r.f
	prefix := `{"computer_id":"` + f.computerID + `","protector":"custodian","key_digest":"x","wrapped_key":"`
	for _, c := range []struct {
		what  string
		token string
	}{{"a bound guest", r.token}, {"an unbound caller", ""}} {
		read := 0
		body := io.MultiReader(strings.NewReader(prefix), countingReader{&read})
		req := httptest.NewRequest(http.MethodPut, "/internal/computers/keys/escrow", body)
		req.RemoteAddr = "172.16.0.2:40000"
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		w := httptest.NewRecorder()
		escrowPrivate, _, err := keyescrow.GenerateKeyPair()
		if err != nil {
			t.Fatal(err)
		}
		if err := f.handler.ConfigureKeyEscrow(escrowPrivate, ""); err != nil {
			t.Fatal(err)
		}
		f.handler.HandleKeyEscrow(w, req)
		if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "65536") {
			t.Errorf("%s: %d %s, want a typed 413 naming the cap", c.what, w.Code, w.Body.String())
		}
		if read > maxKeyEscrowBody+(64<<10) {
			t.Errorf("%s: the handler read %d bytes of an endless body, want about %d", c.what, read, maxKeyEscrowBody)
		}
	}
}

// Key delivery shares the bound: an authorized request over the cap is a typed
// 413, and nothing is delivered.
func TestTheKeyDeliveryBodyIsBoundedAndTheRefusalIsTyped(t *testing.T) {
	r := newSiteARig(t)
	f := r.f
	escrowPrivate, _, err := keyescrow.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.handler.ConfigureKeyEscrow(escrowPrivate, ""); err != nil {
		t.Fatal(err)
	}
	read := 0
	prefix := `{"computer_id":"` + f.computerID + `","request_commitment":"c","recipient_public_key":"`
	req := httptest.NewRequest(http.MethodPost, "/internal/computers/keys/realization-delivery", io.MultiReader(strings.NewReader(prefix), countingReader{&read}))
	req.RemoteAddr = "172.16.0.2:40000"
	req.Header.Set("Authorization", "Bearer "+r.token)
	w := httptest.NewRecorder()
	f.handler.HandleRealizationKeyDelivery(w, req)
	if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "65536") {
		t.Fatalf("%d %s, want a typed 413 naming the cap", w.Code, w.Body.String())
	}
	if read > maxKeyEscrowBody+(64<<10) {
		t.Errorf("read %d bytes of an endless body", read)
	}
}

// POST files/held-chunks is the batch form of the HEAD above: which of these
// digests are held. Same bearer, same append scope, same namespace; failure
// list: relayed for POST (the service answers, not the door); no capability, a
// capability issued for another site, or a body naming another computer is
// refused by the handler; it reports a held chunk and not an absent one; every
// other method stays closed at the door.
func TestTheBatchChunkProbeIsRelayedForPostUnderTheBearerAndTheSiteFence(t *testing.T) {
	r := newSiteARig(t)
	const path = "/internal/computers/files/held-chunks"
	data := []byte("a held chunk for the batch probe")
	sum := sha256.Sum256(data)
	heldDigest := hex.EncodeToString(sum[:])
	absent := strings.Repeat("d", 64)
	ask := func(computer string) []byte {
		b, _ := json.Marshal(map[string]any{"computer_id": computer, "digests": []string{heldDigest, absent}})
		return b
	}
	if code, body := r.call(t, "site-a", "PUT", "/internal/computers/files/chunks/"+heldDigest+"?computer_id="+r.f.computerID, r.token, data); code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("PUT chunk: %d %s", code, body)
	}
	code, body := r.call(t, "site-a", "POST", path, r.token, ask(r.f.computerID))
	var out struct {
		Held []string `json:"held"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &out) != nil || len(out.Held) != 1 || out.Held[0] != heldDigest {
		t.Fatalf("POST by the placed computer: %d %s, want 200 listing only the held chunk", code, body)
	}
	for _, c := range []struct {
		what, site, token string
		body              []byte
	}{
		{"no capability", "site-a", "", ask(r.f.computerID)},
		{"site-b with site-a's capability", "site-b", r.token, ask(r.f.computerID)},
		{"a body naming another computer", "site-a", r.token, ask("computer-other")},
	} {
		if code, body := r.call(t, c.site, "POST", path, c.token, c.body); code != http.StatusForbidden {
			t.Errorf("%s: %d %s, want 403", c.what, code, body)
		}
	}
	if code, body := r.call(t, "site-a", "POST", path, "", ask(r.f.computerID)); doorRefused(body) {
		t.Errorf("no capability: %d %s, want the handler's refusal, not the door's", code, body)
	}
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		if code, body := r.call(t, "site-a", m, path, r.token, nil); code != http.StatusForbidden || !doorRefused(body) {
			t.Errorf("%s: %d %s, want the door's refusal", m, code, body)
		}
	}
}
