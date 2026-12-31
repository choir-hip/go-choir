package proxy

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

// Failure list for Slice V4-2 Choir Desk v4 bundles:
//  1. Public route requires auth, omits public cache header, or leaks owner
//     diagnostics (commit SHAs, VM/computer IDs, RSS/disk/WAL/pending routes,
//     non-supported claims).
//  2. Owner route admits signed-out or non-operator callers, or omits no-store.
//  3. Any returned bodyDoc fails ParseV4/ValidateV4 or spokenText drifts from
//     ProjectV4.
//  4. Non-GET/HEAD requests are accepted instead of 405 with Allow: GET, HEAD;
//     HEAD returns a body.
//  5. A panic inside the public cache probe wedges subsequent callers.

func TestChoirDeskV4PublicAndOwnerRoutes(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	prevNow := choirTelemetryNow
	choirTelemetryNow = func() time.Time { return now }
	t.Cleanup(func() { choirTelemetryNow = prevNow })

	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(healthyChoirTelemetryGuest(now))
	}))
	t.Cleanup(guest.Close)
	h, priv, paperID := choirTelemetryWorld(t, guest.URL, now.Add(-3*time.Minute))

	// Public route: 200 unsigned, public cache, valid v4 docs, zero owner leaks.
	pubReq := httptest.NewRequest(http.MethodGet, "https://choir.news"+choirDeskTexturesPath, nil)
	pubRec := httptest.NewRecorder()
	h.HandleAPI(pubRec, pubReq)
	if pubRec.Code != http.StatusOK {
		t.Fatalf("public status = %d, want 200: %s", pubRec.Code, pubRec.Body.String())
	}
	if got := pubRec.Header().Get("Cache-Control"); got != "public, max-age=15" {
		t.Fatalf("public Cache-Control = %q", got)
	}
	rawPub := pubRec.Body.String()
	for _, secret := range []string{paperID, "paper-commit-sha", "guest-commit-sha", "PRIVATE STORY TITLE", "42.5", "1.25", "RSSGiB", "DiskPct", "WALMiB", "Pending", "partial", "contested", "unsupported"} {
		if strings.Contains(rawPub, secret) {
			t.Fatalf("public response leaked %q: %s", secret, rawPub)
		}
	}
	var pubResp choirDeskTexturesResponse
	if err := json.Unmarshal(pubRec.Body.Bytes(), &pubResp); err != nil {
		t.Fatalf("decode public response: %v", err)
	}
	if pubResp.SchemaVersion != choirDeskTexturesSchemaVersion || pubResp.Tier != "public" || len(pubResp.Textures) != 3 {
		t.Fatalf("unexpected public envelope: %+v", pubResp)
	}
	for _, b := range pubResp.Textures {
		doc, err := texturedoc.ParseV4(b.BodyDoc)
		if err != nil {
			t.Fatalf("public bundle %s ParseV4 failed: %v", b.ID, err)
		}
		if err := texturedoc.ValidateV4(doc, b.SourceEntities); err != nil {
			t.Fatalf("public bundle %s ValidateV4 failed: %v", b.ID, err)
		}
		proj, err := texturedoc.ProjectV4(doc, b.SourceEntities, texturedoc.ProjectOptions{Audience: texturedoc.AudiencePublic})
		if err != nil || b.SpokenText != proj.Text {
			t.Fatalf("public bundle %s spokenText drifted: err=%v got=%q want=%q", b.ID, err, b.SpokenText, proj.Text)
		}
	}

	// HEAD returns 200 with empty body.
	headReq := httptest.NewRequest(http.MethodHead, "https://choir.news"+choirDeskTexturesPath, nil)
	headRec := httptest.NewRecorder()
	h.HandleAPI(headRec, headReq)
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 {
		t.Fatalf("public HEAD = %d len=%d", headRec.Code, headRec.Body.Len())
	}

	// POST returns 405 with Allow: GET, HEAD.
	for _, p := range []string{choirDeskTexturesPath, choirDeskOwnerTexturesPath} {
		postReq := httptest.NewRequest(http.MethodPost, "https://choir.news"+p, nil)
		postRec := httptest.NewRecorder()
		h.HandleAPI(postRec, postReq)
		if postRec.Code != http.StatusMethodNotAllowed || postRec.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("POST %s = %d Allow=%q", p, postRec.Code, postRec.Header().Get("Allow"))
		}
	}

	// Owner route fails closed for signed-out and non-operator.
	unauthReq := httptest.NewRequest(http.MethodGet, "https://choir.news"+choirDeskOwnerTexturesPath, nil)
	unauthRec := httptest.NewRecorder()
	h.HandleAPI(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized || unauthRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unsigned owner route = %d Cache-Control=%q", unauthRec.Code, unauthRec.Header().Get("Cache-Control"))
	}

	nonOpCookie := issueTestAccessJWTWithEmail(priv, "other-user", "other@example.com")
	nonOpReq := httptest.NewRequest(http.MethodGet, "https://choir.news"+choirDeskOwnerTexturesPath, nil)
	nonOpReq.AddCookie(&http.Cookie{Name: "choir_access", Value: nonOpCookie})
	nonOpRec := httptest.NewRecorder()
	h.HandleAPI(nonOpRec, nonOpReq)
	if nonOpRec.Code != http.StatusForbidden {
		t.Fatalf("non-operator owner route = %d, want 403", nonOpRec.Code)
	}

	// Authenticated platform operator gets owner tier with valid v4 bundles.
	opCookie := issueTestAccessJWTWithEmail(priv, "owner-1", "owner@example.com")
	opReq := httptest.NewRequest(http.MethodGet, "https://choir.news"+choirDeskOwnerTexturesPath, nil)
	opReq.AddCookie(&http.Cookie{Name: "choir_access", Value: opCookie})
	opRec := httptest.NewRecorder()
	h.HandleAPI(opRec, opReq)
	if opRec.Code != http.StatusOK || opRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("operator owner route = %d Cache-Control=%q: %s", opRec.Code, opRec.Header().Get("Cache-Control"), opRec.Body.String())
	}
	var opResp choirDeskTexturesResponse
	if err := json.Unmarshal(opRec.Body.Bytes(), &opResp); err != nil {
		t.Fatalf("decode owner response: %v", err)
	}
	if opResp.Tier != "owner" || len(opResp.Textures) != 3 {
		t.Fatalf("unexpected owner envelope: %+v", opResp)
	}
	if !strings.Contains(opRec.Body.String(), "DiskPct") || !strings.Contains(opRec.Body.String(), "WALMiB") {
		t.Fatalf("owner response missing owner metrics: %s", opRec.Body.String())
	}
	for _, b := range opResp.Textures {
		doc, err := texturedoc.ParseV4(b.BodyDoc)
		if err != nil {
			t.Fatalf("owner bundle %s ParseV4 failed: %v", b.ID, err)
		}
		if err := texturedoc.ValidateV4(doc, b.SourceEntities); err != nil {
			t.Fatalf("owner bundle %s ValidateV4 failed: %v", b.ID, err)
		}
		proj, err := texturedoc.ProjectV4(doc, b.SourceEntities, texturedoc.ProjectOptions{Audience: texturedoc.AudienceOwner})
		if err != nil || b.SpokenText != proj.Text {
			t.Fatalf("owner bundle %s spokenText drifted: err=%v got=%q want=%q", b.ID, err, b.SpokenText, proj.Text)
		}
	}
}

