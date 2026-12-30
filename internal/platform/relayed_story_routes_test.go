package platform

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Station P3 of docs/design/the-paper-on-a-site-2026-12-07.md: the four story
// routes (support verdicts, story relations, story entities, entity
// candidates) are relayed to home. The failure list, through a REAL relay and
// ingress in front of the real handlers (newBootRig):
//
//  1. each route is relayed for POST and refused at the door for every other
//     method;
//  2. the caller is the computer home binds the relay's attested (site,
//     address) pair to: a body that names another owner, or another computer
//     of the same owner, is refused by the handler (403), whatever the guest
//     adds to the request;
//  3. a guest the pair does not bind (another site at the same address) is
//     refused (403) with its own body;
//  4. a forged pair or a host-internal marker the guest sets is not believed
//     (newBootRig's call() sends both on every request);
//  5. the bound guest, naming itself, is past the identity gate and reaches
//     the service (answered by the service's own validation, 400, not 403);
//  6. a local caller is judged as before (requireInternalOrBoundGuestWrite
//     unchanged: TestARelayedWriteIsBoundToTheOwnerAndComputerItNames, and
//     internal/proxy's story tests).

var storyRoutes = []string{
	types.StoryVerdictsPath,
	types.StoryRelationsPath,
	types.FrontEditionPath,
	types.EventProjectionPath,
	types.StoryEntitiesPath,
	types.StoryEntityCandidatesPath,
}

func storyBody(owner, computer string) []byte {
	b, _ := json.Marshal(map[string]any{"owner_id": owner, "computer_id": computer})
	return b
}

func isDoorRefusal(body []byte) bool {
	return strings.Contains(string(body), "service_restricted")
}

func TestTheStoryRoutesAreRelayedForPostAndRefusedForOtherMethods(t *testing.T) {
	r := newBootRig(t, "site-a")
	if err := r.f.handler.ConfigureGuestBinding(fakeGuestLookup{"site-a/127.0.0.1": {Found: true, UserID: "owner-a", ComputerID: "computer-a"}}); err != nil {
		t.Fatal(err)
	}
	for _, path := range storyRoutes {
		code, body := r.call(t, "site-a", "POST", path, "", storyBody("owner-a", "computer-a"))
		if isDoorRefusal(body) {
			t.Errorf("POST %s is refused at the door: %d %s", path, code, body)
		}
		// Past the identity gate, FrontEdition enforces Paper authority before
		// payload validation (403); the other story routes judge the empty body (400).
		if path == types.FrontEditionPath || path == types.EventProjectionPath {
			if code != http.StatusForbidden || !strings.Contains(string(body), "only the Paper computer may commit") {
				t.Errorf("POST %s by non-Paper bound guest: %d %s, want the service's 403 Paper-only refusal", path, code, body)
			}
		} else if code != http.StatusBadRequest {
			t.Errorf("POST %s by the bound guest naming itself: %d %s, want the service's 400", path, code, body)
		}
		for _, method := range []string{"GET", "PUT", "DELETE", "PATCH"} {
			code, body := r.call(t, "site-a", method, path, "", nil)
			if code != http.StatusForbidden || !isDoorRefusal(body) {
				t.Errorf("%s %s: %d %s, want the door's service_restricted", method, path, code, body)
			}
		}
	}
}

func TestAStoryRouteWritesOnlyAsTheComputerThePairBindsTo(t *testing.T) {
	r := newBootRig(t, "site-a", "site-b")
	if err := r.f.handler.ConfigureGuestBinding(fakeGuestLookup{"site-a/127.0.0.1": {Found: true, UserID: "owner-a", ComputerID: "computer-a"}}); err != nil {
		t.Fatal(err)
	}
	for _, path := range storyRoutes {
		for _, c := range []struct{ what, owner, computer string }{
			{"another owner", "owner-b", "computer-a"},
			{"another computer of the same owner", "owner-a", "computer-b"},
			{"another owner and computer", "owner-b", "computer-b"},
			{"no owner", "", "computer-a"},
			{"no computer", "owner-a", ""},
		} {
			code, body := r.call(t, "site-a", "POST", path, "", storyBody(c.owner, c.computer))
			if code != http.StatusForbidden || isDoorRefusal(body) {
				t.Errorf("%s naming %s: %d %s, want the handler's 403", path, c.what, code, body)
			}
		}
		// A site the address is not bound on is no guest at all, whatever
		// its body says (the same address on another site is another identity).
		code, body := r.call(t, "site-b", "POST", path, "", storyBody("owner-a", "computer-a"))
		if code != http.StatusForbidden || isDoorRefusal(body) {
			t.Errorf("%s from an unbound site naming the bound computer: %d %s, want the handler's 403", path, code, body)
		}
	}
}
