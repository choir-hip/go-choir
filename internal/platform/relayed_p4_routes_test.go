package platform

import (
	"bytes"
	"encoding/json"
	"net/http"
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
	digest := strings.Repeat("a", 64)
	own, _ := json.Marshal(snapshotRootRequest{ComputerID: r.f.computerID, Root: digest, HeadSequence: 1, Chunks: []string{strings.Repeat("b", 64)}})
	other, _ := json.Marshal(snapshotRootRequest{ComputerID: "computer-other", Root: digest, HeadSequence: 1, Chunks: []string{strings.Repeat("b", 64)}})

	// 1. past the door and the capability: the service refuses a root that
	// names a chunk the host does not hold (409), which is its own answer.
	code, body := r.call(t, "site-a", "PUT", path, r.token, own)
	if doorRefused(body) || code != http.StatusConflict {
		t.Errorf("PUT by the placed computer: %d %s, want the service's 409 for a chunk it does not hold", code, body)
	}
	// 2. no capability.
	if code, body := r.call(t, "site-a", "PUT", path, "", own); code != http.StatusForbidden || doorRefused(body) {
		t.Errorf("no capability: %d %s, want the handler's 403", code, body)
	}
	// 3. the wrong site.
	code, body = r.call(t, "site-b", "PUT", path, r.token, own)
	// authorizeFileCAS answers a bool, so the fence's typed refusal is a plain
	// 403 here; what matters is that the service was not reached (not a 409).
	if code != http.StatusForbidden || doorRefused(body) || !strings.Contains(string(body), "computer capability required") {
		t.Errorf("site-b with site-a's capability: %d %s, want the handler's 403", code, body)
	}
	// 4. another computer's name in the body.
	if code, body := r.call(t, "site-a", "PUT", path, r.token, other); code != http.StatusForbidden || doorRefused(body) {
		t.Errorf("a body naming another computer: %d %s, want the handler's 403", code, body)
	}
	// 5. other methods stay closed at the door.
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
	if code, body := r.call(t, "site-a", "PUT", path, r.token, other); code != http.StatusForbidden || doorRefused(body) {
		t.Errorf("a record for another computer: %d %s, want the handler's 403", code, body)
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

	// The placed computer: the service answers, the chunk is not held (404).
	if code, body := r.call(t, "site-a", "HEAD", path, r.token, nil); code != http.StatusNotFound || doorRefused(body) {
		t.Errorf("HEAD by the placed computer: %d %s, want the service's 404", code, body)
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