func TestChoirDeskV4PublicCacheRecoversFromPanic(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	prevNow := choirTelemetryNow
	calls := 0
	choirTelemetryNow = func() time.Time {
		calls++
		if calls == 2 {
			panic("simulated probe panic")
		}
		return now
	}
	t.Cleanup(func() { choirTelemetryNow = prevNow })

	h, _, _ := choirTelemetryWorld(t, "", now)
	func() {
		defer func() { _ = recover() }()
		req := httptest.NewRequest(http.MethodGet, "https://choir.news"+choirDeskTexturesPath, nil)
		rec := httptest.NewRecorder()
		h.HandleAPI(rec, req)
	}()
	h.choirDeskV4Mu.Lock()
	inflight := h.choirDeskV4Cache.inflight
	h.choirDeskV4Mu.Unlock()
	if inflight != nil {
		t.Fatal("cache inflight channel stayed wedged after panic")
	}
	// Subsequent request succeeds cleanly instead of hanging.
	req := httptest.NewRequest(http.MethodGet, "https://choir.news"+choirDeskTexturesPath, nil)
	rec := httptest.NewRecorder()
	h.HandleAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("post-panic public request = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

func TestChoirDeskV4NonHealthyStatesAndEmptySummary(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	cases := []struct {
		name        string
		status      string
		summary     string
		wantPub     string
		wantGraphSt string
	}{
		{name: "degraded_empty_summary", status: "degraded", summary: "", wantPub: "degraded", wantGraphSt: "warn"},
		{name: "broken_whitespace_summary", status: "broken", summary: "  host\t\n\rdown   now  ", wantPub: "degraded", wantGraphSt: "warn"},
		{name: "unknown_empty_summary", status: "unknown", summary: "   ", wantPub: "unknown", wantGraphSt: "neutral"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			telem := choirTelemetryResponse{
				SchemaVersion: choirTelemetrySchemaVersion,
				Tier:          choirTelemetryTierOwner,
				MeasuredAt:    now.Format(time.RFC3339),
				Stale:         false,
				Health: choirTelemetryHealth{
					Status:         tc.status,
					Summary:        tc.summary,
					NewestStoryMin: 12.5,
					DiskUsedPct:    61.2,
					WALMiB:         3.4,
					PendingRoutes:  7,
				},
				Computers: []choirTelemetryComputer{{ID: "vm-secret-1", RSSGiB: 2.5}},
			}
			for _, tier := range []string{"public", choirTelemetryTierOwner} {
				resp, err := buildChoirDeskV4Textures(tier, telem, choirDeskFrontStats{count: 4, sourceTotal: 9, sourceOK: true, ok: true}, now)
				if err != nil {
					t.Fatalf("buildChoirDeskV4Textures(%s) failed: %v", tier, err)
				}
				raw, err := json.Marshal(resp)
				if err != nil {
					t.Fatalf("marshal %s: %v", tier, err)
				}
				if tier == "public" {
					for _, secret := range []string{"vm-secret-1", "61.2", "3.4", "DiskPct", "WALMiB", "Pending", "partial", "contested", "unsupported"} {
						if strings.Contains(string(raw), secret) {
							t.Fatalf("public response leaked %q: %s", secret, string(raw))
						}
					}
					if !strings.Contains(string(raw), tc.wantPub) {
						t.Fatalf("public response missing status %q: %s", tc.wantPub, string(raw))
					}
				} else {
					if !strings.Contains(string(raw), "DiskPct") || !strings.Contains(string(raw), "partial") {
						t.Fatalf("owner response missing owner diagnostics: %s", string(raw))
					}
				}
				aud := texturedoc.AudiencePublic
				if tier == choirTelemetryTierOwner {
					aud = texturedoc.AudienceOwner
				}
				for _, b := range resp.Textures {
					doc, err := texturedoc.ParseV4(b.BodyDoc)
					if err != nil {
						t.Fatalf("%s/%s ParseV4 failed: %v", tier, b.ID, err)
					}
					if err := texturedoc.ValidateV4(doc, b.SourceEntities); err != nil {
						t.Fatalf("%s/%s ValidateV4 failed: %v", tier, b.ID, err)
					}
					proj, err := texturedoc.ProjectV4(doc, b.SourceEntities, texturedoc.ProjectOptions{Audience: aud})
					if err != nil || b.SpokenText != proj.Text {
						t.Fatalf("%s/%s spokenText drifted: err=%v got=%q want=%q", tier, b.ID, err, b.SpokenText, proj.Text)
					}
					if tier == "public" && b.ID == "briefing" {
						var foundPublish bool
						for _, blk := range doc.Doc.Content {
							if blk.Graph != nil {
								for _, n := range blk.Graph.Nodes {
									if n.ID == "publish" {
										foundPublish = true
										if n.Status != tc.wantGraphSt {
											t.Fatalf("publish graph status = %q, want %q", n.Status, tc.wantGraphSt)
										}
									}
								}
							}
						}
						if !foundPublish {
							t.Fatal("briefing graph missing publish node")
						}
					}
				}
			}
		})
	}
}

func TestChoirDeskV4UnmeasuredSampleCapAndHostileInputs(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)

	// B2: Front page unreadable + unmeasured newestStoryMin -> omit chart & chart cue, never fabricate 0.
	unmeasuredTelem := choirTelemetryResponse{
		SchemaVersion: choirTelemetrySchemaVersion,
		Tier:          "public",
		MeasuredAt:    now.Format(time.RFC3339),
		Stale:         true,
		Health: choirTelemetryHealth{
			Status:         "unknown",
			Summary:        "",
			NewestStoryMin: -1,
			DiskUsedPct:    -1,
			WALMiB:         -1,
			PendingRoutes:  -1,
		},
		Computers: []choirTelemetryComputer{},
	}
	pubResp, err := buildChoirDeskV4Textures("public", unmeasuredTelem, choirDeskFrontStats{}, now)
	if err != nil {
		t.Fatalf("unmeasured public build failed: %v", err)
	}
	rawPub, _ := json.Marshal(pubResp)
	for _, forbidden := range []string{"0 stories", "FreshMin", `"y":0`, "Sampled"} {
		if strings.Contains(string(rawPub), forbidden) {
			t.Fatalf("unmeasured public response fabricated %q: %s", forbidden, string(rawPub))
		}
	}
	for _, b := range pubResp.Textures {
		doc, err := texturedoc.ParseV4(b.BodyDoc)
		if err != nil {
			t.Fatalf("unmeasured public/%s ParseV4 failed: %v", b.ID, err)
		}
		if err := texturedoc.ValidateV4(doc, b.SourceEntities); err != nil {
			t.Fatalf("unmeasured public/%s ValidateV4 failed: %v", b.ID, err)
		}
		if b.ID == "briefing" || b.ID == "health" {
			for _, blk := range doc.Doc.Content {
				if blk.Chart != nil {
					t.Fatalf("unmeasured public/%s must omit empty chart", b.ID)
				}
			}
		}
	}

	// B2 (owner): Paper guest unreachable -> omit owner chart points, never emit -1.0% or 0.0 percent.
	ownerUnmeasured, err := buildChoirDeskV4Textures(choirTelemetryTierOwner, unmeasuredTelem, choirDeskFrontStats{}, now)
	if err != nil {
		t.Fatalf("unmeasured owner build failed: %v", err)
	}
	rawOwnerUnm, _ := json.Marshal(ownerUnmeasured)
	for _, forbidden := range []string{"-1.0%", "0.0%", "0.0 percent", "0 pending routes", "DiskPct", "WALMiB", "RSSGiB", "Pending"} {
		if strings.Contains(string(rawOwnerUnm), forbidden) {
			t.Fatalf("unmeasured owner response fabricated %q: %s", forbidden, string(rawOwnerUnm))
		}
	}
	if !strings.Contains(string(rawOwnerUnm), "not measured") {
		t.Fatalf("unmeasured owner response missing 'not measured': %s", string(rawOwnerUnm))
	}
	for _, b := range ownerUnmeasured.Textures {
		doc, err := texturedoc.ParseV4(b.BodyDoc)
		if err != nil {
			t.Fatalf("unmeasured owner/%s ParseV4 failed: %v", b.ID, err)
		}
		if err := texturedoc.ValidateV4(doc, b.SourceEntities); err != nil {
			t.Fatalf("unmeasured owner/%s ValidateV4 failed: %v", b.ID, err)
		}
	}

	// B3: 8-story sample wording explicitly says "The 8 sampled front-page stories cite ...".
	sampleTelem := unmeasuredTelem
	sampleTelem.Health.Status = "ok"
	sampleTelem.Health.NewestStoryMin = 3.2
	sampleTelem.Stale = false
	sampleResp, err := buildChoirDeskV4Textures("public", sampleTelem, choirDeskFrontStats{count: 8, sourceTotal: 24, sourceOK: true, ok: true}, now)
	if err != nil {
		t.Fatalf("sample public build failed: %v", err)
	}
	rawSample, _ := json.Marshal(sampleResp)
	if !strings.Contains(string(rawSample), "The 8 sampled front-page stories cite 24 source links.") {
		t.Fatalf("sample public wording missing bounded sample phrasing: %s", string(rawSample))
	}

	// F2: Front stories whose SourceCount is nil must not emit "0 source links" or a Sources:0 chart point.
	nilSrcResp, err := buildChoirDeskV4Textures("public", sampleTelem, choirDeskFrontStats{count: 2, sourceTotal: 0, sourceOK: false, ok: true}, now)
	if err != nil {
		t.Fatalf("nil-source public build failed: %v", err)
	}
	rawNilSrc, _ := json.Marshal(nilSrcResp)
	for _, forbidden := range []string{"0 source links", `"X":"Sources"`, `"x":"Sources"`, "0 citations"} {
		if strings.Contains(string(rawNilSrc), forbidden) {
			t.Fatalf("nil-source public response fabricated %q: %s", forbidden, string(rawNilSrc))
		}
	}
	if !strings.Contains(string(rawNilSrc), "source counts are not measured") {
		t.Fatalf("nil-source public response missing unmeasured source-count wording: %s", string(rawNilSrc))
	}
	// Static pipeline/architecture nodes must stay "neutral" (not hard-coded "ok").
	for _, b := range nilSrcResp.Textures {
		doc, err := texturedoc.ParseV4(b.BodyDoc)
		if err != nil {
			t.Fatalf("nil-source/%s ParseV4 failed: %v", b.ID, err)
		}
		for _, blk := range doc.Doc.Content {
			if blk.Graph != nil {
				for _, n := range blk.Graph.Nodes {
					if n.ID != "publish" && n.Status != "neutral" {
						t.Fatalf("graph %s node %s status = %q, want neutral", blk.Graph.ID, n.ID, n.Status)
					}
				}
			}
		}
	}

	// Extreme finite/non-finite numbers + hostile summary with markup, URL, citation tokens, >60 words.
	hostileWords := "see <b>http://evil.example/x</b> {{cite r1}} *bad* _x_ ~~y~~ `z` \u202e " + strings.Repeat("word ", 65)
	for _, tc := range []struct {
		name string
		val  float64
		pend int64
	}{
		{"nan", math.NaN(), -1},
		{"pos_inf", math.Inf(1), math.MaxInt64},
		{"neg_inf", math.Inf(-1), -5},
		{"huge_finite", 1e300, math.MaxInt64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			telem := choirTelemetryResponse{
				SchemaVersion: choirTelemetrySchemaVersion,
				Tier:          choirTelemetryTierOwner,
				MeasuredAt:    now.Format(time.RFC3339),
				Stale:         false,
				Health: choirTelemetryHealth{
					Status:         "ok",
					Summary:        hostileWords,
					NewestStoryMin: tc.val,
					DiskUsedPct:    tc.val,
					WALMiB:         tc.val,
					PendingRoutes:  tc.pend,
				},
				Computers: []choirTelemetryComputer{{ID: "vm-1", RSSGiB: tc.val}},
			}
			resp, err := buildChoirDeskV4Textures(choirTelemetryTierOwner, telem, choirDeskFrontStats{count: 8, sourceTotal: 12, sourceOK: true, ok: true}, now)
			if err != nil {
				t.Fatalf("hostile owner build (%s) failed: %v", tc.name, err)
			}
			for _, b := range resp.Textures {
				if strings.Contains(string(b.BodyDoc), "+Inf") || strings.Contains(string(b.BodyDoc), "NaN") || strings.Contains(string(b.BodyDoc), "://") || strings.Contains(string(b.BodyDoc), "<b>") || strings.Contains(string(b.BodyDoc), "{{") || strings.Contains(b.SpokenText, "://") || strings.Contains(b.SpokenText, "<b>") || strings.Contains(b.SpokenText, "{{") {
					t.Fatalf("hostile owner bundle %s leaked raw value (%s): %s", b.ID, tc.name, string(b.BodyDoc))
				}
				doc, err := texturedoc.ParseV4(b.BodyDoc)
				if err != nil {
					t.Fatalf("hostile owner/%s ParseV4 failed: %v", b.ID, err)
				}
				if err := texturedoc.ValidateV4(doc, b.SourceEntities); err != nil {
					t.Fatalf("hostile owner/%s ValidateV4 failed: %v", b.ID, err)
				}
			}
		})
	}
}

