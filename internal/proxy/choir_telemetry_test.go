package proxy

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/buildinfo"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

const choirTelemetryTestPath = "/api/desk/choir/telemetry"

type choirTelemetryTestGuest struct {
	MeasuredAt    string         `json:"measured_at"`
	Commit        string         `json:"commit"`
	Status        string         `json:"status"`
	LastFlushAt   string         `json:"last_flush_at"`
	PendingRoutes int64          `json:"pending_routes"`
	DiskUsedPct   float64        `json:"disk_used_pct"`
	WALMiB        float64        `json:"wal_mib"`
	WMQueue       map[string]int `json:"wm_queue"`
	// Extra fields a guest might carry must never reach the host aggregate.
	Title string `json:"title,omitempty"`
}

func healthyChoirTelemetryGuest(now time.Time) choirTelemetryTestGuest {
	return choirTelemetryTestGuest{
		MeasuredAt:    now.UTC().Format(time.RFC3339),
		Commit:        "guest-commit-sha",
		Status:        "ok",
		LastFlushAt:   now.Add(-2 * time.Minute).UTC().Format(time.RFC3339),
		PendingRoutes: 3,
		DiskUsedPct:   42.5,
		WALMiB:        1.25,
		WMQueue:       map[string]int{"ingest_dropped": 0, "score_dropped": 0},
		Title:         "PRIVATE STORY TITLE",
	}
}

// choirTelemetryWorld builds a proxy handler over a fake vmctl, corpusd and
// paper guest. The operator account is owner-1; other accounts are not.
func choirTelemetryWorld(t *testing.T, guestURL string, frontAt time.Time) (*Handler, ed25519.PrivateKey, string) {
	t.Helper()
	tiers, err := platformRoster()
	if err != nil {
		t.Fatal(err)
	}
	paperID := tiers.PlatformComputerIDs()[0]
	const paperOwner = "paper-owner-1"
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case platform.PlatformOperatorCheckRoute:
			_, _ = fmt.Fprintf(w, `{"operator":%v}`, r.URL.Query().Get("user_id") == "owner-1")
		case "/internal/platform/publications/front":
			if frontAt.IsZero() {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(platform.FrontPage{Stories: []platform.FrontStory{{PublicationID: "story-1", UpdatedAt: frontAt}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(corpusd.Close)
	ownership := map[string]any{
		"computer_id":      paperID,
		"user_id":          paperOwner,
		"desktop_id":       "primary",
		"kind":             "interactive",
		"state":            "active",
		"computer_url":     guestURL,
		"warmness_class":   "public_platform",
		"memory_rss_bytes": uint64(2) << 30,
		"reported_release": map[string]any{"build_commit": "paper-commit-sha", "release_digest": strings.Repeat("a", 64)},
	}
	vmctlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/internal/vmctl/lookup":
			if r.URL.Query().Get("computer_id") != paperID {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(ownership)
		case "/internal/vmctl/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"ownerships": []map[string]any{ownership}, "count": 1})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(vmctlSrv.Close)
	autoputer := httptest.NewServer(http.NewServeMux())
	t.Cleanup(autoputer.Close)
	h, priv := opinionTestHandler(t, autoputer.URL, corpusd.URL)
	h.vmctlClient = vmctl.NewClient(vmctlSrv.URL)
	return h, priv, paperID
}

func doChoirTelemetry(t *testing.T, h *Handler, cookie string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "https://choir.news"+choirTelemetryTestPath, nil)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "choir_access", Value: cookie})
	}
	rec := httptest.NewRecorder()
	h.HandleAPI(rec, req)
	return rec
}

func TestChoirTelemetryFailsClosedForSignedOutAndNonOwner(t *testing.T) {
	now := time.Now().UTC()
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(healthyChoirTelemetryGuest(now))
	}))
	t.Cleanup(guest.Close)
	h, priv, paperID := choirTelemetryWorld(t, guest.URL, now.Add(-10*time.Minute))

	// Signed out: 401, no-store, zero operational figures.
	w := doChoirTelemetry(t, h, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("signed-out telemetry = %d, want 401: %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("signed-out Cache-Control = %q, want no-store", cc)
	}
	assertNoTelemetryFigures(t, w.Body.String(), paperID, "42.5", "paper_guest", "diskUsedPct")

	// Authenticated non-owner: 403, no-store, zero operational figures.
	other := issueTestAccessJWTWithEmail(priv, "other-1", "other@example.com")
	w = doChoirTelemetry(t, h, other)
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-owner telemetry = %d, want 403: %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("non-owner Cache-Control = %q, want no-store", cc)
	}
	assertNoTelemetryFigures(t, w.Body.String(), paperID, "42.5", "paper_guest", "diskUsedPct")
}

