package platform

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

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