// Failure list for Paper status parity: the public v4 bundle says "unknown"
// where /api/desk/choir/public-telemetry says "degraded" (unreachable guest,
// non-200, reading older than ten minutes), or the two disagree on a healthy
// or an unconfigured Paper.
func TestChoirDeskV4PublicStatusParityWithPublicTelemetry(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	prevNow := choirTelemetryNow
	choirTelemetryNow = func() time.Time { return now }
	t.Cleanup(func() { choirTelemetryNow = prevNow })

	cases := []struct {
		name      string
		guest     http.HandlerFunc
		dead      bool
		want      string
		wantGraph string
		wantStale bool
	}{
		{name: "healthy", want: "ok", wantGraph: "ok", guest: func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(healthyChoirTelemetryGuest(now))
		}},
		{name: "unreachable", dead: true, want: "degraded", wantGraph: "warn", wantStale: true},
		{name: "non200", want: "degraded", wantGraph: "warn", wantStale: true, guest: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}},
		{name: "stale_reading", want: "degraded", wantGraph: "warn", wantStale: true, guest: func(w http.ResponseWriter, _ *http.Request) {
			g := healthyChoirTelemetryGuest(now)
			g.MeasuredAt = now.Add(-2 * time.Hour).Format(time.RFC3339)
			_ = json.NewEncoder(w).Encode(g)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := tc.guest
			if handler == nil {
				handler = func(http.ResponseWriter, *http.Request) {}
			}
			guest := httptest.NewServer(handler)
			url := guest.URL
			if tc.dead {
				guest.Close()
			} else {
				t.Cleanup(guest.Close)
			}
			h, _, _ := choirTelemetryWorld(t, url, now.Add(-2*time.Minute))

			telemRec := doChoirPublicTelemetry(t, h, http.MethodGet)
			var telem choirTelemetryResponse
			if err := json.Unmarshal(telemRec.Body.Bytes(), &telem); err != nil {
				t.Fatalf("decode public telemetry: %v", err)
			}
			if telem.Health.Status != tc.want {
				t.Fatalf("public telemetry status = %q, want %q", telem.Health.Status, tc.want)
			}

			rec := httptest.NewRecorder()
			h.HandleAPI(rec, httptest.NewRequest(http.MethodGet, "https://choir.news"+choirDeskTexturesPath, nil))
			var resp choirDeskTexturesResponse
			if rec.Code != http.StatusOK {
				t.Fatalf("textures status = %d: %s", rec.Code, rec.Body.String())
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode textures: %v", err)
			}
			if resp.Stale != tc.wantStale {
				t.Fatalf("textures stale = %v, want %v", resp.Stale, tc.wantStale)
			}
			var gotClaim, gotGraph string
			for _, b := range resp.Textures {
				if b.ID != "briefing" {
					continue
				}
				doc, err := texturedoc.ParseV4(b.BodyDoc)
				if err != nil {
					t.Fatalf("ParseV4: %v", err)
				}
				for _, blk := range doc.Doc.Content {
					if blk.Claims != nil {
						for _, row := range blk.Claims.Rows {
							if row.ID == "r_paper_status" {
								gotClaim = row.Claim
							}
						}
					}
					if blk.Graph != nil {
						for _, n := range blk.Graph.Nodes {
							if n.ID == "publish" {
								gotGraph = n.Status
							}
						}
					}
				}
			}
			if !strings.Contains(gotClaim, "status is "+tc.want+" ") {
				t.Fatalf("v4 paper claim = %q, want status %q like public telemetry", gotClaim, tc.want)
			}
			if gotGraph != tc.wantGraph {
				t.Fatalf("publish node status = %q, want %q", gotGraph, tc.wantGraph)
			}
		})
	}
}

