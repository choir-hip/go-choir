package vmctl

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Station P5 of docs/design/the-paper-on-a-site-2026-12-07.md: a computer on a
// site reports the release it runs (POST /internal/vmctl/computers/effective-release,
// at every boot, agentcore/runtime.go:1353). The failure list, at the handler
// with the real resolver and the real (site, address) binding of relayedWorld:
//
//  1. the relayed guest reports for the computer its pair binds to, and the
//     report is recorded on that computer's ownership;
//  2. it cannot report for another computer: a site's other guest, home's
//     computer at the same address, a computer it makes up;
//  3. an address no site binds, and a pair a home guest forges, report nothing;
//  4. X-Internal-Caller on a relayed request is not authority.

func relayedReport(site, addr, computerID string, extraHeaders map[string]string) *http.Request {
	body, _ := json.Marshal(EffectiveReleaseReport{ComputerID: computerID, Release: ReportedRelease{ReleaseDigest: strings.Repeat("a", 64), BuildCommit: strings.Repeat("d", 40)}})
	r := asRelayed("POST", "/internal/vmctl/computers/effective-release", site, addr)
	r.Body = httptest.NewRequest("POST", "/", bytes.NewReader(body)).Body
	for k, v := range extraHeaders {
		r.Header.Set(k, v)
	}
	return r
}

func TestARelayedGuestReportsItsReleaseOnlyForTheComputerItsPairBinds(t *testing.T) {
	w := newRelayedWorld(t)
	seedOwnership(w.h.registry, "user-a", "computer-a", "http://10.200.0.2:8085", VMStateStopped)
	seedOwnership(w.h.registry, "user-b", "computer-b", "http://10.200.0.3:8085", VMStateStopped)
	report := func(r *http.Request) int {
		rec := httptest.NewRecorder()
		w.h.HandleEffectiveReleaseReport(rec, r)
		return rec.Code
	}
	reported := func(computerID string) bool {
		w.h.registry.mu.Lock()
		defer w.h.registry.mu.Unlock()
		own := w.h.registry.byComputerIDLocked(computerID)
		return own != nil && own.ReportedRelease != nil
	}

	// 2 and 3 first, then check nothing was written; 4 with the marker set.
	for _, c := range []struct {
		what, site, addr, computer string
		headers                    map[string]string
	}{
		{"another site's computer", "site-a", "10.200.0.2", "computer-b", nil},
		{"home's computer at the same address", "site-a", "10.200.0.2", "computer-home", nil},
		{"a computer it makes up", "site-a", "10.200.0.2", "computer-x", nil},
		{"an address no site binds", "site-c", "10.200.0.2", "computer-a", nil},
		{"the internal marker, naming another computer", "site-a", "10.200.0.2", "computer-b", map[string]string{"X-Internal-Caller": "true"}},
	} {
		if code := report(relayedReport(c.site, c.addr, c.computer, c.headers)); code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", c.what, code)
		}
	}
	// A home guest that forges the pair is no guest at all.
	forged := relayedReport("site-a", "10.200.0.2", "computer-a", nil)
	forged.RemoteAddr = "10.200.0.2:5000"
	if code := report(forged); code != http.StatusForbidden {
		t.Errorf("a forged pair from a home guest: %d, want 403", code)
	}
	if reported("computer-a") || reported("computer-b") {
		t.Fatal("a refused report was recorded")
	}

	// 1. its own.
	if code := report(relayedReport("site-a", "10.200.0.2", "computer-a", nil)); code != http.StatusOK {
		t.Fatalf("site-a's guest reporting computer-a: %d", code)
	}
	if !reported("computer-a") {
		t.Fatal("the report was not recorded on computer-a")
	}
	if reported("computer-b") {
		t.Fatal("the report was recorded on the wrong computer")
	}
}