func TestChoirTelemetryOwnerGetsAggregateShape(t *testing.T) {
	now := time.Now().UTC()
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/runtime/telemetry" {
			http.NotFound(w, r)
			return
		}
		if strings.TrimSpace(r.Header.Get("X-Authenticated-User")) == "" {
			http.Error(w, "missing owner", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(healthyChoirTelemetryGuest(now))
	}))
	t.Cleanup(guest.Close)
	h, priv, paperID := choirTelemetryWorld(t, guest.URL, now.Add(-10*time.Minute))

	owner := issueTestAccessJWTWithEmail(priv, "owner-1", "owner-1@example.com")
	w := doChoirTelemetry(t, h, owner)
	if w.Code != http.StatusOK {
		t.Fatalf("owner telemetry = %d, want 200: %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("owner Cache-Control = %q, want no-store", cc)
	}
	var got struct {
		SchemaVersion string `json:"schemaVersion"`
		Tier          string `json:"tier"`
		MeasuredAt    string `json:"measuredAt"`
		Stale         bool   `json:"stale"`
		Sources       []struct {
			Name       string `json:"name"`
			Status     string `json:"status"`
			MeasuredAt string `json:"measuredAt"`
			Detail     string `json:"detail"`
		} `json:"sources"`
		Health struct {
			Status         string  `json:"status"`
			Summary        string  `json:"summary"`
			NewestStoryMin float64 `json:"newestStoryMin"`
			DiskUsedPct    float64 `json:"diskUsedPct"`
			WALMiB         float64 `json:"walMiB"`
			PendingRoutes  int64   `json:"pendingRoutes"`
			LastFlushAt    string  `json:"lastFlushAt"`
		} `json:"health"`
		Computers []struct {
			ID          string  `json:"id"`
			Label       string  `json:"label"`
			Role        string  `json:"role"`
			State       string  `json:"state"`
			Commit      string  `json:"commit"`
			RSSGiB      float64 `json:"rssGiB"`
			DiskUsedPct float64 `json:"diskUsedPct"`
		} `json:"computers"`
		Activity []json.RawMessage `json:"activity"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode aggregate: %v (%s)", err, w.Body.String())
	}
	assertChoirTelemetryContract(t, w.Body.Bytes())
	if got.SchemaVersion != "choir.telemetry.v0" {
		t.Fatalf("schemaVersion = %q", got.SchemaVersion)
	}
	if got.Tier != "owner" {
		t.Fatalf("tier = %q", got.Tier)
	}
	if got.Stale {
		t.Fatalf("stale = true for a fresh measurement (%s)", w.Body.String())
	}
	if _, err := time.Parse(time.RFC3339, got.MeasuredAt); err != nil {
		t.Fatalf("measuredAt %q is not RFC3339: %v", got.MeasuredAt, err)
	}
	if got.Activity == nil || len(got.Activity) != 0 {
		t.Fatalf("activity = %v, want empty array", got.Activity)
	}
	statuses := map[string]string{}
	for _, src := range got.Sources {
		if src.MeasuredAt == "" {
			t.Fatalf("source %s has no measuredAt", src.Name)
		}
		if _, err := time.Parse(time.RFC3339, src.MeasuredAt); err != nil {
			t.Fatalf("source %s measuredAt %q is not RFC3339: %v", src.Name, src.MeasuredAt, err)
		}
		statuses[src.Name] = src.Status
	}
	for _, name := range []string{"host", "paper_guest", "computers"} {
		if statuses[name] != "ok" {
			t.Fatalf("source %s status = %q, want ok (sources %+v)", name, statuses[name], got.Sources)
		}
	}
	if got.Health.Status != "ok" {
		t.Fatalf("health.status = %q, want ok (%s)", got.Health.Status, w.Body.String())
	}
	if got.Health.Summary == "" {
		t.Fatal("health.summary is empty")
	}
	if got.Health.NewestStoryMin < 9 || got.Health.NewestStoryMin > 11 {
		t.Fatalf("newestStoryMin = %v, want ~10", got.Health.NewestStoryMin)
	}
	if got.Health.DiskUsedPct != 42.5 || got.Health.WALMiB != 1.25 || got.Health.PendingRoutes != 3 {
		t.Fatalf("guest health figures = %+v", got.Health)
	}
	if got.Health.LastFlushAt != now.Add(-2*time.Minute).UTC().Format(time.RFC3339) {
		t.Fatalf("lastFlushAt = %q", got.Health.LastFlushAt)
	}
	if len(got.Computers) != 1 {
		t.Fatalf("computers = %+v, want one paper computer", got.Computers)
	}
	c := got.Computers[0]
	if c.ID != paperID || c.Label == "" || c.Role == "" || c.State != "active" || c.Commit != "paper-commit-sha" {
		t.Fatalf("computer = %+v", c)
	}
	if c.RSSGiB < 1.9 || c.RSSGiB > 2.1 {
		t.Fatalf("rssGiB = %v, want ~2", c.RSSGiB)
	}
	if c.DiskUsedPct != 42.5 {
		t.Fatalf("computer diskUsedPct = %v, want 42.5", c.DiskUsedPct)
	}
	body := w.Body.String()
	assertNoTelemetryFigures(t, body, "paper-owner-1", "owner-1@example.com", "PRIVATE STORY TITLE", "guest-commit-sha-secret")
	if strings.Contains(body, "PRIVATE STORY TITLE") {
		t.Fatalf("guest title leaked: %s", body)
	}
}

func TestChoirTelemetryUnavailableGuestIsNeverHealthy(t *testing.T) {
	now := time.Now().UTC()
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	h, priv, _ := choirTelemetryWorld(t, deadURL, now.Add(-10*time.Minute))
	owner := issueTestAccessJWT(priv, "owner-1")

	w := doChoirTelemetry(t, h, owner)
	if w.Code != http.StatusOK {
		t.Fatalf("unavailable-guest telemetry = %d, want 200: %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	var got struct {
		Sources []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"sources"`
		Health struct {
			Status        string  `json:"status"`
			DiskUsedPct   float64 `json:"diskUsedPct"`
			WALMiB        float64 `json:"walMiB"`
			PendingRoutes int64   `json:"pendingRoutes"`
			LastFlushAt   string  `json:"lastFlushAt"`
		} `json:"health"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	assertChoirTelemetryContract(t, w.Body.Bytes())
	guestStatus := ""
	for _, src := range got.Sources {
		if src.Name == "paper_guest" {
			guestStatus = src.Status
		}
	}
	if guestStatus != "unavailable" {
		t.Fatalf("paper_guest status = %q, want unavailable", guestStatus)
	}
	if got.Health.Status == "ok" {
		t.Fatalf("health.status = ok with unavailable guest: %s", w.Body.String())
	}
	if got.Health.Status != "degraded" && got.Health.Status != "unknown" {
		t.Fatalf("health.status = %q, want degraded or unknown", got.Health.Status)
	}
	if got.Health.DiskUsedPct != -1 || got.Health.WALMiB != -1 || got.Health.PendingRoutes != -1 || got.Health.LastFlushAt != "" {
		t.Fatalf("unmeasured guest figures = %+v, want -1/-1/-1/\"\"", got.Health)
	}
}

func TestChoirTelemetryNon200GuestIsUnavailable(t *testing.T) {
	now := time.Now().UTC()
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"store_stalled"}`, http.StatusServiceUnavailable)
	}))
	t.Cleanup(guest.Close)
	h, priv, _ := choirTelemetryWorld(t, guest.URL, now.Add(-10*time.Minute))
	w := doChoirTelemetry(t, h, issueTestAccessJWT(priv, "owner-1"))
	if w.Code != http.StatusOK {
		t.Fatalf("non-200 guest telemetry = %d, want 200: %s", w.Code, w.Body.String())
	}
	var got struct {
		Sources []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"sources"`
		Health struct {
			Status string `json:"status"`
		} `json:"health"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	assertChoirTelemetryContract(t, w.Body.Bytes())
	for _, src := range got.Sources {
		if src.Name == "paper_guest" && src.Status != "unavailable" {
			t.Fatalf("paper_guest status = %q, want unavailable", src.Status)
		}
	}
	if got.Health.Status == "ok" {
		t.Fatalf("health.status = ok with a 503 guest: %s", w.Body.String())
	}
}