// Both public routes keep "unknown" for a Paper that was never asked.
func TestChoirDeskV4PublicStatusUnconfiguredStaysUnknown(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	prevNow := choirTelemetryNow
	choirTelemetryNow = func() time.Time { return now }
	t.Cleanup(func() { choirTelemetryNow = prevNow })
	h, _, _ := choirTelemetryWorld(t, "", now)
	h.vmctlClient = nil
	h.cfg.AllowDirectAutoputerForTests = false

	var telem choirTelemetryResponse
	if err := json.Unmarshal(doChoirPublicTelemetry(t, h, http.MethodGet).Body.Bytes(), &telem); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.HandleAPI(rec, httptest.NewRequest(http.MethodGet, "https://choir.news"+choirDeskTexturesPath, nil))
	if telem.Health.Status != "unknown" || !strings.Contains(rec.Body.String(), "status is unknown") {
		t.Fatalf("unconfigured: telemetry=%q textures=%s", telem.Health.Status, rec.Body.String())
	}
}

// Failure list: scorer labels counted as commits, duplicate beats, missing ranks,
// failed probes presented as zero, or an edition ID breaking either v4 route.
func TestChoirDeskFrontEditions(t *testing.T) {
	now := time.Now().UTC()
	const committed = "Front edition committed. Ranked stories 0 of 0. Beat editions unavailable."
	for _, tc := range []struct {
		name, body string
		status     int
		want       choirDeskFrontStats
		summary    string
	}{
		{"pinned", `{"edition_id":"front-7","stories":[{"rank":1},{"rank":2},{},{"rank":0}],"sections":[{"id":"tech","edition_id":"tech-1"},{"id":"tech","edition_id":"tech-1"},{"id":"world","edition_id":"world-2"},{"id":"arts","label":"Arts"}]}`, 200, choirDeskFrontStats{ok: true, count: 4, editionID: "front-7", beatSectionCount: 2, beatSectionsOK: true, rankedStoryCount: 2, newestStoryMin: -1}, "Front edition front-7. Ranked stories 2 of 4. Beat editions reported 2."},
		{"labels", `{"edition_id":"front-8","stories":[{"rank":1}],"sections":[{"id":"tech","label":"Tech"}]}`, 200, choirDeskFrontStats{ok: true, count: 1, editionID: "front-8", rankedStoryCount: 1, newestStoryMin: -1}, "Front edition front-8. Ranked stories 1 of 1. Beat editions unavailable."},
		{"data scheme", `{"edition_id":"data:front-1"}`, 200, choirDeskFrontStats{ok: true, editionID: "data:front-1", newestStoryMin: -1}, committed},
		{"file scheme", `{"edition_id":"file:2026-12-30"}`, 200, choirDeskFrontStats{ok: true, editionID: "file:2026-12-30", newestStoryMin: -1}, committed},
		{"emphasis", `{"edition_id":"a-_b_"}`, 200, choirDeskFrontStats{ok: true, editionID: "a-_b_", newestStoryMin: -1}, committed},
		{"invalid ID", `{"edition_id":"bad/id"}`, 200, choirDeskFrontStats{newestStoryMin: -1}, "Front and Beat edition data unavailable."},
		{"empty", `{"edition_id":"","stories":[],"sections":[]}`, 200, choirDeskFrontStats{ok: true, newestStoryMin: -1}, "No Front edition returned. Ranked stories 0 of 0. Beat editions unavailable."},
		{"failure", "", 503, choirDeskFrontStats{newestStoryMin: -1}, "Front and Beat edition data unavailable."},
		{"invalid", "null", 200, choirDeskFrontStats{newestStoryMin: -1}, "Front and Beat edition data unavailable."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, priv, _ := choirTelemetryWorld(t, "", now)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == platform.PlatformOperatorCheckRoute {
					_, _ = w.Write([]byte(`{"operator":true}`))
					return
				}
				const front = "/internal/platform/publications/front?limit="
				if r.Method != "GET" || (r.URL.RequestURI() != front+"30" && r.URL.RequestURI() != front+"50") {
					t.Errorf("unexpected probe %s %s", r.Method, r.URL)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			h.cfg.CorpusdURL = srv.URL
			got := h.probeChoirDeskFrontStats(t.Context(), now)
			if got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
			check := func(t *testing.T, tier string, resp choirDeskTexturesResponse) {
				t.Helper()
				if resp.Tier != tier || len(resp.Textures) != 3 {
					t.Fatalf("unexpected tier %q or bundle count %d", resp.Tier, len(resp.Textures))
				}
				for i, b := range resp.Textures {
					doc, err := texturedoc.ParseV4(b.BodyDoc)
					if err != nil {
						t.Fatal(err)
					}
					if err := texturedoc.ValidateV4(doc, b.SourceEntities); err != nil {
						t.Fatal(err)
					}
					if i < 2 && !strings.Contains(string(b.BodyDoc), tc.summary) {
						t.Errorf("%s/%s missing %q", tier, b.ID, tc.summary)
					}
				}
			}
			for _, tier := range []string{"public", choirTelemetryTierOwner} {
				t.Run(tier, func(t *testing.T) {
					resp, err := buildChoirDeskV4Textures(tier, choirTelemetryResponse{Health: choirTelemetryHealth{Status: "ok", NewestStoryMin: got.newestStoryMin}}, got, now)
					if err != nil {
						t.Error(err)
					} else {
						check(t, tier, resp)
					}
					path := choirDeskTexturesPath
					if tier == choirTelemetryTierOwner {
						path = choirDeskOwnerTexturesPath
					}
					req := httptest.NewRequest(http.MethodGet, "https://choir.news"+path, nil)
					if tier == choirTelemetryTierOwner {
						req.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWTWithEmail(priv, "owner-1", "owner@example.com")})
					}
					rec := httptest.NewRecorder()
					h.HandleAPI(rec, req)
					if rec.Code != http.StatusOK {
						t.Fatalf("%s status %d: %s", path, rec.Code, rec.Body.String())
					}
					var wire choirDeskTexturesResponse
					if err := json.Unmarshal(rec.Body.Bytes(), &wire); err != nil {
						t.Fatal(err)
					}
					check(t, tier, wire)
				})
			}
		})
	}
}

// Failure list: dropped desk or export branch, unresolved sources, and
// narration that skips a node or focuses a node outside the graph.
func TestChoirDeskNetwork(t *testing.T) {
	resp, err := buildChoirDeskV4Textures("public", choirTelemetryResponse{}, choirDeskFrontStats{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b := resp.Textures[2]
	doc, err := texturedoc.ParseV4(b.BodyDoc)
	if err != nil {
		t.Fatal(err)
	}
	if err := texturedoc.ValidateV4(doc, b.SourceEntities); err != nil {
		t.Fatal(err)
	}
	blocks := doc.Doc.Content
	g, cl, sc := blocks[0].Graph, blocks[1].Claims, blocks[2].Scene
	if g == nil || cl == nil || sc == nil || g.ID != "g_arch" || cl.ID != "cl_arch" || sc.ID != "sc_arch" || len(g.Nodes) != 8 || len(cl.Rows) != 3 {
		t.Fatal("incomplete architecture")
	}
	nodes := map[string]bool{}
	for _, n := range g.Nodes {
		nodes[n.ID] = true
	}
	edges := map[string]bool{"capture/corpus": true, "corpus/n_research": true, "n_research/n_texture": true, "n_texture/n_beat": true, "n_beat/n_front": true, "n_beat/front_edition": true, "n_front/front_edition": true, "front_edition/clients": true}
	for _, e := range g.Edges {
		key := e.From + "/" + e.To
		if !nodes[e.From] || !nodes[e.To] || !edges[key] {
			t.Fatalf("unexpected edge %s", key)
		}
		delete(edges, key)
	}
	if len(edges) != 0 {
		t.Fatalf("missing edges %v", edges)
	}
	for _, row := range cl.Rows {
		if row.Verdict != texturedoc.VerdictSupported || len(row.Refs) == 0 {
			t.Errorf("unsupported row %s", row.ID)
		}
	}
	for _, cue := range sc.Cues {
		if cue.TargetBlockID != g.ID || len(cue.Refs) == 0 {
			t.Errorf("invalid cue %s", cue.ID)
		}
		for _, id := range cue.FocusIDs {
			if !nodes[id] {
				t.Errorf("unknown or repeated focus %s", id)
			}
			delete(nodes, id)
		}
	}
	if len(nodes) > 0 {
		t.Errorf("missing focus %v", nodes)
	}
}