func TestChoirTelemetryEmptyHostCommitIsUnknownAndDegraded(t *testing.T) {
	prev := buildinfo.Commit
	buildinfo.Commit = ""
	t.Cleanup(func() { buildinfo.Commit = prev })

	now := time.Now().UTC()
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(healthyChoirTelemetryGuest(now))
	}))
	t.Cleanup(guest.Close)
	h, priv, _ := choirTelemetryWorld(t, guest.URL, now.Add(-10*time.Minute))
	w := doChoirTelemetry(t, h, issueTestAccessJWT(priv, "owner-1"))
	if w.Code != http.StatusOK {
		t.Fatalf("owner telemetry = %d, want 200: %s", w.Code, w.Body.String())
	}
	assertChoirTelemetryContract(t, w.Body.Bytes())
	var got struct {
		Sources []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"sources"`
		Health struct {
			Status string `json:"status"`
		} `json:"health"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	hostStatus := ""
	for _, src := range got.Sources {
		if src.Name == "host" {
			hostStatus = src.Status
		}
	}
	if hostStatus != "unknown" {
		t.Fatalf("host source status = %q, want unknown", hostStatus)
	}
	if got.Health.Status != "degraded" {
		t.Fatalf("health.status = %q, want degraded with unknown host", got.Health.Status)
	}
}

func TestChoirTelemetryClearsInvalidGuestLastFlushAt(t *testing.T) {
	now := time.Now().UTC()
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := healthyChoirTelemetryGuest(now)
		body.LastFlushAt = "not-an-rfc3339-timestamp"
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(guest.Close)
	h, priv, _ := choirTelemetryWorld(t, guest.URL, now.Add(-10*time.Minute))
	w := doChoirTelemetry(t, h, issueTestAccessJWT(priv, "owner-1"))
	if w.Code != http.StatusOK {
		t.Fatalf("owner telemetry = %d, want 200: %s", w.Code, w.Body.String())
	}
	assertChoirTelemetryContract(t, w.Body.Bytes())
	var got struct {
		Health struct {
			LastFlushAt string `json:"lastFlushAt"`
		} `json:"health"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Health.LastFlushAt != "" {
		t.Fatalf("lastFlushAt = %q, want empty for an invalid guest timestamp", got.Health.LastFlushAt)
	}
}

func TestChoirTelemetryMeasuredAtStale(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		at   string
		now  time.Time
		want bool
	}{
		{name: "fresh", at: "2026-12-22T11:58:00Z", now: now, want: false},
		{name: "edge fresh", at: "2026-12-22T11:50:00Z", now: now, want: false},
		{name: "old", at: "2026-12-22T11:49:59Z", now: now, want: true},
		{name: "empty", at: "", now: now, want: true},
		{name: "unparseable", at: "2026-12-22 11:58:00", now: now, want: true},
		{name: "future skew", at: "2026-12-22T12:00:30Z", now: now, want: false},
		{name: "far future", at: "2026-12-22T12:01:01Z", now: now, want: true},
		{name: "zero now", at: "2026-12-22T11:58:00Z", now: time.Time{}, want: true},
	}
	for _, tc := range cases {
		if got := choirTelemetryMeasuredAtStale(tc.at, tc.now); got != tc.want {
			t.Errorf("%s: choirTelemetryMeasuredAtStale(%q) = %v, want %v", tc.name, tc.at, got, tc.want)
		}
	}
}

// assertChoirTelemetryContract checks the exact top-level schema of
// mobile/AutoradioLab/choir-desk-telemetry.ts: all eight keys, their JSON
// types, and every source status within the declared enum.
func assertChoirTelemetryContract(t *testing.T, body []byte) {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		t.Fatalf("decode telemetry contract: %v (%s)", err, body)
	}
	wantTypes := map[string]string{
		"schemaVersion": "string",
		"tier":          "string",
		"measuredAt":    "string",
		"stale":         "boolean",
		"sources":       "array",
		"health":        "object",
		"computers":     "array",
		"activity":      "array",
	}
	if len(top) != len(wantTypes) {
		t.Fatalf("telemetry top-level keys = %d (%s), want exactly %d", len(top), body, len(wantTypes))
	}
	for key, kind := range wantTypes {
		raw, ok := top[key]
		if !ok {
			t.Fatalf("telemetry missing required key %q: %s", key, body)
		}
		trimmed := strings.TrimSpace(string(raw))
		switch kind {
		case "string":
			var v string
			if len(trimmed) == 0 || trimmed[0] != '"' || json.Unmarshal(raw, &v) != nil {
				t.Fatalf("telemetry %s = %s, want JSON string", key, trimmed)
			}
		case "boolean":
			if trimmed != "true" && trimmed != "false" {
				t.Fatalf("telemetry %s = %s, want JSON boolean", key, trimmed)
			}
		case "array":
			var v []json.RawMessage
			if len(trimmed) == 0 || trimmed[0] != '[' || json.Unmarshal(raw, &v) != nil {
				t.Fatalf("telemetry %s = %s, want JSON array", key, trimmed)
			}
		case "object":
			var v map[string]json.RawMessage
			if len(trimmed) == 0 || trimmed[0] != '{' || json.Unmarshal(raw, &v) != nil {
				t.Fatalf("telemetry %s = %s, want JSON object", key, trimmed)
			}
		default:
			t.Fatalf("unknown expected type %q for %s", kind, key)
		}
	}
	var sources []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(top["sources"], &sources); err != nil {
		t.Fatalf("decode telemetry sources: %v (%s)", err, body)
	}
	allowed := map[string]bool{"ok": true, "stale": true, "unavailable": true, "unknown": true}
	for _, src := range sources {
		if !allowed[src.Status] {
			t.Fatalf("source %q status = %q, not in ok|stale|unavailable|unknown: %s", src.Name, src.Status, body)
		}
	}
}

func assertNoTelemetryFigures(t *testing.T, body string, forbidden ...string) {
	t.Helper()
	for _, f := range forbidden {
		if f != "" && strings.Contains(body, f) {
			t.Fatalf("response leaked %q: %s", f, body)
		}
	}
}

func doChoirPublicTelemetry(t *testing.T, h *Handler, method string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "https://choir.news"+choirPublicTelemetryPath, nil)
	rec := httptest.NewRecorder()
	h.HandleAPI(rec, req)
	return rec
}

func TestChoirPublicTelemetryCoarseHealthyAndZeroOwnerData(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	oldNow, oldTTL := choirTelemetryNow, choirPublicTelemetryCacheTTL
	choirTelemetryNow = func() time.Time { return now }
	choirPublicTelemetryCacheTTL = 15 * time.Second
	t.Cleanup(func() { choirTelemetryNow = oldNow; choirPublicTelemetryCacheTTL = oldTTL })

	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(healthyChoirTelemetryGuest(now))
	}))
	t.Cleanup(guest.Close)
	h, _, paperID := choirTelemetryWorld(t, guest.URL, now.Add(-3*time.Minute-22*time.Second))

	rec := doChoirPublicTelemetry(t, h, http.MethodGet)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET public-telemetry = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=15" {
		t.Fatalf("Cache-Control = %q, want public, max-age=15", got)
	}
	raw := rec.Body.String()
	assertChoirTelemetryContract(t, rec.Body.Bytes())
	assertNoTelemetryFigures(t, raw,
		paperID, "paper-owner-1", "paper-commit-sha", "guest-commit-sha",
		"PRIVATE STORY TITLE", "vm-", "owner-1", "42.5", "1.25", "Bearer ", "@",
	)
	var resp choirTelemetryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode public telemetry: %v", err)
	}
	if resp.Tier != "public" || resp.Stale || resp.Health.Status != "ok" {
		t.Fatalf("unexpected public telemetry: %+v", resp)
	}
	if resp.Health.NewestStoryMin != 3.4 {
		t.Fatalf("newestStoryMin = %v, want rounded 3.4", resp.Health.NewestStoryMin)
	}
	if resp.Health.DiskUsedPct != -1 || resp.Health.WALMiB != -1 || resp.Health.PendingRoutes != -1 || resp.Health.LastFlushAt != "" {
		t.Fatalf("public telemetry leaked owner health figures: %+v", resp.Health)
	}
	if len(resp.Computers) != 0 || len(resp.Activity) != 0 {
		t.Fatalf("public telemetry leaked computers or activity: %+v", resp)
	}

	// P2: HEAD returns 200 empty body; POST returns 405 with Allow: GET, HEAD.
	head := doChoirPublicTelemetry(t, h, http.MethodHead)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Cache-Control") != "public, max-age=15" {
		t.Fatalf("HEAD public-telemetry = %d len=%d cc=%q", head.Code, head.Body.Len(), head.Header().Get("Cache-Control"))
	}
	post := doChoirPublicTelemetry(t, h, http.MethodPost)
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST public-telemetry = %d allow=%q, want 405 GET, HEAD", post.Code, post.Header().Get("Allow"))
	}
}

func TestChoirPublicTelemetryFailsClosedWithoutInternalDetails(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	oldNow, oldTTL := choirTelemetryNow, choirPublicTelemetryCacheTTL
	choirTelemetryNow = func() time.Time { return now }
	choirPublicTelemetryCacheTTL = 15 * time.Second
	t.Cleanup(func() { choirTelemetryNow = oldNow; choirPublicTelemetryCacheTTL = oldTTL })

	for _, tc := range []struct {
		name       string
		status     int
		guestState string
		wantHealth string
		wantPaper  string
	}{
		{name: "guest broken", status: http.StatusOK, guestState: "broken", wantHealth: "broken", wantPaper: "ok"},
		{name: "guest 500", status: http.StatusInternalServerError, guestState: "ok", wantHealth: "degraded", wantPaper: "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status != http.StatusOK {
					w.WriteHeader(tc.status)
					return
				}
				g := healthyChoirTelemetryGuest(now)
				g.Status = tc.guestState
				_ = json.NewEncoder(w).Encode(g)
			}))
			t.Cleanup(guest.Close)
			h, _, paperID := choirTelemetryWorld(t, guest.URL, now.Add(-2*time.Minute))
			rec := doChoirPublicTelemetry(t, h, http.MethodGet)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			assertNoTelemetryFigures(t, rec.Body.String(), "http_500", "authority_unavailable", paperID, "paper-owner-1")
			var resp choirTelemetryResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.Tier != "public" || resp.Health.Status != tc.wantHealth || resp.Sources[0].Status != tc.wantPaper {
				t.Fatalf("got health=%s paper=%s, want health=%s paper=%s (%+v)", resp.Health.Status, resp.Sources[0].Status, tc.wantHealth, tc.wantPaper, resp)
			}
		})
	}
}

func TestChoirPublicTelemetryCacheBoundsFanOut(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	var mu sync.Mutex
	curNow := now
	oldNow, oldTTL := choirTelemetryNow, choirPublicTelemetryCacheTTL
	choirTelemetryNow = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return curNow
	}
	choirPublicTelemetryCacheTTL = 5 * time.Second
	t.Cleanup(func() { choirTelemetryNow = oldNow; choirPublicTelemetryCacheTTL = oldTTL })

	var guestHits atomic.Int64
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guestHits.Add(1)
		time.Sleep(25 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(healthyChoirTelemetryGuest(now))
	}))
	t.Cleanup(guest.Close)
	h, _, _ := choirTelemetryWorld(t, guest.URL, now.Add(-2*time.Minute))

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := doChoirPublicTelemetry(t, h, http.MethodGet); rec.Code != http.StatusOK {
				t.Errorf("concurrent GET = %d", rec.Code)
			}
		}()
	}
	wg.Wait()
	if rec := doChoirPublicTelemetry(t, h, http.MethodGet); rec.Code != http.StatusOK {
		t.Fatalf("cached GET = %d", rec.Code)
	}
	if got := guestHits.Load(); got != 1 {
		t.Fatalf("guest hits within TTL = %d, want 1", got)
	}

	mu.Lock()
	curNow = now.Add(6 * time.Second)
	mu.Unlock()
	if rec := doChoirPublicTelemetry(t, h, http.MethodGet); rec.Code != http.StatusOK {
		t.Fatalf("post-TTL GET = %d", rec.Code)
	}
	if got := guestHits.Load(); got != 2 {
		t.Fatalf("guest hits after TTL = %d, want 2", got)
	}
}

func TestChoirPublicTelemetryPanicDoesNotWedgeCache(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	var calls atomic.Int32
	oldNow, oldTTL := choirTelemetryNow, choirPublicTelemetryCacheTTL
	choirTelemetryNow = func() time.Time {
		// Call 1 enters cachedChoirPublicTelemetry; call 2 panics inside collectChoirPublicTelemetry.
		if calls.Add(1) == 2 {
			panic("boom")
		}
		return now
	}
	choirPublicTelemetryCacheTTL = 15 * time.Second
	t.Cleanup(func() { choirTelemetryNow = oldNow; choirPublicTelemetryCacheTTL = oldTTL })

	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(healthyChoirTelemetryGuest(now))
	}))
	t.Cleanup(guest.Close)
	h, _, _ := choirTelemetryWorld(t, guest.URL, now.Add(-2*time.Minute))

	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected forced panic on leader probe")
			}
		}()
		_ = doChoirPublicTelemetry(t, h, http.MethodGet)
	}()

	rec := doChoirPublicTelemetry(t, h, http.MethodGet)
	if rec.Code != http.StatusOK {
		t.Fatalf("post-panic GET = %d, want 200", rec.Code)
	}
	var resp choirTelemetryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Health.Status != "ok" {
		t.Fatalf("post-panic health = %q, want ok", resp.Health.Status)
	}
}

func TestChoirPublicTelemetryStaleGuestReadingNotHealthy(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	oldNow, oldTTL := choirTelemetryNow, choirPublicTelemetryCacheTTL
	choirTelemetryNow = func() time.Time { return now }
	choirPublicTelemetryCacheTTL = 15 * time.Second
	t.Cleanup(func() { choirTelemetryNow = oldNow; choirPublicTelemetryCacheTTL = oldTTL })

	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g := healthyChoirTelemetryGuest(now)
		g.MeasuredAt = now.Add(-2 * time.Hour).Format(time.RFC3339)
		_ = json.NewEncoder(w).Encode(g)
	}))
	t.Cleanup(guest.Close)
	h, _, _ := choirTelemetryWorld(t, guest.URL, now.Add(-2*time.Minute))

	rec := doChoirPublicTelemetry(t, h, http.MethodGet)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d, want 200", rec.Code)
	}
	var resp choirTelemetryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Health.Status != "degraded" || resp.Sources[0].Status != "stale" {
		t.Fatalf("stale guest reading = health:%s paper:%s, want degraded/stale", resp.Health.Status, resp.Sources[0].Status)
	}
}

func TestChoirTelemetryFrontPinnedLead(t *testing.T) {
	now := time.Now().UTC()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/platform/publications/front" {
			http.NotFound(w, r)
			return
		}
		stories := []platform.FrontStory{{PublicationID: "pinned", Rank: 1, UpdatedAt: now.Add(-3 * time.Hour)}}
		if limit := r.URL.Query().Get("limit"); limit == "50" {
			stories = append(stories, platform.FrontStory{PublicationID: "fresh", Rank: 2, UpdatedAt: now.Add(-2 * time.Minute)},
				platform.FrontStory{PublicationID: "older", Rank: 3, UpdatedAt: now.Add(-45 * time.Minute)})
		} else {
			t.Errorf("front limit = %q, want 50", limit)
		}
		_ = json.NewEncoder(w).Encode(platform.FrontPage{Stories: stories})
	}))
	defer front.Close()
	h, _ := opinionTestHandler(t, "", front.URL)
	if got := h.probeChoirTelemetryFront(t.Context(), now); got != 2 {
		t.Fatalf("newest story age = %v min, want 2", got)
	}
}
